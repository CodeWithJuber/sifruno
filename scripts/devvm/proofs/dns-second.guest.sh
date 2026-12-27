#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh dns-second copies it in). The VM is
# the Sifruno server; the second name server is an AlmaLinux 9 container with
# systemd on a podman network in the same VM, and the release's nameserver.sh
# runs in it unchanged. Prints PASS/FAIL per check, and what it read.
#   dns-second.guest.sh run          the installer, the broker and nameserver.sh
#   dns-second.guest.sh panel-start DIR PORT | panel-stop
#   dns-second.guest.sh lag          a new zone that the second cannot copy
#   dns-second.guest.sh catch-up     and lets it
#   dns-second.guest.sh stop-second | start-second
#   dns-second.guest.sh end          takes the option and the second server away
#   dns-second.guest.sh cleanup      whatever happened
# The names are under proof.test and the addresses are documentation ones:
# nothing outside the VM is asked and nothing is delegated here.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
CONF=/etc/pdns/pdns.conf
TKEY=/etc/sifruno/dns-transfer.key
TKEY_NAME=sifruno-transfer
CATALOG=catalog.sifruno.invalid
ENV=/root/dns-second.env
NET=sif-dns2
BOX=dns2
FIRST=198.51.100.1
SECOND=198.51.100.20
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
in_box() { podman exec "$BOX" "$@"; }
# ask SERVER NAME TYPE
ask() { dig +norecurse +time=2 +tries=2 +short "@$1" "$2" "$3" 2>/dev/null | sort | paste -sd ' ' -; }
status() { dig +norecurse +time=2 +tries=2 "@$1" "$2" "$3" 2>/dev/null | sed -n 's/.*status: \([A-Z]*\),.*/\1/p' | head -1; }
serial_at() { ask "$1" "$2" SOA | awk '{print $3}'; }
in_step() { local a; a="$(serial_at 127.0.0.1 "$1")"; [ -n "$a" ] && [ "$a" = "$(serial_at "$SECOND" "$1")" ]; }
# within SECONDS WHAT COMMAND...: PASS with how long it took, or FAIL.
within() {
  local max="$1" what="$2" since=$SECONDS
  shift 2
  until "$@" >/dev/null 2>&1; do
    if [ $((SECONDS - since)) -ge "$max" ]; then
      fail "$what (not within $max s)"
      return 1
    fi
    sleep 2
  done
  pass "$what: after $((SECONDS - since)) s"
}
answers() { [ "$(ask "$1" "$2" "$3")" = "$4" ]; }
refused_axfr() { # refused_axfr COMMAND...: a transfer that gives nothing
  local out
  out="$("$@" 2>&1)"
  grep -q 'Transfer failed' <<<"$out" && ! grep -q 'IN[[:space:]]*SOA' <<<"$out"
}
installer() { # installer [SECOND]: the installer's DNS steps, as main runs them
  # In a subshell, because install.sh turns on errexit.
  # shellcheck disable=SC1091,SC2034
  (SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 . "$BIN/install.sh" && DNS=yes && PUBLIC_IP="$FIRST" &&
    DNS_NS1="$NS1" && DNS_NS2="$NS2" && DNS_SECOND="${1:-}" && check_dns_second &&
    step_repositories && step_packages && step_pdns_key && step_pdns &&
    { [ -z "$DNS_SECOND" ] || step_dns_second; } &&
    for change in ${CHANGES[@]+"${CHANGES[@]}"}; do echo "  changed: $change"; done)
}
start_broker() { # start_broker [FLAGS...]
  local web
  web="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
  systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
  systemctl reset-failed sifruno-broker-proof 2>/dev/null
  systemd-run --quiet --unit sifruno-broker-proof --collect \
    "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${web:-nobody}" "$@"
  for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
  check "the broker started" test -S "$SOCKET"
}
# account NAME DOMAIN: a new account; sets ID and REV.
account() {
  local out
  out="$(drive create --username "$1" --domain "$2" --reason 'second name server proof')" || { fail "the broker creates $2"; return 1; }
  ID="$(field '["id"]' <<<"$out")"
  REV="$(revision <<<"$out")"
}
zone_of() { drive dns-show --id "$1"; }
records_of() { # a zone's record sets, one a line, but for the SOA
  zone_of "$1" | python3 -c '
import json, sys
for r in sorted(json.dumps(r, sort_keys=True) for r in json.load(sys.stdin)["record_sets"] if r.get("type") != "SOA"):
    print(r)'
}
serial_of() { zone_of "$1" | field '["serial"]'; }
enable() { drive dns-enable --id "$1" --revision "$2" --ns "$NS1" --ns "$NS2" --address "$FIRST"; }
second_config() { # the script as print_next of install.sh says to run it
  podman exec -i "$BOX" bash /root/nameserver.sh --primary "$FIRST" "$@"
}
remove_box() {
  podman rm -f "$BOX" >/dev/null 2>&1
  podman network rm -f "$NET" >/dev/null 2>&1
}
make_box() {
  local dir
  remove_box
  dir="$(mktemp -d)"
  cp /etc/pki/ca-trust/source/anchors/*.crt "$dir/" 2>/dev/null
  cat > "$dir/Containerfile" <<'BOXFILE'
FROM docker.io/library/almalinux:9
COPY *.cr[t] Containerfile /etc/pki/ca-trust/source/anchors/
RUN update-ca-trust && dnf -y install systemd firewalld iproute procps-ng util-linux && systemctl enable firewalld
CMD ["/usr/sbin/init"]
BOXFILE
  podman build -q -t sif-dns2-box "$dir" >/dev/null || { fail "an AlmaLinux 9 image with systemd is built"; return 1; }
  rm -rf -- "$dir"
  # --disable-dns: the VM's PowerDNS holds port 53, which podman's own would want.
  podman network create --disable-dns --subnet 198.51.100.0/24 --gateway "$FIRST" "$NET" >/dev/null || { fail "the podman network"; return 1; }
  podman run -d --name "$BOX" --network "$NET" --ip "$SECOND" --privileged --systemd=always sif-dns2-box >/dev/null || { fail "the second machine starts"; return 1; }
  within 120 "the second machine booted" bash -c "podman exec $BOX systemctl is-system-running | grep -qE 'running|degraded'"
  podman cp "$BIN/nameserver.sh" "$BOX:/root/nameserver.sh"
}
boot_wait() { within 120 "the second machine booted" bash -c "podman exec $BOX systemctl is-system-running | grep -qE 'running|degraded'"; }
listed() { grep -qx "$1\.\?" <<<"$(in_box runuser -u pdns -- pdnsutil catalog list-members "$CATALOG" 2>/dev/null)"; }
key_file() { # a dig -k file with the transfer key, or with another secret
  local f
  f="$(mktemp)"
  printf 'key "%s" {\n  algorithm hmac-sha256;\n  secret "%s";\n};\n' "$TKEY_NAME" "${1:-$(cat "$TKEY")}" > "$f"
  echo "$f"
}

# shellcheck disable=SC1090
[ "${1:-}" = run ] || [ "${1:-}" = cleanup ] || . "$ENV"

case "${1:-}" in
run)
  RUNID="$(date +%s)"
  RUNID="${RUNID: -5}"
  STARTED="$(date '+%m/%d/%Y %H:%M:%S')"
  A_USER="sna$RUNID" B_USER="snb$RUNID" C_USER="snc$RUNID" D_USER="snd$RUNID"
  A_DOMAIN="$A_USER.proof.test" B_DOMAIN="$B_USER.proof.test" C_DOMAIN="$C_USER.proof.test" D_DOMAIN="$D_USER.proof.test"
  NS1="ns1.$A_DOMAIN" NS2="ns2.$A_DOMAIN"
  declare -p RUNID STARTED A_USER B_USER C_USER D_USER A_DOMAIN B_DOMAIN C_DOMAIN D_DOMAIN NS1 NS2 > "$ENV"

  echo "# A second name server"
  echo "# $(date -u +%FT%TZ)  $(cat /etc/almalinux-release)  kernel $(uname -r)  SELinux $(getenforce)"
  echo "# first server $FIRST (the VM), second $SECOND (a container), name servers $NS1 and $NS2"

  echo
  echo "## 1. Without the option, as a server is today"
  check "SELinux is enforcing" test "$(getenforce)" = Enforcing
  rm -f -- "$TKEY"
  installer || fail "the installer's DNS steps run without --dns-second"
  cp "$CONF" /root/dns-second.plain.conf
  check "no transfer key is made" test ! -e "$TKEY"
  check "no zone is transferred to anyone" grep -qx 'disable-axfr=yes' "$CONF"
  start_broker
  account "$A_USER" "$A_DOMAIN"
  A_ID="$ID" A_REV="$REV"
  account "$B_USER" "$B_DOMAIN"
  B_ID="$ID" B_REV="$REV"
  declare -p A_ID A_REV B_ID B_REV >> "$ENV"
  enable "$A_ID" "$A_REV" >/dev/null || fail "the broker makes A's zone"
  enable "$B_ID" "$B_REV" >/dev/null || fail "the broker makes B's zone"
  before="$(records_of "$A_ID")"
  b_serial="$(serial_of "$B_ID")"
  check "A's zone has records" test -n "$before"
  check "ns2 has this server's address" answers 127.0.0.1 "$NS2" A "$FIRST"

  echo
  echo "## 2. The installer with --dns-second"
  installer "$SECOND" || fail "the installer's DNS steps run with --dns-second"
  sed 's/^api-key=.*/api-key=(hash)/' "$CONF" | grep -E '^(disable-axfr|allow-axfr-ips|primary|also-notify|only-notify|xfr-cycle-interval)=' | sed 's/^/    /'
  check "the transfer key is root's, 0600" test "$(stat -c '%U:%G %a' "$TKEY")" = "root:root 600"
  check "it is not in PowerDNS's config" bash -c "! grep -qF -f $TKEY $CONF"
  check "nor in any process's arguments" bash -c "! ps -eo args= | grep -vF 'ps -eo' | grep -qF -f $TKEY"
  check "nor in the journal" bash -c "! journalctl -b --no-pager -o cat | grep -qF -f $TKEY"
  check "a website's user cannot read it" bash -c "! runuser -u $A_USER -- cat $TKEY"
  pid="$(systemctl show -P MainPID pdns)"
  again="$(installer "$SECOND" 2>&1)"
  check "a second run changes nothing" bash -c "! grep '^  changed' <<<\"\$0\"" "$again"
  check "and leaves PowerDNS running as it was" test "$(systemctl show -P MainPID pdns)" = "$pid"

  echo
  echo "## 3. The broker with the option brings the zones into line"
  start_broker --dns-second "$SECOND" --dns-second-name "$NS2"
  within 60 "ns2 in A's zone has the second server's address" answers 127.0.0.1 "$NS2" A "$SECOND"
  after="$(records_of "$A_ID")"
  ns2_address='"name": "ns2("|\.).*"type": "A"'
  echo "  what differs in A's records:"
  diff <(printf '%s\n' "$before") <(printf '%s\n' "$after") | grep '^[<>]' | sed 's/^/    /'
  check "but for ns2's address A's records are as they were" test "$(grep -vE "$ns2_address" <<<"$before")" = "$(grep -vE "$ns2_address" <<<"$after")"
  check "B's zone, which does not hold ns2, keeps its serial" test "$(serial_of "$B_ID")" = "$b_serial"

  echo
  echo "## 4. Transfers"
  good="$(key_file)"
  wrong="$(key_file "$(head -c 32 /dev/urandom | base64 -w 0)")"
  check "without the key: refused from loopback (which websites share)" refused_axfr dig +time=3 +tries=1 @127.0.0.1 "$A_DOMAIN" AXFR
  check "without the key: the list of zones is refused too" refused_axfr dig +time=3 +tries=1 @127.0.0.1 "$CATALOG" AXFR
  check "with a wrong key: refused" refused_axfr dig +time=3 +tries=1 -k "$wrong" @127.0.0.1 "$A_DOMAIN" AXFR
  check "with the key: the zone is given" bash -c "dig +time=3 +tries=1 -k $good @127.0.0.1 $A_DOMAIN AXFR | grep -c 'IN[[:space:]]*SOA' | grep -qx 2"

  echo
  echo "## 5. nameserver.sh on the second machine"
  make_box || exit 1
  in_box bash -c 'echo "  second machine: $(cat /etc/almalinux-release), $(rpm -q systemd firewalld | paste -sd " " -)"'
  check "firewalld runs there" in_box systemctl is-active firewalld
  refusal="$(bash "$BIN/nameserver.sh" --primary "$FIRST" --key-file "$TKEY" 2>&1)"
  check "on the Sifruno server itself it refuses" grep -q 'This server runs Sifruno' <<<"$refusal"
  # Here, because the server has that address only once the second machine's network is up.
  check "without the key: refused on the server's own address" refused_axfr dig +time=3 +tries=1 @$FIRST "$A_DOMAIN" AXFR
  check "without the key: the first server refuses the second machine" refused_axfr in_box bash -c "command -v dig || dnf -y -q install bind-utils >/dev/null; dig +time=3 +tries=1 @$FIRST $A_DOMAIN AXFR"
  second_config --key-file - --dry-run < "$TKEY" | sed 's/^/    /'
  check "--dry-run installs nothing" bash -c "! podman exec $BOX rpm -q pdns"
  wrong_run="$(head -c 32 /dev/urandom | base64 -w 0 | second_config --key-file - 2>&1)"
  wrong_status=$?
  check "a first run with a wrong key fails, and says the list did not arrive" bash -c "[ $wrong_status -ne 0 ] && grep -q 'The list of zones did not arrive' <<<\"\$0\"" "$wrong_run"
  since=$SECONDS
  second_config --key-file - < "$TKEY" 2>&1 | tee /root/dns-second.first-run | grep -E '^(wrote|took|opened|ok:|nameserver)' | sed 's/^/    /'
  check "the run with the right key after it works, and ends by having the list of zones" grep -q '^ok: the list of zones arrived' /root/dns-second.first-run
  echo "  the first run took $((SECONDS - since)) s"
  within 120 "A's zone is on the second server, with the same serial" in_step "$A_DOMAIN"
  within 120 "B's too" in_step "$B_DOMAIN"
  check "the second answers for ns2 with its own address" answers "$SECOND" "$NS2" A "$SECOND"
  pid="$(in_box systemctl show -P MainPID pdns)"
  again="$(second_config --key-file - < "$TKEY" 2>&1)"
  check "a second run changes nothing" bash -c "! grep -qE '^(wrote|took|opened)' <<<\"\$0\"" "$again"
  check "and does not restart PowerDNS there" test "$(in_box systemctl show -P MainPID pdns)" = "$pid"
  check "both services are enabled" in_box systemctl is-enabled pdns sifruno-nameserver-keys.service
  check "firewalld allows dns there" in_box firewall-cmd --permanent --query-service=dns
  in_box ss -Hlntu | awk '{print "    " $1, $5}'
  # Of TCP only: PowerDNS asks other servers from two UDP ports of its own.
  check "the second has no API or web server: over TCP only DNS listens" bash -c "[ \"\$(podman exec $BOX ss -Hlntp | grep pdns | awk '{print \$4}' | sed 's/.*://' | sort -u)\" = 53 ]"
  check "the second gives no zone away, without the key" refused_axfr dig +time=3 +tries=1 "@$SECOND" "$A_DOMAIN" AXFR
  check "nor with it" refused_axfr dig +time=3 +tries=1 -k "$good" "@$SECOND" "$A_DOMAIN" AXFR
  rm -f -- "$good" "$wrong"

  echo
  echo "## 6. Changes reach the second server by themselves"
  out="$(drive dns-set --id "$A_ID" --revision "$A_REV" --serial "$(serial_of "$A_ID")" --name new --type A --ttl 60 --value 203.0.113.77)" || fail "the broker adds a record"
  within 60 "a new record" answers "$SECOND" "new.$A_DOMAIN" A 203.0.113.77
  account "$C_USER" "$C_DOMAIN"
  C_ID="$ID" C_REV="$REV"
  declare -p C_ID C_REV >> "$ENV"
  enable "$C_ID" "$C_REV" >/dev/null || fail "the broker makes C's zone"
  within 90 "a new zone" in_step "$C_DOMAIN"
  drive dns-sign --id "$C_ID" --revision "$C_REV" --serial "$(serial_of "$C_ID")" >/dev/null || fail "the broker signs C's zone"
  within 90 "the signed zone, the same key" bash -c "[ -n \"\$(dig +short @127.0.0.1 $C_DOMAIN DNSKEY)\" ] && [ \"\$(dig +short @127.0.0.1 $C_DOMAIN DNSKEY)\" = \"\$(dig +short @$SECOND $C_DOMAIN DNSKEY)\" ]"
  check "with signatures on the second server's answers" bash -c "dig +dnssec +norecurse @$SECOND $C_DOMAIN A | grep -q 'IN[[:space:]]*RRSIG[[:space:]]*A '"
  drive dns-set --id "$C_ID" --revision "$C_REV" --serial "$(serial_of "$C_ID")" --name signed --type A --ttl 60 --value 203.0.113.78 >/dev/null || fail "the broker changes the signed zone"
  within 60 "a change to the signed zone" answers "$SECOND" "signed.$C_DOMAIN" A 203.0.113.78
  drive dns-unsign --id "$C_ID" --revision "$C_REV" --serial "$(serial_of "$C_ID")" >/dev/null || fail "the broker stops signing C's zone"
  within 90 "signing turned off" bash -c "[ -z \"\$(dig +short @$SECOND $C_DOMAIN DNSKEY)\" ] && [ -n \"\$(dig +short @$SECOND $C_DOMAIN A)\" ]"
  drive dns-disable --id "$B_ID" --revision "$B_REV" --serial "$(serial_of "$B_ID")" >/dev/null || fail "the broker removes B's zone"
  within 90 "a removed zone is gone there too" bash -c "[ \"\$(dig +norecurse @$SECOND $B_DOMAIN SOA | sed -n 's/.*status: \\([A-Z]*\\),.*/\\1/p' | head -1)\" = REFUSED ]"

  echo
  echo "## 7. A restart of the second server"
  podman restart "$BOX" >/dev/null || fail "the second machine restarts"
  boot_wait
  within 90 "after it, the second answers for A" in_step "$A_DOMAIN"
  drive dns-set --id "$A_ID" --revision "$A_REV" --serial "$(serial_of "$A_ID")" --name later --type A --ttl 60 --value 203.0.113.79 >/dev/null || fail "the broker adds a record"
  within 90 "and takes the next change" answers "$SECOND" "later.$A_DOMAIN" A 203.0.113.79
  denied="$(ausearch -m avc -ts $STARTED 2>/dev/null | grep -c 'pdns' || true)"
  check "SELinux denied PowerDNS nothing on the first server" test "$denied" = 0
  ;;
panel-start)
  dir="$2"
  cd "$dir" || exit 1
  tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno
  restorecon -R "$dir" 2>/dev/null
  runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$3 --sites-listen '' --state ./state --ui ./dist \
    --accounts-socket $SOCKET --dns-ns1 $NS1 --dns-ns2 $NS2 --dns-ip $FIRST --dns-second $SECOND >> panel.log 2>&1 &"
  for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$3/" && break; sleep 2; done
  check "the panel runs as sifpanel" bash -c "[ \"\$(ps -o user= -p \$(pgrep -x sifruno | head -1))\" = sifpanel ]"
  ;;
panel-stop) pkill -x sifruno || true ;;
lag)
  # Without the key service a new zone stays without its key, so without a copy.
  in_box systemctl stop sifruno-nameserver-keys.service || fail "the key service stops"
  account "$D_USER" "$D_DOMAIN"
  D_ID="$ID" D_REV="$REV"
  declare -p D_ID D_REV >> "$ENV"
  enable "$D_ID" "$D_REV" >/dev/null || fail "the broker makes D's zone"
  within 90 "the second lists D's zone" listed "$D_DOMAIN"
  check "and has no copy of it" bash -c "! dig +short +time=2 +tries=1 @$SECOND $D_DOMAIN SOA | grep -q ."
  echo "  the domain the panel should name: $D_DOMAIN"
  ;;
domain) echo "$D_DOMAIN" ;;
catch-up)
  in_box systemctl start sifruno-nameserver-keys.service || fail "the key service starts"
  within 120 "D's zone arrives" in_step "$D_DOMAIN"
  ;;
stop-second)
  podman stop -t 10 "$BOX" >/dev/null || fail "the second machine stops"
  # The network around a dev VM may answer DNS questions to any address, also
  # one that nobody has. A machine that is off says nothing.
  ip route replace blackhole "$SECOND/32" || fail "no one answers in the second machine's place"
  check "the first server goes on answering" answers 127.0.0.1 "$A_DOMAIN" A "$FIRST"
  drive dns-set --id "$A_ID" --revision "$A_REV" --serial "$(serial_of "$A_ID")" --name while-off --type A --ttl 60 --value 203.0.113.81 >/dev/null || fail "the broker adds a record while the second is off"
  # PowerDNS gives up telling of it after about 35 seconds.
  sleep 60
  ;;
start-second)
  ip route del blackhole "$SECOND/32"
  podman start "$BOX" >/dev/null || fail "the second machine starts"
  boot_wait
  within 360 "the record changed while it was off arrives" answers "$SECOND" "while-off.$A_DOMAIN" A 203.0.113.81
  within 90 "the second answers again" in_step "$A_DOMAIN"
  ;;
end)
  echo
  echo "## 9. Taking it away"
  out="$(installer "" 2>&1)" || fail "the installer's DNS steps run without --dns-second again"
  check "PowerDNS's config is byte for byte the one without the option" bash -c "diff <(sed 's/^api-key=.*//' $CONF) <(sed 's/^api-key=.*//' /root/dns-second.plain.conf)"
  start_broker
  check "the first server answers as before" answers 127.0.0.1 "$A_DOMAIN" A "$FIRST"
  check "and gives no zone to anyone" refused_axfr dig +time=3 +tries=1 @127.0.0.1 "$A_DOMAIN" AXFR
  drive dns-set --id "$A_ID" --revision "$A_REV" --serial "$(serial_of "$A_ID")" --name gone --type A --ttl 60 --value 203.0.113.80 >/dev/null || fail "the broker changes a zone that was shared"
  sleep 30
  check "the second goes on answering its last copy, without the new record" bash -c "[ -n \"\$(dig +short @$SECOND $A_DOMAIN SOA)\" ] && [ -z \"\$(dig +short @$SECOND gone.$A_DOMAIN A)\" ]"
  in_box bash /root/nameserver.sh --remove --dry-run | sed 's/^/    /'
  check "--remove --dry-run removes nothing" in_box rpm -q pdns
  in_box bash /root/nameserver.sh --remove | tail -2 | sed 's/^/    /'
  check "after --remove nothing listens on port 53 there" bash -c "[ -z \"\$(podman exec $BOX ss -Hlntu 'sport = :53')\" ]"
  check "PowerDNS, its copies and the key are gone" bash -c "! podman exec $BOX rpm -q pdns && ! podman exec $BOX sh -c 'ls /var/lib/pdns/pdns.lmdb* /etc/sifruno-nameserver'"
  for name in A C D; do
    id="${name}_ID" rev="${name}_REV"
    drive dns-disable --id "${!id}" --revision "${!rev}" --serial "$(serial_of "${!id}")" >/dev/null || fail "the broker removes $name's zone"
    drive delete --id "${!id}" --revision "${!rev}" --reason 'second name server proof done' >/dev/null || fail "the broker deletes $name's account"
  done
  drive delete --id "$B_ID" --revision "$B_REV" --reason 'second name server proof done' >/dev/null || fail "the broker deletes B's account"
  ;;
cleanup)
  pkill -x sifruno
  systemctl stop sifruno-broker-proof 2>/dev/null
  ip route del blackhole "$SECOND/32" 2>/dev/null
  remove_box
  podman rmi sif-dns2-box >/dev/null 2>&1
  # PowerDNS goes back to what proof.sh dns leaves.
  if [ -f /root/dns-second.plain.conf ] && ! cmp -s /root/dns-second.plain.conf "$CONF"; then
    install -o root -g pdns -m 0640 /root/dns-second.plain.conf "$CONF" && restorecon "$CONF" && systemctl restart pdns
  fi
  rm -f -- "$TKEY" "$ENV" /root/dns-second.plain.conf /root/dns-second.first-run
  ;;
*) echo "usage: dns-second.guest.sh run|panel-start|panel-stop|lag|catch-up|stop-second|start-second|end|cleanup" >&2; exit 2 ;;
esac
exit "$fails"
