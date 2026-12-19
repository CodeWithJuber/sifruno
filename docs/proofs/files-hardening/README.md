# Files helper hardening (files-hardening)

Branch `claude/files-hardening`, stacked on `claude/files-copy` at
bd7384db. Two fixes to the unprivileged files helper
(`internal/sitefiles`, which runs as the website's user). No root broker
code changed.

## 1. The helper refuses every change to the home's `.lsns`

Before: rename, mkdir, write, upload, delete and mode refused the home's
`.lsns` (OpenLiteSpeed's working folder) only in the panel API
(`lockedFile` in `internal/api/website_files.go`). Only extract,
compress and copy refused it in the helper.

Now `sitefiles.Validate` refuses, after the field checks, a request that
would change the home's `.lsns` (`lockedChange`, using `Locked`):

| Operation | Refused when |
| --- | --- |
| write, upload, mkdir, delete, mode | `path` is `.lsns` or inside it |
| rename (Move) | `path` or `to` is `.lsns` or inside it |
| list, read, download, access | never (reads are unchanged) |
| extract, compress, copy | unchanged: their own checks still apply |

- It answers with the `errLocked` error. `ParseRequest` now returns
  `Validate`'s own error, and `Serve` answers the existing `locked` code
  for it and `invalid` for every other refusal.
- A request that is invalid anyway (for example mode `4755` on `.lsns`)
  is still `invalid`.
- `public_html/.lsns` and `.lsns-old` are ordinary names.
- **Broker side effect.** The root broker's `validFileCall`
  (`internal/hostaccounts/files.go`) calls the same `Validate`. It now
  refuses these requests as `ErrInvalid` before it runs the helper. No
  broker code changed. A copy that touches `.lsns` was already refused
  this way. The panel refuses all of these earlier still, with its own
  `.lsns` message.

## 2. `renameNoReplace` fails closed

Before: where `renameat2(RENAME_NOREPLACE)` answered `EINVAL` (the
filesystem lacks the flag) or `ENOSYS` (the kernel lacks the call), the
helper checked the new name with `fstatat` and then called `renameat`.
A name another process made between the two calls was replaced.

Now it returns `errNoReplace`, and `errorCode` answers `unsupported`.
`renameat2` is a package variable (like the existing `fstatfs` and
`writeTo` seams), so a test can play the part of such a filesystem.

How each caller handles it:

- **Rename** (`serve_linux.go`): answers `unsupported`; nothing moved.
- **Compress** (`compress_linux.go`): answers `unsupported` and removes
  its temporary `.zip`.
- **Copy** (`copy_linux.go`, `place`): answers `unsupported` and removes
  what it wrote, the hidden folder included.
- **Extract into a new folder** (`extract_linux.go`, `commit`): answers
  `unsupported` and removes the hidden folder.
- **Extract into an existing folder** (`merge`): counts each top-level
  name it could not move as `not_placed`, replaces nothing, and removes
  the rest.

The panel's sentence for `unsupported` (`fileErrorText`) is shared by
rename, extract, compress and copy. It now names both causes (a move
between two disks; a filesystem that cannot rename without the risk of
replacing a file), says nothing was replaced, and says to ask whoever
runs the server if it keeps happening.

## Evidence (checks run)

All in `golang:1.27.1` under colima Docker, `umask 022`, from the
worktree root, on the final tree (commits ab3adccc and 16a6e16f).

**Test first (red, then green):**

- Before the fix, `TestValidateRefusesChangesInTheLockedFolder` did not
  build (`undefined: errLocked`).
- After adding only the `renameat2` seam,
  `TestRenameRefusesWithoutNoReplace` failed for both `EINVAL` and
  `ENOSYS`: the old fallback renamed `a.txt` to `b.txt` instead of
  answering `unsupported`.
- `TestWebsiteFilesUnsupportedNamesBothCauses` failed on the old
  sentence, on 3 of its 4 phrases.
- All three pass after their fix.

**As an unprivileged user (`--user 1000:1000`):**

- `GOCACHE=/tmp/cache`, because the shared cache volume holds root-owned
  entries.
- `go vet ./internal/sitefiles/ ./internal/api/` printed nothing.
- `gofmt -l internal/sitefiles internal/api` printed nothing.
- `go test -count=1 -v`, per package (top-level tests):

  | Package | PASS | FAIL | SKIP |
  | --- | --- | --- | --- |
  | `sitefiles` | 91 | 0 | 0 |
  | `api` | 273 | 0 | 0 |
  | `hostaccounts` | 543 | 0 | 27 |

**As root:**

- `go vet ./internal/sitefiles/ ./internal/api/` printed nothing.
- `go test -count=1 -v`, per package:

  | Package | PASS | FAIL | SKIP |
  | --- | --- | --- | --- |
  | `sitefiles` | 83 | 0 | 8 |
  | `api` | 273 | 0 | 0 |
  | `hostaccounts` | 553 | 7 | 10 |

  The 8 `sitefiles` skips are permission tests, which skip as root.
- The 7 `hostaccounts` failures are all `TestRootOnly*`:
  `HtaccessWatchRestartsOnceForAWrite`, `EndProcessesTakesOnlyTheAccount`,
  `RecoverCreateAdoptsUseraddHome`, `AbandonCreate`,
  `DeleteFinishesAfterUserdel`, `FinishDelete` and
  `PlanSkipsATrashedUID`. They fail with "native account service
  unavailable" or "operation not permitted". The same 7 fail on base
  bd7384db in the same container: the tree was reverted with
  `git apply -R` and `errLocked` was absent.

**New tests:**

- `TestValidateRefusesChangesInTheLockedFolder` (protocol). Covers each
  of write, upload, mkdir, delete, mode, rename-from and rename-to for
  `.lsns`, `.lsns/tmp` and `.lsns/tmp/sess_1`, through both `Validate`
  and `ParseRequest`. It also checks that reads of `.lsns` and every op
  on `public_html/.lsns` are accepted.
- `TestServeAnswersLockedForChangesInTheLockedFolder` (Serve). Checks
  that the answer is `locked` and that the file, its mode and the source
  of a rename are unchanged. List still works, and mkdir
  `public_html/.lsns` succeeds.
- `TestRenameRefusesWithoutNoReplace` (Serve, `EINVAL` and `ENOSYS`).
  Covers rename, compress, copy, extract into a new folder
  (`unsupported`) and extract into an existing folder (`not_placed: 9`).
  The whole tree is compared afterwards: no zip, no copy, no hidden
  folder, no temporary file.
- `TestWebsiteFilesExplainTheAccountService` (api) gained a `locked` row.
  A helper answer of `locked` on mkdir gives 409 with the panel's
  `.lsns` message (`filesLsns`).
- `TestWebsiteFilesUnsupportedNamesBothCauses` (api).

**Repository:** `git diff --check bd7384db` was clean.

## Inference (not shown by the checks above)

- No real filesystem without `RENAME_NOREPLACE` was used: the seam
  returns the errno. AlmaLinux 9's ext4 and xfs support the flag, so on
  the target the new branch should not run at all.
- `EINVAL` from `renameat2` also means "a folder into itself". `Validate`
  already refuses that by path, and paths are opened one name at a time
  without following links, so it is not expected here. If it ever
  happened, the answer would now be `unsupported` instead of `invalid`.

## Not run

- **The AlmaLinux 9 dev VM** (`scripts/devvm/README.md`). Nothing ran
  through the real broker, helper binary and OpenLiteSpeed, so by
  AGENTS.md's rule this slice is not done.
- The `TestRootOnly*` broker tests, which need a real host.
- No browser or UI check: the only visible change is the `unsupported`
  sentence.
- No independent review of the diff in a fresh context.

## Open items

- **Copy still answers `invalid` from the helper for `.lsns`.**
  `validCopy` refuses it as invalid, and copy's own `locked` check in
  `copyNames` cannot be reached. The panel refuses first with its own
  message, so a person never sees this. Moving copy to `errLocked` would
  make the helper's answer the same for every operation.
- **Merge's not-placed reason.** For an extract into an existing folder
  on such a filesystem, the panel explains not-placed names as "the
  folder changed while the archive was extracted". That is not the cause
  here. It only matters on a filesystem the target does not use.
