# A root-only test leaves no Linux user behind (root-test-cleanup)

Decision D-0017 in `.forge/decisions.md`. Test code only: no broker,
sign-in, permission or cutover code changes.

## Why

`TestRootOnlyEndProcessesTakesOnlyTheAccount`
(`internal/hostaccounts/native_linux_test.go`) makes two throwaway Linux
users, `sfend<uid>`, and runs `sleep 300` as each of them.

- **What went wrong.** The broker's helper did not end the first user's
  processes. That happens on a host whose account policy the broker does
  not support, such as this cloud container. The user's clean-up then ran
  `userdel` while those processes still ran. `userdel` refused ("user is
  currently used by process"), and the test dropped that error.
- **The result.** Every root run left one user and one group behind. The
  container used for this work has 82 of them (uids 59919 to 60000) from
  earlier runs. They are left as they are.

## What changes

- **Each throwaway user's clean-up ends its processes before `userdel`.**
  - It kills, as root, every process of the user's uid with
    `/usr/bin/pkill -KILL -U <uid>`.
  - It then waits until `/proc` shows none, unreaped ones included, which
    `userdel` also counts. It checks every 10 ms, for up to 10 s.
- **A failed removal is now a test error.**
  - A failing `userdel` is reported.
  - A failing `groupdel` is reported too, unless it exits 6 (no such
    group). Where `USERGROUPS_ENAB` is yes, `userdel` removes the private
    group itself.
- **The second user's own kill-and-wait clean-up is dropped.** The sweep
  covers it. It could also block for ever when the test had already read
  that process's exit.

## Evidence

All of this ran as root in the cloud container (`umask 022`,
`GOTOOLCHAIN=go1.27.1`).

| What | Result | File |
| --- | --- | --- |
| The test before the fix | Fails at "end the first user's processes: native account service unavailable" (the known container limit, below). Users 82 → 83: `sfend59918` is left with three `sleep 300` | `before-fix-run.txt` |
| Removing only the user that run made | `pkill` 0, `userdel` 0, `groupdel` 6 (already gone). Back to 82, the same names | `before-fix-cleanup-of-own-user.txt` |
| The test after the fix, once and then three times | Same container failure. Users stay at 82, names identical, no process left in uids 59000–60000 | `after-fix-run.txt` |
| Mutation: the fixed file with its `endAll` call removed | The clean-up now reports "the throwaway user sfend59917 is left: exit status 8 … currently used by process …" for both users and groups, instead of dropping it. The fix was then restored, and the two users that run left were removed the same way | `mutation-check.txt` |
| Root's rerun on the merged branch, twice | Users stay at 82, names identical, no process left | `root-rerun-merged.txt` |
| `gofmt -l`, `go vet ./internal/hostaccounts`, `go test ./internal/hostaccounts -skip 'TestRootOnly\|TestNative'` | All exit 0 | `vet-and-suite.txt` |

Each run now takes about 1.4 to 2.0 s instead of 0.1 s. This container's
PID 1 reaps orphaned processes about 1.6 s after they end, and the 10 s
limit covers that.

## Not run, and not in this change

- **The test's passing path.** In this container the broker's helper
  refuses the host's account policy, so the test fails before it ends any
  process, both before and after this change. It is one of the 12
  root-only tests that fail here on `main` too. The clean-up after a
  passing run was not exercised.
- **The AlmaLinux 9 dev VM.** Nothing ran there.
- **Other tests in the file.** `rootTestAccount` (`sfrec` users) and
  `TestRootOnlyFinishDelete` (`sffin` and `sfoth` users) also ignore
  `userdel` and `groupdel` errors. They are not changed:
  - they start no process as those users;
  - several of them delete the user on purpose, so a failing `userdel`
    is expected there.
- **The 82 users left by earlier runs.** They stay on the container; they
  are the owner's to remove.
