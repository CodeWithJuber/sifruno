// Browser proof for unit u02-server-words-3 (batch ux-attention): the
// failures a website's customer reads as well as an admin, as the reworded
// server and panel now give them, at 1440 px and 390 px.
//
//   B1. the Backups tab after a failed backup and a failed restore   (GET …/backups)
//   E1. a cPanel backup file that could not be made: disk space      (GET …/backups/export)
//   E2. a cPanel backup file that could not be made: a database      (GET …/backups/export)
//   H1. Always use HTTPS refused: the website is suspended (409)     (POST …/always-https)
//   H2. Always use HTTPS with no connection to the server            (GET /api/v1/session aborted)
//   S1. sign-in form with no connection                              (POST /api/v1/session/login aborted)
//   S2. the page's sign-in check with no connection                  (GET /api/v1/session aborted)
//   S3. a customer's setup link with no connection                   (POST …/customer-setup/begin aborted)
//   and on every customer page load: no request to /api/v1/platform, /server or /services.
//
// Stand-in API answers only, in the browser (page.route). The JSON for
// B1, E1, E2 and H1 is what the unit's Go handlers answered in a
// temporary test that was not committed; its answers are kept beside
// this script in payloads/*.json. No panel server, account service or
// dev VM.
// Nothing here is a secret: the CSRF value is 43 letters "c", the setup
// link secret is 43 letters "s", names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node server-words-3-proof.mjs <origin> <out-dir> <worktree> [shell]
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, tree, mode = "all"] = process.argv.slice(2);
if (!origin || !outDir || !tree) { console.error("usage: node server-words-3-proof.mjs <origin> <out-dir> <worktree> [all|shell]"); process.exit(2); }
mkdirSync(outDir, { recursive: true });
const here = dirname(fileURLToPath(import.meta.url));
const payload = (name) => JSON.parse(readFileSync(join(here, "payloads", name), "utf8"));

// ---- The Go handlers' answers --------------------------------------------------

const goBackups = payload("site-backups-failed.json");
const goRecorded = payload("site-backups-recorded.json");
const goExportSpace = payload("site-export-failed-space.json");
const goExportDatabase = payload("site-export-failed-database.json");
const goSuspended = payload("always-https-409-suspended.json");
const strip = (v) => { const { $schema, ...rest } = v; return rest; };

// ---- Synthetic data ----------------------------------------------------------

const routes = JSON.parse(readFileSync(join(tree, "web/src/lib/customer-routes.json"), "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(routes).filter((r) => customerMay(routes[r]));
const patterns = Object.keys(routes).filter((k) => k.includes(" ")).map((k) => {
  const [method, path] = k.split(" ");
  return { key: k, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

const now = new Date();
const at = (hours) => new Date(now.getTime() + hours * 3600 * 1000).toISOString();
const gib = 1024 ** 3;
const id = "a".repeat(32);
const site = {
  account_id: id, username: "bakery", domain: "bakery.example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "https://bakery.example.com/", admin_url: "https://bakery.example.com/wp-admin/", created_at: at(-24 * 36), revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: 2 * gib, disk_limit_bytes: 5 * gib, traffic_month: now.toISOString().slice(0, 7), traffic_bytes: gib, traffic_complete: true },
  aliases: [{ name: "www.bakery.example.com", https: "on" }], redirect_count: 0,
};
const detail = (change = {}) => ({ ...site, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [], ...change });
const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "bakery", role: "customer", routes: customerRoutes });
const noSession = { authenticated: false };
const snapshotId = "d".repeat(64);
const backups = (change = {}) => ({
  configured: true, ready: true, domain: site.domain, revision: site.revision, nightly_at: "02:30", timezone: "UTC",
  running: null, last_backup: null, last_restore: null, last_drill: null,
  snapshots: [{ id: snapshotId, time: at(-20), bytes: 52428800, files: 1830, databases: ["bakery_wp"] }], snapshots_error: "", ...change,
});
const exportNone = { state: "none", step: "", bytes: 0, name: "", databases: [], certificate: false, has_certificate: true };
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };
const shellPaths = ["/api/v1/platform", "/api/v1/server", "/api/v1/services"];

function world(who, hostName, scenario) {
  return { who, hostName, scenario, requests: [], refused: [], unanswered: [], offline: false, suspended: false, sessionAnsweredAt: 0 };
}

async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    w.requests.push({ method, path, name, t: Date.now() });
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    // No connection: the request never reaches a server.
    const offline = typeof w.offline === "function" ? w.offline(method, path) : w.offline;
    if (offline) return route.abort("internetdisconnected");
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") { const r = await json(200, w.who); if (!w.sessionAnsweredAt) w.sessionAnsweredAt = Date.now(); return r; }
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: false, detail: "Passkeys work at the panel's name over HTTPS." });
    if (w.who.role === "customer" && !customerMay(name ? routes[name] : undefined)) { w.refused.push(`${method} ${path}`); return json(403, refusal); }
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, { name: w.hostName ?? "", email: w.hostName ? "help@example.com" : "", phone: "", url: "", revision: w.hostName ? 1 : 0 });
    if (path === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
    if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [site] });
    const base = `/api/v1/websites/sites/${id}`;
    if (path.startsWith(base)) {
      const rest = path.slice(base.length);
      if (method === "GET") {
        if (rest === "") return json(200, detail(w.suspended ? { state: "suspended" } : {}));
        if (rest === "/usage") return json(200, site.usage);
        if (rest === "/backups") {
          if (w.scenario === "B1") return json(200, backups({ last_backup: goBackups.last_backup, last_restore: goBackups.last_restore }));
          return json(200, backups());
        }
        if (rest === "/backups/export") {
          if (w.scenario === "E1") return json(200, strip(goExportSpace));
          if (w.scenario === "E2") return json(200, strip(goExportDatabase));
          return json(200, exportNone);
        }
      }
      if (method === "POST" && rest === "/always-https" && w.scenario === "H1") { w.suspended = true; return json(409, strip(goSuspended), "application/problem+json"); }
    }
    if (!shellPaths.includes(path)) w.unanswered.push(`${method} ${path}`);
    return json(404, { title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." });
  });
}

// ---- Checks --------------------------------------------------------------------

const checks = [];
const transcript = [];
const say = (line) => { console.log(line); transcript.push(line); };
const check = (label, ok, info = "") => { checks.push({ label, ok: Boolean(ok) }); say(`${ok ? "PASS" : "FAIL"}  ${label}${!ok && info ? ` (${info})` : ""}`); };
const tid = (name) => `[data-testid="${name}"]`;
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const flat = (s) => (s ?? "").replace(/\s+/g, " ").trim();
// Internal names and steps only an admin can take, which belong under Technical details.
const internalWords = /account service|\bbroker\b|hostbroker|journalctl|install\.sh|\binstaller\b|(^|\s)--[a-z]|\brestic\b|\bmariadb\b|\bregistry\b|(?<!Next )step: |Connection refused|ERROR 1064|2\.0 GiB/i;
const adminOnly = /Sifruno service|Sifruno is running|server's log|run the installer|Settings tab|under Backups|journalctl|whoever runs this server/i;
const firstSentence = (s) => s.split(/(?<=[.!?])\s+/)[0];
const hostOf = (hostName) => hostName ? `${hostName} (your host)` : "your host";
const forCustomer = (text, hostName) => { const host = hostOf(hostName); return text.replace(/Whoever runs this server/g, host[0].toUpperCase() + host.slice(1)).replace(/whoever runs this server/g, host); };

// What a person reads in an element before opening Technical details.
const shownText = (locator) => locator.evaluate((el) => {
  const c = el.cloneNode(true);
  c.querySelectorAll("details > :not(summary)").forEach((d) => d.remove());
  const words = [];
  const walk = document.createTreeWalker(c, NodeFilter.SHOW_TEXT);
  while (walk.nextNode()) words.push(walk.currentNode.nodeValue ?? "");
  return words.join(" ");
});
// Technical details by keyboard: focus the summary, press Enter; then what they hold.
async function openTechnical(page, scope) {
  const summary = scope.locator("details > summary").first();
  await summary.focus();
  const focused = await page.evaluate(() => document.activeElement?.tagName === "SUMMARY");
  await page.keyboard.press("Enter");
  await page.waitForTimeout(150);
  const open = await scope.locator("details").first().evaluate((d) => d.open);
  const text = flat(await scope.locator("details > :not(summary)").first().innerText());
  return { focused, open, text };
}
// A ProblemAlert: its title, why and next step.
async function readAlert(alert) {
  const what = flat(await alert.locator('[data-slot="alert-title"]').first().innerText().catch(() => ""));
  const lines = alert.locator('[data-slot="alert-description"] > div').first().locator(":scope > div");
  const why = flat(await lines.nth(0).innerText());
  const next = (await lines.count()) > 1 ? flat((await lines.nth(1).innerText()).replace(/^\s*Next step:/, "")) : "";
  return { what, why, next, shown: flat(await shownText(alert)) };
}
async function overflowReport(page) {
  return page.evaluate(() => [...document.querySelectorAll("body *")].filter((el) => { const r = el.getBoundingClientRect(); return r.width > 0 && r.right > innerWidth + 1; }).slice(0, 4).map((el) => `${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(el.getBoundingClientRect().right)}`));
}

// The shell's readings: none for a customer; for an admin, after the sign-in check answered.
function shellReadings(label, role, w) {
  const shell = w.requests.filter((r) => shellPaths.includes(r.path));
  if (role === "customer") {
    check(`${label}: the customer's page load sent no request to /api/v1/platform, /server or /services`, shell.length === 0, shell.map((r) => `${r.method} ${r.path}`).join(", "));
    const fromPage = w.refused.filter((r) => !shellPaths.includes(r.split(" ")[1]));
    check(`${label}: the page made no request the route table refuses`, fromPage.length === 0, fromPage.join(", "));
  } else if (role === "admin") {
    const first = shell[0];
    check(`${label}: the admin's readings ran, after the sign-in check answered`, Boolean(first) && w.sessionAnsweredAt > 0 && first.t >= w.sessionAnsweredAt, first ? `${first.t - w.sessionAnsweredAt} ms` : "no reading");
    if (first) say(`      admin's first reading ${first.path} ${first.t - w.sessionAnsweredAt} ms after the sign-in check answered`);
  }
}

const browser = await chromium.launch();
const report = [];
const roles = ["admin", "customer"];
const widths = [1440, 390];

async function run(sc, role, width, body) {
  // The customer's host has a name at 1440 px and none at 390 px, so both forms of the words are seen.
  const hostName = role === "customer" && width === 1440 ? "Example Hosting" : undefined;
  const label = `${sc} ${role} ${width} px${hostName ? " (host named)" : role === "customer" ? " (no host name)" : ""}`;
  const who = role === "admin" ? adminSession : role === "customer" ? customerSession : noSession;
  const w = world(who, hostName, sc);
  const context = await browser.newContext({ viewport: { width, height: width < 600 ? 844 : 900 }, deviceScaleFactor: 2 });
  const page = await context.newPage();
  page.on("pageerror", (error) => say(`PAGE ERROR  ${String(error).slice(0, 300)}`));
  await serve(page, w);
  try {
    await body({ page, w, role, width, hostName, label, shot: (name) => page.screenshot({ path: join(outDir, `${sc}-${role}-${width}-${name}.png`), fullPage: name.endsWith("open") }) });
  } catch (error) {
    check(`${label}: the scenario ran`, false, String(error).slice(0, 300));
    await page.screenshot({ path: join(outDir, `${sc}-${role}-${width}-FAILED.png`), fullPage: true }).catch(() => {});
  }
  if (w.unanswered.length) say(`      unanswered: ${[...new Set(w.unanswered)].join(", ")}`);
  await context.close();
}

async function open(page, path) {
  await page.goto(`${origin}${path}`, { waitUntil: "domcontentloaded" });
  await page.waitForLoadState("networkidle", { timeout: 6000 }).catch(() => {});
}

if (mode === "shell") {
  // Only the shell's readings on a customer's page load, for a build before and after the change.
  say("== shell readings on a customer's page load");
  for (const width of widths) await run("SHELL", "customer", width, async ({ page, w, label }) => {
    await open(page, `/websites/sites/${id}/backups`);
    await page.locator(tid("site-backups")).first().waitFor({ state: "visible", timeout: 15000 });
    await page.waitForTimeout(500);
    const shell = w.requests.filter((r) => shellPaths.includes(r.path));
    say(`      requests to the shell's readings: ${shell.length ? shell.map((r) => `${r.method} ${r.path.split("?")[0]}`).join(", ") : "none"}`);
    check(`${label}: no request to /api/v1/platform, /server or /services`, shell.length === 0, shell.map((r) => r.path).join(", "));
  });
} else {
  // ---- B1. The Backups tab after a failed backup and a failed restore ----------
  say("== B1. the Backups tab: a failed backup and a failed restore");
  say(`      as the job recorded them (manager.go, unchanged): backup "${goRecorded.last_backup.message}" / restore "${goRecorded.last_restore.message}"`);
  say(`      as GET …/backups answers them: backup "${goBackups.last_backup.message}" / restore "${goBackups.last_restore.message}"`);
  for (const role of roles) for (const width of widths) await run("B1", role, width, async ({ page, w, hostName, label, shot }) => {
    await open(page, `/websites/sites/${id}/backups`);
    const lines = [
      { key: "last-backup", go: goBackups.last_backup, title: "Backup failed",
        next: role === "admin" ? "Open Technical details to see what to check, then back up again." : `The nightly backup tries again tonight. If it keeps failing, contact ${hostOf(hostName)}.`,
        tech: ["step: connect", "under Backups", "Connection refused"] },
      { key: "last-restore", go: goBackups.last_restore, title: "Restore (files and database) failed",
        next: role === "admin" ? "Open Technical details to see what to check, then restore the backup again." : `Ask ${hostOf(hostName)} to restore the backup again.`,
        tech: ["step: import", "ERROR 1064 (42000) at line 3", `backup id: ${snapshotId}`] },
    ];
    for (const l of lines) {
      const box = page.locator(tid(l.key)).first();
      await box.waitFor({ state: "visible", timeout: 15000 });
      const line = box.locator(tid(`${l.key}-problem`)).first();
      const why = flat(await line.locator(tid(`${l.key}-why`)).innerText());
      const next = flat(await line.locator(tid(`${l.key}-next`)).innerText());
      const shown = flat(await shownText(box));
      check(`${label}: ${l.key}: the light says "${l.title}"`, shown.includes(l.title), shown);
      check(`${l.key} ${label}: the reason is the server's plain sentence`, why === (role === "customer" ? forCustomer(l.go.message, hostName) : l.go.message), why);
      check(`${l.key} ${label}: the next step is the ${role}'s`, next === l.next, next);
      check(`${l.key} ${label}: nothing above Technical details names an internal part or a step only an admin can take`, !internalWords.test(shown) && !adminOnly.test(shown), (internalWords.exec(shown) ?? adminOnly.exec(shown))?.[0]);
      if (role === "customer") check(`${l.key} ${label}: the step names the host`, next.includes(hostOf(hostName)), next);
      else check(`${l.key} ${label}: the admin is not told about "your host"`, !/your host/i.test(shown));
      report.push({ scenario: "B1", line: l.key, role, width, hostName: hostName ?? "", why, next });
      say(`      ${l.key}: why: ${why}\n      ${l.key}: next: ${next}`);
    }
    check(`${label}: no horizontal scroll with Technical details closed`, await noOverflow(page), (await overflowReport(page)).join("; "));
    await page.locator(tid("backup-status")).first().scrollIntoViewIfNeeded();
    await shot("closed");
    for (const l of lines) {
      const line = page.locator(tid(`${l.key}-problem`)).first();
      const t = await openTechnical(page, line);
      check(`${l.key} ${label}: Technical details open from the keyboard and hold the step, the admin's step and the server's words`, t.focused && t.open && l.tech.every((x) => t.text.includes(x)), t.text);
      say(`      ${l.key}: tech: ${t.text}`);
    }
    check(`${label}: no horizontal scroll with Technical details open`, await noOverflow(page), (await overflowReport(page)).join("; "));
    shellReadings(label, role, w);
    await shot("open");
  });

  // ---- E1, E2. A cPanel backup file that could not be made ---------------------
  for (const [sc, go, tech] of [["E1", goExportSpace, ["step: space", "The server has less than 2.0 GiB of disk free"]], ["E2", goExportDatabase, ["step: database", "MariaDB user"]]]) {
    say(`== ${sc}. a cPanel backup file that could not be made (${go.problem.step})`);
    for (const role of roles) for (const width of widths) await run(sc, role, width, async ({ page, w, hostName, label, shot }) => {
      await open(page, `/websites/sites/${id}/backups`);
      const alert = page.locator(tid("export-failed")).first();
      await alert.waitFor({ state: "visible", timeout: 15000 });
      await alert.scrollIntoViewIfNeeded();
      const what = flat(await alert.locator('[data-slot="alert-title"]').innerText());
      const why = flat(await alert.locator(tid("export-failed-why")).innerText());
      const next = flat(await alert.locator(tid("export-failed-next")).innerText());
      const shown = flat(await shownText(alert));
      const expectWhy = role === "customer" ? forCustomer(go.problem.message, hostName) : go.problem.message;
      const expectNext = role === "customer" ? forCustomer(go.problem.next, hostName) : go.problem.next;
      check(`${label}: the reason is the server's plain sentence`, why === expectWhy, why);
      check(`${label}: the next step is the server's step for this problem${role === "customer" ? ", with the host named" : ""}`, next === expectNext, next);
      check(`${label}: the fixed "make it again; look at Technical details" line is gone`, !/make it again; if it fails again/i.test(shown), shown);
      check(`${label}: the first-read sentence holds no internal name and no "whoever runs this server"`, !internalWords.test(firstSentence(why)) && !/whoever runs this server/i.test(firstSentence(why)), firstSentence(why));
      check(`${label}: nothing above Technical details names an internal part`, !internalWords.test(shown), internalWords.exec(shown)?.[0]);
      if (role === "customer") {
        check(`${label}: the customer never reads "whoever runs this server"`, !/whoever runs this server/i.test(shown));
        check(`${label}: no step only an admin can take is the customer's`, !adminOnly.test(shown), adminOnly.exec(shown)?.[0]);
        check(`${label}: the step names the host`, next.includes(hostOf(hostName)), next);
      } else check(`${label}: the admin is not told about "your host"`, !/your host/i.test(shown));
      check(`${label}: no horizontal scroll with Technical details closed`, await noOverflow(page), (await overflowReport(page)).join("; "));
      await shot("closed");
      const t = await openTechnical(page, alert);
      check(`${label}: Technical details open from the keyboard and hold the step and the server's own words`, t.focused && t.open && tech.every((x) => t.text.includes(x)) && t.text.includes(go.problem.detail), t.text);
      check(`${label}: no horizontal scroll with Technical details open`, await noOverflow(page), (await overflowReport(page)).join("; "));
      shellReadings(label, role, w);
      report.push({ scenario: sc, role, width, hostName: hostName ?? "", what, why, next, technical: t.text });
      say(`      what: ${what}\n      why:  ${why}\n      next: ${next}\n      tech: ${t.text}`);
      await shot("open");
    });
  }

  // ---- H1, H2. Always use HTTPS ------------------------------------------------
  for (const sc of ["H1", "H2"]) {
    say(sc === "H1" ? "== H1. Always use HTTPS refused: the website was suspended meanwhile (409)" : "== H2. Always use HTTPS with no connection to the server");
    for (const role of roles) for (const width of widths) await run(sc, role, width, async ({ page, w, hostName, label, shot }) => {
      await open(page, `/websites/sites/${id}/domains`);
      const toggle = page.locator(tid("always-https-switch")).first();
      await toggle.waitFor({ state: "visible", timeout: 15000 });
      if (sc === "H2") w.offline = (method, path) => (path === "/api/v1/session" && method === "GET") || path.endsWith("/always-https");
      await toggle.scrollIntoViewIfNeeded();
      await toggle.click();
      const alert = page.locator(tid("always-https-problem")).first();
      await alert.waitFor({ state: "visible", timeout: 15000 });
      await page.waitForTimeout(300);
      await alert.scrollIntoViewIfNeeded();
      const a = await readAlert(alert);
      const shown = flat(await shownText(alert));
      check(`${label}: says what happened`, a.what === "Always use HTTPS did not change.", a.what);
      let tech;
      if (sc === "H1") {
        check(`${label}: the reason is the server's: the website is suspended${role === "customer" ? ", and the host can resume it" : ""}`, a.why === (role === "customer" ? forCustomer(goSuspended.detail, hostName) : goSuspended.detail), a.why);
        check(`${label}: the next step suits both readers`, a.next === "The page has read the website again and shows it as it is now.", a.next);
        check(`${label}: the generic "the website changed" sentence does not hide the reason`, !/changed after the page read it/.test(shown), shown);
        tech = ["returned HTTP 409 (Conflict)", "Settings tab", "expected revision 3"];
        const blocked = flat(await page.locator(tid("always-https-blocked")).first().innerText().catch(() => ""));
        say(`      after the page read the website again: ${blocked}`);
      } else {
        check(`${label}: the reason says the panel could not reach its server`, a.why === "The panel could not reach its server.", a.why);
        check(`${label}: the next step is the ${role}'s`, a.next === (role === "admin" ? "Check that Sifruno is running and this computer is online, then try again." : `Check that this computer is online, then try again. If it keeps failing, contact ${hostOf(hostName)}.`), a.next);
        tech = ["GET /api/v1/session: network error"];
      }
      check(`${label}: nothing above Technical details names an internal part`, !internalWords.test(shown), internalWords.exec(shown)?.[0]);
      if (role === "customer") {
        check(`${label}: no step only an admin can take is the customer's`, !adminOnly.test(shown), adminOnly.exec(shown)?.[0]);
        check(`${label}: the reason or the step names the host`, `${a.why} ${a.next}`.toLowerCase().includes(hostOf(hostName).toLowerCase()), `${a.why} | ${a.next}`);
      } else check(`${label}: the admin is not told about "your host"`, !/your host/i.test(shown));
      check(`${label}: no horizontal scroll with Technical details closed`, await noOverflow(page), (await overflowReport(page)).join("; "));
      await shot("closed");
      const t = await openTechnical(page, alert);
      check(`${label}: Technical details open from the keyboard and hold the request${sc === "H1" ? " and the server's internal note" : ""}`, t.focused && t.open && tech.every((x) => t.text.includes(x)) && !t.text.includes("the server said"), t.text);
      check(`${label}: no horizontal scroll with Technical details open`, await noOverflow(page), (await overflowReport(page)).join("; "));
      shellReadings(label, role, w);
      report.push({ scenario: sc, role, width, hostName: hostName ?? "", ...a, technical: t.text });
      say(`      what: ${a.what}\n      why:  ${a.why}\n      next: ${a.next}\n      tech: ${t.text}`);
      await shot("open");
    });
  }

  // ---- S1, S2, S3. Signing in with no connection -------------------------------
  const lost = "The panel could not reach its server. This device may be offline, or the server may be down or restarting.";
  say("== S1. the sign-in form with no connection (who signs in is not known yet)");
  for (const role of roles) for (const width of widths) await run("S1", role === "admin" ? "admin-signing-in" : "customer-signing-in", width, async ({ page, w, label, shot }) => {
    w.who = noSession;
    await open(page, "/websites");
    await page.locator(tid("sign-in-username")).first().waitFor({ state: "visible", timeout: 15000 });
    await page.locator(tid("sign-in-username")).fill(role === "admin" ? "admin" : "bakery");
    await page.locator("#sign-in-password").fill("a long and unrelated password");
    await page.locator("#sign-in-code").fill("123456");
    w.offline = (method, path) => path === "/api/v1/session/login";
    await page.locator(tid("admin-sign-in")).locator('button[type="submit"]').click();
    const alert = page.locator(tid("auth-problem")).first();
    await alert.waitFor({ state: "visible", timeout: 15000 });
    const a = await readAlert(alert);
    check(`${label}: the reason says why in words for either reader`, a.why === lost, a.why);
    check(`${label}: the next step is one either reader can take`, a.next === "Check that this computer is online, then try again.", a.next);
    check(`${label}: no "Check that Sifruno is running", internal name or host step`, !/Sifruno is running|check that sifruno/i.test(a.shown) && !internalWords.test(a.shown) && !/whoever|your host/i.test(a.shown), a.shown);
    check(`${label}: the reason is not empty and not doubled with the next step`, a.why.length > 0 && !a.why.includes("try again"), a.why);
    check(`${label}: no horizontal scroll`, await noOverflow(page), (await overflowReport(page)).join("; "));
    report.push({ scenario: "S1", role, width, ...a });
    say(`      what: ${a.what}\n      why:  ${a.why}\n      next: ${a.next}`);
    await shot("open");
  });
  say("== S2. the page's sign-in check with no connection (nobody is known yet)");
  for (const width of widths) await run("S2", "visitor", width, async ({ page, w, label, shot }) => {
    w.offline = true;
    await open(page, "/websites");
    const alert = page.locator(tid("sign-in-check-problem")).first();
    await alert.waitFor({ state: "visible", timeout: 15000 });
    const a = await readAlert(alert);
    check(`${label}: the reason says why in words for either reader`, a.why === lost, a.why);
    check(`${label}: the next step is one either reader can take`, a.next === "Check that this device is online, then reload the page in a minute.", a.next);
    check(`${label}: no "the panel is running", internal name or host step`, !/is running/i.test(a.shown) && !internalWords.test(a.shown) && !/whoever|your host/i.test(a.shown), a.shown);
    check(`${label}: no horizontal scroll`, await noOverflow(page), (await overflowReport(page)).join("; "));
    report.push({ scenario: "S2", role: "visitor", width, ...a });
    say(`      what: ${a.what}\n      why:  ${a.why}\n      next: ${a.next}`);
    await shot("open");
  });
  say("== S3. a customer's setup link with no connection");
  for (const width of widths) await run("S3", "customer-setup", width, async ({ page, w, label, shot }) => {
    w.who = noSession;
    w.offline = (method, path) => path === "/api/v1/session/customer-setup/begin";
    await open(page, `/setup#${"s".repeat(43)}`);
    const alert = page.locator(tid("customer-setup-problem")).first();
    await alert.waitFor({ state: "visible", timeout: 15000 });
    const a = await readAlert(alert);
    check(`${label}: the reason says why in plain words`, a.why === lost, a.why);
    check(`${label}: the next step is the customer's own`, a.next === "Check that this device is online, then try again.", a.next);
    check(`${label}: no "Check that Sifruno is running" or internal name`, !/Sifruno is running/i.test(a.shown) && !internalWords.test(a.shown), a.shown);
    check(`${label}: no horizontal scroll`, await noOverflow(page), (await overflowReport(page)).join("; "));
    report.push({ scenario: "S3", role: "customer", width, ...a });
    say(`      what: ${a.what}\n      why:  ${a.why}\n      next: ${a.next}`);
    await shot("open");
  });
}
await browser.close();

const passed = checks.filter((c) => c.ok).length;
const failed = checks.length - passed;
say(`\n${passed}/${checks.length} checks passed; PASS ${passed}, FAIL ${failed}`);
const suffix = mode === "all" ? "" : `-${mode}`;
writeFileSync(join(outDir, `transcript${suffix}.txt`), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, `report${suffix}.json`), `${JSON.stringify({ checks, report }, null, 2)}\n`);
process.exit(failed === 0 ? 0 : 1);
