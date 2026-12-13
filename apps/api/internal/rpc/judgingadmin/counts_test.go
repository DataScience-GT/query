// ports: packages/api/src/.internal-tests/evaluation-counts.test.ts (judging.admin.overview, judging.admin.listEntries)
package judgingadmin_test

import (
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

// An evaluation counts once it holds a rating for every rating item, whether or not a
// written response was left empty, which is what an auto-submit at the deadline often
// leaves. The judge's own "submitted whole" flag is the opposite here, so a count that
// read it would be wrong.
func TestEvaluationsCountOnceTheyHoldEveryRating(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.organiser("admin_user")
	h := r.hackathon("Hacklytics 2027")
	r.config(h)
	challenge := r.challenge(h, "General")
	craft, polish := r.ratingItem(h, "Craft", 0), r.ratingItem(h, "Polish", 1)
	r.exec(`INSERT INTO "user" (id, email) VALUES ('judge', 'judge@example.test')`)
	judge := r.judge(h, "judge")

	tidewater := r.entry(h, "Tidewater")
	// Three of the five hold both ratings, though the judge never marked them whole;
	// two hold one, though the judge marked them whole.
	var whole []string
	for i := range 3 {
		whole = append(whole, r.evaluation(h, judge, r.entry(h, "Whole "+string(rune('A'+i))), challenge, craft, polish))
	}
	r.evaluation(h, judge, tidewater, challenge, craft)
	r.exec(`UPDATE judging_evaluation SET is_complete = (id <> ALL($1::uuid[]))`, whole)
	short := r.entry(h, "Short")
	r.evaluation(h, judge, short, challenge, craft)

	t.Run("the overview counts the evaluations that hold every rating, not the ones submitted whole", func(t *testing.T) {
		res, err := admin.Overview(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceOverviewRequest{HackathonId: h}))
		if err != nil {
			t.Fatal(err)
		}
		if e := res.Msg.Counts.Evaluations; e.Total != 5 || e.Complete != 3 {
			t.Errorf("evaluations = %v, want 5 in all and 3 complete", e)
		}
	})
	t.Run("the project list counts each project's evaluations that hold every rating", func(t *testing.T) {
		res, err := admin.ListEntries(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceListEntriesRequest{HackathonId: h}))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]int32{}
		for _, e := range res.Msg.Entries {
			got[e.Title] = e.CompleteEvaluations
		}
		if got["Whole A"] != 1 || got["Tidewater"] != 0 || got["Short"] != 0 {
			t.Errorf("complete evaluations = %v", got)
		}
	})
}
