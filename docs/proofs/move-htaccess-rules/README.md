# A move warns of `.htaccess` rules the old Apache refused

PR #100 taught a move from another Linux server to read Apache's `AllowOverride` and `AllowOverrideList` for each folder. PR #103 used them for the root `.htaccess`'s PHP lines. Neither judged a file's other rules: a `RewriteRule` under `AllowOverride AuthConfig` made Apache answer the folder with 500, and the move carried the rule without a word. On the copy, OpenLiteSpeed applies it, so the folder that failed on the old server now answers.

A move now judges each `.htaccess` Apache read, line by line (`sitesource.RefusedHtaccess`, called from `serverPHPSettings` after `UnreadHtaccess`):

- **Refused or unknown:** a line `AllowOverride` and `AllowOverrideList` did not let the file hold, or whose module Apache did not load. Apache answered the folder and those below it, or the whole website for the root file, with 500. The plan warns, naming the line and the `AllowOverride` line that held. A refused line that Apache runs as it reads the file (such as `<IfModule`) is named before any other, because Apache meets it first.
- **Skipped:** a line `Nonfatal=Override` (or `Nonfatal=Unknown`, for a line Apache did not know) made Apache skip. It did nothing there, and the plan warns.
- **Silent where it cannot tell:** the main configuration not read, a site not on Apache, virtual hosts that give the folder different lines, a directive not in the table, the module list not read (for that module's lines), a malformed file, a file Apache never read, and any line inside or after a conditional section or a `<RequireAll>`, `<RequireAny>` or `<RequireNone>`.
- A file whose PHP lines already got a warning is not warned of again. At most `maxFolderBrokenFiles` files are named, then one line counts the rest.

What the move carries is unchanged; only the plan's warnings are new.

The table of directives (`internal/sitesource/apacheoverride_directives.go`) is built from httpd 2.4.58's own declarations (`AP_INIT_*` and their `req_override`): core.c and each module the move knows, with a comment naming the source file above each group. `<RequireNotAll>` and `FilterProtocol` are left out.

Branch `claude/move-htaccess-rules`, on `claude/move-root-htaccess-php` (#103):

| Commit | What |
| --- | --- |
| `91c9a55` | the change and its tests. Its message says "Needs human review: migration path", because it changes what a move's plan says. It touches no broker, sign-in, permission, credential or cutover code. |
| `7d742f6` | merge of the unit |

## What was run

The run was on 2026-12-12, as root, in a throwaway Ubuntu 24.04 container, with Go 1.27.1. This is not the dev VM, and no Sifruno was installed. [run.sh](run.sh) starts one private Apache 2.4.58 configuration on 127.0.0.1:4570-4599, with its own `ServerRoot`, pid file, runtime folder and logs, and mod_expires deliberately not loaded. curl fetched each folder and kept the status, the headers that matter and Apache's error log line. Then the move's own code ran on the same files through the test [zz_u01_rules_proof_test.go.txt](zz_u01_rules_proof_test.go.txt), laid over `internal/hostaccounts` with `go test -overlay`.

Apache was stopped by the pid in its own pid file. No `apache2` process was left, and the run folder was removed by its literal path. No system service was touched.

To rerun: copy `zz_u01_rules_proof_test.go.txt` to `<evidence>/zz_u01_rules_proof_test.go`, then run `bash run.sh <repo> <evidence>`. The pages live in a new `/tmp/u01hr-proof.*` folder, because Apache's workers run as `nobody`; the last line names it, so remove it afterwards.

[transcript.txt](transcript.txt) is root's rerun on the merged branch (`7d742f6`), with trailing spaces stripped. The unit's own run on its working tree gave the same counts, on files with the same checksums.

| Case | What Apache answered | The move's plan |
| --- | --- | --- |
| `RewriteRule` under `AuthConfig` | 500 "RewriteRule not allowed here", and 500 one folder below | warning: 500, naming the line |
| the same with `Nonfatal=Override` | 200; the rule was skipped (`old.html` gives 404) | warning: skipped, "and 1 more line" |
| `Header` under `FileInfo` | 200, with the header | none |
| `Require` under `AuthConfig` | 403 | none |
| `Options` under `FileInfo` | 500 "Options not allowed here" | warning: 500 |
| `DirectoryIndex` under `Indexes` | 200, `page.html` served | none |
| `ExpiresActive` under `All`, mod_expires not loaded | 500 "Invalid command 'ExpiresActive'" | warning: 500 |
| the same with `Nonfatal=Unknown` | 200 | warning: skipped |
| the same with `Nonfatal=Override` | 500 | warning: 500 |
| `AllowOverrideList Header` | 200, with the header | none |
| the same list and a `RewriteRule` | 500 | warning: 500 |
| `AllowOverrideList RewriteRule`, a `Header` line, then `<IfModule>` | 500 "<IfModule not allowed here", the read-time error first | warning names `<IfModule` |
| `Header` inside `<Files>` under `AuthConfig` | 500 "Header not allowed in <Files> context" | warning: 500 |
| `<Limit>` under `FileInfo` | 500 | warning: 500 |
| root `.htaccess`, `Header` under `AuthConfig` | 500 for the whole website | warning |
| a site that converts natively, `RewriteEngine` under `AuthConfig` | 500 | warning, in the plan's own list |
| the same site, `Header` with `Nonfatal=Override` | 200 | warning: skipped, in the plan's own list |

32 checks passed, none failed.

Shown and not counted: three cases where Apache answered 500 and the plan gives no warning, by design: a `RewriteRule` inside `<IfModule mod_rewrite.c>` under `AuthConfig`, a `Header` inside `<RequireAll>`, and a misspelled directive.

The sites that do not convert natively (compat) never reach `serverPHPSettings`, so for them the test calls `RefusedHtaccess` directly.

## The tests

The tests were written first. Against a stub they failed: `TestRefusedHtaccess`, `TestRefusedHtaccessNotJudged`, `TestHtaccessDirectiveTable` and `TestServerMoveWarnsOfRulesAllowOverrideRefused`. One expectation changed after the code was read: `<RequireAny>` is judged under `AuthConfig` alone (`add_authz_section` in mod_authz_core.c sets `cmd->override = OR_AUTHCFG`), which the live run confirmed.

[mutations.txt](mutations.txt): each of 12 rules was broken in turn, its tests run, and the file put back from a saved copy. All 12 were caught: `AllowOverrideList` ignored, `Nonfatal=Override` taken for `Nonfatal=Unknown`, the read-time error no longer first, lines in or after an `<IfModule>` judged, lines after a `<RequireAll>` judged, judging on after a section `Nonfatal` skipped, a skip reported after a line Sifruno could not judge, module lines judged with no module list, wrong group names, a file warned of twice, the multi-vhost check reduced to the PHP comparison, and the cap off by one.

## Not run

- AlmaLinux 9 or RHEL's httpd. The live run used Ubuntu 24.04's packages.
- A website moved end to end through the broker.
- Lines inside or after a conditional section are not judged. Closing that needs `internal/htaccess` to record which section holds each line.
- An `Options` line's flags are not judged: plain `AllowOverride Options` leaves out `MultiViews` and `SymLinksIfOwnerMatch` in core.c.
- Errors in a directive's arguments, and a line `AllowOverrideList` names that Apache allows only in its own configuration files.
