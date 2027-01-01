// Command server is the query backend: a Gin service that listens on $PORT.
package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/api/idtoken"
	"google.golang.org/api/option"

	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/photos"
)

// dbTimeout bounds the readiness probe, so a database that is down or asleep
// answers 503 well before any platform timeout. dbCacheTTL is how long its
// answer is reused: see probe.
const (
	dbTimeout  = 2 * time.Second
	dbCacheTTL = 15 * time.Second
)

// probe is a readiness probe that costs the database one round trip per ttl,
// however many callers ask. /healthz/db answers anyone who can reach it, and each
// uncached probe would wake a sleeping Neon compute and take a pooled
// connection. A failure is cached like a success, so a database that is down is
// not hammered either. Callers that arrive while a probe runs wait for its answer.
type probe struct {
	run func(context.Context) error
	ttl time.Duration
	now func() time.Time

	mu  sync.Mutex
	at  time.Time // when err was measured; zero before the first probe.
	err error
}

func (p *probe) check(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.at.IsZero() && p.now().Sub(p.at) < p.ttl {
		return p.err
	}
	// The caller that starts the probe may hang up while others wait on it, and its
	// answer is everyone's for the next ttl.
	p.err = p.run(context.WithoutCancel(ctx))
	p.at = p.now()
	return p.err
}

// newEngine returns the engine every route is mounted on, with the two health
// routes. checkDB is the probe behind /healthz/db.
//
// A wrong method on a known path is 405, and a path that ends in a slash its
// pattern does not is 404, not a redirect. A path is matched as it was sent, so
// an encoded slash is not a separator, and plainPath refuses one that needs
// cleaning. A route parameter is handed over as it was sent too, still escaped.
func newEngine(checkDB func(context.Context) error) *gin.Engine {
	engine := gin.New()
	engine.HandleMethodNotAllowed = true
	engine.RedirectTrailingSlash = false
	engine.UseEscapedPath = true
	engine.UnescapePathValues = false
	engine.Use(plainPath)
	getHead(engine, "/healthz", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})
	getHead(engine, "/healthz/db", func(c *gin.Context) {
		if err := checkDB(c.Request.Context()); err != nil {
			// The cause stays in the log: a connection error names the host and
			// the user, and this route sits behind no secret.
			slog.Warn("database check failed", "err", err)
			http.Error(c.Writer, "unavailable", http.StatusServiceUnavailable)
			return
		}
		c.String(http.StatusOK, "ok")
	})
	return engine
}

// getHead routes GET and HEAD to handlers.
func getHead(routes gin.IRoutes, path string, handlers ...gin.HandlerFunc) {
	routes.Match([]string{http.MethodGet, http.MethodHead}, path, handlers...)
}

// run serves h on ln until ctx is cancelled, then drains in-flight requests.
func run(ctx context.Context, ln net.Listener, h http.Handler) error {
	// No ReadTimeout or WriteTimeout: they would cut a slow 20 MB upload, the
	// resume-book ZIP stream and long RPCs mid-flight, and Cloud Run's own 300 s
	// request timeout already bounds every request.
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	checkDB := func(context.Context) error { return errors.New("DATABASE_URL is not set") }
	var pool *pgxpool.Pool
	if url := os.Getenv("DATABASE_URL"); url != "" {
		var err error
		pool, err = db.Connect(ctx, url, os.Getenv)
		if err != nil {
			slog.Error("database pool failed", "err", err)
			os.Exit(1)
		}
		defer pool.Close()
		checkDB = (&probe{
			run: func(ctx context.Context) error { return db.Check(ctx, pool, dbTimeout) },
			ttl: dbCacheTTL,
			now: time.Now,
		}).check
	} else {
		slog.Warn("DATABASE_URL not set: database operations will fail")
	}

	addr := ":" + cmp.Or(os.Getenv("PORT"), "8080")
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		slog.Error("listen failed", "addr", addr, "err", err)
		os.Exit(1)
	}
	// Gin reads GIN_MODE itself and defaults to debug, which prints every route at
	// startup; the server runs in release mode unless the variable says otherwise.
	if os.Getenv(gin.EnvGinMode) == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	engine := newEngine(checkDB)
	// A hung fetch of Google's signing keys fails fast instead of holding every
	// gated request until its own deadline.
	keys, err := idtoken.NewValidator(context.Background(), option.WithHTTPClient(&http.Client{Timeout: 5 * time.Second}))
	if err != nil {
		slog.Error("token validator setup failed", "err", err)
		os.Exit(1)
	}
	engine.Use(callerGate(os.Getenv, keys.Validate))
	rpcCache, err := mountRPC(engine, pool)
	if err != nil {
		slog.Error("rpc setup failed", "err", err)
		os.Exit(1)
	}
	mountMetrics(engine, pool, os.Getenv)
	mountCron(engine, os.Getenv, newCronJobs(pool, rpcCache, os.Getenv, time.Now))
	mountBootcamp(engine, pool, os.Getenv)
	mountForms(engine, pool, os.Getenv)
	mountResume(engine, pool, rpcCache, os.Getenv)
	mountPhotos(engine, photos.FromEnv(os.Getenv))
	mountCSPReport(engine)
	slog.Info("listening", "addr", ln.Addr().String())
	if err := run(ctx, ln, engine); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}
