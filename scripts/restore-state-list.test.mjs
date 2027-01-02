// The docs' way to rebuild a server brings the panel's records back by name. The
// dev VM proof has the same list, so a record that only one of them names would
// be lost without a word (docs/installation.md, "Rebuild on a new server").
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const names = (path) => /^ *for name in (operator [^;]+); do$/m.exec(readFileSync(new URL(path, import.meta.url), "utf8"))?.[1].split(" ");

test("the docs and the proof bring back the same records", () => {
  const docs = names("../docs/installation.md");
  assert.ok(docs?.includes("reseller-requests"));
  assert.deepEqual(docs, names("./devvm/proofs/panel-screens.guest.sh"));
});
