// ports: packages/api/src/.internal-tests/volunteer.db.test.ts (applying, how they want to help, the edition window, editing and withdrawing)
package volunteer_test

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

func (r *rig) mine(t *testing.T, id, hackathon string) *queryv1.VolunteerServiceMyApplicationResponse {
	t.Helper()
	res, err := r.as(id).MyApplication(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceMyApplicationRequest{HackathonId: hackathon}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func has(t *testing.T, got map[string]any, key string) bool {
	t.Helper()
	_, ok := got[key]
	return ok
}

func TestApplyingStoresAPendingApplicationAndReadsItBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "submit"), r.user(t, "submit")

	if got := r.mine(t, u, h); got.Application != nil || !got.Accepting || !got.CanEdit {
		t.Fatalf("before: %+v", got)
	}
	res, err := r.as(u).Submit(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceSubmitRequest{HackathonId: h, Answers: venue()}))
	if err != nil || res.Msg.Status != "pending" {
		t.Fatalf("submit: %v, %v", res, err)
	}

	mine := r.mine(t, u, h).Application
	if mine == nil || mine.Status != "pending" || mine.Mode != "in_person" {
		t.Fatalf("mine: %+v", mine)
	}
	// Held in the form's own order, whatever order they were picked in.
	if !slices.Equal(mine.Answers.Availability, []string{"fri_setup", "sat_morning"}) || mine.Answers.Phone != "(404) 555-0142" {
		t.Errorf("answers %+v", mine.Answers)
	}
}

func TestApplicationsAreKeptToTheirOwner(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, a, b := r.edition(t, "private"), r.user(t, "priv-a"), r.user(t, "priv-b")
	r.apply(t, a, h, venue())

	if got := r.mine(t, b, h).Application; got != nil {
		t.Errorf("b reads %+v", got)
	}
}

// The request is read as JSON, so a client can send more than the message has.
func TestApplyingStripsKeysTheFormNeverAskedInTheAnswersAndAroundThem(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "strip"), r.user(t, "strip")

	reply := r.srv.Post(t, "/query.v1.VolunteerService/Submit", u, `{"hackathonId": "`+h+`", "status": "approved", "userId": "someone-else",
		"answers": {"mode": "in_person", "affiliation": "gt_student", "availability": ["fri_setup"], "roles": [], "shirtSize": "M",
		"dietary": [], "phone": "(404) 555-0142", "acknowledged": true, "isAdmin": true, "status": "approved", "ssn": "000"}}`)
	if reply.Status != 200 {
		t.Fatalf("%d %v", reply.Status, reply.Body)
	}

	row := r.application(t, u, h)
	if row.status != "pending" {
		t.Errorf("status %q", row.status)
	}
	keys := make([]string, 0, len(row.answers))
	for k := range row.answers {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"acknowledged", "affiliation", "availability", "dietary", "mode", "phone", "roles", "shirtSize"}; !slices.Equal(keys, want) {
		t.Errorf("keys %v, want %v", keys, want)
	}
}

func TestApplyingIsHeldToWhatTheFormRequires(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "rules"), r.user(t, "rules")
	with := func(change func(*queryv1.VolunteerServiceAnswers)) error {
		return r.submit(t, u, h, venue(change))
	}
	for name, c := range map[string]struct {
		change func(*queryv1.VolunteerServiceAnswers)
		want   string
	}{
		"no time block":          {func(a *queryv1.VolunteerServiceAnswers) { a.Availability = nil }, "Pick at least one time block you can cover."},
		"an unknown time block":  {func(a *queryv1.VolunteerServiceAnswers) { a.Availability = []string{"sun_brunch"} }, `Invalid option: expected one of "fri_setup"|"fri_checkin"|"fri_overnight"|"sat_morning"|"sat_afternoon"|"sat_evening"|"sat_overnight"|"sun_morning"|"sun_closing"`},
		"an unknown role":        {func(a *queryv1.VolunteerServiceAnswers) { a.Roles = []string{"bouncer"} }, ""},
		"an unknown affiliation": {func(a *queryv1.VolunteerServiceAnswers) { a.Affiliation = "alien" }, "Choose what describes you."},
		"an unknown shirt size":  {func(a *queryv1.VolunteerServiceAnswers) { a.ShirtSize = "XXXL" }, "Choose a shirt size."},
		"not acknowledged":       {func(a *queryv1.VolunteerServiceAnswers) { a.Acknowledged = false }, "Confirm that you understand how volunteers are confirmed."},
		"no phone":               {func(a *queryv1.VolunteerServiceAnswers) { a.Phone = "" }, "Enter a phone number we can reach on event days."},
		"a phone that is words":  {func(a *queryv1.VolunteerServiceAnswers) { a.Phone = "call me maybe" }, "Use digits, spaces and + ( ) - only."},
		"an unspecified diet":    {func(a *queryv1.VolunteerServiceAnswers) { a.Dietary = []string{"Other"} }, "Tell us your dietary restriction."},
	} {
		err := with(c.change)
		got := violations(err)
		if code(err) != connect.CodeInvalidArgument || len(got) == 0 || (c.want != "" && !slices.Contains(got, c.want)) {
			t.Errorf("%s: %v, %v", name, err, got)
		}
	}
	if _, ok := r.maybeApplication(t, u, h); ok {
		t.Fatal("a refused application was stored")
	}

	// Roles and the experience note are optional.
	if err := r.submit(t, u, h, venue(func(a *queryv1.VolunteerServiceAnswers) { a.Roles, a.Experience = nil, "   " })); err != nil {
		t.Fatal(err)
	}
	row := r.application(t, u, h)
	if roles, _ := row.answers["roles"].([]any); len(roles) != 0 || has(t, row.answers, "experience") {
		t.Errorf("answers %v", row.answers)
	}
}

func TestApplyingTakesOneApplicationPerPersonPerEdition(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, other, u := r.edition(t, "unique"), r.edition(t, "unique-other"), r.user(t, "unique")

	r.apply(t, u, h, venue())
	err := r.submit(t, u, h, venue(func(a *queryv1.VolunteerServiceAnswers) { a.Roles = []string{"photography"} }))
	rpctest.Refused(t, "second submit", err, connect.CodeAlreadyExists, "You have already applied to volunteer at this hackathon.")

	if n := r.count(t, `SELECT count(*) FROM hackathon_volunteer_application WHERE hackathon_id = $1`, h); n != 1 {
		t.Errorf("%d rows", n)
	}
	// The refused second submit changed nothing.
	if roles := r.application(t, u, h).answers["roles"]; !slices.Equal(anyStrings(roles), []string{"check_in", "meals"}) {
		t.Errorf("roles %v", roles)
	}
	// Another edition is another application.
	r.apply(t, u, other, venue())
}

func anyStrings(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, s := range list {
		out = append(out, s.(string))
	}
	return out
}

func TestTwoSubmitsAtTheSameMomentCollapseIntoOneRow(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "race"), r.user(t, "race")

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { errs[i] = r.submit(t, u, h, venue()) })
	}
	wg.Wait()
	if ok := count(errs, func(err error) bool { return err == nil }); ok != 1 {
		t.Errorf("%d submits succeeded: %v", ok, errs)
	}
	if n := r.count(t, `SELECT count(*) FROM hackathon_volunteer_application WHERE hackathon_id = $1`, h); n != 1 {
		t.Errorf("%d rows", n)
	}
}

func count[T any](xs []T, f func(T) bool) int {
	n := 0
	for _, x := range xs {
		if f(x) {
			n++
		}
	}
	return n
}

func TestApplyingIsRefusedToSomeoneBannedFromHackathonsButNotTheWayOut(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "banned"), r.user(t, "banned")
	r.apply(t, u, h, venue())
	r.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('banned@gatech.edu', 'test')`)

	rpctest.Refused(t, "update", r.update(t, u, h, venue()), connect.CodePermissionDenied,
		"You can't take part in Hacklytics events. If you think this is a mistake, email hello@hacklytics.io.")
	if err := r.submit(t, u, h, venue()); code(err) != connect.CodePermissionDenied {
		t.Errorf("submit: %v", err)
	}
	if err := r.withdraw(t, u, h); err != nil {
		t.Errorf("withdraw: %v", err)
	}
}

func TestTheModeIsAColumnAndComesFromWhatTheAnswersSay(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition(t, "mode-column")
	inPerson, online, mixed := r.user(t, "mode-in"), r.user(t, "mode-online"), r.user(t, "mode-both")

	r.apply(t, inPerson, h, venue())
	r.apply(t, online, h, mentor())
	r.apply(t, mixed, h, both())

	for u, want := range map[string]string{inPerson: "in_person", online: "online", mixed: "both"} {
		if row := r.application(t, u, h); row.mode != want || row.answers["mode"] != want {
			t.Errorf("%s: column %q, answers %q", u, row.mode, row.answers["mode"])
		}
	}
	if got := r.mine(t, mixed, h).Application; got.Mode != "both" {
		t.Errorf("read back %q", got.Mode)
	}
}

func TestAnOnlineMentorAppliesWithNoShirtSizeDietOrPhoneAndTheVenuesAnswersAreDropped(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "mentor-minimal"), r.user(t, "mentor-minimal")

	// Sent by a client that still carries the venue's answers: dropped.
	r.apply(t, u, h, mentor(func(a *queryv1.VolunteerServiceAnswers) {
		a.ShirtSize, a.Dietary, a.Availability = "M", []string{"Vegan"}, []string{"fri_setup"}
	}))

	want := map[string]any{
		"mode": "online", "affiliation": "industry", "topics": []any{"python", "llm_apps"},
		"onlineAvailability": []any{"o_fri_evening", "o_sat_evening"},
		"mentorExperience":   "Four years shipping ML services; mentored at two hackathons.", "acknowledged": true,
	}
	got := r.application(t, u, h).answers
	if len(got) != len(want) {
		t.Errorf("answers %v", got)
	}
	for k, v := range want {
		if !slices.Equal(anyStrings(v), anyStrings(got[k])) && v != got[k] {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
}

func TestAnInPersonApplicationIsHeldToAvailability(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "branch-in"), r.user(t, "branch-in")
	want := "Pick at least one time block you can cover."

	if got := violations(r.submit(t, u, h, venue(func(a *queryv1.VolunteerServiceAnswers) { a.Availability = nil }))); !slices.Contains(got, want) {
		t.Errorf("no availability: %v", got)
	}
	// A mentor's hours do not stand in for the venue's.
	got := violations(r.submit(t, u, h, venue(func(a *queryv1.VolunteerServiceAnswers) {
		a.Availability, a.OnlineAvailability = nil, []string{"o_fri_evening"}
	})))
	if !slices.Contains(got, want) {
		t.Errorf("online hours instead: %v", got)
	}
	if _, ok := r.maybeApplication(t, u, h); ok {
		t.Error("stored")
	}
}

func TestAnApplicationForBothIsHeldToBothSets(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "branch-both"), r.user(t, "branch-both")
	for want, change := range map[string]func(*queryv1.VolunteerServiceAnswers){
		"Pick at least one topic you can help with.":       func(a *queryv1.VolunteerServiceAnswers) { a.Topics = nil },
		"Pick at least one time block you can cover.":      func(a *queryv1.VolunteerServiceAnswers) { a.Availability = nil },
		"Enter a phone number we can reach on event days.": func(a *queryv1.VolunteerServiceAnswers) { a.Phone = "" },
	} {
		if got := violations(r.submit(t, u, h, both(change))); !slices.Contains(got, want) {
			t.Errorf("%q: %v", want, got)
		}
	}
	if _, ok := r.maybeApplication(t, u, h); ok {
		t.Fatal("stored")
	}

	r.apply(t, u, h, both())
	row := r.application(t, u, h)
	if row.mode != "both" || row.answers["phone"] != "(404) 555-0142" ||
		!slices.Equal(anyStrings(row.answers["availability"]), []string{"sat_morning"}) ||
		!slices.Equal(anyStrings(row.answers["topics"]), []string{"python", "llm_apps"}) {
		t.Errorf("row %+v", row)
	}
}

func TestTheModeColumnMovesWithTheAnswersWhenSomeoneChangesHowTheyHelp(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "mode-change"), r.user(t, "mode-change")
	r.apply(t, u, h, venue())

	if err := r.update(t, u, h, mentor()); err != nil {
		t.Fatal(err)
	}
	row := r.application(t, u, h)
	if row.mode != "online" {
		t.Errorf("mode %q", row.mode)
	}
	// The venue's answers are gone with it, not left beside the mentor's.
	if has(t, row.answers, "shirtSize") || has(t, row.answers, "availability") {
		t.Errorf("answers %v", row.answers)
	}

	if err := r.withdraw(t, u, h); err != nil {
		t.Fatal(err)
	}
	r.apply(t, u, h, both())
	if row := r.application(t, u, h); row.status != "pending" || row.mode != "both" {
		t.Errorf("after reapplying: %q %q", row.status, row.mode)
	}
}

func TestTheTextBehindOtherIsKeptOnlyWhileItIsPicked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "topic-other"), r.user(t, "topic-other")
	r.apply(t, u, h, mentor(func(a *queryv1.VolunteerServiceAnswers) { a.Topics, a.TopicOther = []string{"python", "other"}, "Rust" }))
	if got := r.application(t, u, h).answers["topicOther"]; got != "Rust" {
		t.Errorf("topicOther %v", got)
	}

	if err := r.update(t, u, h, mentor(func(a *queryv1.VolunteerServiceAnswers) { a.Topics, a.TopicOther = []string{"python"}, "Rust" })); err != nil {
		t.Fatal(err)
	}
	if has(t, r.application(t, u, h).answers, "topicOther") {
		t.Error("the text stayed after other was unpicked")
	}
}

func TestTheEditionTakesApplicationsWhileAnnouncedOrOpenAndBeforeTheEventStarts(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, status := range []string{"announced", "open"} {
		h, u := r.edition(t, "window-"+status, status), r.user(t, "window-"+status)
		if err := r.submit(t, u, h, venue()); err != nil {
			t.Errorf("%s: %v", status, err)
		}
	}
}

func TestAClosedEditionRefusesNewApplicationsButStillAllowsCorrections(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "closed", "closed"), r.user(t, "closed")
	// The page asks the same question before it shows a form.
	if got := r.mine(t, u, h); got.Accepting || !got.CanEdit {
		t.Errorf("window %+v", got)
	}
	rpctest.Refused(t, "submit", r.submit(t, u, h, venue()), connect.CodeInvalidArgument, "Volunteer applications for this hackathon are closed.")
	if _, ok := r.maybeApplication(t, u, h); ok {
		t.Error("stored")
	}
}

func TestOnceTheEventHasStartedNewApplicationsAreRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "started", "started"), r.user(t, "started")
	if got := r.mine(t, u, h); got.Accepting {
		t.Errorf("accepting %+v", got)
	}
	rpctest.Refused(t, "submit", r.submit(t, u, h, venue()), connect.CodeInvalidArgument, "Volunteer applications for this hackathon are closed.")
}

func TestADraftAPrivateOrAMissingEditionIsNotKnown(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	u := r.user(t, "unknown")
	for _, id := range []string{r.edition(t, "draft", "draft"), r.edition(t, "hidden", "hidden"), "00000000-0000-4000-8000-000000000000"} {
		rpctest.Refused(t, id, r.submit(t, u, id, venue()), connect.CodeNotFound, "That hackathon is not taking volunteer applications.")
	}
}

func TestAPendingApplicationCanBeCorrectedUntilTheEditionEnds(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "late-edit"), r.user(t, "late-edit")
	r.apply(t, u, h, venue())

	// Registration closes and the event starts: edits still land.
	r.exec(t, `UPDATE hackathon SET status = 'in_progress', start_date = $2, end_date = $3 WHERE id = $1`, h, time.Now().Add(-day), time.Now().Add(day))
	if err := r.update(t, u, h, venue(func(a *queryv1.VolunteerServiceAnswers) { a.Roles = []string{"photography"} })); err != nil {
		t.Fatal(err)
	}
	if got := r.application(t, u, h).answers["roles"]; !slices.Equal(anyStrings(got), []string{"photography"}) {
		t.Errorf("roles %v", got)
	}

	r.exec(t, `UPDATE hackathon SET status = 'completed', end_date = $2 WHERE id = $1`, h, time.Now().Add(-time.Hour))
	rpctest.Refused(t, "update", r.update(t, u, h, venue()), connect.CodeInvalidArgument, "This hackathon is over, so applications can't be edited.")
}

func TestEditingAPendingApplicationLeavesItsStatusAlone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "edit"), r.user(t, "edit")
	r.apply(t, u, h, venue())
	before := r.application(t, u, h)

	time.Sleep(15 * time.Millisecond)
	if err := r.update(t, u, h, venue(func(a *queryv1.VolunteerServiceAnswers) {
		a.Roles, a.Availability = []string{"photography"}, []string{"sun_closing"}
	})); err != nil {
		t.Fatal(err)
	}

	after := r.application(t, u, h)
	if after.status != "pending" || !slices.Equal(anyStrings(after.answers["roles"]), []string{"photography"}) ||
		!slices.Equal(anyStrings(after.answers["availability"]), []string{"sun_closing"}) {
		t.Errorf("after: %+v", after)
	}
	if !after.updatedAt.After(before.updatedAt) || !after.createdAt.Equal(before.createdAt) {
		t.Errorf("updated %v -> %v, created %v -> %v", before.updatedAt, after.updatedAt, before.createdAt, after.createdAt)
	}
}

func TestWhatAnOrganizerHasDecidedOrNeverWasAppliedForCannotBeEdited(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "edit-decided"), r.user(t, "edit-decided-admin", "admin"), r.user(t, "edit-decided")
	rpctest.Refused(t, "never applied", r.update(t, u, h, venue()), connect.CodeNotFound, "You have not applied to volunteer at this hackathon.")

	id := r.apply(t, u, h, venue())
	if _, err := r.decide(t, admin, id, "approved"); err != nil {
		t.Fatal(err)
	}
	rpctest.Refused(t, "decided", r.update(t, u, h, venue(func(a *queryv1.VolunteerServiceAnswers) { a.Roles = []string{"photography"} })),
		connect.CodeInvalidArgument, "Only a pending application can be edited. Contact an organizer to change a decided one.")
	if got := r.application(t, u, h).answers["roles"]; !slices.Equal(anyStrings(got), []string{"check_in", "meals"}) {
		t.Errorf("roles %v", got)
	}
}

func TestWithdrawingEndsTheApplicationAndAnotherCanFollowWhileTheEditionIsOpen(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "withdraw"), r.user(t, "withdraw")
	r.apply(t, u, h, venue())

	res, err := r.as(u).Withdraw(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceWithdrawRequest{HackathonId: h}))
	if err != nil || !res.Msg.Success {
		t.Fatalf("withdraw: %v, %v", res, err)
	}
	if got := r.application(t, u, h).status; got != "withdrawn" {
		t.Errorf("status %q", got)
	}
	rpctest.Refused(t, "again", r.withdraw(t, u, h), connect.CodeInvalidArgument, "This application is already withdrawn.")

	r.apply(t, u, h, venue(func(a *queryv1.VolunteerServiceAnswers) { a.Roles = []string{"help_desk"} }))
	again := r.application(t, u, h)
	if again.status != "pending" || !slices.Equal(anyStrings(again.answers["roles"]), []string{"help_desk"}) || again.reviewedAt != nil {
		t.Errorf("reapplied %+v", again)
	}
}

func TestWithdrawingFromAnApplicationNobodyMadeIsNotFound(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "withdraw-none"), r.user(t, "withdraw-none")
	rpctest.Refused(t, "withdraw", r.withdraw(t, u, h), connect.CodeNotFound, "You have not applied to volunteer at this hackathon.")
}

func TestAnApprovedApplicationCanBeWithdrawnButADeclinedOneStaysDeclined(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "withdraw-decided"), r.user(t, "withdraw-decided-admin", "admin")
	yes, no := r.user(t, "withdraw-yes"), r.user(t, "withdraw-no")
	for u, decision := range map[string]string{yes: "approved", no: "declined"} {
		if _, err := r.decide(t, admin, r.apply(t, u, h, venue()), decision); err != nil {
			t.Fatal(err)
		}
	}

	if err := r.withdraw(t, yes, h); err != nil {
		t.Fatal(err)
	}
	if got := r.application(t, yes, h).status; got != "withdrawn" {
		t.Errorf("status %q", got)
	}
	if ok, _ := approvedFor(t, r, yes, h); ok {
		t.Error("still approved")
	}

	rpctest.Refused(t, "declined withdraw", r.withdraw(t, no, h), connect.CodeInvalidArgument, "This application is already declined.")
	// A declined application is not reopened by applying again.
	rpctest.Refused(t, "declined submit", r.submit(t, no, h, venue()), connect.CodeAlreadyExists, "You have already applied to volunteer at this hackathon.")
	if got := r.application(t, no, h).status; got != "declined" {
		t.Errorf("status %q", got)
	}
}

func approvedFor(t *testing.T, r *rig, user, hackathon string) (bool, error) {
	t.Helper()
	return r.count(t, `SELECT count(*) FROM hackathon_volunteer_application WHERE user_id = $1 AND hackathon_id = $2 AND status = 'approved'`, user, hackathon) > 0, nil
}

func TestAWithdrawalIsNotOverwrittenByALateDecision(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "withdraw-first"), r.user(t, "withdraw-first-admin", "admin"), r.user(t, "withdraw-first")
	id := r.apply(t, u, h, venue())
	if err := r.withdraw(t, u, h); err != nil {
		t.Fatal(err)
	}

	_, err := r.decide(t, admin, id, "approved")
	rpctest.Refused(t, "decide", err, connect.CodeInvalidArgument, "The applicant withdrew, so there is nothing to decide.")
	if got := r.application(t, u, h).status; got != "withdrawn" || len(r.out.Sent()) != 0 {
		t.Errorf("status %q, %d mails", got, len(r.out.Sent()))
	}
}

func TestEveryMessageOfAWrongApplicationReachesTheClient(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "messages"), r.user(t, "messages")
	// Two things wrong at once: both are told, in the order the form reads them.
	err := r.submit(t, u, h, venue(func(a *queryv1.VolunteerServiceAnswers) { a.Affiliation, a.Availability = "alien", nil }))
	got := violations(err)
	if len(got) < 2 || !strings.HasPrefix(got[0], "Choose what describes you.") {
		t.Errorf("messages %v", got)
	}
}
