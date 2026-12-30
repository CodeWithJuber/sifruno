// The tools on a customer's Home (shell/tools.ts customerToolList and the
// website the tools open; shell/home-model.ts gives each website what its
// row and the tools need). The routes are the server's customer table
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
const home = await import(moduleURL(read("../shell/home-model.ts").replace('"../lib/get-started"', JSON.stringify(getStartedURL)).replace('"../lib/format"', JSON.stringify(formatURL))
  .replace('"../lib/site-page"', JSON.stringify(sitePageURL)).replace('"../lib/site-tools-api"', JSON.stringify(siteToolsURL)).replaceAll('"../lib/websites-api"', JSON.stringify(websitesURL))
  .replace('"../lib/your-host"', JSON.stringify(yourHostURL)).replace('"../lib/alerts-api"', JSON.stringify(alertsURL)).replace('"../lib/website-view"', JSON.stringify(viewURL))
  .replace('"../lib/dns-help"', JSON.stringify(dnsURL)).replace('"../lib/backup-status"', JSON.stringify(backupStatusURL)).replace('"../lib/site-backups-api"', JSON.stringify(backupsURL))));

// The server's customer table: the routes a customer's session carries.
const table = JSON.parse(read("./customer-routes.json"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
const can = (route) => customerRoutes.includes(route);
// The panel's rule for a page a customer may open (pages.ts customerPage): Home, Websites, Files, Account, and a website's own tabs.
const customerMayOpen = (path) => pages.visiblePages("customer").some((p) => p.path === path) || /^\/websites\/sites\/[a-f0-9]{32}(\/(domains|files|databases|backups|cron|logs|settings))?$/.test(path);

const id = (n) => n.toString(16).padStart(32, "0");
const wordpress = (n, change = {}) => ({ account_id: id(n), kind: "wordpress", url: `https://site${n}.example.com/`, admin_url: `https://site${n}.example.com/wp-admin/`, state: "active", ...change });
const php = (n, change = {}) => wordpress(n, { kind: "php", admin_url: "", ...change });
// As CustomerHome.tsx wires it: each tab's routes and segment from site-page.ts, Account's routes from pages.ts.
const list = (site, change = {}) => tools.customerToolList({
  site, can, tabNeeds: (tab) => sitePage.siteTab(tab).needs, accountNeeds: pages.pageById("account").needs ?? [], segment: (tab) => sitePage.siteTab(tab).segment, ...change,
});
const toolIds = (tiles) => tiles.map((t) => t.tool.id);

test("one running WordPress website: its tools, each with where it goes", () => {
  const base = `/websites/sites/${id(1)}`;
  const tiles = list(wordpress(1));
  // The website itself and WordPress's admin are buttons on the website's own row.
  assert.deepEqual(tiles.map((t) => [t.tool.id, t.href]), [
    ["overview", base],
    ["files", `${base}/files`],
    ["databases", `${base}/databases`],
    ["domains", `${base}/domains`],
    ["backups", `${base}/backups`],
    ["cron", `${base}/cron`],
    ["logs", `${base}/logs`],
    ["account", "/account"],
  ]);
  for (const t of tiles) assert.equal(t.href, tools.toolHref(t.tool, wordpress(1), (tab) => sitePage.siteTab(tab).segment));
});

test("the same tools for a PHP website and one that does not run; a partly deleted one has no hosting account", () => {
  const all = toolIds(list(wordpress(1)));
  assert.deepEqual(toolIds(list(php(2))), all);
  for (const state of ["suspended", "recovery_required", "moving"]) assert.deepEqual(toolIds(list(wordpress(3, { state }))), all, state);
  assert.deepEqual(toolIds(list(wordpress(5, { state: "partly_deleted" }))), ["overview", "account"]);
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
  assert.ok(!toolIds(list(wordpress(1), { can: without("GET /api/v1/session") })).includes("account"));
  // A session with no routes at all: none.
  assert.deepEqual(toolIds(list(wordpress(1), { can: () => false })), []);
});

test("the website the tools open: the remembered pick while the login has it, else the first", () => {
  assert.equal(tools.workingSiteKey("bakery"), "sifruno-home-website:bakery");
  assert.notEqual(tools.workingSiteKey("bakery"), tools.workingSiteKey("studio"));
  const ids = [id(1), id(2), id(3)];
  assert.equal(tools.pickWorkingSite(ids, null), id(1));
  assert.equal(tools.pickWorkingSite(ids, id(2)), id(2));
  // A website the login no longer has, or a value that is not one of its ids.
  assert.equal(tools.pickWorkingSite(ids, id(9)), id(1));
  assert.equal(tools.pickWorkingSite(ids, ""), id(1));
  assert.equal(tools.pickWorkingSite([], id(1)), undefined);
});

test("each website of a customer's Home carries what its row and the tools need", () => {
  const now = new Date("2026-12-01T12:00:00Z");
  const website = (n, domain, change = {}) => ({
    account_id: id(n), username: `site${n}`, domain, kind: "wordpress", state: "active", https: { on: true, not_after: "2027-02-01T00:00:00Z" }, always_https: true,
    php_version: "8.3", wordpress_version: "6.9", url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-27T00:00:00Z", revision: 1,
    site_folder_changed: false, aliases: [], redirect_count: 0, ...change,
  });
  const m = home.customerHome({ websites: [website(1, "bakery.example.com"), website(2, "shop.example.com", { kind: "php", admin_url: "", wordpress_version: "", php_version: "8.2" }), website(3, "studio.example.com", { php_version: "" })], can, username: "bakery", now });
  assert.deepEqual(m.sites.map((s) => [s.domain, s.kind, s.php]), [["bakery.example.com", "WordPress", "8.3"], ["shop.example.com", "PHP", "8.2"], ["studio.example.com", "WordPress", undefined]]);
  assert.deepEqual(m.sites[1].toolSite, { account_id: id(2), kind: "php", url: "https://shop.example.com/", admin_url: "", state: "active" });
  // Picking another website changes where every tool of the website goes.
  const hrefs = (site) => list(site.toolSite).map((t) => t.href);
  assert.deepEqual(m.sites.map((s) => s.admin), ["https://bakery.example.com/wp-admin/", undefined, "https://studio.example.com/wp-admin/"]);
  assert.ok(hrefs(m.sites[1]).every((href) => !href.includes(id(1)) && !href.includes("bakery")));
  assert.ok(hrefs(m.sites[1]).includes(`/websites/sites/${id(2)}/files`));
});
