// Plans checks with synthetic plans and fetch responses; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const source = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const linked = (name, urls) => moduleURL(Object.entries(urls).reduce((text, [path, url]) => text.replaceAll(`"${path}"`, JSON.stringify(url)), source(name)));
const sitesURL = linked("./sites-api.ts", {});
const websitesURL = linked("./websites-api.ts", { "./sites-api": sitesURL });
const limitsURL = linked("./site-limits.ts", { "./sites-api": sitesURL, "./websites-api": websitesURL });
const api = await import(linked("./plans-api.ts", { "./plan-counts": linked("./plan-counts.ts", {}), "./site-limits": limitsURL, "./websites-api": websitesURL }));
const websites = await import(websitesURL);

const id = "0123456789abcdef0123456789abcdef";
const limits = { disk_mib: 5120, processes: 100, memory_mib: 1024, cpu_percent: 100, io_mib_per_second: 50, iops: 2000 };
const counts = { max_mailboxes: 5, max_databases: 0, max_domains: 1, traffic_gib: 50 };
const website = (standing) => ({ account_id: id, domain: "one.example", state: "active", revision: 3, standing, limits });
const list = (change = {}) => ({ revision: 2, websites_known: true, plans: [{ id, name: "Starter", limits, tools_off: ["git"], ...counts, websites: [website("earlier")], other_accounts: [] }], ...change });
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("a plan reads in plain words", () => {
  assert.equal(api.planSummary(limits), "5 GB of disk. Up to 100 processes, 1 GB of memory and 1 CPU at one time. Disk speed: up to 50 MB and 2000 operations a second, for reading and for writing each.");
});

test("a plan says what it leaves out, in the panel's own words for each tool", () => {
  assert.equal(api.leftOutSentence(undefined), "");
  assert.equal(api.leftOutSentence([]), "");
  assert.equal(api.leftOutSentence(["cron", "git"]), "Not included: Deploy from Git, Cron jobs.");
  assert.equal(api.leftOutSentence(["later", "dns"]), "Not included: DNS records, later.");
  assert.equal(api.planWords({ limits, tools_off: ["email"] }), `${api.planSummary(limits)} Not included: Email.`);
  assert.equal(api.planWords({ limits, tools_off: [] }), api.planSummary(limits));
  // A number of something the plan leaves out says nothing.
  assert.equal(api.planWords({ limits, tools_off: ["email"], ...counts }), `${api.planSummary(limits)} 50 GB of traffic a month. Up to 1 extra domain on a website. Not included: Email.`);
});

test("the form lists every tool the server can leave out, in its order", () => {
  const go = source("../../../internal/plans/plans.go");
  const named = new Map([...go.matchAll(/^\t(Tool[A-Za-z]+)\s*= "([a-z_]+)"/gm)].map((m) => [m[1], m[2]]));
  const order = /var Tools = \[\]string\{([^}]+)\}/.exec(go)[1].split(",").map((name) => name.trim()).filter(Boolean).map((name) => named.get(name));
  assert.equal(order.length, named.size);
  assert.deepEqual(api.planTools.map((tool) => tool.id), order);
});

test("websites with old limits are offered; those changed by hand are only named", () => {
  const plan = { id, name: "Starter", limits, other_accounts: [], websites: [website("same"), website("earlier"), website("own"), website("own")] };
  assert.equal(api.differing(plan).earlier.length, 1);
  assert.equal(api.differing(plan).own.length, 2);
  assert.equal(api.differenceSentence(plan), "1 website still has the old limits. 2 websites have limits changed on the website itself.");
});

test("the form keeps what was not changed and names what is wrong", () => {
  const start = { ...limits, disk_mib: 1500, memory_mib: 1000 };
  assert.deepEqual(api.readPlanDraft(api.planDraft("Starter", start), start).limits, start);
  const bad = api.readPlanDraft({ ...api.planDraft("custom", start), disk: "0.5", cpu: "99" }, start);
  assert.equal(bad.limits, undefined);
  assert.deepEqual(Object.keys(bad.errors).sort(), ["cpu", "disk", "name"]);
  // How many of a thing: empty is no number.
  const draft = api.planDraft("Starter", start, counts);
  assert.deepEqual([draft.max_mailboxes, draft.max_databases, draft.max_domains], ["5", "", "1"]);
  assert.deepEqual(api.readPlanDraft({ ...draft, max_databases: " 12 ", max_domains: "" }, start).counts, { max_mailboxes: 5, max_databases: 12, max_domains: 0, traffic_gib: 50 });
  assert.equal(api.readPlanDraft({ ...draft, traffic_gib: "1048576" }, start).counts.traffic_gib, 1048576);
  for (const wrong of ["0", "1048577", "1.5", "-2"]) assert.deepEqual(Object.keys(api.readPlanDraft({ ...draft, traffic_gib: wrong }, start).errors), ["traffic_gib"], wrong);
  for (const wrong of ["0", "-1", "1.5", "1001", "many", "00000001"]) {
    const read = api.readPlanDraft({ ...draft, max_mailboxes: wrong }, start);
    assert.deepEqual([Object.keys(read.errors), read.counts], [["max_mailboxes"], undefined], wrong);
    assert.match(read.errors.max_mailboxes, /untick “Email” below/);
  }
});

test("a form keeps a chosen plan only while it can be shown", () => {
  const plans = list().plans, gone = "f".repeat(32);
  assert.equal(api.keptPlan(id, plans, false), id);
  assert.equal(api.keptPlan(gone, plans, false), "");
  assert.equal(api.keptPlan(id, [], false), "");
  // Being read, then not readable.
  assert.equal(api.keptPlan(id, undefined, false), id);
  assert.equal(api.keptPlan(id, undefined, true), "");
  // An older list that is still shown stays the one to choose from.
  assert.equal(api.keptPlan(id, plans, true), id);
  assert.equal(api.keptPlan("", plans, false), "");
});

test("a plan is put on the websites one by one, and nothing is sent once stopped", async () => {
  const sites = ["a", "b", "c", "d"].map((letter) => ({ ...website("earlier"), account_id: letter.repeat(32) }));
  const sent = [], said = [];
  let stopped = false;
  const done = await api.applyPlan(sites, async (site) => {
    sent.push(site.account_id[0]);
    if (site.account_id[0] === "b") { stopped = true; throw new Error("busy"); }
  }, () => stopped, (account, outcome) => said.push(`${account[0]} ${outcome.state}`));
  assert.deepEqual(done, { done: 1, unsure: 0, untried: 2, halted: "" });
  assert.equal(api.planRunRest(done), "2 were not tried because you stopped.");
  assert.deepEqual(sent, ["a", "b"]);
  assert.deepEqual(said, ["a working", "a done", "b working", "b failed", "c skipped", "d skipped"]);
});

test("a failure every website would meet ends the run; a refusal of one does not; a lost answer is not \"not changed\"", async () => {
  const sites = ["a", "b", "c"].map((letter) => ({ account_id: letter.repeat(32) }));
  const answers = (...list) => { let n = 0; return async () => { const next = list[n++]; if (next instanceof Error) throw next; return next(); }; };
  const run = async (...list) => {
    let sent = 0, ended;
    const reply = answers(...list);
    await withFetch(async () => { sent += 1; return reply(); }, async () => { ended = await api.applyPlan(sites, (site) => api.setWebsitePlan(site.account_id, id, 3, "c"), () => false, () => undefined); });
    return { sent, ended, rest: api.planRunRest(ended) };
  };
  const refused = (status, detail) => () => json({ detail }, status);
  const one = await run(refused(409, "The website changed."), refused(422, "Refused."), refused(404, "Gone."));
  assert.deepEqual([one.sent, one.ended, one.rest], [3, { done: 0, unsure: 0, untried: 0, halted: "" }, ""]);
  const out = await run(refused(401, ""));
  assert.deepEqual([out.sent, out.rest], [1, "2 were not tried because your sign-in ended."]);
  const known = await run(refused(409, "Busy."), refused(503, "The hosting account has an unfinished change. Nothing changed."));
  assert.deepEqual([known.sent, known.rest], [2, "1 was not tried because the server cannot change websites right now."]);
  for (const lost of [new TypeError("offline"), () => new Response("<html>", { status: 502 }), refused(503, "The disk limit is now 6 GB. The server did not answer after that, so the panel cannot tell whether the rest of the plan was applied."), () => json({ other: true })]) {
    const gone = await run(lost);
    assert.deepEqual([gone.sent, gone.rest], [1, "It is not known whether 1 was changed. 2 were not tried because the panel could not tell whether the change before it was made."]);
  }
});

test("the list is read strictly", () => {
  assert.ok(api.parsePlanList(list()));
  assert.equal(api.parsePlanList(list({ websites_known: undefined })), undefined);
  assert.equal(api.parsePlanList(list({ plans: [{ ...list().plans[0], websites: [website("other")] }] })), undefined);
  for (const field of Object.keys(counts)) for (const wrong of [undefined, null, -1, "5"]) assert.equal(api.parsePlanList(list({ plans: [{ ...list().plans[0], [field]: wrong }] })), undefined, field);
  // Without the list of tools left out the form would save the plan with all.
  for (const tools_off of [undefined, null, "git", [1]]) assert.equal(api.parsePlanList(list({ plans: [{ ...list().plans[0], tools_off }] })), undefined);
});

test("a save sends every value with the list's revision", async () => {
  let sent;
  await withFetch(async (url, init) => { sent = { url, body: JSON.parse(init.body), csrf: init.headers["X-CSRF-Token"] }; return json(list()); },
    () => api.savePlan(undefined, "Starter", limits, counts, ["git", "cron"], 2, "c"));
  assert.deepEqual(sent, { url: "/api/v1/websites/plans", body: { name: "Starter", ...limits, ...counts, tools_off: ["git", "cron"], expected_revision: 2 }, csrf: "c" });
});

test("a form opened before another admin's change is sent with the revision it started from", async () => {
  const opened = list(), form = api.planFormStart(opened, opened.plans[0]);
  // The page reads the list again: another admin changed the plan.
  const now = list({ revision: 3, plans: [{ ...opened.plans[0], limits: { ...limits, disk_mib: 9216 } }] });
  assert.notEqual(now.revision, form.revision);
  assert.deepEqual(form, { name: "Starter", limits, counts, toolsOff: ["git"], revision: 2 });
  assert.deepEqual(api.planFormStart(now), { name: "", limits: api.newPlanLimits, counts: { max_mailboxes: 0, max_databases: 0, max_domains: 0, traffic_gib: 0 }, toolsOff: [], revision: 3 });
});

test("a refusal shows the server's words; a lost answer says it is not known", async () => {
  await withFetch(async () => json({ detail: "The plan Starter is in use, so it was not deleted. On it: one.example." }, 409), async () => {
    await assert.rejects(api.deletePlan(id, 2, "c"), (error) => error.message === "The plan was not deleted" && error.why.includes("On it: one.example") && error.status === 409);
  });
  await withFetch(async () => { throw new TypeError("down"); }, async () => {
    await assert.rejects(api.setWebsitePlan(id, "Starter", 3, "c"), (error) => error.message === "It is not known whether the website's plan was changed" && error.status === 0);
  });
});

test("a server failure while a plan is put on a website is not called unchanged", async () => {
  await withFetch(async () => json({ detail: "The disk limit is now 2048 MB, as the plan Starter has it. The server did not answer after that." }, 503), async () => {
    await assert.rejects(api.setWebsitePlan(id, "Starter", 3, "c"), (error) => error.message === "The change of the website's plan did not finish" && error.why.startsWith("The disk limit is now 2048 MB"));
  });
});

test("putting a website on a plan waits past the server's six minutes, a save does not", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const never = (url, init) => new Promise((_, reject) => init.signal.addEventListener("abort", () => reject(new Error("aborted"))));
  await withFetch(never, async () => {
    let put, saved;
    const waiting = [api.setWebsitePlan(id, "Starter", 3, "c").catch((error) => { put = error; }), api.savePlan(undefined, "Starter", limits, counts, [], 2, "c").catch((error) => { saved = error; })];
    t.mock.timers.tick(6 * 60 * 1000 + 1000);
    await waiting[1];
    assert.equal(saved.why, "The server did not answer in time.");
    assert.equal(put, undefined);
    t.mock.timers.tick(websites.actionTimeoutMs);
    await waiting[0];
    assert.equal(put.message, "It is not known whether the website's plan was changed");
  });
});

test("a website's plan is read, and one the page cannot read is left out", () => {
  const site = (plan) => ({ account_id: id, username: "example", domain: "one.example", kind: "php", state: "active", https: { on: false, not_after: "" }, php_version: "8.3", wordpress_version: "", url: "http://one.example/", admin_url: "", created_at: "2026-11-23T10:00:00Z", revision: 3, site_folder_changed: false, plan });
  assert.deepEqual(websites.parseWebsite(site({ id, name: "Starter", standing: "own" })).plan, { id, name: "Starter", standing: "own" });
  assert.deepEqual(websites.parseWebsite(site({ name: "Starter" })).plan, { name: "Starter" });
  assert.deepEqual(websites.parseWebsite(site({ name: "Starter", tools_off: ["git", "later"] })).plan, { name: "Starter", tools_off: ["git", "later"] });
  assert.deepEqual(websites.parseWebsite(site({ name: "Starter", tools_off: [] })).plan, { name: "Starter" });
  assert.deepEqual(websites.parseWebsite(site({ name: "Starter", max_mailboxes: 5, max_databases: 0, max_domains: "3", traffic_gib: 50 })).plan, { name: "Starter", max_mailboxes: 5, traffic_gib: 50 });
  assert.equal(websites.parseWebsite(site({ name: "" })).plan, undefined);
  assert.equal(websites.parseWebsite({ ...site(undefined), plan_unknown: true }).plan_unknown, true);
  assert.equal("plan_unknown" in websites.parseWebsite(site(undefined)), false);
});
