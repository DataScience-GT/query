package main

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/bootcamp"
	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
)

// mountBootcamp serves the workshop ZIPs under /files/bootcamp: upload, download
// and clear of one workshop's file, and delete of a whole workshop. Bytes stream
// to the BOOTCAMP_BUCKET bucket; without one, every route says storage is not
// configured. A nil pool has no sessions to read, so it serves nothing.
func mountBootcamp(engine *gin.Engine, pool *pgxpool.Pool, getenv func(string) string) {
	if pool == nil {
		return
	}
	files := &bootcamp.Files{
		Q:     dbq.New(pool),
		Auth:  auth.NewStore(pool),
		Limit: ratelimit.NewShared(upstash.FromEnv(getenv), ratelimit.NewBucket(nil)),
	}
	if bucket := getenv("BOOTCAMP_BUCKET"); bucket != "" {
		files.Store = bootcamp.NewGCS(bucket)
	}
	byKind := func(serve func(http.ResponseWriter, *http.Request, string, string)) gin.HandlerFunc {
		return func(c *gin.Context) { serve(c.Writer, c.Request, c.Param("workshopId"), c.Param("kind")) }
	}
	const workshop = "/files/bootcamp/:workshopId"
	engine.POST(workshop+"/:kind", byKind(files.Upload))
	engine.GET(workshop+"/:kind", byKind(files.Download))
	engine.DELETE(workshop+"/:kind", byKind(files.Clear))
	engine.DELETE(workshop, func(c *gin.Context) { files.DeleteWorkshop(c.Writer, c.Request, c.Param("workshopId")) })
}
