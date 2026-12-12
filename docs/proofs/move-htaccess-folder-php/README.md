# A folder's `.htaccess` PHP lines on a move

A `php_value` or `php_flag` line in a folder's `.htaccess` used to make the scan refuse the website at that line, so the website could not move to OpenLiteSpeed. The code to carry such lines into the folder's own PHP settings (`htaccess.HtaccessFolderPHPLines`, `FolderPHPSettings`) already existed, but that refusal meant it never ran on a real website. Now:

- The scan keeps such a line for its folder (`Finding.FolderPHP`, `SiteConversion.FolderLines`).
- **A move from another Linux server** judges each line by the PHP the old server ran (`sitesource.HtaccessFolderPHP`):
  - **mod_php:** the line carries, merged with the virtual host's `<Directory>` lines in Apache's order. This holds only when every `<IfModule>` around the line held, by `httpd -M`. A line in another PHP version's module, or in a module that is not loaded, gets a note that it did nothing. A module that cannot be decided gets a note that it is not known. `auto_prepend_file` and `auto_append_file` get a warning.
  - **PHP-FPM:** one note per file: the line did nothing there.
  - **No PHP module and no `lsapi_module`:** a warning that Apache answered the folder with "Invalid command".
  - **OpenLiteSpeed or nginx:** a note that the lines did nothing.
- **A move from cPanel**, over its API or from a backup file, does not read which PHP handler ran the website. So it carries none of these lines, and the plan names each file.
- **Still refused:** a line inside `<Files>`, `<If>`, a negated `<IfModule>` or a LiteSpeed `<IfModule>`, a `php_admin_*` line (Apache refuses it in `.htaccess`), and a line with the wrong number of words.

Branch `claude/move-htaccess-folder-php`, on `claude/move-apache-define-table` (#98) at `35d5696`:

| Commit | What |
| --- | --- |
| `1b2975b` | the change, its tests and `docs/migration-design.md`. Its message says "needs human review: migration path" because it changes what a move carries and what a cPanel move's plan says. It touches no broker, sign-in, permission, credential or cutover code. |
| `8ac1f54` | merge of the unit |

## What was run

2026-12-12, as root, in a throwaway Ubuntu 24.04 container, with Go 1.27.1. This is not the dev VM, and no Sifruno was installed. [run.sh](run.sh) starts three private Apache 2.4.58 configurations on 127.0.0.1:4370–4372, one after the other, each with its own `ServerRoot`, pid file and runtime folder:

- **modphp:** prefork with `libapache2-mod-php8.3` 8.3.6.
- **fpmonly:** event with `proxy_fcgi` to a private `php8.3-fpm` 8.3.6, and no PHP module.
- **fpmmodphp:** mod_php loaded, but the virtual host hands PHP to PHP-FPM.

curl fetched a page in each folder that prints `ini_get` and `get_cfg_var`. Then the move's own code (the parse, `htaccess.Scan`, `ConvertSite` and `serverPHPSettings`) ran on the same files, through the test [zz_u01_proof_test.go.txt](zz_u01_proof_test.go.txt) laid over `internal/hostaccounts` with `go test -overlay`. The test reads the pages as `/var/www/u01proof` and the configurations as `/etc/apache2`, so the move's path checks see a normal layout.

Every Apache and PHP-FPM was stopped by the pid in its own pid file, and `pgrep` found none afterwards. Ports 80, 443, 7080 and 8088 were not used, and OpenLiteSpeed was not started.

To rerun: copy `zz_u01_proof_test.go.txt` to `<evidence>/zz_u01_proof_test.go`, then run `bash run.sh <repo> <evidence>`. The pages live in a new `/tmp/u01-proof.*` folder, because Apache's workers run as `nobody`. The transcript names that folder at the end; remove it then.

[transcript.txt](transcript.txt) is root's rerun on the merged branch (`8ac1f54`, clean tree). It shows the private paths as `<tmp>` and `<repo>`, with trailing spaces stripped.

| Case | What Apache and PHP did | What the move does | Checks |
| --- | --- | --- | --- |
| modphp | `top/.htaccess` `php_value memory_limit 64M` and `max_input_vars 2500` applied in `/top/` and `/top/below/` | carries 64M and 2500 for `/top/` | 29 passed, 0 failed |
| | `max_execution_time 90` stayed 45, because the virtual host's `php_admin_value` locks it | notes that the line did nothing | |
| | `<IfModule mod_php.c>` applied (3100) | carries it | |
| | `<IfModule mod_php7.c>` and `<IfModule lsapi_module>` did nothing | notes each | |
| | `auto_prepend_file` ran | warns | |
| | `php_admin_value` in `.htaccess` gave 500 "not allowed here" | refuses the website at that line | |
| fpmonly | `php_value` gave 500 "Invalid command 'php_value'" | warns, carries nothing | 8 passed, 0 failed |
| | the same line inside `<IfModule mod_php.c>` was skipped (200) | notes it | |
| fpmmodphp | `php_value` was accepted (200), but PHP-FPM printed 128M: the line did nothing | notes it, carries nothing | 11 passed, 0 failed |

That is 48 checks passed and none failed. The unit's own run on `1b2975b` gave the same counts.

**A gap the run shows, not counted as a check:** with `AllowOverride` that lacks `Options`, Apache answered `php_value` with 500 "not allowed here". The move does not read `AllowOverride`, so it carries such a line anyway. `docs/migration-design.md` names this.

**Mutations:** [mutations.txt](mutations.txt). Each of 28 changes breaks one rule in a scratch copy of a file, laid over the package. The first run caught 27. An assertion added to `TestHtaccessFolderPHPUnderModPHP` in the same commit catches the 28th (`holdall-nolist`).

**Checks on the merged branch:**

| Check | Result |
| --- | --- |
| `go vet` | passed |
| `go test` | 62 packages ok; `TestRootOnly*` and `TestNative*` skipped (the 12 tests that fail as root in this container on `main` too) |
| `gofmt` | passed |
| `git diff --check` | passed |
| `forge precommit` | passed |

## What this does not show

- The AlmaLinux 9 dev VM, or RHEL's `httpd` and PHP packages.
- OpenLiteSpeed serving the per-folder contexts the move writes. The copy path is the existing `htaccess.FolderPHP` path, which [folder-php](../folder-php/) proved.
- LiteSpeed or CloudLinux `mod_lsapi`. The move treats `lsapi_module` as reading `php_value`, which is taken from their documentation and was not run.
- suPHP or CGI PHP, which only unit tests cover.
- A real cPanel server or backup file. Reading cPanel's handler (`php_get_handlers`) so cPanel moves can carry these lines is in `docs/migration-design.md` under "Not built yet".
- The panel showing these plan notes.
- These behaviours, which were there before this change and are unchanged:
  - the root `.htaccess` PHP lines carry for an Apache and PHP-FPM site, although they did nothing there (the fpmmodphp run shows this);
  - a root line inside `<IfModule mod_php7.c>` carries on a PHP 8 server.

  Both are new ideas for issues.
