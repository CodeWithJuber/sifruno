#!/usr/bin/env bash
# Runs inside a NEW dev VM as root (proof.sh update-release copies it in):
#   update-release.guest.sh OLD_DIR vX.Y.Z      update to a published release
#   update-release.guest.sh OLD_DIR NEW_DIR     update to an unpacked one
# Installs an older release as published, fills it as a small host would (an
# admin, a customer with a WordPress website, a second website, an API token),
# updates it, and looks whether everything is still there and still works.
# Then it goes back to the old release and forward again. The server is
# changed for good, so it runs only where Sifruno was never installed.
# No password, code, token, key or setup link is printed.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

OLD_DIR="$1"
TO="$2"
INSTALLED=/usr/local/lib/sifruno
STATE=/var/lib/sifpanel/state
STORE=/var/lib/sifruno-rollback
STARTED="$(date '+%m/%d/%Y %H:%M:%S')"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
version() { "$INSTALLED/bin/sifruno" --version; }
running() { systemctl is-active --quiet sifruno && systemctl is-active --quiet sifruno-broker; }
answers() { curl -q --noproxy '*' --max-time 10 -fsS -o /dev/null http://127.0.0.1:8080/; }
wait_panel() { for _ in $(seq 120); do answers 2>/dev/null && running && return 0; sleep 2; done; return 1; }
serving() { check "both services run and the panel answers" wait_panel; }
phase() { python3 -I "$DIR/panel.py" "$DIR/kept.json" "$STATE" "$@"; fails=$((fails + $?)); }

exec 2>&1
if [ -e "$INSTALLED" ] || [ -e /var/lib/sifruno-broker ]; then
  echo "Sifruno is installed here already: this proof needs a new VM (vm.sh destroy, create, start)." >&2
  exit 1
fi
DIR="$(mktemp -d /root/update-release.XXXXXXXX)"
trap 'kill "${watch:-}" 2>/dev/null; rm -rf -- "$DIR"' EXIT

# panel.py talks to the panel as a browser on the server does. What the next
# phase needs (passwords, secrets, the token) is in kept.json, root's alone,
# which the script above deletes.
cat > "$DIR/panel.py" <<'PY'
import base64, hashlib, hmac, http.client, json, os, re, secrets, struct, subprocess, sys, time

KEPT, STATE, PHASE = sys.argv[1:4]
ORIGIN = "http://127.0.0.1:8080"
failed = 0
last = {}


def check(what, ok, why=""):
    global failed
    failed += not ok
    print(("PASS  " if ok else "FAIL  ") + what + ("" if ok or not why else " (" + str(why)[:300] + ")"), flush=True)
    return ok


class Browser:
    def __init__(self, token=""):
        self.cookie, self.csrf, self.token = "", "", token

    def call(self, method, path, body=None, wait=120):
        c = http.client.HTTPConnection("127.0.0.1", 8080, timeout=wait)
        head = {"Content-Type": "application/json"}
        head |= {"Authorization": "Bearer " + self.token} if self.token else {"Origin": ORIGIN}
        if self.cookie:
            head |= {"Cookie": self.cookie, "X-CSRF-Token": self.csrf}
        try:
            c.request(method, path, None if method == "GET" else json.dumps(body or {}), head)
            r = c.getresponse()
            raw = r.read()
        except OSError as e:
            return 0, {"detail": str(e)}
        if r.getheader("Set-Cookie"):
            self.cookie = r.getheader("Set-Cookie").split(";")[0]
        try:
            out = json.loads(raw)
        except ValueError:
            out = {}
        if isinstance(out, dict) and out.get("csrf_token"):
            self.csrf = out["csrf_token"]
        return r.status, out


def code(secret):
    # A code works once, so a second one in the same 30 seconds waits.
    while last.get(secret) == int(time.time()) // 30:
        time.sleep(1)
    step = last[secret] = int(time.time()) // 30
    mac = hmac.new(base64.b32decode(secret + "=" * (-len(secret) % 8)), struct.pack(">Q", step), hashlib.sha1).digest()
    at = mac[-1] & 15
    return "%06d" % ((struct.unpack(">I", mac[at:at + 4])[0] & 0x7FFFFFFF) % 1000000)


def login(who):
    b = Browser()
    status, out = b.call("POST", "/api/v1/session/login", {"username": who["username"], "password": who["password"], "totp_code": code(who["secret"])})
    return b, status, out


def page(domain, path="/"):
    c = http.client.HTTPConnection("127.0.0.1", 80, timeout=90)
    try:
        c.request("GET", path, headers={"Host": domain, "User-Agent": "Mozilla/5.0"})
        r = c.getresponse()
        return r.status, r.read().decode("utf-8", "replace")
    except OSError as e:
        return 0, str(e)


def make(browser, kind, body):
    """Makes a website as New website does, and waits for its job."""
    status, out = browser.call("POST", "/api/v1/websites/" + kind, body)
    job = out.get("job") or {}
    since = time.time()
    while job.get("state") not in ("succeeded", "failed") and job.get("id") and time.time() - since < 1500:
        time.sleep(5)
        job = browser.call("GET", "/api/v1/websites/jobs/" + job["id"])[1].get("job") or job
    check(f"the website {body['domain']} is made", job.get("state") == "succeeded", (status, out.get("detail"), job.get("state"), job.get("error")))
    return site(browser, body["domain"])


def sites(browser):
    return {s["domain"]: s for s in browser.call("GET", "/api/v1/websites/sites")[1].get("sites") or []}


def site(browser, domain):
    return sites(browser).get(domain) or {}


def save(browser, account, path, text, version=""):
    return browser.call("POST", f"/api/v1/websites/sites/{account}/files/save", {"path": path, "content": text, "expected_version": version})


def before():
    kept = {"wp": "shop.example.test", "php": "blog.example.test", "words": "Kept words " + secrets.token_hex(8)}
    key = Browser()
    check("the access key signs in on the server", key.call("POST", "/api/v1/session/login", {"access_key": open(STATE + "/operator/access.key").read().strip()})[0] == 200)
    admin = kept["admin"] = {"username": "hostadmin", "password": secrets.token_urlsafe(18)}
    admin["secret"] = key.call("POST", "/api/v1/session/setup/totp", {"username": admin["username"]})[1]["secret"]
    check("the first admin is set up", key.call("POST", "/api/v1/session/setup/admin", {"username": admin["username"], "password": admin["password"], "totp_code": code(admin["secret"])})[0] in (200, 201))
    a, status, _ = login(admin)
    check("the admin signs in", status == 200, status)
    make(a, "php", {"domain": kept["php"], "php_version": "8.3", "database": "none"})
    account = site(a, kept["php"]).get("account_id", "")
    there = a.call("GET", f"/api/v1/websites/sites/{account}/files?path=public_html")[1].get("entries") or []
    version = next((e.get("version", "") for e in there if e["name"] == "index.php"), "")
    status, out = save(a, account, "public_html/index.php", "<?php echo '" + kept["words"] + "', ' PHP ', PHP_MAJOR_VERSION, '.', PHP_MINOR_VERSION;\n", version)
    check("its page is written in the file manager", status == 200, (status, out.get("detail")))
    make(a, "wordpress", {"domain": kept["wp"], "title": kept["words"], "admin_user": "shopowner", "admin_email": "owner@example.test", "admin_password": secrets.token_urlsafe(18), "php_version": "8.3"})
    wp = site(a, kept["wp"]).get("account_id", "")
    customer = kept["customer"] = {"username": "bakery", "password": secrets.token_urlsafe(18)}
    status, out = a.call("POST", "/api/v1/session/customers", {"username": customer["username"], "websites": [wp]})
    token = (re.findall(r"setup#([A-Za-z0-9_-]+)", out.get("setup_link", "")) or [""])[0]
    check("the admin makes a customer's login", status == 200 and token, (status, out.get("error")))
    c = Browser()
    customer["secret"] = c.call("POST", "/api/v1/session/customer-setup/begin", {"token": token})[1].get("secret", "")
    check("the customer sets the login up", c.call("POST", "/api/v1/session/customer-setup/finish", {"token": token, "password": customer["password"], "totp_code": code(customer["secret"])})[0] in (200, 201))
    status, out = a.call("POST", "/api/v1/session/tokens", {"name": "Billing", "expires_in_days": 30})
    kept["token"] = out.get("token", "")
    check("the admin makes an API token", status in (200, 201) and kept["token"], status)
    now = sites(a)
    kept["sites"] = {d: {k: now[d].get(k) for k in ("account_id", "username", "kind", "php_version", "wordpress_version", "created_at")} for d in now}
    kept["admin_session"] = {"cookie": a.cookie, "csrf": a.csrf}
    with open(os.open(KEPT, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        json.dump(kept, f)
    served(kept)


def served(kept):
    status, text = page(kept["php"])
    check(f"{kept['php']} shows its page", status == 200 and kept["words"] in text and "PHP 8.3" in text, (status, text[:120]))
    status, text = page(kept["wp"])
    check(f"{kept['wp']} shows WordPress with its own title from the database", status == 200 and kept["words"] in text and "wp-content" in text, (status, text[:120]))


def same(kept):
    """What was there before the update is there now, and works."""
    a, status, out = login(kept["admin"])
    check("the admin signs in with the old password and authenticator", status == 200, (status, out.get("error")))
    now = sites(a)
    for d, was in kept["sites"].items():
        is_now = {k: (now.get(d) or {}).get(k) for k in was}
        check(f"{d} is listed as it was", is_now == was and now[d]["state"] == "active", (is_now, was))
    c, status, out = login(kept["customer"])
    check("the customer signs in with the old password and authenticator", status == 200, (status, out.get("error")))
    check("and sees its website only", list(sites(c)) == [kept["wp"]], list(sites(c)))
    status, out = Browser(kept["token"]).call("GET", "/api/v1/websites/sites")
    check("the API token still works", status == 200 and len(out.get("sites") or []) == len(now) >= 2, status)
    served(kept)
    return a


def works(kept, a, word):
    """The broker of this release changes a website the old one made."""
    account = kept["sites"][kept["php"]]["account_id"]
    status, out = save(a, account, f"public_html/{word}.txt", word + "\n")
    check("a file saved in the file manager is served", status == 200 and page(kept["php"], f"/{word}.txt") == (200, word + "\n"), (status, out.get("detail")))
    for state, wanted in (("suspended", False), ("active", True)):
        revision = site(a, kept["php"]).get("revision")
        status, out = a.call("POST", f"/api/v1/websites/sites/{account}/state", {"state": state, "expected_revision": revision}, 300)
        # The web server takes the change up a moment later.
        shows, since = not wanted, time.time()
        while shows != wanted and time.time() - since < 60:
            time.sleep(1)
            shows = kept["words"] in page(kept["php"])[1]
        check(f"the website is {state}, and its page {'shows' if wanted else 'does not show'}", status == 200 and site(a, kept["php"]).get("state") == state and shows == wanted, (status, out.get("detail"), shows))


def update(kept, tag):
    """Update now, as the admin presses it."""
    a, status, _ = login(kept["admin"])
    out = {}
    for _ in range(10):
        status, out = a.call("GET", "/api/v1/updates?refresh=true")
        if (out.get("latest") or {}).get("tag") == tag:
            break
        time.sleep(40)
    latest = out.get("latest") or {}
    if latest.get("tag") != tag:
        # GitHub answers 60 lookups an hour for one address, and this
        # server may share its address with others.
        print("  the panel could not ask GitHub for the latest release: " + json.dumps({k: latest.get(k) for k in ("state", "tag", "detail")}))
        sys.exit(42)
    check("the panel says that the update is available", out.get("update_available") is True, out.get("installed"))
    status, out = a.call("POST", "/api/v1/updates", {"tag": tag})
    check("Update now starts it", status == 200 and (out.get("run") or {}).get("state") == "running", (status, out.get("detail")))


kept = {} if PHASE == "before" else json.load(open(KEPT))
if PHASE == "before":
    before()
elif PHASE == "update":
    update(kept, sys.argv[4])
elif PHASE == "after":
    old = Browser()
    old.cookie, old.csrf = kept["admin_session"]["cookie"], kept["admin_session"]["csrf"]
    print("  the session from before the update " + ("is still signed in" if old.call("GET", "/api/v1/websites/sites")[0] == 200 else "ended: the admin signs in again"))
    a = same(kept)
    works(kept, a, "after")
    status, out = a.call("GET", "/api/v1/websites/plans")
    check("the new release's plans open", status == 200, status)
    make(a, "php", {"domain": "new.example.test", "php_version": "8.3", "database": "none"})
elif PHASE == "updated":
    status, out = login(kept["admin"])[0].call("GET", "/api/v1/updates")
    run = out.get("run") or {}
    check("the Updates page says that the update succeeded", run.get("state") == "succeeded" and run.get("tag") == sys.argv[4], run)
else:
    works(kept, same(kept), PHASE)
sys.exit(min(failed, 40))
PY

echo "# An older release, in use, is updated"
echo "# $(date -u +%FT%TZ)  $(cat /etc/redhat-release)  kernel $(uname -r)  SELinux $(getenforce)"

echo
echo "## 1. The old release on a new server"
# OpenLiteSpeed 1.9.6 (2026-12-11) runs its workers as a user that 0.4.0 and
# older do not know, so every website answers 403 with it. A server in use
# with such a release runs the version before.
if ! grep -q workerUser "$OLD_DIR/install.sh"; then
  echo 'excludepkgs=openlitespeed-1.9.6*' >>/etc/dnf/dnf.conf
  echo "  this release does not know OpenLiteSpeed 1.9.6: it gets the version before"
fi
bash "$OLD_DIR/install.sh" --no-firewall >"$DIR/install.log" 2>&1
status=$?
check "install.sh ends well" test "$status" -eq 0
[ "$status" -eq 0 ] || { tail -30 "$DIR/install.log"; exit 1; }
OLD="$(version)"
echo "  installed: $OLD, $(rpm -q openlitespeed)"
serving

echo
echo "## 2. A small host's panel"
phase before
[ "$fails" -eq 0 ] || { echo "$fails check(s) failed: there is nothing to update."; exit 1; }

echo
echo "## 3. The update"
# A visitor asks for both websites every other second meanwhile.
(while :; do
  for name in shop blog; do
    curl -q --noproxy '*' -s -o /dev/null -m 30 -H "Host: $name.example.test" -w '%{http_code}\n' http://127.0.0.1/ >>"$DIR/visits"
  done
  sleep 2
done) &
watch=$!
if [ -d "$TO" ]; then
  echo "  with the new release's install.sh"
  bash "$TO/install.sh" --no-firewall >"$DIR/update.log" 2>&1
  status=$?
  want="$("$TO/bin/sifruno" --version)"
else
  want="Sifruno $TO"
  phase_status=0
  python3 -I "$DIR/panel.py" "$DIR/kept.json" "$STATE" update "$TO" || phase_status=$?
  if [ "$phase_status" -eq 42 ]; then
    echo "  so the updater is started here with the tag, in the unit and with the program the panel's button starts"
    systemd-run --quiet --unit=sifruno-update.service --collect -- "$INSTALLED/bin/sifruno-update" "$TO"
  else
    fails=$((fails + phase_status))
  fi
  for _ in $(seq 720); do
    grep -qE '^state=(succeeded|failed)' /var/lib/sifruno-update/status 2>/dev/null && break
    sleep 5
  done
  sed 's/^/  /' /var/lib/sifruno-update/status
  cp /var/lib/sifruno-update/update.log "$DIR/update.log"
  grep -q '^state=succeeded' /var/lib/sifruno-update/status
  status=$?
fi
kill "$watch"
check "the update ends well" test "$status" -eq 0
[ "$status" -eq 0 ] || tail -40 "$DIR/update.log"
grep -E '^(Kept|Changed|  - )' "$DIR/update.log" | cut -c1-200 | head -40 | sed 's/^/  /'
echo "  installed: $(version)"
check "the installed release is the new one" test "$(version)" = "$want"
serving
echo "  a visitor's answers meanwhile: $(sort "$DIR/visits" | uniq -c | awk '{printf "%s x HTTP %s  ", $1, $2}')"
check "the websites answered a visitor during the update" grep -q '^200$' "$DIR/visits"
if grep -q '^5' "$DIR/visits"; then fail "and never with an error of the server"; else pass "and never with an error of the server"; fi

echo
echo "## 4. Everything is still there"
phase after
[ -d "$TO" ] || phase updated "$TO"
kept="$(find "$STORE" -mindepth 1 -maxdepth 1 -name '2*' -printf '%f\n' | sort | tail -1)"
check "the old release is kept for going back" test -d "$STORE/${kept:-none}/bin"

echo
echo "## 5. Back to the old release, and forward again"
"$INSTALLED/bin/sifruno-rollback" "$kept" >"$DIR/back.log" 2>&1
check "sifruno-rollback ends well" test $? -eq 0
tail -3 "$DIR/back.log" | sed 's/^/  /'
check "the installed release is the old one: $OLD" test "$(version)" = "$OLD"
serving
phase back
newer="$(find "$STORE" -mindepth 1 -maxdepth 1 -name '2*' -printf '%f\n' | sort | tail -1)"
"$INSTALLED/bin/sifruno-rollback" "$newer" >"$DIR/forward.log" 2>&1
check "sifruno-rollback ends well once more" test $? -eq 0
check "the installed release is the new one again" test "$(version)" = "$want"
serving
phase forward

echo
echo "## 6. What the logs say"
check "nothing was left for the broker to repair" bash -c '! journalctl -u sifruno-broker --no-pager | grep -E "sifruno broker: recovery: operation=(conflict|create|delete|web|state)"'
# shellcheck disable=SC2086 # a date and a time
denials="$(ausearch --input-logs -m AVC,USER_AVC -ts $STARTED 2>/dev/null </dev/null | grep denied | grep -E 'sifruno|hostbroker' || true)"
[ -z "$denials" ] || printf '%s\n' "$denials" | head -5 | sed 's/^/  /'
check "SELinux denied Sifruno's programs nothing" test -z "$denials"
echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; fi
[ "$fails" -eq 0 ]
