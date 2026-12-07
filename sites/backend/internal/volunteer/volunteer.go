// Package volunteer is what a volunteer application asks and how it is held to
// it: the ids the form offers, the answers check, the window in which an edition
// takes or lets corrections to applications, and the organizers' roster
// filters and coverage counts. The form's labels live in the web app.
package volunteer

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
)

// The ids an application stores. The form's own order is the order these lists
// are in, which is the order counts and exports read.
var (
	Statuses     = []string{"pending", "approved", "declined", "withdrawn"}
	Affiliations = []string{"gt_student", "other_student", "alum", "industry"}
	// Blocks is the weekend in nine blocks.
	Blocks = []string{
		"fri_setup", "fri_checkin", "fri_overnight",
		"sat_morning", "sat_afternoon", "sat_evening", "sat_overnight",
		"sun_morning", "sun_closing",
	}
	Roles      = []string{"check_in", "meals", "workshops", "help_desk", "setup", "judging", "photography"}
	ShirtSizes = []string{"XS", "S", "M", "L", "XL", "XXL"}
	// Modes is how a volunteer wants to help.
	Modes = []string{"in_person", "online", "both"}
	// OnlineBlocks is when an online mentor can be reachable, in Eastern time.
	OnlineBlocks = []string{
		"o_fri_evening", "o_fri_late",
		"o_sat_early", "o_sat_morning", "o_sat_afternoon", "o_sat_evening", "o_sat_late",
		"o_sun_early", "o_sun_morning",
	}
	// Topics is what a mentor can help hackers with. "other" comes with a line of text.
	Topics = []string{
		"python", "data_analysis", "machine_learning", "llm_apps", "web_frontend", "backend_apis",
		"databases_sql", "data_viz", "cloud_deploy", "pitching", "other",
	}
)

// InPerson reports whether a mode is for someone who will be at the venue.
func InPerson(mode string) bool { return mode == "in_person" || mode == "both" }

// Online reports whether a mode is for someone who will mentor online.
func Online(mode string) bool { return mode == "online" || mode == "both" }

// ApprovedEditions is the editions a person is approved to volunteer at, or just
// the one named (hackathonID not empty). The one place that answers "approved":
// the Discord role code calls this rather than reading the table, so a change to
// what "approved" means lands once.
func ApprovedEditions(ctx context.Context, q *dbq.Queries, userID, hackathonID string) ([]string, error) {
	arg := dbq.ApprovedVolunteerEditionsParams{UserID: userID}
	if hackathonID != "" {
		arg.HackathonID = &hackathonID
	}
	return q.ApprovedVolunteerEditions(ctx, arg)
}

// IsApproved reports whether a person has been approved to volunteer at an edition.
func IsApproved(ctx context.Context, q *dbq.Queries, userID, hackathonID string) (bool, error) {
	editions, err := ApprovedEditions(ctx, q, userID, hackathonID)
	return len(editions) > 0, err
}

// Edition is what decides whether an edition takes, or still allows corrections
// to, volunteer applications.
type Edition struct {
	IsPublic           bool
	Status             string
	StartDate, EndDate time.Time
}

// Refusal is an error whose message is meant for the person who asked. Missing
// is the one that is NOT_FOUND; the others are BAD_REQUEST.
type Refusal struct {
	Message string
	Missing bool
}

func (r *Refusal) Error() string { return r.Message }

var (
	// ErrNotTaking is a draft, a private or a missing edition.
	ErrNotTaking = &Refusal{"That hackathon is not taking volunteer applications.", true}
	// ErrClosed is an edition that no longer takes new applications.
	ErrClosed = &Refusal{Message: "Volunteer applications for this hackathon are closed."}
	// ErrOver is an edition whose applications can no longer be corrected.
	ErrOver = &Refusal{Message: "This hackathon is over, so applications can't be edited."}
)

// TakesNewApplications is an edition people can see, announced or open, with the
// event not yet started. The deadline is the event's start date; after that
// organizers are confirming a roster, not recruiting. A withdrawn applicant
// applying again is held to the same window.
func (e Edition) TakesNewApplications(now time.Time) bool {
	return e.IsPublic && (e.Status == "announced" || e.Status == "open") && now.Before(e.StartDate)
}

// AllowsEdits is true until the edition is over: a pending application can be
// corrected from the announcement to the event's end.
func (e Edition) AllowsEdits(now time.Time) bool {
	return slices.Contains([]string{"announced", "open", "closed", "in_progress"}, e.Status) && !now.After(e.EndDate)
}

// LoadEdition is the edition, or nil when there is none.
func LoadEdition(ctx context.Context, q *dbq.Queries, hackathonID string) (*Edition, error) {
	row, err := q.VolunteerEdition(ctx, hackathonID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &Edition{row.IsPublic, row.Status, row.StartDate, row.EndDate}, nil
}

// AssertTakingApplications is nil when the edition takes new applications.
func AssertTakingApplications(ctx context.Context, q *dbq.Queries, hackathonID string, now time.Time) error {
	e, err := LoadEdition(ctx, q, hackathonID)
	if err != nil {
		return err
	}
	if e == nil || !e.IsPublic || e.Status == "draft" {
		return ErrNotTaking
	}
	if !e.TakesNewApplications(now) {
		return ErrClosed
	}
	return nil
}

// AssertEditionNotOver is nil while a pending application can still be corrected.
func AssertEditionNotOver(ctx context.Context, q *dbq.Queries, hackathonID string, now time.Time) error {
	e, err := LoadEdition(ctx, q, hackathonID)
	if err != nil {
		return err
	}
	if e == nil || !e.AllowsEdits(now) {
		return ErrOver
	}
	return nil
}
