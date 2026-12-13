// ports: packages/api/src/services/judging/devpost.ts, scope.ts and repo-check.ts (golden vectors)
package intake

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// golden.json holds what the TypeScript produced for these inputs: URLs as the WHATWG
// parser spells them, Devpost dates, Number(), toLowerCase, the file tag and the
// projects readDevpostExport made of devpost_fixture.csv.
var golden = func() (g struct {
	URLs []struct {
		Input                  string
		HTTPURL, SubmissionKey *string
		Repo                   *struct{ Owner, Repo string }
	}
	Dates []struct {
		Input string
		ISO   *string
	}
	Numbers []struct {
		Input   string
		Finite  bool
		Value   *float64
		Integer bool
	}
	Lowers []struct{ Input, Lower, Key string }
	Labels []struct{ Input, Normalized string }
	Tags   []struct{ Input, Tag string }
	Lists  []struct {
		Input string
		Items []string
	}
	Export DevpostExport
}) {
	data, err := os.ReadFile("testdata/golden.json")
	if err == nil {
		err = json.Unmarshal(data, &g)
	}
	if err != nil {
		panic(err)
	}
	return g
}()

func TestURLsSpelledAsTheTypeScriptSpellsThem(t *testing.T) {
	t.Parallel()
	str := func(s *string) string {
		if s == nil {
			return "<none>"
		}
		return *s
	}
	for _, c := range golden.URLs {
		in := c.Input
		got, ok := HTTPURL(in)
		if want := str(c.HTTPURL); (got != "" || ok) != (c.HTTPURL != nil) || (ok && got != want) {
			t.Errorf("HTTPURL(%q) = %q, %v; TypeScript gave %s", in, got, ok, want)
		}
		got, ok = SubmissionKey(in)
		if want := str(c.SubmissionKey); (got != "" || ok) != (c.SubmissionKey != nil) || (ok && got != want) {
			t.Errorf("SubmissionKey(%q) = %q, %v; TypeScript gave %s", in, got, ok, want)
		}
	}
}

func TestDevpostDatesAsTheTypeScriptReadsThem(t *testing.T) {
	t.Parallel()
	for _, c := range golden.Dates {
		got := ParseDevpostDate(c.Input)
		switch {
		case c.ISO == nil && got != nil:
			t.Errorf("ParseDevpostDate(%q) = %v; TypeScript gave none", c.Input, got)
		case c.ISO != nil && got == nil:
			t.Errorf("ParseDevpostDate(%q) is none; TypeScript gave %s", c.Input, *c.ISO)
		case c.ISO != nil && isoString(*got) != *c.ISO:
			t.Errorf("ParseDevpostDate(%q) = %s; TypeScript gave %s", c.Input, isoString(*got), *c.ISO)
		}
	}
}

func TestNumbersAsTheTypeScriptReadsThem(t *testing.T) {
	t.Parallel()
	for _, c := range golden.Numbers {
		got := jsNumber(c.Input)
		if finite := !math.IsInf(got, 0) && !math.IsNaN(got); finite != c.Finite || (finite && got != *c.Value) || isInteger(got) != c.Integer {
			t.Errorf("jsNumber(%q) = %v; TypeScript gave finite=%v value=%v integer=%v", c.Input, got, c.Finite, c.Value, c.Integer)
		}
	}
}

func TestCaseAndSpacingAsTheTypeScriptHasThem(t *testing.T) {
	t.Parallel()
	for _, c := range golden.Lowers {
		if got := lower(c.Input); got != c.Lower {
			t.Errorf("lower(%q) = %q; TypeScript gave %q", c.Input, got, c.Lower)
		}
		if got := labelKey(c.Input); got != c.Key {
			t.Errorf("labelKey(%q) = %q; TypeScript gave %q", c.Input, got, c.Key)
		}
	}
	for _, c := range golden.Labels {
		if got := judging.NormalizeLabel(c.Input); got != c.Normalized {
			t.Errorf("normalize(%q) = %q; TypeScript gave %q", c.Input, got, c.Normalized)
		}
	}
	for _, c := range golden.Lists {
		if got := splitList(c.Input); !reflect.DeepEqual(got, nonNil(c.Items)) {
			t.Errorf("splitList(%q) = %q; TypeScript gave %q", c.Input, got, c.Items)
		}
	}
}

func TestFileTagIsTheTypeScriptsTag(t *testing.T) {
	t.Parallel()
	for _, c := range golden.Tags {
		if got := FileTag(c.Input); got != c.Tag {
			t.Errorf("FileTag(%.20q) = %s; TypeScript gave %s", c.Input, got, c.Tag)
		}
	}
}

// The export the TypeScript read from devpost_fixture.csv, project by project: the
// same projects, members, labels and rejections, with the same reasons.
func TestFixtureReadsAsTheTypeScriptReadsIt(t *testing.T) {
	t.Parallel()
	csv, err := os.ReadFile("testdata/devpost_fixture.csv")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadDevpostExport(string(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Projects) != len(golden.Export.Projects) {
		t.Fatalf("%d projects, TypeScript read %d", len(got.Projects), len(golden.Export.Projects))
	}
	// Both sides through JSON, so a time is its instant and an empty list is one.
	asJSON := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for i, p := range got.Projects {
		if g, w := asJSON(p), asJSON(golden.Export.Projects[i]); g != w {
			t.Errorf("project %d differs:\n got %s\nwant %s", i, g, w)
		}
	}
	want := golden.Export
	got.Projects, want.Projects = nil, nil
	if g, w := asJSON(got), asJSON(want); g != w {
		t.Errorf("labels, rejections and counts differ:\n got %s\nwant %s", g, w)
	}
}
