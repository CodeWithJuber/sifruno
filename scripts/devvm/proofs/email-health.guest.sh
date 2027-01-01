#!/usr/bin/env bash
# Mail health on a website's Email page, guest side (proof.sh email-health
# copies it in and email-health.qa.mjs asks for its steps). Runs as root in
# the dev VM:  email-health.guest.sh STEP DIR [PORT]
#   start DIR PORT  the broker and the panel (DIR holds sifruno, dist.tgz,
#                   state.tgz), listening on 127.0.0.1:PORT as sifpanel, with
#                   the PowerDNS that proof.sh dns installed and the Stalwart
#                   that proof.sh email installed; then the API part.
#   website DIR     prints the first website's domain and account id.
#   remove-dmarc DIR  deletes the first website's DMARC record, as its admin.
#   finish DIR      deletes the websites, stops the panel and the broker and
#                   puts /etc/resolv.conf back.
# The API part: an admin makes two websites with DNS hosted here and email on
# and a customer's login for each. The first website's email records are
# written, and Mail health finds every check OK but the reverse name; its
# DMARC record is deleted, Mail health says it needs fixing, and writing the
# records brings it back; the second website's customer is refused the first
# website's check, and a check made at once after another waits.
#
# The names are under proof.test, which nobody delegates, and the server's
# address is a documentation one (203.0.113.10). So that the panel finds the
# records at all, this VM's resolver is its own PowerDNS while the proof runs
# (/etc/resolv.conf is put back by finish). PowerDNS answers for the
# websites' zones only: the name servers ns1/ns2.proof.test have no address,
# so Mail health asks the resolver (and says that the answer may be old),
# and nobody has the reverse zone of 203.0.113.10, so the reverse name cannot
# be looked up (PowerDNS refuses) and that line "could not be checked". On a
# real server with a delegated domain and its own address, both are asked for
# real. Nothing leaves the VM. Prints PASS/FAIL per check. No password, code
# or setup link is printed.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

STEP="${1:?usage: email-health.guest.sh start|website|remove-dmarc|finish DIR [PORT]}"
DIR="${2:?usage: email-health.guest.sh STEP DIR [PORT]}"
BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
LSWS=/usr/local/lsws
# The VM's own resolver settings, kept by root while the proof runs.
RESOLV=/root/email-health-proof.resolv.conf
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
exec 2>&1

# The API part, the one step that reads DMARC away, and the clean-up share
# one client; it signs in with the panel's access key, on the server itself.
api() {
  python3 -I - "$DIR" "$(cat "$DIR/port")" "$@" <<'PY'
import base64, hashlib, hmac, http.client, json, re, secrets, struct, subprocess, sys, time

DIR, PORT, STEP = sys.argv[1], int(sys.argv[2]), sys.argv[3]
SITES = "/api/v1/websites/sites/"
failed = 0
last = {}


def check(what, ok, why=""):
    global failed
    failed += not ok
    print(("PASS  " if ok else "FAIL  ") + what + ("" if ok or not why else " (" + str(why)[:400] + ")"), flush=True)
    return ok


class Browser:
    def __init__(self):
        self.cookie, self.csrf, self.headers = "", "", {}

    def call(self, method, path, body=None):
        c = http.client.HTTPConnection("127.0.0.1", PORT, timeout=300)
        head = {"Content-Type": "application/json", "Origin": f"http://127.0.0.1:{PORT}"}
        if self.cookie:
            head |= {"Cookie": self.cookie, "X-CSRF-Token": self.csrf}
        try:
            c.request(method, path, None if method == "GET" else json.dumps(body or {}), head)
            r = c.getresponse()
            raw = r.read()
        except OSError as e:
            return 0, {"detail": str(e)}
        self.headers = dict(r.getheaders())
        if r.getheader("Set-Cookie"):
            self.cookie = r.getheader("Set-Cookie").split(";")[0]
        try:
            out = json.loads(raw)
        except ValueError:
            out = {}
        if isinstance(out, dict) and out.get("csrf_token"):
            self.csrf = out["csrf_token"]
        return r.status, out


def said(out):
    return out.get("detail") or out.get("error") or ""


def code(secret):
    # A code works once, so a second one in the same 30 seconds waits.
    while last.get(secret) == int(time.time()) // 30:
        time.sleep(1)
    step = last[secret] = int(time.time()) // 30
    mac = hmac.new(base64.b32decode(secret + "=" * (-len(secret) % 8)), struct.pack(">Q", step), hashlib.sha1).digest()
    at = mac[-1] & 15
    return "%06d" % ((struct.unpack(">I", mac[at:at + 4])[0] & 0x7FFFFFFF) % 1000000)


def keyed():
    """A session of the access key's, as the admin on the server itself."""
    b = Browser()
    check("the access key signs in on the server", b.call("POST", "/api/v1/session/login", {"access_key": open(DIR + "/state/operator/access.key").read().strip()})[0] == 200)
    return b


class Website:
    def __init__(self, browser, account):
        self.browser, self.at = browser, SITES + account

    def dns(self):
        return self.browser.call("GET", self.at + "/dns")[1]

    def email(self):
        return self.browser.call("GET", self.at + "/email")[1]

    def mail(self, action, **body):
        now = self.email()
        if action == "dns":
            body["expected_serial"] = now["dns"].get("serial", 0)
        return self.browser.call("POST", f"{self.at}/email/{action}", {"expected_revision": now.get("revision", 0)} | body)

    def health(self):
        return self.browser.call("GET", self.at + "/email/health")

    def record(self, name, kind, values):
        zone = self.dns()
        body = {"expected_revision": zone.get("revision", 0), "expected_serial": zone.get("serial", 0), "name": name, "type": kind}
        if values:
            body |= {"ttl": 300, "values": values}
        return self.browser.call("POST", self.at + "/dns/records", body)


def states(h):
    return {c["check"]: c["state"] + (":" + c["problem"] if c.get("problem") else "") + (":" + c["note"] if c.get("note") else "") for c in h.get("checks") or []}


def checked(site, want, seconds=90, what=""):
    """Checks again, a few seconds apart as the server asks, until want(answer) or the time is up."""
    since = time.time()
    while True:
        status, out = site.health()
        if status == 429:
            time.sleep(int(site.browser.headers.get("Retry-After", "5")))
            continue
        if status == 200 and want(out):
            return status, out
        if time.time() - since > seconds:
            return status, out
        time.sleep(6)


def dig(name, kind):
    out = subprocess.run(["dig", "+norecurse", "+short", "+time=5", "+tries=2", "@127.0.0.1", name, kind], capture_output=True, text=True).stdout
    return sorted(re.sub(r'^"|"$', "", line.replace('" "', "")) for line in out.splitlines())


def make(admin, domain):
    status, out = admin.call("POST", "/api/v1/websites/php", {"domain": domain, "php_version": "8.3", "database": "none"})
    job = out.get("job") or {}
    since = time.time()
    while job.get("state") == "running" and time.time() - since < 900:
        time.sleep(3)
        job = admin.call("GET", "/api/v1/websites/jobs/" + job["id"])[1].get("job") or job
    if not check(f"the admin makes the website {domain}", job.get("state") == "succeeded", (status, said(out), job.get("error"))):
        sys.exit(1)
    return job["result"]["account_id"]


def customer(admin, name, account):
    status, out = admin.call("POST", "/api/v1/session/customers", {"username": name, "websites": [account]})
    token = (re.findall(r"setup#([A-Za-z0-9_-]+)", out.get("setup_link", "")) or [""])[0]
    check(f"and a customer's login for it, {name}", status == 200 and bool(token), (status, said(out)))
    him = Browser()
    secret = him.call("POST", "/api/v1/session/customer-setup/begin", {"token": token})[1].get("secret", "")
    word = secrets.token_urlsafe(18)
    status, out = him.call("POST", "/api/v1/session/customer-setup/finish", {"token": token, "password": word, "totp_code": code(secret)})
    him = Browser()
    status, out = him.call("POST", "/api/v1/session/login", {"username": name, "password": word, "totp_code": code(secret)})
    check(f"{name} signs in", status == 200, (status, said(out)))
    return him


if STEP == "start":
    run = str(int(time.time()))[-5:]
    a_domain, b_domain = f"mha{run}.proof.test", f"mhb{run}.proof.test"
    admin = keyed()
    secret = admin.call("POST", "/api/v1/session/setup/totp", {"username": "hostadmin"})[1].get("secret", "")
    word = secrets.token_urlsafe(18)
    check("the first admin is set up", admin.call("POST", "/api/v1/session/setup/admin", {"username": "hostadmin", "password": word, "totp_code": code(secret)})[0] in (200, 201))
    admin = Browser()
    status, out = admin.call("POST", "/api/v1/session/login", {"username": "hostadmin", "password": word, "totp_code": code(secret)})
    check("the admin signs in", status == 200, (status, said(out)))
    a_id, b_id = make(admin, a_domain), make(admin, b_domain)
    with open(DIR + "/websites", "w") as f:
        f.write(f"{a_domain} {a_id} {b_domain} {b_id}\n")
    a, b = Website(admin, a_id), Website(admin, b_id)
    for domain, site in ((a_domain, a), (b_domain, b)):
        status, out = admin.call("POST", site.at + "/dns/enable", {"expected_revision": site.dns().get("revision")})
        check(f"and hosts the DNS zone of {domain}", status == 200, (status, said(out)))
        status, out = site.mail("enable", allowance_mb=100)
        check(f"and turns email on for {domain}", status == 200 and site.email().get("hosted") is True, (status, said(out)))
    # The signing key is made a moment after email is on.
    since = time.time()
    while time.time() - since < 120 and not any("_domainkey" in r["name"] for r in a.email().get("records") or []):
        time.sleep(3)
    status, out = a.mail("dns")
    check(f"and writes the email records of {a_domain} into its zone", status == 200 and {r["state"] for r in a.email().get("records") or []} == {"ok"}, (status, said(out)))
    a_him, b_him = customer(admin, f"mha{run}", a_id), customer(admin, f"mhb{run}", b_id)

    print("\n## 2. Mail health of a website whose records are all in place")
    status, h = checked(Website(a_him, a_id), lambda h: all(s.startswith("ok") for k, s in states(h).items() if k != "ptr"))
    print("  checks:", ", ".join(f"{k} {s}" for k, s in states(h).items()))
    print("  verdict:", h.get("verdict"), "| name server:", h.get("name_server", "none"), "| from the resolver:", bool(h.get("fallback")))
    check("the website's customer checks it: MX, SPF, DKIM and DMARC are OK", status == 200 and [states(h).get(k, "")[:2] for k in ("mx", "spf", "dkim", "dmarc")] == ["ok"] * 4, (status, said(h), states(h)))
    ptr = next((c for c in h.get("checks") or [] if c["check"] == "ptr"), {})
    check("the reverse name of 203.0.113.10 is not found on this VM, as nobody has its reverse zone", ptr.get("state") in ("not_checked", "fix"), ptr)
    print("  ptr:", ptr.get("state"), ptr.get("problem"), ptr.get("technical", ""))
    check("the answer says that the records came from this server's resolver", bool(h.get("fallback")) and all(c.get("source") == "resolver" for c in h["checks"] if c["check"] != "ptr"), h.get("fallback"))
    check(f"and the verdict follows: {h.get('verdict')}", h.get("verdict") == ("refused" if ptr.get("state") == "fix" else "unknown"), h.get("verdict"))

    print("\n## 3. A check at once after another waits")
    status, out = a.health()
    check(f"the admin's check a moment later is refused with Retry-After {a.browser.headers.get('Retry-After')}: {said(out)[:80]}", status == 429 and a.browser.headers.get("Retry-After", "").isdigit(), (status, said(out)))

    print("\n## 4. The DMARC record deleted, and written back")
    status, out = a.record("_dmarc", "TXT", None)
    check("the admin deletes the DMARC record, and dig finds none", status == 200 and dig("_dmarc." + a_domain, "TXT") == [], (status, said(out)))
    status, h = checked(a, lambda h: states(h).get("dmarc") == "fix:missing")
    dmarc = next((c for c in h.get("checks") or [] if c["check"] == "dmarc"), {})
    print("  dmarc:", states(h).get("dmarc"), "| records to add:", dmarc.get("records"))
    check("Mail health says DMARC needs fixing, and names the record", states(h).get("dmarc") == "fix:missing" and (dmarc.get("records") or [{}])[0].get("name") == "_dmarc" and h.get("verdict") in ("spam", "refused") and h.get("to_fix", 0) >= 1, (states(h), h.get("verdict")))
    status, out = a.mail("dns")
    check("the admin writes the records, and dig finds DMARC again", status == 200 and "".join(dig("_dmarc." + a_domain, "TXT")).startswith("v=DMARC1"), (status, said(out)))
    status, h = checked(a, lambda h: states(h).get("dmarc", "").startswith("ok"))
    check(f"and Mail health says it is OK: {states(h).get('dmarc')}", states(h).get("dmarc", "").startswith("ok"), states(h))

    print("\n## 5. Who may check")
    status, out = Website(b_him, a_id).health()
    check(f"the other website's customer is refused the first website's check ({status})", status in (403, 404), (status, said(out)))
    status, out = checked(Website(b_him, b_id), lambda h: True)
    check(f"and checks its own website ({status}): DMARC {states(out).get('dmarc')}", status == 200 and out.get("domain") == b_domain, (status, said(out)))
    status, out = Browser().call("GET", a.at + "/email/health")
    check(f"without signing in, the check is refused ({status})", status == 401, status)

elif STEP == "remove-dmarc":
    a_domain, a_id = open(DIR + "/websites").read().split()[:2]
    status, out = Website(keyed(), a_id).record("_dmarc", "TXT", None)
    check(f"the DMARC record of {a_domain} is deleted, and dig finds none", status == 200 and dig("_dmarc." + a_domain, "TXT") == [], (status, said(out)))

elif STEP == "finish":
    admin = keyed()
    words = open(DIR + "/websites").read().split()
    for domain, account in zip(words[0::2], words[1::2]):
        site = Website(admin, account)
        site.mail("disable", domain=domain)
        zone = site.dns()
        admin.call("POST", site.at + "/dns/disable", {"expected_revision": zone.get("revision"), "expected_serial": zone.get("serial")})
        status, out = admin.call("POST", site.at + "/delete", {"confirm_domain": domain, "expected_revision": site.dns().get("revision")})
        check(f"the website {domain} is deleted", 200 <= status < 300, (status, said(out)))
sys.exit(min(failed, 100))
PY
}

case "$STEP" in
  start)
    PORT="${3:?usage: email-health.guest.sh start DIR PORT}"
    echo "# Mail health of a website's email"
    echo "# $(date -u +%FT%TZ)  $(cat /etc/almalinux-release)  $(rpm -q pdns)  SELinux $(getenforce)"
    for service in pdns stalwart; do
      if ! systemctl is-active --quiet "$service"; then
        fail "$service runs: run proof.sh dns and proof.sh email first, they install it"
        exit 1
      fi
    done
    echo
    echo "## 1. The broker, the panel and the resolver"
    # This VM's own PowerDNS answers for the proof's zones while it runs.
    if [ ! -e "$RESOLV" ]; then cp -a /etc/resolv.conf "$RESOLV"; fi
    printf 'nameserver 127.0.0.1\noptions timeout:2 attempts:1\n' > /etc/resolv.conf
    check "this VM's resolver is its own PowerDNS for the proof" grep -qx 'nameserver 127.0.0.1' /etc/resolv.conf
    ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
    systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
    systemctl reset-failed sifruno-broker-proof 2>/dev/null
    systemd-run --quiet --unit sifruno-broker-proof --collect \
      "$BIN/hostbroker" --state /var/lib/sifruno-broker --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
    for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
    check "the broker started" test -S "$SOCKET"
    cd "$DIR" || exit 1
    echo "$PORT" > port
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$DIR" && chmod 0755 sifruno
    restorecon -R "$DIR" 2>/dev/null
    runuser -u sifpanel -- sh -c "echo \$\$ > panel.pid; exec ./sifruno --listen 127.0.0.1:$PORT --sites-listen '' --state ./state --ui ./dist \
      --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf --mail-host mail.proof.test \
      --dns-ns1 ns1.proof.test --dns-ns2 ns2.proof.test --dns-ip 203.0.113.10 > panel.log 2>&1" \
      > /dev/null 2>&1 < /dev/null &
    # runuser stays as the panel's parent: with the ssh session's output still
    # open it would keep "start" from returning while the panel runs.
    for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$PORT/" && break; sleep 2; done
    check "the panel answers on 127.0.0.1:$PORT as sifpanel" bash -c "curl -fs -o /dev/null http://127.0.0.1:$PORT/ && [ \"\$(ps -o user= -p \$(cat $DIR/panel.pid))\" = sifpanel ]"
    api start
    fails=$((fails + $?))
    ;;
  website)
    cut -d' ' -f1-2 "$DIR/websites"
    exit 0
    ;;
  remove-dmarc)
    api remove-dmarc
    fails=$((fails + $?))
    ;;
  finish)
    if [ -s "$DIR/websites" ] && [ -s "$DIR/port" ]; then
      api finish
      fails=$((fails + $?))
    fi
    [ -s "$DIR/panel.pid" ] && kill "$(cat "$DIR/panel.pid")" 2>/dev/null
    systemctl stop sifruno-broker-proof 2>/dev/null
    if [ -e "$RESOLV" ]; then cp -a "$RESOLV" /etc/resolv.conf && rm -f "$RESOLV"; fi
    check "this VM's resolver is as it was" bash -c "! grep -qx 'options timeout:2 attempts:1' /etc/resolv.conf"
    # The customers' setup links went to this script only.
    check "no setup link or code is in the panel's log" bash -c "! grep -qE 'setup#[A-Za-z0-9_-]{20,}' '$DIR/panel.log'"
    rm -rf -- "$DIR"
    ;;
  *)
    echo "unknown step $STEP" >&2
    exit 2
    ;;
esac
echo
if [ "$fails" -eq 0 ]; then echo "RESULT ($STEP): all checks passed"; else echo "RESULT ($STEP): $fails check(s) failed"; fi
exit "$((fails > 0))"
