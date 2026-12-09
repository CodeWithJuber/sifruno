#!/usr/bin/env bash
# Live proof, part 1, of batch folder-php u04: .user.ini files below the
# document root on a real PHP-FPM behind nginx, against what the move's
# reader (this worktree's internal/htaccess and internal/sitesource) says
# each folder carries.
#
# A private PHP-FPM 8.3 pool and nginx on 127.0.0.1:18741 (the site) and
# 127.0.0.1:18742 (a baseline site: same pool, same fastcgi params, no
# .user.ini), all under /var/www/u04-userini-proof. The pool locks
# max_execution_time with php_admin_value, nginx locks post_max_size with
# fastcgi_param PHP_ADMIN_VALUE. user_ini.cache_ttl is set to 0 in the
# pool (php_admin_value), and every .user.ini is written before PHP-FPM
# starts, so no cached copy can stand in for a file.
#
# Usage: run-fpm.sh WORKTREE
set -uo pipefail
WT=$1
HERE=$(cd "$(dirname "$0")" && pwd)
P=/var/www/u04-userini-proof
PORT=18741
BASEPORT=18742
FPMPID=""; NGXPID=""
if [ -e "$P" ]; then echo "$P exists" >&2; exit 1; fi
if ss -ltn | grep -E "127.0.0.1:($PORT|$BASEPORT) " >/dev/null; then echo "a port is in use" >&2; exit 1; fi

teardown() {
  echo; echo "### Teardown"
  if [ -n "$NGXPID" ]; then kill -QUIT "$NGXPID" 2>/dev/null; fi
  if [ -n "$FPMPID" ]; then kill -TERM "$FPMPID" 2>/dev/null; fi
  for i in $(seq 1 15); do
    { [ -n "$NGXPID" ] && kill -0 "$NGXPID" 2>/dev/null; } || { [ -n "$FPMPID" ] && kill -0 "$FPMPID" 2>/dev/null; } || break
    sleep 1
  done
  for pid in $NGXPID $FPMPID; do kill -0 "$pid" 2>/dev/null && echo "process $pid still running" || echo "process $pid stopped"; done
  rm -f "$WT/internal/sitesource/zz_userini_proof_test.go"
  rm -rf /var/www/u04-userini-proof && echo "removed /var/www/u04-userini-proof"
  pgrep -af "u04-userini-proof" || echo "no process of this proof left"
}
trap teardown EXIT

echo "### Machine"
date -u +%FT%TZ
( . /etc/os-release; echo "$PRETTY_NAME" )
php-fpm8.3 -v | head -1; nginx -v 2>&1
echo "worktree: $(git -C "$WT" rev-parse --short HEAD) with its uncommitted changes"

mkdir -p "$P/run" "$P/log" "$P/pool.d" "$P/site/public_html/sub/deep" "$P/site/public_html/sub/plain" "$P/site/public_html/other" "$P/base/public_html"
chmod 755 "$P" "$P/run"
for d in "" sub sub/deep sub/plain other; do cp "$HERE/x.php" "$P/site/public_html/$d/x.php"; done
cp "$HERE/x.php" "$P/base/public_html/x.php"
cat > "$P/site/public_html/.user.ini" <<'EOF'
; the site root's .user.ini
memory_limit = 200M
max_input_vars = 2000
upload_max_filesize = 20M
max_execution_time = 50
post_max_size = 30M
display_errors = Off
precision = 10
EOF
cat > "$P/site/public_html/sub/.user.ini" <<'EOF'
; /sub/
memory_limit = 300M
max_input_vars = 3000
max_execution_time = 60
date.timezone = Europe/Paris
disable_functions = exec
session.gc_maxlifetime = 4444
EOF
cat > "$P/site/public_html/sub/deep/.user.ini" <<'EOF'
; /sub/deep/
memory_limit = 400M
upload_max_filesize = 40M
display_errors = On
max_execution_time = 70
default_socket_timeout = 33
precision = 12
EOF
chown -R www-data:www-data "$P/site" "$P/base"

cat > "$P/pool.d/proof.conf" <<EOF
[u04proof]
user = www-data
group = www-data
listen = $P/run/fpm.sock
listen.owner = www-data
listen.group = www-data
listen.mode = 0660
pm = static
pm.max_children = 1
php_admin_value[user_ini.cache_ttl] = 0
php_admin_value[max_execution_time] = 77
php_value[memory_limit] = 128M
php_value[session.gc_maxlifetime] = 1234
EOF
cat > "$P/fpm.conf" <<EOF
[global]
pid = $P/run/fpm.pid
error_log = $P/log/fpm.log
daemonize = yes
include = $P/pool.d/*.conf
EOF
server() { cat <<EOF
server {
    listen 127.0.0.1:$1;
    server_name $2;
    root $3;
    index x.php;
    location ~ \.php\$ {
        include /etc/nginx/fastcgi_params;
        fastcgi_param SCRIPT_FILENAME \$document_root\$fastcgi_script_name;
        fastcgi_param PHP_VALUE "max_input_vars=1500";
        fastcgi_param PHP_ADMIN_VALUE "post_max_size=64M";
        fastcgi_pass unix:$P/run/fpm.sock;
    }
}
EOF
}
{ server $PORT proof.example.com "$P/site/public_html"; server $BASEPORT base.example.com "$P/base/public_html"; } > "$P/site.conf"
cat > "$P/nginx.conf" <<EOF
user www-data;
worker_processes 1;
pid $P/run/nginx.pid;
error_log $P/log/nginx-error.log;
events {}
http {
    access_log off;
    client_body_temp_path $P/run/body;
    fastcgi_temp_path $P/run/fastcgi;
    proxy_temp_path $P/run/proxy;
    uwsgi_temp_path $P/run/uwsgi;
    scgi_temp_path $P/run/scgi;
    include $P/site.conf;
}
EOF
echo; echo "### The pool and the site's nginx server, as run"
sed "s#$P#\$P#g" "$P/pool.d/proof.conf"; echo; sed -n '1,13p' "$P/site.conf" | sed "s#$P#\$P#g"
echo; echo "### The .user.ini files"
for f in .user.ini sub/.user.ini sub/deep/.user.ini; do echo "--- /$f"; cat "$P/site/public_html/$f"; done

echo; echo "### Reader (this worktree: sitesource reads the pool and nginx, htaccess scans and reads the .user.ini files)"
cp "$HERE/zz_userini_proof_test.go.txt" "$WT/internal/sitesource/zz_userini_proof_test.go"
(cd "$WT" && umask 022 && GOTOOLCHAIN=go1.27.1 PROOF_POOL="$P/pool.d/proof.conf" PROOF_NGINX="$P/site.conf" PROOF_ROOT="$P/site/public_html" PROOF_OUT="$P/reader.json" go test ./internal/sitesource/ -run TestZZUserINIForLiveProof -count=1 -v 2>&1 | grep -vE '^=== RUN')
rm -f "$WT/internal/sitesource/zz_userini_proof_test.go"
[ -s "$P/reader.json" ] || { echo "the reader wrote nothing" >&2; exit 1; }
sed "s#$P#\$P#g" "$P/reader.json"

echo; echo "### Start PHP-FPM and nginx"
php-fpm8.3 -t -y "$P/fpm.conf" 2>&1 | sed "s#$P#\$P#g" | tail -1
nginx -t -e "$P/log/nginx-error.log" -p "$P/run/" -c "$P/nginx.conf" 2>&1 | sed "s#$P#\$P#g"
php-fpm8.3 -y "$P/fpm.conf" || exit 1
nginx -e "$P/log/nginx-error.log" -p "$P/run/" -c "$P/nginx.conf" || exit 1
for i in $(seq 1 20); do [ -s "$P/run/fpm.pid" ] && [ -s "$P/run/nginx.pid" ] && break; sleep 0.5; done
FPMPID=$(cat "$P/run/fpm.pid"); NGXPID=$(cat "$P/run/nginx.pid")
echo "PHP-FPM master $FPMPID, nginx master $NGXPID"
for i in $(seq 1 20); do curl -s -o /dev/null --max-time 2 "http://127.0.0.1:$PORT/x.php" && break; sleep 0.5; done

echo; echo "### Pages"
curl -s --max-time 20 "http://127.0.0.1:$BASEPORT/x.php" > "$P/page-base.json"
for f in / /other/ /sub/ /sub/plain/ /sub/deep/; do
  curl -s --max-time 20 "http://127.0.0.1:$PORT${f}x.php" > "$P/page$(echo "$f" | tr / _).json"
done
for j in "$P"/page*.json; do echo "--- $(basename "$j")"; cat "$j"; done

echo; echo "### Name by name: the live ini_get against the reader"
python3 -I - "$P" <<'PY'
import json, os, re, sys
P = sys.argv[1]
reader = json.load(open(os.path.join(P, "reader.json")))
base = json.load(open(os.path.join(P, "page-base.json")))["ini"]
# Each .user.ini's lines, by file, as PHP's ini parser takes names.
files = {"/": ".user.ini", "/sub/": "sub/.user.ini", "/sub/deep/": "sub/deep/.user.ini"}
sets = {}
for folder, f in files.items():
    for i, line in enumerate(open(os.path.join(P, "site/public_html", f)), 1):
        m = re.match(r"\s*([A-Za-z0-9_.]+)\s*=", line)
        if m:
            sets.setdefault(m.group(1), []).append((folder, f, i))
names = set(sets)
notes = reader["notes"] + reader["root_not_carried"]
def truth(v):
    return str(v).strip().lower() in ("1", "on", "true", "yes")
passed = failed = 0
for folder in ["/", "/other/", "/sub/", "/sub/plain/", "/sub/deep/"]:
    live = json.load(open(os.path.join(P, "page" + folder.replace("/", "_") + ".json")))
    want = reader["expect"][folder]
    print(f"{folder}")
    for n in sorted(names):
        got = live["ini"].get(n)
        # The deepest .user.ini at or above the folder that sets n.
        at = [x for x in sets[n] if folder.startswith(x[0])]
        line = max(at, key=lambda x: len(x[0])) if at else None
        if n in want:
            w = want[n]
            ok = truth(got) == truth(w["value"]) if w["flag"] else got == w["value"]
            why = f"carried {w['value']!r} ({w['from']})"
        elif line is None:
            ok = got == base.get(n)
            why = f"no .user.ini at or above sets it: the old server's {base.get(n)!r}"
        elif n in reader["locked"]:
            noted = any(x.startswith(f"{line[1]} line {line[2]}:") and (f" {n} " in x or f": {n}:" in x) for x in notes)
            ok = got == base.get(n) and noted
            why = f"locked, so {line[1]} line {line[2]} did nothing: stays {base.get(n)!r} (note given: {noted})"
        else:
            # A setting this server does not carry: the old server applied
            # it, the copy will not, and the plan must say so for that line.
            ok = any(x.startswith(f"{line[1]} line {line[2]}:") and (f" {n} " in x or f": {n}:" in x) for x in notes)
            why = f"not carried ({line[1]} line {line[2]}), a note says so; the old server gave {got!r}, the copy gives its default"
        print(f"  {'PASS' if ok else 'FAIL'}  {n:24} live {got!r:16} reader: {why}")
        passed += ok; failed += not ok
    for n, want_set in [("max_execution_time", "refused"), ("memory_limit", "changed")]:
        got = live["ini_set"].get(n)
        ok = got == want_set
        print(f"  {'PASS' if ok else 'FAIL'}  ini_set({n}) {got} (locked: {n in reader['locked']})")
        passed += ok; failed += not ok
    ok = live["ini"].get("user_ini.cache_ttl") == "0"
    print(f"  {'PASS' if ok else 'FAIL'}  user_ini.cache_ttl is 0 here")
    passed += ok; failed += not ok
ok = sorted(reader["locked"]) == sorted(set(reader["locked"])) and "max_execution_time" in reader["locked"] and "post_max_size" in reader["locked"]
print(f"{'PASS' if ok else 'FAIL'}  the reader took max_execution_time (pool php_admin_value) and post_max_size (nginx PHP_ADMIN_VALUE) as locked")
passed += ok; failed += not ok
open(os.path.join(P, "totals"), "w").write(f"{passed} {failed}\n")
PY
read -r PASS FAIL < "$P/totals"
echo; echo "### PHP-FPM and nginx logs"
grep -v "NOTICE: \(fpm is running\|ready to handle\)" "$P/log/fpm.log" | sed "s#$P#\$P#g" | tail -20
sed "s#$P#\$P#g" "$P/log/nginx-error.log" | tail -20
echo; echo "$PASS passed, $FAIL failed"
