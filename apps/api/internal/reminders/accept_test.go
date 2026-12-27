// ports: none, new in the Go backend
package reminders_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/reminders"
)

var (
	// approvedOn is when the people below were approved.
	approvedOn = time.Date(2030, 3, 1, 15, 0, 0, 0, time.UTC)
	// farStart leaves room for every reminder before the edition starts.
	farStart = time.Date(2030, 9, 1, 14, 0, 0, 0, time.UTC)
)

func date(year int, month time.Month, dayOfMonth int) pgtype.Date {
	return pgtype.Date{Time: time.Date(year, month, dayOfMonth, 0, 0, 0, 0, time.UTC), Valid: true}
}

func (k *kit) accept(at time.Time) reminders.Run {
	k.t.Helper()
	run, err := reminders.SendAcceptance(k.t.Context(), k.pool, k.outbox, at)
	if err != nil {
		k.t.Fatal(err)
	}
	return run
}

func (k *kit) edition(tag, status string, start time.Time) string {
	k.t.Helper()
	return one[string](k, `INSERT INTO hackathon (name, start_date, end_date, status) VALUES ($1, $2, $2, $3) RETURNING id`, "Spot "+tag, start, status)
}

func (k *kit) account(tag string) (user, address string) {
	k.t.Helper()
	k.users++
	user = fmt.Sprintf("spot-%d-%s", k.users, tag)
	address = user + "@example.com"
	k.exec(`INSERT INTO "user" (id, email) VALUES ($1, $2)`, user, address)
	return user, address
}

// judge is an approved judge of h who has not answered.
func (k *kit) judge(h, tag string) (id, address string) {
	k.t.Helper()
	user, address := k.account(tag)
	id = one[string](k, `INSERT INTO judge (user_id, hackathon_id, email, is_active, approved_at) VALUES ($1, $2, $3, true, $4) RETURNING id`, user, h, address, approvedOn)
	return id, address
}

// hacker is an accepted hacker of h, mailed the news, who has not confirmed.
func (k *kit) hacker(h, tag string) (id, address string) {
	k.t.Helper()
	user, address := k.account(tag)
	id = one[string](k, `INSERT INTO hackathon_participant (user_id, hackathon_id, registration_status, acceptance_email_sent_at, approved_at)
		VALUES ($1, $2, 'approved', $3, $3) RETURNING id`, user, h, approvedOn)
	return id, address
}

// reminded is the stamp and count of a row of table, which is judge or
// hackathon_participant.
func (k *kit) reminded(table, id string) (at *time.Time, count int) {
	k.t.Helper()
	if err := k.pool.QueryRow(context.Background(), `SELECT spot_reminded_at, spot_reminder_count FROM `+table+` WHERE id = $1`, id).Scan(&at, &count); err != nil {
		k.t.Fatal(err)
	}
	return at, count
}

func (k *kit) mails(address string) (n int) {
	for _, e := range k.outbox.Sent() {
		if e.To == address {
			n++
		}
	}
	return n
}

func TestAnAcceptedPersonIsRemindedAfterThreeDaysThenWeeklyFourTimesAtMost(t *testing.T) {
	k := newKit(t)
	h := k.edition("cadence", "open", farStart)
	_, judge := k.judge(h, "judge")
	_, hacker := k.hacker(h, "hacker")

	for _, step := range []struct {
		since time.Duration
		sent  int
	}{
		{3*day - time.Minute, 0},
		{3 * day, 2},
		// A second run sends nothing.
		{3 * day, 0},
		// Six days on is too soon. A week is enough even an hour short, as on the
		// spring clock change.
		{9 * day, 0},
		{10*day - time.Hour, 2},
		{16 * day, 0},
		{17 * day, 2},
		{24 * day, 2},
		{31 * day, 0},
		{90 * day, 0},
	} {
		want := reminders.Run{Claimed: step.sent, Sent: step.sent}
		if got := k.accept(approvedOn.Add(step.since)); got != want {
			t.Errorf("%v after approval: %+v, want %+v", step.since, got, want)
		}
	}
	if k.mails(judge) != 4 || k.mails(hacker) != 4 {
		t.Errorf("the judge got %d reminders and the hacker %d, want 4 each", k.mails(judge), k.mails(hacker))
	}
	for _, e := range k.outbox.Sent() {
		want := "https://datasciencegt.org/judge"
		if e.To == hacker {
			want = "https://datasciencegt.org/hackathons/" + h
		}
		if e.CTAURL != want {
			t.Errorf("the button goes to %s, want %s", e.CTAURL, want)
		}
	}
}

func TestNobodyIsRemindedWhoAnsweredLostTheApprovalOrHasNothingAhead(t *testing.T) {
	k := newKit(t)
	open := k.edition("skips", "open", farStart)
	at := approvedOn.Add(5 * day)

	judges := map[string]string{
		"accepted":   `UPDATE judge SET spot_accepted_at = now() WHERE id = $1`,
		"declined":   `UPDATE judge SET can_attend_in_person = false WHERE id = $1`,
		"suspended":  `UPDATE judge SET is_active = false WHERE id = $1`,
		"checked in": `UPDATE judge SET checked_in_at = now() WHERE id = $1`,
		"no address": `UPDATE judge SET email = ' ' WHERE id = $1`,
		"banned":     `INSERT INTO hackathon_ban (email, reason) SELECT u.email, 'x' FROM judge j JOIN "user" u ON u.id = j.user_id WHERE j.id = $1`,
	}
	for tag, sql := range judges {
		id, _ := k.judge(open, tag)
		k.exec(sql, id)
	}
	hackers := map[string]string{
		"confirmed":    `UPDATE hackathon_participant SET attendance_confirmed_at = now() WHERE id = $1`,
		"checked in":   `UPDATE hackathon_participant SET registration_status = 'checked_in' WHERE id = $1`,
		"arrived":      `UPDATE hackathon_participant SET checked_in_at = now() WHERE id = $1`,
		"pending":      `UPDATE hackathon_participant SET registration_status = 'pending' WHERE id = $1`,
		"waitlisted":   `UPDATE hackathon_participant SET registration_status = 'waitlisted' WHERE id = $1`,
		"rejected":     `UPDATE hackathon_participant SET registration_status = 'rejected' WHERE id = $1`,
		"never mailed": `UPDATE hackathon_participant SET acceptance_email_sent_at = NULL WHERE id = $1`,
		"banned":       `INSERT INTO hackathon_ban (email, reason) SELECT u.email, 'x' FROM hackathon_participant p JOIN "user" u ON u.id = p.user_id WHERE p.id = $1`,
	}
	for tag, sql := range hackers {
		id, _ := k.hacker(open, tag)
		k.exec(sql, id)
	}
	for tag, h := range map[string]string{
		"started":   k.edition("started", "in_progress", at.Add(-time.Hour)),
		"draft":     k.edition("draft", "draft", farStart),
		"completed": k.edition("completed", "completed", farStart),
		"cancelled": k.edition("cancelled", "cancelled", farStart),
	} {
		k.judge(h, tag)
		k.hacker(h, tag)
	}
	private := k.edition("private", "open", farStart)
	k.exec(`UPDATE hackathon SET is_public = false WHERE id = $1`, private)
	k.judge(private, "private")
	// One of each who is due, so that nothing above passes by mailing nobody.
	due, judge := k.judge(open, "due")
	k.exec(`UPDATE judge SET can_attend_in_person = true WHERE id = $1`, due)
	_, hacker := k.hacker(open, "due")

	if got := k.accept(at); got != (reminders.Run{Claimed: 2, Sent: 2}) {
		t.Errorf("%+v, want two sent", got)
	}
	var to []string
	for _, e := range k.outbox.Sent() {
		to = append(to, e.To)
	}
	slices.Sort(to)
	want := []string{judge, hacker}
	slices.Sort(want)
	if !slices.Equal(to, want) {
		t.Errorf("mailed %v, want %v", to, want)
	}
}

// An approval from before the column counts from when the row was made.
func TestAJudgeWithNoApprovalTimeIsCountedFromTheRow(t *testing.T) {
	k := newKit(t)
	id, _ := k.judge(k.edition("old", "open", farStart), "old")
	k.exec(`UPDATE judge SET approved_at = NULL, created_at = $2 WHERE id = $1`, id, approvedOn)
	if got := k.accept(approvedOn.Add(2 * day)); got.Sent != 0 {
		t.Errorf("after two days %+v", got)
	}
	if got := k.accept(approvedOn.Add(3 * day)); got.Sent != 1 {
		t.Errorf("after three days %+v", got)
	}
	if got := k.accept(approvedOn.Add(4 * day)); got.Sent != 0 {
		t.Errorf("the next day %+v", got)
	}
}

func TestARefusedReminderIsTriedAgainAndOneWithNoReplyIsNot(t *testing.T) {
	k := newKit(t)
	h := k.edition("refused", "open", farStart)
	judgeID, judge := k.judge(h, "judge")
	hackerID, hacker := k.hacker(h, "hacker")
	k.outbox.Fail = func(e mail.Email) error {
		if e.To == judge {
			return errors.New("bounced")
		}
		return fmt.Errorf("%w: connection reset", mail.ErrUnconfirmed)
	}

	if got := k.accept(approvedOn.Add(3 * day)); got != (reminders.Run{Claimed: 2, Sent: 1, Failed: 1}) {
		t.Errorf("%+v", got)
	}
	if at, n := k.reminded("judge", judgeID); at != nil || n != 0 {
		t.Errorf("the refused claim was kept: %v, %d", at, n)
	}
	if at, n := k.reminded("hackathon_participant", hackerID); at == nil || n != 1 {
		t.Errorf("the claim with no reply was given back: %v, %d", at, n)
	}

	k.outbox.Fail = nil
	if got := k.accept(approvedOn.Add(4 * day)); got != (reminders.Run{Claimed: 1, Sent: 1}) || k.mails(judge) != 1 || k.mails(hacker) != 0 {
		t.Errorf("the next run %+v, judge %d, hacker %d", got, k.mails(judge), k.mails(hacker))
	}

	// A refused later reminder puts the earlier stamp and count back.
	first, _ := k.reminded("judge", judgeID)
	k.outbox.Fail = func(mail.Email) error { return errors.New("bounced") }
	k.accept(approvedOn.Add(20 * day))
	if at, n := k.reminded("judge", judgeID); at == nil || first == nil || !at.Equal(*first) || n != 1 {
		t.Errorf("after a refused second reminder: %v, %d, want %v and 1", at, n, first)
	}
}

func TestAnOutOfQuotaAnswerStopsTheRunAndKeepsNoClaim(t *testing.T) {
	k := newKit(t)
	h := k.edition("quota", "open", farStart)
	for i := range 30 {
		k.judge(h, fmt.Sprintf("q%d", i))
	}
	k.hacker(h, "hacker")
	k.outbox.Fail = func(mail.Email) error { return errors.New("454 4.7.0 sending quota exceeded") }

	got := k.accept(approvedOn.Add(3 * day))
	// Only those already started when the first answer came back.
	if got.Claimed == 0 || got.Claimed > 10 || got.Sent != 0 || got.Failed != got.Claimed {
		t.Errorf("%+v", got)
	}
	if n := one[int](k, `SELECT (SELECT count(*) FROM judge WHERE spot_reminded_at IS NOT NULL OR spot_reminder_count <> 0)
		+ (SELECT count(*) FROM hackathon_participant WHERE spot_reminded_at IS NOT NULL OR spot_reminder_count <> 0)`); n != 0 {
		t.Errorf("%d claims kept", n)
	}
}

// mailServer is the real sender talking to a server on this machine that answers
// reply to command and accepts everything else. asked counts that command.
func mailServer(t *testing.T, command, reply string) (sender *mail.Mailer, asked *atomic.Int32) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	asked = &atomic.Int32{}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				_, _ = io.WriteString(c, "220 test ESMTP\r\n")
				for lines := bufio.NewScanner(c); lines.Scan(); {
					answer := "250 OK"
					if strings.HasPrefix(lines.Text(), command) {
						asked.Add(1)
						answer = reply
					}
					_, _ = io.WriteString(c, answer+"\r\n")
				}
			}()
		}
	}()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"EMAIL_SERVER_HOST": "127.0.0.1", "EMAIL_SERVER_PORT": port}
	sender = mail.FromEnv(func(key string) string { return env[key] })
	t.Cleanup(sender.Close)
	return sender, asked
}

func TestAnAddressThatIsNoGoodKeepsItsClaim(t *testing.T) {
	k := newKit(t)
	id, _ := k.judge(k.edition("gone", "open", farStart), "gone")
	sender, asked := mailServer(t, "RCPT TO:", "550 5.1.1 No such user")

	for _, step := range []struct {
		since time.Duration
		want  reminders.Run
	}{
		{3 * day, reminders.Run{Claimed: 1, Failed: 1}},
		{4 * day, reminders.Run{}},
	} {
		got, err := reminders.SendAcceptance(t.Context(), k.pool, sender, approvedOn.Add(step.since))
		if err != nil || got != step.want {
			t.Errorf("%v after approval: %+v %v, want %+v", step.since, got, err, step.want)
		}
	}
	if _, n := k.reminded("judge", id); n != 1 || asked.Load() != 1 {
		t.Errorf("count %d, the address was offered %d times", n, asked.Load())
	}
}

func TestAFailureThatIsTheAccountsStopsTheRunAndKeepsNoClaim(t *testing.T) {
	k := newKit(t)
	h := k.edition("account", "open", farStart)
	for i := range 30 {
		k.judge(h, fmt.Sprintf("a%d", i))
	}
	sender, asked := mailServer(t, "MAIL FROM:", "530 5.7.0 Authentication required")

	got, err := reminders.SendAcceptance(t.Context(), k.pool, sender, approvedOn.Add(3*day))
	// Only those already started when the first answer came back.
	if err != nil || got.Claimed == 0 || got.Claimed > 10 || got.Sent != 0 || got.Failed != got.Claimed || int(asked.Load()) > got.Claimed {
		t.Errorf("%+v %v, the server was asked %d times", got, err, asked.Load())
	}
	if n := one[int](k, `SELECT count(*) FROM judge WHERE spot_reminded_at IS NOT NULL OR spot_reminder_count <> 0`); n != 0 {
		t.Errorf("%d claims kept", n)
	}
}

func TestARunSendsAHundredAtMostAndJudgesFirst(t *testing.T) {
	k := newKit(t)
	h := k.edition("cap", "open", farStart)
	k.exec(`WITH u AS (INSERT INTO "user" (id, email) SELECT 'bulk-' || n, 'bulk-' || n || '@example.com' FROM generate_series(1, 99) n RETURNING id, email)
		INSERT INTO judge (user_id, hackathon_id, email, is_active, approved_at) SELECT id, $1, email, true, $2 FROM u`, h, approvedOn)
	for i := range 3 {
		k.hacker(h, fmt.Sprintf("h%d", i))
	}

	if got := k.accept(approvedOn.Add(3 * day)); got != (reminders.Run{Claimed: reminders.AcceptBatch, Sent: reminders.AcceptBatch}) {
		t.Errorf("first run %+v", got)
	}
	judges := 0
	for _, e := range k.outbox.Sent() {
		if strings.HasPrefix(e.To, "bulk-") {
			judges++
		}
	}
	if judges != 99 {
		t.Errorf("%d judges mailed in the first run, want all 99", judges)
	}
	if got := k.accept(approvedOn.Add(3 * day)); got != (reminders.Run{Claimed: 2, Sent: 2}) {
		t.Errorf("second run %+v, want the two hackers left", got)
	}
}

func TestTwoRunsAtOnceMailEachPersonOnce(t *testing.T) {
	k := newKit(t)
	h := k.edition("overlap", "open", farStart)
	var addresses []string
	for i := range 20 {
		_, judge := k.judge(h, fmt.Sprintf("j%d", i))
		_, hacker := k.hacker(h, fmt.Sprintf("h%d", i))
		addresses = append(addresses, judge, hacker)
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if _, err := reminders.SendAcceptance(context.Background(), k.pool, k.outbox, approvedOn.Add(3*day)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for _, a := range addresses {
		if n := k.mails(a); n != 1 {
			t.Errorf("%s got %d reminders", a, n)
		}
	}
}

func TestAnApprovalTakenBackAndGivenAgainStartsOver(t *testing.T) {
	k := newKit(t)
	h := k.edition("again", "open", farStart)
	judgeID, judge := k.judge(h, "judge")
	hackerID, hacker := k.hacker(h, "hacker")
	for _, since := range []int{3, 10, 17, 24} {
		k.accept(approvedOn.Add(time.Duration(since) * day))
	}

	q, ctx := dbq.New(k.pool), t.Context()
	again := approvedOn.Add(40 * day)
	for _, active := range []bool{false, true} {
		if _, err := q.JudgeSetActive(ctx, dbq.JudgeSetActiveParams{ID: judgeID, Active: active, Now: again}); err != nil {
			t.Fatal(err)
		}
	}
	for _, status := range []string{"rejected", "approved"} {
		if _, err := q.ParticipantSetStatus(ctx, dbq.ParticipantSetStatusParams{ID: hackerID, Status: status, Now: again}); err != nil {
			t.Fatal(err)
		}
	}

	if got := k.accept(again.Add(3*day - time.Minute)); got.Sent != 0 {
		t.Errorf("before three days: %+v", got)
	}
	if got := k.accept(again.Add(3 * day)); got.Sent != 2 || k.mails(judge) != 5 || k.mails(hacker) != 5 {
		t.Errorf("after three days: %+v, judge %d, hacker %d", got, k.mails(judge), k.mails(hacker))
	}
	for table, id := range map[string]string{"judge": judgeID, "hackathon_participant": hackerID} {
		if _, n := k.reminded(table, id); n != 1 {
			t.Errorf("%s count %d, want 1", table, n)
		}
	}
}

// Every statement that gives an approval stamps when, and giving one that is
// already held leaves the time alone.
func TestEveryApprovalIsStamped(t *testing.T) {
	k := newKit(t)
	h := k.edition("stamps", "open", farStart)
	q, ctx := dbq.New(k.pool), t.Context()
	first, later := approvedOn, approvedOn.Add(day)
	stamped := func(what, table, id string, want time.Time) {
		t.Helper()
		got := one[*time.Time](k, `SELECT approved_at FROM `+table+` WHERE id = $1`, id)
		if got == nil || !got.Equal(want) {
			t.Errorf("%s: approved_at %v, want %v", what, got, want)
		}
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	pending := func(tag string) string {
		user, _ := k.account(tag)
		return one[string](k, `INSERT INTO hackathon_participant (user_id, hackathon_id, registration_status) VALUES ($1, $2, 'pending') RETURNING id`, user, h)
	}
	for tag, approve := range map[string]func(id string, at time.Time) error{
		"one": func(id string, at time.Time) error {
			_, err := q.ParticipantSetStatus(ctx, dbq.ParticipantSetStatusParams{ID: id, Status: "approved", Now: at})
			return err
		},
		"batch": func(id string, at time.Time) error {
			_, err := q.BatchSetStatus(ctx, dbq.BatchSetStatusParams{Status: "approved", Now: at, Ids: []string{id}, HackathonID: h})
			return err
		},
		"mass": func(id string, at time.Time) error {
			return q.MassAccept(ctx, dbq.MassAcceptParams{Now: at, Ids: []string{id}, HackathonID: h})
		},
	} {
		id := pending(tag)
		check(approve(id, first))
		stamped(tag, "hackathon_participant", id, first)
		check(approve(id, later))
		stamped(tag+" again", "hackathon_participant", id, first)
	}
	wave := pending("wave")
	check(q.WaveAccept(ctx, dbq.WaveAcceptParams{Wave: 1, Now: first, Ids: []string{wave}}))
	stamped("wave", "hackathon_participant", wave, first)

	user, address := k.account("added")
	added, err := q.JudgeAdd(ctx, dbq.JudgeAddParams{UserID: user, HackathonID: h, Email: &address, ApprovedAt: &first})
	check(err)
	stamped("added", "judge", added.ID, first)
	_, err = q.JudgeSetActive(ctx, dbq.JudgeSetActiveParams{ID: added.ID, Active: true, Now: later})
	check(err)
	stamped("approved again", "judge", added.ID, first)
	_, err = q.JudgeSetActive(ctx, dbq.JudgeSetActiveParams{ID: added.ID, Active: false, Now: later})
	check(err)
	if got := one[*time.Time](k, `SELECT approved_at FROM judge WHERE id = $1`, added.ID); got != nil {
		t.Errorf("suspended: approved_at %v", got)
	}

	dated, _ := k.judge(h, "dated")
	k.exec(`UPDATE judge SET is_active = false, approved_at = NULL, approve_on = '2030-03-01' WHERE id = $1`, dated)
	_, err = q.JudgeClaimScheduled(ctx, dbq.JudgeClaimScheduledParams{ID: dated, Now: later, Today: date(2030, 3, 2)})
	check(err)
	stamped("dated", "judge", dated, later)
}
