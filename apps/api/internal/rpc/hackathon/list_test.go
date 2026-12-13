// ports: packages/api/src/.internal-tests/query-semantics.db.test.ts (hackathon.list), hot-path-round-trips.db.test.ts (hackathon.list), derived-counts.db.test.ts (hackathon.getById and hackathon.list), hackathon-admin-edge.test.ts (Publishing), hackathon-flow.test.ts (9. Portal links resolve), routers.test.ts (public listing)
package hackathon_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

// editions are six editions of one test, named for what makes them differ.
type editions struct {
	*rig
	ids map[string]string
}

func newEditions(t *testing.T) *editions {
	r := newRig(t)
	e := &editions{rig: r, ids: map[string]string{}}
	// startDate orders them; the filters are status, isPublic and "starts in the future".
	for _, ed := range []struct {
		key, status string
		public      bool
		from        time.Duration
	}{
		{"open", "open", true, 10 * day},
		{"draft", "draft", true, 5 * day},
		{"done", "completed", true, -30 * day},
		{"hidden", "open", false, 20 * day},
		{"announced", "announced", true, 40 * day},
		{"other", "open", true, 50 * day},
	} {
		e.ids[ed.key] = r.edition(ed.key, ed.status, ed.from)
		if !ed.public {
			r.exec(`UPDATE hackathon SET is_public = false WHERE id = $1`, e.ids[ed.key])
		}
	}
	// alice, bob and eve are approved, dan is checked in, carol is pending and frank waitlisted.
	for u, st := range map[string]string{"alice": "approved", "bob": "approved", "eve": "approved", "dan": "checked_in", "carol": "pending", "frank": "waitlisted"} {
		r.participant(e.ids["open"], r.user(u), st)
	}
	return e
}

func (e *editions) names(items []*queryv1.HackathonServiceHackathon) []string {
	var out []string
	for _, h := range items {
		out = append(out, strings.TrimPrefix(h.Name, "HC "))
	}
	return out
}

func (e *editions) list(as string, req *queryv1.HackathonServiceListRequest) []*queryv1.HackathonServiceHackathon {
	e.t.Helper()
	return call(e.t, e.as(as).List, req).Items
}

func TestListShowsThePublicOnlyPublicEditionsThatAreNotStaffOnlyNewestStartFirst(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	if got := e.names(e.list("", &queryv1.HackathonServiceListRequest{})); !slices.Equal(got, []string{"other", "announced", "open", "done"}) {
		t.Errorf("got %v", got)
	}
}

func TestListShowsStaffEveryEditionIncludingHiddenAndDraft(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	admin := e.staff("admin", "admin")
	if got := e.names(e.list(admin, &queryv1.HackathonServiceListRequest{})); !slices.Equal(got, []string{"other", "announced", "hidden", "open", "draft", "done"}) {
		t.Errorf("got %v", got)
	}
}

func TestListFiltersByStatusForBothAudiences(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	admin := e.staff("admin", "admin")
	open, completed := proto.String("open"), proto.String("completed")
	for _, c := range []struct {
		as   string
		in   *queryv1.HackathonServiceListRequest
		want []string
	}{
		{"", &queryv1.HackathonServiceListRequest{Status: open}, []string{"other", "open"}},
		{admin, &queryv1.HackathonServiceListRequest{Status: open}, []string{"other", "hidden", "open"}},
		{"", &queryv1.HackathonServiceListRequest{Status: completed}, []string{"done"}},
	} {
		if got := e.names(e.list(c.as, c.in)); !slices.Equal(got, c.want) {
			t.Errorf("%v: got %v, want %v", c.in, got, c.want)
		}
	}
}

func TestListNeverShowsAStaffOnlyStatusToThePublicEvenWhenAskedForIt(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	admin := e.staff("admin", "admin")
	draft := proto.String("draft")
	if got := e.names(e.list("", &queryv1.HackathonServiceListRequest{Status: draft})); len(got) != 0 {
		t.Errorf("public: %v", got)
	}
	if got := e.names(e.list(e.user("plain"), &queryv1.HackathonServiceListRequest{Status: draft})); len(got) != 0 {
		t.Errorf("signed in: %v", got)
	}
	if got := e.names(e.list(admin, &queryv1.HackathonServiceListRequest{Status: draft})); !slices.Equal(got, []string{"draft"}) {
		t.Errorf("staff: %v", got)
	}
}

func TestListUpcomingDropsEditionsThatAlreadyStarted(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	admin := e.staff("admin", "admin")
	up := proto.Bool(true)
	if got := e.names(e.list("", &queryv1.HackathonServiceListRequest{Upcoming: up})); !slices.Equal(got, []string{"other", "announced", "open"}) {
		t.Errorf("public: %v", got)
	}
	if got := e.names(e.list(admin, &queryv1.HackathonServiceListRequest{Upcoming: up})); !slices.Equal(got, []string{"other", "announced", "hidden", "open", "draft"}) {
		t.Errorf("staff: %v", got)
	}
	if got := e.names(e.list("", &queryv1.HackathonServiceListRequest{Upcoming: up, Status: proto.String("completed")})); len(got) != 0 {
		t.Errorf("completed and upcoming: %v", got)
	}
}

func TestListCountsOnlyApprovedAndCheckedInParticipantsAsSeatsOnTheSamePage(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	items := e.list("", &queryv1.HackathonServiceListRequest{})
	seats := map[string]int32{}
	for _, h := range items {
		seats[strings.TrimPrefix(h.Name, "HC ")] = h.CurrentParticipants
	}
	// alice, bob, eve approved, dan checked in; carol pending, frank waitlisted.
	if seats["open"] != 4 || seats["announced"] != 0 {
		t.Errorf("seats %v", seats)
	}
	if items[0].StartDate == nil || items[0].StartDate.AsTime().IsZero() {
		t.Errorf("no start date: %v", items[0])
	}
}

func TestListPagesWithoutSplittingEditionsThatShareAStart(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	start := time.Now().Add(500 * day).Truncate(time.Millisecond)
	var ids []string
	for _, k := range []string{"a", "b"} {
		ids = append(ids, r.id(`INSERT INTO hackathon (name, start_date, end_date, status) VALUES ($1, $2, $3, 'open') RETURNING id`, "HC tie "+k, start, start.Add(day)))
	}
	// a has one seat, b has two.
	r.participant(ids[0], r.user("captain"), "approved")
	r.participant(ids[1], r.user("captain2"), "approved")
	r.participant(ids[1], r.user("mate"), "approved")
	want := map[string]int32{ids[0]: 1, ids[1]: 2}
	var seen []string
	for _, offset := range []int32{0, 1} {
		items := call(t, r.as("").List, &queryv1.HackathonServiceListRequest{Limit: proto.Int32(1), Offset: proto.Int32(offset)}).Items
		if len(items) != 1 || items[0].CurrentParticipants != want[items[0].Id] {
			t.Fatalf("offset %d: %v", offset, items)
		}
		seen = append(seen, items[0].Id)
	}
	if seen[0] == seen[1] {
		t.Errorf("the pages overlap: %v", seen)
	}
}

func TestListRefusesALimitOutsideOneToAHundred(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, n := range []int32{0, 101} {
		_, err := r.as("").List(t.Context(), connect.NewRequest(&queryv1.HackathonServiceListRequest{Limit: proto.Int32(n)}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("limit %d: %v", n, err)
		}
	}
}

func TestListReadsTheRoleTheListAndTheSeatCountsInOneRoundTrip(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	loner := e.user("loner")
	items := call(t, e.counted(loner).List, &queryv1.HackathonServiceListRequest{}).Items
	if n := e.trips(); n != 1 {
		t.Errorf("%d round trips", n)
	}
	for _, h := range items {
		if h.Name == "HC open" && h.CurrentParticipants != 4 {
			t.Errorf("seats %d", h.CurrentParticipants)
		}
	}
}

func TestListHidesADraftFromANonAdminAndShowsItToAnAdmin(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	pub := e.list(e.user("loner"), &queryv1.HackathonServiceListRequest{})
	adm := e.list(e.staff("admin", "admin"), &queryv1.HackathonServiceListRequest{})
	has := func(items []*queryv1.HackathonServiceHackathon, id string) bool {
		return slices.ContainsFunc(items, func(h *queryv1.HackathonServiceHackathon) bool { return h.Id == id })
	}
	if !has(pub, e.ids["open"]) || has(pub, e.ids["draft"]) || !has(adm, e.ids["open"]) || !has(adm, e.ids["draft"]) {
		t.Errorf("public %v, staff %v", e.names(pub), e.names(adm))
	}
}

// The list is kept for a few seconds under a key per viewer, so one staff read
// does not warm what the public is served.
func TestListKeepsAStaffListingApartFromThePublicOne(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	admin := e.staff("admin", "admin")
	e.list(admin, &queryv1.HackathonServiceListRequest{})
	if got := e.names(e.list("", &queryv1.HackathonServiceListRequest{})); slices.Contains(got, "draft") || slices.Contains(got, "hidden") {
		t.Errorf("public list after a staff one: %v", got)
	}
}

func TestListAllIsEveryEditionWithItsSeatsForStaff(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	items := call(t, e.as(e.staff("admin", "admin")).ListAll, &queryv1.HackathonServiceListAllRequest{}).Items
	if got := e.names(items); !slices.Equal(got, []string{"other", "announced", "hidden", "open", "draft", "done"}) {
		t.Errorf("got %v", got)
	}
	if items[3].CurrentParticipants != 4 {
		t.Errorf("seats %d", items[3].CurrentParticipants)
	}
}

func TestGetByIdReturnsTheSeatsHeldByRows(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	if got := call(t, e.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: e.ids["open"]}); got.CurrentParticipants != 4 || got.Name != "HC open" {
		t.Errorf("got %v", got)
	}
}

// A deleted account cascades its registration away, which is the drift that
// stored counters had. The count follows the rows.
func TestADeletedUsersRowsLeaveTheSeatCountWithNothingToMaintain(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	e.exec(`DELETE FROM "user" WHERE id = 'hc-alice'`)
	if got := call(t, e.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: e.ids["open"]}); got.CurrentParticipants != 3 {
		t.Errorf("by id: %d", got.CurrentParticipants)
	}
	for _, h := range e.list("", &queryv1.HackathonServiceListRequest{}) {
		if h.Name == "HC open" && h.CurrentParticipants != 3 {
			t.Errorf("in the list: %d", h.CurrentParticipants)
		}
	}
}

func TestGetByIdDoesNotServeADraftToAnAnonymousBrowser(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	refused(t, "anonymous", e.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: e.ids["draft"]}, connect.CodeNotFound, "Hackathon not found")
	refused(t, "signed in", e.as(e.user("plain")).GetById, &queryv1.HackathonServiceGetByIdRequest{Id: e.ids["draft"]}, connect.CodeNotFound, "Hackathon not found")
	// By name too, which is how a guess would go.
	refused(t, "by name", e.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: "HC draft"}, connect.CodeNotFound, "Hackathon not found")
}

// An edition that is only not public is invite-only: its participants still open the link.
func TestGetByIdStillServesAnEditionThatIsNotPublic(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	if got := call(t, e.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: e.ids["hidden"]}); got.Id != e.ids["hidden"] {
		t.Errorf("got %v", got)
	}
}

// The entry is shared, so visibility is enforced on the way out: one staff
// lookup must not warm it and serve the unannounced edition to everybody.
func TestGetByIdDoesNotLetAStaffLookupWarmADraftForThePublic(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	req := &queryv1.HackathonServiceGetByIdRequest{Id: e.ids["draft"]}
	if got := call(t, e.as(e.staff("admin", "admin")).GetById, req); got.Status != "draft" {
		t.Fatalf("staff: %v", got)
	}
	refused(t, "after staff", e.as("").GetById, req, connect.CodeNotFound, "Hackathon not found")
}

func TestGetByIdKeepsAnEditionForAFewSecondsAndAWriteEvictsIt(t *testing.T) {
	t.Parallel()
	e := newEditions(t)
	req := &queryv1.HackathonServiceGetByIdRequest{Id: e.ids["open"]}
	call(t, e.as("").GetById, req)
	e.exec(`UPDATE hackathon SET location = 'Elsewhere' WHERE id = $1`, e.ids["open"])
	if got := call(t, e.as("").GetById, req); got.Location != nil {
		t.Errorf("not kept: %v", got.Location)
	}
	e.cache.Delete("hackathon:" + e.ids["open"])
	if got := call(t, e.as("").GetById, req); got.GetLocation() != "Elsewhere" {
		t.Errorf("not evicted: %v", got.Location)
	}
}

// The portal links with the slug of the name, and old admin links carried the
// name percent-encoded.
func TestGetByIdResolvesAnEditionFromWhatThePortalLinksWith(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.id(`INSERT INTO hackathon (name, start_date, end_date, status) VALUES ('Hacklytics: Digital Bloom', now(), now() + interval '1 day', 'announced') RETURNING id`)
	for _, c := range []struct{ what, link string }{
		{"the slug", "hacklytics-digital-bloom"},
		{"the exact name", "Hacklytics: Digital Bloom"},
		{"a percent-encoded name", "Hacklytics%3A%20Digital%20Bloom"},
		{"a name encoded twice", "Hacklytics%253A%2520Digital%2520Bloom"},
		{"a slug in capitals", "HACKLYTICS-DIGITAL-BLOOM"},
	} {
		if got := call(t, r.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: c.link}); got.Id != id {
			t.Errorf("%s: got %v", c.what, got.Id)
		}
	}
	for _, link := range []string{"hacklytics-2019", "", "%E0%A4%A", "%FF"} {
		refused(t, link, r.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: link}, connect.CodeNotFound, "Hackathon not found")
	}
}

// An exact name is one key lookup, never a scan of every name.
func TestGetByIdAnswersAnExactNameWithoutScanning(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.id(`INSERT INTO hackathon (name, start_date, end_date, status) VALUES ('Hacklytics: Digital Bloom', now(), now() + interval '1 day', 'announced') RETURNING id`)
	got := call(t, r.counted("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: "Hacklytics: Digital Bloom"})
	if n := r.trips(); got.Name == "" || n != 1 {
		t.Errorf("%d round trips for %q", n, got.Name)
	}
}

// The name that looks like another edition's slug does not take it over: the
// exact name wins, then the slug.
func TestGetByIdPrefersTheExactNameToAnotherEditionsSlug(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	a := r.id(`INSERT INTO hackathon (name, start_date, end_date, status) VALUES ('hack-a', now(), now() + interval '1 day', 'open') RETURNING id`)
	r.id(`INSERT INTO hackathon (name, start_date, end_date, status) VALUES ('Hack A', now(), now() + interval '1 day', 'open') RETURNING id`)
	if got := call(t, r.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: "hack-a"}); got.Id != a {
		t.Errorf("got %v", got.Name)
	}
}
