#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh webhooks copies it in).
#   webhooks.guest.sh prepare WORK DIR DOMAIN   the receiver, its certificate, its name; DIR is the
#                                               panel's folder, DOMAIN the website the proof will make
#   webhooks.guest.sh secret WORK               the secrets the receiver checks signatures with,
#                                               one a line on standard input
#   webhooks.guest.sh answer WORK STATUS        what the receiver answers from now on
#   webhooks.guest.sh got WORK                  what arrived, as a JSON list
#   webhooks.guest.sh waits WORK                an event that waits is on the disk, private
#   webhooks.guest.sh restart WORK PORT TLS_PORT   the panel stops and starts again
#   webhooks.guest.sh check WORK                the panel's folder is private; its log and the
#                                               journal hold no line of standard input (the address's
#                                               token and the secrets)
#   webhooks.guest.sh finish WORK DIR           put the server back: the website, the panel's folder
#                                               and the receiver are removed
# The panel and broker are customer-login.guest.sh's. The receiver runs in a
# network namespace of its own at a private address, under a name that ends in
# .test, so nothing can reach a real service: the panel refuses a loopback
# address. Only this panel trusts its throwaway CA (SSL_CERT_FILE). It checks
# each signature by itself, as docs/installation.md says; nothing of the
# panel's code is in it. The shipped rules and waits are unchanged.
set -uo pipefail

SOCKET=/run/sifruno-broker/control.sock
BIN=/opt/sifruno-proof
NS=sifruno-hooks
NEAR=10.213.46.1
FAR=10.213.46.2
NAME=hooks.proof.test
TRASH=/home/.sifruno-trash
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
# absent WORDS PLACE...: no line of WORDS is anywhere in PLACES. False when it
# could not look: no words, or a place that is gone or empty.
absent() { local words="$1" place; shift; [ -s "$words" ] && [ $# -gt 0 ] || return 1; for place; do [ -n "$(find "$place" -type f -size +0 -print -quit 2>/dev/null)" ] || return 1; grep -rqaFf "$words" -- "$place"; [ $? -eq 1 ] || return 1; done; }
# private FOLDER: sifpanel's alone, with every file in it.
private() { [ "$(stat -c '%U %a' "$1" 2>/dev/null)" = "sifpanel 700" ] && [ -n "$(find "$1" -type f)" ] && [ -z "$(find "$1" -type f ! \( -user sifpanel -perm 600 \))" ]; }
# panel_folder DIR: DIR is a folder that a proof made for its panel, by its
# full name, and not one that somebody's panel uses.
panel_folder() { [[ "$1" =~ ^/var/lib/sifpanel/customers-[0-9]{8}T[0-9]{6}Z$ ]]; }
# remove DOMAIN: deletes the website through the broker when the run stopped
# before the panel did.
remove() {
  local listed user="" id="" rev="" said
  listed="$(drive list)" || { fail "the broker says whether the website $1 is there"; return; }
  read -r user id rev < <(python3 -c 'import json,sys
for a in json.load(sys.stdin):
    if a["domain"] == sys.argv[1]: print(a["username"], a["id"], a["revision"])' "$1" <<<"$listed")
  if [ -z "$rev" ]; then echo "  the website $1 is not there any more"; return; fi
  if said="$(drive delete --id "$id" --revision "$rev" --reason 'webhooks proof done' 2>&1 >/dev/null)"; then pass "the broker deletes the website $1"; else fail "the broker deletes the website $1: $said"; fi
  for _ in $(seq 60); do [ -e "/home/$user" ] || [ -e "$TRASH/$id" ] || break; sleep 2; done
  check "its files are gone" test ! -e "/home/$user" -a ! -e "$TRASH/$id"
}

cmd="${1:-}"
work="${2:-}"
case "$work" in /opt/sifruno-proof/webhooks-?*) ;; *) echo "usage: webhooks.guest.sh COMMAND WORK ..." >&2; exit 2 ;; esac

case "$cmd" in
  prepare)
    dir="$3"
    install -d -m 0700 "$work"
    cd "$work" || exit 1
    printf '%s\n' "$dir" >panel
    printf '%s\n' "$4" >domain
    cat >receiver.py <<'PY'
import base64, hashlib, hmac, json, ssl, sys, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


def read(name, otherwise):
    try:
        return open(name).read().split()
    except FileNotFoundError:
        return otherwise


def signed_with(headers, body):
    # Which of the secrets made one of the signatures, counted from 0.
    text = b".".join([headers.get("webhook-id", "").encode(), headers.get("webhook-timestamp", "").encode(), body])
    given = headers.get("webhook-signature", "").split(" ")
    good = []
    for i, secret in enumerate(read("secrets", [])):
        key = base64.b64decode(secret[len("whsec_"):], validate=True)
        want = "v1," + base64.b64encode(hmac.new(key, text, hashlib.sha256).digest()).decode()
        if any(hmac.compare_digest(want, one) for one in given):
            good.append(i)
    return good, len(given)


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        status = int(read("answer", ["204"])[0])
        good, signatures = signed_with(self.headers, body)
        try:
            age = abs(time.time() - int(self.headers.get("webhook-timestamp", "")))
        except ValueError:
            age = None
        with open("got.jsonl", "a") as f:
            f.write(json.dumps({"at": time.time(), "path": self.path, "id": self.headers.get("webhook-id"), "age": age, "signed_with": good, "signatures": signatures,
                "type": self.headers.get("Content-Type"), "answered": status, "body": body.decode()}) + "\n")
        self.send_response(status)
        self.send_header("Content-Length", "0")
        self.end_headers()


server = ThreadingHTTPServer((sys.argv[1], int(sys.argv[2])), Handler)
context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain("leaf.pem", "leaf.key")
server.socket = context.wrap_socket(server.socket, server_side=True, do_handshake_on_connect=False)
server.serve_forever()
PY
    {
      openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -out ca.pem -days 7 -subj "/CN=Webhooks proof CA" \
        -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign,cRLSign &&
        openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout leaf.key -out leaf.csr -subj "/CN=$NAME" &&
        printf 'subjectAltName=DNS:%s\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\n' "$NAME" >leaf.ext &&
        openssl x509 -req -in leaf.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 7 -extfile leaf.ext -out leaf.pem
    } >/dev/null 2>&1 || fail "test certificates are made"
    rm -f ca.key
    install -m 0644 ca.pem "$dir/ca.pem"
    restorecon "$dir/ca.pem" 2>/dev/null

    ip netns add "$NS" && ip link add sifwh0 type veth peer name sifwh1 && ip link set sifwh1 netns "$NS" &&
      ip addr add "$NEAR/30" dev sifwh0 && ip link set sifwh0 up &&
      ip netns exec "$NS" ip addr add "$FAR/30" dev sifwh1 && ip netns exec "$NS" ip link set sifwh1 up &&
      ip netns exec "$NS" ip link set lo up || fail "the receiver's network namespace is made"
    nohup ip netns exec "$NS" python3 receiver.py "$FAR" 443 >receiver.log 2>&1 </dev/null &
    for _ in $(seq 60); do [ -n "$(ip netns exec "$NS" ss -Hlnt "sport = :443")" ] && break; sleep 1; done
    check "the receiver listens" test -n "$(ip netns exec "$NS" ss -Hlnt "sport = :443")"
    cp -p /etc/hosts hosts.before
    printf '%s %s\n' "$FAR" "$NAME" >>/etc/hosts
    check "$NAME leads to the receiver and nowhere else" test "$(getent ahosts "$NAME" | awk '{print $1}' | sort -u)" = "$FAR"
    exit "$fails"
    ;;
  secret)
    cat >"$work/secrets.new" && mv "$work/secrets.new" "$work/secrets"
    ;;
  answer)
    printf '%s\n' "$3" >"$work/answer.new" && mv "$work/answer.new" "$work/answer"
    ;;
  got)
    python3 -c 'import json,os,sys
print(json.dumps([json.loads(line) for line in open(sys.argv[1])] if os.path.exists(sys.argv[1]) else []))' "$work/got.jsonl"
    ;;
  waits)
    folder="$(cat "$work/panel")/state/webhooks"
    check "the event that waits is on the disk" grep -q '"customer.removed"' "$folder/queue.json"
    check "private to the panel's user" private "$folder"
    exit "$fails"
    ;;
  restart)
    dir="$(cat "$work/panel")"
    SSL_CERT_FILE="$dir/ca.pem" "$BIN/customer-login.guest.sh" restart "$dir" "$3" "$4"
    ;;
  check)
    dir="$(cat "$work/panel")"
    cat >"$work/words"
    check "there is an address and two secrets to look for" test "$(wc -l <"$work/words")" -eq 3
    check "the settings' folder is sifpanel's and private (0700, files 0600)" private "$dir/state/webhooks"
    check "the panel's log holds neither the address nor a secret" absent "$work/words" "$dir/panel.log"
    check "nor does the journal" bash -c "journalctl -b --no-pager -o cat >'$work/journal' && test -s '$work/journal' && ! grep -qFf '$work/words' '$work/journal'"
    exit "$fails"
    ;;
  finish)
    dir="${3:-}"
    panel_folder "$dir" || { echo "not a folder of this proof: $dir" >&2; exit 2; }
    # Twice is once: the way out of proof.sh calls it again.
    [ -d "$work" ] || [ -d "$dir" ] || exit 0
    # The panel first: it sends by itself, and is not to look for the name
    # when the receiver is gone.
    pkill -x sifruno
    for _ in $(seq 90); do pgrep -x sifruno >/dev/null || break; sleep 1; done
    [ ! -s "$work/domain" ] || remove "$(cat "$work/domain")"
    systemctl stop sifruno-broker-proof 2>/dev/null
    ip netns pids "$NS" 2>/dev/null | xargs -r kill
    [ ! -f "$work/hosts.before" ] || cat "$work/hosts.before" >/etc/hosts
    ip netns del "$NS" 2>/dev/null # takes both ends of the link with it
    check "$NAME leads nowhere" bash -c "! getent ahosts '$NAME'"
    check "the network namespace is gone" bash -c "! ip netns list | grep -q '^$NS'"
    rm -rf -- "$work" "$dir"
    check "this proof's folders are gone" test ! -e "$work" -a ! -e "$dir"
    exit "$fails"
    ;;
  *)
    echo "usage: webhooks.guest.sh COMMAND WORK ..." >&2
    exit 2
    ;;
esac
