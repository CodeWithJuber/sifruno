# API token scopes (production-gate control 10)

Branch `claude/token-scopes`, run on 2026-12-19 on a macOS workstation: Go and Node checks in Linux containers at the versions `.github/workflows/source-checks.yml` pins (Go 1.27.1, Node 24.19.0), the browser check against a synthetic fixture. Not run on the dev VM.

## Evidence: checks that ran

| Check | Command | Result |
| --- | --- | --- |
| Go vet | `go vet ./internal/operator/ ./internal/api/` (golang:1.27.1, `umask 022`) | clean |
| Go tests | `go test -count=1 ./internal/operator/ ./internal/api/ ./cmd/sifruno/` | 3 packages ok; 351 top-level tests passed, 0 failed (`-v`, counting `--- PASS` / `--- FAIL`) |
| New operator tests | `go test -run 'Scope\|WebsitesToken\|TokenFile' ./internal/operator/` | 6 passed: every WHMCS route allowed (8 routes); 36 near-misses refused; create with and without scope; refused outside the WHMCS routes with an admin token unchanged; a file without scope loads as admin; an unknown scope fails validation and `Open` |
| New API tests | `go test -run Token ./internal/api/` | `TestWebsitesTokenThroughThePanelAPI` and the scope assertions in `TestOpenAPIDescribesAPITokens` pass through the real router, on loopback and over the HTTPS listener |
| gofmt | `gofmt -l internal/` | no files listed |
| Panel typecheck | `npm run panel:typecheck` (node:24.19.0, Linux `npm ci`) | exit 0 |
| Panel build | `npm run panel:build` | exit 0 |
| Node tests | `node --test web/src/lib/*.test.mjs scripts/*.test.mjs lab/*/*.test.mjs` | 1150 passed, 0 failed (`tokens-api.test.mjs`: 7 passed) |
| Brand check | `node scripts/brand-check.mjs` | exit 0 |
| Workflow guard | `bash scripts/ci/public-repo-guard.sh` | exit 0 |
| WHMCS module tests | `php integrations/whmcs/tests/run.php` (php:8.3-cli) | 70 PASS, 0 FAIL |

The new tests found one bug before commit: a literal `{id}` path segment matched the `{id}` placeholder. The matcher was fixed and the test kept.

## Evidence: browser check (synthetic)

The built panel (`web/dist`) was served by a throwaway Node script that answered only `GET /api/v1/session`, `GET /api/v1/session/setup` and `GET`/`POST /api/v1/session/tokens` with made-up data. No Sifruno server ran, and the token shown is not a credential.

- [list-desktop.jpg](list-desktop.jpg): the list with a "Websites only" and a "Full admin access" badge.
- [create-desktop.jpg](create-desktop.jpg): New API token with "Websites only — for WHMCS" preselected and the warning line under "Full admin access". Tabbing from the name field put a visible focus ring on the chosen radio.
- [shown-desktop.jpg](shown-desktop.jpg): the shown-once view, ending "Access: Websites only."; the request body carried `scope: "websites"`.
- [list-390.jpg](list-390.jpg), [create-390.jpg](create-390.jpg): at 390 px the rows stack into cards and the dialog is 358 px wide; `document.documentElement.scrollWidth` was 390, so nothing scrolls sideways.

## Inference, not shown by a run

- Every API route a token can reach goes through `AuthorizePrincipal` and so `authorizeToken`; this comes from reading `internal/api/api.go` (the gate for every `/api/` path) and is backed by the router-level test, not by a list of every route.
- Routes loopback serves without any session (`/api/v1/server`, `/openapi.json`, `/status`) answer a websites token on loopback, as they answer anyone there. Over the HTTPS listener they refuse it (tested).
- A token is refused before the scope check on `/api/v1/session/*` (403 `token_not_allowed`) and outside the token areas; those answers predate this change and keep their own wording.

## Not run

- The dev VM (`scripts/devvm`): no end-to-end run of WHMCS against a real panel with a websites token.
- A browser run against the real panel; the screenshots come from the synthetic fixture above.
- Dark theme and right-to-left layout of the new controls were not looked at.
- The line-by-line human review the enforcement commit asks for (sign-in, permissions).
