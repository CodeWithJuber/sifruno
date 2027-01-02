// Settings in sections (lib/settings-sections.ts): which sections a viewer
// gets, the section an address names, how the page moves there; and Ctrl+K
// finding each section for an admin and none for a customer
// (shell/palette.ts settingsCommands, the list in shell/tools.ts).
// Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
// Icons come from lucide-react, which a data: module cannot load.
const noIcons = (source) => source.replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`);
const toolsURL = moduleURL(noIcons(read("../shell/tools.ts")));
const sections = await import(moduleURL(read("./settings-sections.ts").replaceAll('"../shell/tools"', JSON.stringify(toolsURL))));
const palette = await import(moduleURL(read("../shell/palette.ts").replace('"./tools"', JSON.stringify(toolsURL))));
const pages = await import(moduleURL(noIcons(read("../shell/pages.ts"))));
const alertsRead = "GET /api/v1/alerts";
// The routes a customer's session carries, from the server's table.
const table = JSON.parse(read("./customer-routes.json"));
const customerRoutes = new Set(Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route])));

test("the page's sections, in its order, each with the id its address names and a heading", () => {
  assert.deepEqual(sections.settingsSections.map((s) => [s.id, s.label, s.heading]), [
    ["your-business", "Your business", "your-business-heading"],
    ["brand", "Brand customers see", "brand-heading"],
    ["customer-notice", "Notice to customers", "customer-notice-heading"],
    ["status-page", "Status page", "status-page-heading"],
    ["alerts", "Alerts", "alerts-heading"],
    ["tell-programs", "Tell other programs", "tell-programs-heading"],
    ["ai-help", "AI help", "ai-help-heading"],
    ["ai-assistants", "AI assistants", "ai-assistants-heading"],
    ["customers-php", "What customers may change", "customers-php-heading"],
    ["terminals", "Terminals on websites", "terminals-heading"],
    ["panel-address", "Panel address", "panel-address-heading"],
    ["ai-spending", "AI spending", "ai-spending-heading"],
    ["other-settings", "Other settings", "other-settings-heading"],
  ]);
  // Alerts reads the route the Alerts section reads (alerts-api.ts readRoute).
  assert.match(read("./alerts-api.ts"), new RegExp(`readRoute = "${alertsRead}"`));
  assert.equal(sections.sectionById("alerts").needs, alertsRead);
  assert.match(read("./webhooks-api.ts"), new RegExp(`readRoute = "${sections.sectionById("tell-programs").needs}"`));
  assert.match(read("./php-limits-api.ts"), new RegExp(`readRoute = "${sections.sectionById("customers-php").needs}"`));
  assert.match(read("./terminal-api.ts"), new RegExp(`readRoute = "${sections.sectionById("terminals").needs}"`));
  assert.match(read("./terminal-api.ts"), /terminalsSection = "terminals"/);
  assert.match(read("./assistants-api.ts"), new RegExp(`readRoute = "${sections.sectionById("ai-assistants").needs}"`));
});

test("which sections a viewer gets: Alerts only where its route is allowed", () => {
  assert.deepEqual(sections.sectionsFor(() => true).map((s) => s.id), ["your-business", "brand", "customer-notice", "status-page", "alerts", "tell-programs", "ai-help", "ai-assistants", "customers-php", "terminals", "panel-address", "ai-spending", "other-settings"]);
  assert.deepEqual(sections.sectionsFor((route) => customerRoutes.has(route)).map((s) => s.id), ["your-business", "ai-spending", "other-settings"]);
  assert.ok(!customerRoutes.has(alertsRead), "a customer's session (and an admin viewing as one) may not read alerts");
});

test("the section an address names: its hash; nothing else", () => {
  assert.equal(sections.sectionFrom("#alerts"), "alerts");
  assert.equal(sections.sectionFrom("alerts"), "alerts");
  assert.equal(sections.sectionFrom("ai-spending"), "ai-spending");
  for (const value of ["", "#", "Alerts", "#alerts ", "alerts#x", "#your-business-heading", "constructor", "__proto__", undefined, null, 3, ["alerts"], { alerts: 1 }]) {
    assert.equal(sections.sectionFrom(value), undefined, String(value));
  }
  // A long hostile value is not a section, at once.
  const started = Date.now();
  assert.equal(sections.sectionFrom(`#${"alerts".repeat(100000)}`), undefined);
  assert.equal(sections.sectionFrom("#".repeat(200000)), undefined);
  assert.ok(Date.now() - started < 500, "a time limit: depends on how busy the machine is");
});

test("moving to a section: at once for a reader who asked for less motion", () => {
  assert.equal(sections.scrollBehavior(true), "auto");
  assert.equal(sections.scrollBehavior(false), "smooth");
});

// As the command palette shows them (CommandPalette.tsx): the groups in
// order, each item kept when paletteMatch matches; Enter opens the first.
const firstFor = (input, query) => palette.paletteGroups({ ...input, query }).flatMap((g) => g.items).find((c) => palette.paletteMatch(c.search, query));
const admin = { pages: pages.visiblePages("admin"), placeLabel: (p) => pages.pagePlace(p, "admin"), admin: true, signedIn: true, theme: "light", websites: [], services: [] };
// A customer's login and an admin viewing as one: the shell gives both the customer's menu.
const customer = { pages: pages.visiblePages("customer"), placeLabel: (p) => pages.pagePlace(p, "customer"), admin: false, signedIn: true, theme: "light", websites: [], services: [] };

test("Ctrl+K: an admin finds each section by its words, and Enter opens Settings there", () => {
  for (const [query, section] of [["Alerts", "alerts"], ["Webhook", "alerts"], ["Your business", "your-business"], ["Support email", "your-business"], ["AI spending", "ai-spending"],
    ["alert settings", "alerts"], ["business name", "your-business"], ["phone", "your-business"], ["notifications", "alerts"], ["MCP", "ai-assistants"], ["assistant", "ai-assistants"],
    ["tell other programs", "tell-programs"], ["events", "tell-programs"], ["automation", "tell-programs"]]) {
    const first = firstFor(admin, query);
    assert.deepEqual(first && { id: first.id, to: first.to, toHash: first.toHash, toSearch: first.toSearch }, { id: `settings-${section}`, to: "/settings", toHash: section, toSearch: undefined }, query);
    assert.equal(first.hint, "Settings");
  }
  assert.equal(firstFor(admin, "alerts").label, "Settings › Alerts");
  // The section list waits for something typed, and lists only what matches.
  assert.ok(!palette.paletteGroups({ ...admin, query: "" }).some((g) => g.value === "Settings"));
  assert.deepEqual(palette.paletteGroups({ ...admin, query: "webhook" }).find((g) => g.value === "Settings").items.map((c) => c.id), ["settings-alerts", "settings-tell-programs"]);
  assert.ok(!palette.paletteGroups({ ...admin, query: "shop" }).some((g) => g.value === "Settings"));
  // What people type for other screens still finds those first.
  for (const [query, to] of [["disk", "/server/storage"], ["password", "/account"], ["backup", "/server/backups"], ["api token", "/security/api-tokens"], ["settings", "/settings"]]) {
    assert.equal(firstFor(admin, query)?.to, to, query);
  }
  assert.equal(firstFor(admin, "settings").toHash, "your-business", "the first part of Settings, which is its top");
});

test("Ctrl+K: a customer, and an admin viewing as one, find no part of Settings", () => {
  for (const query of ["Alerts", "Webhook", "Your business", "Support email", "AI spending", "settings"]) {
    const found = palette.paletteGroups({ ...customer, query }).flatMap((g) => g.items).filter((c) => palette.paletteMatch(c.search, query));
    assert.ok(!found.some((c) => c.to === "/settings" || c.id.startsWith("settings-")), `${query}: ${found.map((c) => c.id).join(", ")}`);
  }
  // An admin's menu without the Settings page gets no entry either.
  const noSettings = { ...admin, pages: admin.pages.filter((p) => p.id !== "settings") };
  assert.equal(firstFor(noSettings, "webhook"), undefined);
});
