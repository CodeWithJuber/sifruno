#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh servers copies it in).
#   servers.guest.sh prepare WORK                  a test CA the VM trusts, the other panel's certificate, the names
#   servers.guest.sh start-other WORK DIR PORT TLSPORT   the second panel, with its own state
#   servers.guest.sh token WORK DIR TLSPORT OFFPORT  (the token on stdin) what it opens over HTTPS
#   servers.guest.sh kept WORK DIR DIR2            (the token on stdin) where the token is, and is not
#   servers.guest.sh kept-manage WORK DIR DIR2     (the second token on stdin) the same for managing websites
#   servers.guest.sh gone WORK DIR                 (the token on stdin) no file of this panel holds it
#   servers.guest.sh finish WORK DIR DIR2          put the server back, and remove both panels' folders
# The first panel and the broker are customer-login.guest.sh's. The second
# panel uses the same broker, so one server plays two: each lists the websites
# its own New website made. Its name resolves to a private address on a
# dummy interface, so the panel's shipped address rule is unchanged, and its
# certificate comes from a CA of this run that is in the VM's trust store
# until finish. No token is printed.
set -uo pipefail

SOCKET=/run/sifruno-broker/control.sock
LINK=sifsrv0
ADDRESS=10.213.45.1
OTHER=other.sifruno.test
OFF=off.sifruno.test
ANCHOR=/etc/pki/ca-trust/source/anchors/sifruno-servers-proof.pem
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}

cmd="${1:-}"
work="${2:-}"
case "$work" in /opt/sifruno-proof/servers-?*) ;; *) echo "usage: servers.guest.sh COMMAND WORK ..." >&2; exit 2 ;; esac

# status METHOD PATH: what the other panel answers to the token over HTTPS,
# with the certificate checked against the VM's trust store.
status() {
  printf 'header = "Authorization: Bearer %s"\n' "$token" |
    curl -s -K - -o /dev/null -w '%{http_code}' -X "$1" -H 'Content-Type: application/json' --data '{}' "https://$OTHER:$tls$2"
}

case "$cmd" in
  prepare)
    install -d -m 0700 "$work"
    cd "$work" || exit 1
    {
      openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -out ca.pem -days 7 -subj "/CN=Sifruno Servers proof CA" \
        -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign,cRLSign &&
        openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout other.key -out other.csr -subj "/CN=$OTHER" &&
        printf 'subjectAltName=DNS:%s\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\nbasicConstraints=critical,CA:FALSE\n' "$OTHER" >other.ext &&
        openssl x509 -req -in other.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 7 -extfile other.ext -out other.pem
    } >/dev/null 2>&1 || fail "the test certificates are made"
    rm -f ca.key
    install -m 0644 ca.pem "$ANCHOR" && update-ca-trust
    check "the test CA is in the VM's trust store" openssl verify -CAfile /etc/pki/tls/certs/ca-bundle.crt other.pem
    ip link add "$LINK" type dummy && ip addr add "$ADDRESS/32" dev "$LINK" && ip link set "$LINK" up || fail "the second address is made"
    cp -p /etc/hosts hosts.before
    printf '%s %s %s\n' "$ADDRESS" "$OTHER" "$OFF" >>/etc/hosts
    check "$OTHER resolves to the second address" bash -c "getent ahosts $OTHER | grep -q '^$ADDRESS '"
    exit "$fails"
    ;;
  start-other)
    dir="$3" port="$4" tls="$5"
    cd "$dir" || exit 1
    tar -xzf dist.tgz && tar -xzf state.tgz && install -m 0600 "$work/other.pem" "$work/other.key" . && chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno
    restorecon -R "$dir" 2>/dev/null
    runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$port --sites-listen '' --state ./state --ui ./dist \
      --accounts-socket $SOCKET --db-defaults-file /var/lib/sifpanel/db-admin.cnf \
      --https-listen 0.0.0.0:$tls --panel-host $OTHER --tls-cert ./other.pem --tls-key ./other.key >> panel.log 2>&1 & echo \$! > panel.pid"
    for _ in $(seq 90); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 2; done
    check "the second panel answers on 127.0.0.1:$port" curl -fs -o /dev/null "http://127.0.0.1:$port/"
    check "and over HTTPS as $OTHER, its certificate checked" curl -fs -o /dev/null "https://$OTHER:$tls/"
    exit "$fails"
    ;;
  token)
    dir="$3" tls="$4" off="$5"
    read -r token
    check "there is a token to try" test "${#token}" -eq 47
    check "nothing listens at the address that is off" bash -c "test -z \"\$(ss -Hlnt 'sport = :$off')\""
    check "the token reads /api/v1/look over HTTPS" test "$(status GET /api/v1/look)" = 200
    refused=0 tried=0
    for route in "GET /api/v1/websites/sites" "GET /api/v1/server" "GET /openapi.json" "POST /api/v1/websites/php" "POST /api/v1/look"; do
      tried=$((tried + 1))
      code="$(status ${route% *} ${route#* })"
      case "$code" in 401 | 403 | 405) refused=$((refused + 1)) ;; *) echo "      $route answered $code" ;; esac
    done
    check "and nothing else of $tried requests over HTTPS" test "$refused" -eq "$tried"
    exit "$fails"
    ;;
  kept)
    dir="$3" dir2="$4"
    read -r token
    file="$dir/state/servers/servers.json"
    check "there is a token to look for" test "${#token}" -eq 47
    check "the list of servers is sifpanel's and private (0600)" test "$(stat -c '%U %a' "$file" 2>/dev/null)" = "sifpanel 600"
    check "in a private folder (0700)" test "$(stat -c '%U %a' "$dir/state/servers" 2>/dev/null)" = "sifpanel 700"
    # The pattern goes in on stdin: it is in no process's arguments.
    check "and is the only file of this panel that holds the token" test "$(printf '%s\n' "$token" | grep -rlFf - "$dir/state")" = "$file"
    check "the other panel keeps no copy of it" bash -c "test -s '$dir2/state/operator/look-tokens.json' && ! grep -rqFf <(cat) '$dir2/state'" <<<"$token"
    check "its look token is not in the file an older release reads" bash -c "! grep -q '\"look\"' '$dir2/state/operator/tokens.json' 2>/dev/null"
    for log in "$dir/panel.log" "$dir2/panel.log"; do
      check "the token is not in $log" bash -c "test -s '$log' && ! grep -qFf <(cat) '$log'" <<<"$token"
    done
    check "there is a journal to look through" bash -c "journalctl -b --no-pager -o cat | grep -q ."
    check "nor in the journal" bash -c "! journalctl -b --no-pager -o cat | grep -qFf <(printf '%s\n' \"\$(cat)\")" <<<"$token"
    exit "$fails"
    ;;
  kept-manage)
    dir="$3" dir2="$4"
    read -r token
    file="$dir/state/servers/manage.json"
    check "there is a second token to look for" test "${#token}" -eq 47
    check "its file is sifpanel's and private (0600)" test "$(stat -c '%U %a' "$file" 2>/dev/null)" = "sifpanel 600"
    check "and is the only file of this panel that holds it" test "$(printf '%s\n' "$token" | grep -rlFf - "$dir/state")" = "$file"
    check "the list an older release reads says nothing of it" bash -c "! grep -q manage '$dir/state/servers/servers.json'"
    for log in "$dir/panel.log" "$dir2/panel.log"; do
      check "the second token is not in $log" bash -c "test -s '$log' && ! grep -qFf <(cat) '$log'" <<<"$token"
    done
    check "nor in the journal" bash -c "! journalctl -b --no-pager -o cat | grep -qFf <(printf '%s\n' \"\$(cat)\")" <<<"$token"
    exit "$fails"
    ;;
  gone)
    dir="$3"
    read -r token
    check "there is a token to look for" test "${#token}" -eq 47
    check "the folder of the list is there" test -d "$dir/state/servers"
    check "no file of this panel holds the removed server's token" bash -c "! grep -rqFf <(cat) '$dir/state'" <<<"$token"
    exit "$fails"
    ;;
  finish)
    [ -d "$work" ] || exit 0
    dir="$3" dir2="$4"
    case "$dir $dir2" in "/var/lib/sifpanel/"*" /var/lib/sifpanel/servers-"*) ;; *) echo "usage: servers.guest.sh finish WORK DIR DIR2" >&2; exit 2 ;; esac
    pkill -x sifruno
    systemctl stop sifruno-broker-proof 2>/dev/null
    rm -f "$ANCHOR" && update-ca-trust
    [ ! -f "$work/hosts.before" ] || cat "$work/hosts.before" >/etc/hosts
    ip link del "$LINK" 2>/dev/null
    check "the test CA is out of the trust store" bash -c "! openssl verify -CAfile /etc/pki/tls/certs/ca-bundle.crt '$work/other.pem'"
    check "$OTHER no longer resolves to the second address" bash -c "! grep -q '$ADDRESS' /etc/hosts"
    check "the second address is gone" bash -c "! ip link show $LINK"
    rm -rf -- "$work" "$dir" "$dir2"
    check "both panels' folders are removed" test ! -e "$dir" -a ! -e "$dir2"
    exit "$fails"
    ;;
  *)
    echo "usage: servers.guest.sh COMMAND WORK ..." >&2
    exit 2
    ;;
esac
