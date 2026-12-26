// ports: none, new in the Go backend
package judge_test

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/judge"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

func (r *rig) schedule(t *testing.T, caller, hackathon, date string, emails ...string) (*queryv1.JudgeServiceScheduleApprovalsResponse, error) {
	t.Helper()
	res, err := r.as(caller).ScheduleApprovals(t.Context(), connect.NewRequest(&queryv1.JudgeServiceScheduleApprovalsRequest{HackathonId: hackathon, Date: date, Emails: emails}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// byID is schedule for judges named by id.
func (r *rig) byID(t *testing.T, caller, hackathon, date string, ids ...string) (*queryv1.JudgeServiceScheduleApprovalsResponse, error) {
	t.Helper()
	res, err := r.as(caller).ScheduleApprovals(t.Context(), connect.NewRequest(&queryv1.JudgeServiceScheduleApprovalsRequest{HackathonId: hackathon, Date: date, JudgeIds: ids}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// listedByApplication are the ids of the judges handed back to be confirmed.
func listedByApplication(res *queryv1.JudgeServiceScheduleApprovalsResponse) []string {
	var ids []string
	for _, d := range res.DifferentAccount {
		ids = append(ids, d.JudgeId)
	}
	slices.Sort(ids)
	return ids
}

// state is what the applicant's own pages go by.
func (r *rig) state(t *testing.T, judgeID string) (active bool, status string) {
	t.Helper()
	r.scan(t, `SELECT j.is_active, a.status FROM judge j JOIN judge_assignment a ON a.judge_id = j.id WHERE j.id = $1`, judgeID)(&active, &status)
	return active, status
}

// approveDay is the daily run's scheduled approvals at now.
func (r *rig) approveDay(t *testing.T, now time.Time) (approved, failed int) {
	t.Helper()
	approved, failed, err := judge.New(r.pool, nil, r.discord, r.out, origin).ApproveScheduled(t.Context(), r.cache, now)
	if err != nil {
		t.Fatal(err)
	}
	return approved, failed
}

// atlanta is the day in Atlanta that many days from today.
func atlanta(days int) string {
	return time.Now().In(jstime.Eastern).AddDate(0, 0, days).Format(time.DateOnly)
}

// approveOn is the judge's scheduled day, empty when there is none.
func (r *rig) approveOn(t *testing.T, judgeID string) string {
	t.Helper()
	var day string
	r.scan(t, `SELECT coalesce(approve_on::text, '') FROM judge WHERE id = $1`, judgeID)(&day)
	return day
}

// late is an edition that ends long after the fixed clocks of these tests.
func (r *rig) late(t *testing.T, tag string) string {
	t.Helper()
	id := r.edition(t, tag)
	r.exec(t, `UPDATE hackathon SET start_date = '2099-03-01', end_date = '2099-03-03' WHERE id = $1`, id)
	return id
}

// applicant is a judge of the edition whose account and application are at
// example.com.
func (r *rig) applicant(t *testing.T, user, hackathon string, active bool) string {
	t.Helper()
	id := r.rostered(t, r.user(t, user), hackathon, active)
	r.exec(t, `UPDATE "user" SET email = $1 WHERE id = $2`, user+"@example.com", user)
	r.exec(t, `UPDATE judge SET email = $1 WHERE id = $2`, user+"@example.com", id)
	return id
}

// scheduled is a pending judge of the edition due on day.
func (r *rig) scheduled(t *testing.T, user, hackathon, day string) string {
	t.Helper()
	id := r.applicant(t, user, hackathon, false)
	r.exec(t, `UPDATE judge SET approve_on = $2::date WHERE id = $1`, id, day)
	r.exec(t, `INSERT INTO judge_assignment (judge_id, hackathon_id, status) VALUES ($1, $2, 'pending')`, id, hackathon)
	return id
}

// Midnight in Atlanta on 15 March 2030 is 04:00 UTC.
var dueAt = time.Date(2030, 3, 15, 4, 0, 0, 0, time.UTC)

func TestSchedulingMatchesTheAccountEmailInAnyCaseOnOneEditionAndAddsNoJudge(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, other, admin := r.edition(t, "schedule"), r.edition(t, "other"), r.user(t, "admin", "admin")
	alice := r.applicant(t, "alice", h, false)
	bob := r.applicant(t, "bob", h, false)
	r.exec(t, `UPDATE judge SET email = ' Bob.Work@Example.com ' WHERE id = $1`, bob)
	carol := r.applicant(t, "carol", h, true)
	dave := r.applicant(t, "dave", other, false)
	before := r.count(t, `SELECT count(*) FROM judge`)

	day := atlanta(10)
	res, err := r.schedule(t, admin, h, day, "  ALICE@example.com ", "bob.work@example.com", "carol@example.com", "Dave@example.com", "nobody@example.com", "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if res.Scheduled != 1 || res.AlreadyApproved != 1 || res.Ineligible != 0 || !slices.Equal(res.NotFound, []string{"Dave@example.com", "nobody@example.com"}) {
		t.Errorf("result %+v", res)
	}
	// Bob's match is on the application's email alone, so it comes back instead.
	if d := res.DifferentAccount; len(d) != 1 || d[0].JudgeId != bob || d[0].GetName() != "Judge bob" || d[0].AccountEmail != "bob@example.com" || d[0].ApplicationEmail != "Bob.Work@Example.com" {
		t.Errorf("by application %+v", d)
	}
	for id, want := range map[string]string{alice: day, bob: "", carol: "", dave: ""} {
		if got := r.approveOn(t, id); got != want {
			t.Errorf("judge %s approves %q, want %q", id, got, want)
		}
	}

	// By id, only the pending judges of this edition take the date.
	res, err = r.byID(t, admin, h, day, bob, carol, dave)
	if err != nil || res.Scheduled != 1 || res.AlreadyApproved != 1 || len(res.NotFound) != 0 || len(res.DifferentAccount) != 0 {
		t.Fatalf("by id: %+v, %v", res, err)
	}
	if r.approveOn(t, bob) != day || r.approveOn(t, dave) != "" {
		t.Errorf("bob %q, dave %q", r.approveOn(t, bob), r.approveOn(t, dave))
	}
	if got := r.count(t, `SELECT count(*) FROM judge`); got != before {
		t.Errorf("%d judges, was %d", got, before)
	}
	for _, j := range r.list(t, admin, &h) {
		if want := map[string]string{alice: day, bob: day, carol: ""}[j.Id]; j.GetApproveOn() != want {
			t.Errorf("listed %s approves %q, want %q", j.Id, j.GetApproveOn(), want)
		}
	}
	// The trail holds judge ids and nothing else.
	rows := r.audits(t, "judge.scheduleApproval", h)
	if len(rows) != 2 {
		t.Fatalf("audit %v", rows)
	}
	for _, row := range rows {
		if ids, _ := row["judgeIds"].([]any); len(row) != 1 || len(ids) != 1 {
			t.Errorf("audit %v", row)
		}
	}
	if sent := r.out.Sent(); len(sent) != 0 {
		t.Errorf("scheduling mailed %+v", sent)
	}

	// No date clears exactly the judge named.
	res, err = r.byID(t, admin, h, "", alice)
	if err != nil || res.Scheduled != 1 {
		t.Fatalf("clear: %+v, %v", res, err)
	}
	if rows := r.audits(t, "judge.unscheduleApproval", h); len(rows) != 1 {
		t.Errorf("audit of the clear %v", rows)
	}
	if r.approveOn(t, alice) != "" || r.approveOn(t, bob) != day {
		t.Errorf("alice %q, bob %q", r.approveOn(t, alice), r.approveOn(t, bob))
	}
}

func TestAnApplicationEmailAloneDatesNobodyAndEveryMatchIsListed(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "typed"), r.user(t, "admin", "admin")
	owner := r.applicant(t, "owner", h, false)
	one := r.applicant(t, "one", h, false)
	two := r.applicant(t, "two", h, false)
	r.exec(t, `UPDATE judge SET email = 'owner@example.com' WHERE id IN ($1, $2)`, one, two)
	both := []string{one, two}
	slices.Sort(both)

	res, err := r.schedule(t, admin, h, atlanta(10), "owner@example.com")
	if err != nil || res.Scheduled != 1 || !slices.Equal(listedByApplication(res), both) {
		t.Fatalf("%+v, %v", res, err)
	}
	if r.approveOn(t, owner) == "" || r.approveOn(t, one) != "" || r.approveOn(t, two) != "" {
		t.Errorf("owner %q, one %q, two %q", r.approveOn(t, owner), r.approveOn(t, one), r.approveOn(t, two))
	}

	// With no account of the address, nobody is dated.
	r.exec(t, `UPDATE judge SET email = 'shared@example.com' WHERE id IN ($1, $2)`, one, two)
	res, err = r.schedule(t, admin, h, atlanta(10), "shared@example.com")
	if err != nil || res.Scheduled != 0 || len(res.NotFound) != 0 || !slices.Equal(listedByApplication(res), both) {
		t.Errorf("%+v, %v", res, err)
	}
}

func TestADateTheDailyRunWouldNeverActOnIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "ends"), r.user(t, "admin", "admin")
	id := r.applicant(t, "judge", h, false)
	refused := func(what, date, message string) {
		t.Helper()
		_, err := r.byID(t, admin, h, date, id)
		rpctest.Refused(t, what, err, connect.CodeInvalidArgument, message)
	}

	r.exec(t, `UPDATE hackathon SET start_date = now(), end_date = $2 WHERE id = $1`, h, time.Now().In(jstime.Eastern).AddDate(0, 0, 5))
	refused("after the end", atlanta(6), "The date must be before the edition's last day.")
	refused("the last day", atlanta(5), "The date must be before the edition's last day.")
	r.exec(t, `UPDATE hackathon SET status = 'cancelled' WHERE id = $1`, h)
	refused("cancelled", atlanta(1), "This edition is over or not open to judges.")
	r.exec(t, `UPDATE hackathon SET status = 'open', start_date = now() - interval '3 days', end_date = now() - interval '1 day' WHERE id = $1`, h)
	refused("over", atlanta(1), "This edition is over or not open to judges.")
	if got := r.approveOn(t, id); got != "" {
		t.Errorf("dated by a refused call: %q", got)
	}
	// A date already there can still be cleared.
	if _, err := r.byID(t, admin, h, "", id); err != nil {
		t.Error(err)
	}
}

func TestDeclinedBannedAndUnreachableJudgesAreCountedNotDated(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "counted"), r.user(t, "admin", "admin")
	declined := r.applicant(t, "declined", h, false)
	r.exec(t, `UPDATE judge SET can_attend_in_person = false WHERE id = $1`, declined)
	banned := r.applicant(t, "banned", h, false)
	r.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('banned@example.com', 'test')`)
	silent := r.applicant(t, "silent", h, false)
	r.exec(t, `UPDATE judge SET email = '' WHERE id = $1`, silent)

	res, err := r.schedule(t, admin, h, atlanta(10), "declined@example.com", "banned@example.com", "silent@example.com")
	if err != nil || res.Scheduled != 0 || res.Ineligible != 3 || len(res.NotFound) != 0 || len(res.DifferentAccount) != 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	for _, id := range []string{declined, banned, silent} {
		if got := r.approveOn(t, id); got != "" {
			t.Errorf("judge %s approves %q", id, got)
		}
	}
}

func TestSchedulingTakesTodayInAtlantaOrLaterOnly(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "dates"), r.user(t, "admin", "admin")
	id := r.applicant(t, "judge", h, false)

	_, err := r.schedule(t, admin, h, atlanta(-1), "judge@example.com")
	rpctest.Refused(t, "yesterday", err, connect.CodeInvalidArgument, "The date can't be in the past.")
	if _, err := r.schedule(t, admin, h, "03/15/2030", "judge@example.com"); code(err) != connect.CodeInvalidArgument {
		t.Errorf("bad date: %v", err)
	}
	if _, err := r.schedule(t, admin, h, atlanta(0)); code(err) != connect.CodeInvalidArgument {
		t.Errorf("no emails: %v", err)
	}
	if _, err := r.schedule(t, admin, h, atlanta(0), make([]string, 501)...); code(err) != connect.CodeInvalidArgument {
		t.Errorf("501 emails: %v", err)
	}
	if got := r.approveOn(t, id); got != "" {
		t.Fatalf("scheduled by a refused call: %q", got)
	}
	if _, err := r.schedule(t, admin, h, atlanta(0), "judge@example.com"); err != nil {
		t.Fatal(err)
	}
}

func TestSchedulingIsOnlyForFullStaff(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition(t, "gate")
	id := r.applicant(t, "judge", h, false)
	for _, who := range []string{"judge", r.user(t, "scanner", "volunteer"), r.user(t, "stranger"), r.user(t, "bug", "bug_tester")} {
		if _, err := r.schedule(t, who, h, atlanta(1), "judge@example.com"); code(err) != connect.CodePermissionDenied {
			t.Errorf("%s: %v", who, err)
		}
	}
	if _, err := r.schedule(t, "", h, atlanta(1), "judge@example.com"); code(err) != connect.CodeUnauthenticated {
		t.Errorf("anonymous: %v", err)
	}
	if got := r.approveOn(t, id); got != "" {
		t.Errorf("scheduled: %q", got)
	}
}

func TestADueJudgeIsApprovedOnAtlantasDayAndMailedOnce(t *testing.T) {
	t.Parallel()
	r := cached(t)
	h := r.late(t, "due")
	id := r.scheduled(t, "judge", h, "2030-03-15")
	later := r.scheduled(t, "later", h, "2030-03-16")
	ask := func() bool {
		res, err := r.as("judge").IsJudge(t.Context(), connect.NewRequest(&queryv1.JudgeServiceIsJudgeRequest{HackathonId: &h}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.IsJudge
	}
	if ask() {
		t.Fatal("a judge before the day")
	}

	if approved, failed := r.approveDay(t, dueAt.Add(-time.Minute)); approved != 0 || failed != 0 || len(r.out.Sent()) != 0 {
		t.Fatalf("the evening before: %d approved, %d failed, %d mails", approved, failed, len(r.out.Sent()))
	}
	if approved, failed := r.approveDay(t, dueAt); approved != 1 || failed != 0 {
		t.Fatalf("on the day: %d approved, %d failed", approved, failed)
	}
	var active bool
	var status string
	r.scan(t, `SELECT j.is_active, a.status FROM judge j JOIN judge_assignment a ON a.judge_id = j.id WHERE j.id = $1`, id)(&active, &status)
	if !active || status != "approved" || r.approveOn(t, id) != "" {
		t.Errorf("active %v, %q, approves %q", active, status, r.approveOn(t, id))
	}
	if r.approveOn(t, later) != "2030-03-16" || r.count(t, `SELECT count(*) FROM judge WHERE is_active`) != 1 {
		t.Error("the judge who is not due moved")
	}
	// The cached answer is dropped, so the Judge tab appears at once.
	if !ask() {
		t.Error("still not a judge")
	}
	if approved, failed := r.approveDay(t, dueAt); approved != 0 || failed != 0 {
		t.Errorf("second run: %d approved, %d failed", approved, failed)
	}
	sent := r.out.Sent()
	want := mail.JudgeApproved(mail.HackathonParams{To: "judge@example.com", HackathonName: "Judge due", Host: origin})
	if len(sent) != 1 || sent[0].To != want.To || sent[0].Subject != want.Subject {
		t.Errorf("sent %+v", sent)
	}
}

func TestTheDailyRunLeavesDeclinedBannedUnreachableAndFinishedPending(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, over := r.late(t, "skips"), r.late(t, "over")
	declined := r.scheduled(t, "declined", h, "2030-03-15")
	r.exec(t, `UPDATE judge SET can_attend_in_person = false WHERE id = $1`, declined)
	banned := r.scheduled(t, "banned", h, "2030-03-15")
	r.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('banned@example.com', 'test')`)
	finished := r.scheduled(t, "finished", over, "2030-03-15")
	silent := r.scheduled(t, "silent", h, "2030-03-15")
	r.exec(t, `UPDATE judge SET email = NULL WHERE id = $1`, silent)
	r.exec(t, `UPDATE hackathon SET start_date = '2029-12-01', end_date = '2029-12-03' WHERE id = $1`, over)

	if approved, failed := r.approveDay(t, dueAt); approved != 0 || failed != 0 || len(r.out.Sent()) != 0 {
		t.Errorf("%d approved, %d failed, %d mails", approved, failed, len(r.out.Sent()))
	}
	for _, id := range []string{declined, banned, finished, silent} {
		if got := r.approveOn(t, id); got != "2030-03-15" {
			t.Errorf("judge %s approves %q", id, got)
		}
	}
}

func TestApprovingOrSuspendingByHandDropsTheSchedule(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.late(t, "byhand"), r.user(t, "admin", "admin")
	byHand := r.scheduled(t, "byhand", h, "2030-03-15")
	removed := r.scheduled(t, "removed", h, "2030-03-15")
	if err := r.setActive(t, admin, byHand, true); err != nil {
		t.Fatal(err)
	}
	if err := r.setActive(t, admin, removed, false); err != nil {
		t.Fatal(err)
	}
	if r.approveOn(t, byHand) != "" || r.approveOn(t, removed) != "" {
		t.Errorf("approves %q and %q", r.approveOn(t, byHand), r.approveOn(t, removed))
	}
	if approved, failed := r.approveDay(t, dueAt); approved != 0 || failed != 0 {
		t.Errorf("%d approved, %d failed", approved, failed)
	}
	if sent := r.out.Sent(); len(sent) != 1 {
		t.Errorf("sent %+v", sent)
	}
}

func TestARefusedEmailLeavesTheJudgePendingForTheNextRun(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.late(t, "bounce")
	bad := r.scheduled(t, "bad", h, "2030-03-15")
	good := r.scheduled(t, "good", h, "2030-03-15")
	r.out.Fail = func(e mail.Email) error {
		// Nothing shows while the email is still going.
		if r.count(t, `SELECT count(*) FROM judge j JOIN judge_assignment a ON a.judge_id = j.id
			WHERE j.user_id = split_part($1::text, '@', 1) AND (j.is_active OR a.status <> 'pending')`, e.To) != 0 {
			t.Errorf("%s shows approved before the email went", e.To)
		}
		if e.To == "bad@example.com" {
			return errors.New("connection reset")
		}
		return nil
	}
	if approved, failed := r.approveDay(t, dueAt); approved != 1 || failed != 1 {
		t.Fatalf("%d approved, %d failed", approved, failed)
	}
	if active, status := r.state(t, bad); active || status != "pending" || r.approveOn(t, bad) != "2030-03-15" {
		t.Errorf("bad: active %v, %q, approves %q", active, status, r.approveOn(t, bad))
	}
	if active, status := r.state(t, good); !active || status != "approved" || r.approveOn(t, good) != "" {
		t.Errorf("good: active %v, %q, approves %q", active, status, r.approveOn(t, good))
	}
	r.out.Fail = nil
	if approved, failed := r.approveDay(t, dueAt.Add(24*time.Hour)); approved != 1 || failed != 0 {
		t.Errorf("next run: %d approved, %d failed", approved, failed)
	}
	if sent := r.out.Sent(); len(sent) != 2 {
		t.Errorf("sent %+v", sent)
	}
}

func TestASendWithNoReplyKeepsTheApproval(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.scheduled(t, "judge", r.late(t, "noreply"), "2030-03-15")
	r.out.Fail = func(mail.Email) error { return fmt.Errorf("%w: %w", mail.ErrUnconfirmed, io.EOF) }

	if approved, failed := r.approveDay(t, dueAt); approved != 1 || failed != 0 {
		t.Fatalf("%d approved, %d failed", approved, failed)
	}
	if active, status := r.state(t, id); !active || status != "approved" || r.approveOn(t, id) != "" {
		t.Errorf("active %v, %q, approves %q", active, status, r.approveOn(t, id))
	}
}

func TestAnOverlappingRunFindsNothingToClaim(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.scheduled(t, "judge", r.late(t, "overlap"), "2030-03-15")
	var second, secondFailed int
	ran := false
	r.out.Fail = func(mail.Email) error {
		if !ran {
			ran = true
			second, secondFailed = r.approveDay(t, dueAt)
		}
		return nil
	}

	if approved, failed := r.approveDay(t, dueAt); approved != 1 || failed != 0 || second != 0 || secondFailed != 0 {
		t.Errorf("%d approved, %d failed; the other run %d and %d", approved, failed, second, secondFailed)
	}
	if sent := r.out.Sent(); len(sent) != 1 {
		t.Errorf("sent %+v", sent)
	}
}

func TestAnApprovalByHandDuringTheRunMailsOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.late(t, "during"), r.user(t, "admin", "admin")
	id := r.scheduled(t, "judge", h, "2030-03-15")
	byHand := make(chan error, 1)
	var once sync.Once
	r.out.Fail = func(mail.Email) error {
		once.Do(func() {
			go func() { byHand <- r.setActive(t, admin, id, true) }()
			// It has to wait for the row the run holds.
			for tries := 0; r.count(t, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == 0; tries++ {
				if tries == 500 {
					t.Error("the approval by hand did not wait")
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
		return nil
	}

	if approved, failed := r.approveDay(t, dueAt); approved != 1 || failed != 0 {
		t.Fatalf("%d approved, %d failed", approved, failed)
	}
	if err := <-byHand; err != nil {
		t.Fatal(err)
	}
	if sent := r.out.Sent(); len(sent) != 1 {
		t.Errorf("sent %+v", sent)
	}
}

func TestABanMadeDuringTheRunHoldsForTheJudgesAfterIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.late(t, "midway")
	r.scheduled(t, "first", h, "2030-03-15")
	second := r.scheduled(t, "second", h, "2030-03-15")
	r.out.Fail = func(mail.Email) error {
		r.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('second@example.com', 'test')`)
		return nil
	}

	if approved, failed := r.approveDay(t, dueAt); approved != 1 || failed != 0 {
		t.Errorf("%d approved, %d failed", approved, failed)
	}
	if active, _ := r.state(t, second); active || r.approveOn(t, second) != "2030-03-15" {
		t.Errorf("banned judge: active %v, approves %q", active, r.approveOn(t, second))
	}
}

func TestTheRunStopsWhenTheMailAccountIsOutOfQuota(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.late(t, "quota")
	r.scheduled(t, "one", h, "2030-03-15")
	r.scheduled(t, "two", h, "2030-03-15")
	tried := 0
	r.out.Fail = func(mail.Email) error {
		tried++
		return errors.New("550 5.4.5 Daily user sending quota exceeded")
	}
	if approved, failed := r.approveDay(t, dueAt); approved != 0 || failed != 1 || tried != 1 {
		t.Errorf("%d approved, %d failed, %d tried", approved, failed, tried)
	}
	if got := r.count(t, `SELECT count(*) FROM judge WHERE approve_on = '2030-03-15' AND NOT is_active`); got != 2 {
		t.Errorf("%d still scheduled", got)
	}
}
