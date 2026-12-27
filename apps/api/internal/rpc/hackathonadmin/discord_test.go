// ports: packages/api/src/.internal-tests/discord-link.db.test.ts (taking roles back: a hacker moved out of the accepted statuses or banned, a ban declining volunteer applications, a batch that revokes more roles than one request can sync, a status change that gives a role, a returning hacker accepted for a new edition)
package hackathonadmin_test

import (
	"fmt"
	"testing"

	domain "github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/discord/discordtest"
)

var zeros = domain.ZeroMetadata

func account(tag string) string { return "d-" + tag }

// expectLast is what Discord holds for the account the tag linked as.
func (r *rig) expectLast(tag string, want domain.Metadata) {
	r.t.Helper()
	if got, ok := r.world.Last(account(tag)); !ok || got != want {
		r.t.Errorf("Discord holds %+v (written: %v) for %s, want %+v", got, ok, tag, want)
	}
}

// linkedHacker is an accepted hacker with a stored link, as if linked a while ago.
func (r *rig) linkedHacker(h, tag string) (user, participant string) {
	r.t.Helper()
	user = r.user(tag)
	participant = r.participant(h, user, "approved")
	r.link(user, h, tag, nil)
	return user, participant
}

func (r *rig) judge(h, user string) {
	r.t.Helper()
	r.exec(`INSERT INTO judge (user_id, hackathon_id, name, email, is_active) VALUES ($1, $2, 'Judge', $3, true)`, user, h, user+"@example.test")
}

func TestAHackerMovedOutOfTheAcceptedStatusesOrBannedLosesTheHackerRoles(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("out-admin", "admin")
	h := r.hackathon("out")

	_, pa := r.linkedHacker(h, "out-a")
	r.expectLast("out-a", domain.Metadata{Accepted: 1, FoodGroup: int(domain.BloomByKey(r.bloom(pa)).Number)})
	r.update(t, admin, h, pa, "waitlisted")
	r.expectLast("out-a", zeros)

	_, pb := r.linkedHacker(h, "out-b")
	r.batch(t, admin, h, "rejected", pb)
	r.expectLast("out-b", zeros)

	d, _ := r.linkedHacker(h, "out-d")
	r.ban(t, admin, d[len("ha-"):]+"@example.test", "Testing the ban")
	r.expectLast("out-d", zeros)
}

func TestAHackerWhoIsAlsoAJudgeKeepsJudgeWhenTheHackerSideGoes(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("both-admin", "admin")
	h := r.hackathon("both")
	u, p := r.linkedHacker(h, "both")
	r.judge(h, u)
	r.d.SyncRoles(t.Context(), u)
	if got, _ := r.world.Last(account("both")); got.Accepted != 1 || got.Judge != 1 {
		t.Fatalf("before: %+v", got)
	}
	r.update(t, admin, h, p, "rejected")
	r.expectLast("both", domain.Metadata{Judge: 1})
}

// A ban declines the person's open applications and takes the role back, and
// leaves a finished edition alone.
func TestABanDeclinesVolunteerApplicationsAndTakesTheRoleBack(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("va-admin", "admin")
	h := r.hackathon("va-ban")
	done := r.hackathon("va-ban-done", ended)
	u := r.user("va-ban")
	app := func(h string) {
		r.exec(`INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers) VALUES ($1, $2, 'approved', 'in_person', '{}')`, u, h)
	}
	app(h)
	r.link(u, h, "va-ban", nil)
	r.expectLast("va-ban", domain.Metadata{Volunteer: 1})
	// The record of an edition that is over stays as it was.
	app(done)

	r.ban(t, admin, "va-ban@example.test", "Testing the ban")
	r.expectLast("va-ban", zeros)
	status := func(h string) string {
		return one[string](r, `SELECT status FROM hackathon_volunteer_application WHERE user_id = $1 AND hackathon_id = $2`, u, h)
	}
	if status(h) != "declined" || status(done) != "approved" {
		t.Errorf("open %s, finished %s", status(h), status(done))
	}
}

// A status change that gives a role is synced too, single or in a batch.
func TestAStatusChangeThatGivesARoleIsSyncedSingleOrInABatch(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("up-admin", "admin")
	h := r.hackathon("up")
	waitlisted := func(tag string) string {
		u := r.user(tag)
		r.judge(h, u)
		// Waitlisted for now: no hacker role until an organizer accepts them.
		p := r.participant(h, u, "waitlisted")
		r.link(u, h, tag, nil)
		r.expectLast(tag, domain.Metadata{Judge: 1})
		return p
	}

	r.update(t, admin, h, waitlisted("up-single"), "approved")
	if got, _ := r.world.Last(account("up-single")); got.Accepted != 1 || got.Judge != 1 || got.FoodGroup < 1 {
		t.Errorf("single: %+v", got)
	}
	r.batch(t, admin, h, "approved", waitlisted("up-batch"))
	if got, _ := r.world.Last(account("up-batch")); got.Accepted != 1 || got.Judge != 1 || got.FoodGroup < 1 {
		t.Errorf("batch: %+v", got)
	}
}

// sigs is the roles each person's link last told Discord about, and "pending" for a
// link that is owed a sync.
func (r *rig) sigs(users []string) map[string]string {
	r.t.Helper()
	rows, err := r.pool.Query(r.t.Context(), `SELECT user_id, coalesce(roles_sig, 'pending') FROM discord_link WHERE user_id = ANY($1)`, users)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var user, sig string
		if err := rows.Scan(&user, &sig); err != nil {
			r.t.Fatal(err)
		}
		out[user] = sig
	}
	return out
}

// A batch that revokes more roles than one request can sync: every linked person
// is marked pending in the same change, so nothing is left looking synced, and the
// daily job clears whoever the request did not reach.
func TestABatchThatRevokesMoreRolesThanOneRequestCanSync(t *testing.T) {
	t.Parallel()
	const people = 150
	// people hackers, each with a stored link and tokens, as if linked a while ago.
	setup := func(t *testing.T, tag string) (r *rig, admin, hackathon string, participants, users []string) {
		r = newRig(t, nil)
		admin, hackathon = r.staff(tag+"-admin", "admin"), r.hackathon(tag)
		for i := range people {
			u, p := r.linkedHacker(hackathon, fmt.Sprintf("%s%d", tag, i))
			users, participants = append(users, u), append(participants, p)
		}
		return r, admin, hackathon, participants, users
	}
	sweep := func(r *rig) (checked, synced int) {
		return r.d.SweepExpired(t.Context(), domain.SweepOptions{Limit: 100})
	}

	t.Run("marks every linked person pending in the same change, so nothing is left looking synced", func(t *testing.T) {
		r, admin, h, participants, users := setup(t, "bd")
		before := r.sigs(users)
		// Discord is down, so no inline sync can land.
		r.world.Set(func(w *discordtest.World) { w.PutStatus = 500 })
		written := r.world.PutCount()
		r.batch(t, admin, h, "rejected", participants...)
		for user, sig := range r.sigs(users) {
			if sig != "pending" {
				t.Fatalf("%s is %s after the batch, was %s", user, sig, before[user])
			}
		}
		if n := r.world.PutCount() - written; n != 0 {
			t.Errorf("%d writes reached a Discord that was down", n)
		}

		// Discord is back: the daily job clears them, a run at a time.
		r.world.Set(func(w *discordtest.World) { w.PutStatus = 200 })
		for _, want := range [][2]int{{100, 100}, {50, 50}, {0, 0}} {
			if checked, synced := sweep(r); checked != want[0] || synced != want[1] {
				t.Errorf("a sweep checked %d and synced %d, want %v", checked, synced, want)
			}
		}
		for user, sig := range r.sigs(users) {
			if sig == "pending" || sig == before[user] {
				t.Errorf("%s is %s", user, sig)
			}
		}
		for i := range people {
			r.expectLast(fmt.Sprintf("bd%d", i), zeros)
		}
	})

	t.Run("syncs what one request can and leaves the rest pending for the daily job", func(t *testing.T) {
		r, admin, h, participants, users := setup(t, "bu")
		before := r.sigs(users)
		r.batch(t, admin, h, "rejected", participants...)
		// Whatever the request did not reach is pending, never still "accepted".
		synced, pending := 0, 0
		for user, sig := range r.sigs(users) {
			switch sig {
			case before[user]:
				t.Fatalf("%s still looks accepted", user)
			case "pending":
				pending++
			default:
				synced++
			}
		}
		if synced < 50 || synced > 100 || synced+pending != people {
			t.Errorf("%d synced, %d pending", synced, pending)
		}
		for range 3 {
			sweep(r)
		}
		for user, sig := range r.sigs(users) {
			if sig == "pending" {
				t.Errorf("%s is still owed a sync", user)
			}
		}
		for i := range people {
			r.expectLast(fmt.Sprintf("bu%d", i), zeros)
		}
	})
}

func TestABanMarksTheLinkOfEveryoneItTouchesPendingToo(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("batch-ban-admin", "admin")
	h := r.hackathon("batch-ban")
	u, _ := r.linkedHacker(h, "bb")
	r.world.Set(func(w *discordtest.World) { w.PutStatus = 500 })
	r.ban(t, admin, "bb@example.test", "Testing the ban")
	if got := r.sigs([]string{u})[u]; got != "pending" {
		t.Errorf("the link is %s", got)
	}
}

// A returning hacker accepted for a new edition: linked at an earlier edition,
// whose end zeroed their roles, then applying again. A link belongs to the person,
// so it is already there when the new application is accepted.
func (r *rig) returning(tags ...string) (admin, hackathon string, users []string) {
	r.t.Helper()
	old, h := r.hackathon("ret-old"), r.hackathon("ret-now")
	admin = r.staff("ret-admin", "admin")
	for _, tag := range tags {
		u := r.user(tag)
		r.participant(old, u, "approved")
		r.link(u, old, tag, nil)
		users = append(users, u)
	}
	r.exec(`UPDATE hackathon SET status = 'completed' WHERE id = $1`, old)
	for i, u := range users {
		r.d.SyncRoles(r.t.Context(), u)
		r.expectLast(tags[i], zeros)
	}
	return admin, h, users
}

func TestAnAcceptanceWaveAndAMassAcceptanceSyncAReturningHackerAtOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin, h, users := r.returning("ret-wave", "ret-mass")

	r.participant(h, users[0], "pending")
	r.wave(t, admin, h, 1)
	if got, _ := r.world.Last(account("ret-wave")); got.Accepted != 1 || got.FoodGroup < 1 {
		t.Errorf("a wave: %+v", got)
	}

	second := r.participant(h, users[1], "pending")
	r.mass(t, admin, h, false, second)
	if got, _ := r.world.Last(account("ret-mass")); got.Accepted != 1 || got.FoodGroup < 1 {
		t.Errorf("a mass acceptance: %+v", got)
	}
}

// Both leave the link owing a sync when the request cannot reach Discord: no inline
// sync runs, as when the request is out of time, and only the debt the acceptance
// itself recorded is left for the daily job.
func TestAWaveAndAMassAcceptanceLeaveTheLinkOwingASyncWhenDiscordIsNotReached(t *testing.T) {
	t.Parallel()
	on := newRig(t, nil)
	admin, h, users := on.returning("ret-off-wave", "ret-off-mass")
	for user, sig := range on.sigs(users) {
		if sig == "pending" {
			t.Fatalf("%s is already owed a sync", user)
		}
	}
	// The same database and fake, served by a Discord that is not configured.
	off := start(t, on.pool, on.world, domain.New(on.pool, domain.Options{}), nil)

	off.participant(h, users[0], "pending")
	off.wave(t, admin, h, 1)
	second := off.participant(h, users[1], "pending")
	off.mass(t, admin, h, false, second)
	for user, sig := range on.sigs(users) {
		if sig != "pending" {
			t.Errorf("%s is %s", user, sig)
		}
	}
}
