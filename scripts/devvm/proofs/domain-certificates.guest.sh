#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh domain-certificates copies it in):
#   domain-certificates.guest.sh DIR [hour]
# A panel with new state in DIR, the real broker, and Pebble, Let's Encrypt's
# test CA, which provision.sh installs. A website gets a second domain, and a
# third while the certificate for the second is being made: the certificate
# goes on the website all the same, and the log names the time at which the
# third is asked for. With "hour" the script waits for that time, an hour
# later, and the third has its certificate then, without anyone's help. Without
# it the panel is stopped instead, its record of the last request is set back by
# the hour, and the panel that starts again has to remember the third domain.
# The panel asks for a name only when it reaches this server by it, so the
# names stand in /etc/hosts meanwhile, on one marked line.
# During the run Pebble waits up to 25 seconds before each of its looks at a
# domain, so that an order takes a while.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

dir="$1"
hour="${2:-}"
BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
LSWS=/usr/local/lsws
ACME_DIRECTORY=https://127.0.0.1:14000/dir
# The CA of Pebble's own HTTPS API, not the root it issues from: that one is
# new at every start of Pebble.
PEBBLE_API_CA=/etc/pebble/api-ca.pem
PEBBLE_WAITS=/run/systemd/system/pebble.service.d/domain-certificates.conf
RUNID="$(date +%s)"
DOMAIN="cert${RUNID: -6}.proof.test"
SECOND="second-$DOMAIN"
THIRD="third-$DOMAIN"
HOSTS_MARK="# sifruno-proof domain-certificates"
PORT=18094
PANEL="http://127.0.0.1:$PORT"
CTL=("$BIN/panelctl" --state "$dir/state" --panel-url "$PANEL")
RECORDS="$dir/state/acme/certificates.json"
WORK="$(mktemp -d /root/domain-certificates.XXXXXXXX)"
chmod 0700 "$WORK"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
within() { # within SECONDS COMMAND...
  local end=$((SECONDS + $1))
  shift
  until "$@"; do [ "$SECONDS" -lt "$end" ] || return 1; sleep 1; done
}
field() { python3 -I -c "import json,sys; v=json.load(sys.stdin); print($1)"; }
# api METHOD PATH: the operator's session. The body comes on stdin; the key
# never becomes an argument.
api() {
  curl -s --max-time 200 -b "$WORK/jar" -X "$1" -H "Origin: $PANEL" -H "@$WORK/csrf" -H 'Content-Type: application/json' --data-binary @- "$PANEL$2"
}
# Any answer will do: this panel has no pages, only its API.
answers() { curl -s -o /dev/null -m 5 "$PANEL/"; }
start_panel() {
  runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$PORT --sites-listen '' --state ./state --ui ./dist \
    --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf --acme-email admin@proof.test \
    --acme-directory $ACME_DIRECTORY --acme-ca-file $PEBBLE_API_CA --acme-test-probe-loopback >> panel.log 2>&1 &"
  within 180 answers
}
stop_panel() {
  pkill -x sifruno
  within 90 bash -c '! pgrep -x sifruno >/dev/null'
}
sign_in() {
  printf '{"access_key":"%s"}' "$(cat "$dir/state/operator/access.key")" |
    curl -s -c "$WORK/jar" -H "Origin: $PANEL" -H 'Content-Type: application/json' --data-binary @- "$PANEL/api/v1/session/login" |
    field '"X-CSRF-Token: " + v["csrf_token"]' >"$WORK/csrf"
  test -s "$WORK/csrf"
}
site() { curl -s -m 60 -b "$WORK/jar" "$PANEL/api/v1/websites/sites/$account" | field "$1"; }
add() { # add DOMAIN: another domain for the website
  printf '{"domain":"%s","expected_revision":%s}' "$1" "$(site 'v["revision"]')" |
    api POST "/api/v1/websites/sites/$account/domain-add" | field '"added" if "revision" in v else v.get("detail")' | grep -qx added
}
last() { python3 -I -c 'import json,sys; print(*[r[sys.argv[3]] for r in json.load(open(sys.argv[1]))["sites"] if r["account_id"] == sys.argv[2]])' "$RECORDS" "$account" "$1" 2>/dev/null; }
result_is() { test "$(last last_result)" = "$1"; }
served() { # the names in the certificate that DOMAIN gets
  openssl s_client -connect 127.0.0.1:443 -servername "$1" </dev/null 2>/dev/null |
    openssl x509 -noout -ext subjectAltName 2>/dev/null | tail -n +2 | tr -d ' ' | sed 's/DNS://g' | tr , '\n' | sort | paste -sd ' '
}
https() { # https DOMAIN: its page, trusting nothing but this run's Pebble
  test "$(curl -s -m 20 -o /dev/null -w '%{http_code}' --resolve "$1:443:127.0.0.1" --cacert "$WORK/pebble-root.pem" "https://$1/")" = 200
}
set_back() { # set_back MINUTES: the last request was that long ago; the panel is stopped
  python3 -I - "$RECORDS" "$1" <<'PY'
import datetime, json, sys
path = sys.argv[1]
data = json.load(open(path))
for r in data["sites"]:
    r["last_attempt"] = (datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(minutes=int(sys.argv[2]))).strftime("%Y-%m-%dT%H:%M:%SZ")
with open(path, "r+") as f:
    f.truncate()
    json.dump(data, f)
PY
}
log() { grep "account $account" "$dir/panel.log" | sed 's/^/    /'; }
finish() {
  [ -n "${account:-}" ] && "${CTL[@]}" websites delete --domain "$DOMAIN" --confirm "$DOMAIN" >/dev/null 2>&1
  stop_panel
  systemctl stop sifruno-broker-proof 2>/dev/null
  sed -i "/$HOSTS_MARK\$/d" /etc/hosts
  rm -f -- "$PEBBLE_WAITS"
  systemctl daemon-reload
  systemctl restart pebble
  rm -rf -- "$WORK" "$dir"
}
trap finish EXIT

echo "# The certificate of a website that gets more domains"
echo "# $(date -u +%FT%TZ)  $(cat /etc/almalinux-release)  SELinux $(getenforce)"

echo
echo "## 1. A website"
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
pkill -x sifruno
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state /var/lib/sifruno-broker --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
check "the broker runs" within 120 test -S "$SOCKET"
install -d "$(dirname "$PEBBLE_WAITS")"
printf '[Service]\nEnvironment=PEBBLE_VA_NOSLEEP=0 PEBBLE_VA_SLEEPTIME=25\n' >"$PEBBLE_WAITS"
systemctl daemon-reload
systemctl restart pebble-challtestsrv pebble
check "Pebble serves its directory" within 60 curl -fs -o /dev/null --cacert "$PEBBLE_API_CA" "$ACME_DIRECTORY"
curl -fsS --cacert "$PEBBLE_API_CA" -o "$WORK/pebble-root.pem" https://127.0.0.1:15000/roots/0
sed -i "/$HOSTS_MARK\$/d" /etc/hosts
printf '127.0.0.1 %s %s %s %s\n' "$DOMAIN" "$SECOND" "$THIRD" "$HOSTS_MARK" >>/etc/hosts
cd "$dir" || exit 1
chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno
restorecon -R "$dir" 2>/dev/null
check "the panel starts" start_panel
check "a website is made" "${CTL[@]}" websites create --domain "$DOMAIN" --type php --php 8.3 --wait
account="$("${CTL[@]}" websites list --json | field "[s['account_id'] for s in v['sites'] if s['domain']=='$DOMAIN'][0]")"
check "it answers over https, with the certificate the panel asked for" within 60 https "$DOMAIN"
# That request was two hours ago, not a moment.
stop_panel
set_back 120
: >panel.log
check "the panel starts again" start_panel
check "the admin signs in" sign_in

echo
echo "## 2. A third domain while the second one's certificate is made"
check "the second domain is added" add "$SECOND"
check "its certificate is being made" within 30 result_is trying
before="$(site 'v["revision"]')"
check "the third domain is added" add "$THIRD"
check "that changed the website" test "$(site 'v["revision"]')" -gt "$before"
check "while the certificate was still being made" result_is trying
check "the certificate is installed all the same" within 180 result_is installed
check "https on $DOMAIN" within 30 https "$DOMAIN"
check "https on $SECOND" within 30 https "$SECOND"
echo "  the certificate names: $(served "$DOMAIN")"
check "the third domain is not on it yet" bash -c "! grep -qw '$THIRD' <<<'$(served "$DOMAIN")'"
check "it answers over http meanwhile" bash -c "curl -s -H 'Host: $THIRD' http://127.0.0.1/ | grep -q 'This website is ready'"
again="$(sed -n "s/.*account $account): no certificate asked for: .*asks again from \([0-9TZ:-]*\)$/\1/p" panel.log | tail -1)"
check "the log says when the panel asks for it" test -n "$again"
log

if [ "$hour" = hour ] && [ -n "$again" ]; then
  echo
  echo "## 3. An hour later"
  wait=$(($(date -d "$again" +%s) - $(date +%s)))
  echo "  $(date -u +%TZ): the panel asks again from $again, in $((wait / 60)) minutes"
  check "that is within the hour" test "$wait" -gt 0 -a "$wait" -le 3600
  sleep $((wait - 60))
  check "a minute before, the third domain has none" bash -c "! grep -qw '$THIRD' <<<'$(served "$DOMAIN")'"
  check "within three minutes of that time it has" within 240 https "$THIRD"
  echo "  $(date -u +%TZ): the certificate names: $(served "$DOMAIN")"
  check "the other two still work" bash -c "$(declare -f https); WORK='$WORK'; https '$DOMAIN' && https '$SECOND'"
  log
elif [ -n "$again" ]; then
  echo
  echo "## 3. The panel restarts within that hour"
  stop_panel
  set_back 61
  echo "  the last request is now 61 minutes ago: the hour is over, the 6 hours of the ordinary check are not"
  check "the panel starts again" start_panel
  check "at its first check, 2 minutes later, the third domain gets its certificate" within 300 https "$THIRD"
  echo "  $(date -u +%TZ): the certificate names: $(served "$DOMAIN")"
  check "the other two still work" bash -c "$(declare -f https); WORK='$WORK'; https '$DOMAIN' && https '$SECOND'"
  check "and the panel remembers nothing more to ask for" bash -c "! grep -q '\"again\"' '$dir/state/acme/certificates-left-out.json'"
  log
fi

echo
if [ "$fails" -eq 0 ]; then echo "RESULT: all checks passed"; else echo "RESULT: $fails check(s) failed"; fi
exit "$fails"
