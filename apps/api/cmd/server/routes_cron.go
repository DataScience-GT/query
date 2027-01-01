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

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/cleanup"
	domain "github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/ratelimit"
	"github.com/DataScience-GT/query/apps/api/internal/reminders"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/judge"
	"github.com/DataScience-GT/query/apps/api/internal/upstash"
)

// acceptBy is how far into a request the reminders to accept a spot may still
// send: Scheduler stops waiting at 180 seconds, and giving claims back takes up
// to 10.
const acceptBy = 160 * time.Second

// cronJobs are the five jobs of the daily run. A nil *cronJobs is no database.
type cronJobs struct {
	reminders func(context.Context) (reminders.Run, error)
	// sweep takes the Discord volunteer role back from volunteers whose term has
	// run out, which has no event of its own. It never fails: it takes at most 200
	// people and gives up after 20 seconds, so it cannot hold up the reminders or
	// push a run past Scheduler's deadline; what it does not reach is picked up the
	// next day.
	sweep func(context.Context) (checked, synced int)
	// cleanup removes data with no further use and returns the rows removed by
	// rule. It never fails, and gives up after 20 seconds, or 25 when deleting
	// resume objects is slow, so it delays the other two by no more than that.
	cleanup func(context.Context) map[string]int64
	// approve applies the judge approvals dated today or earlier and mails each
	// judge, one at a time. It stops starting new approvals after the time limit,
	// and the rest go next run.
	approve func(context.Context) (approved, failed int, err error)
	// accept reminds judges and hackers who have not accepted their spot, at most
	// reminders.AcceptBatch a run and for at most a minute, less if ctx ends
	// sooner.
	accept func(context.Context) (reminders.Run, error)
}

// reminderDay reports whether a run at now mails reminders. They go out once a
// week, on Monday in Atlanta.
func reminderDay(now time.Time) bool {
	return now.In(jstime.Eastern).Weekday() == time.Monday
}

// newCronJobs is the jobs on pool, which may be nil. c is the cache the RPC
// services read through. clock is the time both kinds of reminders and the
// scheduled approvals go by, their day included.
func newCronJobs(pool *pgxpool.Pool, c *cache.Cache, getenv func(string) string, clock func() time.Time) *cronJobs {
	if pool == nil {
		return nil
	}
	d, sender := domain.FromEnv(pool, getenv), senderFor(pool, getenv)
	files := resumeStore(getenv)
	// No desk: the daily run checks nobody in.
	judges := judge.New(pool, nil, d, sender, judging.PortalOrigin(cmp.Or(getenv("NEXTAUTH_URL"), getenv("AUTH_URL"))))
	return &cronJobs{
		reminders: func(ctx context.Context) (reminders.Run, error) {
			now := clock()
			if !reminderDay(now) {
				return reminders.Run{}, nil
			}
			return reminders.Send(ctx, pool, sender, now)
		},
		sweep:   func(ctx context.Context) (int, int) { return d.SweepExpired(ctx, domain.SweepOptions{}) },
		cleanup: func(ctx context.Context) map[string]int64 { return cleanup.Run(ctx, pool, files, time.Now()) },
		approve: func(ctx context.Context) (int, int, error) { return judges.ApproveScheduled(ctx, c, clock()) },
		accept: func(ctx context.Context) (reminders.Run, error) {
			return reminders.SendAcceptance(ctx, pool, sender, clock())
		},
	}
}

// mountCron serves what Cloud Scheduler calls through the Next route at the same
// path, which forwards its Authorization header. App Hosting has no scheduler, so
// Cloud Scheduler posts here with the shared secret.
//
// POST /cron/application-reminders is called daily. Every run sweeps Discord
// roles, cleans up old data, applies judge approvals whose date has come and
// reminds people to accept their spot; only a Monday's mails the nudge to finish
// an application. Never cached: every call has to do the work.
//
// Without CRON_SECRET the route answers 404, as if it did not exist, so a deploy
// that forgot the secret is not an open endpoint. A wrong or missing token is a
// 401. A repeated run is harmless, since each reminder is claimed before it is
// sent, but the limit below still keeps a guessing attack from running unchecked.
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

		// The cleanup goes first: it is bounded, and a mail server that hangs could
		// otherwise use up the request before it ran. A job that fails does not stop
		// the next. A Scheduler retry, or a run that overlaps the last, cannot mail
		// a reminder twice: reminders.Send stamps each draft as taken in one UPDATE
		// before anything is sent (so a crash loses a reminder, never doubles one),
		// and a draft already stamped is not claimed again. The sweep is safe to
		// overlap too: each person's Discord work takes a per-person lock. So is the
		// cleanup, which only takes rows past their age, and so are the approvals:
		// each judge is claimed by one UPDATE. They go after the others, so that
		// nothing they do holds those up. The reminders to accept a spot go last
		// and stop in time for Scheduler's deadline.
		started := time.Now()
		ctx := c.Request.Context()
		removed := jobs.cleanup(ctx)
		run, err := jobs.reminders(ctx)
		if err != nil {
			// Logged here, not returned: the caller only needs to know it failed.
			slog.ErrorContext(ctx, "application reminders run failed", "err", err)
		}
		checked, synced := jobs.sweep(ctx)
		approved, unapproved, approveErr := jobs.approve(ctx)
		if approveErr != nil {
			slog.ErrorContext(ctx, "scheduled judge approvals failed", "err", approveErr)
		}
		acceptCtx, cancel := context.WithDeadline(ctx, started.Add(acceptBy))
		defer cancel()
		spots, acceptErr := jobs.accept(acceptCtx)
		if acceptErr != nil {
			slog.ErrorContext(ctx, "spot reminders run failed", "err", acceptErr)
		}
		counts := gin.H{
			"claimed": run.Claimed, "sent": run.Sent, "failed": run.Failed,
			"discord": gin.H{"checked": checked, "synced": synced},
			"cleanup": removed,
			"judges":  gin.H{"approved": approved, "failed": unapproved},
			"spots":   gin.H{"claimed": spots.Claimed, "sent": spots.Sent, "failed": spots.Failed},
		}
		failed := err != nil || approveErr != nil || unapproved > 0 || acceptErr != nil
		// The one record of what a run did, a failed one too. Counts only.
		slog.InfoContext(ctx, "daily run finished", "ok", !failed, "counts", counts)
		if failed {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Run failed"})
			return
		}
		c.JSON(http.StatusOK, counts)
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
