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

test("a change of customer gives the website before it takes it away, and keeps each login's other websites", () => {
  const had = new Set(["alice", "zoe"]);
  assert.deepEqual(owners.customerChanges(logins, siteA, had, new Set(["bob", "zoe"])), [
    { username: "bob", gets: true, websites: [siteA] },
    { username: "alice", gets: false, websites: [siteB] },
  ]);
  // Nothing changed in the dialog, nothing saved.
  assert.deepEqual(owners.customerChanges(logins, siteA, had, had), []);
  // A website given elsewhere meanwhile is not taken back by an untouched box.
  assert.deepEqual(owners.customerChanges(logins, siteA, new Set(["zoe"]), new Set(["zoe"])), []);
});

test("a login's only website, and a full login, cannot be changed from the website", () => {
  assert.equal(owners.fixedChoice(logins[0], siteA, 64), "only");
  assert.equal(owners.fixedChoice(logins[1], siteA, 64), "");
  assert.equal(owners.fixedChoice(logins[1], siteC, 2), "full");
  assert.equal(owners.fixedChoice(logins[2], siteA, 64), "");
});

test("the dialog keeps a failed save's words when it reads the logins again", () => {
  const dialog = readFileSync(new URL("../websites/ChangeCustomersDialog.tsx", import.meta.url), "utf8");
  const read = dialog.slice(dialog.indexOf("useEffect(() => {"), dialog.indexOf("}, [websiteId, attempt, settle]);"));
  assert.ok(read.includes("listCustomers("));
  // The read has its own error, so it neither ends nor replaces the save's.
  assert.doesNotMatch(read, /setProblem\(/);
  assert.match(read, /setUnread\(undefined\)/);
  assert.match(dialog, /\{!logins && unread && <ProblemAlert /);
  assert.match(dialog, /\{problem && <ProblemAlert /);
});
