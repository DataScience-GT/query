package judgingresults

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// calibrationTTL is how long a calibration summary is kept. The list polls every 10
// seconds; calibrating on each poll reads and sorts the whole edition's evaluations.
const calibrationTTL = 60 * time.Second

// round2 is two decimals, and never a negative zero: Math.round(value * 100) / 100 || 0.
func round2(value float64) float64 {
	scaled := value * 100
	rounded := math.Floor(scaled)
	if scaled-rounded >= 0.5 {
		rounded++
	}
	if rounded == 0 {
		return 0
	}
	return rounded / 100
}

// List is the placings as computed, grouped by scope with Overall first, and how many
// evaluations and projects changed after the last compute (a stale ranking).
func (s *Service) List(ctx context.Context, req *connect.Request[queryv1.JudgingResultsServiceListRequest]) (*connect.Response[queryv1.JudgingResultsServiceListResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	id := req.Msg.HackathonId
	q := dbq.New(s.pool)
	rows, err := q.JudgingResultsPlacements(ctx, id)
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingResultsServiceListResponse{Calibration: []*queryv1.JudgingResultsServiceCalibrationChallenge{}, Scopes: []*queryv1.JudgingResultsServiceScope{}}
	var computedAt *time.Time
	entryIDs := map[string]bool{}
	for _, r := range rows {
		if computedAt == nil || r.ComputedAt.After(*computedAt) {
			computedAt = &r.ComputedAt
		}
		if res.PublishedAt == nil && r.PublishedAt != nil {
			res.PublishedAt = rpc.TS(*r.PublishedAt)
		}
		entryIDs[r.EntryID] = true
	}
	res.ComputedAt = rpc.TSPtr(computedAt)

	if computedAt != nil {
		since, err := q.JudgingResultsChangesSince(ctx, dbq.JudgingResultsChangesSinceParams{HackathonID: id, Since: *computedAt})
		if err != nil {
			return nil, err
		}
		res.EvaluationsSinceCompute = since
	}

	// An organiser decides these teams' prizes, so each row says how many flags are
	// still open. The flag detail (who, which events) stays in the Projects section;
	// this payload carries the count and nothing else.
	flags, err := checkin.FlagsForEntries(ctx, s.pool, id, slices.Collect(maps.Keys(entryIDs)))
	if err != nil {
		return nil, err
	}

	scopes := map[string]*queryv1.JudgingResultsServiceScope{}
	for _, r := range rows {
		scope, ok := scopes[r.Scope]
		if !ok {
			scope = &queryv1.JudgingResultsServiceScope{Scope: r.Scope, ScopeLabel: r.ScopeLabel}
			scopes[r.Scope] = scope
			res.Scopes = append(res.Scopes, scope)
		}
		open := 0
		for _, flag := range flags[r.EntryID] {
			if !flag.Dismissed {
				open++
			}
		}
		scope.Placements = append(scope.Placements, &queryv1.JudgingResultsServicePlacement{
			Id: r.ID, EntryId: r.EntryID, Title: r.Title, Placement: r.Placement, Score: r.Score, RawScore: r.RawScore,
			EvaluationCount: r.EvaluationCount, Withdrawn: r.DeletedAt != nil, OpenCheckInFlags: rpc.N32(open),
			PrizeIneligible: r.PrizeIneligibleAt != nil,
		})
	}
	slices.SortStableFunc(res.Scopes, func(a, b *queryv1.JudgingResultsServiceScope) int {
		if overall := rpc.BoolRank(b.Scope == grade.OverallScope) - rpc.BoolRank(a.Scope == grade.OverallScope); overall != 0 {
			return overall
		}
		return jstext.LocaleCompare(a.ScopeLabel, b.ScopeLabel)
	})

	if computedAt != nil {
		if res.Calibration, err = s.judgeCalibrations(ctx, id); err != nil {
			return nil, err
		}
	}
	return connect.NewResponse(res), nil
}

// calibrationKey is what a calibration was computed from, as a cache key: how many
// evaluations the edition has and when one was last saved, and the same two for its
// ranked entries. A new, edited or deleted evaluation (a reopened grade is one), or an
// entry pulled from prizes, withdrawn or restored, moves one of the four, so the next
// read calibrates afresh. The one pair that cancels out is a grade deleted while a
// draft is submitted as of an earlier deadline, both between two polls; the TTL holds
// that to a minute. Two aggregates; nothing is listed.
func calibrationKey(ctx context.Context, q *dbq.Queries, hackathonID string) (string, error) {
	evaluations, err := q.JudgingResultsEvaluationFingerprint(ctx, hackathonID)
	if err != nil {
		return "", err
	}
	entries, err := q.JudgingResultsEntryFingerprint(ctx, hackathonID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("judging:%s:calibration:%d:%d:%d:%d", hackathonID, evaluations.N, evaluations.Latest.UnixMilli(), entries.N, entries.Latest.UnixMilli()), nil
}

// judgeCalibrations is how each judge's scores are being adjusted, grouped by
// challenge: the organiser's window onto what compute does. Read from the current
// evaluations of live, prize-eligible entries, the same ones compute calibrates. Judges
// and hackers never get this; only the organiser's results list returns it.
//
// The calibration is cached per edition (see calibrationKey). Compute does not read it:
// a ranking is always calibrated from the evaluations as they stand.
func (s *Service) judgeCalibrations(ctx context.Context, hackathonID string) ([]*queryv1.JudgingResultsServiceCalibrationChallenge, error) {
	q := dbq.New(s.pool)
	key, err := calibrationKey(ctx, q, hackathonID)
	if err != nil {
		return nil, err
	}
	calibrated, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), key, calibrationTTL, func(ctx context.Context) ([]grade.JudgeCalibration, error) {
		evaluations, err := evaluationsForScoring(ctx, q, hackathonID)
		if err != nil {
			return nil, err
		}
		ranked, err := q.JudgingResultsRankedEntryIDs(ctx, hackathonID)
		if err != nil {
			return nil, err
		}
		live := make(map[string]bool, len(ranked))
		for _, entryID := range ranked {
			live[entryID] = true
		}
		var kept []grade.Evaluation
		for _, evaluation := range evaluations {
			if live[evaluation.EntryID] {
				kept = append(kept, evaluation)
			}
		}
		return grade.Calibrate(kept).Judges, nil
	})
	out := []*queryv1.JudgingResultsServiceCalibrationChallenge{}
	if err != nil || len(calibrated) == 0 {
		return out, err
	}

	judges, err := q.JudgingResultsJudges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	challenges, err := q.GradeChallenges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	judgeOf := make(map[string]dbq.JudgingResultsJudgesRow, len(judges))
	for _, judge := range judges {
		judgeOf[judge.ID] = judge
	}

	for _, challenge := range challenges {
		row := &queryv1.JudgingResultsServiceCalibrationChallenge{ChallengeId: challenge.ID, Challenge: challenge.Label}
		for _, c := range calibrated {
			judge, ok := judgeOf[c.JudgeID]
			if c.ChallengeID != challenge.ID || !ok {
				continue
			}
			row.Judges = append(row.Judges, &queryv1.JudgingResultsServiceCalibrationJudge{
				JudgeId: c.JudgeID, JudgeName: judge.DisplayName, Kind: judge.Kind, Grades: rpc.N32(c.Evaluations),
				Offset: round2(c.Offset), Spread: round2(c.Spread), Drift: round2(c.Drift),
			})
		}
		slices.SortStableFunc(row.Judges, func(a, b *queryv1.JudgingResultsServiceCalibrationJudge) int {
			return jstext.LocaleCompare(a.JudgeName, b.JudgeName)
		})
		if len(row.Judges) > 0 {
			out = append(out, row)
		}
	}
	return out, nil
}
