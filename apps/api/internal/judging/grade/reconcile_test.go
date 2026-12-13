// ports: packages/api/src/services/judging/evaluation-store.test.ts (reconcileDueDrafts, graded once)
package grade_test

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

var (
	deadline = at("2026-04-18T15:00:00Z")
	after    = at("2026-04-18T15:05:00Z")
)

// dueWorld is an edition with one scheduled challenge, a rubric of one rating and one
// optional response, and drafts whose presentation deadline has passed.
type dueWorld struct {
	*world
	challenge, rating, response, schedule string
	appointments                          map[string]string
}

func newDueWorld(t *testing.T) *dueWorld {
	w := newWorld(t)
	d := &dueWorld{world: w, appointments: map[string]string{}}
	d.challenge = w.challenge("General", "scheduled", true, nil)
	d.rating = w.rubric("rating", "Impact", true, nil, 0)
	d.response = w.rubric("response", "Feedback", false, nil, 1)
	d.schedule = w.schedule(2, 6)
	return d
}

func (d *dueWorld) room(name string) string { return d.world.room(d.challenge, name) }

func (d *dueWorld) newEntry() string { return d.entry("Project", d.challenge) }

// due is a draft of the entry by the judge, past its deadline, holding ratings and
// responses as jsonb text. Every judge's draft of one entry shares its appointment.
func (d *dueWorld) due(judge, entry string, at time.Time, ratings, responses string) string {
	if _, ok := d.appointments[entry]; !ok {
		d.appointments[entry] = d.appointment(d.schedule, entry, d.challenge, d.room("Table "+entry), at.Add(-8*time.Minute), at, nil)
	}
	appointment := d.appointments[entry]
	return d.draft(draftOf{judge: judge, entry: entry, challenge: d.challenge, appointment: &appointment, ratings: ratings, responses: responses, deadline: &at, updatedAt: at.Add(-time.Minute)})
}

func (d *dueWorld) rated(value int) string { return fmt.Sprintf(`{%q: %d}`, d.rating, value) }

func (d *dueWorld) reconcile() error {
	return grade.ReconcileDueDrafts(d.t.Context(), d.pool, d.hack, after)
}

func (d *dueWorld) drafts(entry string) (total, withDeadline int) {
	d.t.Helper()
	return d.count(`SELECT count(*) FROM judging_evaluation_draft WHERE entry_id = $1`, entry),
		d.count(`SELECT count(*) FROM judging_evaluation_draft WHERE entry_id = $1 AND deadline_at IS NOT NULL`, entry)
}

func TestReconcileDueDrafts(t *testing.T) {
	t.Parallel()
	t.Run("opens no transaction when nothing is due", func(t *testing.T) {
		d := newDueWorld(t)
		entry, judge := d.newEntry(), d.judge("member", "Ada")
		// A draft with its deadline still ahead, and one with no deadline.
		later := after.Add(time.Hour)
		d.due(judge, entry, later, d.rated(4), "")
		other := d.newEntry()
		d.draft(draftOf{judge: judge, entry: other, challenge: d.challenge, ratings: d.rated(4)})

		db := newRecordingDB(d.pool)
		if err := grade.ReconcileDueDrafts(t.Context(), db, d.hack, after); err != nil {
			t.Fatal(err)
		}
		if db.begins.Load() != 0 {
			t.Errorf("began %d transactions", db.begins.Load())
		}
	})

	t.Run("submits a due draft for a project nobody has graded", func(t *testing.T) {
		d := newDueWorld(t)
		entry, judge := d.newEntry(), d.judge("member", "Ada")
		d.due(judge, entry, deadline, d.rated(4), fmt.Sprintf(`{%q: {"value": " Clear demo. ", "isPublic": false}}`, d.response))

		if err := d.reconcile(); err != nil {
			t.Fatal(err)
		}

		var submittedAt, autoAt time.Time
		var complete bool
		var revision int
		if err := d.pool.QueryRow(t.Context(), `SELECT submitted_at, auto_submitted_at, is_complete, revision FROM judging_evaluation WHERE entry_id = $1 AND judge_id = $2`, entry, judge).
			Scan(&submittedAt, &autoAt, &complete, &revision); err != nil {
			t.Fatal(err)
		}
		// Submitted as of its deadline, marked as submitted for the judge.
		if !submittedAt.Equal(deadline) || !autoAt.Equal(deadline) || !complete || revision != 1 {
			t.Errorf("submitted %v, auto %v, complete %v, revision %d", submittedAt, autoAt, complete, revision)
		}
		if total, _ := d.drafts(entry); total != 0 {
			t.Errorf("%d drafts left", total)
		}
		if d.count(`SELECT count(*) FROM judging_evaluation_rating WHERE value = 4 AND item_id = $1`, d.rating) != 1 ||
			d.count(`SELECT count(*) FROM judging_evaluation_response WHERE value = 'Clear demo.' AND is_public`) != 1 ||
			d.count(`SELECT count(*) FROM judging_evaluation_revision WHERE revision = 1 AND snapshot->>'auto' = 'true'`) != 1 {
			t.Error("the ratings, response and revision snapshot were not written")
		}
		// The first result of a scheduled presentation stamps the schedule.
		if d.count(`SELECT count(*) FROM judging_schedule WHERE id = $1 AND first_result_at = $2`, d.schedule, deadline) != 1 {
			t.Error("the schedule was not stamped")
		}
	})

	t.Run("keeps a draft when another judge already graded the project", func(t *testing.T) {
		d := newDueWorld(t)
		entry, mine, theirs := d.newEntry(), d.judge("member", "Ada"), d.judge("member", "Bo")
		d.evaluation(theirs, entry, d.challenge)
		draft := d.due(mine, entry, deadline, d.rated(4), "")

		if err := d.reconcile(); err != nil {
			t.Fatal(err)
		}

		if d.count(`SELECT count(*) FROM judging_evaluation WHERE entry_id = $1`, entry) != 1 {
			t.Error("a second evaluation was written")
		}
		// The answers stay; only the deadline goes.
		if d.count(`SELECT count(*) FROM judging_evaluation_draft WHERE id = $1 AND deadline_at IS NULL AND ratings->>$2 = '4'`, draft, d.rating) != 1 {
			t.Error("the draft did not keep its answers and lose its deadline")
		}
	})

	t.Run("keeps a due draft with nothing in it, from a judge who only opened the project", func(t *testing.T) {
		d := newDueWorld(t)
		entry := d.newEntry()
		d.due(d.judge("member", "Ada"), entry, deadline, "{}", "{}")

		if err := d.reconcile(); err != nil {
			t.Fatal(err)
		}

		total, withDeadline := d.drafts(entry)
		if d.count(`SELECT count(*) FROM judging_evaluation`) != 0 || total != 1 || withDeadline != 0 {
			t.Errorf("%d drafts, %d with a deadline", total, withDeadline)
		}
	})

	t.Run("still submits a due draft with only a written response in it", func(t *testing.T) {
		d := newDueWorld(t)
		entry, judge := d.newEntry(), d.judge("member", "Ada")
		d.due(judge, entry, deadline, "{}", fmt.Sprintf(`{%q: {"value": "Clear demo.", "isPublic": false}}`, d.response))

		if err := d.reconcile(); err != nil {
			t.Fatal(err)
		}

		var complete bool
		if err := d.pool.QueryRow(t.Context(), `SELECT is_complete FROM judging_evaluation WHERE entry_id = $1`, entry).Scan(&complete); err != nil || complete {
			t.Errorf("submitted whole: %v, %v", complete, err)
		}
	})

	t.Run("keeps a draft whose judge, appointment or entry can no longer be submitted", func(t *testing.T) {
		d := newDueWorld(t)
		judge := d.judge("member", "Ada")
		kept := func(name, entry string) {
			t.Helper()
			if total, withDeadline := d.drafts(entry); total != 1 || withDeadline != 0 {
				t.Errorf("%s: %d drafts, %d with a deadline", name, total, withDeadline)
			}
		}

		withdrawn := d.newEntry()
		d.due(judge, withdrawn, deadline, d.rated(4), "")
		d.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, withdrawn)

		unscheduled := d.newEntry()
		d.draft(draftOf{judge: judge, entry: unscheduled, challenge: d.challenge, ratings: d.rated(4), deadline: &deadline})

		removed := d.newEntry()
		d.due(judge, removed, deadline, d.rated(4), "")
		d.exec(`DELETE FROM judging_entry_challenge WHERE entry_id = $1`, removed)

		if err := d.reconcile(); err != nil {
			t.Fatal(err)
		}
		kept("withdrawn", withdrawn)
		kept("without an appointment", unscheduled)
		kept("no longer entered", removed)
		if d.count(`SELECT count(*) FROM judging_evaluation`) != 0 {
			t.Error("an evaluation was written")
		}
	})

	t.Run("submits for a guest only while their session was live at the deadline", func(t *testing.T) {
		d := newDueWorld(t)
		room := d.room("Guest table")
		link := d.id(`INSERT INTO judging_room_link (hackathon_id, room_id) VALUES ($1, $2) RETURNING id`, d.hack, room)
		session := func(guest string, revokedAt *time.Time) {
			d.exec(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, judge_id, expires_at, revoked_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7)`, guest, link, room, d.hack, guest, after.Add(time.Hour), revokedAt)
		}
		seated, revoked := d.judge("guest", "Grace"), d.judge("guest", "Hopper")
		session(seated, nil)
		before := deadline.Add(-time.Minute)
		session(revoked, &before)
		ok, gone := d.newEntry(), d.newEntry()
		d.due(seated, ok, deadline, d.rated(4), "")
		d.due(revoked, gone, deadline, d.rated(4), "")

		if err := d.reconcile(); err != nil {
			t.Fatal(err)
		}

		if d.count(`SELECT count(*) FROM judging_evaluation WHERE entry_id = $1`, ok) != 1 || d.count(`SELECT count(*) FROM judging_evaluation WHERE entry_id = $1`, gone) != 0 {
			t.Error("a guest whose session ended before the deadline was submitted for, or one still seated was not")
		}
	})

	t.Run("submits only the first of two drafts for one project", func(t *testing.T) {
		d := newDueWorld(t)
		entry, first, second := d.newEntry(), d.judge("member", "Ada"), d.judge("member", "Bo")
		d.due(first, entry, deadline.Add(-time.Minute), d.rated(5), "")
		d.due(second, entry, deadline, d.rated(3), "")

		if err := d.reconcile(); err != nil {
			t.Fatal(err)
		}

		if d.count(`SELECT count(*) FROM judging_evaluation WHERE entry_id = $1 AND judge_id = $2`, entry, first) != 1 ||
			d.count(`SELECT count(*) FROM judging_evaluation WHERE entry_id = $1`, entry) != 1 {
			t.Error("not exactly the first judge's evaluation")
		}
		if total, withDeadline := d.drafts(entry); total != 1 || withDeadline != 0 {
			t.Errorf("%d drafts left, %d with a deadline", total, withDeadline)
		}
	})

	t.Run("locks each project once, in key order, before it writes anything", func(t *testing.T) {
		d := newDueWorld(t)
		a, b := d.newEntry(), d.newEntry()
		low, high := a, b
		if grade.LockKey(low, d.challenge) > grade.LockKey(high, d.challenge) {
			low, high = high, low
		}
		// The drafts come back by deadline, so the project with the larger key is first.
		judges := []string{d.judge("member", "Ada"), d.judge("member", "Bo"), d.judge("member", "Cy")}
		d.due(judges[0], high, deadline.Add(-3*time.Minute), d.rated(4), "")
		d.due(judges[1], low, deadline.Add(-2*time.Minute), d.rated(4), "")
		d.due(judges[2], high, deadline.Add(-time.Minute), d.rated(4), "")

		db := newRecordingDB(d.pool)
		if err := grade.ReconcileDueDrafts(t.Context(), db, d.hack, after); err != nil {
			t.Fatal(err)
		}

		want := []string{grade.LockKey(low, d.challenge), grade.LockKey(high, d.challenge)}
		if got := db.r.lockKeys(); !slices.Equal(got, want) {
			t.Errorf("locks %v, want %v", got, want)
		}
		lastLock := -1
		for i, s := range db.r.statements() {
			if strings.Contains(s.sql, "pg_advisory_xact_lock") {
				lastLock = i
			}
		}
		firstWrite := slices.IndexFunc(db.r.statements(), func(s statement) bool {
			return strings.HasPrefix(s.sql, "INSERT") || strings.HasPrefix(s.sql, "UPDATE") || strings.HasPrefix(s.sql, "DELETE")
		})
		if lastLock < 0 || firstWrite < 0 || lastLock > firstWrite {
			t.Errorf("last lock at %d, first write at %d", lastLock, firstWrite)
		}
	})

	t.Run("grades each project once when readers run at the same time", func(t *testing.T) {
		d := newDueWorld(t)
		// Four judges each have a due draft of every one of 30 projects, which is more
		// than one read submits.
		judges := make([]string, 4)
		for i := range judges {
			judges[i] = d.judge("member", fmt.Sprintf("Judge %d", i))
		}
		entries := make([]string, 30)
		for i := range entries {
			entries[i] = d.newEntry()
			for j, judge := range judges {
				d.due(judge, entries[i], deadline.Add(time.Duration(i*len(judges)+j)*time.Millisecond), d.rated(1+j), "")
			}
		}

		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for range 8 {
			wg.Go(func() {
				for range 4 {
					if err := d.reconcile(); err != nil {
						errs <- err
						return
					}
				}
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}

		if got := d.count(`SELECT count(*) FROM judging_evaluation`); got != len(entries) {
			t.Errorf("%d evaluations for %d projects", got, len(entries))
		}
		if got := d.count(`SELECT count(*) FROM (SELECT entry_id FROM judging_evaluation GROUP BY entry_id HAVING count(*) > 1) t`); got != 0 {
			t.Errorf("%d projects were graded twice", got)
		}
		if got := d.count(`SELECT count(*) FROM judging_evaluation_draft WHERE deadline_at IS NOT NULL`); got != 0 {
			t.Errorf("%d drafts still have a deadline", got)
		}
	})
}
