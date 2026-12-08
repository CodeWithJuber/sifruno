#!/usr/bin/env bash
# Proof of a database typed in for a website that is not WordPress, on a
# real MariaDB: run as root from the repository's root, with MariaDB
# running on its socket. It makes two databases and two users for the
# proof, with passwords made here and never printed, runs the broker's plan
# (typeddb_test.go.txt) and removes what it made.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../../.." && pwd)
pw=$(head -c 18 /dev/urandom | base64 | tr -d '/+=')
other=$(head -c 18 /dev/urandom | base64 | tr -d '/+=')
sql() { /usr/bin/mariadb --batch --skip-column-names "$@"; }
cleanup() {
  sql -e "DROP DATABASE IF EXISTS shopdb; DROP DATABASE IF EXISTS otherdb; DROP USER IF EXISTS 'shop'@'localhost'; DROP USER IF EXISTS 'other'@'localhost';" || true
  rm -f "$repo/internal/hostaccounts/proof_typeddb_test.go"
}
trap cleanup EXIT
echo "# $(date -u +%Y-%m-%dT%H:%M:%SZ), $(/usr/bin/mariadb --version | sed 's/,.*//'), $(. /etc/os-release && echo "$PRETTY_NAME")"
cleanup
# The passwords go to MariaDB on standard input, not on a command line.
printf "CREATE DATABASE shopdb; CREATE USER 'shop'@'localhost' IDENTIFIED BY '%s'; GRANT ALL ON shopdb.* TO 'shop'@'localhost';\nCREATE DATABASE otherdb; CREATE USER 'other'@'localhost' IDENTIFIED BY '%s'; GRANT ALL ON otherdb.* TO 'other'@'localhost';\n" "$pw" "$other" | sql
echo "== MariaDB: shop has ALL on shopdb, other has ALL on otherdb (mysql.db, Host localhost)"
sql -e "SELECT User, Db FROM mysql.db WHERE User IN ('shop','other') ORDER BY User" | sed 's/^/     /'
cp "$here/typeddb_test.go.txt" "$repo/internal/hostaccounts/proof_typeddb_test.go"
cd "$repo"
umask 022
SIFRUNO_PROOF_DB_PASSWORD="$pw" SIFRUNO_PROOF_DB_OTHER="$other" GOTOOLCHAIN=${GOTOOLCHAIN:-go1.27.1} \
  go test ./internal/hostaccounts -run '^TestProofTypedDatabaseOnMariaDB$' -count=1 -v 2>&1 | grep -v -e '^=== RUN' -e '^--- ' -e '^ok ' -e '^PASS$'
echo "== cleanup"
cleanup
sql -e "SELECT COUNT(*) FROM mysql.user WHERE User IN ('shop','other')" | sed 's/^/     proof users left: /'
sql -e "SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME IN ('shopdb','otherdb')" | sed 's/^/     proof databases left: /'
