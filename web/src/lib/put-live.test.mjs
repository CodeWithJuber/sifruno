// Putting a test copy live: which website goes over which, what the dialog says
// is lost with each choice, the request and its refusals, the job's steps, and
// how the last one ended. Synthetic answers; no server or browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const words = await import(moduleURL(read("./put-live.ts")));
const api = await import(moduleURL(read("./site-backups-api.ts").replace('"./sites-api"', JSON.stringify(moduleURL(read("./sites-api.ts")))).replaceAll('"./format"', JSON.stringify(moduleURL(read("./format.ts"))))));
const auth = await import(moduleURL(read("./auth-api.ts")));
const routes = JSON.parse(read("./customer-routes.json"));

const id = (c) => c.repeat(32);
const snapshot = "ab12cd34".repeat(8);
const job = (change = {}) => ({ phase: "backup", started_at: "2026-12-30T10:00:00Z", copy_account_id: id("b"), copy_domain: "test.example.com", what: "both", ...change });
const last = (change = {}) => ({
  status: "succeeded", website: "live", started_at: "2026-12-30T10:00:00Z", finished_at: "2026-12-30T10:04:00Z", copy_account_id: id("b"), copy_domain: "test.example.com",
  what: "both", snapshot, version: "7.2", message: "test.example.com is live on example.com, and its home page answers.", ...change,
});
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const session = { authenticated: true, username: "admin", role: "admin", csrf_token: "c".repeat(43), expires_at: "2027-01-02T00:00:00Z" };

test("a copy goes over the website it was made from, and a live website has its copies", () => {
  const live = { account_id: id("a"), domain: "example.com", copies: [{ account_id: id("b"), domain: "test.example.com" }, { account_id: id("c"), domain: "test2.example.com" }] };
  const copy = { account_id: id("b"), domain: "test.example.com", copy_of: { account_id: id("a"), domain: "example.com" } };
  assert.deepEqual(words.liveWebsite(live), { account_id: id("a"), domain: "example.com" });
  assert.deepEqual(words.liveWebsite(copy), { account_id: id("a"), domain: "example.com" });
  assert.deepEqual(words.copiesToPutLive(live).map((c) => c.domain), ["test.example.com", "test2.example.com"]);
  assert.deepEqual(words.copiesToPutLive(copy), [{ account_id: id("b"), domain: "test.example.com" }]);
  assert.equal(words.cannotGoLive(live), "");
  assert.equal(words.cannotGoLive(copy), "");
});

test("a copy whose live website is gone, or is another's, offers nothing and says why", () => {
  const deleted = { account_id: id("b"), domain: "test.example.com", copy_of: { account_id: id("a"), domain: "example.com", deleted: true } };
  const hidden = { account_id: id("b"), domain: "test.example.com", copy_of: { account_id: id("a"), domain: "" } };
  for (const site of [deleted, hidden]) assert.deepEqual(words.copiesToPutLive(site), []);
  assert.match(words.cannotGoLive(deleted), /is deleted/);
  assert.match(words.cannotGoLive(hidden), /Only someone who also has the live website/);
});

test("each choice says what of the live website is lost, and since when", () => {
  const both = words.lostWith("both", "example.com", "23 Dec 2026"), files = words.lostWith("files", "example.com", "23 Dec 2026");
  assert.match(both.title, /example\.com since 23 Dec 2026 is lost/);
  for (const thing of ["Orders", "comments", "posts"]) { assert.match(both.lines.join(" "), new RegExp(`${thing}.*gone`, "s")); assert.match(files.lines.join(" "), new RegExp(`${thing}.*stay`, "s")); }
  assert.match(files.lines.join(" "), /do not go live/);
  assert.deepEqual(words.liveWhats.map((w) => w.label), ["Everything", "Files only"]);
  assert.match(words.whatHappens("example.com")[0], /backed up first\. If that fails, nothing is changed/);
});

test("the answer is read, and one that is not in the agreed form is not", () => {
  const whole = { configured: true, running: job({ snapshot }), last: last({ update_database: true, unread: true, rules: true, next: "n", detail: "d", put_back: true, put_back_what: "database", only_by_hand: true, no_way_back: true }) };
  assert.deepEqual(api.parsePutLive(whole), whole);
  assert.deepEqual(api.parsePutLive({ configured: false, running: null, last: null }), { configured: false, running: null, last: null });
  const looked = { configured: true, running: null, last: last({ status: "failed", next: "Open example.com and check it." }) };
  assert.deepEqual(api.parsePutLive(looked), looked, "a copy that is live and has something wrong with it");
  const hidden = api.parsePutLive({ configured: true, running: job({ copy_account_id: "", copy_domain: "" }), last: null });
  assert.equal(hidden.running.copy_domain, "");
  for (const bad of [null, {}, { configured: true, running: job({ phase: "x" }), last: null }, { configured: true, running: job({ what: "database" }), last: null }, { configured: true, running: null, last: last({ website: "open" }) }, { configured: true, running: null, last: last({ status: "succeeded", website: "restored" }) }, { configured: true, running: null, last: last({ snapshot: "x" }) }, { configured: true, running: null, last: last({ put_back: "yes" }) }, { configured: true, running: null, last: last({ no_way_back: 1 }) }, { configured: true, running: null, last: last({ put_back_what: "all" }) }, { configured: true, running: null, last: last({ message: "" }) }]) assert.equal(api.parsePutLive(bad), undefined, JSON.stringify(bad));
});

test("the request names both websites with the revisions the page has", async () => {
  const live = { account_id: id("a"), domain: "example.com", revision: 7 }, copy = { account_id: id("b"), domain: "test.example.com", revision: 3 };
  const original = globalThis.fetch, sent = [];
  globalThis.fetch = async (url, options) => { sent.push([url, options]); return url === "/api/v1/session" ? json(session) : json({ running: job({ phase: "checking" }) }, 202); };
  try {
    await assert.rejects(api.startPutLive(live, copy, "both", "test.example.com"), (e) => e.status === 422 && /Type example\.com exactly/.test(e.why));
    assert.equal(sent.length, 0, "nothing is sent for a wrong domain");
    const running = await api.startPutLive(live, copy, "files", "example.com");
    assert.equal(running.phase, "checking");
    const [url, options] = sent.at(-1);
    assert.equal(url, `/api/v1/websites/sites/${id("a")}/put-live`);
    assert.equal(options.headers["X-CSRF-Token"], session.csrf_token);
    assert.deepEqual(JSON.parse(options.body), { copy_account_id: id("b"), what: "files", confirm_domain: "example.com", expected_revision: 7, expected_copy_revision: 3 });
    globalThis.fetch = async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", detail: "Backup storage is not set up, so the copy was not put live. Set it up, then try again." }, 409);
    await assert.rejects(api.startPutLive(live, copy, "both", "example.com"), (e) => e.message === "The test copy was not put live." && /Set it up/.test(e.why) && e.next === "");
  } finally { globalThis.fetch = original; }
});

test("the steps follow the job, and putting the website back shows what stopped", () => {
  const states = (phase) => words.liveSteps(job({ phase }), "example.com").map((s) => `${s.id}:${s.state}`);
  assert.deepEqual(states("checking"), ["checking:now", "backup:later", "filling:later"]);
  assert.deepEqual(states("filling"), ["checking:done", "backup:done", "filling:now"]);
  assert.deepEqual(states("restoring"), ["checking:done", "backup:done", "filling:failed", "restoring:now"]);
  assert.match(words.visitorsNow("backup", "example.com"), /not changed yet/);
  assert.match(words.visitorsNow("filling", "example.com"), /once no other backup runs.*From then on.*being updated/);
  assert.match(words.visitorsNow("restoring", "example.com"), /may read that it is being updated/);
});

test("how it ended is shown for as long as its backup is surely kept, and a closed website always", () => {
  const at = (days) => Date.parse("2026-12-30T10:04:00Z") + days * 86400000;
  assert.equal(words.showsResult(null), false);
  assert.equal(words.showsResult(last(), at(6)), true);
  assert.equal(words.showsResult(last(), at(8)), false);
  const closed = last({ status: "failed", website: "closed" });
  assert.equal(words.showsResult(closed, at(90)), true);
  const other = { account_id: id("c"), domain: "test2.example.com", copy_of: { account_id: id("a"), domain: "example.com" } };
  assert.equal(words.concerns(last(), other), false, "another copy's result");
  assert.equal(words.concerns(closed, other), true, "the live website is closed, which holds every copy up");
  assert.equal(words.resultTitle(last(), "example.com"), "test.example.com was put live");
  assert.equal(words.resultTitle(closed, "example.com"), "example.com could not be put back");
  const half = last({ status: "failed", put_back: true });
  assert.equal(words.showsResult(half, at(90)), true, "a website that is not whole says so for as long as it is not");
  assert.equal(words.concerns(half, other), true);
  assert.equal(words.resultTitle(half, "example.com"), "example.com is open, and was not put back");
  const gone = last({ status: "failed", no_way_back: true });
  assert.equal(words.showsResult(gone, at(90)) && words.concerns(gone, other), true, "nor does one that nothing here puts back go away");
  assert.equal(words.resultTitle(gone, "example.com"), "example.com is open, and was not put back");
  assert.deepEqual([half, gone, { ...half, website: "closed" }, last()].map(words.canKeep), [true, true, false, false]);
  assert.equal(words.resultTitle(last({ status: "failed" }), "example.com"), "example.com is open, and needs a look");
  assert.equal(words.resultTitle(last({ status: "failed", website: "restored", copy_domain: "" }), "example.com"), "The test copy was not put live, and example.com was put back");
  assert.equal(words.afterNotes(last({ update_database: true, unread: true, rules: true }), "example.com").length, 3);
  assert.match(words.afterNotes(last({ unread: true }), "example.com")[0], /Some files of test\.example\.com could not be read, so example\.com does not have them/);
  assert.deepEqual(words.afterNotes(closed, "example.com"), []);
});

test("putting it back again says what is lost on a website that has opened, and names what the page saw", async () => {
  assert.equal(words.putBackText(last({ website: "closed" }), "example.com").lost, "");
  assert.match(words.putBackText(last(), "example.com").lost, /Orders.*since it opened again are lost/);
  assert.match(words.putBackText(last({ what: "files" }), "example.com").lost, /Orders, comments and posts stay/);
  const part = (put_back_what, website = "live") => words.putBackText(last({ put_back_what, website }), "example.com");
  assert.match(part("database").lines[0], /^Its database comes back.*Its files are its own already/);
  assert.match(part("database").lost, /^Orders.*Its files stay/);
  assert.doesNotMatch(part("database").lines.join() + part("database").lost, /uploads|backup made before/);
  assert.match(part("files").lost, /Orders, comments and posts stay/);
  assert.deepEqual([part("none").lost, part("none").lines.length, part("database", "closed").lost], ["", 1, ""]);
  const live = { account_id: id("a"), domain: "example.com", revision: 7 };
  const original = globalThis.fetch, sent = [];
  globalThis.fetch = async (url, options) => { sent.push([url, options]); return url === "/api/v1/session" ? json(session) : json({ running: JSON.parse(options.body).keep ? null : job({ phase: "restoring" }) }, 202); };
  try {
    await assert.rejects(api.startPutBack(live, "closed", "example.org"), (e) => e.status === 422 && e.message === "The website was not put back.");
    assert.equal(sent.length, 0, "nothing is sent for a wrong domain");
    assert.equal((await api.startPutBack(live, "closed", "example.com")).phase, "restoring");
    const [url, options] = sent.at(-1);
    assert.equal(url, `/api/v1/websites/sites/${id("a")}/put-live-undo`);
    assert.deepEqual(JSON.parse(options.body), { confirm_domain: "example.com", expected_revision: 7, expected_website: "closed" });
    await api.keepAsItIs(live, "example.com");
    assert.deepEqual(JSON.parse(sent.at(-1)[1].body), { confirm_domain: "example.com", expected_revision: 7, expected_website: "live", keep: true });
    globalThis.fetch = async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", detail: "This website opened or closed after the page loaded it. Reload the page." }, 409);
    await assert.rejects(api.startPutBack(live, "closed", "example.com"), (e) => /opened or closed/.test(e.why) && e.next === "");
    await assert.rejects(api.keepAsItIs(live, "example.com"), (e) => e.message === "Nothing was written down about the website." && /opened or closed/.test(e.why));
  } finally { globalThis.fetch = original; }
});

test("the Backups page marks the backup that leads back", () => {
  assert.equal(words.backupAnchor(snapshot), "before-copy-ab12cd34");
  assert.match(read("../SiteBackups.tsx"), /hash === backupAnchor\(snapshot\.id\)/);
  assert.match(read("../websites/PutLive.tsx"), /hash=\{last\.no_way_back \? undefined : backupAnchor\(back\)\}/);
});

test("a customer may ask for the three routes, and both kinds of job are read", () => {
  for (const route of [auth.putLiveRoute, auth.undoPutLiveRoute, auth.readPutLiveRoute]) assert.ok(JSON.stringify(routes).includes(route), route);
  assert.match(api.runningLine({ kind: "live", started_at: "2026-12-30T10:00:00Z", actor: "admin" }, "UTC"), /^A test copy is being put live\. Started by admin at /);
});
