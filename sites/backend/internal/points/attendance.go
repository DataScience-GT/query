package points

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/db"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// How a check-in was made.
const (
	MethodScan   = "scan"
	MethodCode   = "code"
	MethodManual = "manual"
)

// GapBetweenEvents is how far apart two check-ins must be. Two events at once, or
// two check-ins in quick succession, mean somebody is collecting points for
// events they are not at. Meals are the exception: people eat alongside whatever
// else is on, and a meal scan only counts food.
const GapBetweenEvents = 30 * time.Minute

// Event is an event as the attendance rules see it.
type Event struct {
	ID, Name, Type string
	Start, End     time.Time
	// Points is what a check-in earns, which the attendance row keeps a copy of.
	Points int32
}

// Earlier is one of a participant's existing check-ins, with the event it was for.
type Earlier struct {
	Event       Event
	CheckedInAt time.Time
}

// The two rules a check-in can break.
const (
	// RuleOverlap: the events run at the same time.
	RuleOverlap = "overlap"
	// RuleTooSoon: the earlier check-in is under the gap away.
	RuleTooSoon = "too_soon"
)

// Conflict is why an event cannot be checked into now.
type Conflict struct {
	Rule string
	// OtherID and OtherName are the earlier check-in that stands in the way.
	OtherID, OtherName string
	// MinutesAgo is whole minutes since the earlier check-in, for RuleTooSoon.
	MinutesAgo int
}

// AttendanceConflict is why event cannot be checked into now, given the
// participant's earlier check-ins, or nil when it can. Overlap is reported before
// too soon because it is the firmer answer: waiting does not fix it. Pure, so the
// rule is testable without a database.
func AttendanceConflict(event Event, earlier []Earlier, now time.Time) *Conflict {
	if event.Type == "meal" {
		return nil
	}
	// Already in this event: the duplicate case, which the unique index answers
	// with "already checked in". Checking the others too would answer a repeat code
	// with "try again in 20 minutes" after a later check-in elsewhere.
	for _, row := range earlier {
		if row.Event.ID == event.ID {
			return nil
		}
	}

	var others []Earlier
	for _, row := range earlier {
		if row.Event.Type != "meal" {
			others = append(others, row)
		}
	}

	// Strict, so an event that ends at 2:00 does not clash with one that starts at 2:00.
	for _, row := range others {
		if row.Event.Start.Before(event.End) && event.Start.Before(row.Event.End) {
			return &Conflict{Rule: RuleOverlap, OtherID: row.Event.ID, OtherName: row.Event.Name}
		}
	}

	var latest *Earlier
	for i, row := range others {
		if now.Sub(row.CheckedInAt) >= GapBetweenEvents {
			continue
		}
		if latest == nil || row.CheckedInAt.After(latest.CheckedInAt) {
			latest = &others[i]
		}
	}
	if latest == nil {
		return nil
	}
	return &Conflict{
		Rule:      RuleTooSoon,
		OtherID:   latest.Event.ID,
		OtherName: latest.Event.Name,
		// A clock a little behind the database can put the check-in in the future.
		MinutesAgo: max(0, int(now.Sub(latest.CheckedInAt)/time.Minute)),
	}
}

// Attempt is who is being checked into what, as the refusal sentences word it.
type Attempt struct {
	Event       Event
	Participant ParticipantRef
	Method      string
	// ActorID is the hacker on a code, staff otherwise. Empty is nobody.
	ActorID string
}

// ParticipantRef is the person being checked in.
type ParticipantRef struct{ ID, Name string }

// RuleBreak is the refusal RecordEventAttendance returns for a broken rule. The
// refusal rolls its transaction back, so it carries what a caller outside the
// transaction needs to record the attempt (see checkin.FlaggingRuleBreaks). It
// never reaches a client as anything but the refusal itself.
type RuleBreak struct {
	ParticipantID, EventID, ConflictEventID string
	Rule, Method                            string
	// ActorID is the hacker on a code, staff otherwise. Empty is nobody.
	ActorID string
	// At is the clock the rule was judged on.
	At time.Time

	refusal *connect.Error
}

func (r *RuleBreak) Error() string { return r.refusal.Error() }

// Unwrap is the refusal: a FORBIDDEN, not a CONFLICT, because the self check-in
// page reads CONFLICT as "already checked in".
func (r *RuleBreak) Unwrap() error { return r.refusal }

// Conn is the pool, or a transaction to run inside: a transaction's Begin makes a
// savepoint.
type Conn interface {
	dbq.DBTX
	Begin(context.Context) (pgx.Tx, error)
}

// RecordEventAttendance is the one writer of attendance rows: pass scans, event
// codes and manual check-in all come through here, so every row carries the
// event's points at that moment and how it was made. Callers check that the event
// and the participant belong to the same hackathon and that the participant may
// attend. The unique index on (event, participant) is the duplicate guard: two
// stations racing both pass any earlier read, and the loser gets the same
// sentence a single duplicate would.
//
// It also holds the bad-actor rules (see AttendanceConflict). Those are
// read-then-write, so the participant's row is locked first: two check-ins for one
// person at the same moment (two tabs, two stations) queue up, and the second one
// sees the first. A broken rule is a *RuleBreak. d is the pool, or a transaction
// to run inside.
func RecordEventAttendance(ctx context.Context, d Conn, now time.Time, in Attempt) (pointsAwarded int32, err error) {
	// One clock for the rule and the row it writes, so the overlap and too-soon
	// checks compare the very instant that gets stored.
	now = jstime.Millis(now)
	err = pgx.BeginFunc(ctx, d, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if _, err := q.LockParticipantForCheckIn(ctx, in.Participant.ID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		rows, err := q.ParticipantAttendance(ctx, in.Participant.ID)
		if err != nil {
			return err
		}
		earlier := make([]Earlier, len(rows))
		for i, r := range rows {
			earlier[i] = Earlier{Event: Event{ID: r.EventID, Name: r.EventName, Type: r.EventType, Start: r.StartTime, End: r.EndTime}, CheckedInAt: r.CheckedInAt}
		}
		if c := AttendanceConflict(in.Event, earlier, now); c != nil {
			rb := &RuleBreak{
				ParticipantID: in.Participant.ID, EventID: in.Event.ID, ConflictEventID: c.OtherID,
				Rule: c.Rule, Method: in.Method, ActorID: in.ActorID, At: now,
			}
			rb.refusal = rpc.Refuse(connect.CodePermissionDenied, ConflictMessage(in, c))
			return rb
		}
		row := dbq.InsertEventAttendanceParams{
			EventID: in.Event.ID, ParticipantID: in.Participant.ID, PointsAwarded: &in.Event.Points, Method: &in.Method, CheckedInAt: now,
		}
		if in.ActorID != "" {
			row.CheckedInByID = &in.ActorID
		}
		return q.InsertEventAttendance(ctx, row)
	})
	if db.IsUniqueViolation(err) {
		return 0, rpc.Refuse(connect.CodeAlreadyExists, AlreadyCheckedInMessage(in))
	}
	if err != nil {
		return 0, err
	}
	return in.Event.Points, nil
}

// AlreadyCheckedInMessage is the duplicate sentence, shared by the pre-check and
// the index.
func AlreadyCheckedInMessage(in Attempt) string {
	// A code is entered by the hacker themselves; everything else by staff.
	if in.Method == MethodCode {
		return fmt.Sprintf("You are already checked into %s.", in.Event.Name)
	}
	return fmt.Sprintf("%s is already checked into %s.", in.Participant.Name, in.Event.Name)
}

func minutesLabel(n int) string {
	if n == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", n)
}

// ConflictMessage is the refusal sentence for an AttendanceConflict, worded like
// AlreadyCheckedInMessage.
func ConflictMessage(in Attempt, c *Conflict) string {
	self := in.Method == MethodCode
	if c.Rule == RuleOverlap {
		if self {
			return fmt.Sprintf("You're already checked into %s, which runs at the same time as %s. You can check into one event at a time.", c.OtherName, in.Event.Name)
		}
		return fmt.Sprintf("%s is already checked into %s, which runs at the same time as %s. If that was a mistake, remove them from %s first.", in.Participant.Name, c.OtherName, in.Event.Name, c.OtherName)
	}

	gap := int(GapBetweenEvents / time.Minute)
	when := "less than a minute ago"
	if c.MinutesAgo != 0 {
		when = minutesLabel(c.MinutesAgo) + " ago"
	}
	rule := fmt.Sprintf("Event check-ins have to be at least %d minutes apart", gap)
	if !self {
		return fmt.Sprintf("%s checked into %s %s. %s. If that was a mistake, remove them from %s first.", in.Participant.Name, c.OtherName, when, rule, c.OtherName)
	}
	// MinutesAgo is floored, so what is left of the gap rounds up on its own.
	return fmt.Sprintf("You checked into %s %s. %s, so try again in %s.", c.OtherName, when, rule, minutesLabel(max(1, gap-c.MinutesAgo)))
}
