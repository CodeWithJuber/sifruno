# Delete website says what goes and what stays, and offers a last backup (ux-customer-jobs, u01)

The dialog on a website's Settings tab said "This removes its files, its
databases and the hosting account. It cannot be undone." It now lists
what is deleted for good and what stays, shows the numbers the page
knows, and offers "Back up first".

**What a delete does, read in the server's code** (not run here):

| What | Where it is read |
| --- | --- |
| The hosting account goes first: its files and its site on the web server, with its other domains and redirects | `internal/wizard/remove.go` `RemoveSite`; `internal/hostaccounts/store.go` delete |
| Then the database and database user made with the website, or those a move recorded for it | `internal/wizard/remove.go` `RemoveSite` |
| The certificate, the SSH keys for SFTP and the crontab are removed | `internal/hostaccounts` `removeAccountFiles` |
| The website leaves every customer login's list; the login stays | `internal/api/websites.go` delete-website, `forgetWebsite` |
| A suspension's reason is removed | `internal/api/websites.go` `forgetSuspension` |
| A cPanel backup file waiting to be downloaded is removed by the next sweep | `internal/hostaccounts/store_export.go` `sweepExports` |
| Backups on the backup storage are not touched; the panel's backup routes need the website, so it can no longer list or restore them | `internal/api/backups.go` `backupSite` |
| DNS records and Activity entries are not touched | no call in the delete handler |

**Rules and words, in node tests** (`web/src/lib/delete-website.test.mjs`):
the two lists for each kind of website, the figures, when "Back up
first" is offered and what is said when it is not, the backup's
progress, and the sentence after the delete.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node delete-website-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic
JSON in the shapes the panel's parsers accept. No panel server, root
broker, backup storage or dev VM is involved, and nothing was deleted
anywhere.

The run kept here is the one on this branch, with the other two units
and the root's changes: `integrated-transcript.txt`, 142 PASS, 0 FAIL, 0 page errors.
The unit's own run was on an earlier wording of the dialog. The wording
and the script's checks changed at integration, so that transcript no
longer describes this branch and is not kept.

The checks cover:

- **The dialog**, at 390 and 1440 px: three figures (Other domains, Disk
  use, Newest backup), each "Reading…" until it is read and "Not known"
  when it cannot be. "Deleted for good" names the hosting account, the
  database made with the website and how many other domains and
  redirects. "Stays" names the backups on the storage (only when the
  storage lists a backup of this website), the customer logins that open
  it, Activity and DNS. No internal word (restic, broker, account
  service) is in the dialog. Focus starts on the dialog's title and
  stays there when the reads arrive, so the dialog opens at its top: the
  title and "Deleted for good" are on screen at both widths.
- **Back up first.** It sends `POST …/backups` with an empty body and the
  CSRF token, and shows "Backing up…". While the backup runs, "Delete
  website" is disabled and Enter in the field sends nothing, because the
  server would delete the files while they are being read. "Done" is
  shown only when the server's result says so; "Newest backup" follows.
- **A backup that fails** says what happened, why in the server's words
  and what to do next, with the step and the server's detail under
  Technical details. It never says done, and the delete is not held up.
- **A restore of the same website running** holds the delete and "Back up
  first" until it ends; the dialog reads again every 5 seconds.
- **Backups not set up:** no "Back up first"; a note says so, links to
  Backups and says the delete can go on. No backups line under "Stays".
- **The delete** sends `confirm_domain` and `expected_revision` only.
- **After the delete**, with backup storage set up, the page says "If
  this website had backups, they are still on your backup storage. The
  panel no longer lists them; restoring one needs the backup password
  you saved.", with a link to Backups and the tag to look for under
  Technical details. Without backup storage it says nothing about
  backups.
- **A partly deleted website** keeps its earlier words ("Its database is
  still on this server. Delete again to remove it."), with no lists,
  numbers or backup, and makes no extra reads.
- **A 63-letter domain label and a long account name** overflow nothing.
- **By keyboard:** Tab reaches "Delete website…", the dialog opens with
  focus on its title, Tab reaches "Back up first", focus stays on the
  busy button, "Stays" names the backup once it is made, Tab reaches the
  field and then "Delete website", and the delete goes out with the
  right body.
- **A customer, and an admin viewing as one**, see no "Delete website" on
  the page or by its address, the row menu offers none, and no delete,
  backup or customer-list request is sent. The admin's row menu has no
  Delete entry either: the job stays on Settings, with this dialog only.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `admin-dialog-1440.png`: the dialog with its figures and both lists.
- `admin-dialog-390.png`: the same on a phone.
- `admin-dialog-backing-up-390.png`: "Back up first" running; the delete
  waits.
- `admin-dialog-backup-failed-1440.png`: a failed backup.
- `admin-deleted-1440.png`: after the delete, with where the backups are.

Found by review, after the units were integrated, and fixed in commit
`30cc265`:

- on a 390 px screen the dialog opened scrolled 310 px down (measured in
  the browser), because focus started in the field at its bottom: the
  title, "It cannot be undone" and the "Deleted for good" heading were
  above the screen. Focus now starts on the title. The short dialog of a
  partly deleted website keeps focus in the field;
- "Stays" listed the website's backups for a website the storage lists
  no backup of, beside "Newest backup: No backup exists". The line now
  shows only when a backup is listed, and says "Any backups of it" when
  the list could not be read.

Changed at integration:

- the database line is one sentence, the same for every website: "The
  database made with the website, or the databases copied in when it was
  moved here, with their database users". The dialog no longer reads the
  website's databases and has no Databases figure;
- after a delete the page says where the backups are (it said only that
  the website was deleted);
- `BusyButton` moved to `web/src/websites/busy-button.tsx`;
  `WebsitesPage.tsx` still exports it for the tabs that import it there.

Not run: a delete on a real server, a real backup before one, the dev VM
and its QA scripts, the real `sifruno` binary and root broker, dark
theme, a page in a right-to-left language and a screen reader.

For the maintainer:

- "Back up first" uses the website's own backup route and its job. The
  dialog reads the result from the server; it does not decide it;
- after a delete, the panel has no screen that lists that website's
  backups. Restoring one needs restic on the server and the backup
  password. A panel screen for backups of deleted websites is not part
  of this change.
