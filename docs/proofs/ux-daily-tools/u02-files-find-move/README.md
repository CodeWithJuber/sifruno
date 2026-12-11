# Find in a folder and move to another folder (ux-daily-tools, u02)

What was run: `npm run panel:build`, `vite preview` on 127.0.0.1 from
`web/`, then
`node files-find-move-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic JSON
in the shapes the panel's parsers accept. No panel server, root broker or
dev VM is involved, so no file was moved on a disk.

It ran twice:

- on the unit's own build: `unit-transcript.txt`, 217 passed, 0 failed
  (after two earlier runs, 215/2 and 216/1, whose failures were fixed:
  Rename was offered without the rename route, and focus after opening a
  folder at 390 px);
- on this branch, with the other two units and the root's changes:
  `integrated-transcript.txt`, 225 passed, 0 failed. (The first run on
  this branch gave 221 passed, 4 failed: the new check below expected
  "1 of 340 match" where the page rightly says "1 of 340 matches". The
  check was corrected and the whole script rerun.)

The script changed at integration in one place: the folder's list gained
one file with a 200-letter name, and two checks that a pattern with five
`*` answers at once on it. As first written, the filter turned a pattern
into a regular expression; in Node, one 200-letter name took 0.4 s with
three `*`, 19 s with four, and did not end with five. The filter now
matches `*` and `?` in one pass (`wildcardMatch` in
`web/src/lib/files-find.ts`, with two unit tests).

The checks cover, at 390 and 1440 px, as an admin and as a customer:

- "Find in this folder" filters the list as you type, without a request;
  it ignores letter case and accents, takes `*` and `?`, and says "N of
  M match";
- nothing found says so and offers to clear the search; a folder too
  large to list in full says the search covers only the entries shown;
- the count is announced once typing stops; Escape clears the search;
- "Move" on a file or folder opens a form that browses the website's
  folders or takes a typed path, names where the entry will go, and
  refuses the folder it is already in and a folder inside itself;
- the move sends `POST …/files/rename` with exactly `path` and `to` and
  the CSRF header; afterwards the entry is gone from the list and a
  status line links to the folder it went to;
- a name already taken there is shown before anything is sent; a
  server refusal and a typed path the server would refuse each say what
  happened, why and what to do; moving out of `public_html` says the
  website no longer serves the file;
- Rename and Move are offered only to a login that may call the rename
  route;
- nothing overflows the page or the form.

What the server does with the request was read in the code, not run:
`internal/api/website_files.go` takes a `to` in another folder of the same
website, and `internal/sitefiles/serve_linux.go` renames with
`renameat2(RENAME_NOREPLACE)`, so an existing name is never replaced.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `find-count-customer-390.png`: the search with its count.
- `find-empty-customer-390.png`: nothing found.
- `find-truncated-customer-390.png`: a folder too large to list in full.
- `move-browsing-customer-390.png`, `move-browsing-admin-1440.png`: the
  Move form.
- `move-done-customer-390.png`: after a move, with the link to the folder.
- `move-clash-customer-390.png`: a name already taken there.
- `move-refusal-admin-390.png`: a refused move.

Left open:

- Delete and Permissions are not hidden from a login that may not call
  their routes (Rename and Move are).
- The search is not kept in the address, so a reload clears it.
- One entry moves at a time.

Not run: the dev VM and its QA scripts, a real panel server or broker, a
real move on a disk, dark theme, right-to-left layout and a screen reader.
