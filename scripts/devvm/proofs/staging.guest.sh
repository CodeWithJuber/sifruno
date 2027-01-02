#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh staging and proof.sh copy-live copy
# it in, and wordpress-updates.guest.sh, which starts the broker and the panel).
#   staging.guest.sh start DIR PORT       start the broker and the panel
#   staging.guest.sh seed USER DOMAIN     a post with a picture, a second user, a
#                                         plugin, a serialized setting with the
#                                         address, a due timed job and 300 MB of
#                                         uploads, as the website's own user
#   staging.guest.sh state USER           what its WordPress says of itself
#   staging.guest.sh digest USER          its files and the content of its database
#   staging.guest.sh names USER DOMAIN SOURCE-USER
#                                         how many lines of USER's database and
#                                         files name DOMAIN or SOURCE-USER's home
#   staging.guest.sh secrets USER OTHER   how many passwords and keys the two
#                                         wp-config.php have in common
#   staging.guest.sh mail USER            what wp_mail answers
#   staging.guest.sh post USER TITLE      publish a post
#   staging.guest.sh page DOMAIN [PATH]   what a visitor gets: status, then page
#   staging.guest.sh plain DOMAIN         what http alone answers: its status
#   staging.guest.sh watch-start DOMAIN   ask for its home page every second
#   staging.guest.sh watch-stop           how often, every answer but 200, which
#                                         answers there were, and the last
#   staging.guest.sh fill USER | empty USER  1200 MB in the website, and gone again
#   staging.guest.sh storage KEY          let the broker's KEY into the stand-in
#                                         backup storage; prints its host key
#   staging.guest.sh kept USER            what a copy that is put live has to leave:
#                                         a sum of wp-config.php, the folder's inode
#   staging.guest.sh mark USER            a file in its theme, as a change on a copy
#   staging.guest.sh marked USER          whether it is there, and what of a copy is
#   staging.guest.sh close-folder USER NAME  a folder with a page that its
#                                         .htaccess keeps every visitor from
#   staging.guest.sh order-start USER DOMAIN  let visitors order, and order every
#                                         second; each answer is written down
#   staging.guest.sh order-wait USER      wait until its files are being replaced
#   staging.guest.sh order-stop USER SINCE  stop that: how many orders it took, how
#                                         many of those are not in its database,
#                                         and how many came after SINCE (seconds
#                                         since 1970) and before it was closed
#   staging.guest.sh opcache-forever USER DOMAIN  PHP never looks again at a file
#                                         it has read, for the whole server, and
#                                         the website's .user.ini asks for 600
#                                         seconds; says what its PHP has
#   staging.guest.sh opcache-normal USER  both are as before
#   staging.guest.sh marker USER          a file in its public_html
#   staging.guest.sh marker-wait USER     wait until that is gone: its files are
#                                         being replaced
#   staging.guest.sh hide-storage DOMAIN | show-storage DOMAIN  the backup storage
#                                         of the run is somewhere else, and is
#                                         there again
#   staging.guest.sh open-by-hand USER ID  its own wp-config.php is written back, as
#                                         its owner can do over SFTP
#   staging.guest.sh no-config USER       its wp-config.php is deleted
#   staging.guest.sh fill-limit USER      files beside public_html until its disk
#                                         limit has 40 MB left
#   staging.guest.sh empty-limit USER     they are gone
#   staging.guest.sh link-uploads USER | unlink-uploads USER  its uploads folder
#                                         becomes a link to a folder beside
#                                         wp-content, and a folder again
#   staging.guest.sh break-https USER | mend-https USER  every page fails that is
#                                         asked for over https, and none again
#   staging.guest.sh restart-broker       the Panel helper starts again
#   staging.guest.sh restart-panel        the panel is killed and starts again
#   staging.guest.sh left DOMAIN USER     what is left of a copy on the server
#   staging.guest.sh finish DOMAIN...     delete what the run left, stop both
# No password or key is printed.
set -uo pipefail

BIN=/opt/sifruno-proof
LSWS=/usr/local/lsws
PHP="$LSWS/lsphp83/bin/php"
WPCLI=/usr/local/lib/sifruno/wp-cli-3.0.1.phar
SOCKET=/run/sifruno-broker/control.sock
SEEN=/run/sifruno-proof-staging.seen
WATCHER=/run/sifruno-proof-staging.pid
ORDERS=/run/sifruno-proof-orders.seen
ORDERER=/run/sifruno-proof-orders.pid
OPCACHE=99-sifruno-proof.ini
WAYBACK=/var/lib/sifruno-broker/backup/live
STORAGE=/srv/sifruno-backup-target

valid_user() { [[ "$1" =~ ^[a-z][a-z0-9_-]{0,31}$ ]] && id -u "$1" >/dev/null 2>&1; }
need_user() { valid_user "$1" || { echo "no such website user" >&2; exit 2; }; }
need_domain() { [[ "$1" =~ ^[a-z0-9.-]+\.test$ ]] || { echo "not a domain of a proof" >&2; exit 2; }; }
# WP-CLI as the website's user, as the broker runs it.
wp() {
  local user="$1"
  shift
  (cd / && runuser -u "$user" -- "$PHP" -d memory_limit=256M "$WPCLI" --path="/home/$user/public_html" --no-color --context=cli "$@")
}
dump() { mysqldump --skip-comments --skip-dump-date --single-transaction --skip-extended-insert "$@"; }
watch_stop() {
  [ -s "$WATCHER" ] && kill "$(cat "$WATCHER")" 2>/dev/null
  rm -f -- "$WATCHER"
}
order_stop() {
  [ -s "$ORDERER" ] && kill "$(cat "$ORDERER")" 2>/dev/null
  rm -f -- "$ORDERER"
}
# The folder this PHP reads more settings from, as it says itself.
php_more() { "$PHP" --ini | sed -n 's/^Scan for additional .ini files in: *//p'; }
opcache_normal() {
  local more
  more="$(php_more)"
  [ -n "$more" ] && rm -f -- "$more/$OPCACHE"
}
# A file in the website's own mu-plugins, from stdin.
# shellcheck disable=SC2016 # the inner shell expands them
must_use() { runuser -u "$1" -- sh -c 'mkdir -p "$1" && cat > "$1/$2"' sh "/home/$1/public_html/wp-content/mu-plugins" "$2"; }

case "${1:-}" in
  start) exec "$BIN/wordpress-updates.guest.sh" start "$2" "$3" ;;
  seed)
    need_user "$2"
    need_domain "$3"
    user="$2" domain="$3" picture="/home/$2/proof-picture.png"
    # The smallest PNG there is: one dot.
    base64 -d <<< iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg== | runuser -u "$user" -- tee "$picture" >/dev/null || exit 1
    image="$(wp "$user" media import "$picture" --title=Picture --porcelain)" || exit 1
    runuser -u "$user" -- rm -f -- "$picture"
    url="$(wp "$user" post get "$image" --field=guid)" || exit 1
    wp "$user" post create --post_status=publish --post_title='A post with a picture' \
      --post_content="<p>Proof text.</p><img src=\"$url\" alt=\"Proof picture\"><a href=\"http://$domain/hello-world/\">First post</a>" >&2 || exit 1
    wp "$user" user create second second@proof.test --role=editor >/dev/null || exit 1
    wp "$user" plugin install classic-editor --activate >&2 || exit 1
    wp "$user" option update proof_setting "{\"url\":\"http://$domain/shop/\",\"home\":\"/home/$user/public_html\",\"n\":7}" --format=json >&2 || exit 1
    wp "$user" cron event schedule proof_due_job now hourly >&2 || exit 1
    runuser -u "$user" -- dd if=/dev/urandom of="/home/$user/public_html/wp-content/uploads/proof-large.bin" bs=1M count=300 status=none || exit 1
    echo seeded
    ;;
  state)
    need_user "$2"
    user="$2" root="/home/$2/public_html"
    echo "home=$(wp "$user" option get home 2>/dev/null)"
    echo "siteurl=$(wp "$user" option get siteurl 2>/dev/null)"
    echo "blog_public=$(wp "$user" option get blog_public 2>/dev/null)"
    echo "setting=$(wp "$user" option get proof_setting --format=json 2>/dev/null)"
    echo "cron_off=$(wp "$user" eval 'echo defined("DISABLE_WP_CRON") && DISABLE_WP_CRON ? "yes" : "no";' 2>/dev/null)"
    echo "posts=$(wp "$user" post list --post_type=post --post_status=publish --field=post_title 2>/dev/null | LC_ALL=C sort | paste -sd '|')"
    echo "users=$(wp "$user" user list --field=user_login 2>/dev/null | LC_ALL=C sort | paste -sd ' ')"
    echo "plugins=$(wp "$user" plugin list --status=active --field=name 2>/dev/null | LC_ALL=C sort | paste -sd ' ')"
    echo "pictures=$(find "$root/wp-content/uploads" -name '*.png' -type f 2>/dev/null | wc -l)"
    echo "foreign=$(find "$root" \( ! -user "$user" -o ! -group "$user" \) 2>/dev/null | wc -l)"
    ;;
  digest)
    need_user "$2"
    # Caches and what a visit changes are left out: transients, the timed jobs.
    (cd "/home/$2/public_html" && find . -path ./wp-content/cache -prune -o -path ./wp-content/litespeed -prune -o -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum) | sha256sum
    dump "${2}_wp" | grep -Ev "'(_site)?_transient_|'cron'" | sha256sum
    ;;
  names)
    need_user "$2"
    need_domain "$3"
    need_user "$4"
    # An address as it is written, in JSON, and in a URL's query. Without what
    # comes before it, test.DOMAIN would count as DOMAIN.
    form="(//|\\\\+/\\\\+/|%2[Ff]%2[Ff])${3//./\\.}|/home/$4([^a-z0-9_-]|\$)"
    saved="$(dump "${2}_wp")"
    [ -n "$saved" ] || { echo "its database could not be read" >&2; exit 1; }
    echo "database=$(grep -Ec -- "$form" <<< "$saved")"
    echo "files=$(grep -rIlE --exclude-dir=cache -- "$form" "/home/$2/public_html" | wc -l)"
    ;;
  secrets)
    need_user "$2"
    need_user "$3"
    values() {
      for name in DB_PASSWORD AUTH_KEY SECURE_AUTH_KEY LOGGED_IN_KEY NONCE_KEY AUTH_SALT SECURE_AUTH_SALT LOGGED_IN_SALT NONCE_SALT; do
        wp "$1" config get "$name" --type=constant 2>/dev/null
      done
    }
    mine="$(values "$2")" theirs="$(values "$3")"
    echo "of=$(wc -l <<< "$mine") $(wc -l <<< "$theirs")"
    echo "shared=$(grep -cFxf <(printf '%s\n' "$mine") <<< "$theirs")"
    ;;
  mail)
    need_user "$2"
    wp "$2" eval 'var_export(wp_mail("nobody@proof.test", "Proof", "Proof"));' 2>/dev/null
    ;;
  post)
    need_user "$2"
    wp "$2" post create --post_status=publish --post_title="$3" --porcelain
    ;;
  page)
    need_domain "$2"
    # Every name leads to this server, so that a redirect is followed to
    # whatever website it names, to https too. The proof's certificate is of an
    # authority that nobody trusts.
    curl -sLk --max-redirs 3 --noproxy '*' --connect-to ::127.0.0.1: --max-time 120 -o /run/sifruno-proof-page -w '%{http_code}\n' "http://$2/${3:-}"
    head -c 200000 /run/sifruno-proof-page
    rm -f /run/sifruno-proof-page
    ;;
  plain)
    need_domain "$2"
    curl -s --noproxy '*' --max-time 120 -o /dev/null -w '%{http_code}\n' -H "Host: $2" http://127.0.0.1/
    ;;
  watch-start)
    need_domain "$2"
    watch_stop
    : > "$SEEN"
    # Another address each time, so that PHP answers and not the page cache.
    nohup bash -c "n=0; while :; do n=\$((n + 1)); curl -s --noproxy '*' -o /dev/null --max-time 30 -w '%{http_code} curl=%{exitcode} after=%{time_total}s\n' -H 'Host: $2' \"http://127.0.0.1/?proof=\$n\" >> $SEEN; sleep 1; done" >/dev/null 2>&1 < /dev/null &
    echo $! > "$WATCHER"
    ;;
  watch-stop)
    watch_stop
    echo "asked=$(wc -l < "$SEEN")"
    echo "other=$(grep -cv '^200 ' "$SEEN")"
    echo "answers=$(cut -d' ' -f1 "$SEEN" | LC_ALL=C sort -u | paste -sd ' ')"
    echo "last=$(tail -n 1 "$SEEN" | cut -d' ' -f1)"
    # Without an answer: what curl says of it, and when.
    echo "none=$(grep '^000 ' "$SEEN" | head -n 5 | paste -sd ' ')"
    rm -f -- "$SEEN"
    ;;
  fill)
    need_user "$2"
    runuser -u "$2" -- fallocate -l 1200M "/home/$2/public_html/wp-content/uploads/proof-fill"
    ;;
  empty)
    need_user "$2"
    runuser -u "$2" -- rm -f -- "/home/$2/public_html/wp-content/uploads/proof-fill"
    ;;
  storage) exec "$BIN/panel-screens.guest.sh" storage "$2" ;;
  kept)
    need_user "$2"
    echo "config=$(sha256sum < "/home/$2/public_html/wp-config.php" | cut -c1-64)"
    echo "inode=$(stat -c %i "/home/$2/public_html")"
    ;;
  mark)
    need_user "$2"
    theme="$(wp "$2" theme list --status=active --field=name 2>/dev/null)"
    [[ "$theme" =~ ^[a-z0-9-]+$ ]] || exit 1
    echo 'changed on the copy' | runuser -u "$2" -- tee "/home/$2/public_html/wp-content/themes/$theme/proof-mark.txt" >/dev/null
    ;;
  marked)
    need_user "$2"
    root="/home/$2/public_html"
    echo "mark=$(find "$root/wp-content/themes" -name proof-mark.txt | wc -l)"
    echo "mail_held=$(find "$root/wp-content/mu-plugins" -name 'sifruno*' 2>/dev/null | wc -l)"
    echo "closed=$(wp "$2" eval 'echo "open";' 2>/dev/null | grep -qx open && echo no || echo yes)"
    ;;
  close-folder)
    need_user "$2"
    [[ "$3" =~ ^[a-z]+$ ]] || exit 2
    # shellcheck disable=SC2016 # the inner shell expands them
    runuser -u "$2" -- sh -c 'mkdir -p "$1" && echo "Require all denied" > "$1/.htaccess" && echo "not for visitors" > "$1/list.txt"' sh "/home/$2/public_html/$3"
    ;;
  order-start)
    need_user "$2"
    need_domain "$3"
    order_stop
    must_use "$2" proof-orders.php <<'ORDER' || exit 1
<?php
add_action('init', function () {
  if (!isset($_GET['proof_order'])) return;
  $id = wp_insert_post(array('post_type' => 'proof_order', 'post_status' => 'publish', 'post_title' => 'Order ' . (int) $_GET['proof_order']));
  if ($id && !is_wp_error($id)) exit('ordered');
});
ORDER
    : > "$ORDERS"
    nohup bash -c "n=0; while :; do n=\$((n + 1)); said=\$(curl -s --noproxy '*' --max-time 30 -w ' %{http_code}' -H 'Host: $3' \"http://127.0.0.1/?proof_order=\$n\"); echo \"\$(date +%s) \$n \${said##* } \$([ \"\$said\" = 'ordered 200' ] && echo taken || echo no)\" >> $ORDERS; sleep 1; done" >/dev/null 2>&1 < /dev/null &
    echo $! > "$ORDERER"
    ;;
  order-wait)
    need_user "$2"
    for _ in $(seq 1 3000); do
      [ -e "/home/$2/public_html/wp-content/mu-plugins/proof-orders.php" ] || { echo replaced; exit 0; }
      sleep 0.2
    done
    echo "not replaced"
    ;;
  order-stop)
    need_user "$2"
    [[ "$3" =~ ^[0-9]+$ ]] || exit 2
    order_stop
    # shellcheck disable=SC2016 # PHP expands them
    kept="$(wp "$2" eval 'global $wpdb; echo implode("\n", $wpdb->get_col("SELECT post_title FROM $wpdb->posts WHERE post_type = \"proof_order\"")), "\n";' 2>/dev/null)"
    echo "taken=$(awk '$4=="taken"' "$ORDERS" | wc -l)"
    echo "lost=$(awk '$4=="taken"{print "Order " $2}' "$ORDERS" | grep -cvxF -f <(printf '%s\n' "${kept:-none}"))"
    echo "late=$(awk -v since="$3" '$3=="503"{exit} $4=="taken" && $1>=since' "$ORDERS" | wc -l)"
    echo "refused=$(awk '$3=="503"' "$ORDERS" | wc -l)"
    rm -f -- "$ORDERS"
    runuser -u "$2" -- rm -f -- "/home/$2/public_html/wp-content/mu-plugins/proof-orders.php"
    ;;
  opcache-forever)
    need_user "$2"
    need_domain "$3"
    more="$(php_more)"
    [ -d "$more" ] || { echo "no folder for more PHP settings" >&2; exit 1; }
    printf '; Of proof.sh copy-live, which deletes it.\nopcache.enable=1\nopcache.validate_timestamps=0\n' > "$more/$OPCACHE"
    echo 'opcache.revalidate_freq=600' | runuser -u "$2" -- tee "/home/$2/public_html/.user.ini" >/dev/null
    # shellcheck disable=SC2016 # PHP expands them
    printf '%s\n' '<?php echo "timestamps=", (int) ini_get("opcache.validate_timestamps"), "\nseconds=", ini_get("opcache.revalidate_freq"), "\n";' | runuser -u "$2" -- tee "/home/$2/public_html/proof-ini.php" >/dev/null
    # The next visitor gets a new PHP, which reads the new settings.
    pkill -u "$2" lsphp
    sleep 2
    curl -s --noproxy '*' --max-time 60 -H "Host: $3" http://127.0.0.1/proof-ini.php
    runuser -u "$2" -- rm -f -- "/home/$2/public_html/proof-ini.php"
    ;;
  opcache-normal)
    need_user "$2"
    opcache_normal
    runuser -u "$2" -- rm -f -- "/home/$2/public_html/.user.ini"
    pkill -u "$2" lsphp
    sleep 2
    ;;
  marker)
    need_user "$2"
    echo marker | runuser -u "$2" -- tee "/home/$2/public_html/proof-marker.txt" >/dev/null
    ;;
  marker-wait)
    need_user "$2"
    for _ in $(seq 1 3000); do
      [ -e "/home/$2/public_html/proof-marker.txt" ] || { echo replaced; exit 0; }
      sleep 0.2
    done
    echo "not replaced"
    ;;
  hide-storage | show-storage)
    [[ "${2%%.*}" =~ ^stag[0-9]+$ ]] || exit 2
    from="$STORAGE/${2%%.*}"
    to="$from.away"
    [ "$1" = hide-storage ] || { to="$from" from="$from.away"; }
    [ ! -e "$to" ] && mv -- "$from" "$to" && echo moved
    ;;
  open-by-hand)
    need_user "$2"
    [[ "$3" =~ ^[a-f0-9]{32}$ ]] || exit 2
    runuser -u "$2" -- tee "/home/$2/public_html/wp-config.php" < "$WAYBACK/$3/wp-config.php" >/dev/null && echo opened
    ;;
  no-config)
    need_user "$2"
    runuser -u "$2" -- rm -- "/home/$2/public_html/wp-config.php" && echo deleted
    ;;
  fill-limit)
    need_user "$2"
    # shellcheck disable=SC2016 # the inner shell expands them
    runuser -u "$2" -- sh -c 'mkdir -p "$1" && fallocate -l 40M "$1/spare" && n=0 && for size in 1024 256 64 16 4 1; do while [ "$n" -lt 400 ] && fallocate -l "${size}M" "$1/$n" 2>/dev/null; do n=$((n + 1)); done; rm -f "$1/$n"; done; dd if=/dev/zero of="$1/last" bs=1k count=2048 2>/dev/null && echo "not full" || echo full; rm -f "$1/last" "$1/spare"' sh "/home/$2/proof-limit"
    ;;
  empty-limit)
    need_user "$2"
    runuser -u "$2" -- rm -rf -- "/home/$2/proof-limit"
    ;;
  link-uploads)
    need_user "$2"
    # shellcheck disable=SC2016 # the inner shell expands them
    runuser -u "$2" -- sh -c 'cd "$1" && mv wp-content/uploads pictures && ln -s ../pictures wp-content/uploads' sh "/home/$2/public_html"
    ;;
  unlink-uploads)
    need_user "$2"
    # shellcheck disable=SC2016 # the inner shell expands them
    runuser -u "$2" -- sh -c 'cd "$1" && [ -L wp-content/uploads ] && rm wp-content/uploads && mv pictures wp-content/uploads' sh "/home/$2/public_html"
    ;;
  break-https)
    need_user "$2"
    must_use "$2" proof-https.php <<'HTTPS'
<?php
if (PHP_SAPI !== 'cli' && is_ssl()) { http_response_code(500); exit('broken behind https'); }
HTTPS
    ;;
  mend-https)
    need_user "$2"
    runuser -u "$2" -- rm -f -- "/home/$2/public_html/wp-content/mu-plugins/proof-https.php"
    ;;
  restart-panel)
    pid="$(pgrep -xo sifruno)" || { echo "the panel does not run" >&2; exit 1; }
    dir="$(readlink "/proc/$pid/cwd")"
    mapfile -d '' args < "/proc/$pid/cmdline"
    kill -KILL "$pid"
    for _ in $(seq 1 60); do pgrep -x sifruno >/dev/null || break; sleep 1; done
    # "cd && nohup &" would leave a shell that holds this script's output open,
    # and the proof waits for that.
    # shellcheck disable=SC2016 # the inner shell expands them
    runuser -u sifpanel -- sh -c 'cd "$1" || exit 1; shift; nohup "$@" >> panel.log 2>&1 &' sh "$dir" "${args[@]}"
    for _ in $(seq 1 60); do after="$(pgrep -xo sifruno)" && break; sleep 1; done
    if [ -n "${after:-}" ] && [ "$after" != "$pid" ]; then echo restarted; else echo "not restarted"; fi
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
  left)
    need_domain "$2"
    [[ "$3" =~ ^[a-z][a-z0-9_-]{0,31}$ ]] || exit 2
    echo "account=$(id -u "$3" >/dev/null 2>&1 && echo yes || echo no)"
    echo "home=$([ -e "/home/$3" ] && echo yes || echo no)"
    # A database server that does not answer is not read as none.
    echo "databases=$(mysql -N -e "SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = '${3}_wp'" 2>/dev/null || echo '?')"
    echo "users=$(mysql -N -e "SELECT COUNT(*) FROM mysql.user WHERE User = '${3}_wp' OR User LIKE 'sifruno\\_rst\\_%'" 2>/dev/null || echo '?')"
    echo "vhosts=$(grep -rlF -- "$2" "$LSWS/conf" 2>/dev/null | wc -l)"
    ;;
  finish)
    shift
    watch_stop
    order_stop
    opcache_normal
    rm -f -- "$SEEN" "$ORDERS"
    # The backups proof.sh copy-live made.
    [[ "${1%%.*}" =~ ^stag[0-9]+$ ]] && rm -rf -- "${STORAGE:?}/${1%%.*}" "${STORAGE:?}/${1%%.*}.away"
    # Deletes the accounts with these domains and stops both.
    exec "$BIN/wordpress-login.guest.sh" finish "$@"
    ;;
  *)
    echo "usage: staging.guest.sh start DIR PORT | seed USER DOMAIN | state USER | digest USER | names USER DOMAIN SOURCE-USER | secrets USER OTHER | mail USER | post USER TITLE | page DOMAIN [PATH] | plain DOMAIN | watch-start DOMAIN | watch-stop | fill USER | empty USER | storage KEY | kept USER | mark USER | marked USER | close-folder USER NAME | order-start USER DOMAIN | order-wait USER | order-stop USER SINCE | opcache-forever USER DOMAIN | opcache-normal USER | marker USER | marker-wait USER | hide-storage DOMAIN | show-storage DOMAIN | open-by-hand USER ID | no-config USER | fill-limit USER | empty-limit USER | link-uploads USER | unlink-uploads USER | break-https USER | mend-https USER | restart-broker | restart-panel | left DOMAIN USER | finish DOMAIN..." >&2
    exit 2
    ;;
esac
