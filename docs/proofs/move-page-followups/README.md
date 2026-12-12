# A move's page offers only what can still apply (move-page-followups)

Decision D-0010 in `.forge/decisions.md`, built on
`claude/move-page-followups`, which sits on `claude/ux-moves-list`. Web
only: the server is unchanged. These are the gaps the recent moves list
left open (`docs/proofs/ux-moves-list/README.md`, "Not done here").

- **A website deleted since.** The move's job keeps `removed_at`, and the
  server refuses Compare again, Accept and Mark ready for it with 409
  (`migrationJob` in `internal/wizard/migrate.go`). The panel's job reader
  dropped that field, so the page still offered them. The move page now
  reads `removed_at` and `delete_revision` (`withMoveExtras` in
  `web/src/lib/migration-api.ts`), says the website was deleted after the
  move, when, why its last steps no longer apply and what to do next
  (start a new move), with the job id and the 409 under Technical details,
  and offers no action. The route's Compare and Cutover points read "does
  not apply".
- **A partly deleted website.** Its hosting account is gone and the delete
  has not finished (`RemoveSite` in `internal/wizard/remove.go` removes the
  account first). The job has no `removed_at`, so the server would still
  take the last steps. Only for a move whose job has a `delete_revision`
  does the page read the website once
  (`GET /api/v1/websites/sites/{account_id}`); when that says
  `partly_deleted`, the page says so, offers no action and links to the
  website's page to delete the rest. If that read fails, the page offers
  the actions as before.
- **A copied move still running its own last steps.** The server saves a
  move as succeeded once the website is copied, then compares the copy (up
  to 30 minutes) and removes its key or the uploaded backup file
  (`executeMigration`). Until both have ended, the page says which step
  runs, that Compare again, Accept and Mark ready come once every step has
  ended, and offers none of them: the run's next save would undo them.
  It reads the move again every 2 seconds, also in the moment between the
  two steps when nothing runs.
- **The list of several websites being moved.** A failed move that the
  server is still undoing (state "running" with a failed step) reads
  Failed, with its problem and "The server is removing what the move made
  here.", in the words of the recent moves list. The next website still
  waits until the server's one job slot is free.

## Fixed after the review against the Go server

A read-only review of the unit (`c3b26d5`, `2dce9d4`) against
`internal/wizard` and `internal/api` found the JSON fields, step names,
gate values and website states the page reads all match the server. It
found these; each has a test that failed first (2 of 19 move page tests
failed, then all passed; `fef497a`):

1. A failed move is saved as failed after its undo and only then removes
   its key (up to 3 minutes). Steps showed that live step as "Stopped". A
   panel restart closes every open step of a move that is not running
   (`closedAfterRestart`), so an open step is always the run's own; it now
   reads in progress. Case 4b of `proof.mjs` shows it, and the page reads
   again by itself until the step is done.
2. While a copied move still finishes, the route's Compare point read
   "waiting for you" before its comparison began, or after a red one while
   the key step ran, though no action is offered. It now reads as not yet.
3. A partly deleted website may have nothing left (a delete whose removal
   record was not saved, or whose account step was unsure), so its notice
   says its databases or database users "may still be" on this server.

The review also found a server race outside this change: a delete made
while a move still finishes was lost when the run saved its own older
copy of the job, which drops `removed_at` and `delete_revision`. Draft
PR #110 (`claude/move-ready-race`) fixes it: the run's saves keep what a
delete recorded, and the server refuses Compare again, Accept and Mark
ready while the move's own steps run. This branch does not include #110;
with both merged, the page and the server agree.

## What ran, and what it shows

**The built panel, driven in Chromium** (`transcript.txt`, 268 passed,
0 failed, on `fef497a`, run from root after the full checks). The panel
was built from this branch and served by `vite preview`; every `/api/`
request was answered in the browser with stand-in JSON in the shape the
Go handlers send (`proof.mjs` names the structs). At 1440 and 390 pixels
wide: a website deleted since; two copied moves that are fine (actions
shown); a partly deleted website; a delete that was asked for and refused,
with the website still active (actions shown); the comparison step
running, the key step running, and the moment between them, each then
ending by itself with Mark ready appearing; a failed move whose key
removal runs, then ends; the list of several moves with a failed move the
server is still undoing, which reads Failed and moves on to the next
website once undone; and the list with a normal running move. No page
errors, no refused requests, no writes and no sideways scrolling in any
view. Eleven screenshots are in `shots/`.

`transcript-u01-first.txt` is the unit's own run before the review fixes
(`proof-u01-first.mjs`, 252 passed, 0 failed).

**Tests and checks** on `fef497a`, all exit 0:
`node --test web/src/lib/*.test.mjs` 886 passed, 0 failed; `scripts/lab`
tests 99 passed; `npm run panel:typecheck`; `npm run check:workflows`;
`git diff --check`; `go vet ./...`; `go test` over 62 packages (skipping
the 12 `TestRootOnly`/`TestNative` tests that fail as root in this
container on main too); `npm run panel:build`; and the Python suites.

## Not done here

- A move page opened while a delete is under way reads the website once,
  sees it still active, and keeps its actions until it is read again. The
  server takes them for a partly deleted website (it has no guard for
  that case); reloading the page shows the notice.
- If the website's own read fails, the page behaves as before and offers
  the actions.
- Not run: the AlmaLinux 9 dev VM (the OpenSandbox expired on
  2026-12-09), a real move between two servers, `brand:check`, and a
  person's review.
