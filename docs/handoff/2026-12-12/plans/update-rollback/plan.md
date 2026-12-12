# Batch update-rollback

Change: Pre-upgrade snapshot and rollback: install.sh keeps the programs, panel UI and Sifruno's state before an update replaces them; new sifruno-rollback puts one back; guide section
Base: 2307e18587640eeae733b2c0a0d11d90e9e74051

## u01-docs-installation-md

Owns (only this unit edits these): docs/installation.md, scripts/install-public-ip.test.mjs, scripts/install/build-release.sh, scripts/install/install.sh, scripts/install/sifruno-rollback (new), scripts/install-rollback.test.mjs (new)
May read: scripts/install/sifruno-update, scripts/install/get.sh, internal/hostaccounts/update.go, web/src/lib/updates-api.ts
Done when: node --test scripts/*.test.mjs passes, and only owned files changed.
