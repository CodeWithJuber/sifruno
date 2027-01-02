#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh panel-screens copies it in).
#   panel-screens.guest.sh start DIR PORT      start the broker and the panel
#   panel-screens.guest.sh storage KEY         let the broker's KEY sign in to the
#                                              stand-in storage; prints its host key
#   panel-screens.guest.sh dig NAME TYPE       ask this server's PowerDNS
#   panel-screens.guest.sh page DOMAIN [PATH]  the website's home page, or PATH, over http
#   panel-screens.guest.sh limits USER         what systemd enforces for a website's account
#   panel-screens.guest.sh php DOMAIN USER     the PHP version the website answers with
#   panel-screens.guest.sh mail-host           the mail server's name, "" without one
#   panel-screens.guest.sh webmail-host        webmail's name, "" without webmail
#   panel-screens.guest.sh webmail-filled URL  the address its sign-in page has filled in
#   panel-screens.guest.sh mail ADDRESS [TO]   as another server and as a mail program:
#                                              deliver a message, to the forwarder TO
#                                              when given, and read it in ADDRESS,
#                                              with its password from stdin
#   panel-screens.guest.sh rebuild DIR PORT    a new, empty panel takes the records
#                                              from the server copy, as in
#                                              docs/installation.md, "Rebuild on a
#                                              new server", steps 3 and 4
#   panel-screens.guest.sh finish              stop both and put the panel's state back
# The panel runs as sifpanel in the installer's state folder, where the
# broker reads the panel's packed state for the server copy; the state that
# is there is set aside until finish. It binds 127.0.0.1:PORT only.
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
PANEL_STATE=/var/lib/sifpanel/state
KEPT=/var/lib/sifpanel/state.before-panel-screens
STORE_USER=sifbackup
STORE_HOME=/srv/sifruno-backup-target
OLD=/root/old-server-screens
ASIDE=/root/new-server-state-screens

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; exit 1; }
put_back() {
  [ -d "$KEPT" ] || return 0
  rm -rf -- "$PANEL_STATE"
  mv -- "$KEPT" "$PANEL_STATE"
}
# The name install.sh --email set the mail server up for.
mail_host() { awk '{print $2}' /etc/sifruno/mail/setup 2>/dev/null; }
# Its name again when webmail is installed for it (proof.sh webmail, install.sh).
webmail_host() { [ -d /usr/local/lib/sifruno/webmail ] && grep -xF "$(mail_host)" /etc/sifruno/webmail/mail_host 2>/dev/null; }
start_broker() {
  local ols_user webmail
  webmail="$(webmail_host)"
  ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
  systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
  systemctl reset-failed sifruno-broker-proof 2>/dev/null
  systemd-run --quiet --unit sifruno-broker-proof --collect \
    "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}" ${webmail:+--webmail-host "$webmail"}
  for _ in $(seq 1 120); do [ -S "$SOCKET" ] && break; sleep 1; done
  [ -S "$SOCKET" ] || fail "the broker runs"
}
start_panel() { # start_panel DIR PORT
  # "cd && nohup &" would leave a shell that holds this script's output open,
  # and ssh waits for that.
  local mail webmail
  mail="$(mail_host)"
  webmail="$(webmail_host)"
  runuser -u sifpanel -- sh -c "cd $1 || exit 1; nohup ./sifruno --listen 127.0.0.1:$2 --sites-listen '' --state $PANEL_STATE --ui ./dist \
    --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf \
    --dns-ns1 ns1.proof.test --dns-ns2 ns2.proof.test --dns-ip 203.0.113.10 ${mail:+--mail-host $mail} ${webmail:+--webmail} >> panel.log 2>&1 &"
  for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$2/" && return 0; sleep 2; done
  tail -5 "$1/panel.log"
  fail "the panel answers"
}
stop_panel() {
  pkill -x sifruno
  for _ in $(seq 1 60); do pgrep -x sifruno >/dev/null || return 0; sleep 1; done
}

case "${1:-}" in
  start)
    dir="$2"
    port="$3"
    echo "# guest: $(cat /etc/almalinux-release), $(rpm -q openlitespeed pdns | paste -sd ' '), SELinux $(getenforce)"
    systemctl is-active --quiet pdns || fail "PowerDNS runs: run proof.sh dns first, it installs it"
    [ -z "$(mail_host)" ] || systemctl is-active --quiet stalwart || fail "the mail server runs: proof.sh email sets it up"
    # The file helper of this build, where the release installs it.
    install -d -o root -g root -m 0755 /usr/local/lib/sifruno /usr/local/lib/sifruno/bin
    install -o root -g root -m 0755 /opt/sifruno-proof/sifruno-files /usr/local/lib/sifruno/bin/sifruno-files
    restorecon /usr/local/lib/sifruno/bin/sifruno-files 2>/dev/null
    start_broker
    put_back
    if [ -d "$PANEL_STATE" ]; then mv -- "$PANEL_STATE" "$KEPT"; else install -d -m 0700 "$KEPT"; fi
    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && mv state "$PANEL_STATE"
    chown -R sifpanel:sifpanel "$dir" "$PANEL_STATE"
    chmod 0755 sifruno
    restorecon -R "$dir" "$PANEL_STATE" 2>/dev/null
    start_panel "$dir" "$port"
    pass "the broker and the panel run, the panel as $(ps -o user= -p "$(pgrep -x sifruno | head -1)")"
    ;;
  storage)
    id "$STORE_USER" >/dev/null 2>&1 || useradd --home-dir "$STORE_HOME" --create-home --shell /sbin/nologin "$STORE_USER"
    chmod 0700 "$STORE_HOME"
    [[ "$2" == ssh-ed25519\ * ]] || exit 2
    file="/etc/sifruno/ssh/authorized_keys/$STORE_USER"
    printf 'restrict %s\n' "$2" > "$file"
    chown "root:$STORE_USER" "$file"
    chmod 0640 "$file"
    restorecon "$file" 2>/dev/null
    ssh-keyscan -t ed25519 -p 22 127.0.0.1 2>/dev/null
    ;;
  dig) dig +short +time=5 @127.0.0.1 "$2" "$3" ;;
  page) curl -s --max-time 20 -H "Host: $2" "http://127.0.0.1/${3:-}" ;;
  php)
    file="/home/$3/public_html/proof-php.php"
    printf '%s\n' '<?php echo PHP_VERSION;' | runuser -u "$3" -- sh -c "cat > '$file'"
    curl -s --max-time 60 -H "Host: $2" http://127.0.0.1/proof-php.php
    rm -f -- "$file"
    ;;
  limits)
    # reseller-websites, as the plans proof reads it.
    systemctl show -p TasksMax -p MemoryMax -p CPUQuotaPerSecUSec "user-$(id -u "$2").slice"
    ;;
  mail-host) mail_host ;;
  webmail-host) webmail_host || true ;;
  # The address that webmail's sign-in page at URL has filled in.
  webmail-filled)
    host="$(webmail_host)"
    for _ in $(seq 1 60); do
      filled="$(curl -sk --max-time 60 --resolve "$host:443:127.0.0.1" "$2" | grep -o '<input[^>]*id="rcmloginuser"[^>]*>' | sed -n 's/.* value="\([^"]*\)".*/\1/p')"
      [ -n "$filled" ] && break
      sleep 3
    done
    echo "$filled"
    ;;
  hit)
    # A page that runs for minutes (website-use): asked for and left running.
    nohup curl -s --max-time 280 -o /dev/null -H "Host: $2" "http://127.0.0.1/$3" >/dev/null 2>&1 < /dev/null &
    ;;
  login)
    # website-use: the website's slice before, during and after an SSH login
    # of an admin. The login is a throwaway user's, with its own key, on top
    # of the root one this script came in by.
    # Its home is not in /home, where the broker takes any folder that is no
    # website's for a sign that something is wrong, and refuses to work. It
    # leaves with its sessions: userdel does not remove a user who still has
    # a process.
    who=sifproofadmin
    home=/var/lib/sifproofadmin
    tmp="$(mktemp -d)"
    leave() {
      loginctl terminate-user "$who"
      for _ in $(seq 10); do pgrep -u "$who" >/dev/null || break; sleep 1; done
      pkill -KILL -u "$who"
      userdel -r "$who"
    }
    trap 'leave >/dev/null 2>&1; rm -rf -- "$tmp"' EXIT
    state() {
      echo "$1: $(systemctl show "user-$2.slice" -p ActiveState) subtree_control=$(cat /sys/fs/cgroup/user.slice/cgroup.subtree_control) cpu.max=$(cat "/sys/fs/cgroup/user.slice/user-$2.slice/cpu.max" 2>/dev/null)"
    }
    leave >/dev/null 2>&1
    useradd -m -d "$home" -u 30500 -G wheel "$who"
    ssh-keygen -q -t ed25519 -N '' -f "$tmp/key"
    install -d -m 0700 -o "$who" -g "$who" "$home/.ssh"
    install -m 0600 -o "$who" -g "$who" "$tmp/key.pub" "$home/.ssh/authorized_keys"
    chcon -t user_home_dir_t "$home"
    chcon -R -t ssh_home_t "$home/.ssh"
    state before "$2"
    ssh -i "$tmp/key" -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$who@127.0.0.1" 'sleep 6' >/dev/null 2>"$tmp/err" &
    login=$!
    sleep 4
    state during "$2"
    wait "$login"
    status=$?
    echo "ssh_status $status"
    [ "$status" = 0 ] || cat "$tmp/err"
    sleep 2
    state after "$2"
    ;;
  stray)
    # website-use: a folder in /home that is no website's, as an admin's own
    # Linux user would have, and what the broker logs about it.
    case "$2" in
      add) mkdir -m 0700 /home/sifproofstray ;;
      remove) rmdir /home/sifproofstray ;;
      log) journalctl -u sifruno-broker-proof --since "-10min" --no-pager | grep -m1 sifproofstray ;;
    esac
    ;;
  broker)
    # website-use: a broker that does not answer, as on a server that is too
    # busy, and that goes on where it was.
    case "$2" in
      pause) pkill -STOP -x hostbroker ;;
      resume) pkill -CONT -x hostbroker ;;
    esac
    ;;
  slice)
    # website-use: the panel's user reads what the kernel counted for one
    # website, and what runs in that slice. An unreadable file is said.
    d="/sys/fs/cgroup/user.slice/user-$2.slice"
    for f in cpu.stat memory.current memory.events memory.stat pids.current; do
      if runuser -u sifpanel -- cat "$d/$f" >/dev/null 2>&1; then echo "readable $f"; else echo "unreadable $f"; fi
    done
    echo "cpu.max $(cat "$d/cpu.max" 2>/dev/null)"
    find "$d" -name cgroup.procs -exec cat {} + 2>/dev/null | while read -r p; do
      echo "process $(ps -o comm= -p "$p") in $(sed 's/^0:://' "/proc/$p/cgroup")"
    done
    echo "swap_kib $(awk '$1=="SwapTotal:"{print $2}' /proc/meminfo)"
    ;;
  mail)
    secret="$(mktemp)"
    trap 'rm -f -- "$secret"' EXIT
    cat > "$secret"
    client() { python3 "$BIN/email.client.py" --host "$(mail_host)" "$@"; }
    subject="from outside${3:+ to $3}"
    client deliver someone@outside.example.org "${3:-$2}" --subject "$subject" || exit 1
    for _ in $(seq 20); do
      found="$(client read "$2" "$secret")"
      case "$found" in *"$subject"*) break ;; esac
      sleep 3
    done
    printf '%s\n' "$found"
    ;;
  rebuild)
    stop_panel
    systemctl stop sifruno-broker-proof
    id="$("$BIN/hostbroker" --list-server-copies --state "$STATE" | awk 'NR==1{print $1}')"
    "$BIN/hostbroker" --fetch-server-copy "$id" --to "$OLD" --state "$STATE" || fail "the copy of the server's settings is fetched"
    # A new server's panel: an empty folder and its first start.
    rm -rf -- "$PANEL_STATE"
    install -d -o sifpanel -g sifpanel -m 0700 "$PANEL_STATE"
    start_broker
    start_panel "$2" "$3"
    before="$(sha256sum < "$PANEL_STATE/operator/access.key")"
    stop_panel
    mkdir -m 0700 "$ASIDE"
    cd "$PANEL_STATE" || exit 1
    for name in operator host-contact brand customer-notice customer-requests reseller-requests status-page security-advice php-limits terminals mcp alerts webhooks outmail customer-mail ai-help ai-help-automatic servers plans activity packages.json; do
      tar -tf "$OLD/panel-state.tar" "$name" >/dev/null 2>&1 || continue
      [ ! -e "$name" ] || mv -- "$name" "$ASIDE/"
      runuser -u sifpanel -- tar -xpf - -C "$PANEL_STATE" "$name" < "$OLD/panel-state.tar"
      echo "  brought back: $name"
    done
    start_panel "$2" "$3"
    [ "$(sha256sum < "$PANEL_STATE/operator/access.key")" != "$before" ] || fail "the access key is the lost server's"
    pass "a new panel starts with the records of the copy, and the access key is the lost server's again"
    ;;
  finish)
    stop_panel
    systemctl stop sifruno-broker-proof 2>/dev/null
    put_back
    rm -rf -- "$STORE_HOME"/screens-* "$OLD" "$ASIDE"
    ;;
  *)
    echo "usage: panel-screens.guest.sh start DIR PORT | storage KEY | dig NAME TYPE | page DOMAIN | hit DOMAIN PAGE | slice UID | login UID | mail-host | webmail-host | webmail-filled URL | mail ADDRESS [TO] | finish" >&2
    exit 2
    ;;
esac
