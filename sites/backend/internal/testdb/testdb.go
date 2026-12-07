// Package testdb gives each Go test its own Postgres database, cloned from a
// template that the goose migrations built. Tests use TEST_DATABASE_URL only,
// which must point at a disposable local server.
package testdb

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/db/migrations"
	"github.com/DataScience-GT/query/sites/backend/internal/db"
	"github.com/DataScience-GT/query/sites/backend/internal/migrate"
)

const envKey = "TEST_DATABASE_URL"

// Guard reports why rawURL is not a safe place to run tests, or nil. It judges
// the hosts pgx will dial, the primary and every fallback, after pgx has read
// the URL: a host the URL leaves out is whatever pgx defaults to (PGHOST, a
// unix socket or localhost). Query keys that override what the URL says about
// where it points are refused outright.
func Guard(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return errors.New(envKey + " is not set")
	}
	if strings.Contains(strings.ToLower(rawURL), "neon.tech") {
		return errors.New(envKey + " points at neon.tech")
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return errors.New(envKey + " is not a postgres:// URL")
	}
	for _, key := range []string{"host", "hostaddr", "dbname", "database", "service"} {
		if u.Query().Has(key) {
			return fmt.Errorf("%s sets %s in the query, which overrides the URL", envKey, key)
		}
	}
	cfg, err := pgconn.ParseConfig(rawURL)
	if err != nil {
		return errors.New(envKey + " is not a valid connection string")
	}
	hosts := []string{cfg.Host}
	for _, fb := range cfg.Fallbacks {
		hosts = append(hosts, fb.Host)
	}
	for _, host := range hosts {
		if !db.IsLocalHost(host) {
			return fmt.Errorf("%s host %q is not local", envKey, host)
		}
	}
	return nil
}

// serverURL is TEST_DATABASE_URL, after the guard. The test is skipped under
// -short and when the variable is unset, so `go test` works without Postgres.
func serverURL(t testing.TB) string {
	t.Helper()
	if testing.Short() {
		t.Skip("database test: skipped by -short")
	}
	base := strings.TrimSpace(os.Getenv(envKey))
	if base == "" {
		t.Skip(envKey + " is not set")
	}
	if err := Guard(base); err != nil {
		t.Fatalf("refusing to run: %v", err)
	}
	return base
}

// create makes a database on the server, a clone of template when that is not
// empty, and drops it when the test ends. It returns the database's URL.
func create(t testing.TB, base, template string) string {
	t.Helper()
	name, err := randomName()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect to %s: %v", envKey, err)
	}
	defer func() { _ = admin.Close(context.WithoutCancel(ctx)) }()
	q := "CREATE DATABASE " + quote(name)
	if template != "" {
		q += " TEMPLATE " + quote(template)
	}
	if _, err := admin.Exec(ctx, q); err != nil {
		t.Fatalf("create the test database: %v", err)
	}
	t.Cleanup(func() { drop(base, name) })
	dbURL, err := db.WithDatabase(base, name)
	if err != nil {
		t.Fatal(err)
	}
	return dbURL
}

// Empty is the URL of a new database with nothing in it, dropped when the test
// ends.
func Empty(t testing.TB) string {
	t.Helper()
	return create(t, serverURL(t), "")
}

// Drizzle is the URL of a new database as `drizzle-kit push` leaves it: the
// baseline's schema and no goose ledger.
func Drizzle(t testing.TB) string {
	t.Helper()
	return clone(t, "query_drz_", runBaseline)
}

func runBaseline(ctx context.Context, dbURL string) error {
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	// With no arguments Exec uses the simple protocol, which runs a whole script.
	_, err = conn.Exec(ctx, migrations.Baseline)
	return err
}

// clone is a new database cloned from the template that build makes, once per
// server and migration hash, under the name prefix.
func clone(t testing.TB, prefix string, build func(ctx context.Context, dbURL string) error) string {
	t.Helper()
	base := serverURL(t)
	ctx := t.Context()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect to %s: %v", envKey, err)
	}
	template, err := ensureTemplate(ctx, admin, base, prefix, build)
	_ = admin.Close(context.WithoutCancel(ctx))
	if err != nil {
		t.Fatalf("build the template database: %v", err)
	}
	return create(t, base, template)
}

// New returns a pool on a fresh database with the migrations applied, and that
// database's URL, for a child process that needs to reach the same rows. The
// database is dropped when the test ends. The pool carries the tracer that
// CountQueries reads.
func New(t testing.TB) (pool *pgxpool.Pool, dbURL string) {
	t.Helper()
	dbURL = clone(t, "query_tpl_", migrateUp)
	// The pool's defaults, whatever DB_POOL_* the shell holds.
	cfg, err := db.PoolConfig(dbURL, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Tracer = tracer{}
	pool, err = pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, dbURL
}

// ensureTemplate builds the template database for the current migrations, named
// by prefix and a hash of them, once per server: concurrent test binaries queue on an
// advisory lock. A template counts as built when it is marked IS_TEMPLATE,
// which is the last step, so a build that died halfway is rebuilt.
func ensureTemplate(ctx context.Context, admin *pgx.Conn, base, prefix string, build func(ctx context.Context, dbURL string) error) (string, error) {
	hash := sha256.New()
	files, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return "", err
	}
	for _, f := range files {
		data, err := fs.ReadFile(migrations.FS, f.Name())
		if err != nil {
			return "", err
		}
		hash.Write([]byte(f.Name()))
		hash.Write(data)
	}
	name := prefix + hex.EncodeToString(hash.Sum(nil)[:6])

	if _, err := admin.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended($1, 0))", name); err != nil {
		return "", err
	}
	defer func() {
		_, _ = admin.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock(hashtextextended($1, 0))", name)
	}()

	var built bool
	err = admin.QueryRow(ctx, "SELECT coalesce((SELECT datistemplate FROM pg_database WHERE datname = $1), false)", name).Scan(&built)
	if err != nil || built {
		return name, err
	}
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+quote(name)+" WITH (FORCE)"); err != nil {
		return "", err
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quote(name)); err != nil {
		return "", err
	}
	rawURL, err := db.WithDatabase(base, name)
	if err != nil {
		return "", err
	}
	if err := build(ctx, rawURL); err != nil {
		return "", fmt.Errorf("fill %s: %w", name, err)
	}
	_, err = admin.Exec(ctx, "ALTER DATABASE "+quote(name)+" IS_TEMPLATE true")
	return name, err
}

func migrateUp(ctx context.Context, dbURL string) error {
	conn, err := migrate.Open(dbURL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_, err = migrate.Up(ctx, conn)
	return err
}

// drop removes a test database. It runs after the test's context is gone, so it
// dials its own connection.
func drop(base, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		return
	}
	defer func() { _ = admin.Close(ctx) }()
	_, _ = admin.Exec(ctx, "DROP DATABASE IF EXISTS "+quote(name)+" WITH (FORCE)")
}

func randomName() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "query_test_" + hex.EncodeToString(b), nil
}

func quote(identifier string) string { return pgx.Identifier{identifier}.Sanitize() }
