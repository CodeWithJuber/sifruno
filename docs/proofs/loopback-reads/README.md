# Loopback reads need sign-in (loopback-reads)

Branch `claude/loopback-reads`, from `main` 754cc656.

## The bug

On the loopback listener (127.0.0.1:8080) the panel answered these with no
session, cookie or token: `GET /api/v1/server`, `/api/v1/services`,
`/api/v1/status`, `/api/v1/platform`, `/api/v1/trail`, `/api/v1/budget`, and
`/openapi.json`, `/openapi.yaml`, `/openapi-3.0.json`, `/openapi-3.0.yaml`.
Over HTTPS `remoteAdmitted` required a principal; on loopback only a request
that carried a customer session was restricted (`customerScope`). Customers'
PHP and cron jobs run on the same server, so they could read host data, the
change journal and the AI budget.

## The change

- `internal/api/api.go`: `remoteAdmitted` is now `apiAdmitted(..., remote)` and
  runs on both listeners. Every `/api/` and `/openapi` request needs
  `AuthorizePrincipal` (admin session, or an API token that the later
  `tokenArea` check still limits), and a customer session also needs the
  customer table. Unchanged: the page and its assets, `/api/v1/session/...`
  (they check their own session), and on loopback the WHM paths (`/json-api`,
  `/execute`, `/cpsess`, `/scripts/`, `/usr/local/cpanel/`), which go on to
  their own handlers. Over HTTPS those stay 404.
- `web/src/shell/AppShell.tsx`: on the server itself the readings are fetched
  only with an admin's session, and Home and Server health show the sign-in
  form first, as over HTTPS.

## Evidence (commands run, results seen)

Go, from the worktree root, `golang:1.27.1` in Docker, `umask 022`:

- `go vet ./internal/api/ ./internal/operator/ ./cmd/sifruno/`: no findings.
- `go test -count=1 -v ./internal/api/ ./internal/operator/ ./cmd/sifruno/`:
  all three `ok`; 346 top-level tests passed, 168 subtests passed, 0 failed,
  0 skipped.
- `gofmt -l internal/api cmd/sifruno`: no files listed.
- Red first: with `internal/api/api.go` put back to `main`,
  `TestLoopbackReadsNeedSignIn` failed (`GET /api/v1/server without a
  session: 200`) and so did the updated `TestRemoteListenerAdminOnly`
  (`loopback reading without a session: 200`). With the change both pass.

New tests (`internal/api/loopback_reads_test.go`):

- `TestLoopbackReadsNeedSignIn`: each route above, and an unknown `/api/`
  route, answers 401 to GET and HEAD with no session. With an admin session
  each answers 200 (503 for trail and budget, whose stores the fixture lacks:
  the handler answered). An admin's API token gets `/api/v1/server` (200) and
  is refused `/api/v1/trail` (403 `token_not_allowed`); an unknown token gets
  401. A customer session gets 403 `customer_not_allowed` on each, and 200 on
  its own website.
- `TestLoopbackWayInNeedsNoSession`: `/`, `/websites`, `/server` and
  `/assets/app.js` answer 200 with no session, as do `GET /api/v1/session`,
  `/api/v1/session/setup` and `/api/v1/session/passkey-login`; sign-in with
  the access key works; `/json-api/version` keeps its 501.

Web, `node:24.19.0` in Docker, fresh `npm ci --ignore-scripts` in a copy of
the worktree (the main checkout's `node_modules` holds macOS binaries only):

- `npm run panel:typecheck`: exit 0.
- `npm run panel:build`: exit 0.
- `node --test web/src/lib/*.test.mjs scripts/*.test.mjs`: 1086 passed, 0 failed.

## Existing callers that relied on the open reads

- Tests that read the spec or readings without a session now sign in:
  `api_test.go`, `server_test.go`, `accounts_test.go` and the spec reads in 14 other test files.
- `cmd/sifruno/backup_scheduler_test.go` used `GET /api/v1/status` as its
  readiness probe; it now uses `GET /api/v1/session`.
- `updates_test.go` and `panel_address_access_test.go` sent a made-up token to
  a route outside the token areas and expected 403 `token_not_allowed`. The
  token is now checked first, as over HTTPS, so it gets 401 `invalid_token`.
  A valid token there still gets 403 `token_not_allowed` (`tokens_test.go`).
- An unsigned POST to a read-only route now gets 401, not 405. With a session
  and CSRF it still gets 405 (`sites_test.go`, `web_preview_test.go`).
- `install.sh` and `sifruno-rollback` check `http://127.0.0.1:8080/`, the
  page, which still answers. `sifruno-update` and `panelctl` do not call
  these routes.

## Inference, not checked

- No other part of the product reads these routes on loopback without a
  session: found by searching `cmd/`, `scripts/install`, `scripts/devvm/proofs`
  and `web/src`.
- `scripts/verify-sites-ui.mjs` (its "initial login" phase) and
  `scripts/accounts-browser-check.mjs` wait for Home's readings
  (`server-overview`) before signing in on loopback. They will now wait for
  the sign-in form. They are older harnesses that are not in CI and were not
  run or changed.

## Not run

- The AlmaLinux 9 dev VM, and a screenshot of Home asking for sign-in on the
  server itself.
- `scripts/devvm/proofs/panel-shell.qa.mjs` and `customer-login.qa.mjs`.
- `lab/*/*.test.mjs`, the Python fixture tests, and the rest of `go test ./...`.

## Left as it was

- The 401 text, "Operator session required", comes from `internal/operator`
  and is the same as over HTTPS. It does not yet say what to do next.
- Home's signed-out banner ("its readings show without signing in"), the
  `askSignIn` action and the `?sign-in=1` back link can no longer be reached
  on the server itself. They can be removed in a follow-up.
