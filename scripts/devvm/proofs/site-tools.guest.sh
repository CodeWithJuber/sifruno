#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh site-tools copies it in). Proves a
# site's scheduled jobs, logs and usage at the broker: a job the broker
# writes runs as the site's user, in its user slice, under the limits.d
# nproc, within two minutes; a refused job changes nothing; the job list says
# how each job's last run ended, for one that works, one that fails and one
# that is killed, also with the disk limit used up, and a crontab from the
# release before runs on until it is saved again; Run now starts a saved job
# once and ends one that passes its time limit; the access log
# tail shows a request just made; disk use grows after the user writes a
# file; traffic grows after requests; delete takes the crontab and the
# traffic counter away. Prints PASS/FAIL per check.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
SPOOL=/var/spool/cron
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
SITE_USER="cron${RUNID}"
DOMAIN="${SITE_USER}.proof.test"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
revision() { python3 -c "import json,sys; d=json.load(sys.stdin); print(d.get('account', d)['revision'])"; }
field() { python3 -c "import json,sys; print(json.load(sys.stdin)$1)"; }
code() { curl -s -o /dev/null -w '%{http_code}' -H "Host: $DOMAIN" "http://127.0.0.1$1"; }
wait_for() { # wait_for SECONDS COMMAND...
  local limit="$1" _
  shift
  for _ in $(seq 1 "$limit"); do
    if "$@" >/dev/null 2>&1; then return 0; fi
    sleep 1
  done
  return 1
}

echo "# Scheduled jobs, logs and usage at the broker"
echo "# $(date -u +%FT%TZ)  $(rpm -q openlitespeed cronie | paste -sd ' ')  SELinux $(getenforce)"
echo "# site user $SITE_USER, domain $DOMAIN"

echo
echo "## 1. crond and the broker with the web operation"
rpm -q cronie >/dev/null 2>&1 || dnf -y -q install cronie >/dev/null 2>&1
systemctl enable --now crond >/dev/null 2>&1
check "crond is running (the installer installs cronie and starts it)" systemctl is-active --quiet crond
echo "  $SPOOL: $(stat -c '%U:%G %a' "$SPOOL"), SELinux $(stat -c %C "$SPOOL")"
echo "  /etc/pam.d/crond: $(grep -v '^#' /etc/pam.d/crond | grep -v '^$' | paste -sd ';')"
echo "  authselect: $(authselect current 2>/dev/null | head -1)"
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
ols_user="${ols_user:-nobody}"
# Where the broker puts the file the jobs' lines read (cron_runs.go).
CRON_RUN=/usr/local/lib/sifruno/bin/cron-run.sh
install -d -o root -g root -m 0755 /usr/local/lib/sifruno /usr/local/lib/sifruno/bin
systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "$ols_user"
wait_for 60 test -S "$SOCKET"
check "the broker started with --web-user $ols_user" test -S "$SOCKET"
echo "  $CRON_RUN: $(stat -c '%U:%G %a' "$CRON_RUN" 2>&1), SELinux $(stat -c %C "$CRON_RUN" 2>&1)"
check "the file the jobs' lines read is root's and 0644" test "$(stat -c '%U:%G %a' "$CRON_RUN")" = "root:root 644"

echo
echo "## 2. A live site"
created="$(drive create --username "$SITE_USER" --domain "$DOMAIN" --reason 'Site tools proof')" || fail "broker creates the account"
id="$(printf '%s' "$created" | field "['id']")"
uid="$(id -u "$SITE_USER")"
rev="$(printf '%s' "$created" | revision)"
runuser -u "$SITE_USER" -- sh -c "printf '%s\n' '<?php echo \"site tools proof\";' > /home/$SITE_USER/public_html/index.php && head -c 102400 /dev/urandom > /home/$SITE_USER/public_html/blob.bin"
live="$(drive web --id "$id" --revision "$rev" --php 8.3 --quota-mib 200 --reason 'Go live')" || fail "the site goes live"
rev="$(printf '%s' "$live" | revision)"
serves() { grep -q 'site tools proof' <<<"$(curl -s -H "Host: $DOMAIN" http://127.0.0.1/)"; }
check "the site serves" wait_for 300 serves

echo
echo "## 3. A scheduled job runs as the site's user, in its slice"
job='* * * * * id -u > ~/cron-ran.txt; cat /proc/self/cgroup >> ~/cron-ran.txt; ulimit -u >> ~/cron-ran.txt'
set="$(drive set-cron --id "$id" --revision "$rev" --job "$job" --reason 'Proof job')" || fail "the broker writes the job"
rev="$(printf '%s' "$set" | revision)"
echo "  $SPOOL/$SITE_USER: $(stat -c '%U:%G %a links %h' "$SPOOL/$SITE_USER" 2>&1), SELinux $(stat -c %C "$SPOOL/$SITE_USER" 2>&1)"
sed 's/^/    /' "$SPOOL/$SITE_USER"
check "the crontab is root's, 0600, one link" test "$(stat -c '%U:%G %a %h' "$SPOOL/$SITE_USER")" = "root:root 600 1"
job_listed() { drive cron --id "$id" | python3 -c "import json,sys; j=json.load(sys.stdin)['jobs']; sys.exit(0 if len(j) == 1 and j[0]['next_run'] else 1)"; }
check "the job list shows the job with its next run" job_listed
check "the job ran within two minutes" wait_for 130 test -s "/home/$SITE_USER/cron-ran.txt"
echo "  the job wrote: $(paste -sd ' ' "/home/$SITE_USER/cron-ran.txt" 2>&1)"
check "it ran as the site's user (UID $uid)" test "$(head -1 "/home/$SITE_USER/cron-ran.txt")" = "$uid"
check "its file belongs to the site's user" test "$(stat -c %u "/home/$SITE_USER/cron-ran.txt")" = "$uid"
check "it ran in user-$uid.slice" grep -q "user.slice/user-$uid.slice/" "/home/$SITE_USER/cron-ran.txt"
check "its process limit is the limits.d nproc (4096)" test "$(tail -1 "/home/$SITE_USER/cron-ran.txt")" = 4096
echo "  user-$uid.slice TasksMax: $(systemctl show -p TasksMax "user-$uid.slice" 2>&1)"
echo "  crond's log: $(grep -h "($SITE_USER) CMD" /var/log/cron 2>/dev/null | tail -1)"
before="$(sha256sum "$SPOOL/$SITE_USER" | cut -d' ' -f1)"
refuses_percent() { ! drive set-cron --id "$id" --revision "$rev" --job '* * * * * date +%s' --reason 'Refused'; }
check "a job with % is refused" refuses_percent
check "the refusal changed nothing" test "$(sha256sum "$SPOOL/$SITE_USER" | cut -d' ' -f1)" = "$before"

echo
echo "## 3b. The job list says how each last run ended"
# runs PYTHON: an expression over the job list, j[0] the first job.
runs() { drive cron --id "$id" | python3 -c "import json,sys; d=json.load(sys.stdin); j=d['jobs']; sys.exit(0 if ($1) else 1)"; }
ended() { drive cron --id "$id" | field "['jobs'][$1]['last_run']['ended']"; }
set="$(drive set-cron --id "$id" --revision "$rev" \
  --job "* * * * * echo 'it'\\''s fine' > ~/cron-ok.txt # a comment" \
  --job '* * * * * echo "no such table" >&2; exit 3' \
  --job '* * * * * echo before; kill -9 $$' \
  --job '* * * * * pgrep -fc cron-count-me > ~/cron-count.txt; true' --reason 'Jobs that end in different ways')" || fail "the broker writes four jobs"
rev="$(printf '%s' "$set" | revision)"
check "a job that has not run is not known yet" runs "d['recorded'] and len(j) == 4 and 'last_run' not in j[1]"
check "the one that works is listed as worked within two minutes" wait_for 130 runs "j[0].get('last_run', {}).get('result') == 'worked'"
check "its command ran as written" test "$(cat "/home/$SITE_USER/cron-ok.txt")" = "it's fine"
check "the one that fails is listed with its exit code and last lines" wait_for 70 runs "j[1].get('last_run', {}).get('exit_code') == 3 and j[1]['last_run']['output'] == 'no such table'"
check "the one that is killed is listed as 137" wait_for 70 runs "j[2].get('last_run', {}).get('exit_code') == 137 and j[2]['last_run']['output'].startswith('before')"
check "a job that counts itself has run" wait_for 70 test -s "/home/$SITE_USER/cron-count.txt"
check "it finds its command in one process, as under crond alone" test "$(cat "/home/$SITE_USER/cron-count.txt")" = 1
drive cron --id "$id" | python3 -m json.tool | sed 's/^/    /'
echo "  the records: $(find "/home/$SITE_USER/.sifruno-cron" -type f -printf '%f %u %m %s; ' 2>&1)"
# With the disk limit used up, a record that is there is still renewed.
runuser -u "$SITE_USER" -- dd if=/dev/zero of="/home/$SITE_USER/full.bin" bs=64K count=8192 status=none 2>/dev/null
check "the disk limit is used up" bash -c "! runuser -u $SITE_USER -- sh -c 'head -c 1048576 /dev/zero > /home/$SITE_USER/more.bin'"
full_before="$(ended 1)"
renewed() { test "$(ended 1)" != "$full_before"; }
check "a job's record is renewed all the same" wait_for 130 renewed
rm -f "/home/$SITE_USER/full.bin" "/home/$SITE_USER/more.bin"
# The crontab the release before wrote: plain lines. They run, the list says
# that no record is kept, and a save of the same jobs changes that.
printf '%s\n' '# Managed by Sifruno. The panel rewrites this file from its list of scheduled jobs.' 'MAILTO=""' '* * * * * date > ~/cron-plain.txt' >"$SPOOL/.proof-$SITE_USER"
chmod 0600 "$SPOOL/.proof-$SITE_USER"
set="$(drive set-cron --id "$id" --revision "$rev" --job '* * * * * date > ~/cron-plain.txt' --reason 'One plain job')" || fail "the broker writes the plain job"
rev="$(printf '%s' "$set" | revision)"
mv -f "$SPOOL/.proof-$SITE_USER" "$SPOOL/$SITE_USER"
rm -f "/home/$SITE_USER/cron-plain.txt"
check "an earlier crontab is told apart" runs "not d['recorded'] and len(j) == 1"
check "its job runs on" wait_for 130 test -s "/home/$SITE_USER/cron-plain.txt"
set="$(drive set-cron --id "$id" --revision "$rev" --job '* * * * * date > ~/cron-plain.txt' --reason 'The same again')" || fail "the same list is saved again"
rev="$(printf '%s' "$set" | revision)"
check "saving the same jobs keeps their results from then on" wait_for 130 runs "d['recorded'] and j[0].get('last_run', {}).get('result') == 'worked'"
# An uninstall takes the file the lines read; the jobs go on without it.
mv "$CRON_RUN" "$CRON_RUN.away"
rm -f "/home/$SITE_USER/cron-plain.txt"
check "without $CRON_RUN the job still runs" wait_for 130 test -s "/home/$SITE_USER/cron-plain.txt"
check "and no run is listed as the last one" runs "not d['recorded'] and d.get('record_fault') and 'last_run' not in j[0]"
mv "$CRON_RUN.away" "$CRON_RUN"

echo
echo "## 3c. Run now starts a saved job once, as the site's user"
# None of these comes due while the proof runs.
ran='0 0 1 1 * id -u > ~/now-ran.txt; cat /proc/self/cgroup >> ~/now-ran.txt; grep NoNewPrivs /proc/self/status >> ~/now-ran.txt'
fails_job="0 0 1 1 * echo 'no such table'; exit 3"
slow='0 0 1 1 * sleep 25'
hangs='0 0 1 1 * sleep 600'
set="$(drive set-cron --id "$id" --revision "$rev" --job "$ran" --job "$fails_job" --job "$slow" --job "$hangs" --reason 'Jobs for Run now')" || fail "the broker writes the jobs for Run now"
rev="$(printf '%s' "$set" | revision)"
run_now() { drive cron-run --id "$id" --revision "$rev" --job "$1"; }
check "a run is started" run_now "$ran"
check "it works and is marked as started by hand" wait_for 30 runs "j[0].get('last_run', {}).get('result') == 'worked' and j[0]['last_run'].get('by_hand')"
echo "  the job wrote: $(paste -sd ' ' "/home/$SITE_USER/now-ran.txt" 2>&1)"
check "it ran as the site's user (UID $uid)" test "$(head -1 "/home/$SITE_USER/now-ran.txt")" = "$uid"
check "it ran in user-$uid.slice, in its own scope" grep -q "user-$uid.slice/sifruno-cronrun-$uid-" "/home/$SITE_USER/now-ran.txt"
check "it can gain no privileges" grep -q 'NoNewPrivs:[[:space:]]*1' "/home/$SITE_USER/now-ran.txt"
check "a run that fails is started" run_now "$fails_job"
check "it is listed with its exit code and last lines" wait_for 30 runs "j[1].get('last_run', {}).get('exit_code') == 3 and j[1]['last_run']['output'] == 'no such table'"
check "a slow run is started, and the broker answers at once" timeout 10 runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" cron-run --id "$id" --revision "$rev" --job "$slow"
check "it is listed as running" runs "'running_since' in j[2]"
if again="$(run_now "$slow" 2>&1)"; then fail "a job that runs was started again"; else pass "a job that runs is not started again"; fi
echo "  the broker answered: $again"
check "one process of it runs" test "$(pgrep -u "$uid" -cfx 'sleep 25')" = 1
check "it ends and works" wait_for 40 runs "'running_since' not in j[2] and j[2].get('last_run', {}).get('result') == 'worked'"
# The limit of 15 minutes, made short for this proof by a drop-in for these
# units alone.
limit_dir=/run/systemd/system/sifruno-cronrun-.scope.d
mkdir -p "$limit_dir"
printf '[Scope]\nRuntimeMaxSec=10\n' >"$limit_dir/zz-proof.conf"
systemctl daemon-reload
check "a run that hangs is started" run_now "$hangs"
echo "  its scope: $(systemctl show -p RuntimeMaxUSec "sifruno-cronrun-$uid-*.scope" 2>&1 | paste -sd ' ')"
check "the time limit ends it and it is listed as stopped" wait_for 40 runs "'running_since' not in j[3] and j[3].get('last_run', {}).get('result') == 'stopped'"
check "no process of it is left" bash -c "! pgrep -u $uid -fx 'sleep 600'"
rm -rf "$limit_dir"
systemctl daemon-reload

echo
echo "## 4. The access log tail shows a request just made"
probe="/proof-tail-${RUNID}"
echo "  GET $probe answered $(code "$probe")"
tail_has() { grep -q "$probe" <<<"$(drive log --id "$id" --kind access)"; }
check "the tail holds the request" wait_for 60 tail_has
check "the error log tail reads" drive log --id "$id" --kind error

echo
echo "## 5. Disk use grows after the user writes a file"
used() { drive usage --id "$id" | field "['disk_used_kib']"; }
disk_before="$(used)"
runuser -u "$SITE_USER" -- dd if=/dev/zero of="/home/$SITE_USER/fill.bin" bs=1M count=20 conv=fsync status=none
disk_after="$(used)"
echo "  disk used: $disk_before KiB, then $disk_after KiB; limit $(drive usage --id "$id" | field "['disk_limit_kib']") KiB"
check "it grew by at least 20 MiB" test "$((disk_after - disk_before))" -ge 20480
check "the limit is the 200 MiB quota" test "$(drive usage --id "$id" | field "['disk_limit_kib']")" = 204800

echo
echo "## 6. Traffic grows after requests"
traffic() { drive usage --id "$id" | field "['traffic_bytes']"; }
traffic_before="$(traffic)"
for _ in 1 2 3 4 5; do code /blob.bin >/dev/null; done
grown() { test "$(( $(traffic) - traffic_before ))" -ge 512000; }
check "five 100 KiB responses were counted" wait_for 60 grown
echo "  traffic this month: $traffic_before, then $(traffic) bytes ($(drive usage --id "$id" | field "['traffic_month']"))"
counter="$(find "$STATE" -path '*usage*' -name "$id.json" 2>/dev/null | head -1)"
echo "  counter: $counter $(stat -c '%U:%G %a' "$counter" 2>&1)"
check "the counter file is root's and 0600" test "$(stat -c '%U:%G %a' "$counter")" = "root:root 600"

echo
echo "## 7. Delete takes the crontab and the counter"
drive delete --id "$id" --revision "$rev" --reason 'Remove the proof site' >/dev/null || fail "the broker deletes the account"
check "the crontab is gone" test ! -e "$SPOOL/$SITE_USER"
check "the counter is gone" test ! -e "$counter"
check "the Linux user is gone" bash -c "! getent passwd $SITE_USER"

echo
if [ "$fails" -eq 0 ]; then echo "RESULT: all checks passed"; else echo "RESULT: $fails check(s) failed"; fi
exit "$fails"
