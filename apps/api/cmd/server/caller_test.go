package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"google.golang.org/api/idtoken"
)

const testCaller = "app@dsgt.iam.gserviceaccount.com"

// fakeVerify accepts the token "good-<sub>" or "email-<verified>" for audience
// https://backend.test and refuses everything else, as idtoken.Validate would a
// bad signature, an expired token or another audience.
func fakeVerify(_ context.Context, token, audience string) (*idtoken.Payload, error) {
	if audience != "https://backend.test" {
		return nil, errors.New("audience")
	}
	switch token {
	case "good-1234":
		return &idtoken.Payload{Issuer: "https://accounts.google.com", Subject: "1234"}, nil
	case "good-999":
		return &idtoken.Payload{Issuer: "https://accounts.google.com", Subject: "999"}, nil
	case "good-":
		return &idtoken.Payload{Issuer: "https://accounts.google.com", Subject: ""}, nil
	case "email-verified":
		return &idtoken.Payload{Issuer: "https://accounts.google.com", Subject: "5", Claims: map[string]any{"email": testCaller, "email_verified": true}}, nil
	case "other-issuer":
		return &idtoken.Payload{Issuer: "https://cloud.google.com/iap", Subject: "1234"}, nil
	case "email-unverified":
		return &idtoken.Payload{Issuer: "https://accounts.google.com", Subject: "5", Claims: map[string]any{"email": testCaller}}, nil
	}
	return nil, errors.New("signature")
}

func gateStatus(t *testing.T, env map[string]string, host string, header ...string) int {
	engine := gin.New()
	engine.Use(callerGate(func(k string) string { return env[k] }, fakeVerify))
	engine.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/x", nil)
	req.Host = host
	for _, h := range header {
		req.Header.Add(callerHeader, h)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec.Code
}

func TestCallerGate(t *testing.T) {
	bySub := map[string]string{"AUTH_URL": "https://x.org", "BACKEND_ALLOWED_CALLER": "1234"}
	byEmail := map[string]string{"AUTH_URL": "https://x.org", "BACKEND_ALLOWED_CALLER": testCaller}
	const host = "backend.test"
	cases := []struct {
		name   string
		env    map[string]string
		host   string
		header []string
		want   int
	}{
		{"allowed by sub", bySub, host, []string{"Bearer good-1234"}, 200},
		{"allowed by verified email", byEmail, host, []string{"Bearer email-verified"}, 200},
		{"wrong sub", bySub, host, []string{"Bearer good-999"}, 403},
		{"empty sub never matches", map[string]string{"AUTH_URL": "https://x.org", "BACKEND_ALLOWED_CALLER": " "}, host, []string{"Bearer good-"}, 403},
		{"unverified email", byEmail, host, []string{"Bearer email-unverified"}, 403},
		{"another issuer", bySub, host, []string{"Bearer other-issuer"}, 403},
		{"bad signature", bySub, host, []string{"Bearer forged"}, 403},
		{"token for another service", bySub, "other.test", []string{"Bearer good-1234"}, 403},
		{"missing token", bySub, host, nil, 403},
		{"two tokens", bySub, host, []string{"Bearer good-1234", "Bearer good-1234"}, 403},
		{"no bearer", bySub, host, []string{"good-1234"}, 403},
		{"local skips", map[string]string{"AUTH_URL": "http://localhost:3000"}, host, nil, 200},
		{"prod unset env", map[string]string{"AUTH_URL": "https://x.org"}, host, []string{"Bearer good-1234"}, 403},
	}
	for _, c := range cases {
		if got := gateStatus(t, c.env, c.host, c.header...); got != c.want {
			t.Errorf("%s: status %d, want %d", c.name, got, c.want)
		}
	}
}
