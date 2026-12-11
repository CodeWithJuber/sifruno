# Close a customer in one flow (ux-customer-help, u03)

An admin whose customer has left used to remove the login in Customers
and then delete each website from its own page, remembering which ones
were the customer's. A customer's row in Customers now offers "Close
customer…", for server admins only. One dialog lists the customer's
websites with Keep or Delete for each, offers a last backup of each one
to delete, asks for the sign-in name typed in full, and then runs.

The server has no close-customer operation. The page sends the calls
that exist, one at a time, in this order:

1. the last backups asked for
   (`POST /api/v1/websites/sites/{id}/backups`, each followed until it
   ends);
2. each website chosen for deletion
   (`POST /api/v1/websites/sites/{id}/delete` with `confirm_domain` and
   `expected_revision`);
3. the customer's login, last
   (`POST /api/v1/session/customers/{username}/delete`).

It stops at the first answer that is a refusal or that does not say
what happened, and it never removes the login after one. Keep is the
choice each website starts with; a website another login also opens
says who else opens it.

**Needs human review.** This flow deletes customer data and removes a
login. The two commits that carry it say so.

**Rules, in node tests** (`web/src/lib/close-customer.test.mjs`, run
with `node --test web/src/lib/*.test.mjs`): the choices and what each
sends, the order of the run, every kind of stop, what Try again may
send, and every sentence of the dialog and its report.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node close-customer-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic
JSON in the shapes and status codes of the real handlers. No panel
server, root broker or dev VM is involved, so nothing was deleted
anywhere.

- the unit as first built: 197 PASS, 0 FAIL;
- after the review's findings were fixed (see "Found by review"), with
  the script extended: 274 PASS, 0 FAIL on the unit's build;
- on this branch, with the other two units and the root's changes:
  `integrated-transcript.txt`, 274 PASS, 0 FAIL.

The checks cover:

- **Keep everything and remove the login**, at 1440 and 390 px: one
  request, the login's delete, and the report says each kept website
  stays live and no customer login has it now.
- **Delete some, keep some, one shared, one backup.** The "Deleted for
  good" and "Stays" lists are the Delete website dialog's, word for
  word. The requests go out in the order above and nothing is sent for
  a kept website.
- **A backup that fails.** The website it was for is not deleted, the
  run stops, and the step reads "Failed".
- **A delete the server refuses midway.** The run stops with the
  server's words and what to do next, the later steps are marked "not
  sent", and the login stays. Try again reads the websites and logins
  again and does not send a step that is already done.
- **An answer that does not say whether the delete was made.** The run
  stops and says it could not confirm the delete; it does not call this
  "refused". Try again reads the websites and logins first, counts the
  website as done when the list no longer has it, and sends no request
  twice.
- **The login's removal refused at the end.** The deleted websites are
  reported as deleted and the login as still there.
- **No websites**, and **the typed name wrong**: nothing is sent until
  the sign-in name matches.
- **Keyboard only**, five passes: focus lands on the dialog's title
  after each change of view, and the run can be done without a pointer.
- **A login that is not a server admin** has no such control, and the
  page makes no request the customer's route table refuses.
- **Layout.** No horizontal scroll at 390 or 1440 px, in the page or in
  the dialog.

`requests-transcript.md` lists the requests the stand-in received in
each scenario. Screenshots are from the run on this branch:
`mixed-question-1440.png`, `mixed-report-390.png`,
`partly-deleted-390.png`, `changed-before-start-1440.png`.

## Found by review

A second reader went through the first build against the server's
code. What changed:

- **A delete that removed part of a website was reported as "not
  deleted".** The server's answer to a delete that stops halfway says
  what it removed before that. The page now reads that as "partly
  deleted", lists the website apart, and never says nothing was deleted.
  Try again shows the website in its new state and the admin chooses
  again.
- **The run trusted the list the dialog opened with.** Between opening
  the dialog and confirming, a website can be given to another login,
  taken off this customer, suspended, or changed. The run now reads the
  websites and logins again before the first backup or delete, and once
  more before the first delete when backups ran in between. If a website
  chosen for deletion changed, nothing is sent and the admin chooses
  again with the websites as they are.
- **A 404 was counted as done.** It is now checked against a fresh
  list: gone after a request of this run whose answer was lost counts as
  done; gone otherwise is reported as "already gone", and a login as
  "already removed".
- **A delete was sent when the page could not tell whether a backup or
  restore was running.** It is now not sent, and the step says "Not
  sent (could not check)". A backup whose state cannot be read after its
  answer was lost is not started a second time.
- Changing a choice or the backup tick after typing the name clears the
  name and says why. A failed backup read "Refused"; it reads "Failed".

## Not run, and what stays open

- No panel server, root broker or dev VM: no real website was deleted
  and no real login removed by this proof.
- The re-read narrows the gap but cannot close it: a website that
  changes between the re-read and its delete is caught only when its
  revision changed, because the delete carries the revision read. A
  close-customer operation on the server would be the place to decide
  this in one step; it is not built.
- A screen reader, a touch device, the dark theme and a right-to-left
  language were not tried.
