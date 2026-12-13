// ports: packages/api/src/.internal-tests/member-admin-search.test.ts and packages/api/src/.internal-tests/participant-edge.test.ts (12. Admin membership operations)
package member_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/portalctx"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

func (r *rig) search(t *testing.T, query string, limit *int32) ([]*queryv1.MemberServiceSearchResult, error) {
	t.Helper()
	res, err := r.as("staff").AdminSearch(t.Context(), connect.NewRequest(&queryv1.MemberServiceAdminSearchRequest{Query: query, Limit: limit}))
	if err != nil {
		return nil, err
	}
	return res.Msg.Items, nil
}

func (r *rig) grant(t *testing.T, userID string, months int32, note string) (*queryv1.MemberServiceAdminGrantResponse, error) {
	t.Helper()
	res, err := r.as("staff").AdminGrant(t.Context(), connect.NewRequest(&queryv1.MemberServiceAdminGrantRequest{UserId: userID, Months: months, Note: note}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) revoke(t *testing.T, userID, note string) error {
	t.Helper()
	_, err := r.as("staff").AdminRevoke(t.Context(), connect.NewRequest(&queryv1.MemberServiceAdminRevokeRequest{UserId: userID, Note: note}))
	return err
}

type termRow struct {
	active   bool
	end      *time.Time
	kind     string
	renewals int
}

func (r *rig) term(t *testing.T, userID string) termRow {
	t.Helper()
	var row termRow
	r.scan(t, `SELECT is_active, membership_end_date, member_type, renewal_count FROM member WHERE user_id = $1`, userID)(&row.active, &row.end, &row.kind, &row.renewals)
	return row
}

type historyRow struct {
	action, notes string
	start         time.Time
	end           *time.Time
}

func (r *rig) historyRows(t *testing.T, userID string) []historyRow {
	t.Helper()
	rows, err := r.pool.Query(t.Context(), `SELECT h.action, coalesce(h.notes, ''), h.start_date, h.end_date
		FROM membership_history h JOIN member m ON m.id = h.member_id WHERE m.user_id = $1 ORDER BY h.created_at, h.id`, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []historyRow
	for rows.Next() {
		var h historyRow
		if err := rows.Scan(&h.action, &h.notes, &h.start, &h.end); err != nil {
			t.Fatal(err)
		}
		out = append(out, h)
	}
	return out
}

func sameMillis(a, b time.Time) bool {
	return a.UTC().Truncate(time.Millisecond).Equal(b.UTC().Truncate(time.Millisecond))
}

// Staff find people by name or email, with their membership when they have one, and
// what they typed is matched literally: a pasted % or _ is not a wildcard.
func TestSearchMatchesLiterallyAndCarriesTheMembership(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada", "plain", "pct", "any", "slash")
	r.exec(t, `UPDATE "user" SET name = 'Ada Lovelace' WHERE id = 'ada'`)
	r.exec(t, `UPDATE "user" SET name = '100%_off' WHERE id = 'pct'`)
	r.exec(t, `UPDATE "user" SET name = '100xxoff' WHERE id = 'any'`)
	r.exec(t, `UPDATE "user" SET name = 'a\b' WHERE id = 'slash'`)
	r.member(t, "ada", true, in(30*day))
	r.exec(t, `UPDATE member SET renewal_count = 3, bootcamp_member = true WHERE user_id = 'ada'`)

	ids := func(query string) []string {
		got, err := r.search(t, query, nil)
		if err != nil {
			t.Fatalf("%q: %v", query, err)
		}
		var out []string
		for _, g := range got {
			out = append(out, g.UserId)
		}
		return out
	}
	if got := ids("lovelace"); len(got) != 1 || got[0] != "ada" {
		t.Errorf("by name, ignoring case: %v", got)
	}
	if got := ids("PLAIN@GATECH"); len(got) != 1 || got[0] != "plain" {
		t.Errorf("by email: %v", got)
	}
	if got := ids("  lovelace  "); len(got) != 1 {
		t.Errorf("trimmed: %v", got)
	}
	if got := ids("100%_off"); len(got) != 1 || got[0] != "pct" {
		t.Errorf("a wildcard matched more than itself: %v", got)
	}
	if got := ids("%"); len(got) != 1 || got[0] != "pct" {
		t.Errorf("a bare %%: %v", got)
	}
	if got := ids(`a\b`); len(got) != 1 || got[0] != "slash" {
		t.Errorf("a backslash: %v", got)
	}

	got, err := r.search(t, "ada", nil)
	if err != nil || len(got) != 1 {
		t.Fatalf("ada: %v, %v", got, err)
	}
	m := got[0]
	if m.MemberId == nil || m.GetFirstName() != "Ada" || !m.GetIsActive() || m.MembershipEndDate == nil || m.GetMemberType() != "new" ||
		m.GetRenewalCount() != 3 || !m.GetBootcampMember() || !m.IsCurrentMember || m.GetName() != "Ada Lovelace" || m.Email != "ada@gatech.edu" {
		t.Errorf("result = %+v", m)
	}
	// A user with no member row is still found, with none of its fields.
	got, _ = r.search(t, "plain", nil)
	if len(got) != 1 || got[0].MemberId != nil || got[0].IsActive != nil || got[0].IsCurrentMember {
		t.Errorf("plain = %+v", got)
	}
}

func TestSearchCountsOnlyAPaidUnexpiredTermAsCurrent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "paid", "lapsed", "off", "open")
	r.member(t, "paid", true, in(day))
	r.member(t, "lapsed", true, in(-day))
	r.member(t, "off", false, in(30*day))
	r.member(t, "open", true, nil)
	got, err := r.search(t, "@gatech.edu", nil)
	if err != nil || len(got) != 5 {
		t.Fatalf("%v, %v", got, err)
	}
	for _, g := range got {
		if want := g.UserId == "paid"; g.IsCurrentMember != want {
			t.Errorf("%s: current = %v", g.UserId, g.IsCurrentMember)
		}
	}
	limit := int32(2)
	if got, _ := r.search(t, "@gatech.edu", &limit); len(got) != 2 {
		t.Errorf("limit 2 gave %d", len(got))
	}
}

func TestSearchChecksTheQueryAsZodDid(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	_, err := r.search(t, "   ", nil)
	rejected(t, "blank", err)
	_, err = r.search(t, strings.Repeat("a", 201), nil)
	rejected(t, "long", err)
	if _, err := r.search(t, strings.Repeat("a", 200), nil); err != nil {
		t.Errorf("200: %v", err)
	}
	zero, many := int32(0), int32(51)
	_, err = r.search(t, "a", &zero)
	rejected(t, "limit 0", err)
	_, err = r.search(t, "a", &many)
	rejected(t, "limit 51", err)
}

func TestAdminHistoryIsOnePersonsLastHundredNewestFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada", "none")
	r.member(t, "ada", true, in(30*day))
	r.exec(t, `INSERT INTO membership_history (member_id, action, start_date, notes, created_at)
		SELECT m.id, 'renewed', now(), 'row ' || n, now() - (n * interval '1 hour')
		FROM member m, generate_series(1, 120) AS n WHERE m.user_id = 'ada'`)
	get := func(id string) []*queryv1.MemberServiceHistoryEntry {
		res, err := r.as("staff").AdminHistory(t.Context(), connect.NewRequest(&queryv1.MemberServiceAdminHistoryRequest{UserId: id}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Items
	}
	if got := get("ada"); len(got) != 100 || got[0].GetNotes() != "row 1" || got[99].GetNotes() != "row 100" {
		t.Errorf("%d entries", len(got))
	}
	// Not an error: staff asked about somebody who never joined.
	if got := get("none"); len(got) != 0 {
		t.Errorf("none: %v", got)
	}
	if got := get("nobody-at-all"); len(got) != 0 {
		t.Errorf("a user that does not exist: %v", got)
	}
	_, err := r.as("staff").AdminHistory(t.Context(), connect.NewRequest(&queryv1.MemberServiceAdminHistoryRequest{UserId: ""}))
	rejected(t, "empty", err)
}

// A cash payer at a table gets a membership from nothing: an active member named
// after the account, the whole term from today, and a "joined" row that says why.
func TestGrantCreatesAMembershipForSomebodyWhoNeverPaid(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada")
	r.exec(t, `UPDATE "user" SET name = '  Ada   King Lovelace ' WHERE id = 'ada'`)

	before := time.Now()
	got, err := r.grant(t, "ada", 12, "  Paid $15 cash at the kickoff  ")
	if err != nil {
		t.Fatal(err)
	}
	if !got.IsActive {
		t.Error("not active")
	}
	if want := before.AddDate(1, 0, 0); got.MembershipEndDate.AsTime().Sub(want).Abs() > time.Minute {
		t.Errorf("ends %v, want about %v", got.MembershipEndDate.AsTime(), want)
	}
	var first, last string
	r.scan(t, `SELECT first_name, last_name FROM member WHERE user_id = 'ada'`)(&first, &last)
	if first != "Ada" || last != "King Lovelace" {
		t.Errorf("named %q %q", first, last)
	}
	row := r.term(t, "ada")
	if !row.active || row.kind != "new" || row.renewals != 0 || row.end == nil || !sameMillis(*row.end, got.MembershipEndDate.AsTime()) {
		t.Errorf("row = %+v", row)
	}
	h := r.historyRows(t, "ada")
	if len(h) != 1 || h[0].action != "joined" || h[0].notes != "Admin: Paid $15 cash at the kickoff" || h[0].end == nil || !sameMillis(*h[0].end, *row.end) {
		t.Errorf("history = %+v", h)
	}
}

// Extending measures from the end of the term that is left, not from today, or a
// comp added mid-year would shorten somebody to twelve months from the button.
func TestGrantExtendsFromTheEndOfAnUnexpiredTerm(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada")
	end := in(100 * day)
	r.member(t, "ada", true, end)

	got, err := r.grant(t, "ada", 12, "Comped officer")
	if err != nil {
		t.Fatal(err)
	}
	if want := end.AddDate(1, 0, 0); !got.MembershipEndDate.AsTime().Equal(want) || !got.IsActive {
		t.Errorf("ends %v active %v, want %v", got.MembershipEndDate.AsTime(), got.IsActive, want)
	}
	row := r.term(t, "ada")
	if !row.active || row.kind != "continuous" || row.end == nil || !row.end.Equal(end.AddDate(1, 0, 0)) {
		t.Errorf("row = %+v", row)
	}
	h := r.historyRows(t, "ada")
	if len(h) != 1 || h[0].action != "renewed" || !h[0].start.Equal(*end) || h[0].end == nil || !h[0].end.Equal(end.AddDate(1, 0, 0)) {
		t.Errorf("history = %+v", h)
	}
}

// A lapsed term restarts from today, with no credit for the gap, and brings the row
// back to life.
func TestGrantRestartsALapsedTermFromToday(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada")
	r.member(t, "ada", false, in(-60*day))

	before := time.Now()
	got, err := r.grant(t, "ada", 3, "Back for the spring")
	if err != nil {
		t.Fatal(err)
	}
	if want := before.AddDate(0, 3, 0); got.MembershipEndDate.AsTime().Sub(want).Abs() > time.Minute || !got.IsActive {
		t.Errorf("ends %v active %v, want about %v", got.MembershipEndDate.AsTime(), got.IsActive, want)
	}
	if row := r.term(t, "ada"); !row.active {
		t.Errorf("row = %+v", row)
	}
}

// Negative months walk back a refund. The term can land in the past, and the row then
// reads as lapsed instead of claiming to be active with an expired date.
func TestGrantWalksAMistakeBackWithNegativeMonths(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada", "bob")
	r.member(t, "ada", true, in(20*day))
	r.member(t, "bob", true, in(400*day))

	got, err := r.grant(t, "ada", -12, "Refunded: charged twice")
	if err != nil {
		t.Fatal(err)
	}
	if got.IsActive || got.MembershipEndDate.AsTime().After(time.Now()) {
		t.Errorf("after refunding a year of twenty days: %v active %v", got.MembershipEndDate.AsTime(), got.IsActive)
	}
	if row := r.term(t, "ada"); row.active || row.end == nil || row.end.After(time.Now()) {
		t.Errorf("row = %+v", row)
	}
	if h := r.historyRows(t, "ada"); len(h) != 1 || h[0].action != "cancelled" {
		t.Errorf("history = %+v", h)
	}

	// A term that stays in the future stays active.
	got, err = r.grant(t, "bob", -1, "One month too many")
	if err != nil || !got.IsActive {
		t.Errorf("bob: %v, %v", got, err)
	}
}

// Months roll over a short month forward, as Date.setMonth does, so January 31 and
// one month is March 2 or 3.
func TestGrantAddsMonthsAsJavaScriptDoes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada")
	end := time.Date(time.Now().Year()+2, time.January, 31, 12, 30, 15, 123_000_000, time.UTC)
	r.member(t, "ada", true, &end)
	got, err := r.grant(t, "ada", 1, "Rolls over")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(end.Year(), time.March, 3, 12, 30, 15, 123_000_000, time.UTC)
	if end.Year()%4 == 0 && (end.Year()%100 != 0 || end.Year()%400 == 0) {
		want = want.AddDate(0, 0, -1)
	}
	if !got.MembershipEndDate.AsTime().Equal(want) {
		t.Errorf("ends %v, want %v", got.MembershipEndDate.AsTime(), want)
	}
}

func TestGrantRefusesWhatItCannotDo(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada")

	_, err := r.grant(t, "ada", -12, "Nothing to take away")
	rpctest.Refused(t, "shorten a stranger", err, connect.CodeInvalidArgument, "That person has no membership to shorten.")
	_, err = r.grant(t, "ghost", 12, "Nobody by this id")
	rpctest.Refused(t, "unknown user", err, connect.CodeNotFound, "User not found")
	if n := r.count(t, `SELECT count(*) FROM member`) + r.count(t, `SELECT count(*) FROM membership_history`); n != 0 {
		t.Errorf("%d rows written by refusals", n)
	}

	_, err = r.grant(t, "ada", 0, "Zero months")
	invalid(t, "zero", err, "Choose a number of months to add or remove.")
	for _, months := range []int32{25, -25} {
		_, err = r.grant(t, "ada", months, "Too many")
		rejected(t, "months", err)
	}
	for _, note := range []string{"", "   ", strings.Repeat("n", 501)} {
		_, err = r.grant(t, "ada", 12, note)
		rejected(t, "note", err)
	}
	_, err = r.grant(t, "", 12, "No user")
	rejected(t, "user id", err)
	if _, err = r.grant(t, "ada", 24, strings.Repeat("n", 500)); err != nil {
		t.Errorf("at the limits: %v", err)
	}
}

// The term and its history row are one transaction: when the history cannot be
// written, the term does not move either, and the person is not left with a changed
// membership and no record of why.
func TestGrantWritesTheTermAndItsHistoryTogether(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada", "bob")
	end := in(100 * day)
	r.member(t, "ada", true, end)
	r.exec(t, `ALTER TABLE membership_history ADD CONSTRAINT no_history CHECK (false) NOT VALID`)

	if _, err := r.grant(t, "ada", 12, "Comped"); err == nil {
		t.Fatal("the grant went through without its history")
	}
	if row := r.term(t, "ada"); row.end == nil || !row.end.Equal(*end) || row.kind != "new" {
		t.Errorf("the term moved: %+v", row)
	}
	// The same for a first grant: no member row is left behind.
	if _, err := r.grant(t, "bob", 12, "Comped"); err == nil {
		t.Fatal("the first grant went through without its history")
	}
	if n := r.count(t, `SELECT count(*) FROM member WHERE user_id = 'bob'`); n != 0 {
		t.Errorf("%d member rows for a grant that failed", n)
	}
	if n := r.count(t, `SELECT count(*) FROM audit_logs WHERE action = 'member.adminGrant'`); n != 0 {
		t.Errorf("%d audit rows for a grant that failed", n)
	}
}

// Two staff extending the same person each measure from the end of the term the other
// left. Without the lock on the member row they both read one end date and one grant
// vanished.
func TestTwoGrantsAtOnceBothCount(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada")
	// The tenth of a month, so that one month at a time and four at once agree.
	end := time.Date(time.Now().Year()+1, time.March, 10, 12, 0, 0, 0, time.UTC)
	r.member(t, "ada", true, &end)

	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() { _, errs[i] = r.grant(t, "ada", 1, "Concurrent") })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if row := r.term(t, "ada"); row.end == nil || !row.end.Equal(end.AddDate(0, 4, 0)) {
		t.Errorf("four months at once left %v, want %v", row.end, end.AddDate(0, 4, 0))
	}
	if h := r.historyRows(t, "ada"); len(h) != 4 {
		t.Errorf("%d history rows", len(h))
	}
}

// Handing out a paid membership for nothing is what somebody may later need to
// account for: it is recorded as critical, with who, whom, and why.
func TestGrantAndRevokeAreAudited(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada")
	if _, err := r.grant(t, "ada", 6, " Comped officer "); err != nil {
		t.Fatal(err)
	}
	if err := r.revoke(t, "ada", " Left the club "); err != nil {
		t.Fatal(err)
	}
	type entry struct {
		user, resource, severity, metadata string
	}
	read := func(action string) entry {
		var e entry
		r.scan(t, `SELECT user_id, resource_id, severity::text, metadata::text FROM audit_logs WHERE action = $1`, action)(&e.user, &e.resource, &e.severity, &e.metadata)
		return e
	}
	if e := read("member.adminGrant"); e.user != "staff" || e.resource != "ada" || e.severity != "critical" ||
		!strings.Contains(e.metadata, `"months": 6`) || !strings.Contains(e.metadata, `"note": "Comped officer"`) {
		t.Errorf("grant audit = %+v", e)
	}
	if e := read("member.adminRevoke"); e.user != "staff" || e.resource != "ada" || e.severity != "critical" ||
		!strings.Contains(e.metadata, `"note": "Left the club"`) {
		t.Errorf("revoke audit = %+v", e)
	}
	// A refusal leaves nothing to account for.
	if err := r.revoke(t, "nobody", "x"); err == nil {
		t.Fatal("revoking nobody")
	}
	if n := r.count(t, `SELECT count(*) FROM audit_logs WHERE action = 'member.adminRevoke'`); n != 1 {
		t.Errorf("%d revoke audit rows", n)
	}
}

// Revoking ends the term now and keeps the row and every year of its history: that
// is the only record of which years somebody was a member.
func TestRevokeEndsTheTermAndKeepsTheHistory(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada")
	r.member(t, "ada", true, in(300*day))
	var started time.Time
	r.scan(t, `SELECT membership_start_date FROM member WHERE user_id = 'ada'`)(&started)

	before := time.Now()
	if err := r.revoke(t, "ada", "Left the club"); err != nil {
		t.Fatal(err)
	}
	row := r.term(t, "ada")
	if row.active || row.end == nil || row.end.Before(before.Add(-time.Second)) || row.end.After(time.Now().Add(time.Second)) {
		t.Errorf("row = %+v", row)
	}
	h := r.historyRows(t, "ada")
	if len(h) != 1 || h[0].action != "cancelled" || h[0].notes != "Admin: Left the club" || !sameMillis(h[0].start, started) || h[0].end == nil || !sameMillis(*h[0].end, *row.end) {
		t.Errorf("history = %+v", h)
	}
	if n := r.count(t, `SELECT count(*) FROM member WHERE user_id = 'ada'`); n != 1 {
		t.Errorf("%d member rows after a revoke", n)
	}
}

func TestRevokeRefusesWhatItCannotDo(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada", "bob")
	r.member(t, "bob", true, in(30*day))
	rpctest.Refused(t, "no membership", r.revoke(t, "ada", "x"), connect.CodeNotFound, "That person has no membership.")
	for _, note := range []string{"", " ", strings.Repeat("n", 501)} {
		rejected(t, "note", r.revoke(t, "bob", note))
	}
	rejected(t, "user id", r.revoke(t, "", "x"))
	if row := r.term(t, "bob"); !row.active {
		t.Error("a refused revoke ended the term")
	}
	// The history row and the end are one transaction.
	r.exec(t, `ALTER TABLE membership_history ADD CONSTRAINT no_history CHECK (false) NOT VALID`)
	if err := r.revoke(t, "bob", "x"); err == nil {
		t.Fatal("the revoke went through without its history")
	}
	if row := r.term(t, "bob"); !row.active {
		t.Error("the term ended without its history")
	}
}

// Granting and revoking evict what reports the person's membership: the cached row,
// status and history, the portal context, and the directory of every member.
func TestStaffChangesEvictWhatReportsTheMembership(t *testing.T) {
	t.Parallel()
	r := newCachedRig(t)
	r.staff(t, "staff", "admin")
	r.users(t, "ada", "bob")
	r.member(t, "ada", true, in(30*day))
	for name, change := range map[string]func() error{
		"grant":  func() error { _, err := r.grant(t, "ada", 1, "x"); return err },
		"revoke": func() error { return r.revoke(t, "ada", "x") },
	} {
		keys := []string{"member:me:ada", "member:status:ada", "member:history:ada", portalctx.Key("ada"), "members:list:all:50:0", "member:me:bob"}
		for _, key := range keys {
			r.cache.Set(key, "stale", time.Minute)
		}
		r.cache.Set("hackathon:current-id", "kept", time.Minute)
		if err := change(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, key := range keys {
			if _, ok := cache.Get[string](r.cache, key); ok {
				t.Errorf("%s: %s was kept", name, key)
			}
		}
		if _, ok := cache.Get[string](r.cache, "hackathon:current-id"); !ok {
			t.Errorf("%s evicted another namespace", name)
		}
	}
	// A refusal evicts nothing.
	r.cache.Set("member:me:bob", "kept", time.Minute)
	if err := r.revoke(t, "bob", "x"); err == nil {
		t.Fatal("revoking a stranger")
	}
	if _, ok := cache.Get[string](r.cache, "member:me:bob"); !ok {
		t.Error("a refused revoke evicted the cache")
	}
}

// A refund honoured on this page takes the paid bootcamp add-on with it: the term
// alone gates every bootcamp read.
func TestStaffReversalTakesTheBootcampAddOnAway(t *testing.T) {
	t.Parallel()
	for name, reverse := range map[string]func(r *rig, t *testing.T){
		"revoke":                   func(r *rig, t *testing.T) { _ = r.revoke(t, "ada", "Refunded") },
		"grant of negative months": func(r *rig, t *testing.T) { _, _ = r.grant(t, "ada", -24, "Refunded") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			r.staff(t, "staff", "admin")
			r.users(t, "ada")
			r.member(t, "ada", true, in(100*day))
			r.exec(t, `UPDATE member SET bootcamp_member = true, bootcamp_term = '2026-fall' WHERE user_id = 'ada'`)
			reverse(r, t)
			if n := r.count(t, `SELECT count(*) FROM member WHERE user_id = 'ada' AND bootcamp_term IS NULL AND NOT bootcamp_member`); n != 1 {
				t.Error("the bootcamp add-on survived the reversal")
			}
		})
	}
}
