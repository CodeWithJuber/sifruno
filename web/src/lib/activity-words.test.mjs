// The Activity page's words: who, what, how it ended, what it was about,
// the search, and the times, with synthetic entries; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./activity-words.ts", import.meta.url), "utf8");
const aw = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const siteId = "a".repeat(32);
const gone = "b".repeat(32);
const domains = new Map([[siteId, "bakery.example.com"]]);
const entry = (over = {}) => ({ id: 1, at: "2026-12-11T12:00:00Z", actor: "local-operator", token: false, operation: "set-website-state", method: "POST", route: "/api/v1/websites/sites/{account_id}/state", ids: { account_id: siteId }, status: 200, ...over });

test("who made a change, in a person's words", () => {
  assert.equal(aw.who(entry()), "Admin");
  assert.equal(aw.who(entry({ actor: "customer:bakery" })), "Customer bakery");
  assert.equal(aw.who(entry({ actor: "admin:local-operator as customer:bakery" })), "Admin, viewing as bakery");
  assert.equal(aw.who(entry({ actor: "admin:jev as customer:bakery" })), "Admin jev, viewing as bakery");
  assert.equal(aw.who(entry({ actor: "admin:jev" })), "Admin jev");
  assert.equal(aw.who(entry({ token: true })), "An API token");
  assert.equal(aw.who(entry({ actor: "something-new" })), "something-new");
});

test("what was done comes from the table, else the method and path", () => {
  assert.equal(aw.what(entry()), "Suspended or resumed a website");
  assert.equal(aw.what(entry({ operation: "operator-create-customer" })), "Created a customer login");
  assert.equal(aw.what(entry({ operation: "save-alerts" })), "Changed the alert settings");
  assert.equal(aw.what(entry({ operation: "brand-new-thing", method: "POST", route: "/api/v1/new/{id}" })), "POST /api/v1/new/{id}");
  assert.equal(aw.what(entry({ operation: "toString", method: "POST", route: "/x" })), "POST /x");
  assert.equal(aw.known(entry()), true);
  assert.equal(aw.known(entry({ operation: "brand-new-thing" })), false);
  // Every sentence reads as a sentence: a capital, no full stop, no internal name.
  for (const [op, sentence] of Object.entries(aw.sentences)) {
    assert.match(sentence, /^[A-Z]/, op);
    assert.doesNotMatch(sentence, /\.$|broker|restic|account service/i, op);
  }
  assert.equal(Object.keys(aw.sentences).length, 99);
});

test("the outcome shows only when the change was not done", () => {
  assert.equal(aw.outcome(entry({ status: 200 })), undefined);
  assert.equal(aw.outcome(entry({ status: 204 })), undefined);
  assert.equal(aw.outcome(entry({ status: 401 })), "Refused");
  assert.equal(aw.outcome(entry({ status: 403 })), "Refused");
  assert.equal(aw.outcome(entry({ status: 404 })), "Failed");
  assert.equal(aw.outcome(entry({ status: 409 })), "Failed");
  assert.equal(aw.outcome(entry({ status: 503 })), "Failed");
});

test("what a change was about: a website by its domain, a deleted one, named ids", () => {
  assert.deepEqual(aw.targets(entry(), domains), [{ kind: "website", accountId: siteId, domain: "bakery.example.com" }]);
  assert.deepEqual(aw.targets(entry({ ids: { account_id: gone } }), domains), [{ kind: "gone", accountId: gone }]);
  assert.equal(aw.targetText(aw.targets(entry({ ids: { account_id: gone } }), domains)[0]), "a deleted website");
  // The list could not be read: not called deleted.
  assert.deepEqual(aw.targets(entry(), undefined), [{ kind: "unlisted", accountId: siteId }]);
  assert.deepEqual(aw.targets(entry({ route: "/api/v1/accounts/{id}/state", ids: { id: siteId } }), domains), [{ kind: "website", accountId: siteId, domain: "bakery.example.com" }]);
  assert.deepEqual(aw.targets(entry({ route: "/api/v1/session/customers/{username}/delete", ids: { username: "bakery" } }), domains), [{ kind: "named", label: "Customer login", value: "bakery" }]);
  assert.deepEqual(aw.targets(entry({ route: "/api/v1/websites/sites/{account_id}/databases/{name}/delete", ids: { account_id: siteId, name: "shop_db" } }), domains).map(aw.targetText), ["bakery.example.com", "Database shop_db"]);
  // A session's number is for Technical details only.
  assert.deepEqual(aw.targets(entry({ route: "/api/v1/session/sessions/{id}/revoke", ids: { id: "c".repeat(32) } }), domains), []);
  assert.equal(aw.technical(entry({ status: 403 })), `HTTP 403\nPOST /api/v1/websites/sites/{account_id}/state\nOperation set-website-state\nEntry 1\naccount_id ${siteId}`);
});

test("the search matches who, what and the domain, every word, ignoring case", () => {
  assert.equal(aw.matches(entry(), "", domains), true);
  assert.equal(aw.matches(entry(), "  ", domains), true);
  assert.equal(aw.matches(entry(), "BAKERY", domains), true);
  assert.equal(aw.matches(entry(), "admin suspended", domains), true);
  assert.equal(aw.matches(entry({ actor: "customer:bakery" }), "customer", domains), true);
  assert.equal(aw.matches(entry(), "customer", domains), false);
  assert.equal(aw.matches(entry({ ids: { account_id: gone } }), "deleted", domains), true);
  // Typed text is never a pattern.
  assert.equal(aw.matches(entry(), ".*", domains), false);
  assert.equal(aw.matches(entry(), "(", domains), false);
});

test("a long hostile search answers at once", () => {
  const long = entry({ actor: `customer:${"a".repeat(200)}` });
  const typed = `${"*".repeat(5)}${"a*".repeat(100)} ${"(a+)+$".repeat(30)}`;
  const start = performance.now();
  for (let i = 0; i < 1000; i++) aw.matches(long, typed, domains);
  // Generous for a busy machine; a pattern built from the text would not finish.
  assert.ok(performance.now() - start < 2000);
});

test("times and the count line", () => {
  const now = new Date("2026-12-11T15:00:00Z");
  assert.equal(aw.ago("2026-12-11T14:59:30Z", now), "just now");
  assert.equal(aw.ago("2026-12-11T14:59:00Z", now), "1 minute ago");
  assert.equal(aw.ago("2026-12-11T13:00:00Z", now), "2 hours ago");
  assert.equal(aw.ago("2026-12-08T15:00:00Z", now), "3 days ago");
  assert.equal(aw.ago("nonsense", now), "at an unknown time");
  assert.equal(aw.when("nonsense"), "an unknown time");
  assert.equal(aw.when("2026-12-11T12:00:00Z", "en-GB").includes("2026"), true);
  assert.equal(aw.countLine(60, 60, false), "60 changes loaded");
  assert.equal(aw.countLine(1, 1, false), "1 change loaded");
  assert.equal(aw.countLine(1, 60, true), "1 of 60 matches");
  assert.equal(aw.countLine(3, 60, true), "3 of 60 match");
  assert.equal(aw.emptyText, "No changes recorded yet. Changes made from now on appear here.");
});
