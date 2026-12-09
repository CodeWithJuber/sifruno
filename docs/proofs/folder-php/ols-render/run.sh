#!/usr/bin/env bash
# Live proof of per-folder PHP contexts (batch folder-php, u01) on the real
# OpenLiteSpeed 1.9.5 + LSPHP 8.3 in this container. Renders the vhost with
# internal/olsweb, points its fixed /var/lib and log paths at a temp dir,
# runs openlitespeed -t, starts the server on 127.0.0.1:18090, fetches
# pages that print ini_get(), and puts httpd_config.conf back exactly.
# Usage: run.sh WORKTREE
set -uo pipefail
WT=$1
HERE=$(cd "$(dirname "$0")" && pwd)
LSWS=/usr/local/lsws
CONF=$LSWS/conf/httpd_config.conf
U=olsphpf
PORT=18090
PASS=0; FAIL=0
check() { if eval "$2"; then echo "PASS  $1"; PASS=$((PASS+1)); else echo "FAIL  $1"; FAIL=$((FAIL+1)); fi; }
if pgrep -x 'openlitespeed|lshttpd|litespeed|nginx|apache2|httpd' >/dev/null; then echo "a web server is running" >&2; exit 1; fi
if id "$U" >/dev/null 2>&1; then echo "user $U exists" >&2; exit 1; fi
W=$(mktemp -d /tmp/olsphpf-XXXX); chmod 755 "$W"
# Back up the server's conf folder, leaving out what the test never touches
# and must not read: cert/ and the Example vhost's htpasswd and htgroup.
SKIP=(--exclude=./cert --exclude=htpasswd --exclude=htgroup)
mkdir -p "$W/backup/conf"; tar -C $LSWS/conf "${SKIP[@]}" -cf - . | tar -C "$W/backup/conf" -xpf -
teardown() {
  echo; echo "### Teardown"
  $LSWS/bin/lswsctrl stop >/dev/null 2>&1
  for i in $(seq 1 15); do pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null || break; sleep 1; done
  pkill -u "$U" 2>/dev/null; sleep 1; pkill -9 -u "$U" 2>/dev/null
  # Put back every file that differs (OpenLiteSpeed rewrites its .txt
  # copies and conf0 history on start), and take away any file it added.
  (cd "$W/backup/conf" && find . -type f -print0) | while IFS= read -r -d '' f; do
    cmp -s "$W/backup/conf/$f" "$LSWS/conf/$f" || { cp -p "$W/backup/conf/$f" "$LSWS/conf/$f" && echo "restored conf/${f#./}"; }
  done
  (cd $LSWS/conf && find . -path ./cert -prune -o -type f ! -name htpasswd ! -name htgroup -print0) | while IFS= read -r -d '' f; do
    [ -e "$W/backup/conf/$f" ] || { rm -f "$LSWS/conf/$f" && echo "removed added conf/${f#./}"; }
  done
  diff -rq -x cert -x htpasswd -x htgroup "$W/backup/conf" $LSWS/conf && echo "server conf folder identical to before the test (cert/ and htpasswd files not read)"
  rm -f /tmp/lshttpd/sifruno-shop.sock*
  userdel "$U" 2>/dev/null && echo "user $U removed"
  case $W in /tmp/olsphpf-????) rm -rf "$W" && echo "removed temp dir";; esac
  pgrep -af 'litespeed|lshttpd|lsphp' || echo "no OpenLiteSpeed or lsphp process left"
  echo; echo "$PASS passed, $FAIL failed"
}
trap teardown EXIT

echo "### Machine"
date -u +%FT%TZ; . /etc/os-release; echo "$PRETTY_NAME"; $LSWS/bin/openlitespeed -v 2>&1 | head -1
$LSWS/lsphp83/bin/lsphp -v 2>&1 | head -1
echo "worktree: $(git -C "$WT" rev-parse --short HEAD) with its uncommitted changes"

useradd -M -d "$W/home" -s /usr/sbin/nologin "$U"
D=$W/home/public_html
for d in "" blog blog/deeper blog/wp-admin blog/members old staff staff/reports; do mkdir -p "$D/$d"; cp "$HERE/x.php" "$D/$d/x.php"; done
chown -R "$U:$U" "$W/home"; chmod -R u=rwX,go=rX "$W/home"
mkdir -p "$W/var/sifruno-acme" "$W/var/sifruno-suspended" "$W/var/sifruno-lscache" "$W/var/sifruno-realms/shop" "$W/logs/shop"
printf 'member:%s\n' "$(openssl passwd -apr1 'proof-only-pass')" > "$W/var/sifruno-realms/shop/realm1.htpasswd"
chmod 644 "$W/var/sifruno-realms/shop/realm1.htpasswd"

echo; echo "### Render (internal/olsweb, this change)"
cp "$HERE/zz_phpfolders_proof_test.go.txt" "$WT/internal/olsweb/zz_phpfolders_proof_test.go"
# The renderer accepts only a document root inside /home/<user>/, so it
# renders /home/$U/public_html and the run points that at the temp dir.
(cd "$WT" && umask 022 && GOTOOLCHAIN=go1.27.1 PROOF_DOCROOT="/home/$U/public_html" PROOF_USER="$U" PROOF_OUT="$W/vhconf.rendered" go test ./internal/olsweb/ -run TestZZRenderForLiveProof -count=1 -v 2>&1 | grep -vE '^=== RUN')
rm -f "$WT/internal/olsweb/zz_phpfolders_proof_test.go"
[ -s "$W/vhconf.rendered" ] || { echo "render failed" >&2; exit 1; }
mkdir -p "$W/conf"
sed -e "s#/var/lib/sifruno-#$W/var/sifruno-#g" -e "s#$LSWS/logs/sifruno/#$W/logs/#g" -e "s#/home/$U/#$W/home/#g" "$W/vhconf.rendered" > "$W/conf/vhconf.conf"
echo "diff between rendered and run (paths only):"; diff "$W/vhconf.rendered" "$W/conf/vhconf.conf" | sed "s#$W#\$W#g"
echo "--- the contexts as run:"; sed -n '/^context \/.well-known/,/^rewrite/p' "$W/conf/vhconf.conf" | sed "s#$W#\$W#g"

cat > "$W/conf/include.conf" <<VB
virtualhost sifruno-shop {
  vhRoot                  $W/home/
  configFile              $W/conf/vhconf.conf
  allowSymbolLink         1
  enableScript            1
  restrained              1
  setUIDMode              2
  user                    $U
  group                   $U
}

listener olsphpf-http {
  address                 127.0.0.1:$PORT
  secure                  0
  map                     sifruno-shop shop.example.com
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

echo; echo "### openlitespeed -t"
out=$($LSWS/bin/openlitespeed -t 2>&1); code=$?
echo "$out" | grep -E "\[(ERROR|WARN)\]" | sed "s#$W#\$W#g"
echo "(exit $code)"
check "no [ERROR] or [WARN] for the site's vhost" "! echo \"\$out\" | grep -E '\[(ERROR|WARN)\]' | grep -q 'vhost:sifruno-shop'"

$LSWS/bin/lswsctrl start >/dev/null 2>&1
for i in $(seq 1 20); do curl -s -o /dev/null --max-time 2 "http://127.0.0.1:$PORT/" && break; sleep 1; done

get() { curl -s --max-time 30 -H 'Host: shop.example.com' "$@"; }
ini() { python3 -I -c 'import json,sys; d=json.load(sys.stdin); print(d["ini"].get(sys.argv[1]))' "$1"; }
iset() { python3 -I -c 'import json,sys; d=json.load(sys.stdin); print(d["ini_set"].get(sys.argv[1]))' "$1"; }
code() { curl -s -o /dev/null -w '%{http_code}' --max-time 30 -H 'Host: shop.example.com' "$@"; }
show() { printf '%-28s' "$1"; python3 -I -c 'import json,sys; d=json.load(sys.stdin); i=d["ini"]; print(" ".join(k+"="+str(i[k]) for k in ["memory_limit","max_execution_time","upload_max_filesize","post_max_size","session.gc_maxlifetime","display_errors","max_input_vars"]))'; }

echo; echo "### Pages (each prints ini_get for its folder)"
R=$(get "http://127.0.0.1:$PORT/x.php"); echo "$R" | show "/"
B=$(get "http://127.0.0.1:$PORT/blog/x.php"); echo "$B" | show "/blog/"
BD=$(get "http://127.0.0.1:$PORT/blog/deeper/x.php"); echo "$BD" | show "/blog/deeper/"
BW=$(get "http://127.0.0.1:$PORT/blog/wp-admin/x.php"); echo "$BW" | show "/blog/wp-admin/"
BM=$(get -u member:proof-only-pass "http://127.0.0.1:$PORT/blog/members/x.php"); echo "$BM" | show "/blog/members/ (signed in)"
S=$(get "http://127.0.0.1:$PORT/staff/x.php"); echo "$S" | show "/staff/"
SR=$(get "http://127.0.0.1:$PORT/staff/reports/x.php"); echo "$SR" | show "/staff/reports/"
base_met=$(echo "$R" | ini max_execution_time); base_up=$(echo "$R" | ini upload_max_filesize); base_gc=$(echo "$R" | ini session.gc_maxlifetime)

echo; echo "### Checks"
check "/ has the vhost's settings: memory_limit 256M, post_max_size 16M" '[ "$(echo "$R" | ini memory_limit)" = 256M ] && [ "$(echo "$R" | ini post_max_size)" = 16M ]'
check "/ has none of /blog/'s: max_execution_time $base_met, upload $base_up, gc $base_gc" '[ "$base_met" != 60 ] && [ "$base_up" != 32M ] && [ "$base_gc" != 4444 ]'
check "/blog/: max_execution_time 60, upload_max_filesize 32M, session.gc_maxlifetime 4444, vhost memory 256M" '[ "$(echo "$B" | ini max_execution_time)" = 60 ] && [ "$(echo "$B" | ini upload_max_filesize)" = 32M ] && [ "$(echo "$B" | ini session.gc_maxlifetime)" = 4444 ] && [ "$(echo "$B" | ini memory_limit)" = 256M ]'
check "/blog/: the locked session.gc_maxlifetime cannot be changed with ini_set" '[ "$(echo "$B" | iset session.gc_maxlifetime)" = refused ]'
check "/ : session.gc_maxlifetime can be changed with ini_set (not locked there)" '[ "$(echo "$R" | iset session.gc_maxlifetime)" = changed ]'
check "/blog/deeper/ (no context of its own) has /blog/'s settings" '[ "$(echo "$BD" | ini max_execution_time)" = 60 ] && [ "$(echo "$BD" | ini upload_max_filesize)" = 32M ]'
check "/blog/wp-admin/: memory_limit 512M, and /blog/'s settings cascade" '[ "$(echo "$BW" | ini memory_limit)" = 512M ] && [ "$(echo "$BW" | ini max_execution_time)" = 60 ] && [ "$(echo "$BW" | ini session.gc_maxlifetime)" = 4444 ]'
check "/blog/members/ without the password: 401" '[ "$(code "http://127.0.0.1:$PORT/blog/members/x.php")" = 401 ]'
check "/blog/members/ signed in: upload 64M (its own), max_execution_time 60 (from /blog/), gc 4444 (/blog/ locked it; 5555 not applied)" '[ "$(echo "$BM" | ini upload_max_filesize)" = 64M ] && [ "$(echo "$BM" | ini max_execution_time)" = 60 ] && [ "$(echo "$BM" | ini session.gc_maxlifetime)" = 4444 ]'
check "/blog/members/: gc_maxlifetime still locked there" '[ "$(echo "$BM" | iset session.gc_maxlifetime)" = refused ]'
check "/staff/ (open to 127.0.0.0/8): display_errors off and locked" '{ [ -z "$(echo "$S" | ini display_errors)" ] || [ "$(echo "$S" | ini display_errors)" = 0 ]; } && [ "$(echo "$S" | iset display_errors)" = refused ]'
check "/staff/reports/ is shadowed: max_execution_time stays $base_met, not 300" '[ "$(echo "$SR" | ini max_execution_time)" = "$base_met" ]'
check "/old/ (closed folder): 403" '[ "$(code "http://127.0.0.1:$PORT/old/x.php")" = 403 ]'
allpost() { for j in "$B" "$BW" "$BM" "$S"; do [ "$(echo "$j" | ini post_max_size)" = 16M ] || return 1; done; }
check "post_max_size 16M (vhost, locked) in every folder" allpost
