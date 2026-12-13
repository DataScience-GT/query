package judging

import (
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// collator is the order String.prototype.localeCompare gives under the root locale,
// which is what the labels on the judging pages were sorted by: ICU's CLDR root
// collation at tertiary strength, punctuation counted, lower case before upper.
// A Collator keeps scratch buffers, so calls share it under a lock.
var (
	collatorMu sync.Mutex
	collator   = collate.New(language.Und)
)

// localeCompare is a.localeCompare(b), as -1, 0 or 1.
func localeCompare(a, b string) int {
	collatorMu.Lock()
	defer collatorMu.Unlock()
	return collator.CompareString(a, b)
}
