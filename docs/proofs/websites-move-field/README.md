# A moved website keeps its mark on Websites, however old its move (websites-move-field)

Decision D-0011 in `.forge/decisions.md`, built on
`claude/websites-move-field`, which sits on `claude/ux-moves-list`
(PR #109). It closes the first "Not done here" item of
`docs/proofs/ux-moves-list/`: the Websites list marked a website being
moved in only while its move was among the server's 20 newest jobs.

- **Server** (`internal/api/websites.go`): each website in
  `GET /api/v1/websites/sites` carries the move that made it, as
  `move: {job_id, state, gate}`, read from the move's own stored record.
  `state` is `comparing` while its comparison runs, `finishing` while a
  step runs or its key step has not ended, `ready` once it is marked
  ready for Cutover, and `copied` otherwise (`websiteMove`). The field is
  set only for a session that may name other people's websites
  (`mayNameOthers`): a customer's session, and an admin viewing as one,
  are not sent it.
- **Panel** (`web/src/lib/move-history.ts`, `web/src/WebsitesPage.tsx`):
  a row is marked from its website's own `move`; only the line for a
  running move with no row yet still comes from the 20 newest jobs. A
  website marked ready for Cutover gets no mark, as before.

## Fixed after the review against the Go server

A read-only review of the unit (`73cf5bf`) against `internal/api` and
`internal/wizard` found no bug in the field. It found two risks and one
wording slip, fixed in `a740f73`, tests first:

1. While a row compared or finished, the page read the whole websites
   list every 5 seconds, for up to 30 minutes. That answer costs the
   server a disk-use reading per website. The page now reads each busy
   row's own move (`GET /api/v1/websites/jobs/{id}`, admin only) every 5
   seconds, and the list once a move would give its row a new mark
   (`moveStillChanging`, the server's rule), when the move is gone, or
   when the sign-in ended. A read that fails is tried again less often
   each time (`rereadDelay`).
2. A list answer that was on its way when a Suspend or Resume answered
   could land after it and put the old row back. `useRead`
   (`web/src/websites/state.ts`) now drops such an answer and reads
   again. This also covers the other screens that take a change's answer
   this way: PHP settings, alerts and the host's contact details.
3. The moves problem on Websites said "Moves in progress could not be
   read." while every row keeps its mark. It now says "Moves still being
   copied could not be read."

`web/src/lib/move-history.test.mjs` failed 3 of 25 before the fixes and
passes 25 of 25 after.

## Evidence

Each result below was run in the session container; nothing here ran on
the AlmaLinux 9 dev VM.

- `go-fail-first.txt`: the unit's Go tests on `websites.go` before
  `websiteMove` existed: two fail. `go-after.txt`: the same tests on the
  unit's commit: all pass.
- `go-mutations.txt`: four mutations of `websiteMove` and its guard (the
  move sent to a customer, the verify step ignored, an open key step
  ignored, ready read as copied); each is caught (4 of 4 exit 1).
- `transcript-u01-first.txt`: the unit's browser proof
  (`proof-u01-first.mjs`), 287 PASS, 0 FAIL.
- `transcript-pre-fix.txt`: root's proof (`proof.mjs`) on the merged
  unit `f016f46`, 286 PASS, 13 FAIL. The 13 failures are the three
  findings: the problem's wording (6), the whole list read while a row
  is busy (6), and the row put back to Active after a Suspend (1).
- `transcript.txt`: the same proof on `a740f73`, 299 PASS, 0 FAIL.
- Full checks on `a740f73` (typecheck, web lib tests, `scripts/lab`,
  the workflow guard, `git diff --check`, `go vet`, `go test` under
  `umask 022`, the panel build, Python): every one exit 0; web lib
  tests 884 pass, `scripts/lab` 99 pass, `go test` 62 packages ok. The
  12 Go tests that fail as root on main too (`TestRootOnly*`,
  `TestNative*`) were skipped.

The browser proof answers every `/api/` request in the browser with
synthetic JSON shaped like the Go handlers (no panel server, no broker).
Cases: a move older than the 20 jobs (marked, its link opens the move),
the gates (open and accepted say "Next: mark it ready for Cutover.",
ready has no mark), a website made with New website (no mark), a running
move with no row (one line above the table, then its row once copied),
the jobs read failing (503, 500, lost connection: marks stay, the line
goes), rows comparing and finishing (their own moves read, the list once
they end, then nothing), the Suspend race, and a customer and an admin
viewing as one (no mark, no line, no read of the moves), at 1440 and 390
pixels wide.

## Screenshots

- `shots/websites-1440-a-older-than-20.png`: shop.example.com marked
  from a move 40 days old that is not among the 20 jobs;
  `...-move-page.png` is its link opened.
- `shots/websites-1440-b-gates.png`, `shots/websites-390-b-gates.png`:
  open, accepted and ready gates, and a website made here.
- `shots/websites-1440-d-arriving.png` and `...-after-copied.png`: the
  running move's line, then its row.
- `shots/websites-1440-e-503-jobs-unread.png`: the moves could not be
  read; the row keeps its mark.
- `shots/websites-1440-under-way.png` and `...-after.png`,
  `shots/websites-390-under-way.png`: comparing and finishing rows, then
  copied.
- `shots/websites-1440-suspend-race-suspended.png` and `...-after.png`:
  bakery.example.com suspended while a list read was held, and still
  suspended after that read landed.
- `shots/websites-customer-1440-mirror.png`,
  `shots/websites-view-as-1440-mirror.png`: a customer, and an admin
  viewing as one, see no move.

## Not done here

- A page opened while a move compares reads that move every 5 seconds
  for as long as the comparison runs (up to 30 minutes); a read is one
  job, not the list.
- Not run: the AlmaLinux 9 dev VM (the OpenSandbox expired on
  2026-12-09), a real move between two servers, a real panel server
  behind the page, `brand:check`, `reuse lint`, and the human review.
