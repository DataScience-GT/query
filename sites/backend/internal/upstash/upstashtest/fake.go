// Package upstashtest is an in-memory stand-in for the Redis the service calls.
// No network.
package upstashtest

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
)

// Mode is how a Fake answers.
type Mode int

const (
	// OK answers every command.
	OK Mode = iota
	// Down fails every command.
	Down
	// Hang never answers, until the caller's context ends.
	Hang
)

// Fake implements upstash.Redis.
type Fake struct {
	mu       sync.Mutex
	mode     Mode
	commands int
	counters map[string]int64
	streams  map[string][]upstash.Entry
	seq      int
}

// SetMode changes how the Fake answers from now on.
func (f *Fake) SetMode(m Mode) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mode = m
}

// Commands is how many commands the Fake was sent, answered or not.
func (f *Fake) Commands() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.commands
}

// gate counts a command and applies the mode. It returns with f locked and a
// nil error when the command may run.
func (f *Fake) gate(ctx context.Context) error {
	f.mu.Lock()
	f.commands++
	switch f.mode {
	case Down:
		f.mu.Unlock()
		return errors.New("fake redis down")
	case Hang:
		f.mu.Unlock()
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func (f *Fake) Incr(ctx context.Context, key string, by int, _ time.Duration) (int64, error) {
	if err := f.gate(ctx); err != nil {
		return 0, err
	}
	defer f.mu.Unlock()
	if f.counters == nil {
		f.counters = map[string]int64{}
	}
	f.counters[key] += int64(by)
	return f.counters[key], nil
}

func (f *Fake) Add(ctx context.Context, stream string, _ int, fields ...string) error {
	if err := f.gate(ctx); err != nil {
		return err
	}
	defer f.mu.Unlock()
	if f.streams == nil {
		f.streams = map[string][]upstash.Entry{}
	}
	e := upstash.Entry{ID: strconv.Itoa(1000+f.seq) + "-0", Fields: map[string]string{}}
	f.seq++
	for i := 0; i+1 < len(fields); i += 2 {
		e.Fields[fields[i]] = fields[i+1]
	}
	f.streams[stream] = append(f.streams[stream], e)
	return nil
}

func (f *Fake) Range(ctx context.Context, stream, start string, count int) ([]upstash.Entry, error) {
	if err := f.gate(ctx); err != nil {
		return nil, err
	}
	defer f.mu.Unlock()
	exclusive := strings.HasPrefix(start, "(")
	from, _, _ := strings.Cut(strings.TrimPrefix(start, "("), "-")
	fromMs, _ := strconv.Atoi(from)
	var out []upstash.Entry
	for _, e := range f.streams[stream] {
		id, _, _ := strings.Cut(e.ID, "-")
		at, _ := strconv.Atoi(id)
		if at < fromMs || (exclusive && at == fromMs) {
			continue
		}
		if len(out) == count {
			break
		}
		out = append(out, e)
	}
	return out, nil
}
