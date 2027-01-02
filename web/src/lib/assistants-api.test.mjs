// AI assistants, the requests and the words (assistants-api.ts): synthetic
// answers and fetch, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const api = await import(moduleURL(read("./assistants-api.ts")));
const tokens = read("./tokens-api.ts");

const csrf = "c".repeat(43);
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { return await operation(); } finally { globalThis.fetch = original; }
}
const failed = (mock, run) => withFetch(mock, () => run().then(() => assert.fail("no error"), (error) => error));

test("both routes are an admin's own in the server's table", () => {
  const table = JSON.parse(read("./customer-routes.json"));
  for (const route of [api.readRoute, api.saveRoute]) assert.equal(table[route], "adminOnly", route);
});

test("each request goes to its route; the save has the CSRF value and the revision it replaces", async () => {
  const sent = [], answers = [json({ on: false, revision: 0, $schema: "x" }), json({ on: true, revision: 1 })];
  await withFetch(async (url, init) => { sent.push([init.method, url, init.headers["X-CSRF-Token"], init.body && JSON.parse(init.body), init.credentials, init.cache]); return answers.shift(); }, async () => {
    assert.deepEqual(await api.getSetting(), { on: false, revision: 0 });
    assert.deepEqual(await api.saveSetting(true, 0, csrf), { on: true, revision: 1 });
  });
  assert.deepEqual(sent, [["GET", "/api/v1/mcp", undefined, undefined, "same-origin", "no-store"], ["POST", "/api/v1/mcp", csrf, { on: true, expected_revision: 0 }, "same-origin", "no-store"]]);
});

test("an error says what happened, why and what to do next, with the rest under Technical details", async () => {
  const stale = await failed(async () => json({ detail: "Someone changed this setting." }, 409), () => api.saveSetting(true, 0, csrf));
  assert.deepEqual([stale.message, stale.why, stale.next, stale.stale], ["The AI assistants setting was not changed.", "Someone changed this setting.", "", true]);
  const file = await failed(async () => json({ detail: "The saved setting could not be read.", errors: [{ message: "/state/mcp/setting.json: bad" }] }, 503), () => api.getSetting());
  assert.equal(file.technical, "GET /api/v1/mcp returned HTTP 503; /state/mcp/setting.json: bad");
  assert.equal(file.stale, false);
  for (const [status, why] of [[401, /sign-in has ended/], [429, /Too many/], [403, /refused the request/], [500, /HTTP 500/]]) {
    const error = await failed(async () => new Response("", { status }), () => api.getSetting());
    assert.match(error.why, why);
    assert.ok(error.next);
  }
  const offline = await failed(async () => { throw new TypeError("fetch failed"); }, () => api.getSetting());
  assert.deepEqual([offline.status, offline.why], [0, "The panel could not reach its server."]);
  for (const odd of [null, [], {}, { on: "yes", revision: 1 }, { on: true, revision: -1 }, { on: true, revision: 1.5 }]) {
    assert.match((await failed(async () => json(odd), () => api.getSetting())).technical, /did not match/);
  }
});

test("what to give an assistant: this page's own address, and a place for the token", () => {
  const remote = api.connection("https://panel.example.test:8443");
  assert.equal(remote.address, "https://panel.example.test:8443/mcp");
  assert.equal(remote.localOnly, false);
  assert.deepEqual(JSON.parse(remote.example), { mcpServers: { sifruno: { type: "http", url: remote.address, headers: { Authorization: "Bearer PASTE_YOUR_API_TOKEN_HERE" } } } });
  assert.equal(api.connection("http://127.0.0.1:8080").localOnly, true);
});

test("each kind of access has the name the token list gives it, the least first", () => {
  assert.deepEqual(api.accessChoices.map((choice) => choice.scope), ["look", "websites", "admin"]);
  for (const { scope, label } of api.accessChoices) assert.ok(tokens.includes(`${scope}: "${label}"`), label);
});
