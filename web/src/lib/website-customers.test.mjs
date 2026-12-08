// Whose website is it, with synthetic logins; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./website-customers.ts", import.meta.url), "utf8");
const owners = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const siteA = "a".repeat(32);
const siteB = "b".repeat(32);
const siteC = "c".repeat(32);
const logins = [
  { username: "zoe", websites: [siteA] },
  { username: "alice", websites: [siteA, siteB] },
  { username: "bob", websites: [] },
];

test("lists a website's logins in name order", () => {
  assert.deepEqual(owners.loginsOfWebsite(logins, siteA), ["alice", "zoe"]);
  assert.deepEqual(owners.loginsOfWebsite(logins, siteB), ["alice"]);
  assert.deepEqual(owners.loginsOfWebsite(logins, siteC), []);
});

test("maps every website at once, and agrees with the single lookup", () => {
  const byWebsite = owners.loginsByWebsite(logins);
  assert.deepEqual([...byWebsite.keys()].sort(), [siteA, siteB]);
  for (const id of [siteA, siteB]) assert.deepEqual(byWebsite.get(id), owners.loginsOfWebsite(logins, id));
  assert.equal(byWebsite.get(siteC), undefined);
});

test("a login that names a website twice is listed once", () => {
  assert.deepEqual(owners.loginsByWebsite([{ username: "alice", websites: [siteA, siteA] }]).get(siteA), ["alice"]);
});

test("labels the Customer column", () => {
  assert.equal(owners.customerLabel([]), "No customer");
  assert.equal(owners.customerLabel(["alice"]), "alice");
  assert.equal(owners.customerLabel(["alice", "zoe"]), "alice and zoe");
  assert.equal(owners.customerLabel(["alice", "bob", "zoe"]), "alice and 2 more");
});
