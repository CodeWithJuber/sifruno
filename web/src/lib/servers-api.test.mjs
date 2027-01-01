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

test("what a server runs, in words, and an older server that does not say", () => {
  const words = (offers) => api.offerWords(api.parseReadings({ this: reading({ offers }), others: [], revision: 1 }).this);
  assert.deepEqual(words({ websites: "on", email: "stopped", dns: "off" }), { on: ["Websites"], stopped: ["Email"], unknown: "" });
  assert.deepEqual(words({ websites: "on", email: "unknown", dns: "a new word" }), { on: ["Websites"], stopped: [], unknown: "Not known now: Email, DNS" });
  assert.match(words(undefined).unknown, /^Not known: its Sifruno is older/);
  assert.deepEqual(words(undefined).on, []);
  // A field of a newer server changes nothing.
  assert.equal(api.parseReadings({ this: reading({ roles: ["x"] }), others: [], revision: 1 }).this.name, "web1");
});

test("only a website of a server with the second token can be changed from here", () => {
  const sites = [site("apple.example"), { ...site("berry.example", [], "d"), state: "suspended" }, { ...site("cherry.example", [], "e"), state: "recovery_required" }];
  const rows = (manage) => api.websiteRows(api.parseReadings({ this: reading(), others: [other({ manage, reading: reading({ name: "web2", websites: sites }) })], revision: 1 }));
  assert.ok(rows(undefined).every((r) => !r.manage), "a server that does not say is only looked at");
  assert.deepEqual(rows(true).map((r) => [r.domain, Boolean(r.manage)]), [["apple.example", true], ["berry.example", true], ["cherry.example", false], ["zebra.example", false]]);
  assert.deepEqual(rows(true)[0].manage, { server: id("b"), serverName: "web2", address: "https://web2.example:8443", id: id("a"), domain: "apple.example" });
});

test("a website that was asked for is followed by its job, or looked for", () => {
  const creating = (v) => api.parseReadings({ this: reading(), others: [other({ creating: v })], revision: 1 }).others[0].creating;
  assert.deepEqual(creating({ domain: "new.example", job_id: id("f"), at: "x" }), { domain: "new.example", job_id: id("f") });
  assert.deepEqual(creating({ domain: "new.example", job_id: "../x" }), { domain: "new.example" });
  assert.equal(creating(undefined), undefined);
  assert.equal(api.parseReadings({ this: reading(), others: [], revision: 1, manage_problem: "/x/manage.json" }).manage_problem, "/x/manage.json");
  const job = api.parseJob({ id: id("f"), domain: "new.example", state: "running", steps: [{ title: "Files", state: "done", message: "" }, { title: "Later", state: "odd" }], https: false });
  assert.deepEqual(job.steps, [{ title: "Files", state: "done", message: "" }, { title: "Later", state: "pending", message: "" }]);
  assert.equal(api.siteAddress({ ...job, https: true }), "https://new.example/");
  assert.equal(api.parseJob({ id: id("f"), domain: "new.example", state: "odd", steps: [] }), undefined);
});

test("a change is sent once, and a lost answer is never told as done or as failed", async () => {
  const calls = [];
  const original = globalThis.fetch;
  let answer;
  globalThis.fetch = async (url, init) => { calls.push([url, init.method, init.body && JSON.parse(init.body)]); return answer(); };
  const json = (status, body) => () => new Response(JSON.stringify(body), { status });
  const website = { id: id("a"), domain: "shop.example", state: "active", revision: 3, reason: "", warning: "" };
  const suspend = () => api.setWebsiteState(id("b"), website, "suspended", "Unpaid", "csrf");
  const create = () => api.createWebsite(id("b"), { domain: "new.example", title: "New", admin_user: "a", admin_email: "a@example.com", admin_password: "p", php_version: "8.3" }, "csrf");
  try {
    answer = json(503, { error: "outcome_unknown", detail: "It is not known whether shop.example was suspended.", errors: [{ message: "other server: no answer" }] });
    await assert.rejects(suspend(), (e) => e.unknown && e.message === "It is not known whether the website was suspended" && /no answer/.test(e.technical));
    answer = json(503, { error: "server_problem", detail: "That server did not answer, so nothing was changed there." });
    await assert.rejects(suspend(), (e) => !e.unknown && e.message === "The website was not suspended");
    answer = json(409, { error: "server_refused", detail: "That server refused it." });
    await assert.rejects(suspend(), (e) => !e.unknown && e.status === 409);
    // This panel's own answer is lost: as little is known.
    answer = () => { throw new TypeError("network"); };
    await assert.rejects(suspend(), (e) => e.unknown && e.status === 0);
    await assert.rejects(create(), (e) => e.unknown && e.message === "It is not known whether the website is being made");
    answer = () => new Response("<html>", { status: 504 });
    await assert.rejects(create(), (e) => e.unknown);
    answer = json(422, { error: "server_refused", detail: "It has this domain.", errors: [{ location: "body.domain", message: "x" }] });
    await assert.rejects(create(), (e) => !e.unknown && e.field === "domain");
    // A read that fails is only a read.
    answer = () => { throw new TypeError("network"); };
    await assert.rejects(api.readWebsite(id("b"), id("a")), (e) => !e.unknown);
  } finally { globalThis.fetch = original; }
  assert.equal(calls.length, 8, "one request for each press");
  assert.deepEqual(calls[0], [`/api/v1/servers/${id("b")}/websites/${id("a")}/state`, "POST", { state: "suspended", domain: "shop.example", expected_revision: 3, reason: "Unpaid" }]);
});

test("a second look says what the website is, and that it may still change", () => {
  const now = (state) => ({ id: id("a"), domain: "shop.example", state, revision: 4, reason: "", warning: "" });
  assert.deepEqual(api.foundState(now("suspended"), "suspended"), { done: true, text: "That server says: shop.example is suspended now." });
  assert.equal(api.foundState(now("active"), "suspended").done, false);
  assert.match(api.foundState(now("active"), "suspended").text, /may still finish there/);
  assert.match(api.foundState(now("recovery_required"), "suspended").text, /in need of a repair/);
});
