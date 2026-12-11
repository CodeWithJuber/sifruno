# A suspension's reason, given by the admin and read by the customer (ux-activity, u01)

Two kinds of proof.

**The server, in Go tests** (`internal/suspendnote/store_test.go`,
`internal/api/website_suspend_note_test.go`), run with
`go test ./internal/suspendnote/ ./internal/api/ -race -count=1 -skip 'TestRootOnly|TestNative'`:

- the store: one private file (0600 in a 0700 folder) written whole each
  time; a reason is trimmed, kept on one line, without control
  characters, at most 200 letters; a damaged file is kept and never
  overwritten; requests at once do not lose each other's notes
  (`TestCleanReason`, `TestStore…`);
- a suspend with a reason keeps it with the time and who; the answer, a
  later read and the list carry it; the account service still gets the
  panel's own internal reason, never the customer's
  (`TestSuspendWithAReasonIsKeptAndShown`);
- a suspend without one keeps none; a second suspend keeps, replaces or
  clears the reason (`TestSuspendWithoutAReason`,
  `TestSuspendAgainKeepsReplacesOrClearsTheReason`);
- refusals: more than 200 letters, an unknown key, a reason on a resume
  (`TestSuspendReasonRefusals`, `TestSuspendReasonAdmission`);
- the note is written only after the account service has suspended the
  website; without a store, or with a damaged file, the suspend still
  works and the answer says the reason was not kept
  (`TestSuspendReasonOnlyAfterTheAccountServiceSuspends`,
  `TestSuspendReasonWithoutAStore`, `TestSuspendReasonWithADamagedFile`);
- the note goes when the website is deleted, when a read finds it running
  at a newer revision, and when the Hosting accounts route changes the
  state (`TestDeleteRemovesTheSuspensionReason`,
  `TestSuspendReasonForgottenWhenResumedElsewhere`,
  `TestSuspendReasonForgottenOnTheAccountsRoute`);
- a customer reads its own website's reason without who suspended it,
  never another website's, and cannot suspend or change a reason; neither
  can an admin viewing as it (`TestCustomerSeesOnlyItsOwnSuspensionReason`).

`TestSuspendReasonForgottenOnTheAccountsRoute` was added at integration.
It fails with `internal/api/accounts.go` put back as it was: the note is
still kept after a resume on the accounts route.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node suspend-reason-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic
JSON in the shapes the panel's parsers accept. No panel server, root
broker or dev VM is involved.

It ran twice:

- on the unit's own build: `unit-transcript.txt`, 187 PASS, 0 FAIL;
- on this branch, with the other two units and the root's changes:
  `integrated-transcript.txt`, 217 PASS, 0 FAIL, 0 page errors. The 30
  more checks are the customer's Home and the "By an admin" wording,
  both added at integration.

The checks cover, at 390 and 1440 px:

- the admin's Suspend dialog has a "Reason, shown to the customer"
  field with a count; 200 letters are accepted, 201 are named under the
  field and nothing is sent; an empty field sends no reason;
- the Websites list and the website's Settings show the reason, since
  when, and "By an admin"; "Change the reason" saves a new one or removes
  it and the website stays suspended;
- a resume sends no reason;
- a reason the server could not keep shows a warning that still says the
  website is suspended;
- the customer reads "Reason: “…”" in the admin's words on Home, on the
  website's Overview and in its list, with who can resume it; a
  200-letter reason without spaces and an Arabic one are shown whole, in
  their own direction, and nothing overflows;
- a website suspended without a reason reads as it did before;
- a customer and an admin viewing as a customer get no Suspend and no
  "Change the reason", and the journal's name for the admin
  ("local-operator") is shown nowhere;
- the dialog by keyboard: Enter opens it with focus in the field, Enter
  suspends, Escape closes and sends nothing.

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `admin-dialog-reason-1440.png`: the Suspend dialog with a reason.
- `admin-settings-suspended-1440.png`: Settings with the reason, since
  when and who.
- `customer-home-390.png`: the customer's Home, four suspended websites,
  one without a reason, one in Arabic, one of 200 letters.
- `customer-overview-named-390.png`: the website's Overview as its
  customer reads it.
- `customer-list-390.png`: the customer's list.

Changed at integration:

- the customer's Home shows the reason (it said only that the website was
  suspended);
- the Hosting accounts routes drop the note, so a resume and a second
  suspend there no longer leave the earlier reason showing;
- "By local-operator" on the admin's Settings row became "By an admin";
- `TestWebsiteActionAdmission` used `reason` as its example of an unknown
  key for the state action; it now uses `note`.

Not run: the dev VM and its QA scripts, the real `sifruno` binary and
root broker, a suspend through the real Go server from a browser, dark
theme, a page in a right-to-left language (the reason itself is isolated
with `dir="auto"`) and a screen reader.

For the maintainer:

- the reason is shown to the customer as text the admin typed. It is
  drawn as text, never as markup, and is limited to 200 letters on one
  line;
- the frozen WHM-compatible API (`internal/whmapi`) also suspends and
  resumes. A website suspended with a reason in the panel, then resumed
  and suspended again through that API with no read in the panel in
  between, still shows the earlier reason. This change leaves the frozen
  package alone;
- the server records when the note was written, not when the account
  service changed the state: "since" is the time of the suspend made in
  the panel;
- the note names who suspended as the request gate does
  ("local-operator" for every admin session and API token). Per-admin
  names need `internal/operator` and are not part of this change.
