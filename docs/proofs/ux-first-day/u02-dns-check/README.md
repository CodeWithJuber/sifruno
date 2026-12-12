# "Check now": where a website's domain points (u02-dns-check)

The Main domain card on a website's Domains and SSL tab gets "Check
now", for an admin and for the website's customer. The panel asks DNS,
from this server, where the website's domain and its www point now.
Under each record line it says one of:

- Points here;
- Points here and somewhere else, with the addresses DNS gave;
- Points somewhere else, with the addresses DNS gave;
- No record yet;
- Could not be checked, with why (the lookup's own words are under
  Technical details).

It also says when the check ran and that "not yet" right after a change
is normal.

The server route is `GET /api/v1/websites/sites/{account_id}/dns-check`
(`internal/api/dns_check.go`):

- It looks up only the website's own domain and its www, never a name
  taken from the request.
- A website may check once every 5 seconds, and the server runs at most
  8 checks at once. Past either limit it answers 429 with Retry-After.
- A customer may check only their own websites. Another website answers
  404, as a missing one does.

`dns-check-proof.mjs` drives the built panel in Chromium at 390 px and
1440 px, as an admin and as a customer. Its dns-check answers are the Go
handler's own (`go-answers.json`): status, Retry-After and body, byte
for byte. They were captured with `capture-go-answers_test.go.txt`,
which runs in a scratch copy of `internal/api` with the tests' fake
resolver, so no real DNS is asked. Every other `/api/` request gets the
shapes of `docs/proofs/ux-plain-words/u01-point-domain`.

```console
NODE_PATH=/opt/node22/lib/node_modules node dns-check-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json go-answers.json
```

`integrated-transcript.txt` is its run on `claude/ux-first-day`: 442
passed, 0 failed.

Screenshots:

- `admin-1440-one-points-elsewhere.png`: the domain points here and
  www somewhere else, with the addresses;
- `customer-390-no-record-yet.png`: a customer's website with no record
  yet;
- `admin-390-could-not-be-checked.png`: one name's lookup timed out and
  the other's failed, each with Technical details;
- `customer-390-too-soon-429.png`: checked again too soon, with how long
  to wait;
- `admin-390-elsewhere-rtl.png`: the card in a right-to-left layout.
