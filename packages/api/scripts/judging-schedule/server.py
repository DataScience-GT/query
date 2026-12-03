"""HTTP front for cpsat.py, so production can run the CP-SAT backup.

Firebase App Hosting builds a Node-only container, so the portal cannot run
cpsat.py itself there. This file wraps the same script in a small web server
that is deployed as its own private Cloud Run service (see "Deploy the CP-SAT
service" in docs/judging/scheduler.md). The portal's runner
(packages/api/src/services/judging/schedule/cpsat-runner.ts) posts the
problem and reads the result the way it reads a local run.

    POST /solve?seconds=20    body: the problem.json the portal builds
    200 {"exitCode": 0, "stdout": "<solution.json>", "stderr": "<end of the log>"}

`exitCode` is how cpsat.py exited: 0 a schedule, 2 proof that none exists, 3
out of time before finding one, 1 bad input. Any other status is the
service's own: 400 a bad request, 411 no Content-Length, 413 a body over
MAX_BODY, 504 the script still running past its time, each with
{"error": "..."}. GET /healthz answers 200.

The service holds no secrets and does not check who calls it: Cloud Run does,
and only the portal's service account may. The caps below stand regardless.
Stdlib only; ortools is the one dependency, for cpsat.py.
"""

from __future__ import annotations

import json
import os
import subprocess
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

# The same file the portal and a laptop run, not a copy.
SCRIPT = Path(__file__).with_name("cpsat.py")

# The portal's CPSAT_SECONDS (cpsat-runner.ts): the time limit per attempt.
SECONDS_MIN, SECONDS_MAX, SECONDS_DEFAULT = 5, 60, 20
# The script may use its whole limit for the strict attempt, the relaxed one
# and the judges, and needs time to start and build the model.
ATTEMPTS, STARTUP_SECONDS = 3, 60
# The largest problem accepted. A 2,000-presentation edition is about 1 MB.
MAX_BODY = 8 * 1024 * 1024
# The end of the script's log that goes back with the answer.
LOG_BYTES = 16 * 1024
# Search threads: match the --cpu the service is deployed with.
WORKERS = int(os.environ.get("CPSAT_WORKERS", "4"))


def run_script(problem: bytes, seconds: int) -> dict:
    """Runs cpsat.py on `problem` and reports how it ended. Raises
    subprocess.TimeoutExpired, after killing it, if it runs far past its limit."""
    done = subprocess.run(
        [sys.executable, "-I", str(SCRIPT), "-", "--time-limit", str(seconds),
         "--workers", str(WORKERS)],
        input=problem,
        capture_output=True,
        timeout=seconds * ATTEMPTS + STARTUP_SECONDS,
    )
    return {
        "exitCode": done.returncode,
        "stdout": done.stdout.decode("utf-8", "replace"),
        "stderr": done.stderr[-LOG_BYTES:].decode("utf-8", "replace"),
    }


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    # Seconds a client may stall while sending its request.
    timeout = 30

    def send_json(self, status: int, payload: dict) -> None:
        body = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        if status >= 400:
            # The body may be unread, so the connection cannot be reused.
            self.send_header("Connection", "close")
            self.close_connection = True
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self) -> None:
        if urlsplit(self.path).path == "/healthz":
            self.send_json(200, {"status": "ok"})
        else:
            self.send_json(404, {"error": "Not found."})

    def do_POST(self) -> None:
        url = urlsplit(self.path)
        if url.path != "/solve":
            return self.send_json(404, {"error": "Not found."})

        try:
            asked = parse_qs(url.query).get("seconds", [str(SECONDS_DEFAULT)])[0]
            seconds = max(SECONDS_MIN, min(SECONDS_MAX, int(asked)))
        except ValueError:
            return self.send_json(400, {"error": "seconds must be a whole number."})

        header = self.headers.get("Content-Length")
        if header is None:
            return self.send_json(411, {"error": "Content-Length is required."})
        try:
            length = int(header)
        except ValueError:
            return self.send_json(400, {"error": "Content-Length is not a number."})
        if length > MAX_BODY:
            return self.send_json(413, {"error": f"The problem is over {MAX_BODY} bytes."})
        problem = self.rfile.read(length) if length > 0 else b""
        if length <= 0 or len(problem) != length:
            return self.send_json(400, {"error": "The problem did not arrive in full."})

        try:
            result = run_script(problem, seconds)
        except subprocess.TimeoutExpired:
            return self.send_json(
                504, {"error": "cpsat.py was still running past its time, so it was stopped."}
            )
        self.send_json(200, result)


def main() -> None:
    port = int(os.environ.get("PORT", "8080"))
    ThreadingHTTPServer(("0.0.0.0", port), Handler).serve_forever()


if __name__ == "__main__":
    main()
