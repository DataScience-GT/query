package grade

import "slices"

// A judge's private shortlist: sections they name ("Top three", "Maybe"), each
// holding projects they have finished judging, with a note apiece. Pure helpers for
// ordering; the desk does the reads and writes.

// IsReordering says whether requested is a reordering of current: the same ids, each
// once. A list from a stale screen (a row added or removed in another tab) is not,
// and is refused rather than half-applied.
func IsReordering(current, requested []string) bool {
	if len(current) != len(requested) {
		return false
	}
	remaining := make(map[string]bool, len(current))
	for _, id := range current {
		remaining[id] = true
	}
	for _, id := range requested {
		if !remaining[id] {
			return false
		}
		delete(remaining, id)
	}
	return len(remaining) == 0
}

// NextOrder is the display order for a row appended after rows holding orders.
func NextOrder(orders []int32) int32 {
	highest := int32(-1)
	for _, order := range orders {
		highest = max(highest, order)
	}
	return highest + 1
}

// Group is a section with its entries.
type Group[S, E any] struct {
	Section S
	Entries []E
}

// GroupSections nests entries under their section, both by display order; ties keep
// input order. section and entry read a row's id and display order, and an entry's
// section id.
func GroupSections[S, E any](sections []S, entries []E, section func(S) (id string, order int32), entry func(E) (sectionID string, order int32)) []Group[S, E] {
	sorted := slices.Clone(sections)
	slices.SortStableFunc(sorted, func(a, b S) int {
		_, oa := section(a)
		_, ob := section(b)
		return int(oa) - int(ob)
	})

	groups := make([]Group[S, E], len(sorted))
	for i, s := range sorted {
		id, _ := section(s)
		own := []E{}
		for _, e := range entries {
			if sectionID, _ := entry(e); sectionID == id {
				own = append(own, e)
			}
		}
		slices.SortStableFunc(own, func(a, b E) int {
			_, oa := entry(a)
			_, ob := entry(b)
			return int(oa) - int(ob)
		})
		groups[i] = Group[S, E]{Section: s, Entries: own}
	}
	return groups
}
