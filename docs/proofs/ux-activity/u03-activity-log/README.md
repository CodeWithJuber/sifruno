# Activity: who changed what on this panel, and when (ux-activity, u03)

Two kinds of proof.

**The server, in Go tests** (`internal/activitylog/*_test.go`,
`internal/api/activity_test.go`), run with
`go test ./internal/activitylog/ ./internal/api/ -race -count=1 -skip 'TestRootOnly|TestNative'`:

- an entry is bounded before it is written: lengths cut, an id kept only
  if it is at most 128 letters, digits, `.`, `_`, `-` or `@` and does not
  start like an API token, at most 8 ids (`TestCleanID`,
  `TestCleanBoundsAnEntry`, `TestCleanVariantAndStoreFields`);
- the store: two private files of JSON lines (0600 in a 0700 folder),
  5,000 entries each, the older file dropped at rotation; newest first,
  by page; a damaged line is skipped; a full queue or a failed write
  loses that entry, is reported once, and never fails or delays the
  change (`TestAppendAndReadNewestFirst`, `TestPagingAndOnlyFailed`,
  `TestBoundAndRotation`, `TestManyAtOnce`, `TestDamagedLinesSkipped`,
  `TestModes`, `TestFailedWriteReportedOnce`,
  `TestFullQueueDropsWithoutWaiting`, `TestNilStore`);
- the same change made again within an hour of its first is one line with
  a count; a different change, a restart or a rotation starts a new line;
  a rewrite that fails loses only that repeat (`TestRepeatsAreOneLine`,
  `TestADifferentChangeBreaksTheRun`, `TestARunLastsAnHour`,
  `TestRestartAndRotationStartANewRun`, `TestARewriteThatFails`,
  `TestAHalfRewriteIsSkipped`, `TestReadingWhileRewriting`);
- a customer's login writes 300 lines at once and one more a minute; the
  rest are counted and the count is carried by that login's next line;
  another customer, an admin, an API token and an admin viewing as a
  customer are not held back (`TestACustomersBudget`,
  `TestAFloodLeavesOthersAlone`, `TestARepeatCostsNothing`,
  `TestBudgetsAreBounded`);
- through `api.New`: each kind of principal's change is recorded with its
  actor, operation, ids and status, including one the customer table
  refuses; no session, a wrong token, a GET, another origin and an
  unknown route leave nothing; signing out is recorded and signing in is
  not (`TestActivityRecordsWhoChangedWhat`);
- no body, query string or header of a change reaches the files, nor any
  part of a token, cookie or CSRF value
  (`TestActivityKeepsNoBodiesQueriesOrHeaders`);
- the read route: an admin's own session only; a customer, an admin
  viewing as a customer and an API token get 403, no session 401; `limit`
  1 to 200, default 50 (`TestActivityRouteAdminOnly`,
  `TestActivityReadCountAndLimit`);
- recording changes no answer: the status, the body and the header names
  are the same with and without it (`TestActivityChangesNoAnswer`);
- every change route the panel serves has a sentence on the page, and
  every sentence names a route (`TestActivityWordsCoverEveryChange`);
- a handler's added id and variant word are kept only as the rules allow
  (`TestActivityHandlerNotes`, `TestActivityAccountStateIsNamed`).

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node activity-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic
JSON in the shape `internal/api/activity.go` answers. No panel server,
root broker or dev VM is involved, so the page was not shown entries a
real server wrote.

It ran twice:

- on the unit's own build: `unit-transcript.txt`, 220 PASS, 0 FAIL;
- on this branch, with the other two units and the root's changes:
  `integrated-transcript.txt`, 226 PASS, 0 FAIL, 0 page errors. The
  script's stand-in entries were changed for this run to carry what the
  handlers now add (a domain, a create that was accepted).

The checks cover, at 390 and 1440 px:

- the page says in plain words what is kept and for how long, and what is
  not;
- 50 changes at a time under "Today", "Yesterday" and a date, each row
  with the time, what was done, what it was about and who; "Show older"
  loads the next 50 and keeps focus; under the last entry "The record
  starts here. Older changes are not kept.";
- "Suspended a website" and "Resumed a hosting account" where the entry
  says which; "Started creating a WordPress website" for a create that
  was accepted;
- a website is a link while it exists; one deleted since is named by the
  entry's own domain, without a link; an entry without a domain reads "a
  deleted website";
- a repeat reads "312 times, since 8:42 AM", with the date when the run
  began on another day; changes a login had not listed are a quiet line
  under its next entry;
- "Refused" for 401 and 403, "Failed" for any other error, with the
  status, route and ids under Technical details;
- an operation the page has no sentence for shows by its method and path;
- the search and "Only what failed"; no match says so;
- when the record cannot be read (403, 503, no answer) the page says what
  happened, why and what to do, and the recovery checkpoints below still
  show;
- a customer and an admin viewing as a customer are offered no Activity
  page and ask its route for nothing;
- long names (a 191-letter login, a 128-letter database) wrap and nothing
  overflows.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `activity-admin-1440.png` and `activity-admin-390.png`: the top of the
  page; the picture is cut below the first rows, the page goes on.
- `activity-long-entry-390.png`: Technical details open on a long entry.
- `activity-end-1440.png`: the end of the record.
- `activity-only-failed-1440.png`: the top of the page, cut the same way.
- `activity-read-503-390.png`: the record could not be read.

Changed at integration:

- handlers add the facts an address does not hold: the website's or
  account's domain, the state asked for, and what a create made. Before
  that, suspend and resume read the same and a create named nothing;
- six routes only start a job (creating a website, a backup, a restore, a
  restore test, a cPanel backup file); their sentences said the job was
  done and now say it was started;
- a customer's login refills one line a minute, where the unit had one
  every ten seconds;
- the panel waits up to two seconds at a stop for the queue to be
  written.

Not run: the dev VM and its QA scripts, the real `sifruno` binary and
root broker, the page against a record a real server wrote, a restart
with changes in flight, dark theme, right-to-left layout and a screen
reader.

For the maintainer:

- the request gate's part is commit "api: record who changed what, and
  read it on GET /api/v1/activity (needs human review)": the watch block
  runs before the customer table, and the principal is noted in `admit`
  and in `customerScope`, so a change the table refuses is still recorded
  with who asked. Two more commits marked "needs human review" change
  what an entry may hold;
- this is a record for the admin, not a tamper-proof log: root, or
  anything that runs as the panel's user, can change or delete the files;
- it is bounded. The newest 5,000 to 10,000 lines are kept. One
  customer's login that makes different changes on purpose can write 300
  lines and then 1,440 a day, so it needs more than three days to push
  5,000 lines of other changes out; the count of what was not listed
  shows that it happened;
- an entry says a change was made and how it ended, not what it changed:
  no setting's old or new value, no file name;
- every admin session and API token is "local-operator". Which token made
  a change, per-admin names, and the remote address need
  `internal/operator` and are not part of this change. "Created a
  customer login" names nobody for the same reason;
- sign-ins, failed sign-ins and reads are not recorded;
- changes made outside the panel's API (the frozen WHM-compatible API,
  the command line, the broker's own jobs) are not recorded;
- there is no filter by website or by customer yet, and no link from a
  website's page to its changes.
