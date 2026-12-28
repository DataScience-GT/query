// ports: packages/api/src/.internal-tests/hackathon-flow.test.ts (1. Registration opens and closes), participant-edge.test.ts (Judges and hackers are separate people, Application links, 6. Registration under contention), routers.test.ts (register), hackathon-admin-edge.test.ts (Hackathon bans)
package hackathon_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
)

func (r *rig) openEdition(tag string) string {
	h := r.edition(tag, "open", 7*day)
	r.exec(`UPDATE hackathon SET registration_deadline = now() + interval '5 days' WHERE id = $1`, h)
	return h
}

func TestRegisterRefusesAnEditionThatIsNotOpen(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	u := r.user("a")
	for _, st := range []string{"draft", "announced", "closed", "in_progress", "completed"} {
		h := r.edition("closed-"+st, st, 7*day)
		refused(t, st, r.as(u).Register, application(h), connect.CodeInvalidArgument, "Registration is not open for this hackathon")
	}
	refused(t, "unknown", r.as(u).Register, application(unknown), connect.CodeNotFound, "Hackathon not found")
}

func TestRegisterTakesAnApplicationAsPendingAndWritesTheAnswers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("open")
	u := r.user("a")
	in := application(h)
	in.AnythingElse, in.FavoriteFlower, in.FavoriteSnack = new("  See you there.  "), new("Cherry blossom"), new("Pretzels")
	in.DietaryRestrictions = []string{"Vegan"}
	in.Gender, in.NeedsHardware = new("Woman"), new(true)
	got := call(t, r.as(u).Register, in)
	if got.RegistrationStatus != "pending" || got.HackathonId != h || got.Id == "" || got.RegisteredAt == nil {
		t.Errorf("got %v", got)
	}
	var first, track, journey, anything, flower, resume, state, gender, ramadan *string
	var excitement *int32
	var hardware, firstGen, under, mlh *bool
	var diet []string
	if err := r.pool.QueryRow(t.Context(), `SELECT first_name, track_interest, tech_journey, anything_else, favorite_flower, resume_url, travel_from_state, gender, ramadan_fasting,
		excitement, needs_hardware, first_generation, underrepresented, mlh_informational_emails, dietary_restrictions FROM hackathon_participant WHERE id = $1`, got.Id).
		Scan(&first, &track, &journey, &anything, &flower, &resume, &state, &gender, &ramadan, &excitement, &hardware, &firstGen, &under, &mlh, &diet); err != nil {
		t.Fatal(err)
	}
	if *first != "Ada" || *track != "Not sure yet" || *journey != in.TechJourney || *anything != "See you there." || *flower != "Cherry blossom" ||
		*resume != "https://example.com/resume.pdf" || *state != "GA" || *gender != "Woman" || *ramadan != "No" || *excitement != 8 || !*hardware || len(diet) != 1 {
		t.Errorf("stored %v %v %v %v %v %v %v %v %v %v %v %v", *first, *track, *journey, *anything, *flower, *resume, *state, *gender, *ramadan, *excitement, *hardware, diet)
	}
	// What the form left out takes the column's own default.
	if *firstGen || *under || *mlh {
		t.Errorf("flags %v %v %v", *firstGen, *under, *mlh)
	}
}

func TestRegisterAcceptsAnApplicationWithNoRamadanAnswerAndStoresNone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("ramadan")
	in := application(h)
	in.RamadanFasting = nil
	got := call(t, r.as(r.user("a")).Register, in)
	if n := r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND ramadan_fasting IS NULL`, got.Id); n != 1 {
		t.Errorf("a Ramadan answer was stored")
	}
}

func TestRegisterRefusesARamadanAnswerOutsideTheOfferedChoices(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	in := application(r.openEdition("ramadan-bad"))
	in.RamadanFasting = new("Maybe")
	if _, err := r.as(r.user("a")).Register(t.Context(), connect.NewRequest(in)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("got %v", err)
	}
}

// An answer is trimmed before it is judged, so blanks are not an answer, and the
// message is the one the form shows.
func TestRegisterRequiresEachEssayAnswer(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("essays")
	u := r.as(r.user("a"))
	for field, message := range map[string]string{
		"why_attend":          "Tell us what you hope to learn or gain",
		"tech_journey":        "Tell us about your journey in tech",
		"helpful_feedback":    "Tell us about the most helpful feedback you've gotten",
		"dream_build":         "Tell us what you would build",
		"track_interest":      "Pick the track you are most interested in",
		"travel_from_city":    "City is required",
		"travel_from_country": "Country is required",
	} {
		in := application(h)
		set(in, field, "   ")
		_, err := u.Register(t.Context(), connect.NewRequest(in))
		if got := violations(err); len(got) != 1 || got[0] != message {
			t.Errorf("%s: %v, %v", field, err, got)
		}
	}
}

func TestRegisterHoldsTheTrimmedAnswersToTheirLimits(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("limits")
	u := r.as(r.user("a"))
	long := func(n int) string { return strings.Repeat("é", n) }
	for _, c := range []struct {
		what string
		mod  func(*queryv1.HackathonServiceRegisterRequest)
		want string
	}{
		{"an essay over 2000", func(in *queryv1.HackathonServiceRegisterRequest) { in.WhyAttend = long(2001) }, "Too big: expected string to have <=2000 characters"},
		{"a track over 100", func(in *queryv1.HackathonServiceRegisterRequest) { in.TrackInterest = long(101) }, "Too big: expected string to have <=100 characters"},
		{"a note over 2000", func(in *queryv1.HackathonServiceRegisterRequest) { in.AnythingElse = new(long(2001)) }, "Too big: expected string to have <=2000 characters"},
		{"a flower over 60", func(in *queryv1.HackathonServiceRegisterRequest) { in.FavoriteFlower = new(long(61)) }, "Too big: expected string to have <=60 characters"},
	} {
		in := application(h)
		c.mod(in)
		if _, err := u.Register(t.Context(), connect.NewRequest(in)); len(violations(err)) != 1 || violations(err)[0] != c.want {
			t.Errorf("%s: %v", c.what, err)
		}
	}
	// Padding does not count against the limit: it is trimmed away first.
	in := application(h)
	in.WhyAttend = "  " + long(2000) + "  "
	call(t, u.Register, in)
}

func TestRegisterRefusesAnExcitementOutsideOneToTen(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("excited")
	u := r.as(r.user("a"))
	for _, n := range []int32{0, 11} {
		in := application(h)
		in.Excitement = n
		if _, err := u.Register(t.Context(), connect.NewRequest(in)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("excitement %d: %v", n, err)
		}
	}
}

// The graduation year is relative to now: a fixed range would accept years
// already past and start refusing real students later.
func TestRegisterHoldsTheGraduationYearToTheYearsAroundNow(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.svc.Now = func() time.Time { return time.Date(2027, 1, 10, 15, 0, 0, 0, time.UTC) }
	h := r.edition("grad", "open", 7*day)
	u := r.as(r.user("a"))
	for _, c := range []struct {
		year int32
		want string
	}{{2025, "Too small: expected number to be >=2026"}, {2036, "Too big: expected number to be <=2035"}} {
		in := application(h)
		in.GraduationYear = c.year
		if _, err := u.Register(t.Context(), connect.NewRequest(in)); len(violations(err)) != 1 || violations(err)[0] != c.want {
			t.Errorf("%d: %v", c.year, err)
		}
	}
	for _, year := range []int32{2026, 2035} {
		in := application(h)
		in.GraduationYear = year
		r.exec(`DELETE FROM hackathon_participant`)
		call(t, u.Register, in)
	}
}

func TestRegisterRefusesASecondRegistrationFromTheSameUser(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("twice")
	u := r.as(r.user("a"))
	call(t, u.Register, application(h))
	refused(t, "second", u.Register, application(h), connect.CodeInvalidArgument, "You are already registered for this hackathon")
}

// The unlocked read cannot stop a form that is submitted twice at once; the
// unique index does, and it is reported as the same refusal, not as a fault.
func TestRegisterReportsADoubleSubmittedFormAsAlreadyRegistered(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("race")
	u := r.as(r.user("a"))
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Go(func() { _, errs[i] = u.Register(t.Context(), connect.NewRequest(application(h))) })
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		} else if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "already registered") {
			t.Errorf("got %v", err)
		}
	}
	if won != 1 || r.count(`SELECT count(*) FROM hackathon_participant`) != 1 {
		t.Errorf("%d registrations won", won)
	}
}

func TestRegisterRefusesAfterTheDeadline(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("late")
	r.exec(`UPDATE hackathon SET registration_deadline = now() - interval '1 day' WHERE id = $1`, h)
	refused(t, "late", r.as(r.user("a")).Register, application(h), connect.CodeInvalidArgument, "Registration deadline has passed")
}

// Capacity caps acceptances, not applications: a full house still takes
// applications, and the seat is enforced when an organiser accepts. So two people
// racing for the last seat both get in, and the seat count is untouched.
func TestRegisterTakesAnApplicationWhenEverySeatIsTaken(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("full")
	r.exec(`UPDATE hackathon SET max_participants = 1 WHERE id = $1`, h)
	r.participant(h, r.user("seated"), "approved")
	updated := r.id(`SELECT updated_at::text FROM hackathon WHERE id = $1`, h)
	a, b := r.as(r.user("a")), r.as(r.user("b"))
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, c := range []queryv1connect.HackathonServiceClient{a, b} {
		wg.Go(func() { _, errs[i] = c.Register(t.Context(), connect.NewRequest(application(h))) })
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Errorf("got %v and %v", errs[0], errs[1])
	}
	if now := r.id(`SELECT updated_at::text FROM hackathon WHERE id = $1`, h); now != updated {
		t.Errorf("the edition was written")
	}
	if got := call(t, r.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: h}); got.CurrentParticipants != 1 {
		t.Errorf("seats %d", got.CurrentParticipants)
	}
}

// The mirror of a judge being refused who registered: an approved judge who also
// competed could grade their own team.
func TestRegisterRefusesSomeoneWhoIsAJudgeForTheEdition(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("judge")
	u := r.user("judge")
	r.exec(`INSERT INTO judge (user_id, hackathon_id, is_active) VALUES ($1, $2, true)`, u, h)
	refused(t, "judge", r.as(u).Register, application(h), connect.CodePermissionDenied, "You are a judge for this hackathon, so you can't register as a hacker.")
	if r.count(`SELECT count(*) FROM hackathon_participant`) != 0 {
		t.Error("registered anyway")
	}
}

// A membership is annual and edition-independent, so it is keyed on the person.
func TestRegisterLinksTheMemberRowOfTheApplicant(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("member")
	u := r.user("member")
	m := r.id(`INSERT INTO member (user_id, first_name, last_name, pass_code, membership_start_date) VALUES ($1, 'A', 'B', gen_random_uuid(), now()) RETURNING id`, u)
	got := call(t, r.as(u).Register, application(h))
	if linked := r.id(`SELECT member_id FROM hackathon_participant WHERE id = $1`, got.Id); linked != m {
		t.Errorf("linked %s, want %s", linked, m)
	}
}

func TestRegisterNeedsAResumeLinkOrAnUpload(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("resume")
	u := r.user("a")
	in := application(h)
	in.ResumeUrl = nil
	refused(t, "none", r.as(u).Register, in, connect.CodeInvalidArgument, "Upload your resume or paste a link to it.")
	in.ResumeUrl = new("")
	refused(t, "empty", r.as(u).Register, in, connect.CodeInvalidArgument, "Upload your resume or paste a link to it.")
	r.exec(`INSERT INTO member_resume (user_id, storage_key, file_name, size_bytes) VALUES ($1, 'k', 'cv.pdf', 10)`, u)
	if got := call(t, r.as(u).Register, in); got.Id == "" {
		t.Errorf("got %v", got)
	}
	if n := r.count(`SELECT count(*) FROM hackathon_participant WHERE resume_url IS NULL`); n != 1 {
		t.Errorf("an empty link was stored")
	}
}

// These links are rendered as hrefs for staff, and z.string().url() accepts any scheme.
func TestRegisterRefusesLinksThatAreNotWebLinks(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("links")
	u := r.as(r.user("a"))
	for _, link := range []string{"javascript:alert(1)", "ftp://example.com/cv.pdf", "data:text/html,x"} {
		in := application(h)
		in.ResumeUrl = new(link)
		if _, err := u.Register(t.Context(), connect.NewRequest(in)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s as a resume: %v", link, err)
		}
	}
	for _, field := range []string{"linkedin_url", "github_url"} {
		in := application(h)
		set(in, field, "javascript:alert(1)")
		if _, err := u.Register(t.Context(), connect.NewRequest(in)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", field, err)
		}
	}
	// Said in the form's words.
	in := application(h)
	in.ResumeUrl = new("ftp://example.com/cv.pdf")
	_, err := u.Register(t.Context(), connect.NewRequest(in))
	if got := violations(err); len(got) != 1 || got[0] != "Must start with http:// or https://" {
		t.Errorf("ftp: %v", got)
	}
	in.ResumeUrl = new("not a url")
	_, err = u.Register(t.Context(), connect.NewRequest(in))
	if got := violations(err); len(got) != 2 || got[0] != "Invalid URL" {
		t.Errorf("not a url: %v", got)
	}
	in.ResumeUrl = new("https://example.com/" + strings.Repeat("a", 500))
	_, err = u.Register(t.Context(), connect.NewRequest(in))
	if got := violations(err); len(got) != 1 || got[0] != "Too big: expected string to have <=500 characters" {
		t.Errorf("long: %v", got)
	}
}

func TestRegisterAcceptsWebLinksAndEmptyStrings(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("weblinks")
	in := application(h)
	in.ResumeUrl, in.LinkedinUrl, in.GithubUrl = new("https://example.com/cv.pdf"), new(""), new("http://github.com/ada")
	got := call(t, r.as(r.user("a")).Register, in)
	if n := r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND linkedin_url IS NULL AND github_url = 'http://github.com/ada'`, got.Id); n != 1 {
		t.Errorf("stored wrongly")
	}
}

func TestRegisterRequiresTheThreeConsentsAndTheYesNoAnswers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("consent")
	u := r.as(r.user("a"))
	for _, c := range []struct {
		mod  func(*queryv1.HackathonServiceRegisterRequest)
		want string
	}{
		{func(in *queryv1.HackathonServiceRegisterRequest) { in.AgreeToCodeOfConduct = false }, "You must agree to the Code of Conduct"},
		{func(in *queryv1.HackathonServiceRegisterRequest) { in.MlhCodeOfConduct = false }, "You must agree to the MLH Code of Conduct"},
		{func(in *queryv1.HackathonServiceRegisterRequest) { in.MlhDataSharing = false }, "You must agree to share your registration with MLH"},
	} {
		in := application(h)
		c.mod(in)
		if _, err := u.Register(t.Context(), connect.NewRequest(in)); len(violations(err)) != 1 || violations(err)[0] != c.want {
			t.Errorf("%s: %v", c.want, err)
		}
	}
	// A yes/no answer that was never given is not a "no".
	in := application(h)
	in.IsDsgtMember = nil
	if _, err := u.Register(t.Context(), connect.NewRequest(in)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a missing answer: %v", err)
	}
}

func TestRegisterNamesTheIdWhenItIsNotOne(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	in := application("not-a-uuid")
	_, err := r.as(r.user("a")).Register(t.Context(), connect.NewRequest(in))
	if got := violations(err); len(got) != 1 || got[0] != "Invalid hackathon ID" {
		t.Errorf("got %v", got)
	}
}

// Submitted, so the draft has done its job.
func TestRegisterClearsTheDraftInTheSameWrite(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("draft")
	u := r.user("a")
	call(t, r.as(u).SaveMyDraft, &queryv1.HackathonServiceSaveMyDraftRequest{HackathonId: h, Data: &queryv1.HackathonServiceDraftData{FirstName: new("Ada")}})
	call(t, r.as(u).Register, application(h))
	if n := r.count(`SELECT count(*) FROM hackathon_application_draft WHERE user_id = $1`, u); n != 0 {
		t.Errorf("%d drafts left", n)
	}
}

// Anything broader takes every other person's cached data down with it.
func TestRegisterEvictsOnlyTheCachesItsOwnRegistrationChanged(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("evict")
	u := r.user("a")
	r.cache.Set("hackathons:list", "kept", time.Minute)
	r.cache.Set("hackathon:registrations:other_user", "kept", time.Minute)
	r.cache.Set("hackathon:registrations:"+u, "mine", time.Minute)
	r.cache.Set("hackathon:"+h+":participants", "roster", time.Minute)
	call(t, r.as(u).Register, application(h))
	for key, want := range map[string]bool{"hackathons:list": true, "hackathon:registrations:other_user": true, "hackathon:registrations:" + u: false, "hackathon:" + h + ":participants": false} {
		if ok := cached(r, key); ok != want {
			t.Errorf("%s: kept %v, want %v", key, ok, want)
		}
	}
	// The next read of the person's own list sees it.
	if got := call(t, r.as(u).MyRegistrations, &queryv1.HackathonServiceMyRegistrationsRequest{}).Items; len(got) != 1 {
		t.Errorf("%d registrations", len(got))
	}
}

// A ban holds across providers and accounts on the same address, whatever its case.
func TestABannedPersonIsRefusedEveryWayOfTakingPart(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("ban")
	u := r.user("banned")
	r.ban("hc-banned@gatech.edu")
	c := r.as(u)
	const message = "You can't take part in Hacklytics events. If you think this is a mistake, email hello@hacklytics.io."
	refused(t, "register", c.Register, application(h), connect.CodePermissionDenied, message)
	refused(t, "update", c.UpdateMyRegistration, edit(application(h)), connect.CodePermissionDenied, message)
	refused(t, "confirm", c.ConfirmAttendance, &queryv1.HackathonServiceConfirmAttendanceRequest{HackathonId: h}, connect.CodePermissionDenied, message)
	refused(t, "interest", c.RegisterInterest, &queryv1.HackathonServiceRegisterInterestRequest{HackathonId: h}, connect.CodePermissionDenied, message)
	refused(t, "draft", c.SaveMyDraft, &queryv1.HackathonServiceSaveMyDraftRequest{HackathonId: h, Data: &queryv1.HackathonServiceDraftData{}}, connect.CodePermissionDenied, message)
	refused(t, "read draft", c.GetMyDraft, &queryv1.HackathonServiceGetMyDraftRequest{HackathonId: h}, connect.CodePermissionDenied, message)
	// Not the ways out, so a banned person can still undo what they already did.
	refused(t, "withdraw", c.WithdrawRegistration, &queryv1.HackathonServiceWithdrawRegistrationRequest{HackathonId: h}, connect.CodeNotFound, "You are not registered for this hackathon.")
	call(t, c.WithdrawInterest, &queryv1.HackathonServiceWithdrawInterestRequest{HackathonId: h})
	call(t, c.MyRegistrations, &queryv1.HackathonServiceMyRegistrationsRequest{})
	if r.count(`SELECT count(*) FROM hackathon_participant`) != 0 {
		t.Error("registered anyway")
	}
}

func TestEveryoneElseGetsThroughTheBanGate(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("noban")
	r.ban("somebody-else@example.test")
	_, err := r.as(r.user("a")).ConfirmAttendance(t.Context(), connect.NewRequest(&queryv1.HackathonServiceConfirmAttendanceRequest{HackathonId: h}))
	if strings.Contains(err.Error(), "can't take part") {
		t.Errorf("got %v", err)
	}
}

func TestEverySubmittedFormCanBeReadBackFromMyRegistrations(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("mine")
	u := r.user("a")
	call(t, r.as(u).Register, application(h))
	got := call(t, r.as(u).MyRegistrations, &queryv1.HackathonServiceMyRegistrationsRequest{}).Items
	if len(got) != 1 || got[0].RegistrationStatus != "pending" || got[0].Hackathon.Name != "HC mine" || got[0].Team != nil {
		t.Errorf("got %v", got)
	}
}

func TestApplicantsAre18OrOlder(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("age")
	u := r.as(r.user("age"))
	in := application(h)
	in.Age = 17
	if _, err := u.Register(t.Context(), connect.NewRequest(in)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a 17-year-old got %v, want a refusal", err)
	}
	in.Age = 18
	if _, err := u.Register(t.Context(), connect.NewRequest(in)); err != nil {
		t.Errorf("an 18-year-old was refused: %v", err)
	}
}
