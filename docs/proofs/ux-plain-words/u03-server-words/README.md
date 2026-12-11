# The server's words on a customer's routes (ux-plain-words, u03)

The refusals that a customer's website routes answer (websites, SSH keys,
cron jobs, logs, usage, files, databases, phpMyAdmin, a website's
backups) named "the account service", hostbroker and its flags,
journalctl and install.sh in the first sentence both readers see, and
told everyone to take steps only an admin can take. Now:

- each reason (`detail`) says what happened in plain words that are true
  for both readers;
- the internal part and the admin's step move into `errors[0]` of the
  same problem, which every panel client already shows under Technical
  details;
- where only the admin side can act, a later sentence hands the step to
  "whoever runs this server", which the panel words as the customer's
  host;
- the words follow the glossary: Website, Cron job, SSH key.

Status codes, error codes, JSON fields, permissions and handler
behaviour are unchanged. `TestCustomerProblemSentencesUsePlainWords`
(`internal/api/websites_test.go`) checks these sentences and the shared
error mappings: 78 failures before the change, none after.

Root's follow-ups on this branch: a suspended website's Files answer puts
how its files can be changed again in a second sentence, and the refusal
of a route a customer may not call now says "ask your host for anything
else" (`internal/api/customer_routes.go`, its own commit, needs human
review).

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node server-words-proof.mjs <origin> <out-dir> <worktree>`. The script
reads the server's sentences from the Go source of the worktree and
answers every `/api/` request in the browser with them, as huma writes a
problem. No panel server, account service or dev VM is involved.

Four refusals, as an admin and as a customer (with and without a host
name), at 1440 and 390 px, with Technical details closed and open:

- A. SSH keys not offered (503), Files tab;
- B. the server's disk is full (507), New folder;
- C. a hosting account that needs a check (503), Cron jobs tab;
- D. the web server's configuration test failed (422), Add domain.

Results:

- the unit's build: 138 of 142. The four failures were horizontal
  scroll at 390 px with Technical details open: a long line in the alert
  pushed the page sideways;
- root fixed the alert (`web/src/components/ui/alert.tsx`: its text
  column may now shrink, `minmax(0, 1fr)`);
- on this branch: `integrated-transcript.txt`, 142 of 142.

Screenshots from the run on this branch: `A-customer-390.png` (the case
that used to scroll sideways, Technical details open),
`B-customer-390.png`, `C-admin-1440.png` and `D-customer-1440.png`. In
the long 390 px screenshots the sticky header is drawn part way down:
that is how a full-page screenshot places a sticky element.

Not run: a real server, the account service, the dev VM.
