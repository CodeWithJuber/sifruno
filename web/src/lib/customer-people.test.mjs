// Checks of the people who sign in for a customer, with synthetic sessions and fetch responses; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const authURL = moduleURL(read("./auth-api.ts"));
const customersURL = moduleURL(read("./customers-api.ts"));
const { AuthError } = await import(authURL);
const customers = await import(customersURL);
const api = await import(moduleURL(read("./customer-people.ts").replace('"./auth-api"', JSON.stringify(authURL)).replaceAll('"./customers-api"', JSON.stringify(customersURL))));

const csrf = "c".repeat(43);
// Synthetic values in the right shape; none opens anything.
const code = { current_password: "a synthetic phrase", totp_code: "000000" };
const passkey = { ceremony: "d".repeat(43), credential: { id: "synthetic", type: "public-key" } };
const secret = "x".repeat(43);
const person = (username, extra = {}) => ({ username, name: "", disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-12-26T09:00:00Z", ...extra });
const waiting = (username, extra = {}) => person(username, { setup: "pending", setup_expires_at: "2026-12-27T09:00:00Z", ...extra });
const linked = (username, extra = {}) => waiting(username, { setup_link: `/setup#${secret}`, ...extra });
const login = (username, extra = {}) => ({ ...person(username), email: "", websites: [], people: [], of: "", ...extra });
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const self = { csrf, customer: "bakery", admin: false };
const admin = { csrf, customer: "bakery", admin: true };

async function withFetch(answer, operation) {
  const original = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (url, init) => { calls.push({ url, method: init.method, csrf: init.headers["X-CSRF-Token"], body: init.body === undefined ? undefined : JSON.parse(init.body) }); return answer(url); };
  try { return await operation(calls); } finally { globalThis.fetch = original; }
}
const failure = (promise) => promise.then(() => assert.fail("it did not fail"), (error) => error);

test("the part after the dot is checked as the server checks it", () => {
  for (const ok of ["ali", "a1", "1a", "a-b_c", "a".repeat(25)]) assert.equal(api.checkPersonName("bakery", ok, []), undefined, ok);
  for (const bad of ["", "a", "-ali", "_ali", "a.b", "Ali", "a b", "a".repeat(26), "../x"]) assert.equal(typeof api.checkPersonName("bakery", bad, []), "string", bad);
  assert.match(api.checkPersonName("bakery", "ali", ["bakery.ali"]), /already signs in/);
  assert.match(api.checkPersonName("b".repeat(31), "ali", []), /Your own username is too long.*Ask your host/);
  assert.match(api.checkPersonName("b".repeat(31), "ali", [], true), /^This customer's username is too long/);
  assert.equal(api.customerOf("bakery.ali"), "bakery");
  // A customer's own username may hold dots; a person's own part does not.
  assert.equal(api.customerOf("bakery.north.ali"), "bakery.north");
});

test("the customer's changes carry its confirmation, each to its own route", async () => {
  for (const confirmation of [code, passkey]) {
    for (const [make, action, answer, body] of [
      [() => api.addPerson(self, "bakery.ali", " Ali ", confirmation), "add", linked("bakery.ali", { name: "Ali" }), { name: "Ali", ...confirmation }],
      [() => api.addPerson(self, "bakery.ali", " ", confirmation), "add", linked("bakery.ali"), confirmation],
      [() => api.newPersonLink(self, "bakery.ali", confirmation), "setup-link", linked("bakery.ali"), confirmation],
      [() => api.removePerson(self, "bakery.ali", confirmation), "remove", person("bakery.ali"), confirmation],
    ]) await withFetch(() => json(answer), async (calls) => {
      await make();
      assert.deepEqual(calls, [{ url: `/api/v1/session/people/bakery.ali/${action}`, method: "POST", csrf, body }]);
    });
  }
});

test("an admin's changes use the routes for customer logins, without a confirmation", async () => {
  const theirs = (extra) => login("bakery.ali", { of: "bakery", ...extra });
  for (const [make, path, answer, body] of [
    [() => api.addPerson(admin, "bakery.ali", "Ali"), "bakery/people", linked("bakery.ali", { name: "Ali" }), { username: "bakery.ali", name: "Ali" }],
    [() => api.newPersonLink(admin, "bakery.ali"), "bakery.ali/setup-link", theirs({ setup: "pending", setup_expires_at: "2026-12-27T09:00:00Z", setup_link: `https://panel.example.com:8443/setup#${secret}` }), {}],
    [() => api.removePerson(admin, "bakery.ali"), "bakery.ali/delete", theirs(), {}],
    [() => api.setPersonDisabled(admin, "bakery.ali", true), "bakery.ali/state", theirs({ disabled: true }), { disabled: true }],
  ]) await withFetch(() => json(answer), async (calls) => {
    await make();
    assert.deepEqual(calls, [{ url: `/api/v1/session/customers/${path}`, method: "POST", csrf, body }]);
  });
});

test("nobody else is ever named in the address, and another login's answer is refused", async () => {
  await withFetch(() => json({}), async (calls) => {
    for (const who of [self, admin]) for (const name of ["bakery", "cafe.ali", "bakery.", "../customers/x", "bakery.a/remove", "Bakery.ali", "bakery.ali.two"])
      for (const make of [() => api.addPerson(who, name, "", code), () => api.newPersonLink(who, name, code), () => api.removePerson(who, name, code), () => api.setPersonDisabled(who, name, true)])
        assert.equal((await failure(make())).code, "invalid_username", name);
    assert.equal(calls.length, 0);
  });
  for (const answer of [linked("bakery.eve"), waiting("bakery.ali"), linked("bakery.ali", { setup_link: "/setup#short" }), linked("bakery.ali", { password_hash: "x" }), linked("bakery.ali", { setup_link: `//evil.example/setup#${secret}` })])
    assert.equal((await withFetch(() => json(answer), () => failure(api.addPerson(self, "bakery.ali", "", code)))).code, "invalid_response", JSON.stringify(answer));
  // A customer's own login is not one of its people.
  assert.equal((await withFetch(() => json(login("bakery.ali")), () => failure(api.removePerson(admin, "bakery.ali")))).code, "invalid_response");
});

test("the list keeps to the server's form", async () => {
  const list = { items: [person("bakery.ali", { name: "Ali" }), waiting("bakery.eve"), waiting("bakery.old", { setup: "expired", disabled: true })], capacity: 10 };
  assert.deepEqual(await withFetch(() => json(list), () => api.listPeople()), list);
  for (const bad of [{ ...list, more: 1 }, { items: [person("bakery.ali"), person("bakery.ali")], capacity: 10 }, { items: [person("bakery")], capacity: 10 }, { items: [linked("bakery.ali")], capacity: 10 }, { items: list.items, capacity: 2 }])
    assert.equal((await withFetch(() => json(bad), () => failure(api.listPeople()))).code, "invalid_response", JSON.stringify(bad));
});

test("the customers' list carries each customer's people, and one from an older server none", () => {
  const read = customers.parseCustomer(login("bakery", { websites: ["a".repeat(32)], people: [person("bakery.ali")] }));
  assert.deepEqual(read.people.map((p) => p.username), ["bakery.ali"]);
  assert.equal(read.of, "");
  const { people: _, of: __, ...older } = login("bakery");
  assert.deepEqual(customers.parseCustomer(older).people, []);
  for (const bad of [login("bakery", { people: [person("bakery")] }), login("bakery", { people: "bakery.ali" }), login("bakery", { of: "Not A Name" }), { ...older, people: [] }]) assert.equal(customers.parseCustomer(bad), undefined, JSON.stringify(bad));
});

test("a refusal says why and what next; a lost answer says it is not known", () => {
  const refused = api.personProblem(new AuthError(422, "invalid_credentials", "The password or code is not right."), "add", "bakery.ali");
  assert.deepEqual([refused.what, refused.why], ["They were not added", "The password or code is not right."]);
  assert.match(refused.next, /own password and the newest code/);
  for (const lost of [new AuthError(0, "connection_failed", "x"), new AuthError(502, "request_failed", "x"), new Error("boom")]) {
    const problem = api.personProblem(lost, "reset", "bakery.ali");
    assert.match(problem.what, /not known/);
    assert.match(problem.next, /bakery\.ali/);
  }
  const full = new AuthError(409, "customer_limit", "This panel has no room for another login.");
  assert.match(api.personProblem(full, "add", "bakery.ali").next, /Ask your host/);
  assert.match(api.personProblem(full, "add", "bakery.ali", true).next, /^Remove a login/);
  for (const action of Object.keys(api.personNotDone)) assert.ok(api.personProblem(new AuthError(503, "operator_unavailable", "x"), action, "bakery.ali").next);
});

test("a change to the customer's own login says what happens to its people", () => {
  const one = [{ username: "bakery.ali" }], two = [...one, { username: "bakery.eve" }];
  assert.equal(api.peopleLine("off", []), "");
  assert.equal(api.peopleLine("remove", one), "bakery.ali, who signs in for this customer too, is removed as well, and cannot sign in again.");
  assert.equal(api.peopleLine("link", two), "The 2 people who sign in for this customer too keep their logins.");
  assert.equal(api.peopleLine("off", two), "The 2 people who sign in for this customer too are signed out as well, and cannot sign in until you turn sign-in on again.");
});
