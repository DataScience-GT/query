package points_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/points"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const (
	hour = time.Hour
	// A price and an earned balance that make the sums in the tests readable.
	price  = 30
	earned = 100
)

var counter atomic.Int64

// rig is the points service behind the real mux, with a cache, over a fresh
// database and one hackathon.
type rig struct {
	t         *testing.T
	pool      *pgxpool.Pool
	srv       *rpctest.Server
	cache     *cache.Cache
	hackathon string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	// The first audit row starts a prune in the background; let it finish before
	// the pool goes (cleanups run last in, first out).
	t.Cleanup(func() { time.Sleep(50 * time.Millisecond) })
	c := cache.New(cache.Options{})
	t.Cleanup(c.Close)
	svc := points.New(pool, checkin.New(pool, audit.New(pool), nil), audit.New(pool))
	m := rpc.NewMux(rpc.Config{
		Store: auth.NewStore(pool),
		Cache: c,
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			if id := h.Get("x-test-caller"); id != "" {
				return &auth.User{ID: id, Email: id + "@gatech.edu"}, nil
			}
			return nil, nil
		},
	})
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewPointsServiceHandler(svc, opts...)
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	r := &rig{t: t, pool: pool, srv: &rpctest.Server{URL: srv.URL + rpc.Prefix}, cache: c}
	r.hackathon = r.newHackathon()
	return r
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.PointsServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewPointsServiceClient(http.DefaultClient, r.srv.URL, opts...)
}

func (r *rig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(r.t.Context(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

func scan[T any](r *rig, sql string, args ...any) T {
	r.t.Helper()
	var v T
	if err := r.pool.QueryRow(r.t.Context(), sql, args...).Scan(&v); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func (r *rig) count(sql string, args ...any) int { return scan[int](r, sql, args...) }

func (r *rig) newHackathon() string {
	r.t.Helper()
	return scan[string](r, `INSERT INTO hackathon (name, start_date, end_date) VALUES ($1, now(), now() + interval '2 days') RETURNING id`,
		fmt.Sprintf("Edition %d", counter.Add(1)))
}

// user makes an account whose id is the tag with a counter on it, and whose email
// is what the mux gives the caller.
func (r *rig) user(tag string) string {
	r.t.Helper()
	id := fmt.Sprintf("%s-%d", tag, counter.Add(1))
	rpctest.User(r.t, r.pool, id)
	r.exec(`UPDATE "user" SET name = $2 WHERE id = $1`, id, "User "+tag)
	return id
}

// staff is an account that holds the role.
func (r *rig) staff(tag, role string) string {
	r.t.Helper()
	id := r.user(tag)
	rpctest.Admin(r.t, r.pool, id, role)
	return id
}

// hacker is an account registered for the hackathon with the status, and the
// participant row it holds.
func (r *rig) hacker(tag, status string) (userID, participantID string) {
	r.t.Helper()
	return r.hackerOf(r.hackathon, tag, status)
}

func (r *rig) hackerOf(hackathon, tag, status string) (userID, participantID string) {
	r.t.Helper()
	userID = r.user(tag)
	participantID = scan[string](r, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, first_name, last_name) VALUES ($1, $2, $3, 'Ada', $4) RETURNING id`,
		hackathon, userID, status, "Lovelace "+tag)
	return userID, participantID
}

// grant gives the participant points by a staff adjustment, the simplest row that
// counts.
func (r *rig) grant(participantID string, delta int) {
	r.t.Helper()
	r.exec(`INSERT INTO hackathon_point_adjustment (hackathon_id, participant_id, delta, reason) VALUES ($1, $2, $3, 'test grant')`,
		r.hackathon, participantID, delta)
}

// item is a store item; a negative stock is nobody counting.
func (r *rig) item(name string, itemPrice, stock int) string {
	r.t.Helper()
	var s *int
	if stock >= 0 {
		s = &stock
	}
	return scan[string](r, `INSERT INTO hackathon_store_item (hackathon_id, name, price, stock) VALUES ($1, $2, $3, $4) RETURNING id`, r.hackathon, name, itemPrice, s)
}

func (r *rig) stock(itemID string) *int32 {
	return scan[*int32](r, `SELECT stock FROM hackathon_store_item WHERE id = $1`, itemID)
}

// event is an event that runs from start for an hour, with a self check-in code
// when code is not empty.
func (r *rig) event(name, kind string, start time.Time, eventPoints int, code string) string {
	r.t.Helper()
	return scan[string](r, `INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time, points, self_check_in, check_in_code)
		VALUES ($1, $2, $3, 'Lobby', $4, $5, $6, $7 <> '', NULLIF($7, '')) RETURNING id`,
		r.hackathon, name, kind, start, start.Add(hour), eventPoints, code)
}

// attend records a check-in of the participant in the event.
func (r *rig) attend(eventID, participantID string, awarded int, method string, at time.Time) {
	r.t.Helper()
	r.exec(`INSERT INTO hackathon_event_attendee (event_id, participant_id, points_awarded, method, checked_in_at) VALUES ($1, $2, $3, $4, $5)`,
		eventID, participantID, awarded, method, at)
}

// balance is what the station shows on a scan.
func (r *rig) balance(scanner, participantID string) *queryv1.PointsServiceBalance {
	r.t.Helper()
	res, err := r.as(scanner).StoreLookupParticipant(r.t.Context(), connect.NewRequest(&queryv1.PointsServiceStoreLookupParticipantRequest{HackathonId: r.hackathon, ParticipantId: participantID}))
	if err != nil {
		r.t.Fatal(err)
	}
	return res.Msg.Balance
}

func newUUID(r *rig) string { return scan[string](r, `SELECT gen_random_uuid()::text`) }

func ptr[T any](v T) *T { return &v }

// violations are the messages of the buf.validate.Violations detail of err, in
// order: what the client reads for a request that broke a rule.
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
