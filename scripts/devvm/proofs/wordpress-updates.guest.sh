#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh wordpress-updates copies it in).
#   wordpress-updates.guest.sh start DIR PORT    start the broker and the panel
#   wordpress-updates.guest.sh storage KEY       let the broker's KEY into the
#                                                stand-in backup storage; prints its
#                                                host key (panel-screens.guest.sh)
#   wordpress-updates.guest.sh old-plugin USER   put the pinned old Classic Editor
#                                                in the website, as its own user and
#                                                as if it were a Git checkout
#   wordpress-updates.guest.sh old-wordpress USER  put the pinned old WordPress and
#                                                old theme in the website, and leave
#                                                it without an administrator
#   wordpress-updates.guest.sh state USER        what the website is like on disk
#   wordpress-updates.guest.sh wordpress-state USER  its WordPress, database, theme
#                                                and administrators
#   wordpress-updates.guest.sh page DOMAIN       what a visitor gets: status, then page
#   wordpress-updates.guest.sh watch-start       record who runs WP-CLI, and with what
#   wordpress-updates.guest.sh watch-stop        print what was recorded
#   wordpress-updates.guest.sh block USER        downloads.wordpress.org stops
#                                                answering here
#   wordpress-updates.guest.sh unblock           it answers again
#   wordpress-updates.guest.sh finish DOMAIN     delete what the run left, stop both
# The panel runs as sifpanel, the broker's controller, with throwaway state in
# DIR, and listens on 127.0.0.1:PORT only.
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
PHP="$LSWS/lsphp83/bin/php"
WPCLI=/usr/local/lib/sifruno/wp-cli-3.0.1.phar
STORE=/srv/sifruno-backup-target
PLUGIN=classic-editor
# An old release of a small plugin that runs on PHP 8.3, as does the new one.
OLD_VERSION=1.6.5
# The WordPress before the current release, and an old release of a theme.
OLD_WORDPRESS=7.1.5
THEME=twentytwentyfour
OLD_THEME=1.1
MARK='# sifruno wordpress-updates proof'
SEEN=/run/sifruno-proof-wpcli.seen
WATCHER=/run/sifruno-proof-wpcli.pid
# Set when this run wrote lsphp's php-cli.ini, so finish takes it away again.
TRUST_MARK=/var/lib/sifruno-proof-wpupdates.trust
TRUST_PHP=/usr/share/sifruno-devvm-trust.php

fails=0
pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
valid_user() { [[ "$1" =~ ^[a-z][a-z0-9_-]{0,31}$ ]] && id -u "$1" >/dev/null 2>&1; }
# WP-CLI as the website's user, as the broker runs it.
wp() {
  local user="$1"
  shift
  (cd / && runuser -u "$user" -- "$PHP" -d memory_limit=256M "$WPCLI" --path="/home/$user/public_html" --no-color --context=cli "$@")
}

# The VM's outgoing connections may pass a proxy with a certificate authority
# of its own, in the trust store. WordPress trusts only the list it ships, so
# PHP's command line is pointed at the trust store (docs/proofs/README.md).
# Certificate checking stays on, and the PHP that serves websites is as before.
trust_proxy() {
  local etc="$LSWS/lsphp83/etc"
  [ ! -e "$etc/php-cli.ini" ] || return 0
  [ -n "$(ls -A /etc/pki/ca-trust/source/anchors 2>/dev/null)" ] || return 0
  cat > "$TRUST_PHP" <<'PHP'
<?php
// This VM only: WP-CLI checks certificates against this server's trust store.
$GLOBALS['wp_filter']['http_request_args'][10]['devvm-trust'] = [
    'accepted_args' => 1,
    'function' => static function ($args) {
        $args['sslcertificates'] = '/etc/pki/tls/certs/ca-bundle.crt';
        return $args;
    },
];
PHP
  chmod 0644 "$TRUST_PHP"
  sed "s|^auto_prepend_file =.*|auto_prepend_file = $TRUST_PHP|" "$etc/php.ini" > "$etc/php-cli.ini"
  chmod 0644 "$etc/php-cli.ini"
  : > "$TRUST_MARK"
  echo "  lsphp's PHP command line now trusts this server's certificate store, for this run"
}

unblock() { sed -i "/$MARK\$/d" /etc/hosts; restorecon /etc/hosts 2>/dev/null; return 0; }
watch_stop() {
  [ -s "$WATCHER" ] && kill "$(cat "$WATCHER")" 2>/dev/null
  rm -f -- "$WATCHER"
}
stop_panel() {
  pkill -x sifruno
  for _ in $(seq 1 60); do pgrep -x sifruno >/dev/null || return 0; sleep 1; done
}

case "${1:-}" in
  start)
    dir="$2"
    port="$3"
    echo "# guest: $(cat /etc/almalinux-release), kernel $(uname -r), SELinux $(getenforce)"
    echo "# $(rpm -q openlitespeed lsphp83 mariadb-server | paste -sd ' ')"
    ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
    # As wordpress-wizard does: the LSCache stores folder of this release.
    # shellcheck disable=SC1091
    (SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 . "$BIN/install.sh" && step_lscache) || fail "the installer's LSCache stores step runs"
    unblock
    trust_proxy
    systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
    systemctl reset-failed sifruno-broker-proof 2>/dev/null
    systemd-run --quiet --unit sifruno-broker-proof --collect \
      "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
    for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
    check "the broker runs" test -S "$SOCKET"
    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno
    restorecon -R "$dir" 2>/dev/null
    runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$port --sites-listen '' --state ./state --ui ./dist \
      --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf >> panel.log 2>&1 &"
    for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 2; done
    check "the panel answers on 127.0.0.1:$port as sifpanel" bash -c "curl -fs -o /dev/null http://127.0.0.1:$port/ && [ \"\$(ps -o user= -p \$(pgrep -x sifruno | head -1))\" = sifpanel ]"
    exit "$fails"
    ;;
  storage)
    exec "$BIN/panel-screens.guest.sh" storage "$2"
    ;;
  old-plugin)
    user="$2"
    valid_user "$user" || exit 2
    if ! wp "$user" plugin install "$PLUGIN" --version="$OLD_VERSION" --force --activate >&2; then
      echo "WP-CLI could not install $PLUGIN $OLD_VERSION. If it says the certificate is not trusted, see docs/proofs/README.md on the proxy." >&2
      exit 1
    fi
    # WP-CLI 3 leaves such a plugin as it is unless it is told not to.
    runuser -u "$user" -- mkdir -p "/home/$user/public_html/wp-content/plugins/$PLUGIN/.git"
    ;;
  old-wordpress)
    user="$2"
    valid_user "$user" || exit 2
    root="/home/$user/public_html"
    # Only the page updates this website: WordPress's own update in the
    # background could be faster.
    wp "$user" config set AUTOMATIC_UPDATER_DISABLED true --raw --type=constant >&2 || exit 1
    # It names every file the older release does not have; their number is enough.
    wp "$user" core update --version="$OLD_WORDPRESS" --force 2>&1 | sed '/^File removed: /d' >&2 || exit 1
    # The database says it is as old as the files, as on a website that never
    # had the newer WordPress, so its upgrade has something to do.
    files_db="$(sed -n 's/^\$wp_db_version = \([0-9]*\);.*/\1/p' "$root/wp-includes/version.php")"
    wp "$user" option update db_version "$files_db" >&2 || exit 1
    wp "$user" theme install "$THEME" --version="$OLD_THEME" --force >&2 || exit 1
    runuser -u "$user" -- mkdir -p "$root/wp-content/themes/$THEME/.git"
    for id in $(wp "$user" user list --role=administrator --field=ID); do
      wp "$user" user set-role "$id" subscriber >&2 || exit 1
    done
    ;;
  wordpress-state)
    user="$2"
    valid_user "$user" || exit 2
    root="/home/$user/public_html"
    echo "wordpress=$(sed -n "s/^\$wp_version = '\([^']*\)';.*/\1/p" "$root/wp-includes/version.php")"
    echo "files_db=$(sed -n 's/^\$wp_db_version = \([0-9]*\);.*/\1/p' "$root/wp-includes/version.php")"
    echo "db=$(wp "$user" option get db_version 2>/dev/null)"
    echo "theme=$(sed -n 's/^Version:[[:space:]]*\([0-9][0-9.]*\).*/\1/p' "$root/wp-content/themes/$THEME/style.css" 2>/dev/null | head -1)"
    # "?" when WP-CLI could not say, so that a failure is not read as none.
    echo "administrators=$(wp "$user" user list --role=administrator --format=count 2>/dev/null || echo '?')"
    echo "checksums=$(wp "$user" core verify-checksums >/dev/null 2>&1 && echo ok || echo differ)"
    ;;
  state)
    user="$2"
    valid_user "$user" || exit 2
    uid="$(id -u "$user")"
    root="/home/$user/public_html"
    main="$root/wp-content/plugins/$PLUGIN/$PLUGIN.php"
    echo "uid=$uid"
    echo "plugin_version=$(sed -n 's/^[[:space:]*]*Version:[[:space:]]*\([0-9][0-9.]*\).*/\1/p' "$main" 2>/dev/null | head -1)"
    echo "plugin_files=$(find "$root/wp-content/plugins/$PLUGIN" -type f 2>/dev/null | wc -l)"
    echo "foreign=$(find "$root" \( ! -user "$user" -o ! -group "$user" \) 2>/dev/null | wc -l)"
    echo "maintenance=$([ -e "$root/.maintenance" ] && echo yes || echo no)"
    # What an update unpacks into, and the copy WordPress keeps of a plugin
    # while it replaces it. WordPress 7.2 keeps an index.php of its own there.
    echo "leftovers=$({ find "$root/wp-content/upgrade" -mindepth 1 ! -path "$root/wp-content/upgrade/index.php" 2>/dev/null; find "$root/wp-content/upgrade-temp-backup" -mindepth 2 2>/dev/null; } | head -5 | paste -sd ' ')"
    echo "units=$(systemctl list-units --all --no-legend --plain "sifruno-site-$uid-*" 2>/dev/null | awk '{print $1}' | paste -sd ' ')"
    echo "wpcli_running=$(ps -e -o comm=,args= | awk '$1 ~ /^(php|lsphp)/ && /wp-cli-[0-9.]*\.phar/' | wc -l)"
    ;;
  page)
    curl -s --max-time 120 -o /run/sifruno-proof-page -w '%{http_code}\n' -H "Host: $2" http://127.0.0.1/
    head -c 200000 /run/sifruno-proof-page
    rm -f /run/sifruno-proof-page
    ;;
  watch-start)
    watch_stop
    : > "$SEEN"
    # Only the PHP that runs the phar: systemd-run and setpriv name it in
    # their arguments while they are still root, on the way to the user. Every
    # 2 seconds: a look takes half a second of the emulated VM's CPU, and a
    # WP-CLI command there runs for several seconds.
    nohup bash -c "while :; do ps -e -o uid=,comm=,args= | awk '\$2 ~ /^(php|lsphp)/ && /wp-cli-[0-9.]*[.]phar/' >> $SEEN; sleep 2; done" >/dev/null 2>&1 < /dev/null &
    echo $! > "$WATCHER"
    ;;
  watch-stop)
    watch_stop
    # One line for each user and WP-CLI command seen.
    sed -n 's/^ *\([0-9]*\) .*wp-cli-[0-9.]*\.phar .*--context=cli \(.*\)$/\1 \2/p' "$SEEN" 2>/dev/null | sort -u
    rm -f -- "$SEEN"
    ;;
  block)
    user="$2"
    valid_user "$user" || exit 2
    reach() { (cd / && runuser -u "$user" -- curl -s -o /dev/null --max-time 60 -I "https://downloads.wordpress.org/plugin/$PLUGIN.$OLD_VERSION.zip"); }
    reach && before=yes || before=no
    printf '127.0.0.1 downloads.wordpress.org %s\n::1 downloads.wordpress.org %s\n' "$MARK" "$MARK" >> /etc/hosts
    reach && after=yes || after=no
    echo "reached_before=$before"
    echo "reached_after=$after"
    ;;
  unblock) unblock ;;
  finish)
    domain="$2"
    watch_stop
    unblock
    stop_panel
    # The script deletes its website through the panel. One still here (a run
    # that stopped early) goes through the broker, and its database with it.
    if [ -S "$SOCKET" ] && [ -x "$BIN/brokerdrive" ]; then
      drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
      while read -r id revision user; do
        if drive delete --id "$id" --revision "$revision" --reason 'Stopped proof' </dev/null >/dev/null 2>&1; then
          mysql -e "DROP DATABASE IF EXISTS \`${user}_wp\`" 2>/dev/null
          for host in $(mysql -N -e "SELECT Host FROM mysql.user WHERE User = '${user}_wp'" 2>/dev/null); do
            mysql -e "DROP USER '${user}_wp'@'$host'" 2>/dev/null
          done
          echo "  finish deleted the account left for $domain"
        else
          fail "the account for $domain could not be deleted; delete it before the next proof"
        fi
      done < <(drive list 2>/dev/null | python3 -c 'import json, sys
d = json.load(sys.stdin)
d = d.get("items", d) if isinstance(d, dict) else d
for a in d or []:
    if a["domain"] == sys.argv[1]: print(a["id"], a["revision"], a["username"])' "$domain" 2>/dev/null)
    fi
    systemctl stop sifruno-broker-proof 2>/dev/null
    [ -z "${domain%%.*}" ] || rm -rf -- "${STORE:?}/${domain%%.*}"
    if [ -e "$TRUST_MARK" ]; then rm -f -- "$LSWS/lsphp83/etc/php-cli.ini" "$TRUST_PHP" "$TRUST_MARK"; fi
    exit "$fails"
    ;;
  *)
    echo "usage: wordpress-updates.guest.sh start DIR PORT | storage KEY | old-plugin USER | old-wordpress USER | state USER | wordpress-state USER | page DOMAIN | watch-start | watch-stop | block USER | unblock | finish DOMAIN" >&2
    exit 2
    ;;
esac
