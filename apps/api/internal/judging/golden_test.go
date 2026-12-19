// ports: packages/api/src/services/judging/checklist.ts and itinerary.ts (localeCompare ordering, golden vectors)
package judging

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/jstext"
)

// golden.json holds what the TypeScript produced for these inputs: the room link
// signatures and paths, the guest token hashes, encodeURIComponent and the order
// localeCompare gives.
var golden = func() (g struct {
	Links          []struct{ Secret, LinkID, Signature, Path string }
	GuestTokens    []struct{ Token, Hash string }
	Encoded        []struct{ Value, Encoded string }
	Labels, Sorted []string
}) {
	data, err := os.ReadFile("testdata/golden.json")
	if err == nil {
		err = json.Unmarshal(data, &g)
	}
	if err != nil {
		panic(err)
	}
	return g
}()

// Labels sort as localeCompare sorts them, which orders the challenges a hacker
// sees and the rooms of an unscheduled challenge.
func TestLocaleCompareMatchesTheTypeScript(t *testing.T) {
	t.Parallel()
	got := slices.Clone(golden.Labels)
	slices.SortStableFunc(got, jstext.LocaleCompare)
	if !slices.Equal(got, golden.Sorted) {
		t.Errorf("sorted labels:\n got %q\nwant %q", got, golden.Sorted)
	}
}
