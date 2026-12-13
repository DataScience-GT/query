// Package hackathoncheckin serves query.v1.HackathonCheckInService: the door of a
// hackathon. Pass scans, admits by name and the check-in of judges and volunteers
// are here, and so is the event schedule they run against. Hackathon events are not
// club events.
package hackathoncheckin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/discord"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/points"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/initiative"
)

// Service is query.v1.HackathonCheckInService. Judges and volunteers are checked in
// through desk.
type Service struct {
	db    points.Conn
	desk  *checkin.Desk
	audit *audit.Recorder
}

// New reads and writes through db, which is the pool.
func New(db points.Conn, desk *checkin.Desk, rec *audit.Recorder) *Service {
	return &Service{db: db, desk: desk, audit: rec}
}

func notFound(message string) *connect.Error { return rpc.Refuse(connect.CodeNotFound, message) }
func forbidden(message string) *connect.Error {
	return rpc.Refuse(connect.CodePermissionDenied, message)
}

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

// now is the instant a write stamps, as a JavaScript Date held it.
func now() time.Time { return jstime.Millis(time.Now()) }

// record writes an audit row for a change that has committed. A person closing the
// tab must not lose it.
func (s *Service) record(ctx context.Context, e audit.Entry) {
	s.audit.Record(context.WithoutCancel(ctx), e)
}

// method is how the staffer knew who was in front of them: a pass read by the camera
// unless the client says it picked a name.
func method(m *string) string { return cmp.Or(deref(m), points.MethodScan) }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// text is the trimmed query, or the violation of the length rule it breaks.
func text(field, query string, min int) (string, error) {
	var form initiative.Form
	trimmed := form.Text(field, query, min, 120, "")
	return trimmed, form.Err()
}

// event is the event a scoped request names, which another hackathon's event is not.
func (s *Service) event(ctx context.Context, eventID, hackathonID, missing string) (dbq.HackathonEvent, error) {
	e, err := dbq.New(s.db).CheckInEvent(ctx, dbq.CheckInEventParams{ID: eventID, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return e, notFound(missing)
	}
	return e, err
}

// assertEvent is event for a caller that needs only to know it is there.
func (s *Service) assertEvent(ctx context.Context, eventID, hackathonID string) error {
	_, err := dbq.New(s.db).CheckInEventInHackathon(ctx, dbq.CheckInEventInHackathonParams{ID: eventID, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound("Event not found.")
	}
	return err
}

// asEvent is an event as the attendance rules see it.
func asEvent(e dbq.HackathonEvent) points.Event {
	return points.Event{ID: e.ID, Name: e.Name, Type: e.Type, Start: e.StartTime, End: e.EndTime, Points: e.Points}
}

// ended refuses a check-in into an event that is over, which nothing else bounds:
// a station left on the wrong event would keep handing out its points.
func ended(e dbq.HackathonEvent, suffix string) error {
	if e.EndTime.Before(time.Now()) {
		return forbidden(e.Name + " has already ended." + suffix)
	}
	return nil
}

func eventsKey(hackathonID string) string { return "hackathon:" + hackathonID + ":events" }

// evictParticipantCaches drops exactly the keys a participant status change moves:
// the hackathon row, which serves the public spots-taken line, its participant and
// analytics lists, and each person's own registrations.
func evictParticipantCaches(c *cache.Cache, hackathonID string, userIDs ...string) {
	c.Delete("hackathon:" + hackathonID)
	c.Delete("hackathon:" + hackathonID + ":participants")
	c.Delete("hackathon:" + hackathonID + ":analytics")
	for _, id := range userIDs {
		c.Delete("hackathon:registrations:" + id)
	}
}

// arrival is what checking one participant into one event did.
type arrival struct {
	name, eventName string
	points          int32
	// promoted says this scan was their arrival at the hackathon.
	promoted bool
}

// checkIn checks one accepted participant into one event and, on their first
// arrival, into the hackathon. A pass scan and the desk's manual admit are this
// same write; they differ only in how the staffer knew who was in front of them,
// which the attendance row records as its method.
func (s *Service) checkIn(ctx context.Context, hackathonID, eventID, participantID, how string) (*arrival, error) {
	caller := rpc.CallerFrom(ctx)
	q := dbq.New(s.db)

	p, err := q.CheckInParticipant(ctx, dbq.CheckInParticipantParams{ID: participantID, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("Participant not found or not registered for this hackathon.")
	}
	if err != nil {
		return nil, err
	}
	// A volunteer who is also a hacker does not credit their own points.
	if err := checkin.AssertNotSelfCheckIn(checkin.Actor{ID: caller.ID, Role: caller.Admin.Role}, p.UserID); err != nil {
		return nil, err
	}
	name := cmp.Or(deref(p.AccountName), p.Email)

	// Pending and waitlisted people are not yet admitted; rejected never are.
	if p.RegistrationStatus != "approved" && p.RegistrationStatus != "checked_in" {
		return nil, forbidden(fmt.Sprintf("%s is not accepted for this hackathon (status: %s).", name, p.RegistrationStatus))
	}
	// Banning rejects their application, so this only catches a row that predates the ban.
	banned, err := q.IsHackathonBanned(ctx, strings.ToLower(jstext.Trim(p.Email)))
	if err != nil {
		return nil, err
	}
	if banned {
		return nil, forbidden(name + " is banned from hackathons and can't be checked in.")
	}

	e, err := s.event(ctx, eventID, hackathonID, "Event not found.")
	if err != nil {
		return nil, err
	}
	// A pass is only good for the window the event runs in.
	if err := ended(e, ""); err != nil {
		return nil, err
	}

	attempt := points.Attempt{Event: asEvent(e), Participant: points.ParticipantRef{ID: p.ID, Name: name}, Method: how, ActorID: caller.ID}
	seen, err := q.CheckInHasAttended(ctx, dbq.CheckInHasAttendedParams{EventID: eventID, ParticipantID: participantID})
	if err != nil {
		return nil, err
	}
	if seen {
		return nil, rpc.Refuse(connect.CodeAlreadyExists, points.AlreadyCheckedInMessage(attempt))
	}

	// Attendance and the roster promotion are one transaction. Split, a promotion
	// failing after the attendance row committed left the scan half-done, and the
	// retry would hit the duplicate guard. A refusal for the check-in rules rolls it
	// back, so the flag for organizers is written on the pool, once it has.
	promoted := false
	err = checkin.FlaggingRuleBreaks(ctx, s.db, hackathonID, func() error {
		return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
			if _, err := points.RecordEventAttendance(ctx, tx, time.Now(), attempt); err != nil {
				return err
			}
			_, err := dbq.New(tx).CheckInPromoteParticipant(ctx, dbq.CheckInPromoteParticipantParams{ID: participantID, At: now()})
			promoted = err == nil
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		})
	})
	if err != nil {
		return nil, err
	}

	// A scan changes one event's attendee count and, on the first one, this
	// attendee's roster row. This runs at every door all weekend, so eviction stays narrow.
	c := rpc.CacheFrom(ctx)
	c.Delete(eventsKey(hackathonID))
	if promoted {
		discord.AutoAssignBlooms(ctx, s.db, hackathonID)
		evictParticipantCaches(c, hackathonID, p.UserID)
	}
	return &arrival{name: name, eventName: e.Name, points: e.Points, promoted: promoted}, nil
}

// ScanParticipantPass checks a participant in by their pass.
func (s *Service) ScanParticipantPass(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceScanParticipantPassRequest]) (*connect.Response[queryv1.HackathonCheckInServiceScanParticipantPassResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	a, err := s.checkIn(ctx, m.HackathonId, m.EventId, m.ParticipantId, points.MethodScan)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceScanParticipantPassResponse{
		Success: true, CheckedIn: a.promoted, PointsAwarded: a.points, EventName: a.eventName, Name: a.name, Message: "Successfully checked in " + a.name + "!",
	}), nil
}

// Admit checks a participant in by name, with a trail of who vouched for whom since
// no pass was read.
func (s *Service) Admit(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceAdmitRequest]) (*connect.Response[queryv1.HackathonCheckInServiceAdmitResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	a, err := s.checkIn(ctx, m.HackathonId, m.EventId, m.ParticipantId, points.MethodManual)
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Entry{UserID: rpc.CallerFrom(ctx).ID, Action: "hackathon.admit", ResourceID: m.ParticipantId, Metadata: map[string]any{
		"eventId": m.EventId, "hackathonId": m.HackathonId, "checkedIn": a.promoted,
	}})
	return connect.NewResponse(&queryv1.HackathonCheckInServiceAdmitResponse{
		Success: true, CheckedIn: a.promoted, PointsAwarded: a.points, EventName: a.eventName, Name: a.name, Message: "Successfully checked in " + a.name + "!",
	}), nil
}

// ManualEventCheckIn checks one person into an event by name. Unlike the pass scan it
// never admits anyone to the hackathon: arrival happens at the registration desk, and
// a name in a search box is not proof somebody is in the building.
func (s *Service) ManualEventCheckIn(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceManualEventCheckInRequest]) (*connect.Response[queryv1.HackathonCheckInServiceManualEventCheckInResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	caller := rpc.CallerFrom(ctx)
	p, err := dbq.New(s.db).CheckInParticipant(ctx, dbq.CheckInParticipantParams{ID: m.ParticipantId, HackathonID: m.HackathonId})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("That person is not registered for this hackathon.")
	}
	if err != nil {
		return nil, err
	}
	e, err := s.event(ctx, m.EventId, m.HackathonId, "Event not found.")
	if err != nil {
		return nil, err
	}
	if err := checkin.AssertNotSelfCheckIn(checkin.Actor{ID: caller.ID, Role: caller.Admin.Role}, p.UserID); err != nil {
		return nil, err
	}
	name := points.FullName(points.PersonName(p.FirstName, p.LastName, p.AccountName), p.Email)
	if p.RegistrationStatus != "checked_in" {
		return nil, forbidden(name + " has not checked in at the registration desk yet. Send them there first.")
	}
	if err := ended(e, " Credit somebody who was there with a points adjustment."); err != nil {
		return nil, err
	}

	attempt := points.Attempt{Event: asEvent(e), Participant: points.ParticipantRef{ID: p.ID, Name: name}, Method: points.MethodManual, ActorID: caller.ID}
	err = checkin.FlaggingRuleBreaks(ctx, s.db, m.HackathonId, func() error {
		_, err := points.RecordEventAttendance(ctx, s.db, time.Now(), attempt)
		return err
	})
	if err != nil {
		return nil, err
	}
	rpc.CacheFrom(ctx).Delete(eventsKey(m.HackathonId))
	return connect.NewResponse(&queryv1.HackathonCheckInServiceManualEventCheckInResponse{Name: name, EventName: e.Name, PointsAwarded: e.Points}), nil
}

// RemoveEventAttendance undoes one scan. The scan path is hard to fool, but none of
// that helps when the mistake is the event itself: somebody has to be able to take a
// row back out.
func (s *Service) RemoveEventAttendance(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceRemoveEventAttendanceRequest]) (*connect.Response[queryv1.HackathonCheckInServiceRemoveEventAttendanceResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if err := s.assertEvent(ctx, m.EventId, m.HackathonId); err != nil {
		return nil, err
	}

	// The participant row is locked first, the way a recorded scan and a store sale
	// lock it. A sale sums this person's points under that lock; deleting the scan
	// without it let a purchase spend points from a row that was being removed.
	var deleted []dbq.CheckInDeleteAttendanceRow
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if _, err := q.CheckInLockParticipant(ctx, m.ParticipantId); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var err error
		deleted, err = q.CheckInDeleteAttendance(ctx, dbq.CheckInDeleteAttendanceParams{EventID: m.EventId, ParticipantID: m.ParticipantId})
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(deleted) == 0 {
		return nil, notFound("That participant is not checked into this event.")
	}

	// Volunteers reach this, so it is the widest-held destructive action in the
	// product: worth a record of who undid which scan.
	removed := int32(0)
	if deleted[0].PointsAwarded != nil {
		removed = *deleted[0].PointsAwarded
	}
	s.record(ctx, audit.Entry{UserID: rpc.CallerFrom(ctx).ID, Action: "hackathon.removeEventAttendance", ResourceID: m.ParticipantId, Severity: dbq.SecuritySeverityWarn, Metadata: map[string]any{
		"eventId": m.EventId, "hackathonId": m.HackathonId, "pointsRemoved": removed,
	}})
	rpc.CacheFrom(ctx).Delete(eventsKey(m.HackathonId))
	return connect.NewResponse(&queryv1.HackathonCheckInServiceRemoveEventAttendanceResponse{Success: true}), nil
}

// GetEventAttendees is who scanned into one event. The scanner writes these rows and
// nothing else read them, so a station left on the wrong event produced dozens of
// check-ins an organizer could count but not inspect.
func (s *Service) GetEventAttendees(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceGetEventAttendeesRequest]) (*connect.Response[queryv1.HackathonCheckInServiceGetEventAttendeesResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if err := s.assertEvent(ctx, m.EventId, m.HackathonId); err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	rows, err := q.CheckInEventAttendees(ctx, dbq.CheckInEventAttendeesParams{EventID: m.EventId, RowLimit: cmp.Or(m.GetLimit(), 50), RowOffset: m.GetOffset()})
	if err != nil {
		return nil, err
	}
	total, err := q.CheckInEventAttendeeCount(ctx, m.EventId)
	if err != nil {
		return nil, err
	}
	attendees := make([]*queryv1.HackathonCheckInServiceAttendee, len(rows))
	for i, r := range rows {
		attendees[i] = &queryv1.HackathonCheckInServiceAttendee{
			Id: r.ID, EventId: r.EventID, ParticipantId: r.ParticipantID, CheckedInAt: ts(r.CheckedInAt), PointsAwarded: r.PointsAwarded, Method: r.Method, CheckedInById: r.CheckedInByID,
			Participant: &queryv1.HackathonCheckInServiceAttendeeParticipant{
				Id: r.ParticipantID, FirstName: r.FirstName, LastName: r.LastName,
				User: &queryv1.HackathonCheckInServiceAttendeeUser{Name: r.AccountName, Email: r.Email},
			},
		}
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceGetEventAttendeesResponse{Attendees: attendees, Matching: total}), nil
}

// SearchEventCheckIn is the station without a camera: staff type part of a name or
// email. Each match says whether that person is already in this event, so the list
// answers "did I get them?" without a second lookup.
func (s *Service) SearchEventCheckIn(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceSearchEventCheckInRequest]) (*connect.Response[queryv1.HackathonCheckInServiceSearchEventCheckInResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	// Searching by email confirms that an account exists; a read-only QA account has no need.
	if auth.IsBugTester(rpc.CallerFrom(ctx).Admin.Role) {
		return nil, forbidden("Event staff access required")
	}
	query, err := text("query", m.Query, 1)
	if err != nil {
		return nil, err
	}
	if err := s.assertEvent(ctx, m.EventId, m.HackathonId); err != nil {
		return nil, err
	}
	matches, err := points.SearchParticipants(ctx, s.db, m.HackathonId, query, 20)
	if err != nil {
		return nil, err
	}
	in := map[string]bool{}
	if len(matches) > 0 {
		ids := make([]string, len(matches))
		for i, match := range matches {
			ids[i] = match.ID
		}
		attended, err := dbq.New(s.db).CheckInAttended(ctx, dbq.CheckInAttendedParams{EventID: m.EventId, ParticipantIds: ids})
		if err != nil {
			return nil, err
		}
		for _, id := range attended {
			in[id] = true
		}
	}
	items := make([]*queryv1.HackathonCheckInServiceEventMatch, len(matches))
	for i, match := range matches {
		items[i] = &queryv1.HackathonCheckInServiceEventMatch{Id: match.ID, Name: match.Name, Email: match.Email, RegistrationStatus: match.RegistrationStatus, CheckedIntoEvent: in[match.ID]}
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceSearchEventCheckInResponse{Items: items}), nil
}

// ScanJudgePass is a judge's check-in at the registration desk. It unlocks their
// grading at the judge desk and nothing else: it is no event attendance. A second scan
// is a CONFLICT, as for a hacker.
func (s *Service) ScanJudgePass(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceScanJudgePassRequest]) (*connect.Response[queryv1.HackathonCheckInServiceScanJudgePassResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	caller := rpc.CallerFrom(ctx)
	name, err := s.desk.CheckInJudge(ctx, m.HackathonId, m.JudgeId, checkin.Actor{ID: caller.ID, Role: caller.Admin.Role}, method(m.Method))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceScanJudgePassResponse{Name: name}), nil
}

// ScanVolunteerPass is a volunteer's check-in, by pass or by name. Full staff only: a
// volunteer cannot vouch for another volunteer, and until they are checked in
// themselves they cannot reach this desk anyway.
func (s *Service) ScanVolunteerPass(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceScanVolunteerPassRequest]) (*connect.Response[queryv1.HackathonCheckInServiceScanVolunteerPassResponse], error) {
	m := req.Msg
	name, err := s.desk.CheckInVolunteer(ctx, m.HackathonId, m.ApplicationId, rpc.CallerFrom(ctx).ID, method(m.Method))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceScanVolunteerPassResponse{Name: name}), nil
}

// SearchStaffCheckIn is the by-name list behind the staff check-in: approved judges,
// and approved volunteers for full staff, whose scan is the only one that can check
// them in. Name, kind and whether they are in; no contact details.
func (s *Service) SearchStaffCheckIn(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceSearchStaffCheckInRequest]) (*connect.Response[queryv1.HackathonCheckInServiceSearchStaffCheckInResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	query, err := text("query", m.Query, 2)
	if err != nil {
		return nil, err
	}
	found, err := checkin.SearchStaff(ctx, s.db, m.HackathonId, query, auth.IsStaff(rpc.CallerFrom(ctx).Admin.Role), time.Now())
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.HackathonCheckInServiceStaffMatch, len(found))
	for i, f := range found {
		items[i] = &queryv1.HackathonCheckInServiceStaffMatch{Id: f.ID, Kind: f.Kind, Name: f.Name, CheckedIn: f.CheckedIn}
		if f.Kind == checkin.KindStaff {
			items[i].Application = &f.Application
		}
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceSearchStaffCheckInResponse{Items: items}), nil
}

// MyShift is whether this station is locked for the caller and which pass opens it.
// It is on bare ACCESS_SCANNER on purpose: it is how the desk learns why its other
// calls are refused, so it cannot sit behind the check.
func (s *Service) MyShift(ctx context.Context, req *connect.Request[queryv1.HackathonCheckInServiceMyShiftRequest]) (*connect.Response[queryv1.HackathonCheckInServiceMyShiftResponse], error) {
	caller := rpc.CallerFrom(ctx)
	if caller.Admin.Role != "volunteer" {
		return connect.NewResponse(&queryv1.HackathonCheckInServiceMyShiftResponse{CheckedIn: true}), nil
	}
	shift, err := checkin.VolunteerShift(ctx, s.db, caller.ID, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonCheckInServiceMyShiftResponse{Gated: true, ApplicationId: shift.ApplicationID, Approved: shift.Approved, CheckedIn: shift.CheckedIn}), nil
}
