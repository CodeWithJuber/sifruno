// Browser proof for unit u03-your-host (batch ux-daily-tools): the admin
// sets the host's name and contact on Settings, Your business (form, live
// preview, Save, a refused field, a stale save); a customer sees it on Home
// without a click and at the foot of its menu from every page; nothing set,
// a stored address that is not https, and a read that fails leave nothing
// broken; an admin viewing as a customer sees what the customer sees and no
// form. 390 px (a touch phone) and 1440 px.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/host-contact.ts, websites-api.ts, auth-api.ts, api.ts). No
// panel server, no root broker and no dev VM are involved. Nothing here is a
// secret: the session's CSRF value is 43 letters "c" and is printed as
// [redacted]; names are example.com.
//
//   node host-contact-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node host-contact-proof.mjs <origin> <out-dir> <customer-routes.json>");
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

const now = new Date("2026-12-11T10:00:00Z");
const gib = 1024 ** 3;
const id = (letter) => letter.repeat(32);
const website = (letter, domain) => ({
  account_id: id(letter), username: `site${letter}`, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false },
  aliases: [], redirect_count: 0,
});
const bakery = website("a", "bakery.example.com");
const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const viewingSession = session({ username: "admin", role: "admin", view_as: "alice", routes: customerRoutes });
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };
const problem = (status, detail, extra = {}) => ({ $schema: "http://127.0.0.1:8080/ErrorModel.json", title: "Error", status, detail, ...extra });
const budget = { month: "2026-12", cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 0, remaining_usd_micros: 10000000, approval_required: true, over_cap: false, reconciliation_required: false };

const empty = { name: "", email: "", phone: "", url: "", revision: 0 };
const hostLelo = { name: "HostLelo", email: "support@example.com", phone: "+1 (555) 010-0199", url: "https://example.com/support", revision: 1 };
const typed = { name: " HostLelo ", email: "support@example.com", phone: "+1 (555) 010-0199", url: "https://example.com/support" };

// A scenario is the server's state and how it answers. sent collects every
// change the page sent.
function scenario(name, change = {}) {
  return { name, who: adminSession, contact: { ...empty }, save: "ok", read: "ok", reads: 0, sent: [], ...change };
}

function answer(s) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (method !== "GET" && method !== "HEAD") s.sent.push({ method, path: url.pathname, body: request.postData() ? JSON.parse(request.postData()) : undefined, csrf: request.headers()["x-csrf-token"] === csrf ? "[redacted]" : request.headers()["x-csrf-token"] ?? "" });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, s.who);
    const limited = s.who.role === "customer" || Boolean(s.who.view_as);
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/host-contact" && method === "GET") {
      s.reads += 1;
      if (s.read === "fail") return json(503, problem(503, "The host's details could not be read: the file that keeps them is damaged."), "application/problem+json");
      return json(200, { $schema: "http://127.0.0.1:8080/HostContact.json", ...s.contact });
    }
    if (url.pathname === "/api/v1/host-contact" && method === "POST") {
      const body = JSON.parse(request.postData() ?? "{}");
      if (s.save === "stale") {
        // Someone else saved meanwhile: the next read returns their record.
        s.contact = { name: "Someone Else Hosting", email: "help@example.net", phone: "", url: "", revision: s.contact.revision + 1 };
        return json(409, problem(409, "Someone saved the host's details after this page loaded them, so nothing was changed. Reload to see what is saved now, then make your change again."), "application/problem+json");
      }
      if (s.save === "refuse-email") {
        return json(422, problem(422, "The support email must be one email address, such as support@example.com. Nothing was saved. Correct it, then save again.", { errors: [{ message: "hostcontact: email must be one email address", location: "body.email" }] }), "application/problem+json");
      }
      if (body.expected_revision !== s.contact.revision) return json(409, problem(409, "stale"), "application/problem+json");
      s.contact = { name: body.name, email: body.email, phone: body.phone, url: body.url, revision: s.contact.revision + 1 };
      return json(200, { $schema: "http://127.0.0.1:8080/HostContact.json", ...s.contact });
    }
    if (url.pathname === "/api/v1/budget") return json(200, budget);
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites") return json(200, { sites: [bakery] });
    if (url.pathname === `/api/v1/websites/sites/${bakery.account_id}`) return json(200, { ...bakery, php_versions: ["8.2", "8.3"] });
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
// Nothing inside box may stick out of it sideways (a dialog, the phone's
// menu sheet, the preview card): the page's width does not see that.
const outside = (page, selector) => page.evaluate((sel) => {
  const box = document.querySelector(sel);
  if (!box) return undefined;
  const b = box.getBoundingClientRect();
  const out = [];
  for (const el of box.querySelectorAll("*")) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    if (r.right > b.right + 1 || r.left < b.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} of ${Math.round(b.left)}..${Math.round(b.right)}`);
  }
  return out.slice(0, 4);
}, selector);
const inside = async (page, tag, selector, label) => {
  const out = await outside(page, selector);
  check(`${tag}: nothing sticks out of ${label} sideways`, Array.isArray(out) && out.length === 0, out === undefined ? "not found" : out.join("; "));
};
const shot = async (page, name) => { await settled(page); await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true }); };
const bodyText = (page) => page.evaluate(() => document.body.textContent ?? "");
const attrs = (locator) => locator.evaluate((a) => ({ href: a.getAttribute("href"), target: a.getAttribute("target"), rel: a.getAttribute("rel"), text: a.textContent }));
const posts = (s) => s.sent.filter((r) => r.path === "/api/v1/host-contact");

// Tab until the element with testId has focus; the count says how far.
async function tabTo(page, testId, limit = 80) {
  for (let i = 1; i <= limit; i++) {
    await page.keyboard.press("Tab");
    if (await page.evaluate((t) => document.activeElement?.getAttribute("data-testid") === t, testId)) return i;
  }
  return 0;
}

// ---- A: the admin, nothing set; fills the form by keyboard and saves ----------------

for (const width of [390, 1440]) {
  const tag = `admin ${width}`;
  const s = scenario(`admin-${width}`);
  const { context, page } = await open(s, width, "/settings", "your-business-form");
  check(`${tag}: Settings opens with "Your business" first`, (await page.locator("h2").first().textContent()) === "Your business");
  check(`${tag}: not set, it says customers see "your host" without a name or contact`, (await page.getByTestId("your-business-not-set").textContent()).includes("customers see “your host”, without a name or contact"));
  check(`${tag}: it says where customers see it`, (await page.getByTestId("your-business").textContent()).includes("on their Home and at the foot of their menu, on every page"));
  check(`${tag}: the empty preview says "your host"`, (await page.getByTestId("your-business-preview-empty").textContent()).includes("“your host”"));
  check(`${tag}: no "undefined" on the page`, !(await bodyText(page)).includes("undefined"));
  check(`${tag}: no page overflow (empty)`, await noOverflow(page));
  await inside(page, tag, "[data-testid=your-business-preview]", "the preview");
  await shot(page, `settings-empty-${width}`);

  // Keyboard only: Tab to the first field, type, Tab on, Enter to save.
  await page.evaluate(() => document.activeElement instanceof HTMLElement && document.activeElement.blur());
  await page.locator("#page-title").focus().catch(() => {});
  const tabs = await tabTo(page, "your-business-name");
  check(`${tag}: Tab reaches Business name (${tabs} presses)`, tabs > 0);
  await page.keyboard.type(typed.name);
  for (const field of ["email", "phone", "url"]) {
    // Tab past the field's hint: the next stop is the next input.
    await page.keyboard.press("Tab");
    const at = await page.evaluate(() => document.activeElement?.getAttribute("data-testid"));
    check(`${tag}: Tab moves to ${field}`, at === `your-business-${field}`, at ?? "");
    await page.keyboard.type(typed[field]);
  }
  const previewName = await page.getByTestId("your-business-preview-lines-name").textContent();
  check(`${tag}: the preview shows the name as it is typed, trimmed`, previewName === "HostLelo", previewName);
  const previewUrl = await attrs(page.getByTestId("your-business-preview-lines-url"));
  check(`${tag}: the preview's support page opens in a new tab, noopener noreferrer`, previewUrl.href === "https://example.com/support" && previewUrl.target === "_blank" && previewUrl.rel === "noopener noreferrer", JSON.stringify(previewUrl));
  check(`${tag}: before saving it says "Not saved yet."`, (await page.getByTestId("your-business-status").textContent()) === "Not saved yet.");
  if (width === 390) await shot(page, `settings-filled-preview-${width}`);
  await page.keyboard.press("Enter");
  await page.getByTestId("your-business-status").filter({ hasText: "Saved." }).waitFor({ timeout: 10000 });
  const sent = posts(s);
  check(`${tag}: one save was sent`, sent.length === 1, String(sent.length));
  check(`${tag}: the save is POST /api/v1/host-contact with the trimmed values and expected_revision 0, as HostContactBody takes`,
    JSON.stringify(sent[0]?.body) === JSON.stringify({ name: "HostLelo", email: "support@example.com", phone: "+1 (555) 010-0199", url: "https://example.com/support", expected_revision: 0 }), JSON.stringify(sent[0]?.body));
  check(`${tag}: the save carries the session's CSRF header`, sent[0]?.csrf === "[redacted]");
  console.log(`      sent: ${JSON.stringify(sent[0])}`);
  const status = await page.getByTestId("your-business-status").textContent();
  check(`${tag}: it says it saved, naming the host as customers see it`, status === "Saved. Customers now see HostLelo (your host) and how to reach you.", status);
  check(`${tag}: the "not set" line is gone`, (await page.getByTestId("your-business-not-set").count()) === 0);
  check(`${tag}: the form shows the saved, trimmed name`, (await page.getByTestId("your-business-name").inputValue()) === "HostLelo");
  check(`${tag}: no page overflow (saved)`, await noOverflow(page));
  await inside(page, tag, "[data-testid=your-business-preview]", "the preview");
  await inside(page, tag, "[data-testid=your-business-form]", "the form");
  await shot(page, `settings-saved-${width}`);
  await context.close();
}

// ---- B: a refused field, by the panel and by the server ------------------------------

{
  const tag = "refused 390";
  const s = scenario("refused-390", { contact: { ...hostLelo } });
  const { context, page } = await open(s, 390, "/settings", "your-business-form");
  const url = page.getByTestId("your-business-url");
  await url.fill("http://example.com/support");
  await url.blur();
  const why = await page.getByTestId("your-business-url-error").textContent();
  check(`${tag}: an http:// address is refused when the field is left, saying why`, why.includes("The support page must be a whole https:// address"), why);
  check(`${tag}: the field is marked invalid`, (await url.getAttribute("aria-invalid")) === "true");
  check(`${tag}: the preview leaves the address out (no link)`, (await page.getByTestId("your-business-preview-lines-url").count()) === 0);
  await page.getByTestId("your-business-save").click();
  check(`${tag}: Save sends nothing while a field is refused`, posts(s).length === 0);
  check(`${tag}: Save moves focus to the refused field`, await url.evaluate((el) => el === document.activeElement));
  await page.getByTestId("your-business-name").fill("Host\u0007Lelo");
  await page.getByTestId("your-business-name").blur();
  check(`${tag}: a control character is refused`, (await page.getByTestId("your-business-name-error").textContent()).includes("control character"));
  await page.getByTestId("your-business-name").fill("a".repeat(81));
  check(`${tag}: a name of 81 bytes is refused`, (await page.getByTestId("your-business-name-error").textContent()).includes("longer than 80 bytes"));
  await page.getByTestId("your-business-name").fill("a".repeat(80));
  check(`${tag}: a name of 80 bytes is taken`, (await page.getByTestId("your-business-name-error").count()) === 0);
  check(`${tag}: no page overflow`, await noOverflow(page));
  await inside(page, tag, "[data-testid=your-business-form]", "the form");
  await shot(page, "settings-refused-390");
  // The server's own refusal lands on its field.
  await page.getByTestId("your-business-name").fill("HostLelo");
  await url.fill("https://example.com/support");
  s.save = "refuse-email";
  await page.getByTestId("your-business-save").click();
  await page.getByTestId("your-business-email-error").waitFor({ timeout: 10000 });
  const serverWhy = await page.getByTestId("your-business-email-error").textContent();
  check(`${tag}: the server's refusal shows under the field it names`, serverWhy.includes("The support email must be one email address"), serverWhy);
  // The page moves focus in the frame after the refusal shows, so wait for it.
  check(`${tag}: focus goes to that field`, await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "your-business-email", undefined, { timeout: 2000 }).then(() => true, () => false));
  await context.close();
}

// ---- C: a stale save offers what is saved now -----------------------------------------

{
  const tag = "stale 390";
  const s = scenario("stale-390", { contact: { ...hostLelo }, save: "stale" });
  const { context, page } = await open(s, 390, "/settings", "your-business-form");
  await page.getByTestId("your-business-phone").fill("+1 555 010 0200");
  await page.getByTestId("your-business-save").click();
  await page.getByTestId("your-business-save-problem").waitFor({ timeout: 10000 });
  const text = await page.getByTestId("your-business-save-problem").textContent();
  check(`${tag}: it says nothing was changed because someone saved first`, text.includes("Your business details were not saved") && text.includes("Someone saved these details after this page loaded them, so nothing was changed."), text);
  check(`${tag}: it offers "Load what is saved now"`, (await page.getByTestId("your-business-load-saved").count()) === 1);
  check(`${tag}: it warns that loading replaces what was typed`, (await page.getByTestId("your-business-stale-hint").count()) === 1);
  check(`${tag}: what was typed is still there`, (await page.getByTestId("your-business-phone").inputValue()) === "+1 555 010 0200");
  check(`${tag}: no page overflow`, await noOverflow(page));
  await shot(page, "settings-stale-390");
  await page.getByTestId("your-business-load-saved").click();
  await page.waitForFunction(() => document.querySelector("[data-testid=your-business-name]")?.value === "Someone Else Hosting", undefined, { timeout: 10000 });
  check(`${tag}: after loading, the form holds the newer record`, (await page.getByTestId("your-business-email").inputValue()) === "help@example.net" && (await page.getByTestId("your-business-phone").inputValue()) === "");
  check(`${tag}: the problem is gone`, (await page.getByTestId("your-business-save-problem").count()) === 0);
  await context.close();
}

// ---- D: a customer with a contact set ------------------------------------------------

async function customerLinks(page, tag, prefix) {
  const name = await page.getByTestId(`${prefix}-name`).textContent();
  check(`${tag}: ${prefix} names the host`, name === "HostLelo", name);
  check(`${tag}: ${prefix}'s name is in <bdi translate=no>`, await page.getByTestId(`${prefix}-name`).locator("bdi[translate=no]").count() === 1);
  const email = await attrs(page.getByTestId(`${prefix}-email`));
  check(`${tag}: ${prefix} email is a mailto: link`, email.href === "mailto:support@example.com" && email.text.includes("support@example.com"), JSON.stringify(email));
  const phone = await attrs(page.getByTestId(`${prefix}-phone`));
  check(`${tag}: ${prefix} phone is a tel: link`, phone.href === "tel:+15550100199" && phone.text.includes("+1 (555) 010-0199"), JSON.stringify(phone));
  const url = await attrs(page.getByTestId(`${prefix}-url`));
  check(`${tag}: ${prefix} support page opens https in a new tab, noopener noreferrer`, url.href === "https://example.com/support" && url.target === "_blank" && url.rel === "noopener noreferrer", JSON.stringify(url));
}

for (const width of [390, 1440]) {
  const tag = `customer ${width}`;
  const s = scenario(`customer-${width}`, { who: customerSession, contact: { ...hostLelo } });
  const { context, page } = await open(s, width, "/", "customer-host");
  check(`${tag}: Home shows the host under "Your host" without a click`, await page.getByTestId("customer-host").isVisible());
  await customerLinks(page, tag, "customer-host");
  // Since ux-alerts a customer's sentences name the host; before, this line said "Contact your host."
  check(`${tag}: the help line names the host`, (await page.getByTestId("customer-home-help").textContent()).includes("Contact HostLelo (your host)."), await page.getByTestId("customer-home-help").textContent());
  check(`${tag}: the host was read once`, s.reads === 1, String(s.reads));
  check(`${tag}: no page overflow (Home)`, await noOverflow(page));
  await inside(page, tag, "[data-testid=customer-account]", "the At a glance column");
  await shot(page, `customer-home-${width}`);

  // Another page: the menu's foot names the host, one click away on a phone.
  // In the app, by the website's name on its card: no page load.
  await page.locator("[data-testid=customer-website] h3 a").first().click();
  await page.waitForFunction(() => location.pathname !== "/", undefined, { timeout: 10000 });
  // The website's page is drawn: its domain in its header.
  await page.getByTestId("website-domain").waitFor({ timeout: 15000 });
  const where = new URL(page.url()).pathname;
  let clicks = 0;
  if (width < 768) {
    check(`${tag}: on ${where} the menu is closed`, !(await page.getByTestId("sidebar-host-contact").isVisible().catch(() => false)));
    await page.getByRole("button", { name: "Menu" }).click(); clicks += 1;
    await page.getByTestId("sidebar-host-contact").waitFor({ state: "visible", timeout: 10000 });
  }
  check(`${tag}: on ${where} the host is at the menu's foot after ${clicks} click(s)`, await page.getByTestId("sidebar-host-contact").isVisible() && clicks <= 1);
  await customerLinks(page, `${tag} ${where}`, "sidebar-host");
  check(`${tag}: still one read after moving page`, s.reads === 1, String(s.reads));
  check(`${tag}: no page overflow (${where})`, await noOverflow(page));
  await inside(page, tag, "[data-testid=sidebar-host-contact]", "the menu's host block");
  await inside(page, tag, width < 768 ? "[data-mobile=true][data-slot=sidebar], [data-slot=sheet-content]" : "[data-slot=sidebar-inner]", width < 768 ? "the menu sheet" : "the sidebar");
  await shot(page, `customer-menu-host-${width}`);
  await context.close();
}

// ---- E: a stored address that is not https, nothing set, the read failing -------------

for (const width of [390, 1440]) {
  {
    const tag = `http address ${width}`;
    const s = scenario(`http-${width}`, { who: customerSession, contact: { ...hostLelo, url: "http://example.com/support" } });
    const { context, page } = await open(s, width, "/", "customer-host");
    check(`${tag}: Home shows the name and email`, (await page.getByTestId("customer-host-name").textContent()) === "HostLelo" && (await page.getByTestId("customer-host-email").count()) === 1);
    check(`${tag}: no support page link on Home`, (await page.getByTestId("customer-host-url").count()) === 0);
    check(`${tag}: no link anywhere to the http address`, (await page.locator('a[href^="http://example.com"]').count()) === 0);
    check(`${tag}: no support page link in the menu`, (await page.getByTestId("sidebar-host-url").count()) === 0);
    await context.close();
  }
  {
    const tag = `nothing set ${width}`;
    const s = scenario(`unset-${width}`, { who: customerSession });
    const { context, page } = await open(s, width, "/", "customer-home-help");
    await page.waitForFunction(() => document.querySelector("[data-testid=customer-website]"), undefined, { timeout: 10000 });
    check(`${tag}: the host was read`, s.reads === 1);
    check(`${tag}: no host lines on Home`, (await page.getByTestId("customer-host").count()) === 0);
    check(`${tag}: no host block in the menu`, (await page.getByTestId("sidebar-host-contact").count()) === 0);
    check(`${tag}: "Your host" keeps its words`, (await page.getByTestId("customer-home-help").textContent()).includes("Contact your host."));
    check(`${tag}: no "undefined" and no empty link`, !(await bodyText(page)).includes("undefined") && (await page.locator('a[href=""], a[href="mailto:"], a[href="tel:"]').count()) === 0);
    check(`${tag}: no page overflow`, await noOverflow(page));
    await shot(page, `customer-nothing-set-${width}`);
    await context.close();
  }
  {
    const tag = `read fails ${width}`;
    const s = scenario(`fails-${width}`, { who: customerSession, read: "fail" });
    const { context, page } = await open(s, width, "/", "customer-home-help");
    await page.waitForFunction(() => document.querySelector("[data-testid=customer-website]"), undefined, { timeout: 10000 });
    check(`${tag}: the host was asked`, s.reads === 1);
    const text = await bodyText(page);
    check(`${tag}: no error is shown to the customer`, !text.includes("could not be") && !text.includes("damaged") && (await page.locator("[role=alert]").count()) === 0, text.includes("damaged") ? "damaged shown" : "");
    check(`${tag}: no host lines, today's words`, (await page.getByTestId("customer-host").count()) === 0 && (await page.getByTestId("customer-home-help").textContent()).includes("Contact your host."));
    check(`${tag}: no page overflow`, await noOverflow(page));
    if (width === 390) await shot(page, `customer-read-fails-${width}`);
    await context.close();
  }
}

// ---- F: an admin viewing as a customer ------------------------------------------------

for (const width of [390, 1440]) {
  const tag = `viewing as ${width}`;
  const s = scenario(`viewas-${width}`, { who: viewingSession, contact: { ...hostLelo } });
  const { context, page } = await open(s, width, "/", "customer-host");
  await customerLinks(page, tag, "customer-host");
  if (width >= 768) await customerLinks(page, tag, "sidebar-host");
  await page.goto(`${base}/settings`);
  await page.locator("#page-title").waitFor();
  await page.getByTestId("admin-page-notice").waitFor({ timeout: 10000 }).catch(() => {});
  check(`${tag}: Settings shows no Your business form`, (await page.getByTestId("your-business").count()) === 0);
  check(`${tag}: nothing was sent`, s.sent.filter((r) => r.path === "/api/v1/host-contact").length === 0);
  if (width === 1440) await shot(page, `viewing-as-settings-${width}`);
  await context.close();
}

// ---- G: the admin's sidebar has no host block (Settings is the admin's place) ---------

{
  const s = scenario("admin-sidebar", { contact: { ...hostLelo } });
  const { context, page } = await open(s, 1440, "/settings", "your-business-form");
  check("admin 1440: the admin's menu has no host block", (await page.getByTestId("sidebar-host-contact").count()) === 0);
  await customerLinks(page, "admin 1440 preview", "your-business-preview-lines");
  await shot(page, "settings-filled-1440");
  await context.close();
}

await browser.close();
for (const e of errors) console.log(`ERROR ${e}`);
console.log(`\n${pass} PASS, ${fail} FAIL, ${errors.length} page errors`);
process.exit(fail || errors.length ? 1 : 0);
