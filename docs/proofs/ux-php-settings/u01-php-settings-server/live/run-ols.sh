#!/usr/bin/env bash
# Live proof for u01-php-settings-server: a site's PHP settings, merged from a
# move and the website's page, as OpenLiteSpeed 1.9.5 + LSPHP 8.3 run them.
#
# The vhost and server fragment come from the code's own renderer
# (zz_php_settings_live_test.go through go test -overlay, already run: out/
# rendered/). This script runs them in a scratch server root, never in
# /usr/local/lsws: the binary is copied into the scratch root, which is its
# own $SERVER_ROOT, with its own httpd_config.conf, logs, pid file and
# sockets. Only environment lines are mapped (paths into the scratch root,
# the account's user to nobody, port 80 to 127.0.0.1:$PORT); the diff is
# printed and the phpIniOverride block is checked byte for byte.
#
# The scratch root is a mktemp folder under /tmp, not the evidence folder:
# the evidence folder is under a mode-700 scratch folder, which the server's
# user (nobody) and the site's lsphp cannot enter. Everything it holds that
# matters is copied into the evidence folder before it is removed.
#
# Stops only the server it started, by the PID in its own pid file, and any
# lsphp left after that (none was running before the start).
set -uo pipefail
umask 022
EV="${EV:?set EV to the evidence folder}"
L=$EV/live
OUT=$L/out
LSWS=/usr/local/lsws
PORT=18447
HOST=fixture.test
wait_s() { node -e "setTimeout(()=>{},$1)"; }

SITE=$(python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))["site"])' "$OUT/render-summary.json")
USERNAME=$(python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))["username"])' "$OUT/render-summary.json")
[ -n "$SITE" ] && [ -n "$USERNAME" ] || { echo "no render summary" >&2; exit 1; }

if pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null; then echo "an OpenLiteSpeed process is running" >&2; exit 1; fi
if pgrep -x lsphp >/dev/null; then echo "an lsphp process is running" >&2; exit 1; fi
if ss -ltn | grep -E "[:.]$PORT " >/dev/null; then echo "port $PORT is in use" >&2; exit 1; fi

R=$(mktemp -d /tmp/u01php-XXXXXX); chmod 755 "$R"
MARK=$R/.started; touch "$MARK"
STARTED=""; PID=""
# Checksums of /usr/local/lsws/conf before the run, leaving out cert/ and the
# htpasswd/htgroup files (not read).
(cd $LSWS/conf && find . -path ./cert -prune -o -type f ! -name 'htpasswd*' ! -name 'htgroup*' -print0 | sort -z | xargs -0 sha256sum) > "$OUT/lsws-conf-before.sha256"

teardown() {
  echo; echo "### Teardown"
  if [ -n "$PID" ]; then
    kill -TERM "$PID" 2>/dev/null && echo "sent TERM to the scratch server, pid $PID"
    for i in $(seq 1 15); do kill -0 "$PID" 2>/dev/null || break; wait_s 1000; done
    kill -0 "$PID" 2>/dev/null && { kill -KILL "$PID"; echo "pid $PID did not stop; sent KILL"; }
  fi
  wait_s 1000
  for p in $(pgrep -f "$R" ; pgrep -x lsphp); do
    [ "$p" = "$$" ] && continue
    echo "left over, started by this run: $(ps -o pid=,user=,args= -p "$p")"; kill -TERM "$p" 2>/dev/null
  done
  wait_s 1000
  for p in $(pgrep -f "$R"; pgrep -x lsphp); do [ "$p" = "$$" ] || kill -KILL "$p" 2>/dev/null; done
  pgrep -af 'openlitespeed|lshttpd|litespeed|lscgid|lsphp' | grep -v -e run-ols.sh -e pgrep || echo "no OpenLiteSpeed or lsphp process left"
  mkdir -p "$OUT/scratch-root"
  cp -a "$R/conf" "$R/logs" "$OUT/scratch-root/" 2>/dev/null
  cp -a "$R/run/start.out" "$OUT/scratch-root/" 2>/dev/null
  cp -a "$R/home" "$OUT/scratch-root/" 2>/dev/null
  echo "files under /usr/local/lsws changed during the run (names only, from find -newer):"
  find $LSWS -newer "$MARK" -print 2>/dev/null | grep -v -e '/cert/' | sed 's/^/  /' | head -40
  (cd $LSWS/conf && find . -path ./cert -prune -o -type f ! -name 'htpasswd*' ! -name 'htgroup*' -print0 | sort -z | xargs -0 sha256sum) > "$OUT/lsws-conf-after.sha256"
  if cmp -s "$OUT/lsws-conf-before.sha256" "$OUT/lsws-conf-after.sha256"; then
    echo "/usr/local/lsws/conf: every file's sha256 is the same as before the run ($(wc -l < "$OUT/lsws-conf-after.sha256") files; cert/ and htpasswd/htgroup not read)"
  else
    echo "/usr/local/lsws/conf CHANGED:"; diff "$OUT/lsws-conf-before.sha256" "$OUT/lsws-conf-after.sha256"
  fi
  case $R in /tmp/u01php-??????) rm -rf "$R" && echo "removed the scratch root $R";; esac
}
trap teardown EXIT

echo "### Machine"
date -u +%FT%TZ; ( . /etc/os-release; echo "$PRETTY_NAME" ); $LSWS/bin/openlitespeed -v 2>&1 | head -1
$LSWS/lsphp83/bin/php -v 2>&1 | head -1
echo "worktree HEAD: $(git -C "${WT:?set WT to the worktree}" rev-parse --short HEAD)"
echo "scratch root: $R   port: 127.0.0.1:$PORT   site: $SITE"

mkdir -p "$R/bin" "$R/conf/vhosts/sifruno-$SITE" "$R/logs/sifruno/$SITE" "$R/tmp" "$R/run/swap" "$R/modules" \
  "$R/var-lib-sifruno-lscache/sifruno-$SITE" "$R/var-lib-sifruno-acme" "$R/var-lib-sifruno-suspended"
cp -p $LSWS/bin/openlitespeed "$R/bin/openlitespeed"
cp $LSWS/conf/mime.properties "$R/conf/mime.properties"
# OpenLiteSpeed's own directory-listing assets, which every vhost checks.
mkdir -p "$R/share" && cp -a $LSWS/share/autoindex "$R/share/autoindex"
# The lsapi sockets: the server's workers run as nobody and bind them, as
# they do in /tmp/lshttpd on a host.
mkdir -p "$R/sock" && chown nobody:nogroup "$R/sock"

map() {
  sed -e "s#/usr/local/lsws/conf/#$R/conf/#g" \
      -e "s#/usr/local/lsws/logs/#$R/logs/#g" \
      -e "s#/var/lib/sifruno-#$R/var-lib-sifruno-#g" \
      -e "s#/home/#$R/home/#g" \
      -e "s#uds://tmp/lshttpd/#uds:/$R/sock/#g" \
      -e "s#^\(  address  *\)\*:80\$#\1127.0.0.1:$PORT#" \
      -e "s#^\(  \(user\|group\|extUser\|extGroup\)  *\)$USERNAME\$#\1NOBODY_\2#" \
      -e "s#NOBODY_user\$#nobody#; s#NOBODY_extUser\$#nobody#; s#NOBODY_group\$#nogroup#; s#NOBODY_extGroup\$#nogroup#" "$1"
}
map "$OUT/rendered/conf/sifruno.conf" > "$R/conf/sifruno.conf"
map "$OUT/rendered/conf/vhosts/sifruno-$SITE/vhconf.conf" > "$R/conf/vhosts/sifruno-$SITE/vhconf.conf"
echo; echo "### What was mapped from the render (diff rendered -> run; only environment lines)"
diff -u "$OUT/rendered/conf/sifruno.conf" "$R/conf/sifruno.conf" | sed "s#$R#\$R#g" | tail -n +3
diff -u "$OUT/rendered/conf/vhosts/sifruno-$SITE/vhconf.conf" "$R/conf/vhosts/sifruno-$SITE/vhconf.conf" | sed "s#$R#\$R#g" | tail -n +3
block() { sed -n '/^phpIniOverride/,/^}/p' "$1"; }
if [ "$(block "$OUT/rendered/conf/vhosts/sifruno-$SITE/vhconf.conf")" = "$(block "$R/conf/vhosts/sifruno-$SITE/vhconf.conf")" ]; then BLOCKSAME=1; else BLOCKSAME=0; fi
echo; echo "### phpIniOverride as rendered and as run"
block "$R/conf/vhosts/sifruno-$SITE/vhconf.conf"

cat > "$R/conf/httpd_config.conf" <<EOF
# Scratch server for the u01 PHP settings proof. Not /usr/local/lsws.
serverName                u01php
user                      nobody
group                     nogroup
priority                  0
autoRestart               0
enableChroot              0
inMemBufSize              60M
swappingDir               $R/run/swap
mime                      conf/mime.properties
showVersionNumber         0
adminEmails               root@localhost
indexFiles                index.html, index.php
disableWebAdmin           1

errorlog logs/error.log {
  logLevel                INFO
  debugLevel              0
  rollingSize             10M
  enableStderrLog         1
}

accessLog logs/access.log {
  rollingSize             10M
  keepDays                1
  compressArchive         0
}

tuning {
  quicEnable              0
  maxReqBodySize          2047M
}

CGIRLimit {
  maxCGIInstances         20
  minUID                  11
  minGID                  10
  priority                0
  CPUSoftLimit            10
  CPUHardLimit            50
  memSoftLimit            2047M
  memHardLimit            2047M
  procSoftLimit           400
  procHardLimit           450
}

accessControl {
  allow                   ALL
  deny
}

module cache {
  ls_enabled              1
}

include $R/conf/sifruno.conf
EOF

H=$R/home/$USERNAME; D=$H/public_html
mkdir -p "$D"
cp "$L/x.php" "$D/x.php"
cat > "$D/.htaccess" <<'EOF'
# Lines a tenant might add: OpenLiteSpeed reads only rewrite rules here.
php_value max_input_vars 9999
php_value upload_max_filesize 9M
php_value post_max_size 9M
php_value max_input_time 9
php_admin_value memory_limit 1G
php_value max_execution_time 9
EOF
cat > "$D/.user.ini" <<'EOF'
; A tenant's .user.ini: LSPHP reads one only when LSPHP_ENABLE_USER_INI is on.
max_input_vars = 8888
upload_max_filesize = 7M
post_max_size = 7M
max_input_time = 7
memory_limit = 1500M
max_execution_time = 7
EOF
chown -R nobody:nogroup "$H"; chmod -R u=rwX,go=rX "$H"
echo; echo "### The site's folder: .htaccess and .user.ini"
for f in .htaccess .user.ini; do echo "--- $f"; cat "$D/$f"; done

echo; echo "### CLI baseline: LSPHP 8.3's own php.ini, no vhost (php CLI; not the web values)"
$LSWS/lsphp83/bin/php -r 'foreach (["memory_limit","upload_max_filesize","post_max_size","max_execution_time","max_input_time","max_input_vars"] as $n) echo "$n=", ini_get($n), "\n";'

echo; echo "### openlitespeed -t (config test of the scratch root)"
(cd "$R/bin" && LSWS_HOME=$R OLS_PID_FILE=$R/run/lshttpd.pid timeout 60 ./openlitespeed -t </dev/null >"$R/run/configtest.out" 2>&1); TCODE=$?
sed "s#$R#\$R#g" "$R/run/configtest.out" | grep -E '\[(ERROR|WARN)\]|parsing file' | head -30
echo "(exit $TCODE)"
cp "$R/run/configtest.out" "$OUT/configtest.out"
if pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null; then echo "the config test left a server running; stopping it" >&2; for p in $(pgrep -x 'openlitespeed|lshttpd|litespeed'); do kill -TERM "$p"; done; exit 1; fi
if grep -q "/usr/local/lsws/conf/httpd_config.conf" "$R/run/configtest.out"; then echo "the config test read /usr/local/lsws's config, not the scratch root's; not starting" >&2; exit 1; fi
VHWARN=$(grep -E '\[(ERROR|WARN)\]' "$R/run/configtest.out" | grep -c "sifruno-$SITE")

echo; echo "### Start (scratch root, pid file in the scratch root)"
(cd "$R/bin" && LSWS_HOME=$R OLS_PID_FILE=$R/run/lshttpd.pid ./openlitespeed </dev/null >"$R/run/start.out" 2>&1); SCODE=$?
for i in $(seq 1 20); do [ -s "$R/run/lshttpd.pid" ] && break; wait_s 500; done
PID=$(cat "$R/run/lshttpd.pid" 2>/dev/null); STARTED=1
echo "start exit $SCODE, server pid ${PID:-none}"
[ -n "$PID" ] || { echo "the server did not start" >&2; sed "s#$R#\$R#g" "$R/run/start.out" | tail -20; exit 1; }
ps -o pid=,user=,args= -p "$PID"
grep -m3 -E 'parsing file' "$R/logs/error.log" | sed "s#$R#\$R#g"
for i in $(seq 1 30); do curl --noproxy "*" -s -o /dev/null --max-time 2 -H "Host: $HOST" "http://127.0.0.1:$PORT/x.php" && break; wait_s 1000; done

echo; echo "### Pages"
curl --noproxy "*" -s --max-time 30 -D "$OUT/page.headers" -H "Host: $HOST" "http://127.0.0.1:$PORT/x.php" > "$OUT/page.json"
head -1 "$OUT/page.headers"; cat "$OUT/page.json"
for f in .user.ini .htaccess; do
  code=$(curl --noproxy "*" -s -o /dev/null -w '%{http_code}' --max-time 10 -H "Host: $HOST" "http://127.0.0.1:$PORT/$f")
  echo "GET /$f -> $code"; echo "$code" > "$OUT/get$f.code"
done
echo; echo "### lsphp as it runs"
ps -o pid=,user=,args= -C lsphp | head -5
for p in $(pgrep -x lsphp | head -1); do tr '\0' '\n' < /proc/$p/environ | grep -E '^(PHP_LSAPI_CHILDREN|LSAPI_AVOID_FORK|LSPHP_ENABLE_USER_INI)=' | sed 's/^/  env /'; done

echo; echo "### Name by name: live ini_get against the code's InEffect()"
python3 -I - "$OUT" "$VHWARN" "$BLOCKSAME" <<'PY'
import json, os, sys
out, vhwarn, blocksame = sys.argv[1], int(sys.argv[2]), sys.argv[3] == "1"
summary = json.load(open(os.path.join(out, "render-summary.json")))
try:
    page = json.load(open(os.path.join(out, "page.json")))
except ValueError:
    print("  FAIL  the page did not answer JSON (see page.headers and page.json)")
    open(os.path.join(out, "totals"), "w").write("0 1\n")
    sys.exit(0)
want = {s["name"]: s for s in summary["in_effect"]}
passed = failed = 0
def check(ok, text):
    global passed, failed
    print(f"  {'PASS' if ok else 'FAIL'}  {text}")
    passed += bool(ok); failed += not ok
def truth(v): return str(v).strip().lower() in ("1", "on", "true", "yes")
check(blocksame, "phpIniOverride run byte for byte as rendered")
check(vhwarn == 0, f"openlitespeed -t: no [ERROR] or [WARN] for the site's vhost ({vhwarn})")
check(page.get("sapi") == "litespeed", f"PHP ran in LSPHP (sapi {page.get('sapi')!r}, user {page.get('user')!r})")
check(page.get("user_ini_read") is False, f"no .user.ini was read (php_ini_scanned/user ini: {page.get('user_ini_note')!r})")
for name in ["memory_limit", "upload_max_filesize", "post_max_size", "max_execution_time", "max_input_time", "max_input_vars"]:
    got, w = page["ini"].get(name), want[name]
    check(got == w["value"], f"{name:20} live {got!r:8} code {w['value']!r:8} source {w['source']}{', locked' if w['locked'] else ''}")
w = want["display_errors"]
check(truth(page["ini"].get("display_errors")) == truth(w["value"]), f"{'display_errors':20} live {page['ini'].get('display_errors')!r:8} code {w['value']!r} (moved flag)")
check(page["ini"]["memory_limit"] == summary["memory_limit_max"], f"memory_limit is the account's memory ({summary['memory_limit_max']}), not the move's {[m['value'] for m in summary['moved'] if m['name']=='memory_limit']}")
check(page["ini_set"].get("memory_limit") == "refused", f"ini_set(memory_limit) {page['ini_set'].get('memory_limit')}: php_admin_value locks it")
check(page["ini_set"].get("max_execution_time") == "refused", f"ini_set(max_execution_time) {page['ini_set'].get('max_execution_time')}: the move's lock stayed over the panel's value")
check(page["ini_set"].get("display_errors") == "changed", f"ini_set(display_errors) {page['ini_set'].get('display_errors')}: php_flag, not locked")
for f in (".user.ini", ".htaccess"):
    code = open(os.path.join(out, "get" + f + ".code")).read().strip()
    check(code == "403", f"GET /{f} answers {code}")
open(os.path.join(out, "totals"), "w").write(f"{passed} {failed}\n")
PY
read -r PASS FAIL < "$OUT/totals"
echo; echo "### The site's error log and the server's warnings"
tail -20 "$R/logs/sifruno/$SITE/error.log" 2>/dev/null | sed "s#$R#\$R#g"
grep -E '\[(ERROR|WARN)\]' "$R/logs/error.log" | sed "s#$R#\$R#g" | tail -20
echo; echo "$PASS passed, $FAIL failed"
