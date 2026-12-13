package main

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

const testCaller = "app@dsgt.iam.gserviceaccount.com"

func jwt(payload string) string {
	return "Bearer h." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".s"
}

func gateStatus(t *testing.T, env map[string]string, header ...string) int {
	engine := gin.New()
	engine.Use(callerGate(func(k string) string { return env[k] }))
	engine.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/x", nil)
	for _, h := range header {
		req.Header.Add(callerHeader, h)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec.Code
}

func TestCallerGate(t *testing.T) {
	prod := map[string]string{"AUTH_URL": "https://x.org", "BACKEND_ALLOWED_CALLER": testCaller}
	good := jwt(`{"email":"` + testCaller + `","email_verified":true}`)
	cases := []struct {
		name   string
		env    map[string]string
		header []string
		want   int
	}{
		{"allowed caller", prod, []string{good}, 200},
		{"allowed by sub", map[string]string{"AUTH_URL": "https://x.org", "BACKEND_ALLOWED_CALLER": "1234"}, []string{jwt(`{"sub":"1234"}`)}, 200},
		{"wrong sub", map[string]string{"AUTH_URL": "https://x.org", "BACKEND_ALLOWED_CALLER": "1234"}, []string{jwt(`{"sub":"999"}`)}, 403},
		{"empty sub never matches", prod, []string{jwt(`{"sub":""}`)}, 403},
		{"signature already stripped", prod, []string{"Bearer h." + base64.RawURLEncoding.EncodeToString([]byte(`{"email":"`+testCaller+`","email_verified":true}`)) + "."}, 200},
		{"wrong caller", prod, []string{jwt(`{"email":"o@x.com","email_verified":true}`)}, 403},
		{"unverified email", prod, []string{jwt(`{"email":"` + testCaller + `"}`)}, 403},
		{"missing token", prod, nil, 403},
		{"two tokens", prod, []string{good, good}, 403},
		{"no bearer", prod, []string{"x"}, 403},
		{"one segment", prod, []string{"Bearer abc"}, 403},
		{"bad base64", prod, []string{"Bearer h.!!!.s"}, 403},
		{"bad json", prod, []string{jwt("nope")}, 403},
		{"local skips", map[string]string{"AUTH_URL": "http://localhost:3000"}, nil, 200},
		{"prod unset env", map[string]string{"AUTH_URL": "https://x.org"}, []string{good}, 403},
	}
	for _, c := range cases {
		if got := gateStatus(t, c.env, c.header...); got != c.want {
			t.Errorf("%s: status %d, want %d", c.name, got, c.want)
		}
	}
}
