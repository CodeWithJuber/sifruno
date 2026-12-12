# Certificate and email warnings on a website (ux-site-warnings)

Two items from the UX audit (decision D-0004 in `.forge/decisions.md`),
built on `claude/ux-site-warnings`, which sits on `claude/ux-backup-status`:

- **A certificate that has not renewed.** With 14 days or fewer left, the
  website's Domains and SSL tab says so at the top: the day it ends, why,
  and the next step, with a button to it (`web/src/SiteDomains.tsx`,
  `renewalNotice` in `web/src/lib/dns-help.ts`). The server does not say
  why a renewal failed, so the notice names a cause only where the read
  shows one:
  - certificates are not set up on this server (an alias reads https
    "off", `certificatesNotSetUp` in `web/src/lib/site-domains-api.ts`):
    an admin is told to run the installer again with `--acme-email`, a
    customer to contact the host; no button;
  - the website's folder was changed (`site_folder_changed`): an admin is
    sent to the website's Settings tab, a customer to Files to put
    `public_html` back; the panel tries again within a week;
  - otherwise the most common cause, said as that: the domain does not
    point here. The step is Check now on the Main domain's card, which
    starts open; the panel tries again within 6 hours. If the domain
    already points here, an admin gets
    `journalctl -u sifruno --since -2d | grep 'acme: <domain>'` and a
    customer is told to contact the host now.

  The Overview's checklist, its header light and this tab use one rule
  (`renewalOverdue` in `web/src/lib/site-page.ts`: more than 0 and at most
  14 days left), and the copied certificate's date is the reader's local
  date, as the rest of the panel shows it.
- **Email may not arrive.** A WordPress website's Overview says under
  Details that the panel sets up no way for the website to send email,
  with a link to the Email page. New website's WordPress admin email
  field says what the address is for and that the email may not arrive,
  in two sentences and without a link that would leave the form.

## What ran, and what it shows

**The built panel, driven in Chromium** (`transcript.txt`, 582 passed,
0 failed, on `25ab4b7`, the branch with `claude/ux-backup-status` merged).
The panel was built from this branch and served by `vite preview`; every
`/api/` request was answered in the browser with stand-in JSON in the shape
the Go handlers send (`proof.mjs` says which). The browser's time zone is
America/Los_Angeles, so a certificate that ends at 03:00 UTC on Dec 22
shows Dec 21. Cases, for an admin and a customer, each at 1440 and 390
pixels wide: certificates off; folder changed; the domain points here
(before and after Check now); DNS with 10 days left; no server address;
a copied certificate with 10 and 60 days left; 13.5 days; 40 days; and
expired. The Overview at 13.5 days (checklist and header light agree);
New website's email field (two sentences, no link, read with the field,
kept after typing and leaving the field). No page errors in any of the
46 views, and no sideways scrolling in the 42 views checked for it. Ten
screenshots are in `shots/`.

`transcript-u01-first.txt` is the unit's first run, before the review
fixes (`proof-u01-first.mjs`, 250 passed, 0 failed, on `cd362c8`).

**Tests** on the same commit: `node --test web/src/lib/*.test.mjs` 858
passed, 0 failed; `npm run panel:typecheck` and `npm run panel:build`
exit 0. Written first, each failing before its fix: the notice's words
for each cause (`dns-help.test.mjs`), the one threshold at 13, 13.5, 14
days and 14 days plus a minute (`site-page.test.mjs`,
`website-view.test.mjs`), the local date (`site-domains-api.test.mjs`,
run with `TZ=America/Los_Angeles` too) and New website's email field
(`panel-words.test.mjs`).

## Review fixes

A read of the first version against the Go server found that the notice
explained every missed renewal as a DNS problem and promised a retry
"every few hours", while the server reaches the same state when
certificates are off (it never renews), when the website's folder changed
(it retries weekly) and when the domain does point here. The causes above,
the 6-hour and one-week waits (`retryEvery` and `installRetryEvery` in
`internal/acme/acme.go`), the narrowed log command, the one threshold, the
local date, the address note's words when the server has no address, and
New website's link-free email field are the fixes.

## Not done here

- The server cannot say that renewal is off for a website without
  aliases, or whose certificate covers every alias; the notice then reads
  as a DNS problem. That needs an API field.
- Home's "normally renews it a month before" and the Overview checklist's
  "renews certificates 30 days before they end" still say so when
  certificates are off, and with certificates off the Point domain card
  still starts open.
- Server fixes the review found (renewal while a website is not Live, the
  fallback to the main domain alone, a refresh on resume) are a separate
  branch, `claude/cert-renewal-fixes`.
- Check now compares with the one `--dns-ip`, so a dual-stack server reads
  "points here and somewhere else".
- Not run: the AlmaLinux 9 dev VM, a real failed renewal, the Home and
  Overview email notes against a running server.
