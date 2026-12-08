#!/usr/bin/env bash
# Live proof (batch 9, u01-vhost-modphp-version): a site whose PHP ran in
# mod_php by its virtual host's own php_value lines alone, on a private
# Apache 2.4.58 whose main server loads Ubuntu's
# /usr/lib/apache2/modules/libphp8.3.so (mod_php 8.3.6) and has no
# SetHandler, AddHandler or AddType line for PHP: the run's own types file
# (TypesConfig, which Sifruno does not read) gives .php mod_php's type.
# Nothing in /etc is changed and the system's apache2 service is not
# touched: Apache runs with `apache2 -f` on its own ServerRoot, PidFile,
# DefaultRuntimeDir, Mutex and logs on a free loopback port, and is
# stopped by the pid in its own pid file. Modelled on
# docs/proofs/server-move-modphp-version/vhostdir-run.sh.
#
#   bash vhostmodphp-run.sh REPO BASE RUN WWW EVIDENCE
#
# REPO is the worktree with the change, BASE an export of 48821f1; RUN
# holds the configuration, pid file and logs; WWW the page, which Apache's
# children (user nobody) must be able to enter, so it is a new folder
# below /tmp; EVIDENCE gets the transcript and the raw answers.
set -euo pipefail
repo=$(realpath "${1:?repo}")
base=$(realpath "${2:?base export}")
run=$(realpath -m "${3:?run folder}")
W=$(realpath -m "${4:?www folder}")
ev=$(realpath -m "${5:?evidence folder}")
here=$(cd "$(dirname "$0")" && pwd)
M=/usr/lib/apache2/modules
for d in "$run" "$W"; do
  if [ -e "$d" ] && [ -n "$(ls -A "$d")" ]; then echo "$d is not empty" >&2; exit 1; fi
done
dst=$repo/internal/sitesource/zz_vhostmodphp_proof_test.go
bdst=$base/internal/sitesource/zz_vhostmodphp_proof_test.go
for f in "$dst" "$bdst"; do [ ! -e "$f" ] || { echo "$f is there already" >&2; exit 1; }; done
mkdir -p "$run/conf/mods" "$run/conf/sites" "$run/run" "$run/logs" "$ev"
mkdir -p "$W/blog"
chmod 755 "$W" "$W/blog"
runuser -u nobody -- test -x "$W/blog" || { echo "nobody may not enter $W" >&2; exit 1; }
cleanup() {
  set +e
  rm -f "$dst" "$bdst"
  [ -f "$run/run/httpd.pid" ] && kill -TERM "$(cat "$run/run/httpd.pid")" 2>/dev/null
}
trap cleanup EXIT
umask 022
say() { printf '%s\n' "$*"; }

cat > "$W/blog/index.php" <<'P'
<?php
header("Content-Type: text/plain");
echo "phpversion=", phpversion(), "\n";
echo "sapi=", PHP_SAPI, "\n";
echo "max_input_vars=", ini_get("max_input_vars"), "\n";
echo "memory_limit=", ini_get("memory_limit"), "\n";
P
chmod 644 "$W/blog/index.php"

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
TypesConfig $run/conf/mime.types
DirectoryIndex index.php
IncludeOptional mods/*.load
IncludeOptional sites/*.conf
C
# Ubuntu 24.04's own mods-available/php8.3.load (libapache2-mod-php8.3),
# copied, not linked: LoadModule php_module .../libphp8.3.so on its line 3.
cp /etc/apache2/mods-available/php8.3.load "$run/conf/mods/php8.3.load"
# The run's types file: .php has mod_php's type, which mod_php's handler
# takes (ap_invoke_handler uses the type when no handler is set).
printf 'application/x-httpd-php\t\tphp\ntext/plain\t\t\ttxt\ntext/html\t\t\thtml\n' > "$run/conf/mime.types"
cat > "$run/conf/sites/blog.conf" <<C
<VirtualHost 127.0.0.1:$p>
    ServerName blog.test
    DocumentRoot $W/blog
    php_value max_input_vars 2345
    php_value memory_limit 234M
</VirtualHost>
C

{
say "## A site its virtual host makes mod_php: the PHP version from Debian's library name (live Apache + mod_php)"
say "date: $(date -u +%FT%TZ)"
say "code: $(git -C "$repo" rev-parse --short HEAD) + working tree ($(git -C "$repo" status --short | wc -l) changed files; sha256 of internal/sitesource/discover.go $(sha256sum "$repo/internal/sitesource/discover.go" | cut -c1-16), apachemain.go $(sha256sum "$repo/internal/sitesource/apachemain.go" | cut -c1-16))"
say "base: 48821f1 exported to BASE (sha256 of discover.go $(sha256sum "$base/internal/sitesource/discover.go" | cut -c1-16), apachemain.go $(sha256sum "$base/internal/sitesource/apachemain.go" | cut -c1-16))"
say "  $(apache2 -v | sed -n 1p)"
say "  $(php -v | sed -n 1p) (mod_php is libapache2-mod-php8.3 $(dpkg-query -W -f '${Version}' libapache2-mod-php8.3 2>/dev/null); $(ls $M | grep -c '^libphp') libphp file(s) in $M: $(ls $M | grep '^libphp' | tr '\n' ' '))"
say "R = run folder (conf/run/logs), W = $W (the page; Apache's children run as nobody)"
say ""
for f in "$run/conf/httpd.conf" "$run/conf/mods/php8.3.load" "$run/conf/mime.types" "$run/conf/sites/blog.conf"; do
  say "--- ${f#"$run"/}"; sed "s|$run|R|g" "$f" | cat -n
done
say ""
say "--- lines that name a PHP handler or type in Apache's configuration files (SetHandler, AddHandler, AddType):"
grep -rniE '^\s*(SetHandler|AddHandler|AddType)' "$run/conf/httpd.conf" "$run/conf/mods" "$run/conf/sites" | sed "s|$run|R|g;s/^/  /" || say "  (none)"
say ""
say "--- apache2 -t"
apache2 -f "$run/conf/httpd.conf" -t 2>&1 | sed "s|$run|R|g;s/^/  /"
apache2 -f "$run/conf/httpd.conf" -t -D DUMP_INCLUDES > "$run/includes.txt" 2>&1
apache2 -f "$run/conf/httpd.conf" -M > "$run/modules.txt" 2>/dev/null
say "--- apache2 -t -D DUMP_INCLUDES"; sed "s|$run|R|g;s/^/  /" "$run/includes.txt"
say "--- apache2 -M (PHP's line)"; grep -i php "$run/modules.txt" | sed 's/^/  /'
say "--- apache2 -S"
apache2 -f "$run/conf/httpd.conf" -S 2>&1 | sed "s|$run|R|g;s/^/  /"
apache2 -f "$run/conf/httpd.conf" -k start
for _ in $(seq 1 50); do [ -s "$run/run/httpd.pid" ] && break; sleep 0.1; done
say "--- started: pid $(cat "$run/run/httpd.pid") (from R/run/httpd.pid), listening on 127.0.0.1:$p"
say "--- processes"; pgrep -a -f "apache2 -f $run" | sed "s|$run|R|g;s/^/  /"
curl -sS --max-time 5 -D "$run/live-headers.txt" -H "Host: blog.test" "http://127.0.0.1:$p/index.php" > "$run/live.txt"
say "--- GET blog.test /index.php: response headers"; sed 's/\r$//;s/^/  /' "$run/live-headers.txt"
say "--- GET blog.test /index.php: body (what PHP ran and what the virtual host's php_value lines set)"; sed 's/^/  /' "$run/live.txt"
say "--- error.log"; sed "s|$run|R|g;s/^/  /" "$run/logs/error.log"
pid=$(cat "$run/run/httpd.pid")
kill -TERM "$pid"
for _ in $(seq 1 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
if kill -0 "$pid" 2>/dev/null; then say "still running: $pid"; else say "--- stopped $pid (by R/run/httpd.pid)"; fi
cp "$run/includes.txt" "$run/modules.txt" "$run/live.txt" "$run/live-headers.txt" "$ev/"
cp -r "$run/conf" "$ev/conf"

for side in "change:$repo:$dst" "base 48821f1:$base:$bdst"; do
  name=${side%%:*}; rest=${side#*:}; dir=${rest%%:*}; file=${rest#*:}
  say ""
  say "### What the move's code makes of the same files: $name (internal/sitesource, temporary zz_vhostmodphp_proof_test.go)"
  cp "$here/vhostmodphp_test.go.txt" "$file"
  set +e
  (cd "$dir" && PROOF_RUN=$run GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} go test -count=1 -v -run 'TestZZVhostModPHPProof' ./internal/sitesource 2>&1) |
    sed "s|$run|R|g" | grep -v -E '^(=== RUN|=== CONT|=== PAUSE)' | sed -E 's/^ +zz_vhostmodphp_proof_test.go:[0-9]+: //'
  code=${PIPESTATUS[0]}
  set -e
  rm -f "$file"
  say "--- go test exit ($name): $code"
  say "--- removed the temporary test: $( [ -e "$file" ] && echo STILL THERE || echo gone)"
done
say ""
say "git status of the worktree:"; git -C "$repo" status --short | sed 's/^/  /'

say ""
say "### Processes left"
say "\$ pgrep -a -f apache2"
pgrep -a -f apache2 | sed 's/^/  /' || say "  (none)"
} 2>&1 | tee "$ev/transcript.txt"
