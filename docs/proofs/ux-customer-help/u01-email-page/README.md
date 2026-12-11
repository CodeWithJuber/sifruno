# An honest Email page (ux-customer-help, u01)

A customer who comes from cPanel looks for Email first. Sifruno hosts no
mailboxes yet, so the panel had nothing under that name. The Email page
(`/email`) now says so plainly: where the customer's email lives, what
this panel does and does not do for it, what to check in DNS before the
domain points here so that mail keeps arriving, how a website sends
email, and who to ask. It has no control and makes no request of its
own beyond the host's contact.

A customer has Email in its menu. An admin reaches the same address
from Settings, Other settings, and from the search; the admin's view
gives the server's side, what customers are told, and what each kind of
move leaves out.

**Rules, in node tests** (`web/src/lib/email-page.test.mjs`, run with
`node --test web/src/lib/*.test.mjs`): every sentence of both views, the
four states of the host's contact (set, empty, not read yet, could not
be read), and the facts the sentences rest on, each tied to the file
that shows it: `scripts/install/install.sh` (no mail server, which ports
the firewall opens), `internal/hostaccounts/migrate.go`,
`internal/wizard/migrate.go` and `internal/cpmove/read.go` (what each
kind of move carries), `internal/dnshost/zone.go` (the shape of a zone
made the cPanel way: MX names the domain, SPF says `+a +mx`), and
`cmd/sifruno/main.go` (the WHM API's email calls still answer).

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node email-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic
JSON. No panel server, root broker or dev VM is involved.

- the unit as first built: 168 PASS, 0 FAIL;
- after the review's findings were fixed (see "Found by review"), with
  the script extended: 320 PASS, 0 FAIL on the unit's build;
- on this branch, with the other two units and the root's changes, and
  with the root's added sentences in the expected lists:
  `integrated-transcript.txt`, 338 PASS, 0 FAIL, 0 page errors.

The checks cover, as a customer and as an admin, at 390 and 1440 px:

- **The menu.** A customer's menu is Home, Websites, Files, Email, and
  Email is lit on the page. An admin's menu has no Email entry; the row
  in Settings, Other settings opens it.
- **The words.** The lead ("This panel does not handle email" for a
  customer, "Sifruno does not host email" for an admin), the headings in
  order (one h1, then h2), and each sentence the page must say.
- **The host's contact.** With a contact set, the customer's page names
  the host and its email, phone and support page are links. With none,
  it says the panel has no contact and to use the details given with the
  login. While the contact is being read, and after a failed read, the
  page says nothing about it either way.
- **What a customer cannot reach.** No link to an admin screen, and no
  request the customer's route table refuses.
- **No control.** No button or form field on the page.
- **Layout.** No horizontal scroll at either width.

Screenshots are from the run on this branch: `customer-email-390.png`,
`customer-email-1440.png`, `admin-email-1440.png`.

## Found by review

A second reader went through the first build against the code and
general DNS behaviour. What changed:

- **The first build could have cost a customer its incoming mail.** It
  said to leave the MX record as it is. In a zone made the cPanel way,
  the MX record names the domain itself, so changing the domain's A
  record to this server moves incoming email here, where none is
  received. The page now puts the MX check first: when the record names
  the domain or an alias of it, give the mail server a name of its own
  with an A record at the current mail server, point the MX record at
  it, and only then change the website's records. An SPF record that
  says `a` or `mx` changes meaning with the same change, and the page
  says to ask the email provider what it should say.
- **The move page gave the same wrong advice** at its Cutover step, and
  so did the line a move writes in its history. Both are corrected on
  this branch, each in its own commit marked "needs human review".
- The page said "one DNS record"; it now names the A record, www, and
  AAAA records.
- Mailboxes on an old host end when that hosting account is closed; the
  page now says so.
- The first build said "the panel has no contact for your host" while
  the contact was still being read, and after a read that failed.
- Email was in the admin's menu as well, which the plan in
  `docs/ux-workflows.md` does not have.

The root then added one more case the review's fix did not cover: a
name an email program or webmail uses (mail, webmail, autodiscover) is
often an alias (CNAME) of the domain, and follows it to this server in
the same way. Both views and the move page's Cutover step say so.

The same reading found that the full-disk alert said "email cannot be
received". This server receives no email, so the alert no longer says
it.

## Not run

- The DNS advice rests on general DNS behaviour and on the shape of a
  cPanel zone as `internal/dnshost/zone.go` writes one. It was not run
  against real DNS, a real mail server or a real cPanel zone.
- No panel server, root broker or dev VM. A screen reader, a touch
  device, the dark theme and a right-to-left language were not tried.
- `scripts/devvm/proofs/customer-login.qa.mjs` expects the customer's
  menu and was updated for the new entry; it needs the dev VM and was
  not run.
