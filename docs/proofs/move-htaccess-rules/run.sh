#!/usr/bin/env bash
# Live proof for the batch move-htaccess-rules (u01): which lines of a
# folder's .htaccess, beside PHP lines, did Apache 2.4.58 let the file hold
# under each AllowOverride shape, and what does the move make of it?
#
# One private Apache 2.4.58 configuration on loopback, with its own
# ServerRoot, PidFile, DefaultRuntimeDir, Mutex and logs, started with
# `apache2 -f` and stopped by the pid in its own pid file. Nothing in /etc
# is changed; no system service is touched; ports 4570-4599 on 127.0.0.1
# only. mod_expires is deliberately not loaded, so ExpiresActive is a line
# Apache does not know.
#
# Then the move's own code (sitesource.RefusedHtaccess, and the move's
# serverPHPSettings where the scan converts the site) runs on what
# sitesource and the scan read from the same files, through a temporary
# test laid over internal/hostaccounts with `go test -overlay`; it runs
# only when PROOF_RUN, PROOF_WWW and PROOF_CASE are set.
#
#   bash run.sh REPO EVIDENCE
set -euo pipefail
repo=$(realpath "${1:?repo}")
ev=$(realpath -m "${2:?evidence folder}")
M=/usr/lib/apache2/modules
# Apache's children run as nobody, who cannot enter the session's evidence
# folder, so the pages and runtime files live in a new folder below /tmp,
# removed by its literal path after the run.
base=$(mktemp -d /tmp/u01hr-proof.XXXXXX)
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

page() { mkdir -p "$1"; printf 'index of %s\n' "${1#$W/}" > "$1/index.html"; chmod 755 "$1"; chmod 644 "$1/index.html"; }
ht() { page "$1"; printf '%s\n' "$2" > "$1/.htaccess"; chmod 644 "$1/.htaccess"; }

# --- the pages -------------------------------------------------------
S=$W/rules R=$W/root N=$W/native
page "$S"
page "$R"
page "$N"
# A site the scan converts (Native), so the move's own serverPHPSettings
# runs on it.
ht "$N/old" "RewriteEngine On
RewriteRule ^a\.html$ /b.html [R=301,L]"
ht "$N/deep" "Header set X-Content-Type-Options nosniff"
rule='RewriteRule ^old\.html$ index.html [L]'
ht "$S/rwauth" "$rule"
page "$S/rwauth/below"
ht "$S/rwnonfatal" "Require all granted
RewriteEngine On
$rule"
ht "$S/rwfileinfo" "RewriteEngine On
$rule"
ht "$S/header" "Header set X-Proof-Header applied"
ht "$S/require" "Require all denied"
ht "$S/options" "Options -Indexes"
mkdir -p "$S/dirindex"; chmod 755 "$S/dirindex"
printf 'page.html of dirindex\n' > "$S/dirindex/page.html"; chmod 644 "$S/dirindex/page.html"
printf 'DirectoryIndex page.html\n' > "$S/dirindex/.htaccess"; chmod 644 "$S/dirindex/.htaccess"
ht "$S/unknown" "ExpiresActive On"
ht "$S/unknownnf" "ExpiresActive On"
ht "$S/unknownov" "ExpiresActive On"
ht "$S/list" "Header set X-Proof-Header listed"
ht "$S/listrw" "Header set X-Proof-Header listed
RewriteRule ^a\.html$ index.html [L]"
ht "$S/listifmod" "Header set X-Proof-Header listed
<IfModule mod_rewrite.c>
RewriteRule ^a\.html$ index.html [L]
</IfModule>"
ht "$S/filesctx" "<Files page.html>
Header set X-Proof-Header files
</Files>"
ht "$S/limitfi" "<Limit GET>
Require all granted
</Limit>"
# Shown, not counted: lines the move does not judge.
ht "$S/ifmodrw" "<IfModule mod_rewrite.c>
$rule
</IfModule>"
ht "$S/requireall" "<RequireAll>
Require all granted
Header set X-Proof-Header requireall
</RequireAll>"
ht "$S/misspelled" "RewriteRul ^a\.html$ index.html [L]"
printf 'Header set X-Proof-Header root\n' > "$R/.htaccess"; chmod 644 "$R/.htaccess"
runuser -u nobody -- test -r "$S/rwauth/index.html" || { echo "nobody may not read $W" >&2; exit 1; }

# conf CASE PORT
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
LoadModule rewrite_module $M/mod_rewrite.so
LoadModule headers_module $M/mod_headers.so
TypesConfig /etc/mime.types
DirectoryIndex index.html
IncludeOptional conf.d/*.conf
IncludeOptional sites/*.conf
C
  chmod 755 "$base" "$run" "$c" "$c/run"
}
vhost() { # FILE NAME ROOT PORT BODY
  printf '<VirtualHost 127.0.0.1:%s>\n    ServerName %s\n    DocumentRoot %s\n%s\n</VirtualHost>\n' "$4" "$2" "$3" "$5" > "$1"
}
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
# get CASE PORT HOST NAME PATH: the status, the X-Proof-Header and the
# body, and the lines the request added to the error log.
get() {
  local c=$run/$1 n=${3%%.*}_$4 code before
  before=$(stat -c %s "$c/logs/error.log")
  code=$(curl -sS --max-time 5 -D "$c/live/$n.headers" -o "$c/live/$n.txt" -w '%{http_code}' -H "Host: $3" "http://127.0.0.1:$2$5" || true)
  sleep 0.2
  tail -c +"$((before + 1))" "$c/logs/error.log" > "$c/live/$n.log"
  printf '%s\n' "$code" > "$c/live/$n.status"
  printf '%s\n' "$5" > "$c/live/$n.path"
  local hdr; hdr=$(grep -i '^X-Proof-Header:' "$c/live/$n.headers" | tr -d '\r' || true)
  say "--- GET http://$3$5 ($1): HTTP $code${hdr:+, $hdr}"
  if [ "$code" = 200 ]; then sed 's/^/  body: /' "$c/live/$n.txt"; fi
  sed "s|$base|B|g;s/^/  log: /" "$c/live/$n.log"
}
stop() { # CASE
  local c=$run/$1 pid
  pid=$(cat "$c/run/httpd.pid")
  kill -TERM "$pid"
  for _ in $(seq 1 50); do kill -0 "$pid" 2>/dev/null || break; sleep 0.1; done
  if kill -0 "$pid" 2>/dev/null; then say "STILL RUNNING: $pid"; else say "--- stopped apache2 ($1) pid $pid (by its pid file)"; fi
}
prove() { # CASE
  say ""; say "### The move's code on the same files ($1): go test -overlay, temporary zz_u01_rules_proof_test.go"
  set +e
  (cd "$repo" && PROOF_RUN=$run PROOF_WWW=$W PROOF_CASE=$1 GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} \
    go test -count=1 -v -overlay "$ev/overlay.json" -run 'TestZZU01RulesProof' ./internal/hostaccounts 2>&1) |
    sed "s|$base|B|g" | grep -v -E '^(=== RUN|=== CONT|=== PAUSE)' | sed -E 's/^ +zz_u01_rules_proof_test.go:[0-9]+: ?//'
  local code=${PIPESTATUS[0]}
  set -e
  say "go test exit ($1): $code"
  codes+=("$1=$code")
}
codes=()
printf '{"Replace":{"%s":"%s"}}\n' "$repo/internal/hostaccounts/zz_u01_rules_proof_test.go" "$ev/zz_u01_rules_proof_test.go" > "$ev/overlay.json"
show() { # CASE FILES...
  local c=$1; shift
  for f in "$@"; do say "--- B/run/$c/conf/$f"; sed "s|$base|B|g" "$run/$c/conf/$f" | cat -n; done
}

{
trap cleanup EXIT
say "## AllowOverride and a folder's .htaccess rules: what Apache 2.4.58 did, and what the move makes of it"
say "date: $(date -u +%FT%TZ)"
say "commit: $(git -C "$repo" rev-parse --short HEAD) + working tree ($(git -C "$repo" status --short | wc -l) changed files)"
for f in internal/sitesource/apacheoverride.go internal/sitesource/apacheoverride_directives.go internal/sitesource/apachefolderphp.go internal/hostaccounts/migrate_server.go; do
  say "  sha256 $f $(sha256sum "$repo/$f" | cut -c1-16)"
done
say "  $(apache2 -v | sed -n 1p)"
say "B = the run's folder below /tmp (removed by its literal path after the run); W = B/www"
say ""
for f in $(cd "$W" && find . -name .htaccess | sort); do say "--- W/${f#./}"; sed "s|$base|B|g" "$W/$f" | cat -n; done

p=$(port)
conf rules "$p"
printf '%s\n' "$stockDirs" > "$run/rules/conf/conf.d/dirs.conf"
vhost "$run/rules/conf/sites/rules.conf" rules.example.com "$S" "$p" "    <Directory $S/rwauth>
        AllowOverride AuthConfig
    </Directory>
    <Directory $S/rwnonfatal>
        AllowOverride AuthConfig Nonfatal=Override
    </Directory>
    <Directory $S/rwfileinfo>
        AllowOverride FileInfo
    </Directory>
    <Directory $S/header>
        AllowOverride FileInfo
    </Directory>
    <Directory $S/require>
        AllowOverride AuthConfig
    </Directory>
    <Directory $S/options>
        AllowOverride FileInfo
    </Directory>
    <Directory $S/dirindex>
        AllowOverride Indexes
    </Directory>
    <Directory $S/unknown>
        AllowOverride All
    </Directory>
    <Directory $S/unknownnf>
        AllowOverride All Nonfatal=Unknown
    </Directory>
    <Directory $S/unknownov>
        AllowOverride All Nonfatal=Override
    </Directory>
    <Directory $S/list>
        AllowOverride None
        AllowOverrideList Header
    </Directory>
    <Directory $S/listrw>
        AllowOverride None
        AllowOverrideList Header
    </Directory>
    <Directory $S/listifmod>
        AllowOverride None
        AllowOverrideList RewriteRule
    </Directory>
    <Directory $S/filesctx>
        AllowOverride AuthConfig
    </Directory>
    <Directory $S/limitfi>
        AllowOverride FileInfo
    </Directory>
    <Directory $S/ifmodrw>
        AllowOverride AuthConfig
    </Directory>
    <Directory $S/requireall>
        AllowOverride AuthConfig FileInfo Nonfatal=Override
    </Directory>
    <Directory $S/misspelled>
        AllowOverride All
    </Directory>"
vhost "$run/rules/conf/sites/root.conf" root.example.com "$R" "$p" "    <Directory $R>
        AllowOverride AuthConfig
    </Directory>"
vhost "$run/rules/conf/sites/native.conf" native.example.com "$N" "$p" "    <Directory $N/old>
        AllowOverride AuthConfig
    </Directory>
    <Directory $N/deep>
        AllowOverride AuthConfig Nonfatal=Override
    </Directory>"
say ""; say "### Apache 2.4.58 on 127.0.0.1:$p (mod_expires not loaded)"
show rules httpd.conf conf.d/dirs.conf sites/rules.conf sites/root.conf sites/native.conf
start rules
H=rules.example.com
get rules "$p" $H rwauth /rwauth/
get rules "$p" $H rwauth-below /rwauth/below/
get rules "$p" $H rwnonfatal /rwnonfatal/
get rules "$p" $H rwnonfatal-old /rwnonfatal/old.html
get rules "$p" $H rwfileinfo-old /rwfileinfo/old.html
get rules "$p" $H header /header/
get rules "$p" $H require /require/
get rules "$p" $H options /options/
get rules "$p" $H dirindex /dirindex/
get rules "$p" $H unknown /unknown/
get rules "$p" $H unknownnf /unknownnf/
get rules "$p" $H unknownov /unknownov/
get rules "$p" $H list /list/
get rules "$p" $H listrw /listrw/
get rules "$p" $H listifmod /listifmod/
get rules "$p" $H filesctx /filesctx/
get rules "$p" $H limitfi /limitfi/
get rules "$p" $H ifmodrw /ifmodrw/
get rules "$p" $H requireall /requireall/
get rules "$p" $H misspelled /misspelled/
get rules "$p" root.example.com root /
get rules "$p" native.example.com old /old/
get rules "$p" native.example.com deep /deep/
stop rules
say "--- error.log (whole)"; sed "s|$base|B|g;s/^/  /" "$run/rules/logs/error.log"
prove rules

say ""
say "### apache2 processes left that name the run's folder"
pgrep -a -f "$base" | grep -E 'apache2' | sed "s|$base|B|g;s/^/  /" || say "  (none)"
say "### apache2 processes at all"
pgrep -a apache2 | sed "s|$base|B|g;s/^/  /" || say "  (none)"
say "### git status of the worktree (the overlay test is not in it)"
git -C "$repo" status --short | sed 's/^/  /'
say "go test exits: ${codes[*]}"
started=()
trap - EXIT
} 2>&1 | tee "$ev/transcript.raw.txt"
say "base folder to remove: $base"
