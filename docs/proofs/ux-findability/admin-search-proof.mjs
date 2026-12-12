// ux-batch-q u02 proof: an admin finds a website's tools in the header search,
// the sidebar names its jobs (Health under Server, API tokens under Security),
// and a customer's search still works and finds its website's PHP settings.
//
// Stand-in answers only, copied from the ux-o audit walker (walk.mjs): every
// /api/ request is answered in the browser with synthetic JSON shaped like the
// web/src/lib/*-api.ts parsers. No panel server, no broker, no dev VM. Nothing
// here is a secret: the CSRF value is 43 letters "c"; names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node proof.mjs <origin> <out-dir> <worktree>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, tree] = process.argv.slice(2);
if (!origin || !outDir || !tree) { console.error("usage: node proof.mjs <origin> <out-dir> <worktree>"); process.exit(2); }
const shotsDir = join(outDir, "shots");
mkdirSync(shotsDir, { recursive: true });

// ---- The server's customer table ----------------------------------------------
const table = JSON.parse(readFileSync(join(tree, "web/src/lib/customer-routes.json"), "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((r) => customerMay(table[r]));
const patterns = Object.keys(table).filter((k) => k.includes(" ")).map((k) => {
  const [method, path] = k.split(" ");
  return { key: k, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;
const phpAnswer = JSON.parse(readFileSync(join(tree, "docs/proofs/ux-php-settings/u01-php-settings-server/answers/get-move-and-panel.json"), "utf8")).body;
const phpCustomerAnswer = JSON.parse(readFileSync(join(tree, "docs/proofs/ux-php-settings/u01-php-settings-server/answers/get-200-customer-own.json"), "utf8")).body;

// ---- Synthetic data --------------------------------------------------------------
const now = new Date();
const at = (hours) => new Date(now.getTime() + hours * 3600 * 1000).toISOString();
const second = (iso) => `${iso.slice(0, 19)}Z`;
const gib = 1024 ** 3, mib = 1024 ** 2;
const id = (d) => d.repeat(32);
const A = id("a"), B = id("b"), C = id("c");
const month = now.toISOString().slice(0, 7);
const usage = (used, limit, traffic) => ({ disk_used_bytes: used, disk_limit_bytes: limit, traffic_month: month, traffic_bytes: traffic, traffic_complete: true });

const website = (account_id, username, domain, change = {}) => ({
  account_id, username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: at(-24 * 36), revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: usage(Math.round(0.62 * gib), gib, Math.round(3.4 * gib)),
  aliases: [{ name: `www.${domain}`, https: "on" }], redirect_count: 0, ...change,
});
// shop: WordPress, its certificate ends in 9 days. bakery: PHP, last backup failed.
// oldblog: WordPress, suspended with a reason.
const sites = {
  [A]: website(A, "shopuser", "shop.example.com", { https: { on: true, not_after: at(24 * 9) }, usage: usage(Math.round(0.86 * gib), gib, Math.round(5.1 * gib)) }),
  [B]: website(B, "bakery", "bakery.example.com", { kind: "php", wordpress_version: "", admin_url: "", php_version: "8.2", usage: usage(Math.round(0.21 * gib), gib, Math.round(0.4 * gib)) }),
  [C]: website(C, "oldblog", "oldblog.example.com", { state: "suspended", suspension: { reason: "Invoice 1042 is unpaid", suspended_at: at(-30), suspended_by: "admin" }, usage: usage(Math.round(0.35 * gib), gib, 12 * mib) }),
};
const detail = (s) => ({ ...s, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [] });

const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "alice", routes: customerRoutes });
const restricted = (who) => who.role === "customer" || Boolean(who.view_as);
const ownSites = (who) => restricted(who) ? [A, B] : [A, B, C];

const logins = [
  { username: "alice", name: "Alice Example", email: "alice@example.com", websites: [A, B], disabled: false, setup: "done", setup_expires_at: null, created_at: at(-24 * 30) },
  { username: "bob", name: "Bob Example", email: "bob@example.com", websites: [C], disabled: false, setup: "pending", setup_expires_at: at(20), created_at: at(-4) },
];
const tokens = [{ id: "1".repeat(32), name: "WHMCS billing", prefix: "sfr_ab1cde", created_at: at(-24 * 60), expires_at: at(24 * 60), last_used_at: at(-2), expired: false }];
const hostContact = { name: "Example Hosting", email: "support@example.com", phone: "+1 555 0100", url: "https://help.example.com/", revision: 2 };
const budget = { month, cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 1200000, remaining_usd_micros: 8800000, approval_required: true, over_cap: false, reconciliation_required: false };
const updates = { installed: { version: "v0.9.0", release: true }, latest: { state: "found", tag: "v0.9.1", published_at: second(at(-48)), notes_url: "https://github.com/CodeWithJuber/sifruno/releases/tag/v0.9.1", installable: true, checked_at: second(at(-1)) }, update_available: true, release_installable: false, can_update: true, run: null };
const findings = [
  { key: `backup:${B}`, kind: "backup", title: "The last backup of bakery.example.com failed", detail: "The backup that ended at 02:41 (UTC) failed: The backup storage could not be reached. Open the website's Backups tab to see why, then back it up again.", since: second(at(-9)), website: B },
  { key: `certificate:${A}`, kind: "certificate", title: "The certificate of shop.example.com expires in 9 days", detail: "The panel renews certificates 30 days before they end, so this one is not renewing. Open the website's Domains and SSL tab and check that its domains still point at this server.", since: second(at(-30)), website: A },
];
const alertsAnswer = { enabled: false, webhook_set: false, webhook_host: "", findings, checked_at: second(at(-0.05)), last_delivery: null, revision: 2 };
const backupStorage = { ready: true, public_key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleEx sifruno-backup", configured: true,
  target: { host: "backup.example.com", port: 22, user: "sifruno", path: "/srv/backups/panel1", host_keys: [] }, password_saved: true, nightly_at: "02:30", timezone: "UTC",
  last_drill: { account_id: A, domain: "shop.example.com", passed: true, checked_at: at(-50), files: 1830, message: "The restore test passed." }, last_prune: null };
const snap = (d, h, bytes) => ({ id: d.repeat(64), time: at(h), bytes, files: 1830, databases: [] });
const backupsOf = (s) => {
  const base = { configured: true, ready: true, domain: s.domain, revision: s.revision, nightly_at: "02:30", timezone: "UTC", running: null, last_restore: null, last_drill: null, snapshots_error: "" };
  if (s.account_id === B) return { ...base,
    last_backup: { kind: "backup", status: "failed", started_at: at(-9.5), finished_at: at(-9.4), actor: "scheduler", message: "The backup storage could not be reached.", step: "connect", detail: "ssh: connect to host backup.example.com port 22: connection timed out" },
    snapshots: [snap("e", -33.5, 41 * mib), snap("f", -57.5, 40 * mib)] };
  const dbs = s.kind === "wordpress" ? [`${s.username}_wp`] : [];
  return { ...base,
    last_backup: { kind: "backup", status: "succeeded", started_at: at(-9.5), finished_at: at(-9.45), actor: "scheduler", snapshot: "d".repeat(64), message: "The website and its databases were backed up." },
    snapshots: [{ ...snap("d", -9.5, 52 * mib), databases: dbs }, { ...snap("9", -33.5, 51 * mib), databases: dbs }, { ...snap("8", -57.5, 50 * mib), databases: dbs }] };
};
const exportNone = { state: "none", step: "", bytes: 0, name: "", databases: [], certificate: false, has_certificate: true };
const folderOf = (path) => ({ path, skipped: 0, truncated: false, entries: path === ""
  ? [{ name: "public_html", type: "folder", size: 0, mode: "0755", modified: at(-30) }, { name: "logs", type: "folder", size: 0, mode: "0750", modified: at(-30) }, { name: "backup-2025.zip", type: "file", size: 48 * mib, mode: "0644", modified: at(-300), version: "1111111111111111" }]
  : [{ name: "wp-content", type: "folder", size: 0, mode: "0755", modified: at(-30) }, { name: "index.php", type: "file", size: 405, mode: "0644", modified: at(-30), version: "0123456789abcdef" }, { name: "wp-config.php", type: "file", size: 3120, mode: "0640", modified: at(-30), version: "fedcba9876543210" }, { name: ".htaccess", type: "file", size: 520, mode: "0644", modified: at(-30), version: "abcdefabcdef0123" }] });
const sftpOf = (s) => ({ host: "panel.example.com", port: 22, username: s.username, folder: "public_html", keys: [], max_keys: 10, revision: s.revision, state: s.state });
const databasesOf = (s) => s.kind === "wordpress"
  ? { databases: [{ name: `${s.username}_wp`, users: [`${s.username}_wp`] }], users: [{ name: `${s.username}_wp` }] }
  : { databases: [{ name: `${s.username}_shop`, users: [`${s.username}_app`] }], users: [{ name: `${s.username}_app` }] };
const cronOf = (s) => ({ jobs: s.kind === "wordpress" ? [{ schedule: "*/5 * * * *", command: "php ~/public_html/wp-cron.php > /dev/null 2>&1", next_run: second(at(0.05)) }] : [], max_jobs: 50, server_time: second(at(0)), revision: s.revision, state: s.state });
const logOf = (kind) => ({ kind, lines: kind === "access"
  ? ['203.0.113.7 - - [11/Dec/2026:09:58:01 +0000] "GET / HTTP/1.1" 200 5120', '198.51.100.20 - - [11/Dec/2026:09:58:09 +0000] "POST /wp-login.php HTTP/1.1" 200 1820']
  : ["[11-Dec-2026 09:57:12 UTC] PHP Warning:  Undefined array key \"page\" in /home/shopuser/public_html/wp-content/themes/shop/functions.php on line 41"], truncated: false, missing: false, size_bytes: 2048 });
const dnsOf = (s) => ({ checked_at: second(at(0)), point_to: { type: "A", address: "203.0.113.10" }, names: [{ name: s.domain, state: "points_here", addresses: ["203.0.113.10"] }, { name: `www.${s.domain}`, state: "points_elsewhere", addresses: ["198.51.100.7"] }] });
const phpOf = (s, who) => ({ ...(restricted(who) ? phpCustomerAnswer : phpAnswer), account_id: s.account_id });
const accounts = Object.values(sites).map((s) => ({ id: s.account_id, username: s.username, domain: s.domain, home: `/home/${s.username}`, public_html: `/home/${s.username}/public_html`,
  state: s.state === "suspended" ? "suspended" : "active", uid: 2001, gid: 2001, revision: s.revision, created_at: s.created_at, updated_at: s.created_at, plan: "standard" }));
const kinds = [
  { actor: "local-operator", operation: "set-website-state", variant: "suspended", route: "/api/v1/websites/sites/{account_id}/state", ids: { account_id: C, domain: "oldblog.example.com" } },
  { actor: "local-operator", operation: "operator-create-customer", route: "/api/v1/session/customers", ids: {} },
  { actor: "customer:alice", operation: "add-website-domain", route: "/api/v1/websites/sites/{account_id}/domain-add", ids: { account_id: A } },
  { actor: "customer:alice", operation: "upload-website-file", route: "/api/v1/websites/sites/{account_id}/files/upload", ids: { account_id: A }, count: 12, sinceBefore: 20 },
  { actor: "local-operator", token: true, operation: "create-site", route: "/api/v1/sites", ids: { domain: "token.example.com" } },
  { actor: "local-operator", operation: "create-wordpress-website", route: "/api/v1/websites/wordpress", ids: { domain: "shop.example.com" } },
  { actor: "customer:alice", operation: "create-site-database", route: "/api/v1/websites/sites/{account_id}/databases", ids: { account_id: B, name: "bakery_shop" } },
];
const activityItems = kinds.map((k, i) => {
  const when = new Date(now.getTime() - (i + 1) * 95 * 60000);
  return { id: kinds.length - i, at: when.toISOString(), actor: k.actor, token: Boolean(k.token), operation: k.operation, method: "POST", route: k.route, ids: k.ids,
    variant: k.variant ?? "", status: i === 4 ? 403 : 200, count: k.count ?? 1, since: new Date(when.getTime() - (k.sinceBefore ?? 0) * 60000).toISOString(), skipped: 0 };
});
const trail = { items: [{ id: "t".repeat(32), parent: "", reason: "Edited wp-config.php", actor: "local-operator", created: at(-26), state: "applied", files: 1 }] };
const whole = (hours) => second(new Date(Math.floor((now.getTime() + hours * 3600 * 1000) / 1000) * 1000).toISOString());
const sessionsList = (who) => ({ items: [{ id: "5".repeat(32), created_at: whole(-2), expires_at: whole(10), current: true, kept_signed_in: false }, { id: "6".repeat(32), created_at: whole(-50), expires_at: whole(-50 + 168), current: false, kept_signed_in: true }], capacity: restricted(who) ? 4 : 128, idle_seconds: 1800, kept_idle_seconds: 86400 });

// A move in progress (copying files) from an old cPanel server, in the shapes of
// docs/proofs/ux-nav-search/u03-move-page/move-page-proof.mjs.
const moveTitles = [["source", "Read the website on the old server"], ["php", "Install the site's PHP version"], ["account", "Create the hosting account"], ["web", "Put the site live with PHP"], ["files", "Copy the website's files"], ["database", "Copy the databases"], ["cron", "Copy the scheduled jobs"], ["ssl", "Copy the website's certificate"], ["verify", "Compare the copy with the old site"], ["key", "Remove the migration key from the old server"]];
const moveStates = ["done", "skipped", "done", "done", "running", "pending", "pending", "pending", "pending", "pending"];
const moveJobId = "7".repeat(32);
const moveJob = { id: moveJobId, kind: "migration", domain: "store.example.com", username: "store", php_version: "8.1", state: "running",
  steps: moveTitles.map(([name, title], i) => ({ name, title, state: moveStates[i], message: moveStates[i] === "done" ? "Done." : "", technical: "", started_at: moveStates[i] === "pending" ? "" : at(-0.5 + i / 100), finished_at: ["done", "skipped"].includes(moveStates[i]) ? at(-0.49 + i / 100) : "" })),
  error: null, result: null, actor: "local-operator", created_at: at(-0.5), updated_at: at(-0.01),
  migration: { source: id("e"), source_host: "cpanel1.example.net", source_user: "store", tier: "native", php_source: "ea-php81", wordpress: true, databases: ["store_wp"], database_users: ["store_wp"], tables: [], notes: [], verify: null, gate: "closed", accepted: null, address: "203.0.113.10", dns: [], key_removed: false,
    activity: [{ at: at(-0.5), actor: "admin", what: "Started the move of the hosting account from the old server." }], certificate: null } };

// ---- The stand-in server ---------------------------------------------------------
function world(who) { return { who, requests: [], refused: [], unanswered: [], posts: [] }; }
async function serve(context, w) {
  await context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    w.requests.push(`${method} ${path}`);
    if (method !== "GET") w.posts.push(`${method} ${path}`);
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, detail, error = "") => json(status, { type: "about:blank", title: "Error", status, detail, error }, "application/problem+json");
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (path === "/api/v1/session/view-as" && method === "POST") { w.who = viewAsSession; return json(200, viewAsSession); }
    if (path === "/api/v1/session/view-as/end" && method === "POST") { w.who = adminSession; return json(200, adminSession); }
    if (restricted(w.who) && !customerMay(name ? table[name] : undefined)) { w.refused.push(`${method} ${path}`); return problem(403, "Your login cannot use this part of the panel.", "customer_not_allowed"); }
    if (method === "GET") {
      if (path === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
      if (path === "/api/v1/server") return json(200, { sampled_at: now.toISOString(), os: "linux", arch: "amd64",
        collector: { name: "synthetic", version: "1", interval_seconds: 5, history_limit: 120, status: "available", reasons: [] },
        cpu: { available: true, reason: "", usage_percent: 12, logical_cores: 4, physical_cores: 2, model: "Synthetic CPU" },
        memory: { available: true, reason: "", total_bytes: 8 * gib, used_bytes: 3 * gib, available_bytes: 5 * gib, used_percent: 37.5 },
        storage: { available: true, reason: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40, disks: [{ available: true, reason: "", id: "disk-1", label: "/home", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40 }] },
        uptime: { available: true, reason: "", seconds: 864000 },
        network: { available: true, reason: "", bytes_received: 1e9, bytes_sent: 2e9, rx_bytes_per_second: 1000, tx_bytes_per_second: 2000 }, history: [] });
      if (path === "/api/v1/services") return json(200, { sampled_at: now.toISOString(), available: true, reason: "", manager: "systemd", truncated: false,
        items: [["lshttpd.service", "running"], ["mariadb.service", "running"], ["sifruno-hostbroker.service", "running"], ["crond.service", "running"], ["sshd.service", "running"]].map(([n, st]) => ({ id: n, name: n, display_name: n, status: st, start_type: "automatic" })) });
      if (path === "/api/v1/websites/sites") return json(200, { sites: ownSites(w.who).map((k) => sites[k]) });
      if (path === "/api/v1/websites/jobs") return json(200, { jobs: [moveJob] });
      if (path === `/api/v1/websites/jobs/${moveJobId}`) return json(200, { job: moveJob });
      if (path === "/api/v1/websites/backup-storage") return json(200, backupStorage);
      if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
      if (path === "/api/v1/websites/migrations/stale-keys") return json(200, { keys: [] });
      if (path === "/api/v1/session/customers") return json(200, { items: logins, capacity: 500 });
      if (path === "/api/v1/session/tokens") return json(200, { items: tokens, capacity: 32 });
      if (path === "/api/v1/session/sessions") return json(200, sessionsList(w.who));
      if (path === "/api/v1/session/passkeys") return json(200, { items: [], capacity: 10, available: true });
      if (path === "/api/v1/host-contact") return json(200, hostContact);
      if (path === "/api/v1/alerts") return json(200, alertsAnswer);
      if (path === "/api/v1/budget") return json(200, budget);
      if (path === "/api/v1/updates") return json(200, updates);
      if (path === "/api/v1/activity") return json(200, { items: activityItems, next_cursor: "" });
      if (path === "/api/v1/trail") return json(200, trail);
      if (path === "/api/v1/accounts") return json(200, { items: accounts });
      if (path === "/api/v1/accounts/capability") return json(200, { available: true, reason: "", backend: "linux-local", restrictions: [] });
      if (path === "/api/v1/sites") return json(200, { items: [] });
      const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})(\/.*)?$/.exec(path);
      if (m) {
        if (!ownSites(w.who).includes(m[1]) || !sites[m[1]]) return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "That website was not found. It may have been removed, or it was not made with New website.", error: "website_not_found" }, "application/problem+json");
        const s = sites[m[1]], rest = m[2] ?? "";
        if (rest === "") return json(200, detail(s));
        if (rest === "/usage") return json(200, s.usage);
        if (rest === "/backups") return json(200, backupsOf(s));
        if (rest === "/backups/export") return json(200, exportNone);
        if (rest === "/files") return json(200, folderOf(url.searchParams.get("path") ?? ""));
        if (rest === "/sftp-keys") return json(200, sftpOf(s));
        if (rest === "/databases") return json(200, databasesOf(s));
        if (rest === "/cron") return json(200, cronOf(s));
        if (rest === "/logs/access" || rest === "/logs/error") return json(200, logOf(rest.slice(6)));
        if (rest === "/dns-check") return json(200, dnsOf(s));
        if (rest === "/php-settings") return json(200, phpOf(s, w.who));
      }
    }
    w.unanswered.push(`${method} ${path}`);
    return problem(404, "The stand-in has no answer for this request.", "not_found");
  });
}

// ---- Running ---------------------------------------------------------------------
const browser = await chromium.launch();
const tid = (n) => `[data-testid="${n}"]`;
const transcript = [];
const results = [];
const say = (line) => { console.log(line); transcript.push(line); };
const check = (ok, what) => { results.push({ ok: Boolean(ok), what }); say(`${ok ? "PASS" : "FAIL"} ${what}`); };

async function open(role, width) {
  const phone = width < 768;
  const who = role === "admin" ? adminSession : customerSession;
  const w = world(who);
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone });
  await serve(context, w);
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(`pageerror: ${String(e).slice(0, 300)}`));
  page.on("console", (m) => { if (m.type() === "error" && !/Failed to load resource/.test(m.text())) errors.push(`console: ${m.text().slice(0, 300)}`); });
  return { context, page, w, errors };
}
// Home and the website page poll the server, so the network is never idle:
// wait a fixed, short time instead.
async function settle(page) {
  await page.waitForTimeout(900);
}
const go = async (page, path) => { await page.goto(`${origin}${path}`, { waitUntil: "domcontentloaded" }); await page.locator("#page-title, h1").first().waitFor({ timeout: 15000 }).catch(() => {}); await settle(page); };
const shot = async (page, name, full = false) => { await page.screenshot({ path: join(shotsDir, `${name}.png`), fullPage: full }); return `shots/${name}.png`; };
const where = (page) => { const u = new URL(page.url()); return `${u.pathname}${u.hash}`; };
const input = (page) => page.locator('[role="dialog"] input[aria-label="Search pages and actions"]');

// Opens the header search (Ctrl+K on a wide screen, the Search button on a
// phone), types the words, and returns what is listed and highlighted.
async function search(page, width, query) {
  if (width < 768) await page.locator(tid("open-search")).click();
  else await page.keyboard.press("Control+k");
  await input(page).waitFor({ timeout: 5000 });
  await input(page).fill(query);
  await page.waitForTimeout(450);
  const dialog = page.locator('[role="dialog"]');
  const highlighted = dialog.locator("[data-highlighted]").first();
  const first = (await highlighted.count()) ? (await highlighted.innerText()).replace(/\s+/g, " ").trim() : "";
  const firstId = (await highlighted.count()) ? await highlighted.getAttribute("data-testid") : "";
  const groups = await dialog.locator('[role="group"]').evaluateAll((els) => els.map((g) => (g.getAttribute("aria-label") || document.getElementById(g.getAttribute("aria-labelledby") ?? "")?.textContent || "").trim()).filter(Boolean));
  const empty = (await dialog.locator(`${tid("search-empty-plans")}, ${tid("search-empty")}`).first().innerText().catch(() => "")).replace(/\s+/g, " ").trim();
  return { first, firstId, groups, empty };
}
// Presses Enter in the search and returns where the panel went, and whether the
// part named by the address's #hash is on screen.
const partAt = (page, id) => page.evaluate((id) => {
  const el = document.getElementById(id);
  if (!el) return { exists: false, inView: false };
  const r = el.getBoundingClientRect();
  return { exists: true, inView: r.top < innerHeight && r.bottom > 0, top: Math.round(r.top), focusInside: el.contains(document.activeElement) };
}, id);
async function enter(page) {
  const before = page.url();
  await input(page).press("Enter");
  await page.waitForURL((u) => u.toString() !== before, { timeout: 5000 }).catch(() => {});
  await page.locator("h1").first().waitFor({ timeout: 8000 }).catch(() => {});
  await page.waitForTimeout(2500);
  const to = where(page);
  const hash = new URL(page.url()).hash.slice(1);
  const part = hash ? await partAt(page, hash) : null;
  const h1 = (await page.locator("h1").first().innerText().catch(() => "")).trim();
  return { to, h1, part };
}

const only = process.env.ONLY ? new Set(process.env.ONLY.split(",")) : null;
const wanted = (key) => !only || only.has(key);
const [shop, bakery, oldblog] = [A, B, C];
const tab = (site, segment = "", hash = "") => `/websites/sites/${site}${segment ? `/${segment}` : ""}${hash ? `#${hash}` : ""}`;

// ---- The admin ---------------------------------------------------------------------
const adminWords = [
  ["ssl", "bakery.example.com › Domains and SSL", tab(bakery, "domains")],
  ["dns", "bakery.example.com › Domains and SSL", tab(bakery, "domains")],
  ["limits", "bakery.example.com › Limits", tab(bakery, "settings", "limits")],
  ["php", "bakery.example.com › PHP version", tab(bakery, "settings")],
  ["php settings", "bakery.example.com › PHP settings", tab(bakery, "settings", "php-settings")],
  ["cron", "bakery.example.com › Cron jobs", tab(bakery, "cron")],
  ["database", "bakery.example.com › Databases", tab(bakery, "databases")],
  ["shop ssl", "shop.example.com › Domains and SSL", tab(shop, "domains")],
  // The Actions group's "Create an API token" (it opens the API tokens page) leads, as before this change.
  ["api token", "Create an API token", "/security/api-tokens"],
  ["backup", "Set up or check backups", "/server/backups"],
  ["plan", null, null],
  ["package", null, null],
];
for (const width of [1440, 390]) {
  say(`== admin ${width}px: header search`);
  for (const [query, label, to] of adminWords) {
    if (!wanted(`admin:${query}`)) continue;
    const { context, page, errors } = await open("admin", width);
    await go(page, "/");
    const found = await search(page, width, query);
    const name = `admin-${width}-search-${query.replace(/\s+/g, "-")}`;
    if (label === null) {
      await shot(page, name);
      say(`  "${query}": first=(none) groups=[${found.groups.join(", ")}] empty="${found.empty}"`);
      check(!found.first && /no hosting plans or packages/.test(found.empty) && /Settings tab, under Limits/.test(found.empty), `admin ${width} "${query}": nothing is found, and the empty list says where limits are set`);
    } else {
      await shot(page, name);
      const landed = await enter(page);
      say(`  "${query}": first="${found.first}" (${found.firstId}) groups=[${found.groups.join(", ")}] Enter -> ${landed.to} h1="${landed.h1}"${landed.part ? ` part=${JSON.stringify(landed.part)}` : ""}`);
      check(found.first.startsWith(label), `admin ${width} "${query}": first result is "${label}"`);
      check(landed.to === to, `admin ${width} "${query}": Enter opens ${to}`);
      if (landed.part) check(landed.part.exists && landed.part.inView, `admin ${width} "${query}": the #${new URL(page.url()).hash.slice(1)} part is on screen`);
      if (["limits", "php settings", "ssl"].includes(query)) await shot(page, `${name}-landed`);
    }
    check(errors.length === 0, `admin ${width} "${query}": no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
    await context.close();
  }
}

// The sidebar's labels and API tokens under Security, at 1440 and in the phone menu.
const expectSidebar = (text) => /Server[\s\S]*Backups[\s\S]*Health/.test(text) && /This panel[\s\S]*Security[\s\S]*API tokens[\s\S]*Settings/.test(text) && !/\bServer\s*\n\s*Server\b/.test(text);
for (const width of only ? [] : [1440, 390]) {
  say(`== admin ${width}px: sidebar`);
  const { context, page, errors } = await open("admin", width);
  await go(page, "/");
  if (width < 768) { await page.getByRole("button", { name: "Menu" }).click(); await page.waitForTimeout(600); }
  const nav = page.locator('nav[aria-label="Panel sections"]').last();
  const text = await nav.innerText();
  say(`  sidebar: ${text.replace(/\n+/g, " | ")}`);
  check(expectSidebar(text), `admin ${width} sidebar: Server holds Backups and Health; This panel holds Security › API tokens, Settings, Updates`);
  const labels = await nav.locator("a").evaluateAll((as) => as.map((a) => a.textContent.trim()));
  check(!labels.includes("Server"), `admin ${width} sidebar: no entry is labelled "Server" under the Server heading`);
  await shot(page, `admin-${width}-sidebar`);
  await nav.getByRole("link", { name: "API tokens" }).click();
  await settle(page);
  say(`  API tokens link -> ${where(page)} h1="${(await page.locator("h1").first().innerText().catch(() => "")).trim()}"`);
  check(where(page) === "/security/api-tokens", `admin ${width} sidebar: API tokens under Security opens /security/api-tokens`);
  if (width < 768) { await page.getByRole("button", { name: "Menu" }).click(); await page.waitForTimeout(600); }
  const lit = await page.locator('nav[aria-label="Panel sections"]').last().locator('[aria-current="page"]').allInnerTexts();
  say(`  lit on API tokens: ${lit.join(" | ")}`);
  check(lit.some((t) => /API tokens/.test(t)), `admin ${width} sidebar: API tokens is lit on its page`);
  await shot(page, `admin-${width}-api-tokens`);
  await page.goto(`${origin}/server`, { waitUntil: "domcontentloaded" }); await settle(page);
  say(`  /server: title="${await page.title()}" h1="${(await page.locator("h1").first().innerText().catch(() => "")).trim()}"`);
  check(errors.length === 0, `admin ${width} sidebar: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  await context.close();
}
// The sidebar's filter: "token" leaves Security › API tokens (1440).
if (!only) {
  const { context, page } = await open("admin", 1440);
  await go(page, "/");
  await page.locator(tid("menu-search")).fill("token");
  await page.waitForTimeout(400);
  const text = await page.locator('nav[aria-label="Panel sections"]').last().innerText();
  say(`  sidebar filter "token": ${text.replace(/\n+/g, " | ").slice(0, 300)}`);
  check(/Security[\s\S]*API tokens/.test(text), `admin 1440 sidebar filter "token": Security › API tokens`);
  await shot(page, "admin-1440-sidebar-filter-token");
  await context.close();
}

// ---- The customer ------------------------------------------------------------------
// alice has shop and bakery; with several websites a tool opens the first by domain (bakery).
const customerWords = [
  ["ftp", "File manager", "/websites/files"],
  ["ssl", "bakery.example.com › Domains and SSL", tab(bakery, "domains")],
  ["back", "bakery.example.com › Backups", tab(bakery, "backups")],
  ["password", "Password and security", "/account"],
  ["php settings", "bakery.example.com › PHP settings", tab(bakery, "settings", "php-settings")],
  ["upload size", "bakery.example.com › PHP settings", tab(bakery, "settings", "php-settings")],
  ["memory_limit", "bakery.example.com › PHP settings", tab(bakery, "settings", "php-settings")],
  ["limits", null, null],
  ["package", "", null],
];
for (const width of [1440, 390]) {
  say(`== customer ${width}px: header search`);
  for (const [query, label, to] of customerWords) {
    if (!wanted(`customer:${query}`)) continue;
    const { context, page, w, errors } = await open("customer", width);
    await go(page, "/");
    const found = await search(page, width, query);
    const name = `customer-${width}-search-${query.replace(/\s+/g, "-")}`;
    await shot(page, name);
    if (label === "") {
      say(`  "${query}": first=(none) empty="${found.empty}"`);
      check(!found.first && /no hosting plans or packages here/.test(found.empty) && /Example Hosting/.test(found.empty), `customer ${width} "${query}": nothing is found, and the empty list says the limits are on the website's Overview and who can change them`);
    } else if (label === null) {
      say(`  "${query}": first="${found.first}" (${found.firstId})`);
      check(!/› Limits$|^Limits$|PHP version/.test(found.first), `customer ${width} "${query}": no Limits or PHP version tool is offered (first: "${found.first}")`);
    } else {
      const landed = await enter(page);
      say(`  "${query}": first="${found.first}" (${found.firstId}) Enter -> ${landed.to} h1="${landed.h1}"${landed.part ? ` part=${JSON.stringify(landed.part)}` : ""}`);
      check(found.first.startsWith(label), `customer ${width} "${query}": first result is "${label}"`);
      check(landed.to === to, `customer ${width} "${query}": Enter opens ${to}`);
      if (landed.part) {
        check(landed.part.exists && landed.part.inView, `customer ${width} "${query}": the PHP settings part is on screen`);
        const php = (await page.locator(tid("php-settings")).first().innerText().catch(() => "")).replace(/\s+/g, " ").slice(0, 240);
        say(`    PHP settings part: ${php}`);
        await shot(page, `${name}-landed`);
      }
      check(w.refused.length === 0, `customer ${width} "${query}": the panel asked for nothing a customer may not read${w.refused.length ? ` (${[...new Set(w.refused)].join(", ")})` : ""}`);
    }
    check(errors.length === 0, `customer ${width} "${query}": no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
    await context.close();
  }
}

await browser.close();
const failed = results.filter((r) => !r.ok);
say(`\n${results.length - failed.length} PASS, ${failed.length} FAIL`);
writeFileSync(join(outDir, only ? "proof-transcript-subset.txt" : "proof-transcript.txt"), `${transcript.join("\n")}\n`);
process.exit(failed.length ? 1 : 0);
