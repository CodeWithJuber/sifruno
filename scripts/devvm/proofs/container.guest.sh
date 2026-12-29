#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh container copies it in): what the
# container proof looks at and does on the server.
#   container.guest.sh start                    Podman is installed; its version
#   container.guest.sh cert ACCOUNT NAME...     a certificate for the names, from a CA
#                                               made here and thrown away
#   container.guest.sh ask URL [CURL OPTION]... a request from the server itself
#   container.guest.sh client ACCOUNT PATH      the address the web server logged for PATH
#   container.guest.sh upload URL MEGABYTES     post that much
#   container.guest.sh websocket HOST           say hello over wss:// and print the answer
#   container.guest.sh look UID                 who runs the app, and what the server has of it
#   container.guest.sh secret UID DIR           where the text on stdin is found
#   container.guest.sh targets ACCOUNT UID USER PORT NEIGHBOUR-UID NEIGHBOUR-DOMAIN
#                                               every address a neighbour's .htaccess could
#                                               give the app
#   container.guest.sh try-page ACCOUNT UID     the PHP page a neighbour tries with
#   container.guest.sh kill UID                 end everything of the website at once
#   container.guest.sh hold UID                 a program of the website's own holds its
#                                               other processes and never lets go
#   container.guest.sh older ACCOUNT            the web server's config without the app, as an
#                                               older release writes it
#   container.guest.sh left UID                 what is left of the app
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
APPS=/var/lib/sifruno-broker/apps
LSWS=/usr/local/lsws
home_of() { getent passwd "$1" | cut -d: -f6; }
as() { runuser -u "$(id -un "$1")" -- "${@:2}"; }
# The app itself, by its command: Node names its main thread otherwise.
app_pid() { pgrep -u "$1" -f '^node ' | head -n 1; }
one() { curl -sk --max-time 90 --resolve "$1:80:127.0.0.1" --resolve "$1:443:127.0.0.1" "${@:2}"; }
host_of() { sed -E 's#^https?://([^/:]+).*#\1#' <<<"$1"; }

case "${1:-}" in
  start)
    rpm -q podman >/dev/null 2>&1 || dnf -y -q install podman >/dev/null 2>&1
    rpm -q podman passt crun openlitespeed | paste -sd ' '
    ;;
  cert)
    id="$2"
    shift 2
    dir="$(mktemp -d /var/lib/sifpanel/cert.XXXXXX)"
    cd "$dir" || exit 1
    openssl req -x509 -newkey rsa:2048 -nodes -keyout ca.key -out ca.pem -days 90 -subj '/CN=Container proof CA' \
      -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign 2>/dev/null
    openssl req -newkey rsa:2048 -nodes -keyout key.pem -out leaf.csr -subj "/CN=$1" 2>/dev/null
    printf 'subjectAltName=%s\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n' "$(printf 'DNS:%s\n' "$@" | paste -sd,)" > leaf.cnf
    openssl x509 -req -in leaf.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 60 -extfile leaf.cnf -out leaf.pem 2>/dev/null
    cat leaf.pem ca.pem > chain.pem
    chown -R sifpanel:sifpanel "$dir"
    drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
    revision="$(drive list | python3 -c "import json,sys; print([a['revision'] for a in json.load(sys.stdin) if a['id']=='$id'][0])")"
    drive certificate --id "$id" --revision "$revision" --cert-file "$dir/chain.pem" --key-file "$dir/key.pem" >/dev/null && echo installed
    rm -rf -- "$dir"
    ;;
  ask)
    url="$2"
    shift 2
    # No answer is an answer here: it prints status 000.
    one "$(host_of "$url")" -w '\nstatus %{http_code} %{redirect_url} http/%{http_version}\n' "$@" "$url" || true
    ;;
  client)
    log="$LSWS/logs/sifruno/u${2:0:31}/access.log"
    line=""
    for _ in $(seq 1 60); do
      line="$(grep -F " $3 " "$log" 2>/dev/null | tail -n 1)"
      [ -n "$line" ] && break
      sleep 1
    done
    awk '{gsub(/"/, "", $1); print $1}' <<<"$line"
    ;;
  upload) head -c "$(($3 * 1000000))" /dev/zero | one "$(host_of "$2")" -w '\nstatus %{http_code}\n' -X POST -H 'Content-Type: application/octet-stream' -T - "$2" ;;
  websocket)
    python3 - "$2" <<'PY'
import base64, os, socket, ssl, sys
host = sys.argv[1]
c = ssl.create_default_context(); c.check_hostname = False; c.verify_mode = ssl.CERT_NONE
s = c.wrap_socket(socket.create_connection(("127.0.0.1", 443), 60), server_hostname=host)
s.settimeout(60)
key = base64.b64encode(os.urandom(16)).decode()
s.sendall(f"GET /socket HTTP/1.1\r\nHost: {host}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n".encode())
print(s.recv(4096).split(b"\r\n")[0].decode())
text = b"hello from outside"
mask = os.urandom(4)
s.sendall(bytes([0x81, 0x80 | len(text)]) + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(text)))
print("answer:", s.recv(4096)[2:].decode())
PY
    ;;
  look)
    uid="$2"
    pid="$(app_pid "$uid")"
    [ -n "$pid" ] || { echo "no node process runs as $uid"; exit 0; }
    echo "app: uid $(stat -c %u "/proc/$pid") cgroup $(cut -d: -f3- "/proc/$pid/cgroup")"
    echo "rights: $(awk '/^(NoNewPrivs|CapEff|CapBnd|Seccomp):/{printf "%s %s ", $1, $2}' "/proc/$pid/status")"
    echo "selinux: $(tr -d '\0' < "/proc/$pid/attr/current") $(getenforce)"
    echo "limits: $(systemctl show "sifruno-app-$uid.service" -p MemoryMax --value) of $(systemctl show "user-$uid.slice" -p MemoryMax --value) bytes"
    echo "server's own: $(ss -Hltn 'src 127.0.0.1 and ( sport = :3306 or sport = :8090 )' | awk '{print $4}' | sort -u | wc -l) of 2 listen on the server's 127.0.0.1"
    echo "opened: $(ss -Hltnp | grep -c -E 'conmon|pasta|MainThread|node|systemd-socket') ports of the server"
    echo "socket: $(stat -c '%U %a' "/run/sifruno-apps/$uid.sock"), web server runs as $(ps -o user= -C litespeed,openlitespeed | grep -vx root | sort -u | paste -sd,)"
    echo "image: $(du -sm "$(home_of "$uid")/.sifruno-container" | cut -f1) MB in the home, owned by others: $(find "$(home_of "$uid")/.sifruno-container" ! -uid "$uid" | wc -l)"
    echo "lingering: $(find /var/lib/systemd/linger -type f 2>/dev/null | wc -l), user managers: $(systemctl list-units --no-legend "user@$uid.service" | wc -l)"
    ;;
  secret)
    uid="$2"
    dir="$3"
    word="$(mktemp)"
    cat > "$word"
    [ -s "$word" ] || { echo "no word given"; exit 1; }
    has() { if grep -rqsFf "$word" "$@"; then echo yes; else echo no; fi; }
    env="$(find "$APPS" -name '*.env-*' | head -n 1)"
    echo "the root-only file: $(has "$env"), $(stat -c '%U %a' "$env"), folder $(stat -c '%U %a' "$APPS")"
    echo "the app's record: $(has "$APPS" --include='*.json')"
    echo "the unit files: $(has /etc/systemd/system --include='sifruno-app*') in $(find /etc/systemd/system -name 'sifruno-app*' -type f | wc -l)"
    echo "the accounts' database: $(has /var/lib/sifruno-broker/hostaccounts.db)"
    echo "the web server's config and logs: $(has "$LSWS/conf" "$LSWS/logs")"
    echo "the panel's state and log: $(has "$dir/state" "$dir/panel.log") in $(find "$dir/state" -type f | wc -l)"
    journalctl --since -2h -o cat > "$word.journal"
    echo "the journal: $(has "$word.journal") in $(wc -l < "$word.journal")"
    cat /proc/[0-9]*/cmdline 2>/dev/null | tr '\0' '\n' > "$word.arguments"
    echo "the programs' arguments: $(has "$word.arguments") in $(wc -l < "$word.arguments")"
    echo "the image's folder: $(has "$(home_of "$uid")/.sifruno-container")"
    rm -f -- "$word" "$word.journal" "$word.arguments"
    ;;
  targets)
    id="$2" uid="$3" user="$4" port="$5" mine="$6" domain="$7"
    file="$(home_of "$mine")/public_html/.htaccess"
    name="sifruno-$(python3 -c "import json; print(json.load(open('$APPS/$id.json'))['name'])")"
    guesses=("http://$id" "http://sifruno-$id" "http://u$id" "http://sifruno-u$id" "http://sifruno-u${id:0:31}" "http://$uid" "http://$user" "http://sifruno-$user" "http://sifruno-app-$uid" "http://sifruno-app-$uid.service"
      "http://sifruno-app-$uid.socket" "http://sifruno-app-web-$uid" "http://run/sifruno-apps/$uid.sock" "http://uds://run/sifruno-apps/$uid.sock" "uds://run/sifruno-apps/$uid.sock" "unix:/run/sifruno-apps/$uid.sock|http://localhost"
      "http://127.0.0.1:$port" "http://localhost:$port" "ws://sifruno-$id" "ws://run/sifruno-apps/$uid.sock" "ws://127.0.0.1:$port")
    {
      echo 'RewriteEngine On'
      echo "RewriteRule ^known/ $name/x [P,L]" | sed "s#$name#http://$name#"
      for i in "${!guesses[@]}"; do echo "RewriteRule ^guess$i/ ${guesses[$i]}/x [P,L]"; done
    } > "$file"
    chown "$mine:$mine" "$file"
    chmod 0644 "$file"
    restorecon "$file" 2>/dev/null
    # The rules work once OpenLiteSpeed has read the file: with the app's
    # true name, which only root knows, they do reach it.
    known() {
      local _
      for _ in $(seq 1 60); do
        if grep -q '"app":"node' <<<"$(one "$domain" "http://$domain/known/")"; then echo yes; return; fi
        sleep 2
      done
      echo no
    }
    echo "with the app's true name, before: reached $(known)"
    # 404 is this website without the rules: a worker that has not read the
    # file yet. It says nothing of the guess, so ask again. curl's 52 is a
    # connection the web server took and closed, its answer to ws://.
    reached=0
    tried=0
    for i in "${!guesses[@]}"; do
      what="NOT TRIED"
      for _ in $(seq 1 30); do
        rm -f /tmp/container-guess
        code="$(one "$domain" -o /tmp/container-guess -w '%{http_code}' "http://$domain/guess$i/")"
        ended=$?
        if [ "$ended" = 52 ]; then what="closed "; break; fi
        if [ "$ended" = 0 ] && [ "$code" != 404 ]; then what=refused; break; fi
        sleep 2
      done
      if grep -qs '"app":"node' /tmp/container-guess; then reached=$((reached + 1)); what=REACHED; fi
      [ "$what" = "NOT TRIED" ] || tried=$((tried + 1))
      echo "  $what $code ${guesses[$i]}"
    done
    echo "guesses: ${#guesses[@]}, tried: $tried, reached: $reached"
    echo "with the app's true name, after: reached $(known)"
    places=(/etc /run /var/log "$LSWS" /dev/shm /tmp)
    echo "the true name: in $(grep -lF "$name" /etc/systemd/system/sifruno-app* 2>/dev/null | wc -l) unit files, $(journalctl --since -2h -o cat | grep -cF "$name") journal lines, $(as "$mine" grep -rlF "$name" "${places[@]}" 2>/dev/null | grep -cv '^/tmp/container-guess$') of the $(as "$mine" find "${places[@]}" -type f -readable 2>/dev/null | wc -l) files a website can read"
    rm -f -- "$file" /tmp/container-guess
    ;;
  try-page)
    id="$2" uid="$3" home="$(home_of "$3")" pid="$(app_pid "$3")"
    cat <<PHP
<?php
\$r = [];
\$look = function (\$name, \$do) use (&\$r) { \$v = @\$do(); \$r[\$name] = (\$v === false || \$v === null || \$v === '' || \$v === []) ? 'no' : 'YES'; };
\$look('its own file', fn() => file_get_contents(__FILE__));
\$look('the server\'s web port', fn() => fsockopen('127.0.0.1', 80, \$e, \$s, 3));
\$look('the app\'s socket', fn() => stream_socket_client('unix:///run/sifruno-apps/$uid.sock', \$e, \$s, 3));
\$look('the app\'s port', fn() => fsockopen('127.0.0.1', 3000, \$e, \$s, 3));
\$look('the website\'s home', fn() => scandir('$home'));
\$look('its app-data', fn() => file_get_contents('$home/app-data/server.mjs'));
\$look('its image', fn() => scandir('$home/.sifruno-container'));
\$look('the variables given to the app', fn() => file_get_contents('/run/credentials/sifruno-app-$uid.service/env'));
\$look('the environment of its process', fn() => file_get_contents('/proc/$pid/environ'));
\$look('its root folder', fn() => scandir('/proc/$pid/root'));
\$look('the broker\'s record', fn() => file_get_contents('$APPS/$id.json'));
\$look('the app\'s journal', fn() => shell_exec('journalctl -n 5 _UID=$uid 2>/dev/null | grep listening'));
\$look('a signal to it', fn() => function_exists('posix_kill') && posix_kill($pid, 0));
echo json_encode(\$r);
PHP
    ;;
  kill)
    echo "$(pgrep -u "$2" | wc -l) processes"
    pkill -9 -u "$2"
    ;;
  hold)
    # What a hostile website can do without root: it attaches to each thread as
    # a debugger does and never continues it. A held process keeps running in
    # name only, and SIGTERM waits for the debugger.
    cat > /run/container-hold.py <<'PY'
import ctypes, os, time
libc = ctypes.CDLL(None, use_errno=True)
libc.ptrace.argtypes = [ctypes.c_long, ctypes.c_long, ctypes.c_void_p, ctypes.c_void_p]
said = []
for pid in filter(str.isdigit, os.listdir("/proc")):
    try:
        if int(pid) == os.getpid() or os.stat("/proc/" + pid).st_uid != os.getuid():
            continue
        name, threads = open(f"/proc/{pid}/comm").read().strip(), os.listdir(f"/proc/{pid}/task")
    except OSError:
        continue
    held = [libc.ptrace(16, int(t), None, None) for t in threads]  # PTRACE_ATTACH
    said.append(f"{name} {held.count(0)}/{len(threads)}")
print("held:", ", ".join(sorted(said)), flush=True)
time.sleep(3600)
PY
    chmod 0644 /run/container-hold.py
    rm -f /run/container-hold.out
    as "$2" setsid nohup python3 -I /run/container-hold.py > /run/container-hold.out 2>&1 < /dev/null &
    for _ in $(seq 1 60); do [ -s /run/container-hold.out ] && break; sleep 1; done
    cat /run/container-hold.out
    ;;
  older)
    # Such a release knows no apps, so its config does not send the domain to
    # one. Here the app is moved away from / and the web server reads that.
    file="$LSWS/conf/vhosts/sifruno-u${2:0:31}/vhconf.conf"
    sed -i -E 's#^(context|websocket) / \{$#\1 /moved-away/ {#' "$file" && kill -USR1 "$(cat /run/openlitespeed.pid)" && grep -c '^[a-z]* /moved-away/ {' "$file"
    ;;
  left)
    uid="$2"
    echo "processes $(pgrep -u "$uid" | wc -l), the app's $(cat /sys/fs/cgroup/user.slice/"user-$uid.slice"/sifruno-app*/cgroup.procs 2>/dev/null | wc -l), units $(systemctl list-units --all --no-legend "sifruno-app*$uid*" | wc -l), unit files $(find /etc/systemd/system -name "sifruno-app*$uid*" | wc -l), mounts $(grep -c "sifruno-app-$uid\|/\.sifruno-container/" /proc/mounts), in /run $(find /run -maxdepth 2 \( -path "/run/sifruno-apps/$uid.sock" -o -path "/run/sifruno-app-$uid" \) | wc -l), records $(find "$APPS" -type f | wc -l), shared memory $(find /dev/shm -name 'libpod*' | wc -l), files of its number $(find / -xdev -uid "$uid" -not -path '/proc/*' -not -path '/var/lsns/*' 2>/dev/null | wc -l) and in /home $(find /home -uid "$uid" -path '*/.sifruno-container*' 2>/dev/null | wc -l)"
    ;;
  *)
    echo "usage: container.guest.sh start | cert ACCOUNT NAME... | ask URL | client ACCOUNT PATH | upload URL MEGABYTES | websocket HOST | look UID | secret UID DIR | targets ACCOUNT UID USER PORT NEIGHBOUR-UID NEIGHBOUR-DOMAIN | try-page ACCOUNT UID | kill UID | hold UID | left UID" >&2
    exit 2
    ;;
esac
