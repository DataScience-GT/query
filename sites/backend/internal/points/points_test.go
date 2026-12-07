// ports: packages/api/src/services/points.test.ts (the pure rules)
package points_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/points"
)

func TestBalanceOf(t *testing.T) {
	for name, tc := range map[string]struct {
		in   points.Totals
		want points.Balance
	}{
		"earns from events and adjustments and spends from purchases": {points.Totals{Awarded: 100, Adjusted: 20, Spent: 30}, points.Balance{Earned: 120, Spent: 30, Available: 90}},
		"never offers negative spending power after a deduction":      {points.Totals{Awarded: 50, Adjusted: -40, Spent: 30}, points.Balance{Earned: 10, Spent: 30, Available: 0}},
		"keeps a negative earned total as it is":                      {points.Totals{Adjusted: -5}, points.Balance{Earned: -5}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := points.BalanceOf(tc.in); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestStoreStock(t *testing.T) {
	stock := func(n int32) *int32 { return &n }
	t.Run("counts tracked stock against the quantity", func(t *testing.T) {
		if !points.CanSupply(points.Stocked{Stock: stock(3)}, 3) || points.CanSupply(points.Stocked{Stock: stock(3)}, 4) {
			t.Error("tracked stock is counted against the quantity")
		}
		if !points.IsSoldOut(points.Stocked{Stock: stock(0)}) {
			t.Error("a count of zero is sold out")
		}
	})
	t.Run("ignores the switch while stock is counted", func(t *testing.T) {
		if !points.CanSupply(points.Stocked{Stock: stock(2), SoldOut: true}, 1) {
			t.Error("the switch does not matter while stock is counted")
		}
	})
	t.Run("uses the switch when nobody counts", func(t *testing.T) {
		if !points.CanSupply(points.Stocked{}, 500) || points.CanSupply(points.Stocked{SoldOut: true}, 1) || !points.IsSoldOut(points.Stocked{SoldOut: true}) {
			t.Error("with no count, the switch decides")
		}
	})
	t.Run("says how many more points an item needs", func(t *testing.T) {
		if points.Short(50, 20) != 30 || points.Short(50, 50) != 0 || points.Short(0, 0) != 0 {
			t.Error("wrong shortfall")
		}
	})
}

func TestNames(t *testing.T) {
	str := func(s string) *string { return &s }
	t.Run("uses the registration's names when present", func(t *testing.T) {
		if got := points.PersonName(str(" Ada "), str("Lovelace"), str("x y")); got != (points.Name{First: "Ada", Last: "Lovelace"}) {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("splits the account name when the registration has none", func(t *testing.T) {
		if got := points.PersonName(nil, nil, str("Grace  Brewster Hopper")); got != (points.Name{First: "Grace", Last: "Brewster Hopper"}) {
			t.Errorf("got %+v", got)
		}
		if got := points.PersonName(str(""), nil, nil); got != (points.Name{}) {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("shows first name and last initial on the leaderboard", func(t *testing.T) {
		for in, want := range map[points.Name]string{
			{First: "Ada", Last: "lovelace"}: "Ada L.",
			{First: "Ada"}:                   "Ada",
			{Last: "Lovelace"}:               "L.",
			{}:                               "Hacker",
		} {
			if got := points.LeaderboardName(in); got != want {
				t.Errorf("%+v: got %q, want %q", in, got, want)
			}
		}
	})
	t.Run("takes a whole character for the initial", func(t *testing.T) {
		if got := points.LeaderboardName(points.Name{First: "Zoë", Last: "Ölund"}); got != "Zoë Ö." {
			t.Errorf("got %q", got)
		}
	})
	t.Run("falls back when a full name is blank", func(t *testing.T) {
		if got := points.FullName(points.Name{First: "Ada", Last: "Lovelace"}, "a@x.io"); got != "Ada Lovelace" {
			t.Errorf("got %q", got)
		}
		if got := points.FullName(points.Name{}, "a@x.io"); got != "a@x.io" {
			t.Errorf("got %q", got)
		}
	})
}

func TestRankLeaderboard(t *testing.T) {
	row := func(id, last string, earned int32) points.Ranked {
		return points.Ranked{ID: id, Name: points.Name{Last: last}, Balance: points.Balance{Earned: earned}}
	}
	ids := func(rows []points.Ranked) []string {
		var out []string
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	t.Run("orders by points, then last name, then id", func(t *testing.T) {
		ranked := points.RankLeaderboard([]points.Ranked{row("c", "Zed", 10), row("b", "Adams", 10), row("a", "Adams", 10), row("d", "Young", 40)})
		if got := ids(ranked); !slices.Equal(got, []string{"d", "a", "b", "c"}) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("gives ties the same rank and skips the next", func(t *testing.T) {
		ranked := points.RankLeaderboard([]points.Ranked{row("a", "A", 50), row("b", "B", 30), row("c", "C", 30), row("d", "D", 10)})
		var got []int
		for _, r := range ranked {
			got = append(got, r.Rank)
		}
		if !slices.Equal(got, []int{1, 2, 2, 4}) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("compares last names without regard to case", func(t *testing.T) {
		if got := ids(points.RankLeaderboard([]points.Ranked{row("a", "zed", 0), row("b", "Adams", 0)})); !slices.Equal(got, []string{"b", "a"}) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("does not reorder its input", func(t *testing.T) {
		in := []points.Ranked{row("a", "A", 1), row("b", "B", 2)}
		points.RankLeaderboard(in)
		if got := ids(in); !slices.Equal(got, []string{"a", "b"}) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("handles an empty board", func(t *testing.T) {
		if got := points.RankLeaderboard(nil); len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})
}

func TestCheckInCodes(t *testing.T) {
	t.Run("leaves out the characters people misread", func(t *testing.T) {
		for _, ch := range "0O1IL" {
			if strings.ContainsRune(points.CodeAlphabet, ch) {
				t.Errorf("the alphabet has %q", ch)
			}
		}
		seen := map[rune]bool{}
		for _, ch := range points.CodeAlphabet {
			if seen[ch] {
				t.Errorf("the alphabet repeats %q", ch)
			}
			seen[ch] = true
		}
	})
	t.Run("draws six characters from the alphabet", func(t *testing.T) {
		for range 200 {
			code := points.GenerateCode(nil)
			if len(code) != points.CodeLength {
				t.Fatalf("code %q is not %d long", code, points.CodeLength)
			}
			for _, ch := range code {
				if !strings.ContainsRune(points.CodeAlphabet, ch) {
					t.Fatalf("code %q has %q", code, ch)
				}
			}
		}
	})
	t.Run("maps each draw to one character", func(t *testing.T) {
		draws := []int{0, 1, 2, 3, 4, len(points.CodeAlphabet) - 1}
		code := points.GenerateCode(func(int) int { d := draws[0]; draws = draws[1:]; return d })
		if want := points.CodeAlphabet[:5] + points.CodeAlphabet[len(points.CodeAlphabet)-1:]; code != want {
			t.Errorf("got %q, want %q", code, want)
		}
	})
	t.Run("asks for draws over the whole alphabet", func(t *testing.T) {
		var bounds []int
		points.GenerateCode(func(max int) int { bounds = append(bounds, max); return 0 })
		if len(bounds) != points.CodeLength {
			t.Fatalf("got %d draws", len(bounds))
		}
		for _, b := range bounds {
			if b != len(points.CodeAlphabet) {
				t.Errorf("bound %d", b)
			}
		}
	})
	t.Run("forgives case, spaces and dashes in what was typed", func(t *testing.T) {
		if points.NormalizeCode("k7m pq2") != "K7MPQ2" || points.NormalizeCode(" K7M-PQ2 ") != "K7MPQ2" {
			t.Error("did not forgive")
		}
	})
	t.Run("refuses anything that cannot be a code", func(t *testing.T) {
		// O, 0, I, 1 and L are never issued, so a code holding one is a typo.
		for _, raw := range []string{"", "K7MPQ", "K7MPQ22", "K7MPQO", "K7MPQ0", "K7MPQ1", "K7MPQL", "K7MPQ!"} {
			if got := points.NormalizeCode(raw); got != "" {
				t.Errorf("%q gave %q", raw, got)
			}
		}
	})
	t.Run("uppercases the way JavaScript does", func(t *testing.T) {
		// "ß".toUpperCase() is "SS", so five typed characters can be a six-character code.
		if got := points.NormalizeCode("ßk7mp"); got != "SSK7MP" {
			t.Errorf("got %q", got)
		}
	})
}

func TestSelfCheckInWindow(t *testing.T) {
	start := time.Date(2026, 10, 10, 18, 0, 0, 0, time.UTC)
	end := time.Date(2026, 10, 10, 19, 0, 0, 0, time.UTC)
	at := func(iso string) string {
		now, err := time.Parse(time.RFC3339Nano, iso)
		if err != nil {
			t.Fatal(err)
		}
		return points.SelfCheckInWindow(start, end, now)
	}
	t.Run("opens fifteen minutes before the start", func(t *testing.T) {
		if got := at("2026-10-10T17:44:59.999Z"); got != points.WindowEarly {
			t.Errorf("got %s", got)
		}
		if got := at("2026-10-10T17:45:00Z"); got != points.WindowOpen {
			t.Errorf("got %s", got)
		}
	})
	t.Run("stays open through the end", func(t *testing.T) {
		for iso, want := range map[string]string{
			"2026-10-10T18:30:00Z":     points.WindowOpen,
			"2026-10-10T19:00:00Z":     points.WindowOpen,
			"2026-10-10T19:00:00.001Z": points.WindowEnded,
		} {
			if got := at(iso); got != want {
				t.Errorf("%s: got %s, want %s", iso, got, want)
			}
		}
	})
}

const minute = time.Minute

func TestAttendanceConflict(t *testing.T) {
	t0 := time.Date(2026, 10, 10, 18, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * minute) }
	ev := func(id string, startMin, endMin int, typ ...string) points.Event {
		e := points.Event{ID: id, Type: "workshop", Start: at(startMin), End: at(endMin)}
		if len(typ) > 0 {
			e.Type = typ[0]
		}
		return e
	}
	// An earlier check-in. Defaults to long ago, so only the overlap rule can fire
	// unless a test says otherwise.
	attended := func(id string, startMin, endMin, checkedInMin int, typ, name string) points.Earlier {
		e := ev(id, startMin, endMin, typ)
		e.Name = name
		return points.Earlier{Event: e, CheckedInAt: at(checkedInMin)}
	}
	long := -600

	t.Run("allows a first check-in", func(t *testing.T) {
		if c := points.AttendanceConflict(ev("a", 0, 60), nil, at(0)); c != nil {
			t.Errorf("got %+v", c)
		}
	})
	t.Run("refuses an event that runs at the same time as one already attended", func(t *testing.T) {
		bny := attended("bny", 0, 60, long, "workshop", "BNY Workshop")
		c := points.AttendanceConflict(ev("fs", 30, 90), []points.Earlier{bny}, at(30))
		if want := (points.Conflict{Rule: points.RuleOverlap, OtherID: "bny", OtherName: "BNY Workshop"}); c == nil || *c != want {
			t.Errorf("got %+v", c)
		}
		// Contained and containing count too.
		for _, e := range []points.Event{ev("fs", 10, 20), ev("fs", -30, 120)} {
			if c := points.AttendanceConflict(e, []points.Earlier{bny}, at(30)); c == nil || c.Rule != points.RuleOverlap {
				t.Errorf("%v: got %+v", e.ID, c)
			}
		}
	})
	t.Run("lets back-to-back events through", func(t *testing.T) {
		first := attended("a", 0, 60, long, "workshop", "")
		if c := points.AttendanceConflict(ev("b", 60, 120), []points.Earlier{first}, at(60)); c != nil {
			t.Errorf("got %+v", c)
		}
		second := attended("c", 60, 120, long, "workshop", "")
		if c := points.AttendanceConflict(ev("d", 0, 60), []points.Earlier{second}, at(30)); c != nil {
			t.Errorf("got %+v", c)
		}
	})
	t.Run("refuses a second check-in 29 minutes after the first and allows it at 30", func(t *testing.T) {
		first := attended("a", 0, 60, 0, "workshop", "Workshop")
		// Back-to-back events, so only the gap is in play.
		next := ev("b", 60, 120)
		c := points.AttendanceConflict(next, []points.Earlier{first}, at(29))
		if want := (points.Conflict{Rule: points.RuleTooSoon, OtherID: "a", OtherName: "Workshop", MinutesAgo: 29}); c == nil || *c != want {
			t.Errorf("got %+v", c)
		}
		if c := points.AttendanceConflict(next, []points.Earlier{first}, at(30)); c != nil {
			t.Errorf("got %+v", c)
		}
		if points.GapBetweenEvents != 30*minute {
			t.Error("the gap is 30 minutes")
		}
	})
	t.Run("reports whole minutes, zero for a check-in just now", func(t *testing.T) {
		first := attended("a", 0, 60, 0, "workshop", "")
		next := ev("b", 60, 120)
		if c := points.AttendanceConflict(next, []points.Earlier{first}, t0.Add(59*time.Second)); c == nil || c.MinutesAgo != 0 {
			t.Errorf("got %+v", c)
		}
		if c := points.AttendanceConflict(next, []points.Earlier{first}, t0.Add(61*time.Second)); c == nil || c.MinutesAgo != 1 {
			t.Errorf("got %+v", c)
		}
	})
	t.Run("does not report a negative wait when the clock is behind the database", func(t *testing.T) {
		first := attended("a", 0, 60, 1, "workshop", "")
		if c := points.AttendanceConflict(ev("b", 60, 120), []points.Earlier{first}, at(0)); c == nil || c.MinutesAgo != 0 {
			t.Errorf("got %+v", c)
		}
	})
	t.Run("names the most recent check-in when several are too recent", func(t *testing.T) {
		older := attended("a", 0, 10, 0, "workshop", "Older")
		newer := attended("b", 20, 30, 10, "workshop", "Newer")
		want := points.Conflict{Rule: points.RuleTooSoon, OtherID: "b", OtherName: "Newer", MinutesAgo: 10}
		for _, order := range [][]points.Earlier{{newer, older}, {older, newer}} {
			if c := points.AttendanceConflict(ev("c", 60, 90), order, at(20)); c == nil || *c != want {
				t.Errorf("got %+v", c)
			}
		}
	})
	t.Run("does not block a meal, and a meal does not block anything", func(t *testing.T) {
		workshop := attended("w", 0, 60, 0, "workshop", "")
		if c := points.AttendanceConflict(ev("lunch", 10, 50, "meal"), []points.Earlier{workshop}, at(10)); c != nil {
			t.Errorf("got %+v", c)
		}
		lunch := attended("lunch", 0, 60, 0, "meal", "")
		if c := points.AttendanceConflict(ev("w", 10, 50), []points.Earlier{lunch}, at(10)); c != nil {
			t.Errorf("got %+v", c)
		}
	})
	t.Run("ignores the same event, which the unique index handles", func(t *testing.T) {
		same := attended("a", 0, 60, 0, "workshop", "")
		if c := points.AttendanceConflict(ev("a", 0, 60), []points.Earlier{same}, at(5)); c != nil {
			t.Errorf("got %+v", c)
		}
		// A check-in elsewhere since then does not turn a repeat into "too soon":
		// the true answer is still "already checked in".
		since := attended("b", 60, 120, 50, "workshop", "")
		if c := points.AttendanceConflict(ev("a", 0, 60), []points.Earlier{same, since}, at(55)); c != nil {
			t.Errorf("got %+v", c)
		}
	})
	t.Run("reports an overlap before a recent check-in", func(t *testing.T) {
		overlapping := attended("a", 0, 60, 10, "workshop", "Overlaps")
		recent := attended("b", -120, -90, 14, "workshop", "Recent")
		c := points.AttendanceConflict(ev("c", 30, 90), []points.Earlier{recent, overlapping}, at(15))
		if want := (points.Conflict{Rule: points.RuleOverlap, OtherID: "a", OtherName: "Overlaps"}); c == nil || *c != want {
			t.Errorf("got %+v", c)
		}
	})
}

func TestConflictMessage(t *testing.T) {
	attempt := func(method string) points.Attempt {
		return points.Attempt{Event: points.Event{Name: "Full Sail Fireside"}, Participant: points.ParticipantRef{Name: "Ada Lovelace"}, Method: method}
	}
	overlap := &points.Conflict{Rule: points.RuleOverlap, OtherID: "bny", OtherName: "BNY Workshop"}
	soon := func(minutesAgo int) *points.Conflict {
		return &points.Conflict{Rule: points.RuleTooSoon, OtherID: "bny", OtherName: "BNY Workshop", MinutesAgo: minutesAgo}
	}
	check := func(t *testing.T, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("got  %q\nwant %q", got, want)
		}
	}

	t.Run("speaks to the hacker who entered the code about an overlap", func(t *testing.T) {
		check(t, points.ConflictMessage(attempt("code"), overlap),
			"You're already checked into BNY Workshop, which runs at the same time as Full Sail Fireside. You can check into one event at a time.")
	})
	t.Run("tells staff to remove the participant from the other event", func(t *testing.T) {
		for _, method := range []string{"scan", "manual"} {
			check(t, points.ConflictMessage(attempt(method), overlap),
				"Ada Lovelace is already checked into BNY Workshop, which runs at the same time as Full Sail Fireside. If that was a mistake, remove them from BNY Workshop first.")
		}
	})
	t.Run("tells the hacker how long to wait", func(t *testing.T) {
		check(t, points.ConflictMessage(attempt("code"), soon(12)),
			"You checked into BNY Workshop 12 minutes ago. Event check-ins have to be at least 30 minutes apart, so try again in 18 minutes.")
	})
	t.Run("tells staff the same without a countdown", func(t *testing.T) {
		for _, method := range []string{"scan", "manual"} {
			check(t, points.ConflictMessage(attempt(method), soon(12)),
				"Ada Lovelace checked into BNY Workshop 12 minutes ago. Event check-ins have to be at least 30 minutes apart. If that was a mistake, remove them from BNY Workshop first.")
		}
	})
	t.Run("uses singular wording at one minute", func(t *testing.T) {
		check(t, points.ConflictMessage(attempt("code"), soon(1)),
			"You checked into BNY Workshop 1 minute ago. Event check-ins have to be at least 30 minutes apart, so try again in 29 minutes.")
		if got := points.ConflictMessage(attempt("code"), soon(29)); !strings.Contains(got, "so try again in 1 minute.") {
			t.Errorf("got %q", got)
		}
	})
	t.Run("says less than a minute for zero", func(t *testing.T) {
		check(t, points.ConflictMessage(attempt("code"), soon(0)),
			"You checked into BNY Workshop less than a minute ago. Event check-ins have to be at least 30 minutes apart, so try again in 30 minutes.")
		if got := points.ConflictMessage(attempt("manual"), soon(0)); !strings.Contains(got, "checked into BNY Workshop less than a minute ago.") {
			t.Errorf("got %q", got)
		}
	})
}

func TestAlreadyCheckedInMessage(t *testing.T) {
	// ports: "words the duplicate the same way for every staff path"
	for _, method := range []string{"scan", "manual"} {
		in := points.Attempt{Event: points.Event{Name: "Lunch"}, Participant: points.ParticipantRef{Name: "Ada Lovelace"}, Method: method}
		if got := points.AlreadyCheckedInMessage(in); got != "Ada Lovelace is already checked into Lunch." {
			t.Errorf("%s: got %q", method, got)
		}
	}
}
