// ports: packages/api/src/services/fanout.test.ts
package fanout

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func seq(n int) []int {
	items := make([]int, n)
	for i := range items {
		items[i] = i
	}
	return items
}

// gauge counts how many workers are inside at once, and the most there were.
type gauge struct {
	mu        sync.Mutex
	now, peak int
}

func (g *gauge) enter() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now++
	g.peak = max(g.peak, g.now)
}

func (g *gauge) leave() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now--
}

func TestForEach(t *testing.T) {
	t.Parallel()

	t.Run("visits every item exactly once", func(t *testing.T) {
		t.Parallel()
		var mu sync.Mutex
		var seen []int
		ForEach(seq(50), 5, func(item, _ int) {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, item)
		}, nil)

		slices.Sort(seen)
		if !slices.Equal(seen, seq(50)) {
			t.Errorf("seen = %v", seen)
		}
	})

	t.Run("gives each item its index", func(t *testing.T) {
		t.Parallel()
		var wrong atomic.Int32
		ForEach([]string{"a", "b", "c"}, 2, func(item string, i int) {
			if item != "abc"[i:i+1] {
				wrong.Add(1)
			}
		}, nil)
		if wrong.Load() != 0 {
			t.Error("an item came with another's index")
		}
	})

	t.Run("runs the limit at once, and never more", func(t *testing.T) {
		t.Parallel()
		var g gauge
		arrived := make(chan struct{}, 5)
		release := make(chan struct{})
		go func() {
			// Five at once is the only way all five arrive before any is released.
			for range 5 {
				<-arrived
			}
			close(release)
		}()

		ForEach(seq(40), 5, func(item, _ int) {
			g.enter()
			if item < 5 {
				arrived <- struct{}{}
				select {
				case <-release:
				case <-time.After(10 * time.Second):
					t.Error("five did not run at once")
				}
			}
			g.leave()
		}, nil)

		if g.peak != 5 || g.now != 0 {
			t.Errorf("peak %d, still running %d, want 5 and 0", g.peak, g.now)
		}
	})

	t.Run("is faster than one at a time for the same work", func(t *testing.T) {
		t.Parallel()
		start := time.Now()
		ForEach(seq(20), 5, func(int, int) { time.Sleep(10 * time.Millisecond) }, nil)

		// 20 x 10ms serially is 200ms; five at a time is four rounds of it.
		if took := time.Since(start); took > 150*time.Millisecond {
			t.Errorf("took %v", took)
		}
	})

	t.Run("does not start a runner per item on a short list", func(t *testing.T) {
		t.Parallel()
		var g gauge
		ForEach([]int{1, 2}, 10, func(int, int) {
			g.enter()
			time.Sleep(5 * time.Millisecond)
			g.leave()
		}, nil)

		if g.peak > 2 {
			t.Errorf("peak %d", g.peak)
		}
	})

	t.Run("handles an empty list without hanging", func(t *testing.T) {
		t.Parallel()
		ForEach([]int{}, 5, func(int, int) { t.Error("worked on nothing") }, nil)
	})

	t.Run("treats a limit below one as one", func(t *testing.T) {
		t.Parallel()
		var g gauge
		ForEach([]int{1, 2, 3}, 0, func(int, int) {
			g.enter()
			time.Sleep(2 * time.Millisecond)
			g.leave()
		}, nil)

		if g.peak != 1 {
			t.Errorf("peak %d, want 1", g.peak)
		}
	})
}

func TestForEachStop(t *testing.T) {
	t.Parallel()

	t.Run("starts nothing new once told to stop, and lets running work finish", func(t *testing.T) {
		t.Parallel()
		var stop atomic.Bool
		stopped := make(chan struct{})
		var mu sync.Mutex
		var started []int
		var finished atomic.Int32

		ForEach(seq(20), 2, func(item, _ int) {
			mu.Lock()
			started = append(started, item)
			mu.Unlock()
			if item == 1 {
				stop.Store(true)
				close(stopped)
			} else {
				// Item 0 is still running when item 1 asks to stop.
				<-stopped
			}
			finished.Add(1)
		}, stop.Load)

		slices.Sort(started)
		if !slices.Equal(started, []int{0, 1}) || finished.Load() != 2 {
			t.Errorf("started %v and finished %d, want [0 1] and 2", started, finished.Load())
		}
	})

	t.Run("runs everything when it never says stop", func(t *testing.T) {
		t.Parallel()
		var n atomic.Int32
		ForEach([]int{1, 2, 3}, 2, func(int, int) { n.Add(1) }, func() bool { return false })
		if n.Load() != 3 {
			t.Errorf("worked on %d", n.Load())
		}
	})
}

func TestForEachPanic(t *testing.T) {
	t.Parallel()

	var done atomic.Int32
	defer func() {
		if r := recover(); r != "boom" {
			t.Errorf("recovered %v, want the worker's panic in the caller", r)
		}
		if done.Load() != 9 {
			t.Errorf("%d of the other 9 finished", done.Load())
		}
	}()
	ForEach(seq(10), 3, func(item, _ int) {
		if item == 4 {
			panic("boom")
		}
		done.Add(1)
	}, nil)
	t.Error("ForEach returned")
}

func TestEmailConcurrency(t *testing.T) {
	t.Parallel()
	read := func(v string) int { return EmailConcurrency(func(string) string { return v }) }

	// matches the SMTP pool size
	if got := read(""); got != 5 {
		t.Errorf("unset = %d, want 5", got)
	}
	if got := read("8"); got != 8 {
		t.Errorf("8 = %d", got)
	}
	// A misconfigured value must not stop the batch from sending at all.
	if got := read("0"); got != 1 {
		t.Errorf("0 = %d, want 1", got)
	}
	if got := read("many"); got != 5 {
		t.Errorf("many = %d, want 5", got)
	}
}
