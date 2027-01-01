# Reading guide for a reviewer

About 340 commits so far say "needs human review". Reading them one by one is slow and shows code that later commits changed. Read today's code instead, in the order below: the first stops guard the most. Each stop names the files, what must hold, and the tests that say so.

Line counts are Go code without tests, on 2026-12-30. They are for planning, not exact.

What you find: a weakness goes to the maintainers privately, as [SECURITY.md](../SECURITY.md) says, never into an issue or a pull request. Anything else is an issue.

## Before you start

- [How it fits together](architecture.md): who reaches what, and the way of a change from the panel to root.
- [`internal/hostaccounts/README.md`](../internal/hostaccounts/README.md): the rules of the root part, called the broker in the code and the Panel helper in the panel. A comment that contradicts it is a finding.
- [`internal/operator/README.md`](../internal/operator/README.md): the rules of sign-in, tokens and customers.

If you have one day, read stops 1 to 4. They are about 10,200 lines, and everything else depends on them.

## The stops

### 1. The door to root (about 3,500 lines)

`cmd/hostbroker`, `cmd/hostsetup`, and in `internal/hostaccounts`: `broker_linux.go`, `http.go`, the other `http_….go` files, `policy.go`.

- Only the panel's own user gets an answer: `admittedListener` asks the kernel who called, and the client checks that root answers.
- `http.go` is the list of everything the panel can ask of root. For each entry: is every value checked, is an unknown or doubled key refused (`strictObject`), and is there one that takes a command, a path or a unit name from the caller?
- Is there an operation that nothing uses any more?

### 2. The record of a change (about 2,700 lines)

`journal.go`, `store.go`, `store_finish.go`, `store_abandon.go`.

- The intent is written (`beginOperation`) before root changes anything, and the result after it.
- Stop the server at any line in between: what does the next start do? Follow `refresh` and `finishDeleteAtStart`.
- An account in doubt is locked, not guessed at.

### 3. What runs as root (about 2,700 lines)

`native_linux.go`, `trash_linux.go`, `publichtml_linux.go`, `abandon_linux.go`.

- Every program goes through `run`: a fixed absolute path, no shell, a fixed environment, a time limit and bounded output. Look for an `exec.Command` that does not.
- A website's user owns its home and can swap a file for a link at any time. Between a check and a use, does root hold the open folder, or only its name?
- A delete removes that account's files, processes and user, and nobody else's: `Delete`, `EndProcesses`, `removeUser`.

### 4. What a customer and a token may do (about 1,300 lines)

`internal/api/customer_routes.go`, `internal/api/api.go`, and the scopes in `internal/operator/tokens.go`.

- Every route has an entry. `TestCustomerRouteTableCoversEveryRoute` fails when one has none, but only a person can say whether the entry is right. Read the table line by line.
- Another customer's website gets the same answer as one that does not exist.
- An admin who views the panel as a customer has that customer's rights.
- `internal/api/mcp.go`: an AI assistant at `/mcp` gets in with a token only, and each of its tools is a `GET` through the same handler. Look for a way to make another request there.

### 5. Sign-in (about 7,300 lines)

`internal/operator`. Start with `operator.go`, then `sessions.go`, `saved_sessions.go`, `credentials.go`, `admin_reset.go`, `sign_in_link.go`, and `passkeys.go` last.

- What ends a session: a sign-out, a new password, a removed login, time.
- Which calls ask for the password or a passkey again, and which should.
- Secrets are compared in constant time and kept as hashes, or encrypted where the panel needs them back.

### 6. Running something as the website's user (about 2,200 lines)

`wordpress_linux.go`, `wordpress_copy_linux.go`, `apps_linux.go`, `terminal_linux.go`, `container_linux.go`, `container_unit.go`.

- The step down to the user is complete before the first byte of the website's code runs: user, group, supplementary groups, environment, open files.
- What the website prints back is data. It is bounded, and it decides nothing for root.

### 7. The web server's configuration (about 4,400 lines)

`internal/olsweb`, `web_linux.go`, `store_web.go`.

- A domain, a folder or a redirect that a customer types cannot end a line or a block in the file (`validate.go` before `render.go`).
- A broken configuration is not left in place: the test before the reload, and the way back.

### 8. A website's files (about 5,700 lines)

`internal/sitefiles`, `cmd/sifruno-files`.

- It runs as the website's user, so a mistake reaches that website only. Check that it cannot leave it: links, `..`, archives with odd names, a Git repository's own hooks and settings.

### 9. Backups and restore (about 6,400 lines)

The `…backup….go` files, `export_linux.go`, `internal/backuphost`.

- The password and key of the storage never reach a log, a command line or the panel's answers.
- A restore puts back that website, and what is lost if it stops halfway.

### 10. Moving a website here (about 14,900 lines)

`migrate….go`, the readers `internal/cpmove`, `dabackup`, `cyberbackup` and `pleskbackup`, `internal/rsynclist`, `internal/cpsource`. Then the switch itself: `internal/migrateverify` and `internal/wizard/migrate.go` (3,400 more).

- A backup file is hostile until proven otherwise: its names, sizes, links and counts.
- What does not come along is named, never dropped in silence.
- Nothing is called ready for cutover while a page differs or was not compared.

### 11. Email and databases (about 13,100 and 2,800 lines)

The `…mail….go` files, `internal/mailcopy`; `internal/dbhost`, `internal/phpmyadmin`.

- A mailbox belongs to a domain of that website. A database and its user belong to that website, also after a rename or a restore.
- A phpMyAdmin window opens that website's databases only, and its user is gone afterwards.

### 12. Keys the panel keeps, and the WHM-compatible API (about 2,500 and 4,200 lines)

`internal/outmail`, `internal/aihelp`, `internal/logclean`, `internal/securestate`; `internal/whmapi`, which is frozen.

- What leaves the server for the AI service, and what is taken out of it first.
- A token that was revoked stops working at the next request.

### 13. The installer (shell, about 6,000 lines)

`scripts/install/install.sh`, `get.sh`, `sifruno-update`, `sifruno-rollback`, `sifruno-uninstall`.

- Every download has a pinned checksum, or a signature that is checked, before it runs.
- The SSH and nsswitch changes go back by themselves when they fail.

## Questions for every root operation

1. Who can reach it, and is that decided in the panel, in the broker, or in both?
2. Can the website's own user change what root is about to open?
3. Is every value checked before the journal is written?
4. What is left when it is stopped in the middle, and who repairs it?
5. Does the refusal say what happened, why, and what to do, without naming another customer?
6. Does a test fail when the check is taken out? Take it out and see.

## Keeping track

Write down the commit you read, the stop, the date and what you found, for example in an issue for each stop: "Stop 3 read at `c7499d19`, two questions". A later reviewer then reads only what changed since:

```bash
git log -p c7499d19..main -- internal/hostaccounts/native_linux.go
```
