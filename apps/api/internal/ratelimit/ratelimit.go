// Package ratelimit is the call limits of the service: a token bucket per caller,
// a flood guard over all of a caller's calls, and the same bucket counted across
// instances in Redis for the endpoints that are worth a round trip.
package ratelimit

import (
	"slices"
	"time"
)

// Limit is a bucket: Max tokens, refilled at Refill tokens a second.
type Limit struct{ Max, Refill float64 }

// Rate is what a call costs a caller of one kind, by what the call does.
type Rate struct {
	Limit
	Query, Mutation int
}

// The limits of the per-call guards. A signed-in caller has a bucket of 300,
// raised from 100 so that someone filling in a multi-step form is not blocked.
var (
	Public        = Rate{Limit{Max: 1000, Refill: 50}, 1, 3}
	Authenticated = Rate{Limit{Max: 300, Refill: 5}, 1, 2}
)

// TenPerHour is the bucket of the endpoints that repeat the same limit of ten an hour.
var TenPerHour = Limit{Max: 10, Refill: 10.0 / 3600}

// Result is the answer to a call that spends tokens or counts a request.
type Result struct {
	Allowed bool
	// RetryAfter is how many seconds to wait, when the call was not allowed.
	RetryAfter int
}

// seconds is d rounded up to whole seconds.
func seconds(d time.Duration) int { return int((d + time.Second - 1) / time.Second) }

// evictOldest deletes entries oldest first until m has at most max. One
// ordering pass, not one scan per eviction, and unconditional, so it cannot fail
// to make progress.
func evictOldest[V any](m map[string]V, max int, age func(V) time.Time) {
	excess := len(m) - max
	if excess <= 0 {
		return
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return age(m[a]).Compare(age(m[b])) })
	for _, k := range keys[:excess] {
		delete(m, k)
	}
}
