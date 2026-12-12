// Browser proof for unit u01-customer-finds-own (batch ux-batch-q): a
// customer finds its own website's settings and problems.
//   1. A customer reaches its website's read-only PHP settings from the
//      website page's tab bar (Settings), with no admin control on it.
//   2. On Home each website's name opens its page, and the card picked at
//      first (the website the tools open) is the one the attention list
//      leads with.
//   3. A failed backup of the customer's own website is in Needs attention,
//      with what happened, why and a next step the customer can take.
//   And the admin's Settings tab still has its controls.
//
// Review fix (ux-q/fix): the Websites list carries each website's
// last_backup (bakery: failed; shop: succeeded three days ago). Home names
// the failed one from the list alone and reads no website's backups.
//
// Stand-in API answers only, copied from the UX audit's walk.mjs (which
// copied them from docs/proofs/*): every /api/ request is answered in the
// browser with synthetic JSON in the shapes of web/src/lib/*-api.ts; the PHP
// settings answers are the captured Go answers in docs/proofs/ux-php-settings.
// No panel server, no root broker, no dev VM. Nothing here is a secret: the
// CSRF value is 43 letters "c"; names are example.com.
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
// The website's own answer carries no last_backup: the list alone does.
const detail = ({ last_backup: _listOnly, ...s }) => ({ ...s, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [] });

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
// Each website's last backup, as GET /api/v1/websites/sites carries it and
// its Backups tab gives it: bakery's failed; shop's succeeded three days ago
// (old); oldblog's succeeded last night.
const lastBackupOf = (s) => s.account_id === B
  ? { kind: "backup", status: "failed", started_at: at(-9.5), finished_at: at(-9.4), actor: "scheduler", message: "The backup storage could not be reached.", step: "connect", detail: "ssh: connect to host backup.example.com port 22: connection timed out" }
  : s.account_id === A
    ? { kind: "backup", status: "succeeded", started_at: at(-72.5), finished_at: at(-72.45), actor: "scheduler", snapshot: "d".repeat(64), message: "The website and its databases were backed up." }
    : { kind: "backup", status: "succeeded", started_at: at(-9.5), finished_at: at(-9.45), actor: "scheduler", snapshot: "d".repeat(64), message: "The website and its databases were backed up." };
for (const s of Object.values(sites)) s.last_backup = lastBackupOf(s);
const backupsOf = (s) => {
  const base = { configured: true, ready: true, domain: s.domain, revision: s.revision, nightly_at: "02:30", timezone: "UTC", running: null, last_restore: null, last_drill: null, snapshots_error: "" };
  if (s.account_id === B) return { ...base, last_backup: lastBackupOf(s),
    snapshots: [snap("e", -33.5, 41 * mib), snap("f", -57.5, 40 * mib)] };
  const dbs = s.kind === "wordpress" ? [`${s.username}_wp`] : [];
  const h = s.account_id === A ? -72.5 : -9.5;
  return { ...base, last_backup: lastBackupOf(s),
    snapshots: [{ ...snap("d", h, 52 * mib), databases: dbs }, { ...snap("9", h - 24, 51 * mib), databases: dbs }, { ...snap("8", h - 48, 50 * mib), databases: dbs }] };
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

// ---- The checks ------------------------------------------------------------------
const results = [];
const check = (name, ok, detail = "") => { results.push({ name, ok: Boolean(ok) }); console.log(`${ok ? "PASS" : "FAIL"} ${name}${!ok && detail ? ` -- ${String(detail).slice(0, 500)}` : ""}`); };
const browser = await chromium.launch();

async function open(role, width) {
  const phone = width < 768;
  const who = role === "admin" ? adminSession : role === "viewas" ? viewAsSession : customerSession;
  const w = world(who);
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone });
  await serve(context, w);
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(`pageerror: ${String(e).slice(0, 300)}`));
  page.on("console", (m) => { if (m.type() === "error" && !/Failed to load resource/.test(m.text())) errors.push(`console: ${m.text().slice(0, 300)}`); });
  return { context, page, w, errors };
}
async function settle(page) {
  await page.waitForLoadState("networkidle", { timeout: 6000 }).catch(() => {});
  await page.waitForTimeout(400);
}
async function shot(page, name) {
  await page.evaluate(() => window.scrollTo(0, 0));
  await page.waitForTimeout(150);
  await page.screenshot({ path: join(shotsDir, `${name}.png`), fullPage: true });
  console.log(`  screenshot shots/${name}.png`);
}
const go = async (page, path) => { await page.goto(`${origin}${path}`, { waitUntil: "domcontentloaded" }); await settle(page); };
const clean = (s) => (s ?? "").replace(/\s+/g, " ").trim();
const path = (page) => new URL(page.url()).pathname;
const tabIds = (page) => page.locator('[data-testid="site-tabs"] [data-testid^="site-tab-"], [data-testid="site-tabs"] [data-testid^="site-section-"]')
  .evaluateAll((els) => [...new Set(els.map((e) => e.getAttribute("data-testid").replace(/^site-(tab|section)-/, "")))]);
const allTabs = ["overview", "domains", "files", "databases", "backups", "cron", "logs", "settings"];
// The website page's Settings section, by the tab bar (wide) or the Section menu (phone).
async function openSettings(page, width) {
  if (width >= 768) await page.getByTestId("site-tab-settings").click();
  else { await page.getByTestId("site-sections-button").click(); await page.getByTestId("site-section-settings").click(); }
  await page.waitForURL(`**/settings`, { timeout: 10000 });
  await settle(page);
}

for (const width of [1440, 390]) {
  // ---- Customer Home ----
  {
    const { context, page, w, errors } = await open("customer", width);
    await go(page, "/");
    await page.getByTestId("customer-home").waitFor({ timeout: 15000 });
    await page.getByTestId(`customer-attention-backup-${B}`).waitFor({ timeout: 10000 }).catch(() => {});
    await settle(page);
    await shot(page, `customer-${width}-home`);
    const item = page.getByTestId(`customer-attention-backup-${B}`);
    const said = clean(await item.innerText().catch(() => ""));
    console.log(`  the item says: ${said}`);
    check(`customer ${width} Home: bakery.example.com's failed backup is in Needs attention`, (await item.count()) === 1 && said.includes("bakery.example.com: the last backup failed"), said);
    check(`customer ${width} Home: it says when and why it failed, from the list alone (no claim about backups it did not list)`, /It failed .+\. The backup storage could not be reached\./.test(said) && !said.includes("There is no backup") && !said.includes("The newest backup"), said);
    check(`customer ${width} Home: its next step is one the customer can take, naming the host`, said.includes("The nightly backup tries again tonight. If it keeps failing, contact Example Hosting (your host)."), said);
    const openBackups = item.getByRole("link", { name: "Open Backups" });
    check(`customer ${width} Home: its button opens bakery.example.com's Backups tab`, (await openBackups.count()) === 1 && (await openBackups.getAttribute("href")) === `/websites/sites/${B}/backups`);
    check(`customer ${width} Home: no admin words in it`, !/whoever runs|this server|Server page|Settings|Customers/.test(said), said);
    // shop.example.com's last backup succeeded three days ago: it is not a failed backup.
    check(`customer ${width} Home: shop.example.com's old but succeeded backup is not called failed`, (await page.getByTestId(`customer-attention-backup-${A}`).count()) === 0 && !clean(await page.getByTestId("customer-home").innerText()).includes("shop.example.com: the last backup failed"));
    const attention = await page.locator('[data-testid^="customer-attention-"][data-tone]').evaluateAll((els) => els.map((e) => e.getAttribute("data-testid")));
    console.log(`  Needs attention: ${attention.join(", ")}`);
    check(`customer ${width} Home: the failed backup leads (broken now), the certificate and disk of shop.example.com follow`, attention[0] === `customer-attention-backup-${B}` && attention.slice(1).every((t) => t.endsWith(A)) && attention.length >= 2, attention.join());
    check(`customer ${width} Home: "Nothing needs attention" is not shown`, (await page.getByTestId("customer-all-clear").count()) === 0);
    const marks = async () => page.evaluate(() => ({
      order: [...document.querySelectorAll('[data-testid="customer-website"]')].map((e) => e.getAttribute("data-account-id")),
      working: [...document.querySelectorAll('[data-testid="customer-website"][data-working="true"]')].map((e) => e.getAttribute("data-account-id")).join(),
      pressed: [...document.querySelectorAll('[data-testid="customer-website-pick"][aria-pressed="true"]')].map((e) => e.closest('[data-testid="customer-website"]').getAttribute("data-account-id")).join(),
      tools: document.querySelector('[data-testid="customer-tools"]')?.getAttribute("data-account-id"),
    }));
    const first = await marks();
    check(`customer ${width} Home: the first card, "Working on" and the tools are the website the attention list leads with`, first.order[0] === B && first.working === B && first.pressed === B && first.tools === B, JSON.stringify(first));
    const names = await page.getByTestId("customer-card-name").evaluateAll((els) => els.map((a) => [a.textContent.trim(), a.getAttribute("href")]));
    check(`customer ${width} Home: each card's name is a link to its website's page`, JSON.stringify(names) === JSON.stringify([["bakery.example.com", `/websites/sites/${B}`], ["shop.example.com", `/websites/sites/${A}`]]), JSON.stringify(names));
    // The name is above the card's toggle: a click on it reaches the link.
    const shopName = page.getByTestId("customer-card-name").filter({ hasText: "shop.example.com" });
    await shopName.scrollIntoViewIfNeeded();
    const onTop = await shopName.evaluate((a) => { const r = a.getBoundingClientRect(); const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2); return hit === a || a.contains(hit); });
    check(`customer ${width} Home: the name is not covered by the card's toggle`, onTop);
    // The card's body still picks it: a click where its state line is.
    const shopCard = page.locator(`[data-testid="customer-website"][data-account-id="${A}"]`);
    const state = await shopCard.getByText("Running", { exact: true }).first().boundingBox();
    await page.mouse.click(state.x + state.width / 2, state.y + state.height / 2);
    await page.waitForTimeout(300);
    const picked = await marks();
    // Home's own reads, before any website page is opened.
    const homeReads = [...w.requests];
    check(`customer ${width} Home: a click on the card's body picks it and stays on Home`, path(page) === "/" && picked.working === A && picked.pressed === A && picked.tools === A, JSON.stringify(picked));
    await shot(page, `customer-${width}-home-shop-picked`);
    await shopName.click();
    await page.waitForURL(`**/websites/sites/${A}`, { timeout: 10000 }).catch(() => {});
    await settle(page);
    const title = clean(await page.locator("h1").first().innerText().catch(() => ""));
    check(`customer ${width} Home: a click on shop.example.com's name opens its page`, path(page) === `/websites/sites/${A}` && title.includes("shop.example.com"), `${path(page)} ${title}`);
    await shot(page, `customer-${width}-shop-from-home`);
    const backupReads = homeReads.filter((r) => /^GET \/api\/v1\/websites\/sites\/[0-9a-f]{32}\/backups/.test(r));
    console.log(`  Home's reads: ${[...new Set(homeReads)].join(", ")}`);
    check(`customer ${width} Home: Home read the Websites list and no website's backups`, homeReads.includes("GET /api/v1/websites/sites") && backupReads.length === 0, backupReads.join());
    check(`customer ${width} Home: nothing refused, changed or unanswered, no errors`, w.refused.length === 0 && w.posts.length === 0 && w.unanswered.length === 0 && errors.length === 0, JSON.stringify({ refused: w.refused, posts: w.posts, unanswered: w.unanswered, errors }));
    await context.close();
  }

  // ---- Customer: the website page's Settings tab ----
  {
    const { context, page, w, errors } = await open("customer", width);
    await go(page, `/websites/sites/${A}`);
    await page.getByTestId("site-tabs").waitFor({ timeout: 15000 });
    const tabs = await tabIds(page);
    check(`customer ${width} website page: the tab bar has Settings, after Logs`, JSON.stringify(tabs) === JSON.stringify(allTabs), tabs.join());
    await openSettings(page, width);
    await page.getByTestId("php-settings").waitFor({ timeout: 10000 }).catch(() => {});
    await page.getByTestId("php-settings-list").waitFor({ timeout: 10000 }).catch(() => {});
    await settle(page);
    await shot(page, `customer-${width}-shop-settings`);
    const php = page.getByTestId("php-settings");
    check(`customer ${width} Settings: the PHP settings are there, to read`, (await php.count()) === 1 && (await php.getAttribute("data-mode")) === "read");
    const rows = await page.getByTestId("php-setting-row").count();
    // A setting left at PHP's default has no value of its own: its badge says so.
    const sources = await page.getByTestId("php-setting-source").allInnerTexts();
    check(`customer ${width} Settings: the six PHP settings are listed, each with where its value comes from and what is allowed`, rows === 6 && sources.length === rows && (await page.getByTestId("php-setting-range").count()) === rows, `rows=${rows} sources=${sources.join("|")}`);
    console.log(`  values shown: ${(await page.getByTestId("php-setting-value").allInnerTexts()).join(", ")}; sources: ${sources.join(", ")}`);
    const host = clean(await page.getByTestId("php-settings-host").innerText().catch(() => ""));
    check(`customer ${width} Settings: it says who can change them`, host === "Only Example Hosting (your host) can change these.", host);
    const none = clean(await page.getByTestId("site-settings-none").innerText().catch(() => ""));
    check(`customer ${width} Settings: it says the PHP version, suspending and deleting are the host's`, none === "Only Example Hosting (your host) can change the PHP version, suspend or delete this website.", none);
    const adminControls = {};
    for (const t of ["change-php-settings", "php-settings-form", "save-php-settings", "site-actions", "php-version-select", "change-php", "site-limits", "change-limits", "site-manage", "confirm-suspend"]) adminControls[t] = await page.getByTestId(t).count();
    check(`customer ${width} Settings: no admin control (Change PHP settings, PHP version, Limits, Suspend or delete)`, Object.values(adminControls).every((n) => n === 0), JSON.stringify(adminControls));
    const text = clean(await page.locator("main").innerText());
    // Run 1 also refused "this server": the PHP settings note (ux-php-settings) says php_value lines "are ignored on this server". Reported, not this unit's words.
    const adminWords = text.match(/whoever runs|Sifruno services|Server page|Customers page|service log/g) ?? [];
    check(`customer ${width} Settings: no admin words (whoever runs, the Sifruno services, admin pages)`, adminWords.length === 0, adminWords.join());
    console.log(`  "this server" on the tab: ${(text.match(/[^.]*this server[^.]*\./g) ?? []).join(" | ") || "none"}`);
    check(`customer ${width} Settings: nothing refused, changed or unanswered, no errors`, w.refused.length === 0 && w.posts.length === 0 && w.unanswered.length === 0 && errors.length === 0, JSON.stringify({ refused: w.refused, posts: w.posts, unanswered: w.unanswered, errors }));
    // Home and the website page agree: bakery.example.com's header says the last backup failed.
    await go(page, `/websites/sites/${B}`);
    await page.getByTestId("site-tabs").waitFor({ timeout: 15000 });
    await page.getByText("Last backup failed").first().waitFor({ timeout: 10000 }).catch(() => {});
    check(`customer ${width} bakery.example.com's page: its header says "Last backup failed", as Home does`, (await page.getByText("Last backup failed").count()) >= 1);
    await shot(page, `customer-${width}-bakery-overview`);
    // A partly deleted website is not the customer's here; the read-only tab is for its own websites only.
    await context.close();
  }

  // ---- The admin's Settings tab, unchanged ----
  {
    const { context, page, w, errors } = await open("admin", width);
    await go(page, `/websites/sites/${A}`);
    await page.getByTestId("site-tabs").waitFor({ timeout: 15000 });
    const tabs = await tabIds(page);
    check(`admin ${width} website page: the same eight tabs`, JSON.stringify(tabs) === JSON.stringify(allTabs), tabs.join());
    await openSettings(page, width);
    await page.getByTestId("site-actions").waitFor({ timeout: 10000 }).catch(() => {});
    await page.getByTestId("change-php-settings").waitFor({ timeout: 10000 }).catch(() => {});
    await page.getByTestId("change-limits").waitFor({ timeout: 10000 }).catch(() => {});
    await settle(page);
    await shot(page, `admin-${width}-shop-settings`);
    const counts = {};
    for (const t of ["site-actions", "php-version-select", "change-php-settings", "site-limits", "change-limits", "site-manage"]) counts[t] = await page.getByTestId(t).count();
    check(`admin ${width} Settings: PHP version, Change PHP settings, Limits and Suspend or delete are all there`, Object.values(counts).every((n) => n === 1), JSON.stringify(counts));
    check(`admin ${width} Settings: the PHP settings are the admin's to change`, (await page.getByTestId("php-settings").getAttribute("data-mode")) === "admin");
    check(`admin ${width} Settings: no customer words`, (await page.getByTestId("site-settings-none").count()) === 0 && (await page.getByTestId("php-settings-host").count()) === 0);
    // Home's own reads only, from here.
    w.requests.length = 0;
    await go(page, "/");
    await page.locator("h1").first().waitFor({ timeout: 15000 }).catch(() => {});
    await settle(page);
    await shot(page, `admin-${width}-home`);
    const adminBackupReads = w.requests.filter((r) => /^GET \/api\/v1\/websites\/sites\/[0-9a-f]{32}\/backups$/.test(r));
    check(`admin ${width} Home: the admin's Home, with no customer cards and no per-website backup reads`, (await page.getByTestId("customer-home").count()) === 0 && adminBackupReads.length === 0, adminBackupReads.join());
    check(`admin ${width}: nothing changed or unanswered, no errors`, w.posts.length === 0 && w.unanswered.length === 0 && errors.length === 0, JSON.stringify({ posts: w.posts, unanswered: w.unanswered, errors }));
    await context.close();
  }
}

// ---- An admin viewing as the customer sees what the customer sees ----
{
  const { context, page, w, errors } = await open("viewas", 1440);
  await go(page, `/websites/sites/${A}/settings`);
  await page.getByTestId("php-settings").waitFor({ timeout: 10000 }).catch(() => {});
  await settle(page);
  await shot(page, "viewas-1440-shop-settings");
  check("view as alice 1440 Settings: the tab bar has Settings and the PHP settings are read-only", JSON.stringify(await tabIds(page)) === JSON.stringify(allTabs) && (await page.getByTestId("php-settings").getAttribute("data-mode")) === "read"
    && (await page.getByTestId("site-actions").count()) === 0 && (await page.getByTestId("change-limits").count()) === 0 && (await page.getByTestId("site-manage").count()) === 0);
  check("view as alice 1440: nothing refused, changed or unanswered, no errors", w.refused.length === 0 && w.posts.length === 0 && w.unanswered.length === 0 && errors.length === 0, JSON.stringify({ refused: w.refused, posts: w.posts, unanswered: w.unanswered, errors }));
  await context.close();
}

await browser.close();
const failed = results.filter((r) => !r.ok);
console.log(`\n${results.length - failed.length} PASS, ${failed.length} FAIL`);
writeFileSync(join(outDir, "results.json"), JSON.stringify(results, null, 2));
process.exit(failed.length ? 1 : 0);
