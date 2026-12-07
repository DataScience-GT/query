// Package judgingschedule serves query.v1.JudgingScheduleService: the presentation
// schedule of room judging. The solver and its rules live in internal/judging/schedule
// as pure code; here the edition is read, the outcome put into words and the
// appointments written. None of the reads is cached, because the board is polled
// while judging runs.
package judgingschedule

import (
	"context"
	"fmt"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/judging/schedule"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Service is query.v1.JudgingScheduleService.
type Service struct {
	db    judging.DB
	audit *audit.Recorder
	cpsat *schedule.Runner
	now   func() time.Time
	// solver is the built-in solver; a test swaps it to make it miss or fail.
	solver func(schedule.PlanInputs) (schedule.SolverResult, error)
	// going is the editions with a CP-SAT run on this server: one process per
	// edition at a time, whether it builds a schedule or assigns judges.
	going runs
	// rebalanced is when each edition was last re-balanced, to keep reads from
	// doing it every time.
	rebalanced throttle
}

// New reads and writes through db, which is the pool, and runs CP-SAT through cpsat.
func New(db judging.DB, rec *audit.Recorder, cpsat *schedule.Runner) *Service {
	return &Service{db: db, audit: rec, cpsat: cpsat, now: func() time.Time { return jstime.Millis(time.Now()) }, solver: schedule.AamoghCPSolver}
}

func badRequest(message string) *connect.Error {
	return rpc.Refuse(connect.CodeInvalidArgument, message)
}
func conflict(message string) *connect.Error { return rpc.Refuse(connect.CodeAlreadyExists, message) }
func notFound(message string) *connect.Error { return rpc.Refuse(connect.CodeNotFound, message) }
func preconditionFailed(message string) *connect.Error {
	return rpc.Refuse(connect.CodeFailedPrecondition, message)
}

func noSchedule() *connect.Error {
	return notFound("No schedule is saved for this hackathon. Preview one and save it first.")
}

func noJudgeNeeded() *connect.Error {
	return preconditionFailed("That project is no longer entered, so it needs no judge.")
}

func scheduleExists() *connect.Error {
	return conflict("A schedule is already saved. Move appointments one at a time, or drop it before building a new one.")
}

func noAppointment() *connect.Error {
	return notFound("That appointment no longer exists. Reload the board.")
}

// record writes an audit row for a change that has committed. A person closing the
// tab must not lose it.
func (s *Service) record(ctx context.Context, e audit.Entry) {
	s.audit.Record(context.WithoutCancel(ctx), e)
}

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

func optTS(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// iso is a date as JSON.stringify writes it, for the audit rows.
func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// n32 is a count of rooms, slots or minutes, which a day keeps far below 2^31.
func n32(n int) int32 { return int32(n) } //nolint:gosec // G115: see above.

// share copies to dst each field src has set that dst also has, by name. The plan a
// preview, a CP-SAT preview and a CP-SAT run answer with is the same fields in three
// messages.
func share(dst, src proto.Message) {
	to, from := dst.ProtoReflect(), src.ProtoReflect()
	fields := to.Descriptor().Fields()
	for i := range fields.Len() {
		if f := from.Descriptor().Fields().ByName(fields.Get(i).Name()); f != nil && from.Has(f) {
			to.Set(fields.Get(i), from.Get(f))
		}
	}
}

// runs is a set of editions, safe to use from many requests.
type runs struct {
	mu  sync.Mutex
	ids map[string]bool
}

// start takes id, or says another run holds it.
func (r *runs) start(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ids[id] {
		return false
	}
	if r.ids == nil {
		r.ids = map[string]bool{}
	}
	r.ids[id] = true
	return true
}

func (r *runs) end(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.ids, id)
}

// throttle is when each edition was last re-balanced.
type throttle struct {
	mu sync.Mutex
	at map[string]time.Time
}

// rebalanceEvery is how long a re-balance holds off the next one in this process.
const rebalanceEvery = 30 * time.Second

// due stamps id and says whether the last re-balance was far enough back.
func (t *throttle) due(id string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if last, ok := t.at[id]; ok && now.Sub(last) < rebalanceEvery {
		return false
	}
	if t.at == nil {
		t.at = map[string]time.Time{}
	}
	t.at[id] = now
	return true
}
