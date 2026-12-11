# The server's words, second pass (ux-own-account, u03)

The first pass (`docs/proofs/ux-plain-words/u03-server-words/`) moved
internal names and admin-only steps out of the first sentence of a
customer's website refusals. This pass covers what it left:

- adding or removing a domain or a redirect, and Always use HTTPS
  (`internal/api/websites_domains.go`);
- making a cPanel backup file (`internal/api/website_export.go`);
- the Backups tab's list failure (`internal/sitebackups/explain.go`).
  It named `journalctl` and `restic` and sent the reader to the
  installer or to "Set it up under Backups", which a customer cannot
  open.

As in the first pass, `detail` says what happened in plain words that are
true for both readers, and the internal part and the admin's step move
under Technical details. The Backups tab reads the new
`snapshots_error_technical` field: root's commit on this branch
(`internal/api/backups.go`) sends it. Status codes, error codes and
permissions are unchanged. `TestCustomerProblemSentencesUsePlainWords`
and the panel's glossary check (`web/src/lib/panel-words.test.mjs`, three
more files scanned) cover the new sentences.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node server-words-2-proof.mjs <origin> <out-dir> <worktree>`. The script
reads the server's sentences from the Go source of the worktree and
answers every `/api/` request with them.

Six refusals, as an admin and as a customer, at 1440 and 390 px, with
Technical details closed and open:

- A. Add domain refused: domains not set up (503);
- B. Always use HTTPS refused: not set up (503);
- C. Add domain on a website suspended meanwhile (409);
- D. cPanel backup file refused: the databases could not be listed (503);
- E. the Backups tab's list failure, with the technical part this branch
  sends;
- F. the same failure from a server that sends no technical part: no
  empty Technical details is shown.

Results: the run on this branch (`integrated-transcript.txt`): 264 of
264.

Screenshots: `A-customer-390-closed.png`, `D-customer-1440-closed.png`,
`E-admin-1440-open.png` and `E-customer-390-open.png`.

Not run: a real server, the account service, restic, the dev VM.
