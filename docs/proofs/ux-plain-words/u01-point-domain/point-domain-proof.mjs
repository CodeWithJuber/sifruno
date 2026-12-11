// Browser proof for unit u01-point-domain (batch ux-plain-words): a website's
// Domains and SSL tab, and the end of New website, show how to point a
// domain at this server: the records with this server's address and a Copy
// button on each value, the other record type, where and how long, the
// short email check with a link to the Email page; and when the panel does
// not know the address, why and who can fix it (an admin: install.sh
// --public-ip; a customer: its host, by name).
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/site-domains-api.ts with point_to as internal/api's
// WebsitePointTo, wordpress-api.ts, host-contact.ts). No panel server, no
// root broker, no DNS and no dev VM. Nothing here is a secret: the CSRF
// value is 43 letters "c"; names are example.com/.net; addresses are the
// documentation ranges 203.0.113.0/24 and 2001:db8::/32.
//
//   NODE_PATH=/opt/node22/lib/node_modules node point-domain-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) { console.error("usage: node point-domain-proof.mjs <origin> <out-dir> <customer-routes.json>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((route) => customerMay(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data ---------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const id = (digit) => digit.repeat(32);
const v4 = { type: "A", address: "203.0.113.10" };
const v6 = { type: "AAAA", address: "2001:db8::10" };
const site = (change = {}) => ({
  account_id: id("a"), username: "bakery", domain: "bakery.example.com", kind: "wordpress", state: "active",
  https: { on: false, not_after: "" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "http://bakery.example.com/", admin_url: "http://bakery.example.com/wp-admin/", created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  aliases: [], redirect_count: 0, ...change,
});
const detail = (s) => ({ ...s, php_versions: ["8.3"], php_installable: [], redirects: [] });
// The three states of the address, each with the aliases that show its parts.
const cases = {
  ipv4: site({ point_to: v4, aliases: [{ name: "www.bakery.example.com", https: "waiting_for_dns" }, { name: "bakery-shop.example.net", https: "waiting_for_dns" }] }),
  ipv6: site({ point_to: v6, https: { on: true, not_after: "2027-02-20T00:00:00Z" } }),
  unknown: site({ aliases: [{ name: "www.bakery.example.com", https: "pending" }] }),
};

const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "bakery", role: "customer", routes: customerRoutes });
const restricted = (who) => who.role === "customer" || Boolean(who.view_as);
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };
const hostContact = { name: "HostLelo", email: "support@example.com", phone: "", url: "", revision: 1 };

const jobId = "f".repeat(32);
const step = (name, title, state = "done", message = "") => ({ name, title, state, message, technical: "" });
const job = { id: jobId, kind: "wordpress", domain: "bakery.example.com", username: "bakery", php_version: "8.3", state: "succeeded",
  steps: [step("account", "Create the hosting account"), step("wordpress", "Install WordPress"), step("ssl", "Get a certificate", "skipped", "bakery.example.com does not point at this server yet, so no certificate was asked for.")],
  error: null, result: { url: "http://bakery.example.com/", admin_url: "http://bakery.example.com/wp-admin/", wordpress_version: "6.9", account_id: id("a") },
  actor: "admin", created_at: now.toISOString(), updated_at: now.toISOString(), migration: null };

const gib = 1024 ** 3;
const usage = { disk_used_bytes: Math.round(0.4 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: gib, traffic_complete: true };
const backups = (s) => ({ configured: false, ready: true, domain: s.domain, revision: s.revision, nightly_at: "02:30", timezone: "UTC", running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "" });
const serverReport = {
  sampled_at: now.toISOString(), os: "linux", arch: "amd64",
  collector: { name: "synthetic", version: "1", interval_seconds: 5, history_limit: 120, status: "available", reasons: [] },
  cpu: { available: true, reason: "", usage_percent: 12, logical_cores: 4, physical_cores: 2, model: "Synthetic CPU" },
  memory: { available: true, reason: "", total_bytes: 8 * gib, used_bytes: 3 * gib, available_bytes: 5 * gib, used_percent: 37.5 },
  storage: { available: true, reason: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40, disks: [{ available: true, reason: "", id: "disk-1", label: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40 }] },
  uptime: { available: true, reason: "", seconds: 864000 },
  network: { available: true, reason: "", bytes_received: 1e9, bytes_sent: 2e9, rx_bytes_per_second: 1000, tx_bytes_per_second: 2000 },
  history: [],
};
const servicesReport = { sampled_at: now.toISOString(), available: true, reason: "", manager: "systemd", truncated: false, items: [{ id: "lshttpd.service", name: "lshttpd.service", display_name: "lshttpd.service", status: "running", start_type: "automatic" }] };
const platformReport = { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] };

function world(who, s, change = {}) {
  return { who, site: s, readFails: false, requests: [], refused: [], unanswered: [], ...change };
}

// The panel is opened on 127.0.0.1, a secure context, so the clipboard
// works as it does over HTTPS. There the shell (web/src/shell/AppShell.tsx,
// not this unit's) reads the server's state once before it knows who is
// signed in; those three readings are told apart from what the page asks.
const base = origin;
const shellReadings = ["/api/v1/platform", "/api/v1/server", "/api/v1/services"];

async function serve(context, w) {
  await context.route(`${base}/**`, async (route) => {
    if (!new URL(route.request().url()).pathname.startsWith("/api/")) {
      const u = new URL(route.request().url());
      return route.fulfill({ response: await route.fetch({ url: `${origin}${u.pathname}${u.search}` }) });
    }
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    const entry = { method, path, name, access: name ? table[name] : undefined };
    w.requests.push(entry);
    const json = (status, body) => route.fulfill({ status, contentType: "application/json", headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (restricted(w.who) && !customerMay(entry.access)) { w.refused.push(entry); return json(403, refusal); }
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, hostContact);
    if (path === "/api/v1/platform") return json(200, platformReport);
    if (path === "/api/v1/server") return json(200, serverReport);
    if (path === "/api/v1/services") return json(200, servicesReport);
    if (path === "/api/v1/session/customers" && method === "GET") return json(200, { items: [], capacity: 500 });
    if (path === `/api/v1/websites/sites/${w.site.account_id}/usage`) return json(200, usage);
    if (path === `/api/v1/websites/sites/${w.site.account_id}/backups`) return json(200, backups(w.site));
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [w.site] });
    if (path === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [job] });
    if (path === `/api/v1/websites/jobs/${jobId}`) return json(200, { job });
    if (path === `/api/v1/websites/sites/${w.site.account_id}` && method === "GET") {
      if (w.readFails) return json(503, { title: "Service Unavailable", status: 503, detail: "The account service did not answer, so the panel cannot show the websites." });
      return json(200, detail(w.site));
    }
    w.unanswered.push(`${method} ${path}`);
    return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." });
  });
}

// ---- Checks -----------------------------------------------------------------

const transcript = [];
let pass = 0, fail = 0;
const say = (line) => { console.log(line); transcript.push(line); };
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; say(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();

async function open(w, width, path, marker, { clipboard = "allow" } = {}) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: phone ? 2 : 1, isMobile: phone, hasTouch: phone, timezoneId: "UTC", locale: "en-GB" });
  if (clipboard === "allow") await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: base });
  const page = await context.newPage();
  // A refused clipboard: writeText rejects, as a browser does without permission.
  if (clipboard === "refuse") await page.addInitScript(() => { Object.defineProperty(navigator, "clipboard", { value: { writeText: () => Promise.reject(new DOMException("Write permission denied.", "NotAllowedError")) } }); });
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width} ${path}: pageerror: ${e.message}`));
  page.on("console", (msg) => { if (msg.type() === "error" && !/\b(403|404|503)\b/.test(msg.text())) errors.push(`${width} ${path}: console: ${msg.text()}`); });
  await serve(context, w);
  await page.goto(`${base}${path}`);
  await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
  await page.getByTestId(marker).first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const outside = (page, selector) => page.evaluate((sel) => {
  const out = [];
  for (const box of document.querySelectorAll(sel)) {
    const b = box.getBoundingClientRect();
    for (const el of box.querySelectorAll("*")) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) continue;
      const style = getComputedStyle(el);
      if ((style.position === "absolute" || style.position === "fixed") && (style.clipPath !== "none" || style.clip !== "auto") && r.width <= 1) continue;
      // Text for screen readers only: inside a clipped 1 px box, never seen.
      if (el.closest(".sr-only")) continue;
      if (r.right > b.right + 1 || r.left < b.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} of ${Math.round(b.left)}..${Math.round(b.right)}`);
    }
  }
  return out.slice(0, 4);
}, selector);
const text = (locator) => locator.first().evaluate((el) => (el.textContent ?? "").replace(/\s+/g, " ").trim());
const shot = async (page, name) => { await page.waitForTimeout(150); await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true }); };
const records = (card) => card.getByTestId("dns-record").evaluateAll((els) => els.map((el) => ({
  type: el.getAttribute("data-type"), name: el.getAttribute("data-name"),
  text: (el.textContent ?? "").replace(/\s+/g, " ").trim(),
})));
// Tab until an element with the test id has focus; how many presses it took, or -1.
async function tabTo(page, testId, limit = 80) {
  for (let i = 1; i <= limit; i += 1) {
    await page.keyboard.press("Tab");
    if (await page.evaluate((t) => document.activeElement?.getAttribute("data-testid") === t, testId)) return i;
  }
  return -1;
}

function refusedCheck(tag, w) {
  const fromPage = w.refused.filter((r) => !shellReadings.includes(r.path));
  check(`${tag}: no request from the page that the customer's route table refuses`, fromPage.length === 0, fromPage.map((r) => `${r.method} ${r.path}`).join(", "));
  const fromShell = [...new Set(w.refused.filter((r) => shellReadings.includes(r.path)).map((r) => `${r.method} ${r.path}`))];
  if (fromShell.length) say(`OBSERVED  ${tag}: the shell's own first readings, made before the session is known on 127.0.0.1, are refused: ${fromShell.join(", ")}`);
}

const where2 = "Set these records where you manage the domain's DNS, often at the company you registered it with. Where a record with the same type and name is already there, change it instead of adding another.";
const where1 = "Set this record where you manage the domain's DNS, often at the company you registered it with. Where a record with the same type and name is already there, change it instead of adding another.";
const otherAAAA = "If there is also an AAAA record (IPv6) with the same name that points at another server, remove it or point it here too. Otherwise some visitors still reach the other server.";
const otherA = "If there is also an A record (IPv4) with the same name that points at another server, remove it or point it here too. Otherwise some visitors still reach the other server.";
const timing = "A change can take a few hours to reach everyone.";
const emailCustomer = "Check your email first. If your domain's MX record names the domain itself, or a name that is an alias (CNAME) of it, this change sends your new email to this server, which does not receive email. What to check first, on the Email page";
const emailAdmin = "Check the domain's email first. If its MX record names the domain itself, or a name that is an alias (CNAME) of it, this change sends the domain's new email to this server, which receives none. What to check first, on the Email page";
const unknownAdmin = "The panel was not given this server's public address, so it cannot show the value to enter. On the server, as root, run install.sh again with --public-ip and the address visitors reach this server at, such as --public-ip 203.0.113.10.";
const unknownCustomer = "The panel does not know this server's public address, so it cannot show the value to enter. Ask HostLelo (your host) for the address to use.";

const domainsPath = `/websites/sites/${id("a")}/domains`;

for (const role of ["admin", "customer"]) {
  for (const width of [1440, 390]) {
    for (const [state, s] of Object.entries(cases)) {
      const tag = `${role} ${width} ${state}`;
      const w = world(role === "admin" ? adminSession : customerSession, structuredClone(s));
      const { context, page } = await open(w, width, domainsPath, "domains-section");
      const point = page.getByTestId("point-domain");
      await point.waitFor();
      const startsOpen = await point.evaluate((el) => el.open);
      check(`${tag}: the Main domain's card ${state === "ipv6" ? "starts closed (the website has a certificate)" : "starts open (no certificate yet)"}`, startsOpen === (state !== "ipv6"));
      check(`${tag}: its summary says what it is for`, (await text(page.getByTestId("show-point-domain"))) === "Point bakery.example.com at this server");
      if (!startsOpen) {
        // Keyboard: Tab to the summary, Enter opens it.
        const presses = await tabTo(page, "show-point-domain");
        check(`${tag}: the summary is reached with Tab`, presses > 0, String(presses));
        await page.keyboard.press("Enter");
        check(`${tag}: Enter opens the card`, await point.evaluate((el) => el.open));
      }
      const card = point.getByTestId("dns-help");
      const got = await records(card);
      if (state === "ipv4") {
        check(`${tag}: two A records with this server's address, for the domain and its www`, JSON.stringify(got.map((r) => [r.type, r.name])) === JSON.stringify([["A", "bakery.example.com"], ["A", "www.bakery.example.com"]]) && got.every((r) => r.text.includes("Value203.0.113.10")), JSON.stringify(got));
        check(`${tag}: "these records"`, (await text(card.getByTestId("dns-help-where"))) === where2);
        check(`${tag}: the AAAA line`, (await text(card.getByTestId("dns-help-other-type"))) === otherAAAA);
        check(`${tag}: no address problem`, (await card.getByTestId("dns-help-address").count()) === 0);
        // The other domain waiting has its own card on its row; www is covered by the Main domain's.
        const shopRow = page.locator('[data-testid="domain-row"][data-domain="bakery-shop.example.net"]');
        await shopRow.getByTestId("show-dns").click();
        const shopRecords = await records(shopRow.getByTestId("dns-help"));
        check(`${tag}: the other domain's row has its own card with one A record`, shopRecords.length === 1 && shopRecords[0].name === "bakery-shop.example.net" && shopRecords[0].type === "A" && shopRecords[0].text.includes("203.0.113.10"), JSON.stringify(shopRecords));
        check(`${tag}: its card says "this record"`, (await text(shopRow.getByTestId("dns-help-where"))) === where1);
        check(`${tag}: the www row has no card of its own`, (await page.locator('[data-testid="domain-row"][data-domain="www.bakery.example.com"]').getByTestId("show-dns").count()) === 0);
      } else if (state === "ipv6") {
        check(`${tag}: one AAAA record with the IPv6 address`, got.length === 1 && got[0].type === "AAAA" && got[0].name === "bakery.example.com" && got[0].text.includes("Value2001:db8::10"), JSON.stringify(got));
        check(`${tag}: "this record"`, (await text(card.getByTestId("dns-help-where"))) === where1);
        check(`${tag}: the A line`, (await text(card.getByTestId("dns-help-other-type"))) === otherA);
      } else {
        check(`${tag}: records without a value: type A (AAAA for an IPv6 address), domain and www`, got.length === 2 && got.every((r) => r.type === "A" && r.text.includes("A (AAAA for an IPv6 address)") && r.text.includes("ValueThis server's public address")), JSON.stringify(got));
        check(`${tag}: no Copy button for a value it does not know`, (await card.locator('[data-testid^="dns-main-domain-value-"][data-testid$="-copy"]').count()) === 0);
        const said = await text(card.getByTestId("dns-help-address"));
        check(`${tag}: it says the panel does not know the address, and ${role === "admin" ? "how to set it" : "to ask the host by name"}`, said === (role === "admin" ? unknownAdmin : unknownCustomer), said);
      }
      check(`${tag}: the timing line`, (await text(card.getByTestId("dns-help-timing"))) === timing);
      check(`${tag}: the email check, short, with the link`, (await text(card.getByTestId("dns-help-email"))) === (role === "admin" ? emailAdmin : emailCustomer));
      check(`${tag}: no horizontal scroll`, await noOverflow(page));
      const out = await outside(page, "[data-testid=dns-help]");
      check(`${tag}: nothing sticks out of a card sideways`, out.length === 0, out.join("; "));
      if (width === 390) {
        const small = await card.locator('button[data-testid$="-copy"], [data-testid=dns-help-email-link]').evaluateAll((els) => els.map((el) => { const r = el.getBoundingClientRect(); return { t: el.getAttribute("data-testid"), w: Math.round(r.width), h: Math.round(r.height) }; }).filter((b) => b.h < 44 || (b.t.endsWith("-copy") && b.w < 44)));
        check(`${tag}: Copy buttons and the Email link are at least 44 px on touch`, small.length === 0, JSON.stringify(small));
        const summary = await page.getByTestId("show-point-domain").evaluate((el) => Math.round(el.getBoundingClientRect().height));
        check(`${tag}: the summary is at least 44 px tall on touch`, summary >= 44, String(summary));
      }
      await shot(page, `domains-${role}-${width}-${state}`);

      if (state !== "unknown") {
        // Copy with the keyboard: Tab to the name's button, Enter, then the address's.
        await page.getByTestId("show-point-domain").focus();
        const n = await tabTo(page, "dns-main-domain-name-0-copy", 20);
        await page.keyboard.press("Enter");
        await card.getByTestId("dns-main-domain-name-0-status").filter({ hasText: /./ }).waitFor({ timeout: 3000 }).catch(() => {});
        const nameStatus = await text(card.getByTestId("dns-main-domain-name-0-status"));
        const clip1 = await page.evaluate(() => navigator.clipboard.readText());
        check(`${tag}: keyboard: Tab reaches the name's Copy, Enter copies the name and says so`, n > 0 && nameStatus === "Name copied" && clip1 === "bakery.example.com", `${n} ${nameStatus} ${clip1}`);
        await page.keyboard.press("Tab");
        await page.keyboard.press("Enter");
        await card.getByTestId("dns-main-domain-value-0-status").filter({ hasText: /./ }).waitFor({ timeout: 3000 }).catch(() => {});
        const valueStatus = await text(card.getByTestId("dns-main-domain-value-0-status"));
        const clip2 = await page.evaluate(() => navigator.clipboard.readText());
        check(`${tag}: the next Tab is the address's Copy; it copies the address`, valueStatus === "Address copied" && clip2 === s.point_to.address, `${valueStatus} ${clip2}`);
        const label = await card.getByTestId("dns-main-domain-value-0-copy").evaluate((el) => (el.textContent ?? "").trim());
        check(`${tag}: the Copy button's name says what it copies`, label === `Copy the address ${s.point_to.address}`, label);
      }

      // The Email link goes to the Email page's section for this reader.
      await card.getByTestId("dns-help-email-link").click();
      await page.waitForURL(/\/email/);
      const hash = new URL(page.url()).hash;
      check(`${tag}: the Email link opens /email at ${role === "admin" ? "#email-dns-admin" : "#email-dns"}`, new URL(page.url()).pathname === "/email" && hash === (role === "admin" ? "#email-dns-admin" : "#email-dns"), page.url());
      await page.getByTestId(role === "admin" ? "email-dns-admin" : "email-dns").waitFor({ timeout: 10000 });
      check(`${tag}: that section is on the page`, true);

      if (role === "customer") refusedCheck(tag, w);
      check(`${tag}: every request had a stand-in answer`, w.unanswered.length === 0, w.unanswered.join(", "));
      await context.close();
    }
  }
}

// ---- Copy refused ----------------------------------------------------------

for (const width of [1440, 390]) {
  const tag = `customer ${width} clipboard refused`;
  const w = world(customerSession, structuredClone(cases.ipv4));
  const { context, page } = await open(w, width, domainsPath, "domains-section", { clipboard: "refuse" });
  const card = page.getByTestId("point-domain").getByTestId("dns-help");
  await card.getByTestId("dns-main-domain-value-1-copy").click();
  await card.getByTestId("dns-main-domain-value-1-status").filter({ hasText: /./ }).waitFor({ timeout: 3000 }).catch(() => {});
  const status = card.getByTestId("dns-main-domain-value-1-status");
  const said = await text(status);
  const visible = await status.evaluate((el) => !el.classList.contains("sr-only") && el.getBoundingClientRect().height > 0);
  check(`${tag}: a refused copy says so, visibly, next to its button`, said === "Copy failed. Select the text and copy it with the keyboard." && visible, `${said} ${visible}`);
  check(`${tag}: the other values' status lines stay empty`, (await text(card.getByTestId("dns-main-domain-value-0-status"))) === "" && (await text(card.getByTestId("dns-main-domain-name-1-status"))) === "");
  check(`${tag}: no horizontal scroll`, await noOverflow(page));
  await shot(page, `domains-customer-${width}-copy-refused`);
  refusedCheck(tag, w);
  await context.close();
}

// ---- The end of New website, as an admin ----------------------------------------

for (const width of [1440, 390]) {
  for (const [label, s, change] of [["ipv4", cases.ipv4, {}], ["unread", cases.ipv4, { readFails: true }]]) {
    const tag = `new website ${width} ${label}`;
    const w = world(adminSession, structuredClone(s), change);
    const { context, page } = await open(w, width, `/websites/jobs/${jobId}`, "job-succeeded");
    const point = page.getByTestId("point-new-domain");
    check(`${tag}: the card is offered while the website is on http`, (await point.count()) === 1 && (await text(page.getByTestId("set-up-dns"))) === "Point bakery.example.com at this server");
    await page.getByTestId("set-up-dns").click();
    const card = point.getByTestId("dns-help");
    await card.waitFor();
    if (label === "ipv4") {
      await page.locator('[data-testid=dns-help][data-address="known"]').waitFor({ timeout: 10000 });
      const got = await records(card);
      check(`${tag}: two A records with the address, read from the website`, got.length === 2 && got[1].name === "www.bakery.example.com" && got.every((r) => r.type === "A" && r.text.includes("203.0.113.10")), JSON.stringify(got));
      check(`${tag}: it read the website once`, w.requests.filter((r) => r.path === `/api/v1/websites/sites/${id("a")}`).length === 1);
      check(`${tag}: the admin's email check`, (await text(card.getByTestId("dns-help-email"))) === emailAdmin);
    } else {
      await page.locator('[data-testid=dns-help][data-address="unread"]').waitFor({ timeout: 10000 });
      const said = await text(card.getByTestId("dns-help-address"));
      check(`${tag}: a failed read says so and where to see it`, said === "The panel could not read this server's address just now. Open the website's Domains and SSL tab to see it there.", said);
      const link = page.getByTestId("dns-help-domains-tab");
      check(`${tag}: with a link to the website's Domains and SSL tab`, (await link.getAttribute("href")) === domainsPath, await link.getAttribute("href"));
      const got = await records(card);
      check(`${tag}: the record without a value`, got.length === 1 && got[0].text.includes("ValueThis server's public address"), JSON.stringify(got));
    }
    check(`${tag}: no horizontal scroll`, await noOverflow(page));
    const out = await outside(page, "[data-testid=dns-help]");
    check(`${tag}: nothing sticks out of the card sideways`, out.length === 0, out.join("; "));
    await shot(page, `new-website-admin-${width}-${label}`);
    check(`${tag}: every request had a stand-in answer`, w.unanswered.length === 0, w.unanswered.join(", "));
    await context.close();
  }
}

await browser.close();
check("no page errors or unexpected console errors", errors.length === 0, errors.slice(0, 5).join(" | "));
say(`\n${pass} passed, ${fail} failed`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
process.exit(fail ? 1 : 0);
