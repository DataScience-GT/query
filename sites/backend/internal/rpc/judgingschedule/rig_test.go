// ports: none, the database and the CP-SAT service the tests run against
package judgingschedule_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/judging/schedule"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/judgingschedule"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// at is a time on the day of the fixtures. Slots are 10 minutes from 14:00 and it is
// 15:00, so P1 (14:00) is over and the rest (15:30 and 16:00) are still to come.
func at(clock string) time.Time {
	t, err := time.Parse("2006-01-02T15:04", "2027-02-06T"+clock)
	if err != nil {
		panic(err)
	}
	return t
}

func ptr[T any](v T) *T { return &v }

func tsOf(t time.Time) *timestamppb.Timestamp { return timestamppb.New(t) }

// rig is one edition with a saved schedule, behind the real mux, with a clock the
// test moves. Hackathon "Hacklytics 2027" has two general tables in ENG, a sponsor
// with two tables in HEC, three projects and four appointments:
//
//	P1 Project 1 General at G1 14:00 (over)    P2 Project 2 General at G1 15:30
//	P3 Project 3 General at G2 15:30           P4 Project 1 Acme at A1 16:00
//
// Ada and Bea are table judges, Grace a guest in Acme's room A1, and Nobody a guest
// with no room.
type rig struct {
	t    *testing.T
	pool *pgxpool.Pool
	svc  *judgingschedule.Service
	srv  *rpctest.Server
	cp   *cpsatFake
	// now is the service's clock.
	now time.Time

	hack, schedule          string
	general, acme           string
	g1, g2, a1, a2          string
	e1, e2, e3              string
	p1, p2, p3, p4          string
	ada, bea, grace, nobody string
	graceSession, graceLink string
	// rating is the rubric's one rating item, which a complete evaluation holds.
	rating string
	people atomic.Int64
	wrap   func(*pgxpool.Pool) judging.DB
	// admin is the caller of most calls.
	admin string
}

// option shapes a rig before the service is built.
type option func(*rig)

// withCPSAT gives the server a CP-SAT service the test controls.
func withCPSAT(r *rig) { r.cp = newCPSAT(r.t) }

// withDB reads and writes through db instead of the pool, such as one that changes
// the data between a read and a write.
func withDB(wrap func(*pgxpool.Pool) judging.DB) option { return func(r *rig) { r.wrap = wrap } }

func newRig(t *testing.T, opts ...option) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	r := &rig{t: t, pool: pool, now: at("15:00")}
	for _, opt := range opts {
		opt(r)
	}
	r.seed()

	getenv := func(string) string { return "" }
	if r.cp != nil {
		getenv = func(key string) string {
			if key == "JUDGING_CPSAT_URL" {
				return r.cp.URL
			}
			return ""
		}
	}
	var db judging.DB = pool
	if r.wrap != nil {
		db = r.wrap(pool)
	}
	// The first audit row starts a prune in the background; let it finish before the
	// pool goes (cleanups run last in, first out).
	t.Cleanup(func() { time.Sleep(50 * time.Millisecond) })
	r.svc = judgingschedule.New(db, audit.New(pool), schedule.NewRunner(getenv))
	r.svc.SetClock(func() time.Time { return r.now })
	r.srv = rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewJudgingScheduleServiceHandler(r.svc, opts...)
	})
	r.admin = r.person("admin")
	return r
}

// person is a new admin, so a test that makes many calls does not spend the call
// limit of another.
func (r *rig) person(role string) string {
	r.t.Helper()
	id := fmt.Sprintf("%s_%d", role, r.people.Add(1))
	rpctest.User(r.t, r.pool, id)
	rpctest.Admin(r.t, r.pool, id, role)
	return id
}

// as is a client that calls as the user id.
func (r *rig) as(id string) queryv1connect.JudgingScheduleServiceClient {
	return queryv1connect.NewJudgingScheduleServiceClient(http.DefaultClient, r.srv.URL, rpctest.As(id))
}

// stranger is a signed-in user who is no admin.
func (r *rig) stranger() queryv1connect.JudgingScheduleServiceClient {
	id := fmt.Sprintf("stranger_%d", r.people.Add(1))
	rpctest.User(r.t, r.pool, id)
	return r.as(id)
}

func (r *rig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(r.t.Context(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

// id runs an INSERT ... RETURNING id.
func (r *rig) id(sql string, args ...any) string { return one[string](r.t, r, sql, args...) }

func one[T any](t *testing.T, r *rig, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := r.pool.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// missing is an id no row has.
func (r *rig) missing() string { return one[string](r.t, r, `SELECT gen_random_uuid()::text`) }

func (r *rig) count(sql string, args ...any) int { return one[int](r.t, r, sql, args...) }

// uid is the n-th id of the fixtures. The solver breaks ties on ids, so fixed ones keep
// each test to one schedule, as the TypeScript tests' ids did.
func uid(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

func (r *rig) seed() {
	r.hack = r.id(`INSERT INTO hackathon (id, name, start_date, end_date) VALUES ($1, 'Hacklytics 2027', $2, $3) RETURNING id`, uid(1), at("08:00"), at("20:00"))
	// The state is draft so that a draft a test leaves past its deadline is not
	// submitted by the board's own reconcile, which is real here: the TypeScript tests
	// stubbed it out. Re-balancing is on by default in the database; the tests that
	// want it turn it on.
	r.exec(`INSERT INTO judging_config (hackathon_id, state, auto_rebalance) VALUES ($1, 'draft', false)`, r.hack)
	challenge := func(n int, label string, general bool) string {
		return r.id(`INSERT INTO judging_challenge (id, hackathon_id, label, mode, is_general, is_group) VALUES ($1, $2, $3, 'scheduled', $4, false) RETURNING id`, uid(n), r.hack, label, general)
	}
	r.general, r.acme = challenge(10, "General", true), challenge(11, "Acme", false)
	r.rating = r.id(`INSERT INTO judging_rubric_item (hackathon_id, kind, label, required) VALUES ($1, 'rating', 'Impact', true) RETURNING id`, r.hack)

	building := func(name string) string {
		return r.id(`INSERT INTO judging_building (hackathon_id, name) VALUES ($1, $2) RETURNING id`, r.hack, name)
	}
	eng, hec := building("ENG"), building("HEC")
	r.g1, r.g2 = r.table(20, "Table G1", r.general, eng), r.table(21, "Table G2", r.general, eng)
	r.a1, r.a2 = r.table(22, "Acme 1", r.acme, hec), r.table(23, "Acme 2", r.acme, hec)

	project := func(n int) string {
		return r.id(`INSERT INTO judging_entry (id, hackathon_id, source, title, demo_links, technologies, universities, prize_categories)
			VALUES ($1, $2, 'devpost', $3, '{}', '{}', '{}', '{}') RETURNING id`, uid(29+n), r.hack, fmt.Sprintf("Project %d", n))
	}
	r.e1, r.e2, r.e3 = project(1), project(2), project(3)
	for _, m := range [][2]string{{r.e1, r.general}, {r.e2, r.general}, {r.e3, r.general}, {r.e1, r.acme}} {
		r.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3)`, m[0], m[1], r.hack)
	}

	r.schedule = r.id(`INSERT INTO judging_schedule (id, hackathon_id, window_start, window_end, setup_minutes, judging_minutes, teardown_minutes, same_building_break_minutes, cross_building_break_minutes)
		VALUES ($1, $2, $3, $4, 2, 6, 2, 10, 20) RETURNING id`, uid(60), r.hack, at("14:00"), at("17:00"))
	// Every presentation's deadline is its start, so P1 is missed and the rest wait.
	appointment := func(n int, entry, challenge, room string, start time.Time) string {
		return r.id(`INSERT INTO judging_appointment (id, schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7, $8) RETURNING id`, uid(n), r.schedule, r.hack, entry, challenge, room, start, start.Add(10*time.Minute))
	}
	r.p1, r.p2 = appointment(40, r.e1, r.general, r.g1, at("14:00")), appointment(41, r.e2, r.general, r.g1, at("15:30"))
	r.p3, r.p4 = appointment(42, r.e3, r.general, r.g2, at("15:30")), appointment(43, r.e1, r.acme, r.a1, at("16:00"))

	r.ada, r.bea, r.grace, r.nobody = r.judge(50, "member", "Ada"), r.judge(51, "member", "Bea"), r.judge(52, "guest", "Grace"), r.judge(53, "guest", "Nobody")
	r.graceLink = r.id(`INSERT INTO judging_room_link (room_id, hackathon_id) VALUES ($1, $2) RETURNING id`, r.a1, r.hack)
	r.graceSession = r.id(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, judge_id, admitted_at, expires_at, created_at)
		VALUES ('grace', $1, $2, $3, $4, $5, $6, $5) RETURNING id`, r.graceLink, r.a1, r.hack, r.grace, r.now, r.now.Add(8*time.Hour))
}

func (r *rig) judge(n int, kind, name string) string {
	return r.id(`INSERT INTO judging_judge (id, hackathon_id, kind, display_name) VALUES ($1, $2, $3, $4) RETURNING id`, uid(n), r.hack, kind, name)
}

func (r *rig) table(n int, name, challenge, building string) string {
	return r.id(`INSERT INTO judging_room (id, hackathon_id, challenge_id, building_id, name, kind) VALUES ($1, $2, $3, $4, $5, 'table') RETURNING id`, uid(n), r.hack, challenge, building, name)
}

// unsaved takes the saved schedule and its appointments away, as before a first save.
func (r *rig) unsaved() {
	r.exec(`DELETE FROM judging_appointment WHERE hackathon_id = $1`, r.hack)
	r.exec(`DELETE FROM judging_schedule WHERE hackathon_id = $1`, r.hack)
}

// give gives an appointment a judge.
func (r *rig) give(appointment, judge string) {
	r.exec(`UPDATE judging_appointment SET assigned_judge_id = $2 WHERE id = $1`, appointment, judge)
}

func (r *rig) judgeOf(appointment string) *string {
	return one[*string](r.t, r, `SELECT assigned_judge_id FROM judging_appointment WHERE id = $1`, appointment)
}

// evaluate is a judge's submitted evaluation of a project, holding the rubric's rating
// unless it is short of it.
func (r *rig) evaluate(judge, entry, challenge string, appointment *string, complete bool) {
	id := r.id(`INSERT INTO judging_evaluation (hackathon_id, judge_id, entry_id, challenge_id, appointment_id) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		r.hack, judge, entry, challenge, appointment)
	if complete {
		r.exec(`INSERT INTO judging_evaluation_rating (evaluation_id, item_id, value) VALUES ($1, $2, 4)`, id, r.rating)
	}
}

// startAt moves an appointment's start (and deadline, which equals it here).
func (r *rig) startAt(appointment string, start time.Time) {
	r.exec(`UPDATE judging_appointment SET starts_at = $2, deadline_at = $2, ends_at = $3 WHERE id = $1`, appointment, start, start.Add(10*time.Minute))
}

// sit puts a judge in a room, last seen lastSeen ago, still there unless left.
func (r *rig) sit(judge, room string, lastSeen time.Duration, left *time.Duration) {
	var leftAt *time.Time
	if left != nil {
		leftAt = ptr(r.now.Add(-*left))
	}
	r.exec(`INSERT INTO judging_presence (judge_id, room_id, hackathon_id, joined_at, last_seen_at, left_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		judge, room, r.hack, r.now.Add(-time.Hour), r.now.Add(-lastSeen), leftAt)
}

// staffed puts a judge in every room, so each takes appointments.
func (r *rig) staffed() {
	for i, room := range []string{r.g1, r.g2, r.a1, r.a2} {
		r.sit([]string{r.ada, r.bea, r.grace, r.nobody}[i], room, 30*time.Second, nil)
	}
}

// begun is a judge's draft of a project, carrying a deadline so it counts as begun
// and is not due.
func (r *rig) begun(judge, entry, challenge string, appointment *string) {
	r.exec(`INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, appointment_id, ratings, responses, deadline_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, '{}'::jsonb, '{}'::jsonb, $6, $7)`, r.hack, judge, entry, challenge, appointment, r.now.Add(time.Hour), r.now)
}

// audits is the audit rows of an action, oldest first, with their metadata.
func (r *rig) audits(action string) []map[string]any {
	r.t.Helper()
	rows, err := r.pool.Query(r.t.Context(), `SELECT user_id, resource_id::text, severity::text, metadata FROM audit_logs WHERE action = $1 ORDER BY created_at, id`, action)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var user, resource, severity *string
		var metadata []byte
		if err := rows.Scan(&user, &resource, &severity, &metadata); err != nil {
			r.t.Fatal(err)
		}
		row := map[string]any{"userId": user, "resourceId": resource, "severity": *severity}
		var m map[string]any
		if err := json.Unmarshal(metadata, &m); err != nil {
			r.t.Fatal(err)
		}
		row["metadata"] = m
		out = append(out, row)
	}
	return out
}

func timing(start, end string) *queryv1.JudgingScheduleServiceTiming {
	return &queryv1.JudgingScheduleServiceTiming{WindowStart: tsOf(at(start)), WindowEnd: tsOf(at(end))}
}

// refused fails unless err is the Connect error with code and message.
func refused(t *testing.T, err error, code connect.Code, message string) {
	t.Helper()
	rpctest.Refused(t, "call", err, code, message)
}

// cpsatFake is a CP-SAT service on this machine, which the runner posts a problem to.
// answer decides what cpsat.py printed and how it exited.
type cpsatFake struct {
	*httptest.Server
	mu       sync.Mutex
	problems []map[string]any
	seconds  []string
	// answer is how the script ended for a problem. The default is a crash.
	answer func(problem map[string]any) (exit int, stdout string)
	// hold, when set, keeps each request until it is closed.
	hold chan struct{}
	// arrived has one value for each request that reached the service.
	arrived chan struct{}
}

func newCPSAT(t *testing.T) *cpsatFake {
	f := &cpsatFake{arrived: make(chan struct{}, 16)}
	f.answer = func(map[string]any) (int, string) { return 1, "" }
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var problem map[string]any
		if err := json.NewDecoder(req.Body).Decode(&problem); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.problems = append(f.problems, problem)
		f.seconds = append(f.seconds, req.URL.Query().Get("seconds"))
		hold, answer := f.hold, f.answer
		f.mu.Unlock()
		f.arrived <- struct{}{}
		if hold != nil {
			select {
			case <-hold:
			case <-req.Context().Done():
				return
			}
		}
		exit, stdout := answer(problem)
		_ = json.NewEncoder(w).Encode(map[string]any{"exitCode": exit, "stdout": stdout, "stderr": ""})
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *cpsatFake) calls() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.problems...)
}

// solution is what cpsat.py prints for a problem: the placements it was given, or
// others, with extra fields such as assignments.
func solution(problem map[string]any, status string, placements any, extra map[string]any) string {
	out := map[string]any{
		"format": "query-judging-schedule-solution", "version": 1, "fingerprint": problem["fingerprint"],
		"status": status, "relaxed": false, "placements": placements,
	}
	for k, v := range extra {
		out[k] = v
	}
	text, _ := json.Marshal(out)
	return string(text)
}

// hookDB runs before as each transaction begins, as if another request had committed
// between the caller's reads and its writes.
type hookDB struct {
	*pgxpool.Pool
	before func()
}

func (h hookDB) Begin(ctx context.Context) (pgx.Tx, error) {
	if h.before != nil {
		h.before()
	}
	return h.Pool.Begin(ctx)
}

// call runs one method as a client and returns the answer.
func call[Q, R any](t *testing.T, f func(context.Context, *connect.Request[Q]) (*connect.Response[R], error), req *Q) (*R, error) {
	t.Helper()
	res, err := f(t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// mustCall is a call that has to work.
func mustCall[Q, R any](t *testing.T, f func(context.Context, *connect.Request[Q]) (*connect.Response[R], error), req *Q) *R {
	t.Helper()
	res, err := call(t, f, req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (r *rig) get(t *testing.T) *queryv1.JudgingScheduleServiceGetResponse {
	t.Helper()
	return mustCall(t, r.as(r.admin).Get, &queryv1.JudgingScheduleServiceGetRequest{HackathonId: r.hack})
}

// appointment is an appointment of a board by id.
func appointment(t *testing.T, board *queryv1.JudgingScheduleServiceGetResponse, id string) *queryv1.JudgingScheduleServiceAppointment {
	t.Helper()
	for _, a := range board.Appointments {
		if a.Id == id {
			return a
		}
	}
	t.Fatalf("appointment %s is not on the board", id)
	return nil
}
