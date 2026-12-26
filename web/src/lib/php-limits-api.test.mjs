// How far customers may change PHP settings: the checks the Settings form
// makes, the strict reading of the server's answer, what a save sends, and
// the problems in the panel's words; synthetic answers and fetch, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const settingsURL = moduleURL(read("./php-settings-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)));
const api = await import(moduleURL(read("./php-limits-api.ts").replaceAll('"./php-settings-api"', JSON.stringify(settingsURL))));
const { phpSettingRules } = await import(settingsURL);

const csrf = "c".repeat(43);
const some = { ...api.emptyLimits, memory_limit: "256M", upload_max_filesize: "64M", max_input_vars: "5000" };
const answer = (values = some, revision = 3) => ({ $schema: "http://127.0.0.1/PHPLimits.json", ...values, revision });
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": status === 200 ? "application/json" : "application/problem+json" } });
async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { return await operation(); } finally { globalThis.fetch = original; }
}

test("each limit is held to its setting's range, in words without one website's memory", () => {
  assert.deepEqual(api.limitProblems(api.emptyLimits), {});
  assert.deepEqual(api.limitProblems(api.suggestedLimits), {});
  assert.deepEqual(phpSettingRules.map(api.limitRange), ["32M to 65536M", "1M to 2G", "1M to 2G", "1 to 3600 seconds", "1 to 3600 seconds", "100 to 100000"]);
  for (const [name, value, why] of [
    ["memory_limit", "65537M", /^Memory per request must be from 32M to 65536M\.$/], ["memory_limit", "31M", /32M to 65536M/], ["memory_limit", "-1", /Write a size/],
    ["upload_max_filesize", "3G", /1M to 2G/], ["upload_max_filesize", "64", /Write a size/],
    ["max_execution_time", "0", /Write whole seconds/], ["max_input_time", "3601", /1 to 3600 seconds/], ["max_input_vars", "99", /100 to 100000/],
  ]) {
    const problems = api.limitProblems({ ...api.emptyLimits, [name]: value });
    assert.deepEqual(Object.keys(problems), [name], `${name} ${value}`);
    assert.match(problems[name], why);
    assert.doesNotMatch(problems[name], /this website/);
  }
  assert.match(api.limitProblems({ ...api.emptyLimits, upload_max_filesize: "64m", post_max_size: "32M" }).post_max_size, /at least the largest upload \(64M\)/);
});

test("the server's answer is read as it is, and anything else is refused", () => {
  assert.deepEqual(api.parsePhpLimits(answer()), { values: some, revision: 3 });
  assert.deepEqual(api.parsePhpLimits(answer(api.emptyLimits, 0)), { values: api.emptyLimits, revision: 0 });
  const { max_input_vars: _, ...short } = answer();
  for (const wrong of [undefined, null, [], {}, short, answer(some, -1), answer(some, "3"), answer({ ...some, memory_limit: 256 }), answer({ ...some, memory_limit: "lots" })]) assert.equal(api.parsePhpLimits(wrong), undefined);
});

test("a save sends the whole record and its revision, once the checks pass", async () => {
  const sent = [];
  const saved = await withFetch(async (url, init) => { sent.push([url, init.method, init.headers["X-CSRF-Token"], JSON.parse(init.body)]); return json(answer(some, 4)); },
    () => api.savePhpLimits({ ...some, memory_limit: " 256m " }, 3, csrf));
  assert.deepEqual(sent, [["/api/v1/websites/php-limits", "POST", csrf, { ...some, expected_revision: 3 }]]);
  assert.deepEqual(saved, { values: some, revision: 4 });
  // Nothing leaves the browser for a wrong value or without a session.
  await withFetch(async () => assert.fail("sent"), async () => {
    const wrong = await api.savePhpLimits({ ...some, max_input_vars: "1" }, 3, csrf).catch((e) => e);
    assert.deepEqual([wrong.status, wrong.field], [422, "max_input_vars"]);
    assert.equal((await api.savePhpLimits(some, 3, "").catch((e) => e)).status, 401);
  });
});

test("what went wrong, why and what to do next", async () => {
  const failed = (response) => withFetch(async () => response, () => api.savePhpLimits(some, 3, csrf).catch((e) => e));
  const field = await failed(json({ detail: "max_input_vars must be from 100 to 100000. Nothing was saved.", errors: [{ location: "body.max_input_vars", message: "no" }] }, 422));
  assert.deepEqual([field.field, field.message, field.stale], ["max_input_vars", "What customers may change was not saved.", false]);
  const stale = await failed(json({ detail: "x" }, 409));
  assert.ok(stale.stale && /Load what is saved now/.test(stale.next));
  const damaged = await failed(json({ detail: "The limits could not be read.", errors: [{ message: "/var/lib/x: damaged" }] }, 503));
  assert.equal(damaged.why, "The limits could not be read.");
  assert.match(damaged.technical, /HTTP 503; \/var\/lib\/x: damaged$/);
  assert.match((await failed(json({}))).why, /not in the form the panel expects/);
  const lost = await withFetch(async () => { throw new TypeError("x"); }, () => api.savePhpLimits(some, 3, csrf).catch((e) => e));
  assert.match(lost.message, /could not confirm/);
  assert.match((await withFetch(async () => { throw new TypeError("x"); }, () => api.getPhpLimits().catch((e) => e))).message, /could not be loaded/);
});

test("the line after a save says what customers can change now", () => {
  assert.equal(api.savedLimits(api.emptyLimits), "Saved. Only you can change PHP settings.");
  assert.equal(api.savedLimits(some), "Saved. Customers can change 3 of the six settings, up to these limits.");
  assert.equal(api.savedLimits(api.suggestedLimits), "Saved. Customers can change all six settings, up to these limits.");
});

test("both routes are an admin's own", () => {
  const table = JSON.parse(read("./customer-routes.json"));
  assert.deepEqual([table[api.readRoute], table[api.saveRoute]], ["adminOnly", "adminOnly"]);
});
