# A move reads Apache's `AllowOverride` before carrying a folder's `.htaccess`

A move used to treat every `.htaccess` as Apache had read it. Apache's `AllowOverride` decides whether it read a folder's `.htaccess` at all, and which lines it let the file hold. `php_value` and `php_flag` need `Options`, because mod_php declares them `OR_OPTIONS`. So a move could carry PHP lines that did nothing on the old server, or carry lines that made the old server answer that folder with an error. PR #99 named this gap.

A move from another Linux server now works out, for each folder that holds a `.htaccess`, the `AllowOverride` and `AllowOverrideList` that held there. It reads them from the main server's and the virtual host's `<Directory>` sections, merged in Apache's order (`internal/sitesource/apacheoverride.go`). Then, for the folder's PHP lines:

- **Options allowed** (`All`, `Options`, `Options=…`, or an `AllowOverrideList` that names the directive): the lines carry as before.
- **`AllowOverride None` and no list:** Apache never read the file. Its PHP lines are not carried, and a note names the file and the line responsible. If the file holds other rules too, the plan warns: Apache ignored them, the copy applies the rules Sifruno carries from the file, so check them before cutover (`sitesource.UnreadHtaccess`).
- **The file was read, but `Options` was not allowed** (for example `FileInfo` alone, or no `AllowOverride` line anywhere, which Apache 2.4 reads as "read the file, allow nothing"): Apache answered the folder with 500 "not allowed here". This is a warning, and nothing from the file carries. With `Nonfatal=Override` Apache skipped the line instead, and that is a note.
- **Not known** (Sifruno did not read the main server's configuration, a `<Directory>` path with `[`, an `<IfDefine>`, or two virtual hosts that disagree): the lines carry as read, as before, with one note per file saying it is not known.

Two of these decisions go against a first guess, and the live run below settles both:

- A `<DirectoryMatch>` or `<Directory ~>` section decides nothing about `.htaccess` files. Apache merges regular-expression sections only after the walk has read every `.htaccess` (`server/request.c`). In the run, such a section's `php_value precision` applied, but its `AllowOverride All` did not.
- A `<Directory>` path with `*` or `?` is matched part by part, as Apache's `apr_fnmatch` with `APR_FNM_PATHNAME` does. So RHEL's `/home/*/public_html` gets a definite answer.

A virtual host with an `AllowOverrideList` is no longer refused. A move from cPanel is unchanged: it does not read cPanel's Apache configuration.

Branch `claude/move-htaccess-allowoverride`, on `claude/move-htaccess-folder-php` (#99) at `cbf2014`:

| Commit | What |
| --- | --- |
| `3a6e14d` | the change, its tests and `docs/migration-design.md`. Its message says "Needs human review: migration path", because it changes what a move carries and what its plan warns about. It touches no broker, sign-in, permission, credential or cutover code. |
| `e8f1d78` | merge of the unit |

## What was run

The run was on 2026-12-12, as root, in a throwaway Ubuntu 24.04 container, with Go 1.27.1. This is not the dev VM, and no Sifruno was installed. [run.sh](run.sh) starts three private Apache 2.4.58 configurations on 127.0.0.1, one after the other. Each has its own `ServerRoot`, pid file, runtime folder and logs:

- **modphp:** prefork with `libapache2-mod-php8.3` 8.3.6. It sets `AllowOverride` and `AllowOverrideList` in the main server's and three virtual hosts' `<Directory>` sections.
- **unset:** prefork with mod_php, and no `AllowOverride` line anywhere.
- **fpmmodphp:** mod_php loaded, but the virtual host hands PHP to a private `php8.3-fpm` 8.3.6.

curl fetched a page in each folder that prints `ini_get`, and kept the status and body of each 500. Then the move's own code ran on the same files: the parse, `htaccess.Scan`, `ConvertSite` and `serverPHPSettings`. It ran through the test [zz_u01_proof_test.go.txt](zz_u01_proof_test.go.txt), laid over `internal/hostaccounts` with `go test -overlay`. The test reads the configurations as `/etc/apache2` and the pages as `/var/www/u01proof`, so the move's path checks see a normal layout.

Every Apache and PHP-FPM was stopped by the pid in its own pid file. The script checks that no `apache2` or `php-fpm` naming its folder is left, and found none. No system service was touched, and OpenLiteSpeed was not started.

To rerun:

1. Copy `zz_u01_proof_test.go.txt` to `<evidence>/zz_u01_proof_test.go`.
2. Run `bash run.sh <repo> <evidence>`.
3. The pages live in a new `/tmp/u01ao-proof.*` folder, because Apache's workers run as `nobody`. The transcript's last line names that folder; remove it then.

[transcript.txt](transcript.txt) is root's rerun on the merged branch (`e8f1d78`). It shows the private paths as `<tmp>`, `<repo>` and `<evidence>`, with trailing spaces stripped. The unit's own run on `30f5aa4` gave the same counts. `30f5aa4` differs from `3a6e14d` only in four doc-comment lines.

| Folder (what held for it) | What Apache answered | What the move's plan does |
| --- | --- | --- |
| `/sub/` (virtual host `All` under the main server's `None`) | 200, `max_input_vars` 3001 | carries it |
| `/none/` (virtual host `None`) | 200, 1000 (the line did nothing) | note: never read |
| `/fileinfo/` (`FileInfo`) | 500 "php_value not allowed here" | warning: 500 |
| `/optidx/` (`Options=Indexes`) | 200, 3004 | carries it |
| `/list/` (`None` plus `AllowOverrideList php_value`) | 200, 3005 | carries it |
| `/list/pf/` (a `php_flag` under that list) | 500 "php_flag not allowed here" | warning: 500 |
| `/deep/off/` (a deeper `None` under `All`) | 200, 3006 from `/deep/` | note: never read; `/deep/` carries |
| `/deep2/sub/` (the main server's deeper `None` over the virtual host's `All`) | 200, 1000 | note: never read |
| `/same/` (main `None`, virtual host `All`, the same folder) | 200, 3010 | carries it |
| `/same2/` (main `All`, virtual host `None`) | 200, 1000 | note: never read |
| `/rx/`, `/rxlit/` (a regular-expression section's `All` over the main server's `None`) | 200, 1000 | note: never read |
| `/nonfatal/` (`FileInfo Nonfatal=Override`) | 200, 1000, AH02295 in the log | note: Apache skipped the line |
| `/wild/`, `/wild/a/` (the main server's `<Directory …/*/wild>` with `All`) | 200, 3022 | carries it |
| `/nonedeny/` (`None`; `Require all denied` and a `php_value`) | 200, 1000 (the deny did nothing either) | note, and a warning that the copy would apply its rules |
| `/bracket/` (a `[b]racket` path) | 200, 3023 | not known: carries it, with a note |
| unset `/sub/` (no `AllowOverride` anywhere) | 500 "php_value not allowed here" | warning: 500 |
| fpm `/fileinfo/` | 500 "php_value not allowed here" | warning: 500 |
| fpm `/all/` | 200, 1000 | note: PHP-FPM reads no `.htaccess` |
| fpm `/none/` | 200, 1000 | note: never read |

| Case | Checks |
| --- | --- |
| modphp | 78 passed, 0 failed |
| unset | 5 passed, 0 failed |
| fpmmodphp | 13 passed, 0 failed |

That is 96 checks passed and none failed.

**Two rows the run shows, not counted as checks:**

- `/ifdef/` (an `<IfDefine U01_NEVER>` with `All`): Apache answered 1000, and the copy would set 3024. The move cannot tell whether the define was set, so it carries the line as read and says it does not know. This is the cost of "carry as read".
- `/rwauth/` (`AuthConfig` with a `RewriteEngine` line): Apache answered 500 "RewriteEngine not allowed here". The move does not yet judge lines other than PHP's by `AllowOverride`. `docs/migration-design.md` names this.

**Mutations:** [mutations.txt](mutations.txt). Each of 21 changes breaks one rule in the code, runs the tests that cover it, and puts the file back. All 21 were caught.

## What was not shown

- AlmaLinux 9 or RHEL's `httpd`. The run used Ubuntu's Apache 2.4.58.
- A real website moved end to end, and the panel showing the notes and warnings.
- A root `.htaccess` that Apache never read: its PHP lines still carry, and only the warning covers it.
- Lines other than PHP's that `AllowOverride` did not allow (the `/rwauth/` row).
- An `AllowOverrideList` name that no loaded module declares, which Apache drops. The move keeps it as written.
- Human review.
