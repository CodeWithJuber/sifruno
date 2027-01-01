#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh status-page copies it in). The
# panel and the Panel helper are customer-login's.
#   status-page.guest.sh runs             each service the page may list, and whether
#                                         systemd says it runs: active or not
#   status-page.guest.sh stop UNIT        stop it, as an admin at a terminal would
#   status-page.guest.sh start UNIT       start it again
#   status-page.guest.sh helper hang|answer  stop the Panel helper where it is, so that
#                                         it accepts and never answers, and let it go on
#   status-page.guest.sh names            what the page must not say: this server's
#                                         host names, addresses and kernel
#   status-page.guest.sh file             the mode and owner of what the panel keeps
#   status-page.guest.sh finish           start what the proof stopped
set -uo pipefail

# The services the proof stops, and no other.
known() { case "$1" in mariadb | lsws) ;; *) echo "not a service of this proof: $1" >&2; exit 2 ;; esac; }

case "${1:-}" in
  runs)
    for unit in lsws mariadb stalwart pdns; do
      if systemctl is-active --quiet "$unit"; then echo "$unit active"; else echo "$unit not"; fi
    done
    ;;
  stop) known "${2:-}"; systemctl stop "$2" && echo "$2 is stopped" ;;
  start) known "${2:-}"; systemctl start "$2" && echo "$2 runs" ;;
  helper)
    case "${2:-}" in
      hang) pkill -STOP -x hostbroker && echo "the Panel helper does not answer" ;;
      answer) pkill -CONT -x hostbroker && echo "the Panel helper answers" ;;
      *) exit 2 ;;
    esac
    ;;
  names)
    { hostname; hostname -s; hostname -f; hostname -I | tr ' ' '\n'; uname -r; } 2>/dev/null | grep -v '^localhost' | awk 'length > 3' | sort -u
    ;;
  file)
    # The newest run's state, as customer-login.guest.sh keeps it.
    path="$(find /var/lib/sifpanel -maxdepth 4 -path '*/state/status-page/status-page.json' -printf '%T@ %p\n' 2>/dev/null | sort -rn | head -1 | cut -d' ' -f2-)"
    [ -n "$path" ] || { echo "no status-page.json"; exit 1; }
    stat -c '%a %U:%G' "$path" "$(dirname "$path")"
    ;;
  finish)
    pkill -CONT -x hostbroker
    for unit in lsws mariadb; do
      if systemctl is-enabled --quiet "$unit" 2>/dev/null; then systemctl start "$unit"; fi
    done
    exit 0
    ;;
  *)
    echo "usage: status-page.guest.sh runs | stop UNIT | start UNIT | helper hang|answer | names | file | finish" >&2
    exit 2
    ;;
esac
