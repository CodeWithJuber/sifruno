# Earlier proofs, run again on this branch (ux-activity)

The browser proofs of the four batches before this one were run again on
the build of this branch's last code commit (`f6807a8`), the same way as
before: `npm run panel:build`, `vite preview` on 127.0.0.1 from `web/`,
then each script with `<origin> <out-dir>
web/src/lib/customer-routes.json`. Each script answers every `/api/`
request in the browser with synthetic JSON; no panel server, root broker
or dev VM is involved. None of the scripts was changed by this batch.

| Script | Transcript here | Result |
| --- | --- | --- |
| `ux-nav-search/u01-admin-nav/admin-nav-proof.mjs` | `admin-nav-transcript.txt` | 96 PASS, 0 FAIL, 0 page errors |
| `ux-nav-search/u02-customer-tools/customer-tools-proof.mjs` (phase `after`) | `customer-tools-transcript.txt` | 89 PASS, 2 FAIL |
| `ux-nav-search/u03-move-page/move-page-proof.mjs` | `move-page-transcript.txt` | 167 PASS, 0 FAIL |
| `ux-admin-jobs/u01-site-limits/site-limits-proof.mjs` | `site-limits-transcript.txt` | 159 PASS, 0 FAIL |
| `ux-admin-jobs/u02-new-customer/new-customer-proof.mjs` | `new-customer-transcript.txt` | 167 passed, 0 failed |
| `ux-admin-jobs/u03-row-actions/row-actions-proof.mjs` | `row-actions-transcript.txt` | 146 PASS, 0 FAIL |
| `ux-daily-tools/u01-website-switcher/website-switcher-proof.mjs` | `website-switcher-transcript.txt` | PASS 125, FAIL 0 |
| `ux-daily-tools/u02-files-find-move/files-find-move-proof.mjs` | `files-find-move-transcript.txt` | 225 passed, 0 failed |
| `ux-daily-tools/u03-your-host/host-contact-proof.mjs` | `host-contact-transcript.txt` | 159 PASS, 0 FAIL, 0 page errors |
| `ux-alerts/u01-alerts/alerts-proof.mjs` | `alerts-transcript.txt` | 159 PASS, 0 FAIL, 0 page errors |
| `ux-alerts/u02-restore-request/restore-request-proof.mjs` | `restore-request-transcript.txt` | 276 PASS, 0 FAIL |
| `ux-alerts/u03-files-several/files-several-proof.mjs` | `files-several-transcript.txt` | 367 passed, 0 failed |

Eleven of the twelve ran one after another against one preview, in the
same run as this batch's three scripts. `customer-tools-proof.mjs` takes
a phase as its second argument; it was run afterwards on its own, against
a second preview of the same build.

Its two FAIL lines are one check, once per width: "the before run's
files exist (run the before phase first)". That script compares the
admin's Home with pictures taken from the build before its own batch,
and that build was not made again here, so the comparison did not run.
Every check of the customer's Home passed. The same two lines are in
the run on the batch before this one.
