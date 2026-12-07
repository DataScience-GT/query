package checkin

import (
	"cmp"
	"context"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/points"
)

// The registration desk's by-name list for judges and volunteers: who a staff
// member can check in without a pass. It names a person, what they are and whether
// they are in, and nothing else; contact details stay on the rosters.

// What a StaffMatch is.
const (
	KindJudge     = "judge"
	KindVolunteer = "volunteer"
	// KindStaff is someone who holds the volunteer role with no approved
	// application for this edition. Only an admin can check them in, which approves
	// (or creates) their application.
	KindStaff = "staff"
)

// StaffMatch is a person the desk can check in.
type StaffMatch struct {
	// ID is what the check-in takes: the judge row, the volunteer application, or
	// for KindStaff the account itself, since it has no application to name.
	ID        string
	Kind      string
	Name      string
	CheckedIn bool
	// Application is, for KindStaff, where their application stands: "none" if they
	// never applied, else pending, declined or withdrawn.
	Application string
}

// SearchStaff is the approved judges, and when asked approved volunteers and
// volunteer-role holders without an approved application, of one edition whose
// name contains the term. Name only: matching on email would let a search confirm
// that an address belongs to someone on staff.
func SearchStaff(ctx context.Context, d dbq.DBTX, hackathonID, query string, includeVolunteers bool, now time.Time) ([]StaffMatch, error) {
	term := jstext.Trim(query)
	if term == "" {
		return nil, nil
	}
	pattern := "%" + points.LikeEscape(term) + "%"
	q := dbq.New(d)

	judges, err := q.SearchStaffJudges(ctx, dbq.SearchStaffJudgesParams{HackathonID: hackathonID, Pattern: pattern})
	if err != nil {
		return nil, err
	}
	matches := make([]StaffMatch, 0, len(judges))
	for _, r := range judges {
		matches = append(matches, StaffMatch{ID: r.ID, Kind: KindJudge, Name: cmp.Or(deref(r.Name), deref(r.AccountName), "Unnamed judge"), CheckedIn: r.CheckedInAt != nil})
	}
	if !includeVolunteers {
		return matches, nil
	}

	volunteers, err := q.SearchStaffVolunteers(ctx, dbq.SearchStaffVolunteersParams{HackathonID: hackathonID, Pattern: pattern})
	if err != nil {
		return nil, err
	}
	for _, r := range volunteers {
		matches = append(matches, StaffMatch{ID: r.ID, Kind: KindVolunteer, Name: cmp.Or(deref(r.Name), "Unnamed volunteer"), CheckedIn: r.CheckedInAt != nil})
	}

	holders, err := q.SearchStaffRoleHolders(ctx, dbq.SearchStaffRoleHoldersParams{HackathonID: hackathonID, Now: now, Pattern: pattern})
	if err != nil {
		return nil, err
	}
	for _, r := range holders {
		matches = append(matches, StaffMatch{ID: r.ID, Kind: KindStaff, Name: cmp.Or(deref(r.Name), "Unnamed volunteer"), Application: cmp.Or(deref(r.Status), "none")})
	}
	return matches, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
