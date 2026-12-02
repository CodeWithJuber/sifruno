#!/usr/bin/env bash
# The go-texts-docs proof, run as root on the installed server (the new
# server of the move) against the panel the installer set up on
# 127.0.0.1:8080, signed in with the server's access key from its 0600 file.
#
#   go-texts.guest.sh OLD_HOST PHASE
#
# OLD_HOST is another throwaway server that answers SSH from this one: the
# old server of the moves. PHASE (before or after) only names the run.
# Bodies go through files, never arguments. What a check reads is printed
# above it. The old server's address is printed as OLD_SERVER.
set -uo pipefail
OLD="${1:?old server address}"
PHASE="${2:?before or after}"
API=http://127.0.0.1:8080
STATE=/var/lib/sifpanel/state
WORK="$(mktemp -d)"
chmod 700 "$WORK"
JAR="$WORK/cookies"
trap 'rm -rf -- "$WORK"' EXIT
fails=0
pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
json() { python3 -c "import json,sys; d=json.load(open(sys.argv[1])); print(eval(sys.argv[2], {'d': d}))" "$1" "$2" 2>/dev/null; }
# call METHOD PATH [BODYFILE]: the answer goes to $WORK/answer.json, the
# status to $code.
call() {
  local data=()
  [ -n "${3:-}" ] && data=(--data "@$3")
  code="$(curl -s -o "$WORK/answer.json" -w '%{http_code}' -b "$JAR" -c "$JAR" -H "Origin: $API" -H "X-CSRF-Token: ${CSRF:-}" \
    -H 'Content-Type: application/json' -X "$1" "${data[@]}" "$API$2")"
}
body() { printf '%s' "$2" > "$WORK/$1.json"; echo "$WORK/$1.json"; }
# show: the answer as the API gave it, with the old server's address hidden.
show() { sed "s/$(printf '%s' "$OLD" | sed 's/\./\\./g')/OLD_SERVER/g" "$WORK/answer.json"; echo; }

echo "# go-texts-docs proof, phase $PHASE, $(date -u +%FT%TZ)"
echo "# $(cat /etc/almalinux-release); panel $(sha256sum /usr/local/lib/sifruno/bin/sifruno | cut -c1-16), broker $(sha256sum /usr/local/lib/sifruno/bin/hostbroker | cut -c1-16)"
check "sifruno and sifruno-broker are active" bash -c 'systemctl is-active --quiet sifruno && systemctl is-active --quiet sifruno-broker'

echo
echo "## 1. Sign in with the server's access key"
python3 -c "import json,sys; print(json.dumps({'access_key': open(sys.argv[1]).read().strip()}))" "$STATE/operator/access.key" > "$WORK/login.json"
CSRF=""
call POST /api/v1/session/login "$WORK/login.json"
CSRF="$(json "$WORK/answer.json" "d['csrf_token']")"
check "the panel signs in with the access key" test "$code" = 200 -a -n "$CSRF"

stale_count() {
  call GET /api/v1/websites/migrations/stale-keys
  json "$WORK/answer.json" "len(d['keys'])"
}

echo
echo "## 2. Another Linux server: connect, then stop before its SSH key is confirmed"
call GET /api/v1/websites/migrations/stale-keys
echo "  GET stale-keys -> $code"; show
check "no key line is listed before" test "$(stale_count)" = 0
call POST /api/v1/websites/migrations/sources "$(body open-server "{\"host\":\"$OLD\",\"port\":22,\"via\":\"server\"}")"
SRC="$(json "$WORK/answer.json" "d['source']['id']")"
echo "  POST sources (via server) -> $code, source $SRC, $(json "$WORK/answer.json" "len(d['source']['host_keys'])") host key(s) read, confirmed: '$(json "$WORK/answer.json" "d['source']['pinned_fingerprint']")'"
check "the source is open, its host key not confirmed" test "$code" = 200 -a -n "$SRC"
call POST "/api/v1/websites/migrations/sources/$SRC/cancel" "$(body cancel '{}')"
echo "  POST cancel (Stop and remove the key) -> $code"; show
cp "$WORK/answer.json" "$WORK/stopped.json"
check "Stop answers 200" test "$code" = 200
call GET /api/v1/websites/migrations/stale-keys
echo "  GET stale-keys -> $code"; show
SERVER_STALE="$(json "$WORK/answer.json" "len([k for k in d['keys'] if k['id'] == '$SRC'])")"
echo "  key lines listed for this source: $SERVER_STALE"
if [ "$PHASE" = after ]; then
  check "no key line is listed for a key that never reached the old server" test "$SERVER_STALE" = 0
  check "Stop says there is no line to remove" grep -q 'adds its key line there only after that, so there is no line to remove' "$WORK/stopped.json"
fi
# Leave nothing listed for the next part.
if [ "$SERVER_STALE" = 1 ]; then
  call POST "/api/v1/websites/migrations/stale-keys/$SRC/cleared" "$(body cleared '{}')"
  echo "  POST stale-keys/$SRC/cleared (Done) -> $code"
fi
check "the move's key is gone from this server" test ! -e "/var/lib/sifruno-broker/migrate/$SRC"

echo
echo "## 3. The cPanel SSH path, the same stop (unchanged: its page shows the key line before the confirmation)"
call POST /api/v1/websites/migrations/sources "$(body open-ssh "{\"host\":\"$OLD\",\"port\":22}")"
SSH_SRC="$(json "$WORK/answer.json" "d['source']['id']")"
echo "  POST sources (cPanel over SSH) -> $code, source $SSH_SRC"
call POST "/api/v1/websites/migrations/sources/$SSH_SRC/cancel" "$(body cancel2 '{}')"
echo "  POST cancel -> $code"; show
call GET /api/v1/websites/migrations/stale-keys
echo "  GET stale-keys -> $code"; show
check "its key line is listed, as the admin may have added it" test "$(json "$WORK/answer.json" "len([k for k in d['keys'] if k['id'] == '$SSH_SRC'])")" = 1
call POST "/api/v1/websites/migrations/stale-keys/$SSH_SRC/cleared" "$(body cleared2 '{}')"
echo "  POST stale-keys/$SSH_SRC/cleared (Done) -> $code"
check "Done takes it off the list" test "$(stale_count)" = 0

# Parts 4 to 6 run in both phases; only the after phase checks the words.
{
  echo
  echo "## 4. A website to try the texts on: a PHP site with a database"
  DOMAIN="texts$(date -u +%H%M%S).example.com"
  DBPW="$(head -c 18 /dev/urandom | base64 | tr -d '/+=' | head -c 20)"
  python3 -c "import json,sys; print(json.dumps({'domain': sys.argv[1], 'php_version': '8.3', 'database': 'create', 'database_password': sys.argv[2]}))" "$DOMAIN" "$DBPW" > "$WORK/site.json"
  unset DBPW
  call POST /api/v1/websites/php "$WORK/site.json"
  JOB="$(json "$WORK/answer.json" "d['job']['id']")"
  echo "  POST /api/v1/websites/php ($DOMAIN, PHP 8.3, a database) -> $code, job $JOB"
  for _ in $(seq 1 120); do
    call GET "/api/v1/websites/jobs/$JOB"
    state="$(json "$WORK/answer.json" "d['job']['state']")"
    [ "$state" = running ] || break
    sleep 5
  done
  ACCOUNT="$(json "$WORK/answer.json" "d['job']['result']['account_id']")"
  USERNAME="$(json "$WORK/answer.json" "d['job']['username']")"
  echo "  job $state, account $ACCOUNT, hosting account $USERNAME"
  check "the website is made" test "$state" = succeeded -a -n "$ACCOUNT"

  echo
  echo "## 5. Back up now, with no backup storage set up"
  call POST "/api/v1/websites/sites/$ACCOUNT/backups" "$(body backup '{}')"
  echo "  POST backups -> $code"; show
  check "Back up now is refused (409)" test "$code" = 409
  [ "$PHASE" = before ] || check "409 says where to set backup storage up" grep -q 'Set it up under Backups first.' "$WORK/answer.json"

  echo
  echo "## 6. Export a website whose database has a trigger and a view"
  DB="${USERNAME}_wp"
  mysql --protocol=socket -uroot "$DB" -e "CREATE TABLE IF NOT EXISTS items (id INT PRIMARY KEY, name VARCHAR(20)); CREATE TABLE IF NOT EXISTS item_log (id INT); CREATE OR REPLACE VIEW item_names AS SELECT name FROM items; CREATE TRIGGER items_log AFTER INSERT ON items FOR EACH ROW INSERT INTO item_log VALUES (NEW.id);"
  echo "  as root: CREATE TABLE items, item_log; CREATE VIEW item_names; CREATE TRIGGER items_log, in $DB"
  call POST "/api/v1/websites/sites/$ACCOUNT/backups/export" "$(body export '{"include_key":false}')"
  echo "  POST backups/export -> $code"
  for _ in $(seq 1 60); do
    call GET "/api/v1/websites/sites/$ACCOUNT/backups/export"
    grep -q '"state":"running"' "$WORK/answer.json" || break
    sleep 2
  done
  echo "  GET backups/export -> $code"; show
  check "the export failed" grep -q '"state":"failed"' "$WORK/answer.json"
  [ "$PHASE" = before ] || check "the export names the view and trigger in words and says what to do" grep -q 'has views and triggers, which run as a named MariaDB user. The export carries tables and their rows only, as backups do, so this database cannot be exported yet. If the website does not use them, remove them, then export again.' "$WORK/answer.json"
}

echo
if [ "$fails" -eq 0 ]; then echo "# all checks passed ($PHASE)"; else echo "# $fails check(s) failed ($PHASE)"; fi
exit "$fails"
