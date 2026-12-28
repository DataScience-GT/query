// ports: packages/api/src/.internal-tests/judge-edge.test.ts (2. A judge's preferred track must exist on the edition, 6. Editing an application and the in-person answer), packages/api/src/.internal-tests/routers.test.ts (7. judge.register refusals)
package judge_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

func track(name string) func(*queryv1.JudgeServiceRegisterRequest) {
	return func(m *queryv1.JudgeServiceRegisterRequest) { m.PreferredTrack = &name }
}

// assigned is the track an application carries, and whether there is one.
func (r *rig) assigned(t *testing.T, user, hackathon string) (track *string, found bool) {
	t.Helper()
	var n int
	r.scan(t, `SELECT count(*), max(a.track) FROM judge_assignment a JOIN judge j ON j.id = a.judge_id WHERE j.user_id = $1 AND a.hackathon_id = $2`, user, hackathon)(&n, &track)
	return track, n > 0
}

func TestRegisteringRefusesATrackTheEditionDoesNotHave(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "track", "Sports"), r.user(t, "applicant")
	r.exec(t, `UPDATE hackathon SET challenges = ARRAY['AWS'] WHERE id = $1`, h)

	err := r.register(t, u, form(h, track("Web3")))
	rpctest.Refused(t, "register", err, connect.CodeInvalidArgument, `"Web3" is not a track or challenge on this hackathon. Choose one of: Sports, AWS, createX.`)
	if _, found := r.assigned(t, u, h); found || r.count(t, `SELECT count(*) FROM judge`) != 0 {
		t.Error("a refused application was stored")
	}
}

func TestRegisteringOnAnEditionWithNoLabelsOffersTheOneThatAlwaysExists(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "no-labels"), r.user(t, "applicant")
	err := r.register(t, u, form(h, track("Web3")))
	rpctest.Refused(t, "register", err, connect.CodeInvalidArgument,
		"This hackathon has no tracks or challenges configured yet. Leave the track empty and an organizer will place you.")
}

func TestRegisteringStoresWhetherTheJudgeCanAttendInPerson(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "attend", "Sports"), r.user(t, "applicant")
	if err := r.register(t, u, form(h, track("sports"), func(m *queryv1.JudgeServiceRegisterRequest) { m.CanAttendInPerson = new(false) })); err != nil {
		t.Fatal(err)
	}
	var can *bool
	r.scan(t, `SELECT can_attend_in_person FROM judge WHERE user_id = $1`, u)(&can)
	if can == nil || *can {
		t.Errorf("can attend %v", can)
	}
}

func TestRegisteringRequiresTheInPersonAnswer(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "attend-missing"), r.user(t, "applicant")
	err := r.register(t, u, form(h, func(m *queryv1.JudgeServiceRegisterRequest) { m.CanAttendInPerson = nil }))
	if code(err) != connect.CodeInvalidArgument || r.count(t, `SELECT count(*) FROM judge`) != 0 {
		t.Errorf("register: %v", err)
	}
}

func TestRegisteringRequiresTheTwoTextsAndRejectsWhitespaceOnlyText(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "texts"), r.user(t, "applicant")
	for field, set := range map[string]func(*queryv1.JudgeServiceRegisterRequest, string){
		"previous_experience": func(m *queryv1.JudgeServiceRegisterRequest, v string) { m.PreviousExperience = v },
		"why_judge":           func(m *queryv1.JudgeServiceRegisterRequest, v string) { m.WhyJudge = v },
	} {
		for _, value := range []string{"", "   \n "} {
			err := r.register(t, u, form(h, func(m *queryv1.JudgeServiceRegisterRequest) { set(m, value) }))
			if got := violations(err); code(err) != connect.CodeInvalidArgument || !slices.Contains(got, "Too small: expected string to have >=1 characters") {
				t.Errorf("%s %q: %v, %v", field, value, err, got)
			}
		}
	}
	if r.count(t, `SELECT count(*) FROM judge`) != 0 {
		t.Error("a refused application was stored")
	}
}

func TestRegisteringAcceptsAnApplicationWithoutAShirtSizeAndTrimsTheAnswers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "trim"), r.user(t, "applicant")
	if err := r.register(t, u, form(h, func(m *queryv1.JudgeServiceRegisterRequest) { m.WhyJudge = "  Love it  " })); err != nil {
		t.Fatal(err)
	}
	var why string
	var shirt *string
	r.scan(t, `SELECT why_judge, shirt_size FROM judge WHERE user_id = $1`, u)(&why, &shirt)
	if why != "Love it" || shirt != nil {
		t.Errorf("why %q, shirt %v", why, shirt)
	}
}

func TestRegisteringStoresTheEditionsOwnSpellingOfADifferentlyCasedTrack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "spelling", "Sports"), r.user(t, "applicant")
	if err := r.register(t, u, form(h, track("sports"))); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.assigned(t, u, h); got == nil || *got != "Sports" {
		t.Errorf("track %v", got)
	}
}

func TestRegisteringAcceptsAChallengeLabelAndCreateX(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition(t, "challenge", "Sports")
	r.exec(t, `UPDATE hackathon SET challenges = ARRAY['AWS'] WHERE id = $1`, h)
	for user, want := range map[string]string{"aws": "AWS", "createx": "createX"} {
		u := r.user(t, user)
		if err := r.register(t, u, form(h, track(want))); err != nil {
			t.Fatal(err)
		}
		if got, _ := r.assigned(t, u, h); got == nil || *got != want {
			t.Errorf("%s: track %v", want, got)
		}
	}
}

func TestRegisteringWithNoTrackStoresNone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "no-track", "Sports"), r.user(t, "applicant")
	if err := r.register(t, u, form(h, track(""))); err != nil {
		t.Fatal(err)
	}
	if got, found := r.assigned(t, u, h); !found || got != nil {
		t.Errorf("track %v, found %v", got, found)
	}
}

func TestRegisteringTwiceForTheSameEditionIsAConflict(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "twice"), r.user(t, "applicant")
	if err := r.register(t, u, form(h)); err != nil {
		t.Fatal(err)
	}
	err := r.register(t, u, form(h, func(m *queryv1.JudgeServiceRegisterRequest) { m.Name = "Someone Else" }))
	rpctest.Refused(t, "second", err, connect.CodeAlreadyExists, "You have already applied to judge this hackathon.")
	// Nothing of the refused second application was kept.
	var name string
	r.scan(t, `SELECT name FROM judge WHERE user_id = $1`, u)(&name)
	if name != "Ada Lovelace" {
		t.Errorf("name %q", name)
	}
}

func TestRegisteringIsRefusedForAnEditionNobodyCanSee(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	u := r.user(t, "applicant")
	draft, hidden := r.edition(t, "draft"), r.edition(t, "hidden")
	r.exec(t, `UPDATE hackathon SET status = 'draft' WHERE id = $1`, draft)
	r.exec(t, `UPDATE hackathon SET is_public = false WHERE id = $1`, hidden)
	for _, id := range []string{"00000000-0000-4000-8000-000000000001", draft, hidden} {
		rpctest.Refused(t, id, r.register(t, u, form(id)), connect.CodeNotFound, "That hackathon is not taking judge applications.")
	}
}

func TestAnEditionWithJudgeApplicationsClosedRefusesNewOnesAndKeepsTheOldEditable(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition(t, "full")
	early, late := r.user(t, "early"), r.user(t, "late")
	if err := r.register(t, early, form(h)); err != nil {
		t.Fatal(err)
	}
	r.exec(t, `UPDATE hackathon SET judge_applications_closed = true WHERE id = $1`, h)

	rpctest.Refused(t, "register", r.register(t, late, form(h)), connect.CodeInvalidArgument,
		"Judge applications are closed. We already have the maximum number of judges.")
	if r.count(t, `SELECT count(*) FROM judge WHERE user_id = $1`, late) != 0 {
		t.Error("a refused application was stored")
	}
	saved, err := r.as(early).MyApplication(t.Context(), connect.NewRequest(&queryv1.JudgeServiceMyApplicationRequest{HackathonId: h}))
	if err != nil || saved.Msg.GetValue().GetName() != "Ada Lovelace" {
		t.Fatalf("saved answers %v, %v", saved, err)
	}
	if _, err := r.as(early).UpdateMyApplication(t.Context(), connect.NewRequest(&queryv1.JudgeServiceUpdateMyApplicationRequest{
		HackathonId: h, Name: "Ada King", Email: "early@gatech.edu", PreviousExperience: "None", WhyJudge: "Still keen", CanAttendInPerson: new(true),
	})); err != nil {
		t.Fatal(err)
	}
}

func TestRegisteringIsRefusedForARegisteredParticipant(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "participant"), r.user(t, "participant")
	r.exec(t, `INSERT INTO hackathon_participant (hackathon_id, user_id) VALUES ($1, $2)`, h, u)
	rpctest.Refused(t, "register", r.register(t, u, form(h)), connect.CodeInvalidArgument,
		"You cannot apply to be a judge because you are registered as a participant for this hackathon.")
}

func TestRegisteringIsRefusedToSomeoneBannedFromHackathons(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "banned"), r.user(t, "banned")
	r.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('banned@gatech.edu', 'test')`)
	rpctest.Refused(t, "register", r.register(t, u, form(h)), connect.CodePermissionDenied,
		"You can't take part in Hacklytics events. If you think this is a mistake, email hello@hacklytics.io.")
}

func TestRegisteringHoldsTheLinksAndTheSizeOfTheFields(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "fields"), r.user(t, "applicant")
	for name, c := range map[string]struct {
		change func(*queryv1.JudgeServiceRegisterRequest)
		want   string
	}{
		"a link that is not one": {func(m *queryv1.JudgeServiceRegisterRequest) { m.LinkedinUrl = new("linkedin") }, "Invalid URL"},
		"a github link too long": {func(m *queryv1.JudgeServiceRegisterRequest) {
			m.GithubUrl = new("https://a.test/" + strings.Repeat("x", 500))
		}, "Too big: expected string to have <=500 characters"},
		"a texts of 2001":               {func(m *queryv1.JudgeServiceRegisterRequest) { m.WhyJudge = strings.Repeat("w", 2001) }, "Too big: expected string to have <=2000 characters"},
		"an email that is not":          {func(m *queryv1.JudgeServiceRegisterRequest) { m.Email = "not-an-email" }, ""},
		"a name of 201":                 {func(m *queryv1.JudgeServiceRegisterRequest) { m.Name = strings.Repeat("n", 201) }, ""},
		"a phone of 21":                 {func(m *queryv1.JudgeServiceRegisterRequest) { m.Phone = new(strings.Repeat("1", 21)) }, ""},
		"no name":                       {func(m *queryv1.JudgeServiceRegisterRequest) { m.Name = "" }, ""},
		"a hackathon id that isn't one": {func(m *queryv1.JudgeServiceRegisterRequest) { m.HackathonId = "nope" }, ""},
	} {
		err := r.register(t, u, form(h, c.change))
		if code(err) != connect.CodeInvalidArgument || (c.want != "" && !slices.Contains(violations(err), c.want)) {
			t.Errorf("%s: %v, %v", name, err, violations(err))
		}
	}
	// Only a web link is kept; a blank one is none.
	err := r.register(t, u, form(h, func(m *queryv1.JudgeServiceRegisterRequest) { m.LinkedinUrl = new("ftp://x.test/ada") }))
	if code(err) != connect.CodeInvalidArgument || !slices.Contains(violations(err), "Invalid URL") {
		t.Errorf("a non-web link: %v", err)
	}
	if err := r.register(t, u, form(h, func(m *queryv1.JudgeServiceRegisterRequest) {
		m.LinkedinUrl, m.GithubUrl = new("http://x.test/ada"), new("")
	})); err != nil {
		t.Fatal(err)
	}
	var linkedin, github *string
	r.scan(t, `SELECT linkedin_url, github_url FROM judge WHERE user_id = $1`, u)(&linkedin, &github)
	if linkedin == nil || *linkedin != "http://x.test/ada" || github != nil {
		t.Errorf("linkedin %v, github %v", linkedin, github)
	}
}

// An organizer who adds a judge writes the judges row and no application. The judge
// who then applies updates that row, and a field the form left out stays as it was.
func TestRegisteringOnARowAnOrganizerAddedKeepsWhatTheFormLeftOut(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "added"), r.user(t, "added")
	id := r.rostered(t, u, h, true)
	r.exec(t, `UPDATE judge SET phone = '404-555-0100', company = 'Old Co', title = 'Old', specialty = 'Old', linkedin_url = 'https://old.test', github_url = 'https://old.test/g', shirt_size = 'M' WHERE id = $1`, id)

	if err := r.register(t, u, form(h, func(m *queryv1.JudgeServiceRegisterRequest) { m.Company = new("New Co"); m.GithubUrl = new("") })); err != nil {
		t.Fatal(err)
	}
	var phone, company, title, linkedin, github, shirt *string
	var active bool
	r.scan(t, `SELECT phone, company, title, linkedin_url, github_url, shirt_size, is_active FROM judge WHERE id = $1`, id)(&phone, &company, &title, &linkedin, &github, &shirt, &active)
	if phone == nil || *phone != "404-555-0100" || company == nil || *company != "New Co" || title == nil || *title != "Old" ||
		linkedin == nil || *linkedin != "https://old.test" || github == nil || *github != "" || shirt == nil || *shirt != "M" || !active {
		t.Errorf("phone %v company %v title %v linkedin %v github %v shirt %v active %v", phone, company, title, linkedin, github, shirt, active)
	}
	if n := r.count(t, `SELECT count(*) FROM judge WHERE user_id = $1`, u); n != 1 {
		t.Errorf("%d judge rows", n)
	}
	if _, found := r.assigned(t, u, h); !found {
		t.Error("no application was made")
	}
}

func TestRegisteringStartsUnapprovedAndWithAPendingApplication(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "pending"), r.user(t, "applicant")
	if err := r.register(t, u, form(h, func(m *queryv1.JudgeServiceRegisterRequest) {
		m.DietaryRestrictions, m.LinkedinUrl, m.GithubUrl = nil, new(""), nil
	})); err != nil {
		t.Fatal(err)
	}
	var active bool
	var diet []string
	var linkedin *string
	var status string
	r.scan(t, `SELECT j.is_active, j.dietary_restrictions, j.linkedin_url, a.status FROM judge j JOIN judge_assignment a ON a.judge_id = j.id WHERE j.user_id = $1`, u)(&active, &diet, &linkedin, &status)
	if active || diet == nil || len(diet) != 0 || linkedin != nil || status != "pending" {
		t.Errorf("active %v, diet %v, linkedin %v, status %q", active, diet, linkedin, status)
	}
}

func (r *rig) updateApplication(t *testing.T, user string, m *queryv1.JudgeServiceUpdateMyApplicationRequest) error {
	t.Helper()
	_, err := r.as(user).UpdateMyApplication(t.Context(), connect.NewRequest(m))
	return err
}

func TestAJudgeEditsTheirOwnApplicationWithoutTouchingApproval(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "edit", "Sports"), r.user(t, "judge")
	if err := r.register(t, u, form(h, func(m *queryv1.JudgeServiceRegisterRequest) { m.Phone = new("404") })); err != nil {
		t.Fatal(err)
	}
	r.exec(t, `UPDATE judge SET is_active = true`)
	r.exec(t, `UPDATE judge_assignment SET status = 'approved'`)

	err := r.updateApplication(t, u, edit(form(h, track("sports"), func(m *queryv1.JudgeServiceRegisterRequest) {
		m.CanAttendInPerson, m.WhyJudge = new(false), "  New reason "
	})))
	if err != nil {
		t.Fatal(err)
	}
	var can *bool
	var why, status string
	var active bool
	var phone *string
	var tr *string
	r.scan(t, `SELECT j.can_attend_in_person, j.why_judge, j.is_active, j.phone, a.status, a.track FROM judge j JOIN judge_assignment a ON a.judge_id = j.id`)(&can, &why, &active, &phone, &status, &tr)
	if can == nil || *can || why != "New reason" || !active || status != "approved" || tr == nil || *tr != "Sports" {
		t.Errorf("can %v why %q active %v status %q track %v", can, why, active, status, tr)
	}
	// The form resubmits every field, so a blank optional one clears it.
	if phone != nil {
		t.Errorf("phone %q stayed", *phone)
	}
}

func TestAJudgeCanOnlyEditTheirOwnRowAndItMustExist(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, other, stranger := r.edition(t, "edit-own"), r.user(t, "other"), r.user(t, "stranger")
	r.rostered(t, other, h, true)

	err := r.updateApplication(t, stranger, edit(form(h)))
	rpctest.Refused(t, "update", err, connect.CodeNotFound, "You have not applied to judge this hackathon.")
	var name string
	r.scan(t, `SELECT name FROM judge WHERE user_id = $1`, other)(&name)
	if name != "Judge other" {
		t.Errorf("another judge's row was edited: %q", name)
	}
}

func TestEditsAreRefusedOnceTheEditionIsOver(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "over"), r.user(t, "judge")
	r.rostered(t, u, h, true)

	r.exec(t, `UPDATE hackathon SET status = 'completed' WHERE id = $1`, h)
	rpctest.Refused(t, "update", r.updateApplication(t, u, edit(form(h))), connect.CodeInvalidArgument, "This hackathon is over, so applications can't be edited.")
	r.exec(t, `UPDATE hackathon SET status = 'open', start_date = $2, end_date = $3 WHERE id = $1`, h, time.Now().Add(-3*day), time.Now().Add(-day))
	_, err := r.as(u).SetMyAttendance(t.Context(), connect.NewRequest(&queryv1.JudgeServiceSetMyAttendanceRequest{HackathonId: h, CanAttendInPerson: new(true)}))
	rpctest.Refused(t, "attendance", err, connect.CodeInvalidArgument, "This hackathon is over, so applications can't be edited.")
	var can *bool
	r.scan(t, `SELECT can_attend_in_person FROM judge`)(&can)
	if can != nil {
		t.Errorf("can attend %v", *can)
	}
}

func TestAJudgeSavesJustTheInPersonAnswer(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "attendance"), r.user(t, "judge")
	r.rostered(t, u, h, true)
	res, err := r.as(u).SetMyAttendance(t.Context(), connect.NewRequest(&queryv1.JudgeServiceSetMyAttendanceRequest{HackathonId: h, CanAttendInPerson: new(true)}))
	if err != nil || !res.Msg.Success {
		t.Fatalf("set: %v, %v", res, err)
	}
	var can *bool
	var name string
	r.scan(t, `SELECT can_attend_in_person, name FROM judge`)(&can, &name)
	if can == nil || !*can || name != "Judge judge" {
		t.Errorf("can %v name %q", can, name)
	}
}

// accepted reports whether the user's judge row holds an accepted spot.
func (r *rig) accepted(t *testing.T, user string) bool {
	t.Helper()
	var ok bool
	r.scan(t, `SELECT spot_accepted_at IS NOT NULL FROM judge WHERE user_id = $1`, user)(&ok)
	return ok
}

func (r *rig) attend(t *testing.T, user, hackathon string, can bool) error {
	t.Helper()
	_, err := r.as(user).SetMyAttendance(t.Context(), connect.NewRequest(&queryv1.JudgeServiceSetMyAttendanceRequest{HackathonId: hackathon, CanAttendInPerson: &can}))
	return err
}

func TestAnApprovedJudgeAcceptsTheirSpotAndANoTakesItBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "accept"), r.user(t, "admin", "admin"), r.user(t, "judge")
	// A judge row and no application, as an organizer adds one.
	id := r.rostered(t, u, h, false)
	if err := r.setActive(t, admin, id, true); err != nil {
		t.Fatal(err)
	}
	mine := func() *queryv1.JudgeServiceApplicationStatus {
		res, err := r.as(u).MyApplications(t.Context(), connect.NewRequest(&queryv1.JudgeServiceMyApplicationsRequest{}))
		if err != nil || len(res.Msg.Items) != 1 {
			t.Fatalf("mine: %v, %v", res, err)
		}
		return res.Msg.Items[0]
	}
	if mine().SpotAcceptedAt != nil {
		t.Error("accepted by approval alone")
	}

	if err := r.attend(t, u, h, true); err != nil {
		t.Fatal(err)
	}
	if mine().SpotAcceptedAt == nil || r.list(t, admin, &h)[0].SpotAcceptedAt == nil {
		t.Error("a yes did not accept the spot")
	}
	// A second yes keeps the first time.
	r.exec(t, `UPDATE judge SET spot_accepted_at = '2020-01-01T00:00:00Z' WHERE id = $1`, id)
	if err := r.attend(t, u, h, true); err != nil {
		t.Fatal(err)
	}
	if at := mine().SpotAcceptedAt; at == nil || at.AsTime().Year() != 2020 {
		t.Errorf("a second yes moved the acceptance: %v", at)
	}
	// Approving again leaves the acceptance alone.
	if err := r.setActive(t, admin, id, true); err != nil {
		t.Fatal(err)
	}
	if !r.accepted(t, u) {
		t.Error("approving again cleared the acceptance")
	}

	if err := r.attend(t, u, h, false); err != nil {
		t.Fatal(err)
	}
	if r.accepted(t, u) {
		t.Error("a no kept the acceptance")
	}
}

func TestAWaitingJudgesYesIsNotAcceptance(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "accept-waiting"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, false)
	if err := r.attend(t, u, h, true); err != nil {
		t.Fatal(err)
	}
	if err := r.setActive(t, admin, id, true); err != nil {
		t.Fatal(err)
	}
	if r.accepted(t, u) {
		t.Error("accepted before approval")
	}
}

func TestSuspendingAJudgeClearsTheirAcceptance(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "accept-suspend"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	if err := r.attend(t, u, h, true); err != nil {
		t.Fatal(err)
	}
	for _, active := range []bool{false, true} {
		if err := r.setActive(t, admin, id, active); err != nil {
			t.Fatal(err)
		}
	}
	if r.accepted(t, u) {
		t.Error("the acceptance survived a suspension")
	}
}

func TestAnAcceptanceLastsOnlyWhileTheInPersonAnswerIsYes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "accept-edit"), r.user(t, "admin", "admin"), r.user(t, "judge")
	id := r.rostered(t, u, h, true)
	accept := func() {
		if err := r.attend(t, u, h, true); err != nil {
			t.Fatal(err)
		}
	}
	answer := func(can bool) *queryv1.JudgeServiceRegisterRequest {
		return form(h, func(m *queryv1.JudgeServiceRegisterRequest) { m.CanAttendInPerson = &can })
	}
	adminSets := func(can *bool) {
		if _, err := r.as(admin).SetCanAttendInPerson(t.Context(), connect.NewRequest(&queryv1.JudgeServiceSetCanAttendInPersonRequest{JudgeId: id, CanAttendInPerson: can})); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what string, want bool) {
		if got := r.accepted(t, u); got != want {
			t.Errorf("%s: accepted %v", what, got)
		}
	}

	// A judge an organizer added applies for the first time on their own row.
	accept()
	if err := r.register(t, u, answer(false)); err != nil {
		t.Fatal(err)
	}
	check("applying with no", false)

	accept()
	if err := r.updateApplication(t, u, edit(answer(true))); err != nil {
		t.Fatal(err)
	}
	check("editing with yes", true)
	if err := r.updateApplication(t, u, edit(answer(false))); err != nil {
		t.Fatal(err)
	}
	check("editing with no", false)

	accept()
	adminSets(new(true))
	check("admin yes", true)
	adminSets(new(false))
	check("admin no", false)
	accept()
	adminSets(nil)
	check("admin clear", false)
	adminSets(new(true))
	check("admin yes with none from the judge", true)
}

func TestABannedJudgeCannotAcceptTheirSpot(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "accept-ban"), r.user(t, "banned")
	r.rostered(t, u, h, true)
	r.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('banned@gatech.edu', 'test')`)
	if err := r.attend(t, u, h, true); code(err) != connect.CodePermissionDenied {
		t.Errorf("banned: %v", err)
	}
	if r.accepted(t, u) {
		t.Error("a banned judge accepted")
	}
}

func TestSettingTheAnswerWithNoJudgeRowIsNotFound(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "attendance-none"), r.user(t, "stranger")
	_, err := r.as(u).SetMyAttendance(t.Context(), connect.NewRequest(&queryv1.JudgeServiceSetMyAttendanceRequest{HackathonId: h, CanAttendInPerson: new(false)}))
	rpctest.Refused(t, "attendance", err, connect.CodeNotFound, "You have not applied to judge this hackathon.")
}

func TestTheSavedApplicationPrefillsTheEditForm(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.edition(t, "prefill", "Sports"), r.user(t, "judge")
	get := func() *queryv1.JudgeServiceMyApplicationResponse {
		res, err := r.as(u).MyApplication(t.Context(), connect.NewRequest(&queryv1.JudgeServiceMyApplicationRequest{HackathonId: h}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	if got := get(); got.Value != nil {
		t.Fatalf("before applying: %+v", got)
	}
	if err := r.register(t, u, form(h, track("sports"), func(m *queryv1.JudgeServiceRegisterRequest) {
		m.Company, m.DietaryRestrictions = new("Analytical Engines"), []string{"vegan"}
	})); err != nil {
		t.Fatal(err)
	}
	got := get().Value
	if got == nil || got.GetName() != "Ada Lovelace" || got.GetCompany() != "Analytical Engines" || got.GetPreferredTrack() != "Sports" ||
		!slices.Equal(got.DietaryRestrictions, []string{"vegan"}) || !got.GetCanAttendInPerson() || got.GetWhyJudge() != "Love seeing student projects" {
		t.Errorf("application %+v", got)
	}
}

func TestMyApplicationsListsEveryApplicationAndEveryRowAnOrganizerAdded(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	applied, added, u := r.edition(t, "applied"), r.edition(t, "added"), r.user(t, "judge")
	if err := r.register(t, u, form(applied, func(m *queryv1.JudgeServiceRegisterRequest) { m.CanAttendInPerson = new(false) })); err != nil {
		t.Fatal(err)
	}
	r.rostered(t, u, added, true)

	list := func(id string) []*queryv1.JudgeServiceApplicationStatus {
		res, err := r.as(id).MyApplications(t.Context(), connect.NewRequest(&queryv1.JudgeServiceMyApplicationsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Items
	}
	got := list(u)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	// The judges row decides approval, and the application's own status column does not.
	if got[0].HackathonId != applied || got[0].Approved || got[0].CanAttendInPerson == nil || *got[0].CanAttendInPerson {
		t.Errorf("applied: %+v", got[0])
	}
	if got[1].HackathonId != added || !got[1].Approved || got[1].Track != nil {
		t.Errorf("added: %+v", got[1])
	}
	if none := list(r.user(t, "nobody")); len(none) != 0 {
		t.Errorf("a stranger has %+v", none)
	}
}
