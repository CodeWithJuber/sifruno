#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh dns copies it in). Proves DNS
# hosting against the real PowerDNS: the installer's --dns steps under
# enforcing SELinux, what the server listens on and what a website's own
# processes can and cannot reach on loopback, and the broker's zone
# operations read back with dig. Prints PASS/FAIL per check, and what it
# read. The names are under proof.test and the address is a documentation
# one: nothing outside the VM is asked and nothing is delegated here.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
KEY=/etc/sifruno/pdns-api.key
CONF=/etc/pdns/pdns.conf
API=http://127.0.0.1:18053
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
STARTED="$(date '+%m/%d/%Y %H:%M:%S')"
A_USER="dna${RUNID}"
B_USER="dnb${RUNID}"
A_DOMAIN="${A_USER}.proof.test"
B_DOMAIN="shop.${A_DOMAIN}"
NS1="ns1.${RUNID}.proof.test"
NS2="ns2.${RUNID}.proof.test"
ADDRESS=203.0.113.10
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
field() { python3 -c "import json,sys; print(json.load(sys.stdin)$1)"; }
revision() { python3 -c "import json,sys; d=json.load(sys.stdin); print(d.get('account', d)['revision'])"; }
ask() { dig +norecurse +time=5 +tries=2 @127.0.0.1 "$@"; }
short() { ask +short "$@" | sort | paste -sd ' ' -; }
status() { ask "$@" | sed -n 's/.*status: \([A-Z]*\),.*/\1/p' | head -1; }
# refused WHAT WORDS COMMAND...: the broker refuses the command, saying WORDS.
refused() {
  local what="$1" words="$2" out
  shift 2
  if out="$(drive "$@" 2>&1)"; then
    fail "$what (it was accepted)"
  elif grep -qF -- "$words" <<<"$out"; then
    pass "$what: $(tail -1 <<<"$out")"
  else
    fail "$what (it said: $(tail -1 <<<"$out"))"
  fi
}
as_user() { # as_user USER COMMAND...
  local uid
  uid="$(id -u "$1")"
  setpriv --reuid="$uid" --regid="$uid" --clear-groups -- "${@:2}"
}
installer() { # the installer's DNS steps, as main runs them with --dns
  # In a subshell, because install.sh turns on errexit.
  # shellcheck disable=SC1091,SC2034
  (SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 . "$BIN/install.sh" && DNS=yes &&
    step_repositories && step_packages && step_pdns_key && step_pdns &&
    for change in ${CHANGES[@]+"${CHANGES[@]}"}; do echo "  changed: $change"; done)
}

echo "# DNS hosting with PowerDNS"
echo "# $(date -u +%FT%TZ)  $(cat /etc/almalinux-release)  kernel $(uname -r)  SELinux $(getenforce)"
echo "# account A $A_USER ($A_DOMAIN), account B $B_USER ($B_DOMAIN), name servers $NS1 and $NS2, address $ADDRESS"

echo
echo "## 1. The installer's --dns steps"
check "SELinux is enforcing" test "$(getenforce)" = Enforcing
installer || fail "the installer's DNS steps run"
pid="$(systemctl show -P MainPID pdns)"
echo "  $(rpm -q pdns pdns-backend-lmdb | paste -sd ' ' -), pid $pid, $(ps -o user=,label= -p "$pid")"
check "pdns is enabled and active" bash -c 'systemctl is-enabled --quiet pdns && systemctl is-active --quiet pdns'
check "it runs as the pdns user, confined as pdns_t" bash -c "ps -o user=,label= -p $pid | grep -qE '^pdns +[a-z_]+:[a-z_]+:pdns_t:'"
ss -Hlntup "sport = :53 or sport = :18053" | awk '{print "  " $1, $5, $7}'
check "DNS listens on port 53 over UDP and TCP" bash -c '[ -n "$(ss -Hlnu "sport = :53")" ] && [ -n "$(ss -Hlnt "sport = :53")" ]'
check "the API listens on 127.0.0.1:18053 and nowhere else" test "$(ss -Hlnt 'sport = :18053' | awk '{print $4}')" = 127.0.0.1:18053
check "SELinux knows the port under the type PowerDNS may use" bash -c "semanage port -l -C | grep -qE '^transproxy_port_t +tcp +18053$'"
check "the key file is root's, 0600" test "$(stat -c '%U:%G %a' "$KEY")" = "root:root 600"
check "PowerDNS's config is root:pdns, 0640" test "$(stat -c '%U:%G %a' "$CONF")" = "root:pdns 640"
check "the key itself is not in PowerDNS's config" bash -c "! grep -qF -- \"\$(cat $KEY)\" $CONF"
check "nor in any process's arguments" bash -c "! ps -eo args= | grep -vF 'ps -eo' | grep -qF -f $KEY"
check "nor in the journal" bash -c "! journalctl -b --no-pager -o cat | grep -qF -f $KEY"
second="$(installer 2>&1)"
check "a second run changes nothing" bash -c "! grep '^  changed' <<<\"\$0\"" "$second"
check "and leaves PowerDNS running as it was" test "$(systemctl show -P MainPID pdns)" = "$pid"

echo
echo "## 2. The broker makes a zone, and dig reads it"
ols_user="$(awk '$1=="user"{print $2; exit}' "$LSWS/conf/httpd_config.conf")"
systemctl stop sifruno-broker-proof 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
check "the broker started" test -S "$SOCKET"
a="$(drive create --username "$A_USER" --domain "$A_DOMAIN" --reason 'DNS proof, account A')" || fail "broker creates account A"
b="$(drive create --username "$B_USER" --domain "$B_DOMAIN" --reason 'DNS proof, account B')" || fail "broker creates account B"
a_id="$(field '["id"]' <<<"$a")"
b_id="$(field '["id"]' <<<"$b")"
a_rev="$(revision <<<"$a")"
b_rev="$(revision <<<"$b")"
check "before a zone is made the server refuses the name (REFUSED)" test "$(status "$A_DOMAIN" SOA)" = REFUSED
refused "a zone around another account's website is refused" "taken" dns-enable --id "$a_id" --revision "$a_rev" --ns "$NS1" --ns "$NS2" --address "$ADDRESS"
drive delete --id "$b_id" --revision "$b_rev" --reason 'DNS proof, B out of the way' >/dev/null || fail "broker deletes account B"
zone="$(drive dns-enable --id "$a_id" --revision "$a_rev" --ns "$NS1" --ns "$NS2" --address "$ADDRESS")" || fail "the broker makes A's zone"
serial="$(field '["serial"]' <<<"$zone")"
echo "  zone serial $serial; dig answers:"
for query in "$A_DOMAIN SOA" "$A_DOMAIN NS" "$A_DOMAIN A" "www.$A_DOMAIN A"; do
  # shellcheck disable=SC2086 # a name and a type
  ask +noall +answer $query | sed '/^$/d; s/^/    /'
done
check "the two name servers are the ones given" test "$(short "$A_DOMAIN" NS)" = "$NS1. $NS2."
check "the domain and www point at this server's address" test "$(short "$A_DOMAIN" A) $(short "www.$A_DOMAIN" A)" = "$ADDRESS $ADDRESS"
check "the answer is authoritative" bash -c "dig +norecurse @127.0.0.1 $A_DOMAIN A | grep -qE '^;; flags: qr aa'"
check "over TCP too" test "$(short +tcp "$A_DOMAIN" A)" = "$ADDRESS"
check "a name that is not there is NXDOMAIN" test "$(status "nothing.$A_DOMAIN" A)" = NXDOMAIN
check "names outside the hosted zones are refused, not looked up" test "$(dig +recurse +time=5 +tries=1 @127.0.0.1 example.com A | sed -n 's/.*status: \([A-Z]*\),.*/\1/p' | head -1)" = REFUSED

echo
echo "## 3. Records"
# setting NAME TYPE TTL VALUES...: the broker sets the record set; serial moves on.
setting() {
  local out name="$1" type="$2" ttl="$3" args=() v
  shift 3
  for v in "$@"; do args+=(--value "$v"); done
  out="$(drive dns-set --id "$a_id" --revision "$a_rev" --serial "$serial" --name "$name" --type "$type" --ttl "$ttl" ${args[@]+"${args[@]}"})" || { fail "the broker sets $name $type"; return 1; }
  serial="$(field '["serial"]' <<<"$out")"
}
dkim="v=DKIM1; k=rsa; p=$(head -c 294 /dev/zero | base64 -w0 | tr A B)"
old_serial="$serial"
setting app A 300 198.51.100.7
check "an A record answers" test "$(short "app.$A_DOMAIN" A)" = 198.51.100.7
check "with its own TTL" test "$(ask +noall +answer "app.$A_DOMAIN" A | awk '{print $2}')" = 300
check "the zone's serial moved on ($old_serial to $serial)" test "$serial" -gt "$old_serial"
check "and dig sees that serial" test "$(short "$A_DOMAIN" SOA | awk '{print $3}')" = "$serial"
setting app AAAA 300 2001:db8::7
check "an AAAA record answers" test "$(short "app.$A_DOMAIN" AAAA)" = 2001:db8::7
setting docs CNAME 3600 "$A_DOMAIN"
check "a CNAME answers" test "$(short "docs.$A_DOMAIN" CNAME)" = "$A_DOMAIN."
setting @ MX 3600 "10 mail.$A_DOMAIN" "20 mail2.example.net"
check "two MX values answer" test "$(short "$A_DOMAIN" MX)" = "10 mail.$A_DOMAIN. 20 mail2.example.net."
setting @ TXT 3600 'v=spf1 mx -all' 'say "hello"; ok\'
check "TXT values keep their quotes, semicolon and backslash" test "$(ask +short "$A_DOMAIN" TXT | sort)" = "$(printf '%s\n' '"say \"hello\"; ok\\"' '"v=spf1 mx -all"' | sort)"
setting default._domainkey TXT 3600 "$dkim"
check "a DKIM key longer than one string answers whole" test "$(ask +short "default._domainkey.$A_DOMAIN" TXT | sed 's/" "//g; s/^"//; s/"$//; s/\\;/;/g')" = "$dkim"
setting '*' A 3600 198.51.100.9
check "a wildcard answers for a name without its own record" test "$(short "anything.$A_DOMAIN" A)" = 198.51.100.9
setting app A 600 198.51.100.7 198.51.100.8
check "a changed set replaces the old one" test "$(short "app.$A_DOMAIN" A)" = "198.51.100.7 198.51.100.8"
setting app A 0
check "a set with no values is removed" test -z "$(ask +short "app.$A_DOMAIN" A)"
check "and the other set of that name stays" test "$(short "app.$A_DOMAIN" AAAA)" = 2001:db8::7

echo
echo "## 4. What the broker refuses"
refused "a change against an older serial" "conflict" dns-set --id "$a_id" --revision "$a_rev" --serial "$old_serial" --name late --type A --ttl 300 --value 198.51.100.1
refused "a CNAME beside other records" "CNAME" dns-set --id "$a_id" --revision "$a_rev" --serial "$serial" --name app --type CNAME --ttl 300 --value "$A_DOMAIN"
refused "the SOA record" "invalid" dns-set --id "$a_id" --revision "$a_rev" --serial "$serial" --name @ --type SOA --ttl 300 --value "x y 1 1 1 1 1"
refused "the zone's name servers" "invalid" dns-set --id "$a_id" --revision "$a_rev" --serial "$serial" --name @ --type NS --ttl 300 --value "ns.example.net"
refused "a name outside the zone" "invalid" dns-set --id "$a_id" --revision "$a_rev" --serial "$serial" --name "www.example.net." --type A --ttl 300 --value 198.51.100.1
check "the zone is unchanged after all of these" test "$(short "$A_DOMAIN" SOA | awk '{print $3}')" = "$serial"

echo
echo "## 5. A website's own processes on loopback"
check "the site's user cannot read the key" bash -c "! setpriv --reuid=$(id -u "$A_USER") --regid=$(id -u "$A_USER") --clear-groups -- cat $KEY"
for path in /api/v1/servers/localhost/zones / /metrics; do
  code="$(as_user "$A_USER" curl -s -o /dev/null -w '%{http_code}' "$API$path")"
  echo "  GET $path without the key: $code"
  check "$path gives it nothing" bash -c "[ '$code' = 401 ] || [ '$code' = 404 ]"
done
axfr="$(as_user "$A_USER" dig +time=5 +tries=1 @127.0.0.1 "$A_DOMAIN" AXFR 2>&1)"
grep -iE 'failed|refused' <<<"$axfr" | head -2 | sed 's/^/  /'
check "it cannot copy a whole zone" bash -c "! grep -qE 'IN[[:space:]]+(SOA|MX|TXT)' <<<\"\$0\"" "$axfr"

echo
echo "## 6. Deleting, PowerDNS stopped, and a restart"
refused "deleting the account while its zone is hosted" "still hosted" delete --id "$a_id" --revision "$a_rev" --reason 'DNS proof'
systemctl stop pdns
refused "reading the zone while PowerDNS is stopped" "unavailable" dns-show --id "$a_id"
refused "deleting the account while PowerDNS cannot say" "did not say" delete --id "$a_id" --revision "$a_rev" --reason 'DNS proof'
systemctl start pdns
for _ in $(seq 1 30); do [ -n "$(ss -Hlnt 'sport = :18053')" ] && break; sleep 1; done
check "the records are there after PowerDNS restarts" test "$(short "$A_DOMAIN" MX) $(short "$A_DOMAIN" SOA | awk '{print $3}')" = "10 mail.$A_DOMAIN. 20 mail2.example.net. $serial"
shown="$(drive dns-show --id "$a_id")"
check "the broker reads them back the same" test "$(python3 -c "import json,sys; d=json.load(sys.stdin); print([s['values'] for s in d['record_sets'] if (s['name'],s['type'])==('default._domainkey','TXT')][0][0])" <<<"$shown")" = "$dkim"
echo "  journal: $(python3 -c "import json,sys; print(', '.join(e['action'] for e in json.load(sys.stdin)['recent']))" <<<"$shown")"
drive dns-disable --id "$a_id" --revision "$a_rev" --serial "$serial" >/dev/null || fail "the broker removes the zone"
check "after hosting is turned off the server refuses the name" test "$(status "$A_DOMAIN" A)" = REFUSED
check "and the account can be deleted" drive delete --id "$a_id" --revision "$a_rev" --reason 'DNS proof done'
check "its user is gone" bash -c "! id $A_USER"

echo
echo "## 7. SELinux"
# LMDB asks what kind of filesystem its file is on (fstatfs), which EL9's
# policy does not let pdns_t do; LMDB carries on without the answer.
# shellcheck disable=SC2086 # a date and a time
denials="$(ausearch --input-logs -m AVC,USER_AVC -ts $STARTED 2>/dev/null | grep 'denied' | grep -E 'pdns|sifruno|hostbroker' || true)"
known="$(grep -c 'denied  { getattr } .*tclass=filesystem' <<<"$denials")"
other="$(grep -v 'denied  { getattr } .*tclass=filesystem' <<<"$denials" || true)"
echo "  LMDB's question about its filesystem, denied and harmless: $known"
[ -z "$other" ] || printf '%s\n' "$other" | head -5 | sed 's/^/  /'
check "no other denial for PowerDNS or the broker during this proof" test -z "$other"

systemctl stop sifruno-broker-proof
echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; fi
exit "$((fails > 0))"
