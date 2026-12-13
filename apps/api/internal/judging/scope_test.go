// ports: packages/api/src/services/judging/scope.test.ts
package judging_test

import (
	"slices"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

func node(id string, parent *string, mode string) dbq.JudgingChallenge {
	return dbq.JudgingChallenge{ID: id, ParentID: parent, Mode: mode}
}

// General (scheduled, no children)
// MLH Challenges (unscheduled group)
//
//	├── Best Use of MongoDB (stored as scheduled, inherits unscheduled)
//	│     └── MongoDB Atlas bonus
//	└── Best Domain Name
//
// Online (remote)
var tree = []dbq.JudgingChallenge{
	node("general", nil, "scheduled"),
	node("mlh", nil, "unscheduled"),
	node("mongo", ptr("mlh"), "scheduled"),
	node("domain", ptr("mlh"), "remote"),
	node("atlas", ptr("mongo"), "scheduled"),
	node("online", nil, "remote"),
}

func rootID(t *testing.T, challenges []dbq.JudgingChallenge, id string) string {
	t.Helper()
	if root := judging.RootOf(challenges, id); root != nil {
		return root.ID
	}
	return "<nil>"
}

func TestRootOf(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ id, want string }{
		"is the challenge itself when it has no parent": {"general", "general"},
		"walks up to the top of the tree (child)":       {"mongo", "mlh"},
		"walks up to the top of the tree (grandchild)":  {"atlas", "mlh"},
		"is nil for an id that is not in the list":      {"missing", "<nil>"},
	} {
		if got := rootID(t, tree, c.id); got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}

	orphan := []dbq.JudgingChallenge{node("a", ptr("gone"), "remote")}
	if got := rootID(t, orphan, "a"); got != "a" {
		t.Errorf("a parent that is not in the list counts as no parent: got %s", got)
	}

	loop := []dbq.JudgingChallenge{node("a", ptr("b"), "scheduled"), node("b", ptr("a"), "scheduled")}
	if got := rootID(t, loop, "a"); got != "<nil>" {
		t.Errorf("parent links that loop: got %s, want nil", got)
	}
}

func TestEffectiveMode(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ id, want string }{
		"a root's own mode (scheduled)":                                        {"general", "scheduled"},
		"a root's own mode (remote)":                                           {"online", "remote"},
		"inherited from the root, whatever the child stores (scheduled child)": {"mongo", "unscheduled"},
		"inherited (remote child)":                                             {"domain", "unscheduled"},
		"inherited (grandchild)":                                               {"atlas", "unscheduled"},
		"empty for an unknown challenge":                                       {"missing", ""},
	} {
		if got := judging.EffectiveMode(tree, c.id); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestDescendantsOf(t *testing.T) {
	t.Parallel()
	ids := func(id string) []string {
		var out []string
		for _, c := range judging.DescendantsOf(tree, id) {
			out = append(out, c.ID)
		}
		return out
	}
	if got, want := ids("mlh"), []string{"mongo", "domain", "atlas"}; !slices.Equal(got, want) {
		t.Errorf("every level below, nearest first, not the challenge itself: got %v, want %v", got, want)
	}
	if got := ids("general"); len(got) != 0 {
		t.Errorf("a leaf: got %v", got)
	}
	if got := ids("missing"); len(got) != 0 {
		t.Errorf("an unknown id: got %v", got)
	}
	if got, want := ids("mongo"), []string{"atlas"}; !slices.Equal(got, want) {
		t.Errorf("starts below a child, not at its root: got %v, want %v", got, want)
	}
}

func TestLabels(t *testing.T) {
	t.Parallel()
	if got, want := judging.NormalizeLabel("  Best   Use of\tMongoDB \n"), "Best Use of MongoDB"; got != want {
		t.Errorf("trims and collapses whitespace: got %q, want %q", got, want)
	}
	// JavaScript's white space includes U+FEFF and U+00A0.
	if got, want := judging.NormalizeLabel("\uFEFF A\u00A0\u00A0B \u3000"), "A B"; got != want {
		t.Errorf("JavaScript white space: got %q, want %q", got, want)
	}
	if !judging.SameLabel("Best Use of MongoDB", " best use  of mongodb") || !judging.SameLabel("MLH", "mlh") {
		t.Error("labels match ignoring case and spacing")
	}
	if judging.SameLabel("Best Use of MongoDB", "Best Use of Gemini") || judging.SameLabel("AI", "A I") {
		t.Error("different labels do not match")
	}
}

func TestIsSponsorChallenge(t *testing.T) {
	t.Parallel()
	if !judging.IsSponsorChallenge(dbq.JudgingChallenge{IsGeneral: false}) || judging.IsSponsorChallenge(dbq.JudgingChallenge{IsGeneral: true}) {
		t.Error("every challenge but the general ones")
	}
}
