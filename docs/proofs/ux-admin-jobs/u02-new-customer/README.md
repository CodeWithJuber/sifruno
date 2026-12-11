# New customer as one job (ux-admin-jobs, u02)

What was run: `npm run panel:build`, `vite preview` on 127.0.0.1 from
`web/`, then
`node new-customer-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic JSON
in the shapes the panel's parsers accept. No panel server, root broker or
dev VM is involved. The setup link in the pictures is synthetic (43
letters "s").

It ran twice:

- on the unit's own build (the contract commit plus this unit):
  `unit-transcript.txt`, 139 passed, 0 failed;
- on this branch, with the other two units and the root's changes:
  `integrated-transcript.txt`, 167 passed, 0 failed. The script grew at integration by
  one check at every dialog screenshot: nothing sticks out of the dialog
  sideways.

The checks cover, at 390 and 1440 px, as an admin and as a customer:

- the job's three named steps, the free websites first, and who each
  other website already opens for;
- with no website free: "Make a new website for this customer" opens
  `/websites/new?customer=<name>`, the name stays through the setup's
  page, and "Continue with <name>'s login" comes back to the job with the
  website picked and the username kept; the job's values then leave the
  address;
- from a new website's ready page: "Give a customer a login to it";
- the create sends `POST /api/v1/session/customers` with exactly
  `username` and `websites` and the CSRF header;
- the last step says what the link is for, that it works once for 24
  hours, and what to tell the customer; the link is in no `href`, `src`
  or `action`, and there is no `mailto:`;
- each dead end says what happened, why and the next step: username
  taken, a website given to someone else meanwhile, the 500-login limit
  (on the list and from the server), a website removed meanwhile, and a
  login made whose answer was lost, where "Make the link again" sends
  `POST /api/v1/session/customers/{username}/setup-link` with `{}`;
- bad values in the address are ignored;
- a customer is offered none of it;
- the whole job works with Tab, Enter and Space alone.

Clicks for a new website plus its customer login, typing not counted:
6 in this run (New customer, Make a new website for this customer, Create
website, Continue, Create login, Copy link). Before, by reading the code
and not by a run: 8.

Found at integration, and fixed on this branch: with no website free, the
form was wider than its dialog at 390 px and was cut off on the right. The
unit's run passed because it measured the page's width, which a dialog
above the page does not change. With the new check, the build without the
fix fails for two states at 390 px (`before-fix-transcript.txt`, 165
passed, 2 failed).

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `a-1-form-390.png`, `a-1-form-1440.png`: the job as it opens.
- `a-3-link-390.png`: the setup link step.
- `b-1-no-free-390.png`: no website free, after the fix.
- `b-3-ready-1440.png`: a new website's ready page, made for a customer.
- `d-lost-390.png`: a login made whose link was lost.
- `d-meanwhile-390.png`: a website given to someone else meanwhile.

Not run: the dev VM and its QA scripts (`customer-login.qa.mjs` and
`wordpress-wizard.qa.mjs` were only read: the test ids they use are kept),
a real panel server or broker, a PHP website made through the hand-off,
copying to the clipboard, dark theme, right-to-left layout and a screen
reader.

Open questions for the maintainer:

- A new website's ready page does not go back to the job by itself. It
  shows "Continue with <name>'s login" as its main action, so the HTTPS
  and DNS notes are not skipped. That costs one click.
- The page's heading still says "Customer logins".
- "Made by this request" is decided by reading the list again: the
  username was not there before and is there now with exactly the chosen
  websites.
