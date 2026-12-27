// A dev VM proof's check must not be able to pass on nothing.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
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
