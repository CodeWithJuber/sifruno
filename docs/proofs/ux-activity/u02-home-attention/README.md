# The admin's Home shows what the server's checks found, and Settings has sections (ux-activity, u02)

This unit changes the panel only; the server's checks and their route
are the ones the alerts batch added.

**In unit tests** (`node --test web/src/lib/*.test.mjs`):
`home-model.test.mjs` (which findings join "Needs attention", which are
already Home's own, the order, when "Nothing needs attention" may show),
`settings-sections.test.mjs` (the four sections, their addresses and the
words the search finds them by) and `alerts-api.test.mjs`.

**In a browser.** `npm run panel:build`, `vite preview` on 127.0.0.1 from
`web/`, then
`node home-attention-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic
JSON in the shapes the panel's parsers accept. No panel server, root
broker or dev VM is involved.

It ran on the unit's own build three times (`unit-transcript.txt` is the
third: 210 passed, 0 failed) and on this branch
(`integrated-transcript.txt`: 210 passed, 0 failed).

The checks cover, at 390 and 1440 px:

- Home's "Needs attention" includes what the server's checks found: a
  failed backup joins the list; a full volume and an expired certificate
  that Home already shows are listed once, not twice; what stops visitors
  comes first;
- each finding links to the screen that fixes it; "Alert settings" and,
  when no webhook is saved, "Get these as messages" open Settings at
  Alerts;
- when the checks cannot be read (403, 503, no answer) one quiet line
  says the list may be missing something, with Try again, and "Nothing
  needs attention" is not shown; the rest of Home still draws;
- Home does not wait for the checks: the strip and the websites draw
  first and a late finding joins the list;
- a customer's Home and an admin viewing as a customer ask the checks for
  nothing;
- Settings has a list of its four sections (Your business, Alerts, AI
  spending, Other settings). A click or Enter jumps to the section, puts
  focus on its heading and writes it in the address (`/settings#alerts`),
  so Back and a shared link work; on a wide screen the list stays in
  view; with reduced motion the jump is not animated;
- the search (Ctrl+K) finds a section by its name and by what is in it
  ("Webhook", "Support email") and opens it;
- nothing overflows the page.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `home-three-findings-1440.png` and `home-three-findings-390.png`.
- `home-alerts-unread-503-390.png`: the checks could not be read.
- `settings-top-1440.png`: the section list.
- `palette-webhook-1440.png`: the search finding Alerts by "Webhook".

Changed at integration:

- the search opened a section through `?section=` and a second
  navigation; it now opens `/settings#alerts` directly, and the page no
  longer reads `?section=`;
- a login that does not read the checks at all (nobody today) no longer
  loses "Nothing needs attention";
- on a phone, a website's row on Home broke its domain in the middle of a
  word ("blog.example.co / m"); the name now keeps its own line.

Not run: the dev VM and its QA scripts, the real `sifruno` binary with
its checks on a real server, dark theme, right-to-left layout and a
screen reader.

Known and left:

- the alerts text says "GB" where Home says "GiB" for the same volume;
- in the search, a section's group label and hint both read "Settings".
