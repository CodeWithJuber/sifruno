#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh panelctl-websites copies it in):
#   panelctl-websites.guest.sh DIR
# A panel with new state in DIR and the real broker. Whoever runs the server
# then does with panelctl what the Websites page does: makes a PHP website and
# waits for it, lists it, backs it up to the stand-in storage, and is refused
# what the panel refuses. No password or key is printed or passed as an
# argument.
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
ctl() {
  local name="$1" status
  shift
  echo "\$ panelctl websites $*"
  "${CTL[@]}" websites "$@" > "$WORK/$name" 2>&1
  status=$?
  sed 's/^/  /' "$WORK/$name"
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

echo "## Clean up"
# panelctl deletes nothing: the page's own route does.
read -r account revision <<< "$("${CTL[@]}" websites list --json | field "' '.join(str(x) for s in v['sites'] if s['domain']=='$DOMAIN' for x in (s['account_id'], s['revision']))")"
removed="$(printf '{"confirm_domain":"%s","expected_revision":%s}' "$DOMAIN" "${revision:-0}" |
  api POST "/api/v1/websites/sites/$account/delete" | field 'v.get("domain", "")')"
check "the website this proof made is deleted" test "$removed" = "$DOMAIN"

echo "# failures: $fails"
exit "$((fails > 0))"
