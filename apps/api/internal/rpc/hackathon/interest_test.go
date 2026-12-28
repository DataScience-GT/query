// ports: packages/api/src/.internal-tests/hackathon-interest.test.ts
package hackathon_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
)

func (r *rig) upcoming() *queryv1.HackathonServiceUpcoming {
	r.t.Helper()
	return call(r.t, r.as("").GetUpcoming, &queryv1.HackathonServiceGetUpcomingRequest{}).Value
}

// Somebody signed out is the whole audience of the coming-soon page.
func TestUpcomingIsReadableWithoutSigningIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("Example", "announced", 30*day)
	r.exec(`UPDATE hackathon SET theme = 'Example Theme', website_url = 'https://example.com' WHERE id = $1`, h)
	got := r.upcoming()
	if got.GetName() != "HC Example" || got.GetTheme() != "Example Theme" || got.GetWebsiteUrl() != "https://example.com" || got.Status != "announced" {
		t.Errorf("got %v", got)
	}
}

func TestUpcomingAnswersNothingWhenNothingIsAnnounced(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	if got := r.upcoming(); got != nil {
		t.Errorf("got %v", got)
	}
	r.edition("draft", "draft", day)
	hidden := r.edition("hidden", "announced", day)
	r.exec(`UPDATE hackathon SET is_public = false WHERE id = $1`, hidden)
	r.cache.DeletePattern("hackathons:*")
	if got := r.upcoming(); got != nil {
		t.Errorf("a draft or a private edition stood in: %v", got)
	}
}

// /hacklytics is the only public entrance to the hackathon: filtering to
// announced alone made the page go blank the moment registration opened.
func TestUpcomingStillRendersOnceRegistrationOpensAndSaysSo(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.edition("Example", "open", 30*day)
	if got := r.upcoming(); got.GetName() != "HC Example" || !got.RegistrationOpen {
		t.Errorf("got %v", got)
	}
}

func TestUpcomingReportsAnAnnouncedEditionAsNotYetOpen(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.edition("Example", "announced", 30*day)
	if got := r.upcoming(); got.RegistrationOpen {
		t.Errorf("got %v", got)
	}
}

// Register refuses any status but open, so reporting a running event as open put a
// Register button on the funnel that failed for everybody who pressed it.
func TestUpcomingStopsAdvertisingOnceTheEventIsUnderWay(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.edition("Example", "in_progress", -day)
	if got := r.upcoming(); got.GetName() != "HC Example" || got.RegistrationOpen {
		t.Errorf("got %v", got)
	}
}

// Register refuses a passed deadline too, so the button has to agree.
func TestUpcomingStopsAdvertisingOnceTheDeadlineHasPassed(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("Example", "open", 30*day)
	r.exec(`UPDATE hackathon SET registration_deadline = now() - interval '1 minute' WHERE id = $1`, h)
	if got := r.upcoming(); got.RegistrationOpen {
		t.Errorf("got %v", got)
	}
}

func TestUpcomingStillAdvertisesWhileTheDeadlineIsInTheFuture(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("Example", "open", 30*day)
	r.exec(`UPDATE hackathon SET registration_deadline = now() + interval '1 minute' WHERE id = $1`, h)
	if got := r.upcoming(); !got.RegistrationOpen || got.RegistrationDeadline == nil {
		t.Errorf("got %v", got)
	}
}

// The page has to resolve after the event too, so a registered hacker lands on
// something that points at their results instead of "Nothing announced yet". A
// finished edition only stands in when none is ahead of it.
func TestUpcomingFallsBackToTheFinishedEditionOnceNothingIsAheadOfIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.edition("old", "completed", -90*day)
	r.edition("recent", "completed", -30*day)
	got := r.upcoming()
	if got.GetName() != "HC recent" || got.Status != "completed" || got.RegistrationOpen {
		t.Errorf("got %v", got)
	}
}

func TestUpcomingPrefersAnEditionThatIsAheadToAFinishedOne(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.edition("recent", "completed", -30*day)
	r.edition("soon", "open", 10*day)
	r.edition("later", "announced", 40*day)
	// Soonest first, so announcing the year after next does not displace the one being promoted.
	if got := r.upcoming(); got.GetName() != "HC soon" || got.Status != "open" {
		t.Errorf("got %v", got)
	}
}

// The answer is kept for a few seconds, the empty one too, and an edition write clears it.
func TestUpcomingIsKeptForAFewSecondsAndAnEditionWriteClearsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	if r.upcoming() != nil {
		t.Fatal("something upcoming")
	}
	h := r.edition("Example", "announced", 30*day)
	if r.upcoming() != nil {
		t.Error("the empty answer was not kept")
	}
	call(t, r.as(r.staff("admin", "admin")).Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Location: new("Atlanta")})
	if got := r.upcoming(); got.GetLocation() != "Atlanta" {
		t.Errorf("not cleared: %v", got)
	}
}

// The mail goes to the interest list: one claim, then a marker per recipient.
func interestRig(t *testing.T, env map[string]string) (r *rig, h, admin string, people []string) {
	r = newRigEnv(t, env)
	h = r.edition("notify", "open", 30*day)
	admin = r.staff("admin", "admin")
	for _, name := range []string{"ada", "grace"} {
		u := r.user(name)
		r.exec(`INSERT INTO hackathon_interest (hackathon_id, user_id) VALUES ($1, $2)`, h, u)
		people = append(people, u)
	}
	return r, h, admin, people
}

func sent(r *rig) []string {
	var to []string
	for _, e := range r.outbox.Sent() {
		to = append(to, e.To)
	}
	slices.Sort(to)
	return to
}

// Claimed with one atomic update before anything is sent: two overlapping
// requests would otherwise both select the same pending rows and both mail them.
func TestNotifyClaimsEmailsEveryonePendingAndMarksEachOneAsItGoes(t *testing.T) {
	t.Parallel()
	r, h, admin, _ := interestRig(t, nil)
	got := call(t, r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h})
	if got.Sent != 2 || !got.Done || got.Remaining != 0 || got.Limited || len(got.Failed) != 0 {
		t.Errorf("got %v", got)
	}
	if to := sent(r); !slices.Equal(to, []string{"hc-ada@gatech.edu", "hc-grace@gatech.edu"}) {
		t.Errorf("sent to %v", to)
	}
	e := r.outbox.Sent()[0]
	if e.Subject != "Registration is open for HC notify" || e.CTAURL != "https://datasciencegt.org/hacklytics" {
		t.Errorf("sent %v", e)
	}
	// A marker per recipient, written as each went: a crash half-way would otherwise re-mail everyone.
	if n := r.count(`SELECT count(*) FROM hackathon_interest WHERE hackathon_id = $1 AND registration_open_email_sent_at IS NOT NULL AND registration_open_email_claimed_at IS NOT NULL AND registration_open_email_failed_at IS NULL`, h); n != 2 {
		t.Errorf("%d people marked", n)
	}
	// And a second send has nobody left.
	again := call(t, r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h})
	if again.Sent != 0 || !again.Done || len(r.outbox.Sent()) != 2 {
		t.Errorf("again: %v", again)
	}
}

func TestNotifySkipsTheBannedAndTheAlreadyRegistered(t *testing.T) {
	t.Parallel()
	r, h, admin, people := interestRig(t, nil)
	r.exec(`INSERT INTO hackathon_ban (email, reason) VALUES ('hc-ada@gatech.edu', 'test')`)
	r.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id) VALUES ($1, $2)`, h, people[1])
	got := call(t, r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h})
	if got.Sent != 0 || !got.Done || len(r.outbox.Sent()) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestNotifyPointsTheButtonWhereTheAdminSaid(t *testing.T) {
	t.Parallel()
	r, h, admin, _ := interestRig(t, nil)
	call(t, r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h, RegisterUrl: new("https://datasciencegt.org/hackathons/x")})
	if got := r.outbox.Sent()[0].CTAURL; got != "https://datasciencegt.org/hackathons/x" {
		t.Errorf("button %s", got)
	}
}

// The URL becomes the email button's href, so a script or data scheme would ship a
// clickable payload to every interested hacker.
func TestNotifyRefusesARegisterURLThatIsNotAWebLinkBeforeSendingAnything(t *testing.T) {
	t.Parallel()
	r, h, admin, _ := interestRig(t, nil)
	for _, link := range []string{"javascript:alert(1)", "javascript://x.test/%0Aalert(1)", "data:text/html,x", "mailto:a@b.test", "not a url"} {
		_, err := r.as(admin).NotifyRegistrationOpen(t.Context(), connect.NewRequest(&queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h, RegisterUrl: new(link)}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", link, err)
		}
	}
	_, err := r.as(admin).NotifyRegistrationOpen(t.Context(), connect.NewRequest(&queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h, RegisterUrl: new("mailto:a@b.test")}))
	if got := violations(err); len(got) != 1 || got[0] != "The register link must start with http:// or https://" {
		t.Errorf("got %v", got)
	}
	if len(r.outbox.Sent()) != 0 || r.count(`SELECT count(*) FROM hackathon_interest WHERE registration_open_email_claimed_at IS NOT NULL`) != 0 {
		t.Error("something was claimed or sent")
	}
}

// Everyone who acts on the mail would land on a closed registration page.
func TestNotifyRefusesWhileRegistrationIsStillClosed(t *testing.T) {
	t.Parallel()
	r, _, admin, _ := interestRig(t, nil)
	announced := r.edition("announced", "announced", 30*day)
	refused(t, "announced", r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: announced}, connect.CodeInvalidArgument,
		"Registration is not open for this hackathon yet, so there is nothing to announce.")
	refused(t, "unknown", r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: unknown}, connect.CodeNotFound, "Hackathon not found")
	if len(r.outbox.Sent()) != 0 {
		t.Error("sent")
	}
}

// Out of quota is the account, not the address: marking them failed would drop the
// whole list from every later send.
func TestNotifyStopsAtTheMailQuotaMarksNoOneFailedAndReleasesTheClaim(t *testing.T) {
	t.Parallel()
	r, h, admin, _ := interestRig(t, map[string]string{"EMAIL_MAX_CONNECTIONS": "1"})
	r.outbox.Fail = func(mail.Email) error { return errors.New("550-5.4.5 Daily user sending quota exceeded.") }
	got := call(t, r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h})
	if !got.Limited || got.Sent != 0 || len(got.Failed) != 0 || got.Remaining != 2 || got.Done {
		t.Errorf("got %v", got)
	}
	if n := r.count(`SELECT count(*) FROM hackathon_interest WHERE registration_open_email_failed_at IS NOT NULL OR registration_open_email_sent_at IS NOT NULL OR registration_open_email_claimed_at IS NOT NULL`); n != 0 {
		t.Errorf("%d rows kept a mark", n)
	}
	// Once the quota is back a retry finds everyone, not nobody.
	r.outbox.Fail = nil
	if again := call(t, r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h}); again.Sent != 2 || !again.Done {
		t.Errorf("retry: %v", again)
	}
}

// A rejected address must not stop the rest of the batch, and must not be marked as
// sent. It is marked failed rather than left pending: left pending it is retried on
// every batch and the send can never report itself finished.
func TestNotifyKeepsGoingWhenOneAddressIsRejectedAndRecordsTheFailure(t *testing.T) {
	t.Parallel()
	r, h, admin, people := interestRig(t, nil)
	r.outbox.Fail = func(e mail.Email) error {
		if e.To == "hc-ada@gatech.edu" {
			return errors.New("550 rejected")
		}
		return nil
	}
	got := call(t, r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h})
	if got.Sent != 1 || !slices.Equal(got.Failed, []string{"hc-ada@gatech.edu"}) || !got.Done || got.Limited {
		t.Errorf("got %v", got)
	}
	if n := r.count(`SELECT count(*) FROM hackathon_interest WHERE user_id = $1 AND registration_open_email_failed_at IS NOT NULL AND registration_open_email_sent_at IS NULL`, people[0]); n != 1 {
		t.Errorf("the rejected address is not marked failed")
	}
	if n := r.count(`SELECT count(*) FROM hackathon_interest WHERE user_id = $1 AND registration_open_email_sent_at IS NOT NULL AND registration_open_email_failed_at IS NULL`, people[1]); n != 1 {
		t.Errorf("the other address is not marked sent")
	}
}

// A claim is reclaimable once it is old, and not before: two overlapping sends do
// not both take the same people.
func TestNotifyDoesNotTakeWhatAnotherSendHasClaimedUntilTheClaimIsOld(t *testing.T) {
	t.Parallel()
	r, h, admin, people := interestRig(t, nil)
	r.exec(`UPDATE hackathon_interest SET registration_open_email_claimed_at = now() - interval '1 minute' WHERE user_id = $1`, people[0])
	r.exec(`UPDATE hackathon_interest SET registration_open_email_claimed_at = now() - interval '20 minutes' WHERE user_id = $1`, people[1])
	got := call(t, r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h})
	if got.Sent != 1 || got.Remaining != 1 || got.Done || !slices.Equal(sent(r), []string{"hc-grace@gatech.edu"}) {
		t.Errorf("got %v, sent %v", got, sent(r))
	}
}

func TestNotifyIsRefusedToACallerWhoIsNotAnAdmin(t *testing.T) {
	t.Parallel()
	r, h, _, _ := interestRig(t, nil)
	refused(t, "notify", r.as(r.user("visitor")).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h}, connect.CodePermissionDenied, "Admin access required")
}

func TestEmailStatusCountsWhoWasToldWhoFailedAndWhoIsPending(t *testing.T) {
	t.Parallel()
	r, h, admin, people := interestRig(t, nil)
	r.exec(`INSERT INTO hackathon_interest (hackathon_id, user_id) VALUES ($1, $2)`, h, r.user("third"))
	r.exec(`UPDATE hackathon_interest SET registration_open_email_sent_at = now() WHERE user_id = $1`, people[0])
	r.exec(`UPDATE hackathon_interest SET registration_open_email_failed_at = now() WHERE user_id = $1`, people[1])
	got := call(t, r.as(admin).RegistrationOpenEmailStatus, &queryv1.HackathonServiceRegistrationOpenEmailStatusRequest{HackathonId: h})
	if got.Total != 3 || got.Sent != 1 || got.Failed != 1 || got.Pending != 1 {
		t.Errorf("got %v", got)
	}
}

// Taking interest in a draft would confirm that staff are planning something, so a
// draft answers the way a made-up id does.
func TestInterestHidesADraftAndANonPublicEditionBehindNotFound(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	u := r.as(r.user("visitor"))
	draft := r.edition("draft", "draft", 30*day)
	hidden := r.edition("hidden", "announced", 30*day)
	r.exec(`UPDATE hackathon SET is_public = false WHERE id = $1`, hidden)
	for _, h := range []string{draft, hidden, unknown} {
		refused(t, h, u.RegisterInterest, &queryv1.HackathonServiceRegisterInterestRequest{HackathonId: h}, connect.CodeNotFound, "That hackathon is not accepting interest.")
	}
	if r.count(`SELECT count(*) FROM hackathon_interest`) != 0 {
		t.Error("written")
	}
}

// Taking interest here would collect a weaker signal from somebody who could have
// had an actual place.
func TestInterestSendsPeopleToRegisterOnceTheEditionIsOpenAndRefusesOnceItIsOver(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	u := r.as(r.user("visitor"))
	refused(t, "open", u.RegisterInterest, &queryv1.HackathonServiceRegisterInterestRequest{HackathonId: r.edition("open", "open", 30*day)}, connect.CodeInvalidArgument,
		"Registration is open — you can sign up properly now.")
	for _, st := range []string{"closed", "in_progress", "completed", "cancelled"} {
		refused(t, st, u.RegisterInterest, &queryv1.HackathonServiceRegisterInterestRequest{HackathonId: r.edition(st, st, 30*day)}, connect.CodeInvalidArgument,
			"This hackathon is no longer collecting interest.")
	}
}

// Upserted, so a second submit edits one entry. The unique index is what makes a
// double submit safe.
func TestInterestUpsertsSoASecondSubmitEditsOneEntry(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition("announced", "announced", 30*day), r.user("visitor")
	call(t, r.as(u).RegisterInterest, &queryv1.HackathonServiceRegisterInterestRequest{
		HackathonId: h, School: new(" Georgia Institute of Technology "), Country: new("United States"), GraduationYear: proto.Int32(2029), Experience: new("first"),
	})
	var school, country, exp string
	var year int32
	read := func() {
		if err := r.pool.QueryRow(t.Context(), `SELECT school, country, graduation_year, experience FROM hackathon_interest WHERE user_id = $1`, u).Scan(&school, &country, &year, &exp); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if school != "Georgia Institute of Technology" || country != "United States" || year != 2029 || exp != "first" {
		t.Errorf("stored %q %q %d %q", school, country, year, exp)
	}
	if got := call(t, r.as(u).RegisterInterest, &queryv1.HackathonServiceRegisterInterestRequest{HackathonId: h, School: new("MIT"), GraduationYear: proto.Int32(2030), Experience: new("three_plus")}); !got.OnList {
		t.Errorf("got %v", got)
	}
	var country2 *string
	if err := r.pool.QueryRow(t.Context(), `SELECT school, country, graduation_year, experience FROM hackathon_interest WHERE user_id = $1`, u).Scan(&school, &country2, &year, &exp); err != nil {
		t.Fatal(err)
	}
	if school != "MIT" || country2 != nil || year != 2030 || exp != "three_plus" || r.count(`SELECT count(*) FROM hackathon_interest`) != 1 {
		t.Errorf("after the edit: %q %v %d %q", school, country2, year, exp)
	}
}

func TestInterestStoresABlankAnswerAsNullRatherThanAnEmptyString(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition("announced", "announced", 30*day), r.user("visitor")
	call(t, r.as(u).RegisterInterest, &queryv1.HackathonServiceRegisterInterestRequest{HackathonId: h, School: new(""), Country: new("   ")})
	if n := r.count(`SELECT count(*) FROM hackathon_interest WHERE school IS NULL AND country IS NULL AND graduation_year IS NULL AND experience IS NULL`); n != 1 {
		t.Errorf("not NULL")
	}
}

func TestInterestHoldsTheAnswersToTheirLimits(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition("announced", "announced", 30*day), r.as(r.user("visitor"))
	for what, in := range map[string]*queryv1.HackathonServiceRegisterInterestRequest{
		"a school over 200":  {HackathonId: h, School: new(strings.Repeat("s", 201))},
		"a country over 100": {HackathonId: h, Country: new(strings.Repeat("c", 101))},
		"a year before 1900": {HackathonId: h, GraduationYear: proto.Int32(1899)},
		"a year after 2100":  {HackathonId: h, GraduationYear: proto.Int32(2101)},
		"an unknown level":   {HackathonId: h, Experience: new("expert")},
	} {
		if _, err := u.RegisterInterest(t.Context(), connect.NewRequest(in)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Padding is trimmed away before the limit is judged.
	call(t, u.RegisterInterest, &queryv1.HackathonServiceRegisterInterestRequest{HackathonId: h, School: new("  " + strings.Repeat("s", 200) + "  ")})
}

// Editing your answers is normal; hammering the upsert is not. Per person.
func TestInterestIsLimitedPerPerson(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition("announced", "announced", 30*day), r.user("visitor")
	ok := 0
	var last error
	for range 22 {
		if _, err := r.as(u).RegisterInterest(t.Context(), connect.NewRequest(&queryv1.HackathonServiceRegisterInterestRequest{HackathonId: h})); err == nil {
			ok++
		} else {
			last = err
		}
	}
	if ok != 20 || last == nil || connect.CodeOf(last) != connect.CodeResourceExhausted || !strings.Contains(last.Error(), "Too many changes. Try again in a minute.") {
		t.Errorf("%d went through, last error %v", ok, last)
	}
}

func TestInterestCanBeLeftAndLeavingTwiceIsNotAnError(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition("announced", "announced", 30*day), r.user("visitor")
	call(t, r.as(u).RegisterInterest, &queryv1.HackathonServiceRegisterInterestRequest{HackathonId: h})
	if mine := call(t, r.as(u).MyInterest, &queryv1.HackathonServiceMyInterestRequest{HackathonId: h}); mine.Value == nil || mine.Value.UserId != u || mine.Value.HackathonId != h {
		t.Errorf("not on the list: %v", mine)
	}
	for range 2 {
		if got := call(t, r.as(u).WithdrawInterest, &queryv1.HackathonServiceWithdrawInterestRequest{HackathonId: h}); got.OnList {
			t.Errorf("got %v", got)
		}
	}
	if mine := call(t, r.as(u).MyInterest, &queryv1.HackathonServiceMyInterestRequest{HackathonId: h}); mine.Value != nil {
		t.Errorf("still on the list: %v", mine)
	}
}

func TestTheListIsRefusedToACallerWhoIsNotAnAdmin(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("announced", "announced", 30*day)
	refused(t, "list", r.as(r.user("visitor")).ListInterest, &queryv1.HackathonServiceListInterestRequest{HackathonId: h}, connect.CodePermissionDenied, "Admin access required")
	refused(t, "count", r.as(r.user("visitor2")).InterestCount, &queryv1.HackathonServiceInterestCountRequest{HackathonId: h}, connect.CodePermissionDenied, "Admin access required")
}

// Read through the join rather than a stored copy, so somebody who changes their
// address stays reachable.
func TestTheListIsReturnedToAnAdminWithTheirCurrentAddress(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition("announced", "announced", 30*day), r.staff("admin", "admin")
	u := r.user("visitor")
	call(t, r.as(u).RegisterInterest, &queryv1.HackathonServiceRegisterInterestRequest{HackathonId: h, School: new("GT")})
	r.exec(`UPDATE "user" SET email = 'new-address@example.test', name = 'Ada' WHERE id = $1`, u)
	got := call(t, r.as(admin).ListInterest, &queryv1.HackathonServiceListInterestRequest{HackathonId: h}).Items
	if len(got) != 1 || got[0].Email != "new-address@example.test" || got[0].GetName() != "Ada" || got[0].GetSchool() != "GT" || got[0].UserId != u || got[0].CreatedAt == nil {
		t.Errorf("got %v", got)
	}
}

func TestTheListIsNewestFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition("announced", "announced", 30*day), r.staff("admin", "admin")
	for i, name := range []string{"a", "b", "c"} {
		r.exec(`INSERT INTO hackathon_interest (hackathon_id, user_id, created_at) VALUES ($1, $2, $3)`, h, r.user(name), time.Now().Add(time.Duration(i)*time.Hour))
	}
	got := call(t, r.as(admin).ListInterest, &queryv1.HackathonServiceListInterestRequest{HackathonId: h}).Items
	if len(got) != 3 || got[0].UserId != "hc-c" || got[2].UserId != "hc-a" {
		t.Errorf("got %v", got)
	}
}

func TestTheCountIsThisEditionsInterestRows(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, other, admin := r.edition("announced", "announced", 30*day), r.edition("other", "announced", 40*day), r.staff("admin", "admin")
	for _, name := range []string{"a", "b", "c"} {
		r.exec(`INSERT INTO hackathon_interest (hackathon_id, user_id) VALUES ($1, $2)`, h, r.user(name))
	}
	r.exec(`INSERT INTO hackathon_interest (hackathon_id, user_id) VALUES ($1, 'hc-a')`, other)
	if got := call(t, r.as(admin).InterestCount, &queryv1.HackathonServiceInterestCountRequest{HackathonId: h}); got.Value != 3 {
		t.Errorf("got %v", got)
	}
}

func TestNotifyStopsWhenTheMailServerIsNotReached(t *testing.T) {
	t.Parallel()
	r, h, admin, _ := interestRig(t, nil)
	// A real mailer against a closed port: the failure an outage gives.
	down := mail.FromEnv(func(key string) string {
		return map[string]string{"EMAIL_SERVER_HOST": "127.0.0.1", "EMAIL_SERVER_PORT": "1"}[key]
	})
	r.outbox.Fail = func(e mail.Email) error { return down.Send(context.Background(), e) }
	got := call(t, r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h})
	if !got.Unreachable || got.Sent != 0 || len(got.Failed) != 0 || got.Remaining != 2 {
		t.Errorf("got %v", got)
	}
	r.outbox.Fail = nil
	if again := call(t, r.as(admin).NotifyRegistrationOpen, &queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: h}); again.Sent != 2 || !again.Done {
		t.Errorf("retry: %v", again)
	}
}
