package judgingresults

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// values are the rating values of one evaluation.
func values(ratings []dbq.JudgingResultsRatingsRow) []float64 {
	out := make([]float64, len(ratings))
	for i, r := range ratings {
		out[i] = float64(r.Value)
	}
	return out
}

// AppointmentResults is one presentation's results: each judge who wrote or started
// an evaluation, their ratings and responses once every rating is in, and the mean.
func (s *Service) AppointmentResults(ctx context.Context, req *connect.Request[queryv1.JudgingResultsServiceAppointmentResultsRequest]) (*connect.Response[queryv1.JudgingResultsServiceAppointmentResultsResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	if err := grade.ReconcileDueDrafts(ctx, s.pool, m.HackathonId, s.clock()); err != nil {
		return nil, err
	}

	q := dbq.New(s.pool)
	appointment, err := q.JudgingResultsAppointment(ctx, dbq.JudgingResultsAppointmentParams{ID: m.AppointmentId, HackathonID: m.HackathonId})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("That appointment is not in the saved schedule any more.")
	}
	if err != nil {
		return nil, err
	}

	evaluations, err := q.JudgingResultsAppointmentEvaluations(ctx, dbq.JudgingResultsAppointmentEvaluationsParams{HackathonID: m.HackathonId, AppointmentID: &appointment.ID})
	if err != nil {
		return nil, err
	}
	drafts, err := q.JudgingResultsAppointmentDrafts(ctx, dbq.JudgingResultsAppointmentDraftsParams{HackathonID: m.HackathonId, AppointmentID: &appointment.ID})
	if err != nil {
		return nil, err
	}
	elsewhere, err := q.JudgingResultsEvaluatedElsewhere(ctx, dbq.JudgingResultsEvaluatedElsewhereParams{
		HackathonID: m.HackathonId, EntryID: appointment.EntryID, ChallengeID: appointment.ChallengeID, AppointmentID: &appointment.ID,
	})
	if err != nil {
		return nil, err
	}

	ratings := map[string][]dbq.JudgingResultsRatingsRow{}
	responses := map[string][]dbq.JudgingResultsResponsesRow{}
	if len(evaluations) > 0 {
		ids := make([]string, len(evaluations))
		for i, e := range evaluations {
			ids[i] = e.ID
		}
		ratingRows, err := q.JudgingResultsRatings(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, r := range ratingRows {
			ratings[r.EvaluationID] = append(ratings[r.EvaluationID], r)
		}
		responseRows, err := q.JudgingResultsResponses(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, r := range responseRows {
			responses[r.EvaluationID] = append(responses[r.EvaluationID], r)
		}
	}
	items, err := ratingItemCount(ctx, q, m.HackathonId)
	if err != nil {
		return nil, err
	}

	// An evaluation counts once it rated every item, whether or not it answered every
	// written question.
	judged := map[string]bool{}
	var judges []*queryv1.JudgingResultsServiceAppointmentJudge
	for _, e := range evaluations {
		judged[e.JudgeID] = true
		counted := grade.HasEveryRating(len(ratings[e.ID]), items)
		judge := &queryv1.JudgingResultsServiceAppointmentJudge{
			JudgeId: e.JudgeID, JudgeName: e.JudgeName, Kind: e.Kind, EvaluationId: new(e.ID), Status: "incomplete",
			AutoSubmitted: e.AutoSubmittedAt != nil, Counted: counted, UpdatedAt: rpc.TS(e.UpdatedAt),
			Ratings: []*queryv1.JudgingResultsServiceRating{}, Responses: []*queryv1.JudgingResultsServiceAnswer{},
		}
		if e.IsComplete {
			judge.Status = "complete"
		}
		if counted {
			judge.Score = grade.EvaluationScore(values(ratings[e.ID]))
			for _, r := range ratings[e.ID] {
				judge.Ratings = append(judge.Ratings, &queryv1.JudgingResultsServiceRating{ItemId: r.ItemID, Label: r.Label, Value: r.Value})
			}
			for _, r := range responses[e.ID] {
				judge.Responses = append(judge.Responses, &queryv1.JudgingResultsServiceAnswer{ItemId: r.ItemID, Label: r.Label, Value: r.Value, IsPublic: r.IsPublic})
			}
		}
		judges = append(judges, judge)
	}
	// Still typing: a draft with nothing submitted.
	for _, d := range drafts {
		if judged[d.JudgeID] {
			continue
		}
		judges = append(judges, &queryv1.JudgingResultsServiceAppointmentJudge{
			JudgeId: d.JudgeID, JudgeName: d.JudgeName, Kind: d.Kind, Status: "drafting", UpdatedAt: rpc.TS(d.UpdatedAt),
			Ratings: []*queryv1.JudgingResultsServiceRating{}, Responses: []*queryv1.JudgingResultsServiceAnswer{},
		})
	}
	slices.SortStableFunc(judges, func(a, b *queryv1.JudgingResultsServiceAppointmentJudge) int {
		return jstext.LocaleCompare(a.JudgeName, b.JudgeName)
	})

	var scores []float64
	countedCount := 0
	for _, judge := range judges {
		if !judge.Counted {
			continue
		}
		countedCount++
		if judge.Score != nil {
			scores = append(scores, *judge.Score)
		}
	}
	return connect.NewResponse(&queryv1.JudgingResultsServiceAppointmentResultsResponse{
		Appointment: &queryv1.JudgingResultsServiceAppointment{
			Id: appointment.ID, EntryId: appointment.EntryID, ChallengeId: appointment.ChallengeID,
			StartsAt: rpc.TS(appointment.StartsAt), EndsAt: rpc.TS(appointment.EndsAt), Title: appointment.Title,
			Challenge: appointment.Challenge, Room: appointment.Room, Building: appointment.Building,
		},
		Average: grade.MeanOrNil(scores), CountedCount: rpc.N32(countedCount), HasResultsElsewhere: elsewhere, Judges: judges,
	}), nil
}

// EvaluationAudit is every evaluation in the edition, newest first: who scored which
// project in which challenge, the score, and whether the deadline submitted it.
func (s *Service) EvaluationAudit(ctx context.Context, req *connect.Request[queryv1.JudgingResultsServiceEvaluationAuditRequest]) (*connect.Response[queryv1.JudgingResultsServiceEvaluationAuditResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	if err := grade.ReconcileDueDrafts(ctx, s.pool, m.HackathonId, s.clock()); err != nil {
		return nil, err
	}

	q := dbq.New(s.pool)
	rows, err := q.JudgingResultsAudit(ctx, dbq.JudgingResultsAuditParams{HackathonID: m.HackathonId, EntryID: m.EntryId})
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	ratingRows, err := q.JudgingResultsRatingValues(ctx, ids)
	if err != nil {
		return nil, err
	}
	ratings := map[string][]float64{}
	for _, r := range ratingRows {
		ratings[r.EvaluationID] = append(ratings[r.EvaluationID], float64(r.Value))
	}
	items, err := ratingItemCount(ctx, q, m.HackathonId)
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingResultsServiceEvaluationAuditResponse{Items: make([]*queryv1.JudgingResultsServiceAuditedEvaluation, len(rows))}
	for i, r := range rows {
		res.Items[i] = &queryv1.JudgingResultsServiceAuditedEvaluation{
			Id: r.ID, EntryId: r.EntryID, Title: r.Title, ChallengeId: r.ChallengeID, Challenge: r.Challenge,
			JudgeId: r.JudgeID, JudgeName: r.JudgeName, Kind: r.Kind, AppointmentId: r.AppointmentID, IsComplete: r.IsComplete,
			Revision: r.Revision, SubmittedAt: rpc.TS(r.SubmittedAt), AutoSubmittedAt: rpc.TSPtr(r.AutoSubmittedAt), UpdatedAt: rpc.TS(r.UpdatedAt),
			AutoSubmitted: r.AutoSubmittedAt != nil, Score: grade.EvaluationScore(ratings[r.ID]),
			// Whether placings count it: it rated every item.
			Counted: grade.HasEveryRating(len(ratings[r.ID]), items),
		}
	}
	return connect.NewResponse(res), nil
}

// Revisions is every saved version of one evaluation, newest first, with the rubric so
// the snapshots' item ids can be labelled.
func (s *Service) Revisions(ctx context.Context, req *connect.Request[queryv1.JudgingResultsServiceRevisionsRequest]) (*connect.Response[queryv1.JudgingResultsServiceRevisionsResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	q := dbq.New(s.pool)
	evaluation, err := q.JudgingResultsRevisedEvaluation(ctx, dbq.JudgingResultsRevisedEvaluationParams{ID: m.EvaluationId, HackathonID: m.HackathonId})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("That evaluation no longer exists.")
	}
	if err != nil {
		return nil, err
	}
	revisions, err := q.JudgingResultsRevisions(ctx, evaluation.ID)
	if err != nil {
		return nil, err
	}
	rubric, err := q.JudgingResultsRubric(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingResultsServiceRevisionsResponse{
		Evaluation: &queryv1.JudgingResultsServiceRevisedEvaluation{
			Id: evaluation.ID, Title: evaluation.Title, Challenge: evaluation.Challenge, JudgeName: evaluation.JudgeName, Kind: evaluation.Kind,
			Revision: evaluation.Revision, IsComplete: evaluation.IsComplete, AutoSubmittedAt: rpc.TSPtr(evaluation.AutoSubmittedAt), UpdatedAt: rpc.TS(evaluation.UpdatedAt),
		},
		Revisions: make([]*queryv1.JudgingResultsServiceRevision, len(revisions)),
		Rubric:    make([]*queryv1.JudgingResultsServiceRubricItem, len(rubric)),
	}
	for i, r := range revisions {
		snapshot, err := decodeSnapshot(r.Snapshot)
		if err != nil {
			return nil, err
		}
		res.Revisions[i] = &queryv1.JudgingResultsServiceRevision{Id: r.ID, Revision: r.Revision, Snapshot: snapshot, CreatedAt: rpc.TS(r.CreatedAt)}
	}
	for i, item := range rubric {
		res.Rubric[i] = &queryv1.JudgingResultsServiceRubricItem{Id: item.ID, Kind: item.Kind, Label: item.Label}
	}
	return connect.NewResponse(res), nil
}

// decodeSnapshot reads the jsonb a revision keeps: the answers by rubric item id, and
// whether the version was complete and submitted at the deadline.
func decodeSnapshot(data []byte) (*queryv1.JudgingResultsServiceSnapshot, error) {
	var stored struct {
		grade.Answers
		IsComplete bool `json:"isComplete"`
		Auto       bool `json:"auto"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		return nil, err
	}
	snapshot := &queryv1.JudgingResultsServiceSnapshot{
		Ratings: make(map[string]int32, len(stored.Ratings)), Responses: make(map[string]*queryv1.JudgingResultsServiceSnapshotAnswer, len(stored.Responses)),
		IsComplete: stored.IsComplete, Auto: stored.Auto,
	}
	for item, value := range stored.Ratings {
		snapshot.Ratings[item] = int32(value) //nolint:gosec // A rating is 1 to 5.
	}
	for item, answer := range stored.Responses {
		snapshot.Responses[item] = &queryv1.JudgingResultsServiceSnapshotAnswer{Value: answer.Value, IsPublic: answer.IsPublic}
	}
	return snapshot, nil
}
