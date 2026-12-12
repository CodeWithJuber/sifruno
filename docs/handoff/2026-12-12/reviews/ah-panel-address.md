# Review: claude/panel-address (Settings › Panel address)

Reviewer: independent, read only. Worktree /home/user/sifruno-ah.
Range asked: f5038bd..dd4a3b3. **The branch head moved during the review**: at 06:33:50 UTC
dd4a3b3 was amended into **26c01d6** (same message; the only change adds `"panel-address"` to
`SettingsSectionId` in web/src/shell/tools.ts:197). All my runs were after that, so they
cover 26c01d6. dd4a3b3 alone would fail `tsc` (that id is not in the union). This is
inferred from the type, not run.

Nothing in the worktree was changed. Scratch tests were added with `go test -overlay`
(files in scratch/). The `?? node_modules` symlink was already there (05:47).

## Evidence (what I ran)

| Check | Command | Result |
|---|---|---|
| Go tests of the touched packages | `umask 022; GOTOOLCHAIN=go1.27.1 go test -count=1 -skip 'TestRootOnly\|TestNative' ./internal/api/ ./internal/panelcert/ ./internal/acme/ ./cmd/sifruno/` | all ok |
| Same panel tests with -race | `go test -race ... -run 'TestCustomerRoutesFileMatchesTable\|TestPanelAddress' ./internal/api/` plus the panelcert `TestIssued*\|TestSelfSigned*\|TestObtain*` tests and cmd/sifruno `Panel` tests | all PASS |
| Real handler answers (28 cases) | scratch/review_dump_test.go via overlay; it uses real `panelcert.Load` (self-signed and an operator file), real `*panelcert.Issued` (pending; failed with connection, too_soon, install, other ×2; in place; in place + failure; in the renewal window; expired; expired + failure; renamed), the error answers (503, 401, 403 origin, 403 token), HEAD and a trailing slash | answers/*.json |
| TS parser on the real answers | `node scratch/feed.mjs /home/user/sifruno-ah answers` | **every 200 answer parses**; the views are in feed-output.txt |
| Race: Status() during Install/Obtain | scratch/review_race_test.go (8 readers, 200 install+failed-obtain rounds) with -race | PASS, no race, no torn status |
| customer-routes.json generator | scratch/review_routes_test.go (the generator from TestCustomerRoutesFileMatchesTable, written to a temp file) then `diff` with web/src/lib/customer-routes.json | IDENTICAL |
| Startup log line wording | python check of the three reason strings f5038bd vs HEAD; `httpsNote` Sprintf is unchanged | identical |
| Mutation: drop the ctx check after Refresh in Obtain | overlay scratch/letsencrypt_mutant.go | panelcert tests still PASS (see I1) |
| Per-commit build at 1c9c686 | git archive into a temp folder, run the TestPanelAddress* tests there | 5 FAIL (see L8) |
| Web | `node --test web/src/lib/panel-address.test.mjs settings-sections.test.mjs customer-routes.test.mjs`; `npm run -s panel:typecheck` | 28/28 pass; tsc exit 0 |

**Not run:** the browser; the AlmaLinux dev VM; an admin reading the route over the HTTPS
listener (code path: remoteAdmitted → AuthorizePrincipal, as for Activity); a real ACME
order; the race at the 2-minute mark in M2 (inferred from code).

## Findings

### M1 (Medium): a saved Let's Encrypt certificate for another name shows as "In place, Browsers trust it"
- **What:** `OpenIssued` loads the saved letsencrypt.pem without checking that it names the
  panel's current names (internal/panelcert/letsencrypt.go:145-161). `GetCertificate`
  serves it only for a name it covers (:181-187). The handler still sets
  `state=in_place` and `serves=lets_encrypt` whenever a certificate is held and has not
  expired (internal/api/panel_address.go:163-169).
- **When it happens:** after the admin reruns the installer with a new `--panel-host`,
  which is the step this page tells them to take.
- **What the page then says (wrong):**
  - "Browsers trust it. It covers old.example.dev." with tone success.
  - With a failure: "The panel keeps serving the one it has, until …".
  - "The panel renews it by itself", but acme forgets the old record once the domain changes
    (internal/acme/acme.go:477-479).
- **Repro:** run `TestReviewDumpMore` (overlay), then feed the answers to the parser.
  - answers/x-renamed-before-obtain.json gives tone success, title "Let's Encrypt
    certificate", status "In place", and "Browsers trust it. It covers old.example.dev.".
    Meanwhile `GetCertificate(new.example.dev) = <nil>`, so the self-signed one answers.
  - answers/x-renamed-obtain-failed.json says "…The panel keeps serving the one it has,
    until 2027-03-02."
- **Fix (pick one):**
  - Go: `in_place` only when the held certificate covers `Names[0]` (`Leaf.VerifyHostname`),
    else `pending`. Status could carry a `ServesFirstName bool`.
  - TS (backup): if `!le.covered.includes(le.names[0])`, use the waiting view.
- **Test:** a panelcert test that renames, and an api test with Covered not including Names[0].

### M2 (Medium): a "too_soon" result at start hides a failing renewal and says nothing needs changing
- **What:** `failed` is set only by `Obtain` and cleared only by `Install`. The renewal
  loop's own failures are in the log only (letsencrypt.go:117-120, 285-290).
  - Obtain gets `ErrTooSoon` when the panel restarts within an hour of the last attempt
    (acme.go:351-357), which implies an earlier attempt failed.
  - It can also happen by a race (inferred, not run). On a restart more than 6 hours after
    the last attempt, while the name does not reach the server, Obtain waits the full 2 minutes.
    The loop's first check also fires at 2 minutes (`firstCheck`) and tries first.
- **How the page handles it:** panel-address.ts:176 says "Wait for the next try; nothing
  needs changing for this reason alone". The in-place view returns on any failure
  (:263) before the "not renewed on time" check (:264).
- **Repro:** answers/x-in-window-too-soon.json (certificate 20 days past renew_from):
  - problem: "Let's Encrypt gave the panel no new certificate … less than an hour before … Wait for the next try; nothing needs changing for this reason alone."
  - The "not renewed on time" warning is suppressed.
- **Also:**
  - After a refused install, `refreshWait` is a week, so "less than an hour before" is then wrong (acme.go:570-576).
  - In the expired view, too_soon words are glued to "Fix what it names": "nothing needs changing … Fix what it names" (answers/le-expired-failed.json).
- **Fix:**
  - TS: for `too_soon`, say the reason is in the log line before it, and never "nothing needs changing". Keep the overdue check when the reason is too_soon (or show it as well).
  - Go (better): expose the acme record's last attempt and result for account "panel" (Manager has them), so the page shows the latest try, not the one at start.

### L1 (Low): "Let's Encrypt does not issue certificates for IP addresses" is out of date
- **Where:** panel-address.ts:259 and :189.
- **Source:** Let's Encrypt made IP address certificates (6-day, shortlived profile) generally
  available on 2026-01-15: https://letsencrypt.org/2026/01/15/6day-and-ip-general-availability
- **What the code backs:** Sifruno asks for none (`PublicNames` drops IPs, letsencrypt.go:55-69).
- **Fix:** "The panel asks Let's Encrypt only for its DNS names; at … it shows its self-signed certificate."
- **Note:** the startup line has the same words. It is unchanged on purpose (rule 4), so fix
  it separately if wanted.

### L2 (Low): renewal timing words that do not match internal/acme in some cases
- Expired view, "the panel tries again by itself, within 12 hours" (:283). After an install
  refusal it is a week (`installRetryEvery`, acme.go:53, 562-566). answers/le-expired-failed.json
  also shows the too_soon + "Fix what it names" contradiction.
- Pending line, "then every 6 hours until it gets one" (:297). This contradicts the install
  problem's "The panel asks again in a week" on the same card (answers/le-pending-failed-install.json).
- **Fix:** use `asksAgain(reason)` in both places.

### L3 (Low): self-signed expiry problems are dropped in two views
- In the pending view, a failure returns before `selfSignedDue` (:301-304), so an ended
  self-signed certificate is shown only as the LE failure, with tone warning.
- The in-place view never checks the self-signed certificate. It still answers the IP
  addresses and has a 397-day life, renewed only at start.
- **Fix:** merge the due problem, or show both.

### L4 (Low): the copyable installer command omits what the note says to add
- **What:** the copy buttons give `sudo bash get.sh …` (:351-352). The note under them
  says to use `sudo --preserve-env=SSH_CONNECTION bash get.sh …` (:358).
  - RHEL's default sudoers does not keep SSH_CONNECTION.
  - install.sh's sign-in check reads it (install.sh:391-396, 530-531).
- **Fix:** put `--preserve-env=SSH_CONNECTION` in the copied command itself.

### L5 (Low): the SSH tunnel hard-codes `root@SERVER`
- **Where:** panel-address.ts:157.
- **Problem:** the installer's sshd policy allows a wheel user instead of root, and a port
  forward needs no root.
- **Fix:** `USER@SERVER`, with a note.

### L6 (Low / unverified assumption): the operator-certificate note assumes the flags are in the main unit file
- **Where:** panel-address.ts:365.
- **Problem:** install.sh has no `--tls-cert`, so an admin who added it to an installer
  setup most likely used a systemd drop-in. A drop-in that overrides ExecStart survives a
  rerun, and then the new `--panel-host` would not apply either.
- **Fix:** hedge the note: "if you added them to the panel's service file …".

### L7 (Low): error words
- **403 origin_not_allowed:** "why" is the server's bare "Origin not allowed"
  (answers/err-origin.json → feed-output.txt). `explain()` prefers the server detail (:405).
- **503:** "why" (the server constant) says "Restart Sifruno; if it keeps happening …" and
  "next" says "Try again in a minute" (answers/err-503.json). They overlap and point
  different ways.
- These follow updates-api.ts's pattern. Fix only if it matters: use the panel's own
  sentence for origin_not_allowed, and drop the "next" text for the handler's 503.

### L8 (Low): commit 1c9c686 does not pass its own tests
- **What:** `registerPanelAddress` arrives only in e70b08d, so the five TestPanelAddress*
  tests added in 1c9c686 get 404 there. They pass from e70b08d on.
- **Effect:** bisect noise only. Security is fine: the route is never live without its gate.
- **Repro:** `git archive 1c9c686`, then run the TestPanelAddress* tests there: FAIL.
- **Fix:** move those tests into e70b08d, or call `panelAddressReport` directly in 1c9c686.

### Info
- **I1:** `TestIssuedStatusKeepsOnlyARequestThatEnded`'s "stopped" case (status_test.go:96-102)
  cancels before Obtain, so it returns after `waitReachable`. The guard after Refresh
  (letsencrypt.go:282-284) is untested: removing it leaves every panelcert test passing
  (overlay mutant). Cancel inside Refresh to test it.
- **I2:** `panelLetsEncrypt` (main.go:738-741) is now called only by tests.
- **I3:** "makes a new one when it starts on or after renew_from" and SelfSignedRenewFrom's
  "30 days or less left" are off by the boundary instant. `reuse` replaces only when
  `now+30d > notAfter` (panelcert.go:130).
- **I4:** no Go→TS golden contract test. The TS fixtures are hand-written (e.g. the 503
  detail differs from `panelAddressUnknown`). Suggest a Go test that writes a few answers
  for panel-address.test.mjs to parse; the 28 here all parse.
- **I5:** `Status()` loads `current` and `failed` separately, so for a moment a new
  certificate can be seen with the old failure (Install stores the two in turn). Harmless.
- **I6:** the parser caps https.names and lets_encrypt.names at 50. More names make the
  whole page fail as "not in the form".
- **I7:** the state comes from the server clock, while "late", "ends soon" and "ended" come
  from the browser clock.
- **I8:** CertificateProblem sets role="status" on a destructive Alert, overriding its
  default role="alert". Fine for content that is there at load.

## Verified correct
- **Contract:** every field name, type, enum and null/absent case the handler sends is
  what panel-address.ts parses.
  - `$schema` is accepted, nanosecond timestamps match, IPv6 addresses and loopback work,
    and omitzero/omitempty fields are absent in pending and for operator files.
  - `serves` is consistent with state and kind; why_not appears only for self-signed
    without LE.
  - No answer is rejected or falls back.
- **Security:**
  - Admin only. The gate order is identical to Activity's: the Origin list, the token
    check (outside tokenAreas), the operator-nil 503, then `admit`.
  - The customer table marks it adminOnly, and the default is deny.
  - 405 for writes; HEAD gives 200; a trailing slash gives 404.
  - No key, key path, access key or file path in any answer (grep over answers/).
  - The route goes live only together with its gate, in e70b08d, which is marked
    "Needs human review: permissions".
- **Concurrency:** Status() uses atomics only and makes copies; -race is clean. There is no
  typed-nil interface (`panelAddressOf` sets LetsEncrypt only when non-nil). A nil
  PanelAddress answers 503.
- **main.go:**
  - The three reason strings and the `httpsNote` format are byte-identical to f5038bd.
  - `panelAddressOf` is pure and runs before Listen.
  - The certificate choice, Obtain and renewal are unchanged (`renewLead` = the old 30d
    literal; the failure store is new).
  - `no_website_certificates` ⇔ no `--accounts-socket`, since the broker client always has
    SetCertificate, so the page's claim holds.
- **Commands and options that exist:**
  - get.sh `--version TAG -- …` (get.sh:113-127) and https://get.hostlelo.com (get.sh:6-11).
  - install.sh `--panel-host` (comma-separated), `--acme-email` and `--dry-run`; there is
    no `--tls-cert`.
  - `/etc/sifruno/install-options` is written as root 0600 key=value lines; a sudo cat is needed.
  - Port 8443, sifruno.service, `systemctl restart` on unit change, and a rerun drops
    options it is not given.
- **Timing words that match internal/acme:**
  - renewal check 2 min after start, then 12 h (sooner when due); retry 6 h; a week after
    an install refusal; renew from 30 days before the end.
  - The loop adds aliases (`mayChange`).
  - The self-signed certificate is replaced only at start.
- **UI:**
  - shadcn Alert/Skeleton/StatusLight/ProblemAlert with token classes.
  - Logical properties only (ps-5, text-start; no ml/mr/pl/pr/left/right in the diff).
  - Errors are what/why/next with technical details folded; bdi/dir=ltr on addresses and commands.
  - The section is hidden by `viewer.can` and listed only where allowed (settings-sections test).
