# Move several websites from one cPanel server, as one guided list (ux-customer-jobs, u03)

An admin moving an old cPanel server ticks the hosting accounts to move,
reads one review for all of them, and starts. The list then runs one
account after another and ends with one report.

It is a guided list, not an unattended queue, because of what the server
allows today (read in `internal/wizard` and `internal/whmsource`):

- one website job runs at a time for the whole server
  (`runner.go`, `maxRunning = 1`); a second start is refused;
- each move ends its own connection to the old server: its last step
  removes the key and drops the WHM login. The next account needs a new
  connection.

So for each next account the admin signs in to WHM again, with the
address filled in. The page sends the login once and forgets it, as it
does for one account. The list ends at "copied": compare, mark ready and
the DNS change stay on each move's own page, and this list never starts
them.

**Needs human review**, two commits:

- `7297c88`: on a later connection of the same list, when the old server
  shows the same SSH host key the admin confirmed for this list on this
  page, the page confirms it again without a click. A different key
  stops the list and asks. After a reload the key is asked once more, by
  the admin. The confirmed key is held in the page's memory only.
- `c087f2a`: when the page ends a connection to the old server (ending
  one removes Sifruno's key there), and which browser tab sends the WHM
  login for the next account. It came from a review of the list against
  `internal/wizard`; see "After the review" below.

**Rules, in node tests** (`web/src/lib/move-queue.test.mjs`): the filter
and the ticks, the review's groups, the order, the line each account
shows, the report, what the browser keeps, when a move still holds the
server's one slot, what a refused start means, how often a failed read
is tried again, and which tab runs the list.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then `node move-several-proof.mjs <origin> <out-dir>`.
The script answers every `/api/` request in the browser with synthetic
JSON in the shapes the panel's parsers accept, and refuses a second copy
while one runs, as the server does. No panel server, root broker, WHM
server or dev VM is involved.

The runs:

- the first script (scenarios A to F) on the unit's own build:
  `unit-transcript.txt`, 104 PASS, 0 FAIL;
- the script extended after the review (scenarios A to M) on the fix's
  own build: `unit-fix-transcript.txt`, 145 PASS, 0 FAIL;
- the extended script on this branch, with the other two units and the
  root's changes: `integrated-transcript.txt`, 145 PASS, 0 FAIL.

The checks cover:

- **The list**, at 390 and 1440 px, with 200 accounts: a filter by
  account name or domain, "Select all shown", a count ("5 of 200 shown, 5
  selected") and "Move the selected (5)". Each row keeps its single Move
  button.
- **One review for all.** What will not be carried comes first, then the
  accounts that cannot be moved with the reason, those that need a PHP
  choice (install is the default; choosing the nearest version adds a
  line to "Not carried"), and those that are ready. Start names how many
  websites it will move.
- **The run.** A line per account with its progress; the others wait.
  The starts go out in the order shown, one copy at a time, and the
  server refuses none. An account that cannot be moved is never sent. A
  failed account is named with why, and the list goes on after it.
- **Signing in again.** The next account asks for the WHM login with the
  address filled in: one WHM connection per account. The certificate the
  admin trusted is resent, not asked again, on the same page.
- **What the browser keeps** (`localStorage`, key
  `sifruno.move-queue.v1`): account names, domains, PHP choices, job ids,
  the WHM address and SSH port. No token, password or fingerprint.
- **The report.** "Not carried" first, with each move's own notes; "3 of
  4 websites copied. 1 failed. No website was switched over…" as a
  warning; each started account links to its own move, and "Its last
  steps" opens that page. No ready or cutover call is sent. "Done with
  this list" forgets it.
- **Stop.** The copy that is running finishes, nothing else starts, and
  the report lists what was not started.
- **A reload in the middle.** The list is back. Started moves are read
  back from the server; the accounts still waiting are said to be kept by
  this browser only. WHM's certificate and the SSH key are asked again.
- **By keyboard:** the filter has focus, Tab reaches "Select all shown",
  "Move the selected", the PHP choice and Start; the Stop dialog opens
  with "Keep going" focused.
- **One account** from its row's Move button still opens that move's own
  page and keeps no list.
- **A customer** sees no list, filter or "Move the selected", and sends
  no move request.

## After the review

A second reader compared the list with `internal/wizard` and
`internal/api` and found seven places where the page did not match the
server. Each has a node test that failed before the fix and a scenario
in the browser proof, where the stand-in answers as the server does at
the end of a move.

- **The previous move's last steps** (scenarios G, G2). The server saves
  "succeeded" or "failed" first and frees its one slot only after the
  comparison and the key step. The list now waits for the key step
  ("Finishing", or "Failed … The server is still removing its key from
  the old server."). A start the server still refuses as busy shows a
  waiting line and is asked again every 10 seconds, without a button.
- **Stop while a start is on its way** (scenario H, twice). Stop leaves
  that connection alone. If the server took the start, the move ends the
  connection itself; if it refused, the page ends it once the answer is
  in, and the account stays "Not started".
- **A connection the server no longer accepts** (scenario I). When the
  server says the connection ended, or that the panel restarted and lost
  the WHM login, the page drops that connection, says why and asks for
  the WHM login again for the same website. For the lost login it also
  asks the server to remove that connection's key.
- **A reload before the first start's answer** (scenario J). The server
  writes a move's start time to the second; the list now compares at the
  second, so that move is found again.
- **Reads that fail** (scenario K). The page says what happened, why and
  what next, and tries again after 4, 8, 16, 32, then 60 seconds. When
  the panel's sign-in has ended it stops reading and offers "Sign in
  again"; the browser kept the list.
- **More than 50 selected** (scenario M). The message says what the
  server keeps: the newest 50 jobs that did not succeed and up to 2000
  that did.
- **Two tabs** (scenario L). The stored list names the tab that runs it.
  Other tabs show it and follow its changes, and signing in to WHM in a
  tab makes that tab run it.

The page tells the server's refusals apart by status 409 and the start
of the server's own sentence, because the API sends no code for them.

The earlier proof of the move page (`ux-nav-search/u03-move-page`) was
run again on this branch: see `../regressions/`.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `A-list-1440.png`: 200 accounts, filtered, five selected.
- `A-review-390.png`: the review on a phone.
- `A-running-1440.png`: one copy running, the others waiting.
- `A-report-1440.png`: the report after one failure.
- `C-after-reload-1440.png`: the list after a reload.
- `G-waiting-390.png`: the next account waits for the server's slot.
- `I-dropped-390.png`: the connection ended; the WHM login is asked again.
- `K-read-problem-1440.png`: a read of the moves failed.
- `K-signed-out-1440.png`: the panel's sign-in ended.

Not run: a real WHM server, the real `sifruno` binary and root broker,
the dev VM and its QA scripts, a browser against the real Go server,
dark theme, a page in a right-to-left language and a screen reader.

For the maintainer:

- an unattended queue needs server changes: a WHM connection kept open
  across moves (or a server-side list of accounts), a route that takes
  several accounts, and a rule for what runs at once. None of that is in
  this change;
- a list holds at most 50 accounts, because the server keeps the record
  of the newest 50 jobs that did not succeed, of every kind, and the
  report reads each move back. Other jobs that fail meanwhile can still
  push a failed move out of that record; its line then says "Not known";
- when the panel restarts while a move is in its comparison or key step,
  after the move's state was saved, that step stays "running" or
  "pending" in the job for good (`interrupted()` in
  `internal/wizard/job.go` marks only jobs still running). The list then
  waits on that move and does not go on. This case was not run, and its
  fix belongs in Go;
- a code on the server's 409 answers would let the page tell the
  refusals apart without reading their sentences;
- a move whose start was accepted just as the page closed is found again
  through the server's list of jobs, which answers the newest 20. If more
  than 20 other jobs were made in between, the list shows that account
  as waiting although its move exists. This case was not run;
- the SSH way of moving (one website from another Linux server) has no
  list.
