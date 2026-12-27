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
const saved = (over = {}) => ({ on: true, kind: "other", address: "https://ai.example.test", model: "example-model", key_saved: true, service: "ai.example.test", local: false, revision: 3, automatic: [], ...over });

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

const siteId = "a".repeat(32);
const automatic = (over = {}) => ({
  ai_help_on: true, service: "api.example.test", local: false, ai_help_revision: 3, on: true, since: "2026-12-27T10:00:00Z", by: "amina",
  limits: [{ name: "memory_limit", now: "128M", ceiling: "256M", most: "512M" }, { name: "max_input_time", now: "", ceiling: "", most: "300" }],
  every_minutes: 5, asks_a_day: 3, asked_today: 1, ...over,
});

test("the agreement names the host, and says that nobody reads the lines and who can cause them", () => {
  const away = ai.agreement(automatic());
  const lead = away.lead("api.example.test"), all = [lead, ...away.points].join(" ");
  assert.match(lead, /^From now on, .*sends those new lines to api\.example\.test without anyone reading them first\./);
  assert.match(lead, /raise that limit, up to the ceiling you set, with nobody pressing a button/);
  for (const words of [/cleaned the same way/, /can miss something/, /A paid service charges for each one/, /AI spending in Settings does not count them/, /at most 3 requests a day/, /At most one limit is raised a day/, /A visitor who can make this website write to its error log/, /It ends when/]) assert.match(all, words);
  assert.match(ai.agreement(automatic({ local: true })).lead("127.0.0.1:11434"), /to 127\.0\.0\.1:11434, on this server, without anyone reading/);
  assert.equal(ai.turnedOnBy(automatic()), "admin amina");
  assert.equal(ai.turnedOnBy(automatic({ by: "" })), "a session with the server's access key");
});

test("what AI help may do by itself: the answer's shape", () => {
  assert.deepEqual(ai.parseAutomatic({ $schema: "x", ...automatic() }), automatic());
  const { since, by, ...off } = automatic({ on: false, stopped: { said: "It stopped because x.", at: "2026-12-27T10:00:00Z" }, last: { said: "A limit was raised.", at: "2026-12-27T10:00:00Z" } });
  assert.deepEqual(ai.parseAutomatic(off), { ...off, since: "", by: "" });
  for (const bad of [
    null, automatic({ on: "yes" }), automatic({ since: "soon" }), automatic({ stopped: "x" }), automatic({ last: { said: "x", at: "x" } }), automatic({ limits: [{ name: "disable_functions", now: "1", ceiling: "", most: "" }] }),
    automatic({ limits: [{ name: "memory_limit", now: "<b>", ceiling: "", most: "" }] }), automatic({ asked_today: -1 }),
  ]) assert.equal(ai.parseAutomatic(bad), undefined, JSON.stringify(bad));
  for (const bad of [{ automatic: undefined }, { automatic: [{ account_id: "../x", domain: "a" }] }]) assert.equal(ai.parseSettings(saved(bad)), undefined);
  assert.deepEqual(ai.parseSettings(saved({ automatic: [{ account_id: siteId, domain: "a.example" }] })).automatic, [{ account_id: siteId, domain: "a.example" }]);
});

test("turning it on sends the ceilings and the settings that were shown, off sends only that", async () => {
  const sent = [];
  await withFetch(async (url, init) => { sent.push([url, init.method, JSON.parse(init.body), init.headers["X-CSRF-Token"]]); return json(automatic()); }, async () => {
    await ai.turnOnAutomatic(siteId, { memory_limit: "256M" }, 3, csrf);
    await ai.turnOffAutomatic(siteId, csrf);
  });
  const url = `/api/v1/ai-help/websites/${siteId}/automatic`;
  assert.deepEqual(sent, [[url, "POST", { on: true, ai_help_revision: 3, memory_limit: "256M" }, csrf], [url, "POST", { on: false }, csrf]]);
  // Each refused ceiling by its name.
  await withFetch(async () => json({ detail: "Nothing was turned on.", errors: [{ location: "body.memory_limit", message: "At most 200M here." }, { location: "body.max_input_vars", message: "Not a number." }] }, 422), async () => {
    await assert.rejects(ai.turnOnAutomatic(siteId, {}, 3, csrf), (e) => e.status === 422 && e.message === "AI help was not allowed to raise limits by itself" && e.fields.memory_limit === "At most 200M here." && e.fields.max_input_vars === "Not a number.");
  });
});
