#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh folder-guard copies it in): the
# visitors of the folder-guard proof, and what it looks at on the server.
# Two visitors come from addresses of their own, in a network namespace; the
# server is 192.0.2.1 to them, and itself asks from 127.0.0.1.
#   folder-guard.guest.sh start                  makes the visitors' network
#   folder-guard.guest.sh finish                 takes it away again, and ends a steady visitor
#   folder-guard.guest.sh ask FROM URL [HEADER]  a request; "user:password" comes on stdin, or an
#                                                empty line for none
#   folder-guard.guest.sh paths FROM HOST WORD   asks for each path on stdin, written as it is:
#                                                its status, whether WORD came, and the path
#   folder-guard.guest.sh kept FROM URL          asks until the page comes from the page cache
#   folder-guard.guest.sh steady start URL...    a visitor of the server's own keeps asking
#   folder-guard.guest.sh steady stop            how often it got something else than 200, and
#                                                how often a cut connection made it ask again
#   folder-guard.guest.sh challenge NAME TEXT    a file folder-guard-NAME as the panel puts it there for Let's Encrypt
#   folder-guard.guest.sh realms ACCOUNT USER    the folder's password files, and whether the
#                                                website's own user USER can read one
#   folder-guard.guest.sh passwords DIR          in which places the texts on stdin are found;
#                                                DIR is the panel's
#   folder-guard.guest.sh restart-web            the web server stops and starts
#   folder-guard.guest.sh stop-panel             the panel and its helper stop
set -uo pipefail

NETNS=sifguard
SERVER=192.0.2.1
VISITORS=(192.0.2.2 192.0.2.3)
LSWS=/usr/local/lsws
REALMS=/var/lib/sifruno-realms
STEADY=/run/folder-guard-steady

# one FROM HOST [CURL OPTION]... : curl as the visitor FROM, or as the server.
one() {
  local from="$1" host="$2"
  shift 2
  if [ "$from" = server ]; then
    curl -s --path-as-is --noproxy '*' --max-time 60 --resolve "$host:80:127.0.0.1" "$@"
  else
    ip netns exec "$NETNS" curl -s --path-as-is --noproxy '*' --max-time 60 --interface "$from" --resolve "$host:80:$SERVER" "$@"
  fi
}
host_of() { sed -E 's#^https?://([^/:]+).*#\1#' <<<"$1"; }
# A header's value out of curl's -D file.
header() { tr -d '\r' < "$1" | awk -v name="$2" 'BEGIN{FS=": *"} tolower($1)==name{sub(/^[^:]*: */, ""); v=$0} END{print v}'; }
end_steady() {
  [ -s "$STEADY/pid" ] && kill "$(cat "$STEADY/pid")" 2>/dev/null
  rm -rf -- "$STEADY"
}
take_away() {
  end_steady
  rm -f -- /var/lib/sifruno-acme/folder-guard-*
  ip netns del "$NETNS" 2>/dev/null
  ip link del sifguard0 2>/dev/null
  return 0
}

case "${1:-}" in
  start)
    take_away
    (
      set -e
      ip netns add "$NETNS"
      ip link add sifguard0 type veth peer name sifguard1 netns "$NETNS"
      ip addr add "$SERVER/28" dev sifguard0
      ip link set sifguard0 up
      ip -n "$NETNS" link set lo up
      for address in "${VISITORS[@]}"; do ip -n "$NETNS" addr add "$address/28" dev sifguard1; done
      ip -n "$NETNS" link set sifguard1 up
    ) || { echo "the visitors' network could not be made" >&2; exit 1; }
    # Nobody gave the visitors' network a zone, so firewalld has it in its
    # default one and drops what that one does not let in.
    wall="firewalld does not run"
    if systemctl is-active --quiet firewalld; then
      zone="$(firewall-cmd --get-zone-of-interface=sifguard0 2>/dev/null)" || zone="$(firewall-cmd --get-default-zone)"
      if [ "$zone" != trusted ] && ! firewall-cmd --quiet --zone="$zone" --query-service=http && ! firewall-cmd --quiet --zone="$zone" --query-port=80/tcp; then
        echo "firewalld runs, and its zone $zone, where the visitors' network is, does not let http in, so no visitor can reach a website. Open it, then run the proof again: firewall-cmd --zone=$zone --add-service=http" >&2
        exit 1
      fi
      wall="firewalld lets http in, in its zone $zone"
    fi
    echo "visitors ${VISITORS[*]}, this server $SERVER, $(rpm -q openlitespeed), $wall"
    ;;
  finish) take_away ;;
  ask)
    work="$(mktemp -d)"
    read -r login || true
    # The name and password go to curl in a file only root reads, not as an argument.
    login="${login//\\/\\\\}"
    if [ -n "$login" ]; then printf 'user = "%s"\n' "${login//\"/\\\"}" > "$work/login"; else : > "$work/login"; fi
    code="$(one "$2" "$(host_of "$3")" -K "$work/login" ${4:+-H "$4"} -D "$work/head" -o "$work/body" -w '%{http_code}' "$3")"
    head -c 4000 "$work/body" 2>/dev/null
    printf '\nstatus %s to=%s cache=%s asks=%s\n' "$code" "$(header "$work/head" location)" "$(header "$work/head" x-litespeed-cache)" "$(header "$work/head" www-authenticate)"
    rm -rf -- "$work"
    ;;
  paths)
    body="$(mktemp)"
    while IFS= read -r path; do
      [ -n "$path" ] || continue
      : > "$body"
      code="$(one "$2" "$3" -o "$body" -w '%{http_code}' "http://$3$path" < /dev/null)"
      if grep -qF -- "$4" "$body"; then shown=shown; else shown=-; fi
      printf '%s %s %s\n' "$code" "$shown" "$path"
    done
    rm -f -- "$body"
    ;;
  kept)
    work="$(mktemp -d)"
    answer=""
    for _ in $(seq 1 60); do
      one "$2" "$(host_of "$3")" -D "$work/head" -o "$work/body" "$3"
      answer="$(header "$work/head" x-litespeed-cache)"
      [[ "$answer" == hit* ]] && break
      sleep 1
    done
    echo "cache=$answer $(head -c 300 "$work/body" 2>/dev/null)"
    rm -rf -- "$work"
    ;;
  steady)
    if [ "$2" = run ]; then
      while :; do
        for url in "${@:3}"; do
          for try in 1 2; do
            code="$(one server "$(host_of "$url")" -o /dev/null -w '%{http_code}' "$url")"
            failure=$?
            [ "$failure" = 0 ] || code="$code, curl $failure"
            # 52, 55 and 56: the connection was there and was cut before the
            # answer was whole. A browser asks again, and so does this one, once.
            if [ "$try" = 2 ] || [[ ! "$failure" =~ ^5[256]$ ]]; then break; fi
            echo "$code" >> "$STEADY/cut"
          done
          echo "$code" >> "$STEADY/log"
          sleep 0.2
        done
      done
    fi
    if [ "$2" = stop ]; then
      [ -s "$STEADY/log" ] || { echo "no steady visitor was there"; exit 1; }
      sleep 1
      kill "$(cat "$STEADY/pid")" 2>/dev/null
      echo "answers $(wc -l < "$STEADY/log"), not 200: $(grep -vc '^200$' "$STEADY/log") ($(grep -v '^200$' "$STEADY/log" | sort | uniq -c | paste -sd, | tr -s ' ')), connections cut and asked again: $(wc -l < "$STEADY/cut")"
      rm -rf -- "$STEADY"
      exit 0
    fi
    end_steady
    install -d -m 0700 "$STEADY"
    : > "$STEADY/cut"
    setsid nohup "$0" steady run "${@:3}" > /dev/null 2>&1 < /dev/null &
    echo "$!" > "$STEADY/pid"
    echo started
    ;;
  challenge)
    # Where every website's config points the address to (internal/olsweb).
    dir="$(awk '/^context \/\.well-known\/acme-challenge\/ /{in_it=1} in_it && $1=="location"{print $2; exit}' "$LSWS"/conf/vhosts/sifruno-u*/vhconf.conf)"
    [ -d "$dir" ] || { echo "no folder for challenges: $dir"; exit 1; }
    printf '%s' "$3" > "${dir}folder-guard-$2"
    chmod 0644 "${dir}folder-guard-$2"
    restorecon "${dir}folder-guard-$2" 2>/dev/null
    echo "in $dir"
    ;;
  realms)
    dir="$REALMS/u${2:0:31}"
    [ -d "$dir" ] || { echo "files 0"; exit 0; }
    echo "files $(find "$dir" -type f | wc -l), folder $(stat -c '%U %a' "$dir"), files $(find "$dir" -type f -exec stat -c '%U %a' {} + | sort -u | paste -sd,)"
    # Only how each hash begins.
    echo "hashes $(cut -d: -f2 "$dir"/* 2>/dev/null | cut -c1-7 | sort | uniq -c | tr -s ' ' | paste -sd,)"
    # shellcheck disable=SC2016 # expanded by the inner shell
    echo "the website's user reads them: $(runuser -u "$3" -- bash -c 'cat "$1"/* >/dev/null 2>&1 && echo yes || echo no' _ "$dir")"
    # An "in" of 0 would only say that nothing was looked at.
    echo "named in its config: $(grep -c "$dir/" "$LSWS/conf/vhosts/sifruno-u${2:0:31}/vhconf.conf")"
    ;;
  passwords)
    dir="$2"
    word="$(mktemp)"
    grep . > "$word"
    [ -s "$word" ] || { echo "no word given"; exit 1; }
    look() { # look WHAT PLACE...
      local what="$1"
      shift
      if grep -rqsFf "$word" "$@"; then echo "$what: FOUND"; else echo "$what: no, in $(find "$@" -type f 2>/dev/null | wc -l) files"; fi
    }
    journalctl --since -3h -o cat > "$word.journal"
    cat /proc/[0-9]*/cmdline 2>/dev/null | tr '\0' '\n' > "$word.arguments"
    look "the panel helper's state" /var/lib/sifruno-broker
    look "the password files" "$REALMS"
    look "the web server's config and logs" "$LSWS/conf" "$LSWS/logs"
    look "the panel's state and log" "$dir/state" "$dir/panel.log"
    look "the journal" "$word.journal"
    look "the programs' arguments" "$word.arguments"
    rm -f -- "$word" "$word.journal" "$word.arguments"
    ;;
  restart-web)
    before="$(cat /run/openlitespeed.pid)"
    systemctl restart lsws
    for _ in $(seq 1 60); do [ "$(one server localhost -o /dev/null -w '%{http_code}' http://localhost/)" != 000 ] && break; sleep 1; done
    echo "the web server runs: $(systemctl is-active lsws), another process: $([ "$(cat /run/openlitespeed.pid)" != "$before" ] && echo yes || echo no)"
    ;;
  stop-panel)
    pkill -x sifruno
    for _ in $(seq 1 90); do pgrep -x sifruno > /dev/null || break; sleep 1; done
    systemctl stop sifruno-broker-proof
    echo "panel $(pgrep -x sifruno | wc -l), helper $(pgrep -x hostbroker | wc -l)"
    ;;
  *)
    echo "usage: folder-guard.guest.sh start | finish | ask FROM URL [HEADER] | paths FROM HOST WORD | kept FROM URL | steady start URL... | steady stop | challenge NAME TEXT | realms ACCOUNT USER | passwords DIR | restart-web | stop-panel" >&2
    exit 2
    ;;
esac
