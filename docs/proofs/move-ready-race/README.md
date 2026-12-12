# A cutover action is never lost to the move's own save (move-ready-race)

Decision D-0008 in `.forge/decisions.md` (recorded on
`claude/ux-moves-list`). Built from `main` at `2fae06e`. The change is in
`internal/wizard` only: `job.go`, `migrate.go`, `runner.go` and
`migrate_test.go`. **Needs human review: migration cutover.**

## The race

A move ("Move a website here") runs in the panel's own goroutine and keeps
its own copy of the job record. It saves the whole copy at every step
(`run.touch`, `Runner.save`, `Store.put`). It saves "succeeded" before its
last two steps: the comparison (`verifyStep`, up to 30 minutes) and
removing its key from the old server (`removeKey`, up to 3 minutes on
`WHM.Finish`). The move's page offers Compare again, Accept and Mark ready
as soon as the record says succeeded. On `main`, those actions read the
stored record, changed it and saved it, so:

- Mark ready or Accept, pressed while the move removed its key, answered
  200 with the gate, the DNS records or the acceptance. The move's next
  save wrote its older copy over them: the gate went back to open or
  closed, and the activity row was gone.
- Compare again, pressed during the move's own comparison, was allowed
  (no comparison recorded yet). It started a second comparison, and the
  move's next save dropped its "running" mark and its activity row.
- A site deleted from its page during those steps lost its `removed_at`
  and `delete_revision` marks to the move's next save, so the deleted
  site came back in Websites.
- Two actions, or an action and the comparison that Compare again
  started, each read and saved without a common lock. One could drop the
  other's change, and presses that arrived together could start more than
  one comparison.

## The fix

- Accept, Mark ready and Compare again are refused (409) while the move's
  run is live: "The move is still running its own steps, so nothing was
  changed: it compares the copy itself, and it writes this record until
  its last step has ended. Wait until every step has ended, then try
  again." The check (`Runner.live`) is made before the record is read. A
  run gives up its running slot only after its last save (the deferred
  `release` in `StartMigration`), and a job ID never runs again, so once
  the check passes the run writes the record no more.
- After the run has ended, each action reads, checks and changes the
  stored record in one step under the store's lock (`Store.update`,
  through `changeMigration`). So does the end of a comparison that
  Compare again started.
- The run's save (`Store.putRun`) keeps a site delete's marks.
- Mark ready also waits for a running comparison. Its result decides the
  gate, and a gate marked ready stays ready whatever the comparison finds.

Who writes which part of a move's record is written above
`changeMigration` in `internal/wizard/migrate.go`.

## What ran, and what it shows

All in this cloud container, under `umask 022` with `GOTOOLCHAIN=go1.27.1`.

- `before-fix.txt`: the new tests run by root against `main`'s code
  (`2fae06e` with only the new `migrate_test.go`), exit 1. All four cases
  of `TestAdminActionsDuringTheMovesLastStepsAreNeverLost` fail with the
  lost update: Mark ready, Accept, Compare again and the site delete. The
  tests hold the move in its comparison or its key step through its
  Verify hook and a broker whose `FinishMigration` waits, with no sleeps.
  `TestMarkReadyWaitsForARunningComparison` fails too.
  `TestCompareAgainStartsOneComparisonAtATime` passes there by chance in
  one run.
- `before-fix-compare-again-500.txt`: that concurrency test 500 times on
  `main`'s code (the unit's run), exit 1. In 13 of 500 runs, 8 presses
  that arrived together started 2 or 3 comparisons.
- `after-fix-compare-again-500.txt`: the same 500 times on the fix (root's
  run), exit 0.
- `after-fix-race.txt`: the three new tests 3 times under `-race` on the
  merged branch (root's run), exit 0, no data race.
- `wizard-package-race.txt`: the whole `internal/wizard` package under
  `-race` (the unit's run), 104 tests, exit 0.

**Full checks** on the merged branch `dbb24d6`, all exit 0:
`go vet ./...`; `go test` over 62 packages (skipping the 12
`TestRootOnly`/`TestNative` tests that fail as root in this container on
`main` too); `node --test web/src/lib/*.test.mjs` 736 passed, 0 failed;
`scripts/lab` tests 99 passed; `npm run panel:typecheck`;
`npm run check:workflows`; `git diff --check`; `npm run panel:build`; and
the Python suites.

## Not done here

- No browser run and no screenshot: the panel's page did not change. It
  still offers the three buttons during the comparison and key steps, and
  now shows the server's refusal in its problem box when one is pressed.
  Hiding them while those steps run is a separate web change.
- `RemoveSite` (`internal/wizard/remove.go`) still allows deleting a moved
  site while its move compares the copy or removes its key. Its marks are
  now kept.
- Not run: the AlmaLinux 9 dev VM (the OpenSandbox expired on
  2026-12-09), a real move between two servers, and a person's review.
