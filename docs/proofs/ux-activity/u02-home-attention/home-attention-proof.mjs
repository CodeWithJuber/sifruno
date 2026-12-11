// Browser proof for unit u02-home-attention (batch ux-activity): the admin's
// Home shows what the server's checks found in its one "Needs attention"
// list, and Settings has a list of its sections that jumps to each.
//
// Home: no findings and nothing else (all clear); three findings (disk,
// certificate, backup), each action opening its screen; a finding that a
// Home item also covers (one item); the checks unreadable (403, 503, a lost
// connection) with Try again; the checks 3 s slow (the rest of Home first);
// "Alert settings" and "Get these as messages" landing on Settings at
// Alerts. Settings: the section list jumps to each section, /settings#alerts
// opened directly, Back, the first screen at 390 px, reduced motion. Ctrl+K:
// five words, each finds its section and Enter opens it. A customer and an
// admin viewing as one: Home as before, no request to /api/v1/alerts, no
// section in search. 390 px (a touch phone) and 1440 px.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (lib/alerts-api.ts parseAlerts, websites-api.ts, wordpress-api.ts,
// site-backups-api.ts, customers-api.ts, api.ts). No panel server, no root
// broker and no dev VM are involved. The session's CSRF value is 43 letters
// "c" and is never printed.
//
//   node home-attention-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node home-attention-proof.mjs <origin> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data ---------------------------------------------------------------

const now = new Date("2026-12-11T12:08:00Z");
const gib = 1024 ** 3;
// A website id is 32 lowercase hex characters, with letters in it.
const id = (letter) => letter.repeat(32);
const shopId = id("a");
const blogId = id("b");
const cafeId = id("c");
const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "shopcustomer", role: "customer", routes: customerRoutes });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "shopcustomer", routes: customerRoutes });
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };
const problem = (status, detail, extra = {}) => ({ $schema: "http://127.0.0.1:8080/ErrorModel.json", title: "Error", status, detail, ...extra });
const website = (accountId, domain, change = {}) => ({
  account_id: accountId, username: `${domain.split(".")[0]}user`, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 }, aliases: [], redirect_count: 0,
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false },
  ...change,
});
const shop = website(shopId, "shop.example.com");
const blog = website(blogId, "blog.example.com");
const cafe = website(cafeId, "cafe.example.com");
const disk = (n, used) => ({ available: true, reason: "", id: `disk-${n}`, label: `Volume ${n}`, total_bytes: 100 * gib, used_bytes: used * gib, free_bytes: (100 - used) * gib, used_percent: used });
const serverReport = (...disks) => ({
  sampled_at: now.toISOString(), os: "linux", arch: "amd64",
  collector: { name: "synthetic", version: "1", interval_seconds: 5, history_limit: 120, status: "available", reasons: [] },
  cpu: { available: true, reason: "", usage_percent: 12, logical_cores: 4, physical_cores: 2, model: "Synthetic CPU" },
  memory: { available: true, reason: "", total_bytes: 8 * gib, used_bytes: 3 * gib, available_bytes: 5 * gib, used_percent: 37.5 },
  storage: { available: true, reason: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40, disks },
  uptime: { available: true, reason: "", seconds: 864000 },
  network: { available: true, reason: "", bytes_received: 1e9, bytes_sent: 2e9, rx_bytes_per_second: 1000, tx_bytes_per_second: 2000 },
  history: [],
});
const servicesReport = { sampled_at: now.toISOString(), available: true, reason: "", manager: "systemd", truncated: false,
  items: [{ id: "lshttpd.service", name: "lshttpd.service", display_name: "lshttpd.service", status: "running", start_type: "automatic" }] };
const platformReport = { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] };
const backupStorage = { ready: true, public_key: "", configured: true, target: null, password_saved: true, nightly_at: "02:30", timezone: "UTC",
  last_drill: { account_id: shopId, domain: "shop.example.com", passed: true, checked_at: "2026-12-10T02:40:00Z", files: 10, message: "" }, last_prune: null };
const customerList = { items: [{ username: "shopcustomer", websites: [shopId], disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z" }], capacity: 500 };
const budget = { month: "2026-12", cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 0, remaining_usd_micros: 10000000, approval_required: true, over_cap: false, reconciliation_required: false };

// The three findings, as internal/alerts/checks.go words them.
const findings = {
  disk: { key: "disk:disk-1", kind: "disk", title: "Volume 1 is 91% full", detail: "9.0 GB of 100.0 GB is free. When it is full, websites cannot save uploads and backups fail. Delete files or old backups you no longer need, or add space to the server.", since: "2026-12-11T11:20:00Z" },
  certificate: { key: `certificate:${shopId}`, kind: "certificate", title: "The certificate of shop.example.com expires in 9 days", detail: "It ends on 20 December 2026 (UTC). The panel renews certificates 30 days before they end, so this one is not renewing. Open the website's Domains and SSL tab and check that its domains still point at this server.", since: "2026-12-10T09:00:00Z", website: shopId },
  backup: { key: `backup:${blogId}`, kind: "backup", title: "The last backup of blog.example.com failed", detail: "The backup that ended at 02:41 on 11 December 2026 (UTC) failed: The backup storage could not be reached. Open the website's Backups tab to see why, then back it up again.", since: "2026-12-11T02:45:00Z", website: blogId },
};
const alertsAnswer = (list, change = {}) => ({ $schema: "http://127.0.0.1:8080/Alerts.json", enabled: false, webhook_set: false, webhook_host: "", findings: list, checked_at: "2026-12-11T12:05:00Z", last_delivery: null, revision: 2, ...change });

// A scenario: who is signed in, the websites, the disks, and how the
// alerts route answers ("ok" with findings, a status, "lost", or a delay).
function scenario(name, change = {}) {
  return { name, who: adminSession, sites: [shop, blog, cafe], disks: [disk(1, 40)], alerts: { mode: "ok", findings: [], webhook_set: false, delayMs: 0 }, alertReads: 0, alertAnswers: [], sent: [], ...change };
}

function answer(s) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (method !== "GET" && method !== "HEAD") s.sent.push({ method, path: url.pathname, body: request.postData() ?? "" });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, s.who);
    const limited = s.who.role === "customer" || Boolean(s.who.view_as);
    if (url.pathname === "/api/v1/alerts") s.alertReads += method === "GET" ? 1 : 0;
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/alerts" && method === "GET") {
      const a = s.alerts;
      if (a.delayMs) await new Promise((resolve) => setTimeout(resolve, a.delayMs));
      s.alertAnswers.push(Date.now());
      if (a.mode === "lost") return route.abort("connectionreset");
      if (a.mode === 403) return json(403, problem(403, "The request's origin did not match the panel."), "application/problem+json");
      if (a.mode === 503) return json(503, problem(503, "The alert settings could not be read: the file that keeps them is damaged.", { errors: [{ message: "/var/lib/sifruno/alerts/alerts.json: not the panel's JSON" }] }), "application/problem+json");
      return json(200, alertsAnswer(a.findings, { webhook_set: a.webhook_set, webhook_host: a.webhook_set ? "hooks.example.com" : "", enabled: a.webhook_set }));
    }
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites") return json(200, { sites: s.sites });
    const one = /^\/api\/v1\/websites\/sites\/([a-f0-9]{32})$/.exec(url.pathname);
    if (one && method === "GET") {
      const site = s.sites.find((x) => x.account_id === one[1]);
      return site ? json(200, { ...site, php_versions: ["8.2", "8.3"], php_installable: [] }) : json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "", error: "website_not_found" }, "application/problem+json");
    }
    if (url.pathname === "/api/v1/platform") return json(200, platformReport);
    if (url.pathname === "/api/v1/server") return json(200, serverReport(...s.disks));
    if (url.pathname === "/api/v1/services") return json(200, servicesReport);
    if (url.pathname === "/api/v1/websites/jobs") return json(200, { jobs: [] });
    if (url.pathname === "/api/v1/websites/backup-storage") return json(200, backupStorage);
    if (url.pathname === "/api/v1/session/customers") return json(200, customerList);
    // Home reads the API tokens too (for any about to end), so the all-clear waits for them.
    if (url.pathname === "/api/v1/session/tokens" && method === "GET") return json(200, { items: [], capacity: 20 });
    if (url.pathname === "/api/v1/host-contact" && method === "GET") return json(200, { name: "", email: "", phone: "", url: "", revision: 0 });
    if (url.pathname === "/api/v1/budget") return json(200, budget);
    return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "", error: "not_found" }, "application/problem+json");
  };
}

// ---- Checks -----------------------------------------------------------------------

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();
const host = `panel.example.test:${new URL(origin).port || "80"}`;
const base = `http://${host}`;

async function open(s, width, path, marker, options = {}) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone, ...(options.reducedMotion ? { reducedMotion: "reduce" } : {}) });
  // Get started was hidden by this admin once complete, so the all-clear can show.
  await context.addInitScript(() => { try { localStorage.setItem("sifruno-get-started-hidden", "1"); } catch { /* none */ } });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${s.name} ${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|503)\b|ERR_CONNECTION_RESET|Failed to load resource/.test(m.text())) errors.push(`${s.name} ${width}: console: ${m.text()}`); });
  const api = answer(s);
  await context.route(`${base}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith("/api/")) return api(route);
    const response = await route.fetch({ url: `${origin}${url.pathname}${url.search}` });
    return route.fulfill({ response });
  });
  await page.goto(`${base}${path}`);
  await page.locator("#page-title").waitFor({ timeout: 15000 });
  if (marker) await page.locator(marker).first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const tid = (name) => `[data-testid="${name}"]`;
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const settled = async (page) => {
  await page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished.catch(() => {})))).catch(() => {});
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
    const cs = getComputedStyle(el);
    if (cs.position === "absolute" && cs.clip !== "auto" && el.classList.contains("sr-only")) continue;
    if (r.right > b.right + 1 || r.left < b.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""}${el.tagName === "INPUT" ? `(${el.outerHTML.slice(0, 160)}; ${cs.position} ${cs.opacity} ${cs.clipPath})` : ""} ${Math.round(r.left)}..${Math.round(r.right)} of ${Math.round(b.left)}..${Math.round(b.right)}`);
  }
  return out.slice(0, 4);
}, selector);
const inside = async (page, tag, selector, label) => {
  const out = await outside(page, selector);
  check(`${tag}: nothing sticks out of ${label} sideways`, Array.isArray(out) && out.length === 0, out === undefined ? "not found" : out.join("; "));
};
const shot = async (page, name, fullPage = true) => { if (fullPage) await page.evaluate(() => window.scrollTo(0, 0)); await settled(page); await page.screenshot({ path: join(outDir, `${name}.png`), fullPage }); };
const count = (page, selector) => page.locator(selector).count();
const path = (page) => { const u = new URL(page.url()); return `${u.pathname}${u.search}${u.hash}`; };
const activeId = (page) => page.evaluate(() => document.activeElement?.id || document.activeElement?.getAttribute("data-testid") || document.activeElement?.tagName);
// A heading is "in view": its top is below the sticky top bar (56 px) and
// within the window.
const inView = (page, elementId) => page.evaluate((x) => {
  const el = document.getElementById(x);
  if (!el) return undefined;
  const r = el.getBoundingClientRect();
  return r.top >= 56 - 1 && r.bottom <= innerHeight;
}, elementId);
const waitFocus = (page, elementId) => page.waitForFunction((x) => document.activeElement?.id === x, elementId, { timeout: 8000 }).then(() => true, () => false);
const waitPath = (page, want) => page.waitForFunction((w) => `${location.pathname}${location.search}${location.hash}` === w, want, { timeout: 8000 }).then(() => true, () => false);
// Focus reached by keyboard: Tab until the element is the active one.
async function tabTo(page, locator, limit = 80) {
  const handle = await locator.elementHandle();
  if (!handle) return 0;
  for (let i = 1; i <= limit; i++) {
    await page.keyboard.press("Tab");
    if (await page.evaluate((el) => document.activeElement === el, handle)) return i;
  }
  return 0;
}
const items = (page) => page.locator(`${tid("attention")} li`).evaluateAll((lis) => lis.map((li) => ({ id: li.dataset.testid, source: li.dataset.source, tone: li.dataset.tone, title: [...(li.querySelector("h3")?.childNodes ?? [])].filter((n) => !(n.nodeType === 1 && n.classList.contains("sr-only"))).map((n) => n.textContent).join(""), spoken: li.querySelector("h3 .sr-only")?.textContent ?? "", detail: li.querySelector("h3 + div")?.textContent ?? "", href: li.querySelector("a")?.getAttribute("href") ?? "", label: li.querySelector("a")?.textContent ?? "" })));
const homeDrawn = async (page) => (await count(page, tid("server-overview"))) === 1 && (await count(page, tid("home-websites"))) === 1 && (await count(page, tid("home-website"))) > 0;

for (const width of [390, 1440]) {
  const W = `${width}`;

  // ---- 1. Nothing needs attention ---------------------------------------------------
  {
    const s = scenario(`clear-${W}`);
    const { context, page } = await open(s, width, "/", tid("all-clear"));
    const tag = `admin ${W}, all clear`;
    check(`${tag}: "Nothing needs attention" shows`, (await page.locator(tid("all-clear")).textContent()) === "Nothing needs attention");
    check(`${tag}: no Needs attention list and no line about the checks`, (await count(page, tid("attention"))) === 0 && (await count(page, tid("home-alerts-unread"))) === 0 && (await count(page, tid("home-alerts-offer"))) === 0);
    check(`${tag}: Home asked for the alerts once`, s.alertReads === 1, String(s.alertReads));
    check(`${tag}: Home sent no change`, s.sent.length === 0, JSON.stringify(s.sent));
    check(`${tag}: no page overflow`, await noOverflow(page));
    await shot(page, `home-all-clear-${W}`);
    await context.close();
  }

  // ---- 2. Three findings ------------------------------------------------------------
  {
    const s = scenario(`three-${W}`, { alerts: { mode: "ok", findings: [findings.disk, findings.certificate, findings.backup], webhook_set: false } });
    const { context, page } = await open(s, width, "/", `${tid("attention")} li`);
    const tag = `admin ${W}, three findings`;
    await page.locator(`${tid("attention")} li`).nth(2).waitFor();
    const list = await items(page);
    check(`${tag}: three items, all from the server's checks`, list.length === 3 && list.every((x) => x.source === "alerts"), JSON.stringify(list.map((x) => x.id)));
    check(`${tag}: the failed backup (loses data) leads, then the disk and the certificate (need a look soon)`, list.map((x) => x.title).join(" | ") === [findings.backup.title, findings.disk.title, findings.certificate.title].join(" | "), list.map((x) => x.title).join(" | "));
    check(`${tag}: tones: backup a problem, the other two warnings, also said to a screen reader`, list.map((x) => x.tone).join() === "danger,warning,warning" && list.map((x) => x.spoken).join("|") === "Problem: |Warning: |Warning: ", list.map((x) => `${x.tone} ${x.spoken}`).join());
    check(`${tag}: each detail is the short first sentence`, list.map((x) => x.detail).join(" | ") === "The backup that ended at 02:41 on 11 December 2026 (UTC) failed: The backup storage could not be reached. | 9.0 GB of 100.0 GB is free. | It ends on 20 December 2026 (UTC).", list.map((x) => x.detail).join(" | "));
    check(`${tag}: each action names and links its screen`, JSON.stringify(list.map((x) => [x.label, x.href])) === JSON.stringify([["Open its Backups tab", `/websites/sites/${blogId}/backups`], ["Open Server, Storage", "/server/storage"], ["Open its Domains and SSL tab", `/websites/sites/${shopId}/domains`]]), JSON.stringify(list.map((x) => [x.label, x.href])));
    check(`${tag}: the heading says 3`, /^Needs attention\s*3$/.test((await page.locator("#attention-heading").textContent()).trim()), await page.locator("#attention-heading").textContent());
    const settingsLink = page.locator(tid("home-alert-settings"));
    check(`${tag}: the heading row links "Alert settings" to Settings at Alerts`, (await settingsLink.textContent()) === "Alert settings" && (await settingsLink.getAttribute("href")) === "/settings#alerts", await settingsLink.getAttribute("href"));
    const offer = page.locator(tid("home-alerts-offer"));
    check(`${tag}: no webhook saved, so one line offers "Get these as messages"`, (await offer.textContent()) === "These are shown in the panel only.Get these as messages" && (await page.locator(tid("home-alerts-offer-link")).getAttribute("href")) === "/settings#alerts", await offer.textContent());
    check(`${tag}: no all-clear`, (await count(page, tid("all-clear"))) === 0);
    check(`${tag}: the rest of Home drew (strip, websites)`, await homeDrawn(page));
    check(`${tag}: no page overflow`, await noOverflow(page));
    await inside(page, tag, tid("attention"), "the Needs attention list");
    await shot(page, `home-three-findings-${W}`);

    // Keyboard only: Tab to the first action, Enter, and the Backups tab opens.
    await page.locator("#page-title").focus().catch(() => {});
    const presses = await tabTo(page, page.locator(`${tid("attention")} li`).first().locator("a"));
    check(`${tag}: Tab reaches the first item's action (${presses} presses)`, presses > 0);
    await page.keyboard.press("Enter");
    check(`${tag}: Enter on it opens the website's Backups tab`, await waitPath(page, `/websites/sites/${blogId}/backups`), path(page));
    // Each other action, by a click, opens its screen.
    for (const [index, want] of [[1, "/server/storage"], [2, `/websites/sites/${shopId}/domains`]]) {
      await page.goto(`${base}/`);
      await page.locator(`${tid("attention")} li`).nth(2).waitFor({ timeout: 15000 });
      await page.locator(`${tid("attention")} li`).nth(index).locator("a").click();
      check(`${tag}: item ${index + 1}'s action opens ${want}`, await waitPath(page, want), path(page));
    }
    // "Alert settings": Settings at Alerts, heading in view and focused; Back returns Home.
    await page.goto(`${base}/`);
    await page.locator(tid("home-alert-settings")).waitFor({ timeout: 15000 });
    await page.locator(tid("home-alert-settings")).click();
    check(`${tag}: "Alert settings" opens /settings#alerts`, await waitPath(page, "/settings#alerts"), path(page));
    check(`${tag}: there the Alerts heading has focus`, await waitFocus(page, "alerts-heading"), await activeId(page));
    await settled(page);
    await page.waitForFunction(() => { const r = document.getElementById("alerts-heading").getBoundingClientRect(); return r.top >= 55 && r.bottom <= innerHeight; }, undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: and is in view`, await inView(page, "alerts-heading"), String(await page.evaluate(() => Math.round(document.getElementById("alerts-heading").getBoundingClientRect().top))));
    await page.goBack();
    check(`${tag}: Back returns to Home`, await waitPath(page, "/"), path(page));
    await page.locator(tid("home-alerts-offer-link")).waitFor({ timeout: 15000 });
    await page.locator(tid("home-alerts-offer-link")).click();
    check(`${tag}: "Get these as messages" opens /settings#alerts`, await waitPath(page, "/settings#alerts"), path(page));
    check(`${tag}: there the Alerts heading has focus`, await waitFocus(page, "alerts-heading"), await activeId(page));
    await settled(page);
    await page.waitForFunction(() => { const r = document.getElementById("alerts-heading").getBoundingClientRect(); return r.top >= 55 && r.bottom <= innerHeight; }, undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: and is in view, with the webhook form below it`, await inView(page, "alerts-heading") && (await count(page, tid("alerts-form"))) === 1, String(await page.evaluate(() => Math.round(document.getElementById("alerts-heading").getBoundingClientRect().top))));
    await shot(page, `settings-at-alerts-from-home-${W}`, false);
    check(`${tag}: Home and Settings sent no change`, s.sent.length === 0, JSON.stringify(s.sent));
    await context.close();
  }

  // ---- 3. A finding that a Home item also covers ------------------------------------
  {
    // Volume 1 at 91% by Home's own reading; the checks found the same volume.
    // shop's certificate expired by the website list; the checks found it too.
    const expiredShop = website(shopId, "shop.example.com", { https: { on: true, not_after: "2026-12-01T00:00:00Z" } });
    const expiredFinding = { ...findings.certificate, title: "The certificate of shop.example.com has expired", detail: "It ended on 1 December 2026 (UTC), so visitors get a security warning or plain http://." };
    const s = scenario(`dup-${W}`, { sites: [expiredShop, blog, cafe], disks: [disk(1, 91)], alerts: { mode: "ok", findings: [findings.disk, expiredFinding, findings.backup], webhook_set: true } });
    const { context, page } = await open(s, width, "/", `${tid("attention")} li`);
    const tag = `admin ${W}, findings Home already shows`;
    await page.locator(`${tid("attention")} li`).nth(2).waitFor();
    await page.waitForFunction(() => document.querySelectorAll('[data-testid="attention"] li[data-source="alerts"]').length > 0);
    const list = await items(page);
    check(`${tag}: three items, not five`, list.length === 3, JSON.stringify(list.map((x) => x.id)));
    check(`${tag}: the volume once, as Home's own item`, list.filter((x) => /Volume 1/.test(x.title)).length === 1 && list.some((x) => x.id === "attention-disk-disk-1" && x.source === "home"), JSON.stringify(list.map((x) => [x.id, x.title])));
    check(`${tag}: shop's certificate once, as Home's own item`, list.filter((x) => x.title.includes("shop.example.com")).length === 1 && list.some((x) => x.id === `attention-cert-${shopId}` && x.source === "home"));
    check(`${tag}: the failed backup, the checks' alone, is there`, list.some((x) => x.id === `attention-alert-backup:${blogId}`));
    check(`${tag}: order: the expired certificate (stops visitors), then the backup and the volume at 91%`, list.map((x) => x.id).join() === [`attention-cert-${shopId}`, `attention-alert-backup:${blogId}`, "attention-disk-disk-1"].join(), list.map((x) => x.id).join());
    check(`${tag}: a webhook is saved, so no "Get these as messages"`, (await count(page, tid("home-alerts-offer"))) === 0);
    check(`${tag}: no page overflow`, await noOverflow(page));
    await inside(page, tag, tid("attention"), "the Needs attention list");
    await shot(page, `home-no-duplicates-${W}`);
    await context.close();
  }

  // ---- 4. The checks cannot be read --------------------------------------------------
  for (const mode of [403, 503, "lost"]) {
    const s = scenario(`unread-${mode}-${W}`, { alerts: { mode, findings: [], webhook_set: false } });
    const { context, page } = await open(s, width, "/", tid("home-alerts-unread"));
    const tag = `admin ${W}, alerts ${mode === "lost" ? "connection lost" : `HTTP ${mode}`}`;
    check(`${tag}: Home's other sections all drew`, await homeDrawn(page) && (await count(page, tid("strip-disk"))) === 1);
    check(`${tag}: no all-clear`, (await count(page, tid("all-clear"))) === 0);
    const line = page.locator(tid("home-alerts-unread"));
    check(`${tag}: one quiet line says the server checks could not be read, with Try again`, (await count(page, tid("home-alerts-unread"))) === 1 && (await line.textContent()).startsWith("The server checks (disk space, certificates, backups) could not be read") && (await page.locator(tid("home-alerts-retry")).textContent()) === "Try again", await line.textContent());
    check(`${tag}: no page overflow`, await noOverflow(page));
    await inside(page, tag, tid("home-alerts-unread"), "the line");
    if (mode === 503) {
      await shot(page, `home-alerts-unread-503-${W}`);
      // Keyboard: Tab to Try again, Enter; the checks now answer, empty.
      s.alerts = { mode: "ok", findings: [], webhook_set: false };
      await page.locator("#page-title").focus().catch(() => {});
      const presses = await tabTo(page, page.locator(tid("home-alerts-retry")));
      check(`${tag}: Tab reaches Try again (${presses} presses)`, presses > 0);
      const before = s.alertReads;
      await page.keyboard.press("Enter");
      await page.locator(tid("all-clear")).waitFor({ timeout: 8000 }).catch(() => {});
      check(`${tag}: Try again reads the checks once more`, s.alertReads === before + 1, `${before} -> ${s.alertReads}`);
      check(`${tag}: read and empty, the line goes and "Nothing needs attention" shows`, (await count(page, tid("home-alerts-unread"))) === 0 && (await count(page, tid("all-clear"))) === 1);
      check(`${tag}: focus goes to the top of Home, not to the start of the page`, await waitFocus(page, "this-server-heading"), await activeId(page));
    }
    await context.close();
  }

  // ---- 5. The checks answer 3 s late --------------------------------------------------
  {
    const s = scenario(`slow-${W}`, { alerts: { mode: "ok", findings: [findings.backup], webhook_set: false, delayMs: 3000 } });
    const started = Date.now();
    const { context, page } = await open(s, width, "/", tid("home-website"));
    const tag = `admin ${W}, the checks 3 s slow`;
    const drawnAt = Date.now();
    check(`${tag}: the strip and the websites drew before the checks answered`, await homeDrawn(page) && s.alertAnswers.length === 0, `drawn after ${drawnAt - started} ms; answers so far ${s.alertAnswers.length}`);
    check(`${tag}: no all-clear while the checks are still reading`, (await count(page, tid("all-clear"))) === 0);
    await page.locator(`${tid("attention")} li`).first().waitFor({ timeout: 10000 });
    check(`${tag}: then the finding joins the list`, (await items(page)).some((x) => x.id === `attention-alert-backup:${blogId}`) && s.alertAnswers[0] > drawnAt, `answered ${s.alertAnswers[0] - started} ms after start (a time measure: depends on how busy the machine is)`);
    await context.close();
  }

  // ---- 6. Settings: the section list ---------------------------------------------------
  {
    const s = scenario(`settings-${W}`, { alerts: { mode: "ok", findings: [findings.backup], webhook_set: false } });
    const { context, page } = await open(s, width, "/settings", tid("settings-nav"));
    const tag = `admin ${W}, Settings`;
    await page.locator(tid("alerts-form")).waitFor({ timeout: 15000 });
    await page.locator(tid("your-business-form")).waitFor({ timeout: 15000 });
    const links = await page.locator(`${tid("settings-nav")} a`).evaluateAll((as) => as.map((a) => [a.textContent, a.getAttribute("href")]));
    check(`${tag}: the list names the four sections and their addresses`, JSON.stringify(links) === JSON.stringify([["Your business", "/settings#your-business"], ["Alerts", "/settings#alerts"], ["AI spending", "/settings#ai-spending"], ["Other settings", "/settings#other-settings"]]), JSON.stringify(links));
    const headings = await page.locator("h2").allTextContents();
    check(`${tag}: the sections keep their order (Alerts right after Your business)`, headings.indexOf("Alerts") === headings.indexOf("Your business") + 1 && headings.indexOf("AI spending") === headings.indexOf("Alerts") + 1, headings.join(" | "));
    const firstTop = await page.evaluate(() => document.getElementById("your-business-heading").getBoundingClientRect().top);
    check(`${tag}: the first section's heading is on the first screen`, firstTop > 0 && firstTop < (await page.evaluate(() => innerHeight)) - 40, `top ${Math.round(firstTop)} px`);
    const navHeight = await page.evaluate(() => document.querySelector('[data-testid="settings-nav"]').getBoundingClientRect().height);
    if (width < 768) check(`${tag}: on a phone the list is compact`, navHeight <= 100, `${Math.round(navHeight)} px tall`);
    check(`${tag}: no page overflow`, await noOverflow(page));
    await inside(page, tag, tid("settings-nav"), "the section list");
    await shot(page, `settings-top-${W}`, false);
    // Each link: the address takes its hash, its heading takes focus and is in view.
    for (const [section, heading] of [["alerts", "alerts-heading"], ["ai-spending", "ai-spending-heading"], ["other-settings", "other-settings-heading"], ["your-business", "your-business-heading"]]) {
      await page.locator(tid(`settings-nav-${section}`)).click();
      const there = await waitPath(page, `/settings#${section}`);
      const focused = await waitFocus(page, heading);
      await settled(page);
      await page.waitForFunction((h) => { const r = document.getElementById(h).getBoundingClientRect(); return r.top >= 55 && r.bottom <= innerHeight; }, heading, { timeout: 3000 }).catch(() => {});
      check(`${tag}: "${section}" in the list jumps there, focus on its heading, in view`, there && focused && await inView(page, heading), `${path(page)} focus=${await activeId(page)}`);
    }
    const marked = await page.locator(`${tid("settings-nav")} a[aria-current]`).evaluateAll((as) => as.map((a) => [a.dataset.testid, a.getAttribute("aria-current")]));
    check(`${tag}: only the section in the address is marked as current`, JSON.stringify(marked) === JSON.stringify([["settings-nav-your-business", "page"]]), JSON.stringify(marked));
    // Sticky on a wide screen: after jumping to the end, the list is still in view.
    if (width >= 1024) {
      await page.locator(tid("settings-nav-other-settings")).click();
      await waitFocus(page, "other-settings-heading");
      await settled(page);
      const navTop = await page.evaluate(() => document.querySelector('[data-testid="settings-nav"]').getBoundingClientRect().top);
      check(`${tag}: on a wide screen the list stays in view while the page scrolls`, (await page.evaluate(() => scrollY)) > 0 && navTop >= 0 && navTop < 200, `scrollY ${await page.evaluate(() => scrollY)}, list top ${Math.round(navTop)}`);
      await shot(page, `settings-scrolled-${W}`, false);
    }
    // Back returns to the section before.
    await page.goBack();
    check(`${tag}: Back returns to the address before`, await waitPath(page, width >= 1024 ? "/settings#your-business" : "/settings#other-settings"), path(page));
    // Keyboard only: Tab to "AI spending" in the list, Enter.
    await page.goto(`${base}/settings`);
    await page.locator(tid("settings-nav")).waitFor();
    await page.locator("#page-title").focus().catch(() => {});
    const presses = await tabTo(page, page.locator(tid("settings-nav-ai-spending")));
    check(`${tag}: Tab reaches "AI spending" in the list (${presses} presses)`, presses > 0);
    await page.keyboard.press("Enter");
    check(`${tag}: Enter jumps there, focus on its heading`, await waitPath(page, "/settings#ai-spending") && await waitFocus(page, "ai-spending-heading"), `${path(page)} ${await activeId(page)}`);
    check(`${tag}: Settings sent no change`, s.sent.length === 0, JSON.stringify(s.sent));
    await context.close();
  }

  // ---- 7. /settings#alerts opened directly, with reduced motion -----------------------
  for (const reduced of [false, true]) {
    const s = scenario(`direct-${reduced}-${W}`);
    const { context, page } = await open(s, width, "/settings#alerts", tid("settings-nav"), { reducedMotion: reduced });
    const tag = `admin ${W}, /settings#alerts opened directly${reduced ? ", reduced motion" : ""}`;
    check(`${tag}: focus on the Alerts heading`, await waitFocus(page, "alerts-heading"), await activeId(page));
    if (reduced) {
      // No animation: the position is final at once and stays.
      const a = await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve(scrollY)))));
      await page.waitForTimeout(400);
      const b = await page.evaluate(() => scrollY);
      check(`${tag}: moved at once, with no smooth scrolling`, a === b && a > 0 && (await page.evaluate(() => getComputedStyle(document.documentElement).scrollBehavior)) !== "smooth", `${a} then ${b}`);
    }
    await page.locator(tid("alerts-form")).waitFor({ timeout: 15000 });
    await settled(page);
    await page.waitForFunction(() => { const r = document.getElementById("alerts-heading").getBoundingClientRect(); return r.top >= 55 && r.bottom <= innerHeight; }, undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: the Alerts heading is in view once Your business has loaded above it`, await inView(page, "alerts-heading"), String(await page.evaluate(() => Math.round(document.getElementById("alerts-heading").getBoundingClientRect().top))));
    if (!reduced) await shot(page, `settings-direct-alerts-${W}`, false);
    await context.close();
  }

  // ---- 8. Ctrl+K finds each section ------------------------------------------------------
  {
    const s = scenario(`palette-${W}`);
    const { context, page } = await open(s, width, "/", tid("all-clear"));
    const tag = `admin ${W}, Ctrl+K`;
    for (const [word, section, heading] of [["Alerts", "alerts", "alerts-heading"], ["Webhook", "alerts", "alerts-heading"], ["Your business", "your-business", "your-business-heading"], ["Support email", "your-business", "your-business-heading"], ["AI spending", "ai-spending", "ai-spending-heading"]]) {
      await page.goto(`${base}/`);
      await page.locator(tid("all-clear")).waitFor({ timeout: 15000 });
      await page.locator("#page-title").click();
      await page.keyboard.press("Control+k");
      const input = page.locator('[data-slot="command-input"]');
      await input.waitFor({ timeout: 5000 });
      await page.waitForFunction(() => document.activeElement?.getAttribute("data-slot") === "command-input", undefined, { timeout: 5000 });
      await page.keyboard.type(word);
      const item = page.locator(tid(`command-settings-${section}`));
      await item.waitFor({ timeout: 5000 }).catch(() => {});
      await page.waitForFunction((x) => document.querySelector(`[data-testid="${x}"]`)?.hasAttribute("data-highlighted"), `command-settings-${section}`, { timeout: 5000 }).catch(() => {});
      const label = await item.textContent().catch(() => "");
      const highlighted = await item.getAttribute("data-highlighted").catch(() => null);
      check(`${tag}: "${word}" finds "${label}" first`, highlighted !== null && /^Settings › /.test(label ?? ""), `${label} highlighted=${highlighted !== null}`);
      if (word === "Webhook") {
        await inside(page, tag, '[role="dialog"]', "the search dialog");
        check(`${tag}: no page overflow with search open`, await noOverflow(page));
        await shot(page, `palette-webhook-${W}`, false);
      }
      await page.keyboard.press("Enter");
      const there = await waitPath(page, `/settings#${section}`);
      const focused = await waitFocus(page, heading);
      await settled(page);
      // A smooth scroll is not an animation the page lists: wait for its end (up to 3 s).
      await page.waitForFunction((h) => { const r = document.getElementById(h).getBoundingClientRect(); return r.top >= 55 && r.bottom <= innerHeight; }, heading, { timeout: 3000 }).catch(() => {});
      check(`${tag}: Enter opens /settings#${section} with focus on its heading, in view`, there && focused && await inView(page, heading), `${path(page)} focus=${await activeId(page)} top=${await page.evaluate((h) => Math.round(document.getElementById(h).getBoundingClientRect().top), heading)} scrollY=${await page.evaluate(() => Math.round(scrollY))} max=${await page.evaluate(() => document.documentElement.scrollHeight - innerHeight)}`);
    }
    await context.close();
  }

  // ---- 9. A customer, and an admin viewing as one ------------------------------------------
  for (const [who, sessionValue] of [["customer", customerSession], ["view-as", viewAsSession]]) {
    const s = scenario(`${who}-${W}`, { who: sessionValue, sites: [shop], alerts: { mode: "ok", findings: [findings.disk, findings.certificate, findings.backup], webhook_set: false } });
    const { context, page } = await open(s, width, "/", tid("customer-home"));
    const tag = `${who} ${W}`;
    await page.locator(tid("customer-all-clear")).or(page.locator(tid("customer-attention"))).first().waitFor({ timeout: 15000 });
    check(`${tag}: Home is the customer's Home`, (await count(page, tid("customer-home"))) === 1 && (await count(page, tid("server-overview"))) === 0);
    check(`${tag}: no Needs attention of the server, no line about its checks, no Alert settings`, (await count(page, tid("attention"))) === 0 && (await count(page, tid("home-alerts-unread"))) === 0 && (await count(page, tid("home-alert-settings"))) === 0);
    // Search for a section: none.
    await page.locator("#page-title").click();
    await page.keyboard.press("Control+k");
    await page.locator('[data-slot="command-input"]').waitFor({ timeout: 5000 });
    await page.waitForFunction(() => document.activeElement?.getAttribute("data-slot") === "command-input", undefined, { timeout: 5000 });
    for (const word of ["webhook", "alerts", "support email"]) {
      await page.locator('[data-slot="command-input"]').fill(word);
      await page.waitForTimeout(150);
      check(`${tag}: search for "${word}" lists no part of Settings`, (await count(page, '[data-testid^="command-settings-"]')) === 0 && (await count(page, tid("command-page-settings"))) === 0);
    }
    await page.keyboard.press("Escape");
    check(`${tag}: no request went to /api/v1/alerts`, s.alertReads === 0, String(s.alertReads));
    check(`${tag}: no page overflow`, await noOverflow(page));
    await shot(page, `home-${who}-${W}`);
    await context.close();
  }
}

await browser.close();
for (const e of errors) check(`no page error: ${e}`, false);
console.log(`\n${pass} passed, ${fail} failed`);
process.exit(fail ? 1 : 0);
