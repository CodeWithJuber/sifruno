# A customer's first day (ux-first-day)

Two units, built in parallel in their own worktrees and merged one at a
time onto `claude/ux-first-day`, which sits on `claude/ux-attention`:

- `u01-setup-welcome/`: a customer's setup ends on "Your login is
  ready", with where to sign in next time, what each sign-in needs and
  who to ask. Refusals and a turned-off login name the host. The admin's
  setup link step has "Copy message".
- `u02-dns-check/`: "Check now" on a website's Main domain card says
  where the domain and its www point right now, for an admin and for the
  website's customer.

Each unit folder has its proof script, the transcript of its run on this
branch (`integrated-transcript.txt`), screenshots and a README. Every
proof drives the built panel (`npm run panel:build`, then `vite preview`
on 127.0.0.1 from `web/`) in Chromium. It answers each `/api/` request in
the browser, as the server would. No panel server, account service or
dev VM is involved. The dns-check answers are the Go handler's own,
captured from its tests.

## Results on this branch

| Proof | Checks |
| --- | --- |
| u01 setup welcome and Copy message | 185 passed, 0 failed |
| u02 Check now | 442 passed, 0 failed |
| ux-admin-jobs u02 new customer (older proof, rerun) | 167 passed, 0 failed |
| ux-plain-words u01 point a domain (older proof, rerun) | 247 passed, 0 failed |
| ux-flows-a u03 website page (older proof, rerun) | 500 passed, 0 failed |
| ux-own-account u02 customer profile (rerun) | 243 passed, 0 failed |
| ux-attention u01 Home warns before something runs out (rerun) | 164 passed, 0 failed |

The rerun transcripts are in this folder (`rerun-*`).

Three older proofs were changed to pass through the welcome, because
setup no longer jumps to Websites:

- `scripts/devvm/proofs/customer-login.qa.mjs` and
  `docs/proofs/sftp-keys/proof.mjs` wait for the welcome, then click
  its "Go to your websites" button. Both need a real panel and an
  access key, so here they were only checked with `node --check`.
- The new customer proof's check that the setup link is in no address
  now looks for `/setup#`. The build preloads the welcome's own script
  (`/assets/setup-welcome-*.js`), and its name has `/setup` in it
  without being the link.

Checks on the merged branch, all exit 0:

- `go vet ./...` and `go test ./...` (62 packages; the 12 root-only
  tests are skipped because they fail as root in this container, on the
  base branch too);
- `npm run panel:typecheck`;
- the panel's library tests (796 passed);
- the scripts' and lab's tests (99 passed);
- the 10 Python fixture suites;
- `npm run check:workflows`;
- `npm run panel:build`;
- `git diff --check`.

## Root's commits on this branch

- `internal/api/api.go` registers the dns-check route. The units could
  not: `build()` is outside both units' files. With it in,
  `TestCustomerRouteTableCoversEveryRoute` and the dns-check tests pass
  through the full handler.
- Signing out ends a finished setup's welcome in that tab
  (`web/src/shell/AppShell.tsx`). Before, `/setup` without a link still
  greeted the login that had left. One gap remains: when the browser
  refuses storage, the welcome is kept in memory, and sign-out does not
  clear that copy. A full page load clears it.
- The older proofs above pass through the welcome.
- The changelog for both units. The glossary check
  (`web/src/lib/panel-words.test.mjs`) now reads the welcome's words,
  the Domains tab, its DNS help and the dns-check reader. Putting a
  retired word into `lib/setup-welcome.ts` made it fail.

## Needs human review

- 8b06525 `internal/operator/principal.go`: what a customer's session is
  told when its login was turned off (sign-in code).
- 37fe841 `web/src/CustomerLogin.tsx`: the setup page and Account (login
  code). The setup requests and the session start are unchanged.
- 29e7ada `internal/api/customer_routes.go`: customers may run the
  dns-check on their own websites (permissions).
- 4dda6ea `web/src/shell/AppShell.tsx`: sign-out forgets the welcome
  (login code).

## Follow-ups seen, not done here

- `internal/api/customer_setup.go` still says "whoever sent it" in two
  reasons. The panel rewrites them to name the host, but the API's own
  words should change. That is sign-in code, so it belongs in its own
  reviewed commit.
- The page title "Set up your login" stays on the welcome. It comes
  from `web/src/shell/pages.ts`.
- `documentOperator` in `internal/api/session_spec.go` gives every
  `/api/v1/websites/` operation in the OpenAPI document the same generic
  description, the dns-check's included.

## Not run

- A real server, the account service and a real DNS lookup: the Go
  tests use a fake resolver.
- The AlmaLinux 9 dev VM (the OpenSandbox expired on 2026-12-09).
- `customer-login.qa.mjs` and the SFTP keys proof against a real panel.
- `brand:check` (it needs `sharp`, which is not installed in this
  container).
- `reuse lint` with REUSE.toml support (left to CI).
- A person reading the needs-human-review commits.
