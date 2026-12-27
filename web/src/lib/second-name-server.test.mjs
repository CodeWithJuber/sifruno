import assert from "node:assert/strict";
import test from "node:test";
import { secondWords, validSecondNameServer } from "./second-name-server.ts";

const status = { address: "198.51.100.20", state: "in_step", zones: 2, behind: [], listed: true, checked_at: "2026-12-27T10:00:00Z" };

test("a server without a second name server, and a reading, are both taken", () => {
  assert.ok(validSecondNameServer({ enabled: false }));
  assert.ok(validSecondNameServer({ enabled: true, status }));
  for (const bad of [null, {}, { enabled: true }, { enabled: true, status: { ...status, state: "fine" } }, { enabled: true, status: { ...status, behind: null } }]) {
    assert.ok(!validSecondNameServer(bad), JSON.stringify(bad));
  }
});

test("the line says one of: in step, behind on N websites, does not answer", () => {
  assert.equal(secondWords(status).label, "In step on 2 websites' DNS zones");
  assert.equal(secondWords({ ...status, state: "behind", behind: ["a.test"] }).label, "Behind on 1 website");
  assert.equal(secondWords({ ...status, state: "behind", behind: ["a.test", "b.test"] }).label, "Behind on 2 websites");
  assert.equal(secondWords({ ...status, state: "behind", listed: false }).label, "Has not received the list of zones");
  assert.equal(secondWords({ ...status, state: "no_answer" }).label, "Does not answer");
  assert.equal(secondWords({ ...status, state: "no_answer" }).tone, "danger");
});
