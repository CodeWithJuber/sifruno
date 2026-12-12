# Settings › Panel address (panel-address)

Decision D-0016 in `.forge/decisions.md`. Panel study gap 15: "Settings ›
Panel address: the panel's name and certificate without SSH". An admin
can now see where people open the panel and which certificate it shows
them, without logging in over SSH. The page only reads. Changing the
names still means running the installer again, and the page says how.

## What a person sees

An admin opens Settings and finds "Panel address" after Alerts, in the
"On this page" list, or with Ctrl+K ("panel address", "8443", "lets
encrypt"). "ssl" and "certificate" still open a website's Domains and
SSL first. The section has three parts and Technical details.

- **Where it answers.** The panel's HTTPS address at each `--panel-host`
  name, and its address on the server itself. A panel without an HTTPS
  listener says that it answers on this server only, and how to open it
  from elsewhere.
- **Certificate.** Which certificate the panel serves, with a status
  light:
  - **Let's Encrypt.** When it ends, when it is renewed, and how the last
    renewal went. It says so when the certificate is not for the panel's
    first name, has ended, or is still being asked for.
  - **A file given with `--tls-cert`.** When it ends; the admin renews it.
  - **Self-signed.** Browsers warn, so compare its fingerprint. When it
    ends and when the panel makes a new one. Why Let's Encrypt gave none
    (no public name, no `--acme-email`, or website certificates off),
    and the next step.
- **Change the names or the certificate.** The `install.sh` command with
  the panel's names, a button to copy it, and what to know before
  running it.
- **Technical details.** The listener, the loopback address, and the
  certificate's fingerprint and end time.

A customer, and an admin viewing as a customer, do not get the section.

## How it works

- **`internal/panelcert`.** The panel's Let's Encrypt certificate reports
  its status at each request: the names it was asked for, the names it
  covers, whether it is for the first name, when it ends and is renewed,
  and the last request that failed. A request stopped part-way is not
  kept as a failure. The self-signed certificate says when it is
  replaced.
- **`cmd/sifruno`.** It hands the report how the panel was started: the
  `--listen` and `--https-listen` addresses, the `--panel-host` names,
  the certificate the listener loaded, and why it has no Let's Encrypt
  certificate.
- **`GET /api/v1/settings/panel-address`** (`internal/api/panel_address.go`)
  answers that report. It never answers key material or where a key is
  kept. It is behind the same request gate as Activity:
  - an Origin from another page gets 403 `origin_not_allowed`;
  - with no session it answers 401, and with no operator authentication 503;
  - an API token gets 403 `token_not_allowed`, since the path is outside
    the token areas;
  - the customer route table makes it admin only, so a customer's session
    and an admin's viewing as a customer get 403;
  - POST, PUT and DELETE get 405.
- **The panel** (`web/src/lib/panel-address.ts`,
  `web/src/shell/PanelAddress.tsx`) reads the answer strictly. It reads
  once, with GET. An error says what happened, why and what to do next,
  with the server's text under Technical details.

### Needs human review

| Area | Commit |
| --- | --- |
| Permissions | `e70b08d` (the route is admin only in the customer route table) |

No root broker, sign-in, credential or cutover code changes.

## Evidence

Everything ran in the cloud container, not on the AlmaLinux 9 dev VM
(`umask 022`, `GOTOOLCHAIN=go1.27.1`, Go tests with
`-skip 'TestRootOnly|TestNative'`).

### The real panel, live (`live-transcript.txt`, `panel-address-live.png`)

Root built `sifruno` and the panel at the branch head (`12ee14e`) and
started it with an isolated temp state:
`--listen 127.0.0.1:50727 --https-listen 127.0.0.1:59651 --panel-host panel.test`,
with no `--acme-email` and no `--accounts-socket`. The transcript prints
no key, token, cookie or CSRF value.

| Request | Answer |
| --- | --- |
| GET as the admin (an access-key session) | 200: `serves: self_signed`, `why_not_lets_encrypt: no_public_name`, the fingerprint |
| No session | 401 |
| POST with the admin's session | 405 |
| Another Origin | 403 `origin_not_allowed` |
| An API token | 403 `token_not_allowed` |
| Over the HTTPS listener, no session | 401 |
| `openssl s_client` on the HTTPS listener | The same SHA-256 fingerprint the report gave |

A fresh state opens first-run setup before Settings. So the script made
an admin through the setup API (a random password and the authenticator
code) and opened Settings in Chromium with that session.
`panel-address-live.png` is the section as it showed. The script then
stopped the panel; nothing answered after.

### The page in a browser (`browser-proof.txt`, `panel-address-proof.mjs`)

`panel-address-proof.mjs` drives the built panel in Chromium with
stand-in answers in the shapes the server sends. It covers:
- every kind of certificate and the states of a Let's Encrypt one;
- a panel on loopback only;
- the errors;
- a customer, and an admin viewing as a customer;
- the menu, and Ctrl+K;
- 1440 and 390 px, and right-to-left at 390 px.

Result at the head: see the table under "Root's checks". Screenshots
here:

| Screenshot | What it shows |
| --- | --- |
| `panel-address-self-signed-1440.png` | A self-signed certificate on a name that is not public |
| `panel-address-le-in-place-1440.png` | A Let's Encrypt certificate in place |
| `panel-address-le-other-names-390.png` | A certificate that is not for the first name, on a phone |
| `panel-address-le-expired-390-rtl.png` | An ended certificate, right to left |
| `panel-address-loopback-1440.png` | A panel that answers on this server only |
| `panel-address-read-fails-1440.png` | The read fails: what, why and what next |
| `ctrl-k-panel-address-1440.png` | Ctrl+K "panel address" |

### Tests

- **Written to fail first** (the review round):
  - Go: the certificate for other names, read live, failed before the
    fix. `Status().ForFirstName` did not compile.
  - Node: 13 of the 15 panel-address tests failed before the fix, and
    the ended self-signed line failed alone before its own fix.
- **A mutation.** Removing the check after `Refresh` in `Obtain` makes
  `TestIssuedStatusKeepsOnlyARequestThatEnded` fail; with the check it
  passes.
- **The tests for this slice:**
  - `internal/panelcert/status_test.go`, 4 tests;
  - `internal/api/panel_address_test.go` and
    `panel_address_access_test.go`, 8 tests;
  - `cmd/sifruno/panel_address_test.go`, 2 tests;
  - `web/src/lib/panel-address.test.mjs`, 15 tests;
  - one more in `palette.test.mjs` for the search words.

### Root's checks on the merged branch

Root merged `main` (`746c97c`, as `7131e34`). The checks ran on that
merge; then `12ee14e` changed only the Panel address search words and
the palette test, and root ran the panel's node tests and typecheck
again.

| Check | Result |
| --- | --- |
| typecheck | exit 0 (and again on `12ee14e`) |
| the panel's node tests | 950 passed, 2 failed on `7131e34` (the search words; fixed in `12ee14e`); 952 passed, 0 failed on `12ee14e` |
| the scripts' tests | 117 passed, 0 failed |
| the public-repo guard | exit 0 |
| `git diff --check` | exit 0 |
| `go vet ./...` | exit 0 |
| the Go tests | 62 packages ok, 0 failed |
| the build | exit 0 |
| the Python checks | exit 0 |
| the browser proof on `12ee14e` (`browser-proof.txt`) | 788 passed, 0 failed, 0 page errors |

## Not run, and not in this change

- **The AlmaLinux 9 dev VM.** Nothing ran there, and no installed panel
  behind port 8443.
- **A real Let's Encrypt certificate.** The live run had a name that is
  not public and no `--acme-email`, so it served the self-signed one.
  The Let's Encrypt states are covered by the Go tests and the browser
  proof's stand-in answers.
- **A file given with `--tls-cert`** was not run live.
- **Not built.** Changing the names or the certificate from the panel.
  That needs a root broker operation that rewrites the panel's service.
  It is a proposal for the maintainer, not part of this change.
