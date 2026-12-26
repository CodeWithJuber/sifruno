#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh panelctl-websites copies it in):
#   panelctl-websites.guest.sh DIR
# A panel with new state in DIR and the real broker. Whoever runs the server
# then does with panelctl what the Websites page does: makes a PHP website and
# waits for it, lists it, backs it up to the stand-in storage, restores it,
# suspends it, lets it answer again, deletes it, and is refused what the panel
# refuses. A customer gets a login for it the same way, sets it up and signs in
# as the panel's pages do. No password, key or setup link is printed or passed
# as an argument.
set -uo pipefail

dir="$1"
BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
STORE_USER=sifbackup
STORE_HOME=/srv/sifruno-backup-target
RUNID="$(date +%s)"
DOMAIN="ctl${RUNID: -6}.proof.test"
REPO="$STORE_HOME/restic-panelctl-$RUNID"
PORT=18093
PANEL="http://127.0.0.1:$PORT"
CTL=("$BIN/panelctl" --state "$dir/state" --panel-url "$PANEL")
WORK="$(mktemp -d /root/panelctl-proof.XXXXXXXX)"
chmod 0700 "$WORK"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
# ctl NAME ARGS...: run panelctl, show what it said, keep it in $WORK/NAME.
# GROUP says which of its commands. A setup link is kept and not shown.
GROUP=websites
ctl() {
  local name="$1" status
  shift
  echo "\$ panelctl $GROUP $*"
  "${CTL[@]}" "$GROUP" "$@" > "$WORK/$name" 2>&1
  status=$?
  sed -E 's/^/  /; s/#[A-Za-z0-9_-]{43}/#(kept out of this file)/' "$WORK/$name"
  echo "  (exit $status)"
  return "$status"
}
# refused NAME WORDS ARGS...: exit 1, saying WORDS.
refused() {
  local name="$1" words="$2" status
  shift 2
  ctl "$name" "$@"
  status=$?
  if [ "$status" = 1 ] && grep -qF -- "$words" "$WORK/$name"; then pass "refused: $words"; else fail "refused: $words"; fi
}
# api METHOD PATH: the operator's session, for what panelctl does not do. The
# body comes on stdin; the key never becomes an argument.
api() {
  curl -s --max-time 200 -b "$WORK/jar" -X "$1" -H "Origin: $PANEL" -H "@$WORK/csrf" -H 'Content-Type: application/json' --data-binary @- "$PANEL$2"
}
# absent PATTERNS FILE...: no line of the files holds one. A file that cannot
# be read fails it, as grep's exit 2 does. It is run through check.
# shellcheck disable=SC2317
absent() { [ -s "$1" ] || return 1; grep -qF -f "$@"; [ $? = 1 ]; }
field() { python3 -I -c "import json,sys; v=json.load(sys.stdin); print($1)"; }
# shellcheck disable=SC2317 # called by the EXIT trap below
finish() {
  pkill -x sifruno
  for _ in $(seq 1 60); do pgrep -x sifruno >/dev/null || break; sleep 1; done
  systemctl stop sifruno-broker-proof 2>/dev/null
  rm -rf -- "$WORK" "$dir" "$REPO"
}
trap finish EXIT

echo "# guest: $(cat /etc/almalinux-release), kernel $(uname -r), SELinux $(getenforce)"
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
pkill -x sifruno
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
for _ in $(seq 1 120); do [ -S "$SOCKET" ] && break; sleep 1; done
check "the broker runs" test -S "$SOCKET"
cd "$dir" || exit 1
tar -xzf dist.tgz && chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno
restorecon -R "$dir" 2>/dev/null
runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$PORT --sites-listen '' --state ./state --ui ./dist \
  --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf >> panel.log 2>&1 &"
for _ in $(seq 1 90); do curl -fs -o /dev/null "$PANEL/" && break; sleep 2; done
check "the panel answers" curl -fs -o /dev/null "$PANEL/"
[ "$fails" = 0 ] || { tail -5 panel.log; exit 1; }

echo "## A new panel has no websites"
ctl list-before list
check "the list says there are none" grep -q '^There are no websites' "$WORK/list-before"

echo "## Make a PHP website with a database and wait for it"
(umask 077; head -c 24 /dev/urandom | base64 | tr -d '/+=' > "$WORK/dbpass")
check "the database password is 20 characters or more" test "$(wc -c < "$WORK/dbpass")" -ge 21
# While it runs, keep every process's arguments.
( while :; do cat /proc/[0-9]*/cmdline 2>/dev/null | tr '\0' ' '; echo; sleep 0.2; done > "$WORK/cmdlines" ) &
sampler=$!
ctl create create --domain "$DOMAIN" --type php --php 8.3 --database-password-file "$WORK/dbpass" --wait
status=$?
kill "$sampler"; wait "$sampler" 2>/dev/null
check "create --wait exits 0" test "$status" = 0
check "it says the website is ready" grep -q '^The website is ready: http' "$WORK/create"
for step in 'Create the hosting account' 'Put the site live with PHP' 'Create the database' 'Add a placeholder page'; do
  check "the step \"$step\" is said done, once" test "$(grep -c "^$step: done" "$WORK/create")" = 1
done
check "the sample saw the command's arguments" grep -q "websites create --domain $DOMAIN" "$WORK/cmdlines"
check "no process had the password in its arguments" absent "$WORK/dbpass" "$WORK/cmdlines"
check "the panel keeps the job" grep -qF "$DOMAIN" "$dir/state/wizard/jobs.json"
check "the password is in no output, job record or panel log" absent "$WORK/dbpass" "$WORK/create" "$dir/state/wizard/jobs.json" "$dir/panel.log"
job="$(sed -n 's/.*Job ID: \([0-9a-f]\{32\}\)$/\1/p' "$WORK/create")"
ctl job job --id "$job"
check "job --id says it succeeded" grep -qxF "$DOMAIN: succeeded" "$WORK/job"

echo "## It answers"
page=""
for _ in $(seq 1 30); do
  page="$(curl -s --max-time 10 -H "Host: $DOMAIN" http://127.0.0.1/)"
  grep -q 'This website is ready' <<< "$page" && break
  sleep 2
done
check "http://$DOMAIN/ serves the new website's page" grep -q 'This website is ready' <<< "$page"

echo "## It is listed"
ctl list list
check "the list shows it, php and active on PHP 8.3" grep -Eq "^$DOMAIN +php +active +8\.3 " "$WORK/list"
"${CTL[@]}" websites list --json > "$WORK/list.json"
check "--json gives the same website" test "$(field "[s['php_version'] for s in v['sites'] if s['domain']=='$DOMAIN']" < "$WORK/list.json")" = "['8.3']"

echo "## Refused, each in the panel's words"
refused again 'already belongs to the hosting account' create --domain "$DOMAIN" --type php --php 8.3
refused bad 'must be a lowercase domain name' create --domain 'Bad_Domain' --type php --php 8.3
refused unknown 'No website has the domain' backup --domain "no-$DOMAIN"
install -m 0644 "$WORK/dbpass" "$WORK/open-pass"
refused open 'chmod 600' create --domain "open-$DOMAIN" --type php --php 8.3 --database-password-file "$WORK/open-pass"
"${CTL[@]}" websites list --json > "$WORK/list.json"
check "the refusals made no website" test "$(field "[s['domain'] for s in v['sites']]" < "$WORK/list.json")" = "['$DOMAIN']"

echo "## Back it up to the stand-in storage"
printf '{"access_key":"%s"}' "$(cat "$dir/state/operator/access.key")" |
  curl -s -c "$WORK/jar" -H "Origin: $PANEL" -H 'Content-Type: application/json' --data-binary @- "$PANEL/api/v1/session/login" |
  field '"X-CSRF-Token: " + v["csrf_token"]' > "$WORK/csrf"
id "$STORE_USER" >/dev/null 2>&1 || useradd --home-dir "$STORE_HOME" --create-home --shell /sbin/nologin "$STORE_USER"
chmod 0700 "$STORE_HOME"
# proof.sh backups installs restic where the VM has none.
key="$(curl -s -b "$WORK/jar" "$PANEL/api/v1/websites/backup-storage" | field 'v["public_key"] if v["ready"] else ""')"
check "restic and the broker's backup key are there (run proof.sh backups first)" grep -q '^ssh-ed25519 ' <<< "$key"
printf 'restrict %s\n' "$key" > "/etc/sifruno/ssh/authorized_keys/$STORE_USER"
chown "root:$STORE_USER" "/etc/sifruno/ssh/authorized_keys/$STORE_USER"
chmod 0640 "/etc/sifruno/ssh/authorized_keys/$STORE_USER"
restorecon "/etc/sifruno/ssh/authorized_keys/$STORE_USER" 2>/dev/null
known="$(ssh-keyscan -t ed25519 -p 22 127.0.0.1 2>/dev/null)"
saved="$(python3 -I -c 'import json,sys; print(json.dumps({"host":"127.0.0.1","port":22,"user":sys.argv[1],"path":sys.argv[2],"known_hosts":sys.argv[3]}))' "$STORE_USER" "$REPO" "$known" |
  api POST /api/v1/websites/backup-storage | field 'v.get("configured", False)')"
check "the backup storage is set up" test "$saved" = True
ctl backup backup --domain "$DOMAIN" --wait
status=$?
check "backup --wait exits 0" test "$status" = 0
check "it says the website was backed up" grep -q 'were backed up' "$WORK/backup"
ctl backups backups --domain "$DOMAIN"
check "backups lists a backup with its id" grep -Eq ' [0-9a-f]{64}$' "$WORK/backups"

echo "## Restore it from that backup"
user="$("${CTL[@]}" websites list --json | field "[s['username'] for s in v['sites'] if s['domain']=='$DOMAIN'][0]")"
snapshot="$(sed -n 's/.* \([0-9a-f]\{64\}\)$/\1/p' "$WORK/backups" | head -1)"
site() { curl -s --max-time 10 -o "$WORK/page" -w '%{http_code}' -H "Host: $DOMAIN" http://127.0.0.1/; }
# shows WORDS: the website's page comes to hold them. PHP and the web server
# take a change over a moment later.
# shellcheck disable=SC2317
shows() {
  for _ in $(seq 1 30); do [ "$(site)" = 200 ] && grep -q -- "$1" "$WORK/page" && return 0; sleep 2; done
  return 1
}
runuser -u "$user" -- sh -c "echo broken > /home/$user/public_html/index.php; echo later > /home/$user/public_html/later.txt"
check "the website's page is spoiled" shows '^broken$'
refused unconfirmed 'Give --confirm' restore --domain "$DOMAIN" --backup "$snapshot" --what files
refused nobackup 'Nothing was done' restore --domain "$DOMAIN" --backup "$snapshot" --what files --confirm "www.$DOMAIN"
check "neither changed the page" shows '^broken$'
ctl restore restore --domain "$DOMAIN" --backup "$snapshot" --what both --confirm "$DOMAIN" --wait
check "restore --wait exits 0" test $? = 0
check "the page is the backup's again" shows 'This website is ready'
check "a file made since the backup stays" test -f "/home/$user/public_html/later.txt"
ctl backups2 backups --domain "$DOMAIN"
check "the website as it was before the restore is a backup too" test "$(grep -Ec ' [0-9a-f]{64}$' "$WORK/backups2")" = 2
check "backups says how the restore ended" grep -q '^Last restore succeeded' "$WORK/backups2"

echo "## Suspend it, and let it answer again"
ctl suspend suspend --domain "$DOMAIN" --reason 'Invoice 1042 is unpaid'
check "suspend exits 0" test $? = 0
ctl suspended list
check "the list says suspended" grep -Eq "^$DOMAIN +php +suspended " "$WORK/suspended"
check "the panel keeps the reason" test "$("${CTL[@]}" websites list --json | field "[s['suspension']['reason'] for s in v['sites'] if s['domain']=='$DOMAIN']")" = "['Invoice 1042 is unpaid']"
served=1
for _ in $(seq 1 30); do code="$(site)"; [ "$code" != 200 ] && { served=0; break; }; sleep 2; done
echo "  a visitor gets HTTP $code"
check "a visitor does not get the website" test "$served" = 0
check "nor any of its words" test "$(grep -c 'This website is ready' "$WORK/page")" = 0
ctl resume resume --domain "$DOMAIN"
check "resume exits 0" test $? = 0
check "the website answers again" shows 'This website is ready'
ctl again2 resume --domain "$DOMAIN"
check "a resume of an active website changes nothing and exits 0" grep -q 'is not suspended' "$WORK/again2"

echo "## A second website, and a customer for both"
SECOND="two-$DOMAIN"
ctl second create --domain "$SECOND" --type php --php 8.3 --wait
check "the second website is made" test $? = 0
# customer.py VERB: what a customer's browser sends. The password, the
# authenticator's secret and the session stay in a file of $WORK.
cat > "$WORK/customer.py" <<'PY'
import base64, hashlib, hmac, http.cookiejar, json, os, re, secrets, struct, sys, time, urllib.error, urllib.request
work, panel, verb = sys.argv[1], sys.argv[2], sys.argv[3]
kept = os.path.join(work, "customer.json")
state = json.load(open(kept)) if os.path.exists(kept) else {}
jar = http.cookiejar.LWPCookieJar(os.path.join(work, "customer.jar"))
if os.path.exists(jar.filename):
    jar.load(ignore_discard=True)
browser = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
def call(method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    request = urllib.request.Request(panel + path, data, {"Origin": panel, "Content-Type": "application/json"}, method=method)
    try:
        with browser.open(request, timeout=120) as answer:
            return answer.status, json.load(answer)
    except urllib.error.HTTPError as answer:
        return answer.code, {}
def code():
    # A code works once: wait for one that was not used yet.
    while int(time.time()) // 30 <= state.get("step", 0):
        time.sleep(1)
    state["step"] = int(time.time()) // 30
    key = base64.b32decode(state["secret"] + "=" * (-len(state["secret"]) % 8))
    digest = hmac.new(key, struct.pack(">Q", state["step"]), hashlib.sha1).digest()
    at = digest[-1] & 15
    return "%06d" % ((struct.unpack(">I", digest[at:at + 4])[0] & 0x7FFFFFFF) % 1000000)
if verb == "setup":
    token = re.search(r"/setup#([A-Za-z0-9_-]{43})", open(sys.argv[4]).read()).group(1)
    status, begun = call("POST", "/api/v1/session/customer-setup/begin", {"token": token})
    if status == 200:
        state = {"username": begun["username"], "secret": begun["secret"], "password": secrets.token_urlsafe(18)}
        status, _ = call("POST", "/api/v1/session/customer-setup/finish", {"token": token, "password": state["password"], "totp_code": code()})
    print(status)
elif verb == "login":
    jar.clear()
    print(call("POST", "/api/v1/session/login", {"username": state["username"], "password": state["password"], "totp_code": code()})[0])
elif verb == "sites":
    status, answer = call("GET", "/api/v1/websites/sites")
    print(status, *sorted(site["domain"] for site in answer.get("sites") or []))
os.umask(0o077)
json.dump(state, open(kept, "w"))
jar.save(ignore_discard=True)
PY
# shellcheck disable=SC2317
customer() { python3 -I "$WORK/customer.py" "$WORK" "$PANEL" "$@"; }
# says WANT VERB...: what the customer's browser got.
# shellcheck disable=SC2317
says() {
  local want="$1" got
  shift
  got="$(customer "$@")"
  echo "$got" > "$WORK/got"
  [ "$got" = "$want" ]
}
NAME="anna${RUNID: -6}"
GROUP=customers
ctl none list
check "there are no customers" grep -q '^There are no customers' "$WORK/none"
refused nosite 'No website has the domain' add --username "$NAME" --website "no-$DOMAIN"
ctl add add --username "$NAME" --website "$DOMAIN" --name 'Anna Example' --email anna@example.com
check "add exits 0" test $? = 0
check "it prints a setup link" grep -Eq '^  .*/setup#[A-Za-z0-9_-]{43}$' "$WORK/add"
ctl waiting list
check "the list says that the login waits for setup" grep -Eq "^$NAME +waits for setup until .* $DOMAIN\$" "$WORK/waiting"
ctl link link --username "$NAME"
check "until it is set up a new link needs no --confirm" test $? = 0
check "the first link does not open any more" says 404 setup "$WORK/add"
check "the new one does: a password and an authenticator are set" says 200 setup "$WORK/link"
check "the customer is signed in and sees the one website" says "200 $DOMAIN" sites
ctl works list
check "the list says that the sign-in works" grep -Eq "^$NAME +works +Anna Example +anna@example.com +- +$DOMAIN\$" "$WORK/works"

ctl give websites --username "$NAME" --add "$SECOND"
check "it is given the second website" test $? = 0
check "the customer sees both at once" says "200 $DOMAIN $SECOND" sites
ctl take websites --username "$NAME" --remove "$DOMAIN"
check "and only the second when the first is taken away" says "200 $SECOND" sites
refused last 'Choose at least one website' websites --username "$NAME" --remove "$SECOND"
ctl back websites --username "$NAME" --add "$DOMAIN"
ctl edit edit --username "$NAME" --name 'Anna B. Example'
check "a new name keeps the email" grep -q 'name Anna B. Example, email anna@example.com' "$WORK/edit"

ctl off off --username "$NAME"
check "off exits 0" test $? = 0
check "the customer is signed out at once" says 401 sites
check "and cannot sign in" says 401 login
check "its website goes on" shows 'This website is ready'
ctl on on --username "$NAME"
check "on again, the same password signs in" says 200 login
refused reset 'Give --confirm' link --username "$NAME"
check "that refusal left the customer signed in" says "200 $DOMAIN $SECOND" sites
ctl reset2 link --username "$NAME" --confirm "$NAME"
check "with --confirm the sign-in is reset" grep -q 'was reset' "$WORK/reset2"
check "the customer is signed out" says 401 sites
check "and the old password is refused" says 401 login

GROUP=websites
ctl delete2 delete --domain "$SECOND" --confirm "$SECOND"
GROUP=customers
ctl fewer list
check "a deleted website is off the customer's list" grep -Eq " $DOMAIN\$" "$WORK/fewer"
refused kept 'cannot be undone' delete --username "$NAME"
ctl removed delete --username "$NAME" --confirm "$NAME"
check "delete exits 0" test $? = 0
ctl none2 list
check "the list says there are no customers" grep -q '^There are no customers' "$WORK/none2"
check "the customer's website is still there" shows 'This website is ready'
GROUP=websites

echo "## Delete it"
refused undeleted 'cannot be undone' delete --domain "$DOMAIN"
check "it is still there" test -d "/home/$user/public_html"
ctl delete delete --domain "$DOMAIN" --confirm "$DOMAIN"
check "delete exits 0" test $? = 0
check "it says so" grep -qF "$DOMAIN is deleted. Removed: " "$WORK/delete"
ctl list-after list
check "the list says there are no websites" grep -q '^There are no websites' "$WORK/list-after"
check "its files are gone" test ! -e "/home/$user"
check "and its Linux user" test -z "$(getent passwd "$user")"
check "its database is gone" test "$(mysql --defaults-extra-file=/var/lib/sifpanel/db-admin.cnf -N -e "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = '${user}_wp'")" = 0
refused gone 'No website has the domain' delete --domain "$DOMAIN" --confirm "$DOMAIN"

echo "# failures: $fails"
exit "$((fails > 0))"
