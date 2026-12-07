// ports: sites/mainweb/lib/judge-interest-route.test.ts (every case), packages/api/src/.internal-tests/judge-interest.test.ts is the organizer's list and is ported in internal/rpc/judge
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const site = "https://hacklytics.io"

// formsEngine serves the form routes on a database of its own. local is a backend
// run on a developer's machine, which also takes the local dev servers.
func formsEngine(t *testing.T, local bool) (*gin.Engine, *pgxpool.Pool) {
	t.Helper()
	pool, _ := testdb.New(t)
	return formsEngineOn(t, pool, local), pool
}

func formsEngineOn(t *testing.T, pool *pgxpool.Pool, local bool) *gin.Engine {
	t.Helper()
	authURL := "https://datasciencegt.org"
	if local {
		authURL = "http://localhost:13026"
	}
	engine := newEngine(nil)
	mountForms(engine, pool, func(k string) string {
		if k == "AUTH_URL" {
			return authURL
		}
		return ""
	})
	return engine
}

var goodForm = map[string]any{
	"name": "Ada Lovelace", "email": "  Ada@Example.COM ", "company": "Analytical Engines", "title": "Principal",
	"expertise": "ML", "linkedinUrl": "https://www.linkedin.com/in/ada", "message": "Happy to help.",
}

// form is goodForm with the keys of over set, and a nil value removing the key.
func form(over map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range goodForm {
		out[k] = v
	}
	for k, v := range over {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

// next numbers the addresses; the tests run in parallel and share it.
var next atomic.Int64

// post sends body as the form, from a fresh address unless headers name one.
func submit(t *testing.T, h http.Handler, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	text, ok := body.(string)
	if !ok {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		text = string(raw)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/forms/judge-interest", strings.NewReader(text))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", site)
	req.Header.Set("x-query-client-ip", "203.0.113."+strconv.FormatInt(next.Add(1), 10))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func preflight(t *testing.T, h http.Handler, origin string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, "/forms/judge-interest", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func answer(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return out
}

func interestRows(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM judge_interest`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestJudgeInterestSavesAValidSubmissionWithTheEmailNormalised(t *testing.T) {
	t.Parallel()
	engine, pool := formsEngine(t, false)
	rec := submit(t, engine, goodForm, nil)
	if rec.Code != 200 || answer(t, rec)["ok"] != true {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != site {
		t.Errorf("allow-origin %q", got)
	}
	var edition, email, name, company string
	if err := pool.QueryRow(t.Context(), `SELECT edition, email, name, company FROM judge_interest`).Scan(&edition, &email, &name, &company); err != nil {
		t.Fatal(err)
	}
	if edition != "hacklytics-2027" || email != "ada@example.com" || name != "Ada Lovelace" || company != "Analytical Engines" {
		t.Errorf("row %q %q %q %q", edition, email, name, company)
	}
}

func TestJudgeInterestStoresBlankOptionalFieldsAsNull(t *testing.T) {
	t.Parallel()
	engine, pool := formsEngine(t, false)
	rec := submit(t, engine, map[string]any{"name": "A", "email": "a@b.co", "company": "C", "title": "", "linkedinUrl": ""}, nil)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var title, linkedin, message *string
	if err := pool.QueryRow(t.Context(), `SELECT title, linkedin_url, message FROM judge_interest`).Scan(&title, &linkedin, &message); err != nil {
		t.Fatal(err)
	}
	if title != nil || linkedin != nil || message != nil {
		t.Errorf("title %v linkedin %v message %v", title, linkedin, message)
	}
}

func TestJudgeInterestKeepsTheFirstSubmissionForAnEditionAndEmailNeverOverwritingIt(t *testing.T) {
	t.Parallel()
	engine, pool := formsEngine(t, false)
	first := submit(t, engine, goodForm, nil)
	second := submit(t, engine, form(map[string]any{"company": "New Co"}), nil)
	if first.Code != 200 || second.Code != 200 {
		t.Fatalf("%d %d", first.Code, second.Code)
	}
	var company string
	if err := pool.QueryRow(t.Context(), `SELECT company FROM judge_interest`).Scan(&company); err != nil {
		t.Fatal(err)
	}
	if n := interestRows(t, pool); n != 1 || company != "Analytical Engines" {
		t.Errorf("%d rows, company %q", n, company)
	}
}

func TestJudgeInterestRefusesABodyThatDeclaresNoLengthBeforeReadingIt(t *testing.T) {
	t.Parallel()
	engine, pool := formsEngine(t, false)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/forms/judge-interest", strings.NewReader(`{"name":"A"}`))
	req.ContentLength = -1
	req.Header.Set("Origin", site)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	if rec.Code != 413 || interestRows(t, pool) != 0 {
		t.Errorf("%d, %d rows", rec.Code, interestRows(t, pool))
	}
}

func TestJudgeInterestRefusesAnOversizedDeclaredLengthWithoutReadingTheBody(t *testing.T) {
	t.Parallel()
	engine, pool := formsEngine(t, false)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/forms/judge-interest", strings.NewReader(`{`))
	req.ContentLength = 9000
	req.Header.Set("Origin", site)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	if rec.Code != 413 || answer(t, rec)["error"] != "That submission is too large." || interestRows(t, pool) != 0 {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestJudgeInterestAnswersAHoneypotHitWithSuccessAndStoresNothing(t *testing.T) {
	t.Parallel()
	engine, pool := formsEngine(t, false)
	rec := submit(t, engine, form(map[string]any{"website": "http://spam.example"}), nil)
	if rec.Code != 200 || rec.Body.String() != `{"ok":true}` || interestRows(t, pool) != 0 {
		t.Errorf("%d %s, %d rows", rec.Code, rec.Body, interestRows(t, pool))
	}
}

func TestJudgeInterestRejectsABadFormWith400AndAMessage(t *testing.T) {
	t.Parallel()
	engine, pool := formsEngine(t, false)
	for name, body := range map[string]map[string]any{
		"a missing name":         form(map[string]any{"name": ""}),
		"a missing company":      form(map[string]any{"company": "  "}),
		"a bad email":            form(map[string]any{"email": "not-an-email"}),
		"a non-URL LinkedIn":     form(map[string]any{"linkedinUrl": "linkedin"}),
		"a javascript: LinkedIn": form(map[string]any{"linkedinUrl": "javascript:alert(1)"}),
		"an over-long message":   form(map[string]any{"message": strings.Repeat("x", 1001)}),
		"an over-long name":      form(map[string]any{"name": strings.Repeat("x", 121)}),
	} {
		rec := submit(t, engine, body, nil)
		if msg, _ := answer(t, rec)["error"].(string); rec.Code != 400 || msg == "" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if interestRows(t, pool) != 0 {
		t.Error("a rejected form was stored")
	}
}

func TestJudgeInterestRejectsABodyThatIsNotJSON(t *testing.T) {
	t.Parallel()
	engine, _ := formsEngine(t, false)
	rec := submit(t, engine, "{nope", nil)
	if rec.Code != 400 || answer(t, rec)["error"] != "Send the form as JSON." {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestJudgeInterestRejectsAnOversizedBody(t *testing.T) {
	t.Parallel()
	engine, pool := formsEngine(t, false)
	if rec := submit(t, engine, form(map[string]any{"message": strings.Repeat("x", 20000)}), nil); rec.Code != 413 {
		t.Errorf("declared: %d", rec.Code)
	}
	// A body longer than it said it was.
	big := `{"name":"` + strings.Repeat("x", 9000) + `"}`
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/forms/judge-interest", strings.NewReader(big))
	req.ContentLength = 100
	req.Header.Set("Origin", site)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	if rec.Code != 413 || interestRows(t, pool) != 0 {
		t.Errorf("understated: %d", rec.Code)
	}
}

func TestJudgeInterestRateLimitsOneAddressAfterTenSubmissions(t *testing.T) {
	t.Parallel()
	engine, _ := formsEngine(t, false)
	same := map[string]string{"x-query-client-ip": "198.51.100.77"}
	for i := range 10 {
		if rec := submit(t, engine, goodForm, same); rec.Code != 200 {
			t.Fatalf("submission %d: %d", i+1, rec.Code)
		}
	}
	blocked := submit(t, engine, goodForm, same)
	if blocked.Code != 429 || answer(t, blocked)["error"] != "Too many submissions. Please try again later." {
		t.Fatalf("%d %s", blocked.Code, blocked.Body)
	}
	if retry := blocked.Header().Get("Retry-After"); retry == "" || strings.Trim(retry, "0123456789") != "" {
		t.Errorf("Retry-After %q", retry)
	}
	// The answer to an allowed origin carries the CORS headers, or the browser hides it.
	if blocked.Header().Get("Access-Control-Allow-Origin") != site {
		t.Error("the 429 has no allow-origin")
	}
	// Another address is not held to it.
	if rec := submit(t, engine, goodForm, nil); rec.Code != 200 {
		t.Errorf("another address: %d", rec.Code)
	}
}

func TestJudgeInterestSharesOneHourlyBudgetAcrossEveryAddress(t *testing.T) {
	t.Parallel()
	engine, _ := formsEngine(t, false)
	spam := form(map[string]any{"website": "x"})
	for i := range 200 {
		if rec := submit(t, engine, spam, nil); rec.Code != 200 {
			t.Fatalf("submission %d: %d", i+1, rec.Code)
		}
	}
	if rec := submit(t, engine, spam, nil); rec.Code != 429 {
		t.Errorf("the 201st: %d", rec.Code)
	}
}

func TestJudgeInterestAnswersTheFailureOfTheDatabaseWith500(t *testing.T) {
	t.Parallel()
	engine := formsEngineOn(t, nil, false)
	rec := submit(t, engine, goodForm, nil)
	if rec.Code != 500 || answer(t, rec)["error"] != "Something went wrong. Please try again or email hello@hacklytics.io." {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestJudgeInterestAnswersThePreflightForAnAllowedOrigin(t *testing.T) {
	t.Parallel()
	engine, _ := formsEngine(t, true)
	for _, o := range []string{"https://hacklytics.io", "https://www.hacklytics.io", "https://hacklytics2027.web.app", "http://localhost:3000", "http://localhost:4321"} {
		rec := preflight(t, engine, o)
		if rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != o || !strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "POST") {
			t.Errorf("%s: %d %v", o, rec.Code, rec.Header())
		}
		if rec.Header().Get("Access-Control-Allow-Headers") != "Content-Type" || rec.Header().Get("Access-Control-Max-Age") != "86400" || rec.Header().Get("Vary") != "Origin" {
			t.Errorf("%s: %v", o, rec.Header())
		}
	}
}

func TestJudgeInterestRefusesThePreflightForAnyOtherOrigin(t *testing.T) {
	t.Parallel()
	engine, _ := formsEngine(t, true)
	for _, o := range []string{"https://evil.example", "https://hacklytics.io.evil.example", ""} {
		rec := preflight(t, engine, o)
		if rec.Code != 403 || rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%q: %d %v", o, rec.Code, rec.Header())
		}
	}
}

func TestJudgeInterestRefusesTheLocalDevServersOnceDeployed(t *testing.T) {
	t.Parallel()
	engine, pool := formsEngine(t, false)
	for _, o := range []string{"http://localhost:4321", "http://127.0.0.1:3000"} {
		if rec := preflight(t, engine, o); rec.Code != 403 {
			t.Errorf("preflight %s: %d", o, rec.Code)
		}
		if rec := submit(t, engine, goodForm, map[string]string{"Origin": o}); rec.Code != 403 {
			t.Errorf("post %s: %d", o, rec.Code)
		}
	}
	if rec := preflight(t, engine, "https://hacklytics.io"); rec.Code != 204 {
		t.Errorf("the site: %d", rec.Code)
	}
	if interestRows(t, pool) != 0 {
		t.Error("a refused origin wrote a row")
	}
}

func TestJudgeInterestRefusesAPostFromAnotherOriginWithoutSaving(t *testing.T) {
	t.Parallel()
	engine, pool := formsEngine(t, false)
	rec := submit(t, engine, goodForm, map[string]string{"Origin": "https://evil.example"})
	if rec.Code != 403 || rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Vary") != "Origin" || interestRows(t, pool) != 0 {
		t.Errorf("%d %v, %d rows", rec.Code, rec.Header(), interestRows(t, pool))
	}
	// No Origin at all is a script, not the form.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/forms/judge-interest", strings.NewReader("{}"))
	none := httptest.NewRecorder()
	engine.ServeHTTP(none, req)
	if none.Code != 403 {
		t.Errorf("no origin: %d", none.Code)
	}
}

func TestJudgeInterestIsNotAGetRoute(t *testing.T) {
	t.Parallel()
	engine, _ := formsEngine(t, false)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/forms/judge-interest", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
}

// Every body in testdata/judge_interest.json was given to the schema of
// packages/api/src/services/judge-interest.ts and to the route's loop over the issues,
// which answered with the parsed form or with the messages. Go must answer the same.
func TestJudgeInterestChecksAFormAsZodDid(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/judge_interest.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name   string            `json:"name"`
		Input  any               `json:"input"`
		OK     bool              `json:"ok"`
		Data   map[string]string `json:"data"`
		Error  string            `json:"error"`
		Fields map[string]string `json:"fields"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		in, issues := parseJudgeInterest(c.Input)
		if c.OK {
			got := map[string]string{"name": in.name, "email": in.email, "company": in.company}
			for k, v := range map[string]*string{"title": in.title, "expertise": in.expertise, "linkedinUrl": in.linkedinURL, "message": in.message} {
				if v != nil {
					got[k] = *v
				}
			}
			if _, given := c.Data["website"]; given {
				got["website"] = in.website
			}
			if len(issues) != 0 || fmt.Sprint(got) != fmt.Sprint(c.Data) {
				t.Errorf("%s: got %v %v, want %v", c.Name, got, issues, c.Data)
			}
			continue
		}
		fields := map[string]string{}
		for _, i := range issues {
			if _, seen := fields[i.field]; !seen {
				fields[i.field] = i.message
			}
		}
		if len(issues) == 0 || issues[0].message != c.Error || fmt.Sprint(fields) != fmt.Sprint(c.Fields) {
			t.Errorf("%s: got %q %v, want %q %v", c.Name, firstMessage(issues), fields, c.Error, c.Fields)
		}
	}
}

func firstMessage(issues []issue) string {
	if len(issues) == 0 {
		return ""
	}
	return issues[0].message
}
