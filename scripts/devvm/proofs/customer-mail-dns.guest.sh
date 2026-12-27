#!/usr/bin/env bash
# A customer's own login runs the DNS records and the email of its website,
# guest side (proof.sh customer-mail-dns copies it in). Runs as root in the
# dev VM:  customer-mail-dns.guest.sh DIR PORT
# DIR holds the panel (sifruno, dist.tgz, state.tgz). It listens on
# 127.0.0.1:PORT as sifpanel, with the broker, the PowerDNS that proof.sh dns
# installed and the Stalwart that proof.sh email installed. An admin makes two
# websites, turns DNS and email on for both and makes a login for the first.
# Everything after that goes through that login's own session; dig and a mail
# program (email.client.py) look whether it is so. The names are under
# proof.test and the addresses are documentation ones: no mail and no question
# leaves the VM. Prints PASS/FAIL per check. No password, code or setup link
# is printed.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

DIR="${1:?usage: customer-mail-dns.guest.sh DIR PORT}"
PORT="${2:?usage: customer-mail-dns.guest.sh DIR PORT}"
BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
LSWS=/usr/local/lsws
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
cleanup() {
  [ -n "${panel:-}" ] && kill "$panel" 2>/dev/null
  systemctl stop sifruno-broker-proof 2>/dev/null
  rm -rf -- "$DIR" "$WORK"
}

exec 2>&1
echo "# A customer's own login: DNS records and email of its website"
echo "# $(date -u +%FT%TZ)  $(cat /etc/almalinux-release)  $(rpm -q pdns)  $(/usr/local/bin/stalwart --version 2>/dev/null | head -1)  SELinux $(getenforce)"
for service in pdns stalwart; do
  if ! systemctl is-active --quiet "$service"; then
    fail "$service runs: run proof.sh dns and proof.sh email first, they install it"
    exit 1
  fi
done
WORK="$(mktemp -d /root/customer-mail-dns.XXXXXX)"
trap cleanup EXIT

echo
echo "## 1. The broker and the panel"
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state /var/lib/sifruno-broker --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
check "the broker started" test -S "$SOCKET"
cd "$DIR" || exit 1
tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$DIR" && chmod 0755 sifruno
restorecon -R "$DIR" 2>/dev/null
runuser -u sifpanel -- sh -c "echo \$\$ > panel.pid; exec ./sifruno --listen 127.0.0.1:$PORT --sites-listen '' --state ./state --ui ./dist \
  --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf --mail-host mail.proof.test \
  --dns-ns1 ns1.proof.test --dns-ns2 ns2.proof.test --dns-ip 203.0.113.10 > panel.log 2>&1" &
for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$PORT/" && break; sleep 2; done
panel="$(cat panel.pid)"
check "the panel answers on 127.0.0.1:$PORT as sifpanel" bash -c "curl -fs -o /dev/null http://127.0.0.1:$PORT/ && [ \"\$(ps -o user= -p $panel)\" = sifpanel ]"

cat > "$WORK/customer.py" <<'PY'
import base64, hashlib, hmac, http.client, json, re, secrets, struct, subprocess, sys, time

DIR, PORT, WORK, CLIENT = sys.argv[1], int(sys.argv[2]), sys.argv[3], sys.argv[4]
ADDRESS = "203.0.113.10"
RUN = str(int(time.time()))[-5:]
A, B = f"cma{RUN}.proof.test", f"cmb{RUN}.proof.test"
SITES = "/api/v1/websites/sites/"
failed = 0
last = {}


def check(what, ok, why=""):
    global failed
    failed += not ok
    print(("PASS  " if ok else "FAIL  ") + what + ("" if ok or not why else " (" + str(why)[:300] + ")"), flush=True)
    return ok


class Browser:
    def __init__(self):
        self.cookie, self.csrf = "", ""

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


def dig(name, kind):
    out = subprocess.run(["dig", "+norecurse", "+short", "+time=5", "+tries=2", "@127.0.0.1", name, kind], capture_output=True, text=True).stdout
    lines = [re.sub(r'^"|"$', "", line.replace('" "', "")).replace("\\;", ";") for line in out.splitlines()]
    return sorted(lines)


def mail(*args):
    """The mail program: exit status and what it printed."""
    r = subprocess.run(["python3", "-I", CLIENT, "--host", "mail.proof.test", *args], capture_output=True, text=True, timeout=300)
    return r.returncode, (r.stdout + r.stderr).strip()


def password(name):
    """A new password: the word, and the file the mail program reads it from."""
    word = secrets.token_urlsafe(18).replace("-", "x").replace("_", "y")
    with open(f"{WORK}/{name}", "w") as f:
        f.write(word)
    return word, f"{WORK}/{name}"


def reads(user, file, subject, seconds=90):
    """The mailbox has a message with the subject before that many seconds."""
    since = time.time()
    while True:
        status, out = mail("read", user, file)
        if status == 0 and subject in out:
            return True, out
        if time.time() - since > seconds:
            return False, out
        time.sleep(3)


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


class Website:
    """One website, as one session sees and changes it."""

    def __init__(self, browser, account):
        self.browser, self.at = browser, SITES + account

    def dns(self):
        return self.browser.call("GET", self.at + "/dns")[1]

    def email(self):
        return self.browser.call("GET", self.at + "/email")[1]

    def record(self, name, kind, values, ttl=300, serial=None):
        zone = self.dns()
        body = {"expected_revision": zone.get("revision", 0), "expected_serial": zone.get("serial", 0) if serial is None else serial, "name": name, "type": kind}
        if values:
            body |= {"ttl": ttl, "values": values}
        return self.browser.call("POST", self.at + "/dns/records", body)

    def mail(self, action, **body):
        now = self.email()
        if action in ("mailboxes/delete", "forwarders/change", "forwarders/delete", "catch-all"):
            body["expected_version"] = now.get("version", "")
        if action == "dns":
            body["expected_serial"] = now["dns"].get("serial", 0)
        return self.browser.call("POST", f"{self.at}/email/{action}", {"expected_revision": now.get("revision", 0)} | body)


admin = Browser()
check("the access key signs in on the server", admin.call("POST", "/api/v1/session/login", {"access_key": open(DIR + "/state/operator/access.key").read().strip()})[0] == 200)
secret = admin.call("POST", "/api/v1/session/setup/totp", {"username": "hostadmin"})[1].get("secret", "")
word = secrets.token_urlsafe(18)
check("the first admin is set up", admin.call("POST", "/api/v1/session/setup/admin", {"username": "hostadmin", "password": word, "totp_code": code(secret)})[0] in (200, 201))
admin = Browser()
status, out = admin.call("POST", "/api/v1/session/login", {"username": "hostadmin", "password": word, "totp_code": code(secret)})
check("the admin signs in", status == 200, (status, said(out)))
a_id, b_id = make(admin, A), make(admin, B)
a_admin, b_admin = Website(admin, a_id), Website(admin, b_id)
for domain, site in ((A, a_admin), (B, b_admin)):
    status, out = admin.call("POST", site.at + "/dns/enable", {"expected_revision": site.dns().get("revision")})
    check(f"and hosts the DNS zone of {domain}", status == 200 and dig(domain, "A") == [ADDRESS], (status, said(out), dig(domain, "A")))
    status, out = site.mail("enable", allowance_mb=200)
    check(f"and turns email on for {domain}, 200 MiB", status == 200 and site.email().get("hosted") is True, (status, said(out)))
box_word, box_file = password("box")
status, out = b_admin.mail("mailboxes", name="box", password=box_word, quota_mb=50)
check(f"and makes the mailbox box@{B}", status == 200, (status, said(out)))
status, out = admin.call("POST", "/api/v1/session/customers", {"username": f"cust{RUN}", "websites": [a_id]})
token = (re.findall(r"setup#([A-Za-z0-9_-]+)", out.get("setup_link", "")) or [""])[0]
check(f"and makes a customer's login for {A}", status == 200 and bool(token), (status, said(out)))
him = Browser()
secret = him.call("POST", "/api/v1/session/customer-setup/begin", {"token": token})[1].get("secret", "")
word = secrets.token_urlsafe(18)
status, out = him.call("POST", "/api/v1/session/customer-setup/finish", {"token": token, "password": word, "totp_code": code(secret)})
check("the customer sets the login up", status in (200, 201), (status, said(out)))
him = Browser()
status, out = him.call("POST", "/api/v1/session/login", {"username": f"cust{RUN}", "password": word, "totp_code": code(secret)})
check("and signs in with it", status == 200, (status, said(out)))
seen = [s["domain"] for s in him.call("GET", "/api/v1/websites/sites")[1].get("sites") or []]
check("the customer sees its own website and no other", seen == [A], seen)
a, b = Website(him, a_id), Website(him, b_id)

print("\n## 2. The customer's DNS records, each read back with dig")
zone = a.dns()
sets = {(r["name"], r["type"]): r for r in zone.get("record_sets") or []}
check("the customer lists the zone's records", zone.get("hosted") is True and sets.get(("@", "A"), {}).get("values") == [ADDRESS], sorted(sets))
for name, kind, values in (
    ("shop", "A", ["198.51.100.20"]),
    ("shop", "AAAA", ["2001:db8::20"]),
    ("docs", "CNAME", ["pages.example.net"]),
    ("lists", "MX", ["10 mx1.example.net", "20 mx2.example.net"]),
    ("@", "TXT", ["proof=\"quoted\"; and more"]),
):
    status, out = a.record(name, kind, values)
    want = sorted(v + "." if kind in ("CNAME", "MX") else v.replace('"', '\\"') if kind == "TXT" else v for v in values)
    got = dig(A if name == "@" else f"{name}.{A}", kind)
    print(f"  {name} {kind}: {got}")
    check(f"adds {kind} at {name}", status == 200 and got == want, (status, said(out), got, want))
status, out = a.record("shop", "A", ["198.51.100.21", "198.51.100.22"], 600)
check("changes the address", status == 200 and dig(f"shop.{A}", "A") == ["198.51.100.21", "198.51.100.22"], (status, said(out)))
status, out = a.record("shop", "A", None)
check("and deletes it, and the other type at that name stays", status == 200 and dig(f"shop.{A}", "A") == [] and dig(f"shop.{A}", "AAAA") == ["2001:db8::20"], (status, said(out)))
recent = a.dns().get("recent") or []
check("the changes are listed as the customer's own", len(recent) >= 7 and all(e["actor"] == "you" for e in recent[-7:]), [e.get("actor") for e in recent])

print("\n## 3. What the customer may not do with DNS")
serial = dig(A, "SOA")
for what, name, kind, values in (
    ("point the domain somewhere else", "@", "A", ["198.51.100.66"]),
    ("point www somewhere else", "www", "A", ["198.51.100.66"]),
    ("delete the domain's address", "@", "A", None),
):
    status, out = a.record(name, kind, values)
    check(f"{what}: {said(out)[:90]}", status == 409, status)
status, out = a.record("late", "A", ["198.51.100.30"], serial=a.dns().get("serial", 0) - 1)
check(f"change an outdated page: {said(out)[:90]}", status == 409, status)
for action in ("enable", "disable", "sign", "unsign", "nameservers"):
    status, _ = him.call("POST", a.at + "/dns/" + action, {"expected_revision": a.dns().get("revision"), "expected_serial": a.dns().get("serial")})
    check(f"use the admin's own action {action} (403)", status == 403, status)
check("its zone is as it was", dig(A, "SOA") == serial, (serial, dig(A, "SOA")))
serial, zone = dig(B, "SOA"), b_admin.dns()
check(f"read the zone of {B} (404)", him.call("GET", b.at + "/dns")[0] == 404)
status, _ = him.call("POST", b.at + "/dns/records", {"expected_revision": zone["revision"], "expected_serial": zone["serial"], "name": "in", "type": "A", "ttl": 300, "values": ["198.51.100.66"]})
check(f"write a record into it (404), and it is as it was", status == 404 and dig(B, "SOA") == serial and dig(f"in.{B}", "A") == [], status)

print("\n## 4. The customer's mailboxes, used by a mail program")
info, info_file = password("info")
status, out = a.mail("mailboxes", name="info", password=info, quota_mb=50)
boxes = {m["name"]: m["quota_mb"] for m in a.email().get("mailboxes") or []}
check("makes a mailbox with a password and a size", status == 200 and boxes == {"info": 50}, (status, said(out), boxes))
status, out = mail("deliver", "anna@outside.example.com", f"info@{A}", "--subject", "from outside")
ok, out2 = reads(f"info@{A}", info_file, "from outside")
check("mail from another server arrives in it", status == 0 and ok, (out, out2))
status, out = mail("submit", f"info@{A}", info_file, f"box@{B}", "--subject", "to the other website")
ok, out2 = reads(f"box@{B}", box_file, "to the other website")
check(f"and mail sent from it arrives at box@{B}", status == 0 and ok, (out, out2))
fresh, fresh_file = password("fresh")
status, out = a.mail("mailboxes/password", name="info", password=fresh)
old, new = mail("read", f"info@{A}", info_file)[0], mail("read", f"info@{A}", fresh_file)[0]
check("gives it another password: the old one stops and the new one works", (status, old, new) == (200, 1, 0), (status, said(out), old, new))
status, out = a.mail("mailboxes/quota", name="info", quota_mb=120)
boxes = {m["name"]: m["quota_mb"] for m in a.email().get("mailboxes") or []}
check("gives it another size", status == 200 and boxes == {"info": 120}, (status, said(out), boxes))
status, out = a.mail("mailboxes", name="big", password=password("big")[0], quota_mb=100)
check(f"but not more than the website's 200 MiB: {said(out)[:90]}", status in (409, 422), status)
status, out = a.mail("mailboxes", name="weak", password="password1", quota_mb=10)
check(f"nor a password that is easy to guess: {said(out)[:90]}", status in (409, 422), status)
status, out = a.mail("forwarders", name="team", to=[f"info@{A}", f"box@{B}"])
mail("deliver", "anna@outside.example.com", f"team@{A}", "--subject", "to the team")
ok = [reads(f"info@{A}", fresh_file, "to the team")[0], reads(f"box@{B}", box_file, "to the team")[0]]
check("makes a forwarder, and its mail arrives at both addresses", status == 200 and ok == [True, True], (status, said(out), ok))
status, out = a.mail("catch-all", name="info")
mail("deliver", "anna@outside.example.com", f"nobody-{RUN}@{A}", "--subject", "to nobody")
ok = reads(f"info@{A}", fresh_file, "to nobody")[0]
check("makes it the catch-all, and mail for an address that does not exist arrives", status == 200 and ok, (status, said(out)))

print("\n## 5. The DNS records the domain's mail needs")
before = {(r["name"], r["type"]): r["state"] for r in a.email().get("records") or []}
print("  before:", ", ".join(f"{n} {t} {s}" for (n, t), s in before.items()))
check("the customer sees that they are not there yet", len(before) >= 4 and "ok" not in before.values(), before)
status, out = a.mail("dns")
after = {(r["name"], r["type"]): r["state"] for r in a.email().get("records") or []}
print("  after:", ", ".join(f"{n} {t} {s}" for (n, t), s in after.items()))
check("writes them, and each one is there", status == 200 and set(after) == set(before) and set(after.values()) == {"ok"}, (status, said(out), after))
keys = [n for n, t in after if "_domainkey" in n]
txt = dig(A, "TXT")
check("dig reads MX, SPF, DKIM and DMARC", dig(A, "MX") == ["10 mail.proof.test."] and any(t.startswith("v=spf1 ") for t in txt) and bool(keys) and all("p=" in "".join(dig(f"{k}.{A}", "TXT")) for k in keys) and "".join(dig("_dmarc." + A, "TXT")).startswith("v=DMARC1"), (dig(A, "MX"), txt, keys))
check("and the customer's own text record is still beside SPF", len(txt) == 2, txt)

print("\n## 6. What the customer may not do with email")
for action, body in (("enable", {"allowance_mb": 9000}), ("allowance", {"allowance_mb": 9000}), ("disable", {"domain": A}), ("move/look", {}), ("move/mailboxes", {})):
    status, _ = him.call("POST", f"{a.at}/email/{action}", {"expected_revision": a.email().get("revision")} | body)
    check(f"use the admin's own action {action} (403)", status == 403, status)
there = b_admin.email()
check(f"read the email of {B} (404)", him.call("GET", b.at + "/email")[0] == 404)
for action, body in (("mailboxes", {"name": "in", "password": password("in")[0], "quota_mb": 10}), ("mailboxes/password", {"name": "box", "password": password("in")[0]}), ("mailboxes/delete", {"name": "box", "expected_version": there.get("version", "")}), ("catch-all", {"name": "box", "expected_version": there.get("version", "")})):
    status, _ = him.call("POST", f"{b.at}/email/{action}", {"expected_revision": there.get("revision")} | body)
    check(f"use {action} there (404)", status == 404, status)
now = b_admin.email()
check("the other website's email is as it was, and its password works", now.get("version") == there.get("version") and mail("read", f"box@{B}", box_file)[0] == 0)

print("\n## 7. Taking it down, by the customer and then by the admin")
status, out = a.mail("catch-all", name="")
check("the customer turns the catch-all off", status == 200, (status, said(out)))
status, out = a.mail("forwarders/delete", name="team")
check("and deletes the forwarder", status == 200, (status, said(out)))
status, out = a.mail("mailboxes/delete", name="info")
left = a.email()
check("and the mailbox, and nobody signs in to it any more", status == 200 and not left.get("mailboxes") and mail("read", f"info@{A}", fresh_file)[0] == 1, (status, said(out)))
b_admin.mail("mailboxes/delete", name="box")
for domain, site in ((A, a_admin), (B, b_admin)):
    status, out = site.mail("disable", domain=domain)
    check(f"the admin turns email off for {domain}", status == 200, (status, said(out)))
    zone = site.dns()
    status, out = admin.call("POST", site.at + "/dns/disable", {"expected_revision": zone.get("revision"), "expected_serial": zone.get("serial")})
    check("and DNS hosting", status == 200, (status, said(out)))
    status, out = admin.call("POST", site.at + "/delete", {"confirm_domain": domain, "expected_revision": site.dns().get("revision")})
    check("and deletes the website", 200 <= status < 300, (status, said(out)))
sys.exit(min(failed, 100))
PY
python3 -I "$WORK/customer.py" "$DIR" "$PORT" "$WORK" "$BIN/email.client.py"
fails=$((fails + $?))

echo
echo "## 8. The passwords"
for name in box info fresh big in; do
  if [ ! -s "$WORK/$name" ]; then fail "the password file $name is there to look for"; continue; fi
  check "the password $name is nowhere in the panel's state or log, nor in the broker's journal" bash -c \
    "! grep -rqF -f '$WORK/$name' '$DIR/state' '$DIR/panel.log' && ! grep -qF -f '$WORK/$name' <<<\"\$(journalctl -u sifruno-broker-proof -b --no-pager -o cat)\""
done

echo
if [ "$fails" -eq 0 ]; then echo "RESULT: all checks passed"; else echo "RESULT: $fails check(s) failed"; fi
exit "$((fails > 0))"
