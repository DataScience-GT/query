// ports: packages/api/src/.internal-tests/application-drafts.db.test.ts (the three-day reminder)
package reminders_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/mail"
	"github.com/DataScience-GT/query/sites/backend/internal/mail/mailtest"
	"github.com/DataScience-GT/query/sites/backend/internal/reminders"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const day = 24 * time.Hour

// now is fixed, so ages are exact.
var now = time.Date(2027, 1, 10, 15, 0, 0, 0, time.UTC)

type kit struct {
	t      *testing.T
	pool   *pgxpool.Pool
	outbox *mailtest.Outbox
	users  int
}

func newKit(t *testing.T) *kit {
	t.Helper()
	pool, _ := testdb.New(t)
	return &kit{t: t, pool: pool, outbox: &mailtest.Outbox{}}
}

func (k *kit) run(at time.Time) reminders.Run {
	k.t.Helper()
	run, err := reminders.Send(k.t.Context(), k.pool, k.outbox, at)
	if err != nil {
		k.t.Fatal(err)
	}
	return run
}

func (k *kit) exec(sql string, args ...any) {
	k.t.Helper()
	if _, err := k.pool.Exec(context.Background(), sql, args...); err != nil {
		k.t.Fatalf("%s: %v", sql, err)
	}
}

func one[T any](k *kit, sql string, args ...any) T {
	k.t.Helper()
	var v T
	if err := k.pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		k.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// hackathon is an edition. A fresh one per case keeps the cases apart.
func (k *kit) hackathon(tag, status string, deadline *time.Time) string {
	k.t.Helper()
	return one[string](k, `INSERT INTO hackathon (name, start_date, end_date, status, registration_deadline) VALUES ($1, '2027-02-26T14:00:00Z', '2027-02-28T17:00:00Z', $2, $3) RETURNING id`, "Rem "+tag, status, deadline)
}

// draft is a user with a draft last touched ageDays before now. address is the
// user's email, empty for one made from the tag.
func (k *kit) draft(h, tag string, ageDays float64, address string) (user, mailAddress string) {
	k.t.Helper()
	k.users++
	user = fmt.Sprintf("rem-%d-%s", k.users, tag)
	if address == "" {
		address = user + "@example.test"
	}
	k.exec(`INSERT INTO "user" (id, email) VALUES ($1, $2)`, user, address)
	k.exec(`INSERT INTO hackathon_application_draft (user_id, hackathon_id, data, updated_at) VALUES ($1, $2, '{"firstName":"Ada"}', $3)`, user, h, now.Add(-time.Duration(ageDays*float64(day))))
	return user, address
}

func (k *kit) mailedTo(addresses ...string) []string {
	var out []string
	for _, e := range k.outbox.Sent() {
		if slices.Contains(addresses, e.To) {
			out = append(out, e.To)
		}
	}
	slices.Sort(out)
	return out
}

func (k *kit) stamp(user, h string) *time.Time {
	k.t.Helper()
	return one[*time.Time](k, `SELECT reminder_sent_at FROM hackathon_application_draft WHERE user_id = $1 AND hackathon_id = $2`, user, h)
}

func TestItMailsOnlyStaleUnsubmittedDraftsOnAnOpenEditionAndNotBannedPeople(t *testing.T) {
	k := newKit(t)
	deadline := time.Date(2027, 1, 20, 4, 59, 0, 0, time.UTC)
	lapsedAt := now.Add(-time.Second)
	open := k.hackathon("open", "open", &deadline)
	noDeadline := k.hackathon("nodl", "open", nil)
	closed := k.hackathon("closed", "closed", nil)
	lapsed := k.hackathon("lapsed", "open", &lapsedAt)

	var want, skip []string
	add := func(h, tag string, age float64, mailed bool, address string) string {
		u, a := k.draft(h, tag, age, address)
		if mailed {
			want = append(want, a)
		} else {
			skip = append(skip, a)
		}
		return u
	}
	add(open, "stale", 4, true, "")
	add(open, "exactly3", 3, true, "") // at the cutoff counts
	add(noDeadline, "nodl", 5, true, "")
	add(open, "fresh", 2.9, false, "")
	add(closed, "closed", 5, false, "")
	add(lapsed, "lapsed", 5, false, "")
	already := add(open, "already", 5, false, "")
	k.exec(`UPDATE hackathon_application_draft SET reminder_sent_at = $2 WHERE user_id = $1`, already, now.Add(-day))

	registered := add(open, "registered", 5, false, "")
	k.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, 'pending')`, open, registered)
	judge := add(open, "judge", 5, false, "")
	k.exec(`INSERT INTO judge (hackathon_id, user_id, name) VALUES ($1, $2, 'J')`, open, judge)
	// Bans are keyed by trimmed, lowercased address.
	banned := " REM-Banned@Example.test "
	add(open, "banned", 5, false, banned)
	k.exec(`INSERT INTO hackathon_ban (email, reason) VALUES ($1, 'test')`, "rem-banned@example.test")

	run := k.run(now)
	if run.Failed != 0 || run.Claimed != len(want) || run.Sent != len(want) {
		t.Errorf("%+v for %d wanted", run, len(want))
	}
	everyone := append(slices.Clone(want), skip...)
	if got := k.mailedTo(everyone...); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		t.Errorf("mailed %v, want %v", got, want)
	}

	// The mail says what it is about, and links to the edition's page.
	var stale mail.Email
	for _, e := range k.outbox.Sent() {
		if strings.Contains(e.To, "stale") {
			stale = e
		}
	}
	if stale.Subject != "Finish your Rem open application" || stale.CTAURL != "https://datasciencegt.org/hackathons/"+open || stale.Heading != "Finish your application" {
		t.Errorf("the reminder is %+v", stale)
	}
	var withDeadline, without []string
	for _, e := range k.outbox.Sent() {
		for _, p := range e.Paragraphs {
			if strings.HasPrefix(p, "Applications close") {
				withDeadline = append(withDeadline, p)
			}
		}
		if strings.Contains(e.To, "-nodl@") {
			without = e.Paragraphs
		}
	}
	if !slices.Contains(withDeadline, "Applications close January 19.") || slices.ContainsFunc(without, func(p string) bool { return strings.HasPrefix(p, "Applications close") }) {
		t.Errorf("deadlines: %v / %v", withDeadline, without)
	}

	// Stamped, so tomorrow's run mails nobody again.
	if got := k.stamp("rem-1-stale", open); got == nil || !got.Equal(now) {
		t.Errorf("stamp %v, want %v", got, now)
	}
	k.outbox = &mailtest.Outbox{}
	k.run(now.Add(day))
	if got := k.mailedTo(want...); len(got) != 0 {
		t.Errorf("mailed again: %v", got)
	}
	// The one that was a day short has since waited three.
	if got := k.mailedTo(skip...); len(got) != 1 || !strings.Contains(got[0], "fresh") {
		t.Errorf("a day later: %v", got)
	}
}

func TestTwoRunsAtOnceNeverMailOneDraftTwice(t *testing.T) {
	k := newKit(t)
	h := k.hackathon("race", "open", nil)
	var addresses []string
	for i := range 40 {
		_, a := k.draft(h, fmt.Sprintf("race%d", i), 4, "")
		addresses = append(addresses, a)
	}

	var wg sync.WaitGroup
	runs := make([]reminders.Run, 3)
	for i := range runs {
		wg.Go(func() { runs[i] = k.run(now.Add(time.Duration(i) * time.Millisecond)) })
	}
	wg.Wait()

	// Each of the 40 exactly once, and no address mailed twice anywhere.
	to := k.mailedTo(addresses...)
	if len(to) != 40 || len(slices.Compact(slices.Clone(to))) != 40 {
		t.Errorf("%d mailed, %d distinct", len(to), len(slices.Compact(slices.Clone(to))))
	}
	// What the runs report adds up to what left the building.
	sent, claimed := 0, 0
	for _, r := range runs {
		sent, claimed = sent+r.Sent, claimed+r.Claimed
	}
	if sent != 40 || claimed != 40 {
		t.Errorf("sent %d, claimed %d", sent, claimed)
	}
}

// slow is a sender that holds every send until released, so a run is mid-send when
// a retry arrives.
type slow struct {
	release  chan struct{}
	inFlight chan struct{}
	inner    mail.Sender
}

func (s *slow) Send(ctx context.Context, e mail.Email) error {
	s.inFlight <- struct{}{}
	<-s.release
	return s.inner.Send(ctx, e)
}

// A Scheduler retry while the first run is still mailing sends nothing twice,
// because the claim comes first.
func TestARetryWhileTheFirstRunIsStillMailingSendsNothingTwice(t *testing.T) {
	k := newKit(t)
	h := k.hackathon("retry", "open", nil)
	var addresses, users []string
	for i := range 5 {
		u, a := k.draft(h, fmt.Sprintf("retry%d", i), 4, "")
		addresses, users = append(addresses, a), append(users, u)
	}
	hold := &slow{release: make(chan struct{}), inFlight: make(chan struct{}, 10), inner: k.outbox}

	first := make(chan reminders.Run, 1)
	go func() {
		run, err := reminders.Send(context.Background(), k.pool, hold, now)
		if err != nil {
			t.Error(err)
		}
		first <- run
	}()
	for range 5 {
		<-hold.inFlight
	}

	// Nothing has left yet, and every draft is already stamped as taken.
	if got := k.mailedTo(addresses...); len(got) != 0 {
		t.Errorf("mailed early: %v", got)
	}
	for _, u := range users {
		if k.stamp(u, h) == nil {
			t.Errorf("%s is not claimed", u)
		}
	}
	if retry := k.run(now.Add(time.Minute)); retry != (reminders.Run{}) {
		t.Errorf("the retry: %+v", retry)
	}

	close(hold.release)
	if run := <-first; run != (reminders.Run{Claimed: 5, Sent: 5}) {
		t.Errorf("the first run: %+v", run)
	}
	if got := k.mailedTo(addresses...); len(got) != 5 {
		t.Errorf("mailed %v", got)
	}
	// And a retry after it finished has nothing left either.
	if run := k.run(now.Add(2 * time.Minute)); run != (reminders.Run{}) {
		t.Errorf("a later retry: %+v", run)
	}
	if got := k.mailedTo(addresses...); len(got) != 5 {
		t.Errorf("mailed %d in all", len(got))
	}
}

// Postgres re-checks only the outer WHERE after waiting on a row lock, so every
// condition that can change under the claim is repeated there: a draft that was
// mailed or saved while the run waited is not mailed.
func TestADraftTheRunHadToWaitForIsCheckedAgain(t *testing.T) {
	k := newKit(t)
	h := k.hackathon("lock", "open", nil)
	taken, takenAddress := k.draft(h, "taken", 4, "")
	edited, editedAddress := k.draft(h, "edited", 4, "")

	// Two writers hold their rows while a run is mid-statement: a rival run that has
	// just stamped one, and an applicant who has just saved the other.
	tx, err := k.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []struct{ q, user string }{
		{`UPDATE hackathon_application_draft SET reminder_sent_at = $2 WHERE user_id = $1`, taken},
		{`UPDATE hackathon_application_draft SET updated_at = $2 WHERE user_id = $1`, edited},
	} {
		var at any = now.Add(-time.Second)
		if strings.Contains(sql.q, "updated_at") {
			at = now
		}
		if _, err := tx.Exec(t.Context(), sql.q, sql.user, at); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan reminders.Run, 1)
	go func() {
		run, err := reminders.Send(context.Background(), k.pool, k.outbox, now)
		if err != nil {
			t.Error(err)
		}
		done <- run
	}()
	time.Sleep(600 * time.Millisecond)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if run := <-done; run.Sent != 0 {
		t.Errorf("%+v", run)
	}

	if got := k.mailedTo(takenAddress, editedAddress); len(got) != 0 {
		t.Errorf("mailed %v", got)
	}
	if k.stamp(edited, h) != nil {
		t.Error("a draft saved while the run waited was stamped")
	}
}

func TestOneRunSendsAtMostOneBatchAndPicksUpTheRestNextTime(t *testing.T) {
	k := newKit(t)
	h := k.hackathon("batch", "open", nil)
	total := reminders.Batch + 5
	// Oldest first, so the batch is the people who have waited longest.
	for i := range total {
		k.users++
		user := fmt.Sprintf("batch%d", i)
		k.exec(`INSERT INTO "user" (id, email) VALUES ($1, $2)`, user, user+"@example.test")
		k.exec(`INSERT INTO hackathon_application_draft (user_id, hackathon_id, data, updated_at) VALUES ($1, $2, '{}', $3)`, user, h, now.Add(-4*day-time.Duration(total-i)*time.Second))
	}

	first := k.run(now)
	if first.Claimed != reminders.Batch || first.Sent != first.Claimed || len(k.outbox.Sent()) != reminders.Batch {
		t.Errorf("the first run: %+v, %d mailed", first, len(k.outbox.Sent()))
	}
	// The newest five wait for the next run.
	var waiting []string
	for _, e := range k.outbox.Sent() {
		waiting = append(waiting, e.To)
	}
	if slices.Contains(waiting, "batch104@example.test") {
		t.Error("the newest draft went first")
	}
	// The rest follow on later runs, each person once.
	for range 3 {
		k.run(now)
	}
	sent := k.outbox.Sent()
	seen := map[string]bool{}
	for _, e := range sent {
		seen[e.To] = true
	}
	if len(sent) != total || len(seen) != total {
		t.Errorf("%d mailed to %d people, want %d", len(sent), len(seen), total)
	}
}

func TestAMailTheProviderRefusesGivesItsClaimBackSoTheNextRunRetriesOnlyThose(t *testing.T) {
	k := newKit(t)
	h := k.hackathon("fail", "open", nil)
	good, goodAddress := k.draft(h, "good", 4, "")
	bad, badAddress := k.draft(h, "bad", 4, "")
	k.outbox.Fail = func(e mail.Email) error {
		if e.To == badAddress {
			return errors.New("550 mailbox full")
		}
		return nil
	}

	first := k.run(now)
	if first.Failed != 1 || first.Sent != 1 || first.Claimed != 2 {
		t.Errorf("%+v", first)
	}
	if got := k.mailedTo(goodAddress, badAddress); !slices.Equal(got, []string{goodAddress}) {
		t.Errorf("mailed %v", got)
	}
	if got := k.stamp(good, h); got == nil || !got.Equal(now) {
		t.Errorf("the mailed draft is stamped %v", got)
	}
	if k.stamp(bad, h) != nil {
		t.Error("the refused draft keeps its claim")
	}

	k.outbox.Fail = nil
	k.outbox = &mailtest.Outbox{}
	k.run(now.Add(day))
	if got := k.mailedTo(goodAddress, badAddress); !slices.Equal(got, []string{badAddress}) {
		t.Errorf("the next run mailed %v", got)
	}
}

// The claim is not given back by a run that was cut short, and it is only given
// back when it is the run's own stamp.
func TestAClaimAnotherRunHasSinceTakenIsNotGivenBack(t *testing.T) {
	k := newKit(t)
	h := k.hackathon("own", "open", nil)
	user, address := k.draft(h, "own", 4, "")
	k.outbox.Fail = func(e mail.Email) error {
		if e.To == address {
			// While this send fails, another run has claimed the draft with its own stamp.
			k.exec(`UPDATE hackathon_application_draft SET reminder_sent_at = $2 WHERE user_id = $1`, user, now.Add(time.Hour))
			return errors.New("550 mailbox full")
		}
		return nil
	}
	if run := k.run(now); run.Failed != 1 {
		t.Fatalf("%+v", run)
	}
	if got := k.stamp(user, h); got == nil || !got.Equal(now.Add(time.Hour)) {
		t.Errorf("the other run's claim is %v", got)
	}
}

// An edit after the reminder does not clear the stamp, so the person is never
// mailed twice.
func TestADraftEditedAfterItsReminderIsNotMailedAgain(t *testing.T) {
	k := newKit(t)
	h := k.hackathon("edit", "open", nil)
	user, address := k.draft(h, "edit", 5, "")
	k.exec(`UPDATE hackathon_application_draft SET reminder_sent_at = $2, updated_at = $3 WHERE user_id = $1`, user, now.Add(-2*day), now.Add(-time.Minute))
	// Stale again by then, but already mailed once.
	k.run(now.Add(10 * day))
	if got := k.mailedTo(address); len(got) != 0 {
		t.Errorf("mailed %v", got)
	}
}

func TestNothingToMailIsAQuietRun(t *testing.T) {
	k := newKit(t)
	if run := k.run(now); run != (reminders.Run{}) {
		t.Errorf("%+v", run)
	}
}
