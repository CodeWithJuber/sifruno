#!/usr/bin/env bash
# Live proof for u01-folder-htaccess-php: when did a folder's .htaccess
# php_value / php_flag line apply, and what does the move make of it?
#
# Three private Apache 2.4.58 configurations on loopback, one after the
# other, each with its own ServerRoot, PidFile, DefaultRuntimeDir, Mutex
# and logs, started with `apache2 -f` and stopped by the pid in its own pid
# file; one private php-fpm8.3 with its own config, pid file and socket,
# stopped the same way. Nothing in /etc is changed; no system service is
# touched; ports 80/443/7080/8088 are not used.
#
#   modphp     prefork + mod_php 8.3 (Debian's php.conf handler)
#   fpmonly    event + proxy_fcgi to PHP-FPM 8.3, no PHP module loaded
#   fpmmodphp  prefork + mod_php loaded, but the vhost hands PHP to PHP-FPM
#
# Then the move's own code (hostaccounts.serverPHPSettings on what
# sitesource and the scan read from the same files) runs through a
# temporary test laid over the package with `go test -overlay`.
#
#   bash run.sh REPO EVIDENCE
set -euo pipefail
repo=$(realpath "${1:?repo}")
ev=$(realpath -m "${2:?evidence folder}")
M=/usr/lib/apache2/modules
# Apache's children run as nobody, who cannot enter the session's
# scratchpad, so the pages, sockets and runtime files live in a new folder
# below /tmp that this script removes at the end.
base=$(mktemp -d /tmp/u01-proof.XXXXXX)
chmod 755 "$base"
run=$base/run W=$base/www
mkdir -p "$run" "$W"
chmod 755 "$run" "$W"
started=()
# cleanup stops what this script started that still runs: the pid in each
# pid file, only when that process's command line names this run's folder.
cleanup() {
  set +e
  local pidfile pid
  for pidfile in "${started[@]}"; do
    [ -s "$pidfile" ] || continue
    pid=$(cat "$pidfile")
    if tr '\0' ' ' < "/proc/$pid/cmdline" 2>/dev/null | grep -q -- "$base"; then kill -TERM "$pid"; fi
  done
}
trap cleanup EXIT
umask 022
say() { printf '%s\n' "$*"; }
port() { python3 -c 'import socket,sys
for p in range(4370, 4399):
    s=socket.socket()
    try: s.bind(("127.0.0.1", p)); s.close(); print(p); sys.exit(0)
    except OSError: pass
sys.exit(1)'; }

index='<?php
header("Content-Type: text/plain");
echo "sapi=", PHP_SAPI, "\n";
echo "prepended=", (defined("U01_PREPENDED") ? "yes" : "no"), "\n";
foreach (["memory_limit", "max_input_vars", "max_execution_time", "auto_prepend_file"] as $n) {
    echo $n, "=", var_export(ini_get($n), true), "\n";
    echo $n, "@ini=", var_export(get_cfg_var($n), true), "\n";
}
'
page() { mkdir -p "$1"; printf '%s' "$index" > "$1/index.php"; chmod 755 "$1"; chmod 644 "$1/index.php"; }

# --- the pages -------------------------------------------------------
B=$W/blog A=$W/admin O=$W/noopts F=$W/fpm
for d in "$B" "$B/top" "$B/top/below" "$B/ifphp" "$B/ifphp7" "$B/lsapi" "$B/prepend" "$A" "$A/admin" "$O" "$O/noopts" "$F" "$F/top" "$F/ifphp"; do page "$d"; done
cat > "$B/top/.htaccess" <<'H'
php_value memory_limit 64M
php_value max_input_vars 2500
php_value max_execution_time 90
H
cat > "$B/ifphp/.htaccess" <<'H'
<IfModule mod_php.c>
    php_value max_input_vars 3100
</IfModule>
H
cat > "$B/ifphp7/.htaccess" <<'H'
<IfModule mod_php7.c>
    php_value max_input_vars 3200
</IfModule>
H
cat > "$B/lsapi/.htaccess" <<'H'
<IfModule lsapi_module>
    php_value max_input_vars 3300
</IfModule>
H
printf '<?php define("U01_PREPENDED", true);\n' > "$B/prepend/pre.php"
printf 'php_value auto_prepend_file %s/prepend/pre.php\n' "$B" > "$B/prepend/.htaccess"
cat > "$A/admin/.htaccess" <<'H'
php_admin_value memory_limit 512M
H
cat > "$O/noopts/.htaccess" <<'H'
php_value max_input_vars 3400
H
cat > "$F/top/.htaccess" <<'H'
php_value memory_limit 64M
H
cat > "$F/ifphp/.htaccess" <<'H'
<IfModule mod_php.c>
    php_value memory_limit 64M
</IfModule>
H
find "$W" -name .htaccess -exec chmod 644 {} + ; chmod 644 "$B/prepend/pre.php"
runuser -u nobody -- test -r "$B/top/below/index.php" || { echo "nobody may not read $W" >&2; exit 1; }

# --- PHP-FPM ---------------------------------------------------------
mkdir -p "$run/fpm"
cat > "$run/fpm/php-fpm.conf" <<C
[global]
pid = $run/fpm/php-fpm.pid
error_log = $run/fpm/php-fpm.log
daemonize = yes
[u01]
user = nobody
group = nogroup
listen = $run/fpm/php-fpm.sock
listen.owner = nobody
listen.group = nogroup
listen.mode = 0660
pm = static
pm.max_children = 2
C

# conf CASE MPM EXTRA-LOADS MAIN-PHP-HANDLER(0/1) VHOST-HANDLER
conf() {
  local c=$run/$1 p=$2
  mkdir -p "$c/conf/sites" "$c/conf/conf.d" "$c/run" "$c/logs" "$c/live"
  cat > "$c/conf/httpd.conf" <<C
ServerRoot $c/conf
ServerName localhost
Listen 127.0.0.1:$p
PidFile $c/run/httpd.pid
DefaultRuntimeDir $c/run
Mutex file:$c/run default
ErrorLog $c/logs/error.log
LogLevel warn
User nobody
Group nogroup
StartServers 1
ServerLimit 2
LoadModule mpm_$3_module $M/mod_mpm_$3.so
LoadModule authz_core_module $M/mod_authz_core.so
LoadModule mime_module $M/mod_mime.so
LoadModule dir_module $M/mod_dir.so
$4
TypesConfig /etc/mime.types
DirectoryIndex index.php
IncludeOptional conf.d/*.conf
IncludeOptional sites/*.conf
C
  chmod 755 "$base" "$run" "$c" "$c/run"
}
vhost() { # FILE NAME ROOT PORT BODY
  printf '<VirtualHost 127.0.0.1:%s>\n    ServerName %s\n    DocumentRoot %s\n%s\n</VirtualHost>\n' "$4" "$2" "$3" "$5" > "$1"
}
fpmHandler="    <FilesMatch \"\\.php\$\">
        SetHandler \"proxy:unix:$run/fpm/php-fpm.sock|fcgi://localhost\"
    </FilesMatch>"

start() { # CASE
  local c=$run/$1
  say "--- apache2 -t ($1)"; apache2 -f "$c/conf/httpd.conf" -t 2>&1 | sed "s|$base|B|g;s/^/  /"
  apache2 -f "$c/conf/httpd.conf" -t -D DUMP_INCLUDES > "$c/includes.txt" 2>/dev/null
  apache2 -f "$c/conf/httpd.conf" -M > "$c/modules.txt" 2>/dev/null
  apache2 -f "$c/conf/httpd.conf" -k start
  started+=("$c/run/httpd.pid")
  for _ in $(seq 1 50); do [ -s "$c/run/httpd.pid" ] && break; sleep 0.1; done
  say "--- started apache2 ($1): pid $(cat "$c/run/httpd.pid") from B/run/$1/run/httpd.pid"
  say "--- apache2 -M ($1):"; sed -n '2,$p' "$c/modules.txt" | tr -s ' \n' ' ' | sed 's/^/  /'; say ""
}
get() { # CASE PORT HOST NAME PATH
  local c=$run/$1 code
  code=$(curl -sS --max-time 5 -o "$c/live/${3%.test}_$4.txt" -w '%{http_code}' -H "Host: $3" "http://127.0.0.1:$2$5index.php" || true)
  printf '%s\n' "$code" > "$c/live/${3%.test}_$4.status"
  say "--- GET http://$3$5index.php ($1): HTTP $code"
  if [ "$code" = 200 ]; then grep -v '@ini=' "$c/live/${3%.test}_$4.txt" | sed 's/^/  /'; else head -c 300 "$c/live/${3%.test}_$4.txt" | sed 's/<[^>]*>//g;/^$/d;s/^/  /'; echo; fi
}
stop() { # CASE
  local c=$run/$1 pid
  pid=$(cat "$c/run/httpd.pid")
  kill -TERM "$pid"
  for _ in $(seq 1 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
  if kill -0 "$pid" 2>/dev/null; then say "STILL RUNNING: $pid"; else say "--- stopped apache2 ($1) pid $pid (by its pid file)"; fi
  say "--- error.log ($1)"; sed "s|$base|B|g;s/^/  /" "$c/logs/error.log"
}
prove() { # CASE
  say ""; say "### The move's code on the same files ($1): go test -overlay, temporary zz_u01_proof_test.go"
  set +e
  (cd "$repo" && PROOF_RUN=$run PROOF_WWW=$W PROOF_CASE=$1 GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} \
    go test -count=1 -v -overlay "$ev/overlay.json" -run 'TestZZU01Proof' ./internal/hostaccounts 2>&1) |
    sed "s|$base|B|g" | grep -v -E '^(=== RUN|=== CONT|=== PAUSE)' | sed -E 's/^ +zz_u01_proof_test.go:[0-9]+: ?//'
  local code=${PIPESTATUS[0]}
  set -e
  say "go test exit ($1): $code"
  codes+=("$1=$code")
}
codes=()
printf '{"Replace":{"%s":"%s"}}\n' "$repo/internal/hostaccounts/zz_u01_proof_test.go" "$ev/zz_u01_proof_test.go" > "$ev/overlay.json"

{
trap cleanup EXIT
say "## A folder's .htaccess php_value / php_flag: when it applied, and what the move makes of it"
say "date: $(date -u +%FT%TZ)"
say "commit: $(git -C "$repo" rev-parse --short HEAD) + working tree ($(git -C "$repo" status --short | wc -l) changed files)"
for f in internal/htaccess/folderphp.go internal/htaccess/phpsettings.go internal/htaccess/classify.go internal/sitesource/apachefolderphp.go internal/hostaccounts/migrate_server.go; do
  say "  sha256 $f $(sha256sum "$repo/$f" | cut -c1-16)"
done
say "  $(apache2 -v | sed -n 1p); libapache2-mod-php8.3 $(dpkg-query -W -f '${Version}' libapache2-mod-php8.3); php8.3-fpm $(dpkg-query -W -f '${Version}' php8.3-fpm)"
say "B = $base (removed at the end); W = B/www"
say ""
for f in $(cd "$W" && find . -name .htaccess | sort); do say "--- W/${f#./}"; sed "s|$base|B|g" "$W/$f" | cat -n; done

say ""; say "### PHP-FPM 8.3 (private)"
/usr/sbin/php-fpm8.3 -y "$run/fpm/php-fpm.conf"
started+=("$run/fpm/php-fpm.pid")
for _ in $(seq 1 50); do [ -S "$run/fpm/php-fpm.sock" ] && [ -s "$run/fpm/php-fpm.pid" ] && break; sleep 0.1; done
say "--- started php-fpm8.3: pid $(cat "$run/fpm/php-fpm.pid") from B/run/fpm/php-fpm.pid, socket B/run/fpm/php-fpm.sock"

# 1. mod_php
p=$(port)
conf modphp "$p" prefork "LoadModule php_module $M/libphp8.3.so"
cat > "$run/modphp/conf/conf.d/php.conf" <<'C'
# mod_php's handler, as Debian's mods-available/php8.3.conf sets it.
<FilesMatch ".+\.ph(?:ar|p|tml)$">
    SetHandler application/x-httpd-php
</FilesMatch>
C
vhost "$run/modphp/conf/sites/blog.conf" blog.test "$B" "$p" "    php_value memory_limit 160M
    php_admin_value max_execution_time 45
    php_value max_input_vars 1500
    <Directory $B>
        AllowOverride All
    </Directory>"
vhost "$run/modphp/conf/sites/edge1.conf" admin.test "$A" "$p" "    php_value max_input_vars 1500
    <Directory $A>
        AllowOverride All
    </Directory>"
vhost "$run/modphp/conf/sites/edge2.conf" noopts.test "$O" "$p" "    php_value max_input_vars 1500
    <Directory $O>
        AllowOverride FileInfo AuthConfig Limit Indexes
    </Directory>"
say ""; say "### 1. modphp: Apache with mod_php 8.3 on 127.0.0.1:$p"
for f in httpd.conf conf.d/php.conf sites/blog.conf sites/edge1.conf sites/edge2.conf; do say "--- B/run/modphp/conf/$f"; sed "s|$base|B|g" "$run/modphp/conf/$f" | cat -n; done
start modphp
for x in "root /" "top /top/" "top-below /top/below/" "ifphp /ifphp/" "ifphp7 /ifphp7/" "lsapi /lsapi/" "prepend /prepend/"; do get modphp "$p" blog.test $x; done
get modphp "$p" admin.test root / ; get modphp "$p" admin.test admin /admin/
get modphp "$p" noopts.test root / ; get modphp "$p" noopts.test noopts /noopts/
stop modphp
prove modphp

# 2. PHP-FPM, no PHP module
p=$(port)
conf fpmonly "$p" event "LoadModule proxy_module $M/mod_proxy.so
LoadModule proxy_fcgi_module $M/mod_proxy_fcgi.so"
vhost "$run/fpmonly/conf/sites/fpm.conf" fpm.test "$F" "$p" "$fpmHandler
    <Directory $F>
        AllowOverride All
    </Directory>"
say ""; say "### 2. fpmonly: Apache with proxy_fcgi to PHP-FPM 8.3 and no PHP module on 127.0.0.1:$p"
for f in httpd.conf sites/fpm.conf; do say "--- B/run/fpmonly/conf/$f"; sed "s|$base|B|g" "$run/fpmonly/conf/$f" | cat -n; done
start fpmonly
for x in "root /" "top /top/" "ifphp /ifphp/"; do get fpmonly "$p" fpm.test $x; done
stop fpmonly
prove fpmonly

# 3. PHP-FPM with mod_php loaded
p=$(port)
conf fpmmodphp "$p" prefork "LoadModule php_module $M/libphp8.3.so
LoadModule proxy_module $M/mod_proxy.so
LoadModule proxy_fcgi_module $M/mod_proxy_fcgi.so"
vhost "$run/fpmmodphp/conf/sites/fpm.conf" fpm.test "$F" "$p" "$fpmHandler
    <Directory $F>
        AllowOverride All
    </Directory>"
say ""; say "### 3. fpmmodphp: Apache with mod_php loaded, the vhost handing PHP to PHP-FPM 8.3, on 127.0.0.1:$p"
for f in httpd.conf sites/fpm.conf; do say "--- B/run/fpmmodphp/conf/$f"; sed "s|$base|B|g" "$run/fpmmodphp/conf/$f" | cat -n; done
start fpmmodphp
for x in "root /" "top /top/" "ifphp /ifphp/"; do get fpmmodphp "$p" fpm.test $x; done
stop fpmmodphp
prove fpmmodphp

say ""
pid=$(cat "$run/fpm/php-fpm.pid")
kill -TERM "$pid"
for _ in $(seq 1 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
if kill -0 "$pid" 2>/dev/null; then say "STILL RUNNING: php-fpm $pid"; else say "--- stopped php-fpm8.3 pid $pid (by its pid file)"; fi
say "--- php-fpm.log"; sed "s|$base|B|g;s/^/  /" "$run/fpm/php-fpm.log"

rm -rf "$ev/raw"; mkdir -p "$ev/raw"
for c in modphp fpmonly fpmmodphp; do
  mkdir -p "$ev/raw/$c"
  cp -r "$run/$c/conf" "$run/$c/live" "$run/$c/logs" "$run/$c/includes.txt" "$run/$c/modules.txt" "$ev/raw/$c/"
done
cp -r "$run/fpm" "$ev/raw/fpm"; rm -f "$ev/raw/fpm/php-fpm.sock"
(cd "$W" && tar cf - .) | (mkdir -p "$ev/raw/www" && cd "$ev/raw/www" && tar xf -)

say ""
say "### Processes left (pgrep -a -f 'apache2|php-fpm')"
pgrep -a -f 'apache2|php-fpm' | grep -v pgrep | sed "s|$base|B|g;s/^/  /" || say "  (none)"
say "### git status of the worktree (the overlay test is not in it)"
git -C "$repo" status --short | sed 's/^/  /'
say "go test exits: ${codes[*]}"
started=()
trap - EXIT
} 2>&1 | tee "$ev/transcript.txt"
say "base folder to remove: $base" | tee -a "$ev/transcript.txt"
