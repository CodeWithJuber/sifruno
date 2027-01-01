#!/usr/bin/env bash
# Runs inside run.sh's namespaces. $1 = work folder, $2 = block, detect or
# switch (start in detect, change the engine line to On, graceful restart).
set -u
work=$1 mode=$2
L=/usr/local/lsws W=/etc/sifruno/waf LOG=/var/log/sifruno-waf
mount --make-rprivate /
for d in /usr/local /etc/sifruno /tmp/lshttpd /dev/shm "$LOG"; do mkdir -p "$d"; mount -t tmpfs tmpfs "$d"; done
chmod 1777 /tmp/lshttpd /dev/shm; chmod 0700 "$LOG"
mkdir -p $L $W
cp -a "$work/pkg/usr/local/lsws/"{bin,conf,modules} $L/
mkdir -p $L/{logs,tmp,cachedata,admin/conf,admin/logs} $L/sites/{plain,rulesoff,off,wordpress}/html
cp -a "$work/pkg/usr/local/lsws/admin/conf/." $L/admin/conf/
cp -a "$work/waf/." $W/
engine=On; [ "$mode" = block ] || engine=DetectionOnly
# The stock server config without its example vhost, listener, templates,
# modules and worker user, then the include olsweb's file gets.
sed -e 's/^workerUser.*//; s/^workerVault.*//; s/^user .*/user nobody/; s/^group .*/group nogroup/; s/^autoRestart .*/autoRestart 0/; s/^disableWebAdmin.*/disableWebAdmin 1/; s/^serverName .*/serverName lab/' "$work/pkg/usr/local/lsws/conf/httpd_config.conf" \
  | awk '/^extProcessor|^scriptHandler|^virtualHost|^listener|^vhTemplate|^railsDefaults|^wsgiDefaults|^nodeDefaults|^module/{skip=1} !skip{print} skip&&/^}/{skip=0}' > $L/conf/httpd_config.conf
echo "include $L/conf/sifruno.conf" >> $L/conf/httpd_config.conf
# conf/sifruno.conf: the module block exactly as olsweb renders it
# (testdata/golden/waf), then the lab's vhosts and listener.
{
  printf '\nmodule mod_security {\n  %-23s %s\n  %-23s %s\nSecRuleEngine %s\n`\n  %-23s %s\n  %-23s %s\n}\n' modsecurity on modsecurity_rules '`' "$engine" modsecurity_rules_file $W/sifruno-waf.conf ls_enabled 1
  printf '\nextProcessor app {\n  type proxy\n  address 127.0.0.1:18081\n  maxConns 20\n  initTimeout 10\n  retryTimeout 0\n  respBuffer 0\n}\n'
  for s in plain rulesoff off wordpress; do
    printf '\nvirtualHost %s {\n  vhRoot %s\n  configFile %s\n  allowSymbolLink 0\n  enableScript 1\n}\n' $s $L/sites/$s $L/sites/$s/vhconf.conf
  done
  printf '\nlistener lab {\n  address 127.0.0.1:18080\n  secure 0\n'
  for s in plain rulesoff off wordpress; do printf '  map %s %s.test\n' $s $s; done
  printf '}\n'
} > $L/conf/sifruno.conf
# Each vhost: the stand-in app for every address, then the module block
# olsweb renders for that case (waf.go renderSiteWAF).
for s in plain rulesoff off wordpress; do
  echo "static $s" > $L/sites/$s/html/index.html
  {
    printf 'docRoot $VH_ROOT/html/\nenableGzip 0\n\ncontext / {\n  type proxy\n  handler app\n  addDefaultCharset off\n}\n'
    case $s in
      rulesoff) printf '\nmodule mod_security {\n  %-23s %s\nSecRuleRemoveById 941100 941110 941160 942100\n`\n  %-23s %s\n}\n' modsecurity_rules '`' ls_enabled 1 ;;
      off) printf '\nmodule mod_security {\n  %-23s %s\n  %-23s %s\n}\n' modsecurity off ls_enabled 1 ;;
      wordpress) printf '\nmodule mod_security {\n  %-23s %s\nSecRuleRemoveById 9507099\n`\n  %-23s %s\n}\n' modsecurity_rules '`' ls_enabled 1 ;;
    esac
  } > $L/sites/$s/vhconf.conf
done
chown -R nobody:nogroup $L/logs $L/tmp $L/sites
echo "=== mode: $mode (SecRuleEngine $engine)"
echo "--- openlitespeed -t, the [ERROR] and [WARN] lines"
$L/bin/openlitespeed -t 2>&1 | grep -E '\[(ERROR|WARN)\]' | sed 's/^[0-9-]* [0-9:.]* //'
python3 -I - 18081 <<'PY' &
import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    def _do(self):
        n = int(self.headers.get('Content-Length') or 0)
        body = self.rfile.read(n) if n else b''
        out = b'app ok\n'
        self.send_response(200); self.send_header('Content-Length', str(len(out))); self.end_headers(); self.wfile.write(out)
    do_GET = do_POST = _do
    def log_message(self, *a): pass
http.server.ThreadingHTTPServer(('127.0.0.1', int(sys.argv[1])), H).serve_forever()
PY
$L/bin/openlitespeed >/dev/null 2>&1
for i in $(seq 1 40); do curl -s -o /dev/null http://127.0.0.1:18080/ -H 'Host: plain.test' && break; sleep 0.5; done
grep -o 'Loading LiteSpeed.*BUILD' $L/logs/error.log | head -1
grep -o '\[Module: mod_security[^]]*\] has been initialized successfully' $L/logs/error.log | head -1
U=http://127.0.0.1:18080
code() { curl -s -o /dev/null -w '%{http_code}' --path-as-is "$@"; }
if [ "$mode" = switch ]; then
  q() { code -H "Host: $1" "$U/app/?id=1%27%20OR%20%271%27%3D%271"; }
  echo "SQL injection in the query, detect: plain=$(q plain.test)"
  sed -i 's/^SecRuleEngine .*/SecRuleEngine On/' $L/conf/sifruno.conf
  kill -USR1 "$(cat /tmp/lshttpd/lshttpd.pid)"
  for i in $(seq 1 20); do [ "$(q plain.test)" = 403 ] && break; sleep 0.5; done
  echo "after SecRuleEngine On and a graceful restart: plain=$(q plain.test) rulesoff=$(q rulesoff.test) off=$(q off.test) wordpress=$(q wordpress.test)"
  kill -TERM -1 2>/dev/null; sleep 1; kill -KILL -1 2>/dev/null
  exit 0
fi
echo "--- status by request and website (plain: WAF on; rulesoff: 941100 941110 941160 942100 off; off: WAF off; wordpress: exclusion plugin on)"
printf '%-24s %-9s %-9s %-9s %s\n' request plain rulesoff off wordpress
row() { # name curl-args...
  local name=$1; shift; local line; line=$(printf '%-24s' "$name")
  for s in plain rulesoff off wordpress; do line+=$(printf ' %-9s' "$(code -H "Host: $s.test" "$@")"); done
  echo "$line"
}
row normal-get            "$U/app/?page=about"
row normal-form-post      "$U/app/form" --data-urlencode "name=Ann Lee" --data-urlencode "msg=Hello, can I book a table for 4?"
row normal-json-post      "$U/app/api" -H 'Content-Type: application/json' --data '{"name":"Ann","items":[1,2,3]}'
row sqli-query            "$U/app/?id=1%27%20OR%20%271%27%3D%271"
row sqli-query-union      "$U/app/?id=1%20UNION%20SELECT%20username,password%20FROM%20users--"
row sqli-form-post        "$U/app/login" --data-urlencode "user=admin' OR '1'='1" --data-urlencode "pass=x"
row sqli-json-post        "$U/app/api" -H 'Content-Type: application/json' --data "{\"user\":\"admin' OR '1'='1\",\"pass\":\"x\"}"
row sqli-multipart-post   "$U/app/upload" -F "user=admin' OR '1'='1" -F "pass=x"
row xss-query             "$U/app/?q=%3Cscript%3Ealert(1)%3C/script%3E"
row xss-json-post         "$U/app/api" -H 'Content-Type: application/json' --data '{"title":"<script>alert(document.cookie)</script>"}'
row path-traversal-arg    "$U/app/?file=../../../../etc/passwd"
row path-traversal-uri    "$U/app/../../../../etc/passwd"
row lfi-in-header         "$U/app/" -H 'X-Forwarded-Host: ../../../../etc/passwd'
row php-in-header         "$U/app/" -H 'X-Note: <?php system($_GET[1]); ?>'
row shell-in-cookie       "$U/app/" -H 'Cookie: a=;cat /etc/passwd'
row shell-in-referer      "$U/app/" -e '|whoami'
row shell-in-referer-2    "$U/app/" -e '; /bin/cat /etc/passwd'
row shell-in-user-agent   "$U/app/" -A '$(cat /etc/passwd)'
row shellshock-user-agent "$U/app/" -A '() { :; }; /bin/bash -c "cat /etc/passwd"'
row shell-form-post       "$U/app/run" --data-urlencode "host=127.0.0.1; cat /etc/passwd"
row wp-login-pwd-script   "$U/wp-login.php" --data 'log=test&pwd=%3Cscript%3E&wp-submit=Log+In&redirect_to=https%3A%2F%2Fexample.com%2Fwp-admin%2F&testcookie=1'
sleep 1
echo "--- OpenLiteSpeed's own 400s (not the module's)"
grep -o 'Status 400: .*' $L/logs/error.log | sort | uniq -c
echo "--- audit log: $(grep -c . $LOG/audit.log) lines; by website and rule IDs"
python3 -I - $LOG/audit.log <<'PY'
import json, sys
for line in open(sys.argv[1]):
    t = json.loads(line)['transaction']
    r = t['request']
    ids = ' '.join(m['details']['ruleId'] for m in t['messages'])
    print('%-15s %-4s %-6s %-14s %s  %s' % (r['hostname'], t['response']['http_code'], r['method'], t['producer']['secrules_engine'], ids, r['uri'][:48]))
PY
cp $LOG/audit.log "$work/out/audit-$mode.log"
kill -TERM -1 2>/dev/null; sleep 1; kill -KILL -1 2>/dev/null
exit 0
