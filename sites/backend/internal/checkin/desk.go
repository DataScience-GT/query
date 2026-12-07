package checkin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/points"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// A volunteer who holds the scanner role works the hackathon's staff tools only
// once an organizer has seen them at the registration desk. The check is
// AssertVolunteerCheckedIn, run by every hackathon-scoped scanner method
// (Desk.RequireHackathonScanner). Admins, moderators and super admins are not held
// to it: they are who checks volunteers in.
const (
	VolunteerNotCheckedIn = "Check in at the registration desk before you start your shift."
	VolunteerNotApproved  = "You have no approved volunteer application for this hackathon, so you can't staff it yet. Ask an organizer."
	SelfCheckIn           = "You can't check yourself in. Ask another staff member."
)

// Actor is who is at the desk: the audit trail and the self check-in rule both read it.
type Actor struct{ ID, Role string }

// AssertNotSelfCheckIn refuses a volunteer vouching for themselves: the desk would
// otherwise let a checked-in volunteer check themselves in again after an
// organizer undid it. Full staff are exempt, being who the check-in is for.
func AssertNotSelfCheckIn(actor Actor, subjectUserID string) error {
	if actor.Role == "volunteer" && subjectUserID == actor.ID {
		return rpc.Refuse(connect.CodePermissionDenied, SelfCheckIn)
	}
	return nil
}

// Desk checks judges and volunteers in. It holds no state of its own.
type Desk struct {
	db      points.Conn
	audit   *audit.Recorder
	discord *discord.Discord
}

// New is a Desk on db, which is the pool. Check-ins are audited through rec, and a
// person made a volunteer at the desk gets their Discord roles synced through d.
func New(db points.Conn, rec *audit.Recorder, d *discord.Discord) *Desk {
	return &Desk{db: db, audit: rec, discord: d}
}

// record writes an audit row for a change that has committed. A person closing
// the tab must not lose it.
func (d *Desk) record(ctx context.Context, e audit.Entry) {
	d.audit.Record(context.WithoutCancel(ctx), e)
}

func now() time.Time { return jstime.Millis(time.Now()) }

// iso is Date.prototype.toISOString, or nil for a stamp that was never set.
func iso(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func refuse(code connect.Code, format string, args ...any) error {
	return rpc.Refuse(code, fmt.Sprintf(format, args...))
}

func trimmed(s *string) string {
	if s == nil {
		return ""
	}
	return jstext.Trim(*s)
}

// Shift is where a person stands for one edition's shift.
type Shift struct {
	// ApplicationID is their application, nil when they never applied.
	ApplicationID *string
	Approved      bool
	// CheckedIn means approved and seen at the desk: a decline after the check-in ends it.
	CheckedIn bool
}

// VolunteerShift is where the person stands for the edition.
func VolunteerShift(ctx context.Context, d dbq.DBTX, userID, hackathonID string) (Shift, error) {
	row, err := dbq.New(d).VolunteerShiftOf(ctx, dbq.VolunteerShiftOfParams{UserID: userID, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Shift{}, nil
	}
	if err != nil {
		return Shift{}, err
	}
	approved := row.Status == "approved"
	return Shift{ApplicationID: &row.ID, Approved: approved, CheckedIn: approved && row.CheckedInAt != nil}, nil
}

// AssertVolunteerCheckedIn refuses a volunteer who is not checked in for this
// edition. Every other staff role passes without a read. A volunteer with no
// application row, or one that is not approved, is refused too: they hold the role
// but have no pass to be checked in with, so an organizer has to approve them
// first (or check them in by name, which does it for them: CheckInVolunteerByUser).
func AssertVolunteerCheckedIn(ctx context.Context, d dbq.DBTX, role, userID, hackathonID string) error {
	if role != "volunteer" {
		return nil
	}
	shift, err := VolunteerShift(ctx, d, userID, hackathonID)
	if err != nil {
		return err
	}
	switch {
	case shift.CheckedIn:
		return nil
	case shift.Approved:
		return rpc.Refuse(connect.CodePermissionDenied, VolunteerNotCheckedIn)
	}
	return rpc.Refuse(connect.CodePermissionDenied, VolunteerNotApproved)
}

// RequireHackathonScanner is the gate of the tools of one hackathon: pass scans,
// admits, the points store. The access interceptor has already let the caller
// through as staff of some kind. A volunteer is refused until an organizer has
// checked them in for that edition; every other staff role passes. A method that
// takes a hackathon id and skips this would let an unchecked volunteer in, which is
// why it is the first call of each.
func (d *Desk) RequireHackathonScanner(ctx context.Context, hackathonID string) error {
	c := rpc.CallerFrom(ctx)
	if c == nil || c.Admin == nil {
		return rpc.Refuse(connect.CodePermissionDenied, "Event staff access required")
	}
	return AssertVolunteerCheckedIn(ctx, d.db, c.Admin.Role, c.ID, hackathonID)
}

// volunteerApplication is an application as the desk reads it.
type volunteerApplication struct {
	status      string
	checkedInAt *time.Time
	checkedInBy *string
	// label is never the email: this reaches the strip on a shared desk screen.
	label string
}

func (d *Desk) loadApplication(ctx context.Context, hackathonID, applicationID string) (*volunteerApplication, error) {
	row, err := dbq.New(d.db).VolunteerApplicationForCheckIn(ctx, dbq.VolunteerApplicationForCheckInParams{ID: applicationID, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "Volunteer application not found for this hackathon.")
	}
	if err != nil {
		return nil, err
	}
	return &volunteerApplication{row.Status, row.CheckedInAt, row.CheckedInByID, cmp.Or(trimmed(row.Name), "This volunteer")}, nil
}

func notApprovedVolunteer(label, status string) error {
	return refuse(connect.CodePermissionDenied, "Only approved volunteers can be checked in (%s's application is %s).", label, status)
}

// CheckInVolunteer stamps an approved volunteer as arrived, once. A repeat scan is
// a CONFLICT. It returns the name for the desk strip.
func (d *Desk) CheckInVolunteer(ctx context.Context, hackathonID, applicationID, actorID, method string) (string, error) {
	app, err := d.loadApplication(ctx, hackathonID, applicationID)
	if err != nil {
		return "", err
	}
	if app.status != "approved" {
		return "", notApprovedVolunteer(app.label, app.status)
	}

	_, err = dbq.New(d.db).StampVolunteerCheckIn(ctx, dbq.StampVolunteerCheckInParams{ID: applicationID, At: now(), ActorID: &actorID})
	if errors.Is(err, pgx.ErrNoRows) {
		// Say why it missed: someone beat this scan to it, or the application was
		// declined or withdrawn between the read and the write.
		current, err := d.loadApplication(ctx, hackathonID, applicationID)
		if err != nil {
			return "", err
		}
		if current.status != "approved" {
			return "", notApprovedVolunteer(current.label, current.status)
		}
		if current.checkedInAt != nil {
			return "", refuse(connect.CodeAlreadyExists, "%s is already checked in.", current.label)
		}
		return "", refuse(connect.CodeAlreadyExists, "%s could not be checked in just now. Try again.", current.label)
	}
	if err != nil {
		return "", err
	}

	d.record(ctx, audit.Entry{UserID: actorID, Action: "volunteer.checkIn", ResourceID: applicationID, Metadata: map[string]any{"hackathonId": hackathonID, "method": method}})
	return app.label, nil
}

// UndoVolunteerCheckIn takes a check-in back. The stamp is cleared, so the audit
// row is where whose check-in it was, and when, survives.
func (d *Desk) UndoVolunteerCheckIn(ctx context.Context, hackathonID, applicationID, actorID string) (string, error) {
	app, err := d.loadApplication(ctx, hackathonID, applicationID)
	if err != nil {
		return "", err
	}
	_, err = dbq.New(d.db).ClearVolunteerCheckIn(ctx, dbq.ClearVolunteerCheckInParams{ID: applicationID, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", refuse(connect.CodeAlreadyExists, "%s is not checked in.", app.label)
	}
	if err != nil {
		return "", err
	}

	d.record(ctx, audit.Entry{UserID: actorID, Action: "volunteer.undoCheckIn", ResourceID: applicationID, Metadata: map[string]any{
		"hackathonId": hackathonID, "previousCheckedInById": app.checkedInBy, "previousCheckedInAt": iso(app.checkedInAt),
	}})
	return app.label, nil
}

// deskAnswers is what is recorded for a volunteer added at the desk. Nothing was
// asked of them, so nothing is recorded: blanks rather than guesses, because a
// made-up shirt size would be ordered.
const deskAnswers = `{"mode":"in_person","affiliation":"","acknowledged":false,"availability":[],"roles":[],"shirtSize":"","dietary":[],"phone":""}`

// CheckInVolunteerByUser checks in a person who holds the volunteer role but never
// applied (or whose application was never approved): the role was granted by hand
// on the Staff page, and without an approved application the gate would hold them
// out for good. One transaction approves their application, making one if there is
// none, and stamps it, so there is no half-state where they are approved but not
// in. It returns the name for the desk strip, and whether the person had no
// application and the check-in made one. Full staff only; the caller enforces it.
func (d *Desk) CheckInVolunteerByUser(ctx context.Context, hackathonID, userID, actorID string) (name string, created bool, err error) {
	var appID string
	var previous *string // the application's status before, nil when there was none
	err = pgx.BeginFunc(ctx, d.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		at := now()
		person, err := q.DeskPersonByUser(ctx, userID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err != nil || person.Role != "volunteer" || !person.IsActive || auth.Expired(&dbq.Admin{ExpiresAt: person.ExpiresAt}, at) {
			return rpc.Refuse(connect.CodePermissionDenied, "Only people who hold the volunteer role can be checked in without an application.")
		}
		name = cmp.Or(trimmed(person.Name), "This volunteer")

		// Approving someone a hackathon ban turned away would undo the ban.
		banned, err := q.IsHackathonBanned(ctx, strings.ToLower(jstext.Trim(person.Email)))
		if err != nil {
			return err
		}
		if banned {
			return refuse(connect.CodePermissionDenied, "%s is banned from hackathons and can't be checked in.", name)
		}

		existing, err := q.LockVolunteerApplicationOfUser(ctx, dbq.LockVolunteerApplicationOfUserParams{UserID: userID, HackathonID: hackathonID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		found := err == nil
		if found && existing.Status == "approved" && existing.CheckedInAt != nil {
			return refuse(connect.CodeAlreadyExists, "%s is already checked in.", name)
		}

		// Approval grants the Discord volunteer role, so a linked account is owed a
		// sync, as when an organizer approves from the list.
		if err := discord.MarkRolesPending(ctx, tx, []string{userID}); err != nil {
			return err
		}
		if found {
			appID, previous = existing.ID, &existing.Status
			return q.ApproveAndStampVolunteerApplication(ctx, dbq.ApproveAndStampVolunteerApplicationParams{ID: existing.ID, At: at, ActorID: &actorID})
		}
		created = true
		appID, err = q.InsertDeskVolunteerApplication(ctx, dbq.InsertDeskVolunteerApplicationParams{
			UserID: userID, HackathonID: hackathonID, Answers: []byte(deskAnswers), ActorID: &actorID, At: at,
		})
		return err
	})
	if err != nil {
		return "", false, err
	}
	d.discord.SyncRoles(ctx, userID)

	d.record(ctx, audit.Entry{UserID: actorID, Action: "volunteer.checkIn", ResourceID: appID, Metadata: map[string]any{
		"hackathonId": hackathonID, "method": points.MethodManual, "byUser": true, "applicationCreated": created, "previousStatus": previous,
	}})
	return name, created, nil
}

// judge is a roster row as the desk reads it.
type judge struct {
	userID      string
	isActive    bool
	checkedInAt *time.Time
	checkedInBy *string
	// label is never the email: this reaches the strip on a shared desk screen.
	label string
}

func (d *Desk) loadJudge(ctx context.Context, hackathonID, judgeID string) (*judge, error) {
	row, err := dbq.New(d.db).JudgeForCheckIn(ctx, dbq.JudgeForCheckInParams{ID: judgeID, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "Judge not found for this hackathon.")
	}
	if err != nil {
		return nil, err
	}
	return &judge{row.UserID, row.IsActive, row.CheckedInAt, row.CheckedInByID, cmp.Or(trimmed(row.Name), trimmed(row.AccountName), "This judge")}, nil
}

func notApprovedJudge(label string) error {
	return refuse(connect.CodePermissionDenied, "%s is not an approved judge for this hackathon.", label)
}

// CloseJudgeSeats ends a member judge's open seats for one edition. A judge who is
// no longer checked in (or no longer approved) has no business showing as in a
// room, and organizers read presence to move presentations.
func CloseJudgeSeats(ctx context.Context, d dbq.DBTX, hackathonID, userID string, at time.Time) error {
	return dbq.New(d).CloseJudgeSeats(ctx, dbq.CloseJudgeSeatsParams{HackathonID: hackathonID, UserID: userID, At: jstime.Millis(at)})
}

// CheckInJudge stamps the judge as arrived. Once only: a second scan of the same
// pass is a CONFLICT, like a hacker's, and keeps the time of the first. Audited
// with how the person was identified: a pass scan, or a name picked by hand. A
// pass scan and an organizer's manual check-in are this same write; only the
// caller's permission differs. It returns the name for the desk strip.
func (d *Desk) CheckInJudge(ctx context.Context, hackathonID, judgeID string, actor Actor, method string) (string, error) {
	j, err := d.loadJudge(ctx, hackathonID, judgeID)
	if err != nil {
		return "", err
	}
	if err := AssertNotSelfCheckIn(actor, j.userID); err != nil {
		return "", err
	}
	if !j.isActive {
		return "", notApprovedJudge(j.label)
	}

	_, err = dbq.New(d.db).StampJudgeCheckIn(ctx, dbq.StampJudgeCheckInParams{ID: judgeID, At: now(), ActorID: &actor.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		// Say why it missed: someone beat this scan to it, or the judge was taken off
		// the roster between the read and the write.
		current, err := d.loadJudge(ctx, hackathonID, judgeID)
		if err != nil {
			return "", err
		}
		if !current.isActive {
			return "", notApprovedJudge(current.label)
		}
		if current.checkedInAt != nil {
			return "", refuse(connect.CodeAlreadyExists, "%s is already checked in.", current.label)
		}
		return "", refuse(connect.CodeAlreadyExists, "%s could not be checked in just now. Try again.", current.label)
	}
	if err != nil {
		return "", err
	}

	d.record(ctx, audit.Entry{UserID: actor.ID, Action: "judge.checkIn", ResourceID: judgeID, Metadata: map[string]any{"hackathonId": hackathonID, "method": method}})
	return j.label, nil
}

// UndoJudgeCheckIn takes a check-in back: a pass scanned for the wrong person, or a
// judge who left. Their open seats close with it, so a judge who is out does not
// keep showing in a room. The stamp is cleared, so the audit row is where whose
// check-in it was, and when, survives.
func (d *Desk) UndoJudgeCheckIn(ctx context.Context, hackathonID, judgeID string, actor Actor) (string, error) {
	j, err := d.loadJudge(ctx, hackathonID, judgeID)
	if err != nil {
		return "", err
	}
	err = pgx.BeginFunc(ctx, d.db, func(tx pgx.Tx) error {
		if _, err := dbq.New(tx).ClearJudgeCheckIn(ctx, judgeID); errors.Is(err, pgx.ErrNoRows) {
			return refuse(connect.CodeAlreadyExists, "%s is not checked in.", j.label)
		} else if err != nil {
			return err
		}
		return CloseJudgeSeats(ctx, tx, hackathonID, j.userID, now())
	})
	if err != nil {
		return "", err
	}

	d.record(ctx, audit.Entry{UserID: actor.ID, Action: "judge.undoCheckIn", ResourceID: judgeID, Metadata: map[string]any{
		"hackathonId": hackathonID, "previousCheckedInById": j.checkedInBy, "previousCheckedInAt": iso(j.checkedInAt),
	}})
	return j.label, nil
}
