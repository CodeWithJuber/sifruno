// A customer's Home as a tools page (shell/tools.ts customerToolGrid and the
// website the tools open; shell/home-model.ts gives each website what its
// card and the tools need). The routes are the server's customer table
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
const customerMayOpen = (path) => pages.visiblePages(false, "customer").some((p) => p.path === path) || /^\/websites\/sites\/[a-f0-9]{32}(\/(domains|files|databases|backups|cron|logs|settings))?$/.test(path);

const id = (n) => n.toString(16).padStart(32, "0");
const wordpress = (n, change = {}) => ({ account_id: id(n), kind: "wordpress", url: `https://site${n}.example.com/`, admin_url: `https://site${n}.example.com/wp-admin/`, state: "active", ...change });
const php = (n, change = {}) => wordpress(n, { kind: "php", admin_url: "", ...change });
// As CustomerHome.tsx wires it: each tab's routes and segment from site-page.ts, Account's routes from pages.ts.
const grid = (site, change = {}) => tools.customerToolGrid({
  site, can, tabNeeds: (tab) => sitePage.siteTab(tab).needs, accountNeeds: pages.pageById("account").needs ?? [], segment: (tab) => sitePage.siteTab(tab).segment, ...change,
});
const flat = (groups) => groups.flatMap((g) => g.tiles.map((t) => [g.id, t.tool.id, t.href, t.external]));
const toolIds = (groups) => groups.flatMap((g) => g.tiles.map((t) => t.tool.id));

test("one running WordPress website: every tool in its group, each with where it goes", () => {
  const base = `/websites/sites/${id(1)}`;
  const groups = grid(wordpress(1));
  // The groups in the Home's order.
  assert.deepEqual(groups.map((g) => [g.id, g.label]), tools.toolGroups.map((g) => [g.id, g.label]));
  assert.deepEqual(flat(groups), [
    ["website", "visit", "https://site1.example.com/", true],
    ["website", "wordpress-admin", "https://site1.example.com/wp-admin/", true],
    ["website", "overview", base, false],
    ["files", "files", `${base}/files`, false],
    ["databases", "databases", `${base}/databases`, false],
    ["domains", "domains", `${base}/domains`, false],
    ["backups", "backups", `${base}/backups`, false],
    ["advanced", "cron", `${base}/cron`, false],
    ["advanced", "logs", `${base}/logs`, false],
    ["account", "account", "/account", false],
  ]);
  // Each tile is one of the contract's tools, as toolHref places it.
  for (const g of groups) for (const t of g.tiles) assert.equal(t.href, tools.toolHref(t.tool, wordpress(1), (tab) => sitePage.siteTab(tab).segment));
});

test("a PHP website has no WordPress admin; a website that does not run is not offered to visit", () => {
  assert.deepEqual(toolIds(grid(php(2))), ["visit", "overview", "files", "databases", "domains", "backups", "cron", "logs", "account"]);
  for (const state of ["suspended", "recovery_required", "moving"]) {
    const ids = toolIds(grid(wordpress(3, { state })));
    assert.ok(!ids.includes("visit") && !ids.includes("wordpress-admin"), state);
    assert.ok(ids.includes("files") && ids.includes("backups"), state);
  }
  // A website without an address of its own has no Visit tile either.
  assert.ok(!toolIds(grid(wordpress(4, { url: "" }))).includes("visit"));
  // A partly deleted website has no hosting account: its Overview, and the login's own Account.
  assert.deepEqual(toolIds(grid(wordpress(5, { state: "partly_deleted" }))), ["overview", "account"]);
});

test("search: every typed word, in any order, plurals too; groups with no match hide", () => {
  const site = wordpress(1);
  const shown = (query) => grid(site, { query }).map((g) => [g.id, g.tiles.map((t) => t.tool.id)]);
  assert.deepEqual(shown("ftp"), [["files", ["files"]]]);
  assert.deepEqual(shown("ssl"), [["domains", ["domains"]]]);
  assert.deepEqual(shown("SSL"), [["domains", ["domains"]]]);
  assert.deepEqual(shown("zzz"), []);
  assert.deepEqual(shown("phpmyadmin"), [["databases", ["databases"]]]);
  assert.deepEqual(shown("backups"), [["backups", ["backups"]]]);
  assert.deepEqual(shown("usage disk"), [["website", ["overview"]]]);
  assert.deepEqual(shown("wp admin"), [["website", ["wordpress-admin"]]]);
  assert.deepEqual(shown("  "), grid(site).map((g) => [g.id, g.tiles.map((t) => t.tool.id)]));
  // A PHP website's search does not bring WordPress admin back.
  assert.deepEqual(grid(php(2), { query: "wp-admin" }), []);
  // Words in any case; a word that is not there hides the tool.
  const tool = (key) => tools.customerTools.find((t) => t.id === key);
  assert.equal(tools.toolMatch(tool("files"), "upload FILES"), true);
  assert.equal(tools.toolMatch(tool("files"), "ftp zzz"), false);
});

test("no tile leads where a customer's session is refused", () => {
  const sites = [wordpress(1), php(2), wordpress(3, { state: "suspended" }), wordpress(4, { state: "partly_deleted" })];
  const tiles = sites.flatMap((site) => grid(site).flatMap((g) => g.tiles));
  assert.ok(tiles.length > 25);
  for (const tile of tiles) {
    if (tile.external) {
      assert.match(tile.href, /^https:\/\/site\d\.example\.com\//, tile.tool.id);
      continue;
    }
    assert.ok(customerMayOpen(tile.href), tile.href);
    const needs = tile.tool.target.kind === "tab" ? sitePage.siteTab(tile.tool.target.tab).needs : pages.pageById("account").needs;
    for (const route of needs) assert.ok(can(route), `${tile.tool.id}: ${route}`);
  }
  // A login whose session lacks a route loses the tiles that need it.
  const without = (...routes) => (route) => can(route) && !routes.includes(route);
  assert.ok(!toolIds(grid(wordpress(1), { can: without("GET /api/v1/websites/sites/{account_id}/files") })).includes("files"));
  assert.ok(!toolIds(grid(wordpress(1), { can: without("GET /api/v1/session/passkey-login") })).includes("databases"));
  assert.ok(!toolIds(grid(wordpress(1), { can: without("GET /api/v1/session") })).includes("account"));
  // A session with no routes at all: only the website itself and WordPress's admin, which leave the panel.
  assert.deepEqual(toolIds(grid(wordpress(1), { can: () => false })), ["visit", "wordpress-admin"]);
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

test("at most three cards, and the picked website always has one", () => {
  const sites = [1, 2, 3, 4, 5].map((n) => ({ id: id(n) }));
  const shown = (list, picked) => tools.shownCards(list, picked).map((s) => s.id);
  assert.equal(tools.cardLimit, 3);
  assert.deepEqual(shown(sites, id(1)), [id(1), id(2), id(3)]);
  assert.deepEqual(shown(sites, id(3)), [id(1), id(2), id(3)]);
  assert.deepEqual(shown(sites, id(5)), [id(1), id(2), id(5)]);
  assert.deepEqual(shown(sites, undefined), [id(1), id(2), id(3)]);
  assert.deepEqual(shown(sites.slice(0, 2), id(2)), [id(1), id(2)]);
  assert.deepEqual(shown(sites.slice(0, 1), id(1)), [id(1)]);
});

test("each website of a customer's Home carries what its card and the tools need", () => {
  const now = new Date("2026-12-01T12:00:00Z");
  const website = (n, domain, change = {}) => ({
    account_id: id(n), username: `site${n}`, domain, kind: "wordpress", state: "active", https: { on: true, not_after: "2027-02-01T00:00:00Z" }, always_https: true,
    php_version: "8.3", wordpress_version: "6.9", url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-27T00:00:00Z", revision: 1,
    site_folder_changed: false, aliases: [], redirect_count: 0, ...change,
  });
  const m = home.customerHome({ websites: [website(1, "bakery.example.com"), website(2, "shop.example.com", { kind: "php", admin_url: "", wordpress_version: "", php_version: "8.2" }), website(3, "studio.example.com", { php_version: "" })], can, username: "bakery", now });
  assert.deepEqual(m.sites.map((s) => [s.domain, s.kind, s.php]), [["bakery.example.com", "WordPress", "8.3"], ["shop.example.com", "PHP", "8.2"], ["studio.example.com", "WordPress", undefined]]);
  assert.deepEqual(m.sites[1].toolSite, { account_id: id(2), kind: "php", url: "https://shop.example.com/", admin_url: "", state: "active" });
  // Picking another card changes where every tile of the website goes.
  const hrefs = (site) => grid(site.toolSite).flatMap((g) => g.tiles.map((t) => t.href));
  assert.ok(hrefs(m.sites[0]).includes("https://bakery.example.com/wp-admin/"));
  assert.ok(hrefs(m.sites[1]).every((href) => !href.includes(id(1)) && !href.includes("bakery")));
  assert.ok(hrefs(m.sites[1]).includes(`/websites/sites/${id(2)}/files`));
});
