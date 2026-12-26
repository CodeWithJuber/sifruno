#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh outgoing-email copies it in).
#   outgoing-email.guest.sh start DIR PORT    make the website and mailboxes, start the panel
#   outgoing-email.guest.sh restart DIR PORT  restart the panel
#   outgoing-email.guest.sh check DIR         check what arrived and what was kept
#   outgoing-email.guest.sh finish DIR        put the server back
# Run proof.sh email first: it installs Stalwart for mail.proof.test. The
# panel runs as sifpanel and sends through that Stalwart, as a mailbox of a
# website made for this run. MariaDB is stopped for the run, so that there is
# something to alert about. Stalwart shows a certificate of a throwaway CA,
# which only this panel trusts (SSL_CERT_FILE), and the name resolves to the
# server's network address, because the panel connects to no loopback one.
# No mail leaves the VM.
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
HOST=mail.proof.test
MAILPEM=/etc/stalwart/tls/mail.pem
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
client() { python3 "$BIN/email.client.py" --host "$HOST" "$@"; }

start_panel() { # start_panel DIR PORT
  local dir="$1" port="$2"
  pkill -x sifruno 2>/dev/null && sleep 2
  cd "$dir" || exit 1
  runuser -u sifpanel -- sh -c "SSL_CERT_FILE=$dir/ca.pem nohup ./sifruno --listen 127.0.0.1:$port --sites-listen '' --state ./state --ui ./dist \
    --accounts-socket $SOCKET >> panel.log 2>&1 &"
  for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && return 0; sleep 2; done
  return 1
}

dir="${2:-}"
[ -n "$dir" ] || { echo "usage: outgoing-email.guest.sh start|restart DIR PORT | check|finish DIR" >&2; exit 2; }
case "${1:-}" in
  start)
    port="$3"
    echo "# guest: $(cat /etc/almalinux-release), kernel $(uname -r), SELinux $(getenforce)"
    check "Stalwart runs (run proof.sh email first)" systemctl is-active --quiet stalwart
    run="$(date +%s)"
    user="om${run: -5}"
    domain="$user.proof.test"
    systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null
    systemctl reset-failed sifruno-broker-proof 2>/dev/null
    ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
    systemd-run --quiet --unit sifruno-broker-proof --collect \
      "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
    for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
    check "the broker runs" test -S "$SOCKET"
    a="$(drive create --username "$user" --domain "$domain" --reason 'Outgoing email proof')" || fail "the broker creates the website"
    id="$(field '["id"]' <<<"$a")" rev="$(field '["revision"]' <<<"$a")"
    printf '%s %s %s\n' "$id" "$rev" "$domain" >"$dir/website"
    drive email-enable --id "$id" --revision "$rev" --allowance-mib 100 >/dev/null || fail "email is turned on"
    tr -dc 'A-Za-z0-9' </dev/urandom | head -c 24 >"$dir/recipient.password"
    chmod 0644 "$dir/mail.password" "$dir/recipient.password"
    drive mailbox-create --id "$id" --revision "$rev" --mailbox panel --password-file "$dir/mail.password" --mailbox-mib 50 >/dev/null || fail "the panel's mailbox is made"
    drive mailbox-create --id "$id" --revision "$rev" --mailbox admin --password-file "$dir/recipient.password" --mailbox-mib 50 >/dev/null || fail "the admin's mailbox is made"

    work="$(mktemp -d)"
    (
      cd "$work" || exit 1
      openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -out ca.pem -days 30 -subj "/CN=Outgoing email proof CA" \
        -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign,cRLSign
      openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout mail.key -out mail.csr -subj "/CN=$HOST"
      printf 'subjectAltName=DNS:%s\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\n' "$HOST" >mail.ext
      openssl x509 -req -in mail.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 30 -extfile mail.ext -out mail.pem
      chmod 0644 ./*.pem ./*.key
    ) >/dev/null 2>&1 || fail "test certificates are made"
    chmod 0755 "$work"
    install -m 0600 "$MAILPEM" "$dir/mail.pem.before" # holds the key
    drive mail-certificate --cert-file "$work/mail.pem" --key-file "$work/mail.key" >/dev/null || fail "Stalwart takes the certificate"
    install -m 0644 "$work/ca.pem" "$dir/ca.pem"
    rm -rf -- "$work"

    address="$(ip -4 route get 1.1.1.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p')"
    cp -p /etc/hosts "$dir/hosts.before"
    sed -i "/[[:space:]]$HOST\([[:space:]]\|\$\)/d" /etc/hosts
    printf '%s %s\n' "$address" "$HOST" >>/etc/hosts
    check "$HOST resolves to the server's network address $address" bash -c "getent ahostsv4 $HOST | grep -q '^$address '"
    systemctl stop mariadb
    check "MariaDB is stopped, so there is something to alert about" bash -c "! systemctl is-active --quiet mariadb"
    printf '%s\n' "panel@$domain" >"$dir/username"
    printf '%s\n' "admin@$domain" >"$dir/recipient"

    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir/state" "$dir/dist" && chmod 0755 sifruno "$dir"
    restorecon -R "$dir" 2>/dev/null
    touch panel.log && chown sifpanel:sifpanel panel.log
    check "the panel answers on 127.0.0.1:$port" start_panel "$dir" "$port"
    exit "$fails"
    ;;
  restart)
    start_panel "$dir" "$3"
    ;;
  check)
    read -r _ _ domain <"$dir/website"
    listed=""
    for _ in $(seq 20); do
      listed="$(client read "admin@$domain" "$dir/recipient.password" 2>&1)"
      grep -qF 'needs attention' <<<"$listed" && break
      sleep 3
    done
    check "the test message is in the admin's mailbox" grep -qF 'Test email from Sifruno' <<<"$listed"
    check "and the alert" grep -qF 'needs attention' <<<"$listed"
    for file in outmail/settings.json alerts/email.json; do
      check "$file is sifpanel's and private (0600)" test "$(stat -c '%U %a' "$dir/state/$file" 2>/dev/null)" = "sifpanel 600"
    done
    check "the mail password is in no log of the panel" bash -c "! grep -qFf '$dir/mail.password' '$dir/panel.log'"
    check "nor in the journal" bash -c "! journalctl -b --no-pager -o cat | grep -qFf '$dir/mail.password'"
    check "nor in the arguments of a process" bash -c "! ps -eo args= | grep -v grep | grep -qFf '$dir/mail.password'"
    check "of the panel's files only the account's holds it" test "$(grep -rlFf "$dir/mail.password" "$dir/state")" = "$dir/state/outmail/settings.json"
    exit "$fails"
    ;;
  finish)
    pkill -x sifruno 2>/dev/null
    systemctl start mariadb
    [ ! -f "$dir/hosts.before" ] || cat "$dir/hosts.before" >/etc/hosts
    if [ -f "$dir/mail.pem.before" ]; then cat "$dir/mail.pem.before" >"$MAILPEM"; systemctl restart stalwart; rm -f -- "$dir/mail.pem.before"; fi
    if [ -f "$dir/website" ]; then
      read -r id rev domain <"$dir/website"
      drive email-disable --id "$id" --revision "$rev" --domain "$domain" >/dev/null 2>&1 || fail "email is turned off again"
      drive delete --id "$id" --revision "$rev" --reason 'Outgoing email proof done' >/dev/null 2>&1 || fail "the website is deleted again"
    fi
    systemctl stop sifruno-broker-proof 2>/dev/null
    rm -f -- "$dir/mail.password" "$dir/recipient.password"
    [ ! -e /etc/systemd/system/sifruno.service ] || systemctl start sifruno-broker sifruno
    exit "$fails"
    ;;
  *)
    echo "usage: outgoing-email.guest.sh start|restart DIR PORT | check|finish DIR" >&2
    exit 2
    ;;
esac
