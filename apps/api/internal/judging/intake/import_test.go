// ports: packages/api/src/services/judging/import.test.ts
package intake

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
)

func TestPlanImport(t *testing.T) {
	t.Parallel()
	quiet := ImportFacts{}
	const name = "Hacklytics 2027"
	refusalOf := func(mode string, facts ImportFacts, typed *string) *connect.Error {
		t.Helper()
		_, err := PlanImport(mode, facts, typed, name)
		ce := refusal(err)
		if ce == nil {
			t.Fatalf("PlanImport(%s, %+v, %v) = %v, want a refusal", mode, facts, typed, err)
		}
		return ce
	}

	t.Run("automatic replaces while nothing depends on the project list", func(t *testing.T) {
		got, err := PlanImport(ModeAutomatic, quiet, nil, name)
		if err != nil || got != (ImportPlan{Replace: true}) {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	for why, facts := range map[string]ImportFacts{
		"a room link locked the list": {InventoryLocked: true},
		"hackers have claimed":        {ClaimsStarted: true},
		"judges have scored":          {HasEvaluations: true},
		"a schedule is saved":         {ScheduleSaved: true},
	} {
		t.Run("automatic only adds once "+why, func(t *testing.T) {
			got, err := PlanImport(ModeAutomatic, facts, nil, name)
			if err != nil || got != (ImportPlan{}) {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	}

	t.Run("replace replaces an unlocked list without asking for the name", func(t *testing.T) {
		got, err := PlanImport(ModeReplace, quiet, nil, name)
		if err != nil || got != (ImportPlan{Replace: true}) {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	t.Run("replace needs the typed name once room links are out, then signs guests out", func(t *testing.T) {
		locked := ImportFacts{InventoryLocked: true}
		if ce := refusalOf(ModeReplace, locked, nil); ce.Code() != connect.CodeInvalidArgument {
			t.Errorf("code = %v, want InvalidArgument", ce.Code())
		}
		if ce := refusalOf(ModeReplace, locked, ptr("hacklytics 2027")); !strings.Contains(ce.Message(), "Type the hackathon name, Hacklytics 2027") {
			t.Errorf("message = %q", ce.Message())
		}
		got, err := PlanImport(ModeReplace, locked, ptr(" Hacklytics 2027 "), name)
		if err != nil || got != (ImportPlan{Replace: true, RevokeAccess: true}) {
			t.Errorf("got %+v, %v", got, err)
		}
	})
	for _, c := range []struct {
		why     string
		facts   ImportFacts
		message string
	}{
		{"claims", ImportFacts{ClaimsStarted: true}, "claiming"},
		{"a saved schedule", ImportFacts{ScheduleSaved: true}, "schedule is saved"},
		{"evaluations", ImportFacts{HasEvaluations: true}, "scored"},
	} {
		t.Run("replace is refused after "+c.why+", even with the name typed", func(t *testing.T) {
			facts := c.facts
			facts.InventoryLocked = true
			ce := refusalOf(ModeReplace, facts, ptr(name))
			if ce.Code() != connect.CodeFailedPrecondition || !strings.Contains(ce.Message(), c.message) {
				t.Errorf("got %v %q", ce.Code(), ce.Message())
			}
		})
	}
}

func TestPortalLabels(t *testing.T) {
	t.Parallel()
	t.Run("joins tracks, challenges and CreateX, without NONE or repeats", func(t *testing.T) {
		got := PortalLabels(PortalProject{
			Tracks: []string{"Healthcare", "NONE", " Finance "}, Challenges: []string{"MLH_MONGODB", "healthcare", ""}, IsCreateX: ptr(true),
		})
		if want := []string{"CreateX", "Finance", "Healthcare", "MLH_MONGODB"}; !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	t.Run("is empty for a project that opted into nothing", func(t *testing.T) {
		if got := PortalLabels(PortalProject{Challenges: []string{"none"}, IsCreateX: ptr(false)}); len(got) != 0 {
			t.Errorf("got %q", got)
		}
	})
}

func TestFileTag(t *testing.T) {
	t.Parallel()
	csv := "Project Title,Submitter Email\nTidewater,priya@gatech.edu\n"
	tag := FileTag(csv)
	if !regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(tag) {
		t.Errorf("tag = %q", tag)
	}
	if again := FileTag(csv); again != tag || FileTag(csv+" ") == tag {
		t.Error("the tag is not stable, or does not follow the contents")
	}
}

// The DB tests below have no TypeScript counterpart: importDevpost and
// promoteSubmissions ran only against a live database there.

func importOf(h, csv, mode string, typed *string) ImportInput {
	return ImportInput{HackathonID: h, CSV: csv, Mode: mode, Confirmation: typed, UserID: "organiser"}
}

func TestImportDevpostTheFixture(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.user("organiser")
	h := w.hackathon()
	csv, err := os.ReadFile("testdata/devpost_fixture.csv")
	if err != nil {
		t.Fatal(err)
	}

	got, err := ImportDevpost(t.Context(), w.pool, importOf(h, string(csv), ModeAutomatic, nil), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "replace" || got.Imported != len(golden.Export.Projects) || got.Skipped != 0 || got.Removed != 0 ||
		got.CollapsedRows != golden.Export.CollapsedRows || got.Drafts != golden.Export.Drafts || len(got.Rejected) != len(golden.Export.Rejected) ||
		got.FileTag != FileTag(string(csv)) || got.Bytes != len(csv) {
		t.Errorf("result = %+v", got)
	}

	// The same entries, with the same members, as the TypeScript read.
	for _, p := range golden.Export.Projects {
		var title string
		var participants int
		var demo []string
		err := w.pool.QueryRow(t.Context(), `SELECT title, participant_count, demo_links FROM judging_entry WHERE hackathon_id = $1 AND submission_url = $2`, h, p.SubmissionURL).Scan(&title, &participants, &demo)
		if err != nil {
			t.Fatalf("%s: %v", p.SubmissionURL, err)
		}
		if title != p.Title || participants != p.ParticipantCount || !slices.Equal(demo, p.DemoLinks) {
			t.Errorf("%s: stored %q, %d, %q; TypeScript read %q, %d, %q", p.SubmissionURL, title, participants, demo, p.Title, p.ParticipantCount, p.DemoLinks)
		}
		var members []string
		for _, m := range p.Members {
			members = append(members, m.Name+" <"+m.Email+">")
		}
		stored := w.strings(`SELECT m.name || ' <' || m.email || '>' FROM judging_entry_member m JOIN judging_entry e ON e.id = m.entry_id
			WHERE e.hackathon_id = $1 AND e.submission_url = $2 ORDER BY m.display_order`, h, p.SubmissionURL)
		if !slices.Equal(stored, members) {
			t.Errorf("%s: members %q, want %q", p.SubmissionURL, stored, members)
		}
	}

	// The challenges: the two starter groups and one per prize label, MLH ones filed under the MLH group.
	if n, want := w.count(`SELECT count(*) FROM judging_challenge WHERE hackathon_id = $1`, h), 2+len(golden.Export.Labels); n != want {
		t.Errorf("%d challenges, want %d", n, want)
	}
	under := w.strings(`SELECT c.label FROM judging_challenge c JOIN judging_challenge g ON g.id = c.parent_id
		WHERE c.hackathon_id = $1 AND g.label = 'MLH Challenges' ORDER BY c.label`, h)
	wantUnder := []string{"[MLH] Best Use of Gemini API", "[MLH] Best Use of MongoDB Atlas", "MLH: Best Domain Name"}
	slices.Sort(under)
	slices.Sort(wantUnder)
	if !slices.Equal(under, wantUnder) {
		t.Errorf("under the MLH group: %q, want %q", under, wantUnder)
	}
	// Every project is in General.
	if n := w.count(`SELECT count(*) FROM judging_entry_challenge ec JOIN judging_challenge c ON c.id = ec.challenge_id WHERE ec.hackathon_id = $1 AND c.label = 'General' AND NOT ec.is_opt_in`, h); n != got.Imported {
		t.Errorf("%d projects in General, want %d", n, got.Imported)
	}

	// While nothing depends on the list an import replaces it, so the same file again
	// leaves the same projects.
	again, err := ImportDevpost(t.Context(), w.pool, importOf(h, string(csv), ModeAutomatic, nil), time.Now())
	if err != nil || again.Mode != "replace" || again.Imported != got.Imported || again.Removed != got.Imported {
		t.Errorf("second import = %+v, %v", again, err)
	}
	// Once a room link locks the list it only adds, and a project it knows is skipped.
	w.exec(`UPDATE judging_config SET inventory_locked_at = now() WHERE hackathon_id = $1`, h)
	third, err := ImportDevpost(t.Context(), w.pool, importOf(h, string(csv), ModeAutomatic, nil), time.Now())
	if err != nil || third.Mode != "add" || third.Imported != 0 || third.Skipped != got.Imported {
		t.Errorf("third import = %+v, %v", third, err)
	}
}

const smallExport = "Project Title,Submission Url,Project Status,Project Created At,Project Submitted At,Submitter First Name,Submitter Last Name,Submitter Email,Additional Team Member Count,Opt-In Prize\n" +
	"Tidewater,https://devpost.com/software/tidewater,Submitted,2027-02-07 20:15:00,2027-02-08 09:41:07,Priya,Raman,priya@gatech.edu,0,Best Use of Snowflake\n"

func TestImportDevpostRefusals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.user("organiser")
	h := w.hackathon()

	t.Run("a file over 10 MB", func(t *testing.T) {
		_, err := ImportDevpost(t.Context(), w.pool, importOf(h, strings.Repeat("x", DevpostMaxBytes+1), ModeAutomatic, nil), time.Now())
		ce := refusal(err)
		if ce == nil || ce.Code() != connect.CodeResourceExhausted || !strings.HasPrefix(ce.Message(), "That file is 10.0 MB; the limit is 10 MB.") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a file that is not an export", func(t *testing.T) {
		_, err := ImportDevpost(t.Context(), w.pool, importOf(h, "a,b\n1,2\n", ModeAutomatic, nil), time.Now())
		ce := refusal(err)
		if ce == nil || ce.Code() != connect.CodeInvalidArgument || !strings.Contains(ce.Message(), "not a Devpost submissions export") {
			t.Errorf("err = %v", err)
		}
		if n := w.count(`SELECT count(*) FROM judging_config`); n != 0 {
			t.Errorf("a bad file touched the edition's config")
		}
	})
	t.Run("an edition that does not exist", func(t *testing.T) {
		_, err := ImportDevpost(t.Context(), w.pool, importOf("00000000-0000-4000-8000-000000000000", smallExport, ModeAutomatic, nil), time.Now())
		if ce := refusal(err); ce == nil || ce.Code() != connect.CodeNotFound {
			t.Errorf("err = %v", err)
		}
	})
}

func TestImportDevpostModes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.user("organiser")
	h := w.hackathon()
	if _, err := ImportDevpost(t.Context(), w.pool, importOf(h, smallExport, ModeAutomatic, nil), time.Now()); err != nil {
		t.Fatal(err)
	}
	snow := w.id(`SELECT id FROM judging_challenge WHERE hackathon_id = $1 AND label = 'Best Use of Snowflake'`, h)
	room := w.room(h, snow, "Table 1")

	t.Run("replacing is refused when it would orphan a room", func(t *testing.T) {
		other := strings.Replace(smallExport, "Best Use of Snowflake", "Best Overall", 1)
		_, err := ImportDevpost(t.Context(), w.pool, importOf(h, other, ModeReplace, nil), time.Now())
		ce := refusal(err)
		if ce == nil || ce.Code() != connect.CodeFailedPrecondition || !strings.HasPrefix(ce.Message(), "Table 1 judges Best Use of Snowflake, which this file does not have.") {
			t.Fatalf("err = %v", err)
		}
		if n := w.count(`SELECT count(*) FROM judging_entry WHERE hackathon_id = $1`, h); n != 1 {
			t.Errorf("a refused import changed the projects: %d", n)
		}
	})

	t.Run("a room link locks the list: automatic only adds, replace asks for the name and signs guests out", func(t *testing.T) {
		w.exec(`UPDATE judging_config SET inventory_locked_at = now() WHERE hackathon_id = $1`, h)
		link := w.id(`INSERT INTO judging_room_link (hackathon_id, room_id) VALUES ($1, $2) RETURNING id`, h, room)
		more := smallExport + "Second,https://devpost.com/software/second,Submitted,,,Jo,Lee,jo@gatech.edu,0,Best Use of Snowflake\n"

		added, err := ImportDevpost(t.Context(), w.pool, importOf(h, more, ModeAutomatic, nil), time.Now())
		if err != nil || added.Mode != "add" || added.Imported != 1 || added.Skipped != 1 || added.Removed != 0 {
			t.Fatalf("automatic = %+v, %v", added, err)
		}

		_, err = ImportDevpost(t.Context(), w.pool, importOf(h, more, ModeReplace, nil), time.Now())
		if ce := refusal(err); ce == nil || ce.Code() != connect.CodeInvalidArgument {
			t.Fatalf("replace without the name: err = %v", err)
		}

		name := w.strings(`SELECT name FROM hackathon WHERE id = $1`, h)[0]
		replaced, err := ImportDevpost(t.Context(), w.pool, importOf(h, more, ModeReplace, &name), time.Now())
		if err != nil || replaced.Mode != "replace" || replaced.Removed != 2 || replaced.Imported != 2 || replaced.LinksRevoked != 1 {
			t.Fatalf("replace = %+v, %v", replaced, err)
		}
		if n := w.count(`SELECT count(*) FROM judging_room_link WHERE id = $1 AND revoked_at IS NOT NULL`, link); n != 1 {
			t.Error("the room link was not retired")
		}
	})
}

func TestPromoteSubmissions(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, id := range []string{"ada", "bo", "cy", "di"} {
		w.user(id)
	}
	h := w.hackathon()
	team := w.id(`INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, 'Team One', 'ada') RETURNING id`, h)
	participant := func(user, first, last string, teamID *string) string {
		return w.id(`INSERT INTO hackathon_participant (hackathon_id, user_id, first_name, last_name, school, team_id) VALUES ($1, $2, $3, $4, 'Georgia Tech', $5) RETURNING id`, h, user, first, last, teamID)
	}
	ada := participant("ada", "Ada", "Zed", &team)
	participant("bo", "Bo", "Abel", &team)
	cy := participant("cy", "Cy", "Cole", nil)
	di := participant("di", "Di", "Dunn", nil)
	project := func(name, status string, teamID, by *string, extra string) string {
		return w.id(`INSERT INTO hackathon_project (hackathon_id, team_id, submitted_by_id, name, description, status, tracks, challenges, technologies, github_url, demo_url, submitted_at)
			VALUES ($1, $2, $3, $4, 'About', $5, $6, '{}', '{go}', 'https://github.com/t/a', $7, now()) RETURNING id`,
			h, teamID, by, name, status, []string{"Healthcare", "NONE"}, extra)
	}
	// Bo already claimed a place on a Devpost project, so the team's entry lists Bo unlinked.
	w.member(h, w.entry(h, "Claimed"), "bo@example.test", ptr("bo"))
	project("Team Project", "submitted", &team, &ada, "https://demo.example/#x")
	project("Solo Project", "judging", nil, &cy, "")
	project("A Draft", "draft", nil, &di, "")

	got, err := PromoteSubmissions(t.Context(), w.pool, h, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got != (PromoteResult{Promoted: 2, UnlinkedMembers: 1, NewChallenges: 1}) {
		t.Errorf("result = %+v", got)
	}

	// The team's roster is the submitter first, then the rest by last name.
	members := w.strings(`SELECT m.name || ' ' || coalesce(m.user_id, '-') FROM judging_entry_member m JOIN judging_entry e ON e.id = m.entry_id
		WHERE e.title = 'Team Project' ORDER BY m.display_order`)
	if want := []string{"Ada Zed ada", "Bo Abel -"}; !slices.Equal(members, want) {
		t.Errorf("team members = %q, want %q", members, want)
	}
	if links := w.strings(`SELECT demo_links[1] FROM judging_entry WHERE title = 'Team Project'`); !slices.Equal(links, []string{"https://demo.example/"}) {
		t.Errorf("demo link = %q", links)
	}
	if n := w.count(`SELECT count(*) FROM judging_entry_challenge ec JOIN judging_challenge c ON c.id = ec.challenge_id WHERE c.label = 'Healthcare' AND ec.is_opt_in`); n != 2 {
		t.Errorf("%d opt-ins into Healthcare, want 2", n)
	}

	// Again: nothing new, and a removed project stays removed.
	w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE title = 'Solo Project'`)
	again, err := PromoteSubmissions(t.Context(), w.pool, h, time.Now())
	if err != nil || again != (PromoteResult{AlreadyPromoted: 2}) {
		t.Errorf("second run = %+v, %v", again, err)
	}
}

// largeExport is an export of n projects, three rows each, close to the 10 MB limit.
func largeExport(n int) string {
	var b strings.Builder
	b.WriteString("Project Title,Submission Url,Project Status,Project Created At,Project Submitted At,Submitter First Name,Submitter Last Name,Submitter Email,Additional Team Member Count,Team Member 1 First Name,Team Member 1 Last Name,Team Member 1 Email,Opt-In Prize,About The Project\n")
	about := `"` + strings.Repeat("A long description of the project. ", 57) + `"`
	for i := range n {
		for _, prize := range []string{"Best Overall", "Best Use of Snowflake", "[MLH] Best Use of Gemini API"} {
			b.WriteString(strings.Join([]string{
				"Project " + strconv.Itoa(i), "https://devpost.com/software/project-" + strconv.Itoa(i), "Submitted", "2027-02-07 20:15:00", "2027-02-08 09:41:07",
				"Ada", "Lovelace", "ada" + strconv.Itoa(i) + "@gatech.edu", "1", "Bo", "Abel", "bo" + strconv.Itoa(i) + "@gatech.edu", prize, about,
			}, ",") + "\r\n")
		}
	}
	return b.String()
}

// cpuTime is the CPU this process has used. A wall clock on a shared machine measures
// the machine's load as much as the import's cost.
func cpuTime(t *testing.T) time.Duration {
	t.Helper()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		t.Fatal(err)
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

// The largest export an import accepts goes in inside the 2 s budget: 2 s of this
// process's CPU, and a wall clock only guarded against a blowup.
func TestImportOfTheLargestExportIsFast(t *testing.T) {
	w := newWorld(t)
	w.user("organiser")
	h := w.hackathon()
	csv := largeExport(1450)
	if len(csv) < 9*1024*1024 || len(csv) > DevpostMaxBytes {
		t.Fatalf("the export is %d bytes", len(csv))
	}

	cpu, start := cpuTime(t), time.Now()
	got, err := ImportDevpost(t.Context(), w.pool, importOf(h, csv, ModeAutomatic, nil), time.Now())
	wall, cpu := time.Since(start), cpuTime(t)-cpu
	if err != nil || got.Imported != 1450 || got.CollapsedRows != 2900 {
		t.Fatalf("result = %+v, %v", got, err)
	}
	t.Logf("imported %d projects of a %.1f MB export in %v wall, %v CPU", got.Imported, float64(len(csv))/1024/1024, wall, cpu)
	// The race detector slows a run several times over; the budget is for a real one.
	if cpu > 2*time.Second && !raceEnabled {
		t.Errorf("the import used %v of CPU, want under 2s", cpu)
	}
	if wall > 30*time.Second {
		t.Errorf("the import took %v", wall)
	}
}
