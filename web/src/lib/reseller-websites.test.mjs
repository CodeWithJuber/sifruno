// Websites a reseller makes: its number, what New website says to it, its jobs
// on the Websites page and whose the finished website is. Synthetic answers; no
// server or browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const link = (source, urls) => Object.entries(urls).reduce((out, [name, url]) => out.replaceAll(`"${name}"`, JSON.stringify(url)), source);
const jobsURL = moduleURL(link(read("./wordpress-api.ts"), { "./sites-api": moduleURL(read("./sites-api.ts")), "./migration-record": moduleURL(read("./migration-record.ts")) }));
const jobsApi = await import(jobsURL);
const own = await import(moduleURL(link(read("./reseller-websites.ts"), { "./your-host": moduleURL(read("./your-host.ts")), "./wordpress-api": jobsURL })));
const auth = await import(moduleURL(read("./auth-api.ts")));
const php = await import(moduleURL(link(read("./new-website-php.ts"), { "./websites-api": moduleURL(link(read("./websites-api.ts"), { "./sites-api": moduleURL(read("./sites-api.ts")) })) })));
const shell = await import(moduleURL(read("../shell/pages.ts").replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`)));

const id = (c) => c.repeat(32);
const csrf = "c".repeat(43);
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const rawJob = (extra = {}) => ({
  id: id("a"), kind: "php", domain: "shop.example", username: "shopexam", php_version: "8.3", state: "running",
  steps: [{ name: "account", title: "Create the hosting account", state: "running", message: "" }],
  created_at: "2026-12-26T10:00:00Z", updated_at: "2026-12-26T10:01:00Z", for: { login: "agency" }, ...extra,
});
const job = (extra) => jobsApi.parseJob(rawJob(extra));

async function withFetch(answer, operation) {
  const original = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (url, init = {}) => {
    if (url === "/api/v1/session") return json({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-26T11:00:00Z", role: "customer", username: "agency" });
    calls.push({ url, method: init.method, body: init.body === undefined ? undefined : JSON.parse(init.body) });
    return answer(url, init);
  };
  try { return await operation(calls); } finally { globalThis.fetch = original; }
}
const caught = (promise) => promise.then(() => assert.fail("it did not fail"), (error) => error);

test("only a session that names the route makes websites, and not an admin who views as one", () => {
  const session = (extra) => ({ authenticated: true, csrf_token: csrf, ...extra });
  assert.equal(auth.makesWebsites(session({ role: "customer", routes: [auth.makeWebsiteRoute] })), true);
  assert.equal(auth.makesWebsites(session({ role: "customer", routes: ["GET /api/v1/websites/sites"] })), false);
  assert.equal(auth.makesWebsites(session({ role: "customer" })), false);
  assert.equal(auth.makesWebsites(session({ role: "admin" })), true);
  assert.equal(auth.makesWebsites(session({ role: "admin", view_as: "agency", routes: [auth.makeWebsiteRoute] })), false);
});

test("New website is in a reseller's menu only while it makes websites, and its pages open", () => {
  const websites = shell.pageById("websites");
  const actions = (role, makes) => shell.sidebarActions(websites, role, makes).map((p) => p.label);
  assert.deepEqual(actions("reseller", true), ["New website"]);
  assert.deepEqual(actions("reseller", false), []);
  assert.deepEqual(actions("customer", false), []);
  assert.deepEqual(actions("admin"), ["New website", "Move a website here"]);
  const listed = (makes) => shell.visiblePages("reseller", makes).some((p) => p.id === "new-website");
  assert.deepEqual([listed(true), listed(false)], [true, false]);
  for (const page of ["new-website", "website-job"]) {
    assert.equal(shell.opensFor(shell.pageById(page), "reseller"), true, page);
    assert.equal(shell.opensFor(shell.pageById(page), "customer"), false, page);
  }
  for (const page of ["move-website", "move-job", "plans"]) assert.equal(shell.opensFor(shell.pageById(page), "reseller"), false, page);
  assert.doesNotMatch(shell.pageById("new-website").subtitle, /this server/);
});

test("the number says what is left, and whom to ask when nothing is", () => {
  const line = (has, making, most, host) => own.allowanceLine({ has, making, most }, host);
  assert.equal(line(4, 0, 20), "You have 4 of 20 websites.");
  assert.equal(line(0, 0, 1), "You have 0 of 1 website.");
  assert.equal(line(4, 1, 20), "You have 4 of 20 websites, and 1 more being made.");
  assert.equal(line(1, 1, 2), "You have 1 website and 1 more being made, and your limit is 2. Ask your host for more.");
  // Given more than its number, or lowered since.
  assert.equal(line(5, 0, 2, "HostLelo"), "You have 5 websites, and your limit is 2. Ask HostLelo (your host) for more.");
  assert.deepEqual([[1, 0, 2], [1, 1, 2], [2, 0, 2], [3, 0, 2]].map(([has, making, most]) => own.hasRoom({ has, making, most })), [true, false, false, false]);
});

test("the number is read from its own route, and a wrong answer is no number", async () => {
  await withFetch(() => json({ most: 3, has: 1, making: 0 }), async (calls) => {
    assert.deepEqual(await own.getAllowance(), { most: 3, has: 1, making: 0 });
    assert.deepEqual(calls.map((c) => `${c.method} ${c.url}`), ["GET /api/v1/websites/allowance"]);
  });
  for (const bad of [{}, { most: 3, has: 1 }, { most: "3", has: 1, making: 0 }, { most: 3, has: -1, making: 0 }]) {
    const error = await withFetch(() => json(bad), () => caught(own.getAllowance()));
    assert.equal(error.message, own.allowanceFailed);
    // The shared read (websites/state.ts) takes why, next and technical.
    assert.ok(error.why && error.next && error.technical);
  }
});

test("a create sends the plan and the customer, and no limit of its own", async () => {
  await withFetch(() => json({ job: rawJob() }, 202), async (calls) => {
    const site = { domain: "shop.example", php_version: "8.3", quota_mib: "", database: "none", database_password: "" };
    const made = await jobsApi.createPhpSite(site, { plan: id("1"), customer: "bakery" });
    assert.deepEqual(made.for, { login: "agency", customer: "", given: "", why: "" });
    assert.deepEqual(calls[0].body, { domain: "shop.example", php_version: "8.3", database: "none", database_password: "", plan: id("1"), customer: "bakery" });
    await jobsApi.createPhpSite(site, { plan: id("1") });
    assert.ok(!("customer" in calls[1].body));
  });
});

test("a refusal is read back to the field the server names, and only then", async () => {
  const site = { domain: "shop.example", php_version: "8.3", quota_mib: "", database: "none", database_password: "" };
  const refusal = (body, status = 409) => withFetch(() => json(body, status), () => caught(jobsApi.createPhpSite(site, { plan: id("1") })));
  const taken = await refusal({ detail: "Taken.", errors: [{ location: "body.domain", message: "domain was refused" }] });
  assert.equal(jobsApi.refusedField(taken), "domain");
  assert.equal(jobsApi.refusedField(await refusal({ detail: "Wait." })), undefined);
  assert.equal(jobsApi.refusedField(await refusal({ detail: "No.", errors: [{ location: "path.id", message: "x" }] })), undefined);
  assert.equal(jobsApi.refusedField(await refusal({ detail: "No.", errors: [{ location: "body.plan", message: "x" }] }, 503)), undefined);
  assert.equal(jobsApi.refusedField(new Error("other")), undefined);
});

test("a reseller is never sent to the server's services or its log", async () => {
  const site = { domain: "shop.example", php_version: "8.3", quota_mib: "", database: "none", database_password: "" };
  const answers = [() => json({}, 503), () => json({ detail: "The server could not check this just now, so no website was started. Try again in a few minutes." }, 503), () => json({}, 500), () => json({}, 400), () => json({}, 403),
    () => json({ detail: "You have 2 websites, and your host lets you have 2 in all, so no website was started. Ask your host for more." }, 409), () => { throw new TypeError("offline"); }];
  for (const answer of answers) {
    for (const [operation, run] of [["create", () => jobsApi.createPhpSite(site, { plan: id("1") })], ["read", () => jobsApi.getWebsiteJob(id("a"))]]) {
      const error = await withFetch(answer, () => caught(run()));
      const said = own.makerProblem(error, "The website was not created.", operation, "HostLelo");
      assert.ok(said.what && said.why, operation);
      assert.doesNotMatch(`${said.what} ${said.why} ${said.next}`, /Sifruno|service log|services are|this computer/, `${operation}: ${said.next}`);
      // What to do is said: in the server's own sentence, or after it.
      assert.match(`${said.why} ${said.next}`, /[Tt]ry again|tries again|Ask your host/, operation);
    }
  }
  const lost = await withFetch(() => { throw new TypeError("offline"); }, () => caught(jobsApi.createPhpSite(site, { plan: id("1") })));
  assert.match(own.makerProblem(lost, "x", "create").next, /^Open Websites first/);
  assert.match(own.makerProblem(new TypeError("x"), "The website was not created.", "create", "HostLelo").next, /HostLelo \(your host\)/);
});

test("a job says for whom it is, and a wrong answer is refused", () => {
  assert.equal(jobsApi.parseJob({ ...rawJob(), for: undefined }).for, null);
  assert.deepEqual(job({ for: { login: "agency", customer: "bakery", given: "nobody", why: "It was turned off." } }).for, { login: "agency", customer: "bakery", given: "nobody", why: "It was turned off." });
  for (const bad of [{}, { login: "" }, { login: "agency", customer: 1 }, { login: "agency", given: "somebody" }, "agency"]) assert.equal(job({ for: bad }), undefined, JSON.stringify(bad));
  assert.equal(own.madeFor(job().for), "agency");
  assert.equal(own.madeFor(job({ for: { login: "agency", customer: "bakery" } }).for), "agency, for its customer bakery");
});

test("Websites names what is being made, and a failure for a day", () => {
  const now = Date.parse("2026-12-26T12:00:00Z");
  const running = job();
  const failed = job({ id: id("b"), domain: "old.example", state: "failed" });
  assert.deepEqual(own.jobLines([running, failed], now).map((l) => [l.domain, l.running, l.text]), [["shop.example", true, "is being made"]]);
  assert.deepEqual(own.jobLines([failed, running], now).map((l) => [l.domain, l.running]), [["old.example", false], ["shop.example", true]]);
  assert.deepEqual(own.jobLines([failed], now + 25 * 60 * 60 * 1000), []);
  const kept = job({ state: "failed", for: { login: "agency", given: "nobody" } });
  assert.match(own.jobLines([kept], now)[0].text, /was made, but it is not on your list/);
  const ready = job({ state: "succeeded", result: { url: "http://shop.example/", admin_url: "", wordpress_version: "", account_id: id("d") } });
  assert.deepEqual(own.jobLines([ready, failed], now), []);
});

test("a finished website says whose it is, and the next step when it is nobody else's", () => {
  const whose = (made) => own.whoseNow({ login: "agency", customer: "", given: "reseller", why: "", ...made });
  assert.equal(whose({}).give, true);
  assert.equal(whose({ customer: "bakery", given: "customer" }).give, false);
  assert.match(whose({ customer: "bakery", given: "customer" }).text, /on your list and on bakery's/);
  // A test copy names no customer, and says so without an empty name.
  assert.deepEqual(whose({ customer: "", given: "customer" }), { title: "Your customers can open it too", text: "The copy is on your list, and on the list of each of your customers who has the website.", give: false });
  const missed = whose({ customer: "bakery" });
  assert.equal(missed.give, true);
  assert.match(missed.title, /not given to bakery/);
});

test("the address carries a website to give, and nothing else", () => {
  assert.equal(own.giveFromAddress(own.giveSearch(id("a"))), id("a"));
  for (const bad of [{}, { give: "x" }, { give: 5 }, { give: id("A") }]) assert.equal(own.giveFromAddress(bad), undefined);
  assert.deepEqual(own.withoutGive({ give: id("a"), q: "shop" }), { q: "shop" });
});

test("a reseller chooses among the PHP versions that are there", () => {
  const offered = ["8.1", "8.2", "8.3"];
  const status = { installed: ["8.2"], installable: ["8.3"], installing: "" };
  const there = php.installedOnly(php.phpOptions(offered, status));
  assert.deepEqual(there.map((o) => o.version), ["8.2"]);
  assert.equal(php.settlePhp("8.3", false, offered, status, "8.3", true), "8.2");
  assert.equal(php.installedOnly(php.phpOptions(offered, undefined)).length, 3);
  assert.match(php.installedHint([], false, "php", "Contact your host."), /no PHP version for websites yet\. Contact your host\.$/);
  assert.match(php.installedHint(there, true, "php", "Contact your host."), /could not be checked/);
  assert.doesNotMatch(php.installedHint(there, true, "php", ""), /installs first/);
});
