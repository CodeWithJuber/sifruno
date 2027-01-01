#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh customer-login copies it in).
#   customer-login.guest.sh start DIR PORT HTTPS_PORT [BROKER_OPTION]
#                                                       start the broker and the panel
#   customer-login.guest.sh again DIR PORT HTTPS_PORT [BROKER_OPTION]
#                                                       both with the state they have, after
#                                                       a restart of the server
#   customer-login.guest.sh restart DIR PORT HTTPS_PORT stop the panel and start it again
#   customer-login.guest.sh check DIR                   check the panel's private state
# The panel runs as sifpanel, the broker's controller, with throwaway state in
# DIR, the broker socket and the MariaDB admin option file. It listens on
# 127.0.0.1:PORT and serves HTTPS on 127.0.0.1:HTTPS_PORT for
# panel.sifruno.test with a self-signed certificate; the host reaches both
# through SSH forwards, the HTTPS one as a customer's computer would.
# PANEL_OPTIONS in the environment are options of the panel for one proof.
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}

# start_panel DIR PORT HTTPS_PORT, and wait until it answers.
start_panel() {
  cd "$1" || exit 1
  runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$2 --sites-listen '' --state ./state --ui ./dist \
    --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf \
    --https-listen 127.0.0.1:$3 --panel-host panel.sifruno.test ${PANEL_OPTIONS:-} >> panel.log 2>&1 &"
  for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$2/" && break; sleep 2; done
}

# start_broker [OPTION], and wait for its socket.
start_broker() {
  local ols_user
  ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
  systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
  systemctl reset-failed sifruno-broker-proof 2>/dev/null
  systemd-run --quiet --unit sifruno-broker-proof --collect \
    "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}" "$@"
  for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
  check "the broker runs" test -S "$SOCKET"
}

case "${1:-}" in
  start)
    dir="$2"
    port="$3"
    https_port="$4"
    echo "# guest: $(cat /etc/almalinux-release), kernel $(uname -r), SELinux $(getenforce)"
    start_broker "${@:5}"
    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno
    restorecon -R "$dir" 2>/dev/null
    start_panel "$dir" "$port" "$https_port"
    check "the panel answers on 127.0.0.1:$port as sifpanel" bash -c "curl -fs -o /dev/null http://127.0.0.1:$port/ && [ \"\$(ps -o user= -p \$(pgrep -x sifruno | head -1))\" = sifpanel ]"
    check "the panel answers over HTTPS for panel.sifruno.test" curl -fsk -o /dev/null --resolve "panel.sifruno.test:$https_port:127.0.0.1" "https://panel.sifruno.test:$https_port/"
    check "the start-up note says customers sign in over HTTPS" grep -q 'sign-in (admins and customers)' panel.log
    exit "$fails"
    ;;
  again)
    start_broker "${@:5}"
    start_panel "$2" "$3" "$4"
    check "the panel answers on 127.0.0.1:$3" curl -fs -o /dev/null "http://127.0.0.1:$3/"
    exit "$fails"
    ;;
  restart)
    # reseller-websites: as systemctl restart does it, SIGTERM and then a new
    # process. The panel first finishes a website it is making, for up to a
    # minute.
    was="$(pgrep -x sifruno | head -1)"
    [ -n "$was" ] || { echo "no panel runs" >&2; exit 1; }
    at="$(date +%s%3N)"
    kill "$was"
    for _ in $(seq 1 90); do [ -d "/proc/$was" ] || break; sleep 1; done
    [ ! -d "/proc/$was" ] || { echo "the panel did not stop" >&2; exit 1; }
    start_panel "$2" "$3" "$4"
    curl -fs -o /dev/null "http://127.0.0.1:$3/" || { tail -5 panel.log >&2; exit 1; }
    echo "panel $was then $(pgrep -x sifruno | head -1), told to stop at $at"
    ;;
  check)
    dir="$2"
    file="$dir/state/operator/customers.json"
    check "customers.json is the panel's and private (0600)" test "$(stat -c '%U %a' "$file" 2>/dev/null)" = "sifpanel 600"
    check "it keeps an Argon2id hash, never a password or a setup link" bash -c "grep -q '\"algorithm\": \"argon2id\"' $file && ! grep -q '/setup#' $file"
    check "the panel log holds no setup link" bash -c "! grep -q '/setup#' $dir/panel.log"
    exit "$fails"
    ;;
  *)
    echo "usage: customer-login.guest.sh start DIR PORT HTTPS_PORT [BROKER_OPTION] | again DIR PORT HTTPS_PORT [BROKER_OPTION] | restart DIR PORT HTTPS_PORT | check DIR" >&2
    exit 2
    ;;
esac
