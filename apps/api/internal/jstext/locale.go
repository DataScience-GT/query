package jstext

import (
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// root is the order String.prototype.localeCompare gives under the root locale:
// ICU's CLDR root collation at tertiary strength, punctuation counted, lower case
// before upper. A Collator keeps scratch buffers, so calls share it under a lock.
var (
	rootMu sync.Mutex
	root   = collate.New(language.Und)
)

// LocaleCompare is a.localeCompare(b), as -1, 0 or 1.
func LocaleCompare(a, b string) int {
	rootMu.Lock()
	defer rootMu.Unlock()
	return root.CompareString(a, b)
}
