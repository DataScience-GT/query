package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
)

// Runs the CP-SAT script for the organiser, so they do not have to download the
// problem and run it on a laptop. It is the same script fed the same problem file,
// and what it prints is read exactly like an upload (ReadCPSATSolution, or
// ReadCPSATAssignments when only the judges are assigned): this file only starts
// the process and reports how it ended, it never decides whether a schedule is good.
//
//	JUDGING_CPSAT_URL     a CP-SAT service to post the problem to, for hosts with
//	                      no Python of their own: production runs server.py as a
//	                      private Cloud Run service. It wins over JUDGING_CPSAT_PYTHON
//	                      when both are set.
//	JUDGING_CPSAT_PYTHON  the Python to run it with: a command ("python3") or a
//	                      path. Unset means CP-SAT is unavailable here, unless
//	                      JUDGING_CPSAT_URL is set. Local use only.
//	JUDGING_CPSAT_SCRIPT  where cpsat.py is. By default, the first copy found
//	                      walking up from the working directory. Local use only.

const metadataIdentity = "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/identity"

// scriptsInRepo is where cpsat.py lives, before and after the TypeScript backend
// goes.
var scriptsInRepo = []string{
	"packages/api/scripts/judging-schedule/cpsat.py",
	"sites/cpsat/cpsat.py",
}

// solverEnvNames are the variables the script gets from this server's environment:
// where to find programs, a home and temp directory, the locale for its output, and
// the library path a Python outside the system's may need. The rest (DATABASE_URL,
// AUTH_SECRET and the like) stays here, since the script has no use for them.
var solverEnvNames = []string{"PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "LD_LIBRARY_PATH"}

// solverEnv is solverEnvNames as they are set. It is never nil: a nil Env means the
// whole environment to exec.
func solverEnv() []string {
	env := []string{}
	for _, name := range solverEnvNames {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// CPSATUnavailable is what a run says on a server that cannot run CP-SAT.
const CPSATUnavailable = "CP-SAT is not installed on this server. Download the problem and run the script instead."

// CPSAT's time limit for each attempt (strict, then relaxed), in seconds.
const (
	CPSATSecondsMin     = 5
	CPSATSecondsMax     = 60
	CPSATSecondsDefault = 20
)

const (
	// remoteExtraSeconds is what the portal waits for the service on top of a local
	// run, for a cold start and the network.
	remoteExtraSeconds = 30
	// startupSeconds is what a run gets on top of its time limits to start Python
	// and build the model.
	startupSeconds = 60
	// logLines is the lines of the script's log kept for error messages.
	logLines = 20
	// logBytes is the end of the script's log that is ever kept.
	logBytes = 16_384
	// maxSolverBytes is the most the script may print, or the service answer with. A
	// solution is well under 1 MB; the problem the service takes is capped at 8 MB.
	maxSolverBytes = 16 << 20
	// maxTokenBytes is the most of an identity token that is read. A real one is
	// about 1 KB.
	maxTokenBytes = 64 << 10
)

// How a run ended. A run prints a solution file in the first three.
const (
	RunSolved     = "solved"     // cpsat.py exited 0: a schedule
	RunInfeasible = "infeasible" // exit 2: proof that none exists
	RunTimedOut   = "timedOut"   // exit 3: out of time before finding one
	RunFailed     = "failed"
)

// Run is how one CP-SAT run ended.
type Run struct {
	Status string
	// Solution is what the script printed, for the three exits that print one. It is
	// untrusted: read it with ReadCPSATSolution.
	Solution string
	// Reason is why a failed run failed.
	Reason string
	// Log is the end of the script's log (stderr).
	Log []string
}

// Runner runs cpsat.py on a problem: on the CP-SAT service when there is one, here
// otherwise.
type Runner struct {
	service        *url.URL
	python, script string
	client         *http.Client
	metadata       string
	// second is how long a second of waiting lasts. A test makes it short.
	second time.Duration
}

// NewRunner reads JUDGING_CPSAT_URL, JUDGING_CPSAT_PYTHON and JUDGING_CPSAT_SCRIPT
// through getenv. A URL that is not https, or http on this machine (where there is
// no Cloud Run to sign in to), is ignored. A Python with no script is unavailable.
func NewRunner(getenv func(string) string) *Runner {
	r := &Runner{client: &http.Client{}, metadata: metadataIdentity, second: time.Second}
	if u, err := url.Parse(strings.TrimSpace(getenv("JUDGING_CPSAT_URL"))); err == nil {
		here := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
		if u.Host != "" && (u.Scheme == "https" || (u.Scheme == "http" && here)) {
			r.service = u
		}
	}
	python := strings.TrimSpace(getenv("JUDGING_CPSAT_PYTHON"))
	if python == "" {
		return r
	}
	script := strings.TrimSpace(getenv("JUDGING_CPSAT_SCRIPT"))
	if script != "" {
		script, _ = filepath.Abs(script)
	} else {
		script = findScript()
	}
	if script != "" && fileExists(script) {
		r.python, r.script = python, script
	}
	return r
}

// findScript is the first cpsat.py in the repo found walking up from the working
// directory, or "".
func findScript() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		for _, candidate := range scriptsInRepo {
			if path := filepath.Join(dir, candidate); fileExists(path) {
				return path
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Available says whether this server can run CP-SAT: itself, or through the service.
func (r *Runner) Available() bool { return r.service != nil || r.python != "" }

// killAfterOf is how long a run may last before it is stopped: its time limits, and
// 60 to start and build.
func killAfterOf(seconds int, problem Runnable) int {
	return seconds*problem.Attempts() + startupSeconds
}

// lastLines is the last lines of a script's log, for error messages.
func lastLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if jstext.Trim(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines[max(0, len(lines)-logLines):]
}

// statusOfExit is how cpsat.py exited: 0 a schedule, 2 proof that none exists, 3 out
// of time. 1 is bad input or a broken install; anything else is a crash.
func statusOfExit(code int) string {
	switch code {
	case 0:
		return RunSolved
	case 2:
		return RunInfeasible
	case 3:
		return RunTimedOut
	}
	return ""
}

func stoppedWith(how string, lines []string) string {
	if len(lines) == 0 {
		return fmt.Sprintf("CP-SAT stopped with %s.", how)
	}
	return fmt.Sprintf("CP-SAT stopped with %s.\n%s", how, strings.Join(lines, "\n"))
}

func cancelled(log []string) Run {
	return Run{Status: RunFailed, Reason: "CP-SAT was cancelled before it finished.", Log: log}
}

func failed(reason string, log []string) Run {
	return Run{Status: RunFailed, Reason: reason, Log: log}
}

// Run runs cpsat.py on problem (a Problem or an AssignmentProblem) and waits for it.
// Either way the solution comes back as the script printed it, with how it exited.
// CP-SAT stops itself at its time limit (seconds, held between 5 and 60 for each
// attempt); the run is stopped if it is still going well past that, or as soon as
// ctx is done (the request that asked for it went away).
func (r *Runner) Run(ctx context.Context, problem Runnable, seconds int) Run {
	if !r.Available() {
		return failed(CPSATUnavailable, nil)
	}
	if ctx.Err() != nil {
		return cancelled(nil)
	}
	seconds = min(CPSATSecondsMax, max(CPSATSecondsMin, seconds))
	if r.service != nil {
		return r.runRemote(ctx, problem, seconds)
	}
	return r.runLocal(ctx, problem, seconds)
}

// originOf is what URL.origin is in a browser: the scheme and host, without a
// default port.
func originOf(u *url.URL) string {
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if defaultPort := map[string]string{"https": "443", "http": "80"}[u.Scheme]; port != "" && port != defaultPort {
		host = net.JoinHostPort(strings.Trim(host, "[]"), port)
	}
	return u.Scheme + "://" + host
}

// What the service sends back: how cpsat.py exited, what it printed, the end of its log.
type serviceAnswer struct {
	ExitCode *float64 `json:"exitCode"`
	Stdout   *string  `json:"stdout"`
	Stderr   *string  `json:"stderr"`
}

// runRemote posts problem to the CP-SAT service (server.py on Cloud Run), which runs
// cpsat.py with the same time limit, and reads the answer as a local run is read. The
// service is private: this server's service account signs in with an identity token
// for the service's address from the metadata server. A local address has no Cloud
// Run in front of it, so it gets none.
func (r *Runner) runRemote(ctx context.Context, problem Runnable, seconds int) Run {
	waitSeconds := killAfterOf(seconds, problem) + remoteExtraSeconds
	stop, cancel := context.WithTimeout(ctx, time.Duration(waitSeconds)*r.second)
	defer cancel()
	origin := originOf(r.service)

	// stopped is how a failed request ended: its caller went away, it ran out of
	// time, or the service could not be reached.
	stopped := func(err error) Run {
		switch {
		case ctx.Err() != nil:
			return cancelled(nil)
		case stop.Err() != nil:
			return failed(fmt.Sprintf("CP-SAT was still running after %d seconds, so this server stopped waiting. Download the problem and run the script instead.", waitSeconds), nil)
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return failed("The CP-SAT service could not be reached: "+err.Error(), nil)
	}

	body, err := ProblemJSON(problem, false)
	if err != nil {
		return failed("The CP-SAT problem could not be written: "+err.Error(), nil)
	}
	header := http.Header{"Content-Type": {"application/json"}}
	if r.service.Scheme == "https" {
		token, err := r.identityToken(stop, origin)
		if err != nil {
			if ctx.Err() != nil || stop.Err() != nil {
				return stopped(err)
			}
			return failed("This server could not get an identity token for the CP-SAT service from the Google metadata server.", nil)
		}
		header.Set("Authorization", "Bearer "+token)
	}

	request, err := http.NewRequestWithContext(stop, http.MethodPost, fmt.Sprintf("%s/solve?seconds=%d", origin, seconds), bytes.NewReader(body))
	if err != nil {
		return stopped(err)
	}
	request.Header = header
	response, err := r.client.Do(request)
	if err != nil {
		return stopped(err)
	}
	defer func() { _ = response.Body.Close() }()
	text, err := io.ReadAll(io.LimitReader(response.Body, maxSolverBytes+1))
	if err != nil {
		return stopped(err)
	}
	if len(text) > maxSolverBytes {
		return failed(tooMuch("The CP-SAT service answered with"), nil)
	}

	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return failed(fmt.Sprintf("The CP-SAT service refused this server (HTTP %d). Its service account needs roles/run.invoker on the service.", response.StatusCode), nil)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		var sent struct {
			Error *string `json:"error"`
		}
		detail := "."
		if json.Unmarshal(text, &sent) == nil && sent.Error != nil {
			detail = ": " + *sent.Error
		}
		return failed(fmt.Sprintf("The CP-SAT service answered HTTP %d%s", response.StatusCode, detail), nil)
	}
	var answer serviceAnswer
	if json.Unmarshal(text, &answer) != nil || answer.ExitCode == nil || *answer.ExitCode != math.Trunc(*answer.ExitCode) || answer.Stdout == nil || answer.Stderr == nil {
		return failed("The CP-SAT service sent an answer this server cannot read.", nil)
	}

	log := lastLines(*answer.Stderr)
	code := int(*answer.ExitCode)
	if status := statusOfExit(code); status != "" {
		return Run{Status: status, Solution: *answer.Stdout, Log: log}
	}
	return failed(stoppedWith(fmt.Sprintf("exit code %d", code), log), log)
}

// identityToken is an identity token for the service at origin, from the metadata
// server.
func (r *Runner) identityToken(ctx context.Context, origin string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, r.metadata+"?audience="+url.QueryEscape(origin), nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Metadata-Flavor", "Google")
	response, err := r.client.Do(request)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return "", fmt.Errorf("the metadata server answered HTTP %d", response.StatusCode)
	}
	token, err := io.ReadAll(io.LimitReader(response.Body, maxTokenBytes))
	return jstext.Trim(string(token)), err
}

// tail keeps the end of what is written to it.
type tail struct{ buf []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - logBytes; over > 0 {
		t.buf = t.buf[over:]
	}
	return len(p), nil
}

// capped keeps what is written to it up to maxSolverBytes and refuses the rest, which
// ends the copy from the script's pipe: its next write breaks the pipe.
type capped struct {
	buf  bytes.Buffer
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > maxSolverBytes {
		c.over = true
		return 0, errors.New("too much output")
	}
	return c.buf.Write(p)
}

func tooMuch(who string) string {
	return fmt.Sprintf("%s more than %d MB, so this server stopped reading it.", who, maxSolverBytes>>20)
}

// signalNames are what a JavaScript process reports for the signals a crash gives.
var signalNames = map[syscall.Signal]string{
	syscall.SIGHUP: "SIGHUP", syscall.SIGINT: "SIGINT", syscall.SIGQUIT: "SIGQUIT", syscall.SIGABRT: "SIGABRT",
	syscall.SIGBUS: "SIGBUS", syscall.SIGFPE: "SIGFPE", syscall.SIGKILL: "SIGKILL", syscall.SIGSEGV: "SIGSEGV",
	syscall.SIGPIPE: "SIGPIPE", syscall.SIGALRM: "SIGALRM", syscall.SIGTERM: "SIGTERM",
}

// runLocal runs cpsat.py here. The problem goes in as a file, as when an organiser
// runs the script; the process is killed if it is still running well past its time
// limit, or as soon as ctx is done.
func (r *Runner) runLocal(ctx context.Context, problem Runnable, seconds int) Run {
	// Up to two attempts of seconds each, and one more for the judges. Starting
	// Python, loading OR-Tools and building the model for each attempt come on top
	// and do not depend on seconds: on a busy machine they took close to 30 seconds
	// for a 2,000-presentation edition, so the margin leaves room for twice that.
	killAfter := killAfterOf(seconds, problem)

	// A directory of its own, so two runs at once never share a file. A file left in
	// the temp directory harms nothing, so a failed cleanup never replaces the run's
	// result.
	dir, err := os.MkdirTemp("", "cpsat-")
	if err != nil {
		return failed("CP-SAT could not start: "+err.Error(), nil)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, "problem.json")
	body, err := ProblemJSON(problem, false)
	if err == nil {
		err = os.WriteFile(file, body, 0o600)
	}
	if err != nil {
		return failed("CP-SAT could not start: "+err.Error(), nil)
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(killAfter)*r.second)
	defer cancel()
	//nolint:gosec // G204: the Python and script are deployment configuration, not input.
	cmd := exec.CommandContext(runCtx, r.python, "-I", r.script, file, "--time-limit", strconv.Itoa(seconds), "--workers", strconv.Itoa(min(4, runtime.NumCPU())))
	cmd.Env = solverEnv()
	var stdout capped
	var stderr tail
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 2 * time.Second
	runErr := cmd.Run()
	log := lastLines(strings.ToValidUTF8(string(stderr.buf), ""))
	if stdout.over {
		return failed(tooMuch("CP-SAT printed"), log)
	}

	switch exited := cmd.ProcessState != nil && cmd.ProcessState.Exited(); {
	case exited:
		code := cmd.ProcessState.ExitCode()
		if status := statusOfExit(code); status != "" {
			return Run{Status: status, Solution: stdout.buf.String(), Log: log}
		}
		return failed(stoppedWith(fmt.Sprintf("exit code %d", code), log), log)
	case ctx.Err() != nil:
		return cancelled(log)
	case runCtx.Err() != nil:
		return failed(fmt.Sprintf("CP-SAT was still running after %d seconds, so the server stopped it. Download the problem and run the script instead.", killAfter), log)
	case cmd.ProcessState == nil:
		return failed(fmt.Sprintf("CP-SAT could not start (%s): %s", r.python, runErr.Error()), log)
	}
	how := "a signal"
	if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		how = "signal " + signalNames[status.Signal()]
	}
	return failed(stoppedWith(how, log), log)
}
