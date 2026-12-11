#!/usr/bin/env bash
# Live proof (batch define-libver, unit u01-modphp-libversion): a RHEL-like
# mod_php site whose library, modules/libphp.so, names no version and no
# package owns, on a server with two PHP-FPM 8.x versions: the move takes
# PHP's version from the version PHP built into the library itself.
#
# On this container (Ubuntu 24.04, Apache 2.4.58, Ubuntu's mod_php 8.3.6,
# rpm 4.18.2 with no package owning the file) the run makes RHEL's layout
# for the time of the run: /usr/lib64/httpd/modules/libphp.so, a copy (not
# a link) of Ubuntu's /usr/lib/apache2/modules/libphp8.3.so, and
# /etc/httpd/modules, a link to ../../usr/lib64/httpd/modules as RHEL's
# httpd package makes it. It refuses to start if /etc/httpd,
# /usr/lib64/httpd or /usr/lib/httpd is there, and removes exactly what it
# made. Nothing else in /etc or /usr is changed and the system's apache2
# service is not touched: a private Apache runs with `apache2 -f` on its
# own configuration (ServerRoot "/etc/httpd" as RHEL's, every other path
# absolute into RUN), PidFile, DefaultRuntimeDir, Mutex and logs, on a free
# loopback port, and is stopped by the pid in its own pid file.
#
#   bash run.sh REPO BASE RUN WWW EVIDENCE
#
# REPO is the worktree with the change, BASE an export of f5189c6 (git
# archive); RUN holds the configuration, pid file and logs; WWW the page,
# which Apache's children (user nobody) must be able to enter, so it is a
# new folder below /tmp; EVIDENCE holds extract.go.txt and
# zz_libversion_proof_test.go.txt and gets the transcript and the raw
# answers.
set -euo pipefail
repo=$(realpath "${1:?repo}")
base=$(realpath "${2:?base export}")
run=$(realpath -m "${3:?run folder}")
W=$(realpath -m "${4:?www folder}")
ev=$(realpath -m "${5:?evidence folder}")
M=/usr/lib/apache2/modules
export GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1}
umask 022
for d in "$run" "$W"; do
  [ ! -e "$d" ] || { echo "$d exists already" >&2; exit 1; }
done
for d in /etc/httpd /usr/lib64/httpd /usr/lib/httpd; do
  if [ -e "$d" ] || [ -L "$d" ]; then echo "REFUSED: $d exists already" >&2; exit 1; fi
done
dst=$repo/internal/sitesource/zz_libversion_proof_test.go
bdst=$base/internal/sitesource/zz_libversion_proof_test.go
for f in "$dst" "$bdst"; do [ ! -e "$f" ] || { echo "$f is there already" >&2; exit 1; }; done
[ ! -e "$ev/conf" ] || { echo "$ev/conf is there already" >&2; exit 1; }
made_layout=0
cleanup() {
  set +e
  rm -f "$dst" "$bdst"
  [ -f "$run/run/httpd.pid" ] && kill -TERM "$(cat "$run/run/httpd.pid")" 2>/dev/null
  if [ "$made_layout" = 1 ]; then
    # Only what this run made, by literal path.
    rm -f /usr/lib64/httpd/modules/libphp.so
    rmdir /usr/lib64/httpd/modules /usr/lib64/httpd 2>/dev/null
    [ -L /etc/httpd/modules ] && rm -f /etc/httpd/modules
    rmdir /etc/httpd 2>/dev/null
  fi
  rm -f "$W/blog/index.php"; rmdir "$W/blog" "$W" 2>/dev/null
}
trap cleanup EXIT
say() { printf '%s\n' "$*"; }
cmd() { say "\$ $*"; set +e; "$@" 2>&1 | sed 's/^/  /'; local c=${PIPESTATUS[0]}; set -e; say "  [exit $c]"; }

mkdir -p "$run/etc/conf" "$run/etc/conf.modules.d" "$run/etc/conf.d" "$run/run" "$run/logs" "$run/extract" "$ev"
cp "$ev/extract.go.txt" "$run/extract/main.go"

{
say "## mod_php's version from the version PHP built into its library (live Apache + mod_php, RHEL-like layout)"
say "date: $(date -u +%FT%TZ); $(. /etc/os-release; echo "$PRETTY_NAME"); uid $(id -u)"
say "code: $(git -C "$repo" rev-parse --short HEAD) + working tree ($(git -C "$repo" status --short | wc -l) changed files; sha256 of internal/sitesource/server.go $(sha256sum "$repo/internal/sitesource/server.go" | cut -c1-16), discover.go $(sha256sum "$repo/internal/sitesource/discover.go" | cut -c1-16))"
say "base: f5189c6 exported to BASE (sha256 of server.go $(sha256sum "$base/internal/sitesource/server.go" | cut -c1-16), discover.go $(sha256sum "$base/internal/sitesource/discover.go" | cut -c1-16))"
say "  $(apache2 -v | sed -n 1p)"
say "  $(php -v | sed -n 1p); mod_php is $(dpkg-query -W -f '${Package} ${Version}' libapache2-mod-php8.3)"
say "  $(rpm --version); $(go version)"
say "R = run folder (configuration, pid file, logs); W = $W (the page; Apache's children run as nobody)"

say ""
say "### 1. Before: the folders this run makes are not there; no Apache runs"
for d in /etc/httpd /usr/lib64/httpd /usr/lib/httpd; do
  if [ -e "$d" ] || [ -L "$d" ]; then say "$d: THERE"; else say "$d: absent"; fi
done
cmd ls -la /usr/lib64
cmd ls -ld /etc/httpd /usr/lib64/httpd /usr/lib/httpd "$W"
say "\$ ls -la $M | grep libphp"; ls -la "$M" | grep libphp | sed 's/^/  /'
say "\$ pgrep -a -f apache2"; pgrep -a -f apache2 | sed 's/^/  /' || say "  (none)"
say "--- the page W, made now (the run refused to start had W been there):"
mkdir -p "$W/blog"
chmod 755 "$W" "$W/blog"
cat > "$W/blog/index.php" <<'P'
<?php
header("Content-Type: text/plain");
echo "phpversion=", phpversion(), "\n";
echo "sapi=", PHP_SAPI, "\n";
P
chmod 644 "$W/blog/index.php"
runuser -u nobody -- test -r "$W/blog/index.php" || { echo "nobody may not read $W/blog/index.php" >&2; exit 1; }
cmd ls -la "$W/blog"

say ""
say "### 2. ModPHPPackagesCommand exactly as server.go holds it (extract.go.txt reads the constant with go/parser)"
(cd "$run/extract" && go build -o extract ./main.go)
"$run/extract/extract" "$repo/internal/sitesource/server.go" ModPHPPackagesCommand > "$ev/command.txt"
"$run/extract/extract" "$base/internal/sitesource/server.go" ModPHPPackagesCommand > "$ev/command-base.txt"
say "--- change (command.txt, sha256 $(sha256sum < "$ev/command.txt" | cut -c1-64)):"; sed 's/^/  /' "$ev/command.txt"; say ""
say "--- base f5189c6 (command-base.txt, sha256 $(sha256sum < "$ev/command-base.txt" | cut -c1-64)):"; sed 's/^/  /' "$ev/command-base.txt"; say ""
CMD=$(cat "$ev/command.txt")
BCMD=$(cat "$ev/command-base.txt")

say ""
say "### 3. RHEL's layout for the time of the run: a copy of Ubuntu's libphp8.3.so as /usr/lib64/httpd/modules/libphp.so, and the /etc/httpd/modules link"
made_layout=1
cmd mkdir -p /usr/lib64/httpd/modules
cmd cp -- "$M/libphp8.3.so" /usr/lib64/httpd/modules/libphp.so
cmd mkdir /etc/httpd
cmd ln -s ../../usr/lib64/httpd/modules /etc/httpd/modules
cmd ls -la /etc/httpd /usr/lib64/httpd/modules
cmd cmp -- "$M/libphp8.3.so" /usr/lib64/httpd/modules/libphp.so
cmd stat -c '%n: %F, inode %i, %s bytes' "$M/libphp8.3.so" /usr/lib64/httpd/modules/libphp.so
cmd rpm -qf /usr/lib64/httpd/modules/libphp.so
say "--- the string PHP built into the copy, counted (grep -a -o, for comparison; not the command):"
say "\$ grep -a -o 'X-Powered-By: PHP/[0-9A-Za-z.+~-]*' /usr/lib64/httpd/modules/libphp.so | sort | uniq -c"
grep -a -o 'X-Powered-By: PHP/[0-9A-Za-z.+~-]*' /usr/lib64/httpd/modules/libphp.so | sort | uniq -c | sed 's/^/  /'

say ""
say "### 4. The command, run with bash -c as root"
say "\$ bash -c \"\$(cat command.txt)\" > modphp-answer.txt 2> modphp-answer.err"
set +e; bash -c "$CMD" > "$ev/modphp-answer.txt" 2> "$ev/modphp-answer.err"; c=$?; set -e
say "[exit $c]"
say "--- stdout ($(wc -c < "$ev/modphp-answer.txt") bytes, bound 16384):"; sed 's/^/  /' "$ev/modphp-answer.txt"
say "--- stderr ($(wc -c < "$ev/modphp-answer.err") bytes):"; sed 's/^/  /' "$ev/modphp-answer.err"
say "--- the base's command on the same files:"
say "\$ bash -c \"\$(cat command-base.txt)\" > modphp-answer-base.txt"
set +e; bash -c "$BCMD" > "$ev/modphp-answer-base.txt" 2>&1; c=$?; set -e
say "[exit $c]"; sed 's/^/  /' "$ev/modphp-answer-base.txt"
say "--- the change's command with /usr/bin/rpm hidden (a private mount namespace binds /dev/null over it): the files and their versions, no rpm lines"
say "\$ unshare -m bash -c 'mount --bind /dev/null /usr/bin/rpm && bash -c \"\$CMD\"'"
set +e; CMD="$CMD" unshare -m bash -c 'mount --bind /dev/null /usr/bin/rpm && bash -c "$CMD"' > "$ev/modphp-answer-norpm.txt" 2>&1; c=$?; set -e
say "[exit $c]"; sed 's/^/  /' "$ev/modphp-answer-norpm.txt"

say ""
say "### 5. A private Apache with RHEL's layout: ServerRoot \"/etc/httpd\", conf.modules.d/20-php.conf loads modules/libphp.so, conf.d/php.conf hands PHP files to mod_php"
p=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
cat > "$run/etc/conf/httpd.conf" <<C
ServerRoot "/etc/httpd"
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
Include $run/etc/conf.modules.d/*.conf
TypesConfig $run/etc/conf/mime.types
DirectoryIndex index.php
IncludeOptional $run/etc/conf.d/*.conf
C
# The modules other than PHP's, from Ubuntu's folder by absolute path.
cat > "$run/etc/conf.modules.d/00-base.conf" <<C
LoadModule mpm_prefork_module $M/mod_mpm_prefork.so
LoadModule authz_core_module $M/mod_authz_core.so
LoadModule mime_module $M/mod_mime.so
LoadModule dir_module $M/mod_dir.so
C
# RHEL's conf.modules.d/20-php.conf (as internal/hostaccounts'
# rhelModPHPLoad): mod_php with prefork only, from modules/libphp.so.
printf '<IfModule !mod_php5.c>\n  <IfModule !mod_php7.c>\n    <IfModule prefork.c>\n      LoadModule php_module modules/libphp.so\n    </IfModule>\n  </IfModule>\n</IfModule>\n' > "$run/etc/conf.modules.d/20-php.conf"
# The part of RHEL's conf.d/php.conf that hands PHP files to PHP-FPM
# without mod_php and to mod_php with it (as rhelModPHPConf).
printf '<IfModule !mod_php.c>\n    <FilesMatch \\.(php|phar)$>\n        SetHandler "proxy:unix:/run/php-fpm/www.sock|fcgi://localhost"\n    </FilesMatch>\n</IfModule>\n<IfModule  mod_php.c>\n    <FilesMatch \\.(php|phar)$>\n        SetHandler application/x-httpd-php\n    </FilesMatch>\n</IfModule>\n' > "$run/etc/conf.d/php.conf"
printf 'text/plain\t\t\ttxt\ntext/html\t\t\thtml\n' > "$run/etc/conf/mime.types"
cat > "$run/etc/conf.d/blog.conf" <<C
<VirtualHost 127.0.0.1:$p>
    ServerName blog.test
    DocumentRoot $W/blog
</VirtualHost>
C
for f in "$run/etc/conf/httpd.conf" "$run/etc/conf.modules.d/00-base.conf" "$run/etc/conf.modules.d/20-php.conf" "$run/etc/conf.d/php.conf" "$run/etc/conf.d/blog.conf" "$run/etc/conf/mime.types"; do
  say "--- ${f#"$run"/}"; sed "s|$run|R|g" "$f" | cat -n
done
say "--- apache2 -t"
apache2 -f "$run/etc/conf/httpd.conf" -t 2>&1 | sed "s|$run|R|g;s/^/  /"
apache2 -f "$run/etc/conf/httpd.conf" -t -D DUMP_INCLUDES > "$run/includes.txt" 2>&1
apache2 -f "$run/etc/conf/httpd.conf" -M > "$run/modules.txt" 2>/dev/null
say "--- apache2 -t -D DUMP_INCLUDES (the move's ApacheIncludesCommand runs httpd -t -D DUMP_INCLUDES)"; sed "s|$run|R|g;s/^/  /" "$run/includes.txt"
say "--- apache2 -M (the move's ApacheModulesCommand runs httpd -M): PHP's line"; grep -i php "$run/modules.txt" | sed 's/^/  /'
say "--- apache2 -S"
apache2 -f "$run/etc/conf/httpd.conf" -S 2>&1 | sed "s|$run|R|g;s/^/  /"
apache2 -f "$run/etc/conf/httpd.conf" -k start
for _ in $(seq 1 50); do [ -s "$run/run/httpd.pid" ] && break; sleep 0.1; done
pid=$(cat "$run/run/httpd.pid")
say "--- started: pid $pid (from R/run/httpd.pid), listening on 127.0.0.1:$p"
say "--- processes"; pgrep -a -f "apache2 -f $run" | sed "s|$run|R|g;s/^/  /"
say "--- the mod_php library the running Apache mapped (/proc/$pid/maps):"
grep -E 'libphp' "/proc/$pid/maps" | awk '{print $6}' | sort -u | sed 's/^/  /'
curl -sS --max-time 5 -D "$run/live-headers.txt" -H "Host: blog.test" "http://127.0.0.1:$p/index.php" > "$run/live.txt"
say "--- GET blog.test /index.php: response headers"; sed 's/\r$//;s/^/  /' "$run/live-headers.txt"
say "--- GET blog.test /index.php: body (what PHP ran)"; sed 's/^/  /' "$run/live.txt"
say "--- error.log"; sed "s|$run|R|g;s/^/  /" "$run/logs/error.log"
kill -TERM "$pid"
for _ in $(seq 1 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
if kill -0 "$pid" 2>/dev/null; then say "still running: $pid"; else say "--- stopped $pid (by R/run/httpd.pid)"; fi
cp "$run/includes.txt" "$run/modules.txt" "$run/live.txt" "$run/live-headers.txt" "$ev/"
cp -r "$run/etc" "$ev/conf"

for side in "change:$repo:$dst:php8.3-fpm" "base f5189c6:$base:$bdst:"; do
  name=${side%%:*}; rest=${side#*:}; dir=${rest%%:*}; rest=${rest#*:}; file=${rest%%:*}; want=${rest#*:}
  say ""
  say "### 6. What the move's code makes of the same files: $name (internal/sitesource, temporary zz_libversion_proof_test.go; expects PHPSource \"$want\" with the two PHP-FPM 8.x stand-ins)"
  cp "$ev/zz_libversion_proof_test.go.txt" "$file"
  set +e
  (cd "$dir" && PROOF_RUN=$run PROOF_WANT=$want go test -count=1 -v -run 'TestZZLibVersionProof' ./internal/sitesource 2>&1) |
    sed "s|$run|R|g" | grep -v -E '^(=== RUN|=== CONT|=== PAUSE)' | sed -E 's/^ +zz_libversion_proof_test.go:[0-9]+: //'
  code=${PIPESTATUS[0]}
  set -e
  rm -f "$file"
  say "--- go test exit ($name): $code"
  say "--- removed the temporary test: $( [ -e "$file" ] && echo STILL THERE || echo gone)"
done

say ""
say "### 7. Clean up: remove what this run made outside the scratch folder (rm of files, rmdir of empty folders, by literal path)"
cmd rm -- /usr/lib64/httpd/modules/libphp.so
cmd rmdir /usr/lib64/httpd/modules /usr/lib64/httpd
cmd rm -- /etc/httpd/modules
cmd rmdir /etc/httpd
made_layout=0
cmd rm -- "$W/blog/index.php"
cmd rmdir "$W/blog" "$W"
say "--- after:"
for d in /etc/httpd /usr/lib64/httpd /usr/lib/httpd "$W"; do
  if [ -e "$d" ] || [ -L "$d" ]; then say "$d: STILL THERE"; else say "$d: absent"; fi
done
cmd ls -la /usr/lib64
say "\$ ls -la $M | grep libphp"; ls -la "$M" | grep libphp | sed 's/^/  /'
say "--- the command on this server without RHEL's folders (Debian's folder only):"
set +e; bash -c "$CMD" > "$ev/modphp-after.txt" 2>&1; c=$?; set -e
say "[exit $c]"; sed 's/^/  /' "$ev/modphp-after.txt"
say ""
say "git status of the worktree:"; git -C "$repo" status --short | sed 's/^/  /'
say ""
say "### Processes left"
say "\$ pgrep -a -f apache2"
pgrep -a -f apache2 | sed 's/^/  /' || say "  (none)"
} 2>&1 | tee "$ev/transcript.txt"
