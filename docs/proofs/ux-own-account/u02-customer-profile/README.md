# A customer's name and contact email (ux-own-account, u02)

An admin can keep a name and a contact email on each customer login, for
the admin's own records. Before, Customers showed only usernames, so an
admin with many customers could not tell who "kim" was.

- New customer asks for both, optional, beside the username; its first
  step is now "1. Customer".
- A customer's row in Customers offers "Edit name and email". The list
  shows the name beside the username and the email under it.
- The filter and the search (Ctrl+K) find a customer by name or email.
- The panel sends no email to the address, and the customer never sees
  either value.
- `internal/operator`: `customerRecord` gains `Name` (at most 100
  characters, no control characters) and `Email` (one @, at most 254
  characters, no spaces), both left out of `customers.json` while empty;
  `POST /api/v1/session/customers/{username}/profile` is admin only
  (needs human review).
- Root's commit adds the route to the session guard, its spec and its
  Activity line ("Changed the name and email kept for a customer login").

The customers file stays version 1. Once any login has a name or email,
an earlier panel refuses the file at start until the fields are removed;
see `internal/operator/README.md` and the changelog.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node customer-profile-proof.mjs <origin> <out-dir> <customer-routes.json>`.
The script answers every `/api/` request with five customers, among them
a long name, a right-to-left name and a customer with neither value.

Cases, at 390 and 1440 px:

- (a) the list;
- (b) and (c) New customer with and without a name and email;
- (d) New customer refused, by the panel and by the server;
- (e) edit name and email, saved;
- (f) edit refused by the panel and by the server, each at its field,
  with focus on it;
- (g) the edit failed: the server could not save the logins (503);
- (h) the filter by name, by email and with no match;
- (i) Ctrl+K by name and by email;
- (j) keyboard only;
- (k) an older server whose list has no name or email;
- (l) a customer and an admin viewing as a customer: no name, email or
  Edit is shown, and nothing asks for the customers list or the profile
  route.

Results: the unit's run and the run on this branch
(`integrated-transcript.txt`): 243 passed, 0 failed.

Screenshots: `a-list-1440.png`, `e-edit-390.png`,
`h-filter-email-390.png` and `l-customer-390.png`.

Not run: a real server, the account service, the dev VM.
