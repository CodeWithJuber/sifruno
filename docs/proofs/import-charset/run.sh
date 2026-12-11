#!/bin/bash
# Proof for the database import's character set, on a throwaway MariaDB.
#
#   bash run.sh <socket> <work-dir>
#
# It loads three small dumps the way the broker's importArgs does (as a
# temporary user from its own option file, LANG=C.UTF-8, --binary-mode
# --batch --one-database), once with the arguments before the fix and once
# with --default-character-set=utf8mb4 added, and prints the bytes stored.
# Nothing here is a secret: the user and password are made up for this run.
set -u
sock=$1; work=$2
root() { mariadb --no-defaults --protocol=socket --socket="$sock" --user=root --batch --skip-column-names --raw "$@"; }
pass=0; fail=0
check() { if [ "$2" = "$3" ]; then echo "PASS  $1  [$2]"; pass=$((pass+1)); else echo "FAIL  $1  [got $2, want $3]"; fail=$((fail+1)); fi; }

root -e "DROP DATABASE IF EXISTS proof_wp; CREATE DATABASE proof_wp CHARACTER SET utf8mb4; DROP USER IF EXISTS 'proof_restore'@'localhost'; CREATE USER 'proof_restore'@'localhost' IDENTIFIED BY 'proof-only-0000'; GRANT ALL ON proof_wp.* TO 'proof_restore'@'localhost';"
cnf="$work/client-proof_wp.cnf"
printf '[client]\nuser=proof_restore\npassword=proof-only-0000\nprotocol=socket\nsocket=%s\n' "$sock" > "$cnf"

table='DROP TABLE IF EXISTS notes;\nCREATE TABLE notes (id int primary key, body text) DEFAULT CHARSET=utf8mb4;\n'
# A: UTF-8 bytes (an e-acute and a 4-byte emoji), no SET NAMES line.
printf "${table}INSERT INTO notes VALUES (1,'caf\xc3\xa9 \xf0\x9f\x98\x80');\n" > "$work/a-no-set-names.sql"
# B: the same bytes after the line mariadb-dump writes.
printf "/*!40101 SET NAMES utf8mb4 */;\n${table}INSERT INTO notes VALUES (1,'caf\xc3\xa9 \xf0\x9f\x98\x80');\n" > "$work/b-set-names-utf8mb4.sql"
# C: latin1 bytes after SET NAMES latin1, as an old server's dump has them.
printf "/*!40101 SET NAMES latin1 */;\n${table}INSERT INTO notes VALUES (1,'caf\xe9');\n" > "$work/c-set-names-latin1.sql"

load() { # load <label> <dump> <extra args...>
  local label=$1 dump=$2; shift 2
  root -e "DROP TABLE IF EXISTS proof_wp.notes;"
  env -i PATH=/usr/bin:/bin LANG=C.UTF-8 mariadb --defaults-file="$cnf" "$@" --binary-mode --batch --one-database proof_wp < "$dump" > "$work/$label.out" 2>&1
  local code=$?
  local stored; stored=$(root -e "SELECT HEX(body) FROM proof_wp.notes WHERE id=1" 2>/dev/null)
  echo "RUN   $label: exit $code, stored bytes ${stored:-none}$( [ -s "$work/$label.out" ] && printf ', client said: %s' "$(head -c 200 "$work/$label.out" | tr '\n' ' ')")"
  last_code=$code; last_stored=${stored:-none}
}

want_utf8="636166C3A920F09F9880"   # "cafe-acute space emoji" in UTF-8
want_latin="636166C3A9"            # "cafe-acute" in UTF-8

echo "## Before: the import's arguments as they were"
load before-a "$work/a-no-set-names.sql";      before_a_code=$last_code; before_a=$last_stored
load before-b "$work/b-set-names-utf8mb4.sql"; check "before: a dump with SET NAMES utf8mb4 keeps its text" "$last_stored" "$want_utf8"
load before-c "$work/c-set-names-latin1.sql";  check "before: a dump with SET NAMES latin1 keeps its text" "$last_stored" "$want_latin"
if [ "$before_a" = "$want_utf8" ]; then echo "NOTE  before: the dump with no SET NAMES line already kept its text here"; else echo "NOTE  before: the dump with no SET NAMES line did not keep its text (exit $before_a_code, stored $before_a)"; fi

echo "## After: --default-character-set=utf8mb4 added"
load after-a "$work/a-no-set-names.sql" --default-character-set=utf8mb4;      check "after: a dump with no SET NAMES line keeps its text" "$last_stored" "$want_utf8"; check "after: that import exits 0" "$last_code" "0"
load after-b "$work/b-set-names-utf8mb4.sql" --default-character-set=utf8mb4; check "after: a dump with SET NAMES utf8mb4 keeps its text" "$last_stored" "$want_utf8"
load after-c "$work/c-set-names-latin1.sql" --default-character-set=utf8mb4;  check "after: a dump with SET NAMES latin1 keeps its text" "$last_stored" "$want_latin"

root -e "DROP DATABASE IF EXISTS proof_wp; DROP USER IF EXISTS 'proof_restore'@'localhost';"
rm -f "$cnf"
echo "$pass PASS, $fail FAIL"
[ "$fail" = 0 ]
