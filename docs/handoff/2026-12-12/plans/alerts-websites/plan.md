# Batch alerts-websites

Change: Alerts: three more read-only checks (a website near or at its disk quota, a hosting account in recovery_required, a website whose last restore test failed), wired in cmd/sifruno, with the panel's Alerts wording
Base: 999fdf2d2a47baa6876e928802d8515258c3333d

## u01-cmd-sifruno

Owns (only this unit edits these): cmd/sifruno/main.go, internal/alerts/alerts.go, internal/alerts/alerts_test.go, internal/alerts/checks.go, internal/alerts/checks_test.go, internal/alerts/deliver.go, internal/alerts/deliver_test.go, web/src/lib/alerts-api.test.mjs, web/src/lib/alerts-api.ts, web/src/shell/Alerts.tsx
Done when: go test ./internal/alerts ./cmd/sifruno passes, and only owned files changed.
