# Your business: the host's name and contact (ux-daily-tools, u03)

Two kinds of proof.

**The server, in Go tests through `api.New`** (`internal/api/host_contact_test.go`,
`internal/hostcontact/contact_test.go`), run with
`go test ./internal/hostcontact/ ./internal/api/ -race -count=1 -skip 'TestRootOnly|TestNative'`:

- an admin saves and reads back; a customer reads and is refused a save
  (403 `customer_not_allowed`), on loopback and over the HTTPS listener;
  an admin viewing as a customer likewise, and saves again after going
  back;
- no session: 401 on both routes, loopback and HTTPS;
- a valid API token (one that reads `/api/v1/server`) is refused on both
  routes (403 `token_not_allowed`), loopback and HTTPS;
- a save without the CSRF header, with a wrong one, or from another
  origin is refused; PUT is 405;
- each field at its limit (name 80 and 81 bytes; `https://` accepted;
  `http:`, `javascript:` and `user:pass@` refused; a control character
  refused); an unknown key, a missing or textual revision refused; the
  record unchanged each time;
- a stale save is 409 and changes nothing; no store is 503; a damaged
  file is 503, is not overwritten, and its path is told to an admin only;
- the file is 0600 in a 0700 folder; 60 concurrent saves leave one whole
  record at revision 60.

With the new block in the request gate turned off, five of these tests
fail (the unit's agent ran that; it was not rerun at integration).

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node host-contact-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic JSON
in the shapes the panel's parsers accept. No panel server, root broker or
dev VM is involved.

It ran twice:

- on the unit's own build: `unit-transcript.txt`, 159 PASS, 0 FAIL (run 3;
  run 1 had 6 failures, all fixed: hidden screen-reader text widened a
  link, focus did not move after the server refused a field, and the
  script's own reload doubled the reads; run 2 timed out on a wrong
  selector in the script);
- on this branch, with the other two units and the root's changes:
  `integrated-transcript.txt`, 159 PASS, 0 FAIL, 0 page errors.

The checks cover, at 390 and 1440 px:

- Settings opens with "Your business": four fields, a preview of what
  customers see, and Save, all by keyboard alone;
- a field that is wrong is named under the field and gets focus, before
  anything is sent; a field the server refuses likewise;
- the save sends exactly the four fields and `expected_revision`, with
  the CSRF header; a stale save changes nothing and offers "Load what is
  saved now";
- a customer's Home and the foot of its menu (the opened menu on a
  phone) show "Your host" with the name, a `mailto:` link, a `tel:` link
  and the support page, which opens in a new tab with
  `noopener noreferrer`;
- with nothing set, or when the read fails, a customer sees what it saw
  before and no error;
- an admin viewing as a customer sees the customer's view, and Settings
  says the page is for the server's admin;
- nothing overflows the page or the opened menu.

Screenshots (deviceScaleFactor 2, whole page), from the run on this
branch:

- `settings-filled-preview-390.png`: the form with its preview.
- `settings-saved-1440.png`: after a save.
- `settings-refused-390.png`: a field the server refused.
- `settings-stale-390.png`: someone else saved first.
- `customer-home-390.png`: a customer's Home.
- `customer-menu-host-390.png`: the foot of a customer's menu on a phone.
- `viewing-as-settings-1440.png`: an admin viewing as a customer.

Changed at integration: the hint under Business name gives the length in
letters ("Up to 80 letters; fewer in scripts such as Arabic or Hindi"),
not bytes.

Changed by the next batch (ux-alerts): a customer's sentences name the
host, so the script's check of Home's help line now expects "Contact
HostLelo (your host)." where it expected "Contact your host." The
transcripts here are from before that change.

Not run: the dev VM and its QA scripts, the real `sifruno` binary on a
state folder (who may call what rests on the handler tests above), dark
theme, right-to-left layout and a screen reader.

For the maintainer:

- the routes and the customer table are in their own commit, marked
  "needs human review";
- an API token cannot read the record. A billing system that wants to
  show the host's name would need the route added to the token areas;
- other screens still say "your host" in their sentences; `hostLabel` in
  `web/src/lib/your-host.ts` can put the name there later.
