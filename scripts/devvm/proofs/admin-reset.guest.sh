#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh admin-reset copies it in), against
# the installed release: its own units, state folder and access key. It sets up
# an admin, resets that admin's sign-in with panelctl as an admin who lost the
# authenticator app would, sets it up again from the link, and reads who did
# what from Activity. The panel's logins and Activity from before are put back
# at the end. No link, key, token or code is printed.
set -uo pipefail

CTL=/usr/local/lib/sifruno/bin/panelctl
STATE=/var/lib/sifpanel/state
DIR="$(mktemp -d /root/admin-reset.XXXXXXXX)"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
wait_panel() { for _ in $(seq 1 90); do curl -fs -o /dev/null http://127.0.0.1:8080/ && return 0; sleep 1; done; return 1; }
put_back() {
  systemctl stop sifruno
  rm -rf -- "$STATE/operator" "$STATE/activity"
  cp -a "$DIR/operator" "$STATE/"
  if [ -e "$DIR/activity" ]; then cp -a "$DIR/activity" "$STATE/"; fi
  systemctl start sifruno
  rm -rf -- "$DIR"
}

exec 2>&1
echo "# An admin who lost the sign-in gets back in"
echo "# $(date -u +%FT%TZ)  $(cat /etc/redhat-release)  SELinux $(getenforce)  $(/usr/local/lib/sifruno/bin/sifruno --version)"
systemctl stop sifruno
cp -a "$STATE/operator" "$DIR/"
if [ -e "$STATE/activity" ]; then cp -a "$STATE/activity" "$DIR/"; fi
trap put_back EXIT
rm -f -- "$STATE/operator/"{admins,customers,sessions,tokens}.json
systemctl start sifruno
check "the installed panel answers" wait_panel
since="$(date '+%F %T')"

# panel.py keeps each session's cookie and CSRF token in memory, talks to the
# panel as a browser on the server does, and prints only results.
cat > "$DIR/panel.py" <<'PY'
import base64, hashlib, hmac, http.client, json, re, secrets, struct, subprocess, sys, time

STATE, CTL = sys.argv[1], sys.argv[2]
ORIGIN = "http://127.0.0.1:8080"
failed = 0


def check(what, ok):
    global failed
    failed += not ok
    print(("PASS  " if ok else "FAIL  ") + what, flush=True)


class Browser:
    def __init__(self, token=""):
        self.cookie, self.csrf, self.token = "", "", token

    def call(self, method, path, body=None):
        c = http.client.HTTPConnection("127.0.0.1", 8080, timeout=60)
        head = {"Origin": ORIGIN, "Content-Type": "application/json"}
        if self.token:
            head = {"Authorization": "Bearer " + self.token, "Content-Type": "application/json"}
        if self.cookie:
            head |= {"Cookie": self.cookie, "X-CSRF-Token": self.csrf}
        c.request(method, path, None if method == "GET" else json.dumps(body or {}), head)
        r = c.getresponse()
        raw = r.read()
        if r.getheader("Set-Cookie"):
            self.cookie = r.getheader("Set-Cookie").split(";")[0]
        try:
            out = json.loads(raw)
        except ValueError:
            out = {}
        if isinstance(out, dict) and out.get("csrf_token"):
            self.csrf = out["csrf_token"]
        return r.status, out


last = {}


def code(secret):
    # A code works once, so a second one in the same 30 seconds waits.
    while last.get(secret) == int(time.time()) // 30:
        time.sleep(1)
    step = last[secret] = int(time.time()) // 30
    mac = hmac.new(base64.b32decode(secret + "=" * (-len(secret) % 8)), struct.pack(">Q", step), hashlib.sha1).digest()
    at = mac[-1] & 15
    return "%06d" % ((struct.unpack(">I", mac[at:at + 4])[0] & 0x7FFFFFFF) % 1000000)


def panelctl(name, user=None):
    cmd = [CTL, "--state", STATE, "admin", "reset", "--username", name]
    if user:
        cmd = ["runuser", "-u", user, "--"] + cmd
    r = subprocess.run(cmd, capture_output=True, text=True)
    return r.returncode, r.stdout + r.stderr


def login(username, password, secret):
    b = Browser()
    return b, *b.call("POST", "/api/v1/session/login", {"username": username, "password": password, "totp_code": code(secret)})


def activity(browser):
    return browser.call("GET", "/api/v1/activity")[1].get("items") or []


print("\n## 1. Before there is an admin")
status, said = panelctl("proofadmin")
check("the reset is refused and says to set up the first admin", status == 1 and "no admin yet" in said and "setup#" not in said)

print("\n## 2. The first admin, set up with the access key")
key = Browser()
check("the access key signs in on the server", key.call("POST", "/api/v1/session/login", {"access_key": open(STATE + "/operator/access.key").read().strip()})[0] == 200)
old = key.call("POST", "/api/v1/session/setup/totp", {"username": "proofadmin"})[1]["secret"]
first = secrets.token_urlsafe(18)
check("the admin is set up", key.call("POST", "/api/v1/session/setup/admin", {"username": "proofadmin", "password": first, "totp_code": code(old)})[0] in (200, 201))
admin, status, _ = login("proofadmin", first, old)
check("the admin signs in", status == 200)
status, made = admin.call("POST", "/api/v1/session/tokens", {"name": "Proof token", "expires_in_days": 1})
token = Browser(made.get("token", ""))
check("the admin makes an API token, and it works", status in (200, 201) and token.call("GET", "/api/v1/websites/sites")[0] == 200)

print("\n## 3. Who may reset")
status, said = panelctl("nobodyhere")
check("an unknown name is refused, and the admins are named", status == 1 and "proofadmin" in said)
status, said = panelctl("proofadmin", "nobody")
check("a user who is not root is refused", status != 0 and "as root" in said and "setup#" not in said)
check("a signed-in admin cannot reset through the panel", admin.call("POST", "/api/v1/session/admins/proofadmin/reset")[0] == 403)
check("an API token cannot either", token.call("POST", "/api/v1/session/admins/proofadmin/reset")[0] in (401, 403))
check("the admin is still signed in", admin.call("GET", "/api/v1/websites/sites")[0] == 200)

print("\n## 4. The reset")
status, said = panelctl("proofadmin")
links = re.findall(r"setup#([A-Za-z0-9_-]+)", said)
print("\n".join("  " + line for line in re.sub(r"setup#\S+", "setup#[hidden]", said).splitlines()))
check("root gets one setup link", status == 0 and len(links) == 1)
check("the admin's open session is over", admin.call("GET", "/api/v1/websites/sites")[0] == 401)
check("the old password and a right code are refused", login("proofadmin", first, old)[1] == 401)
check("the API token still works", token.call("GET", "/api/v1/websites/sites")[0] == 200)
status, said = panelctl("proofadmin")
newer = re.findall(r"setup#([A-Za-z0-9_-]+)", said)
check("a second reset makes another link", status == 0 and newer != links)
subprocess.run(["systemctl", "restart", "sifruno"], check=True)
for _ in range(90):
    try:
        if Browser().call("GET", "/")[0] == 200:
            break
    except OSError:
        pass
    time.sleep(1)
check("the panel starts again with the reset pending, and the old session stays over", admin.call("GET", "/api/v1/websites/sites")[0] == 401)
listed = subprocess.run(["stat", "-c", "%U %a", STATE + "/operator/admins.json"], capture_output=True, text=True).stdout.strip()
stored = open(STATE + "/operator/admins.json").read()
check("admins.json is the panel's own, 0600, and holds no link", listed == "sifpanel 600" and newer[0] not in stored)

print("\n## 5. From the link")
back = Browser()
check("the replaced link is dead", back.call("POST", "/api/v1/session/customer-setup/begin", {"token": links[0]})[0] == 404)
status, begun = back.call("POST", "/api/v1/session/customer-setup/begin", {"token": newer[0]})
check("the link names the admin and gives a new authenticator secret", status == 200 and begun["username"] == "proofadmin" and begun["secret"] != old)
second = secrets.token_urlsafe(18)
status, _ = back.call("POST", "/api/v1/session/customer-setup/finish", {"token": newer[0], "password": second, "totp_code": code(begun["secret"])})
check("a new password and code finish it, and sign the admin in", status in (200, 201) and back.call("GET", "/api/v1/websites/sites")[0] == 200)
check("the link does not work a second time", Browser().call("POST", "/api/v1/session/customer-setup/begin", {"token": newer[0]})[0] == 404)
admin, status, _ = login("proofadmin", second, begun["secret"])
check("the new password and authenticator sign in", status == 200)

print("\n## 6. Activity says who")
status, _ = token.call("POST", "/api/v1/websites/sites/00000000000000000000000000000000/backups")
for _ in range(20):
    items = activity(admin)
    if any(i.get("token_name") for i in items):
        break
    time.sleep(1)
for i in reversed(items):
    who = "access key" if i["access_key"] else i["admin"] or i["token_name"] or i["actor"]
    print(f"  {i['operation']}: {who} ({i['status']}) {json.dumps(i['ids'])}")
resets = [i for i in items if i["operation"] == "operator-reset-admin-sign-in" and i["status"] == 200]
check("both resets are listed, by the access key, for this admin", sum(i.get("count") or 1 for i in resets) == 2 and all(i["access_key"] and "proofadmin" in i["ids"].values() for i in resets))
check("the admin's own change names the admin", any(i["admin"] == "proofadmin" and not i["token"] for i in items))
check("the API token's change names the token", any(i["token"] and i["token_name"] == "Proof token" and i["token_id"] for i in items))
check("no line holds a link or a token", not any(s in json.dumps(items) for s in links + newer + [made["token"]]))
sys.exit(min(failed, 100))
PY
python3 -I "$DIR/panel.py" "$STATE" "$CTL"
fails=$((fails + $?))
check "the journal holds no setup link" bash -c '! journalctl -u sifruno --since "$0" --no-pager | grep -q "setup#"' "$since"
check "SELinux denied the panel nothing" bash -c '! ausearch -m avc -ts recent 2>/dev/null | grep -q "comm=\"\(sifruno\|panelctl\)\""'

trap - EXIT
put_back
check "the panel is back with its logins from before" wait_panel
echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; fi
exit "$fails"
