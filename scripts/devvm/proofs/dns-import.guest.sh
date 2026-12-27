#!/usr/bin/env bash
# "Import records" on a website's DNS zone, guest side (proof.sh dns-import
# copies it in). Runs as root in the dev VM:  dns-import.guest.sh DIR PORT
# DIR holds the panel (sifruno, dist.tgz, state.tgz) and the test's zone
# files (cpanel.db, cloudflare.txt: internal/zonefile/testdata, what the
# two write for example.com). The panel listens on 127.0.0.1:PORT as
# sifpanel with the broker and the PowerDNS that proof.sh dns installed.
# Every record goes from the zone file through the panel's API and the
# broker into PowerDNS, and dig reads it back. Prints PASS/FAIL per check
# and what it read. The names are under proof.test and the addresses are
# documentation ones: nothing outside the VM is asked.
set -uo pipefail

DIR="${1:?usage: dns-import.guest.sh DIR PORT}"
PORT="${2:?usage: dns-import.guest.sh DIR PORT}"
BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
API="http://127.0.0.1:$PORT"
RUNID="$(date +%s)"
DOMAIN="dni${RUNID: -5}.proof.test"
NS1=ns1.proof.test
NS2=ns2.proof.test
ADDRESS=203.0.113.10
OLD=198.51.100.7 # the old server's address in cpanel.db
WORK="$(mktemp -d /root/dns-import.XXXXXX)"
JAR="$WORK/cookies"
CSRF=""
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
same() { # same WHAT GOT WANT
  if [ "$2" = "$3" ]; then pass "$1"; else fail "$1 (it is: $2)"; fi
}
ask() { dig +norecurse +time=5 +tries=2 @127.0.0.1 "$@"; }
short() { ask +short "$@" | sort | paste -sd ' ' -; }
# one_text NAME: its TXT record's strings, put together.
one_text() { ask +short "$1" TXT | sed 's/" "//g; s/^"//; s/"$//; s/\\;/;/g'; }
status() { ask "$@" | sed -n 's/.*status: \([A-Z]*\),.*/\1/p' | head -1; }
dig_serial() { short "$DOMAIN" SOA | awk '{print $3}'; }
# answer EXPRESSION: what the last answer (d) says.
answer() { python3 -c "import json,sys; d=json.load(open(sys.argv[1])); print(eval(sys.argv[2], {'d': d}))" "$WORK/answer.json" "$1" 2>/dev/null; }
# call METHOD PATH [BODYFILE]: the answer goes to $WORK/answer.json, the
# status to $code. Bodies go through files, never arguments.
call() {
  local data=()
  [ -n "${3:-}" ] && data=(--data "@$3")
  code="$(curl -s -o "$WORK/answer.json" -w '%{http_code}' -b "$JAR" -c "$JAR" -H "Origin: $API" -H "X-CSRF-Token: $CSRF" \
    -H 'Content-Type: application/json' -X "$1" ${data[@]+"${data[@]}"} "$API$2")"
}
body() { printf '%s' "$2" > "$WORK/$1.json"; echo "$WORK/$1.json"; }
# zone: reads the zone as the panel answers it; $revision and $serial.
zone() {
  call GET "$SITE/dns"
  revision="$(answer "d['revision']")"
  serial="$(answer "d.get('serial', 0)")"
}
# preview FILE: what importing FILE would do, kept in $WORK/preview.json.
preview() {
  python3 -c "import json,sys; print(json.dumps({'expected_revision': int(sys.argv[2]), 'text': open(sys.argv[1]).read()}))" "$1" "$revision" > "$WORK/body.json"
  call POST "$SITE/dns/import/preview" "$WORK/body.json"
  cp "$WORK/answer.json" "$WORK/preview.json"
}
# row NAME TYPE: the preview's row, as state, ticked and what it would write.
row() {
  python3 -c "
import json, sys
for r in json.load(open(sys.argv[1]))['records']:
    if (r['name'], r['type']) == (sys.argv[2], sys.argv[3]):
        print(r['state'], 'ticked' if r['take'] else 'not ticked', ' '.join(r['after']))" "$WORK/preview.json" "$1" "$2"
}
# take FILE SERIAL [NAME TYPE...]: imports from FILE against SERIAL what the
# preview ticked, or only the record sets named.
take() {
  python3 - "$WORK/preview.json" "$revision" "$@" > "$WORK/body.json" <<'PY'
import json, sys
preview, revision, path, serial, named = json.load(open(sys.argv[1])), sys.argv[2], sys.argv[3], sys.argv[4], sys.argv[5:]
sets = [{'name': n, 'type': t} for n, t in zip(named[::2], named[1::2])] or [{'name': r['name'], 'type': r['type']} for r in preview['records'] if r['take']]
print(json.dumps({'expected_revision': int(revision), 'expected_serial': int(serial), 'expected_plan': preview['plan'], 'text': open(path).read(), 'take': sets}))
PY
  call POST "$SITE/dns/import" "$WORK/body.json"
}
said() { answer "d.get('detail', '')"; }
# shellcheck disable=SC2317 # called by the EXIT trap below
cleanup() {
  pkill -x sifruno 2>/dev/null
  systemctl stop sifruno-broker-proof 2>/dev/null
  systemctl start pdns
  rm -rf -- "$WORK"
}

echo "# Importing a zone file into a website's DNS zone"
echo "# $(date -u +%FT%TZ)  $(cat /etc/almalinux-release)  $(rpm -q pdns pdns-backend-lmdb | paste -sd ' ' -)  SELinux $(getenforce)"
echo "# website $DOMAIN, name servers $NS1 and $NS2, this server $ADDRESS, the old one $OLD"
if ! systemctl is-active --quiet pdns; then
  fail "PowerDNS runs: run proof.sh dns first, it installs it"
  rm -rf -- "$WORK"
  exit 1
fi
trap cleanup EXIT

echo
echo "## 1. The broker, the panel and a website with a zone"
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
check "the broker started" test -S "$SOCKET"
cd "$DIR" || exit 1
tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$DIR" && chmod 0755 sifruno
restorecon -R "$DIR" 2>/dev/null
pkill -x sifruno 2>/dev/null
runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$PORT --sites-listen '' --state ./state --ui ./dist \
  --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf \
  --dns-ns1 $NS1 --dns-ns2 $NS2 --dns-ip $ADDRESS > panel.log 2>&1 &"
for _ in $(seq 1 90); do curl -fs -o /dev/null "$API/" && break; sleep 2; done
check "the panel answers on 127.0.0.1:$PORT as sifpanel" curl -fs -o /dev/null "$API/"
python3 -c "import json,sys; print(json.dumps({'access_key': open(sys.argv[1]).read().strip()}))" "$DIR/state/operator/access.key" > "$WORK/login.json"
call POST /api/v1/session/login "$WORK/login.json"
CSRF="$(answer "d['csrf_token']")"
rm -f -- "$WORK/login.json"
check "the panel signs in with the server's access key" test "$code" = 200 -a -n "$CSRF"
call POST /api/v1/websites/php "$(body site "{\"domain\":\"$DOMAIN\",\"php_version\":\"8.3\",\"database\":\"none\"}")"
JOB="$(answer "d['job']['id']")"
for _ in $(seq 1 300); do
  call GET "/api/v1/websites/jobs/$JOB"
  state="$(answer "d['job']['state']")"
  [ "$state" != running ] && break
  sleep 2
done
same "the website $DOMAIN is made" "$state" succeeded
[ "$state" = succeeded ] || exit 1
SITE="/api/v1/websites/sites/$(answer "d['job']['result']['account_id']")"
zone
call POST "$SITE/dns/enable" "$(body enable "{\"expected_revision\":$revision}")"
same "its DNS zone is made (HTTP 200)" "$code" 200
[ "$code" = 200 ] || { echo "  it said: $(said)"; exit 1; }
zone
same "dig reads the website's address from this server" "$(short "$DOMAIN" A) $(short "www.$DOMAIN" A)" "$ADDRESS $ADDRESS"

echo
echo "## 2. cPanel's zone file: the preview changes nothing"
sed "s/example\.com/$DOMAIN/g" "$DIR/cpanel.db" > "$WORK/cpanel.db"
sed "s/example\.com/$DOMAIN/g" "$DIR/cloudflare.txt" > "$WORK/cloudflare.txt"
before="$serial"
preview "$WORK/cpanel.db"
same "the preview is answered (HTTP 200)" "$code" 200
python3 -c "
import json, sys
for r in json.load(open(sys.argv[1]))['records']:
    print('  %s %-9s %-6s %-26s %s' % ('[x]' if r['take'] else '[ ]', r['state'], r['type'], r['name'], r.get('note', '')[:110]))" "$WORK/preview.json"
same "the zone's serial is as it was" "$(dig_serial)" "$before"
same "the domain's address stays with this server" "$(row @ A)" "left_out not ticked "
same "www's too" "$(row www CNAME)" "left_out not ticked "
same "mail goes to a name that keeps the old server's address" "$(row @ MX)" "new ticked 0 mail.$DOMAIN"
same "which is an address of its own, and no longer the domain's" "$(row mail A)" "new ticked $OLD"
same "cPanel's own names are not ticked" "$(row cpanel A)" "new not ticked $OLD"

echo
echo "## 3. What is ticked is written, and dig reads it"
take "$WORK/cpanel.db" "$serial"
same "the import is answered (HTTP 200)" "$code" 200
[ "$code" = 200 ] || echo "  it said: $(said)"
serial="$(answer "d['serial']")"
for query in "$DOMAIN SOA" "$DOMAIN NS" "$DOMAIN A" "www.$DOMAIN A" "$DOMAIN MX" "mail.$DOMAIN A" "$DOMAIN TXT" "blog.$DOMAIN A" "shop.$DOMAIN CNAME"; do
  # shellcheck disable=SC2086 # a name and a type
  ask +noall +answer $query | sed '/^$/d; s/^/    /'
done
same "the zone's serial is the one the panel answers, and moved on" "$(dig_serial) $([ "$serial" -gt "$before" ] && echo later)" "$serial later"
same "the website still points at this server" "$(short "$DOMAIN" A) $(short "www.$DOMAIN" A)" "$ADDRESS $ADDRESS"
same "the zone still names this server's name servers" "$(short "$DOMAIN" NS)" "$NS1. $NS2."
same "the domain's mail goes to mail.$DOMAIN" "$(short "$DOMAIN" MX)" "0 mail.$DOMAIN."
same "which is the old server" "$(short "mail.$DOMAIN" A)" "$OLD"
same "SPF lets the old server send" "$(ask +short "$DOMAIN" TXT)" "\"v=spf1 +a +mx +ip4:$OLD ~all\""
# The file has the key in two strings, and a backslash before its last sign.
dkim="$(sed -n 's/^default\._domainkey.*TXT[[:space:]]*"\(.*\)" \(.*\)\\;$/\1\2;/p' "$WORK/cpanel.db")"
[ -n "$dkim" ] || fail "the test's file holds a DKIM key in two strings"
same "the DKIM key, in two strings there, answers whole" "$(one_text "default._domainkey.$DOMAIN")" "$dkim"
same "blog and shop answer as in the file" "$(short "blog.$DOMAIN" A) $(short "shop.$DOMAIN" CNAME)" "$OLD shops.example.org."
same "a name of cPanel's that was not ticked is not there" "$(status "cpanel.$DOMAIN" A)" NXDOMAIN
zone
preview "$WORK/cpanel.db"
same "the same file again finds these records there already" "$(python3 -c "
import json, sys
print(sorted({r['state'] for r in json.load(open(sys.argv[1]))['records'] if r['name'] in ('blog', 'shop', 'mail') or (r['name'], r['type']) == ('@', 'MX')}), sum(r['take'] for r in json.load(open(sys.argv[1]))['records']))" "$WORK/preview.json")" "['same'] 0"

echo
echo "## 4. Cloudflare's export, on a zone that has records"
preview "$WORK/cloudflare.txt"
same "the preview is answered (HTTP 200)" "$code" 200
same "the domain's other MX records are not ticked: they replace what is there" "$(row @ MX)" "replaces not ticked 10 mx1.mail.example.net 20 mx2.mail.example.net"
take "$WORK/cloudflare.txt" "$serial" @ MX v6 AAAA
same "ticked by the person, they are written (HTTP 200)" "$code" 200
serial="$(answer "d['serial']")"
same "dig reads both mail servers and the IPv6 address" "$(short "$DOMAIN" MX) $(short "v6.$DOMAIN" AAAA)" "10 mx1.mail.example.net. 20 mx2.mail.example.net. 2001:db8::10"
same "Cloudflare's TTL of 1 second is written as the lowest here, 60" "$(ask +noall +answer "v6.$DOMAIN" AAAA | awk '{print $2}')" 60

echo
echo "## 5. Odd values, as PowerDNS answers them"
long="$(head -c 200 /dev/zero | tr '\0' a)$(head -c 200 /dev/zero | tr '\0' b)"
cat > "$WORK/odd.db" <<'ZONE'
$TTL 2h
odd   TXT "say \"hello\"; ok\\"
two   TXT "first"
two   TXT "second"
*.any A   198.51.100.9
_dmarc 30 TXT "v=DMARC1; p=none"
far   9w  A 198.51.100.10
ZONE
printf 'long TXT "%s" "%s"\n' "${long:0:200}" "${long:200}" >> "$WORK/odd.db"
zone
preview "$WORK/odd.db"
take "$WORK/odd.db" "$serial" odd TXT long TXT two TXT '*.any' A _dmarc TXT far A
same "they are written (HTTP 200)" "$code" 200
[ "$code" = 200 ] || echo "  it said: $(said)"
serial="$(answer "d['serial']")"
same "quotes, a semicolon and a backslash stay" "$(ask +short "odd.$DOMAIN" TXT)" '"say \"hello\"; ok\\"'
same "a text of 400 signs, longer than one string, answers whole" "$(one_text "long.$DOMAIN")" "$long"
same "two texts at one name stay two" "$(short "two.$DOMAIN" TXT)" '"first" "second"'
same "a wildcard answers below its name" "$(short "x.any.$DOMAIN" A)" 198.51.100.9
same "a TTL outside 60 to 86400 gets the nearest, others stay" "$(ask +noall +answer "_dmarc.$DOMAIN" TXT | awk '{print $2}') $(ask +noall +answer "far.$DOMAIN" A | awk '{print $2}') $(ask +noall +answer "odd.$DOMAIN" TXT | awk '{print $2}')" "60 86400 7200"

echo
echo "## 6. What is refused writes nothing"
refused() { # refused WHAT STATUS
  if [ "$code" = "$2" ]; then pass "$1 (HTTP $code): $(said)"; else fail "$1 (HTTP $code: $(said))"; fi
}
zone
before="$serial"
preview "$WORK/cpanel.db"
take "$WORK/cpanel.db" "$((serial - 1))" cpanel A
refused "an import against an older serial" 409
take "$WORK/cpanel.db" "$serial" @ A
refused "a record the preview leaves out" 422
printf 'other A 198.51.100.7\n' > "$WORK/other.db"
take "$WORK/other.db" "$serial" other A
refused "another file than the one looked at" 422
# shellcheck disable=SC2016 # a zone file's own word
printf '$INCLUDE /etc/passwd\n' > "$WORK/include.db"
preview "$WORK/include.db"
refused "a file with \$INCLUDE" 422
# shellcheck disable=SC2016 # the same
printf '$GENERATE 1-60000 h$ A 198.51.100.1\n' > "$WORK/generate.db"
preview "$WORK/generate.db"
refused "a file with \$GENERATE" 422
head -c 262145 /dev/zero | tr '\0' ';' > "$WORK/large.db"
preview "$WORK/large.db"
refused "a file over 256 KiB" 422
printf '@ MX 10 gone.%s.\n' "$DOMAIN" > "$WORK/nohost.db"
preview "$WORK/nohost.db"
take "$WORK/nohost.db" "$serial" @ MX
refused "an MX record for a name without an address" 422
preview "$WORK/cpanel.db"
systemctl stop pdns
take "$WORK/cpanel.db" "$serial" cpanel A
refused "an import while PowerDNS is stopped" 503
systemctl start pdns
for _ in $(seq 1 30); do [ -n "$(ss -Hlnt 'sport = :18053')" ] && break; sleep 1; done
same "the zone's serial is as it was after all of these" "$(dig_serial)" "$before"

echo
echo "## 7. Taking it down"
zone
call POST "$SITE/dns/disable" "$(body disable "{\"expected_revision\":$revision,\"expected_serial\":$serial}")"
same "DNS hosting is turned off (HTTP 200)" "$code" 200
call GET "$SITE"
call POST "$SITE/delete" "$(body delete "{\"confirm_domain\":\"$DOMAIN\",\"expected_revision\":$(answer "d['revision']")}")"
check "the website is deleted (HTTP $code)" test "$code" -lt 300

echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; fi
exit "$((fails > 0))"
