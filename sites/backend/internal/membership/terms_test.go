// ports: packages/db/src/services/membership.test.ts (splitName, isBootcampAddOnOnly, currentTerm, compareTerms, semesterEndDate, readPlan and planFromMetadata), packages/db/src/services/membership-edge.test.ts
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

func TestMetadataReaders(t *testing.T) {
	t.Parallel()
	json := func(s string) *string { return &s }
	t.Run("readPlan reads the semester plan exactly", func(t *testing.T) {
		t.Parallel()
		for in, want := range map[string]Plan{
			"semester": Semester, "annual": Annual, "": Annual, "lifetime": Annual,
			"SEMESTER": Annual, "Semester": Annual, " semester": Annual, "semester ": Annual,
		} {
			if got := ReadPlan(in); got != want {
				t.Errorf("ReadPlan(%q) = %s, want %s", in, got, want)
			}
		}
	})
	t.Run("PlanFromMetadata falls back to a year", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct {
			metadata *string
			want     Plan
		}{
			{json(`{"plan":"semester"}`), Semester},
			{json(`{"bootcamp":"true"}`), Annual},
			{json("not json"), Annual},
			{json("{not json"), Annual},
			{json(""), Annual},
			{nil, Annual},
			{json("[1,2,3]"), Annual},
			{json(`"semester"`), Annual},
			{json("null"), Annual},
			{json(`{"plan":1}`), Annual},
			{json(`{"meta":{"plan":"semester"}}`), Annual},
			// Go's decoder matches keys without regard to case, and JavaScript's does not.
			{json(`{"PLAN":"semester"}`), Annual},
			// The last of two equal keys wins, as in JavaScript.
			{json(`{"plan":"annual","plan":"semester"}`), Semester},
		} {
			if got := PlanFromMetadata(c.metadata); got != c.want {
				t.Errorf("PlanFromMetadata(%v) = %s, want %s", deref(c.metadata), got, c.want)
			}
		}
	})
	t.Run("PaidForBootcamp wants the string true", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct {
			metadata *string
			want     bool
		}{
			{json(`{"bootcamp":"true"}`), true},
			{json(`{"bootcamp":"false"}`), false},
			// Stripe metadata values are always strings, so a real boolean was written by
			// something other than the payment paths.
			{json(`{"bootcamp":true}`), false},
			{json(`{"bootcamp":"TRUE"}`), false},
			{json(`{"plan":"annual"}`), false},
			{json("{{{"), false},
			{nil, false},
			{json(""), false},
		} {
			if got := PaidForBootcamp(c.metadata); got != c.want {
				t.Errorf("PaidForBootcamp(%v) = %v, want %v", deref(c.metadata), got, c.want)
			}
		}
	})
	t.Run("IsBootcampAddOnOnly reads the marker the add-on payment carries", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct {
			metadata *string
			want     bool
		}{
			{json(`{"type":"bootcamp_addon"}`), true},
			{json(`{"type":"membership"}`), false},
			{json(`{"type":"BOOTCAMP_ADDON"}`), false},
			{json(`{"bootcamp":"true"}`), false},
			{json("nope"), false},
			{nil, false},
			{json(""), false},
		} {
			if got := IsBootcampAddOnOnly(c.metadata); got != c.want {
				t.Errorf("IsBootcampAddOnOnly(%v) = %v, want %v", deref(c.metadata), got, c.want)
			}
		}
	})
}

func TestCurrentTerm(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ at, want string }{
		{"2026-01-15T12:00:00Z", "2026-spring"},
		{"2026-05-31T12:00:00Z", "2026-spring"},
		{"2026-08-20T12:00:00Z", "2026-fall"},
		{"2026-12-31T12:00:00Z", "2026-fall"},
		// What is on sale in July is the autumn intake.
		{"2026-06-10T12:00:00Z", "2026-fall"},
		{"2026-07-04T12:00:00Z", "2026-fall"},
		{"2026-01-01T00:00:00-05:00", "2026-spring"},
		{"2026-05-31T00:00:00-04:00", "2026-spring"}, // the split is the end of May
		{"2026-06-01T00:00:00-04:00", "2026-fall"},
		{"2026-07-15T00:00:00-04:00", "2026-fall"},
		{"2026-12-31T00:00:00-05:00", "2026-fall"}, // not next spring
		{"2027-01-01T00:00:00-05:00", "2027-spring"},
		{"2028-02-29T00:00:00-05:00", "2028-spring"},
		// 9pm Eastern on May 31 is already June in UTC, where the server runs.
		{"2026-05-31T21:00:00-04:00", "2026-spring"},
		{"2026-12-31T21:00:00-05:00", "2026-fall"},
	} {
		if got := CurrentTerm(at(t, c.at)); got != c.want {
			t.Errorf("CurrentTerm(%s) = %s, want %s", c.at, got, c.want)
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

func TestSemesterEndDate(t *testing.T) {
	t.Parallel()
	const (
		spring26 = "2026-05-31T23:59:59.999-04:00"
		fall26   = "2026-12-31T23:59:59.999-05:00"
		spring27 = "2027-05-31T23:59:59.999-04:00"
	)
	for _, c := range []struct{ name, from, want string }{
		{"spring runs out at the end of May", "2026-02-10T12:00:00-05:00", spring26},
		{"fall runs out at the end of December", "2026-09-03T12:00:00-04:00", fall26},
		{"summer sells fall", "2026-06-20T12:00:00-04:00", fall26},
		{"renewing on the last day of a term buys the next", fall26, spring27},
		{"a January date", "2026-01-15T00:00:00-05:00", spring26},
		{"just outside the last six hours of spring", "2026-05-31T17:00:00-04:00", spring26},
		{"inside the last six hours of spring", "2026-05-31T23:59:59.998-04:00", fall26},
		{"the spring boundary exactly", spring26, fall26},
		{"a July date", "2026-07-04T00:00:00-04:00", fall26},
		{"inside the last six hours of fall", "2026-12-31T23:59:59.998-05:00", spring27},
		// Memberships written before the boundary was Eastern end on the UTC one. Renewing
		// from there must buy the next semester, not the missing hours.
		{"the old UTC spring boundary", "2026-05-31T23:59:59.999Z", fall26},
		{"the old UTC fall boundary", "2026-12-31T23:59:59.999Z", spring27},
		{"a leap day", "2028-02-29T00:00:00-05:00", "2028-05-31T23:59:59.999-04:00"},
	} {
		if got := SemesterEndDate(at(t, c.from)); !got.Equal(at(t, c.want)) {
			t.Errorf("%s: SemesterEndDate(%s) = %s, want %s", c.name, c.from, got.Format(time.RFC3339Nano), c.want)
		}
	}
	// Midnight in Atlanta, not in UTC, where a semester used to end at 8pm.
	if got := SemesterEndDate(at(t, "2026-03-01T12:00:00-05:00")).UTC().Format("2006-01-02T15:04:05.000Z"); got != "2026-06-01T03:59:59.999Z" {
		t.Errorf("spring ends at %s", got)
	}
	for _, from := range []string{"2026-01-01T00:00:00-05:00", "2026-05-31T12:00:00-04:00", "2026-06-01T00:00:00-04:00", "2026-12-31T23:59:59.999-05:00", "2028-02-29T00:00:00-05:00"} {
		if got := SemesterEndDate(at(t, from)); !got.After(at(t, from)) {
			t.Errorf("SemesterEndDate(%s) = %s, not after it", from, got)
		}
	}
}
