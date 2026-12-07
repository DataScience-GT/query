// ports: none, new in the Go backend
package migrate

import (
	"strings"
	"testing"
)

func TestDiffListsWhatIsInOnlyOneSide(t *testing.T) {
	t.Parallel()
	base := []string{"col a.x int4", "col a.y text", "idx a.a_pkey"}
	if got := diff(base, []string{"idx a.a_pkey", "col a.y text", "col a.x int4"}); got != "" {
		t.Errorf("the same lines in another order differ: %q", got)
	}
	got := diff(base, []string{"col a.x int8", "col a.y text", "idx a.a_pkey", "col a.z text"})
	want := "- col a.x int4\n+ col a.x int8\n+ col a.z text\n"
	if got != want {
		t.Errorf("diff = %q, want %q", got, want)
	}
	if got := diff(base, nil); strings.Count(got, "\n") != 3 || strings.Contains(got, "+") {
		t.Errorf("diff against nothing = %q, want the three lines as `-`", got)
	}
}
