// ports: none, new in the Go backend
package bootcamp_test

import (
	"fmt"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

// week inserts a workshop of term with both files and a recording, and returns
// its id.
func (r *rig) week(t *testing.T, term string, week int, published bool) string {
	t.Helper()
	id := r.workshop(t, term, week, fmt.Sprintf("Week %d", week), published)
	r.exec(t, `UPDATE bootcamp_workshop SET materials_key = 'bootcamp/' || id || '/materials.zip', materials_file_name = 'm.zip', materials_size_bytes = 1,
		solution_key = 'bootcamp/' || id || '/solution.zip', solution_file_name = 's.zip', solution_size_bytes = 2, recording_url = 'https://example.com/r' WHERE id = $1`, id)
	return id
}

// Each message is compared whole, so a field a closed week must not carry fails
// the test however it got there.
func TestSpringOpensTheWeeksOfTheFallBeforeOneAtATime(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.member(t, "sam", "Sam", "Spring", new("2027-spring"))
	for _, week := range []int{1, 2, 11, 30} {
		r.week(t, "2026-fall", week, true)
		r.session(t, "2026-fall", week, "Session", instant(t, "2026-09-21T18:00:00-04:00"))
	}
	r.week(t, "2026-fall", 3, false)
	full := adminWorkshops(t, r, "admin_user", new("2026-fall"))
	full = slices.DeleteFunc(full, func(w *queryv1.BootcampServiceWorkshop) bool { return !w.IsPublished })
	opens := map[int32]string{
		1: "2027-01-05T00:00:00-05:00", 2: "2027-01-12T00:00:00-05:00",
		11: "2027-03-16T00:00:00-04:00", 30: "2027-07-27T00:00:00-04:00",
	}

	for _, c := range []struct {
		now  string
		open []int32
	}{
		{"2027-01-04T23:59:59-05:00", nil},
		{"2027-01-05T00:00:00-05:00", []int32{1}},
		{"2027-01-11T23:59:59-05:00", []int32{1}},
		{"2027-01-12T00:00:00-05:00", []int32{1, 2}},
		// The clocks have changed, and week 11 still opens at midnight.
		{"2027-03-15T23:59:59-04:00", []int32{1, 2}},
		{"2027-03-16T00:00:00-04:00", []int32{1, 2, 11}},
		{"2027-07-26T23:59:59-04:00", []int32{1, 2, 11}},
		{"2027-07-27T00:00:00-04:00", []int32{1, 2, 11, 30}},
		// Weeks stay open.
		{"2028-03-01T00:00:00-05:00", []int32{1, 2, 11, 30}},
	} {
		r.svc.Now = clock(t, c.now)
		got := workshops(t, r, "sam")
		if len(got) != len(full) {
			t.Fatalf("%s: %d weeks, want %d: %v", c.now, len(got), len(full), got)
		}
		for i, fall := range full {
			want := &queryv1.BootcampServiceWorkshop{Id: fall.Id, Term: fall.Term, Week: fall.Week, Title: fall.Title}
			if slices.Contains(c.open, fall.Week) {
				want = proto.CloneOf(fall)
				want.EventDate, want.Location = nil, nil
			}
			want.OpensAt = timestamppb.New(instant(t, opens[fall.Week]))
			if !proto.Equal(got[i], want) {
				t.Errorf("%s week %d:\ngot  %v\nwant %v", c.now, fall.Week, got[i], want)
			}
		}
	}
}

func TestAFallCohortInSpringStillHasItsOwnWeeksAsTheyWere(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.svc.Now = clock(t, midSpring)
	r.admin(t, "admin_user", "admin")
	r.member(t, "fiona", "Fiona", "Fall", new("2026-fall"))
	r.week(t, "2026-fall", 30, true)
	r.session(t, "2026-fall", 30, "Session", instant(t, "2026-09-21T18:00:00-04:00"))

	got := workshops(t, r, "fiona")
	want := adminWorkshops(t, r, "admin_user", new("2026-fall"))
	if len(got) != 1 || !proto.Equal(got[0], want[0]) || got[0].OpensAt != nil || got[0].EventDate == nil || got[0].GetRecordingUrl() == "" {
		t.Errorf("got %v, want %v", got, want)
	}
}

// A spring sees its own rows, filed in an earlier year, and the fall just before
// it. No other cohort's.
func TestEachSpringSeesOnlyTheFallJustBeforeItAndItsOwnRows(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.svc.Now = clock(t, "2028-07-01T00:00:00-04:00")
	old := r.week(t, "2026-spring", 1, true)
	r.session(t, "2026-spring", 1, "Session", instant(t, "2026-02-02T18:00:00-05:00"))
	fall2025 := r.week(t, "2025-fall", 1, true)
	fall2026 := r.week(t, "2026-fall", 1, true)
	for _, c := range []struct {
		term string
		want []string
	}{
		{"2025-fall", []string{fall2025}},
		{"2026-spring", []string{old, fall2025}},
		{"2027-spring", []string{fall2026}},
		{"2028-spring", nil},
	} {
		r.member(t, c.term, "Some", "Body", new(c.term))
		var got []string
		for _, w := range workshops(t, r, c.term) {
			got = append(got, w.Id)
			// Its own rows are as they always were.
			if w.Id == old && (w.OpensAt != nil || w.GetLocation() != "Klaus 1443" || w.GetRecordingUrl() == "") {
				t.Errorf("%s own row: %v", c.term, w)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.term, got, c.want)
		}
	}
}

func TestASpringFileDownloadsOnlyOnceItsWeekOpens(t *testing.T) {
	t.Parallel()
	f := newFilesRig(t)
	week2 := f.week(t, "2026-fall", 2, true)
	draft := f.week(t, "2026-fall", 1, false)
	old := f.week(t, "2026-spring", 1, true)
	for _, id := range []string{week2, draft, old} {
		f.bucket.objects[key(id, "materials")] = []byte(zipHead)
	}
	for user, term := range map[string]string{
		"sam": "2027-spring", "fiona": "2026-fall", "earlier": "2025-fall",
		"lastspring": "2026-spring", "nextspring": "2028-spring",
	} {
		f.member(t, user, "Some", "Body", &term)
		f.exec(t, `INSERT INTO session ("sessionToken", "userId", expires) VALUES ($1, $2, now() + interval '1 hour')`, "token-"+user, user)
	}

	f.files.Now = clock(t, "2027-01-11T23:59:59-05:00")
	is(t, "a second before", f.download(t, "sam", week2, "materials"), 404, "Not found")
	// The fall cohort waits for nothing.
	is(t, "fall cohort", f.download(t, "fiona", week2, "materials"), 200, zipHead)

	f.files.Now = clock(t, "2027-01-12T00:00:00-05:00")
	is(t, "as it opens", f.download(t, "sam", week2, "materials"), 200, zipHead)
	is(t, "unpublished", f.download(t, "sam", draft, "materials"), 404, "Not found")
	for _, user := range []string{"earlier", "lastspring", "nextspring"} {
		is(t, user, f.download(t, user, week2, "materials"), 404, "Not found")
	}
	is(t, "an old spring's own row", f.download(t, "lastspring", old, "materials"), 200, zipHead)
	is(t, "another spring's row", f.download(t, "sam", old, "materials"), 404, "Not found")
}

func TestSetEnrolledRefusesSpringToWhoeverHasTheWholeFall(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.svc.Now = clock(t, midSpring)
	r.member(t, "fiona", "Fiona", "Fall", new("2026-fall"))
	r.member(t, "earlier", "Earl", "Earlier", new("2025-fall"))
	term := func(user string) (got string) {
		t.Helper()
		if err := r.pool.QueryRow(t.Context(), `SELECT bootcamp_term FROM member WHERE user_id = $1`, user).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	_, err := setEnrolled(t, r, "fiona", true)
	rpctest.Refused(t, "fall just before", err, connect.CodeFailedPrecondition, "You already have every Fall 2026 week.")
	// Nor is anything taken off.
	if res, err := setEnrolled(t, r, "fiona", false); err != nil || res.Enrolled {
		t.Errorf("removing: %v, %v", res, err)
	}
	if got := term("fiona"); got != "2026-fall" {
		t.Errorf("fiona holds %s", got)
	}
	if res, err := setEnrolled(t, r, "earlier", true); err != nil || res.Term != "2027-spring" || term("earlier") != "2027-spring" {
		t.Errorf("an older fall: %v, %v", res, err)
	}
}

func TestCreateWorkshopRefusesASpringThatIsRunningOrComing(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.admin(t, "admin_user", "admin")
	r.workshop(t, "2026-spring", 1, "An earlier year's", true)
	create := func(term *string) error {
		_, err := r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 2, Title: "Python", Term: term}))
		return err
	}

	for _, c := range []struct {
		name, now string
		term      *string
	}{
		{"coming", midFall, new("2027-spring")},
		{"running", midSpring, new("2027-spring")},
		{"running, by default", midSpring, nil},
	} {
		r.svc.Now = clock(t, c.now)
		rpctest.Refused(t, c.name, create(c.term), connect.CodeFailedPrecondition, "Spring uses the recordings of Fall 2026. Add the week there.")
	}
	var n int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM bootcamp_workshop`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d rows, %v", n, err)
	}
	// A spring from an earlier year can still be corrected.
	if err := create(new("2026-spring")); err != nil {
		t.Errorf("an earlier spring: %v", err)
	}
}

// A fall nothing was ever filed under can still be given its weeks while spring
// replays it.
func TestStaffCanFillAnEmptyFallWhileSpringReplaysIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.svc.Now = clock(t, midSpring)
	r.admin(t, "admin_user", "admin")

	got, err := attendance(t, r, "admin_user", nil)
	if err != nil || !slices.Equal(got.Terms, []string{"2027-fall", "2027-spring", "2026-fall"}) {
		t.Errorf("terms: %v, %v", got.GetTerms(), err)
	}
	if _, err := r.as("admin_user").CreateWorkshop(t.Context(), connect.NewRequest(&queryv1.BootcampServiceCreateWorkshopRequest{Week: 1, Title: "Python", Term: new("2026-fall")})); err != nil {
		t.Errorf("create: %v", err)
	}
}
