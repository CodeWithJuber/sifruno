# An admin changes a website's limits from its Settings (ux-admin-jobs, u01)

What was run: `npm run panel:build`, `vite preview` on 127.0.0.1 from
`web/`, then
`node site-limits-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic JSON
in the shapes the panel's parsers accept. No panel server, root broker or
dev VM is involved.

It ran twice:

- on the unit's own build (the contract commit plus this unit):
  `unit-transcript.txt`, 137 PASS, 0 FAIL;
- on this branch, with the other two units and the root's changes:
  `integrated-transcript.txt`, 159 PASS, 0 FAIL. The script grew at integration by
  the checks for the Overview's "Change limits" link.

The checks cover, at 390 and 1440 px:

- the section says the limits in force, and "Change limits" opens the
  form in place with the first field in focus;
- the line under the fields follows what is typed; "Use the defaults"
  sets 100 processes, 1 GB and 1 CPU;
- a value outside its range shows the range next to the field, and Save
  moves focus to the first such field without sending anything;
- the request is `POST /api/v1/accounts/{id}/plan` with exactly `plan`
  (read from `GET /api/v1/accounts` and sent back unchanged), `limits`
  (three whole numbers), `expected_revision` and `reason`, with the CSRF
  header; an empty note sends the fixed reason;
- after a change the page shows the new limits without reading the
  website again, announces the result, and puts focus on the section's
  heading;
- a stale revision says what happened, why and the next step, and offers
  "Reload this website"; a plan name that cannot be read offers Try again
  and nothing is guessed;
- a website whose hosting account needs a check gets one line and no
  form;
- a customer, and an admin viewing as a customer, see no Limits section
  and no "Change limits" link, and the account list is never asked for;
- the whole form works with the keyboard alone;
- the Overview's "Change limits" link opens Settings at `#limits`, focus
  lands on the Limits heading, Tab then reaches "Change limits", and the
  Overview's own Limits line keeps its words.

Found at integration, and fixed on this branch: the link first left focus
on the tab's "Settings" heading, not on Limits. The checks above failed
for it (5 FAIL) before the fix.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `section-390.png`, `section-1440.png`: the section at rest.
- `form-live-390.png`, `form-live-1440.png`: the form with new values and
  the line that follows them.
- `out-of-range-390.png`: a value outside its range.
- `stale-390.png`: a stale revision.
- `after-change-1440.png`: the section after a change.
- `from-overview-390.png`: Settings as the Overview's link opens it.

Not run: the dev VM and its QA scripts, a real panel server or broker (so
the systemd limits and the PHP restart were not observed), dark theme,
right-to-left layout and a screen reader.

Open questions for the maintainer:

- The plan's name is not shown and cannot be changed here. Should "Plan"
  become a visible choice?
- Should `GLOSSARY.md` gain "Limits"?
