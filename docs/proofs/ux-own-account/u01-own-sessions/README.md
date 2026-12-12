# Where you are signed in, for a customer (ux-own-account, u01)

A customer's Account now has "Where you are signed in": each browser its
login is signed in on, this browser first, then newest first; when each
signed in, when it ends, and which are kept signed in. "Sign out" ends
one other session and "Sign out everywhere else" ends all but this
browser. Before, only an admin had this list; a customer could end its
other sessions only by changing its password.

- `internal/operator`: a customer's session lists and ends only its own
  login's sessions. A handle it does not manage answers 404
  `session_not_found`, and an admin viewing as a customer gets 403
  `admin_only` (needs human review).
- `GET /api/v1/session/sessions`, `POST /api/v1/session/sessions/{id}/revoke`
  and `POST /api/v1/session/revoke-others` are open to a customer
  (`internal/api/customer_routes.go`, `web/src/lib/customer-routes.json`,
  root's own commit, needs human review).
- An admin's Account points to Security, where its own sessions are. An
  admin viewing as a customer reads that the sessions are the customer's
  own, and the panel does not ask for them.
- Account's errors end with the reader's own next step: the customer's
  host by name, or the admin's Sifruno services.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node own-sessions-proof.mjs <origin> <out-dir> <customer-routes.json> <base customer-routes.json>`,
the base table being the one on `main` before this change. The script
answers every `/api/` request with alice's three sessions and refuses any
request the route table would refuse a customer.

Cases, at 390 and 1440 px: the list; sign out one; sign out everywhere
else (with its confirmation); a session already gone; no answer from the
server; the list failing; a refused request; the base table (where the
page must not ask for the sessions); an admin's Account; view as a
customer; keyboard only at 1440 px; right to left at 390 px.

Results:

- the unit's first run: 121 passed, 9 failed. The failures were the
  panel shell's three server readings (platform, server, services),
  which go out once at first paint before the shell has read the
  session (`web/src/shell/AppShell.tsx`, not this unit's file). The
  script now counts them apart and checks they go out only that once;
  gating them on the session is in the next batch (ux-attention);
- the unit's later runs and the run on this branch
  (`integrated-transcript.txt`): 131 passed, 0 failed.

Screenshots: `customer-list-390.png`,
`customer-confirm-others-1440.png`, `customer-signed-out-others-390.png`
and `view-as-account-1440.png`.

Not run: a real server, the account service, the dev VM.
