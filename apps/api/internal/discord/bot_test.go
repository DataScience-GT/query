package discord_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/discord/discordtest"
)

// botRoles are the managed roles: hacker, judge, volunteer, ramadan and the eight
// blooms, each with a snowflake of its own.
func botRoles() []discord.BotRole {
	roles := []discord.BotRole{{Key: "hacker", ID: "801"}, {Key: "judge", ID: "802"}, {Key: "volunteer", ID: "803"}, {Key: "ramadan", ID: "804"}}
	for i, b := range discord.Blooms {
		roles = append(roles, discord.BotRole{Key: b.Key, ID: "90" + strconv.Itoa(i)})
	}
	return roles
}

func roleID(key string) string {
	for _, r := range botRoles() {
		if r.Key == key {
			return r.ID
		}
	}
	return ""
}

// withBot turns the bot on, against the fake server.
func withBot(o *discord.Options) {
	o.Bot = &discord.Bot{GuildID: discordtest.GuildID, Token: discordtest.BotToken, Roles: botRoles()}
}

// unmanaged is a role in the server the bot has no business touching.
const unmanaged = "555"

func sorted(ids ...string) []string {
	slices.Sort(ids)
	return ids
}

func expectMember(k *kit, account string, want ...string) {
	k.t.Helper()
	if got := k.w.MemberRoles(account); !slices.Equal(got, sorted(want...)) {
		k.t.Errorf("%s holds %v in the server, want %v", account, got, sorted(want...))
	}
}

func TestWithoutBotSettingsNoCallGoesToTheServer(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("bot-off")
	k.linkedJudge(d, h, "bot-off")
	d.Unlink(t.Context(), k.user("nobody"))
	for _, p := range k.w.Paths() {
		if strings.Contains(p, "/guilds/") {
			t.Errorf("a server call without a bot: %s", p)
		}
	}
}

func TestAnAcceptedHackerInTheServerGetsTheHackerAndBloomRolesAndKeepsOthers(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-hacker")
	u := k.user("bot-hacker")
	p := k.participant(h, u)
	k.w.Member(acct("bot-hacker"), unmanaged)
	k.mustLinkAs(d, u, h, acct("bot-hacker"))
	bloom := *k.participantRow(p).FoodGroup
	expectMember(k, acct("bot-hacker"), unmanaged, roleID("hacker"), roleID(bloom))
}

func TestAPersonNotInTheServerIsJoinedWithTheirRoles(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-join")
	k.linkedJudge(d, h, "bot-join")
	if !k.w.IsMember(acct("bot-join")) {
		t.Fatal("the judge was not joined")
	}
	expectMember(k, acct("bot-join"), roleID("judge"))
}

func TestAJoinDiscordRefusesStillLeavesTheLinkSynced(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-join-403")
	k.w.Set(func(w *discordtest.World) { w.JoinStatus, w.JoinCode = 403, 50025 })
	u, _ := k.linkedJudge(d, h, "bot-join-403")
	if k.w.IsMember(acct("bot-join-403")) {
		t.Error("the join went through")
	}
	if k.rolesSig(u) == nil {
		t.Error("a refused join left the link pending")
	}
	expectLast(k, acct("bot-join-403"), discord.Metadata{Judge: 1})
}

func TestLosingTheJudgeRoleTakesOnlyTheJudgeRoleOffTheMember(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-lose")
	k.w.Member(acct("bot-lose"), unmanaged)
	u, judge := k.linkedJudge(d, h, "bot-lose")
	expectMember(k, acct("bot-lose"), unmanaged, roleID("judge"))
	k.setJudge(judge, false)
	if got := d.SyncRoles(t.Context(), u); got != discord.Synced {
		t.Errorf("sync %s", got)
	}
	expectMember(k, acct("bot-lose"), unmanaged)
}

func TestUnlinkTakesTheManagedRolesOffAndKeepsOthers(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-unlink")
	k.w.Member(acct("bot-unlink"), unmanaged)
	u, _ := k.linkedJudge(d, h, "bot-unlink")
	if !d.Unlink(t.Context(), u) {
		t.Fatal("unlink failed")
	}
	expectMember(k, acct("bot-unlink"), unmanaged)
	if _, ok := k.link(u); ok {
		t.Error("the link is still there")
	}
}

func TestAServerErrorLeavesTheLinkPendingUntilTheNextSync(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-5xx")
	u, judge := k.linkedJudge(d, h, "bot-5xx")
	k.setJudge(judge, false)
	k.w.Set(func(w *discordtest.World) { w.GuildStatus = 500 })
	if got := d.SyncRoles(t.Context(), u); got != discord.Failed {
		t.Errorf("sync %s", got)
	}
	if k.rolesSig(u) != nil {
		t.Error("the link reads as synced")
	}
	k.w.Set(func(w *discordtest.World) { w.GuildStatus = 0 })
	if got := d.SyncRoles(t.Context(), u); got != discord.Synced {
		t.Errorf("retry %s", got)
	}
	expectMember(k, acct("bot-5xx"))
}

func TestUnlinkKeepsTheLinkWhenTheServerCannotBeReached(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-unlink-5xx")
	u, _ := k.linkedJudge(d, h, "bot-unlink-5xx")
	k.w.Set(func(w *discordtest.World) { w.GuildStatus = 500 })
	if d.Unlink(t.Context(), u) {
		t.Error("unlink said it worked")
	}
	if _, ok := k.link(u); !ok {
		t.Error("the link was deleted")
	}
}

func TestAWrongGuildIdIsAFailureNotAMemberWhoIsMissing(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-wrong-guild")
	k.w.Set(func(w *discordtest.World) { w.Guild = "some-other-guild" })
	u, _ := k.linkedJudge(d, h, "bot-wrong-guild")
	if k.rolesSig(u) != nil {
		t.Error("the link reads as synced with no roles given")
	}
	if got := d.SyncRoles(t.Context(), u); got != discord.Failed {
		t.Errorf("sync %s", got)
	}
}

func TestARateLimitUnderFiveSecondsIsWaitedOutAndTriedOnce(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-429")
	k.w.Set(func(w *discordtest.World) { w.GuildLimited = 1 })
	u, _ := k.linkedJudge(d, h, "bot-429")
	if k.rolesSig(u) == nil {
		t.Error("the retry did not land")
	}
	expectMember(k, acct("bot-429"), roleID("judge"))
}

func TestARevokedLinkLosesItsServerRolesAndIsKeptWhenTheyCannotBeRemoved(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-revoked")
	k.w.Member(acct("bot-revoked"), unmanaged)
	u, _ := k.linkedJudge(d, h, "bot-revoked")
	k.expireToken(u)
	k.w.Set(func(w *discordtest.World) { w.RefreshFails = "invalid_grant"; w.GuildStatus = 500 })
	k.mark(u)
	if got := d.SyncRoles(t.Context(), u); got != discord.Failed {
		t.Errorf("sync %s", got)
	}
	if _, ok := k.link(u); !ok {
		t.Fatal("the link was dropped with the roles still on")
	}
	k.w.Set(func(w *discordtest.World) { w.GuildStatus = 0 })
	if got := d.SyncRoles(t.Context(), u); got != discord.Revoked {
		t.Errorf("retry %s", got)
	}
	if _, ok := k.link(u); ok {
		t.Error("the link is still there")
	}
	expectMember(k, acct("bot-revoked"), unmanaged)
}

func TestALinkWithNoUsableTokenStillHasItsServerRolesKeptInStep(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	u := k.user("bot-notoken")
	k.insertLink(u, acct("bot-notoken"), linkOpts{secret: strings.Repeat("o", 40)})
	k.w.Member(acct("bot-notoken"), unmanaged, roleID("judge"))
	if got := d.SyncRoles(t.Context(), u); got != discord.NoToken {
		t.Errorf("sync %s", got)
	}
	expectMember(k, acct("bot-notoken"), unmanaged)
	if sig := k.rolesSig(u); sig == nil || *sig == "unreachable" {
		t.Errorf("sig %v: the bot keeps the roles in step, so the link reads as in step", sig)
	}
}

func TestABotPermissionRefusalOnTheJoinIsAFailure(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-join-perm")
	k.w.Set(func(w *discordtest.World) { w.JoinStatus, w.JoinCode = 403, 50013 })
	u, _ := k.linkedJudge(d, h, "bot-join-perm")
	if k.rolesSig(u) != nil {
		t.Error("a refused bot reads as synced")
	}
}

func TestAJoinThatFindsTheMemberAlreadyThereStillAppliesTheRoles(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord(withBot)
	h := k.hackathon("bot-join-204")
	k.w.Member(acct("bot-join-204"), unmanaged)
	k.w.Set(func(w *discordtest.World) { w.MissingOnce = true })
	u, _ := k.linkedJudge(d, h, "bot-join-204")
	if k.rolesSig(u) == nil {
		t.Error("the link is pending")
	}
	expectMember(k, acct("bot-join-204"), unmanaged, roleID("judge"))
}

func TestTheSweepTakesAPendingLinkWithNoTokenOnlyWhenTheBotIsOn(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	u := k.user("bot-sweep")
	k.insertLink(u, acct("bot-sweep"), linkOpts{})
	k.exec(`UPDATE discord_link SET access_token_enc = NULL, refresh_token_enc = NULL WHERE user_id = $1`, u)
	if c, _ := k.discord().SweepExpired(t.Context(), discord.SweepOptions{}); c != 0 {
		t.Errorf("without the bot: checked %d", c)
	}
	if c, _ := k.discord(withBot).SweepExpired(t.Context(), discord.SweepOptions{}); c != 1 {
		t.Errorf("with the bot: checked %d", c)
	}
	if sig := k.rolesSig(u); sig == nil || *sig == "unreachable" {
		t.Errorf("sig %v: the bot keeps the roles in step, so the link reads as in step", sig)
	}
}

func TestWithTheBotALinkSetAsideAsUnreachableIsTakenOnce(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	u := k.user("bot-unreach")
	k.insertLink(u, acct("bot-unreach"), linkOpts{})
	k.exec(`UPDATE discord_link SET access_token_enc = NULL, refresh_token_enc = NULL, roles_sig = 'unreachable' WHERE user_id = $1`, u)
	if c, _ := k.discord().SweepExpired(t.Context(), discord.SweepOptions{}); c != 0 {
		t.Errorf("without the bot: checked %d", c)
	}
	d := k.discord(withBot)
	if c, _ := d.SweepExpired(t.Context(), discord.SweepOptions{}); c != 1 {
		t.Errorf("with the bot: checked %d", c)
	}
	if sig := k.rolesSig(u); sig == nil || *sig == "unreachable" {
		t.Errorf("sig %v", sig)
	}
	if c, _ := d.SweepExpired(t.Context(), discord.SweepOptions{}); c != 0 {
		t.Errorf("taken again: checked %d", c)
	}
}

// readyServer is a server where the bot can do its job: its role (700) is above
// every managed role and may manage roles.
func readyServer(k *kit) {
	roles := []discordtest.GuildRole{
		{ID: discordtest.GuildID, Name: "@everyone", Permissions: "0"},
		{ID: "700", Name: "Bot", Position: 50, Permissions: "268435457"},
	}
	for i, r := range botRoles() {
		roles = append(roles, discordtest.GuildRole{ID: r.ID, Name: r.Key, Position: i + 1, Permissions: "0"})
	}
	k.w.Set(func(w *discordtest.World) { w.GuildRoles = roles })
	k.w.Member(discordtest.BotUserID, "700")
}

func TestABotThatCanDoItsJobHasNoProblems(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	readyServer(k)
	if got := k.discord(withBot).CheckBot(t.Context()); len(got) != 0 {
		t.Errorf("problems %v", got)
	}
	if got := k.discord().CheckBot(t.Context()); got != nil {
		t.Errorf("with no bot: %v", got)
	}
}

func TestTheBotCheckNamesEachThingThatIsWrong(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		change func(*discordtest.World)
		want   string
	}{
		"a role above the bot": {func(w *discordtest.World) { w.GuildRoles[2+1].Position = 60 }, "judge is not below"},
		"a missing role":       {func(w *discordtest.World) { w.GuildRoles = slices.Delete(w.GuildRoles, 2+2, 2+3) }, "volunteer is not in the server"},
		"a linked role":        {func(w *discordtest.World) { w.GuildRoles[2+1].Linked = true }, "judge is still a Linked Role"},
		"no manage roles":      {func(w *discordtest.World) { w.GuildRoles[1].Permissions = "1" }, "lacks Manage Roles"},
		"no create invite":     {func(w *discordtest.World) { w.GuildRoles[1].Permissions = "268435456" }, "lacks Create Instant Invite"},
		"administrator":        {func(w *discordtest.World) { w.GuildRoles[1].Permissions = "8" }, ""},
		"a wrong guild":        {func(w *discordtest.World) { w.Guild = "other" }, "server roles"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := newKit(t)
			readyServer(k)
			k.w.Set(tc.change)
			got := strings.Join(k.discord(withBot).CheckBot(t.Context()), "; ")
			if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
				t.Errorf("problems %q, want %q", got, tc.want)
			}
		})
	}
}
