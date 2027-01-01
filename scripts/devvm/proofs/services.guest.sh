#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh services copies it in).
#   services.guest.sh unit UNIT          what systemd says: state, main PID, start
#   services.guest.sh stop UNIT          stop it, as an admin at a terminal would
#   services.guest.sh break web|dns      an error in the web server's settings, or a
#                                        name server that cannot start
#   services.guest.sh mend web|dns       take that back
#   services.guest.sh last-line FILE     the last line of a log file
#   services.guest.sh journal            a program's error, a warning with markup and
#                                        an escape sequence, and an ordinary line
#   services.guest.sh page DOMAIN        the website's home page over http
#   services.guest.sh watch DOMAIN FILE  ask for that page five times a second, and
#                                        write when it did not answer, until FILE.stop
#   services.guest.sh watched FILE       end that; the longest time without an answer
#   services.guest.sh dig NAME TYPE      ask this server's PowerDNS
#   services.guest.sh greets             the mail server's greeting on port 25
#   services.guest.sh storage KEY        as in panel-screens.guest.sh
#   services.guest.sh finish             take back everything, and start what rests
set -uo pipefail

OLS=/usr/local/lsws/conf/httpd_config.conf
KEPT=/root/sifproof-httpd_config.conf
DROPIN=/run/systemd/system/pdns.service.d

mend() {
  case "$1" in
    web)
      [ -e "$KEPT" ] || return 0
      cat -- "$KEPT" > "$OLS" && rm -f -- "$KEPT"
      ;;
    dns)
      rm -f -- "$DROPIN/sifproof.conf"
      rmdir -- "$DROPIN" 2>/dev/null
      systemctl daemon-reload
      ;;
  esac
}

case "${1:-}" in
  unit) systemctl show --timestamp=unix -p ActiveState -p MainPID -p ActiveEnterTimestamp "$2" ;;
  stop) systemctl stop "$2" ;;
  break)
    case "$2" in
      web)
        [ -e "$KEPT" ] || cp -p -- "$OLS" "$KEPT"
        printf '\nvirtualhost sifproof {\n  vhRoot                  /tmp\n  configFile              /nowhere/sifproof.conf\n}\n' >> "$OLS"
        # Its test exits 2 for these settings: the lines that name the
        # vhost are what shows the break took.
        out="$(/usr/local/lsws/bin/openlitespeed -t 2>&1)"
        grep -m 3 sifproof <<<"$out" || { echo "openlitespeed -t did not name the broken vhost" >&2; exit 1; }
        ;;
      dns)
        mkdir -p -- "$DROPIN"
        printf '[Service]\nExecStart=\nExecStart=/bin/false\nRestart=no\n' > "$DROPIN/sifproof.conf"
        systemctl daemon-reload
        ;;
    esac
    ;;
  mend) mend "$2" ;;
  last-line) tail -n 1 -- "$2" ;;
  journal)
    # $2 marks this run's lines, for the journal keeps those of runs before it.
    logger -t sifproof -p user.err "the disk of the proof is on fire $2"
    logger -t sifproof -p user.warning "$(printf '<b>not bold</b> \033[31mred\033[0m end %s' "$2")"
    logger -t sifproof -p user.info "an ordinary line of the proof $2"
    ;;
  page) curl -s --max-time 60 -H "Host: $2" http://127.0.0.1/ ;;
  watch)
    rm -f -- "$3" "$3.stop"
    # shellcheck disable=SC2016 # expands in the inner shell
    nohup bash -c 'while [ ! -e "$2.stop" ]; do
      at="$(date +%s%3N)"
      if curl -s -o /dev/null --max-time 20 -H "Host: $1" http://127.0.0.1/; then echo "$at yes"; else echo "$at no"; fi >> "$2"
      sleep 0.2
    done' watch "$2" "$3" >/dev/null 2>&1 < /dev/null &
    ;;
  watched)
    touch -- "$2.stop"
    sleep 2
    # From the last answer before a failed one to the next answer.
    awk '$2=="yes"{ if (failed && $1-last>worst) worst=$1-last; last=$1; failed=0; n++ } $2=="no"{ failed=1; lost++ } END{ printf "%d answers, %d without, longest %.1f s\n", n, lost, worst/1000 }' "$2"
    rm -f -- "$2" "$2.stop"
    ;;
  dig) dig +short +time=5 @127.0.0.1 "$2" "$3" ;;
  greets) timeout 20 bash -c 'exec 3<>/dev/tcp/127.0.0.1/25; head -c 3 <&3; echo QUIT >&3' 2>/dev/null ;;
  storage) exec /opt/sifruno-proof/panel-screens.guest.sh storage "$2" ;;
  finish)
    mend web
    mend dns
    systemctl reset-failed pdns 2>/dev/null
    for unit in lsws mariadb pdns crond stalwart; do
      if systemctl is-enabled --quiet "$unit" 2>/dev/null; then systemctl start "$unit"; fi
    done
    ;;
  *)
    sed -n '3,24p' "$0" >&2
    exit 2
    ;;
esac
