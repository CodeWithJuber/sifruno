// AI help: the form's checks, the bodies sent, the answers' shape and what a
// refusal says, with synthetic values and fetch answers; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./aihelp-api.ts", import.meta.url), "utf8");
const ai = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const csrf = "c".repeat(43);
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const saved = (over = {}) => ({ on: true, kind: "other", address: "https://ai.example.test", model: "example-model", key_saved: true, service: "ai.example.test", local: false, revision: 3, ...over });

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("the saved key stays only with its own service and address", () => {
  const values = ai.valuesOf(saved());
  assert.equal(values.key, "");
  assert.equal(ai.sameService({ ...values, address: "https://AI.example.test/v1/" }, saved()), true);
  assert.equal(ai.sameService({ ...values, address: "https://other.example.test" }, saved()), false);
  assert.equal(ai.sameService({ ...values, kind: "claude" }, saved()), false);
  assert.ok(ai.problems({ ...values, kind: "claude" }, saved(), true).key);
  assert.deepEqual(ai.problems(ai.valuesOf(saved({ kind: "claude", address: "" })), saved({ kind: "claude", address: "" }), true), {});
});

test("a new setup needs a service and, to save, a model; another service needs no key", () => {
  const off = saved({ on: false, kind: "", address: "", model: "", key_saved: false });
  assert.deepEqual(Object.keys(ai.problems(ai.valuesOf(off), off, true)), ["kind", "model"]);
  assert.deepEqual(ai.problems({ kind: "other", address: "http://127.0.0.1:11434", key: "", model: "" }, off, false), {});
});

test("the key is sent only when typed, and the address only for another service", () => {
  const claude = saved({ kind: "claude", address: "", revision: 2 });
  assert.deepEqual(ai.saveBody({ kind: "claude", address: "left over", key: "", model: "example-model" }, claude), { kind: "claude", model: "example-model", expected_revision: 2 });
  assert.deepEqual(ai.connectionBody({ kind: "other", address: " http://127.0.0.1:11434 ", key: "not-a-real-key", model: "" }, claude), { kind: "other", address: "http://127.0.0.1:11434", key: "not-a-real-key" });
});

test("a service that needs no key can take the place of one with a key", () => {
  const claude = saved({ kind: "claude", address: "", key_saved: true });
  assert.deepEqual(ai.connectionBody({ kind: "other", address: "http://127.0.0.1:11434", key: "", model: "" }, claude), { kind: "other", address: "http://127.0.0.1:11434", key: "" });
  const same = saved({ key_saved: true });
  assert.equal("key" in ai.connectionBody(ai.valuesOf(same), same), false);
});

test("the sentence says whether the text leaves the server", () => {
  assert.match(ai.destinationLine({ local: false }), /leaves your server/);
  assert.match(ai.destinationLine({ local: true }), /stays on this server/);
});

test("send names the preview only, and shows the server's words", async () => {
  await withFetch(async (url, options) => {
    assert.equal(url, "/api/v1/ai-help/websites/site%2F1/send");
    assert.deepEqual(JSON.parse(options.body), { id: "p1" });
    assert.equal(options.headers["X-CSRF-Token"], csrf);
    return json({ answer: "It is the database.", cut: false, suggestions: [], $schema: "x" });
  }, async () => assert.deepEqual(await ai.send("site/1", "p1", csrf), { answer: "It is the database.", cut: false, suggestions: [] }));
  await withFetch(async () => json({ detail: "The service refused the key.", errors: [{ message: "status 401" }] }, 502), async () => {
    await assert.rejects(ai.send("a", "p1", csrf), (e) => e.why === "The service refused the key." && e.message === "The errors were not explained" && e.technical.includes("status 401") && e.next === "");
  });
  await withFetch(async () => json({ nothing: true }), async () => {
    await assert.rejects(ai.getSettings(), (e) => e.status === 0 && /expects/.test(e.why));
  });
});

test("a suggestion is taken only in the listed form, and names what its set does", () => {
  const limit = { setting: "memory_limit", from: "128M", to: "256M", revision: 4, settings: [{ name: "memory_limit", value: "256M" }] };
  const version = { setting: "php_version", from: "8.3", to: "8.4", revision: 4 };
  const answer = (...suggestions) => ({ answer: "Why.", cut: false, suggestions });
  assert.deepEqual(ai.parseAnswer(answer(limit, version)), answer(limit, version));
  assert.equal(ai.suggestionTitle(limit), "Suggested change: memory_limit from 128M to 256M");
  assert.equal(ai.suggestionTitle(version), "Suggested change: PHP version from 8.3 to 8.4");
  for (const wrong of [
    { ...limit, setting: "disable_functions" }, { ...limit, to: "<b>1G</b>" }, { ...limit, from: "128M\u202e" }, { ...limit, revision: 0 },
    { ...limit, settings: [{ name: "display_errors", value: "1" }] }, { ...limit, settings: [{ name: "memory_limit", value: "512M" }] },
    { ...limit, settings: undefined }, { ...version, to: "/usr/bin/php" },
  ]) assert.equal(ai.parseAnswer(answer(wrong)), undefined, JSON.stringify(wrong));
  assert.equal(ai.parseAnswer(answer(version, version, version, version)), undefined);
  assert.equal(ai.parseAnswer({ answer: "Why.", cut: false }), undefined);
});
