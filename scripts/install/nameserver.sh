#!/usr/bin/env bash
# Makes a small AlmaLinux 9 server the second name server of a Sifruno
# server that was installed with --dns-second. It copies every DNS zone of
# that server and answers for it, and does nothing else: no websites, no
# panel, no PowerDNS API.
#
# The first server lists its zones in a catalog zone (RFC 9432), which this
# server follows, and gives a copy of a zone only to the transfer key
# (TSIG). PowerDNS ties that key to no zone the catalog brings, so a small
# service here does (keys_script).
#
# SIFRUNO_NAMESERVER_FUNCTIONS_ONLY=1 sources the functions only (tests).
set -euo pipefail

readonly CATALOG=catalog.sifruno.invalid
readonly KEY_NAME=sifruno-transfer
# The same repository and packages as install.sh (a test compares them).
readonly PDNS_REPO=/etc/yum.repos.d/powerdns-auth-51.repo
readonly PDNS_GPG_KEY=/etc/pki/rpm-gpg/RPM-GPG-KEY-powerdns
readonly PDNS_PACKAGES=(pdns pdns-backend-lmdb)
readonly PDNS_CONF=/etc/pdns/pdns.conf
readonly MARK="# Written by Sifruno's nameserver.sh"
# Its presence says this server was set up by this script, even by a run
# that stopped half way.
readonly OUR_DIR=/etc/sifruno-nameserver
readonly KEYS_SCRIPT=/usr/local/lib/sifruno-nameserver/keys.sh
readonly KEYS_UNIT=sifruno-nameserver-keys.service
readonly UNIT_DIR=/etc/systemd/system
# PowerDNS's own default for its API, which SELinux lets it listen on. It is
# open only while the transfer key is handed over (import_key).
readonly API_PORT=8081

PRIMARY=""
KEY_FILE=""
DRY_RUN=no
REMOVE=no
CHANGED=no

usage() {
  cat <<'USAGE'
usage: nameserver.sh --primary ADDR [--key-file PATH] [--dry-run]
       nameserver.sh --remove [--dry-run]
  --primary ADDR   the public IPv4 address of the Sifruno server, which was
                   installed with --dns-second and this server's address
  --key-file PATH  the transfer key: a file, or - to read it from standard
                   input. It is /etc/sifruno/dns-transfer.key on the Sifruno
                   server. Needed on the first run; give it again to change it.
  --dry-run        check this server and print the plan; change nothing
  --remove         take the second name server off this server: PowerDNS, its
                   copies of the zones and the transfer key
USAGE
}

die() { # die WHAT WHY TODO
  printf '\nnameserver.sh: %s\n  Why: %s\n  What to do: %s\n' "$1" "$2" "$3" >&2
  exit 1
}

warn() {
  printf 'WARNING: %s\n  Why: %s\n  What to do: %s\n' "$1" "$2" "$3" >&2
}

parse_args() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --primary)
        [ $# -ge 2 ] || { usage >&2; exit 2; }
        PRIMARY="$2"
        shift 2
        ;;
      --key-file)
        [ $# -ge 2 ] || { usage >&2; exit 2; }
        KEY_FILE="$2"
        shift 2
        ;;
      --dry-run) DRY_RUN=yes; shift ;;
      --remove) REMOVE=yes; shift ;;
      -h | --help) usage; exit 0 ;;
      *) usage >&2; exit 2 ;;
    esac
  done
  [ "$REMOVE" = no ] || return 0
  [ -n "$PRIMARY" ] || { usage >&2; exit 2; }
  ipv4 "$PRIMARY" || die "--primary is not an IPv4 address: $PRIMARY" \
    "Zones are copied from that address, and only its messages about changes are taken." \
    "Give the Sifruno server's public IPv4 address, such as --primary 203.0.113.10."
}

ipv4() {
  local octet='(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])'
  [[ "$1" =~ ^$octet\.$octet\.$octet\.$octet$ ]]
}

# read_key prints the key from --key-file, checked to be what install.sh
# makes: 32 bytes in base64.
read_key() {
  local key
  if [ "$KEY_FILE" = - ]; then
    IFS= read -r key || true
  else
    [ -r "$KEY_FILE" ] || die "The key file cannot be read: $KEY_FILE" \
      "The transfer key is what lets this server copy zones." \
      "Copy /etc/sifruno/dns-transfer.key from the Sifruno server here and name it, or pipe it in with --key-file -."
    IFS= read -r key < "$KEY_FILE" || true
  fi
  [[ "$key" =~ ^[A-Za-z0-9+/]{43}=$ ]] || die "The transfer key is not in its form." \
    "It is one line of 44 characters, as /etc/sifruno/dns-transfer.key on the Sifruno server holds it." \
    "Give that file's content, unchanged."
  printf '%s\n' "$key"
}

as_pdns() { runuser -u pdns -- "$@"; }

# port53: who listens on port 53, but for this server's own PowerDNS and
# what listens on a loopback address other than 127.0.0.1 (systemd-resolved
# holds 127.0.0.53, which keeps PowerDNS off every address too).
port53() {
  local uid
  uid="$(id -u pdns 2>/dev/null)" || uid=none
  ss -Hltune 'sport = :53' 2>/dev/null | grep -v " uid:$uid " || true
}

preflight() {
  [ "$(id -u)" = 0 ] || die "This runs as root." "It installs PowerDNS and writes its config." "Run it with sudo, or as root."
  local id version
  id="$(. /etc/os-release && echo "$ID")"
  version="$(. /etc/os-release && echo "$VERSION_ID")"
  [ "$id" = almalinux ] && [[ "$version" == 9* ]] || die "This server runs $id $version, not AlmaLinux 9." \
    "The second name server is made and tried on AlmaLinux 9 only." \
    "Use a server with a fresh AlmaLinux 9."
  if [ -e /etc/sifruno ] || [ -e /usr/local/lib/sifruno ]; then
    die "This server runs Sifruno." \
      "The second name server is a server of its own; here PowerDNS is Sifruno's, and this script would overwrite its config." \
      "Run this on the other server."
  fi
  if [ ! -d "$OUR_DIR" ] && { rpm -q pdns >/dev/null 2>&1 || [ -e "$PDNS_CONF" ]; }; then
    die "This server has a PowerDNS that this script did not set up." \
      "Its config and zones would be overwritten." \
      "Use a server without PowerDNS, or remove it yourself first if nothing needs it: dnf remove pdns, then move /etc/pdns and /var/lib/pdns away."
  fi
  [ -z "$(port53)" ] || die "Another program listens on port 53: $(port53 | awk '{print $1, $5, $7}' | paste -sd ';' -)." \
    "PowerDNS answers DNS on port 53 on every address." \
    "Stop that program, or use another server. For systemd-resolved, set DNSStubListener=no."
  if [ -z "$KEY_FILE" ] && [ ! -e "$OUR_DIR/key-set" ]; then
    die "No --key-file was given." \
      "Without the transfer key the Sifruno server gives this one no zone." \
      "Pipe /etc/sifruno/dns-transfer.key in with --key-file -, or copy the file here and name it."
  fi
  if [ "$(timedatectl show -p NTPSynchronized --value 2>/dev/null)" != yes ]; then
    warn "This server's clock is not synchronized." \
      "The transfer key signs with the time: with clocks more than five minutes apart, no zone is copied." \
      "Turn time synchronization on: dnf install chrony, then systemctl enable --now chronyd."
  fi
}

repo_file() {
  cat <<'REPO'
[powerdns-auth-51]
name=PowerDNS repository for PowerDNS Authoritative Server - version 5.1.X (stable)
baseurl=https://repo.powerdns.com/el/$basearch/$releasever/auth-51
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-powerdns
gpgcheck=1
enabled=1
priority=90
module_hotfixes=1
includepkgs=pdns*
REPO
}

# pdns_conf PRIMARY: PowerDNS's whole config here. No API and no web server,
# no zone given to anyone (disable-axfr), and word of a change taken from
# the Sifruno server only. zone-metadata-cache-ttl=0: the key service's
# change must count at once.
pdns_conf() {
  cat <<CONF
$MARK. A new run writes this file again.
setuid=pdns
setgid=pdns
launch=lmdb
lmdb-filename=/var/lib/pdns/pdns.lmdb
secondary=yes
allow-notify-from=$1
disable-axfr=yes
allow-axfr-ips=
zone-metadata-cache-ttl=0
version-string=anonymous
CONF
}

# keys_script PRIMARY: PowerDNS copies the catalog's list of zones but gives
# none of them the key, so this does, and asks for each one that has not
# arrived. It looks every 5 seconds whether the list changed, and reads it
# anew once a minute for a zone that was removed and made again meanwhile.
# PowerDNS tells of a change a few times and then no more, so a change made
# while this server was off or cut off would wait for the zone's refresh,
# hours away: every zone is asked for when this starts, and every five
# minutes each one whose serial is not the Sifruno server's.
keys_script() {
  cat <<CONF
#!/usr/bin/env bash
$MARK.
set -u
CATALOG=$CATALOG
KEY=$KEY_NAME
PRIMARY=$1
CONF
  cat <<'KEYS'
# serials SERVER ZONES: "zone serial" of each zone that server answers for.
serials() {
  dig +noall +answer +norecurse +time=2 +tries=1 "@$1" -f <(printf '%s. SOA\n' $2) 2>/dev/null |
    awk '$4 == "SOA" { sub(/\.$/, "", $1); print tolower($1), $7 }' | sort
}
last="" list="" pending="" started="" pass=0
while true; do
  serial="$(serials 127.0.0.1 "$CATALOG" | awk '{print $2}')"
  if [ -n "$serial" ] && { [ "$serial" != "$last" ] || [ $((pass % 12)) -eq 0 ]; }; then
    if read_list="$(runuser -u pdns -- pdnsutil catalog list-members "$CATALOG")"; then
      list="$read_list" pending="$read_list" last="$serial"
    fi
  fi
  if [ -n "$pending" ]; then
    answered="$(serials 127.0.0.1 "$pending" | awk '{print $1}')"
    pending="$(printf '%s\n' $pending | grep -vxF -f <(printf '%s\n' "$answered" ""))"
    for zone in $pending; do
      if ! runuser -u pdns -- pdnsutil metadata get "$zone" AXFR-MASTER-TSIG | grep -qxF "AXFR-MASTER-TSIG = $KEY"; then
        runuser -u pdns -- pdnsutil metadata set "$zone" AXFR-MASTER-TSIG "$KEY" >/dev/null &&
          echo "gave $zone the transfer key"
      fi
      pdns_control retrieve "$zone" >/dev/null
    done
  fi
  if [ -z "$started" ] && [ -n "$list" ]; then
    for zone in $list; do pdns_control retrieve "$zone" >/dev/null; done
    started=yes
  elif [ -n "$list" ] && [ $((pass % 60)) -eq 59 ] && [ -n "$(serials "$PRIMARY" "$CATALOG")" ]; then
    for zone in $(comm -13 <(serials 127.0.0.1 "$list") <(serials "$PRIMARY" "$list") | awk '{print $1}'); do
      pdns_control retrieve "$zone" >/dev/null
    done
  fi
  pass=$((pass + 1))
  sleep 5
done
KEYS
}

keys_unit() {
  cat <<UNIT
$MARK.
[Unit]
Description=Sifruno second name server: give each copied zone the transfer key
After=pdns.service
Wants=pdns.service

[Service]
ExecStart=/usr/bin/bash $KEYS_SCRIPT
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
}

# put OWNER MODE TARGET: TARGET becomes stdin's content, when it is not so
# already; CHANGED says whether anything was written. A
# small AlmaLinux 9 has no cmp, so the two are compared by their checksums.
put() {
  local tmp
  tmp="$(mktemp)"
  cat > "$tmp"
  if [ -L "$3" ] || [ ! -f "$3" ] || [ "$(sha256sum < "$tmp")" != "$(sha256sum < "$3")" ] || [ "$(stat -c '%U:%G %a' "$3")" != "$1 ${2#0}" ]; then
    install -D -o "${1%:*}" -g "${1#*:}" -m "$2" "$tmp" "$3"
    CHANGED=yes
    echo "wrote $3"
  fi
  rm -f -- "$tmp"
}

install_packages() {
  if rpm -q "${PDNS_PACKAGES[@]}" bind-utils >/dev/null 2>&1; then
    return 0
  fi
  install -d -m 0755 "$OUR_DIR"
  # EPEL has libraries PowerDNS needs.
  rpm -q epel-release >/dev/null 2>&1 || dnf install -y epel-release
  if [ ! -f "$PDNS_REPO" ]; then
    curl -fsS -o "$PDNS_GPG_KEY" https://repo.powerdns.com/FD380FBB-pub.asc
    repo_file > "$PDNS_REPO"
  fi
  dnf install -y "${PDNS_PACKAGES[@]}" bind-utils
  CHANGED=yes
}

# has_key KEY: PowerDNS has the transfer key, and it is this one. The list
# is read into a variable: piped into grep -q, pdnsutil can be cut off, which
# pipefail takes for a no. The key goes through -f, so it is no argument.
has_key() {
  local keys
  keys="$(as_pdns pdnsutil tsigkey list)"
  grep "^$KEY_NAME\\." <<<"$keys" | grep -qF -f <(printf ' %s\n' "$1")
}

# api_ours: PowerDNS, and nobody else, listens on the API port.
api_ours() {
  local uid listeners
  uid="$(id -u pdns)"
  listeners="$(ss -Hltne "sport = :$API_PORT" 2>/dev/null)"
  [ -n "$listeners" ] && ! grep -qv " uid:$uid " <<<"$listeners"
}

api() { # api TOKEN METHOD PATH [BODY_FILE]: prints the HTTP status
  printf 'header = "X-API-Key: %s"\n' "$1" |
    curl -sS -K - -o /dev/null -w '%{http_code}' -X "$2" ${4:+-H 'Content-Type: application/json' --data-binary "@$4"} \
      "http://127.0.0.1:$API_PORT/api/v1/servers/localhost$3"
}

# import_key KEY PRIMARY: give PowerDNS the transfer key without it ever
# being a program's argument, which any user of this server could read.
# pdnsutil takes a key no other way, so PowerDNS's API is opened on loopback,
# with a token made for this once, and closed again.
import_key() {
  local token body status="" method=POST path=/tsigkeys tmp
  [ -z "$(ss -Hltn "sport = :$API_PORT")" ] || die "Another program listens on port $API_PORT." \
    "PowerDNS takes the transfer key there for a moment, and the key is not sent to another program." \
    "Stop that program and run this again."
  token="$(head -c 32 /dev/urandom | base64 -w 0 | tr -d '/+=')"
  tmp="$(mktemp)"
  body="$(mktemp)"
  { pdns_conf "$2"; printf 'api=yes\nwebserver-address=127.0.0.1\nwebserver-port=%s\nwebserver-allow-from=127.0.0.1\napi-key=%s\n' "$API_PORT" "$token"; } > "$tmp"
  printf '{"name":"%s","algorithm":"hmac-sha256","key":"%s"}\n' "$KEY_NAME" "$1" > "$body"
  install -o root -g pdns -m 0640 "$tmp" "$PDNS_CONF"
  if systemctl restart pdns; then
    for _ in $(seq 1 30); do
      api_ours && break
      sleep 1
    done
    if api_ours; then
      if [ "$(api "$token" GET "/tsigkeys/$KEY_NAME.")" = 200 ]; then
        method=PUT path="/tsigkeys/$KEY_NAME."
      fi
      status="$(api "$token" "$method" "$path" "$body")" || true
    fi
  fi
  # Closed again before anything else, whatever happened.
  pdns_conf "$2" > "$tmp"
  install -o root -g pdns -m 0640 "$tmp" "$PDNS_CONF"
  rm -f -- "$tmp" "$body"
  systemctl restart pdns
  case "$status" in
    200 | 201) CHANGED=yes; echo "took the transfer key" ;;
    *) die "PowerDNS did not take the transfer key." \
      "Without it this server can copy no zone." \
      "Read journalctl -u pdns, then run this again." ;;
  esac
}

# set_up_zones KEY: the transfer key (when one was given) and the catalog.
# pdnsutil runs as pdns, so the database stays PowerDNS's.
set_up_zones() {
  local shown meta
  if [ -n "$1" ]; then
    has_key "$1" || import_key "$1" "$PRIMARY"
    : > "$OUR_DIR/key-set"
  fi
  # Not zone list-all, which leaves out a zone that never arrived.
  if ! shown="$(as_pdns pdnsutil zone show "$CATALOG" 2>/dev/null)"; then
    as_pdns pdnsutil zone create-secondary "$CATALOG" "$PRIMARY"
    CHANGED=yes
    shown="$(as_pdns pdnsutil zone show "$CATALOG" 2>/dev/null)"
  fi
  if ! grep '^Primar' <<<"$shown" | grep -qF " $PRIMARY:53 "; then
    as_pdns pdnsutil zone change-primary "$CATALOG" "$PRIMARY"
    CHANGED=yes
  fi
  if ! grep -qx 'This is a Consumer zone' <<<"$shown"; then
    as_pdns pdnsutil zone set-kind "$CATALOG" consumer
    CHANGED=yes
  fi
  meta="$(as_pdns pdnsutil metadata get "$CATALOG" AXFR-MASTER-TSIG)"
  if ! grep -qxF "AXFR-MASTER-TSIG = $KEY_NAME" <<<"$meta"; then
    as_pdns pdnsutil tsigkey activate "$CATALOG" "$KEY_NAME" secondary >/dev/null
    CHANGED=yes
  fi
}

open_firewall() {
  command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active -q firewalld || {
    echo "firewalld is not running; open UDP and TCP port 53 in whatever filters this server."
    return 0
  }
  if ! firewall-cmd --permanent --query-service=dns >/dev/null 2>&1; then
    firewall-cmd --permanent --add-service=dns >/dev/null
    # Open it in the running firewall too, without a reload: a reload would
    # drop the addresses fail2ban has blocked.
    firewall-cmd --add-service=dns >/dev/null
    CHANGED=yes
    echo "opened DNS (port 53) in firewalld"
  fi
}

# catalog_serial SERVER: the serial of the list of zones as SERVER has it;
# nothing when it gives none. Not dig +short, which prints its errors too.
catalog_serial() {
  dig +noall +answer +norecurse +time=2 +tries=1 "@$1" "$CATALOG" SOA 2>/dev/null |
    awk '$4 == "SOA" { print $7; exit }'
}

# check_copy waits until this server's list of zones is the Sifruno server's
# of now, and that server gives it to this server's key now. An old copy
# alone says neither.
check_copy() {
  local keys key file there given members ok=no
  keys="$(as_pdns pdnsutil tsigkey list)"
  key="$(awk -v n="$KEY_NAME." '$1 == n { print $3 }' <<<"$keys")"
  file="$(mktemp)"
  printf 'key "%s" {\n  algorithm hmac-sha256;\n  secret "%s";\n};\n' "$KEY_NAME" "$key" > "$file"
  for _ in $(seq 1 45); do
    pdns_control retrieve "$CATALOG" >/dev/null 2>&1 || true
    there="$(catalog_serial "$PRIMARY" || true)"
    if [ -n "$there" ] && [ "$(catalog_serial 127.0.0.1 || true)" = "$there" ]; then
      given="$(dig -k "$file" +time=3 +tries=1 "@$PRIMARY" "$CATALOG" AXFR 2>/dev/null || true)"
      if [ "$(awk '$4 == "SOA"' <<<"$given" | wc -l)" -eq 2 ]; then
        ok=yes
        break
      fi
    fi
    sleep 2
  done
  rm -f -- "$file"
  [ "$ok" = yes ] || die "The list of zones did not arrive from $PRIMARY." \
    "PowerDNS is set up and keeps trying. The usual reasons: the Sifruno server was not installed with --dns-second and this server's address; the key is not its key; its port 53 cannot be reached over TCP; or the two clocks differ." \
    "Put that right and run this again. journalctl -u pdns on both servers says what was refused."
  members="$(as_pdns pdnsutil catalog list-members "$CATALOG" | grep -c . || true)"
  echo "ok: the list of zones arrived from $PRIMARY: $members zone(s). Each is copied within about a minute."
}

remove_all() {
  [ -d "$OUR_DIR" ] || die "This script set nothing up on this server." "There is nothing of it to remove." "Run this on the second name server."
  if [ "$DRY_RUN" = yes ]; then
    echo "Would stop PowerDNS and the key service, remove the packages ${PDNS_PACKAGES[*]}, their config, the copies of the zones with the transfer key in /var/lib/pdns, and PowerDNS's repository."
    return 0
  fi
  systemctl disable --now "$KEYS_UNIT" pdns 2>/dev/null || true
  rm -f -- "${UNIT_DIR:?}/$KEYS_UNIT"
  rm -rf -- "$(dirname "$KEYS_SCRIPT")"
  systemctl daemon-reload
  dnf remove -y "${PDNS_PACKAGES[@]}"
  rm -f -- "$PDNS_CONF" "$PDNS_CONF".rpmsave /var/lib/pdns/pdns.lmdb* "$PDNS_REPO" "$PDNS_GPG_KEY"
  rm -rf -- "$OUR_DIR"
  echo "Removed. This server no longer answers DNS. firewalld still allows the dns service: firewall-cmd --permanent --remove-service=dns && firewall-cmd --reload"
}

print_next() {
  cat <<NEXT

This server answers DNS for the zones of $PRIMARY.
  Update PowerDNS:  dnf update ${PDNS_PACKAGES[*]} && systemctl restart pdns $KEYS_UNIT
  Remove it:        bash nameserver.sh --remove
A copy is kept for ever while the Sifruno server cannot be reached, so
remove this when it is no longer that server's second name server.
NEXT
}

main() {
  parse_args "$@"
  if [ "$REMOVE" = yes ]; then
    [ "$(id -u)" = 0 ] || die "This runs as root." "It removes PowerDNS." "Run it with sudo, or as root."
    remove_all
    return 0
  fi
  preflight
  local key=""
  if [ -n "$KEY_FILE" ]; then
    key="$(read_key)"
  fi
  if [ "$DRY_RUN" = yes ]; then
    cat <<PLAN

Plan (dry run: none of this is done now)
  1. Add PowerDNS 5.1's repository (and EPEL) and install ${PDNS_PACKAGES[*]} and bind-utils
  2. Write $PDNS_CONF: a secondary of $PRIMARY, no API, no zone given to anyone
  3. Take the transfer key and follow the catalog zone $CATALOG
  4. Open DNS (port 53) in firewalld, when it runs
  5. Enable and start PowerDNS and $KEYS_UNIT, and check the list of zones arrived
PLAN
    return 0
  fi
  install -d -m 0755 "$OUR_DIR"
  install_packages
  local conf_changed
  CHANGED=no
  pdns_conf "$PRIMARY" | put root:pdns 0640 "$PDNS_CONF"
  set_up_zones "$key"
  conf_changed="$CHANGED"
  CHANGED=no
  keys_script "$PRIMARY" | put root:root 0755 "$KEYS_SCRIPT"
  keys_unit | put root:root 0644 "$UNIT_DIR/$KEYS_UNIT"
  local keys_changed="$CHANGED"
  [ "$keys_changed" = no ] || systemctl daemon-reload
  open_firewall
  systemctl enable -q pdns "$KEYS_UNIT"
  if [ "$conf_changed" = yes ]; then
    systemctl restart pdns
  else
    systemctl start pdns
  fi
  if [ "$keys_changed" = yes ]; then
    systemctl restart "$KEYS_UNIT"
  else
    systemctl start "$KEYS_UNIT"
  fi
  check_copy
  print_next
}

[ "${SIFRUNO_NAMESERVER_FUNCTIONS_ONLY:-}" = 1 ] || main "$@"
