package main

import (
	"cmp"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/ratelimit"
	"github.com/DataScience-GT/query/apps/api/internal/resumefiles"
	"github.com/DataScience-GT/query/apps/api/internal/upstash"
)

// resumeStore is the RESUME_BUCKET bucket, or nil when the variable is unset.
func resumeStore(getenv func(string) string) resumefiles.Store {
	if bucket := getenv("RESUME_BUCKET"); bucket != "" {
		return resumefiles.NewGCS(bucket)
	}
	return nil
}

// mountResume serves the resume PDFs under /files/resume: upload and removal of
// the caller's own, download of one (staff may read anyone's), and the resume book
// ZIP at /files/resume-book. Bytes go to the RESUME_BUCKET bucket; without one the
// routes say storage is unavailable. A nil pool has no sessions to read, so it
// serves nothing. rpcCache is the cache the ResumeService reads through.
func mountResume(engine *gin.Engine, pool *pgxpool.Pool, rpcCache *cache.Cache, getenv func(string) string) {
	if pool == nil {
		return
	}
	files := &resumefiles.Files{
		Q:     dbq.New(pool),
		Auth:  auth.NewStore(pool),
		Limit: ratelimit.NewShared(upstash.FromEnv(getenv), ratelimit.NewBucket(nil)),
		Cache: rpcCache,
	}
	files.Store = resumeStore(getenv)
	engine.POST("/files/resume", func(c *gin.Context) { files.Upload(c.Writer, c.Request) })
	engine.DELETE("/files/resume", func(c *gin.Context) { files.Delete(c.Writer, c.Request) })
	engine.GET("/files/resume/:userId", func(c *gin.Context) { files.Download(c.Writer, c.Request, c.Param("userId")) })
	engine.GET("/files/resume-book", func(c *gin.Context) { files.Book(c.Writer, c.Request) })
}

// maxCSPReportBytes: reports are small. Anything larger is not a browser.
const maxCSPReportBytes = 8 * 1024

// cspLimit is generous: a page with one bad directive fires a burst of reports.
// Per instance, which is enough to keep one host from filling logs.
var cspLimit = ratelimit.Limit{Max: 30, Refill: 0.5}

// mountCSPReport serves POST /csp-report, where Content-Security-Policy violations
// land while the policy is report-only. Deliberately unauthenticated: the browser
// sends these without credentials, and the body is a report about our own pages.
// The worst case is noise in a log, so it carries a size cap and a per-address
// limit; a report over the limit is dropped without a trace. The Next route at
// /api/csp-report forwards here.
func mountCSPReport(engine *gin.Engine) {
	bucket := ratelimit.NewBucket(nil)
	engine.POST("/csp-report", func(c *gin.Context) {
		ip := cmp.Or(c.GetHeader(auth.ClientIPHeader), "unknown")
		if !bucket.Consume("csp-report:"+ip, cspLimit, 1).Allowed {
			c.Status(http.StatusNoContent)
			return
		}
		// Checked before the body is read: an absent or oversized declared length is
		// refused, because a browser sending a report always declares one.
		if n := c.Request.ContentLength; n < 0 || n > maxCSPReportBytes {
			c.Status(http.StatusRequestEntityTooLarge)
			return
		}
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxCSPReportBytes+1))
		switch {
		case err != nil:
			slog.Error("[CSP] failed to read a violation report", "err", err)
		case len(body) > maxCSPReportBytes:
			c.Status(http.StatusRequestEntityTooLarge)
			return
		default:
			// The body is attacker-controlled: control bytes could forge or mangle
			// log output in some sinks.
			slog.Warn("[CSP] violation report", "report", strings.Map(func(r rune) rune {
				if unicode.IsControl(r) || r == ' ' || r == ' ' {
					return ' '
				}
				return r
			}, string(body)))
		}
		// 204 regardless: a failed report must never look like a page error to the
		// browser that sent it.
		c.Status(http.StatusNoContent)
	})
}
