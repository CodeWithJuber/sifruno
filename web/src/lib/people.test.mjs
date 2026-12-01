// The people screens' pure pieces, with synthetic values; no server or state access.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./people.ts", import.meta.url), "utf8");
const people = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);
const id = (letter) => letter.repeat(32);

test("sessions are named this browser or when they signed in", () => {
  const names = people.sessionNames([
    { id: id("a"), created_at: "2026-12-01T10:00:00Z", current: true },
    { id: id("b"), created_at: "2026-12-01T11:11:00Z", current: false },
  ], "en-GB");
  assert.equal(names.get(id("a")), "This browser");
  assert.match(names.get(id("b")), /^Signed in \d{1,2} Dec, \d{1,2}:\d{2}$/);
});

test("two sessions in the same minute get their seconds, so their names differ", () => {
  const items = [
    { id: id("a"), created_at: "2026-12-01T10:00:00Z", current: true },
    { id: id("b"), created_at: "2026-12-01T11:11:05Z", current: false },
    { id: id("c"), created_at: "2026-12-01T11:11:40Z", current: false },
    { id: id("d"), created_at: "2026-12-01T12:30:00Z", current: false },
  ];
  const names = people.sessionNames(items, "en-GB");
  assert.notEqual(names.get(id("b")), names.get(id("c")));
  assert.match(names.get(id("b")), /:\d{2}:\d{2}$/);
  assert.match(names.get(id("d")), /^Signed in \d{1,2} Dec, \d{1,2}:\d{2}$/);
  assert.equal(new Set(names.values()).size, items.length);
});

test("a login's websites show two names, then a count", () => {
  const domains = { [id("a")]: "one.example.com", [id("b")]: "two.example.com", [id("c")]: "three.example.com" };
  const domainOf = (value) => domains[value];
  assert.deepEqual(people.websitesLine([id("a")], domainOf), { names: ["one.example.com"], more: 0, removed: 0 });
  assert.deepEqual(people.websitesLine([id("a"), id("b"), id("c")], domainOf), { names: ["one.example.com", "two.example.com"], more: 1, removed: 0 });
  assert.deepEqual(people.websitesLine([id("a"), id("f")], domainOf), { names: ["one.example.com"], more: 0, removed: 1 });
});

test("a refused new login names the field to fix", () => {
  assert.equal(people.customerFieldFor(409, "HTTP 409"), "username");
  assert.equal(people.customerFieldFor(422, "not sent: no websites"), "websites");
  assert.equal(people.customerFieldFor(422, "HTTP 422"), undefined);
  assert.equal(people.customerFieldFor(503, "HTTP 503"), undefined);
});

test("a token's expiry reads in days", () => {
  const now = Date.parse("2026-12-01T12:00:00Z");
  assert.equal(people.expiryLine("2026-12-31T12:00:00Z", false, now), "Expires in 30 days");
  assert.equal(people.expiryLine("2026-12-02T13:00:00Z", false, now), "Expires in 1 day");
  assert.equal(people.expiryLine("2026-12-01T18:00:00Z", false, now), "Expires today");
  assert.equal(people.expiryLine("2026-11-01T12:00:00Z", true, now), "Expired");
});
