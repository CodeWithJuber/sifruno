// Browser proof for unit u01-home-attention (batch ux-attention): the
// admin's Home warns before a website's disk space, an API token or a
// customer's setup link runs out (docs/ux-workflows/admin.md P14, the S
// items).
//
// Admin's Home at 390 px (a touch phone) and 1440 px: one website at 88% of
// its disk limit, an API token that ends in 7 days, one that ended and is
// still listed, and a setup link that ran out, each with its words and a link
// that is clicked and lands on its screen; several websites and several
// setup links grouped into one item each; nothing that qualifies (the
// all-clear shows); the API tokens read refused (403), failing (503) or cut
// off, with the rest of Home drawn. A customer, and an admin viewing as one:
// the customer's Home as before, and no request to /api/v1/session/tokens or
// /api/v1/session/customers.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (tokens-api.ts, customers-api.ts, websites-api.ts, wordpress-api.ts,
// site-backups-api.ts, alerts-api.ts, api.ts). No panel server, no root
// broker and no dev VM are involved. The session's CSRF value is 43 letters
// "c" and is never printed.
//
//   NODE_PATH=/opt/node22/lib/node_modules node home-runs-out-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node home-runs-out-proof.mjs <origin> <out-dir> <customer-routes.json>");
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
const usage = (share) => ({ disk_used_bytes: Math.round(share * 5 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false });
const website = (accountId, domain, share = 0.24, change = {}) => ({
  account_id: accountId, username: `${domain.split(".")[0]}user`, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 }, aliases: [], redirect_count: 0, usage: usage(share), ...change,
});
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
const budget = { month: "2026-12", cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 0, remaining_usd_micros: 10000000, approval_required: true, over_cap: false, reconciliation_required: false };
const alertsAnswer = { $schema: "http://127.0.0.1:8080/Alerts.json", enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: "2026-12-11T12:05:00Z", last_delivery: null, revision: 2 };

// API tokens, in tokens-api.ts parseToken's shape. The prefix is a made-up
// one: no token secret exists anywhere in this proof.
const token = (n, name, expires, change = {}) => ({ id: `${n}`.repeat(32), name, prefix: `sfr_ab${n}cde`, created_at: "2026-09-01T10:00:00Z", expires_at: expires, last_used_at: "2026-12-10T08:00:00Z", expired: false, ...change });
const tokensEnding = [
  token(1, "WHMCS", "2026-12-18T10:00:00Z"),
  token(2, "Old import", "2026-12-01T10:00:00Z", { expired: true }),
  token(3, "Backup sync", "2027-05-01T10:00:00Z"),
];
const tokensQuiet = [token(3, "Backup sync", "2027-05-01T10:00:00Z")];
// Customer logins, in customers-api.ts parseCustomer's shape.
const login = (username, setup, expires, change = {}) => ({ username, websites: [shopId], disabled: false, setup, setup_expires_at: setup === "done" ? null : expires, created_at: "2026-12-01T09:00:00Z", ...change });
const loginsOneExpired = [login("shopcustomer", "done", null), login("bakery", "expired", "2026-12-09T09:00:00Z"), login("studio", "pending", "2026-12-12T09:00:00Z"), login("garden", "expired", "2026-12-05T09:00:00Z", { disabled: true })];
const loginsTwoExpired = [login("shopcustomer", "done", null), login("bakery", "expired", "2026-12-09T09:00:00Z"), login("florist", "expired", "2026-12-10T09:00:00Z")];
const loginsDone = [login("shopcustomer", "done", null)];

// A scenario: who is signed in, the websites, tokens, logins, and how the
// tokens route answers ("ok", 403, 503 or "lost").
function scenario(name, change = {}) {
  return { name, who: adminSession, sites: [website(shopId, "shop.example.com"), website(blogId, "blog.example.com"), website(cafeId, "cafe.example.com")],
    tokens: tokensQuiet, tokensMode: "ok", logins: loginsDone, reads: {}, sent: [], ...change };
}

function answer(s) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (method === "GET") s.reads[url.pathname] = (s.reads[url.pathname] ?? 0) + 1;
    if (method !== "GET" && method !== "HEAD") s.sent.push({ method, path: url.pathname });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, s.who);
    const limited = s.who.role === "customer" || Boolean(s.who.view_as);
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/session/tokens" && method === "GET") {
      if (s.tokensMode === 403) return json(403, problem(403, "The request's origin did not match the panel."), "application/problem+json");
      if (s.tokensMode === 503) return json(503, problem(503, "The API tokens could not be read right now."), "application/problem+json");
      if (s.tokensMode === "lost") return route.abort("connectionreset");
      return json(200, { items: s.tokens, capacity: 32 });
    }
    if (url.pathname === "/api/v1/session/customers" && method === "GET") return json(200, { items: s.logins, capacity: 500 });
    if (url.pathname === "/api/v1/alerts" && method === "GET") return json(200, alertsAnswer);
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites") return json(200, { sites: s.sites });
    const one = /^\/api\/v1\/websites\/sites\/([a-f0-9]{32})(\/usage)?$/.exec(url.pathname);
    if (one && method === "GET") {
      const site = s.sites.find((x) => x.account_id === one[1]);
      if (!site) return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "", error: "website_not_found" }, "application/problem+json");
      return one[2] ? json(200, site.usage) : json(200, { ...site, php_versions: ["8.2", "8.3"], php_installable: [] });
    }
    if (url.pathname === "/api/v1/platform") return json(200, platformReport);
    if (url.pathname === "/api/v1/server") return json(200, serverReport(disk(1, 40)));
    if (url.pathname === "/api/v1/services") return json(200, servicesReport);
    if (url.pathname === "/api/v1/websites/jobs") return json(200, { jobs: [] });
    if (url.pathname === "/api/v1/websites/backup-storage") return json(200, backupStorage);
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

async function open(s, width, path, marker) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone });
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
// Finite animations only: a loading pulse runs forever.
const settled = async (page) => {
  await page.evaluate(() => Promise.race([
    Promise.all(document.getAnimations().filter((a) => a.effect?.getComputedTiming().endTime !== Infinity).map((a) => a.finished.catch(() => {}))),
    new Promise((resolve) => setTimeout(resolve, 3000)),
  ])).catch(() => {});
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
    if (r.right > b.right + 1 || r.left < b.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} of ${Math.round(b.left)}..${Math.round(b.right)}`);
  }
  return out.slice(0, 4);
}, selector);
const inside = async (page, tag, selector, label) => {
  const out = await outside(page, selector);
  check(`${tag}: nothing sticks out of ${label} sideways`, Array.isArray(out) && out.length === 0, out === undefined ? "not found" : out.join("; "));
};
const shot = async (page, name) => { await page.evaluate(() => window.scrollTo(0, 0)); await settled(page); await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true }); };
const count = (page, selector) => page.locator(selector).count();
const path = (page) => { const u = new URL(page.url()); return `${u.pathname}${u.search}${u.hash}`; };
const waitPath = (page, want) => page.waitForFunction((w) => `${location.pathname}${location.search}${location.hash}` === w, want, { timeout: 8000 }).then(() => true, () => false);
const items = (page) => page.locator(`${tid("attention")} li`).evaluateAll((lis) => lis.map((li) => ({ id: li.dataset.testid, source: li.dataset.source, tone: li.dataset.tone, title: [...(li.querySelector("h3")?.childNodes ?? [])].filter((n) => !(n.nodeType === 1 && n.classList.contains("sr-only"))).map((n) => n.textContent).join(""), spoken: li.querySelector("h3 .sr-only")?.textContent ?? "", detail: li.querySelector("h3 + div")?.textContent ?? "", href: li.querySelector("a")?.getAttribute("href") ?? "", label: li.querySelector("a")?.textContent ?? "" })));
const homeDrawn = async (page) => (await count(page, tid("server-overview"))) === 1 && (await count(page, tid("home-websites"))) === 1 && (await count(page, tid("home-website"))) > 0;
const isNew = (x) => x.id === "attention-website-disk" || x.id === "attention-setup-link" || x.id.startsWith("attention-token-");
// A day as the panel writes it (format.ts formatDateTime "date": dateStyle medium, the reader's zone).
const dayOf = (page, iso) => page.evaluate((v) => new Intl.DateTimeFormat(undefined, { dateStyle: "medium" }).format(new Date(v)), iso);
const nbsp = (text) => text.replace(/ /g, " ");
// Wait until the tokens and logins reads have answered and the list drew them.
const waitItems = (page, n) => page.waitForFunction((want) => document.querySelectorAll('[data-testid="attention"] li').length >= want, n, { timeout: 15000 }).then(() => true, () => false);

for (const width of [390, 1440]) {
  const W = `${width}`;

  // ---- 1. One of each: a website near its limit, two tokens, a setup link -----------
  {
    const s = scenario(`each-${W}`, { sites: [website(shopId, "shop.example.com", 0.88), website(blogId, "blog.example.com"), website(cafeId, "cafe.example.com")], tokens: tokensEnding, logins: loginsOneExpired });
    const { context, page } = await open(s, width, "/", `${tid("attention")} li`);
    const tag = `admin ${W}, one of each`;
    check(`${tag}: the four items drew`, await waitItems(page, 4));
    const list = await items(page);
    check(`${tag}: four items, all Home's own, in order: website, ended token, ending token, setup link`, JSON.stringify(list.map((x) => x.id)) === JSON.stringify(["attention-website-disk", `attention-token-${"2".repeat(32)}`, `attention-token-${"1".repeat(32)}`, "attention-setup-link"]) && list.every((x) => x.source === "home"), JSON.stringify(list.map((x) => x.id)));
    check(`${tag}: all four are warnings, also said to a screen reader`, list.every((x) => x.tone === "warning" && x.spoken === "Warning: "), list.map((x) => `${x.tone} ${x.spoken}`).join());
    const [site, ended, ending, link] = list;
    check(`${tag}: the website says its name and share of its disk space`, site.title === "shop.example.com has used 88% of its disk space", site.title);
    check(`${tag}: and how much, and what a full disk does`, nbsp(site.detail) === "4.4 GiB of 5 GiB. When it is full, uploads and updates of the website can fail.", site.detail);
    check(`${tag}: its action opens the website's page`, site.label === "Open the website" && site.href === `/websites/sites/${shopId}`, `${site.label} ${site.href}`);
    const endedDay = await dayOf(page, "2026-12-01T10:00:00Z");
    const endingDay = await dayOf(page, "2026-12-18T10:00:00Z");
    check(`${tag}: the ended token: its name, and that it ended, on which day`, ended.title === `The API token Old import ended on ${endedDay}`, ended.title);
    check(`${tag}: and what to do`, ended.detail === "Programs that still use it are refused. Make a new token for them, then revoke this one.", ended.detail);
    check(`${tag}: the token about to end: its name and the day it ends`, ending.title === `The API token WHMCS ends on ${endingDay}`, ending.title);
    check(`${tag}: and what to do before then`, ending.detail === "Programs that use it stop working then. Make a new token and put it in them before that day.", ending.detail);
    check(`${tag}: the token far from its end is not listed`, !list.some((x) => x.title.includes("Backup sync")));
    check(`${tag}: both token actions open API tokens`, [ended, ending].every((x) => x.label === "Open API tokens" && x.href === "/security/api-tokens"), [ended, ending].map((x) => `${x.label} ${x.href}`).join("; "));
    const linkDay = await dayOf(page, "2026-12-09T09:00:00Z");
    check(`${tag}: the setup link: which customer`, link.title === "The setup link for bakery has expired", link.title);
    check(`${tag}: and what to do (a new setup link on Customers)`, link.detail === `It ended ${linkDay}, so bakery cannot sign in yet. Make a new setup link on Customers and send it to them.`, link.detail);
    check(`${tag}: not the still-valid link (studio) or the login with sign-in turned off (garden)`, !list.some((x) => /studio|garden/.test(`${x.title} ${x.detail}`)));
    check(`${tag}: its action opens Customers`, link.label === "Open Customers" && link.href === "/customers", `${link.label} ${link.href}`);
    check(`${tag}: the heading says 4`, /^Needs attention\s*4$/.test((await page.locator("#attention-heading").textContent()).trim()), await page.locator("#attention-heading").textContent());
    check(`${tag}: the first item's action is the filled button`, (await page.locator(`${tid("attention")} li`).first().locator("a").getAttribute("class")).includes("bg-primary"));
    check(`${tag}: no all-clear`, (await count(page, tid("all-clear"))) === 0);
    check(`${tag}: the rest of Home drew (strip, websites)`, await homeDrawn(page));
    check(`${tag}: Home read the API tokens once and the logins once`, s.reads["/api/v1/session/tokens"] === 1 && s.reads["/api/v1/session/customers"] === 1, JSON.stringify([s.reads["/api/v1/session/tokens"], s.reads["/api/v1/session/customers"]]));
    check(`${tag}: Home sent no change`, s.sent.length === 0, JSON.stringify(s.sent));
    check(`${tag}: no page overflow`, await noOverflow(page));
    await inside(page, tag, tid("attention"), "the Needs attention list");
    await shot(page, `home-each-${W}`);
    // Each action, clicked, lands on its screen.
    for (const [index, want, marker] of [[0, `/websites/sites/${shopId}`, tid("website-domain")], [1, "/security/api-tokens", "#page-title"], [2, "/security/api-tokens", "#page-title"], [3, "/customers", "#page-title"]]) {
      await page.goto(`${base}/`);
      await page.locator(`${tid("attention")} li`).nth(3).waitFor({ timeout: 15000 });
      await page.locator(`${tid("attention")} li`).nth(index).locator("a").click();
      const there = await waitPath(page, want);
      const drawn = await page.locator(marker).first().waitFor({ timeout: 15000 }).then(() => true, () => false);
      const title = drawn ? (await page.locator(marker).first().textContent())?.trim() : "(not drawn)";
      check(`${tag}: item ${index + 1}'s action opens ${want}, and the page draws`, there && drawn, `${path(page)} "${title}"`);
      if (index === 0) {
        // The website page agrees: its Disk space line needs a look, at the same reading.
        const line = page.locator(`${tid("health-line")}[data-check="disk"]`);
        const shown = await line.waitFor({ timeout: 15000 }).then(() => true, () => false);
        const state = shown ? await line.getAttribute("data-state") : "(none)";
        const detail = shown ? nbsp(await line.locator(tid("health-detail")).textContent()) : "";
        check(`${tag}: the website page's Disk space line also needs a look (88%)`, state === "attention" && detail.startsWith("4.4 GiB of 5 GiB (88%)"), `${state} ${detail}`);
        if (width === 1440) await shot(page, `landed-website-${W}`);
      }
      if (width === 1440 && index === 1) {
        await page.locator(`text=Old import`).first().waitFor({ timeout: 15000 }).catch(() => {});
        check(`${tag}: API tokens lists both tokens there`, (await count(page, "text=Old import")) > 0 && (await count(page, "text=WHMCS")) > 0);
        await shot(page, `landed-api-tokens-${W}`);
      }
      if (width === 1440 && index === 3) {
        await page.locator("text=bakery").first().waitFor({ timeout: 15000 }).catch(() => {});
        check(`${tag}: Customers shows bakery's link as expired there`, (await count(page, "text=Setup link expired")) > 0);
        await shot(page, `landed-customers-${W}`);
      }
    }
    await context.close();
  }

  // ---- 2. Several: grouped into one item each ---------------------------------------
  {
    const s = scenario(`grouped-${W}`, { sites: [website(shopId, "shop.example.com", 0.88), website(blogId, "blog.example.com", 1.02), website(cafeId, "cafe.example.com", 0.796)], logins: loginsTwoExpired });
    const { context, page } = await open(s, width, "/", `${tid("attention")} li`);
    const tag = `admin ${W}, several`;
    check(`${tag}: the two items drew`, await waitItems(page, 2));
    const list = await items(page);
    check(`${tag}: one website item and one setup-link item`, JSON.stringify(list.map((x) => x.id)) === JSON.stringify(["attention-website-disk", "attention-setup-link"]), JSON.stringify(list.map((x) => x.id)));
    const [sites, links] = list;
    check(`${tag}: a full website makes the group a problem, and it leads`, sites.tone === "danger" && sites.spoken === "Problem: ", `${sites.tone} ${sites.spoken}`);
    check(`${tag}: it counts the websites at or near their limit`, sites.title === "2 websites are at or near their disk limit", sites.title);
    check(`${tag}: and names each, fullest first; 79.6% (shown as 80% elsewhere) is not yet at the line`, sites.detail === "blog.example.com (full) and shop.example.com (88%). A website whose disk space is full cannot take uploads or updates.", sites.detail);
    check(`${tag}: its action opens Websites, whose Disk column shows each`, sites.label === "Open Websites" && sites.href === "/websites", `${sites.label} ${sites.href}`);
    check(`${tag}: the setup links are one item that names both customers`, links.title === "2 setup links have expired" && links.detail === "bakery and florist cannot sign in yet. Make each a new setup link on Customers and send it to them.", `${links.title} | ${links.detail}`);
    check(`${tag}: no page overflow`, await noOverflow(page));
    await inside(page, tag, tid("attention"), "the Needs attention list");
    await shot(page, `home-grouped-${W}`);
    await page.locator(`${tid("attention")} li`).first().locator("a").click();
    check(`${tag}: the website group's action opens /websites`, await waitPath(page, "/websites"), path(page));
    await context.close();
  }

  // ---- 3. Nothing qualifies ---------------------------------------------------------
  {
    const s = scenario(`quiet-${W}`, { sites: [website(shopId, "shop.example.com", 0.796), website(blogId, "blog.example.com"), website(cafeId, "cafe.example.com")], tokens: tokensQuiet, logins: [...loginsDone, login("studio", "pending", "2026-12-12T09:00:00Z")] });
    const { context, page } = await open(s, width, "/", tid("all-clear"));
    const tag = `admin ${W}, nothing qualifies`;
    check(`${tag}: "Nothing needs attention" shows`, (await page.locator(tid("all-clear")).textContent()) === "Nothing needs attention");
    check(`${tag}: no Needs attention list`, (await count(page, tid("attention"))) === 0);
    check(`${tag}: Home read the API tokens (and found nothing near its end)`, s.reads["/api/v1/session/tokens"] === 1, String(s.reads["/api/v1/session/tokens"]));
    check(`${tag}: the rest of Home drew`, await homeDrawn(page));
    check(`${tag}: no page overflow`, await noOverflow(page));
    await shot(page, `home-quiet-${W}`);
    await context.close();
  }

  // ---- 4. The API tokens read refused, failing or cut off ----------------------------
  for (const mode of [403, 503, "lost"]) {
    const s = scenario(`tokens-${mode}-${W}`, { sites: [website(shopId, "shop.example.com", 0.88), website(blogId, "blog.example.com"), website(cafeId, "cafe.example.com")], tokens: tokensEnding, tokensMode: mode, logins: loginsOneExpired });
    const { context, page } = await open(s, width, "/", `${tid("attention")} li`);
    const tag = `admin ${W}, tokens read ${mode}`;
    check(`${tag}: the other two items drew`, await waitItems(page, 2));
    await page.waitForTimeout(500);
    const list = await items(page);
    check(`${tag}: Home shows its other items and no token item`, JSON.stringify(list.map((x) => x.id)) === JSON.stringify(["attention-website-disk", "attention-setup-link"]), JSON.stringify(list.map((x) => x.id)));
    check(`${tag}: no problem box, no error banner on Home`, (await count(page, '[role="alert"]')) === 0 && (await count(page, tid("home-websites-problem"))) === 0, String(await count(page, '[role="alert"]')));
    check(`${tag}: the rest of Home drew (strip, websites)`, await homeDrawn(page));
    check(`${tag}: Home asked for the tokens`, (s.reads["/api/v1/session/tokens"] ?? 0) >= 1, String(s.reads["/api/v1/session/tokens"]));
    check(`${tag}: no page overflow`, await noOverflow(page));
    if (mode === 403) await shot(page, `home-tokens-refused-${W}`);
    await context.close();
  }
  // Refused with nothing else to show: the all-clear is not claimed.
  {
    const s = scenario(`tokens-refused-quiet-${W}`, { tokensMode: 403 });
    const { context, page } = await open(s, width, "/", tid("home-website"));
    const tag = `admin ${W}, tokens refused, nothing else`;
    await page.waitForFunction(() => document.querySelector('[data-testid="strip-backups"]')?.textContent?.includes("Nightly"), undefined, { timeout: 15000 }).catch(() => {});
    await page.waitForTimeout(800);
    check(`${tag}: no "Nothing needs attention", since the tokens could not be checked`, (await count(page, tid("all-clear"))) === 0);
    check(`${tag}: no Needs attention list, and Home drew`, (await count(page, tid("attention"))) === 0 && await homeDrawn(page));
    check(`${tag}: no page overflow`, await noOverflow(page));
    await context.close();
  }

  // ---- 5. A customer, and an admin viewing as one ------------------------------------
  for (const [who, sessionValue] of [["customer", customerSession], ["view-as", viewAsSession]]) {
    const s = scenario(`${who}-${W}`, { who: sessionValue, sites: [website(shopId, "shop.example.com", 0.88)], tokens: tokensEnding, logins: loginsOneExpired });
    const { context, page } = await open(s, width, "/", tid("customer-home"));
    const tag = `${who} ${W}`;
    await page.locator(tid("customer-all-clear")).or(page.locator(tid("customer-attention"))).first().waitFor({ timeout: 15000 });
    await page.waitForTimeout(800);
    check(`${tag}: Home is the customer's Home`, (await count(page, tid("customer-home"))) === 1 && (await count(page, tid("server-overview"))) === 0);
    check(`${tag}: no admin Needs attention list`, (await count(page, tid("attention"))) === 0);
    const text = await page.locator(tid("customer-home")).textContent();
    check(`${tag}: the customer's own disk item, as before`, text.includes("shop.example.com has used 88% of its disk space") && text.includes("Delete files you do not need."), text.slice(0, 160));
    // The customer's own words only. ("Open the website as its visitors see it." is the Visit tile's own line.)
    const found = /API token|[Ss]etup link|Open Customers|disk limit|websites (are|have)/.exec(text);
    check(`${tag}: nothing about API tokens, setup links or Customers`, !found, found ? text.slice(Math.max(0, found.index - 80), found.index + 60) : "");
    check(`${tag}: no admin item's button ("Open the website", "Open API tokens", "Open Customers")`, (await page.getByRole("link", { name: /^(Open the website|Open API tokens|Open Customers)$/ }).count()) === 0);
    check(`${tag}: no request to /api/v1/session/tokens`, !s.reads["/api/v1/session/tokens"], String(s.reads["/api/v1/session/tokens"]));
    check(`${tag}: no request to /api/v1/session/customers`, !s.reads["/api/v1/session/customers"], String(s.reads["/api/v1/session/customers"]));
    check(`${tag}: no page overflow`, await noOverflow(page));
    await shot(page, `home-${who}-${W}`);
    await context.close();
  }
}

await browser.close();
for (const e of errors) check(`no page error: ${e}`, false);
console.log(`\n${pass} PASS, ${fail} FAIL`);
process.exit(fail ? 1 : 0);
