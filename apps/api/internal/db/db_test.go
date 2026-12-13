// ports: packages/db/src/client.ts (the pool settings; the TS side has no test)
package db_test

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

func env(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

// Connect does not dial, so the pool's settings can be read without a server.
func TestPoolConfigDefaults(t *testing.T) {
	t.Parallel()
	cfg, err := db.PoolConfig("postgres://u:p@localhost:1/query", env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != 20 || cfg.MinConns != 0 || cfg.MaxConnIdleTime != 60*time.Second || cfg.ConnConfig.ConnectTimeout != 3*time.Second {
		t.Errorf("pool = max %d, min %d, idle %v, connect %v; want 20, 0, 60s, 3s",
			cfg.MaxConns, cfg.MinConns, cfg.MaxConnIdleTime, cfg.ConnConfig.ConnectTimeout)
	}
	// The pooler cannot be trusted with named prepared statements.
	if got := cfg.ConnConfig.DefaultQueryExecMode; got != pgx.QueryExecModeCacheDescribe {
		t.Errorf("exec mode = %v, want QueryExecModeCacheDescribe", got)
	}
}

func TestPoolConfigReadsTheEnvironment(t *testing.T) {
	t.Parallel()
	vars := map[string]string{"DB_POOL_MAX": "7", "DB_POOL_MIN": "2", "DB_CONNECTION_TIMEOUT_MS": "1500"}
	cfg, err := db.PoolConfig("postgres://u:p@localhost:1/query", env(vars))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != 7 || cfg.MinConns != 2 || cfg.ConnConfig.ConnectTimeout != 1500*time.Millisecond {
		t.Errorf("pool = max %d, min %d, connect %v; want 7, 2, 1.5s", cfg.MaxConns, cfg.MinConns, cfg.ConnConfig.ConnectTimeout)
	}

	// DB_CONNECTION_TIMEOUT_MS=0 is no limit, not a wait that fails at once.
	cfg, err = db.PoolConfig("postgres://u:p@localhost:1/query", env(map[string]string{"DB_CONNECTION_TIMEOUT_MS": "0"}))
	if err != nil || cfg.ConnConfig.ConnectTimeout != 0 || cfg.ConnConfig.Tracer != nil {
		t.Errorf("DB_CONNECTION_TIMEOUT_MS=0: connect %v, tracer %v, %v; want no timeout and no wait bound", cfg.ConnConfig.ConnectTimeout, cfg.ConnConfig.Tracer, err)
	}

	// A variable that is set and empty is as good as unset.
	cfg, err = db.PoolConfig("postgres://u:p@localhost:1/query", env(map[string]string{"DB_POOL_MAX": ""}))
	if err != nil || cfg.MaxConns != 20 {
		t.Errorf("empty DB_POOL_MAX: max %d, %v; want the default 20", cfg.MaxConns, err)
	}

	for key := range maps.Keys(vars) {
		_, err := db.PoolConfig("postgres://u:p@localhost:1/query", env(map[string]string{key: "many"}))
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s=many: %v, want an error naming %s", key, err, key)
		}
	}
}

func TestConnectRefusesAPoolWithNoConnections(t *testing.T) {
	t.Parallel()
	pool, err := db.Connect(t.Context(), "postgres://u:p@localhost:1/query", env(map[string]string{"DB_POOL_MAX": "0"}))
	if err == nil {
		pool.Close()
		t.Fatal("Connect accepted DB_POOL_MAX=0")
	}
}

func TestConnectRejectsGarbage(t *testing.T) {
	t.Parallel()
	if _, err := db.Connect(t.Context(), "postgres://host:notaport/db", env(nil)); err == nil {
		t.Fatal("Connect accepted a bad port")
	}
}

// A remote database is reached over TLS that checks the certificate, whatever
// sslmode says, and never over plaintext.
func TestConnectVerifiesRemoteTLS(t *testing.T) {
	t.Parallel()
	const host = "ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech"
	const remote = "postgres://u:p@" + host + "/neondb"
	for _, mode := range []string{"require", "verify-full"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			cfg, err := db.PoolConfig(remote+"?sslmode="+mode, env(nil))
			if err != nil {
				t.Fatal(err)
			}
			tls := cfg.ConnConfig.TLSConfig
			if tls == nil || tls.InsecureSkipVerify {
				t.Fatalf("sslmode=%s left the certificate unchecked: %+v", mode, tls)
			}
			if tls.ServerName != host {
				t.Errorf("ServerName = %q, want %q", tls.ServerName, host)
			}
		})
	}

	for name, query := range map[string]string{
		"plaintext":             "?sslmode=disable",
		"a plaintext fall back": "?sslmode=prefer",
		"allow":                 "?sslmode=allow",
		"no sslmode":            "",
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			t.Parallel()
			if _, err := db.PoolConfig(remote+query, env(nil)); err == nil {
				t.Fatal("PoolConfig accepted a remote host without TLS")
			}
			if _, err := db.MigrationConfig(remote + query); err == nil {
				t.Fatal("MigrationConfig accepted a remote host without TLS")
			}
		})
	}

	t.Run("refuses a mounted Cloud SQL socket as it does a remote host", func(t *testing.T) {
		t.Parallel()
		const socket = "postgres://u:p@/query?host=%2Fcloudsql%2Fproj%3Aus-east1%3Adb&sslmode=disable"
		if _, err := db.PoolConfig(socket, env(nil)); err == nil {
			t.Fatal("PoolConfig accepted a /cloudsql socket without TLS")
		}
	})

	t.Run("leaves a local host as written", func(t *testing.T) {
		t.Parallel()
		cfg, err := db.PoolConfig("postgres://u:p@127.0.0.1:5432/query?sslmode=disable", env(nil))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ConnConfig.TLSConfig != nil {
			t.Error("a local sslmode=disable connection got TLS")
		}
	})
}

func TestDirectURL(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, in, want, wantErr string }{
		{
			name: "takes -pooler off a Neon pooled host",
			in:   "postgresql://u@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech/neondb?sslmode=require",
			want: "postgresql://u@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb?sslmode=require",
		},
		{
			name: "keeps the port",
			in:   "postgresql://u@ep-cool-rain-123456-pooler.us-east-2.aws.neon.tech:5432/neondb",
			want: "postgresql://u@ep-cool-rain-123456.us-east-2.aws.neon.tech:5432/neondb",
		},
		{
			name: "leaves a Neon direct host alone",
			in:   "postgresql://u@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb",
			want: "postgresql://u@ep-cool-rain-123456.us-east-2.aws.neon.tech/neondb",
		},
		{
			name: "leaves local Postgres alone",
			in:   "postgresql://postgres@localhost:5432/query",
			want: "postgresql://postgres@localhost:5432/query",
		},
		{
			name:    "refuses a pooler it cannot map",
			in:      "postgresql://u@db-pooler.example.com/query",
			wantErr: "direct connection string",
		},
		{
			name: "leaves a host that only has pooler in a label",
			in:   "postgresql://u@ep-cool-rain-123456.pooler-eu-1.neon.tech/neondb",
			want: "postgresql://u@ep-cool-rain-123456.pooler-eu-1.neon.tech/neondb",
		},
		{
			name:    "refuses -pooler in the domain of a Neon host",
			in:      "postgresql://u@ep-cool-rain-123456-pooler.x-pooler.neon.tech/neondb",
			wantErr: "direct connection string",
		},
		{name: "returns what it cannot parse", in: "postgres://u@%zz/db", want: "postgres://u@%zz/db"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, err := db.DirectURL(c.in)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Errorf("DirectURL(%q) = %q, %v, want an error naming %s", c.in, got, err, c.wantErr)
				}
				return
			}
			if err != nil || got != c.want {
				t.Errorf("DirectURL(%q) = %q, %v, want %q", c.in, got, err, c.want)
			}
		})
	}
}

func TestWithDatabase(t *testing.T) {
	t.Parallel()
	got, err := db.WithDatabase("postgres://localhost:5432/query?sslmode=disable", "other")
	if want := "postgres://localhost:5432/other?sslmode=disable"; err != nil || got != want {
		t.Errorf("WithDatabase = %q, %v, want %q", got, err, want)
	}
	if got, err := db.WithDatabase("postgres://u:p@%zz/db", "other"); err == nil {
		t.Errorf("WithDatabase on an unreadable URL = %q, want an error", got)
	}
}

func TestIsLocalHost(t *testing.T) {
	t.Parallel()
	for host, want := range map[string]bool{
		"localhost": true, "LOCALHOST": true, "127.0.0.1": true, "::1": true,
		"/var/run/postgresql": true, "/tmp": true, "/run/postgresql": true, "/run/postgresql/17": true,
		"/cloudsql/proj:us-east1:db": false, "/": false, "/home/ada": false, "/tmp/../cloudsql/x": false,
		"/tmpx": false, "/run/postgresql/../../cloudsql/x": false, "/tmp/sock": false,
		"db.example.com": false, "ep-x.us-east-2.aws.neon.tech": false, "": false, "10.0.0.5": false,
	} {
		if got := db.IsLocalHost(host); got != want {
			t.Errorf("IsLocalHost(%q) = %v, want %v", host, got, want)
		}
	}
}

// An expired deadline fails before any dial, so no server is needed.
func TestCheckStopsAtItsTimeout(t *testing.T) {
	t.Parallel()
	pool, err := db.Connect(t.Context(), "postgres://u:p@localhost:1/query", env(nil))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Check(t.Context(), pool, time.Nanosecond); err == nil {
		t.Fatal("Check returned nil past its timeout")
	}
}

// With every connection busy, a caller with no deadline of its own gives up
// after DB_CONNECTION_TIMEOUT_MS instead of queueing for ever, and a query that
// got a connection may run longer than that.
func TestTheWaitForAFreeConnectionIsBounded(t *testing.T) {
	t.Parallel()
	_, dbURL := testdb.New(t)
	cfg, err := db.PoolConfig(dbURL, env(map[string]string{"DB_POOL_MAX": "1", "DB_CONNECTION_TIMEOUT_MS": "2000"}))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	held, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = pool.Exec(context.Background(), "SELECT 1")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Exec on a full pool = %v, want context.DeadlineExceeded", err)
	}
	if waited := time.Since(start); waited > 10*time.Second {
		t.Errorf("waited %v for a connection, want about 2s", waited)
	}
	held.Release()

	if _, err := pool.Exec(context.Background(), "SELECT pg_sleep(2.5)"); err != nil {
		t.Errorf("a query longer than the wait: %v", err)
	}
}

func TestCheckAnswersOnARealDatabase(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	if err := db.Check(t.Context(), pool, 2*time.Second); err != nil {
		t.Fatal(err)
	}
}
