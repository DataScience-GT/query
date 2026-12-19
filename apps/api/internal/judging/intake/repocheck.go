package intake

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	whatwg "github.com/nationallibraryofnorway/whatwg-url/url"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
)

// Late-push check. When an organiser turns it on for an edition, each project's
// GitHub repo is looked at and flagged if it was pushed to after the submission
// deadline. The signal is GitHub's own pushed_at (any branch), never commit dates,
// which come from the hacker's machine and can be set to anything. The commits and
// pushes after the deadline are kept as evidence for the organiser; they do not
// decide anything. Nothing is disqualified here: this only raises flags, and a flag
// waits for an organiser.

// What one repo, and an entry's repos together, came to.
const (
	OutcomeOK         = "ok"
	OutcomeLate       = "late"
	OutcomeNoRepo     = "no_repo"
	OutcomeUnreadable = "unreadable"
	OutcomeError      = "error"
)

// Where an organiser's decision stands.
const (
	DecisionPending      = "pending"
	DecisionDisqualified = "disqualified"
	DecisionCleared      = "cleared"
)

const (
	maxRepos       = 3
	requestTimeout = 10 * time.Second
	maxInFlight    = 5
	// maxReplyBytes is the most of a GitHub answer that is read, well over the largest
	// page this client asks for (100 events). What is cut off is not JSON, so it reads
	// as no body.
	maxReplyBytes = 4 << 20
	evidenceLimit = 20
	// RepoCheckEvery is how often an edition's check may start.
	RepoCheckEvery = 15 * time.Minute
	// SubmissionWindow is how long after hacking begins projects are still accepted:
	// the deadline a push is late against.
	submissionWindow = 36 * time.Hour
)

type repoRef struct{ Owner, Repo string }

// Commit is a commit pushed after the deadline.
type Commit struct {
	SHA         string  `json:"sha"`
	Message     string  `json:"message"`
	Author      *string `json:"author"`
	CommittedAt *string `json:"committedAt"`
	URL         string  `json:"url"`
}

// Push is a push event after the deadline.
type Push struct {
	At     string  `json:"at"`
	Ref    *string `json:"ref"`
	Pusher *string `json:"pusher"`
}

// Evidence is at most 20 commits and 20 pushes, shown for context and never decided
// on.
type Evidence struct {
	Commits []Commit `json:"commits"`
	Pushes  []Push   `json:"pushes"`
}

// RepoPart is how one repo of an entry fared.
type RepoPart struct {
	Owner    string    `json:"owner"`
	Repo     string    `json:"repo"`
	Outcome  string    `json:"outcome"`
	PushedAt *string   `json:"pushedAt"`
	Evidence *Evidence `json:"evidence"`
}

func (p RepoPart) key() string { return repoKey(repoRef{p.Owner, p.Repo}) }

func repoKey(ref repoRef) string { return strings.ToLower(ref.Owner + "/" + ref.Repo) }

// DecodeEvidence reads a stored evidence column, nil for none.
func DecodeEvidence(raw []byte) *Evidence {
	var e *Evidence
	if len(raw) == 0 || json.Unmarshal(raw, &e) != nil || e == nil {
		return nil
	}
	e.Commits, e.Pushes = nonNil(e.Commits), nonNil(e.Pushes)
	return e
}

// DecodeRepos reads a stored repos column.
func DecodeRepos(raw []byte) []RepoPart {
	var parts []RepoPart
	if len(raw) == 0 || json.Unmarshal(raw, &parts) != nil {
		return []RepoPart{}
	}
	for i := range parts {
		if parts[i].Evidence != nil {
			parts[i].Evidence.Commits, parts[i].Evidence.Pushes = nonNil(parts[i].Evidence.Commits), nonNil(parts[i].Evidence.Pushes)
		}
	}
	return parts
}

// repoOne is one repo against the deadline.
type repoOne struct {
	outcome  string
	ref      *repoRef
	pushedAt *time.Time
	evidence *Evidence
	// gaps is the evidence that could not be fetched, as opposed to there being none.
	gaps []string
}

// repoFound is what the repos of an entry looked like, before deciding late or not.
type repoFound struct {
	refs    []repoRef
	done    []repoOne
	limited bool
}

// repoResult is an entry against the deadline: the repo that decided the outcome, and
// every repo that was looked at.
type repoResult struct {
	repoOne
	repos []RepoPart
	// repoGaps is, per repo (lowercase owner/name), the evidence that could not be
	// fetched.
	repoGaps map[string][]string
}

// First path segments on github.com that are pages, not accounts.
var notAnOwner = map[string]bool{
	"about": true, "apps": true, "collections": true, "enterprise": true, "explore": true, "features": true,
	"login": true, "marketplace": true, "notifications": true, "orgs": true, "pricing": true, "search": true,
	"settings": true, "sponsors": true, "topics": true, "trending": true, "users": true,
}

var (
	ownerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	repoPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	hasScheme    = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)
)

// parseRepoURL is owner/repo from a github.com link, or false. Anything after the
// repo (/tree/main, /issues, a query or hash) and a trailing .git are ignored; a
// profile, an organisation page or any other host is not a repo.
func parseRepoURL(raw string) (repoRef, bool) {
	text := jstext.Trim(raw)
	if text == "" {
		return repoRef{}, false
	}
	if !hasScheme.MatchString(text) {
		text = "https://" + text
	}
	u, err := whatwg.Parse(text)
	if err != nil || (u.Protocol() != "https:" && u.Protocol() != "http:") {
		return repoRef{}, false
	}
	if host := u.Hostname(); host != "github.com" && host != "www.github.com" {
		return repoRef{}, false
	}
	var segments []string
	for s := range strings.SplitSeq(u.Pathname(), "/") {
		if s != "" {
			segments = append(segments, s)
		}
	}
	if len(segments) < 2 {
		return repoRef{}, false
	}
	owner, repo := segments[0], segments[1]
	if len(repo) >= 4 && strings.EqualFold(repo[len(repo)-4:], ".git") {
		repo = repo[:len(repo)-4]
	}
	if !ownerPattern.MatchString(owner) || notAnOwner[strings.ToLower(owner)] {
		return repoRef{}, false
	}
	if !repoPattern.MatchString(repo) || repo == "." || repo == ".." {
		return repoRef{}, false
	}
	return repoRef{owner, repo}, true
}

// reposOfEntry is the distinct repos an entry links to, at most three: the portal
// project's link first, then the repo links among the demo links in order.
func reposOfEntry(githubURL *string, demoLinks []string) []repoRef {
	var found []repoRef
	seen := map[string]bool{}
	for _, link := range append([]string{ptr.Deref(githubURL)}, demoLinks...) {
		ref, ok := parseRepoURL(link)
		if !ok || seen[repoKey(ref)] {
			continue
		}
		seen[repoKey(ref)] = true
		found = append(found, ref)
		if len(found) == maxRepos {
			break
		}
	}
	return found
}

// isLate is later than the deadline plus grace. A push exactly on the line is on
// time.
func isLate(pushedAt, deadline time.Time, graceMinutes int32) bool {
	return pushedAt.After(deadline.Add(time.Duration(graceMinutes) * time.Minute))
}

// ---------------------------------------------------------------------------
// GitHub

// GitHub's JSON is read defensively: a field that is not what it should be reads as
// missing.
func obj(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func text(v any) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

// errRateLimited is GitHub saying to slow down, or the budget for this run spent.
var errRateLimited = errors.New("rate limited")

type githubReply struct {
	status int
	body   any
}

// githubClient is a GitHub REST client for one run. Once the rate limit is hit or the
// last request used it up, every further call fails with errRateLimited without a
// request.
type githubClient struct {
	http      *http.Client
	base      string
	token     string
	exhausted atomic.Bool
}

// githubHTTP times out each call and never follows a redirect to another host:
// the request carries the token, and the API answers a renamed repository from
// its own host.
var githubHTTP = &http.Client{Timeout: requestTimeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}}

func (g *githubClient) get(ctx context.Context, path string) (githubReply, error) {
	if g.exhausted.Load() {
		return githubReply{}, errRateLimited
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.base+path, nil)
	if err != nil {
		return githubReply{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "query-judging-repo-check")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	resp, err := g.http.Do(req)
	if err != nil {
		return githubReply{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	remaining := resp.Header.Get("x-ratelimit-remaining")
	if remaining == "0" {
		g.exhausted.Store(true)
	}

	var body any
	if raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes)); err != nil || json.Unmarshal(raw, &body) != nil {
		body = nil
	}
	// A secondary rate limit is a 403 whose message says so.
	message := ptr.Deref(text(obj(body)["message"]))
	limited := resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden &&
			(remaining == "0" || len(resp.Header.Values("retry-after")) > 0 || strings.Contains(strings.ToLower(message), "rate limit")))
	if limited {
		g.exhausted.Store(true)
		return githubReply{}, errRateLimited
	}
	return githubReply{status: resp.StatusCode, body: body}, nil
}

// truncateUTF16 is s.slice(0, n), but never leaves half of a surrogate pair at the
// end: a lone half cannot be stored in jsonb.
func truncateUTF16(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

// gatherEvidence is the commits and pushes after the deadline. Context only. gaps
// names what could not be fetched, so a failure is not mistaken for there being
// nothing.
func (g *githubClient) gatherEvidence(ctx context.Context, ref repoRef, deadline time.Time) (Evidence, []string) {
	base := "/repos/" + ref.Owner + "/" + ref.Repo
	evidence := Evidence{Commits: []Commit{}, Pushes: []Push{}}
	var gaps []string

	commits, err := g.get(ctx, base+"/commits?since="+url.QueryEscape(isoString(deadline))+"&per_page=20")
	if items, ok := commits.body.([]any); err == nil && commits.status == http.StatusOK && ok {
		for _, item := range items[:min(len(items), evidenceLimit)] {
			c := obj(item)
			commit := obj(c["commit"])
			firstLine, _, _ := strings.Cut(ptr.Deref(text(commit["message"])), "\n")
			evidence.Commits = append(evidence.Commits, Commit{
				SHA: ptr.Deref(text(c["sha"])), Message: truncateUTF16(firstLine, 200), Author: text(obj(commit["author"])["name"]),
				CommittedAt: text(obj(commit["committer"])["date"]), URL: ptr.Deref(text(c["html_url"])),
			})
		}
	} else {
		gaps = append(gaps, "commits")
	}

	events, err := g.get(ctx, base+"/events?per_page=100")
	if items, ok := events.body.([]any); err == nil && events.status == http.StatusOK && ok {
		for _, item := range items {
			e := obj(item)
			at := text(e["created_at"])
			if e["type"] != "PushEvent" || at == nil {
				continue
			}
			if when, err := time.Parse(time.RFC3339Nano, *at); err != nil || !when.After(deadline) {
				continue
			}
			evidence.Pushes = append(evidence.Pushes, Push{At: *at, Ref: text(obj(e["payload"])["ref"]), Pusher: text(obj(e["actor"])["login"])})
			if len(evidence.Pushes) == evidenceLimit {
				break
			}
		}
	} else {
		gaps = append(gaps, "pushes")
	}
	return evidence, gaps
}

// checkRepo is one repo against the deadline. It fails with errRateLimited when
// GitHub says to stop; any other failure to reach it is an error outcome, tried
// again next run. Evidence is gathered for any push after the deadline itself, grace
// or not, so a grace changed while the run is in flight can still be applied to what
// it found.
func (g *githubClient) checkRepo(ctx context.Context, ref repoRef, deadline time.Time, grace int32) (repoOne, error) {
	reply, err := g.get(ctx, "/repos/"+ref.Owner+"/"+ref.Repo)
	if errors.Is(err, errRateLimited) {
		return repoOne{}, err
	}
	if err != nil {
		return repoOne{outcome: OutcomeError, ref: &ref}, nil
	}
	if slices.Contains([]int{401, 403, 404, 410, 451}, reply.status) {
		return repoOne{outcome: OutcomeUnreadable, ref: &ref}, nil
	}
	pushed := obj(reply.body)["pushed_at"]
	if reply.status != http.StatusOK || (pushed != nil && text(pushed) == nil) {
		return repoOne{outcome: OutcomeError, ref: &ref}, nil
	}
	// An empty repo has never been pushed to.
	var pushedAt *time.Time
	if s := ptr.Deref(text(pushed)); s != "" {
		when, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return repoOne{outcome: OutcomeError, ref: &ref}, nil
		}
		pushedAt = new(jstime.Millis(when))
	}
	if pushedAt == nil || !isLate(*pushedAt, deadline, 0) {
		return repoOne{outcome: OutcomeOK, ref: &ref, pushedAt: pushedAt}, nil
	}
	evidence, gaps := g.gatherEvidence(ctx, ref, deadline)
	outcome := OutcomeOK
	if isLate(*pushedAt, deadline, grace) {
		outcome = OutcomeLate
	}
	return repoOne{outcome: outcome, ref: &ref, pushedAt: pushedAt, evidence: &evidence, gaps: gaps}, nil
}

// checkEntry is every repo an entry links to (at most three), one after the other,
// as found. A rate limit part way through ends the entry with what it has.
func (g *githubClient) checkEntry(ctx context.Context, refs []repoRef, deadline time.Time, grace int32) repoFound {
	found := repoFound{refs: refs}
	for _, ref := range refs {
		one, err := g.checkRepo(ctx, ref, deadline, grace)
		if err != nil {
			found.limited = true
			break
		}
		found.done = append(found.done, one)
	}
	return found
}

// ---------------------------------------------------------------------------
// Settling

// settle is what an entry's repos come to against a deadline and grace. Late if any
// of them is, with that repo's evidence; otherwise the worst thing that happened (a
// rate limit or error, then an unreadable repo). Decided here, from the stored push
// times, so the run can apply the grace as it stands when it saves rather than as it
// was when it began.
func settle(found repoFound, deadline time.Time, grace int32) repoResult {
	if len(found.refs) == 0 {
		return repoResult{outcome: OutcomeNoRepo, repos: []RepoPart{}}
	}
	done := make([]repoOne, len(found.done))
	for i, one := range found.done {
		if one.pushedAt != nil && (one.outcome == OutcomeOK || one.outcome == OutcomeLate) {
			one.outcome = OutcomeOK
			if isLate(*one.pushedAt, deadline, grace) {
				one.outcome = OutcomeLate
			}
		}
		done[i] = one
	}
	repos := make([]RepoPart, len(done))
	repoGaps := map[string][]string{}
	for i, one := range done {
		repos[i] = RepoPart{Owner: one.ref.Owner, Repo: one.ref.Repo, Outcome: one.outcome, Evidence: one.evidence}
		if one.pushedAt != nil {
			repos[i].PushedAt = new(isoString(*one.pushedAt))
		}
		if len(one.gaps) > 0 {
			repoGaps[repoKey(*one.ref)] = one.gaps
		}
	}

	byOutcome := func(outcome string) []repoOne {
		return slices.DeleteFunc(slices.Clone(done), func(one repoOne) bool { return one.outcome != outcome })
	}
	// Latest push first; a repo never pushed to counts as the epoch.
	newestFirst := func(ones []repoOne) []repoOne {
		at := func(one repoOne) time.Time {
			if one.pushedAt == nil {
				return time.UnixMilli(0)
			}
			return *one.pushedAt
		}
		slices.SortStableFunc(ones, func(a, b repoOne) int { return at(b).Compare(at(a)) })
		return ones
	}

	// The repo that decides: the latest late one, else (unless the rate limit cut
	// the entry short) an error, else an unreadable repo, else the latest ok one.
	candidates := [][]repoOne{newestFirst(byOutcome(OutcomeLate))}
	if !found.limited {
		candidates = append(candidates, byOutcome(OutcomeError))
	}
	candidates = append(candidates, byOutcome(OutcomeUnreadable), newestFirst(byOutcome(OutcomeOK)))
	var primary *repoOne
	for _, c := range candidates {
		if len(c) > 0 {
			primary = &c[0]
			break
		}
	}
	if primary != nil && (primary.outcome == OutcomeLate || !found.limited) {
		// An ok repo's evidence is kept in its part but is not the entry's.
		one := *primary
		if one.outcome != OutcomeLate {
			one.evidence = nil
		}
		return repoResult{repoOne: one, repos: repos, repoGaps: repoGaps}
	}
	return repoResult{outcome: OutcomeError, ref: &found.refs[0], repos: repos, repoGaps: repoGaps}
}

// checkState is a judging_repo_check row less its ids.
type checkState struct {
	RepoOwner, RepoName *string
	Outcome             string
	PushedAt            *time.Time
	Evidence            *Evidence
	CheckedAt           time.Time
	Decision            string
	DecidedByID         *string
	DecidedAt           *time.Time
	Note                *string
	RemovedEntry        bool
	RemovedDeletedAt    *time.Time
	Repos               []RepoPart
	LastOutcome         *string
}

func stateOf(row dbq.JudgingRepoCheck) checkState {
	return checkState{
		RepoOwner: row.RepoOwner, RepoName: row.RepoName, Outcome: row.Outcome, PushedAt: row.PushedAt,
		Evidence: DecodeEvidence(row.Evidence), CheckedAt: row.CheckedAt, Decision: row.Decision,
		DecidedByID: row.DecidedByID, DecidedAt: row.DecidedAt, Note: row.Note, RemovedEntry: row.RemovedEntry,
		RemovedDeletedAt: row.RemovedDeletedAt, Repos: DecodeRepos(row.Repos), LastOutcome: row.LastOutcome,
	}
}

func (s checkState) params(entryID, hackathonID string) (dbq.IntakeRepoCheckUpsertParams, error) {
	p := dbq.IntakeRepoCheckUpsertParams{
		EntryID: entryID, HackathonID: hackathonID, RepoOwner: s.RepoOwner, RepoName: s.RepoName, Outcome: s.Outcome,
		PushedAt: s.PushedAt, CheckedAt: s.CheckedAt, Decision: s.Decision, DecidedByID: s.DecidedByID,
		DecidedAt: s.DecidedAt, Note: s.Note, RemovedEntry: s.RemovedEntry, RemovedDeletedAt: s.RemovedDeletedAt,
		LastOutcome: s.LastOutcome,
	}
	var err error
	if s.Evidence != nil {
		if p.Evidence, err = json.Marshal(s.Evidence); err != nil {
			return p, err
		}
	}
	p.Repos, err = json.Marshal(nonNil(s.Repos))
	return p, err
}

// keepEvidence is a late repo's evidence with what an earlier check held on to
// wherever this one could not fetch it or came back with nothing.
func keepEvidence(previous []RepoPart, result repoResult) []RepoPart {
	parts := slices.Clone(result.repos)
	for i, part := range parts {
		j := slices.IndexFunc(previous, func(p RepoPart) bool { return p.key() == part.key() })
		if part.Outcome != OutcomeLate || j < 0 || previous[j].Evidence == nil {
			continue
		}
		before := previous[j].Evidence
		now := Evidence{Commits: []Commit{}, Pushes: []Push{}}
		if part.Evidence != nil {
			now = *part.Evidence
		}
		failed := result.repoGaps[part.key()]
		kept := Evidence{Commits: now.Commits, Pushes: now.Pushes}
		if slices.Contains(failed, "commits") || len(now.Commits) == 0 {
			kept.Commits = before.Commits
		}
		if slices.Contains(failed, "pushes") || len(now.Pushes) == 0 {
			kept.Pushes = before.Pushes
		}
		parts[i].Evidence = &kept
	}
	return parts
}

// nextCheck is the row to store after a check, or nil to leave what is there. An
// entry an organiser has decided stays decided unless the repo was pushed to after
// the decision, which reopens it as pending with the new evidence; a check that could
// not look (error, unreadable, no repo) never undoes a decision. A flag not yet
// decided is kept, evidence and all, until a later check finds it late again:
// pushed_at only moves forward, and a repo made private after the push must not wipe
// it. The latest attempt is kept in LastOutcome.
func nextCheck(existing *checkState, result repoResult, checkedAt time.Time) *checkState {
	fresh := checkState{
		Outcome: result.outcome, PushedAt: result.pushedAt, Evidence: result.evidence, Repos: result.repos,
		LastOutcome: &result.outcome, CheckedAt: checkedAt, Decision: DecisionPending,
	}
	if result.ref != nil {
		fresh.RepoOwner, fresh.RepoName = &result.ref.Owner, &result.ref.Repo
	}
	if existing != nil {
		fresh.RemovedEntry, fresh.RemovedDeletedAt = existing.RemovedEntry, existing.RemovedDeletedAt
	}

	if existing != nil && existing.Decision == DecisionPending && existing.Outcome == OutcomeLate {
		if result.outcome == OutcomeLate {
			fresh.Repos = keepEvidence(existing.Repos, result)
			if result.ref != nil {
				if i := slices.IndexFunc(fresh.Repos, func(p RepoPart) bool { return p.key() == repoKey(*result.ref) }); i >= 0 && fresh.Repos[i].Evidence != nil {
					fresh.Evidence = fresh.Repos[i].Evidence
				}
			}
			return &fresh
		}
		kept := *existing
		kept.LastOutcome, kept.CheckedAt = &result.outcome, checkedAt
		return &kept
	}
	if existing == nil || existing.Decision == DecisionPending {
		return &fresh
	}
	if result.outcome == OutcomeLate && result.pushedAt != nil && existing.DecidedAt != nil && result.pushedAt.After(*existing.DecidedAt) {
		return &fresh
	}
	return nil
}
