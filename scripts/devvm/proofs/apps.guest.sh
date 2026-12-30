#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh apps copies it in). apps.qa.mjs
# drives the wizard in a browser and asks this script for what only the server
# can say. Passwords come on stdin, never as arguments.
#   apps.guest.sh start DIR PORT      the real broker and a panel with new state
#   apps.guest.sh sample DIR          keep every process's arguments until stop-sample
#   apps.guest.sh stop-sample DIR
#   apps.guest.sh user DOMAIN DIR PORT   the hosting account of a website, or ""
#   apps.guest.sh visit KIND DOMAIN USER       what a visitor gets (joomla, nextcloud, wordpress)
#   apps.guest.sh signin KIND DOMAIN ADMIN     sign in as the admin; password on stdin
#   apps.guest.sh put|get|del DOMAIN ADMIN NAME [TEXT]   a file in Nextcloud
#   apps.guest.sh chunked DOMAIN ADMIN NAME    a file in parts, as Nextcloud's page sends 100 MiB and more
#   apps.guest.sh roundtrip DOMAIN DIR PORT    back up, delete nothing: prints the backup's ID
#   apps.guest.sh restore DOMAIN ID DIR PORT
#   apps.guest.sh storage DIR PORT             the stand-in backup storage
#   apps.guest.sh badsum on|off                a download that is one byte too long
#   apps.guest.sh delete DOMAIN DIR PORT
#   apps.guest.sh gone USER
#   apps.guest.sh leaks DIR                    the passwords (stdin) are in no list, log or record
#   apps.guest.sh finish DIR
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
STORE_USER=sifbackup
STORE_HOME=/srv/sifruno-backup-target
SINCE=/root/apps-proof.since
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
done_checks() { exit "$((fails > 0))"; }
ctl() { local dir="$1" port="$2"; shift 2; "$BIN/panelctl" --state "$dir/state" --panel-url "http://127.0.0.1:$port" websites "$@"; }
# get DOMAIN PATH: the status; the body is left in $body.
body="$(mktemp)"
trap 'rm -f -- "$body"' EXIT
get() { : > "$body"; curl -s --path-as-is --max-time 120 -o "$body" -w '%{http_code}' -H "Host: $1" "http://127.0.0.1$2"; }
# answers DOMAIN PATH CODES [WORDS]: one of CODES, and WORDS in the body.
answers() {
  local code=""
  for _ in $(seq 1 20); do
    code="$(get "$1" "$2")"
    if [[ " $3 " == *" $code "* ]] && { [ -z "${4:-}" ] || grep -qF -- "$4" "$body"; }; then pass "$2 answers $code${4:+ with $4}"; return; fi
    sleep 3
  done
  fail "$2 answers $code, not $3${4:+ with $4}"
}
# silent DOMAIN PATH: refused, not found, or run by PHP and saying nothing.
silent() {
  local code
  code="$(get "$1" "$2")"
  if [[ "$code" == 403 || "$code" == 404 ]] || { [ "$code" = 200 ] && [ ! -s "$body" ]; }; then pass "$2 gives a visitor nothing ($code)"; else fail "$2 gives a visitor something ($code, $(wc -c < "$body") bytes)"; fi
}
# dav METHOD DOMAIN ADMIN NAME [curl arguments]: the password is read from
# stdin into curl's config, which is not an argument.
dav() {
  local method="$1" domain="$2" admin="$3" name="$4" password
  shift 4
  IFS= read -r password
  printf 'user = "%s:%s"\n' "$admin" "$password" |
    curl -s --max-time 120 -K - -X "$method" -H "Host: $domain" "$@" "http://127.0.0.1/remote.php/dav/${DAV_ROOT:-files/$admin/}$name"
}

case "${1:-}" in
  start)
    dir="$2" port="$3"
    echo "# guest: $(cat /etc/almalinux-release), $(rpm -q openlitespeed), SELinux $(getenforce)"
    date '+%F %T' > "$SINCE"
    install -d -o root -g root -m 0755 /usr/local/lib/sifruno /usr/local/lib/sifruno/bin
    install -o root -g root -m 0755 "$BIN/sifruno-files" /usr/local/lib/sifruno/bin/sifruno-files
    restorecon /usr/local/lib/sifruno/bin/sifruno-files 2>/dev/null
    systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null
    systemctl reset-failed sifruno-broker-proof 2>/dev/null
    pkill -x sifruno
    ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
    systemd-run --quiet --unit sifruno-broker-proof --collect \
      "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "${ols_user:-nobody}"
    for _ in $(seq 1 120); do [ -S "$SOCKET" ] && break; sleep 1; done
    [ -S "$SOCKET" ] || { fail "the broker runs"; done_checks; }
    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno
    restorecon -R "$dir" 2>/dev/null
    runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$port --sites-listen '' --state ./state --ui ./dist \
      --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf >> panel.log 2>&1 &"
    for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 2; done
    if curl -fs -o /dev/null "http://127.0.0.1:$port/"; then pass "the broker and the panel run"; else tail -5 panel.log; fail "the panel answers"; fi
    done_checks
    ;;
  sample) # twice a second: ten times took one of the emulated VM's two CPUs
    nohup sh -c 'while :; do cat /proc/[0-9]*/cmdline 2>/dev/null | tr "\0" " "; echo; sleep 0.5; done' > "$2/cmdlines" 2>/dev/null < /dev/null &
    echo $! > "$2/sampler.pid"
    ;;
  stop-sample) kill "$(cat "$2/sampler.pid")" 2>/dev/null; true ;;
  user) ctl "$3" "$4" list --json | python3 -I -c 'import json,sys; print(next((s["username"] for s in json.load(sys.stdin)["sites"] if s["domain"]==sys.argv[1]), ""))' "$2" ;;
  visit)
    kind="$2" domain="$3" user="$4" web="/home/$4/public_html"
    if [ ! -d "$web" ]; then fail "the website $domain has files"; done_checks; fi
    case "$kind" in
      joomla)
        answers "$domain" / 200
        answers "$domain" /administrator/ 200 'Joomla'
        answers "$domain" /installation/index.php 404
        answers "$domain" /installation/ '403 404'
        silent "$domain" /configuration.php
        answers "$domain" /.htaccess '403 404'
        # A hidden file is closed by whatever way it is asked for, also
        # through the one hidden folder that is open.
        runuser -u "$user" -- sh -c "echo secret > $web/.npmrc"
        for path in /.npmrc /.well-known/../.npmrc /.well-known/%2e%2e/.npmrc /.well-known/x/../../.npmrc //.well-known/../.npmrc; do answers "$domain" "$path" 403; done
        rm -f -- "$web/.npmrc"
        if [ "$(stat -c %a "$web/configuration.php")" = 600 ]; then pass "configuration.php is 0600"; else fail "configuration.php is 0600"; fi
        ;;
      nextcloud)
        answers "$domain" /status.php 200 '"installed":true'
        answers "$domain" /index.php/login 200
        for path in /config/config.php /config/config.sample.php; do silent "$domain" "$path"; done
        for path in /config/.htaccess /.htaccess /.user.ini /data/.ncdata /nextcloud-data/ /nextcloud-data/.ncdata /data/nextcloud.log; do answers "$domain" "$path" '403 404'; done
        silent "$domain" /data/
        # A person's file may have any name; a file of the website may not,
        # by whatever way it is asked for.
        runuser -u "$user" -- sh -c "echo secret > $web/proof-dump.sql"
        for path in /proof-dump.sql /remote.php/../proof-dump.sql /remote.php/%2e%2e/proof-dump.sql /public.php/x/../../proof-dump.sql; do answers "$domain" "$path" 403; done
        rm -f -- "$web/proof-dump.sql"
        if [ -d "/home/$user/nextcloud-data" ] && [ ! -e "$web/nextcloud-data" ]; then pass "the data folder is outside public_html"; else fail "the data folder is outside public_html"; fi
        crontab -u "$user" -l 2>/dev/null | grep -qF "public_html/cron.php" && pass "the background job is scheduled" || fail "the background job is scheduled"
        ;;
      wordpress) answers "$domain" /wp-login.php 200 'loginform' ;;
    esac
    if [ -e "/home/$user/.sifruno-app" ]; then fail "the work folder is gone"; else pass "the work folder is gone"; fi
    done_checks
    ;;
  signin)
    kind="$2" domain="$3" admin="$4"
    if [ "$kind" = joomla ]; then
      python3 -I -c '
import http.cookiejar, re, socket, sys, urllib.parse, urllib.request
domain, admin = sys.argv[1], sys.argv[2]
resolve = socket.getaddrinfo
socket.getaddrinfo = lambda host, *rest, **more: resolve("127.0.0.1" if host == domain else host, *rest, **more)
password = sys.stdin.readline().rstrip("\n")
browser = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
def page(path, form=None):
    data = None if form is None else urllib.parse.urlencode(form).encode()
    return browser.open(urllib.request.Request("http://" + domain + path, data), timeout=120).read().decode("utf-8", "replace")
first = page("/administrator/index.php")
token = re.search(r"\"csrf\.token\":\"([0-9a-f]{32})\"", first) or re.search(r"name=\"([0-9a-f]{32})\" value=\"1\"", first)
back = re.search(r"name=\"return\" value=\"([^\"]*)\"", first)
after = page("/administrator/index.php", {"username": admin, "passwd": password, "option": "com_login", "task": "login", "return": back.group(1) if back else "", token.group(1): "1"})
sys.exit(0 if "task=logout" in after else 1)' "$domain" "$admin"
    else
      IFS= read -r password
      printf 'user = "%s:%s"\n' "$admin" "$password" |
        curl -s --max-time 120 -K - -H "Host: $domain" -H 'OCS-APIRequest: true' "http://127.0.0.1/ocs/v1.php/cloud/users/$admin?format=json" | grep -q '"groups":\[[^]]*"admin"'
    fi
    if [ $? = 0 ]; then pass "the admin signs in to $kind"; else fail "the admin signs in to $kind"; fi
    done_checks
    ;;
  put)
    printf '%s' "$5" > "$body"
    code="$(dav PUT "$2" "$3" "$4" -o /dev/null -w '%{http_code}' --data-binary "@$body")"
    if [[ "$code" == 201 || "$code" == 204 ]]; then pass "a file goes up to Nextcloud ($code)"; else fail "a file goes up to Nextcloud ($code)"; fi
    done_checks
    ;;
  chunked)
    IFS= read -r password
    # The parts go to a folder of their own; moving its ".file" joins them.
    parts="uploads/$3/sifruno-proof-$RANDOM" to="Destination: http://$2/remote.php/dav/files/$3/$4"
    part() { printf '%s\n' "$password" | DAV_ROOT="$parts" dav "$1" "$domain" "$admin" "$2" -o /dev/null -w '%{http_code} ' -H "$to" "${@:3}"; }
    domain="$2" admin="$3"
    code="$(part MKCOL ""; part PUT /00001 --data-binary 'part one, '; part PUT /00002 --data-binary 'part two'; part MOVE /.file)"
    got="$(printf '%s\n' "$password" | dav GET "$2" "$3" "$4" -f)"
    if [ "$got" = 'part one, part two' ]; then pass "a file sent in parts is whole ($code)"; else fail "a file sent in parts is whole ($code)"; fi
    done_checks
    ;;
  get)
    got="$(dav GET "$2" "$3" "$4" -f)"
    if [ "$got" = "$5" ]; then pass "the file comes down as it went up"; else fail "the file comes down as it went up"; fi
    done_checks
    ;;
  del)
    code="$(dav DELETE "$2" "$3" "$4" -o /dev/null -w '%{http_code}')"
    if [ "$code" = 204 ]; then pass "the file is deleted"; else fail "the file is deleted ($code)"; fi
    done_checks
    ;;
  storage)
    dir="$2" port="$3" jar="$(mktemp)" csrf="$(mktemp)"
    api() { curl -s --max-time 200 -b "$jar" -H "Origin: http://127.0.0.1:$port" -H "@$csrf" -H 'Content-Type: application/json' "$@"; }
    printf '{"access_key":"%s"}' "$(cat "$dir/state/operator/access.key")" |
      curl -s -c "$jar" -H "Origin: http://127.0.0.1:$port" -H 'Content-Type: application/json' --data-binary @- "http://127.0.0.1:$port/api/v1/session/login" |
      python3 -I -c 'import json,sys; print("X-CSRF-Token: " + json.load(sys.stdin)["csrf_token"])' > "$csrf"
    id "$STORE_USER" >/dev/null 2>&1 || useradd --home-dir "$STORE_HOME" --create-home --shell /sbin/nologin "$STORE_USER"
    chmod 0700 "$STORE_HOME"
    key="$(api "http://127.0.0.1:$port/api/v1/websites/backup-storage" | python3 -I -c 'import json,sys; v=json.load(sys.stdin); print(v["public_key"] if v["ready"] else "")')"
    file="/etc/sifruno/ssh/authorized_keys/$STORE_USER"
    printf 'restrict %s\n' "$key" > "$file"
    chown "root:$STORE_USER" "$file"
    chmod 0640 "$file"
    restorecon "$file" 2>/dev/null
    saved="$(python3 -I -c 'import json,sys; print(json.dumps({"host":"127.0.0.1","port":22,"user":sys.argv[1],"path":sys.argv[2],"known_hosts":sys.argv[3]}))' \
      "$STORE_USER" "$STORE_HOME/restic-apps-$(basename "$dir")" "$(ssh-keyscan -t ed25519 -p 22 127.0.0.1 2>/dev/null)" |
      api --data-binary @- "http://127.0.0.1:$port/api/v1/websites/backup-storage" | python3 -I -c 'import json,sys; print(json.load(sys.stdin).get("configured", False))')"
    rm -f -- "$jar" "$csrf"
    if [ "$saved" = True ]; then pass "the backup storage is set up (where the VM has no restic, run proof.sh backups first)"; else fail "the backup storage is set up (where the VM has no restic, run proof.sh backups first)"; fi
    done_checks
    ;;
  roundtrip)
    ctl "$3" "$4" backup --domain "$2" --wait >&2 || exit 1
    ctl "$3" "$4" backups --domain "$2" | sed -n 's/.* \([0-9a-f]\{64\}\)$/\1/p' | head -1
    ;;
  restore)
    if ctl "$4" "$5" restore --domain "$2" --backup "$3" --what both --confirm "$2" --wait; then pass "the website is restored"; else fail "the website is restored"; fi
    done_checks
    ;;
  badsum)
    if [ "$2" = on ]; then
      [ -e /usr/bin/curl.sifruno-proof ] || cp -p /usr/bin/curl /usr/bin/curl.sifruno-proof
      cat > /usr/bin/curl.wrapper <<'SH'
#!/bin/sh
/usr/bin/curl.sifruno-proof "$@" || exit $?
prev=
for a in "$@"; do
  [ "$prev" = --output ] && printf x >> "$a"
  prev="$a"
done
SH
      chmod 0755 /usr/bin/curl.wrapper
      mv -f /usr/bin/curl.wrapper /usr/bin/curl
    elif [ -e /usr/bin/curl.sifruno-proof ]; then
      mv -f /usr/bin/curl.sifruno-proof /usr/bin/curl
    fi
    restorecon /usr/bin/curl 2>/dev/null
    true
    ;;
  delete)
    if ctl "$3" "$4" delete --domain "$2" --confirm "$2"; then pass "$2 is deleted"; else fail "$2 is deleted"; fi
    done_checks
    ;;
  gone)
    user="$2"
    [ -n "$user" ] || { fail "there was an account to look for"; done_checks; }
    [ ! -e "/home/$user" ] && pass "/home/$user is gone, its app and data with it" || fail "/home/$user is gone"
    getent passwd "$user" >/dev/null && fail "the Linux user $user is gone" || pass "the Linux user $user is gone"
    [ ! -e "/var/spool/cron/$user" ] && pass "its scheduled jobs are gone" || fail "its scheduled jobs are gone"
    left="$(mysql --defaults-extra-file=/var/lib/sifpanel/db-admin.cnf -N -e "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = '${user}_wp'")"
    [ "$left" = 0 ] && pass "its database is gone" || fail "its database is gone"
    done_checks
    ;;
  leaks)
    dir="$2" words="$(mktemp)"
    cat > "$words"
    [ "$(grep -c . "$words")" -ge 3 ] || fail "there are passwords to look for"
    grep -q 'joomla.php install' "$dir/cmdlines" && grep -q 'occ maintenance:install' "$dir/cmdlines" &&
      pass "the sample saw both installers run" || fail "the sample saw both installers run"
    journalctl --since "$(cat "$SINCE")" --no-pager > "$dir/journal.txt"
    [ -s "$dir/journal.txt" ] || fail "the journal can be read"
    for place in "$dir/cmdlines" "$dir/journal.txt" "$dir/panel.log" "$dir/state" "$STATE" "$LSWS/logs" /home; do
      grep -rqFf "$words" -- "$place"
      if [ $? = 1 ]; then pass "no password in $place"; else fail "no password in $place"; fi
    done
    rm -f -- "$words"
    done_checks
    ;;
  finish)
    "$0" badsum off
    [ ! -f "$2/sampler.pid" ] || kill "$(cat "$2/sampler.pid")" 2>/dev/null
    pkill -x sifruno
    systemctl stop sifruno-broker-proof 2>/dev/null
    rm -rf -- "$2" "$SINCE" "$STORE_HOME"/restic-apps-*
    ;;
  *)
    echo "usage: apps.guest.sh start|sample|stop-sample|user|visit|signin|put|get|del|storage|roundtrip|restore|badsum|delete|gone|leaks|finish ..." >&2
    exit 2
    ;;
esac
