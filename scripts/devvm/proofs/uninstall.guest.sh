#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh uninstall copies it in, with a
# release of this checkout beside it). Proves taking the panel off with the
# real programs, units, web server and database: sifruno-uninstall changes
# nothing until --yes, refuses while work runs, then removes the panel; the
# website answers without it, and the same installer takes the account up
# again. Prints PASS/FAIL per check, and what it read.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
NEW="$BIN/release/sifruno-linux-amd64"
INSTALLED=/usr/local/lib/sifruno
UNINSTALL="$INSTALLED/bin/sifruno-uninstall"
SOCKET=/run/sifruno-broker/control.sock
MAILFILE=/var/lib/sifruno-mailfile
MOVES=/var/lib/sifruno-broker/migrate
EXPORTS=/var/lib/sifruno-broker/export
RESTORES=/var/lib/sifruno-restore
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
STARTED="$(date '+%m/%d/%Y %H:%M:%S')"
SITE_USER="una${RUNID}"
DOMAIN="$SITE_USER.proof.test"
DATABASE="uninstall_proof_$RUNID"
WINDOW="SifrunoPMA_000000000000000${RUNID}"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
answers() { curl -q --noproxy '*' --max-time 10 -fsS -o /dev/null http://127.0.0.1:8080/; }
running() { systemctl is-active --quiet sifruno && systemctl is-active --quiet sifruno-broker && answers; }
serves() { grep -q "php 42 as $SITE_USER" <<<"$(curl -q --noproxy '*' --max-time 20 -s -H "Host: $DOMAIN" http://127.0.0.1/)"; }
account() { drive list | python3 -c "import json,sys; print(*next((a['id'], a['revision']) for a in json.load(sys.stdin) if a['username'] == '$SITE_USER'))"; }
rows() { mysql --protocol=socket -uroot -N -B -e "SELECT note FROM $DATABASE.kept"; }
window() { mysql --protocol=socket -uroot -N -B -e "SELECT COUNT(*) FROM mysql.user WHERE User='$WINDOW'"; }
# What the command says stays: names, owners, modes and sizes of the panel's
# and the helper's records, and the text of the settings.
records() {
  find /etc/sifruno /var/lib/sifpanel /var/lib/sifruno-broker -type f ! -name '*.lock' -printf '%p %u:%g %m\n' | sort
  sha256sum /etc/sifruno/install-options /etc/ssh/sshd_config.d/40-sifruno.conf /etc/my.cnf.d/sifruno.cnf /etc/nsswitch.conf
}
wait_for() { # wait_for SECONDS COMMAND...
  local n
  for ((n = $1; n > 0; n--)); do "${@:2}" 2>/dev/null && return 0; sleep 1; done
  return 1
}
installer() {
  bash "$NEW/install.sh" --no-firewall >"$BIN/uninstall-install.log" 2>&1 || { tail -20 "$BIN/uninstall-install.log"; return 1; }
}
refused() { # refused WHAT TEXT: --yes fails with TEXT, and the panel still runs
  local out status
  out="$("$UNINSTALL" --yes 2>&1)"
  status=$?
  sed 's/^/  /' <<<"$out" | tail -3
  check "refused: $1" test "$status" -ne 0
  check "it names it" grep -q -- "$2" <<<"$out"
  check "both services run and the panel answers" running
}

holds() { # holds FOLDER WHAT TEXT: refused while FOLDER has something in it
  local had
  had="$(test -d "$1" && echo yes)"
  install -d -m 0700 "$1/proof$RUNID"
  refused "$2" "$3"
  rmdir "$1/proof$RUNID"
  [ -n "$had" ] || rmdir "$1"
}

exec 2>&1
echo "# Taking the panel off, and putting it back"
echo "# $(date -u +%FT%TZ)  $(cat /etc/redhat-release)  kernel $(uname -r)  SELinux $(getenforce)"

echo
echo "## 1. This release, with a website and a database"
systemctl stop sifruno-broker-proof 2>/dev/null
installer || exit 1
"$INSTALLED/bin/sifruno" --version | sed 's/^/  /'
wait_for 60 running || exit 1
wait_for 60 drive list >/dev/null || exit 1
drive create --username "$SITE_USER" --domain "$DOMAIN" >/dev/null || exit 1
read -r id rev < <(account)
drive web --id "$id" --revision "$rev" --php 8.3 --quota-mib 200 --reason 'Go live' >/dev/null || exit 1
# shellcheck disable=SC2016 # PHP's own variables
printf '<?php echo "php ", 6 * 7, " as ", posix_getpwuid(posix_geteuid())["name"], "\\n";' >"/home/$SITE_USER/public_html/index.php"
chown "$SITE_USER:" "/home/$SITE_USER/public_html/index.php"
check "the website answers" wait_for 60 serves
mysql --protocol=socket -uroot -e "CREATE DATABASE $DATABASE; CREATE TABLE $DATABASE.kept (note TEXT); INSERT INTO $DATABASE.kept VALUES ('still here'); CREATE USER '$WINDOW'@'localhost' IDENTIFIED BY '$(head -c 24 /dev/urandom | base64)';"
before="$(records)"

echo
echo "## 2. Without --yes it only says what would happen"
"$UNINSTALL" | sed 's/^/  /'
check "both services run and the panel answers" running
check "no record changed" test "$(records)" = "$before"
check "a user who is not root is refused" bash -c '! runuser -u sifpanel -- "$0" 2>/dev/null' "$UNINSTALL"

echo
echo "## 3. Refused while work runs"
systemd-run --quiet --unit=sifruno-mailcopy-proof.service /usr/bin/sleep 300
refused "the copy of a mailbox's mail (its unit's name, with a stand-in)" sifruno-mailcopy-proof
systemctl stop sifruno-mailcopy-proof.service
sleep 300 &
echo $! >"/sys/fs/cgroup$(systemctl show -p ControlGroup --value sifruno-broker)/cgroup.procs"
refused "a program the panel helper runs (a stand-in in its group)" 'a backup, a restore'
kill %1
wait 2>/dev/null
holds "$RESTORES" "a restore between two of its programs (its folder, with a stand-in)" 'a restore or a copy'
holds "$MOVES" "a move that waits for a person" 'Finish or stop each move'
holds "$EXPORTS" "a copy of a website waits to be downloaded" 'waits to be downloaded'
holds "$MAILFILE" "an uploaded backup file is still there" Disconnect

echo
echo "## 4. Cut off halfway, then installed again"
"$UNINSTALL" --yes >"$BIN/uninstall-cut.log" 2>&1 &
cut_run=$!
for ((n = 1200; n > 0; n--)); do [ -e /etc/systemd/system/sifruno.service ] || break; sleep 0.05; done
kill -TERM "$cut_run"
wait "$cut_run"
check "it did not end well" test $? -ne 0
tail -1 "$BIN/uninstall-cut.log" | sed 's/^/  /'
check "it says that it stopped before the end" grep -q 'stopped before the end' "$BIN/uninstall-cut.log"
check "the first unit is gone and the second is there" bash -c '! test -e /etc/systemd/system/sifruno.service && test -e /etc/systemd/system/sifruno-broker.service'
check "the website answers" serves
check "the installer takes the server from there" installer
check "both services run and the panel answers" wait_for 60 running
wait_for 60 drive list >/dev/null
check "the account is known" account

echo
echo "## 5. With --yes"
"$UNINSTALL" --yes | sed 's/^/  /'
check "it ends well" test "${PIPESTATUS[0]}" -eq 0
check "neither service is left" bash -c '! systemctl cat sifruno.service && ! systemctl cat sifruno-broker.service'
check "the programs and the panel's pages are gone" bash -c '! test -e "$0/bin" && ! test -e "$0/ui"' "$INSTALLED"
check "nothing answers on the panel's port" bash -c '! curl -q --noproxy "*" --max-time 5 -s -o /dev/null http://127.0.0.1:8080/'
check "no process of the panel or its helper is left" bash -c '! pgrep -x sifruno && ! pgrep -x hostbroker'
check "the open phpMyAdmin window's database user is gone" test "$(window)" = 0
check "the website answers without the panel" serves
systemctl restart lsws
check "and after the web server's restart" wait_for 60 serves
check "the database has its row" test "$(rows)" = "still here"
missing="$(comm -23 <(cut -d' ' -f1 <<<"$before" | sort) <(records | cut -d' ' -f1 | sort))"
[ -z "$missing" ] || printf '%s\n' "$missing" | head -5 | sed 's/^/  /'
check "every file of the records is there, and the settings read the same" test -z "$missing"
check "the SSH settings are valid" sshd -t

echo
echo "## 6. Installed again"
check "the installer ends well" installer
grep -iE 'already has state|started|enabled' "$BIN/uninstall-install.log" | sed 's/^/  /' | head -8
check "both services run and the panel answers" wait_for 60 running
wait_for 60 drive list >/dev/null
check "the account is known" account
check "the website answers" serves
read -r id rev < <(account)
check "the panel helper works on the account" drive plan --id "$id" --revision "$rev" --plan "proof-$RUNID"
check "the programs have the label bin_t" bash -c '! ls -Z "$0"/bin | grep -v :bin_t:' "$INSTALLED"

echo
echo "## 7. Tidying up"
# shellcheck disable=SC2086 # a date and a time
denials="$(ausearch --input-logs -m AVC,USER_AVC -ts $STARTED 2>/dev/null </dev/null | grep 'denied' | grep -E 'sifruno|hostbroker' || true)"
[ -z "$denials" ] || printf '%s\n' "$denials" | head -5 | sed 's/^/  /'
check "no denial for Sifruno's programs during this proof" test -z "$denials"
read -r id rev < <(account)
drive delete --id "$id" --revision "$rev" --reason 'Remove a proof account' >/dev/null
check "account $SITE_USER is deleted" bash -c '! id "$0"' "$SITE_USER"
mysql --protocol=socket -uroot -e "DROP DATABASE $DATABASE"
# The other proofs start their own broker on this socket.
systemctl stop sifruno sifruno-broker

echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; fi
[ "$fails" -eq 0 ]
