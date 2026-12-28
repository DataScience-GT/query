// ports: packages/api/src/routers/judging/results.ts (list), packages/api/src/services/judging/calibration.ts
package judgingresults_test

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

func list(t *testing.T, c queryv1connect.JudgingResultsServiceClient, hackathon string) *queryv1.JudgingResultsServiceListResponse {
	t.Helper()
	res, err := c.List(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceListRequest{HackathonId: hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// computed is a world whose results have been computed.
func computed(t *testing.T) *scoringWorld {
	t.Helper()
	w := newScoringWorld(t)
	if _, err := w.compute(); err != nil {
		t.Fatal(err)
	}
	return w
}

// calibrationKey is the cache key the list keeps its calibration under: the edition's
// evaluations and ranked projects, counted and dated to the millisecond.
func (w *scoringWorld) calibrationKey() string {
	w.t.Helper()
	const latest = `coalesce(floor(extract(epoch from max(updated_at)) * 1000)::bigint, 0)`
	return fmt.Sprintf("judging:%s:calibration:%d:%d:%d:%d", w.h,
		w.count(`SELECT count(*) FROM judging_evaluation WHERE hackathon_id = $1`, w.h),
		one[int64](w.rig, `SELECT `+latest+` FROM judging_evaluation WHERE hackathon_id = $1`, w.h),
		w.count(`SELECT count(*) FROM judging_entry WHERE hackathon_id = $1 AND deleted_at IS NULL AND prize_ineligible_at IS NULL`, w.h),
		one[int64](w.rig, `SELECT `+latest+` FROM judging_entry WHERE hackathon_id = $1 AND deleted_at IS NULL AND prize_ineligible_at IS NULL`, w.h))
}

func TestListGroupsTheComputedPlacingsOverallFirstThenByLabel(t *testing.T) {
	w := computed(t)
	res := list(t, w.as(w.organise), w.h)

	if !res.ComputedAt.AsTime().Equal(clock) || res.PublishedAt != nil || res.EvaluationsSinceCompute != 0 {
		t.Errorf("computedAt %v, publishedAt %v, since %d", res.ComputedAt, res.PublishedAt, res.EvaluationsSinceCompute)
	}
	var labels []string
	for _, s := range res.Scopes {
		labels = append(labels, s.ScopeLabel)
	}
	// "General" sorts before "Overall"; the rule puts Overall first anyway.
	if want := []string{"Overall", "General", "Sponsor Prize", "Sub Prize"}; !slices.Equal(labels, want) {
		t.Fatalf("scopes = %v, want %v", labels, want)
	}

	title := map[string]string{}
	for _, e := range w.Entries {
		title[e.ID] = e.Title
	}
	for _, s := range res.Scopes {
		var want []string
		for _, p := range w.Expected.Placements {
			if p.Scope == s.Scope {
				want = append(want, fmt.Sprintf("%03d %s %s %s %d", p.Placement, title[p.EntryID], p.Score, p.RawScore, p.EvaluationCount))
			}
		}
		slices.Sort(want)
		var got []string
		for _, p := range s.Placements {
			got = append(got, fmt.Sprintf("%03d %s %.2f %.2f %d", p.Placement, p.Title, *p.Score, *p.RawScore, p.EvaluationCount))
			if p.Withdrawn || p.PrizeIneligible || p.OpenCheckInFlags != 0 {
				t.Errorf("%s: withdrawn %v, ineligible %v, flags %d", p.Title, p.Withdrawn, p.PrizeIneligible, p.OpenCheckInFlags)
			}
		}
		// By place, then title: the order the database gives them in.
		if !slices.IsSorted(got) {
			t.Errorf("%s is not ordered by place and title: %v", s.ScopeLabel, got)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s:\n got %v\nwant %v", s.ScopeLabel, got, want)
		}
	}
}

func TestListSaysHowEachJudgeIsBeingAdjustedAsTheTypeScriptCalibrated(t *testing.T) {
	w := computed(t)
	res := list(t, w.as(w.organise), w.h)

	want := w.Expected.Calibration
	if len(res.Calibration) != len(want) {
		t.Fatalf("%d challenges calibrated, want %d", len(res.Calibration), len(want))
	}
	for i, c := range res.Calibration {
		if c.ChallengeId != want[i].ChallengeID || c.Challenge != want[i].Challenge || len(c.Judges) != len(want[i].Judges) {
			t.Fatalf("challenge %d = %v, want %v", i, c, want[i])
		}
		for j, judge := range c.Judges {
			e := want[i].Judges[j]
			if judge.JudgeId != e.JudgeID || judge.JudgeName != e.JudgeName || judge.Kind != "guest" || int(judge.Grades) != e.Grades ||
				!near(judge.Offset, e.Offset) || !near(judge.Spread, e.Spread) || !near(judge.Drift, e.Drift) {
				t.Errorf("%s / %s = %v, want %+v", c.Challenge, judge.JudgeName, judge, e)
			}
		}
	}
	// A judge with enough grades has a drift fitted, and the withdrawn and pulled
	// projects' grades are not in anyone's calibration.
	if c := res.Calibration[0].Judges[0]; c.JudgeName != "Ada" || c.Grades != 21 || c.Drift == 0 {
		t.Errorf("first judge = %v", c)
	}
	if c := res.Calibration[0].Judges[1]; c.JudgeName != "bo" || c.Grades != 3 {
		t.Errorf("second judge = %v, want bo with the 3 grades of live projects", c)
	}
}

func TestListKeepsTheCalibrationAMinuteAndRecalibratesWhenAnEvaluationMoves(t *testing.T) {
	w := computed(t)
	admin := w.as(w.organise)
	key := w.calibrationKey()
	if w.holds(key) {
		t.Fatal("setup: calibration cached before a list")
	}
	if first := list(t, admin, w.h); len(first.Calibration) == 0 {
		t.Fatal("no calibration to cache")
	}
	if !w.holds(key) {
		t.Fatalf("the calibration is not cached under %s", key)
	}

	// What is cached is what the next read serves.
	w.cache.Set(key, []grade.JudgeCalibration{}, time.Minute)
	if got := list(t, admin, w.h); len(got.Calibration) != 0 {
		t.Errorf("a cached empty calibration was bypassed: %v", got.Calibration)
	}

	// An evaluation saved after the compute moves the key and counts as stale.
	w.exec(`UPDATE judging_evaluation SET updated_at = $2 WHERE id = $1`, w.Evaluations[0].ID, clock.Add(time.Minute))
	moved := w.calibrationKey()
	if moved == key {
		t.Fatal("the key did not move with the evaluation")
	}
	got := list(t, admin, w.h)
	if got.EvaluationsSinceCompute != 1 || len(got.Calibration) != len(w.Expected.Calibration) {
		t.Errorf("since compute = %d, calibrated %d challenges", got.EvaluationsSinceCompute, len(got.Calibration))
	}
	if !w.holds(moved) {
		t.Error("the recalibration was not cached")
	}

	// A project pulled from prizes moves it too.
	w.exec(`UPDATE judging_entry SET prize_ineligible_at = now(), updated_at = now() WHERE id = $1`, w.Entries[1].ID)
	if w.calibrationKey() == moved {
		t.Error("the key did not move with a project pulled from prizes")
	}

	// A project changed after the compute counts as stale too.
	w.exec(`UPDATE judging_entry SET updated_at = $2 WHERE id = $1`, w.Entries[1].ID, clock.Add(time.Minute))
	if n := list(t, admin, w.h).EvaluationsSinceCompute; n != 2 {
		t.Errorf("since compute = %d, want the evaluation and the project", n)
	}
}

func TestComputeIgnoresTheCachedCalibration(t *testing.T) {
	w := computed(t)
	admin := w.as(w.organise)
	list(t, admin, w.h)
	// Poison what the list keeps, then rank again: the ranking is calibrated from the
	// evaluations as they stand.
	w.cache.Set(w.calibrationKey(), []grade.JudgeCalibration{}, time.Minute)
	before := w.placings()
	if _, err := w.compute(); err != nil {
		t.Fatal(err)
	}
	if after := w.placings(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Error("a poisoned cache changed the ranking")
	}
}

func TestListFlagsWithdrawnAndPulledProjectsAndCountsOnlyOpenCheckInFlags(t *testing.T) {
	w := computed(t)
	admin := w.as(w.organise)
	first, second, third := w.Entries[0], w.Entries[1], w.Entries[2]
	w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, first.ID)
	w.exec(`UPDATE judging_entry SET prize_ineligible_at = now() WHERE id = $1`, second.ID)
	// Two open flags and a dismissed one on the third project's team, one open flag on the second.
	flag := func(user string, entry string) string {
		rpctest.User(t, w.pool, user)
		w.exec(`INSERT INTO judging_entry_member (hackathon_id, entry_id, name, email, user_id) VALUES ($1, $2, 'Member', $3, $4)`, w.h, entry, user+"@gatech.edu", user)
		participant := w.id(`INSERT INTO hackathon_participant (hackathon_id, user_id, first_name, last_name) VALUES ($1, $2, 'First', 'Last') RETURNING id`, w.h, user)
		return w.id(`INSERT INTO hackathon_check_in_flag (hackathon_id, participant_id, rule, method, attempts) VALUES ($1, $2, 'overlap', 'code', 3) RETURNING id`, w.h, participant)
	}
	flag("hacker_a", third.ID)
	flag("hacker_b", third.ID)
	dismissed := flag("hacker_c", third.ID)
	w.exec(`UPDATE hackathon_check_in_flag SET dismissed_at = now() WHERE id = $1`, dismissed)
	flag("hacker_d", second.ID)

	for _, s := range list(t, admin, w.h).Scopes {
		for _, p := range s.Placements {
			switch p.EntryId {
			case first.ID:
				if !p.Withdrawn || p.PrizeIneligible || p.OpenCheckInFlags != 0 {
					t.Errorf("%s in %s: %v", p.Title, s.ScopeLabel, p)
				}
			case second.ID:
				if p.Withdrawn || !p.PrizeIneligible || p.OpenCheckInFlags != 1 {
					t.Errorf("%s in %s: %v", p.Title, s.ScopeLabel, p)
				}
			case third.ID:
				if p.Withdrawn || p.PrizeIneligible || p.OpenCheckInFlags != 2 {
					t.Errorf("%s in %s: %v", p.Title, s.ScopeLabel, p)
				}
			}
		}
	}
	// The listing still holds every placing: the rows are the last compute's.
	total := 0
	for _, s := range list(t, admin, w.h).Scopes {
		total += len(s.Placements)
	}
	if total != len(w.Expected.Placements) {
		t.Errorf("%d placings listed, want %d", total, len(w.Expected.Placements))
	}
}

func TestListReadsAPublishedEditionsTimeAndAnEmptyEditionAsEmpty(t *testing.T) {
	w := computed(t)
	admin := w.as(w.organise)
	if _, err := admin.Publish(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServicePublishRequest{HackathonId: w.h})); err != nil {
		t.Fatal(err)
	}
	if got := list(t, admin, w.h); got.PublishedAt == nil || !got.PublishedAt.AsTime().Equal(clock) {
		t.Errorf("publishedAt = %v, want %v", got.PublishedAt, clock)
	}

	empty := w.hackathon("Hacklytics 2026")
	got := list(t, admin, empty)
	if got.ComputedAt != nil || got.PublishedAt != nil || got.EvaluationsSinceCompute != 0 || len(got.Scopes) != 0 || len(got.Calibration) != 0 {
		t.Errorf("an edition never computed = %v", got)
	}
}
