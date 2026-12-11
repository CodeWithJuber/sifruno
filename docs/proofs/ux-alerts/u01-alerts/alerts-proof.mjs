// Browser proof for unit u01-alerts (batch ux-alerts): Settings, Alerts.
// What needs attention now, each with a link to the screen that fixes it;
// nothing needing attention; the webhook address saved by keyboard only and
// never shown again; Replace and Remove; on/off; a test alert delivered and
// one not delivered; a refused address (by the panel and by the server); a
// stale save; the read failing; an admin viewing as a customer sees no
// section and sends nothing. 390 px (a touch phone) and 1440 px.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes web/src/lib/alerts-api.ts
// (parseAlerts) accepts, which are the shapes internal/api/alerts.go
// answers. No panel server, no root broker and no dev VM are involved. The
// webhook address is synthetic (hooks.example.test, token SYNTHETIC...);
// the session's CSRF value is 43 letters "c" and is printed as [redacted].
//
//   node alerts-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node alerts-proof.mjs <origin> <out-dir> <customer-routes.json>");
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
// A website id is 32 lowercase hex characters (it has letters, so the
// router does not read it as a number).
const id = (letter) => letter.repeat(32);
const shopId = id("a");
const blogId = id("b");
const hook = "https://hooks.example.test/services/SYNTHETIC-PROOF-TOKEN";
const hook2 = "https://chat.example.test/hooks/SYNTHETIC-SECOND-TOKEN";
const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const viewingSession = session({ username: "admin", role: "admin", view_as: "alice", routes: customerRoutes });
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };
const problem = (status, detail, extra = {}) => ({ $schema: "http://127.0.0.1:8080/ErrorModel.json", title: "Error", status, detail, ...extra });
const budget = { month: "2026-12", cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 0, remaining_usd_micros: 10000000, approval_required: true, over_cap: false, reconciliation_required: false };
const website = (accountId, domain) => ({
  account_id: accountId, username: "shopuser", domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2026-12-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 }, aliases: [], redirect_count: 0,
  usage: { disk_used_bytes: 1200000000, disk_limit_bytes: 5368709120, traffic_month: "2026-12", traffic_bytes: 3400000000, traffic_complete: false },
});
const shop = website(shopId, "shop.example.com");

const findings = [
  { key: `backup:${blogId}`, kind: "backup", title: "The last backup of blog.example.com failed", detail: "The backup that ended at 02:41 on 11 December 2026 (UTC) failed: The backup storage could not be reached. Open the website's Backups tab to see why, then back it up again.", since: "2026-12-11T02:45:00Z", website: blogId },
  { key: `certificate:${shopId}`, kind: "certificate", title: "The certificate of shop.example.com expires in 9 days", detail: "It ends on 20 December 2026 (UTC). The panel renews certificates 30 days before they end, so this one is not renewing. Open the website's Domains and SSL tab and check that its domains still point at this server.", since: "2026-12-10T09:00:00Z", website: shopId },
  { key: "disk:disk-1", kind: "disk", title: "Volume 1 is 91% full", detail: "9.0 GB of 100.0 GB is free. When it is full, websites cannot save uploads, email cannot be received, and backups fail. Delete files or old backups you no longer need, or add space to the server.", since: "2026-12-11T11:20:00Z" },
];

const base0 = { enabled: false, webhook: "", findings, checked_at: "2026-12-11T12:05:00Z", last_delivery: null, revision: 0 };

// A scenario is the server's state and how it answers. sent collects every
// change the page sent. The server keeps the address; answers carry only
// whether one is set and its host, as internal/api/alerts.go does.
function scenario(name, change = {}) {
  return { name, who: adminSession, alerts: { ...base0 }, save: "ok", read: "ok", test: "delivered", reads: 0, sent: [], ...change };
}
const hostOf = (address) => address ? new URL(address).hostname : "";
const answerOf = (a) => ({ $schema: "http://127.0.0.1:8080/Alerts.json", enabled: a.enabled, webhook_set: a.webhook !== "", webhook_host: hostOf(a.webhook), findings: a.findings, checked_at: a.checked_at, last_delivery: a.last_delivery, revision: a.revision });

// What AlertsBody takes (alerts.go, with prepareStrictJSON's key list):
// enabled (bool), expected_revision (whole number), webhook (text, optional).
function validSave(body) {
  const keys = Object.keys(body);
  return keys.every((k) => ["enabled", "webhook", "expected_revision"].includes(k)) && typeof body.enabled === "boolean" && Number.isSafeInteger(body.expected_revision) && (body.webhook === undefined || typeof body.webhook === "string");
}

function answer(s) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (method !== "GET" && method !== "HEAD") s.sent.push({ method, path: url.pathname, raw: request.postData() ?? "", body: request.postData() ? JSON.parse(request.postData()) : undefined, csrf: request.headers()["x-csrf-token"] === csrf ? "[redacted]" : request.headers()["x-csrf-token"] ?? "" });
    if (url.pathname.startsWith("/api/v1/alerts")) s.reads += method === "GET" ? 1 : 0;
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, s.who);
    const limited = s.who.role === "customer" || Boolean(s.who.view_as);
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/alerts" && method === "GET") {
      if (s.read === "fail") return json(503, problem(503, "The alert settings could not be read: the file that keeps them is damaged, so no checks run and no alerts are sent. Nothing was changed. Move the file named under Technical details out of the way, then set alerts up again.", { errors: [{ message: "/var/lib/sifruno/alerts/alerts.json: alerts: the saved record could not be read: not the panel's JSON" }] }), "application/problem+json");
      return json(200, answerOf(s.alerts));
    }
    if (url.pathname === "/api/v1/alerts" && method === "POST") {
      const body = JSON.parse(request.postData() ?? "{}");
      if (!validSave(body)) return json(422, problem(422, "The request has a field this form does not use. Send only enabled, webhook and expected_revision."), "application/problem+json");
      if (s.save === "stale") {
        s.alerts = { ...s.alerts, enabled: true, webhook: hook2, revision: s.alerts.revision + 1 };
        return json(409, problem(409, "Someone saved the alert settings after this page loaded them, so nothing was changed. Reload to see what is saved now, then make your change again."), "application/problem+json");
      }
      if (s.save === "refuse-webhook") {
        return json(422, problem(422, "The webhook address was not saved: the address must be a whole https:// address, such as https://hooks.example.com/services/…, without a user name or password, spaces or line breaks, and at most 2048 characters. Nothing was saved. Copy the address again from the tool that gave it, then save again.", { errors: [{ message: "alerts: the address failed the shape check", location: "body.webhook" }] }), "application/problem+json");
      }
      if (body.expected_revision !== s.alerts.revision) return json(409, problem(409, "stale"), "application/problem+json");
      s.alerts = { ...s.alerts, enabled: body.enabled, revision: s.alerts.revision + 1, ...(body.webhook !== undefined ? { webhook: body.webhook } : {}) };
      return json(200, answerOf(s.alerts));
    }
    if (url.pathname === "/api/v1/alerts/test" && method === "POST") {
      if (request.postData() !== "{}") return json(422, problem(422, "The request has a field this form does not use."), "application/problem+json");
      if (!s.alerts.webhook) return json(422, problem(422, "There is no address to send alerts to, so no test was sent. Enter a webhook address under Send alerts to, save it, then send a test."), "application/problem+json");
      s.alerts = { ...s.alerts, last_delivery: s.test === "delivered"
        ? { at: now.toISOString(), test: true, delivered: true, status: 200, reason: "Delivered: the receiver answered HTTP 200." }
        : { at: now.toISOString(), test: true, delivered: false, status: 404, reason: "Not delivered: the receiver refused it (HTTP 404). The webhook may have been removed or its address copied wrong; make a new one and save its address." } };
      return json(200, answerOf(s.alerts));
    }
    if (url.pathname === "/api/v1/host-contact" && method === "GET") return json(200, { name: "", email: "", phone: "", url: "", revision: 0 });
    if (url.pathname === "/api/v1/budget") return json(200, budget);
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites") return json(200, { sites: [shop] });
    if (url.pathname === `/api/v1/websites/sites/${shopId}`) return json(200, { ...shop, php_versions: ["8.2", "8.3"] });
    if (url.pathname === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [] });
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
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${s.name} ${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|503)\b/.test(m.text())) errors.push(`${s.name} ${width}: console: ${m.text()}`); });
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
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
const outside = (page, selector) => page.evaluate((sel) => {
  const box = document.querySelector(sel);
  if (!box) return undefined;
  const b = box.getBoundingClientRect();
  const out = [];
  for (const el of box.querySelectorAll("*")) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    // Base UI's switch keeps a 1 px clipped checkbox, position: fixed, for
    // forms; it is invisible and takes no room, so it cannot stick out.
    const cs = getComputedStyle(el);
    if (cs.position === "fixed" && cs.clipPath === "inset(50%)" && el.getAttribute("aria-hidden") === "true") continue;
    if (r.right > b.right + 1 || r.left < b.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} of ${Math.round(b.left)}..${Math.round(b.right)}`);
  }
  return out.slice(0, 4);
}, selector);
const inside = async (page, tag, selector, label) => {
  const out = await outside(page, selector);
  check(`${tag}: nothing sticks out of ${label} sideways`, Array.isArray(out) && out.length === 0, out === undefined ? "not found" : out.join("; "));
};
const shot = async (page, name) => { await page.evaluate(() => window.scrollTo(0, 0)); await settled(page); await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true }); };
const bodyText = (page) => page.evaluate(() => document.body.textContent ?? "");
// The page's text, every input's value and every attribute: the address
// must be in none of them.
const holdsSecret = (page) => page.evaluate(() => {
  const parts = [document.documentElement.outerHTML];
  for (const el of document.querySelectorAll("input, textarea")) parts.push(el.value);
  return parts.join("\n").includes("SYNTHETIC");
});
const posts = (s, path = "/api/v1/alerts") => s.sent.filter((r) => r.path === path);
const testId = (page) => page.evaluate(() => document.activeElement?.getAttribute("data-testid"));
async function tabTo(page, id, limit = 120) {
  for (let i = 1; i <= limit; i++) {
    await page.keyboard.press("Tab");
    if (await testId(page) === id) return i;
  }
  return 0;
}
const show = (r) => JSON.stringify({ method: r.method, path: r.path, body: r.body, csrf: r.csrf }).replaceAll(/SYNTHETIC-[A-Z-]+/g, "SYNTHETIC-[token]");

// ---- A: findings listed; the admin sets a webhook by keyboard only; tests ---------

for (const width of [390, 1440]) {
  const tag = `admin ${width}`;
  const s = scenario(`admin-${width}`);
  const { context, page } = await open(s, width, "/settings", "alerts-form");
  const headings = await page.locator("h2").allTextContents();
  check(`${tag}: Settings has "Alerts" right after "Your business"`, headings.indexOf("Alerts") === headings.indexOf("Your business") + 1, headings.join(" | "));
  const summary = await page.getByTestId("alerts-summary").textContent();
  check(`${tag}: it says how many things need attention and when it last checked`, summary === "3 things need attention. Last checked 3 minutes ago.", summary);
  const items = page.getByTestId("alerts-finding");
  check(`${tag}: three findings are listed`, (await items.count()) === 3);
  const titles = await page.locator("[data-testid=alerts-finding] > span:first-child").allTextContents();
  check(`${tag}: each finding says what it is`, titles.join("|") === findings.map((f) => f.title).join("|"), titles.join("|"));
  const since = await page.getByTestId("alerts-finding-since").allTextContents();
  check(`${tag}: each finding says since when`, since.length === 3 && since.every((t) => /^Since .*2026/.test(t)), since.join("|"));
  const links = await page.getByTestId("alerts-finding-link").evaluateAll((as) => as.map((a) => ({ href: a.getAttribute("href"), text: a.textContent })));
  check(`${tag}: the backup finding links to the website's Backups tab`, links[0]?.href === `/websites/sites/${blogId}/backups` && links[0].text === "Open its Backups tab", JSON.stringify(links[0]));
  check(`${tag}: the certificate finding links to its Domains and SSL tab`, links[1]?.href === `/websites/sites/${shopId}/domains` && links[1].text === "Open its Domains and SSL tab", JSON.stringify(links[1]));
  check(`${tag}: the disk finding links to Server, Storage`, links[2]?.href === "/server/storage" && links[2].text === "Open Server, Storage", JSON.stringify(links[2]));
  const checked = await page.getByTestId("alerts-checked").textContent();
  check(`${tag}: what is checked is listed with its thresholds`, checked.includes("A disk volume is 85% full or more.") && checked.includes("A website's certificate ends within 14 days, or has ended.") && checked.includes("A website's last backup failed."), checked);
  const form = await page.getByTestId("alerts-form").textContent();
  check(`${tag}: it says what a webhook is and where one comes from, without brands`, form.includes("A webhook is a web address") && form.includes("“incoming webhook”") && form.includes("automation and on-call tools") && !/Slack|Discord|Teams|Zapier/.test(form));
  check(`${tag}: with no address it says alerts are shown here only`, (await page.getByTestId("alerts-sending").textContent()) === "No address is set, so alerts are shown here only.");
  check(`${tag}: "Send a test alert" waits for a saved address`, await page.getByTestId("alerts-test").isDisabled() || (await page.getByTestId("alerts-test").getAttribute("aria-disabled")) === "true");
  check(`${tag}: no "undefined" on the page`, !(await bodyText(page)).includes("undefined"));
  check(`${tag}: no page overflow (findings)`, await noOverflow(page));
  await inside(page, tag, "[data-testid=alerts-findings]", "the findings list");
  await inside(page, tag, "[data-testid=alerts-form]", "the form");
  await shot(page, `alerts-findings-${width}`);

  // Keyboard only: Tab to the address, type it, Tab to the switch, Space,
  // Tab to Save, Enter.
  await page.locator("#page-title").focus().catch(() => {});
  const tabs = await tabTo(page, "alerts-webhook-input");
  check(`${tag}: Tab reaches the webhook address (${tabs} presses)`, tabs > 0);
  await page.keyboard.type(hook);
  await page.keyboard.press("Tab");
  check(`${tag}: Tab moves to the Send alerts switch`, await testId(page) === "alerts-enabled", await testId(page));
  await page.keyboard.press("Space");
  check(`${tag}: Space turns it on`, (await page.getByTestId("alerts-enabled").getAttribute("aria-checked")) === "true");
  check(`${tag}: before saving it says "Not saved yet."`, (await page.getByTestId("alerts-status").textContent()) === "Not saved yet.");
  const toSave = await tabTo(page, "alerts-save", 5);
  check(`${tag}: Tab moves on to Save`, toSave > 0);
  await page.keyboard.press("Enter");
  await page.getByTestId("alerts-status").filter({ hasText: "Saved." }).waitFor({ timeout: 10000 });
  const sent = posts(s);
  check(`${tag}: one save was sent`, sent.length === 1, String(sent.length));
  check(`${tag}: the save is POST /api/v1/alerts with enabled, the address and expected_revision 0, as AlertsBody takes`, sent[0]?.raw === JSON.stringify({ enabled: true, webhook: hook, expected_revision: 0 }), show(sent[0] ?? {}));
  check(`${tag}: the save carries the session's CSRF header`, sent[0]?.csrf === "[redacted]");
  console.log(`      sent: ${show(sent[0])}`);
  const status = await page.getByTestId("alerts-status").textContent();
  check(`${tag}: it says it saved and where alerts go`, status === "Saved. Alerts are on: the panel tells hooks.example.test when something starts or stops needing attention.", status);
  check(`${tag}: it shows "Set: hooks.example.test (the address is hidden)"`, (await page.getByTestId("alerts-webhook-host").textContent()) === "Set: hooks.example.test (the address is hidden)");
  check(`${tag}: the address field is gone`, (await page.getByTestId("alerts-webhook-input").count()) === 0);
  check(`${tag}: the page holds the address nowhere (text, attributes, inputs)`, !(await holdsSecret(page)));
  check(`${tag}: Replace and Remove are offered`, (await page.getByTestId("alerts-replace").count()) === 1 && (await page.getByTestId("alerts-remove").count()) === 1);
  check(`${tag}: no page overflow (saved)`, await noOverflow(page));
  await inside(page, tag, "[data-testid=alerts-form]", "the form");
  await shot(page, `alerts-saved-${width}`);

  // A test, delivered: by keyboard too.
  await page.getByTestId("alerts-save").focus();
  const toTest = await tabTo(page, "alerts-test", 5);
  check(`${tag}: Tab reaches "Send a test alert"`, toTest > 0);
  await page.keyboard.press("Enter");
  await page.getByTestId("alerts-last-delivery").waitFor({ timeout: 10000 });
  const tests = posts(s, "/api/v1/alerts/test");
  check(`${tag}: the test is POST /api/v1/alerts/test with {} and the CSRF header`, tests.length === 1 && tests[0].raw === "{}" && tests[0].csrf === "[redacted]", show(tests[0] ?? {}));
  const delivered = await page.getByTestId("alerts-last-delivery").textContent();
  check(`${tag}: it says the test was delivered and what the receiver answered`, /^Test alert, .*: delivered\./.test(delivered) && delivered.includes("Delivered: the receiver answered HTTP 200."), delivered);
  check(`${tag}: the page still holds the address nowhere`, !(await holdsSecret(page)));
  check(`${tag}: no page overflow (test delivered)`, await noOverflow(page));
  await inside(page, tag, "[data-testid=alerts-test-section]", "the test section");
  await shot(page, `alerts-test-delivered-${width}`);

  // A test the receiver refused.
  s.test = "refused";
  await page.getByTestId("alerts-test").click();
  await page.locator("[data-testid=alerts-last-delivery][data-delivered=false]").waitFor({ timeout: 10000 });
  const refused = await page.getByTestId("alerts-last-delivery").textContent();
  check(`${tag}: a refused test says it was not delivered, why and what to do`, /^Test alert, .*: not delivered\./.test(refused) && refused.includes("refused it (HTTP 404)") && refused.includes("make a new one and save its address"), refused);
  check(`${tag}: no page overflow (test refused)`, await noOverflow(page));
  await inside(page, tag, "[data-testid=alerts-test-section]", "the test section");
  await shot(page, `alerts-test-refused-${width}`);

  // The links work: open the certificate's Domains tab in the app.
  await page.getByTestId("alerts-finding-link").nth(1).click();
  await page.waitForFunction((p) => location.pathname === p, `/websites/sites/${shopId}/domains`, { timeout: 10000 });
  await page.getByTestId("website-domain").waitFor({ timeout: 15000 });
  check(`${tag}: the certificate link opens shop.example.com's Domains and SSL tab`, (await page.getByTestId("website-domain").textContent()).includes("shop.example.com"));
  await page.goBack();
  await page.getByTestId("alerts-finding-link").nth(2).waitFor({ timeout: 10000 });
  await page.getByTestId("alerts-finding-link").nth(2).click();
  await page.waitForFunction(() => location.pathname === "/server/storage", undefined, { timeout: 10000 });
  await page.locator("#page-title").filter({ hasText: "Server" }).waitFor({ timeout: 10000 });
  check(`${tag}: the disk link opens Server, Storage`, new URL(page.url()).pathname === "/server/storage");
  await context.close();
}

// ---- B: Replace, Remove and on/off --------------------------------------------------

for (const width of [390, 1440]) {
  const tag = `replace ${width}`;
  const s = scenario(`replace-${width}`, { alerts: { ...base0, enabled: true, webhook: hook, revision: 4 } });
  const { context, page } = await open(s, width, "/settings", "alerts-webhook-host");
  check(`${tag}: a saved address shows only its host`, (await page.getByTestId("alerts-webhook-host").textContent()) === "Set: hooks.example.test (the address is hidden)" && !(await holdsSecret(page)));
  await page.getByTestId("alerts-replace").click();
  const input = page.getByTestId("alerts-webhook-input");
  await input.waitFor();
  check(`${tag}: Replace opens an empty field, focused`, (await input.inputValue()) === "" && await input.evaluate((el) => el === document.activeElement));
  check(`${tag}: the field is labelled "New webhook address"`, (await page.locator(`label[for="${await input.getAttribute("id")}"]`).textContent()) === "New webhook address");
  await input.fill(hook2);
  if (width === 390) await shot(page, `alerts-replace-${width}`);
  await page.getByTestId("alerts-save").click();
  await page.getByTestId("alerts-status").filter({ hasText: "Saved." }).waitFor({ timeout: 10000 });
  check(`${tag}: Replace sends the new address over revision 4`, posts(s)[0]?.raw === JSON.stringify({ enabled: true, webhook: hook2, expected_revision: 4 }), show(posts(s)[0] ?? {}));
  check(`${tag}: it now shows the new host only`, (await page.getByTestId("alerts-webhook-host").textContent()) === "Set: chat.example.test (the address is hidden)" && !(await holdsSecret(page)));

  // On/off alone sends no address.
  await page.getByTestId("alerts-enabled").click();
  await page.getByTestId("alerts-save").click();
  await page.getByTestId("alerts-status").filter({ hasText: "Alerts are off" }).waitFor({ timeout: 10000 });
  check(`${tag}: turning alerts off sends enabled false and no address`, posts(s)[1]?.raw === JSON.stringify({ enabled: false, expected_revision: 5 }), show(posts(s)[1] ?? {}));
  check(`${tag}: it says nothing is sent while off`, (await page.getByTestId("alerts-sending").textContent()) === "Alerts are off: nothing is sent to chat.example.test. Turn them on to be told.");
  if (width === 1440) await shot(page, `alerts-off-${width}`);

  // Remove, then Keep it, then Remove and Save.
  await page.getByTestId("alerts-remove").click();
  check(`${tag}: Remove says the address goes when you save`, (await page.getByTestId("alerts-webhook-removing").textContent()) === "The address for chat.example.test will be removed when you save.");
  await page.getByTestId("alerts-keep").click();
  check(`${tag}: "Keep it" takes it back`, (await page.getByTestId("alerts-webhook-host").count()) === 1);
  await page.getByTestId("alerts-remove").click();
  if (width === 390) await shot(page, `alerts-removing-${width}`);
  await page.getByTestId("alerts-save").click();
  await page.getByTestId("alerts-status").filter({ hasText: "No address is set" }).waitFor({ timeout: 10000 });
  check(`${tag}: Remove sends webhook "" over revision 6`, posts(s)[2]?.raw === JSON.stringify({ enabled: false, webhook: "", expected_revision: 6 }), show(posts(s)[2] ?? {}));
  check(`${tag}: after removing, the address field is back and empty`, (await page.getByTestId("alerts-webhook-input").inputValue()) === "");
  check(`${tag}: no page overflow`, await noOverflow(page));
  await inside(page, tag, "[data-testid=alerts-form]", "the form");
  await context.close();
}

// ---- C: nothing needs attention ---------------------------------------------------

for (const width of [390, 1440]) {
  const tag = `fine ${width}`;
  const s = scenario(`fine-${width}`, { alerts: { ...base0, findings: [] } });
  const { context, page } = await open(s, width, "/settings", "alerts-fine");
  check(`${tag}: it says everything checked is fine and when`, (await page.getByTestId("alerts-fine").textContent()) === "Everything checked is fine. Last checked 3 minutes ago.");
  check(`${tag}: no findings list`, (await page.getByTestId("alerts-findings").count()) === 0);
  check(`${tag}: no page overflow`, await noOverflow(page));
  await shot(page, `alerts-fine-${width}`);
  await context.close();
}
{
  const s = scenario("never-checked", { alerts: { ...base0, findings: [], checked_at: null } });
  const { context, page } = await open(s, 1440, "/settings", "alerts-fine");
  check("never checked 1440: it says the first check is coming", (await page.getByTestId("alerts-fine").textContent()) === "Not checked yet. The first check runs within a minute of the panel starting, then every 5 minutes.");
  await context.close();
}

// ---- D: a refused address, by the panel and by the server ------------------------

{
  const tag = "refused 390";
  const s = scenario("refused-390");
  const { context, page } = await open(s, 390, "/settings", "alerts-webhook-input");
  const input = page.getByTestId("alerts-webhook-input");
  await input.fill("http://hooks.example.test/x");
  await input.blur();
  const why = await page.getByTestId("alerts-webhook-error").textContent();
  check(`${tag}: an http:// address is refused when the field is left, saying why`, why.includes("must be a whole https:// address"), why);
  check(`${tag}: the field is marked invalid`, (await input.getAttribute("aria-invalid")) === "true");
  await page.getByTestId("alerts-save").click();
  check(`${tag}: Save sends nothing while the address is refused`, posts(s).length === 0);
  check(`${tag}: Save moves focus to the address`, await input.evaluate((el) => el === document.activeElement));
  await input.fill("https://hooks.example.test/a b");
  check(`${tag}: a space is refused in plain words`, (await page.getByTestId("alerts-webhook-error").textContent()).includes("has a space or a line break"));
  check(`${tag}: no page overflow`, await noOverflow(page));
  await inside(page, tag, "[data-testid=alerts-form]", "the form");
  await shot(page, "alerts-refused-390");
  s.save = "refuse-webhook";
  await input.fill(hook);
  await page.getByTestId("alerts-save").click();
  await page.getByTestId("alerts-webhook-error").filter({ hasText: "was not saved" }).waitFor({ timeout: 10000 });
  check(`${tag}: the server's refusal shows under the address`, (await page.getByTestId("alerts-webhook-error").textContent()).includes("The webhook address was not saved"));
  // The page moves focus in the frame after the refusal shows, so wait for it.
  check(`${tag}: focus goes back to the address`, await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "alerts-webhook-input", undefined, { timeout: 2000 }).then(() => true, () => false), await testId(page));
  check(`${tag}: the refused address is still in the field to correct`, (await input.inputValue()) === hook);
  await context.close();
}

// ---- E: a stale save --------------------------------------------------------------

for (const width of [390, 1440]) {
  const tag = `stale ${width}`;
  const s = scenario(`stale-${width}`, { save: "stale" });
  const { context, page } = await open(s, width, "/settings", "alerts-form");
  await page.getByTestId("alerts-enabled").click();
  await page.getByTestId("alerts-save").click();
  await page.getByTestId("alerts-save-problem").waitFor({ timeout: 10000 });
  const text = await page.getByTestId("alerts-save-problem").textContent();
  check(`${tag}: it says nothing was changed because someone saved first`, text.includes("The alert settings were not saved") && text.includes("Someone saved the alert settings after this page loaded them, so nothing was changed."), text);
  check(`${tag}: it offers "Load what is saved now"`, (await page.getByTestId("alerts-load-saved").count()) === 1);
  check(`${tag}: no page overflow`, await noOverflow(page));
  await inside(page, tag, "[data-testid=alerts-save-problem]", "the problem");
  await shot(page, `alerts-stale-${width}`);
  await page.getByTestId("alerts-load-saved").click();
  await page.getByTestId("alerts-webhook-host").waitFor({ timeout: 10000 });
  check(`${tag}: after loading, it shows the newer settings (host only)`, (await page.getByTestId("alerts-webhook-host").textContent()) === "Set: chat.example.test (the address is hidden)" && !(await holdsSecret(page)));
  check(`${tag}: the problem is gone`, (await page.getByTestId("alerts-save-problem").count()) === 0);
  await context.close();
}

// ---- F: the read failing ----------------------------------------------------------

for (const width of [390, 1440]) {
  const tag = `read fails ${width}`;
  const s = scenario(`fails-${width}`, { read: "fail" });
  const { context, page } = await open(s, width, "/settings", "alerts-problem");
  const text = await page.getByTestId("alerts-problem").textContent();
  check(`${tag}: it says alerts could not be loaded, why, and the next step`, text.includes("Alerts could not be loaded") && text.includes("the file that keeps them is damaged") && text.includes("Next step:"), text);
  const technical = await page.getByTestId("alerts-problem").locator("details").textContent();
  check(`${tag}: the file's path is under Technical details`, technical.includes("/var/lib/sifruno/alerts/alerts.json"), technical);
  check(`${tag}: it offers Try again`, (await page.getByTestId("alerts-problem").getByRole("button", { name: "Try again" }).count()) === 1);
  check(`${tag}: Your business and AI spending still show`, (await page.getByTestId("your-business").count()) === 1 && (await page.locator("#ai-spending-heading").count()) === 1);
  await page.getByTestId("alerts-problem").locator("summary").click();
  check(`${tag}: no page overflow`, await noOverflow(page));
  await inside(page, tag, "[data-testid=alerts-problem]", "the problem (details open)");
  await shot(page, `alerts-read-fails-${width}`);
  await context.close();
}

// ---- G: an admin viewing as a customer --------------------------------------------

for (const width of [390, 1440]) {
  const tag = `viewing as ${width}`;
  const s = scenario(`viewas-${width}`, { who: viewingSession });
  const { context, page } = await open(s, width, "/settings");
  await page.waitForTimeout(1500);
  check(`${tag}: Settings shows no Alerts section`, (await page.getByTestId("alerts").count()) === 0);
  check(`${tag}: the page never asked for alerts`, s.reads === 0, String(s.reads));
  check(`${tag}: nothing was sent`, s.sent.filter((r) => r.path.startsWith("/api/v1/alerts")).length === 0);
  check(`${tag}: no page overflow`, await noOverflow(page));
  if (width === 1440) await shot(page, `viewing-as-settings-${width}`);
  await context.close();
}

await browser.close();
for (const e of errors) console.log(`ERROR ${e}`);
console.log(`\n${pass} PASS, ${fail} FAIL, ${errors.length} page errors`);
process.exit(fail || errors.length ? 1 : 0);
