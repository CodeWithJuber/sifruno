#!/usr/bin/env bash
# Proof: PHP settings a move from another Linux server now carries, on
# real servers where this container has them.
#   1. An Apache virtual host's php_value, php_flag, php_admin_value and
#      php_admin_flag lines, for a website whose PHP is mod_php: what
#      mod_php applied, beside what Sifruno carries.
#   2. PHP-FPM pools read through include lines from a folder outside the
#      pool folders, one pool file including another: what PHP-FPM applied,
#      beside what Sifruno's FPMPoolsCommand reads and the plan carries.
#   3. A DirectAdmin-shaped OpenLiteSpeed: /etc/openlitespeed with each
#      user's virtual hosts in DirectAdmin's users' folder, a domain's -80
#      and -443 virtual hosts, .inc files handed to LSPHP: what OpenLiteSpeed
#      and LSPHP did, beside what Sifruno's OLSConfigCommand lists and the
#      plan carries, and Sifruno's own rule for .inc files on this
#      OpenLiteSpeed.
# Run as root in a throwaway Ubuntu 24.04 container or VM with Apache 2.4
# and mod_php 8.3 (apache2, libapache2-mod-php8.3), PHP-FPM 8.3
# (php8.3-fpm), OpenLiteSpeed 1.9 with lsphp83 in /usr/local/lsws, openssl,
# curl and Go, with Apache, PHP-FPM and OpenLiteSpeed stopped, from the
# repository root:
#   bash docs/proofs/server-move-modphp-pools/run.sh /path/to/empty/work/dir
# It runs Apache and PHP-FPM from configuration in the work folder on
# 127.0.0.1:8299 and 127.0.0.1:8298 and sockets in
# /run/sifruno-proof-modphp-pools, with the websites' files in
# /srv/sifruno-proof-modphp-pools; for part 2 it moves
# /etc/php/8.3/fpm/php-fpm.conf aside, writes the proof's in its place with
# pools in /etc/sifruno-proof-fpm and /srv/sifruno-proof-fpm-outside, and
# puts the installed one back; for part 3 it adds the user dabob, writes
# /etc/openlitespeed, /usr/local/directadmin, /usr/local/php83 and
# /home/dabob, makes /usr/local/lsws/conf/httpd_config.conf a link to
# /etc/openlitespeed/httpd_config.conf, serves 127.0.0.1:8297 and :8296, and
# removes all of it and puts the package's file back; and it copies test
# files into the repository for the run.
set -euo pipefail
work=$(realpath -m "${1:?a work folder}")
proof=$PWD/docs/proofs/server-move-modphp-pools
WWW=/srv/sifruno-proof-modphp-pools RUN=/run/sifruno-proof-modphp-pools
DEBMAIN=/etc/php/8.3/fpm/php-fpm.conf FPMX=/etc/sifruno-proof-fpm OUTSIDE=/srv/sifruno-proof-fpm-outside
LSWS=/usr/local/lsws ETCOLS=/etc/openlitespeed DAUSERS=/usr/local/directadmin/data/users PHP83=/usr/local/php83 RULES=/srv/sifruno-proof-da-rules
LSCONF=$LSWS/conf/httpd_config.conf
for b in /usr/sbin/apache2 /usr/sbin/php-fpm8.3 /usr/lib/apache2/modules/libphp8.3.so /usr/bin/curl /usr/bin/openssl $DEBMAIN $LSWS/bin/openlitespeed $LSWS/lsphp83/bin/lsphp $LSCONF; do
  [ -e $b ] || { echo "$b is not installed" >&2; exit 1; }
done
if pgrep -x 'apache2|php-fpm8.3|openlitespeed|lshttpd|litespeed' >/dev/null; then echo "Apache, PHP-FPM or OpenLiteSpeed is running already" >&2; exit 1; fi
if id dabob >/dev/null 2>&1; then echo "the user dabob is there already" >&2; exit 1; fi
for p in $WWW $RUN $FPMX $OUTSIDE $ETCOLS /usr/local/directadmin $PHP83 /home/dabob $RULES; do
  [ ! -e $p ] || { echo "$p is there already" >&2; exit 1; }
done
mkdir -p "$work"
AP=$work/apache FPM=$work/fpm AP2=$work/apache-fpm
cleanup() {
  set +e
  rm -f internal/hostaccounts/zz_proof_test.go internal/sitesource/zz_proof_test.go internal/olsweb/zz_proof_test.go
  [ -f $AP/httpd.pid ] && apache2 -f $AP/httpd.conf -k stop 2>/dev/null
  [ -f $FPM/php-fpm.pid ] && kill -QUIT "$(cat $FPM/php-fpm.pid)" 2>/dev/null
  [ -f $AP2/httpd.pid ] && apache2 -f $AP2/httpd.conf -k stop 2>/dev/null
  [ -f $RUN/fpm.pid ] && kill -QUIT "$(cat $RUN/fpm.pid)" 2>/dev/null
  sleep 1
  [ -f $work/php-fpm.conf.installed ] && mv $work/php-fpm.conf.installed $DEBMAIN
  if [ -f $work/httpd_config.conf.package ]; then
    $LSWS/bin/lswsctrl stop >/dev/null 2>&1
    sleep 2
    pkill -u dabob 2>/dev/null
    rm -f $LSCONF && cp -p $work/httpd_config.conf.package $LSCONF
  fi
  id dabob >/dev/null 2>&1 && userdel dabob
  rm -rf $WWW $RUN $FPMX $OUTSIDE $ETCOLS /usr/local/directadmin $PHP83 /home/dabob $RULES
}
trap cleanup EXIT

pass=0 fail=0
say() { printf '%s\n' "$*"; }
check() { if [ "$1" = "$2" ]; then say "PASS  $3"; pass=$((pass+1)); else say "FAIL  $3 (got $1, want $2)"; fail=$((fail+1)); fi; }
gotest() { # package test-file test-name, with PROOF_* in the environment
  cp "$proof/$2" "internal/$1/zz_proof_test.go"
  (umask 022; go test "./internal/$1" -run "$3" -count=1 -v 2>&1) | grep -E '^(SITE|NOTE|REFUSED|POOLS|LIST) ' | sed "s|$work|\$WORK|g"
  rm -f "internal/$1/zz_proof_test.go"
}

say "## 1. An Apache virtual host's PHP lines, for a website whose PHP is mod_php"
say "# mod_php keeps the last line for a name in a section, whatever its kind; a php_admin line locks the"
say "# setting; a .htaccess php_value goes over the virtual host's php_value but not its php_admin line;"
say "# a line inside <Directory> applies to that folder only (php-src sapi/apache2handler/apache_config.c)."
say "# mod_php runs only the scripts handed to it, so a website whose PHP is PHP-FPM ignores these lines."
apache2 -v | sed -n 1p | sed 's/^/  /'
php-fpm8.3 -v | sed -n 1p | sed 's/^/  /'
mkdir -p $AP/logs $AP/run $AP2/logs $FPM $RUN
cat > $work/index.php <<'PHP'
<?php
foreach (['memory_limit' => '64M', 'max_execution_time' => '5'] as $n => $v) {
    echo $n, '=', ini_get($n), ' ', ini_set($n, $v) !== false ? 'took' : 'refused', ' ';
}
echo 'sapi=', PHP_SAPI, "\n";
PHP
sites="a b c d e f g h i"
for s in $sites; do mkdir -p $WWW/$s && cp $work/index.php $WWW/$s/; done
mkdir -p $WWW/c/sub && cp $work/index.php $WWW/c/sub/
printf 'php_value memory_limit 99M\nphp_value max_execution_time 44\n' > $WWW/a/.htaccess
chmod -R a+rX $WWW
cat > $FPM/php-fpm.conf <<CONF
[global]
pid = $FPM/php-fpm.pid
error_log = $FPM/error.log
include = $FPM/pool.conf
CONF
cat > $FPM/pool.conf <<CONF
[proof]
user = nobody
group = nogroup
listen = $RUN/proof.sock
listen.mode = 0666
pm = static
pm.max_children = 1
CONF
vh() { # site, then its lines
  printf '<VirtualHost 127.0.0.1:8299>\n    ServerName %s.example.test\n    DocumentRoot %s\n' $1 $WWW/$1
  shift
  for l in "$@"; do printf '    %s\n' "$l"; done
  printf '</VirtualHost>\n'
}
{
  cat <<CONF
ServerRoot $AP
PidFile $AP/httpd.pid
ErrorLog $AP/logs/error.log
LogLevel warn
LoadModule mpm_prefork_module /usr/lib/apache2/modules/mod_mpm_prefork.so
LoadModule authz_core_module /usr/lib/apache2/modules/mod_authz_core.so
LoadModule proxy_module /usr/lib/apache2/modules/mod_proxy.so
LoadModule proxy_fcgi_module /usr/lib/apache2/modules/mod_proxy_fcgi.so
LoadModule php_module /usr/lib/apache2/modules/libphp8.3.so
User nobody
Group nogroup
Listen 127.0.0.1:8299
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
  vh a "php_value memory_limit 111M" "php_admin_value max_execution_time 17"
  vh b "php_value memory_limit 111M" "php_value memory_limit 122M"
  vh c "php_value max_execution_time 25" "<Directory $WWW/c/sub>" "    php_value memory_limit 133M" "</Directory>"
  vh d "php_admin_value memory_limit 155M" "php_value memory_limit 66M"
  vh e "php_value memory_limit 66M" "php_admin_value memory_limit 155M" "php_flag display_errors on"
  vh f "<FilesMatch \\.php\$>" "    SetHandler \"proxy:unix:$RUN/proof.sock|fcgi://localhost\"" "</FilesMatch>" "php_value memory_limit 111M" "php_admin_value max_execution_time 17"
  vh g "php_admin_flag engine off"
  vh h "php_value max_execution_time 21" "<IfModule mod_php.c>" "    php_value memory_limit 144M" "</IfModule>"
  vh i "php_value Memory_Limit 50M" "php_value max_execution_time 22"
} > $AP/httpd.conf
php-fpm8.3 -y $FPM/php-fpm.conf
apache2 -f $AP/httpd.conf -k start
sleep 1
ini=/etc/php/8.3/apache2/php.ini
dmem=$(sed -n 's/^memory_limit *= *//p' $ini) dmet=$(sed -n 's/^max_execution_time *= *//p' $ini)
say "  mod_php's own memory_limit and max_execution_time ($ini): $dmem, $dmet"
fini=/etc/php/8.3/fpm/php.ini
say "  PHP-FPM's ($fini): $(sed -n 's/^memory_limit *= *//p' $fini), $(sed -n 's/^max_execution_time *= *//p' $fini)"
say "  The virtual hosts, on Apache at 127.0.0.1:8299 (the whole file is $AP/httpd.conf):"
sed -n '/^<VirtualHost/,$p' $AP/httpd.conf | grep -Ev '^(<VirtualHost .*|</VirtualHost>|    DocumentRoot .*)$' |
  sed "s|$work|\$WORK|g; s|^    ServerName |  - |; s|^    |      |"
say "  a.example.test's .htaccess: $(paste -sd';' $WWW/a/.htaccess | sed 's/;/; /g')"
say
say "  Each website's index.php prints memory_limit and max_execution_time, tries ini_set on each, and"
say "  names the PHP that ran it. What PHP applied, beside what Sifruno carries from the same files by the"
say "  broker's own code (modphp_test.go.txt). A carried setting's value and lock should match PHP's;"
say "  where PHP applied a line the copy does not carry, the plan should name that line:"
PROOF_CONF=$AP/httpd.conf PROOF_POOL=$FPM/pool.conf PROOF_WWW=$WWW PROOF_SITES="$sites" \
  gotest hostaccounts modphp_test.go.txt TestProofModPHP > "$work/modphp.txt"
for s in $sites; do
  body=$(curl -s -H "Host: $s.example.test" http://127.0.0.1:8299/index.php)
  say "  $s.example.test:"
  grep -E "^(SITE|NOTE|REFUSED) $s\.example\.test " "$work/modphp.txt" | cut -d' ' -f1,3- |
    sed "s|$WWW|\$WWW|g; s/^/      Sifruno: /"
  if [ $s = g ]; then
    say "      Apache sent: $(head -c 40 <<<"$body" | head -1)..."
    refused=$(grep -c "^REFUSED g\.example\.test .*engine" "$work/modphp.txt" || true)
    check "$(head -c 5 <<<"$body"),$refused" "<?php,1" "g.example.test: mod_php ran none of the website's PHP (Apache sent the file itself), and the move refuses the website"
    continue
  fi
  live=${body% sapi=*} sapi=${body##*sapi=}
  say "      PHP ($sapi): $live"
  for n in memory_limit max_execution_time; do
    got=$(sed -n "s/.*$n=\([^ ]*\) \([a-z]*\).*/\1 \2/p" <<<"$live")
    if [ -z "$got" ]; then check "no answer" "an answer" "$s.example.test: $n: PHP answered"; continue; fi
    line=$(grep "^SITE $s\.example\.test carries $n=" "$work/modphp.txt" || true)
    if [ -n "$line" ]; then
      v=$(sed "s/^SITE [^ ]* carries $n=\([^ ]*\).*/\1/" <<<"$line")
      if grep -q " locked " <<<"$line"; then want="$v refused"; else want="$v took"; fi
      check "$got" "$want" "$s.example.test: $n: the copy carries what PHP applied ($want)"
    else
      if [ $n = memory_limit ]; then want="$dmem took"; else want="$dmet took"; fi
      if [ "$got" = "$want" ]; then
        check "$got" "$want" "$s.example.test: $n: PHP applied its own default, and the copy carries none"
      else
        named=$(grep -c "^NOTE $s\.example\.test .*$n" "$work/modphp.txt" || true)
        check "$([ "$named" -gt 0 ] && echo named || echo silent)" named "$s.example.test: $n: PHP applied $got from a line the copy does not carry, and the plan names that line"
      fi
    fi
  done
done
sub=$(curl -s -H "Host: c.example.test" http://127.0.0.1:8299/sub/index.php)
say "  c.example.test/sub/: PHP: ${sub% sapi=*}"
named=$(grep -c "^NOTE c\.example\.test .*memory_limit: it is inside <Directory" "$work/modphp.txt" || true)
check "$(sed -n 's/^memory_limit=\([^ ]*\) .*/\1/p' <<<"$sub"),$named" "133M,1" "c.example.test: the <Directory> line applied in sub/ only; the copy does not carry it, and the plan names it"
apache2 -f $AP/httpd.conf -k stop
kill -QUIT "$(cat $FPM/php-fpm.pid)"
sleep 1

say
say "## 2. PHP-FPM pools read through include lines, from a folder no pool folder list names"
say "# PHP-FPM reads its main configuration and, at each include line, the files the line's pattern names,"
say "# sorted, before the next line; one pool stays open across the files: an included file's lines before"
say "# its first section belong to the pool open at the include line, and the lines after the include line"
say "# to the last section the included files opened; a section named like an earlier pool, in any case,"
say "# is that pool again (php-src sapi/fpm/fpm/fpm_conf.c). Sifruno's FPMPoolsCommand reads Debian's"
say "# /etc/php/X.Y/fpm/php-fpm.conf and follows its include lines below /etc the same way, and names an"
say "# include line it does not follow. The proof's main configuration stands in Debian's place, the"
say "# installed one moved aside for the run:"
mv $DEBMAIN $work/php-fpm.conf.installed
mkdir -p $FPMX/pools $FPMX/extra $OUTSIDE $WWW/fpm
cat > $WWW/fpm/index.php <<'PHP'
<?php
foreach (['memory_limit' => '64M', 'max_execution_time' => '5'] as $n => $v) {
    echo $n, '=', ini_get($n), ' ', ini_set($n, $v) !== false ? 'took' : 'refused', ' ';
}
foreach (['upload_max_filesize', 'post_max_size'] as $n) {
    echo $n, '=', ini_get($n), ' ';
}
echo 'sapi=', PHP_SAPI, "\n";
PHP
chmod -R a+rX $WWW
pool() { # name socket, then its lines
  printf '[%s]\nuser = nobody\ngroup = nogroup\nlisten = %s\nlisten.mode = 0666\npm = static\npm.max_children = 1\n' "$1" "$2"
  shift 2
  for l in "$@"; do printf '%s\n' "$l"; done
}
cat > $DEBMAIN <<CONF
[global]
pid = $RUN/fpm.pid
error_log = $RUN/fpm.log
include = $FPMX/pools/*.conf
include = $OUTSIDE/*.conf
CONF
pool a $RUN/a.sock "php_value[memory_limit] = 111M" "include = $FPMX/extra/a-more.conf" "php_admin_value[max_execution_time] = 19" > $FPMX/pools/a.conf
{ printf 'php_value[upload_max_filesize] = 7M\n'; pool b $RUN/b.sock "php_value[memory_limit] = 122M"; } > $FPMX/extra/a-more.conf
printf '[B]\nphp_value[memory_limit] = 133M\nphp_value[post_max_size] = 9M\n' > $FPMX/pools/b2.conf
pool c $RUN/c.sock "php_value[memory_limit] = 144M" > $OUTSIDE/c.conf
for f in $DEBMAIN $FPMX/pools/a.conf $FPMX/extra/a-more.conf $FPMX/pools/b2.conf $OUTSIDE/c.conf; do
  say "  $f:"
  grep -vE '^(user|group|listen\.mode|pm|pm\.max_children) ' $f | sed 's/^/    /'
done
php-fpm8.3 -tt --fpm-config $DEBMAIN 2>&1 | sed 's/^\[[^]]*\] NOTICE: *//' |
  awk '/^\[/{pool=$0} /^\t?php_(admin_)?value\[/{sub(/^\t/, ""); print "    " pool " " $0}' > $work/fpm-tt.txt
say "  php-fpm8.3 -tt, each pool's PHP lines as PHP-FPM read them:"
cat $work/fpm-tt.txt
php-fpm8.3 --fpm-config $DEBMAIN
{
  cat <<CONF
ServerRoot $AP2
PidFile $AP2/httpd.pid
ErrorLog $AP2/logs/error.log
LogLevel warn
LoadModule mpm_event_module /usr/lib/apache2/modules/mod_mpm_event.so
LoadModule authz_core_module /usr/lib/apache2/modules/mod_authz_core.so
LoadModule proxy_module /usr/lib/apache2/modules/mod_proxy.so
LoadModule proxy_fcgi_module /usr/lib/apache2/modules/mod_proxy_fcgi.so
User nobody
Group nogroup
Listen 127.0.0.1:8298
ServerName localhost
CONF
  for s in a b c; do
    printf '<VirtualHost 127.0.0.1:8298>\n    ServerName %s.example.test\n    DocumentRoot %s\n' $s $WWW/fpm
    printf '    <FilesMatch \\.php$>\n        SetHandler "proxy:unix:%s|fcgi://localhost"\n    </FilesMatch>\n</VirtualHost>\n' $RUN/$s.sock
  done
} > $AP2/httpd.conf
apache2 -f $AP2/httpd.conf -k start
sleep 1
say "  Websites a, b and c on Apache at 127.0.0.1:8298 hand PHP files to pool a's, b's and c's socket."
say
say "  The broker's own FPMPoolsCommand, run here (fpm_test.go.txt), answers:"
PROOF_CONF=$AP2/httpd.conf PROOF_SITES="a b c" gotest hostaccounts fpm_test.go.txt TestProofFPMIncludes > "$work/fpm.txt"
grep '^POOLS ' "$work/fpm.txt" | cut -d' ' -f2- | sed 's/^/    /'
fini=/etc/php/8.3/fpm/php.ini
say
say "  What PHP-FPM applied (memory_limit and max_execution_time with whether ini_set could still change"
say "  them; upload_max_filesize and post_max_size, which ini_set never changes), beside what the plan"
say "  carries. A carried setting's value and lock should match PHP-FPM's, and a setting the plan does not"
say "  carry should be PHP-FPM's own default ($fini):"
for s in a b c; do
  body=$(curl -s -H "Host: $s.example.test" http://127.0.0.1:8298/index.php)
  live=${body% sapi=*}
  say "  $s.example.test: PHP-FPM (${body##*sapi=}): $live"
  grep -E "^(SITE|NOTE) $s\.example\.test " "$work/fpm.txt" | cut -d' ' -f1,3- | sed "s/^/      Sifruno: /"
  if [ $s = c ]; then
    carried=$(grep -c "^SITE c\.example\.test " "$work/fpm.txt" || true)
    named=$(grep -c "^NOTE c\.example\.test .*include = $OUTSIDE/\*\.conf" "$work/fpm.txt" || true)
    check "$(sed -n 's/^memory_limit=\([^ ]*\) .*/\1/p' <<<"$live"),$carried,$([ "$named" -gt 0 ] && echo named)" "144M,0,named" \
      "c.example.test: its pool came through an include line outside /etc; the plan carries nothing for it and names the line"
    continue
  fi
  for n in memory_limit max_execution_time upload_max_filesize post_max_size; do
    got=$(sed -n "s/.*$n=\([^ ]*\) \([a-z]*\).*/\1 \2/p" <<<"$live")
    line=$(grep "^SITE $s\.example\.test carries $n=" "$work/fpm.txt" || true)
    if [ -n "$line" ]; then
      v=$(sed "s/^SITE [^ ]* carries $n=\([^ ]*\).*/\1/" <<<"$line")
      if grep -q " locked " <<<"$line"; then l=refused; else l=took; fi
      from=" from ${line##* from }"
    else
      v=$(sed -n "s/^$n *= *//p" $fini) l=took from=", PHP-FPM's default"
    fi
    case $n in upload_max_filesize|post_max_size) got=$(sed -n "s/.*$n=\([^ ]*\).*/\1/p" <<<"$live") want=$v;; *) want="$v $l";; esac
    check "$got" "$want" "$s.example.test: $n: the copy gets what PHP-FPM applied ($want$from)"
  done
done
apache2 -f $AP2/httpd.conf -k stop
kill -QUIT "$(cat $RUN/fpm.pid)"
sleep 1
mv $work/php-fpm.conf.installed $DEBMAIN
say
say "## 3. DirectAdmin's OpenLiteSpeed websites, on a real OpenLiteSpeed"
say "# DirectAdmin's CustomBuild with webserver=openlitespeed keeps OpenLiteSpeed's configuration in"
say "# /etc/openlitespeed (since 1.690) and each user's virtual hosts in"
say "# /usr/local/directadmin/data/users/USER/openlitespeed.conf, reached through include lines"
say "# (docs.directadmin.com, docs.openlitespeed.org/panel/directadmin). This proof writes such a layout"
say "# in its own words, for the user dabob and the domain da.example.test, makes"
say "# $LSWS/conf/httpd_config.conf a link to /etc/openlitespeed/httpd_config.conf, runs it, and"
say "# puts the package's file back at the end. No DirectAdmin file is used."
$LSWS/bin/openlitespeed -v 2>&1 | sed -n 1p | sed 's/^/  /; s/ *$//'
$LSWS/lsphp83/bin/lsphp -v | sed -n 1p | sed 's/^/  /'
cp -p $LSCONF $work/httpd_config.conf.package
useradd -M -d /home/dabob -s /usr/sbin/nologin dabob
D=/home/dabob/domains/da.example.test
mkdir -p $D/public_html /var/www/html $DAUSERS/dabob/domains $PHP83/bin $ETCOLS/conf.d
ln -s public_html $D/private_html
ln -s $LSWS/lsphp83/bin/lsphp $PHP83/bin/lsphp
cat > $D/public_html/index.php <<'PHP'
<?php
foreach (['memory_limit' => '64M', 'max_execution_time' => '5'] as $n => $v) {
    echo $n, '=', ini_get($n), ' ', ini_set($n, $v) !== false ? 'took' : 'refused', ' ';
}
foreach (['max_input_vars', 'open_basedir'] as $n) {
    echo $n, '=', ini_get($n), ' ';
}
echo 'sapi=', PHP_SAPI, "\n";
PHP
printf 'memory_limit = 300M\nmax_input_vars = 4000\nmax_execution_time = 77\n' > $D/public_html/.user.ini
printf '<?php echo "ran as PHP\\n";\n' > $D/public_html/settings.inc
chown -R dabob:dabob /home/dabob && chmod 711 /home/dabob /home/dabob/domains $D
paths="/config.inc /includes/db.INC /inc/ /includes/ /a.inc.txt /incoming.html /x.php5"
mkdir -p $RULES/inc $RULES/includes
for p in $paths; do case $p in */) echo folder > $RULES${p}index.html;; *) echo file > $RULES$p;; esac; done
chmod -R a+rX $RULES
printf '%s\n' $paths > "$work/paths.txt"
cp $PWD/docs/proofs/server-openlitespeed/deny_test.go.txt internal/olsweb/zz_proof_test.go
(umask 022; PROOF_RULES="$work/rules.txt" PROOF_PATHS="$work/paths.txt" PROOF_DENIED="$work/denied.txt" go test ./internal/olsweb -run TestProofDenyRules -count=1 > "$work/deny-test.txt" 2>&1) || { cat "$work/deny-test.txt"; exit 1; }
rm -f internal/olsweb/zz_proof_test.go
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 2 -subj /CN=da.example.test \
  -addext subjectAltName=DNS:da.example.test,DNS:www.da.example.test \
  -keyout $DAUSERS/dabob/domains/da.example.test.key -out $DAUSERS/dabob/domains/da.example.test.cert 2>/dev/null
chmod 600 $DAUSERS/dabob/domains/da.example.test.key
cat > $ETCOLS/httpd_config.conf <<CONF
include $ETCOLS/httpd-defaults.conf
include $ETCOLS/conf.d/*.conf
include $ETCOLS/httpd-extprocessors.conf
include $ETCOLS/httpd-scripthandler.conf
include $ETCOLS/listeners.conf
include $ETCOLS/httpd-vhosts.conf
include $ETCOLS/directadmin-vhosts.conf
CONF
# The server's own settings: the package's, up to its first external
# program, with the web admin off and the server's name set.
sed -n '1,/^extProcessor /p' $work/httpd_config.conf.package | sed '$d' |
  sed 's/^serverName .*/serverName              server.example.test/; s/^disableWebAdmin .*/disableWebAdmin         1/' > $ETCOLS/httpd-defaults.conf
cat > $ETCOLS/httpd-extprocessors.conf <<CONF
extProcessor lsphp83 {
  type                  lsapi
  address               uds://tmp/lshttpd/lsphp83.sock
  autoStart             1
  path                  $PHP83/bin/lsphp
  include               $ETCOLS/httpd-phplimits.conf
}
CONF
cat > $ETCOLS/httpd-phplimits.conf <<CONF
maxConns                5
env                     PHP_LSAPI_CHILDREN=5
env                     LSPHP_ENABLE_USER_INI=on
initTimeout             60
memSoftLimit            2047M
memHardLimit            2047M
CONF
printf 'scripthandler {\n  add                   lsapi:lsphp83 php\n}\n' > $ETCOLS/httpd-scripthandler.conf
cat > $ETCOLS/listeners.conf <<CONF
listener da-80 {
  address               127.0.0.1:8297
  secure                0
  map                   hostname server.example.test
  map                   rules rules.example.test
  map                   da.example.test-80 da.example.test, www.da.example.test
}
listener da-443 {
  address               127.0.0.1:8296
  secure                1
  keyFile               $DAUSERS/dabob/domains/da.example.test.key
  certFile              $DAUSERS/dabob/domains/da.example.test.cert
  map                   da.example.test-443 da.example.test, www.da.example.test
}
CONF
cat > $ETCOLS/httpd-vhosts.conf <<CONF
virtualHost hostname {
  vhRoot                /var/www
  docRoot               /var/www/html
  vhDomain              server.example.test
}
virtualHost rules {
  vhRoot                $RULES
  docRoot               $RULES
  vhDomain              rules.example.test
  rewrite {
    enable              1
    rules               <<<END_rules
$(cat "$work/rules.txt")
    END_rules
  }
}
CONF
printf 'include %s/dabob/openlitespeed.conf\n' $DAUSERS > $ETCOLS/directadmin-vhosts.conf
davhost() { # name listener docroot, then more lines
  cat <<CONF
virtualHost $1 {
  user                  dabob
  group                 dabob
  vhRoot                /home/dabob
  allowSymbolLink       1
  enableScript          1
  restrained            1
  setUIDMode            2
  docRoot               $3
  vhDomain              da.example.test
  vhAliases             www.da.example.test
  scripthandler {
    add                 lsapi:lsphp83 inc
    add                 lsapi:lsphp83 php
  }
  phpIniOverride {
    php_admin_flag engine ON
    php_admin_value open_basedir "/home/dabob/:/tmp/"
    php_value memory_limit 256M
    php_admin_value max_execution_time 120
  }
  rewrite {
    enable              1
    autoLoadHtaccess    1
  }
CONF
  shift 3
  for l in "$@"; do printf '  %s\n' "$l"; done
  printf '}\n'
}
{
  davhost da.example.test-80 da-80 $D/public_html
  davhost da.example.test-443 da-443 $D/private_html "vhssl {" "  keyFile             $DAUSERS/dabob/domains/da.example.test.key" "  certFile            $DAUSERS/dabob/domains/da.example.test.cert" "}"
} > $DAUSERS/dabob/openlitespeed.conf
chmod 711 $DAUSERS $DAUSERS/dabob && chmod 640 $DAUSERS/dabob/openlitespeed.conf
rm -f $LSCONF && ln -s $ETCOLS/httpd_config.conf $LSCONF
say "  $LSCONF -> $(readlink $LSCONF)"
for f in $ETCOLS/httpd_config.conf $ETCOLS/httpd-extprocessors.conf $ETCOLS/httpd-phplimits.conf $ETCOLS/httpd-vhosts.conf $ETCOLS/directadmin-vhosts.conf; do
  say "  $f:"; sed 's/^/    /' $f
done
say "  $DAUSERS/dabob/openlitespeed.conf, its first virtual host (the -443 one differs in listener,"
say "  docRoot and vhssl):"
sed -n '1,/^}/p' $DAUSERS/dabob/openlitespeed.conf | sed 's/^/    /'
say "  $D/public_html: index.php, settings.inc and .user.ini ($(paste -sd';' $D/public_html/.user.ini | sed 's/;/; /g'));"
say "  private_html is a link to public_html."
$LSWS/bin/lswsctrl start >/dev/null
sleep 3
pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null || { tail -20 $LSWS/logs/error.log; exit 1; }
say
say "  What OpenLiteSpeed and LSPHP did:"
http=$(curl -s -H 'Host: da.example.test' http://127.0.0.1:8297/index.php || true)
https=$(curl -sk --noproxy '*' --resolve da.example.test:8296:127.0.0.1 https://da.example.test:8296/index.php || echo "(curl failed: $?)")
inc=$(curl -s -H 'Host: da.example.test' http://127.0.0.1:8297/settings.inc || true)
say "    http://da.example.test/index.php: $http"
say "    https://da.example.test/index.php: $https"
say "    http://da.example.test/settings.inc: $inc"

check "$inc" "ran as PHP" "the old server ran settings.inc as PHP: the virtual host hands .inc files to LSPHP"
say
say "  The broker's own commands, run here (da_test.go.txt), list the websites and plan da.example.test"
say "  from a copy of its public_html:"
mkdir -p "$work/da-stage" && cp -a $D/public_html/. "$work/da-stage/"
PROOF_SITE=da.example.test PROOF_STAGE="$work/da-stage" gotest hostaccounts da_test.go.txt TestProofDirectAdminOLS > "$work/da.txt"
sed 's/^/    /' "$work/da.txt"
listed=$(grep -c '^LIST da\.example\.test:' "$work/da.txt" || true)
check "$listed,$(sed -n 's/^LIST da\.example\.test: .*folder \([^,]*\),.*movable \(.*\)$/\1 \2/p' "$work/da.txt")" "1,$D/public_html true" \
  "da.example.test is listed once, from public_html, and moves: its -80 and -443 virtual hosts are one website"
check "$(grep -c '^LIST server\.example\.test:.*movable true' "$work/da.txt" || true)" "0" "the server's own name, served from /var/www/html, is not moved as a website"
check "$(grep -c '^NOTE da\.example\.test .*\.inc' "$work/da.txt" || true)" "1" "the plan names the .inc files the old server ran as PHP, which the copy refuses"
lini=$LSWS/lsphp83/etc/php/8.3/litespeed/php.ini
for n in memory_limit max_execution_time max_input_vars; do
  got=$(sed -n "s/.*$n=\([^ ]*\).*/\1/p" <<<"$http")
  line=$(grep "^SITE da\.example\.test carries $n=" "$work/da.txt" || true)
  if [ -n "$line" ]; then
    want=$(sed "s/^SITE [^ ]* carries $n=\([^ ]*\).*/\1/" <<<"$line") from=" from ${line##* from }"
  else
    want=$(sed -n "s/^$n *= *//p" $lini) from=", LSPHP's default ($lini)"
    [ -n "$want" ] || want=$($LSWS/lsphp83/bin/php8.3 -n -r "echo ini_get('$n');") from=", PHP's built-in default"
  fi
  check "$got" "$want" "da.example.test: $n: the copy gets what LSPHP applied ($want$from)"
done
say
say "  Sifruno's rule for the copy's websites, on this OpenLiteSpeed (rules.example.test serves olsweb's"
say "  denyRules; every path asked for exists, so 403 is a rule's; Go's reading is TestDenyRules'):"
grep -n 'inc' "$work/rules.txt" | sed 's/^/    /'
for p in $paths; do
  c=$(curl -s -o /dev/null -w '%{http_code}' -H 'Host: rules.example.test' "http://127.0.0.1:8297$p")
  case $c in 403) ols=closed;; 200) ols=served;; *) ols="answered $c";; esac
  if grep -qxF "$p" "$work/denied.txt"; then go=closed; else go=served; fi
  case $p in *.inc|*.INC|*.php5) want=closed;; *) want=served;; esac
  check "$ols,$go" "$want,$want" "rules.example.test$p: OpenLiteSpeed and Go's reading both $want it"
done
$LSWS/bin/lswsctrl stop >/dev/null
sleep 2
pkill -u dabob 2>/dev/null || true
rm -f $LSCONF && cp -p $work/httpd_config.conf.package $LSCONF

say
say "$pass passed, $fail failed"
[ $fail -eq 0 ]
