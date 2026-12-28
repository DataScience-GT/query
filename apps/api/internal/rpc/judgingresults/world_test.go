// ports: packages/api/src/services/judging/{placements,calibration,scoring}.ts (the numbers of testdata/scoring.json)
package judgingresults_test

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
)

// scoring.json is a fixed edition and what the TypeScript computePlacements, calibrate
// and formatScore made of it: 26 projects in four challenges (one a child of another),
// four judges, the evaluations they wrote, and the placings, scores and judge
// calibration that came out. The Go tests load the edition into the database and hold
// the handlers to those numbers, so they come from the TypeScript and not from this
// code. Two projects (the 25th and 26th) are withdrawn and pulled from prizes; their
// evaluations count towards the total and rank nothing.
type scoring struct {
	RatingItems int
	Challenges  []struct {
		ID, Label string
		ParentID  *string
		Order     int
	}
	Entries []struct {
		ID, Title           string
		Deleted, Ineligible bool
	}
	Judges []struct{ ID, Name string }
	// Memberships are pairs of a project and a challenge it is entered in.
	Memberships [][2]string
	Evaluations []struct {
		ID, Entry, Challenge, Judge string
		Ratings                     []int
		At                          time.Time
	}
	Expected struct {
		Placements []struct {
			Scope, ScopeLabel, EntryID string
			Placement                  int
			// Score and RawScore are toFixed(2) text, as numeric(4,2) keeps them.
			Score, RawScore string
			EvaluationCount int
		}
		Scopes, Counted int
		Calibration     []struct {
			ChallengeID, Challenge string
			Judges                 []struct {
				JudgeID, JudgeName    string
				Grades                int
				Offset, Spread, Drift float64
			}
		}
	}
}

func loadScoring(t *testing.T) scoring {
	t.Helper()
	data, err := os.ReadFile("testdata/scoring.json")
	var s scoring
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// scoringWorld is the edition of scoring.json in the database, with an organiser.
type scoringWorld struct {
	*rig
	scoring
	h        string
	items    []string
	organise string
}

func newScoringWorld(t *testing.T) *scoringWorld {
	t.Helper()
	r := newRig(t)
	w := &scoringWorld{rig: r, scoring: loadScoring(t), h: r.hackathon("Hacklytics 2027"), organise: "organizer"}
	r.organiser(w.organise)
	for i, label := range []string{"Impact", "Craft"} {
		w.items = append(w.items, r.ratingItem(w.h, label, i))
	}
	r.responseItem(w.h, "Notes", len(w.items))
	if len(w.items) != w.RatingItems {
		t.Fatalf("scoring.json has %d rating items, the world %d", w.RatingItems, len(w.items))
	}
	for _, c := range w.Challenges {
		r.exec(`INSERT INTO judging_challenge (id, hackathon_id, label, parent_id, is_group, display_order) VALUES ($1, $2, $3, $4, false, $5)`, c.ID, w.h, c.Label, c.ParentID, c.Order)
	}
	for _, e := range w.Entries {
		var deleted, ineligible *time.Time
		if e.Deleted {
			deleted = new(time.Now())
		}
		if e.Ineligible {
			ineligible = new(time.Now())
		}
		r.exec(`INSERT INTO judging_entry (id, hackathon_id, source, title, demo_links, technologies, universities, prize_categories, participant_count, deleted_at, prize_ineligible_at, updated_at)
			VALUES ($1, $2, 'devpost', $3, '{}', '{}', '{}', '{}', 1, $4, $5, $6)`, e.ID, w.h, e.Title, deleted, ineligible, clock.Add(-time.Hour))
	}
	for _, m := range w.Memberships {
		r.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3)`, m[0], m[1], w.h)
	}
	for _, j := range w.Judges {
		r.exec(`INSERT INTO judging_judge (id, hackathon_id, kind, display_name) VALUES ($1, $2, 'guest', $3)`, j.ID, w.h, j.Name)
	}
	for _, e := range w.Evaluations {
		r.exec(`INSERT INTO judging_evaluation (id, hackathon_id, judge_id, entry_id, challenge_id, is_complete, submitted_at) VALUES ($1, $2, $3, $4, $5, true, $6)`,
			e.ID, w.h, e.Judge, e.Entry, e.Challenge, e.At)
		for i, value := range e.Ratings {
			r.exec(`INSERT INTO judging_evaluation_rating (evaluation_id, item_id, value) VALUES ($1, $2, $3)`, e.ID, w.items[i], value)
		}
	}
	return w
}

// holds says whether the cache keeps something under key.
func (r *rig) holds(key string) bool {
	_, ok := cache.Get[any](r.cache, key)
	return ok
}
