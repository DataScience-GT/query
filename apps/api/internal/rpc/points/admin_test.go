// ports: none, the TypeScript tests reach points.admin.* only through the role gates of bug-tester-secrets.test.ts and staff-check-in.db.test.ts
package points_test

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

func TestAdjustMovesTheBalanceAndSaysWhyOnTheRecord(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff("admin", "admin")
	_, pid := r.hacker("ada", "checked_in")
	r.grant(pid, earned)
	adjust := func(delta int32, reason string) (*queryv1.PointsServiceAdminAdjustResponse, error) {
		res, err := r.as(admin).AdminAdjust(t.Context(), connect.NewRequest(&queryv1.PointsServiceAdminAdjustRequest{
			HackathonId: r.hackathon, ParticipantId: pid, Delta: delta, Reason: reason,
		}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	res, err := adjust(25, "  helped a team debug  ")
	if err != nil {
		t.Fatal(err)
	}
	a := res.Adjustment
	if a.Delta != 25 || a.Reason != "helped a team debug" || a.GetActorId() != admin || a.ParticipantId != pid || a.HackathonId != r.hackathon || a.CreatedAt == nil {
		t.Errorf("adjustment = %v", a)
	}
	wantBalance(t, res.Balance, earned+25, 0, earned+25)
	if n, severity, meta := r.audited("points.adjust", pid); n != 1 || severity != "info" || !strings.Contains(meta, `"delta": 25`) || !strings.Contains(meta, a.Id) {
		t.Errorf("audit = %d %s %s", n, severity, meta)
	}

	// A deduction is a warning on the record.
	res, err = adjust(-10, "lost a badge")
	if err != nil {
		t.Fatal(err)
	}
	wantBalance(t, res.Balance, earned+15, 0, earned+15)
	if _, severity, _ := r.audited("points.adjust", pid); severity != "warn" {
		t.Errorf("severity = %q", severity)
	}

	for _, tc := range []struct {
		delta  int32
		reason string
		want   string
	}{
		{0, "x", "An adjustment of 0 changes nothing"},
		{1001, "x", "Adjust by at most 1,000 points at a time"},
		{-1001, "x", "Adjust by at most 1,000 points at a time"},
		{5, "   ", "Say why, so the hacker can see it on their history"},
		{5, strings.Repeat("r", 301), "value length must be at most 300 characters"},
	} {
		_, err := adjust(tc.delta, tc.reason)
		if got := violations(err); len(got) != 1 || got[0] != tc.want {
			t.Errorf("delta %d reason %.5q: %v, want %q", tc.delta, tc.reason, got, tc.want)
		}
	}
	if n := r.count(`SELECT count(*) FROM hackathon_point_adjustment WHERE participant_id = $1`, pid); n != 3 {
		t.Errorf("%d adjustments, want the grant and the two good ones", n)
	}

	// Somebody registered for another edition is not this edition's to adjust.
	_, elsewhere := r.hackerOf(r.newHackathon(), "elsewhere", "checked_in")
	_, err = r.as(admin).AdminAdjust(t.Context(), connect.NewRequest(&queryv1.PointsServiceAdminAdjustRequest{HackathonId: r.hackathon, ParticipantId: elsewhere, Delta: 5, Reason: "x"}))
	rpctest.Refused(t, "another edition", err, connect.CodeNotFound, "That person is not registered for this hackathon.")
}

func TestAdjustIsForFullStaffAndNotForBugTesters(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	_, pid := r.hacker("ada", "checked_in")
	req := &queryv1.PointsServiceAdminAdjustRequest{HackathonId: r.hackathon, ParticipantId: pid, Delta: 5, Reason: "x"}
	for role, want := range map[string]string{
		"volunteer":  "Admin access required",
		"bug_tester": "Bug testers have read-only access. Ask an admin to make this change.",
	} {
		_, err := r.as(r.staff(role, role)).AdminAdjust(t.Context(), connect.NewRequest(req))
		rpctest.Refused(t, role, err, connect.CodePermissionDenied, want)
	}
	// A bug tester reads the ledger, which a volunteer may not.
	read := &queryv1.PointsServiceAdminLedgerRequest{HackathonId: r.hackathon, ParticipantId: pid}
	ledger, err := r.as(r.staff("tester", "bug_tester")).AdminLedger(t.Context(), connect.NewRequest(read))
	if err != nil || ledger.Msg.Participant.GetEmail() != "" {
		t.Errorf("bug tester ledger: %v, %v", ledger, err)
	}
	_, err = r.as(r.staff("vol", "volunteer")).AdminLedger(t.Context(), connect.NewRequest(read))
	rpctest.Refused(t, "volunteer ledger", err, connect.CodePermissionDenied, "Admin access required")
	if n := r.count(`SELECT count(*) FROM hackathon_point_adjustment`); n != 0 {
		t.Errorf("%d adjustments by people who may not", n)
	}
}

func TestLedgerShowsEveryRowBehindTheBalanceWithWhoDidWhat(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	admin := s.staff("admin", "admin")
	nameless := s.staff("nameless", "volunteer")
	s.exec(`UPDATE "user" SET name = NULL WHERE id = $1`, nameless)
	at := time.Now().Add(-3 * hour)
	fireside := s.event("Full Sail Fireside", "sponsor_session", at, 10, "")
	s.attend(fireside, s.buyerPID, 10, "scan", at)
	s.exec(`UPDATE hackathon_event_attendee SET checked_in_by_id = $1`, nameless)
	s.exec(`INSERT INTO hackathon_point_adjustment (hackathon_id, participant_id, delta, reason, actor_id) VALUES ($1, $2, 15, 'bonus', $3)`, s.hackathon, s.buyerPID, admin)
	sale := s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.Quantity = 2 })
	if _, err := s.purchase(sale); err != nil {
		t.Fatal(err)
	}
	if _, err := s.as(admin).StoreVoidPurchase(t.Context(), connect.NewRequest(&queryv1.PointsServiceStoreVoidPurchaseRequest{HackathonId: s.hackathon, PurchaseId: sale.PurchaseId, Reason: "mistake"})); err != nil {
		t.Fatal(err)
	}
	live := s.sale()
	if _, err := s.purchase(live); err != nil {
		t.Fatal(err)
	}

	res, err := s.as(admin).AdminLedger(t.Context(), connect.NewRequest(&queryv1.PointsServiceAdminLedgerRequest{HackathonId: s.hackathon, ParticipantId: s.buyerPID}))
	if err != nil {
		t.Fatal(err)
	}
	m := res.Msg
	if p := m.Participant; p.Id != s.buyerPID || p.Name != "Ada Lovelace buyer" || p.Email != s.buyer+"@gatech.edu" || p.RegistrationStatus != "checked_in" {
		t.Errorf("participant = %v", p)
	}
	// 100 granted, 10 attended, 15 adjusted; the voided sale does not count.
	wantBalance(t, m.Balance, earned+10+15, price, earned+10+15-price)
	if len(m.Attendance) != 1 || len(m.Adjustments) != 2 || len(m.Purchases) != 2 {
		t.Fatalf("rows: %d attendance, %d adjustments, %d purchases", len(m.Attendance), len(m.Adjustments), len(m.Purchases))
	}
	a := m.Attendance[0]
	if a.EventName != "Full Sail Fireside" || a.GetPointsAwarded() != 10 || a.GetMethod() != "scan" || a.GetCheckedInByName() != nameless+"@gatech.edu" {
		t.Errorf("attendance = %v", a)
	}
	var bonus *queryv1.PointsServiceLedgerAdjustment
	for _, adj := range m.Adjustments {
		if adj.Reason == "bonus" {
			bonus = adj
		}
	}
	if bonus == nil || bonus.GetActorName() != "User admin" || bonus.Delta != 15 {
		t.Errorf("adjustments = %v", m.Adjustments)
	}
	for _, p := range m.Purchases {
		switch p.Id {
		case sale.PurchaseId:
			if p.VoidedAt == nil || p.GetVoidedByName() != "User admin" || p.GetVoidReason() != "mistake" || p.GetActorName() != "User scanner" || p.Total != 2*price {
				t.Errorf("voided sale = %v", p)
			}
		case live.PurchaseId:
			if p.VoidedAt != nil || p.VoidedByName != nil {
				t.Errorf("live sale = %v", p)
			}
		default:
			t.Errorf("unknown sale %v", p)
		}
	}

	_, elsewhere := s.hackerOf(s.newHackathon(), "elsewhere", "checked_in")
	_, err = s.as(admin).AdminLedger(t.Context(), connect.NewRequest(&queryv1.PointsServiceAdminLedgerRequest{HackathonId: s.hackathon, ParticipantId: elsewhere}))
	rpctest.Refused(t, "another edition", err, connect.CodeNotFound, "That person is not registered for this hackathon.")
}

func TestAdminLeaderboardRanksArrivalsWithTiesSharingARank(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff("admin", "admin")
	person := func(tag, last, status string, points, spent int) {
		_, pid := r.hacker(tag, status)
		r.exec(`UPDATE hackathon_participant SET last_name = $2 WHERE id = $1`, pid, last)
		r.grant(pid, points)
		if spent > 0 {
			r.exec(`INSERT INTO hackathon_store_purchase (id, hackathon_id, participant_id, participant_name, item_name, unit_price, quantity, total, stock_tracked)
				VALUES (gen_random_uuid(), $1, $2, 'x', 'Sticker', $3, 1, $3, false)`, r.hackathon, pid, spent)
		}
	}
	person("a", "Zeta", "checked_in", 50, 0)
	person("b", "Alpha", "checked_in", 50, 20)
	person("c", "Mid", "checked_in", 80, 0)
	person("d", "Last", "checked_in", 10, 0)
	// Only arrivals are ranked.
	person("e", "Away", "approved", 500, 0)

	res, err := r.as(admin).AdminLeaderboard(t.Context(), connect.NewRequest(&queryv1.PointsServiceAdminLeaderboardRequest{HackathonId: r.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		rank                     int32
		name                     string
		earned, spent, available int32
	}
	var got []row
	for _, e := range res.Msg.Items {
		got = append(got, row{e.Rank, e.Name, e.Earned, e.Spent, e.Available})
	}
	want := []row{
		{1, "Ada Mid", 80, 0, 80},
		{2, "Ada Alpha", 50, 20, 30},
		{2, "Ada Zeta", 50, 0, 50},
		{4, "Ada Last", 10, 0, 10},
	}
	if len(got) != len(want) {
		t.Fatalf("board = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %v, want %v", i, got[i], want[i])
		}
	}
	if first := res.Msg.Items[0]; first.Email == "" || first.ParticipantId == "" {
		t.Errorf("staff see the email and id: %v", first)
	}
}

func TestAttendanceReportCountsHowEachEventsCheckInsArrived(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff("admin", "admin")
	start := time.Now().Add(-5 * hour)
	workshop := r.event("Workshop", "workshop", start, 10, "ABC234")
	empty := r.event("Closing", "ceremony", start.Add(2*hour), 5, "")
	// Another edition's events are not in this report.
	other := r.newHackathon()
	r.exec(`INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time) VALUES ($1, 'Elsewhere', 'workshop', 'x', now(), now() + interval '1 hour')`, other)

	for i, method := range []string{"scan", "scan", "code", "manual"} {
		_, pid := r.hacker("h"+string(rune('a'+i)), "checked_in")
		r.attend(workshop, pid, 10, method, start)
	}
	res, err := r.as(admin).AdminAttendance(t.Context(), connect.NewRequest(&queryv1.PointsServiceAdminAttendanceRequest{HackathonId: r.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Msg.Items) != 2 {
		t.Fatalf("%d events", len(res.Msg.Items))
	}
	w, c := res.Msg.Items[0], res.Msg.Items[1]
	if w.EventId != workshop || w.Name != "Workshop" || w.Type != "workshop" || w.Points != 10 || !w.SelfCheckIn || !w.HasCode ||
		w.Total != 4 || w.ByScan != 2 || w.ByCode != 1 || w.ByManual != 1 || w.PointsAwarded != 40 {
		t.Errorf("workshop = %v", w)
	}
	if c.EventId != empty || c.HasCode || c.SelfCheckIn || c.Total != 0 || c.ByScan != 0 || c.PointsAwarded != 0 {
		t.Errorf("an event with nobody in it still gets a row: %v", c)
	}
}
