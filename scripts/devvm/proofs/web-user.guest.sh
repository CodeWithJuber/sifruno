#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh web-user copies it in). Proves
# that websites follow the user OpenLiteSpeed's workers run as. From 1.9.6 a
# new install's config names one of their own (workerUser lswrkr); a broker
# that gives read access to `user` there leaves every website at 403. The
# installer's own function finds the user, and a broker started with another
# one than before gives it every website at its start. Prints PASS/FAIL per
# check. It changes OpenLiteSpeed's config for section 5 and puts it back.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
CONF="$LSWS/conf/httpd_config.conf"
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
LIVE="wua${RUNID}"
PAUSED="wub${RUNID}"
PANEL="panel${RUNID}.proof.test"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
field() { python3 -c "import json,sys; d=json.load(sys.stdin); print(d$1)"; }
revision() { python3 -c "import json,sys; d=json.load(sys.stdin); print(d.get('account', d)['revision'])"; }
listed_revision() { drive list | python3 -c "import json,sys; d=json.load(sys.stdin); print(next(a['revision'] for a in (d if isinstance(d, list) else d['accounts']) if a['username'] == '$1'))"; }
code() { curl -s -o /dev/null -w '%{http_code}' -H "Host: $1.proof.test" "http://127.0.0.1$2"; }
wait_code() { # wait_code USER PATH CODE
  local _
  for _ in $(seq 1 90); do [ "$(code "$1" "$2")" = "$3" ] && return 0; sleep 2; done
  return 1
}
acl_users() { getfacl -n --omit-header --absolute-names "$1" 2>/dev/null | grep -E '^user:[0-9]+:' | paste -sd ' '; }
# What the installer gives the broker: its own function, on this config.
installer_user() { bash -c 'SIFRUNO_INSTALL_FUNCTIONS_ONLY=1 . "$0" && ols_worker' "$BIN/install.sh"; }
worker_users() { ps -o user= -C litespeed,openlitespeed,lshttpd --sort user | sort | uniq -c | paste -sd ';' | tr -s ' '; }
start_broker() { # start_broker WEB_USER
  systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
  systemctl reset-failed sifruno-broker-proof 2>/dev/null
  local since
  since="$(date '+%F %T')"
  systemd-run --quiet --unit sifruno-broker-proof --collect \
    "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "$1" --panel-host "$PANEL"
  for _ in $(seq 1 120); do [ -S "$SOCKET" ] && break; sleep 1; done
  check "the broker started with --web-user $1" test -S "$SOCKET"
  journalctl -u sifruno-broker-proof --since "$since" -o cat --no-pager | grep '^sifruno broker:' | sed 's/^/  /'
}
make_site() { # make_site USER; prints ID and the revision once live
  local a id rev
  a="$(drive create --username "$1" --domain "$1.proof.test" --reason 'Web user proof')" || return 1
  id="$(printf '%s' "$a" | field '["id"]')"
  runuser -u "$1" -- sh -c "cd /home/$1/public_html && umask 022 && printf 'plain file\n' > page.html && printf '%s\n' '<?php echo \"php as \", posix_getpwuid(posix_geteuid())[\"name\"] ?? \"?\";' > index.php"
  rev="$(drive web --id "$id" --revision "$(printf '%s' "$a" | revision)" --php 8.3 --quota-mib 200 --reason 'Go live' | revision)" || return 1
  printf '%s %s\n' "$id" "$rev"
}

echo "# Websites follow the user OpenLiteSpeed's workers run as"
echo "# $(date -u +%FT%TZ)  $(rpm -q openlitespeed lsphp83 | paste -sd ' ')  SELinux $(getenforce)"
grep -nE '^(workerUser|user|group)[[:space:]]' "$CONF" | sed 's/^/  httpd_config.conf:/'
server_user="$(awk '$1=="user"{print $2; exit}' "$CONF")"
worker_user="$(awk '$1=="workerUser"{print $2; exit}' "$CONF")"
echo "  OpenLiteSpeed's processes run as:$(worker_users)"
if [ -z "$worker_user" ]; then
  echo "This OpenLiteSpeed config names no workerUser, so there is nothing to show here. Install 1.9.6 or later afresh."
  exit 2
fi
server_uid="$(id -u "$server_user")"
worker_uid="$(id -u "$worker_user")"

echo
echo "## 1. The user the installer gives the broker"
check "it is workerUser, $worker_user" test "$(installer_user)" = "$worker_user"

echo
echo "## 2. As before the fix: the broker gives access to user, $server_user"
start_broker "$server_user"
read -r live_id live_rev < <(make_site "$LIVE") || fail "the first website is made"
read -r paused_id paused_rev < <(make_site "$PAUSED") || fail "the second website is made"
paused_rev="$(drive state --id "$paused_id" --revision "$paused_rev" --state suspended --reason 'Suspended while the user changes' | revision)" || fail "the second website is suspended"
sleep 5
echo "  public_html ACL: $(acl_users "/home/$LIVE/public_html"); $server_user is $server_uid, $worker_user is $worker_uid"
check "a plain file answers 403" wait_code "$LIVE" /page.html 403
check "PHP answers 403" wait_code "$LIVE" /index.php 403

echo
echo "## 3. The broker started with $worker_user gives it every website"
start_broker "$worker_user"
check "a plain file answers 200, with no change of the website" wait_code "$LIVE" /page.html 200
check "PHP answers 200" wait_code "$LIVE" /index.php 200
check "and runs as the website's own user" bash -c "curl -s -H 'Host: $LIVE.proof.test' http://127.0.0.1/index.php | grep -qx 'php as $LIVE'"
echo "  home ACL: $(acl_users "/home/$LIVE"); public_html ACL: $(acl_users "/home/$LIVE/public_html")"
check "the home names $worker_user alone, to traverse" test "$(acl_users "/home/$LIVE")" = "user:$worker_uid:--x"
check "public_html names $worker_user alone, to read" test "$(acl_users "/home/$LIVE/public_html")" = "user:$worker_uid:r-x"
check "both keep mode 0750" test "$(stat -c %a "/home/$LIVE" "/home/$LIVE/public_html" | paste -sd ' ')" = "750 750"
check "the website's revision did not change" test "$(listed_revision "$LIVE")" = "$live_rev"
check "$server_user reads no website any more" bash -c "! setpriv --reuid=$server_uid --regid=$server_uid --clear-groups cat /home/$LIVE/public_html/page.html"
paused_rev="$(drive state --id "$paused_id" --revision "$paused_rev" --state active --reason 'Resume' | revision)" || fail "the second website is resumed"
check "the website that was suspended meanwhile answers 200 once resumed" wait_code "$PAUSED" /page.html 200
# One log line per vhost with a problem, as the installer's config test does.
report="$("$LSWS/bin/openlitespeed" -t 2>&1 | grep -E '\[(ERROR|WARN)' | grep -i sifruno)"
printf '%s' "$report" | sed 's/^/  openlitespeed -t: /'
check "OpenLiteSpeed's config test has nothing against Sifruno's part" test -z "$report"
check "OpenLiteSpeed's logs of the website are readable through the broker's checks (owner $worker_user or root)" bash -c "stat -c %U $LSWS/logs/sifruno/u${live_id:0:31}/access.log | grep -qxE '$worker_user|root'"

echo
echo "## 4. A second start changes nothing"
before="$(stat -c %z "/home/$LIVE" "/home/$LIVE/public_html" "/home/$PAUSED" | paste -sd ' ')"
start_broker "$worker_user"
check "no folder was touched" test "$(stat -c %z "/home/$LIVE" "/home/$LIVE/public_html" "/home/$PAUSED" | paste -sd ' ')" = "$before"
check "the website still answers 200" wait_code "$LIVE" /page.html 200

echo
echo "## 5. A config without workerUser, as servers installed before 1.9.6 keep"
cp -p "$CONF" "$CONF.web-user-proof"
sed -i -E 's/^(workerUser[[:space:]])/#\1/' "$CONF"
systemctl restart lsws
check "the installer gives the broker user, $server_user" test "$(installer_user)" = "$server_user"
start_broker "$server_user"
check "the website answers 200" wait_code "$LIVE" /page.html 200
check "and names $server_user alone" test "$(acl_users "/home/$LIVE/public_html")" = "user:$server_uid:r-x"
cp -p "$CONF.web-user-proof" "$CONF"
rm -f "$CONF.web-user-proof"
restorecon "$CONF"
systemctl restart lsws
start_broker "$worker_user"
check "with the config as it was, the website answers 200 again" wait_code "$LIVE" /page.html 200

echo
echo "## 6. Clean up"
drive delete --id "$live_id" --revision "$(listed_revision "$LIVE")" --reason 'Proof done' >/dev/null || fail "the first website is deleted"
drive delete --id "$paused_id" --revision "$(listed_revision "$PAUSED")" --reason 'Proof done' >/dev/null || fail "the second website is deleted"
check "both homes are gone" bash -c "[ ! -e /home/$LIVE ] && [ ! -e /home/$PAUSED ]"
check "the cache stores of both are gone" bash -c "[ ! -e /var/lib/sifruno-lscache/sifruno-u${live_id:0:31} ] && [ ! -e /var/lib/sifruno-lscache/sifruno-u${paused_id:0:31} ]"

echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; exit 1; fi
