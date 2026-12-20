package discord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
)

// Home is where the person goes back to: the hackathon page for a hacker, the
// judge page for a judge, the check-in desk for a volunteer on the staff tier, and
// the volunteer application page for one who was approved without it. Each is
// where that role's Discord card lives.
type Home string

const (
	HomeHackathon Home = "hackathon"
	HomeJudge     Home = "judge"
	HomeScan      Home = "scan"
	HomeVolunteer Home = "volunteer"
)

func homeOf(in *Context) Home {
	switch {
	case in.Roles.Hacker:
		return HomeHackathon
	case in.Roles.Judge:
		return HomeJudge
	case in.DeskStaff:
		return HomeScan
	}
	return HomeVolunteer
}

// ResolveConnectTarget is the edition a connect request is for, with what the
// person holds there. With a hackathon id, that one; without (Discord's Linked
// Roles verification URL sends none), the newest edition that is not cancelled or
// over in which they hold a role. Nil when they hold none: not an accepted hacker,
// an approved judge or a volunteer.
func (d *Discord) ResolveConnectTarget(ctx context.Context, c dbq.DBTX, userID string, hackathonID *string) (*Context, error) {
	in, err := d.ContextFor(ctx, c, userID, hackathonID)
	if err != nil || in == nil || !in.Roles.Any() {
		return nil, err
	}
	return in, nil
}

// StoredLink is the username of the Discord account stored for this person: the
// one on their participant row (where hackers linked before judges and
// volunteers could), else their own link row. Nil when there is none.
func StoredLink(ctx context.Context, c dbq.DBTX, userID string, p *Participant) (*string, error) {
	if p != nil && p.DiscordLinkedAt != nil && p.DiscordUsername != nil && *p.DiscordUsername != "" {
		return p.DiscordUsername, nil
	}
	username, err := dbq.New(c).StoredLink(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &username, err
}

// heldByAnother is whether somebody else already holds this Discord account, in
// either store.
func heldByAnother(ctx context.Context, q *dbq.Queries, discordID, userID, hackathonID string) (bool, error) {
	held, err := q.DiscordAccountHeldByAnotherLink(ctx, dbq.DiscordAccountHeldByAnotherLinkParams{DiscordUserID: discordID, UserID: userID})
	if err != nil || held {
		return held, err
	}
	return q.DiscordAccountHeldByAnotherParticipant(ctx, dbq.DiscordAccountHeldByAnotherParticipantParams{HackathonID: hackathonID, DiscordUserID: &discordID, UserID: userID})
}

// Authorization is where to send the browser to link, and the signed state in it.
type Authorization struct{ URL, State string }

// Start is the Discord authorize URL for a person to link, with a state bound to
// them. Nil when they hold no role in the edition (or in any live one, with no
// edition named): there is nothing to link. ramadan is the person's choice, nil
// to keep what is stored; then is invite or portal.
func (d *Discord) Start(ctx context.Context, userID string, hackathonID *string, ramadan *bool, then string) (*Authorization, error) {
	target, err := d.ResolveConnectTarget(ctx, d.pool, userID, hackathonID)
	if err != nil || target == nil {
		return nil, err
	}
	s := State{U: userID, H: target.Hackathon.ID, T: then}
	if ramadan != nil {
		r := bit(*ramadan)
		s.R = &r
	}
	state, err := SignState(s, d.opts.Secret, d.now())
	if err != nil {
		return nil, err
	}
	// The parameters go in the order the TypeScript set them.
	q := func(k, v string) string { return k + "=" + url.QueryEscape(v) }
	return &Authorization{
		State: state,
		URL: "https://discord.com/oauth2/authorize?" + q("response_type", "code") + "&" + q("client_id", d.opts.Config.ClientID) +
			"&" + q("scope", "identify role_connections.write guilds.join") + "&" + q("prompt", "consent") +
			"&" + q("redirect_uri", d.RedirectURI()) + "&" + q("state", state),
	}, nil
}

// LinkResult is how a link attempt ended. On failure Reason says why, and
// Hackathon and Home say where to send the person when they are known.
type LinkResult struct {
	OK         bool
	Reason     LinkError
	Hackathon  *Hackathon
	Home       Home
	RetryAfter int32
	// Then and Username are set on success.
	Then, Username string
}

// Complete is the callback, after the route has taken the session. It checks the
// state against the person, exchanges the code, reads the account, stores the
// link and the person's tokens (encrypted, so a role can be taken back later),
// then publishes the Linked Roles metadata with their own token. When the person is
// changing to a different Discord account, the old account's roles are cleared
// first, so one person cannot leave a role on each account they link in turn.
//
// An error is a failure the person is not told the cause of: Discord did not
// answer in a way that can be read, or the database failed.
func (d *Discord) Complete(ctx context.Context, userID, stateToken, code string, denied bool) (LinkResult, error) {
	// The state is signed with the server secret and names the signed-in user, so
	// one minted for anybody else, or tampered with, or expired, fails here.
	state := VerifyState(stateToken, d.opts.Secret, userID, d.opts.Now())
	if state == nil {
		return LinkResult{Reason: BadState}, nil
	}
	if denied || code == "" {
		return LinkResult{Reason: Cancelled}, nil
	}
	ctx, cancel := detached(ctx)
	defer cancel()
	return d.link(ctx, *state, code)
}

func (d *Discord) link(ctx context.Context, state State, code string) (LinkResult, error) {
	api := d.api()
	// Refused here, before Discord is called at all, when they hold no role.
	early, err := d.ResolveConnectTarget(ctx, d.pool, state.U, &state.H)
	if err != nil {
		return LinkResult{}, err
	}
	if early == nil {
		return LinkResult{Reason: NotAccepted}, nil
	}
	failEarly := failWith(early.Hackathon, homeOf(early))

	tokenRes, err := api.exchangeCode(ctx, code, d.RedirectURI())
	if err != nil {
		return LinkResult{}, fmt.Errorf("discord: token exchange: %w", err)
	}
	if !tokenRes.ok() {
		r := refused(ctx, "token", tokenRes)
		if r.status == http.StatusBadRequest {
			return failEarly(BadCode, 0), nil
		}
		return failEarly(failureFor(r.status), r.retryAfter), nil
	}
	var body tokenBody
	if err := json.Unmarshal(tokenRes.body, &body); err != nil {
		return LinkResult{}, fmt.Errorf("discord: token reply: %w", err)
	}
	tokens := body.read(d.now())
	if tokens == nil {
		return failEarly(BadCode, 0), nil
	}

	meRes, err := api.me(ctx, tokens.access)
	if err != nil {
		return LinkResult{}, fmt.Errorf("discord: account lookup: %w", err)
	}
	if !meRes.ok() {
		r := refused(ctx, "me", meRes)
		return failEarly(failureFor(r.status), r.retryAfter), nil
	}
	var me struct {
		ID         string  `json:"id"`
		Username   string  `json:"username"`
		GlobalName *string `json:"global_name"`
	}
	if err := json.Unmarshal(meRes.body, &me); err != nil {
		return LinkResult{}, fmt.Errorf("discord: account reply: %w", err)
	}
	if me.ID == "" || me.Username == "" {
		return failEarly(DiscordError, 0), nil
	}
	displayName := me.Username
	if me.GlobalName != nil && *me.GlobalName != "" {
		displayName = *me.GlobalName
	}

	// From here the person's Discord changes: their old account may be cleared, the
	// link is stored and the roles are published. That is one turn, so a sync or an
	// unlink for the same person cannot interleave. What they hold is read again
	// inside it, since it may have changed while Discord was asked.
	var result LinkResult
	err = d.withLock(ctx, state.U, func(tx pgx.Tx) (err error) {
		result, err = d.linkLocked(ctx, tx, state, *tokens, me.ID, me.Username, displayName)
		return err
	})
	return result, err
}

func failWith(h Hackathon, home Home) func(LinkError, int32) LinkResult {
	return func(reason LinkError, retryAfter int32) LinkResult {
		return LinkResult{Reason: reason, Hackathon: &h, Home: home, RetryAfter: retryAfter}
	}
}

func (d *Discord) linkLocked(ctx context.Context, tx pgx.Tx, state State, tokens tokenSet, discordID, discordName, displayName string) (LinkResult, error) {
	q := dbq.New(tx)
	target, err := d.ResolveConnectTarget(ctx, tx, state.U, &state.H)
	if err != nil {
		return LinkResult{}, err
	}
	if target == nil {
		return LinkResult{Reason: NotAccepted}, nil
	}
	participant, hackathon := target.Participant, target.Hackathon
	fail := failWith(hackathon, homeOf(target))

	held, err := heldByAnother(ctx, q, discordID, state.U, hackathon.ID)
	if err != nil {
		return LinkResult{}, err
	}
	if held {
		return fail(AlreadyLinked, 0), nil
	}

	prior, err := q.DiscordLinkOfUser(ctx, state.U)
	hasPrior := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return LinkResult{}, err
	}
	// A different account than the one linked before: its roles are cleared first,
	// with the token kept for it. If Discord cannot be reached to do that, the link
	// does not move. A link with no token, or one Discord says was withdrawn, has
	// nothing to clear.
	clearedOld := false
	if hasPrior && prior.DiscordUserID != discordID {
		cleared, err := d.zeroRoles(ctx, tx, prior)
		if err != nil {
			return LinkResult{}, err
		}
		if cleared == Failed {
			return fail(DiscordError, 0), nil
		}
		clearedOld = cleared == "cleared" || cleared == Revoked
	}

	// Only an accepted hacker has a flower and a Ramadan choice.
	var ramadan *bool
	if state.R != nil {
		r := *state.R == 1
		ramadan = &r
	}
	hacker, err := HackerPayloadFor(ctx, tx, target, ramadan)
	if err != nil {
		return LinkResult{}, err
	}
	metadata := MetadataFor(target.Roles, hacker)
	signature := metadata.Signature()

	var before *dbq.SetParticipantDiscordParams
	if participant != nil {
		before = &dbq.SetParticipantDiscordParams{
			ID: participant.ID, DiscordUserID: participant.DiscordUserID, DiscordUsername: participant.DiscordUsername,
			DiscordLinkedAt: participant.DiscordLinkedAt, RamadanRoleOptIn: participant.RamadanOptIn,
		}
	}
	linkedAt := d.now()
	sealed, err := d.sealTokens(tokens, state.U)
	if err != nil {
		return LinkResult{}, err
	}
	err = pgx.BeginFunc(ctx, tx, func(inner pgx.Tx) error {
		iq := dbq.New(inner)
		if err := iq.UpsertDiscordLink(ctx, dbq.UpsertDiscordLinkParams{
			UserID: state.U, DiscordUserID: discordID, DiscordUsername: discordName, LinkedAt: linkedAt,
			AccessTokenEnc: sealed.access, RefreshTokenEnc: sealed.refresh, TokenExpiresAt: sealed.expiresAt,
		}); err != nil {
			return err
		}
		// An accepted hacker's link is mirrored on their participant row, which
		// carries the Ramadan choice and the roster columns.
		if hacker != nil && participant != nil {
			yes := hacker.Ramadan == 1
			return iq.MirrorLinkOnParticipant(ctx, dbq.MirrorLinkOnParticipantParams{
				ID: participant.ID, HackathonID: hackathon.ID, DiscordUserID: &discordID, DiscordUsername: &discordName,
				DiscordLinkedAt: &linkedAt, RamadanRoleOptIn: &yes,
			})
		}
		return nil
	})
	if db.IsUniqueViolation(err) {
		return fail(AlreadyLinked, 0), nil
	}
	if err != nil {
		return LinkResult{}, err
	}

	putRes, err := d.api().putRoleConnection(ctx, tokens.access, displayName, metadata)
	if err != nil {
		slog.WarnContext(ctx, "discord link: publish did not reach Discord", "err", safeMessage(err))
	}
	if err != nil || !putRes.ok() {
		// Roll the link back: a stored link whose roles never reached Discord would
		// read as done. When the old account was just cleared there is nothing to go
		// back to, so nothing is linked.
		if err := d.undoLink(ctx, tx, state.U, hasPrior && !clearedOld, prior, hacker != nil && participant != nil, clearedOld, before); err != nil {
			return LinkResult{}, err
		}
		if putRes.status == 0 {
			return fail(DiscordError, 0), nil
		}
		r := refused(ctx, "role-connection", putRes)
		return fail(failureFor(r.status), r.retryAfter), nil
	}

	// The bot adds the roles on top of the metadata. If it cannot, the signature
	// stays null and the daily job tries again.
	sig := &signature
	if d.botOn() && !d.botRoles(ctx, discordID, tokens.access, metadata) {
		sig = nil
	}
	if err := q.SetRolesSig(ctx, dbq.SetRolesSigParams{UserID: state.U, RolesSig: sig}); err != nil {
		return LinkResult{}, err
	}
	return LinkResult{OK: true, Then: state.T, Hackathon: &hackathon, Home: homeOf(target), Username: discordName}, nil
}

// undoLink puts back what a failed publish found: the link as it was, or nothing,
// and the registration's Discord columns as they were, or none.
func (d *Discord) undoLink(ctx context.Context, tx pgx.Tx, userID string, restoreLink bool, prior dbq.DiscordLink, mirrored, clearedOld bool, before *dbq.SetParticipantDiscordParams) error {
	return pgx.BeginFunc(ctx, tx, func(inner pgx.Tx) error {
		q := dbq.New(inner)
		var err error
		if restoreLink {
			err = q.RestoreDiscordLink(ctx, dbq.RestoreDiscordLinkParams{
				UserID: userID, DiscordUserID: prior.DiscordUserID, DiscordUsername: prior.DiscordUsername, LinkedAt: prior.LinkedAt,
				AccessTokenEnc: prior.AccessTokenEnc, RefreshTokenEnc: prior.RefreshTokenEnc, TokenExpiresAt: prior.TokenExpiresAt, RolesSig: prior.RolesSig,
			})
		} else {
			err = q.DeleteDiscordLink(ctx, userID)
		}
		if err != nil || !mirrored || before == nil {
			return err
		}
		restore := *before
		if clearedOld {
			restore = dbq.SetParticipantDiscordParams{ID: before.ID}
		}
		return q.SetParticipantDiscord(ctx, restore)
	})
}
