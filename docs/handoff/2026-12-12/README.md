# Handoff: where development stopped on 2026-12-12

Development stopped here at the owner's request, at about 07:50 UTC.
The automated loop and its three build agents were stopped part-way. This
folder holds the plans, briefs, reviews and studies that were in the
session's scratch folder, so the work can go on from GitHub alone.

This branch is a record. It is not meant to be merged into `main` as it
is.

## Pull requests open when work stopped

All three were merged into `main` the same day, after the stop.

| PR | Branch | State |
|---|---|---|
| #117 | `claude/files-extract` | Merged (2dd0c0b). |
| #118 | `claude/panel-address` | Merged (4f6fd86). |
| #120 | `claude/cert-off-followups` | Merged (32893de), after a test-file fix (589b42d) and a merge of `main` (721003f). |

## Work in progress, pushed but not finished

### `claude/files-compress`: Compress in Files (decision D-0020)

- It is based on `claude/files-extract` (#117). #117 is merged, so its
  pull request goes to `main`; merge `main` into it first.
- The server side is complete, in six commits:
  - `sitefiles`: the compress itself;
  - the broker, marked "needs human review: root broker";
  - the client;
  - the API route;
  - the customer route, marked "needs human review: permissions";
  - the words.
- The panel is unfinished. The last commit, "WIP panel: Compress in Files
  (unfinished)", holds the Compress action in `SiteFiles.tsx`,
  `files-compress.ts` and the `files-api` client.
  - Checked on that commit: the panel typecheck passes, and the two panel
    test files pass 31 of 31.
  - Not run: the full checks, the browser proof and the dev VM.
- Still to do:
  - finish the panel;
  - an independent review of the server code;
  - merge `main`, with the changelog entry kept under `## [Unreleased]`;
  - run the full checks and the browser proof;
  - write `docs/proofs/files-compress/` and the changelog entry.
- Brief: [briefs/ak-files-compress.md](briefs/ak-files-compress.md).
- Plan: [plans/files-compress/](plans/files-compress/).

### `claude/alerts-websites`: alerts for a website's disk, an account that needs a check, and a failed restore test (decision D-0021)

- The decision commit and four commits, on `main` as of `746c97c` (before Release 0.3.0).
- The unit's own checks passed:
  - Go tests (`cmd/sifruno` 11, `internal/alerts` 32, `internal/api` 357);
  - go vet and gofmt;
  - Node 939 pass, 0 fail;
  - panel typecheck;
  - the browser run, 124 of 124 PASS.
- Still to do:
  - root review;
  - update the description of `internal/alerts/alerts.go` near line 89;
  - merge `main`, with the changelog entry under `## [Unreleased]`;
  - run the full checks;
  - write `docs/proofs/alerts-websites/` and the changelog entry.
- Brief: [briefs/al-alerts-websites.md](briefs/al-alerts-websites.md).
- Plan: [plans/alerts-websites/](plans/alerts-websites/).

### Update rollback (decision D-0022): planned, not started

- It keeps the programs, the panel and Sifruno's state before an update
  replaces them, and adds `sifruno-rollback` and a "Go back to the
  previous release" section in the installation guide.
- The agent was stopped before it changed any file, so there is no
  branch for it.
- Brief: [briefs/am-update-rollback.md](briefs/am-update-rollback.md).
- Plan: [plans/update-rollback/](plans/update-rollback/).
- Its state copy and restore touch credentials and need human review.

## Decisions

- [decisions/D-0020-D-0022.md](decisions/D-0020-D-0022.md): the decisions
  for the three batches above.
- [decisions/untracked-move-define-table.md](decisions/untracked-move-define-table.md)
  and [decisions/untracked-ux-plain-words.md](decisions/untracked-ux-plain-words.md):
  two decision logs that were never committed. Their batches are merged.

## Follow-ups found in review, not built

From [reviews/aj-cert-off-followups.md](reviews/aj-cert-off-followups.md):

- **F9:** the certificate finding in `internal/alerts/checks.go`.
- **F10:** an expired certificate on a changed folder promises retries
  "every few hours".
- `web/src/lib/databases-api.ts` still says "run Sifruno's installer
  (install.sh)"; give the installer command instead, as #120 does.
- An alias whose certificate is off tells a customer "this server".
- The long fill paragraph is hard to read at 390 px wide.
- **F13/F14:** `certificates_set_up` means that a certificate manager is
  configured, not that it works.

Other review notes:

- [reviews/ah-panel-address.md](reviews/ah-panel-address.md).
- [reviews/ag-dns-aaaa-advice.md](reviews/ag-dns-aaaa-advice.md).

## Production gate items still open

These come from the read-only production-gate audit. Each gives the
control number and who must review it.

- API token scopes (control 10; needs human review).
- Signed releases (control 14). A new GitHub Action may need the
  maintainer's approval.
- A copy of the panel's state off the server (control 18; needs human
  review).
- IO limits for each account (control 8; needs root broker review).
- Backup steps in the customer's part of the panel (control 9; needs
  human review).
- Service health (control 16). It touches `cmd/sifruno/main.go`.
- A disk quota taken from the plan (control 12).
- MariaDB limits for each account (control 13).
- A placeholder certificate for a moved website (control 14; needs
  migration review).

## UX redesign and panel study

- [ux-redesign/](ux-redesign/) has three audits:
  - `admin.md`: the admin's jobs, against WHM;
  - `customer.md`: the customer's jobs, against cPanel;
  - `model.md`: the model and the names.
- [panel-study/](panel-study/) has the study of cPanel alternatives:
  `study.md`, `summary.md`, and `issue-drafts.md`, 17 issue drafts not yet
  opened. Opening them is the maintainer's call.

## Shelved

- [shelved/dual-stack-dns.patch](shelved/dual-stack-dns.patch): naming the
  AAAA record beside the A record on a dual-stack server.
  - It was shelved because websites are served over IPv4 only by design.
  - Any IPv6 work has to start from the broker's listeners.
  - The local branch `claude/dual-stack-dns` was never pushed.
- [shelved/release-0.2.0-changelog-unstaged.diff](shelved/release-0.2.0-changelog-unstaged.diff):
  a staged change left in the 0.2.0 release worktree. 0.2.0 was released
  without it, so the change is obsolete.
- [shelved/ux-flows-a-u02-recapture/](shelved/ux-flows-a-u02-recapture/):
  a fresh set of screenshots of the admin lists (batch ux-flows-a, unit
  u02) that was taken and never committed.

## How to continue

1. Read [AGENTS.md](../../../AGENTS.md); its rules hold.
2. Finish `claude/alerts-websites` first. It needs only the root steps
   listed above.
3. Finish `claude/files-compress`: the panel, then the review, the proof
   and the documentation.
4. Start update rollback from its brief and plan.
5. Choose the next batch from the follow-ups, the production gate items
   and the UX redesign:
   - route the choice with `forge route ... --mode unattended`;
   - record it as D-0023.
