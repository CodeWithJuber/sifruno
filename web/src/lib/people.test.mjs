// The people screens' pure pieces, with synthetic values; no server or state access.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./people.ts", import.meta.url), "utf8");
const people = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);
const id = (letter) => letter.repeat(32);
// A stand-in for the panel's date formatter: the time to the minute.
const minute = (iso) => iso.slice(11, 16);

test("sessions are named this browser or when they signed in", () => {
  const names = people.sessionNames([
    { id: id("a"), created_at: "2026-12-01T10:00:00Z", current: true },
    { id: id("b"), created_at: "2026-12-01T11:11:00Z", current: false },
  ], minute);
  assert.equal(names.get(id("a")), "This browser");
  assert.equal(names.get(id("b")), "Signed in 11:11");
});

test("sessions whose times read the same are numbered, so their names differ", () => {
  const items = [
    { id: id("a"), created_at: "2026-12-01T10:00:00Z", current: true },
    { id: id("b"), created_at: "2026-12-01T11:11:05Z", current: false },
    { id: id("c"), created_at: "2026-12-01T11:11:40Z", current: false },
    { id: id("d"), created_at: "2026-12-01T12:30:00Z", current: false },
  ];
  const names = people.sessionNames(items, minute);
  assert.equal(names.get(id("b")), "Signed in 11:11 (1)");
  assert.equal(names.get(id("c")), "Signed in 11:11 (2)");
  assert.equal(names.get(id("d")), "Signed in 12:30");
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

test("the nightly backup time becomes the next instant, in any zone", () => {
  const now = Date.parse("2026-12-01T12:00:00Z");
  assert.equal(people.nightlyInstant("02:30", "UTC", now), Date.parse("2026-12-02T02:30:00Z"));
  assert.equal(people.nightlyInstant("23:30", "UTC", now), Date.parse("2026-12-01T23:30:00Z"));
  // Dubai is UTC+4 all year: 02:30 there is 22:30 UTC the day before.
  assert.equal(people.nightlyInstant("02:30", "Asia/Dubai", now), Date.parse("2026-12-01T22:30:00Z"));
  // New York on the day clocks go back (UTC-4 before 06:00 UTC, UTC-5 after).
  assert.equal(people.nightlyInstant("02:30", "America/New_York", Date.parse("2026-11-01T03:00:00Z")), Date.parse("2026-11-01T07:30:00Z"));
  assert.equal(people.nightlyInstant("2:30", "UTC", now), undefined);
  assert.equal(people.nightlyInstant("02:30", "Not/AZone", now), undefined);
});
