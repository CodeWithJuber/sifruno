#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh device-change copies it in).
# Proves that the managed accounts stay managed when the kernel numbers the
# server's disks otherwise, as it may at a restart. The proof brings two disks
# of its own, images on loop devices: one for /home and one for the broker's
# folder. They come back on other loop devices, so every home, public_html and
# ownership marker keeps its inode and has another device number. An older
# broker, when one is given, refuses every account from then on. The one built
# from this source knows them, ends the older one's conflicts at its start,
# and creates, suspends and deletes again. A marker and a home that really are
# others are still refused. The server's own homes disk lies under the
# proof's, untouched, and its own broker is stopped until the end.
# Prints PASS/FAIL per check; the exit status is the number of FAILs.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

BIN=/opt/sifruno-proof
OLD="$BIN/hostbroker-old" # there only when an older broker was given
SOCKET=/run/sifruno-broker/control.sock
UNIT=sifruno-broker-proof
WORK=/root/sifruno-device-change
DISK=/var/lib/sifruno-device-change
STATE="$DISK/state"
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
A_USER="dca${RUNID}"
B_USER="dcb${RUNID}"
C_USER="dcc${RUNID}"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
account() {
  drive list | python3 -c "import json,sys; a=[x for x in json.load(sys.stdin) if x['username']=='$1']; print(json.dumps(a[0]) if a else '')"
}
field() { python3 -c "import json,sys; print(json.load(sys.stdin)$1)"; }
state_of() { account "$1" | field "['state']" 2>/dev/null; }
is_state() { test "$(state_of "$1")" = "$2"; }
# same_as USER JSON: the account is what it was, state and revision too.
same_as() { test "$(account "$1")" = "$2"; }
gone_from_list() { test -z "$(account "$1")"; }
start_broker() { # BINARY
  systemctl stop "$UNIT" 2>/dev/null
  systemctl reset-failed "$UNIT" 2>/dev/null
  systemd-run --quiet --unit "$UNIT" --collect \
    "$1" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user lswrkr
  for _ in $(seq 1 90); do [ -S "$SOCKET" ] && drive list >/dev/null 2>&1 && return 0; sleep 1; done
  return 1
}
journal_time() {
  sleep 1
  date '+%Y-%m-%d %H:%M:%S'
}
recovery_lines() { journalctl -u "$UNIT" --since "$1" -o cat --no-pager | grep 'sifruno broker: recovery:'; }
logged() { grep -qF -- "$2" <<<"$(recovery_lines "$1")"; }
wait_until() {
  local limit="$1"
  shift
  for _ in $(seq 1 "$limit"); do "$@" && return 0; sleep 1; done
  "$@"
}
trash_empty() { [ ! -d /home/.sifruno-trash ] || [ -z "$(ls -A /home/.sifruno-trash)" ]; }
site_answers() { test "$(curl -s -m 10 -H "Host: $A_USER.proof.test" http://127.0.0.1/)" = "$1"; }
numbers() { stat -c '%n: device %d, inode %i' "/home/$A_USER" "/home/$A_USER/public_html" "$STATE/owners/$a_id"; }
devices() { stat -c '%d' "/home/$A_USER" "$STATE/owners/$a_id" | paste -sd ' '; }
inodes() { stat -c '%i' "/home/$A_USER" "/home/$A_USER/public_html" "$STATE/owners/$a_id" | paste -sd ' '; }
# away and back stop what uses the disks, as a restart of the server does.
away() {
  systemctl stop "$UNIT" lsws 2>/dev/null
  pkill -9 -u "$A_USER" 2>/dev/null
  sleep 1
  # The websites' namespaces, which a restart ends too, hold the disk.
  findmnt -rno TARGET -t nsfs | grep '^/var/lsns/' | xargs -r -n1 umount
  umount "$DISK" && umount /home && losetup -D
}
# back [IMAGE...]: other images take the first loop devices, as other disks
# may take the first letters.
back() {
  local other
  for other in "$@"; do losetup --find "$other" || return 1; done
  mount -o uquota,gquota "$(losetup --find --show "$WORK/homes.img")" /home &&
    mount "$(losetup --find --show "$WORK/state.img")" "$DISK" &&
    systemctl start lsws
}

if [ -n "$(losetup -a)" ] || [ -e "$WORK" ] || [ -e "$DISK" ]; then
  echo "a loop device is in use, or an earlier run left $WORK or $DISK: nothing done"
  exit 1
fi
systemctl stop "$UNIT" 2>/dev/null

install -d -m 0700 "$WORK"
truncate -s 1G "$WORK/homes.img"
truncate -s 64M "$WORK/state.img" "$WORK/other1.img" "$WORK/other2.img"
mkfs.xfs -q "$WORK/homes.img"
mkfs.ext4 -q "$WORK/state.img"
install -d -m 0755 "$DISK"
back || { echo "the proof's disks were not mounted"; exit 1; }
chmod 0755 /home && restorecon /home "$DISK"
install -d -m 0700 "$STATE"

echo "# Another device number at a restart: the accounts stay managed"
echo "# $(date -u +%FT%TZ)  $(cat /etc/almalinux-release)  kernel $(uname -r)  SELinux $(getenforce)"
echo "# accounts A $A_USER, B $B_USER, C $C_USER"

echo
echo "## 1. Two accounts, one with a live website"
check "the broker starts" start_broker "$BIN/hostbroker"
a="$(drive create --username "$A_USER" --domain "$A_USER.proof.test" --reason 'Device change proof')" || fail "A is created"
b="$(drive create --username "$B_USER" --domain "$B_USER.proof.test" --reason 'Device change proof')" || fail "B is created"
a_id="$(printf '%s' "$a" | field "['id']")"
b_id="$(printf '%s' "$b" | field "['id']")"
drive web --id "$a_id" --php 8.3 --quota-mib 200 --revision "$(printf '%s' "$a" | field "['revision']")" --reason 'Go live' >/dev/null || fail "A's website goes live"
printf '<?php echo "A is here";' >"/home/$A_USER/public_html/index.php"
chown "$A_USER:$A_USER" "/home/$A_USER/public_html/index.php"
check "A's website answers" wait_until 20 site_answers "A is here"
a="$(account "$A_USER")"
b="$(account "$B_USER")"
numbers | sed 's/^/  /'
devices_before="$(devices)"
inodes_before="$(inodes)"

echo
echo "## 2. The disks come back with other device numbers"
away || { fail "the disks are let go"; exit "$fails"; }
back "$WORK/other1.img" "$WORK/other2.img" || { fail "the disks are back"; exit "$fails"; }
numbers | sed 's/^/  /'
check "the homes disk and the broker's disk both have another number" bash -c "read -r h m <<<'$(devices)'; read -r oh om <<<'$devices_before'; test \$h != \$oh && test \$m != \$om"
check "every inode is what it was" test "$(inodes)" = "$inodes_before"

if [ -x "$OLD" ]; then
  echo
  echo "## 3. The older broker takes every account for another one"
  check "the older broker starts" start_broker "$OLD"
  echo "  A is $(state_of "$A_USER"), B is $(state_of "$B_USER")"
  check "A and B are recovery_required" bash -c "test '$(state_of "$A_USER") $(state_of "$B_USER")' = 'recovery_required recovery_required'"
  answer="$(drive create --username "$C_USER" --domain "$C_USER.proof.test" --reason 'Refused' 2>&1 >/dev/null)"
  echo "  a new account: $answer"
  check "a new account is refused (recovery)" grep -q recovery <<<"$answer"
  check "the older broker starts again" start_broker "$OLD"
  check "and they still are" is_state "$A_USER" recovery_required
else
  echo
  echo "## 3. No older broker was given: skipped"
fi

echo
echo "## 4. This broker knows them"
t="$(journal_time)"
check "the broker starts" start_broker "$BIN/hostbroker"
check "A is what it was, revision $(printf '%s' "$a" | field "['revision']")" same_as "$A_USER" "$a"
check "B is what it was, revision $(printf '%s' "$b" | field "['revision']")" same_as "$B_USER" "$b"
check "nothing was logged about a recovery" bash -c "test -z '$(recovery_lines "$t")'"
if [ -x "$OLD" ]; then
  recovered="$(journalctl -u "$UNIT" --since "$t" -o cat --no-pager | grep 'sifruno broker: recovered: operation=conflict')"
  sed 's/^/  /' <<<"$recovered"
  check "the log says that it is over for A" grep -q "user=$A_USER: " <<<"$recovered"
  check "and for B" grep -q "user=$B_USER: " <<<"$recovered"
fi
check "A's website answers" wait_until 20 site_answers "A is here"
c="$(drive create --username "$C_USER" --domain "$C_USER.proof.test" --reason 'Made after the change')" || fail "C is created"
check "a new account is made" is_state "$C_USER" active
drive state --id "$a_id" --state suspended --revision "$(printf '%s' "$a" | field "['revision']")" --reason 'Suspend' >/dev/null
check "A is suspended" is_state "$A_USER" suspended
drive state --id "$a_id" --state active --revision "$(account "$A_USER" | field "['revision']")" --reason 'Resume' >/dev/null
check "A is active again" is_state "$A_USER" active
check "A's website answers again" wait_until 20 site_answers "A is here"
drive delete --id "$b_id" --revision "$(printf '%s' "$b" | field "['revision']")" --reason 'Delete' >/dev/null
check "B is deleted: gone from the list, its home and its user too" bash -c "test -z '$(account "$B_USER")' && test ! -e /home/$B_USER && ! getent passwd $B_USER"
a="$(account "$A_USER")"

echo
echo "## 5. What really is another marker or home is still refused"
mv "$STATE/owners/$a_id" "$STATE/owners/kept" && cp -a "$STATE/owners/kept" "$STATE/owners/$a_id"
t="$(journal_time)"
check "the broker starts" start_broker "$BIN/hostbroker"
check "A with a copy of its marker is recovery_required" is_state "$A_USER" recovery_required
check "the broker starts again" start_broker "$BIN/hostbroker"
check "and it still is" is_state "$A_USER" recovery_required
recovery_lines "$t" | sed 's/^/    /'
check "the log says which account" logged "$t" "operation=conflict account=$a_id user=$A_USER step=\"check again at start / marker\""
answer="$(drive state --id "$(printf '%s' "$c" | field "['id']")" --state suspended --revision "$(printf '%s' "$c" | field "['revision']")" --reason 'Refused' 2>&1 >/dev/null)"
check "a change of another account is refused meanwhile (recovery)" grep -q recovery <<<"$answer"
mv -f "$STATE/owners/kept" "$STATE/owners/$a_id"
check "the broker starts" start_broker "$BIN/hostbroker"
check "with its own marker back, A is what it was" same_as "$A_USER" "$a"
# Kept inside C's home: the broker refuses a folder in /home that is no
# account's.
mv "/home/$A_USER" "/home/$C_USER/kept" && cp -a "/home/$C_USER/kept" "/home/$A_USER"
check "A with a copy of its home is recovery_required" is_state "$A_USER" recovery_required
rm -rf -- "/home/${A_USER:?}" && mv "/home/$C_USER/kept" "/home/$A_USER"
check "the broker starts" start_broker "$BIN/hostbroker"
check "with its own home back, A is what it was" same_as "$A_USER" "$a"

echo
echo "## 6. The disks come back with their first numbers"
away || { fail "the disks are let go"; exit "$fails"; }
back || { fail "the disks are back"; exit "$fails"; }
check "the device numbers are the first ones" test "$(devices)" = "$devices_before"
check "the broker starts" start_broker "$BIN/hostbroker"
check "A is what it was" same_as "$A_USER" "$a"
check "C, made in between, is active" is_state "$C_USER" active
check "A's website answers" wait_until 20 site_answers "A is here"

echo
echo "## 7. The root-only Go tests of the same native code"
tests='RecoverCreateAdoptsUseraddHome AbandonCreate DeleteFinishesAfterUserdel FinishDelete WebAccessFollowsNoLink AdoptPublicHTMLFollowsNoLink'
"$BIN/hostaccounts.test" -test.run "RootOnly(${tests// /|})" -test.v >"$WORK/root-tests.log" 2>&1
grep -E -- '^(--- |ok|FAIL|PASS)|_test\.go:' "$WORK/root-tests.log" | sed 's/^/  /'
for test in $tests; do
  check "TestRootOnly$test passed" grep -q -- "--- PASS: TestRootOnly$test " "$WORK/root-tests.log"
done
check "no root-only test failed" bash -c "! grep -q -- '--- FAIL' $WORK/root-tests.log"

echo
echo "## 8. Clean up"
for user in "$A_USER" "$C_USER"; do
  acct="$(account "$user")"
  [ -n "$acct" ] || continue
  drive delete --id "$(printf '%s' "$acct" | field "['id']")" --revision "$(printf '%s' "$acct" | field "['revision']")" --reason 'Device change proof done' >/dev/null || fail "delete $user"
done
check "no account of this run is left" bash -c "! getent passwd $A_USER && ! getent passwd $B_USER && ! getent passwd $C_USER"
check "the trash empties" wait_until 120 trash_empty
away || fail "the proof's disks are let go"
rmdir "$DISK" && rm -rf -- "$WORK"
systemctl start lsws
# The web server's configuration is the own websites' again too.
STATE=/var/lib/sifruno-broker
if [ -d "$STATE" ]; then check "the server's own broker runs again" start_broker "$BIN/hostbroker"; fi
check "the web server runs" systemctl is-active lsws

echo
if [ "$fails" -eq 0 ]; then echo "RESULT: all checks passed"; else echo "RESULT: $fails check(s) failed"; fi
exit "$fails"
