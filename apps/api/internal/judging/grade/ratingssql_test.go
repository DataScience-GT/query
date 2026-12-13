// ports: packages/api/src/services/judging/scoring-sql.test.ts
// ports: packages/api/src/.internal-tests/evaluation-counts.test.ts (the rule the counts read: every rating, not "submitted whole")
package grade_test

import (
	"fmt"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

// An evaluation counts once it holds a rating for every rating item of the rubric, whether
// or not a written response was left empty, which is what an auto-submit at the deadline
// often leaves. The counts organisers and hackers read are this rule in SQL, and none reads
// the judge's own "submitted whole" flag. These run it on real rows.
func TestHoldsEveryRating(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	challenge := w.challenge("General", "unscheduled", true, nil)
	entry := w.entry("Tidewater", challenge)
	judges := []string{w.judge("member", "Ada"), w.judge("member", "Bo"), w.judge("member", "Cy"), w.judge("member", "Di")}
	impact, craft := w.rubric("rating", "Impact", true, nil, 0), w.rubric("rating", "Craft", true, nil, 1)
	w.rubric("response", "Feedback", true, nil, 2)

	evaluate := func(judge string, complete bool, ratings ...string) string {
		id := w.evaluation(judge, entry, challenge)
		w.exec(`UPDATE judging_evaluation SET is_complete = $1 WHERE id = $2`, complete, id)
		for _, item := range ratings {
			w.rate(id, item, 4)
		}
		return id
	}
	// Auto-submitted at the deadline with every rating and no response: not complete in
	// the database, but all its ratings are there.
	autoSubmitted := evaluate(judges[0], false, impact, craft)
	// Submitted whole but short of a rating.
	shortOfOne := evaluate(judges[1], true, impact)
	none := evaluate(judges[2], true)
	whole := evaluate(judges[3], true, impact, craft)

	holds := func(t *testing.T, hackathon string) map[string]bool {
		t.Helper()
		rows, err := w.pool.Query(t.Context(), fmt.Sprintf(`SELECT id, %s FROM judging_evaluation`, grade.HoldsEveryRating("$1")), hackathon)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string]bool{}
		for rows.Next() {
			var id string
			var holds bool
			if err := rows.Scan(&id, &holds); err != nil {
				t.Fatal(err)
			}
			got[id] = holds
		}
		return got
	}

	t.Run("counts the evaluation's ratings against the rubric's rating items", func(t *testing.T) {
		got := holds(t, w.hack)
		for id, want := range map[string]bool{autoSubmitted: true, shortOfOne: false, none: false, whole: true} {
			if got[id] != want {
				t.Errorf("evaluation %s: got %v, want %v", id, got[id], want)
			}
		}
	})

	t.Run("agrees with HasEveryRating", func(t *testing.T) {
		for id, holds := range holds(t, w.hack) {
			if want := grade.HasEveryRating(w.count(`SELECT count(*) FROM judging_evaluation_rating WHERE evaluation_id = $1`, id), 2); holds != want {
				t.Errorf("evaluation %s: SQL says %v, HasEveryRating %v", id, holds, want)
			}
		}
	})

	t.Run("counts in an aggregate, as the overview does, and beside other conditions", func(t *testing.T) {
		var total, complete int
		query := fmt.Sprintf(`SELECT count(*)::int, count(*) FILTER (WHERE %s)::int FROM judging_evaluation WHERE hackathon_id = $1`, grade.HoldsEveryRating("$1"))
		if err := w.pool.QueryRow(t.Context(), query, w.hack).Scan(&total, &complete); err != nil || total != 4 || complete != 2 {
			t.Errorf("%d of %d, %v", complete, total, err)
		}

		var counted int
		query = fmt.Sprintf(`SELECT count(*)::int FROM judging_evaluation WHERE entry_id = $2 AND %s AND judge_id = ANY($3)`, grade.HoldsEveryRating("$1"))
		if err := w.pool.QueryRow(t.Context(), query, w.hack, entry, judges[:2]).Scan(&counted); err != nil || counted != 1 {
			t.Errorf("counted %d, %v", counted, err)
		}
	})

	t.Run("does not look at a written response", func(t *testing.T) {
		got := holds(t, w.hack)
		// The auto-submitted one has no response at all, and a required one is on the rubric.
		if !got[autoSubmitted] || w.count(`SELECT count(*) FROM judging_evaluation_response`) != 0 {
			t.Error("a response was needed")
		}
	})

	t.Run("reads the rubric of the edition it is given", func(t *testing.T) {
		// Another edition has one rating item, so the same evaluation holds every rating there.
		other := w.id(`INSERT INTO hackathon (name, start_date, end_date) VALUES ('Other', now(), now()) RETURNING id`)
		w.exec(`INSERT INTO judging_rubric_item (hackathon_id, kind, label) VALUES ($1, 'rating', 'Only')`, other)
		if got := holds(t, other); !got[shortOfOne] || got[none] {
			t.Errorf("got %v", got)
		}
	})

	t.Run("has nothing to miss on a rubric with no rating items", func(t *testing.T) {
		bare := w.id(`INSERT INTO hackathon (name, start_date, end_date) VALUES ('Bare', now(), now()) RETURNING id`)
		if got := holds(t, bare); !got[none] {
			t.Errorf("got %v", got)
		}
	})
}
