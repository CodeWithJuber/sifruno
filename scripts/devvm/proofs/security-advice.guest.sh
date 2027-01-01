#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh security-advice copies it in). The
# panel and the Panel helper are customer-login's.
#   security-advice.guest.sh helper hang|answer   stop the Panel helper where it is, so
#                                                 that it accepts and never answers, and
#                                                 let it go on
#   security-advice.guest.sh aside                the mode, owner and checks of the file
#                                                 that holds what is set aside
#   security-advice.guest.sh finish               let the Panel helper go on
set -uo pipefail

case "${1:-}" in
  helper)
    case "${2:-}" in
      hang) pkill -STOP -x hostbroker && echo "the Panel helper does not answer" ;;
      answer) pkill -CONT -x hostbroker && echo "the Panel helper answers" ;;
      *) exit 2 ;;
    esac
    ;;
  aside)
    # The newest run's state, as customer-login.guest.sh keeps it.
    file="$(find /var/lib/sifpanel -maxdepth 4 -path '*/state/security-advice/aside.json' -printf '%T@ %p\n' 2>/dev/null | sort -rn | head -1 | cut -d' ' -f2-)"
    [ -n "$file" ] || { echo "no aside.json"; exit 1; }
    stat -c '%a %U:%G' "$file"
    grep -o '"alerts"' "$file" || echo "no alerts in it"
    ;;
  finish) pkill -CONT -x hostbroker; exit 0 ;;
  *)
    echo "usage: security-advice.guest.sh helper hang|answer | aside | finish" >&2
    exit 2
    ;;
esac
