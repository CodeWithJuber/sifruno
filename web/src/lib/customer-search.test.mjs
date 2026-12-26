// Finding a customer login by the name and contact email the admin keeps
// for it, in Customers' own filter and in Ctrl+K (shell/palette.ts), which
// share one rule. Synthetic logins and websites only; no server or browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (text) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(text, { mode: "transform" })).toString("base64")}`;
const shellFile = (name) => readFileSync(new URL(`../shell/${name}`, import.meta.url), "utf8");
// Icons come from lucide-react, which a data: module cannot load.
const noIcons = (text) => text.replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`);
const pages = await import(moduleURL(noIcons(shellFile("pages.ts"))));
const toolsURL = moduleURL(noIcons(shellFile("tools.ts")));
const palette = await import(moduleURL(shellFile("palette.ts").replace('"./tools"', JSON.stringify(toolsURL))));

const id = (letter) => letter.repeat(32);
const bakery = { account_id: id("a"), domain: "bakery.example.com", aliases: [{ name: "www.bakery.example.com", https: "on" }] };
const shop = { account_id: id("b"), domain: "shop.example.com", aliases: [] };
const domainOf = (accountId) => [bakery, shop].find((site) => site.account_id === accountId)?.domain;
const logins = [
  { username: "zoe", name: "Zoë Okafor", email: "zoe@shop.example.com", websites: [id("b")] },
  { username: "alice", name: "Alice Baker", email: "owner@bakery.example.com", websites: [id("a")] },
  { username: "amal", name: "أمل للتصميم", email: "hello@studio.example.net", websites: [] },
  // A login from before names and emails, and one with them cleared.
  { username: "bob", websites: [id("b")] },
  { username: "carol", name: "", email: "", websites: [] },
];
const names = (list) => list.map((login) => login.username);
const filter = (query) => names(palette.filterCustomers(logins, query, domainOf));

const groups = (query, customers = logins) => palette.paletteGroups({ pages: pages.visiblePages(false, "admin"), placeLabel: (p) => pages.pagePlace(p, "admin"),
  admin: true, signedIn: true, theme: "light", websites: [bakery, shop], services: [], query, customers });
const customersOf = (list) => list.find((g) => g.value === "Customers")?.items ?? [];
const found = (query) => customersOf(groups(query)).map((c) => c.id);

test("the texts a login is found by: username, name, email and website names, in lower case", () => {
  assert.deepEqual(palette.customerSearchFields(logins[1], ["bakery.example.com"]), ["alice", "alice baker", "owner@bakery.example.com", "bakery.example.com"]);
  // A login without them is found by its username and websites only; nothing empty is kept.
  assert.deepEqual(palette.customerSearchFields(logins[3], ["shop.example.com"]), ["bob", "shop.example.com"]);
  assert.deepEqual(palette.customerSearchFields(logins[4], [""]), ["carol"]);
  assert.ok(palette.customerMatches(["alice", "alice baker"], ["baker", "ali"]));
  assert.ok(!palette.customerMatches(["alice", "alice baker"], ["baker", "zoe"]));
  assert.ok(palette.customerMatches(["alice"], []));
});

test("Customers' filter finds a login by its name", () => {
  // "Okafor" is only in zoe's name, not in a username, email or website.
  assert.deepEqual(filter("Okafor"), ["zoe"]);
  assert.deepEqual(filter("zoë okafor"), ["zoe"]);
  assert.deepEqual(filter("  ZOË  "), ["zoe"]);
  assert.deepEqual(filter("للتصميم"), ["amal"]);
  // Every word must be found: a name and another login's website is no one.
  assert.deepEqual(filter("baker shop"), []);
});

test("Customers' filter finds a login by its contact email", () => {
  assert.deepEqual(filter("owner@bakery.example.com"), ["alice"]);
  assert.deepEqual(filter("owner@"), ["alice"]);
  assert.deepEqual(filter("studio.example.net"), ["amal"]);
  // "shop.example.com" is zoe's email domain and bob's and zoe's website.
  assert.deepEqual(filter("shop.example.com"), ["zoe", "bob"]);
});

test("Customers' filter still finds by username and website, and keeps the list's order", () => {
  assert.deepEqual(filter(""), names(logins));
  assert.deepEqual(filter("   "), names(logins));
  assert.deepEqual(filter("CAROL"), ["carol"]);
  assert.deepEqual(filter("bakery.example.com"), ["alice"]);
  assert.deepEqual(filter("nobody"), []);
  // It returns the logins themselves, so the rows keep every field.
  assert.equal(palette.filterCustomers(logins, "baker", domainOf)[0], logins[1]);
});

test("Ctrl+K finds a login by its name and shows the name in the result", () => {
  assert.deepEqual(found("okafor"), ["customer-zoe"]);
  assert.deepEqual(found("customer okafor"), ["customer-zoe"]);
  const [alice] = customersOf(groups("Alice Baker"));
  assert.equal(alice.label, "alice (⁨Alice Baker⁩) · bakery.example.com");
  assert.deepEqual(alice.toSearch, { q: "alice" });
  // The list filters again on the entry's words (paletteMatch): they hold the name.
  assert.ok(palette.paletteMatch(alice.search, "alice baker"));
  // A right-to-left name is isolated, so the label keeps its order.
  const [amal] = customersOf(groups("أمل"));
  assert.equal(amal.label, "amal (⁨أمل للتصميم⁩)");
  assert.ok(palette.paletteMatch(amal.search, "أمل"));
});

test("Ctrl+K finds a login by its contact email", () => {
  assert.deepEqual(found("owner@bakery"), ["customer-alice"]);
  assert.deepEqual(found("hello@studio.example.net"), ["customer-amal"]);
  const [zoe] = customersOf(groups("zoe@shop.example.com"));
  assert.ok(palette.paletteMatch(zoe.search, "zoe@shop.example.com"));
  // Its domain is also a website's: both logins on shop.example.com are found.
  assert.deepEqual(found("shop.example.com"), ["customer-bob", "customer-zoe"]);
});

test("a login without a name keeps the label it had", () => {
  const [bob] = customersOf(groups("bob"));
  assert.equal(bob.label, "bob · shop.example.com");
  assert.equal(palette.customerCommandLabel("carol", [], ""), "carol");
  assert.equal(palette.customerCommandLabel("alice", ["a.example.com", "b.example.com"], "Alice Baker"), "alice (⁨Alice Baker⁩) · a.example.com and 1 more");
  assert.equal(palette.isolate("x"), "⁨x⁩");
});

test("a customer's own search never lists logins, names or emails", () => {
  const customerGroups = palette.paletteGroups({ pages: pages.visiblePages(false, "customer"), placeLabel: (p) => pages.pagePlace(p, "customer"),
    admin: false, signedIn: true, theme: "light", websites: [bakery], services: [], query: "baker", customers: logins });
  assert.ok(!customerGroups.some((g) => g.value === "Customers"));
  assert.ok(!JSON.stringify(customerGroups).includes("Alice Baker"));
  assert.ok(!JSON.stringify(customerGroups).includes("owner@bakery.example.com"));
});

test("a reseller's username finds its customers too, in both searches", () => {
  const some = [{ username: "agency", websites: [id("a")], reseller: { customers: 3 } }, { username: "cafe", websites: [id("a")], reseller: null, under: "agency" }, { username: "dana", websites: [], reseller: null, under: "" }];
  const by = (query) => names(palette.filterCustomers(some, query, domainOf));
  assert.deepEqual(by("agency"), ["agency", "cafe"]);
  assert.deepEqual(by("reseller"), ["agency"]);
  assert.deepEqual(by("under agency"), ["cafe"]);
  assert.deepEqual(customersOf(groups("agency", some)).map((c) => c.id), ["customer-agency", "customer-cafe"]);
  // The list filters what it is given once more, on the same words.
  for (const c of customersOf(groups("agency", some))) assert.ok(palette.paletteMatch(c.search, "agency"), c.id);
});
