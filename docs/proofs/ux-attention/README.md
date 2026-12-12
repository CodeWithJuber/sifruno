# What needs attention, said plainly (ux-attention)

Two units, built in parallel in their own worktrees and merged one at a
time onto `claude/ux-attention`, which sits on `claude/ux-own-account`:

- `u01-home-attention/`: an admin's Home warns before a website's disk
  space, an API token or a customer's setup link runs out;
- `u02-server-words-3/`: failed backups and restores, a cPanel backup
  file that could not be made, Always use HTTPS refused, and no
  connection to the server, in words true for an admin and a customer.

Each unit folder has its proof script, the transcript of its run on this
branch (`integrated-transcript.txt`), four screenshots and a README.
Every proof drives the built panel (`npm run panel:build`, `vite preview`
on 127.0.0.1 from `web/`) in Chromium and answers each `/api/` request in
the browser, as the server would. No panel server, account service or
dev VM is involved.

## Results on this branch

| Proof | Checks |
| --- | --- |
| u01 Home warns before something runs out | 164 passed, 0 failed |
| u02 the server's words, third pass | 274 of 274 |
| ux-activity u02 Home attention (older proof, rerun) | 210 passed, 0 failed |
| ux-plain-words u03 server words (older proof, rerun) | 142 of 142 |
| ux-nav-search u02 customer tools (older proof, rerun) | 89 passed, 2 failed (see below) |
| ux-flows-a u01 customer Home (older proof, rerun) | fails as on the base branch (see below) |
| ux-own-account u01 own sessions (rerun) | 131 passed, 0 failed |
| ux-own-account u02 customer profile (rerun) | 243 passed, 0 failed |
| ux-own-account u03 server words, second pass (rerun) | 264 of 264 |

The older transcripts are in this folder (`older-*`, `rerun-*`).

- The Home attention proof's stand-in server now answers the API tokens
  read with an empty list: Home waits for it before it shows "Nothing
  needs attention", so without an answer the all-clear never came.
- The customer tools proof's two failures are its "after" phase asking
  for a "before" run's files; no "before" run was made here.
- The customer Home proof fails the same checks on this branch and on
  the base branch (`claude/ux-own-account` at 51013f7,
  `base-customer-home-transcript.txt`): its two-website Usage and link
  checks and its one-website layout check look for a Home that later
  batches redesigned (the `customer-one-website` test id is gone). This
  batch did not change it.
- Two of the own-account proofs were changed for this batch's intended
  changes: the own sessions proof now expects the shell to send a
  customer none of its server readings, at first paint or after, and
  the second-pass words proof
  reads the admin's connect step through the named constant it now uses
  in `internal/sitebackups/explain.go`.

Checks on the merged branch: `go vet ./...` and `go test ./...` (62
packages, the 12 root-only tests skipped: they fail as root in this
container on the base branch too), `npm run panel:typecheck`, the panel's
library tests (773 passed), the scripts' and lab's tests (99 passed), the
9 Python fixture suites, `npm run check:workflows`, `npm run panel:build`
and `git diff --check`: all exit 0.

## Root's commits on this branch

- "Setup link" in `GLOSSARY.md`, and the changelog for both units;
- the glossary check (`web/src/lib/panel-words.test.mjs`) reads the
  shell and Home's attention list (`shell/AppShell.tsx`,
  `shell/home-model.ts`); putting a retired word into `home-model.ts`
  made it fail;
- the own-account proofs and the Home attention proof follow this
  batch's changes, as above.

Needs human review: the sign-in wording in `web/src/lib/auth-api.ts`
(u02's commit "web: the sign-in check's connection failure reads plain
for both readers").

## Not run

A real server, the account service, restic, the AlmaLinux 9 dev VM (the
OpenSandbox expired on 2026-12-09), `brand:check` (it needs `sharp`,
which is not installed in this container), `reuse lint` with REUSE.toml
support (left to CI), and a person reading the needs-human-review
commit.
