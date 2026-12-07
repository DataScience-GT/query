// ports: packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Hackathon bans: a banned hacker's event code check-in; the check-in rules, code check-ins and the flags they leave)
package points_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

const (
	minute  = time.Minute
	banned  = "You can't take part in Hacklytics events. If you think this is a mistake, email hello@hacklytics.io."
	badCode = "Event codes are 6 letters and numbers. Check the code on the screen and try again."
)

func (r *rig) summary(userID string) (*queryv1.PointsServiceMySummaryResponse, error) {
	res, err := r.as(userID).MySummary(r.t.Context(), connect.NewRequest(&queryv1.PointsServiceMySummaryRequest{HackathonId: r.hackathon}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestMyReadsAreForRegisteredAndAcceptedHackersOnly(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	stranger := r.user("stranger")
	pending, _ := r.hacker("pending", "pending")
	rejected, _ := r.hacker("rejected", "rejected")
	call := func(c queryv1connect.PointsServiceClient) map[string]error {
		ctx, h := t.Context(), r.hackathon
		_, summary := c.MySummary(ctx, connect.NewRequest(&queryv1.PointsServiceMySummaryRequest{HackathonId: h}))
		_, board := c.MyLeaderboard(ctx, connect.NewRequest(&queryv1.PointsServiceMyLeaderboardRequest{HackathonId: h}))
		_, store := c.MyStore(ctx, connect.NewRequest(&queryv1.PointsServiceMyStoreRequest{HackathonId: h}))
		return map[string]error{"summary": summary, "leaderboard": board, "store": store}
	}

	for name, err := range call(r.as(stranger)) {
		rpctest.Refused(t, "stranger "+name, err, connect.CodeNotFound, "You are not registered for this hackathon.")
	}
	for _, id := range []string{pending, rejected} {
		for name, err := range call(r.as(id)) {
			rpctest.Refused(t, id+" "+name, err, connect.CodePermissionDenied, "Points open once your registration is accepted.")
		}
	}
	// And nobody reads points without signing in.
	_, err := r.as("").MySummary(t.Context(), connect.NewRequest(&queryv1.PointsServiceMySummaryRequest{HackathonId: r.hackathon}))
	rpctest.Refused(t, "anonymous", err, connect.CodeUnauthenticated, "Not authenticated")
}

func TestSummaryIsTheBalanceAndEveryRowBehindItWithoutStaffNames(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	at := time.Now().Add(-3 * hour)
	fireside := s.event("Full Sail Fireside", "sponsor_session", at, 10, "")
	s.attend(fireside, s.buyerPID, 10, "scan", at)
	// A check-in from before points existed has no award, and is worth 0.
	old := s.event("Old Workshop", "workshop", at.Add(-5*hour), 0, "")
	s.exec(`INSERT INTO hackathon_event_attendee (event_id, participant_id, checked_in_at) VALUES ($1, $2, $3)`, old, s.buyerPID, at.Add(-5*hour))
	s.exec(`INSERT INTO hackathon_point_adjustment (hackathon_id, participant_id, delta, reason, actor_id) VALUES ($1, $2, -5, 'late to a shift', $3)`, s.hackathon, s.buyerPID, s.scanner)
	sale := s.sale()
	if _, err := s.purchase(sale); err != nil {
		t.Fatal(err)
	}
	if _, err := s.as(s.scanner).StoreVoidPurchase(t.Context(), connect.NewRequest(&queryv1.PointsServiceStoreVoidPurchaseRequest{HackathonId: s.hackathon, PurchaseId: sale.PurchaseId, Reason: "secret staff reason"})); err != nil {
		t.Fatal(err)
	}

	m, err := s.summary(s.buyer)
	if err != nil {
		t.Fatal(err)
	}
	if !m.CheckedIn {
		t.Error("a checked-in hacker reads as checked in")
	}
	wantBalance(t, m.Balance, earned+10-5, 0, earned+10-5)
	if len(m.Events) != 2 || m.Events[0].EventName != "Full Sail Fireside" || m.Events[0].Points != 10 || m.Events[0].GetMethod() != "scan" ||
		m.Events[1].EventName != "Old Workshop" || m.Events[1].Points != 0 || m.Events[1].Method != nil {
		t.Errorf("events = %v", m.Events)
	}
	if len(m.Adjustments) != 2 || len(m.Purchases) != 1 || m.Purchases[0].VoidedAt == nil || m.Purchases[0].Total != price {
		t.Errorf("adjustments = %v, purchases = %v", m.Adjustments, m.Purchases)
	}
	if text := m.String(); strings.Contains(text, "secret staff reason") || strings.Contains(text, s.scanner) {
		t.Errorf("staff names or void reasons reached the hacker: %s", text)
	}

	// Arrived but not yet checked in: accepted, and says so.
	approved, err := s.summary(s.late)
	if err != nil || approved.CheckedIn {
		t.Errorf("approved = %v, %v", approved, err)
	}
}

func TestMyLeaderboardShowsFirstNameAndInitialAndWhereTheCallerStands(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	var users, pids []string
	for i, points := range []int{70, 90, 70, 10} {
		u, pid := r.hacker(fmt.Sprintf("p%d", i), "checked_in")
		r.exec(`UPDATE hackathon_participant SET first_name = $2, last_name = $3 WHERE id = $1`, pid, fmt.Sprintf("First%d", i), fmt.Sprintf("Last%d", i))
		r.grant(pid, points)
		users, pids = append(users, u), append(pids, pid)
	}
	away, _ := r.hacker("away", "approved")
	board := func(userID string, limit *int32) *queryv1.PointsServiceMyLeaderboardResponse {
		res, err := r.as(userID).MyLeaderboard(t.Context(), connect.NewRequest(&queryv1.PointsServiceMyLeaderboardRequest{HackathonId: r.hackathon, Limit: limit}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}

	m := board(users[2], nil)
	type entry struct {
		rank   int32
		name   string
		earned int32
		me     bool
	}
	var got []entry
	for _, e := range m.Entries {
		got = append(got, entry{e.Rank, e.Name, e.Earned, e.IsMe})
	}
	want := []entry{{1, "First1 L.", 90, false}, {2, "First0 L.", 70, false}, {2, "First2 L.", 70, true}, {4, "First3 L.", 10, false}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("entries = %v, want %v", got, want)
	}
	if m.Ranked != 4 || m.Me == nil || m.Me.Rank != 2 || m.Me.Earned != 70 {
		t.Errorf("ranked %d, me %v", m.Ranked, m.Me)
	}
	if text := m.String(); strings.Contains(text, pids[0]) || strings.Contains(text, "Last0") {
		t.Errorf("other hackers' ids or surnames reached the board: %s", text)
	}

	if top := board(users[3], ptr(int32(1))); len(top.Entries) != 1 || top.Entries[0].Name != "First1 L." || top.Me.Rank != 4 || top.Ranked != 4 {
		t.Errorf("limited = %v", top)
	}
	// Only arrivals are ranked, so somebody not yet checked in has no place.
	if away := board(away, nil); away.Me != nil || away.Ranked != 4 {
		t.Errorf("not yet arrived = %v", away)
	}
}

func TestMyStoreShowsTheCatalogOnlyToCheckedInHackersOnceItIsRevealed(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	counted := s.item
	uncounted := s.rig.item("Poster", 500, -1)
	s.exec(`UPDATE hackathon_store_item SET display_order = 1 WHERE id = $1`, uncounted)
	gone := s.rig.item("Gone", 5, 0)
	archived := s.rig.item("Archived", 5, 3)
	s.exec(`UPDATE hackathon_store_item SET archived = true WHERE id = $1`, archived)
	s.exec(`UPDATE hackathon SET store_open = true, store_location = 'Table 4' WHERE id = $1`, s.hackathon)
	store := func(userID string) *queryv1.PointsServiceMyStoreResponse {
		res, err := s.as(userID).MyStore(t.Context(), connect.NewRequest(&queryv1.PointsServiceMyStoreRequest{HackathonId: s.hackathon}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}

	// Hidden: the status and the pickup, never the catalog.
	if m := store(s.buyer); m.CatalogVisible || !m.Open || m.GetLocation() != "Table 4" || !m.CheckedIn || m.Available != nil || len(m.Items) != 0 {
		t.Errorf("hidden catalog = %v", m)
	}
	s.exec(`UPDATE hackathon SET store_catalog_visible = true WHERE id = $1`, s.hackathon)
	// Revealed, but not for somebody who has not arrived.
	if m := store(s.late); !m.CatalogVisible || m.CheckedIn || m.Available != nil || len(m.Items) != 0 {
		t.Errorf("not arrived = %v", m)
	}

	m := store(s.buyer)
	if m.GetAvailable() != earned || len(m.Items) != 3 {
		t.Fatalf("catalog = %v", m)
	}
	byName := map[string]*queryv1.PointsServiceMyStoreItem{}
	for _, i := range m.Items {
		byName[i.Name] = i
	}
	if i := byName["Sticker"]; i.Id != counted || i.GetStock() != stocked || i.SoldOut || i.PointsShort != 0 || i.Price != price {
		t.Errorf("sticker = %v", i)
	}
	if i := byName["Poster"]; i.Stock != nil || i.SoldOut || i.PointsShort != 400 {
		t.Errorf("poster = %v", i)
	}
	if i := byName["Gone"]; i.Id != gone || !i.SoldOut {
		t.Errorf("gone = %v", i)
	}
	if byName["Archived"] != nil {
		t.Error("an archived item is in the catalog")
	}
	// Ordered as the table has them: display order, then name.
	if m.Items[0].Name != "Gone" || m.Items[2].Name != "Poster" {
		t.Errorf("order = %s, %s, %s", m.Items[0].Name, m.Items[1].Name, m.Items[2].Name)
	}
}

// A code event of the rules tests: Full Sail Fireside is on now and takes the
// code ABC234, and the hacker is checked in.
type door struct {
	*rig
	hacker, pid string
	fireside    string
}

func newDoor(t *testing.T) *door {
	t.Helper()
	r := newRig(t)
	d := &door{rig: r}
	d.hacker, d.pid = r.hacker("ada", "checked_in")
	d.fireside = r.event("Full Sail Fireside", "sponsor_session", time.Now().Add(-30*minute), 10, "ABC234")
	return d
}

func (d *door) checkIn(code string) (*queryv1.PointsServiceMyCheckInResponse, error) {
	res, err := d.as(d.hacker).MyCheckIn(d.t.Context(), connect.NewRequest(&queryv1.PointsServiceMyCheckInRequest{HackathonId: d.hackathon, Code: code}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// bny is a workshop the hacker was in, from start for an hour, checked into agoMinutes ago.
func (d *door) bny(start time.Time, agoMinutes int) {
	d.t.Helper()
	id := d.event("BNY Workshop", "workshop", start, 10, "")
	d.attend(id, d.pid, 10, "scan", time.Now().Add(-time.Duration(agoMinutes)*minute))
}

func (d *door) attendance() int {
	return d.count(`SELECT count(*) FROM hackathon_event_attendee WHERE participant_id = $1 AND event_id = $2`, d.pid, d.fireside)
}

func (d *door) flags() int { return d.count(`SELECT count(*) FROM hackathon_check_in_flag`) }

func TestCodeCheckInPaysTheEventsPointsOnceAndForgivesHowItWasTyped(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	d.cache.Set("hackathon:"+d.hackathon+":events", "schedule", time.Minute)
	d.cache.Set("hackathon:"+d.hackathon+":participants", "roster", time.Minute)

	res, err := d.checkIn(" abc-234 ")
	if err != nil || res.EventName != "Full Sail Fireside" || res.PointsAwarded != 10 {
		t.Fatalf("check-in = %v, %v", res, err)
	}
	var method, by string
	var awarded int
	if err := d.pool.QueryRow(t.Context(), `SELECT method, checked_in_by_id, points_awarded FROM hackathon_event_attendee WHERE participant_id = $1`, d.pid).Scan(&method, &by, &awarded); err != nil {
		t.Fatal(err)
	}
	if method != "code" || by != d.hacker || awarded != 10 {
		t.Errorf("row = %s, %s, %d", method, by, awarded)
	}
	m, err := d.summary(d.hacker)
	if err != nil {
		t.Fatal(err)
	}
	wantBalance(t, m.Balance, 10, 0, 10)
	// The public schedule shows how many people came; nothing else is evicted.
	if _, ok := cache.Get[string](d.cache, "hackathon:"+d.hackathon+":events"); ok {
		t.Error("the schedule still shows the old attendee count")
	}
	if _, ok := cache.Get[string](d.cache, "hackathon:"+d.hackathon+":participants"); !ok {
		t.Error("a check-in evicted the roster")
	}

	_, err = d.checkIn("ABC234")
	rpctest.Refused(t, "second scan", err, connect.CodeAlreadyExists, "You are already checked into Full Sail Fireside.")
	if d.attendance() != 1 || d.flags() != 0 {
		t.Errorf("%d attendance rows, %d flags", d.attendance(), d.flags())
	}
}

func TestCodeCheckInRefusesEachWayItCannotWork(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	other := d.event("Quiet Hour", "activity", time.Now().Add(-10*minute), 5, "")
	d.exec(`UPDATE hackathon_event SET check_in_code = 'QUEET2', self_check_in = false WHERE id = $1`, other)
	d.event("Keynote", "ceremony", time.Now().Add(time.Hour), 5, "SAAN22")
	d.event("Dinner", "meal", time.Now().Add(-3*hour), 5, "EVER22")

	for _, tc := range []struct {
		name, code string
		want       string
		status     connect.Code
	}{
		{"too short", "ABC", badCode, connect.CodeInvalidArgument},
		{"a letter outside the alphabet", "ABCDE0", badCode, connect.CodeInvalidArgument},
		{"no event", "ZZZZZZ", "No event here uses that code. Check the code on the screen and try again.", connect.CodeNotFound},
		{"self check-in off", "QUEET2", "Quiet Hour is not taking codes right now. Ask staff at the door to check you in.", connect.CodePermissionDenied},
		{"not open yet", "SAAN22", "Check-in for Keynote opens 15 minutes before it starts.", connect.CodePermissionDenied},
		{"ended", "EVER22", "Dinner has ended, so its code no longer works.", connect.CodePermissionDenied},
	} {
		_, err := d.checkIn(tc.code)
		rpctest.Refused(t, tc.name, err, tc.status, tc.want)
	}
	if n := d.count(`SELECT count(*) FROM hackathon_event_attendee`); n != 0 {
		t.Errorf("%d attendance rows after the refusals", n)
	}

	// A code for the next edition's event is not this one's.
	other2 := d.newHackathon()
	d.exec(`INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time, self_check_in, check_in_code) VALUES ($1, 'Elsewhere', 'workshop', 'x', now(), now() + interval '1 hour', true, 'EXSE22')`, other2)
	_, err := d.checkIn("EXSE22")
	rpctest.Refused(t, "another edition's code", err, connect.CodeNotFound, "No event here uses that code. Check the code on the screen and try again.")
}

func TestCodeCheckInAsksForTheRegistrationDeskBeforeItLooksUpACode(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	approved, _ := d.rig.hacker("approved", "approved")
	pending, _ := d.rig.hacker("pending", "pending")
	stranger := d.user("stranger")
	for _, tc := range []struct {
		who  string
		code connect.Code
		want string
	}{
		{approved, connect.CodePermissionDenied, "Check in at the registration desk first. Event codes work once you have arrived."},
		{pending, connect.CodePermissionDenied, "Only checked-in hackers can collect event points."},
		{stranger, connect.CodeNotFound, "You are not registered for this hackathon."},
	} {
		// The same refusal for a real code and one that does not exist, so nobody
		// who is not here can learn which codes are live.
		for _, code := range []string{"ABC234", "ZZZZZZ"} {
			_, err := d.as(tc.who).MyCheckIn(t.Context(), connect.NewRequest(&queryv1.PointsServiceMyCheckInRequest{HackathonId: d.hackathon, Code: code}))
			rpctest.Refused(t, tc.who+" "+code, err, tc.code, tc.want)
		}
	}
	if n := d.count(`SELECT count(*) FROM hackathon_event_attendee`); n != 0 {
		t.Errorf("%d attendance rows", n)
	}
}

func TestABannedHackerCannotCollectPointsWithACode(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	d.exec(`INSERT INTO hackathon_ban (email, reason) VALUES ($1, 'test')`, d.hacker+"@gatech.edu")
	// At the gate, before any lookup: even a code that does not exist answers the ban.
	for _, code := range []string{"ABC234", "nonsense"} {
		_, err := d.checkIn(code)
		rpctest.Refused(t, code, err, connect.CodePermissionDenied, banned)
	}
	if d.attendance() != 0 {
		t.Error("a banned hacker was paid")
	}
	// The reads stay open, as with the rest of the API.
	if _, err := d.summary(d.hacker); err != nil {
		t.Errorf("a banned hacker reading their points: %v", err)
	}
}

func TestCodeCheckInIsRefusedIntoAnEventThatOverlapsOneAlreadyAttended(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	bnyStart := time.Now().Add(-45 * minute)
	d.bny(bnyStart, 20)
	const refusal = "You're already checked into BNY Workshop, which runs at the same time as Full Sail Fireside. You can check into one event at a time."

	_, err := d.checkIn("ABC234")
	rpctest.Refused(t, "overlap", err, connect.CodePermissionDenied, refusal)
	if d.attendance() != 0 {
		t.Error("the refused check-in left attendance")
	}

	// The refusal is flagged for organisers, against the hacker, as a code check-in.
	if d.flags() != 1 {
		t.Fatalf("%d flags", d.flags())
	}
	var rule, method, by, participant string
	if err := d.pool.QueryRow(t.Context(), `SELECT rule, method, attempted_by_id, participant_id FROM hackathon_check_in_flag`).Scan(&rule, &method, &by, &participant); err != nil {
		t.Fatal(err)
	}
	if rule != "overlap" || method != "code" || by != d.hacker || participant != d.pid {
		t.Errorf("flag = %s %s %s %s", rule, method, by, participant)
	}

	// The same attempt again adds to the attempts, not to the rows.
	_, err = d.checkIn("ABC234")
	rpctest.Refused(t, "again", err, connect.CodePermissionDenied, refusal)
	if attempts := scan[int](d.rig, `SELECT attempts FROM hackathon_check_in_flag`); d.flags() != 1 || attempts != 2 {
		t.Errorf("%d flags, %d attempts", d.flags(), attempts)
	}

	// What the hacker is sent has neither the flag nor the other event's id.
	var otherID string
	if err := d.pool.QueryRow(t.Context(), `SELECT conflict_event_id FROM hackathon_check_in_flag`).Scan(&otherID); err != nil {
		t.Fatal(err)
	}
	reply := d.srv.Post(t, queryv1connect.PointsServiceMyCheckInProcedure, d.hacker, fmt.Sprintf(`{"hackathonId":%q,"code":"ABC234"}`, d.hackathon))
	if text := fmt.Sprint(reply.Body); reply.Status != 403 || !strings.Contains(text, "BNY Workshop") ||
		strings.Contains(text, d.pid) || strings.Contains(text, otherID) || strings.Contains(text, "overlap") || strings.Contains(text, "RuleBreak") {
		t.Errorf("reply %d: %s", reply.Status, text)
	}
}

func TestCodeCheckInGivesTheSameRefusalWhenTheFlagCannotBeWritten(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	d.bny(time.Now().Add(-45*minute), 20)
	d.exec(`DROP TABLE hackathon_check_in_flag`)
	_, err := d.checkIn("ABC234")
	rpctest.Refused(t, "flag table gone", err, connect.CodePermissionDenied,
		"You're already checked into BNY Workshop, which runs at the same time as Full Sail Fireside. You can check into one event at a time.")
	if d.attendance() != 0 {
		t.Error("the refused check-in left attendance")
	}
}

func TestCodeCheckInLetsThroughAnEventAfterAGapAndRecordsNoFlag(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	// Nothing overlaps and the last check-in was long ago.
	d.bny(time.Now().Add(-5*hour), 120)
	if res, err := d.checkIn("ABC234"); err != nil || res.EventName != "Full Sail Fireside" {
		t.Fatalf("check-in = %v, %v", res, err)
	}
	if d.attendance() != 1 || d.flags() != 0 {
		t.Errorf("%d attendance rows, %d flags", d.attendance(), d.flags())
	}
}

func TestCodeCheckInRefusesAFastSecondEventWithTheTimeToWait(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	d.bny(time.Now().Add(-3*hour), 10)
	_, err := d.checkIn("ABC234")
	rpctest.Refused(t, "too soon", err, connect.CodePermissionDenied,
		"You checked into BNY Workshop 10 minutes ago. Event check-ins have to be at least 30 minutes apart, so try again in 20 minutes.")
	if n := scan[string](d.rig, `SELECT rule FROM hackathon_check_in_flag`); n != "too_soon" {
		t.Errorf("flag rule = %s", n)
	}
}

func TestCodeCheckInSpendsTenTriesAndThenAsksToWait(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	for i := range 10 {
		_, err := d.checkIn("ZZZZZZ")
		rpctest.Refused(t, fmt.Sprintf("try %d", i+1), err, connect.CodeNotFound, "No event here uses that code. Check the code on the screen and try again.")
	}
	_, err := d.checkIn("ABC234")
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeResourceExhausted || !strings.HasPrefix(ce.Message(), "Too many codes tried. Wait ") ||
		!strings.HasSuffix(ce.Message(), " seconds, then check the code on the screen.") {
		t.Fatalf("eleventh try: %v", err)
	}
	if d.attendance() != 0 {
		t.Error("the limit let a check-in through")
	}
}
