# The Backups page names only the websites the nightly backup takes (backups-list-state)

Decision D-0009 in `.forge/decisions.md` (recorded on
`claude/ux-moves-list`). Built on `claude/ux-followups`, whose proof
(`docs/proofs/ux-home-followups/`) named this gap: the Backups page's list
carried no state or creation time.

- **Server.** Each website in the Backup storage answer
  (`GET /api/v1/websites/backup-storage`, admin only) now carries `state`
  and `created_at`, the values the Websites list sends for it: the hosting
  account's state, and when the newest job that made the website started
  (`websiteLastBackup` in `internal/api/backup_websites.go`, the same as
  `website` in `websites.go`). A partly deleted website stays off this list,
  now said in the docs and tested: its hosting account is gone, so neither
  the nightly backup nor Back up now (409) can back it up.
- **The Backups page** (`backupStatus` in `web/src/lib/backup-status.ts`):
  - It names only websites the nightly backup takes: active or suspended
    (`liveSites` in `internal/sitebackups/manager.go`).
  - A website made less than 2 days ago and not backed up yet is counted as
    "new (first backup tonight)", not named. This is the rule Home and the
    website's Overview use (`isNew` in `web/src/lib/website-view.ts`).
  - One made earlier and never backed up is named, in warning tone, with
    "Back it up from its Backups tab." (it was neutral, without a next
    step).
  - A website whose hosting account needs a check (`recovery_required`) is
    left out of the failed, old and not-backed-up lines. It is named on its
    own line, "Waiting for a check", which links to its Settings tab: until
    it is checked the panel does not back it up, and Back up now answers 503
    (`backupReadySite` in `internal/api/backups.go`). Its Settings tab says
    what to do (`folderNotice` in `web/src/lib/websites-api.ts`).
  - A state the panel does not know is counted in the facts line
    ("1 with a state the panel does not know"), not named.
  - An answer from an older server, without the two fields, names the same
    websites as before; a never-backed-up line now reads in warning tone
    with its next step.

## Fixed after the review against the Go server

A read-only review of the unit's commit (`6024aaf`) against
`internal/api`, `internal/sitebackups`, `internal/wizard` and
`internal/hostaccounts` confirmed the fields, the states, Back up now's
answers, the Settings tab's words and that no customer can read this
answer (`customer_routes.go`: admin only). Root fixed, in `e187838`:

1. A website with a state the panel does not know was left out without a
   word: with one such website and one that succeeded, the page said "The
   website's last backup succeeded". It is now counted, in warning tone.
   Today's server sends only active, suspended and recovery_required.
2. The comments said a website made less than 2 days ago "has had no
   night". The rule counts it as new for 48 hours; one made over a day ago
   may have had a night that did not take it. The comments now say so.
3. The `state` field's doc now says the nightly backup also needs the
   website's PHP version (`liveSites`).
4. Home's test comparing the Backups page's old backups called
   `backupStatus` without `isNew`; it passed only because none of its
   websites was "never".

## What ran, and what it shows

**The built panel, driven in Chromium** (`transcript.txt`, 66 passed,
0 failed, on `e187838`, run by root from the batch branch). The panel was
built from this branch and served by `vite preview`; every `/api/` request
was answered in the browser with stand-in JSON in the shape the Go handlers
send. The browser's time zone is UTC. Admin, at 1440 and 390 pixels wide:

- one website of each kind: made 2 hours ago with no record (counted as
  new); made 30 days ago with no record (named); an old backup (named);
  needs a check with an old backup, and needs a check with a failed backup
  (both only on the check line, its link opens the Settings tab, which
  shows the check); suspended with an old backup (named); a failed backup
  (the failed section); partly deleted (not named);
- an older server's answer, without the two fields (the same websites
  named as before);
- root's case after the review: a state the panel does not know, with a
  failed last backup (counted, not named, not among the failures).

No page errors, no refused requests and no sideways scrolling in any view.
Ten screenshots are in `shots/`. `transcript-u01-first.txt` is the unit's
own run before the review fixes (`proof-u01-first.mjs`, 52 passed,
0 failed, on `6024aaf`).

The Go tests (`internal/api/backup_websites_test.go`) run the real
handlers: each website's `state` and `created_at` equal the Websites
list's, the field order in the answer, the partly deleted website's
absence, the order, and 503 and 409 from Back up now. They failed before
the change (`go-failing-first` in the unit's evidence: a compile failure,
then the fields unfilled).

**Tests and checks** on `89d496a`, and again on `e187838` with these docs,
all exit 0: `node --test web/src/lib/*.test.mjs` 883
passed, 0 failed; `scripts/lab` tests 99 passed; `npm run panel:typecheck`;
`npm run check:workflows`; `git diff --check`; `go vet ./...`; `go test`
over 62 packages (skipping the 12 `TestRootOnly`/`TestNative` tests that
fail as root in this container on main too); `npm run panel:build`; and the
Python suites. The review fix's test failed first (1 of 11 in
`backup-status.test.mjs`), then passed.

## Not done here

- "New (first backup tonight)" follows Home's 48-hour rule. A website made
  24 to 48 hours ago and still not backed up may have missed a night (it
  needed a check that night, or the run was still going), and "tonight" is
  the server's night. Counting a website as new only if it was made after
  the last nightly start would fix that on all three pages at once; the
  Backup storage answer already has `nightly_at` and `timezone`. (Built
  since: backups-first-night, in `docs/proofs/backups-first-night/`; the
  server now answers per website.)
- The page re-derives the nightly rule from `state`. A per-website boolean
  from the server (`liveSites`) would keep it one rule. (Built since:
  backups-first-night.)
- Right after backup storage is first set up, every website reads as never
  backed up, in warning tone, before any night has run. The server does not
  say when the nightly last ran with storage set up. (Built since:
  backups-first-night.)
- Not run: the AlmaLinux 9 dev VM (the OpenSandbox expired on
  2026-12-09), a real backup, a real panel server or broker, and a
  person's review.
