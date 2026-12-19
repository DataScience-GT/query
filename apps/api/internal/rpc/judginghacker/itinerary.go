package judginghacker

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/points"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Itinerary is the project's challenges always, and its rooms, times and statuses
// once organisers publish the itinerary. In emergency mode (with the itinerary
// published) any checked-in hacker can look up any project, found through
// SearchProjects, because claims may be what broke.
func (s *Service) Itinerary(ctx context.Context, req *connect.Request[queryv1.JudgingHackerServiceItineraryRequest]) (*connect.Response[queryv1.JudgingHackerServiceItineraryResponse], error) {
	m, caller := req.Msg, userID(ctx)
	at := rpc.Now()
	if err := judging.RequireCheckedIn(ctx, s.pool, m.HackathonId, caller); err != nil {
		return nil, err
	}
	config, err := judging.ReadConfigFlags(ctx, s.pool, m.HackathonId)
	if err != nil {
		return nil, err
	}
	held, err := judging.FindHeldPlace(ctx, s.pool, m.HackathonId, caller)
	if err != nil {
		return nil, err
	}
	ownEntryID := ""
	if held != nil && held.DeletedAt == nil {
		ownEntryID = held.EntryID
	}
	lookupOpen := config.EmergencyMode && config.ItineraryPublished
	if m.EntryId != nil && *m.EntryId != ownEntryID && !lookupOpen {
		return nil, rpc.Forbidden("You can only see your own project's judging schedule.")
	}

	res := &queryv1.JudgingHackerServiceItineraryResponse{Published: config.ItineraryPublished, Emergency: config.EmergencyMode, ServerNow: rpc.TS(at)}
	entryID := ownEntryID
	if m.EntryId != nil {
		entryID = *m.EntryId
	}
	if entryID == "" {
		return connect.NewResponse(res), nil
	}

	q := dbq.New(s.pool)
	entry, err := q.HackerLiveEntry(ctx, dbq.HackerLiveEntryParams{ID: entryID, HackathonID: m.HackathonId})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("That project is no longer in judging.")
	}
	if err != nil {
		return nil, err
	}
	challenges, err := q.GradeChallenges(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	entryChallengeIDs, err := q.JudgingAdminEntryChallengeIDs(ctx, entry.ID)
	if err != nil {
		return nil, err
	}
	res.Entry = &queryv1.JudgingHackerServiceItineraryEntry{Id: entry.ID, Title: entry.Title}
	for _, c := range judging.VisibleChallenges(challenges, entryChallengeIDs) {
		res.Challenges = append(res.Challenges, &queryv1.JudgingHackerServiceVisibleChallenge{Id: c.ID, Label: c.Label, Mode: c.Mode, Children: c.Children})
	}
	if !config.ItineraryPublished {
		return connect.NewResponse(res), nil
	}

	// Drafts past their deadline count as submitted; without this a slot a judge
	// timed out on would read as missed until some judge's desk loads.
	if err := grade.ReconcileDueDrafts(ctx, s.pool, m.HackathonId, at); err != nil {
		return nil, err
	}
	rooms, err := q.ScheduleRooms(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	appointments, err := q.HackerAppointments(ctx, dbq.HackerAppointmentsParams{HackathonID: m.HackathonId, EntryID: entry.ID})
	if err != nil {
		return nil, err
	}
	evaluations, err := q.HackerEvaluations(ctx, dbq.HackerEvaluationsParams{HackathonID: m.HackathonId, EntryID: entry.ID})
	if err != nil {
		return nil, err
	}

	in := judging.ItineraryInput{Challenges: challenges, EntryChallengeIDs: entryChallengeIDs, Now: at}
	for _, r := range rooms {
		in.Rooms = append(in.Rooms, judging.ItineraryRoom{
			ID: r.JudgingRoom.ID, ChallengeID: r.JudgingRoom.ChallengeID, Name: r.JudgingRoom.Name, Kind: r.JudgingRoom.Kind,
			Building: r.BuildingName, DisplayOrder: r.JudgingRoom.DisplayOrder, Archived: r.JudgingRoom.ArchivedAt != nil,
		})
	}
	for _, a := range appointments {
		in.Appointments = append(in.Appointments, judging.ItineraryAppointment{
			ID: a.ID, ChallengeID: a.ChallengeID, RoomID: a.RoomID, StartsAt: a.StartsAt, DeadlineAt: a.DeadlineAt, EndsAt: a.EndsAt,
		})
	}
	for _, e := range evaluations {
		in.Evaluations = append(in.Evaluations, judging.Evaluation{
			JudgeID: e.JudgeID, ChallengeID: e.ChallengeID, AppointmentID: e.AppointmentID, RatingsComplete: e.RatingsComplete,
		})
	}
	itinerary := judging.BuildItinerary(in)

	for _, a := range itinerary.Appointments {
		res.Appointments = append(res.Appointments, &queryv1.JudgingHackerServiceAppointment{
			Id: a.ID, ChallengeId: a.ChallengeID, Challenge: a.Challenge, Children: a.Children,
			Room: a.Room, Building: a.Building, StartsAt: rpc.TS(a.StartsAt), EndsAt: rpc.TS(a.EndsAt), Status: a.Status,
		})
	}
	for _, u := range itinerary.Unscheduled {
		view := &queryv1.JudgingHackerServiceUnscheduled{ChallengeId: u.ChallengeID, Challenge: u.Challenge, Children: u.Children, Judged: u.Judged}
		for _, r := range u.Rooms {
			view.Rooms = append(view.Rooms, &queryv1.JudgingHackerServiceTable{Name: r.Name, Kind: r.Kind, Building: r.Building})
		}
		res.Unscheduled = append(res.Unscheduled, view)
	}
	res.Missed, res.NextEndsAt = itinerary.Missed, rpc.TSPtr(itinerary.NextEndsAt)
	return connect.NewResponse(res), nil
}

// Feedback is the written feedback on the caller's project: public responses that
// exist, from evaluations that hold every rating (the ones placings count). No judge
// names and no scores. Hidden in emergency mode.
func (s *Service) Feedback(ctx context.Context, req *connect.Request[queryv1.JudgingHackerServiceFeedbackRequest]) (*connect.Response[queryv1.JudgingHackerServiceFeedbackResponse], error) {
	hackathonID, caller := req.Msg.HackathonId, userID(ctx)
	if err := judging.RequireCheckedIn(ctx, s.pool, hackathonID, caller); err != nil {
		return nil, err
	}
	config, err := judging.ReadConfigFlags(ctx, s.pool, hackathonID)
	if err != nil {
		return nil, err
	}
	if config.EmergencyMode {
		return connect.NewResponse(&queryv1.JudgingHackerServiceFeedbackResponse{Available: false}), nil
	}
	res := &queryv1.JudgingHackerServiceFeedbackResponse{Available: true}
	held, err := judging.FindHeldPlace(ctx, s.pool, hackathonID, caller)
	if err != nil {
		return nil, err
	}
	if held == nil || held.DeletedAt != nil {
		return connect.NewResponse(res), nil
	}

	q := dbq.New(s.pool)
	evaluations, err := q.HackerFeedbackEvaluations(ctx, dbq.HackerFeedbackEvaluationsParams{HackathonID: hackathonID, EntryID: held.EntryID})
	if err != nil {
		return nil, err
	}
	if len(evaluations) == 0 {
		return connect.NewResponse(res), nil
	}
	ids := make([]string, len(evaluations))
	feedback := make([]judging.FeedbackEvaluation, len(evaluations))
	for i, e := range evaluations {
		ids[i], feedback[i] = e.ID, judging.FeedbackEvaluation{ID: e.ID, ChallengeID: e.ChallengeID, SubmittedAt: e.SubmittedAt}
	}
	rows, err := q.HackerFeedbackResponses(ctx, ids)
	if err != nil {
		return nil, err
	}
	responses := make([]judging.FeedbackResponse, len(rows))
	for i, r := range rows {
		responses[i] = judging.FeedbackResponse{EvaluationID: r.EvaluationID, Label: r.Label, DisplayOrder: r.DisplayOrder, Value: r.Value}
	}
	challenges, err := q.GradeChallenges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	for _, item := range judging.GroupFeedback(feedback, responses, challenges) {
		out := &queryv1.JudgingHackerServiceFeedbackItem{Challenge: item.Challenge}
		for _, a := range item.Responses {
			out.Responses = append(out.Responses, &queryv1.JudgingHackerServiceFeedbackAnswer{Label: a.Label, Value: a.Value})
		}
		res.Items = append(res.Items, out)
	}
	return connect.NewResponse(res), nil
}

// SearchProjects is the emergency-mode lookup by title, so a hacker whose claim is
// missing can still find where their project presents.
func (s *Service) SearchProjects(ctx context.Context, req *connect.Request[queryv1.JudgingHackerServiceSearchProjectsRequest]) (*connect.Response[queryv1.JudgingHackerServiceSearchProjectsResponse], error) {
	m := req.Msg
	query, err := trimmed("query", m.Query, 2, 100)
	if err != nil {
		return nil, err
	}
	if err := judging.RequireCheckedIn(ctx, s.pool, m.HackathonId, userID(ctx)); err != nil {
		return nil, err
	}
	config, err := judging.ReadConfigFlags(ctx, s.pool, m.HackathonId)
	if err != nil {
		return nil, err
	}
	if !config.EmergencyMode || !config.ItineraryPublished {
		return nil, rpc.Forbidden("Project search opens only if organizers switch judging to emergency mode.")
	}
	found, err := dbq.New(s.pool).HackerSearchProjects(ctx, dbq.HackerSearchProjectsParams{HackathonID: m.HackathonId, Pattern: "%" + points.LikeEscape(query) + "%"})
	if err != nil {
		return nil, err
	}
	res := &queryv1.JudgingHackerServiceSearchProjectsResponse{}
	for _, p := range found {
		res.Items = append(res.Items, &queryv1.JudgingHackerServiceProject{Id: p.ID, Title: p.Title})
	}
	return connect.NewResponse(res), nil
}
