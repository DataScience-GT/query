// ports: packages/api/src/services/judging/evaluation-store.test.ts (claimGrading)
package grade_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

// claimWorld is one unscheduled General challenge, a project in it, and two judges.
type claimWorld struct {
	*world
	challenge dbq.JudgingChallenge
	entry     string
	me, them  string
}

var claimNow = at("2026-04-18T15:00:00Z")

func newClaimWorld(t *testing.T) *claimWorld {
	w := newWorld(t)
	id := w.challenge("General", "unscheduled", true, nil)
	return &claimWorld{
		world: w, challenge: dbq.JudgingChallenge{ID: id, Label: "General", IsGeneral: true, Mode: "unscheduled"},
		entry: w.entry("Tidewater", id), me: w.judge("member", "Ada"), them: w.judge("member", "Bo"),
	}
}

func (c *claimWorld) claim(ctx context.Context, db dbq.DBTX) error {
	return grade.ClaimGrading(ctx, db, grade.ClaimInput{JudgeID: c.me, EntryID: c.entry, Challenge: c.challenge}, claimNow)
}

func (c *claimWorld) theirDraft(updatedAt time.Time, deadline *time.Time) {
	c.draft(draftOf{judge: c.them, entry: c.entry, challenge: c.challenge.ID, updatedAt: updatedAt, deadline: deadline})
}

func refusal(t *testing.T, err error, code connect.Code, message string) {
	t.Helper()
	var ce *connect.Error
	if !asConnect(err, &ce) || ce.Code() != code || (message != "" && ce.Unwrap().Error() != message) {
		t.Errorf("got %v, want %v %q", err, code, message)
	}
}

func TestClaimGrading(t *testing.T) {
	t.Parallel()
	t.Run("lets a judge take a project nobody has", func(t *testing.T) {
		c := newClaimWorld(t)
		db := newRecordingDB(c.pool)
		tx, err := db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(t.Context()) }()
		if err := c.claim(t.Context(), tx); err != nil {
			t.Fatal(err)
		}
		// It takes the lock before it reads, and reads only other judges' rows.
		statements := db.r.statements()
		if len(statements) != 3 || statements[0].args[0] != grade.LockKey(c.entry, c.challenge.ID) {
			t.Fatalf("statements %+v", statements)
		}
		for _, s := range statements[1:] {
			if !strings.Contains(s.sql, "judge_id <> $3") || !strings.Contains(s.sql, "entry_id = $1") || !strings.Contains(s.sql, "challenge_id = $2") {
				t.Errorf("read %q", s.sql)
			}
		}
	})

	t.Run("refuses a project another judge already graded", func(t *testing.T) {
		c := newClaimWorld(t)
		c.evaluation(c.them, c.entry, c.challenge.ID)
		refusal(t, c.claim(t.Context(), c.pool), connect.CodeAlreadyExists,
			"Another judge has already graded this project for General. Each project is graded once.")
	})

	t.Run("refuses a project another judge is grading", func(t *testing.T) {
		c := newClaimWorld(t)
		c.theirDraft(claimNow.Add(-time.Minute), nil)
		refusal(t, c.claim(t.Context(), c.pool), connect.CodeAlreadyExists, "Another judge is grading this project right now. Pick another one.")
	})

	t.Run("refuses while a presentation's draft is before its deadline", func(t *testing.T) {
		c := newClaimWorld(t)
		deadline := claimNow.Add(time.Minute)
		c.theirDraft(claimNow.Add(-3*grade.GradingHold), &deadline)
		refusal(t, c.claim(t.Context(), c.pool), connect.CodeAlreadyExists, "")
	})

	t.Run("lets a judge take over a draft left alone past the hold", func(t *testing.T) {
		c := newClaimWorld(t)
		c.theirDraft(claimNow.Add(-grade.GradingHold-time.Millisecond), nil)
		if err := c.claim(t.Context(), c.pool); err != nil {
			t.Error(err)
		}
	})

	t.Run("only looks at other judges' rows", func(t *testing.T) {
		c := newClaimWorld(t)
		c.evaluation(c.me, c.entry, c.challenge.ID)
		if err := c.claim(t.Context(), c.pool); err != nil {
			t.Errorf("the judge's own evaluation was held against them: %v", err)
		}
		c.exec(`DELETE FROM judging_evaluation`)
		c.draft(draftOf{judge: c.me, entry: c.entry, challenge: c.challenge.ID})
		if err := c.claim(t.Context(), c.pool); err != nil {
			t.Errorf("the judge's own draft was held against them: %v", err)
		}
	})

	t.Run("makes two judges who claim at once take turns", func(t *testing.T) {
		c := newClaimWorld(t)
		ctx := t.Context()
		first, err := c.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = first.Rollback(ctx) }()
		if err := c.claim(ctx, first); err != nil {
			t.Fatal(err)
		}
		// The first judge starts a draft, as the desk does next, still in the transaction.
		if _, err := first.Exec(ctx, `INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, ratings, responses, updated_at)
			VALUES ($1, $2, $3, $4, '{}', '{}', $5)`, c.hack, c.me, c.entry, c.challenge.ID, claimNow); err != nil {
			t.Fatal(err)
		}

		second := make(chan error, 1)
		go func() {
			tx, err := c.pool.Begin(ctx)
			if err != nil {
				second <- err
				return
			}
			defer func() { _ = tx.Rollback(ctx) }()
			second <- grade.ClaimGrading(ctx, tx, grade.ClaimInput{JudgeID: c.them, EntryID: c.entry, Challenge: c.challenge}, claimNow)
		}()

		select {
		case err := <-second:
			t.Fatalf("the second claim did not wait for the first: %v", err)
		case <-time.After(300 * time.Millisecond):
		}
		if err := first.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-second:
			refusal(t, err, connect.CodeAlreadyExists, "Another judge is grading this project right now. Pick another one.")
		case <-time.After(10 * time.Second):
			t.Fatal("the second claim never finished")
		}
	})
}
