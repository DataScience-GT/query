// ports: packages/api/src/.internal-tests/bug-tester-secrets.test.ts (the bug tester reads staff queries and writes nothing)
// ports: packages/api/src/.internal-tests/routers.test.ts (1. Admin Permissions and Role Restrictons)
// ports: packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Bug tester tier, Hackathon bans)
package rpc_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

// The refusals of the TypeScript gates, word for word.
const (
	ok       = ""
	scanner  = "Event staff access required"
	admin    = "Admin access required"
	super    = "Super admin access required"
	leader   = "Project leader access required"
	readOnly = "Bug testers have read-only access. Ask an admin to make this change."
)

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	sd, methods := gates(t)
	return &rig{pool: pool, srv: rpctest.Start(t, pool, handler(sd, methods))}
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// callers are the users every method is tried as, in the order of a row of the
// table below.
var callers = []string{"plain", "volunteer", "moderator", "admin", "super", "tester", "expired", "inactive", "leader"}

func (r *rig) seed(t *testing.T) {
	t.Helper()
	for _, id := range callers {
		rpctest.User(t, r.pool, id)
	}
	for id, role := range map[string]string{
		"volunteer": "volunteer", "moderator": "moderator", "admin": "admin",
		"super": "super_admin", "tester": "bug_tester", "expired": "admin", "inactive": "admin",
	} {
		rpctest.Admin(t, r.pool, id, role)
	}
	r.exec(t, `UPDATE admin SET expires_at = now() - interval '1 second' WHERE user_id = 'expired'`)
	r.exec(t, `UPDATE admin SET is_active = false WHERE user_id = 'inactive'`)
	r.exec(t, `INSERT INTO project_leader (user_id) VALUES ('leader')`)
}

// Each caller reaches what its role reaches and is refused the rest before the
// handler runs, with the messages trpc.ts sent. A bug tester passes the staff
// levels for reads only, and a volunteer passes the scanner level only. An
// expired term and a deactivated row hold no role.
func TestRoleGates(t *testing.T) {
	r := newRig(t)
	r.seed(t)
	// One row per method, one cell per caller: ok, or the refusal.
	for _, tc := range []struct {
		method string
		want   [9]string // plain volunteer moderator admin super tester expired inactive leader
	}{
		{"Public", [9]string{ok, ok, ok, ok, ok, ok, ok, ok, ok}},
		{"SignedIn", [9]string{ok, ok, ok, ok, ok, ok, ok, ok, ok}},
		{"ScannerRead", [9]string{scanner, ok, ok, ok, ok, ok, scanner, scanner, scanner}},
		{"ScannerWrite", [9]string{scanner, ok, ok, ok, ok, readOnly, scanner, scanner, scanner}},
		{"AdminRead", [9]string{admin, admin, ok, ok, ok, ok, admin, admin, admin}},
		{"AdminWrite", [9]string{admin, admin, ok, ok, ok, readOnly, admin, admin, admin}},
		{"SuperRead", [9]string{admin, admin, super, super, ok, super, admin, admin, admin}},
		{"SuperWrite", [9]string{admin, admin, super, super, ok, readOnly, admin, admin, admin}},
		{"Leader", [9]string{leader, leader, ok, ok, ok, leader, leader, leader, ok}},
	} {
		for i, id := range callers {
			got := r.srv.Post(t, "/test.v1.Gates/"+tc.method, id, "{}")
			if tc.want[i] == ok {
				if got.Status != http.StatusOK {
					t.Errorf("%s as %s: got %d %v, want success", tc.method, id, got.Status, got.Body)
				}
				continue
			}
			if got.Status != http.StatusForbidden || got.Body["code"] != "permission_denied" || got.Body["message"] != tc.want[i] {
				t.Errorf("%s as %s: got %d %v, want permission_denied %q", tc.method, id, got.Status, got.Body, tc.want[i])
			}
		}
		got := r.srv.Post(t, "/test.v1.Gates/"+tc.method, "", "{}")
		if tc.method == "Public" {
			if got.Status != http.StatusOK {
				t.Errorf("Public as anonymous: got %d %v, want success", got.Status, got.Body)
			}
		} else if got.Status != http.StatusUnauthorized || got.Body["code"] != "unauthenticated" || got.Body["message"] != "Not authenticated" {
			t.Errorf("%s as anonymous: got %d %v, want 401 unauthenticated \"Not authenticated\"", tc.method, got.Status, got.Body)
		}
	}
}

func last(t *testing.T, method string) *rpc.Caller {
	t.Helper()
	c, _ := reached.Load(method)
	caller, _ := c.(*rpc.Caller)
	return caller
}

// A handler sees the caller the check admitted, with the rows the level read:
// the admin row for the staff levels, and for the leader level whether the
// caller leads, is staff, or both.
func TestHandlerSeesTheCallerAndTheirRoles(t *testing.T) {
	r := newRig(t)
	r.seed(t)
	r.exec(t, `INSERT INTO project_leader (user_id) VALUES ('admin')`)

	r.srv.Post(t, "/test.v1.Gates/SignedIn", "plain", "{}")
	if c := last(t, "SignedIn"); c == nil || c.ID != "plain" || c.Email != "plain@gatech.edu" || c.Admin != nil {
		t.Errorf("SignedIn: got %+v, want plain with no admin row", c)
	}
	r.srv.Post(t, "/test.v1.Gates/AdminRead", "moderator", "{}")
	if c := last(t, "AdminRead"); c == nil || c.Admin == nil || c.Admin.Role != "moderator" {
		t.Errorf("AdminRead: got %+v, want the moderator row", c)
	}
	r.srv.Post(t, "/test.v1.Gates/ScannerRead", "tester", "{}")
	if c := last(t, "ScannerRead"); c == nil || c.Admin == nil || c.Admin.Role != "bug_tester" {
		t.Errorf("ScannerRead: got %+v, want the bug tester row", c)
	}
	for id, want := range map[string][2]bool{"leader": {true, false}, "moderator": {false, true}, "admin": {true, true}} {
		r.srv.Post(t, "/test.v1.Gates/Leader", id, "{}")
		if c := last(t, "Leader"); c == nil || c.Leader != want[0] || c.PlatformAdmin != want[1] {
			t.Errorf("Leader as %s: got %+v, want Leader=%v PlatformAdmin=%v", id, c, want[0], want[1])
		}
	}
	r.srv.Post(t, "/test.v1.Gates/Public", "", "{}")
	if c := last(t, "Public"); c != nil {
		t.Errorf("Public as anonymous: got %+v, want no caller", c)
	}
}

// A demotion takes effect on the caller's very next call, because the role is
// read from the database each time and not carried in the session.
func TestDemotionTakesEffectOnTheNextCall(t *testing.T) {
	r := newRig(t)
	r.seed(t)
	if got := r.srv.Post(t, "/test.v1.Gates/AdminWrite", "admin", "{}"); got.Status != http.StatusOK {
		t.Fatalf("before: %d %v", got.Status, got.Body)
	}
	r.exec(t, `UPDATE admin SET is_active = false WHERE user_id = 'admin'`)
	if got := r.srv.Post(t, "/test.v1.Gates/AdminWrite", "admin", "{}"); got.Body["message"] != admin {
		t.Errorf("after the demotion: got %d %v, want %q", got.Status, got.Body, admin)
	}
}

// A public method can widen its answer for staff. A bug tester and a volunteer
// are not staff, and neither is an anonymous caller.
func TestIsStaff(t *testing.T) {
	r := newRig(t)
	r.seed(t)
	for id, want := range map[string]bool{
		"": false, "plain": false, "volunteer": false, "tester": false, "expired": false,
		"moderator": true, "admin": true, "super": true,
	} {
		got := r.srv.Post(t, "/test.v1.Gates/Staff", id, "{}")
		if got.Status != http.StatusOK || (got.Body["value"] == true) != want {
			t.Errorf("Staff as %q: got %d %v, want %v", id, got.Status, got.Body, want)
		}
	}
}

// A banned person is refused where they would take part, whatever the case or
// padding of the stored address, and anyone else is let through.
func TestRequireNotBanned(t *testing.T) {
	r := newRig(t)
	rpctest.User(t, r.pool, "Banned.Person")
	rpctest.User(t, r.pool, "fine")
	r.exec(t, `INSERT INTO hackathon_ban (email, reason) VALUES ('banned.person@gatech.edu', 'test')`)

	got := r.srv.Post(t, "/test.v1.Gates/NotBanned", "Banned.Person", "{}")
	const want = "You can't take part in Hacklytics events. If you think this is a mistake, email hello@hacklytics.io."
	if got.Status != http.StatusForbidden || got.Body["message"] != want {
		t.Errorf("banned: got %d %v, want 403 %q", got.Status, got.Body, want)
	}
	if got := r.srv.Post(t, "/test.v1.Gates/NotBanned", "fine", "{}"); got.Status != http.StatusOK {
		t.Errorf("not banned: got %d %v, want success", got.Status, got.Body)
	}
	r.exec(t, `DELETE FROM hackathon_ban`)
	if got := r.srv.Post(t, "/test.v1.Gates/NotBanned", "Banned.Person", "{}"); got.Status != http.StatusOK {
		t.Errorf("after the ban is lifted: got %d %v, want success", got.Status, got.Body)
	}
}

// Who is calling comes from the session header and from nothing else: a header
// that names a caller, or a token the database does not know, is anonymous.
func TestSessionHeaderIsTheOnlyWayIn(t *testing.T) {
	pool, _ := testdb.New(t)
	sd, methods := gates(t)
	m := rpc.NewMux(rpc.Config{Store: auth.NewStore(pool)})
	if err := m.Register(handler(sd, methods)); err != nil {
		t.Fatal(err)
	}
	rpctest.User(t, pool, "ada")
	if _, err := pool.Exec(t.Context(), `INSERT INTO session ("sessionToken", "userId", expires) VALUES ('ada-token', 'ada', now() + interval '1 hour'), ('old-token', 'ada', now() - interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	path := rpc.Prefix + "/test.v1.Gates/SignedIn"
	for name, tc := range map[string]struct {
		header string
		want   int
	}{
		"a session":        {auth.SessionHeader + ": ada-token", http.StatusOK},
		"an expired one":   {auth.SessionHeader + ": old-token", http.StatusUnauthorized},
		"an unknown one":   {auth.SessionHeader + ": nope", http.StatusUnauthorized},
		"a named caller":   {"x-test-caller: ada", http.StatusUnauthorized},
		"the judge guest":  {auth.JudgeGuestHeader + ": ada-token", http.StatusUnauthorized},
		"a cookie of it":   {"Cookie: authjs.session-token=ada-token", http.StatusUnauthorized},
		"no header at all": {"", http.StatusUnauthorized},
	} {
		h := http.Header{}
		if k, v, found := strings.Cut(tc.header, ": "); found {
			h.Set(k, v)
		}
		if rec := serve(t, m, path, h); rec.Code != tc.want {
			t.Errorf("%s: got %d %s, want %d", name, rec.Code, rec.Body, tc.want)
		}
	}
	// A sign-out deletes the row, and the token stops working on the next call.
	if _, err := pool.Exec(t.Context(), `DELETE FROM session`); err != nil {
		t.Fatal(err)
	}
	if rec := serve(t, m, path, http.Header{auth.SessionHeader: {"ada-token"}}); rec.Code != http.StatusUnauthorized {
		t.Errorf("after sign-out: got %d, want 401", rec.Code)
	}
}

// With no database, nothing is served, not even a public method: a deploy that
// forgot DATABASE_URL must look broken, not empty.
func TestNoDatabaseRefusesEveryMethod(t *testing.T) {
	sd, methods := gates(t)
	m := rpc.NewMux(rpc.Config{})
	if err := m.Register(handler(sd, methods)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Public", "SignedIn", "AdminRead"} {
		rec := serve(t, m, rpc.Prefix+"/test.v1.Gates/"+name, nil)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"failed_precondition"`) || !strings.Contains(rec.Body.String(), "Service unavailable. Try again later.") {
			t.Errorf("%s: got %d %s, want failed_precondition", name, rec.Code, rec.Body)
		}
	}
}

// The server never starts with a method that is not guarded, and an internal
// method is reachable on /internal and nowhere else.
func TestRegisterAndMounts(t *testing.T) {
	m := rpc.NewMux(rpc.Config{})
	for name, methods := range map[string][]method{
		"Bare":   {{name: "Open"}},
		"Stream": {{name: "Watch", level: queryv1.Access_ACCESS_SIGNED_IN, stream: true}},
		"Mixed": {
			{name: "Inside", level: queryv1.Access_ACCESS_INTERNAL},
			{name: "Outside", level: queryv1.Access_ACCESS_SIGNED_IN},
		},
	} {
		sd := register(t, name, methods)
		if err := m.Register(handler(sd, methods)); err == nil {
			t.Errorf("%s: Register accepted it", name)
		}
	}

	pool, _ := testdb.New(t)
	inside := []method{{name: "Ping", level: queryv1.Access_ACCESS_INTERNAL}}
	sd := register(t, "Inside", inside)
	gsd, gmethods := gates(t)
	srv := rpctest.Start(t, pool, handler(sd, inside), handler(gsd, gmethods))
	root := strings.TrimSuffix(srv.URL, rpc.Prefix)
	for url, want := range map[string]int{
		srv.InternalURL + "/test.v1.Inside/Ping": http.StatusOK, // no session needed: only the Next server reaches it
		srv.URL + "/test.v1.Inside/Ping":         http.StatusNotFound,
		root + "/test.v1.Inside/Ping":            http.StatusNotFound,
		srv.InternalURL + "/test.v1.Gates/Staff": http.StatusNotFound,
		srv.URL + "/test.v1.Gates/Nope":          http.StatusNotFound,
	} {
		if got, body := raw(t, url, "", ""); got != want {
			t.Errorf("%s: got %d %v, want %d", url, got, body, want)
		}
	}
}
