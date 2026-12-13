package jstime

import (
	"time"
	_ "time/tzdata" // the server image has no zoneinfo
)

// Eastern is the venue's time zone (VENUE_TZ in the TypeScript backend). Pages
// that decide what "today" is have to agree with the API, and the server runs in
// UTC.
var Eastern = mustLoad("America/New_York")

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// StartOfEasternDay is the instant Atlanta's current day began, in UTC. It holds
// on the 23- and 25-hour days around a DST change too: the switch is at 2am, so
// midnight itself always exists exactly once.
func StartOfEasternDay(now time.Time) time.Time {
	y, m, d := now.In(Eastern).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, Eastern).UTC()
}
