#!/usr/bin/env bash
# Live proof (batch 11, u03-modphp-folders): the PHP settings Apache with
# mod_php gave single folders below a site's DocumentRoot, from the
# virtual host's <Directory> sections (two for one folder, a php_admin
# line, a php_value under a lock, <IfModule> sections that hold and one
# that does not), the folders' .htaccess files (over the <Directory> lines,
# under a lock, in <IfModule>, <IfModule !...> and <Files>), php_flag
# engine off in /uploads and engine on below it, a php_admin line in a
# .htaccess (Apache refuses it), a <DirectoryMatch> and a main-server
# <Directory> for a folder (both stay notes), on a private Apache 2.4.58
# with mod_php 8.3.6. Nothing in /etc is changed; the system's apache2
# service is not touched. Apache runs with `apache2 -f` on its own
# ServerRoot, PidFile, DefaultRuntimeDir, Mutex and logs and a free
# loopback port, and is stopped by the pid in its own pid file. Modelled
# on b10-u02-evidence/run.sh.
#
#   bash run.sh REPO RUN WWW EVIDENCE
#
# RUN holds the configuration, pid file and logs; WWW the pages, which
# Apache's children (user nobody) must be able to enter, so it is a new
# folder below /tmp; EVIDENCE gets the transcript and the raw answers.
set -euo pipefail
repo=$(realpath "${1:?repo}")
run=$(realpath -m "${2:?run folder}")
W=$(realpath -m "${3:?www folder}")
ev=$(realpath -m "${4:?evidence folder}")
here=$(cd "$(dirname "$0")" && pwd)
M=/usr/lib/apache2/modules
for d in "$run" "$W"; do
  if [ -e "$d" ] && [ -n "$(ls -A "$d")" ]; then echo "$d is not empty" >&2; exit 1; fi
done
dst=$repo/internal/sitesource/zz_folderphp_proof_test.go
[ ! -e "$dst" ] || { echo "$dst is there already" >&2; exit 1; }
D=$W/www/blog/public
mkdir -p "$run/conf/mods" "$run/conf/conf.d" "$run/conf/sites" "$run/run" "$run/logs" "$ev"
mkdir -p "$D/sub/deep" "$D/uploads/keep" "$D/adminhtaccess" "$D/other" "$W/plain"
chmod 755 "$W" "$W/www" "$W/www/blog" "$D" "$D/sub" "$D/sub/deep" "$D/uploads" "$D/uploads/keep" "$D/adminhtaccess" "$D/other" "$W/plain"
runuser -u nobody -- test -x "$D/sub/deep" || { echo "nobody may not enter $W" >&2; exit 1; }
cleanup() {
  set +e
  rm -f "$dst"
  [ -f "$run/run/httpd.pid" ] && kill -TERM "$(cat "$run/run/httpd.pid")" 2>/dev/null
}
trap cleanup EXIT
umask 022
say() { printf '%s\n' "$*"; }

index='<?php
header("Content-Type: text/plain");
foreach (["memory_limit", "upload_max_filesize", "post_max_size", "max_input_vars", "max_execution_time", "max_input_nesting_level", "max_file_uploads", "max_input_time", "default_socket_timeout", "display_errors", "session.cookie_lifetime", "session.gc_maxlifetime", "pcre.recursion_limit"] as $n) {
    echo $n, "=", var_export(ini_get($n), true), "\n";
}
'
for d in "$D" "$D/sub" "$D/sub/deep" "$D/uploads" "$D/uploads/keep" "$D/adminhtaccess" "$D/other" "$W/plain"; do
  printf '%s' "$index" > "$d/index.php"
  chmod 644 "$d/index.php"
done
cat > "$D/sub/.htaccess" <<'H'
# Applied after the <Directory> sections for /sub.
php_value max_input_vars 2500
php_value session.cookie_lifetime 600
H
cat > "$D/sub/deep/.htaccess" <<'H'
php_value memory_limit 96M
# Locked by php_admin_value in <Directory .../sub>: does nothing.
php_value upload_max_filesize 8M
php_flag display_errors on
<IfModule mod_php.c>
    php_value max_input_time 120
</IfModule>
<IfModule !mod_php.c>
    php_value max_input_time 5
</IfModule>
<Files nothere.php>
    php_value max_input_time 7
</Files>
H
cat > "$D/uploads/keep/.htaccess" <<'H'
php_flag engine on
php_value memory_limit 64M
H
cat > "$D/adminhtaccess/.htaccess" <<'H'
# Apache refuses php_admin_value in a .htaccess: every request here is 500.
php_admin_value memory_limit 512M
H
chmod 644 "$D/sub/.htaccess" "$D/sub/deep/.htaccess" "$D/uploads/keep/.htaccess" "$D/adminhtaccess/.htaccess"

p=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
cat > "$run/conf/httpd.conf" <<C
ServerRoot $run/conf
ServerName localhost
Listen 127.0.0.1:$p
PidFile $run/run/httpd.pid
DefaultRuntimeDir $run/run
Mutex file:$run/run default
ErrorLog $run/logs/error.log
LogLevel warn
User nobody
Group nogroup
StartServers 1
MinSpareServers 1
MaxSpareServers 2
LoadModule mpm_prefork_module $M/mod_mpm_prefork.so
LoadModule authz_core_module $M/mod_authz_core.so
LoadModule mime_module $M/mod_mime.so
LoadModule dir_module $M/mod_dir.so
TypesConfig /etc/mime.types
DirectoryIndex index.php
IncludeOptional mods/*.load
IncludeOptional conf.d/*.conf
IncludeOptional sites/*.conf
C
printf 'LoadModule php_module %s/libphp8.3.so\n' "$M" > "$run/conf/mods/php8.3.load"
cat > "$run/conf/conf.d/php.conf" <<'C'
# mod_php's handler, as Debian's php8.3.conf sets it.
<FilesMatch ".+\.ph(?:ar|p|tml)$">
    SetHandler application/x-httpd-php
</FilesMatch>
C
cat > "$run/conf/conf.d/admin.conf" <<C
# The main server's <Directory> for a folder below the site's
# DocumentRoot: this unit leaves it a note (apachemain.go untouched).
<Directory $D/sub>
    php_value pcre.recursion_limit 4444
</Directory>
C
cat > "$run/conf/sites/blog.conf" <<C
<VirtualHost 127.0.0.1:$p>
    ServerName blog.test
    DocumentRoot $D
    php_value memory_limit 160M
    php_admin_value max_execution_time 45
    php_value max_input_vars 1500
    <Directory $D>
        AllowOverride All
        php_value post_max_size 41M
    </Directory>
    <Directory $D/sub>
        php_value memory_limit 256M
        php_admin_value upload_max_filesize 32M
        php_value max_input_vars 2000
        php_value max_execution_time 90
        <IfModule mod_php.c>
            php_value max_input_nesting_level 77
        </IfModule>
        <IfModule mod_php7.c>
            php_value max_file_uploads 7
        </IfModule>
    </Directory>
    <Directory $D/sub>
        php_value memory_limit 300M
    </Directory>
    <Directory $D/sub/deep>
        php_value default_socket_timeout 66
    </Directory>
    <Directory $D/uploads>
        php_flag engine off
    </Directory>
    <DirectoryMatch "^$D/sub/deep">
        php_value session.gc_maxlifetime 999
    </DirectoryMatch>
</VirtualHost>
C
# A site with no PHP lines of its own, below no section of the main
# server's, for php.ini's own values.
cat > "$run/conf/sites/plain.conf" <<C
<VirtualHost 127.0.0.1:$p>
    ServerName plain.test
    DocumentRoot $W/plain
</VirtualHost>
C

{
say "## mod_php's PHP settings for single folders in what a move carries (live Apache + mod_php)"
say "date: $(date -u +%FT%TZ)"
say "commit: $(git -C "$repo" rev-parse --short HEAD) + working tree ($(git -C "$repo" status --short | wc -l) changed files; sha256 of internal/htaccess/folderphp.go $(sha256sum "$repo/internal/htaccess/folderphp.go" | cut -c1-16), internal/sitesource/apachefolderphp.go $(sha256sum "$repo/internal/sitesource/apachefolderphp.go" | cut -c1-16), internal/sitesource/apache.go $(sha256sum "$repo/internal/sitesource/apache.go" | cut -c1-16))"
say "  $(apache2 -v | sed -n 1p)"
say "  $(php -v | sed -n 1p) (mod_php is libapache2-mod-php8.3, $(dpkg-query -W -f '${Version}' libapache2-mod-php8.3 2>/dev/null))"
say "R = run folder (conf/run/logs), W = $W (pages; Apache's children run as nobody)"
say ""
for f in "$run/conf/httpd.conf" "$run/conf/conf.d/php.conf" "$run/conf/conf.d/admin.conf" "$run/conf/sites/blog.conf" "$run/conf/sites/plain.conf" "$D/sub/.htaccess" "$D/sub/deep/.htaccess" "$D/uploads/keep/.htaccess" "$D/adminhtaccess/.htaccess"; do
  say "--- $(printf '%s' "$f" | sed "s|$run|R|;s|$W|W|")"; sed "s|$run|R|g;s|$W|W|g" "$f" | cat -n
done
say ""
say "--- apache2 -t"
apache2 -f "$run/conf/httpd.conf" -t 2>&1 | sed "s|$run|R|g;s/^/  /"
apache2 -f "$run/conf/httpd.conf" -t -D DUMP_INCLUDES > "$run/includes.txt" 2>/dev/null
apache2 -f "$run/conf/httpd.conf" -M > "$run/modules.txt" 2>/dev/null
apache2 -f "$run/conf/httpd.conf" -k start
for _ in $(seq 1 50); do [ -s "$run/run/httpd.pid" ] && break; sleep 0.1; done
say "--- started: pid $(cat "$run/run/httpd.pid") (from R/run/httpd.pid), listening on 127.0.0.1:$p"
mkdir -p "$run/live"
for f in "" sub sub/deep uploads uploads/keep adminhtaccess other; do
  name=${f:-root}; name=${name//\//-}
  code=$(curl -sS --max-time 5 -o "$run/live/$name.txt" -w '%{http_code}' -H "Host: blog.test" "http://127.0.0.1:$p/${f:+$f/}index.php")
  printf '%s\n' "$code" > "$run/live/$name.status"
  say "--- GET blog.test /${f:+$f/}index.php: HTTP $code"; sed 's/^/  /' "$run/live/$name.txt" | head -20
done
curl -sS --max-time 5 -H "Host: plain.test" "http://127.0.0.1:$p/index.php" > "$run/live/plain.txt"
say "--- GET plain.test /index.php (php.ini's own values: no PHP line holds there)"; sed 's/^/  /' "$run/live/plain.txt"
say "--- error.log"; sed "s|$run|R|g;s|$W|W|g;s/^/  /" "$run/logs/error.log"
pid=$(cat "$run/run/httpd.pid")
kill -TERM "$pid"
for _ in $(seq 1 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
if kill -0 "$pid" 2>/dev/null; then say "still running: $pid"; else say "--- stopped $pid (by R/run/httpd.pid)"; fi
rm -rf "$ev/raw" "$ev/conf" "$ev/www"
mkdir -p "$ev/raw" "$ev/www"
cp "$run/includes.txt" "$run/modules.txt" "$ev/raw/"
cp -r "$run/live" "$ev/raw/live"
cp -r "$run/conf" "$ev/conf"
(cd "$W" && find . -name .htaccess -o -name index.php | sort) > "$ev/www/files.txt"
for f in sub/.htaccess sub/deep/.htaccess uploads/keep/.htaccess adminhtaccess/.htaccess; do
  mkdir -p "$ev/www/$(dirname "$f")"; cp "$D/$f" "$ev/www/$f"
done

say ""
say "### What the move's code makes of the same files (internal/sitesource, temporary zz_folderphp_proof_test.go)"
cp "$here/folderphp_proof_test.go.txt" "$dst"
set +e
(cd "$repo" && PROOF_RUN=$run PROOF_WWW=$W GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} go test -count=1 -v -run 'TestZZFolderPHPProof' ./internal/sitesource 2>&1) |
  sed "s|$run|R|g;s|$W|W|g" | grep -v -E '^(=== RUN|=== CONT|=== PAUSE)' | sed -E 's/^ +zz_folderphp_proof_test.go:[0-9]+: //'
code=${PIPESTATUS[0]}
set -e
rm -f "$dst"
say "--- removed the temporary test: $( [ -e "$dst" ] && echo STILL THERE || echo gone)"
say "git status of the worktree:"; git -C "$repo" status --short | sed 's/^/  /'

say ""
say "### Processes left"
say "\$ pgrep -a -f apache2"
pgrep -a -f apache2 | sed "s|$run|R|g;s/^/  /" || say "  (none)"
say "go test exit: $code"
} 2>&1 | tee "$ev/transcript.txt"
