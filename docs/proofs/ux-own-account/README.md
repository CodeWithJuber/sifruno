# A customer's own account (ux-own-account)

Three units, built in parallel in their own worktrees and merged one at a
time onto `claude/ux-own-account`:

- `u01-own-sessions/`: a customer's Account shows where its login is
  signed in and signs other browsers out, as an admin's Security page
  does;
- `u02-customer-profile/`: an admin keeps a name and a contact email on
  each customer login, finds a customer by either, and changes them;
- `u03-server-words-2/`: more of the server's refusals (domains, HTTPS,
  a cPanel backup file, the Backups tab) in plain words for both readers.

Each unit folder has its proof script, the transcript of its run on this
branch (`integrated-transcript.txt`) and four screenshots. Every proof
drives the built panel (`npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`) in Chromium and answers each `/api/` request in
the browser, as the server would. No panel server, account service or
dev VM is involved.

## Results on this branch

| Proof | Checks |
| --- | --- |
| u01 own sessions | 131 passed, 0 failed |
| u02 customer profile | 243 passed, 0 failed |
| u03 server words | 264 of 264 |
| ux-admin-jobs u02 new customer (older proof, rerun) | 167 passed, 0 failed |
| ux-customer-jobs u02 customer websites (older proof, rerun) | 257 passed, 0 failed |

The two older proofs cover the screens this batch changed (Customers,
the New customer form). Their transcripts are in this folder. The new
customer proof's step names changed with u02 ("1. Username" is now
"1. Customer"); `docs/proofs/ux-admin-jobs/u02-new-customer/new-customer-proof.mjs`
checks the new names.

Checks on the merged branch: `go vet ./...` and `go test ./...` (62
packages, the 12 root-only tests skipped: they fail as root in this
container on the base branch too), `npm run panel:typecheck`, the panel's
library tests (760 passed), the scripts' and lab's tests (99 passed),
`npm run check:workflows`, `npm run panel:build` and `git diff --check`:
all exit 0.

## Root's commits on this branch

- the Backups tab's list failure sends its technical part in
  `errors[0]` (`internal/api/backups.go`);
- the glossary check (`web/src/lib/panel-words.test.mjs`) reads the
  Account page and its sessions;
- a customer reads its own subtitle under Websites and Account;
- the customer profile route passes the session guard, with its spec and
  its Activity line (needs human review);
- a customer's login reaches its own sessions: three routes opened to a
  customer in `internal/api/customer_routes.go` and
  `web/src/lib/customer-routes.json` (needs human review).

The customers file stays version 1 (Jev's `forge choose`, keep-v1).
Name and email are left out of `customers.json` while empty, so a file
without them is the one an earlier panel writes and reads. Once any
login has one, an earlier panel refuses the file (it reads with unknown
fields refused) and stops at start until the fields are removed: a
rollback after names are kept needs that step. The operator README says
the same.

## Not run

A real server, the account service, the AlmaLinux 9 dev VM (the
OpenSandbox expired on 2026-12-09), `brand:check` (it stops at start in
this container: the `sharp` package it imports is not installed here),
and a person reading the needs-human-review commits.
