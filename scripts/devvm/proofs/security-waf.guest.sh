#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh security-waf copies it in, with
# install.sh and waf/sifruno-waf.conf beside it): what the security-waf proof
# sets up and looks at on the server. The visitor is curl on the server
# itself, asking the web server on port 80 for a website's name.
#   security-waf.guest.sh prepare            installs the firewall as install.sh --waf does (its
#                                            own step_waf), and notes what it added
#   security-waf.guest.sh finish             takes away what prepare added; refuses while the
#                                            web server's config still reads the rules
#   security-waf.guest.sh ask HOST METHOD PATH [CONTENT-TYPE]
#                                            one request; its body on stdin (nothing for none);
#                                            prints the status
#   security-waf.guest.sh cached HOST PATH   a GET without a body; prints the status and
#                                            OpenLiteSpeed's X-LiteSpeed-Cache header (hit,
#                                            miss or none)
#   security-waf.guest.sh multipart HOST PATH
#                                            a multipart/form-data POST of the NAME=VALUE lines on
#                                            stdin; prints the status
#   security-waf.guest.sh wp HOST USER       signs in to WordPress (the password on stdin), opens
#                                            the editor and publishes a post through its REST
#                                            API, then looks at the post as a visitor
#   security-waf.guest.sh engine             the engine line of the server's module block, or
#                                            "none"
#   security-waf.guest.sh site ACCOUNT       the firewall lines of a website's vhconf.conf
#   security-waf.guest.sh log-lines          how many lines the audit log has
#   security-waf.guest.sh log-since N HOST   the records after line N for HOST (native
#                                            format): status, refused or let-through, method
#                                            and rule IDs, one a line
#   security-waf.guest.sh log-private        the log folder's owner and mode, and whether the
#                                            log holds a request's Cookie or Authorization
#                                            header line
set -uo pipefail

HERE=/opt/sifruno-proof
LSWS=/usr/local/lsws
WAF_DIR=/etc/sifruno/waf
LOG=/var/log/sifruno-waf/audit.log
NOTE=/var/lib/sifruno-proof-waf

curl_to() { # curl_to HOST [CURL OPTION]... : the web server on port 80, for HOST
  local host="$1"
  shift
  curl -s --noproxy '*' --max-time 60 --resolve "$host:80:127.0.0.1" "$@"
}

case "${1:-}" in
  prepare)
    install -d -m 0700 "$NOTE"
    if [ ! -s "$NOTE/made" ]; then
      {
        rpm -q ols-modsecurity >/dev/null 2>&1 || echo package
        [ -e "$WAF_DIR" ] || echo rules
        [ -e /var/log/sifruno-waf ] || echo log
        [ -e /etc/logrotate.d/sifruno-waf ] || echo logrotate
      } > "$NOTE/made"
      echo kept >> "$NOTE/made"
    fi
    rpm -q ols-modsecurity >/dev/null 2>&1 || dnf -y -q install ols-modsecurity || { echo "dnf could not install ols-modsecurity" >&2; exit 1; }
    # install.sh's own step, with its pins and its set -e, in a shell of its own.
    # shellcheck disable=SC2016 # expanded by that shell
    SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 bash -c 'source "$1"; WAF=yes; step_waf' install.sh "$HERE/install.sh" || { echo "install.sh's step_waf failed" >&2; exit 1; }
    echo "$(rpm -q openlitespeed ols-modsecurity | paste -sd' '), rules: $(find "$WAF_DIR" -mindepth 1 -maxdepth 1 -type d -printf '%f ' | sort), added by this proof: $(grep -v '^kept$' "$NOTE/made" | paste -sd, -)"
    ;;
  finish)
    [ -s "$NOTE/made" ] || exit 0
    if grep -rqsF -- "$WAF_DIR/" "$LSWS/conf"; then
      echo "the web server's config still reads $WAF_DIR, so it stays: turn the firewall off on the Security page, then run: $0 finish" >&2
      exit 1
    fi
    grep -qx rules "$NOTE/made" && rm -rf -- "$WAF_DIR"
    grep -qx log "$NOTE/made" && rm -rf -- /var/log/sifruno-waf
    grep -qx logrotate "$NOTE/made" && rm -f -- /etc/logrotate.d/sifruno-waf
    grep -qx package "$NOTE/made" && dnf -y -q remove ols-modsecurity
    rm -rf -- "$NOTE"
    echo "what this proof added is gone"
    ;;
  ask)
    if [ -n "${5:-}" ]; then
      curl_to "$2" -X "$3" -H "Content-Type: $5" --data-binary @- -o /dev/null -w '%{http_code}\n' "http://$2$4"
    else
      curl_to "$2" -X "$3" -o /dev/null -w '%{http_code}\n' "http://$2$4" < /dev/null
    fi
    ;;
  cached)
    curl_to "$2" -o /dev/null -D - "http://$2$3" < /dev/null | tr -d '\r' |
      awk 'NR == 1 { s = $2 } tolower($1) == "x-litespeed-cache:" { c = $2 } END { print s " cache=" (c == "" ? "none" : c) }'
    ;;
  multipart)
    fields=()
    while IFS= read -r line; do [ -n "$line" ] && fields+=(--form-string "$line"); done
    curl_to "$2" "${fields[@]}" -o /dev/null -w '%{http_code}\n' "http://$2$3"
    ;;
  wp)
    host="$2"
    work="$(mktemp -d)"
    trap 'rm -rf -- "$work"' EXIT
    # The password goes to curl in a file only root reads, not as an argument.
    IFS= read -r password
    printf '%s' "$password" > "$work/pwd"
    jar="$work/jar"
    curl_to "$host" -c "$jar" -o /dev/null "http://$host/wp-login.php"
    code="$(curl_to "$host" -b "$jar" -c "$jar" -D "$work/head" -o /dev/null -w '%{http_code}' \
      --data-urlencode "log=$3" --data-urlencode "pwd@$work/pwd" --data-urlencode "wp-submit=Log In" \
      --data-urlencode "redirect_to=http://$host/wp-admin/" --data-urlencode "testcookie=1" "http://$host/wp-login.php")"
    to="$(tr -d '\r' < "$work/head" | awk 'tolower($1)=="location:"{print $2}')"
    echo "signin $code to=$to"
    code="$(curl_to "$host" -b "$jar" -o "$work/editor" -w '%{http_code}' "http://$host/wp-admin/post-new.php")"
    nonce="$(grep -o 'createNonceMiddleware( *"[0-9a-f]*" *)' "$work/editor" | grep -o '[0-9a-f]\{10\}' | head -1)"
    echo "editor $code nonce=$([ -n "$nonce" ] && echo yes || echo no)"
    title="Bread of the week $(date +%s)"
    # What a person writes in the block editor: a heading, a link with a
    # query, quotes, an apostrophe and a list.
    body="$(python3 -I -c 'import json,sys; print(json.dumps({"title": sys.argv[1], "status": "publish", "content": "<!-- wp:heading --><h2 class=\"wp-block-heading\">Sourdough &amp; rye</h2><!-- /wp:heading --><!-- wp:paragraph --><p>Our \"best\" loaf, 20% off. It'"'"'s baked at 5 o'"'"'clock; <a href=\"https://example.org/shop?item=rye&amp;size=large\">order here</a>.</p><!-- /wp:paragraph --><!-- wp:list --><ul class=\"wp-block-list\"><li>Flour, water, salt</li><li>48 hours</li></ul><!-- /wp:list -->"}))' "$title")"
    # As the editor saves: /wp-json/ with pretty permalinks, else ?rest_route=.
    for route in "/wp-json/wp/v2/posts" "/index.php?rest_route=/wp/v2/posts"; do
      code="$(printf '%s' "$body" | curl_to "$host" -b "$jar" -H "X-WP-Nonce: $nonce" -H 'Content-Type: application/json' --data-binary @- -o "$work/saved" -w '%{http_code}' "http://$host$route")"
      [ "$code" = 404 ] || break
    done
    link="$(python3 -I -c 'import json,sys; d=json.load(open(sys.argv[1])); print(d.get("link",""))' "$work/saved" 2>/dev/null)"
    echo "save $code link=$([ -n "$link" ] && echo yes || echo no) through=${route%%\?*}"
    code="$(curl_to "$host" -o "$work/post" -w '%{http_code}' "${link:-http://$host/}")"
    echo "view $code shown=$(grep -qF "Sourdough" "$work/post" && echo yes || echo no)"
    ;;
  engine)
    line="$(grep -h 'SecRuleEngine' "$LSWS/conf/sifruno.conf" 2>/dev/null | head -1 | tr -s ' ')"
    echo "${line:-none}"
    ;;
  site)
    grep -hE 'modsecurity|SecRuleRemoveById' "$LSWS/conf/vhosts/sifruno-u${2:0:31}/vhconf.conf" 2>/dev/null | tr -s ' ' || true
    ;;
  log-lines)
    if [ -f "$LOG" ]; then wc -l < "$LOG"; else echo 0; fi
    ;;
  log-since)
    [ -f "$LOG" ] || exit 0
    # A record starts at its A boundary; part A has the host name, rule
    # 200030's message the method and status.
    tail -n "+$(( $2 + 1 ))" "$LOG" | python3 -I -c '
import re, sys
host = sys.argv[1]
def show(r):
    if r and r["host"] == host:
        print(r["status"], "refused" if r["refused"] else "let-through", r["method"], " ".join(r["ids"]))
r, part = None, ""
for line in sys.stdin:
    line = line.rstrip("\n")
    m = re.match(r"^---[A-Za-z0-9]{8}---([A-Z])--$", line)
    if m:
        part = m.group(1)
        if part == "A":
            r = {"host": "", "status": "-", "method": "-", "refused": False, "ids": []}
        elif part == "Z":
            show(r)
            r = None
        continue
    if r is None:
        continue
    if part == "A" and line and not r["host"]:
        a = line.split(" ")
        r["host"] = a[5] if len(a) == 7 else ""
    elif part == "H" and line.startswith("ModSecurity: "):
        r["refused"] = r["refused"] or line.startswith("ModSecurity: Access denied")
        rule = re.search(r"\] \[id \"([0-9]+)\"\]", line)
        if not rule:
            continue
        if rule.group(1) == "200030":
            d = re.search(r"\[msg \"Sifruno request\"\] \[data \"([A-Z]+) ([0-9]{3}) ", line)
            if d:
                r["method"], r["status"] = d.group(1), d.group(2)
        elif rule.group(1) not in r["ids"]:
            r["ids"].append(rule.group(1))
' "$3"
    ;;
  log-private)
    echo "folder $(stat -c '%U %a' /var/log/sifruno-waf), log $(stat -c '%U %a' "$LOG" 2>/dev/null)"
    echo "cookies or credentials in the log: $(grep -ciE '^(cookie|authorization|proxy-authorization):' "$LOG" 2>/dev/null || echo 0)"
    ;;
  *)
    echo "usage: security-waf.guest.sh prepare | finish | ask HOST METHOD PATH [CONTENT-TYPE] | cached HOST PATH | multipart HOST PATH | wp HOST USER | engine | site ACCOUNT | log-lines | log-since N HOST | log-private" >&2
    exit 2
    ;;
esac
