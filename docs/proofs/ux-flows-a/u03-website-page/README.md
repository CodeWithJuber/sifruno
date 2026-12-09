# One website's page: whose it is, its usage, and steps each reader can take (ux-flows-a, u03)

What was run: `npm run panel:build` on this branch (the customer Home, the
admin lists and this page together), `vite preview` on 127.0.0.1:4105 from
`web/`, then
`node website-page-proof.mjs http://127.0.0.1:4105 <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic JSON
in the shapes the panel's parsers accept. A restricted session is refused
every route that `customer-routes.json` does not open to customers, as the
server does.

The checks cover:

- every tab (Overview, Domains and SSL, Files, Databases, Backups, Cron
  jobs, Logs), as the admin and as a customer, on a running and a
  suspended website, at 390 and 1440 px;
- the admin's Customer line with one login, two logins and none, a list
  that could not be read, and Try again;
- "View as customer": exactly one POST to `/api/v1/session/view-as` with
  body `{"username":…}` and the CSRF header, then `/websites` with the
  viewing-as bar; a refused switch stays on the page;
- a customer asks for no logins and is shown no link to a screen it cannot
  open;
- the disk warning at 79, 80, 88, 95 and 100% and with no limit;
- nothing overflows the page or crosses its card's edge.

Result: `integrated-transcript.txt`, 500 PASS, 0 FAIL.

Screenshots (deviceScaleFactor 2):

- `admin-customer-line-one-1440.png`: whose website it is, with View as
  customer.
- `customer-suspended-overview-390.png`: what a customer reads on a
  suspended website: only the host can resume it, and no dead-end button.
- `customer-usage-88-technical-open-1440.png`: Usage and limits at 88%,
  with Technical details open.
- `admin-usage-full-1440.png`: a full disk.

Not run: the dev VM and its QA scripts, and a real broker or real
websites. Right-to-left layout was not checked by eye; no physical CSS
properties were added.
