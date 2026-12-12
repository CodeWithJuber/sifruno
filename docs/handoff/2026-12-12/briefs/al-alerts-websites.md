# Batch al (alerts-websites), unit u01: three more alert checks

You are a worker in the Sifruno repo. Root (another session) integrates your commits. Read `/home/user/sifruno-al/AGENTS.md` and `/home/user/sifruno-al/CLAUDE.md` first and follow them. Decision D-0021 in `.forge/decisions.md` is why this batch exists.

## Where you work

- Worktree: `/home/user/sifruno-al/.forge/worktrees/alerts-websites/u01-cmd-sifruno`, branch `batch/alerts-websites/u01-cmd-sifruno`, based on `999fdf2`.
- `node_modules` and `web/node_modules` are symlinks already there. Never commit them.
- Evidence goes in `/tmp/claude-0/s/454673829483/scratchpad/al/` (create it). Use port 4548 for any vite preview, and stop only the processes you start (by process group).

## Files you own (edit only these)

- `internal/alerts/checks.go`, `checks_test.go`, `alerts.go`, `alerts_test.go`, `deliver.go`, `deliver_test.go`. A new file in `internal/alerts/` is fine.
- `cmd/sifruno/main.go`: only the alert wiring near `alerts.NewEvaluator` (around line 498–514).
- `web/src/lib/alerts-api.ts`, `web/src/lib/alerts-api.test.mjs`, `web/src/shell/Alerts.tsx`.

Do **not** edit:
- `internal/api/alerts.go`. Its operation description (line 89) lists the findings. In your report, give the new sentence for root to put in.
- `web/src/shell/home-model.ts`. Another batch owns it. Home reads `findingImpact` and `findingTone` from `alerts-api.ts`, so new kinds reach Home through those functions.
- `CHANGELOG.md` and `docs/`. Root writes them.

## What to build

Today the evaluator runs every 5 minutes with three checks on a fixed list: `DiskCheck` (a volume 85% full), `CertificateCheck` and `BackupCheck` (`internal/alerts/checks.go`). Each finding has `Key`, `Kind`, `Website`, `Title` and `Detail`. A finding says what happened, why it matters and what to do next. The production gate audit found three things that "show only in the panel or the journal; nothing is sent". Add a check for each:

1. **A website near or at its disk quota.**
   - Source: the account service's usage, `hostaccounts.SiteToolsService.UsageAll` (`internal/api/site_tools.go` `listUsage` reads it; `SiteUsage` has `DiskUsedKiB` and `DiskLimitKiB`; a limit of 0 means none).
   - Thresholds: "near" at the panel's 80% (`usageWarningPercent` in `web/src/lib/site-tools-api.ts`) and "full" at 100%. Keep one constant in Go and say in a comment that it matches the panel's.
   - Check only websites the Websites page lists (`AccountWebsites`). Name the website, the used and limit sizes in the units a person reads (`size` in `checks.go`), and what to do: free space in Files, or raise its limit in the website's Settings › Limits (check the panel's real menu name before you write it).
   - A full website cannot take uploads, and new files fail to save. Make the full one more urgent than the near one.
2. **A hosting account in `recovery_required`.**
   - `hostaccounts.Account.State == "recovery_required"`; see how `internal/api/websites.go` and `site_tools.go` treat it, and `internal/hostaccounts/journal.go`.
   - The audit says one such account blocks every change for every account on the server. Read the code and say exactly what it blocks; do not copy the audit's words unread.
   - Say what an admin does next, the way the panel already words it for that state (search the panel and the API for the `recovery` messages and reuse their steps).
   - `AccountWebsites` drops accounts that are not active or suspended. This check must see these accounts, so read the account list itself.
3. **The last restore test failed.**
   - `sitebackups.Manager.Server().LastDrill` (`internal/sitebackups/manager.go`, `RestoreDrill`) is server-wide: the last drill, of whichever website it was. When `Passed` is false, make one finding naming that website and when the test ran, with its message. Point to Server › Backups (check the page's real name and path).
   - The finding clears when a later drill passes.

For each new kind:
- A `Kind…` constant.
- `Key`s stable across runs, so the evaluator's new and resolved lists stay right. Read `evaluator.go`.
- A check that answers `ErrUnavailable` when its source is not set up (nil), as the others do.
- Wiring in `main.go` beside the others.

**The webhook payload keeps its shape.** Read `deliver.go` and its tests. New kinds travel in the same fields.

**Panel (`alerts-api.ts`, `Alerts.tsx`):**
- Accept the new kinds in `parseFinding`'s `kinds` list. Today it would drop any unknown kind, so check what happens to one and keep that safe.
- Give each new kind its impact and tone in `findingImpact` and `findingTone`.
- `fixHref` and `fixLink` should send the admin to the right place: the website's Files or Settings › Limits, the website for recovery, or Server › Backups for the drill.
- Use the design system already used in `Alerts.tsx` (shadcn/ui on Base UI, tokens, logical CSS properties). Errors say what, why and what next.

## How to prove it

1. **Tests first.** For each check, write the Go test before the code, run it to see it fail, and save that output (`go-fail-first.txt`). Cover each of these:
   - near, full, no limit (0) and under the threshold;
   - a suspended website;
   - recovery_required, active and partly deleted;
   - drill passed, drill failed, no drill yet;
   - a source that errors (the evaluator then keeps the check's earlier findings);
   - `ErrUnavailable`.

   Do the same for the panel's node tests (`node-fail-first.txt`).
2. **Webhook.** A test with an `httptest` server shows a new finding is delivered in the existing payload shape.
3. **Live, with the real binary.** Build `sifruno`, run the alerts evaluator against stand-in sources, and save what it prints. One way: a small Go test or program in your evidence folder that uses the real `alerts` package with fakes of the source interfaces. Also run `go test -run` on your new tests with `-v`, and save the output.
4. **Browser proof.**
   - Build the panel (`npm run -s panel:build` in the worktree). Serve `web/` with `npx --no-install vite preview --host 127.0.0.1 --port 4548 --strictPort`.
   - Write a Playwright script (`NODE_PATH=/opt/node22/lib/node_modules node script.mjs`) that gives the page stand-in answers for `GET /api/v1/alerts`, in the shape `internal/api/alerts.go` sends.
   - Show Settings › Alerts and Home with each new finding, as an admin, at 1440 and 390 px.
   - Check: each finding's words, its tone, the fix link's target, no sideways scroll, and no page errors.
   - Save screenshots and the PASS/FAIL log.
5. **Checks to run before you report:**
   - `umask 022; export GOTOOLCHAIN=go1.27.1`;
   - `go vet ./...` and `gofmt -l` on your files;
   - `go test ./internal/alerts ./cmd/sifruno ./internal/api -skip 'TestRootOnly|TestNative'` (always pass that `-skip`: the TestRootOnly tests leave Linux users behind as root);
   - `npm run -s typecheck`;
   - `node --test web/src/lib/*.test.mjs`;
   - `npm run -s panel:build`.

## Rules

- Commit on your branch in small commits. Each message ends with these two lines:
  ```
  Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>
  Claude-Session: https://claude.ai/code/session_01XX5u5R4sj5FyvZN2m4mMQD
  ```
  Before each commit, run `git diff --cached --check` and `/tmp/claude-0/s/454673829483/scratchpad/bin/gitleaks protect --staged --config .gitleaks.toml --no-banner`.
- Never push. Never run `forge verify` or `forge ship`. Never amend or force anything.
- Add no dependencies. Run `npx` only with `--no-install`.
- Use only example.com names and documentation addresses (192.0.2.x, 203.0.113.x) in tests.
- Read no credential, key or htpasswd file. Touch no production server, `.state`, or process you did not start.
- No root broker, sign-in, permission, credential or cutover change. If you find one is needed, stop and report it.
- After two failed fixes of the same problem, stop and report the blocker.
- Write no model identifier in commits or code.

## Report back

- Your commits (hash and subject).
- Files changed.
- Each command you ran, with its exit code and its pass/fail counts.
- Where the evidence is.
- The sentence for `internal/api/alerts.go`'s description.
- What you did not run, and anything you are unsure of.

Keep evidence (what ran) apart from inference (what you think).
