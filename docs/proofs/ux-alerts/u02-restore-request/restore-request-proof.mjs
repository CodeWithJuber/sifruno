// Browser proof for unit u02-restore-request (batch ux-alerts): a customer
// asks its host to restore a backup from the website's Backups tab, and the
// panel names the host in a customer's sentences when the admin set a name.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/site-backups-api.ts, site-domains-api.ts, host-contact.ts,
// websites-api.ts, auth-api.ts). No panel server, no root broker and no dev
// VM. Nothing here is a secret: the session's CSRF value is 43 letters "c";
// names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node restore-request-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) { console.error("usage: node restore-request-proof.mjs <origin> <out-dir> <customer-routes.json>"); process.exit(2); }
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
const gib = 1024 ** 3, mib = 1024 ** 2;
const id = (letter) => letter.repeat(32);
const website = (letter, username, domain, change = {}) => ({
  account_id: id(letter), username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false },
  aliases: [{ name: `www.${domain}`, https: "on" }], redirect_count: 0, ...change,
});
const bakery = website("a", "bakery", "bakery.example.com");
const shop = website("b", "shop", "shop.example.com", { state: "suspended" });
const detail = (site) => ({ ...site, php_versions: ["8.2", "8.3"], php_installable: [], redirects: [] });
const newest = { id: "d".repeat(64), time: "2026-12-11T02:30:00Z", bytes: 50 * mib, files: 1830, databases: ["bakery_wp"] };
const older = { id: "e".repeat(64), time: "2026-12-10T02:30:00Z", bytes: 49 * mib, files: 1828, databases: ["bakery_wp"] };
const backupsOf = (site, kind) => {
  const base = { configured: true, ready: true, domain: site.domain, revision: site.revision, nightly_at: "02:30", timezone: "UTC", running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "" };
  if (kind === "not-configured") return { ...base, configured: false };
  return { ...base, last_backup: { kind: "backup", status: "succeeded", started_at: newest.time, finished_at: "2026-12-11T02:31:00Z", actor: "scheduler", snapshot: newest.id, message: "The website and its databases were backed up." }, snapshots: [newest, older] };
};
const exportNone = { state: "none", step: "", bytes: 0, name: "", databases: [], certificate: false, has_certificate: true };
const cronOf = (site) => ({ jobs: [], max_jobs: 50, server_time: "2026-12-11T10:00:00Z", revision: site.revision, state: site.state });

const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "bakery", role: "customer", routes: customerRoutes });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "bakery", routes: customerRoutes });
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };

const contacts = {
  all: { name: "HostLelo", email: "support@example.com", phone: "+1 (555) 010-0199", url: "https://example.com/support" },
  "email-only": { name: "", email: "support@example.com", phone: "", url: "" },
  "page-only": { name: "", email: "", phone: "", url: "https://example.com/support" },
  "phone-only": { name: "", email: "", phone: "+1 (555) 010-0199", url: "" },
  "name-only": { name: "HostLelo", email: "", phone: "", url: "" },
  nothing: { name: "", email: "", phone: "", url: "" },
  "read-failed": null,
};

function world(who, contact, change = {}) {
  return { who, contact, backups: "ok", sites: { [bakery.account_id]: bakery, [shop.account_id]: shop }, sent: [], unanswered: [], ...change };
}

async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const access = routeOf(method, path) ? table[routeOf(method, path)] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (method !== "GET" && method !== "HEAD") w.sent.push({ method, path, body: request.postData() ?? "" });
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login") return json(200, w.passkey ?? { available: true, address: "https://panel.example.com:8443" });
    const limited = w.who.role === "customer" || Boolean(w.who.view_as);
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (path === "/api/v1/host-contact" && method === "GET") {
      if (w.contact === null) return json(503, { title: "Service Unavailable", status: 503, detail: "The host's details could not be read." }, "application/problem+json");
      return json(200, { ...w.contact, revision: 1 });
    }
    if (path === "/api/v1/budget") return json(200, { month: "2026-12", cap_usd_micros: 0, reserved_usd_micros: 0, spent_usd_micros: 0, remaining_usd_micros: 0, approval_required: true, over_cap: false, reconciliation_required: false });
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: Object.values(w.sites) });
    if (path === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [] });
    if (path === "/api/v1/websites/backup-storage" && method === "GET") return json(200, { ready: true, public_key: "", configured: true, target: null, password_saved: true, nightly_at: "02:30", timezone: "UTC", last_drill: null, last_prune: null });
    const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})(\/.*)?$/.exec(path);
    const site = m ? w.sites[m[1]] : undefined;
    if (site && method === "GET") {
      const rest = m[2] ?? "";
      if (rest === "") return json(200, detail(site));
      if (rest === "/backups") return json(200, backupsOf(site, w.backups));
      if (rest === "/backups/export") return json(200, exportNone);
      if (rest === "/cron") return json(200, cronOf(site));
      if (rest === "/usage") return json(200, site.usage);
      if (rest === "/databases") return json(200, { databases: [{ name: `${site.username}_wp`, users: [`${site.username}_wp`] }], users: [{ name: `${site.username}_wp` }] });
    }
    w.unanswered.push(`${method} ${path}`);
    return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." }, "application/problem+json");
  });
}

// ---- Checks -----------------------------------------------------------------

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();

async function open(w, width, path, marker) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone, timezoneId: "UTC", locale: "en-GB" });
  await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width} ${path}: pageerror: ${e.message}`));
  page.on("console", (msg) => { if (msg.type() === "error" && !/\b(403|404|503)\b/.test(msg.text())) errors.push(`${width} ${path}: console: ${msg.text()}`); });
  await serve(page, w);
  await page.goto(`${origin}${path}`);
  await page.getByTestId(marker).first().waitFor({ timeout: 15000 });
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
// A whole-page picture is taken from the top: after a scroll, the fixed
// header and the skip link would be drawn in the middle of it.
const shot = async (page, name) => { await page.evaluate(() => { document.activeElement?.blur?.(); window.scrollTo(0, 0); }); await settled(page); await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true }); };
// A dialog is fixed to the window and scrolls inside itself: a full-page
// picture does not show it whole. The window is made tall enough for the
// whole dialog, then put back.
const dialogShot = async (page, name) => {
  const size = page.viewportSize();
  const tall = await page.locator("[data-testid=ask-restore-dialog]").evaluate((el) => el.scrollHeight + 80);
  await page.setViewportSize({ width: size.width, height: Math.max(size.height, tall) });
  await settled(page);
  await page.screenshot({ path: join(outDir, `${name}.png`) });
  await page.setViewportSize(size);
};
const text = (page, testId) => page.getByTestId(testId).first().evaluate((el) => (el.textContent ?? "").replace(/\s+/g, " ").trim());
const attrs = (locator) => locator.evaluate((a) => ({ href: a.getAttribute("href"), target: a.getAttribute("target"), rel: a.getAttribute("rel") }));
function decodeMail(href) {
  const [to, query] = href.split("?");
  const params = Object.fromEntries(query.split("&").map((pair) => { const at = pair.indexOf("="); return [pair.slice(0, at), decodeURIComponent(pair.slice(at + 1))]; }));
  return { to, subject: params.subject, body: (params.body ?? "").replace(/\r\n/g, "\n") };
}
async function tabTo(page, testId, limit = 80) {
  for (let i = 1; i <= limit; i++) {
    await page.keyboard.press("Tab");
    if (await page.evaluate((t) => document.activeElement?.getAttribute("data-testid") === t, testId)) return i;
  }
  return 0;
}
const backups = `/websites/sites/${bakery.account_id}/backups`;
const dialog = "[data-testid=ask-restore-dialog]";

// ---- A: each contact combination, a customer at 390 px ----------------------

for (const [variant, contact] of Object.entries(contacts)) {
  const tag = `customer 390, contact ${variant}`;
  const w = world(customerSession, contact);
  const { context, page } = await open(w, 390, backups, "snapshots-table");
  const name = contact?.name ?? "";
  const asks = page.getByTestId("ask-restore");
  check(`${tag}: every backup has the ask (2 backups)`, (await asks.count()) === 2, String(await asks.count()));
  check(`${tag}: no Restore button for a customer`, (await page.getByTestId("restore-snapshot").count()) === 0);
  const askText = (await asks.first().evaluate((el) => el.textContent ?? "")).replace(/\s+/g, " ").trim();
  const who = name || "your host";
  check(`${tag}: the ask reads "Ask ${who} to restore this"`, askText.startsWith(`Ask ${who} to restore this`), askText);
  const hostOnly = await text(page, "backups-host-only");
  check(`${tag}: the line names who can restore`, hostOnly === `Only ${name ? `${name} (your host)` : "your host"} can restore a backup or run one now.`, hostOnly);
  if (variant === "all" || variant === "nothing") await shot(page, `backups-list-${variant}-390`);
  const rowWhen = await page.getByTestId("snapshot-row").first().locator("td").first().locator("div").first().evaluate((el) => el.firstChild?.textContent ?? "");
  await asks.first().click();
  await page.locator(dialog).waitFor();
  await settled(page);
  const title = (await page.locator(`${dialog} h2`).first().textContent()).trim();
  check(`${tag}: the dialog's title names the host`, title === `Ask ${who} to restore this backup`, title);
  const intro = await text(page, "ask-restore-intro");
  check(`${tag}: it says it restores nothing by itself`, intro.includes("This does not restore anything by itself."), intro);
  check(`${tag}: it says a restore replaces the current files and databases, and the host may ask to confirm`, intro.includes("A restore replaces the website's current files and databases with the ones in the backup") && intro.includes("may ask you to confirm first"), intro);
  check(`${tag}: it shows the website`, (await text(page, "ask-restore-domain")) === "bakery.example.com");
  const when = await text(page, "ask-restore-when");
  check(`${tag}: it shows the backup's time as the list shows it`, when === rowWhen.trim() && when.length > 0, `${when} | ${rowWhen}`);
  const technical = await page.locator(`${dialog} details:not([data-testid=ask-restore-whole])`).evaluate((el) => el.textContent ?? "");
  check(`${tag}: the backup's id is under Technical details`, technical.includes(`backup id: ${newest.id}`), technical);
  const whole = await page.getByTestId("ask-restore-text").evaluate((el) => el.textContent ?? "");
  check(`${tag}: the request has the website, the time, the login and the id`, whole.includes("Please restore my website bakery.example.com from the backup of " + when) && whole.includes("Customer login: bakery") && whole.includes(`Backup id: ${newest.id}`), whole.slice(0, 120));
  check(`${tag}: the request greets the host by name when set`, whole.startsWith(name ? `Hello ${name},` : "Hello,"));
  const email = page.getByTestId("ask-restore-email");
  const hasEmail = Boolean(contact?.email);
  check(`${tag}: "Open in your email program" ${hasEmail ? "is there" : "is not there"}`, (await email.count()) === (hasEmail ? 1 : 0));
  if (hasEmail) {
    const mail = decodeMail(await email.getAttribute("href"));
    check(`${tag}: the email goes to the support address, subject names the website`, mail.to === "mailto:support@example.com" && mail.subject === "Please restore bakery.example.com from a backup", `${mail.to} ${mail.subject}`);
    check(`${tag}: the email's body is the request`, mail.body === whole);
  }
  const pageLink = page.getByTestId("ask-restore-url");
  check(`${tag}: support page link ${contact?.url ? "is there, new tab, noopener noreferrer" : "is not there"}`, contact?.url
    ? JSON.stringify(await attrs(pageLink)) === JSON.stringify({ href: "https://example.com/support", target: "_blank", rel: "noopener noreferrer" }) : (await pageLink.count()) === 0);
  const phoneLink = page.getByTestId("ask-restore-phone");
  check(`${tag}: phone ${contact?.phone ? "is a tel: link" : "is not there"}`, contact?.phone ? (await phoneLink.getAttribute("href")) === "tel:+15550100199" : (await phoneLink.count()) === 0);
  check(`${tag}: Copy the request is always there`, (await page.getByTestId("ask-restore-copy").count()) === 1);
  const reach = Boolean(contact && (contact.email || contact.url || contact.phone));
  const none = page.getByTestId("ask-restore-no-contact");
  check(`${tag}: ${reach ? "no" : "a"} line about sending it to whoever gave the login`, (await none.count()) === (reach ? 0 : 1));
  if (!reach) {
    const line = await text(page, "ask-restore-no-contact");
    check(`${tag}: it says to copy it and send it to the person or company that gave this login`, line.includes("Copy the request and send it to") && line.includes("the person or company that gave you this login"), line);
  }
  check(`${tag}: no page overflow`, await noOverflow(page));
  await inside(page, tag, dialog, "the dialog");
  await page.getByTestId("ask-restore-whole").locator("summary").click();
  await inside(page, tag, dialog, "the dialog with the whole request open");
  await page.getByTestId("ask-restore-whole").locator("summary").click();
  await dialogShot(page, `ask-${variant}-390`);
  check(`${tag}: nothing but reads was sent`, w.sent.length === 0, JSON.stringify(w.sent));
  check(`${tag}: every request had a stand-in answer`, w.unanswered.length === 0, w.unanswered.join(", "));
  await context.close();
}

// ---- B: the note, the link, the cap and Copy (390 and 1440) -----------------

for (const width of [390, 1440]) {
  const tag = `customer ${width}, note and copy`;
  const w = world(customerSession, contacts.all);
  const { context, page } = await open(w, width, backups, "snapshots-table");
  await page.getByTestId("ask-restore").first().click();
  await page.locator(dialog).waitFor();
  const note = "Images gone & menu broken? See #main\nसाइट टूट गई — 店が壊れた";
  await page.getByTestId("ask-restore-note").fill(note);
  const href = await page.getByTestId("ask-restore-email").getAttribute("href");
  const mail = decodeMail(href);
  check(`${tag}: the note with & ? # a line break and non-Latin text survives in the email`, mail.body.includes(`What went wrong:\n${note}\n`), mail.body.slice(0, 200));
  check(`${tag}: the link has one ? and one & (the note's are escaped)`, href.split("?").length === 2 && href.split("&").length === 2 && !href.includes("#"));
  check(`${tag}: the link is well under 2,000 characters`, href.length < 1900, String(href.length));
  check(`${tag}: no cut notice for a short note`, (await page.getByTestId("ask-restore-cut").count()) === 0);
  await page.getByTestId("ask-restore-copy").click();
  await page.getByTestId("ask-restore-copied").filter({ hasText: "copied" }).waitFor({ timeout: 5000 });
  const clip = await page.evaluate(() => navigator.clipboard.readText());
  const whole = await page.getByTestId("ask-restore-text").evaluate((el) => el.textContent ?? "");
  check(`${tag}: Copy puts the same request on the clipboard`, clip === whole && clip === mail.body, clip.slice(0, 80));
  const said = await text(page, "ask-restore-copied");
  check(`${tag}: Copy is announced in a status region`, said === "The request is copied. Paste it into an email, a support page or a chat." && (await page.getByTestId("ask-restore-copied").getAttribute("role")) === "status", said);
  if (width === 1440) await dialogShot(page, "ask-note-copied-1440");
  // A very long note: cut, and said so.
  await page.getByTestId("ask-restore-note").fill("Ça ne marche plus. ".repeat(80));
  const cut = await text(page, "ask-restore-cut");
  check(`${tag}: a very long note is cut and the dialog says so`, /longer than 1,000 letters, so the request keeps the first 1,000\./.test(cut) && /The email has room for the first [\d,]+ letters of your note\. Copy the request to send all of it\./.test(cut), cut);
  const longHref = await page.getByTestId("ask-restore-email").getAttribute("href");
  check(`${tag}: with the long note the link still stays under 1,800 characters`, longHref.length <= 1800, String(longHref.length));
  const longWhole = await page.getByTestId("ask-restore-text").evaluate((el) => el.textContent ?? "");
  const kept = longWhole.match(/What went wrong:\n([^\n]*)\n/)[1];
  check(`${tag}: the request keeps 1,000 letters of the note`, Array.from(kept).length === 1000, String(Array.from(kept).length));
  check(`${tag}: the note's hint and the cut notice describe the field`, (await page.getByTestId("ask-restore-note").getAttribute("aria-describedby")).split(" ").length === 2);
  check(`${tag}: no page overflow`, await noOverflow(page));
  await inside(page, tag, dialog, "the dialog");
  await dialogShot(page, `ask-long-note-${width}`);
  check(`${tag}: nothing but reads was sent`, w.sent.length === 0, JSON.stringify(w.sent));
  await context.close();
}

// ---- C: keyboard only, the whole ask ----------------------------------------

for (const width of [390, 1440]) {
  const tag = `customer ${width}, keyboard only`;
  const w = world(customerSession, contacts.all);
  const { context, page } = await open(w, width, backups, "snapshots-table");
  const presses = await tabTo(page, "ask-restore");
  check(`${tag}: Tab reaches the first ask (${presses} presses)`, presses > 0);
  await page.keyboard.press("Enter");
  await page.locator(dialog).waitFor();
  await settled(page);
  check(`${tag}: focus moves into the dialog`, await page.evaluate((sel) => document.querySelector(sel)?.contains(document.activeElement) ?? false, dialog));
  const startsAt = await page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? document.activeElement?.tagName);
  check(`${tag}: focus starts in the note, the first field (${startsAt})`, startsAt === "ask-restore-note");
  await page.keyboard.type("The shop page is blank & slow?");
  check(`${tag}: Tab reaches "Open in your email program"`, (await tabTo(page, "ask-restore-email", 20)) > 0);
  check(`${tag}: then Copy the request`, (await tabTo(page, "ask-restore-copy", 5)) > 0);
  await page.keyboard.press("Enter");
  await page.getByTestId("ask-restore-copied").filter({ hasText: "copied" }).waitFor({ timeout: 5000 });
  const clip = await page.evaluate(() => navigator.clipboard.readText());
  check(`${tag}: Enter on Copy copies the request with the typed note`, clip.includes("What went wrong:\nThe shop page is blank & slow?\n"), clip.slice(0, 160));
  check(`${tag}: Tab reaches the support page and the phone`, (await tabTo(page, "ask-restore-url", 10)) > 0 && (await tabTo(page, "ask-restore-phone", 5)) > 0);
  await page.keyboard.press("Escape");
  await page.locator(dialog).waitFor({ state: "detached", timeout: 5000 }).catch(() => {});
  check(`${tag}: Escape closes the dialog`, (await page.locator(dialog).count()) === 0);
  check(`${tag}: focus returns to the ask`, await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "ask-restore"));
  check(`${tag}: nothing but reads was sent`, w.sent.length === 0, JSON.stringify(w.sent));
  if (width === 1440) { await page.getByTestId("ask-restore").first().click(); await page.locator(dialog).waitFor(); await dialogShot(page, "ask-all-1440"); }
  await context.close();
}

// ---- D: an admin sees Restore and no ask; an admin viewing as a customer sees the ask

for (const width of [390, 1440]) {
  {
    const w = world(adminSession, contacts.all);
    const { context, page } = await open(w, width, backups, "snapshots-table");
    check(`admin ${width}: Restore on each backup`, (await page.getByTestId("restore-snapshot").count()) === 2);
    check(`admin ${width}: no ask`, (await page.getByTestId("ask-restore").count()) === 0);
    check(`admin ${width}: no "only your host" line`, (await page.getByTestId("backups-host-only").count()) === 0);
    check(`admin ${width}: no page overflow`, await noOverflow(page));
    if (width === 1440) await shot(page, "admin-backups-1440");
    await context.close();
  }
  {
    const w = world(viewAsSession, contacts.all);
    const { context, page } = await open(w, width, backups, "snapshots-table");
    check(`viewing as ${width}: the ask on each backup`, (await page.getByTestId("ask-restore").count()) === 2);
    check(`viewing as ${width}: no Restore`, (await page.getByTestId("restore-snapshot").count()) === 0);
    await page.getByTestId("ask-restore").first().click();
    await page.locator(dialog).waitFor();
    const whole = await page.getByTestId("ask-restore-text").evaluate((el) => el.textContent ?? "");
    check(`viewing as ${width}: the request names the customer's login, not the admin's`, whole.includes("Customer login: bakery") && !whole.includes("Customer login: admin"));
    check(`viewing as ${width}: nothing but reads was sent`, w.sent.length === 0, JSON.stringify(w.sent));
    if (width === 390) await dialogShot(page, "viewing-as-ask-390");
    await context.close();
  }
}

// ---- E: the sentences, with a name and without one ---------------------------

for (const [label, contact, host] of [["name set", contacts.all, "HostLelo (your host)"], ["no name", contacts.nothing, "your host"], ["read failed", null, "your host"]]) {
  for (const width of [390]) {
    const tag = `customer ${width}, ${label}`;
    {
      const w = world(customerSession, contact, { backups: "not-configured" });
      const { context, page } = await open(w, width, backups, "backups-not-configured-next");
      const line = await text(page, "backups-not-configured-next");
      check(`${tag}: Backups not set up: "Only ${host} can set up backup storage."`, line === `This website is not backed up until it is. Only ${host} can set up backup storage.`, line);
      if (label === "name set") await shot(page, "named-backups-not-set-up-390");
      await context.close();
    }
    {
      const w = world(customerSession, contact);
      const { context, page } = await open(w, width, `/websites/sites/${shop.account_id}/domains`, "domains-not-live");
      const line = await page.getByTestId("domains-not-live").evaluate((el) => el.textContent ?? "");
      check(`${tag}: Domains of a suspended website name ${host}`, line.includes(`This website was suspended by ${host}. Only ${host} can resume it.`), line);
      const https = await page.getByTestId("always-https-section").evaluate((el) => el.textContent ?? "").catch(() => "");
      check(`${tag}: Always use HTTPS is shown and says the same`, https.includes(`suspended by ${host}`), https.slice(0, 200));
      check(`${tag}: no page overflow (Domains)`, await noOverflow(page));
      if (label === "name set") await shot(page, "named-domains-suspended-390");
      await context.close();
    }
    {
      const w = world(customerSession, contact);
      const { context, page } = await open(w, width, `/websites/sites/${shop.account_id}/cron`, "cron-suspended");
      const line = await text(page, "cron-suspended");
      check(`${tag}: Cron jobs of a suspended website: "Only ${host} can resume it."`, line.endsWith(`Only ${host} can resume it.`), line);
      await context.close();
    }
    {
      const w = world(customerSession, contact, { sites: {} });
      const { context, page } = await open(w, width, "/websites", "websites-empty");
      const line = await text(page, "websites-empty");
      check(`${tag}: no websites: "Only ${host} can add a website to your login. Contact ${host}."`, line.includes(`Only ${host} can add a website to your login. Contact ${host}.`), line);
      if (label === "name set") await shot(page, "named-websites-empty-390");
      await context.close();
    }
  }
}

// ---- F: the same name on Home, the website's page and the phpMyAdmin note -----
// (wired at integration: shell/use-home.ts, shell/CustomerHome.tsx,
// WebsiteLayout.tsx, components/panel-trust-note.tsx)

for (const [label, contact, host, Host] of [["name set", contacts.all, "HostLelo (your host)", "HostLelo (your host)"], ["no name", contacts.nothing, "your host", "Your host"], ["read failed", null, "your host", "Your host"]]) {
  const tag = `customer 390, ${label}`;
  {
    const w = world(customerSession, contact, { sites: {} });
    const { context, page } = await open(w, 390, "/", "customer-no-websites");
    const line = await text(page, "customer-no-websites");
    check(`${tag}: Home with no websites: "${Host} has not given this login a website yet."`, line.includes(`${Host} has not given this login a website yet.`), line);
    const help = await page.getByTestId("customer-home-help").first().evaluate((el) => el.textContent ?? "");
    check(`${tag}: Home's help line: "Expecting a website here? Contact ${host}."`, help.includes(`Expecting a website here? Contact ${host}.`), help.slice(0, 200));
    check(`${tag}: no page overflow (Home, no websites)`, await noOverflow(page));
    if (label === "name set") await shot(page, "named-home-no-websites-390");
    await context.close();
  }
  {
    const w = world(customerSession, contact);
    const { context, page } = await open(w, 390, "/", "customer-home");
    await page.getByText("shop.example.com is suspended").first().waitFor({ timeout: 10000 });
    const home = await page.getByTestId("customer-home").evaluate((el) => el.textContent ?? "");
    check(`${tag}: Home, a suspended website: "Only ${host} can resume this website."`, home.includes(`Only ${host} can resume this website.`), home.slice(0, 300));
    check(`${tag}: no page overflow (Home)`, await noOverflow(page));
    if (label === "name set") await shot(page, "named-home-suspended-390");
    await context.close();
  }
  {
    const w = world(customerSession, contact);
    const { context, page } = await open(w, 390, `/websites/sites/${shop.account_id}`, "health-host");
    const line = await text(page, "health-host");
    check(`${tag}: the website's Overview: "Only ${host} can resume it."`, line === `Only ${host} can resume it.`, line);
    check(`${tag}: no page overflow (Overview)`, await noOverflow(page));
    if (label === "name set") await shot(page, "named-overview-suspended-390");
    await context.close();
  }
  {
    const w = world(customerSession, contact);
    const { context, page } = await open(w, 390, `/websites/sites/${bakery.account_id}/settings`, "site-settings-none");
    const line = await text(page, "site-settings-none");
    check(`${tag}: the website's Settings by its address: "Only ${host} can change the PHP version, suspend or delete this website."`, line === `Only ${host} can change the PHP version, suspend or delete this website.`, line);
    await context.close();
  }
  {
    const w = world(customerSession, contact, { passkey: { available: false, address: "https://panel.example.com:8443" } });
    const { context, page } = await open(w, 390, `/websites/sites/${bakery.account_id}/databases`, "database-row");
    await page.getByText("About phpMyAdmin").click();
    await page.getByTestId("phpmyadmin-trust").waitFor({ timeout: 10000 });
    const note = await text(page, "phpmyadmin-trust");
    check(`${tag}: the phpMyAdmin note: "Ask ${host} to give the panel a certificate browsers trust."`, note.includes(`Ask ${host} to give the panel a certificate browsers trust.`), note.slice(0, 300));
    check(`${tag}: the note sends a customer to no admin page`, (await page.getByTestId("phpmyadmin-trust-get-started").count()) === 0);
    check(`${tag}: no page overflow (Databases)`, await noOverflow(page));
    if (label === "name set") await shot(page, "named-phpmyadmin-note-390");
    await context.close();
  }
}
{
  // An admin's own words are unchanged by a name: no "your host" for the admin.
  const w = world(adminSession, contacts.all, { passkey: { available: false, address: "https://panel.example.com:8443" } });
  const { context, page } = await open(w, 1440, `/websites/sites/${bakery.account_id}/databases`, "database-row");
  await page.getByText("About phpMyAdmin").click();
  await page.getByTestId("phpmyadmin-trust").waitFor({ timeout: 10000 });
  const note = await text(page, "phpmyadmin-trust");
  check("admin 1440: the phpMyAdmin note keeps the admin's step and names no host", note.includes("Get started's step") && !note.includes("your host") && !note.includes("HostLelo"), note.slice(0, 300));
  await context.close();
}

await browser.close();
for (const e of errors) console.log(`NOTE  ${e}`);
check("no page errors or unexpected console errors", errors.length === 0, String(errors.length));
console.log(`\n${pass} PASS, ${fail} FAIL`);
process.exit(fail === 0 ? 0 : 1);
