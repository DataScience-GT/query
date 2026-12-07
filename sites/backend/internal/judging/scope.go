// Package judging holds what every part of judging shares: the challenge tree,
// the edition's config, when a judge may write, rooms and their QR links, the
// desk principal, the claims that tie a project's team to portal accounts, the
// organiser's checklist, a hacker's itinerary and the notices judging sends. It
// ports packages/api/src/services/judging/{scope,config,timing,room-link,rooms,
// principal,appointment-status,claims,checklist,itinerary,notify}.ts.
//
// Errors a caller may read come from rpc.Refuse with the code the tRPC error had.
// Nothing here begins a transaction unless it says so: a function that takes a
// dbq.DBTX works on the pool or on the caller's transaction alike.
package judging

import (
	"slices"
	"strings"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
)

// A challenge is judged the way its root is: one of these modes.
const (
	ModeScheduled   = "scheduled"
	ModeUnscheduled = "unscheduled"
	ModeRemote      = "remote"
)

// Challenges form a shallow tree: a group (say "MLH Challenges") holds child
// challenges, and a child is judged the way its root is. Rooms serve a root, and
// guest judges are locked to their room's challenge and everything below it.
// These helpers read the tree from an edition's challenge list.

// RootOf is the top of the tree that id sits in: itself when it has no parent.
// It is nil when id is not in the list, or when the parent links loop. A parent
// that is not in the list counts as no parent.
func RootOf(challenges []dbq.JudgingChallenge, id string) *dbq.JudgingChallenge {
	byID := make(map[string]*dbq.JudgingChallenge, len(challenges))
	for i := range challenges {
		byID[challenges[i].ID] = &challenges[i]
	}
	current := byID[id]
	seen := map[string]bool{}
	for current != nil {
		if seen[current.ID] {
			return nil
		}
		seen[current.ID] = true
		if current.ParentID == nil || byID[*current.ParentID] == nil {
			return current
		}
		current = byID[*current.ParentID]
	}
	return nil
}

// IsSponsorChallenge is every challenge but the general ones. The schedule and
// the judge desk both read the flag this way.
func IsSponsorChallenge(c dbq.JudgingChallenge) bool { return !c.IsGeneral }

// EffectiveMode is how a challenge is judged: always its root's mode. It is ""
// when the challenge is unknown.
func EffectiveMode(challenges []dbq.JudgingChallenge, id string) string {
	if root := RootOf(challenges, id); root != nil {
		return root.Mode
	}
	return ""
}

// DescendantsOf is every challenge below id (children, their children, ...), not
// id itself, in list order within each level.
func DescendantsOf(challenges []dbq.JudgingChallenge, id string) []dbq.JudgingChallenge {
	var found []dbq.JudgingChallenge
	seen := map[string]bool{id: true}
	frontier := []string{id}
	for len(frontier) > 0 {
		parents := frontier
		frontier = nil
		for _, c := range challenges {
			if c.ParentID != nil && slices.Contains(parents, *c.ParentID) && !seen[c.ID] {
				seen[c.ID] = true
				found = append(found, c)
				frontier = append(frontier, c.ID)
			}
		}
	}
	return found
}

// NormalizeLabel is a label as stored: trimmed, runs of whitespace collapsed to
// one space.
func NormalizeLabel(label string) string {
	return strings.Join(strings.FieldsFunc(label, isSpace), " ")
}

// SameLabel reports whether two labels name the same challenge, ignoring case and
// spacing.
func SameLabel(a, b string) bool {
	return strings.EqualFold(NormalizeLabel(a), NormalizeLabel(b))
}

// isSpace is what JavaScript's \s and trim() call white space: not unicode.IsSpace,
// which keeps U+FEFF out and lets U+0085 in.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return 0x2000 <= r && r <= 0x200A
}
