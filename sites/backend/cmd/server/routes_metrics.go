package main

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/DataScience-GT/query/sites/backend/internal/metrics"
)

// mountMetrics serves the Prometheus scrape target at /metrics, never cached: the
// point is a fresh read.
//
// It exposes member counts, payment counts and process internals: not personal
// data, but not a public page either. A token is mandatory, and a request
// without it gets a 404 rather than a 401, so the endpoint does not announce
// itself to anyone probing for it. The one exception is a local run, where
// AUTH_URL is http:// and a Prometheus pointed at the server is the common case.
// A nil pool leaves the database gauges as they were.
func mountMetrics(engine *gin.Engine, pool *pgxpool.Pool, getenv func(string) string) {
	token := getenv("METRICS_TOKEN")
	local := strings.HasPrefix(getenv("AUTH_URL"), "http://")
	var refresher *metrics.Refresher
	if pool != nil {
		refresher = metrics.NewRefresher(pool)
	}
	scrape := promhttp.HandlerFor(metrics.Registry, promhttp.HandlerOpts{})
	engine.GET("/metrics", func(c *gin.Context) {
		if !scrapeAllowed(c.GetHeader("Authorization"), token, local) {
			c.String(http.StatusNotFound, "Not found")
			return
		}
		if refresher != nil {
			refresher.Refresh(c.Request.Context())
		}
		c.Header("Cache-Control", "no-store")
		scrape.ServeHTTP(c.Writer, c.Request)
	})
}

// scrapeAllowed reports whether a request with this Authorization header may
// scrape. With a token configured the header must carry it, however the server
// runs.
func scrapeAllowed(authorization, token string, local bool) bool {
	if token == "" {
		return local
	}
	provided, ok := strings.CutPrefix(authorization, "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(provided), []byte(token)) == 1
}
