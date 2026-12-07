package hackathoncheckin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	"github.com/DataScience-GT/query/sites/backend/internal/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/points"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/hackathoncheckin"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const (
	hour   = time.Hour
	minute = time.Minute
)

// rig is the service behind the real mux, with a cache, over a fresh database. It
// has two editions, hackathon and other.
type rig struct {
	pool      *pgxpool.Pool
	cache     *cache.Cache
	url       string
	hackathon string
	other     string
}

var counter atomic.Int64

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	return rigOn(t, pool, pool)
}

// rigOn serves the service on db, which reads and writes through pool.
func rigOn(t *testing.T, pool *pgxpool.Pool, db points.Conn) *rig {
	t.Helper()
	// The first audit row starts a prune in the background; let it finish before
	// the pool goes (cleanups run last in, first out).
	t.Cleanup(func() { time.Sleep(50 * time.Millisecond) })
	c := cache.New(cache.Options{})
	t.Cleanup(c.Close)
	rec := audit.New(pool)
	svc := hackathoncheckin.New(db, checkin.New(db, rec, discord.New(pool, discord.Options{})), rec)
	m := rpc.NewMux(rpc.Config{
		Store: auth.NewStore(pool),
		Cache: c,
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			if id := h.Get("x-test-caller"); id != "" {
				return &auth.User{ID: id, Email: id + "@example.test"}, nil
			}
			return nil, nil
		},
	})
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewHackathonCheckInServiceHandler(svc, opts...)
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	r := &rig{pool: pool, cache: c, url: srv.URL + rpc.Prefix}
	r.hackathon, r.other = r.newHackathon("in_progress"), r.newHackathon("in_progress")
	return r
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.HackathonCheckInServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewHackathonCheckInServiceClient(http.DefaultClient, r.url, opts...)
}

// cached says whether the cache holds key.
func (r *rig) cached(key string) bool {
	_, ok := cache.Get[any](r.cache, key)
	return ok
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func one[T any](t *testing.T, r *rig, sql string, args ...any) T {
	t.Helper()
	var v T
	if err := r.pool.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func (r *rig) count(t *testing.T, sql string, args ...any) int { return one[int](t, r, sql, args...) }

func (r *rig) newHackathon(status string) string {
	var id string
	err := r.pool.QueryRow(context.Background(),
		`INSERT INTO hackathon (name, start_date, end_date, status) VALUES ($1, now(), now() + interval '2 days', $2) RETURNING id`,
		fmt.Sprintf("Edition %d", counter.Add(1)), status).Scan(&id)
	if err != nil {
		panic(err)
	}
	return id
}

// user is an account of the account name given, or none for "".
func (r *rig) user(t *testing.T, tag, name string) string {
	t.Helper()
	id := fmt.Sprintf("hc-%s-%d", tag, counter.Add(1))
	r.exec(t, `INSERT INTO "user" (id, email, name) VALUES ($1, $2, NULLIF($3, ''))`, id, id+"@example.test", name)
	return id
}

// staff is an account that holds the role.
func (r *rig) staff(t *testing.T, role string) string {
	t.Helper()
	id := r.user(t, role, "User "+role)
	r.exec(t, `INSERT INTO admin (user_id, role) VALUES ($1, $2)`, id, role)
	return id
}

// participant is a registration of a fresh account named "User <first><last>", with the
// first and last name given on the registration.
func (r *rig) participant(t *testing.T, hackathon, status, first, last string) (id, userID string) {
	t.Helper()
	userID = r.user(t, first+last, "User "+first+last)
	id = one[string](t, r, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, first_name, last_name)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, '')) RETURNING id`, hackathon, userID, status, first, last)
	return id, userID
}

// event is an event of the edition from start for length, worth points.
func (r *rig) event(t *testing.T, hackathon, name, typ string, start time.Time, length time.Duration, points int) string {
	t.Helper()
	return one[string](t, r, `INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time, points)
		VALUES ($1, $2, $3, 'Lobby', $4, $5, $6) RETURNING id`, hackathon, name, typ, start, start.Add(length), points)
}

// live is an event running now, for a few hours.
func (r *rig) live(t *testing.T, hackathon, name string, points int) string {
	t.Helper()
	return r.event(t, hackathon, name, "activity", time.Now().Add(-hour), 4*hour, points)
}

// attended records a check-in at the time, without going through the rules.
func (r *rig) attended(t *testing.T, eventID, participantID string, at time.Time) {
	t.Helper()
	r.exec(t, `INSERT INTO hackathon_event_attendee (event_id, participant_id, points_awarded, method, checked_in_at) VALUES ($1, $2, 5, 'scan', $3)`, eventID, participantID, at)
}

// judge is a roster row of the edition, with the roster name given and an account of
// the account name given.
func (r *rig) judge(t *testing.T, hackathon, tag, rosterName, accountName string, active bool) (judgeID, userID string) {
	t.Helper()
	userID = r.user(t, tag, accountName)
	judgeID = one[string](t, r, `INSERT INTO judge (user_id, hackathon_id, name, is_active) VALUES ($1, $2, NULLIF($3, ''), $4) RETURNING id`, userID, hackathon, rosterName, active)
	return judgeID, userID
}

// application is a volunteer application of the user.
func (r *rig) application(t *testing.T, hackathon, userID, status string) string {
	t.Helper()
	return one[string](t, r, `INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers) VALUES ($1, $2, $3, 'in_person', '{"mode":"in_person"}') RETURNING id`, userID, hackathon, status)
}

// seen marks an application as seen at the desk, bypassing the rules.
func (r *rig) seen(t *testing.T, applicationID, by string) {
	t.Helper()
	r.exec(t, `UPDATE hackathon_volunteer_application SET checked_in_at = now(), checked_in_by_id = $2 WHERE id = $1`, applicationID, by)
}

// checkedInVolunteer is a volunteer who has been seen at the desk of the edition.
func (r *rig) checkedInVolunteer(t *testing.T, hackathon string) string {
	t.Helper()
	id := r.staff(t, "volunteer")
	r.seen(t, r.application(t, hackathon, id, "approved"), id)
	return id
}

type stamp struct {
	At *time.Time
	By *string
}

func (r *rig) stampOf(t *testing.T, table, id string) stamp {
	t.Helper()
	var s stamp
	if err := r.pool.QueryRow(t.Context(), `SELECT checked_in_at, checked_in_by_id FROM `+table+` WHERE id = $1`, id).Scan(&s.At, &s.By); err != nil {
		t.Fatal(err)
	}
	return s
}

// logged is an audit row.
type logged struct {
	UserID   *string
	Severity string
	Metadata map[string]any
}

func (r *rig) audit(t *testing.T, action, resourceID string) []logged {
	t.Helper()
	rows, err := r.pool.Query(t.Context(), `SELECT user_id, severity::text, metadata FROM audit_logs WHERE action = $1 AND resource_id = $2 ORDER BY created_at, id`, action, resourceID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []logged
	for rows.Next() {
		var l logged
		var raw []byte
		if err := rows.Scan(&l.UserID, &l.Severity, &raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &l.Metadata); err != nil {
			t.Fatal(err)
		}
		out = append(out, l)
	}
	return out
}

// attendance is the rows of the event's check-ins of the participant.
func (r *rig) attendance(t *testing.T, eventID, participantID string) int {
	t.Helper()
	return r.count(t, `SELECT count(*) FROM hackathon_event_attendee WHERE event_id = $1 AND participant_id = $2`, eventID, participantID)
}

func (r *rig) status(t *testing.T, participantID string) string {
	t.Helper()
	return one[string](t, r, `SELECT registration_status FROM hackathon_participant WHERE id = $1`, participantID)
}

func (r *rig) flags(t *testing.T) int {
	return r.count(t, `SELECT count(*) FROM hackathon_check_in_flag`)
}

// refused fails the test unless err is a refusal with the code and the text.
func refused(t *testing.T, what string, err error, c connect.Code, msg string) {
	t.Helper()
	rpctest.Refused(t, what, err, c, msg)
}

// refusedCode is refused for a wording that matters less than the code.
func refusedCode(t *testing.T, what string, err error, c connect.Code) {
	t.Helper()
	if connect.CodeOf(err) != c {
		t.Errorf("%s: got %v, want %s", what, err, c)
	}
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

// violations are the messages of the buf.validate.Violations detail of err.
func violations(err error) []string {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return nil
	}
	var messages []string
	for _, d := range ce.Details() {
		if v, err := d.Value(); err == nil {
			if vs, ok := v.(*validate.Violations); ok {
				for _, violation := range vs.GetViolations() {
					messages = append(messages, violation.GetMessage())
				}
			}
		}
	}
	return messages
}

func ptr[T any](v T) *T { return &v }
