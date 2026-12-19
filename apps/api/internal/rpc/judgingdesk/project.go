package judgingdesk

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// answers are a judge's ratings and written responses to one evaluation, by rubric
// item.
type answers struct {
	ratings   map[string]int32
	responses map[string]*queryv1.JudgingDeskServiceAnswer
}

// answersOf is the ratings and responses of each evaluation.
func answersOf(ctx context.Context, db dbq.DBTX, evaluationIDs []string) (map[string]*answers, error) {
	found := map[string]*answers{}
	if len(evaluationIDs) == 0 {
		return found, nil
	}
	of := func(id string) *answers {
		if found[id] == nil {
			found[id] = &answers{map[string]int32{}, map[string]*queryv1.JudgingDeskServiceAnswer{}}
		}
		return found[id]
	}
	q := dbq.New(db)
	ratings, err := q.DeskRatings(ctx, evaluationIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range ratings {
		of(r.EvaluationID).ratings[r.ItemID] = r.Value
	}
	responses, err := q.DeskResponses(ctx, evaluationIDs)
	if err != nil {
		return nil, err
	}
	for _, r := range responses {
		of(r.EvaluationID).responses[r.ItemID] = &queryv1.JudgingDeskServiceAnswer{Value: r.Value, IsPublic: r.IsPublic}
	}
	return found, nil
}

// values are the rating values of an evaluation.
func (a *answers) values() []float64 {
	if a == nil {
		return nil
	}
	values := make([]float64, 0, len(a.ratings))
	for _, rating := range a.ratings {
		values = append(values, float64(rating))
	}
	return values
}

// Project is one project as the evaluation editor needs it: the project (names only
// for the team), the rubric, the judge's draft or evaluation, whether they can write
// now and against what deadline, and scores once they may see them.
func (s *Service) Project(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceProjectRequest]) (*connect.Response[queryv1.JudgingDeskServiceProjectResponse], error) {
	m := req.Msg
	hackathonID := m.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, false)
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
	seat, err := grade.SeatOf(ctx, s.db, judge.JudgeID, challenges)
	if err != nil {
		return nil, err
	}
	challenge, err := grade.EvaluatedChallenge(judge, challenges, m.GetChallengeId(), seat)
	if err != nil {
		return nil, err
	}
	entry, err := grade.LoadEntryInChallenge(ctx, s.db, grade.EntryInput{HackathonID: hackathonID, EntryID: m.EntryId, Challenge: challenge})
	if err != nil {
		return nil, err
	}

	members, err := q.DeskEntryMembers(ctx, entry.ID)
	if err != nil {
		return nil, err
	}
	tags, err := tagsOf(ctx, s.db, judge, challenges, []string{entry.ID})
	if err != nil {
		return nil, err
	}
	// A bare marker, as in the project list: never who or why.
	flagged, err := checkin.FlaggedEntryIDs(ctx, s.db, hackathonID, []string{entry.ID})
	if err != nil {
		return nil, err
	}
	rubric, err := q.GradeRubric(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	switches, err := grade.JudgingSwitches(ctx, s.db, hackathonID)
	if err != nil {
		return nil, err
	}

	task := dbq.DeskEvaluationOfParams{JudgeID: judge.JudgeID, EntryID: entry.ID, ChallengeID: challenge.ID}
	evaluation, err := q.DeskEvaluationOf(ctx, task)
	hasEvaluation := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	draft, err := q.DeskDraftOf(ctx, dbq.DeskDraftOfParams(task))
	hasDraft := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// Every judge's, narrowed to what says who has the project.
	graders, err := q.DeskGraders(ctx, dbq.DeskGradersParams{EntryID: entry.ID, ChallengeID: challenge.ID})
	if err != nil {
		return nil, err
	}
	rows, err := q.DeskHolders(ctx, dbq.DeskHoldersParams{EntryID: entry.ID, ChallengeID: challenge.ID})
	if err != nil {
		return nil, err
	}
	holders := make([]grade.Draft, len(rows))
	for i, row := range rows {
		holders[i] = grade.Draft{JudgeID: row.JudgeID, UpdatedAt: row.UpdatedAt, DeadlineAt: row.DeadlineAt}
	}
	input := grade.AccessInput{HackathonID: hackathonID, JudgeID: judge.JudgeID, EntryID: entry.ID, Challenge: challenge, Challenges: challenges}
	if hasEvaluation {
		input.Evaluation = &judging.TimingEvaluation{AppointmentID: evaluation.AppointmentID}
	}
	at := rpc.Now()
	access, err := grade.EvaluationAccess(ctx, s.db, input, at)
	if err != nil {
		return nil, err
	}
	state := grade.StateOf(judge.JudgeID, graders, holders, at, access.ReservedUntil != nil)
	// Another judge's project stays readable; it cannot be written to. One reserved
	// for another judge is shut by the timing, which says when it opens.
	gradedElsewhere := grade.Refusal(state, challenge.Label)
	var presentationRoom *queryv1.JudgingDeskServiceRoom
	if access.Presentation != nil {
		if presentationRoom, err = s.roomSummary(ctx, access.Presentation.RoomID, challenges); err != nil {
			return nil, err
		}
	}

	// An evaluation counts once it rated every rating item, as placings count it: a
	// draft submitted at the deadline with a response left empty still does.
	items := ratingItems(rubric)

	// A judge sees how a project is scoring once they have judged it themselves, or
	// (members only) when organizers show every score. Guests never see the overall
	// score across challenges.
	var scores *queryv1.JudgingDeskServiceScores
	var mine *answers
	if hasEvaluation || (judge.Kind == judging.KindMember && switches.ShowAllScores) {
		submitted, err := q.DeskEntryEvaluations(ctx, entry.ID)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(submitted))
		for i, e := range submitted {
			ids[i] = e.ID
		}
		byEvaluation, err := answersOf(ctx, s.db, ids)
		if err != nil {
			return nil, err
		}
		scored := make([]grade.Scored, len(submitted))
		for i, e := range submitted {
			values := byEvaluation[e.ID].values()
			scored[i] = grade.Scored{ChallengeID: e.ChallengeID, RatingsComplete: grade.HasEveryRating(len(values), items), Ratings: values}
		}
		scores = &queryv1.JudgingDeskServiceScores{Challenge: scoreOf(grade.ScopedScore(scored, challenge.ID))}
		if judge.Kind == judging.KindMember {
			scores.Overall = scoreOf(grade.OverallScore(scored))
		}
		if hasEvaluation {
			mine = byEvaluation[evaluation.ID]
		}
	}

	open := switches.State == "open"
	res := &queryv1.JudgingDeskServiceProjectResponse{
		Entry: &queryv1.JudgingDeskServiceEntry{
			Id: entry.ID, Title: entry.Title, Description: entry.Description, SubmissionUrl: entry.SubmissionURL,
			DemoLinks: entry.DemoLinks, VideoUrl: entry.VideoURL, Technologies: entry.Technologies,
			ParticipantCount: entry.ParticipantCount, Challenges: tags[entry.ID], Flagged: flagged[entry.ID],
		},
		Challenge: &queryv1.JudgingDeskServiceChallenge{Id: challenge.ID, Label: challenge.Label, Mode: modeOf(challenges, challenge)},
		// Where the project stands for this judge: theirs, graded by another judge,
		// being graded by one, reserved for the judge assigned to it, or open. Never
		// which judge.
		Grading: string(state),
		Scores:  scores,
		Access: &queryv1.JudgingDeskServiceAccess{
			JudgingState:    switches.State,
			CanEdit:         open && access.Timing.CanEdit && gradedElsewhere == "",
			GradedElsewhere: gradedElsewhere != "",
			// Shut because the presentation's deadline passed: scores are final.
			Ended: open && gradedElsewhere == "" && !access.Timing.CanEdit && access.Timing.Ended,
			// Shut only because the judge is not in the room that serves this
			// challenge: a slot exists and has no start to wait for.
			NeedsRoom: open && gradedElsewhere == "" && !access.Timing.CanEdit && access.Timing.OpensAt == nil && !access.Timing.Ended && access.Presentation != nil,
		},
		ServerNow: rpc.TS(rpc.Now()),
	}
	res.Entry.Members = members
	for _, item := range rubric {
		out := &queryv1.JudgingDeskServiceRubricItem{
			Id: item.ID, Kind: item.Kind, Label: item.Label, Description: item.Description, Required: item.Kind == "rating" || item.Required,
		}
		// Who will read this judge's answer: the team, the judge's choice, or
		// organizers only.
		if item.Kind == "response" {
			out.Visibility = new(grade.ResponseVisibility(item, judge.Kind))
		}
		res.Rubric = append(res.Rubric, out)
	}
	if hasEvaluation {
		res.Evaluation = &queryv1.JudgingDeskServiceEvaluation{
			Id: evaluation.ID, Revision: evaluation.Revision, IsComplete: evaluation.IsComplete,
			SubmittedAt: rpc.TS(evaluation.SubmittedAt), AutoSubmittedAt: rpc.TSPtr(evaluation.AutoSubmittedAt), UpdatedAt: rpc.TS(evaluation.UpdatedAt),
			Ratings: map[string]int32{}, Responses: map[string]*queryv1.JudgingDeskServiceAnswer{},
		}
		if mine != nil {
			res.Evaluation.Ratings, res.Evaluation.Responses = mine.ratings, mine.responses
		}
		if values := mine.values(); grade.HasEveryRating(len(values), items) {
			res.Evaluation.Score = grade.EvaluationScore(values)
		}
	}
	if hasDraft {
		saved := grade.DecodeAnswers(draft.Ratings, draft.Responses)
		res.Draft = &queryv1.JudgingDeskServiceDraft{
			Ratings: map[string]int32{}, Responses: map[string]*queryv1.JudgingDeskServiceAnswer{},
			Revision: draft.Revision, DeadlineAt: rpc.TSPtr(draft.DeadlineAt), UpdatedAt: rpc.TS(draft.UpdatedAt),
		}
		for id, value := range saved.Ratings {
			res.Draft.Ratings[id] = int32(value)
		}
		for id, response := range saved.Responses {
			res.Draft.Responses[id] = &queryv1.JudgingDeskServiceAnswer{Value: response.Value, IsPublic: response.IsPublic}
		}
	}

	switch {
	case !open && switches.State == "closed":
		res.Access.Reason = new(closedState)
	case !open:
		res.Access.Reason = new(notOpenYet)
	case gradedElsewhere != "":
		res.Access.Reason = &gradedElsewhere
	case !access.Timing.CanEdit:
		res.Access.Reason = &access.Timing.Reason
	}
	if access.Timing.CanEdit && gradedElsewhere == "" {
		res.Access.DeadlineAt = rpc.TSPtr(access.Timing.DeadlineAt)
	}
	if !access.Timing.CanEdit && gradedElsewhere == "" {
		res.Access.OpensAt = rpc.TSPtr(access.Timing.OpensAt)
	}
	if access.Presentation != nil && presentationRoom != nil {
		p := access.Presentation
		res.Presentation = &queryv1.JudgingDeskServiceProjectPresentation{
			StartsAt: rpc.TS(p.StartsAt), DeadlineAt: rpc.TS(p.DeadlineAt), EndsAt: rpc.TS(p.EndsAt),
			RoomName: presentationRoom.Name, BuildingName: presentationRoom.BuildingName,
		}
	}
	return connect.NewResponse(res), nil
}

func scoreOf(summary grade.ScoreSummary) *queryv1.JudgingDeskServiceScore {
	return &queryv1.JudgingDeskServiceScore{Score: summary.Score, Count: int32(summary.Count)} //nolint:gosec // G115: a count of evaluations of one project
}
