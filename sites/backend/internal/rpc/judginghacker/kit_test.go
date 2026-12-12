// ports: none, the helpers of the tests in this package
package judginghacker_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/mail/mailtest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/judginghacker"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// origin is where the claim links of the mail point.
const origin = "https://portal.example.test"

// rig is the service behind the real mux, over a fresh database with one edition
// that is under way. Its mux has a cache, so what a write evicts can be seen, and
// its mail goes to an outbox.
type rig struct {
	t      *testing.T
	pool   *pgxpool.Pool
	cache  *cache.Cache
	outbox *mailtest.Outbox
	url    string
	// hack is the edition, which started yesterday and ends tomorrow.
	hack string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	r := &rig{t: t, pool: pool, cache: cache.New(cache.Options{}), outbox: &mailtest.Outbox{}}
	t.Cleanup(r.cache.Close)
	env := map[string]string{"AUTH_URL": origin + "/"}
	svc := judginghacker.New(pool, r.outbox, func(k string) string { return env[k] })
	m := rpc.NewMux(rpc.Config{
		Store: auth.NewStore(pool),
		Cache: r.cache,
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			id := h.Get("x-test-caller")
			if id == "" {
				return nil, nil
			}
			name := "Name of " + id
			return &auth.User{ID: id, Email: id + "@gatech.edu", Name: &name}, nil
		},
	})
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewJudgingHackerServiceHandler(svc, opts...)
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	r.url = srv.URL + rpc.Prefix
	r.hack = r.edition(24*time.Hour, 24*time.Hour)
	return r
}

// as is a client that calls as the user, or anonymously when it is empty.
func (r *rig) as(user string) queryv1connect.JudgingHackerServiceClient {
	var opts []connect.ClientOption
	if user != "" {
		opts = append(opts, rpctest.As(user))
	}
	return queryv1connect.NewJudgingHackerServiceClient(http.DefaultClient, r.url, opts...)
}

func (r *rig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(r.t.Context(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

func one[T any](r *rig, sql string, args ...any) T {
	r.t.Helper()
	var v T
	if err := r.pool.QueryRow(r.t.Context(), sql, args...).Scan(&v); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// id runs an INSERT ... RETURNING id.
func (r *rig) id(sql string, args ...any) string { return one[string](r, sql, args...) }

func (r *rig) count(sql string, args ...any) int { return one[int](r, sql, args...) }

func (r *rig) strings(sql string, args ...any) []string {
	r.t.Helper()
	rows, err := r.pool.Query(r.t.Context(), sql, args...)
	if err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

var counter atomic.Int64

// edition is an edition that started `since` ago and ends `until` from now.
func (r *rig) edition(since, until time.Duration) string {
	now := time.Now()
	return r.id(`INSERT INTO hackathon (name, start_date, end_date) VALUES ($1, $2, $3) RETURNING id`,
		fmt.Sprintf("Edition %d", counter.Add(1)), now.Add(-since), now.Add(until))
}

// user is an account whose email is "<id>@gatech.edu", the address the mux gives
// its session.
func (r *rig) user(id string) string {
	r.exec(`INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, id, id+"@gatech.edu", "Name of "+id)
	return id
}

// hacker is a user the event has checked in.
func (r *rig) hacker(id string) string {
	r.user(id)
	r.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, 'checked_in')`, r.hack, id)
	return id
}

func (r *rig) staff(id, role string) string {
	r.user(id)
	rpctest.Admin(r.t, r.pool, id, role)
	return id
}

func (r *rig) config(set string) {
	r.t.Helper()
	r.exec(`INSERT INTO judging_config (hackathon_id) VALUES ($1) ON CONFLICT DO NOTHING`, r.hack)
	r.exec(`UPDATE judging_config SET `+set+` WHERE hackathon_id = $1`, r.hack)
}

func (r *rig) entry(title string, participants int) string {
	return r.id(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories, participant_count)
		VALUES ($1, 'devpost', $2, '{}', '{}', '{}', '{}', $3) RETURNING id`, r.hack, title, participants)
}

// member is a place on the project's team, claimed by the user when one is given.
func (r *rig) member(entry, name, email string, user *string) string {
	if user != nil {
		r.exec(`INSERT INTO "user" (id, email) VALUES ($1, $2) ON CONFLICT DO NOTHING`, *user, *user+"@gatech.edu")
	}
	return r.id(`INSERT INTO judging_entry_member (hackathon_id, entry_id, name, email, user_id) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		r.hack, entry, name, email, user)
}

// holds is the user claiming a place on a new project, as MyClaim finds it.
func (r *rig) holds(user, title string) (entry, member string) {
	entry = r.entry(title, 1)
	return entry, r.member(entry, "Name of "+user, user+"@gatech.edu", &user)
}

// claimLink is the place's claim link, which expires with the event unless it says
// otherwise.
func (r *rig) claimLink(member, token string, expires time.Duration) {
	r.exec(`INSERT INTO judging_claim_link (member_id, hackathon_id, token, expires_at) VALUES ($1, $2, $3, now() + $4 * interval '1 second')`,
		member, r.hack, token, expires.Seconds())
}

// token is a claim token of the length a real one has.
func token(n int) string { return strings.Repeat("t", 42) + fmt.Sprint(n%10) }

func (r *rig) claimed(member string) *string {
	r.t.Helper()
	return one[*string](r, `SELECT user_id FROM judging_entry_member WHERE id = $1`, member)
}

func (r *rig) ban(email string) {
	r.exec(`INSERT INTO hackathon_ban (email, reason) VALUES ($1, 'test')`, email)
}

type audited struct {
	userID, resourceID, severity string
	metadata                     map[string]any
}

func (r *rig) audits(action string) []audited {
	r.t.Helper()
	rows, err := r.pool.Query(r.t.Context(), `SELECT coalesce(user_id, ''), coalesce(resource_id, ''), severity::text, metadata FROM audit_logs WHERE action = $1 ORDER BY created_at, id`, action)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	var out []audited
	for rows.Next() {
		var a audited
		if err := rows.Scan(&a.userID, &a.resourceID, &a.severity, &a.metadata); err != nil {
			r.t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

// overview keeps a cached judging value the writes sweep, and says whether it is
// still there.
func (r *rig) cacheOverview() { r.cache.Set("judging:"+r.hack+":overview", "cached", time.Minute) }

func (r *rig) overviewCached() bool {
	_, ok := cache.Get[string](r.cache, "judging:"+r.hack+":overview")
	return ok
}

// refused fails the test unless err is the Connect error with code and message.
func refused(t *testing.T, what string, err error, code connect.Code, message string) {
	t.Helper()
	rpctest.Refused(t, what, err, code, message)
}

// refusedWith fails the test unless err has code, whatever it says.
func refusedWith(t *testing.T, what string, err error, code connect.Code) {
	t.Helper()
	if connect.CodeOf(err) != code {
		t.Errorf("%s: got %v, want %s", what, err, code)
	}
}

func ptr[T any](v T) *T { return &v }

// Words of the refusals a hacker reads.
const (
	notCheckedIn = "Check in at the event first. Find a volunteer and have your badge scanned, then come back to this page."
	linkUnusable = "This claim link has been used or has expired. Ask an organizer at the help desk for a new one."
)
