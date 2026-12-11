# A move's page: the error once, the action under it, Steps and notes folded (ux-nav-search, u03)

What was run: `npm run panel:build`, `vite preview` on 127.0.0.1 from
`web/`, then `node move-page-proof.mjs <origin> <out-dir> <before|after>`.
The script answers every `/api/` request in the browser with synthetic JSON
in the shapes the panel's parsers accept. No panel server, root broker or
dev VM is involved.

It ran three times:

- on the unit's base (`e08b136`), in `before` mode, which records and never
  fails: `before-transcript.txt`, 79 PASS, 64 FAIL. The FAIL lines are the
  checks the unit was written to pass.
- on the unit's own build: `unit-transcript.txt`, 181 PASS, 0 FAIL.
- on this branch (the sidebar unit, the customer Home unit, main's Updates
  page and this unit together): `integrated-transcript.txt`, 181 PASS,
  0 FAIL. `integrated-measures.json` holds its measures and
  `before-measures.json` the base's.

The checks cover, at 390 and 1440 px, a move that is running, stopped at
its first step, stopped at the database step, finished with notes and
waiting for Cutover, and the two wizards (another Linux server, a cPanel
backup file):

- the old server's name sits on one line in the route, cut with an
  ellipsis, with the whole name in its title and beside Steps (before: 4
  lines at 390 px and 2 at 1440 px, in monospace);
- a stopped move's error card says its heading once: when the body's first
  sentence says the heading again, the body starts at the detail. "Next
  step" stays, and Technical details names the step once;
- "Start a new move" is inside the error card, under Next step. At 390 px
  its lower edge is at 691 px, inside the first screen (before: 282 px,
  above the route and the error);
- Steps shows the failed step, or the running one, with "Steps (stopped at
  step 1 of 10)" and a "Show all 10 steps" button (before: "9 of 10 steps
  done" for a move that stopped at step 1);
- "Check before Cutover" groups the notes and the differing tables as
  Databases, Domains, Web server rules, PHP, Cron jobs, Files and links
  and Other notes, each with its count; Databases is open and the others
  are closed. A finished move with notes is 1700 px tall at 390 px
  (before: 2048 px);
- the wizards' "What will not move" lists stay folded and group the same
  way inside;
- a customer is not shown a move's page;
- nothing overflows the page in any state, with all steps and all groups
  open too, and each page sends only reads.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `failed-source-390.png`: a move stopped at its first step, on a phone.
- `failed-source-390-steps-open.png`: the same with all 10 steps shown.
- `finished-notes-1440.png`: a copied move with "Check before Cutover"
  grouped by part.
- `server-choose-390-not-carried-open.png`: the server wizard with "What
  will not move" opened.

How a note finds its group: a job's notes are plain text, so the page
reads the part from the words the server uses for each kind of note
(`notePart` in `web/src/lib/move-page.ts`, tested against today's Go
wordings). A note it does not recognise goes under "Other notes"; none is
dropped.

How the repeated sentence is found: `problemBody` drops the body's first
sentence when at least three quarters of its words, small words aside,
are in the heading. A first sentence that adds one new word to an
otherwise repeated heading would be dropped with it. The tests keep a
list of bodies that add to their heading and must stay whole
(`web/src/lib/move-page.test.mjs`); whether every text the server sends
for a stopped move is on that list was not checked.

Not run: the dev VM and its QA scripts, a real broker, a real cPanel
backup file, and `go test` for this unit (it changes no Go). Dark theme,
right-to-left layout, a screen reader and the Tab order were not checked
in a browser. The older journey spec
`docs/proofs/ux-moves/journeys/after-failed.json` expects the first Tab
from the title to reach "Start a new move"; Technical details now comes
first, and that journey was not run again.

Open questions for the maintainer:

- Should a job's notes carry their part from the server, so the page does
  not have to read it from the wording? That is a Go and API change.
- The Go step title "Copy the scheduled jobs" differs from the glossary's
  "Cron job". It was left as it is.
