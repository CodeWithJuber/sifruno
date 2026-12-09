#!/usr/bin/env python3
# The Updates read API of a real panel binary (stamped v1.2.3) against the
# GitHub stand-in, one fresh panel per case: newer release, same version,
# 404 (no release), unreachable (a loopback port nobody listens on), and
# GitHub's limit. Each panel gets throwaway state; the script reads that
# state's access key to sign in and never prints it. Every process it
# starts is stopped by PID.
#   api-proof.py <sifruno-binary> <ui-dir> <work-dir>
import json
import os
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.request
from http.cookiejar import CookieJar

binary, ui, work = sys.argv[1:4]
here = os.path.dirname(os.path.abspath(__file__))
FEED_PORT, PANEL_PORT, SITES_PORT, DEAD_PORT = 18741, 18740, 18742, 18749
origin = "http://127.0.0.1:%d" % PANEL_PORT
results = []


def check(name, ok, detail=""):
    results.append(ok)
    print("%s  %s%s" % ("PASS" if ok else "FAIL", name, "" if ok or not detail else "  (" + detail + ")"))


def opener(jar):
    # No proxy: the panel and the stand-in are on loopback.
    return urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(jar))


def call(o, method, path, body=None, headers=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(origin + path, data=data, method=method, headers={"Accept": "application/json", "Origin": origin, **({"Content-Type": "application/json"} if data else {}), **(headers or {})})
    try:
        with o.open(req, timeout=20) as r:
            return r.status, json.loads(r.read() or b"null")
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read() or b"null")


feed = subprocess.Popen([sys.executable, "-I", os.path.join(here, "github-standin.py"), str(FEED_PORT)], stderr=open(os.path.join(work, "standin.log"), "w"))
print("stand-in GitHub pid %d on 127.0.0.1:%d" % (feed.pid, FEED_PORT))
cases = [
    ("newer", "http://127.0.0.1:%d/newer/repos/CodeWithJuber/sifruno/releases/latest" % FEED_PORT),
    ("same", "http://127.0.0.1:%d/same/repos/CodeWithJuber/sifruno/releases/latest" % FEED_PORT),
    ("none", "http://127.0.0.1:%d/none/repos/CodeWithJuber/sifruno/releases/latest" % FEED_PORT),
    ("unreachable", "http://127.0.0.1:%d/repos/CodeWithJuber/sifruno/releases/latest" % DEAD_PORT),
    ("limited", "http://127.0.0.1:%d/limited/repos/CodeWithJuber/sifruno/releases/latest" % FEED_PORT),
]
answers = {}
try:
    time.sleep(0.5)
    for case, url in cases:
        state = os.path.join(work, "state-" + case)
        shutil.rmtree(state, ignore_errors=True)
        log = open(os.path.join(work, "panel-%s.log" % case), "w")
        panel = subprocess.Popen([binary, "--listen", "127.0.0.1:%d" % PANEL_PORT, "--sites-listen", "127.0.0.1:%d" % SITES_PORT, "--state", state, "--ui", ui, "--release-feed", url], stdout=log, stderr=subprocess.STDOUT)
        print("\n== case %s: panel pid %d, --release-feed %s" % (case, panel.pid, url))
        try:
            o = opener(CookieJar())
            for _ in range(100):
                try:
                    if call(o, "GET", "/api/v1/session")[0] in (200, 401):
                        break
                except OSError:
                    time.sleep(0.1)
            status, _ = call(o, "GET", "/api/v1/updates")
            check(case + ": without a session the API answers 401", status == 401, str(status))
            with open(os.path.join(state, "operator", "access.key"), encoding="ascii") as f:
                status, _ = call(o, "POST", "/api/v1/session/login", {"access_key": f.read().strip()})
            check(case + ": admin signs in with this throwaway state's access key", status == 200, str(status))
            started = time.monotonic()
            status, report = call(o, "GET", "/api/v1/updates")
            took = time.monotonic() - started
            answers[case] = report
            print("GET /api/v1/updates -> HTTP %d in %.2f s" % (status, took))
            print(json.dumps(report, indent=2))
            check(case + ": GET /api/v1/updates answers 200", status == 200, str(status))
            check(case + ": installed is the stamped release v1.2.3", report["installed"] == {"version": "v1.2.3", "release": True})
            latest = report["latest"]
            if case == "newer":
                check("newer: latest is v1.3.0 with its date and notes link", latest["state"] == "found" and latest["tag"] == "v1.3.0" and latest["published_at"] == "2026-12-08T10:00:00Z" and latest["notes_url"] == "https://github.com/CodeWithJuber/sifruno/releases/tag/v1.3.0" and latest["installable"] is True)
                check("newer: update_available is true", report["update_available"] is True)
            elif case == "same":
                check("same: latest is v1.2.3 and no update is available", latest["state"] == "found" and latest["tag"] == "v1.2.3" and report["update_available"] is False)
            elif case == "none":
                check("none: 404 reads as no release published, not an error", latest["state"] == "none" and "tag" not in latest and report["update_available"] is False and latest["detail"] == "HTTP 404")
            elif case == "unreachable":
                check("unreachable: state unreachable with the reason under detail", latest["state"] == "unreachable" and "connection refused" in latest.get("detail", "") and report["update_available"] is False)
                check("unreachable: the release URL is not echoed in detail", "/releases/latest" not in latest.get("detail", ""))
            elif case == "limited":
                check("limited: 403 reads as GitHub's limit with its reset time", latest["state"] == "limited" and "resets at" in latest.get("detail", ""))
            check(case + ": without the account service it cannot update and says why", report["can_update"] is False and report["run"] is None and "account service" in report.get("run_problem", ""))
            # The kept answer: a second read does not ask GitHub again.
            before = open(os.path.join(work, "standin.log")).read().count("\n")
            call(o, "GET", "/api/v1/updates")
            after = open(os.path.join(work, "standin.log")).read().count("\n")
            if case != "unreachable":
                check(case + ": a second read within minutes is answered from the kept answer", after == before, "%d -> %d" % (before, after))
            # A POST without the CSRF header is refused before anything.
            status, problem = call(o, "POST", "/api/v1/updates", {"tag": "v1.3.0"})
            check(case + ": POST without the CSRF header is refused (403)", status == 403, "%d %s" % (status, problem))
        finally:
            panel.terminate()
            try:
                panel.wait(10)
            except subprocess.TimeoutExpired:
                panel.kill()
                panel.wait()
            print("panel pid %d stopped (exit %s)" % (panel.pid, panel.returncode))
            shutil.rmtree(state, ignore_errors=True)
finally:
    feed.terminate()
    feed.wait(10)
    print("\nstand-in GitHub pid %d stopped" % feed.pid)

print("\nstand-in log (what the panel sent):")
print(open(os.path.join(work, "standin.log")).read())
print("TOTAL: %d PASS, %d FAIL" % (results.count(True), results.count(False)))
sys.exit(0 if all(results) else 1)
