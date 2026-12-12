# A move takes a `Define` value from `httpd -S`

A website on another Linux server can set its folder or its names with a `${VARIABLE}`, where a `Define` line in a file the move does not read gives the value. Before this change the website kept the variable as written. If the variable was in its `DocumentRoot`, the website did not move. `httpd -S`, which the move already runs to list the virtual hosts, ends with the `Define` variables Apache holds once it has read its whole configuration. The move now reads that table from the answer it already has, and asks the old server nothing more. It takes a value only at a line where nothing Apache reads later can change it. Everywhere else, the plan's note says what Apache printed and why the move did not take it.

Branch `claude/move-apache-define-table`, from `main` at `2fae06e`:

| Commit | What |
| --- | --- |
| `5b643ab` | `Define NAME ""` counts as no value, as it does in Apache (the empty second word is no value: TAKE12 in `invoke_cmd`, `server/config.c`) |
| `7f32989` | the move reads the `Define` table from `httpd -S` (`ParseApacheDefineTable`, `ParseApacheMainDefined`) and takes a value only where nothing later changes it |
| `2b7df5d` | merge of the unit |
| `5c6e4e1` | the changelog and the hostaccounts README |

None of these commits needs human review. The change reads output the move already fetches. It adds no broker operation and changes nothing in sign-in, permissions, credentials or the cutover.

**Why this unit.** This branch's `.forge/decisions.md` stays out of Git, so its decision is copied here. While batch m (PHP settings) ran, the one free agent slot went to this item from the migration design's "Not built yet" list. `forge choose` scored it 0.66, against 0.64 for moving a folder's `.htaccess` PHP lines, and it won 61% of nearby weightings. Before the unit started, root checked on Apache 2.4.58 that `-S` prints `Define: NAME=value`.

## What was run

2026-12-11, as root, in a throwaway Ubuntu 24.04 container: Apache 2.4.58 from Ubuntu's archive, Go 1.27.1. This is not the dev VM, and no Sifruno was installed. No Apache process was started: every Apache command here is a configuration test that reads its files, prints and exits, and `pgrep` found no `apache2` afterwards.

[run.sh](run.sh) is the whole run. Set `WT` to a checkout of this branch and `WORK` to an empty folder, then run it. It copies the scratch configurations below into `WORK`, runs Apache's tests on them, and feeds the real output and files to the move's reading code. That code is the test [liveproof_test.go.txt](liveproof_test.go.txt), laid over `internal/sitesource` with `go test -overlay`. The test cuts the `WORK` prefix from every path, so the files read as `/etc/apache2/...` and `/opt/...`: the folders the move does and does not read on a real server. Transcript: [transcript.txt](transcript.txt), with `WORK` shown as `<work>`, timings cut and trailing spaces stripped. The test prints one line per website in map order, so that order changes from run to run; the checks do not depend on it.

### 1. What `httpd -S` prints (table-format/)

[e1-main.conf](table-format/e1-main.conf) and [e1b-main.conf](table-format/e1b-main.conf) were run with `apache2 -f main.conf -D CLIBARE -D CLIVAL=fromcli -S`, with `MYENV=/from/env` in the environment. Apache's answers, saved by the unit: [e1-S.out](table-format/e1-S.out) and [e1b-S.out](table-format/e1b-S.out). The rerun in the transcript printed the same `Define` lines. What they show, and what the move does with each:

- The command line's names come first, before `Define: DUMP_RUN_CFG`, which `-S` always sets. `-D CLIVAL=fromcli` prints as `CLIVAL=fromcli`, but Apache holds it as a name with an `=` in it and no value, and warns `AH00111` at `${CLIVAL}`. The move takes no value from a line before `DUMP_RUN_CFG`.
- `Define NAMEEQ=x` prints as `NAMEEQ=x`, and Apache warns `AH00111` at `${NAMEEQ}`. The move takes no value Apache warned of.
- `Define NAME2=y z` prints `NAME2=y=z`, which reads the same as a name `NAME2` with the value `y=z`. A name printed with two different values is not taken.
- Apache removes quotes and escapes before it prints. `Define BACKS "a\\b"` and `Define ONEBS a\b` both print `a\b`, and `SPACED=/srv/www/my blog` prints without its quotes. So the printed text does not say what the line held. The move does not take a value with a space, a quote, a backslash or a `${` in it.
- `Define EMPTY ""` prints `Define: EMPTY`, with no value. That is why `5b643ab` exists.
- A name used before its `Define` (`USEDBEFORE`) prints with its late value, and Apache warned at the earlier line. The move takes a value only where the last `Define` or `UnDefine` for the name comes before the line.
- `UnDefine` removes a name. Apache fills the gap with the last name in its list (`unset_define` in `server/core.c`, 2.4.58), so after `UnDefine CLIBARE` the file's `SECOND=two` printed before `DUMP_RUN_CFG` in e1b. The move then counts it among the command line's names and does not take it. This can miss a value but never takes a wrong one.

### 2. Two Debian-layout servers, read the way the move reads an old server

[e2/](e2) and [e3/](e3) are `/etc/apache2` trees. A file the move does not read, `/opt/site/defines.conf`, holds the `Define` lines. `envvars` gives `-D CLIBARE -D CLIVAL=fromcli` through `APACHE_ARGUMENTS`. `@ROOT@` and `@VAR@` stand in for the scratch paths, and `run.sh` puts them back. The move's reading code ran on the real answers to `apache2ctl -S 2>&1`, `-t -D DUMP_INCLUDES` and `-M`. For each website, the test printed what the move read without the table (as before this change) and with it.

- **e2: 11 checks passed, 0 failed.**
  - `b-blog`: before, the folder was `${SITEROOT}/public` and the website did not move. Now it reads `/srv/www/blog/public` and `blog.example.test`, as Apache's own `-S` lists them.
  - `a-shop`: not taken. Certbot's `options-ssl-apache.conf`, a file the move does not read, comes after its `DocumentRoot` line.
  - `c-redef`: not taken. `Define REDEF second` comes after the line, so Apache's alias there is `first.redef.example.test`, not the table's `second`.
  - `d-flags`: nothing is taken. `FLAG` has no value. `NAMEEQ` got Apache's warning. `CLIVAL` comes from the command line. `SPACEY` holds a space, and Apache splits it into two aliases. Each note says why.
- **e3: 2 checks passed, 0 failed.** Here certbot's file is included by `z-shop`, a virtual host Apache reads after `b-blog`. So neither `b-blog`'s folder nor its name is taken. The note names that file.

The unit ran the same test in its own worktree before the merge. Sorted, its lines match the merged branch's run line for line. The merged branch's full check list passed: the web, scripts and Python suites, `go vet`, and `go test` across 62 packages. `go test` skipped `TestRootOnly*` and `TestNative*`, 12 tests that fail when run as root in this container on `main` too.

### 3. Mutations

[mutations.txt](mutations.txt): 16 mutations, each breaking one rule in a scratch copy of the file, laid over the package with `-overlay`. The tests caught 15 of them. **M13** was not caught. It removes the check that the second reading, taken with the table's values, names no `Define` line the first reading did not. The code's own comment explains why no input reaches it. A value from the table could only bring this about through a section the first reading skipped and the second read. An `<IfModule>` whose module is not known is not decided by the first reading. No `<IfDefine>` is decided from the table. The check stays as a guard.

## What this does not show

- **AlmaLinux 9 or RHEL's `httpd`.** The proof ran only Ubuntu's `apache2ctl`. Two things on RHEL are unverified: that `httpd.service` passes `$OPTIONS -DFOREGROUND`, and that its `-S` prints the table the same way. The table code reads the same loop (`core_dump_config`) in the 28 Apache releases the unit read, 2.4.0 to 2.4.66, but no RHEL Apache was run.
- **A move over SSH, the dev VM, or an install of Sifruno.** The commands ran on the machine that held the files, and the move's reading code ran as a test.
- **A real certbot server.** Certbot's `Include` of its `options-ssl-apache.conf`, from `/etc/letsencrypt`, is a file the move does not read. Wherever it comes after the line, the table is not used. On a server where certbot set up HTTPS for a website, that can block the value for that website and for every website Apache reads before it. Reading that one file, or counting it as one that sets no variables, is a new idea for an issue.
- **The panel's screens for these notes.**
