# Suspend or resume all of one customer's websites (ux-customer-jobs, u02)

An admin with a customer who has not paid suspends that customer's
websites from the customer's row in Customers, with one reason, and
resumes them from the same place. The server has no route that changes
several websites: the page sends one request per website, one after
another, to the website's own state route, each with the revision it
read.

**Rules, in node tests** (`web/src/lib/customer-websites.test.mjs`, run
with `node --test web/src/lib/*.test.mjs`): which websites are offered
and which are ticked first, what is sent for each, the run with Stop and
with a conflict, and every sentence of the dialog and its report.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node customer-websites-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic
JSON in the shapes the panel's parsers accept. No panel server, root
broker or dev VM is involved.

It ran on the unit's own build twice and then on this branch:

- the unit as first built: `unit-transcript.txt`, 149 PASS, 0 FAIL;
- after the review's findings were fixed (see "Found by review"), with
  the script extended: 257 PASS, 0 FAIL on the unit's build;
- on this branch, with the other two units and the root's changes, the
  extended script: `integrated-transcript.txt`, 257 PASS, 0 FAIL.

The checks cover:

- **What the row offers.** A customer with live websites gets "Suspend
  websites…" (or "Suspend website…" with one), one with a suspended
  website also gets "Resume website…", and one with no website gets
  neither.
- **The Suspend dialog**, at 390 and 1440 px: the customer's websites in
  domain order, the live ones ticked. A website another customer login
  also opens is listed unticked and says who else opens it. One already
  suspended is left out, with its reason and since when; a tick box
  "Also give this reason…" includes it. One line says how this differs
  from turning the customer's sign-in off. The reason field is the
  per-website one: 200 letters are accepted, 201 are named under the
  field and nothing is sent.
- **What is sent.** One request per ticked website, in list order, each
  with only the state, the trimmed reason and the revision read, and the
  CSRF token. Nothing is sent for an unticked or left-out website. An
  empty reason sends no reason key. Resume sends state `active` and the
  revision, never a reason.
- **The report.** A full run gets the done mark and says so. A partial
  run gets the warning mark, counts what was done, and names each
  refused website with the server's own words and what to do next, with
  the request under Technical details. The row shows the new states
  without a reload.
- **A conflict.** A website changed elsewhere since the page read it is
  not sent again: the report gives the server's words, reads that
  website once and says what it is now. The rest of the list still runs.
- **Stop.** Progress says "Suspending 2 of 4" and names the website; Stop
  finishes the request in flight, sends no more, and the report names
  each website that was not tried.
- **An answer that does not say whether the change was made** (the
  server's 503 "cannot tell whether the change was made", a lost
  connection, no answer in time): the website is read once and reported
  as what it is now, "suspended after all" or "still live, so it was not
  suspended", and counted that way. When it cannot be read either, the
  report says "It could not be checked: open the website to see its
  state" and never "was not suspended". The run stops there, so the
  admin looks before more is sent. When the list is read again on
  close, the report and the page's notice follow what that read found.
- **A panel that cannot keep a suspension's reason** refuses a suspend
  that carries one. The report says so, with the next step (suspend
  without a reason), and the run stops after the first website because
  each would be refused the same way.
- **Forty websites with long domains** on a 390 px screen: the list
  scrolls inside the dialog, the confirm button stays reachable, nothing
  overflows and no row overlaps the next.
- **One website** is spoken of in the singular; the report never says
  "all 1".
- **By keyboard:** Tab reaches the row's menu, the arrow keys reach the
  entry, the reason field has focus when the dialog opens, Enter sends,
  focus is on Close when the run ends and back on the row's menu after.
- **A customer, and an admin viewing as one**, see no customer rows and
  no Suspend or Resume websites, and nothing is sent to the state route.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `suspend-dialog-1440.png`: the dialog with a shared website unticked
  and an already suspended one left out.
- `suspend-report-1440.png`: a partial run, with the refused website's
  reason and next step.
- `stop-report-390.png`: a stopped run on a phone.
- `forty-websites-390.png`: forty websites, the list scrolling inside
  the dialog.
- `resume-dialog-390.png`: Resume, each website with its reason.
- `unknown-applied-report-390.png`: an answer that did not say whether
  the change was made, read again and found suspended.
- `no-reason-store-report-1440.png`: a panel that cannot keep reasons.

Found by review, after the unit was built: an independent reader
compared the page with the server's handler (`internal/api/websites.go`).
The state route answers 503 for different things, one of which means the
outcome is not known, and a lost answer reaches the page the same way.
The first version reported all of them as "was not suspended" and
stopped with "the part of the server that does this is not answering".
The fix is its own commit; its node tests failed before it (22 pass, 6
fail) and pass after. The page tells these answers apart by their status
and the server's own sentences, because the route sends no code; the
tests read those sentences from the Go file, so they fail if the words
change.

Changed at integration:

- the search (Ctrl+K) finds the job: "Suspend or resume a customer's
  websites" opens Customers, for an admin who may list customers;
- turning a customer's sign-in off now ends "Their websites are not
  changed.", so the two jobs are told apart from both sides.

Not run: the dev VM and its QA scripts, the real `sifruno` binary and
root broker, a run through the real Go server from a browser, dark
theme, a page in a right-to-left language and a screen reader.

For the maintainer:

- a run is as many requests as websites, so a reload or a closed tab in
  the middle leaves the rest unchanged. The report says which were not
  tried only while the page stays open;
- the Hosting accounts page still suspends a single account without a
  reason. This change leaves that page alone;
- the "since" of a website suspended again with a new reason is the
  server's to keep or replace. The proof's stand-in keeps it, as the
  server's handler does for a website that is already suspended;
- the state route's errors carry no code. A `code` in the problem answer
  would let the page tell "nothing changed" from "not known" without
  reading sentences. That is a change to the API and is not made here.
