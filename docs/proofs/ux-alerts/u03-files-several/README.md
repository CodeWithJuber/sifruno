# Files: several entries at once, only what the login may do, the search in the address (ux-alerts, u03)

Two kinds of proof.

**The rules, in node tests** (`web/src/lib/files-select.test.mjs`), run
with `node --test web/src/lib/*.test.mjs`: which entries get a tick box,
what a move of several is refused for before anything is sent (the same
folder, a locked folder, a selected folder as the destination, a name
already there), the delete question, the progress line, which failures
stop the rest, the report's sentence for every outcome, the line that
says what a login cannot do (with and without the host's name), and the
search read from and written to the address. One test holds every route
the page gates to the server's customer table.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node files-several-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic
JSON. The rename and delete routes answer as `internal/api/website_files.go`
does (the same bodies and the server's own sentences for 403, 404 and
409). No panel server, root broker or dev VM is involved, and no real
file was moved or deleted.

It ran twice:

- on the unit's own build: `unit-transcript.txt`, 351 passed, 0 failed.
  That was run 4. Runs 1 to 3 had 9, 3 and 1 failures: focus was not on
  Close when a run ended, clearing 3,000 ticks took over 600 ms, the
  script measured the tick box's hidden input as sticking out of the bar,
  the count of ticked matches was read too early, and in run 3 the 500
  drawn rows took 1,108 ms to show their ticks against the one-second
  limit;
- on this branch, with the other two units and the root's changes, and
  with the checks added at integration (below):
  `integrated-transcript.txt`, 367 passed, 0 failed.

The checks cover, as an admin and as a customer, at 390 and 1440 px:

- every entry that can be moved or deleted has a tick box; the box above
  the list ticks everything shown, or only the matches while a search is
  typed, and says how many; the selection is announced;
- Move asks for the destination once, says what will happen, and names
  an entry that cannot go there before anything is sent, with "Leave it
  out"; Delete asks once, with how many files and folders and the first
  five names, and Cancel has focus;
- the run sends one request per entry, in the list's order, one after
  another, with the bodies the handlers take; the progress names the
  entry; Stop finishes the one being sent and leaves the rest;
- the report: all done; one refused by the server (named, with why, the
  next step, and the HTTP status under Technical details) while the
  others are still tried; stopped; a lost connection, which stops the
  rest and says the change may still finish; the entries not done can be
  ticked again with one button;
- a clash only the server knew of is reported and nothing is replaced;
- a login without Delete has no Delete in the menu or the bar; one
  without Upload has no Upload; a read-only login has no tick boxes, no
  menus and no Save, and can still find, read and download; each is told
  so in one line;
- the search goes into the address beside the folder, survives a reload,
  is emptied by opening another folder, comes back with Back, and is not
  carried to another website by the switcher;
- with 3,000 entries the bar answers a tick of all within 300 ms and the
  500 rows drawn follow within a second (a limit on time, so it depends
  on how busy the machine is);
- the whole move of three entries by keyboard alone, with focus on Close
  at the end and back on the bar after closing;
- nothing overflows the page, the bar, the dialogs or the report, also
  with 150-letter names.

Added at integration:

- after a run that left entries behind, the status line shows a warning
  mark and not the mark for done; after a run that did all of them it
  shows the mark for done;
- a read-only login whose host has a name reads "Only HostLelo (your
  host) can change what your login may do.";
- in the keyboard path the destination folder's list is made 1.2 s late:
  Move here is not usable meanwhile, and focus is still on it when the
  list arrives.

The first run on this branch stopped in the keyboard path at 1440 px
(178 checks passed, none failed, then a 20-second wait ran out), before
anything at 390 px had run. Three runs of the keyboard path alone
followed, and one of them stopped the same way. Its printout showed why:
the script pressed Enter on Move here before the folder's list had
arrived, when the button was not usable yet, and when the list arrived
focus was on the folder "2025", not on Move here. The page took focus
away from a control the person had chosen. That is fixed (below), and the
script now makes the list late on purpose and checks where focus is.

The earlier proof of Find and Move for one entry
(`../../ux-daily-tools/u02-files-find-move/files-find-move-proof.mjs`)
was run again on this branch: 225 passed, 0 failed. Its transcript and
those of the other earlier proofs are in `../regressions/`.

Screenshots (deviceScaleFactor 2, the screen as it was), from the run on
this branch:

- `bar-customer-390.png`: three ticked on a phone.
- `bar-admin-1440.png`: the same on a wide screen.
- `move-clash-customer-390.png`: a name already there, before anything
  is sent.
- `progress-customer-390.png`: a run with Stop.
- `report-failure-customer-390.png`: one refused, two moved.
- `delete-question-customer-390.png`: the question for 109 files.
- `read-only-390.png`: a login that may only look.

Changed at integration:

- the page's sentences for a customer name the host when a name is set;
- the status line after a run that did not do everything has a warning
  mark; it had the green tick;
- a tick works out the next selection outside React's state updater, so
  its announcement is made once;
- the shading of a ticked row follows the tick box's `data-slot`, not a
  test id;
- in the Move form, focus that the person has put on Move here, Cancel or
  the path field while a folder is being read stays there when its list
  arrives. This form came with the batch before; a move of one entry
  behaves the same.

Not run: the dev VM and its QA scripts, the real `sifruno` binary and
root broker (so no real file was moved or deleted by a run), a touch
screen, dark theme, right-to-left layout and a screen reader.

For the maintainer:

- there is no new route. Each entry is its own request to the existing
  rename or delete route, one after another; moving thousands this way is
  slow, and a route that takes several entries would be a separate,
  server-side change;
- "Select all" ticks every entry the list holds for the folder or the
  search, including those past the first 500 drawn; the label and the
  questions give the number;
- on a 390 px screen the bar with a selection takes three lines (the
  count, Move and Delete, Clear);
- today's customer table opens every file route to a customer, so the
  line about what a login cannot do appears only when that table changes.
