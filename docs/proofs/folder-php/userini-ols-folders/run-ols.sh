#!/usr/bin/env bash
# Live proof, part 2, of batch folder-php u04: OpenLiteSpeed contexts that
# only set PHP, in CyberPanel's shape, with LSPHP reading .user.ini files
# (LSPHP_ENABLE_USER_INI=on), on the OpenLiteSpeed 1.9.5 + LSPHP 8.3 in
# this container, against what the move's reader (this worktree) says each
# folder carries: ParseOLS for the contexts, the scan and UserINIFolderPHP
# for the .user.ini files, LayFolderPHP for the two together.
#
# The virtual host listens on 127.0.0.1:18095 only; the stock Default
# listener is bound to 127.0.0.1:8088 and the web admin turned off for the
# run, as u01's run.sh does. The server's conf folder is backed up first
# (leaving out cert/ and the htpasswd and htgroup files, never read) and put
# back exactly afterwards. Runs only while no OpenLiteSpeed process is
# running, and stops only the one it started.
#
# Usage: run-ols.sh WORKTREE
set -uo pipefail
WT=$1
HERE=$(cd "$(dirname "$0")" && pwd)
LSWS=/usr/local/lsws
CONF=$LSWS/conf/httpd_config.conf
U=u04olsp
H=/home/u04olsp
V=u04proof
PORT=18095
if pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null; then echo "an OpenLiteSpeed process is running" >&2; exit 1; fi
if ss -ltn | grep -E "127.0.0.1:$PORT |:8088 |:7080 " >/dev/null; then echo "a port the run needs is in use" >&2; exit 1; fi
if id "$U" >/dev/null 2>&1 || [ -e "$H" ] || [ -e "$LSWS/conf/vhosts/$V" ]; then echo "$U, $H or the vhost folder exists" >&2; exit 1; fi
W=$(mktemp -d /tmp/u04ols-XXXX); chmod 755 "$W"
SKIP=(--exclude=./cert --exclude=htpasswd --exclude=htgroup)
mkdir -p "$W/backup/conf"; tar -C $LSWS/conf "${SKIP[@]}" -cf - . | tar -C "$W/backup/conf" -xpf -
STARTED=""
teardown() {
  echo; echo "### Teardown"
  if [ -n "$STARTED" ]; then
    $LSWS/bin/lswsctrl stop >/dev/null 2>&1
    for i in $(seq 1 15); do pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null || break; sleep 1; done
  fi
  pkill -u "$U" 2>/dev/null; sleep 1; pkill -9 -u "$U" 2>/dev/null
  rm -f "$WT/internal/sitesource/zz_ols_proof_test.go"
  (cd "$W/backup/conf" && find . -type f -print0) | while IFS= read -r -d '' f; do
    cmp -s "$W/backup/conf/$f" "$LSWS/conf/$f" || { cp -p "$W/backup/conf/$f" "$LSWS/conf/$f" && echo "restored conf/${f#./}"; }
  done
  (cd $LSWS/conf && find . -path ./cert -prune -o -type f ! -name htpasswd ! -name htgroup -print0) | while IFS= read -r -d '' f; do
    [ -e "$W/backup/conf/$f" ] || { rm -f "$LSWS/conf/$f" && echo "removed added conf/${f#./}"; }
  done
  rmdir /usr/local/lsws/conf/vhosts/u04proof 2>/dev/null && echo "removed added conf/vhosts/u04proof/"
  diff -rq -x cert -x htpasswd -x htgroup "$W/backup/conf" $LSWS/conf && echo "server conf folder identical to before the test (cert/ and htpasswd files not read)"
  rm -f /tmp/lshttpd/u04olsp.sock*
  userdel "$U" 2>/dev/null && echo "user $U removed"
  rm -rf /home/u04olsp && echo "removed /home/u04olsp"
  case $W in /tmp/u04ols-????) rm -rf "$W" && echo "removed temp dir";; esac
  pgrep -af 'litespeed|lshttpd|lsphp' || echo "no OpenLiteSpeed or lsphp process left"
}
trap teardown EXIT

echo "### Machine"
date -u +%FT%TZ; ( . /etc/os-release; echo "$PRETTY_NAME" ); $LSWS/bin/openlitespeed -v 2>&1 | head -1
$LSWS/lsphp83/bin/lsphp -v 2>&1 | head -1
echo "worktree: $(git -C "$WT" rev-parse --short HEAD) with its uncommitted changes"

useradd -M -d "$H" -s /usr/sbin/nologin "$U"
D=$H/public_html
for d in "" other blog blog/deeper blog/wp-admin; do mkdir -p "$D/$d"; cp "$HERE/x.php" "$D/$d/x.php"; done
mkdir -p "$H/logs"
printf '; the site root'"'"'s .user.ini\nmax_input_vars = 1800\ndefault_socket_timeout = 50\nmax_execution_time = 50\n' > "$D/.user.ini"
printf '; /other/\nmax_input_vars = 2500\n' > "$D/other/.user.ini"
printf '; /blog/wp-admin/\nmemory_limit = 900M\nsession.gc_maxlifetime = 6666\n' > "$D/blog/wp-admin/.user.ini"
chown -R "$U:$U" "$H"; chmod -R u=rwX,go=rX "$H"

mkdir -p "$LSWS/conf/vhosts/$V"
cat > "$LSWS/conf/vhosts/$V/vhconf.conf" <<EOF
docRoot                   \$VH_ROOT/public_html
vhDomain                  proof.example.com
adminEmails               admin@example.com
enableGzip                1

index  {
  useServer               0
  indexFiles              index.php, index.html
}

errorlog \$VH_ROOT/logs/\$VH_NAME.error_log {
  useServer               0
  logLevel                WARN
  rollingSize             10M
}

scripthandler  {
  add                     lsapi:$U php
}

extprocessor $U {
  type                    lsapi
  address                 UDS://tmp/lshttpd/$U.sock
  maxConns                2
  env                     LSAPI_CHILDREN=2
  env                     LSPHP_ENABLE_USER_INI=on
  initTimeout             60
  retryTimeout            0
  persistConn             1
  pcKeepAliveTimeout      1
  respBuffer              0
  autoStart               1
  path                    $LSWS/lsphp83/bin/lsphp
  extUser                 $U
  extGroup                $U
  memSoftLimit            2047M
  memHardLimit            2047M
  procSoftLimit           400
  procHardLimit           500
}

phpIniOverride  {
php_admin_value max_execution_time 77
php_value memory_limit 256M
php_flag display_errors Off
}

context /blog/ {
  allowBrowse             1
  phpIniOverride  {
php_value memory_limit 512M
php_admin_value upload_max_filesize 64M
php_value max_input_vars 3000
php_value max_execution_time 300
php_value default_socket_timeout 41
php_admin_value session.gc_maxlifetime 4444
  }
}

context /blog/wp-admin/ {
  location                \$DOC_ROOT/blog/wp-admin/
  allowBrowse             1

  rewrite  {

  }
  addDefaultCharset       off

  phpIniOverride  {
php_value memory_limit 768M
php_value upload_max_filesize 128M
php_value session.gc_maxlifetime 5555
php_flag display_errors On
  }
}
EOF
cat > "$W/include.conf" <<EOF
virtualhost $V {
  vhRoot                  $H/
  configFile              \$SERVER_ROOT/conf/vhosts/$V/vhconf.conf
  allowSymbolLink         1
  enableScript            1
  restrained              1
  setUIDMode              2
}

listener u04proof-http {
  address                 127.0.0.1:$PORT
  secure                  0
  map                     $V proof.example.com
}
EOF
echo; echo "### The virtual host as run (conf/vhosts/$V/vhconf.conf), from its phpIniOverride"
sed -n '/^phpIniOverride/,$p' "$LSWS/conf/vhosts/$V/vhconf.conf"
echo; echo "### The .user.ini files"
for f in .user.ini other/.user.ini blog/wp-admin/.user.ini; do echo "--- /$f"; cat "$D/$f"; done

echo; echo "### Reader (this worktree)"
FOLDERS="/ /other/ /blog/ /blog/deeper/ /blog/wp-admin/"
cp "$HERE/zz_ols_proof_test.go.txt" "$WT/internal/sitesource/zz_ols_proof_test.go"
(cd "$WT" && umask 022 && GOTOOLCHAIN=go1.27.1 PROOF_HTTPD="$W/include.conf" PROOF_VHCONF="$LSWS/conf/vhosts/$V/vhconf.conf" PROOF_FOLDERS="$FOLDERS" PROOF_OUT="$W/reader.json" go test ./internal/sitesource/ -run TestZZOLSFoldersForLiveProof -count=1 -v 2>&1 | grep -vE '^=== RUN')
rm -f "$WT/internal/sitesource/zz_ols_proof_test.go"
[ -s "$W/reader.json" ] || { echo "the reader wrote nothing" >&2; exit 1; }
grep -v '^\s*"\(file\|flag\)"' "$W/reader.json"

python3 -I - "$CONF" "$W/include.conf" <<'PY'
import re, sys
path, inc = sys.argv[1], sys.argv[2]
s = open(path).read()
s, n = re.subn(r'(?m)^(disableWebAdmin\s+)0', r'\g<1>1', s); assert n <= 1
s, n = re.subn(r'(listener Default\{\n\s*address\s+)\*:8088', r'\g<1>127.0.0.1:8088', s)
s += '\ninclude ' + inc + '\n'
open(path, 'w').write(s)
PY

echo; echo "### openlitespeed -t"
out=$($LSWS/bin/openlitespeed -t 2>&1); code=$?
echo "$out" | grep -E "\[(ERROR|WARN)\]" | sed "s#$W#\$W#g"
echo "(exit $code)"
VHWARN=$(echo "$out" | grep -E '\[(ERROR|WARN)\]' | grep -c "vhost:$V")

$LSWS/bin/lswsctrl start >/dev/null 2>&1; STARTED=1
for i in $(seq 1 20); do curl -s -o /dev/null --max-time 2 -H 'Host: proof.example.com' "http://127.0.0.1:$PORT/x.php" && break; sleep 1; done

echo; echo "### Pages"
for f in $FOLDERS; do
  curl -s --max-time 30 -H 'Host: proof.example.com' "http://127.0.0.1:$PORT${f}x.php" > "$W/page$(echo "$f" | tr / _).json"
  echo "--- $f"; cat "$W/page$(echo "$f" | tr / _).json"
done

echo; echo "### Name by name: the live ini_get against the reader"
python3 -I - "$W" "$VHWARN" $FOLDERS <<'PY'
import json, os, sys
W, vhwarn, folders = sys.argv[1], int(sys.argv[2]), sys.argv[3:]
reader = json.load(open(os.path.join(W, "reader.json")))
pages = {f: json.load(open(os.path.join(W, "page" + f.replace("/", "_") + ".json"))) for f in folders}
names = ["memory_limit", "max_execution_time", "display_errors", "upload_max_filesize", "max_input_vars", "default_socket_timeout", "session.gc_maxlifetime"]
def truth(v):
    return str(v).strip().lower() in ("1", "on", "true", "yes")
passed = failed = 0
def check(ok, text):
    global passed, failed
    print(f"  {'PASS' if ok else 'FAIL'}  {text}")
    passed += ok; failed += not ok
print("the virtual host")
check(vhwarn == 0, f"openlitespeed -t: no [ERROR] or [WARN] for vhost:u04proof ({vhwarn})")
for f in folders:
    live = pages[f]
    want = reader["expect"][f]
    print(f)
    check(live.get("sapi") == "litespeed", f"PHP ran in LSPHP ({live.get('sapi')})")
    for n in names:
        got = live["ini"].get(n)
        if n in want:
            w = want[n]
            ok = truth(got) == truth(w["value"]) if w["flag"] else got == w["value"]
            check(ok, f"{n:24} live {got!r:10} reader {w['value']!r} ({w['from']})")
        else:
            ok = n not in reader["expect"]["/"] and got == pages["/"]["ini"].get(n)
            check(ok, f"{n:24} live {got!r:10} reader: nothing sets it here, as at / ({pages['/']['ini'].get(n)!r})")
    check(live["ini_set"].get("max_execution_time") == "refused", f"ini_set(max_execution_time) {live['ini_set'].get('max_execution_time')}: the virtual host locks it")
open(os.path.join(W, "totals"), "w").write(f"{passed} {failed}\n")
PY
read -r PASS FAIL < "$W/totals"
echo; echo "### The site's error log"
tail -20 "$H/logs/$V.error_log" 2>/dev/null | sed "s#$W#\$W#g"
echo; echo "$PASS passed, $FAIL failed"
