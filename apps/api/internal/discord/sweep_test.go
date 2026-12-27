// ports: packages/api/src/.internal-tests/discord-link.db.test.ts (a batch that revokes more roles than one request can sync, the daily job cannot be starved)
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
