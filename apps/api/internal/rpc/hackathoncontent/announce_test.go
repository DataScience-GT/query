// ports: packages/api/src/.internal-tests/announcements.test.ts, packages/api/src/.internal-tests/announcements-judges.db.test.ts
package hackathoncontent_test

import (
	"context"
	"errors"
	"fmt"
	"net/textproto"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

// quota is what Gmail answers once the sending account is out of its day's mail.
var quota = &textproto.Error{Code: 550, Msg: "5.4.5 Daily user sending quota exceeded."}

// announced is an edition with an admin and two people on its interest list.
type announced struct {
	*rig
	hackathon string
}

func newAnnounced(t *testing.T) announced {
	t.Helper()
	r := newRig(t)
	r.admin(t, "organiser", "admin")
	h := r.hackathon(t, "Hacklytics", "open")
	for _, id := range []string{"ada", "grace"} {
		r.user(t, id)
		r.exec(t, `INSERT INTO hackathon_interest (hackathon_id, user_id) VALUES ($1, $2)`, h, id)
	}
	return announced{r, h}
}

func (a announced) compose(audience string) *queryv1.HackathonContentServiceCreateAnnouncementRequest {
	return &queryv1.HackathonContentServiceCreateAnnouncementRequest{
		HackathonId: a.hackathon, Audience: audience, Subject: "Registration is open", Heading: "Registration is open",
		Body: "Applications close soon.",
	}
}

func (a announced) create(t *testing.T, req *queryv1.HackathonContentServiceCreateAnnouncementRequest) (*queryv1.HackathonContentServiceCreateAnnouncementResponse, error) {
	t.Helper()
	res, err := a.as("organiser").CreateAnnouncement(t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (a announced) mustCreate(t *testing.T, audience string) string {
	t.Helper()
	res, err := a.create(t, a.compose(audience))
	if err != nil {
		t.Fatal(err)
	}
	return res.AnnouncementId
}

func (a announced) sendBatch(t *testing.T, id string) *queryv1.HackathonContentServiceSendBatchResponse {
	t.Helper()
	res, err := a.as("organiser").SendBatch(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceSendBatchRequest{AnnouncementId: id}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// recipients are the emails of an announcement's rows, sorted.
func (a announced) recipients(t *testing.T, id string) []string {
	t.Helper()
	rows, err := a.pool.Query(t.Context(), `SELECT email FROM hackathon_announcement_recipient WHERE announcement_id = $1 ORDER BY email`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var emails []string
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			t.Fatal(err)
		}
		emails = append(emails, e)
	}
	return emails
}

// A composed announcement sends nothing: the batches are a separate call, which is
// what makes the send resumable at all.
func TestComposingFreezesTheAudienceAndSendsNothing(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	res, err := a.create(t, a.compose("interested"))
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalRecipients != 2 || res.InAppOnly {
		t.Errorf("got %v", res)
	}
	if got := a.recipients(t, res.AnnouncementId); !slices.Equal(got, []string{"ada@gatech.edu", "grace@gatech.edu"}) {
		t.Errorf("recipients = %q", got)
	}
	if len(a.mail.Sent()) != 0 {
		t.Errorf("composing sent %d emails", len(a.mail.Sent()))
	}
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement_recipient WHERE announcement_id = $1 AND (sent_at IS NOT NULL OR claimed_at IS NOT NULL)`, res.AnnouncementId); n != 0 {
		t.Errorf("%d recipients were born sent or claimed", n)
	}
}

func TestComposingStoresTheMessageTrimmed(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	req := a.compose("interested")
	req.Subject, req.Heading, req.Body = "  Hello  ", "\tHeading\n", " Body "
	req.CtaLabel, req.CtaUrl = new(" Apply "), new("https://datasciencegt.org/hacklytics")
	res, err := a.create(t, req)
	if err != nil {
		t.Fatal(err)
	}
	var subject, heading, body, label string
	if err := a.pool.QueryRow(t.Context(), `SELECT subject, heading, body, cta_label FROM hackathon_announcement WHERE id = $1`, res.AnnouncementId).Scan(&subject, &heading, &body, &label); err != nil {
		t.Fatal(err)
	}
	if subject != "Hello" || heading != "Heading" || body != "Body" || label != "Apply" {
		t.Errorf("stored %q %q %q %q", subject, heading, body, label)
	}
}

func TestComposingChecksTheMessage(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	tests := []struct {
		name   string
		change func(*queryv1.HackathonContentServiceCreateAnnouncementRequest)
		want   []string
	}{
		{"a blank subject", func(r *queryv1.HackathonContentServiceCreateAnnouncementRequest) { r.Subject = "   " }, []string{"Too small: expected string to have >=1 characters"}},
		{"a long heading", func(r *queryv1.HackathonContentServiceCreateAnnouncementRequest) {
			r.Heading = strings.Repeat("h", 201)
		}, []string{"Too big: expected string to have <=200 characters"}},
		{"a long body", func(r *queryv1.HackathonContentServiceCreateAnnouncementRequest) { r.Body = strings.Repeat("b", 5001) }, []string{"Too big: expected string to have <=5000 characters"}},
		{"a long label", func(r *queryv1.HackathonContentServiceCreateAnnouncementRequest) {
			r.CtaLabel, r.CtaUrl = new(strings.Repeat("l", 61)), new("https://example.com")
		}, []string{"Too big: expected string to have <=60 characters"}},
		{"a link that does not parse", func(r *queryv1.HackathonContentServiceCreateAnnouncementRequest) {
			r.CtaLabel, r.CtaUrl = new("Open"), new("not a url")
		}, []string{"Invalid URL", "The button link must start with http:// or https://"}},
	}
	for _, tc := range tests {
		req := a.compose("interested")
		tc.change(req)
		_, err := a.create(t, req)
		invalid(t, tc.name, err, tc.want...)
	}
}

// A button with a label and no link renders dead; a link with no label renders
// nothing. Both are only visible once they are in an inbox.
func TestComposingRefusesHalfAButton(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	for name, change := range map[string]func(*queryv1.HackathonContentServiceCreateAnnouncementRequest){
		"a label only": func(r *queryv1.HackathonContentServiceCreateAnnouncementRequest) { r.CtaLabel = new("Apply now") },
		"a link only": func(r *queryv1.HackathonContentServiceCreateAnnouncementRequest) {
			r.CtaUrl = new("https://example.com")
		},
	} {
		req := a.compose("interested")
		change(req)
		_, err := a.create(t, req)
		rpctest.Refused(t, name, err, connect.CodeInvalidArgument, "A button needs both a label and a link, or neither.")
	}
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement`); n != 0 {
		t.Errorf("%d announcements were written", n)
	}
}

// The button is also a link on hackers' event pages, which only link a web
// address; new URL() alone passes these.
func TestComposingRefusesAButtonLinkThatIsNotAWebAddress(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	for _, url := range []string{"mailto:team@example.com", "data:text/html,hello"} {
		req := a.compose("interested")
		req.CtaLabel, req.CtaUrl = new("Open"), new(url)
		_, err := a.create(t, req)
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: got %v, want invalid_argument", url, err)
		}
	}
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement`); n != 0 {
		t.Errorf("%d announcements were written", n)
	}
}

func TestComposingRefusesAnAudienceWithNobodyInIt(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	_, err := a.create(t, a.compose("approved"))
	rpctest.Refused(t, "empty audience", err, connect.CodeInvalidArgument, "That audience has nobody in it.")
}

func TestComposingRefusesAMissingHackathon(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	req := a.compose("interested")
	req.HackathonId = "11111111-1111-4111-8111-111111111111"
	_, err := a.create(t, req)
	rpctest.Refused(t, "missing hackathon", err, connect.CodeNotFound, "Hackathon not found")
}

func TestComposingIsRefusedToACallerWhoIsNotAnAdmin(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	a.user(t, "visitor")
	_, err := a.as("visitor").CreateAnnouncement(t.Context(), connect.NewRequest(a.compose("interested")))
	rpctest.Refused(t, "visitor", err, connect.CodePermissionDenied, "Admin access required")
}

func TestComposingRefusesAnAudienceThatDoesNotExist(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	_, err := a.create(t, a.compose("everyone"))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("got %v, want invalid_argument", err)
	}
}

// Rejected and waitlisted applicants are excluded from every other audience,
// which left nothing in the product able to reach them at all. These audiences
// exist to be chosen deliberately, for a message written for them, so each is
// selectable, and none leaks into another.
func TestApplicantsWhoWereTurnedDownAreOnlyReachedOnPurpose(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	for status, id := range map[string]string{"pending": "p", "approved": "a", "checked_in": "c", "waitlisted": "w", "rejected": "r"} {
		a.user(t, id)
		a.register(t, a.hackathon, id, status, nil)
	}
	tests := map[string][]string{
		"registered":   {"a", "c", "p"},
		"approved":     {"a"},
		"checked_in":   {"c"},
		"not_accepted": {"r", "w"},
		"waitlisted":   {"w"},
		"rejected":     {"r"},
	}
	for audience, who := range tests {
		id := a.mustCreate(t, audience)
		var want []string
		for _, u := range who {
			want = append(want, u+"@gatech.edu")
		}
		slices.Sort(want)
		if got := a.recipients(t, id); !slices.Equal(got, want) {
			t.Errorf("%s reached %q, want %q", audience, got, want)
		}
		if got := query[string](t, a.rig, `SELECT audience FROM hackathon_announcement WHERE id = $1`, id); got != audience {
			t.Errorf("stored audience %q, want %q", got, audience)
		}
	}
}

func TestAudienceCountsSaysWhoEachAudienceWouldReach(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	a.user(t, "p")
	a.register(t, a.hackathon, "p", "pending", nil)
	res, err := a.as("organiser").AudienceCounts(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceAudienceCountsRequest{HackathonId: a.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int32{"interested": 2, "registered": 1, "approved": 0, "checked_in": 0, "not_accepted": 0, "waitlisted": 0, "rejected": 0, "judges": 0, "judges_in_person_unanswered": 0, "not_applied": 2, "unfinished": 0}
	if fmt.Sprint(res.Msg.Counts) != fmt.Sprint(want) {
		t.Errorf("counts = %v, want %v", res.Msg.Counts, want)
	}
}

// The batch is claimed with one atomic update before anything is sent, and every
// recipient is marked as it sends: stamping once at the end would lose the resume
// marker for everyone already mailed.
func TestSendBatchClaimsTheBatchThenMarksEveryRecipientAsItSends(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	id := a.mustCreate(t, "interested")
	res := a.sendBatch(t, id)
	if res.Sent != 2 || res.Remaining != 0 || !res.Done || res.Limited || len(res.Failed) != 0 {
		t.Errorf("got %v", res)
	}
	if n := len(a.mail.Sent()); n != 2 {
		t.Errorf("sent %d emails, want 2", n)
	}
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement_recipient WHERE announcement_id = $1 AND claimed_at IS NOT NULL AND sent_at IS NOT NULL AND failed_at IS NULL`, id); n != 2 {
		t.Errorf("%d recipients are claimed and sent, want 2", n)
	}
	sent := a.mail.Sent()[0]
	if sent.Subject != "Registration is open" || sent.Heading != "Registration is open" || !slices.Equal(sent.Paragraphs, []string{"Applications close soon."}) {
		t.Errorf("sent %+v", sent)
	}
}

func TestSendBatchReportsItselfUnfinishedWhileRecipientsRemain(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	id := a.mustCreate(t, "interested")
	a.exec(t, `INSERT INTO "user" (id, email) SELECT 'bulk' || n, 'bulk' || n || '@example.test' FROM generate_series(1, 499) n`)
	a.exec(t, `INSERT INTO hackathon_announcement_recipient (announcement_id, user_id, email) SELECT $1, 'bulk' || n, 'bulk' || n || '@example.test' FROM generate_series(1, 499) n`, id)
	res := a.sendBatch(t, id)
	// 501 recipients, 500 to a call.
	if res.Sent != 500 || res.Remaining != 1 || res.Done {
		t.Errorf("got %v", res)
	}
	if again := a.sendBatch(t, id); again.Sent != 1 || !again.Done {
		t.Errorf("second call got %v", again)
	}
}

// A rejected address is marked failed, not sent: retried on every batch it would
// stall the loop forever, and marked sent it would be indistinguishable from a
// delivery.
func TestSendBatchRecordsARejectedAddressSeparatelyFromADeliveredOne(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	id := a.mustCreate(t, "interested")
	a.mail.Fail = func(e mail.Email) error {
		if e.To == "ada@gatech.edu" {
			return errors.New("550 rejected")
		}
		return nil
	}
	res := a.sendBatch(t, id)
	if res.Sent != 1 || !slices.Equal(res.Failed, []string{"ada@gatech.edu"}) || res.Limited || res.Remaining != 0 || !res.Done {
		t.Errorf("got %v", res)
	}
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement_recipient WHERE announcement_id = $1 AND email = 'ada@gatech.edu' AND failed_at IS NOT NULL AND sent_at IS NULL`, id); n != 1 {
		t.Error("the rejected address is not marked failed")
	}
	// It is not retried.
	a.mail.Fail = nil
	if again := a.sendBatch(t, id); again.Sent != 0 || !again.Done {
		t.Errorf("second call got %v", again)
	}
}

// Out of quota is the account, not the address. Marking the rest failed would drop
// them from every later batch for good; the run instead stops, says so, and hands
// the unreached recipients back so a retry sends them.
func TestSendBatchStopsAtTheMailQuotaWithoutMarkingAnyoneFailedAndReleasesTheClaim(t *testing.T) {
	t.Setenv("EMAIL_MAX_CONNECTIONS", "1")
	a := newAnnounced(t)
	for _, id := range []string{"u3", "u4"} {
		a.user(t, id)
		a.exec(t, `INSERT INTO hackathon_interest (hackathon_id, user_id) VALUES ($1, $2)`, a.hackathon, id)
	}
	id := a.mustCreate(t, "interested")
	var calls int
	a.mail.Fail = func(mail.Email) error {
		calls++
		if calls > 1 {
			return quota
		}
		return nil
	}
	res := a.sendBatch(t, id)
	// The second send hit the quota; the other two were never tried.
	if calls != 2 {
		t.Errorf("%d sends were tried, want 2", calls)
	}
	if res.Sent != 1 || len(res.Failed) != 0 || !res.Limited || res.Remaining != 3 || res.Done {
		t.Errorf("got %v", res)
	}
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement_recipient WHERE announcement_id = $1 AND failed_at IS NOT NULL`, id); n != 0 {
		t.Errorf("%d recipients were marked failed", n)
	}
	// The claim is handed back, or a retry inside the claim window finds nothing to send.
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement_recipient WHERE announcement_id = $1 AND sent_at IS NULL AND claimed_at IS NULL`, id); n != 3 {
		t.Errorf("%d recipients are free to claim, want 3", n)
	}
	a.mail.Fail = nil
	if again := a.sendBatch(t, id); again.Sent != 3 || !again.Done {
		t.Errorf("retry got %v", again)
	}
}

// Reopening a finished send must not re-mail its audience.
func TestSendBatchSendsNothingWhenNoRecipientIsPending(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	id := a.mustCreate(t, "interested")
	a.sendBatch(t, id)
	before := len(a.mail.Sent())
	res := a.sendBatch(t, id)
	if res.Sent != 0 || !res.Done || len(a.mail.Sent()) != before {
		t.Errorf("got %v, sent %d more", res, len(a.mail.Sent())-before)
	}
}

func TestSendBatchAnswersNotFoundForAnAnnouncementThatDoesNotExist(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	_, err := a.as("organiser").SendBatch(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceSendBatchRequest{AnnouncementId: "44444444-4444-4444-8444-444444444444"}))
	rpctest.Refused(t, "missing announcement", err, connect.CodeNotFound, "Announcement not found")
}

// A claim older than the timeout is reclaimable, or a request that died
// mid-flight would hold its rows for ever. A fresh claim is left alone.
func TestSendBatchReclaimsOnlyAClaimThatTimedOut(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	id := a.mustCreate(t, "interested")
	now := time.Now()
	a.svc.SetClock(func() time.Time { return now })
	a.exec(t, `UPDATE hackathon_announcement_recipient SET claimed_at = $2 WHERE announcement_id = $1 AND email = 'ada@gatech.edu'`, id, now.Add(-mail.ClaimTimeout+time.Minute))
	a.exec(t, `UPDATE hackathon_announcement_recipient SET claimed_at = $2 WHERE announcement_id = $1 AND email = 'grace@gatech.edu'`, id, now.Add(-mail.ClaimTimeout-time.Minute))
	res := a.sendBatch(t, id)
	if res.Sent != 1 || len(a.mail.Sent()) != 1 || a.mail.Sent()[0].To != "grace@gatech.edu" {
		t.Errorf("got %v, sent %+v", res, a.mail.Sent())
	}
	if res.Remaining != 1 {
		t.Errorf("remaining = %d, want the freshly claimed one", res.Remaining)
	}
}

// Selecting sent_at IS NULL and marking afterwards left a window where two
// overlapping requests both read the same rows and both sent.
func TestOverlappingBatchesNeverMailOneAddressTwice(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	a.exec(t, `INSERT INTO "user" (id, email) SELECT 'bulk' || n, 'bulk' || n || '@example.test' FROM generate_series(1, 60) n`)
	id := a.mustCreate(t, "interested")
	a.exec(t, `INSERT INTO hackathon_announcement_recipient (announcement_id, user_id, email) SELECT $1, 'bulk' || n, 'bulk' || n || '@example.test' FROM generate_series(1, 60) n`, id)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { a.sendBatch(t, id) })
	}
	wg.Wait()
	seen := map[string]int{}
	for _, e := range a.mail.Sent() {
		seen[e.To]++
	}
	for to, n := range seen {
		if n != 1 {
			t.Errorf("%s was mailed %d times", to, n)
		}
	}
	if len(seen) != 62 {
		t.Errorf("%d addresses were mailed, want 62", len(seen))
	}
}

func TestSendBatchIsRefusedToACallerWhoIsNotAnAdmin(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	id := a.mustCreate(t, "interested")
	a.user(t, "visitor")
	_, err := a.as("visitor").SendBatch(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceSendBatchRequest{AnnouncementId: id}))
	rpctest.Refused(t, "visitor", err, connect.CodePermissionDenied, "Admin access required")
	// A bug tester reads and cannot send.
	a.admin(t, "tester", "bug_tester")
	_, err = a.as("tester").SendBatch(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceSendBatchRequest{AnnouncementId: id}))
	rpctest.Refused(t, "bug tester", err, connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
}

// Recipient rows without sent_at are an unfinished send: the tab offers "Resume
// sending" and SendBatch would email them. An in-app announcement must be born
// delivered, or one click mails the whole audience.
func TestInAppOnlyWritesRecipientsAlreadyDeliveredAndSendsNothing(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	req := a.compose("interested")
	req.InAppOnly = new(true)
	res, err := a.create(t, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalRecipients != 2 || !res.InAppOnly || len(a.mail.Sent()) != 0 {
		t.Errorf("got %v, sent %d", res, len(a.mail.Sent()))
	}
	// Every emailed row was claimed first, so an unclaimed delivered row is how an
	// in-app one is told apart.
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement_recipient WHERE announcement_id = $1 AND sent_at IS NOT NULL AND claimed_at IS NULL`, res.AnnouncementId); n != 2 {
		t.Errorf("%d recipients were born delivered, want 2", n)
	}
	if again := a.sendBatch(t, res.AnnouncementId); again.Sent != 0 || !again.Done {
		t.Errorf("a send of an in-app post got %v", again)
	}
}

func TestANormalAnnouncementLeavesItsRecipientsPending(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	res, err := a.create(t, a.compose("interested"))
	if err != nil {
		t.Fatal(err)
	}
	if res.InAppOnly {
		t.Error("in_app_only is set")
	}
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement_recipient WHERE announcement_id = $1 AND sent_at IS NULL`, res.AnnouncementId); n != 2 {
		t.Errorf("%d recipients are pending, want 2", n)
	}
}

// The counts are SQL aggregates, so this runs them against real rows. An
// all-stamped, never-claimed announcement is reported as in-app with nothing
// pending, and pending is taken from the query and not derived from
// total - sent - failed, which would read 2 here and put it under "Unfinished sends".
func TestListAnnouncementsCountsHowFarEachGot(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	inApp := a.compose("interested")
	inApp.InAppOnly, inApp.Subject = new(true), "In app"
	if _, err := a.create(t, inApp); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	mailed := a.mustCreate(t, "interested")
	a.mail.Fail = func(e mail.Email) error {
		if e.To == "ada@gatech.edu" {
			return errors.New("550 rejected")
		}
		return nil
	}
	a.sendBatch(t, mailed)

	res, err := a.as("organiser").ListAnnouncements(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListAnnouncementsRequest{HackathonId: a.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	items := res.Msg.Items
	if len(items) != 2 {
		t.Fatalf("got %d announcements, want 2", len(items))
	}
	// Newest first.
	if got := items[0]; got.Id != mailed || got.Total != 2 || got.Sent != 1 || got.Failed != 1 || got.Pending != 0 || got.InAppOnly {
		t.Errorf("the mailed one: %v", got)
	}
	if got := items[1]; got.Subject != "In app" || got.Total != 2 || got.Sent != 0 || got.Failed != 0 || got.Pending != 0 || !got.InAppOnly {
		t.Errorf("the in-app one: %v", got)
	}
}

func TestListAnnouncementsOfAnEmptyAnnouncementIsNotInApp(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	a.exec(t, `INSERT INTO hackathon_announcement (hackathon_id, audience, subject, heading, body) VALUES ($1, 'interested', 's', 'h', 'b')`, a.hackathon)
	res, err := a.as("organiser").ListAnnouncements(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListAnnouncementsRequest{HackathonId: a.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Msg.Items[0]; got.Total != 0 || got.InAppOnly {
		t.Errorf("got %v", got)
	}
}

// The hacker's own view of what organisers sent them. The audience was frozen into
// recipient rows at compose time; this reads those rows and never recomputes who
// should have received what.
func TestListForMeReturnsTheMessageAndNothingAboutTheSend(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	req := a.compose("interested")
	req.CtaLabel, req.CtaUrl = new("Apply now"), new("https://datasciencegt.org/hacklytics")
	id, err := a.create(t, req)
	if err != nil {
		t.Fatal(err)
	}
	delivered := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	a.exec(t, `UPDATE hackathon_announcement_recipient SET sent_at = $2 WHERE announcement_id = $1 AND user_id = 'ada'`, id.AnnouncementId, delivered)

	res, err := a.as("ada").ListForMe(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListForMeRequest{HackathonId: a.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Msg.Items) != 1 {
		t.Fatalf("got %d announcements, want 1", len(res.Msg.Items))
	}
	got := res.Msg.Items[0]
	if got.Id != id.AnnouncementId || got.Subject != "Registration is open" || got.Heading != "Registration is open" || got.Body != "Applications close soon." ||
		got.Cta.GetLabel() != "Apply now" || got.Cta.GetUrl() != "https://datasciencegt.org/hacklytics" || !got.SentAt.AsTime().Equal(delivered) {
		t.Errorf("got %v", got)
	}
}

func TestListForMeHasNoButtonWhenTheAnnouncementHadNoneAndDatesFromComposingWhenNotYetEmailed(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	id := a.mustCreate(t, "interested")
	res, err := a.as("ada").ListForMe(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListForMeRequest{HackathonId: a.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	got := res.Msg.Items[0]
	composed := query[time.Time](t, a.rig, `SELECT created_at FROM hackathon_announcement WHERE id = $1`, id)
	if got.Cta != nil || got.SentAt.AsTime().UnixMilli() != composed.UnixMilli() {
		t.Errorf("got %v, composed %v", got, composed)
	}
}

func TestListForMeIsScopedToTheCallerAndTheEdition(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	a.mustCreate(t, "interested")
	elsewhere := a.hackathon2(t)
	a.exec(t, `INSERT INTO hackathon_interest (hackathon_id, user_id) VALUES ($1, 'ada')`, elsewhere)
	if _, err := a.create(t, &queryv1.HackathonContentServiceCreateAnnouncementRequest{
		HackathonId: elsewhere, Audience: "interested", Subject: "Elsewhere", Heading: "h", Body: "b",
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		caller, hackathon string
		want              int
	}{{"ada", a.hackathon, 1}, {"ada", elsewhere, 1}, {"grace", a.hackathon, 1}, {"grace", elsewhere, 0}, {"organiser", a.hackathon, 0}} {
		res, err := a.as(tc.caller).ListForMe(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListForMeRequest{HackathonId: tc.hackathon}))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Msg.Items) != tc.want {
			t.Errorf("%s on %s: got %d announcements, want %d", tc.caller, tc.hackathon, len(res.Msg.Items), tc.want)
		}
	}
	// Another edition's announcement does not surface on this event's page.
	res, _ := a.as("ada").ListForMe(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListForMeRequest{HackathonId: elsewhere}))
	if res.Msg.Items[0].Subject != "Elsewhere" {
		t.Errorf("got %v", res.Msg.Items[0])
	}
}

// Both ask the reader to apply, and this page is only for people who have.
func TestListForMeLeavesOutTheMessagesAskingPeopleToApply(t *testing.T) {
	t.Parallel()
	a, _ := newUnfinished(t)
	a.exec(t, `INSERT INTO hackathon_announcement (hackathon_id, audience, subject, heading, body) SELECT $1, x, 's', 'h', 'b' FROM unnest(ARRAY['not_applied', 'unfinished']) x`, a.hackathon)
	a.exec(t, `INSERT INTO hackathon_announcement_recipient (announcement_id, user_id, email, sent_at) SELECT id, 'ada', 'ada@gatech.edu', now() FROM hackathon_announcement`)
	res, err := a.as("ada").ListForMe(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListForMeRequest{HackathonId: a.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Msg.Items) != 0 {
		t.Errorf("got %v", res.Msg.Items)
	}
}

func TestListForMeIsRefusedToASignedOutCaller(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	_, err := a.as("").ListForMe(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListForMeRequest{HackathonId: a.hackathon}))
	rpctest.Refused(t, "signed out", err, connect.CodeUnauthenticated, "Not authenticated")
}

func TestListForMeKeepsOnlyTheLatestThree(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	for i := range 5 {
		req := a.compose("interested")
		req.Subject = fmt.Sprintf("n%d", i)
		if _, err := a.create(t, req); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Millisecond)
	}
	res, err := a.as("ada").ListForMe(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListForMeRequest{HackathonId: a.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for _, m := range res.Msg.Items {
		subjects = append(subjects, m.Subject)
	}
	if !slices.Equal(subjects, []string{"n4", "n3", "n2"}) {
		t.Errorf("subjects = %q", subjects)
	}
}

// "Send test to me" puts the composed message in the organiser's own inbox. It
// must reach nobody else and leave no trace: a recipient row would be a pending
// send that "Resume sending" then mails to someone.
func testMessage() *queryv1.HackathonContentServiceSendTestToMeRequest {
	return &queryv1.HackathonContentServiceSendTestToMeRequest{Subject: "Registration is open", Heading: "Registration is open", Body: "Applications close soon."}
}

func (a announced) sendTest(t *testing.T, caller string, req *queryv1.HackathonContentServiceSendTestToMeRequest) (*queryv1.HackathonContentServiceSendTestToMeResponse, error) {
	t.Helper()
	res, err := a.as(caller).SendTestToMe(t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestSendTestToMeSendsToTheCallersOwnAddressOnlyThroughTheRealSend(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	req := testMessage()
	req.CtaLabel, req.CtaUrl = new("Apply now"), new("https://datasciencegt.org/hacklytics")
	req.HackathonId = &a.hackathon
	res, err := a.sendTest(t, "organiser", req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Limited || res.GetSentTo() != "organiser@gatech.edu" {
		t.Errorf("got %v", res)
	}
	sent := a.mail.Sent()
	if len(sent) != 1 {
		t.Fatalf("sent %d emails, want 1", len(sent))
	}
	want := mail.Announcement(mail.AnnouncementParams{
		To: "organiser@gatech.edu", HackathonName: "Hacklytics", Subject: "[Test] Registration is open", Heading: "Registration is open",
		Body: "Applications close soon.", CTALabel: "Apply now", CTAURL: "https://datasciencegt.org/hacklytics",
	})
	if fmt.Sprint(sent[0]) != fmt.Sprint(want) {
		t.Errorf("sent %+v, want %+v", sent[0], want)
	}
}

func TestSendTestToMeWritesNoAnnouncementAndNoRecipientRows(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	if _, err := a.sendTest(t, "organiser", testMessage()); err != nil {
		t.Fatal(err)
	}
	if n := query[int](t, a.rig, `SELECT (SELECT count(*) FROM hackathon_announcement) + (SELECT count(*) FROM hackathon_announcement_recipient)`); n != 0 {
		t.Errorf("%d rows were written", n)
	}
}

// The input has no place for an address; an extra key must not become one.
func TestSendTestToMeIgnoresAnAddressSuppliedInTheRequest(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	status, reply := a.post(t, "/query.v1.HackathonContentService/SendTestToMe", "organiser",
		`{"subject":"s","heading":"h","body":"b","email":"victim@example.com","to":"victim@example.com"}`)
	if status != 200 {
		t.Fatalf("status %d: %v", status, reply)
	}
	sent := a.mail.Sent()
	if len(sent) != 1 || sent[0].To != "organiser@gatech.edu" {
		t.Errorf("sent %+v", sent)
	}
}

func TestSendTestToMeRefusesHalfAButtonAsTheRealSendDoes(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	req := testMessage()
	req.CtaLabel = new("Apply now")
	_, err := a.sendTest(t, "organiser", req)
	rpctest.Refused(t, "label only", err, connect.CodeInvalidArgument, "A button needs both a label and a link, or neither.")
	if len(a.mail.Sent()) != 0 {
		t.Error("an email was sent")
	}
}

func TestSendTestToMeIsRefusedToACallerWhoIsNotAnAdmin(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	a.user(t, "visitor")
	_, err := a.sendTest(t, "visitor", testMessage())
	rpctest.Refused(t, "visitor", err, connect.CodePermissionDenied, "Admin access required")
	if len(a.mail.Sent()) != 0 {
		t.Error("an email was sent")
	}
}

func TestSendTestToMeRefusesWhenTheAccountHasNoEmailAddress(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	a.exec(t, `INSERT INTO "user" (id, email) VALUES ('blank', '')`)
	a.exec(t, `INSERT INTO admin (user_id, role) VALUES ('blank', 'admin')`)
	_, err := a.sendTest(t, "blank", testMessage())
	rpctest.Refused(t, "no address", err, connect.CodeInvalidArgument, "Your account has no email address to send a test to.")
	if len(a.mail.Sent()) != 0 {
		t.Error("an email was sent")
	}
}

func TestSendTestToMeReportsAFailedSendWithoutWritingAnything(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	a.mail.Fail = func(mail.Email) error { return errors.New("550 rejected") }
	_, err := a.sendTest(t, "organiser", testMessage())
	rpctest.Refused(t, "failed send", err, connect.CodeInternal, "The test email could not be sent.")
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement`); n != 0 {
		t.Errorf("%d announcements were written", n)
	}
}

func TestSendTestToMeSaysTheAccountIsOutOfQuotaInsteadOfReportingAnError(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	a.mail.Fail = func(mail.Email) error { return quota }
	res, err := a.sendTest(t, "organiser", testMessage())
	if err != nil {
		t.Fatal(err)
	}
	if !res.Limited || res.SentTo != nil {
		t.Errorf("got %v", res)
	}
}

// Three in a burst, then one every ten seconds: each is a real SMTP message.
func TestSendTestToMeRateLimitsOneOrganiserWhoKeepsSending(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	a.admin(t, "other", "admin")
	for range 3 {
		if _, err := a.sendTest(t, "organiser", testMessage()); err != nil {
			t.Fatal(err)
		}
	}
	_, err := a.sendTest(t, "organiser", testMessage())
	rpctest.Refused(t, "fourth", err, connect.CodeResourceExhausted, "Too many test emails. Try again in a few seconds.")
	if n := len(a.mail.Sent()); n != 3 {
		t.Errorf("sent %d emails, want 3", n)
	}
	// Somebody else is not held up by it.
	if _, err := a.sendTest(t, "other", testMessage()); err != nil {
		t.Error(err)
	}
}

// The two judge audiences are all filtering: which judge rows count, and which of
// them have not answered "can you attend in person?".
type judged struct{ announced }

func newJudged(t *testing.T) judged {
	t.Helper()
	a := newAnnounced(t)
	other := a.hackathon2(t)
	judge := func(user, hackathon string, active bool, inPerson *bool) string {
		a.user(t, user)
		return query[string](t, a.rig, `INSERT INTO judge (user_id, hackathon_id, is_active, can_attend_in_person) VALUES ($1, $2, $3, $4) RETURNING id`, user, hackathon, active, inPerson)
	}
	judge("null_waiting", a.hackathon, false, nil)
	judge("null_approved", a.hackathon, true, nil)
	judge("answered_yes", a.hackathon, true, new(true))
	judge("answered_no", a.hackathon, false, new(false))
	rejected := judge("rejected_null", a.hackathon, false, nil)
	judge("other_hack", other, true, nil)
	a.exec(t, `INSERT INTO judge_assignment (judge_id, hackathon_id, status) VALUES ($1, $2, 'rejected')`, rejected, a.hackathon)
	return judged{a}
}

func TestAudienceCountsCountsWaitingAndApprovedJudgesOfThisHackathonOnly(t *testing.T) {
	t.Parallel()
	a := newJudged(t)
	res, err := a.as("organiser").AudienceCounts(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceAudienceCountsRequest{HackathonId: a.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	// null_waiting, null_approved, answered_yes and answered_no. Not the rejected
	// judge, and not the other edition's.
	if c := res.Msg.Counts; c["judges"] != 4 || c["judges_in_person_unanswered"] != 2 || c["registered"] != 0 {
		t.Errorf("counts = %v", c)
	}
}

func TestTheUnansweredAudienceFreezesOnlyJudgesWhoHaveNotAnswered(t *testing.T) {
	t.Parallel()
	a := newJudged(t)
	id := a.mustCreate(t, "judges_in_person_unanswered")
	if got := a.recipients(t, id); !slices.Equal(got, []string{"null_approved@gatech.edu", "null_waiting@gatech.edu"}) {
		t.Errorf("recipients = %q", got)
	}
}

func TestTheJudgesAudienceFreezesEveryJudgeStillInPlay(t *testing.T) {
	t.Parallel()
	a := newJudged(t)
	got := a.recipients(t, a.mustCreate(t, "judges"))
	if len(got) != 4 || slices.Contains(got, "rejected_null@gatech.edu") || slices.Contains(got, "other_hack@gatech.edu") {
		t.Errorf("recipients = %q", got)
	}
}

// A judge who is also viewing the event page as a hacker would be a recipient;
// they must still not see the judge message there. A hacker's own message shows.
func TestJudgeAnnouncementsStayOffHackersEventPages(t *testing.T) {
	t.Parallel()
	a := newJudged(t)
	a.mustCreate(t, "judges")
	for _, who := range []string{"null_waiting", "ada"} {
		res, err := a.as(who).ListForMe(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListForMeRequest{HackathonId: a.hackathon}))
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Msg.Items) != 0 {
			t.Errorf("%s sees %v", who, res.Msg.Items)
		}
	}
}

func TestANonJudgeAnnouncementStillShowsToItsRecipient(t *testing.T) {
	t.Parallel()
	a := newJudged(t)
	a.user(t, "hacker")
	a.register(t, a.hackathon, "hacker", "approved", nil)
	req := a.compose("approved")
	req.Subject = "See you Saturday"
	if res, err := a.create(t, req); err != nil || res.TotalRecipients != 1 {
		t.Fatalf("got %v, %v", res, err)
	}
	res, err := a.as("hacker").ListForMe(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListForMeRequest{HackathonId: a.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Msg.Items) != 1 || res.Msg.Items[0].Subject != "See you Saturday" {
		t.Errorf("got %v", res.Msg.Items)
	}
}

// member gives the user a membership, running or lapsed.
func (a announced) member(t *testing.T, id string, active bool) {
	t.Helper()
	a.exec(t, `INSERT INTO member (user_id, first_name, last_name, is_active, membership_start_date) VALUES ($1, 'Test', 'Member', $2, now())`, id, active)
}

// newNotApplied adds to the two on the interest list: members, people who applied
// to this edition in every way, a banned one, and one who applied only elsewhere.
func newNotApplied(t *testing.T) announced {
	t.Helper()
	a := newAnnounced(t)
	for _, id := range []string{"active", "lapsed", "elsewhere", "banned", "stranger"} {
		a.user(t, id)
	}
	a.member(t, "active", true)
	a.member(t, "lapsed", false)
	a.member(t, "elsewhere", true)
	a.member(t, "banned", true)
	// A member on the interest list too is still one recipient.
	a.member(t, "ada", true)
	a.register(t, a.hackathon2(t), "elsewhere", "approved", nil)
	for _, status := range []string{"pending", "approved", "checked_in", "waitlisted", "rejected"} {
		a.user(t, status)
		a.member(t, status, true)
		a.register(t, a.hackathon, status, status, nil)
	}
	a.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('banned@gatech.edu', 'test'), ('barred@example.test', 'test')`)
	return a
}

func (a announced) listNotApplied(t *testing.T, extra, leaveOut []string) []string {
	t.Helper()
	res, err := a.as("organiser").ListNotApplied(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListNotAppliedRequest{
		HackathonId: a.hackathon, ExtraEmails: extra, LeaveOutEmails: leaveOut,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var emails []string
	for _, p := range res.Msg.Items {
		emails = append(emails, p.Email)
	}
	return emails
}

func TestNotAppliedReachesMembersAndTheInterestListWhoHaveNotApplied(t *testing.T) {
	t.Parallel()
	a := newNotApplied(t)
	want := []string{"active@gatech.edu", "ada@gatech.edu", "elsewhere@gatech.edu", "grace@gatech.edu", "lapsed@gatech.edu"}
	if got := a.listNotApplied(t, nil, nil); !slices.Equal(got, want) {
		t.Errorf("listed %q, want %q", got, want)
	}
	if got := a.recipients(t, a.mustCreate(t, "not_applied")); !slices.Equal(got, want) {
		t.Errorf("reached %q, want %q", got, want)
	}
}

func TestNotAppliedAddsAndLeavesOutAddressesAndFreezesTheListShown(t *testing.T) {
	t.Parallel()
	a := newNotApplied(t)
	extra := []string{
		"New@example.test", "new@example.test", "ADA@gatech.edu", "Stranger@gatech.edu",
		"approved@gatech.edu", "banned@gatech.edu", "Barred@example.test", "dropped@example.test",
	}
	leaveOut := []string{"Grace@gatech.edu", "DROPPED@example.test"}
	want := []string{"active@gatech.edu", "ada@gatech.edu", "elsewhere@gatech.edu", "lapsed@gatech.edu", "new@example.test", "stranger@gatech.edu"}
	if got := a.listNotApplied(t, extra, leaveOut); !slices.Equal(got, want) {
		t.Errorf("listed %q, want %q", got, want)
	}
	req := a.compose("not_applied")
	req.ExtraEmails, req.LeaveOutEmails = extra, leaveOut
	res, err := a.create(t, req)
	if err != nil {
		t.Fatal(err)
	}
	got := a.recipients(t, res.AnnouncementId)
	slices.Sort(got)
	if !slices.Equal(got, want) || int(res.TotalRecipients) != len(want) {
		t.Errorf("reached %q (%d), want %q", got, res.TotalRecipients, want)
	}
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement_recipient WHERE user_id IS NULL AND email = 'new@example.test'`); n != 1 {
		t.Errorf("%d rows without an account, want 1", n)
	}
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement_recipient WHERE user_id = 'stranger'`); n != 1 {
		t.Errorf("an added account got %d rows, want 1", n)
	}
	if sent := a.sendBatch(t, res.AnnouncementId); int(sent.Sent) != len(want) || !sent.Done {
		t.Errorf("got %v", sent)
	}
}

func TestOtherAudiencesRefuseTypedAddresses(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	for name, change := range map[string]func(*queryv1.HackathonContentServiceCreateAnnouncementRequest){
		"extra": func(r *queryv1.HackathonContentServiceCreateAnnouncementRequest) {
			r.ExtraEmails = []string{"new@example.test"}
		},
		"leave out": func(r *queryv1.HackathonContentServiceCreateAnnouncementRequest) {
			r.LeaveOutEmails = []string{"ada@gatech.edu"}
		},
	} {
		req := a.compose("interested")
		change(req)
		_, err := a.create(t, req)
		rpctest.Refused(t, name, err, connect.CodeInvalidArgument, "Adding or leaving out addresses only works for people who have not applied.")
	}
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_announcement`); n != 0 {
		t.Errorf("%d announcements were written", n)
	}
}

func TestNotAppliedCannotBeInAppOnly(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	req := a.compose("not_applied")
	req.InAppOnly = new(true)
	_, err := a.create(t, req)
	rpctest.Refused(t, "in app", err, connect.CodeInvalidArgument, "This audience can only be emailed.")
}

// draft saves an application draft for the edition, last saved hours ago.
func (a announced) draft(t *testing.T, id, hackathon string, hours int, remindedAt *time.Time) {
	t.Helper()
	a.exec(t, `INSERT INTO hackathon_application_draft (user_id, hackathon_id, data, updated_at, reminder_sent_at)
		VALUES ($1, $2, '{}', now() - make_interval(hours => $3), $4)`, id, hackathon, hours, remindedAt)
}

// newUnfinished has drafts from people who qualify and from each kind who does
// not. ada was reminded, and saved again just now.
func newUnfinished(t *testing.T) (announced, time.Time) {
	t.Helper()
	a := newAnnounced(t)
	other := a.hackathon2(t)
	reminded := time.Now().Add(-24 * time.Hour).Truncate(time.Millisecond)
	a.draft(t, "ada", a.hackathon, 0, &reminded)
	a.draft(t, "grace", a.hackathon, 100, nil)
	for _, id := range []string{"elsewhere", "judge", "banned", "onlyother"} {
		a.user(t, id)
	}
	a.draft(t, "elsewhere", a.hackathon, 1, nil)
	a.register(t, other, "elsewhere", "approved", nil)
	a.draft(t, "onlyother", other, 1, nil)
	a.draft(t, "judge", a.hackathon, 1, nil)
	a.exec(t, `INSERT INTO judge (user_id, hackathon_id, is_active) VALUES ('judge', $1, false)`, a.hackathon)
	a.draft(t, "banned", a.hackathon, 1, nil)
	a.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('banned@gatech.edu', 'test')`)
	for _, status := range []string{"pending", "approved", "checked_in", "waitlisted", "rejected"} {
		a.user(t, status)
		a.draft(t, status, a.hackathon, 1, nil)
		a.register(t, a.hackathon, status, status, nil)
	}
	return a, reminded
}

func (a announced) listUnfinished(t *testing.T, leaveOut []string) []*queryv1.HackathonContentServiceNotAppliedPerson {
	t.Helper()
	res, err := a.as("organiser").ListNotApplied(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListNotAppliedRequest{
		HackathonId: a.hackathon, Audience: "unfinished", LeaveOutEmails: leaveOut,
	}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Items
}

func emailsOf(people []*queryv1.HackathonContentServiceNotAppliedPerson) []string {
	var emails []string
	for _, p := range people {
		emails = append(emails, p.Email)
	}
	return emails
}

func TestUnfinishedReachesDraftOwnersWhoDidNotApply(t *testing.T) {
	t.Parallel()
	a, reminded := newUnfinished(t)
	want := []string{"ada@gatech.edu", "elsewhere@gatech.edu", "grace@gatech.edu"}
	people := a.listUnfinished(t, nil)
	if got := emailsOf(people); !slices.Equal(got, want) {
		t.Fatalf("listed %q, want %q", got, want)
	}
	if got := people[0]; got.SavedAt == nil || got.RemindedAt == nil || !got.RemindedAt.AsTime().Equal(reminded) {
		t.Errorf("the reminded one: %v", got)
	}
	if got := people[2]; got.SavedAt == nil || got.RemindedAt != nil {
		t.Errorf("the one not reminded: %v", got)
	}
	counts, err := a.as("organiser").AudienceCounts(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceAudienceCountsRequest{HackathonId: a.hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	if n := counts.Msg.Counts["unfinished"]; int(n) != len(want) {
		t.Errorf("counted %d, want %d", n, len(want))
	}
	got := a.recipients(t, a.mustCreate(t, "unfinished"))
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("reached %q, want %q", got, want)
	}
	if n := query[int](t, a.rig, `SELECT count(*) FROM hackathon_application_draft WHERE reminder_sent_at IS NOT NULL`); n != 1 {
		t.Errorf("%d drafts are stamped reminded, want 1", n)
	}
}

func TestUnfinishedLeavesOutAddressesAndRefusesAddedOnes(t *testing.T) {
	t.Parallel()
	a, _ := newUnfinished(t)
	leaveOut := []string{"ADA@gatech.edu"}
	want := []string{"elsewhere@gatech.edu", "grace@gatech.edu"}
	if got := emailsOf(a.listUnfinished(t, leaveOut)); !slices.Equal(got, want) {
		t.Errorf("listed %q, want %q", got, want)
	}
	req := a.compose("unfinished")
	req.LeaveOutEmails = leaveOut
	res, err := a.create(t, req)
	if err != nil {
		t.Fatal(err)
	}
	got := a.recipients(t, res.AnnouncementId)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("reached %q, want %q", got, want)
	}
	const refusal = "Adding addresses only works for people who have not applied."
	req.ExtraEmails = []string{"new@example.test"}
	_, err = a.create(t, req)
	rpctest.Refused(t, "added to a send", err, connect.CodeInvalidArgument, refusal)
	_, err = a.as("organiser").ListNotApplied(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListNotAppliedRequest{
		HackathonId: a.hackathon, Audience: "unfinished", ExtraEmails: req.ExtraEmails,
	}))
	rpctest.Refused(t, "added to the list", err, connect.CodeInvalidArgument, refusal)
}

func TestUnfinishedCannotBeInAppOnly(t *testing.T) {
	t.Parallel()
	a, _ := newUnfinished(t)
	req := a.compose("unfinished")
	req.InAppOnly = new(true)
	_, err := a.create(t, req)
	rpctest.Refused(t, "in app", err, connect.CodeInvalidArgument, "This audience can only be emailed.")
}

func TestListNotAppliedIsRefusedToANonAdminAndToABugTester(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	a.user(t, "visitor")
	a.admin(t, "tester", "bug_tester")
	for _, who := range []string{"visitor", "tester"} {
		for _, audience := range []string{"", "unfinished"} {
			_, err := a.as(who).ListNotApplied(t.Context(), connect.NewRequest(&queryv1.HackathonContentServiceListNotAppliedRequest{HackathonId: a.hackathon, Audience: audience}))
			rpctest.Refused(t, who+" "+audience, err, connect.CodePermissionDenied, "Admin access required")
		}
	}
}

// An outage is not the address: marking them failed would burn the whole list.
func TestSendBatchStopsWhenTheMailServerIsNotReached(t *testing.T) {
	t.Parallel()
	a := newAnnounced(t)
	id := a.mustCreate(t, "interested")
	// A real mailer against a closed port: the failure an outage gives.
	down := mail.FromEnv(func(key string) string {
		return map[string]string{"EMAIL_SERVER_HOST": "127.0.0.1", "EMAIL_SERVER_PORT": "1"}[key]
	})
	a.mail.Fail = func(e mail.Email) error { return down.Send(context.Background(), e) }
	res := a.sendBatch(t, id)
	if !res.Unreachable || res.Limited || res.Sent != 0 || len(res.Failed) != 0 || res.Done {
		t.Errorf("got %v", res)
	}
	a.mail.Fail = nil
	if again := a.sendBatch(t, id); again.Sent != res.Remaining || !again.Done {
		t.Errorf("retry got %v", again)
	}
}
