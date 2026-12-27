// ports: packages/api/src/.internal-tests/discord-link.db.test.ts (taking roles back: tokens, sync, unlink, the daily job, one person's changes taking turns)
package discord_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/discord/discordtest"
)

var zeros = discord.ZeroMetadata

func acct(tag string) string { return "d-" + tag }

// judgeAt is a user who is an approved judge of the edition, linked as an account of their own.
func (k *kit) linkedJudge(d *discord.Discord, h, tag string) (user, judge string) {
	k.t.Helper()
	user = k.user(tag)
	judge = k.judge(h, user, true)
	if res := k.mustLinkAs(d, user, h, acct(tag)); !res.OK {
		k.t.Fatalf("%s did not link: %+v", tag, res)
	}
	return user, judge
}

func expectLast(k *kit, account string, want discord.Metadata) {
	k.t.Helper()
	if got, ok := k.w.Last(account); !ok || got != want {
		k.t.Errorf("Discord holds %+v (written: %v) for %s, want %+v", got, ok, account, want)
	}
}

func TestTheTokensAreStoredEncryptedUnderThePersonAndNeverHandedBack(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("tok")
	u, _ := k.linkedJudge(d, h, "tok")
	row := k.mustLink(u)
	access, refresh := k.w.Issued()[0], k.w.Issued()[1]
	if row.AccessTokenEnc == nil || row.RefreshTokenEnc == nil || !strings.HasPrefix(*row.AccessTokenEnc, "v1.") || !strings.HasPrefix(*row.RefreshTokenEnc, "v1.") {
		t.Fatalf("row %+v", row)
	}
	if row.TokenExpiresAt == nil || row.TokenExpiresAt.Before(time.Now().Add(6*24*time.Hour)) {
		t.Errorf("expires %v", row.TokenExpiresAt)
	}
	stored := fmt.Sprintf("%+v %s %s", row, *row.AccessTokenEnc, *row.RefreshTokenEnc)
	if strings.Contains(stored, access) || strings.Contains(stored, refresh) {
		t.Error("a plain token is in the row")
	}
	if got, ok := discord.OpenToken(row.AccessTokenEnc, tokenSecret, u); !ok || got != access {
		t.Errorf("access opens as %q", got)
	}
	if got, ok := discord.OpenToken(row.RefreshTokenEnc, tokenSecret, u); !ok || got != refresh {
		t.Errorf("refresh opens as %q", got)
	}
	// Sealed for this person: on another row, or under another secret, it does not open.
	if _, ok := discord.OpenToken(row.AccessTokenEnc, tokenSecret, "someone-else"); ok {
		t.Error("opened for someone else")
	}
	if _, ok := discord.OpenToken(row.AccessTokenEnc, strings.Repeat("o", 40), u); ok {
		t.Error("opened under another secret")
	}
}

func TestRemovingSwitchingOffOrEndingAVolunteerTakesTheRoleBack(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("vol-rm")
	for tag, change := range map[string]string{
		"vol-a": `DELETE FROM admin WHERE id = $1`,
		"vol-b": `UPDATE admin SET is_active = false WHERE id = $1`,
		"vol-c": `UPDATE admin SET expires_at = now() - interval '1 second' WHERE id = $1`,
	} {
		u := k.user(tag)
		row := k.volunteerStaff(u)
		k.mustLinkAs(d, u, h, acct(tag))
		expectLast(k, acct(tag), discord.Metadata{Volunteer: 1})
		k.exec(change, row)
		d.SyncRoles(t.Context(), u)
		expectLast(k, acct(tag), zeros)
	}
}

func TestTheDailySweepZeroesAVolunteerWhoseTermRanOutOnce(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("vol-sweep")
	u := k.user("vol-sweep")
	row := k.volunteerStaff(u)
	k.mustLinkAs(d, u, h, acct("vol-sweep"))
	other := k.user("vol-sweep-live")
	k.volunteerStaff(other)
	k.mustLinkAs(d, other, h, acct("vol-sweep-live"))

	// Nothing has expired yet.
	if c, s := d.SweepExpired(t.Context(), discord.SweepOptions{}); c != 0 || s != 0 {
		t.Errorf("checked %d, synced %d", c, s)
	}
	k.exec(`UPDATE admin SET expires_at = now() - interval '1 second' WHERE id = $1`, row)
	before := k.w.PutCount()
	if c, s := d.SweepExpired(t.Context(), discord.SweepOptions{}); c != 1 || s != 1 {
		t.Errorf("checked %d, synced %d", c, s)
	}
	if got := k.w.PutCount() - before; got != 1 {
		t.Errorf("%d writes", got)
	}
	expectLast(k, acct("vol-sweep"), zeros)
	expectLast(k, acct("vol-sweep-live"), discord.Metadata{Volunteer: 1})
	// Zeroed, so the next run has nothing to do.
	if c, s := d.SweepExpired(t.Context(), discord.SweepOptions{}); c != 0 || s != 0 {
		t.Errorf("checked %d, synced %d", c, s)
	}
}

func TestAnApprovedApplicantWithNoStaffTierIsEligibleLinksAndThePutCarriesVolunteer(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("va-approved")
	u := k.user("va-approved")
	k.application(h, u, "approved")
	in, _ := d.ContextFor(t.Context(), k.pool, u, &h)
	if !in.Roles.Volunteer || in.Roles.Hacker || in.Roles.Judge || in.DeskStaff {
		t.Errorf("%+v", in)
	}
	// Not the check-in desk: the staff tier is what opens that.
	if res := k.mustLinkAs(d, u, h, acct("va-approved")); !res.OK || res.Home != discord.HomeVolunteer {
		t.Fatalf("%+v", res)
	}
	expectLast(k, acct("va-approved"), discord.Metadata{Volunteer: 1})
}

func TestAPendingApplicantIsNotEligibleAndCannotLink(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("va-pending")
	u := k.user("va-pending")
	k.application(h, u, "pending")
	if target, _ := d.ResolveConnectTarget(t.Context(), k.pool, u, &h); target != nil {
		t.Error("a pending applicant resolved")
	}
	if res := k.mustLinkAs(d, u, h, acct("va-pending")); res.OK || res.Reason != discord.NotAccepted {
		t.Errorf("%+v", res)
	}
	if k.w.PutCount() != 0 {
		t.Error("roles were published")
	}
}

func TestSomeoneWhoIsAJudgeAndAnApprovedVolunteerGetsBothFlagsInOneLink(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("va-both")
	u := k.user("va-both")
	k.judge(h, u, true)
	k.application(h, u, "approved")
	if res := k.mustLinkAs(d, u, h, acct("va-both")); !res.OK || res.Home != discord.HomeJudge {
		t.Fatalf("%+v", res)
	}
	expectLast(k, acct("va-both"), discord.Metadata{Judge: 1, Volunteer: 1})
}

func TestAnApprovedApplicationCountsFromTheAnnouncementUntilTheEditionIsOver(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	u := k.user("va-window")
	for _, s := range []string{"draft", "completed", "cancelled"} {
		h := k.hackathon("va-w-"+s, status(s))
		k.application(h, u, "approved")
		if target, _ := d.ResolveConnectTarget(t.Context(), k.pool, u, &h); target != nil {
			t.Errorf("%s resolved", s)
		}
	}
	if target, _ := d.ResolveConnectTarget(t.Context(), k.pool, u, nil); target != nil {
		t.Error("an edition was found for nothing")
	}
	announced := k.hackathon("va-w-announced", status("announced"))
	k.application(announced, u, "approved")
	target, _ := d.ResolveConnectTarget(t.Context(), k.pool, u, &announced)
	if target == nil || !target.Roles.Volunteer {
		t.Errorf("%+v", target)
	}
	if found, _ := d.ResolveConnectTarget(t.Context(), k.pool, u, nil); found == nil || found.Hackathon.ID != announced {
		t.Errorf("%+v", found)
	}
}

func TestABanTakesTheHackerAndVolunteerRolesBackOnTheNextSync(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("va-ban")
	u := k.user("va-ban")
	k.participant(h, u)
	k.application(h, u, "approved")
	k.mustLinkAs(d, u, h, acct("va-ban"))
	if got, _ := k.w.Last(acct("va-ban")); got.Accepted != 1 || got.Volunteer != 1 {
		t.Fatalf("%+v", got)
	}

	// A ban declines open applications, and the person's roles are marked pending in
	// the same change.
	k.ban(u + "@example.test")
	k.exec(`UPDATE hackathon_volunteer_application SET status = 'declined' WHERE user_id = $1`, u)
	k.mark(u)
	d.SyncRolesFor(t.Context(), []string{u}, 0)
	expectLast(k, acct("va-ban"), zeros)
}

// A change that marks the link pending while a sync is publishing keeps its mark,
// so the link is synced again with what that change did. That holds for a link
// that was already pending too, where the mark leaves roles_sig as it found it.
func TestAMarkMadeWhileASyncPublishesIsKept(t *testing.T) {
	t.Parallel()
	for _, pendingFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("already pending %v", pendingFirst), func(t *testing.T) {
			k := newKit(t)
			d := k.discord()
			h := k.hackathon("mark-mid")
			u, judge := k.linkedJudge(d, h, "mark-mid")
			k.setJudge(judge, false)
			if pendingFirst {
				k.mark(u)
			}
			k.w.Set(func(w *discordtest.World) { w.BeforePut = func() { k.mark(u) } })
			if got := d.SyncRoles(t.Context(), u); got != discord.Synced {
				t.Fatalf("sync: %s", got)
			}
			if sig := k.rolesSig(u); sig != nil {
				t.Errorf("the mark made during the sync was overwritten with %s", *sig)
			}
			if k.mustLink(u).SyncAttemptedAt == nil {
				t.Error("the try was not recorded")
			}
		})
	}
}

func TestUnlinkClearsTheRolesWithTheStoredTokenThenDeletesTheLink(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("unlink")
	u, _ := k.linkedJudge(d, h, "unlink")
	var linkedAtPut bool
	k.w.Set(func(w *discordtest.World) {
		w.BeforePut = func() { _, linkedAtPut = k.link(u) }
	})
	if !d.Unlink(t.Context(), u) {
		t.Fatal("unlink failed")
	}
	expectLast(k, acct("unlink"), zeros)
	if !linkedAtPut {
		t.Error("the link was gone before the roles were cleared")
	}
	if _, ok := k.link(u); ok {
		t.Error("the link is still there")
	}
}

func TestUnlinkAlsoClearsTheCopyOnTheRegistration(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("unlink-copy")
	u := k.user("unlink-copy")
	p := k.participant(h, u)
	k.mustLinkAs(d, u, h, acct("unlink-copy"))
	before := k.participantRow(p)
	if !d.Unlink(t.Context(), u) {
		t.Fatal("unlink failed")
	}
	after := k.participantRow(p)
	if after.DiscordUserID != nil || after.DiscordUsername != nil || after.DiscordLinkedAt != nil || after.RamadanRoleOptIn != nil {
		t.Errorf("%+v", after)
	}
	if after.FoodGroup == nil || *after.FoodGroup != *before.FoodGroup {
		t.Error("unlinking took the bloom")
	}
}

// Unlinking from one edition's page also clears the copy left on another
// edition's registration, which would still read as linked there.
func TestUnlinkClearsTheCopyOnEveryRegistration(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	u := k.user("unlink-all")
	earlier := k.participant(k.hackathon("unlink-all-a"), u)
	h := k.hackathon("unlink-all-b")
	k.participant(h, u)
	k.mustLinkAs(d, u, h, acct("unlink-all"))
	k.exec(`UPDATE hackathon_participant SET discord_user_id = $2, discord_username = $2, discord_linked_at = now() WHERE id = $1`, earlier, acct("unlink-all"))
	if !d.Unlink(t.Context(), u) {
		t.Fatal("unlink failed")
	}
	if got := k.participantRow(earlier); got.DiscordUserID != nil || got.DiscordUsername != nil || got.DiscordLinkedAt != nil {
		t.Errorf("the other edition still holds the link: %+v", got)
	}
}

func TestLinkingAnotherDiscordAccountFirstClearsTheRolesOnTheOldOne(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("relink")
	u, _ := k.linkedJudge(d, h, "relink-x")
	if res := k.mustLinkAs(d, u, h, acct("relink-y")); !res.OK {
		t.Fatalf("%+v", res)
	}
	expectLast(k, acct("relink-x"), zeros)
	expectLast(k, acct("relink-y"), discord.Metadata{Judge: 1})
	// X was cleared before Y was given anything.
	var order []string
	for _, p := range k.w.Puts() {
		order = append(order, fmt.Sprintf("%s:%d", p.Account, p.Metadata.Judge))
	}
	if want := "d-relink-x:1,d-relink-x:0,d-relink-y:1"; strings.Join(order, ",") != want {
		t.Errorf("order %v, want %s", order, want)
	}
	if k.mustLink(u).DiscordUserID != acct("relink-y") {
		t.Error("the link is not on Y")
	}
}

func TestTheLinkDoesNotMoveWhenTheOldAccountsRolesCannotBeCleared(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("relink-fail")
	u, _ := k.linkedJudge(d, h, "rf-x")
	k.w.Set(func(w *discordtest.World) { w.PutStatus = 500 })
	if res := k.mustLinkAs(d, u, h, acct("rf-y")); res.OK || res.Reason != discord.DiscordError {
		t.Errorf("%+v", res)
	}
	if k.mustLink(u).DiscordUserID != acct("rf-x") {
		t.Error("the link moved")
	}
	if len(k.w.PutsFor(acct("rf-y"))) != 0 {
		t.Error("the new account was given roles")
	}
}

func TestLinkingTheSameAccountAgainClearsNothing(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("relink-same")
	u, _ := k.linkedJudge(d, h, "rs")
	k.mustLinkAs(d, u, h, acct("rs"))
	var judge []int
	for _, p := range k.w.PutsFor(acct("rs")) {
		judge = append(judge, p.Metadata.Judge)
	}
	if fmt.Sprint(judge) != "[1 1]" {
		t.Errorf("%v", judge)
	}
}

func TestALinkMadeBeforeTokensWereKeptCannotBeClearedAndStillUnlinks(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("legacy-link")
	u := k.user("legacy-link")
	judge := k.judge(h, u, true)
	k.exec(`INSERT INTO discord_link (user_id, discord_user_id, discord_username) VALUES ($1, $2, 'old')`, u, acct("legacy"))
	k.setJudge(judge, false)
	if got := d.SyncRoles(t.Context(), u); got != discord.NoToken {
		t.Errorf("sync %s", got)
	}
	if k.w.PutCount() != 0 {
		t.Error("roles were published")
	}
	// It is set aside, not tried again every day.
	if sig := k.rolesSig(u); sig == nil || *sig != "unreachable" {
		t.Errorf("signature %v", sig)
	}
	if c, _ := d.SweepExpired(t.Context(), discord.SweepOptions{}); c != 0 {
		t.Errorf("the sweep took %d", c)
	}
	if !d.Unlink(t.Context(), u) {
		t.Error("unlink failed")
	}
	if _, ok := k.link(u); ok {
		t.Error("the link is still there")
	}
	if k.w.PutCount() != 0 {
		t.Error("roles were published")
	}
}

func TestAnExpiredAccessTokenIsRefreshedTheRotatedPairStoredAndTheNewOneUsed(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("refresh")
	u, judge := k.linkedJudge(d, h, "refresh")
	before := k.mustLink(u)
	k.expireToken(u)
	k.setJudge(judge, false)
	d.SyncRoles(t.Context(), u)
	if k.w.RefreshCalls() != 1 {
		t.Errorf("%d refreshes", k.w.RefreshCalls())
	}
	after := k.mustLink(u)
	if *after.RefreshTokenEnc == *before.RefreshTokenEnc || !after.TokenExpiresAt.After(time.Now()) {
		t.Errorf("the rotated pair was not stored: %+v", after)
	}
	newAccess, ok := discord.OpenToken(after.AccessTokenEnc, tokenSecret, u)
	if !ok || newAccess != k.w.Issued()[len(k.w.Issued())-2] {
		t.Errorf("stored access %q", newAccess)
	}
	if puts := k.w.Puts(); puts[len(puts)-1].Bearer != newAccess || puts[len(puts)-1].Metadata != zeros {
		t.Errorf("published %+v", k.w.Puts()[len(k.w.Puts())-1])
	}
}

func TestTheLinkIsDroppedWhenDiscordSaysTheConnectionWasWithdrawn(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("revoked")
	u := k.user("revoked")
	k.judge(h, u, true)
	p := k.participant(h, u)
	k.mustLinkAs(d, u, h, acct("revoked"))
	if *k.participantRow(p).DiscordUserID != acct("revoked") {
		t.Fatal("the registration is not linked")
	}
	k.exec(`UPDATE judge SET is_active = false WHERE user_id = $1`, u)
	k.expireToken(u)
	k.w.Set(func(w *discordtest.World) { w.RefreshFails = "invalid_grant" })
	if got := d.SyncRoles(t.Context(), u); got != discord.Revoked {
		t.Errorf("sync %s", got)
	}
	if _, ok := k.link(u); ok {
		t.Error("the link is still there")
	}
	if k.participantRow(p).DiscordUserID != nil {
		t.Error("the registration is still linked")
	}
}

func TestTheLinkIsKeptWhenARefreshFailsForAnotherReasonAndWhenTheSyncIsANoOp(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("refresh-500")
	u, judge := k.linkedJudge(d, h, "r500")
	k.expireToken(u)
	k.w.Set(func(w *discordtest.World) { w.RefreshFails = "500" })
	k.setJudge(judge, false)
	if got := d.SyncRoles(t.Context(), u); got != discord.Failed {
		t.Errorf("sync %s", got)
	}
	if _, ok := k.link(u); !ok {
		t.Fatal("the link was dropped")
	}
	k.w.Set(func(w *discordtest.World) { w.RefreshFails = "" })
	if got := d.SyncRoles(t.Context(), u); got != discord.Synced {
		t.Errorf("sync %s", got)
	}
	if got := d.SyncRoles(t.Context(), u); got != discord.Unchanged {
		t.Errorf("sync %s", got)
	}
	if n := len(k.w.PutsFor(acct("r500"))); n != 2 {
		t.Errorf("%d writes", n)
	}
}

func TestASyncNeverFailsIntoTheChangeThatTriggeredItAndNeverLogsATokenOrAnythingItDoesNotNeed(t *testing.T) {
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("nothrow")
	u, judge := k.linkedJudge(d, h, "nothrow")
	var logged bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	k.w.Set(func(w *discordtest.World) { w.Down = true })
	k.setJudge(judge, false)
	if got := d.SyncRoles(t.Context(), u); got != discord.Failed {
		t.Errorf("sync %s", got)
	}
	if !strings.Contains(logged.String(), "did not reach Discord") {
		t.Errorf("log %q", logged.String())
	}
	for _, token := range k.w.Issued() {
		if strings.Contains(logged.String(), token) {
			t.Errorf("the log holds a token: %s", token)
		}
	}
	// The sync is still owed.
	if k.rolesSig(u) != nil {
		t.Error("a sync that did not land reads as done")
	}
}

func TestNothingHappensWhenDiscordIsNotConfigured(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("off")
	u, _ := k.linkedJudge(d, h, "off")
	before := k.w.PutCount()
	off := k.discord(func(o *discord.Options) { o.Config = nil })
	if got := off.SyncRoles(t.Context(), u); got != discord.Off {
		t.Errorf("sync %s", got)
	}
	if k.w.PutCount() != before {
		t.Error("roles were published")
	}
	if off.Enabled() || off.Ready() || k.discord(func(o *discord.Options) { o.Secret = "" }).Ready() {
		t.Error("an unconfigured Discord is ready")
	}
}

func TestOnePersonsChangesTakeTurns(t *testing.T) {
	t.Parallel()
	t.Run("two syncs at once refresh the token once and neither drops the link", func(t *testing.T) {
		k := newKit(t)
		d := k.discord()
		h := k.hackathon("race-refresh")
		u, judge := k.linkedJudge(d, h, "race-refresh")
		k.expireToken(u)
		k.setJudge(judge, false)
		k.w.Set(func(w *discordtest.World) { w.RefreshDelay = 120 * time.Millisecond })

		var results [2]discord.SyncResult
		var wg sync.WaitGroup
		wg.Go(func() { results[0] = d.SyncRoles(t.Context(), u) })
		time.Sleep(20 * time.Millisecond)
		wg.Go(func() { results[1] = d.SyncRoles(t.Context(), u) })
		wg.Wait()

		if results != [2]discord.SyncResult{discord.Synced, discord.Unchanged} {
			t.Errorf("results %v", results)
		}
		if k.w.RefreshCalls() != 1 {
			t.Errorf("%d refreshes", k.w.RefreshCalls())
		}
		if sig := k.rolesSig(u); sig == nil || *sig != zeros.Signature() {
			t.Errorf("signature %v", sig)
		}
		expectLast(k, acct("race-refresh"), zeros)
	})

	t.Run("a sync that starts while another is publishing does not leave Discord behind the database", func(t *testing.T) {
		k := newKit(t)
		d := k.discord()
		h := k.hackathon("race-order")
		u, judge := k.linkedJudge(d, h, "race-order")
		k.setJudge(judge, false)

		// The first sync has read "no longer a judge" and is on its way to Discord.
		// While it is there the judge is approved again, and a second sync starts.
		var second sync.WaitGroup
		var once sync.Once
		k.w.Set(func(w *discordtest.World) {
			w.BeforePut = func() {
				once.Do(func() {
					k.setJudge(judge, true)
					second.Go(func() { d.SyncRoles(t.Context(), u) })
					time.Sleep(120 * time.Millisecond)
				})
			}
		})
		d.SyncRoles(t.Context(), u)
		second.Wait()

		// The approval is what Discord ends up with, and the database says so.
		expectLast(k, acct("race-order"), discord.Metadata{Judge: 1})
		if sig := k.rolesSig(u); sig == nil || *sig != (discord.Metadata{Judge: 1}).Signature() {
			t.Errorf("signature %v", sig)
		}
	})

	t.Run("an unlink that starts during a sync still leaves the old account cleared", func(t *testing.T) {
		k := newKit(t)
		d := k.discord()
		h := k.hackathon("race-unlink")
		u, judge := k.linkedJudge(d, h, "race-unlink")
		k.setJudge(judge, false)
		if got := d.SyncRoles(t.Context(), u); got != discord.Synced {
			t.Fatalf("sync %s", got)
		}
		// Approved again: the next sync publishes judge, slowly.
		k.setJudge(judge, true)

		var unlinking sync.WaitGroup
		var once sync.Once
		k.w.Set(func(w *discordtest.World) {
			w.BeforePut = func() {
				once.Do(func() {
					unlinking.Go(func() { d.Unlink(t.Context(), u) })
					time.Sleep(120 * time.Millisecond)
				})
			}
		})
		if got := d.SyncRoles(t.Context(), u); got != discord.Synced {
			t.Errorf("sync %s", got)
		}
		unlinking.Wait()
		if _, ok := k.link(u); ok {
			t.Error("the link is still there")
		}
		expectLast(k, acct("race-unlink"), zeros)
	})

	t.Run("linking another account while a sync runs clears the old one in order", func(t *testing.T) {
		k := newKit(t)
		d := k.discord()
		h := k.hackathon("race-relink")
		u, judge := k.linkedJudge(d, h, "race-rx")
		k.setJudge(judge, false)
		if got := d.SyncRoles(t.Context(), u); got != discord.Synced {
			t.Fatalf("sync %s", got)
		}
		k.setJudge(judge, true)

		var linking sync.WaitGroup
		var once sync.Once
		k.w.Set(func(w *discordtest.World) {
			w.BeforePut = func() {
				once.Do(func() {
					linking.Go(func() { k.mustLinkAs(d, u, h, acct("race-ry")) })
					time.Sleep(120 * time.Millisecond)
				})
			}
		})
		d.SyncRoles(t.Context(), u)
		linking.Wait()

		// X ends cleared and Y holds the role, whichever got there first.
		expectLast(k, acct("race-rx"), zeros)
		expectLast(k, acct("race-ry"), discord.Metadata{Judge: 1})
		if k.mustLink(u).DiscordUserID != acct("race-ry") {
			t.Error("the link is not on Y")
		}
	})
}
