# The panel's words (ux-plain-words, u02)

The panel still showed words from how it is built: "operator", "native
ZIP", "inventory", "broker", "site" next to "website", and internal
service names in the first sentence of an error. A person who does not
know Sifruno's insides could not tell what was meant. This unit changed
the sentences a person reads, screen by screen, and nothing else:

- **Websites screens** say "website", and "PHP website" where the type
  matters. An internal service's name sits under Technical details.
- **Backups screens** keep restic under Technical details and drop
  "native" and "inventory".
- **The older static site screens** under More (Static sites (old),
  Static site files (old), Static site backups (old)) now say "static
  site ZIP made by Sifruno", "list", "admin" and "access key" in place of
  "native ZIP", "inventory" and "operator".
- **The tour and the older admin screens** drop operator, native,
  inventory and broker.
- **A customer** reads "your host" where the server hands a step to
  whoever runs it (`serverWordsForCustomer`, `web/src/lib/your-host.ts`).
  An admin still reads the server's own words.

**A guard test** (`web/src/lib/panel-words.test.mjs`) parses the screens
a person can reach and the modules whose words they show, and fails on a
retired word in any sentence a person reads. Identifiers, URLs and text
under Technical details are not checked.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node panel-words-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
Every `/api/` request is answered in the browser with synthetic JSON. No
panel server, root broker or dev VM is involved.

- the unit's build: 119 PASS, 0 FAIL;
- on this branch, with the other two units and root's changes:
  `integrated-transcript.txt`, 119 PASS, 0 FAIL.

For each screen whose words changed, as the reader who sees it, at 1440
and 390 px: the new words are shown, no retired word is in the visible
text, a customer makes no request the route table refuses, and there is
no horizontal scroll.

Screenshots from the run on this branch: `websites-customer-390.png`,
`websites-503-customer-390.png`, `static-sites-1440.png` and
`tour-websites-390.png`.

Not run: a real server, the dev VM. `scripts/verify-zip-recovery.mjs`,
whose labels follow the static site import's new words, was not run: it
needs a candidate build of the whole panel server.
