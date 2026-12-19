# Copy to on a website's Files page (files-copy)

Branch `claude/files-copy`, cut from `main` at 754cc656. It is built the
way Compress was: the same helper, limits and refusal style.

## What a person sees

- **The menu.** A file's or folder's menu in Files offers "Copy to…"
  right after "Move…". A link, a device and anything in `.lsns` offer no
  Copy. It shows only where the folder can be changed and the login may
  use the copy route.
- **The selection bar.** With entries ticked, "Copy…" sits beside
  "Move…".
- **The dialog.** It is Move's folder picker: open folders, or type a
  path, then "Copy here". Before anything is sent it says what a copy
  does: the original stays, links and devices are left out, permissions
  are kept without setuid, setgid or sticky bits, and a copy that cannot
  finish leaves nothing. It also checks what the panel can know:
  - the same folder ("Choose another folder");
  - a locked folder;
  - more than 1,000 names, or 32 KiB of names;
  - a folder into itself;
  - `.lsns` copied out of the home or into it;
  - names the destination already has. These are listed, and "Leave it
    out" drops them.
- **While it copies.** The dialog says so and stays open.
- **When it ends.** One line says what was copied, its size and what was
  left out, for example "Copied 3 files and 1 folder (4 KiB) into
  /backup. 1 link was left out." When nothing was left out, the line
  links to the destination.
- **A refusal.** The line gives the server's own sentence, with the code
  under Technical details. A taken name is named: "Nothing was copied
  and nothing was replaced: "index.php" is already in the folder you
  chose…"

## How it works

- **Helper** (`internal/sitefiles`, `OpCopy`). It runs as the website's
  user and opens every path one name at a time, following no link. It
  refuses a taken top-level name before writing anything. Links inside
  are skipped and counted, and so are devices, pipes and sockets.
  Permissions are kept minus setuid, setgid and sticky.

  It uses Compress's two walks and limits: 100,000 entries, 4 GiB,
  32 MiB of names, 13 minutes, and a free-space check first. It writes
  into a hidden folder, then renames each name into place with
  `RENAME_NOREPLACE`. On any failure (quota, full disk, a limit, a name
  appearing meanwhile, a file changing between walks), it removes what
  it placed and the hidden folder.
- **Validation** (`sitefiles.Validate`, `validCopy`). It refuses, before
  any file work:
  - the same folder, or a folder into itself;
  - no names, or names that are not single names or are given twice;
  - the bounds;
  - anything reading or writing the home's `.lsns` (`CopyLocked`). That
    includes a folder named `.lsns` copied into the home from a
    subfolder.

  The helper checks `CopyLocked` again.
- **Broker.** The broker passes copy as a file change (refused when
  suspended or installing, counted, 15-minute limit, 256 KiB body). It
  wakes the `.htaccess` watcher whenever the helper ran, refusals
  included, because copy places folders by renaming.
- **API.** `POST /api/v1/websites/sites/{account_id}/files/copy` takes
  exactly `{path, names, to}`, with Compress's body rules. It checks the
  same rules first, so a bad request never reaches the account service.
  It waits on the transfer limit, and API tokens are refused. A
  customer may copy within their own website (`ownWebsite`).

## Choices made (safer option taken)

- **Same-folder copy is refused.** No existing "name copy" pattern was
  found in the code, so there is no duplicate-in-place.
- **The taken name is found by the API.** After the helper answers
  `exists`, the API reads the destination's list and names the first
  ticked name it shows. The root broker and helper error format stay
  unchanged. If the list cannot be read, the general "a ticked name is
  already there" sentence is used.
- **The watcher wakes on every copy whose helper ran.** It wakes even on
  a refusal, because a copy refused after placing some names has
  renamed folders in and out.

## Evidence (checks run, with output counts)

Go, in `golang:1.27.1`, `umask 022`, from the worktree root:

- `go vet ./internal/sitefiles/ ./internal/hostaccounts/ ./internal/api/`
  printed nothing.
- `go test -count=1 -v` on the same three packages, as root:
  - 905 PASS, 7 FAIL, 18 SKIP;
  - `sitefiles` ok and `api` ok;
  - the 7 failures are all in `hostaccounts`, all `TestRootOnly*`
    (useradd, fanotify);
  - the same 7 fail on base commit 754cc656 in the same container.
- `go test -count=1 -v ./internal/sitefiles/` as an unprivileged user:
  88 PASS, 0 FAIL, 0 SKIP. That includes the 13 copy tests,
  `TestCopyRefusesWhatTheUserCannotRead` among them (it skips as root),
  and the 3 copy protocol tests.
- The copy tests in `hostaccounts` (`TestFilesCopyThroughTheBroker`,
  `TestFilesCopyWakesTheWatcher`, `TestFilesCopyClient`) and in `api`
  (`TestWebsiteFilesCopyNames`, `TestWebsiteFilesCopyWordsFitEveryCause`,
  `TestWebsiteFilesCopyForACustomer`) pass.
  `TestCustomerRouteTableCoversEveryRoute` passes.
- `gofmt -l` on the three packages printed nothing.

Web:

- `tsc --noEmit` (web) exited 0. `npm --prefix web run build` built
  (host Node 26, macOS).
- `node --test web/src/lib/*.test.mjs scripts/*.test.mjs lab/*/*.test.mjs`
  in `node:24.19.0`: 1156 tests, 1152 pass, 4 fail. None of the 4 is in
  the code this branch changed:
  - 3 are in `lab/*-guest/contract.test.mjs`, and fail the same way on
    754cc656;
  - 1 is `web/src/lib/panel-words.test.mjs`, which cannot load
    rolldown's macOS-only native binding in the Linux container. On the
    host its glossary test ("the sentences a person reads use the
    glossary's words") passes. Its 2 other tests fail there only because
    Node 26 refuses `stripTypeScriptTypes` mode `transform`.
- The copy tests (`files-copy.test.mjs`, the copy tests in
  `files-api.test.mjs`, `files-select.test.mjs` and
  `activity-words.test.mjs`) pass in `node:24.19.0`.
- `node scripts/brand-check.mjs` exited 0. `git diff --check 754cc656`
  was clean.

Browser, `copy-proof.mjs`:

- It runs against the built panel served by `vite preview`, with
  stand-in API answers in the browser (no panel server, broker or
  helper).
- It drove headless Chromium (Playwright's cached
  chrome-headless-shell 1243) as admin and customer at 1440 and 390 px,
  plus a customer without the copy route: 70 passed, 0 failed, 0 page
  errors (`browser-proof.txt`).
- It checks:
  - where the menu item and the bar button sit;
  - the dialog's checks, the summary, and fit at 390 px;
  - the busy state, and that Escape does not close the dialog;
  - the exact request body and the CSRF token;
  - the result line, "Leave it out", and the server's refusal with
    Technical details;
  - no sideways scroll, and keyboard opening from the bar's Copy
    button.
- Screenshots: `dialog-customer-390.png`,
  `dialog-same-folder-admin-390.png`, `refusal-admin-390.png`,
  `done-customer-390.png`, `server-refusal-customer-390.png`,
  `dialog-admin-1440.png`, `progress-admin-1440.png`,
  `server-refusal-admin-1440.png`.

## Inference (not shown by the checks above)

- The free-space, quota and time-limit paths are tested with the
  helper's test seams (a fake `fstatfs`, an `ENOSPC`/`EDQUOT` writer, a
  short clock), not on a filled disk.
- That the real panel shows the same screens assumes the stand-in
  answers match the server's. They were built from
  `internal/api/website_files.go`, and the taken-name sentence is read
  from it.

## Not run

- **The AlmaLinux 9 dev VM** (`scripts/devvm/README.md`): the slice has
  not run end to end with the real broker, helper and OpenLiteSpeed, so
  it is not done by AGENTS.md's rule. There is also no live browser
  proof against a running panel.
- The `TestRootOnly*` broker tests, which need a real host.
- The UI build under the pinned Node 24.19.0 on Linux (it ran on host
  Node 26).

## Open item found on the way

- **Rename into `.lsns` is refused by the API, not the helper.** The
  check is `lockedFile` in `internal/api/website_files.go`, covered by
  `website_files_test.go` "move a file into .lsns" and "rename a folder
  to it". `sitefiles.Validate` and the helper's rename do not refuse it,
  so it has no defence in depth.
- **Mkdir, write, upload and delete are the same.** Their `.lsns` checks
  are API-only.
- **Extract and compress are covered.** Extract refuses `.lsns` entries
  in the helper (`lockedAt`). Compress refuses a `.lsns` source in the
  helper and writes only beside its source.
- This was reported to the lead and left for a separate change.
