// The admin's New customer job, with synthetic websites and logins; no
// server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./new-customer.ts", import.meta.url), "utf8");
const job = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const siteA = "a".repeat(32);
const siteB = "b".repeat(32);
const siteC = "c".repeat(32);
const sites = [
  { account_id: siteA, domain: "bakery.example.com" },
  { account_id: siteB, domain: "shop.example.com" },
  { account_id: siteC, domain: "studio.example.com" },
];
const logins = [
  { username: "zoe", websites: [siteA] },
  { username: "alice", websites: [siteA, siteB] },
];

test("the address opens the job only with new=1, as the router reads it", () => {
  assert.deepEqual(job.newCustomerFromAddress({}), { open: false });
  assert.deepEqual(job.newCustomerFromAddress({ website: siteA, username: "dana" }), { open: false });
  assert.deepEqual(job.newCustomerFromAddress({ new: 1 }), { open: true });
  assert.deepEqual(job.newCustomerFromAddress({ new: "1" }), { open: true });
  assert.deepEqual(job.newCustomerFromAddress({ new: 0 }), { open: false });
  assert.deepEqual(job.newCustomerFromAddress({ new: 1, website: siteC, username: "dana" }), { open: true, website: siteC, username: "dana" });
});

test("a bad website id or username in the address is ignored, and the job still opens", () => {
  assert.deepEqual(job.newCustomerFromAddress({ new: 1, website: "zz".repeat(16), username: "Dana" }), { open: true });
  assert.deepEqual(job.newCustomerFromAddress({ new: 1, website: siteA.slice(1), username: "ab" }), { open: true });
  assert.deepEqual(job.newCustomerFromAddress({ new: 1, website: 12345, username: "1dana" }), { open: true });
  assert.deepEqual(job.newCustomerFromAddress({ new: 1, website: [siteA], username: { a: 1 } }), { open: true });
  assert.deepEqual(job.newCustomerFromAddress({ new: 1, username: "<script>" }), { open: true });
});

test("a username the router read as JSON is read back", () => {
  assert.deepEqual(job.newCustomerFromAddress({ new: 1, username: null }), { open: true, username: "null" });
  assert.deepEqual(job.newCustomerFromAddress({ new: 1, username: true }), { open: true, username: "true" });
  assert.equal(job.customerFromAddress({ customer: false }), "false");
});

test("the job's link carries only valid values, with new as a number", () => {
  assert.deepEqual(job.newCustomerSearch(), { new: 1 });
  assert.deepEqual(job.newCustomerSearch({ website: siteB, username: "dana" }), { new: 1, website: siteB, username: "dana" });
  assert.deepEqual(job.newCustomerSearch({ website: "nope", username: "Dana" }), { new: 1 });
  // Read back, it opens the same job.
  assert.deepEqual(job.newCustomerFromAddress(job.newCustomerSearch({ website: siteB, username: "dana" })), { open: true, website: siteB, username: "dana" });
});

test("once open, the job's values leave the address and the search stays", () => {
  assert.deepEqual(job.withoutNewCustomer({ new: 1, website: siteA, username: "dana", q: "bak" }), { q: "bak" });
  assert.deepEqual(job.withoutNewCustomer({}), {});
});

test("New website reads the customer it is for", () => {
  assert.equal(job.customerFromAddress({ customer: "dana" }), "dana");
  assert.equal(job.customerFromAddress({ customer: "Dana" }), undefined);
  assert.equal(job.customerFromAddress({ customer: 7 }), undefined);
  assert.equal(job.customerFromAddress({}), undefined);
});

test("free websites come first, and each names who it opens for", () => {
  const choices = job.websiteChoices(sites, logins);
  assert.deepEqual(choices.map((c) => c.domain), ["studio.example.com", "bakery.example.com", "shop.example.com"]);
  assert.deepEqual(choices[1].customers, ["alice", "zoe"]);
  assert.equal(job.choiceNote(choices[0]), "No customer yet");
  assert.equal(job.choiceNote(choices[1]), "Opens for alice and 1 more");
  assert.equal(job.choiceNote(choices[2]), "Opens for alice");
  assert.equal(job.noFreeWebsite(choices), false);
});

test("there is nothing free to give with no website, or when each has a customer", () => {
  assert.equal(job.noFreeWebsite(job.websiteChoices([], logins)), true);
  assert.equal(job.noFreeWebsite(job.websiteChoices(sites.slice(0, 2), logins)), true);
});

test("a picked website given to someone meanwhile is found; one that was shared already is not", () => {
  const shown = job.websiteChoices(sites, logins);
  const now = [...logins, { username: "bob", websites: [siteC] }];
  assert.deepEqual(job.givenMeanwhile([siteC, siteA], shown, now), [{ id: siteC, domain: "studio.example.com", customers: ["bob"] }]);
  assert.deepEqual(job.givenMeanwhile([siteC], shown, logins), []);
  assert.deepEqual(job.givenMeanwhile(["d".repeat(32)], shown, now), []);
});

test("a failed create is sorted into its dead end by the server's code", () => {
  const where = "POST /api/v1/session/customers";
  assert.equal(job.createFailure(409, `${where} returned HTTP 409 (username_taken)`), "taken");
  assert.equal(job.createFailure(409, `${where} returned HTTP 409 (customer_limit)`), "limit");
  assert.equal(job.createFailure(422, `${where} returned HTTP 422 (unknown_website)`), "website-gone");
  assert.equal(job.createFailure(422, `${where} returned HTTP 422 (invalid_username)`), "other");
  assert.equal(job.createFailure(0, `${where}: no answer within 30 s`), "unconfirmed");
  assert.equal(job.createFailure(0, `${where}: network error`), "unconfirmed");
  assert.equal(job.createFailure(0, `${where}: response did not match the customer logins contract`), "unconfirmed");
  // The session read before the create failed: nothing was sent.
  assert.equal(job.createFailure(0, "GET /api/v1/session: network error"), "other");
  assert.equal(job.createFailure(503, `${where} returned HTTP 503 (operator_unavailable)`), "other");
});

test("an unconfirmed login counts as made by this request only when it is new and matches", () => {
  const after = [...logins, { username: "dana", websites: [siteC] }];
  assert.equal(job.madeByThisRequest(logins, after, "dana", [siteC]), true);
  assert.equal(job.madeByThisRequest(logins, logins, "dana", [siteC]), false);
  // Someone else's login is never reset from here.
  assert.equal(job.madeByThisRequest(logins, logins, "zoe", [siteA]), false);
  assert.equal(job.madeByThisRequest(logins, after, "dana", [siteC, siteA]), false);
});

test("each dead end says what happened, why and what to do next", () => {
  for (const kind of ["taken", "limit", "website-gone", "given-meanwhile", "made-no-link"]) {
    const words = job.deadEndWords(kind, { username: "dana", capacity: 500, domains: ["studio.example.com"], customers: ["bob"] });
    assert.ok(words.what && words.why && words.next, kind);
    assert.doesNotMatch(`${words.what} ${words.why} ${words.next}`, /account service|[Pp]anel helper|broker|operator|HTTP|restic/, kind);
  }
  assert.match(job.deadEndWords("taken", { username: "dana" }).why, /dana/);
  assert.match(job.deadEndWords("limit", { username: "dana", capacity: 500 }).why, /500/);
  assert.match(job.deadEndWords("given-meanwhile", { username: "dana", domains: ["studio.example.com"], customers: ["bob"] }).what, /^studio\.example\.com was given/);
  assert.match(job.deadEndWords("made-no-link", { username: "dana", why: "The server did not answer within 30 seconds." }).why, /^The server did not answer within 30 seconds\. The login is on the list now\.$/);
  assert.match(job.deadEndWords("made-no-link", { username: "dana" }).next, /^Make the link again/);
});

test("the setup link's words give its lifetime from the server and never the link", () => {
  assert.equal(job.setupLinkHours, 24);
  const words = job.setupLinkWords("dana", "2026-12-10T10:00:00Z", (iso) => `at ${iso}`);
  assert.match(words.lifetime, /^It works once, for 24 hours, until at 2026-12-10T10:00:00Z\./);
  assert.match(words.purpose, /choose a password and connect an authenticator app/);
  assert.ok(words.tell.some((line) => line.includes("username is dana")));
  assert.doesNotMatch([words.purpose, words.lifetime, ...words.tell].join(" "), /\/setup#|https?:/);
  assert.match(job.setupLinkWords("dana", null, String).lifetime, /^It works once, for 24 hours\./);
});
