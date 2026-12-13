"""Tests for server.py. From this directory: python -I -m unittest

A stand-in script plays each way cpsat.py can end, so these need no OR-Tools;
one test runs the real cpsat.py on the bundled example when OR-Tools is
installed.
"""

from __future__ import annotations

import contextlib
import http.client
import json
import socket
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from http.server import ThreadingHTTPServer
from pathlib import Path
from unittest import mock

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import server  # noqa: E402

try:
    import ortools  # noqa: F401

    HAVE_ORTOOLS = True
except ImportError:
    HAVE_ORTOOLS = False

# Prints how it was started, reads the problem, then ends the way the problem's
# first line says: "exit N" exits N, "sleep" runs past its time.
STAND_IN = """
import json, sys, time
problem = sys.stdin.read()
print(json.dumps({"argv": sys.argv[1:], "problem": problem}))
print("log line", file=sys.stderr)
if problem.startswith("sleep"):
    time.sleep(30)
sys.exit(int(problem.split()[1]) if problem.startswith("exit") else 0)
"""


class ServerTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.dir = tempfile.TemporaryDirectory()
        cls.stand_in = Path(cls.dir.name) / "stand_in.py"
        cls.stand_in.write_text(STAND_IN, encoding="utf-8")
        cls.http = ThreadingHTTPServer(("127.0.0.1", 0), server.Handler)
        cls.port = cls.http.server_address[1]
        threading.Thread(target=cls.http.serve_forever, daemon=True).start()

    @classmethod
    def tearDownClass(cls) -> None:
        cls.http.shutdown()
        cls.http.server_close()
        cls.dir.cleanup()

    def request(self, method: str, path: str, body: bytes | None = None, headers=None):
        connection = http.client.HTTPConnection("127.0.0.1", self.port, timeout=60)
        try:
            connection.request(method, path, body=body, headers=headers or {})
            response = connection.getresponse()
            return response.status, json.loads(response.read())
        finally:
            connection.close()

    def solve(self, problem: str, query: str = ""):
        with mock.patch.object(server, "SCRIPT", self.stand_in):
            return self.request("POST", f"/solve{query}", problem.encode("utf-8"))

    def test_health_check(self):
        self.assertEqual(self.request("GET", "/healthz"), (200, {"status": "ok"}))
        self.assertEqual(self.request("GET", "/solve")[0], 404)

    def test_returns_stdout_log_and_exit_code_for_every_way_the_script_ends(self):
        for code in (0, 2, 3, 1):
            with self.subTest(code=code):
                status, body = self.solve(f"exit {code}")
                self.assertEqual(status, 200)
                self.assertEqual(body["exitCode"], code)
                self.assertEqual(json.loads(body["stdout"])["problem"], f"exit {code}")
                self.assertEqual(body["stderr"].strip(), "log line")

    def test_reads_the_problem_from_stdin_with_the_time_limit_and_workers(self):
        _, body = self.solve("exit 0", "?seconds=30")
        argv = json.loads(body["stdout"])["argv"]
        self.assertEqual(argv[:2], ["-", "--time-limit"])
        self.assertEqual(argv[2], "30")
        self.assertEqual(argv[3:], ["--workers", str(server.WORKERS)])

    def test_caps_the_time_limit_on_both_sides(self):
        for asked, expected in ((None, "20"), ("1", "5"), ("500", "60"), ("-3", "5")):
            with self.subTest(asked=asked):
                query = "" if asked is None else f"?seconds={asked}"
                _, body = self.solve("exit 0", query)
                self.assertEqual(json.loads(body["stdout"])["argv"][2], expected)

    def test_refuses_what_it_cannot_run(self):
        self.assertEqual(self.solve("exit 0", "?seconds=soon")[0], 400)
        self.assertEqual(self.request("POST", "/elsewhere", b"x")[0], 404)
        self.assertEqual(self.request("POST", "/solve", b"")[0], 400)

        # No Content-Length: http.client adds one for bytes, so send the head by hand.
        connection = http.client.HTTPConnection("127.0.0.1", self.port, timeout=60)
        connection.putrequest("POST", "/solve")
        connection.endheaders()
        self.assertEqual(connection.getresponse().status, 411)
        connection.close()

    def test_refuses_a_body_over_the_cap_without_reading_it(self):
        connection = http.client.HTTPConnection("127.0.0.1", self.port, timeout=60)
        connection.putrequest("POST", "/solve")
        connection.putheader("Content-Length", str(server.MAX_BODY + 1))
        connection.endheaders()
        response = connection.getresponse()
        self.assertEqual(response.status, 413)
        connection.close()

    def test_stops_a_script_that_runs_past_its_time(self):
        with mock.patch.object(server, "ATTEMPTS", 0), mock.patch.object(
            server, "STARTUP_SECONDS", 1
        ):
            status, body = self.solve("sleep")
        self.assertEqual(status, 504)
        self.assertIn("stopped", body["error"])
        self.assert_slot_is_free()

    @contextlib.contextmanager
    def watched_script(self):
        """The stand-in script, polled fast, with every process it starts."""
        started: list[subprocess.Popen] = []
        real = subprocess.Popen

        def spy(*args, **kwargs):
            started.append(real(*args, **kwargs))
            return started[-1]

        with mock.patch.object(server, "SCRIPT", self.stand_in), mock.patch.object(
            server, "POLL_SECONDS", 0.05
        ), mock.patch.object(server.subprocess, "Popen", spy):
            yield started

    def start_long_solve(self, started: list) -> socket.socket:
        """Sends a solve that runs for 30 seconds and waits until its script is
        running. The caller owns the socket: closing it hangs up."""
        problem = b"sleep"
        caller = socket.create_connection(("127.0.0.1", self.port), timeout=10)
        caller.sendall(
            b"POST /solve HTTP/1.1\r\nHost: test\r\nContent-Length: %d\r\n\r\n%s"
            % (len(problem), problem)
        )
        deadline = time.monotonic() + 10
        while not started and time.monotonic() < deadline:
            time.sleep(0.02)
        self.assertTrue(started, "the script never started")
        return caller

    def assert_slot_is_free(self):
        """The slot is let go as the request ends; a caller that hung up may
        still be waiting on the server's thread, so allow a moment."""
        deadline = time.monotonic() + 10
        while not server.SOLVE_SLOT.acquire(blocking=False):
            self.assertLess(time.monotonic(), deadline, "the solve slot was never released")
            time.sleep(0.02)
        server.SOLVE_SLOT.release()

    def test_kills_the_script_when_the_caller_hangs_up(self):
        with self.watched_script() as started:
            caller = self.start_long_solve(started)
            begun = time.monotonic()
            caller.close()

            # Well inside the 30 seconds the script would sleep for.
            started[0].wait(timeout=10)
            self.assertLess(time.monotonic() - begun, 10)
            self.assertNotEqual(started[0].returncode, 0)
            self.assert_slot_is_free()

            # And the service answers the next caller as usual.
            status, body = self.solve("exit 0")
            self.assertEqual((status, body["exitCode"]), (200, 0))

    def test_refuses_a_second_solve_while_one_is_running(self):
        with self.watched_script() as started:
            caller = self.start_long_solve(started)
            try:
                status, body = self.solve("exit 0")
                self.assertEqual(status, 429)
                self.assertIn("already solving", body["error"])
                # The refused one never started a script.
                self.assertEqual(len(started), 1)
                self.assertIsNone(started[0].poll())
            finally:
                caller.close()
            started[0].wait(timeout=10)
            self.assert_slot_is_free()

            status, _ = self.solve("exit 0")
            self.assertEqual(status, 200)

    def test_lets_go_of_the_slot_whenever_a_solve_ends(self):
        for problem in ("exit 0", "exit 3", "exit 1"):
            with self.subTest(problem=problem):
                self.assertEqual(self.solve(problem)[0], 200)
                self.assert_slot_is_free()
        self.assertEqual(self.solve("exit 0", "?seconds=soon")[0], 400)
        self.assert_slot_is_free()

    def test_a_peek_tells_a_closed_socket_from_an_open_one(self):
        near, far = socket.socketpair()
        try:
            self.assertFalse(server.client_gone(near))
            far.send(b"x")
            # Something to read is a caller still there, and it stays unread.
            self.assertFalse(server.client_gone(near))
            self.assertEqual(near.recv(1), b"x")
            self.assertIsNone(near.gettimeout())
            far.close()
            self.assertTrue(server.client_gone(near))
        finally:
            near.close()
            far.close()

    @unittest.skipUnless(HAVE_ORTOOLS, "OR-Tools is not installed")
    def test_solves_the_bundled_example_with_the_real_script(self):
        problem = (HERE / "example-problem.json").read_bytes()
        status, body = self.request("POST", "/solve?seconds=10", problem)
        self.assertEqual((status, body["exitCode"]), (200, 0))
        solution = json.loads(body["stdout"])
        self.assertEqual(solution["format"], "query-judging-schedule-solution")
        self.assertIn(solution["status"], ("optimal", "feasible"))
        self.assertTrue(solution["placements"])


if __name__ == "__main__":
    unittest.main()
