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

test("the other admins a sign-out reaches are named once each", () => {
  const items = [{ username: "root", current: true }, { username: "root", current: false }, { username: "ravi", current: false }, { username: "asha", current: false }, { username: "ravi", current: false }, { current: false }];
  assert.deepEqual(people.otherAdmins(items), ["asha", "ravi"]);
  assert.deepEqual(people.otherAdmins(items.slice(0, 2)), []);
  // Signed in with the access key: every named admin is another person.
  assert.deepEqual(people.otherAdmins([{ current: true }, { username: "root", current: false }]), ["root"]);
  assert.deepEqual(people.otherAdmins([]), []);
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

// ---- The Customers list ---------------------------------------------------------

const gb = 1024 ** 3;
const listedSites = new Map([
  [id("a"), { account_id: id("a"), domain: "shop.example.com", state: "active", usage: { disk_used_bytes: 2 * gb } }],
  [id("b"), { account_id: id("b"), domain: "blog.example.com", state: "suspended", usage: { disk_used_bytes: gb } }],
  [id("c"), { account_id: id("c"), domain: "new.example.org", state: "active" }],
]);
const siteOf = (key) => listedSites.get(key);
const domainOf = (key) => listedSites.get(key)?.domain;
const logins = [
  { username: "alice", websites: [id("a"), id("b")] },
  { username: "bob", websites: [id("b")] },
  { username: "carol", websites: [id("c"), id("d")] },
  { username: "dave", websites: [] },
];

test("a login's websites are named, counted and their disk use added up", () => {
  assert.deepEqual(people.loginWebsites([id("a"), id("b")], siteOf), {
    sites: [{ id: id("b"), domain: "blog.example.com", state: "suspended" }, { id: id("a"), domain: "shop.example.com", state: "active" }],
    missing: 0, diskBytes: 3 * gb, diskReported: 2,
  });
});

test("a website that reports no disk use is not counted as zero", () => {
  const mixed = people.loginWebsites([id("a"), id("c")], siteOf);
  assert.equal(mixed.diskBytes, 2 * gb);
  assert.equal(mixed.diskReported, 1);
  assert.equal(mixed.sites.length, 2);
  const none = people.loginWebsites([id("c")], siteOf);
  assert.equal(none.diskReported, 0);
  assert.equal(none.diskBytes, 0);
});

test("websites the list does not have are counted, not named", () => {
  const partly = people.loginWebsites([id("c"), id("d")], siteOf);
  assert.deepEqual(partly.sites.map((site) => site.domain), ["new.example.org"]);
  assert.equal(partly.missing, 1);
  // The websites list could not be read: every website is missing, none is named.
  assert.deepEqual(people.loginWebsites([id("a"), id("b")], () => undefined), { sites: [], missing: 2, diskBytes: 0, diskReported: 0 });
  assert.deepEqual(people.loginWebsites([], siteOf), { sites: [], missing: 0, diskBytes: 0, diskReported: 0 });
});

test("a login's websites are changed without the ones no list shows", () => {
  const listed = [{ account_id: id("a") }, { account_id: id("b") }];
  assert.deepEqual(people.changeableWebsites([id("a"), id("d")], listed), [id("a")]);
  assert.deepEqual(people.changeableWebsites([id("d")], listed), []);
  // The websites list could not be read, so none can be called gone.
  assert.deepEqual(people.changeableWebsites([id("a"), id("d")], undefined), [id("a"), id("d")]);
});

test("the ones no list shows are sent with the ticked ones, so the server can drop them", () => {
  const listed = [{ account_id: id("a") }, { account_id: id("b") }, { account_id: id("c") }];
  // A reseller after its server was lost: d and e are gone, a and b are new.
  assert.deepEqual(people.websitesToSend([id("b"), id("a")], [id("d"), id("e")], listed, 64), [id("b"), id("a"), id("d"), id("e")]);
  // An unticked one that the list shows is taken away.
  assert.deepEqual(people.websitesToSend([id("b")], [id("a"), id("b"), id("d")], listed, 64), [id("b"), id("d")]);
  assert.deepEqual(people.websitesToSend([id("a")], [id("a"), id("b")], listed, 64), [id("a")]);
  // The list could not be read: what is ticked is every website it has.
  assert.deepEqual(people.websitesToSend([id("a"), id("d")], [id("a"), id("d")], undefined, 64), [id("a"), id("d")]);
  // No more than a login keeps, and never without a ticked one.
  assert.deepEqual(people.websitesToSend([id("a"), id("b")], [id("d"), id("e")], listed, 3), [id("a"), id("b"), id("d")]);
  assert.deepEqual(people.websitesToSend([id("a"), id("b")], [id("d")], listed, 1), [id("a"), id("b")]);
});

test("a count of websites is written out", () => {
  assert.equal(people.websitesCount(0), "0 websites");
  assert.equal(people.websitesCount(1), "1 website");
  assert.equal(people.websitesCount(12), "12 websites");
});

test("the line under a login's websites says how many and which need a look", () => {
  assert.equal(people.websitesSummary(people.loginWebsites([id("a")], siteOf), true), "1 website");
  assert.equal(people.websitesSummary(people.loginWebsites([id("a"), id("b")], siteOf), true), "2 websites · 1 suspended");
  assert.equal(people.websitesSummary(people.loginWebsites([id("c"), id("d")], siteOf), true), "1 website · 1 deleted");
  assert.equal(people.websitesSummary(people.loginWebsites([id("d")], siteOf), true), "No websites · 1 deleted");
  assert.equal(people.websitesSummary(people.loginWebsites([], siteOf), true), "No websites");
  const review = (key) => ({ account_id: key, domain: `${key[0]}.example.com`, state: "recovery_required" });
  assert.equal(people.websitesSummary(people.loginWebsites([id("a"), id("e")], (key) => key === id("e") ? review(key) : siteOf(key)), true), "2 websites · 1 needs attention");
  assert.equal(people.websitesSummary(people.loginWebsites([id("e"), id("f")], review), true), "2 websites · 2 need attention");
  // The websites list was not read: only the number given to the login is known.
  assert.equal(people.websitesSummary(people.loginWebsites([id("a"), id("b")], () => undefined), false), "2 websites, names not read");
  assert.equal(people.websitesSummary(people.loginWebsites([id("a"), id("b")], () => undefined), "reading"), "2 websites, reading names…");
  assert.equal(people.websitesSummary(people.loginWebsites([], () => undefined), false), "No websites");
});

test("disk use is a total, or says why there is none", () => {
  const format = (bytes) => `${bytes / gb} GB`;
  assert.deepEqual(people.loginDisk(people.loginWebsites([id("a"), id("b")], siteOf), true, format), { text: "3 GB", known: true, note: "" });
  assert.deepEqual(people.loginDisk(people.loginWebsites([id("a"), id("c")], siteOf), true, format), { text: "2 GB", known: true, note: "1 of 2 websites reported" });
  assert.deepEqual(people.loginDisk(people.loginWebsites([id("c")], siteOf), true, format), { text: "Not reported", known: false, note: "" });
  assert.deepEqual(people.loginDisk(people.loginWebsites([], siteOf), true, format), { text: "None", known: false, note: "" });
  assert.deepEqual(people.loginDisk(people.loginWebsites([id("a")], () => undefined), false, format), { text: "Not read", known: false, note: "" });
  assert.deepEqual(people.loginDisk(people.loginWebsites([id("a")], () => undefined), "reading", format), { text: "Reading…", known: false, note: "" });
});

test("the search text is read from the address", () => {
  assert.equal(people.searchFromAddress({}), "");
  assert.equal(people.searchFromAddress({ q: "alice" }), "alice");
  assert.equal(people.searchFromAddress({ q: 12 }), "12");
  assert.equal(people.searchFromAddress({ q: false }), "false");
  assert.equal(people.searchFromAddress({ q: ["alice"] }), "");
  assert.equal(people.searchFromAddress({ q: "x".repeat(300) }).length, 100);
});

test("a search finds a login by its username or by one of its websites", () => {
  const names = (found) => found.map((login) => login.username);
  assert.deepEqual(people.filterLogins(logins, "", domainOf), logins);
  assert.deepEqual(people.filterLogins(logins, "   ", domainOf), logins);
  assert.deepEqual(names(people.filterLogins(logins, "ALI", domainOf)), ["alice"]);
  assert.deepEqual(names(people.filterLogins(logins, "blog.example.com", domainOf)), ["alice", "bob"]);
  assert.deepEqual(names(people.filterLogins(logins, "example.org", domainOf)), ["carol"]);
  // Every word must be found.
  assert.deepEqual(names(people.filterLogins(logins, "alice shop", domainOf)), ["alice"]);
  assert.deepEqual(names(people.filterLogins(logins, "bob shop", domainOf)), []);
  // A website without a name (deleted since) matches nothing, also not an empty word.
  assert.deepEqual(names(people.filterLogins(logins, "dave", domainOf)), ["dave"]);
  assert.deepEqual(people.filterLogins(logins, "nobody", domainOf), []);
});

test("removing a login names the websites that would have no customer", () => {
  assert.deepEqual(people.onlyLoginOf("alice", logins), [id("a")]);
  assert.deepEqual(people.onlyLoginOf("bob", logins), []);
  assert.deepEqual(people.onlyLoginOf("carol", logins), [id("c"), id("d")]);
  assert.deepEqual(people.onlyLoginOf("dave", logins), []);
  assert.deepEqual(people.onlyLoginOf("nobody", logins), []);
});

test("before a login is removed, the dialog says whether its websites keep a customer", () => {
  assert.equal(people.unownedWords(0, 0), "");
  assert.equal(people.unownedWords(0, 1), "Another customer login can still open it.");
  assert.equal(people.unownedWords(0, 3), "Another customer login can still open each of them.");
  assert.equal(people.unownedWords(1, 1), "After this, no customer login can open it.");
  assert.equal(people.unownedWords(3, 3), "After this, no customer login can open any of them.");
  assert.equal(people.unownedWords(1, 3), "After this, no customer login can open 1 of them.");
  assert.equal(people.unownedWords(2, 3), "After this, no customer login can open 2 of them.");
});
