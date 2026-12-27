package judgingresults

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Compute replaces the draft placings with a fresh ranking from every evaluation that
// holds every rating. Refused while results are published: recomputing then would
// either change the public list under people's feet or silently pull it.
func (s *Service) Compute(ctx context.Context, req *connect.Request[queryv1.JudgingResultsServiceComputeRequest]) (*connect.Response[queryv1.JudgingResultsServiceComputeResponse], error) {
	id := req.Msg.HackathonId
	if _, err := judging.AssertHackathonExists(ctx, s.pool, id); err != nil {
		return nil, err
	}
	now := s.clock()
	// Drafts past their deadline are evaluations too; rank with them all in.
	if err := grade.ReconcileAllDueDrafts(ctx, s.pool, id, now); err != nil {
		return nil, err
	}

	var placed, scopes, counted int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := judging.LockConfig(ctx, tx, id); err != nil {
			return err
		}
		q := dbq.New(tx)
		published, err := q.JudgingAdminPublished(ctx, id)
		if err != nil {
			return err
		}
		if published > 0 {
			return rpc.PreconditionFailed("Results are published. Unpublish them first, then compute again and republish.")
		}
		// A draft still due is inside the grace after its deadline (or another read is
		// submitting it now), so its evaluation is not there to rank yet. The config
		// lock keeps judges' saves out while this looks.
		_, err = q.GradeDueAny(ctx, dbq.GradeDueAnyParams{HackathonID: id, Cutoff: now})
		if err == nil {
			return rpc.PreconditionFailed("The last answers are still being submitted. Wait 15 seconds, then compute again.")
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		// Judges still score a team an organiser pulled from prizes, so its evaluations
		// stay as they are; it just cannot place. Leaving it out of the entry set is
		// enough, because ComputePlacements ignores evaluations of any entry it was not
		// given.
		entryIDs, err := q.JudgingResultsRankedEntryIDs(ctx, id)
		if err != nil {
			return err
		}
		rows, err := q.JudgingResultsMemberships(ctx, id)
		if err != nil {
			return err
		}
		memberships := make([]grade.Membership, len(rows))
		for i, r := range rows {
			memberships[i] = grade.Membership{EntryID: r.EntryID, ChallengeID: r.ChallengeID}
		}
		challenges, err := q.GradeChallenges(ctx, id)
		if err != nil {
			return err
		}
		evaluations, err := evaluationsForScoring(ctx, q, id)
		if err != nil {
			return err
		}
		for _, evaluation := range evaluations {
			if evaluation.RatingsComplete {
				counted++
			}
		}

		// Each evaluation is calibrated for its judge before it is scored. Always from
		// the evaluations as they stand, never from the cache the list keeps for its
		// calibration summary.
		placements := grade.ComputePlacements(grade.PlacementInput{
			EntryIDs: entryIDs, Memberships: memberships, Challenges: challenges, Evaluations: evaluations,
		})

		if _, err := q.IntakeDropPlacements(ctx, id); err != nil {
			return err
		}
		placed = len(placements)
		scopeSet := map[string]bool{}
		for _, p := range placements {
			scopeSet[p.Scope] = true
		}
		scopes = len(scopeSet)
		if len(placements) == 0 {
			return nil
		}
		insert := dbq.JudgingResultsPlacementsInsertParams{HackathonID: id, ComputedAt: now}
		for _, p := range placements {
			insert.EntryIds = append(insert.EntryIds, p.EntryID)
			insert.Scopes = append(insert.Scopes, p.Scope)
			insert.ScopeLabels = append(insert.ScopeLabels, p.ScopeLabel)
			insert.Placements = append(insert.Placements, rpc.N32(p.Placement))
			insert.Scores = append(insert.Scores, grade.RoundScore(p.Score))
			insert.RawScores = append(insert.RawScores, grade.RoundScore(p.RawScore))
			insert.EvaluationCounts = append(insert.EvaluationCounts, rpc.N32(p.EvaluationCount))
		}
		return q.JudgingResultsPlacementsInsert(ctx, insert)
	})
	if err != nil {
		return nil, err
	}

	s.record(ctx, "judging.results.compute", id, "", map[string]any{"placements": placed, "scopes": scopes, "evaluations": counted})
	return connect.NewResponse(&queryv1.JudgingResultsServiceComputeResponse{
		Placements: rpc.N32(placed), Scopes: rpc.N32(scopes), Evaluations: rpc.N32(counted), ComputedAt: rpc.TS(now),
	}), nil
}

// Publish makes the drafts public through the hackathon results.
func (s *Service) Publish(ctx context.Context, req *connect.Request[queryv1.JudgingResultsServicePublishRequest]) (*connect.Response[queryv1.JudgingResultsServicePublishResponse], error) {
	id := req.Msg.HackathonId
	if _, err := judging.AssertHackathonExists(ctx, s.pool, id); err != nil {
		return nil, err
	}
	now := s.clock()

	var published int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := judging.LockConfig(ctx, tx, id); err != nil {
			return err
		}
		q := dbq.New(tx)
		existing, err := q.JudgingResultsPlacementCount(ctx, id)
		if err != nil {
			return err
		}
		if existing == 0 {
			return rpc.PreconditionFailed("There is nothing to publish yet. Compute results first, once judges have submitted. Reopening a grade clears the draft placings, so compute again after one.")
		}
		rows, err := q.JudgingResultsPublish(ctx, dbq.JudgingResultsPublishParams{HackathonID: id, Now: now})
		published = int(rows)
		return err
	})
	if err != nil {
		return nil, err
	}

	// Read before this publish is recorded: only the first one tells hackers.
	announce := false
	if published > 0 {
		before, err := judging.ResultsPublishedBefore(context.WithoutCancel(ctx), s.pool, id)
		if err != nil {
			return nil, err
		}
		announce = !before
	}

	s.record(ctx, "judging.results.publish", id, dbq.SecuritySeverityWarn, map[string]any{"placements": published})
	// Not awaited: a few hundred messages must not hold the organiser's click, and it
	// never fails.
	if announce {
		s.background.Go(func() { s.notice.ResultsPublished(context.WithoutCancel(ctx), id) })
	}
	return connect.NewResponse(&queryv1.JudgingResultsServicePublishResponse{Published: rpc.N32(published), PublishedAt: rpc.TS(now)}), nil
}

// Unpublish takes every published placing back to a draft.
func (s *Service) Unpublish(ctx context.Context, req *connect.Request[queryv1.JudgingResultsServiceUnpublishRequest]) (*connect.Response[queryv1.JudgingResultsServiceUnpublishResponse], error) {
	id := req.Msg.HackathonId
	if _, err := judging.AssertHackathonExists(ctx, s.pool, id); err != nil {
		return nil, err
	}
	rows, err := dbq.New(s.pool).JudgingResultsUnpublish(ctx, id)
	if err != nil {
		return nil, err
	}
	unpublished := int(rows)
	s.record(ctx, "judging.results.unpublish", id, dbq.SecuritySeverityWarn, map[string]any{"placements": unpublished})
	return connect.NewResponse(&queryv1.JudgingResultsServiceUnpublishResponse{Unpublished: rpc.N32(unpublished)}), nil
}
