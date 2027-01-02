#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh security-ban copies it in, with a
# release of this checkout beside it). Proves Security, Firewall and sign-in
# blocking with the real installer, units, firewalld and fail2ban, on a new
# VM: test addresses live in two network namespaces joined to the VM by a
# veth pair, so a blocked address is one of theirs and never the admin's
# SSH from the host. Prints PASS/FAIL per check, and what it read.
#   security-ban.guest.sh install     install with --panel-host 10.89.0.1 --protect-signins
#   security-ban.guest.sh panel-install  on a VM without firewalld: install without
#                                     --protect-signins, then Install on the page;
#                                     firewalld is not enabled at boot
#   security-ban.guest.sh ssh-ban     6 failed SSH sign-ins from 10.89.0.2: blocked
#   security-ban.guest.sh ssh-open    after the page's Unblock: SSH answers again
#   security-ban.guest.sh panel-ban   6 failed panel sign-ins from 10.89.0.2, Unblock
#   security-ban.guest.sh admin-safe  the admin's own address, 10.89.0.3, is never blocked
#   security-ban.guest.sh firewall    turn the firewall on while it is off; SSH answers
#   security-ban.guest.sh customer    a customer and an API token get 403 on every route
#   security-ban.guest.sh access-key  the operator access key, for the browser's part
#   security-ban.guest.sh finish      take the namespaces away
# It prints no key, password, code or token.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
NEW="$BIN/release/sifruno-linux-amd64"
DIR=/root/security-ban
KEPT="$DIR/kept.json"
STATE=/var/lib/sifpanel/state
HOST_IP=10.89.0.1
BAD_IP=10.89.0.2
ADMIN_IP=10.89.0.3
F2B=/usr/bin/fail2ban-client
FWCMD=/usr/bin/firewall-cmd
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
# reaches NS PORT: a TCP connection from namespace NS to this server's
# veth address opens within 5 seconds.
reaches() { ip netns exec "$1" timeout 5 bash -c "exec 3<>/dev/tcp/$HOST_IP/$2" 2>/dev/null; }
blocked() { ! reaches "$1" "$2"; }
not_enabled_at_boot() { [ "$(systemctl is-enabled "$1" 2>/dev/null)" != enabled ]; }
banned() { "$F2B" get "$1" banip 2>/dev/null | tr -s ' ,' '\n' | grep -qx "$2"; }
# until_true SECONDS COMMAND...: polls every second.
until_true() {
  local seconds="$1" i
  shift
  for ((i = 0; i < seconds; i++)); do
    if "$@" >/dev/null 2>&1; then return 0; fi
    sleep 1
  done
  return 1
}

namespaces() {
  ip netns list | grep -qw sifban && return 0
  ip link add sifban0 type veth peer name sifban1
  ip link add sifadm0 type veth peer name sifadm1
  ip netns add sifban
  ip netns add sifadm
  ip link set sifban1 netns sifban
  ip link set sifadm1 netns sifadm
  ip link add sifbr0 type bridge
  ip link set sifban0 master sifbr0
  ip link set sifadm0 master sifbr0
  ip addr add "$HOST_IP/24" dev sifbr0
  ip link set sifbr0 up
  ip link set sifban0 up
  ip link set sifadm0 up
  ip -n sifban addr add "$BAD_IP/24" dev sifban1
  ip -n sifadm addr add "$ADMIN_IP/24" dev sifadm1
  for ns in sifban sifadm; do
    ip -n "$ns" link set lo up
    ip -n "$ns" link set "${ns}1" up
  done
}

# The panel's API, for the checks: as the operator on loopback, as the
# admin from the admin's namespace over HTTPS, as a customer, or with a token.
install -d -m 0700 "$DIR"
cat > "$DIR/panel.py" <<'PY'
import base64, hashlib, hmac, http.client, json, os, re, secrets, ssl, struct, sys, time

KEPT, STATE, PHASE, HOST_IP = sys.argv[1:5]
failed = 0
last = {}
ROUTES = [("GET", "/api/v1/security", None), ("POST", "/api/v1/security/install", {}), ("POST", "/api/v1/security/signin-blocking", {"on": False}),
          ("POST", "/api/v1/security/unblock", {"address": "10.89.0.2", "service": "ssh"}), ("POST", "/api/v1/security/never-block", {"addresses": []}),
          ("POST", "/api/v1/security/firewall/start", {})]


def check(what, ok, why=""):
    global failed
    failed += not ok
    print(("PASS  " if ok else "FAIL  ") + what + ("" if ok or not why else " (" + str(why)[:300] + ")"), flush=True)
    return ok


class Browser:
    def __init__(self, remote=False, token=""):
        self.cookie, self.csrf, self.token, self.remote = "", "", token, remote
        self.origin = f"https://{HOST_IP}:8443" if remote else "http://127.0.0.1:8080"

    def call(self, method, path, body=None, wait=200):
        if self.remote:
            c = http.client.HTTPSConnection(HOST_IP, 8443, timeout=wait, context=ssl._create_unverified_context())
        else:
            c = http.client.HTTPConnection("127.0.0.1", 8080, timeout=wait)
        head = {"Content-Type": "application/json"}
        head |= {"Authorization": "Bearer " + self.token} if self.token else {"Origin": self.origin}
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
    while last.get(secret) == int(time.time()) // 30:
        time.sleep(1)
    step = last[secret] = int(time.time()) // 30
    mac = hmac.new(base64.b32decode(secret + "=" * (-len(secret) % 8)), struct.pack(">Q", step), hashlib.sha1).digest()
    at = mac[-1] & 15
    return "%06d" % ((struct.unpack(">I", mac[at:at + 4])[0] & 0x7FFFFFFF) % 1000000)


def operator():
    b = Browser()
    check("the access key signs in on the server", b.call("POST", "/api/v1/session/login", {"access_key": open(STATE + "/operator/access.key").read().strip()})[0] == 200)
    return b


def kept():
    with open(KEPT) as f:
        return json.load(f)


def keep(value):
    with open(os.open(KEPT, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        json.dump(value, f)


def state(b):
    status, out = b.call("GET", "/api/v1/security")
    return out if status == 200 else {}


def listed(b, address, service):
    return any(r.get("address") == address and r.get("service") == service for r in state(b).get("blocked") or [])


def wait(seconds, read):
    since = time.time()
    while time.time() - since < seconds:
        if read():
            return True
        time.sleep(2)
    return False


if PHASE == "setup":
    b = operator()
    admin = {"username": "hostadmin", "password": secrets.token_urlsafe(18)}
    admin["secret"] = b.call("POST", "/api/v1/session/setup/totp", {"username": admin["username"]})[1].get("secret", "")
    check("the first admin is set up", b.call("POST", "/api/v1/session/setup/admin", {"username": admin["username"], "password": admin["password"], "totp_code": code(admin["secret"])})[0] in (200, 201))
    keep({"admin": admin})
    s = state(b)
    check("the page says the firewall runs and blocking is on, for SSH and the panel", s.get("firewall", {}).get("running") and s.get("blocking", {}).get("on")
          and sorted(s.get("blocking", {}).get("services") or []) == ["panel", "ssh"] and sorted(s.get("blocking", {}).get("jails") or []) == ["sifruno-panel", "sifruno-sshd"], json.dumps(s)[:300])
    check("the firewall lets in what the page says it opens", all(e in (s.get("firewall", {}).get("services") or []) + (s.get("firewall", {}).get("ports") or []) for e in ["http", "https", "8443/tcp"]), json.dumps(s.get("firewall")))
    check("this server's own address on the test network is never blocked", HOST_IP in (s.get("server_addresses") or []), s.get("server_addresses"))
elif PHASE == "install":
    b = operator()
    status, out = b.call("POST", "/api/v1/security/install", {})
    check("the page starts the install of fail2ban and firewalld", status == 200 and out.get("install", {}).get("state") == "running", (status, json.dumps(out)[:300]))
    check("the install ends as installed", wait(1200, lambda: state(b).get("install", {}).get("state") == "installed"), json.dumps(state(b).get("install"))[:300])
    s = state(b)
    check("the page says fail2ban and firewalld are installed, the firewall off and blocking off", s.get("firewall", {}).get("installed") and not s.get("firewall", {}).get("running")
          and s.get("blocking", {}).get("installed") and not s.get("blocking", {}).get("on"), json.dumps(s)[:300])
elif PHASE == "ssh-listed":
    b = operator()
    check("the page lists 10.89.0.2 as blocked from SSH", wait(30, lambda: listed(b, "10.89.0.2", "ssh")), json.dumps(state(b).get("blocked"))[:300])
elif PHASE == "panel-fail":
    # From the test address: six sign-ins with a wrong password, each to a
    # login that does not exist, so no login's own limit answers first.
    b = Browser(remote=True)
    statuses = []
    for i in range(6):
        statuses.append(b.call("POST", "/api/v1/session/login", {"username": f"nobody{i}{secrets.token_hex(2)}", "password": "wrong " + secrets.token_hex(4), "totp_code": "000000"})[0])
        time.sleep(3)
    check("the panel refuses six wrong sign-ins from 10.89.0.2 (401, or no answer once blocked)", all(s in (401, 0) for s in statuses) and statuses[0] == 401, statuses)
elif PHASE == "panel-listed":
    b = operator()
    check("the page lists 10.89.0.2 as blocked from the panel", wait(30, lambda: listed(b, "10.89.0.2", "panel")), json.dumps(state(b).get("blocked"))[:300])
    status, out = b.call("POST", "/api/v1/security/unblock", {"address": "10.89.0.2", "service": "panel"})
    check("Unblock takes it off the list", status == 200 and not any(r.get("address") == "10.89.0.2" and r.get("service") == "panel" for r in out.get("blocked") or []), (status, out.get("detail")))
    status, out = b.call("POST", "/api/v1/security/unblock", {"address": "10.89.0.2", "service": "panel"})
    check("a second Unblock says it is not blocked", status == 404 and out.get("error") == "not_blocked", (status, out.get("error")))
    status, out = b.call("POST", "/api/v1/security/never-block", {"addresses": ["2001:db8::1"]})
    check("an IPv6 address for the never-block list is refused in words", status == 422 and "IPv6" in (out.get("detail") or ""), (status, out.get("detail")))
elif PHASE == "admin-on":
    # Run in the admin's namespace: the admin signs in over HTTPS from
    # 10.89.0.3 and turns blocking on, which puts that address on the list.
    a = kept()["admin"]
    b = Browser(remote=True)
    status, _ = b.call("POST", "/api/v1/session/login", {"username": a["username"], "password": a["password"], "totp_code": code(a["secret"])})
    check("the admin signs in from 10.89.0.3 over HTTPS", status == 200, status)
    status, out = b.call("POST", "/api/v1/security/signin-blocking", {"on": True})
    check("turning blocking on puts the admin's address on the never-block list", status == 200 and "10.89.0.3" in (out.get("never_block") or []) and out.get("your_address") == "10.89.0.3" and out.get("your_address_safe"), (status, out.get("never_block"), out.get("detail")))
    for i in range(6):
        b2 = Browser(remote=True)
        b2.call("POST", "/api/v1/session/login", {"username": a["username"], "password": "wrong " + secrets.token_hex(4), "totp_code": "000000"})
        time.sleep(3)
elif PHASE == "firewall":
    b = operator()
    s = state(b)
    check("the page says the firewall is off", s.get("firewall", {}).get("installed") and not s.get("firewall", {}).get("running"), json.dumps(s.get("firewall")))
    check("it says what turning it on lets in, SSH's port with it", "22/tcp" in (s.get("opens") or []) and "https" in (s.get("opens") or []), s.get("opens"))
    check("and the panel's own port, though the panel is opened by its IP address", "8443/tcp" in (s.get("opens") or []), s.get("opens"))
    status, out = b.call("POST", "/api/v1/security/firewall/start", {})
    check("Turn on answers with the firewall on", status == 200 and out.get("firewall", {}).get("running"), (status, out.get("detail")))
    check("sign-in blocking runs again with its jails", wait(30, lambda: sorted(state(b).get("blocking", {}).get("jails") or []) == ["sifruno-panel", "sifruno-sshd"]), json.dumps(state(b).get("blocking")))
    status, out = b.call("POST", "/api/v1/security/firewall/start", {})
    check("a second Turn on says it is on already", status == 409 and out.get("error") == "firewall_on", (status, out.get("error")))
elif PHASE == "customer":
    b = operator()
    domain = f"ban{secrets.token_hex(3)}.proof.test"
    status, out = b.call("POST", "/api/v1/websites/php", {"domain": domain, "php_version": "8.3", "database": "none"})
    job = out.get("job") or {}
    since = time.time()
    while job.get("state") not in ("succeeded", "failed") and job.get("id") and time.time() - since < 1500:
        time.sleep(5)
        job = b.call("GET", "/api/v1/websites/jobs/" + job["id"])[1].get("job") or job
    check(f"the website {domain} is made", job.get("state") == "succeeded", (status, job.get("state")))
    site = next((s for s in b.call("GET", "/api/v1/websites/sites")[1].get("sites") or [] if s["domain"] == domain), {})
    name = "ban" + secrets.token_hex(3)
    status, out = b.call("POST", "/api/v1/session/customers", {"username": name, "websites": [site.get("account_id", "")]})
    token = (re.findall(r"setup#([A-Za-z0-9_-]+)", out.get("setup_link", "")) or [""])[0]
    check("the admin makes a customer's login", status == 200 and token, status)
    c = Browser()
    secret = c.call("POST", "/api/v1/session/customer-setup/begin", {"token": token})[1].get("secret", "")
    password = secrets.token_urlsafe(18)
    check("the customer sets the login up", c.call("POST", "/api/v1/session/customer-setup/finish", {"token": token, "password": password, "totp_code": code(secret)})[0] in (200, 201))
    c = Browser()
    check("the customer signs in", c.call("POST", "/api/v1/session/login", {"username": name, "password": password, "totp_code": code(secret)})[0] == 200)
    answers = [(m, p, *c.call(m, p, body)) for m, p, body in ROUTES]
    check("the customer gets 403 on every route", all(s == 403 and o.get("error") == "customer_not_allowed" for _, _, s, o in answers), [(m, p, s, o.get("error")) for m, p, s, o in answers])
    status, out = b.call("POST", "/api/v1/session/tokens", {"name": "Billing", "expires_in_days": 1})
    t = Browser(token=out.get("token", ""))
    answers = [(m, p, t.call(m, p, body)[0]) for m, p, body in ROUTES]
    check("an API token gets 403 on every route", status in (200, 201) and all(s == 403 for _, _, s in answers), answers)
    s = state(b)
    check("nothing the customer or the token sent changed blocking", s.get("blocking", {}).get("on") is True, json.dumps(s.get("blocking")))
sys.exit(1 if failed else 0)
PY

panel() { python3 "$DIR/panel.py" "$KEPT" "$STATE" "$1" "$HOST_IP" || fails=$((fails + 1)); }

# fail_ssh NS: six SSH sign-ins as logins that do not exist, with no key
# and no password to offer, so each is one failure in sshd's log.
fail_ssh() {
  local i
  for i in 1 2 3 4 5 6; do
    ip netns exec "$1" timeout 15 ssh -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
      -o ConnectTimeout=5 -o PreferredAuthentications=password,keyboard-interactive "nobody$i-$RANDOM@$HOST_IP" true >/dev/null 2>&1
    sleep 1
  done
}

case "${1:-}" in
  install)
    if [ -e /usr/local/lib/sifruno ]; then
      echo "security-ban.guest.sh: Sifruno is installed in this VM already. Make a new one: vm.sh destroy, create, start." >&2
      exit 1
    fi
    namespaces
    if systemctl is-active --quiet firewalld; then echo "firewalld ran before the install"; else echo "firewalld did not run before the install"; fi
    "$NEW/install.sh" --panel-host "$HOST_IP" --protect-signins 2>&1 | tail -n 40 || fail "install.sh --protect-signins"
    check "firewalld runs and starts at boot" systemctl is-active --quiet firewalld
    check "firewalld is enabled" systemctl is-enabled --quiet firewalld
    check "fail2ban runs" until_true 60 systemctl is-active --quiet fail2ban
    check "fail2ban runs Sifruno's jails" until_true 60 bash -c "$F2B status | grep -q 'sifruno-sshd' && $F2B status | grep -q 'sifruno-panel'"
    check "the firewall lets SSH in on port 22" bash -c "$FWCMD --query-port=22/tcp || $FWCMD --query-service=ssh"
    check "SSH answers from 10.89.0.3 with the firewall on" reaches sifadm 22
    check "the panel's HTTPS port answers from 10.89.0.3" reaches sifadm 8443
    "$F2B" get sifruno-sshd ignoreip 2>/dev/null | sed 's/^/ignoreip: /'
    # fail2ban writes the network ::/0 as "::" in its answer.
    check "both jails ignore ::/0" bash -c "$F2B get sifruno-sshd ignoreip | grep -qE -- '- ::(/0)?\$' && $F2B get sifruno-panel ignoreip | grep -qE -- '- ::(/0)?\$'"
    check "and for this fail2ban that is every IPv6 address, and no IPv4 one" /usr/bin/python3 -c 'from fail2ban.server.ipdns import IPAddr
every = IPAddr("::/0")
raise SystemExit(not (IPAddr("2001:db8::5").isInNet(every) and IPAddr("fe80::1").isInNet(every)) or IPAddr("192.0.2.9").isInNet(every))'
    check "the SSH jail reads only sshd's own journal rows" bash -c "$F2B get sifruno-sshd journalmatch | grep -q 'sshd.service _COMM=sshd' && ! $F2B get sifruno-sshd journalmatch | grep -q '+ _COMM='"
    "$F2B" get sifruno-sshd journalmatch 2>/dev/null | sed 's/^/journalmatch: /'
    panel setup
    ;;
  panel-install)
    if [ -e /usr/local/lib/sifruno ]; then
      echo "security-ban.guest.sh: Sifruno is installed in this VM already. Make a new one: vm.sh destroy, create, start." >&2
      exit 1
    fi
    if rpm -q firewalld >/dev/null 2>&1; then
      echo "security-ban.guest.sh: firewalld is installed in this VM already; this phase needs a VM without it." >&2
      exit 1
    fi
    namespaces
    "$NEW/install.sh" --panel-host "$HOST_IP" 2>&1 | tail -n 20 || fail "install.sh without --protect-signins"
    panel install
    check "firewalld is installed now" rpm -q firewalld
    echo "systemctl is-enabled firewalld: $(systemctl is-enabled firewalld 2>&1)"
    check "firewalld is not enabled at boot after the page's Install" not_enabled_at_boot firewalld
    check "firewalld does not run after the page's Install" bash -c '! systemctl is-active --quiet firewalld'
    check "SSH answers from 10.89.0.3" reaches sifadm 22
    ;;
  ssh-ban)
    check "SSH answers from 10.89.0.2 before" reaches sifban 22
    fail_ssh sifban
    check "fail2ban blocks 10.89.0.2 in sifruno-sshd" until_true 30 banned sifruno-sshd "$BAD_IP"
    # fail2ban lists an address first and then runs firewall-cmd, which takes
    # seconds in a VM without KVM.
    check "SSH no longer answers 10.89.0.2" until_true 30 blocked sifban 22
    check "SSH still answers 10.89.0.3" reaches sifadm 22
    "$F2B" get sifruno-sshd banip --with-time 2>/dev/null | sed 's/^/fail2ban: /'
    panel ssh-listed
    ;;
  ssh-open)
    check "fail2ban no longer blocks 10.89.0.2" bash -c "! $F2B get sifruno-sshd banip | tr -s ' ,' '\n' | grep -qx $BAD_IP"
    check "SSH answers 10.89.0.2 again" until_true 10 reaches sifban 22
    ;;
  panel-ban)
    check "the panel answers 10.89.0.2 before" reaches sifban 8443
    ip netns exec sifban python3 "$DIR/panel.py" "$KEPT" "$STATE" panel-fail "$HOST_IP" || fails=$((fails + 1))
    journalctl -u sifruno --since -3min --no-pager -o cat | grep 'Sign-in failed' | tail -n 6 | sed 's/^/panel log: /'
    check "the panel's log names the time and the address, and no login or password" bash -c "journalctl -u sifruno --since -3min --no-pager -o cat | grep 'Sign-in failed' | grep -q '^Sign-in failed at [0-9TZ:-]* from $BAD_IP\$' && ! journalctl -u sifruno --since -3min --no-pager -o cat | grep -q 'nobody[0-9]'"
    check "fail2ban blocks 10.89.0.2 in sifruno-panel" until_true 30 banned sifruno-panel "$BAD_IP"
    check "the panel no longer answers 10.89.0.2" until_true 30 blocked sifban 8443
    check "SSH still answers 10.89.0.2 (only the panel's port is closed to it)" reaches sifban 22
    panel panel-listed
    check "the panel answers 10.89.0.2 again" until_true 10 reaches sifban 8443
    ;;
  admin-safe)
    ip netns exec sifadm python3 "$DIR/panel.py" "$KEPT" "$STATE" admin-on "$HOST_IP" || fails=$((fails + 1))
    sleep 20
    check "fail2ban does not block the admin's address 10.89.0.3" bash -c "! $F2B get sifruno-panel banip | tr -s ' ,' '\n' | grep -qx $ADMIN_IP"
    check "the panel still answers 10.89.0.3" reaches sifadm 8443
    check "10.89.0.3 is in fail2ban's ignore list" bash -c "$F2B get sifruno-panel ignoreip | grep -q $ADMIN_IP"
    ;;
  firewall)
    systemctl stop firewalld
    check "firewalld is stopped for the test" bash -c "! systemctl is-active --quiet firewalld"
    panel firewall
    check "firewalld runs again" systemctl is-active --quiet firewalld
    check "SSH answers from 10.89.0.3 with the firewall on again" reaches sifadm 22
    check "the firewall lets SSH in on port 22" bash -c "$FWCMD --query-port=22/tcp || $FWCMD --query-service=ssh"
    ;;
  customer) panel customer ;;
  access-key) cat -- "$STATE/operator/access.key" ;;
  finish)
    ip netns del sifban 2>/dev/null
    ip netns del sifadm 2>/dev/null
    ip link del sifbr0 2>/dev/null
    ip link del sifban0 2>/dev/null
    ip link del sifadm0 2>/dev/null
    rm -rf -- "$DIR"
    echo "the test namespaces are gone; Sifruno, firewalld and fail2ban stay installed on this VM"
    ;;
  *) echo "usage: security-ban.guest.sh install|panel-install|ssh-ban|ssh-open|panel-ban|admin-safe|firewall|customer|access-key|finish" >&2; exit 2 ;;
esac
[ "$fails" -eq 0 ]
