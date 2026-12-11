# Act on a website from its row, and find customers in the search (ux-admin-jobs, u03)

What was run: `npm run panel:build`, `vite preview` on 127.0.0.1 from
`web/`, then
`node row-actions-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic JSON
in the shapes the panel's parsers accept. No panel server, root broker or
dev VM is involved.

It ran twice:

- on the unit's own build (the contract commit plus this unit):
  `unit-transcript.txt`, 140 PASS, 0 FAIL;
- on this branch, with the other two units and the root's changes:
  `integrated-transcript.txt`, 146 PASS, 0 FAIL.

The script changed at integration in two places. With the New customer
unit in the same build, "Give a customer a login" now opens that job with
the website picked and the job's values leave the address; the unit's run
could only check the address asked for. And a partly deleted website with
no customer no longer offers a new login.

The checks cover, at 390 and 1440 px:

- the admin's row menu in three groups (Open, Customer, Change), with
  the existing entries and test ids kept;
- "View as customer" with one login sends `POST /api/v1/session/view-as`
  with `{username}`; with several it opens Customers filtered on the
  website;
- "Give a customer a login" for a website with none opens the New
  customer job with that website picked, and sends nothing;
- "Suspend…" asks the Settings tab's own question and sends exactly
  `state` and `expected_revision` with the CSRF header; "Resume" is sent
  at once; the server's answer replaces the row and the outcome is
  announced;
- a refusal, a stale revision and a 503 name the website, give the
  reason and the next step, and offer "Read the list again";
- the Settings tab's own Suspend still works with the shared dialog;
- Ctrl+K finds a customer by username, by a website's domain and by an
  alias, and opens Customers filtered on that login; when the customer
  list cannot be read, search still finds pages and websites;
- a customer, and an admin viewing as a customer, get the menu as it
  was, and the customer list is never asked for;
- the row menu by keyboard alone (1440 px only);
- nothing overflows the page.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `row-menu-one-customer-live-390.png`,
  `row-menu-one-customer-live-1440.png`: the grouped menu.
- `row-menu-no-customer-1440.png`: a website with no customer.
- `row-suspend-dialog-390.png`: the question before Suspend.
- `row-refusal-390.png`: a refused change.
- `row-give-login-job-390.png`: the New customer job opened from a row.
- `search-customer-by-domain-1440.png`: a customer found by a domain.

Not run: the dev VM and its QA scripts (`wordpress-wizard.qa.mjs` was
only read: the four test ids it uses in the row menu are kept), a real
panel server or broker, the row menu by keyboard at 390 px, dark theme,
right-to-left layout and a screen reader.

Open question for the maintainer: with several customers on a website,
"View as customer…" opens Customers filtered on the website. Should it
list the usernames in the menu instead?
