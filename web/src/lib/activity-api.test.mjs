// The record of changes: the address of a page, the answer's shape and
// the one request, with synthetic values and fetch answers; no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./activity-api.ts", import.meta.url), "utf8");
const api = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const siteId = "a".repeat(32);
const item = (over = {}) => ({ id: 7, at: "2026-12-11T12:00:00Z", actor: "local-operator", token: false, operation: "set-website-state", method: "POST", route: "/api/v1/websites/sites/{account_id}/state", ids: { account_id: siteId }, variant: "", status: 200, count: 1, since: "2026-12-11T12:00:00Z", skipped: 0, ...over });
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("the address of a page", () => {
  assert.equal(api.pageSize, 50);
  assert.equal(api.activityAddress(), "/api/v1/activity?limit=50");
  assert.equal(api.activityAddress("", true), "/api/v1/activity?limit=50&failed=true");
  assert.equal(api.activityAddress("251"), "/api/v1/activity?limit=50&cursor=251");
  assert.equal(api.activityAddress("251", true), "/api/v1/activity?limit=50&failed=true&cursor=251");
  assert.equal(api.activityAddress("", false, true), "/api/v1/activity?limit=50&sign_ins=true");
  assert.equal(api.activityAddress("251", false, true), "/api/v1/activity?limit=50&sign_ins=true&cursor=251");
  assert.equal(api.activityAddress("251", true, false, "bakery.co", 10), "/api/v1/activity?limit=10&failed=true&customer=bakery.co&cursor=251");
  assert.equal(api.activityAddress("", false, true, "bakery", 1), "/api/v1/activity?limit=1&sign_ins=true&customer=bakery");
  assert.equal(api.readRoute, "GET /api/v1/activity");
});

test("the answer's shape", () => {
  assert.deepEqual(api.parseActivityPage({ items: [item()], next_cursor: "" }), { items: [item()], next_cursor: "" });
  assert.deepEqual(api.parseActivityPage({ $schema: "x", items: [], next_cursor: "5" }), { items: [], next_cursor: "5" });
  const run = item({ variant: "suspended", count: 312, since: "2026-12-11T11:02:00Z", skipped: 40 });
  assert.deepEqual(api.parseActivityPage({ items: [run], next_cursor: "" }).items[0], run);
  for (const bad of [
    null, [], { items: [] }, { items: [], next_cursor: "abc" }, { items: [], next_cursor: "0" }, { items: [], next_cursor: "1", extra: 1 },
    { items: Array.from({ length: 201 }, () => item()), next_cursor: "" },
    { items: [item({ id: 0 })], next_cursor: "" }, { items: [item({ actor: "" })], next_cursor: "" },
    { items: [item({ status: 42 })], next_cursor: "" }, { items: [item({ token: "yes" })], next_cursor: "" },
    { items: [item({ ids: { path: "a/b" } })], next_cursor: "" }, { items: [item({ ids: { "bad key": "x" } })], next_cursor: "" },
    { items: [item({ body: "x" })], next_cursor: "" }, { items: [item({ route: "r".repeat(301) })], next_cursor: "" },
    { items: [item({ count: 0 })], next_cursor: "" }, { items: [item({ count: 1.5 })], next_cursor: "" }, { items: [item({ skipped: -1 })], next_cursor: "" },
    { items: [item({ since: "" })], next_cursor: "" }, { items: [item({ variant: "Not One" })], next_cursor: "" }, { items: [item({ variant: undefined })], next_cursor: "" },
  ]) assert.equal(api.parseActivityPage(bad), undefined, JSON.stringify(bad)?.slice(0, 80));
});

test("a read sends a GET to the page's address, with no body", async () => {
  const sent = [];
  await withFetch(async (url, init) => { sent.push({ url, method: init.method, body: init.body }); return json({ items: [item()], next_cursor: "6" }); }, async () => {
    const page = await api.getActivity({ failed: true });
    assert.equal(page.next_cursor, "6");
    await api.getActivity({ cursor: "6" });
  });
  assert.deepEqual(sent, [{ url: "/api/v1/activity?limit=50&failed=true", method: "GET", body: undefined }, { url: "/api/v1/activity?limit=50&cursor=6", method: "GET", body: undefined }]);
});

test("the record of sign-ins: its address, its entries and its own words for a failure", async () => {
  const signIn = item({ operation: "operator-login", address: "2001:db8::1" });
  const sent = [];
  await withFetch(async (url) => { sent.push(url); return json({ items: [signIn, item({ address: "" })], next_cursor: "" }); }, async () => {
    const page = await api.getActivity({ signIns: true });
    assert.equal(page.items[0].address, "2001:db8::1");
    // The server sends an empty one for a change.
    assert.equal("address" in page.items[1], false);
  });
  assert.deepEqual(sent, ["/api/v1/activity?limit=50&sign_ins=true"]);
  for (const address of [1, "x".repeat(46)]) assert.equal(api.parseActivityPage({ items: [item({ address })], next_cursor: "" }), undefined);
  await withFetch(async () => json({ detail: "no" }, 503), async () => {
    await assert.rejects(api.getActivity({ signIns: true }), (e) => e.message === "The record of sign-ins could not be loaded");
    await assert.rejects(api.getActivity({ signIns: true, cursor: "6" }), (e) => e.message === "Older sign-ins could not be loaded");
  });
});

test("one customer's part: what is asked, and a name that is none is never sent", async () => {
  const sent = [];
  await withFetch(async (url) => { sent.push(url); return json({ items: [item()], next_cursor: "" }); }, async () => {
    await api.getActivity({ customer: "bakery", limit: 10 });
    await api.getActivity({ customer: "bakery", signIns: true, limit: 1 });
    await api.getActivity({ customer: "bakery", failed: true, cursor: "9" });
    for (const name of ["Bakery", "ab", "../bakery", "bakery&sign_ins=true", "a".repeat(33), "bakery\n"]) {
      await assert.rejects(api.getActivity({ customer: name }), (e) => e.status === 0 && /no username has/.test(e.why) && /Open Customers/.test(e.next) && !e.technical.includes(name));
    }
  });
  assert.deepEqual(sent, ["/api/v1/activity?limit=10&customer=bakery", "/api/v1/activity?limit=1&sign_ins=true&customer=bakery", "/api/v1/activity?limit=50&failed=true&customer=bakery&cursor=9"]);
  await withFetch(async () => json({ detail: "No customer of this server has this username, so nothing was shown." }, 404), async () => {
    await assert.rejects(api.getActivity({ customer: "nobody" }), (e) => e.status === 404 && /No customer/.test(e.why) && /Open Customers/.test(e.next));
  });
});

test("a failed read says what, why and what next", async () => {
  const cases = [
    [json({ error: "customer_not_allowed", detail: "no" }, 403), 403, /Only an admin/, /Sign in as an admin/],
    [json({ title: "Unauthorized" }, 401), 401, /sign-in has ended/, /Sign in again/],
    [json({ detail: "This panel was started without a place to keep the record of changes." }, 503), 503, /without a place/, /Try again in a minute/],
  ];
  for (const [answer, status, why, next] of cases) {
    await withFetch(async () => answer.clone(), async () => {
      await assert.rejects(api.getActivity(), (e) => {
        assert.equal(e.status, status); assert.equal(e.message, "The record of changes could not be loaded");
        assert.match(e.why, why); assert.match(e.next, next); assert.match(e.technical, /GET \/api\/v1\/activity\?limit=50 returned HTTP/);
        return true;
      });
    });
  }
  await withFetch(async () => { throw new TypeError("network"); }, async () => {
    await assert.rejects(api.getActivity({ cursor: "9" }), (e) => {
      assert.equal(e.message, "Older changes could not be loaded"); assert.match(e.why, /could not reach its server/); assert.match(e.technical, /network error/);
      return true;
    });
  });
  await withFetch(async () => json({ items: "nope", next_cursor: "" }), async () => {
    await assert.rejects(api.getActivity(), /could not be loaded/);
  });
  // A cursor that is not a number is never sent.
  let called = false;
  await withFetch(async () => { called = true; return json({}); }, async () => {
    await assert.rejects(api.getActivity({ cursor: "1;drop" }));
  });
  assert.equal(called, false);
});

test("an entry's admin or token is read, and only in its shape", () => {
  const named = item({ admin: "root", access_key: false, token_id: "0123456789abcdef0123456789abcdef", token_name: "Billing" });
  assert.deepEqual(api.parseActivityPage({ items: [named], next_cursor: "" }).items[0], named);
  for (const bad of [{ admin: 1 }, { access_key: "yes" }, { token_id: "x".repeat(129) }, { token_name: "x".repeat(257) }, { token: false, token_prefix: "sfr_abcdef" }]) {
    assert.equal(api.parseActivityPage({ items: [item(bad)], next_cursor: "" }), undefined, JSON.stringify(bad).slice(0, 60));
  }
});
