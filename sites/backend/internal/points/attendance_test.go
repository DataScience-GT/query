// ports: packages/api/src/services/points.test.ts (assignCheckInCode, recordEventAttendance)
// ports: packages/api/src/.internal-tests/resilience.test.ts (double-scan case)
package points_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/points"
)

var noon = time.Date(2027, 2, 27, 12, 0, 0, 0, time.UTC)

func TestAssignCode(t *testing.T) {
	// codes is a generator that hands out the list in order, and counts its calls.
	codes := func(list ...string) (func() string, *int) {
		calls := 0
		return func() string { calls++; return list[calls-1] }, &calls
	}
	codeOf := func(k *kit, event string) *string {
		return queryOne[*string](k, `SELECT check_in_code FROM hackathon_event WHERE id = $1`, event)
	}

	t.Run("writes the first free code", func(t *testing.T) {
		k := newKit(t)
		event := k.event(k.hackathon(), "Fireside", "activity", noon, time.Hour, 5)
		gen, _ := codes("AAAAAA")
		got, err := points.AssignCode(t.Context(), k.pool, noon, event, nil, gen)
		if err != nil || got != "AAAAAA" {
			t.Fatalf("got %q, %v", got, err)
		}
		if c := codeOf(k, event); c == nil || *c != "AAAAAA" {
			t.Errorf("stored %v", c)
		}
	})
	t.Run("draws again when another event already holds the code", func(t *testing.T) {
		k := newKit(t)
		hackathon := k.hackathon()
		event := k.event(hackathon, "Fireside", "activity", noon, time.Hour, 5)
		for _, taken := range []string{"AAAAAA", "BBBBBB"} {
			other := k.event(hackathon, "Other "+taken, "activity", noon, time.Hour, 5)
			k.exec(`UPDATE hackathon_event SET check_in_code = $2 WHERE id = $1`, other, taken)
		}
		gen, _ := codes("AAAAAA", "BBBBBB", "CCCCCC")
		got, err := points.AssignCode(t.Context(), k.pool, noon, event, nil, gen)
		if err != nil || got != "CCCCCC" {
			t.Fatalf("got %q, %v", got, err)
		}
		if c := codeOf(k, event); c == nil || *c != "CCCCCC" {
			t.Errorf("stored %v", c)
		}
	})
	t.Run("never rotates to the code already on the screen", func(t *testing.T) {
		k := newKit(t)
		event := k.event(k.hackathon(), "Fireside", "activity", noon, time.Hour, 5)
		k.exec(`UPDATE hackathon_event SET check_in_code = 'AAAAAA' WHERE id = $1`, event)
		gen, _ := codes("AAAAAA", "BBBBBB")
		got, err := points.AssignCode(t.Context(), k.pool, noon, event, ptr("AAAAAA"), gen)
		if err != nil || got != "BBBBBB" {
			t.Fatalf("got %q, %v", got, err)
		}
	})
	t.Run("gives up with a sentence after repeated collisions", func(t *testing.T) {
		k := newKit(t)
		hackathon := k.hackathon()
		event := k.event(hackathon, "Fireside", "activity", noon, time.Hour, 5)
		other := k.event(hackathon, "Other", "activity", noon, time.Hour, 5)
		k.exec(`UPDATE hackathon_event SET check_in_code = 'TAKEN2' WHERE id = $1`, other)
		_, err := points.AssignCode(t.Context(), k.pool, noon, event, nil, func() string { return "TAKEN2" })
		if code(err) != connect.CodeAlreadyExists || message(err) != "Could not find an unused code for this event. Try again." {
			t.Errorf("got %v", err)
		}
	})
	t.Run("does not retry an unrelated failure", func(t *testing.T) {
		k := newKit(t)
		event := k.event(k.hackathon(), "Fireside", "activity", noon, time.Hour, 5)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		gen, calls := codes("AAAAAA", "BBBBBB")
		_, err := points.AssignCode(ctx, k.pool, noon, event, nil, gen)
		if !errors.Is(err, context.Canceled) || *calls != 1 {
			t.Errorf("got %v after %d draws", err, *calls)
		}
	})
}

// scene is an edition with a participant and the events a check-in test needs.
type scene struct {
	*kit
	hackathon, participant, staff string
}

func newScene(t *testing.T) *scene {
	k := newKit(t)
	s := &scene{kit: k, hackathon: k.hackathon()}
	s.participant, _ = k.participant(s.hackathon, "approved", "Ada", "Lovelace")
	s.staff = k.user("staff")
	return s
}

func (s *scene) attempt(event points.Event, method string) points.Attempt {
	actor := s.staff
	return points.Attempt{Event: event, Participant: points.ParticipantRef{ID: s.participant, Name: "Ada Lovelace"}, Method: method, ActorID: actor}
}

// workshop is an event the rules apply to, started minutes ago for an hour.
func (s *scene) workshop(name string, startsMinutes int, points int32) points.Event {
	start := noon.Add(time.Duration(startsMinutes) * time.Minute)
	id := s.event(s.hackathon, name, "workshop", start, time.Hour, int(points))
	return pointsEvent(id, name, "workshop", start, points)
}

func pointsEvent(id, name, typ string, start time.Time, pts int32) points.Event {
	return points.Event{ID: id, Name: name, Type: typ, Start: start, End: start.Add(time.Hour), Points: pts}
}

func (s *scene) rows() int {
	return s.count(`SELECT count(*) FROM hackathon_event_attendee WHERE participant_id = $1`, s.participant)
}

func TestRecordEventAttendance(t *testing.T) {
	t.Run("copies the event's points and records how and by whom", func(t *testing.T) {
		s := newScene(t)
		lunch := pointsEvent(s.event(s.hackathon, "Lunch", "meal", noon, time.Hour, 15), "Lunch", "meal", noon, 15)
		got, err := points.RecordEventAttendance(t.Context(), s.pool, noon, s.attempt(lunch, points.MethodManual))
		if err != nil || got != 15 {
			t.Fatalf("got %d, %v", got, err)
		}
		var awarded int32
		var method, by string
		var at time.Time
		if err := s.pool.QueryRow(t.Context(), `SELECT points_awarded, method, checked_in_by_id, checked_in_at FROM hackathon_event_attendee WHERE participant_id = $1`, s.participant).Scan(&awarded, &method, &by, &at); err != nil {
			t.Fatal(err)
		}
		if awarded != 15 || method != "manual" || by != s.staff || !at.Equal(noon) {
			t.Errorf("row: %d %s %s %s", awarded, method, by, at)
		}
	})

	t.Run("holds a second check-in for the same person until the first has finished", func(t *testing.T) {
		// ports: "locks the participant before it reads their attendance"
		s := newScene(t)
		lunch := pointsEvent(s.event(s.hackathon, "Lunch", "meal", noon, time.Hour, 15), "Lunch", "meal", noon, 15)
		holder, err := s.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = holder.Rollback(context.WithoutCancel(t.Context())) }()
		if _, err := holder.Exec(t.Context(), `SELECT id FROM hackathon_participant WHERE id = $1 FOR NO KEY UPDATE`, s.participant); err != nil {
			t.Fatal(err)
		}

		done := make(chan error, 1)
		go func() {
			_, err := points.RecordEventAttendance(t.Context(), s.pool, noon, s.attempt(lunch, points.MethodScan))
			done <- err
		}()
		select {
		case err := <-done:
			t.Fatalf("finished while the person's row was locked: %v", err)
		case <-time.After(300 * time.Millisecond):
		}
		if err := holder.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Errorf("after the lock was released: %v", err)
		}
	})

	t.Run("refuses a check-in into an event that overlaps one already attended", func(t *testing.T) {
		s := newScene(t)
		bny := s.workshop("BNY Workshop", -30, 10)
		s.attended(bny.ID, s.participant, ptr(10), noon.Add(-5*time.Hour))
		next := s.workshop("Workshop", 0, 10)

		_, err := points.RecordEventAttendance(t.Context(), s.pool, noon, s.attempt(next, points.MethodCode))
		if code(err) != connect.CodePermissionDenied || message(err) != "You're already checked into BNY Workshop, which runs at the same time as Workshop. You can check into one event at a time." {
			t.Fatalf("got %v", err)
		}
		// What a caller needs to record the attempt once this has rolled back.
		var rb *points.RuleBreak
		if !errors.As(err, &rb) {
			t.Fatalf("no rule break in %T", err)
		}
		if rb.Error() != err.Error() || !strings.Contains(rb.Error(), "You're already checked into BNY Workshop") {
			t.Errorf("rule break reads %q", rb.Error())
		}
		want := points.RuleBreak{ParticipantID: s.participant, EventID: next.ID, ConflictEventID: bny.ID, Rule: "overlap", Method: "code", ActorID: s.staff, At: noon}
		got := *rb
		got.At = rb.At
		if got.ParticipantID != want.ParticipantID || got.EventID != want.EventID || got.ConflictEventID != want.ConflictEventID || got.Rule != want.Rule || got.Method != want.Method || got.ActorID != want.ActorID || !got.At.Equal(want.At) {
			t.Errorf("got %+v", got)
		}
		if s.rows() != 1 {
			t.Errorf("the refused check-in was written: %d rows", s.rows())
		}
	})

	t.Run("refuses a check-in under 30 minutes after the last one", func(t *testing.T) {
		s := newScene(t)
		earlier := s.workshop("BNY Workshop", -300, 10)
		s.attended(earlier.ID, s.participant, ptr(10), noon.Add(-10*time.Minute))
		next := s.workshop("Workshop", 0, 10)

		_, err := points.RecordEventAttendance(t.Context(), s.pool, noon, s.attempt(next, points.MethodManual))
		if code(err) != connect.CodePermissionDenied {
			t.Fatalf("got %v", err)
		}
		if want := "Ada Lovelace checked into BNY Workshop 10 minutes ago."; len(message(err)) < len(want) || message(err)[:len(want)] != want {
			t.Errorf("message %q", message(err))
		}
		var rb *points.RuleBreak
		if !errors.As(err, &rb) || rb.EventID != next.ID || rb.ConflictEventID != earlier.ID || rb.Rule != "too_soon" || rb.Method != "manual" {
			t.Errorf("rule break %+v", rb)
		}
		if s.rows() != 1 {
			t.Errorf("the refused check-in was written: %d rows", s.rows())
		}
	})

	t.Run("lets a meal through alongside an overlapping event", func(t *testing.T) {
		s := newScene(t)
		bny := s.workshop("BNY Workshop", -30, 10)
		s.attended(bny.ID, s.participant, ptr(10), noon.Add(-5*time.Hour))
		lunch := pointsEvent(s.event(s.hackathon, "Lunch", "meal", noon, time.Hour, 15), "Lunch", "meal", noon, 15)
		if _, err := points.RecordEventAttendance(t.Context(), s.pool, noon, s.attempt(lunch, points.MethodManual)); err != nil {
			t.Fatal(err)
		}
		if s.rows() != 2 {
			t.Errorf("%d rows", s.rows())
		}
	})

	t.Run("reads a duplicate as already checked in", func(t *testing.T) {
		s := newScene(t)
		lunch := pointsEvent(s.event(s.hackathon, "Lunch", "meal", noon, time.Hour, 15), "Lunch", "meal", noon, 15)
		in := s.attempt(lunch, points.MethodManual)
		if _, err := points.RecordEventAttendance(t.Context(), s.pool, noon, in); err != nil {
			t.Fatal(err)
		}
		_, err := points.RecordEventAttendance(t.Context(), s.pool, noon, in)
		if code(err) != connect.CodeAlreadyExists || message(err) != "Ada Lovelace is already checked into Lunch." {
			t.Fatalf("got %v", err)
		}
		// ports: "leaves a duplicate without a rule-break cause"
		var rb *points.RuleBreak
		if errors.As(err, &rb) {
			t.Error("a duplicate carries a rule break")
		}
		// ports: "speaks to the hacker when they entered the code"
		in.Method = points.MethodCode
		if _, err := points.RecordEventAttendance(t.Context(), s.pool, noon, in); message(err) != "You are already checked into Lunch." {
			t.Errorf("got %v", err)
		}
		if s.rows() != 1 {
			t.Errorf("%d rows", s.rows())
		}
	})

	t.Run("reads a repeat as already checked in after a later check-in elsewhere", func(t *testing.T) {
		s := newScene(t)
		workshop := s.workshop("Workshop", -30, 10)
		s.attended(workshop.ID, s.participant, ptr(10), noon.Add(-40*time.Minute))
		// Starts as the workshop ends, checked into five minutes ago.
		later := s.event(s.hackathon, "Later", "workshop", workshop.End, 90*time.Minute, 5)
		s.attended(later, s.participant, ptr(5), noon.Add(-5*time.Minute))

		_, err := points.RecordEventAttendance(t.Context(), s.pool, noon, s.attempt(workshop, points.MethodCode))
		if code(err) != connect.CodeAlreadyExists || message(err) != "You are already checked into Workshop." {
			t.Errorf("got %v", err)
		}
	})

	t.Run("passes other failures through", func(t *testing.T) {
		s := newScene(t)
		lunch := pointsEvent(s.event(s.hackathon, "Lunch", "meal", noon, time.Hour, 15), "Lunch", "meal", noon, 15)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := points.RecordEventAttendance(ctx, s.pool, noon, s.attempt(lunch, points.MethodManual))
		if err == nil || code(err) == connect.CodeAlreadyExists || !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}
	})

	t.Run("runs inside the caller's transaction", func(t *testing.T) {
		s := newScene(t)
		lunch := pointsEvent(s.event(s.hackathon, "Lunch", "meal", noon, time.Hour, 15), "Lunch", "meal", noon, 15)
		tx, err := s.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := points.RecordEventAttendance(t.Context(), tx, noon, s.attempt(lunch, points.MethodManual)); err != nil {
			t.Fatal(err)
		}
		// A duplicate inside the transaction is answered and leaves it usable.
		if _, err := points.RecordEventAttendance(t.Context(), tx, noon, s.attempt(lunch, points.MethodManual)); code(err) != connect.CodeAlreadyExists {
			t.Fatalf("got %v", err)
		}
		if err := tx.Rollback(t.Context()); err != nil {
			t.Fatal(err)
		}
		if s.rows() != 0 {
			t.Errorf("%d rows after the rollback", s.rows())
		}
	})
}

// results runs n calls at once and returns what each returned.
func results(n int, call func(i int) error) []error {
	out := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() { <-start; out[i] = call(i) })
	}
	close(start)
	wg.Wait()
	return out
}

func TestConcurrentCheckIns(t *testing.T) {
	t.Run("two scans of one pass award the points once", func(t *testing.T) {
		// ports: resilience.test.ts "should prevent double check-ins under concurrent connection situations"
		s := newScene(t)
		lunch := pointsEvent(s.event(s.hackathon, "Lunch", "meal", noon, time.Hour, 15), "Lunch", "meal", noon, 15)
		errs := results(8, func(int) error {
			_, err := points.RecordEventAttendance(t.Context(), s.pool, noon, s.attempt(lunch, points.MethodScan))
			return err
		})
		wins := 0
		for _, err := range errs {
			switch {
			case err == nil:
				wins++
			case code(err) != connect.CodeAlreadyExists:
				t.Errorf("loser got %v", err)
			}
		}
		if wins != 1 || s.rows() != 1 {
			t.Errorf("%d winners, %d rows", wins, s.rows())
		}
		balance, err := points.ReadBalance(t.Context(), s.pool, s.participant)
		if err != nil || balance.Earned != 15 {
			t.Errorf("balance %+v, %v", balance, err)
		}
	})

	t.Run("two stations checking in one person into back-to-back events let one through", func(t *testing.T) {
		s := newScene(t)
		first := s.workshop("First", 0, 10)
		second := s.workshop("Second", 60, 10)
		events := []points.Event{first, second}
		errs := results(2, func(i int) error {
			_, err := points.RecordEventAttendance(t.Context(), s.pool, noon, s.attempt(events[i], points.MethodScan))
			return err
		})
		var breaks, wins int
		for _, err := range errs {
			var rb *points.RuleBreak
			switch {
			case err == nil:
				wins++
			case errors.As(err, &rb) && rb.Rule == "too_soon":
				breaks++
			default:
				t.Errorf("got %v", err)
			}
		}
		if wins != 1 || breaks != 1 || s.rows() != 1 {
			t.Errorf("%d winners, %d refused, %d rows", wins, breaks, s.rows())
		}
	})
}
