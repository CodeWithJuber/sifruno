# Batch am (update-rollback), unit u01: keep the previous release before an update, and put it back

You are a worker in the Sifruno repo. Root (another session) integrates your commits. Read `AGENTS.md` and `CLAUDE.md` in your worktree first and follow them. Decision D-0022 in `.forge/decisions.md` says why this batch exists.

## Where you work

- Worktree: `/home/user/sifruno-am/.forge/worktrees/update-rollback/u01-docs-installation-md`. Branch: `batch/update-rollback/u01-docs-installation-md`. Base: `2307e18`.
- `node_modules` and `web/node_modules` are symlinks that are already there. Never commit them.
- Put evidence in `/tmp/claude-0/s/454673829483/scratchpad/am/`; create the folder.
- Stop only the processes you start.

## Files you own (edit only these)

- `scripts/install/install.sh`
- `scripts/install/build-release.sh`
- `scripts/install/sifruno-rollback` (new)
- `scripts/install-rollback.test.mjs` (new)
- `scripts/install-public-ip.test.mjs`, only if a change of yours breaks it
- `docs/installation.md`

You may read anything. Read these first: `scripts/install/sifruno-update`, `scripts/install/get.sh`, `internal/hostaccounts/update.go` (how the broker starts an update), `web/src/lib/updates-api.ts`, and how the panel and broker write their state.

Do **not** edit:
- `README.md`. It links `docs/installation.md#roll-back`, so keep the heading "Roll back" as it is, or tell root in your report.
- `CHANGELOG.md` and `docs/proofs/`. Root writes them.
- The panel (`web/`), Go code and workflows.

## The problem

**Update now** on the panel's Updates page makes the broker run `sifruno-update` as root, in `sifruno-update.service`. That runs `get.sh`, which runs the new release's `install.sh` with the options in `/etc/sifruno/install-options`.

`step_programs` in `install.sh` overwrites `/usr/local/lib/sifruno/bin/*` and swaps `/usr/local/lib/sifruno/ui`. Nothing keeps the release that was running before. If the new release is broken, the admin has no way back except reinstalling an older tag and hoping its state still reads.

The production gate audit (control 15, a must-fix before paying customers) asks for three things:

- a copy before the binaries are replaced;
- a `sifruno-rollback` script that stops, restores and starts;
- an uninstall that keeps the data.

## What to build

1. **Keep the running release before an update changes it.** Add a step to `install.sh`.
   - It runs only when Sifruno is already installed: `$BIN_DIR/sifruno` exists.
   - It runs before the first step that changes Sifruno's programs, UI, units or state. Read `main` and the steps, and decide which step that is.
   - It keeps:
     - the programs (`$BIN_DIR`) and the UI (`$UI_DIR`);
     - the unit files the installer writes;
     - `$INSTALL_OPTIONS`;
     - every folder of Sifruno's own state that the older programs need to run as they did.
   - For each state folder, read the code that writes it (panel state under `/var/lib/sifpanel`, `/var/lib/sifruno-broker`, `/var/lib/sifruno-acme`, `/var/lib/sifruno-update` and any others). Decide whether a rollback needs it, and list your reasons in the report.
   - Website files, homes, databases and mail are **not** kept. Say so in the step's words and in the guide.
   - It writes to one dated folder, only root can read it (0700 root:root): for example `/var/lib/sifruno-rollback/<UTC YYYYMMDD-HHMMSS>-<old version>`.
     - Include a small manifest: the old version (`$BIN_DIR/sifruno --version`), the release being installed, the time, and what was kept.
     - Write it to a temporary name and rename it once it is complete. A half-written copy must never look kept.
   - It keeps the last 3 such folders and removes older ones only after the new one is complete.
   - Before copying, check free space against what it will copy. If the space is not there, stop before anything changes. Say what happened, why, and what to do: free space, or the path to remove old kept releases.
   - The broker and the panel write their state while running. Read how they write it, for example temp file plus rename, or a journal. Then choose one:
     - stop both units for the copy (they restart at the end of an install anyway);
     - or show that a copy while running is consistent.

     Say which you chose and why.
   - `--dry-run` only says what it would keep and where, and changes nothing.
   - SELinux: the installer labels its folders (`relabel`, `label_programs`). Make sure a restored copy gets the right labels back.
2. **`sifruno-rollback`, a new program installed with the others.**
   - Add it to `PROGRAMS` and to `build-release.sh`'s copy line. Check `scripts/release.test.mjs` and `runtime-package.test.mjs` for lists of release files.
   - Root only; it refuses otherwise.
   - With no arguments, it lists the kept releases: name, old version, when, size. It says what putting one back does.
   - `sifruno-rollback --dry-run NAME` says what it would do.
   - `sifruno-rollback NAME`:
     - refuses while an update runs (`sifruno-update.service` active, or the update's own lock or status; read `sifruno-update`);
     - first keeps what runs now, in the same way, so a rollback can itself be undone;
     - stops `sifruno.service` and `sifruno-broker.service`;
     - puts back the programs, UI, units and state it kept, then runs `systemctl daemon-reload` and starts both units;
     - waits until they are active and the panel answers on its loopback address, as `step_start` does;
     - says plainly whether it worked.

     On failure it says what happened, why, and what to do next.
   - **State is the hard part.** Restoring an older copy of the broker's state after hosting accounts were created or deleted could leave Linux users, homes or databases that the state no longer knows, or the reverse. Read the broker's state and journal code. Then decide one of these:
     - restore programs, UI and units by default, and state only with an explicit option and a written warning;
     - or always restore state, but only if you can show it is safe.

     Whatever you choose, the program and the guide must say what is lost: changes made in the panel since that update.
   - Use absolute paths for the tools it runs, as the other install scripts do. Check their style.
3. **The installer's end text and the guide.**
   - `print_rollback`'s text: when a kept release exists, name `sifruno-rollback` and the kept folder.
   - `docs/installation.md`, under Update Sifruno: add a section "Go back to the previous release" with the commands, what is kept, where, how many, what is lost, and how to remove kept releases.
   - Also in the guide: an uninstall that keeps the data (websites, databases, homes, backups). Write it as steps, next to "Roll back", without renaming that heading.

## How to prove it

1. **Tests first.** Write `scripts/install-rollback.test.mjs` before the code. Run it, watch it fail, and save the output as `node-fail-first.txt`.
   - Follow the style of `scripts/install-public-ip.test.mjs`. That style runs bash on the installer's own functions with `SIFRUNO_INSTALL_FUNCTIONS_ONLY=1`, under `set -euo pipefail`, with stand-in tools first on `PATH`.
   - Paths in `install.sh` are readonly constants. Design the functions so a test can point them at a temporary folder, for example a function that takes its folders as arguments.
   - Do not add an environment variable that redirects a root-run path in production. If you think one is needed, stop and report.
   - Cover:
     - a first install keeps nothing;
     - an update keeps a complete copy with its manifest;
     - a fourth kept release removes the oldest;
     - not enough space stops before anything changes;
     - a copy that fails part-way leaves no kept folder and changes nothing;
     - `--dry-run`;
     - `sifruno-rollback` with no arguments, `--dry-run`, a refused run while an update runs, a run as a non-root user, an unknown name, and a full put-back. For the full put-back, use stand-in `systemctl` and `curl` that record their calls. Show that the files come back byte for byte, with their modes.
2. **Live run.** Run the real `sifruno-rollback` and the real `install.sh` step on a temporary tree, with stand-in `systemctl`, and save the transcript.
   - This container is not AlmaLinux 9 and has no systemd. Say that the dev VM run was not done; do not claim it.
3. **Checks before you report:**
   - `node --test scripts/*.test.mjs`
   - `bash -n` on each script
   - `shellcheck` if it is installed (say if it is not)
   - `npm run -s check:workflows`
   - `git diff --check`

## Rules

- Commit on your branch in small commits. Each message ends with these two lines:
  ```
  Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>
  Claude-Session: https://claude.ai/code/session_01XX5u5R4sj5FyvZN2m4mMQD
  ```
- The commit that copies or restores state (it holds the panel's and broker's keys) is its own commit. Its message says "needs human review: credentials".
- Before each commit, run `git diff --cached --check` and `/tmp/claude-0/s/454673829483/scratchpad/bin/gitleaks protect --staged --config .gitleaks.toml --no-banner`.
- Never push. Never run `forge verify` or `forge ship`. Never amend or force anything.
- Add no dependencies. Run `npx` only with `--no-install`.
- Use only example.com names and documentation addresses (192.0.2.x, 203.0.113.x) in tests.
- Read no real credential, key or htpasswd file.
- Never run `install.sh` or `sifruno-rollback` against the real `/usr/local/lib/sifruno`, `/var/lib` or `/etc` of this container. Use only temporary trees.
- Touch no production server, `.state`, or process you did not start.
- After two failed fixes of the same problem, stop and report the blocker.
- Write no model identifier in commits or code.

## Report back

- Your commits, with hash and subject.
- The files you changed.
- Each command you ran, with its exit code and pass/fail counts.
- Where the evidence is.
- What is kept and why (each state folder), and the state choice for a rollback, with your reasons.
- What you did not run, and anything you are unsure of.

Keep evidence (what ran) apart from inference (what you think).
