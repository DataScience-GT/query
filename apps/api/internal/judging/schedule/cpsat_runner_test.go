// ports: packages/api/src/services/judging/schedule/cpsat-runner.test.ts
package schedule

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// The test binary stands in for Python: each test writes a small script that behaves
// like one way cpsat.py can end, and the runner starts this binary on it. The script
// is a list of directives:
//
//	stderr <text>           write a line to the log
//	lines <n>               write n numbered lines to the log
//	answer <status> <code>  print a solution for the problem it was given, with its
//	                        hint as the placements, and exit with code
//	exit <code>
//	stdout <n>              print n bytes to stdout and exit 0
//	env                     write the environment it started with to <script>.env,
//	                        one JSON list of NAME=value
//	hang                    run until killed
//
// Every start is recorded in <script>.runs, one JSON list of arguments per line. A
// test binary is never started as `-I <script> <file>` by anything but the runner.
func TestMain(m *testing.M) {
	if len(os.Args) > 3 && os.Args[1] == "-I" {
		fakeCPSAT(os.Args[2], os.Args[3])
		return
	}
	os.Exit(m.Run())
}

func fakeCPSAT(script, problemFile string) {
	record, _ := json.Marshal(os.Args[1:])
	runs, err := os.OpenFile(script+".runs", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // G304: a test's path.
	if err == nil {
		_, _ = fmt.Fprintf(runs, "%s\n", record)
		_ = runs.Close()
	}
	directives, _ := os.ReadFile(script) //nolint:gosec // G304: a test's path.
	for line := range strings.SplitSeq(string(directives), "\n") {
		word, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch word {
		case "stderr":
			fmt.Fprintln(os.Stderr, rest)
		case "lines":
			n, _ := strconv.Atoi(rest)
			for i := 1; i <= n; i++ {
				fmt.Fprintf(os.Stderr, "line %d\n", i)
			}
		case "answer":
			status, code, _ := strings.Cut(rest, " ")
			var problem struct {
				Fingerprint string           `json:"fingerprint"`
				Hint        []map[string]any `json:"hint"`
			}
			raw, _ := os.ReadFile(problemFile) //nolint:gosec // G304: a test's path.
			_ = json.Unmarshal(raw, &problem)
			placements, reasons := []map[string]any{}, []string{}
			if status == "optimal" {
				placements = problem.Hint
			}
			if status == "infeasible" {
				reasons = []string{"challenge sp1: 3 presentations but only 2 room slots"}
			}
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
				"format": solutionFormat, "version": 1, "fingerprint": problem.Fingerprint,
				"status": status, "relaxed": false, "placements": placements, "reasons": reasons,
			})
			n, _ := strconv.Atoi(code)
			os.Exit(n)
		case "exit":
			n, _ := strconv.Atoi(rest)
			os.Exit(n)
		case "stdout":
			n, _ := strconv.Atoi(rest)
			_, _ = os.Stdout.WriteString(strings.Repeat("x", n))
			os.Exit(0)
		case "env":
			raw, _ := json.Marshal(os.Environ())
			_ = os.WriteFile(script+".env", raw, 0o600) //nolint:gosec // G306: a test's file.
		case "hang":
			time.Sleep(time.Hour)
		}
	}
}

// What the runner asked each fake Python start for.
func startsOf(t *testing.T, script string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(script + ".runs") //nolint:gosec // G304: a test's path.
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	// The fake creates the file and then writes its line, so a read can land
	// in between: only whole lines are starts.
	text := string(raw)
	text = strings.TrimSpace(text[:strings.LastIndexByte(text, '\n')+1])
	if text == "" {
		return nil
	}
	var starts [][]string
	for line := range strings.SplitSeq(text, "\n") {
		var args []string
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatal(err)
		}
		starts = append(starts, args)
	}
	return starts
}

// startedWith is the environment the fake Python started with, by name.
func startedWith(t *testing.T, script string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(script + ".env") //nolint:gosec // G304: a test's path.
	if err != nil {
		t.Fatal(err)
	}
	var entries []string
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, entry := range entries {
		name, value, _ := strings.Cut(entry, "=")
		env[name] = value
	}
	return env
}

// The optimum (see cpsat_test.go), sent as the hint so the fake script can hand it back.
var runnerProblem = CPSATProblem(bridgePlan, "fp-test", bridgePlacements, nil)

func envOf(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

// fakeRunner is a runner on the test binary, running a script of directives. second
// is how long a second of waiting lasts, so a kill after 70 seconds takes 70 times it.
func fakeRunner(t *testing.T, directives string, second time.Duration) (*Runner, string) {
	t.Helper()
	script := filepath.Join(t.TempDir(), "fake.script")
	if err := os.WriteFile(script, []byte(directives), 0o600); err != nil {
		t.Fatal(err)
	}
	python, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(envOf(map[string]string{"JUDGING_CPSAT_PYTHON": python, "JUDGING_CPSAT_SCRIPT": script}))
	if second > 0 {
		r.second = second
	}
	return r, script
}

func TestRunnerAvailable(t *testing.T) {
	t.Parallel()
	t.Run("needs JUDGING_CPSAT_PYTHON", func(t *testing.T) {
		script := filepath.Join(t.TempDir(), "fake.script")
		if err := os.WriteFile(script, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		r := NewRunner(envOf(map[string]string{"JUDGING_CPSAT_SCRIPT": script}))
		if r.Available() {
			t.Fatal("available without a Python")
		}
		run := r.Run(context.Background(), runnerProblem, CPSATSecondsDefault)
		if run.Status != RunFailed || run.Reason != CPSATUnavailable || len(run.Log) != 0 {
			t.Errorf("got %+v", run)
		}
		if len(startsOf(t, script)) != 0 {
			t.Error("it started something")
		}
	})

	t.Run("needs the script", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing.py")
		if NewRunner(envOf(map[string]string{"JUDGING_CPSAT_PYTHON": "python3", "JUDGING_CPSAT_SCRIPT": missing})).Available() {
			t.Fatal("available without a script")
		}
	})

	t.Run("finds cpsat.py in the repo when JUDGING_CPSAT_SCRIPT is unset", func(t *testing.T) {
		if !NewRunner(envOf(map[string]string{"JUDGING_CPSAT_PYTHON": "python3"})).Available() {
			t.Fatal("not found")
		}
	})
}

func TestRunnerRun(t *testing.T) {
	t.Run("passes the problem as a file and returns what the script printed", func(t *testing.T) {
		r, script := fakeRunner(t, "stderr strict: full cross-building breaks\nanswer optimal 0", 0)
		run := r.Run(context.Background(), runnerProblem, CPSATSecondsDefault)
		if run.Status != RunSolved || !slices.Equal(run.Log, []string{"strict: full cross-building breaks"}) {
			t.Fatalf("got %+v", run)
		}

		// The output is read like an upload: fingerprint and rules both checked.
		got, err := ReadCPSATSolution(bridgePlan, "fp-test", run.Solution, nil)
		if err != nil || got.Score != (PlanScore{2, 0, 4, 0, -2}) {
			t.Errorf("read %+v, %v", got, err)
		}

		// cpsat.py takes a path, the same as on an organiser's laptop. The file is gone
		// once the run is over.
		starts := startsOf(t, script)
		if len(starts) != 1 {
			t.Fatalf("%d starts", len(starts))
		}
		file := starts[0][2]
		if filepath.Base(file) != "problem.json" {
			t.Errorf("file %s", file)
		}
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("the problem file is still there: %v", err)
		}
		want := []string{"-I", script, file, "--time-limit", "20", "--workers", strconv.Itoa(min(4, runtime.NumCPU()))}
		if !slices.Equal(starts[0], want) {
			t.Errorf("args %q, want %q", starts[0], want)
		}
	})

	t.Run("gives the script the variables it needs and none of the server's secrets", func(t *testing.T) {
		t.Setenv("DATABASE_URL", "postgres://user:secret@db/query")
		t.Setenv("AUTH_SECRET", "hunter2")
		t.Setenv("HOME", "/home/solver")
		t.Setenv("LANG", "C.UTF-8")
		r, script := fakeRunner(t, "env\nanswer optimal 0", 0)
		if run := r.Run(context.Background(), runnerProblem, CPSATSecondsDefault); run.Status != RunSolved {
			t.Fatalf("got %+v", run)
		}

		env := startedWith(t, script)
		for name := range env {
			if !slices.Contains([]string{"PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "LD_LIBRARY_PATH"}, name) {
				t.Errorf("the script was given %s", name)
			}
		}
		if env["HOME"] != "/home/solver" || env["LANG"] != "C.UTF-8" || env["PATH"] == "" {
			t.Errorf("the script's HOME, LANG and PATH are %q, %q, %q", env["HOME"], env["LANG"], env["PATH"])
		}
	})

	t.Run("gives the script no environment at all when none of the variables it may have is set", func(t *testing.T) {
		t.Setenv("DATABASE_URL", "postgres://user:secret@db/query")
		for _, name := range []string{"PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "LD_LIBRARY_PATH"} {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
		r, script := fakeRunner(t, "env\nanswer optimal 0", 0)
		if run := r.Run(context.Background(), runnerProblem, CPSATSecondsDefault); run.Status != RunSolved {
			t.Fatalf("got %+v", run)
		}

		if env := startedWith(t, script); len(env) != 0 {
			t.Errorf("the script was given %d variables", len(env))
		}
	})

	t.Run("fails a script that prints more than 16 MB", func(t *testing.T) {
		r, _ := fakeRunner(t, "stdout "+strconv.Itoa(17<<20), 0)
		run := r.Run(context.Background(), runnerProblem, CPSATSecondsDefault)
		if run.Status != RunFailed || run.Solution != "" || !strings.Contains(run.Reason, "more than 16 MB") {
			t.Errorf("got status %q, %d bytes, reason %q", run.Status, len(run.Solution), run.Reason)
		}
	})

	t.Run("keeps the time limit between 5 and 60 seconds", func(t *testing.T) {
		r, script := fakeRunner(t, "answer optimal 0", 0)
		r.Run(context.Background(), runnerProblem, 1)
		r.Run(context.Background(), runnerProblem, 600)
		var limits []string
		for _, args := range startsOf(t, script) {
			limits = append(limits, args[4])
		}
		if !slices.Equal(limits, []string{"5", "60"}) {
			t.Errorf("limits %q", limits)
		}
	})

	t.Run("passes on a proof of infeasibility and a timeout, with the file", func(t *testing.T) {
		r, _ := fakeRunner(t, "answer infeasible 2", 0)
		infeasible := r.Run(context.Background(), runnerProblem, CPSATSecondsDefault)
		if infeasible.Status != RunInfeasible {
			t.Fatalf("got %+v", infeasible)
		}
		if _, err := ReadCPSATSolution(bridgePlan, "fp-test", infeasible.Solution, nil); err == nil || !strings.Contains(err.Error(), "3 presentations but only 2 room slots") {
			t.Errorf("read %v", err)
		}

		r, _ = fakeRunner(t, "answer unknown 3", 0)
		if run := r.Run(context.Background(), runnerProblem, CPSATSecondsDefault); run.Status != RunTimedOut {
			t.Errorf("got %+v", run)
		}
	})

	t.Run("fails with the end of the log when the script does", func(t *testing.T) {
		r, _ := fakeRunner(t, "lines 30\nexit 1", 0)
		run := r.Run(context.Background(), runnerProblem, CPSATSecondsDefault)
		if run.Status != RunFailed || len(run.Log) != 20 || run.Log[0] != "line 11" ||
			!strings.Contains(run.Reason, "exit code 1") || !strings.Contains(run.Reason, "line 30") {
			t.Fatalf("got %+v", run)
		}
	})

	t.Run("fails when Python cannot start", func(t *testing.T) {
		r, _ := fakeRunner(t, "", 0)
		r.python = filepath.Join(t.TempDir(), "no-such-python")
		if run := r.Run(context.Background(), runnerProblem, CPSATSecondsDefault); run.Status != RunFailed || !strings.Contains(run.Reason, "could not start") {
			t.Fatalf("got %+v", run)
		}
	})

	t.Run("kills a run that outlives its time limit", func(t *testing.T) {
		// 5 seconds for each of two attempts, plus 60 to start and build; one more
		// attempt when the script also assigns judges; one only when the schedule is
		// given and only judges are assigned.
		judged := CPSATProblem(bridgePlan, "fp-test", nil, bridgeJudges[:1])
		onlyJudges := CPSATAssignmentProblem(bridgePlan, bridgePlacements[:1], bridgeJudges[:1], nil)
		for _, c := range []struct {
			name    string
			problem Runnable
			after   int
		}{{"plain", runnerProblem, 70}, {"judged", judged, 75}, {"only judges", onlyJudges, 65}} {
			t.Run(c.name, func(t *testing.T) {
				if got := killAfterOf(5, c.problem); got != c.after {
					t.Fatalf("kill after %d, want %d", got, c.after)
				}
				r, _ := fakeRunner(t, "hang", 5*time.Millisecond)
				run := r.Run(context.Background(), c.problem, 5)
				if run.Status != RunFailed || !strings.Contains(run.Reason, fmt.Sprintf("after %d seconds", c.after)) {
					t.Fatalf("got %+v", run)
				}
			})
		}
	})

	t.Run("kills a run when its context is done, and removes the problem file", func(t *testing.T) {
		// Would run for the full 70 seconds if nothing stopped it.
		r, script := fakeRunner(t, "stderr loading\nhang", 0)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan Run, 1)
		go func() { done <- r.Run(ctx, runnerProblem, 5) }()
		for len(startsOf(t, script)) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		file := startsOf(t, script)[0][2]
		if _, err := os.Stat(file); err != nil {
			t.Fatalf("the problem file is not there: %v", err)
		}

		started := time.Now()
		cancel()
		select {
		case run := <-done:
			if time.Since(started) > 5*time.Second {
				t.Error("it took too long to stop")
			}
			if run.Status != RunFailed || !strings.Contains(run.Reason, "cancelled") {
				t.Errorf("got %+v", run)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the run did not stop")
		}
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("the problem file is still there: %v", err)
		}
	})

	t.Run("does not start when its context is already done", func(t *testing.T) {
		r, script := fakeRunner(t, "answer optimal 0", 0)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if run := r.Run(ctx, runnerProblem, CPSATSecondsDefault); run.Status != RunFailed || !strings.Contains(run.Reason, "cancelled") {
			t.Errorf("got %+v", run)
		}
		if len(startsOf(t, script)) != 0 {
			t.Error("it started something")
		}
	})

	t.Run("ignores a context that is done after the run has ended", func(t *testing.T) {
		r, _ := fakeRunner(t, "answer optimal 0", 0)
		ctx, cancel := context.WithCancel(context.Background())
		if run := r.Run(ctx, runnerProblem, CPSATSecondsDefault); run.Status != RunSolved {
			t.Errorf("got %+v", run)
		}
		cancel()
	})
}

// call is a request a fake server got.
type call struct {
	method, url string
	header      http.Header
	body        string
}

// service is a fake CP-SAT service and metadata server. The metadata server gives
// the token "id-token"; answer decides what the service says.
type service struct {
	runner   *Runner
	mu       sync.Mutex
	metadata []call
	posts    []call
	origin   string
}

func (s *service) posted() []call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.posts)
}

func fakeService(t *testing.T, secure bool, answer http.HandlerFunc) *service {
	t.Helper()
	s := &service{}
	record := func(r *http.Request) call {
		body, _ := io.ReadAll(r.Body)
		return call{method: r.Method, url: r.URL.String(), header: r.Header.Clone(), body: string(body)}
	}
	metadata := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.metadata = append(s.metadata, record(r))
		s.mu.Unlock()
		_, _ = io.WriteString(w, "id-token\n")
	}))
	t.Cleanup(metadata.Close)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.posts = append(s.posts, record(r))
		s.mu.Unlock()
		answer(w, r)
	})
	var server *httptest.Server
	if secure {
		server = httptest.NewTLSServer(handler)
	} else {
		server = httptest.NewServer(handler)
	}
	t.Cleanup(server.Close)
	s.origin = server.URL
	s.runner = NewRunner(envOf(map[string]string{"JUDGING_CPSAT_URL": server.URL}))
	s.runner.client = server.Client()
	s.runner.metadata = metadata.URL + "/identity"
	return s
}

// hangingService never answers while the test runs. Its handler does not wait
// on r.Context(): that can end before the client gives up, and the handler
// returning then writes an empty 200 that the runner reads as a bad answer.
// The release is registered after fakeService, so it runs before the server's
// Close, which waits for the handler.
func hangingService(t *testing.T) *service {
	t.Helper()
	release := make(chan struct{})
	s := fakeService(t, true, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) })
	return s
}

func ended(exitCode int, stdout, stderr string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"exitCode": exitCode, "stdout": stdout, "stderr": stderr})
	}
}

var printed = text(map[string]any{
	"format": solutionFormat, "version": 1, "fingerprint": "fp-test", "status": "optimal", "relaxed": false,
	"placements": placementMaps(bridgePlacements), "reasons": []string{},
})

func TestRunnerOnTheService(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("is available with only the URL, and ignores one it cannot use", func(t *testing.T) {
		if !NewRunner(envOf(map[string]string{"JUDGING_CPSAT_URL": "https://cpsat-abc123-uk.a.run.app"})).Available() {
			t.Error("https service")
		}
		for _, unusable := range []string{"not a url", "http://cpsat.example.com", "ftp://localhost", ""} {
			if NewRunner(envOf(map[string]string{"JUDGING_CPSAT_URL": unusable})).Available() {
				t.Errorf("%q is available", unusable)
			}
		}
		if !NewRunner(envOf(map[string]string{"JUDGING_CPSAT_URL": "http://127.0.0.1:8080"})).Available() {
			t.Error("local service")
		}
	})

	t.Run("signs in with an identity token for the service and posts the problem", func(t *testing.T) {
		s := fakeService(t, true, ended(0, printed, "strict: full cross-building breaks\n"))
		run := s.runner.Run(ctx, runnerProblem, CPSATSecondsDefault)
		if run.Status != RunSolved || run.Solution != printed || !slices.Equal(run.Log, []string{"strict: full cross-building breaks"}) {
			t.Fatalf("got %+v", run)
		}
		if len(s.metadata) != 1 {
			t.Fatalf("%d token requests", len(s.metadata))
		}
		token := s.metadata[0]
		if got, want := token.url, "/identity?audience="+url.QueryEscape(s.origin); got != want {
			t.Errorf("token url %s, want %s", got, want)
		}
		if token.header.Get("Metadata-Flavor") != "Google" {
			t.Errorf("headers %v", token.header)
		}
		post := s.posted()[0]
		body, _ := ProblemJSON(runnerProblem, false)
		if post.method != http.MethodPost || post.url != "/solve?seconds=20" || post.body != string(body) ||
			post.header.Get("Authorization") != "Bearer id-token" || post.header.Get("Content-Type") != "application/json" {
			t.Errorf("post %+v", post)
		}
		// The answer is read like an upload.
		if got, err := ReadCPSATSolution(bridgePlan, "fp-test", run.Solution, nil); err != nil || got.Score != (PlanScore{2, 0, 4, 0, -2}) {
			t.Errorf("read %+v, %v", got, err)
		}
	})

	t.Run("uses the service rather than a Python on this server when both are set", func(t *testing.T) {
		s := fakeService(t, true, ended(0, printed, ""))
		script := filepath.Join(t.TempDir(), "fake.script")
		python, _ := os.Executable()
		_ = os.WriteFile(script, []byte("answer optimal 0"), 0o600)
		s.runner.python, s.runner.script = python, script
		if run := s.runner.Run(ctx, runnerProblem, CPSATSecondsDefault); run.Status != RunSolved {
			t.Errorf("got %+v", run)
		}
		if len(startsOf(t, script)) != 0 || len(s.posted()) != 1 {
			t.Error("it ran the script")
		}
	})

	t.Run("keeps the time limit between 5 and 60 seconds", func(t *testing.T) {
		s := fakeService(t, true, ended(0, printed, ""))
		s.runner.Run(ctx, runnerProblem, 1)
		s.runner.Run(ctx, runnerProblem, 600)
		var urls []string
		for _, p := range s.posted() {
			urls = append(urls, p.url)
		}
		if !slices.Equal(urls, []string{"/solve?seconds=5", "/solve?seconds=60"}) {
			t.Errorf("urls %q", urls)
		}
	})

	t.Run("reads each way the script ended as a local run is read", func(t *testing.T) {
		run := func(answer http.HandlerFunc) Run {
			return fakeService(t, true, answer).runner.Run(ctx, runnerProblem, CPSATSecondsDefault)
		}
		if got := run(ended(2, `{"status":"infeasible"}`, "")); got.Status != RunInfeasible {
			t.Errorf("exit 2: %+v", got)
		}
		if got := run(ended(3, "{}", "")); got.Status != RunTimedOut {
			t.Errorf("exit 3: %+v", got)
		}
		failed := run(ended(1, "", "cannot read stdin: bad input\n"))
		if failed.Status != RunFailed || !slices.Equal(failed.Log, []string{"cannot read stdin: bad input"}) ||
			failed.Reason != "CP-SAT stopped with exit code 1.\ncannot read stdin: bad input" {
			t.Errorf("exit 1: %+v", failed)
		}
	})

	t.Run("says what went wrong when the service does not answer with a run", func(t *testing.T) {
		reason := func(t *testing.T, answer http.HandlerFunc) string {
			t.Helper()
			run := fakeService(t, true, answer).runner.Run(ctx, runnerProblem, CPSATSecondsDefault)
			if run.Status != RunFailed {
				t.Fatalf("should have failed: %+v", run)
			}
			return run.Reason
		}
		status := func(code int, body string) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(code)
				_, _ = io.WriteString(w, body)
			}
		}
		if got := reason(t, status(403, `{"error":"forbidden"}`)); !strings.Contains(got, "roles/run.invoker") {
			t.Errorf("403: %s", got)
		}
		if got, want := reason(t, status(413, `{"error":"The problem is over 8388608 bytes."}`)), "The CP-SAT service answered HTTP 413: The problem is over 8388608 bytes."; got != want {
			t.Errorf("413: %s", got)
		}
		if got, want := reason(t, status(502, "<html>Bad gateway</html>")), "The CP-SAT service answered HTTP 502."; got != want {
			t.Errorf("502: %s", got)
		}
		if got := reason(t, status(200, `{"unexpected":true}`)); !strings.Contains(got, "cannot read") {
			t.Errorf("unexpected: %s", got)
		}
		hangUp := func(w http.ResponseWriter, _ *http.Request) {
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close()
		}
		if got := reason(t, hangUp); !strings.HasPrefix(got, "The CP-SAT service could not be reached: ") {
			t.Errorf("hang up: %s", got)
		}
	})

	t.Run("fails when the service answers with more than 16 MB", func(t *testing.T) {
		run := fakeService(t, true, ended(0, strings.Repeat("x", 17<<20), "")).runner.Run(ctx, runnerProblem, CPSATSecondsDefault)
		if run.Status != RunFailed || run.Solution != "" || !strings.Contains(run.Reason, "more than 16 MB") {
			t.Errorf("got status %q, %d bytes, reason %q", run.Status, len(run.Solution), run.Reason)
		}
	})

	t.Run("reads at most 64 KB of a metadata answer", func(t *testing.T) {
		s := fakeService(t, true, ended(0, printed, ""))
		metadata := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, strings.Repeat("a", 1<<20))
		}))
		t.Cleanup(metadata.Close)
		s.runner.metadata = metadata.URL

		s.runner.Run(ctx, runnerProblem, CPSATSecondsDefault)

		if posts := s.posted(); len(posts) != 1 || len(posts[0].header.Get("Authorization")) > 64<<10+len("Bearer ") {
			t.Errorf("posts %d, token of %d bytes", len(posts), len(s.posted()[0].header.Get("Authorization")))
		}
	})

	t.Run("fails clearly when there is no metadata server to sign in with", func(t *testing.T) {
		s := fakeService(t, true, ended(0, printed, ""))
		s.runner.metadata = "http://127.0.0.1:1/identity"
		run := s.runner.Run(ctx, runnerProblem, CPSATSecondsDefault)
		if run.Status != RunFailed || !strings.Contains(run.Reason, "identity token") {
			t.Errorf("got %+v", run)
		}
		// It never got as far as the service.
		if len(s.posted()) != 0 {
			t.Error("it posted")
		}
	})

	t.Run("posts to a local service without signing in", func(t *testing.T) {
		s := fakeService(t, false, ended(0, printed, ""))
		if run := s.runner.Run(ctx, runnerProblem, CPSATSecondsDefault); run.Status != RunSolved {
			t.Fatalf("got %+v", run)
		}
		posts := s.posted()
		if len(posts) != 1 || len(s.metadata) != 0 || posts[0].url != "/solve?seconds=20" || posts[0].header.Get("Authorization") != "" ||
			posts[0].header.Get("Content-Type") != "application/json" {
			t.Errorf("posts %+v, token requests %d", posts, len(s.metadata))
		}
	})

	t.Run("waits as long as a local run may last, plus 30 seconds for the service to start", func(t *testing.T) {
		// Two attempts and 60 seconds to start, then the 30; one more attempt when it
		// also assigns judges.
		if got := killAfterOf(5, runnerProblem) + remoteExtraSeconds; got != 100 {
			t.Errorf("wait %d", got)
		}
		judged := CPSATProblem(bridgePlan, "fp-test", nil, bridgeJudges[:1])
		if got := killAfterOf(5, judged) + remoteExtraSeconds; got != 105 {
			t.Errorf("wait %d", got)
		}
		s := hangingService(t)
		s.runner.second = 2 * time.Millisecond
		run := s.runner.Run(ctx, runnerProblem, 5)
		if run.Status != RunFailed || !strings.Contains(run.Reason, "after 100 seconds") {
			t.Errorf("got %+v", run)
		}
	})

	t.Run("stops waiting when its context is done, and not before it starts when it already is", func(t *testing.T) {
		s := hangingService(t)
		cancelled := "CP-SAT was cancelled before it finished."
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan Run, 1)
		go func() { done <- s.runner.Run(ctx, runnerProblem, CPSATSecondsDefault) }()
		for len(s.posted()) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
		if run := <-done; run.Status != RunFailed || run.Reason != cancelled {
			t.Errorf("got %+v", run)
		}
		if run := s.runner.Run(ctx, runnerProblem, CPSATSecondsDefault); run.Status != RunFailed || run.Reason != cancelled {
			t.Errorf("got %+v", run)
		}
		if len(s.posted()) != 1 {
			t.Errorf("%d posts", len(s.posted()))
		}
	})
}

// exampleProblem is the problem the CP-SAT script ships with, as the plan it
// describes.
func exampleProblem(t *testing.T) (Problem, PlanInputs) {
	t.Helper()
	script := findScript()
	if script == "" {
		t.Skip("cpsat.py is not in this checkout")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(script), "example-problem.json"))
	if err != nil {
		t.Fatal(err)
	}
	var example Problem
	if err := json.Unmarshal(raw, &example); err != nil {
		t.Fatal(err)
	}
	in := PlanInputs{Slots: example.SlotCount, SameGap: example.SameGap, CrossGap: example.CrossGap}
	for _, r := range example.Rooms {
		in.Rooms = append(in.Rooms, PlanRoom{ID: r.ID, ChallengeID: r.ChallengeID, BuildingID: r.BuildingID})
	}
	for _, task := range example.Tasks {
		in.Tasks = append(in.Tasks, PlanTask(task))
	}
	return example, in
}

// The real thing, when a Python with OR-Tools is at hand:
//
//	JUDGING_CPSAT_PYTHON=/path/to/python go test ./internal/judging/schedule -run RealCPSAT
//
// JUDGING_CPSAT_URL=http://127.0.0.1:8080 runs the example on a running server.py
// instead (python -I apps/cpsat/server.py, PORT=8080).
func realRunner(t *testing.T) *Runner {
	t.Helper()
	r := NewRunner(os.Getenv)
	if !r.Available() {
		t.Skip("JUDGING_CPSAT_PYTHON or JUDGING_CPSAT_URL is not set")
	}
	return r
}

func TestRealCPSATSolvesTheBundledExample(t *testing.T) {
	t.Parallel()
	r := realRunner(t)
	example, in := exampleProblem(t)
	run := r.Run(context.Background(), example, 5)
	if run.Status != RunSolved {
		t.Fatalf("got %+v", run)
	}
	if _, err := ReadCPSATSolution(in, example.Fingerprint, run.Solution, nil); err != nil {
		t.Fatal(err)
	}
}

func TestRealCPSATAssignsJudgesToTheBundledExample(t *testing.T) {
	t.Parallel()
	r := realRunner(t)
	example, in := exampleProblem(t)
	fingerprint := example.Fingerprint
	var challengeIDs []string
	for _, task := range in.Tasks {
		if !slices.Contains(challengeIDs, task.ChallengeID) {
			challengeIDs = append(challengeIDs, task.ChallengeID)
		}
	}
	var judges []JudgeInput
	for n := range 8 {
		judges = append(judges, JudgeInput{ID: fmt.Sprintf("judge-%d", n), Kind: judging.KindMember, ChallengeIDs: challengeIDs})
	}

	run := r.Run(context.Background(), CPSATProblem(in, fingerprint, nil, judges), 5)
	if run.Status != RunSolved {
		t.Fatalf("got %+v", run)
	}
	read, err := ReadCPSATSolution(in, fingerprint, run.Solution, judges)
	if err != nil || read.Judging.Source != SourceCPSAT {
		t.Fatalf("got %+v, %v", read.Judging, err)
	}

	// Then the same schedule again, only the judges: one assignment is kept.
	keep := read.Judging.Assignments[:1]
	again := r.Run(context.Background(), CPSATAssignmentProblem(in, read.Placements, judges, keep), 5)
	if again.Status != RunSolved {
		t.Fatalf("got %+v", again)
	}
	assigned, err := ReadCPSATAssignments(in, read.Placements, judges, keep, again.Solution)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(assigned.Assignments, keep[0]) || len(assigned.Assignments) != len(read.Placements) {
		t.Errorf("got %d assignments for %d placements", len(assigned.Assignments), len(read.Placements))
	}
}

func TestOriginOf(t *testing.T) {
	t.Parallel()
	// is what URL.origin is: the scheme and host, without a default port or a path
	for in, want := range map[string]string{
		"https://cpsat-abc123-uk.a.run.app":       "https://cpsat-abc123-uk.a.run.app",
		"https://CPSAT.example.com:443/solve?x=1": "https://cpsat.example.com",
		"http://127.0.0.1:8080/":                  "http://127.0.0.1:8080",
		"http://localhost:80":                     "http://localhost",
		"https://[::1]:8443":                      "https://[::1]:8443",
	} {
		u, err := url.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := originOf(u); got != want {
			t.Errorf("origin of %s is %s, want %s", in, got, want)
		}
	}
}
