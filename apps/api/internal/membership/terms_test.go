// ports: packages/db/src/services/membership.test.ts (splitName, currentTerm, compareTerms), packages/db/src/services/membership-edge.test.ts
package membership

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// at is an instant written as an RFC 3339 string, as the TypeScript tests wrote
// `new Date("...")`.
func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSplitName(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 200) + " " + strings.Repeat("b", 200)
	for _, c := range []struct{ in, first, last string }{
		{"Chris Smith", "Chris", "Smith"}, // a copy once split on the letter s
		{"Jane Doe", "Jane", "Doe"},
		{"Mary Jane Watson", "Mary", "Jane Watson"},
		{"  Ada   Lovelace  ", "Ada", "Lovelace"},
		{"Ada Lovelace", "Ada", "Lovelace"},
		{"Ada    Lovelace", "Ada", "Lovelace"},
		{"Ada\tLovelace", "Ada", "Lovelace"},
		{"Ada\nLovelace", "Ada", "Lovelace"},
		{"   ", "Member", "Member"},
		{"", "Member", "Member"},
		{"Prince", "Prince", "Member"},
		{"José Álvarez", "José", "Álvarez"},
		{"张 伟", "张", "伟"},
		{"Ada Lovelace-Byron", "Ada", "Lovelace-Byron"},
		{"Vincent van Gogh", "Vincent", "van Gogh"},
		{"🎉 Party", "🎉", "Party"},
		{long, strings.Repeat("a", 200), strings.Repeat("b", 200)},
		// JavaScript white space includes the no-break space and the BOM.
		{"Ada\u00a0Lovelace", "Ada", "Lovelace"},
		{"\ufeffAda Lovelace", "Ada", "Lovelace"},
	} {
		if first, last := SplitName(c.in); first != c.first || last != c.last {
			t.Errorf("SplitName(%q) = %q, %q; want %q, %q", c.in, first, last, c.first, c.last)
		}
	}
}

// Spring starts Jan 5 and fall Jul 25, at midnight in Atlanta.
func TestCurrentTerm(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ at, want string }{
		{"2027-01-01T00:00:00-05:00", "2026-fall"}, // New Year is still fall
		// Midnight in Atlanta, which the server, in UTC, reaches hours early.
		{"2027-01-05T04:59:59Z", "2026-fall"},
		{"2027-01-05T05:00:00Z", "2027-spring"},
		{"2027-07-25T03:59:59Z", "2027-spring"},
		{"2027-07-25T04:00:00Z", "2027-fall"},
		// Summer is spring until fall starts.
		{"2026-06-10T12:00:00Z", "2026-spring"},
		{"2026-07-04T12:00:00Z", "2026-spring"},
		{"2026-12-31T12:00:00Z", "2026-fall"},
		{"2028-02-29T00:00:00-05:00", "2028-spring"},
	} {
		if got := CurrentTerm(at(t, c.at)); got != c.want {
			t.Errorf("CurrentTerm(%s) = %s, want %s", c.at, got, c.want)
		}
	}
}

// Projects are prepared 45 days ahead: from Nov 21 for spring and from Jun 10
// for fall, at midnight in Atlanta, which is EST in November and EDT in June.
func TestProjectsTermRunsAheadOfTheSemester(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ at, want string }{
		{"2026-11-21T04:59:59Z", "2026-fall"}, // Nov 20 in Atlanta
		{"2026-11-21T05:00:00Z", "2027-spring"},
		{"2027-01-05T05:00:00Z", "2027-spring"},
		{"2027-06-10T03:59:59Z", "2027-spring"}, // Jun 9 in Atlanta
		{"2027-06-10T04:00:00Z", "2027-fall"},
	} {
		if got := ProjectsTerm(at(t, c.at)); got != c.want {
			t.Errorf("ProjectsTerm(%s) = %s, want %s", c.at, got, c.want)
		}
	}
}

func TestParseTermLabelReadsWhatTermLabelWrites(t *testing.T) {
	t.Parallel()
	for _, term := range []string{"2026-fall", "2027-spring"} {
		if got, ok := ParseTermLabel(TermLabel(term)); !ok || got != term {
			t.Errorf("ParseTermLabel(%s) = %q, %v", TermLabel(term), got, ok)
		}
	}
	for _, label := range []string{"", "2027-spring", "spring 2027", "Spring 27", "Summer 2027", "Spring 2027 cohort"} {
		if got, ok := ParseTermLabel(label); ok {
			t.Errorf("ParseTermLabel(%q) = %q, want none", label, got)
		}
	}
}

func TestTermStartAndNextTerm(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ term, start, next string }{
		{"2026-fall", "2026-07-25T00:00:00-04:00", "2027-spring"},
		{"2027-spring", "2027-01-05T00:00:00-05:00", "2027-fall"},
	} {
		if got := TermStart(c.term).Format(time.RFC3339); got != c.start {
			t.Errorf("TermStart(%s) = %s, want %s", c.term, got, c.start)
		}
		if got := NextTerm(c.term); got != c.next {
			t.Errorf("NextTerm(%s) = %s, want %s", c.term, got, c.next)
		}
	}
}

func TestSpringReplaysTheFallBefore(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ term, material, label string }{
		{"2027-spring", "2026-fall", "Fall 2026"},
		{"2026-fall", "2026-fall", "Fall 2026"},
	} {
		if got := MaterialTerm(c.term); got != c.material {
			t.Errorf("MaterialTerm(%s) = %s, want %s", c.term, got, c.material)
		}
		if got := TermLabel(c.material); got != c.label {
			t.Errorf("TermLabel(%s) = %s, want %s", c.material, got, c.label)
		}
	}
}

// Seven Atlanta days apart, so each week opens at midnight on both sides of the
// March clock change. A week past the usual eight follows the same rule.
func TestWeekOpens(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		week int32
		want string
	}{
		{1, "2027-01-05T00:00:00-05:00"},
		{2, "2027-01-12T00:00:00-05:00"},
		{10, "2027-03-09T00:00:00-05:00"},
		{11, "2027-03-16T00:00:00-04:00"},
		{30, "2027-07-27T00:00:00-04:00"},
	} {
		if got := WeekOpens("2027-spring", c.week).Format(time.RFC3339); got != c.want {
			t.Errorf("WeekOpens(2027-spring, %d) = %s, want %s", c.week, got, c.want)
		}
	}
}

func TestCompareTermsOrdersSpringBeforeFallInTheSameYear(t *testing.T) {
	t.Parallel()
	terms := []string{"2026-fall", "2026-spring", "2025-fall"}
	slices.SortFunc(terms, CompareTerms)
	if want := []string{"2025-fall", "2026-spring", "2026-fall"}; !slices.Equal(terms, want) {
		t.Errorf("sorted = %v, want %v", terms, want)
	}
}
