// The tools on a website panel's Overview (shell/tools.ts websiteToolTiles,
// websiteToolGroups), for a customer and for an admin, and what a customer's
// Home gives each website's row (shell/home-model.ts). The routes are the server's customer table
// (customer-routes.json) and each tab's own (lib/site-page.ts), so a tile
// that leads where a customer's session is refused fails here. Synthetic
// data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
// Icons come from lucide-react, which a data: module cannot load.
const noIcons = (source) => source.replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`);
const tools = await import(moduleURL(noIcons(read("../shell/tools.ts"))));
const pages = await import(moduleURL(noIcons(read("../shell/pages.ts"))));
const yourHostURL = moduleURL(read("./your-host.ts"));
// get-started.ts takes the installer's step and whether certificates are set up from dns-help.ts.
const dnsURL = moduleURL(read("./dns-help.ts").replace('"./your-host"', JSON.stringify(yourHostURL)));
const getStartedURL = moduleURL(read("./get-started.ts").replace('"./your-host"', JSON.stringify(yourHostURL)).replaceAll('"./dns-help"', JSON.stringify(dnsURL)));
const formatURL = moduleURL(read("./format.ts"));
const sitesURL = moduleURL(read("./sites-api.ts"));
const websitesURL = moduleURL(read("./websites-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)));
const siteToolsURL = moduleURL(read("./site-tools-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const backupsURL = moduleURL(read("./site-backups-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const sitePageURL = moduleURL(read("./site-page.ts")
  .replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-tools-api"', JSON.stringify(siteToolsURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)));
const sitePage = await import(sitePageURL);
// A customer's Home words a failed backup as website-view.ts does (backupNote).
const viewURL = moduleURL(read("./website-view.ts")
  .replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)).replaceAll('"./site-page"', JSON.stringify(sitePageURL)));
// The admin's Home folds in the server's checks (alerts-api.ts: a finding's words, order and fix).
const alertsURL = moduleURL(read("./alerts-api.ts"));
// A certificate not renewed in Domains and SSL's words; an old or missing backup in the Backups page's.
const backupStatusURL = moduleURL(read("./backup-status.ts").replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)).replaceAll('"./site-page"', JSON.stringify(sitePageURL)));
const view = await import(viewURL);
const home = await import(moduleURL(read("../shell/home-model.ts").replace('"../lib/get-started"', JSON.stringify(getStartedURL)).replace('"../lib/format"', JSON.stringify(formatURL))
  .replace('"../lib/site-page"', JSON.stringify(sitePageURL)).replace('"../lib/site-tools-api"', JSON.stringify(siteToolsURL)).replaceAll('"../lib/websites-api"', JSON.stringify(websitesURL))
  .replace('"../lib/your-host"', JSON.stringify(yourHostURL)).replace('"../lib/alerts-api"', JSON.stringify(alertsURL)).replace('"../lib/website-view"', JSON.stringify(viewURL))
  .replace('"../lib/dns-help"', JSON.stringify(dnsURL)).replace('"../lib/backup-status"', JSON.stringify(backupStatusURL)).replace('"../lib/site-backups-api"', JSON.stringify(backupsURL))));

// The server's customer table: the routes a customer's session carries.
const table = JSON.parse(read("./customer-routes.json"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
const can = (route) => customerRoutes.includes(route);
// The panel's rule for a page a customer may open (pages.ts customerPage): Home, Websites, Files, Account, and a website's own tabs.
const customerMayOpen = (path) => pages.visiblePages("customer").some((p) => p.path === path) || /^\/websites\/sites\/[a-f0-9]{32}(\/(domains|protection|email|files|databases|backups|cron|logs|settings))?$/.test(path);

const id = (n) => n.toString(16).padStart(32, "0");
const wordpress = (n, change = {}) => ({ account_id: id(n), kind: "wordpress", url: `https://site${n}.example.com/`, admin_url: `https://site${n}.example.com/wp-admin/`, state: "active", ...change });
const php = (n, change = {}) => wordpress(n, { kind: "php", admin_url: "", ...change });
// As WebsiteTools.tsx wires it: the pages the website's panel has for this
// login (website-view.ts websiteSections), each page's routes and segment
// from site-page.ts, Account's routes from pages.ts.
const input = (site, { can: may = can, admin = false, ...change } = {}) => {
  const sections = view.websiteSections(site.state, admin, undefined, may("GET /api/v1/websites/sites/{account_id}/php-settings"), admin);
  return { site, admin, can: may, opensTab: (tab) => sections.some((t) => t.id === tab) && sitePage.siteTab(tab).needs.every(may),
    accountNeeds: pages.pageById("account").needs ?? [], segment: (tab) => sitePage.siteTab(tab).segment, ...change };
};
const list = (site, change) => tools.websiteToolTiles(input(site, change));
const toolIds = (tiles) => tiles.map((t) => t.tool.id);
const admin = { admin: true, makes: true, can: () => true };

test("a customer's running WordPress website: its tools, each with where it goes", () => {
  const base = `/websites/sites/${id(1)}`;
  const tiles = list(wordpress(1));
  // The website itself and WordPress's admin are buttons at the top of the page.
  assert.deepEqual(tiles.map((t) => [t.tool.id, t.section ? `${t.href}#${t.section}` : t.href]), [
    ["files", `${base}/files`], ["sftp", `${base}/files#sftp-access`], ["git", `${base}/files#git`], ["backups", `${base}/backups`],
    ["domains", `${base}/domains#domain-list`], ["redirects", `${base}/domains#redirects`], ["certificate", `${base}/domains#certificate`], ["dns", `${base}/domains#dns`],
    ["protected-folders", `${base}/protection#protected-folders`], ["blocked-addresses", `${base}/protection#blocked-addresses`], ["malware-scan", `${base}/protection#malware-scan`],
    ["mailboxes", `${base}/email#email-mailboxes`], ["forwarders", `${base}/email#email-forwarders`], ["mail-records", `${base}/email#email-records`],
    ["databases", `${base}/databases`], ["database-users", `${base}/databases#database-users`], ["phpmyadmin", `${base}/databases#database-list`],
    ["wordpress-updates", `${base}#wordpress-updates`], ["php-settings", `${base}/settings#php-settings`],
    ["usage-history", `${base}#disk-traffic`], ["resource-use", `${base}#cpu-memory`], ["logs", `${base}/logs#access-log`], ["error-log", `${base}/logs#error-log`],
    ["cron", `${base}/cron`],
    ["account", "/account"],
  ]);
  for (const t of tiles) assert.equal(t.href, tools.toolHref(t.tool, wordpress(1), (tab) => sitePage.siteTab(tab).segment));
});

test("an admin has the host's own tools too, and not its own login among the website's", () => {
  const mine = toolIds(list(wordpress(1), admin));
  const customers = toolIds(list(wordpress(1)));
  assert.deepEqual(mine.filter((t) => !customers.includes(t)), ["test-copy", "php-version", "terminal", "plan", "limits", "note", "suspend"]);
  assert.deepEqual(customers.filter((t) => !mine.includes(t)), ["account"]);
  // An app in a container is for a PHP website, updates of WordPress for WordPress.
  const php2 = toolIds(list(php(2), admin));
  assert.ok(php2.includes("container") && !php2.includes("wordpress-updates"));
  assert.ok(!mine.includes("container"));
  // The Overview draws the updates only for a website that runs.
  assert.ok(!toolIds(list(wordpress(3, { state: "suspended" }), admin)).includes("wordpress-updates"));
  // A reseller that makes websites can make a test copy of a WordPress one that runs.
  assert.deepEqual(toolIds(list(wordpress(1), { makes: true })).filter((t) => !customers.includes(t)), ["test-copy"]);
  assert.deepEqual([php(2), wordpress(3, { state: "suspended" })].map((site) => toolIds(list(site, { makes: true })).includes("test-copy")), [false, false]);
});

test("the tools stand under their headings, and a heading with none is left out", () => {
  const groups = (site, change) => tools.websiteToolGroups(input(site, change)).map((g) => [g.id, g.tiles.length]);
  assert.deepEqual(groups(wordpress(1)), [["files", 4], ["domains", 7], ["email", 3], ["databases", 3], ["software", 3], ["statistics", 4], ["account", 1]]);
  assert.deepEqual(groups(wordpress(1), admin).map(([g]) => g), ["files", "domains", "email", "databases", "software", "statistics", "host"]);
  // Every tool shown is under exactly one heading.
  const tiles = list(wordpress(1), admin);
  assert.equal(tools.websiteToolGroups(input(wordpress(1), admin)).flatMap((g) => g.tiles).length, tiles.length);
});

test("the same tools but WordPress's updates for a PHP website and one that does not run; a partly deleted one has no hosting account", () => {
  const all = toolIds(list(wordpress(1))).filter((tool) => tool !== "wordpress-updates");
  assert.deepEqual(toolIds(list(php(2))), all);
  for (const state of ["suspended", "recovery_required", "moving"]) assert.deepEqual(toolIds(list(wordpress(3, { state }))), all, state);
  assert.deepEqual(toolIds(list(wordpress(5, { state: "partly_deleted" }))), ["account"]);
  assert.deepEqual(toolIds(list(wordpress(5, { state: "partly_deleted" }), admin)), []);
});

test("no tool leads where a customer's session is refused", () => {
  const sites = [wordpress(1), php(2), wordpress(3, { state: "suspended" }), wordpress(4, { state: "partly_deleted" })];
  const tiles = sites.flatMap((site) => list(site));
  assert.ok(tiles.length > 20);
  for (const tile of tiles) {
    assert.ok(customerMayOpen(tile.href), tile.href);
    const needs = tile.tool.target.kind === "tab" ? sitePage.siteTab(tile.tool.target.tab).needs : pages.pageById("account").needs;
    for (const route of needs) assert.ok(can(route), `${tile.tool.id}: ${route}`);
  }
  // A login whose session lacks a route loses the tools that need it.
  const without = (...routes) => (route) => can(route) && !routes.includes(route);
  assert.ok(!toolIds(list(wordpress(1), { can: without("GET /api/v1/websites/sites/{account_id}/files") })).includes("files"));
  assert.ok(!toolIds(list(wordpress(1), { can: without("GET /api/v1/session/passkey-login") })).includes("databases"));
  assert.ok(!toolIds(list(wordpress(1), { can: without("GET /api/v1/websites/sites/{account_id}/email") })).includes("mailboxes"));
  assert.ok(!toolIds(list(wordpress(1), { can: without("GET /api/v1/websites/sites/{account_id}/php-settings") })).includes("php-settings"));
  assert.ok(!toolIds(list(wordpress(1), { can: without("GET /api/v1/session") })).includes("account"));
  // A session with no routes at all: none.
  assert.deepEqual(toolIds(list(wordpress(1), { can: () => false })), []);
});

// The server's own table of the tool each route belongs to.
const routeTool = (() => {
  const go = (name) => readFileSync(new URL(`../../../internal/${name}`, import.meta.url), "utf8");
  const named = new Map([...go("plans/plans.go").matchAll(/^\t(Tool[A-Za-z]+)\s*= "([a-z_]+)"/gm)].map((m) => [m[1], m[2]]));
  return new Map([...go("api/plan_tools.go").matchAll(/^\t"([A-Z]+ [^"]+)":\s*(?:""|plans\.(Tool[A-Za-z]+)),$/gm)].map((m) => [m[1], m[2] ? named.get(m[2]) : ""]));
})();

test("a tool the website's plan leaves out is gone from its customer's Overview, and from nobody else's", () => {
  const plan = (...off) => toolIds(list(wordpress(1), { toolsOff: off }));
  const all = plan();
  assert.ok(routeTool.size > 50);
  // WordPress's own sign-in page stays for a plan without the panel's sign-in to
  // it, and its button is beside the website's name, not among the tools.
  const gone = { wordpress: [], wordpress_updates: ["wordpress-updates"], files: ["files", "sftp"], git: ["git"], backups: ["backups"], domains: ["redirects", "protected-folders", "blocked-addresses", "malware-scan"], dns: ["dns"], email: ["mailboxes", "forwarders", "mail-records"], databases: ["databases", "database-users", "phpmyadmin"], cron: ["cron"], logs: ["logs", "error-log"] };
  assert.deepEqual(Object.keys(gone).sort(), [...new Set(routeTool.values())].filter(Boolean).sort(), "every tool of the server's table");
  for (const [off, tiles] of Object.entries(gone)) assert.deepEqual(all.filter((tool) => !plan(off).includes(tool)), tiles, off);
  // Everything off: what is left reads only what every plan has. The
  // session's route list does not know the plan, so Settings still names
  // the routes of its Simple view.
  const left = list(wordpress(1), { toolsOff: Object.keys(gone) });
  assert.deepEqual(toolIds(left), ["domains", "certificate", "php-settings", "usage-history", "resource-use", "account"]);
  for (const tile of left.filter((t) => t.tool.target.kind === "tab" && t.tool.target.tab !== "settings")) {
    for (const route of sitePage.siteTab(tile.tool.target.tab).needs) assert.equal(routeTool.get(route), "", `${tile.tool.id}: ${route}`);
  }
  // A page the plan can take away is taken by the tool its own route has.
  for (const tab of sitePage.siteTabs.filter((t) => t.tools && t.id !== "backups")) {
    assert.ok(tab.tools.includes(routeTool.get(tab.needs[1])), tab.id);
  }
});

test("a customer's Home sends nobody to a page the plan leaves out", () => {
  const now = new Date("2026-12-01T12:00:00Z");
  const website = (off) => ({
    account_id: id(1), username: "site1", domain: "bakery.example.com", kind: "php", state: "active", https: { on: true, not_after: "2027-02-01T00:00:00Z" },
    php_version: "8.3", wordpress_version: "", url: "https://bakery.example.com/", admin_url: "", created_at: "2026-11-27T00:00:00Z", revision: 1, site_folder_changed: true, aliases: [], redirect_count: 0,
    usage: { disk_used_bytes: 9.9 * 1024 ** 3, disk_limit_bytes: 10 * 1024 ** 3, traffic_bytes: 0, traffic_month: "2026-12", traffic_complete: true }, plan: { name: "Starter", ...(off ? { tools_off: off } : {}) },
  });
  const pagesOf = (off) => { const m = home.customerHome({ websites: [website(off)], can, username: "bakery", now }); return { links: m.sites[0].links.map((l) => l.id), steps: m.attention.map((a) => a.action?.to ?? ""), words: JSON.stringify(m.attention) }; };
  const all = pagesOf();
  assert.deepEqual(all.links, ["files", "databases", "backups", "domains"]);
  assert.ok(all.steps.some((to) => to.endsWith("/files")));
  const less = pagesOf(["files", "backups"]);
  assert.deepEqual(less.links, ["databases", "domains"]);
  assert.ok(!less.steps.some((to) => /\/(files|backups)$/.test(to)), less.steps.join());
  assert.ok(!/Delete files|in Files/.test(less.words), less.words);
});

test("each website of a customer's Home carries what its row needs", () => {
  const now = new Date("2026-12-01T12:00:00Z");
  const website = (n, domain, change = {}) => ({
    account_id: id(n), username: `site${n}`, domain, kind: "wordpress", state: "active", https: { on: true, not_after: "2027-02-01T00:00:00Z" }, always_https: true,
    php_version: "8.3", wordpress_version: "6.9", url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-27T00:00:00Z", revision: 1,
    site_folder_changed: false, aliases: [], redirect_count: 0, ...change,
  });
  const m = home.customerHome({ websites: [website(1, "bakery.example.com"), website(2, "shop.example.com", { kind: "php", admin_url: "", wordpress_version: "", php_version: "8.2" }), website(3, "studio.example.com", { php_version: "" })], can, username: "bakery", now });
  assert.deepEqual(m.sites.map((s) => [s.domain, s.kind, s.php]), [["bakery.example.com", "WordPress", "8.3"], ["shop.example.com", "PHP", "8.2"], ["studio.example.com", "WordPress", undefined]]);
  assert.deepEqual(m.sites.map((s) => s.admin), ["https://bakery.example.com/wp-admin/", undefined, "https://studio.example.com/wp-admin/"]);
  // Each row opens its own website's panel.
  assert.deepEqual(m.sites.map((s) => s.to), [1, 2, 3].map((n) => `/websites/sites/${id(n)}`));
});
