// ports: none, new in the Go backend (the TypeScript desk tests did not cover these; spec is packages/api/src/routers/judging/desk/{deliberation,grading,projects}.ts)
package judgingdesk_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

const (
	shlGhost = "7c1f6d0a-3b52-4e0e-9f0a-5d4c1b2a8e90"

	shlSectionGone   = "That section is gone. Reload your shortlist."
	shlRowGone       = "That project is no longer on your shortlist. Reload it."
	shlListed        = "That project is already in this section."
	shlNotFinished   = "Finish judging this project before you add it to your shortlist."
	shlSectionsMoved = "Your sections changed in another window. Reload, then reorder again."
	shlRowsMoved     = "This section changed in another window. Reload, then reorder again."
	shlNoName        = "Give the section a name."
	shlLongName      = "Keep section names under 80 characters."
	shlMismatch      = "These answers do not match the current rubric. Reload the page to get the latest questions."
	shlStaleDraft    = "Your answers changed in another window. Reload to pick up the latest before you keep going."
	shlStaleSubmit   = "This evaluation changed in another window. Reload to see the latest before you submit."
	shlTimeRanOut    = "Time ran out, so your saved answers were submitted for you. Reload to see them."
	shlNotOpenYet    = "Judging has not opened yet. You can start once organizers open it."
	shlClosed        = "Judging is closed. Your submitted evaluations are read-only."
	shlSessionEnded  = "Your guest judging session has ended. Scan the QR code at your room or table again to keep judging."
)

type shlClient = queryv1connect.JudgingDeskServiceClient

// shlTry calls a method of the desk and gives back its message or its error.
func shlTry[Req, Res any](t *testing.T, call func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req) (*Res, error) {
	t.Helper()
	res, err := call(t.Context(), connect.NewRequest(msg))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// shlRun is shlTry for a call that must succeed.
func shlRun[Req, Res any](t *testing.T, call func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req) *Res {
	t.Helper()
	res, err := shlTry(t, call, msg)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func shlWant[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

// shlNum is a score as text, "none" for an absent one.
func shlNum(p *float64) string {
	if p == nil {
		return "none"
	}
	return strconv.FormatFloat(*p, 'f', -1, 64)
}

// shlInvalid fails the test unless err is an InvalidArgument whose one violation says
// message, which is what the client reads for a request that broke a rule.
func shlInvalid(t *testing.T, err error, message string) {
	t.Helper()
	var got []string
	if ce, ok := errors.AsType[*connect.Error](err); ok {
		for _, d := range ce.Details() {
			if v, derr := d.Value(); derr == nil {
				if vs, ok := v.(*validate.Violations); ok {
					for _, violation := range vs.GetViolations() {
						got = append(got, violation.GetMessage())
					}
				}
			}
		}
	}
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !reflect.DeepEqual(got, []string{message}) {
		t.Errorf("got %v with violations %q, want invalid_argument %q", err, got, message)
	}
}

func shlSay(value string, public bool) *queryv1.JudgingDeskServiceAnswer {
	return &queryv1.JudgingDeskServiceAnswer{Value: value, IsPublic: public}
}

// shlAnswers is each written answer as "value|public", by rubric item.
func shlAnswers(m map[string]*queryv1.JudgingDeskServiceAnswer) map[string]string {
	out := map[string]string{}
	for id, a := range m {
		out[id] = fmt.Sprintf("%s|%t", a.Value, a.IsPublic)
	}
	return out
}

// shlWorld is an edition with General (unscheduled), one rating item, and a member
// judge, ada, who is checked in.
type shlWorld struct {
	*rig
	general, rating string
	ada, adaJudge   string
}

func newShlWorld(t *testing.T) *shlWorld { return shlWorldOn(newRig(t)) }

func shlWorldOn(r *rig) *shlWorld {
	w := &shlWorld{rig: r}
	w.general = r.challenge("General", "unscheduled", true, nil)
	w.rating = r.rubric("rating", "Impact", true, nil, 0)
	w.ada, w.adaJudge = r.checkedInJudge("ada")
	return w
}

// finished is a project in General that the judge has judged, with every rating in.
func (w *shlWorld) finished(judge, title string) string {
	entry := w.entry(title, w.general)
	w.evaluation(judge, entry, w.general, w.rating)
	return entry
}

func (w *shlWorld) section(judge, title string, order int) string {
	return w.id(`INSERT INTO judging_deliberation_section (judge_id, title, display_order) VALUES ($1, $2, $3) RETURNING id`, judge, title, order)
}

func (w *shlWorld) listed(section, entry, note string, order int) string {
	return w.id(`INSERT INTO judging_deliberation_entry (section_id, entry_id, note, display_order) VALUES ($1, $2, $3, $4) RETURNING id`, section, entry, note, order)
}

// sections are the judge's sections as the database holds them, "title|order".
func (w *shlWorld) sections(judge string) []string {
	return append([]string{}, w.ids(`SELECT title || '|' || display_order::text FROM judging_deliberation_section WHERE judge_id = $1 ORDER BY display_order, created_at`, judge)...)
}

// rows are a section's projects as the database holds them, "title|order|note".
func (w *shlWorld) rows(section string) []string {
	return append([]string{}, w.ids(`SELECT e.title || '|' || de.display_order::text || '|' || de.note
		FROM judging_deliberation_entry de JOIN judging_entry e ON e.id = de.entry_id
		WHERE de.section_id = $1 ORDER BY de.display_order, e.title`, section)...)
}

// shlShelf is a shortlist as the desk lists it: each section as "title|order", then
// its projects, indented, as "title|order|note", with withdrawn ones marked.
func shlShelf(items []*queryv1.JudgingDeskServiceSection) []string {
	lines := []string{}
	for _, section := range items {
		lines = append(lines, fmt.Sprintf("%s|%d", section.Title, section.DisplayOrder))
		for _, row := range section.Entries {
			line := fmt.Sprintf("  %s|%d|%s", row.Title, row.DisplayOrder, row.Note)
			if row.Withdrawn {
				line += " (withdrawn)"
			}
			lines = append(lines, line)
		}
	}
	return lines
}

func (w *shlWorld) shelf(t *testing.T, c shlClient) []string {
	t.Helper()
	return shlShelf(shlRun(t, c.DeliberationList, &queryv1.JudgingDeskServiceDeliberationListRequest{HackathonId: w.hack}).Items)
}

func TestShlDeliberationList(t *testing.T) {
	t.Parallel()
	t.Run("is empty for a judge with no sections", func(t *testing.T) {
		w := newShlWorld(t)
		shlWant(t, "shortlist", w.shelf(t, w.as(w.ada)), []string{})
	})

	t.Run("lists sections and their projects by display order", func(t *testing.T) {
		w := newShlWorld(t)
		alpha, beta, gamma := w.entry("Alpha", w.general), w.entry("Beta", w.general), w.entry("Gamma", w.general)
		maybe := w.section(w.adaJudge, "Maybe", 2)
		top := w.section(w.adaJudge, "Top", 0)
		w.section(w.adaJudge, "Later", 1)
		second := w.listed(top, beta, "second", 1)
		first := w.listed(top, alpha, "first", 0)
		w.listed(maybe, gamma, "", 0)

		res := shlRun(t, w.as(w.ada).DeliberationList, &queryv1.JudgingDeskServiceDeliberationListRequest{HackathonId: w.hack})
		shlWant(t, "shortlist", shlShelf(res.Items), []string{"Top|0", "  Alpha|0|first", "  Beta|1|second", "Later|1", "Maybe|2", "  Gamma|0|"})
		e := res.Items[0].Entries
		shlWant(t, "ids", []string{res.Items[0].Id, e[0].Id, e[0].EntryId, e[0].SectionId, e[1].Id}, []string{top, first, alpha, top, second})
	})

	t.Run("lists sections of one display order by when they were made", func(t *testing.T) {
		w := newShlWorld(t)
		w.section(w.adaJudge, "Made later", 0)
		earlier := w.section(w.adaJudge, "Made earlier", 0)
		w.exec(`UPDATE judging_deliberation_section SET created_at = now() - interval '1 hour' WHERE id = $1`, earlier)
		shlWant(t, "shortlist", w.shelf(t, w.as(w.ada)), []string{"Made earlier|0", "Made later|0"})
	})

	t.Run("marks a project withdrawn after it was listed", func(t *testing.T) {
		w := newShlWorld(t)
		alpha, beta := w.entry("Alpha", w.general), w.entry("Beta", w.general)
		top := w.section(w.adaJudge, "Top", 0)
		w.listed(top, alpha, "", 0)
		w.listed(top, beta, "", 1)
		w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, alpha)
		shlWant(t, "shortlist", w.shelf(t, w.as(w.ada)), []string{"Top|0", "  Alpha|0| (withdrawn)", "  Beta|1|"})
	})

	t.Run("never lists another judge's shortlist", func(t *testing.T) {
		w := newShlWorld(t)
		bo, boJudge := w.checkedInJudge("bo")
		alpha := w.entry("Alpha", w.general)
		w.listed(w.section(w.adaJudge, "Mine", 0), alpha, "mine", 0)
		w.listed(w.section(boJudge, "Theirs", 0), alpha, "theirs", 0)
		shlWant(t, "ada", w.shelf(t, w.as(w.ada)), []string{"Mine|0", "  Alpha|0|mine"})
		shlWant(t, "bo", w.shelf(t, w.as(bo)), []string{"Theirs|0", "  Alpha|0|theirs"})
	})
}

// shlTitled is a call that names a section: it adds one, or renames "Old".
type shlTitled struct {
	name    string
	renames bool
	call    func(t *testing.T, w *shlWorld, section, title string) (string, error)
}

var shlTitledCalls = []shlTitled{
	{"AddSection", false, func(t *testing.T, w *shlWorld, _, title string) (string, error) {
		res, err := shlTry(t, w.as(w.ada).DeliberationAddSection, &queryv1.JudgingDeskServiceDeliberationAddSectionRequest{HackathonId: w.hack, Title: title})
		if err != nil {
			return "", err
		}
		return res.Title, nil
	}},
	{"RenameSection", true, func(t *testing.T, w *shlWorld, section, title string) (string, error) {
		res, err := shlTry(t, w.as(w.ada).DeliberationRenameSection, &queryv1.JudgingDeskServiceDeliberationRenameSectionRequest{HackathonId: w.hack, SectionId: section, Title: title})
		if err != nil {
			return "", err
		}
		return res.Title, nil
	}},
}

func TestShlSectionTitles(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, title, stored, refused string }{
		{"is trimmed", "  Top three \n", "Top three", ""},
		{"may be 80 characters", strings.Repeat("a", 80), strings.Repeat("a", 80), ""},
		{"counts in UTF-16 units, so 40 emoji fit", strings.Repeat("😀", 40), strings.Repeat("😀", 40), ""},
		{"may not be blank", "", "", shlNoName},
		{"may not be only white space", "  \n\t", "", shlNoName},
		{"may not be 81 characters", strings.Repeat("a", 81), "", shlLongName},
		{"counts in UTF-16 units, so 41 emoji do not fit", strings.Repeat("😀", 41), "", shlLongName},
		{"is measured after trimming", " " + strings.Repeat("a", 81) + " ", "", shlLongName},
	}
	for _, m := range shlTitledCalls {
		t.Run(m.name, func(t *testing.T) {
			w := newShlWorld(t)
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					w.exec(`DELETE FROM judging_deliberation_section`)
					old := w.section(w.adaJudge, "Old", 0)
					got, err := m.call(t, w, old, tc.title)
					titles := w.ids(`SELECT title FROM judging_deliberation_section WHERE judge_id = $1 ORDER BY display_order`, w.adaJudge)
					if tc.refused != "" {
						shlInvalid(t, err, tc.refused)
						shlWant(t, "titles", titles, []string{"Old"})
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					shlWant(t, "title", got, tc.stored)
					want := []string{"Old", tc.stored}
					if m.renames {
						want = []string{tc.stored}
					}
					shlWant(t, "titles", titles, want)
				})
			}
		})
	}
}

func TestShlDeliberationAddSection(t *testing.T) {
	t.Parallel()
	t.Run("puts each section after the judge's last", func(t *testing.T) {
		w := newShlWorld(t)
		_, boJudge := w.checkedInJudge("bo")
		w.section(boJudge, "Bo's", 40)
		c := w.as(w.ada)
		add := func(title string) {
			shlRun(t, c.DeliberationAddSection, &queryv1.JudgingDeskServiceDeliberationAddSectionRequest{HackathonId: w.hack, Title: title})
		}
		add("Top three")
		add("Maybe")
		w.section(w.adaJudge, "Far", 7)
		add("Last")
		shlWant(t, "sections", w.sections(w.adaJudge), []string{"Top three|0", "Maybe|1", "Far|7", "Last|8"})
	})

	t.Run("answers the id and title of the new section", func(t *testing.T) {
		w := newShlWorld(t)
		res := shlRun(t, w.as(w.ada).DeliberationAddSection, &queryv1.JudgingDeskServiceDeliberationAddSectionRequest{HackathonId: w.hack, Title: " Top "})
		shlWant(t, "response", []string{res.Id, res.Title}, []string{w.id(`SELECT id FROM judging_deliberation_section WHERE judge_id = $1`, w.adaJudge), "Top"})
	})
}

func TestShlDeliberationRenameSection(t *testing.T) {
	t.Parallel()
	w := newShlWorld(t)
	_, boJudge := w.checkedInJudge("bo")
	mine, theirs := w.section(w.adaJudge, "Mine", 0), w.section(boJudge, "Theirs", 0)

	t.Run("renames the judge's section", func(t *testing.T) {
		res := shlRun(t, w.as(w.ada).DeliberationRenameSection, &queryv1.JudgingDeskServiceDeliberationRenameSectionRequest{HackathonId: w.hack, SectionId: mine, Title: " Renamed "})
		shlWant(t, "response", []string{res.Id, res.Title}, []string{mine, "Renamed"})
		shlWant(t, "sections", w.sections(w.adaJudge), []string{"Renamed|0"})
	})

	t.Run("does not know another judge's section or one that is not there", func(t *testing.T) {
		for _, id := range []string{theirs, shlGhost} {
			_, err := shlTry(t, w.as(w.ada).DeliberationRenameSection, &queryv1.JudgingDeskServiceDeliberationRenameSectionRequest{HackathonId: w.hack, SectionId: id, Title: "Mine now"})
			refusal(t, err, connect.CodeNotFound, shlSectionGone)
		}
		shlWant(t, "bo's sections", w.sections(boJudge), []string{"Theirs|0"})
	})
}

func TestShlDeliberationRemoveSection(t *testing.T) {
	t.Parallel()
	t.Run("takes the section's projects with it", func(t *testing.T) {
		w := newShlWorld(t)
		alpha, beta := w.entry("Alpha", w.general), w.entry("Beta", w.general)
		top, keep := w.section(w.adaJudge, "Top", 0), w.section(w.adaJudge, "Keep", 1)
		w.listed(top, alpha, "", 0)
		w.listed(top, beta, "", 1)
		w.listed(keep, alpha, "", 0)

		res := shlRun(t, w.as(w.ada).DeliberationRemoveSection, &queryv1.JudgingDeskServiceDeliberationRemoveSectionRequest{HackathonId: w.hack, SectionId: top})
		shlWant(t, "removed", res.Removed, true)
		shlWant(t, "sections", w.sections(w.adaJudge), []string{"Keep|1"})
		shlWant(t, "removed section's rows", w.count(`SELECT count(*)::int FROM judging_deliberation_entry WHERE section_id = $1`, top), 0)
		shlWant(t, "kept rows", w.rows(keep), []string{"Alpha|0|"})
		shlWant(t, "projects", w.count(`SELECT count(*)::int FROM judging_entry WHERE hackathon_id = $1`, w.hack), 2)
	})

	t.Run("does not know another judge's section", func(t *testing.T) {
		w := newShlWorld(t)
		_, boJudge := w.checkedInJudge("bo")
		theirs := w.section(boJudge, "Theirs", 0)
		_, err := shlTry(t, w.as(w.ada).DeliberationRemoveSection, &queryv1.JudgingDeskServiceDeliberationRemoveSectionRequest{HackathonId: w.hack, SectionId: theirs})
		refusal(t, err, connect.CodeNotFound, shlSectionGone)
		shlWant(t, "bo's sections", w.sections(boJudge), []string{"Theirs|0"})
	})
}

func TestShlDeliberationReorderSections(t *testing.T) {
	t.Parallel()
	w := newShlWorld(t)
	_, boJudge := w.checkedInJudge("bo")
	a, b, c := w.section(w.adaJudge, "A", 3), w.section(w.adaJudge, "B", 7), w.section(w.adaJudge, "C", 9)
	theirs := w.section(boJudge, "Theirs", 0)
	desk := w.as(w.ada)
	reorder := func(ids ...string) error {
		_, err := shlTry(t, desk.DeliberationReorderSections, &queryv1.JudgingDeskServiceDeliberationReorderSectionsRequest{HackathonId: w.hack, SectionIds: ids})
		return err
	}

	for _, tc := range []struct {
		name string
		ids  []string
	}{
		{"one section left out", []string{a, b}},
		{"one more than there are", []string{a, b, c, theirs}},
		{"another judge's in place of one", []string{a, b, theirs}},
		{"a section twice", []string{a, a, b}},
		{"a section that is not there", []string{a, b, shlGhost}},
		{"none", nil},
	} {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			refusal(t, reorder(tc.ids...), connect.CodeAlreadyExists, shlSectionsMoved)
			shlWant(t, "sections", w.sections(w.adaJudge), []string{"A|3", "B|7", "C|9"})
		})
	}

	t.Run("puts the sections in the order given", func(t *testing.T) {
		if err := reorder(c, a, b); err != nil {
			t.Fatal(err)
		}
		shlWant(t, "sections", w.sections(w.adaJudge), []string{"C|0", "A|1", "B|2"})
		shlWant(t, "bo's sections", w.sections(boJudge), []string{"Theirs|0"})
	})
}

func TestShlDeliberationAdd(t *testing.T) {
	t.Parallel()
	add := func(t *testing.T, w *shlWorld, c shlClient, section, entry string, note *string) (*queryv1.JudgingDeskServiceDeliberationAddResponse, error) {
		return shlTry(t, c.DeliberationAdd, &queryv1.JudgingDeskServiceDeliberationAddRequest{HackathonId: w.hack, SectionId: section, EntryId: entry, Note: note})
	}

	unfinished := []struct {
		name  string
		setup func(w *shlWorld) string
	}{
		{"a project the judge has not judged", func(w *shlWorld) string { return w.entry("Alpha", w.general) }},
		{"a project judged short of a rating", func(w *shlWorld) string {
			w.rubric("rating", "Design", true, nil, 1)
			return w.finished(w.adaJudge, "Alpha")
		}},
		{"a project only another judge judged", func(w *shlWorld) string {
			_, boJudge := w.checkedInJudge("bo")
			return w.finished(boJudge, "Alpha")
		}},
		{"a project withdrawn after the judge judged it", func(w *shlWorld) string {
			entry := w.finished(w.adaJudge, "Alpha")
			w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, entry)
			return entry
		}},
	}
	for _, tc := range unfinished {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			w := newShlWorld(t)
			entry := tc.setup(w)
			top := w.section(w.adaJudge, "Top", 0)
			_, err := add(t, w, w.as(w.ada), top, entry, nil)
			refusal(t, err, connect.CodeFailedPrecondition, shlNotFinished)
			shlWant(t, "rows", w.rows(top), []string{})
		})
	}

	t.Run("adds a finished project after the last, with its note trimmed", func(t *testing.T) {
		w := newShlWorld(t)
		alpha, beta, gamma := w.finished(w.adaJudge, "Alpha"), w.finished(w.adaJudge, "Beta"), w.finished(w.adaJudge, "Gamma")
		top := w.section(w.adaJudge, "Top", 0)
		w.listed(top, w.entry("Seeded", w.general), "", 5)
		c := w.as(w.ada)

		res, err := add(t, w, c, top, alpha, new("  keep this \n"))
		if err != nil {
			t.Fatal(err)
		}
		shlWant(t, "id", res.Id, w.id(`SELECT id FROM judging_deliberation_entry WHERE section_id = $1 AND entry_id = $2`, top, alpha))
		if _, err := add(t, w, c, top, beta, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := add(t, w, c, top, gamma, new("   ")); err != nil {
			t.Fatal(err)
		}
		shlWant(t, "rows", w.rows(top), []string{"Seeded|5|", "Alpha|6|keep this", "Beta|7|", "Gamma|8|"})
	})

	t.Run("refuses a project already in the section, but takes it into another", func(t *testing.T) {
		w := newShlWorld(t)
		alpha := w.finished(w.adaJudge, "Alpha")
		top, maybe := w.section(w.adaJudge, "Top", 0), w.section(w.adaJudge, "Maybe", 1)
		c := w.as(w.ada)
		if _, err := add(t, w, c, top, alpha, new("first")); err != nil {
			t.Fatal(err)
		}
		_, err := add(t, w, c, top, alpha, new("again"))
		refusal(t, err, connect.CodeAlreadyExists, shlListed)
		if _, err := add(t, w, c, maybe, alpha, nil); err != nil {
			t.Fatal(err)
		}
		shlWant(t, "top", w.rows(top), []string{"Alpha|0|first"})
		shlWant(t, "maybe", w.rows(maybe), []string{"Alpha|0|"})
	})

	t.Run("does not know another judge's section", func(t *testing.T) {
		w := newShlWorld(t)
		_, boJudge := w.checkedInJudge("bo")
		theirs := w.section(boJudge, "Theirs", 0)
		_, err := add(t, w, w.as(w.ada), theirs, w.finished(w.adaJudge, "Alpha"), nil)
		refusal(t, err, connect.CodeNotFound, shlSectionGone)
		shlWant(t, "rows", w.rows(theirs), []string{})
	})
}

func TestShlDeliberationRemove(t *testing.T) {
	t.Parallel()
	w := newShlWorld(t)
	_, boJudge := w.checkedInJudge("bo")
	alpha, beta := w.entry("Alpha", w.general), w.entry("Beta", w.general)
	top, theirs := w.section(w.adaJudge, "Top", 0), w.section(boJudge, "Theirs", 0)
	mine, others := w.listed(top, alpha, "", 0), w.listed(theirs, alpha, "bo's", 0)
	w.listed(top, beta, "", 1)
	remove := func(row string) (*queryv1.JudgingDeskServiceDeliberationRemoveResponse, error) {
		return shlTry(t, w.as(w.ada).DeliberationRemove, &queryv1.JudgingDeskServiceDeliberationRemoveRequest{HackathonId: w.hack, RowId: row})
	}

	t.Run("does not know another judge's row or one that is not there", func(t *testing.T) {
		for _, row := range []string{others, shlGhost} {
			_, err := remove(row)
			refusal(t, err, connect.CodeNotFound, shlRowGone)
		}
		shlWant(t, "bo's rows", w.rows(theirs), []string{"Alpha|0|bo's"})
	})

	t.Run("takes the project off the section", func(t *testing.T) {
		res, err := remove(mine)
		if err != nil {
			t.Fatal(err)
		}
		shlWant(t, "removed", res.Removed, true)
		shlWant(t, "rows", w.rows(top), []string{"Beta|1|"})
	})
}

func TestShlDeliberationMove(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (w *shlWorld, row, top, maybe string) {
		w = newShlWorld(t)
		alpha, beta, gamma := w.entry("Alpha", w.general), w.entry("Beta", w.general), w.entry("Gamma", w.general)
		top, maybe = w.section(w.adaJudge, "Top", 0), w.section(w.adaJudge, "Maybe", 1)
		row = w.listed(top, alpha, "keep me", 5)
		w.listed(top, gamma, "", 6)
		w.listed(maybe, beta, "", 0)
		w.listed(maybe, gamma, "", 3)
		return w, row, top, maybe
	}
	move := func(t *testing.T, w *shlWorld, row, section string) (*queryv1.JudgingDeskServiceDeliberationMoveResponse, error) {
		return shlTry(t, w.as(w.ada).DeliberationMove, &queryv1.JudgingDeskServiceDeliberationMoveRequest{HackathonId: w.hack, RowId: row, SectionId: section})
	}

	t.Run("moves a project to the end of another section, note and all", func(t *testing.T) {
		w, row, top, maybe := setup(t)
		res, err := move(t, w, row, maybe)
		if err != nil {
			t.Fatal(err)
		}
		shlWant(t, "moved", res.Moved, true)
		shlWant(t, "maybe", w.rows(maybe), []string{"Beta|0|", "Gamma|3|", "Alpha|4|keep me"})
		shlWant(t, "top", w.rows(top), []string{"Gamma|6|"})
	})

	t.Run("answers moved false and changes nothing for the section it is in", func(t *testing.T) {
		w, row, top, _ := setup(t)
		res, err := move(t, w, row, top)
		if err != nil {
			t.Fatal(err)
		}
		shlWant(t, "moved", res.Moved, false)
		shlWant(t, "top", w.rows(top), []string{"Alpha|5|keep me", "Gamma|6|"})
	})

	t.Run("refuses a section that already lists the project", func(t *testing.T) {
		w, _, top, maybe := setup(t)
		clash := w.id(`SELECT id FROM judging_deliberation_entry WHERE section_id = $1 AND display_order = 6`, top)
		_, err := move(t, w, clash, maybe)
		refusal(t, err, connect.CodeAlreadyExists, shlListed)
		shlWant(t, "top", w.rows(top), []string{"Alpha|5|keep me", "Gamma|6|"})
		shlWant(t, "maybe", w.rows(maybe), []string{"Beta|0|", "Gamma|3|"})
	})

	t.Run("does not know another judge's row or section", func(t *testing.T) {
		w, row, top, _ := setup(t)
		_, boJudge := w.checkedInJudge("bo")
		theirs := w.section(boJudge, "Theirs", 0)
		theirRow := w.listed(theirs, w.entry("Delta", w.general), "", 0)
		_, err := move(t, w, theirRow, top)
		refusal(t, err, connect.CodeNotFound, shlRowGone)
		_, err = move(t, w, row, theirs)
		refusal(t, err, connect.CodeNotFound, shlSectionGone)
		shlWant(t, "top", w.rows(top), []string{"Alpha|5|keep me", "Gamma|6|"})
		shlWant(t, "bo's", w.rows(theirs), []string{"Delta|0|"})
	})
}

func TestShlDeliberationReorder(t *testing.T) {
	t.Parallel()
	w := newShlWorld(t)
	_, boJudge := w.checkedInJudge("bo")
	alpha, beta, gamma := w.entry("Alpha", w.general), w.entry("Beta", w.general), w.entry("Gamma", w.general)
	top, maybe, theirs := w.section(w.adaJudge, "Top", 0), w.section(w.adaJudge, "Maybe", 1), w.section(boJudge, "Theirs", 0)
	a, b, c := w.listed(top, alpha, "", 3), w.listed(top, beta, "", 7), w.listed(top, gamma, "", 9)
	elsewhere := w.listed(maybe, alpha, "", 0)
	their := w.listed(theirs, alpha, "", 0)
	reorder := func(section string, rows ...string) error {
		_, err := shlTry(t, w.as(w.ada).DeliberationReorder, &queryv1.JudgingDeskServiceDeliberationReorderRequest{HackathonId: w.hack, SectionId: section, RowIds: rows})
		return err
	}

	for _, tc := range []struct {
		name string
		rows []string
	}{
		{"one project left out", []string{a, b}},
		{"one more than there are", []string{a, b, c, elsewhere}},
		{"another section's in place of one", []string{a, b, elsewhere}},
		{"a project twice", []string{a, a, b}},
		{"a project that is not there", []string{a, b, shlGhost}},
		{"none", nil},
	} {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			refusal(t, reorder(top, tc.rows...), connect.CodeAlreadyExists, shlRowsMoved)
			shlWant(t, "rows", w.rows(top), []string{"Alpha|3|", "Beta|7|", "Gamma|9|"})
		})
	}

	t.Run("does not know another judge's section", func(t *testing.T) {
		refusal(t, reorder(theirs, their), connect.CodeNotFound, shlSectionGone)
	})

	t.Run("puts the projects in the order given", func(t *testing.T) {
		if err := reorder(top, c, a, b); err != nil {
			t.Fatal(err)
		}
		shlWant(t, "rows", w.rows(top), []string{"Gamma|0|", "Alpha|1|", "Beta|2|"})
		shlWant(t, "other section", w.rows(maybe), []string{"Alpha|0|"})
	})
}

func TestShlDeliberationSetNote(t *testing.T) {
	t.Parallel()
	w := newShlWorld(t)
	_, boJudge := w.checkedInJudge("bo")
	alpha := w.entry("Alpha", w.general)
	top, theirs := w.section(w.adaJudge, "Top", 0), w.section(boJudge, "Theirs", 0)
	mine, others := w.listed(top, alpha, "old", 0), w.listed(theirs, alpha, "bo's", 0)
	set := func(row, note string) (*queryv1.JudgingDeskServiceDeliberationSetNoteResponse, error) {
		return shlTry(t, w.as(w.ada).DeliberationSetNote, &queryv1.JudgingDeskServiceDeliberationSetNoteRequest{HackathonId: w.hack, RowId: row, Note: note})
	}

	t.Run("does not know another judge's row", func(t *testing.T) {
		_, err := set(others, "mine now")
		refusal(t, err, connect.CodeNotFound, shlRowGone)
		shlWant(t, "bo's rows", w.rows(theirs), []string{"Alpha|0|bo's"})
	})

	t.Run("keeps the note as written", func(t *testing.T) {
		res, err := set(mine, "  spaced \n")
		if err != nil {
			t.Fatal(err)
		}
		shlWant(t, "response", []string{res.Id, res.Note}, []string{mine, "  spaced \n"})
		shlWant(t, "rows", w.rows(top), []string{"Alpha|0|  spaced \n"})
	})

	t.Run("clears the note", func(t *testing.T) {
		if _, err := set(mine, ""); err != nil {
			t.Fatal(err)
		}
		shlWant(t, "rows", w.rows(top), []string{"Alpha|0|"})
	})

	t.Run("takes 2000 characters and refuses more", func(t *testing.T) {
		if _, err := set(mine, strings.Repeat("a", 2000)); err != nil {
			t.Fatal(err)
		}
		_, err := set(mine, strings.Repeat("a", 2001))
		shlInvalid(t, err, "Keep notes under 2000 characters.")
		shlWant(t, "note length", w.count(`SELECT length(note) FROM judging_deliberation_entry WHERE id = $1`, mine), 2000)
	})
}

// shlWrite is one write of the desk with a valid request that names nothing the
// judge owns, which is enough where a refusal comes before the rows are read.
type shlWrite struct {
	name string
	call func(t *testing.T, w *shlWorld, c shlClient) error
}

var shlWrites = []shlWrite{
	{"DeliberationAddSection", func(t *testing.T, w *shlWorld, c shlClient) error {
		_, err := shlTry(t, c.DeliberationAddSection, &queryv1.JudgingDeskServiceDeliberationAddSectionRequest{HackathonId: w.hack, Title: "Top"})
		return err
	}},
	{"DeliberationRenameSection", func(t *testing.T, w *shlWorld, c shlClient) error {
		_, err := shlTry(t, c.DeliberationRenameSection, &queryv1.JudgingDeskServiceDeliberationRenameSectionRequest{HackathonId: w.hack, SectionId: shlGhost, Title: "Top"})
		return err
	}},
	{"DeliberationRemoveSection", func(t *testing.T, w *shlWorld, c shlClient) error {
		_, err := shlTry(t, c.DeliberationRemoveSection, &queryv1.JudgingDeskServiceDeliberationRemoveSectionRequest{HackathonId: w.hack, SectionId: shlGhost})
		return err
	}},
	{"DeliberationReorderSections", func(t *testing.T, w *shlWorld, c shlClient) error {
		_, err := shlTry(t, c.DeliberationReorderSections, &queryv1.JudgingDeskServiceDeliberationReorderSectionsRequest{HackathonId: w.hack})
		return err
	}},
	{"DeliberationAdd", func(t *testing.T, w *shlWorld, c shlClient) error {
		_, err := shlTry(t, c.DeliberationAdd, &queryv1.JudgingDeskServiceDeliberationAddRequest{HackathonId: w.hack, SectionId: shlGhost, EntryId: shlGhost})
		return err
	}},
	{"DeliberationRemove", func(t *testing.T, w *shlWorld, c shlClient) error {
		_, err := shlTry(t, c.DeliberationRemove, &queryv1.JudgingDeskServiceDeliberationRemoveRequest{HackathonId: w.hack, RowId: shlGhost})
		return err
	}},
	{"DeliberationMove", func(t *testing.T, w *shlWorld, c shlClient) error {
		_, err := shlTry(t, c.DeliberationMove, &queryv1.JudgingDeskServiceDeliberationMoveRequest{HackathonId: w.hack, RowId: shlGhost, SectionId: shlGhost})
		return err
	}},
	{"DeliberationReorder", func(t *testing.T, w *shlWorld, c shlClient) error {
		_, err := shlTry(t, c.DeliberationReorder, &queryv1.JudgingDeskServiceDeliberationReorderRequest{HackathonId: w.hack, SectionId: shlGhost})
		return err
	}},
	{"DeliberationSetNote", func(t *testing.T, w *shlWorld, c shlClient) error {
		_, err := shlTry(t, c.DeliberationSetNote, &queryv1.JudgingDeskServiceDeliberationSetNoteRequest{HackathonId: w.hack, RowId: shlGhost, Note: "x"})
		return err
	}},
	{"SaveDraft", func(t *testing.T, w *shlWorld, c shlClient) error {
		_, err := shlTry(t, c.SaveDraft, &queryv1.JudgingDeskServiceSaveDraftRequest{HackathonId: w.hack, EntryId: shlGhost, ChallengeId: w.general, Ratings: map[string]int32{w.rating: 4}})
		return err
	}},
	{"Submit", func(t *testing.T, w *shlWorld, c shlClient) error {
		_, err := shlTry(t, c.Submit, &queryv1.JudgingDeskServiceSubmitRequest{HackathonId: w.hack, EntryId: shlGhost, ChallengeId: w.general, Ratings: map[string]int32{w.rating: 4}})
		return err
	}},
}

func TestShlWritesNeedJudgingOpen(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ state, message string }{
		{"draft", "Judging has not opened yet. Your answers can be saved once organizers open it."},
		{"closed", "Judging is closed. Your submitted evaluations are read-only now."},
	} {
		t.Run(tc.state, func(t *testing.T) {
			w := newShlWorld(t)
			w.exec(`UPDATE judging_config SET state = $2 WHERE hackathon_id = $1`, w.hack, tc.state)
			c := w.as(w.ada)
			for _, write := range shlWrites {
				t.Run(write.name, func(t *testing.T) {
					refusal(t, write.call(t, w, c), connect.CodeFailedPrecondition, tc.message)
				})
			}
			shlWant(t, "sections", w.count(`SELECT count(*)::int FROM judging_deliberation_section`), 0)
			shlWant(t, "shortlist", w.shelf(t, c), []string{})
		})
	}
}

// shlHookedDB runs *hook, when it is set, as a transaction begins: the moment
// between a desk call finding who it is for and its write, where an organizer's
// revoking of a room link lands.
type shlHookedDB struct {
	*pgxpool.Pool
	hook *func()
}

func (d shlHookedDB) Begin(ctx context.Context) (pgx.Tx, error) {
	if hook := *d.hook; hook != nil {
		hook()
	}
	return d.Pool.Begin(ctx)
}

func TestShlGuestWritesNeedALiveSession(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	var hook func()
	w := shlWorldOn(newRigOn(t, pool, shlHookedDB{pool, &hook}))
	gus := w.guestAt(w.room(w.general, "Table 1"), "Gus")
	c := w.desk(who{guest: gus.token})
	revoke := func() { w.exec(`UPDATE judging_guest_session SET revoked_at = now() WHERE id = $1`, gus.session) }

	t.Run("lets a guest with a live session write", func(t *testing.T) {
		shlRun(t, c.DeliberationAddSection, &queryv1.JudgingDeskServiceDeliberationAddSectionRequest{HackathonId: w.hack, Title: "Top"})
	})

	for _, write := range shlWrites {
		t.Run(write.name+" is refused once the session ended", func(t *testing.T) {
			w.exec(`UPDATE judging_guest_session SET revoked_at = NULL WHERE id = $1`, gus.session)
			hook = revoke
			defer func() { hook = nil }()
			refusal(t, write.call(t, w, c), connect.CodeUnauthenticated, shlSessionEnded)
		})
	}

	t.Run("refuses a guest whose session ended before the call as nobody at the desk", func(t *testing.T) {
		revoke()
		_, err := shlTry(t, c.DeliberationAddSection, &queryv1.JudgingDeskServiceDeliberationAddSectionRequest{HackathonId: w.hack, Title: "Again"})
		refusal(t, err, connect.CodeUnauthenticated, "Judge access needed. Sign in with the account an organizer approved as a judge, or scan the QR code at your judging room or table.")
		shlWant(t, "sections", w.sections(gus.judge), []string{"Top|0"})
	})
}

// shlGrading is General with a rubric of two ratings (Impact, Design), a required
// response only organizers read from a guest (Why), two a guest chooses to share
// (Notes, Extra) and one that is always shared (Demo), and one project.
type shlGrading struct {
	*shlWorld
	design, why, notes, extra, demo, alpha string
}

func newShlGrading(t *testing.T) *shlGrading {
	g := &shlGrading{shlWorld: newShlWorld(t)}
	g.design = g.rubric("rating", "Design", true, nil, 1)
	g.why = g.rubric("response", "Why", true, new("private"), 2)
	g.notes = g.rubric("response", "Notes", false, new("optional"), 3)
	g.extra = g.rubric("response", "Extra", false, new("optional"), 4)
	g.demo = g.rubric("response", "Demo", false, new("public"), 5)
	g.alpha = g.entry("Alpha", g.general)
	return g
}

func (g *shlGrading) save(t *testing.T, c shlClient, entry string, revision int32, ratings map[string]int32, responses map[string]*queryv1.JudgingDeskServiceAnswer) (*queryv1.JudgingDeskServiceSaveDraftResponse, error) {
	t.Helper()
	return shlTry(t, c.SaveDraft, &queryv1.JudgingDeskServiceSaveDraftRequest{
		HackathonId: g.hack, EntryId: entry, ChallengeId: g.general, Ratings: ratings, Responses: responses, Revision: revision,
	})
}

func (g *shlGrading) submit(t *testing.T, c shlClient, entry string, expected int32, ratings map[string]int32, responses map[string]*queryv1.JudgingDeskServiceAnswer) (*queryv1.JudgingDeskServiceSubmitResponse, error) {
	t.Helper()
	return shlTry(t, c.Submit, &queryv1.JudgingDeskServiceSubmitRequest{
		HackathonId: g.hack, EntryId: entry, ChallengeId: g.general, Ratings: ratings, Responses: responses, ExpectedRevision: expected,
	})
}

func TestShlSaveDraft(t *testing.T) {
	t.Parallel()
	t.Run("makes a draft at revision 1 and then 2", func(t *testing.T) {
		g := newShlGrading(t)
		c := g.as(g.ada)
		first, err := g.save(t, c, g.alpha, 0, map[string]int32{g.rating: 4}, nil)
		if err != nil {
			t.Fatal(err)
		}
		shlWant(t, "first revision", first.Revision, int32(1))
		shlWant(t, "first deadline", first.DeadlineAt == nil, true)
		shlWant(t, "first saved at", first.SavedAt != nil, true)

		second, err := g.save(t, c, g.alpha, 1, map[string]int32{g.rating: 4, g.design: 5}, nil)
		if err != nil {
			t.Fatal(err)
		}
		shlWant(t, "second revision", second.Revision, int32(2))
		shlWant(t, "drafts", g.drafts(g.adaJudge, g.alpha), 1)
		shlWant(t, "stored revision", g.id(`SELECT revision::text FROM judging_evaluation_draft WHERE judge_id = $1`, g.adaJudge), "2")
		shlWant(t, "stored design rating", g.id(`SELECT ratings ->> $2::text FROM judging_evaluation_draft WHERE judge_id = $1`, g.adaJudge, g.design), "5")
	})

	t.Run("refuses a save from a stale window", func(t *testing.T) {
		g := newShlGrading(t)
		c := g.as(g.ada)
		if _, err := g.save(t, c, g.alpha, 0, map[string]int32{g.rating: 4}, nil); err != nil {
			t.Fatal(err)
		}
		for _, revision := range []int32{0, 5} {
			_, err := g.save(t, c, g.alpha, revision, map[string]int32{g.rating: 1}, nil)
			refusal(t, err, connect.CodeAlreadyExists, shlStaleDraft)
		}
		shlWant(t, "stored revision", g.id(`SELECT revision::text FROM judging_evaluation_draft WHERE judge_id = $1`, g.adaJudge), "1")
		shlWant(t, "stored rating", g.id(`SELECT ratings ->> $2::text FROM judging_evaluation_draft WHERE judge_id = $1`, g.adaJudge, g.rating), "4")
	})

	t.Run("refuses a first save that claims to follow another", func(t *testing.T) {
		g := newShlGrading(t)
		_, err := g.save(t, g.as(g.ada), g.alpha, 3, map[string]int32{g.rating: 4}, nil)
		refusal(t, err, connect.CodeAlreadyExists, shlStaleDraft)
		shlWant(t, "drafts", g.drafts(g.adaJudge, g.alpha), 0)
	})

	t.Run("says time ran out when the draft was already submitted for the judge", func(t *testing.T) {
		g := newShlGrading(t)
		g.evaluation(g.adaJudge, g.alpha, g.general, g.rating, g.design)
		_, err := g.save(t, g.as(g.ada), g.alpha, 1, map[string]int32{g.rating: 4}, nil)
		refusal(t, err, connect.CodeAlreadyExists, shlTimeRanOut)
		shlWant(t, "drafts", g.drafts(g.adaJudge, g.alpha), 0)
	})

	t.Run("refuses answers that are not on the rubric", func(t *testing.T) {
		type answers = map[string]*queryv1.JudgingDeskServiceAnswer
		for _, tc := range []struct {
			name string
			send func(g *shlGrading) (map[string]int32, answers)
		}{
			{"a rating for an item that is not there", func(*shlGrading) (map[string]int32, answers) { return map[string]int32{shlGhost: 3}, nil }},
			{"a rating for a written item", func(g *shlGrading) (map[string]int32, answers) { return map[string]int32{g.why: 3}, nil }},
			{"a response to a rating item", func(g *shlGrading) (map[string]int32, answers) { return nil, answers{g.rating: shlSay("x", true)} }},
			{"a response to an item that is not there", func(*shlGrading) (map[string]int32, answers) { return nil, answers{shlGhost: shlSay("x", true)} }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				g := newShlGrading(t)
				ratings, responses := tc.send(g)
				_, err := g.save(t, g.as(g.ada), g.alpha, 0, ratings, responses)
				refusal(t, err, connect.CodeInvalidArgument, shlMismatch)
				shlWant(t, "drafts", g.drafts(g.adaJudge, g.alpha), 0)
			})
		}
	})

	t.Run("keeps the answers as they were sent, unfinished and untrimmed", func(t *testing.T) {
		g := newShlGrading(t)
		gus := g.guestAt(g.room(g.general, "Table 1"), "Gus")
		c := g.desk(who{guest: gus.token})
		if _, err := g.save(t, c, g.alpha, 0, map[string]int32{g.rating: 4}, map[string]*queryv1.JudgingDeskServiceAnswer{g.why: shlSay("  because  ", true), g.notes: shlSay("   ", false)}); err != nil {
			t.Fatal(err)
		}
		draft := func(expr string, args ...any) string {
			return g.id(`SELECT `+expr+` FROM judging_evaluation_draft WHERE judge_id = $1`, append([]any{gus.judge}, args...)...)
		}
		shlWant(t, "why", draft(`responses -> $2::text ->> 'value'`, g.why), "  because  ")
		// Who may read it is decided when it is submitted, not when it is saved.
		shlWant(t, "why shared", draft(`responses -> $2::text ->> 'isPublic'`, g.why), "true")
		shlWant(t, "blank note", draft(`responses -> $2::text ->> 'value'`, g.notes), "   ")
		shlWant(t, "ratings", draft(`(select count(*) from jsonb_object_keys(ratings))::text`), "1")
	})
}

func TestShlSubmit(t *testing.T) {
	t.Parallel()
	complete := func(g *shlGrading) (map[string]int32, map[string]*queryv1.JudgingDeskServiceAnswer) {
		return map[string]int32{g.rating: 4, g.design: 5}, map[string]*queryv1.JudgingDeskServiceAnswer{
			g.why: shlSay("  because  ", false), g.notes: shlSay("   ", true), g.demo: shlSay("show", false),
		}
	}

	t.Run("asks for every rating and required response", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			ratings   func(g *shlGrading) map[string]int32
			responses func(g *shlGrading) map[string]*queryv1.JudgingDeskServiceAnswer
			todo      string
		}{
			{"a rating", func(g *shlGrading) map[string]int32 { return map[string]int32{g.rating: 4} },
				func(g *shlGrading) map[string]*queryv1.JudgingDeskServiceAnswer {
					return map[string]*queryv1.JudgingDeskServiceAnswer{g.why: shlSay("x", true)}
				}, "Design"},
			{"a required response left blank", func(g *shlGrading) map[string]int32 { return map[string]int32{g.rating: 4, g.design: 4} },
				func(g *shlGrading) map[string]*queryv1.JudgingDeskServiceAnswer {
					return map[string]*queryv1.JudgingDeskServiceAnswer{g.why: shlSay(" \n", true)}
				}, "Why"},
			{"a rating and a required response, in the rubric's order", func(g *shlGrading) map[string]int32 { return map[string]int32{g.design: 4} },
				func(g *shlGrading) map[string]*queryv1.JudgingDeskServiceAnswer { return nil }, "Impact, Why"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				g := newShlGrading(t)
				_, err := g.submit(t, g.as(g.ada), g.alpha, 0, tc.ratings(g), tc.responses(g))
				refusal(t, err, connect.CodeInvalidArgument, "Answer everything before you submit. Still to do: "+tc.todo+".")
				shlWant(t, "evaluations", g.count(`SELECT count(*)::int FROM judging_evaluation`), 0)
			})
		}
	})

	t.Run("refuses answers that are not on the rubric", func(t *testing.T) {
		g := newShlGrading(t)
		ratings, responses := complete(g)
		ratings[shlGhost] = 3
		_, err := g.submit(t, g.as(g.ada), g.alpha, 0, ratings, responses)
		refusal(t, err, connect.CodeInvalidArgument, shlMismatch)
	})

	t.Run("writes the evaluation, a snapshot of it, and ends the draft", func(t *testing.T) {
		g := newShlGrading(t)
		c := g.as(g.ada)
		ratings, responses := complete(g)
		if _, err := g.save(t, c, g.alpha, 0, map[string]int32{g.rating: 4}, nil); err != nil {
			t.Fatal(err)
		}

		res, err := g.submit(t, c, g.alpha, 0, ratings, responses)
		if err != nil {
			t.Fatal(err)
		}
		id := g.id(`SELECT id FROM judging_evaluation WHERE judge_id = $1 AND entry_id = $2`, g.adaJudge, g.alpha)
		shlWant(t, "response", []string{res.EvaluationId, strconv.Itoa(int(res.Revision)), strconv.FormatBool(res.IsComplete), shlNum(res.Score)}, []string{id, "1", "true", "4.5"})
		shlWant(t, "evaluation", g.ids(`SELECT revision::text || '|' || is_complete::text || '|' || (auto_submitted_at IS NULL)::text FROM judging_evaluation WHERE id = $1`, id), []string{"1|true|true"})
		shlWant(t, "ratings", g.ids(`SELECT i.label || '|' || r.value::text FROM judging_evaluation_rating r JOIN judging_rubric_item i ON i.id = r.item_id WHERE r.evaluation_id = $1 ORDER BY i.display_order`, id), []string{"Impact|4", "Design|5"})
		// A member's answers are always shared with the team, and a blank one is not kept.
		shlWant(t, "responses", g.ids(`SELECT i.label || '|' || r.value || '|' || r.is_public::text FROM judging_evaluation_response r JOIN judging_rubric_item i ON i.id = r.item_id WHERE r.evaluation_id = $1 ORDER BY i.display_order`, id), []string{"Why|because|true", "Demo|show|true"})
		snapshot := fmt.Sprintf(`{"ratings":{%q:4,%q:5},"responses":{%q:{"value":"because","isPublic":true},%q:{"value":"show","isPublic":true}},"isComplete":true,"auto":false}`,
			g.rating, g.design, g.why, g.demo)
		shlWant(t, "snapshots", g.count(`SELECT count(*)::int FROM judging_evaluation_revision WHERE evaluation_id = $1 AND revision = 1 AND snapshot = $2::jsonb`, id, snapshot), 1)
		shlWant(t, "snapshot rows", g.count(`SELECT count(*)::int FROM judging_evaluation_revision WHERE evaluation_id = $1`, id), 1)
		shlWant(t, "drafts", g.drafts(g.adaJudge, g.alpha), 0)
	})

	t.Run("makes revision 2 of an evaluation when told it is at 1", func(t *testing.T) {
		g := newShlGrading(t)
		c := g.as(g.ada)
		ratings, responses := complete(g)
		if _, err := g.submit(t, c, g.alpha, 0, ratings, responses); err != nil {
			t.Fatal(err)
		}

		for _, expected := range []int32{0, 2, 9} {
			_, err := g.submit(t, c, g.alpha, expected, map[string]int32{g.rating: 1, g.design: 1}, responses)
			refusal(t, err, connect.CodeAlreadyExists, shlStaleSubmit)
		}
		shlWant(t, "revision after refusals", g.id(`SELECT revision::text FROM judging_evaluation WHERE judge_id = $1`, g.adaJudge), "1")

		res, err := g.submit(t, c, g.alpha, 1, map[string]int32{g.rating: 2, g.design: 4}, responses)
		if err != nil {
			t.Fatal(err)
		}
		id := g.id(`SELECT id FROM judging_evaluation WHERE judge_id = $1`, g.adaJudge)
		shlWant(t, "response", []string{res.EvaluationId, strconv.Itoa(int(res.Revision)), shlNum(res.Score)}, []string{id, "2", "3"})
		shlWant(t, "evaluations", g.count(`SELECT count(*)::int FROM judging_evaluation`), 1)
		shlWant(t, "revision", g.id(`SELECT revision::text FROM judging_evaluation WHERE id = $1`, id), "2")
		shlWant(t, "ratings", g.ids(`SELECT i.label || '|' || r.value::text FROM judging_evaluation_rating r JOIN judging_rubric_item i ON i.id = r.item_id WHERE r.evaluation_id = $1 ORDER BY i.display_order`, id), []string{"Impact|2", "Design|4"})
		shlWant(t, "snapshots", g.ids(`SELECT revision::text FROM judging_evaluation_revision WHERE evaluation_id = $1 ORDER BY revision`, id), []string{"1", "2"})
	})

	t.Run("says time ran out for a first submission over one made for the judge", func(t *testing.T) {
		g := newShlGrading(t)
		id := g.evaluation(g.adaJudge, g.alpha, g.general, g.rating, g.design)
		g.exec(`UPDATE judging_evaluation SET auto_submitted_at = now() WHERE id = $1`, id)
		ratings, responses := complete(g)
		_, err := g.submit(t, g.as(g.ada), g.alpha, 0, ratings, responses)
		refusal(t, err, connect.CodeAlreadyExists, shlTimeRanOut)
	})

	t.Run("keeps a guest's answer private unless the rubric lets the team read it", func(t *testing.T) {
		g := newShlGrading(t)
		gus := g.guestAt(g.room(g.general, "Table 1"), "Gus")
		mine := g.entry("Mine", g.general)
		ratings := map[string]int32{g.rating: 3, g.design: 3}
		asked := map[string]*queryv1.JudgingDeskServiceAnswer{
			g.why: shlSay("a", true), g.notes: shlSay("b", true), g.extra: shlSay("c", false), g.demo: shlSay("d", false),
		}

		if _, err := g.submit(t, g.desk(who{guest: gus.token}), g.alpha, 0, ratings, asked); err != nil {
			t.Fatal(err)
		}
		if _, err := g.submit(t, g.as(g.ada), mine, 0, ratings, asked); err != nil {
			t.Fatal(err)
		}
		shared := func(judge string) []string {
			return g.ids(`SELECT i.label || '|' || r.is_public::text FROM judging_evaluation_response r
				JOIN judging_evaluation e ON e.id = r.evaluation_id JOIN judging_rubric_item i ON i.id = r.item_id
				WHERE e.judge_id = $1 ORDER BY i.display_order`, judge)
		}
		shlWant(t, "guest", shared(gus.judge), []string{"Why|false", "Notes|true", "Extra|false", "Demo|true"})
		shlWant(t, "member", shared(g.adaJudge), []string{"Why|true", "Notes|true", "Extra|true", "Demo|true"})
	})

	t.Run("stamps the schedule with the first result of a presentation", func(t *testing.T) {
		r := newRig(t)
		general := r.challenge("General", "scheduled", true, nil)
		rating := r.rubric("rating", "Impact", true, nil, 0)
		_, judge := r.checkedInJudge("ada")
		room := r.room(general, "Room A")
		entry := r.entry("Alpha", general)
		schedule := r.schedule(2, 6)
		appointment := r.appointment(schedule, entry, general, room, minutesAgo(3), minutesAhead(5), nil)
		r.sit(judge, room)
		stamped := func() int {
			return r.count(`SELECT count(*)::int FROM judging_schedule WHERE id = $1 AND first_result_at IS NOT NULL`, schedule)
		}
		shlWant(t, "stamped before", stamped(), 0)

		shlRun(t, r.as("ada").Submit, &queryv1.JudgingDeskServiceSubmitRequest{
			HackathonId: r.hack, EntryId: entry, ChallengeId: general, Ratings: map[string]int32{rating: 5},
		})
		shlWant(t, "stamped after", stamped(), 1)
		shlWant(t, "appointment", r.id(`SELECT appointment_id::text FROM judging_evaluation WHERE judge_id = $1`, judge), appointment)
	})
}

// shlSubmitted is an evaluation as MyEvaluations lists it, on one line.
func shlSubmitted(i *queryv1.JudgingDeskServiceSubmitted) string {
	return fmt.Sprintf("%s|%s|revision %d|complete %t|withdrawn %t|score %s", i.Title, i.ChallengeLabel, i.Revision, i.IsComplete, i.Withdrawn, shlNum(i.Score))
}

func TestShlMyEvaluations(t *testing.T) {
	t.Parallel()
	w := newShlWorld(t)
	design := w.rubric("rating", "Design", true, nil, 1)
	why := w.rubric("response", "Why", false, new("private"), 2)
	cloud := w.challenge("Cloud", "unscheduled", false, nil)
	bo, boJudge := w.checkedInJudge("bo")
	alpha, beta, gamma := w.entry("Alpha", w.general), w.entry("Beta", w.general), w.entry("Gamma", cloud)

	a := w.evaluation(w.adaJudge, alpha, w.general)
	w.rate(a, w.rating, 4)
	w.rate(a, design, 3)
	w.exec(`INSERT INTO judging_evaluation_response (evaluation_id, item_id, value, is_public) VALUES ($1, $2, 'good', false)`, a, why)
	w.exec(`UPDATE judging_evaluation SET revision = 2, is_complete = true, updated_at = $2 WHERE id = $1`, a, minutesAgo(5))
	b := w.evaluation(w.adaJudge, beta, w.general, w.rating)
	w.exec(`UPDATE judging_evaluation SET updated_at = $2 WHERE id = $1`, b, minutesAgo(1))
	c := w.evaluation(w.adaJudge, gamma, cloud)
	w.rate(c, w.rating, 2)
	w.rate(c, design, 2)
	w.exec(`UPDATE judging_evaluation SET updated_at = $2 WHERE id = $1`, c, minutesAgo(2))
	w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, gamma)
	w.evaluation(boJudge, alpha, w.general, w.rating, design)

	mine := func() []*queryv1.JudgingDeskServiceSubmitted {
		return shlRun(t, w.as(w.ada).MyEvaluations, &queryv1.JudgingDeskServiceMyEvaluationsRequest{HackathonId: w.hack}).Items
	}

	t.Run("lists the newest first, by when they were updated", func(t *testing.T) {
		var ids []string
		for _, item := range mine() {
			ids = append(ids, item.Id)
		}
		shlWant(t, "ids", ids, []string{b, c, a})
	})

	t.Run("marks a withdrawn project and shows a score once every rating item is rated", func(t *testing.T) {
		var lines []string
		for _, item := range mine() {
			lines = append(lines, shlSubmitted(item))
		}
		shlWant(t, "evaluations", lines, []string{
			"Beta|General|revision 1|complete false|withdrawn false|score none",
			"Gamma|Cloud|revision 1|complete false|withdrawn true|score 2",
			"Alpha|General|revision 2|complete true|withdrawn false|score 3.5",
		})
	})

	t.Run("carries the ratings and responses of each", func(t *testing.T) {
		items := mine()
		shlWant(t, "beta ratings", items[0].Ratings, map[string]int32{w.rating: 4})
		shlWant(t, "beta responses", shlAnswers(items[0].Responses), map[string]string{})
		shlWant(t, "alpha ratings", items[2].Ratings, map[string]int32{w.rating: 4, design: 3})
		shlWant(t, "alpha responses", shlAnswers(items[2].Responses), map[string]string{why: "good|false"})
		shlWant(t, "alpha ids", []string{items[2].EntryId, items[2].ChallengeId}, []string{alpha, w.general})
	})

	t.Run("never lists another judge's evaluations", func(t *testing.T) {
		items := shlRun(t, w.as(bo).MyEvaluations, &queryv1.JudgingDeskServiceMyEvaluationsRequest{HackathonId: w.hack}).Items
		shlWant(t, "evaluations", len(items), 1)
		shlWant(t, "title", items[0].Title, "Alpha")
	})
}

// shlProject is General, Cloud and Other, two rating items (Impact and an optional
// Design), and one project entered in all three.
type shlProject struct {
	*shlWorld
	design, cloud, other, alpha string
}

func newShlProject(t *testing.T) *shlProject {
	p := &shlProject{shlWorld: newShlWorld(t)}
	p.design = p.rubric("rating", "Design", false, nil, 1)
	p.cloud = p.challenge("Cloud", "unscheduled", false, nil)
	p.other = p.challenge("Other", "unscheduled", false, nil)
	p.alpha = p.entry("Alpha", p.general, p.cloud, p.other)
	return p
}

// graded is the judge's evaluation of the project in a challenge. A rating of 0 is
// left out.
func (p *shlProject) graded(judge, challenge string, impact, design int) string {
	id := p.evaluation(judge, p.alpha, challenge)
	if impact > 0 {
		p.rate(id, p.rating, impact)
	}
	if design > 0 {
		p.rate(id, p.design, design)
	}
	return id
}

func (p *shlProject) project(t *testing.T, c shlClient) *queryv1.JudgingDeskServiceProjectResponse {
	t.Helper()
	return shlRun(t, c.Project, &queryv1.JudgingDeskServiceProjectRequest{HackathonId: p.hack, EntryId: p.alpha})
}

// shlRubric is the rubric as the editor gets it: "label|kind|required|visibility".
func shlRubric(items []*queryv1.JudgingDeskServiceRubricItem) []string {
	lines := []string{}
	for _, item := range items {
		visibility := "-"
		if item.Visibility != nil {
			visibility = *item.Visibility
		}
		lines = append(lines, fmt.Sprintf("%s|%s|%t|%s", item.Label, item.Kind, item.Required, visibility))
	}
	return lines
}

func shlText(p *string) string {
	if p == nil {
		return "none"
	}
	return *p
}

// shlScores is a project's scores as "score (evaluations)" for the challenge and
// overall, "none" for what is not given.
func shlScores(s *queryv1.JudgingDeskServiceScores) []string {
	if s == nil {
		return []string{"none"}
	}
	of := func(score *queryv1.JudgingDeskServiceScore) string {
		if score == nil {
			return "none"
		}
		return fmt.Sprintf("%s (%d)", shlNum(score.Score), score.Count)
	}
	return []string{of(s.Challenge), of(s.Overall)}
}

func TestShlProject(t *testing.T) {
	t.Parallel()
	t.Run("describes the rubric, with ratings always required and a visibility for responses only", func(t *testing.T) {
		p := newShlProject(t)
		p.rubric("response", "Why", true, new("optional"), 2)
		p.rubric("response", "Notes", false, nil, 3)
		gus := p.guestAt(p.room(p.general, "Table 1"), "Gus")

		shlWant(t, "member", shlRubric(p.project(t, p.as(p.ada)).Rubric),
			[]string{"Impact|rating|true|-", "Design|rating|true|-", "Why|response|true|public", "Notes|response|false|public"})
		shlWant(t, "guest", shlRubric(p.project(t, p.desk(who{guest: gus.token})).Rubric),
			[]string{"Impact|rating|true|-", "Design|rating|true|-", "Why|response|true|optional", "Notes|response|false|private"})
	})

	t.Run("gives the judge's evaluation with its ratings, responses and score", func(t *testing.T) {
		p := newShlProject(t)
		why := p.rubric("response", "Why", false, nil, 2)
		done := p.graded(p.adaJudge, p.general, 4, 5)
		p.exec(`INSERT INTO judging_evaluation_response (evaluation_id, item_id, value, is_public) VALUES ($1, $2, 'good', true)`, done, why)
		p.exec(`UPDATE judging_evaluation SET revision = 3, is_complete = true WHERE id = $1`, done)

		res := p.project(t, p.as(p.ada))
		e := res.Evaluation
		shlWant(t, "evaluation", []string{e.Id, strconv.Itoa(int(e.Revision)), strconv.FormatBool(e.IsComplete), shlNum(e.Score)}, []string{done, "3", "true", "4.5"})
		shlWant(t, "ratings", e.Ratings, map[string]int32{p.rating: 4, p.design: 5})
		shlWant(t, "responses", shlAnswers(e.Responses), map[string]string{why: "good|true"})
		shlWant(t, "draft", res.Draft == nil, true)
		shlWant(t, "grading", res.Grading, "mine")
	})

	t.Run("gives no score for an evaluation short of a rating", func(t *testing.T) {
		p := newShlProject(t)
		p.graded(p.adaJudge, p.general, 4, 0)
		e := p.project(t, p.as(p.ada)).Evaluation
		shlWant(t, "score", shlNum(e.Score), "none")
		shlWant(t, "ratings", e.Ratings, map[string]int32{p.rating: 4})
	})

	t.Run("gives the draft the judge saved", func(t *testing.T) {
		p := newShlProject(t)
		p.draft(draftOf{
			judge: p.adaJudge, entry: p.alpha, challenge: p.general, revision: 2,
			ratings: fmt.Sprintf(`{%q:3}`, p.rating), responses: fmt.Sprintf(`{%q:{"value":"  keep ","isPublic":true}}`, shlGhost),
		})
		res := p.project(t, p.as(p.ada))
		shlWant(t, "evaluation", res.Evaluation == nil, true)
		shlWant(t, "revision", res.Draft.Revision, int32(2))
		shlWant(t, "ratings", res.Draft.Ratings, map[string]int32{p.rating: 3})
		shlWant(t, "responses", shlAnswers(res.Draft.Responses), map[string]string{shlGhost: "  keep |true"})
		shlWant(t, "scores", shlScores(res.Scores), []string{"none"})
	})

	t.Run("says whether the judge may write, and why not", func(t *testing.T) {
		for _, tc := range []struct{ state, reason string }{
			{"open", "none"},
			{"draft", shlNotOpenYet},
			{"closed", shlClosed},
		} {
			t.Run(tc.state, func(t *testing.T) {
				p := newShlProject(t)
				p.exec(`UPDATE judging_config SET state = $2 WHERE hackathon_id = $1`, p.hack, tc.state)
				a := p.project(t, p.as(p.ada)).Access
				shlWant(t, "access", []string{a.JudgingState, strconv.FormatBool(a.CanEdit), shlText(a.Reason)},
					[]string{tc.state, strconv.FormatBool(tc.state == "open"), tc.reason})
				shlWant(t, "shut for another reason", []bool{a.GradedElsewhere, a.Ended, a.NeedsRoom}, []bool{false, false, false})
			})
		}
	})

	t.Run("lists the team by name only", func(t *testing.T) {
		p := newShlProject(t)
		p.teamMember(p.alpha, "Rin Okada", "rin@example.test", nil)
		p.teamMember(p.alpha, "Sol Park", "sol@example.test", nil)
		shlWant(t, "members", p.project(t, p.as(p.ada)).Entry.Members, []string{"Rin Okada", "Sol Park"})
	})
}

func TestShlProjectScores(t *testing.T) {
	t.Parallel()
	t.Run("gives none to a judge who has not judged the project", func(t *testing.T) {
		p := newShlProject(t)
		_, boJudge := p.checkedInJudge("bo")
		p.graded(boJudge, p.general, 5, 5)
		shlWant(t, "scores", shlScores(p.project(t, p.as(p.ada)).Scores), []string{"none"})
	})

	t.Run("gives a judge who has judged the challenge score, and a member the overall score too", func(t *testing.T) {
		p := newShlProject(t)
		_, boJudge := p.checkedInJudge("bo")
		_, cyJudge := p.checkedInJudge("cy")
		p.graded(p.adaJudge, p.general, 4, 4)
		p.graded(boJudge, p.cloud, 2, 2)
		// Short of a rating, so it counts for nothing.
		p.graded(cyJudge, p.other, 5, 0)
		shlWant(t, "scores", shlScores(p.project(t, p.as(p.ada)).Scores), []string{"4 (1)", "3 (2)"})
	})

	t.Run("never gives a guest the overall score", func(t *testing.T) {
		p := newShlProject(t)
		_, boJudge := p.checkedInJudge("bo")
		gus := p.guestAt(p.room(p.general, "Table 1"), "Gus")
		p.graded(gus.judge, p.general, 3, 3)
		p.graded(boJudge, p.cloud, 5, 5)
		shlWant(t, "scores", shlScores(p.project(t, p.desk(who{guest: gus.token})).Scores), []string{"3 (1)", "none"})
	})

	t.Run("gives a member the scores without judging when organizers show every score", func(t *testing.T) {
		p := newShlProject(t)
		_, boJudge := p.checkedInJudge("bo")
		gus := p.guestAt(p.room(p.general, "Table 1"), "Gus")
		p.graded(boJudge, p.general, 5, 4)
		p.exec(`UPDATE judging_config SET show_all_scores = true WHERE hackathon_id = $1`, p.hack)
		shlWant(t, "member", shlScores(p.project(t, p.as(p.ada)).Scores), []string{"4.5 (1)", "4.5 (1)"})
		shlWant(t, "guest", shlScores(p.project(t, p.desk(who{guest: gus.token})).Scores), []string{"none"})
	})
}

func shlTitles(items []*queryv1.JudgingDeskServiceProjectItem) []string {
	titles := []string{}
	for _, item := range items {
		titles = append(titles, item.Title)
	}
	return titles
}

func TestShlProjectsSearch(t *testing.T) {
	t.Parallel()
	w := newShlWorld(t)
	for _, title := range []string{"Alpha", "50% Done", "50 Done", "Under_score", "Under score", `Back\slash`} {
		w.entry(title, w.general)
	}
	list := func(search *string) []string {
		return shlTitles(shlRun(t, w.as(w.ada).Projects, &queryv1.JudgingDeskServiceProjectsRequest{HackathonId: w.hack, Search: search, Sort: new("title")}).Projects)
	}

	for _, tc := range []struct {
		name, search string
		want         []string
	}{
		{"matches a % as itself", "50%", []string{"50% Done"}},
		{"matches a lone % as itself", "%", []string{"50% Done"}},
		{"matches an _ as itself", "Under_score", []string{"Under_score"}},
		{"matches a lone _ as itself", "_", []string{"Under_score"}},
		{"matches a backslash as itself", `\`, []string{`Back\slash`}},
		{"ignores case and the space around it", "  alPHA  ", []string{"Alpha"}},
		{"finds nothing for a title that is not there", "zzz", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) { shlWant(t, "titles", list(&tc.search), tc.want) })
	}
	t.Run("lists every project with no search", func(t *testing.T) {
		shlWant(t, "count", len(list(nil)), 6)
	})
}

func TestShlProjectsJudged(t *testing.T) {
	t.Parallel()
	w := newShlWorld(t)
	design := w.rubric("rating", "Design", true, nil, 1)
	done, partial := w.entry("Judged", w.general), w.entry("Partial", w.general)
	w.entry("Fresh", w.general)
	w.evaluation(w.adaJudge, done, w.general, w.rating, design)
	w.evaluation(w.adaJudge, partial, w.general, w.rating)
	list := func(hideJudged *bool) *queryv1.JudgingDeskServiceProjectsResponse {
		return shlRun(t, w.as(w.ada).Projects, &queryv1.JudgingDeskServiceProjectsRequest{HackathonId: w.hack, HideJudged: hideJudged, Sort: new("title")})
	}
	mine := func(res *queryv1.JudgingDeskServiceProjectsResponse) map[string]string {
		out := map[string]string{}
		for _, item := range res.Projects {
			if e := item.MyEvaluation; e != nil {
				out[item.Title] = fmt.Sprintf("revision %d, counted %t", e.Revision, e.Counted)
			}
		}
		return out
	}

	t.Run("hides the projects the judge has judged unless asked", func(t *testing.T) {
		res := list(nil)
		shlWant(t, "titles", shlTitles(res.Projects), []string{"Fresh", "Partial"})
		shlWant(t, "judged count", res.JudgedCount, int32(1))
		shlWant(t, "evaluations", mine(res), map[string]string{"Partial": "revision 1, counted false"})
	})

	t.Run("lists them when told not to hide them, and counts the same", func(t *testing.T) {
		res := list(new(false))
		shlWant(t, "titles", shlTitles(res.Projects), []string{"Fresh", "Judged", "Partial"})
		shlWant(t, "judged count", res.JudgedCount, int32(1))
		shlWant(t, "evaluations", mine(res), map[string]string{"Judged": "revision 1, counted true", "Partial": "revision 1, counted false"})
	})
}

// shlRooms is General as a scheduled challenge with a schedule and two rooms: Zed and
// Alpha present in room A, in that order, and Mid in room B. Ada has judged Mid.
type shlRooms struct {
	*shlWorld
	roomA string
}

func newShlRooms(t *testing.T) *shlRooms {
	w := newShlWorld(t)
	w.exec(`UPDATE judging_challenge SET mode = 'scheduled' WHERE id = $1`, w.general)
	schedule := w.schedule(2, 6)
	roomA, roomB := w.room(w.general, "Room A"), w.room(w.general, "Room B")
	for _, slot := range []struct {
		title, room string
		in          int
	}{{"Zed", roomA, 5}, {"Alpha", roomA, 20}, {"Mid", roomB, 10}} {
		entry := w.entry(slot.title, w.general)
		w.appointment(schedule, entry, w.general, slot.room, minutesAhead(slot.in), minutesAhead(slot.in+8), nil)
		if slot.title == "Mid" {
			w.evaluation(w.adaJudge, entry, w.general, w.rating)
		}
	}
	return &shlRooms{shlWorld: w, roomA: roomA}
}

func TestShlProjectsRooms(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		seated       bool
		unscheduled  bool
		noSchedule   bool
		inMyRoomOnly *bool
		hideJudged   *bool
		sort         *string
		filter       string
		titles       []string
		judged       int32
	}{
		{name: "lists everything in presentation order for a judge in no room", filter: "no-room", titles: []string{"Zed", "Alpha"}, judged: 1},
		{name: "lists only the judge's room", seated: true, filter: "applied", titles: []string{"Zed", "Alpha"}, judged: 0},
		{name: "lists every room when told not to filter, and counts what is in view", seated: true, inMyRoomOnly: new(false), hideJudged: new(false), filter: "off", titles: []string{"Zed", "Mid", "Alpha"}, judged: 1},
		{name: "sorts by title on request", seated: true, sort: new("title"), filter: "applied", titles: []string{"Alpha", "Zed"}, judged: 0},
		{name: "applies no room filter to a challenge that is not scheduled", seated: true, unscheduled: true, sort: new("title"), filter: "untimed", titles: []string{"Alpha", "Zed"}, judged: 1},
		{name: "applies no room filter without a schedule", seated: true, noSchedule: true, sort: new("title"), filter: "untimed", titles: []string{"Alpha", "Zed"}, judged: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newShlRooms(t)
			if tc.seated {
				w.sit(w.adaJudge, w.roomA)
			}
			if tc.unscheduled {
				w.exec(`UPDATE judging_challenge SET mode = 'unscheduled' WHERE id = $1`, w.general)
			}
			if tc.noSchedule {
				w.exec(`DELETE FROM judging_appointment`)
				w.exec(`DELETE FROM judging_schedule`)
			}
			res := shlRun(t, w.as(w.ada).Projects, &queryv1.JudgingDeskServiceProjectsRequest{
				HackathonId: w.hack, InMyRoomOnly: tc.inMyRoomOnly, HideJudged: tc.hideJudged, Sort: tc.sort,
			})
			shlWant(t, "room filter", res.RoomFilter, tc.filter)
			shlWant(t, "titles", shlTitles(res.Projects), tc.titles)
			shlWant(t, "judged count", res.JudgedCount, tc.judged)
		})
	}
}
