#!/usr/bin/env bash
# Fresh-install test for the Phase 1 gate "one command installs on a new
# AlmaLinux server". It destroys the dev VM, creates a new one, provisions
# it with the installer starting the services, smoke-tests the result, runs
# the installer a second time to show it changes nothing, and saves the
# transcript. Exit status is zero only when every step and check passed.
#
# The VM is left with both Sifruno units running. The proofs start their own
# broker on the same socket, so turn the units off before a proof:
#   scripts/devvm/vm.sh ssh 'systemctl disable --now sifruno sifruno-broker'
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"
OUT="${SIFRUNO_PROOF_OUT:-$REPO/artifacts/devvm}"
RELEASE="${SIFRUNO_RELEASE:-}"

if { [ $# -ne 1 ] && { [ $# -ne 2 ] || [ "$2" != --services ]; }; } || { [ "$1" != --destroy-vm ] && [ "$1" != --existing-host ]; }; then
  cat >&2 <<'USAGE'
usage: fresh-install-test.sh --destroy-vm | --existing-host [--services]
  --destroy-vm deletes the dev VM's disks (vm.sh destroy) and builds a new
  VM, so the flag is required. --existing-host installs on the host the
  ports file names (VM_HOST, see vm.sh), which must be a new, throwaway
  AlmaLinux 9 server: it is changed for good. --services installs DNS,
  email with webmail and containers too, under documentation names and
  addresses, and looks at them. Builds the release first with
  scripts/install/build-release.sh; set SIFRUNO_RELEASE to a tarball that
  has its .sha256 beside it to test that one instead.
USAGE
  exit 2
fi

if [ -z "$RELEASE" ]; then
  "$REPO/scripts/install/build-release.sh"
  RELEASE="$REPO/artifacts/release/sifruno-linux-amd64.tar.gz"
fi
if [ ! -f "$RELEASE" ] || [ ! -f "$RELEASE.sha256" ]; then
  echo "fresh-install-test.sh: no release at $RELEASE with its .sha256 beside it" >&2
  exit 1
fi

vm() { "$HERE/vm.sh" "$@"; }
MODE="$1"
# What install.sh gets; no name or address in it is a real one.
options=""
[ "${2:-}" != --services ] || options="--public-ip 203.0.113.10 --dns --dns-ns1 ns1.example.test --dns-ns2 ns2.example.test --email --mail-host mail.example.test --containers"
# new_vm makes the local VM again; an existing host is used as it is.
new_vm() {
  if [ "$MODE" = --existing-host ]; then
    echo "# existing host, as the ports file names it"
    return 0
  fi
  vm destroy && vm create && vm start
}

smoke() {
  vm ssh "OPTIONS='$options' bash -s" <<'GUEST'
set -uo pipefail
fails=0
pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
main_pid() { systemctl show -p MainPID --value "$1"; }

echo
echo "# Smoke test: $(cat /etc/almalinux-release), kernel $(uname -r), SELinux $(getenforce)"
echo "## The two units"
check "sifruno-broker.service is active" systemctl is-active --quiet sifruno-broker.service
check "sifruno.service is active" systemctl is-active --quiet sifruno.service
check "both units start at boot" bash -c 'systemctl is-enabled --quiet sifruno-broker.service && systemctl is-enabled --quiet sifruno.service'
echo "## The panel and the broker"
check "the panel answers on 127.0.0.1:8080" curl -fsS -o /dev/null http://127.0.0.1:8080/
check "the panel runs as sifpanel" test "$(ps -o user= -p "$(main_pid sifruno.service)" | tr -d ' ')" = sifpanel
check "the broker socket exists" test -S /run/sifruno-broker/control.sock
check "the socket is sifpanel's, mode 0600" test "$(stat -c '%U %a' /run/sifruno-broker/control.sock)" = "sifpanel 600"
check "hostbroker --check-host passes" /usr/local/lib/sifruno/bin/hostbroker --check-host
check "SELinux is still enforcing" test "$(getenforce)" = Enforcing
echo "  SELinux labels of the two processes and their programs, for the record:"
ps -o label=,user=,comm= -p "$(main_pid sifruno-broker.service)" -p "$(main_pid sifruno.service)" 2>&1 | sed 's/^/    /'
ls -Z /usr/local/lib/sifruno/bin 2>&1 | sed 's/^/    /'
check "the programs have the SELinux type bin_t" test "$(stat -c %C /usr/local/lib/sifruno/bin/hostbroker | cut -d: -f3)" = bin_t
check "the broker runs as unconfined_service_t, not systemd's init_t" test "$(ps -o label= -p "$(main_pid sifruno-broker.service)" | cut -d: -f3)" = unconfined_service_t
if [ -n "$OPTIONS" ]; then
  echo "## DNS, email, webmail and containers"
  check "PowerDNS and the mail server run and start at boot" bash -c 'systemctl is-active --quiet pdns stalwart && systemctl is-enabled --quiet pdns stalwart'
  check "PowerDNS listens for questions on port 53" bash -c 'ss -Hlnu "sport = :53" | grep -q . && ss -Hlnt "sport = :53" | grep -q .'
  for port in 25 465 587 993; do
    check "the mail server listens on port $port" bash -c 'ss -Hlnt "sport = :$0" | grep -q .' "$port"
  done
  check "webmail's sign-in page opens at the mail server's name, with its certificate" bash -c 'curl -q --noproxy "*" -fsS --max-time 60 --cacert /etc/stalwart/tls/mail.pem --resolve mail.example.test:443:127.0.0.1 https://mail.example.test/ | grep -q rcmlogin'
  check "Podman is there" podman --version
fi
echo "## An account made through the installed panel and broker"
# Every earlier proof ran its own broker; this one asks the installed
# units, the way the wizard does, and removes what it made.
pctl() { /usr/local/lib/sifruno/bin/panelctl --state /var/lib/sifpanel/state "$@"; }
made="$(pctl accounts create --username smokeacct --domain smoke-install.test --reason 'fresh-install smoke test' 2>&1)"
printf '%s\n' "$made" | sed 's/^/  | /'
acct_id="$(sed -n 's/.*"id": *"\([0-9a-f]\{32\}\)".*/\1/p' <<<"$made" | head -n 1)"
acct_rev="$(sed -n 's/.*"revision": *\([0-9]*\).*/\1/p' <<<"$made" | head -n 1)"
check "the installed broker creates an account" test -n "$acct_id"
check "its Linux user exists" id smokeacct
if [ -n "$acct_id" ] && [ -n "$acct_rev" ]; then
  gone="$(pctl accounts delete --id "$acct_id" --revision "$acct_rev" --reason 'fresh-install smoke test' 2>&1)"
  printf '%s\n' "$gone" | sed 's/^/  | /'
fi
check "the installed broker deletes it again" bash -c '! id smokeacct'
echo "## The firewall"
# The installer opens the web ports in firewalld when it runs, and never
# starts it. Installed without --panel-host, so the panel's port stays shut.
firewalld_runs=no
systemctl is-active --quiet firewalld && firewalld_runs=yes
if [ "$firewalld_runs" = yes ]; then
  zone="$(firewall-cmd --get-default-zone)"
  firewall-cmd --zone="$zone" --list-all 2>&1 | sed 's/^/    /'
  for service in http https; do
    check "firewalld admits $service in zone $zone" firewall-cmd --zone="$zone" --query-service="$service"
    check "and keeps it after a reload (--permanent)" firewall-cmd --permanent --zone="$zone" --query-service="$service"
  done
  check "port 8443 stays shut without --panel-host" bash -c '! firewall-cmd --zone="$0" --query-port=8443/tcp && ! firewall-cmd --permanent --zone="$0" --query-port=8443/tcp' "$zone"
else
  echo "  firewalld does not run here"
fi

echo "## A second run of the installer changes nothing"
# shellcheck disable=SC2086 # the options are words
second="$(bash /root/sifruno-release/sifruno-linux-amd64/install.sh $OPTIONS 2>&1)"
second_status=$?
printf '%s\n' "$second" | sed 's/^/  | /'
check "the second run succeeds" test "$second_status" -eq 0
check "it reports that nothing changed" grep -qx 'Changed in this run: nothing' <<<"$second"
if [ "$firewalld_runs" = yes ]; then
  check "it finds http and https open in firewalld and changes nothing there" grep -qE "^firewalld already admits http(, | and )https.* in zone $zone; nothing changed$" <<<"$second"
else
  check "it says firewalld does not run and opens nothing" grep -qx 'firewalld does not run here: no port was opened, and firewalld was not started' <<<"$second"
  check "firewalld is still not running" bash -c '! systemctl is-active --quiet firewalld'
fi
check "both units are still active" bash -c 'systemctl is-active --quiet sifruno-broker.service && systemctl is-active --quiet sifruno.service'

echo
echo "# $fails check(s) failed"
exit "$fails"
GUEST
}

# Chained with &&: a function called on the left of || runs with errexit off,
# so each step must name the next one itself.
run() {
  echo "# Fresh install test $(date -u +%FT%TZ)" &&
    echo "# release sha256 $(cut -d' ' -f1 "$RELEASE.sha256"), source $(cd "$REPO" && git rev-parse --short HEAD 2>/dev/null || echo unknown)" &&
    new_vm &&
    vm put "$RELEASE" /root/sifruno-linux-amd64.tar.gz &&
    vm put "$RELEASE.sha256" /root/sifruno-linux-amd64.tar.gz.sha256 &&
    vm put "$HERE/provision.sh" /root/provision.sh &&
    vm ssh "SIFRUNO_INSTALL_START=1 bash /root/provision.sh $options" </dev/null &&
    smoke
}

mkdir -p "$OUT"
transcript="$OUT/fresh-install${options:+-services}-$(date -u +%Y%m%dT%H%M%SZ).txt"
status=0
run 2>&1 | tee "$transcript" || status=$?
echo "Transcript: $transcript"
if [ "$status" -eq 0 ]; then
  echo "The VM is left with both units running. Before a proof: scripts/devvm/vm.sh ssh 'systemctl disable --now sifruno sifruno-broker'"
fi
exit "$status"
