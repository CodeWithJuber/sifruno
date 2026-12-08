#!/usr/bin/env bash
# Proof: a website a CyberPanel server's OpenLiteSpeed serves moves with the
# PHP settings LSPHP applied there, and the rewrite rules every website gets
# here close on a real OpenLiteSpeed what their unit test says they close.
# Run as root in a throwaway Ubuntu 24.04 container or VM with OpenLiteSpeed
# and LSPHP 8.3 from LiteSpeed's repository, rsync, curl, python3 and Go,
# with OpenLiteSpeed, nginx and Apache stopped, from the repository root:
#   bash docs/proofs/server-openlitespeed/run.sh /path/to/empty/work/dir
# This run's install (LiteSpeed's two signing keys, their repository over
# https, openlitespeed 1.9.5-3+noble and lsphp83 8.3.37-4+noble):
#   curl -o /etc/apt/keyrings/litespeed-debian.gpg https://rpms.litespeedtech.com/debian/lst_debian_repo.gpg
#   curl -o /etc/apt/keyrings/litespeed.gpg https://rpms.litespeedtech.com/debian/lst_repo.gpg
#   cat /etc/apt/keyrings/litespeed-debian.gpg /etc/apt/keyrings/litespeed.gpg > /etc/apt/keyrings/litespeed-all.gpg
#   echo 'deb [signed-by=/etc/apt/keyrings/litespeed-all.gpg] https://rpms.litespeedtech.com/debian/ noble main' > /etc/apt/sources.list.d/litespeed.list
#   apt-get update && apt-get install --no-install-recommends openlitespeed lsphp83
# It changes OpenLiteSpeed's server configuration as CyberPanel does (the
# listener on *:80, a virtualHost block and a map line per site) and puts
# the package's back at the end; writes four sites' vhost.conf and folders
# below /home and their users (examp1234, useri1234, offex1234, rules1234),
# and removes them; starts and stops OpenLiteSpeed; and copies two test
# files into the repository for the run.
set -euo pipefail
work=$(realpath -m "${1:?a work folder}")
proof=$PWD/docs/proofs/server-openlitespeed
LSWS=/usr/local/lsws
CONF=$LSWS/conf/httpd_config.conf
SITES="example.test:examp1234 userini.example.test:useri1234 off.example.test:offex1234 rules.example.test:rules1234"
[ -x $LSWS/bin/openlitespeed ] && [ -x $LSWS/lsphp83/bin/lsphp ] || { echo "OpenLiteSpeed and lsphp83 are not installed" >&2; exit 1; }
if pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null || pgrep -x nginx >/dev/null || pgrep -x apache2 >/dev/null; then echo "a web server is running already" >&2; exit 1; fi
for s in $SITES; do
  d=${s%%:*} u=${s##*:}
  if [ -e /home/$d ] || [ -e $LSWS/conf/vhosts/$d ] || id "$u" >/dev/null 2>&1; then echo "/home/$d, its vhost or user $u is there already" >&2; exit 1; fi
done
mkdir -p "$work"
cp -p $CONF "$work/httpd_config.conf.package"
cleanup() {
  set +e
  rm -f internal/hostaccounts/zz_proof_linux_test.go internal/olsweb/zz_proof_test.go
  $LSWS/bin/lswsctrl stop >/dev/null 2>&1
  sleep 2
  cp -p "$work/httpd_config.conf.package" $CONF
  for s in $SITES; do
    d=${s%%:*} u=${s##*:}
    rm -rf /home/$d $LSWS/conf/vhosts/$d
    # LSPHP's processes outlive the server's stop; userdel refuses a user
    # with processes.
    pkill -u "$u" 2>/dev/null && sleep 1
    userdel "$u" >/dev/null 2>&1
  done
}
trap cleanup EXIT

say() { printf '%s\n' "$*"; }
check() { if [ "$1" = "$2" ]; then say "PASS  $3"; else say "FAIL  $3 (got $1, want $2)"; fi; }
live() { python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1]))[sys.argv[2]])' "$1" "$2"; }
get() { curl -s -H "Host: $1" "http://127.0.0.1$2"; }
code() { curl -s -o /dev/null -w '%{http_code}' -H "Host: $1" "http://127.0.0.1$2"; }

say "## 1. The old server: OpenLiteSpeed as CyberPanel sets it up"
say "# Each site is a virtualHost in httpd_config.conf and a vhost.conf of its own, as CyberPanel's"
say "# vhostConfs.py writes them (the fixture in internal/sitesource/ols_test.go), run by LSPHP as"
say "# the site's own user. The phpIniOverride lines beyond CyberPanel's three are this proof's."
$LSWS/bin/openlitespeed -v 2>&1 | sed -n 1p | sed 's/^/  /; s/ *$//'
$LSWS/lsphp83/bin/lsphp -v | sed -n 1p | sed 's/^/  /'
for s in $SITES; do
  d=${s%%:*} u=${s##*:}
  useradd -M -d /home/$d -s /usr/sbin/nologin "$u"
  mkdir -p /home/$d/public_html /home/$d/logs $LSWS/conf/vhosts/$d
done
cat > "$work/index.php" <<'PHP'
<?php
header('Content-Type: application/json');
$out = ['ran_by' => php_sapi_name() . ' under ' . ($_SERVER['SERVER_SOFTWARE'] ?? '?'), 'error_reporting()' => error_reporting()];
foreach (['memory_limit','max_execution_time','display_errors','upload_max_filesize','post_max_size','date.timezone','max_input_vars','log_errors','html_errors','error_reporting','session.gc_maxlifetime','open_basedir'] as $n) { $out[$n] = ini_get($n); }
echo json_encode($out, JSON_PRETTY_PRINT|JSON_UNESCAPED_SLASHES), "\n";
PHP
cp "$work/index.php" /home/example.test/public_html/index.php
cp "$work/index.php" /home/userini.example.test/public_html/index.php
cp "$work/index.php" /home/off.example.test/public_html/index.php
cat > /home/example.test/public_html/.user.ini <<'INI'
memory_limit = 512M
max_input_vars = 5000
INI
cat > /home/example.test/public_html/.htaccess <<'HT'
php_value memory_limit 1G
php_flag display_errors On
RewriteEngine On
RewriteRule ^from-htaccess$ index.php [L]
HT
cat > /home/userini.example.test/public_html/.user.ini <<'INI'
memory_limit = 512M
max_execution_time = 300
max_input_vars = 4000
INI
# Every file the rules site is asked for exists, so a 403 is a rule's.
R=/home/rules.example.test/public_html
mkdir -p $R/.git $R/a $R/wp-content $R/.well-known/acme-challenge
paths="/index.html /.env /.git/config /.htaccess /.user.ini /a/.npmrc /.file /.DS_Store /.well-known/security.txt /.well-known/acme-challenge/tok /.well-known/.hidden /wp-config.php.bak /index.php.save /backup.sql /page.phtml /lib.PHP7 /wp-content/debug.log /notes~ /style.css /robots.txt"
for p in $paths; do echo x > "$R$p"; done
for s in $SITES; do
  d=${s%%:*} u=${s##*:}
  chown "$u:$u" /home/$d /home/$d/logs && chmod 711 /home/$d
  chown -R "$u:nogroup" /home/$d/public_html && chmod 750 /home/$d/public_html
done

# vhost.conf: CyberPanel's master template with the site's user and PHP.
vhost() { # domain user extra-env phpIniOverride-lines rewrite-rules
  cat <<VH
docRoot                   \$VH_ROOT/public_html
vhDomain                  \$VH_NAME
vhAliases                 www.\$VH_NAME
adminEmails               admin@example.test
enableGzip                1
enableIpGeo               1

index  {
  useServer               0
  indexFiles              index.php, index.html
}

errorlog \$VH_ROOT/logs/\$VH_NAME.error_log {
  useServer               0
  logLevel                WARN
  rollingSize             10M
}

scripthandler  {
  add                     lsapi:$2 php
}

extprocessor $2 {
  type                    lsapi
  address                 UDS://tmp/lshttpd/$2.sock
  maxConns                10
  env                     LSAPI_CHILDREN=10$3
  initTimeout             600
  retryTimeout            0
  persistConn             1
  pcKeepAliveTimeout      1
  respBuffer              0
  autoStart               1
  path                    /usr/local/lsws/lsphp83/bin/lsphp
  extUser                 $2
  extGroup                $2
  memSoftLimit            2047M
  memHardLimit            2047M
  procSoftLimit           400
  procHardLimit           500
}

phpIniOverride  {
$4
}

rewrite  {
  enable                  1
  autoLoadHtaccess        1
$5
}
VH
}
vhost example.test examp1234 "" 'php_admin_value open_basedir "/tmp:$VH_ROOT"
php_value memory_limit 256M
php_flag display_errors Off
php_admin_value max_execution_time 120
php_value max_execution_time 30
php_value upload_max_filesize 32M
php_value upload_max_filesize 64M
php_value post_max_size "70M
php_value date.timezone "Asia/Karachi"
php_value Max_Input_Vars 3000
php_flag log_errors yes
php_value html_errors 0
php_flag html_errors On
php_value error_reporting "E_ALL & ~E_NOTICE"
php_value session.gc_maxlifetime=7200' "" > $LSWS/conf/vhosts/example.test/vhost.conf
vhost userini.example.test useri1234 $'\n  env                     LSPHP_ENABLE_USER_INI=on' 'php_value memory_limit 256M
php_admin_value max_execution_time 120' "" > $LSWS/conf/vhosts/userini.example.test/vhost.conf
vhost off.example.test offex1234 "" 'php_flag engine off' "" > $LSWS/conf/vhosts/off.example.test/vhost.conf
cp /dev/null "$work/paths.txt"; printf '%s\n' $paths > "$work/paths.txt"
cp $proof/deny_test.go.txt internal/olsweb/zz_proof_test.go
(umask 022; PROOF_RULES="$work/rules.txt" PROOF_PATHS="$work/paths.txt" PROOF_DENIED="$work/denied.txt" go test ./internal/olsweb -run TestProofDenyRules -count=1 > "$work/deny-test.txt" 2>&1) || { cat "$work/deny-test.txt"; exit 1; }
vhost rules.example.test rules1234 "" "" "  rules                   <<<END_rules
$(cat "$work/rules.txt")
  END_rules" > $LSWS/conf/vhosts/rules.example.test/vhost.conf

# httpd_config.conf: CyberPanel's installer moves the listener to *:80, and
# each new site adds a map line there and a virtualHost block at the end.
python3 -I - "$CONF" $SITES <<'PY'
import sys, re
path, sites = sys.argv[1], [s.split(':')[0] for s in sys.argv[2:]]
s = open(path).read()
s, n = re.subn(r'(listener Default\{\n\s*address\s+)\*:8088', r'\1*:80', s)
assert n == 1
maps = ''.join(f'  map                     {d} {d}\n' for d in sites)
s, n = re.subn(r'(listener Default\{\n(?:.*\n)*?\s*map\s+Example \*\n)', lambda m: m.group(1) + maps, s, count=1)
assert n == 1
for d in sites:
    s += f'''
virtualHost {d} {{
  vhRoot                  /home/$VH_NAME
  configFile              $SERVER_ROOT/conf/vhosts/$VH_NAME/vhost.conf
  allowSymbolLink         1
  enableScript            1
  restrained              1
}}
'''
open(path, 'w').write(s)
PY
say "  $CONF, as changed (diff against the package's):"
diff "$work/httpd_config.conf.package" $CONF | sed 's/^/    /; s/ *$//' || true
say "  $LSWS/conf/vhosts/example.test/vhost.conf, phpIniOverride (line numbers as grep -n gives them):"
grep -n . $LSWS/conf/vhosts/example.test/vhost.conf | sed -n '/phpIniOverride/,/^[0-9]*:}/p' | sed 's/^/    /'
say "  /home/example.test/public_html/.user.ini and .htaccess:"
sed 's/^/    /' /home/example.test/public_html/.user.ini /home/example.test/public_html/.htaccess
say "  userini.example.test: its LSPHP's environment adds LSPHP_ENABLE_USER_INI=on; its phpIniOverride and .user.ini:"
sed -n '/phpIniOverride/,/^}/p' $LSWS/conf/vhosts/userini.example.test/vhost.conf | sed 's/^/    /'
sed 's/^/    /' /home/userini.example.test/public_html/.user.ini
say "  off.example.test's phpIniOverride: $(sed -n '/phpIniOverride/,/^}/p' $LSWS/conf/vhosts/off.example.test/vhost.conf | sed -n 2p)"
$LSWS/bin/lswsctrl start >/dev/null
sleep 3
pgrep -x 'openlitespeed|lshttpd|litespeed' >/dev/null || { cat $LSWS/logs/error.log | tail -20; exit 1; }

say
say "## 2. What LSPHP applied on the old server"
get example.test / > "$work/example.json"
say "  GET http://example.test/:"
sed 's/^/    /' "$work/example.json"
J=$work/example.json
check "$(live $J ran_by | cut -d' ' -f1)" litespeed "LSPHP ran the script for OpenLiteSpeed"
check "$(live $J memory_limit)" 256M "memory_limit is phpIniOverride's 256M: the .user.ini's 512M and the .htaccess php_value 1G did nothing"
check "$(live $J max_input_vars)" 3000 "max_input_vars is Max_Input_Vars 3000: the name is read in any case, and the .user.ini's 5000 did nothing"
check "$(live $J max_execution_time)" 120 "max_execution_time is php_admin_value's 120, over the php_value 30 after it"
check "$(live $J upload_max_filesize)" 64M "upload_max_filesize is the later line's 64M"
check "$(live $J post_max_size)" 70M "post_max_size is \"70M with its lone quote dropped"
check "$(live $J date.timezone)" Asia/Karachi "date.timezone is the quoted \"Asia/Karachi\""
check "$(live $J display_errors)" 0 "display_errors is php_flag Off: the .htaccess php_flag On did nothing"
check "$(live $J log_errors)" 0 "log_errors is off: php_flag yes is neither On nor 1"
check "$(live $J html_errors)" 1 "html_errors is php_flag On, over the php_value 0 before it"
check "$(live $J session.gc_maxlifetime)" 7200 "session.gc_maxlifetime=7200 set 7200: a name and value may be joined by ="
check "$(live $J open_basedir)" "/tmp:/home/example.test/" "open_basedir's \$VH_ROOT became /home/example.test/, with its slash"
check "$(live $J error_reporting)" "E_ALL & ~E_NOTICE" "error_reporting is the words E_ALL & ~E_NOTICE, which PHP did not work out"
check "$(live $J 'error_reporting()')" 0 "so error_reporting() is 0: every error hidden"
check "$(code example.test /from-htaccess)" 200 "the .htaccess RewriteRule did act (GET /from-htaccess answered 200)"
get userini.example.test / > "$work/userini.json"
U=$work/userini.json
check "$(live $U memory_limit)" 512M "userini.example.test: memory_limit is the .user.ini's 512M, as LSPHP_ENABLE_USER_INI is on"
check "$(live $U max_input_vars)" 4000 "userini.example.test: max_input_vars is the .user.ini's 4000"
check "$(live $U max_execution_time)" 120 "userini.example.test: max_execution_time stays php_admin_value's 120 over the .user.ini's 300"
check "$(code off.example.test /index.php)" 403 "off.example.test: php_flag engine off answered every PHP file 403"

say
say "## 3. What Sifruno lists and plans from that OpenLiteSpeed"
say "# The broker's own code, as a test in its package (proof_test.go.txt). These SSH commands ran"
say "# on this machine, which plays the old server: the OpenLiteSpeed configuration read, the PHP-FPM"
say "# reads, stat, du and the wp-config.php read (there is none, so no database sign-in runs)."
say "# A CyberPanel server has neither nginx nor Apache, where their listing commands print nothing"
say "# and exit 0; both are installed here for other proofs, so those two answer that way. The"
say "# crontab read answers that the owner has none. The preflight's fetch is a real rsync with"
say "# serverHtaccessArgs' filter, read in place."
cp $proof/proof_test.go.txt internal/hostaccounts/zz_proof_linux_test.go
mkdir -p "$work/stage" "$work/carried"
(umask 022; PROOF_STAGE="$work/stage" PROOF_OUT="$work/carried" PROOF_SITES="example.test userini.example.test" \
  go test ./internal/hostaccounts -run TestProofOpenLiteSpeed -count=1 -v 2>&1) |
  grep -v '^sifruno broker' | sed "s|$work/stage|\$STAGE|g" > "$work/plan.txt"
sed 's/^/  /; s/ *$//' "$work/plan.txt"
said=$(grep -o 'error_reporting was [-0-9]* on the old server' "$work/plan.txt" | head -1 | cut -d' ' -f3)
check "$said" "$(live $J 'error_reporting()')" "the reason error_reporting is not carried names the number LSPHP applied (error_reporting() on the old server)"
# The settings each website set that the copy does not carry; the others
# the page prints are LSPHP's defaults there.
for d in example.test:"error_reporting open_basedir" userini.example.test:""; do
  set=${d#*:} d=${d%%:*}
  live_json=$work/example.json; [ $d = userini.example.test ] && live_json=$work/userini.json
  say "  $d: what the copy carries beside what LSPHP applied"
  python3 -I - "$work/carried/$d.json" "$live_json" "$set" <<'PY'
import json, sys
carried = json.load(open(sys.argv[1])); live = json.load(open(sys.argv[2])); own = sys.argv[3].split()
def same(c, p):
    if c.lower() in ('off', '0', ''): return p in ('', '0')
    if c.lower() in ('on', '1'): return p == '1'
    return c == p
for k, v in sorted(carried.items()):
    if k in live:
        print(("PASS" if same(v, live[k]) else "FAIL") + f"  {k}: the copy carries {v!r}; LSPHP applied {live[k]!r}")
    else:
        print(f"      {k}: the copy carries {v!r}; not read on the old server here")
for k in own:
    print(f"      {k}: the website set it and the copy does not carry it (section 3 says why); LSPHP applied {live[k]!r}")
PY
done

say
say "## 4. The rewrite rules every website here gets, on this OpenLiteSpeed"
say "# rules.example.test's vhost.conf holds olsweb's denyRules as Sifruno renders them. Every file"
say "# asked for exists, so 403 is a rule's. Go's reading is TestDenyRules' (Go's regexp for PCRE)."
sed 's/^/    /' "$work/rules.txt"
for p in $paths; do
  c=$(code rules.example.test "$p")
  case $c in 403) ols=closed;; 200) ols=served;; *) ols="answered $c";; esac
  if grep -qxF "$p" "$work/denied.txt"; then go=closed; else go=served; fi
  if [ "$ols" = "$go" ]; then v=PASS; else v=FAIL; fi
  printf '%-5s %-32s OpenLiteSpeed: %-7s Go'"'"'s reading: %s\n' $v "$p" "$ols" $go
done
