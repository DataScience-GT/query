package main

import (
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	rpcstripe "github.com/DataScience-GT/query/sites/backend/internal/rpc/stripe"
)

// mountWebhooks serves the calls other services make to this one, at /webhooks. They
// carry no session: each checks its own signature. c is the cache a settled payment
// evicts a membership from, and may be nil.
func mountWebhooks(engine *gin.Engine, pool *pgxpool.Pool, c *cache.Cache, getenv func(string) string) {
	engine.POST("/webhooks/stripe", gin.WrapH(rpcstripe.NewWebhook(pool, rpcstripe.ConfigFromEnv(getenv), c)))
}
