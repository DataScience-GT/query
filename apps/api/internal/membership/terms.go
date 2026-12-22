package membership

import (
	"fmt"
	"strings"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
)

// SplitName is a first and last name from one string, split on white space. The
// last name is every later word, and a missing part is "Member". Exported so no
// caller hand-rolls it: a copy once lost a backslash and split on the letter
// "s", storing "Chris Smith" as "Chri" and " Smith".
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

// CurrentTerm is the bootcamp semester of now, such as "2026-spring". A
// membership is a year and a bootcamp is a semester, so they cannot share an
// expiry. The year splits at the end of May in Atlanta, and summer counts as
// fall. The server runs in UTC, where 8pm Eastern on May 31 is already June and
// would file an evening sign-up under fall.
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
