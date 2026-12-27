#!/usr/bin/env bash
# Runs inside the dev VM as root (proof.sh lost-server copies it in).
# Rehearses losing the server: an "old server" (a broker with a state folder
# of its own) backs a WordPress site up to an SFTP storage user on this VM,
# with its database's view, trigger, function, procedure and event, and
# copies the server's own settings there. Then that broker, its state and
# the site are gone, and a "new server" (another empty state folder) opens
# the storage with the saved password, restores the site into a new
# website and fetches the copy of the settings. Prints PASS/FAIL per check.
# Both servers are new, so /home has to be empty: a broker takes a new state
# folder only on a server without websites. It stops before it changes
# anything when it is not.
# shellcheck disable=SC2317,SC2012 # the helpers are called through check; ls names are for the reader
set -uo pipefail

BIN=/opt/sifruno-proof
SOCKET=/run/sifruno-broker/control.sock
LSWS=/usr/local/lsws
RUNID="$(date +%s)"
RUNID="${RUNID: -5}"
OLD_STATE="/var/lib/sifruno-lost-old-$RUNID"
NEW_STATE="/var/lib/sifruno-lost-new-$RUNID"
OLD="lso${RUNID}"
NEW="lsn${RUNID}"
DOMAIN="lost-${RUNID}.proof.test"
OLD_DB="${OLD}_wp"
NEW_DB="${NEW}_site"
TITLE="Sifruno lost server proof ${RUNID}"
STORE_USER=sifbackup
STORE_HOME=/srv/sifruno-backup-target
REPO="$STORE_HOME/lost-$RUNID"
# What the panel holds: brokerdrive (as sifpanel) reads it here.
PANEL="/var/lib/sifpanel/lost-server-$RUNID"
PANEL_STATE=/var/lib/sifpanel/state
COPY="$PANEL_STATE/server-copy.tar"
WORK="$(mktemp -d /root/lost-server.XXXXXX)"
FETCHED="/root/old-server-$RUNID"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
refused() { # refused WHAT PATTERN COMMAND...
  local what="$1" pattern="$2" said
  shift 2
  if said="$("$@" 2>&1 >/dev/null)"; then
    fail "$what"
  else
    printf '  answered: %s\n' "$said"
    if grep -qiE "$pattern" <<<"$said"; then pass "$what"; else fail "$what"; fi
  fi
}
drive() { runuser -u sifpanel -- "$BIN/brokerdrive" --socket "$SOCKET" "$@"; }
field() { python3 -c "import json,sys; d=json.load(sys.stdin); print(d$1)"; }
# holds EXPRESSION: true when the expression over the JSON d on stdin is.
holds() { python3 -c "import json,sys; d=json.load(sys.stdin); sys.exit(0 if ($1) else 1)"; }
sql() { mysql --protocol=socket -uroot -N -e "$1"; }
secret() { head -c 18 /dev/urandom | base64 | tr -d '/+=' | head -c 20; }
serves() { # serves TEXT: the website's home page holds it, within 5 minutes
  local _
  for _ in $(seq 1 150); do
    grep -qF "$1" <<<"$(curl -s -H "Host: $DOMAIN" http://127.0.0.1/)" && return 0
    sleep 2
  done
  return 1
}
start_broker() { # start_broker STATE
  systemctl stop sifruno-broker-proof sifruno-broker 2>/dev/null
  systemctl reset-failed sifruno-broker-proof 2>/dev/null
  systemd-run --quiet --unit sifruno-broker-proof --collect \
    "$BIN/hostbroker" --state "$1" --socket "$SOCKET" --homes /home --controller-uid "$(id -u sifpanel)" --web-user "$ols_user"
  local _
  for _ in $(seq 1 120); do [ -S "$SOCKET" ] && drive list >/dev/null 2>&1 && return 0; sleep 1; done
  return 1
}
# The storage server's admin adds the server's key, as the page asks.
allow_key() {
  local key
  key="$(drive backup-status | field '["public_key"]')"
  printf 'restrict %s\n' "$key" > "/etc/sifruno/ssh/authorized_keys/$STORE_USER"
  chown "root:$STORE_USER" "/etc/sifruno/ssh/authorized_keys/$STORE_USER"
  chmod 0640 "/etc/sifruno/ssh/authorized_keys/$STORE_USER"
  restorecon "/etc/sifruno/ssh/authorized_keys/$STORE_USER" 2>/dev/null
}
make_site() { # make_site USER DB; prints the ID and the revision once live
  local a id rev
  a="$(drive create --username "$1" --domain "$DOMAIN" --reason 'Lost server proof')" || return 1
  id="$(printf '%s' "$a" | field '["id"]')"
  rev="$(drive web --id "$id" --revision "$(printf '%s' "$a" | field '["revision"]')" --php 8.3 --quota-mib 400 --reason 'Go live' | field '["account"]["revision"]')" || return 1
  "$BIN/dbdrive" --registry "$WORK/dbmap.json" --owner "$1" --name "$2" --password-file "$PANEL/$2-password" >/dev/null || return 1
  printf '%s %s\n' "$id" "$rev"
}
# definers DB: who each view, trigger, routine and event runs as.
definers() {
  sql "SELECT CONCAT('view ', TABLE_NAME, ' ', DEFINER) FROM information_schema.VIEWS WHERE TABLE_SCHEMA='$1'
    UNION ALL SELECT CONCAT('trigger ', TRIGGER_NAME, ' ', DEFINER) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA='$1'
    UNION ALL SELECT CONCAT(LOWER(ROUTINE_TYPE), ' ', ROUTINE_NAME, ' ', DEFINER) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA='$1'
    UNION ALL SELECT CONCAT('event ', EVENT_NAME, ' ', DEFINER) FROM information_schema.EVENTS WHERE EVENT_SCHEMA='$1' ORDER BY 1"
}
objects_as() { # objects_as USER: the five objects, all running as that user
  printf '%s\n' "event tidy $1@localhost" "function shout $1@localhost" "procedure add_note $1@localhost" "trigger note_log $1@localhost" "view loud_notes $1@localhost"
}
works() { # works DB TEXT: the procedure adds a note, the trigger logs it, the view shows it through the function
  sql "USE \`$1\`; CALL add_note('$2'); SELECT body FROM loud_notes ORDER BY id DESC LIMIT 1; SELECT entry FROM note_entries ORDER BY id DESC LIMIT 1" |
    paste -sd '|' | grep -qxF "${2^^}!|new;; note: $2"
}
one_password() { # one_password USER: it signs in one way only
  test "$(sql "SELECT COUNT(*) FROM mysql.global_priv WHERE User='$1' AND JSON_LENGTH(JSON_EXTRACT(Priv, '\$.auth_or')) > 1")" = 0
}
# The broker empties its trash after a delete has answered.
empty_trash() {
  local _
  for _ in $(seq 1 180); do [ -z "$(ls -A /home/.sifruno-trash 2>/dev/null)" ] && return 0; sleep 2; done
  return 1
}
cleanup() {
  systemctl stop sifruno-broker-proof 2>/dev/null
  # Its state goes, so the next broker here is a new one: it wants /home empty.
  rmdir /home/.sifruno-trash 2>/dev/null
  rm -rf -- "$WORK" "$PANEL" "$REPO" "$FETCHED" "$OLD_STATE" "$NEW_STATE" "$COPY"
}

echo "# Losing the server: backups opened and restored on a new one"
echo "# $(date -u +%FT%TZ)  $(rpm -q openlitespeed mariadb-server | paste -sd ' ')  SELinux $(getenforce)"
echo "# website $DOMAIN, account $OLD on the old server, $NEW on the new one"
ols_user="$(awk '$1=="workerUser"{w=$2} $1=="user"&&!u{u=$2} END{print w?w:u}' "$LSWS/conf/httpd_config.conf")"
ols_user="${ols_user:-nobody}"
# A broker keeps an empty folder for deletes there, which a new server lacks.
rmdir /home/.sifruno-trash 2>/dev/null
if [ -n "$(ls -A /home)" ]; then
  echo "This proof needs a server without websites, and /home holds: $(ls -A /home | paste -sd ' '). Nothing was changed. Delete them with the broker that made them, then run it again." >&2
  exit 2
fi
trap cleanup EXIT
install -d -o sifpanel -g sifpanel -m 0700 "$PANEL"
[ -d "$PANEL_STATE" ] || install -d -o sifpanel -g sifpanel -m 0700 "$PANEL_STATE"
for name in "$OLD_DB" "$NEW_DB" admin wrong; do secret > "$PANEL/$name-password"; done
chown sifpanel: "$PANEL"/*-password
chmod 0600 "$PANEL"/*-password
printf '%s' "$(head -c 32 /dev/urandom | base64 | tr '/+' '_-' | tr -d '=')" > "$PANEL/wrong-password"

echo
echo "## 1. The old server: a website, and its storage"
start_broker "$OLD_STATE" || { fail "the old server's broker starts"; exit 1; }
pass "the old server's broker starts"
if ! id "$STORE_USER" >/dev/null 2>&1; then
  useradd --home-dir "$STORE_HOME" --create-home --shell /sbin/nologin "$STORE_USER"
fi
chmod 0700 "$STORE_HOME"
allow_key
ssh-keyscan -t ed25519 -p 22 127.0.0.1 2>/dev/null > "$PANEL/known_hosts"
chown sifpanel: "$PANEL/known_hosts"
storage=(--host 127.0.0.1 --port 22 --user "$STORE_USER" --path "$REPO" --known-hosts-file "$PANEL/known_hosts")
drive backup-target "${storage[@]}" --password-out "$PANEL/repo-password" --reason 'Backup storage' >/dev/null 2>&1 || fail "the storage is set up"
drive backup-password-saved --reason 'Saved' >/dev/null || fail "the password is confirmed saved"
check "the admin saved the backup password (43 characters)" bash -c "[ \$(tr -d '\n' < $PANEL/repo-password | wc -c) -eq 43 ]"
read -r old_id old_rev < <(make_site "$OLD" "$OLD_DB") || fail "the website is made"
drive wordpress --id "$old_id" --revision "$old_rev" --title "$TITLE" --admin-user proofadmin --admin-email "admin@$DOMAIN" \
  --admin-password-file "$PANEL/admin-password" --db-name "$OLD_DB" --db-user "$OLD_DB" --db-password-file "$PANEL/$OLD_DB-password" >/dev/null 2>"$WORK/install.err" ||
  { sed 's/^/  broker answered: /' "$WORK/install.err"; fail "the broker installs WordPress"; }
check "the website serves its title" serves "$TITLE"
# Made by root, so each one's DEFINER is root@localhost, and with the texts
# mariadb-dump writes wrongly: ";;" and a comment. The view and the trigger
# name their database, which is called something else on the new server.
sed "s/OLDDB/$OLD_DB/g" <<'SQL' | mysql --protocol=socket -uroot "$OLD_DB" || fail "the view, trigger, function, procedure and event are made"
CREATE TABLE notes (id INT AUTO_INCREMENT PRIMARY KEY, body VARCHAR(200)) ENGINE=InnoDB;
CREATE TABLE note_entries (id INT AUTO_INCREMENT PRIMARY KEY, entry VARCHAR(200)) ENGINE=InnoDB;
DELIMITER $$
CREATE FUNCTION shout(t VARCHAR(200)) RETURNS VARCHAR(200) DETERMINISTIC RETURN CONCAT(UPPER(t), '!') $$
CREATE VIEW loud_notes AS SELECT id, OLDDB.shout(body) AS body FROM notes $$
CREATE TRIGGER OLDDB.note_log AFTER INSERT ON OLDDB.notes FOR EACH ROW BEGIN /* it's logged;; here */ INSERT INTO `OLDDB`.note_entries (entry) VALUES (CONCAT('new;; note: ', NEW.body)); END $$
CREATE PROCEDURE add_note(t VARCHAR(200)) BEGIN INSERT INTO notes (body) VALUES (t); END $$
CREATE EVENT tidy ON SCHEDULE EVERY 1 DAY DISABLE DO DELETE FROM note_entries WHERE id < 0 $$
SQL
definers "$OLD_DB" | sed 's/^/  /'
check "they work before the backup" works "$OLD_DB" first

echo
echo "## 2. Backed up and restored on the same server"
backup="$(drive backup --id "$old_id" --db "$OLD_DB" --reason 'Before the loss' 2>"$WORK/backup.err")" || { sed 's/^/  broker answered: /' "$WORK/backup.err"; fail "the backup is made"; }
snapshot="$(printf '%s' "$backup" | field '["id"]')"
echo "  snapshot ${snapshot:0:12}"
sql "USE \`$OLD_DB\`; DROP VIEW loud_notes; DROP TRIGGER note_log; DROP FUNCTION shout; DROP PROCEDURE add_note; DROP EVENT tidy; TRUNCATE notes"
check "all five are gone" test -z "$(definers "$OLD_DB")"
drive restore --id "$old_id" --revision "$old_rev" --snapshot "$snapshot" --db "$OLD_DB" --reason 'Restore the database' >/dev/null 2>"$WORK/restore.err" ||
  { sed 's/^/  broker answered: /' "$WORK/restore.err"; fail "the restore ends well"; }
definers "$OLD_DB" | sed 's/^/  /'
check "all five are back, and run as the website's own database user, not as root" test "$(definers "$OLD_DB")" = "$(objects_as "$OLD_DB")"
check "the row of the backup is back" test "$(sql "SELECT COUNT(*) FROM \`$OLD_DB\`.notes WHERE body='first'")" = 1
check "they work" works "$OLD_DB" second
check "the database user has its one password again" one_password "$OLD_DB"
check "and the website still signs in with it" serves "$TITLE"
check "no temporary restore user is left" test "$(sql "SELECT COUNT(*) FROM mysql.user WHERE User LIKE 'sifruno\\_rst\\_%'")" = 0

echo
echo "## 3. A copy of the server's own settings"
# The panel packs its own state; here a file with a marker stands in for it.
printf 'panel state of %s\n' "$RUNID" > "$PANEL/marker"
chown sifpanel: "$PANEL/marker"
refused "without the panel's packed state there is no copy" 'state step' drive server-copy --reason 'No panel state'
ln -s /etc/shadow "$COPY"
chown -h sifpanel: "$COPY"
refused "a link in its place is not followed" 'state step' drive server-copy --reason 'A link'
rm -f "$COPY"
runuser -u sifpanel -- tar -C "$PANEL" -cf "$COPY" marker
sha_before="$(sha256sum < "$COPY")"
copied="$(drive server-copy --reason 'The nightly copy' 2>"$WORK/copy.err")" || { sed 's/^/  broker answered: /' "$WORK/copy.err"; fail "the copy is made"; }
copy_id="$(printf '%s' "$copied" | field '["id"]')"
echo "  copy ${copy_id:0:12}, $(printf '%s' "$copied" | field '["files"]') files, $(printf '%s' "$copied" | field '["bytes"]') bytes"
check "it is in the storage" test "$(find "$REPO/snapshots" -type f | wc -l)" -ge 2
check "nothing of it is left on the server" test ! -e "$OLD_STATE/backup/server"

echo
echo "## 4. The server is lost"
drive delete --id "$old_id" --revision "$old_rev" --reason 'Lost' >/dev/null || fail "the website goes"
sql "DROP DATABASE IF EXISTS \`$OLD_DB\`; DROP USER IF EXISTS '$OLD_DB'@'localhost'"
empty_trash
systemctl stop sifruno-broker-proof
rm -rf -- "$OLD_STATE" "$COPY"
rmdir /home/.sifruno-trash 2>/dev/null
check "its user, database and state are gone" bash -c "! getent passwd $OLD && [ ! -e $OLD_STATE ] && [ -z \"\$(mysql --protocol=socket -uroot -N -e \"SHOW DATABASES LIKE '$OLD_DB'\")\" ]"

echo
echo "## 5. A new server opens the storage with the saved password"
start_broker "$NEW_STATE" || { fail "the new server's broker starts"; exit 1; }
pass "the new server's broker starts"
allow_key
cp "$PANEL/repo-password" "$PANEL/typed"
chown sifpanel: "$PANEL/typed"
refused "a wrong password does not open it" 'password step' drive backup-open "${storage[@]}" --password-file "$PANEL/wrong-password" --reason 'Wrong password'
check "and nothing is set up" bash -c "runuser -u sifpanel -- $BIN/brokerdrive --socket $SOCKET backup-status | python3 -c 'import json,sys; sys.exit(1 if json.load(sys.stdin)[\"configured\"] else 0)'"
opened="$(drive backup-open "${storage[@]}" --password-file "$PANEL/typed" --reason 'Open the old backups' 2>"$WORK/open.err")" || { sed 's/^/  broker answered: /' "$WORK/open.err"; fail "the saved password opens it"; }
check "the storage is set up, and its password counts as saved" bash -c "printf '%s' '$opened' | python3 -c 'import json,sys; d=json.load(sys.stdin); sys.exit(0 if d[\"configured\"] and d[\"password_saved\"] else 1)'"
check "the answer holds no password" bash -c "! printf '%s' '$opened' | grep -qF -f $PANEL/repo-password"
check "the broker's password file is root's, 0600" test "$(stat -c '%U %a' "$NEW_STATE/backup/password")" = "root 600"
old_sites="$(drive old-websites)"
printf '%s' "$old_sites" | python3 -c 'import json,sys
for s in json.load(sys.stdin): print("  ", s.get("domain", "?"), s["username"], len(s["snapshots"]), "backup(s), databases", s["snapshots"][0]["databases"])'
check "it lists the lost website by its domain" holds "len(d)==1 and d[0]['domain']=='$DOMAIN' and d[0]['username']=='$OLD' and d[0]['snapshots'][0]['databases']==['$OLD_DB']" <<<"$old_sites"

echo
echo "## 6. The website comes back in a new account"
read -r new_id new_rev < <(make_site "$NEW" "$NEW_DB") || fail "the new website is made"
check "it does not serve the old title yet" bash -c "! curl -s -H 'Host: $DOMAIN' http://127.0.0.1/ | grep -qF '$TITLE'"
restored="$(drive restore-old --id "$new_id" --revision "$new_rev" --old-id "$old_id" --snapshot "$snapshot" --db "$OLD_DB=$NEW_DB" --reason 'Bring the website back' 2>"$WORK/old.err")" ||
  { sed 's/^/  broker answered: /' "$WORK/old.err"; fail "the restore ends well"; }
printf '%s\n' "$restored" | sed 's/^/  /'
check "it found the WordPress configuration and pointed it at the new database" holds "d['config']=='wordpress'" <<<"$restored"
check "the website serves its old title" serves "$TITLE"
check "its files belong to the new account" bash -c "[ \"\$(stat -c %U /home/$NEW/public_html/wp-load.php)\" = $NEW ] && [ -z \"\$(find /home/$NEW/public_html ! -user $NEW -print -quit)\" ]"
check "wp-config.php is the account's alone, 0600, and names the new database" bash -c "[ \"\$(stat -c '%U %a' /home/$NEW/public_html/wp-config.php)\" = '$NEW 600' ] && grep -q \"'$NEW_DB'\" /home/$NEW/public_html/wp-config.php && ! grep -q '$OLD_DB' /home/$NEW/public_html/wp-config.php"
definers "$NEW_DB" | sed 's/^/  /'
check "the view, trigger, function, procedure and event run as the new database user" test "$(definers "$NEW_DB")" = "$(objects_as "$NEW_DB")"
check "they work" works "$NEW_DB" third
made="$(sql "SHOW CREATE TRIGGER \`$NEW_DB\`.note_log; SHOW CREATE VIEW \`$NEW_DB\`.loud_notes")"
check "the trigger and the view name the new database, not the old one" bash -c "grep -q '$NEW_DB' <<<\"\$1\" && ! grep -q '$OLD_DB' <<<\"\$1\"" _ "$made"
check "the database user has one password" one_password "$NEW_DB"
refused "a website that is here is not restored into another this way" 'conflict' drive restore-old --id "$new_id" --revision "$new_rev" --old-id "$new_id" --snapshot "$snapshot" --reason 'Not an old one'

echo
echo "## 7. The copy of the old server's settings"
refused "while the broker runs its state is not opened" 'broker is running' "$BIN/hostbroker" --list-server-copies --state "$NEW_STATE"
systemctl stop sifruno-broker-proof
listed="$("$BIN/hostbroker" --list-server-copies --state "$NEW_STATE")"
printf '%s\n' "$listed" | cut -c1-12,65-  | sed 's/^/  /'
check "the copy is listed, as another server's" grep -q "^$copy_id .*another server" <<<"$listed"
"$BIN/hostbroker" --fetch-server-copy "$copy_id" --to "$FETCHED" --state "$NEW_STATE" | sed 's/^/  /'
echo "  $(ls -A "$FETCHED" | paste -sd ' '); broker: $(ls -A "$FETCHED/broker" 2>/dev/null | paste -sd ' ')"
check "the folder is root's alone" test "$(stat -c '%U %a' "$FETCHED")" = "root 700"
check "accounts.json names the lost website, its PHP version and disk quota" holds "len(d)==1 and d[0]['username']=='$OLD' and d[0]['domain']=='$DOMAIN' and d[0]['php_version']=='8.3' and d[0]['quota_mib']==400" < "$FETCHED/accounts.json"
check "the panel's state came back unchanged" test "$(sha256sum < "$FETCHED/panel-state.tar")" = "$sha_before"
check "the broker's records are there" test -s "$FETCHED/broker/hostaccounts.db"
check "no backup password and no private key is in it" bash -c "! grep -rqF -f $PANEL/repo-password $FETCHED && ! grep -rqa 'PRIVATE KEY' $FETCHED"
refused "a folder that exists is not written into" 'does not exist yet' "$BIN/hostbroker" --fetch-server-copy "$copy_id" --to "$FETCHED" --state "$NEW_STATE"

echo
echo "## 8. Clean up"
check "the new broker starts again" start_broker "$NEW_STATE"
drive delete --id "$new_id" --revision "$new_rev" --reason 'Remove the proof site' >/dev/null || fail "the website is deleted"
sql "DROP DATABASE IF EXISTS \`$NEW_DB\`; DROP USER IF EXISTS '$NEW_DB'@'localhost'"
check "the Linux user is gone" bash -c "! getent passwd $NEW"
check "the broker emptied its trash" empty_trash

echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; exit 1; fi
