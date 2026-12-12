# Finding your own website's settings, problems and tools (ux-findability)

Two units, built in parallel in their own worktrees and merged one at a
time onto `claude/ux-findability`, which sits on `claude/ux-php-settings`:

- `u01`: a customer finds their own website's settings and problems. A
  customer's website page has a Settings tab with the PHP settings to
  read; each website's name on Home opens it; and a website whose last
  backup failed is under "Needs attention" on the customer's Home.
- `u02`: the admin's header search finds each website's tools (its tabs
  and the parts of its Settings tab) by the tool's words and the
  website's domain; the menu names Health under Server, and Security
  lists API tokens.

Which audit findings this batch took, and why, is decision D-0002 in
`.forge/decisions.md`.

## What ran, and what it shows

Both proofs drive the panel built from this branch, served by
`vite preview`, in Chromium at 1440 and 390 pixels wide. Every `/api/`
request is answered in the browser with stand-in JSON; the PHP settings
answers are the real handler's, captured for `ux-php-settings`
(`docs/proofs/ux-php-settings/u01-php-settings-server/answers/`). No
panel server or account service ran.

**A customer's Home and website page** (`customer-proof.mjs`,
`customer-transcript.txt`, 62 passed, 0 failed, on the final head). The
Websites list carries each website's `last_backup` (bakery: failed;
shop: succeeded three days ago; oldblog: succeeded last night). Home
names bakery's failed backup with when, why and a step the customer can
take naming the host, and says nothing of backups it did not list; it
does not call shop's old but succeeded backup failed. Home read only
the session, setup, host contact and the Websites list: no website's
backups. A click on a website's name opens it; its Settings tab shows the
PHP settings read-only, with who can change them, and no admin control.
`customer-transcript-first.txt` is the unit's first run (60 passed),
when Home still read each website's backups.

**The admin's search** (`admin-search-proof.mjs`,
`admin-search-transcript.txt`, 153 passed, 0 failed on `14322ca`). For
words such as "ssl", "dns", "limits", "php settings", "cron" and
"database", the first result is the website's tool and Enter opens it;
"plan" and "package" find nothing and say where a website's limits are;
a customer's search offers no admin tool and asks for nothing a customer
may not read. `admin-search-transcript-first.txt` is the unit's first
run: 150 passed, 3 failed, all three "the #limits (or #php-settings)
part is on screen". The section was pushed out of view as the sections
above it loaded; root's `d2074dd` keeps it in view, and the review fix
`14322ca` keeps it there until PHP settings have loaded.

**Go tests** (`umask 022`, `GOTOOLCHAIN=go1.27.1`, skipping
`TestRootOnly|TestNative`, which fail as root in this container on main
too): 787 passed, 7 skipped. Written first, each failing before its fix:

- `TestWebsitesListCarriesTheLastBackup` (`internal/api/websites_test.go`):
  the customer's and the admin's Websites lists carry a failed
  `last_backup`, while the backup storage is asked nothing.
- `TestANightWithoutBackupToolsRecordsEachSiteAsFailed`
  (`internal/sitebackups/manager_test.go`): a night when the backup tools
  are not ready records a failure for each website, so Home names it.

## Review fixes

An independent read of this batch against the Go server found four
problems, fixed here:

- A1: Home read every website's backups from the backup storage on each
  visit. The Websites list now carries each website's last backup from
  the panel's own record (`last_backup`, the same words its Backups tab
  gives, for the website's customer and an admin alike), so Home makes
  one read.
- A2: Home said "Nothing needs attention" when the backup tools could
  not run. The nightly run records each website's failure then, and A1
  lists it.
- A3: "There is no backup of the website yet" showed when the backups
  could not be listed. It now shows only when they were; otherwise the
  storage's reason.
- A4: a link to PHP settings or Limits stopped holding the section in
  view after 4 seconds, before the 10-second PHP settings read. It now
  holds it 12 seconds, and still stops at once on a wheel, touch, key or
  pointer.

## Not run

- Nothing ran on the AlmaLinux 9 dev VM, a real panel server or the
  broker. The panel saw stand-in answers only.
- When backup storage is not set up at all, nothing is recorded, so a
  customer's Home still says "Nothing needs attention"; this predates
  the batch.
