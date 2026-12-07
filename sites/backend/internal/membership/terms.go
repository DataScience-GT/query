package membership

import (
	"fmt"
	"strings"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
)

// ReadPlan is the plan a value names. Anything that is not "semester" is a year:
// payments predate the field and Stripe metadata is free-form, so an unreadable
// value falls back to the plan that was the only one on offer when those rows
// were written. The match is exact on purpose.
func ReadPlan(value string) Plan {
	if value == string(Semester) {
		return Semester
	}
	return Annual
}

// PlanFromMetadata is the plan a stored payment's JSON metadata bought.
func PlanFromMetadata(metadata *string) Plan {
	return ReadPlan(metaField(metadata, "plan"))
}

// PaidForBootcamp reports whether a stored payment's metadata says the bootcamp
// add-on was bought. Anything unparseable is "no".
func PaidForBootcamp(metadata *string) bool {
	return metaField(metadata, "bootcamp") == "true"
}

// IsBootcampAddOnOnly reports whether a stored payment bought the bootcamp alone,
// not a membership.
func IsBootcampAddOnOnly(metadata *string) bool {
	return metaField(metadata, "type") == bootcampAddonType
}

// SplitName is a first and last name from one string, split on white space. The
// last name is every later word, and a missing part is "Member". Exported so no
// caller hand-rolls it: a copy in the Stripe webhook once lost a backslash and
// split on the letter "s", storing "Chris Smith" as "Chri" and " Smith".
func SplitName(name string) (first, last string) {
	words := jstext.Fields(name)
	first, last = "Member", "Member"
	if len(words) > 0 {
		first = words[0]
	}
	if len(words) > 1 {
		last = strings.Join(words[1:], " ")
	}
	return first, last
}

// CurrentTerm is the bootcamp a purchase made at now buys into, such as
// "2026-spring". A membership is a year and a bootcamp is a semester, so they
// cannot share an expiry. The year splits at the end of May in Atlanta, and summer
// sells fall. The server runs in UTC, where 8pm Eastern on May 31 is already June
// and would file an evening purchase under fall.
func CurrentTerm(now time.Time) string {
	local := now.In(jstime.Eastern)
	if local.Month() <= time.May {
		return fmt.Sprintf("%d-spring", local.Year())
	}
	return fmt.Sprintf("%d-fall", local.Year())
}

// CompareTerms orders "YYYY-spring" and "YYYY-fall" labels chronologically, as
// -1, 0 or 1. A locale compare puts fall first.
func CompareTerms(a, b string) int {
	ay, as := termParts(a)
	by, bs := termParts(b)
	if ay != by {
		return strings.Compare(ay, by)
	}
	return seasonRank(as) - seasonRank(bs)
}

func termParts(term string) (year, season string) {
	parts := strings.Split(term, "-")
	if len(parts) > 1 {
		return parts[0], parts[1]
	}
	return parts[0], ""
}

func seasonRank(season string) int {
	switch season {
	case "spring":
		return 0
	case "fall":
		return 1
	}
	return 2
}

// The two ends of a semester at 23:59:59.999 in Atlanta. May 31 always falls in
// daylight time and Dec 31 in standard time, so each boundary has one fixed
// offset.
func springEnd(year int) time.Time {
	return time.Date(year, time.May, 31, 23, 59, 59, 999_000_000, time.FixedZone("EDT", -4*3600))
}

func fallEnd(year int) time.Time {
	return time.Date(year, time.December, 31, 23, 59, 59, 999_000_000, time.FixedZone("EST", -5*3600))
}

// SemesterEndDate is the end of the semester a date falls in: spring at the end
// of May, fall at the end of December, the same boundary CurrentTerm draws. It is
// always strictly after the date given, so renewing early lands on the next
// semester's end.
//
// The last six hours of a semester count as the next one. Renewals start from the
// stored end date, and memberships written before this was Eastern end on the UTC
// boundary, four or five hours short of these: without the margin, renewing one
// bought those few hours instead of a semester. It also keeps a purchase on the
// last evening from buying a few hours.
func SemesterEndDate(from time.Time) time.Time {
	year := from.In(jstime.Eastern).Year()
	const margin = 6 * time.Hour
	switch {
	case from.Before(springEnd(year).Add(-margin)):
		return springEnd(year)
	case from.Before(fallEnd(year).Add(-margin)):
		return fallEnd(year)
	}
	return springEnd(year + 1)
}
