package hackathonadmin

import (
	"cmp"
	"context"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// edgeWhitespace is what String.prototype.trim strips, spelled out. Postgres
// trim() takes only spaces and [[:space:]] leaves NBSP out in most locales, so
// "Georgia Tech\t" would be its own college in the dropdown and still filter into
// the main one. The client trims with JS, so both sides need this same set.
const edgeWhitespace = "[\\t\\n\\v\\f\\r \u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff]+"

// edgePattern is the regular expression the queries strip a college with.
const edgePattern = "^" + edgeWhitespace + "|" + edgeWhitespace + "$"

// likeEscape makes a literal % or _ in a search match that character instead of
// turning into a wildcard.
var likeEscape = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// filter is the roster filter every roster method takes, so the list, the ids,
// the export and the college counts cannot drift apart on what a field means.
type filter struct {
	hackathonID string
	status      *string
	unconfirmed bool
	// school is nil for any college; "" is the applicants who gave none.
	school *string
	// pattern is the LIKE pattern of the search, nil without one.
	pattern *string
}

// newFilter reads the four filter fields of a request. A search is trimmed and
// then holds at most 200 characters, and a college at most 300, which is the
// length registration accepts; zod counted UTF-16 units, which the schema cannot.
func newFilter(hackathonID string, search, status *string, unconfirmed *bool, school *string) (filter, error) {
	f := filter{hackathonID: hackathonID, status: status, unconfirmed: unconfirmed != nil && *unconfirmed, school: school}
	var violations []rpc.Violation
	if search != nil {
		if term := jstext.Trim(*search); jstext.UTF16Len(term) > 200 {
			violations = append(violations, rpc.Violation{Field: "search", Message: "Too big: expected string to have <=200 characters"})
		} else if term != "" {
			pattern := "%" + likeEscape.Replace(term) + "%"
			f.pattern = &pattern
		}
	}
	if school != nil && jstext.UTF16Len(*school) > 300 {
		violations = append(violations, rpc.Violation{Field: "school", Message: "Too big: expected string to have <=300 characters"})
	}
	if len(violations) > 0 {
		return filter{}, rpc.Invalid(violations...)
	}
	return f, nil
}

// AdminGetAttendees is one page of the roster. Filtering happens in the database:
// the first version shipped every participant row, resumes and essays included, so
// the client could filter an array it had already downloaded.
func (s *Service) AdminGetAttendees(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceAdminGetAttendeesRequest]) (*connect.Response[queryv1.HackathonAdminServiceAdminGetAttendeesResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	f, err := newFilter(m.HackathonId, m.Search, m.Status, m.UnconfirmedOnly, m.School)
	if err != nil {
		return nil, err
	}
	limit, offset := cmp.Or(m.GetLimit(), 50), m.GetOffset()
	q := dbq.New(s.pool)
	rows, err := q.RosterPage(ctx, dbq.RosterPageParams{
		HackathonID: f.hackathonID, Status: f.status, UnconfirmedOnly: f.unconfirmed, School: f.school, Edge: edgePattern, Pattern: f.pattern,
		PageLimit: limit, PageOffset: offset,
	})
	if err != nil {
		return nil, err
	}
	// How many match the current filter, so the pager knows where it ends. Not the
	// unfiltered total: conflating them makes the last page unreachable.
	matching, err := q.RosterCount(ctx, dbq.RosterCountParams{
		HackathonID: f.hackathonID, Status: f.status, UnconfirmedOnly: f.unconfirmed, School: f.school, Edge: edgePattern, Pattern: f.pattern,
	})
	if err != nil {
		return nil, err
	}
	res := &queryv1.HackathonAdminServiceAdminGetAttendeesResponse{Matching: matching, Limit: limit, Offset: offset}
	for _, r := range rows {
		res.Attendees = append(res.Attendees, attendee(r))
	}
	return connect.NewResponse(res), nil
}

// AdminGetAttendeeIds is the ids matching the filter, so "select all" means every
// matching applicant rather than the fifty on screen. A bulk approve that silently
// covers 50 of 2000 while reporting success is worse than one that fails
// outright. Ids, not rows: the set is fixed at the moment the organiser chose it
// instead of re-evaluating a filter that may have moved. With ids, it is which of
// them are on this edition's roster, for an imported selection.
func (s *Service) AdminGetAttendeeIds(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceAdminGetAttendeeIdsRequest]) (*connect.Response[queryv1.HackathonAdminServiceAdminGetAttendeeIdsResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	f, err := newFilter(m.HackathonId, m.Search, m.Status, m.UnconfirmedOnly, m.School)
	if err != nil {
		return nil, err
	}
	ids, err := dbq.New(s.pool).RosterIDs(ctx, dbq.RosterIDsParams{
		HackathonID: f.hackathonID, Status: f.status, UnconfirmedOnly: f.unconfirmed, School: f.school, Edge: edgePattern, Pattern: f.pattern,
		OnlyIds: m.Ids,
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonAdminServiceAdminGetAttendeeIdsResponse{Items: ids}), nil
}

// ExportAttendees is the whole filtered roster, for the CSV. Its own method rather
// than a flag, so the one call that hands over every attendee's personal data is
// explicit at the call site and is audited.
func (s *Service) ExportAttendees(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceExportAttendeesRequest]) (*connect.Response[queryv1.HackathonAdminServiceExportAttendeesResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	f, err := newFilter(m.HackathonId, m.Search, m.Status, m.UnconfirmedOnly, m.School)
	if err != nil {
		return nil, err
	}
	rows, err := dbq.New(s.pool).RosterExport(ctx, dbq.RosterExportParams{
		HackathonID: f.hackathonID, Status: f.status, UnconfirmedOnly: f.unconfirmed, School: f.school, Edge: edgePattern, Pattern: f.pattern,
	})
	if err != nil {
		return nil, err
	}
	// Every export is the roster's personal data leaving the building; leave a trail.
	s.audit.Record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "hackathon.export_attendees", ResourceID: f.hackathonID,
		Severity: dbq.SecuritySeverityWarn, Metadata: map[string]any{"rowCount": len(rows)},
	})
	res := &queryv1.HackathonAdminServiceExportAttendeesResponse{}
	for _, r := range rows {
		res.Items = append(res.Items, exportRow(r))
	}
	return connect.NewResponse(res), nil
}

// AdminApplicantSchools is the colleges applicants gave, with a head count each,
// the options of the roster's college dropdown. It takes every roster filter but
// the college, so picking one does not make the others disappear. Counts only, but
// the search reaches names and emails, so a search for one person would read back
// their school.
func (s *Service) AdminApplicantSchools(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceAdminApplicantSchoolsRequest]) (*connect.Response[queryv1.HackathonAdminServiceAdminApplicantSchoolsResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	f, err := newFilter(m.HackathonId, m.Search, m.Status, m.UnconfirmedOnly, nil)
	if err != nil {
		return nil, err
	}
	rows, err := dbq.New(s.pool).RosterSchools(ctx, dbq.RosterSchoolsParams{
		HackathonID: f.hackathonID, Status: f.status, UnconfirmedOnly: f.unconfirmed, Edge: edgePattern, Pattern: f.pattern,
	})
	if err != nil {
		return nil, err
	}
	res := &queryv1.HackathonAdminServiceAdminApplicantSchoolsResponse{}
	for _, r := range rows {
		res.Items = append(res.Items, &queryv1.HackathonAdminServiceSchool{School: r.School, Count: r.Count})
	}
	return connect.NewResponse(res), nil
}

// attendee is the roster row: the table and its expanded row. The consent flags,
// the demographics the row does not draw, hardware, member and wave ids and the
// team are left out.
func attendee(r dbq.RosterPageRow) *queryv1.HackathonAdminServiceAttendee {
	p := r.HackathonParticipant
	return &queryv1.HackathonAdminServiceAttendee{
		Id:                       p.ID,
		UserId:                   p.UserID,
		RegistrationStatus:       p.RegistrationStatus,
		RegisteredAt:             timestamppb.New(p.RegisteredAt),
		AcceptanceEmailSentAt:    rpc.TSPtr(p.AcceptanceEmailSentAt),
		AttendanceConfirmedAt:    rpc.TSPtr(p.AttendanceConfirmedAt),
		FirstName:                p.FirstName,
		LastName:                 p.LastName,
		Phone:                    p.Phone,
		Age:                      p.Age,
		Gender:                   p.Gender,
		School:                   p.School,
		Major:                    p.Major,
		LevelOfStudy:             p.LevelOfStudy,
		GraduationYear:           p.GraduationYear,
		Country:                  p.Country,
		HackathonsAttended:       p.HackathonsAttended,
		ResumeUrl:                p.ResumeUrl,
		LinkedinUrl:              p.LinkedinUrl,
		GithubUrl:                p.GithubUrl,
		WhyAttend:                p.WhyAttend,
		IsGtStudent:              p.IsGtStudent,
		IsDsgtMember:             p.IsDsgtMember,
		AttendedHacklyticsBefore: p.AttendedHacklyticsBefore,
		UsCitizen:                p.UsCitizen,
		TravelReimbursement:      p.TravelReimbursement,
		TravelFromCity:           p.TravelFromCity,
		TravelFromState:          p.TravelFromState,
		TravelFromCountry:        p.TravelFromCountry,
		TravelDistance:           p.TravelDistance,
		TravelMethod:             p.TravelMethod,
		TechJourney:              p.TechJourney,
		HelpfulFeedback:          p.HelpfulFeedback,
		TrackInterest:            p.TrackInterest,
		DreamBuild:               p.DreamBuild,
		ReferralSource:           p.ReferralSource,
		RamadanFasting:           p.RamadanFasting,
		AnythingElse:             p.AnythingElse,
		FavoriteFlower:           p.FavoriteFlower,
		FavoriteSnack:            p.FavoriteSnack,
		Excitement:               p.Excitement,
		ShirtSize:                p.ShirtSize,
		DietaryRestrictions:      p.DietaryRestrictions,
		EmergencyContact:         p.EmergencyContact,
		EmergencyPhone:           p.EmergencyPhone,
		DiscordUsername:          p.DiscordUsername,
		FoodGroup:                p.FoodGroup,
		RamadanRoleOptIn:         p.RamadanRoleOptIn,
		User:                     &queryv1.HackathonAdminServiceAccount{Id: p.UserID, Name: r.AccountName, Email: r.AccountEmail, Image: r.AccountImage},
		HasStoredResume:          r.HasStoredResume,
		TeamName:                 ptr.Deref(r.TeamName),
	}
}

// exportRow is exactly what the CSV in the attendees tab writes, so a new column
// on the table is not exported until the CSV asks for it. The id is the file's
// Participant ID column, which lets an edited copy be imported back as a selection.
func exportRow(r dbq.RosterExportRow) *queryv1.HackathonAdminServiceExportRow {
	p := r.HackathonParticipant
	row := &queryv1.HackathonAdminServiceExportRow{
		Id:                       p.ID,
		RegistrationStatus:       p.RegistrationStatus,
		RegisteredAt:             timestamppb.New(p.RegisteredAt),
		FirstName:                p.FirstName,
		LastName:                 p.LastName,
		School:                   p.School,
		Major:                    p.Major,
		GraduationYear:           p.GraduationYear,
		WhyAttend:                p.WhyAttend,
		IsGtStudent:              p.IsGtStudent,
		IsDsgtMember:             p.IsDsgtMember,
		AttendedHacklyticsBefore: p.AttendedHacklyticsBefore,
		UsCitizen:                p.UsCitizen,
		TravelReimbursement:      p.TravelReimbursement,
		TravelFromCity:           p.TravelFromCity,
		TravelFromState:          p.TravelFromState,
		TravelFromCountry:        p.TravelFromCountry,
		TravelDistance:           p.TravelDistance,
		TravelMethod:             p.TravelMethod,
		TechJourney:              p.TechJourney,
		HelpfulFeedback:          p.HelpfulFeedback,
		TrackInterest:            p.TrackInterest,
		DreamBuild:               p.DreamBuild,
		ReferralSource:           p.ReferralSource,
		RamadanFasting:           p.RamadanFasting,
		AnythingElse:             p.AnythingElse,
		FavoriteFlower:           p.FavoriteFlower,
		FavoriteSnack:            p.FavoriteSnack,
		Excitement:               p.Excitement,
		ShirtSize:                p.ShirtSize,
		DietaryRestrictions:      p.DietaryRestrictions,
		EmergencyContact:         p.EmergencyContact,
		EmergencyPhone:           p.EmergencyPhone,
		DiscordUsername:          p.DiscordUsername,
		FoodGroup:                p.FoodGroup,
		RamadanRoleOptIn:         p.RamadanRoleOptIn,
		User:                     &queryv1.HackathonAdminServiceExportAccount{Id: p.UserID, Name: r.AccountName, Email: r.AccountEmail},
		ResumeUrl:                p.ResumeUrl,
		HasStoredResume:          r.HasStoredResume,
	}
	if r.TeamID != nil && r.TeamName != nil {
		row.Team = &queryv1.HackathonAdminServiceExportTeam{Id: *r.TeamID, Name: *r.TeamName}
	}
	return row
}
