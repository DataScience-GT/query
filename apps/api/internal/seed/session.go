package seed

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CreateSession gives the user with this email a session that lasts as long as
// Auth.js gives one, 30 days, and returns its token: a random UUID, as Auth.js
// makes them.
func CreateSession(ctx context.Context, pool *pgxpool.Pool, email string) (string, error) {
	var token string
	err := pool.QueryRow(ctx, `INSERT INTO session ("sessionToken", "userId", expires)
		SELECT gen_random_uuid()::text, id, now() + interval '30 days' FROM "user" WHERE lower(email) = lower($1)
		RETURNING "sessionToken"`, email).Scan(&token)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("no user with the email %q", email)
	}
	return token, err
}
