package points_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// kit seeds one test's database.
type kit struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func newKit(t *testing.T) *kit {
	t.Helper()
	pool, _ := testdb.New(t)
	return &kit{t: t, pool: pool}
}

var counter atomic.Int64

func (k *kit) exec(sql string, args ...any) {
	k.t.Helper()
	if _, err := k.pool.Exec(context.Background(), sql, args...); err != nil {
		k.t.Fatalf("%s: %v", sql, err)
	}
}

func queryOne[T any](k *kit, sql string, args ...any) T {
	k.t.Helper()
	var v T
	if err := k.pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		k.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// user is an account named for its tag, with an email of its own.
func (k *kit) user(tag string) string {
	k.t.Helper()
	id := fmt.Sprintf("pt-%s-%d", tag, counter.Add(1))
	k.exec(`INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, id, id+"@example.test", "User "+tag)
	return id
}

func (k *kit) hackathon() string {
	k.t.Helper()
	return queryOne[string](k, `INSERT INTO hackathon (name, start_date, end_date) VALUES ($1, now(), now() + interval '2 days') RETURNING id`,
		fmt.Sprintf("Edition %d", counter.Add(1)))
}

// participant is a registration of a fresh account, with the first and last name given.
func (k *kit) participant(hackathon, status, first, last string) (id, userID string) {
	k.t.Helper()
	userID = k.user(first + last)
	id = queryOne[string](k, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, first_name, last_name) VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, '')) RETURNING id`,
		hackathon, userID, status, first, last)
	return id, userID
}

// event is an event of the edition, from start for length.
func (k *kit) event(hackathon, name, typ string, start time.Time, length time.Duration, points int) string {
	k.t.Helper()
	return queryOne[string](k, `INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time, points) VALUES ($1, $2, $3, 'Lobby', $4, $5, $6) RETURNING id`,
		hackathon, name, typ, start, start.Add(length), points)
}

// attended records a check-in at the time, without going through the rules.
func (k *kit) attended(eventID, participantID string, points *int, at time.Time) {
	k.t.Helper()
	k.exec(`INSERT INTO hackathon_event_attendee (event_id, participant_id, points_awarded, method, checked_in_at) VALUES ($1, $2, $3, 'scan', $4)`, eventID, participantID, points, at)
}

func (k *kit) adjust(hackathon, participantID string, delta int) {
	k.t.Helper()
	k.exec(`INSERT INTO hackathon_point_adjustment (hackathon_id, participant_id, delta, reason) VALUES ($1, $2, $3, 'test')`, hackathon, participantID, delta)
}

// purchase is a sale of total points, voided or not. A nil participant is a sale
// whose registration was deleted.
func (k *kit) purchase(hackathon string, participantID *string, total int, voided bool) {
	k.t.Helper()
	k.exec(`INSERT INTO hackathon_store_purchase (id, hackathon_id, participant_id, participant_name, item_name, unit_price, quantity, total, stock_tracked, voided_at)
		VALUES (gen_random_uuid(), $1, $2, 'Buyer', 'Sticker', $3, 1, $3, false, CASE WHEN $4::boolean THEN now() ELSE NULL END)`, hackathon, participantID, total, voided)
}

func (k *kit) count(sql string, args ...any) int { return queryOne[int](k, sql, args...) }

func ptr[T any](v T) *T { return &v }

// code is the connect code of err, or 0 when it is nil.
func code(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

// message is what the client of a refusal reads.
func message(err error) string {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Message()
	}
	return ""
}
