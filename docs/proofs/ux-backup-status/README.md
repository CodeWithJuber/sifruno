# The Backups page names each website's last backup (ux-backup-status)

One unit, `u01-internal-api`, built in its own worktree and merged onto
`claude/ux-backup-status`, which sits on `claude/ux-findability`:

- The Backup storage read (`GET /api/v1/websites/backup-storage`, admin only)
  carries `websites`: each website with its last backup from the panel's
  own record (`sitebackups.Manager.Site`), failed first, then never
  backed up, then succeeded. It reads nothing from the backup storage.
  When the list of websites cannot be read, or does not come within 5
  seconds, `websites_error` says why (`internal/api/backup_websites.go`).
- The admin's Backups page (`/server/backups`) names each failed website
  with when, why, the next step and a link to its Backups tab, and names
  a website whose last backup succeeded more than 2 days ago
  (`web/src/BackupStorage.tsx`, `web/src/lib/backup-status.ts`).

Which items this batch took, and why, is decision D-0003 in
`.forge/decisions.md`.

## What ran, and what it shows

**The built panel, driven in Chromium** (`transcript.txt`, 106 passed,
0 failed). The panel was built from this branch and served by
`vite preview`; every `/api/` request was answered in the browser with
stand-in JSON in the shape the Go server sends (`answers/`, captured from
`internal/api`'s test of this unit with its fake account service). Cases,
each at 1440 and 390 pixels wide: one failed website, two failed, none
failed, storage not set up, the storage read failed, a last backup three
days old ("one-old"), the list of websites slower than 5 seconds
("list-slow": the stand-in holds its answer 5 seconds and returns the Go
text; the page showed the storage, the schedule and the reason after
about 6.2 seconds), and the list refused while the accounts wait for a
check ("list-unread"). A few screenshots are in `shots/`.

`transcript-u01-first.txt` is the unit's first run, before the review
fixes (84 passed, 0 failed).

**Go tests** (on the merged branch, `umask 022`, `GOTOOLCHAIN=go1.27.1`,
skipping `TestRootOnly|TestNative`, which fail as root in this container
on main too): 793 passed, 7 skipped. Written first, each failing before
its fix:

- `TestBackupStorageAnswersWhileTheWebsitesListIsSlow`
  (`internal/api/backup_websites_test.go`): the fake list blocks until
  its context ends. Before the fix the page waited 15 seconds; now it
  answers in about 5.1.
- `TestSuspendedWebsiteBackupIsCheckedButNotItsCertificate`
  (`internal/alerts/checks_test.go`): a suspended website's failed backup
  is a finding; its certificate is not (the account service renews an
  active website's certificate only, `store_certificate.go:67`).
- `backup-status.test.mjs`: a last backup older than 48 hours is not
  "fine"; the tests pass a fixed time, so they do not start failing as
  the dates age.

## Review fixes

An independent read of this batch against the Go server found three
problems, fixed here:

- B1: the page waited for the account service's list of websites, which
  answers only after a running change (a web server change can take
  minutes). It now waits 5 seconds for it.
- B2: a last backup that succeeded long ago was "fine". Past 48 hours
  (`recentBackupHours`, now one constant for the website page and this
  page) it is named.
- B3: the alert check skipped suspended websites, but the nightly backup
  backs them up, so a failed backup of one went unseen.

## Not run

- Nothing ran on the AlmaLinux 9 dev VM, a real panel server or the
  broker. The panel saw stand-in answers only.
- A slow broker for the backup status read itself was not tested; from
  the code, it does not wait on the store lock that the list waits on.
- A customer's Home does not name a succeeded backup older than 2 days;
  the website page and this page do.
