#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh admins copies it in).
#   admins.guest.sh start DIR PORT HTTPS_PORT   start the panel
#   admins.guest.sh reset DIR PORT NAME         panelctl admin reset, as root
#   admins.guest.sh check DIR PORT HTTPS_PORT   check what is stored, then start again
#   admins.guest.sh stop DIR                    end this run's panel and remove DIR
# The panel runs as sifpanel with throwaway state in DIR, on loopback only.
# Its certificate for panel.sifruno.test comes from a throwaway authority that
# only this process trusts, so it offers passkeys as with a public one.
# DIR/never-stored holds the browser run's passwords, setup links' secrets and
# API token, one a line; `check` looks for them and never prints them.
set -uo pipefail

fails=0
pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
run_panel() { # run_panel DIR PORT HTTPS_PORT
  runuser -u sifpanel -- sh -c "cd '$1' || exit 1; SSL_CERT_FILE='$1/ca.crt' nohup ./sifruno --listen 127.0.0.1:$2 --sites-listen '' --state ./state --ui ./dist \
    --https-listen 127.0.0.1:$3 --panel-host panel.sifruno.test --tls-cert ./panel.crt --tls-key ./panel.key >> panel.log 2>&1 & echo \$! > '$1/panel.pid'"
  for _ in $(seq 1 90); do curl -fs -o /dev/null "http://127.0.0.1:$2/" && return 0; sleep 1; done
  return 1
}
stop_panel() { # stop_panel DIR: this run's panel only, and wait for its end
  pkill -F "$1/panel.pid" -x sifruno || return 1
  for _ in $(seq 1 30); do pgrep -F "$1/panel.pid" -x sifruno >/dev/null || return 0; sleep 1; done
  return 1
}
# absent PATH...: none of the lines of $never is in these files. grep must
# answer "no match" (1): a file it cannot read (2) proves nothing.
absent() { grep -rqaFf "$never" -- "$@"; [ $? -eq 1 ]; }
# An empty $never, or an empty line in it, would make absent say nothing.
named() { [ "$(grep -c . "$never")" -ge 10 ] && ! grep -q '^$' "$never"; }
# list_admins DIR PORT: what the running panel answers, "NAME done|pending|expired"
# a line, read with the access key's session.
list_admins() {
  python3 -I - "$1/state/operator/access.key" "$2" <<'PY'
import http.client, json, sys

key, port = open(sys.argv[1]).read().strip(), int(sys.argv[2])


def call(method, path, body=None, cookie=""):
    c = http.client.HTTPConnection("127.0.0.1", port, timeout=30)
    head = {"Origin": f"http://127.0.0.1:{port}", "Content-Type": "application/json"}
    if cookie:
        head["Cookie"] = cookie
    c.request(method, path, body and json.dumps(body), head)
    r = c.getresponse()
    raw = r.read()
    if r.status != 200:
        sys.exit(f"HTTP {r.status}")
    return r, json.loads(raw)


r, _ = call("POST", "/api/v1/session/login", {"access_key": key})
_, admins = call("GET", "/api/v1/session/admins", cookie=r.getheader("Set-Cookie").split(";")[0])
for a in admins["items"]:
    print(a["username"], a["setup"])
PY
}
same() { [ -n "$1" ] && [ "$1" = "$2" ]; }
# several LIST: at least two can sign in and at least one still needs a link.
several() { [ "$(grep -c ' done$' <<<"$1")" -ge 2 ] && [ "$(grep -cE ' (pending|expired)$' <<<"$1")" -ge 1 ]; }

case "${1:-}" in
  start)
    dir="$2"
    echo "# guest: $(cat /etc/almalinux-release), kernel $(uname -r), SELinux $(getenforce)"
    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno panelctl && chmod 0600 panel.key
    restorecon -R "$dir" 2>/dev/null
    check "the panel answers as sifpanel" run_panel "$dir" "$3" "$4"
    check "it runs as sifpanel" bash -c "[ \"\$(ps -o user= -p \$(cat '$dir/panel.pid'))\" = sifpanel ]"
    check "it offers passkeys at its name" bash -c "curl -fs --cacert '$dir/ca.crt' --resolve 'panel.sifruno.test:$4:127.0.0.1' 'https://panel.sifruno.test:$4/api/v1/session/passkey-login' | grep -q '\"available\":true'"
    exit "$fails"
    ;;
  reset)
    # The answer holds a setup link: it goes to the browser script, which hides it.
    exec "$2/panelctl" --panel-url "http://127.0.0.1:$3" --state "$2/state" admin reset --username "$4"
    ;;
  check)
    dir="$2"
    file="$dir/state/operator/admins.json"
    never="$dir/never-stored"
    chmod 0600 "$never"
    check "admins.json is the panel's and private (0600)" test "$(stat -c '%U %a' "$file" 2>/dev/null)" = "sifpanel 600"
    signins="$dir/state/activity/sign-ins/activity.jsonl"
    check "the record of sign-ins is the panel's and private (0600)" test "$(stat -c '%U %a' "$signins" 2>/dev/null)" = "sifpanel 600"
    check "it keeps password hashes" grep -q '"algorithm": "argon2id"' "$file"
    check "the browser run named what must not be stored" named
    check "no file of the state holds one of its passwords, setup links or its API token" absent "$dir/state"
    check "the panel's log holds none of them" absent "$dir/panel.log"
    rm -f -- "$never"
    before="$(list_admins "$dir" "$3")"
    check "the panel lists several admins, and one who needs a new link" several "$before"
    check "the panel stops" stop_panel "$dir"
    written="$(wc -c <"$signins")"
    check "it starts again" run_panel "$dir" "$3" "$4"
    after="$(list_admins "$dir" "$3")"
    printf '%s\n' "$after" | sed 's/^/      /'
    check "started again, it lists the same admins" same "$before" "$after"
    check "the record of sign-ins is still there, and longer" test "$(wc -c <"$signins")" -gt "$written"
    check "SELinux denied the panel nothing" bash -c '! ausearch -m avc -ts recent 2>/dev/null | grep -q "comm=\"\(sifruno\|panelctl\)\""'
    exit "$fails"
    ;;
  stop)
    # The folder holds this run's access key and logins. Only a folder that
    # proof.sh admins makes is removed, and that one whole.
    if ! [[ "$2" =~ ^/var/lib/sifpanel/admins-[0-9]{8}T[0-9]{6}Z$ ]]; then
      echo "admins.guest.sh: not a folder of this proof: $2" >&2
      exit 2
    fi
    if [ -s "$2/panel.pid" ] && pgrep -F "$2/panel.pid" -x sifruno >/dev/null; then
      stop_panel "$2" || pkill -KILL -F "$2/panel.pid" -x sifruno
    fi
    rm -rf -- "$2"
    [ ! -e "$2" ]
    ;;
  *)
    echo "usage: admins.guest.sh start DIR PORT HTTPS_PORT | reset DIR PORT NAME | check DIR PORT HTTPS_PORT | stop DIR" >&2
    exit 2
    ;;
esac
