// ports: none, new in the Go backend
package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func webhookEngine(t *testing.T) *gin.Engine {
	t.Helper()
	engine := newEngine(nil)
	// No database, no keys: every delivery is refused, and none touches anything.
	mountWebhooks(engine, nil, nil, func(string) string { return "" })
	return engine
}

func deliver(t *testing.T, engine *gin.Engine, method, path, signature string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader("{}"))
	if signature != "" {
		req.Header.Set("Stripe-Signature", signature)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

// The Stripe webhook is served at /webhooks/stripe, and only to POST. Its answers are
// the webhook's own: the signature is asked for before anything else, and a server
// with no keys says so.
func TestStripeWebhookIsMountedForPostOnly(t *testing.T) {
	t.Parallel()
	engine := webhookEngine(t)

	if rec := deliver(t, engine, http.MethodPost, "/webhooks/stripe", ""); rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != `{"error":"Missing signature"}` {
		t.Errorf("no signature: %d %s", rec.Code, rec.Body)
	}
	if rec := deliver(t, engine, http.MethodPost, "/webhooks/stripe", "t=1,v1=00"); rec.Code != http.StatusInternalServerError || strings.TrimSpace(rec.Body.String()) != `{"error":"Service unavailable. Try again later."}` {
		t.Errorf("no keys: %d %s", rec.Code, rec.Body)
	}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if rec := deliver(t, engine, method, "/webhooks/stripe", "x"); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", method, rec.Code)
		}
	}
	if rec := deliver(t, engine, http.MethodPost, "/webhooks/stripe/", "x"); rec.Code != http.StatusNotFound {
		t.Errorf("a trailing slash: %d", rec.Code)
	}
	if rec := deliver(t, engine, http.MethodPost, "/webhooks/other", "x"); rec.Code != http.StatusNotFound {
		t.Errorf("another webhook: %d", rec.Code)
	}
}
