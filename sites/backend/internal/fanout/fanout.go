// Package fanout runs a mail loop a bounded number of sends at once. It ports
// packages/api/src/services/fanout.ts.
package fanout

import (
	"strconv"
	"sync"
	"sync/atomic"
)

// ForEach runs work for every item, at most limit at a time, and returns when
// all of them are done. It is for the mail loops: the SMTP pool is five
// connections wide, but every send site that awaited one message at a time ran
// into Cloud Run's 300 s limit.
//
// work handles its own failures, as a mail loop records a bounced address and
// goes on. A panic in work does not take the process down from a goroutine of
// its own: the other runners finish, then ForEach panics with it in the caller's.
//
// stop is asked before each item is started, from every runner at once, so it
// must be safe for concurrent use. A mail loop answers true once the provider is
// out of quota: every item left would fail the same way, so none is started.
// Items already running finish. A nil stop never stops.
func ForEach[T any](items []T, limit int, work func(item T, index int), stop func() bool) {
	var next atomic.Int64
	var wg sync.WaitGroup
	var panicked atomic.Pointer[any]
	for range max(1, min(limit, len(items))) {
		wg.Go(func() {
			defer func() {
				if r := recover(); r != nil {
					panicked.CompareAndSwap(nil, &r)
				}
			}()
			for stop == nil || !stop() {
				i := int(next.Add(1)) - 1
				if i >= len(items) {
					return
				}
				work(items[i], i)
			}
		})
	}
	wg.Wait()
	if r := panicked.Load(); r != nil {
		panic(*r)
	}
}

// EmailConcurrency is the SMTP pool size, EMAIL_MAX_CONNECTIONS, five when it
// is unset; anything beyond it only queues in the pool. A misconfigured value
// must not stop the batch from sending at all, so it is never below one.
func EmailConcurrency(getenv func(string) string) int {
	n, err := strconv.Atoi(getenv("EMAIL_MAX_CONNECTIONS"))
	if err != nil {
		return 5
	}
	return max(1, n)
}
