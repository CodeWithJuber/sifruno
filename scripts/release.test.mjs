import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

// scripts/ci/release.sh, which the Release workflow runs before it builds a
// release and to write its notes. Each test makes a small Git repository of
// its own: no network, and nothing of this checkout is read except the
// script and, in the last tests, the workflow and the changelog.
const script = fileURLToPath(new URL("ci/release.sh", import.meta.url));
const sum = "9dda2d3eb6bb93fc65d82c9b17684a7298aa3518dd5611e8dd55e91946ac1b2b";

const changelog = (sections) => "# Changelog\n\n" + sections.join("\n");
const unreleased = "## [Unreleased]\n";
const pending = "## [Unreleased]\n\n### Added\n\n- Something not released yet.\n";
const v020 = "## [0.2.0] - 2026-12-12\n\n### Added\n\n- Email in a customer's menu.\n  It says what the server does.\n\n### Fixed\n\n- A move's last step no longer stays running.\n";
const v010 = "## [0.1.0] - 2026-12-08\n\n### Added\n\n- The first test release.\n";
const pkg = (version) => JSON.stringify({ name: "x", version, private: true }, null, 2) + "\n";

function git(dir, ...args) {
  const run = spawnSync("git", ["-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false", ...args], { cwd: dir, encoding: "utf8" });
  assert.equal(run.status, 0, `git ${args.join(" ")}: ${run.stderr}`);
  return run.stdout.trim();
}

// repo makes a checkout on main with one commit holding the three files.
function repo(t, { log = changelog([unreleased, v020, v010]), root = "0.2.0", web = "0.2.0" } = {}) {
  const dir = mkdtempSync(join(tmpdir(), "sifruno-release-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  git(dir, "init", "--quiet", "--initial-branch=main");
  mkdirSync(join(dir, "web"));
  writeFileSync(join(dir, "CHANGELOG.md"), log);
  writeFileSync(join(dir, "package.json"), pkg(root));
  writeFileSync(join(dir, "web", "package.json"), pkg(web));
  git(dir, "add", ".");
  git(dir, "commit", "--quiet", "-m", "first");
  return dir;
}

function release(dir, ...args) {
  return spawnSync("bash", [script, ...args], { encoding: "utf8", env: { ...process.env, SIFRUNO_RELEASE_REPO: dir, SIFRUNO_RELEASE_MAIN: "main" } });
}

test("due names the package file's version until its tag exists", (t) => {
  const dir = repo(t);
  let run = release(dir, "due");
  assert.equal(run.status, 0, run.stderr);
  assert.equal(run.stdout, "v0.2.0\n");
  // Another release's tag changes nothing; this version's own ends it, also
  // when main has moved on since.
  git(dir, "tag", "v0.1.0");
  assert.equal(release(dir, "due").stdout, "v0.2.0\n");
  git(dir, "tag", "v0.2.0");
  writeFileSync(join(dir, "more"), "x");
  git(dir, "add", ".");
  git(dir, "commit", "--quiet", "-m", "later");
  run = release(dir, "due");
  assert.equal(run.status, 0, run.stderr);
  assert.equal(run.stdout, "");
  assert.equal(run.stderr, "");
});

test("due is not misled by a branch named like the tag, and refuses a version no release can have", (t) => {
  const dir = repo(t);
  git(dir, "branch", "v0.2.0");
  assert.equal(release(dir, "due").stdout, "v0.2.0\n");
  for (const version of ["0.2.0-rc1", "0.2", "", "0.2.0\nv9.9.9"]) {
    const run = release(repo(t, { root: version }), "due");
    assert.equal(run.status, 1, JSON.stringify(version));
    assert.equal(run.stdout, "");
    assert.match(run.stderr, /cannot be released\.\n {2}Why: .*\n {2}What to do: /);
  }
});

test("check passes for a commit of main with its changelog section and package versions", (t) => {
  const dir = repo(t);
  const run = release(dir, "check", "v0.2.0");
  assert.equal(run.status, 0, run.stderr);
  assert.match(run.stdout, /v0\.2\.0 can be released from commit [0-9a-f]{7,}/);
  assert.equal(run.stderr, "");
});

test("check refuses a tag that is not vMAJOR.MINOR.PATCH, before anything else", (t) => {
  const dir = repo(t);
  for (const tag of ["0.2.0", "v0.2", "v0.2.0-rc1", "v0.2.0.1", "V0.2.0", "v0.2.x", "latest", "", "v0.02.0", "v01.2.3", "v0.2.00", "v10000.0.0"]) {
    const run = release(dir, "check", tag);
    assert.equal(run.status, 1, `tag "${tag}"`);
    assert.match(run.stderr, /is not a release tag\.\n {2}Why: .*vMAJOR\.MINOR\.PATCH.*\n {2}What to do: /);
    assert.doesNotMatch(run.stderr, /CHANGELOG|package\.json/);
  }
});

test("check says what is wrong, why and what to do when the changelog has no section for the version", (t) => {
  // Only Unreleased has entries: the usual state before the release's pull request.
  const dir = repo(t, { log: changelog([pending, v010]) });
  const run = release(dir, "check", "v0.2.0");
  assert.equal(run.status, 1);
  assert.match(run.stderr, /CHANGELOG\.md has no section "## \[0\.2\.0\]" with an entry\.\n {2}Why: .*notes.*\n {2}What to do: Add the heading "## \[0\.2\.0\] - \d{4}-\d{2}-\d{2}" directly under "## \[Unreleased\]"/);
  assert.equal(run.stdout, "");
});

test("check does not take another version's section, or a heading without entries, for the version's", (t) => {
  const near = ["## [0.2.01] - 2026-12-12\n\n- Not this one.\n", "## [0.2.0-rc1]\n\n- Nor this one.\n", "## [10.2.0]\n\n- Nor this.\n"];
  for (const log of [changelog([unreleased, ...near]), changelog([unreleased, "## [0.2.0] - 2026-12-12\n\n### Added\n\n", v010])]) {
    const run = release(repo(t, { log }), "check", "v0.2.0");
    assert.equal(run.status, 1, log);
    assert.match(run.stderr, /no section "## \[0\.2\.0\]" with an entry/);
  }
});

test("check refuses a commit whose changelog still has entries under Unreleased", (t) => {
  // A pull request merged after the release's own: the notes would leave it out.
  const run = release(repo(t, { log: changelog([pending, v020, v010]) }), "check", "v0.2.0");
  assert.equal(run.status, 1);
  assert.match(run.stderr, /^release\.sh: CHANGELOG\.md has entries under "## \[Unreleased\]" at this commit\.\n {2}Why: .*notes would leave them out\.\n {2}What to do: Move these entries under "## \[0\.2\.0\]" in another pull request\./m);
  assert.equal(run.stderr.match(/^release\.sh: /gm).length, 1);
});

test("check refuses package files that carry another version, naming each file", (t) => {
  const run = release(repo(t, { root: "0.1.0", web: "0.1.0" }), "check", "v0.2.0");
  assert.equal(run.status, 1);
  assert.match(run.stderr, /release\.sh: package\.json says version "0\.1\.0", not "0\.2\.0"\./);
  assert.match(run.stderr, /release\.sh: web\/package\.json says version "0\.1\.0", not "0\.2\.0"\./);
  assert.match(run.stderr, /npm version 0\.2\.0 --no-git-tag-version/);

  const onlyWeb = release(repo(t, { web: "0.1.9" }), "check", "v0.2.0");
  assert.equal(onlyWeb.status, 1);
  assert.match(onlyWeb.stderr, /web\/package\.json says version "0\.1\.9"/);
  assert.doesNotMatch(onlyWeb.stderr, /release\.sh: package\.json says/);
});

test("check refuses a commit that is not part of main", (t) => {
  const dir = repo(t);
  git(dir, "switch", "--quiet", "-c", "side");
  writeFileSync(join(dir, "extra.txt"), "not reviewed\n");
  git(dir, "add", ".");
  git(dir, "commit", "--quiet", "-m", "side work");
  const run = release(dir, "check", "v0.2.0");
  assert.equal(run.status, 1);
  assert.match(run.stderr, /The commit checked out \([0-9a-f]{7,}\) is not part of main\.\n {2}Why: A release is built only from a commit of main/);

  // An older commit of main is fine: main may have moved on since the tag.
  git(dir, "switch", "--quiet", "main");
  git(dir, "merge", "--quiet", "--ff-only", "side");
  git(dir, "switch", "--quiet", "--detach", "HEAD~1");
  assert.equal(release(dir, "check", "v0.2.0").status, 0);
});

test("check says so when the checkout has no main to compare with", (t) => {
  const dir = repo(t);
  const run = spawnSync("bash", [script, "check", "v0.2.0"], { encoding: "utf8", env: { ...process.env, SIFRUNO_RELEASE_REPO: dir, SIFRUNO_RELEASE_MAIN: "origin/main" } });
  assert.equal(run.status, 1);
  assert.match(run.stderr, /This checkout has no origin\/main to compare with\./);
});

test("check refuses a checkout with changed files", (t) => {
  const dir = repo(t);
  writeFileSync(join(dir, "package.json"), pkg("0.2.0").replace('"x"', '"y"'));
  const run = release(dir, "check", "v0.2.0");
  assert.equal(run.status, 1);
  assert.match(run.stderr, /The checkout has changed files that the commit does not hold\./);
});

test("check refuses a version that is not newer than every release tag, and compares numbers, not text", (t) => {
  const dir = repo(t);
  git(dir, "tag", "v0.2.0");
  git(dir, "tag", "v0.9.0");
  git(dir, "tag", "v0.9.0-rc1"); // not a release tag, so it does not count
  const older = release(dir, "check", "v0.2.0");
  assert.equal(older.status, 1);
  assert.match(older.stderr, /v0\.2\.0 is not newer than v0\.9\.0, which is already tagged\.\n {2}Why: .*\n {2}What to do: Use a version after 0\.9\.0\./);

  // v0.10.0 is after v0.9.0, though it sorts before it as text.
  const log = changelog([unreleased, "## [0.10.0] - 2027-01-05\n\n- Ten.\n", v020, v010]);
  const next = repo(t, { log, root: "0.10.0", web: "0.10.0" });
  git(next, "tag", "v0.9.0");
  git(next, "tag", "v0.10.0");
  assert.equal(release(next, "check", "v0.10.0").status, 0);
});

test("check lists every problem in one run", (t) => {
  const dir = repo(t, { log: changelog([pending]), root: "0.1.0", web: "0.1.0" });
  const run = release(dir, "check", "v0.2.0");
  assert.equal(run.status, 1);
  assert.equal(run.stderr.match(/^release\.sh: /gm).length, 4);
  assert.equal(run.stderr.match(/^ {2}Why: /gm).length, 4);
  assert.equal(run.stderr.match(/^ {2}What to do: /gm).length, 4);
});

test("notes are the version's section, then the commit, the SHA-256 and where to read on", (t) => {
  const dir = repo(t);
  const sums = join(dir, "..", `sums-${process.pid}-${Date.now()}.sha256`);
  t.after(() => rmSync(sums, { force: true }));
  writeFileSync(sums, `${sum}  sifruno-linux-amd64.tar.gz\n`);
  const run = release(dir, "notes", "v0.2.0", sums);
  assert.equal(run.status, 0, run.stderr);
  const commit = git(dir, "rev-parse", "HEAD");
  assert.equal(run.stdout, [
    "### Added",
    "",
    "- Email in a customer's menu.",
    "  It says what the server does.",
    "",
    "### Fixed",
    "",
    "- A move's last step no longer stays running.",
    "",
    "---",
    "",
    `- Built from commit \`${commit}\`.`,
    `- SHA-256 of \`sifruno-linux-amd64.tar.gz\`: \`${sum}\``,
    "- [Install or update Sifruno](https://github.com/CodeWithJuber/sifruno/blob/v0.2.0/docs/installation.md)",
    "- [What Sifruno is ready for today](https://github.com/CodeWithJuber/sifruno/blob/v0.2.0/README.md)",
    "",
  ].join("\n"));
  assert.doesNotMatch(run.stdout, /not released yet|first test release/);
});

test("notes that would pass GitHub's limit stop at a whole line and say where the rest is", (t) => {
  const entry = (n) => `- Entry ${n} ${"word ".repeat(40)}\n`;
  const long = "## [0.2.0] - 2026-12-12\n\n" + Array.from({ length: 700 }, (_, n) => entry(n)).join("");
  const dir = repo(t, { log: changelog([unreleased, long, v010]) });
  const sums = join(dir, "..", `sums-long-${process.pid}-${Date.now()}.sha256`);
  t.after(() => rmSync(sums, { force: true }));
  writeFileSync(sums, `${sum}  sifruno-linux-amd64.tar.gz\n`);
  const run = release(dir, "notes", "v0.2.0", sums);
  assert.equal(run.status, 0, run.stderr);
  assert.ok(run.stdout.length < 125000, `notes are ${run.stdout.length} characters`);
  assert.ok(run.stdout.length > 90000);
  assert.match(run.stdout, /\n- Entry \d+ (word )+\n\nThese notes stop here because GitHub limits their length\. The rest is in the \[changelog\]\(https:\/\/github\.com\/CodeWithJuber\/sifruno\/blob\/v0\.2\.0\/CHANGELOG\.md\)\.\n\n---\n/);
  assert.match(run.stdout, new RegExp(`SHA-256 of \`sifruno-linux-amd64.tar.gz\`: \`${sum}\``));
});

test("notes refuse a missing section, a file without a SHA-256 and a tag in another form", (t) => {
  const dir = repo(t, { log: changelog([unreleased, v010]) });
  const sums = join(dir, "..", `sums-bad-${process.pid}-${Date.now()}.sha256`);
  t.after(() => rmSync(sums, { force: true }));
  writeFileSync(sums, `${sum}  sifruno-linux-amd64.tar.gz\n`);
  const missing = release(dir, "notes", "v0.2.0", sums);
  assert.equal(missing.status, 1);
  assert.equal(missing.stdout, "");
  assert.match(missing.stderr, /CHANGELOG\.md has no section "## \[0\.2\.0\]"/);

  writeFileSync(sums, "not a checksum\n");
  for (const file of [sums, join(dir, "no-such-file")]) {
    const bad = release(dir, "notes", "v0.1.0", file);
    assert.equal(bad.status, 1);
    assert.equal(bad.stdout, "");
    assert.match(bad.stderr, /does not start with a SHA-256/);
  }
  assert.equal(release(dir, "notes", "0.1.0", sums).status, 1);
});

test("anything else prints the usage and exits 2", (t) => {
  const dir = repo(t);
  for (const args of [[], ["due", "v0.2.0"], ["check"], ["check", "v0.2.0", "extra"], ["notes", "v0.2.0"], ["publish", "v0.2.0"]]) {
    const run = release(dir, ...args);
    assert.equal(run.status, 2, args.join(" "));
    assert.match(run.stderr, /^usage: release\.sh due \| release\.sh check vX\.Y\.Z \| release\.sh notes vX\.Y\.Z TARBALL\.sha256\n$/);
  }
});

// The workflow and the script must agree on what a release tag is, and the
// publish job must stay the only one that can write.
test("the Release workflow runs for main and release tags only and gives one job a write token", () => {
  const workflow = readFileSync(new URL("../.github/workflows/release.yml", import.meta.url), "utf8");
  assert.match(workflow, /\non:\n {2}push:\n {4}branches:\n {6}- main\n {4}tags:\n {6}- 'v\[0-9\]\+\.\[0-9\]\+\.\[0-9\]\+'\n\npermissions:\n {2}contents: read\n/);
  assert.doesNotMatch(workflow, /pull_request|workflow_dispatch|schedule:/);
  assert.match(workflow, /\nconcurrency:\n {2}group: release\n(?: {2}#.*\n)* {2}cancel-in-progress: false\n {2}queue: max\n/);
  const code = workflow.replace(/^\s*#.*$/gm, "");
  assert.equal(code.match(/: write/g).length, 1);
  const publish = code.slice(code.indexOf("\n  publish:\n"));
  assert.match(publish, /\n {4}needs: \[due, checks, build\]\n/);
  assert.match(publish, /\n {4}environment: release\n/);
  // The publish job checks the tarball, the notes and the tag's commit against what the build job reported.
  for (const pinned of ["BUILT_SHA256", "NOTES_SHA256", "BUILT_COMMIT"]) {
    assert.match(publish, new RegExp(`\\n {6}${pinned}: \\$\\{\\{ needs\\.build\\.outputs\\.[a-z_0-9]+ \\}\\}\\n`), pinned);
    assert.match(publish, new RegExp(`"\\$${pinned}"`), pinned);
  }
  assert.doesNotMatch(publish, /GITHUB_ENV|find /);
  // A release is made only when one is due: the other jobs hang on that one.
  const job = (name) => code.slice(code.indexOf(`\n  ${name}:\n`)).split(/\n {2}(?=[a-z]+:\n)/)[1];
  assert.match(job("due"), /tag="\$\(bash scripts\/ci\/release\.sh due\)"/);
  for (const name of ["checks", "build"]) {
    assert.match(job(name), /\n {4}needs: due\n {4}if: needs\.due\.outputs\.tag != ''\n/, name);
  }
  assert.doesNotMatch(publish, /\n {4}if:/);
  // The tag is made on the commit that was built, and never moved.
  assert.match(publish, /--method POST "repos\/\$GH_REPO\/git\/refs" -f "ref=refs\/tags\/\$TAG" -f "sha=\$BUILT_COMMIT"/);
  assert.doesNotMatch(publish, /PATCH|DELETE|--force|force=/);
  assert.match(publish, /\n {4}permissions:\n\s* {6}actions: read\n {6}contents: write\n/);
  assert.doesNotMatch(publish, /uses:|checkout|npm |go build|bash scripts/);
  const before = code.slice(0, code.indexOf("\n  publish:\n"));
  assert.doesNotMatch(before, /: write/);
  assert.match(before, /bash scripts\/ci\/release\.sh check "\$TAG"/);
});

test("the changelog starts with Unreleased, where a release's heading goes", () => {
  const log = readFileSync(new URL("../CHANGELOG.md", import.meta.url), "utf8");
  const first = log.split("\n").find((line) => line.startsWith("## "));
  assert.equal(first, "## [Unreleased]");
});

test("the release is built with the Go and Node versions the source checks use", () => {
  const read = (name) => readFileSync(new URL(`../.github/workflows/${name}`, import.meta.url), "utf8");
  const pins = (text, key) => [...text.matchAll(new RegExp(`\\n\\s+${key}: '([^']+)'`, "g"))].map((m) => m[1]);
  const release = read("release.yml");
  const checks = read("source-checks.yml");
  for (const key of ["go-version", "node-version"]) {
    const built = pins(release, key);
    const checked = pins(checks, key);
    assert.equal(built.length, 1, `${key} in release.yml`);
    assert.ok(checked.length >= 1, `${key} in source-checks.yml`);
    assert.deepEqual([...new Set(checked)], built, `${key}: release.yml builds with ${built}, source-checks.yml tests ${checked}`);
  }
});

test("the release holds every program the installer installs", () => {
  const install = readFileSync(new URL("install/install.sh", import.meta.url), "utf8");
  const build = readFileSync(new URL("install/build-release.sh", import.meta.url), "utf8");
  const programs = install.match(/^readonly PROGRAMS=\(([^)]+)\)$/m)[1].split(" ");
  const built = build.match(/^programs=\((.+)\)$/m)[1].split(" ");
  assert.match(build, /^for program in "\$\{programs\[@\]\}"; do$/m);
  const copied = [...build.match(/^cp -- (.+) "\$root\/bin\/"$/m)[1].matchAll(/"\$HERE\/([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual([...built, ...copied].sort(), [...programs].sort());
  for (const name of built) assert.ok(existsSync(new URL(`../cmd/${name}/main.go`, import.meta.url)), name);
  // The programs that the broker looks for in the installed folder.
  for (const name of ["sifruno-files", "sifruno-mailcopy", "sifruno-update"]) assert.ok(programs.includes(name), name);
});
