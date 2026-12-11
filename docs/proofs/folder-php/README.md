# Per-folder PHP settings on a move (batch folder-php)

A website moved from another Linux server keeps the PHP settings the old
server gave single folders below its document root. The copy writes them as
one OpenLiteSpeed context per folder with its own `phpIniOverride`, and
writes it only while the folder exists.

Each folder below is one unit's live run. The runs used real servers in a
container (Ubuntu 24.04 packages), each private on 127.0.0.1, and each was
stopped afterwards by its PID. Every script restores what it changed, and
none reads OpenLiteSpeed's `cert/`, `htpasswd` or `htgroup` files.

| Folder | What ran | Result |
|---|---|---|
| `ols-render/` | OpenLiteSpeed 1.9.5 + LSPHP 8.3 served olsweb's render of a site with PHP folders. Checked: each folder's values, inheritance into the folders below it, the locks, and a protected folder that keeps its own rules. | 15 passed, 0 failed |
| `broker-check/` | The broker's check that writes a folder's settings only while the folder is there, and the configuration test's one excused line, on the same OpenLiteSpeed. Covers a checked folder, an unchecked one, a race, the next run and the way back. | 25 passed, 0 failed |
| `modphp-folders/` | Apache 2.4.58 with mod_php 8.3.6, using `<Directory>` sections and a folder's `.htaccess`, compared name by name with what the reader carries. | 72 passed, 3 noted (the plan names each line where the copy differs), 0 failed |
| `userini-ols-folders/transcript-fpm.txt` | nginx 1.24 + PHP-FPM 8.3.6 with `.user.ini` files at `/`, `/sub/` and `/sub/deep/`, a pool `php_admin_value` and nginx's `PHP_ADMIN_VALUE`. | 71 passed, 0 failed |
| `userini-ols-folders/transcript-ols.txt` | OpenLiteSpeed 1.9.5 + LSPHP 8.3 with CyberPanel-shaped contexts that only set PHP, and `LSPHP_ENABLE_USER_INI=on`. | 46 passed, 0 failed |

`transcript-fpm-first-run.txt` is the first FPM run, which gave 66 passed
and 5 failed. The proof script wrongly counted a setting Sifruno does not
carry (`precision`, which the plan names) as one that did nothing. The
script was corrected; the reader was not changed.

The `zz_*_proof_test.go.txt` files are Go test helpers. Each run copied
one into the worktree and removed it afterwards.

## Not run

- An end-to-end move from a real old server to a Sifruno server, and the
  AlmaLinux 9 dev VM.
- A real CyberPanel or DirectAdmin server: only their configuration shapes,
  taken from the repo's fixtures.
- A `.user.ini` that is a link or too big, on a live server (unit tests
  only).
- `type static` OpenLiteSpeed contexts, live.
- A subfolder `.htaccess`'s PHP lines through the real scan. The scan still
  refuses them; the mod_php proof read the files as the scan would.
