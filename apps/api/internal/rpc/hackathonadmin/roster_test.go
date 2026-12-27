// ports: packages/api/src/.internal-tests/query-semantics.db.test.ts (the attendee roster, and hackathon.listBans in bans_test.go), hackathon-admin-edge.test.ts (Chasing unconfirmed seats; the roster and export cases of Bug tester tier), discord-link.db.test.ts (roster and export carry the Discord columns, and bug testers are refused)
package hackathonadmin_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/DataScience-GT/query/apps/api/internal/discord/discordtest"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

// rosterFix is the edition of query-semantics.db.test.ts: six applicants on the
// open edition, registered in this order with the newest last, and the same names
// on another edition that no filter on the first may return. `a_b` and `100%` are
// there to prove LIKE metacharacters stay literal.
type rosterFix struct {
	*rig
	admin  string
	open   string
	other  string
	p      map[string]string // participant ids by short name
	opened time.Time
}

func newRosterFix(t *testing.T) *rosterFix {
	t.Helper()
	r := newRig(t, nil)
	f := &rosterFix{rig: r, p: map[string]string{}, opened: time.Now()}
	f.admin = r.staff("roster-admin", "admin")
	for _, name := range []string{"alice", "bob", "carol", "dan", "eve", "frank", "ban"} {
		accountName, email := "User "+name, name+"@example.test"
		switch name {
		case "alice":
			accountName = "Alice Account"
		case "frank":
			accountName = "Quentin Quark"
		case "eve":
			email = "zed@findme.test"
		case "ban":
			email = "Ban-Me@Example.test"
		}
		r.exec(`INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, "ha-"+name, email, accountName)
	}
	f.open = r.hackathon("roster-open")
	f.other = r.hackathon("roster-other")
	team := one[string](r, `INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, 't1', 'ha-alice') RETURNING id`, f.open)

	confirmed := f.opened.Add(-time.Hour)
	for _, row := range []struct {
		name, first, last, school, why, status string
		confirmed                              *time.Time
		team                                   *string
		ago                                    int
	}{
		{"alice", "Alice", "Anderson", "Georgia Tech", "I love data", "approved", nil, &team, 5},
		{"bob", "Bob", "Brown", "Emory", "to build", "approved", &confirmed, &team, 4},
		{"carol", "Carol", "100% Chen", "Duke", "hacking", "pending", nil, nil, 3},
		{"dan", "Dan", "A_B Davis", "MIT", "fun", "checked_in", nil, nil, 2},
		{"eve", "Eve", "Evans", "Rice", "A.B. matters", "approved", nil, nil, 1},
		{"frank", "Frank", "Fox", "UGA", "snacks", "waitlisted", nil, nil, 0},
	} {
		f.p[row.name] = one[string](r, `INSERT INTO hackathon_participant (hackathon_id, user_id, first_name, last_name, school, why_attend, registration_status, attendance_confirmed_at, team_id, registered_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
			f.open, "ha-"+row.name, row.first, row.last, row.school, row.why, row.status, row.confirmed, row.team, f.opened.Add(-time.Duration(row.ago+1)*time.Hour))
	}
	f.p["alien"] = one[string](r, `INSERT INTO hackathon_participant (hackathon_id, user_id, first_name, last_name, registration_status) VALUES ($1, 'ha-alice', 'Alice', 'Anderson', 'approved') RETURNING id`, f.other)
	return f
}

// spec is a roster filter, as each of the four roster methods takes it.
type spec struct {
	search, status, school *string
	unconfirmed            *bool
}

func (f *rosterFix) page(t *testing.T, h string, s spec, edit ...func(*queryv1.HackathonAdminServiceAdminGetAttendeesRequest)) *queryv1.HackathonAdminServiceAdminGetAttendeesResponse {
	t.Helper()
	req := &queryv1.HackathonAdminServiceAdminGetAttendeesRequest{HackathonId: h, Search: s.search, Status: s.status, School: s.school, UnconfirmedOnly: s.unconfirmed, Limit: new(int32(50))}
	for _, e := range edit {
		e(req)
	}
	return call(t, f.as(f.admin).AdminGetAttendees, req)
}

func (f *rosterFix) schools(t *testing.T, h string, s spec) []string {
	t.Helper()
	res := call(t, f.as(f.admin).AdminApplicantSchools, &queryv1.HackathonAdminServiceAdminApplicantSchoolsRequest{HackathonId: h, Search: s.search, Status: s.status, UnconfirmedOnly: s.unconfirmed})
	var out []string
	for _, s := range res.Items {
		out = append(out, fmt.Sprintf("%s:%d", s.School, s.Count))
	}
	return out
}

// same is the three endpoints that share one filter, and the file must match the
// list: each must give exactly the people expected, by short name.
func (f *rosterFix) same(t *testing.T, h string, s spec, expected ...string) {
	t.Helper()
	want := make([]string, len(expected))
	for i, name := range expected {
		want[i] = f.p[name]
	}
	page := f.page(t, h, s)
	var got []string
	for _, a := range page.Attendees {
		got = append(got, a.Id)
	}
	if !slices.Equal(got, want) || int(page.Matching) != len(want) {
		t.Errorf("%+v: the page has %v of %d matching, want %v", describe(s), f.names(got), page.Matching, expected)
	}
	ids := call(t, f.as(f.admin).AdminGetAttendeeIds, &queryv1.HackathonAdminServiceAdminGetAttendeeIdsRequest{HackathonId: h, Search: s.search, Status: s.status, School: s.school, UnconfirmedOnly: s.unconfirmed})
	if !slices.Equal(slices.Sorted(slices.Values(ids.Items)), slices.Sorted(slices.Values(want))) {
		t.Errorf("%+v: the ids are %v, want %v", describe(s), f.names(ids.Items), expected)
	}
	exp := call(t, f.as(f.admin).ExportAttendees, &queryv1.HackathonAdminServiceExportAttendeesRequest{HackathonId: h, Search: s.search, Status: s.status, School: s.school, UnconfirmedOnly: s.unconfirmed})
	var exported []string
	for _, row := range exp.Items {
		exported = append(exported, row.Id)
	}
	if !slices.Equal(exported, want) {
		t.Errorf("%+v: the export is %v, want %v", describe(s), f.names(exported), expected)
	}
}

func describe(s spec) string {
	var parts []string
	for name, v := range map[string]*string{"search": s.search, "status": s.status, "school": s.school} {
		if v != nil {
			parts = append(parts, fmt.Sprintf("%s=%q", name, *v))
		}
	}
	if s.unconfirmed != nil {
		parts = append(parts, fmt.Sprintf("unconfirmed=%v", *s.unconfirmed))
	}
	slices.Sort(parts)
	return strings.Join(parts, " ")
}

func (f *rosterFix) names(ids []string) []string {
	var out []string
	for _, id := range ids {
		for name, p := range f.p {
			if p == id {
				out = append(out, name)
			}
		}
	}
	return out
}

func search(s string) spec { return spec{search: &s} }
func status(s string) spec { return spec{status: &s} }
func school(s string) spec { return spec{school: &s} }
func unconfirmed() spec    { return spec{unconfirmed: new(true)} }
func (s spec) and(o spec) spec {
	if o.search != nil {
		s.search = o.search
	}
	if o.status != nil {
		s.status = o.status
	}
	if o.school != nil {
		s.school = o.school
	}
	if o.unconfirmed != nil {
		s.unconfirmed = o.unconfirmed
	}
	return s
}

func TestTheRosterListsOneEditionNewestRegistrationFirstAndNobodyFromAnother(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	f.same(t, f.open, spec{}, "frank", "eve", "dan", "carol", "bob", "alice")
}

// An imported file's ids come back only where they are on this edition's roster.
func TestTheIdsOfAnImportAreCheckedAgainstTheEdition(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	unknown := "00000000-0000-4000-8000-0000000000ff"
	got := call(t, f.as(f.admin).AdminGetAttendeeIds, &queryv1.HackathonAdminServiceAdminGetAttendeeIdsRequest{
		HackathonId: f.open, Ids: []string{f.p["alice"], f.p["frank"], f.p["alien"], unknown},
	})
	if want := slices.Sorted(slices.Values([]string{f.p["alice"], f.p["frank"]})); !slices.Equal(slices.Sorted(slices.Values(got.Items)), want) {
		t.Errorf("got %v, want alice and frank", f.names(got.Items))
	}
}

func TestTheRosterFiltersByStatus(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	f.same(t, f.open, status("approved"), "eve", "bob", "alice")
	f.same(t, f.open, status("waitlisted"), "frank")
}

// Accepted and silent: the people whose seats are worth chasing before the
// event. Checked-in people are not unconfirmed, they are here.
func TestUnconfirmedOnlyKeepsApprovedPeopleWithNoAnswer(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	f.same(t, f.open, unconfirmed(), "eve", "alice")
	f.same(t, f.open, unconfirmed().and(status("pending")))
	// Not narrowed unless asked: the plain roster has everyone.
	if got := f.page(t, f.open, spec{unconfirmed: new(false)}).Matching; got != 6 {
		t.Errorf("unconfirmed_only false matches %d", got)
	}
}

func TestTheRosterSearchesTheApplicantAndTheAccountIgnoringCase(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	f.same(t, f.open, search("alice"), "alice")
	f.same(t, f.open, search("ANDERSON"), "alice")
	f.same(t, f.open, search("emory"), "bob")
	f.same(t, f.open, search("snacks"), "frank")
	// Account fields: the account name, the account email.
	f.same(t, f.open, search("quentin"), "frank")
	f.same(t, f.open, search("findme"), "eve")
	// Trimmed, and a blank search is none.
	f.same(t, f.open, search("  alice  "), "alice")
	f.same(t, f.open, search("   "), "frank", "eve", "dan", "carol", "bob", "alice")
}

func TestPercentAndUnderscoreInASearchAreTheCharactersThemselves(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	f.same(t, f.open, search("%"), "carol")
	f.same(t, f.open, search("_"), "dan")
	// As a wildcard, a_b would also match Eve's "A.B.".
	f.same(t, f.open, search("a_b"), "dan")
	f.same(t, f.open, search("100%"), "carol")
	f.same(t, f.open, search(`\`))
}

func TestASearchCombinesWithStatusAndUnconfirmedOnly(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	f.same(t, f.open, search("a").and(status("approved")), "eve", "bob", "alice")
	f.same(t, f.open, search("evans").and(unconfirmed()), "eve")
	f.same(t, f.open, search("brown").and(unconfirmed()))
}

func TestTheRosterPagesAndStillReportsTheWholeMatchCount(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	res := f.page(t, f.open, spec{}, func(r *queryv1.HackathonAdminServiceAdminGetAttendeesRequest) {
		r.Limit, r.Offset = new(int32(2)), new(int32(1))
	})
	if got := f.names([]string{res.Attendees[0].Id, res.Attendees[1].Id}); len(res.Attendees) != 2 || got[0] != "eve" || got[1] != "dan" || res.Matching != 6 || res.Limit != 2 || res.Offset != 1 {
		t.Errorf("page %v matching %d limit %d offset %d", got, res.Matching, res.Limit, res.Offset)
	}
	// Past the end the page is empty and the pager still knows where the end is.
	past := f.page(t, f.open, spec{}, func(r *queryv1.HackathonAdminServiceAdminGetAttendeesRequest) { r.Offset = new(int32(40)) })
	if len(past.Attendees) != 0 || past.Matching != 6 || past.Limit != 50 {
		t.Errorf("past the end: %d rows, matching %d, limit %d", len(past.Attendees), past.Matching, past.Limit)
	}
	// No limit is fifty.
	def := call(t, f.as(f.admin).AdminGetAttendees, &queryv1.HackathonAdminServiceAdminGetAttendeesRequest{HackathonId: f.open})
	if def.Limit != 50 || def.Offset != 0 || len(def.Attendees) != 6 {
		t.Errorf("defaults: limit %d offset %d rows %d", def.Limit, def.Offset, len(def.Attendees))
	}
}

func TestTheRosterNestsTheAccountAndFlagsAStoredResume(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	row := f.page(t, f.open, search("alice")).Attendees[0]
	if u := row.User; u.Id != "ha-alice" || u.GetName() != "Alice Account" || u.Email != "alice@example.test" {
		t.Errorf("account %+v", u)
	}
	if row.RegisteredAt == nil || row.AttendanceConfirmedAt != nil || row.HasStoredResume || row.UserId != "ha-alice" {
		t.Errorf("row %+v", row)
	}
	// A resume uploaded to the portal lives in member_resume, so the row's own link is empty.
	f.exec(`INSERT INTO member_resume (user_id, storage_key, file_name, size_bytes) VALUES ('ha-alice', 'k', 'cv.pdf', 10)`)
	if !f.page(t, f.open, search("alice")).Attendees[0].HasStoredResume {
		t.Error("a stored resume is not flagged")
	}
	if f.page(t, f.open, search("bob")).Attendees[0].HasStoredResume {
		t.Error("somebody else's resume is flagged")
	}
}

func TestTheRosterRefusesALengthTheFormNeverSends(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	c := f.as(f.admin).AdminGetAttendees
	for name, edit := range map[string]func(*queryv1.HackathonAdminServiceAdminGetAttendeesRequest){
		"a search over 200": func(r *queryv1.HackathonAdminServiceAdminGetAttendeesRequest) {
			r.Search = new(strings.Repeat("x", 201))
		},
		"a school over 300": func(r *queryv1.HackathonAdminServiceAdminGetAttendeesRequest) {
			r.School = new(strings.Repeat("x", 301))
		},
		"a limit of 0":         func(r *queryv1.HackathonAdminServiceAdminGetAttendeesRequest) { r.Limit = new(int32(0)) },
		"a limit over 200":     func(r *queryv1.HackathonAdminServiceAdminGetAttendeesRequest) { r.Limit = new(int32(201)) },
		"a negative offset":    func(r *queryv1.HackathonAdminServiceAdminGetAttendeesRequest) { r.Offset = new(int32(-1)) },
		"an unknown status":    func(r *queryv1.HackathonAdminServiceAdminGetAttendeesRequest) { r.Status = new("maybe") },
		"a hackathon not a id": func(r *queryv1.HackathonAdminServiceAdminGetAttendeesRequest) { r.HackathonId = "not-a-uuid" },
	} {
		req := &queryv1.HackathonAdminServiceAdminGetAttendeesRequest{HackathonId: f.open}
		edit(req)
		if err := fails(t, c, req); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Padding does not count towards a search's 200, as zod trimmed first.
	f.page(t, f.open, search("  "+strings.Repeat("x", 200)+"  "))
}

// The college filter. The other edition, newest first: alien (school never given),
// frank (blank), eve, dan, carol, bob, ban, admin. Georgia Tech is typed five ways,
// differing by case and by a space, a tab or an NBSP at the edge; four of them are
// the same spelling once trimmed, so that is the label.
func newCollegeFix(t *testing.T) *rosterFix {
	f := newRosterFix(t)
	for _, row := range []struct {
		key, user, school, status string
		ago                       int
	}{
		{"c_bob", "bob", "Georgia Tech", "approved", 6},
		{"c_carol", "carol", "Georgia Tech ", "approved", 5},
		{"c_dan", "dan", " georgia tech", "pending", 4},
		{"c_eve", "eve", "Rice", "approved", 3},
		{"c_frank", "frank", " \t ", "pending", 2},
		{"c_ban", "ban", "Georgia Tech\t", "pending", 7},
		{"c_admin", "roster-admin", "Georgia Tech\u00a0", "approved", 8},
	} {
		f.p[row.key] = one[string](f.rig, `INSERT INTO hackathon_participant (hackathon_id, user_id, first_name, school, registration_status, registered_at) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
			f.other, "ha-"+row.user, row.user, row.school, row.status, f.opened.Add(-time.Duration(row.ago)*time.Hour))
	}
	return f
}

func TestSpellingsThatDifferByCaseAndEdgeWhitespaceAreOneCollege(t *testing.T) {
	t.Parallel()
	f := newCollegeFix(t)
	want := []string{"Georgia Tech:5", ":2", "Rice:1"}
	if got := f.schools(t, f.other, spec{}); !slices.Equal(got, want) {
		t.Errorf("colleges %v, want %v", got, want)
	}
}

func TestCollegeCountsTrackTheOtherRosterFilters(t *testing.T) {
	t.Parallel()
	f := newCollegeFix(t)
	if got, want := f.schools(t, f.other, status("approved")), []string{"Georgia Tech:3", ":1", "Rice:1"}; !slices.Equal(got, want) {
		t.Errorf("approved: %v, want %v", got, want)
	}
	if got, want := f.schools(t, f.other, search("carol")), []string{"Georgia Tech:1"}; !slices.Equal(got, want) {
		t.Errorf("search: %v, want %v", got, want)
	}
}

func TestEveryRosterEndpointFiltersByCollegeIgnoringCaseAndEdgeWhitespaceOnEitherSide(t *testing.T) {
	t.Parallel()
	f := newCollegeFix(t)
	gt := []string{"c_dan", "c_carol", "c_bob", "c_ban", "c_admin"}
	for _, s := range []string{"Georgia Tech", "georgia tech", "  GEORGIA TECH ", "Georgia Tech\t", " Georgia Tech "} {
		f.same(t, f.other, school(s), gt...)
	}
	f.same(t, f.other, school("Rice"), "c_eve")
	f.same(t, f.other, school("Atlantis"))
}

func TestSchoolEmptyIsTheApplicantsWithNoSchoolWhateverTheBlankIsMadeOf(t *testing.T) {
	t.Parallel()
	f := newCollegeFix(t)
	f.same(t, f.other, school(""), "alien", "c_frank")
	f.same(t, f.other, school("  \t"), "alien", "c_frank")
}

func TestSchoolCombinesWithTheOtherFiltersAndStaysInsideItsEdition(t *testing.T) {
	t.Parallel()
	f := newCollegeFix(t)
	f.same(t, f.other, school("Georgia Tech").and(status("approved")), "c_carol", "c_bob", "c_admin")
	f.same(t, f.open, school("georgia tech"), "alice")
	f.same(t, f.open, school(""))
}

// Every college stays listed while one is picked: the dropdown takes every filter
// but school, so picking Rice does not make the other colleges disappear. A school
// in the request is ignored, as zod's omit stripped it.
func TestAllCollegesStayListedWhileOneIsPicked(t *testing.T) {
	t.Parallel()
	f := newCollegeFix(t)
	all := f.schools(t, f.other, spec{})
	reply := f.srv.Post(t, "/query.v1.HackathonAdminService/AdminApplicantSchools", f.admin, fmt.Sprintf(`{"hackathonId":%q,"school":"Rice"}`, f.other))
	items, _ := reply.Body["items"].([]any)
	if reply.Status != 200 || len(items) != len(all) {
		t.Errorf("a school on the college list: %d %v, want the %d colleges %v", reply.Status, reply.Body, len(all), all)
	}
}

// isAdmin lets a bug tester run every admin read. The roster and its export hand
// over applicants' phones, emergency contacts, citizenship and essays, and the ids
// and college counts let a search for one person confirm they applied, so bug
// testers are turned away here rather than shown real people's data.
func TestABugTesterIsRefusedTheRosterItsExportItsIdsAndItsCollegeList(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	tester := f.staff("roster-tester", "bug_tester")
	c := f.as(tester)
	h := f.open
	denied := func(what string, err error) {
		t.Helper()
		rpctest.Refused(t, what, err, connect.CodePermissionDenied, "Admin access required")
	}
	denied("roster", fails(t, c.AdminGetAttendees, &queryv1.HackathonAdminServiceAdminGetAttendeesRequest{HackathonId: h}))
	denied("export", fails(t, c.ExportAttendees, &queryv1.HackathonAdminServiceExportAttendeesRequest{HackathonId: h}))
	denied("ids", fails(t, c.AdminGetAttendeeIds, &queryv1.HackathonAdminServiceAdminGetAttendeeIdsRequest{HackathonId: h}))
	denied("schools", fails(t, c.AdminApplicantSchools, &queryv1.HackathonAdminServiceAdminApplicantSchoolsRequest{HackathonId: h}))
	if f.audits("hackathon.export_attendees") != 0 {
		t.Error("a refused export was audited")
	}
	// The other staff reads still pass the gate, which is the point of the tier.
	call(t, c.WaveStatus, &queryv1.HackathonAdminServiceWaveStatusRequest{HackathonId: h})
	call(t, c.Analytics, &queryv1.HackathonAdminServiceAnalyticsRequest{HackathonId: h})
	denied("bans", fails(t, c.ListBans, &queryv1.HackathonAdminServiceListBansRequest{}))
}

func TestAnAdminExportsTheRosterAndItIsAudited(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	res := call(t, f.as(f.admin).ExportAttendees, &queryv1.HackathonAdminServiceExportAttendeesRequest{HackathonId: f.open, Status: new("approved")})
	if len(res.Items) != 3 {
		t.Fatalf("%d rows", len(res.Items))
	}
	var resource, severity, rows string
	if err := f.pool.QueryRow(t.Context(), `SELECT resource_id, severity::text, metadata->>'rowCount' FROM audit_logs WHERE action = 'hackathon.export_attendees'`).Scan(&resource, &severity, &rows); err != nil {
		t.Fatal(err)
	}
	if resource != f.open || severity != "warn" || rows != "3" {
		t.Errorf("audit: resource %s severity %s rows %s", resource, severity, rows)
	}
	// The team is nested, and absent for somebody on none.
	by := map[string]*queryv1.HackathonAdminServiceExportRow{}
	for _, row := range call(t, f.as(f.admin).ExportAttendees, &queryv1.HackathonAdminServiceExportAttendeesRequest{HackathonId: f.open}).Items {
		by[row.Id] = row
	}
	if team := by[f.p["alice"]].Team; team == nil || team.Name != "t1" || by[f.p["eve"]].Team != nil {
		t.Errorf("teams: alice %v eve %v", by[f.p["alice"]].Team, by[f.p["eve"]].Team)
	}
	if u := by[f.p["frank"]].User; u.Id != "ha-frank" || u.GetName() != "Quentin Quark" || u.Email != "frank@example.test" {
		t.Errorf("account %+v", u)
	}
	// The CSV links each resume: an uploaded one is flagged, for its own row only.
	f.exec(`INSERT INTO member_resume (user_id, storage_key, file_name, size_bytes) VALUES ('ha-alice', 'k', 'cv.pdf', 10)`)
	for _, row := range call(t, f.as(f.admin).ExportAttendees, &queryv1.HackathonAdminServiceExportAttendeesRequest{HackathonId: f.open}).Items {
		if want := row.Id == f.p["alice"]; row.HasStoredResume != want {
			t.Errorf("%s: stored resume %v, want %v", row.User.Id, row.HasStoredResume, want)
		}
	}
}

// The export is exactly what the CSV in the attendees tab writes, so a new column
// on the table is not exported until the CSV asks for it.
func TestTheExportCarriesOnlyTheColumnsTheCsvWrites(t *testing.T) {
	t.Parallel()
	fields := (&queryv1.HackathonAdminServiceExportRow{}).ProtoReflect().Descriptor().Fields()
	for _, name := range []string{"first_name", "emergency_phone", "why_attend", "discord_username", "food_group", "ramadan_role_opt_in", "resume_url", "has_stored_resume"} {
		if fields.ByName(protoreflect.Name(name)) == nil {
			t.Errorf("the export lacks %s", name)
		}
	}
	for _, name := range []string{"phone", "age", "linkedin_url", "github_url", "user_id", "gender", "country", "level_of_study", "hackathons_attended"} {
		if fields.ByName(protoreflect.Name(name)) != nil {
			t.Errorf("the export carries %s", name)
		}
	}
}

// Roster and export carry the Discord columns: the linked username, the Ramadan
// role choice and the hacker's flower.
func TestRosterAndExportCarryTheDiscordColumns(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("dc-admin", "admin")
	h := r.hackathon("dc")
	u := r.user("dc")
	r.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, ramadan_fasting) VALUES ($1, $2, 'approved', 'Yes')`, h, u)
	r.world.Set(func(w *discordtest.World) { w.Username = "ada" })
	r.link(u, h, "dc", new(1))

	row := call(t, r.as(admin).AdminGetAttendees, &queryv1.HackathonAdminServiceAdminGetAttendeesRequest{HackathonId: h}).Attendees[0]
	if row.GetDiscordUsername() != "ada" || !row.GetRamadanRoleOptIn() || row.GetFoodGroup() == "" {
		t.Errorf("roster row: username %q opt-in %v flower %q", row.GetDiscordUsername(), row.GetRamadanRoleOptIn(), row.GetFoodGroup())
	}
	exported := call(t, r.as(admin).ExportAttendees, &queryv1.HackathonAdminServiceExportAttendeesRequest{HackathonId: h}).Items[0]
	if exported.GetDiscordUsername() != "ada" || !exported.GetRamadanRoleOptIn() || exported.GetFoodGroup() == "" {
		t.Errorf("export row: username %q opt-in %v flower %q", exported.GetDiscordUsername(), exported.GetRamadanRoleOptIn(), exported.GetFoodGroup())
	}
}

func TestTheRosterNamesEachAttendeesTeamAndLeavesItEmptyForTheTeamless(t *testing.T) {
	t.Parallel()
	f := newRosterFix(t)
	res := f.page(t, f.open, spec{})
	if len(res.Attendees) != 6 {
		t.Fatalf("got %d rows, want 6", len(res.Attendees))
	}
	for _, a := range res.Attendees {
		want := ""
		if a.Id == f.p["alice"] || a.Id == f.p["bob"] {
			want = "t1"
		}
		if a.TeamName != want {
			t.Errorf("%s: team %q, want %q", f.names([]string{a.Id})[0], a.TeamName, want)
		}
	}
}
