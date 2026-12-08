#!/usr/bin/env bash
# Live proof (batch 10, u02-apache-define): Apache's Define variables in a
# virtual host's DocumentRoot, ServerName and ServerAlias, its <Directory>
# paths and their PHP lines, a main-server <Directory> path and a handler
# line, with a redefinition, an UnDefine, a Define in an <IfModule> Apache
# skips, a Define inside a <Directory>, a variable in a Define's value, a
# name in other case, and a variable used before its Define, on a private
# Apache 2.4.58 with mod_php 8.3.6. Nothing in /etc is changed; the
# system's apache2 service is not touched. Apache runs with `apache2 -f` on
# its own ServerRoot, PidFile, DefaultRuntimeDir, Mutex and logs and a free
# loopback port, and is stopped by the pid in its own pid file. Modelled on
# docs/proofs/server-move-modphp-notes/vhostdir-clean-run.sh.
#
#   bash define-run.sh REPO RUN WWW EVIDENCE
#
# The defaults are Ubuntu's (the first run). On AlmaLinux 9 with Remi's
# mod_php the same script ran with
#   PROOF_APACHE=httpd PROOF_MODULES=/usr/lib64/httpd/modules
#   PROOF_PHPSO=libphp.so PROOF_GROUP=nobody PROOF_UNIXD=1
# (RHEL builds mod_unixd as a module to load, and has no group nogroup).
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
A=${PROOF_APACHE:-apache2}
M=${PROOF_MODULES:-/usr/lib/apache2/modules}
PHPSO=${PROOF_PHPSO:-libphp8.3.so}
GRP=${PROOF_GROUP:-nogroup}
for d in "$run" "$W"; do
  if [ -e "$d" ] && [ -n "$(ls -A "$d")" ]; then echo "$d is not empty" >&2; exit 1; fi
done
dst=$repo/internal/sitesource/zz_define_proof_test.go
[ ! -e "$dst" ] || { echo "$dst is there already" >&2; exit 1; }
mkdir -p "$run/conf/mods" "$run/conf/conf.d" "$run/conf/sites" "$run/run" "$run/logs" "$ev"
mkdir -p "$W/www/blog/public/sub" "$W/plain"
chmod 755 "$W" "$W/www" "$W/www/blog" "$W/www/blog/public" "$W/www/blog/public/sub" "$W/plain"
runuser -u nobody -- test -x "$W/www/blog/public/sub" || { echo "nobody may not enter $W" >&2; exit 1; }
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
echo "DOCUMENT_ROOT=", var_export($_SERVER["DOCUMENT_ROOT"], true), "\n";
foreach (["memory_limit", "max_input_vars", "max_file_uploads", "post_max_size", "upload_max_filesize", "default_socket_timeout", "user_agent", "max_input_nesting_level", "max_input_time"] as $n) {
    echo $n, "=", var_export(ini_get($n), true), "\n";
}
'
printf '%s' "$index" > "$W/www/blog/public/index.php"
printf '%s' "$index" > "$W/www/blog/public/sub/index.php"
printf '%s' "$index" > "$W/plain/index.php"
chmod 644 "$W/www/blog/public/index.php" "$W/www/blog/public/sub/index.php" "$W/plain/index.php"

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
Group $GRP
StartServers 1
MinSpareServers 1
MaxSpareServers 2
Define WEB $W/www
LoadModule mpm_prefork_module $M/mod_mpm_prefork.so
$( [ -n "${PROOF_UNIXD:-}" ] && echo "LoadModule unixd_module $M/mod_unixd.so" )
LoadModule authz_core_module $M/mod_authz_core.so
LoadModule mime_module $M/mod_mime.so
LoadModule dir_module $M/mod_dir.so
TypesConfig /etc/mime.types
DirectoryIndex index.php
IncludeOptional mods/*.load
IncludeOptional conf.d/*.conf
IncludeOptional sites/*.conf
# Read after the sites: the virtual host's \${LATE} came before it.
Define LATE late-agent
C
printf 'LoadModule php_module %s/%s\n' "$M" "$PHPSO" > "$run/conf/mods/php.load"
cat > "$run/conf/conf.d/00-defines.conf" <<'C'
Define BLOGNAME blog.test
# A variable in a Define's value, put in as Apache reads the line.
Define SITE ${WEB}/blog
Define DOCROOT ${SITE}/public
# A second Define: the last one read before the line holds.
Define MEM 150M
Define MEM 160M
# Used as ${MIXED}: the name's case does not count.
Define Mixed 4444
Define GONE 7
UnDefine GONE
Define PHPHANDLER application/x-httpd-php
# rewrite_module is not loaded: Apache skips this section, Define and all.
<IfModule rewrite_module>
    Define MEM 999M
</IfModule>
C
cat > "$run/conf/conf.d/php.conf" <<'C'
# mod_php's handler, as Debian's php8.3.conf sets it, named by a variable.
<FilesMatch ".+\.ph(?:ar|p|tml)$">
    SetHandler ${PHPHANDLER}
</FilesMatch>
C
cat > "$run/conf/conf.d/admin.conf" <<'C'
# The main server's <Directory> for the folder above the DocumentRoot,
# named by a variable; a Define inside it holds everywhere after it.
<Directory ${SITE}>
    php_value upload_max_filesize 30M
    Define NESTED 13
</Directory>
# GONE was taken away: Apache keeps ${GONE} as written.
php_value max_input_time ${GONE}
C
cat > "$run/conf/sites/blog.conf" <<C
<VirtualHost 127.0.0.1:$p>
    ServerName \${BLOGNAME}
    ServerAlias www.\${BLOGNAME}
    DocumentRoot \${DOCROOT}
    php_value post_max_size 41M
    <Directory \${DOCROOT}>
        php_value memory_limit \${MEM}
        php_value max_input_vars \${MIXED}
        php_value max_file_uploads \${NESTED}
        php_value user_agent \${LATE}
        php_value max_input_nesting_level \${GONE}
    </Directory>
    <Directory \${SITE}/public/sub>
        php_value default_socket_timeout 66
    </Directory>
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
say "## Apache's Define variables in what a move carries (live Apache + mod_php)"
say "date: $(date -u +%FT%TZ)"
if git -C "$repo" rev-parse --git-dir >/dev/null 2>&1; then say "commit: $(git -C "$repo" rev-parse --short HEAD) ($(git -C "$repo" status --short | wc -l) changed files; sha256 of internal/sitesource/apachemain.go $(sha256sum "$repo/internal/sitesource/apachemain.go" | cut -c1-16))"; else say "code: ${PROOF_LABEL:-an export} (sha256 of internal/sitesource/apachemain.go $(sha256sum "$repo/internal/sitesource/apachemain.go" | cut -c1-16))"; fi
say "  $("$A" -v | sed -n 1p) on $(. /etc/os-release; echo "$PRETTY_NAME")"
say "  $(php -v | sed -n 1p) (mod_php is $M/$PHPSO, from $( { dpkg -S "$M/$PHPSO" 2>/dev/null | cut -d: -f1 | grep . ; } || rpm -qf "$M/$PHPSO" 2>/dev/null || echo "no package"))"
say "R = run folder (conf/run/logs), W = $W (pages; Apache's children run as nobody)"
say ""
for f in "$run/conf/httpd.conf" "$run/conf/conf.d/00-defines.conf" "$run/conf/conf.d/php.conf" "$run/conf/conf.d/admin.conf" "$run/conf/sites/blog.conf" "$run/conf/sites/plain.conf"; do
  say "--- ${f#"$run"/}"; sed "s|$run|R|g" "$f"
done
say ""
say "--- $A -t (AH00111 is Apache keeping a variable it has no value for as written)"
"$A" -f "$run/conf/httpd.conf" -t 2>&1 | sed "s|$run|R|g;s/^/  /"
"$A" -f "$run/conf/httpd.conf" -t -D DUMP_INCLUDES > "$run/includes.txt" 2>/dev/null
"$A" -f "$run/conf/httpd.conf" -M > "$run/modules.txt" 2>/dev/null
say "--- $A -S (the names as Apache read them, and its Define lines at the end)"
"$A" -f "$run/conf/httpd.conf" -S 2>&1 | sed "s|$run|R|g;s/^/  /"
"$A" -f "$run/conf/httpd.conf" -k start
for _ in $(seq 1 50); do [ -s "$run/run/httpd.pid" ] && break; sleep 0.1; done
say "--- started: pid $(cat "$run/run/httpd.pid") (from R/run/httpd.pid), listening on 127.0.0.1:$p"
curl -sS --max-time 5 -H "Host: blog.test" "http://127.0.0.1:$p/index.php" > "$run/live-root.txt"
curl -sS --max-time 5 -H "Host: www.blog.test" "http://127.0.0.1:$p/sub/index.php" > "$run/live-sub.txt"
curl -sS --max-time 5 -H "Host: plain.test" "http://127.0.0.1:$p/index.php" > "$run/live-plain.txt"
say "--- GET blog.test /index.php (a page at the DocumentRoot: what PHP applied)"; sed 's/^/  /' "$run/live-root.txt"
say "--- GET www.blog.test /sub/index.php (the alias, a page below the DocumentRoot)"; sed 's/^/  /' "$run/live-sub.txt"
say "--- GET plain.test /index.php (php.ini's own values: no PHP line holds there)"; sed 's/^/  /' "$run/live-plain.txt"
say "--- error.log"; sed "s|$run|R|g;s/^/  /" "$run/logs/error.log"
pid=$(cat "$run/run/httpd.pid")
kill -TERM "$pid"
for _ in $(seq 1 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
if kill -0 "$pid" 2>/dev/null; then say "still running: $pid"; else say "--- stopped $pid (by R/run/httpd.pid)"; fi
mkdir -p "$ev/raw"
cp "$run/includes.txt" "$run/modules.txt" "$run/live-root.txt" "$run/live-sub.txt" "$run/live-plain.txt" "$ev/raw/"
rm -rf "$ev/conf"
cp -r "$run/conf" "$ev/conf"

say ""
say "### What the move's code makes of the same files (internal/sitesource, temporary zz_define_proof_test.go)"
cp "$here/define_proof_test.go.txt" "$dst"
set +e
(cd "$repo" && PROOF_RUN=$run PROOF_WWW=$W GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} go test -count=1 -v -run 'TestZZDefineProof' ./internal/sitesource 2>&1) |
  sed "s|$run|R|g" | grep -v -E '^(=== RUN|=== CONT|=== PAUSE)' | sed -E 's/^ +zz_define_proof_test.go:[0-9]+: //'
code=${PIPESTATUS[0]}
set -e
rm -f "$dst"
say "--- removed the temporary test: $( [ -e "$dst" ] && echo STILL THERE || echo gone)"
if git -C "$repo" rev-parse --git-dir >/dev/null 2>&1; then say "git status of the worktree:"; git -C "$repo" status --short | sed 's/^/  /'; fi

say ""
say "### Processes left"
say "\$ pgrep -a -x $A"
pgrep -a -x "$A" | sed 's/^/  /' || say "  (none)"
say "go test exit: $code"
} 2>&1 | tee "$ev/transcript.txt"
