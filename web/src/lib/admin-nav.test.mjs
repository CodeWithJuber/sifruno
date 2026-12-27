// The sidebar and search of batch ux-nav-search: the admin's menu under its
// headings with New website and Move a website here under Websites (and,
// since ux-batch-q, API tokens under Security and the server's Health under
// the Server heading), the field at the sidebar's top that filters it
// (shell/palette.ts menuView), where each page sits ("Server › Backups",
// shell/pages.ts pagePlace), and a customer's tools in search (palette.ts
// toolCommands). The admin's own website tools are palette.test.mjs.
// Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
// Icons come from lucide-react, which a data: module cannot load.
const noIcons = (source) => source.replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`);
const pages = await import(moduleURL(noIcons(read("../shell/pages.ts"))));
const toolsURL = moduleURL(noIcons(read("../shell/tools.ts")));
const tools = await import(toolsURL);
const palette = await import(moduleURL(read("../shell/palette.ts").replace('"./tools"', JSON.stringify(toolsURL))));
// Each website tab's address and the API routes it reads (site-page.ts).
const sitesURL = moduleURL(read("./sites-api.ts"));
const formatURL = moduleURL(read("./format.ts"));
const websitesURL = moduleURL(read("./websites-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)));
const siteToolsURL = moduleURL(read("./site-tools-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const backupsURL = moduleURL(read("./site-backups-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const sitePage = await import(moduleURL(read("./site-page.ts").replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-tools-api"', JSON.stringify(siteToolsURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL))));
// The routes a customer's session carries, from the server's table.
const table = JSON.parse(read("./customer-routes.json"));
const customerRoutes = new Set(Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route])));

const id = (digit) => digit.repeat(32);
const site = (digit, domain, change = {}) => ({ account_id: id(digit), domain, kind: "wordpress", state: "active", url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, ...change });
const segment = (tab) => sitePage.siteTab(tab).segment;
// As the shell decides it (AppShell.tsx): a tab tool opens when the session
// may read every route its tab reads; Password and security, the Account page's.
const opensFor = (can) => (tool) => tool.target.kind === "tab" ? sitePage.siteTab(tool.target.tab).needs.every(can)
  : tool.target.kind === "account" ? pages.pageById("account").needs.every(can) : true;
const customerAccess = { segment, opens: opensFor((route) => customerRoutes.has(route)) };

const adminMenu = (query) => {
  const menu = pages.sidebarMenu(false, "admin");
  return palette.menuView(pages.sidebarSections(false, "admin"), menu.more, (p) => pages.sidebarActions(p, false, "admin"), query);
};
const customerMenu = (query) => palette.menuView(pages.sidebarSections(false, "customer"), pages.sidebarMenu(false, "customer").more, (p) => pages.sidebarActions(p, false, "customer"), query);
const byIdOf = (commands) => Object.fromEntries(commands.map((c) => [c.id.replace(/^tool-/, ""), c]));
const shape = (view) => view.sections.map((s) => [s.label, s.entries.map((e) => [e.page.label, ...e.actions.map((a) => `› ${a.label}`)])]);

test("the admin's sidebar: Home, then three headings, New website and Move a website here under Websites, Admins and API tokens under Security", () => {
  // Under the Server heading the entry names its job, Health, not the
  // server again (ux-batch-q renamed it from "Server").
  assert.deepEqual(shape(adminMenu("")), [
    ["", [["Home"]]],
    ["Websites and customers", [["Websites", "› New website", "› Move a website here"], ["Files"], ["Customers", "› Plans"]]],
    ["Server", [["Backups"], ["Health"]]],
    ["This panel", [["Security", "› Admins", "› API tokens"], ["Settings"], ["Updates"]]],
  ]);
  // Admins and API tokens are reached from Security in the menu, light
  // themselves there, and are found by the filter under Security.
  assert.deepEqual(pages.sidebarActions(pages.pageById("security"), false, "admin").map((p) => p.path), ["/security/admins", "/security/api-tokens"]);
  assert.equal(pages.litEntry(pages.pageById("admins")), "admins");
  assert.equal(pages.litEntry(pages.pageById("api-tokens")), "api-tokens");
  assert.deepEqual(shape(adminMenu("token")), [["This panel", [["Security", "› API tokens"]]]]);
  assert.deepEqual(shape(adminMenu("api")), [["This panel", [["Security", "› API tokens"]]]]);
  // "server" still finds the server's own page in the menu, Health, after
  // moving a website here from another server.
  assert.deepEqual(shape(adminMenu("server")), [["Websites and customers", [["Websites", "› Move a website here"]]], ["Server", [["Health"]]]]);
  // No label in the admin's menu repeats the heading it sits under.
  for (const section of adminMenu("").sections) for (const entry of section.entries) assert.notEqual(entry.page.label, section.label, entry.page.id);
  // A customer's menu has neither job.
  assert.deepEqual(pages.sidebarActions(pages.pageById("security"), false, "customer"), []);
  assert.deepEqual(adminMenu("").more.map((p) => p.label), ["Activity", "Hosting accounts", "Static sites (old)", "Static site backups (old)"]);
  // A customer's menu stays short, with no heading and no jobs under Websites.
  assert.deepEqual(shape(customerMenu("")), [["", [["Home"], ["Websites"], ["Files"], ["Email"]]]]);
  // The public preview has neither job.
  assert.ok(palette.menuView(pages.sidebarSections(true, "admin"), [], (p) => pages.sidebarActions(p, true, "admin"), "").sections.every((s) => s.entries.every((e) => e.actions.length === 0)));
});

test("typing in the sidebar's field leaves only what matches, under its heading", () => {
  const back = adminMenu("back");
  assert.deepEqual(shape(back), [["Server", [["Backups"]]]]);
  assert.deepEqual(back.more.map((p) => p.label), ["Static site backups (old)"]);
  assert.equal(back.count, 2);
  // A job under Websites keeps Websites as its place, without counting it.
  const cpanel = adminMenu("cpanel");
  assert.deepEqual(shape(cpanel), [["Websites and customers", [["Websites", "› Move a website here"]]]]);
  assert.equal(cpanel.sections[0].entries[0].matched, false);
  assert.equal(cpanel.count, 1);
  // Search words, plurals and case count; the heading's own words do not.
  assert.deepEqual(shape(adminMenu("Customer logins")), [["Websites and customers", [["Customers"]]]]);
  assert.deepEqual(shape(adminMenu("disk")), [], "Storage is a tab of Server, not a menu entry");
  assert.deepEqual(shape(adminMenu("passkeys")), [["This panel", [["Security"]]]]);
  const none = adminMenu("zzz");
  assert.equal(none.count, 0);
  assert.deepEqual(none.sections, []);
  assert.deepEqual(none.more, []);
  // A customer's short menu has no Backups entry: its tool is found instead.
  assert.equal(customerMenu("back").count, 0);
  assert.ok(palette.toolCommands([site("a", "bakery.example.com")], customerAccess).filter((c) => palette.paletteMatch(c.search, "back")).every((c) => c.label === "Backups"));
});

test("search shows where each page sits in the sidebar", () => {
  const place = (pageId, role = "admin") => pages.pagePlace(pages.pageById(pageId), role);
  assert.equal(place("backup-storage"), "Server");
  assert.equal(place("storage"), "Server");
  // Health sits under the Server heading (ux-batch-q: it was "Server",
  // which said nothing under Server).
  assert.equal(place("server"), "Server");
  assert.equal(place("new-website"), "Websites and customers");
  assert.equal(place("api-tokens"), "This panel");
  assert.equal(place("hosting-accounts"), "More");
  assert.equal(place("home"), undefined);
  assert.equal(place("account"), undefined);
  assert.equal(place("files", "customer"), "Websites");
  assert.equal(place("home", "customer"), undefined);
});

test("a customer with one website: each tool opens its place for it", () => {
  const bakery = site("a", "bakery.example.com");
  const commands = palette.toolCommands([bakery], customerAccess);
  // A customer's login may open every tool the panel has (customer-routes.json),
  // and search also finds its website's PHP settings (ux-batch-q).
  assert.deepEqual(commands.map((c) => c.label), [...tools.customerTools.map((t) => t.label), "Deploy from Git", "PHP settings"]);
  assert.deepEqual([byIdOf(commands)["php-settings"].to, byIdOf(commands)["php-settings"].toHash], [`/websites/sites/${id("a")}/settings`, "php-settings"]);
  const byId = byIdOf(commands);
  assert.equal(byId.files.to, `/websites/sites/${id("a")}/files`);
  assert.equal(byId.overview.to, `/websites/sites/${id("a")}`);
  assert.equal(byId.domains.to, `/websites/sites/${id("a")}/domains`);
  assert.equal(byId.cron.to, `/websites/sites/${id("a")}/cron`);
  assert.equal(byId.account.to, "/account");
  // The website itself and WordPress's admin open outside the panel.
  assert.equal(byId.visit.href, bakery.url);
  assert.equal(byId.visit.to, undefined);
  assert.equal(byId["wordpress-admin"].href, bakery.admin_url);
  assert.ok(commands.every((c) => c.hint === "Tool"));
  // In Ctrl+K the tools lead, and "ftp" finds File manager first.
  const groups = palette.paletteGroups({ pages: pages.visiblePages(false, "customer"), placeLabel: (p) => pages.pagePlace(p, "customer"), admin: false, signedIn: true, theme: "light",
    websites: [bakery], services: [], query: "ftp", tools: customerAccess });
  assert.deepEqual(groups.map((g) => g.value), ["Tools", "Actions", "Pages"]);
  const first = (query) => groups.flatMap((g) => g.items).find((c) => palette.paletteMatch(c.search, query));
  assert.equal(first("ftp")?.label, "File manager");
  assert.equal(first("ssl")?.label, "Domains and SSL");
  assert.equal(first("phpmyadmin")?.label, "Databases");
  assert.equal(first("wp admin")?.label, "WordPress admin");
  // An admin's search has no Tools group until something is typed (its
  // websites' tools are palette.test.mjs).
  const admin = palette.paletteGroups({ pages: pages.visiblePages(false, "admin"), placeLabel: (p) => pages.pagePlace(p, "admin"), admin: true, signedIn: true, theme: "light", websites: [bakery], services: [] });
  assert.ok(!admin.some((g) => g.value === "Tools"));
  // "suspend" finds the job on Customers for an admin; a customer has no such action.
  const action = (list, query) => list.find((g) => g.value === "Actions")?.items.find((c) => palette.paletteMatch(c.search, query));
  assert.deepEqual([action(admin, "suspend")?.label, action(admin, "suspend")?.to], ["Suspend or resume a customer's websites", "/customers"]);
  assert.equal(action(admin, "unpaid")?.id, "customer-websites");
  // "back" stays the word for Backups: the first action it finds is the backups one.
  assert.equal(action(admin, "back")?.id, "backups");
  assert.equal(groups.flatMap((g) => g.items).find((c) => c.id === "customer-websites"), undefined);
});

test("several websites: File manager asks which, the other tools open the first website and name it", () => {
  const commands = palette.toolCommands([site("b", "shop.example.com", { kind: "php", admin_url: "" }), site("a", "bakery.example.com")], customerAccess);
  const byId = Object.fromEntries(commands.map((c) => [c.id.replace(/^tool-/, ""), c]));
  assert.equal(byId.files.to, "/websites/files");
  assert.equal(byId.files.label, "File manager");
  assert.equal(byId.databases.to, `/websites/sites/${id("a")}/databases`);
  assert.equal(byId.databases.label, "bakery.example.com › Databases");
  assert.match(byId.databases.search, /bakery\.example\.com/);
  assert.equal(byId.account.label, "Password and security");
});

test("a tool is left out where it has no place or the login may not open it", () => {
  // WordPress admin on a PHP website.
  const php = palette.toolCommands([site("c", "studio.example.com", { kind: "php", admin_url: "" })], customerAccess);
  assert.ok(!php.some((c) => c.id === "tool-wordpress-admin"));
  // A login that may not read the databases does not see Databases.
  const noDatabases = { segment, opens: opensFor((route) => customerRoutes.has(route) && !route.endsWith("/databases")) };
  assert.ok(!palette.toolCommands([site("a", "bakery.example.com")], noDatabases).some((c) => c.id === "tool-databases"));
  // A partly deleted website has no hosting account to open; with no other
  // website only the login's own Password and security is left.
  assert.deepEqual(palette.toolCommands([site("d", "old.example.com", { state: "partly_deleted" })], customerAccess).map((c) => c.id), ["tool-account"]);
  assert.deepEqual(palette.toolCommands([], customerAccess).map((c) => c.id), ["tool-account"]);
});

// A customer reads its own line under a page's heading: its websites, not
// every website on the server, and on Account where it is signed in. An
// admin's line is unchanged; a page without a customer's line gives both the
// same.
test("a customer reads its own line under Websites and Account", () => {
  const line = (id, role) => pages.pageSubtitle(pages.pageById(id), role);
  assert.equal(line("websites", "admin"), "The WordPress and PHP websites on this server.");
  assert.equal(line("websites", "customer"), "Your websites on this server.");
  assert.equal(line("account", "admin"), "Your password, authenticator app and passkeys.");
  assert.equal(line("account", "customer"), "Your password, authenticator app, passkeys and where you are signed in.");
  assert.equal(line("files", "customer"), line("files", "admin"));
  for (const page of pages.pages.filter(pages.customerPage)) {
    assert.doesNotMatch(line(page.id, "customer"), /\bthe (WordPress and PHP )?websites on this server\b/i, page.id);
  }
});

test("Servers is in an admin's menu only once another server is saved, and always in search", () => {
  const ids = (sections) => sections.flatMap((s) => s.pages.map((p) => p.id));
  assert.equal(ids(pages.sidebarSections(false, "admin")).includes("servers"), false);
  assert.equal(pages.sidebarSections(false, "admin", true).find((s) => s.id === "server").pages.some((p) => p.id === "servers"), true);
  assert.equal(pages.visiblePages(false, "admin").some((p) => p.id === "servers"), true);
  for (const role of ["customer", "reseller"]) {
    assert.equal(ids(pages.sidebarSections(false, role, true)).includes("servers"), false, role);
    assert.equal(pages.visiblePages(false, role).some((p) => p.id === "servers"), false, role);
  }
});
