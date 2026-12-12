# Home names old and missing backups, and a certificate not renewed says why (ux-home-followups)

Follow-ups to the UX audit's backup and certificate items (decision D-0005
in `.forge/decisions.md`), built on `claude/ux-followups`, which sits on
`claude/ux-site-warnings`. The folder `docs/proofs/ux-followups/` is an
older, unrelated proof; this batch's proof is here.

- **Backups on Home.** Home names a website whose last backup succeeded
  more than 2 days ago, with how old it is and when it ran, and a website
  older than 2 days that the panel has no record of a backup of. The rule
  and the words are the website's Overview's (`backupDaysOld` in
  `web/src/lib/site-page.ts`, `isNew` and `noBackupRecord` in
  `web/src/lib/website-view.ts`). An admin sees them while backup storage is
  set up: one website links to its Backups tab, several to the Backups
  page. A customer sees their own, with a link to the website's Backups tab:
  only the host can back it up now, and for a website with no record, the
  customer checks that tab and contacts the host if no backup is listed
  there. Only websites the nightly backup takes are named (active or
  suspended, as `liveSites` in `internal/sitebackups/manager.go`). The
  Backups page links each website it names as not backed up yet, or not for
  over 2 days, to its Backups tab.
- **A certificate not renewed, on Home and the Overview.** Both give the
  cause in the Domains and SSL notice's words (`renewalNotice` in
  `web/src/lib/dns-help.ts`), in this order: certificates not set up on the
  server (an alias with https "off", as `websiteAliases` in
  `internal/api/websites_domains.go` sends it when the server has no
  certificate manager; Home reads it from any website, the Overview from
  its own); a suspended website, or one whose hosting account needs a check,
  which the renewal loop skips (`Run` in `internal/acme/acme.go`); the
  website's folder; and otherwise the most common cause, that the domain
  does not point here. The panel tries again within 6 hours, or within a
  week if it could not install the last certificate (`retryEvery` and
  `installRetryEvery`). A customer whose folder was changed is told to
  contact the host and say that `public_html` was changed: Files cannot
  change that folder itself (`lockedFile` in
  `internal/api/website_files.go`), and only an admin can use the folder as
  it is now.
- **Domains and SSL.** The Main domain's card starts closed for a missed
  renewal when certificates are not set up, since pointing the domain does
  not renew it then.

## What ran, and what it shows

**The built panel, driven in Chromium** (`transcript.txt`, 392 passed,
0 failed, on `aec2af0`, run from the batch branch after its full checks).
The panel was built from this branch and served by `vite preview`; every
`/api/` request was answered in the browser with stand-in JSON in the shape
the Go handlers send (`proof.mjs` says which). The browser's time zone is
UTC. Each case is shown to an admin and a customer, at 1440 and 390 pixels
wide, in these stand-in servers:

- backups set up, one website of each kind: a missed renewal with the DNS
  cause, one with a changed folder, a backup 4 days old, no backup record
  (30 days old), no backup record (2 hours old, not named), and one that is
  fine;
- certificates not set up: `plain.example.com`, which has an alias marked
  "off", and `covered.example.com`, whose aliases are all covered;
- websites the panel does not renew: one suspended and one whose hosting
  account needs a check, both with 10 days left, beside a running website
  whose backup is 5 days old;
- several old and missing backups (the Backups page names three, then
  "and N more"), and backup storage not set up.

The checks cover Home, the Overview, the Domains and SSL notice and the
Backups page. No page errors, no refused requests and no sideways
scrolling in any view. Eleven screenshots are in `shots/`.

`transcript-u01-first.txt` is the unit's first run, before the review fixes
(`proof-u01-first.mjs`, 228 passed, 0 failed, on `3ed819e`).

**Tests and checks** on `aec2af0`, all exit 0:
`node --test web/src/lib/*.test.mjs` 880 passed, 0 failed; `scripts/lab`
tests 99 passed; `npm run panel:typecheck`; `npm run check:workflows`;
`git diff --check`; `go vet ./...`; `go test` over 62 packages (skipping
the 12 `TestRootOnly`/`TestNative` tests that fail as root in this
container on main too); `npm run panel:build`; and the Python suites.
Written first, each failing before its fix (19 failed, then 0): the notice's
causes and the retry sentence (`dns-help.test.mjs`), Home's certificate and
backup items (`home-model.test.mjs`), the Overview's HTTPS line
(`site-page.test.mjs`, which also holds `certificatesOff` equal to the
Domains tab's `certificatesNotSetUp`), the no-record sentence
(`website-view.test.mjs`) and the customer's folder notice
(`site-domains-api.test.mjs`).

## Review fixes

A read of the first version against the Go server found:

1. With certificates not set up, Home and the Overview gave the DNS cause
   and "within 6 hours". They now say certificates are not set up, with the
   installer step for an admin and "only the host can" for a customer.
2. A suspended website, or one whose hosting account needs a check, was
   given the DNS cause. The panel does not renew either until it runs again
   or is checked, and the Overview now says so.
3. "Within 6 hours" was wrong after a refused install, which waits a week.
4. "No backup yet ... there is nothing to restore" claimed more than the
   panel knows: the list holds only the panel's own record, which "says
   nothing of the backups kept" (`Website.LastBackup` in
   `internal/api/websites.go`).
5. A website whose hosting account needs a check was named for backup on
   Home, while the nightly backup skips it and Back up now refuses it.
6. A customer whose folder was changed was sent to Files, which cannot put
   `public_html` back.

## Not done here

- The Backups page still names every website without a record as never
  backed up, and names a website whose hosting account needs a check among
  the old backups (the transcript's NOTE lines): its list
  (`internal/api/backup_websites.go`) carries no state or creation time.
  That needs a server change. (Built since: backups-list-state, in
  `docs/proofs/backups-list-state/`.)
- A website whose own aliases are all covered cannot tell on its Overview
  that certificates are off, so it still shows the DNS cause there (the
  transcript's NOTE lines for `covered.example.com`). Home tells it from the
  other websites.
- The Domains and SSL notice shows only while the website runs, so its
  words for a suspended website, or one that needs a check, appear on the
  Overview only. Home lists certificates only for running websites.
- The customer Overview's "Serving visitors" line still sends a changed
  folder to Files, and Home's "has no certificate" item still says it
  comes once the domain points here, even when certificates are off.
- Not run: the AlmaLinux 9 dev VM, a real panel server or broker, a real
  failed renewal or backup. Every answer here is a stand-in.
