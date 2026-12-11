# PHP settings on a website's page (ux-php-settings)

Two units, built in parallel in their own worktrees and merged one at a
time onto `claude/ux-php-settings`, which sits on `claude/ux-first-day`:

- `u01-php-settings-server/`: the account service keeps the PHP settings
  an admin sets on a website's page (`php_settings`), apart from the
  ones a move carried, and writes both into the website's OpenLiteSpeed
  vhost. The panel API reads them for an admin and the website's
  customer and lets an admin change them.
- `u02-php-settings-web/`: the PHP settings section on a website's
  Settings tab: six values with their ranges and sources, a form for an
  admin, and a read-only list for the customer.

Who may change them is decision D-0001 in `.forge/decisions.md`: an
admin now; a customer later, in a slice with its own review.

## What ran, and what it shows

**Seen on a real OpenLiteSpeed** (u01, `live/transcript-ols.txt`, 17
passed, 0 failed). OpenLiteSpeed 1.9.5 with LSPHP 8.3.37 in this
container (Ubuntu 24.04), from a scratch server root on 127.0.0.1:18447.
The store set the page's values over a moved website's, the vhost was
rendered by `olsweb.Render`, and `openlitespeed -t` accepted it. Then
`ini_get` through LSPHP gave every value the panel says is in force:
memory_limit 512M (the move's locked 2G capped at the website's memory),
upload 64M, post 128M, run time 120 (still locked: `ini_set` refused
it), input time 100, form fields 3000. A `.htaccess` and a `.user.ini`
that set all six changed nothing. `/usr/local/lsws/conf` had the same
checksums before and after.

**The real panel handler's answers** (u01, `answers/`). Captured with
`api.New` and the unit tests' fake account service, through a throwaway
test (`capture-answers_test.go.txt`): GET 200 for an admin and for the
website's customer, POST 200, 422 with two wrong values, 409 stale, 403
for a customer's POST, and 404 for another customer's website (byte for
byte the body of a missing one).

**The built panel fed those answers** (`integrated/`, 57 passed, 0
failed). The panel was built from this branch and driven in Chromium.
Each `/api/` request was answered in the browser with the captured
bodies; no panel server or account service ran. It shows:

- the admin's list equals the real GET answer, row by row;
- the values the server refused are refused in the browser before
  anything is sent, naming the same range;
- a save sends what the real request sent, and the page shows the real
  200 answer afterwards;
- the customer gets the read-only list and no form;
- another customer's website shows the server's own 404 words.

**The web unit's own proof** (u02, `integrated-transcript.txt`, 300
passed, 0 failed), rerun on the merged branch. It covers admin, customer
and admin-viewing-as-customer, at 1440 px and 390 px (touch). It checks
the list, editing and saving, the browser's own checks, a 422 placed by
row, 409, 503, keyboard order, right to left, and another customer's
website.

**The Limits form's lost click** (`integrated/`, root commit fa48591).
Pressing a form button blurred the field first. An empty field then
showed its message, the button moved, and the release landed beside it.

- On this branch: four mouse presses (Cancel and "Use the defaults", at
  1440 and 390 px) all landed. While each button was held, no message
  appeared and the button moved by 1 px (its pressed look).
- On the old build: three of the four presses lost the click, with the
  button moving 20 px or 49 px. In the fourth (Cancel at 390 px) the
  message appeared too, but the browser's scroll anchoring kept the
  button in place and the click landed
  (`transcript-control-old-build.txt`).

**Mutation checks** (unit evidence, not in this folder):

- u01: 15 server rules broken one at a time, 15 caught. Among them: the
  move's lock dropped, the memory cap removed, a customer allowed to
  change, a stale revision accepted.
- u02: 10 web rules broken one at a time, 10 caught.

## Results on this branch

| Proof | Checks |
| --- | --- |
| integrated: real answers in the built panel, and the Limits click | 57 passed, 0 failed |
| integrated: the Limits click on the old build (control) | 3 of 4 presses lost, as above |
| u02 PHP settings section | 300 passed, 0 failed |
| u01 live OpenLiteSpeed | 17 passed, 0 failed (unit run, not repeated) |
| ux-admin-jobs u01 site limits (older proof, rerun) | 159 passed, 0 failed (after the change below) |
| ux-first-day u01 setup welcome (rerun) | 185 passed, 0 failed |
| ux-first-day u02 Check now (rerun) | 442 passed, 0 failed |
| ux-flows-a u03 website page (older proof, rerun) | 500 passed, 0 failed |
| ux-own-account u02 customer profile (rerun) | 243 passed, 0 failed |
| ux-attention u01 Home warns before something runs out (rerun) | 164 passed, 0 failed |

The site limits proof failed two checks at first on this branch: "plan:
offers Try again" counted the "Try again" buttons on the whole page.
The PHP settings section, whose read that proof's stand-in answers with
404, now offers its own (`integrated/try-again-probe.txt`). On the
batch before this one, the same proof passed 159 of 159. Its check now
counts inside the Limits section. The rerun transcripts are in this
folder (`rerun-*`).

Checks on the merged branch, all exit 0:

- `go vet ./...` and `go test ./...` (62 packages; the 12 root-only tests
  are skipped because they fail as root in this container, on the base
  branch too);
- `npm run panel:typecheck`;
- the panel's library tests (806 passed);
- the scripts' and lab's tests (99 passed);
- the 10 Python fixture suites;
- `npm run check:workflows`;
- `npm run panel:build`;
- `git diff --check`.

## Root's commits on this branch

- The two merges. `internal/api/api.go` registers both the dns-check
  route (batch before) and the PHP settings routes. The customer route
  table's header says both.
- fa48591: the Limits form's lost click, fixed as the PHP settings form
  does it.
- The changelog, the customer workflow notes (P15), D-0001, and the
  glossary check: it now reads the PHP settings section, its client and
  the Limits section.
- This folder, and the site limits proof's scoped count.

## Needs human review

- b3d6bbc `internal/hostaccounts`: the new `php_settings` operation in
  the account service and broker, its journal action and the vhost
  merge.
- 8e38f8c `internal/api`: the read and change routes and the customer
  route table (a customer may read, not change).
- b724d3d: the account service's wire test for those entries.

## Seen during the work

- The server unit, while finding how to start a scratch server, ran the
  installed `openlitespeed -h`. That started the stock server on *:8088
  and its admin on *:7080 for about two minutes. It was stopped by its
  PID, and it wrote only OpenLiteSpeed's usual start-up files. The
  configuration files kept their times, and no credential file was read.
  Nothing is listening now.
- A customer's 403 and 404 answers from the customer route guard say
  `"authenticated": false` for a signed-in customer. Seen, not changed.

## Not run

- The panel server and the account service together, with the broker as
  root: the browser proofs answer requests in the page, and the live
  OpenLiteSpeed run drove the store directly.
- The AlmaLinux 9 dev VM (the OpenSandbox expired on 2026-12-09).
- `brand:check` (it needs `sharp`, which is not installed in this
  container).
- `reuse lint` with REUSE.toml support (left to CI).
- A person reading the needs-human-review commits.
