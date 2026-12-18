// ports: packages/api/src/services/judging/devpost.test.ts
package intake

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseCSV(t *testing.T) {
	t.Parallel()
	read := func(text string) [][]string {
		t.Helper()
		rows, err := parseCSV(text)
		if err != nil {
			t.Fatalf("parseCSV(%q): %v", text, err)
		}
		return rows
	}
	for _, c := range []struct {
		name, text string
		want       [][]string
	}{
		{"splits plain rows and cells", "a,b,c\n1,2,3\n", [][]string{{"a", "b", "c"}, {"1", "2", "3"}}},
		{"keeps commas, doubled quotes and line breaks inside quoted cells",
			"title,about\n\"Tidewater, v2\",\"We said \"\"ship it\"\"\r\nand did\"\n",
			[][]string{{"title", "about"}, {"Tidewater, v2", "We said \"ship it\"\r\nand did"}}},
		{"reads CRLF, LF and bare CR line endings alike", "a,b\r\n1,2\r3,4\n5,6",
			[][]string{{"a", "b"}, {"1", "2"}, {"3", "4"}, {"5", "6"}}},
		{"drops blank lines and rows of bare commas", "a,b\n\n1,2\r\n,,\n\r\n\n", [][]string{{"a", "b"}, {"1", "2"}}},
		{"keeps an empty last cell and a final row with no newline", "a,b\n1,", [][]string{{"a", "b"}, {"1", ""}}},
		{"reads an empty quoted cell as empty", "a,\"\",c\n", [][]string{{"a", "", "c"}}},
		{"keeps a stray quote in the middle of an unquoted cell", "a,6\" monitor\n", [][]string{{"a", "6\" monitor"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := read(c.text); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}

	t.Run("drops a byte-order mark", func(t *testing.T) {
		if got := read("\xef\xbb\xbfProject Title,Submission Url\n"); got[0][0] != "Project Title" {
			t.Errorf("header = %q", got[0])
		}
	})
	t.Run("refuses a quote that is never closed", func(t *testing.T) {
		_, err := parseCSV("a,b\n\"open,2\n3,4\n")
		if fileErr := new(FileError); !errors.As(err, &fileErr) {
			t.Errorf("err = %v, want a FileError", err)
		}
	})
}

func TestHelpers(t *testing.T) {
	t.Parallel()
	t.Run("HTTPURL keeps http and https only, without the fragment", func(t *testing.T) {
		for in, want := range map[string]string{
			" https://tidewater.vercel.app/#demo ": "https://tidewater.vercel.app/",
			"http://example.org/a?b=1":             "http://example.org/a?b=1",
			"javascript:alert(1)":                  "",
			"ftp://files.example.org/x":            "",
			"github.com/team/repo":                 "",
			"":                                     "",
		} {
			if got, ok := HTTPURL(in); got != want || ok != (want != "") {
				t.Errorf("HTTPURL(%q) = %q, %v; want %q", in, got, ok, want)
			}
		}
	})
	t.Run("SubmissionKey treats a trailing slash and host case as the same URL", func(t *testing.T) {
		a, _ := SubmissionKey("https://Devpost.com/software/tidewater/")
		b, _ := SubmissionKey("https://devpost.com/software/tidewater")
		if a != b || a == "" {
			t.Errorf("keys %q and %q differ", a, b)
		}
		if got, ok := SubmissionKey("devpost.com/software/tidewater"); ok || got != "" {
			t.Errorf("a URL without a scheme has the key %q", got)
		}
	})
	t.Run("splitList splits on semicolons, commas and newlines, once each", func(t *testing.T) {
		if got, want := splitList("python; react,  Snowflake\nreact\r\n"), []string{"python", "react", "Snowflake"}; !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
		if got := splitList(""); len(got) != 0 {
			t.Errorf("got %q for blank, want none", got)
		}
	})
}

func TestParseDevpostDate(t *testing.T) {
	t.Parallel()
	want := time.Date(2027, 2, 8, 14, 3, 22, 0, time.UTC)
	read := func(in string) *time.Time { return ParseDevpostDate(in) }

	t.Run("reads ISO-style and US-style timestamps without a zone as UTC", func(t *testing.T) {
		for _, in := range []string{"2027-02-08 14:03:22", "02/08/2027 14:03:22", "2/8/2027 2:03:22 PM"} {
			if got := read(in); got == nil || !got.Equal(want) {
				t.Errorf("ParseDevpostDate(%q) = %v, want %v", in, got, want)
			}
		}
	})
	t.Run("applies an explicit offset", func(t *testing.T) {
		for _, in := range []string{"2027-02-08 09:03:22 -0500", "2027-02-08T14:03:22Z"} {
			if got := read(in); got == nil || !got.Equal(want) {
				t.Errorf("ParseDevpostDate(%q) = %v, want %v", in, got, want)
			}
		}
	})
	t.Run("handles midnight and noon on a 12-hour clock", func(t *testing.T) {
		for in, want := range map[string]time.Time{
			"02/08/2027 12:00 AM": time.Date(2027, 2, 8, 0, 0, 0, 0, time.UTC),
			"02/08/2027 12:00 PM": time.Date(2027, 2, 8, 12, 0, 0, 0, time.UTC),
		} {
			if got := read(in); got == nil || !got.Equal(want) {
				t.Errorf("ParseDevpostDate(%q) = %v, want %v", in, got, want)
			}
		}
	})
	t.Run("is none for blank or unreadable values", func(t *testing.T) {
		for _, in := range []string{"", "sometime Saturday", "13/40/2027 10:00"} {
			if got := read(in); got != nil {
				t.Errorf("ParseDevpostDate(%q) = %v, want none", in, got)
			}
		}
	})
}

// A Devpost submissions export, written the way Devpost writes it: one row per
// opt-in prize, team members as triples after the count.
var devpostColumns = []string{
	"Project Title", "Submission Url", "Project Status", "Judging Status", "Highest Step Completed", "Project Created At",
	"About The Project", `"Try it out" Links`, "Video Demo Link", "Opt-In Prize", "Built With", "Notes",
	"Team Colleges/Universities", "Submitter Screen Name", "Submitter First Name", "Submitter Last Name", "Submitter Email",
	"Project Submitted At", "Additional Team Member Count",
	"Team Member 1 First Name", "Team Member 1 Last Name", "Team Member 1 Email",
	"Team Member 2 First Name", "Team Member 2 Last Name", "Team Member 2 Email",
	"Team Member 3 First Name", "Team Member 3 Last Name", "Team Member 3 Email",
}

type teammate struct{ first, last, email string }

type fixture struct {
	title, url, status, about, links, video, prize, builtWith, universities string
	first, last, email, createdAt, submittedAt, count                       string
	team                                                                    []teammate
}

func (f fixture) row() []string {
	or := func(v, def string) string {
		if v == "" {
			return def
		}
		return v
	}
	cells := []string{
		f.title, f.url, or(f.status, "Submitted (Gallery/Visible)"), "Pending", "Submit", or(f.createdAt, "2027-02-07 20:15:00"),
		f.about, f.links, f.video, f.prize, f.builtWith, "", f.universities, strings.ToLower(f.first), f.first, f.last, f.email,
		or(f.submittedAt, "2027-02-08 09:41:07"), or(f.count, fmt.Sprint(len(f.team))),
	}
	for _, m := range f.team {
		cells = append(cells, m.first, m.last, m.email)
	}
	return cells
}

func csvQuote(v string) string {
	if strings.ContainsAny(v, "\",\r\n") {
		return `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
	}
	return v
}

func exportOf(columns []string, fixtures ...fixture) string {
	lines := []string{strings.Join(mapStrings(columns, csvQuote), ",")}
	for _, f := range fixtures {
		lines = append(lines, strings.Join(mapStrings(f.row(), csvQuote), ","))
	}
	return "\xef\xbb\xbf" + strings.Join(lines, "\r\n") + "\r\n"
}

func mapStrings(in []string, f func(string) string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = f(s)
	}
	return out
}

func read(t *testing.T, fixtures ...fixture) DevpostExport {
	t.Helper()
	got, err := ReadDevpostExport(exportOf(devpostColumns, fixtures...))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

var (
	tidewater = fixture{
		title: "Tidewater", url: "https://devpost.com/software/tidewater",
		about: "Flood risk from street-level photos.\n\nWe fine-tuned a segmentation model on 4,000 images of Atlanta storm drains.",
		links: "https://tidewater.vercel.app, https://github.com/tidewater-gt/tidewater; javascript:alert(1)",
		video: "https://youtu.be/dQw4w9WgXcQ", prize: "Best Use of Snowflake", builtWith: "python, pytorch, react, snowflake",
		universities: "Georgia Institute of Technology; Emory University", first: "Priya", last: "Raman", email: "Priya.Raman@gatech.edu",
		team: []teammate{{"Marcus", "Hill", "mhill42@gatech.edu"}, {"Ana", "Souza", "ana.souza@emory.edu"}},
	}
	ledgerLens = fixture{
		title: "LedgerLens", url: "https://devpost.com/software/ledgerlens", about: "Explains a 10-K in plain English.",
		prize: "[MLH] Best Use of MongoDB Atlas", builtWith: "next.js;mongodb", first: "Jordan", last: "Lee", email: "jlee@gatech.edu",
	}
	courtVision = fixture{
		title: "Court Vision", url: "https://devpost.com/software/court-vision", about: "Shot charts from broadcast footage.",
		first: "Sam", last: "Okafor", email: "sokafor3@gatech.edu", team: []teammate{{"Lena", "Park", "lpark@gsu.edu"}},
	}
)

func with(f fixture, edit func(*fixture)) fixture {
	edit(&f)
	return f
}

func titles(projects []Project) []string {
	out := make([]string, len(projects))
	for i, p := range projects {
		out[i] = p.Title
	}
	return out
}

func TestReadDevpostExport(t *testing.T) {
	t.Parallel()
	t.Run("reads a clean export into projects", func(t *testing.T) {
		got := read(t, tidewater, ledgerLens, courtVision)
		if len(got.Rejected) != 0 || got.Drafts != 0 || got.CollapsedRows != 0 {
			t.Errorf("rejected %v, drafts %d, collapsed %d; want none", got.Rejected, got.Drafts, got.CollapsedRows)
		}
		if want := []string{"Tidewater", "LedgerLens", "Court Vision"}; !slices.Equal(titles(got.Projects), want) {
			t.Errorf("titles = %q, want %q", titles(got.Projects), want)
		}
		want := Project{
			SubmissionURL: "https://devpost.com/software/tidewater", Title: "Tidewater", Description: tidewater.about,
			DemoLinks:        []string{"https://tidewater.vercel.app/", "https://github.com/tidewater-gt/tidewater"},
			VideoURL:         new("https://youtu.be/dQw4w9WgXcQ"),
			Technologies:     []string{"python", "pytorch", "react", "snowflake"},
			Universities:     []string{"Georgia Institute of Technology", "Emory University"},
			PrizeCategories:  []string{"Best Use of Snowflake"},
			ParticipantCount: 3,
			Members: []Member{
				{"Priya Raman", "priya.raman@gatech.edu", 0}, {"Marcus Hill", "mhill42@gatech.edu", 1}, {"Ana Souza", "ana.souza@emory.edu", 2},
			},
			ProjectCreatedAt: new(time.Date(2027, 2, 7, 20, 15, 0, 0, time.UTC)),
			SubmittedAt:      new(time.Date(2027, 2, 8, 9, 41, 7, 0, time.UTC)),
		}
		if !reflect.DeepEqual(got.Projects[0], want) {
			t.Errorf("first project:\n got %+v\nwant %+v", got.Projects[0], want)
		}
		if len(got.Projects[2].PrizeCategories) != 0 {
			t.Errorf("Court Vision opted into %q", got.Projects[2].PrizeCategories)
		}
		if want := []string{"[MLH] Best Use of MongoDB Atlas", "Best Use of Snowflake"}; !slices.Equal(got.Labels, want) {
			t.Errorf("labels = %q, want %q", got.Labels, want)
		}
	})

	t.Run("folds one row per prize into one project and unions the prizes", func(t *testing.T) {
		got := read(t,
			tidewater,
			with(tidewater, func(f *fixture) { f.url += "/"; f.prize = "Best Sustainability Hack" }),
			with(tidewater, func(f *fixture) { f.prize = "best use of  snowflake" }),
			with(ledgerLens, func(f *fixture) { f.prize = "Best Sustainability Hack" }),
		)
		if got.CollapsedRows != 2 || len(got.Projects) != 2 {
			t.Errorf("collapsed %d rows into %d projects; want 2 into 2", got.CollapsedRows, len(got.Projects))
		}
		want := []string{"Best Sustainability Hack", "Best Use of Snowflake"}
		if !slices.Equal(got.Projects[0].PrizeCategories, want) || !slices.Equal(got.Labels, want) {
			t.Errorf("prizes %q, labels %q; want %q", got.Projects[0].PrizeCategories, got.Labels, want)
		}
	})

	t.Run("counts draft-only projects once and leaves them out", func(t *testing.T) {
		draft := with(courtVision, func(f *fixture) {
			f.title, f.url, f.status = "Half-built", "https://devpost.com/software/half-built", "Draft"
		})
		got := read(t, tidewater, draft,
			with(draft, func(f *fixture) { f.prize = "Best Use of Snowflake" }),
			with(ledgerLens, func(f *fixture) { f.status = "Draft" }),
			ledgerLens,
			with(draft, func(f *fixture) { f.url, f.title = "", "Unnamed draft" }),
		)
		if want := []string{"Tidewater", "LedgerLens"}; !slices.Equal(titles(got.Projects), want) {
			t.Errorf("titles = %q, want %q", titles(got.Projects), want)
		}
		// Half-built and the URL-less draft; LedgerLens was also submitted.
		if got.Drafts != 2 {
			t.Errorf("drafts = %d, want 2", got.Drafts)
		}
	})

	t.Run("rejects submitted rows with a missing or non-web submission URL", func(t *testing.T) {
		got := read(t, tidewater,
			with(ledgerLens, func(f *fixture) { f.url = "" }),
			with(courtVision, func(f *fixture) { f.url = "devpost.com/software/court-vision" }))
		if len(got.Projects) != 1 || len(got.Rejected) != 2 {
			t.Fatalf("%d projects, rejected %v", len(got.Projects), got.Rejected)
		}
		if got.Rejected[0] != (Rejection{"LedgerLens", "It is marked submitted but has no submission URL."}) {
			t.Errorf("first rejection = %+v", got.Rejected[0])
		}
		if r := got.Rejected[1]; r.Project != "Court Vision" || !strings.Contains(r.Reason, "is not an http or https link") {
			t.Errorf("second rejection = %+v", r)
		}
	})

	t.Run("rejects a project whose rows disagree about the team", func(t *testing.T) {
		got := read(t, tidewater,
			with(tidewater, func(f *fixture) {
				f.prize = "Best Sustainability Hack"
				f.team = []teammate{{"Marcus", "Hill", "marcus.hill@gatech.edu"}, tidewater.team[1]}
			}),
			ledgerLens)
		if want := []string{"LedgerLens"}; !slices.Equal(titles(got.Projects), want) {
			t.Errorf("titles = %q, want %q", titles(got.Projects), want)
		}
		if len(got.Rejected) != 1 || got.Rejected[0].Project != "Tidewater" || !strings.Contains(got.Rejected[0].Reason, "lines 2 and 3") {
			t.Errorf("rejected = %+v", got.Rejected)
		}
	})

	t.Run("rejects a project whose rows disagree about the description", func(t *testing.T) {
		got := read(t, ledgerLens,
			with(ledgerLens, func(f *fixture) { f.about, f.prize = "A different pitch.", "Best Fintech" }),
			courtVision)
		if len(got.Rejected) != 1 || got.Rejected[0].Project != "LedgerLens" {
			t.Errorf("rejected = %+v", got.Rejected)
		}
	})

	t.Run("rejects more than three teammates", func(t *testing.T) {
		got := read(t, tidewater, with(ledgerLens, func(f *fixture) { f.count = "4" }))
		want := []Rejection{{"LedgerLens", "It lists 4 teammates besides the submitter; teams are at most 4 people."}}
		if !reflect.DeepEqual(got.Rejected, want) {
			t.Errorf("rejected = %+v, want %+v", got.Rejected, want)
		}
	})

	t.Run("rejects a teammate count that is not a whole number", func(t *testing.T) {
		got := read(t, tidewater, with(ledgerLens, func(f *fixture) { f.count = "two" }))
		if !strings.Contains(got.Rejected[0].Reason, `"two" is not a whole number`) {
			t.Errorf("reason = %q", got.Rejected[0].Reason)
		}
	})

	t.Run("skips blank teammate triples but still counts the seat", func(t *testing.T) {
		got := read(t, with(courtVision, func(f *fixture) {
			f.team = []teammate{{"", "", ""}, {"Lena", "Park", "lpark@gsu.edu"}}
		}))
		p := got.Projects[0]
		if p.ParticipantCount != 3 {
			t.Errorf("participant count = %d, want 3", p.ParticipantCount)
		}
		if want := []Member{{"Sam Okafor", "sokafor3@gatech.edu", 0}, {"Lena Park", "lpark@gsu.edu", 1}}; !reflect.DeepEqual(p.Members, want) {
			t.Errorf("members = %+v, want %+v", p.Members, want)
		}
	})

	t.Run("rejects a teammate with a name but no email, or the reverse", func(t *testing.T) {
		got := read(t,
			with(courtVision, func(f *fixture) { f.team = []teammate{{"Lena", "Park", ""}} }),
			with(ledgerLens, func(f *fixture) { f.team = []teammate{{"", "", "ghost@gsu.edu"}} }),
			tidewater)
		want := []Rejection{
			{"Court Vision", "Teammate 1 has a name but no email."},
			{"LedgerLens", "Teammate 1 has an email but no name."},
		}
		if !reflect.DeepEqual(got.Rejected, want) {
			t.Errorf("rejected = %+v, want %+v", got.Rejected, want)
		}
	})

	t.Run("rejects an address that is not an email", func(t *testing.T) {
		got := read(t, tidewater, with(ledgerLens, func(f *fixture) { f.email = "jlee at gatech" }))
		if !strings.Contains(got.Rejected[0].Reason, "is not an email address") {
			t.Errorf("reason = %q", got.Rejected[0].Reason)
		}
	})

	t.Run("rejects a project with no submitter name", func(t *testing.T) {
		got := read(t, tidewater, with(ledgerLens, func(f *fixture) { f.first, f.last = "", "" }))
		if got.Rejected[0].Reason != "It is missing the submitter's name or email." {
			t.Errorf("reason = %q", got.Rejected[0].Reason)
		}
	})

	t.Run("rejects a title over 255 characters", func(t *testing.T) {
		got := read(t, tidewater, with(ledgerLens, func(f *fixture) { f.title = strings.Repeat("L", 256) }))
		if got.Rejected[0].Reason != "The title is longer than 255 characters." {
			t.Errorf("reason = %q", got.Rejected[0].Reason)
		}
	})

	t.Run("counts characters as JavaScript does, so an emoji is two", func(t *testing.T) {
		fits := read(t, with(ledgerLens, func(f *fixture) { f.title = strings.Repeat("😀", 127) }))
		if len(fits.Projects) != 1 {
			t.Errorf("a title of 254 UTF-16 units was rejected: %+v", fits.Rejected)
		}
		got := read(t, tidewater, with(ledgerLens, func(f *fixture) { f.title = strings.Repeat("😀", 128) }))
		if len(got.Rejected) != 1 || got.Rejected[0].Reason != "The title is longer than 255 characters." {
			t.Errorf("rejected = %+v", got.Rejected)
		}
	})

	t.Run("keeps only web links and drops a video link that is not one", func(t *testing.T) {
		got := read(t, with(ledgerLens, func(f *fixture) {
			f.links = "https://ledgerlens.app\nhttps://ledgerlens.app\ndata:text/html,hi;not a url"
			f.video = "javascript:void(0)"
		}))
		if want := []string{"https://ledgerlens.app/"}; !slices.Equal(got.Projects[0].DemoLinks, want) {
			t.Errorf("demo links = %q, want %q", got.Projects[0].DemoLinks, want)
		}
		if got.Projects[0].VideoURL != nil {
			t.Errorf("video = %q, want none", *got.Projects[0].VideoURL)
		}
	})

	t.Run("keeps a project whose dates cannot be read, without them", func(t *testing.T) {
		got := read(t, with(ledgerLens, func(f *fixture) { f.createdAt, f.submittedAt = " ", "Saturday" }))
		if p := got.Projects[0]; p.ProjectCreatedAt != nil || p.SubmittedAt != nil {
			t.Errorf("dates = %v, %v; want none", p.ProjectCreatedAt, p.SubmittedAt)
		}
	})

	t.Run("accepts the long universities heading and loosely spelled headings", func(t *testing.T) {
		columns := mapStrings(devpostColumns, func(name string) string {
			switch name {
			case "Team Colleges/Universities":
				return "List All Of The Universities Or Schools That Your Team Members Currently Attend."
			case `"Try it out" Links`:
				return "Try it out links"
			case "Project Title":
				return " project title "
			}
			return name
		})
		got, err := ReadDevpostExport(exportOf(columns, tidewater))
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"Georgia Institute of Technology", "Emory University"}; !slices.Equal(got.Projects[0].Universities, want) {
			t.Errorf("universities = %q, want %q", got.Projects[0].Universities, want)
		}
		if len(got.Projects[0].DemoLinks) != 2 {
			t.Errorf("demo links = %q, want 2", got.Projects[0].DemoLinks)
		}
	})

	t.Run("names every missing required column", func(t *testing.T) {
		var columns []string
		for _, name := range devpostColumns {
			if name != "Submitter Email" && name != "Project Status" {
				columns = append(columns, name)
			}
		}
		_, err := ReadDevpostExport(strings.Join(columns, ",") + "\n")
		if err == nil || !strings.Contains(err.Error(), "no Project Status, Submitter Email columns") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("refuses an empty file and a file with headings only", func(t *testing.T) {
		for _, c := range []struct{ text, want string }{
			{"", "empty"}, {"\xef\xbb\xbf\r\n\r\n", "empty"}, {exportOf(devpostColumns), "no projects under them"},
		} {
			_, err := ReadDevpostExport(c.text)
			if fileErr := new(FileError); !errors.As(err, &fileErr) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("ReadDevpostExport(%q) = %v; want a FileError saying %q", c.text, err, c.want)
			}
		}
	})

	t.Run("refuses a file of drafts only", func(t *testing.T) {
		_, err := ReadDevpostExport(exportOf(devpostColumns, with(tidewater, func(f *fixture) { f.status = "Draft" })))
		if err == nil || !strings.Contains(err.Error(), "only drafts") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("refuses a file where every submitted project is rejected", func(t *testing.T) {
		_, err := ReadDevpostExport(exportOf(devpostColumns, with(tidewater, func(f *fixture) { f.count = "5" })))
		if err == nil || !strings.Contains(err.Error(), "first problem: Tidewater: It lists 5 teammates") {
			t.Errorf("err = %v", err)
		}
	})
}

// A file of short lines is the cheapest way to make the parser build rows: a 10 MB
// import is millions of them. The parser refuses past maxDataRows and stops reading
// there, so its memory follows the cap and not the file.
func TestReadDevpostExportRefusesTooManyRows(t *testing.T) {
	header := strings.Join(devpostColumns, ",") + "\n"
	draft := with(tidewater, func(f *fixture) { f.status = "Draft" })
	oneRow := strings.Join(mapStrings(draft.row(), csvQuote), ",") + "\n"

	t.Run("takes exactly the cap", func(t *testing.T) {
		_, err := ReadDevpostExport(header + strings.Repeat(oneRow, maxDataRows))
		if err == nil || !strings.Contains(err.Error(), "only drafts") {
			t.Errorf("err = %v, want the file read as drafts only", err)
		}
	})
	t.Run("refuses one row more", func(t *testing.T) {
		_, err := ReadDevpostExport(header + strings.Repeat(oneRow, maxDataRows+1))
		if fileErr := new(FileError); !errors.As(err, &fileErr) || !strings.Contains(err.Error(), "more than 20000 rows") {
			t.Errorf("err = %v, want a FileError about more than 20000 rows", err)
		}
	})
	t.Run("stops at the cap on a file of short lines", func(t *testing.T) {
		text := header + strings.Repeat("a,b\n", DevpostMaxBytes/4)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := ReadDevpostExport(text)
		runtime.ReadMemStats(&after)

		if fileErr := new(FileError); !errors.As(err, &fileErr) || !strings.Contains(err.Error(), "more than 20000 rows") {
			t.Errorf("err = %v, want a FileError about more than 20000 rows", err)
		}
		if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 16 {
			t.Errorf("reading the file allocated %d MiB, want under 16", got)
		}
	})
}
