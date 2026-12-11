#!/usr/bin/env python3
# A stand-in for GitHub's "latest release" API, on loopback only, for the
# Updates proofs. The first path segment picks the answer:
#   /newer/...  v1.3.0, published 2026-12-08
#   /same/...   v1.2.3, published 2026-11-20
#   /newer2/... v1.4.0, published 2026-12-09
#   /none/...   404, as GitHub answers a repository with no release
#   /limited/.. 403 with X-RateLimit-Reset
#   /file/...   the case named in the file given as the second argument
# Every request is logged to stderr with its headers the panel sends.
import http.server
import json
import sys

PORT = int(sys.argv[1])
MODE_FILE = sys.argv[2] if len(sys.argv) > 2 else ""
PAGE = "https://github.com/CodeWithJuber/sifruno/releases/tag/"


def release(tag, published):
    return {"url": "https://api.github.com/repos/CodeWithJuber/sifruno/releases/1", "tag_name": tag,
            "name": "Sifruno " + tag, "draft": False, "prerelease": False, "published_at": published,
            "html_url": PAGE + tag, "body": "Release notes for " + tag, "assets": []}


ANSWERS = {
    "newer": (200, release("v1.3.0", "2026-12-08T10:00:00Z")),
    "same": (200, release("v1.2.3", "2026-11-20T09:30:00Z")),
    "newer2": (200, release("v1.4.0", "2026-12-09T08:00:00Z")),
    "none": (404, {"message": "Not Found", "documentation_url": "https://docs.github.com/rest/releases/releases#get-the-latest-release", "status": "404"}),
    "limited": (403, {"message": "API rate limit exceeded"}),
}


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        case = self.path.strip("/").split("/")[0]
        if case == "file":
            with open(MODE_FILE, encoding="ascii") as f:
                case = f.read().strip()
        status, body = ANSWERS.get(case, (500, {"message": "unknown case"}))
        data = json.dumps(body).encode()
        sys.stderr.write("stand-in: %s %s case=%s -> %d (Accept=%s, X-GitHub-Api-Version=%s, User-Agent=%s)\n" % (
            self.command, self.path, case, status, self.headers.get("Accept"), self.headers.get("X-GitHub-Api-Version"), self.headers.get("User-Agent")))
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        if case == "limited":
            self.send_header("X-RateLimit-Remaining", "0")
            self.send_header("X-RateLimit-Reset", "1796032800")
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *args):
        pass


http.server.ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
