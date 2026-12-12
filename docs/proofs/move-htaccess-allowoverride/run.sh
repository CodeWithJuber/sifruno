#!/usr/bin/env bash
# Live proof for the batch move-allowoverride (u01): which folder's
# .htaccess did Apache read, and which PHP line did it let the file hold,
# under each AllowOverride shape; and what does the move make of it?
#
# Three private Apache 2.4.58 configurations on loopback, one after the
# other, each with its own ServerRoot, PidFile, DefaultRuntimeDir, Mutex
# and logs, started with `apache2 -f` and stopped by the pid in its own pid
# file; one private php-fpm8.3 with its own config, pid file and socket,
# stopped the same way. Nothing in /etc is changed; no system service is
# touched; OpenLiteSpeed is not touched; ports 4570-4599 on 127.0.0.1 only.
#
#   modphp     prefork + mod_php 8.3 (Debian's php.conf handler):
#              AllowOverride and AllowOverrideList in the main server's and
#              the virtual hosts' <Directory> sections
#   unset      prefork + mod_php 8.3, no AllowOverride line anywhere
#   fpmmodphp  prefork + mod_php loaded, the vhost hands PHP to PHP-FPM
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
# evidence folder, so the pages, sockets and runtime files live in a new folder
# below /tmp, removed by its literal path after the run.
base=$(mktemp -d /tmp/u01ao-proof.XXXXXX)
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
for p in range(4570, 4600):
    s=socket.socket()
    try: s.bind(("127.0.0.1", p)); s.close(); print(p); sys.exit(0)
    except OSError: pass
sys.exit(1)'; }

index='<?php
header("Content-Type: text/plain");
echo "sapi=", PHP_SAPI, "\n";
foreach (["memory_limit", "max_input_vars", "max_execution_time", "precision", "display_errors"] as $n) {
    echo $n, "=", var_export(ini_get($n), true), "\n";
    echo $n, "@ini=", var_export(get_cfg_var($n), true), "\n";
}
'
page() { mkdir -p "$1"; printf '%s' "$index" > "$1/index.php"; chmod 755 "$1"; chmod 644 "$1/index.php"; }
ht() { page "$1"; printf '%s\n' "$2" > "$1/.htaccess"; chmod 644 "$1/.htaccess"; }

# --- the pages -------------------------------------------------------
B=$W/blog T=$W/two R=$W/three U=$W/unset F=$W/fpm
for d in "$B" "$T" "$R" "$U" "$F" "$B/deep2" "$B/list"; do page "$d"; done
ht "$B/sub" "php_value max_input_vars 3001"
ht "$B/none" "php_value max_input_vars 3002"
ht "$B/fileinfo" "php_value max_input_vars 3003"
ht "$B/optidx" "php_value max_input_vars 3004"
ht "$B/list" "php_value max_input_vars 3005"
ht "$B/list/pf" "php_flag display_errors on"
ht "$B/deep" "php_value max_input_vars 3006"
ht "$B/deep/off" "php_value max_input_vars 3007"
ht "$B/deep2/sub" "php_value max_input_vars 3009"
ht "$B/same" "php_value max_input_vars 3010"
ht "$B/same2" "php_value max_input_vars 3011"
ht "$B/rx" "php_value max_input_vars 3012"
ht "$B/rxlit" "php_value max_input_vars 3016"
ht "$B/nonfatal" "php_value max_input_vars 3014"
ht "$B/rwauth" "RewriteEngine On"
ht "$T/none" "php_value max_input_vars 3020"
ht "$T/nonedeny" "Require all denied
php_value max_input_vars 3021"
ht "$T/wild" "php_value max_input_vars 3022"
page "$T/wild/a"
ht "$T/ifdef" "php_value max_input_vars 3024"
ht "$R/bracket" "php_value max_input_vars 3023"
ht "$U/sub" "php_value max_input_vars 3030"
ht "$F/all" "php_value max_input_vars 3040"
ht "$F/fileinfo" "php_value max_input_vars 3041"
ht "$F/none" "php_value max_input_vars 3042"
runuser -u nobody -- test -r "$B/sub/index.php" || { echo "nobody may not read $W" >&2; exit 1; }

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

# conf CASE PORT EXTRA-LOADS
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
LoadModule mpm_prefork_module $M/mod_mpm_prefork.so
LoadModule authz_core_module $M/mod_authz_core.so
LoadModule mime_module $M/mod_mime.so
LoadModule dir_module $M/mod_dir.so
LoadModule php_module $M/libphp8.3.so
$3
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
modPHPHandler='# mod_php'"'"'s handler, as Debian'"'"'s mods-available/php8.3.conf sets it.
<FilesMatch ".+\.ph(?:ar|p|tml)$">
    SetHandler application/x-httpd-php
</FilesMatch>'
fpmHandler="    <FilesMatch \"\\.php\$\">
        SetHandler \"proxy:unix:$run/fpm/php-fpm.sock|fcgi://localhost\"
    </FilesMatch>"
# The stock main server: AllowOverride None for / and the web root.
stockDirs="<Directory />
    AllowOverride None
    Require all denied
</Directory>
<Directory $W>
    AllowOverride None
    Require all granted
</Directory>"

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
    go test -count=1 -v -overlay "$ev/overlay.json" -run 'TestZZU01AllowOverrideProof' ./internal/hostaccounts 2>&1) |
    sed "s|$base|B|g" | grep -v -E '^(=== RUN|=== CONT|=== PAUSE)' | sed -E 's/^ +zz_u01_proof_test.go:[0-9]+: ?//'
  local code=${PIPESTATUS[0]}
  set -e
  say "go test exit ($1): $code"
  codes+=("$1=$code")
}
codes=()
printf '{"Replace":{"%s":"%s"}}\n' "$repo/internal/hostaccounts/zz_u01_proof_test.go" "$ev/zz_u01_proof_test.go" > "$ev/overlay.json"
show() { # CASE FILES...
  local c=$1; shift
  for f in "$@"; do say "--- B/run/$c/conf/$f"; sed "s|$base|B|g" "$run/$c/conf/$f" | cat -n; done
}

{
trap cleanup EXIT
say "## AllowOverride and a folder's .htaccess PHP lines: what Apache read, and what the move makes of it"
say "date: $(date -u +%FT%TZ)"
say "commit: $(git -C "$repo" rev-parse --short HEAD) + working tree ($(git -C "$repo" status --short | wc -l) changed files)"
for f in internal/sitesource/apacheoverride.go internal/sitesource/apachefolderphp.go internal/sitesource/apachemain.go internal/sitesource/apache.go internal/sitesource/discover.go internal/hostaccounts/migrate_server.go; do
  say "  sha256 $f $(sha256sum "$repo/$f" | cut -c1-16)"
done
say "  $(apache2 -v | sed -n 1p); libapache2-mod-php8.3 $(dpkg-query -W -f '${Version}' libapache2-mod-php8.3); php8.3-fpm $(dpkg-query -W -f '${Version}' php8.3-fpm)"
say "B = the run's folder below /tmp (removed by its literal path after the run); W = B/www"
say ""
for f in $(cd "$W" && find . -name .htaccess | sort); do say "--- W/${f#./}"; sed "s|$base|B|g" "$W/$f" | cat -n; done

# 1. mod_php, AllowOverride in the main server and the virtual hosts
p=$(port)
conf modphp "$p" "LoadModule rewrite_module $M/mod_rewrite.so"
printf '%s\n' "$modPHPHandler" > "$run/modphp/conf/conf.d/php.conf"
cat > "$run/modphp/conf/conf.d/dirs.conf" <<C
$stockDirs
# A deeper section of the main server's goes over the virtual host's.
<Directory $B/deep2>
    AllowOverride None
</Directory>
# For the same folder the virtual host's goes over the main server's.
<Directory $B/same>
    AllowOverride None
</Directory>
<Directory $B/same2>
    AllowOverride All
</Directory>
# The folders the virtual host's regular expressions name.
<Directory $B/rx>
    AllowOverride None
</Directory>
<Directory $B/rxlit>
    AllowOverride None
</Directory>
# A path with a wildcard, matched part by part.
<Directory $W/*/wild>
    AllowOverride All
</Directory>
# A condition that does not hold (no -D U01_NEVER).
<IfDefine U01_NEVER>
    <Directory $T/ifdef>
        AllowOverride All
    </Directory>
</IfDefine>
# A path the move does not match.
<Directory "$R/[b]racket">
    AllowOverride All
</Directory>
C
vhost "$run/modphp/conf/sites/blog.conf" blog.test "$B" "$p" "    <Directory $B>
        AllowOverride All
    </Directory>
    <Directory $B/none>
        AllowOverride None
    </Directory>
    <Directory $B/fileinfo>
        AllowOverride FileInfo
    </Directory>
    <Directory $B/optidx>
        AllowOverride Options=Indexes
    </Directory>
    <Directory $B/list>
        AllowOverride None
        AllowOverrideList php_value
    </Directory>
    <Directory $B/deep/off>
        AllowOverride None
    </Directory>
    <Directory $B/same>
        AllowOverride All
    </Directory>
    <Directory $B/same2>
        AllowOverride None
    </Directory>
    <DirectoryMatch \"^$B/rx/\">
        AllowOverride All
        php_value precision 9
    </DirectoryMatch>
    <Directory ~ \"^$B/rxlit/\">
        AllowOverride All
        php_value precision 10
    </Directory>
    <Directory $B/nonfatal>
        AllowOverride FileInfo Nonfatal=Override
    </Directory>
    <Directory $B/rwauth>
        AllowOverride AuthConfig
    </Directory>"
vhost "$run/modphp/conf/sites/two.conf" two.test "$T" "$p" ""
vhost "$run/modphp/conf/sites/three.conf" three.test "$R" "$p" ""
say ""; say "### 1. modphp: Apache with mod_php 8.3 on 127.0.0.1:$p"
show modphp httpd.conf conf.d/php.conf conf.d/dirs.conf sites/blog.conf sites/two.conf sites/three.conf
start modphp
for x in "root /" "sub /sub/" "none /none/" "fileinfo /fileinfo/" "optidx /optidx/" "list /list/" "list-pf /list/pf/" "deep /deep/" "deep-off /deep/off/" "deep2-sub /deep2/sub/" "same /same/" "same2 /same2/" "rx /rx/" "rxlit /rxlit/" "nonfatal /nonfatal/" "rwauth /rwauth/"; do get modphp "$p" blog.test $x; done
for x in "root /" "none /none/" "nonedeny /nonedeny/" "wild /wild/" "wild-a /wild/a/" "ifdef /ifdef/"; do get modphp "$p" two.test $x; done
for x in "root /" "bracket /bracket/"; do get modphp "$p" three.test $x; done
stop modphp
prove modphp

# 2. no AllowOverride anywhere
p=$(port)
conf unset "$p" ""
printf '%s\n' "$modPHPHandler" > "$run/unset/conf/conf.d/php.conf"
printf '<Directory />\n    Require all granted\n</Directory>\n' > "$run/unset/conf/conf.d/dirs.conf"
vhost "$run/unset/conf/sites/unset.conf" unset.test "$U" "$p" ""
say ""; say "### 2. unset: Apache with mod_php 8.3 and no AllowOverride line, on 127.0.0.1:$p"
show unset httpd.conf conf.d/php.conf conf.d/dirs.conf sites/unset.conf
start unset
for x in "root /" "sub /sub/"; do get unset "$p" unset.test $x; done
stop unset
prove unset

# 3. PHP-FPM with mod_php loaded
say ""; say "### PHP-FPM 8.3 (private)"
/usr/sbin/php-fpm8.3 -y "$run/fpm/php-fpm.conf"
started+=("$run/fpm/php-fpm.pid")
for _ in $(seq 1 50); do [ -S "$run/fpm/php-fpm.sock" ] && [ -s "$run/fpm/php-fpm.pid" ] && break; sleep 0.1; done
say "--- started php-fpm8.3: pid $(cat "$run/fpm/php-fpm.pid") from B/run/fpm/php-fpm.pid, socket B/run/fpm/php-fpm.sock"
p=$(port)
conf fpmmodphp "$p" "LoadModule proxy_module $M/mod_proxy.so
LoadModule proxy_fcgi_module $M/mod_proxy_fcgi.so"
printf '%s\n' "$stockDirs" > "$run/fpmmodphp/conf/conf.d/dirs.conf"
vhost "$run/fpmmodphp/conf/sites/fpm.conf" fpm.test "$F" "$p" "$fpmHandler
    <Directory $F>
        AllowOverride All
    </Directory>
    <Directory $F/fileinfo>
        AllowOverride FileInfo
    </Directory>
    <Directory $F/none>
        AllowOverride None
    </Directory>"
say ""; say "### 3. fpmmodphp: Apache with mod_php loaded, the vhost handing PHP to PHP-FPM 8.3, on 127.0.0.1:$p"
show fpmmodphp httpd.conf conf.d/dirs.conf sites/fpm.conf
start fpmmodphp
for x in "root /" "all /all/" "fileinfo /fileinfo/" "none /none/"; do get fpmmodphp "$p" fpm.test $x; done
stop fpmmodphp
prove fpmmodphp

say ""
pid=$(cat "$run/fpm/php-fpm.pid")
kill -TERM "$pid"
for _ in $(seq 1 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
if kill -0 "$pid" 2>/dev/null; then say "STILL RUNNING: php-fpm $pid"; else say "--- stopped php-fpm8.3 pid $pid (by its pid file)"; fi
say "--- php-fpm.log"; sed "s|$base|B|g;s/^/  /" "$run/fpm/php-fpm.log"

say ""
say "### apache2 or php-fpm processes left that name the run's folder"
pgrep -a -f "$base" | grep -E 'apache2|php-fpm' | sed "s|$base|B|g;s/^/  /" || say "  (none)"
say "### git status of the worktree (the overlay test is not in it)"
git -C "$repo" status --short | sed 's/^/  /'
say "go test exits: ${codes[*]}"
started=()
trap - EXIT
} 2>&1 | tee "$ev/transcript.raw.txt"
say "base folder to remove: $base"
