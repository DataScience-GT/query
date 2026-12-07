package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	domain "github.com/DataScience-GT/query/sites/backend/internal/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/mail"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
	"github.com/DataScience-GT/query/sites/backend/internal/reminders"
	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
)

// cronJobs are the two jobs of the daily run. A nil *cronJobs is no database.
type cronJobs struct {
	reminders func(context.Context) (reminders.Run, error)
	// sweep takes the Discord volunteer role back from volunteers whose term has
	// run out, which has no event of its own. It never fails: it takes at most 15
	// people and gives up after 20 seconds, so it cannot hold up the reminders or
	// push a run past Scheduler's deadline; what it does not reach is picked up the
	// next day.
	sweep func(context.Context) (checked, synced int)
}

// newCronJobs is the jobs on pool, which may be nil.
func newCronJobs(pool *pgxpool.Pool, getenv func(string) string) *cronJobs {
	if pool == nil {
		return nil
	}
	d, sender := domain.FromEnv(pool, getenv), mail.FromEnv(getenv)
	return &cronJobs{
		reminders: func(ctx context.Context) (reminders.Run, error) {
			return reminders.Send(ctx, pool, sender, time.Now())
		},
		sweep: func(ctx context.Context) (int, int) { return d.SweepExpired(ctx, domain.SweepOptions{}) },
	}
}

// mountCron serves what Cloud Scheduler calls through the Next route at the same
// path, which forwards its Authorization header. App Hosting has no scheduler, so
// Cloud Scheduler posts here with the shared secret.
//
// POST /cron/application-reminders is the daily nudge to finish an application,
// and the daily sweep of Discord roles. Never cached: every call has to do the
// work.
//
// Without CRON_SECRET the route answers 404, as if it did not exist, so a deploy
// that forgot the secret is not an open endpoint. A wrong or missing token is a
// 401. A repeated run is harmless, since reminders.Send mails each draft at most
// once, but the limit below still keeps a guessing attack from running unchecked.
func mountCron(engine *gin.Engine, getenv func(string) string, jobs *cronJobs) {
	secret := getenv("CRON_SECRET")
	shared := ratelimit.NewShared(upstash.FromEnv(getenv), ratelimit.NewBucket(nil))
	engine.POST("/cron/application-reminders", func(c *gin.Context) {
		if secret == "" {
			c.String(http.StatusNotFound, "Not found")
			return
		}
		c.Header("Cache-Control", "no-store")
		// Before the token is looked at, so wrong guesses count. One scheduled run a
		// day, plus a few by hand, is far inside this.
		ip := cmp.Or(c.GetHeader(auth.ClientIPHeader), "unknown")
		if !shared.Consume(c.Request.Context(), "cron-application-reminders:"+ip, ratelimit.TenPerHour, 1).Allowed {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "Too many requests"})
			return
		}
		if !bearerIs(c.GetHeader("Authorization"), secret) {
			c.Header("WWW-Authenticate", "Bearer")
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			return
		}
		if jobs == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Database unavailable"})
			return
		}

		// Both jobs run whatever the other does. A Scheduler retry, or a run that
		// overlaps the last, cannot mail a reminder twice: reminders.Send stamps each
		// draft as taken in one UPDATE before anything is sent (so a crash loses a
		// reminder, never doubles one), and a draft already stamped is not claimed
		// again. The sweep is safe to overlap too: each person's Discord work takes a
		// per-person lock.
		ctx := c.Request.Context()
		run, err := jobs.reminders(ctx)
		if err != nil {
			// Logged here, not returned: the caller only needs to know it failed.
			slog.ErrorContext(ctx, "application reminders run failed", "err", err)
		}
		checked, synced := jobs.sweep(ctx)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Run failed"})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"claimed": run.Claimed, "sent": run.Sent, "failed": run.Failed,
			"discord": gin.H{"checked": checked, "synced": synced},
		})
	})
}

// bearerIs reports whether an Authorization header is "Bearer " and the secret.
// Both sides are hashed first, so the comparison is constant work whatever length
// was sent.
func bearerIs(header, secret string) bool {
	provided, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		provided = ""
	}
	a, b := sha256.Sum256([]byte(provided)), sha256.Sum256([]byte(secret))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}
