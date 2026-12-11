# Earlier proofs, run again on this branch (ux-alerts)

The browser proofs of the three batches before this one were run again
on the build of this branch's last code commit, the same way as before:
`npm run panel:build`, `vite preview` on 127.0.0.1 from `web/`, then each
script with `<origin> <out-dir> web/src/lib/customer-routes.json`. Each
script answers every `/api/` request in the browser with synthetic JSON;
no panel server, root broker or dev VM is involved.

| Script | Transcript here | Result |
| --- | --- | --- |
| `ux-daily-tools/u02-files-find-move/files-find-move-proof.mjs` | `files-find-move-transcript.txt` | 225 passed, 0 failed |
| `ux-daily-tools/u01-website-switcher/website-switcher-proof.mjs` | `website-switcher-transcript.txt` | PASS 125, FAIL 0 |
| `ux-daily-tools/u03-your-host/host-contact-proof.mjs` | `host-contact-transcript.txt` | 159 PASS, 0 FAIL, 0 page errors |
| `ux-nav-search/u01-admin-nav/admin-nav-proof.mjs` | `admin-nav-transcript.txt` | 96 PASS, 0 FAIL, 0 page errors |
| `ux-admin-jobs/u03-row-actions/row-actions-proof.mjs` | `row-actions-transcript.txt` | 146 PASS, 0 FAIL |
| `ux-admin-jobs/u01-site-limits/site-limits-proof.mjs` | `site-limits-transcript.txt` | 159 PASS, 0 FAIL |
| `ux-admin-jobs/u02-new-customer/new-customer-proof.mjs` | `new-customer-transcript.txt` | 167 passed, 0 failed |
| `ux-nav-search/u03-move-page/move-page-proof.mjs` | `move-page-transcript.txt` | 167 PASS, 0 FAIL |
| `ux-nav-search/u02-customer-tools/customer-tools-proof.mjs` (phase `after`) | `customer-tools-transcript.txt` | 89 PASS, 2 FAIL |

Two of these scripts were changed by this batch, and both changes are
written up beside the scripts:

- `host-contact-proof.mjs`: its check of Home's help line expected
  "Contact your host." This batch names the host there on purpose, so the
  check now expects "Contact HostLelo (your host)." With the old check
  the run on this branch gave 157 PASS and 2 FAIL, both that line (once
  per width).
- `website-switcher-proof.mjs`: it typed in the filter before the filter
  had focus. In the run of all ten proofs it stopped there (30 checks
  passed, then a 10-second wait ran out), and alone it stopped in one run
  of three. A printout showed the letters going to the switcher's button
  and the filter staying empty, so the first website in the list was
  opened: the page did what it was asked. With a wait for the filter's
  focus, five runs in a row passed; the transcript here is the first of
  them.

The two FAIL lines of `customer-tools-proof.mjs` are one check, once per
width: "the before run's files exist (run the before phase first)". That
script compares the admin's Home with pictures taken from the build
before its own batch, and that build was not made again here, so the
comparison did not run. Every check of the customer's Home passed.

The last two scripts were run after the other seven, on the same build.
