#!/usr/bin/env bash
# Live proof (batch 8, server-move-modphp-version): a virtual host's own <Directory>
# sections for "/" and the folders above its DocumentRoot, at it and below
# it, beside the main server's <Directory> sections, on a private Apache
# 2.4.58 with mod_php 8.3.6. Nothing in /etc is changed; the system's
# apache2 service is not touched. Apache runs with `apache2 -f` on its own
# ServerRoot, PidFile, DefaultRuntimeDir, Mutex and logs and a free
# loopback port, and is stopped by the pid in its own pid file.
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
dst=$repo/internal/sitesource/zz_vhostdir_proof_test.go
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
$try = ["memory_limit" => "400M", "max_execution_time" => "35", "display_errors" => "1", "default_socket_timeout" => "45", "session.gc_maxlifetime" => "1003"];
foreach (["max_input_vars", "default_socket_timeout", "max_execution_time", "max_input_nesting_level", "display_errors", "post_max_size", "session.gc_maxlifetime", "max_file_uploads", "memory_limit", "max_input_time", "upload_max_filesize", "pcre.backtrack_limit", "pcre.recursion_limit", "session.cookie_lifetime", "error_reporting", "html_errors"] as $n) {
    $line = $n . "=" . var_export(ini_get($n), true);
    if (isset($try[$n])) {
        $line .= " ini_set=" . (ini_set($n, $try[$n]) === false ? "refused" : "took");
    }
    echo $line, "\n";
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
# The main server's <Directory> sections: one for the same folder as a
# virtual host's (depth 4 with Apache's trailing slash), one deeper.
cat > "$run/conf/conf.d/admin.conf" <<C
<Directory $W/www>
    php_value max_input_vars 2001
    php_value default_socket_timeout 71
    php_admin_value max_execution_time 31
</Directory>
<Directory $W/www/blog>
    php_value max_input_nesting_level 61
    php_flag display_errors on
</Directory>
C
cat > "$run/conf/sites/blog.conf" <<C
<VirtualHost 127.0.0.1:$p>
    ServerName blog.test
    DocumentRoot $W/www/blog/public
    php_value post_max_size 41M
    php_value session.gc_maxlifetime 1001
    <Directory />
        php_value session.gc_maxlifetime 1002
        php_admin_flag display_errors off
    </Directory>
    <Directory $W/www/blog/public/sub>
        php_value max_file_uploads 5
    </Directory>
    <Directory $W/www/blog/public>
        php_value memory_limit 300M
        php_value max_input_time 51
    </Directory>
    <Directory $W/www/>
        php_value max_input_vars 2002
        php_value max_input_nesting_level 62
        php_admin_value memory_limit 200M
        php_value max_input_time 52
    </Directory>
    <Directory $W/www/blog>
        php_value post_max_size 42M
        php_value default_socket_timeout 72
        php_value max_execution_time 32
        php_admin_value upload_max_filesize 22M
    </Directory>
    <Directory $W>
        php_value upload_max_filesize 21M
    </Directory>
    <IfModule mod_php.c>
        <Directory $W>
            php_value pcre.backtrack_limit 100003
        </Directory>
    </IfModule>
    <IfModule mod_php7.c>
        <Directory $W>
            php_value pcre.recursion_limit 100004
        </Directory>
    </IfModule>
    <Directory $W/www/bl*>
        php_value session.cookie_lifetime 81
    </Directory>
    <DirectoryMatch "^$W/www/blog">
        php_value error_reporting 4
    </DirectoryMatch>
    <Directory $W/www//>
        php_flag html_errors off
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
say "## A virtual host's own <Directory> PHP lines for folders above its DocumentRoot (live Apache + mod_php)"
say "date: $(date -u +%FT%TZ)"
if git -C "$repo" rev-parse --git-dir >/dev/null 2>&1; then say "commit: $(git -C "$repo" rev-parse --short HEAD) ($(git -C "$repo" status --short | wc -l) changed files; sha256 of internal/sitesource/apache.go $(sha256sum "$repo/internal/sitesource/apache.go" | cut -c1-16))"; else say "code: ${PROOF_LABEL:-an export} (sha256 of internal/sitesource/apache.go $(sha256sum "$repo/internal/sitesource/apache.go" | cut -c1-16))"; fi
say "  $(apache2 -v | sed -n 1p)"
say "  $(php -v | sed -n 1p) (mod_php is libapache2-mod-php8.3, $(dpkg-query -W -f '${Version}' libapache2-mod-php8.3 2>/dev/null))"
say "R = run folder (conf/run/logs), W = $W (pages; Apache's children run as nobody)"
say ""
for f in "$run/conf/conf.d/php.conf" "$run/conf/conf.d/admin.conf" "$run/conf/sites/blog.conf" "$run/conf/sites/plain.conf"; do
  say "--- ${f#"$run"/}"; sed "s|$run|R|g" "$f"
done
say ""
say "--- apache2 -t"
apache2 -f "$run/conf/httpd.conf" -t 2>&1 | sed "s|$run|R|g;s/^/  /"
apache2 -f "$run/conf/httpd.conf" -t -D DUMP_INCLUDES > "$run/includes.txt" 2>&1
apache2 -f "$run/conf/httpd.conf" -M > "$run/modules.txt" 2>/dev/null
say "--- apache2 -S"
apache2 -f "$run/conf/httpd.conf" -S 2>&1 | sed "s|$run|R|g;s/^/  /"
apache2 -f "$run/conf/httpd.conf" -k start
for _ in $(seq 1 50); do [ -s "$run/run/httpd.pid" ] && break; sleep 0.1; done
say "--- started: pid $(cat "$run/run/httpd.pid") (from R/run/httpd.pid), listening on 127.0.0.1:$p"
curl -sS --max-time 5 -H "Host: blog.test" "http://127.0.0.1:$p/index.php" > "$run/live-root.txt"
curl -sS --max-time 5 -H "Host: blog.test" "http://127.0.0.1:$p/sub/index.php" > "$run/live-sub.txt"
curl -sS --max-time 5 -H "Host: plain.test" "http://127.0.0.1:$p/index.php" > "$run/live-plain.txt"
say "--- GET blog.test /index.php (a page at the DocumentRoot: what PHP applied)"; sed 's/^/  /' "$run/live-root.txt"
say "--- GET blog.test /sub/index.php (a page below the DocumentRoot)"; sed 's/^/  /' "$run/live-sub.txt"
say "--- GET plain.test /index.php (php.ini's own values: no PHP line holds there)"; sed 's/^/  /' "$run/live-plain.txt"
say "--- error.log"; sed "s|$run|R|g;s/^/  /" "$run/logs/error.log"
pid=$(cat "$run/run/httpd.pid")
kill -TERM "$pid"
for _ in $(seq 1 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
if kill -0 "$pid" 2>/dev/null; then say "still running: $pid"; else say "--- stopped $pid (by R/run/httpd.pid)"; fi
cp "$run/includes.txt" "$run/modules.txt" "$run/live-root.txt" "$run/live-sub.txt" "$run/live-plain.txt" "$ev/"
cp -r "$run/conf" "$ev/conf"

say ""
say "### What the move's code makes of the same files (internal/sitesource, temporary zz_vhostdir_proof_test.go)"
cp "$here/vhostdir_test.go.txt" "$dst"
set +e
(cd "$repo" && PROOF_RUN=$run PROOF_WWW=$W GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} go test -count=1 -v -run 'TestZZVhostDirProof' ./internal/sitesource 2>&1) |
  sed "s|$run|R|g" | grep -v -E '^(=== RUN|=== CONT|=== PAUSE)' | sed -E 's/^ +zz_vhostdir_proof_test.go:[0-9]+: //'
code=${PIPESTATUS[0]}
set -e
rm -f "$dst"
say "--- removed the temporary test: $( [ -e "$dst" ] && echo STILL THERE || echo gone)"
if git -C "$repo" rev-parse --git-dir >/dev/null 2>&1; then say "git status of the worktree:"; git -C "$repo" status --short | sed 's/^/  /'; fi

say ""
say "### Processes left"
say "\$ pgrep -a -f apache2"
pgrep -a -f apache2 | sed 's/^/  /' || say "  (none)"
say "go test exit: $code"
} 2>&1 | tee "$ev/transcript.txt"
