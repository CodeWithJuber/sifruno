# Switch website from a website's header (ux-daily-tools, u01)

What was run: `npm run panel:build`, `vite preview` on 127.0.0.1 from
`web/`, then
`node website-switcher-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic JSON
in the shapes the panel's parsers accept. No panel server, root broker or
dev VM is involved.

It ran twice:

- on the unit's own build: `unit-transcript.txt`, 125 PASS, 0 FAIL;
- on this branch, with the other two units and the root's changes:
  `integrated-transcript.txt`, 125 PASS, 0 FAIL.

The checks cover, at 390 and 1440 px:

- "Switch website" sits beside the website's name in the header, and the
  name, the button and the opened list stay on the screen;
- the list holds the other websites (not the open one), each with its
  state when it is suspended or partly deleted, and a line with the count;
- the filter finds a website by its name and by another of its domains,
  and says which domain matched;
- choosing a website opens it on the same tab (Files to Files); the old
  website's folder and `#` are dropped; a website without that tab opens
  on its Overview;
- after the switch, focus is on the new page's heading and the live
  region says "Switched to <domain>, <tab>.";
- switching reads the website list once in a session (kept for 60
  seconds) and sends nothing but reads;
- the whole job by keyboard alone;
- a customer with several websites gets the same switcher; a login with
  one website gets none;
- 200 websites: 50 rows are drawn, the count line says so, typing
  narrows them, and the list opens in under a second;
- a list that cannot be read says so, with a way to try again.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `a-header-390.png`: the button in the header.
- `b-open-390.png`, `b-open-1440.png`: the list open.
- `c-filtered-390.png`: found by another domain.
- `d-after-switch-1440.png`: the same tab of the chosen website.
- `g-customer-open-390.png`: a customer's list.
- `i-200-390.png`: 200 websites.
- `j-failed-390.png`: the list could not be read.

Known edges, left as they are:

- The list is kept for 60 seconds, so a website deleted or suspended in
  that minute can still be offered, or shown with its old state. Opening
  it then shows the website's own page, which is read fresh.
- If the chosen website fails to load, the "Switched to" announcement
  waits until that website's page next loads.
- At 390 px the button sits on its own row under the name.

Changed by the next batch (ux-alerts): before typing in the filter, the
script now waits until the filter has focus. It used to type as soon as
the list was visible, and on a busy machine the letters went to the
switcher's button, the filter stayed empty and the script opened the
first website in the list. The page did what it was asked; one run in
three stopped there. With the wait, five runs in a row passed (PASS 125,
FAIL 0 each); one is kept in
`../../ux-alerts/regressions/website-switcher-transcript.txt`. The
transcripts here are from before that change.

Not run: the dev VM and its QA scripts, a real panel server or broker,
dark theme, right-to-left layout and a screen reader.
