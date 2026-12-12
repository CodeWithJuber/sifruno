# Decisions

Append-only — supersede an old choice with a NEW entry (`forge decide`), never an edit.

- **D-0017** (2026-12-12): The files-extract agent found that TestRootOnlyEndProcessesTakesOnlyTheAccount (internal/hostaccounts) leaves a Linux user behind on each root run where the helper does not end the first account's processes: its clean-up removes the users while their processes still run, so userdel fails and the error is dropped. This container had 82 such sfend users. -> ai (root-test-cleanup), from main: the test's clean-up ends every process of each throwaway user before removing it, and reports a removal that fails, so a root run on the dev VM leaves nothing behind. Test code only: no broker code changes. The router with Jev gave medium (Sonnet); it runs on Opus because Sonnet's weekly limit runs until 2026-12-18.

- **D-0001** (2026-12-11): PHP settings on a website: who may change them in the first slice? → Admin edits now; customer editing in a later slice behind its own review — safety is a must, the slice stays small enough for one person to review, and cPanel-like customer editing follows once the plan's limits are proven
