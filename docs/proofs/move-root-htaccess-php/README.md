# A move judges the root `.htaccess`'s PHP lines as Apache read them

A move from another Linux server used to carry the root `.htaccess`'s `php_value` and `php_flag` lines every time. PR #99 and PR #100 began judging a folder's `.htaccess` PHP lines by what the old server's Apache did with them: whether it read the file (`AllowOverride`), whether it let the file hold PHP lines (`Options`), whether mod_php ran the website's PHP, and whether an `<IfModule>` held. The root file was left out. So a move could carry a root line that did nothing on the old server, and the copy would apply it.

The root file's lines now go through the same judgement as a folder's (`sitesource.HtaccessRootPHP`, sharing `htaccessPHP` with `HtaccessFolderPHP`). The settings the move carries are rebuilt from the lines Apache applied, the later line winning (`htaccess.RootPHPSettings`):

- **mod_php applied the line** (Apache read the file, `Options` was allowed, the line was at the top or inside an `<IfModule>` for the loaded PHP module): it carries, as before.
- **The line did nothing**: under PHP-FPM, inside an `<IfModule>` for another PHP version's module, with `AllowOverride None`, or skipped with `Nonfatal=Override`. Nothing carries, and the plan says why, naming the file and line.
- **Apache answered the website with an error** (`Options` not allowed, or no PHP module and so "Invalid command 'php_value'"): a warning.
- **Sifruno cannot tell** (a PHP handler it does not know, or a PHP `<IfModule>` while Apache's module list was not read): the lines carry as read, as root lines always have, with one note per file. Folder lines are not carried in these cases, because they were never carried before #99; root lines were.

An OpenLiteSpeed website keeps its own per-setting notes, and a move from cPanel never calls this code, so both are unchanged.

Branch `claude/move-root-htaccess-php`, on `claude/move-htaccess-allowoverride` (#100):

| Commit | What |
| --- | --- |
| `4ff929d` | the change, its tests and `docs/migration-design.md`. Its message says "Needs human review: migration path", because it changes what a move carries and what its plan says. It touches no broker, sign-in, permission, credential or cutover code. |
| `d359a44` | merge of the unit |
| `cc21bf7` | merge of #100's latest head (its test race fix) |

## What was run

The run was on 2026-12-12, as root, in a throwaway Ubuntu 24.04 container, with Go 1.27.1. This is not the dev VM, and no Sifruno was installed. [run.sh](run.sh) starts four private Apache 2.4.58 configurations on 127.0.0.1, one after the other, each with its own `ServerRoot`, pid file, runtime folder and logs, and one private `php8.3-fpm` 8.3.6:

- **modphp:** prefork with `libapache2-mod-php8.3` 8.3.6, Debian's handler, the stock `AllowOverride None` for `/` and the web root, and one virtual host per case;
- **unset:** prefork with mod_php, and no `AllowOverride` line anywhere;
- **fpmmodphp:** mod_php loaded, but the virtual host hands PHP to PHP-FPM;
- **fpmonly:** the event MPM, no PHP module, and the virtual hosts hand PHP to PHP-FPM.

curl fetched a page in each website that prints the PHP handler and `ini_get`, and kept the status and body of each 500. Then the move's own code ran on the same files (`serverPHPSettings` on what `sitesource` and the scan read), through the test [zz_u01_rootproof_test.go.txt](zz_u01_rootproof_test.go.txt), laid over `internal/hostaccounts` with `go test -overlay`.

Every Apache and PHP-FPM was stopped by the pid in its own pid file. No `apache2` or `php-fpm` process was left, and the run folder was removed by its literal path. No system service was touched, and OpenLiteSpeed was not started.

To rerun: copy `zz_u01_rootproof_test.go.txt` to `<evidence>/zz_u01_rootproof_test.go`, then run `bash run.sh <repo> <evidence>`. The pages live in a new `/tmp/u01rh-proof.*` folder, because Apache's workers run as `nobody`; the last line names it, so remove it afterwards.

[transcript.txt](transcript.txt) is root's rerun on the merged branch (`cc21bf7`), with trailing spaces stripped. The unit's own run on its working tree gave the same counts, on files with the same checksums as `4ff929d`.

| Website (what held for it) | What Apache answered | The move's plan for the root `.htaccess` |
| --- | --- | --- |
| `all.test` (mod_php, `AllowOverride All`) | 200, apache2handler, `max_input_vars` 3001 | carries 3001 |
| `both.test` (3001, then 3002 inside `<IfModule mod_php7.c>`) | 200, 3001 | carries 3001; note: line 3 did nothing |
| `mod7.test` (the line inside `<IfModule mod_php7.c>`) | 200, 1000 | note: did nothing; nothing carried |
| `none.test` (`AllowOverride None` at the document root) | 200, 1000 | note: never read |
| `fileinfo.test` (`FileInfo` only) | 500 "php_value not allowed here" | warning: 500 |
| `unset.test` (no `AllowOverride` line anywhere) | 500 "php_value not allowed here" | warning: 500 |
| `nonfatal.test` (`Nonfatal=Override`) | 200, 1000 | note: Apache skipped the line |
| `lock.test` (the virtual host's `php_admin_value`) | 200, 3007, `max_execution_time` 17 | carries 3007; the lock is noted |
| `fpm.test` (mod_php loaded, PHP-FPM handler) | 200, fpm-fcgi, 1000 | note: PHP-FPM reads no `.htaccess` |
| `fpm7.test` (PHP-FPM, the line inside `<IfModule mod_php7.c>`) | 200, fpm-fcgi, 1000 | note: PHP-FPM |
| `fpmonly.test` (PHP-FPM, no PHP module) | 500 "Invalid command 'php_value'" | warning: 500 |
| `ifdef.test` (Apache's reading cannot be told) | 200, 1000 | carries 3008 as read, with the "not known" note |

| Case | Checks |
| --- | --- |
| modphp | 28 passed, 0 failed |
| unset | 2 passed, 0 failed |
| fpmmodphp | 4 passed, 0 failed |
| fpmonly | 6 passed, 0 failed |

`ifdef.test` is not counted as a pass. The plan carries 3008 where the live website ran on 1000: that is the documented choice when Sifruno cannot tell, and the note says to check it.

## The tests

[mutations.txt](mutations.txt): each of 17 rules was broken in turn, its tests run, and the file put back from a saved copy. All 17 were caught: the root lines kept apart from the folders', their reset when the conversion is not Native, `convertPHP`'s returned line, the later line winning, the root file-note wording, the unknown-handler choice, PHP-FPM detection, the root wording of both error warnings, the `<IfModule>` choice, the `Nonfatal` refusal, the handler-unknown note, the never-read place, the `RootPHPSettings` call, the OpenLiteSpeed skip, and the root notes under mod_php and under PHP-FPM. Two earlier tries were not valid (one did not compile, one matched nothing) and are not counted.

Before the change, with `3361e2e`'s implementation files laid over the new tests, the tests failed: `htaccess` and `sitesource` did not build (the new names do not exist yet), and `hostaccounts` failed the five updated tests and both new end-to-end tests.

## Not run

- AlmaLinux 9 or RHEL's httpd. The live run used Ubuntu 24.04's packages.
- A website moved end to end through the broker.
- The `hostaccounts` end-to-end tests do not cover the `<IfModule>` choice; its mutation was caught by the `sitesource` unit tests alone.
- A root `.htaccess` that holds only PHP lines and that Apache never read now gets the PHP note instead of the unread-file warning. The PHP note names the same cause.
