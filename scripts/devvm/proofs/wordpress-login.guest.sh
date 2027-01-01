#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh wordpress-login copies it in, and
# wordpress-updates.guest.sh, which starts the broker and the panel).
#   wordpress-login.guest.sh start DIR PORT     start the broker and the panel
#   wordpress-login.guest.sh pages USER         the one-time sign-in pages in the
#                                               website: owner, mode, what waits
#   wordpress-login.guest.sh state USER         what a sign-in must leave as it was
#   wordpress-login.guest.sh people USER        a second administrator, and an editor
#   wordpress-login.guest.sh break USER fatal|slow  WordPress stops, or hangs, when
#                                               it starts
#   wordpress-login.guest.sh mend USER          it starts again
#   wordpress-login.guest.sh address USER URL   WordPress calls itself URL
#   wordpress-login.guest.sh ask-address USER on|off  wp-config.php takes that from
#                                               the host name of the request
#   wordpress-login.guest.sh restart-broker     the Panel helper starts again
#   wordpress-login.guest.sh logs ID DIR SINCE  every line written since: the
#                                               website's access and error logs, the
#                                               web server's, the panel's, the broker's
#   wordpress-login.guest.sh finish DOMAIN...   delete what the run left, stop both
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
LSWS=/usr/local/lsws
PHP="$LSWS/lsphp83/bin/php"
WPCLI=/usr/local/lib/sifruno/wp-cli-3.0.1.phar
# The plugin that every WordPress loads, also while it signs somebody in.
BREAK=wp-content/mu-plugins/sifruno-proof.php

valid_user() { [[ "$1" =~ ^[a-z][a-z0-9_-]{0,31}$ ]] && id -u "$1" >/dev/null 2>&1; }
need_user() { valid_user "$1" || { echo "no such website user" >&2; exit 2; }; }
# WP-CLI as the website's user, as the broker runs it.
wp() {
  local user="$1"
  shift
  (cd / && runuser -u "$user" -- "$PHP" -d memory_limit=256M "$WPCLI" --path="/home/$user/public_html" --no-color --context=cli "$@")
}

case "${1:-}" in
  start) exec "$BIN/wordpress-updates.guest.sh" start "$2" "$3" ;;
  pages)
    need_user "$2"
    # What waits is what follows the end of the PHP; once used there is none.
    find "/home/$2/public_html" -maxdepth 1 -name 'sifruno-login-*' -printf '%f\t%y\t%u:%g\t%m\t' -exec sed -n 's/^__halt_compiler();//p' {} \; -printf '\n'
    ;;
  state)
    need_user "$2"
    user="$2" root="/home/$2/public_html" uid="$(id -u "$2")"
    # Passwords are compared, never shown: a digest of what WordPress keeps.
    echo "passwords=$(wp "$user" user list --fields=ID,user_login,user_pass,roles --format=csv 2>/dev/null | sha256sum | cut -c1-16)"
    echo "plugins=$(wp "$user" plugin list --fields=name,status,version --format=csv 2>/dev/null | paste -sd ' ')"
    echo "extra=$(find "$root" -maxdepth 1 -printf '%f\n' | LC_ALL=C sort | paste -sd ' ') | $(find "$root/wp-content/mu-plugins" -mindepth 1 -printf '%f\n' 2>/dev/null | LC_ALL=C sort | paste -sd ' ')"
    echo "foreign=$(find "$root" \( ! -user "$user" -o ! -group "$user" \) 2>/dev/null | wc -l)"
    echo "units=$(systemctl list-units --all --no-legend --plain "sifruno-site-$uid-*" 2>/dev/null | awk '{print $1}' | paste -sd ' ')"
    echo "wpcli=$(ps -e -o comm=,args= | awk '$1 ~ /^(php|lsphp)/ && /wp-cli-[0-9.]*\.phar/' | wc -l)"
    ;;
  people)
    need_user "$2"
    # WP-CLI makes each a password of its own and prints it: not kept.
    wp "$2" user create second second@proof.test --role=administrator >/dev/null && wp "$2" user create editor editor@proof.test --role=editor >/dev/null
    ;;
  break)
    need_user "$2"
    case "$3" in
      fatal) code='<?php sifruno_proof_missing_function();' ;;
      slow) code='<?php sleep(600);' ;;
      *) exit 2 ;;
    esac
    runuser -u "$2" -- mkdir -p "/home/$2/public_html/wp-content/mu-plugins"
    printf '%s\n' "$code" | runuser -u "$2" -- tee "/home/$2/public_html/$BREAK" >/dev/null
    ;;
  mend)
    need_user "$2"
    runuser -u "$2" -- rm -f -- "/home/$2/public_html/$BREAK"
    # Empty unless the website has others.
    runuser -u "$2" -- rmdir "/home/$2/public_html/wp-content/mu-plugins" 2>/dev/null
    exit 0
    ;;
  address)
    need_user "$2"
    wp "$2" option update siteurl "$3" >/dev/null && wp "$2" option update home "$3" >/dev/null
    ;;
  ask-address)
    need_user "$2"
    for name in WP_HOME WP_SITEURL; do
      if [ "$3" = on ]; then wp "$2" config set "$name" "'http://' . \$_SERVER['HTTP_HOST']" --raw --type=constant >/dev/null; else wp "$2" config delete "$name" --type=constant >/dev/null; fi || exit 1
    done
    ;;
  restart-broker)
    # As wordpress-updates.guest.sh starts it.
    ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
    before="$(systemctl show -p MainPID --value sifruno-broker-proof)"
    systemctl stop sifruno-broker-proof
    systemctl reset-failed sifruno-broker-proof 2>/dev/null
    systemd-run --quiet --unit sifruno-broker-proof --collect \
      "$BIN/hostbroker" --state /var/lib/sifruno-broker --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
    for _ in $(seq 1 60); do [ -S "$SOCKET" ] && systemctl is-active -q sifruno-broker-proof && break; sleep 1; done
    after="$(systemctl show -p MainPID --value sifruno-broker-proof)"
    if [ "${after:-0}" -gt 0 ] && [ "$after" != "$before" ]; then echo restarted; else echo "not restarted: $before, $after"; fi
    ;;
  logs)
    [[ "$2" =~ ^[a-f0-9]{32}$ && "$4" =~ ^[0-9]+$ ]] || exit 2
    for file in "$LSWS/logs/sifruno/u${2:0:31}"/*.log* "$LSWS"/logs/*.log* "$3/panel.log"; do
      if [ ! -f "$file" ] || [ "$(stat -c %Y "$file")" -lt "$4" ]; then continue; fi
      echo "## $file"
      case "$file" in *.gz) zcat "$file" ;; *) cat "$file" ;; esac
    done
    echo "## the broker"
    journalctl -u sifruno-broker-proof --since "@$4" --no-pager -o cat
    ;;
  finish)
    shift
    pkill -x sifruno
    for _ in $(seq 1 60); do pgrep -x sifruno >/dev/null || break; sleep 1; done
    fails=0
    # The script deletes its websites through the panel. One still here (a run
    # that stopped early) goes through the broker, and its database with it.
    drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
    if [ -S "$SOCKET" ] && [ -x "$BIN/brokerdrive" ]; then
      while read -r id revision user; do
        if drive delete --id "$id" --revision "$revision" --reason 'Stopped proof' </dev/null >/dev/null 2>&1; then
          mysql -e "DROP DATABASE IF EXISTS \`${user}_wp\`" 2>/dev/null
          for host in $(mysql -N -e "SELECT Host FROM mysql.user WHERE User = '${user}_wp'" 2>/dev/null); do
            mysql -e "DROP USER '${user}_wp'@'$host'" 2>/dev/null
          done
          echo "  finish deleted an account this run left"
        else
          echo "FAIL  an account this run left could not be deleted; delete it before the next proof"
          fails=1
        fi
      done < <(drive list 2>/dev/null | python3 -c 'import json, sys
d = json.load(sys.stdin)
d = d.get("items", d) if isinstance(d, dict) else d
for a in d or []:
    if a["domain"] in sys.argv[1:]: print(a["id"], a["revision"], a["username"])' "$@" 2>/dev/null)
    fi
    # Stops the broker, and puts PHP's command line back.
    "$BIN/wordpress-updates.guest.sh" finish '' || fails=1
    exit "$fails"
    ;;
  *)
    echo "usage: wordpress-login.guest.sh start DIR PORT | pages USER | state USER | people USER | break USER fatal|slow | mend USER | address USER URL | ask-address USER on|off | restart-broker | logs ID DIR SINCE | finish DOMAIN..." >&2
    exit 2
    ;;
esac
