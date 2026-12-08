#!/usr/bin/env bash
# Proof: an Apache virtual host's PHP lines inside <IfModule> for PHP's
# module and inside the <Directory> section for the document root, for a
# website whose PHP is mod_php: what mod_php applied on a running Apache,
# beside what Sifruno's parser (ParseApacheLoaded) and the move's plan
# carry, both told which PHP module this Apache loads by its own list of
# loaded modules (apache2 -M, the move's ApacheModulesCommand).
#
# Run as root in a throwaway Ubuntu 24.04 container or VM with Apache 2.4
# and mod_php 8.3 (apache2, libapache2-mod-php8.3), curl, python3 and Go:
#   bash run.sh /path/to/the/repository /path/to/an/empty/work/folder
# It starts its own Apache with `apache2 -f WORK/apache/httpd.conf` only:
# its own PidFile, DefaultRuntimeDir and Mutex in WORK/apache/run, its own
# logs, and Listen 127.0.0.1 on a free port. It never reads or changes
# /etc/apache2 and never stops or signals any Apache but its own. The
# websites' files are in a new folder /tmp/sifruno-proof-apache-sections-www.XXXXXX
# (Apache's children run as nobody, who must read them), removed at the
# end. For the run it copies parse_test.go.txt into
# internal/sitesource/zz_proof_test.go and plan_test.go.txt into
# internal/hostaccounts/zz_proof_test.go, and removes both.
set -euo pipefail
repo=$(realpath "${1:?the repository}")
work=$(realpath -m "${2:?an empty work folder}")
here=$(cd "$(dirname "$0")" && pwd)
for b in /usr/sbin/apache2 /usr/lib/apache2/modules/libphp8.3.so /usr/lib/apache2/modules/mod_mpm_prefork.so /usr/lib/apache2/modules/mod_authz_core.so /usr/bin/curl /usr/bin/python3; do
  [ -e $b ] || { echo "$b is not installed" >&2; exit 1; }
done
for f in internal/sitesource/zz_proof_test.go internal/hostaccounts/zz_proof_test.go; do
  [ ! -e "$repo/$f" ] || { echo "$repo/$f is there already" >&2; exit 1; }
done
if [ -e "$work" ] && [ -n "$(ls -A "$work")" ]; then echo "$work is not empty" >&2; exit 1; fi
mkdir -p "$work"
AP=$work/apache
WWW=$(mktemp -d /tmp/sifruno-proof-apache-sections-www.XXXXXX)
chmod 755 "$WWW"
port=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
cleanup() {
  set +e
  rm -f "$repo/internal/sitesource/zz_proof_test.go" "$repo/internal/hostaccounts/zz_proof_test.go"
  if [ -f "$AP/run/httpd.pid" ]; then
    kill -TERM "$(cat "$AP/run/httpd.pid")"
    for _ in $(seq 40); do [ -f "$AP/run/httpd.pid" ] || break; sleep 0.25; done
  fi
  case "$WWW" in /tmp/sifruno-proof-apache-sections-www.*) rm -r -f -- "$WWW" ;; esac
}
trap cleanup EXIT

pass=0 fail=0
say() { printf '%s\n' "$*"; }
check() { if [ "$1" = "$2" ]; then say "PASS  $3"; pass=$((pass+1)); else say "FAIL  $3 (got $1, want $2)"; fail=$((fail+1)); fi; }
hide() { sed "s|$WWW|\$WWW|g; s|$work|\$WORK|g"; }
gotest() { # package test-file test-name, with PROOF_* in the environment; the test's whole output goes to WORK/package.log
  cp "$here/$2" "$repo/internal/$1/zz_proof_test.go"
  (cd "$repo" && umask 022 && GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} go test "./internal/$1" -run "^$3\$" -count=1 -v > "$work/$1.log" 2>&1) || true
  rm -f "$repo/internal/$1/zz_proof_test.go"
  check "$(grep -cE '^--- PASS: '"$3"' ' "$work/$1.log")" 1 "the repository's code ran: go test ./internal/$1 -run $3 passed"
  grep -E '^(PARSE|SITE|NOTE|INFO|REFUSED|MODULES) ' "$work/$1.log"
}

say "## An Apache virtual host's PHP lines in <IfModule> for PHP's module and in the document root's <Directory>"
say "# <IfModule NAME> holds when a loaded module has NAME, as its source file name or its LoadModule name,"
say "# exactly; PHP 8's module is php_module in mod_php.c (php-src sapi/apache2handler). A line in it applies"
say "# as a line outside it. Apache lays a <Directory> section for the document root over the virtual host's"
say "# own lines, and the root .htaccess over both; mod_php keeps a php_admin line over a later php_value"
say "# (merge_php_config, should_overwrite_per_dir_entry)."
apache2 -v | sed -n 1p | sed 's/^/  /'
say "  $(nm -D /usr/lib/apache2/modules/libphp8.3.so | grep -w php_module | sed 's/^[0-9a-f]* //') exported by libphp8.3.so, built from $(strings /usr/lib/apache2/modules/libphp8.3.so | grep -m1 'apache2handler/mod_php')"
mkdir -p "$AP/logs" "$AP/run"
cat > "$work/index.php" <<'PHP'
<?php
foreach (['memory_limit' => '64M', 'max_execution_time' => '5'] as $n => $v) {
    echo $n, '=', ini_get($n), ' ', ini_set($n, $v) !== false ? 'took' : 'refused', ' ';
}
echo 'sapi=', PHP_SAPI, "\n";
PHP
# Each website: a two-letter name, then its virtual host's lines; @ is its
# document root.
declare -A lines
lines[za]=""
lines[ma]="php_value max_execution_time 21|<IfModule php_module>|    php_value memory_limit 144M|</IfModule>"
lines[mb]="<IfModule mod_php.c>|    php_admin_value memory_limit 155M|</IfModule>|php_value max_execution_time 22"
lines[mc]="php_value max_execution_time 23|<IfModule !php_module>|    php_value memory_limit 99M|</IfModule>"
lines[md]="<Directory @>|    php_value memory_limit 166M|</Directory>"
lines[me]="php_value max_execution_time 24|<Directory @/>|    php_value memory_limit 177M|</Directory>"
lines[mf]="<Directory @>|    php_value memory_limit 188M|</Directory>|php_value memory_limit 111M|php_value max_execution_time 25"
lines[mg]="php_value memory_limit 111M|php_value max_execution_time 26|<Directory \"@\">|    php_value memory_limit 199M|</Directory>"
lines[mh]="php_value max_execution_time 27|<Directory @>|    php_admin_value memory_limit 155M|</Directory>"
lines[mi]="php_admin_value memory_limit 155M|php_value max_execution_time 28|<Directory @>|    php_value memory_limit 66M|</Directory>"
lines[mj]="php_value max_execution_time 29|<Directory @/sub>|    php_value memory_limit 133M|</Directory>"
lines[mk]="php_value memory_limit 66M|<Directory @>|    php_admin_value memory_limit 155M|    php_value memory_limit 77M|    php_value max_execution_time 31|</Directory>"
lines[ml]="<Directory @>|    php_admin_value memory_limit 155M|</Directory>|<Directory @/>|    php_value memory_limit 77M|    php_value max_execution_time 32|</Directory>"
lines[mm]="php_value max_execution_time 33|<IfModule mod_php.c>|    <Directory @>|        php_value memory_limit 122M|    </Directory>|</IfModule>"
lines[mn]="php_value max_execution_time 34|<IfModule mod_php7.c>|    php_value memory_limit 77M|</IfModule>|<IfModule mod_php.c>|    php_value memory_limit 144M|</IfModule>"
lines[mo]="php_value max_execution_time 35|<IfModule mod_php7.c>|    php_value memory_limit 77M|</IfModule>"
sites="ma mb mc md me mf mg mh mi mj mk ml mm mn mo"
for s in za $sites; do mkdir -p "$WWW/$s" && cp "$work/index.php" "$WWW/$s/"; done
mkdir -p "$WWW/mj/sub" && cp "$work/index.php" "$WWW/mj/sub/"
printf 'php_value memory_limit 99M\nphp_value max_execution_time 44\n' > "$WWW/mh/.htaccess"
chmod -R a+rX "$WWW"
{
  cat <<CONF
ServerRoot $AP
PidFile $AP/run/httpd.pid
DefaultRuntimeDir $AP/run
Mutex file:$AP/run default
ErrorLog $AP/logs/error.log
LogLevel warn
LoadModule mpm_prefork_module /usr/lib/apache2/modules/mod_mpm_prefork.so
LoadModule authz_core_module /usr/lib/apache2/modules/mod_authz_core.so
LoadModule php_module /usr/lib/apache2/modules/libphp8.3.so
User nobody
Group nogroup
Listen 127.0.0.1:$port
ServerName localhost
<FilesMatch "\.php\$">
    SetHandler application/x-httpd-php
</FilesMatch>
<Directory />
    AllowOverride None
</Directory>
<Directory $WWW>
    AllowOverride Options
</Directory>
CONF
  for s in za $sites; do
    printf '<VirtualHost 127.0.0.1:%s>\n    ServerName %s.example.test\n    DocumentRoot %s\n' "$port" "$s" "$WWW/$s"
    if [ -n "${lines[$s]}" ]; then
      tr '|' '\n' <<<"${lines[$s]}" | sed "s|@|$WWW/$s|g; s|^|    |"
    fi
    printf '</VirtualHost>\n'
  done
} > "$AP/httpd.conf"
say "  apache2 -t: $(apache2 -f "$AP/httpd.conf" -t 2>&1 | hide)"
apache2 -f "$AP/httpd.conf" -M > "$work/modules.txt" 2>/dev/null
say "  apache2 -M, the move's ApacheModulesCommand (httpd -M) on this Apache: $(sed -n 1p "$work/modules.txt") ... $(grep -c ' (s[ht][a-z]*)$' "$work/modules.txt") modules, PHP's:$(grep -E '^ php[57]?_module ' "$work/modules.txt" || echo ' none')"
apache2 -f "$AP/httpd.conf" -k start
for _ in $(seq 40); do [ -f "$AP/run/httpd.pid" ] && break; sleep 0.25; done
sleep 1
say "  Apache started from \$WORK/apache/httpd.conf only, pid $(cat "$AP/run/httpd.pid"), on 127.0.0.1:$port; its processes:"
pgrep -a -f -- "$AP/httpd.conf" | sed 's/^[0-9]*/   /' | hide | sort | uniq -c | sed 's/^ */    /'
body=$(curl -s -H "Host: za.example.test" "http://127.0.0.1:$port/index.php")
dmem=$(sed -n 's/.*memory_limit=\([^ ]*\) .*/\1/p' <<<"$body") dmet=$(sed -n 's/.*max_execution_time=\([^ ]*\) .*/\1/p' <<<"$body")
say "  za.example.test, a virtual host without PHP lines, shows mod_php's own values: ${body% sapi=*} (sapi=${body##*sapi=})"
say "  The virtual hosts (\$WWW/SITE is each one's DocumentRoot):"
sed -n '/^<VirtualHost/,$p' "$AP/httpd.conf" | grep -Ev '^(<VirtualHost .*|</VirtualHost>|    DocumentRoot .*)$' |
  grep -v '^    ServerName za\.' | sed "s|$WWW|\$WWW|g; s|^    ServerName |  - |; s|^    |      |"
say "  mh.example.test's .htaccess: $(paste -sd';' "$WWW/mh/.htaccess" | sed 's/;/; /g')"
say
say "  Each website's index.php prints memory_limit and max_execution_time, tries ini_set on each, and names"
say "  the PHP that ran it. Beside it: what Sifruno's parser reads from the virtual host (PARSE, parse_test.go.txt)"
say "  and what the move's plan carries with the root .htaccess (SITE and NOTE, plan_test.go.txt), both by the"
say "  repository's own code. A carried setting's value and lock should be PHP's; where PHP applied a line the"
say "  copy does not carry, the plan should name that line."
PROOF_CONF=$AP/httpd.conf PROOF_MODULES=$work/modules.txt PROOF_SITES="$sites" gotest sitesource parse_test.go.txt TestProofApachePHPSections > "$work/parse.txt"
grep -E '^(PASS|FAIL) ' "$work/parse.txt" || true
say "  The parser read that list as: $(sed -n 's/^MODULES //p' "$work/parse.txt")"
check "$(sed -n 's/^MODULES //p' "$work/parse.txt")" "known=true php=8" "ParseApacheModules: Apache's list names PHP 8's module"
PROOF_CONF=$AP/httpd.conf PROOF_MODULES=$work/modules.txt PROOF_WWW=$WWW PROOF_SITES="$sites" gotest hostaccounts plan_test.go.txt TestProofApachePHPSectionsPlan > "$work/plan.txt"
grep -E '^(PASS|FAIL) ' "$work/plan.txt" || true
for s in $sites; do
  body=$(curl -s -H "Host: $s.example.test" "http://127.0.0.1:$port/index.php")
  say "  $s.example.test:"
  grep -E "^PARSE $s\.example\.test " "$work/parse.txt" | cut -d' ' -f3- | hide | sed 's/^/      parser: /'
  grep -E "^(SITE|NOTE|INFO|REFUSED) $s\.example\.test " "$work/plan.txt" | cut -d' ' -f1,3- | hide | sed 's/^/      plan: /'
  live=${body% sapi=*} sapi=${body##*sapi=}
  say "      PHP ($sapi): $live"
  for n in memory_limit max_execution_time; do
    got=$(sed -n "s/.*$n=\([^ ]*\) \([a-z]*\).*/\1 \2/p" <<<"$live")
    if [ -z "$got" ]; then check "no answer" "an answer" "$s.example.test: $n: PHP answered"; continue; fi
    line=$(grep "^SITE $s\.example\.test carries $n=" "$work/plan.txt" || true)
    if [ -n "$line" ]; then
      v=$(sed "s/^SITE [^ ]* carries $n=\([^ ]*\).*/\1/" <<<"$line")
      if grep -q " locked " <<<"$line"; then want="$v refused"; else want="$v took"; fi
      check "$got" "$want" "$s.example.test: $n: the copy carries what PHP applied ($want)"
    else
      if [ $n = memory_limit ]; then want="$dmem took"; else want="$dmet took"; fi
      if [ "$got" = "$want" ]; then
        check "$got" "$want" "$s.example.test: $n: PHP applied its own default, and the copy carries none"
      else
        named=$(grep -c "^NOTE $s\.example\.test .*$n" "$work/plan.txt" || true)
        check "$([ "$named" -gt 0 ] && echo named || echo silent)" named "$s.example.test: $n: PHP applied $got from a line the copy does not carry, and the plan names that line"
      fi
    fi
  done
done
sub=$(curl -s -H "Host: mj.example.test" "http://127.0.0.1:$port/sub/index.php")
say "  mj.example.test/sub/: PHP: ${sub% sapi=*}"
named=$(grep -c "^NOTE mj\.example\.test .*memory_limit: it is inside <Directory /var/www/blog/sub>" "$work/plan.txt" || true)
check "$(sed -n 's/^memory_limit=\([^ ]*\) .*/\1/p' <<<"$sub"),$named" "133M,1" "mj.example.test: the <Directory> line for a subfolder applied in sub/ only; the copy does not carry it, and the plan names it"
for s in mn mo; do
  named=$(grep -c "^NOTE $s\.example\.test .*memory_limit: it is inside <IfModule mod_php7\.c> .*(httpd -M) names PHP 8's module, php_module, so the line did nothing on the old server" "$work/plan.txt" || true)
  check "$named" 1 "$s.example.test: the plan says the line in <IfModule mod_php7.c> did nothing, as Apache's list names PHP 8's php_module"
done
info=$(grep -c '^INFO ' "$work/plan.txt" || true)
check "$info" 0 "no website gets a note that Sifruno took the old server's PHP version from its <IfModule> sections: Apache's list said it"
named=$(grep -c "^NOTE mc\.example\.test .*memory_limit: it is inside <IfModule !php_module>.*did nothing" "$work/plan.txt" || true)
check "$named" 1 "mc.example.test: the plan says the line in <IfModule !php_module> did nothing"
say "  Apache's error log (\$WORK/apache/logs/error.log), PHP warnings and errors:"
{ grep -iE 'php|error' "$AP/logs/error.log" | grep -v 'resuming normal operations\|AH00163\|AH00094' || say "    (none)"; } | hide | sed 's/^/    /'
kill -TERM "$(cat "$AP/run/httpd.pid")"
for _ in $(seq 40); do [ -f "$AP/run/httpd.pid" ] || break; sleep 0.25; done
sleep 1
left=$({ pgrep -f -- "$AP/httpd.conf" || true; } | wc -l)
listening=$(python3 -c "import socket,sys; s=socket.socket(); sys.exit(0 if s.connect_ex(('127.0.0.1', $port)) == 0 else 1)" && echo yes || echo no)
check "$left,$listening,$([ -f "$AP/run/httpd.pid" ] && echo pid || echo nopid)" "0,no,nopid" "the proof's Apache stopped: no process runs from \$WORK/apache/httpd.conf, nothing listens on its port, and its PidFile is gone"
say
say "passed $pass, failed $fail"
[ "$fail" = 0 ]
