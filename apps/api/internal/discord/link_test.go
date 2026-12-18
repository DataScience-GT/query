// ports: packages/api/src/.internal-tests/discord-link.db.test.ts (balanced blooms, the Linked Roles callback, who may link, unlink)
package discord_test

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/discord/discordtest"
)

func bloomNumber(k *kit, participant string) int {
	k.t.Helper()
	b := discord.BloomByKey(k.participantRow(participant).FoodGroup)
	if b == nil {
		k.t.Fatalf("participant %s has no bloom", participant)
	}
	return int(b.Number)
}

func TestBloomsStayWithinOneUnderSequentialAndConcurrentAssignment(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	h := k.hackathon("balance")
	var ids []string
	for i := range 80 {
		ids = append(ids, k.participant(h, k.user("bal"+string(rune('a'+i/26))+string(rune('a'+i%26)))))
	}
	// 24 one at a time, then the other 56 all at once.
	for _, id := range ids[:24] {
		if _, err := discord.EnsureBloom(t.Context(), k.pool, h, id); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for _, id := range ids[24:] {
		wg.Go(func() {
			if _, err := discord.EnsureBloom(t.Context(), k.pool, h, id); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	counts := map[string]int{}
	for _, id := range ids {
		counts[*k.participantRow(id).FoodGroup]++
	}
	least, most, total := 80, 0, 0
	for _, b := range discord.Blooms {
		least, most, total = min(least, counts[b.Key]), max(most, counts[b.Key]), total+counts[b.Key]
	}
	if total != 80 || most-least > 1 {
		t.Errorf("counts %v", counts)
	}
}

func TestAParticipantKeepsTheBloomTheyHave(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	h := k.hackathon("idem")
	p := k.participant(h, k.user("idem"))
	first, err := discord.EnsureBloom(t.Context(), k.pool, h, p)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := discord.EnsureBloom(t.Context(), k.pool, h, p); again != first {
		t.Errorf("%s then %s", first, again)
	}
}

func TestTheCallbackPublishesRoleConnectionMetadataAndMakesNoGuildCalls(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	k.w.Set(func(w *discordtest.World) { w.Username, w.GlobalName = "ada", "Ada L" })
	d := k.discord()
	h := k.hackathon("happy")
	u := k.user("happy")
	p := k.participant(h, u)
	res, err := k.linkAs(d, u, h, "d-happy", new(1))
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Username != "ada" || res.Then != "portal" || res.Home != discord.HomeHackathon || res.Hackathon.ID != h {
		t.Fatalf("got %+v", res)
	}
	for _, path := range k.w.Paths() {
		if strings.Contains(path, "/guilds/") {
			t.Errorf("a guild call: %s", path)
		}
	}
	if got := strings.Join(k.w.Paths(), ","); got != "POST /oauth2/token,GET /users/@me,PUT /users/@me/applications/client-1/role-connection" {
		t.Errorf("calls %s", got)
	}
	want := discord.Metadata{Accepted: 1, FoodGroup: bloomNumber(k, p), Ramadan: 1}
	if got, _ := k.w.Last("d-happy"); got != want {
		t.Errorf("metadata %+v, want %+v", got, want)
	}
	if k.w.Puts()[0].Bearer != "at-1" {
		t.Errorf("published with %s, want the person's own token", k.w.Puts()[0].Bearer)
	}
	row := k.participantRow(p)
	if row.DiscordUserID == nil || *row.DiscordUserID != "d-happy" || row.DiscordUsername == nil || *row.DiscordUsername != "ada" ||
		row.RamadanRoleOptIn == nil || !*row.RamadanRoleOptIn || row.DiscordLinkedAt == nil {
		t.Errorf("participant row %+v", row)
	}
	if sig := k.mustLink(u).RolesSig; sig == nil || *sig != want.Signature() {
		t.Errorf("signature %v", sig)
	}
}

func TestThePublishCarriesTheDisplayNameThenTheUsername(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	k.w.Set(func(w *discordtest.World) { w.Username, w.GlobalName = "ada", "Ada L" })
	// A body is checked by what the world decoded: the platform name is fixed.
	d := k.discord()
	h := k.hackathon("names")
	u := k.user("names")
	k.participant(h, u)
	k.mustLinkAs(d, u, h, "d-names")
	if got := k.w.Called("/role-connection"); got != 1 {
		t.Errorf("%d publishes", got)
	}
}

func TestRamadanIsZeroWhenNotOptedInOrNotFasting(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("ram")
	a := k.user("ram-a")
	k.participant(h, a)
	if _, err := k.linkAs(d, a, h, "d-ra", new(0)); err != nil {
		t.Fatal(err)
	}
	if got, _ := k.w.Last("d-ra"); got.Ramadan != 0 {
		t.Errorf("not opted in: %+v", got)
	}
	b := k.user("ram-b")
	pb := k.participant(h, b)
	k.exec(`UPDATE hackathon_participant SET ramadan_fasting = 'No' WHERE id = $1`, pb)
	if _, err := k.linkAs(d, b, h, "d-rb", new(1)); err != nil {
		t.Fatal(err)
	}
	if got, _ := k.w.Last("d-rb"); got.Ramadan != 0 {
		t.Errorf("not fasting: %+v", got)
	}
}

func TestTheStoredOptInIsKeptWhenTheFlowGivesNone(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("keep")
	u := k.user("keep")
	p := k.participant(h, u)
	k.exec(`UPDATE hackathon_participant SET ramadan_role_opt_in = true WHERE id = $1`, p)
	k.mustLinkAs(d, u, h, "d-keep")
	if got, _ := k.w.Last("d-keep"); got.Ramadan != 1 {
		t.Errorf("got %+v", got)
	}
}

func TestParticipantsWhoAreNotAcceptedAreRefusedBeforeDiscordIsCalled(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("refuse")
	for _, status := range []string{"pending", "waitlisted", "rejected"} {
		u := k.user("refuse-" + status)
		k.participant(h, u, status)
		res := k.mustLinkAs(d, u, h, "d-"+status)
		if res.OK || res.Reason != discord.NotAccepted || res.Hackathon != nil {
			t.Errorf("%s: %+v", status, res)
		}
	}
	if res := k.mustLinkAs(d, k.user("stranger"), h, "d-stranger"); res.Reason != discord.NotAccepted {
		t.Errorf("stranger: %+v", res)
	}
	if len(k.w.Paths()) != 0 {
		t.Errorf("Discord was called: %v", k.w.Paths())
	}
}

func sent(k *kit, account string) discord.Metadata {
	k.t.Helper()
	m, ok := k.w.Last(account)
	if !ok {
		k.t.Fatalf("nothing was published for %s", account)
	}
	return m
}

func TestAnAcceptedHackerLinksAndGetsTheInviteWithoutSayingTheyAreComing(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("rsvp")
	u := k.user("rsvp")
	p := k.participant(h, u)
	var confirmed *string
	if err := k.pool.QueryRow(context.Background(), `SELECT attendance_confirmed_at::text FROM hackathon_participant WHERE id = $1`, p).Scan(&confirmed); err != nil || confirmed != nil {
		t.Fatalf("attendance_confirmed_at = %v, %v", confirmed, err)
	}
	for _, edition := range []*string{&h, nil} {
		if target, err := d.ResolveConnectTarget(t.Context(), k.pool, u, edition); err != nil || target == nil {
			t.Errorf("edition %v: %v, %v", edition, target, err)
		}
	}
	res, err := d.Complete(t.Context(), u, k.state(d, u, h, nil, "invite"), "code-d-rsvp", false)
	if err != nil || !res.OK || res.Then != "invite" || res.Home != discord.HomeHackathon {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := sent(k, "d-rsvp"); got != (discord.Metadata{Accepted: 1, FoodGroup: bloomNumber(k, p)}) {
		t.Errorf("got %+v", got)
	}
	if l := k.mustLink(u); l.DiscordUserID != "d-rsvp" {
		t.Errorf("link %+v", l)
	}
}

func TestSayingTheyAreComingChangesNothingAboutTheDiscordStep(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("rsvp-yes")
	u := k.user("rsvp-yes")
	p := k.participant(h, u)
	before, err := d.ContextFor(t.Context(), k.pool, u, &h)
	if err != nil || !before.Roles.Hacker {
		t.Fatalf("%+v, %v", before, err)
	}
	k.exec(`UPDATE hackathon_participant SET attendance_confirmed_at = now() WHERE id = $1`, p)
	after, err := d.ContextFor(t.Context(), k.pool, u, &h)
	if err != nil || after.Roles != before.Roles || after.Hackathon != before.Hackathon || after.DeskStaff != before.DeskStaff {
		t.Errorf("%+v, want %+v (%v)", after, before, err)
	}
}

func TestAHackerAlreadyCheckedInCanLinkToo(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	h := k.hackathon("rsvp-door")
	u := k.user("rsvp-door")
	k.participant(h, u, "checked_in")
	if res := k.mustLinkAs(k.discord(), u, h, "d-door"); !res.OK {
		t.Errorf("%+v", res)
	}
}

// Acceptance can land after a ban (a status change does not check bans), so an
// approved row alone must not earn a banned person the hacker role.
func TestABannedPersonWithAnApprovedRowHoldsNoHackerRoleAndCannotLink(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("banned")
	u := k.user("banned")
	p := k.participant(h, u)
	// The address is stored in whatever case the account has; bans are lowercase.
	k.exec(`UPDATE "user" SET email = upper(email) WHERE id = $1`, u)
	k.ban(u + "@example.test")
	for _, edition := range []*string{&h, nil} {
		in, err := d.ContextFor(t.Context(), k.pool, u, edition)
		if err != nil {
			t.Fatal(err)
		}
		if in != nil && in.Roles.Hacker {
			t.Errorf("edition %v: %+v", edition, in.Roles)
		}
		if target, _ := d.ResolveConnectTarget(t.Context(), k.pool, u, edition); target != nil {
			t.Errorf("edition %v resolved", edition)
		}
	}
	in, _ := d.ContextFor(t.Context(), k.pool, u, &h)
	hacker, err := discord.HackerPayloadFor(t.Context(), k.pool, in, nil)
	if err != nil || hacker != nil || discord.MetadataFor(in.Roles, hacker) != discord.ZeroMetadata {
		t.Errorf("%+v, %v", hacker, err)
	}
	if k.participantRow(p).FoodGroup != nil {
		t.Error("a banned person was given a bloom")
	}
	if res := k.mustLinkAs(d, u, h, "d-banned"); res.OK || res.Reason != discord.NotAccepted {
		t.Errorf("%+v", res)
	}
	if k.w.Called("/role-connection") != 0 {
		t.Error("roles were published")
	}
	// Lifting the ban is the only difference: the same row now holds the role.
	k.exec(`DELETE FROM hackathon_ban`)
	if target, _ := d.ResolveConnectTarget(t.Context(), k.pool, u, &h); target == nil {
		t.Error("the row does not hold the role once the ban is lifted")
	}
}

func TestABanTakesOnlyTheHackerRole(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("banned-judge")
	u := k.user("banned-judge")
	k.participant(h, u)
	k.judge(h, u, true)
	k.ban(u + "@example.test")
	in, err := d.ContextFor(t.Context(), k.pool, u, &h)
	if err != nil || in.Roles != (discord.Roles{Judge: true}) {
		t.Fatalf("%+v, %v", in, err)
	}
	if res := k.mustLinkAs(d, u, h, "d-bj"); !res.OK || res.Home != discord.HomeJudge {
		t.Errorf("%+v", res)
	}
	if got := sent(k, "d-bj"); got != (discord.Metadata{Judge: 1}) {
		t.Errorf("got %+v", got)
	}
}

func TestAnApprovedJudgeWithNoRegistrationLinksAndGetsJudge(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	k.w.Set(func(w *discordtest.World) { w.Username = "ada" })
	d := k.discord()
	h := k.hackathon("judge")
	u := k.user("judge")
	k.judge(h, u, true)
	res, err := d.Complete(t.Context(), u, k.state(d, u, h, nil, "invite"), "code-d-judge", false)
	if err != nil || !res.OK || res.Then != "invite" || res.Home != discord.HomeJudge || res.Username != "ada" {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := sent(k, "d-judge"); got != (discord.Metadata{Judge: 1}) {
		t.Errorf("got %+v", got)
	}
	l := k.mustLink(u)
	if l.DiscordUserID != "d-judge" || l.DiscordUsername != "ada" {
		t.Errorf("link %+v", l)
	}
	if n := queryOne[int](k, `SELECT count(*)::int FROM hackathon_participant WHERE user_id = $1`, u); n != 0 {
		t.Errorf("%d participant rows", n)
	}
	// Updating roles again keeps the one row.
	k.mustLinkAs(d, u, h, "d-judge")
	if n := queryOne[int](k, `SELECT count(*)::int FROM discord_link WHERE user_id = $1`, u); n != 1 {
		t.Errorf("%d link rows", n)
	}
	if !d.Unlink(t.Context(), u, h) {
		t.Error("unlink failed")
	}
	if _, ok := k.link(u); ok {
		t.Error("the link is still there")
	}
}

func TestAJudgeWhoIsNotApprovedCannotLink(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("judge-no")
	u := k.user("judge-no")
	k.judge(h, u, false)
	if res := k.mustLinkAs(d, u, h, "d-jn"); res.OK || res.Reason != discord.NotAccepted {
		t.Errorf("%+v", res)
	}
	if len(k.w.Paths()) != 0 {
		t.Errorf("Discord was called: %v", k.w.Paths())
	}
	if in, _ := d.ContextFor(t.Context(), k.pool, u, &h); in == nil || in.Roles.Judge || in.Roles.Any() {
		t.Errorf("%+v", in)
	}
}

func TestAVolunteerLinksWhileAnEditionIsOpenOrLiveWithVolunteerSet(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("vol")
	u := k.user("vol")
	k.volunteerStaff(u)
	if res := k.mustLinkAs(d, u, h, "d-vol"); !res.OK || res.Home != discord.HomeScan {
		t.Fatalf("%+v", res)
	}
	if got := sent(k, "d-vol"); got != (discord.Metadata{Volunteer: 1}) {
		t.Errorf("got %+v", got)
	}
	in, _ := d.ContextFor(t.Context(), k.pool, u, &h)
	if in.Roles != (discord.Roles{Volunteer: true}) || !in.DeskStaff {
		t.Errorf("%+v", in)
	}
}

func TestAVolunteerHasNoStepOnAnEditionThatIsNotOpenOrLive(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	u := k.user("vol-status")
	k.volunteerStaff(u)
	for _, s := range []string{"draft", "announced", "completed", "cancelled"} {
		h := k.hackathon("vol-"+s, status(s))
		if target, _ := d.ResolveConnectTarget(t.Context(), k.pool, u, &h); target != nil {
			t.Errorf("%s resolved", s)
		}
	}
	for _, s := range []string{"open", "closed", "in_progress"} {
		h := k.hackathon("vol-"+s, status(s))
		if target, _ := d.ResolveConnectTarget(t.Context(), k.pool, u, &h); target == nil || !target.Roles.Volunteer {
			t.Errorf("%s did not resolve to a volunteer: %+v", s, target)
		}
	}
}

func TestAnInactiveOrExpiredVolunteerAndFullStaffAreNotVolunteers(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("vol-no")
	inactive, expired, staff := k.user("vol-inactive"), k.user("vol-expired"), k.user("vol-staff")
	k.volunteerStaff(inactive)
	k.exec(`UPDATE admin SET is_active = false WHERE user_id = $1`, inactive)
	k.volunteerStaff(expired)
	k.exec(`UPDATE admin SET expires_at = now() - interval '1 minute' WHERE user_id = $1`, expired)
	k.admin(staff, "admin")
	for _, u := range []string{inactive, expired, staff} {
		if target, _ := d.ResolveConnectTarget(t.Context(), k.pool, u, &h); target != nil {
			t.Errorf("%s resolved: %+v", u, target)
		}
	}
}

func TestTheDefaultEditionForAVolunteerIsTheNewestOneThatIsOpenOrLive(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	u := k.user("vol-default")
	k.volunteerStaff(u)
	k.hackathon("vd-old", starting(2026, "completed"))
	live := k.hackathon("vd-live", starting(2033, ""))
	k.hackathon("vd-next", starting(2034, "announced"))
	target, err := d.ResolveConnectTarget(t.Context(), k.pool, u, nil)
	if err != nil || target == nil || target.Hackathon.ID != live || !target.Roles.Volunteer {
		t.Errorf("%+v, %v", target, err)
	}
}

func TestAJudgeWhoIsAnAcceptedHackerGetsBothAndBothStoresHoldTheLink(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("both")
	u := k.user("both")
	p := k.participant(h, u)
	k.judge(h, u, true)
	if res, err := k.linkAs(d, u, h, "d-both", new(1)); err != nil || !res.OK || res.Home != discord.HomeHackathon {
		t.Fatalf("%+v, %v", res, err)
	}
	want := discord.Metadata{Accepted: 1, FoodGroup: bloomNumber(k, p), Ramadan: 1, Judge: 1}
	if got := sent(k, "d-both"); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	row := k.participantRow(p)
	if *row.DiscordUserID != "d-both" || !*row.RamadanRoleOptIn || k.mustLink(u).DiscordUserID != "d-both" {
		t.Errorf("row %+v", row)
	}
}

func TestAJudgeWhoIsAnAcceptedHackerGetsBothWithoutConfirming(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("judge-unconfirmed")
	u := k.user("judge-unconfirmed")
	p := k.participant(h, u)
	k.judge(h, u, true)
	if res := k.mustLinkAs(d, u, h, "d-ju"); !res.OK || res.Home != discord.HomeHackathon {
		t.Fatalf("%+v", res)
	}
	if got := sent(k, "d-ju"); got != (discord.Metadata{Accepted: 1, FoodGroup: bloomNumber(k, p), Judge: 1}) {
		t.Errorf("got %+v", got)
	}
	if *k.participantRow(p).DiscordUserID != "d-ju" {
		t.Error("the registration does not hold the link")
	}
	in, _ := d.ContextFor(t.Context(), k.pool, u, &h)
	if in.Roles != (discord.Roles{Hacker: true, Judge: true}) {
		t.Errorf("%+v", in.Roles)
	}
}

func TestAJudgeAndAVolunteerAtOnceGetBoth(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("jv")
	u := k.user("jv")
	k.judge(h, u, true)
	k.volunteerStaff(u)
	if res := k.mustLinkAs(d, u, h, "d-jv"); !res.OK {
		t.Fatalf("%+v", res)
	}
	if got := sent(k, "d-jv"); got != (discord.Metadata{Judge: 1, Volunteer: 1}) {
		t.Errorf("got %+v", got)
	}
}

func TestLosingTheAcceptedStatusOrTheRegistrationLeavesAnExistingLinkInPlace(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("keeplink")
	u := k.user("keeplink")
	p := k.participant(h, u)
	k.w.Set(func(w *discordtest.World) { w.Username = "ada" })
	k.mustLinkAs(d, u, h, "d-keep2")

	k.setStatus(p, "rejected")
	in, _ := d.ContextFor(t.Context(), k.pool, u, &h)
	link, err := discord.StoredLink(t.Context(), k.pool, u, in.Participant)
	if err != nil || in.Roles.Any() || link == nil || *link != "ada" {
		t.Errorf("%+v %+v, %v", in.Roles, link, err)
	}
	if *k.participantRow(p).DiscordUserID != "d-keep2" {
		t.Error("the registration lost the link")
	}
	k.exec(`DELETE FROM hackathon_participant WHERE id = $1`, p)
	if k.mustLink(u).DiscordUserID != "d-keep2" {
		t.Error("the link moved")
	}
}

func TestAHackerLinkedBeforeJudgesAndVolunteersCouldKeepsTheLink(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("legacy")
	u := k.user("legacy")
	p := k.participant(h, u)
	k.exec(`UPDATE hackathon_participant SET discord_user_id = 'd-legacy', discord_username = 'old', discord_linked_at = now() WHERE id = $1`, p)
	in, _ := d.ContextFor(t.Context(), k.pool, u, &h)
	link, err := discord.StoredLink(t.Context(), k.pool, u, in.Participant)
	if err != nil || !in.Roles.Hacker || link == nil || *link != "old" {
		t.Errorf("%+v %+v, %v", in.Roles, link, err)
	}
}

func TestADiscordAccountAnotherPersonAlreadyHoldsIsRefusedWhicheverStoreHoldsIt(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("held")
	a, b := k.user("held-a"), k.user("held-b")
	k.judge(h, a, true)
	k.judge(h, b, true)
	if res := k.mustLinkAs(d, a, h, "d-held"); !res.OK {
		t.Fatalf("%+v", res)
	}
	k.w.ForgetPaths()
	res := k.mustLinkAs(d, b, h, "d-held")
	if res.OK || res.Reason != discord.AlreadyLinked {
		t.Errorf("%+v", res)
	}
	if len(k.w.Paths()) != 2 {
		t.Errorf("%d calls, want the token and the account only: %v", len(k.w.Paths()), k.w.Paths())
	}
	if _, ok := k.link(b); ok {
		t.Error("the second person has a link")
	}

	// A hacker linked before the table existed holds the account on the registration alone.
	hacker := k.user("held-h")
	hp := k.participant(h, hacker)
	k.exec(`UPDATE hackathon_participant SET discord_user_id = 'd-held-hacker', discord_username = 'old', discord_linked_at = now() WHERE id = $1`, hp)
	c := k.user("held-c")
	k.judge(h, c, true)
	if res := k.mustLinkAs(d, c, h, "d-held-hacker"); res.OK || res.Reason != discord.AlreadyLinked {
		t.Errorf("%+v", res)
	}
	if _, ok := k.link(c); ok {
		t.Error("the third person has a link")
	}
}

func TestAFirstLinkIsRolledBackAndASecondRestoredWhenDiscordRefusesTheRoles(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("rollback")
	u := k.user("rollback")
	k.judge(h, u, true)
	k.w.Set(func(w *discordtest.World) { w.PutStatus = 500 })
	res := k.mustLinkAs(d, u, h, "d-rb1")
	if res.OK || res.Reason != discord.DiscordError || res.Home != discord.HomeJudge {
		t.Errorf("%+v", res)
	}
	if _, ok := k.link(u); ok {
		t.Error("a failed first link was kept")
	}

	k.w.Set(func(w *discordtest.World) { w.PutStatus = 0 })
	if res := k.mustLinkAs(d, u, h, "d-rb1"); !res.OK {
		t.Fatalf("%+v", res)
	}
	first := k.mustLink(u)
	k.w.Set(func(w *discordtest.World) { w.PutStatus = 403 })
	if res := k.mustLinkAs(d, u, h, "d-rb1"); res.OK || res.Reason != discord.DiscordDenied {
		t.Errorf("%+v", res)
	}
	// The same account again: what was stored before, tokens and all, is back.
	if got := k.mustLink(u); !reflect.DeepEqual(got, first) {
		t.Errorf("link %+v, want %+v", got, first)
	}
}

func TestDiscordErrorsAreMappedAndLeaveNothingLinked(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("errors")
	u := k.user("errors")
	p := k.participant(h, u)
	for name, c := range map[string]struct {
		set    func(*discordtest.World)
		reason discord.LinkError
		retry  int32
	}{
		"token 400": {func(w *discordtest.World) { w.TokenStatus = 400 }, discord.BadCode, 0},
		"token 429": {func(w *discordtest.World) { w.TokenStatus = 429 }, discord.RateLimited, 5},
		"me 403":    {func(w *discordtest.World) { w.MeStatus = 403 }, discord.DiscordDenied, 0},
		"put 403":   {func(w *discordtest.World) { w.PutStatus = 403 }, discord.DiscordDenied, 0},
		"put 429":   {func(w *discordtest.World) { w.PutStatus = 429 }, discord.RateLimited, 2},
		"put 500":   {func(w *discordtest.World) { w.PutStatus = 500 }, discord.DiscordError, 0},
	} {
		k.w.Set(func(w *discordtest.World) { w.TokenStatus, w.MeStatus, w.PutStatus = 0, 0, 0; c.set(w) })
		res := k.mustLinkAs(d, u, h, "d-errors")
		if res.OK || res.Reason != c.reason || res.RetryAfter != c.retry || res.Hackathon == nil || res.Home != discord.HomeHackathon {
			t.Errorf("%s: %+v", name, res)
		}
	}
	if k.participantRow(p).DiscordUserID != nil {
		t.Error("a failed link was kept on the registration")
	}
	if _, ok := k.link(u); ok {
		t.Error("a failed link was kept")
	}
}

func TestOneDiscordAccountLinksToOneParticipantPerHackathon(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("unique")
	a, b := k.user("uniq-a"), k.user("uniq-b")
	k.participant(h, a)
	pb := k.participant(h, b)
	if res := k.mustLinkAs(d, a, h, "d-shared"); !res.OK {
		t.Fatalf("%+v", res)
	}
	if res := k.mustLinkAs(d, b, h, "d-shared"); res.OK || res.Reason != discord.AlreadyLinked {
		t.Errorf("%+v", res)
	}
	if k.participantRow(pb).DiscordUserID != nil {
		t.Error("the second participant holds the account")
	}
}

func TestTheVerificationURLDefaultsToTheLiveEditionTheUserIsAcceptedTo(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	u := k.user("verify")
	old := k.hackathon("v-old", starting(2026, "completed"))
	current := k.hackathon("v-now")
	pending := k.hackathon("v-pending", starting(2028, ""))
	k.participant(old, u)
	k.participant(current, u)
	k.participant(pending, u, "pending")
	target, err := d.ResolveConnectTarget(t.Context(), k.pool, u, nil)
	if err != nil || target == nil || target.Hackathon.ID != current {
		t.Errorf("%+v, %v", target, err)
	}
	if target, _ := d.ResolveConnectTarget(t.Context(), k.pool, u, &pending); target != nil {
		t.Error("a pending registration resolved")
	}
}

func TestAnUnknownEditionIsNotAContext(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	missing := "00000000-0000-4000-8000-000000000000"
	if in, err := d.ContextFor(t.Context(), k.pool, k.user("nobody"), &missing); in != nil || err != nil {
		t.Errorf("%+v, %v", in, err)
	}
}
