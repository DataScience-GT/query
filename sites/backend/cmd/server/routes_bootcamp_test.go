// ports: sites/mainweb/lib/bootcamp-routes.test.ts (the 503 without a bucket, through the real routes)
package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const workshopID = "44444444-4444-4444-8444-444444444444"

func bootcampRoute(t *testing.T, engine *gin.Engine, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader("PK\x03\x04"))
	if token != "" {
		req.Header.Set(auth.SessionHeader, token)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

// With no bucket configured the file routes say so, to staff in so many words and
// to a member only that files are unavailable, as the Next routes did.
func TestBootcampFileRoutesAnswer503WithoutABucket(t *testing.T) {
	pool, _ := testdb.New(t)
	for _, sql := range []string{
		`INSERT INTO "user" (id, email) VALUES ('staff', 's@gatech.edu'), ('member', 'm@gatech.edu')`,
		`INSERT INTO admin (user_id, role) VALUES ('staff', 'admin')`,
		`INSERT INTO session ("sessionToken", "userId", expires) VALUES ('staff-token', 'staff', now() + interval '1 hour'), ('member-token', 'member', now() + interval '1 hour')`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	engine := newEngine(nil)
	mountBootcamp(engine, pool, env(nil))

	const configured, unavailable = "Bootcamp storage is not configured. Tell an officer.", "Files are unavailable right now. Try again later."
	for _, tc := range []struct {
		method, path, token string
		status              int
		body                string
	}{
		{http.MethodPost, "/files/bootcamp/" + workshopID + "/materials", "staff-token", 503, configured},
		{http.MethodDelete, "/files/bootcamp/" + workshopID + "/solution", "staff-token", 503, configured},
		{http.MethodGet, "/files/bootcamp/" + workshopID + "/materials", "staff-token", 503, configured},
		{http.MethodGet, "/files/bootcamp/" + workshopID + "/materials", "member-token", 503, unavailable},
		{http.MethodDelete, "/files/bootcamp/" + workshopID, "staff-token", 503, configured},
		// Who may is judged before anything else.
		{http.MethodPost, "/files/bootcamp/" + workshopID + "/materials", "member-token", 403, "Admin access required"},
		{http.MethodDelete, "/files/bootcamp/" + workshopID, "", 401, "Not signed in"},
		{http.MethodGet, "/files/bootcamp/" + workshopID + "/materials", "", 401, "Not signed in"},
		// A path that is not a route is not served.
		{http.MethodGet, "/files/bootcamp/" + workshopID + "/materials/extra", "staff-token", 404, ""},
		{http.MethodGet, "/files/bootcamp", "staff-token", 404, ""},
		{http.MethodPut, "/files/bootcamp/" + workshopID + "/materials", "staff-token", 405, ""},
		{http.MethodPost, "/files/bootcamp/" + workshopID, "staff-token", 405, ""},
	} {
		rec := bootcampRoute(t, engine, tc.method, tc.path, tc.token)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s %s as %q: %d %q, want %d containing %q", tc.method, tc.path, tc.token, rec.Code, strings.TrimSpace(rec.Body.String()), tc.status, tc.body)
		}
	}
}

// A server with no database has no sessions to read, so it serves no files.
func TestBootcampFileRoutesAreNotMountedWithoutADatabase(t *testing.T) {
	engine := newEngine(nil)
	mountBootcamp(engine, nil, env(nil))
	if rec := bootcampRoute(t, engine, http.MethodGet, "/files/bootcamp/"+workshopID+"/materials", "token"); rec.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", rec.Code)
	}
}
