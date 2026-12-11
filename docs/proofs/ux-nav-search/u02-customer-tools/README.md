# A customer's Home: website cards, tools in groups, a tool search (ux-nav-search, u02)

What was run: `npm run panel:build`, `vite preview` on 127.0.0.1 from
`web/`, then
`node customer-tools-proof.mjs <origin> after <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic JSON
in the shapes the panel's parsers accept. A restricted session is refused
every route that `customer-routes.json` does not open to customers, as the
server does.

It ran twice:

- on the unit's own build (base `e08b136` plus this unit):
  `unit-transcript.txt`, 93 PASS, 0 FAIL. This run also compares the
  admin's Home with the base build, pixel for pixel, at 390 and 1440 px:
  no pixel differs.
- on this branch (the sidebar unit, main's Updates page and this unit
  together): `integrated-transcript.txt`, 89 PASS. Its two FAIL lines are
  the comparison of the admin's Home with the base build, which does not
  apply here: the sidebar unit changes the admin's sidebar on purpose, and
  its own proof (`../u01-admin-nav/`) covers the admin.

The checks cover, at 390 and 1440 px:

- one WordPress website: every tool tile with its address, and that a
  link that leaves the panel opens a new tab with `noopener noreferrer`;
- one PHP website: no WordPress admin tile or button;
- three websites: picking a card moves the "Working on" mark and every
  tile's address, the pick survives a reload, Enter on a card picks it,
  and Visit can still be clicked on a card;
- five websites: three cards and "All websites (5)";
- "Search your tools": "ftp" leaves File manager, "ssl" leaves Domains and
  SSL, "zzz" shows "No tool matches" with Clear search, and Escape clears
  the field;
- the "At a glance" column: the login, the Customer chip, each website's
  state, disk space against its limit and traffic this month;
- no tile leads to a route the customer table refuses, and following
  every tile sends no admin-only request;
- nothing overflows the page, and the browser console stays clean.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `three-1440-first-screen.png`: three websites, one picked, with the
  tools and the account column.
- `three-390-first-screen.png`: the same on a phone.
- `search-ftp-390.png`: "ftp" typed in "Search your tools".
- `five-1440.png`: five websites, three cards and "All websites (5)".

Not run: the dev VM and its QA scripts, a real panel server or broker,
and an admin viewing as a customer on this Home. Right-to-left layout was
not checked by eye.

Open question for the maintainer: with more than three websites, only the
three cards shown can be picked on Home (the picked one always keeps a
card); the others are opened from "All websites".
