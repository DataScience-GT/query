// ports: packages/api/src/services/judging/deliberation.test.ts
package grade_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

func TestIsReordering(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		current, requested []string
		want               bool
	}{
		"accepts the same ids in any order": {[]string{"a", "b", "c"}, []string{"c", "a", "b"}, true},
		"accepts nothing":                   {nil, nil, true},
		"refuses a list missing a row":      {[]string{"a", "b", "c"}, []string{"a", "b"}, false},
		"refuses an extra one":              {[]string{"a", "b"}, []string{"a", "b", "c"}, false},
		"refuses a stranger":                {[]string{"a", "b"}, []string{"a", "x"}, false},
		"refuses a repeated id":             {[]string{"a", "b"}, []string{"a", "a"}, false},
	} {
		if got := grade.IsReordering(c.current, c.requested); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestNextOrder(t *testing.T) {
	t.Parallel()
	// Starts at zero and goes one past the highest.
	for _, c := range []struct {
		orders []int32
		want   int32
	}{{nil, 0}, {[]int32{0, 1, 2}, 3}, {[]int32{4, 0, 7}, 8}} {
		if got := grade.NextOrder(c.orders); got != c.want {
			t.Errorf("NextOrder(%v) = %d", c.orders, got)
		}
	}
}

type section struct {
	id    string
	order int32
}

type entryRow struct {
	id, sectionID string
	order         int32
}

func groupIDs(sections []section, entries []entryRow) []string {
	var out []string
	for _, g := range grade.GroupSections(sections, entries,
		func(s section) (string, int32) { return s.id, s.order },
		func(e entryRow) (string, int32) { return e.sectionID, e.order }) {
		ids := []string{}
		for _, e := range g.Entries {
			ids = append(ids, e.id)
		}
		out = append(out, fmt.Sprintf("%s %v", g.Section.id, ids))
	}
	return out
}

func TestGroupSections(t *testing.T) {
	t.Parallel()
	t.Run("nests entries under their section, both in display order", func(t *testing.T) {
		got := groupIDs(
			[]section{{"maybe", 1}, {"top", 0}, {"empty", 2}},
			[]entryRow{{"e1", "top", 1}, {"e2", "maybe", 0}, {"e3", "top", 0}})
		if want := []string{"top [e3 e1]", "maybe [e2]", "empty []"}; !slices.Equal(got, want) {
			t.Errorf("got %v", got)
		}
	})

	t.Run("keeps input order for ties and leaves the input alone", func(t *testing.T) {
		sections := []section{{"b", 0}, {"a", 0}}
		if got := groupIDs(sections, nil); !slices.Equal(got, []string{"b []", "a []"}) {
			t.Errorf("got %v", got)
		}
		if sections[0].id != "b" || sections[1].id != "a" {
			t.Error("input changed")
		}
	})
}
