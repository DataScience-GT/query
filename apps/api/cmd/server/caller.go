package main

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"google.golang.org/api/idtoken"
)

// callerHeader carries the Google identity token mainweb sends. Cloud Run checks
// the copy in X-Serverless-Authorization and then removes that header before the
// request reaches the container, so mainweb sends the same token here too, and
// the gate checks its signature, expiry and audience itself: a value Cloud Run
// did not check is still a token only the caller's service account could sign.
const callerHeader = "X-Query-Caller-Token"

// verifyToken checks a Google identity token's signature, expiry and audience.
// idtoken.Validate in production; tests pass a fake.
type verifyToken func(ctx context.Context, token, audience string) (*idtoken.Payload, error)

// callerGate refuses every request not made by the service account named in
// BACKEND_ALLOWED_CALLER (its numeric unique ID, which every Google identity
// token carries as sub, or its email, which only some carry), before any
// handler or identity header is read. Cloud
// Run admits any project owner or editor, and Go trusts the x-query-* headers
// and /internal, so Cloud Run's check alone is not enough. A local run (AUTH_URL
// is http://) has no Cloud Run in front of it and skips the gate. Anywhere else
// an unset BACKEND_ALLOWED_CALLER refuses everything. Routes registered before
// engine.Use(callerGate(...)), the health probes, stay open.
func callerGate(getenv func(string) string, verify verifyToken) gin.HandlerFunc {
	if strings.HasPrefix(getenv("AUTH_URL"), "http://") {
		return func(*gin.Context) {}
	}
	allowed := strings.TrimSpace(getenv("BACKEND_ALLOWED_CALLER"))
	return func(c *gin.Context) {
		values := c.Request.Header.Values(callerHeader)
		if allowed == "" || len(values) != 1 {
			slog.Warn("caller refused", "tokens", len(values))
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		token, ok := strings.CutPrefix(values[0], "Bearer ")
		if !ok {
			slog.Warn("caller refused", "reason", "no bearer")
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		// mainweb asks for a token whose audience is this service's origin.
		payload, err := verify(c.Request.Context(), token, "https://"+c.Request.Host)
		if err != nil || !names(payload, allowed) {
			slog.Warn("caller refused", "err", err)
			c.AbortWithStatus(http.StatusForbidden)
		}
	}
}

// names reports whether a checked token names the service account allowed, by
// sub or by verified email.
func names(p *idtoken.Payload, allowed string) bool {
	// idtoken.Validate checks no issuer; a service account's token is Google's.
	if p.Issuer != "https://accounts.google.com" && p.Issuer != "accounts.google.com" {
		return false
	}
	if p.Subject == allowed {
		return true
	}
	email, _ := p.Claims["email"].(string)
	verified, _ := p.Claims["email_verified"].(bool)
	return verified && email == allowed
}
