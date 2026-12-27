// A dev VM proof's check must not be able to pass on nothing.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const read = (name) => readFileSync(fileURLToPath(new URL(`devvm/proofs/${name}`, import.meta.url)), "utf8");
const guest = read("panelctl-websites.guest.sh");

test("the panelctl proof's absent check fails when it cannot look", () => {
  const absent = guest.match(/^absent\(\) .*$/m)?.[0];
  assert.ok(absent, "the absent function");
  const dir = mkdtempSync(join(tmpdir(), "sifruno-proof-"));
  const passes = (...files) => spawnSync("bash", ["-c", `${absent}\nabsent "$@"`, "bash", ...files]).status === 0;
  try {
    const [word, clean, leaked, empty, gone] = ["word", "clean", "leaked", "empty", "gone"].map((name) => join(dir, name));
    writeFileSync(word, "secret-word\n");
    writeFileSync(clean, "nothing here\n");
    writeFileSync(leaked, "a secret-word here\n");
    writeFileSync(empty, "");
    assert.equal(passes(word, clean), true);
    assert.equal(passes(word, leaked), false);
    assert.equal(passes(word, clean, gone), false);
    assert.equal(passes(empty, clean), false);
    assert.equal(passes(gone, clean), false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the terminal proof's search fails on a place that is empty, gone or holds the word", () => {
  const script = read("terminal.guest.sh");
  const [absent, holds] = ["absent", "holds"].map((name) => script.match(new RegExp(`^${name}\\(\\) .*$`, "m"))?.[0]);
  assert.ok(absent && holds, "the two functions");
  const dir = mkdtempSync(join(tmpdir(), "sifruno-proof-"));
  const passes = (words, ...places) => spawnSync("bash", ["-c", `${absent}\n${holds}\nholds "\${@:2}" && absent "$@"`, "bash", words, ...places]).status === 0;
  try {
    const [words, clean, leaked, empty, gone] = ["words", "clean", "leaked", "empty", "gone"].map((name) => join(dir, name));
    writeFileSync(words, "typed-word\ndHlwZWQtd29yZA==\n");
    for (const place of [clean, leaked, empty]) mkdirSync(join(place, "below"), { recursive: true });
    writeFileSync(join(clean, "below", "log"), "nothing here\n");
    writeFileSync(join(leaked, "below", "log"), Buffer.concat([Buffer.from([0, 255, 10]), Buffer.from('{"data":"dHlwZWQtd29yZA=="}')]));
    assert.equal(passes(words, clean), true);
    assert.equal(passes(words, leaked), false);
    assert.equal(passes(words, clean, leaked), false);
    assert.equal(passes(words, empty), false);
    assert.equal(passes(words, clean, gone), false);
    assert.equal(passes(gone, clean), false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the terminal proof's killed broker counts only when it left something", () => {
  const found = read("terminal.qa.mjs").match(/^const leftByKilled = (.*);$/m)?.[1];
  assert.ok(found, "the leftByKilled function");
  const left = new Function(`return ${found}`)();
  const says = (without) => `before: scopes 1 sleep 2\nwithout a broker: ${without}\nwith the next: scopes 0 sleep 0\n`;
  assert.equal(left(says("scopes 1 sleep 2")), true);
  assert.equal(left(says("scopes 1 sleep 1")), true);
  assert.equal(left(says("scopes 0 sleep 0")), false);
  assert.equal(left(says("scopes 1 sleep 0")), false);
  assert.equal(left("before: scopes 1 sleep 2\nwith the next: scopes 0 sleep 0\n"), false);
});

test("the terminal proof ends in the guest what a failed run left there", () => {
  const script = readFileSync(fileURLToPath(new URL("devvm/proof.sh", import.meta.url)), "utf8");
  const branch = script.match(/^ {2}customer-login \| .*\| terminal\)\n[\s\S]*?^ {4};;$/m)?.[0] ?? "";
  // The lines that set the way out, as the script has them, in their order.
  const lines = branch.split("\n").filter((line) => /^ *(finish=|script=|tunnel_\w+=""|trap |if \[ "\$proof" = terminal \]; then finish=)/.test(line) && !/git-deploy/.test(line));
  assert.ok(lines.some((line) => /^ *trap .* EXIT$/.test(line)), "the EXIT trap");
  const dir = mkdtempSync(join(tmpdir(), "sifruno-proof-"));
  // Ends as a failed command does, with a vm.sh that writes down its call.
  const asked = (proof) => {
    const calls = join(dir, `${proof}-calls`), stage = join(dir, `${proof}-stage`);
    mkdirSync(stage);
    writeFileSync(join(dir, "vm.sh"), `#!/bin/sh\necho "$*" >> "$CALLS"\n`, { mode: 0o755 });
    writeFileSync(calls, "");
    const run = spawnSync("bash", ["-c", `set -euo pipefail\n${lines.join("\n")}\nfalse`], { env: { ...process.env, HERE: dir, CALLS: calls, proof, stage }, encoding: "utf8" });
    assert.equal(run.status, 1, run.stderr);
    assert.equal(existsSync(stage), false, "the run's own folder is gone");
    return readFileSync(calls, "utf8");
  };
  try {
    assert.equal(asked("terminal"), "ssh /opt/sifruno-proof/terminal.guest.sh finish\n");
    assert.equal(asked("customer-login"), "");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("the automatic AI help proof's search fails on no words and on a place that is empty, gone or holds one", () => {
  const absent = read("aihelp-auto.guest.sh").match(/^absent\(\) .*$/m)?.[0];
  assert.ok(absent, "the absent function");
  const dir = mkdtempSync(join(tmpdir(), "sifruno-proof-"));
  const passes = (...args) => spawnSync("bash", ["-c", `${absent}\nabsent "$@"`, "bash", ...args]).status === 0;
  try {
    const [words, none, clean, leaked, empty, gone] = ["words", "none", "clean", "leaked", "empty", "gone"].map((name) => join(dir, name));
    writeFileSync(words, "planted-word\nother-word\n");
    writeFileSync(none, "");
    for (const place of [clean, leaked, empty]) mkdirSync(place);
    writeFileSync(join(clean, "log"), "nothing here\n");
    writeFileSync(join(leaked, "log"), "a planted-word here\n");
    assert.equal(passes(words, clean), true);
    assert.equal(passes(words, join(clean, "log")), true);
    assert.equal(passes(words, leaked), false);
    assert.equal(passes(words, clean, leaked), false);
    assert.equal(passes(words, empty), false);
    assert.equal(passes(words, clean, gone), false);
    assert.equal(passes(none, clean), false);
    assert.equal(passes(gone, clean), false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
