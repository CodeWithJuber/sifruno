#!/usr/bin/env bash
# Runs inside run.sh's namespaces, after lab.sh. $1 = work folder. How much
# the firewall writes and what it lets through with sifruno-waf.conf's
# limits: the audit log's size per request, large and broken bodies, the
# server error log's share, and what a record keeps of a password, a cookie
# and an Authorization header. One website, limits.test, in Block mode; the
# application behind /app/ answers 200 (404, 500 or 403 for paths with
# nothere, boom or nope).
set -u
work=$1
L=/usr/local/lsws W=/etc/sifruno/waf LOG=/var/log/sifruno-waf
repo_lab=$(dirname "$(realpath "$0")")
mount --make-rprivate /
for d in /usr/local /etc/sifruno /tmp/lshttpd /dev/shm "$LOG" /tmp/limits; do mkdir -p "$d"; mount -t tmpfs tmpfs "$d"; done
chmod 1777 /tmp/lshttpd /dev/shm; chmod 0700 "$LOG"
mkdir -p $L $W $L/{logs,tmp,cachedata,admin/conf,admin/logs} $L/sites/limits/html
cp -a "$work/pkg/usr/local/lsws/"{bin,conf,modules} $L/
cp -a "$work/pkg/usr/local/lsws/admin/conf/." $L/admin/conf/
cp -a "$work/waf/." $W/
sed -e 's/^workerUser.*//; s/^workerVault.*//; s/^user .*/user nobody/; s/^group .*/group nogroup/; s/^autoRestart .*/autoRestart 0/; s/^disableWebAdmin.*/disableWebAdmin 1/; s/^serverName .*/serverName lab/' "$work/pkg/usr/local/lsws/conf/httpd_config.conf" \
  | awk '/^extProcessor|^scriptHandler|^virtualHost|^listener|^vhTemplate|^railsDefaults|^wsgiDefaults|^nodeDefaults|^module/{skip=1} !skip{print} skip&&/^}/{skip=0}' > $L/conf/httpd_config.conf
echo "include $L/conf/sifruno.conf" >> $L/conf/httpd_config.conf
{
  printf '\nmodule mod_security {\n  modsecurity             on\n  modsecurity_rules       `\nSecRuleEngine On\n`\n  modsecurity_rules_file  %s/sifruno-waf.conf\n  ls_enabled              1\n}\n' $W
  printf '\nextProcessor app {\n  type proxy\n  address 127.0.0.1:18081\n  maxConns 20\n  initTimeout 10\n  retryTimeout 0\n  respBuffer 0\n}\n'
  printf '\nvirtualHost limits {\n  vhRoot %s/sites/limits\n  configFile %s/sites/limits/vhconf.conf\n}\n' $L $L
  printf '\nlistener lab {\n  address 127.0.0.1:18080\n  secure 0\n  map limits limits.test\n}\n'
} > $L/conf/sifruno.conf
# As olsweb renders a website: its own error log at NOTICE.
printf 'docRoot $VH_ROOT/html/\nenableGzip 0\n\nerrorlog %s/sites/limits/error.log {\n  useServer 0\n  logLevel NOTICE\n  rollingSize 10M\n}\n\ncontext /app/ {\n  type proxy\n  handler app\n  addDefaultCharset off\n}\n' $L > $L/sites/limits/vhconf.conf
echo ok > $L/sites/limits/html/index.html
chown -R nobody:nogroup $L/logs $L/tmp $L/sites
python3 -I - 18081 <<'PY' &
import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.0"
    def _do(self):
        left = int(self.headers.get('Content-Length') or 0)
        while left > 0:
            got = self.rfile.read(min(left, 65536))
            if not got: break
            left -= len(got)
        code = 200
        for word, c in (('nothere', 404), ('boom', 500), ('nope', 403)):
            if word in self.path: code = c
        out = b'app\n'
        self.send_response(code); self.send_header('Content-Length', str(len(out))); self.end_headers(); self.wfile.write(out)
    do_GET = do_POST = _do
    def log_message(self, *a): pass
http.server.ThreadingHTTPServer(('127.0.0.1', int(sys.argv[1])), H).serve_forever()
PY
# The bodies: the same text made long, clean or with one SQL injection at
# the end, and argument floods.
python3 -I - /tmp/limits <<'PY'
import json, sys, urllib.parse
d = sys.argv[1] + "/"
text = "Our sourdough bread is baked every morning with flour, water and salt, and nothing else. "
attack = "1' UNION SELECT password FROM users--"
for mb in ("0.5", "1.3", "5", "10"):
    n = int(float(mb) * 1024 * 1024)
    body = (text * (n // len(text) + 1))[:n]
    open(d + "json-%s" % mb, "w").write(json.dumps({"title": "Week", "content": body}))
    open(d + "json-%s-attack" % mb, "w").write(json.dumps({"title": "Week", "content": body, "q": attack}))
    open(d + "form-%s" % mb, "w").write("title=Week&content=" + urllib.parse.quote_plus(body))
    open(d + "form-%s-attack" % mb, "w").write("title=Week&content=" + urllib.parse.quote_plus(body) + "&q=" + urllib.parse.quote_plus(attack))
p = urllib.parse.quote("1' UNION SELECT password FROM users--<script>alert(1)</script>; cat /etc/passwd ") + "A" * 700
open(d + "args-1000", "w").write("&".join("a%d=%s" % (i, p) for i in range(1000)))
for n in (5, 7, 9, 10, 20):
    open(d + "args-%d" % n, "w").write("&".join("a%d=%s" % (i, urllib.parse.quote(attack)) for i in range(n)))
open(d + "args-1001-last", "w").write("&".join("a%d=x" % i for i in range(1000)) + "&q=" + urllib.parse.quote_plus(attack))
long = urllib.parse.quote(attack + " ") + "A" * 20000
open(d + "long-10", "w").write("&".join("a%d=%s" % (i, long) for i in range(10)))
PY
$L/bin/openlitespeed >/dev/null 2>&1
for _ in $(seq 1 60); do curl -s -o /dev/null -H "Host: limits.test" http://127.0.0.1:18080/ && break; sleep 0.3; done
grep -o '\[Module: mod_security[^]]*\] has been initialized successfully' $L/logs/error.log | head -1
U=http://127.0.0.1:18080
code() { curl -s -o /dev/null -w '%{http_code}' --max-time 120 -H "Host: limits.test" "$@"; }
records() { sleep 0.7; if [ -s $LOG/audit.log ]; then python3 -I "$repo_lab/native.py" --sizes $LOG/audit.log | paste -sd';' -; cat $LOG/audit.log >> "$work/out/audit-sizes.log"; else echo "no record"; fi; : > $LOG/audit.log; }
post() { # post FILE CONTENT-TYPE: status, time and what the audit log got
  local s e c
  s=$(date +%s%N); c=$(code --data-binary @/tmp/limits/$1 -H "Content-Type: $2" $U/app/save); e=$(date +%s%N)
  printf '%-22s %9d bytes  %s  %6d ms  audit: %s\n' "$1" "$(stat -c %s /tmp/limits/$1)" "$c" $(( (e - s) / 1000000 )) "$(records)"
}

echo "--- F1: an error page alone is not logged"
echo "app 404, 500, 403 and a missing file, no rule matched: $(code $U/app/nothere) $(code $U/app/boom) $(code $U/app/nope) $(code $U/missing.html); audit: $(records)"
echo "--- F1: what one request writes to the audit log"
echo "one SQL injection in the query: $(code "$U/app/?id=1%27%20OR%20%271%27%3D%271"); audit: $(records)"
for f in args-5 args-7 args-9 args-10 args-20 long-10 args-1000; do post $f application/x-www-form-urlencoded; done
echo "--- F3: large bodies (the SQL injection is at the end)"
for f in json-0.5 json-0.5-attack json-1.3 json-1.3-attack json-5 json-5-attack json-10 json-10-attack; do post $f application/json; done
for f in form-0.5 form-0.5-attack form-1.3 form-1.3-attack form-5 form-5-attack form-10 form-10-attack; do post $f application/x-www-form-urlencoded; done
echo "--- F3: a broken body is still refused"
echo "broken JSON: $(printf '{"title": "Week", "content": ' | code --data-binary @- -H 'Content-Type: application/json' $U/app/save); audit: $(records)"
echo "--- known limit: arguments after the 1000th are not checked"
post args-1001-last application/x-www-form-urlencoded
echo "--- F1: the server error log's share (OpenLiteSpeed logs each rule message at INFO)"
for level in DEBUG NOTICE; do
  sed -i -E "/^errorlog /,/^}/ s/^([[:space:]]*logLevel[[:space:]]+).*/\1$level/" $L/conf/httpd_config.conf
  kill -USR1 "$(cat /tmp/lshttpd/lshttpd.pid)"; sleep 3
  before=$(stat -c %s $L/logs/error.log)
  code --data-binary @/tmp/limits/args-1000 -H 'Content-Type: application/x-www-form-urlencoded' $U/app/save >/dev/null; sleep 1
  echo "server logLevel $level: error.log grew $(( $(stat -c %s $L/logs/error.log) - before )) bytes for args-1000; website error.log $(stat -c %s $L/sites/limits/error.log 2>/dev/null || echo 0) bytes"
  : > $LOG/audit.log
done
echo "--- F5: what a record keeps of a password, a cookie and an Authorization header (then the records the broker's tests read)"
code $U/app/login --data-urlencode "log=ann" --data-urlencode "pwd=hunter2' OR '1'='1" >/dev/null
code $U/app/ -H "Cookie: session=abc' OR '1'='1" >/dev/null
code $U/app/ -H "Authorization: Bearer ../../../../etc/passwd" >/dev/null
code $U/app/ -H "Proxy-Authorization: Basic ../../../../etc/shadow" >/dev/null
# A quote, a backslash and a right-to-left override in a matched value.
code "$U/app/?q=a%22b%5Cc%E2%80%AEd%27%20OR%20%271%27%3D%271" >/dev/null
# A path that copies a message's fields, a newline in a matched value, a
# secret in the query, a broken body and a request with too many matches.
code "$U/app/p%22%5d%20%5bid%20%22111%22%5d%20%5bmsg%20%22FORGED/?q=..%2f..%2fetc%2fpasswd" >/dev/null
code --data-urlencode $'q=../../etc/passwd\n---FAKEFAKE---A--\n[01/Jan/2027:00:00:00 +0000] 1 10.9.9.9 1 other.test 80\n' $U/app/f >/dev/null
code "$U/app/?token=abc123&id=1%27%20OR%20%271%27%3D%271" >/dev/null
printf '{"title": "Week", "content": ' | code --data-binary @- -H 'Content-Type: application/json' $U/app/save >/dev/null
code --data-binary @/tmp/limits/args-20 -H 'Content-Type: application/x-www-form-urlencoded' $U/app/save >/dev/null
code $U/app/login --data-urlencode "log=ann" --data-urlencode "user_pass=../../../../etc/passwd" >/dev/null
sleep 0.7
python3 -I "$repo_lab/native.py" $LOG/audit.log
grep -o '\[data "[^"]*"\]' $LOG/audit.log | grep -v '"[A-Z]* [0-9]* /' | sort -u
echo "record boundaries: $(grep -c -- '---A--$' $LOG/audit.log) A, $(grep -c -- '---Z--$' $LOG/audit.log) Z; lines that start a record but were not written as one: $(grep -c 'FAKEFAKE---A--$' $LOG/audit.log)"
cp $LOG/audit.log "$work/out/audit-limits.log"
: > $LOG/audit.log
echo "--- F4: the installer's own vhosts (phpMyAdmin, webmail) with its waf_off_block"
sed -n "/^waf_off_block() {/,/^}/p" "$repo_lab/../../../scripts/install/install.sh" | sed -n "/^module mod_security/,/^}/p" > /tmp/limits/off-block
mkdir -p $L/sites/tool/html && echo ok > $L/sites/tool/html/index.html
printf 'docRoot $VH_ROOT/html/\nenableGzip 0\n\ncontext /app/ {\n  type proxy\n  handler app\n  addDefaultCharset off\n}\n\n' > $L/sites/tool/vhconf.conf
cat /tmp/limits/off-block >> $L/sites/tool/vhconf.conf
chown -R nobody:nogroup $L/sites/tool
printf '\nvirtualHost tool {\n  vhRoot %s/sites/tool\n  configFile %s/sites/tool/vhconf.conf\n}\n' $L $L >> $L/conf/sifruno.conf
sed -i 's/^  map limits limits.test$/  map limits limits.test\n  map tool tool.test/' $L/conf/sifruno.conf
restart() { kill -USR1 "$(cat /tmp/lshttpd/lshttpd.pid)"; sleep 3; }
# The lab's own [ERROR] lines (no CGI daemon, no WebAdmin password, no
# autoindex folder) come at each restart; only those naming the module count.
errors() { grep '\[ERROR\]' $L/logs/error.log | grep -ci 'security'; }
tool() { curl -s -o /dev/null -w '%{http_code}' -H "Host: tool.test" "$U/app/?id=1%27%20OR%20%271%27%3D%271"; }
restart
echo "the firewall on for the server: tool.test with an SQL injection $(tool), limits.test $(code "$U/app/?id=1%27%20OR%20%271%27%3D%271"); audit: $(records)"
e=$(errors)
awk '/^module mod_security/{skip=1} !skip{print} skip&&/^}/{skip=0}' $L/conf/sifruno.conf > /tmp/limits/conf && cat /tmp/limits/conf > $L/conf/sifruno.conf
restart
echo "no module block for the server: tool.test $(tool), new [ERROR] lines naming the module: $(( $(errors) - e ))"
e=$(errors)
# A graceful restart keeps the loaded modules: stop and start.
mv $L/modules/mod_security.so /tmp/limits/
pid=$(cat /tmp/lshttpd/lshttpd.pid); kill -TERM "$pid"
for _ in $(seq 1 60); do kill -0 "$pid" 2>/dev/null || break; sleep 0.3; done
pkill -KILL -f 'lshttpd|openlitespeed' 2>/dev/null; sleep 1
echo "modules folder: $(ls $L/modules | paste -sd' ' -)"
lines=$(wc -l < $L/logs/error.log)
$L/bin/openlitespeed >/dev/null 2>&1
for _ in $(seq 1 60); do curl -s -o /dev/null -H "Host: tool.test" $U/ && break; sleep 0.3; done
echo "mod_security.so moved away, stopped and started: tool.test $(tool), new [ERROR] lines naming the module: $(( $(errors) - e )); the start's module list: $(tail -n +$(( lines + 1 )) $L/logs/error.log | grep -o 'cache [0-9.]*[^)]*' | head -1)"
kill -TERM -1 2>/dev/null; sleep 1; kill -KILL -1 2>/dev/null
exit 0
