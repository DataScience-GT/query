// ports: packages/api/src/.internal-tests/volunteer.db.test.ts (the volunteerAnswers cases, the edition window, isApprovedVolunteer and the roster filters and coverage)
package volunteer_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
	"github.com/DataScience-GT/query/apps/api/internal/volunteer"
)

type mod func(*volunteer.Answers)

func apply(a volunteer.Answers, mods []mod) volunteer.Answers {
	for _, m := range mods {
		m(&a)
	}
	return a
}

func inPerson(mods ...mod) volunteer.Answers {
	return apply(volunteer.Answers{
		Mode: "in_person", Affiliation: "gt_student", Availability: []string{"sat_morning", "fri_setup"},
		Roles: []string{"check_in", "meals"}, Experience: "Ran registration for a 300-person career fair.",
		ShirtSize: "M", Dietary: []string{"Vegetarian"}, Phone: "(404) 555-0142", Acknowledged: true,
	}, mods)
}

// An online mentor: no shirt size, diet or phone.
func online(mods ...mod) volunteer.Answers {
	return apply(volunteer.Answers{
		Mode: "online", Affiliation: "industry", Topics: []string{"llm_apps", "python"},
		OnlineAvailability: []string{"o_sat_evening", "o_fri_evening"},
		MentorExperience:   "Four years shipping ML services; mentored at two hackathons.", Acknowledged: true,
	}, mods)
}

// Both sets of questions.
func both(mods ...mod) volunteer.Answers {
	a := online()
	a.Mode, a.Availability, a.Roles, a.ShirtSize, a.Dietary, a.Phone = "both", []string{"sat_morning"}, []string{"help_desk"}, "L", []string{}, "(404) 555-0142"
	return apply(a, mods)
}

func validate(t *testing.T, a volunteer.Answers) (volunteer.Answers, []string) {
	t.Helper()
	out, violations := volunteer.Validate(a)
	messages := make([]string, len(violations))
	for i, v := range violations {
		messages[i] = v.Message
	}
	return out, messages
}

func keys(t *testing.T, a volunteer.Answers) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(a.JSON(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func only(t *testing.T, name string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %q, want %q", name, got, want)
	}
}

func TestAnswersDropUnknownKeysAndOrderAndDedupeTheTimeBlocks(t *testing.T) {
	out, msgs := validate(t, inPerson(func(a *volunteer.Answers) { a.Availability = []string{"sat_morning", "fri_setup", "sat_morning"} }))
	only(t, "violations", msgs)
	only(t, "availability", out.Availability, "fri_setup", "sat_morning")
	// What is stored is the keys the form asked, and no others.
	got := slices.Sorted(maps.Keys(keys(t, out)))
	only(t, "stored keys", got, "acknowledged", "affiliation", "availability", "dietary", "experience", "mode", "phone", "roles", "shirtSize")
}

func TestAnswersNeedAWayOfHelpingAndSaySo(t *testing.T) {
	for _, mode := range []string{"", "remote", "hybrid"} {
		_, msgs := validate(t, inPerson(func(a *volunteer.Answers) { a.Mode = mode }))
		only(t, "mode "+mode, msgs, "Choose how you want to help.")
	}
}

func TestInPersonNeedsAvailabilityAShirtSizeAndAPhone(t *testing.T) {
	_, msgs := validate(t, inPerson())
	only(t, "valid", msgs)
	_, msgs = validate(t, inPerson(func(a *volunteer.Answers) { a.Availability = nil }))
	only(t, "availability", msgs, "Pick at least one time block you can cover.")
	_, msgs = validate(t, inPerson(func(a *volunteer.Answers) { a.ShirtSize = "" }))
	only(t, "shirt", msgs, "Choose a shirt size.")
	_, msgs = validate(t, inPerson(func(a *volunteer.Answers) { a.Phone = "" }))
	only(t, "phone", msgs, "Enter a phone number we can reach on event days.")
}

func TestInPersonDoesNotAskTheMentorQuestionsAndDropsThemIfTheyComeAnyway(t *testing.T) {
	out, msgs := validate(t, inPerson(func(a *volunteer.Answers) {
		a.Topics, a.OnlineAvailability = []string{"python"}, []string{"o_fri_evening"}
	}))
	only(t, "violations", msgs)
	got := keys(t, out)
	if _, ok := got["topics"]; ok {
		t.Error("topics were kept")
	}
	if _, ok := got["onlineAvailability"]; ok {
		t.Error("onlineAvailability was kept")
	}
}

func TestAnApplicationIsHeldToWhatTheFormRequires(t *testing.T) {
	for name, c := range map[string]struct {
		a    volunteer.Answers
		want string
	}{
		"unknown block":       {inPerson(func(a *volunteer.Answers) { a.Availability = []string{"sun_brunch"} }), "Invalid option"},
		"unknown role":        {inPerson(func(a *volunteer.Answers) { a.Roles = []string{"bouncer"} }), "Invalid option"},
		"unknown affiliation": {inPerson(func(a *volunteer.Answers) { a.Affiliation = "alien" }), "Choose what describes you."},
		"unknown shirt":       {inPerson(func(a *volunteer.Answers) { a.ShirtSize = "XXXL" }), "Choose a shirt size."},
		"not acknowledged":    {inPerson(func(a *volunteer.Answers) { a.Acknowledged = false }), "Confirm that you understand"},
		"no phone":            {inPerson(func(a *volunteer.Answers) { a.Phone = "" }), "phone number"},
		"bad phone":           {inPerson(func(a *volunteer.Answers) { a.Phone = "call me maybe" }), "Use digits"},
		"long phone":          {inPerson(func(a *volunteer.Answers) { a.Phone = strings.Repeat("1", 26) }), "too long"},
		"other diet":          {inPerson(func(a *volunteer.Answers) { a.Dietary = []string{"Other"} }), "dietary restriction"},
		"other diet colon":    {inPerson(func(a *volunteer.Answers) { a.Dietary = []string{" Other: "} }), "dietary restriction"},
		"long note":           {inPerson(func(a *volunteer.Answers) { a.Experience = strings.Repeat("x", 1001) }), "Keep it under 1,000 characters."},
	} {
		_, msgs := validate(t, c.a)
		if len(msgs) == 0 || !strings.Contains(msgs[0], c.want) {
			t.Errorf("%s: got %q, want one with %q", name, msgs, c.want)
		}
	}
	// Roles and the experience note are optional.
	out, msgs := validate(t, inPerson(func(a *volunteer.Answers) { a.Roles, a.Experience = nil, "   " }))
	only(t, "optional", msgs)
	got := keys(t, out)
	if roles, ok := got["roles"].([]any); !ok || len(roles) != 0 {
		t.Errorf("roles %v", got["roles"])
	}
	if _, ok := got["experience"]; ok {
		t.Error("a blank note was kept")
	}
}

func TestTheNoteIsCountedInCodePointsAsZodDid(t *testing.T) {
	// 1000 flowers is 1000 code points, though 2000 UTF-16 units and 4000 bytes.
	_, msgs := validate(t, inPerson(func(a *volunteer.Answers) { a.Experience = strings.Repeat("\U0001F338", 1000) }))
	only(t, "1000 code points", msgs)
	_, msgs = validate(t, inPerson(func(a *volunteer.Answers) { a.Experience = strings.Repeat("\U0001F338", 1001) }))
	only(t, "1001 code points", msgs, "Keep it under 1,000 characters.")
}

func TestAnOnlineMentorNeedsTopicsHoursOnlineAndALineOfExperienceAndNothingForTheVenue(t *testing.T) {
	out, msgs := validate(t, online())
	only(t, "violations", msgs)
	only(t, "topics", out.Topics, "python", "llm_apps")
	only(t, "hours", out.OnlineAvailability, "o_fri_evening", "o_sat_evening")
	got := keys(t, out)
	for _, k := range []string{"shirtSize", "dietary", "availability", "roles", "phone"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s was kept", k)
		}
	}
}

func TestAnOnlineMentorAsksForEachOfTheThreeThingsItNeeds(t *testing.T) {
	_, msgs := validate(t, online(func(a *volunteer.Answers) { a.Topics = nil }))
	only(t, "topics", msgs, "Pick at least one topic you can help with.")
	_, msgs = validate(t, online(func(a *volunteer.Answers) { a.OnlineAvailability = nil }))
	only(t, "hours", msgs, "Pick at least one time you can be online.")
	_, msgs = validate(t, online(func(a *volunteer.Answers) { a.MentorExperience = "  " }))
	only(t, "experience", msgs, "Add a line about your experience.")
	_, msgs = validate(t, online(func(a *volunteer.Answers) { a.MentorExperience = strings.Repeat("x", 501) }))
	only(t, "long experience", msgs, "Keep it under 500 characters.")
}

// A client that still carries the venue's answers has them dropped.
func TestAnOnlineMentorIsNotAskedForTheVenuesAnswersSoAnEmptyAvailabilityIsFine(t *testing.T) {
	out, msgs := validate(t, online(func(a *volunteer.Answers) {
		a.Availability, a.ShirtSize, a.Dietary = nil, "", []string{"Other"}
	}))
	only(t, "violations", msgs)
	want := map[string]any{
		"mode": "online", "affiliation": "industry", "topics": []any{"python", "llm_apps"},
		"onlineAvailability": []any{"o_fri_evening", "o_sat_evening"},
		"mentorExperience":   "Four years shipping ML services; mentored at two hackathons.", "acknowledged": true,
	}
	if got, w := fmt.Sprint(keys(t, out)), fmt.Sprint(want); got != w {
		t.Errorf("stored %s, want %s", got, w)
	}
	out, _ = validate(t, online(func(a *volunteer.Answers) {
		a.ShirtSize, a.Dietary, a.Availability = "M", []string{"Vegan"}, []string{"fri_setup"}
	}))
	if got, w := fmt.Sprint(keys(t, out)), fmt.Sprint(want); got != w {
		t.Errorf("stored %s, want %s", got, w)
	}
}

func TestAnOnlineMentorTakesAPhoneIfOneIsGivenAndABlankOneAsNone(t *testing.T) {
	out, msgs := validate(t, online(func(a *volunteer.Answers) { a.Phone = "" }))
	only(t, "blank", msgs)
	if _, ok := keys(t, out)["phone"]; ok {
		t.Error("a blank phone was kept")
	}
	out, msgs = validate(t, online(func(a *volunteer.Answers) { a.Phone = "  (678) 555-0100 " }))
	only(t, "given", msgs)
	if out.Phone != "(678) 555-0100" {
		t.Errorf("phone %q", out.Phone)
	}
	for _, bad := range []string{"123", "call me"} {
		if _, msgs := validate(t, online(func(a *volunteer.Answers) { a.Phone = bad })); len(msgs) == 0 {
			t.Errorf("%q was accepted", bad)
		}
	}
	// JavaScript's \s: a no-break space is white space, a letter is not.
	if _, msgs := validate(t, online(func(a *volunteer.Answers) { a.Phone = "404 555 0142" })); len(msgs) != 0 {
		t.Errorf("white space refused: %q", msgs)
	}
}

func TestAnOnlineMentorIsAskedWhatTheOtherTopicIsAndItIsKeptOnlyWhileOtherIsPicked(t *testing.T) {
	_, msgs := validate(t, online(func(a *volunteer.Answers) { a.Topics = []string{"other"} }))
	only(t, "no text", msgs, "Tell us which other topic you can help with.")

	out, msgs := validate(t, online(func(a *volunteer.Answers) {
		a.Topics, a.TopicOther = []string{"python", "other"}, "  Rust  "
	}))
	only(t, "with text", msgs)
	if got := keys(t, out)["topicOther"]; got != "Rust" {
		t.Errorf("topicOther %v", got)
	}

	// Typed, then the chip was turned off again: nothing stale is stored.
	out, msgs = validate(t, online(func(a *volunteer.Answers) { a.Topics, a.TopicOther = []string{"python"}, "Rust" }))
	only(t, "switched off", msgs)
	if _, ok := keys(t, out)["topicOther"]; ok {
		t.Error("stale text was stored")
	}
	_, msgs = validate(t, online(func(a *volunteer.Answers) { a.Topics, a.TopicOther = []string{"other"}, strings.Repeat("x", 61) }))
	only(t, "long text", msgs, "Keep the topic under 60 characters.")
}

func TestAnApplicationForBothNeedsBothSets(t *testing.T) {
	_, msgs := validate(t, both())
	only(t, "valid", msgs)
	for name, c := range map[string]struct {
		mod  mod
		want string
	}{
		"availability": {func(a *volunteer.Answers) { a.Availability = nil }, "Pick at least one time block you can cover."},
		"shirt":        {func(a *volunteer.Answers) { a.ShirtSize = "" }, "Choose a shirt size."},
		"phone":        {func(a *volunteer.Answers) { a.Phone = "" }, "Enter a phone number we can reach on event days."},
		"topics":       {func(a *volunteer.Answers) { a.Topics = nil }, "Pick at least one topic you can help with."},
		"hours":        {func(a *volunteer.Answers) { a.OnlineAvailability = nil }, "Pick at least one time you can be online."},
		"experience":   {func(a *volunteer.Answers) { a.MentorExperience = "" }, "Add a line about your experience."},
	} {
		_, msgs := validate(t, both(c.mod))
		only(t, name, msgs, c.want)
	}
	// The phone is required, which an online-only mentor's is not.
	if _, msgs := validate(t, both(func(a *volunteer.Answers) { a.Phone = "" })); len(msgs) == 0 {
		t.Error("a blank phone was accepted for both")
	}
}

func TestStoredAnswersReadBack(t *testing.T) {
	out, _ := validate(t, both(func(a *volunteer.Answers) { a.Topics, a.TopicOther = []string{"python", "other"}, "Rust" }))
	back, err := volunteer.ParseStored(out.JSON())
	if err != nil || fmt.Sprint(back) != fmt.Sprint(out) {
		t.Errorf("%+v, %v", back, err)
	}
}

func row(status string, a volunteer.Answers) volunteer.Row {
	out, _ := volunteer.Validate(a)
	return volunteer.Row{Status: status, Mode: a.Mode, Answers: out}
}

func names(f volunteer.Filter, all map[string]volunteer.Row) []string {
	var out []string
	for name, r := range all {
		if f.Matches(r) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func TestTheRosterFiltersByStatusRoleAndBlockAndCountsCoverageOverEveryone(t *testing.T) {
	people := map[string]volunteer.Row{
		"ada": row("approved", inPerson(func(a *volunteer.Answers) {
			a.Roles, a.Availability = []string{"check_in"}, []string{"fri_setup", "sat_morning"}
		})),
		"bo": row("pending", inPerson(func(a *volunteer.Answers) {
			a.Roles, a.Availability = []string{"check_in", "photography"}, []string{"sat_morning"}
		})),
		"cy": row("declined", inPerson(func(a *volunteer.Answers) { a.Roles, a.Availability = []string{"meals"}, []string{"sun_closing"} })),
		"di": row("withdrawn", inPerson(func(a *volunteer.Answers) { a.Roles, a.Availability = nil, []string{"sat_morning"} })),
	}
	for name, c := range map[string]struct {
		f    volunteer.Filter
		want []string
	}{
		"status":    {volunteer.Filter{Status: "approved"}, []string{"ada"}},
		"role":      {volunteer.Filter{Role: "check_in"}, []string{"ada", "bo"}},
		"block":     {volunteer.Filter{Block: "sat_morning"}, []string{"ada", "bo", "di"}},
		"all three": {volunteer.Filter{Block: "sat_morning", Role: "check_in", Status: "pending"}, []string{"bo"}},
		"none":      {volunteer.Filter{}, []string{"ada", "bo", "cy", "di"}},
	} {
		only(t, name, names(c.f, people), c.want...)
	}

	// Coverage ignores the filters, and counts only people who could still come:
	// Cy was declined and Di withdrew.
	var rows []volunteer.Row
	for _, r := range people {
		rows = append(rows, r)
	}
	c := volunteer.CoverageOf(rows)
	if fmt.Sprint(c.ByStatus) != "map[approved:1 declined:1 pending:1 withdrawn:1]" {
		t.Errorf("by status %v", c.ByStatus)
	}
	for name, got := range map[string]struct {
		got  *volunteer.Count
		want volunteer.Count
	}{
		"sat_morning": {c.Blocks["sat_morning"], volunteer.Count{Approved: 1, Pending: 1}},
		"fri_setup":   {c.Blocks["fri_setup"], volunteer.Count{Approved: 1}},
		"sun_closing": {c.Blocks["sun_closing"], volunteer.Count{}},
		"check_in":    {c.Roles["check_in"], volunteer.Count{Approved: 1, Pending: 1}},
		"photography": {c.Roles["photography"], volunteer.Count{Pending: 1}},
		"meals":       {c.Roles["meals"], volunteer.Count{}},
	} {
		if *got.got != got.want {
			t.Errorf("%s: %+v, want %+v", name, *got.got, got.want)
		}
	}
}

func TestTheRosterFiltersByTypeAndCountsCoverageForTheVenueAndForMentoringApart(t *testing.T) {
	people := map[string]volunteer.Row{
		"venue": row("pending", inPerson(func(a *volunteer.Answers) { a.Roles, a.Availability = []string{"check_in"}, []string{"sat_morning"} })),
		"mentor": row("approved", online(func(a *volunteer.Answers) {
			a.Topics, a.TopicOther, a.OnlineAvailability = []string{"python", "other"}, "Rust", []string{"o_sat_evening"}
		})),
		"mentor2": row("pending", online(func(a *volunteer.Answers) {
			a.Topics, a.OnlineAvailability = []string{"python", "data_viz"}, []string{"o_fri_evening", "o_sat_evening"}
		})),
		"both": row("approved", both(func(a *volunteer.Answers) {
			a.Roles, a.Availability, a.Topics, a.OnlineAvailability = []string{"check_in", "help_desk"}, []string{"sat_morning"}, []string{"python"}, []string{"o_sat_evening"}
		})),
		"gone": row("withdrawn", online()),
	}
	for name, c := range map[string]struct {
		f    volunteer.Filter
		want []string
	}{
		// By how they want to help: the column.
		"in person": {volunteer.Filter{Mode: "in_person"}, []string{"venue"}},
		"online":    {volunteer.Filter{Mode: "online"}, []string{"gone", "mentor", "mentor2"}},
		"both":      {volunteer.Filter{Mode: "both"}, []string{"both"}},
		// A role or block is a venue answer: a mentor is never in them, and someone
		// who chose both is.
		"role":  {volunteer.Filter{Role: "check_in"}, []string{"both", "venue"}},
		"block": {volunteer.Filter{Block: "sat_morning"}, []string{"both", "venue"}},
		// A topic or online hour is a mentoring answer, and the both-person is in it.
		"topic":       {volunteer.Filter{Topic: "python"}, []string{"both", "gone", "mentor", "mentor2"}},
		"rare topic":  {volunteer.Filter{Topic: "data_viz"}, []string{"mentor2"}},
		"online hour": {volunteer.Filter{OnlineBlock: "o_sat_evening"}, []string{"both", "gone", "mentor", "mentor2"}},
		"mode+status": {volunteer.Filter{Mode: "online", Status: "pending"}, []string{"mentor2"}},
	} {
		only(t, name, names(c.f, people), c.want...)
	}

	var rows []volunteer.Row
	for _, r := range people {
		rows = append(rows, r)
	}
	c := volunteer.CoverageOf(rows)
	for name, got := range map[string]struct {
		got  *volunteer.Count
		want volunteer.Count
	}{
		// Chosen ways of helping, among those who could still come.
		"in_person": {c.ByMode["in_person"], volunteer.Count{Pending: 1}},
		"online":    {c.ByMode["online"], volunteer.Count{Approved: 1, Pending: 1}},
		"both":      {c.ByMode["both"], volunteer.Count{Approved: 1}},
		// The venue half: venue and both.
		"sat_morning": {c.Blocks["sat_morning"], volunteer.Count{Approved: 1, Pending: 1}},
		"check_in":    {c.Roles["check_in"], volunteer.Count{Approved: 1, Pending: 1}},
		"help_desk":   {c.Roles["help_desk"], volunteer.Count{Approved: 1}},
		// The mentoring half: mentors and both, never the venue-only volunteer, and
		// never the one who withdrew.
		"o_sat_evening": {c.OnlineBlocks["o_sat_evening"], volunteer.Count{Approved: 2, Pending: 1}},
		"o_fri_evening": {c.OnlineBlocks["o_fri_evening"], volunteer.Count{Pending: 1}},
		"python":        {c.Topics["python"], volunteer.Count{Approved: 2, Pending: 1}},
		"other":         {c.Topics["other"], volunteer.Count{Approved: 1}},
		"data_viz":      {c.Topics["data_viz"], volunteer.Count{Pending: 1}},
		"pitching":      {c.Topics["pitching"], volunteer.Count{}},
	} {
		if *got.got != got.want {
			t.Errorf("%s: %+v, want %+v", name, *got.got, got.want)
		}
	}
}

const (
	hour = time.Hour
	day  = 24 * hour
)

type editionOpts struct {
	status     string
	start, end time.Time
	private    bool
}

// newEdition is a hackathon that starts in 30 days by default, so it is inside its window.
func newEdition(t *testing.T, pool *pgxpool.Pool, tag string, mod ...func(*editionOpts)) string {
	t.Helper()
	o := editionOpts{status: "open", start: time.Now().Add(30 * day), end: time.Now().Add(32 * day)}
	for _, m := range mod {
		m(&o)
	}
	var id string
	err := pool.QueryRow(context.Background(), `INSERT INTO hackathon (name, start_date, end_date, status, is_public) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		"Hacklytics VOL "+tag, o.start, o.end, o.status, !o.private).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestApprovedEditionsIsOnlyAnApprovedApplicationAtThatEdition(t *testing.T) {
	pool, _ := testdb.New(t)
	ctx := context.Background()
	q := dbq.New(pool)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	h, other := newEdition(t, pool, "helper"), newEdition(t, pool, "helper-other")
	exec(`INSERT INTO "user" (id, email) VALUES ('helper', 'helper@example.test')`)
	is := func(id string) bool {
		editions, err := volunteer.ApprovedEditions(ctx, q, "helper", id)
		if err != nil {
			t.Fatal(err)
		}
		return len(editions) > 0
	}
	if is(h) {
		t.Error("approved with no application")
	}
	exec(`INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers) VALUES ('helper', $1, 'pending', 'in_person', '{}')`, h)
	if is(h) {
		t.Error("approved while pending")
	}
	exec(`UPDATE hackathon_volunteer_application SET status = 'approved' WHERE user_id = 'helper'`)
	if !is(h) || is(other) {
		t.Errorf("approved at its edition %v, at another %v", is(h), is(other))
	}
	all, err := volunteer.ApprovedEditions(ctx, q, "helper", "")
	if err != nil || !slices.Equal(all, []string{h}) {
		t.Errorf("%v, %v", all, err)
	}
}

func refusal(t *testing.T, err error, want *volunteer.Refusal) {
	t.Helper()
	var got *volunteer.Refusal
	if want == nil {
		if err != nil {
			t.Errorf("got %v, want nil", err)
		}
		return
	}
	if !errors.As(err, &got) || got != want {
		t.Errorf("got %v, want %q", err, want.Message)
	}
}

func TestTheEditionTakesApplicationsWhileAnnouncedOrOpenAndBeforeTheEventStarts(t *testing.T) {
	pool, _ := testdb.New(t)
	q := dbq.New(pool)
	for _, status := range []string{"announced", "open"} {
		h := newEdition(t, pool, "window-"+status, func(o *editionOpts) { o.status = status })
		refusal(t, volunteer.AssertTakingApplications(t.Context(), q, h, time.Now()), nil)
	}
}

func TestAClosedEditionRefusesNewApplicationsButStillAllowsCorrections(t *testing.T) {
	pool, _ := testdb.New(t)
	q := dbq.New(pool)
	h := newEdition(t, pool, "closed", func(o *editionOpts) { o.status = "closed" })
	refusal(t, volunteer.AssertTakingApplications(t.Context(), q, h, time.Now()), volunteer.ErrClosed)
	// The page asks the same question before it shows a form.
	e, err := volunteer.LoadEdition(t.Context(), q, h)
	if err != nil || e.TakesNewApplications(time.Now()) || !e.AllowsEdits(time.Now()) {
		t.Errorf("%+v, %v", e, err)
	}
}

func TestOnceTheEventHasStartedNewApplicationsAreRefused(t *testing.T) {
	pool, _ := testdb.New(t)
	q := dbq.New(pool)
	h := newEdition(t, pool, "started", func(o *editionOpts) { o.start, o.end = time.Now().Add(-hour), time.Now().Add(day) })
	refusal(t, volunteer.AssertTakingApplications(t.Context(), q, h, time.Now()), volunteer.ErrClosed)
	if volunteer.ErrClosed.Message != "Volunteer applications for this hackathon are closed." || volunteer.ErrClosed.Missing {
		t.Errorf("%+v", volunteer.ErrClosed)
	}
}

func TestADraftAPrivateOrAMissingEditionIsNotKnown(t *testing.T) {
	pool, _ := testdb.New(t)
	q := dbq.New(pool)
	draft := newEdition(t, pool, "draft", func(o *editionOpts) { o.status = "draft" })
	hidden := newEdition(t, pool, "hidden", func(o *editionOpts) { o.private = true })
	for _, id := range []string{draft, hidden, "00000000-0000-4000-8000-000000000000"} {
		refusal(t, volunteer.AssertTakingApplications(t.Context(), q, id, time.Now()), volunteer.ErrNotTaking)
	}
	if !volunteer.ErrNotTaking.Missing || volunteer.ErrNotTaking.Message != "That hackathon is not taking volunteer applications." {
		t.Errorf("%+v", volunteer.ErrNotTaking)
	}
}

func TestAPendingApplicationCanBeCorrectedUntilTheEditionEnds(t *testing.T) {
	pool, _ := testdb.New(t)
	q := dbq.New(pool)
	h := newEdition(t, pool, "late-edit")
	refusal(t, volunteer.AssertEditionNotOver(t.Context(), q, h, time.Now()), nil)

	// Registration closes and the event starts: edits still land.
	if _, err := pool.Exec(t.Context(), `UPDATE hackathon SET status = 'in_progress', start_date = $2, end_date = $3 WHERE id = $1`, h, time.Now().Add(-day), time.Now().Add(day)); err != nil {
		t.Fatal(err)
	}
	refusal(t, volunteer.AssertEditionNotOver(t.Context(), q, h, time.Now()), nil)

	if _, err := pool.Exec(t.Context(), `UPDATE hackathon SET status = 'completed', end_date = $2 WHERE id = $1`, h, time.Now().Add(-hour)); err != nil {
		t.Fatal(err)
	}
	refusal(t, volunteer.AssertEditionNotOver(t.Context(), q, h, time.Now()), volunteer.ErrOver)
	if volunteer.ErrOver.Message != "This hackathon is over, so applications can't be edited." {
		t.Error(volunteer.ErrOver.Message)
	}
	refusal(t, volunteer.AssertEditionNotOver(t.Context(), q, "00000000-0000-4000-8000-000000000000", time.Now()), volunteer.ErrOver)
}
