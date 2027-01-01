#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh mail-queue copies it in).
#   mail-queue.guest.sh start DIR PORT  this release's mail server setup, a world outside, the broker and the panel
#   mail-queue.guest.sh mailboxes DIR   email and two mailboxes for the website the panel has made
#   mail-queue.guest.sh send DIR        letters that cannot be delivered now
#   mail-queue.guest.sh accept DIR      the mail server of later.example.org takes mail from now on
#   mail-queue.guest.sh taken DIR       what it has taken, one recipient a line
#   mail-queue.guest.sh check DIR       what the broker and the panel wrote down
#   mail-queue.guest.sh finish DIR      put the server back, remove DIR
# Run proof.sh email first: it installs Stalwart for mail.proof.test.
# The mailbox info writes 60 letters to unreachable.example.org, whose mail
# server is an address where no machine is; the mailbox anna writes one there
# and one to later.example.org, whose mail server says to come back later.
# mail-queue.outside.py stands in for both: for the run Stalwart asks it for
# every name, so no mail leaves the VM.
# shellcheck disable=SC2317,SC2329 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
HOST=mail.proof.test
NS=sifmailqueue
NEAR=192.0.2.9
FAR=192.0.2.10
NOBODY=192.0.2.11
KEEP=/run/sifruno-mail-queue # root's alone: the mail server's DNS
DROPIN=/run/systemd/system/stalwart.service.d/mail-queue-proof.conf
MANY=60 # more than a page of 50, and far below the 300 an hour a website may send
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
client() { python3 "$BIN/email.client.py" --host "$HOST" "$@"; }
answers() { # answers PORT: something listens there within two minutes
  local _
  for _ in $(seq 1 120); do [ -n "$(ss -Hlnt "sport = :$1")" ] && return 0; sleep 1; done
  return 1
}
mail_answers() { answers 18054 && answers 993 && answers 25 && answers 465; }
installer() { # the installer's email steps, as main runs them with --email
  # In a bash of its own: in a function called with || or in a check, bash
  # would ignore the errexit that install.sh stops on.
  bash -c 'SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 . "$1/install.sh"
    EMAIL=yes
    MAIL_HOST="$2"
    step_stalwart_files
    step_stalwart_tls
    step_stalwart_setup
    step_stalwart_start
    for change in ${CHANGES[@]+"${CHANGES[@]}"}; do echo "  changed: $change"; done' installer "$BIN" "$HOST"
}
stop_panel() { # it finishes what it is doing first, which takes a while
  local _
  pkill -x sifruno 2>/dev/null
  for _ in $(seq 1 60); do pgrep -x sifruno >/dev/null || return 0; sleep 0.5; done
  return 1
}
start_panel() { # start_panel DIR PORT
  local _
  stop_panel || return 1
  cd "$1" || exit 1
  runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$2 --sites-listen '' --state ./state --ui ./dist \
    --accounts-socket $SOCKET --https-listen 127.0.0.1:18443 --panel-host panel.proof.test >> panel.log 2>&1 &"
  for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$2/" && return 0; sleep 2; done
  return 1
}
revision() { drive list | python3 -c 'import json,sys
print(next(a["revision"] for a in json.load(sys.stdin) if a["id"] == sys.argv[1]))' "$1"; }
# id_of DOMAIN: the website's id, and nothing when there is none.
id_of() { drive list | python3 -c 'import json,sys
print(next((a["id"] for a in json.load(sys.stdin) if a["domain"] == sys.argv[1]), ""))' "$1"; }
# absent WORDS FILE...: each file is there with something in it, and in none of them the words.
absent() { local f; [ -s "$1" ] || return 1; for f in "${@:2}"; do [ -s "$f" ] || return 1; grep -qaF -f "$1" -- "$f"; [ $? -eq 1 ] || return 1; done; }

usage() { echo "usage: mail-queue.guest.sh start DIR PORT | mailboxes|send|accept|taken|check|finish DIR" >&2; exit 2; }
dir="${2:-}"
[ -n "$dir" ] || usage
domain="$(cat "$dir/domain" 2>/dev/null)"
id=""
if [ "${1:-}" != start ] && [ -n "$domain" ]; then id="$(id_of "$domain")"; fi
mail() { local c="$1"; shift; drive "$c" --id "$id" --revision "$(revision "$id")" "$@"; }

case "${1:-}" in
  start)
    port="$3"
    echo "# guest: $(cat /etc/almalinux-release), kernel $(uname -r), SELinux $(getenforce)"
    check "Stalwart runs (run proof.sh email first)" systemctl is-active --quiet stalwart
    # finish starts what ran before, and nothing else.
    for unit in sifruno-broker sifruno; do
      if systemctl is-active --quiet "$unit"; then echo "$unit"; fi
    done >"$dir/running"
    systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null
    systemctl reset-failed sifruno-broker-proof 2>/dev/null

    echo "## The installer's email steps, this release's: they give the broker the queue"
    installer || fail "the installer's email steps run"
    second="$(installer 2>&1)" || fail "the installer's email steps run a second time"
    check "a second run changes nothing" bash -c "! grep '^  changed' <<<\"\$0\"" "$second"

    echo "## The world outside"
    install -d -m 0700 "$KEEP"
    ip netns add "$NS" && ip link add sifmq0 type veth peer name sifmq1 && ip link set sifmq1 netns "$NS" &&
      ip addr add "$NEAR/29" dev sifmq0 && ip link set sifmq0 up &&
      ip netns exec "$NS" ip addr add "$FAR/29" dev sifmq1 && ip netns exec "$NS" ip link set sifmq1 up &&
      ip netns exec "$NS" ip link set lo up
    nohup ip netns exec "$NS" python3 "$BIN/mail-queue.outside.py" "$FAR" "$NOBODY" "$dir" >"$dir/outside.log" 2>&1 </dev/null &
    for _ in $(seq 60); do [ -n "$(ip netns exec "$NS" ss -Hlnt 'sport = :25')" ] && break; sleep 1; done
    check "its DNS is reached from here" timeout 5 bash -c "</dev/tcp/$FAR/53"
    check "and the mail server of later.example.org" timeout 5 bash -c "</dev/tcp/$FAR/25"
    check "but not that of unreachable.example.org" bash -c "! timeout 10 bash -c '</dev/tcp/$NOBODY/25'"
    printf 'nameserver %s\noptions timeout:2 attempts:2\n' "$FAR" >"$KEEP/resolv.conf"
    chmod 0644 "$KEEP/resolv.conf"
    chcon --reference /etc/resolv.conf "$KEEP/resolv.conf" 2>/dev/null
    install -d -m 0755 "$(dirname "$DROPIN")"
    printf '[Service]\nBindReadOnlyPaths=%s/resolv.conf:/etc/resolv.conf\n' "$KEEP" >"$DROPIN"
    systemctl daemon-reload
    systemctl restart stalwart
    check "Stalwart runs with that DNS" mail_answers
    check "and with no other" test "$(nsenter -t "$(systemctl show -P MainPID stalwart)" -m grep '^nameserver' /etc/resolv.conf)" = "nameserver $FAR"

    echo "## The broker and the panel"
    ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
    date '+%F %T' >"$dir/since"
    systemd-run --quiet --unit sifruno-broker-proof --collect \
      "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
    for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
    check "the broker runs" test -S "$SOCKET"
    run="$(date +%s)"
    printf 'mq%s.proof.test\n' "${run: -5}" >"$dir/domain"
    # What no page, answer or log may hold: a subject of its own.
    printf 'Secret subject %s\n' "$(tr -dc 'a-z0-9' </dev/urandom | head -c 16)" >"$dir/subject"
    for name in info anna; do
      tr -dc 'A-Za-z0-9' </dev/urandom | head -c 24 >"$dir/$name.password"
      chmod 0644 "$dir/$name.password"
    done

    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir/state" "$dir/dist" && chmod 0755 sifruno "$dir"
    restorecon -R "$dir" 2>/dev/null
    touch panel.log && chown sifpanel:sifpanel panel.log
    check "the panel answers on 127.0.0.1:$port" start_panel "$dir" "$port"
    exit "$fails"
    ;;
  mailboxes)
    check "the panel has made the website" test -n "$id"
    mail email-enable --allowance-mib 100 >/dev/null || fail "email is turned on"
    for name in info anna; do
      check "a mailbox is made: $name" mail mailbox-create --mailbox "$name" --password-file "$dir/$name.password" --mailbox-mib 50
    done
    exit "$fails"
    ;;
  send)
    subject="$(cat "$dir/subject")"
    check "info sends $MANY letters that nobody takes" client submit "info@$domain" "$dir/info.password" customer@unreachable.example.org --subject "$subject" --count "$MANY"
    check "anna sends one there" client submit "anna@$domain" "$dir/anna.password" ben@unreachable.example.org --subject "$subject"
    check "and one to a server that says to come back later" client submit "anna@$domain" "$dir/anna.password" carl@later.example.org --subject "$subject"
    exit "$fails"
    ;;
  accept) touch "$dir/accept" && chmod 0644 "$dir/accept" ;;
  taken) cat "$dir/taken" 2>/dev/null ;;
  check)
    for name in info anna; do
      check "$name got no notice of the letters that were removed" test "$(client read "$name@$domain" "$dir/$name.password" 2>/dev/null)" = "no messages"
    done
    echo "## What was written down"
    journalctl -u sifruno-broker-proof --since "$(cat "$dir/since")" --no-pager -o cat >"$dir/broker.journal" 2>/dev/null
    check "no subject is in the broker's journal or the panel's log" absent "$dir/subject" "$dir/broker.journal" "$dir/panel.log"
    check "nor in a file of the panel, which has some" bash -c "test -n \"\$(find '$dir/state' -type f -size +0 -print -quit)\" && ! grep -rqaF -f '$dir/subject' '$dir/state'"
    check "nor in the broker's state" bash -c "test -n \"\$(find '$STATE' -maxdepth 1 -type f -size +0 -print -quit)\" && ! find '$STATE' -maxdepth 1 -type f -exec grep -qaF -f '$dir/subject' {} \; -print | grep -q ."
    exit "$fails"
    ;;
  finish)
    # proof.sh calls this again when it exits, in case it did not get here.
    [ -d "$dir" ] || exit 0
    check "the proof's panel has stopped" stop_panel
    ip netns pids "$NS" 2>/dev/null | xargs -r kill
    ip netns del "$NS" 2>/dev/null # takes both ends of the link with it
    if [ -f "$DROPIN" ]; then
      rm -f -- "$DROPIN"
      rmdir "$(dirname "$DROPIN")" 2>/dev/null
      systemctl daemon-reload
      systemctl restart stalwart
    fi
    # The restart returns before the ports are open, and the broker, which
    # turns email off below, does not ask a second time.
    check "Stalwart answers again, with the server's own DNS" mail_answers
    if [ -n "$id" ]; then
      if said="$(mail email-disable --domain "$domain" 2>&1)"; then pass "email is turned off again for $domain"; else fail "email is turned off again for $domain (it said: $(tail -1 <<<"$said"))"; fi
      if said="$(mail delete --reason 'Mail queue proof done' 2>&1)"; then pass "and the website is deleted"; else fail "the website $domain, $id, is deleted again (it said: $(tail -1 <<<"$said"))"; fi
    fi
    systemctl stop sifruno-broker-proof 2>/dev/null
    for unit in sifruno-broker sifruno; do
      if grep -qx "$unit" "$dir/running" 2>/dev/null; then systemctl start "$unit" || fail "$unit runs again"; fi
    done
    check "the network namespace is gone" bash -c "! ip netns list | grep -q '^$NS'"
    rm -rf -- "$KEEP"
    # It holds the mailboxes' passwords.
    case "$dir" in /var/lib/sifpanel/mail-queue-?*) rm -rf -- "$dir" ;; esac
    check "the run's folder is removed" test ! -e "$dir"
    exit "$fails"
    ;;
  *) usage ;;
esac
