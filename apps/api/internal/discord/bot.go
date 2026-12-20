package discord

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/jstext"
)

// BotRole is one server role the bot manages: Key says which condition earns it.
type BotRole struct{ Key, ID string }

// Bot is the application's bot user, which adds and removes the server roles
// itself through the REST API. There is no gateway and no hosted process.
type Bot struct {
	GuildID, Token string
	// Roles are the managed roles. The bot never touches any other.
	Roles []BotRole
}

var snowflake = regexp.MustCompile(`^[0-9]+$`)

// BotFromEnv is the bot settings, or nil unless the guild, the token and at least
// one role are set and every role pair is a known key and a snowflake.
// DISCORD_ROLE_IDS is a list of key=id separated by spaces or commas (hacker,
// judge, volunteer, ramadan, or a bloom key); the deploy joins its variables with
// commas, so it writes spaces. A typo rejects the whole value rather than passing quietly.
func BotFromEnv(getenv func(string) string) *Bot {
	b := &Bot{GuildID: jstext.Trim(getenv("DISCORD_GUILD_ID")), Token: jstext.Trim(getenv("DISCORD_BOT_TOKEN"))}
	if !snowflake.MatchString(b.GuildID) || b.Token == "" {
		return nil
	}
	known := append([]string{"hacker", "judge", "volunteer", "ramadan"}, bloomKeys()...)
	for _, pair := range strings.FieldsFunc(getenv("DISCORD_ROLE_IDS"), func(r rune) bool { return r == ',' || r == ' ' }) {
		key, id, ok := strings.Cut(pair, "=")
		key, id = jstext.Trim(key), jstext.Trim(id)
		if !ok || !slices.Contains(known, key) || !snowflake.MatchString(id) ||
			slices.ContainsFunc(b.Roles, func(r BotRole) bool { return r.Key == key }) {
			return nil
		}
		b.Roles = append(b.Roles, BotRole{key, id})
	}
	if len(b.Roles) == 0 {
		return nil
	}
	return b
}

// holds reports whether the metadata earns the role: the values Linked Roles
// reads, so the two never disagree.
func (r BotRole) holds(m Metadata) bool {
	switch r.Key {
	case "hacker":
		return m.Accepted == 1
	case "judge":
		return m.Judge == 1
	case "volunteer":
		return m.Volunteer == 1
	case "ramadan":
		return m.Ramadan == 1
	}
	b := BloomByKey(&r.Key)
	return b != nil && int(b.Number) == m.FoodGroup
}

// botOn reports whether the bot assigns roles.
func (d *Discord) botOn() bool { return d.opts.Bot != nil && d.Ready() }

// maxRetryAfter is the longest a rate limit is waited out.
const maxRetryAfter = 5 * time.Second

// bot sends one call as the bot user. A 429 asking for at most maxRetryAfter is
// waited out and tried once more; a longer wait is left to the caller to fail.
func (d *Discord) bot(ctx context.Context, method, path string, body any) (reply, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return reply{}, err
		}
	}
	for retried := false; ; retried = true {
		h := http.Header{"Authorization": {"Bot " + d.opts.Bot.Token}, "Content-Type": {"application/json"}}
		res, err := d.api().do(ctx, method, "/guilds/"+d.opts.Bot.GuildID+path, h, payload)
		if err != nil || res.status != http.StatusTooManyRequests || retried {
			return res, err
		}
		var limit struct {
			RetryAfter float64 `json:"retry_after"`
		}
		if json.Unmarshal(res.body, &limit) != nil || limit.RetryAfter > maxRetryAfter.Seconds() {
			return res, nil
		}
		select {
		case <-time.After(time.Duration(math.Ceil(limit.RetryAfter*1000)) * time.Millisecond):
		case <-ctx.Done():
			return res, ctx.Err()
		}
	}
}

// member is the roles a person holds in the server, and whether they are in it.
// ok is false when the bot could not tell.
func (d *Discord) member(ctx context.Context, discordID string) (held []string, in, ok bool) {
	res, err := d.bot(ctx, http.MethodGet, "/members/"+url.PathEscape(discordID), nil)
	if err != nil {
		slog.WarnContext(ctx, "discord bot: member lookup did not reach Discord", "err", safeMessage(err))
		return nil, false, false
	}
	switch {
	case isUnknownMember(res):
		return nil, false, true
	case !res.ok():
		refused(ctx, "bot-member", res)
		return nil, false, false
	}
	var body struct {
		Roles []string `json:"roles"`
	}
	if json.Unmarshal(res.body, &body) != nil {
		return nil, false, false
	}
	return body.Roles, true, true
}

// isUnknownMember is Discord's answer for someone not in the server (code
// 10007). Any other 404, such as Unknown Guild (10004) for a wrong guild id or a
// kicked bot, is not that, and must not read as "not in the server".
func isUnknownMember(r reply) bool {
	var body struct {
		Code int `json:"code"`
	}
	return r.status == http.StatusNotFound && json.Unmarshal(r.body, &body) == nil && body.Code == 10007
}

// setRole adds or removes one managed role.
func (d *Discord) setRole(ctx context.Context, discordID, roleID string, add bool) bool {
	method := http.MethodDelete
	if add {
		method = http.MethodPut
	}
	res, err := d.bot(ctx, method, "/members/"+url.PathEscape(discordID)+"/roles/"+url.PathEscape(roleID), nil)
	if err != nil {
		slog.WarnContext(ctx, "discord bot: role change did not reach Discord", "err", safeMessage(err))
		return false
	}
	if !res.ok() {
		refused(ctx, "bot-role", res)
	}
	return res.ok()
}

// botRoles brings the person's managed roles in step with the metadata. The access
// token is only for putting someone who is not in the server into it; empty
// means there is none, and they are left out. False means the bot failed and the
// sync is owed again. A join Discord turns down because of the person's own token
// (50025, no guilds.join; 30001, too many servers) is not a failure: the person
// gets the roles from Linked Roles, or when they link again.
func (d *Discord) botRoles(ctx context.Context, discordID, accessToken string, m Metadata) bool {
	held, in, ok := d.member(ctx, discordID)
	if !ok {
		return false
	}
	if !in {
		var want []string
		for _, r := range d.opts.Bot.Roles {
			if r.holds(m) {
				want = append(want, r.ID)
			}
		}
		// With no token (a link that has none) there is no way to join them.
		if len(want) == 0 || accessToken == "" {
			return true
		}
		res, err := d.bot(ctx, http.MethodPut, "/members/"+url.PathEscape(discordID), map[string]any{"access_token": accessToken, "roles": want})
		if err != nil {
			slog.WarnContext(ctx, "discord bot: join did not reach Discord", "err", safeMessage(err))
			return false
		}
		switch {
		case res.status == http.StatusNoContent:
			// Already a member (the lookup raced a join): the roles in the body were
			// not applied, so read them and fall through to the diff.
			if held, in, ok = d.member(ctx, discordID); !ok || !in {
				return false
			}
		case res.ok():
			return true
		default:
			refused(ctx, "bot-join", res)
			var body struct {
				Code int `json:"code"`
			}
			return json.Unmarshal(res.body, &body) == nil && (body.Code == 50025 || body.Code == 30001)
		}
	}
	done := true
	for _, r := range d.opts.Bot.Roles {
		if has := slices.Contains(held, r.ID); r.holds(m) != has && !d.setRole(ctx, discordID, r.ID, !has) {
			done = false
		}
	}
	return done
}

// dropBotRoles takes every managed role off the person. Someone not in the server
// holds none.
func (d *Discord) dropBotRoles(ctx context.Context, discordID string) bool {
	held, _, ok := d.member(ctx, discordID)
	if !ok {
		return false
	}
	done := true
	for _, r := range d.opts.Bot.Roles {
		if slices.Contains(held, r.ID) && !d.setRole(ctx, discordID, r.ID, false) {
			done = false
		}
	}
	return done
}
