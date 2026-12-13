package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// callerHeader carries the Google identity token mainweb sends. Cloud Run checks
// it before the request reaches the container and, per
// https://docs.cloud.google.com/run/docs/authenticating/service-to-service,
// "removes the signature before passing the token to the user container". The
// signature cannot be checked again here, so the gate reads the payload only and
// relies on Cloud Run having verified the rest: when both headers are sent, only
// X-Serverless-Authorization is checked, so a forged payload never arrives here.
const callerHeader = "X-Serverless-Authorization"

// callerGate refuses every request not made by the service account named in
// BACKEND_ALLOWED_CALLER (its numeric unique ID, which every Google identity
// token carries as sub, or its email, which only some carry), before any
// handler or identity header is read. Cloud
// Run admits any project owner or editor, and Go trusts the x-query-* headers
// and /internal, so Cloud Run's check alone is not enough. A local run (AUTH_URL
// is http://) has no Cloud Run in front of it and skips the gate. Anywhere else
// an unset BACKEND_ALLOWED_CALLER refuses everything. Routes registered before
// engine.Use(callerGate(...)), the health probes, stay open.
func callerGate(getenv func(string) string) gin.HandlerFunc {
	if strings.HasPrefix(getenv("AUTH_URL"), "http://") {
		return func(*gin.Context) {}
	}
	allowed := strings.TrimSpace(getenv("BACKEND_ALLOWED_CALLER"))
	return func(c *gin.Context) {
		values := c.Request.Header.Values(callerHeader)
		if allowed == "" || len(values) != 1 || !tokenFrom(values[0], allowed) {
			c.AbortWithStatus(http.StatusForbidden)
		}
	}
}

// tokenFrom reports whether a "Bearer <jwt>" value names the service account
// allowed, by sub or by verified email. A malformed value names no one.
func tokenFrom(value, allowed string) bool {
	token, ok := strings.CutPrefix(value, "Bearer ")
	if !ok {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return false
	}
	var claims struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if json.Unmarshal(raw, &claims) != nil {
		return false
	}
	return claims.Sub == allowed || (claims.EmailVerified && claims.Email == allowed)
}
