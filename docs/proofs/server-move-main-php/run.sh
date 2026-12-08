#!/usr/bin/env bash
# Proof: the handler Apache's main server hands PHP files to decides which
# PHP ran a website, and so what the move carries; and a Plesk domain's own
# PHP-FPM (/var/www/vhosts/system/DOMAIN/etc/php-fpm.conf) is the pool the
# move finds for it. Each case is a real Apache 2.4 and PHP-FPM 8.3 laid
# out as a distribution or panel lays them out, below a folder of its own
# (R), with one website, blog.example.test. Its index.php prints what PHP
# applied; beside it, the move's plan by the repository's own code
# (plan_test.go.txt) from the same files.
#
# Run as root in a throwaway Ubuntu 24.04 container or VM with apache2,
# libapache2-mod-php8.3, php8.3-fpm, curl, python3 and Go:
#   bash run.sh /path/to/the/repository /path/to/an/empty/work/folder
# The work folder must be one that the user nobody may enter (Apache's and
# PHP-FPM's children run as nobody): below /tmp, not below a private
# folder. Every Apache runs with `apache2 -f R/...` on its own PidFile,
# DefaultRuntimeDir, Mutex, logs and a free loopback port; every PHP-FPM
# with its own configuration, pid file and sockets below R. It copies the
# packaged Debian files it needs from /etc/apache2 (never changing them),
# and RHEL's php.conf from the repository's test of it; it changes only
# the socket paths in them, to below R. It stops each process by the pid
# in its own pid file and checks none is left. For the run it copies
# plan_test.go.txt into internal/hostaccounts/zz_proof_test.go, and
# removes it.
set -euo pipefail
repo=$(realpath "${1:?the repository}")
work=$(realpath -m "${2:?an empty work folder}")
here=$(cd "$(dirname "$0")" && pwd)
M=/usr/lib/apache2/modules
for b in /usr/sbin/apache2 /usr/sbin/php-fpm8.3 $M/libphp8.3.so $M/mod_mpm_prefork.so $M/mod_authz_core.so $M/mod_proxy.so $M/mod_proxy_fcgi.so \
  $M/mod_mime.so $M/mod_dir.so $M/mod_setenvif.so /etc/apache2/mods-available/php8.3.load /etc/apache2/mods-available/php8.3.conf \
  /etc/apache2/conf-available/php8.3-fpm.conf /usr/bin/curl /usr/bin/python3; do
  [ -e "$b" ] || { echo "$b is not installed" >&2; exit 1; }
done
dst=$repo/internal/hostaccounts/zz_proof_test.go
[ ! -e "$dst" ] || { echo "$dst is there already" >&2; exit 1; }
if [ -e "$work" ] && [ -n "$(ls -A "$work")" ]; then echo "$work is not empty" >&2; exit 1; fi
mkdir -p "$work" && chmod 755 "$work"
runuser -u nobody -- test -x "$work" || { echo "nobody may not enter $work" >&2; exit 1; }
cleanup() {
  set +e
  rm -f "$dst"
  for p in "$work"/*/root/run/*.pid "$work"/*/root/run/php/*.pid "$work"/*/root/run/php-fpm/*.pid; do
    [ -f "$p" ] && kill -TERM "$(cat "$p")" 2>/dev/null
  done
}
trap cleanup EXIT
cp "$here/plan_test.go.txt" "$dst"

pass=0 fail=0
say() { printf '%s\n' "$*"; }
check() { if [ "$1" = "$2" ]; then say "PASS  $3"; pass=$((pass+1)); else say "FAIL  $3 (got $1, want $2)"; fail=$((fail+1)); fi; }
port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
fpmline=$(php-fpm8.3 -v | sed -n 1p)

say "## Which handler ran a website's PHP, by Apache's main server, and a Plesk domain's own PHP-FPM"
say "date: $(date -u +%FT%TZ)"
say "commit: $(git -C "$repo" rev-parse --short HEAD) ($(git -C "$repo" status --short | wc -l) changed files)"
apache2 -v | sed -n 1p | sed 's/^/  /'
say "  $fpmline"
say

# index.php prints three settings, tries ini_set on each, and names the PHP
# that ran it.
index='<?php
foreach (["memory_limit" => "64M", "max_execution_time" => "5", "max_input_vars" => "1500"] as $n => $v) {
    echo $n, "=", ini_get($n), " ", ini_set($n, $v) !== false ? "took" : "refused", " ";
}
echo "sapi=", PHP_SAPI, "\n";'

# PHP's own values with no line setting them: PHP-FPM run with -n, and
# mod_php with Debian's apache2/php.ini, which sets the same ones.
declare -A default=([memory_limit]=128M [max_execution_time]=30 [max_input_vars]=1000)

# pool R FILE NAME LISTEN LINES... writes a PHP-FPM pool file.
pool() {
  local r=$1 file=$2 name=$3 listen=$4; shift 4
  mkdir -p "$(dirname "$r$file")"
  { printf '[%s]\nuser = nobody\ngroup = nogroup\nlisten = %s\nlisten.mode = 0666\npm = ondemand\npm.max_children = 2\n' "$name" "$listen"
    printf '%s\n' "$@"; } > "$r$file"
}

# debian R PORT MODS CONFS VHOSTLINES lays out Debian's apache2.conf
# reading mods-enabled, conf-enabled and sites-enabled, the packaged .load
# and .conf files of MODS, and the packaged conf-available files of CONFS.
debian() {
  local r=$1 p=$2 mods=$3 confs=$4 lines=$5 a=$1/etc/apache2
  mkdir -p "$a/mods-enabled" "$a/conf-enabled" "$a/sites-enabled" "$r/run/php" "$r/log" "$r/var/www/blog"
  cat > "$a/apache2.conf" <<CONF
ServerRoot $a
PidFile $r/run/apache2.pid
DefaultRuntimeDir $r/run
Mutex file:$r/run default
ErrorLog $r/log/error.log
LogLevel warn
User nobody
Group nogroup
Listen 127.0.0.1:$p
ServerName localhost
IncludeOptional mods-enabled/*.load
IncludeOptional mods-enabled/*.conf
IncludeOptional conf-enabled/*.conf
IncludeOptional sites-enabled/*.conf
CONF
  for m in authz_core mpm_prefork $mods; do
    for e in load conf; do
      [ ! -e /etc/apache2/mods-available/$m.$e ] || cp /etc/apache2/mods-available/$m.$e "$a/mods-enabled/"
    done
  done
  for c in $confs; do sed "s|/run/php/|$r/run/php/|g" /etc/apache2/conf-available/$c.conf > "$a/conf-enabled/$c.conf"; done
  vhost "$r" "$p" "$a/sites-enabled/blog.conf" "$lines"
}

# rhel R PORT MODPHP VHOSTLINES lays out RHEL's httpd.conf reading
# conf.modules.d and conf.d, with php.conf as RHEL ships it and, with
# MODPHP "yes", 20-php.conf loading mod_php as RHEL's does (Ubuntu's
# module files stand in for RHEL's).
rhel() {
  local r=$1 p=$2 modphp=$3 lines=$4 a=$1/etc/httpd
  mkdir -p "$a/conf" "$a/conf.modules.d" "$a/conf.d" "$r/run/php-fpm" "$r/log" "$r/var/www/blog"
  cat > "$a/conf/httpd.conf" <<CONF
ServerRoot $a
PidFile $r/run/httpd.pid
DefaultRuntimeDir $r/run
Mutex file:$r/run default
ErrorLog $r/log/error.log
LogLevel warn
User nobody
Group nogroup
Listen 127.0.0.1:$p
ServerName localhost
TypesConfig /etc/mime.types
Include conf.modules.d/*.conf
IncludeOptional conf.d/*.conf
CONF
  printf 'LoadModule authz_core_module %s/mod_authz_core.so\nLoadModule dir_module %s/mod_dir.so\nLoadModule mime_module %s/mod_mime.so\nLoadModule setenvif_module %s/mod_setenvif.so\n' $M $M $M $M > "$a/conf.modules.d/00-base.conf"
  printf 'LoadModule mpm_prefork_module %s/mod_mpm_prefork.so\n' $M > "$a/conf.modules.d/00-mpm.conf"
  printf 'LoadModule proxy_module %s/mod_proxy.so\nLoadModule proxy_fcgi_module %s/mod_proxy_fcgi.so\n' $M $M > "$a/conf.modules.d/00-proxy.conf"
  if [ "$modphp" = yes ]; then
    # RHEL's php package installs mod_php as modules/libphp.so, a name
    # without its version; here a link to Ubuntu's.
    mkdir -p "$a/modules" && ln -s $M/libphp8.3.so "$a/modules/libphp.so"
    printf '<IfModule !mod_php5.c>\n  <IfModule !mod_php7.c>\n    <IfModule prefork.c>\n      LoadModule php_module modules/libphp.so\n    </IfModule>\n  </IfModule>\n</IfModule>\n' > "$a/conf.modules.d/20-php.conf"
  fi
  # php.conf as RHEL 9 ships it (gitlab.com/redhat/centos-stream/rpms/php,
  # c9s), from the repository's test of it.
  python3 -I -c 'import re,sys; print(re.search(r"const rhelPHPConf = `(.*?)`", open(sys.argv[1]).read(), re.S).group(1), end="")' \
    "$repo/internal/sitesource/apachehandler_test.go" | sed "s|/run/php-fpm/|$r/run/php-fpm/|g" > "$a/conf.d/php.conf"
  vhost "$r" "$p" "$a/conf.d/blog.conf" "$lines"
}

# vhost R PORT FILE LINES writes the website's virtual host: LINES are its
# lines, each after a "~", and @ in them is R.
vhost() {
  { printf '<VirtualHost 127.0.0.1:%s>\n    ServerName blog.example.test\n    DocumentRoot %s/var/www/blog\n' "$2" "$1"
    [ -z "$4" ] || tr '~' '\n' <<<"$4" | sed "s|@|$1|g; s|^|    |"
    printf '</VirtualHost>\n'; } > "$3"
  printf '%s\n' "$index" > "$1/var/www/blog/index.php"
}

# fpm R MAIN starts a PHP-FPM on its own main configuration MAIN (written
# with R's pid and log); EXTRA are its other options.
fpm() {
  local r=$1 main=$2; shift 2
  php-fpm8.3 -n -y "$main" "$@"
  for _ in $(seq 40); do [ -S "$(sed -n 's/^listen = //p' "$r"/etc/php*/*.conf "$r"/etc/php/*/fpm/pool.d/*.conf "$r"/etc/php-fpm.d/*.conf 2>/dev/null | head -n1)" ] && break; sleep 0.25; done
}

# run CASE R CONF VHOST VERSIONS EXPECT... starts the case's Apache, asks
# the website's index.php, plans the move, stops the Apache and its PHP-FPMs,
# and checks EXPECT: "sapi=NAME", "carries NAME=VALUE[ locked]",
# "nocarry NAME", "note TEXT" (a NOTE or INFO line holding TEXT) and
# "phpsource VALUE".
run() {
  local c=$1 r=$2 conf=$3 vh=$4 versions=$5; shift 5
  local p; p=$(sed -n 's/^Listen 127.0.0.1://p' "$conf")
  say "### $c"
  say "  the files Apache reads, R left out:"
  apache2 -f "$conf" -t -D DUMP_INCLUDES 2>/dev/null | sed -n '2,$p' | sed "s|$r||g; s/^/    /"
  say "  the virtual host ($vh):"
  sed "s|$r||g; s/^/    /" "$r$vh"
  say "  apache2 -t: $(apache2 -f "$conf" -t 2>&1 | sed "s|$r||g")"
  say "  PHP modules Apache loads (apache2 -M): $(apache2 -f "$conf" -M 2>/dev/null | grep -oE '^ (php[0-9]*|proxy_fcgi)_module' | tr -d ' ' | paste -sd' ' || true)"
  apache2 -f "$conf" -k start
  for _ in $(seq 40); do [ -f "$(sed -n 's/^PidFile //p' "$conf")" ] && break; sleep 0.25; done
  sleep 1
  local body; body=$(curl -s -H "Host: blog.example.test" "http://127.0.0.1:$p/index.php")
  local live=${body% sapi=*} sapi=${body##*sapi=}
  say "  PHP answered: $live(sapi=$sapi)"
  PROOF_ROOT=$r PROOF_CONF=$conf PROOF_VHOST=$vh PROOF_VERSIONS=$versions \
    bash -c 'cd "$1" && umask 022 && GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} go test ./internal/hostaccounts -run "^TestProofMainPHPPlan$" -count=1 -v' _ "$repo" > "$work/$c.log" 2>&1 || true
  check "$(grep -cE '^--- PASS: TestProofMainPHPPlan ' "$work/$c.log")" 1 "$c: the repository's code planned the move (go test ./internal/hostaccounts -run TestProofMainPHPPlan)"
  grep -E '^(PHPSOURCE|SITE|NOTE|INFO|REFUSED) ' "$work/$c.log" | sed "s|$r||g; s/^/    plan: /" || true
  kill -TERM "$(cat "$(sed -n 's/^PidFile //p' "$conf")")"
  for pf in "$r"/run/*.pid "$r"/run/php/*.pid "$r"/run/php-fpm/*.pid; do
    [ -f "$pf" ] && [ "$pf" != "$(sed -n 's/^PidFile //p' "$conf")" ] && kill -QUIT "$(cat "$pf")"
  done
  for _ in $(seq 40); do pgrep -f -- "$r" >/dev/null || break; sleep 0.25; done
  check "$(pgrep -f -- "$r" | wc -l)" 0 "$c: its Apache and PHP-FPM stopped, none left"
  check "$sapi" "${1#sapi=}" "$c: the PHP that ran the website is $sapi"
  shift
  for e in "$@"; do
    case $e in
      carries\ *)
        local want=${e#carries } n v lock=took
        n=${want%%=*} v=${want#*=}
        case $v in *\ locked) v=${v% locked}; lock=refused;; esac
        check "$(grep -c "^SITE blog.example.test carries $n=$v$( [ $lock = refused ] && echo ' locked') " "$work/$c.log")" 1 "$c: the plan carries $want"
        # ini_set refuses a per-directory setting (max_input_vars) whatever
        # set it, so there only its value tells.
        if [ "$n" = max_input_vars ] && [ $lock = took ]; then
          check "$(sed -n "s/.*$n=\([^ ]*\) .*/\1/p" <<<"$live")" "$v" "$c: PHP applied $n=$v, as the plan carries it"
        else
          check "$(sed -n "s/.*$n=\([^ ]*\) \([a-z]*\).*/\1 \2/p" <<<"$live")" "$v $lock" "$c: PHP applied $n=$v ($lock ini_set), as the plan carries it"
        fi;;
      nocarry\ *)
        local n=${e#nocarry }
        check "$(grep -c "^SITE blog.example.test carries $n=" "$work/$c.log")" 0 "$c: the plan carries no $n"
        check "$(sed -n "s/.*$n=\([^ ]*\) .*/\1/p" <<<"$live")" "${default[$n]}" "$c: PHP applied its own $n, ${default[$n]}";;
      note\ *)
        local text=${e#note }
        check "$(grep -E '^(NOTE|INFO) ' "$work/$c.log" | grep -cF -- "$text" | sed 's/^[1-9][0-9]*$/named/')" named "$c: the plan says: ...$text...";;
      phpsource\ *)
        check "$(sed -n 's/^PHPSOURCE blog.example.test "\(.*\)"$/\1/p' "$work/$c.log")" "${e#phpsource }" "$c: the plan's PHP version is '${e#phpsource }'";;
    esac
  done
  say
}

vhostlines="php_value memory_limit 111M~php_value max_execution_time 17"

# A: Debian with mod_php and php8.3-fpm.conf both enabled.
R=$work/debian-both/root; P=$(port)
debian "$R" "$P" "php8.3 proxy proxy_fcgi" "php8.3-fpm" "$vhostlines"
pool "$R" /etc/php/8.3/fpm/pool.d/www.conf www "$R/run/php/php8.3-fpm.sock" "php_admin_value[memory_limit] = 300M" "php_value[max_input_vars] = 2345"
pool "$R" /etc/php/8.3/fpm/pool.d/zz-other.conf other "$R/run/php/other.sock" "php_value[memory_limit] = 99M"
printf '[global]\npid = %s/run/php/php-fpm.pid\nerror_log = %s/log/php-fpm.log\ninclude = %s/etc/php/8.3/fpm/pool.d/*.conf\n' "$R" "$R" "$R" > "$R/fpm.conf"
fpm "$R" "$R/fpm.conf"
run debian-both "$R" "$R/etc/apache2/apache2.conf" /etc/apache2/sites-enabled/blog.conf "== /usr/sbin/php-fpm8.3 $fpmline" \
  sapi=fpm-fcgi "carries memory_limit=300M locked" "carries max_input_vars=2345" "nocarry max_execution_time" \
  "note php_value memory_limit: the old server's own Apache configuration hands PHP files to PHP-FPM" "phpsource php8.3-fpm"

# B: as A, and the virtual host hands PHP files to mod_php in its own <FilesMatch>.
R=$work/debian-own/root; P=$(port)
debian "$R" "$P" "php8.3 proxy proxy_fcgi" "php8.3-fpm" "$vhostlines~<FilesMatch \"\\.php\$\">~    SetHandler application/x-httpd-php~</FilesMatch>"
pool "$R" /etc/php/8.3/fpm/pool.d/www.conf www "$R/run/php/php8.3-fpm.sock" "php_admin_value[memory_limit] = 300M" "php_value[max_input_vars] = 2345"
printf '[global]\npid = %s/run/php/php-fpm.pid\nerror_log = %s/log/php-fpm.log\ninclude = %s/etc/php/8.3/fpm/pool.d/*.conf\n' "$R" "$R" "$R" > "$R/fpm.conf"
fpm "$R" "$R/fpm.conf"
run debian-own "$R" "$R/etc/apache2/apache2.conf" /etc/apache2/sites-enabled/blog.conf "== /usr/sbin/php-fpm8.3 $fpmline" \
  sapi=apache2handler "carries memory_limit=111M" "carries max_execution_time=17" "nocarry max_input_vars" "phpsource php8.3-fpm"

# C: Debian with PHP-FPM alone; the virtual host's line for mod_php in <IfModule>.
R=$work/debian-fpm/root; P=$(port)
debian "$R" "$P" "proxy proxy_fcgi" "php8.3-fpm" "<IfModule mod_php.c>~    php_value memory_limit 111M~</IfModule>"
pool "$R" /etc/php/8.3/fpm/pool.d/www.conf www "$R/run/php/php8.3-fpm.sock" "php_admin_value[memory_limit] = 300M" "php_value[max_input_vars] = 2345"
pool "$R" /etc/php/8.3/fpm/pool.d/zz-other.conf other "$R/run/php/other.sock" "php_value[memory_limit] = 99M"
printf '[global]\npid = %s/run/php/php-fpm.pid\nerror_log = %s/log/php-fpm.log\ninclude = %s/etc/php/8.3/fpm/pool.d/*.conf\n' "$R" "$R" "$R" > "$R/fpm.conf"
fpm "$R" "$R/fpm.conf"
run debian-fpm "$R" "$R/etc/apache2/apache2.conf" /etc/apache2/sites-enabled/blog.conf "== /usr/sbin/php-fpm8.3 $fpmline" \
  sapi=fpm-fcgi "carries memory_limit=300M locked" "carries max_input_vars=2345" "nocarry max_execution_time" "phpsource php8.3-fpm"

# D: RHEL with mod_php loaded (prefork); one PHP-FPM pool runs beside it.
R=$work/rhel-modphp/root; P=$(port)
rhel "$R" "$P" yes "php_value memory_limit 111M"
pool "$R" /etc/php-fpm.d/www.conf www "$R/run/php-fpm/www.sock" "php_admin_value[memory_limit] = 300M" "php_value[max_input_vars] = 2345"
printf '[global]\npid = %s/run/php-fpm/php-fpm.pid\nerror_log = %s/log/php-fpm.log\ninclude = %s/etc/php-fpm.d/*.conf\n' "$R" "$R" "$R" > "$R/fpm.conf"
fpm "$R" "$R/fpm.conf"
run rhel-modphp "$R" "$R/etc/httpd/conf/httpd.conf" /etc/httpd/conf.d/blog.conf "== /usr/sbin/php-fpm $fpmline" \
  sapi=apache2handler "carries memory_limit=111M" "nocarry max_input_vars" "note /etc/httpd/conf.d/php.conf line" "phpsource php8.3-fpm" \
  "note the file Apache loads it from does not name its version. The old server's PHP-FPM is PHP 8.3"

# E: RHEL without mod_php: php.conf hands PHP files to www.sock; two pools.
R=$work/rhel-fpm/root; P=$(port)
rhel "$R" "$P" no "<IfModule mod_php.c>~    php_value memory_limit 111M~</IfModule>"
pool "$R" /etc/php-fpm.d/www.conf www "$R/run/php-fpm/www.sock" "php_admin_value[memory_limit] = 300M" "php_value[max_input_vars] = 2345"
pool "$R" /etc/php-fpm.d/zz-other.conf other "$R/run/php-fpm/other.sock" "php_value[memory_limit] = 99M"
printf '[global]\npid = %s/run/php-fpm/php-fpm.pid\nerror_log = %s/log/php-fpm.log\ninclude = %s/etc/php-fpm.d/*.conf\n' "$R" "$R" "$R" > "$R/fpm.conf"
fpm "$R" "$R/fpm.conf"
run rhel-fpm "$R" "$R/etc/httpd/conf/httpd.conf" /etc/httpd/conf.d/blog.conf "== /usr/sbin/php-fpm $fpmline" \
  sapi=fpm-fcgi "carries memory_limit=300M locked" "carries max_input_vars=2345" "nocarry max_execution_time"

# F: Plesk's dedicated PHP-FPM for the domain: the file in the shape Plesk
# generates it (server.go cites the posts that print it), read by a real
# PHP-FPM started as Plesk's unit starts it (--fpm-config, no -p).
R=$work/plesk-dedicated/root; P=$(port)
D=$R/var/www/vhosts/system/blog.example.test
debian "$R" "$P" "proxy proxy_fcgi" "" "<FilesMatch \"\\.php\$\">~    SetHandler \"proxy:unix://$D/php-fpm.sock|fcgi://127.0.0.1:9000\"~</FilesMatch>"
mkdir -p "$D/etc" && chmod 711 "$D"
cat > "$D/etc/php-fpm.conf" <<CONF
; The proof's file, in the shape of the one Plesk generates for a domain's
; dedicated PHP-FPM.
[global]
error_log = $R/log/blog.example.test-php-fpm.log
log_level = notice

[blog.example.test]
user = nobody
group = nogroup
listen = php-fpm.sock
listen.mode = 0666
pm = ondemand
pm.max_children = 2
prefix = $R/var/www/vhosts/system/\$pool
php_value[memory_limit] = 222M
php_admin_value[max_execution_time] = 77
CONF
php-fpm8.3 -n --fpm-config "$D/etc/php-fpm.conf" --pid "$R/run/php/dedicated.pid"
for _ in $(seq 40); do [ -S "$D/php-fpm.sock" ] && break; sleep 0.25; done
say "  (plesk-dedicated) PHP-FPM listens at: $(ls "$D"/php-fpm.sock | sed "s|$R||")"
run plesk-dedicated "$R" "$R/etc/apache2/apache2.conf" /etc/apache2/sites-enabled/blog.conf \
  "$(printf '== /usr/sbin/php-fpm PHP 8.2.13 (fpm-fcgi) (built: Nov 21 2023 00:00:00) (NTS)\n== /opt/plesk/php/8.3/sbin/php-fpm %s' "$fpmline")" \
  sapi=fpm-fcgi "carries memory_limit=222M" "carries max_execution_time=77 locked" "nocarry max_input_vars" "phpsource " \
  "note does not say which PHP version Plesk started it with; the old server runs PHP 8.2, 8.3"

say "## $pass passed, $fail failed"
# Every Apache and PHP-FPM of the run names a file below $work/ (this
# script's own command line names $work alone).
say "processes left from $work/: $(pgrep -f -- "$work/" | wc -l)"
[ "$fail" -eq 0 ]
