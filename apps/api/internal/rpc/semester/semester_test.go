// ports: none, new in the Go backend
package semester_test

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/semester"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// fallNow and springNow are the instants the tests act at. current and next are
// the semesters around fallNow, where a rig's clock starts.
var (
	fallNow   = time.Date(2026, time.September, 10, 15, 0, 0, 0, time.UTC)
	springNow = time.Date(2027, time.March, 1, 15, 0, 0, 0, time.UTC)
	current   = membership.CurrentTerm(fallNow) // 2026-fall
	next      = membership.NextTerm(current)    // 2027-spring
)

// rig is the semester service behind the real mux, over a fresh database, with
// one officer.
type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
	// now is the service's clock.
	now time.Time
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "officer")
	rpctest.Admin(t, pool, "officer", "admin")
	r := &rig{pool: pool, now: fallNow}
	svc := semester.New(pool, audit.New(pool))
	svc.Now = func() time.Time { return r.now }
	r.srv = rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewSemesterServiceHandler(svc, opts...)
	})
	return r
}

func (r *rig) as(id string) queryv1connect.SemesterServiceClient {
	return queryv1connect.NewSemesterServiceClient(http.DefaultClient, r.srv.URL, rpctest.As(id))
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) workshop(t *testing.T, term string, week int, title string, published bool) {
	t.Helper()
	r.exec(t, `INSERT INTO bootcamp_workshop (term, week, title, is_published) VALUES ($1, $2, $3, $4)`, term, week, title, published)
}

// weeks is each workshop of term as "week title", in week order.
func (r *rig) weeks(t *testing.T, term string) []string {
	t.Helper()
	rows, err := r.pool.Query(t.Context(), `SELECT week || ' ' || title FROM bootcamp_workshop WHERE term = $1 ORDER BY week`, term)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (r *rig) get(t *testing.T, as string) *queryv1.SemesterServiceGetResponse {
	t.Helper()
	res, err := r.as(as).Get(t.Context(), connect.NewRequest(&queryv1.SemesterServiceGetRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func (r *rig) copyInto(t *testing.T, as, term string) (*queryv1.SemesterServiceCopyBootcampResponse, error) {
	t.Helper()
	res, err := r.as(as).CopyBootcamp(t.Context(), connect.NewRequest(&queryv1.SemesterServiceCopyBootcampRequest{Term: term}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestGetNamesTheRunningAndTheNextSemesterOfAnEmptyClub(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	got := r.get(t, "officer")
	for _, c := range []struct {
		term string
		got  *queryv1.SemesterServiceSemester
	}{{current, got.Current}, {next, got.Next}} {
		s := c.got
		// The next one is a spring, which uses this fall's weeks.
		if s.Term != c.term || !s.StartsAt.AsTime().Equal(membership.TermStart(c.term)) || s.MaterialTerm != current || s.Workshops != 0 || s.WorkshopsPublished != 0 || s.Recordings != 0 || s.SessionsDated != 0 || s.CopyFrom != nil {
			t.Errorf("%s: %v", c.term, s)
		}
	}
}

func TestGetCountsWhatEachSemesterHas(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.workshop(t, "1999-fall", 1, "Old", true)
	r.workshop(t, current, 1, "Python", true)
	r.workshop(t, current, 2, "Draft", false)
	// Only a published week's recording counts.
	r.exec(t, `UPDATE bootcamp_workshop SET recording_url = 'https://example.com/v' WHERE term = $1`, current)
	// Neither a cleared date, which leaves the session no week, nor the session of
	// a week since deleted counts.
	r.exec(t, `INSERT INTO event (title, event_date, qr_code, created_by_id, bootcamp_week, bootcamp_term) VALUES
		('Python', now(), 'q1', 'officer', 1, $1), ('Cleared', now(), 'q2', 'officer', NULL, $1),
		('Deleted week', now(), 'q3', 'officer', 3, $1)`, current)

	// A fall counts itself, a spring the fall before it.
	counts := func(what, term string, s *queryv1.SemesterServiceSemester) {
		t.Helper()
		if s.Term != term || s.MaterialTerm != current || s.Workshops != 2 || s.WorkshopsPublished != 1 || s.Recordings != 1 || s.SessionsDated != 1 {
			t.Errorf("%s: %v", what, s)
		}
	}
	got := r.get(t, "officer")
	counts("running fall", current, got.Current)
	counts("coming spring", next, got.Next)
	if got.Current.GetCopyFrom() != "1999-fall" || got.Next.CopyFrom != nil {
		t.Errorf("copy from %q and %q", got.Current.GetCopyFrom(), got.Next.GetCopyFrom())
	}

	r.now = springNow
	got = r.get(t, "officer")
	counts("running spring", next, got.Current)
	if got.Current.CopyFrom != nil {
		t.Errorf("a spring copies from %q", got.Current.GetCopyFrom())
	}
	if s := got.Next; s.Term != "2027-fall" || s.MaterialTerm != "2027-fall" || s.Workshops != 0 || s.WorkshopsPublished != 0 || s.Recordings != 0 || s.SessionsDated != 0 || s.GetCopyFrom() != current {
		t.Errorf("coming fall: %v", s)
	}
}

func TestCopyBootcampCopiesWeeksAndTitlesAsDraftsFromTheNewestEarlierSemester(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.workshop(t, "1998-fall", 1, "Oldest", true)
	// Fall is newer than spring of the same year, though it sorts before it.
	r.workshop(t, "1999-spring", 1, "Spring", true)
	r.workshop(t, "1999-fall", 1, "Python", true)
	r.workshop(t, "1999-fall", 2, "Pandas", false)
	r.exec(t, `UPDATE bootcamp_workshop SET recording_url = 'https://example.com/v', materials_key = 'k', materials_file_name = 'a.zip', materials_size_bytes = 1
		WHERE term = '1999-fall'`)
	// From a spring, the next semester is a fall.
	r.now = springNow
	next := "2027-fall"

	got, err := r.copyInto(t, "officer", next)
	if err != nil || got.Copied != 2 || got.FromTerm != "1999-fall" {
		t.Fatalf("copy: %v, %v", got, err)
	}
	if weeks := r.weeks(t, next); !slices.Equal(weeks, []string{"1 Python", "2 Pandas"}) {
		t.Errorf("weeks %v", weeks)
	}
	var drafts int
	err = r.pool.QueryRow(t.Context(), `SELECT count(*) FROM bootcamp_workshop WHERE term = $1 AND NOT is_published
		AND recording_url IS NULL AND materials_key IS NULL AND materials_file_name IS NULL AND materials_size_bytes IS NULL
		AND solution_key IS NULL`, next).Scan(&drafts)
	if err != nil || drafts != 2 {
		t.Errorf("drafts with nothing attached: %d, %v", drafts, err)
	}

	var actor, resource, severity, from, copied string
	err = r.pool.QueryRow(t.Context(), `SELECT user_id, resource_id, severity::text, metadata->>'from', metadata->>'copied'
		FROM audit_logs WHERE action = 'semester.copyBootcamp'`).Scan(&actor, &resource, &severity, &from, &copied)
	if err != nil || actor != "officer" || resource != next || severity != "info" || from != "1999-fall" || copied != "2" {
		t.Errorf("audit: %q %q %q %q %q, %v", actor, resource, severity, from, copied, err)
	}
}

func TestCopyBootcampKeepsTheWeeksThereAlreadyAndIsSafeToRepeat(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.workshop(t, "1999-fall", 1, "Python", true)
	r.workshop(t, "1999-fall", 2, "Pandas", true)
	r.workshop(t, current, 1, "Mine", true)

	got, err := r.copyInto(t, "officer", current)
	if err != nil || got.Copied != 1 {
		t.Fatalf("copy: %v, %v", got, err)
	}
	again, err := r.copyInto(t, "officer", current)
	if err != nil || again.Copied != 0 || again.FromTerm != "1999-fall" {
		t.Fatalf("repeat: %v, %v", again, err)
	}
	if weeks := r.weeks(t, current); !slices.Equal(weeks, []string{"1 Mine", "2 Pandas"}) {
		t.Errorf("weeks %v", weeks)
	}
}

func TestCopyBootcampRefusesWithNothingEarlierOrAnotherSemester(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	// Its own weeks and a later semester's are not earlier.
	r.workshop(t, current, 1, "Python", true)
	r.workshop(t, next, 1, "Python", false)

	_, err := r.copyInto(t, "officer", current)
	rpctest.Refused(t, "no source", err, connect.CodeFailedPrecondition, "No earlier bootcamp to copy.")
	for _, term := range []string{"1999-fall", membership.NextTerm(next)} {
		_, err = r.copyInto(t, "officer", term)
		rpctest.Refused(t, term, err, connect.CodeInvalidArgument, "Only the running or the next semester can be copied into.")
	}
	if _, err = r.copyInto(t, "officer", "next spring"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("not a term: %v", err)
	}
}

// A spring is the recordings of the fall before, so there is nothing to copy
// into one, whether it is coming or running.
func TestCopyBootcampRefusesASpring(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.workshop(t, "1999-fall", 1, "Python", true)

	for _, now := range []time.Time{fallNow, springNow} {
		r.now = now
		_, err := r.copyInto(t, "officer", "2027-spring")
		rpctest.Refused(t, now.String(), err, connect.CodeFailedPrecondition, "Spring uses the recordings of Fall 2026. Add the week there.")
	}
	if weeks := r.weeks(t, "2027-spring"); len(weeks) != 0 {
		t.Errorf("weeks %v", weeks)
	}
}

func TestSemesterIsForStaffAndABugTesterOnlyReads(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.workshop(t, "1999-fall", 1, "Python", true)
	rpctest.User(t, r.pool, "member")
	rpctest.User(t, r.pool, "tester")
	rpctest.Admin(t, r.pool, "tester", "bug_tester")

	_, err := r.as("member").Get(t.Context(), connect.NewRequest(&queryv1.SemesterServiceGetRequest{}))
	rpctest.Refused(t, "member reads", err, connect.CodePermissionDenied, "Admin access required")
	_, err = r.copyInto(t, "member", next)
	rpctest.Refused(t, "member copies", err, connect.CodePermissionDenied, "Admin access required")

	r.get(t, "tester")
	_, err = r.copyInto(t, "tester", next)
	rpctest.Refused(t, "bug tester copies", err, connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
	if weeks := r.weeks(t, next); len(weeks) != 0 {
		t.Errorf("weeks %v", weeks)
	}
}
