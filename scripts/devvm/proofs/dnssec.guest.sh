#!/usr/bin/env bash
# DNSSEC for a website's DNS zone, guest side (proof.sh dnssec copies it
# in). Runs as root in the dev VM:  dnssec.guest.sh DIR PORT
# DIR holds the panel (sifruno, dist.tgz, state.tgz) and the test's zone
# file (cpanel.db). The panel listens on 127.0.0.1:PORT as sifpanel with
# the broker and the PowerDNS that proof.sh dns installed. The panel signs
# the zone, and a resolver that checks DNSSEC (unbound, from AlmaLinux's
# packages) and delv say whether the domain works.
#
# The world outside this server is played by a network namespace, removed
# at the end: at 192.0.2.3 the registry of proof.test (a second PowerDNS,
# signed), which holds the domain's NS and DS records as a registrar sets
# them; at 192.0.2.4 the domain's old DNS host (a third, signed with
# another key); at 192.0.2.2 the resolver, which trusts the registry's key
# as others trust the root's. Only the panel's own /etc/resolv.conf names
# that resolver. Nothing outside the VM is asked, but for the package of
# unbound when it is not installed yet; its service stays off.
#
# The DS record belongs at the registrar two days after the last of the name
# servers' change and the signing. In most sections the resolver's memory is
# emptied after each change at the registrar, as if two days had passed; in
# section 9 it is not, and times to live of a minute stand for the two days.
# Prints PASS/FAIL per check and what it read.
set -uo pipefail

DIR="${1:?usage: dnssec.guest.sh DIR PORT}"
PORT="${2:?usage: dnssec.guest.sh DIR PORT}"
BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
API="http://127.0.0.1:$PORT"
RUNID="$(date +%s)"
PARENT=proof.test
DOMAIN="dsk${RUNID: -5}.$PARENT"
NS1="ns1.$PARENT"
NS2="ns2.$PARENT"
ADDRESS=203.0.113.10
OLD=198.51.100.7 # the website at the domain's old host
NETNS=sifruno-dnssec
RESOLVER=192.0.2.2
REGISTRY=192.0.2.3
OLDHOST=192.0.2.4
WORK="$(mktemp -d /root/dnssec.XXXXXX)"
JAR="$WORK/cookies"
CSRF=""
looked=0
stopped=0
ns_ttl=300
remember=""
pids=()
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
answer() { python3 -c "import json,sys; d=json.load(open(sys.argv[1])); print(eval(sys.argv[2], {'d': d}))" "$WORK/answer.json" "$1" 2>/dev/null; }
# call METHOD PATH [BODYFILE]: the answer goes to $WORK/answer.json, the
# status to $code. Bodies go through files, never arguments.
call() {
  local data=()
  [ -n "${3:-}" ] && data=(--data "@$3")
  code="$(curl -s -o "$WORK/answer.json" -w '%{http_code}' -b "$JAR" -c "$JAR" -H "Origin: $API" -H "X-CSRF-Token: $CSRF" \
    -H 'Content-Type: application/json' -X "$1" ${data[@]+"${data[@]}"} "$API$2")"
  cat "$WORK/answer.json" >> "$WORK/answers.log"
}
body() { printf '%s' "$2" > "$WORK/$1.json"; echo "$WORK/$1.json"; }
said() { answer "d.get('detail', '')"; }
# zone: reads the zone as the panel answers it; $revision and $serial.
zone() {
  call GET "$SITE/dns"
  revision="$(answer "d['revision']")"
  serial="$(answer "d.get('serial', 0)")"
}
# change WHAT [JSON]: one change of the zone as it is now, such as sign.
change() {
  zone
  call POST "$SITE/dns/$1" "$(body change "{\"expected_revision\":$revision,\"expected_serial\":$serial${2:+,$2}}")"
}
# until_after START SECONDS: waits until so long after $(date +%s) was START.
until_after() {
  local left=$(($1 + $2 - $(date +%s)))
  [ "$left" -le 0 ] || sleep "$left"
}
# checked WHAT WANT: what "Check the name servers" says of the two. It may
# be asked once in five seconds, and so may a stop, each by itself.
dns_check() {
  until_after "$looked" 6
  call GET "$SITE/dns-check"
  looked="$(date +%s)" # the panel counts from the end of a check
}
checked() {
  dns_check
  same "$1" "$(answer "d['name_servers']['state'] + ', ' + d['ds']['state']")" "$2"
}
stopping() { # stopping unsign|disable [TYPED]
  until_after "$stopped" 6
  change "$1" ${2:+"\"confirm_domain\":\"$2\""}
  stopped="$(date +%s)"
}
marked() { answer "any(e.get('location') == 'body.confirm_domain' for e in d.get('errors') or [])"; }

# What a visitor behind the resolver gets: NOERROR, SERVFAIL or NXDOMAIN,
# with "checked" when the resolver found the signatures right.
visitor() {
  dig +time=8 +tries=1 "@$RESOLVER" "$@" |
    awk '/status:/{sub(/.*status: /, ""); sub(/,.*/, ""); s=$0} /^;; flags:/{sub(/;[^;]*$/, ""); if ($0 " " ~ / ad /) c=" checked"} END{print s c}'
}
address() { dig +short +time=8 +tries=1 "@$RESOLVER" "$1" A | paste -sd ' ' -; }
# delved NAME TYPE: delv does the checking itself, from the registry's key.
delved() { delv -a "$WORK/anchor" +root="$PARENT" "@$RESOLVER" "$@" 2>&1 | awk '/^; .*(validated|unsigned)/{exit} END{sub(/^;+ */, ""); print}'; }
# validated WHAT NAME TYPE [NAME TYPE...]: the resolver and delv both find
# the signatures of each answer right, also when it says "not there".
validated() {
  local what="$1" bad="" r d
  shift
  while [ $# -gt 1 ]; do
    r="$(visitor "$1" "$2")"
    d="$(delved "$1" "$2")"
    case "$r/$d" in
      "NOERROR checked/fully validated" | "NOERROR checked/negative response, fully validated" | "NXDOMAIN checked/negative response, fully validated") ;;
      *) bad="$bad $1 $2: $r, $d;" ;;
    esac
    shift 2
  done
  if [ -z "$bad" ]; then pass "$what"; else fail "$what (${bad# })"; fi
}
# The registrar's side.
registry() { pdnsutil --config-dir="$WORK/registry" "$@" > "$WORK/pdnsutil.log" 2>&1 || { fail "the registry: $*"; cat "$WORK/pdnsutil.log"; }; }
forget() {
  [ -z "$remember" ] || return 0
  unbound-control -c "$WORK/unbound.conf" flush_zone "$PARENT" >/dev/null && unbound-control -c "$WORK/unbound.conf" flush_infra all >/dev/null
}
registrar_ns() {
  registry rrset replace "$PARENT" "$DOMAIN" NS "$ns_ttl" "$@"
  registry zone rectify "$PARENT"
  forget
}
registrar_ds() { # registrar_ds [RECORD...]: sets them, or removes what is there
  if [ -n "${1:-}" ]; then registry rrset replace "$PARENT" "$DOMAIN" DS 300 "$@"; else registry rrset delete "$PARENT" "$DOMAIN" DS; fi
  registry zone rectify "$PARENT"
  forget
}
# strict yes|no: whether the resolver goes by the strongest kind of DS record
# only. Its own default is no: one that fits is enough.
strict() {
  unbound-control -c "$WORK/unbound.conf" set_option harden-algo-downgrade: "$1" >/dev/null || fail "the resolver set to strict: $1"
  forget
}
# no_ds_for SECONDS: how long others keep the registry's "no DS record".
no_ds_for() {
  registry rrset replace "$PARENT" "$PARENT" SOA 300 "registry.$PARENT. hostmaster.$PARENT. 1 10800 3600 604800 $1"
  registry zone rectify "$PARENT"
  forget
}
# ds_of TYPE FLAGS PROTOCOL ALGORITHM KEY: the DS record of the domain's key
# with that digest type (RFC 4034, 5.1.4); its tag is the panel's.
ds_of() {
  python3 - "$DOMAIN" "${ds%% *}" "$@" <<'PY'
import base64, hashlib, sys
name, tag, kind, flags, protocol, algorithm, key = sys.argv[1:]
owner = b''.join(bytes([len(p)]) + p.encode() for p in name.split('.')) + b'\0'
data = owner + int(flags).to_bytes(2, 'big') + bytes([int(protocol), int(algorithm)]) + base64.b64decode(key)
print(tag, algorithm, kind, {'1': hashlib.sha1, '2': hashlib.sha256, '4': hashlib.sha384}[kind](data).hexdigest())
PY
}
panel_ds() { answer "'{key_tag} {algorithm} {digest_type} {digest}'.format(**d['keys'][0])"; }
# server NAME ADDRESS ZONE FILE: a signed PowerDNS of its own, in the namespace.
server() {
  mkdir -p "$WORK/$1"
  printf '%s\n' launch=lmdb "lmdb-filename=$WORK/$1/pdns.lmdb" "socket-dir=$WORK/$1" "local-address=$2" local-port=53 \
    cache-ttl=0 query-cache-ttl=0 negquery-cache-ttl=0 dnssec-key-cache-ttl=0 zone-cache-refresh-interval=0 \
    security-poll-suffix= disable-axfr=yes > "$WORK/$1/pdns.conf"
  local step
  for step in "zone load $3 $4" "zone secure $3" "zone rectify $3"; do
    # shellcheck disable=SC2086 # the words of one command
    pdnsutil --config-dir="$WORK/$1" $step > "$WORK/pdnsutil.log" 2>&1 || { fail "$1: $step"; cat "$WORK/pdnsutil.log"; }
  done
  ip netns exec "$NETNS" pdns_server --config-dir="$WORK/$1" --daemon=no --guardian=no > "$WORK/$1/log" 2>&1 &
  pids+=("$!")
  answers "$2" "$3"
}
answers() { # answers ADDRESS ZONE: waits until the server there does
  for _ in $(seq 1 30); do [ -n "$(dig +short +time=1 +tries=1 "@$1" "$2" SOA)" ] && return; sleep 0.5; done
  fail "a DNS server at $1 for $2"
}
resolver() {
  ip netns exec "$NETNS" unbound -d -c "$WORK/unbound.conf" > "$WORK/unbound.out" 2>&1 &
  resolver_pid=$!
  answers "$RESOLVER" "$PARENT"
}
# shellcheck disable=SC2317 # called by the EXIT trap below
cleanup() {
  pkill -x sifruno 2>/dev/null
  systemctl stop sifruno-broker-proof 2>/dev/null
  kill ${pids[@]+"${pids[@]}"} ${resolver_pid:+"$resolver_pid"} 2>/dev/null
  wait 2>/dev/null
  ip netns del "$NETNS" 2>/dev/null
  ip link del sifdnssec0 2>/dev/null
  rm -rf -- "$WORK"
}

echo "# DNSSEC for a website's DNS zone"
if ! rpm -q unbound >/dev/null 2>&1; then dnf -y -q install unbound >/dev/null 2>&1; fi
echo "# $(date -u +%FT%TZ)  $(cat /etc/almalinux-release)  $(rpm -q pdns unbound bind-utils | paste -sd ' ' -)  SELinux $(getenforce)"
echo "# website $DOMAIN, this server $ADDRESS ($NS1 and $NS2)"
echo "# outside: the resolver $RESOLVER, the registry of $PARENT $REGISTRY, the domain's old DNS host $OLDHOST"
if ! systemctl is-active --quiet pdns; then
  fail "PowerDNS runs: run proof.sh dns first, it installs it"
  rm -rf -- "$WORK"
  exit 1
fi
trap cleanup EXIT
cd "$DIR" || exit 1

echo
echo "## 1. The world outside: a domain with DNSSEC at its old DNS host"
ip netns del "$NETNS" 2>/dev/null
ip link del sifdnssec0 2>/dev/null
if ! (
  set -e
  ip netns add "$NETNS"
  ip link add sifdnssec0 type veth peer name sifdnssec1 netns "$NETNS"
  ip addr add 192.0.2.1/29 dev sifdnssec0
  ip addr add "$ADDRESS/32" dev sifdnssec0
  ip link set sifdnssec0 up
  ip -n "$NETNS" link set lo up
  for address in "$RESOLVER" "$REGISTRY" "$OLDHOST"; do ip -n "$NETNS" addr add "$address/29" dev sifdnssec1; done
  ip -n "$NETNS" link set sifdnssec1 up
  ip -n "$NETNS" route add default via 192.0.2.1
); then
  fail "a network of its own for the world outside"
  exit 1
fi
cat > "$WORK/old.zone" <<ZONE
\$TTL 40
@ IN SOA ns1.old.$PARENT. hostmaster.$DOMAIN. 1 10800 3600 604800 300
@ IN NS ns1.old.$PARENT.
@ IN NS ns2.old.$PARENT.
@ IN A $OLD
www IN A $OLD
ZONE
cat > "$WORK/registry.zone" <<ZONE
\$TTL 300
@ IN SOA registry.$PARENT. hostmaster.$PARENT. 1 10800 3600 604800 300
@ IN NS registry.$PARENT.
registry IN A $REGISTRY
ns1 IN A $ADDRESS
ns2 IN A $ADDRESS
ns1.old IN A $OLDHOST
ns2.old IN A $OLDHOST
${DOMAIN%%.*} IN NS ns1.old.$PARENT.
${DOMAIN%%.*} IN NS ns2.old.$PARENT.
ZONE
server oldhost "$OLDHOST" "$DOMAIN" "$WORK/old.zone"
server registry "$REGISTRY" "$PARENT" "$WORK/registry.zone"
old_ds="$(pdnsutil --config-dir="$WORK/oldhost" zone export-ds "$DOMAIN" 2>/dev/null | sed -n 's/.* IN DS \([0-9]* 13 2 [0-9a-f]*\).*/\1/p' | head -1)"
key="$(pdnsutil --config-dir="$WORK/registry" zone export-dnskey "$PARENT" "$(pdnsutil --config-dir="$WORK/registry" zone list-keys "$PARENT" 2>/dev/null | awk '/cryptokeys/{for (i=1;i<NF;i++) if ($(i+1)=="cryptokeys") print $i}')" 2>/dev/null | sed -n 's/.*DNSKEY \(257 3 13 .*\)/\1/p' | head -1)"
if [ -z "$old_ds" ] || [ -z "$key" ]; then fail "the registry and the old host are signed"; exit 1; fi
printf 'trust-anchors { "%s" static-key %s "%s"; };\n' "$PARENT." "${key% *}" "${key##* }" > "$WORK/anchor"
cat > "$WORK/unbound.conf" <<CONF
server:
  interface: $RESOLVER
  access-control: 192.0.2.0/29 allow
  username: ""
  chroot: ""
  directory: "$WORK"
  pidfile: "$WORK/unbound.pid"
  use-syslog: no
  do-ip6: no
  module-config: "validator iterator"
  local-zone: "test." nodefault
  trust-anchor: "$PARENT. DNSKEY $key"
stub-zone:
  name: "$PARENT."
  stub-addr: $REGISTRY
remote-control:
  control-enable: yes
  control-interface: $WORK/unbound.ctl
  control-use-cert: no
CONF
resolver
registrar_ds "$old_ds"
validated "the domain works there, and its signatures are right" "$DOMAIN" A "www.$DOMAIN" A
same "it leads to the old server" "$(address "$DOMAIN")" "$OLD"
echo "  the registrar has DS $old_ds"

echo
echo "## 2. The broker, the panel and a website with a zone"
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
check "the broker started" test -S "$SOCKET"
tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$DIR" && chmod 0755 sifruno
restorecon -R "$DIR" 2>/dev/null
pkill -x sifruno 2>/dev/null
# The panel sees a /etc/resolv.conf of its own; the VM's stays as it is.
echo "nameserver $RESOLVER" > "$WORK/resolv.conf"
unshare --mount sh -c "mount --bind '$WORK/resolv.conf' /etc/resolv.conf && exec runuser -u sifpanel -- sh -c \"nohup ./sifruno --listen 127.0.0.1:$PORT --sites-listen '' --state ./state --ui ./dist \
  --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf \
  --dns-ns1 $NS1 --dns-ns2 $NS2 --dns-ip $ADDRESS > panel.log 2>&1 &\""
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
same "its DNS zone is made here (HTTP 200)" "$code" 200
[ "$code" = 200 ] || { echo "  it said: $(said)"; exit 1; }
same "and it is not signed" "$(answer "d['signed'], d['keys']")" "(False, [])"
same "the resolver reaches this server's PowerDNS" "$(ip netns exec "$NETNS" dig +short +time=5 +tries=1 "@$ADDRESS" "$DOMAIN" A)" "$ADDRESS"

echo
echo "## 3. A DS record of the old DNS host"
checked "the check sees it before the move: other name servers, a DS record that does not fit" "points_elsewhere, does_not_fit"
registrar_ns "$NS1" "$NS2"
same "the wrong way round, name servers first: the domain does not work any more" "$(visitor "$DOMAIN" A)" SERVFAIL
echo "  delv says: $(delved "$DOMAIN" A)"
checked "the check says the DS record does not fit" "not_checked, does_not_fit"
registrar_ds
same "the DS record removed: the domain works, without DNSSEC" "$(visitor "$DOMAIN" A) $(address "$DOMAIN")" "NOERROR $ADDRESS"
checked "the check: these name servers, and no DS record" "points_here, none"

echo
echo "## 4. Signing"
zone
before="$serial"
change sign
same "the zone is signed (HTTP 200)" "$code" 200
[ "$code" = 200 ] || { echo "  it said: $(said)"; exit 1; }
same "with one key, algorithm 13, and a SHA-256 digest" "$(answer "[(k['algorithm'], k['algorithm_name'], k['flags'], k['digest_type'], len(k['digest'])) for k in d['keys']]")" "[(13, 'ECDSAP256SHA256', 257, 2, 64)]"
same "the serial moved on by one" "$(answer "d['serial']")" "$((before + 1))"
same "and is what PowerDNS serves" "$(dig +short +norecurse @127.0.0.1 "$DOMAIN" SOA | awk '{print $3}')" "$((before + 1))"
ds="$(panel_ds)"
dnskey="$(answer "'{flags} 3 {algorithm} {public_key}'.format(**d['keys'][0])")"
echo "  the panel shows DS $ds"
same "the DNSKEY it shows is the one PowerDNS serves" "$(dig +short +norecurse +nosplit @127.0.0.1 "$DOMAIN" DNSKEY)" "$dnskey"
same "without a DS record at the registrar nothing changes for visitors" "$(visitor "$DOMAIN" A)" NOERROR
checked "the check: no DS record yet" "points_here, none"
registrar_ds "$ds"
validated "with the DS record as the panel shows it, the domain's answers are right for the resolver and for delv" "$DOMAIN" A "www.$DOMAIN" A "$DOMAIN" NS "$DOMAIN" SOA "$DOMAIN" DNSKEY
validated "so are a name and a type that are not there" "nothing.$DOMAIN" A "$DOMAIN" MX
checked "the check: the DS record fits" "points_here, fits"
change sign
same "signing again keeps the key and the serial" "$code $(panel_ds) $(answer "d['serial']")" "200 $ds $((before + 1))"

echo
echo "## 5. Records of a signed zone"
change records '"name":"_dmarc","type":"TXT","ttl":300,"values":["v=DMARC1; p=none"]'
same "a TXT record is added (HTTP 200)" "$code" 200
change records '"name":"*.shop","type":"A","ttl":300,"values":["198.51.100.20"]'
same "a wildcard too" "$code" 200
change records "\"name\":\"blog\",\"type\":\"CNAME\",\"ttl\":300,\"values\":[\"www.$DOMAIN\"]"
same "and a CNAME" "$code" 200
validated "all three are right, the wildcard's names too" "_dmarc.$DOMAIN" TXT "a.shop.$DOMAIN" A "b.c.shop.$DOMAIN" A "blog.$DOMAIN" A
validated "and so is what they are not" "a.shop.$DOMAIN" AAAA "shop.$DOMAIN" A "blog.$DOMAIN" MX "x.blog.$DOMAIN" A "nothing.$DOMAIN" A
sed "s/example\.com/$DOMAIN/g" "$DIR/cpanel.db" > "$WORK/cpanel.db"
zone
python3 -c "import json,sys; print(json.dumps({'expected_revision': int(sys.argv[2]), 'text': open(sys.argv[1]).read()}))" "$WORK/cpanel.db" "$revision" > "$WORK/body.json"
call POST "$SITE/dns/import/preview" "$WORK/body.json"
cp "$WORK/answer.json" "$WORK/preview.json"
python3 - "$WORK/preview.json" "$WORK/cpanel.db" "$revision" "$serial" > "$WORK/body.json" <<'PY'
import json, sys
p = json.load(open(sys.argv[1]))
take = [{'name': r['name'], 'type': r['type']} for r in p['records'] if r['take']]
print(json.dumps({'expected_revision': int(sys.argv[3]), 'expected_serial': int(sys.argv[4]), 'expected_plan': p['plan'], 'text': open(sys.argv[2]).read(), 'take': take}))
PY
call POST "$SITE/dns/import" "$WORK/body.json"
same "a zone file is imported (HTTP 200)" "$code" 200
[ "$code" = 200 ] || echo "  it said: $(said)"
forget
validated "its mail records are right" "$DOMAIN" MX "mail.$DOMAIN" A "$DOMAIN" TXT "default._domainkey.$DOMAIN" TXT "_domainkey.$DOMAIN" TXT
change records '"name":"_dmarc","type":"TXT","ttl":300,"values":["v=DMARC1; p=reject"]'
change records '"name":"*.shop","type":"A"'
same "a record is removed (HTTP 200)" "$code" 200
forget
same "the resolver has the changed text" "$(dig +short +time=8 +tries=1 "@$RESOLVER" "_dmarc.$DOMAIN" TXT)" '"v=DMARC1; p=reject"'
validated "a changed and a removed record are right too" "_dmarc.$DOMAIN" TXT "a.shop.$DOMAIN" A "$DOMAIN" A
zone
same "the key is the same one" "$(panel_ds)" "$ds"

echo
echo "## 6. A DS record with a mistake in it"
last="${ds: -1}"
registrar_ds "${ds%?}$([ "$last" = 0 ] && echo 1 || echo 0)"
same "the domain does not work" "$(visitor "$DOMAIN" A)" SERVFAIL
checked "the check says it does not fit" "not_checked, does_not_fit"
registrar_ds "$ds"
validated "put right, it works again" "$DOMAIN" A

echo
echo "## 7. Stopping while the registrar has the DS record"
refused() { # refused WHAT STATUS WORDS: says WORDS, and asks for the domain
  if [ "$code $(marked)" = "$2 True" ] && [[ "$(said)" == *"$3"* ]]; then pass "$1 (HTTP $code): $(said)"; else fail "$1 (HTTP $code, asks for the domain: $(marked): $(said))"; fi
}
zone
before="$serial"
stopping unsign
refused "stopping is refused" 409 "has the DS record of this zone's key"
stopping disable
refused "so is turning DNS hosting off" 409 "has the DS record of this zone's key"
change unsign '"confirm_domain":"www.example.com"'
refused "and another domain typed" 422 "Type the website's domain"
kill "$resolver_pid" && wait "$resolver_pid" 2>/dev/null
stopping unsign
refused "with a DNS that does not answer the panel says it cannot tell" 409 "could not find out"
resolver
zone
same "the zone is as it was: signed, the same key and serial" "$(answer "d['signed']") $(panel_ds) $serial" "True $ds $before"
validated "and the domain works" "$DOMAIN" A
stopping unsign "$DOMAIN"
same "the admin types the domain: it stops (HTTP 200)" "$code" 200
forget
same "and the domain stops working, as the panel said" "$(visitor "$DOMAIN" A)" SERVFAIL
checked "the check says why" "not_checked, does_not_fit"
registrar_ds
same "without the DS record it works again" "$(visitor "$DOMAIN" A) $(address "$DOMAIN")" "NOERROR $ADDRESS"

echo
echo "## 8. Signing again, and stopping the right way round"
change sign
new="$(panel_ds)"
check "signing again makes another key (HTTP $code)" test "$code" = 200 -a -n "$new" -a "$new" != "$ds"
registrar_ds "$new"
validated "its DS record at the registrar, the domain is right again" "$DOMAIN" A "nothing.$DOMAIN" A
# The private key itself, to look for where it must not be. It stays in
# this folder, root's 0700, and leaves with it.
id="$(runuser -u pdns -- pdnsutil zone list-keys "$DOMAIN" 2>/dev/null | awk '/cryptokeys/{for (i=1;i<NF;i++) if ($(i+1)=="cryptokeys") print $i}')"
runuser -u pdns -- pdnsutil zone export-key "$DOMAIN" "$id" 2>/dev/null | sed -n 's/^PrivateKey: //p' > "$WORK/private"
if [ -s "$WORK/private" ]; then
  journalctl -u sifruno-broker-proof --no-pager -o cat > "$WORK/broker.log" 2>/dev/null
  check "the zone's private key is in no answer, log or state of the panel or the broker" \
    bash -c "! grep -rqF -f '$WORK/private' '$WORK/answers.log' '$WORK/broker.log' '$DIR/panel.log' '$DIR/state' '$STATE'"
  check "and no answer has a field for one" bash -c "! grep -qiE 'private_?key' '$WORK/answers.log'"
else
  fail "the zone's private key could be read, to look for it"
fi
registrar_ds
stopping unsign
same "the DS record removed first, stopping needs no words (HTTP 200)" "$code" 200
same "the zone has no key any more" "$(answer "d['signed'], d['keys']") $(dig +short +norecurse @127.0.0.1 "$DOMAIN" DNSKEY)" "(False, []) "
forget
same "and the domain works all along, without DNSSEC" "$(visitor "$DOMAIN" A) $(address "$DOMAIN")" "NOERROR $ADDRESS"
zone
same "Recent changes say so" "$(answer "[r['action'] for r in d['recent'] if r['action'] in ('signed', 'unsigned')][:3]")" "['unsigned', 'signed', 'unsigned']"

echo
echo "## 9. The DS record too early, and by the rule: nothing is emptied by hand"
three() { echo "$(visitor "www.$DOMAIN" A), $(visitor "$DOMAIN" MX), $(visitor "nothing.$DOMAIN" A)"; }
change records '"name":"early","type":"A","ttl":60,"values":["198.51.100.30"]'
same "a record with the shortest time to live the panel takes, a minute (HTTP 200)" "$code" 200
change sign
ds="$(panel_ds)"
no_ds_for 2
ns_ttl=40
registrar_ns "ns1.old.$PARENT" "ns2.old.$PARENT"
remember=1
same "the domain is at its old host, the zone here is signed" "$(visitor "$DOMAIN" A) $(address "$DOMAIN")" "NOERROR $OLD"
registrar_ns "$NS1" "$NS2"
registrar_ds "$ds"
sleep 3
same "the DS record straight after the name servers: who remembers the old ones gets no A, no MX and no \"not there\"" "$(three)" "SERVFAIL, SERVFAIL, SERVFAIL"
checked "the check: the DS record fits, but DNS gives no name servers" "not_checked, fits"
remember=""
registrar_ds
stopping unsign
same "back to a zone that is not signed (HTTP 200)" "$code" 200
remember=1
same "the resolver asks for a record of it, and keeps the answer" "$(visitor "early.$DOMAIN" A)" NOERROR
asked="$(date +%s)"
change sign
ds="$(panel_ds)"
registrar_ds "$ds"
sleep 3
got="$(delved "early.$DOMAIN" A)"
if [[ "$got" != *validated* ]]; then pass "the DS record straight after the signing: who checks that answer refuses it ($got)"; else fail "the DS record straight after the signing ($got)"; fi
validated "but for what was not asked before" "www.$DOMAIN" A
until_after "$asked" 62
validated "once its minute is over it is right" "early.$DOMAIN" A
remember=""
registrar_ds
stopping unsign
registrar_ns "ns1.old.$PARENT" "ns2.old.$PARENT"
remember=1
same "by the rule: the resolver has the old name servers" "$(address "www.$DOMAIN")" "$OLD"
asked="$(date +%s)"
registrar_ns "$NS1" "$NS2"
until_after "$asked" 42
same "their time over, it has an answer of the zone here that is not signed" "$(visitor "early.$DOMAIN" A)" NOERROR
asked="$(date +%s)"
change sign
ds="$(panel_ds)"
same "the zone is signed last: it works without the DS record" "$(visitor "www.$DOMAIN" A) $(address "early.$DOMAIN")" "NOERROR 198.51.100.30"
until_after "$asked" 62
registrar_ds "$ds"
sleep 3
validated "the longest time to live after that, the DS record goes in: all is right at once" "early.$DOMAIN" A "$DOMAIN" MX "nothing.$DOMAIN" A "$DOMAIN" A
remember=""
ns_ttl=300
registrar_ns "$NS1" "$NS2"

echo
echo "## 10. More than one DS record, and one the panel cannot see yet"
dnskey="$(dig +short +norecurse +nosplit @127.0.0.1 "$DOMAIN" DNSKEY)"
# shellcheck disable=SC2086 # the parts of the key
sha1="$(ds_of 1 $dnskey)" sha256="$(ds_of 2 $dnskey)" sha384="$(ds_of 4 $dnskey)"
same "the DS record worked out here from the key is the panel's" "$sha256" "$ds"
wrong() { local c="${1: -1}"; echo "${1%?}$([ "$c" = 0 ] && echo 1 || echo 0)"; }
registrar_ds "$ds" "$old_ds"
validated "the old host's beside the right one: this resolver takes either" "$DOMAIN" A
checked "the check: one fits" "points_here, fits"
same "and it says which does not" "$(answer "[r['key_tag'] for r in d['ds']['found'] if not r['fits']]")" "[${old_ds%% *}]"
registrar_ds "$ds" "$(wrong "$sha384")"
validated "a wrong SHA-384 one beside it: this resolver takes that too" "$DOMAIN" A
strict yes
same "a strict one goes by the SHA-384 one alone and refuses the domain" "$(visitor "$DOMAIN" A)" SERVFAIL
strict no
registrar_ds "$ds" "$(wrong "$sha1")"
validated "a wrong SHA-1 one beside it: it is left out" "$DOMAIN" A
checked "the check leaves it out too" "points_here, fits"
same "and says so" "$(answer "[(r['digest_type'], r['fits'], r.get('ignored', False)) for r in d['ds']['found']]")" "[(2, True, False), (1, False, True)]"
registrar_ds "$sha1" "$(wrong "$ds")"
got="$(delved "$DOMAIN" A)"
if [[ "$got" == *failed* ]]; then pass "a right SHA-1 one beside a wrong SHA-256 one does not count for delv ($got)"; else fail "a right SHA-1 one beside a wrong SHA-256 one ($got)"; fi
echo "  this resolver, which is not strict, says: $(visitor "$DOMAIN" A)"
dns_check
same "and the check does not call that a fit" "$(answer "d['ds']['state']")" does_not_fit
registrar_ds "$ds"
checked "the right one alone" "points_here, fits"
until_after "$stopped" 6
change unsign
refused "straight after a check, stopping is refused for the DS record, not for haste" 409 "has the DS record of this zone's key"
stopped="$(date +%s)"
registrar_ds
no_ds_for 300
checked "no DS record any more, and this server's resolver remembers that" "points_here, none"
remember=1
registrar_ds "$ds"
stopping unsign
same "a DS record entered a moment ago is not seen, so the look does not stop this (HTTP 200)" "$code" 200
remember=""
forget
same "and the domain stops working: the look settles nothing, as the dialog says" "$(visitor "$DOMAIN" A)" SERVFAIL
registrar_ds

echo
echo "## 11. Turning DNS hosting off, and taking it down"
change sign
stopping disable
same "a signed zone without a DS record at the registrar is removed (HTTP 200)" "$code" 200
same "PowerDNS does not know it any more" "$(dig +norecurse @127.0.0.1 "$DOMAIN" SOA | sed -n 's/.*status: \([A-Z]*\),.*/\1/p')" REFUSED
zone
call POST "$SITE/dns/enable" "$(body enable "{\"expected_revision\":$revision}")"
same "made again, it is not signed" "$code $(answer "d['signed'], d['keys']")" "200 (False, [])"
change disable
same "an unsigned zone is turned off as before (HTTP 200)" "$code" 200
call GET "$SITE"
call POST "$SITE/delete" "$(body delete "{\"confirm_domain\":\"$DOMAIN\",\"expected_revision\":$(answer "d['revision']")}")"
check "the website is deleted (HTTP $code)" test "$code" -lt 300

echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; fi
exit "$((fails > 0))"
