#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh own-certificate copies it in):
# what the own-certificate proof sets up and looks at on the server. The
# panel is customer-login.guest.sh's, started with Pebble, Let's Encrypt's
# test CA that provision.sh installs, as its certificate authority. A
# visitor is curl and openssl on the server itself, asking the web server
# on port 443 for a website's name.
#   own-certificate.guest.sh prepare DOMAIN...   starts Pebble, keeps its root for later
#                                                checks, and puts the names on one marked
#                                                line of /etc/hosts (the panel asks for a
#                                                name only when it reaches this server by it)
#   own-certificate.guest.sh served DOMAIN       the certificate the web server serves for
#                                                DOMAIN: its SHA-256 fingerprint and issuer
#   own-certificate.guest.sh verify DOMAIN       a visitor who trusts only the CA whose
#                                                certificate is on stdin: curl's status and
#                                                openssl's verify result
#   own-certificate.guest.sh pebble DOMAIN       the same, trusting only this run's Pebble root
#   own-certificate.guest.sh nowhere             how many of the panel's files (its state and
#                                                its log) hold one of the lines on stdin (a
#                                                key's lines); prints only the count
#   own-certificate.guest.sh record              the panel's record of own certificates: its
#                                                owner and mode, how many PEM blocks it holds
#                                                (none), and its entries
#   own-certificate.guest.sh stop-backdate       stops the panel and moves its certificate
#                                                manager's last attempts two hours back, so
#                                                that the next renewal check is free to act;
#                                                the proof then starts the panel again
#   own-certificate.guest.sh attempt ACCOUNT     the certificate manager's last attempt for
#                                                ACCOUNT, as its record has it
#   own-certificate.guest.sh log-lines           how many lines the panel's log has
#   own-certificate.guest.sh log-since N ACCOUNT the certificate manager's lines about ACCOUNT
#                                                after line N
#   own-certificate.guest.sh finish              takes the marked line out of /etc/hosts and
#                                                removes this proof's folder
set -uo pipefail

NOTE=/var/lib/sifruno-proof-own-certificate
HOSTS_MARK="# sifruno-proof own-certificate"
ACME_DIRECTORY=https://127.0.0.1:14000/dir
PEBBLE_API_CA=/etc/pebble/api-ca.pem

# The panel's folder: the working directory customer-login.guest.sh started it in.
panel_dir() {
  local pid
  pid="$(pgrep -x sifruno | head -1)"
  [ -n "$pid" ] || { echo "no panel runs" >&2; return 1; }
  readlink "/proc/$pid/cwd"
}

served() { # served DOMAIN
  openssl s_client -connect 127.0.0.1:443 -servername "$1" </dev/null 2>/dev/null |
    openssl x509 -noout -fingerprint -sha256 -issuer 2>/dev/null |
    sed -e 's/^sha256 Fingerprint=/fingerprint=/I' -e 's/://g; s/^fingerprint=\(.*\)$/fingerprint=\L\1/' | paste -sd ' '
}

visitor() { # visitor DOMAIN CA-FILE
  local code verify
  code="$(curl -s --noproxy '*' -m 20 -o /dev/null -w '%{http_code}' --resolve "$1:443:127.0.0.1" --cacert "$2" "https://$1/")"
  verify="$(openssl s_client -connect 127.0.0.1:443 -servername "$1" -CAfile "$2" -verify_hostname "$1" </dev/null 2>/dev/null | sed -n 's/^ *Verify return code: //p' | tail -1)"
  echo "curl=$code verify=$verify"
}

case "${1:-}" in
  prepare)
    shift
    install -d -m 0700 "$NOTE"
    systemctl start pebble-challtestsrv pebble
    for _ in $(seq 1 60); do curl -fs -o /dev/null --cacert "$PEBBLE_API_CA" "$ACME_DIRECTORY" && break; sleep 1; done
    curl -fsS --cacert "$PEBBLE_API_CA" -o "$NOTE/pebble-root.pem" https://127.0.0.1:15000/roots/0 || { echo "Pebble does not answer" >&2; exit 1; }
    sed -i "/$HOSTS_MARK\$/d" /etc/hosts
    printf '127.0.0.1 %s %s\n' "$*" "$HOSTS_MARK" >>/etc/hosts
    echo "Pebble answers; $(rpm -q openlitespeed openssl | paste -sd' '); /etc/hosts names $*"
    ;;
  served)
    served "$2"
    ;;
  verify)
    cat >"$NOTE/ca.pem"
    visitor "$2" "$NOTE/ca.pem"
    rm -f -- "$NOTE/ca.pem"
    ;;
  pebble)
    visitor "$2" "$NOTE/pebble-root.pem"
    ;;
  nowhere)
    dir="$(panel_dir)" || exit 1
    cat >"$NOTE/lines"
    [ -s "$NOTE/lines" ] || { echo "no lines to look for" >&2; rm -f -- "$NOTE/lines"; exit 1; }
    found="$(grep -rlF -f "$NOTE/lines" "$dir/state" "$dir/panel.log" 2>/dev/null | wc -l)"
    rm -f -- "$NOTE/lines"
    echo "$found"
    ;;
  record)
    dir="$(panel_dir)" || exit 1
    file="$dir/state/own-certificates/own-certificates.json"
    [ -f "$file" ] || { echo "none"; exit 0; }
    echo "$(stat -c '%U %a' "$file"), PEM blocks: $(grep -c -- '-----BEGIN' "$file")"
    python3 -I -c 'import json,sys; [print(" ", site, r["fingerprint"][:16] + "…", repr(r["issuer"]), r.get("by", ""), "free asked" if r.get("free_asked_at") else "") for site, rs in json.load(open(sys.argv[1]))["sites"].items() for r in rs]' "$file"
    ;;
  stop-backdate)
    dir="$(panel_dir)" || exit 1
    pid="$(pgrep -x sifruno | head -1)"
    kill "$pid"
    for _ in $(seq 1 90); do [ -d "/proc/$pid" ] || break; sleep 1; done
    [ ! -d "/proc/$pid" ] || { echo "the panel did not stop" >&2; exit 1; }
    python3 -I - "$dir/state/acme/certificates.json" <<'PY'
import datetime, json, sys
path = sys.argv[1]
data = json.load(open(path))
back = (datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(hours=2)).strftime("%Y-%m-%dT%H:%M:%SZ")
for r in data["sites"]:
    r["last_attempt"] = back
with open(path, "r+") as f:
    f.truncate()
    json.dump(data, f)
print(f"the panel stopped; {len(data['sites'])} last attempt(s) moved to {back}")
PY
    ;;
  attempt)
    dir="$(panel_dir)" || exit 1
    python3 -I -c 'import json,sys; print(next((r["last_attempt"] for r in json.load(open(sys.argv[1]))["sites"] if r["account_id"] == sys.argv[2]), "none"))' "$dir/state/acme/certificates.json" "$2"
    ;;
  log-lines)
    dir="$(panel_dir)" || exit 1
    wc -l <"$dir/panel.log"
    ;;
  log-since)
    dir="$(panel_dir)" || exit 1
    tail -n "+$(($2 + 1))" "$dir/panel.log" | grep -F "account $3" | grep -F 'acme:' || true
    ;;
  finish)
    sed -i "/$HOSTS_MARK\$/d" /etc/hosts
    rm -rf -- "$NOTE"
    echo "the marked /etc/hosts line and this proof's folder are gone"
    ;;
  *)
    echo "usage: own-certificate.guest.sh prepare DOMAIN... | served DOMAIN | verify DOMAIN | pebble DOMAIN | nowhere | record | stop-backdate | attempt ACCOUNT | log-lines | log-since N ACCOUNT | finish" >&2
    exit 2
    ;;
esac
