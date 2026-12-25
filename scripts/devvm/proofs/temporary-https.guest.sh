#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh temporary-https copies it in).
# Proves https for a website that has no certificate yet, as the broker does
# it for a moved website before its DNS changes: OpenLiteSpeed answers with
# the listener's own self-signed certificate, http is not redirected, a
# suspend and an alias follow, and a real certificate takes over. Then that a
# deleted website leaves nothing under OpenLiteSpeed's folders. Prints
# PASS/FAIL per check.
# shellcheck disable=SC2317,SC2012 # the helpers are called through check; ls names are for the reader
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
A="tha${RUNID}"
B="thb${RUNID}"
ALIAS="alias-${A}.proof.test"
# What brokerdrive reads (as sifpanel): the test certificate and its key.
WORK="/var/lib/sifpanel/temporary-https-$RUNID"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
field() { python3 -c "import json,sys; d=json.load(sys.stdin); print(d$1)"; }
revision() { python3 -c "import json,sys; d=json.load(sys.stdin); print(d.get('account', d)['revision'])"; }
# listed USER EXPRESSION: true when the expression over the listed account a is.
listed() { drive list | python3 -c "import json,sys; a=next(x for x in json.load(sys.stdin) if x['username']=='$1'); sys.exit(0 if ($2) else 1)"; }
listed_revision() { drive list | python3 -c "import json,sys; print(next(x['revision'] for x in json.load(sys.stdin) if x['username']=='$1'))"; }
http_code() { curl -s -o /dev/null -w '%{http_code}' -H "Host: $1" http://127.0.0.1/; }
# The certificate is the thing under test here, so curl is told not to judge
# it; served_subject reads which one was sent.
https_code() { curl -sk -o /dev/null -w '%{http_code}' --resolve "$1:443:127.0.0.1" "https://$1/"; }
served_subject() { openssl s_client -connect 127.0.0.1:443 -servername "$1" </dev/null 2>/dev/null | openssl x509 -noout -subject -nameopt RFC2253 2>/dev/null; }
wait_for() { # wait_for http_code|https_code HOST CODE
  local _
  for _ in $(seq 1 90); do [ "$("$1" "$2")" = "$3" ] && return 0; sleep 2; done
  return 1
}
test_report() { "$LSWS/bin/openlitespeed" -t 2>&1 | grep -E '\[(ERROR|WARN)' | grep -i sifruno; }
make_site() { # make_site USER; prints the ID and the revision once live
  local a id rev
  a="$(drive create --username "$1" --domain "$1.proof.test" --reason 'Temporary https proof')" || return 1
  id="$(printf '%s' "$a" | field '["id"]')"
  runuser -u "$1" -- sh -c "umask 022; printf 'page of $1\n' > /home/$1/public_html/index.html"
  rev="$(drive web --id "$id" --revision "$(printf '%s' "$a" | revision)" --php 8.3 --quota-mib 200 --reason 'Go live' | revision)" || return 1
  printf '%s %s\n' "$id" "$rev"
}

echo "# https before a website has a certificate, and what a delete leaves"
echo "# $(date -u +%FT%TZ)  $(rpm -q openlitespeed | paste -sd ' ')  SELinux $(getenforce)"
install -d -o sifpanel -g sifpanel -m 0700 "$WORK"
trap 'rm -rf -- "$WORK"' EXIT
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
ols_user="${ols_user:-nobody}"
systemctl stop sifruno-broker-proof 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
started="$(date '+%F %T')"
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "$ols_user"
for _ in $(seq 1 120); do [ -S "$SOCKET" ] && break; sleep 1; done
check "the broker started with --web-user $ols_user" test -S "$SOCKET"

echo
echo "## 1. Two websites without a certificate"
read -r a_id a_rev < <(make_site "$A") || fail "website A is made"
read -r b_id _ < <(make_site "$B") || fail "website B is made"
check "A answers on http" wait_for http_code "$A.proof.test" 200
before="$(curl -sk --resolve "$A.proof.test:443:127.0.0.1" "https://$A.proof.test/" 2>&1 | head -c 60)"
echo "  https for A answers: ${before:-no connection}"
check "A does not answer on https" bash -c "! printf '%s' '$before' | grep -q 'page of $A'"

echo
echo "## 2. Temporary https for A"
drive temporary-https --id "$a_id" --revision "$a_rev" --reason 'Moved without its certificate' >/dev/null || fail "the broker turns temporary https on"
check "https answers with A's page" wait_for https_code "$A.proof.test" 200
check "and it is A's" bash -c "curl -sk --resolve '$A.proof.test:443:127.0.0.1' 'https://$A.proof.test/' | grep -qx 'page of $A'"
echo "  the certificate served: $(served_subject "$A.proof.test")"
check "it is the listener's own self-signed certificate (CN=sifruno)" test "$(served_subject "$A.proof.test")" = "subject=CN=sifruno"
check "a client that checks certificates refuses it" bash -c "! curl -s -o /dev/null --resolve '$A.proof.test:443:127.0.0.1' 'https://$A.proof.test/'"
check "http still answers and redirects nowhere" test "$(http_code "$A.proof.test")" = 200
check "the account says temporary https and has no certificate" listed "$A" "a.get('temporary_https') is True and not a.get('certificate', {}).get('domains')"
check "its revision did not change" test "$(listed_revision "$A")" = "$a_rev"
check "B, which did not ask, does not answer on https" bash -c "! curl -sk --resolve '$B.proof.test:443:127.0.0.1' 'https://$B.proof.test/' | grep -q 'page of $B'"
report="$(test_report)"
printf '%s' "$report" | sed 's/^/  openlitespeed -t: /'
check "OpenLiteSpeed's config test has nothing against it" test -z "$report"

echo
echo "## 3. Suspend, resume and another domain follow"
a_rev="$(drive state --id "$a_id" --revision "$a_rev" --state suspended --reason 'Suspend' | revision)" || fail "A is suspended"
check "suspended, https answers 403" wait_for https_code "$A.proof.test" 403
a_rev="$(drive state --id "$a_id" --revision "$a_rev" --state active --reason 'Resume' | revision)" || fail "A is resumed"
check "resumed, https answers 200" wait_for https_code "$A.proof.test" 200
printf '{"aliases":["%s"],"redirects":[]}' "$ALIAS" > "$WORK/domains.json"
chown sifpanel: "$WORK/domains.json"
a_rev="$(drive domains --id "$a_id" --revision "$a_rev" --input-file "$WORK/domains.json" --reason 'Another domain' | revision)" || fail "A gets another domain"
check "the added domain answers on https too" wait_for https_code "$ALIAS" 200

echo
echo "## 4. A real certificate takes over"
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj "/CN=$A.proof.test" \
  -addext "subjectAltName=DNS:$A.proof.test,DNS:$ALIAS" -addext "extendedKeyUsage=serverAuth" -addext "basicConstraints=critical,CA:FALSE" \
  -keyout "$WORK/key.pem" -out "$WORK/cert.pem" 2>/dev/null
chown sifpanel: "$WORK/key.pem" "$WORK/cert.pem"
a_rev="$(drive certificate --id "$a_id" --revision "$a_rev" --cert-file "$WORK/cert.pem" --key-file "$WORK/key.pem" --reason 'The real certificate' | revision)" || fail "the certificate is installed"
for _ in $(seq 1 90); do [ "$(served_subject "$A.proof.test")" = "subject=CN=$A.proof.test" ] && break; sleep 2; done
echo "  the certificate served: $(served_subject "$A.proof.test")"
check "https serves A's own certificate" test "$(served_subject "$A.proof.test")" = "subject=CN=$A.proof.test"
check "http now redirects to https" wait_for http_code "$A.proof.test" 301
check "the account no longer says temporary https" listed "$A" "not a.get('temporary_https') and a['certificate']['domains']"

echo
echo "## 5. A delete leaves nothing of the website in OpenLiteSpeed's folders"
a_vhost="$LSWS/conf/vhosts/sifruno-u${a_id:0:31}"
b_vhost="$LSWS/conf/vhosts/sifruno-u${b_id:0:31}"
a_logs="$LSWS/logs/sifruno/u${a_id:0:31}"
b_logs="$LSWS/logs/sifruno/u${b_id:0:31}"
curl -s -o /dev/null -H "Host: $B.proof.test" http://127.0.0.1/
echo "  before: $a_vhost: $(ls -A "$a_vhost" | paste -sd ' ')"
echo "  before: $a_logs: $(ls -A "$a_logs" | paste -sd ' ')"
check "A has a vhost folder and logs before the delete" bash -c "[ -f $a_vhost/vhconf.conf ] && [ -f $a_logs/access.log ]"
drive delete --id "$a_id" --revision "$(listed_revision "$A")" --reason 'Remove A' >/dev/null || fail "A is deleted"
check "A's vhost folder is gone" test ! -e "$a_vhost"
check "A's logs are gone" test ! -e "$a_logs"
check "A's cache store is gone" test ! -e "/var/lib/sifruno-lscache/sifruno-u${a_id:0:31}"
check "B's vhost folder and logs are untouched" bash -c "[ -f $b_vhost/vhconf.conf ] && [ -s $b_logs/access.log ]"
check "B still answers" wait_for http_code "$B.proof.test" 200
check "the broker logged no leftover" bash -c "! journalctl -u sifruno-broker-proof --since '$started' -o cat --no-pager | grep -q 'cleanup:'"

echo
echo "## 6. A file that is not the website's keeps the folder, and is named"
touch "$b_logs/kept-by-the-operator.txt"
drive delete --id "$b_id" --revision "$(listed_revision "$B")" --reason 'Remove B' >/dev/null || fail "B is deleted"
check "the delete succeeds" bash -c "! getent passwd $B"
echo "  left: $(ls -A "$b_logs" | paste -sd ' ')"
check "the folder keeps that file alone" test "$(ls -A "$b_logs")" = kept-by-the-operator.txt
journalctl -u sifruno-broker-proof --since "$started" -o cat --no-pager | grep 'cleanup:' | sed 's/^/  /'
check "the broker's log names the folder once" test "$(journalctl -u sifruno-broker-proof --since "$started" -o cat --no-pager | grep -c "cleanup:.*$b_logs")" = 1
rm -f "$b_logs/kept-by-the-operator.txt"
rmdir "$b_logs"
sleep 75
check "a minute later nothing came back" bash -c "[ ! -e $a_vhost ] && [ ! -e $a_logs ] && [ ! -e $b_vhost ] && [ ! -e $b_logs ]"
check "OpenLiteSpeed is still running" systemctl is-active --quiet lsws

echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; exit 1; fi
