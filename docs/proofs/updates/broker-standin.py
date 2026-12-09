#!/usr/bin/env python3
# A stand-in for the root account broker's update routes, for the panel's
# browser proof only: it runs no updater and touches nothing on the host.
# It answers on a unix socket in the broker's form, as root, so the panel's
# own client accepts it (root peer; socket 0600 owned by the panel's user
# in a root-owned folder).
#   GET  /v1/update    the running or last update (the broker's UpdateStatus)
#   POST /v1/update    {"input":{"tag","reason"},"actor"}: running, or 409
#   GET  /v1/accounts  one hosting account, so a customer login can be made
#   anything else      503 unavailable
# SIGUSR1 ends the running update as succeeded, SIGUSR2 as failed with the
# end of a log as get.sh prints it. Requests are logged to stderr.
#   broker-standin.py <socket> <owner-uid>
import datetime
import http.server
import json
import os
import signal
import socketserver
import sys
import threading

SOCKET, OWNER = sys.argv[1], int(sys.argv[2])
lock = threading.Lock()
status = {"state": "none", "recent": []}
sequence = 0


def now():
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


FAILED_LOG = """Asking GitHub for release v1.4.0
ok: running as root on AlmaLinux 9.6 (Sage Margay), x86_64
ok: curl, sha256sum, tar and gzip are here
Downloading sifruno-v1.4.0-linux-amd64.tar.gz

get.sh: The downloaded tarball does not match its SHA-256, so get.sh stopped before unpacking it.
  Why: The download was damaged or cut short, or the file is not the one the release published.
  What to do: Run get.sh again. If it fails again, do not install it; report it privately: https://github.com/CodeWithJuber/sifruno/security/advisories/new
  Technical details: expected 3f1c...e2a9, got 9b0d...41c7, from https://github.com/CodeWithJuber/sifruno/releases/download/v1.4.0/sifruno-v1.4.0-linux-amd64.tar.gz
"""


def finish(state):
    def handler(signum, frame):
        with lock:
            if status["state"] != "running":
                return
            status["state"] = state
            status["finished_at"] = now()
            if state == "failed":
                status["exit_status"] = 1
                status["log"] = FAILED_LOG
            else:
                status["log"] = "ok: Sifruno %s is installed\n" % status["tag"]
        sys.stderr.write("broker stand-in: update ended %s\n" % state)
    return handler


signal.signal(signal.SIGUSR1, finish("succeeded"))
signal.signal(signal.SIGUSR2, finish("failed"))

ACCOUNT = {"id": "0123456789abcdef0123456789abcdef", "username": "demo1", "domain": "demo.example", "plan": "default",
           "home": "/home/demo1", "public_html": "/home/demo1/public_html", "state": "active", "uid": 1001, "gid": 1001,
           "revision": 1, "created_at": "2026-12-01T09:00:00Z", "updated_at": "2026-12-01T09:00:00Z"}


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def address_string(self):
        return "unix"

    def answer(self, code, body):
        data = json.dumps(body).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(data)
        sys.stderr.write("broker stand-in: %s %s -> %d\n" % (self.command, self.path, code))

    def do_GET(self):
        if self.path == "/v1/update":
            with lock:
                return self.answer(200, dict(status))
        if self.path == "/v1/accounts":
            return self.answer(200, {"items": [ACCOUNT]})
        return self.answer(503, {"error": "unavailable"})

    def do_POST(self):
        global sequence
        length = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(length) or b"{}")
        if self.path != "/v1/update":
            return self.answer(503, {"error": "unavailable"})
        tag = body.get("input", {}).get("tag", "")
        sys.stderr.write("broker stand-in: start asked for %r by %r, reason %r\n" % (tag, body.get("actor"), body.get("input", {}).get("reason")))
        with lock:
            if status["state"] == "running":
                return self.answer(409, {"error": "conflict"})
            sequence += 1
            status.clear()
            status.update({"state": "running", "tag": tag, "started_at": now(), "recent": [{"sequence": sequence, "operation_id": "%032x" % sequence, "tag": tag, "status": "requested", "actor": body.get("actor", ""), "reason": body.get("input", {}).get("reason", ""), "recorded_at": now()}]})
            return self.answer(200, dict(status))

    def log_message(self, *args):
        pass


class Server(socketserver.ThreadingMixIn, socketserver.UnixStreamServer):
    daemon_threads = True


if os.path.exists(SOCKET):
    os.unlink(SOCKET)
old = os.umask(0o177)
server = Server(SOCKET, Handler)
os.umask(old)
os.chown(SOCKET, OWNER, -1)
os.chmod(SOCKET, 0o600)
sys.stderr.write("broker stand-in: listening on %s for uid %d (pid %d)\n" % (SOCKET, OWNER, os.getpid()))
server.serve_forever()
