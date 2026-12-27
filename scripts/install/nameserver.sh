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

# keys_script: PowerDNS copies the catalog's list of zones but gives none of
# them the key, so this does, and asks for each one that has not arrived.
# It looks every 5 seconds whether the list changed, and reads it anew once
# a minute for a zone that was removed and made again meanwhile.
keys_script() {
  cat <<CONF
#!/usr/bin/env bash
$MARK.
set -u
CATALOG=$CATALOG
KEY=$KEY_NAME
CONF
  cat <<'KEYS'
last="" pending="" pass=0
while true; do
  serial="$(dig +short +time=2 +tries=1 @127.0.0.1 "$CATALOG" SOA 2>/dev/null | awk '{print $3}')"
  if [ -n "$serial" ] && { [ "$serial" != "$last" ] || [ $((pass % 12)) -eq 0 ]; }; then
    if list="$(runuser -u pdns -- pdnsutil catalog list-members "$CATALOG")"; then
      pending="$list" last="$serial"
    fi
  fi
  if [ -n "$pending" ]; then
    answered="$(dig +noall +answer +time=2 +tries=1 @127.0.0.1 -f <(printf '%s. SOA\n' $pending) 2>/dev/null |
      awk '$4 == "SOA" { sub(/\.$/, "", $1); print tolower($1) }')"
    pending="$(printf '%s\n' $pending | grep -vxF -f <(printf '%s\n' "$answered" ""))"
    for zone in $pending; do
      if ! runuser -u pdns -- pdnsutil metadata get "$zone" AXFR-MASTER-TSIG | grep -qxF "AXFR-MASTER-TSIG = $KEY"; then
        runuser -u pdns -- pdnsutil metadata set "$zone" AXFR-MASTER-TSIG "$KEY" >/dev/null &&
          echo "gave $zone the transfer key"
      fi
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
Requires=pdns.service

[Service]
ExecStart=/usr/bin/bash $KEYS_SCRIPT
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
}

# put OWNER MODE TARGET: TARGET becomes stdin's content, when it is not so
# already; CHANGED says whether anything was written.
put() {
  local tmp
  tmp="$(mktemp)"
  cat > "$tmp"
  if [ -L "$3" ] || ! cmp -s "$tmp" "$3" || [ "$(stat -c '%U:%G %a' "$3")" != "$1 ${2#0}" ]; then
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

# set_up_zones KEY: the transfer key (when one was given) and the catalog.
# pdnsutil runs as pdns, so the database stays PowerDNS's. It takes a key
# only as an argument, which this server's other users could see for the
# moment it runs; a name server has none.
set_up_zones() {
  local zones
  if [ -n "$1" ]; then
    # Through -f, so that the key is no argument of grep's.
    if ! as_pdns pdnsutil tsigkey list | grep -qF -f <(printf ' %s\n' "$1"); then
      as_pdns pdnsutil tsigkey import "$KEY_NAME" hmac-sha256 "$1" >/dev/null
      CHANGED=yes
      echo "took the transfer key"
    fi
    : > "$OUR_DIR/key-set"
  fi
  zones="$(as_pdns pdnsutil zone list-all)"
  if ! grep -qx "$CATALOG\.\?" <<<"$zones"; then
    as_pdns pdnsutil zone create-secondary "$CATALOG" "$PRIMARY"
    CHANGED=yes
  fi
  if ! as_pdns pdnsutil zone show "$CATALOG" | grep '^Primar' | grep -qF " $PRIMARY:53 "; then
    as_pdns pdnsutil zone change-primary "$CATALOG" "$PRIMARY"
    CHANGED=yes
  fi
  if ! as_pdns pdnsutil zone show "$CATALOG" | grep -qx 'This is a Consumer zone'; then
    as_pdns pdnsutil zone set-kind "$CATALOG" consumer
    CHANGED=yes
  fi
  if ! as_pdns pdnsutil metadata get "$CATALOG" AXFR-MASTER-TSIG | grep -qxF "AXFR-MASTER-TSIG = $KEY_NAME"; then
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
    firewall-cmd --reload >/dev/null
    CHANGED=yes
    echo "opened DNS (port 53) in firewalld"
  fi
}

# check_copy waits for the list of zones, which only the right key and the
# Sifruno server's own config give.
check_copy() {
  local members
  for _ in $(seq 1 45); do
    pdns_control retrieve "$CATALOG" >/dev/null 2>&1 || true
    if [ -n "$(dig +short +time=2 +tries=1 @127.0.0.1 "$CATALOG" SOA 2>/dev/null)" ]; then
      members="$(as_pdns pdnsutil catalog list-members "$CATALOG" | grep -c . || true)"
      echo "ok: the list of zones arrived from $PRIMARY: $members zone(s). Each is copied within about a minute."
      return 0
    fi
    sleep 2
  done
  die "The list of zones did not arrive from $PRIMARY." \
    "PowerDNS is set up and keeps trying. The usual reasons: the Sifruno server was not installed with --dns-second and this server's address; the key is not its key; its port 53 cannot be reached over TCP; or the two clocks differ." \
    "Put that right and run this again. journalctl -u pdns on both servers says what was refused."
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
  keys_script | put root:root 0755 "$KEYS_SCRIPT"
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
