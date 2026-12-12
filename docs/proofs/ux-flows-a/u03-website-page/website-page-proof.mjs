// Browser proof for unit u03-website-page (batch ux-flows-a): one website's
// page and its tabs, as the admin and as a customer, for a running and a
// suspended website.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/*-api.ts, auth-api.ts). No panel server, no root broker and
// no dev VM are involved. Nothing here is a secret: the session token is 43
// letters "c", the ids are one repeated hex digit, the names are example.com.
//
//   node website-page-proof.mjs <origin> <out-dir> <customer-routes.json>
//
// A restricted session (a customer, or an admin viewing as one) is refused
// every route the server's customer table (customer-routes.json) does not
// open to customers, as the real server would, and each refusal is counted.
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

// Playwright is installed globally in this container (NODE_PATH); nothing is installed for this proof.
// A bare `import { chromium } from "playwright"` fails here (ERR_MODULE_NOT_FOUND: ESM
// does not read NODE_PATH), so the same global copy is loaded through require.
const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node website-page-proof.mjs <origin> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });

// ---- The server's customer table ---------------------------------------------

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((route) => customerMay(table[route]));
const customerAllows = (who, route) => customerMay(table[route]) && who.routes?.includes(route);
const phpRead = "GET /api/v1/websites/sites/{account_id}/php-settings";
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
// The table's name for a request ("GET /api/v1/websites/sites/{account_id}"), or undefined.
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data ----------------------------------------------------------

const now = new Date();
const at = (hours) => new Date(now.getTime() + hours * 3600 * 1000).toISOString();
const second = (iso) => `${iso.slice(0, 19)}Z`;
const gib = 1024 ** 3, mib = 1024 ** 2;
const id = (digit) => digit.repeat(32);
const month = now.toISOString().slice(0, 7);
const usageAt = (percent, limit = 5 * gib) => ({ disk_used_bytes: Math.round(limit * percent / 100), disk_limit_bytes: limit, traffic_month: month, traffic_bytes: Math.round(3.4 * gib), traffic_complete: true });

const website = (digit, username, domain, change = {}) => ({
  account_id: id(digit), username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: at(-24 * 36), revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: usageAt(88),
  aliases: [{ name: `www.${domain}`, https: "on" }], redirect_count: 1, ...change,
});
// The running website: disk at 88% of its limit. The suspended one: a PHP website.
const bakery = website("a", "bakery", "bakery.example.com");
const shop = website("b", "shop", "shop.example.com", { kind: "php", state: "suspended", wordpress_version: "", admin_url: "", usage: { ...usageAt(15, 2 * gib), traffic_bytes: 12 * mib } });
const detail = (site) => ({ ...site, quota_mib: site.usage.disk_limit_bytes / mib, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [{ from: "/old-page", to: `https://${site.domain}/new-page`, status: 301 }] });

const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "bakery", role: "customer", routes: customerRoutes });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "bakery", routes: customerRoutes });
const restricted = (who) => who.role === "customer" || Boolean(who.view_as);

const login = (username, websites, change = {}) => ({ username, websites, disabled: false, setup: "done", setup_expires_at: null, created_at: at(-24 * 11), ...change });
const customerLists = {
  one: { items: [login("bakery", [id("a"), id("b")]), login("garden", [id("c")])], capacity: 500 },
  two: { items: [login("bakery", [id("a"), id("b")]), login("studio", [id("a")], { disabled: true }), login("garden", [id("c")])], capacity: 500 },
  none: { items: [login("garden", [id("c")])], capacity: 500 },
};

const snapshotId = "d".repeat(64);
const backupsOf = (site, kind) => {
  const base = { configured: true, ready: true, domain: site.domain, revision: site.revision, nightly_at: "02:30", timezone: "UTC", running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "" };
  if (kind === "not-configured") return { ...base, configured: false };
  if (kind === "not-ready") return { ...base, ready: false };
  return { ...base,
    last_backup: { kind: "backup", status: "succeeded", started_at: at(-8), finished_at: at(-7.98), actor: "scheduler", snapshot: snapshotId, message: "The website and its databases were backed up." },
    snapshots: [{ id: snapshotId, time: at(-8), bytes: 50 * mib, files: 1830, databases: site.kind === "wordpress" ? [`${site.username}_wp`] : [] }] };
};
const exportNone = { state: "none", step: "", bytes: 0, name: "", databases: [], certificate: false, has_certificate: true };
const folderOf = (path) => ({ path, skipped: 0, truncated: false, entries: path === ""
  ? [{ name: "public_html", type: "folder", size: 0, mode: "0755", modified: at(-30) }, { name: "logs", type: "folder", size: 0, mode: "0750", modified: at(-30) }]
  : [{ name: "wp-content", type: "folder", size: 0, mode: "0755", modified: at(-30) }, { name: "index.php", type: "file", size: 405, mode: "0644", modified: at(-30), version: "0123456789abcdef" }, { name: "wp-config.php", type: "file", size: 3120, mode: "0640", modified: at(-30), version: "fedcba9876543210" }] });
const sftpOf = (site) => ({ host: "panel.example.com", port: 22, username: site.username, folder: "public_html", keys: [], max_keys: 10, revision: site.revision, state: site.state });
const databasesOf = (site) => site.kind === "wordpress"
  ? { databases: [{ name: `${site.username}_wp`, users: [`${site.username}_wp`] }], users: [{ name: `${site.username}_wp` }] }
  : { databases: [{ name: `${site.username}_shop`, users: [`${site.username}_app`] }], users: [{ name: `${site.username}_app` }] };
const cronOf = (site) => ({ jobs: [{ schedule: "*/5 * * * *", command: "php ~/public_html/wp-cron.php > /dev/null 2>&1", next_run: second(at(0.05)) }], max_jobs: 50, server_time: second(at(0)), revision: site.revision, state: site.state });
const logOf = (kind) => ({ kind, lines: kind === "access" ? ['203.0.113.7 - - [08/Dec/2026:09:58:01 +0000] "GET / HTTP/1.1" 200 5120'] : [], truncated: false, missing: false, size_bytes: kind === "access" ? 2048 : 0 });

const serverReport = {
  sampled_at: now.toISOString(), os: "linux", arch: "amd64",
  collector: { name: "synthetic", version: "1", interval_seconds: 5, history_limit: 120, status: "available", reasons: [] },
  cpu: { available: true, reason: "", usage_percent: 12, logical_cores: 4, physical_cores: 2, model: "Synthetic CPU" },
  memory: { available: true, reason: "", total_bytes: 8 * gib, used_bytes: 3 * gib, available_bytes: 5 * gib, used_percent: 37.5 },
  storage: { available: true, reason: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40,
    disks: [{ available: true, reason: "", id: "disk-1", label: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40 }] },
  uptime: { available: true, reason: "", seconds: 864000 },
  network: { available: true, reason: "", bytes_received: 1e9, bytes_sent: 2e9, rx_bytes_per_second: 1000, tx_bytes_per_second: 2000 },
  history: [],
};
const servicesReport = { sampled_at: now.toISOString(), available: true, reason: "", manager: "systemd", truncated: false,
  items: [{ id: "lshttpd.service", name: "lshttpd.service", display_name: "lshttpd.service", status: "running", start_type: "automatic" }] };
const platformReport = { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] };
const backupStorage = { ready: true, public_key: "", configured: true, target: null, password_saved: true, nightly_at: "02:30", timezone: "UTC", last_drill: null, last_prune: null };
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };

// ---- Answering the API --------------------------------------------------------

// One world per browser page: who is signed in and what the server answers.
function world(who, change = {}) {
  return { who, sites: { [bakery.account_id]: bakery, [shop.account_id]: shop }, customers: "one", backups: "ok", unavailable: [], viewAs: "ok", requests: [], refused: [], unanswered: [], ...change };
}

async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    const entry = { method, path, name, access: name ? table[name] : undefined, headers: request.headers(), body: request.postData() };
    w.requests.push(entry);
    const json = (status, body) => route.fulfill({ status, contentType: "application/json", headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    // HTTP 503 with no explanation from the server: a proxy's error page.
    const unavailable = () => route.fulfill({ status: 503, contentType: "text/html", body: "<html><body>Service Unavailable</body></html>" });
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (restricted(w.who) && !customerAllows(w.who, name)) { w.refused.push(entry); return json(403, refusal); }
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, { name: "", email: "", phone: "", url: "", revision: 1 });
    if (path === "/api/v1/session/customers" && method === "GET") return w.customers === "unavailable" ? unavailable() : json(200, customerLists[w.customers]);
    if (path === "/api/v1/session/view-as" && method === "POST") {
      if (w.viewAs === "refuse") return json(409, { error: "customer_login_off", detail: "This customer login is turned off, so the panel cannot be viewed as it." });
      w.who = viewAsSession;
      return json(200, viewAsSession);
    }
    if (path === "/api/v1/platform") return json(200, platformReport);
    if (path === "/api/v1/server") return json(200, serverReport);
    if (path === "/api/v1/services") return json(200, servicesReport);
    if (path === "/api/v1/websites/backup-storage" && method === "GET") return json(200, backupStorage);
    if (path === "/api/v1/websites/php-versions" && method === "GET") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: Object.values(w.sites) });
    const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})(\/.*)?$/.exec(path);
    const site = m ? w.sites[m[1]] : undefined;
    if (site && method === "GET") {
      const rest = m[2] ?? "";
      if (w.unavailable.includes(rest)) return unavailable();
      if (rest === "") return json(200, detail(site));
      if (rest === "/usage") return json(200, site.usage);
      if (rest === "/php-settings") return json(200, {
        account_id: site.account_id, revision: site.revision, memory_limit_max: `${site.limits.memory_mib}M`,
        editable: ["memory_limit", "upload_max_filesize", "post_max_size", "max_execution_time", "max_input_time", "max_input_vars"],
        settings: [{ name: "memory_limit", value: "256M", source: "panel", locked: false }],
      });
      if (rest === "/backups") return json(200, backupsOf(site, w.backups));
      if (rest === "/backups/export") return json(200, exportNone);
      if (rest === "/files") return json(200, folderOf(url.searchParams.get("path") ?? ""));
      if (rest === "/sftp-keys") return json(200, sftpOf(site));
      if (rest === "/databases") return json(200, databasesOf(site));
      if (rest === "/cron") return json(200, cronOf(site));
      if (rest === "/logs/access" || rest === "/logs/error") return json(200, logOf(rest.slice(6)));
    }
    w.unanswered.push(`${method} ${path}`);
    return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." });
  });
}

// ---- Checks --------------------------------------------------------------------

const checks = [];
const transcript = [];
const say = (line) => { console.log(line); transcript.push(line); };
const check = (name, ok, detail = "") => { checks.push({ name, ok: Boolean(ok), detail }); say(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
// The page-wide test above misses words that cross a card's edge while staying
// inside the window. This one: no visible element on the website's page reaches
// past either side of the card (section or header) it is in, unless a scroller of its own
// (a wide table) holds it.
const spills = (page) => page.evaluate(() => {
  const out = [];
  const root = document.querySelector('[data-testid="website-page"]');
  if (!root) return ["no website page"];
  for (const el of root.querySelectorAll("*")) {
    const card = el.parentElement?.closest("section, header");
    if (!card || !root.contains(card)) continue;
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    const style = getComputedStyle(el);
    // Visually hidden helpers (sr-only text, Base UI's hidden form inputs) are clipped out of view.
    if ((style.position === "absolute" || style.position === "fixed") && (style.clipPath !== "none" || style.clip !== "auto")) continue;
    let held = false;
    for (let a = el.parentElement; a && a !== card; a = a.parentElement) {
      if (/(auto|scroll|hidden|clip)/.test(getComputedStyle(a).overflowX)) { held = true; break; }
    }
    if (held) continue;
    const c = card.getBoundingClientRect();
    if (r.right > c.right + 1 || r.left < c.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} "${(el.textContent ?? "").trim().slice(0, 40)}" ${Math.round(r.left)}-${Math.round(r.right)} outside ${Math.round(c.left)}-${Math.round(c.right)}`);
  }
  return out;
});
const textOf = async (page, selector) => { const l = page.locator(selector).first(); return (await l.count()) ? (await l.innerText()).replace(/\s+/g, " ").trim() : ""; };
const count = (page, selector) => page.locator(selector).count();
const tid = (name) => `[data-testid="${name}"]`;

// Words that belong under "Technical details" or are not the glossary's.
const internalWords = /account service|\bbroker\b|\brestic\b|scheduled jobs?|Last jobs|whoever runs this server|\bPHP site\b|\bOpen site\b|\(no quota\)/i;
// Steps that send the reader to a screen or a job only an admin has.
const adminSteps = /in its Settings tab|Its Settings tab says|Hosting accounts, under Advanced|Run the installer|install\.sh|Sifruno service|check the database server|server's log|server's load|Check that Sifruno is running|Set up backup storage|Check that the backup storage answers/;

// Website Settings is for reading that website's PHP settings, never the server's.
function customerCanOpen(href, w) {
  let url;
  try { url = new URL(href, origin); } catch { return false; }
  if (url.origin !== origin) return url.protocol === "https:" || url.protocol === "http:" || url.protocol === "mailto:";
  const p = url.pathname.replace(/\/+$/, "") || "/";
  if (p.startsWith("/api/")) return customerAllows(w.who, routeOf("GET", p));
  const settings = /^\/websites\/sites\/([0-9a-f]{32})\/settings$/.exec(p);
  if (settings) {
    if (url.hash && url.hash !== "#php-settings") return false;
    const site = w.sites[settings[1]];
    return Boolean(site && site.state !== "partly_deleted" && customerAllows(w.who, phpRead));
  }
  // /email: the Email page, in a customer's menu since ux-customer-help.
  if (p === "/" || p === "/websites" || p === "/websites/files" || p === "/account" || p === "/email") return true;
  return /^\/websites\/sites\/[0-9a-f]{32}(\/(domains|files|databases|backups|cron|logs))?$/.test(p);
}
// Resolve fragment-only links against the current tab, except the shell's skip link.
const anchors = (page) => page.evaluate(() => Array.from(document.querySelectorAll('a[href]:not(.skip-link[href="#panel-main"])'), (a) => a.href));
const forbiddenLinks = async (page, w) => (await anchors(page)).filter((href) => !customerCanOpen(href, w));

function checkCustomerRequests(w, label) {
  // AppShell waits for the session, even on loopback. No restricted view reads server metrics.
  const refused = [...new Set(w.refused.map((r) => `${r.method} ${r.path}`))];
  check(`${label}: no request the customer table refuses`, refused.length === 0, refused.join(", "));
}

async function checkCustomerSettings(page, requests, site, label, canRead) {
  const host = await textOf(page, tid("site-settings-none"));
  check(`${label}: only the host can change the PHP version, suspend or delete`, host === "Only your host can change the PHP version, suspend or delete this website.", host);
  const controls = page.getByTestId("site-settings").locator("form, button, input, select, textarea, [role=button]");
  const adminSections = ["site-actions", "site-disk", "site-limits", "site-manage"].map(tid).join(", ");
  check(`${label}: no PHP edits, disk or limit changes, suspend, resume or delete controls`, (await controls.count()) === 0 && (await count(page, adminSections)) === 0);
  check(`${label}: no writes`, requests.every((r) => r.method === "GET" || r.method === "HEAD"));
  const reads = requests.filter((r) => r.name === phpRead);
  if (!canRead) {
    check(`${label}: no PHP settings shown or requested`, (await count(page, tid("php-settings"))) === 0 && reads.length === 0);
    return;
  }
  const memory = `${tid("php-setting-row")}[data-name="memory_limit"] ${tid("php-setting-value")}`;
  check(`${label}: reads only this website's PHP settings`, reads.length > 0 && reads.every((r) => r.path === `/api/v1/websites/sites/${site.account_id}/php-settings`));
  check(`${label}: shows the saved PHP memory limit read-only`, (await count(page, `#php-settings${tid("php-settings")}[data-mode="read"]`)) === 1 && (await textOf(page, memory)) === "256M");
  check(`${label}: says who can change the PHP settings`, (await textOf(page, tid("php-settings-host"))) === "Only your host can change these.");
}

async function checkCustomerBackups(page, label) {
  const host = await textOf(page, tid("backups-host-only"));
  check(`${label}: says only the host can restore or run a backup`, host === "Only your host can restore a backup or run one now.", host);
  check(`${label}: the customer can ask the host to restore the snapshot`, await page.getByTestId("ask-restore").isVisible());
  const actions = ["back-up-now", "restore-snapshot", "drill-now", "go-backup-storage"].map(tid).join(", ");
  check(`${label}: no admin controls to back up, restore, test a restore or set up storage`, (await count(page, actions)) === 0);
}

const tabs = [
  { id: "overview", segment: "", ready: `${tid("website-overview")} ${tid("usage-disk")}` },
  { id: "domains", segment: "/domains", ready: `${tid("site-domains")} ${tid("domains-list")}` },
  { id: "files", segment: "/files", ready: `${tid("site-files")} ${tid("files-table")}, ${tid("site-files")} ${tid("files-problem")}` },
  { id: "databases", segment: "/databases", ready: `${tid("site-databases")} ${tid("databases-list")}, ${tid("site-databases")} ${tid("databases-problem")}` },
  { id: "backups", segment: "/backups", ready: `${tid("site-backups")} ${tid("backup-status")}, ${tid("site-backups")} ${tid("backups-not-configured")}, ${tid("site-backups")} ${tid("backups-not-ready")}` },
  { id: "cron", segment: "/cron", ready: `${tid("site-cron")} ${tid("cron-table")}` },
  { id: "logs", segment: "/logs", ready: `${tid("site-logs")} ${tid("log-summary")}, ${tid("site-logs")} ${tid("log-lines")}` },
  { id: "settings", segment: "/settings", ready: `${tid("site-settings")} ${tid("php-settings-list")}` },
];
const tabById = (tabId) => tabs.find((t) => t.id === tabId);

async function open(page, site, tabId, ready) {
  const tab = tabById(tabId);
  await page.goto(`${origin}/websites/sites/${site.account_id}${tab.segment}`, { waitUntil: "domcontentloaded" });
  await page.locator(ready ?? tab.ready).first().waitFor({ state: "visible", timeout: 20000 });
  await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
  await page.waitForTimeout(200);
}
const shot = (page, name) => page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true });
const pageOf = async (browser, width, w) => {
  const context = await browser.newContext({ viewport: { width, height: width < 600 ? 844 : 900 }, deviceScaleFactor: 2 });
  const page = await context.newPage();
  page.on("pageerror", (error) => say(`PAGE ERROR  ${String(error).slice(0, 300)}`));
  await serve(page, w);
  return { context, page };
};

const browser = await chromium.launch();
const widths = [1440, 390];
const technicalDetails = `details:has(${tid("website-disk-raw")}) > summary`;
const accountIdControls = `${tid("website-account-id")}, ${tid("copy-account-id")}`;
const roles = [
  { id: "admin", who: adminSession, restricted: false },
  { id: "customer", who: customerSession, restricted: true },
];

// ---- 1. Every tab, both roles, a running and a suspended website, both widths ----

say("== 1. One website's page, each tab: admin and customer, running and suspended, 1440 px and 390 px");
for (const role of roles) {
  for (const width of widths) {
    const w = world(role.who);
    const { context, page } = await pageOf(browser, width, w);
    for (const site of [bakery, shop]) {
      const state = site.state === "active" ? "running" : "suspended";
      for (const tab of tabs) {
        const label = `${role.id}, ${state} website, ${tab.id}, ${width} px`;
        const before = w.requests.length;
        try {
          await open(page, site, tab.id);
        } catch (error) {
          check(`${label}: the tab shows`, false, String(error).slice(0, 200));
          await shot(page, `${role.id}-${state}-${tab.id}-${width}-FAILED`);
          continue;
        }
        const shown = await count(page, `${tid("website-page")}[data-tab="${tab.id}"]`);
        check(`${label}: the tab shows`, shown === 1);
        check(`${label}: no horizontal overflow`, await noOverflow(page));
        const out = await spills(page);
        check(`${label}: nothing crosses the edge of its card`, out.length === 0, out.slice(0, 3).join("; "));
        const text = await textOf(page, tid("website-page"));
        const internal = internalWords.exec(text);
        check(`${label}: no internal name or non-glossary word in view`, !internal, internal?.[0]);
        if (role.restricted) {
          const bad = await forbiddenLinks(page, w);
          check(`${label}: no link to a page a customer cannot open`, bad.length === 0, bad.join(", "));
          const step = adminSteps.exec(text);
          check(`${label}: no step that only an admin can take`, !step, step?.[0]);
          check(`${label}: no Customer line`, (await count(page, tid("website-customers"))) === 0);
          if (tab.id === "settings") await checkCustomerSettings(page, w.requests.slice(before), site, label, true);
        } else {
          check(`${label}: the admin is not told about "your host"`, !/your host/i.test(text));
          if (tab.id === "settings" && site.state === "active") {
            check(`${label}: the admin can change PHP settings`, await page.getByTestId("change-php-settings").isVisible());
            const disk = page.getByTestId("site-disk");
            const limit = disk.getByLabel("New total limit (MiB)");
            check(`${label}: the admin can increase the disk limit`, await limit.isVisible() && await limit.isEditable() && await disk.getByRole("button", { name: "Increase disk limit" }).isVisible());
          }
        }
        await shot(page, `${role.id}-${state}-${tab.id}-${width}`);
        if (tab.id === "overview") {
          await page.locator(technicalDetails).click();
          if (role.restricted) {
            check(`${label}: no account ID or copy button`, (await count(page, accountIdControls)) === 0);
          } else {
            const accountId = page.getByTestId("website-account-id");
            check(`${label}: Technical details shows this website's account ID`, await accountId.isVisible() && (await accountId.innerText()) === site.account_id);
            check(`${label}: the Copy account ID button is visible`, await page.locator(`button${tid("copy-account-id")}`).isVisible());
          }
        }
      }
    }
    if (role.restricted) {
      const asked = w.requests.filter((r) => r.path.startsWith("/api/v1/session/customers") || r.path === "/api/v1/session/view-as");
      check(`customer, ${width} px: no request for the customer logins or view-as on any tab`, asked.length === 0, asked.map((r) => `${r.method} ${r.path}`).join(", "));
      checkCustomerRequests(w, `customer, all tabs, ${width} px`);
    } else {
      check(`admin, ${width} px: the customer logins are read with the website's page`, w.requests.some((r) => r.method === "GET" && r.path === "/api/v1/session/customers"));
    }
    if (w.unanswered.length) say(`OBSERVED  ${role.id}, ${width} px: requests the stand-in had no answer for: ${[...new Set(w.unanswered)].join(", ")}`);
    await context.close();
  }
}

// ---- 2. A suspended website says who can resume it ---------------------------------

say("== 2. A suspended website: what each role is told");
{
  const w = world(customerSession);
  const { context, page } = await pageOf(browser, 1440, w);
  await open(page, shop, "overview");
  const serving = `${tid("health-line")}[data-check="serving"]`;
  const line = await textOf(page, serving);
  check("customer, suspended, Overview: says the host suspended it", /Suspended by your host: visitors get an error page instead of the website\./.test(line), line);
  check("customer, suspended, Overview: says only the host can resume it", (await textOf(page, `${serving} ${tid("health-host")}`)) === "Only your host can resume it.", line);
  check("customer, suspended, Overview: the line has no button to a tab", (await count(page, `${serving} ${tid("health-fix")}`)) === 0);
  const bad = await forbiddenLinks(page, w);
  check("customer, suspended, Overview: no anchor points to a route the customer cannot open", bad.length === 0, bad.join(", "));
  const adminPaths = (await anchors(page)).filter((href) => /^\/(settings|server|customers|security|activity)(\/|$)/.test(new URL(href, origin).pathname));
  check("customer, suspended, Overview: no anchor to panel Settings, Server, Customers, Security or Activity", adminPaths.length === 0, adminPaths.join(", "));
  check("customer, suspended, Overview: Settings links to this website", (await count(page, `${tid("site-tab-settings")}[href="/websites/sites/${shop.account_id}/settings"]`)) === 1);
  await open(page, shop, "domains");
  const domains = await textOf(page, tid("domains-not-live"));
  check("customer, suspended, Domains: says who suspended it and who can resume it", /This website was suspended by your host\. Only your host can resume it\./.test(domains), domains);
  await open(page, shop, "files");
  const files = await textOf(page, tid("files-read-only"));
  check("customer, suspended, Files: says who suspended it and who can resume it", /This website was suspended by your host\. Only your host can resume it\./.test(files), files);
  await open(page, shop, "cron");
  const cron = await textOf(page, tid("cron-suspended"));
  check("customer, suspended, Cron jobs: says only the host can resume it", /Suspended: its cron jobs do not run until it is resumed\. Only your host can resume it\./.test(cron), cron);
  await open(page, shop, "backups");
  await checkCustomerBackups(page, "customer, Backups");
  await open(page, shop, "settings");
  await checkCustomerSettings(page, w.requests, shop, "customer, suspended, Settings by address", true);
  await shot(page, "customer-suspended-settings-by-address-1440");
  await context.close();
}
for (const width of widths) {
  const label = `customer without PHP read access, ${width} px`;
  const w = world({ ...customerSession, routes: customerRoutes.filter((route) => route !== phpRead) }, { backups: "not-configured" });
  const { context, page } = await pageOf(browser, width, w);
  await open(page, bakery, "backups");
  const bad = await forbiddenLinks(page, w);
  check(`${label}: Backups has no Settings or server links`, bad.length === 0 && (await count(page, `${tid("site-tab-settings")}, ${tid("site-section-settings")}`)) === 0, bad.join(", "));
  await open(page, bakery, "settings", tid("site-settings-none"));
  await checkCustomerSettings(page, w.requests, bakery, `${label}, Settings by address`, false);
  checkCustomerRequests(w, `${label}, Backups and Settings`);
  await context.close();
}
{
  const w = world(adminSession);
  const { context, page } = await pageOf(browser, 1440, w);
  await open(page, shop, "overview");
  const serving = `${tid("health-line")}[data-check="serving"]`;
  const line = await textOf(page, serving);
  check("admin, suspended, Overview: says it is suspended, with no host named", /Suspended: visitors get an error page instead of the website\./.test(line) && !/your host/i.test(line), line);
  const fix = page.locator(`${serving} ${tid("health-fix")}`);
  check("admin, suspended, Overview: the line opens the website's Settings tab", (await fix.count()) === 1 && (await fix.getAttribute("href")) === `/websites/sites/${shop.account_id}/settings`, (await fix.count()) ? await fix.getAttribute("href") : "no button");
  await open(page, shop, "domains");
  const domains = await textOf(page, tid("domains-not-live"));
  check("admin, suspended, Domains: the step names the Settings tab", /Resume the website in its Settings tab to change them\./.test(domains), domains);
  await open(page, shop, "files");
  const files = await textOf(page, tid("files-read-only"));
  check("admin, suspended, Files: the step names the Settings tab", /Settings tab/.test(files) && !/your host/i.test(files), files);
  await open(page, shop, "cron");
  const cron = await textOf(page, tid("cron-suspended"));
  check("admin, suspended, Cron jobs: no host named", cron === "Suspended: its cron jobs do not run until it is resumed.", cron);
  await context.close();
}

// ---- 3. Whose website it is: the admin's Customer line -----------------------------

say("== 3. The admin's Customer line: one login, two, none, unread, and View as customer");
for (const width of widths) {
  const w = world(adminSession);
  const { context, page } = await pageOf(browser, width, w);
  const line = tid("website-customers");

  w.customers = "one";
  await open(page, bakery, "overview", `${line}[data-state="listed"]`);
  check(`admin, one login, ${width} px: the line lists it`, (await count(page, `${line} ${tid("website-customer")}`)) === 1 && (await page.locator(`${line} ${tid("website-customer")}`).getAttribute("data-username")) === "bakery");
  check(`admin, one login, ${width} px: the label is "Customer"`, /^Customer bakery/.test(await textOf(page, line)), await textOf(page, line));
  check(`admin, one login, ${width} px: "View as customer" names the login`, (await count(page, `${line} ${tid("view-as-customer")}`)) === 1 && /^View as customer bakery$/.test(await textOf(page, `${line} ${tid("view-as-customer")}`)), await textOf(page, `${line} ${tid("view-as-customer")}`));
  check(`admin, one login, ${width} px: no horizontal overflow`, await noOverflow(page));
  check(`admin, one login, ${width} px: nothing crosses the edge of its card`, (await spills(page)).length === 0, (await spills(page)).slice(0, 3).join("; "));
  await shot(page, `admin-customer-line-one-${width}`);

  w.customers = "two";
  await open(page, bakery, "overview", `${line}[data-state="listed"]`);
  const names = await page.locator(`${line} ${tid("website-customer")}`).evaluateAll((items) => items.map((item) => item.getAttribute("data-username")));
  check(`admin, two logins, ${width} px: the line lists both`, names.join(",") === "bakery,studio", names.join(","));
  check(`admin, two logins, ${width} px: the label is "Customers"`, /^Customers bakery/.test(await textOf(page, line)), await textOf(page, line));
  check(`admin, two logins, ${width} px: a login that is turned off says so`, /studio \(login turned off\)/.test(await textOf(page, `${line} ${tid("website-customer")}[data-username="studio"]`)), await textOf(page, `${line} ${tid("website-customer")}[data-username="studio"]`));
  check(`admin, two logins, ${width} px: each has "View as customer"`, (await count(page, `${line} ${tid("view-as-customer")}`)) === 2);
  check(`admin, two logins, ${width} px: no horizontal overflow`, await noOverflow(page));
  check(`admin, two logins, ${width} px: nothing crosses the edge of its card`, (await spills(page)).length === 0, (await spills(page)).slice(0, 3).join("; "));
  await shot(page, `admin-customer-line-two-${width}`);

  w.customers = "none";
  await open(page, bakery, "overview", `${line}[data-state="none"]`);
  check(`admin, no login, ${width} px: the line says "No customer"`, (await textOf(page, `${line} ${tid("website-customers-none")}`)) === "No customer");
  const link = page.locator(`${line} ${tid("website-customers-open")}`);
  check(`admin, no login, ${width} px: a link opens Customers`, (await link.count()) === 1 && (await link.getAttribute("href")) === "/customers" && (await textOf(page, `${line} ${tid("website-customers-open")}`)) === "Open Customers");
  check(`admin, no login, ${width} px: no "View as customer"`, (await count(page, tid("view-as-customer"))) === 0);
  check(`admin, no login, ${width} px: no horizontal overflow`, await noOverflow(page));
  await shot(page, `admin-customer-line-none-${width}`);

  w.customers = "unavailable";
  await open(page, bakery, "overview", `${line}[data-state="failed"]`);
  check(`admin, logins unread, ${width} px: the line says they could not be read`, (await textOf(page, `${line} ${tid("website-customers-failed")}`)) === "The customer logins could not be read. The rest of this page is not affected.");
  check(`admin, logins unread, ${width} px: the page still works`, (await textOf(page, tid("website-domain"))) === bakery.domain && (await count(page, tid("usage-disk"))) === 1 && (await count(page, tid("website-facts"))) === 1 && (await count(page, tid("websites-problem"))) === 0);
  check(`admin, logins unread, ${width} px: no horizontal overflow`, await noOverflow(page));
  await shot(page, `admin-customer-line-unread-${width}`);
  w.customers = "one";
  await page.locator(`${line} ${tid("website-customers-retry")}`).click();
  await page.locator(`${line}[data-state="listed"]`).waitFor({ state: "visible", timeout: 20000 });
  check(`admin, logins unread, ${width} px: Try again reads them`, (await count(page, `${line} ${tid("website-customer")}`)) === 1);

  // A refused switch stays on the page and says why.
  w.viewAs = "refuse";
  await page.locator(`${line} ${tid("view-as-customer")}`).click();
  await page.locator(tid("view-as-problem")).waitFor({ state: "visible", timeout: 20000 });
  const refusedText = await textOf(page, tid("view-as-problem"));
  check(`admin, ${width} px: a refused "View as customer" says what happened, why and what next`, /The panel could not open bakery's view\./.test(refusedText) && /This customer login is turned off/.test(refusedText) && /Next step:/.test(refusedText), refusedText);
  check(`admin, ${width} px: a refused switch stays on the website's page`, new URL(page.url()).pathname === `/websites/sites/${bakery.account_id}` && (await count(page, tid("view-as-banner"))) === 0);
  await shot(page, `admin-view-as-refused-${width}`);

  // The switch: the request the shell makes, then the customer's view.
  w.viewAs = "ok";
  const before = w.requests.length;
  await page.locator(`${line} ${tid("view-as-customer")}`).click();
  await page.waitForURL((url) => url.pathname === "/websites", { timeout: 20000 });
  await page.locator(tid("view-as-banner")).waitFor({ state: "visible", timeout: 20000 });
  const posts = w.requests.slice(before).filter((r) => r.path === "/api/v1/session/view-as");
  let sent;
  try { sent = JSON.parse(posts[0]?.body ?? "null"); } catch { sent = undefined; }
  check(`admin, ${width} px: "View as customer" makes one POST /api/v1/session/view-as`, posts.length === 1 && posts[0].method === "POST", `${posts.length} requests`);
  check(`admin, ${width} px: the request names the login and nothing else`, JSON.stringify(sent) === JSON.stringify({ username: "bakery" }), posts[0]?.body ?? "");
  check(`admin, ${width} px: the request carries the session's CSRF token`, posts[0]?.headers["x-csrf-token"] === csrf);
  check(`admin, ${width} px: the view moves to Websites with the "viewing as" bar`, new URL(page.url()).pathname === "/websites" && /bakery/.test(await textOf(page, tid("view-as-banner"))), await textOf(page, tid("view-as-banner")));
  await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
  await shot(page, `admin-view-as-switched-${width}`);
  // In the customer's view the website's page has no Customer line and asks for no logins.
  const switched = w.requests.length;
  const own = page.locator(`a[href="/websites/sites/${bakery.account_id}"]`).first();
  if (await own.count()) { await own.click(); await page.locator(`${tid("website-overview")} ${tid("usage-disk")}`).waitFor({ state: "visible", timeout: 20000 }); await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {}); }
  else await open(page, bakery, "overview");
  check(`viewing as a customer, ${width} px: the website's page has no Customer line`, (await count(page, tid("website-customers"))) === 0 && (await count(page, tid("website-overview"))) === 1);
  const after = w.requests.slice(switched);
  check(`viewing as a customer, ${width} px: no request for the customer logins`, !after.some((r) => r.path.startsWith("/api/v1/session/customers")));
  const bad = await forbiddenLinks(page, w);
  check(`viewing as a customer, ${width} px: no link to a page a customer cannot open`, bad.length === 0, bad.join(", "));
  check(`viewing as a customer, ${width} px: no horizontal overflow`, await noOverflow(page));
  await shot(page, `view-as-running-overview-${width}`);
  await page.locator(technicalDetails).click();
  check(`viewing as a customer, Overview, ${width} px: no account ID or copy button`, (await count(page, accountIdControls)) === 0);
  for (const tabId of ["settings", "backups"]) {
    const label = `viewing as a customer, ${tabId}, ${width} px`;
    const start = w.requests.length;
    if (width < 600) await page.getByTestId("site-sections-button").click();
    await page.getByTestId(`${width < 600 ? "site-section" : "site-tab"}-${tabId}`).click();
    await page.locator(tabById(tabId).ready).first().waitFor({ state: "visible", timeout: 20000 });
    check(`${label}: still viewing bakery's website as the customer`, new URL(page.url()).pathname === `/websites/sites/${bakery.account_id}/${tabId}` && /bakery/.test(await textOf(page, tid("view-as-banner"))));
    const forbidden = await forbiddenLinks(page, w);
    check(`${label}: no links to admin pages or the Customer line`, forbidden.length === 0 && (await count(page, line)) === 0, forbidden.join(", "));
    if (tabId === "settings") await checkCustomerSettings(page, w.requests.slice(start), bakery, label, true);
    else await checkCustomerBackups(page, label);
    await shot(page, `view-as-running-${tabId}-${width}`);
  }
  check(`viewing as a customer, ${width} px: no writes on the website's tabs`, w.requests.slice(switched).every((r) => r.method === "GET" || r.method === "HEAD"));
  checkCustomerRequests(w, `viewing as a customer, ${width} px`);
  await context.close();
}

// ---- 4. Usage against limits, with a warning from 80% ------------------------------

say("== 4. Overview: usage against limits in plain words, a warning from 80%");
for (const role of roles) {
  const w = world(role.who);
  const { context, page } = await pageOf(browser, 1440, w);
  const withDisk = (usage) => { w.sites = { ...w.sites, [bakery.account_id]: { ...bakery, usage } }; };
  const disk = tid("usage-disk");
  const diskLine = `${tid("health-line")}[data-check="disk"]`;

  withDisk(usageAt(88));
  await open(page, bakery, "overview");
  check(`${role.id}, disk at 88%: the share is in plain words`, (await textOf(page, `${disk} ${tid("usage-disk-share")}`)) === "88% used" && /4\.4 GiB of 5 GiB/.test(await textOf(page, disk)), await textOf(page, disk));
  check(`${role.id}, disk at 88%: a warning says it is getting full`, (await page.locator(disk).getAttribute("data-level")) === "near" && /Getting full: when the disk is full, new files cannot be written/.test(await textOf(page, `${disk} ${tid("usage-disk-warning")}`)), await textOf(page, disk));
  const need = await textOf(page, diskLine);
  check(`${role.id}, disk at 88%: "Needs attention" says what to do, with a button to Files`, /Getting full/.test(need) && /Delete files you do not need in Files\./.test(need) && (await page.locator(`${diskLine} ${tid("health-fix")}`).getAttribute("href")) === `/websites/sites/${bakery.account_id}/files`, need);
  check(`${role.id}, disk at 88%: ${role.restricted ? "the customer is told who can raise the limit" : "the admin is not told about a host"}`, role.restricted ? /Only your host can raise the disk limit\./.test(need) : !/your host/i.test(need), need);
  check(`${role.id}: the limits are in plain words`, (await textOf(page, tid("usage-limits"))) === "Up to 100 processes, 1 GB of memory and 1 CPU at one time, shared by its PHP, SFTP sessions and cron jobs", await textOf(page, tid("usage-limits")));
  const raw = page.locator(tid("website-disk-raw"));
  check(`${role.id}: the raw values are folded under Technical details`, (await raw.count()) === 1 && !(await raw.isVisible()) && !(await page.locator(tid("website-limits")).isVisible()));
  await page.locator(technicalDetails).click();
  check(`${role.id}: Technical details shows the values as the server reports them`, (await raw.isVisible()) && /bytes used of/.test(await textOf(page, tid("website-disk-raw"))) && /100 processes, 1,024 MiB of memory, 100% CPU/.test(await textOf(page, tid("website-limits"))), `${await textOf(page, tid("website-disk-raw"))} | ${await textOf(page, tid("website-limits"))}`);
  check(`${role.id}: the hosting account's name is ${role.restricted ? "the customer's SFTP username, with the internal name under Technical details" : "shown as Hosting account"}`, new RegExp(role.restricted ? "SFTP username bakery" : "Hosting account bakery").test(await textOf(page, tid("website-facts-details"))), await textOf(page, tid("website-facts-details")));
  await shot(page, `${role.id}-usage-88-technical-open-1440`);

  withDisk(usageAt(80));
  await open(page, bakery, "overview");
  check(`${role.id}, disk at exactly 80%: the warning shows`, (await page.locator(disk).getAttribute("data-level")) === "near" && (await count(page, `${disk} ${tid("usage-disk-warning")}`)) === 1 && (await count(page, diskLine)) === 1, await textOf(page, disk));
  withDisk(usageAt(79));
  await open(page, bakery, "overview");
  check(`${role.id}, disk at 79%: no warning`, (await page.locator(disk).getAttribute("data-level")) === "ok" && (await count(page, `${disk} ${tid("usage-disk-warning")}`)) === 0 && (await count(page, diskLine)) === 0, await textOf(page, disk));
  await shot(page, `${role.id}-usage-79-1440`);
  withDisk(usageAt(95));
  await open(page, bakery, "overview");
  check(`${role.id}, disk at 95%: the warning says almost full`, /Almost full: when the disk is full, new files cannot be written/.test(await textOf(page, `${disk} ${tid("usage-disk-warning")}`)), await textOf(page, disk));
  withDisk(usageAt(100));
  await open(page, bakery, "overview");
  check(`${role.id}, disk at 100%: says it is full`, (await page.locator(disk).getAttribute("data-level")) === "full" && /Full: new files cannot be written/.test(await textOf(page, `${disk} ${tid("usage-disk-warning")}`)), await textOf(page, disk));
  await shot(page, `${role.id}-usage-full-1440`);
  withDisk({ ...usageAt(88), disk_limit_bytes: 0 });
  await open(page, bakery, "overview");
  check(`${role.id}, no disk limit: no share and no warning`, (await page.locator(disk).getAttribute("data-level")) === "ok" && (await count(page, `${disk} ${tid("usage-disk-share")}`)) === 0 && (await count(page, `${disk} ${tid("usage-disk-warning")}`)) === 0, await textOf(page, disk));
  await context.close();
}

// ---- 5. Backups that are not set up or cannot run ----------------------------------

say("== 5. Backups not set up, or not able to run: the step each role gets");
for (const role of roles) {
  for (const width of widths) {
    const w = world(role.who, { backups: "not-configured" });
    const { context, page } = await pageOf(browser, width, w);
    await open(page, bakery, "backups");
    const next = await textOf(page, tid("backups-not-configured-next"));
    const go = page.locator(tid("go-backup-storage"));
    if (role.restricted) {
      check(`customer, backups not set up, ${width} px: says only the host can set them up`, next === "Nightly backups are off. Only your host can set up backup storage.", next);
      const bad = await forbiddenLinks(page, w);
      check(`customer, backups not set up, ${width} px: no link to the server's backup storage or other admin pages`, (await go.count()) === 0 && bad.length === 0, bad.join(", "));
      const settings = tid(width < 600 ? "site-section-settings" : "site-tab-settings");
      check(`customer, backups not set up, ${width} px: Settings links to this website`, (await count(page, `${settings}[href="/websites/sites/${bakery.account_id}/settings"]`)) === 1);
    } else {
      check(`admin, backups not set up, ${width} px: a button opens the server's backup storage`, (await go.count()) === 1 && (await go.getAttribute("href")) === "/server/backups", next);
    }
    check(`${role.id}, backups not set up, ${width} px: no horizontal overflow`, await noOverflow(page));
    await shot(page, `${role.id}-backups-not-set-up-${width}`);
    await open(page, bakery, "overview");
    const line = `${tid("health-line")}[data-check="backups"]`;
    const text = await textOf(page, line);
    if (role.restricted) check(`customer, backups not set up, Overview, ${width} px: says who can set them up, with no button`, /Backup storage is not set up, so this website is not backed up\. Only your host can set up backup storage\./.test(text) && (await count(page, `${line} ${tid("health-fix")}`)) === 0, text);
    else check(`admin, backups not set up, Overview, ${width} px: a button opens the Backups tab`, (await page.locator(`${line} ${tid("health-fix")}`).getAttribute("href")) === `/websites/sites/${bakery.account_id}/backups`, text);
    if (role.restricted) checkCustomerRequests(w, `customer, backups not set up, Backups and Overview, ${width} px`);

    w.backups = "not-ready";
    await open(page, bakery, "backups");
    const alert = page.locator(tid("backups-not-ready"));
    const seen = (await alert.innerText()).replace(/\s+/g, " ").trim();
    const all = ((await alert.textContent()) ?? "").replace(/\s+/g, " ");
    check(`${role.id}, backups cannot run, ${width} px: the words name no program; Technical details does`, !/restic/i.test(seen) && /restic is missing or is not the expected version/.test(all), seen);
    check(`${role.id}, backups cannot run, ${width} px: ${role.restricted ? "says only the host can repair them" : "tells the admin to run the installer again"}`, role.restricted ? /Only your host can repair backups on this server\./.test(seen) && !/installer/.test(seen) : /Run the installer again on the server, then reload this page\./.test(seen), seen);
    check(`${role.id}, backups cannot run, ${width} px: no horizontal overflow`, await noOverflow(page));
    await shot(page, `${role.id}-backups-cannot-run-${width}`);
    await open(page, bakery, "overview");
    const health = page.locator(`${tid("health-line")}[data-check="backups"]`);
    const healthSeen = (await health.innerText()).replace(/\s+/g, " ").trim();
    check(`${role.id}, backups cannot run, Overview, ${width} px: the line names no program in view`, !/restic/i.test(healthSeen) && /restic/.test((await health.textContent()) ?? "") && (role.restricted ? /Only your host can repair backups on this server\./.test(healthSeen) : !/your host/i.test(healthSeen)), healthSeen);
    await context.close();
  }
}

// ---- 6. An error's next step follows the reader ------------------------------------

say("== 6. A failure with no explanation from the server (HTTP 503): the next step each role gets");
for (const role of roles) {
  const w = world(role.who, { unavailable: ["/databases", "/files", "/cron"] });
  const { context, page } = await pageOf(browser, 1440, w);
  const cases = [
    { tab: "databases", alert: "databases-problem", admin: /check the database server and the Sifruno services on this server\./, customer: "Try again in a minute. If it keeps failing, contact your host.", internal: /account service/ },
    { tab: "files", alert: "files-problem", admin: /check the Sifruno services on this server\./, customer: "Try again in a minute. If it keeps failing, contact your host.", internal: /account service/ },
    { tab: "cron", alert: "cron-problem", admin: /check the Sifruno services on this server\./, customer: "Try again in a minute. If it keeps failing, contact your host.", internal: /account service/ },
  ];
  for (const c of cases) {
    await open(page, bakery, c.tab, tid(c.alert));
    const alert = page.locator(tid(c.alert)).first();
    const seen = (await alert.innerText()).replace(/\s+/g, " ").trim();
    const all = ((await alert.textContent()) ?? "").replace(/\s+/g, " ");
    if (role.restricted) check(`customer, ${c.tab} unavailable: the step is one a customer can take, then names its host`, seen.includes(`Next step: ${c.customer}`) && !adminSteps.test(seen), seen);
    else check(`admin, ${c.tab} unavailable: the step names the server's services`, c.admin.test(seen) && !/your host/i.test(seen), seen);
    check(`${role.id}, ${c.tab} unavailable: the internal name is under Technical details only`, !c.internal.test(seen) && c.internal.test(all), seen);
    check(`${role.id}, ${c.tab} unavailable: no horizontal overflow`, await noOverflow(page));
    await shot(page, `${role.id}-${c.tab}-unavailable-1440`);
  }
  await context.close();
}

// ---- 7. Words on the tabs ------------------------------------------------------------

say("== 7. Words: the DNS help, SFTP's port, the glossary's names");
for (const role of roles) {
  const w = world(role.who);
  const { context, page } = await pageOf(browser, 1440, w);
  await open(page, bakery, "overview");
  check(`${role.id}: the button to the website reads "Visit website"`, /^Visit website/.test(await textOf(page, tid("open-site"))), await textOf(page, tid("open-site")));
  await open(page, bakery, "backups");
  check(`${role.id}, Backups: the heading reads "Latest backup activity"`, (await textOf(page, `${tid("site-backups")} #backup-status-heading`)) === "Latest backup activity");
  await open(page, bakery, "files");
  // Since ux-customer-help the port line sits in the SFTP guide, always shown.
  const port = await textOf(page, tid("sftp-port"));
  check(`${role.id}, Files: SFTP's port is given as the usual one, with ${role.restricted ? "who to ask" : "the admin's own step"}`, /SFTP uses the server's SSH port, usually 22\./.test(port) && (role.restricted ? /ask your host which port to use/.test(port) : /If SSH was moved to another port on this server, give that one instead\./.test(port)), port);
  // A domain whose DNS does not point here yet has the DNS help under it.
  w.sites = { ...w.sites, [bakery.account_id]: { ...bakery, aliases: [...bakery.aliases, { name: `new.${bakery.domain}`, https: "waiting_for_dns" }] } };
  await open(page, bakery, "domains");
  await page.locator(tid("show-dns")).first().click();
  const help = await textOf(page, `${tid("dns-help")}:visible`);
  say(`OBSERVED  ${role.id}, Domains: the DNS help: "${help.slice(0, 220)}"`);
  // Since ux-plain-words the help lists the record to set (type, name, value) instead of "Points to".
  check(`${role.id}, Domains: the DNS help lists the record to set`, /Set this record where you manage the domain's DNS/.test(help) && /Type/.test(help) && /Value/.test(help), help.slice(0, 200));
  // The counts are as they were before this unit ("N of 16"): the glossary has no wording for them.
  check(`${role.id}, Domains: the counts are unchanged`, (await textOf(page, tid("domains-count"))) === "3 of 16" && (await textOf(page, tid("redirects-count"))) === "1 of 100", `${await textOf(page, tid("domains-count"))} | ${await textOf(page, tid("redirects-count"))}`);
  await shot(page, `${role.id}-domains-dns-help-open-1440`);
  await context.close();
}

await browser.close();

const failed = checks.filter((c) => !c.ok);
say(`== ${checks.length} checks: ${checks.length - failed.length} PASS, ${failed.length} FAIL`);
writeFileSync(join(outDir, "checks.json"), JSON.stringify({ origin, ran_at: now.toISOString(), stand_in_api_answers_only: true, total: checks.length, passed: checks.length - failed.length, failed: failed.length, checks }, null, 2));
process.exit(failed.length ? 1 : 0);
