# A database dump is loaded as utf8mb4

What was run: `bash run.sh <socket> <work-dir>` against a throwaway
MariaDB 10.11.14 (Ubuntu 24.04's package) started for this run on a
private socket, with its data in a temporary folder. No panel, broker or
dev VM was involved.

The script loads three small dumps the way the broker loads one
(`importArgs` in `internal/hostaccounts/backup.go`: as a temporary user
from its own option file, with `LANG=C.UTF-8`, `--binary-mode --batch
--one-database`), first with the arguments as they were, then with
`--default-character-set=utf8mb4` added, and prints the bytes MariaDB
stored. `transcript.txt` is its output: 6 PASS, 0 FAIL.

- A dump with no `SET NAMES` line that holds a 4-byte character (an
  emoji). Before: the load stops with `ERROR 1366 (22007) Incorrect
  string value: '\xF0\x9F\x98\x80'` and exit 1, so nothing is stored.
  After: exit 0, and the stored bytes are the dump's
  (`636166C3A920F09F9880`).
- A dump that starts with `SET NAMES utf8mb4`, as every dump Sifruno
  makes does. Before and after: the same bytes stored.
- A dump that starts with `SET NAMES latin1` and holds latin1 bytes, as an
  old server's dump can. Before and after: stored as the same text
  (`636166C3A9`). The dump's own line still decides.

The same load runs when a backup is restored and when a website is moved
here from a cPanel backup file or from another server, so all three get
the change.

Not run: AlmaLinux 9's MariaDB, a restore or a move through the broker
on the dev VM, and a real cPanel backup file. Which real dumps lack the
`SET NAMES` line was not surveyed; `mysqldump --compact` and hand-made
files do.
