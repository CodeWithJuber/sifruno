// Servers page client checks with synthetic answers; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = stripTypeScriptTypes(readFileSync(new URL("./servers-api.ts", import.meta.url), "utf8"), { mode: "transform" });
const api = await import(`data:text/javascript;base64,${Buffer.from(source).toString("base64")}`);

const id = (c) => c.repeat(32);
const site = (domain, attention = [], c = "a") => ({ id: id(c), domain, state: "active", attention });
const reading = (over = {}) => ({ name: "web1", version: "v0.6.0", update: "none", websites_known: true, website_count: 1, websites: [site("zebra.example")], ...over });
const other = (over = {}) => ({ id: id("b"), name: "", address: "https://web2.example:8443", asked_at: "2026-12-27T10:00:00Z", reading: reading({ name: "web2", websites: [site("apple.example", ["disk"])] }), ...over });
const off = other({ id: id("c"), name: "Old box", address: "https://web3.example", reading: undefined, problem: { what: "This server could not be reached", why: "w", next: "n", technical: "t" } });

test("one list of all the servers' websites, each leading to its own server", () => {
  const all = api.parseReadings({ this: reading(), others: [other(), off], revision: 2 });
  const rows = api.websiteRows(all);
  assert.deepEqual(rows.map((r) => [r.domain, r.server, r.href, r.local]), [
    ["apple.example", "web2", `https://web2.example:8443/websites/sites/${id("a")}`, false],
    ["zebra.example", "web1", `/websites/sites/${id("a")}`, true],
  ]);
  assert.deepEqual(api.searchRows(rows, " HTTPS://Apple.Example/x ").map((r) => r.domain), ["apple.example"]);
  assert.equal(api.searchRows(rows, "nothing").length, 0);
  assert.equal(api.searchRows(rows, "").length, 2);
  assert.deepEqual(api.missingFrom(all), ["Old box"]);
  assert.equal(api.needingAttention(all.others[0].reading), 1);
});

test("a server whose list is short or unknown is named", () => {
  const all = api.parseReadings({ this: reading({ websites_known: false, websites: [], website_count: 0 }), others: [other({ reading: reading({ website_count: 3 }) })], revision: 1 });
  assert.deepEqual(api.missingFrom(all), ["web1", "web1"]);
});

test("names and percent", () => {
  assert.equal(api.serverName(off), "Old box");
  assert.equal(api.serverName({ ...off, name: "" }), "web3.example");
  assert.equal(api.thisName(reading({ name: "" })), "This server");
  assert.equal(api.percent({ used_bytes: 1, total_bytes: 3 }), 33);
  assert.equal(api.reasonLabel("backup"), "Backup is old or missing");
  assert.equal(api.reasonLabel("something_new"), "Needs a look");
});

test("an address that is not plain https is never linked to", () => {
  for (const address of ["http://a.example", "javascript:alert(1)", "https://user@a.example", "https://a.example/path", "https://a.example?x"]) {
    assert.equal(api.parseList({ servers: [{ id: id("a"), name: "", address }], revision: 1, max: 20 }), undefined, address);
    assert.equal(api.parseReadings({ this: reading(), others: [other({ address })], revision: 1 }), undefined, address);
  }
  assert.equal(api.parseReadings({ this: reading(), others: [other({ reading: reading({ websites: [{ id: "../x", domain: "a", state: "active", attention: [] }] }) })], revision: 1 }), undefined);
});

test("what is missing before a save, and the token only when pasted", () => {
  const saved = { id: id("a"), name: "", address: "https://a.example" };
  assert.deepEqual(Object.keys(api.problems({ name: "", address: "", token: "" })), ["address", "token"]);
  assert.deepEqual(api.problems({ name: "", address: "https://A.example:443/", token: "" }, saved), {});
  assert.deepEqual(Object.keys(api.problems({ name: "", address: "https://b.example", token: "" }, saved)), ["token"]);
  assert.deepEqual(api.saveBody({ name: " Desk ", address: " https://a.example ", token: "  " }, 4), { name: "Desk", address: "https://a.example", expected_revision: 4 });
});

test("requests", async () => {
  const calls = [];
  const original = globalThis.fetch;
  globalThis.fetch = async (url, init) => {
    calls.push([url, init.method, init.body]);
    return new Response(JSON.stringify({ detail: "The token is needed again. Nothing was saved.", errors: [{ location: "body.token", message: "servers: token failed the check" }] }), { status: 422 });
  };
  try {
    await assert.rejects(api.changeServer(id("a"), { name: "", address: "https://a.example", token: "" }, 1, "csrf"), (e) => e.status === 422 && e.field === "token" && e.why.startsWith("The token is needed again"));
    await assert.rejects(api.removeServer(id("a"), 1, ""), (e) => e.status === 401);
  } finally { globalThis.fetch = original; }
  assert.deepEqual(calls, [[`/api/v1/servers/${id("a")}`, "POST", JSON.stringify({ name: "", address: "https://a.example", expected_revision: 1 })]]);
});
