package judgingschedule

import (
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// The order the TypeScript sorted names by. A Collator keeps scratch buffers,
// so calls share it under a lock.
var (
	mu sync.Mutex
	// numbered is a.localeCompare(b, "en", { numeric: true }): digit runs compare as
	// numbers, so Table 2 comes before Table 10.
	numbered = collate.New(language.English, collate.Numeric)
)

func numericCompare(a, b string) int {
	mu.Lock()
	defer mu.Unlock()
	return numbered.CompareString(a, b)
}
