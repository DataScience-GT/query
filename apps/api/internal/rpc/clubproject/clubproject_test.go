// ports: none, new in the Go backend
package clubproject_test

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/clubproject"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/publicsite"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// now is when the tests act, late in fall 2026, so spring 2027 is the semester
// being prepared.
var now = time.Date(2026, time.December, 25, 15, 0, 0, 0, time.UTC)

const spring = "2027-spring"

// rig is the club project service behind the real mux, over a fresh database,
// with one officer and one member. The public site is served beside it, on the
// same clock. The migrations leave Fall 2026 open.
type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
	// now is the services' clock.
	now time.Time
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "officer")
	rpctest.Admin(t, pool, "officer", "admin")
	rpctest.User(t, pool, "member")
	r := &rig{pool: pool, now: now}
	clock := func() time.Time { return r.now }
	svc, site := clubproject.New(pool, audit.New(pool)), publicsite.New(pool)
	svc.Now, site.Now = clock, clock
	r.srv = rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewClubProjectServiceHandler(svc, opts...)
	}, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewPublicSiteServiceHandler(site, opts...)
	})
	return r
}

func (r *rig) as(id string) queryv1connect.ClubProjectServiceClient {
	return queryv1connect.NewClubProjectServiceClient(http.DefaultClient, r.srv.URL, rpctest.As(id))
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (r *rig) list(t *testing.T) *queryv1.ClubProjectServiceListResponse {
	t.Helper()
	res, err := r.as("officer").List(t.Context(), connect.NewRequest(&queryv1.ClubProjectServiceListRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func (r *rig) setOpen(t *testing.T, as, term string, open bool) error {
	t.Helper()
	res, err := r.as(as).SetOpen(t.Context(), connect.NewRequest(&queryv1.ClubProjectServiceSetOpenRequest{Term: term, Open: open}))
	if err == nil && (res.Msg.Term != term || res.Msg.Open != open) {
		t.Errorf("SetOpen(%s, %v) = %v", term, open, res.Msg)
	}
	return err
}

func (r *rig) save(t *testing.T, as string, in *queryv1.ClubProjectServiceSaveRequest) (string, error) {
	t.Helper()
	res, err := r.as(as).Save(t.Context(), connect.NewRequest(in))
	if err != nil {
		return "", err
	}
	return res.Msg.Id, nil
}

// project is a Save request that passes every rule.
func project() *queryv1.ClubProjectServiceSaveRequest {
	return &queryv1.ClubProjectServiceSaveRequest{Name: "Sensor Net", Status: "active", Summary: "Sensors.", IsPublished: true}
}

// badFields are the fields the violations of err name, in order.
func badFields(err error) []string {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return nil
	}
	var fields []string
	for _, d := range ce.Details() {
		if v, err := d.Value(); err == nil {
			if vs, ok := v.(*validate.Violations); ok {
				for _, violation := range vs.GetViolations() {
					for _, element := range violation.GetField().GetElements() {
						fields = append(fields, element.GetFieldName())
					}
				}
			}
		}
	}
	return fields
}

func TestOnlyAdminsReachTheRoster(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	_, err := r.as("member").List(t.Context(), connect.NewRequest(&queryv1.ClubProjectServiceListRequest{}))
	rpctest.Refused(t, "list", err, connect.CodePermissionDenied, "Admin access required")
	rpctest.Refused(t, "set open", r.setOpen(t, "member", spring, true), connect.CodePermissionDenied, "Admin access required")
	_, err = r.save(t, "member", project())
	rpctest.Refused(t, "save", err, connect.CodePermissionDenied, "Admin access required")
	if n := r.count(t, `SELECT (SELECT count(*) FROM club_project) + (SELECT count(*) FROM club_project_opening WHERE term <> '2026-fall')`); n != 0 {
		t.Errorf("%d rows written by a member", n)
	}
}

func TestListIsEveryProjectAndTheSemesterBeingPrepared(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(t, `INSERT INTO club_project (slug, name, status, summary, tech, term, sort_order, is_published) VALUES
		('b', 'Beta', 'active', 's', '{go}', 'Spring 2027', 1, true),
		('a', 'Alpha', 'past', 's', '{}', NULL, 1, false),
		('c', 'Gamma', 'revived', 's', '{}', 'Fall 2026', 0, true)`)
	got := r.list(t)
	var names []string
	for _, p := range got.Items {
		names = append(names, p.Name)
	}
	if got.Term != spring || got.Open || !slices.Equal(names, []string{"Gamma", "Alpha", "Beta"}) {
		t.Fatalf("term %q, open %v, projects %v", got.Term, got.Open, names)
	}
	if b := got.Items[2]; b.GetTerm() != "Spring 2027" || !slices.Equal(b.Tech, []string{"go"}) || !b.IsPublished || b.SortOrder != 1 || b.LeadName != nil {
		t.Errorf("beta = %v", b)
	}
}

// The clock passing a semester opens nothing: only a row does. Listed says on
// every card what the public site then lists.
func TestListedIsWhatTheWebsiteListsAndTheClockOpensNothing(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(t, `INSERT INTO club_project (slug, name, status, summary, tech, term, sort_order, is_published) VALUES
		('fall', 'Fall', 'active', 's', '{}', 'Fall 2026', 1, true),
		('none', 'None', 'active', 's', '{}', NULL, 2, true),
		('spring', 'Spring', 'active', 's', '{}', 'Spring 2027', 3, true),
		('draft', 'Draft', 'active', 's', '{}', 'Fall 2026', 4, false)`)
	check := func(what string, want ...string) {
		t.Helper()
		var listed, site []string
		for _, p := range r.list(t).Items {
			if p.Listed {
				listed = append(listed, p.Name)
			}
		}
		res, err := queryv1connect.NewPublicSiteServiceClient(http.DefaultClient, r.srv.URL).
			ClubProjects(t.Context(), connect.NewRequest(&queryv1.PublicSiteServiceClubProjectsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range res.Msg.Items {
			site = append(site, p.Name)
		}
		if !slices.Equal(listed, want) || !slices.Equal(site, want) {
			t.Errorf("%s: listed %v, the site lists %v, want %v", what, listed, site, want)
		}
	}

	check("before spring is opened", "Fall", "None")
	r.now = time.Date(2027, time.July, 1, 15, 0, 0, 0, time.UTC)
	check("a season on, never opened", "Fall", "None")
	r.now = now
	if err := r.setOpen(t, "officer", spring, true); err != nil {
		t.Fatal(err)
	}
	check("spring opened", "Fall", "None", "Spring")
	r.now = time.Date(2027, time.July, 1, 15, 0, 0, 0, time.UTC)
	check("a season on", "Fall", "None", "Spring")
}

func TestSetOpenOpensAndClosesTheSemesterAndRepeatsAreSafe(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for range 2 {
		if err := r.setOpen(t, "officer", spring, true); err != nil {
			t.Fatal(err)
		}
	}
	if n := r.count(t, `SELECT count(*) FROM club_project_opening WHERE term = $1 AND opened_by_id = 'officer'`, spring); n != 1 || !r.list(t).Open {
		t.Errorf("%d openings after opening", n)
	}
	for range 2 {
		if err := r.setOpen(t, "officer", spring, false); err != nil {
			t.Fatal(err)
		}
	}
	if n := r.count(t, `SELECT count(*) FROM club_project_opening WHERE term = $1`, spring); n != 0 || r.list(t).Open {
		t.Errorf("%d openings after closing", n)
	}
	if n := r.count(t, `SELECT count(*) FROM audit_logs WHERE action = 'clubProject.setOpen' AND user_id = 'officer' AND resource_id = $1
		AND metadata->>'open' IN ('true', 'false')`, spring); n != 4 {
		t.Errorf("%d audit rows", n)
	}
}

func TestSetOpenRefusesAnotherSemester(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	// Neither way: an earlier semester cannot be taken off the site either.
	for _, term := range []string{"2026-fall", "2027-fall"} {
		for _, open := range []bool{true, false} {
			rpctest.Refused(t, term, r.setOpen(t, "officer", term, open), connect.CodeFailedPrecondition,
				"That semester is no longer the one being prepared. Reload the page.")
		}
	}
	if err := r.setOpen(t, "officer", "Spring 2027", true); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a label: %v", err)
	}
	if n := r.count(t, `SELECT count(*) FILTER (WHERE term = '2026-fall') * 10 + count(*) FROM club_project_opening`); n != 11 {
		t.Errorf("openings changed: %d", n)
	}
}

func TestSaveCreatesAProjectWithItsTextTrimmedAndBlanksNull(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	in := project()
	in.Name = "  Sensor Net (2027)  "
	in.LeadName = new("   ")
	in.Tech = []string{" Go ", "Python"}
	in.RepoUrl = new(" https://github.com/DataScience-GT/sensor ")
	in.JoinUrl = new("")
	in.Term = new("Spring 2027")
	in.SortOrder = 5
	id, err := r.save(t, "officer", in)
	if err != nil {
		t.Fatal(err)
	}
	if n := r.count(t, `SELECT count(*) FROM club_project WHERE id = $1 AND slug = 'sensor-net-2027' AND name = 'Sensor Net (2027)'
		AND status = 'active' AND summary = 'Sensors.' AND tech = '{Go,Python}' AND repo_url = 'https://github.com/DataScience-GT/sensor'
		AND lead_name IS NULL AND join_url IS NULL AND capacity_note IS NULL AND term = 'Spring 2027' AND sort_order = 5
		AND is_published AND initiative_id IS NULL`, id); n != 1 {
		t.Errorf("stored row: %v", r.list(t).Items)
	}
	if n := r.count(t, `SELECT count(*) FROM audit_logs WHERE action = 'clubProject.save' AND user_id = 'officer' AND resource_id = $1
		AND metadata->>'created' = 'true' AND metadata->>'is_published' = 'true' AND metadata->>'term' = 'Spring 2027'
		AND metadata->>'status' = 'active' AND metadata->>'repo_url' = 'https://github.com/DataScience-GT/sensor'
		AND metadata->'join_url' = 'null'`, id); n != 1 {
		t.Errorf("%d audit rows", n)
	}
}

func TestSaveUpdatesAProjectAndKeepsItsSlugInitiativeAndCreation(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	in := project()
	in.LeadName = new("Grace Hopper")
	id, err := r.save(t, "officer", in)
	if err != nil {
		t.Fatal(err)
	}
	r.exec(t, `INSERT INTO initiative (leader_user_id, title, status) VALUES ('officer', 'Sensor Net', 'open')`)
	r.exec(t, `UPDATE club_project SET initiative_id = (SELECT id FROM initiative), created_at = '2020-01-01', updated_at = '2020-01-01'`)

	// Left out, the lead and the tech are cleared.
	in = project()
	in.Id, in.Name, in.Status, in.IsPublished = &id, "Sensor Mesh", "past", false
	got, err := r.save(t, "officer", in)
	if err != nil || got != id {
		t.Fatalf("update: %q, %v", got, err)
	}
	if n := r.count(t, `SELECT count(*) FROM club_project WHERE id = $1 AND slug = 'sensor-net' AND name = 'Sensor Mesh'
		AND status = 'past' AND NOT is_published AND lead_name IS NULL AND tech = '{}' AND initiative_id IS NOT NULL
		AND created_at = '2020-01-01' AND updated_at > '2020-01-01'`, id); n != 1 {
		t.Errorf("updated row: %v", r.list(t).Items)
	}
}

func TestSaveRefusesATakenNameAndAMissingProject(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	if _, err := r.save(t, "officer", project()); err != nil {
		t.Fatal(err)
	}
	in := project()
	in.Name = "sensor net!" // the same slug
	_, err := r.save(t, "officer", in)
	rpctest.Refused(t, "taken", err, connect.CodeAlreadyExists, "A project with that name exists.")

	in = project()
	in.Id = new("11111111-1111-4111-8111-111111111111")
	_, err = r.save(t, "officer", in)
	rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Project not found")
}

func TestSaveRejectsLinksThatAreNotHTTPSWithAHost(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, address := range []string{
		"http://example.com/x",
		"javascript:alert(1)",
		"data:text/html,hi",
		"https://user@example.com",
		"https://example.com@evil.example", // the host is after the @
		"https:///path",
		"https://:443/x",
		"https:example.com",
		"//example.com/x",
		"example.com",
		"https://example.com/" + strings.Repeat("a", 481),
	} {
		for field, set := range map[string]func(*queryv1.ClubProjectServiceSaveRequest){
			"repo_url": func(in *queryv1.ClubProjectServiceSaveRequest) { in.RepoUrl = &address },
			"join_url": func(in *queryv1.ClubProjectServiceSaveRequest) { in.JoinUrl = &address },
		} {
			in := project()
			set(in)
			_, err := r.save(t, "officer", in)
			want := []string{field}
			if strings.HasPrefix(address, "javascript:") {
				want = nil // the input check every call passes refuses it first
			}
			if connect.CodeOf(err) != connect.CodeInvalidArgument || !slices.Equal(badFields(err), want) {
				t.Errorf("%s %q: %v %v", field, address, err, badFields(err))
			}
		}
	}
	if n := r.count(t, `SELECT count(*) FROM club_project`); n != 0 {
		t.Errorf("%d rows stored", n)
	}
}

func TestSaveChecksEveryOtherField(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	long := func(n int) string { return strings.Repeat("x", n) }
	for _, c := range []struct {
		field string
		set   func(*queryv1.ClubProjectServiceSaveRequest)
	}{
		{"id", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Id = new("") }},
		{"name", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Name = "  " }},
		{"name", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Name = long(121) }},
		{"name", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Name = "!!!" }},
		{"status", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Status = "done" }},
		{"summary", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Summary = "" }},
		{"summary", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Summary = long(601) }},
		{"lead_name", func(in *queryv1.ClubProjectServiceSaveRequest) { in.LeadName = new(long(121)) }},
		{"capacity_note", func(in *queryv1.ClubProjectServiceSaveRequest) { in.CapacityNote = new(long(121)) }},
		{"tech", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Tech = slices.Repeat([]string{"Go"}, 13) }},
		{"tech", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Tech = []string{" "} }},
		{"tech", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Tech = []string{long(41)} }},
		{"term", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Term = new("2027-spring") }},
		{"term", func(in *queryv1.ClubProjectServiceSaveRequest) { in.Term = new("Summer 2027") }},
	} {
		in := project()
		c.set(in)
		_, err := r.save(t, "officer", in)
		if connect.CodeOf(err) != connect.CodeInvalidArgument || !slices.Equal(badFields(err), []string{c.field}) {
			t.Errorf("%s: %v %v", c.field, err, badFields(err))
		}
	}
	if n := r.count(t, `SELECT count(*) FROM club_project`); n != 0 {
		t.Errorf("%d rows stored", n)
	}
}
