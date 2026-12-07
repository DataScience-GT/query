// Package discordtest is a Discord for tests: a local server that issues, rotates
// and revokes tokens, tracks which account each token belongs to, and records
// every Linked Roles write. Point discord.Options.API at URL, and nothing can
// reach discord.com.
package discordtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/discord"
)

// Put is one Linked Roles write the world took.
type Put struct {
	Account, Bearer string
	Metadata        discord.Metadata
}

// World is the fake Discord. A test sets its fields inside Set, which holds the
// lock the handlers read them under.
type World struct {
	// TokenStatus, MeStatus and PutStatus are what each step answers with, 200
	// unless set. PutStatuses answers the writes in turn, the last one repeating.
	TokenStatus, MeStatus, PutStatus int
	PutStatuses                      []int
	// RefreshFails is "invalid_grant" or "500" to refuse every refresh.
	RefreshFails string
	// RefreshDelay is how long a refresh takes to answer, after it is applied.
	RefreshDelay time.Duration
	// BeforePut runs when a write arrives, before it is judged.
	BeforePut func()
	// Down closes every connection without answering.
	Down bool
	// Username and GlobalName override what /users/@me says about every account.
	Username, GlobalName string

	srv *httptest.Server
	t   testing.TB

	mu            sync.Mutex
	puts          []Put
	bearers       map[string]string
	refreshTokens map[string]string
	issued        []string
	paths         []string
	n             int
	refreshCalls  int
}

// New starts a world that stops with the test.
func New(t testing.TB) *World {
	t.Helper()
	w := &World{t: t, bearers: map[string]string{}, refreshTokens: map[string]string{}}
	w.srv = httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(w.srv.Close)
	return w
}

// URL is where to point the Discord API at.
func (w *World) URL() string { return w.srv.URL }

// Set changes the world's fields under its lock.
func (w *World) Set(f func(*World)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	f(w)
}

// Issue is a token pair the world honours for the account, as a code exchange would give.
func (w *World) Issue(account string) (access, refresh string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	issued := w.issue(account)
	return issued["access_token"].(string), issued["refresh_token"].(string)
}

func (w *World) issue(account string) map[string]any {
	w.n++
	access, refresh := fmt.Sprintf("at-%d", w.n), fmt.Sprintf("rt-%d", w.n)
	w.bearers[access], w.refreshTokens[refresh] = account, account
	w.issued = append(w.issued, access, refresh)
	return map[string]any{"access_token": access, "refresh_token": refresh, "expires_in": 604800}
}

// Last is the metadata Discord holds for an account, and whether it was ever written.
func (w *World) Last(account string) (discord.Metadata, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := len(w.puts) - 1; i >= 0; i-- {
		if w.puts[i].Account == account {
			return w.puts[i].Metadata, true
		}
	}
	return discord.Metadata{}, false
}

// Puts is every write so far, oldest first.
func (w *World) Puts() []Put {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Put(nil), w.puts...)
}

// PutsFor is the writes for one account.
func (w *World) PutsFor(account string) []Put {
	var out []Put
	for _, p := range w.Puts() {
		if p.Account == account {
			out = append(out, p)
		}
	}
	return out
}

// PutCount is how many writes there have been.
func (w *World) PutCount() int { return len(w.Puts()) }

// Issued is every token issued, in order: an access token, then its refresh token.
func (w *World) Issued() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.issued...)
}

// Paths is every request so far, as "METHOD /path".
func (w *World) Paths() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.paths...)
}

// ForgetPaths starts the list of requests again.
func (w *World) ForgetPaths() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.paths = nil
}

// Called is how many requests ended in suffix.
func (w *World) Called(suffix string) int {
	n := 0
	for _, p := range w.Paths() {
		if strings.HasSuffix(p, suffix) {
			n++
		}
	}
	return n
}

// RefreshCalls is how many refresh tokens were presented.
func (w *World) RefreshCalls() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.refreshCalls
}

func reply(rw http.ResponseWriter, status int, body any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(body)
}

func (w *World) serve(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	down := w.Down
	w.paths = append(w.paths, r.Method+" "+r.URL.Path)
	w.mu.Unlock()
	if down {
		panic(http.ErrAbortHandler)
	}
	switch r.URL.Path {
	case "/oauth2/token":
		_ = r.ParseForm()
		w.token(rw, r.PostForm)
	case "/users/@me":
		w.me(rw, r)
	default:
		w.role(rw, r)
	}
}

func (w *World) token(rw http.ResponseWriter, form url.Values) {
	w.mu.Lock()
	if form.Get("grant_type") == "authorization_code" {
		defer w.mu.Unlock()
		if w.TokenStatus != 0 && w.TokenStatus != 200 {
			reply(rw, w.TokenStatus, map[string]any{"retry_after": 4.2})
			return
		}
		reply(rw, 200, w.issue(strings.TrimPrefix(form.Get("code"), "code-")))
		return
	}
	w.refreshCalls++
	account, known := w.refreshTokens[form.Get("refresh_token")]
	fails, delay := w.RefreshFails, w.RefreshDelay
	switch {
	case fails == "invalid_grant" || !known && fails == "":
		w.mu.Unlock()
		reply(rw, 400, map[string]any{"error": "invalid_grant"})
		return
	case fails == "500":
		w.mu.Unlock()
		reply(rw, 500, map[string]any{})
		return
	}
	delete(w.refreshTokens, form.Get("refresh_token"))
	issued := w.issue(account)
	w.mu.Unlock()
	time.Sleep(delay)
	reply(rw, 200, issued)
}

func (w *World) accountOf(r *http.Request) (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	account, ok := w.bearers[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	return account, ok
}

func (w *World) me(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	status, username, global := w.MeStatus, w.Username, w.GlobalName
	w.mu.Unlock()
	account, ok := w.accountOf(r)
	switch {
	case status != 0 && status != 200:
		reply(rw, status, map[string]any{})
	case !ok:
		reply(rw, 401, map[string]any{})
	default:
		if username == "" {
			username, global = account, account
		}
		reply(rw, 200, map[string]any{"id": account, "username": username, "global_name": global})
	}
}

func (w *World) role(rw http.ResponseWriter, r *http.Request) {
	account, ok := w.accountOf(r)
	if !ok {
		reply(rw, 401, map[string]any{})
		return
	}
	w.mu.Lock()
	hook := w.BeforePut
	w.mu.Unlock()
	if hook != nil {
		hook()
	}
	var body struct {
		Metadata discord.Metadata `json:"metadata"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	w.mu.Lock()
	defer w.mu.Unlock()
	status := w.PutStatus
	if len(w.PutStatuses) > 0 {
		status = w.PutStatuses[min(len(w.puts), len(w.PutStatuses)-1)]
	}
	if status != 0 && status != 200 {
		reply(rw, status, map[string]any{"retry_after": 2})
		return
	}
	w.puts = append(w.puts, Put{account, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), body.Metadata})
	reply(rw, 200, map[string]any{})
}
