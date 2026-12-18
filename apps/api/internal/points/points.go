// Package points is the hackathon points ledger and the rules around it: what a
// balance is made of, the store's stock rules, how people are named and ranked,
// event check-in codes, and the one writer of attendance rows. It ports
// packages/api/src/services/points.ts.
//
// No balance is stored anywhere. Every number here is a sum over the rows that
// explain it (attendance awards, staff adjustments, purchases that were not
// voided), so the arithmetic lives in one place and every reader goes through it.
//
// Errors a caller may read come from rpc.Refuse with the code the tRPC error had.
package points

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/DataScience-GT/query/apps/api/internal/jstext"
)

// Totals are the three sums a balance is made of.
type Totals struct {
	// Awarded is event points, as copied onto each attendance row.
	Awarded int32
	// Adjusted is staff adjustments, either sign.
	Adjusted int32
	// Spent is purchases that have not been voided.
	Spent int32
}

// Balance is what a participant has earned, spent and may still spend.
type Balance struct{ Earned, Spent, Available int32 }

// BalanceOf turns the sums into a balance. A deduction after a purchase can leave
// spending above what was earned: the purchase stands, and there is simply
// nothing left to spend.
func BalanceOf(t Totals) Balance {
	earned := t.Awarded + t.Adjusted
	return Balance{Earned: earned, Spent: t.Spent, Available: max(0, earned-t.Spent)}
}

// Stocked is what decides whether a store item can be sold. A nil Stock means
// nobody is counting, and then SoldOut decides.
type Stocked struct {
	Stock   *int32
	SoldOut bool
}

// CanSupply says the shelf holds quantity.
func CanSupply(item Stocked, quantity int32) bool {
	if item.Stock == nil {
		return !item.SoldOut
	}
	return *item.Stock >= quantity
}

// IsSoldOut is gone, whether counted down to zero or switched off by hand.
func IsSoldOut(item Stocked) bool { return !CanSupply(item, 1) }

// Short is the "N more points" a hacker needs before they can afford something.
func Short(price, available int32) int32 { return max(0, price-available) }

// Name is a person's first and last name.
type Name struct{ First, Last string }

// PersonName is the first and last name from the registration, or split from the
// account name when the registration left them blank.
func PersonName(first, last, account *string) Name {
	if f := trimmed(first); f != "" {
		return Name{First: f, Last: trimmed(last)}
	}
	words := jstext.Fields(trimmed(account))
	if len(words) == 0 {
		return Name{}
	}
	return Name{First: words[0], Last: strings.Join(words[1:], " ")}
}

func trimmed(s *string) string {
	if s == nil {
		return ""
	}
	return jstext.Trim(*s)
}

// upper is String.prototype.toUpperCase, which maps a character such as "ß" to
// "SS" where Go's unicode.ToUpper leaves it.
var upper = cases.Upper(language.Und)

// LeaderboardName is "Ada L.", what other hackers see on the leaderboard.
func LeaderboardName(n Name) string {
	initial := ""
	if r, size := utf8.DecodeRuneInString(n.Last); size > 0 {
		initial = upper.String(string(r)) + "."
	}
	switch {
	case n.First == "" && initial != "":
		return initial
	case n.First == "":
		return "Hacker"
	case initial != "":
		return n.First + " " + initial
	}
	return n.First
}

// FullName is for staff screens and purchase snapshots: both names, or fallback
// when they are blank.
func FullName(n Name, fallback string) string {
	return cmp.Or(jstext.Trim(n.First+" "+n.Last), fallback)
}

// Ranked is a participant on the leaderboard.
type Ranked struct {
	ID, UserID, Email string
	Name              Name
	Balance           Balance
	// Rank is 1 for the most points. Equal points share a rank and the next rank
	// skips (1, 1, 3).
	Rank int
}

// newBaseOrder is localeCompare(b, "en", { sensitivity: "base" }): case and
// accents do not count. A Collator keeps scratch buffers and is not safe for
// concurrent use, so each sort makes its own.
func newBaseOrder() *collate.Collator {
	return collate.New(language.English, collate.Loose)
}

// RankLeaderboard is the rows highest earned first, then by last name, then by id
// so the order never shuffles between polls. It does not reorder its input.
func RankLeaderboard(rows []Ranked) []Ranked {
	baseOrder := newBaseOrder()
	sorted := slices.SortedFunc(slices.Values(rows), func(a, b Ranked) int {
		return cmp.Or(
			cmp.Compare(b.Balance.Earned, a.Balance.Earned),
			baseOrder.CompareString(a.Name.Last, b.Name.Last),
			strings.Compare(a.ID, b.ID),
		)
	})
	for i := range sorted {
		if i > 0 && sorted[i-1].Balance.Earned == sorted[i].Balance.Earned {
			sorted[i].Rank = sorted[i-1].Rank
		} else {
			sorted[i].Rank = i + 1
		}
	}
	return sorted
}
