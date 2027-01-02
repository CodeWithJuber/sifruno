// The Websites list's row menu for the admin (website-rows.ts): its entries
// by role, by customer and by state, in groups, and what a change does to
// the list. Synthetic websites and logins only; no server or browser.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./website-rows.ts", import.meta.url), "utf8");
const rows = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const id = (letter) => letter.repeat(32);
const site = (letter, extra = {}) => ({ account_id: id(letter), domain: `${letter}site.example.com`, kind: "wordpress", state: "active", url: `https://${letter}site.example.com/`, admin_url: `https://${letter}site.example.com/wp-admin/`, ...extra });
const admin = { restricted: false, viewAs: true, giveLogin: true, changeState: true, note: false };
const customer = { restricted: true, viewAs: false, giveLogin: false, changeState: false, note: false };
const whose = new Map([[id("a"), ["alice"]], [id("b"), ["alice", "bob"]]]);
const ids = (entries) => entries.map((e) => e.id);

test("a customer's menu only opens pages, as before", () => {
  assert.deepEqual(ids(rows.rowEntries(site("a"), customer, undefined)), ["open-site", "open-admin", "files", "backups"]);
  // Even with every route allowed, a restricted session gets none of the admin's entries.
  assert.deepEqual(ids(rows.rowEntries(site("a"), { ...admin, note: true, restricted: true }, whose)), ["open-site", "open-admin", "files", "backups"]);
  assert.equal(rows.rowGroups(rows.rowEntries(site("a"), customer, undefined)).length, 1);
});

test("a customer's menu leaves out what the website's plan leaves out; an admin's does not", () => {
  const plan = { name: "Starter", tools_off: ["files", "cron"] };
  assert.deepEqual(ids(rows.rowEntries(site("a", { plan }), customer, undefined)), ["open-site", "open-admin", "backups"]);
  assert.ok(ids(rows.rowEntries(site("a", { plan }), admin, whose)).includes("files"));
  assert.deepEqual(ids(rows.rowEntries(site("a", { plan: { name: "Starter" } }), customer, undefined)), ["open-site", "open-admin", "files", "backups"]);
});

test("the existing test ids stay on their entries", () => {
  const byId = Object.fromEntries(rows.rowEntries(site("a"), admin, whose).map((e) => [e.id, e]));
  assert.equal(byId["open-site"].testId, "open-site");
  assert.equal(byId["open-admin"].testId, "open-admin");
  assert.equal(byId["open-site"].href, "https://asite.example.com/");
});

test("View as customer: one login goes straight in, several open Customers filtered, none gives a login", () => {
  const one = rows.rowEntries(site("a"), admin, whose).find((e) => e.group === "Customer");
  assert.deepEqual({ label: one.label, viewAs: one.viewAs, to: one.to }, { label: "View as customer", viewAs: "alice", to: undefined });
  const several = rows.rowEntries(site("b"), admin, whose).find((e) => e.group === "Customer");
  assert.deepEqual({ label: several.label, to: several.to, search: several.search, viewAs: several.viewAs }, { label: "View as customer…", to: "/customers", search: { q: "bsite.example.com" }, viewAs: undefined });
  const none = rows.rowEntries(site("c"), admin, whose).find((e) => e.group === "Customer");
  assert.deepEqual({ label: none.label, to: none.to, search: none.search }, { label: "Give a customer a login", to: "/customers", search: { new: 1, website: id("c") } });
  // Not known yet (still read, or could not be read): Customers filtered on the website.
  const unknown = rows.rowEntries(site("c"), admin, undefined).find((e) => e.group === "Customer");
  assert.deepEqual(unknown.search, { q: "csite.example.com" });
  assert.deepEqual(rows.viewAsChoice(site("b"), whose), { kind: "several", count: 2 });
});

test("each entry needs its own route", () => {
  assert.equal(rows.rowEntries(site("a"), { ...admin, viewAs: false }, whose).some((e) => e.group === "Customer"), false);
  assert.equal(rows.rowEntries(site("c"), { ...admin, giveLogin: false }, whose).some((e) => e.group === "Customer"), false);
  assert.equal(rows.rowEntries(site("c"), { ...admin, viewAs: false }, whose).find((e) => e.group === "Customer").id, "give-login");
  assert.equal(rows.rowEntries(site("a"), { ...admin, changeState: false }, whose).some((e) => e.group === "Change"), false);
});

test("Suspend for a live website, Resume for a suspended one, neither while it needs a check or is partly deleted", () => {
  const change = (state) => rows.rowEntries(site("a", { state }), admin, whose).filter((e) => e.group === "Change").map((e) => [e.label, e.state]);
  assert.deepEqual(change("active"), [["Suspend…", "suspended"]]);
  assert.deepEqual(change("suspended"), [["Resume", "active"]]);
  assert.deepEqual(change("recovery_required"), []);
  assert.deepEqual(change("partly_deleted"), []);
  // A partly deleted website keeps View as customer.
  assert.deepEqual(ids(rows.rowEntries(site("a", { state: "partly_deleted" }), admin, whose)), ["view-as"]);
  // With no customer, it is not offered a new login: nothing is left to open.
  assert.deepEqual(ids(rows.rowEntries(site("c", { state: "partly_deleted" }), admin, whose)), []);
  assert.equal(rows.rowStateChange("active"), "suspend");
  assert.equal(rows.rowStateChange("unknown_word"), undefined);
});

test("an admin writes a note from the row, whatever the website's state", () => {
  const noting = { ...admin, note: true };
  const entry = (change) => rows.rowEntries(site("a", change), noting, whose).find((e) => e.id === "note");
  assert.deepEqual(entry({}), { id: "note", label: "Add a note…", group: "Change", note: true, testId: "row-note" });
  assert.equal(entry({ note: { text: "Ask first" } }).label, "Change the note…");
  for (const state of ["suspended", "recovery_required", "partly_deleted"]) assert.ok(entry({ state }), state);
  // Beside Suspend, and before it.
  assert.deepEqual(ids(rows.rowEntries(site("a"), noting, whose)).slice(-2), ["note", "suspend"]);
  // The answer of another change says whether there still is one.
  const note = { text: "Ask first" };
  assert.equal("note" in rows.replaceRow([{ ...site("a"), note }], site("a"))[0], false);
  assert.equal(rows.replaceRow([site("a")], { ...site("a"), note })[0].note, note);
});

test("the menu groups its entries: Open, Customer, Change", () => {
  assert.deepEqual(rows.rowGroups(rows.rowEntries(site("a"), admin, whose)).map((g) => [g.label, g.entries.length]), [["Open", 4], ["Customer", 1], ["Change", 1]]);
  assert.deepEqual(rows.rowGroups(rows.rowEntries(site("p", { kind: "php", admin_url: "" }), admin, whose)).map((g) => g.label), ["Open", "Customer", "Change"]);
  assert.deepEqual(rows.rowGroups([]), []);
});

test("a change becomes the row; the list's usage stays", () => {
  const usage = { disk_used_bytes: 1 };
  const list = [{ ...site("a"), revision: 3, usage }, { ...site("b"), revision: 9 }];
  const next = rows.replaceRow(list, { ...site("a"), state: "suspended", revision: 4 });
  assert.equal(next[0].state, "suspended");
  assert.equal(next[0].revision, 4);
  assert.equal(next[0].usage, usage);
  assert.equal(next[1], list[1]);
  assert.equal(list[0].state, "active");
});

test("the words a change says", () => {
  assert.equal(rows.stateDone("a.example.com", "suspended"), "a.example.com is suspended. Visitors see an error page.");
  assert.equal(rows.stateDone("a.example.com", "active"), "a.example.com is live again.");
  assert.equal(rows.stateDone("a.example.com", "suspended", "Invoice 1042 is unpaid"), "a.example.com is suspended. Visitors see an error page; its customer sees your reason.");
  assert.equal(rows.stateDone("a.example.com", "suspended", ""), "a.example.com is suspended. Visitors see an error page.");
  assert.equal(rows.stateFailed("suspended"), "The website was not suspended.");
  assert.equal(rows.stateFailed("active"), "The website was not resumed.");
  assert.equal(rows.viewAsFailed("alice"), "The panel could not open alice's view.");
  assert.equal(rows.rowProblemWhat("The website was not suspended.", "a.example.com", "suspended"), "a.example.com was not suspended.");
  assert.equal(rows.rowProblemWhat("The website was not resumed.", "a.example.com", "active"), "a.example.com was not resumed.");
  assert.equal(rows.rowProblemWhat("The panel could not confirm the change.", "a.example.com", "active"), "The panel could not confirm the change.");
});

// ---- Ctrl+K finds customer logins (shell/palette.ts) --------------------------------

const moduleURL = (text) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(text, { mode: "transform" })).toString("base64")}`;
const shellFile = (name) => readFileSync(new URL(`../shell/${name}`, import.meta.url), "utf8");
// Icons come from lucide-react, which a data: module cannot load.
const noIcons = (text) => text.replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`);
const pages = await import(moduleURL(noIcons(shellFile("pages.ts"))));
const toolsURL = moduleURL(noIcons(shellFile("tools.ts")));
const palette = await import(moduleURL(shellFile("palette.ts").replace('"./tools"', JSON.stringify(toolsURL))));

const bakery = { account_id: id("a"), domain: "bakery.example.com", aliases: [{ name: "www.bakery.example.com", https: "on" }] };
const shop = { account_id: id("b"), domain: "shop.example.com", aliases: [] };
const logins = [
  { username: "zoe", websites: [id("b")] },
  { username: "alice", websites: [id("a"), id("b")] },
  { username: "bob", websites: [] },
];
const adminGroups = (query, customers = logins) => paletteFor(query, customers);
const paletteFor = (query, customers) => palette.paletteGroups({ pages: pages.visiblePages("admin"), placeLabel: (p) => pages.pagePlace(p, "admin"),
  admin: true, signedIn: true, theme: "light", websites: [bakery, shop], services: [], query, customers });
const customersOf = (groups) => groups.find((g) => g.value === "Customers")?.items ?? [];

test("Ctrl+K finds a customer login by its username, and opens that customer's page", () => {
  const [alice] = customersOf(adminGroups("ali"));
  assert.deepEqual({ label: alice.label, hint: alice.hint, to: alice.to, toSearch: alice.toSearch }, { label: "alice · bakery.example.com and 1 more", hint: "Customer", to: "/customers/logins/alice", toSearch: undefined });
  assert.ok(palette.paletteMatch(alice.search, "ali"));
  assert.deepEqual(customersOf(adminGroups("bob")).map((c) => c.label), ["bob"]);
  // "alice customer" and "customer alice" find alice; the kind of thing alone finds no one.
  assert.deepEqual(customersOf(adminGroups("alice customer")).map((c) => c.id), ["customer-alice"]);
  assert.ok(palette.paletteMatch(customersOf(adminGroups("customer alice"))[0].search, "customer alice"));
  assert.deepEqual(customersOf(adminGroups("customers")), []);
});

test("Ctrl+K finds a customer login by the domains and aliases of its websites", () => {
  assert.deepEqual(customersOf(adminGroups("shop")).map((c) => c.id), ["customer-alice", "customer-zoe"]);
  assert.deepEqual(customersOf(adminGroups("www.bakery")).map((c) => c.id), ["customer-alice"]);
  assert.equal(customersOf(adminGroups("shop"))[1].label, "zoe · shop.example.com");
  // Every word must match: "zoe bakery" is no one.
  assert.deepEqual(customersOf(adminGroups("zoe bakery")), []);
  assert.deepEqual(customersOf(adminGroups("nobody.example.org")), []);
});

test("the Customers group comes after Websites, waits for something typed, and is the admin's only", () => {
  assert.deepEqual(adminGroups("").map((g) => g.value), ["Actions", "Pages"]);
  assert.deepEqual(adminGroups("shop").map((g) => g.value), ["Actions", "Websites", "Customers", "Pages"]);
  // Not read (left out, or failed): search still finds pages and websites.
  assert.deepEqual(paletteFor("shop", undefined).map((g) => g.value), ["Actions", "Websites", "Pages"]);
  assert.ok(paletteFor("backups", undefined).find((g) => g.value === "Pages").items.some((c) => c.to === "/server/backups"));
  const customerGroups = palette.paletteGroups({ pages: pages.visiblePages("customer"), placeLabel: (p) => pages.pagePlace(p, "customer"),
    admin: false, signedIn: true, theme: "light", websites: [bakery], services: [], query: "alice", customers: logins });
  assert.ok(!customerGroups.some((g) => g.value === "Customers"));
  // At most customerLimit, by username.
  const many = Array.from({ length: 30 }, (_, n) => ({ username: `user${String(n).padStart(2, "0")}`, websites: [id("a")] }));
  const found = customersOf(adminGroups("bakery", many));
  assert.equal(found.length, palette.customerLimit);
  assert.equal(found[0].id, "customer-user00");
});

test("a customer entry names the login's websites", () => {
  assert.equal(palette.customerCommandLabel("bob", []), "bob");
  assert.equal(palette.customerCommandLabel("zoe", ["shop.example.com"]), "zoe · shop.example.com");
  assert.equal(palette.customerCommandLabel("alice", ["a.example.com", "b.example.com", "c.example.com"]), "alice · a.example.com and 2 more");
});

test("a change's answer brings the reason into the row, and a resume takes it out", () => {
  const suspension = { reason: "Invoice 1042 is unpaid", suspended_at: "2026-12-11T09:30:00Z" };
  const list = [site("a"), site("b")];
  const suspended = rows.replaceRow(list, { ...site("a"), state: "suspended", revision: 4, suspension, suspension_warning: "x" });
  assert.deepEqual(suspended[0].suspension, suspension);
  assert.equal("suspension_warning" in suspended[0], false, "the warning belongs to the answer, not the row");
  const resumed = rows.replaceRow(suspended, { ...site("a"), state: "active", revision: 5 });
  assert.equal(resumed[0].state, "active");
  assert.equal("suspension" in resumed[0], false, "an old reason never stays on a live row");
  const onPlan = [{ ...site("a"), plan: { id: "p", name: "Large", standing: "same" }, plan_unknown: true }];
  const custom = rows.replaceRow(onPlan, { ...site("a"), revision: 5 })[0];
  assert.deepEqual(["plan" in custom, "plan_unknown" in custom], [false, false], "a website taken off its plan shows none");
  assert.equal(resumed[1], list[1]);
});
