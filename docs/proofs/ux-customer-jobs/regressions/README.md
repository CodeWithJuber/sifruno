# Earlier proofs, run again on this branch (ux-customer-jobs)

The browser proofs of the five batches before this one were run again on
the build of this branch's last code commit (`dd673a9`), the same way as
before: `npm run panel:build`, `vite preview` on 127.0.0.1 from `web/`,
then each script against that one preview, one after another, in the
same run as this batch's three scripts. Each script answers every
`/api/` request in the browser with synthetic JSON; no panel server,
root broker or dev VM is involved. Two of the older scripts were changed
by this batch, by one check each (see "A check that looked too early");
the other thirteen are as they were.

| Script | Transcript here | Result |
| --- | --- | --- |
| `ux-nav-search/u01-admin-nav/admin-nav-proof.mjs` | `admin-nav-transcript.txt` | 96 PASS, 0 FAIL, 0 page errors |
| `ux-nav-search/u02-customer-tools/customer-tools-proof.mjs` (phase `after`) | `customer-tools-transcript.txt` | 89 PASS, 2 FAIL |
| `ux-nav-search/u03-move-page/move-page-proof.mjs` (label `after`) | `move-page-transcript.txt` | 181 PASS, 0 FAIL |
| `ux-admin-jobs/u01-site-limits/site-limits-proof.mjs` | `site-limits-transcript.txt` | 159 PASS, 0 FAIL |
| `ux-admin-jobs/u02-new-customer/new-customer-proof.mjs` | `new-customer-transcript.txt` | 167 passed, 0 failed |
| `ux-admin-jobs/u03-row-actions/row-actions-proof.mjs` | `row-actions-transcript.txt` | 146 PASS, 0 FAIL |
| `ux-daily-tools/u01-website-switcher/website-switcher-proof.mjs` | `website-switcher-transcript.txt` | PASS 125, FAIL 0 |
| `ux-daily-tools/u02-files-find-move/files-find-move-proof.mjs` | `files-find-move-transcript.txt` | 225 passed, 0 failed |
| `ux-daily-tools/u03-your-host/host-contact-proof.mjs` | `host-contact-transcript.txt` | 159 PASS, 0 FAIL, 0 page errors (with its changed check; 159 and 0 before the change too, `host-contact-full-run-transcript.txt`) |
| `ux-alerts/u01-alerts/alerts-proof.mjs` | `alerts-transcript.txt` | 159 PASS, 0 FAIL, 0 page errors (with its changed check; 158 PASS, 1 FAIL in the full run before the change, `alerts-full-run-transcript.txt`) |
| `ux-alerts/u02-restore-request/restore-request-proof.mjs` | `restore-request-transcript.txt` | 276 PASS, 0 FAIL |
| `ux-alerts/u03-files-several/files-several-proof.mjs` | `files-several-transcript.txt` | 367 passed, 0 failed |
| `ux-activity/u01-suspend-reason/suspend-reason-proof.mjs` | `suspend-reason-transcript.txt` | 217 PASS, 0 FAIL, 0 page errors |
| `ux-activity/u02-home-attention/home-attention-proof.mjs` | `home-attention-transcript.txt` | 210 passed, 0 failed |
| `ux-activity/u03-activity-log/activity-proof.mjs` | `activity-transcript.txt` | 226 PASS, 0 FAIL, 0 page errors |

Two things differ from the run kept with the batch before this one:

- `move-page-proof.mjs` was run with the label `after`, as its usage
  asks (`<origin> <out-dir> <before|after>`): 181 checks. The runs kept
  with the batches before this one gave it the routes file in that
  place. The script reads anything but `after` as "the build before",
  skips the checks in its three `if (after)` blocks and never exits
  with a failure, so those runs had 167 checks.
- `customer-tools-proof.mjs` ran in the same run as the others.

The two FAIL lines of `customer-tools-proof.mjs` are one check, once per
width: "the before run's files exist (run the before phase first)". That
script compares the admin's Home with pictures taken from the build
before its own batch, and that build was not made again here, so the
comparison did not run. Every check of the customer's Home passed. The
same two lines are in the runs kept with the two batches before this
one.

## A check that looked too early

In the full run `alerts-proof.mjs` had one FAIL:

    FAIL  refused 390: focus goes back to the address

The page was right and the check was early. When the server refuses the
webhook address, the form shows the refusal and, in the next animation
frame, puts focus back on the address field
(`web/src/shell/Alerts.tsx`). The script waited for the refusal's words
and read the focus at once, sometimes inside that frame.

`alerts-refusal-focus/` holds the measurement: the refused save repeated
30 times on this build, focus read at once and again after one second,
with every `focusin` and `focusout` logged with its time
(`probe-part.mjs`, `probe.log`). After one second focus was on the
address field in 30 of 30 runs. Read at once, it was on the address
field in 16 and still on Save in 14; the log shows it moving 2 to 14 ms
after the field is enabled again.

So the script now waits up to two seconds for focus to reach the field,
and fails if it does not. `host-contact-proof.mjs` had the same kind of
check after the same kind of refusal (`web/src/shell/HostContact.tsx`
moves focus the same way) and got the same change, although it had not
failed. With the change, each of the two ran three times on this build:
159 PASS, 0 FAIL, 0 page errors every time. The page's code is not
changed.

## A proof that stopped, and the fix it led to

On the build one commit earlier (`c087f2a`), the same run had the other
fourteen as in the table (the alerts script with 159 and 0) and
`files-several-proof.mjs` stopped:

    FAIL  keyboard 1440: when the folder's list arrives, focus stays on Move here  [move-folder]

and then waited 20 seconds for a control and ended
(`files-several-c087f2a-first-run-transcript.txt`; the local folder's
path is cut from its stack trace). Run alone three more
times on that build, it passed (367 passed, 0 failed), stopped at the
same check at 390 px, and passed. The machine was idle (load 0.35), so
it was not load. Earlier in this batch's integration one run of
`files-find-move-proof.mjs` had stopped once at a check of the same kind
("after opening a folder focus is on its first folder"); that transcript
was not kept, and the script passed in the runs kept here.

The cause is in the Move form of Files, which is from an earlier batch
(`ux-daily-tools`, extended in `ux-alerts`), not in the script. Opening
a folder removes the control that was pressed. The dialog then takes
focus for itself twice: at once, and again about 40 ms later, from
wherever focus is by then. So focus was taken from "Move here" after a
quick Tab (and the list's arrival then put it on the first folder), or
from the first folder of a list that arrived quickly.

`files-move-focus/` holds the measurement. The probe is
`files-several-proof.mjs` cut down to its keyboard part, repeated, with
every `focusin` and `focusout` logged with its time; the two `.diff`
files are the changes to the script (`patch <a copy of the script> <
slow-list-probe.diff`). Stand-in API answers and `vite preview`, as
above.

| Probe | Before (`c087f2a`) | After (`dd673a9`) |
| --- | --- | --- |
| The folder's list takes 1.2 s; Tab to "Move here" meanwhile; where is focus when the list has arrived? | on "Move here" in 13 of 20 runs, on the first folder in 7 (`before-slow-list-1.log`, `before-slow-list-2.log`) | on "Move here" in 12 of 12 (`after-slow-list.log`) |
| The list arrives at once; where is focus 600 ms after Enter? | on the first folder in 5 of 6 runs, on the dialog in 1 (`before-quick-list-0ms.log`); with the list 20 ms and 60 ms late, on the first folder in 6 of 6 each | on the first folder in 16 of 16 (`after-quick-list.log`) |

The fix is commit `dd673a9`: the form puts focus on its "Destination"
label before the pressed control goes, so the dialog has nothing to take
back. Nothing else in Files changes, and that script was not changed:
the table at the top is the run on the build with the fix.

Not measured: a real keyboard and a screen reader (what is announced
when focus waits on "Destination"), and browsers other than the
Chromium that Playwright ships.
