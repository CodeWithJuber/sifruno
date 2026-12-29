#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh whm-token copies it in).
# Proves the life of a WHM API token between panelctl, which an operator runs
# as root, and the running panel, which is the user sifpanel: a token made
# works at once, a revoked one ends at the next request and stays ended after
# a restart, the list stays the panel's file, and while the panel cannot read
# it no token is accepted, the panel itself works and its log says what to do.
# The panel is the proof's own, on free ports and a state folder of its own.
# Prints PASS/FAIL per check; the exit status is the number of FAILs.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

SOCKET=/run/sifruno-broker/control.sock
UNIT=sifruno-broker-proof
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }

dir="${1:?usage: whm-token.guest.sh DIR}"
cd "$dir" || exit 1
port="$(free_port)"
https_port="$(free_port)"
list=state/whmapi-tokens.json

ctl() { ./panelctl --state "$dir/state" whm-token "$@"; }
# made NAME [COMMAND...]: makes a token as root, or through COMMAND, and keeps
# it in the file NAME.header, never on the screen or in a command's arguments.
made() {
  local name="$1"
  shift
  (umask 077; "$@" ./panelctl --state "$dir/state" whm-token create --user root --name "$name" |
    sed -n 's/^token=/Authorization: whm root:/p' >"$name.header")
  test -s "$name.header"
}
# answer HEADER-FILE: the status and the result of a WHM API request.
answer() {
  curl -s -m 20 -w '\n%{http_code}' -H @"$1.header" "http://127.0.0.1:$port/json-api/version?api.version=1" |
    python3 -c 'import json,sys
*body, status = sys.stdin.read().split("\n")
try: result = json.loads("".join(body))["metadata"]["result"]
except Exception: result = "-"
print(status, result)'
}
works() { test "$(answer "$1")" = "200 1"; }
refused() { local got; got="$(answer "$1")"; echo "  $1: HTTP ${got% *}" >&2; [[ "$got" == 40[13]* ]]; }
owner() { stat -c '%U:%G %a' "$list"; }
panel_answers() { curl -s -o /dev/null -m 5 "http://127.0.0.1:$port/"; }
start_panel() {
  runuser -u sifpanel -- sh -c "nohup ./sifruno --listen 127.0.0.1:$port --sites-listen '' --state ./state --ui ./dist \
    --accounts-socket $SOCKET --https-listen 127.0.0.1:$https_port --panel-host 127.0.0.1 >> panel.log 2>&1 & echo \$! > panel.pid"
  for _ in $(seq 1 90); do panel_answers && return 0; sleep 1; done
  return 1
}
stop_panel() {
  [ -s panel.pid ] && kill "$(cat panel.pid)" 2>/dev/null
  for _ in $(seq 1 30); do panel_answers || return 0; sleep 1; done
}
trap stop_panel EXIT
complaints() { grep -c 'the WHM API accepts no token' panel.log; }

chown -R sifpanel:sifpanel "$dir" && chmod 0755 sifruno panelctl
restorecon -R "$dir" 2>/dev/null

echo "# A WHM API token, made and revoked by root while the panel runs"
echo "# $(date -u +%FT%TZ)  $(cat /etc/almalinux-release)  SELinux $(getenforce)"

echo
echo "## 1. Made and revoked as root"
systemctl is-active "$UNIT" >/dev/null || echo "  (the account broker does not run: its part of the API is not asked)"
check "the panel starts as sifpanel" start_panel
check "the panel's own user makes a token" made zero runuser -u sifpanel --
check "it works at once" works zero
check "root revokes it" ctl revoke --name zero
check "it is refused at once" refused zero
check "root makes a token" made one
check "it works at once" works one
echo "  the list is $(owner)"
check "the list is the panel's, readable by nobody else" test "$(owner)" = "sifpanel:sifpanel 600"
check "root makes a second one" made two
check "and it works" works two
check "root revokes the first" ctl revoke --name one
check "the first is refused at once" refused one
check "the second still works" works two
stop_panel
check "the panel starts again" start_panel
check "the revoked ones are still refused" refused zero
check "both of them" refused one
check "the second still works" works two
check "nothing was logged about the list" test "$(complaints)" -eq 0

echo
echo "## 2. A list that root owns, as earlier releases left it"
chown root:root "$list" && install -m 0600 /dev/null "$list.lock"
check "no token is accepted" refused two
check "nor at the next request" refused two
grep 'the WHM API accepts no token' panel.log | sed 's/^/    /'
check "the log says why and what to do, once" test "$(complaints)" -eq 1
stop_panel
check "the panel starts all the same" start_panel
check "no token is accepted" refused two
check "root lists the tokens" ctl list
check "the list is the panel's again" test "$(owner)" = "sifpanel:sifpanel 600"
check "the token works again, without a restart" works two
check "root revokes it" ctl revoke --name two
check "it is refused at once" refused two

echo
echo "## 3. A damaged list"
check "root makes a token" made three
check "it works" works three
runuser -u sifpanel -- cp "$list" "$list.good"
printf '{"tokens":' >"$list"
check "no token is accepted" refused three
check "the panel's own page still answers" panel_answers
check "panelctl says that the list is damaged" bash -c "./panelctl --state '$dir/state' whm-token list 2>&1 | grep -q 'whmapi-tokens.json'"
runuser -u sifpanel -- mv "$list.good" "$list"
check "with the list back the token works" works three

stop_panel
echo
if [ "$fails" -eq 0 ]; then echo "RESULT: all checks passed"; else echo "RESULT: $fails check(s) failed"; fi
exit "$fails"
