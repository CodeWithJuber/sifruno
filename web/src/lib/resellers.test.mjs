// Resellers: what the admin's page says of them, a reseller's own client and
// session, and its menu. Synthetic logins and answers; no server or browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const words = await import(moduleURL(read("./resellers.ts")));
const api = await import(moduleURL(read("./customers-api.ts")));
const auth = await import(moduleURL(read("./auth-api.ts")));
const job = await import(moduleURL(read("./new-customer.ts")));
const owners = await import(moduleURL(read("./website-customers.ts")));
const shell = await import(moduleURL(read("../shell/pages.ts").replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`)));

const siteA = "a".repeat(32);
const siteB = "b".repeat(32);
const secret = "S".repeat(43);
const csrf = "c".repeat(43);
const login = (username, extra = {}) => ({ username, name: "", email: "", websites: [siteA], disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-12-26T10:00:00Z", people: [], of: "", reseller: null, under: "", ...extra });
const planA = "1".repeat(32);
const planB = "2".repeat(32);
// What an admin lets a reseller have, as the client hands it on.
const grant = (customers, websites = 0, plans = websites > 0 ? [planA] : []) => ({ customers, websites, plans });
const agency = login("agency", { websites: [siteA, siteB], reseller: grant(10) });
const bakery = login("bakery", { under: "agency" });
const florist = login("florist", { under: "agency" });
const cafe = login("cafe", { websites: [siteB] });
const all = [florist, cafe, agency, bakery];
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

async function withFetch(answer, operation) {
  const original = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (url, init = {}) => {
    if (url === "/api/v1/session") return answer.session ? answer.session() : json({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-26T11:00:00Z", role: "customer", username: "agency", reseller: true });
    calls.push({ url, method: init.method, body: init.body === undefined ? undefined : JSON.parse(init.body) });
    return answer.api(url, init);
  };
  try { return await operation(calls); } finally { globalThis.fetch = original; }
}

test("a row says who is a reseller, how full it is, and who is under one", () => {
  assert.equal(words.resellerLine(agency, all), "Reseller, 2 of 10 customers");
  assert.equal(words.resellerLine(login("solo", { reseller: grant(1) }), all), "Reseller, 0 of 1 customer");
  // Its websites are named only when it makes some.
  assert.equal(words.resellerLine(login("agency", { websites: [siteA, siteB], reseller: grant(10, 20) }), all), "Reseller, 2 of 10 customers, 2 of 20 websites");
  assert.equal(words.resellerLine(login("solo", { websites: [], reseller: grant(1, 1) }), all), "Reseller, 0 of 1 customer, 0 of 1 website");
  assert.equal(words.resellerLine(bakery, all), "Under agency");
  assert.equal(words.resellerLine(cafe, all), "");
  assert.deepEqual(words.customersUnder("agency", all), ["bakery", "florist"]);
  assert.deepEqual(words.customersUnder("cafe", all), []);
  assert.equal(words.resellerMenuLabel(cafe), "Make a reseller");
  assert.equal(words.resellerMenuLabel(agency), "Change reseller limit");
  assert.equal(words.aboutResellers.match(/[.!?](\s|$)/g).length, 2);
});

test("the number is checked as the server checks it", () => {
  for (const ok of ["1", " 10 ", "100"]) assert.equal(words.checkCustomers(ok, 0, 100), undefined, ok);
  for (const bad of ["", "0", "101", "-1", "1.5", "ten", "1e2", "9999999999"]) assert.match(words.checkCustomers(bad, 0, 100), /from 1 to 100/, bad);
  assert.match(words.checkCustomers("2", 3, 100), /has 3 customers already\. Enter at least 3/);
  assert.equal(words.checkCustomers("3", 3, 100), undefined);
});

test("the number of websites is checked as the server checks it, and what it means is said", () => {
  for (const ok of ["0", "1", " 10 ", "64"]) assert.equal(words.checkWebsitesNumber(ok, 64), undefined, ok);
  for (const bad of ["", "65", "-1", "1.5", "ten", "1e1"]) assert.match(words.checkWebsitesNumber(bad, 64), /from 0 to 64/, bad);
  assert.match(words.websitesHint(4, 64), /counting those you give it; it has 4 now\. With 0 it makes none/);
  assert.deepEqual(["", "0", " 3 ", "x", "65"].map(words.websitesTyped), [0, 0, 3, 0, 65]);
  // Lower than what it has is allowed, and said.
  assert.equal(words.atItsNumber(0, 4), "");
  assert.equal(words.atItsNumber(5, 4), "");
  assert.match(words.atItsNumber(4, 4), /It has 4 websites already, so it cannot make one now/);
  assert.match(words.atItsNumber(1, 1), /It has 1 website already/);
  assert.equal(words.savedLine("agency", grant(1)), "agency is a reseller and can have up to 1 customer.");
  assert.match(words.savedLine("agency", grant(3, 20)), /up to 3 customers, and make websites until it has 20\.$/);
});

test("the dialogs say what happens to a reseller's customers", () => {
  const off = words.customersStay("off", "agency", ["bakery", "florist"]);
  assert.equal(off.title, "Its 2 customers are not changed");
  assert.match(off.text, /not its customers: bakery and florist/);
  assert.equal(words.customersStay("off", "agency", ["bakery"]).title, "bakery, its customer, is not changed");
  assert.match(words.customersStay("off", "agency", ["bakery"]).text, /not its customer\. /);
  assert.match(words.customersStay("link", "agency", ["bakery", "florist"]).text, /bakery and florist keep their logins/);
  assert.equal(words.customersStay("off", "cafe", []), undefined);
  const stays = words.resellerStays("agency", ["a1", "b2", "c3", "d4"]);
  assert.match(stays.title, /agency still has 4 customers/);
  assert.match(stays.text, /Those customers would have nobody but you to look after their logins/);
  assert.match(stays.next, /Remove the logins of a1, b2 and 2 more first, then agency/);
  assert.match(words.endWords("agency", 2), /first remove the logins of its 2 customers/);
  assert.equal(words.withCustomer(siteA, "agency", all), "With its customers bakery and florist");
  assert.equal(words.withCustomer(siteB, "agency", all), "");
});

test("turning off a reseller's customer says who can turn it on again, and what stops it for certain", () => {
  const said = words.offWords(bakery, all);
  assert.equal(said.until, "you or its reseller, agency, turn sign-in on again");
  assert.equal(said.certain, "To stop it for certain, turn off sign-in for agency too, or suspend bakery's website.");
  assert.match(words.offWords({ ...bakery, websites: [siteA, siteB] }, all).certain, /suspend bakery's websites\.$/);
  // Nobody else has the switch: a customer under nobody, one whose reseller
  // is off, and, on the reseller's own page, its customer.
  const alone = { until: "you turn sign-in on again", certain: "" };
  assert.deepEqual(words.offWords(cafe, all), alone);
  assert.deepEqual(words.offWords(agency, all), alone);
  assert.deepEqual(words.offWords(bakery, [{ ...agency, disabled: true }, bakery]), alone);
  assert.deepEqual(words.offWords(bakery, [bakery, florist]), alone);
});

test("the limit says what counts, and a customer without a website to get what comes first", () => {
  assert.match(words.limitHint(undefined, 100, 500), /^From 1 to 100\. The server keeps at most 500 logins in all\.$/);
  assert.match(words.limitHint(3, 100, 500), /^From 1 to 100\. It has 3 now\. /);
  assert.equal(words.resellerFirst("bakery", "agency"), "agency has no website on this server. Give agency a website first, then bakery.");
});

test("an answer names a reseller and its customers, and nobody is both", () => {
  // As the server answers it: websites and plans are left out for a reseller
  // that makes none.
  assert.deepEqual(api.parseCustomer(login("agency", { reseller: { customers: 10 } })).reseller, grant(10));
  assert.deepEqual(api.parseCustomer(login("agency", { reseller: { customers: 10, websites: 20, plans: [planB, planA] } })).reseller, grant(10, 20, [planB, planA]));
  assert.equal(api.parseCustomer(bakery).under, "agency");
  for (const bad of [{ reseller: { customers: 0 } }, { reseller: { customers: 101 } }, { reseller: { customers: 1.5 } }, { reseller: { customers: 3, plans: 1 } }, { reseller: { customers: 3, websites: 2 } }, { reseller: { customers: 3, plans: [planA] } }, { reseller: { customers: 3, websites: 0, plans: [planA] } },
    { reseller: { customers: 3, websites: 65, plans: [planA] } }, { reseller: { customers: 3, websites: 2, plans: [] } }, { reseller: { customers: 3, websites: 2, plans: [planA, planA] } }, { reseller: { customers: 3, websites: 2, plans: ["Starter"] } }, { reseller: {} }, { reseller: { customers: 3 }, under: "agency" }, { under: "Agency!" }, { under: null }]) {
    assert.equal(api.parseCustomer(login("bakery", bad)), undefined, JSON.stringify(bad));
  }
});

test("a reseller's client uses its own routes, and an admin's the admin's", async () => {
  const linked = { ...bakery, setup: "pending", setup_expires_at: "2026-12-27T10:00:00Z", setup_link: `/setup#${secret}` };
  const own = "/api/v1/session/my-customers";
  await withFetch({ api: (url, init) => json(init.method === "GET" ? { items: [bakery], capacity: 10 } : url === own || url.endsWith("/setup-link") ? linked : bakery) }, async (calls) => {
    assert.equal((await api.ownCustomers.list()).capacity, 10);
    await api.ownCustomers.create("bakery", [siteA]);
    await api.ownCustomers.setWebsites("bakery", [siteA]);
    await api.ownCustomers.setProfile("bakery", "The Bakery", "");
    await api.ownCustomers.setDisabled("bakery", true);
    await api.ownCustomers.newLink("bakery");
    await api.ownCustomers.remove("bakery");
    await api.setReseller("agency");
    await api.removeCustomer("bakery");
    await api.setReseller("agency", grant(3, 20));
    assert.deepEqual(calls.map((c) => `${c.method} ${c.url}`), [`GET ${own}`, `POST ${own}`, ...["websites", "profile", "state", "setup-link", "delete"].map((a) => `POST ${own}/bakery/${a}`), "POST /api/v1/session/customers/agency/reseller", "POST /api/v1/session/customers/bakery/delete", "POST /api/v1/session/customers/agency/reseller"]);
    assert.deepEqual([calls[7].body, calls[9].body], [{ customers: 0 }, { customers: 3, websites: 20, plans: [planA] }]);
  });
});

test("a reseller is never told to look after the server; an admin is", async () => {
  const failing = [() => json({ error: "operator_unavailable" }, 503), () => json({ error: "x" }, 500), () => json({}, 403), () => { throw new TypeError("offline"); }];
  for (const answer of failing) {
    for (const run of [(client) => client.list(), (client) => client.remove("bakery")]) {
      const said = async (client) => withFetch({ api: answer }, () => run(client).then(() => assert.fail("it did not fail"), (e) => `${e.message} ${e.why} ${e.next}`));
      assert.doesNotMatch(await said(api.ownCustomers), /Sifruno|service|as an admin|this computer/);
      assert.match(await said(api.allCustomers), /Sifruno|as an admin|Try again in a minute\./);
    }
  }
});

test("a refusal about a reseller has a next step of its own", async () => {
  for (const code of ["website_with_customer", "reseller_has_customers", "not_resellers_website", "resellers_customer", "login_changed"]) {
    const error = await withFetch({ api: () => json({ error: code, detail: "What the server says." }, 409) }, () => api.setCustomerWebsites("agency", [siteA]).then(() => assert.fail(code), (e) => e));
    assert.equal(error.why, "What the server says.");
    assert.doesNotMatch(error.next, /marked value/, code);
  }
});

test("a refusal of the reseller dialog is about the field the server named", () => {
  const at = (status, code) => api.resellerFieldFor(status, `POST /x returned HTTP ${status} (${code})`);
  assert.deepEqual([at(422, "invalid_websites"), at(422, "invalid_plans"), at(422, "invalid_request"), at(409, "invalid_plans")], ["websites", "plans", undefined, undefined]);
});

test("a full reseller, a taken name and a changed login are told apart", () => {
  const at = (code) => job.createFailure(409, `POST /api/v1/session/my-customers returned HTTP 409 (${code})`);
  assert.deepEqual(["reseller_limit", "customer_limit", "username_taken", "login_changed"].map(at), ["reseller-limit", "limit", "taken", "other"]);
  assert.equal(job.createFailure(0, "POST /api/v1/session/my-customers: network error"), "unconfirmed");
  assert.match(job.deadEndWords("reseller-limit", { username: "x", capacity: 3, mine: true }).next, /^Ask your host for more/);
  // Whose name it is, a reseller is not told.
  assert.doesNotMatch(job.deadEndWords("taken", { username: "cafe", mine: true }).why, /admin|customer/);
  assert.doesNotMatch(job.deadEndWords("given-meanwhile", { username: "x", domains: ["a.example"], customers: ["bakery"], mine: true }).why, /admin/);
  assert.doesNotMatch(job.deadEndWords("limit", { username: "x", mine: true }).why, /500/);
});

test("a reseller gets a website before its customer does, and loses it after", () => {
  const start = [login("agency", { websites: [siteB], reseller: grant(3) }), login("bakery", { websites: [siteB], under: "agency" }), login("aaron", { websites: [siteB], under: "agency" })];
  const names = (had, picked, logins) => owners.customerChanges(logins, siteA, new Set(had), new Set(picked)).map((c) => `${c.gets ? "+" : "-"}${c.username}`);
  assert.deepEqual(names([], ["agency", "bakery", "aaron"], start), ["+agency", "+aaron", "+bakery"]);
  const with2 = start.map((l) => ({ ...l, websites: [siteA, siteB] }));
  assert.deepEqual(names(["agency", "bakery", "aaron"], [], with2), ["-aaron", "-bakery", "-agency"]);
});

test("the session says who is a reseller: its own login, or an admin viewing as it", async () => {
  const base = { authenticated: true, csrf_token: csrf, expires_at: "2026-12-26T11:00:00Z" };
  const session = (extra) => withFetch({ session: () => json({ ...base, ...extra }) }, () => auth.currentSession());
  assert.equal((await session({ role: "customer", username: "agency", reseller: true })).reseller, true);
  assert.equal((await session({ role: "admin", username: "asha", view_as: "agency", reseller: true })).reseller, true);
  for (const bad of [{ role: "admin", username: "asha", reseller: true }, { role: "customer", username: "agency.bob", person: true, reseller: true }, { role: "customer", username: "agency", reseller: 1 }]) {
    await assert.rejects(session(bad), { code: "invalid_response" }, JSON.stringify(bad));
  }
});

test("only a reseller's menu has Customers and Requests beside a customer's own pages", () => {
  const labels = (role) => shell.sidebarSections(role).flatMap((s) => s.pages.map((p) => p.label));
  const extra = labels("reseller").filter((label) => !labels("customer").includes(label));
  assert.deepEqual(extra, ["Customers", "Requests"]);
  assert.ok(!labels("customer").includes("Customers"));
  assert.deepEqual(labels("customer").filter((label) => !labels("reseller").includes(label)), []);
  const customers = shell.pageById("customers");
  assert.equal(shell.opensFor(customers, "customer"), false);
  assert.equal(shell.opensFor(customers, "reseller"), true);
  const requests = shell.pageById("requests");
  assert.equal(shell.opensFor(requests, "customer"), false);
  assert.equal(shell.opensFor(requests, "reseller"), true);
  // Plans sits under Customers for an admin; a reseller has none.
  assert.deepEqual(shell.sidebarActions(customers, "reseller"), []);
  assert.equal(shell.opensFor(shell.pageById("plans"), "reseller"), false);
  assert.equal(customers.subtitle, "");
  assert.equal(shell.pagePlace(customers, "reseller"), undefined);
});
