#!/usr/bin/env bash
# Live proof for batch folder-php, u02 (the broker's PHP-folder check and
# the config test's one excused line), on the real OpenLiteSpeed 1.9.5 +
# LSPHP 8.3 in this container. The broker's own check (keepPresentPHPFolders)
# and its own judgement (olsTestPasses, through TestOLSOutputOnThisHost) run
# from the worktree; the vhost is olsweb's render plus the PHP folders'
# plain contexts in u01's form (zz_u02_proof_test.go.txt). The server runs
# privately on 127.0.0.1:18091 and its conf folder is put back exactly
# (cert/ and htpasswd/htgroup files are left out of the backup and the
# comparison, never read).
# Usage: run.sh WORKTREE
set -uo pipefail
WT=$1
HERE=$(cd "$(dirname "$0")" && pwd)
LSWS=/usr/local/lsws
CONF=$LSWS/conf/httpd_config.conf
U=olsu02
PORT=18091
NAME=u0123456789abcdef0123456789abcde
VH=sifruno-$NAME
OTHER=sifruno-u1111111111111111111111111111111
PROOF=$WT/internal/hostaccounts/zz_u02_proof_test.go
PASS=0; FAIL=0
check() { if eval "$2"; then echo "PASS  $1"; PASS=$((PASS+1)); else echo "FAIL  $1"; FAIL=$((FAIL+1)); fi; }
# Integrated run: other units run their own private Apache or nginx on other
# ports; only another OpenLiteSpeed would clash.
if pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null; then echo "an OpenLiteSpeed is running" >&2; exit 1; fi
if id "$U" >/dev/null 2>&1; then echo "user $U exists" >&2; exit 1; fi
if ss -ltn | grep -E ":($PORT|8088|7080)\b" > /dev/null; then echo "a port the run needs is in use" >&2; exit 1; fi
W=$(mktemp -d /tmp/olsu02-XXXX); chmod 755 "$W"
SKIP=(--exclude=./cert --exclude=htpasswd --exclude=htgroup)
mkdir -p "$W/backup/conf"; tar -C $LSWS/conf "${SKIP[@]}" -cf - . | tar -C "$W/backup/conf" -xpf -
teardown() {
  echo; echo "### Teardown"
  rm -f "$PROOF"
  if pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null; then
    $LSWS/bin/lswsctrl stop >/dev/null 2>&1
    for i in $(seq 1 15); do pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null || break; sleep 1; done
  fi
  pkill -u "$U" 2>/dev/null; sleep 1; pkill -9 -u "$U" 2>/dev/null
  (cd "$W/backup/conf" && find . -type f -print0) | while IFS= read -r -d '' f; do
    cmp -s "$W/backup/conf/$f" "$LSWS/conf/$f" || { cp -p "$W/backup/conf/$f" "$LSWS/conf/$f" && echo "restored conf/${f#./}"; }
  done
  (cd $LSWS/conf && find . -path ./cert -prune -o -type f ! -name htpasswd ! -name htgroup -print0) | while IFS= read -r -d '' f; do
    [ -e "$W/backup/conf/$f" ] || { rm -f "$LSWS/conf/$f" && echo "removed added conf/${f#./}"; }
  done
  diff -rq -x cert -x htpasswd -x htgroup "$W/backup/conf" $LSWS/conf && echo "server conf folder identical to before the test (cert/ and htpasswd files not read)"
  rm -f /tmp/lshttpd/$VH.sock*
  userdel "$U" 2>/dev/null && echo "user $U removed"
  getent group "$U" >/dev/null && groupdel "$U" && echo "group $U removed"
  case $W in /tmp/olsu02-????) rm -rf "$W" && echo "removed temp dir";; esac
  [ -e "$PROOF" ] || echo "proof helper not left in the worktree"
  pgrep -af 'litespeed|lshttpd|lsphp' || echo "no OpenLiteSpeed or lsphp process left"
  echo; echo "$PASS passed, $FAIL failed"
}
trap teardown EXIT
hide() { sed "s#$W#\$W#g"; }

echo "### Machine"
date -u +%FT%TZ; (. /etc/os-release; echo "$PRETTY_NAME"); $LSWS/bin/openlitespeed -v 2>&1 | head -1
$LSWS/lsphp83/bin/lsphp -v 2>&1 | head -1
echo "worktree: $(git -C "$WT" rev-parse --short HEAD) with its uncommitted changes"

# The account's tree: home and public_html of the account's, mode 0750, as
# the broker holds them. Their group is nogroup, the web server's group
# here, standing in for the ACL the broker gives the web server's user.
useradd -M -d "$W/homes/$U" -s /usr/sbin/nologin "$U"
H=$W/homes; D=$H/$U/public_html
mkdir -p "$H" "$D/blog/deeper" "$D/shop" "$D/tools"; chmod 755 "$H"
for d in "" blog blog/deeper shop tools; do cp "$HERE/x.php" "$D/$d/x.php"; done
chown -R "$U:$U" "$H/$U"; chmod -R u=rwX,go=rX "$H/$U"
chown "$U:nogroup" "$H/$U" "$D"; chmod 0750 "$H/$U" "$D"
mkdir -p "$W/var/sifruno-acme" "$W/var/sifruno-suspended" "$W/var/sifruno-lscache" "$W/logs/$NAME" "$W/conf"
cp "$HERE/zz_u02_proof_test.go.txt" "$PROOF"

render() { # $1: 1 writes every recorded folder (no check), 0 runs the broker's check
  (cd "$WT" && umask 022 && GOTOOLCHAIN=go1.27.1 PROOF_HOMES="$H" PROOF_USER="$U" PROOF_OUT="$W/vhconf.rendered" PROOF_ALL="$1" \
    go test ./internal/hostaccounts/ -run '^TestZZU02ProofRender$' -count=1 -v 2>&1 | grep -vE '^(=== RUN|PASS$|ok )' | hide)
  sed -e "s#/var/lib/sifruno-#$W/var/sifruno-#g" -e "s#$LSWS/logs/sifruno/#$W/logs/#g" -e "s#/home/$U/#$H/$U/#g" "$W/vhconf.rendered" > "$W/conf/vhconf.conf"
  echo "--- the PHP folder contexts as run:"; sed -n '/^context \/[a-z]/,/^}/p' "$W/conf/vhconf.conf"
}
olstest() { # $1: name of the saved output
  $LSWS/bin/openlitespeed -t > "$W/$1.txt" 2>&1; echo $? > "$W/$1.code"
  grep -E "\[(ERROR|WARN)\]" "$W/$1.txt" | hide; echo "(exit $(cat "$W/$1.code"))"
  hide < "$W/$1.txt" > "$HERE/$1.txt"; cp "$W/$1.code" "$HERE/$1.code"
}
judge() { # $1 saved output, $2 pass|fail, $3 PHP folders (VHOST=DOCROOT=PATH,...) or ""
  (cd "$WT" && umask 022 && GOTOOLCHAIN=go1.27.1 SIFRUNO_OLS_TEST_OUTPUT="$W/$1.txt" SIFRUNO_OLS_TEST_CODE="$(cat "$W/$1.code")" \
    SIFRUNO_OLS_TEST_CHANGED="$VH" SIFRUNO_OLS_TEST_PHP_FOLDERS="$3" SIFRUNO_OLS_TEST_WANT="$2" \
    go test ./internal/hostaccounts/ -run '^TestOLSOutputOnThisHost$' -count=1 -v > "$W/judge.out" 2>&1)
  grep -- '--- PASS: TestOLSOutputOnThisHost' "$W/judge.out" > /dev/null
}
vhlines() { grep -E "\[(ERROR|WARN)\]" "$W/$1.txt" | grep -c "vhost:$VH" ; }

cat > "$W/conf/include.conf" <<VB
virtualhost $VH {
  vhRoot                  $H/$U/
  configFile              $W/conf/vhconf.conf
  allowSymbolLink         1
  enableScript            1
  restrained              1
  setUIDMode              2
  user                    $U
  group                   $U
}

listener olsu02-http {
  address                 127.0.0.1:$PORT
  secure                  0
  map                     $VH php.example.com
}
VB
python3 -I - "$CONF" "$W/conf/include.conf" <<'PY'
import re, sys
path, inc = sys.argv[1], sys.argv[2]
s = open(path).read()
s, n = re.subn(r'(?m)^(disableWebAdmin\s+)0', r'\g<1>1', s); assert n <= 1
s, n = re.subn(r'(listener Default\{\n\s*address\s+)\*:8088', r'\g<1>127.0.0.1:8088', s)
s += '\ninclude ' + inc + '\n'
open(path, 'w').write(s)
PY

echo; echo "### 1. The broker's check on the tree (recorded: /blog/ /gone/ /shop/ /tools/; /gone/ is not there)"
render 0
check "the check left /gone/ out and kept /blog/ /shop/ /tools/" '[ "$(grep -c "^context /[a-z]" "$W/conf/vhconf.conf")" = 3 ] && ! grep -q "^context /gone/" "$W/conf/vhconf.conf"'
olstest 1-checked
check "openlitespeed -t: no [ERROR] or [WARN] for the site's vhost" '[ "$(vhlines 1-checked)" = 0 ]'
check "olsTestPasses: the change passes" 'judge 1-checked pass "$VH=$D=/blog/,/shop/,/tools/"'

echo; echo "### 2. Without the check (every recorded folder written), for contrast"
render 1
olstest 2-unchecked
check "openlitespeed -t: [ERROR] for context /gone/, exit 2" 'grep -qF "[config:server:vhosts:vhost:$VH:context:/gone/] path is not accessible: $D/gone/" "$W/2-unchecked.txt" && [ "$(cat "$W/2-unchecked.code")" = 2 ]'
check "olsTestPasses: refused when /gone/ is not a folder the broker rendered" 'judge 2-unchecked fail "$VH=$D=/blog/,/shop/,/tools/"'

echo; echo "### 3. The race: the tenant removes /shop/ after the check, before the test"
render 0
rm -r "$D/shop"
olstest 3-race
check "openlitespeed -t: exactly one [ERROR] or [WARN] line for the vhost" '[ "$(vhlines 3-race)" = 1 ]'
check "it is [ERROR] [config:server:vhosts:vhost:$VH:context:/shop/] path is not accessible: \$W/homes/$U/public_html/shop/, exit 2" '[ "$(grep -E "\[ERROR\]" "$W/3-race.txt" | grep -cF "[config:server:vhosts:vhost:$VH:context:/shop/] path is not accessible: $D/shop/")" = 1 ] && [ "$(cat "$W/3-race.code")" = 2 ]'
check "olsTestPasses: passes with the folders the vhost was rendered with" 'judge 3-race pass "$VH=$D=/blog/,/shop/,/tools/"'
check "olsTestPasses: refused without them (the rule before this change)" 'judge 3-race fail ""'
check "olsTestPasses: refused when /shop/ is not one of the vhost's PHP folders" 'judge 3-race fail "$VH=$D=/blog/,/tools/"'
check "olsTestPasses: refused for another document root" 'judge 3-race fail "$VH=$H/$U/www=/blog/,/shop/,/tools/"'
check "olsTestPasses: refused when the folders are another vhost's" 'judge 3-race fail "$OTHER=$D=/blog/,/shop/,/tools/"'
sed 's/\[ERROR\]/[WARN]/' "$W/3-race.txt" > "$W/3-race-as-warning.txt"; echo 1 > "$W/3-race-as-warning.code"
check "olsTestPasses: refused for the same line as a warning" 'judge 3-race-as-warning fail "$VH=$D=/blog/,/shop/,/tools/"'

echo; echo "### 4. The server started with /shop/ gone (the config from step 3)"
if pgrep -x 'openlitespeed|lshttpd|litespeed|nginx|apache2|httpd' >/dev/null; then echo "another web server started meanwhile; not starting one" >&2; exit 1; fi
$LSWS/bin/lswsctrl start >/dev/null 2>&1
for i in $(seq 1 20); do curl -s -o /dev/null --max-time 2 "http://127.0.0.1:$PORT/" && break; sleep 1; done
pgrep -af 'openlitespeed|lshttpd' | head -3
get() { curl -s --max-time 30 -H 'Host: php.example.com' "$@"; }
code() { curl -s -o /dev/null -w '%{http_code}' --max-time 30 -H 'Host: php.example.com' "$@"; }
ini() { python3 -I -c 'import json,sys; d=json.load(sys.stdin); print(d["ini"].get(sys.argv[1]))' "$1"; }
iset() { python3 -I -c 'import json,sys; d=json.load(sys.stdin); print(d["ini_set"].get(sys.argv[1]))' "$1"; }
show() { printf '%-16s' "$1"; python3 -I -c 'import json,sys; d=json.load(sys.stdin); i=d["ini"]; print(" ".join(k+"="+str(i[k]) for k in ["memory_limit","max_execution_time","upload_max_filesize","post_max_size","max_input_vars"]))'; }
R=$(get "http://127.0.0.1:$PORT/x.php"); echo "$R" | show "/"
B=$(get "http://127.0.0.1:$PORT/blog/x.php"); echo "$B" | show "/blog/"
BD=$(get "http://127.0.0.1:$PORT/blog/deeper/x.php"); echo "$BD" | show "/blog/deeper/"
T=$(get "http://127.0.0.1:$PORT/tools/x.php"); echo "$T" | show "/tools/"
echo "/shop/x.php     HTTP $(code "http://127.0.0.1:$PORT/shop/x.php")"
check "the server runs with the vhost: / answers 200" '[ "$(code "http://127.0.0.1:$PORT/x.php")" = 200 ]'
check "/ has the vhost's settings: memory_limit 256M, post_max_size 16M, max_execution_time and upload not /blog/'s" '[ "$(echo "$R" | ini memory_limit)" = 256M ] && [ "$(echo "$R" | ini post_max_size)" = 16M ] && [ "$(echo "$R" | ini max_execution_time)" != 60 ] && [ "$(echo "$R" | ini upload_max_filesize)" != 32M ]'
check "/blog/ keeps its settings: max_execution_time 60, upload_max_filesize 32M" '[ "$(echo "$B" | ini max_execution_time)" = 60 ] && [ "$(echo "$B" | ini upload_max_filesize)" = 32M ]'
check "/blog/deeper/ has /blog/'s settings" '[ "$(echo "$BD" | ini max_execution_time)" = 60 ] && [ "$(echo "$BD" | ini upload_max_filesize)" = 32M ]'
check "/tools/ keeps its locked memory_limit, capped at the account's 1024M (recorded -1)" '[ "$(echo "$T" | ini memory_limit)" = 1024M ] && [ "$(echo "$T" | iset memory_limit)" = refused ]'
check "/shop/ (gone) answers 404" '[ "$(code "http://127.0.0.1:$PORT/shop/x.php")" = 404 ]'
$LSWS/bin/lswsctrl stop >/dev/null 2>&1
for i in $(seq 1 15); do pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null || break; sleep 1; done
pkill -u "$U" 2>/dev/null; sleep 1
check "the server stopped" '! pgrep -x "openlitespeed|lshttpd|litespeed" >/dev/null'

echo; echo "### 5. The next change: the check leaves /shop/ out too"
render 0
olstest 5-next
check "contexts only for /blog/ and /tools/" '[ "$(grep -c "^context /[a-z]" "$W/conf/vhconf.conf")" = 2 ] && grep -q "^context /blog/" "$W/conf/vhconf.conf" && grep -q "^context /tools/" "$W/conf/vhconf.conf"'
check "openlitespeed -t: no [ERROR] or [WARN] for the site's vhost" '[ "$(vhlines 5-next)" = 0 ]'
check "olsTestPasses: the change passes" 'judge 5-next pass "$VH=$D=/blog/,/tools/"'

echo; echo "### 6. The tenant puts /shop/ back; the next change writes it again"
install -d -o "$U" -g "$U" -m 755 "$D/shop"
render 0
olstest 6-back
check "a context for /shop/ again" 'grep -q "^context /shop/" "$W/conf/vhconf.conf"'
check "openlitespeed -t: no [ERROR] or [WARN] for the site's vhost" '[ "$(vhlines 6-back)" = 0 ]'
