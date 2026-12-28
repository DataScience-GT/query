package judgingdesk

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	dberr "github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// memberSeat is a member's seat, for the rule that a sponsor's challenge is graded
// from its room. A guest is locked to their room's challenge and needs no seat.
func (s *Service) memberSeat(ctx context.Context, judge *judging.Principal, challenges []dbq.JudgingChallenge) (*grade.Seat, error) {
	if judge.Kind != judging.KindMember {
		return nil, nil
	}
	return grade.SeatOf(ctx, s.db, judge.JudgeID, challenges)
}

// taskOf is the (judge, project, challenge) an evaluation or draft is keyed by.
func taskOf(judgeID, entryID, challengeID string) dbq.DeskEvaluationOfParams {
	return dbq.DeskEvaluationOfParams{JudgeID: judgeID, EntryID: entryID, ChallengeID: challengeID}
}

// conflictOn is err, or a conflict with message when it is a unique violation: the
// same write came from another window at the same moment.
func conflictOn(err error, message string) error {
	if dberr.IsUniqueViolation(err) {
		return rpc.Conflict(message)
	}
	return err
}

// readyToWrite runs the checks a write to a project starts with, in its transaction:
// judging is open, a guest's session is live, and the project is one the judge may
// grade.
func readyToWrite(ctx context.Context, tx pgx.Tx, judge *judging.Principal, hackathonID, entryID string, challenge dbq.JudgingChallenge) error {
	if err := grade.AssertJudgingOpen(ctx, tx, hackathonID); err != nil {
		return err
	}
	if err := grade.AssertGuestSeated(ctx, tx, judge, rpc.Now()); err != nil {
		return err
	}
	_, err := grade.LoadEntryInChallenge(ctx, tx, grade.EntryInput{HackathonID: hackathonID, EntryID: entryID, Challenge: challenge, Judge: judge})
	return err
}

// claim is what a judge who has not graded a project yet and is about to write to it
// needs first: the project is free, and at an untimed challenge their queue offers it.
// hasDraft says the judge already holds a draft of it, which skips the queue check.
// skip is what the judge turned down; only StartGrading is told.
func claim(ctx context.Context, tx pgx.Tx, judge *judging.Principal, hackathonID, entryID string, challenge dbq.JudgingChallenge, challenges []dbq.JudgingChallenge, hasDraft bool, skip []string) error {
	if err := grade.ClaimGrading(ctx, tx, grade.ClaimInput{JudgeID: judge.JudgeID, EntryID: entryID, Challenge: challenge}, rpc.Now()); err != nil {
		return err
	}
	// Starting a project means taking one their queue offers.
	if hasDraft {
		return nil
	}
	return grade.AssertQueueOffers(ctx, tx, grade.OfferInput{
		HackathonID: hackathonID, JudgeID: judge.JudgeID, EntryID: entryID, Challenge: challenge, Challenges: challenges, Accounts: grade.Accounts(judge), Skip: skip,
	}, rpc.Now())
}

// found is a row read for a transaction that may be absent.
func found(err error) (bool, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// NextProject is the next project for this judge to grade, in the challenge they pick
// or the one they sit at. Each judge walks the projects in an order of their own, so
// judges at one table rarely reach for the same one. Only open projects: not graded,
// not held by another judge. At an untimed challenge only the first QueueWindowSize of
// them are on offer, and skip passes over projects the judge turned down (a team away
// from its table). At a scheduled challenge, only presentations running now in the
// judge's room.
func (s *Service) NextProject(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceNextProjectRequest]) (*connect.Response[queryv1.JudgingDeskServiceNextProjectResponse], error) {
	m := req.Msg
	hackathonID := m.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, false)
	if err != nil {
		return nil, err
	}
	at := rpc.Now()
	if err := grade.ReconcileDueDrafts(ctx, s.db, hackathonID, at); err != nil {
		return nil, err
	}
	challenges, err := dbq.New(s.db).GradeChallenges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	seat, err := grade.SeatOf(ctx, s.db, judge.JudgeID, challenges)
	if err != nil {
		return nil, err
	}
	challenge, err := grade.EvaluatedChallenge(judge, challenges, m.GetChallengeId(), seat)
	if err != nil {
		return nil, err
	}
	res := &queryv1.JudgingDeskServiceNextProjectResponse{
		Challenge: &queryv1.JudgingDeskServiceChallenge{Id: challenge.ID, Label: challenge.Label, Mode: modeOf(challenges, challenge)},
	}

	queue, err := grade.LoadQueue(ctx, s.db, grade.QueueInput{
		HackathonID: hackathonID, JudgeID: judge.JudgeID, Challenge: challenge, Seat: seat, FilterID: m.GetChallengeId(), Accounts: grade.Accounts(judge),
	}, at)
	if err != nil {
		return nil, err
	}
	if queue.NeedsRoom {
		res.NeedsRoom = true
		return connect.NewResponse(res), nil
	}
	// The schedule decides who sees what at a scheduled challenge.
	window := grade.QueueWindowSize
	if queue.Timed {
		window = grade.Unlimited
	}
	entryID := grade.NextToGrade(judge.JudgeID, challenge.ID, queue.Candidates, m.Skip, window)
	if entryID != "" {
		res.EntryId = &entryID
	} else {
		res.AllSkipped = len(grade.Window(judge.JudgeID, challenge.ID, queue.Candidates, window)) > 0
	}
	return connect.NewResponse(res), nil
}

// StartGrading opens a project to grade it. It runs the checks a first save would (the
// project is free, the queue offers it) and, when they pass, creates or touches the
// judge's draft with no answers needed, so the hold starts as the judge opens the
// project rather than at their first save. The draft keeps SaveDraft's deadline and
// revision, so the editor carries on from it.
func (s *Service) StartGrading(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceStartGradingRequest]) (*connect.Response[queryv1.JudgingDeskServiceStartGradingResponse], error) {
	m := req.Msg
	hackathonID := m.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, true)
	if err != nil {
		return nil, err
	}
	if err := grade.ReconcileDueDrafts(ctx, s.db, hackathonID, rpc.Now()); err != nil {
		return nil, err
	}
	challenges, err := dbq.New(s.db).GradeChallenges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	seat, err := s.memberSeat(ctx, judge, challenges)
	if err != nil {
		return nil, err
	}
	challenge, err := grade.EvaluatedChallenge(judge, challenges, m.GetChallengeId(), seat)
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingDeskServiceStartGradingResponse{}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := readyToWrite(ctx, tx, judge, hackathonID, m.EntryId, challenge); err != nil {
			return err
		}
		q := dbq.New(tx)
		task := taskOf(judge.JudgeID, m.EntryId, challenge.ID)
		draft, err := q.DeskDraftForUpdate(ctx, dbq.DeskDraftForUpdateParams(task))
		hasDraft, err := found(err)
		if err != nil {
			return err
		}
		res.Revision, res.DeadlineAt = draft.Revision, rpc.TSPtr(draft.DeadlineAt)
		_, err = q.DeskEvaluationOf(ctx, task)
		if hasEvaluation, err := found(err); err != nil || hasEvaluation {
			// Their own graded project is theirs to edit; there is nothing to hold.
			return err
		}

		if err := claim(ctx, tx, judge, hackathonID, m.EntryId, challenge, challenges, hasDraft, m.Skip); err != nil {
			return err
		}
		access, err := grade.EvaluationAccess(ctx, tx, grade.AccessInput{
			HackathonID: hackathonID, JudgeID: judge.JudgeID, EntryID: m.EntryId, Challenge: challenge, Challenges: challenges, Grace: judging.DeadlineGrace,
		}, rpc.Now())
		if err != nil {
			return err
		}
		if !access.Timing.CanEdit {
			return rpc.PreconditionFailed(access.Timing.Reason)
		}

		// As SaveDraft stamps a draft that is not an edit of an evaluation.
		deadlineAt := access.Timing.DeadlineAt
		if deadlineAt == nil {
			deadlineAt = draft.DeadlineAt
		}
		if hasDraft {
			err = q.DeskDraftOpen(ctx, dbq.DeskDraftOpenParams{ID: draft.ID, AppointmentID: access.Timing.AppointmentID, DeadlineAt: deadlineAt, UpdatedAt: rpc.Now()})
		} else {
			err = q.DeskDraftInsert(ctx, dbq.DeskDraftInsertParams{
				HackathonID: hackathonID, JudgeID: judge.JudgeID, EntryID: m.EntryId, ChallengeID: challenge.ID,
				AppointmentID: access.Timing.AppointmentID, Ratings: []byte("{}"), Responses: []byte("{}"), DeadlineAt: deadlineAt, UpdatedAt: rpc.Now(),
			})
		}
		res.Held, res.DeadlineAt = true, rpc.TSPtr(deadlineAt)
		return err
	})
	if err != nil {
		return nil, conflictOn(err, "This project was just opened from another window. Reload to pick up the latest.")
	}
	return connect.NewResponse(res), nil
}

// ReleaseGrading gives back a project the judge opened (StartGrading) and never saved
// to: it deletes their own draft while it is still revision 0, and only when they have
// no evaluation of the project. A saved draft is work and stays. It is called when the
// judge skips a project or leaves its sheet unsaved, so a skipped project is not held
// for the grading hold and an accidental open of a scheduled presentation is not held
// until its deadline. It touches only the judge's own draft, so it needs no seat or
// sponsor check.
func (s *Service) ReleaseGrading(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceReleaseGradingRequest]) (*connect.Response[queryv1.JudgingDeskServiceReleaseGradingResponse], error) {
	m := req.Msg
	hackathonID := m.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, false)
	if err != nil {
		return nil, err
	}
	challenges, err := dbq.New(s.db).GradeChallenges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	var challengeID string
	if m.ChallengeId != nil {
		if root := judging.RootOf(challenges, *m.ChallengeId); root != nil {
			challengeID = root.ID
		}
	} else {
		seat, err := s.memberSeat(ctx, judge, challenges)
		if err != nil {
			return nil, err
		}
		challenge, err := grade.EvaluatedChallenge(judge, challenges, "", seat)
		if err != nil {
			return nil, err
		}
		challengeID = challenge.ID
	}
	res := &queryv1.JudgingDeskServiceReleaseGradingResponse{}
	if challengeID == "" {
		return connect.NewResponse(res), nil
	}

	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		task := taskOf(judge.JudgeID, m.EntryId, challengeID)
		draft, err := q.DeskDraftForUpdate(ctx, dbq.DeskDraftForUpdateParams(task))
		if hasDraft, err := found(err); err != nil || !hasDraft || draft.Revision > 0 {
			return err
		}
		_, err = q.DeskEvaluationOf(ctx, task)
		if hasEvaluation, err := found(err); err != nil || hasEvaluation {
			return err
		}
		res.Released = true
		return q.DeskDraftDelete(ctx, draft.ID)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// requested is the answers a request carries, as the checks and the draft's jsonb
// read them.
func requested(ratings map[string]int32, responses map[string]*queryv1.JudgingDeskServiceAnswer) grade.Answers {
	a := grade.Answers{Ratings: make(map[string]float64, len(ratings)), Responses: make(map[string]grade.Response, len(responses))}
	for id, value := range ratings {
		a.Ratings[id] = float64(value)
	}
	for id, response := range responses {
		a.Responses[id] = grade.Response{Value: response.GetValue(), IsPublic: response.GetIsPublic()}
	}
	return a
}

// SaveDraft is the autosave. revision is the draft revision the editor last saw (0
// for none); a save from a stale window is refused rather than overwriting. The draft
// takes the presentation's deadline, and is submitted for the judge when it passes.
func (s *Service) SaveDraft(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceSaveDraftRequest]) (*connect.Response[queryv1.JudgingDeskServiceSaveDraftResponse], error) {
	m := req.Msg
	hackathonID := m.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, true)
	if err != nil {
		return nil, err
	}
	if err := grade.ReconcileDueDrafts(ctx, s.db, hackathonID, rpc.Now()); err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	challenges, err := q.GradeChallenges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	seat, err := s.memberSeat(ctx, judge, challenges)
	if err != nil {
		return nil, err
	}
	challenge, err := grade.EvaluatedChallenge(judge, challenges, m.ChallengeId, seat)
	if err != nil {
		return nil, err
	}
	rubric, err := q.GradeRubric(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	answers := requested(m.Ratings, m.Responses)
	if _, err := grade.CheckAnswers(rubric, answers, judge.Kind, grade.Strict); err != nil {
		return nil, err
	}
	ratings, err := json.Marshal(answers.Ratings)
	if err != nil {
		return nil, err
	}
	responses, err := json.Marshal(answers.Responses)
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingDeskServiceSaveDraftResponse{}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := readyToWrite(ctx, tx, judge, hackathonID, m.EntryId, challenge); err != nil {
			return err
		}
		q := dbq.New(tx)
		task := taskOf(judge.JudgeID, m.EntryId, challenge.ID)
		draft, err := q.DeskDraftForUpdate(ctx, dbq.DeskDraftForUpdateParams(task))
		hasDraft, err := found(err)
		if err != nil {
			return err
		}
		evaluation, err := q.DeskEvaluationOf(ctx, task)
		hasEvaluation, err := found(err)
		if err != nil {
			return err
		}

		// A project is graded once: a judge who has not graded it yet needs it free.
		// Their own draft is locked above, ahead of this.
		if !hasEvaluation {
			if err := claim(ctx, tx, judge, hackathonID, m.EntryId, challenge, challenges, hasDraft, nil); err != nil {
				return err
			}
		}
		if draft.Revision != m.Revision {
			if hasEvaluation && !hasDraft {
				return rpc.Conflict("Time ran out, so your saved answers were submitted for you. Reload to see them.")
			}
			return rpc.Conflict("Your answers changed in another window. Reload to pick up the latest before you keep going.")
		}

		input := grade.AccessInput{
			HackathonID: hackathonID, JudgeID: judge.JudgeID, EntryID: m.EntryId, Challenge: challenge, Challenges: challenges, Grace: judging.DeadlineGrace,
		}
		if hasEvaluation {
			input.Evaluation = &judging.TimingEvaluation{AppointmentID: evaluation.AppointmentID}
		}
		access, err := grade.EvaluationAccess(ctx, tx, input, rpc.Now())
		if err != nil {
			return err
		}
		if !access.Timing.CanEdit {
			return rpc.PreconditionFailed(access.Timing.Reason)
		}

		// Editing a submitted evaluation is never timed.
		var deadlineAt *time.Time
		if !hasEvaluation {
			if deadlineAt = access.Timing.DeadlineAt; deadlineAt == nil {
				deadlineAt = draft.DeadlineAt
			}
		}
		saved := rpc.Now()
		res.Revision, res.DeadlineAt, res.SavedAt = m.Revision+1, rpc.TSPtr(deadlineAt), rpc.TS(saved)
		if hasDraft {
			return q.DeskDraftSave(ctx, dbq.DeskDraftSaveParams{
				ID: draft.ID, Ratings: ratings, Responses: responses, AppointmentID: access.Timing.AppointmentID,
				DeadlineAt: deadlineAt, Revision: res.Revision, UpdatedAt: saved,
			})
		}
		return q.DeskDraftInsert(ctx, dbq.DeskDraftInsertParams{
			HackathonID: hackathonID, JudgeID: judge.JudgeID, EntryID: m.EntryId, ChallengeID: challenge.ID,
			AppointmentID: access.Timing.AppointmentID, Ratings: ratings, Responses: responses,
			DeadlineAt: deadlineAt, Revision: res.Revision, UpdatedAt: saved,
		})
	})
	if err != nil {
		return nil, conflictOn(err, "Your answers were saved from another window at the same moment. Reload to pick up the latest.")
	}
	return connect.NewResponse(res), nil
}

// Submit submits an evaluation, or a new revision of one. expected_revision is the
// revision the editor shows (0 for a first submission). Every rating and every
// required response must be answered; only a draft whose time ran out is ever
// submitted incomplete, and not through here.
func (s *Service) Submit(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceSubmitRequest]) (*connect.Response[queryv1.JudgingDeskServiceSubmitResponse], error) {
	m := req.Msg
	hackathonID := m.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, true)
	if err != nil {
		return nil, err
	}
	if err := grade.ReconcileDueDrafts(ctx, s.db, hackathonID, rpc.Now()); err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	challenges, err := q.GradeChallenges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	seat, err := s.memberSeat(ctx, judge, challenges)
	if err != nil {
		return nil, err
	}
	challenge, err := grade.EvaluatedChallenge(judge, challenges, m.ChallengeId, seat)
	if err != nil {
		return nil, err
	}
	rubric, err := q.GradeRubric(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	checked, err := grade.CheckAnswers(rubric, requested(m.Ratings, m.Responses), judge.Kind, grade.Strict)
	if err != nil {
		return nil, err
	}
	if !checked.IsComplete {
		return nil, rpc.BadRequest("Answer everything before you submit. Still to do: " + strings.Join(checked.Missing, ", ") + ".")
	}

	res := &queryv1.JudgingDeskServiceSubmitResponse{IsComplete: true}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := readyToWrite(ctx, tx, judge, hackathonID, m.EntryId, challenge); err != nil {
			return err
		}
		q := dbq.New(tx)
		task := taskOf(judge.JudgeID, m.EntryId, challenge.ID)
		// The draft first: a deadline submission holding it finishes before this reads
		// the evaluation, and then sees the result.
		_, err := q.DeskDraftForUpdate(ctx, dbq.DeskDraftForUpdateParams(task))
		hasDraft, err := found(err)
		if err != nil {
			return err
		}
		existing, err := q.DeskEvaluationForUpdate(ctx, dbq.DeskEvaluationForUpdateParams(task))
		hasExisting, err := found(err)
		if err != nil {
			return err
		}

		// A project is graded once: a first submission needs it free. The judge's own
		// draft and evaluation are locked above, ahead of this.
		if !hasExisting {
			if err := claim(ctx, tx, judge, hackathonID, m.EntryId, challenge, challenges, hasDraft, nil); err != nil {
				return err
			}
		}
		if existing.Revision != m.ExpectedRevision {
			if existing.AutoSubmittedAt != nil && m.ExpectedRevision == 0 {
				return rpc.Conflict("Time ran out, so your saved answers were submitted for you. Reload to see them.")
			}
			return rpc.Conflict("This evaluation changed in another window. Reload to see the latest before you submit.")
		}

		input := grade.AccessInput{
			HackathonID: hackathonID, JudgeID: judge.JudgeID, EntryID: m.EntryId, Challenge: challenge, Challenges: challenges, Grace: judging.DeadlineGrace,
		}
		write := grade.WriteInput{
			HackathonID: hackathonID, JudgeID: judge.JudgeID, EntryID: m.EntryId, ChallengeID: challenge.ID, Answers: checked, At: rpc.Now(),
		}
		if hasExisting {
			input.Evaluation = &judging.TimingEvaluation{AppointmentID: existing.AppointmentID}
			write.Existing = &grade.Existing{ID: existing.ID, Revision: existing.Revision}
		}
		access, err := grade.EvaluationAccess(ctx, tx, input, rpc.Now())
		if err != nil {
			return err
		}
		if !access.Timing.CanEdit {
			return rpc.PreconditionFailed(access.Timing.Reason)
		}

		write.AppointmentID = access.Timing.AppointmentID
		if hasExisting {
			write.AppointmentID = existing.AppointmentID
		}
		written, err := grade.WriteEvaluation(ctx, tx, write)
		if err != nil {
			return err
		}
		if err := q.DeskDraftDeleteOf(ctx, dbq.DeskDraftDeleteOfParams(task)); err != nil {
			return err
		}
		res.EvaluationId, res.Revision = written.EvaluationID, written.Revision
		values := make([]float64, len(checked.Ratings))
		for i, rating := range checked.Ratings {
			values[i] = float64(rating.Value)
		}
		res.Score = grade.EvaluationScore(values)
		return nil
	})
	if err != nil {
		return nil, conflictOn(err, "This evaluation was just submitted from another window. Reload to see it.")
	}
	return connect.NewResponse(res), nil
}

// MyEvaluations is everything this judge has submitted in the edition, newest first.
func (s *Service) MyEvaluations(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceMyEvaluationsRequest]) (*connect.Response[queryv1.JudgingDeskServiceMyEvaluationsResponse], error) {
	hackathonID := req.Msg.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, false)
	if err != nil {
		return nil, err
	}
	if err := grade.ReconcileDueDrafts(ctx, s.db, hackathonID, rpc.Now()); err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	rows, err := q.DeskMyEvaluations(ctx, dbq.DeskMyEvaluationsParams{JudgeID: judge.JudgeID, HackathonID: hackathonID})
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	byEvaluation, err := answersOf(ctx, s.db, ids)
	if err != nil {
		return nil, err
	}
	// The score shows once the evaluation counts, as placings count it.
	rubric, err := q.GradeRubric(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	items := ratingItems(rubric)

	res := &queryv1.JudgingDeskServiceMyEvaluationsResponse{}
	for _, row := range rows {
		item := &queryv1.JudgingDeskServiceSubmitted{
			Id: row.ID, EntryId: row.EntryID, ChallengeId: row.ChallengeID, ChallengeLabel: row.ChallengeLabel, Title: row.Title,
			Revision: row.Revision, IsComplete: row.IsComplete, SubmittedAt: rpc.TS(row.SubmittedAt), AutoSubmittedAt: rpc.TSPtr(row.AutoSubmittedAt),
			UpdatedAt: rpc.TS(row.UpdatedAt), Withdrawn: row.DeletedAt != nil,
		}
		if mine := byEvaluation[row.ID]; mine != nil {
			item.Ratings, item.Responses = mine.ratings, mine.responses
		}
		if values := byEvaluation[row.ID].values(); grade.HasEveryRating(len(values), items) {
			item.Score = grade.EvaluationScore(values)
		}
		res.Items = append(res.Items, item)
	}
	return connect.NewResponse(res), nil
}
