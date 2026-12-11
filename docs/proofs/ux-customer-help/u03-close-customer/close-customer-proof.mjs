// Browser proof for unit u03-close-customer (batch ux-customer-help): on
// Customers, an admin closes one customer in one flow: each website kept
// or deleted (a shared one starts as keep and says why), what a delete
// takes and leaves (deleteLists, word for word), a last backup offered as
// the Delete website dialog offers it, one typed confirmation, then the run
// (backups, each delete one at a time, the login last) that stops on a
// refusal or an outcome not known, and Try again that never sends a done
// step twice; the report; keyboard and focus; no control for a non-admin.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes and status codes of the real
// handlers: delete-website (internal/api/websites.go, internal/wizard/
// remove.go: confirm_domain and expected_revision only; 422 for a wrong
// domain, 409 for a stale revision, 200 {domain, removed, kept}; the
// website leaves every login, forgetWebsite), back-up-website
// (internal/api/backups.go: 202 {running}, 409 busy or no storage), and the
// login's delete (internal/operator/customer_admin.go deleteCustomer: body
// {}, 200 with the login, 404 customer_not_found, 503 operator_unavailable).
// No panel server, no root broker, no dev VM. Nothing here is a secret: the
// CSRF value is 43 letters "c"; names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node close-customer-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) { console.error("usage: node close-customer-proof.mjs <origin> <out-dir> <customer-routes.json>"); process.exit(2); }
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
const hid = (n) => `${n.toString(16).padStart(2, "0")}${"a".repeat(30)}`;
const ago = (ms) => new Date(now.getTime() - ms).toISOString();
const website = (n, domain, change = {}) => ({
  account_id: hid(n), username: `acct${n}`, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(0.6 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: gib, traffic_complete: true },
  aliases: [], redirect_count: 0, ...change,
});
const snap = (hex, time) => ({ id: hex.repeat(64), time, bytes: 500 * 1024 * 1024, files: 1200, databases: [] });
const longDomain = "a-very-long-subdomain-name-for-a-customer-website-that-keeps-going.shop.example.com";

function allSites() {
  const list = [
    // alice: one to delete with a backup, one suspended kept, one shared with bob.
    [website(1, "alpha.example.com", { aliases: [{ name: "www.alpha.example.com", https: "on" }], redirect_count: 1 }), { configured: true, ready: true, snapshots: [snap("1", ago(86400000))] }],
    [website(2, "bravo.example.com", { state: "suspended", revision: 7, suspension: { reason: "Invoice 1042 is unpaid", suspended_at: "2026-12-01T08:15:00Z", suspended_by: "admin" } }), { configured: true, ready: true, snapshots: [] }],
    [website(3, "shared.example.com"), { configured: true, ready: true, snapshots: [] }],
    // kim: kept.
    [website(4, "kilo.example.com"), { configured: true, ready: true, snapshots: [] }],
    [website(5, longDomain), { configured: true, ready: true, snapshots: [] }],
    // carla: a backup that fails.
    [website(6, "carla.example.com"), { configured: true, ready: true, snapshots: [] }],
    // dave: three to delete, the second refused.
    [website(7, "d1.example.com"), { configured: false, ready: true, snapshots: [] }],
    [website(8, "d2.example.com"), { configured: false, ready: true, snapshots: [] }],
    [website(9, "d3.example.com"), { configured: false, ready: true, snapshots: [] }],
    // erin: two to delete, the first's answer lost.
    [website(10, "e1.example.com"), { configured: false, ready: true, snapshots: [] }],
    [website(11, "e2.example.com"), { configured: false, ready: true, snapshots: [] }],
    // fay: kept; the login refused.
    [website(12, "fay.example.com"), { configured: false, ready: true, snapshots: [] }],
    // kbd: the keyboard pass.
    [website(13, "keys.example.com"), { configured: false, ready: true, snapshots: [] }],
  ];
  return Object.fromEntries(list.map(([site, backups]) => [site.account_id, { site, backups }]));
}
const login = (username, websites) => ({ username, websites, disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z" });
const logins = () => [
  login("alice", [hid(1), hid(2), hid(3)]),
  login("bob", [hid(3)]),
  login("carla", [hid(6)]),
  login("dave", [hid(7), hid(8), hid(9)]),
  login("empty", []),
  login("erin", [hid(10), hid(11)]),
  login("fay", [hid(12)]),
  login("kbd", [hid(13)]),
  login("kim", [hid(4), hid(5)]),
];

const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "alice", routes: customerRoutes });
// internal/operator WriteError and huma's problem bodies.
const opError = (status, code, detail) => ({ type: "about:blank", title: ({ 404: "Not Found", 503: "Service Unavailable", 403: "Forbidden" })[status] ?? "Error", status, detail, error: code, authenticated: false });
const huma = (status, title, detail, technical) => ({ title, status, detail, ...(technical ? { errors: [{ message: technical }] } : {}) });
const websiteStale = "This website changed after the page loaded it. Nothing was removed.";
const failMessage = "The storage server did not accept the connection, so nothing was backed up. Check that the storage server is on and reachable, then try again.";
const operatorUnavailable = "The change could not be saved on the server, so nothing changed. Check the panel's disk, then try again.";

// refuseDelete: id -> how many times its delete answers 409 (the revision
// moved; the server's own revision is bumped too); loseDelete: id -> the
// delete is done, then the connection drops before the answer;
// backupEnds: id -> "failed"; refuseLogin: username -> times it answers 503;
// deleteDelay: ms before each delete answer. After the review:
// refuseBusy: id -> times its delete answers 409 busy (no revision change);
// partlyDelete: id -> its delete removes the hosting account, then fails
// (503 "Removed before that: …", the website partly deleted, revision on);
// loseRunning: id -> the first delete's answer is lost while it still runs
// (the website still listed); the next delete waits for it and answers 404;
// failBackupReads: ids whose backups cannot be read (503);
// failSiteReads: how many next reads of the websites list answer 503.
function world(who, change = {}) {
  return { who, sites: allSites(), logins: logins(), sent: [], unanswered: [], refuseDelete: {}, loseDelete: new Set(), backupEnds: {}, refuseLogin: {}, deleteDelay: 0,
    refuseBusy: {}, partlyDelete: new Set(), loseRunning: new Set(), running: new Set(), failBackupReads: new Set(), failSiteReads: 0, ...change };
}
const busyWhy = "The account still had running processes after 3 attempts, so nothing was removed. Suspend the site first (that stops its processes and keeps the site off), then delete it again.";
const removedBefore = (u) => `The database server did not remove the database ${u}_wp. Removed before that: the hosting account ${u} with its files and its site on the web server. Still on the server: the database ${u}_wp. The hosting account is gone, so Websites lists this website as partly deleted. Delete it again to remove the rest.`;
const notFoundWhy = "That website was not found. It may have been removed already, or it was not made with New website. Nothing was removed.";

const backupsBody = (entry) => {
  const b = entry.backups;
  return { configured: b.configured, ready: b.ready, domain: entry.site.domain, revision: entry.site.revision, nightly_at: "02:30", timezone: "UTC",
    running: b.running ?? null, last_backup: b.last ?? null, last_restore: null, last_drill: null, snapshots: [...b.snapshots].sort((x, y) => Date.parse(y.time) - Date.parse(x.time)), snapshots_error: "" };
};

async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const access = routeOf(method, path) ? table[routeOf(method, path)] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, body) => json(status, body, "application/problem+json");
    const limited = w.who.role === "customer" || Boolean(w.who.view_as);
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    w.sent.push({ method, path, body: request.postData() ?? "", csrf: request.headers()["x-csrf-token"] === csrf, at: Date.now() });
    if (limited && access === "adminOnly") return problem(403, opError(403, "admin_only", "Only an admin can do this. Your login manages your own websites."));
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, { name: "", email: "", phone: "", url: "", revision: 1 });
    if (path === "/api/v1/session/customers" && method === "GET") return json(200, { items: [...w.logins].sort((a, b) => a.username.localeCompare(b.username)), capacity: 500 });
    if (path === "/api/v1/websites/sites" && method === "GET") {
      if (w.failSiteReads > 0) { w.failSiteReads -= 1; return problem(503, huma(503, "Service Unavailable", "The account service did not answer.")); }
      return json(200, { sites: Object.values(w.sites).map((e) => e.site) });
    }
    if (path === "/api/v1/websites/backup-storage" && method === "GET") return json(200, { ready: true, public_key: "", configured: true, target: null, password_saved: true, nightly_at: "02:30", timezone: "UTC", last_drill: null, last_prune: null });
    const cust = /^\/api\/v1\/session\/customers\/([^/]+)\/delete$/.exec(path);
    if (cust && method === "POST") {
      const name = decodeURIComponent(cust[1]);
      if (request.postData() !== "{}" || !w.sent.at(-1).csrf) return problem(400, opError(400, "invalid_request", "Invalid JSON request"));
      if (w.refuseLogin[name] > 0) { w.refuseLogin[name] -= 1; return problem(503, opError(503, "operator_unavailable", operatorUnavailable)); }
      const i = w.logins.findIndex((l) => l.username === name);
      if (i < 0) return problem(404, opError(404, "customer_not_found", "That customer is not on the list. It may have been removed. Reload the page."));
      const [removed] = w.logins.splice(i, 1);
      return json(200, removed);
    }
    const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})(\/.*)?$/.exec(path);
    const entry = m ? w.sites[m[1]] : undefined;
    const rest = m?.[2] ?? "";
    // A delete still running from a lost answer: the next one waits on the server's lock, then finds the website gone.
    if (m && w.running.has(m[1]) && method === "POST" && rest === "/delete") {
      w.running.delete(m[1]);
      delete w.sites[m[1]];
      for (const l of w.logins) l.websites = l.websites.filter((x) => x !== m[1]);
      return problem(404, huma(404, "Not Found", notFoundWhy));
    }
    if (m && !entry) return problem(404, huma(404, "Not Found", notFoundWhy));
    if (entry && method === "GET" && rest === "/backups" && w.failBackupReads.has(entry.site.account_id)) return problem(503, huma(503, "Service Unavailable", "The account service did not answer."));
    if (entry && method === "GET" && rest === "/backups") {
      const b = entry.backups;
      if (b.mine) {
        // A backup started here ends at the next read, with its result.
        b.running = null;
        const status = w.backupEnds[entry.site.account_id] ?? "succeeded";
        b.last = { kind: "backup", status, started_at: b.mine.started_at, finished_at: now.toISOString(), actor: "admin",
          message: status === "succeeded" ? "Backed up." : failMessage, ...(status === "failed" ? { step: "connect", detail: "ssh: connect to host backup.example.com port 22: Connection refused" } : {}) };
        if (status === "succeeded") b.snapshots.push(snap("9", now.toISOString()));
        b.mine = undefined;
      }
      return json(200, backupsBody(entry));
    }
    if (entry && method === "POST" && rest === "/backups") {
      const b = entry.backups;
      if (!b.configured) return problem(409, huma(409, "Conflict", "Backup storage is not set up, so nothing was started. Set it up under Backups first."));
      if (b.running) return problem(409, huma(409, "Conflict", "This site already has a backup, restore or drill running. Wait for it to finish, then try again."));
      const job = { kind: "backup", started_at: ago(1000), actor: "admin" };
      b.running = job; b.mine = job;
      return json(202, { running: job });
    }
    if (entry && method === "POST" && rest === "/delete") {
      if (w.deleteDelay) await new Promise((r) => setTimeout(r, w.deleteDelay));
      const body = JSON.parse(request.postData() ?? "{}");
      const extra = Object.keys(body).filter((k) => !["confirm_domain", "expected_revision"].includes(k));
      if (extra.length) return problem(422, huma(422, "Unprocessable Entity", "The request has a field this form does not use."));
      const sid = entry.site.account_id;
      if (body.expected_revision === entry.site.revision && w.refuseBusy[sid] > 0) { w.refuseBusy[sid] -= 1; return problem(409, huma(409, "Conflict", busyWhy)); }
      if (body.expected_revision === entry.site.revision && w.partlyDelete.has(sid)) {
        w.partlyDelete.delete(sid);
        entry.site.state = "partly_deleted"; entry.site.revision += 1;
        return problem(503, huma(503, "Service Unavailable", removedBefore(entry.site.username)));
      }
      if (body.expected_revision === entry.site.revision && w.loseRunning.has(sid)) { w.loseRunning.delete(sid); w.running.add(sid); return route.abort("connectionreset"); }
      if (w.refuseDelete[sid] > 0) { w.refuseDelete[sid] -= 1; entry.site.revision += 1; }
      if (body.confirm_domain !== entry.site.domain) return problem(422, huma(422, "Unprocessable Entity", `The domain you typed is not this website's domain, ${entry.site.domain}. Nothing was removed.`));
      if (body.expected_revision !== entry.site.revision) return problem(409, huma(409, "Conflict", websiteStale));
      const u = entry.site.username;
      delete w.sites[sid];
      for (const l of w.logins) l.websites = l.websites.filter((x) => x !== sid);
      if (w.loseDelete.has(sid)) { w.loseDelete.delete(sid); return route.abort("connectionreset"); }
      return json(200, { domain: entry.site.domain, removed: [`the hosting account ${u} with its files and its site on the web server`, `the database user ${u}_wp`, `the database ${u}_wp`], kept: [] });
    }
    w.unanswered.push(`${method} ${path}`);
    return problem(404, huma(404, "Not Found", "The stand-in has no answer for this request."));
  });
}

// ---- Checks -----------------------------------------------------------------

let pass = 0, fail = 0;
const started = Date.now();
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  [${Math.round((Date.now() - started) / 1000)}s] ${name}${!ok && detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();
const transcript = [];

async function open(w, width, path = "/customers", marker = "logins-list") {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone, timezoneId: "UTC", locale: "en-GB" });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width} ${path}: pageerror: ${e.message}`));
  page.on("console", (msg) => { if (msg.type() === "error" && !/\b(400|403|404|409|422|503)\b|ERR_CONNECTION_RESET|Failed to load resource/.test(msg.text())) errors.push(`${width} ${path}: console: ${msg.text()}`); });
  await serve(page, w);
  await page.goto(`${origin}${path}`);
  await page.getByTestId(marker).first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const dialogSel = "[data-testid=close-customer-dialog]";
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const dialogNoOverflow = (page) => page.evaluate((sel) => { const d = document.querySelector(sel); return !d || d.scrollWidth <= d.clientWidth + 1; }, dialogSel);
const settled = async (page) => {
  await page.evaluate(() => Promise.all(document.getAnimations().filter((a) => Number.isFinite(a.effect?.getComputedTiming?.().endTime ?? Infinity)).map((a) => a.finished.catch(() => {})))).catch(() => {});
  await page.waitForTimeout(150);
};
const dialogShot = async (page, name) => {
  const size = page.viewportSize();
  const tall = await page.locator(dialogSel).evaluate((el) => el.scrollHeight + 80).catch(() => size.height);
  await page.setViewportSize({ width: size.width, height: Math.max(size.height, tall) });
  await settled(page);
  await page.screenshot({ path: join(outDir, `${name}.png`) });
  await page.setViewportSize(size);
};
const text = (locator) => locator.first().evaluate((el) => (el.textContent ?? "").replace(/\s+/g, " ").trim());
const rowOf = (page, username) => page.locator(`[data-testid="login-row"][data-username="${username}"]`);
const posts = (w) => w.sent.filter((s) => s.method === "POST").map((s) => s.path.replace(/^\/api\/v1\/websites\/sites\/([0-9a-f]{2})a{30}/, "site:$1").replace("/api/v1/session/customers/", "login:"));
const dialog = (page) => page.locator(dialogSel);
const site = (page, domain) => dialog(page).locator(`[data-testid=close-website][data-domain="${domain}"]`);
const waitFinished = (page) => page.locator(`${dialogSel} [data-testid=close-run][data-state=finished]`).waitFor({ timeout: 30000 });
const log = (tag, w) => transcript.push(`## ${tag}\nunanswered: ${w.unanswered.join(", ") || "none"}\n${w.sent.map((s) => `${s.method} ${s.path}${s.method === "POST" ? ` ${s.body}` : ""}`).join("\n")}\n`);

async function openClose(page, username) {
  await rowOf(page, username).getByTestId("login-actions").click();
  const menu = page.getByRole("menu");
  await menu.waitFor();
  await menu.getByTestId("close-customer").click();
  await dialog(page).getByTestId("close-customer-form").waitFor();
  await settled(page);
}
async function confirm(page, username) {
  await dialog(page).getByTestId("close-typed").fill(username);
  await dialog(page).getByTestId("close-confirm-button").click();
}
async function choose(page, domain, choice) {
  await site(page, domain).getByTestId(`close-${choice}`).click();
  await page.waitForFunction(([sel, d, c]) => document.querySelector(`${sel} [data-testid=close-website][data-domain="${d}"]`)?.getAttribute("data-choice") === c, [dialogSel, domain, choice]);
}
const steps = (page) => dialog(page).getByTestId("close-step").evaluateAll((els) => els.map((el) => `${(el.textContent ?? "").replace(/\s+/g, " ").trim()}|${el.getAttribute("data-result")}`));

// Focus is on the element, and stays there after Base UI's own timers
// (about 5 and 40 ms after a focused control is removed).
async function focusHolds(page, testId, label) {
  const on = () => page.evaluate((t) => document.activeElement?.getAttribute("data-testid") === t, testId);
  const reached = await page.waitForFunction((t) => document.activeElement?.getAttribute("data-testid") === t, testId, { timeout: 5000 }).then(() => true, () => false);
  const held = [];
  for (const delay of [0, 10, 50, 100, 200]) { await page.waitForTimeout(delay); held.push(await on()); }
  const where = await page.evaluate(() => `${document.activeElement?.tagName} ${document.activeElement?.getAttribute("data-testid") ?? ""}`);
  check(`${label}: focus is on ${testId} and stays there`, reached && held.every(Boolean), `${where} ${held.join(",")}`);
}

// ---- 1. Keep all and remove the login (1440, 390) -------------------------------

for (const width of [1440, 390]) {
  const tag = `keep all ${width}`;
  const w = world(adminSession);
  const { context, page } = await open(w, width);
  await rowOf(page, "kim").getByTestId("login-websites-count").waitFor();
  await openClose(page, "kim");
  check(`${tag}: the title names the customer`, (await text(dialog(page).getByTestId("close-customer-title"))) === "Close kim?");
  const choices = await dialog(page).getByTestId("close-website").evaluateAll((els) => els.map((el) => `${el.getAttribute("data-domain")}:${el.getAttribute("data-choice")}`));
  check(`${tag}: both websites listed in domain order, each starting as keep`, JSON.stringify(choices) === JSON.stringify([`${longDomain}:keep`, "kilo.example.com:keep"]), choices.join(" "));
  check(`${tag}: the kept line says no customer login can open it after this`, (await text(site(page, "kilo.example.com").getByTestId("close-kept-line"))) === "Stays as it is: Live. After this, no customer login can open it.");
  check(`${tag}: the button says Remove login`, (await text(dialog(page).getByTestId("close-confirm-button"))) === "Remove login");
  check(`${tag}: the confirmation says no website is deleted`, (await text(dialog(page).getByTestId("close-confirm-heading"))) === "No website is deleted");
  check(`${tag}: no horizontal scroll`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, `keep-all-question-${width}`);
  await confirm(page, "kim");
  await waitFinished(page);
  check(`${tag}: only the login's delete was sent`, JSON.stringify(posts(w)) === JSON.stringify(["login:kim/delete"]), posts(w).join(", "));
  check(`${tag}: report title Closed kim`, (await text(dialog(page).getByTestId("close-customer-title"))) === "Closed kim");
  check(`${tag}: summary`, (await text(dialog(page).getByTestId("close-customer-description"))) === "Kept 2 websites, and removed kim's login.", await text(dialog(page).getByTestId("close-customer-description")));
  const kept = await dialog(page).getByTestId("close-kept-item").allTextContents();
  check(`${tag}: each kept website stays live and no customer login has it now`, kept.length === 2 && kept.every((k) => k.includes("Stays as it is: Live. No customer login can open it now.")), kept.join(" | "));
  check(`${tag}: a link to websites with no customer`, (await dialog(page).getByTestId("close-no-customer-link").getAttribute("href"))?.startsWith("/websites"));
  check(`${tag}: no horizontal scroll in the report`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, `keep-all-report-${width}`);
  await dialog(page).getByTestId("close-done").click();
  await dialog(page).waitFor({ state: "hidden" });
  await page.getByTestId("close-customer-notice").waitFor();
  await page.waitForFunction(() => !document.querySelector('[data-testid="login-row"][data-username="kim"]'), null, { timeout: 5000 }).catch(() => {});
  check(`${tag}: the row is gone after the list is read again`, (await rowOf(page, "kim").count()) === 0);
  check(`${tag}: the page notice`, (await text(page.getByTestId("close-customer-notice"))).startsWith("Kept 2 websites, and removed kim's login."));
  await page.screenshot({ path: join(outDir, `keep-all-page-${width}.png`), fullPage: true });
  log(tag, w);
  await context.close();
}

// ---- 2. Delete some, keep some, a shared one, a backup (1440, 390) --------------

for (const width of [1440, 390]) {
  const tag = `mixed ${width}`;
  const w = world(adminSession);
  const { context, page } = await open(w, width);
  await rowOf(page, "alice").getByTestId("login-websites-count").waitFor();
  await openClose(page, "alice");
  const shared = site(page, "shared.example.com");
  check(`${tag}: the shared website is marked shared and starts as keep`, (await shared.getAttribute("data-shared")) === "yes" && (await shared.getAttribute("data-choice")) === "keep");
  check(`${tag}: it says why`, (await text(shared.getByTestId("close-shared"))) === "Also opened by bob. Deleting it takes it from them too, so it is kept unless you choose Delete.");
  check(`${tag}: its kept line says another login can still open it`, (await text(shared.getByTestId("close-kept-line"))) === "Stays as it is: Live. Another customer login can still open it.");
  // Delete it for a moment: Stays names bob, from deleteLists.
  await choose(page, "shared.example.com", "delete");
  const sharedStays = await shared.getByTestId("close-stays").locator("li").allTextContents();
  check(`${tag}: deleting the shared one, Stays names bob without this website`, sharedStays.includes("The customer login bob, without this website"), sharedStays.join(" | "));
  await choose(page, "shared.example.com", "keep");
  await choose(page, "alpha.example.com", "delete");
  const alpha = site(page, "alpha.example.com");
  await alpha.locator("[data-testid=close-backup][data-offer=offer]").waitFor({ timeout: 10000 });
  const gone = await alpha.getByTestId("close-gone").locator("li").allTextContents();
  const stays = await alpha.getByTestId("close-stays").locator("li").allTextContents();
  check(`${tag}: Deleted for good is deleteLists' list`, JSON.stringify(gone) === JSON.stringify([
    "Its files and the hosting account acct1",
    "The database made with the website, or the databases copied in when it was moved here, with their database users",
    "Its 1 other domain and 1 redirect",
    "Its certificate, cron jobs and SSH keys for SFTP access",
    "Its cPanel backup file, if one is waiting to be downloaded",
  ]), gone.join(" | "));
  check(`${tag}: Stays is deleteLists' list, without the login being closed`, JSON.stringify(stays) === JSON.stringify([
    "Its backups on your backup storage. The panel no longer lists or restores them.",
    "Its entries in Activity",
    "Its DNS records at the domain's registrar or DNS host. Change them there.",
  ]), stays.join(" | "));
  check(`${tag}: Back up first is offered and ticked`, (await alpha.getByTestId("close-back-up").getAttribute("aria-checked")) === "true");
  check(`${tag}: the backup's words are the Delete dialog's`, (await text(alpha.getByTestId("close-backup"))).includes("Makes a backup of the website now, on your backup storage. Optional: you can delete without it."));
  check(`${tag}: the confirmation names the website to delete`, (await dialog(page).getByTestId("close-delete-list").locator("li").allTextContents()).join() === "alpha.example.com");
  check(`${tag}: it says the panel sends the domain itself`, (await text(dialog(page).getByTestId("close-domains-line"))) === "Deleting a website needs its domain as confirmation. After this one confirmation, the panel sends the domain for you.");
  check(`${tag}: the order`, (await text(dialog(page).getByTestId("close-order-line"))).startsWith("In this order: the backup you asked for, then the website, then the login last."));
  check(`${tag}: the button counts the deletes`, (await text(dialog(page).getByTestId("close-confirm-button"))) === "Delete 1 website and remove login");
  check(`${tag}: it says a change just before the delete stops the run`, (await text(dialog(page).getByTestId("close-check-line"))).endsWith("A change made in the moment between that read and the delete cannot be seen."));
  // B8: the name typed, then the backup unticked: the name is cleared, and it says why.
  await dialog(page).getByTestId("close-typed").fill("alice");
  await alpha.getByTestId("close-back-up").click();
  check(`${tag}: unticking the backup clears the typed name and says why`, (await dialog(page).getByTestId("close-typed").inputValue()) === "" && (await text(dialog(page).getByTestId("close-typed-reset"))) === "The choices changed, so type the sign-in name again.");
  await alpha.getByTestId("close-back-up").click();
  check(`${tag}: no horizontal scroll`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, `mixed-question-${width}`);
  await confirm(page, "alice");
  await dialog(page).locator("[data-testid=close-run][data-state=running]").waitFor();
  await dialogShot(page, `mixed-running-${width}`);
  await waitFinished(page);
  check(`${tag}: requests in order: backup, delete, login`, JSON.stringify(posts(w)) === JSON.stringify(["site:01/backups", "site:01/delete", "login:alice/delete"]), posts(w).join(", "));
  const del = w.sent.find((s) => s.path.endsWith("/delete") && s.path.includes("/sites/"));
  check(`${tag}: the delete sends the domain and revision only, with the CSRF token`, del.body === JSON.stringify({ confirm_domain: "alpha.example.com", expected_revision: 3 }) && del.csrf, del.body);
  const backupResult = w.sent.findIndex((s) => s.method === "GET" && s.path.endsWith(`${hid(1)}/backups`) && s.at > w.sent.find((x) => x.method === "POST" && x.path.endsWith("/backups")).at);
  check(`${tag}: the delete was sent after the backup's result was read`, backupResult >= 0 && backupResult < w.sent.indexOf(del));
  check(`${tag}: summary`, (await text(dialog(page).getByTestId("close-customer-description"))) === "Deleted 1 website and kept 2 websites, and removed alice's login.", await text(dialog(page).getByTestId("close-customer-description")));
  check(`${tag}: the backups line is the after-delete sentence`, (await text(dialog(page).getByTestId("close-deleted-backups"))).startsWith("If this website had backups, they are still on your backup storage. The panel no longer lists them; restoring one needs the backup password you saved."));
  check(`${tag}: its technical details name the storage tag`, (await dialog(page).getByTestId("close-deleted-technical").textContent()).includes(`restic snapshots tagged acct-${hid(1)}, host sifruno`));
  const kept = Object.fromEntries(await dialog(page).getByTestId("close-kept-item").evaluateAll((els) => els.map((el) => [el.getAttribute("data-domain"), (el.textContent ?? "").replace(/\s+/g, " ").trim()])));
  check(`${tag}: the suspended one stays suspended with no login`, kept["bravo.example.com"]?.endsWith("Stays as it is: Suspended. No customer login can open it now."), kept["bravo.example.com"]);
  check(`${tag}: the shared one stays live and bob still has it`, kept["shared.example.com"]?.endsWith("Stays as it is: Live. bob can still open it."), kept["shared.example.com"]);
  check(`${tag}: login removed`, (await dialog(page).getByTestId("close-login-result").getAttribute("data-removed")) === "yes");
  check(`${tag}: no horizontal scroll in the report`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, `mixed-report-${width}`);
  log(tag, w);
  await context.close();
}

// ---- 3. A backup asked for and failing (390) ---------------------------------------

{
  const tag = "backup fails 390";
  const w = world(adminSession, { backupEnds: { [hid(6)]: "failed" } });
  const { context, page } = await open(w, 390);
  await openClose(page, "carla");
  await choose(page, "carla.example.com", "delete");
  await site(page, "carla.example.com").locator("[data-testid=close-backup][data-offer=offer]").waitFor({ timeout: 10000 });
  await confirm(page, "carla");
  await waitFinished(page);
  check(`${tag}: only the backup was started; no delete, no login`, JSON.stringify(posts(w)) === JSON.stringify(["site:06/backups"]), posts(w).join(", "));
  check(`${tag}: the stop says the backup failed, not refused`, (await dialog(page).getByTestId("close-stop-problem").getAttribute("data-kind")) === "failed" && (await text(dialog(page).getByTestId("close-stop-kind"))) === "Failed: the backup ran and did not succeed.");
  check(`${tag}: the step says Failed`, (await steps(page))[0].includes("· Failed|refused"), (await steps(page))[0]);
  check(`${tag}: summary: a backup failed`, (await text(dialog(page).getByTestId("close-customer-description"))) === "A backup failed. No website was deleted. 1 website still to delete. The login carla was not removed.");
  check(`${tag}: what: The backup failed.`, (await text(dialog(page).getByTestId("close-stop-problem"))).startsWith("The backup failed."));
  check(`${tag}: why is the server's message`, (await text(dialog(page).getByTestId("close-stop-why"))) === failMessage);
  check(`${tag}: the login was not removed`, (await dialog(page).getByTestId("close-login-result").getAttribute("data-removed")) === "no" && w.logins.some((l) => l.username === "carla"));
  check(`${tag}: Try again is offered`, await dialog(page).getByTestId("close-try-again").isVisible());
  check(`${tag}: no horizontal scroll`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, "backup-fails-390");
  log(tag, w);
  await context.close();
}

// ---- 4. A delete refused midway, then Try again (1440) -------------------------------

{
  const tag = "refused midway 1440";
  const w = world(adminSession, { refuseDelete: { [hid(8)]: 1 } });
  const { context, page } = await open(w, 1440);
  await openClose(page, "dave");
  for (const d of ["d1", "d2", "d3"]) await choose(page, `${d}.example.com`, "delete");
  check(`${tag}: backups not set up: the Delete dialog's note`, (await text(site(page, "d1.example.com").getByTestId("close-backup-note"))).startsWith("Backups are not set up on this server, so no backup can be made first."));
  await confirm(page, "dave");
  await waitFinished(page);
  check(`${tag}: d1 deleted, d2 refused, d3 and the login never sent`, JSON.stringify(posts(w)) === JSON.stringify(["site:07/delete", "site:08/delete"]), posts(w).join(", "));
  check(`${tag}: the stand-in recorded no remove-login call`, !w.sent.some((s) => s.path.startsWith("/api/v1/session/customers/") && s.method === "POST"));
  check(`${tag}: the stop is refused, with the server's reason`, (await dialog(page).getByTestId("close-stop-problem").getAttribute("data-kind")) === "refused" && (await text(dialog(page).getByTestId("close-stop-why"))) === websiteStale);
  check(`${tag}: it says refused, not unknown`, (await text(dialog(page).getByTestId("close-stop-kind"))) === "Refused: the server said no, and why.");
  check(`${tag}: next step names where Try again continues`, (await text(dialog(page).getByTestId("close-stop-next"))).includes("continues from “Delete d2.example.com”"));
  const st = await steps(page);
  check(`${tag}: steps: done, refused, not sent, not sent`, JSON.stringify(st.map((s) => s.split("|")[1])) === JSON.stringify(["done", "refused", "not-sent", "not-sent"]), st.join(" ; "));
  check(`${tag}: summary`, (await text(dialog(page).getByTestId("close-customer-description"))) === "A step was refused. Deleted 1 website so far. 2 websites still to delete. The login dave was not removed.");
  await dialogShot(page, "refused-midway-1440");
  // Close, and the login is still on the page after the list is read again.
  await dialog(page).getByTestId("close-done").click();
  await dialog(page).waitFor({ state: "hidden" });
  await page.waitForTimeout(500);
  check(`${tag}: dave's row is still there`, (await rowOf(page, "dave").count()) === 1 && w.logins.some((l) => l.username === "dave"));
  check(`${tag}: the page notice says not closed`, (await page.getByTestId("close-customer-notice").getAttribute("data-tone")) === "partial");
  await page.screenshot({ path: join(outDir, "refused-midway-page-1440.png"), fullPage: true });
  log(tag, w);
  await context.close();
}

{
  const tag = "refused then Try again 390";
  const w = world(adminSession, { refuseDelete: { [hid(8)]: 1 } });
  const { context, page } = await open(w, 390);
  await openClose(page, "dave");
  for (const d of ["d1", "d2", "d3"]) await choose(page, `${d}.example.com`, "delete");
  await confirm(page, "dave");
  await waitFinished(page);
  await dialog(page).getByTestId("close-try-again").click();
  // B5: the website changed (its revision moved): shown as it is now, the admin chooses again; nothing sent.
  await dialog(page).getByTestId("close-changed").waitFor({ timeout: 10000 });
  check(`${tag}: after the 409, Try again sends nothing and shows d2 as it is now`, JSON.stringify(posts(w)) === JSON.stringify(["site:07/delete", "site:08/delete"]), posts(w).join(", "));
  const change = await text(dialog(page).getByTestId("close-change"));
  check(`${tag}: the change names d2, what changed and what it is now`, change === "d2.example.com It was changed after the page read it. Now: Live. Other customer logins that open it: none.", change);
  check(`${tag}: d1 (deleted) is not listed again; it is named as deleted before`, (await site(page, "d1.example.com").count()) === 0 && (await text(dialog(page).getByTestId("close-earlier"))) === "Deleted before this: d1.example.com.");
  check(`${tag}: d2 is back to keep, d3 still delete, the typed name empty`, (await site(page, "d2.example.com").getAttribute("data-choice")) === "keep" && (await site(page, "d3.example.com").getAttribute("data-choice")) === "delete" && (await dialog(page).getByTestId("close-typed").inputValue()) === "");
  check(`${tag}: no horizontal scroll in choose again`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, "refused-choose-again-390");
  await choose(page, "d2.example.com", "delete");
  await confirm(page, "dave");
  await page.waitForFunction((sel) => document.querySelector(`${sel} [data-testid=close-run]`)?.getAttribute("data-finished") === "yes", dialogSel, { timeout: 20000 });
  const sends = posts(w);
  check(`${tag}: chosen again, d2 is sent with its new revision; d1 not sent again`, JSON.stringify(sends) === JSON.stringify(["site:07/delete", "site:08/delete", "site:08/delete", "site:09/delete", "login:dave/delete"]), sends.join(", "));
  const d2 = w.sent.filter((s) => s.path === `/api/v1/websites/sites/${hid(8)}/delete`).map((s) => JSON.parse(s.body).expected_revision);
  check(`${tag}: the second d2 delete carries the revision read again`, JSON.stringify(d2) === "[3,4]", JSON.stringify(d2));
  const reread = w.sent.findIndex((s, i) => i > w.sent.findIndex((x) => x.path.endsWith(`${hid(8)}/delete`)) && s.method === "GET" && s.path === "/api/v1/websites/sites");
  check(`${tag}: the websites were read again before anything was sent again`, reread > 0 && reread < w.sent.map((s) => s.path).lastIndexOf(`/api/v1/websites/sites/${hid(8)}/delete`));
  check(`${tag}: closed`, (await text(dialog(page).getByTestId("close-customer-title"))) === "Closed dave");
  check(`${tag}: the report counts d1 from before`, (await text(dialog(page).getByTestId("close-customer-description"))) === "Deleted 3 websites, and removed dave's login.", await text(dialog(page).getByTestId("close-customer-description")));
  check(`${tag}: no horizontal scroll`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, "refused-try-again-390");
  log(tag, w);
  await context.close();
}

// ---- 5. Outcome not known midway, then Try again (1440, 390) -----------------------

for (const width of [1440, 390]) {
  const tag = `not known ${width}`;
  const w = world(adminSession, { loseDelete: new Set([hid(10)]) });
  const { context, page } = await open(w, width);
  await openClose(page, "erin");
  for (const d of ["e1", "e2"]) await choose(page, `${d}.example.com`, "delete");
  await confirm(page, "erin");
  await waitFinished(page);
  check(`${tag}: stopped after e1; e2 and the login not sent`, JSON.stringify(posts(w)) === JSON.stringify(["site:0a/delete"]), posts(w).join(", "));
  check(`${tag}: the stop is not known, not refused`, (await dialog(page).getByTestId("close-stop-problem").getAttribute("data-kind")) === "unknown");
  check(`${tag}: it says so`, (await text(dialog(page).getByTestId("close-stop-kind"))) === "Not known: the panel cannot tell whether this step happened.");
  check(`${tag}: what: could not confirm`, (await text(dialog(page).getByTestId("close-stop-problem"))).startsWith("The panel could not confirm the change."));
  check(`${tag}: next: Try again reads again first`, (await text(dialog(page).getByTestId("close-stop-next"))).includes("first reads the websites and logins again, to see whether “Delete e1.example.com” happened"));
  await dialogShot(page, `not-known-${width}`);
  await dialog(page).getByTestId("close-try-again").click();
  await page.waitForFunction((sel) => document.querySelector(`${sel} [data-testid=close-run]`)?.getAttribute("data-finished") === "yes", dialogSel, { timeout: 20000 });
  const sends = posts(w);
  check(`${tag}: after Try again: e2 and the login; e1 never sent twice`, JSON.stringify(sends) === JSON.stringify(["site:0a/delete", "site:0b/delete", "login:erin/delete"]), sends.join(", "));
  const counts = {};
  for (const s of sends) counts[s] = (counts[s] ?? 0) + 1;
  check(`${tag}: no request was sent twice`, Object.values(counts).every((n) => n === 1), JSON.stringify(counts));
  const firstPostAfter = w.sent.findIndex((s) => s.method === "POST" && s.path.endsWith(`${hid(11)}/delete`));
  const rereadSites = w.sent.findIndex((s, i) => i > w.sent.findIndex((x) => x.path.endsWith(`${hid(10)}/delete`)) && s.method === "GET" && s.path === "/api/v1/websites/sites");
  const rereadLogins = w.sent.findIndex((s, i) => i > w.sent.findIndex((x) => x.path.endsWith(`${hid(10)}/delete`)) && s.method === "GET" && s.path === "/api/v1/session/customers");
  check(`${tag}: the websites and logins were read again before the next send`, rereadSites > 0 && rereadLogins > 0 && rereadSites < firstPostAfter && rereadLogins < firstPostAfter);
  const st = await steps(page);
  check(`${tag}: e1 is done, seen when read again`, st[0].startsWith("Delete e1.example.com · Done (seen when read again)|done"), st[0]);
  check(`${tag}: summary`, (await text(dialog(page).getByTestId("close-customer-description"))) === "Deleted 2 websites, and removed erin's login.", await text(dialog(page).getByTestId("close-customer-description")));
  await dialogShot(page, `not-known-try-again-${width}`);
  log(tag, w);
  await context.close();
}

// ---- 6. Remove-login refused at the end (1440) --------------------------------------

{
  const tag = "login refused 1440";
  const w = world(adminSession, { refuseLogin: { fay: 1 } });
  const { context, page } = await open(w, 1440);
  await openClose(page, "fay");
  await confirm(page, "fay");
  await waitFinished(page);
  check(`${tag}: the stop is refused with the server's words`, (await dialog(page).getByTestId("close-stop-problem").getAttribute("data-kind")) === "refused" && (await text(dialog(page).getByTestId("close-stop-why"))) === operatorUnavailable);
  check(`${tag}: what: the login was not removed`, (await text(dialog(page).getByTestId("close-stop-problem"))).startsWith("The login was not removed."));
  check(`${tag}: the kept website: fay can still open it`, (await text(dialog(page).getByTestId("close-kept-item"))).endsWith("Stays as it is: Live. fay can still open it."));
  await dialogShot(page, "login-refused-1440");
  await dialog(page).getByTestId("close-try-again").click();
  await page.waitForFunction((sel) => document.querySelector(`${sel} [data-testid=close-run]`)?.getAttribute("data-finished") === "yes", dialogSel, { timeout: 20000 });
  check(`${tag}: Try again sent only the login, once more`, JSON.stringify(posts(w)) === JSON.stringify(["login:fay/delete", "login:fay/delete"]), posts(w).join(", "));
  check(`${tag}: closed`, (await text(dialog(page).getByTestId("close-customer-title"))) === "Closed fay");
  log(tag, w);
  await context.close();
}

// ---- 7. No websites (390); the typed confirmation wrong (1440) --------------------------

{
  const tag = "no websites 390";
  const w = world(adminSession);
  const { context, page } = await open(w, 390);
  await openClose(page, "empty");
  check(`${tag}: says the login has no websites`, (await text(dialog(page).locator("h3").first())) === "This login has no websites on this server");
  check(`${tag}: the order line`, (await text(dialog(page).getByTestId("close-order-line"))) === "The panel removes the login only. Every website stays as it is.");
  check(`${tag}: no horizontal scroll`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, "no-websites-390");
  await confirm(page, "empty");
  await waitFinished(page);
  check(`${tag}: only the login`, JSON.stringify(posts(w)) === JSON.stringify(["login:empty/delete"]));
  check(`${tag}: summary`, (await text(dialog(page).getByTestId("close-customer-description"))) === "Removed empty's login.");
  log(tag, w);
  await context.close();
}

{
  const tag = "typed wrong 1440";
  const w = world(adminSession);
  const { context, page } = await open(w, 1440);
  await openClose(page, "dave");
  await choose(page, "d1.example.com", "delete");
  await dialog(page).getByTestId("close-confirm-button").click();
  check(`${tag}: empty: asks to type the name`, (await text(dialog(page).getByTestId("close-typed-error"))) === "Type dave to confirm.");
  await confirm(page, "dav");
  check(`${tag}: wrong: says it is not dave`, (await text(dialog(page).getByTestId("close-typed-error"))) === "That is not dave. Type the sign-in name exactly as it is shown.");
  check(`${tag}: the field is marked and has focus`, (await dialog(page).getByTestId("close-typed").getAttribute("aria-invalid")) === "true" && await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "close-typed"));
  // B8: the right name typed, then a choice changed: the name is cleared, and it says why.
  await dialog(page).getByTestId("close-typed").fill("dave");
  await choose(page, "d2.example.com", "delete");
  check(`${tag}: changing a choice clears the typed name and says why`, (await dialog(page).getByTestId("close-typed").inputValue()) === "" && (await text(dialog(page).getByTestId("close-typed-reset"))) === "The choices changed, so type the sign-in name again.");
  await dialogShot(page, "typed-reset-1440");
  await dialog(page).getByTestId("close-confirm-button").click();
  check(`${tag}: the cleared name does not start anything`, (await text(dialog(page).getByTestId("close-typed-error"))) === "Type dave to confirm.");
  check(`${tag}: nothing was sent`, posts(w).length === 0);
  await dialogShot(page, "typed-wrong-1440");
  log(tag, w);
  await context.close();
}

// ---- 8. Keyboard only, with focus checks after each view swap (5 passes) --------------

for (let round = 1; round <= 5; round += 1) {
  const width = round % 2 ? 1440 : 390;
  const tag = `keyboard ${round} ${width}`;
  const w = world(adminSession, { refuseBusy: { [hid(13)]: 1 }, deleteDelay: 400 });
  const { context, page } = await open(w, width);
  await rowOf(page, "kbd").getByTestId("login-websites-count").waitFor();
  // Tab to kbd's row menu.
  let reached = false;
  for (let i = 0; i < 120 && !reached; i += 1) {
    await page.keyboard.press("Tab");
    reached = await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "login-actions" && document.activeElement.closest("[data-testid=login-row]")?.getAttribute("data-username") === "kbd");
  }
  check(`${tag}: Tab reaches kbd's row menu`, reached);
  await page.keyboard.press("Enter");
  await page.getByRole("menu").waitFor();
  let highlighted = false;
  for (let i = 0; i < 12 && !highlighted; i += 1) {
    highlighted = await page.evaluate(() => document.querySelector("[data-testid=close-customer]")?.hasAttribute("data-highlighted") ?? false);
    if (!highlighted) await page.keyboard.press("ArrowDown");
  }
  check(`${tag}: the arrow keys reach Close customer…`, highlighted);
  await page.keyboard.press("Enter");
  await dialog(page).getByTestId("close-customer-form").waitFor();
  await focusHolds(page, "close-customer-title", `${tag} open`);
  // Tab to the website's choice, the arrow key chooses Delete.
  await page.keyboard.press("Tab");
  check(`${tag}: Tab goes to the website's Keep`, await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "close-keep"));
  await page.keyboard.press("ArrowRight");
  await page.waitForFunction((sel) => document.querySelector(`${sel} [data-testid=close-website]`)?.getAttribute("data-choice") === "delete", dialogSel);
  check(`${tag}: ArrowRight chose Delete and focus is on it`, await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "close-delete"));
  let field = false;
  for (let i = 0; i < 20 && !field; i += 1) {
    await page.keyboard.press("Tab");
    field = await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "close-typed");
  }
  check(`${tag}: Tab reaches the confirmation field`, field);
  // Start waits until the website's backups are read (they decide the backup offer).
  await dialog(page).locator("[data-testid=close-backup]:not([data-offer=reading])").waitFor({ timeout: 10000 });
  await page.keyboard.type("kbd");
  await page.keyboard.press("Enter");
  // Swap 1: the form goes, the run comes: focus on Stop.
  await focusHolds(page, "close-stop", `${tag} form → run`);
  // Swap 2: the run ends refused: focus on Try again.
  await waitFinished(page);
  await focusHolds(page, "close-try-again", `${tag} run → report`);
  // B3: the re-read before Try again fails: back to the report, focus on Try again, nothing sent.
  w.failSiteReads = 1;
  await page.keyboard.press("Enter");
  await dialog(page).getByTestId("close-reread-problem").waitFor({ timeout: 10000 });
  await focusHolds(page, "close-try-again", `${tag} re-read fails → report`);
  check(`${tag}: nothing sent when the re-read failed`, JSON.stringify(posts(w)) === JSON.stringify(["site:0d/delete"]), posts(w).join(", "));
  await page.keyboard.press("Enter");
  // Swap 3: report → run again (reading first): focus on Stop or straight to the end.
  await page.waitForFunction((sel) => document.querySelector(`${sel} [data-testid=close-run]`)?.getAttribute("data-state") === "running", dialogSel, { timeout: 3000 }).catch(() => {});
  if (await dialog(page).locator("[data-testid=close-run][data-state=running]").count()) await focusHolds(page, "close-stop", `${tag} report → run`);
  await page.waitForFunction((sel) => document.querySelector(`${sel} [data-testid=close-run]`)?.getAttribute("data-finished") === "yes", dialogSel, { timeout: 20000 });
  // Swap 4: the run ends: focus on Close.
  await focusHolds(page, "close-done", `${tag} run → closed`);
  check(`${tag}: requests: delete refused, delete again, login`, JSON.stringify(posts(w)) === JSON.stringify(["site:0d/delete", "site:0d/delete", "login:kbd/delete"]), posts(w).join(", "));
  if (round === 1) await dialogShot(page, `keyboard-report-${width}`);
  await page.keyboard.press("Enter");
  await dialog(page).waitFor({ state: "hidden" });
  const back = await page.waitForFunction(() => {
    const el = document.activeElement;
    return el?.id === "logins-heading" || (el?.getAttribute("data-testid") === "login-actions");
  }, null, { timeout: 5000 }).then(() => true, () => false);
  check(`${tag}: focus goes back to the list (the row's menu, or the heading once the row is gone)`, back, await page.evaluate(() => `${document.activeElement?.tagName}#${document.activeElement?.id}`));
  log(tag, w);
  await context.close();
}

// ---- 10. After the review --------------------------------------------------------------

const finishedYes = (page) => page.waitForFunction((sel) => document.querySelector(`${sel} [data-testid=close-run]`)?.getAttribute("data-finished") === "yes", dialogSel, { timeout: 30000 });

// B1: a delete that removed part of the website, at both widths.
for (const width of [1440, 390]) {
  const tag = `partly deleted ${width}`;
  const w = world(adminSession, { partlyDelete: new Set([hid(7)]) });
  const { context, page } = await open(w, width);
  await openClose(page, "dave");
  for (const d of ["d1", "d2"]) await choose(page, `${d}.example.com`, "delete");
  await confirm(page, "dave");
  await waitFinished(page);
  check(`${tag}: only d1's delete was sent; d2 and the login not`, JSON.stringify(posts(w)) === JSON.stringify(["site:07/delete"]), posts(w).join(", "));
  check(`${tag}: the stop is partly deleted, not refused`, (await dialog(page).getByTestId("close-stop-problem").getAttribute("data-kind")) === "partly" && (await text(dialog(page).getByTestId("close-stop-kind"))) === "Partly deleted: the server removed part of the website, then a later step failed.");
  check(`${tag}: the alert's title says partly deleted, not "not deleted"`, (await text(dialog(page).getByTestId("close-stop-problem"))).startsWith("d1.example.com was only partly deleted."));
  check(`${tag}: the server's account of what went and what is left`, (await text(dialog(page).getByTestId("close-stop-why"))) === removedBefore("acct7"));
  const st = await steps(page);
  check(`${tag}: the step says Partly deleted`, st[0] === "Delete d1.example.com · Partly deleted|partly", st[0]);
  const summary = await text(dialog(page).getByTestId("close-customer-description"));
  check(`${tag}: the headline says partly deleted, never that nothing was deleted`, summary === "A website was only partly deleted. 1 website partly deleted. 1 website still to delete. The login dave was not removed." && !/No website was deleted/.test(summary), summary);
  check(`${tag}: listed under Partly deleted, not under not deleted`, (await text(dialog(page).getByTestId("close-partly-deleted").locator("h3"))) === "Partly deleted (1)" && (await dialog(page).getByTestId("close-partly-deleted").locator("li").allTextContents()).join() === "d1.example.com" && !(await text(dialog(page).getByTestId("close-not-deleted"))).includes("d1."));
  check(`${tag}: the login stays`, (await dialog(page).getByTestId("close-login-result").getAttribute("data-removed")) === "no" && w.logins.some((l) => l.username === "dave"));
  check(`${tag}: no horizontal scroll`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, `partly-deleted-${width}`);
  // Try again: d1 is now partly deleted, a change: the admin chooses again.
  await dialog(page).getByTestId("close-try-again").click();
  await dialog(page).getByTestId("close-changed").waitFor({ timeout: 10000 });
  check(`${tag}: Try again shows d1 as partly deleted and sends nothing`, (await text(dialog(page).getByTestId("close-change"))).startsWith("d1.example.com Its state is now Partly deleted (it was Live).") && posts(w).length === 1);
  await choose(page, "d1.example.com", "delete");
  check(`${tag}: choosing Delete again shows the short dialog's words`, (await text(site(page, "d1.example.com").getByTestId("close-partly"))) === "This removes its database. It cannot be undone.");
  await dialogShot(page, `partly-choose-again-${width}`);
  log(tag, w);
  await context.close();
}

// B2: a lost answer while the delete still runs; the resend answers 404; the list says it is gone.
{
  const tag = "lost then 404 1440";
  const w = world(adminSession, { loseRunning: new Set([hid(10)]) });
  const { context, page } = await open(w, 1440);
  await openClose(page, "erin");
  for (const d of ["e1", "e2"]) await choose(page, `${d}.example.com`, "delete");
  await confirm(page, "erin");
  await waitFinished(page);
  check(`${tag}: not known after the lost answer`, (await dialog(page).getByTestId("close-stop-problem").getAttribute("data-kind")) === "unknown");
  await dialog(page).getByTestId("close-try-again").click();
  await finishedYes(page);
  check(`${tag}: e1 sent again (still listed), answered 404, then e2 and the login`, JSON.stringify(posts(w)) === JSON.stringify(["site:0a/delete", "site:0a/delete", "site:0b/delete", "login:erin/delete"]), posts(w).join(", "));
  const st = await steps(page);
  check(`${tag}: e1 counted as done, seen when read again, not refused`, st[0] === "Delete e1.example.com · Done (seen when read again)|done", st[0]);
  check(`${tag}: closed, 2 deleted`, (await text(dialog(page).getByTestId("close-customer-description"))) === "Deleted 2 websites, and removed erin's login.");
  await dialogShot(page, "lost-then-404-1440");
  log(tag, w);
  await context.close();
}

// B2/B9: the login removed by someone else before Start: 404, the list confirms, "already removed".
{
  const tag = "login already removed 390";
  const w = world(adminSession);
  const { context, page } = await open(w, 390);
  await openClose(page, "fay");
  w.logins = w.logins.filter((l) => l.username !== "fay");
  await confirm(page, "fay");
  await waitFinished(page);
  check(`${tag}: one remove-login request, answered 404`, JSON.stringify(posts(w)) === JSON.stringify(["login:fay/delete"]));
  check(`${tag}: the step says already gone`, (await steps(page))[0] === "Remove the login fay · Already gone when read again|gone");
  check(`${tag}: the summary says already removed, not removed by this run`, (await text(dialog(page).getByTestId("close-customer-description"))) === "Kept 1 website, and fay's login was already removed.");
  check(`${tag}: the login line says so`, (await dialog(page).getByTestId("close-login-result").getAttribute("data-removed")) === "already" && (await text(dialog(page).getByTestId("close-login-result"))) === "The login fay was already removed, not by this run. They cannot sign in.");
  check(`${tag}: no horizontal scroll`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, "login-already-removed-390");
  log(tag, w);
  await context.close();
}

// B4: who opens a website, or the customer's list, changes between open and Start.
for (const width of [1440, 390]) {
  const tag = `changed before start ${width}`;
  const w = world(adminSession);
  const { context, page } = await open(w, width);
  await openClose(page, "dave");
  for (const d of ["d1", "d2"]) await choose(page, `${d}.example.com`, "delete");
  // Another admin gives d1 to bob, and takes d2 off dave.
  w.logins.find((l) => l.username === "bob").websites.push(hid(7));
  const dave = w.logins.find((l) => l.username === "dave");
  dave.websites = dave.websites.filter((x) => x !== hid(8));
  await confirm(page, "dave");
  await dialog(page).getByTestId("close-changed").waitFor({ timeout: 10000 });
  check(`${tag}: nothing was sent`, posts(w).length === 0, posts(w).join(", "));
  const changes = await dialog(page).getByTestId("close-change").evaluateAll((els) => els.map((el) => (el.textContent ?? "").replace(/\s+/g, " ").trim()));
  check(`${tag}: both changes named, with what they are now`, JSON.stringify(changes) === JSON.stringify([
    "d1.example.com It is now also opened by bob. Now: Live. Other customer logins that open it: bob.",
    "d2.example.com It is no longer given to dave. Now: Live. Other customer logins that open it: none.",
  ]), changes.join(" | "));
  check(`${tag}: d1 back to keep and marked shared; d2 no longer listed; the name empty`, (await site(page, "d1.example.com").getAttribute("data-choice")) === "keep" && (await site(page, "d1.example.com").getAttribute("data-shared")) === "yes" && (await site(page, "d2.example.com").count()) === 0 && (await dialog(page).getByTestId("close-typed").inputValue()) === "");
  check(`${tag}: the title is still the question`, (await text(dialog(page).getByTestId("close-customer-title"))) === "Close dave?");
  check(`${tag}: no horizontal scroll`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, `changed-before-start-${width}`);
  log(tag, w);
  await context.close();
}

// B4: a change before Try again.
{
  const tag = "changed before Try again 1440";
  const w = world(adminSession, { refuseBusy: { [hid(10)]: 1 } });
  const { context, page } = await open(w, 1440);
  await openClose(page, "erin");
  for (const d of ["e1", "e2"]) await choose(page, `${d}.example.com`, "delete");
  await confirm(page, "erin");
  await waitFinished(page);
  check(`${tag}: e1 refused busy`, (await text(dialog(page).getByTestId("close-stop-why"))) === busyWhy);
  w.logins.find((l) => l.username === "bob").websites.push(hid(11));
  await dialog(page).getByTestId("close-try-again").click();
  await dialog(page).getByTestId("close-changed").waitFor({ timeout: 10000 });
  check(`${tag}: nothing more sent`, JSON.stringify(posts(w)) === JSON.stringify(["site:0a/delete"]), posts(w).join(", "));
  check(`${tag}: e2 is named: now also opened by bob`, (await text(dialog(page).getByTestId("close-change"))).startsWith("e2.example.com It is now also opened by bob."));
  check(`${tag}: e1 keeps its Delete choice, e2 back to keep`, (await site(page, "e1.example.com").getAttribute("data-choice")) === "delete" && (await site(page, "e2.example.com").getAttribute("data-choice")) === "keep");
  // Chosen again: e1 alone, then the login.
  await confirm(page, "erin");
  await finishedYes(page);
  check(`${tag}: chosen again: e1 then the login; e2 kept`, JSON.stringify(posts(w)) === JSON.stringify(["site:0a/delete", "site:0a/delete", "login:erin/delete"]), posts(w).join(", "));
  check(`${tag}: e2 kept, bob can still open it`, (await text(dialog(page).getByTestId("close-kept-item"))).endsWith("Stays as it is: Live. bob can still open it."));
  await dialogShot(page, "changed-before-try-again-1440");
  log(tag, w);
  await context.close();
}

// B6: whether a backup or restore runs cannot be read before the delete: not sent.
{
  const tag = "backup reads fail 390";
  const w = world(adminSession, { failBackupReads: new Set([hid(10)]) });
  const { context, page } = await open(w, 390);
  await openClose(page, "erin");
  await choose(page, "e1.example.com", "delete");
  await site(page, "e1.example.com").locator("[data-testid=close-backup]:not([data-offer=reading])").waitFor({ timeout: 10000 });
  await confirm(page, "erin");
  await waitFinished(page);
  check(`${tag}: no delete and no login sent`, posts(w).length === 0, posts(w).join(", "));
  check(`${tag}: the stop: not sent, could not check`, (await dialog(page).getByTestId("close-stop-problem").getAttribute("data-kind")) === "blocked" && (await text(dialog(page).getByTestId("close-stop-kind"))) === "Not sent: the panel could not check that it was safe to send.");
  check(`${tag}: what happened`, (await text(dialog(page).getByTestId("close-stop-problem"))).startsWith("The panel could not read whether a backup or restore of e1.example.com is running, so it did not send the delete."));
  check(`${tag}: what to do next`, (await text(dialog(page).getByTestId("close-stop-next"))) === "Next step: Try again in a minute: the panel checks again before it sends “Delete e1.example.com”. Nothing already done is sent again.");
  check(`${tag}: the backups were read 3 times before giving up`, w.sent.filter((s) => s.method === "GET" && s.path.endsWith(`${hid(10)}/backups`)).length >= 3);
  check(`${tag}: no horizontal scroll`, await noOverflow(page) && await dialogNoOverflow(page));
  await dialogShot(page, "backup-reads-fail-390");
  log(tag, w);
  await context.close();
}

// ---- 9. A non-admin has no such control ---------------------------------------------

for (const [tag, who] of [["customer 390", customerSession], ["view-as 1440", viewAsSession]]) {
  const w = world(who);
  const width = tag.endsWith("390") ? 390 : 1440;
  const context = await browser.newContext({ viewport: { width, height: 844 }, deviceScaleFactor: 2, timezoneId: "UTC", locale: "en-GB" });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${tag}: pageerror: ${e.message}`));
  await serve(page, w);
  await page.goto(`${origin}/customers`);
  await page.waitForTimeout(2000);
  const controls = await page.locator("[data-testid=close-customer], [data-testid=close-customer-dialog]").count();
  // Open every row menu there is, if any.
  for (const button of await page.getByTestId("login-actions").all()) { await button.click(); await page.waitForTimeout(100); await page.keyboard.press("Escape"); }
  check(`${tag}: no Close customer control`, controls === 0 && (await page.locator("[data-testid=close-customer]").count()) === 0);
  check(`${tag}: nothing was posted`, posts(w).length === 0);
  check(`${tag}: no horizontal scroll`, await noOverflow(page));
  await page.screenshot({ path: join(outDir, `${tag.replace(" ", "-")}-customers.png`) });
  await context.close();
}

await browser.close();
writeFileSync(join(outDir, "requests-transcript.md"), `# Requests the stand-in received, per scenario\n\n${transcript.join("\n")}`);
for (const e of errors) check(`no page error: ${e}`, false);
check("zero page errors", errors.length === 0, errors.join(" | "));
console.log(`\nTOTAL  ${pass} PASS, ${fail} FAIL`);
process.exit(fail ? 1 : 0);
