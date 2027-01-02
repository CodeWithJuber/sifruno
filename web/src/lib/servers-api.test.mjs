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

test("a change that was asked for is shown until it is known to be done", () => {
  const changes = (...v) => api.parseReadings({ this: reading(), others: [other({ changes: v })], revision: 1 }).others[0].changes;
  const made = { id: "N1", kind: "create", domain: "new.example", state: "going" };
  const [making, asked] = changes({ ...made, job_id: id("f"), at: "x" }, { ...made, job_id: "../x" });
  assert.deepEqual(making, { ...made, job_id: id("f"), detail: "" });
  assert.deepEqual(asked, { ...made, detail: "" });
  // Only without a job is its answer waited for: a job is read when it is opened.
  assert.deepEqual([making, asked].map(api.waiting), [false, true]);
  assert.equal(api.waiting({ ...asked, state: "failed" }), false);
  assert.deepEqual(changes({ ...made, kind: "delete" }, { ...made, state: "done" }, null), []);
  assert.deepEqual(api.parseReadings({ this: reading(), others: [other()], revision: 1 }).others[0].changes, []);
  const lead = (kind, state) => api.changeLead({ ...asked, kind, state });
  assert.equal(lead("suspend", "going"), "Being suspended there:");
  assert.equal(lead("resume", "failed"), "Not resumed there:");
  assert.match(lead("create", "unknown"), /^Not known whether/);
  // The job is not followed here, so nothing says that it still goes on, and
  // its note can be dismissed like one that is over.
  assert.equal(lead("create", "going"), "Asked to make there:");
  const screen = readFileSync(new URL("../Servers.tsx", import.meta.url), "utf8");
  assert.match(screen, /\{!waiting\(change\) && <BusyButton [^>]*busyLabel="Dismissing…"/);
  // After every read that ended, a failed one too, the page asks again.
  assert.match(screen, /if \(!wait \|\| loading\) return;[\s\S]{0,200}\}, \[wait, loading, retry\]\);/);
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
    answer = json(503, { error: "outcome_unknown", detail: "It is not known whether shop.example was suspended. That server got the request. It said: “The Panel helper is busy.” It was not sent again. Look at the website there before you try again.", errors: [{ message: "other server: no answer" }] });
    await assert.rejects(suspend(), (e) => e.unknown && e.message === "It is not known whether the website was suspended" && /no answer/.test(e.technical)
      // What that server said is in the visible text, and nothing says that no answer came.
      && e.why === "That server got the request. It said: “The Panel helper is busy.” It was not sent again." && e.next === "Look at the website there before you try again.");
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

test("after a lost answer, Close tells only what a look from after it found", () => {
  const now = (state) => ({ id: id("a"), domain: "shop.example", state, revision: 4, reason: "", warning: "" });
  // No look, or a look that failed: nothing is claimed, and not as a success.
  assert.deepEqual(api.lostSaid("shop.example", "web2", "suspended"), { tone: "unsure", done: "It is not known whether shop.example was suspended on web2.", more: undefined });
  assert.deepEqual(api.lostSaid("shop.example", "web2", "active", now("active")), { done: "shop.example is active on web2 now." });
  const still = api.lostSaid("shop.example", "web2", "suspended", now("active"));
  assert.equal(still.tone, "unsure");
  assert.match(still.more, /is active now. The change may still finish/);
  // The form takes the state from before the change away when it looks again,
  // and does not wait for that look before it says what is not known.
  const screen = readFileSync(new URL("../ServersManage.tsx", import.meta.url), "utf8");
  assert.match(screen, /const look = async \(\) => \{\s+const mine = \+\+round\.current;\s+setNow\(undefined\)/);
  assert.match(screen, /error\.unknown\) \{ setAsked\(wanted\); void there\.look\(\); \}/);
});

test("a job that failed is not told as a success", () => {
  const job = (state) => ({ id: id("f"), domain: "new.example", state, steps: [], https: false });
  assert.deepEqual(api.jobSaid(job("succeeded"), "web2"), { done: "new.example was made on web2." });
  assert.equal(api.jobSaid(job("failed"), "web2").tone, "failed");
});

test("the website's password leaves the page with a lost answer, and the rest stays", () => {
  const typed = { domain: "new.example", title: "New", admin_user: "a", admin_email: "a@example.com", admin_password: "a long example", php_version: "8.3" };
  assert.deepEqual(api.withoutPassword(typed), { ...typed, admin_password: "" });
  const screen = readFileSync(new URL("../ServersManage.tsx", import.meta.url), "utf8");
  assert.match(screen, /error\.unknown\) \{ setLost\(true\); setValues\(withoutPassword\);/);
  // Typing takes the last refusal away with its field's.
  assert.match(screen, /const set = \(key: keyof NewWebsite, value: string\) => \{ change\.reset\(\);/);
});

test("only a read that may work later is asked again, and less and less often", async () => {
  assert.deepEqual([0, 1, 2, 3, 4, 5, 9].map(api.retryPause), [5000, 10000, 20000, 40000, 80000, 120000, 120000]);
  const original = globalThis.fetch;
  const ask = async (status, body) => {
    globalThis.fetch = async () => { if (!status) throw new TypeError("network"); return new Response(body, { status }); };
    try { await api.readJob(id("b"), id("f")); } catch (e) { return e.later; }
    return undefined;
  };
  try {
    const problem = (error) => JSON.stringify({ error, detail: "x" });
    assert.equal(await ask(0), true, "this panel does not answer");
    assert.equal(await ask(502, "<html>"), true, "nor what is in front of it");
    assert.equal(await ask(503, problem("server_later")), true, "slow, off or busy");
    for (const [status, body] of [[503, problem("server_problem")], [401, problem("sign_in")], [404, problem("server_refused")], [409, problem("")], [200, "{}"]]) assert.equal(await ask(status, body), false, `${status} ${body}`);
  } finally { globalThis.fetch = original; }
  assert.match(readFileSync(new URL("../ServersManage.tsx", import.meta.url), "utf8"), /if \(later\) timer = window\.setTimeout\(\(\) => void poll\(\), retryPause\(tries\+\+\)\);/);
});

test("Dismiss sends nothing but the note's name, and a damaged file says what waits", async () => {
  const calls = [];
  const original = globalThis.fetch;
  globalThis.fetch = async (url, init) => { calls.push([url, init.method, init.body, init.headers["X-CSRF-Token"]]); return new Response(null, { status: 204 }); };
  try { assert.equal(await api.dismissChange(id("b"), "N/1", "csrf"), true); } finally { globalThis.fetch = original; }
  // A note that is gone already is no failure: the list is read again.
  const answers = async (status) => {
    globalThis.fetch = async () => new Response(JSON.stringify({ detail: "x" }), { status });
    try { return await api.dismissChange(id("b"), "N1", "csrf"); } finally { globalThis.fetch = original; }
  };
  assert.equal(await answers(404), true);
  await assert.rejects(answers(409), (e) => e.status === 409);
  // The focus goes to the server's name before the note goes away.
  assert.match(readFileSync(new URL("../Servers.tsx", import.meta.url), "utf8"), /contains\(document\.activeElement\)\) onLeave\(\);\s+await onDismissed\(\);[\s\S]*<h2 ref=\{heading\} tabIndex=\{-1\}[\s\S]*onLeave=\{\(\) => heading\.current\?\.focus\(\)\}/);
  assert.deepEqual(calls, [[`/api/v1/servers/${id("b")}/changes/N%2F1/dismiss`, "POST", "{}", "csrf"]]);
  assert.match(readFileSync(new URL("../Servers.tsx", import.meta.url), "utf8"), /testId="servers-manage-unread"[^>]*Removing a server and changing the address of one wait too\./);
});

test("a second look says what the website is, and that it may still change", () => {
  const now = (state) => ({ id: id("a"), domain: "shop.example", state, revision: 4, reason: "", warning: "" });
  assert.deepEqual(api.foundState(now("suspended"), "suspended"), { done: true, text: "That server says: shop.example is suspended now." });
  assert.equal(api.foundState(now("active"), "suspended").done, false);
  assert.match(api.foundState(now("active"), "suspended").text, /may still finish there/);
  assert.match(api.foundState(now("recovery_required"), "suspended").text, /in need of a repair/);
});

test("the Look only token says all that it reads", () => {
  assert.match(readFileSync(new URL("../ApiTokens.tsx", import.meta.url), "utf8"), /reads server name, version, disk, memory, which services it runs \(websites, email, DNS\) and website domains\. Changes nothing\./);
});
