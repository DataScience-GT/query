// Package clubevent serves query.v1.ClubEventService: the club's own events, the
// QR code at the door and who came. Hackathon events are another system and
// nothing here reads them.
package clubevent

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Service is query.v1.ClubEventService.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
}

// New reads and writes through pool.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool, q: dbq.New(pool)} }

// day is how long a door stays open after its event starts, and so how long the
// public list calls it open.
const day = 24 * time.Hour

// Timestamp is t as a JavaScript Date held it, in whole milliseconds.
func Timestamp(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

// EventMessage is an event row as staff see it, QR code included. The caller
// sets CurrentCheckIns where it counted them.
func EventMessage(e dbq.Event) *queryv1.ClubEventServiceEvent {
	return &queryv1.ClubEventServiceEvent{
		Id: e.ID, Title: e.Title, Description: e.Description, Location: e.Location,
		EventDate: Timestamp(e.EventDate), QrCode: e.QrCode, CheckInEnabled: e.CheckInEnabled,
		BootcampWeek: e.BootcampWeek, BootcampTerm: e.BootcampTerm, BootcampOnly: e.BootcampOnly,
		Kind: e.Kind, MaxCheckIns: e.MaxCheckIns, CreatedById: e.CreatedByID,
		CreatedAt: Timestamp(e.CreatedAt), UpdatedAt: Timestamp(e.UpdatedAt),
	}
}

func badRequest(message string) error { return rpc.Refuse(connect.CodeInvalidArgument, message) }

func conflict(message string) error { return rpc.Refuse(connect.CodeAlreadyExists, message) }

// Create makes an event with a fresh door QR code. The term is derived and never
// sent, so a client cannot file a session under a semester nobody is in.
func (s *Service) Create(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceCreateRequest]) (*connect.Response[queryv1.ClubEventServiceCreateResponse], error) {
	m := req.Msg
	p := dbq.CreateEventParams{
		Title: m.Title, Description: m.Description, Location: m.Location, EventDate: jstime.Millis(m.EventDate.AsTime()),
		CreatedByID: rpc.CallerFrom(ctx).ID, MaxCheckIns: m.MaxCheckIns, BootcampWeek: m.BootcampWeek, BootcampOnly: m.BootcampOnly,
	}
	if m.BootcampWeek != nil {
		term := membership.CurrentTerm(time.Now())
		p.BootcampTerm = &term
	}
	event, err := s.q.CreateEvent(ctx, p)
	// Guarded on the week: the QR code is unique too, and a clash there is not
	// about any week.
	if m.BootcampWeek != nil && db.IsUniqueViolation(err) {
		return nil, conflict(fmt.Sprintf("Week %d of this bootcamp already has a session. Edit that one instead.", *m.BootcampWeek))
	}
	if err != nil {
		return nil, err
	}
	// A new event has nobody checked in, and the QR modal shows the count.
	out := EventMessage(event)
	out.CurrentCheckIns = new(int32)
	return connect.NewResponse(&queryv1.ClubEventServiceCreateResponse{Event: out}), nil
}

// Update corrects an event in place. Without it the only way to fix a typo was
// to delete the event and remake it, which destroys every check-in collected
// against it and mints a QR the printed one no longer matches.
func (s *Service) Update(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceUpdateRequest]) (*connect.Response[queryv1.ClubEventServiceUpdateResponse], error) {
	m := req.Msg
	existing, err := s.q.EventByID(ctx, m.EventId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Event not found")
	}
	if err != nil {
		return nil, err
	}

	// A cap below the number already scanned would read over-full forever and
	// refuse everyone at the door, with nothing saying why.
	if m.MaxCheckIns != nil && *m.MaxCheckIns > 0 {
		checkedIn, err := s.q.CountEventCheckIns(ctx, m.EventId)
		if err != nil {
			return nil, err
		}
		if *m.MaxCheckIns < checkedIn {
			return nil, conflict(fmt.Sprintf("%d people have already checked in, so the cap cannot be lower than that.", checkedIn))
		}
	}

	p := dbq.UpdateEventParams{
		ID: m.EventId, Title: m.Title, Now: jstime.Millis(time.Now()), BootcampOnly: m.BootcampOnly,
		SetDescription: m.Description != nil, Description: emptyIsNil(m.Description),
		SetLocation: m.Location != nil, Location: emptyIsNil(m.Location),
		SetMaxCheckIns: m.MaxCheckIns != nil, MaxCheckIns: zeroIsNil(m.MaxCheckIns),
		SetBootcamp: m.BootcampWeek != nil, BootcampWeek: zeroIsNil(m.BootcampWeek),
	}
	if m.EventDate != nil {
		date := jstime.Millis(m.EventDate.AsTime())
		p.EventDate = &date
	}
	// Term follows the week, or an event moved out of the bootcamp keeps holding
	// week 3 against the next one created.
	if p.BootcampWeek != nil {
		p.BootcampTerm = existing.BootcampTerm
		if p.BootcampTerm == nil {
			term := membership.CurrentTerm(time.Now())
			p.BootcampTerm = &term
		}
	}
	updated, err := s.q.UpdateEvent(ctx, p)
	if m.BootcampWeek != nil && *m.BootcampWeek != 0 && db.IsUniqueViolation(err) {
		return nil, conflict(fmt.Sprintf("Week %d of this bootcamp already has a session.", *m.BootcampWeek))
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.ClubEventServiceUpdateResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.ClubEventServiceUpdateResponse{Event: EventMessage(updated)}), nil
}

// emptyIsNil is s, or nil when s is nil or empty: the way a request clears a field.
func emptyIsNil(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// zeroIsNil is n, or nil when n is nil or 0: the way a request clears a number.
func zeroIsNil(n *int32) *int32 {
	if n == nil || *n == 0 {
		return nil
	}
	return n
}

// RegenerateQR swaps the door QR code for a new one, so the printed sign stops
// working at once.
func (s *Service) RegenerateQR(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceRegenerateQRRequest]) (*connect.Response[queryv1.ClubEventServiceRegenerateQRResponse], error) {
	event, err := s.q.RegenerateEventQR(ctx, dbq.RegenerateEventQRParams{ID: req.Msg.EventId, UpdatedAt: jstime.Millis(time.Now())})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Event not found")
	}
	if err != nil {
		return nil, err
	}
	// The modal replaces its event with this result, so it carries the derived
	// count rather than a stored one.
	n, err := s.q.CountEventCheckIns(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	out := EventMessage(event)
	out.CurrentCheckIns = &n
	return connect.NewResponse(&queryv1.ClubEventServiceRegenerateQRResponse{Event: out}), nil
}

// ToggleCheckIn opens or closes the door.
func (s *Service) ToggleCheckIn(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceToggleCheckInRequest]) (*connect.Response[queryv1.ClubEventServiceToggleCheckInResponse], error) {
	event, err := s.q.ToggleEventCheckIn(ctx, dbq.ToggleEventCheckInParams{ID: req.Msg.EventId, CheckInEnabled: req.Msg.Enabled, UpdatedAt: jstime.Millis(time.Now())})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Event not found")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.ClubEventServiceToggleCheckInResponse{Event: EventMessage(event)}), nil
}

// Delete removes an event, and its check-ins with it. An event that is already
// gone is still a success.
func (s *Service) Delete(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceDeleteRequest]) (*connect.Response[queryv1.ClubEventServiceDeleteResponse], error) {
	if err := s.q.DeleteEvent(ctx, req.Msg.EventId); err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.ClubEventServiceDeleteResponse{Success: true}), nil
}

// admit is the door's last two steps, shared by all three ways in. Only a capped
// event has a count worth locking: the row lock serialises the capacity check,
// and unique(event_id, user_id) settles a double tap on its own, so the insert's
// loser has to read as the same conflict a sequential rescan gets.
func admit(ctx context.Context, q *dbq.Queries, event dbq.Event, userID string, memberID *string, method, alreadyIn string) error {
	if event.MaxCheckIns != nil && *event.MaxCheckIns != 0 {
		if err := q.LockEvent(ctx, event.ID); err != nil {
			return err
		}
		n, err := q.CountEventCheckIns(ctx, event.ID)
		if err != nil {
			return err
		}
		if n >= *event.MaxCheckIns {
			return badRequest("Event is full")
		}
	}
	err := q.InsertEventCheckIn(ctx, dbq.InsertEventCheckInParams{EventID: event.ID, UserID: userID, MemberID: memberID, CheckInMethod: method})
	if db.IsUniqueViolation(err) {
		return conflict(alreadyIn)
	}
	return err
}

// door runs fn in a transaction, with the queries of that transaction.
func (s *Service) door(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(s.q.WithTx(tx)) })
}

// CheckIn records the caller at the door whose QR code they scanned. Anyone signed
// in may: attendance is recorded for whoever is in the room, and a member's row is
// looked up only so their check-in carries it.
func (s *Service) CheckIn(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceCheckInRequest]) (*connect.Response[queryv1.ClubEventServiceCheckInResponse], error) {
	userID := rpc.CallerFrom(ctx).ID
	var title string
	err := s.door(ctx, func(q *dbq.Queries) error {
		now := time.Now()
		event, err := q.EventByQR(ctx, req.Msg.QrCode)
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("Invalid QR code")
		}
		if err != nil {
			return err
		}
		if !event.CheckInEnabled {
			return badRequest("Check-in not enabled for this event")
		}
		// The public listing stops advertising an event 24h after it starts; the
		// door has to agree, or a photographed QR keeps admitting people afterwards.
		if event.EventDate.Before(now.Add(-day)) {
			return badRequest("Check-in for this event has closed")
		}
		state, err := q.DoorState(ctx, dbq.DoorStateParams{EventID: event.ID, UserID: userID})
		if err != nil {
			return err
		}
		// Bought per semester, so last term's seat is not this term's. Measured
		// against the session's own term, not the wall clock, so the answer cannot
		// change with the day a session happens to fall on.
		sessionTerm := membership.CurrentTerm(now)
		if event.BootcampTerm != nil {
			sessionTerm = *event.BootcampTerm
		}
		if event.BootcampOnly && (state.MemberBootcampTerm == nil || *state.MemberBootcampTerm != sessionTerm) {
			return rpc.Refuse(connect.CodePermissionDenied, "This session is for bootcamp members this semester")
		}
		if state.CheckedIn {
			return conflict("Already checked in")
		}
		title = event.Title
		return admit(ctx, q, event, userID, state.MemberID, "qr_code", "Already checked in")
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.ClubEventServiceCheckInResponse{Success: true, EventTitle: title}), nil
}

// PreviewCheckIn names the event behind a door QR code for the confirm screen. It
// reads one row and writes nothing, and returns only what the public list shows:
// no QR code, no attendees, and no room for a bootcamp session.
func (s *Service) PreviewCheckIn(ctx context.Context, req *connect.Request[queryv1.ClubEventServicePreviewCheckInRequest]) (*connect.Response[queryv1.ClubEventServicePreviewCheckInResponse], error) {
	event, err := s.q.EventByQR(ctx, req.Msg.QrCode)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("That QR is not for a club event.")
	}
	if err != nil {
		return nil, err
	}
	out := &queryv1.ClubEventServicePreviewCheckInResponse{Id: event.ID, Name: event.Title, StartsAt: Timestamp(event.EventDate), Location: event.Location}
	if event.BootcampTerm != nil || (event.Kind != nil && *event.Kind == "bootcamp") {
		out.Location = nil
	}
	return connect.NewResponse(out), nil
}

// emailPattern is zod's email pattern, which is stricter than the HTML one.
var emailPattern = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)

// ManualCheckIn is an officer checking somebody in by email. CheckIn is keyed on
// the caller's own session, which left a queue at the door, a member without
// their phone, or a guest at a recruiting event with no way in.
func (s *Service) ManualCheckIn(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceManualCheckInRequest]) (*connect.Response[queryv1.ClubEventServiceManualCheckInResponse], error) {
	email := jstext.Trim(req.Msg.Email)
	var violations []rpc.Violation
	if !emailPattern.MatchString(email) {
		violations = append(violations, rpc.Violation{Field: "email", Message: "Invalid email address"})
	}
	if len(email) > 255 {
		violations = append(violations, rpc.Violation{Field: "email", Message: "value length must be at most 255 characters"})
	}
	if violations != nil {
		return nil, rpc.Invalid(violations...)
	}

	var out queryv1.ClubEventServiceManualCheckInResponse
	err := s.door(ctx, func(q *dbq.Queries) error {
		event, err := q.EventByID(ctx, req.Msg.EventId)
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("Event not found")
		}
		if err != nil {
			return err
		}
		// lower() on both sides: some older rows kept the casing they were typed in.
		user, err := q.UserByLowerEmail(ctx, strings.ToLower(email))
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("Nobody has signed in with that email yet. They need an account first.")
		}
		if err != nil {
			return err
		}
		// Read before the row lock, not after: the lock serialises every check-in
		// on this event, and a lookup inside that window puts one more round trip
		// into the critical section for every person still in the queue.
		var member *string
		if id, err := q.MemberIDByUser(ctx, user.ID); err == nil {
			member = &id
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		name := user.Email
		if user.Name != nil {
			name = *user.Name
		}
		out = queryv1.ClubEventServiceManualCheckInResponse{Success: true, Name: name, IsMember: member != nil}
		return admit(ctx, q, event, user.ID, member, "manual", name+" is already checked in.")
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&out), nil
}

// ScanMemberPass is an officer checking a member in by scanning their pass. The
// club QR points the other way to the hackathon one: the event holds the code and
// members scan it, so a door with a queue had no scannable path. Membership is
// reported, not enforced: the officer has already made that call.
func (s *Service) ScanMemberPass(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceScanMemberPassRequest]) (*connect.Response[queryv1.ClubEventServiceScanMemberPassResponse], error) {
	var out queryv1.ClubEventServiceScanMemberPassResponse
	err := s.door(ctx, func(q *dbq.Queries) error {
		event, err := q.EventByID(ctx, req.Msg.EventId)
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("Event not found")
		}
		if err != nil {
			return err
		}
		member, err := q.MemberByPass(ctx, req.Msg.PassCode)
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("Unrecognised pass. It may have been rotated.")
		}
		if err != nil {
			return err
		}
		name := jstext.Trim(member.FirstName + " " + member.LastName)
		active := member.IsActive && member.MembershipEndDate != nil && member.MembershipEndDate.After(time.Now())
		out = queryv1.ClubEventServiceScanMemberPassResponse{Success: true, Name: name, MembershipActive: active}
		// Same rule as the other two doors, and this one is the burst path.
		return admit(ctx, q, event, member.UserID, &member.ID, "qr_code", name+" is already checked in.")
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&out), nil
}

// RemoveAttendance undoes one check-in. Capacity is counted from the rows, so
// nothing else moves.
func (s *Service) RemoveAttendance(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceRemoveAttendanceRequest]) (*connect.Response[queryv1.ClubEventServiceRemoveAttendanceResponse], error) {
	_, err := s.q.RemoveEventCheckIn(ctx, dbq.RemoveEventCheckInParams{EventID: req.Msg.EventId, UserID: req.Msg.UserId})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("That person is not checked in to this event.")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.ClubEventServiceRemoveAttendanceResponse{Success: true}), nil
}
