// Browser proof for unit u03-activity-log (batch ux-activity): Activity,
// "Who changed what", second round. 130 recorded changes over four days,
// asked for 50 at a time (limit=50): entries under day headings (Today,
// Yesterday, then the date) with only the time in a row; from 768 px up one
// row per entry (time, what with its badge, what it was about, who) and
// Technical details opening below the row; on a phone two lines and the
// details button. Variant sentences ("Suspended a website", "Resumed a
// hosting account"), a repeat ("312 times, since 2:02 PM"), changes not
// listed ("40 more changes by this login were not listed"), what is kept
// and for how long, and the line that ends the record when nothing older is
// kept. Also: who in a person's words, a website by its domain and linked,
// a deleted website, an unknown operation by its method and path, Refused /
// Failed, the search, "Only what failed", "Show older" (the cursor sent),
// the empty state, a failed read (403, 503, lost connection), a 200-letter
// domain label, a 200-byte actor and a 128-letter database name, and
// "Recovery checkpoints" under it. A customer and an admin viewing as a
// customer: the page is not offered and nothing asks /api/v1/activity. The
// list by keyboard. 390 px (a touch phone) and 1440 px, in UTC, en-US.
//
// Stand-in API answers only: every /api/ request is answered here with
// synthetic JSON in the shapes web/src/lib/activity-api.ts
// (parseActivityPage) accepts, which are the shapes internal/api/activity.go
// answers (ActivityPage: items with variant, count, since, skipped;
// next_cursor; limit, failed=true and cursor in the query). No panel
// server, no root broker and no dev VM are involved. The session's CSRF
// value is 43 letters "c".
//
//   node activity-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) { console.error("usage: node activity-proof.mjs <origin> <out-dir> <customer-routes.json>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data ---------------------------------------------------------------

const now = new Date("2026-12-11T15:00:00Z");
const id = (letter) => letter.repeat(32);
const shopId = id("a"), longId = id("c"), goneId = id("d");
const longLabel = "l".repeat(200);
const longDomain = `${longLabel}.example.com`;
// The server keeps at most 200 bytes of an actor (activitylog.Clean), so
// "customer:" and 191 letters is the longest a real answer holds.
const longName = "n".repeat(191);
const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "bakery", role: "customer", routes: customerRoutes });
const viewingSession = session({ username: "admin", role: "admin", view_as: "bakery", routes: customerRoutes });
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };
const problem = (status, detail, extra = {}) => ({ $schema: "http://127.0.0.1:8080/ErrorModel.json", title: "Error", status, detail, ...extra });
const website = (accountId, domain) => ({
  account_id: accountId, username: "shopuser", domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 }, aliases: [], redirect_count: 0,
  usage: { disk_used_bytes: 1200000000, disk_limit_bytes: 5368709120, traffic_month: "2026-12", traffic_bytes: 3400000000, traffic_complete: false },
});
const sites = [website(shopId, "shop.example.com"), website(longId, longDomain)];
const trail = { items: [{ id: "t".repeat(32), parent: "", reason: "Edited wp-config.php", actor: "local-operator", created: "2026-12-10T09:00:00Z", state: "applied", files: 1 }] };

// The kinds of change, in the server's shape (internal/api ActivityEntry).
const kinds = [
  // A website's change carries its domain as the server had it then (findWebsite notes it).
  { actor: "local-operator", operation: "set-website-state", variant: "suspended", route: "/api/v1/websites/sites/{account_id}/state", ids: { account_id: shopId, domain: "shop.example.com" } },
  { actor: "local-operator", operation: "operator-create-customer", route: "/api/v1/session/customers", ids: {} },
  { actor: "customer:bakery", operation: "add-website-domain", route: "/api/v1/websites/sites/{account_id}/domain-add", ids: { account_id: shopId } },
  { actor: "admin:local-operator as customer:bakery", operation: "set-website-always-https", route: "/api/v1/websites/sites/{account_id}/always-https", ids: { account_id: shopId } },
  { actor: "local-operator", token: true, operation: "create-site", route: "/api/v1/sites", ids: { domain: "token.example.com" } },
  // Deleted since: the entry's own domain still names it.
  { actor: "local-operator", operation: "delete-website", route: "/api/v1/websites/sites/{account_id}/delete", ids: { account_id: goneId, domain: "old.example.com" } },
  { actor: "local-operator", operation: "brand-new-thing", route: "/api/v1/brand-new/{id}", ids: { id: "x1" } },
  // A customer uploading many files: one entry, counted (since 58 minutes before).
  { actor: "customer:bakery", operation: "upload-website-file", route: "/api/v1/websites/sites/{account_id}/files/upload", ids: { account_id: shopId }, count: 312, sinceBefore: 58 },
  { actor: "local-operator", operation: "operator-delete-customer", route: "/api/v1/session/customers/{username}/delete", ids: { username: "bakery" } },
  // A login past its budget: 40 changes before this one not listed.
  { actor: `customer:${longName}`, operation: "create-site-database", route: "/api/v1/websites/sites/{account_id}/databases", ids: { account_id: longId, name: "d".repeat(128) }, skipped: 40 },
  { actor: "local-operator", operation: "set-account-state", variant: "active", route: "/api/v1/accounts/{id}/state", ids: { id: shopId } },
  // A repeat whose run began the day before.
  { actor: "local-operator", operation: "save-alerts", route: "/api/v1/alerts", ids: {}, count: 2, sinceBefore: 20 * 60 },
  // A create names the domain it accepted; the website that has it now is linked.
  { actor: "local-operator", operation: "create-wordpress-website", route: "/api/v1/websites/wordpress", ids: { domain: "shop.example.com" } },
  // An entry from before domains were recorded, for a website deleted since.
  { actor: "local-operator", operation: "set-website-php", route: "/api/v1/websites/sites/{account_id}/php", ids: { account_id: goneId } },
];
const statusOf = (n) => n % 4 === 0 ? 403 : n % 7 === 0 ? 503 : 200;
const total = 130, step = 40;
// 130 entries, newest (130) first; one every 40 minutes back from 14:20.
const all = Array.from({ length: total }, (_, i) => {
  const n = total - i, k = kinds[i % kinds.length];
  const at = new Date(now.getTime() - (i + 1) * step * 60000);
  const status = k.count || k.skipped ? 200 : statusOf(n);
  return {
    id: n, at: at.toISOString(), actor: k.actor, token: Boolean(k.token), operation: k.operation, method: "POST", route: k.route, ids: k.ids,
    variant: k.variant ?? "", status, count: k.count ?? 1, since: new Date(at.getTime() - (k.sinceBefore ?? 0) * 60000).toISOString(), skipped: k.skipped ?? 0,
  };
});
const failedOnes = all.filter((e) => e.status >= 400);
const day = (iso) => iso.slice(0, 10);
const firstPage = all.slice(0, 50);

function scenario(name, change = {}) {
  return { name, who: adminSession, activity: "ok", reads: [], sent: [], ...change };
}

// GET /api/v1/activity as activity.go answers it: newest first, limit
// (default 50, 1 to 200) at a time, next_cursor the last id of the page
// when older ones remain; failed=true only refused or failed.
function activityPage(url) {
  const failed = url.searchParams.get("failed") === "true";
  const cursor = Number(url.searchParams.get("cursor") ?? 0);
  const limit = Number(url.searchParams.get("limit") ?? 50);
  if (!(limit >= 1 && limit <= 200)) return undefined;
  const source = (failed ? failedOnes : all).filter((e) => !cursor || e.id < cursor);
  const items = source.slice(0, limit);
  return { $schema: "http://127.0.0.1:8080/ActivityPage.json", items, next_cursor: source.length > limit ? String(items[limit - 1].id) : "" };
}

function answer(s) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (method !== "GET" && method !== "HEAD") s.sent.push({ method, path: url.pathname });
    if (url.pathname === "/api/v1/activity") s.reads.push(`${method} ${url.pathname}${url.search}`);
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, s.who);
    const limited = s.who.role === "customer" || Boolean(s.who.view_as);
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/activity" && method === "GET") {
      if (s.activity === "403") return json(403, { ...refusal, detail: "Your login cannot use this part of the panel. It manages your own websites; ask whoever runs this server for anything else." }, "application/problem+json");
      if (s.activity === "503") return json(503, problem(503, "The record of changes could not be read: the panel could not open its files. Changes are still made. Check the Sifruno service log, then try again."), "application/problem+json");
      if (s.activity === "lost") return route.abort("connectionreset");
      if (s.activity === "empty") return json(200, { items: [], next_cursor: "" });
      const body = activityPage(url);
      return body ? json(200, body) : json(422, problem(422, "limit must be 1 to 200"), "application/problem+json");
    }
    if (url.pathname === "/api/v1/trail") return json(200, trail);
    if (url.pathname === "/api/v1/host-contact" && method === "GET") return json(200, { name: "", email: "", phone: "", url: "", revision: 0 });
    if (url.pathname === "/api/v1/websites/sites") return json(200, { sites: limited ? [sites[0]] : sites });
    if (url.pathname === `/api/v1/websites/sites/${shopId}`) return json(200, { ...sites[0], php_versions: ["8.2", "8.3"] });
    if (url.pathname === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [] });
    if (url.pathname === "/api/v1/alerts" && method === "GET") return json(200, { enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: null, last_delivery: null, revision: 0 });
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
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone, timezoneId: "UTC", locale: "en-US" });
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
  if (marker) await page.getByTestId(marker).first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const settled = async (page) => { await page.evaluate(() => Promise.all(document.getAnimations().map((a) => a.finished))).catch(() => {}); await page.waitForTimeout(200); };
const outside = (page, selector) => page.evaluate((sel) => {
  const box = document.querySelector(sel);
  if (!box) return undefined;
  const b = box.getBoundingClientRect();
  const out = [];
  for (const el of box.querySelectorAll("*")) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    const cs = getComputedStyle(el);
    if (cs.position === "fixed" && cs.clipPath === "inset(50%)") continue;
    if (r.right > b.right + 1 || r.left < b.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} of ${Math.round(b.left)}..${Math.round(b.right)}`);
  }
  return out.slice(0, 4);
}, selector);
const inside = async (page, tag, selector, label) => {
  const out = await outside(page, selector);
  check(`${tag}: nothing sticks out of ${label} sideways`, Array.isArray(out) && out.length === 0, out === undefined ? "not found" : out.join("; "));
};
const shot = async (page, name) => { await page.evaluate(() => window.scrollTo(0, 0)); await settled(page); await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true }); };
const testId = (page) => page.evaluate(() => document.activeElement?.getAttribute("data-testid"));
const count = (page) => page.getByTestId("activity-count").textContent();
async function tabTo(page, wanted, limit = 200) {
  for (let i = 1; i <= limit; i++) {
    await page.keyboard.press("Tab");
    if (await testId(page) === wanted) return i;
  }
  return 0;
}
const waitCount = (page, text) => page.waitForFunction((t) => document.querySelector("[data-testid=activity-count]")?.textContent === t, text, { timeout: 10000 }).then(() => true, () => false);

// ---- A: the admin's record --------------------------------------------------------

const box = (locator) => locator.evaluate((el) => { const r = el.getBoundingClientRect(); return { top: r.top, bottom: r.bottom, height: r.height }; });
// About the shop website: by its id, or (a create, which names no account) by the domain it accepted.
const isShop = (e) => e.ids.account_id === shopId || (e.route.startsWith("/api/v1/accounts/") && e.ids.id === shopId) || (!e.ids.account_id && e.ids.domain === "shop.example.com");

for (const width of [390, 1440]) {
  const tag = `admin ${width}`;
  const wide = width >= 768;
  const s = scenario(`admin-${width}`);
  const { context, page } = await open(s, width, "/activity", "activity-list");
  // The websites list arrives on its own; wait for the domain link.
  await page.getByTestId("activity-website").first().waitFor({ timeout: 10000 });
  check(`${tag}: the page is "Activity" with its subtitle`, (await page.locator("#page-title").textContent()) === "Activity" && (await page.locator("#page-title + div").textContent()) === "Who changed what on this panel, and when.");
  const headings = await page.locator("main h2").allTextContents();
  check(`${tag}: "Who changed what" comes first, "Recovery checkpoints" under it`, headings.indexOf("Who changed what") === 0 && headings.indexOf("Recovery checkpoints") > 0, headings.join(" | "));
  const checkpointLine = await page.locator("#trail-heading").locator("xpath=../following-sibling::div[1]").textContent();
  check(`${tag}: the checkpoints say what they are`, checkpointLine.startsWith("Encrypted copies of website files, kept before a change so it can be undone."), checkpointLine);
  const kept = await page.getByTestId("activity-kept").textContent();
  check(`${tag}: it says what is kept and for how long, without "every change"`, kept.includes("Not kept: what was only looked at, sign-ins") && kept.includes("The newest 5,000 to 10,000 changes are kept") && kept.includes("depends on how busy the server is") && !/every change/i.test(kept), kept.slice(0, 120));
  check(`${tag}: the first read asked for 50`, s.reads[0] === "GET /api/v1/activity?limit=50", s.reads.join(", "));
  check(`${tag}: 50 entries are listed and counted`, (await page.getByTestId("activity-entry").count()) === 50 && (await count(page)) === "50 changes loaded", await count(page));

  // Day headings, newest first; only the time in a row.
  const days = await page.getByTestId("activity-day").allTextContents();
  check(`${tag}: entries are under "Today" and "Yesterday"`, JSON.stringify(days) === JSON.stringify(["Today", "Yesterday"]), days.join(" | "));
  const today = firstPage.filter((e) => day(e.at) === "2026-12-11").length;
  const todayItems = await page.getByTestId("activity-day").first().locator("xpath=following-sibling::ul[1]").getByTestId("activity-entry").count();
  check(`${tag}: "Today" holds today's ${today} changes`, todayItems === today, `${todayItems}`);
  const first = page.getByTestId("activity-entry").nth(0);
  const firstTime = first.getByTestId("activity-time");
  check(`${tag}: a row shows only the time`, /^2:20\sPM$/.test(await firstTime.textContent()), await firstTime.textContent());
  check(`${tag}: the full date and how long ago are its title`, /Dec 11, 2026.*\(40 minutes ago\)/.test(await firstTime.getAttribute("title")), await firstTime.getAttribute("title"));

  // The newest (130) is a suspend, by the admin, done.
  check(`${tag}: newest: "Suspended a website" (its variant) by Admin, done`, all[0].variant === "suspended" && (await first.getByTestId("activity-what").textContent()) === "Suspended a website" && (await first.getByTestId("activity-who").textContent()) === "Admin" && (await first.getAttribute("data-outcome")) === "done" && (await first.getByTestId("activity-outcome").count()) === 0);
  const link = first.getByTestId("activity-website");
  check(`${tag}: its website shows by domain, linked to its page`, (await link.textContent()) === "shop.example.com" && (await link.getAttribute("href")) === `/websites/sites/${shopId}`, await link.getAttribute("href"));
  const whatSeen = await page.getByTestId("activity-what").allTextContents();
  check(`${tag}: a hosting account's variant reads "Resumed a hosting account"`, whatSeen.includes("Resumed a hosting account"));
  check(`${tag}: no "Suspended or resumed" is shown when the variant is known`, !whatSeen.some((w) => w.includes("Suspended or resumed")));
  for (const w of ["Created a customer login", "Added a domain to a website", "Changed Always use HTTPS on a website", "Created a static site", "Deleted a website", "Changed the alert settings", "Deleted a customer login", "Created a database", "Uploaded a file to a website"]) check(`${tag}: the sentence "${w}" is shown`, whatSeen.includes(w));
  check(`${tag}: an unknown operation shows by method and path`, whatSeen.includes("POST /api/v1/brand-new/{id}"));
  const whoSeen = await page.getByTestId("activity-who").allTextContents();
  for (const w of ["Admin", "Customer bakery", "Admin, viewing as bakery", "An API token", `Customer ${longName}`]) check(`${tag}: who reads "${w.length > 40 ? `${w.slice(0, 20)}…` : w}"`, whoSeen.includes(w));

  // A repeat and what was not listed.
  const upload = firstPage.find((e) => e.count === 312);
  const uploadRow = page.getByTestId("activity-entry").filter({ has: page.getByTestId("activity-repeat").filter({ hasText: "312 times" }) }).first();
  const repeatSeen = await uploadRow.getByTestId("activity-repeat").textContent();
  const sameDay = day(upload.since) === day(upload.at);
  check(`${tag}: a repeat reads "312 times, since <time>"`, sameDay ? /^312 times, since \d{1,2}:\d{2}\s[AP]M$/.test(repeatSeen) : /^312 times, since Dec \d+, 2026/.test(repeatSeen), repeatSeen);
  check(`${tag}: the repeat is the customer's upload`, (await uploadRow.getByTestId("activity-what").textContent()) === "Uploaded a file to a website" && (await uploadRow.getByTestId("activity-who").textContent()) === "Customer bakery");
  const crossDay = await page.getByTestId("activity-repeat").filter({ hasText: /^2 times/ }).first().textContent();
  check(`${tag}: a run that began the day before shows its date`, /^2 times, since Dec 10, 2026/.test(crossDay), crossDay);
  const skippedRow = page.getByTestId("activity-entry").filter({ has: page.getByTestId("activity-skipped") }).first();
  check(`${tag}: changes not listed are a quiet line under their entry`, (await skippedRow.getByTestId("activity-skipped").textContent()) === "40 more changes by this login were not listed: too many in a short time." && (await skippedRow.getByTestId("activity-what").textContent()) === "Created a database");

  const deleted = page.getByTestId("activity-entry").filter({ hasText: "Deleted a website" }).first();
  check(`${tag}: a website deleted since is named by the entry's own domain, with no link`, (await deleted.getByTestId("activity-domain").textContent()) === "old.example.com" && (await deleted.getByTestId("activity-website").count()) === 0 && (await deleted.getByTestId("activity-technical").textContent()).includes(`account_id ${goneId}`), await deleted.textContent());
  const unnamed = page.getByTestId("activity-entry").filter({ hasText: "Changed a website's PHP version" }).first();
  check(`${tag}: an entry with no domain of its own, for a website deleted since, reads "a deleted website"`, (await unnamed.getByTestId("activity-website-gone").textContent()) === "a deleted website" && (await unnamed.getByTestId("activity-technical").textContent()).includes(`account_id ${goneId}`));
  const started = page.getByTestId("activity-entry").filter({ hasText: "Started creating a WordPress website" }).first();
  check(`${tag}: a create that was accepted reads "Started creating", with the website that has its domain now`, (await started.getByTestId("activity-website").textContent()) === "shop.example.com" && (await started.getByTestId("activity-website").getAttribute("href")) === `/websites/sites/${shopId}`);
  const byToken = page.getByTestId("activity-entry").filter({ hasText: "Created a static site" }).first();
  check(`${tag}: a create whose domain no website has now shows the domain as text`, (await byToken.getByTestId("activity-domain").textContent()) === "token.example.com");
  check(`${tag}: Technical details are closed until asked`, !(await deleted.getByTestId("activity-technical").isVisible()) && (await deleted.getByTestId("activity-details-toggle").getAttribute("aria-expanded")) === "false");
  const named = await page.getByTestId("activity-named").allTextContents();
  check(`${tag}: a customer login and a database are named`, named.includes("Customer login bakery") && named.includes(`Database ${"d".repeat(128)}`));
  const refused = page.locator("[data-testid=activity-entry][data-outcome=Refused]").first();
  check(`${tag}: a 403 shows "Refused", HTTP 403 under Technical details`, (await refused.getByTestId("activity-outcome").textContent()) === "Refused" && (await refused.getByTestId("activity-technical").textContent()).startsWith("HTTP 403"));
  const failed = page.locator("[data-testid=activity-entry][data-outcome=Failed]").first();
  check(`${tag}: a 503 shows "Failed", HTTP 503 under Technical details`, (await failed.getByTestId("activity-outcome").textContent()) === "Failed" && (await failed.getByTestId("activity-technical").textContent()).startsWith("HTTP 503"));
  check(`${tag}: a long website domain links and wraps`, (await page.getByTestId("activity-website").filter({ hasText: longLabel }).count()) > 0);

  // The shape of a row.
  const parts = { time: await box(first.getByTestId("activity-time")), what: await box(first.getByTestId("activity-what")), where: await box(link), who: await box(first.getByTestId("activity-who")), toggle: await box(first.getByTestId("activity-details-toggle")) };
  if (wide) {
    const tops = [parts.time, parts.what, parts.where, parts.who].map((b) => b.top);
    check(`${tag}: one row: time, what, website and who side by side`, Math.max(...tops) - Math.min(...tops) < 8 && Math.abs(parts.toggle.top - parts.time.top) < 16, tops.map(Math.round).join(","));
    const plain = page.getByTestId("activity-entry").filter({ hasText: "Created a customer login" }).first();
    const h = (await box(plain)).height;
    check(`${tag}: a plain entry is one row tall`, h < 56, `${Math.round(h)} px`);
  } else {
    check(`${tag}: on a phone, time and what on the first line`, Math.abs(parts.time.top - parts.what.top) < 8, `${Math.round(parts.time.top)} ${Math.round(parts.what.top)}`);
    check(`${tag}: what it was about and who on the second`, parts.where.top > parts.what.bottom - 2 && Math.abs(parts.where.top - parts.who.top) < 8, `${Math.round(parts.where.top)} ${Math.round(parts.who.top)}`);
    check(`${tag}: then the details button`, parts.toggle.top >= parts.who.bottom - 2);
  }
  const listHeight = (await box(page.getByTestId("activity-list"))).height;
  check(`${tag}: 50 entries take ${Math.round(listHeight)} px`, wide ? listHeight < 4200 : listHeight < 9000, `${Math.round(listHeight)} px`);
  check(`${tag}: "Show older" is offered, no end line yet`, (await page.getByTestId("activity-older").count()) === 1 && (await page.getByTestId("activity-end").count()) === 0);
  check(`${tag}: no page overflow`, await noOverflow(page));
  await inside(page, tag, "[data-testid=activity-list]", "the list");
  await shot(page, `activity-admin-${width}`);

  // Technical details opened inside a long entry: below the row.
  const longEntry = page.getByTestId("activity-entry").filter({ hasText: "Created a database" }).first();
  await longEntry.getByTestId("activity-details-toggle").click();
  const tech = longEntry.getByTestId("activity-technical");
  check(`${tag}: Technical details open below the row`, (await tech.isVisible()) && (await longEntry.getByTestId("activity-details-toggle").getAttribute("aria-expanded")) === "true" && (await box(tech)).top >= (await box(longEntry.getByTestId("activity-details-toggle"))).bottom - 1);
  check(`${tag}: they hold the status, the route and the ids`, /^HTTP 200\nPOST \/api\/v1\/websites\/sites\/\{account_id\}\/databases\nOperation create-site-database\nEntry \d+\nAt .+\nNot listed before it: 40\n/.test(await tech.textContent()), (await tech.textContent()).slice(0, 160));
  check(`${tag}: no page overflow with Technical details open`, await noOverflow(page));
  await inside(page, tag, "[data-testid=activity-list]", "the list (details open)");
  await longEntry.scrollIntoViewIfNeeded();
  await settled(page);
  await page.screenshot({ path: join(outDir, `activity-long-entry-${width}.png`) });

  // The search.
  await page.getByTestId("activity-search").fill("SHOP.example");
  const n = firstPage.filter(isShop).length;
  check(`${tag}: searching a domain filters what is loaded`, await waitCount(page, `${n} of 50 match`), await count(page));
  check(`${tag}: every entry shown is about shop.example.com`, (await page.getByTestId("activity-entry").count()) === n && (await page.getByTestId("activity-website").allTextContents()).every((t) => t === "shop.example.com"));
  await page.getByTestId("activity-search").fill("suspended");
  const suspended = firstPage.filter((e) => e.variant === "suspended").length;
  check(`${tag}: searching a variant's word finds its sentence`, await waitCount(page, `${suspended} of 50 match`), await count(page));
  await page.getByTestId("activity-search").fill("customer bakery");
  const bakery = firstPage.filter((e) => e.actor === "customer:bakery" || e.ids.username === "bakery").length;
  check(`${tag}: searching who works too`, await waitCount(page, `${bakery} of 50 match`), await count(page));
  await page.getByTestId("activity-search").fill("nothing like this");
  check(`${tag}: no match says so`, (await page.getByTestId("activity-no-match").textContent()) === "No change loaded matches the search.");
  await page.getByTestId("activity-search").fill(`${"*".repeat(5)}${"a".repeat(200)}`);
  check(`${tag}: a long hostile search answers`, await waitCount(page, "0 of 50 match"));
  await page.getByTestId("activity-search").fill("");
  await waitCount(page, "50 changes loaded");

  // Show older, twice: the cursor sent, the days added, then the end.
  await page.getByTestId("activity-older").click();
  await page.waitForFunction(() => document.querySelectorAll("[data-testid=activity-entry]").length === 100, undefined, { timeout: 10000 }).catch(() => {});
  check(`${tag}: "Show older" sent limit and the cursor of the last entry`, s.reads[s.reads.length - 1] === `GET /api/v1/activity?limit=50&cursor=${all[49].id}`, s.reads.join(", "));
  const daysAfter = await page.getByTestId("activity-day").allTextContents();
  check(`${tag}: older days get their date as heading`, daysAfter[0] === "Today" && daysAfter[1] === "Yesterday" && daysAfter.includes("Wednesday, December 9, 2026") && new Set(daysAfter).size === daysAfter.length, daysAfter.join(" | "));
  check(`${tag}: with more to come, focus stays on "Show older"`, (await page.getByTestId("activity-older").count()) === 1 && await testId(page) === "activity-older" && (await page.getByTestId("activity-end").count()) === 0);
  await page.getByTestId("activity-older").click();
  await page.waitForFunction((n) => document.querySelectorAll("[data-testid=activity-entry]").length === n, total, { timeout: 10000 }).catch(() => {});
  check(`${tag}: all ${total} loaded, the button goes`, (await page.getByTestId("activity-entry").count()) === total && (await page.getByTestId("activity-older").count()) === 0 && (await count(page)) === `${total} changes loaded`);
  check(`${tag}: focus moves to the first older entry`, await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "activity-entry" && document.activeElement.textContent.length > 0));
  const end = page.getByTestId("activity-end");
  check(`${tag}: the list ends with "The record starts here. Older changes are not kept."`, (await end.textContent()) === "The record starts here. Older changes are not kept." && (await box(end)).top > (await box(page.getByTestId("activity-list"))).bottom - 1);
  check(`${tag}: no page overflow (all loaded)`, await noOverflow(page));
  await end.scrollIntoViewIfNeeded();
  await settled(page);
  await page.screenshot({ path: join(outDir, `activity-end-${width}.png`) });

  // Only what failed: the filter sent.
  await page.getByTestId("activity-failed-only").click();
  await page.waitForFunction(() => document.querySelector("[data-testid=activity-entry]") && [...document.querySelectorAll("[data-testid=activity-entry]")].every((e) => e.dataset.outcome !== "done"), undefined, { timeout: 10000 }).catch(() => {});
  check(`${tag}: "Only what failed" asks the server for failed=true`, s.reads[s.reads.length - 1] === "GET /api/v1/activity?limit=50&failed=true", s.reads.join(", "));
  const outcomes = await page.getByTestId("activity-entry").evaluateAll((es) => es.map((e) => e.dataset.outcome));
  check(`${tag}: only refused or failed changes are shown`, outcomes.length === Math.min(50, failedOnes.length) && outcomes.every((o) => o === "Refused" || o === "Failed"), `${outcomes.length}`);
  check(`${tag}: nothing was sent that changes anything`, s.sent.length === 0, JSON.stringify(s.sent));
  check(`${tag}: no page overflow (only failed)`, await noOverflow(page));
  await shot(page, `activity-only-failed-${width}`);
  await context.close();
}

// ---- B: by keyboard only ------------------------------------------------------------

{
  const tag = "keyboard 1440";
  const s = scenario("keyboard");
  const { context, page } = await open(s, 1440, "/activity", "activity-list");
  await page.getByTestId("activity-website").first().waitFor({ timeout: 10000 });
  const toSearch = await tabTo(page, "activity-search");
  check(`${tag}: Tab reaches the search field`, toSearch > 0, `${toSearch} presses`);
  await page.keyboard.type("token");
  const tokens = firstPage.filter((e) => e.token).length;
  check(`${tag}: typing filters`, await waitCount(page, `${tokens} of 50 match`), await count(page));
  for (let i = 0; i < 20; i++) await page.keyboard.press("Backspace");
  await waitCount(page, "50 changes loaded");
  await page.keyboard.press("Tab");
  check(`${tag}: Tab moves on to "Only what failed"`, await testId(page) === "activity-failed-only");
  // The first link in the list is the newest entry's website, then its details.
  await page.keyboard.press("Tab");
  const focused = await page.evaluate(() => ({ id: document.activeElement?.getAttribute("data-testid"), text: document.activeElement?.textContent }));
  check(`${tag}: then the newest entry's website link`, focused.id === "activity-website" && focused.text === "shop.example.com", JSON.stringify(focused));
  await page.keyboard.press("Tab");
  check(`${tag}: then its Technical details button`, await testId(page) === "activity-details-toggle");
  await page.keyboard.press("Enter");
  check(`${tag}: Enter opens the details`, await page.evaluate(() => document.activeElement?.getAttribute("aria-expanded") === "true" && !document.getElementById(document.activeElement.getAttribute("aria-controls")).hidden));
  await page.keyboard.press("Space");
  check(`${tag}: Space closes them`, await page.evaluate(() => document.activeElement?.getAttribute("aria-expanded") === "false"));
  const toOlder = await tabTo(page, "activity-older", 400);
  check(`${tag}: Tab reaches "Show older"`, toOlder > 0);
  await page.waitForFunction(() => document.querySelector("[data-testid=activity-older]")?.getAttribute("aria-disabled") !== "true");
  await page.keyboard.press("Enter");
  await page.waitForFunction(() => document.querySelectorAll("[data-testid=activity-entry]").length === 100, undefined, { timeout: 10000 }).catch(() => {});
  await page.waitForFunction(() => document.querySelector("[data-testid=activity-older]")?.getAttribute("aria-disabled") !== "true");
  check(`${tag}: Enter on "Show older" loads 50 more, focus stays on it`, (await page.getByTestId("activity-entry").count()) === 100 && await testId(page) === "activity-older");
  await page.keyboard.press("Enter");
  await page.waitForFunction((n) => document.querySelectorAll("[data-testid=activity-entry]").length === n, total, { timeout: 10000 }).catch(() => {});
  check(`${tag}: the last Enter loads the rest`, (await page.getByTestId("activity-entry").count()) === total && s.reads.includes(`GET /api/v1/activity?limit=50&cursor=${all[99].id}`));
  check(`${tag}: focus lands on the first older entry, not the page's top`, await testId(page) === "activity-entry");
  await page.keyboard.press("Tab");
  check(`${tag}: from there Tab carries on in the list`, ["activity-website", "activity-website-gone", "activity-details-toggle"].includes(await testId(page)), await testId(page));
  // Space toggles "Only what failed".
  await page.getByTestId("activity-failed-only").focus();
  await page.keyboard.press("Space");
  await page.waitForFunction(() => [...document.querySelectorAll("[data-testid=activity-entry]")].every((e) => e.dataset.outcome !== "done"), undefined, { timeout: 10000 }).catch(() => {});
  check(`${tag}: Space on "Only what failed" asks for failed=true`, s.reads[s.reads.length - 1] === "GET /api/v1/activity?limit=50&failed=true");
  check(`${tag}: focus stays on the checkbox while the list arrives`, await testId(page) === "activity-failed-only");
  await context.close();
}

// ---- C: empty, and failed reads ----------------------------------------------------

for (const width of [390, 1440]) {
  const tag = `empty ${width}`;
  const s = scenario(`empty-${width}`, { activity: "empty" });
  const { context, page } = await open(s, width, "/activity", "activity-empty");
  const text = await page.getByTestId("activity-empty").textContent();
  check(`${tag}: the empty state says what will appear`, text.includes("No changes yet") && text.includes("No changes recorded yet. Changes made from now on appear here."), text);
  check(`${tag}: no "Show older" when there is nothing`, (await page.getByTestId("activity-older").count()) === 0);
  check(`${tag}: the checkpoints are still there`, (await page.locator("#trail-heading").textContent()) === "Recovery checkpoints");
  check(`${tag}: no page overflow`, await noOverflow(page));
  await shot(page, `activity-empty-${width}`);
  await context.close();
}

const failures = [
  ["403", "Only an admin of this server can see the record of changes.", "Sign in as an admin.", "HTTP 403 (customer_not_allowed)"],
  ["503", "The record of changes could not be read: the panel could not open its files.", "Try again in a minute.", "HTTP 503"],
  ["lost", "The panel could not reach its server.", "Check that Sifruno is running and this computer is online, then try again.", "network error"],
];
for (const [kind, why, next, technical] of failures) {
  for (const width of [390, 1440]) {
    const tag = `read ${kind} ${width}`;
    const s = scenario(`fail-${kind}-${width}`, { activity: kind });
    const { context, page } = await open(s, width, "/activity", "activity-problem");
    const box = page.getByTestId("activity-problem");
    const text = await box.textContent();
    check(`${tag}: it says what happened`, text.includes("The record of changes could not be loaded"), text);
    check(`${tag}: why`, text.includes(why), text);
    check(`${tag}: what next`, text.includes(`Next step: ${next}`), text);
    const tech = await box.locator("details").textContent();
    check(`${tag}: the request under Technical details`, tech.includes("GET /api/v1/activity") && tech.includes(technical), tech);
    check(`${tag}: it offers Try again`, (await box.getByRole("button", { name: "Try again" }).count()) === 1);
    check(`${tag}: the checkpoints are still there`, (await page.locator("#trail-heading").textContent()) === "Recovery checkpoints");
    await box.locator("summary").click();
    check(`${tag}: no page overflow`, await noOverflow(page));
    await inside(page, tag, "[data-testid=activity-problem]", "the problem (details open)");
    if (kind !== "lost" || width === 390) await shot(page, `activity-read-${kind}-${width}`);
    if (kind === "lost" && width === 1440) {
      s.activity = "ok";
      await box.getByRole("button", { name: "Try again" }).click();
      check(`${tag}: Try again loads the record once the server answers`, await page.getByTestId("activity-list").waitFor({ timeout: 10000 }).then(() => true, () => false));
      await shot(page, `activity-read-lost-then-retry-${width}`);
    }
    await context.close();
  }
}

// ---- D: a customer, and an admin viewing as one --------------------------------------

for (const [who, sess] of [["customer", customerSession], ["viewing as", viewingSession]]) {
  for (const width of [390, 1440]) {
    const tag = `${who} ${width}`;
    const s = scenario(`${who}-${width}`, { who: sess });
    const { context, page } = await open(s, width, "/");
    const nav = await page.evaluate(() => [...document.querySelectorAll("a[href]")].map((a) => a.getAttribute("href")));
    check(`${tag}: no link to Activity is offered`, !nav.includes("/activity"), nav.filter((h) => h.startsWith("/")).join(" "));
    await page.goto(`${base}/activity`);
    await page.locator("#page-title").waitFor({ timeout: 15000 });
    const main = page.locator("#panel-main");
    await page.waitForFunction(() => /admin/i.test(document.querySelector("#panel-main")?.textContent ?? ""), undefined, { timeout: 10000 }).catch(() => {});
    const text = await main.textContent();
    check(`${tag}: the address shows the panel's notice for an admin page`, (await page.getByTestId("activity-log").count()) === 0 && /admin/i.test(text), text.slice(0, 200));
    await page.waitForTimeout(1000);
    check(`${tag}: nothing asked /api/v1/activity`, s.reads.length === 0, s.reads.join(", "));
    check(`${tag}: no page overflow`, await noOverflow(page));
    await shot(page, `activity-${who.replace(" ", "-")}-${width}`);
    await context.close();
  }
}

await browser.close();
for (const e of errors) console.log(`ERROR ${e}`);
console.log(`\n${pass} PASS, ${fail} FAIL, ${errors.length} page errors`);
process.exit(fail || errors.length ? 1 : 0);
