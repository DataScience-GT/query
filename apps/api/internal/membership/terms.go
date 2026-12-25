package membership

import (
	"fmt"
	"regexp"
	"strconv"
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

// The days a semester starts on, at midnight in Atlanta.
const (
	springMonth, springDay = time.January, 5
	fallMonth, fallDay     = time.July, 25
)

// CurrentTerm is the bootcamp semester of now, such as "2026-spring". A
// membership is a year and a bootcamp is a semester, so they cannot share an
// expiry. The days are read in Atlanta, not in the server's UTC.
func CurrentTerm(now time.Time) string {
	year := now.In(jstime.Eastern).Year()
	switch {
	case now.Before(TermStart(fmt.Sprintf("%d-spring", year))):
		return fmt.Sprintf("%d-fall", year-1)
	case now.Before(TermStart(fmt.Sprintf("%d-fall", year))):
		return fmt.Sprintf("%d-spring", year)
	}
	return fmt.Sprintf("%d-fall", year)
}

// projectsLead is how long before a semester starts its club projects are
// prepared.
const projectsLead = 45 * 24 * time.Hour

// ProjectsTerm is the semester club projects are being prepared for at now: the
// one running projectsLead from now.
func ProjectsTerm(now time.Time) string { return CurrentTerm(now.Add(projectsLead)) }

// TermStart is the first instant of term, a label such as "2027-spring".
func TermStart(term string) time.Time {
	year, season := termParts(term)
	y, _ := strconv.Atoi(year)
	if season == "spring" {
		return time.Date(y, springMonth, springDay, 0, 0, 0, 0, jstime.Eastern)
	}
	return time.Date(y, fallMonth, fallDay, 0, 0, 0, 0, jstime.Eastern)
}

// MaterialTerm is the semester whose workshops term reads. Fall is taught in
// person and reads its own. Spring is the recordings of the fall before.
func MaterialTerm(term string) string {
	year, season := termParts(term)
	if season != "spring" {
		return term
	}
	y, _ := strconv.Atoi(year)
	return fmt.Sprintf("%d-fall", y-1)
}

// WeekOpens is when spring, a label such as "2027-spring", opens a week of the
// fall before: week 1 as it starts and one more every seven days. The days are
// Atlanta's, so daylight saving does not move the hour.
func WeekOpens(spring string, week int32) time.Time {
	return TermStart(spring).AddDate(0, 0, 7*(int(week)-1))
}

// TermLabel is a term as people read it, such as "Fall 2026".
func TermLabel(term string) string {
	year, season := termParts(term)
	if season == "spring" {
		return "Spring " + year
	}
	return "Fall " + year
}

var termLabelPattern = regexp.MustCompile(`^(Spring|Fall) ([0-9]{4})$`)

// ParseTermLabel is the term a label names, the reverse of TermLabel: "Spring
// 2027" is "2027-spring". ok is false for anything else.
func ParseTermLabel(label string) (term string, ok bool) {
	m := termLabelPattern.FindStringSubmatch(label)
	if m == nil {
		return "", false
	}
	return m[2] + "-" + strings.ToLower(m[1]), true
}

// NextTerm is the semester after term.
func NextTerm(term string) string {
	year, season := termParts(term)
	if season == "spring" {
		return year + "-fall"
	}
	y, _ := strconv.Atoi(year)
	return fmt.Sprintf("%d-spring", y+1)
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
