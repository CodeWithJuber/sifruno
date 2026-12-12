# The server's words, third pass (u02-server-words-3)

More failures that a website's customer reads as well as an admin now say
what happened and why in words true for both, with the admin's own step
under Technical details:

- B1: a failed backup and a failed restore on the Backups tab;
- E1, E2: a cPanel backup file that could not be made (disk space, a
  database), with a step for each problem in the problem's new optional
  `next` field;
- H1: Always use HTTPS refused because the website was suspended or
  changed meanwhile (409): the server's reason is shown, and the panel
  says it has read the website again;
- H2, S1, S2, S3: no connection to the server while saving Always use
  HTTPS, signing in, checking the sign-in, or opening a setup link.

On every customer page load the proof also checks that no request goes
to `/api/v1/platform`, `/api/v1/server` or `/api/v1/services` before the
sign-in check answers: the shell now waits for it, so a customer sends
none of the requests the server refuses a customer.

`server-words-3-proof.mjs` answers each `/api/` request in the browser.
The JSON for B1, E1, E2 and H1 (`payloads/`) is what the unit's Go
handlers answered in a temporary test that was not committed. Names are
example.com; the CSRF value is 43 letters "c" and the setup link secret
43 letters "s".

```console
NODE_PATH=/opt/node22/lib/node_modules node server-words-3-proof.mjs <origin> <out-dir> <worktree>
```

`integrated-transcript.txt` is its run on `claude/ux-attention`.

Screenshots:

- `B1-customer-390-closed.png`: a customer's failed backup, Technical
  details closed;
- `E1-admin-1440-open.png`: an admin's failed cPanel backup file (disk
  space), Technical details open;
- `H1-customer-390-closed.png`: Always use HTTPS refused on a suspended
  website, as a customer reads it;
- `S1-admin-signing-in-390-open.png`: signing in with no connection.

Needs human review: the sign-in wording in `web/src/lib/auth-api.ts`
(commit "web: the sign-in check's connection failure reads plain for
both readers").
