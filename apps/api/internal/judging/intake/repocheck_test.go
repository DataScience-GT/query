// ports: packages/api/src/services/judging/repo-check.test.ts
package intake

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	deadline = time.Date(2026, 2, 8, 12, 0, 0, 0, time.UTC)
	teamApp  = repoRef{"team", "app"}
)

// reply is what the fake GitHub answers a request with.
type reply struct {
	status  int
	body    any
	headers map[string]string
}

// rule answers a request whose URL holds part. The first rule that fits wins.
type rule struct {
	part  string
	reply func() reply
}

func answer(part string, r reply) rule { return rule{part, func() reply { return r }} }

type githubCall struct {
	url    string
	header http.Header
}

// fakeGitHub is a GitHub that answers by URL substring, in the order the rules are
// given, and keeps what it was asked.
type fakeGitHub struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls []githubCall
}

func newFakeGitHub(t *testing.T, rules ...rule) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.calls = append(g.calls, githubCall{r.URL.RequestURI(), r.Header.Clone()})
		g.mu.Unlock()
		out := reply{status: 200, body: map[string]any{}}
		for _, rule := range rules {
			if strings.Contains(r.URL.RequestURI(), rule.part) {
				out = rule.reply()
				break
			}
		}
		for k, v := range out.headers {
			w.Header().Set(k, v)
		}
		if out.status == 0 {
			out.status = 200
		}
		if out.body == nil {
			out.body = map[string]any{}
		}
		w.WriteHeader(out.status)
		_ = json.NewEncoder(w).Encode(out.body)
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGitHub) urls() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]string, len(g.calls))
	for i, c := range g.calls {
		out[i] = c.url
	}
	return out
}

func (g *fakeGitHub) client(token string) *githubClient {
	return &githubClient{http: g.srv.Client(), base: g.srv.URL, token: token}
}

func repoReply(pushedAt string) reply {
	if pushedAt == "" {
		return reply{body: map[string]any{"pushed_at": nil}}
	}
	return reply{body: map[string]any{"pushed_at": pushedAt}}
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestParseRepoURL(t *testing.T) {
	t.Parallel()
	ok := func(in string, want repoRef) {
		t.Helper()
		if got, found := parseRepoURL(in); !found || got != want {
			t.Errorf("parseRepoURL(%q) = %v, %v; want %v", in, got, found, want)
		}
	}
	none := func(in string) {
		t.Helper()
		if got, found := parseRepoURL(in); found {
			t.Errorf("parseRepoURL(%q) = %v; want none", in, got)
		}
	}

	t.Run("reads owner and repo from the usual links", func(t *testing.T) {
		for _, in := range []string{
			"https://github.com/team/app", "https://www.github.com/team/app/", "http://github.com/team/app",
			"github.com/team/app", "  https://github.com/team/app  ",
		} {
			ok(in, teamApp)
		}
	})
	t.Run("drops .git, trailing paths, queries and hashes", func(t *testing.T) {
		ok("https://github.com/team/app.git", teamApp)
		ok("https://github.com/team/app/tree/main/src", teamApp)
		ok("https://github.com/team/app/issues/3?x=1#top", teamApp)
		ok("https://github.com/team/my.app-v2_x", repoRef{"team", "my.app-v2_x"})
	})
	t.Run("is not fooled by other hosts or look-alikes", func(t *testing.T) {
		for _, in := range []string{
			"https://gitlab.com/team/app", "https://github.com.evil.io/team/app", "https://evil.io/github.com/team/app",
			"https://gist.github.com/team/abc", "ftp://github.com/team/app", "https://team.github.io/app",
		} {
			none(in)
		}
	})
	t.Run("refuses links that are not a repo", func(t *testing.T) {
		for _, in := range []string{
			"https://github.com/team", "https://github.com/", "https://github.com/orgs/team/people", "https://github.com/settings/profile",
			"https://github.com/team/..", "https://github.com/-bad/app", "https://github.com/team/ap p", "not a url", "",
		} {
			none(in)
		}
	})
}

// The links as the TypeScript parses them, over the WHATWG URL cases golden.json holds.
func TestRepoURLsAsTheTypeScriptParsesThem(t *testing.T) {
	t.Parallel()
	for _, c := range golden.URLs {
		ref, ok := parseRepoURL(c.Input)
		if (c.Repo != nil) != ok || (ok && ref != repoRef(*c.Repo)) {
			t.Errorf("parseRepoURL(%q) = %v, %v; TypeScript gave %v", c.Input, ref, ok, c.Repo)
		}
	}
}

func TestReposOfEntry(t *testing.T) {
	t.Parallel()
	refs := func(githubURL string, links ...string) []repoRef {
		var gh *string
		if githubURL != "" {
			gh = &githubURL
		}
		return reposOfEntry(gh, links)
	}
	t.Run("puts the portal project's link first", func(t *testing.T) {
		got := refs("https://github.com/team/app", "https://github.com/other/thing")
		if want := []repoRef{teamApp, {"other", "thing"}}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("takes the repo links among the demo links and skips the rest", func(t *testing.T) {
		got := refs("", "https://devpost.com/software/app", "https://github.com/team", "https://github.com/team/app/tree/dev")
		if want := []repoRef{teamApp}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("lists a repo once however it is linked", func(t *testing.T) {
		got := refs("https://github.com/team/app", "https://github.com/Team/App.git", "https://github.com/team/app/issues")
		if want := []repoRef{teamApp}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("uses the demo links when the project's own link is not a repo", func(t *testing.T) {
		got := refs("https://github.com/team", "https://github.com/team/app")
		if want := []repoRef{teamApp}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("stops at three", func(t *testing.T) {
		var links []string
		for n := 1; n <= 5; n++ {
			links = append(links, "https://github.com/t/r"+strconv.Itoa(n))
		}
		var names []string
		for _, r := range refs("", links...) {
			names = append(names, r.Repo)
		}
		if want := []string{"r1", "r2", "r3"}; !slices.Equal(names, want) {
			t.Errorf("got %q, want %q", names, want)
		}
	})
	t.Run("is empty with no repo anywhere", func(t *testing.T) {
		if got := refs(""); len(got) != 0 {
			t.Errorf("got %v", got)
		}
		if got := refs("", "https://example.com"); len(got) != 0 {
			t.Errorf("got %v", got)
		}
	})
}

func TestIsLate(t *testing.T) {
	t.Parallel()
	t.Run("flags only a push after the deadline", func(t *testing.T) {
		for _, c := range []struct {
			pushed time.Time
			late   bool
		}{{deadline.Add(-time.Millisecond), false}, {deadline, false}, {deadline.Add(time.Millisecond), true}} {
			if got := isLate(c.pushed, deadline, 0); got != c.late {
				t.Errorf("isLate(%v) = %v, want %v", c.pushed, got, c.late)
			}
		}
	})
	t.Run("adds the grace, and a push on its last millisecond is on time", func(t *testing.T) {
		edge := deadline.Add(15 * time.Minute)
		if isLate(edge, deadline, 15) || !isLate(edge.Add(time.Millisecond), deadline, 15) || isLate(deadline.Add(10*time.Minute), deadline, 15) {
			t.Error("the grace is not applied to the millisecond")
		}
	})
}

// commitBody and eventBody are what GitHub's commits and events lists hold.
func commitBody(sha, message string) map[string]any {
	return map[string]any{
		"sha": sha, "html_url": "https://github.com/team/app/commit/" + sha,
		"commit": map[string]any{"message": message, "author": map[string]any{"name": "Ada"}, "committer": map[string]any{"date": "1999-01-01T00:00:00Z"}},
	}
}

func pushEventBody(at, ref string) map[string]any {
	return map[string]any{"type": "PushEvent", "created_at": at, "actor": map[string]any{"login": "ada"}, "payload": map[string]any{"ref": ref}}
}

func TestGitHubClientReadsAtMost4MBOfAnAnswer(t *testing.T) {
	t.Parallel()
	read := func(t *testing.T, padding int) githubReply {
		t.Helper()
		g := newFakeGitHub(t, answer("/repos/team/app", reply{body: map[string]any{"pad": strings.Repeat("x", padding)}}))
		got, err := g.client("").get(t.Context(), "/repos/team/app")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := read(t, 3<<20); got.status != 200 || got.body == nil {
		t.Errorf("an answer of 3 MB: %+v", got.status)
	}
	// What is cut off is not JSON, which reads as no body at all.
	if got := read(t, 5<<20); got.status != 200 || got.body != nil {
		t.Errorf("an answer of 5 MB: status %d, body read: %t", got.status, got.body != nil)
	}
}

func TestCheckRepo(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, grace int32, token string, rules ...rule) (*fakeGitHub, repoOne, error) {
		t.Helper()
		g := newFakeGitHub(t, rules...)
		one, err := g.client(token).checkRepo(t.Context(), teamApp, deadline, grace)
		return g, one, err
	}
	outcomeOf := func(t *testing.T, grace int32, rules ...rule) string {
		t.Helper()
		_, one, err := run(t, grace, "", rules...)
		if err != nil {
			t.Fatal(err)
		}
		return one.outcome
	}

	t.Run("is ok when the last push was before the deadline", func(t *testing.T) {
		g, one, err := run(t, 0, "", answer("/repos/team/app", repoReply("2026-02-08T11:59:59Z")))
		if err != nil || one.outcome != OutcomeOK || one.pushedAt == nil || !one.pushedAt.Equal(at("2026-02-08T11:59:59Z")) || one.evidence != nil {
			t.Errorf("got %+v, %v", one, err)
		}
		if len(g.urls()) != 1 {
			t.Errorf("%d requests, want 1", len(g.urls()))
		}
	})
	t.Run("is ok for a push exactly on the deadline, and for an empty repo", func(t *testing.T) {
		if got := outcomeOf(t, 0, answer("/repos/team/app", repoReply("2026-02-08T12:00:00Z"))); got != OutcomeOK {
			t.Errorf("on the deadline: %s", got)
		}
		_, one, err := run(t, 0, "", answer("/repos/team/app", repoReply("")))
		if err != nil || one.outcome != OutcomeOK || one.pushedAt != nil {
			t.Errorf("empty repo: %+v, %v", one, err)
		}
	})
	t.Run("is ok inside the grace and late one second past it", func(t *testing.T) {
		if got := outcomeOf(t, 15, answer("/repos/team/app", repoReply("2026-02-08T12:15:00Z"))); got != OutcomeOK {
			t.Errorf("inside the grace: %s", got)
		}
		if got := outcomeOf(t, 15, answer("/repos/team/app", repoReply("2026-02-08T12:15:01Z"))); got != OutcomeLate {
			t.Errorf("past the grace: %s", got)
		}
	})
	t.Run("gathers commits and pushes after the deadline for a late repo", func(t *testing.T) {
		g, one, err := run(t, 0, "",
			answer("/commits", reply{body: []any{commitBody("abc123", "fix the demo\n\nlong body")}}),
			answer("/events", reply{body: []any{
				pushEventBody("2026-02-08T13:00:00Z", "refs/heads/dev"),
				pushEventBody("2026-02-08T10:00:00Z", "refs/heads/main"),
				map[string]any{"type": "WatchEvent", "created_at": "2026-02-08T14:00:00Z"},
			}}),
			answer("/repos/team/app", repoReply("2026-02-08T13:00:00Z")))
		if err != nil || one.outcome != OutcomeLate {
			t.Fatalf("got %+v, %v", one, err)
		}
		want := &Evidence{
			Commits: []Commit{{SHA: "abc123", Message: "fix the demo", Author: ptr("Ada"), CommittedAt: ptr("1999-01-01T00:00:00Z"), URL: "https://github.com/team/app/commit/abc123"}},
			Pushes:  []Push{{At: "2026-02-08T13:00:00Z", Ref: ptr("refs/heads/dev"), Pusher: ptr("ada")}},
		}
		if !reflect.DeepEqual(one.evidence, want) {
			t.Errorf("evidence = %+v, want %+v", one.evidence, want)
		}
		urls := g.urls()
		if !strings.Contains(urls[1], "since=2026-02-08T12%3A00%3A00.000Z&per_page=20") || !strings.Contains(urls[2], "/events?per_page=100") {
			t.Errorf("requests = %q", urls)
		}
	})
	t.Run("keeps at most 20 commits and 20 pushes", func(t *testing.T) {
		var commits, pushes []any
		for i := range 30 {
			commits = append(commits, commitBody(strconv.Itoa(i), "m"))
			pushes = append(pushes, pushEventBody("2026-02-09T00:00:"+pad2(i)+"Z", "r"))
		}
		_, one, err := run(t, 0, "", answer("/commits", reply{body: commits}), answer("/events", reply{body: pushes}), answer("/repos/team/app", repoReply("2026-02-09T00:00:00Z")))
		if err != nil || len(one.evidence.Commits) != 20 || len(one.evidence.Pushes) != 20 {
			t.Errorf("got %+v, %v", one.evidence, err)
		}
	})
	t.Run("cuts a commit message at 200 UTF-16 units without splitting an emoji", func(t *testing.T) {
		message := strings.Repeat("a", 199) + "😀 and more"
		_, one, err := run(t, 0, "", answer("/commits", reply{body: []any{commitBody("x", message)}}), answer("/repos/team/app", repoReply("2026-02-09T00:00:00Z")))
		if err != nil || one.evidence.Commits[0].Message != strings.Repeat("a", 199) {
			t.Errorf("got %q, %v", one.evidence.Commits[0].Message, err)
		}
	})
	t.Run("says which evidence could not be fetched", func(t *testing.T) {
		_, one, err := run(t, 0, "", answer("/commits", reply{body: []any{}}), answer("/events", reply{status: 500}), answer("/repos/team/app", repoReply("2026-02-09T00:00:00Z")))
		if err != nil || !slices.Equal(one.gaps, []string{"pushes"}) {
			t.Errorf("gaps = %v, %v", one.gaps, err)
		}
	})
	t.Run("is still late when the evidence cannot be fetched", func(t *testing.T) {
		_, one, err := run(t, 0, "", answer("/commits", reply{status: 500}), answer("/events", reply{status: 500}), answer("/repos/team/app", repoReply("2026-02-09T00:00:00Z")))
		if err != nil || one.outcome != OutcomeLate || !reflect.DeepEqual(one.evidence, &Evidence{Commits: []Commit{}, Pushes: []Push{}}) {
			t.Errorf("got %+v, %v", one, err)
		}
	})
	t.Run("calls a missing, private or blocked repo unreadable", func(t *testing.T) {
		for _, status := range []int{404, 403, 451, 410} {
			_, one, err := run(t, 0, "", answer("/repos/team/app", reply{status: status}))
			if err != nil || one.outcome != OutcomeUnreadable || one.pushedAt != nil {
				t.Errorf("status %d: %+v, %v", status, one, err)
			}
		}
	})
	t.Run("calls a server failure or a dropped connection an error", func(t *testing.T) {
		if got := outcomeOf(t, 0, answer("/repos/team/app", reply{status: 502})); got != OutcomeError {
			t.Errorf("502: %s", got)
		}
		dropped := &githubClient{
			http: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("fetch failed") })},
			base: "http://github.invalid",
		}
		one, err := dropped.checkRepo(t.Context(), teamApp, deadline, 0)
		if err != nil || one.outcome != OutcomeError {
			t.Errorf("dropped: %+v, %v", one, err)
		}
	})
	t.Run("calls a push time GitHub did not write as a time an error", func(t *testing.T) {
		if got := outcomeOf(t, 0, answer("/repos/team/app", repoReply("yesterday"))); got != OutcomeError {
			t.Errorf("got %s", got)
		}
	})
	t.Run("sends a User-Agent, and the token only when there is one", func(t *testing.T) {
		without, _, _ := run(t, 0, "", answer("/repos/team/app", repoReply("")))
		if h := without.calls[0].header; h.Get("User-Agent") == "" || h.Get("Authorization") != "" {
			t.Errorf("without a token: %v", h)
		}
		with, _, _ := run(t, 0, "ghp_x", answer("/repos/team/app", repoReply("")))
		if got := with.calls[0].header.Get("Authorization"); got != "Bearer ghp_x" {
			t.Errorf("with a token: %q", got)
		}
	})
	t.Run("times a request out after 10 seconds", func(t *testing.T) {
		var wait time.Duration
		client := &githubClient{
			http: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				d, ok := r.Context().Deadline()
				if !ok {
					t.Error("the request has no deadline")
				}
				wait = time.Until(d)
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody}, nil
			})},
			base: "http://github.invalid",
		}
		if _, err := client.get(t.Context(), "/repos/team/app"); err != nil {
			t.Fatal(err)
		}
		if wait < 9*time.Second || wait > 10*time.Second {
			t.Errorf("the request may take %v, want 10s", wait)
		}
	})

	t.Run("rate limits", func(t *testing.T) {
		rejects := func(t *testing.T, r reply) {
			t.Helper()
			_, _, err := run(t, 0, "", answer("/repos/team/app", r))
			if !errors.Is(err, errRateLimited) {
				t.Errorf("err = %v, want a rate limit", err)
			}
		}
		t.Run("stops on a 403 with no requests left", func(t *testing.T) {
			rejects(t, reply{status: 403, headers: map[string]string{"x-ratelimit-remaining": "0"}})
		})
		t.Run("stops on retry-after and on 429", func(t *testing.T) {
			rejects(t, reply{status: 403, headers: map[string]string{"retry-after": "60"}})
			rejects(t, reply{status: 429})
		})
		t.Run("stops on a 403 whose message is a secondary rate limit", func(t *testing.T) {
			rejects(t, reply{status: 403, body: map[string]any{"message": "You have exceeded a secondary rate limit."}})
		})
		t.Run("does not mistake a private repo's 403 for a limit", func(t *testing.T) {
			if got := outcomeOf(t, 0, answer("/repos/team/app", reply{status: 403, headers: map[string]string{"x-ratelimit-remaining": "40"}})); got != OutcomeUnreadable {
				t.Errorf("got %s", got)
			}
		})
		t.Run("makes no more requests once the last one used the budget up", func(t *testing.T) {
			g := newFakeGitHub(t, answer("/repos/team/app", reply{body: map[string]any{"pushed_at": nil}, headers: map[string]string{"x-ratelimit-remaining": "0"}}))
			client := g.client("")
			if one, err := client.checkRepo(t.Context(), teamApp, deadline, 0); err != nil || one.outcome != OutcomeOK {
				t.Errorf("first: %+v, %v", one, err)
			}
			if _, err := client.checkRepo(t.Context(), teamApp, deadline, 0); !errors.Is(err, errRateLimited) {
				t.Errorf("second: err = %v, want a rate limit", err)
			}
			if len(g.urls()) != 1 {
				t.Errorf("%d requests, want 1", len(g.urls()))
			}
		})
	})
}

func pad2(i int) string {
	if i < 10 {
		return "0" + strconv.Itoa(i)
	}
	return strconv.Itoa(i)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCheckEntry(t *testing.T) {
	t.Parallel()
	refs := []repoRef{{"t", "a"}, {"t", "b"}}
	check := func(t *testing.T, list []repoRef, grace int32, rules ...rule) repoResult {
		t.Helper()
		found := newFakeGitHub(t, rules...).client("").checkEntry(t.Context(), list, deadline, grace)
		return settle(found, deadline, grace)
	}

	t.Run("flags the entry when any of its repos is late, with that repo's evidence", func(t *testing.T) {
		done := check(t, refs, 0, answer("/repos/t/a", repoReply("2026-02-08T10:00:00Z")), answer("/repos/t/b", repoReply("2026-02-08T13:00:00Z")))
		if done.outcome != OutcomeLate || *done.ref != refs[1] {
			t.Errorf("got %s %v", done.outcome, done.ref)
		}
		var got [][2]string
		for _, r := range done.repos {
			got = append(got, [2]string{r.Repo, r.Outcome})
		}
		if want := [][2]string{{"a", OutcomeOK}, {"b", OutcomeLate}}; !slices.Equal(got, want) {
			t.Errorf("repos = %v, want %v", got, want)
		}
		if done.repos[1].Evidence == nil || done.repos[0].Evidence != nil {
			t.Error("the late repo should have evidence and the ok one none")
		}
	})
	t.Run("is ok only when every repo is", func(t *testing.T) {
		rules := []rule{answer("/repos/t/a", repoReply("2026-02-08T10:00:00Z")), answer("/repos/t/b", reply{status: 404})}
		if got := check(t, refs, 0, rules...).outcome; got != OutcomeUnreadable {
			t.Errorf("with one unreadable: %s", got)
		}
		rules[1] = answer("/repos/t/b", repoReply("2026-02-08T11:00:00Z"))
		if got := check(t, refs, 0, rules...).outcome; got != OutcomeOK {
			t.Errorf("with both ok: %s", got)
		}
	})
	t.Run("applies the grace it is settled with, not the one it was fetched with", func(t *testing.T) {
		found := newFakeGitHub(t, answer("/repos/t/a", repoReply("2026-02-08T12:30:00Z"))).client("").checkEntry(t.Context(), refs[:1], deadline, 0)
		for grace, want := range map[int32]string{0: OutcomeLate, 60: OutcomeOK, 29: OutcomeLate, 30: OutcomeOK} {
			if got := settle(found, deadline, grace).outcome; got != want {
				t.Errorf("grace %d: %s, want %s", grace, got, want)
			}
		}
	})
	t.Run("has no repo to check without a link", func(t *testing.T) {
		if got := check(t, nil, 0); got.outcome != OutcomeNoRepo || len(got.repos) != 0 {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("is an error when the rate limit hits before any repo is late", func(t *testing.T) {
		got := check(t, refs, 0, answer("/repos/t/a", repoReply("2026-02-08T10:00:00Z")), answer("/repos/t/b", reply{status: 429}))
		if got.outcome != OutcomeError {
			t.Errorf("got %s", got.outcome)
		}
	})
	t.Run("still reports a late repo found before the rate limit", func(t *testing.T) {
		got := check(t, refs, 0,
			answer("/commits", reply{status: 500}), answer("/events", reply{status: 500}),
			answer("/repos/t/a", repoReply("2026-02-08T13:00:00Z")), answer("/repos/t/b", reply{status: 429}))
		if got.outcome != OutcomeLate {
			t.Errorf("got %s", got.outcome)
		}
	})
}

func result(edit func(*repoResult)) repoResult {
	r := repoResult{repoOne: repoOne{outcome: OutcomeLate, ref: &teamApp, pushedAt: ptr(at("2026-02-08T13:00:00Z")), evidence: &Evidence{Commits: []Commit{}, Pushes: []Push{}}}, repos: []RepoPart{}}
	if edit != nil {
		edit(&r)
	}
	return r
}

func decided(edit func(*checkState)) *checkState {
	s := &checkState{
		RepoOwner: ptr("team"), RepoName: ptr("app"), Outcome: OutcomeLate, PushedAt: ptr(at("2026-02-08T13:00:00Z")),
		Evidence: &Evidence{Commits: []Commit{}, Pushes: []Push{}}, CheckedAt: at("2026-02-08T14:00:00Z"), Decision: DecisionCleared,
		DecidedByID: ptr("admin"), DecidedAt: ptr(at("2026-02-08T15:00:00Z")), Note: ptr("agreed with the team"),
		Repos: []RepoPart{}, LastOutcome: ptr(OutcomeLate),
	}
	if edit != nil {
		edit(s)
	}
	return s
}

func pending(edit func(*checkState)) *checkState {
	return decided(func(s *checkState) {
		s.Decision, s.DecidedAt = DecisionPending, nil
		if edit != nil {
			edit(s)
		}
	})
}

func TestNextCheck(t *testing.T) {
	t.Parallel()
	checkedAt := at("2026-02-08T16:00:00Z")

	t.Run("stores a first check as pending", func(t *testing.T) {
		got := nextCheck(nil, result(nil), checkedAt)
		if got == nil || got.Outcome != OutcomeLate || got.Decision != DecisionPending || !got.CheckedAt.Equal(checkedAt) {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("refreshes a pending check", func(t *testing.T) {
		got := nextCheck(pending(func(s *checkState) { s.Outcome = OutcomeOK }), result(nil), checkedAt)
		if got == nil || got.Outcome != OutcomeLate || got.Decision != DecisionPending {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("keeps a pending late flag when a later check cannot look or finds nothing", func(t *testing.T) {
		flag := pending(nil)
		for _, outcome := range []string{OutcomeError, OutcomeUnreadable, OutcomeNoRepo, OutcomeOK} {
			got := nextCheck(flag, result(func(r *repoResult) { r.outcome, r.pushedAt, r.evidence = outcome, nil, nil }), checkedAt)
			if got == nil || got.Outcome != OutcomeLate || got.PushedAt != flag.PushedAt || got.Evidence != flag.Evidence ||
				got.Decision != DecisionPending || *got.LastOutcome != outcome || !got.CheckedAt.Equal(checkedAt) {
				t.Errorf("after %s: %+v", outcome, got)
			}
		}
	})

	t.Run("evidence of a pending late flag", func(t *testing.T) {
		commit := func(sha string) Commit { return Commit{SHA: sha, Message: sha, Author: ptr("Ada"), URL: "u"} }
		push := func(at string) Push { return Push{At: at, Ref: ptr("r"), Pusher: ptr("p")} }
		held := &Evidence{Commits: []Commit{commit("old")}, Pushes: []Push{push("2026-02-08T13:00:00Z")}}
		part := func(e *Evidence, pushedAt string) RepoPart {
			return RepoPart{Owner: "team", Repo: "app", Outcome: OutcomeLate, PushedAt: &pushedAt, Evidence: e}
		}
		flag := pending(func(s *checkState) { s.Evidence, s.Repos = held, []RepoPart{part(held, "2026-02-08T13:00:00.000Z")} })
		later := at("2026-02-08T18:00:00Z")
		found := func(e *Evidence, gaps ...string) repoResult {
			return result(func(r *repoResult) {
				r.pushedAt, r.evidence, r.repos = &later, e, []RepoPart{part(e, isoString(later))}
				r.repoGaps = map[string][]string{}
				if len(gaps) > 0 {
					r.repoGaps["team/app"] = gaps
				}
			})
		}

		t.Run("keeps it, and takes the new push time, when the fetch failed", func(t *testing.T) {
			got := nextCheck(flag, found(&Evidence{Commits: []Commit{}, Pushes: []Push{}}, "commits", "pushes"), checkedAt)
			if got.Outcome != OutcomeLate || !got.PushedAt.Equal(later) || !reflect.DeepEqual(got.Evidence, held) {
				t.Errorf("got %+v", got)
			}
			if p := got.Repos[0]; *p.PushedAt != isoString(later) || !reflect.DeepEqual(p.Evidence, held) {
				t.Errorf("part = %+v", p)
			}
		})
		t.Run("keeps what an empty fetch lacks and takes what the other fetch found", func(t *testing.T) {
			fresh := &Evidence{Commits: []Commit{commit("new")}, Pushes: []Push{}}
			got := nextCheck(flag, found(fresh), checkedAt)
			if want := (&Evidence{Commits: []Commit{commit("new")}, Pushes: held.Pushes}); !reflect.DeepEqual(got.Evidence, want) {
				t.Errorf("got %+v, want %+v", got.Evidence, want)
			}
		})
		t.Run("takes the new evidence when the fetch succeeded", func(t *testing.T) {
			fresh := &Evidence{Commits: []Commit{commit("new")}, Pushes: []Push{push("2026-02-08T18:00:00Z")}}
			if got := nextCheck(flag, found(fresh), checkedAt); !reflect.DeepEqual(got.Evidence, fresh) {
				t.Errorf("got %+v, want %+v", got.Evidence, fresh)
			}
		})
		t.Run("keeps a failed side only where it failed", func(t *testing.T) {
			fresh := &Evidence{Commits: []Commit{}, Pushes: []Push{push("2026-02-08T18:00:00Z")}}
			want := &Evidence{Commits: held.Commits, Pushes: fresh.Pushes}
			if got := nextCheck(flag, found(fresh, "commits"), checkedAt); !reflect.DeepEqual(got.Evidence, want) {
				t.Errorf("got %+v, want %+v", got.Evidence, want)
			}
		})
	})

	t.Run("replaces a pending late flag with a newer late one", func(t *testing.T) {
		pushedAt := at("2026-02-08T18:00:00Z")
		got := nextCheck(pending(nil), result(func(r *repoResult) { r.pushedAt = &pushedAt }), checkedAt)
		if got.Outcome != OutcomeLate || !got.PushedAt.Equal(pushedAt) || *got.LastOutcome != OutcomeLate {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("leaves a decided entry alone when nothing was pushed since", func(t *testing.T) {
		for _, decision := range []string{DecisionCleared, DecisionDisqualified} {
			if got := nextCheck(decided(func(s *checkState) { s.Decision = decision }), result(nil), checkedAt); got != nil {
				t.Errorf("%s: got %+v, want nothing", decision, got)
			}
		}
	})
	t.Run("reopens a decided entry pushed to after the decision", func(t *testing.T) {
		pushedAt := at("2026-02-08T15:00:01Z")
		for _, decision := range []string{DecisionCleared, DecisionDisqualified} {
			removed := decision == DecisionDisqualified
			got := nextCheck(decided(func(s *checkState) { s.Decision, s.RemovedEntry = decision, removed }),
				result(func(r *repoResult) {
					r.pushedAt = &pushedAt
					r.evidence = &Evidence{Commits: []Commit{}, Pushes: []Push{{At: isoString(pushedAt), Ref: ptr("r"), Pusher: ptr("p")}}}
				}), checkedAt)
			if got == nil || got.Decision != DecisionPending || got.DecidedByID != nil || got.DecidedAt != nil || got.Note != nil ||
				!got.PushedAt.Equal(pushedAt) || got.RemovedEntry != removed || len(got.Evidence.Pushes) != 1 {
				t.Errorf("%s: got %+v", decision, got)
			}
		}
	})
	t.Run("does not reopen on a push exactly at the decision", func(t *testing.T) {
		if got := nextCheck(decided(nil), result(func(r *repoResult) { r.pushedAt = ptr(at("2026-02-08T15:00:00Z")) }), checkedAt); got != nil {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("never undoes a decision because a check could not look", func(t *testing.T) {
		for _, outcome := range []string{OutcomeError, OutcomeUnreadable, OutcomeNoRepo, OutcomeOK} {
			if got := nextCheck(decided(nil), result(func(r *repoResult) { r.outcome, r.pushedAt = outcome, nil }), checkedAt); got != nil {
				t.Errorf("%s: got %+v", outcome, got)
			}
		}
	})
}
