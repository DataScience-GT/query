// ports: packages/api/src/.internal-tests/repo-check-decisions.test.ts (decideRepoCheck, reinstateRepoCheck)
package intake

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
)

// decisionWorld is an edition with the projects an organiser's decisions meet.
type decisionWorld struct {
	*world
	h, other                                       string
	late, devpost, forgotten, elsewhere, withdrawn string
}

func newDecisionWorld(t *testing.T) *decisionWorld {
	w := newWorld(t)
	w.user("admin_user")
	d := &decisionWorld{world: w, h: w.hackathon(), other: w.hackathon()}
	removedAt := at("2026-02-08T10:00:00Z")
	d.late = w.entry(d.h, "Late")
	d.devpost = w.entry(d.h, "Devpost")
	d.forgotten = w.entry(d.h, "Forgotten")
	d.elsewhere = w.entry(d.other, "Elsewhere")
	w.exec(`UPDATE judging_entry SET deleted_at = $2 WHERE id = $1`, d.forgotten, removedAt)

	project := w.id(`INSERT INTO hackathon_project (hackathon_id, name, description, status) VALUES ($1, 'Pulled', 'About', 'draft') RETURNING id`, d.h)
	d.withdrawn = w.id(`INSERT INTO judging_entry (hackathon_id, source, source_project_id, title, demo_links, technologies, universities, prize_categories, participant_count, deleted_at)
		VALUES ($1, 'portal', $2, 'Withdrawn', '{}', '{}', '{}', '{}', 1, $3) RETURNING id`, d.h, project, removedAt)

	pending := storedCheck{outcome: OutcomeLate, decision: DecisionPending, checkedAt: at("2026-02-08T14:00:00Z")}
	w.putCheck(d.h, d.late, pending)
	w.putCheck(d.h, d.devpost, pending)
	w.putCheck(d.h, d.forgotten, pending)
	w.putCheck(d.other, d.elsewhere, pending)
	w.putCheck(d.h, d.withdrawn, storedCheck{outcome: OutcomeLate, decision: DecisionDisqualified, checkedAt: pending.checkedAt, removedEntry: true, removedDeletedAt: &removedAt})
	return d
}

type entryState struct {
	deletedAt   *time.Time
	deletedByID *string
}

func (d *decisionWorld) entryState(id string) entryState {
	d.t.Helper()
	var s entryState
	if err := d.pool.QueryRow(d.t.Context(), `SELECT deleted_at, deleted_by_id FROM judging_entry WHERE id = $1`, id).Scan(&s.deletedAt, &s.deletedByID); err != nil {
		d.t.Fatal(err)
	}
	return s
}

type checkState2 struct {
	decision         string
	decidedByID      *string
	note             *string
	removedEntry     bool
	removedDeletedAt *time.Time
}

func (d *decisionWorld) checkState(entry string) checkState2 {
	d.t.Helper()
	var s checkState2
	if err := d.pool.QueryRow(d.t.Context(), `SELECT decision, decided_by_id, note, removed_entry, removed_deleted_at FROM judging_repo_check WHERE entry_id = $1`, entry).
		Scan(&s.decision, &s.decidedByID, &s.note, &s.removedEntry, &s.removedDeletedAt); err != nil {
		d.t.Fatal(err)
	}
	return s
}

func (d *decisionWorld) decide(entry, decision, note string) (Decided, error) {
	return DecideRepoCheck(d.t.Context(), d.pool, d.h, entry, decision, note, "admin_user", time.Now())
}

func TestDecideRepoCheck(t *testing.T) {
	t.Parallel()
	t.Run("disqualifying removes the project from judging and records who and why", func(t *testing.T) {
		d := newDecisionWorld(t)
		got, err := d.decide(d.late, DecisionDisqualified, "  pushed 40 minutes after the deadline  ")
		if err != nil || !got.Removed || got.Entry.ID != d.late {
			t.Fatalf("got %+v, %v", got, err)
		}
		e, c := d.entryState(d.late), d.checkState(d.late)
		if e.deletedAt == nil || e.deletedByID == nil || *e.deletedByID != "admin_user" {
			t.Errorf("entry = %+v", e)
		}
		if c.decision != DecisionDisqualified || *c.decidedByID != "admin_user" || *c.note != "pushed 40 minutes after the deadline" ||
			!c.removedEntry || c.removedDeletedAt == nil || !c.removedDeletedAt.Equal(*e.deletedAt) {
			t.Errorf("check = %+v", c)
		}
	})

	t.Run("clearing only closes the flag", func(t *testing.T) {
		d := newDecisionWorld(t)
		got, err := d.decide(d.devpost, DecisionCleared, "")
		if err != nil || got.Removed {
			t.Fatalf("got %+v, %v", got, err)
		}
		if e := d.entryState(d.devpost); e.deletedAt != nil {
			t.Errorf("entry = %+v", e)
		}
		if c := d.checkState(d.devpost); c.decision != DecisionCleared || c.removedEntry || c.note != nil {
			t.Errorf("check = %+v", c)
		}
	})

	t.Run("does not claim a project an organiser had already removed", func(t *testing.T) {
		d := newDecisionWorld(t)
		if _, err := d.decide(d.forgotten, DecisionDisqualified, ""); err != nil {
			t.Fatal(err)
		}
		if e := d.entryState(d.forgotten); e.deletedByID != nil {
			t.Errorf("entry = %+v", e)
		}
		if c := d.checkState(d.forgotten); c.decision != DecisionDisqualified || c.removedEntry {
			t.Errorf("check = %+v", c)
		}
	})

	t.Run("refuses a project of another edition and one with no check", func(t *testing.T) {
		d := newDecisionWorld(t)
		if _, err := d.decide(d.elsewhere, DecisionDisqualified, ""); refusal(err) == nil || refusal(err).Code() != connect.CodeNotFound {
			t.Errorf("another edition's project: err = %v", err)
		}
		d.exec(`DELETE FROM judging_repo_check WHERE entry_id = $1`, d.late)
		if _, err := d.decide(d.late, DecisionDisqualified, ""); refusal(err) == nil || refusal(err).Code() != connect.CodeNotFound {
			t.Errorf("a project with no check: err = %v", err)
		}
		if e := d.entryState(d.late); e.deletedAt != nil {
			t.Errorf("a refused decision removed the project: %+v", e)
		}
	})

	t.Run("refuses to decide twice on a disqualified project, or to clear one that was removed", func(t *testing.T) {
		d := newDecisionWorld(t)
		if _, err := d.decide(d.withdrawn, DecisionCleared, ""); refusal(err) == nil || refusal(err).Code() != connect.CodeFailedPrecondition {
			t.Errorf("a second decision: err = %v", err)
		}
		d.exec(`UPDATE judging_repo_check SET removed_entry = true WHERE entry_id = $1`, d.devpost)
		_, err := d.decide(d.devpost, DecisionCleared, "")
		if ce := refusal(err); ce == nil || !strings.Contains(ce.Message(), "Reinstate") {
			t.Errorf("clearing a removed project: err = %v", err)
		}
	})
}

func TestReinstateRepoCheck(t *testing.T) {
	t.Parallel()
	reinstate := func(d *decisionWorld, entry, note string) error {
		_, err := ReinstateRepoCheck(d.t.Context(), d.pool, d.h, entry, note, "admin_user", time.Now())
		return err
	}

	t.Run("brings back a project the disqualification removed", func(t *testing.T) {
		d := newDecisionWorld(t)
		if _, err := d.decide(d.late, DecisionDisqualified, ""); err != nil {
			t.Fatal(err)
		}
		if err := reinstate(d, d.late, "team showed the push was a README fix"); err != nil {
			t.Fatal(err)
		}
		if e := d.entryState(d.late); e.deletedAt != nil || e.deletedByID != nil {
			t.Errorf("entry = %+v", e)
		}
		if c := d.checkState(d.late); c.decision != DecisionCleared || c.removedEntry || *c.note != "team showed the push was a README fix" {
			t.Errorf("check = %+v", c)
		}
	})

	t.Run("does not undo a removal made after the disqualification", func(t *testing.T) {
		d := newDecisionWorld(t)
		if _, err := d.decide(d.late, DecisionDisqualified, ""); err != nil {
			t.Fatal(err)
		}
		// Restored by hand and removed again for another reason.
		d.exec(`UPDATE judging_entry SET deleted_at = deleted_at + interval '1 minute' WHERE id = $1`, d.late)
		removedAgain := d.entryState(d.late).deletedAt
		if err := reinstate(d, d.late, ""); err != nil {
			t.Fatal(err)
		}
		if e := d.entryState(d.late); e.deletedAt == nil || !e.deletedAt.Equal(*removedAgain) {
			t.Errorf("entry = %+v, want the later removal to stand", e)
		}
		if c := d.checkState(d.late); c.decision != DecisionCleared || c.removedEntry || c.removedDeletedAt != nil {
			t.Errorf("check = %+v", c)
		}
	})

	t.Run("keeps the restore refusal for a withdrawn portal submission", func(t *testing.T) {
		d := newDecisionWorld(t)
		if ce := refusal(reinstate(d, d.withdrawn, "")); ce == nil || ce.Code() != connect.CodeFailedPrecondition {
			t.Errorf("err = %v", ce)
		}
		if e := d.entryState(d.withdrawn); e.deletedAt == nil {
			t.Error("the withdrawn submission was brought back")
		}
		if c := d.checkState(d.withdrawn); c.decision != DecisionDisqualified {
			t.Errorf("check = %+v", c)
		}
	})

	t.Run("refuses a project that is not disqualified", func(t *testing.T) {
		d := newDecisionWorld(t)
		if ce := refusal(reinstate(d, d.devpost, "")); ce == nil || ce.Code() != connect.CodeFailedPrecondition {
			t.Errorf("err = %v", ce)
		}
	})
}
