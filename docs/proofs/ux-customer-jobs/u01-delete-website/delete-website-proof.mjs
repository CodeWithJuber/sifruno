// Browser proof for unit u01-delete-website (batch ux-customer-jobs): the
// admin's Delete website dialog says what goes and what stays, shows the
// numbers, offers "Back up first" with the job's progress, holds the delete
// while a job runs, and deletes; a customer, and an admin viewing as one,
// see no delete.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/websites-api.ts, site-backups-api.ts, databases-api.ts,
// site-tools-api.ts, customers-api.ts). The delete is answered as
// internal/api/websites.go delete-website answers it (only confirm_domain
// and expected_revision; the domain and revision checked), the backup start
// as backups.go back-up-website (202, {running}). No panel server, no root
// broker and no dev VM. Nothing here is a secret: the CSRF value is 43
// letters "c"; names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node delete-website-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) { console.error("usage: node delete-website-proof.mjs <origin> <out-dir> <customer-routes.json>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data ---------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const gib = 1024 ** 3;
const id = (letter) => letter.repeat(32);
const ago = (ms) => new Date(now.getTime() - ms).toISOString();
const day = 86400000;
const longLabel = "l".repeat(63);
const longDomain = `${longLabel}.example.com`;
const longUser = "u".repeat(32);
const website = (letter, username, domain, change = {}) => ({
  account_id: id(letter), username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: true },
  aliases: [], redirect_count: 0, ...change,
});
const snap = (hex, time) => ({ id: hex.repeat(64), time, bytes: 500 * 1024 * 1024, files: 1200, databases: [] });
// Each website: the website, its databases, and its backups (configured,
// snapshots, and how a backup started here ends).
function allSites() {
  return {
    [id("a")]: { site: website("a", "shop", "shop.example.com", { aliases: [{ name: "www.shop.example.com", https: "on" }, { name: "shop.example.net", https: "on" }], redirect_count: 1 }),
      dbs: ["shop_wp"], backups: { configured: true, ready: true, snapshots: [snap("1", ago(3 * day))] } },
    [id("b")]: { site: website("b", "bakery", "bakery.example.com"), dbs: ["bakery_wp"], backups: { configured: true, ready: true, snapshots: [] } },
    [id("c")]: { site: website("c", "plain", "plain.example.com"), dbs: ["plain_wp"], backups: { configured: false, ready: true, snapshots: [] } },
    [id("d")]: { site: website("d", "busy", "busy.example.com"), dbs: ["busy_wp"], backups: { configured: true, ready: true, snapshots: [snap("2", ago(day))], running: { kind: "restore", started_at: ago(120000), actor: "local-operator" } } },
    [id("e")]: { site: website("e", "gone", "gone.example.com", { state: "partly_deleted", revision: 9 }), dbs: [], backups: { configured: true, ready: true, snapshots: [] } },
    [id("f")]: { site: website("f", longUser, longDomain), dbs: [`${longUser}_wp`], backups: { configured: true, ready: true, snapshots: [snap("3", ago(5 * day))] } },
  };
}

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
const login = (username, websites) => ({ username, websites, disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z" });
const customerList = { items: [login("alice", [id("a"), id("b")])], capacity: 500 };
const own = [id("a"), id("b")];

const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "alice", routes: customerRoutes });
const problem = (status, title, detail) => ({ type: "about:blank", title, status, detail });
const websiteStale = "This website changed after the page loaded it, so nothing changed. Reload the page, check the website, then try again.";
const failMessage = "The storage server did not accept the connection, so nothing was backed up. Check that the storage server is on and reachable, then try again.";

// backupEnds: how a backup started here ends: "succeeded" or "failed";
// runningReads: how many reads still show it running.
function world(who, change = {}) {
  return { who, sites: allSites(), sent: [], unanswered: [], backupEnds: "succeeded", runningReads: 2, storage: true, ...change };
}

const backupsBody = (entry) => {
  const b = entry.backups;
  return { configured: b.configured, ready: b.ready, domain: entry.site.domain, revision: entry.site.revision, nightly_at: "02:30", timezone: "UTC",
    running: b.running ?? null, last_backup: b.last ?? null, last_restore: null, last_drill: null, snapshots: [...b.snapshots].reverse().sort((x, y) => Date.parse(y.time) - Date.parse(x.time)), snapshots_error: "" };
};

async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const access = routeOf(method, path) ? table[routeOf(method, path)] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const limited = w.who.role === "customer" || Boolean(w.who.view_as);
    const visible = (entry) => !limited || own.includes(entry.site.account_id);
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    w.sent.push({ method, path, body: request.postData() ?? "", csrf: request.headers()["x-csrf-token"] === csrf });
    if (limited && access === "adminOnly") return json(403, problem(403, "Forbidden", "Your login cannot use this part of the panel."), "application/problem+json");
    if (path === "/api/v1/platform") return json(200, platformReport);
    if (path === "/api/v1/server") return json(200, serverReport);
    if (path === "/api/v1/services") return json(200, servicesReport);
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, { name: "HostLelo", email: "support@example.com", phone: "", url: "", revision: 1 });
    if (path === "/api/v1/session/customers" && method === "GET") return json(200, customerList);
    if (path === "/api/v1/websites/backup-storage" && method === "GET") return json(200, { ready: true, public_key: "", configured: w.storage, target: null, password_saved: w.storage, nightly_at: "02:30", timezone: "UTC", last_drill: null, last_prune: null });
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: Object.values(w.sites).filter(visible).map((e) => e.site) });
    if (path === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [] });
    const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})(\/.*)?$/.exec(path);
    const entry = m ? w.sites[m[1]] : undefined;
    if (m && (!entry || !visible(entry))) return json(404, problem(404, "Not Found", "That website was not found. It may have been removed, or it was not made with New website."), "application/problem+json");
    const rest = m?.[2] ?? "";
    if (entry && method === "GET") {
      const { usage, ...site } = entry.site;
      if (rest === "") return json(200, { ...site, php_versions: ["8.2", "8.3"], php_installable: [], redirects: [] });
      if (rest === "/usage") return json(200, usage);
      if (rest === "/databases") return json(200, { databases: entry.dbs.map((name) => ({ name, users: [name] })), users: entry.dbs.map((name) => ({ name })) });
      if (rest === "/backups") {
        const b = entry.backups;
        // A backup started here runs for a few reads, then ends with its result.
        if (b.mine) {
          if (b.reads > 0) { b.reads -= 1; }
          else {
            b.running = null;
            b.last = { kind: "backup", status: w.backupEnds, started_at: b.mine.started_at, finished_at: now.toISOString(), actor: "local-operator",
              message: w.backupEnds === "succeeded" ? "Backed up." : failMessage, ...(w.backupEnds === "failed" ? { step: "connect", detail: "ssh: connect to host backup.example.com port 22: Connection refused" } : {}) };
            if (w.backupEnds === "succeeded") b.snapshots.push(snap("9", now.toISOString()));
            b.mine = undefined;
          }
        }
        return json(200, backupsBody(entry));
      }
      if (rest === "/cron") return json(200, { jobs: [], max_jobs: 50, server_time: now.toISOString(), revision: entry.site.revision, state: entry.site.state });
    }
    if (entry && method === "POST" && rest === "/backups") {
      const b = entry.backups;
      if (!b.configured) return json(409, problem(409, "Conflict", "Backup storage is not set up, so nothing was started. Set it up under Backups first."), "application/problem+json");
      if (b.running) return json(409, problem(409, "Conflict", "This site already has a backup, restore or drill running. Wait for it to finish, then try again."), "application/problem+json");
      const job = { kind: "backup", started_at: ago(30000), actor: "local-operator" };
      b.running = job; b.mine = job; b.reads = w.runningReads;
      return json(202, { running: job });
    }
    if (entry && method === "POST" && rest === "/delete") {
      const body = JSON.parse(request.postData() ?? "{}");
      const extra = Object.keys(body).filter((k) => !["confirm_domain", "expected_revision"].includes(k));
      if (extra.length) return json(422, problem(422, "Unprocessable Entity", "The request has a field this form does not use."), "application/problem+json");
      if (body.confirm_domain !== entry.site.domain) return json(422, problem(422, "Unprocessable Entity", `The domain you typed is not this website's domain, ${entry.site.domain}. Nothing was removed.`), "application/problem+json");
      if (body.expected_revision !== entry.site.revision) return json(409, problem(409, "Conflict", websiteStale), "application/problem+json");
      const u = entry.site.username;
      const partly = entry.site.state === "partly_deleted";
      delete w.sites[m[1]];
      return json(200, { domain: entry.site.domain, removed: [...(partly ? [] : [`the hosting account ${u} with its files and its site on the web server`]), `the database user ${u}_wp`, `the database ${u}_wp`], kept: [] });
    }
    w.unanswered.push(`${method} ${path}`);
    return json(404, problem(404, "Not Found", "The stand-in has no answer for this request."), "application/problem+json");
  });
}

// ---- Checks -----------------------------------------------------------------

let pass = 0, fail = 0;
const started = Date.now();
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  [${Math.round((Date.now() - started) / 1000)}s] ${name}${!ok && detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();

async function open(w, width, path, marker) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone, timezoneId: "UTC", locale: "en-GB" });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width} ${path}: pageerror: ${e.message}`));
  page.on("console", (msg) => { if (msg.type() === "error" && !/\b(403|404|409|422|503)\b/.test(msg.text())) errors.push(`${width} ${path}: console: ${msg.text()}`); });
  await serve(page, w);
  await page.goto(`${origin}${path}`);
  await page.getByTestId(marker).first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const settled = async (page) => {
  await page.evaluate(() => Promise.all(document.getAnimations().filter((a) => Number.isFinite(a.effect?.getComputedTiming?.().endTime ?? Infinity)).map((a) => a.finished.catch(() => {})))).catch(() => {});
  await page.waitForTimeout(200);
};
const outside = (page, selector) => page.evaluate((sel) => {
  const box = document.querySelector(sel);
  if (!box) return undefined;
  const b = box.getBoundingClientRect();
  const out = [];
  for (const el of box.querySelectorAll("*")) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    const style = getComputedStyle(el);
    if ((style.position === "absolute" || style.position === "fixed") && (style.clipPath !== "none" || style.clip !== "auto") && r.width <= 1) continue;
    if (r.right > b.right + 1 || r.left < b.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} of ${Math.round(b.left)}..${Math.round(b.right)}`);
  }
  // The box itself scrolls sideways?
  if (box.scrollWidth > box.clientWidth + 1) out.push(`box scrollWidth ${box.scrollWidth} > ${box.clientWidth}`);
  return out.slice(0, 4);
}, selector);
const dialogSel = "[data-testid=delete-website-dialog]";
const inside = async (page, tag, label) => {
  const out = await outside(page, dialogSel);
  check(`${tag}: nothing sticks out of ${label} sideways`, Array.isArray(out) && out.length === 0, out === undefined ? "not found" : out.join("; "));
};
const dialogShot = async (page, name) => {
  const size = page.viewportSize();
  const tall = await page.locator(dialogSel).evaluate((el) => el.scrollHeight + 80);
  await page.setViewportSize({ width: size.width, height: Math.max(size.height, tall) });
  await page.evaluate(() => document.activeElement?.blur?.());
  await settled(page);
  await page.screenshot({ path: join(outDir, `${name}.png`) });
  await page.setViewportSize(size);
};
const shot = async (page, name) => { await page.evaluate(() => { document.activeElement?.blur?.(); window.scrollTo(0, 0); }); await settled(page); await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true }); };
const text = (locator) => locator.first().evaluate((el) => (el.textContent ?? "").replace(/\s+/g, " ").trim());
const items = (page, testId) => page.getByTestId(testId).locator("li").evaluateAll((els) => els.map((el) => (el.textContent ?? "").replace(/\s+/g, " ").trim()));
const posts = (w, suffix) => w.sent.filter((s) => s.method === "POST" && s.path.endsWith(suffix));
const waitFocus = (page, testId) => page.waitForFunction((t) => document.activeElement?.getAttribute("data-testid") === t, testId, { timeout: 5000 }).then(() => true, () => false);
const settingsPath = (letter) => `/websites/sites/${id(letter)}/settings`;
const waitText = (page, testId, part, timeout = 30000) => page.waitForFunction(([t, p]) => (document.querySelector(`[data-testid="${t}"]`)?.textContent ?? "").includes(p), [testId, part], { timeout }).then(() => true, () => false);
async function openDialog(page) {
  await page.getByTestId("delete-website").click();
  await page.locator(dialogSel).waitFor();
  await settled(page);
}
async function numbersRead(page) {
  // Every figure has left "Reading…" (each read answered).
  return page.waitForFunction(() => { const dl = document.querySelector("[data-testid=delete-numbers]"); return dl && !dl.textContent.includes("Reading…"); }, undefined, { timeout: 10000 }).then(() => true, () => false);
}

// ---- 1. Admin: other domains, a 3-day-old backup, Back up first succeeds, delete ----

for (const width of [1440, 390]) {
  const tag = `admin ${width} shop`;
  const w = world(adminSession);
  const { context, page } = await open(w, width, settingsPath("a"), "delete-website");
  check(`${tag}: the Settings row says what the delete removes`, (await text(page.getByTestId("delete-website-hint"))) === "Removes its files, its database and its hosting account. Cannot be undone.");
  await openDialog(page);
  check(`${tag}: the dialog opens with focus on its title`, await waitFocus(page, "delete-website-title"));
  check(`${tag}: every figure was read`, await numbersRead(page));
  const top = await page.evaluate(() => { const d = document.querySelector('[data-testid="delete-website-dialog"]'); const r = document.querySelector('[data-testid="delete-website-title"]').getBoundingClientRect(); const g = document.querySelector('[data-testid="delete-gone"] h3').getBoundingClientRect(); return { scrollTop: d.scrollTop, titleTop: Math.round(r.top), goneTop: Math.round(g.top), goneBottom: Math.round(g.bottom), vh: innerHeight }; });
  check(`${tag}: the dialog opens at its top: the title and "Deleted for good" are on screen`, top.scrollTop === 0 && top.titleTop >= 0 && top.goneTop >= 0 && top.goneBottom <= top.vh, JSON.stringify(top));
  const entry = allSites()[id("a")];
  check(`${tag}: Other domains shows aliases and redirects`, (await text(page.getByTestId("delete-count-domains"))) === `${entry.site.aliases.length}, ${entry.site.redirect_count} redirect`);
  check(`${tag}: Disk use shows the usage read`, (await text(page.getByTestId("delete-count-disk"))) === "1.2 GiB", await text(page.getByTestId("delete-count-disk")));
  check(`${tag}: Newest backup: 3 days ago`, (await text(page.getByTestId("delete-newest-backup"))) === "3 days ago", await text(page.getByTestId("delete-newest-backup")));
  check(`${tag}: focus stayed on the title after the reads arrived`, await waitFocus(page, "delete-website-title"));
  const gone = await items(page, "delete-gone");
  const stays = await items(page, "delete-stays");
  check(`${tag}: Deleted for good names the hosting account`, gone.includes("Its files and the hosting account shop"), gone.join(" | "));
  check(`${tag}: Deleted for good names the database made with the website`, gone.includes("The database made with the website, or the databases copied in when it was moved here, with their database users"), gone.join(" | "));
  check(`${tag}: Deleted for good counts other domains and redirects`, gone.includes("Its 2 other domains and 1 redirect"));
  check(`${tag}: Stays: the backups on the storage`, stays.includes("Its backups on your backup storage. The panel no longer lists or restores them."));
  check(`${tag}: Stays: the customer login, without this website`, stays.includes("The customer login alice, without this website"));
  check(`${tag}: Stays: Activity and DNS`, stays.includes("Its entries in Activity") && stays.some((l) => l.startsWith("Its DNS records")));
  check(`${tag}: no internal word (restic, broker, account service) in the dialog`, !/restic|broker|account service/i.test(await text(page.locator(dialogSel))));
  check(`${tag}: Back up first is offered`, (await page.getByTestId("delete-back-up-first").count()) === 1 && (await page.locator("[data-testid=delete-backup]").getAttribute("data-offer")) === "offer");
  check(`${tag}: no horizontal overflow on the page`, await noOverflow(page));
  await inside(page, tag, "the dialog");
  await dialogShot(page, `admin-dialog-${width}`);

  // Back up first, then try to delete while it runs.
  await page.getByTestId("confirm-domain").fill("shop.example.com");
  await page.getByTestId("delete-back-up-first").click();
  check(`${tag}: the progress says Backing up…`, await waitText(page, "delete-backup-progress", "Backing up…", 5000), await text(page.getByTestId("delete-backup-progress")));
  const start = posts(w, "/backups").at(-1);
  check(`${tag}: Back up first sends POST …/backups with an empty body and the CSRF token`, start?.path === `/api/v1/websites/sites/${id("a")}/backups` && start.body === "{}" && start.csrf, JSON.stringify(start));
  check(`${tag}: the dialog says the delete waits`, (await page.getByTestId("delete-waits").count()) === 1 && (await page.locator(dialogSel).getAttribute("data-waits")) === "true");
  check(`${tag}: Delete website is disabled while the backup runs`, await page.getByTestId("confirm-delete").isDisabled());
  check(`${tag}: no "done" while it runs`, !(await text(page.getByTestId("delete-backup-progress"))).includes("done"));
  await inside(page, `${tag} running`, "the dialog while the backup runs");
  await dialogShot(page, `admin-dialog-backing-up-${width}`);
  await page.getByTestId("confirm-domain").focus();
  await page.keyboard.press("Enter");
  await settled(page);
  check(`${tag}: Enter in the field while it runs sends no delete`, posts(w, "/delete").length === 0 && await page.locator(dialogSel).isVisible());
  check(`${tag}: the backup ends with the server's result: done`, await waitText(page, "delete-backup-progress", "Backup done", 30000), await text(page.getByTestId("delete-backup-progress")));
  check(`${tag}: Newest backup follows: now`, await waitText(page, "delete-newest-backup", "now", 5000), await text(page.getByTestId("delete-newest-backup")));
  check(`${tag}: Delete website is usable again`, !(await page.getByTestId("confirm-delete").isDisabled()) && (await page.getByTestId("delete-waits").count()) === 0);
  await dialogShot(page, `admin-dialog-backup-done-${width}`);
  await page.getByTestId("confirm-delete").click();
  await page.getByTestId("website-deleted").waitFor({ timeout: 10000 });
  const del = posts(w, "/delete").at(-1);
  check(`${tag}: the delete sends confirm_domain and expected_revision only`, del?.path === `/api/v1/websites/sites/${id("a")}/delete` && JSON.stringify(JSON.parse(del.body)) === JSON.stringify({ confirm_domain: "shop.example.com", expected_revision: 3 }) && del.csrf, JSON.stringify(del));
  check(`${tag}: the admin lands on the deleted view`, (await text(page.locator("[data-testid=website-deleted] h1"))) === "shop.example.com was deleted");
  await page.getByTestId("website-deleted-backups").waitFor({ timeout: 10000 }).catch(() => {});
  const after = await text(page.getByTestId("website-deleted-backups"));
  check(`${tag}: the deleted view says where the backups are`, after.startsWith("If this website had backups, they are still on your backup storage. The panel no longer lists them; restoring one needs the backup password you saved."), after);
  check(`${tag}: it links to Backups`, (await page.getByTestId("website-deleted-backups-link").getAttribute("href")) === "/server/backups");
  check(`${tag}: Technical details name the storage's tag for the website`, (await page.getByTestId("website-deleted-backups-technical").textContent()) === `restic snapshots tagged acct-${id("a")}, host sifruno`);
  check(`${tag}: the deleted view has no horizontal overflow`, await noOverflow(page));
  check(`${tag}: no unanswered request`, w.unanswered.length === 0, w.unanswered.join(", "));
  await shot(page, `admin-deleted-${width}`);
  await context.close();
}

// ---- 2. Back up first fails; the delete is not held up -----------------------

{
  const tag = "admin 1440 backup fails";
  const w = world(adminSession, { backupEnds: "failed", runningReads: 1 });
  const { context, page } = await open(w, 1440, settingsPath("b"), "delete-website");
  await openDialog(page);
  check(`${tag}: every figure was read`, await numbersRead(page));
  check(`${tag}: Newest backup: No backup exists`, (await text(page.getByTestId("delete-newest-backup"))) === "No backup exists");
  check(`${tag}: Stays has no backups line while the storage lists no backup of it`, !(await items(page, "delete-stays")).some((l) => l.includes("backup storage")), (await items(page, "delete-stays")).join(" | "));
  await page.getByTestId("delete-back-up-first").click();
  await page.getByTestId("delete-backup-problem").waitFor({ timeout: 30000 });
  const p = await text(page.getByTestId("delete-backup-problem"));
  check(`${tag}: the problem says what happened`, p.includes("The backup failed."), p);
  check(`${tag}: the problem says why, in the server's words`, p.includes(failMessage));
  check(`${tag}: the problem says what next`, p.includes("delete without a backup"));
  const tech = await page.getByTestId("delete-backup-problem").locator("details").evaluate((el) => el.textContent ?? "");
  check(`${tag}: the step and the server's detail are under Technical details`, tech.includes("step: connect") && tech.includes("Connection refused"), tech);
  check(`${tag}: never says done`, !(await text(page.getByTestId("delete-backup-progress"))).includes("done"));
  check(`${tag}: the delete is not held up`, (await page.getByTestId("delete-waits").count()) === 0);
  await page.getByTestId("confirm-domain").fill("bakery.example.com");
  check(`${tag}: Delete website works once the domain matches`, !(await page.getByTestId("confirm-delete").isDisabled()));
  await inside(page, tag, "the dialog with the failure");
  await dialogShot(page, "admin-dialog-backup-failed-1440");
  await context.close();
}

// ---- 3. A restore already running when the dialog opens -----------------------

{
  const tag = "admin 1440 restore running";
  const w = world(adminSession);
  const { context, page } = await open(w, 1440, settingsPath("d"), "delete-website");
  await openDialog(page);
  check(`${tag}: it says a restore of this website is running`, await waitText(page, "delete-backup-progress", "A restore of this website is running", 10000), await text(page.getByTestId("delete-backup-progress")));
  check(`${tag}: the delete waits`, (await page.getByTestId("delete-waits").count()) === 1);
  await page.getByTestId("confirm-domain").fill("busy.example.com");
  check(`${tag}: Delete website stays disabled with the domain typed`, await page.getByTestId("confirm-delete").isDisabled());
  check(`${tag}: Back up first cannot be pressed`, await page.getByTestId("delete-back-up-first").isDisabled());
  await page.getByTestId("confirm-domain").press("Enter");
  await settled(page);
  check(`${tag}: Enter sends no delete`, posts(w, "/delete").length === 0);
  check(`${tag}: nothing was started`, posts(w, "/backups").length === 0);
  const reads = w.sent.filter((s) => s.method === "GET" && s.path.endsWith("/backups")).length;
  await page.waitForTimeout(6000);
  check(`${tag}: the dialog reads again while the job runs (every 5 s; timing depends on the machine)`, w.sent.filter((s) => s.method === "GET" && s.path.endsWith("/backups")).length > reads);
  await dialogShot(page, "admin-dialog-restore-running-1440");
  await page.getByTestId("cancel-delete").click();
  await page.locator(dialogSel).waitFor({ state: "detached", timeout: 5000 }).catch(() => {});
  check(`${tag}: Keep the website closes the dialog`, (await page.locator(dialogSel).count()) === 0);
  await context.close();
}

// ---- 4. Backups not set up -----------------------------------------------------

{
  const tag = "admin 390 backups not set up";
  const w = world(adminSession, { storage: false });
  const { context, page } = await open(w, 390, settingsPath("c"), "delete-website");
  await openDialog(page);
  check(`${tag}: every figure was read`, await numbersRead(page));
  check(`${tag}: Newest backup says backups are not set up`, (await text(page.getByTestId("delete-newest-backup"))) === "Backups are not set up");
  check(`${tag}: no Back up first`, (await page.getByTestId("delete-back-up-first").count()) === 0);
  const note = await text(page.getByTestId("delete-backup-note"));
  check(`${tag}: the note says what, why and next, and that the delete can go on`, note.startsWith("Backups are not set up on this server") && note.includes("Set up backup storage") && note.includes("You can still delete"), note);
  check(`${tag}: the note links to Backups`, (await page.getByTestId("delete-backup-storage-link").getAttribute("href")) === "/server/backups");
  check(`${tag}: no backups line in Stays`, !(await items(page, "delete-stays")).some((l) => l.includes("backup storage")));
  await page.getByTestId("confirm-domain").fill("plain.example.com");
  check(`${tag}: Delete website works`, !(await page.getByTestId("confirm-delete").isDisabled()));
  await inside(page, tag, "the dialog");
  check(`${tag}: no horizontal overflow on the page`, await noOverflow(page));
  await dialogShot(page, "admin-dialog-no-backups-390");
  await page.getByTestId("confirm-delete").click();
  await page.getByTestId("website-deleted").waitFor({ timeout: 10000 });
  await settled(page);
  check(`${tag}: the backup storage was read for the deleted view`, w.sent.some((s) => s.method === "GET" && s.path === "/api/v1/websites/backup-storage"));
  check(`${tag}: after the delete, no line about backups (none are set up)`, (await page.getByTestId("website-deleted-backups").count()) === 0);
  await context.close();
}

// ---- 5. Partly deleted ---------------------------------------------------------

{
  const tag = "admin 1440 partly deleted";
  const w = world(adminSession);
  const { context, page } = await open(w, 1440, settingsPath("e"), "delete-website");
  check(`${tag}: the row keeps today's words`, (await text(page.getByTestId("delete-website-hint"))) === "Its database is still on this server. Delete again to remove it.");
  await openDialog(page);
  check(`${tag}: the dialog says it removes its database`, (await text(page.locator(`${dialogSel} [data-slot=dialog-description]`))) === "This removes its database. It cannot be undone.");
  check(`${tag}: no lists, numbers or backup there`, (await page.getByTestId("delete-numbers").count()) === 0 && (await page.getByTestId("delete-backup").count()) === 0);
  await page.getByTestId("confirm-domain").fill("gone.example.com");
  await page.getByTestId("confirm-delete").click();
  await page.getByTestId("website-deleted").waitFor({ timeout: 10000 });
  const del = posts(w, "/delete").at(-1);
  check(`${tag}: the delete sends the recorded revision`, JSON.stringify(JSON.parse(del.body)) === JSON.stringify({ confirm_domain: "gone.example.com", expected_revision: 9 }));
  check(`${tag}: no reads of databases, usage or backups were made for it`, !w.sent.some((s) => s.method === "GET" && /\/(databases|usage|backups)$/.test(s.path)));
  await dialogShot(page, "admin-partly-deleted-done-1440").catch(() => {});
  await context.close();
}

// ---- 6. Long domain and account name ----------------------------------------

for (const width of [390, 1440]) {
  const tag = `admin ${width} long names`;
  const w = world(adminSession);
  const { context, page } = await open(w, width, settingsPath("f"), "delete-website");
  await openDialog(page);
  check(`${tag}: every figure was read`, await numbersRead(page));
  check(`${tag}: the title names the 63-letter label whole`, (await text(page.locator(`${dialogSel} [data-slot=dialog-title]`))) === `Delete ${longDomain}?`);
  await page.getByTestId("confirm-domain").fill(longDomain);
  await inside(page, tag, "the dialog with a long domain and account name");
  check(`${tag}: no horizontal overflow on the page`, await noOverflow(page));
  await dialogShot(page, `admin-dialog-long-${width}`);
  await context.close();
}

// ---- 7. Keyboard only ------------------------------------------------------------

{
  const tag = "admin 1440 keyboard";
  const w = world(adminSession, { runningReads: 1 });
  const { context, page } = await open(w, 1440, settingsPath("b"), "delete-website");
  // Tab from the page's start to the Delete website button.
  let steps = 0;
  for (; steps < 120; steps++) {
    await page.keyboard.press("Tab");
    if (await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "delete-website")) break;
  }
  check(`${tag}: Tab reaches Delete website…`, steps < 120, String(steps));
  await page.keyboard.press("Enter");
  await page.locator(dialogSel).waitFor();
  check(`${tag}: the dialog opens with focus on its title`, await waitFocus(page, "delete-website-title"));
  await page.getByTestId("delete-back-up-first").waitFor();
  check(`${tag}: every figure was read`, await numbersRead(page));
  check(`${tag}: Stays has no backups line before a backup exists`, !(await items(page, "delete-stays")).some((l) => l.includes("backup storage")));
  let back = 0;
  for (; back < 10; back++) {
    await page.keyboard.press("Tab");
    if (await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "delete-back-up-first")) break;
  }
  check(`${tag}: Tab from the title reaches Back up first`, back < 10, String(back));
  await page.keyboard.press("Enter");
  check(`${tag}: the backup started from the keyboard`, await waitText(page, "delete-backup-progress", "Backing up…", 5000));
  check(`${tag}: focus stays on the busy button`, await waitFocus(page, "delete-back-up-first"));
  check(`${tag}: done when the server says so`, await waitText(page, "delete-backup-progress", "Backup done", 30000));
  check(`${tag}: Stays now names the backup just made`, await page.waitForFunction(() => [...document.querySelectorAll('[data-testid="delete-stays"] li')].some((li) => li.textContent.startsWith("Its backups on your backup storage")), undefined, { timeout: 10000 }).then(() => true, () => false));
  let fwd = 0;
  for (; fwd < 10; fwd++) {
    await page.keyboard.press("Tab");
    if (await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "confirm-domain")) break;
  }
  check(`${tag}: Tab reaches the domain field`, fwd < 10);
  await page.keyboard.type("bakery.example.com");
  let toDelete = 0;
  for (; toDelete < 6; toDelete++) {
    await page.keyboard.press("Tab");
    if (await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "confirm-delete")) break;
  }
  check(`${tag}: Tab reaches Delete website`, toDelete < 6);
  await page.keyboard.press("Enter");
  await page.getByTestId("website-deleted").waitFor({ timeout: 10000 });
  check(`${tag}: deleted by keyboard, with the right body`, JSON.stringify(JSON.parse(posts(w, "/delete").at(-1).body)) === JSON.stringify({ confirm_domain: "bakery.example.com", expected_revision: 3 }));
  await context.close();
}

// ---- 8. Customer, and admin viewing as a customer: no delete --------------------

for (const [label, who] of [["customer", customerSession], ["admin viewing as alice", viewAsSession]]) {
  for (const width of [390, 1440]) {
    const tag = `${label} ${width}`;
    const w = world(who);
    const { context, page } = await open(w, width, `/websites/sites/${id("a")}`, "website-overview");
    check(`${tag}: no Delete website on the website's page`, (await page.getByTestId("delete-website").count()) === 0);
    await page.goto(`${origin}${settingsPath("a")}`);
    await page.locator("[data-testid=site-settings-none], [data-testid=site-settings], [data-testid=website-overview]").first().waitFor({ timeout: 10000 });
    await settled(page);
    check(`${tag}: no Delete website on Settings by its address`, (await page.getByTestId("delete-website").count()) === 0 && (await page.locator(dialogSel).count()) === 0);
    check(`${tag}: no delete or backup was sent, and no customer list read`, !w.sent.some((s) => (s.method === "POST") || s.path === "/api/v1/session/customers"));
    await page.goto(`${origin}/websites`);
    await page.getByTestId("websites-table").waitFor({ timeout: 10000 });
    await page.locator('[data-testid="website-row"]').first().getByTestId("website-actions").click();
    await page.getByRole("menu").waitFor();
    const entries = await page.getByRole("menu").getByRole("menuitem").evaluateAll((els) => els.map((el) => el.textContent ?? ""));
    check(`${tag}: the row menu offers no delete`, entries.length > 0 && !entries.some((e) => /delete/i.test(e)), entries.join(" | "));
    await page.keyboard.press("Escape");
    if (width === 390) await shot(page, `${label.replace(/ /g, "-")}-websites-390`);
    await context.close();
  }
}

// The admin's row menu: no second wording of Delete.
{
  const w = world(adminSession);
  const { context, page } = await open(w, 1440, "/websites", "websites-table");
  await page.locator('[data-testid="website-row"]').first().getByTestId("website-actions").click();
  await page.getByRole("menu").waitFor();
  const entries = await page.getByRole("menu").getByRole("menuitem").evaluateAll((els) => els.map((el) => el.textContent ?? ""));
  check("admin 1440: the row menu has no Delete entry (it stays on Settings, with this dialog only)", entries.length > 0 && !entries.some((e) => /delete/i.test(e)), entries.join(" | "));
  await context.close();
}

await browser.close();
for (const e of errors) console.log(`ERROR ${e}`);
console.log(`TOTAL ${pass} PASS, ${fail} FAIL, ${errors.length} page errors`);
process.exit(fail || errors.length ? 1 : 0);
