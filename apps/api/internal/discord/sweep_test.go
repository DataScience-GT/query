// ports: packages/api/src/.internal-tests/discord-link.db.test.ts (a batch that revokes more roles than one request can sync, the daily job cannot be starved, flowers are assigned when someone is accepted)
package discord_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/discord/discordtest"
)

var hackerSig = discord.Metadata{Accepted: 1, FoodGroup: 4}.Signature()

type hacker struct{ user, participant, account string }

// linkedHackers is n hackers, each with a stored link and tokens, as if linked a while ago.
func (k *kit) linkedHackers(h string, n int, tag string) []hacker {
	k.t.Helper()
	people := make([]hacker, n)
	for i := range people {
		u := k.user(fmt.Sprintf("%s%d", tag, i))
		people[i] = hacker{u, k.participant(h, u), acct(fmt.Sprintf("%s%d", tag, i))}
		k.insertLink(u, people[i].account, linkOpts{sig: &hackerSig})
	}
	return people
}

func (k *kit) sigs(people []hacker) map[string]int {
	k.t.Helper()
	out := map[string]int{}
	for _, p := range people {
		if sig := k.rolesSig(p.user); sig == nil {
			out["pending"]++
		} else {
			out[*sig]++
		}
	}
	return out
}

func (k *kit) rejectAll(people []hacker) []string {
	k.t.Helper()
	var users []string
	for _, p := range people {
		k.setStatus(p.participant, "rejected")
		users = append(users, p.user)
	}
	// The change marks every one of them pending, in the same transaction.
	k.mark(users...)
	return users
}

func TestABatchMarksEveryLinkedPersonPendingSoNothingIsLeftLookingSynced(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("batch-down")
	people := k.linkedHackers(h, 150, "bd")
	if got := k.sigs(people); got[hackerSig] != 150 {
		t.Fatalf("%v", got)
	}

	// Discord is down, so no inline sync can land.
	k.w.Set(func(w *discordtest.World) { w.PutStatus = 500 })
	users := k.rejectAll(people)
	d.SyncRolesFor(t.Context(), users, 0)
	if got := k.sigs(people); got["pending"] != 150 {
		t.Errorf("after the change: %v", got)
	}
	if k.w.PutCount() != 0 {
		t.Error("roles were published")
	}

	// Discord is back: the daily job clears them, a run at a time.
	k.w.Set(func(w *discordtest.World) { w.PutStatus = 0 })
	for i, want := range [][2]int{{100, 100}, {50, 50}, {0, 0}} {
		if c, s := d.SweepExpired(t.Context(), discord.SweepOptions{Limit: 100}); c != want[0] || s != want[1] {
			t.Errorf("run %d: checked %d, synced %d", i, c, s)
		}
	}
	if got := k.sigs(people); got[zeros.Signature()] != 150 {
		t.Errorf("after the sweeps: %v", got)
	}
	for _, p := range people {
		expectLast(k, p.account, zeros)
	}
}

func TestABatchSyncsWhatOneRequestCanAndLeavesTheRestPendingForTheDailyJob(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("batch-up")
	people := k.linkedHackers(h, 150, "bu")
	users := k.rejectAll(people)
	d.SyncRolesFor(t.Context(), users, 0)

	// Whatever the request did not reach is pending, never still "accepted".
	got := k.sigs(people)
	if got[hackerSig] != 0 || got[zeros.Signature()] < 50 || got[zeros.Signature()]+got["pending"] != 150 {
		t.Errorf("after the request: %v", got)
	}
	if got[zeros.Signature()] > 100 {
		t.Errorf("one request synced %d, at most 100", got[zeros.Signature()])
	}
	for range 3 {
		d.SweepExpired(t.Context(), discord.SweepOptions{Limit: 100})
	}
	if got := k.sigs(people); got[zeros.Signature()] != 150 {
		t.Errorf("after the sweeps: %v", got)
	}
	for _, p := range people {
		expectLast(k, p.account, zeros)
	}
}

func TestABatchBudgetStopsTheRequestWhenItsTimeIsUp(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("batch-budget")
	people := k.linkedHackers(h, 30, "bb")
	users := k.rejectAll(people)
	k.w.Set(func(w *discordtest.World) { w.BeforePut = func() { time.Sleep(60 * time.Millisecond) } })
	d.SyncRolesFor(t.Context(), users, 150*time.Millisecond)
	got := k.sigs(people)
	if got[zeros.Signature()] == 0 || got[zeros.Signature()] >= 30 || got[zeros.Signature()]+got["pending"] != 30 {
		t.Errorf("%v", got)
	}
}

func TestABansPeopleAreMarkedPendingToo(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("batch-ban")
	people := k.linkedHackers(h, 1, "bb")
	k.w.Set(func(w *discordtest.World) { w.PutStatus = 500 })
	k.ban(people[0].user + "@example.test")
	k.mark(people[0].user)
	d.SyncRolesFor(t.Context(), []string{people[0].user}, 0)
	if k.rolesSig(people[0].user) != nil {
		t.Error("the banned person looks synced")
	}
}

func TestALinkWhoseTokensCannotBeOpenedLeavesTheSweepForGood(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	rotated := "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"
	var stuck []string
	for i := range 20 {
		u := k.user(fmt.Sprintf("nt%d", i))
		k.insertLink(u, acct(u), linkOpts{secret: rotated})
		stuck = append(stuck, u)
	}
	for i, want := range [][2]int{{15, 0}, {5, 0}, {0, 0}} {
		if c, s := d.SweepExpired(t.Context(), discord.SweepOptions{Limit: 15}); c != want[0] || s != want[1] {
			t.Errorf("run %d: checked %d, synced %d", i, c, s)
		}
	}
	// Every one was tried once and marked unreachable, so nothing is left to try.
	for _, u := range stuck {
		if sig := k.rolesSig(u); sig == nil || *sig != "unreachable" {
			t.Errorf("%s: %v", u, sig)
		}
	}
	if k.w.PutCount() != 0 {
		t.Error("roles were published")
	}
}

func TestTheDailyJobTakesAtMostItsLimitARunAndStopsWhenItsTimeIsUp(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	if discord.SweepBatch != 200 {
		t.Fatalf("SweepBatch is %d", discord.SweepBatch)
	}
	var pending []string
	for i := range 20 {
		u := k.user(fmt.Sprintf("cap%d", i))
		k.insertLink(u, acct(u), linkOpts{})
		pending = append(pending, u)
	}
	if c, s := d.SweepExpired(t.Context(), discord.SweepOptions{Limit: 15}); c != 15 || s != 15 {
		t.Errorf("checked %d, synced %d", c, s)
	}

	// Five are left; Discord answers slowly, and the run has 150 ms.
	k.w.Set(func(w *discordtest.World) { w.BeforePut = func() { time.Sleep(100 * time.Millisecond) } })
	checked, _ := d.SweepExpired(t.Context(), discord.SweepOptions{Budget: 150 * time.Millisecond})
	if checked < 1 || checked >= 5 {
		t.Errorf("checked %d", checked)
	}
	left := 0
	for _, u := range pending {
		if k.rolesSig(u) == nil {
			left++
		}
	}
	if left != 5-checked {
		t.Errorf("%d left, want %d", left, 5-checked)
	}

	// What it did not reach is still owed, and the next run finishes it.
	k.w.Set(func(w *discordtest.World) { w.BeforePut = nil })
	if c, s := d.SweepExpired(t.Context(), discord.SweepOptions{}); c != left || s != left {
		t.Errorf("checked %d, synced %d, want %d", c, s, left)
	}
}

func TestThirtyLinksThatKeepFailingDoNotKeepARealExpiredVolunteerWaiting(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	k.w.Set(func(w *discordtest.World) { w.RefreshFails = "500" })
	var stuck []string
	for i := range 30 {
		u := k.user(fmt.Sprintf("fl%d", i))
		k.insertLink(u, acct(u), linkOpts{expired: true})
		stuck = append(stuck, u)
	}
	volunteer := k.user("fl-vol")
	sig := "a0f0r0j0v1"
	k.insertLink(volunteer, acct("fl-vol"), linkOpts{sig: &sig})
	k.exec(`INSERT INTO admin (user_id, role, expires_at) VALUES ($1, 'volunteer', now() - interval '1 minute')`, volunteer)

	attempts := func() map[string]time.Time {
		out := map[string]time.Time{}
		for _, u := range stuck {
			if at := k.mustLink(u).SyncAttemptedAt; at != nil {
				out[u] = *at
			}
		}
		return out
	}
	// Each run takes the 15 tried longest ago (never-tried first), so the 31 are
	// all reached in three runs, whatever order they sit in.
	seen := map[string]bool{}
	for range 3 {
		before := attempts()
		if c, _ := d.SweepExpired(t.Context(), discord.SweepOptions{Limit: 15}); c > 15 {
			t.Errorf("checked %d", c)
		}
		for u, at := range attempts() {
			if !at.Equal(before[u]) {
				seen[u] = true
			}
		}
	}
	if len(seen) != 30 {
		t.Errorf("%d of 30 were tried", len(seen))
	}
	// The volunteer was served, ahead of the links that only ever fail.
	if got := k.rolesSig(volunteer); got == nil || *got != "a0f0r0j0v0" {
		t.Errorf("volunteer signature %v", got)
	}
	expectLast(k, acct("fl-vol"), zeros)
	// The failing ones are still owed a sync; nothing marked them done.
	for _, u := range stuck {
		if k.rolesSig(u) != nil {
			t.Errorf("%s is marked done", u)
		}
	}
}

// Volunteers whose staff term ended but who volunteer at a live edition keep the
// role, so the daily job finds nothing to change for them. They must not fill
// every run ahead of a link that is owed a sync.
func TestVolunteersWhoKeepTheRoleDoNotHoldUpTheDailyJob(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	d := k.discord()
	h := k.hackathon("sweep-kept")
	kept := discord.Metadata{Volunteer: 1}.Signature()
	// They were tried before the owed link was, so they come first.
	longAgo := time.Now().Add(-48 * time.Hour)
	for i := range 20 {
		u := k.user(fmt.Sprintf("sk%d", i))
		k.insertLink(u, acct(u), linkOpts{sig: &kept, attempted: &longAgo})
		k.exec(`INSERT INTO admin (user_id, role, expires_at) VALUES ($1, 'volunteer', now() - interval '1 minute')`, u)
		k.application(h, u, "approved")
	}
	owed := k.linkedHackers(h, 1, "sk-owed")[0]
	k.rejectAll([]hacker{owed})
	k.exec(`UPDATE discord_link SET sync_attempted_at = now() - interval '1 day' WHERE user_id = $1`, owed.user)

	for range 2 {
		d.SweepExpired(t.Context(), discord.SweepOptions{Limit: 15})
	}
	if got := k.rolesSig(owed.user); got == nil || *got != zeros.Signature() {
		t.Errorf("the owed link is %v after two runs", got)
	}
}

func accepted(k *kit, h string, n int, tag string) []string {
	k.t.Helper()
	var ids []string
	for i := range n {
		ids = append(ids, k.participant(h, k.user(fmt.Sprintf("%s%d", tag, i)), "pending"))
	}
	return ids
}

func bloomSizes(k *kit, ids []string) []int {
	k.t.Helper()
	counts := map[string]int{}
	for _, id := range ids {
		key := k.participantRow(id).FoodGroup
		if key == nil || discord.BloomByKey(key) == nil {
			k.t.Fatalf("participant %s has no bloom", id)
		}
		counts[*key]++
	}
	sizes := make([]int, len(discord.Blooms))
	for i, b := range discord.Blooms {
		sizes[i] = counts[b.Key]
	}
	return sizes
}

func spread(sizes []int) int {
	return max(sizes[0], sizes[1], sizes[2], sizes[3], sizes[4], sizes[5], sizes[6], sizes[7]) -
		min(sizes[0], sizes[1], sizes[2], sizes[3], sizes[4], sizes[5], sizes[6], sizes[7])
}

func TestAcceptingOneParticipantGivesThemABloom(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	h := k.hackathon("auto-one")
	ids := accepted(k, h, 1, "ao")
	discord.AutoAssignBlooms(t.Context(), k.pool, h)
	if k.participantRow(ids[0]).FoodGroup != nil {
		t.Fatal("a pending participant has a bloom")
	}
	k.setStatus(ids[0], "approved")
	discord.AutoAssignBlooms(t.Context(), k.pool, h)
	bloomSizes(k, ids)
}

func TestAWaveAndABulkStatusChangeGiveEveryoneABloomEvenly(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	h := k.hackathon("auto-bulk")
	ids := accepted(k, h, 21, "ab")
	for _, id := range ids[:13] {
		k.setStatus(id, "approved")
	}
	discord.AutoAssignBlooms(t.Context(), k.pool, h)
	if s := spread(bloomSizes(k, ids[:13])); s > 1 {
		t.Errorf("the wave spread %d", s)
	}
	for _, id := range ids[13:] {
		if k.participantRow(id).FoodGroup != nil {
			t.Error("someone not accepted has a bloom")
		}
		k.setStatus(id, "approved")
	}
	discord.AutoAssignBlooms(t.Context(), k.pool, h)
	sizes := bloomSizes(k, ids)
	if total := sizes[0] + sizes[1] + sizes[2] + sizes[3] + sizes[4] + sizes[5] + sizes[6] + sizes[7]; total != 21 || spread(sizes) > 1 {
		t.Errorf("sizes %v", sizes)
	}
}

func TestAcceptingAnyoneBackfillsThoseAcceptedEarlierWithoutABloom(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	h := k.hackathon("auto-backfill")
	var earlier []string
	for i := range 11 {
		status := "approved"
		if i%3 == 0 {
			status = "checked_in"
		}
		earlier = append(earlier, k.participant(h, k.user(fmt.Sprintf("abf%d", i)), status))
	}
	newcomer := accepted(k, h, 1, "abf-new")
	k.setStatus(newcomer[0], "approved")
	discord.AutoAssignBlooms(t.Context(), k.pool, h)
	sizes := bloomSizes(k, append(earlier, newcomer...))
	if total := sizes[0] + sizes[1] + sizes[2] + sizes[3] + sizes[4] + sizes[5] + sizes[6] + sizes[7]; total != 12 || spread(sizes) > 1 {
		t.Errorf("sizes %v", sizes)
	}
}

func TestPendingWaitlistedAndRejectedPeopleNeverGetABloom(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	h := k.hackathon("auto-never")
	var never []string
	for _, status := range []string{"pending", "waitlisted", "rejected"} {
		never = append(never, k.participant(h, k.user("an-"+status), status))
	}
	seated := accepted(k, h, 3, "an-a")
	for _, id := range seated {
		k.setStatus(id, "approved")
	}
	discord.AutoAssignBlooms(t.Context(), k.pool, h)
	for _, id := range never {
		if k.participantRow(id).FoodGroup != nil {
			t.Error("someone not accepted has a bloom")
		}
	}
	bloomSizes(k, seated)
}

func TestABloomSomeoneAlreadyHasIsNeverChanged(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	h := k.hackathon("auto-keep")
	// Piled onto one flower, far from balanced: a rebalance would move them.
	var held []string
	for i := range 6 {
		p := k.participant(h, k.user(fmt.Sprintf("ak%d", i)))
		k.exec(`UPDATE hackathon_participant SET food_group = 'rose' WHERE id = $1`, p)
		held = append(held, p)
	}
	others := accepted(k, h, 16, "ak-o")
	for _, id := range others {
		k.setStatus(id, "approved")
	}
	discord.AutoAssignBlooms(t.Context(), k.pool, h)
	for _, id := range held {
		if got := k.participantRow(id).FoodGroup; got == nil || *got != "rose" {
			t.Errorf("a bloom was changed to %v", got)
		}
	}
	// Every newcomer has a flower, and they fill the other flowers first.
	sizes := bloomSizes(k, others)
	if sizes[7] != 0 {
		t.Errorf("sizes %v: rose was filled before the others", sizes)
	}
}
