// The admin's search finds a website's tools (batch ux-batch-q): each
// website's tabs and the parts of its Settings page (shell/tools.ts
// adminWebsiteTools, shell/palette.ts adminToolCommands), ranked so a tool
// named by what is typed beats a page found only by its search words, while
// what people type for the panel's own pages still opens those first. Also
// the customer's search for its website's PHP settings, and the words for
// plans and packages. Synthetic data only.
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
const site = (digit, domain, change = {}) => ({ account_id: id(digit), domain, aliases: [{ name: `www.${domain}` }], kind: "wordpress", state: "active", url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, ...change });
const shop = site("a", "shop.example.com");
const bakery = site("b", "bakery.example.com", { kind: "php", admin_url: "" });
const oldblog = site("c", "oldblog.example.com", { state: "suspended" });
const gone = site("d", "gone.example.com", { state: "partly_deleted" });
const websites = [shop, bakery, oldblog, gone];
// The server's hosting services as the shell lists them (server-model.ts splitServices).
const services = [{ id: "crond.service", name: "crond.service", display_name: "Cron jobs (cron)" }, { id: "mariadb.service", name: "mariadb.service", display_name: "Databases (MariaDB)" }];

const adminInput = (query, list = websites) => ({ pages: pages.visiblePages("admin"), placeLabel: (p) => pages.pagePlace(p, "admin"), admin: true, signedIn: true, theme: "light", websites: list, services, query });
const adminGroups = (query, list) => palette.paletteGroups(adminInput(query, list));
// As the command palette shows them (CommandPalette.tsx): the groups in
// order, each item kept when paletteMatch matches; Enter opens the first.
const shown = (groups, query) => groups.flatMap((g) => g.items.filter((c) => palette.paletteMatch(c.search, query)).map((c) => ({ ...c, group: g.value })));
const first = (query, list) => shown(adminGroups(query, list), query)[0];
const place = (c) => c && `${c.to ?? c.href}${c.toHash ? `#${c.toHash}` : ""}`;
const tab = (site, segment, hash) => `/websites/sites/${site.account_id}${segment ? `/${segment}` : ""}${hash ? `#${hash}` : ""}`;

test("the admin's search finds a website's tools by the words people use, and Enter opens the website's tab", () => {
  for (const [query, label, to] of [
    ["bakery ssl", "bakery.example.com › HTTPS certificate", tab(bakery, "domains", "certificate")],
    ["bakery SSL", "bakery.example.com › HTTPS certificate", tab(bakery, "domains", "certificate")],
    ["dns records", "bakery.example.com › DNS records", tab(bakery, "domains", "dns")],
    ["bakery dns", "bakery.example.com › DNS records", tab(bakery, "domains", "dns")],
    // cPanel's names for them find them too.
    ["directory privacy", "bakery.example.com › Protected folders", tab(bakery, "protection", "protected-folders")],
    ["ip blocker", "bakery.example.com › Blocked addresses", tab(bakery, "protection", "blocked-addresses")],
    ["bakery virus scan", "bakery.example.com › Malware scan", tab(bakery, "protection", "malware-scan")],
    ["bakery certificate", "bakery.example.com › HTTPS certificate", tab(bakery, "domains", "certificate")],
    ["redirect", "bakery.example.com › Redirects", tab(bakery, "domains", "redirects")],
    ["bakery disk", "bakery.example.com › Disk and traffic", tab(bakery, "", "disk-traffic")],
    ["bakery bandwidth", "bakery.example.com › Disk and traffic", tab(bakery, "", "disk-traffic")],
    ["bakery disk space", "bakery.example.com › Plan and disk space", tab(bakery, "settings", "plan")],
    ["bakery memory", "bakery.example.com › CPU and memory", tab(bakery, "", "cpu-memory")],
    ["mailbox", "bakery.example.com › Mailboxes", tab(bakery, "email", "email-mailboxes")],
    ["limits", "bakery.example.com › Limits", tab(bakery, "settings", "limits")],
    ["php", "bakery.example.com › PHP version", tab(bakery, "settings", "php-version")],
    ["php settings", "bakery.example.com › PHP settings", tab(bakery, "settings", "php-settings")],
    ["upload size", "bakery.example.com › PHP settings", tab(bakery, "settings", "php-settings")],
    ["memory_limit", "bakery.example.com › PHP settings", tab(bakery, "settings", "php-settings")],
    ["cron", "bakery.example.com › Cron jobs", tab(bakery, "cron")],
    ["scheduled jobs", "bakery.example.com › Cron jobs", tab(bakery, "cron")],
    ["database", "bakery.example.com › Databases", tab(bakery, "databases")],
    ["databases", "bakery.example.com › Databases", tab(bakery, "databases")],
    ["phpmyadmin", "bakery.example.com › phpMyAdmin", tab(bakery, "databases", "database-list")],
    ["logs", "bakery.example.com › Access log", tab(bakery, "logs", "access-log")],
    ["error log", "bakery.example.com › Error log", tab(bakery, "logs", "error-log")],
    ["overview", "bakery.example.com › Overview", tab(bakery, "")],
    // A website's name and a tool's word, in any order.
    ["shop ssl", "shop.example.com › HTTPS certificate", tab(shop, "domains", "certificate")],
    ["ssl shop", "shop.example.com › HTTPS certificate", tab(shop, "domains", "certificate")],
    ["www.shop.example.com limits", "shop.example.com › Limits", tab(shop, "settings", "limits")],
    ["oldblog php settings", "oldblog.example.com › PHP settings", tab(oldblog, "settings", "php-settings")],
    ["shop cron", "shop.example.com › Cron jobs", tab(shop, "cron")],
  ]) {
    const found = first(query);
    assert.deepEqual([found?.group, found?.label, place(found)], ["Tools", label, to], query);
    assert.equal(found.hint, "Tool", query);
  }
});

test("a tool beats a page found only by its search words, and the server's services", () => {
  // "limits": before Settings › AI spending (its words hold "limit").
  const limits = shown(adminGroups("limits"), "limits");
  assert.ok(limits.findIndex((c) => c.label.endsWith("› Limits")) < limits.findIndex((c) => c.id === "settings-ai-spending"));
  assert.ok(limits.some((c) => c.id === "settings-ai-spending"), "AI spending is still listed");
  // "php": before New website, whose words hold "php".
  const php = shown(adminGroups("php"), "php");
  assert.ok(php.findIndex((c) => c.group === "Tools") < php.findIndex((c) => c.id === "new-website"));
  // "cron" and "database": before the server's services that run them.
  for (const query of ["cron", "database"]) {
    const list = shown(adminGroups(query), query);
    assert.ok(list.findIndex((c) => c.group === "Tools") < list.findIndex((c) => c.group === "Services"), query);
    assert.ok(list.some((c) => c.group === "Services"), `${query}: the service is still listed`);
  }
  // The groups' order when a tool leads, and when it does not.
  assert.deepEqual(adminGroups("redirect").map((g) => g.value), ["Tools", "Actions", "Pages", "Services"]);
  assert.deepEqual(adminGroups("disk").map((g) => g.value), ["Actions", "Pages", "Tools", "Services"]);
});

test("what people type for the panel's own pages still opens them first", () => {
  for (const [query, to] of [
    ["backup", "/server/backups"], ["backups", "/server/backups"], ["back", "/server/backups"], ["restore", "/server/backups"],
    ["dns", "/server/dns"], ["mail queue", "/server/mail-queue"], ["queue", "/server/mail-queue"], ["undelivered", "/server/mail-queue"], ["name servers", "/server/dns"],
    ["ssl", "/server/certificates"], ["SSL", "/server/certificates"], ["certificate", "/server/certificates"], ["autossl", "/server/certificates"],
    ["disk", "/server/storage"], ["disk usage", "/server/storage"], ["traffic", "/server/network"], ["memory", "/server"], ["cpu", "/server"], ["restart", "/server"], ["server logs", "/server/logs"],
    ["password", "/account"], ["admins", "/security/admins"], ["add an admin", "/security/admins"], ["api token", "/security/api-tokens"], ["token", "/security/api-tokens"], ["settings", "/settings#your-business"],
    ["new website", "/websites/new"], ["website", "/websites/new"], ["wordpress", "/websites/new"], ["move", "/websites/move"], ["cpanel", "/websites/move"],
    ["suspend", "/customers"], ["customer login", "/customers"], ["files", "/websites/files"], ["webhook", "/settings#alerts"], ["status", "/settings#status-page"], ["health", "/server"], ["customers may change", "/settings#customers-php"],
    ["bakery", tab(bakery, "")], ["bakery files", tab(bakery, "files")], ["bakery backups", tab(bakery, "backups")],
  ]) {
    assert.equal(place(first(query)), to, query);
  }
  // "status" is in the status page's name, and Server health comes after it.
  assert.ok(shown(adminGroups("status"), "status").some((c) => place(c) === "/server"));
  // The websites' own certificates are still listed under the page with all of them.
  for (const query of ["ssl", "certificate"]) assert.ok(shown(adminGroups(query), query).some((c) => c.label === "bakery.example.com › HTTPS certificate"), query);
  // "log" may become "login" or "logs" as it is typed: the login job first; "logs" opens a website's logs.
  assert.equal(first("log").id, "customer-login");
  assert.equal(first("logs").label, "bakery.example.com › Access log");
  assert.ok(shown(adminGroups("logs"), "logs").some((c) => place(c) === "/server/logs"), "the server's own are listed too");
  // "wordpress" alone may mean a new website; with "updates" it is a website's own.
  // Only a website that runs has them: oldblog is suspended.
  assert.deepEqual(shown(adminGroups("wordpress updates"), "wordpress updates").filter((c) => c.group === "Tools").map((c) => c.label), ["shop.example.com › WordPress updates"]);
  // "version" names a website's PHP version; "update" and "upgrade" stay with Updates.
  assert.equal(first("version").label, "bakery.example.com › PHP version");
  assert.equal(place(first("upgrade")), "/updates");
});

test("a website's tools wait for a word of their own, list at most toolLimit, and skip a partly deleted website", () => {
  // Nothing typed, or only a website's name: no tools (the Websites group lists the website).
  assert.ok(!adminGroups("").some((g) => g.value === "Tools"));
  assert.ok(!adminGroups("   ").some((g) => g.value === "Tools"));
  assert.ok(!adminGroups("shop").some((g) => g.value === "Tools"));
  assert.ok(!adminGroups("example.com").some((g) => g.value === "Tools"));
  // A partly deleted website has no hosting account: no tools, though Websites still finds it.
  assert.deepEqual(palette.adminToolCommands([gone], "gone ssl"), []);
  assert.ok(!adminGroups("gone ssl").some((g) => g.value === "Tools"));
  assert.ok(adminGroups("gone").find((g) => g.value === "Websites").items.some((c) => c.to === tab(gone, "")));
  // A customer's own tools are not the admin's: no Password and security, no website or WordPress admin to open.
  for (const query of ["password", "visit", "wp admin", "wordpress admin"]) {
    const labels = shown(adminGroups(query), query).filter((c) => c.group === "Tools").map((c) => c.label.split(" › ")[1]);
    assert.ok(!labels.some((label) => ["Visit website", "WordPress admin", "Password and security"].includes(label)), `${query}: ${labels}`);
  }
  // "visit" finds a website's visitor logs.
  assert.equal(first("visitors").label, "bakery.example.com › Access log");
  // 2000 websites: at most toolLimit, those named first, then by domain; quick enough for each key pressed.
  const lots = Array.from({ length: 2000 }, (_, n) => site("e", `site${String(n).padStart(4, "0")}.example.com`, { account_id: n.toString(16).padStart(32, "0") }));
  const started = performance.now();
  const ssl = adminGroups("ssl", lots).find((g) => g.value === "Tools").items;
  const took = performance.now() - started;
  assert.equal(palette.toolLimit, 8);
  assert.equal(ssl.length, palette.toolLimit);
  assert.deepEqual(ssl.map((c) => c.label.split(" › ")[0]), Array.from({ length: 8 }, (_, n) => `site000${n}.example.com`));
  assert.ok(took < 250, `a time limit that depends on how busy the machine is: ${took.toFixed(1)} ms`);
  // "limits": every website's Limits before any Overview or PHP settings
  // (whose words hold "limits" and "memory_limit").
  const limits = palette.adminToolCommands(websites, "limits");
  assert.deepEqual(limits.map((c) => c.label), ["bakery.example.com › Limits", "oldblog.example.com › Limits", "shop.example.com › Limits",
    "bakery.example.com › PHP settings", "bakery.example.com › Overview", "oldblog.example.com › PHP settings", "oldblog.example.com › Overview", "shop.example.com › PHP settings"]);
  // Each entry carries everything it was found by, so the palette's own filter keeps it.
  for (const query of ["ssl", "shop ssl", "upload size", "limits", "scheduled jobs"]) {
    for (const c of palette.adminToolCommands(websites, query)) assert.ok(palette.paletteMatch(c.search, query), `${query}: ${c.label}`);
  }
});

test("a website's Files or Backups is listed once, where it comes first", () => {
  const files = shown(adminGroups("bakery files"), "bakery files").filter((c) => place(c) === tab(bakery, "files"));
  assert.equal(files.length, 1);
  assert.equal(files[0].group, "Websites");
  // Words only the tool knows ("ftp") still find it.
  assert.equal(place(first("bakery ftp")), tab(bakery, "files"));
  const backups = shown(adminGroups("bakery restore"), "bakery restore").filter((c) => c.to === tab(bakery, "backups"));
  assert.equal(backups.length, 1);
});

test("every website tool opens a tab the website's page has, at a part that exists", () => {
  // tools.ts tabSegment is site-page.ts siteTab(tab).segment.
  for (const t of sitePage.siteTabs) assert.equal(tools.tabSegment(t.id), t.segment, t.id);
  // The parts' ids are the ones the Settings page gives them.
  assert.equal(tools.phpSettingsSection, /export const phpSettingsAnchor = "([^"]+)";/.exec(read("../websites/PhpSettingsSection.tsx"))?.[1]);
  assert.equal(tools.limitsSection, /export const limitsAnchor = "([^"]+)";/.exec(read("./site-limits.ts"))?.[1]);
  assert.equal(tools.gitSection, /export const gitAnchor = "([^"]+)";/.exec(read("../websites/SiteGit.tsx"))?.[1]);
  assert.equal(tools.containerSection, /export const containerAnchor = "([^"]+)";/.exec(read("../websites/ContainerSection.tsx"))?.[1]);
  const commands = palette.adminToolCommands([shop], "shop");
  assert.deepEqual(commands, [], "a website's name alone is no tool");
  const all = tools.adminWebsiteTools.flatMap((t) => palette.adminToolCommands([shop], `shop ${t.label}`).filter((c) => c.id === `tool-${shop.account_id}-${t.id}`));
  assert.deepEqual(all.map((c) => c.label.replace("shop.example.com › ", "")), ["File manager", "SFTP access", "Deploy from Git", "Backups", "Domains", "Redirects", "HTTPS certificate", "DNS records", "Protected folders", "Blocked addresses", "Malware scan", "Mailboxes", "Forwarders", "Mail DNS records",
    "Databases", "Database users", "phpMyAdmin", "WordPress updates", "Test copy", "PHP version", "PHP settings", "Disk and traffic", "CPU and memory", "Access log", "Error log", "Cron jobs", "Terminal", "Plan and disk space", "Limits", "Note", "Suspend or delete", "Overview"]);
  for (const c of all) {
    assert.match(c.to, /^\/websites\/sites\/a{32}(\/(domains|protection|files|databases|email|backups|cron|logs|terminal|settings))?$/, c.label);
    assert.equal(sitePage.tabFromPath(c.to) !== undefined, true, c.label);
    assert.equal(c.href, undefined, `${c.label} stays in the panel`);
  }
  // Every part a tool opens is an id on its page, written in the source that draws the page.
  const source = { files: ["../SiteFiles.tsx", "../websites/SiteGit.tsx"], domains: ["../SiteDomains.tsx", "../websites/DnsZoneSection.tsx"], databases: ["../SiteDatabases.tsx"], protection: ["../SiteProtection.tsx", "../websites/malware-scan.tsx"], overview: ["../WebsiteLayout.tsx"],
    settings: ["../WebsitesPage.tsx", "../websites/PhpSettingsSection.tsx", "../websites/ContainerSection.tsx", "./site-limits.ts"], email: ["../email/WebsiteEmailPanel.tsx", "../email/records.tsx"] };
  for (const t of tools.adminWebsiteTools.filter((t) => t.target.section && t.target.tab !== "logs")) {
    const text = source[t.target.tab].map(read).join("\n");
    assert.ok(text.includes(`"${t.target.section}"`), `${t.id}: no part ${t.target.section} on ${t.target.tab}`);
  }
  // The admin's tools are the website's pages and their parts.
  assert.deepEqual(tools.adminWebsiteTools.map((t) => t.id), ["files", "sftp", "git", "backups", "domains", "redirects", "certificate", "dns", "protected-folders", "blocked-addresses", "malware-scan", "mailboxes", "forwarders", "mail-records", "databases", "database-users", "phpmyadmin",
    "wordpress-updates", "test-copy", "php-version", "php-settings", "container", "usage-history", "resource-use", "logs", "error-log", "cron", "terminal", "plan", "limits", "note", "suspend", "overview"]);
  // An app in a container: for a PHP website, and not for the WordPress one above.
  assert.deepEqual(["bakery node", "bakery docker", "bakery app in a container"].map((q) => place(first(q))), Array(3).fill(tab(bakery, "settings", "container")));
  assert.deepEqual(palette.adminToolCommands([shop], "shop docker"), []);
});

test("Arabic is found without its hamza and vowel signs, and with them", () => {
  assert.equal(palette.paletteMatch("إنشاء موقع", "انشاء"), true);
  assert.equal(palette.paletteMatch("انشاء موقع", "إنشاء موقع"), true);
  assert.equal(palette.paletteMatch("استعادة نسخة", "استعاده نسخه"), true);
  assert.equal(palette.paletteMatch("الموزّعون", "الموزعون"), true);
  assert.equal(palette.paletteMatch("قواعد البيانات", "بريد"), false);
  assert.equal(palette.labelNames("إضافة مدير", "اضافة"), true);
});

test("labelNames: what is typed names a label's words, their singular, or their start", () => {
  assert.equal(palette.labelNames("bakery.example.com › Databases", "data"), true);
  assert.equal(palette.labelNames("bakery.example.com › Databases", "database"), true);
  assert.equal(palette.labelNames("bakery.example.com › Domains and SSL", "bakery ssl"), true);
  assert.equal(palette.labelNames("Set up or check backups", "backup"), true);
  assert.equal(palette.labelNames("Give a customer a login", "logs"), false);
  assert.equal(palette.labelNames("Give a customer a login", "log"), true);
  assert.equal(palette.labelNames("This panel › Settings", "limits"), false);
  assert.equal(palette.labelNames("anything", ""), false);
  // rankTools keeps each kind's own order.
  const list = [{ label: "Databases" }, { label: "PHP settings" }, { label: "Overview" }, { label: "PHP version" }];
  assert.deepEqual(palette.rankTools(list, "php").map((t) => t.label), ["PHP settings", "PHP version", "Databases", "Overview"]);
  assert.deepEqual(palette.rankTools(list, "").map((t) => t.label), list.map((t) => t.label));
});

// ---- The customer's search finds its website's PHP settings -----------------------

const segment = (t) => sitePage.siteTab(t).segment;
// As the shell decides it (AppShell.tsx): a tab tool opens when the session
// may read every route its tab reads.
const customerAccess = { segment, opens: (tool) => tool.target.kind === "tab" ? sitePage.siteTab(tool.target.tab).needs.every((r) => customerRoutes.has(r))
  : tool.target.kind === "account" ? pages.pageById("account").needs.every((r) => customerRoutes.has(r)) : true };
const customerGroups = (query, list) => palette.paletteGroups({ pages: pages.visiblePages("customer"), placeLabel: (p) => pages.pagePlace(p, "customer"), admin: false, signedIn: true, theme: "light",
  websites: list, services: [], query, tools: customerAccess });
const customerFirst = (query, list) => shown(customerGroups(query, list), query)[0];

test("a customer finds its website's PHP settings, read only, on the website's Settings page", () => {
  // The Settings page and the PHP settings it reads are open to a customer's session.
  for (const route of [...sitePage.siteTab("settings").needs, "GET /api/v1/websites/sites/{account_id}/php-settings"]) assert.ok(customerRoutes.has(route), route);
  assert.ok(customerRoutes.has("POST /api/v1/websites/sites/{account_id}/php-settings"), "a customer changes what an admin allows");
  assert.ok(!customerRoutes.has("GET /api/v1/websites/php-limits") && !customerRoutes.has("POST /api/v1/websites/php-limits"), "what is allowed stays an admin's");
  for (const query of ["php settings", "PHP settings", "upload size", "memory_limit", "upload_max_filesize", "php.ini", "php"]) {
    const found = customerFirst(query, [shop]);
    assert.deepEqual([found?.group, found?.label, place(found)], ["Tools", "PHP settings", tab(shop, "settings", "php-settings")], query);
  }
  // With several websites, the first by domain, named.
  const several = customerFirst("php settings", [shop, bakery]);
  assert.deepEqual([several.label, place(several)], ["bakery.example.com › PHP settings", tab(bakery, "settings", "php-settings")]);
  // What a customer found before stays: "ftp" is File manager; "phpmyadmin" and "ssl" have a tool of their own now.
  assert.equal(customerFirst("phpmyadmin", [shop]).label, "phpMyAdmin");
  assert.equal(customerFirst("ftp", [shop]).label, "File manager");
  assert.equal(customerFirst("ssl", [shop]).label, "HTTPS certificate");
  assert.equal(customerFirst("backups", [shop]).label, "Backups");
  // A customer's login has no PHP version or Limits to change: search does not offer them.
  const words = JSON.stringify(customerGroups("limits php version", [shop]));
  assert.ok(!words.includes("PHP version") && !words.includes("tool-limits"), words.slice(0, 200));
  // A partly deleted website has no Settings page to open.
  assert.ok(!palette.toolCommands([gone], customerAccess).some((c) => c.id === "tool-php-settings"));
});

test("a customer's search leaves out what the plan leaves out, or opens the first website that has it", () => {
  const less = { ...bakery, plan: { name: "Starter", tools_off: ["git", "files", "backups"] } };
  const access = { ...customerAccess, toolsOff: (site) => site.plan?.tools_off ?? [] };
  const find = (sites, tool) => palette.toolCommands(sites, access).find((c) => c.id === `tool-${tool}`);
  assert.equal(find([less], "git"), undefined);
  assert.equal(find([less], "files"), undefined);
  assert.ok(find([less], "databases"));
  assert.equal(place(find([less, shop], "backups")), tab(shop, "backups"));
  assert.equal(place(find([less, shop], "databases")), tab(bakery, "databases", "database-list").replace("#database-list", ""));
  // Files asks which website, and only tools that come with Files go there:
  // Git opens the website whose plan has it.
  const noGit = { ...bakery, plan: { name: "Starter", tools_off: ["git"] } }, noFiles = { ...shop, plan: { name: "Business", tools_off: ["files"] } };
  for (const tool of ["files", "sftp"]) assert.equal(place(find([noGit, noFiles], tool)), "/websites/files");
  const git = find([noGit, noFiles], "git");
  assert.ok(git.label.startsWith(shop.domain) && git.to.startsWith(`/websites/sites/${shop.account_id}/files`), JSON.stringify(git));
  // An admin in its own view has no such access, so every website has every tool.
  assert.ok(palette.adminToolCommands([less], "git").length > 0);
  // The websites' own entries too.
  const entries = (tools) => palette.paletteGroups({ pages: [], placeLabel: () => undefined, admin: false, signedIn: true, theme: "light", websites: [less], services: [], query: "bakery", tools }).flatMap((g) => g.items.map((c) => c.id));
  assert.ok(!entries(access).some((c) => /-(files|backups)$/.test(c)));
  assert.ok(entries({ ...access, toolsOff: undefined }).some((c) => c.endsWith("-files")));
  // The Files page lists websites: gone when it would list none.
  const pagesFor = (sites) => palette.paletteGroups({ pages: [{ id: "files", label: "Files", path: "/files" }, { id: "email", label: "Email", path: "/email" }], placeLabel: () => undefined, admin: false, signedIn: true, theme: "light", websites: sites, services: [], query: "", tools: access }).find((g) => g.value === "Pages").items.map((c) => c.id);
  assert.deepEqual(pagesFor([less]), ["page-email"]);
  assert.deepEqual(pagesFor([less, shop]), ["page-files", "page-email"]);
  assert.deepEqual(pagesFor([]), ["page-files", "page-email"]);
});

// ---- Plans and packages ------------------------------------------------------------

test("plans and packages: an admin finds Plans; a customer finds nothing and is told where its plan is", () => {
  for (const query of ["plan", "plans", "package", "packages", "hosting plan"]) {
    assert.match(shown(adminGroups(query), query).map((c) => c.label).join(), /Plans/, query);
    assert.deepEqual(shown(customerGroups(query, [shop]), query).map((c) => c.label), [], query);
    assert.equal(palette.asksForPlans(query), true, query);
  }
  for (const query of ["", "limits", "planet", "php", "explanation"]) assert.equal(palette.asksForPlans(query), false, query);
  const admin = palette.plansHelp(false, "");
  assert.match(admin, /Plans are under Customers, Plans\./);
  assert.match(admin, /Settings page, under Plan and limits/);
  assert.match(admin, /“limits”/);
  const customer = palette.plansHelp(true, "Only Example Hosting (your host) can change them.");
  assert.equal(customer, "Your website’s plan and limits are on its Overview. Only Example Hosting (your host) can change them.");
  assert.equal(palette.asksForPlans("change package"), true);
});

test("the tools' names keep the glossary's words", () => {
  for (const t of [...tools.adminWebsiteTools, ...tools.customerSearchTools]) {
    for (const text of [t.label, t.description]) {
      assert.doesNotMatch(text, /\bscheduled (jobs?|tasks?)\b/i, t.id);
      assert.doesNotMatch(text, /(?<!\bstatic[ -])\bsites?\b(?! title)/i, t.id);
    }
  }
});

test("the panel's own address is found by its words, and ssl or certificate still opens a website's Domains and SSL", () => {
  for (const query of ["panel address", "8443", "lets encrypt", "panel https"]) {
    const found = first(query);
    assert.deepEqual([found?.group, found?.label, place(found)], ["Settings", "Settings › Panel address", "/settings#panel-address"], query);
  }
  for (const query of ["ssl", "certificate", "tls"]) {
    assert.ok(!shown(adminGroups(query), query).some((c) => c.id === "settings-panel-address"), query);
  }
});

test("the admin's search suspends, resumes and views as, after the entries that only open something", () => {
  const acts = { viewAs: true, changeState: true };
  const customers = [{ username: "alice", websites: [shop.account_id] }];
  const found = (query, extra = { acts }) => shown(palette.paletteGroups({ ...adminInput(query), customers, ...extra }), query);
  // Typing a domain opens the website: a change is never the first entry.
  assert.equal(found("shop")[0].id, `site-${shop.account_id}`);
  assert.deepEqual(found("suspend shop")[0].act, { verb: "suspend", accountId: shop.account_id });
  assert.deepEqual(found("resume oldblog")[0].act, { verb: "resume", accountId: oldblog.account_id });
  assert.ok(!found("oldblog").some((c) => c.act?.verb === "suspend"), "a suspended website is not suspended again");
  assert.ok(!found("gone").some((c) => c.act), "a partly deleted website has no actions");
  assert.deepEqual(found("view as alice")[0].act, { verb: "view-as", username: "alice" });
  assert.equal(found("alice")[0].id, "customer-alice");
  assert.ok(found("alice").some((c) => c.id === "view-as-alice"));
  // Without the permission there is nothing to run.
  for (const query of ["suspend shop", "resume oldblog", "view as alice", "shop", "alice"]) assert.ok(!found(query, {}).some((c) => c.act), query);
  // "suspend" alone still leads to suspending a customer's websites.
  assert.equal(found("suspend")[0].to, "/customers");
});
