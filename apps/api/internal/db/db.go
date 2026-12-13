// Package db opens the connection pool and the migration connections.
package db

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
)

// IsLocalHost reports whether host is this machine: localhost, a loopback
// address or the unix socket directory of a local Postgres, which is where pgx
// looks by default, or under /run/postgresql. Any other path may be a mounted
// socket to a remote database, such as /cloudsql/PROJECT:REGION:NAME, so it is
// not local: it gets the TLS rule of a remote host, and no seed or test run.
func IsLocalHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	dir := path.Clean(host)
	return dir == "/tmp" || dir == "/private/tmp" || dir == "/var/run/postgresql" ||
		dir == "/run/postgresql" || strings.HasPrefix(dir, "/run/postgresql/")
}

// requireTLS makes conn fit for a remote host. pgx reads sslmode=require as
// encrypt without checking the certificate, the libpq meaning, where
// node-postgres reads the same URL as verify-full. A remote host gets the
// stricter reading, against the system roots, so the two backends cannot differ
// on one URL. A remote host with no TLS at all, a plaintext fallback included,
// is refused. Go has no NODE_ENV, so this always applies.
func requireTLS(conn *pgx.ConnConfig) error {
	var err error
	if conn.TLSConfig, err = verifiedTLS(conn.Host, conn.TLSConfig); err != nil {
		return err
	}
	for _, fb := range conn.Fallbacks {
		if fb.TLSConfig, err = verifiedTLS(fb.Host, fb.TLSConfig); err != nil {
			return err
		}
	}
	return nil
}

func verifiedTLS(host string, c *tls.Config) (*tls.Config, error) {
	if IsLocalHost(host) {
		return c, nil
	}
	if c == nil {
		return nil, fmt.Errorf("db: %s needs TLS: use sslmode=require or stronger", host)
	}
	if c.InsecureSkipVerify {
		c = c.Clone()
		c.InsecureSkipVerify = false
		c.ServerName = host
	}
	return c, nil
}

// envInt is the integer getenv holds for key, or def when it is unset or empty.
func envInt(getenv func(string) string, key string, def int) (int, error) {
	v := getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("db: %s is not a whole number: %q", key, v)
	}
	return n, nil
}

// PoolConfig is the request path's pool for rawURL, with the settings of
// packages/db/src/client.ts: DB_POOL_MAX (default 20), DB_POOL_MIN (0) and
// DB_CONNECTION_TIMEOUT_MS (3000) from getenv, and idle connections kept 60 s.
// DB_CONNECTION_TIMEOUT_MS bounds both opening a connection and waiting for a
// free one, as node-postgres's connectionTimeoutMillis did.
func PoolConfig(rawURL string, getenv func(string) string) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(rawURL)
	if err != nil {
		// pgx masks the password in this error.
		return nil, fmt.Errorf("db: parse connection string: %w", err)
	}
	if err := requireTLS(cfg.ConnConfig); err != nil {
		return nil, err
	}
	maxConns, err := envInt(getenv, "DB_POOL_MAX", 20)
	if err != nil {
		return nil, err
	}
	minConns, err := envInt(getenv, "DB_POOL_MIN", 0)
	if err != nil {
		return nil, err
	}
	timeoutMS, err := envInt(getenv, "DB_CONNECTION_TIMEOUT_MS", 3000)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = int32(maxConns) //nolint:gosec // G115: a pool size far below int32.
	cfg.MinConns = int32(minConns) //nolint:gosec // G115: see above.
	cfg.MaxConnIdleTime = 60 * time.Second
	cfg.ConnConfig.ConnectTimeout = time.Duration(timeoutMS) * time.Millisecond
	// 0 is no limit, as it was in node-postgres and is for pgx's ConnectTimeout,
	// not a wait that fails at once.
	if timeoutMS > 0 {
		cfg.ConnConfig.Tracer = acquireWait(cfg.ConnConfig.ConnectTimeout)
	}
	// Neon's -pooler endpoint is PgBouncer in transaction mode, which hands each
	// transaction a different server connection, so a named prepared statement
	// made by the default exec mode can be missing on the next one. This mode
	// keeps only the statement's type description and sends the query itself on
	// the unnamed statement.
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	return cfg, nil
}

// acquireWait bounds the wait for a free connection, which pgxpool has no
// setting for: with every connection busy, a request would otherwise queue until
// its own deadline, and a cached load, which has none, for ever. pgxpool waits
// under the context TraceAcquireStart returns and runs the query under the
// caller's, so the deadline covers the wait and not the query.
type acquireWait time.Duration

type acquireCancel struct{}

func (w acquireWait) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(w))
	return context.WithValue(ctx, acquireCancel{}, cancel)
}

func (acquireWait) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireEndData) {
	if cancel, ok := ctx.Value(acquireCancel{}).(context.CancelFunc); ok {
		cancel()
	}
}

// ConnConfig.Tracer must be a QueryTracer; acquireWait traces nothing else.
func (acquireWait) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (acquireWait) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Connect opens the pool without dialling: the first query does, so a missing
// or wrong database costs nothing until something uses it.
func Connect(ctx context.Context, rawURL string, getenv func(string) string) (*pgxpool.Pool, error) {
	cfg, err := PoolConfig(rawURL, getenv)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("db: open pool: %w", err)
	}
	return pool, nil
}

// Check is the readiness probe: SELECT 1, bounded by timeout.
func Check(ctx context.Context, pool *pgxpool.Pool, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return dbq.New(pool).Ping(ctx)
}

// MigrationConfig is the connection a migration runs on: rawURL as written, with
// the TLS rules of the pool. rawURL is a direct endpoint (see DirectURL): a
// migration holds a session-level advisory lock, and a PgBouncer in transaction
// mode would hand it to another session.
func MigrationConfig(rawURL string) (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig(rawURL)
	if err != nil {
		// pgx masks the password in this error.
		return nil, fmt.Errorf("db: parse connection string: %w", err)
	}
	if err := requireTLS(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// DirectURL is rawURL pointed at the direct endpoint, which a migration needs:
// a Neon pooled host, `ep-NAME-pooler.REGION.neon.tech`, loses the `-pooler` of its
// first label. Any other host is returned as given, local Postgres included,
// except a non-Neon host that names a pooler, which cannot be mapped and is
// refused.
func DirectURL(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		// pgx reports the unreadable URL later, with the password masked.
		return rawURL, nil //nolint:nilerr // See above.
	}
	host := u.Hostname()
	if !strings.Contains(host, "-pooler") {
		return rawURL, nil
	}
	endpoint, domain, _ := strings.Cut(host, ".")
	direct, isPooled := strings.CutSuffix(endpoint, "-pooler")
	if !strings.HasSuffix(host, ".neon.tech") || !isPooled || strings.Contains(domain, "-pooler") {
		return "", fmt.Errorf("db: %q is a pooler host this cannot map to a direct one: set DATABASE_URL to the direct connection string", host)
	}
	port := u.Port()
	u.Host = direct + "." + domain
	if port != "" {
		u.Host += ":" + port
	}
	return u.String(), nil
}

// WithDatabase is rawURL pointed at another database on the same server.
func WithDatabase(rawURL, name string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", errors.New("db: not a valid connection URL")
	}
	u.Path = "/" + name
	return u.String(), nil
}
