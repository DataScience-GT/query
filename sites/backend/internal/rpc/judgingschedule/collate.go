package judgingschedule

import (
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// The two orders the TypeScript sorted names by. A Collator keeps scratch buffers,
// so calls share each under a lock.
var (
	mu sync.Mutex
	// root is a.localeCompare(b): ICU's root collation at tertiary strength.
	root = collate.New(language.Und)
	// numbered is a.localeCompare(b, "en", { numeric: true }): digit runs compare as
	// numbers, so Table 2 comes before Table 10.
	numbered = collate.New(language.English, collate.Numeric)
)

func localeCompare(a, b string) int {
	mu.Lock()
	defer mu.Unlock()
	return root.CompareString(a, b)
}

func numericCompare(a, b string) int {
	mu.Lock()
	defer mu.Unlock()
	return numbered.CompareString(a, b)
}
