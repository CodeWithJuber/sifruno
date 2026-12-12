// ux-followups u01 review fixes, proof: the batch's proof (proof-u01-first.mjs)
// with the review's wording, and the cases the review named.
//
// Items shown here:
// 1 certificates not set up (an alias with https "off", 10 days left): admin
//   Home and a customer's Home say so for every website whose certificate
//   is not renewed (the setting is the server's), with the step and who can
//   take it; the Overview says so for the website with the "off" alias.
// 2 a suspended website (10 days left) and one whose hosting account needs a
//   check: the Overview says the panel renews it once it runs again (or is
//   checked), not the DNS cause and "6 hours"; a customer reads that only
//   its host can act.
// 3 the retry sentence: "within 6 hours, or within a week if it could not
//   install the last certificate", the same on Home and the Overview.
// 4 no backup record: "The panel has no record of a backup of it." (no
//   "nothing to restore"); a customer checks its Backups tab, then its host.
// 5 a website whose hosting account needs a check, with an old backup, is
//   not named for backup on Home (the nightly backup skips it).
// 7 a customer's certificate not renewed because the folder changed: contact
//   the host and say what to tell them, on Home and the Domains tab notice,
//   with no link to Files.
// And the batch's own: old and never backed up on Home, the Main domain's
// card, the Backups page links.
//
// Stand-in answers only, in the pattern of ux-site-warnings/proof.mjs: every /api/
// request is answered in the browser with synthetic JSON shaped like the Go
// handlers (internal/api/websites.go Website and WebsiteDetail with
// last_backup, backup_websites.go WebsiteLastBackup, websites_domains.go
// WebsitePointTo and websiteAliases). No panel server, no broker, no dev VM.
// Nothing here is a secret: the CSRF value is 43 letters "c"; names are
// example.com.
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
const timezoneId = "UTC";

// ---- The server's customer table ----------------------------------------------
const table = JSON.parse(readFileSync(join(tree, "web/src/lib/customer-routes.json"), "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((r) => customerMay(table[r]));
const patterns = Object.keys(table).filter((k) => k.includes(" ")).map((k) => {
  const [method, path] = k.split(" ");
  return { key: k, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data --------------------------------------------------------------
const now = new Date();
const at = (hours) => new Date(now.getTime() + hours * 3600 * 1000).toISOString();
const second = (iso) => `${iso.slice(0, 19)}Z`;
const gib = 1024 ** 3, mib = 1024 ** 2;
const month = now.toISOString().slice(0, 7);
const usage = (used, limit, traffic) => ({ disk_used_bytes: used, disk_limit_bytes: limit, traffic_month: month, traffic_bytes: traffic, traffic_complete: true });
const run = (finishedHours) => ({ kind: "backup", status: "succeeded", started_at: second(at(finishedHours - 0.05)), finished_at: second(at(finishedHours)), actor: "scheduler", message: "The website and its databases were backed up." });
const lastNight = () => run(-9.45);

const website = (account_id, username, domain, change = {}) => ({
  account_id, username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: at(-24 * 36), revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: usage(Math.round(0.42 * gib), gib, Math.round(3.4 * gib)),
  aliases: [{ name: `www.${domain}`, https: "on" }], redirect_count: 0, last_backup: lastNight(), ...change,
});
const without = (o, key) => { const { [key]: _, ...rest } = o; return rest; };
const id = (n) => n.toString(16).padStart(32, "0");

// One server, backups set up: one website of each case. Certificates are set
// up here: no alias says "off".
const A = id(0xa1), G = id(0xa2), O = id(0xa3), N = id(0xa4), W = id(0xa5), K = id(0xa7);
const one = {
  // Renewal missed (10 days left), DNS the most common cause.
  [A]: website(A, "shopuser", "shop.example.com", { https: { on: true, not_after: at(24 * 10 - 1) } }),
  // Renewal missed, and the website's folder was changed.
  [G]: website(G, "folder", "folder.example.com", { https: { on: true, not_after: at(24 * 10 - 1) }, site_folder_changed: true }),
  // Last backup succeeded 4 days ago.
  [O]: website(O, "old", "old.example.com", { last_backup: run(-24 * 4 - 1) }),
  // No backup record, made 30 days ago.
  [N]: without(website(N, "never", "never.example.com", { created_at: at(-24 * 30) }), "last_backup"),
  // No backup record, made 2 hours ago: new, not named on Home.
  [W]: without(website(W, "fresh", "fresh.example.com", { created_at: at(-2) }), "last_backup"),
  // All well.
  [K]: website(K, "bakery", "bakery.example.com", { kind: "php", wordpress_version: "", admin_url: "", php_version: "8.3" }),
};
// Certificates not set up on this server (no --acme-email: no certificate
// manager). websiteAliases (internal/api/websites_domains.go) then says "off"
// for an alias the current certificate does not cover, "on" for one it does.
// F has such an alias; C's aliases are all covered, so its own read cannot
// tell. Both missed their renewal (10 days left).
const F = id(0xa6), C = id(0xa8);
const certsOff = {
  [F]: website(F, "plain", "plain.example.com", { https: { on: true, not_after: at(24 * 10 - 1) }, aliases: [{ name: "www.plain.example.com", https: "on" }, { name: "plain.example.net", https: "off" }] }),
  [C]: website(C, "covered", "covered.example.com", { https: { on: true, not_after: at(24 * 10 - 1) } }),
};
// Websites the renewal loop skips (Run in internal/acme/acme.go: not
// active): S suspended, R whose hosting account needs a check, both with 10
// days left; R's last backup is 4 days old (the nightly backup skips it:
// liveSites in internal/sitebackups/manager.go). D: a running website with
// an old backup, so Home's backup item is there to leave R out of.
const S = id(0xe1), R = id(0xe2), D = id(0xe3);
const idle = {
  [S]: website(S, "paused", "paused.example.com", { state: "suspended", https: { on: true, not_after: at(24 * 10 - 1) } }),
  [R]: website(R, "repair", "repair.example.com", { state: "recovery_required", https: { on: true, not_after: at(24 * 10 - 1) }, last_backup: run(-24 * 4 - 1) }),
  [D]: website(D, "older", "older.example.com", { last_backup: run(-24 * 5 - 1) }),
};
// Several: five old, four never (the Backups page names three, then "and N more").
const many = {};
["a", "b", "c", "d", "e"].forEach((c, i) => { const k = id(0xb0 + i); many[k] = website(k, `old${c}`, `old-${c}.example.com`, { last_backup: run(-24 * (3 + i) - 1) }); });
["f", "g", "h", "i"].forEach((c, i) => { const k = id(0xc0 + i); many[k] = without(website(k, `none${c}`, `none-${c}.example.com`, { created_at: at(-24 * 20) }), "last_backup"); });
// Backup storage not set up: no website has a last backup.
const off = {};
[["studio", "studio.example.com", -24 * 30], ["garden", "garden.example.com", -24 * 10], ["newer", "newer.example.com", -2]].forEach(([u, d, h], i) => { const k = id(0xd0 + i); off[k] = without(website(k, u, d, { created_at: at(h) }), "last_backup"); });
const worlds = { one, many, off, certsOff, idle };

const pointTo = { type: "A", address: "203.0.113.10" };
const detail = (s) => ({ ...s, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [], point_to: pointTo });

const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const restricted = (who) => who.role === "customer" || Boolean(who.view_as);

const hostContact = { name: "Example Hosting", email: "support@example.com", phone: "+1 555 0100", url: "https://help.example.com/", revision: 2 };
const budget = { month, cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 1200000, remaining_usd_micros: 8800000, approval_required: true, over_cap: false, reconciliation_required: false };
const updates = { installed: { version: "v0.9.1", release: true }, latest: { state: "found", tag: "v0.9.1", published_at: second(at(-48)), notes_url: "https://example.com/releases/v0.9.1", installable: true, checked_at: second(at(-1)) }, update_available: false, release_installable: false, can_update: true, run: null };
const alertsAnswer = { enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: second(at(-0.05)), last_delivery: null, revision: 2 };
// The Backups page's list (backup_websites.go lastBackups): failed, never,
// succeeded, then by domain.
const lastBackupsOf = (sites) => {
  const rank = { failed: 0, never: 1, succeeded: 2 };
  return Object.values(sites).map((s) => s.last_backup
    ? { account_id: s.account_id, domain: s.domain, status: s.last_backup.status, finished_at: s.last_backup.finished_at, actor: s.last_backup.actor, reason: "", next: "", technical: "" }
    : { account_id: s.account_id, domain: s.domain, status: "never", finished_at: null, actor: "", reason: "", next: "", technical: "" })
    .sort((a, b) => rank[a.status] - rank[b.status] || a.domain.localeCompare(b.domain));
};
const storageOf = (world, sites) => world === "off"
  ? { ready: true, public_key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleEx sifruno-backup", configured: false, target: null, password_saved: false, nightly_at: "02:30", timezone: "UTC", last_drill: null, last_prune: null }
  : { ready: true, public_key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleEx sifruno-backup", configured: true,
    target: { host: "backup.example.com", port: 22, user: "sifruno", path: "/srv/backups/panel1", host_keys: [] }, password_saved: true, nightly_at: "02:30", timezone: "UTC",
    last_drill: { account_id: K, domain: "bakery.example.com", passed: true, checked_at: second(at(-20)), files: 1830, message: "" }, last_prune: null,
    websites: lastBackupsOf(sites), websites_error: "" };
const backupsOf = (world, s) => {
  const dbs = s.kind === "wordpress" ? [`${s.username}_wp`] : [];
  const last = s.last_backup ?? null;
  return { configured: world !== "off", ready: true, domain: s.domain, revision: s.revision, nightly_at: "02:30", timezone: "UTC", running: null, last_restore: null, last_drill: null, snapshots_error: "",
    last_backup: last, snapshots: last ? [{ id: "d".repeat(64), time: last.started_at, bytes: 52 * mib, files: 1830, databases: dbs }] : [] };
};

// ---- The stand-in server ---------------------------------------------------------
async function serve(context, w) {
  await context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    w.requests.push(`${method} ${path}`);
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, detail, error = "") => json(status, { type: "about:blank", title: "Error", status, detail, error }, "application/problem+json");
    const sites = worlds[w.world];
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: true, address: "https://panel.example.com:8443" });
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
        items: [["lshttpd.service", "running"], ["mariadb.service", "running"], ["sifruno-hostbroker.service", "running"]].map(([n, st]) => ({ id: n, name: n, display_name: n, status: st, start_type: "automatic" })) });
      if (path === "/api/v1/websites/sites") return json(200, { sites: Object.values(sites) });
      if (path === "/api/v1/websites/jobs") return json(200, { jobs: [] });
      if (path === "/api/v1/websites/backup-storage") return json(200, storageOf(w.world, sites));
      if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
      if (path === "/api/v1/websites/migrations/stale-keys") return json(200, { keys: [] });
      if (path === "/api/v1/session/customers") return json(200, { items: [{ username: "alice", name: "Alice Example", email: "alice@example.com", websites: Object.keys(sites), disabled: false, setup: "done", setup_expires_at: null, created_at: at(-24 * 30) }], capacity: 500 });
      if (path === "/api/v1/session/tokens") return json(200, { items: [], capacity: 32 });
      if (path === "/api/v1/host-contact") return json(200, hostContact);
      if (path === "/api/v1/alerts") return json(200, alertsAnswer);
      if (path === "/api/v1/budget") return json(200, budget);
      if (path === "/api/v1/updates") return json(200, updates);
      if (path === "/api/v1/activity") return json(200, { items: [], next_cursor: "" });
      if (path === "/api/v1/accounts") return json(200, { items: [] });
      if (path === "/api/v1/accounts/capability") return json(200, { available: true, reason: "", backend: "linux-local", restrictions: [] });
      if (path === "/api/v1/sites") return json(200, { items: [] });
      const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})(\/.*)?$/.exec(path);
      if (m) {
        const s = sites[m[1]];
        if (!s) return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "That website was not found.", error: "website_not_found" }, "application/problem+json");
        const rest = m[2] ?? "";
        if (rest === "") return json(200, detail(s));
        if (rest === "/usage") return json(200, s.usage);
        if (rest === "/backups") return json(200, backupsOf(w.world, s));
        if (rest === "/dns-check") return json(200, { checked_at: second(at(0)), point_to: pointTo, names: [{ name: s.domain, state: "points_elsewhere", addresses: ["198.51.100.7"] }] });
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
const shots = [];
const notes = [];
const note = (line) => { notes.push(line); say(`NOTE ${line}`); };

async function open(role, width, world) {
  const phone = width < 768;
  const w = { who: role === "admin" ? adminSession : customerSession, world, requests: [], refused: [], unanswered: [] };
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone, timezoneId, locale: "en-US" });
  await serve(context, w);
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(`pageerror: ${String(e).slice(0, 300)}`));
  page.on("console", (m) => { if (m.type() === "error" && !/Failed to load resource/.test(m.text())) errors.push(`console: ${m.text().slice(0, 300)}`); });
  return { context, page, w, errors };
}
const settle = (page) => page.waitForTimeout(900);
const go = async (page, path) => { await page.goto(`${origin}${path}`, { waitUntil: "domcontentloaded" }); await page.locator("#page-title, h1").first().waitFor({ timeout: 15000 }).catch(() => {}); await settle(page); };
const shot = async (page, name, full = false) => { const file = `shots/${name}.png`; await page.screenshot({ path: join(outDir, file), fullPage: full }); shots.push(file); return file; };
const text = async (loc) => ((await loc.count()) ? (await loc.first().innerText()).replace(/\s+/g, " ").trim() : "");
const overflow = (page) => page.evaluate(() => ({ doc: document.documentElement.scrollWidth, body: document.body.scrollWidth, view: window.innerWidth }));
const noOverflow = (o) => o.doc <= o.view && o.body <= o.view;
const host = "Example Hosting (your host)";
const finish = async (label, page, w, errors) => {
  const o = await overflow(page);
  check(noOverflow(o), `${label}: no horizontal overflow (${o.doc}/${o.body} <= ${o.view})`);
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  check(w.refused.length === 0 && w.unanswered.length === 0, `${label}: every request answered, none refused${w.refused.length || w.unanswered.length ? ` (${[...w.refused, ...w.unanswered].join(", ")})` : ""}`);
};
// An attention item: its title, the rest of its text, and its link.
async function item(page, testId) {
  const li = page.locator(tid(testId));
  if (!(await li.count())) return undefined;
  const title = await text(li.locator("h3"));
  const all = await text(li);
  const a = li.locator("a");
  const link = (await a.count()) ? { label: await text(a), href: await a.first().getAttribute("href") } : undefined;
  return { title: title.replace(/^(Problem|Warning): /, ""), all, link };
}
const dnsRetry = "If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate.";
const oldWords = /The last backup is 4 days old, .+\./;
const offCause = "Certificates are not set up on this server, so the panel cannot renew it.";
const offStep = "Set up certificates on this server before then. The panel then renews it by itself.";
const say_ = (k, v) => say(`  ${k}: ${v ? `"${v.title}" | "${v.all}" | [${v.link?.label} -> ${v.link?.href}]` : "absent"}`);

// ---- Admin Home ------------------------------------------------------------------
for (const width of [1440, 390]) {
  const label = `admin ${width} Home (one of each)`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("admin", width, "one");
  await go(page, "/");
  await page.locator(tid("attention")).waitFor({ timeout: 15000 });
  const old = await item(page, "attention-backup-old");
  const never = await item(page, "attention-backup-never");
  const dns = await item(page, `attention-cert-${A}`);
  const folder = await item(page, `attention-cert-${G}`);
  for (const [k, v] of Object.entries({ old, never, dns, folder })) say_(k, v);
  check(old?.title === "old.example.com: not backed up for over 2 days", `${label}: the old backup is named, "not backed up for over 2 days"`);
  check(old && oldWords.test(old.all) && old.all.includes("Back it up from its Backups tab."), `${label}: it says how old, when, and what to do`);
  check(old?.link?.label === "Open its Backups tab" && old.link.href === `/websites/sites/${O}/backups`, `${label}: it links to the website's Backups tab`);
  check(never?.title === "never.example.com: no backup yet", `${label}: the website with no backup record is named, "no backup yet"`);
  check(never?.all.includes("The panel has no record of a backup of it. Back it up from its Backups tab.") && never.link?.href === `/websites/sites/${N}/backups`, `${label}: "The panel has no record of a backup of it", with its Backups tab`);
  const attention = await text(page.locator(tid("attention")));
  check(!/There is no backup of the website yet|nothing to restore/.test(attention), `${label}: no "There is no backup of the website yet", no "nothing to restore"`);
  check(!attention.includes("fresh.example.com"), `${label}: the website made 2 hours ago is not named`);
  check(dns?.title === "shop.example.com: certificate not renewed", `${label}: the certificate not renewed is named`);
  check(dns && new RegExp(`Ends .+\\. The panel does not show why\\. The most common cause is that shop\\.example\\.com no longer points at this server\\. ${dnsRetry.replace(/[.;,]/g, (c) => `\\${c}`)}`).test(dns.all), `${label}: DNS: the panel does not show why, DNS the most common cause, 6 hours or a week`);
  check(dns?.link?.label === "Open Domains and SSL" && dns.link.href === `/websites/sites/${A}/domains`, `${label}: DNS: it links to Domains and SSL`);
  check(folder?.all.includes("The website's folder was changed from inside the hosting account, so the panel cannot install a new certificate. Next step: fix the folder on the website's Settings tab."), `${label}: folder: the folder is the cause, with the step`);
  check(folder?.link?.label === "Open Settings" && folder.link.href === `/websites/sites/${G}/settings`, `${label}: folder: it links to the website's Settings`);
  check(!attention.includes("Certificates are not set up"), `${label}: with certificates set up, no item says they are not`);
  check(!/a month before|every few hours|within a day/.test(attention), `${label}: no "a month before", "every few hours" or "within a day"`);
  await shot(page, `home-admin-${width}-one`);
  await shot(page, `home-admin-${width}-one-full`, true);
  await finish(label, page, w, errors);
  await context.close();
}
for (const width of [1440, 390]) {
  const label = `admin ${width} Home (certificates not set up)`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("admin", width, "certsOff");
  await go(page, "/");
  await page.locator(tid("attention")).waitFor({ timeout: 15000 });
  const plain = await item(page, `attention-cert-${F}`);
  const covered = await item(page, `attention-cert-${C}`);
  for (const [k, v] of Object.entries({ plain, covered })) say_(k, v);
  for (const [v, s, why] of [[plain, F, "the website with the \"off\" alias"], [covered, C, "a website whose own aliases cannot tell (the setting is the server's)"]]) {
    const domain = worlds.certsOff[s].domain;
    check(v?.title === `${domain}: certificate not renewed`, `${label}: ${why}: named, "certificate not renewed"`);
    check(v && new RegExp(`^.*Ends .+\\. ${offCause.replace(/[.,]/g, (c) => `\\${c}`)} Next step: set up certificates on this server before then\\. The panel then renews it by itself\\.`).test(v.all), `${label}: ${why}: certificates are not set up, with the step`);
    check(v?.link?.label === "Open Domains and SSL" && v.link.href === `/websites/sites/${s}/domains`, `${label}: ${why}: it links to Domains and SSL (the installer's command)`);
  }
  const attention = await text(page.locator(tid("attention")));
  check(!/most common cause|6 hours/.test(attention), `${label}: no DNS cause, no "6 hours"`);
  await shot(page, `home-admin-${width}-certs-off`);
  await finish(label, page, w, errors);
  await context.close();
}
for (const width of [1440, 390]) {
  const label = `admin ${width} Home (suspended, needs a check)`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("admin", width, "idle");
  await go(page, "/");
  await page.locator(tid("attention")).waitFor({ timeout: 15000 });
  const old = await item(page, "attention-backup-old");
  const repair = await item(page, `attention-site-${R}`);
  for (const [k, v] of Object.entries({ old, repair })) say_(k, v);
  check(old?.title === "older.example.com: not backed up for over 2 days" && old.link?.href === `/websites/sites/${D}/backups`, `${label}: the running website with an old backup is named alone`);
  const attention = await text(page.locator(tid("attention")));
  check(!/repair\.example\.com: not backed up|2 websites not backed up/.test(attention) && !old?.all.includes("repair.example.com"), `${label}: the website that needs a check is not named for backup`);
  check(repair?.title === "repair.example.com needs repair" && repair.link?.href === `/websites/sites/${R}`, `${label}: it has its own item, to its page`);
  await shot(page, `home-admin-${width}-idle`);
  await finish(label, page, w, errors);
  await context.close();
}
for (const width of [1440, 390]) {
  const label = `admin ${width} Home (several)`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("admin", width, "many");
  await go(page, "/");
  await page.locator(tid("attention")).waitFor({ timeout: 15000 });
  const old = await item(page, "attention-backup-old");
  const never = await item(page, "attention-backup-never");
  for (const [k, v] of Object.entries({ old, never })) say_(k, v);
  check(old?.title === "5 websites not backed up for over 2 days", `${label}: one item for the five old backups`);
  check(old?.all.includes("old-a.example.com (3 days), old-b.example.com (4 days), old-c.example.com (5 days) and 2 more. Back each one up from its Backups tab."), `${label}: three named with their days, then "and 2 more"`);
  check(old?.link?.label === "Open Backups" && old.link.href === "/server/backups", `${label}: it opens the Backups page`);
  check(never?.title === "4 websites have no backup yet" && never.all.includes("none-f.example.com, none-g.example.com, none-h.example.com and 1 more. Back each one up from its Backups tab.") && never.link?.href === "/server/backups", `${label}: one item for the four never backed up, with the Backups page`);
  await shot(page, `home-admin-${width}-many`);
  await finish(label, page, w, errors);
  await context.close();
}
for (const width of [1440, 390]) {
  const label = `admin ${width} Home (backup storage not set up)`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("admin", width, "off");
  await go(page, "/");
  await page.locator(tid("attention")).waitFor({ timeout: 15000 });
  const offItem = await item(page, "attention-backups-off");
  say(`  backups-off: ${offItem ? `"${offItem.title}" | "${offItem.all}"` : "absent"}`);
  check(offItem?.title === "No website is backed up", `${label}: "No website is backed up", as before`);
  check(await page.locator(tid("attention-backup-never")).count() === 0 && await page.locator(tid("attention-backup-old")).count() === 0, `${label}: no item per website beside it`);
  await shot(page, `home-admin-${width}-off`);
  await finish(label, page, w, errors);
  await context.close();
}

// ---- A customer's Home ----------------------------------------------------------
const ownTabs = async (page, sites) => {
  const hrefs = await page.locator(`${tid("customer-attention")} a`).evaluateAll((as) => as.map((a) => a.getAttribute("href")));
  return { hrefs, ok: hrefs.every((h) => /^\/websites\/sites\/[0-9a-f]{32}\/(files|databases|backups|domains)$/.test(h) && Object.keys(sites).includes(h.split("/")[3])) };
};
for (const width of [1440, 390]) {
  const label = `customer ${width} Home (one of each)`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("customer", width, "one");
  await go(page, "/");
  await page.locator(tid("customer-attention")).waitFor({ timeout: 15000 });
  const old = await item(page, `customer-attention-backup-${O}`);
  const never = await item(page, `customer-attention-backup-${N}`);
  const dns = await item(page, `customer-attention-cert-${A}`);
  const folder = await item(page, `customer-attention-cert-${G}`);
  const folderItem = await item(page, `customer-attention-folder-${G}`);
  for (const [k, v] of Object.entries({ old, never, dns, folder, folderItem })) say_(k, v);
  check(old?.title === "old.example.com: not backed up for over 2 days" && oldWords.test(old.all), `${label}: the old backup is named, with how old and when`);
  check(old?.all.includes(`Only ${host} can run a backup now. Contact ${host}.`), `${label}: only the host, by name, can run a backup now`);
  check(old?.link?.label === "Open Backups" && old.link.href === `/websites/sites/${O}/backups`, `${label}: it links to the website's Backups tab`);
  check(never?.title === "never.example.com: no backup yet" && never.all.includes("The panel has no record of a backup of it.") && never.all.includes(`Check its Backups tab. If no backup is listed there, contact ${host}.`), `${label}: no backup record: check its Backups tab, then the host`);
  check(never?.link?.label === "Open Backups" && never.link.href === `/websites/sites/${N}/backups`, `${label}: it links to its Backups tab`);
  const attention = await text(page.locator(tid("customer-attention")));
  check(!/nothing to restore|There is no backup of the website yet/.test(attention), `${label}: no "nothing to restore"`);
  check(!attention.includes("fresh.example.com"), `${label}: the website made 2 hours ago is not named`);
  check(dns && /It ends .+\. The panel does not show why\. The most common cause is that shop\.example\.com no longer points at your website\./.test(dns.all) && dns.all.includes(`Check in Domains and SSL that shop.example.com still points at your website. ${dnsRetry} If it already points here, contact ${host} now: only they can see why.`), `${label}: DNS: the cause and the check, 6 hours or a week`);
  check(dns?.link?.label === "Open Domains and SSL" && dns.link.href === `/websites/sites/${A}/domains`, `${label}: DNS: it links to Domains and SSL`);
  check(folder?.all.includes("The website's folder, public_html, was renamed, replaced or removed, or its permissions changed, so the panel cannot install a new certificate.") && folder.all.includes(`Next step: contact ${host} before then, and tell them the website's folder, public_html, was changed. Then the panel tries again by itself, within a week.`), `${label}: folder: contact the host, and what to tell them`);
  check(folder && !folder.link && !folder.all.includes("Files"), `${label}: folder: no link, no Files`);
  check(folderItem?.all.includes(`Put public_html back as it was. If you cannot, contact ${host}.`), `${label}: the folder's own item still says the host is who to contact`);
  check(!/a month before|every few hours|within a day|this server|Settings/.test(attention), `${label}: no old promise, no "this server", no Settings`);
  const tabs = await ownTabs(page, one);
  check(tabs.hrefs.length > 0 && tabs.ok, `${label}: every link is one of its own websites' tabs (${tabs.hrefs.length})`);
  check(await page.locator(tid("customer-all-clear")).count() === 0, `${label}: not "Nothing needs attention"`);
  await shot(page, `home-customer-${width}-one`);
  await shot(page, `home-customer-${width}-one-full`, true);
  await finish(label, page, w, errors);
  await context.close();
}
for (const width of [1440, 390]) {
  const label = `customer ${width} Home (certificates not set up)`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("customer", width, "certsOff");
  await go(page, "/");
  await page.locator(tid("customer-attention")).waitFor({ timeout: 15000 });
  const plain = await item(page, `customer-attention-cert-${F}`);
  const covered = await item(page, `customer-attention-cert-${C}`);
  for (const [k, v] of Object.entries({ plain, covered })) say_(k, v);
  for (const [v, s, why] of [[plain, F, "the website with the \"off\" alias"], [covered, C, "a website whose own aliases cannot tell"]]) {
    const domain = worlds.certsOff[s].domain;
    check(v?.title === `${domain}: certificate not renewed` && /It ends .+\. Certificates are not set up on your website's server, so the panel cannot renew it\./.test(v.all), `${label}: ${why}: certificates are not set up on its server`);
    check(v?.all.includes(`Contact ${host} before then. Only ${host} can set up certificates on your website's server.`), `${label}: ${why}: contact the host, only they can set it up`);
    check(v && !v.link, `${label}: ${why}: no link`);
  }
  const attention = await text(page.locator(tid("customer-attention")));
  check(!/most common cause|6 hours|this server|Settings/.test(attention), `${label}: no DNS cause, no "6 hours", no "this server", no Settings`);
  await shot(page, `home-customer-${width}-certs-off`);
  await finish(label, page, w, errors);
  await context.close();
}
for (const width of [1440, 390]) {
  const label = `customer ${width} Home (suspended, needs a check)`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("customer", width, "idle");
  await go(page, "/");
  await page.locator(tid("customer-attention")).waitFor({ timeout: 15000 });
  const paused = await item(page, `customer-attention-suspended-${S}`);
  const repair = await item(page, `customer-attention-check-${R}`);
  const older = await item(page, `customer-attention-backup-${D}`);
  for (const [k, v] of Object.entries({ paused, repair, older })) say_(k, v);
  check(paused?.title === "paused.example.com is suspended" && repair?.title === "repair.example.com needs a check", `${label}: the suspended website and the one that needs a check each have their item`);
  check(older?.title === "older.example.com: not backed up for over 2 days", `${label}: the running website with an old backup is named`);
  check(await page.locator(tid(`customer-attention-backup-${R}`)).count() === 0, `${label}: the website that needs a check is not named for backup`);
  await shot(page, `home-customer-${width}-idle`);
  await finish(label, page, w, errors);
  await context.close();
}
for (const width of [1440, 390]) {
  const label = `customer ${width} Home (backup storage not set up)`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("customer", width, "off");
  await go(page, "/");
  await page.locator(`${tid("customer-attention")}, ${tid("customer-all-clear")}`).first().waitFor({ timeout: 15000 });
  const ids = await page.locator(`${tid("customer-attention")} li`).evaluateAll((lis) => lis.map((li) => li.getAttribute("data-testid")));
  const titles = await page.locator(`${tid("customer-attention")} li h3`).allInnerTexts();
  say(`  items: ${JSON.stringify(titles.map((t) => t.replace(/^(Problem|Warning): /, "")))}`);
  const [s1, s2, s3] = Object.keys(off);
  check(ids.includes(`customer-attention-backup-${s1}`) && ids.includes(`customer-attention-backup-${s2}`), `${label}: each website older than 2 days is named, "no backup yet"`);
  check(!ids.includes(`customer-attention-backup-${s3}`), `${label}: the website made 2 hours ago is not`);
  check(await page.locator(tid("customer-all-clear")).count() === 0, `${label}: not "Nothing needs attention" while nothing is backed up`);
  await shot(page, `home-customer-${width}-off`);
  await finish(label, page, w, errors);
  await context.close();
}

// ---- The website's Overview: the same words ------------------------------------------
const overviewCases = [
  ["one", O, "old"], ["one", N, "never"], ["one", A, "dns"], ["one", G, "folder"],
  ["certsOff", F, "certs-off"], ["certsOff", C, "certs-off-cannot-tell"],
  ["idle", S, "suspended"], ["idle", R, "needs-check"],
];
for (const role of ["admin", "customer"]) for (const width of [1440, 390]) {
  const label = `${role} ${width} Overview`;
  say(`== ${label}`);
  for (const [world, site, key] of overviewCases) {
    const { context, page, w, errors } = await open(role, width, world);
    await go(page, `/websites/sites/${site}`);
    await page.locator(tid("website-https")).waitFor({ timeout: 15000 }).catch(() => {});
    await page.waitForTimeout(600);
    const check_ = key === "old" || key === "never" ? "backups" : "https";
    const line = page.locator(`${tid("health-line")}[data-check="${check_}"]`);
    const state = (await line.count()) ? await line.first().getAttribute("data-state") : "absent";
    const words = await text(line);
    const fix = line.locator(tid("health-fix"));
    const fixTo = (await fix.count()) ? await fix.first().getAttribute("href") : undefined;
    const hostWords = await text(line.locator(tid("health-host")));
    say(`  ${key}: ${check_} ${state} "${words}" [fix -> ${fixTo}] [host: ${hostWords}]`);
    const tab = (t) => `/websites/sites/${site}/${t}`;
    const admin = role === "admin";
    if (key === "old") check(state === "attention" && /The last backup is 4 days old, .+\. Backups run every night at 02:30\./.test(words), `${label} ${key}: "The last backup is 4 days old", as Home says it`);
    if (key === "never") check(state === "attention" && /No backup yet\. Backups run every night at 02:30\./.test(words), `${label} ${key}: "No backup yet" (from the Backups tab's own list)`);
    if (key === "dns") check(state === "attention" && words.includes(`The panel does not show why. The most common cause is that shop.example.com no longer points at this server. ${dnsRetry}`) && !/a month before|every few hours/.test(words) && fixTo === tab("domains"), `${label} ${key}: the DNS cause, 6 hours or a week, Domains and SSL`);
    if (key === "folder") {
      if (admin) check(state === "attention" && words.includes("The website's folder was changed from inside the hosting account, so the panel cannot install a new certificate. Fix the folder on the website's Settings tab. Then the panel tries again by itself, within a week.") && fixTo === tab("settings"), `${label} ${key}: the folder is the cause, with Settings`);
      else check(state === "attention" && words.includes("The website's folder, public_html, was renamed, replaced or removed, or its permissions changed, so the panel cannot install a new certificate.") && !/Put the old public_html back in Files\. Then the panel tries again/.test(words) && fixTo === tab("domains"), `${label} ${key}: the folder is the cause; Domains and SSL, whose notice names the host, not Files`);
    }
    if (key === "certs-off") {
      if (admin) check(state === "attention" && words.includes(`${offCause} ${offStep}`) && !/most common cause|6 hours/.test(words) && fixTo === tab("domains"), `${label} ${key}: certificates are not set up, with the step and Domains and SSL`);
      else check(state === "attention" && words.includes(offCause) && hostWords === `Only ${host} can set up certificates on this server.` && !/most common cause|6 hours/.test(words) && fixTo === undefined, `${label} ${key}: certificates are not set up; only the host can set them up`);
    }
    if (key === "certs-off-cannot-tell") note(`${label} ${key}: covered.example.com, whose aliases are all covered, on a server without certificates: the Overview's own read cannot tell, so it says: "${words}"`);
    if (key === "suspended") {
      const cause = "The website is suspended, and the panel renews certificates only for websites that are running.";
      const after = "Once it runs again, the panel tries to renew it by itself.";
      if (admin) check(state === "attention" && words.includes(`${cause} Resume the website on its Settings tab before then. ${after}`) && !/most common cause|6 hours|every try/.test(words) && fixTo === tab("settings"), `${label} ${key}: suspended: renewed once it runs again; resume it on Settings`);
      else check(state === "attention" && words.includes(`${cause} ${after}`) && hostWords === `Only ${host} can resume it.` && !/most common cause|6 hours|every try|Settings/.test(words) && fixTo === undefined, `${label} ${key}: suspended: renewed once it runs again; only the host can resume it`);
    }
    if (key === "needs-check") {
      const cause = "The hosting account needs a check, and until then the panel does not renew the website's certificate.";
      const after = "Once it is checked, the panel tries to renew it by itself.";
      if (admin) check(state === "attention" && words.includes(`${cause} Check the hosting account before then; the website's Settings tab says what it needs. ${after}`) && !/most common cause|6 hours|every try/.test(words) && fixTo === tab("settings"), `${label} ${key}: needs a check: renewed once it is checked; Settings`);
      else check(state === "attention" && words.includes(`${cause} ${after}`) && hostWords === `Only ${host} can run that check.` && !/most common cause|6 hours|every try|Settings/.test(words) && fixTo === undefined, `${label} ${key}: needs a check: renewed once it is checked; only the host can run it`);
    }
    await line.first().scrollIntoViewIfNeeded().catch(() => {});
    await shot(page, `overview-${role}-${width}-${key}`);
    await finish(`${label} ${key}`, page, w, errors);
    await context.close();
  }
}

// ---- Domains and SSL: the Main domain's card and the notice -------------------------
for (const role of ["admin", "customer"]) for (const width of [1440, 390]) {
  for (const [world, site, key, open_, whyWanted] of [["one", A, "certificates on", true, "dns"], ["certsOff", F, "certificates not set up", false, "certificates-off"], ["one", G, "folder changed", undefined, "folder-changed"]]) {
    const label = `${role} ${width} Domains and SSL (${key})`;
    say(`== ${label}`);
    const { context, page, w, errors } = await open(role, width, world);
    await go(page, `/websites/sites/${site}/domains`);
    await page.locator(tid("point-domain")).waitFor({ timeout: 15000 });
    const cardOpen = await page.locator(tid("point-domain")).evaluate((el) => el.open);
    const notice = page.locator(tid("certificate-not-renewed"));
    const why = await notice.getAttribute("data-why").catch(() => null);
    const next = await text(page.locator(tid("certificate-not-renewed-next")));
    const after = await text(page.locator(tid("certificate-not-renewed-after")));
    const goTo = await page.locator(tid("certificate-not-renewed-go")).count() ? await page.locator(tid("certificate-not-renewed-go")).first().getAttribute("href") : undefined;
    const noticeLinks = await notice.locator("a").evaluateAll((as) => as.map((a) => a.getAttribute("href")));
    say(`  card ${cardOpen ? "open" : "closed"}; notice: ${why}; next "${next}"; after "${after}"; go ${goTo}; links ${JSON.stringify(noticeLinks)}`);
    if (open_ !== undefined) check(cardOpen === open_, `${label}: the Main domain's card starts ${open_ ? "open" : "closed"}`);
    check(why === whyWanted, `${label}: the notice says ${whyWanted}`);
    if (whyWanted === "dns") check(after.startsWith(dnsRetry), `${label}: the retry is 6 hours or a week`);
    if (whyWanted === "certificates-off" && role === "customer") check(next === `Next step: contact ${host} before then. Only ${host} can set up certificates on this server.`, `${label}: contact the host before then; only they can set them up`);
    if (whyWanted === "folder-changed") {
      if (role === "admin") check(next === "Next step: fix the folder on the website's Settings tab." && goTo === `/websites/sites/${G}/settings`, `${label}: fix the folder on Settings, with its button`);
      else check(next === `Next step: contact ${host} before then, and tell them the website's folder, public_html, was changed.` && after === "Then the panel tries again by itself, within a week." && noticeLinks.length === 0, `${label}: contact the host, and what to tell them; no button, no Files`);
    }
    await notice.scrollIntoViewIfNeeded().catch(() => {});
    await shot(page, `domains-${role}-${width}-${whyWanted}`);
    await finish(label, page, w, errors);
    await context.close();
  }
}

// ---- The Backups page: each name a link -------------------------------------------------
for (const width of [1440, 390]) {
  for (const world of ["one", "many", "idle"]) {
    const label = `admin ${width} Backups page (${world})`;
    say(`== ${label}`);
    const { context, page, w, errors } = await open("admin", width, world);
    await go(page, "/server/backups");
    await page.locator(tid("last-backups")).waitFor({ timeout: 15000 });
    // What is seen: the line without the links' screen-reader words (", Backups tab").
    const seen = async (loc) => (await loc.count()) ? loc.first().evaluate((el) => { const c = el.cloneNode(true); c.querySelectorAll(".sr-only").forEach((n) => n.remove()); return c.textContent.replace(/\s+/g, " ").trim(); }) : "";
    const neverLine = await seen(page.locator(tid("last-backups-never")));
    const oldLine = await seen(page.locator(tid("last-backups-old")));
    const neverLinks = await page.locator(tid("last-backups-never-link")).evaluateAll((as) => as.map((a) => [a.textContent, a.getAttribute("href")]));
    const oldLinks = await page.locator(tid("last-backups-old-link")).evaluateAll((as) => as.map((a) => [a.textContent, a.getAttribute("href")]));
    say(`  never: "${neverLine}" links ${JSON.stringify(neverLinks)}`);
    say(`  old: "${oldLine}" links ${JSON.stringify(oldLinks)}`);
    const sites = worlds[world];
    const tab = (domain) => `/websites/sites/${Object.values(sites).find((s) => s.domain === domain).account_id}/backups`;
    if (world === "one") {
      check(neverLine === "Not backed up yet: fresh.example.com, never.example.com.", `${label}: the never line's words are as before`);
      check(JSON.stringify(neverLinks) === JSON.stringify([["fresh.example.com, Backups tab", tab("fresh.example.com")], ["never.example.com, Backups tab", tab("never.example.com")]]), `${label}: each website not backed up yet links to its Backups tab`);
      check(oldLine === "Not backed up for over 2 days: old.example.com (4 days). Back it up from its Backups tab." && JSON.stringify(oldLinks) === JSON.stringify([["old.example.com, Backups tab", tab("old.example.com")]]), `${label}: the old one too`);
    } else if (world === "idle") {
      // The Backups page's list (backup_websites.go) carries no website state,
      // so it names the website that needs a check too: a server change, left
      // alone (finding 6 is the same list).
      note(`${label}: the list has no website state, so the old line names the website that needs a check too: "${oldLine}"`);
    } else {
      check(neverLine === "Not backed up yet: none-f.example.com, none-g.example.com, none-h.example.com and 1 more.", `${label}: three named, then "and 1 more"`);
      check(neverLinks.length === 3 && neverLinks.every(([t, h]) => h === tab(t.replace(", Backups tab", ""))), `${label}: each of the three links to its Backups tab`);
      check(oldLine === "Not backed up for over 2 days: old-a.example.com (3 days), old-b.example.com (4 days), old-c.example.com (5 days) and 2 more. Back each one up from its Backups tab." && oldLinks.length === 3, `${label}: the old line: three linked, then "and 2 more"`);
    }
    await page.locator(tid("last-backups")).scrollIntoViewIfNeeded();
    await shot(page, `backups-admin-${width}-${world}`);
    await finish(label, page, w, errors);
    // Following a link lands on the website's Backups tab.
    if (world === "one") {
      await page.locator(tid("last-backups-never-link")).nth(1).click();
      await page.waitForURL(`**${tab("never.example.com")}`, { timeout: 10000 }).catch(() => {});
      await settle(page);
      const at_ = new URL(page.url()).pathname;
      check(at_ === tab("never.example.com"), `${label}: the never.example.com link opens its Backups tab (${at_})`);
      await shot(page, `backups-admin-${width}-followed`);
    }
    await context.close();
  }
}

await browser.close();
const failed = results.filter((r) => !r.ok);
say(`\n${results.length - failed.length} PASS, ${failed.length} FAIL`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "results.json"), `${JSON.stringify({ origin, ran_at: now.toISOString(), timezoneId, pass: results.length - failed.length, fail: failed.length, results, notes, shots }, null, 2)}\n`);
process.exit(failed.length ? 1 : 0);
