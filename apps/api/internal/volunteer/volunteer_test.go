// ports: packages/api/src/.internal-tests/volunteer.db.test.ts (the volunteerAnswers cases and isApprovedVolunteer)
package volunteer_test

import (
	"context"
	"encoding/json"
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

// newEdition is an open, public hackathon that starts in 30 days.
func newEdition(t *testing.T, pool *pgxpool.Pool, tag string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(context.Background(), `INSERT INTO hackathon (name, start_date, end_date, status, is_public) VALUES ($1, $2, $3, 'open', true) RETURNING id`,
		"Hacklytics VOL "+tag, time.Now().AddDate(0, 0, 30), time.Now().AddDate(0, 0, 32)).Scan(&id)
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
