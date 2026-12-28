#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh terminal copies it in): what the
# browser's terminals are on the server, and that nothing is left of them.
#   terminal.guest.sh start            note the time; what the proof needs is installed
#   terminal.guest.sh folder           the folder this run's panel works in
#   terminal.guest.sh there PATH...    which of these exist
#   terminal.guest.sh look UID         each process of the website's terminals: who, where, with what rights
#   terminal.guest.sh files UID        what the shells hold open
#   terminal.guest.sh limits UID       the limits on the terminal and on the website
#   terminal.guest.sh same-user UID    what another program of the website can do to its terminal
#   terminal.guest.sh page DOMAIN      the status a website answers with
#   terminal.guest.sh left UID         wait until nothing is left of the website's terminals; say what is
#   terminal.guest.sh broker stop|kill UID
#                                      end the broker, say what it left, start it again
#   terminal.guest.sh secret UID       look for the words on standard input wherever Sifruno writes
#   terminal.guest.sh finish           end what a failed run left
# A terminal's processes are those of its scope, sifruno-terminal-<uid>-<hex>.
# "left" also looks for sleep, which the proof starts in ways that leave the
# shell's session.
set -uo pipefail

WORK=/opt/sifruno-proof/terminal
SOCKET=/run/sifruno-broker/control.sock
UNIT=sifruno-broker-proof

slice() { echo "/sys/fs/cgroup/user.slice/user-$1.slice"; }
in_terminals() { cat "$(slice "$1")"/sifruno-terminal-"$1"-*.scope/cgroup.procs 2>/dev/null; }
# units [UID]: the scopes systemd knows of, of one website or of all.
units() { systemctl list-units --all --plain --no-legend "sifruno-terminal-${1:+$1-}*" | awk '{print $1}'; }
folder() { readlink "/proc/$(pgrep -x sifruno | head -n 1)/cwd"; }
# left UID SECONDS: what is left when nothing is, or after that long.
left() {
  local n=0 scopes sleeps
  while :; do
    scopes="$(units "$1" | wc -l)"
    sleeps="$(pgrep -c -u "$1" -x sleep)"
    if [ "$scopes $sleeps" = "0 0" ] || [ "$n" -ge "$2" ]; then break; fi
    n=$((n + 1))
    sleep 1
  done
  echo "scopes $scopes sleep $sleeps"
}
# absent PATTERNS PLACE...: nothing in the places holds one. A place that
# cannot be read, or an empty list of patterns, is a failure.
absent() { [ -s "$1" ] || return 1; grep -rqaF -f "$@" 2>/dev/null; [ $? = 1 ]; }
# holds PLACE...: each has something to look at.
holds() { local p; for p in "$@"; do [ -n "$(find "$p" -type f -size +0 -print -quit 2>/dev/null)" ] || return 1; done; }

case "${1:-}" in
  start)
    install -d -m 0700 "$WORK"
    # A second back, so that the journal's first line is not lost.
    echo "$(($(date +%s) - 1))" > "$WORK/since"
    for program in top less base64; do command -v "$program" >/dev/null || { echo "FAIL  $program is installed"; exit 1; }; done
    if [ -s /usr/local/lib/sifruno/wp-cli-3.0.1.phar ]; then echo "wp yes"; else echo "wp no"; fi
    echo "leftovers: $(units | wc -l)"
    ;;
  folder) folder ;;
  there)
    shift
    for p in "$@"; do if [ -e "$p" ]; then echo "there $p"; else echo "missing $p"; fi; done
    ;;
  look)
    echo "scopes $(find "$(slice "$2")" -maxdepth 1 -name 'sifruno-terminal-*.scope' | wc -l)"
    for pid in $(in_terminals "$2"); do
      awk -v where="$(sed -n 's/^0:://p' "/proc/$pid/cgroup" 2>/dev/null)" '
        /^Name:/ {name=$2} /^Uid:/ {uid=$2 "," $3 "," $4} /^Gid:/ {gid=$2 "," $3 "," $4} /^Groups:/ {$1=""; groups=$0; gsub(/ /, "", groups)}
        /^NoNewPrivs:/ {nnp=$2} /^Cap(Inh|Prm|Eff|Bnd|Amb):/ {caps=caps $2}
        END {print "process " name " uid " uid " gid " gid " groups [" groups "] NoNewPrivs " nnp " capabilities " (caps ~ /^0+$/ ? "none" : caps) " in " where}' "/proc/$pid/status" 2>/dev/null
    done
    ;;
  files)
    for pid in $(in_terminals "$2"); do
      [ "$(cat "/proc/$pid/comm" 2>/dev/null)" = bash ] || continue
      for fd in /proc/"$pid"/fd/*; do echo "bash ${fd##*/} $(readlink "$fd")"; done
    done
    ;;
  limits)
    echo "website pids.max $(cat "$(slice "$2")/pids.max") pids.current $(cat "$(slice "$2")/pids.current") $(grep '^max' "$(slice "$2")/pids.events") memory.max $(cat "$(slice "$2")/memory.max") cpu.max $(cat "$(slice "$2")/cpu.max")"
    for scope in "$(slice "$2")"/sifruno-terminal-"$2"-*.scope; do
      [ -d "$scope" ] && echo "terminal pids.max $(cat "$scope/pids.max") pids.current $(cat "$scope/pids.current") $(grep '^max' "$scope/pids.events")"
    done
    ;;
  same-user)
    echo "ptrace_scope $(cat /proc/sys/kernel/yama/ptrace_scope 2>/dev/null || echo 'absent: no yama')"
    pts="$(for pid in $(in_terminals "$2"); do readlink "/proc/$pid/fd/0"; done | grep '^/dev/pts/' | head -n 1)"
    [ -n "$pts" ] || { echo "no terminal is open"; exit 0; }
    echo "terminal $(stat -c '%u %a' "$pts")"
    # Only opened, nothing read from it.
    # shellcheck disable=SC2016 # expands in the shell it is given to
    opens() { setpriv --reuid="$1" --regid="$1" --clear-groups bash -c 'exec 3< "$1"' bash "$pts" 2>/dev/null; }
    if opens "$2"; then echo "the website's user opens it"; else echo "the website's user is refused"; fi
    if opens 65534; then echo "another user opens it"; else echo "another user is refused"; fi
    ;;
  page) curl -s -o /dev/null --max-time 120 -w '%{http_code}\n' -H "Host: $2" http://127.0.0.1/ ;;
  left) left "$2" 60 ;;
  broker)
    pid="$(systemctl show --property=MainPID --value "$UNIT")"
    [ "${pid:-0}" -gt 1 ] || { echo "no broker runs"; exit 1; }
    mapfile -d '' -t command < "/proc/$pid/cmdline"
    echo "before: $(left "$3" 0)"
    case "$2" in
      stop) systemctl stop "$UNIT" ;;
      kill) kill -KILL "$pid" ;;
      *) exit 2 ;;
    esac
    for _ in $(seq 1 60); do [ -d "/proc/$pid" ] || break; sleep 0.5; done
    # A broker that is told to stop ends its terminals itself; a killed one
    # cannot, and the next one does it as it starts.
    if [ "$2" = stop ]; then echo "without a broker: $(left "$3" 10)"; else echo "without a broker: $(left "$3" 0)"; fi
    systemctl reset-failed "$UNIT" 2>/dev/null
    # As in the installed unit, systemd removes the socket's folder when the
    # broker ends: a killed one leaves its socket, and none starts beside it.
    systemd-run --quiet --unit "$UNIT" --collect --property=RuntimeDirectory=sifruno-broker --property=RuntimeDirectoryMode=0755 "${command[@]}"
    for _ in $(seq 1 120); do [ -S "$SOCKET" ] && systemctl is-active --quiet "$UNIT" && break; sleep 0.5; done
    echo "with the next: $(left "$3" 60)"
    ;;
  secret)
    words="$WORK/words"
    (umask 077; cat > "$words")
    dir="$(folder)"
    home="$(getent passwd "$2" | cut -d: -f6)"
    journalctl --no-pager --output=export --since "@$(cat "$WORK/since")" > "$WORK/journal" 2>/dev/null
    # The search finds a word that is there: without this it proves nothing.
    install -d -m 0700 "$WORK/control"
    { echo before; head -n 1 "$words"; echo after; } > "$WORK/control/file"
    if holds "$WORK/control" && ! absent "$words" "$WORK/control"; then echo "PASS  the search finds what was typed in a file that holds it"; else echo "FAIL  the search finds what was typed in a file that holds it"; fi
    look_in() {
      local what="$1"
      shift
      if holds "$@" && absent "$words" "$@"; then echo "PASS  what was typed is not in $what"; else echo "FAIL  what was typed is not in $what"; fi
    }
    look_in "the panel's state, with Activity" "$dir/state"
    look_in "the panel's log" "$dir/panel.log"
    look_in "the broker's state" /var/lib/sifruno-broker
    look_in "the journal since this proof began" "$WORK/journal"
    look_in "/var/log" /var/log
    look_in "the website's home, where bash would keep its history" "$home"
    echo "history files: $(find "$home" -maxdepth 1 \( -name '.*history' -o -name '.lesshst' \) | wc -l)"
    echo "memory images: $(find /var/lib/systemd/coredump "$dir" "$home" -newermt "@$(cat "$WORK/since")" -type f \( -name 'core' -o -name 'core.*' \) 2>/dev/null | wc -l)"
    rm -rf -- "$WORK/control" "$words" "$WORK/journal"
    ;;
  finish)
    systemctl stop -- 'sifruno-terminal-*' 2>/dev/null
    rm -rf -- "$WORK"
    ;;
  *)
    echo "usage: terminal.guest.sh start | folder | there PATH... | look UID | files UID | limits UID | same-user UID | page DOMAIN | left UID | broker stop|kill UID | secret UID | finish" >&2
    exit 2
    ;;
esac
