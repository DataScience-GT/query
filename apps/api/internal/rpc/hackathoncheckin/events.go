package hackathoncheckin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/points"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// A draft edition is one nobody outside the team is meant to know exists yet. A
// cancelled one is not hidden: people who registered need to see it is off.
const draft = "draft"

// scheduleTTL is how long the public schedule is served from the cache. Every
// attendee's phone polls it.
const scheduleTTL = time.Minute

// assertVisible refuses to serve anything belonging to a hackathon the caller cannot
// see. It is NOT_FOUND rather than FORBIDDEN: saying a hidden edition exists is most
// of the leak, and a schedule queried by hackathon id alone would give it away to
// anyone holding the uuid.
func (s *Service) assertVisible(ctx context.Context, hackathonID string) error {
	status, err := dbq.New(s.db).CheckInHackathonStatus(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return rpc.NotFound("Hackathon not found")
	}
	if err != nil {
		return err
	}
	if status != draft {
		return nil
	}
	staff, err := rpc.IsStaff(ctx)
	if err != nil {
		return err
	}
	if !staff {
		return rpc.NotFound("Hackathon not found")
	}
	return nil
}

// counts is how many people scanned into each event of the hackathon.
func (s *Service) counts(ctx context.Context, hackathonID string) (map[string]int32, error) {
	rows, err := dbq.New(s.db).CheckInAttendeeCounts(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	byEvent := make(map[string]int32, len(rows))
	for _, r := range rows {
		byEvent[r.EventID] = r.Count
	}
	return byEvent, nil
}

// GetEvents is the public schedule. It never carries a check-in code, which is
// points for anyone who never came.
func (s *Service) GetEvents(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceGetEventsRequest]) (*connect.Response[queryv1.HackathonCheckInServiceGetEventsResponse], error) {
	id := req.Msg.HackathonId
	if err := s.assertVisible(ctx, id); err != nil {
		return nil, err
	}
	items, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), eventsKey(id), scheduleTTL, func(ctx context.Context) ([]*queryv1.HackathonCheckInServiceEvent, error) {
		rows, err := dbq.New(s.db).CheckInPublicEvents(ctx, id)
		if err != nil || len(rows) == 0 {
			return nil, err
		}
		counts, err := s.counts(ctx, id)
		if err != nil {
			return nil, err
		}
		items := make([]*queryv1.HackathonCheckInServiceEvent, len(rows))
		for i, r := range rows {
			items[i] = &queryv1.HackathonCheckInServiceEvent{
				Id: r.ID, HackathonId: r.HackathonID, Name: r.Name, Description: r.Description, Type: r.Type, Location: r.Location, StartTime: rpc.TS(r.StartTime), EndTime: rpc.TS(r.EndTime),
				Points: r.Points, SelfCheckIn: r.SelfCheckIn, CreatedAt: rpc.TS(r.CreatedAt), UpdatedAt: rpc.TS(r.UpdatedAt), AttendeeCount: counts[r.ID],
			}
		}
		return items, nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceGetEventsResponse{Items: items}), nil
}

// AdminGetEvents is the schedule as staff see it: codes included, read fresh rather
// than from the public cache, since a rotated code has to show up straight away. A
// code is points for anyone who reads it; bug testers see the schedule without it.
func (s *Service) AdminGetEvents(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceAdminGetEventsRequest]) (*connect.Response[queryv1.HackathonCheckInServiceAdminGetEventsResponse], error) {
	id := req.Msg.HackathonId
	rows, err := dbq.New(s.db).CheckInEventsWithCodes(ctx, id)
	if err != nil {
		return nil, err
	}
	counts, err := s.counts(ctx, id)
	if err != nil {
		return nil, err
	}
	hideCodes := auth.IsBugTester(rpc.CallerFrom(ctx).Admin.Role)
	items := make([]*queryv1.HackathonCheckInServiceEvent, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.HackathonCheckInServiceEvent{
			Id: r.ID, HackathonId: r.HackathonID, Name: r.Name, Description: r.Description, Type: r.Type, Location: r.Location, StartTime: rpc.TS(r.StartTime), EndTime: rpc.TS(r.EndTime),
			Points: r.Points, SelfCheckIn: r.SelfCheckIn, CreatedAt: rpc.TS(r.CreatedAt), UpdatedAt: rpc.TS(r.UpdatedAt), AttendeeCount: counts[r.ID],
		}
		if !hideCodes {
			items[i].CheckInCode = r.CheckInCode
		}
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceAdminGetEventsResponse{Items: items}), nil
}

// CreateEvent adds an event. A self check-in event with no code admits nobody, and the
// toggle used to leave that for someone to notice at the door, so it gets its code now.
func (s *Service) CreateEvent(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceCreateEventRequest]) (*connect.Response[queryv1.HackathonCheckInServiceCreateEventResponse], error) {
	m := req.Msg
	q := dbq.New(s.db)
	if _, err := q.CheckInHackathonStatus(ctx, m.HackathonId); errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Hackathon not found")
	} else if err != nil {
		return nil, err
	}
	e, err := q.CheckInInsertEvent(ctx, dbq.CheckInInsertEventParams{
		HackathonID: m.HackathonId, Name: m.Name, Description: m.Description, Type: m.Type, Location: m.Location,
		StartTime: jstime.Millis(m.StartTime.AsTime()), EndTime: jstime.Millis(m.EndTime.AsTime()), Points: m.GetPoints(), SelfCheckIn: m.SelfCheckIn,
	})
	if err != nil {
		return nil, err
	}
	if e.SelfCheckIn {
		code, err := points.AssignCode(ctx, s.db, rpc.Now(), e.ID, nil, nil)
		if err != nil {
			return nil, err
		}
		e.CheckInCode = &code
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceCreateEventResponse{
		Id: e.ID, HackathonId: e.HackathonID, Name: e.Name, Description: e.Description, Type: e.Type, Location: e.Location, StartTime: rpc.TS(e.StartTime), EndTime: rpc.TS(e.EndTime),
		Points: e.Points, CheckInCode: e.CheckInCode, SelfCheckIn: e.SelfCheckIn, CreatedAt: rpc.TS(e.CreatedAt), UpdatedAt: rpc.TS(e.UpdatedAt),
	}), nil
}

// UpdateEvent edits an event. Switching self check-in on issues the first code. Only
// the off-to-on change: an existing code is never replaced here (rotating is its own
// action), and a code an admin cleared on purpose stays cleared.
func (s *Service) UpdateEvent(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceUpdateEventRequest]) (*connect.Response[queryv1.HackathonCheckInServiceUpdateEventResponse], error) {
	m := req.Msg
	q := dbq.New(s.db)
	existing, err := q.CheckInEventByID(ctx, m.EventId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Event not found")
	}
	if err != nil {
		return nil, err
	}

	// Merged with the stored times, because either may be left out.
	start, end := existing.StartTime, existing.EndTime
	arg := dbq.CheckInUpdateEventParams{
		ID: m.EventId, Name: m.Name, Description: m.Description, Type: m.Type, Location: m.Location, Points: m.Points, SelfCheckIn: m.SelfCheckIn, UpdatedAt: rpc.Now(),
	}
	if m.StartTime != nil {
		start = jstime.Millis(m.StartTime.AsTime())
		arg.StartTime = &start
	}
	if m.EndTime != nil {
		end = jstime.Millis(m.EndTime.AsTime())
		arg.EndTime = &end
	}
	if !end.After(start) {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, "End time must be after start time")
	}

	e, err := q.CheckInUpdateEvent(ctx, arg)
	if err != nil {
		return nil, err
	}
	if m.GetSelfCheckIn() && !existing.SelfCheckIn && e.CheckInCode == nil {
		code, err := points.AssignCode(ctx, s.db, rpc.Now(), e.ID, nil, nil)
		if err != nil {
			return nil, err
		}
		e.CheckInCode = &code
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceUpdateEventResponse{
		Id: e.ID, HackathonId: e.HackathonID, Name: e.Name, Description: e.Description, Type: e.Type, Location: e.Location, StartTime: rpc.TS(e.StartTime), EndTime: rpc.TS(e.EndTime),
		Points: e.Points, CheckInCode: e.CheckInCode, SelfCheckIn: e.SelfCheckIn, CreatedAt: rpc.TS(e.CreatedAt), UpdatedAt: rpc.TS(e.UpdatedAt),
	}), nil
}

// DeleteEvent removes an event. hackathon_event_attendee cascades off this row: at a
// keynote that is every badge scanned at the door, gone on one click, so it is
// refused unless forced.
func (s *Service) DeleteEvent(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceDeleteEventRequest]) (*connect.Response[queryv1.HackathonCheckInServiceDeleteEventResponse], error) {
	m := req.Msg
	q := dbq.New(s.db)
	existing, err := q.CheckInEventByID(ctx, m.EventId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Event not found")
	}
	if err != nil {
		return nil, err
	}
	scans, err := q.CheckInEventAttendeeCount(ctx, m.EventId)
	if err != nil {
		return nil, err
	}
	if scans > 0 && !m.Force {
		return nil, rpc.Refuse(connect.CodeAlreadyExists, fmt.Sprintf(
			"%d person(s) have already checked into \"%s\". Deleting the event erases those check-ins and the points they earned, permanently.", scans, existing.Name))
	}
	if err := q.CheckInDeleteEvent(ctx, m.EventId); err != nil {
		return nil, err
	}

	severity := dbq.SecuritySeverityInfo
	if scans > 0 {
		// Forcing past the refusal destroys check-in records with no undo.
		severity = dbq.SecuritySeverityCritical
	}
	s.record(ctx, audit.Entry{UserID: rpc.CallerFrom(ctx).ID, Action: "hackathon.deleteEvent", ResourceID: m.EventId, Severity: severity, Metadata: map[string]any{
		"name": existing.Name, "hackathonId": existing.HackathonID, "deletedCheckIns": scans, "forced": m.Force,
	}})
	return connect.NewResponse(&queryv1.HackathonCheckInServiceDeleteEventResponse{Success: true, DeletedCheckIns: scans}), nil
}

// GetEventCheckInCode is what the screen at the door shows. Volunteers run doors, so
// any event staff can read it; they can already check anyone in by name. A bug tester
// passes the scanner gate for reads, and this is the one read whose whole content is
// the secret.
func (s *Service) GetEventCheckInCode(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceGetEventCheckInCodeRequest]) (*connect.Response[queryv1.HackathonCheckInServiceGetEventCheckInCodeResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if auth.IsBugTester(rpc.CallerFrom(ctx).Admin.Role) {
		return nil, rpc.Forbidden("Event staff access required")
	}
	e, err := s.event(ctx, m.EventId, m.HackathonId)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceGetEventCheckInCodeResponse{
		Id: e.ID, HackathonId: e.HackathonID, Name: e.Name, Location: e.Location, StartTime: rpc.TS(e.StartTime), EndTime: rpc.TS(e.EndTime), Points: e.Points, SelfCheckIn: e.SelfCheckIn, CheckInCode: e.CheckInCode,
	}), nil
}

// GenerateEventCheckInCode issues a code, or replaces the current one. Rotating is the
// answer to a code that got posted in a group chat: the old one stops working at once.
func (s *Service) GenerateEventCheckInCode(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceGenerateEventCheckInCodeRequest]) (*connect.Response[queryv1.HackathonCheckInServiceGenerateEventCheckInCodeResponse], error) {
	m := req.Msg
	e, err := s.event(ctx, m.EventId, m.HackathonId)
	if err != nil {
		return nil, err
	}
	code, err := points.AssignCode(ctx, s.db, rpc.Now(), e.ID, e.CheckInCode, nil)
	if err != nil {
		return nil, err
	}
	action := "hackathon.generateEventCheckInCode"
	if e.CheckInCode != nil {
		action = "hackathon.rotateEventCheckInCode"
	}
	s.record(ctx, audit.Entry{UserID: rpc.CallerFrom(ctx).ID, Action: action, ResourceID: e.ID, Metadata: map[string]any{"hackathonId": e.HackathonID, "name": e.Name}})
	return connect.NewResponse(&queryv1.HackathonCheckInServiceGenerateEventCheckInCodeResponse{CheckInCode: code}), nil
}

// ClearEventCheckInCode takes the code away. Self check-in stays switched however it
// was; with no code there is nothing to type, so it simply stops admitting anyone.
func (s *Service) ClearEventCheckInCode(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceClearEventCheckInCodeRequest]) (*connect.Response[queryv1.HackathonCheckInServiceClearEventCheckInCodeResponse], error) {
	m := req.Msg
	e, err := s.event(ctx, m.EventId, m.HackathonId)
	if err != nil {
		return nil, err
	}
	if err := dbq.New(s.db).CheckInClearCode(ctx, dbq.CheckInClearCodeParams{ID: e.ID, UpdatedAt: rpc.Now()}); err != nil {
		return nil, err
	}
	s.record(ctx, audit.Entry{UserID: rpc.CallerFrom(ctx).ID, Action: "hackathon.clearEventCheckInCode", ResourceID: e.ID, Metadata: map[string]any{"hackathonId": e.HackathonID, "name": e.Name}})
	return connect.NewResponse(&queryv1.HackathonCheckInServiceClearEventCheckInCodeResponse{Success: true}), nil
}
