#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh locked-backups copies it in, with
# the lines the panel shows for the storage server).
# Proves backup storage this server can only add to, through the broker's
# own operations. A second account on this VM, reached over SSH, is the
# storage server: its one line for the broker's key starts rclone, which
# only adds. Storage that lets this server delete is refused, and so is a
# folder that is a home or holds one; a website is
# backed up, listed, restored and drilled there; then root, with everything
# this server has, tries to delete the backups, and every file is still
# there. The check says Not locked and Not known when that is so. Prints
# PASS/FAIL per check.
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
STATE=/var/lib/sifruno-broker
LSWS=/usr/local/lsws
RESTIC=/usr/local/lib/sifruno/restic
RESTIC_SHA256=c109579d3a1a4d26094bef5400ac5645fceb1043414c05f51b8fb48272001c72
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
SITE_USER="lk${RUNID}"
DOMAIN="${SITE_USER}.proof.test"
DB="${SITE_USER}_db"
MARK="Sifruno locked backup proof ${RUNID}"
# The same two words as in proof.sh, which made the lines with them.
STORE_USER=siflocked
PARENT=/srv/sifruno-locked-backups
REPO=$PARENT/proof
STORE_HOME="/home/$STORE_USER"
PASSWORD_FILE="$(cat "$BIN/locked-password-file")"
STORE_KEYS="/etc/sifruno/ssh/authorized_keys/$STORE_USER"
SSHD_EXTRA=/etc/ssh/sshd_config.d/41-sifruno-backup-storage.conf
# The storage user is made and removed here. One that is there already, from a
# stopped run or somebody's own, is not touched.
if id "$STORE_USER" >/dev/null 2>&1; then
  echo "The user $STORE_USER is here already. Remove it, its home and $PARENT first."
  exit 1
fi
WORK="$(mktemp -d /root/locked-backups-proof.XXXXXX)"
# What the panel holds lives in its own home, where brokerdrive (as
# sifpanel) can read it.
PANEL="/var/lib/sifpanel/locked-backups-proof-$RUNID"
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
sql() { mysql --protocol=socket -uroot -N -e "$1"; }
secret() { head -c 18 /dev/urandom | base64 | tr -d '/+=' | head -c 20; }
target() {
  drive backup-target --host 127.0.0.1 --port 22 --user "$STORE_USER" --path "$REPO" \
    --known-hosts-file "$PANEL/known_hosts" --password-out "$PANEL/repo-password" --reason 'Locked backup proof' "$@"
}
# The one line for the broker's key: $1 goes before the key.
key_line() {
  printf '%s %s\n' "$1" "$key" > "$STORE_KEYS"
  chown "root:$STORE_USER" "$STORE_KEYS"
  chmod 0640 "$STORE_KEYS"
  restorecon "$STORE_KEYS" 2>/dev/null
}
panel_line() {
  sed "s|PUBLICKEY|$key|" "$BIN/locked-key-line" > "$STORE_KEYS"
  chown "root:$STORE_USER" "$STORE_KEYS"
  chmod 0640 "$STORE_KEYS"
  restorecon "$STORE_KEYS" 2>/dev/null
}
# Every backup file, with its content's sum. Lock files and the check's own
# small file are not backups.
backup_files() { find "$REPO" -type f ! -path '*/locks/*' ! -path '*/sifruno-lock-check/*' -exec sha256sum {} + | sort -k2; }
lock_state() { field '["lock"]["state"] + " " + d["lock"].get("why", "")'; }

# What this proof changes outside its own folders goes away again, also
# after a stop half way.
tidy() {
  rm -f -- "$STORE_KEYS" "$SSHD_EXTRA"
  systemctl reload sshd 2>/dev/null
  rm -rf -- "$PARENT" "$PANEL" "$WORK"
  rm -f -- "$PASSWORD_FILE"
  rmdir /etc/sifruno-backup-storage 2>/dev/null
  # The storage user is this proof's own; the next run makes it again.
  userdel "$STORE_USER" 2>/dev/null && rm -rf -- "$STORE_HOME"
}
trap tidy EXIT

echo "# Backup storage this server can only add to: rclone serve restic --append-only behind the key's own line"
echo "# $(date -u +%FT%TZ)  $(rpm -q openlitespeed mariadb-server openssh-server | paste -sd ' ')"
echo "# site user $SITE_USER, domain $DOMAIN, storage $STORE_USER@127.0.0.1:$REPO"

echo
echo "## 1. The programs: this server needs none but its restic; the storage has rclone and restic from packages"
check "restic is the broker's pin (run proof.sh backups first if not)" test "$(sha256sum "$RESTIC" 2>/dev/null | cut -d' ' -f1)" = "$RESTIC_SHA256"
if [ ! -x /usr/bin/rclone ] || [ ! -x /usr/bin/restic ]; then
  dnf -y -q install epel-release >/dev/null 2>&1
  dnf -y -q install rclone restic >/dev/null 2>&1
fi
check "rclone and restic are at /usr/bin, where the panel's lines look for them" test -x /usr/bin/rclone -a -x /usr/bin/restic
echo "  storage: $(/usr/bin/rclone version 2>/dev/null | head -1), $(/usr/bin/restic version 2>/dev/null)"

echo
echo "## 2. The broker, and a second account as the storage server"
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
ols_user="${ols_user:-nobody}"
systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
systemctl reset-failed sifruno-broker-proof 2>/dev/null
systemd-run --quiet --unit sifruno-broker-proof --collect \
  "$BIN/hostbroker" --state "$STATE" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "$ols_user"
for _ in $(seq 1 60); do [ -S "$SOCKET" ] && break; sleep 1; done
check "the broker started" test -S "$SOCKET"
install -d -o sifpanel -g sifpanel -m 0700 "$PANEL"
key="$(drive backup-status | field '["public_key"]')"
check "the broker has its own key" bash -c "[[ '$key' == ssh-ed25519\ * ]]"
rm -rf -- "$PARENT"
sed 's/^/  /' "$BIN/locked-set-up-commands"
bash -e "$BIN/locked-set-up-commands"
check "the panel's commands made the folder, for the storage user alone" test "$(stat -c '%U %a' "$REPO")" = "$STORE_USER 700"
as_store() { runuser -u "$STORE_USER" -- "$@"; }
check "the storage user's home is root's and not in the folder" test "$(getent passwd "$STORE_USER" | cut -d: -f6) $(stat -c '%U %a' "$STORE_HOME")" = "$STORE_HOME root 750"
check "the storage user can write in the folder" as_store sh -c "touch $REPO/try && rm $REPO/try"
for place in "$STORE_HOME" "$STORE_HOME/.ssh" "$PARENT"; do
  check "the storage user cannot write in $place" as_store sh -c "! touch $place/try"
done
ssh-keyscan -t ed25519 -p 22 127.0.0.1 2>/dev/null > "$PANEL/known_hosts"
chown sifpanel:sifpanel "$PANEL/known_hosts"

echo
echo "## 3. Storage where this server can delete is refused, and the storage set before stays"
before="$(drive backup-status | field '.get("target")')"
# refused NAME WHY [FLAG...]: a later flag takes the place of target's own.
refused() {
  if target --append-only "${@:3}" >/dev/null 2>"$WORK/refused.err"; then fail "$1"; else
    sed 's/^/  broker answered: /' "$WORK/refused.err"
    check "$1" grep -q "backup not_locked step failed: $2" "$WORK/refused.err"
  fi
}
rm -f -- "$SSHD_EXTRA"; systemctl reload sshd
key_line restrict
refused "a key that opens SFTP is refused" sftp
# The exception from the installer's SSH policy, as the guide has it: this
# one user's key line decides what runs.
printf 'Match User %s\n    ForceCommand none\n' "$STORE_USER" > "$SSHD_EXTRA"
chmod 0600 "$SSHD_EXTRA"
check "sshd takes the guide's exception for the storage user" sshd -t
systemctl reload sshd; sleep 1
refused "a key that runs any command is refused" '\(sftp\|command\)'
key_line "restrict,command=\"/usr/bin/rclone serve restic --stdio $REPO\""
refused "a key whose rclone may delete is refused" deleted
# A folder this server may only add to must hold the backups alone. The name
# shows some homes; the sign-in files show others.
for folder in "$STORE_HOME" /home "/srv/$STORE_USER" /var/lib /srv /etc/backups; do
  refused "the folder $folder is refused by its name" folder --path "$folder"
done
refused "root as the storage user is refused" root --user root
add_only_line() { key_line "restrict,command=\"/usr/bin/rclone serve restic --stdio --append-only $1\""; }
install -d -o "$STORE_USER" "$PARENT/one" "$PARENT/people/$STORE_USER"
install -o "$STORE_USER" /dev/null "$PARENT/one/.bash_profile"
install -o "$STORE_USER" /dev/null "$PARENT/people/$STORE_USER/.profile"
for folder in "$PARENT/one" "$PARENT/people"; do
  add_only_line "$folder"
  refused "$folder, where sign-in files are, is refused" home --path "$folder"
done
check "nothing was written in either" test "$(find "$PARENT/one" "$PARENT/people" -type f | wc -l)" = 2
rm -rf -- "$PARENT/one" "$PARENT/people"
check "the storage set before is still the one in use" test "$(drive backup-status | field '.get("target")')" = "$before"

echo
echo "## 4. With the panel's line the storage is saved, and is Locked"
panel_line
echo "  $(sed 's/ssh-ed25519 .*/ssh-ed25519 .../' "$STORE_KEYS")"
saved="$(target --append-only 2>"$WORK/target.err")" || { sed 's/^/  broker answered: /' "$WORK/target.err"; fail "the broker opens the storage"; }
check "the storage is saved as one this server can only add to" test "$(printf '%s' "$saved" | field '["status"]["target"]["append_only"]')" = True
state="$(printf '%s' "$saved" | field '["status"]["lock"]["state"]')"
check "the check at set-up says locked ($state)" test "$state" = locked

echo
echo "## 5. Backup, list, restore and the restore drill work there"
created="$(drive create --username "$SITE_USER" --domain "$DOMAIN" --reason 'Locked backup proof')" || fail "broker creates the account"
id="$(printf '%s' "$created" | field '["id"]')"
rev="$(printf '%s' "$created" | field '["revision"]')"
live="$(drive web --id "$id" --revision "$rev" --php 8.3 --quota-mib 400 --reason 'Go live')" || fail "the site goes live"
rev="$(printf '%s' "$live" | field '["account"]["revision"]')"
INDEX="/home/$SITE_USER/public_html/index.php"
printf '<?php echo "%s";\n' "$MARK" > "$INDEX"
chown "$SITE_USER:$SITE_USER" "$INDEX"
# Enough to read for the slow check in part 8 to be stopped in.
head -c 300000 /dev/urandom > "/home/$SITE_USER/public_html/random.bin"
chown "$SITE_USER:$SITE_USER" "/home/$SITE_USER/public_html/random.bin"
secret > "$PANEL/db-password"
chown sifpanel:sifpanel "$PANEL/db-password"
chmod 0600 "$PANEL/db-password"
"$BIN/dbdrive" --registry "$WORK/dbmap.json" --owner "$SITE_USER" --name "$DB" --password-file "$PANEL/db-password" | sed 's/^/  /'
sql "CREATE TABLE \`$DB\`.proof (word VARCHAR(80)); INSERT INTO \`$DB\`.proof VALUES ('$MARK')"
backup="$(drive backup --id "$id" --db "$DB" --reason 'Locked backup proof' 2>"$WORK/backup.err")" || { sed 's/^/  broker answered: /' "$WORK/backup.err"; fail "the broker backs the website up"; }
snap="$(printf '%s' "$backup" | field '["id"]' 2>/dev/null)"
check "the website's backup is on the storage" test -n "$snap" -a -f "$REPO/snapshots/$snap"
check "the website's list shows it" grep -q "$snap" <(drive backups --id "$id")
rm -f -- "$INDEX"
sql "DROP TABLE \`$DB\`.proof"
drive restore --id "$id" --revision "$rev" --snapshot "$snap" --files --db "$DB" --reason 'Restore from locked storage' >/dev/null 2>"$WORK/restore.err" ||
  { sed 's/^/  broker answered: /' "$WORK/restore.err"; fail "the broker restores the website"; }
check "the deleted file is back" grep -qF "$MARK" "$INDEX"
check "the dropped table is back" test "$(sql "SELECT word FROM \`$DB\`.proof")" = "$MARK"
drill="$(drive drill --id "$id" --reason 'Drill from locked storage' 2>"$WORK/drill.err")" || sed 's/^/  broker answered: /' "$WORK/drill.err"
check "the restore drill passed" test "$(printf '%s' "$drill" | field '["passed"]' 2>/dev/null)" = True

echo
echo "## 6. The broker itself removes nothing there, and says so"
if drive prune --reason 'Clean up' >/dev/null 2>"$WORK/prune.err"; then fail "the broker refuses to clean up"; else
  sed 's/^/  broker answered: /' "$WORK/prune.err"
  check "the broker refuses to clean up" grep -q 'backup locked step failed' "$WORK/prune.err"
fi

echo
echo "## 7. Root on this server, with the broker's key and password, tries to delete the backups"
backup_files > "$WORK/files.before"
echo "  $(wc -l < "$WORK/files.before") backup files before"
ssh_args=(-F /dev/null -o BatchMode=yes -o StrictHostKeyChecking=yes -o "UserKnownHostsFile=$PANEL/known_hosts" -o IdentitiesOnly=yes -i "$STATE/backup/ssh_key" -p 22 -l "$STORE_USER")
as_root_restic() {
  RESTIC_PASSWORD_FILE="$STATE/backup/password" timeout 120 "$RESTIC" --no-cache --repo rclone:x \
    --option "rclone.program=/usr/bin/ssh ${ssh_args[*]} -- 127.0.0.1" --option rclone.args= "$@"
}
check "root can read the backups with them (so the attempts below do reach the storage)" as_root_restic snapshots --no-lock
timeout 60 /usr/bin/ssh "${ssh_args[@]}" -- 127.0.0.1 "rm -rf -- $REPO" </dev/null >"$WORK/rm.out" 2>&1
printf 'rm %s/config\nrm %s/snapshots/%s\n' "$REPO" "$REPO" "$snap" > "$WORK/batch"
timeout 60 sftp -b "$WORK/batch" -F /dev/null -o BatchMode=yes -o StrictHostKeyChecking=yes -o "UserKnownHostsFile=$PANEL/known_hosts" -o IdentitiesOnly=yes -i "$STATE/backup/ssh_key" -P 22 "$STORE_USER@127.0.0.1" >"$WORK/sftp.out" 2>&1
check "SFTP does not open" test "$?" -ne 0
as_root_restic forget "$snap" --prune >"$WORK/forget.out" 2>&1
check "restic forget of the backup fails" test "$?" -ne 0
grep -m1 -i 'forbidden\|403' "$WORK/forget.out" | sed 's/^/  restic: /'
as_root_restic forget --keep-last 1 --group-by '' --prune >/dev/null 2>&1
as_root_restic key remove "$(as_root_restic key list --json 2>/dev/null | python3 -c 'import json,sys; print(json.load(sys.stdin)[0]["id"])' 2>/dev/null)" >/dev/null 2>&1
backup_files > "$WORK/files.after"
# Junk root adds is no loss; a file that is gone or changed is.
lost="$(comm -23 "$WORK/files.before" "$WORK/files.after" | wc -l)"
check "every backup file is still there, unchanged ($lost lost)" test "$lost" -eq 0
check "the backup is still listed" grep -q "$snap" <(drive backups --id "$id")

echo
echo "## 8. A lock left by a killed restic stops no backup"
as_root_restic unlock --remove-all >/dev/null 2>&1
RESTIC_PASSWORD_FILE="$STATE/backup/password" "$RESTIC" --no-cache --limit-download 1 --repo rclone:x \
  --option "rclone.program=/usr/bin/ssh ${ssh_args[*]} -- 127.0.0.1" --option rclone.args= check --read-data >/dev/null 2>&1 &
held=$!
for _ in $(seq 1 60); do [ -n "$(ls -A "$REPO/locks" 2>/dev/null)" ] && break; sleep 0.5; done
kill -9 "$held" 2>/dev/null; wait "$held" 2>/dev/null
check "a killed restic left its lock on the storage" test -n "$(ls -A "$REPO/locks" 2>/dev/null)"
found="$(drive backup-lock-check --reason 'After a killed restic' | lock_state)"
check "the check still says locked ($found)" test "$found" = "locked "
check "and it cleared the dead lock" test -z "$(ls -A "$REPO/locks" 2>/dev/null)"
check "the next backup works" drive backup --id "$id" --db "$DB" --reason 'After a killed restic'

echo
echo "## 9. Not locked and Not known are said as such"
key_line "restrict,command=\"/usr/bin/rclone serve restic --stdio $REPO\""
found="$(drive backup-lock-check --reason 'The line lost --append-only' | lock_state)"
check "without --append-only the check says not locked ($found)" test "$found" = "not_locked deleted"
key_line 'restrict,command="/usr/bin/rclone-is-not-here"'
found="$(drive backup-lock-check --reason 'rclone is gone' | lock_state)"
check "with rclone gone the check says not known, and not locked ($found)" grep -q '^unknown ' <<<"$found"
panel_line
found="$(drive backup-lock-check --reason 'The line is back' | lock_state)"
check "with the panel's line back it says locked ($found)" test "$found" = "locked "
check "the checks made no backup of their own" test "$(drive backups --id "$id" | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))')" = 2

echo
echo "## 10. The clean-up on the storage server, with the panel's lines"
bash "$BIN/locked-password-command"
cat "$STATE/backup/password" > "$PASSWORD_FILE"
check "the password file is root's, and the storage user may read it" test "$(stat -c '%U %G %a' "$PASSWORD_FILE")" = "root $STORE_USER 640"
check "the storage user cannot change it" as_store sh -c "! : >> $PASSWORD_FILE"
sed 's/^/  /' "$BIN/locked-cron"
on_store() { runuser -u "$STORE_USER" -- env -i PATH=/usr/bin:/bin HOME="$STORE_HOME" "RESTIC_REPOSITORY=$REPO" "RESTIC_PASSWORD_FILE=$PASSWORD_FILE" "$@"; }
# Two backups of one small folder, one 100 days old: what a clean-up that
# did not run for weeks leaves.
install -d "$PARENT/old"
echo old > "$PARENT/old/file"
chmod 0644 "$PARENT/old/file"
on_store /usr/bin/restic --no-cache backup --host sifruno --time "$(date -d '100 days ago' '+%F %T')" "$PARENT/old" >/dev/null 2>&1
on_store /usr/bin/restic --no-cache backup --host sifruno "$PARENT/old" >/dev/null 2>&1
status="$(drive backup-lock-check --reason 'Before the clean-up')"
check "the panel's helper counts the old backup as left over" test "$(printf '%s' "$status" | field '["lock"]["stored"]["overdue"]')" = 1
had="$(printf '%s' "$status" | field '["lock"]["stored"]["backups"]')"
# The command of the cron line: what follows the five times and the user.
clean="$(sed -n 3p "$BIN/locked-cron" | cut -d' ' -f7-)"
check "the cron line is for the storage user" test "$(sed -n 3p "$BIN/locked-cron" | cut -d' ' -f6)" = "$STORE_USER"
on_store /bin/sh -c "$clean" >"$WORK/clean.out" 2>&1 || { tail -5 "$WORK/clean.out" | sed 's/^/  restic: /'; fail "the clean-up runs on the storage"; }
status="$(drive backup-lock-check --reason 'After the clean-up')"
now="$(printf '%s' "$status" | field '["lock"]["stored"]["backups"]')"
check "the old backup is gone and no other ($had, then $now)" test "$now" -eq $((had - 1)) -a "$(printf '%s' "$status" | field '["lock"]["stored"]["overdue"]')" = 0
check "the website's backups are still listed" grep -q "$snap" <(drive backups --id "$id")
check "and the storage is still locked for this server" test "$(printf '%s' "$status" | field '["lock"]["state"]')" = locked

echo
echo "## 11. Clean up the proof site"
drive delete --id "$id" --revision "$rev" --reason 'Remove the locked backup proof site' >/dev/null || fail "the broker deletes the account"
check "the Linux user is gone" bash -c "! getent passwd $SITE_USER"
sql "DROP DATABASE IF EXISTS \`$DB\`; DROP USER IF EXISTS '$DB'@'localhost'"
rm -rf -- "$PARENT/old"

echo
if [ "$fails" -eq 0 ]; then echo "RESULT: all checks passed"; else echo "RESULT: $fails check(s) failed"; fi
exit "$fails"
