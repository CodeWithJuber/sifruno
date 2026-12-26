// SPDX-FileCopyrightText: 2026 Sifruno contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// A dev VM proof's check must not be able to pass on nothing.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const guest = readFileSync(fileURLToPath(new URL("devvm/proofs/panelctl-websites.guest.sh", import.meta.url)), "utf8");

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
