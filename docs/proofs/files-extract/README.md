# Extract an archive on a website's Files page (files-extract)

Decision D-0012 in `.forge/decisions.md`. Panel study gap 11 says
"uploading a site as a ZIP is the normal way in". cPanel's File Manager,
CyberPanel and the others all offer Extract.

## What a person sees

- **The menu.** In Files, a `.zip`, `.tar`, `.tar.gz` or `.tgz` row
  offers "Extract…" first in its menu. It shows only when the folder can
  be changed and the login may use the extract route.
- **The dialog.** It asks where to put the files:
  - a new folder next to the archive, named after it (`shop.zip` becomes
    `shop`, or `shop-2` when `shop` is taken);
  - or the folder the archive is in, where "Replace files that are
    already there" can be ticked.

  It also says that links and devices are never extracted, and that a
  refused or failed extract keeps nothing.
- **While it works.** The dialog says so and cannot be closed.
- **When it ends.** One line says what happened, for example "Extracted
  214 files and 31 folders into /public_html/shop. 2 links were not
  extracted."
- **A refusal.** The line gives the server's own sentence (what
  happened, why, what to do next), with the code under Technical
  details. After the website's own permissions kept files out, it says
  to extract into the same folder again with "Replace files that are
  already there" ticked.

## How it works

The work is done by the per-site file helper, `internal/sitefiles`. It
runs as the website's own user, never as root, and opens every path one
name at a time from the home, following no link.

**What it writes.**
- Files (0644, or 0755 when marked executable) and folders (0755).
- Never a link, device, pipe, setuid, setgid or sticky bit. Those
  entries are skipped and counted.

**What it refuses before anything is written:**
- an entry that would leave the folder;
- a link in the way;
- files or folders for the web server's working folder, which Files
  already shows as locked;
- more than 100,000 entries, or names over 32 MiB in all;
- a file over 1 GiB, more than 4 GiB in all, or a packing ratio over
  200 past 16 MiB;
- a damaged or encrypted archive;
- too little free space;
- a folder that gets a new name or a replaced file but that the
  website's user cannot write.

**No half-written extract.** It unpacks into a hidden folder and moves
it into place. A failure part-way leaves nothing.

**The broker.** It passes one more request shape to the same helper (no
new root action). It treats an extract as a change of the website's
files: refused for a suspended account, counted against the account's
running file operations, and limited to 15 minutes.

**New `.htaccess` files.** On a live website an extract asks the
`.htaccess` watcher for one restart, because the watcher does not see a
`.htaccess` that comes in inside a folder. It asks when the extract
succeeded, failed part-way, or its helper died. A refusal the broker read
whole asks for none, since a refusal comes before anything is put in
place. The restart is logged as a request from the broker.

**The API.** `POST /api/v1/websites/sites/{account_id}/files/extract`
takes `path`, `to` and `overwrite`.
- An API token may not use it.
- A customer reaches it only for a website of its own.

### Needs human review

| Area | Commits |
| --- | --- |
| Root broker | `e443d4a` (the broker passes the extract), `fc5d8a0` and `eba85d8` (the `.htaccess` wake), `3419f14` (the restart is logged as a request) |
| Permissions | `a153c6d` (the customer route table) |

## Evidence

All of this ran in the cloud container, not on the AlmaLinux 9 dev VM
(`umask 022`, `GOTOOLCHAIN=go1.27.1`, Go tests with
`-skip 'TestRootOnly|TestNative'`).

### The helper, live

A throwaway Linux user ran the real `sifruno-files` helper on real
archives in a real home.
- In `live-helper.txt` the user was `sfx-proof`.
- In `live-helper-fixes.txt` it was `sfrv2a`; that run also ran the
  previous round's helper on the same cases.

In every case, "hidden folders left" is 0. `$WORK` stands for the run's
work folder.

| Case | Answer | File |
| --- | --- | --- |
| The helper started as root | Refused, exit 2 | `live-helper.txt` |
| A website zip into a new folder | 6 files, 4 folders. The setuid bit is dropped. A link is skipped and counted | `live-helper.txt` |
| A `.tar.gz` into its own folder | 3 files. Links, a hard link and a device are skipped. A setuid file is written as 0755 | `live-helper.txt` |
| Zip slip (`../../outside.txt`) and an absolute path | `unsafe_entry`; nothing written anywhere | `live-helper.txt` |
| The destination replaced by a link | `is_link`; nothing written through it | `live-helper.txt` |
| 100,001 entries | `too_many` | `live-helper.txt` |
| A file already there | `exists` without replacing, nothing written. With replacing on, replaced and its mode kept | `live-helper.txt` |
| A read-only folder that would get a new name | `permission` | `live-helper-fixes.txt` |
| A read-only folder the archive only passes through | The previous helper refused with `permission`. This one extracts `c.txt` | `live-helper-fixes.txt` |
| A file already there in a read-only folder | `exists` without replacing; `permission` with it; the file is unchanged | `live-helper-fixes.txt` |
| The destination itself read-only | `permission` | `live-helper-fixes.txt` |
| Files for the web server's working folder | `locked`; nothing written | `live-helper-fixes.txt` |
| A tar of 600 names of 1 MiB | `too_many` at 55 to 63 MiB resident | `live-helper-fixes.txt` |
| A zip of 625,113 entries (directory just under 32 MiB) | `too_many` at 134 to 140 MiB resident | `live-helper-fixes.txt` |
| A tmpfs mounted without a size | The previous helper refused with `no_space`. This one extracts 4 files and 6 folders | `live-helper-fixes.txt` |
| An ordinary site archive | Extracted | `live-helper-fixes.txt` |

The memory figures are the peak resident memory of the helper process.
Two runs of each archive gave the two ends of each range. That is about
half of the smallest account memory (256 MiB). A helper ended for memory
at that stage has written nothing yet.

### Tests

- **Written to fail first.** Each review finding has a test that failed
  on the code before its fix and passes now:
  - the write-permission check;
  - a disk that reports no size;
  - the wake when the helper dies (0 wakes before);
  - the restart's log line;
  - the leftover and wording tests;
  - the panel's denied line.
- **As an ordinary user.** The sitefiles tests also ran as an
  unprivileged throwaway user, as CI does: 49 passed, 0 failed, 0
  skipped.

### The page in a browser

`extract-proof.mjs` drives the built panel in Chromium for an admin and
a customer, at 1440 and 390 px. It gives the page stand-in API answers
in the shapes the panel reads. Every refusal's words are read from
`internal/api/website_files.go`.

The screenshots here:

| Screenshot | What it shows |
| --- | --- |
| `action-admin-1440.png` | The row's menu with "Extract…" |
| `dialog-customer-390.png` | Where to extract, on a phone |
| `dialog-here-admin-1440.png` | "This folder", with the replace tick |
| `progress-admin-1440.png` | While it works |
| `denied-customer-390.png` | Files kept out by the website's own permissions |
| `refusal-permission-admin-1440.png` | A refusal, with the code under Technical details |

### Root's checks on the merged branch

Root ran these on `bf309b8`, after merging `main` (`207a00f`, then
`e2c5326`), with the changelog entry in place:

| Check | Result |
| --- | --- |
| typecheck | exit 0 |
| the panel's node tests | 906 passed, 0 failed |
| the scripts' tests | 99 passed, 0 failed |
| the public-repo guard | exit 0 |
| `git diff --check` | exit 0 |
| `go vet ./...` | exit 0 |
| the Go tests (`-skip 'TestRootOnly\|TestNative'`, `umask 022`) | 62 packages ok, 0 failed |
| the build | exit 0 |
| the Python checks | exit 0 |
| the browser proof (`browser-proof.txt`) | 231 passed, 0 failed |

After one more merge of `main` (`746c97c`, as `19ccc68`), root ran the
same checks again except the browser proof: every one exited 0; the
panel's node tests 947 passed, 0 failed; the scripts' tests 117 passed,
0 failed; the Go tests 62 packages ok. That merge changed modules the
Files page imports (`WebsitesPage.tsx`, `lib/websites-api.ts`,
`websites/state.ts`, for the moves list), so the browser proof runs
again on it; its result is in the pull request.

To run the browser proof: build the panel (`npm run -s panel:build`),
serve `web/` with `vite preview`, then
`node extract-proof.mjs <origin> <screenshot folder> <worktree>`.

## Not run, and not in this change

- **The AlmaLinux 9 dev VM.** Nothing ran there. The helper ran in the
  container as a throwaway user. The broker and the panel API ran in
  their tests.
- **A real panel server and broker in the browser proof.** The page got
  stand-in answers.
- **Not built.** Compress and Copy to, which D-0012 deferred, and `.rar`
  or `.7z` archives.
- **Memory.** The helper's memory before `too_many` is bounded only by
  the 32 MiB of names, and Go's zip reader keeps about 200 bytes for each
  entry it reads. Lowering the bound would refuse real sites.
- **The free-space check.** It reserves nothing. Several extracts at once
  may together fill the disk. Each one the disk fills under ends as
  `no_space` and removes its hidden folder.
- **A hidden folder can stay.** If the destination is made read-only
  while an extract runs, an empty hidden folder
  (`.sifruno-<random>.tmp`) can stay in it. Delete removes it once the
  folder is writable again.
