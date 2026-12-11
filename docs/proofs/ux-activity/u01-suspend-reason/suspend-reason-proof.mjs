// Browser proof for unit u01-suspend-reason (batch ux-activity): an admin
// gives a reason when suspending a website (from the Websites row and from
// the website's Settings), changes it and resumes; the customer reads it on
// the website's page and in its Websites list, with and without the host's
// name, and with no reason kept.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/websites-api.ts, customers-api.ts, host-contact.ts). The
// state change is answered as internal/api/websites.go answers it: only
// state, expected_revision and reason; a reason trimmed and checked; a
// reason with active refused; without the key a suspended site keeps its
// reason. No panel server, no root broker and no dev VM. Nothing here is a
// secret: the CSRF value is 43 letters "c"; names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node suspend-reason-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) { console.error("usage: node suspend-reason-proof.mjs <origin> <out-dir> <customer-routes.json>"); process.exit(2); }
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
const longReason = "x".repeat(200);
const arabicReason = "الفاتورة رقم 1042 غير مدفوعة منذ ثلاثين يوما، يرجى الدفع لإعادة تشغيل الموقع";
const since = "2026-12-09T08:15:00Z";
const website = (letter, username, domain, change = {}) => ({
  account_id: id(letter), username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: true },
  aliases: [], redirect_count: 0, ...change,
});
const suspended = (reason) => ({ state: "suspended", revision: 7, suspension: { reason, suspended_at: since, suspended_by: "local-operator" } });
const allSites = () => Object.fromEntries([
  website("a", "bakery", "bakery.example.com"),
  website("b", "shop", "shop.example.com", suspended("Invoice 1042 is unpaid")),
  website("c", "longname", "long.example.com", suspended(longReason)),
  website("d", "arabic", "arabic.example.com", suspended(arabicReason)),
  website("e", "plain", "plain.example.com", { state: "suspended", revision: 7 }),
].map((s) => [s.account_id, s]));
const detail = (site) => ({ ...site, php_versions: ["8.2", "8.3"], php_installable: [], redirects: [] });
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
const customerList = { items: [login("alice", [id("b"), id("c"), id("d"), id("e")])], capacity: 500 };
const own = [id("b"), id("c"), id("d"), id("e")];

const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "alice", routes: customerRoutes });
const problem = (status, title, detail, error = "") => ({ type: "about:blank", title, status, detail, error });

// The server's own sentences (internal/api/websites.go, internal/suspendnote).
const websiteStale = "This website changed after the page loaded it, so nothing changed. Reload the page, check the website, then try again.";
const reasonOnResume = "A reason goes with a suspension only; resuming removes it. Send the resume without a reason. Nothing changed.";
const notKept = "The website is suspended, but the panel could not keep the reason you gave, so its customer sees no reason. Use Change the reason to try again; if that fails too, ask whoever runs this server to check the panel's state folder (suspend-notes).";
const ws = "\\t\\n\\v\\f\\r \\u0085\\u00a0\\u1680\\u2000-\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000";
const spaces = new RegExp(`^[${ws}]+|[${ws}]+$`, "g");
function cleanReason(raw) {
  const r = raw.replace(spaces, "");
  if (new RegExp("[\\n\\r\\v\\f\\u0085\\u2028\\u2029]").test(r)) return { why: "The reason has a line break. Write it on one line. Nothing changed." };
  if (/\p{Cc}/u.test(r)) return { why: "The reason has a control character, such as a tab. Remove it. Nothing changed." };
  const n = [...r].length;
  if (n > 200) return { why: `The reason is ${n} letters long; it can be at most 200. Shorten it. Nothing changed.` };
  return { reason: r };
}

function world(who, contactName, change = {}) {
  return { who, contactName, sites: allSites(), sent: [], unanswered: [], notKept: false, ...change };
}

async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const access = routeOf(method, path) ? table[routeOf(method, path)] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const limited = w.who.role === "customer" || Boolean(w.who.view_as);
    // A customer's answers: its own websites only, without who suspended them.
    const visible = (site) => !limited || own.includes(site.account_id);
    const shown = (site) => limited && site.suspension ? { ...site, suspension: { reason: site.suspension.reason, suspended_at: site.suspension.suspended_at } } : site;
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (method !== "GET") w.sent.push({ method, path, body: request.postData() ?? "", csrf: request.headers()["x-csrf-token"] === csrf });
    if (limited && access === "adminOnly") return json(403, problem(403, "Forbidden", "Your login cannot use this part of the panel.", "customer_not_allowed"), "application/problem+json");
    if (path === "/api/v1/platform") return json(200, platformReport);
    if (path === "/api/v1/server") return json(200, serverReport);
    if (path === "/api/v1/services") return json(200, servicesReport);
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, { name: w.contactName, email: "support@example.com", phone: "", url: "", revision: 1 });
    if (path === "/api/v1/session/customers" && method === "GET") return json(200, customerList);
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: Object.values(w.sites).filter(visible).map(shown) });
    if (path === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [] });
    const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})(\/.*)?$/.exec(path);
    const site = m ? w.sites[m[1]] : undefined;
    if (site && !visible(site)) return json(404, problem(404, "Not Found", "That website was not found."), "application/problem+json");
    if (site && method === "GET") {
      const rest = m[2] ?? "";
      if (rest === "") return json(200, detail(shown(site)));
      if (rest === "/usage") return json(200, site.usage);
      if (rest === "/backups") return json(200, { configured: false, ready: true, domain: site.domain, revision: site.revision, nightly_at: "02:30", timezone: "UTC", running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "" });
      if (rest === "/cron") return json(200, { jobs: [], max_jobs: 50, server_time: now.toISOString(), revision: site.revision, state: site.state });
    }
    if (site && method === "POST" && m[2] === "/state") {
      const body = JSON.parse(request.postData() ?? "{}");
      const extra = Object.keys(body).filter((k) => !["state", "expected_revision", "reason"].includes(k));
      if (extra.length) return json(422, problem(422, "Unprocessable Entity", "The request has a field this form does not use. Send only state, expected_revision and reason."), "application/problem+json");
      if (!["active", "suspended"].includes(body.state)) return json(422, problem(422, "Unprocessable Entity", "state must be active or suspended."), "application/problem+json");
      if ("reason" in body && typeof body.reason !== "string") return json(422, problem(422, "Unprocessable Entity", "reason must be text."), "application/problem+json");
      let given;
      if ("reason" in body) {
        if (body.state === "active") return json(422, problem(422, "Unprocessable Entity", reasonOnResume), "application/problem+json");
        const c = cleanReason(body.reason);
        if (c.why) return json(422, problem(422, "Unprocessable Entity", c.why), "application/problem+json");
        given = c.reason;
      }
      if (body.expected_revision !== site.revision) return json(409, problem(409, "Conflict", websiteStale), "application/problem+json");
      const was = site.state === "suspended" ? site.suspension : undefined;
      site.state = body.state; site.revision += 1;
      let warning;
      if (body.state === "active") delete site.suspension;
      else if (w.notKept && given !== undefined) { warning = notKept; if (!was) delete site.suspension; }
      else site.suspension = { reason: given ?? was?.reason ?? "", suspended_at: was?.suspended_at ?? now.toISOString(), suspended_by: "local-operator" };
      const { usage, ...rest } = site;
      return json(200, { ...detail(rest), ...(warning ? { suspension_warning: warning } : {}) });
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
  return out.slice(0, 4);
}, selector);
const inside = async (page, tag, selector, label) => {
  const out = await outside(page, selector);
  check(`${tag}: nothing sticks out of ${label} sideways`, Array.isArray(out) && out.length === 0, out === undefined ? "not found" : out.join("; "));
};
const shot = async (page, name) => { await page.evaluate(() => { document.activeElement?.blur?.(); window.scrollTo(0, 0); }); await settled(page); await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true }); };
const dialogSel = "[data-testid=suspend-website-dialog]";
const dialogShot = async (page, name) => {
  const size = page.viewportSize();
  const tall = await page.locator(dialogSel).evaluate((el) => el.scrollHeight + 80);
  await page.setViewportSize({ width: size.width, height: Math.max(size.height, tall) });
  await settled(page);
  await page.screenshot({ path: join(outDir, `${name}.png`) });
  await page.setViewportSize(size);
};
const text = (locator) => locator.first().evaluate((el) => (el.textContent ?? "").replace(/\s+/g, " ").trim());
const row = (page, domain) => page.locator(`[data-testid="website-row"][data-domain="${domain}"]`);
const lastPost = (w) => { const p = w.sent.filter((s) => s.method === "POST").at(-1); return p ? { path: p.path, body: JSON.parse(p.body), csrf: p.csrf } : undefined; };
const posts = (w) => w.sent.filter((s) => s.method === "POST").length;
const focused = (page) => page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? "");
const waitFocus = (page, testId) => page.waitForFunction((t) => document.activeElement?.getAttribute("data-testid") === t, testId, { timeout: 5000 }).then(() => true, () => false);
async function tabTo(page, testId, limit = 80) {
  for (let i = 1; i <= limit; i++) {
    await page.keyboard.press("Tab");
    if (await page.evaluate((t) => document.activeElement?.getAttribute("data-testid") === t, testId)) return i;
  }
  return 0;
}
const statePath = (letter) => `/api/v1/websites/sites/${id(letter)}/state`;
const isBdiAuto = (locator) => locator.first().evaluate((el) => el.tagName === "BDI" && el.getAttribute("dir") === "auto");

// ---- Admin: the list, the row's Suspend… with a reason ------------------------

for (const width of [1440, 390]) {
  const tag = `admin ${width}`;
  const w = world(adminSession, "HostLelo");
  const { context, page } = await open(w, width, "/websites", "websites-table");
  await row(page, "shop.example.com").getByTestId("website-suspension-reason").waitFor();
  check(`${tag}: the list shows the reason under the suspended status`, (await text(row(page, "shop.example.com").getByTestId("website-suspension-reason"))) === "Reason: “Invoice 1042 is unpaid”");
  check(`${tag}: the reason is isolated with dir=auto`, await isBdiAuto(row(page, "arabic.example.com").getByTestId("website-suspension-reason-text")));
  check(`${tag}: a suspended website with no reason kept shows none`, (await row(page, "plain.example.com").getByTestId("website-suspension-reason").count()) === 0);
  check(`${tag}: a live website shows none`, (await row(page, "bakery.example.com").getByTestId("website-suspension-reason").count()) === 0);
  check(`${tag}: no horizontal overflow on Websites (200-letter and Arabic reasons listed)`, await noOverflow(page));
  await inside(page, tag, `[data-testid="website-row"][data-domain="long.example.com"]`, "the row with a 200-letter reason");
  const table = await page.getByTestId("websites-table").evaluate((t) => ({ w: t.scrollWidth, c: t.parentElement.clientWidth }));
  check(`${tag}: the table is no wider than its panel`, table.w <= table.c + 1, JSON.stringify(table));
  await shot(page, `admin-list-${width}`);

  // Suspend… from the row, with a reason.
  await row(page, "bakery.example.com").getByTestId("website-actions").click();
  await page.getByRole("menu").getByTestId("row-suspend").click();
  const dialog = page.locator(dialogSel);
  await dialog.waitFor();
  await settled(page);
  check(`${tag}: the field is labelled for who reads it`, (await text(dialog.locator("label"))) === "Reason, shown to the customer");
  const hint = await text(dialog.locator("[data-slot=field-description]"));
  check(`${tag}: the hint gives an example and says visitors do not see it`, hint.includes("Invoice 1042 is unpaid") && hint.includes("visitors of the website do not"), hint);
  check(`${tag}: the count is in letters`, (await text(page.getByTestId("suspend-reason-count"))) === "0 of 200 letters");
  check(`${tag}: the reason field has focus when the dialog opens`, await waitFocus(page, "suspend-reason"));
  check(`${tag}: no word "note" in the dialog`, !/\bnote\b/i.test(await text(dialog)));
  await page.getByTestId("suspend-reason").fill("x".repeat(200));
  check(`${tag}: 200 letters: the count says so and no problem`, (await text(page.getByTestId("suspend-reason-count"))) === "200 of 200 letters" && (await page.getByTestId("suspend-reason-error").count()) === 0);
  await page.getByTestId("suspend-reason").fill("x".repeat(201));
  await page.getByTestId("suspend-reason-error").waitFor();
  check(`${tag}: 201 letters: the field says so before anything is sent`, (await text(page.getByTestId("suspend-reason-error"))) === "The reason is 201 letters long; it can be at most 200. Shorten it. Nothing changed.");
  check(`${tag}: 201 letters: the count says how many too many`, (await text(page.getByTestId("suspend-reason-count"))) === "201 of 200 letters: 1 too many");
  check(`${tag}: the field is marked invalid`, (await page.getByTestId("suspend-reason").getAttribute("aria-invalid")) === "true");
  const before = posts(w);
  check(`${tag}: 201 letters: Suspend website is marked unavailable`, (await page.getByTestId("confirm-suspend").getAttribute("aria-disabled")) === "true");
  await page.getByTestId("suspend-reason").press("Enter");
  await settled(page);
  check(`${tag}: Enter with 201 letters sends nothing and keeps the dialog`, posts(w) === before && await dialog.isVisible());
  await inside(page, tag, dialogSel, "the dialog with a 201-letter reason");
  await dialogShot(page, `admin-dialog-over-limit-${width}`);
  await page.getByTestId("suspend-reason").fill("  Invoice 1042 is unpaid ");
  await dialogShot(page, `admin-dialog-reason-${width}`);
  await inside(page, tag, dialogSel, "the dialog");
  await page.getByTestId("confirm-suspend").click();
  await row(page, "bakery.example.com").getByTestId("website-suspension-reason").waitFor();
  const sent = lastPost(w);
  check(`${tag}: the row's suspend sends state, expected_revision and the trimmed reason`, sent?.path === statePath("a") && JSON.stringify(sent.body) === JSON.stringify({ state: "suspended", reason: "Invoice 1042 is unpaid", expected_revision: 3 }) && sent.csrf, JSON.stringify(sent));
  await page.getByTestId("row-action-outcome").waitFor();
  check(`${tag}: the outcome says the customer sees the reason`, (await text(page.getByTestId("row-action-outcome"))) === "bakery.example.com is suspended. Visitors see an error page; its customer sees your reason.");
  check(`${tag}: the row now shows the reason`, (await text(row(page, "bakery.example.com").getByTestId("website-suspension-reason"))) === "Reason: “Invoice 1042 is unpaid”");
  await shot(page, `admin-list-after-suspend-${width}`);
  // Resume from the row: no reason key, and the reason leaves the row.
  await row(page, "bakery.example.com").getByTestId("website-actions").click();
  await page.getByRole("menu").getByTestId("row-resume").click();
  await page.waitForFunction(() => document.querySelector('[data-testid="website-row"][data-domain="bakery.example.com"] [data-testid="website-status"]')?.getAttribute("data-state") === "active");
  check(`${tag}: Resume sends no reason`, JSON.stringify(lastPost(w).body) === JSON.stringify({ state: "active", expected_revision: 4 }), JSON.stringify(lastPost(w)?.body));
  check(`${tag}: the resumed row shows no reason`, (await row(page, "bakery.example.com").getByTestId("website-suspension-reason").count()) === 0);
  // Suspend again without a reason: no reason key, as before reasons existed.
  await row(page, "bakery.example.com").getByTestId("website-actions").click();
  await page.getByRole("menu").getByTestId("row-suspend").click();
  await dialog.waitFor();
  check(`${tag}: the dialog opens empty again`, (await page.getByTestId("suspend-reason").inputValue()) === "");
  await page.getByTestId("confirm-suspend").click();
  await page.waitForFunction(() => document.querySelector('[data-testid="website-row"][data-domain="bakery.example.com"] [data-testid="website-status"]')?.getAttribute("data-state") === "suspended");
  check(`${tag}: a suspend with an empty field sends no reason key`, JSON.stringify(lastPost(w).body) === JSON.stringify({ state: "suspended", expected_revision: 5 }), JSON.stringify(lastPost(w)?.body));
  check(`${tag}: the outcome keeps today's words without a reason`, (await text(page.getByTestId("row-action-outcome"))) === "bakery.example.com is suspended. Visitors see an error page.");
  check(`${tag}: no request went unanswered`, w.unanswered.length === 0, w.unanswered.join(", "));
  await context.close();
}

// ---- Admin: Settings, suspend with a reason, change it, remove it, resume -----

for (const width of [1440, 390]) {
  const tag = `admin settings ${width}`;
  const w = world(adminSession, "HostLelo");
  const { context, page } = await open(w, width, `/websites/sites/${id("b")}/settings`, "site-action-state");
  await page.getByTestId("suspended-state").waitFor();
  const state = await text(page.getByTestId("suspended-state"));
  check(`${tag}: the row says since when`, state.startsWith("Suspended since 9 Dec 2026"), state);
  check(`${tag}: the row shows the reason`, (await text(page.getByTestId("settings-suspension-reason"))) === "Reason: “Invoice 1042 is unpaid”");
  check(`${tag}: the row says who suspended it`, (await text(page.getByTestId("suspended-by"))) === "By an admin", await text(page.getByTestId("suspended-by")));
  check(`${tag}: the journal's name for the admin is not shown`, !(await text(page.getByTestId("site-settings"))).includes("local-operator"));
  check(`${tag}: no horizontal overflow on Settings`, await noOverflow(page));
  await shot(page, `admin-settings-suspended-${width}`);

  await page.getByTestId("change-reason").click();
  const dialog = page.locator(dialogSel);
  await dialog.waitFor();
  await settled(page);
  check(`${tag}: Change the reason opens with the current reason`, (await page.getByTestId("suspend-reason").inputValue()) === "Invoice 1042 is unpaid");
  check(`${tag}: the dialog is the change form`, (await dialog.getAttribute("data-mode")) === "change" && (await text(page.getByTestId("confirm-suspend"))) === "Save the reason");
  check(`${tag}: its hint says an empty field removes the reason`, (await text(dialog.locator("[data-slot=field-description]"))).includes("Leave it empty to remove the reason"));
  await inside(page, tag, dialogSel, "the change dialog");
  await dialogShot(page, `admin-change-reason-dialog-${width}`);
  await page.getByTestId("suspend-reason").fill("Abuse report 77: spam sent from the website");
  await page.getByTestId("confirm-suspend").click();
  await page.waitForFunction(() => document.querySelector("[data-testid=settings-suspension-reason]")?.textContent?.includes("Abuse report 77"));
  check(`${tag}: saving sends a suspend of the suspended website with the new reason`, JSON.stringify(lastPost(w).body) === JSON.stringify({ state: "suspended", reason: "Abuse report 77: spam sent from the website", expected_revision: 7 }), JSON.stringify(lastPost(w)?.body));
  await page.getByTestId("site-action-outcome").waitFor();
  check(`${tag}: the outcome says the reason was saved`, (await text(page.getByTestId("site-action-outcome"))) === "The reason was saved. shop.example.com stays suspended, and its customer sees the new reason.");
  check(`${tag}: since when stays`, (await text(page.getByTestId("suspended-state"))).startsWith("Suspended since 9 Dec 2026"));

  await page.getByTestId("change-reason").click();
  await dialog.waitFor();
  await page.getByTestId("suspend-reason").fill("   ");
  await page.getByTestId("confirm-suspend").click();
  await page.getByTestId("settings-no-reason").waitFor();
  check(`${tag}: an emptied field sends reason "" (removes it)`, JSON.stringify(lastPost(w).body) === JSON.stringify({ state: "suspended", reason: "", expected_revision: 8 }), JSON.stringify(lastPost(w)?.body));
  check(`${tag}: the row says no reason was given`, (await text(page.getByTestId("settings-no-reason"))) === "No reason given. The customer sees only that the website is suspended.");
  check(`${tag}: the outcome says the reason was removed`, (await text(page.getByTestId("site-action-outcome"))) === "The reason was removed. shop.example.com stays suspended.");

  await page.getByTestId("change-state").click();
  await page.waitForFunction(() => document.querySelector("[data-testid=change-state]")?.textContent?.includes("Suspend website"));
  check(`${tag}: Resume sends no reason`, JSON.stringify(lastPost(w).body) === JSON.stringify({ state: "active", expected_revision: 9 }), JSON.stringify(lastPost(w)?.body));
  check(`${tag}: no Change the reason on a live website`, (await page.getByTestId("change-reason").count()) === 0);

  // Suspend from Settings with a reason.
  await page.getByTestId("change-state").click();
  await dialog.waitFor();
  await page.getByTestId("suspend-reason").fill(arabicReason);
  await page.getByTestId("confirm-suspend").click();
  await page.getByTestId("settings-suspension-reason").waitFor();
  check(`${tag}: Suspend website on Settings sends the reason`, JSON.stringify(lastPost(w).body) === JSON.stringify({ state: "suspended", reason: arabicReason, expected_revision: 10 }), JSON.stringify(lastPost(w)?.body));
  check(`${tag}: a new suspension starts its own since`, (await text(page.getByTestId("suspended-state"))).startsWith("Suspended since 11 Dec 2026"), await text(page.getByTestId("suspended-state")));
  check(`${tag}: no horizontal overflow with an Arabic reason`, await noOverflow(page));
  await shot(page, `admin-settings-arabic-${width}`);
  check(`${tag}: no request went unanswered`, w.unanswered.length === 0, w.unanswered.join(", "));
  await context.close();
}

// ---- Admin: the reason could not be kept ---------------------------------------

{
  const tag = "admin warning 1440";
  const w = world(adminSession, "HostLelo", { notKept: true });
  const { context, page } = await open(w, 1440, `/websites/sites/${id("a")}/settings`, "site-action-state");
  await page.getByTestId("change-state").click();
  await page.locator(dialogSel).waitFor();
  await page.getByTestId("suspend-reason").fill("Invoice 1042 is unpaid");
  await page.getByTestId("confirm-suspend").click();
  await page.getByTestId("site-action-warning").waitFor();
  const warning = await text(page.getByTestId("site-action-warning"));
  check(`${tag}: a reason that was not kept shows a warning that says the website is suspended`, warning.startsWith("Suspended, but the reason was not kept") && warning.includes("The website is suspended, but the panel could not keep the reason you gave"), warning);
  check(`${tag}: no done mark beside the warning`, (await page.getByTestId("site-action-outcome").count()) === 0);
  check(`${tag}: the row says the website is suspended`, (await page.getByTestId("website-status").first().getAttribute("data-state")) === "suspended");
  await shot(page, "admin-reason-not-kept-1440");
  await context.close();
}

// ---- Admin: the whole suspend with a reason by keyboard only -------------------

for (const width of [1440, 390]) {
  const tag = `keyboard ${width}`;
  const w = world(adminSession, "HostLelo");
  const { context, page } = await open(w, width, `/websites/sites/${id("a")}/settings`, "change-state");
  await page.getByTestId("change-state").waitFor();
  const steps = await tabTo(page, "change-state");
  check(`${tag}: Tab reaches Suspend website`, steps > 0, String(steps));
  await page.keyboard.press("Enter");
  await page.locator(dialogSel).waitFor();
  check(`${tag}: Enter opens the dialog with focus in the reason`, await waitFocus(page, "suspend-reason"), await focused(page));
  await page.keyboard.type("Invoice 1042 is unpaid");
  await page.keyboard.press("Enter");
  await page.getByTestId("settings-suspension-reason").waitFor();
  check(`${tag}: Enter in the field suspends with the reason`, JSON.stringify(lastPost(w)?.body) === JSON.stringify({ state: "suspended", reason: "Invoice 1042 is unpaid", expected_revision: 3 }), JSON.stringify(lastPost(w)?.body));
  // Change the reason by keyboard: Tab to it, Enter, type, Tab to Save, Enter.
  await page.locator(dialogSel).waitFor({ state: "hidden" });
  await settled(page);
  const back = await page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? document.activeElement?.tagName);
  check(`${tag}: focus is back on the page after the dialog`, back !== "suspend-reason" && back !== "BODY", back);
  console.log(`NOTE  ${tag}: focus after the dialog closed: ${back}`);
  const toChange = await tabTo(page, "change-reason");
  check(`${tag}: Tab reaches Change the reason`, toChange > 0);
  await page.keyboard.press("Enter");
  check(`${tag}: the change dialog opens with focus in the reason`, await waitFocus(page, "suspend-reason"));
  await page.keyboard.press("ControlOrMeta+a");
  await page.keyboard.type("Paid; resuming tomorrow");
  check(`${tag}: Tab moves to Keep the reason then Save the reason`, (await tabTo(page, "confirm-suspend", 4)) > 0);
  await page.keyboard.press("Enter");
  await page.waitForFunction(() => document.querySelector("[data-testid=settings-suspension-reason]")?.textContent?.includes("Paid; resuming tomorrow"));
  check(`${tag}: Save the reason by keyboard sends the new reason`, JSON.stringify(lastPost(w)?.body) === JSON.stringify({ state: "suspended", reason: "Paid; resuming tomorrow", expected_revision: 4 }), JSON.stringify(lastPost(w)?.body));
  // Escape closes the dialog without sending.
  await tabTo(page, "change-reason");
  await page.keyboard.press("Enter");
  await waitFocus(page, "suspend-reason");
  const count = posts(w);
  await page.keyboard.press("Escape");
  await page.locator(dialogSel).waitFor({ state: "hidden" });
  check(`${tag}: Escape closes the dialog and sends nothing`, posts(w) === count);
  await context.close();
}

// ---- Customer: the website's page and the list ----------------------------------

const customerCases = [
  { name: "named host", contactName: "HostLelo", host: "HostLelo (your host)" },
  { name: "no host name", contactName: "", host: "your host" },
];
for (const width of [390, 1440]) {
  for (const c of customerCases) {
    for (const who of [{ label: "customer", session: customerSession }, { label: "viewing as customer", session: viewAsSession }]) {
      if (who.label !== "customer" && c.contactName === "") continue;
      const tag = `${who.label} ${width} ${c.name}`;
      const w = world(who.session, c.contactName);
      const { context, page } = await open(w, width, `/websites/sites/${id("b")}`, "website-overview");
      await page.locator('[data-testid="health-line"][data-check="serving"]').waitFor();
      const line = page.locator('[data-testid="health-line"][data-check="serving"]');
      // The host's name arrives with its own read; wait for it before reading the words.
      if (c.contactName) await page.waitForFunction(() => document.querySelector('[data-check="serving"] [data-testid="health-detail"]')?.textContent?.includes("HostLelo"), undefined, { timeout: 5000 }).catch(() => {});
      check(`${tag}: says who suspended it`, (await text(line.getByTestId("health-detail"))) === `Suspended by ${c.host}: visitors get an error page instead of the website.`, await text(line.getByTestId("health-detail")));
      check(`${tag}: the reason in the admin's words, quoted`, (await text(line.getByTestId("health-reason"))) === "Reason: “Invoice 1042 is unpaid”");
      check(`${tag}: what to do, with the host's name`, (await text(line.getByTestId("health-host"))) === `Only ${c.host} can resume it. Contact ${c.host}.`, await text(line.getByTestId("health-host")));
      check(`${tag}: no link to Settings on the line`, (await line.getByTestId("health-fix").count()) === 0);
      check(`${tag}: nobody's account name is shown`, !(await text(page.getByTestId("website-page"))).includes("local-operator"));
      check(`${tag}: no horizontal overflow`, await noOverflow(page));
      await shot(page, `${who.label.replace(/ /g, "-")}-overview-${c.contactName ? "named" : "unnamed"}-${width}`);
      if (who.label === "viewing as customer") {
        await page.goto(`${origin}/websites/sites/${id("b")}/settings`);
        await page.getByTestId("site-settings").waitFor();
        check(`${tag}: Settings has no Change the reason or Suspend`, (await page.getByTestId("change-reason").count()) === 0 && (await page.getByTestId("change-state").count()) === 0);
      }
      await context.close();
    }
  }
  // The list, and the 200-letter, Arabic and no-reason websites.
  {
    const tag = `customer ${width}`;
    const w = world(customerSession, "HostLelo");
    const { context, page } = await open(w, width, "/websites", "websites-table");
    await row(page, "shop.example.com").getByTestId("website-suspension-reason").waitFor();
    check(`${tag}: the customer's list shows the reason`, (await text(row(page, "shop.example.com").getByTestId("website-suspension-reason"))) === "Reason: “Invoice 1042 is unpaid”");
    check(`${tag}: the list shows only its own websites`, (await page.getByTestId("website-row").count()) === 4);
    check(`${tag}: no horizontal overflow in the list with long reasons`, await noOverflow(page));
    await inside(page, tag, `[data-testid="website-row"][data-domain="long.example.com"]`, "the row with a 200-letter reason");
    await inside(page, tag, `[data-testid="website-row"][data-domain="arabic.example.com"]`, "the row with an Arabic reason");
    await shot(page, `customer-list-${width}`);
    await context.close();
    for (const [letter, label] of [["c", "200 letters without spaces"], ["d", "Arabic"]]) {
      const w2 = world(customerSession, "HostLelo");
      const { context: c2, page: p2 } = await open(w2, width, `/websites/sites/${id(letter)}`, "website-overview");
      const reason = p2.locator('[data-check="serving"] [data-testid="health-reason"]');
      await reason.waitFor();
      check(`${tag} ${label}: the reason is shown whole`, (await text(reason)) === `Reason: “${letter === "c" ? longReason : arabicReason}”`);
      check(`${tag} ${label}: it reads in its own direction (bdi dir=auto)`, await isBdiAuto(p2.locator('[data-testid="health-reason-text"]')));
      check(`${tag} ${label}: no horizontal overflow`, await noOverflow(p2));
      await inside(p2, `${tag} ${label}`, "[data-testid=site-health]", "the attention panel");
      await shot(p2, `customer-overview-${letter === "c" ? "long" : "arabic"}-${width}`);
      await c2.close();
    }
    // Home: each suspended website's item carries its reason, between what happened and who can act.
    for (const who of [{ label: "customer", session: customerSession }, { label: "viewing as customer", session: viewAsSession }]) {
      const htag = `${who.label} ${width} Home`;
      const wh = world(who.session, "HostLelo");
      const { context: ch, page: ph } = await open(wh, width, "/", "customer-home");
      const item = (letter) => ph.getByTestId(`customer-attention-suspended-${id(letter)}`);
      await item("b").waitFor();
      await ph.waitForFunction(() => document.querySelector('[data-testid="customer-attention"]')?.textContent?.includes("HostLelo"), undefined, { timeout: 5000 }).catch(() => {});
      const lines = await item("b").locator("div > *").allTextContents();
      check(`${htag}: what happened, the reason, then who can act, in that order`, JSON.stringify(lines) === JSON.stringify(["Warning: shop.example.com is suspended", "Visitors see an error page instead of the website.", "Reason: “Invoice 1042 is unpaid”", "Only HostLelo (your host) can resume this website."]), JSON.stringify(lines));
      check(`${htag}: the 200-letter reason is whole`, (await text(item("c").getByTestId("customer-attention-reason"))) === `Reason: “${longReason}”`);
      check(`${htag}: the Arabic reason is whole and reads in its own direction`, (await text(item("d").getByTestId("customer-attention-reason"))) === `Reason: “${arabicReason}”` && await isBdiAuto(item("d").getByTestId("customer-attention-reason-text")));
      check(`${htag}: a website suspended without a reason has no reason line`, (await item("e").count()) === 1 && (await item("e").getByTestId("customer-attention-reason").count()) === 0);
      check(`${htag}: nobody's account name is shown`, !(await text(ph.getByTestId("customer-home"))).includes("local-operator"));
      check(`${htag}: no horizontal overflow`, await noOverflow(ph));
      await inside(ph, htag, "[data-testid=customer-attention]", "Needs attention");
      await shot(ph, `${who.label.replace(/ /g, "-")}-home-${width}`);
      await ch.close();
    }
    const w3 = world(customerSession, "HostLelo");
    const { context: c3, page: p3 } = await open(w3, width, `/websites/sites/${id("e")}`, "website-overview");
    const line = p3.locator('[data-testid="health-line"][data-check="serving"]');
    await line.waitFor();
    await p3.waitForFunction(() => document.querySelector('[data-check="serving"] [data-testid="health-detail"]')?.textContent?.includes("HostLelo"), undefined, { timeout: 5000 }).catch(() => {});
    check(`${tag} no reason kept: today's words`, (await text(line.getByTestId("health-detail"))) === "Suspended by HostLelo (your host): visitors get an error page instead of the website. Only HostLelo (your host) can resume it.", await text(line.getByTestId("health-detail")));
    check(`${tag} no reason kept: no reason line`, (await line.getByTestId("health-reason").count()) === 0);
    await shot(p3, `customer-overview-no-reason-${width}`);
    await c3.close();
  }
}

await browser.close();
for (const e of errors) console.log(`ERROR ${e}`);
console.log(`TOTAL ${pass} PASS, ${fail} FAIL, ${errors.length} page errors`);
process.exit(fail || errors.length ? 1 : 0);
