# Contributing to Sifruno

Thank you for helping. Sifruno is in Phase 1: it hosts WordPress and PHP sites
on a fresh AlmaLinux 9 server, and parts of it still need an outside review.
Small, well-tested changes are the easiest to merge.

- New here? [docs/features.md](docs/features.md) lists what Sifruno can do,
  [docs/architecture.md](docs/architecture.md) says how the parts fit
  and which folder holds what, and [docs/roadmap.md](docs/roadmap.md) what is
  done, being built and not planned.
- Found a bug? Open an issue with the bug report form.
- Want a feature or a larger change? Open an issue first, so we can agree on
  the approach before you spend time on it.
- Found a security problem? Do not open an issue. Follow [SECURITY.md](SECURITY.md).

Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## How the project works

[AGENTS.md](AGENTS.md) has the working rules for people and AI agents. The
ones that matter most for a pull request:

- One thin slice per pull request: a single flow someone can see working.
- Every root action is one of the broker's fixed, typed operations, with
  validated arguments and a direct exec of an absolute path. Nothing else
  reaches the host.
- The root broker, sign-in, permissions, credentials and migration cutover are
  read line by line by a person before merge. Keep a change to any of them in
  its own commit and write "needs human review" in the commit message and the
  pull request.
- `internal/whmapi` is frozen (bug and security fixes only), and
  `internal/mailhost`, `dnshost`, `tlshost` and `backuphost` take bug fixes
  only.
- New UI uses the one design system: shadcn/ui on Base UI with Tailwind 4,
  themed from `assets/design-tokens.json` ([DESIGN.md](DESIGN.md)).
- A new dependency needs the maintainer's approval. Say why in the pull
  request.
- Use made-up data in code, tests and docs: `example.com` names and the
  `192.0.2.0/24`, `198.51.100.0/24` and `203.0.113.0/24` documentation
  addresses. Never commit a real server address, customer data, a key or a
  token.

## Set up

You need Linux, Git, Go 1.27.1, Node.js 24.19.0 and Python 3. The CI
workflow pins the same versions.

```bash
git clone https://github.com/CodeWithJuber/sifruno.git
cd sifruno
npm ci --ignore-scripts --no-audit --no-fund
npm --prefix web ci --ignore-scripts --no-audit --no-fund
```

To run the panel on your machine, follow "Run from source on your own
machine" in [docs/installation.md](docs/installation.md). To run the hosting
proofs on a real AlmaLinux 9 guest, see [scripts/devvm](scripts/devvm/README.md).

## Run the checks

[.github/workflows/source-checks.yml](.github/workflows/source-checks.yml) is
the list of checks every pull request must pass. To run them locally:

```bash
# Go. One hostaccounts fixture fails under umask 077.
umask 022
go vet ./...
go test ./... -count=1

# UI and Node tests
npm run panel:typecheck
npm run panel:build
node --test web/src/lib/*.test.mjs scripts/*.test.mjs lab/*/*.test.mjs
npm run brand:check

# The billing modules (CI uses PHP 8.4)
php integrations/whmcs/tests/run.php
php integrations/fossbilling/tests/run.php

# Python fixture tests: see the python job in source-checks.yml, for example
python3 -m unittest discover -s lab -p test_capture.py

# Workflows and licensing
npm run check:workflows
reuse lint
```

Some Go tests need more of the machine than CI's run gives them:

- The mail copy tests run `/usr/bin/rsync` and fail without it.
- The `TestRootOnly*` tests run as root and skip otherwise. They make users and
  write under `/etc` and `/var/lib`, so use a disposable machine.
- Those in `hostaccounts` that open the real system need what the account broker
  needs: `passwd`, `group` and `shadow` in `/etc/nsswitch.conf` each read
  `files` and nothing else, and `/etc/default/useradd` has exactly one
  `CREATE_MAIL_SPOOL=yes` or `=no` line.
- The root tests of `hostwebruntime` want `umask 077`: they require folders of
  mode 0700.

`reuse` is the [REUSE tool](https://reuse.software/) (`pipx install reuse`).
If you change a workflow, `npm run check:workflows` checks the rules for a
public repository; [AGENTS.md](AGENTS.md) lists them.

## Commits and pull requests

- Keep each commit to one change, with a short subject in the imperative
  ("Fix login redirect loop") and a body that says why.
- Add a line under "Unreleased" in [CHANGELOG.md](CHANGELOG.md) for a change
  users or operators will notice. A new feature, or one that moves in the menu,
  also changes its line in [docs/features.md](docs/features.md).
- Fill in the pull request template: what changed, how you tested it, and
  what you did not test.
- Say what ran where. A test that passes on your machine is not the same as a
  proof on the AlmaLinux 9 dev VM, and either is fine to report as long as it
  is clear which one you ran.

## Releases

**A release is made by merging a pull request "Release X.Y.Z".** That one
raises the version in the package files. Merging any other pull request
releases nothing, however many there are: they collect under "Unreleased" in
[CHANGELOG.md](CHANGELOG.md), and servers keep getting the last release. A
version that seems stuck means no such pull request was merged.

The shortest path for the maintainer, with X.Y.Z as the new version:

1. Open a pull request "Release X.Y.Z" that adds the changelog's heading and
   raises the version in the two `package.json` files.
2. Merge it. The **Release** run then makes the tag `vX.Y.Z` and the release
   by itself, usually within ten minutes or so.

[Cutting a release](#cutting-a-release) has the commands. A contributor does
one thing for a release: a line under "Unreleased" for a change people will
notice.

Nobody builds or uploads a release by hand:
[.github/workflows/release.yml](.github/workflows/release.yml) runs every
source check on the merged commit, builds the tarball with the pinned Go and
Node versions, checks it, tags the commit and publishes the release with its
checksum and the changelog's section as notes. That published release is what
`get.sh` installs on a new server and what the panel's **Updates** page offers
to an installed one.

### Settings that guard a release

The workflow's checks catch mistakes. Only the repository's settings stop
someone with push access from publishing, and only the owner can see and
change them. Under **Settings**, these belong there:

- **Rules → Rulesets**, a tag ruleset for `refs/tags/v*` that restricts
  updates and deletions, so nobody moves or removes a release's tag. Leave
  creations open: the Release workflow makes the tag. If you restrict them
  too, its publish job stops and asks you to push the tag yourself.
- **Rules → Rulesets**, a branch ruleset for `main` that requires a pull
  request and the source checks. A merge can make a release, so this is
  what stands before one.
- **Environments**, one named `release`. With the maintainer as its required
  reviewer, the publish job waits there for a click before anything reaches a
  server. Without a reviewer, a merged "Release X.Y.Z" is published as soon
  as its checks and its build pass.
- **General → Releases → Enable release immutability**, so a published
  release's files and tag can never be changed. It applies only to releases
  published after it is turned on.

### Cutting a release

1. Open a pull request named "Release X.Y.Z" that does two things:
   - In [CHANGELOG.md](CHANGELOG.md), add the heading
     `## [X.Y.Z] - YYYY-MM-DD` directly under `## [Unreleased]`. The entries
     below it become this release's, and "Unreleased" is left empty.
   - Raise the version in the package files: run
     `npm version X.Y.Z --no-git-tag-version` in the repository's root and
     again in `web/`.
   `bash scripts/ci/release.sh check vX.Y.Z` says what is still missing. Run
   it on your branch with `SIFRUNO_RELEASE_MAIN=HEAD` before it.
2. Merge it, and watch the **Release** run in the Actions tab. It refuses a
   version that is not newer than the last release, and a commit whose
   changelog has no section for the version or still has entries under
   "Unreleased", or whose package files carry another version. Each refusal
   says what to do.
3. If the `release` environment has a required reviewer, the publish job
   waits for approval: open the run, choose **Review deployments**, tick
   `release` and approve. When the run is green, the release is on the
   [Releases page](https://github.com/CodeWithJuber/sifruno/releases), and a
   server's **Updates** page offers it within a few minutes.

Do not merge another pull request with a changelog entry until the run is
green. If this one has to be repeated, that entry would stop it.

### When a release run fails

- **A check or the build failed.** Nothing was published and there is no tag.
  Fix the cause in a pull request that puts its changelog entry in the
  `## [X.Y.Z]` section, not under "Unreleased". Merging it makes the release.
- **The run stopped for a reason outside the repository** (a runner or
  network error) or was cancelled. Open the run and choose **Re-run failed
  jobs**. The publish job checks again that the tag, where there is one,
  names the commit that was built.
- **The publish job could not make the tag.** Push it yourself on the commit
  the job names: `git tag vX.Y.Z COMMIT`, then `git push origin vX.Y.Z`. The
  pushed tag starts the workflow again.
- **The publish job says a release for the tag already exists.** If it is a
  draft that an interrupted run left behind, delete the draft on the Releases
  page and re-run the publish job. If it is published, leave it: release the
  next version instead.

Before 1.0.0, raise the middle number for a release with new features and the
last number for one with fixes only. A published release is never replaced,
because servers may have installed it: to ship a fix, release the next
version. The one-line installer at get.hostlelo.com serves `get.sh` from a
pinned tag; [its README](deploy/cloudflare/get-hostlelo/README.md) ("Update
it") says when to move the pin.

## Licence and the Contributor License Agreement

Sifruno is licensed under the [GNU AGPL version 3 only](LICENSE). Before your
first pull request can be merged, you sign the
[Contributor License Agreement](CLA.md) once: the CLA check comments on your
pull request, and you reply with

> I have read the CLA Document and I hereby sign the CLA

You keep the copyright in your work. The CLA lets the maintainer also offer
Sifruno under commercial terms; [LICENSING.md](LICENSING.md) explains why.

Every file needs copyright and licence information for `reuse lint`.
[REUSE.toml](REUSE.toml) covers new files as AGPL-3.0-only by default. If you
add a file from another project, keep its notice, add an annotation for it to
`REUSE.toml`, add its licence text with `reuse download <SPDX-ID>`, and say
where it came from in the pull request.
