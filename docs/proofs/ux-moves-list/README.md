# Recent moves on Move a website here, and a website being moved in on Websites (ux-moves-list)

Item 5 of the UX audit (decision D-0006 in `.forge/decisions.md`), built
on `claude/ux-moves-list`, which sits on `claude/ux-site-warnings`. Web
only: the server is unchanged. The lists are read from the server's own
job list (`GET /api/wizard/jobs`, at most 20 jobs, newest first).

- **Move a website here** lists the moves in progress and the recent ones,
  newest first. Each line names the website (or the hosting account made
  here, while the old server is still being read), where it comes from,
  where the move is (copying with step N of M, comparing, finishing,
  copied, ready for Cutover, failed, stopped by a panel restart, or
  website deleted since), when it started on the reader's clock, and one
  link to the move's own page. A failed or stopped move says what
  happened, why and what to do next, with its step and ids under
  Technical details. The list says it holds the moves among the server's
  20 newest attempts to create or move a website, so an older move is not
  listed. While the server makes or moves a website, the page says it
  does one at a time and links to the move that runs.
- **Websites** marks a website that is being moved in, with a link to its
  move, and shows a running move whose website has no row yet as one line
  above the table. When that move is copied, the list reads the websites
  again. A partly deleted website gets no mark. Customers, and admins
  viewing as a customer, never read or see the admin's moves.

## Fixed after the review against the Go server

A read-only review of the first unit (`4ba8794`) against
`internal/wizard` found these; each has a test that failed first
(12 failed, then 0) and a case in `proof.mjs`:

1. A move that failed is saved with its failed step and error while its
   state still says "running", for up to 3 minutes while the server
   removes what it made (`fail` and the undo in
   `internal/wizard/runner.go`). The list showed it as "Copying". It now
   reads Failed, with its problem and "The server is removing what the
   move made here.", and Websites no longer shows it on its way in. The
   move's own page says the same instead of "Finishing…" (`undoing` in
   `web/src/lib/move-page.ts`).
2. A moved website deleted since (`removed_at`) read as copied and offered
   its last steps, which the server refuses. It now reads "Website
   deleted" without that action.
3. A partly deleted website was marked as being moved in. It is not now.
4. A failed read said only that it failed. After a lost connection it now
   says that a panel restart stops a running move and that Try again
   shows where it is; after 503, that no move can start until website
   creation is set up. The Move page keeps the last answer without
   spinners and marks each move that was under way as "Not known now";
   Websites hides its move lines and marks. Both pages read again by
   themselves, 5 seconds after the first failure and then up to a minute
   apart, except after a sign-in ended.
5. Viewing as a customer from a Websites row kept the admin's move line on
   the customer's Websites list. `transcript-view-as-before.txt` is the
   view-as section of `proof.mjs` (`proof-view-as-before.mjs`) run on the
   build before the fixes (`c436153`): 10 passed, 2 failed, at 1440 and
   390 pixels ("arriving 1" after the switch). The same checks pass on the
   fixed build.

## What ran, and what it shows

**The built panel, driven in Chromium** (`transcript.txt`, 931 passed,
0 failed, on `5581232`, rerun from root on the batch branch after its full
checks). The panel was built from this branch and served by
`vite preview`; every `/api/` request was answered in the browser with
stand-in JSON in the shape the Go handlers send (`proof.mjs` names the
structs). The browser's time zone is America/Los_Angeles. Each case is
shown on the Move page and on Websites, at 1440 and 390 pixels wide:
no moves; twenty jobs and no moves; a running move with no domain yet;
one at step 5 of 10; finishing; copied; failed; stopped by a restart; a
failed move the server is still undoing; a moved website deleted since; a
partly deleted website; twenty mixed jobs; a lost connection, then Try
again; a 503, then the page reading again by itself; the customer's own
Websites; and viewing as a customer from a Websites row. No page errors,
no refused requests and no sideways scrolling in any view. Twelve
screenshots are in `shots/`.

`transcript-u01-first.txt` is the unit's first run, before the review
fixes (`proof-u01-first.mjs`, 657 passed, 0 failed, on `4ba8794`).

**Tests and checks** on `5581232`, all exit 0:
`node --test web/src/lib/*.test.mjs` 878 passed, 0 failed; `scripts/lab`
tests 99 passed; `npm run panel:typecheck`; `npm run check:workflows`;
`git diff --check`; `go vet ./...`; `go test` over 62 packages (skipping
the 12 `TestRootOnly`/`TestNative` tests that fail as root in this
container on main too); `npm run panel:build`; and the Python suites.

## Not done here

- The list reads the server's 20 newest website jobs, so a website still
  being moved in is marked only while its move is among them. A field on
  the Websites list for the newest move would fix that; it needs a server
  change. (Built since: websites-move-field, `docs/proofs/websites-move-field/`.)
- The move's own page reads the job through `getWebsiteJob`, which does
  not carry `removed_at`, so a deleted website's move page still offers
  the Cutover actions (the server answers 409). A partly deleted
  website's move still offers its last steps. (Built since:
  move-page-followups, `docs/proofs/move-page-followups/`.)
- The running-move line in the queue (`queueLine` in
  `web/src/lib/move-queue.ts`) still says "Copying" for a failed move the
  server is still undoing. (Built since: move-page-followups.)
- Not run: the AlmaLinux 9 dev VM (the OpenSandbox expired on
  2026-12-09), a real move between two servers, `brand:check`, and a
  person's review.
