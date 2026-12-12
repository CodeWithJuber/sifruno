// Browser proof for unit u02-customer-profile (batch ux-own-account): an
// admin keeps who each customer is (a name and a contact email) on the
// Customers page: New customer with and without them, the list showing them,
// Edit name and email (saved, refused, failed), the list filter and Ctrl+K
// finding a customer by name and by email, at 390 px (a touch phone) and
// 1440 px, by keyboard, with no horizontal scroll; and a customer's session
// (and an admin's view as one) asking for nothing the route table refuses.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/customers-api.ts, websites-api.ts, auth-api.ts). No panel
// server, no root broker and no dev VM are involved. Nothing here is a
// secret: the session token is 43 letters "c", the setup link's secret is
// 43 letters "s", ids are one repeated hex digit, addresses are example.com,
// example.net or example.org.
//
//   node customer-profile-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node customer-profile-proof.mjs <origin> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerClasses = ["customerOpen", "ownWebsite", "ownWebsites"];
const customerRoutes = Object.keys(table).filter((route) => customerClasses.includes(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;
const profileRoute = "POST /api/v1/session/customers/{username}/profile";

// ---- Synthetic data ---------------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const gib = 1024 ** 3;
const id = (digit) => digit.repeat(32);
const website = (digit, domain) => ({
  account_id: id(digit), username: `site${digit}`, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false },
  aliases: [], redirect_count: 0,
});
const bakery = website("a", "bakery.example.com");
const shop = website("b", "shop.example.com");
const studio = website("c", "studio.example.com");
const login = (username, websites, change = {}) => ({ username, name: "", email: "", websites, disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z", ...change });
const longName = "Kimberly-Ann Montgomery-Vandenberghe Catering and Events";
const longEmail = "kimberly-ann.montgomery-vandenberghe@catering-and-events.example.org";
const startLogins = () => [
  login("alice", [id("a")], { name: "Alice Baker", email: "owner@bakery.example.com" }),
  login("amal", [id("c")], { name: "أمل للتصميم", email: "hello@amal.example.net" }),
  login("bob", [id("b")]),
  login("kim", [id("c")], { name: longName, email: longEmail }),
  login("zoe", [id("b")], { name: "Zoë Okafor", email: "zoe@studio.example.net" }),
];
const secret = "s".repeat(43);
const expires = "2026-12-12T10:00:00Z";

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "alice", routes: customerRoutes });
const problem = (status, error, detail) => ({ type: "about:blank", title: "Error", status, detail, error });
const refusal = problem(403, "customer_not_allowed", "Your login cannot use this part of the panel.");
// The server's own words for its refusals (internal/operator/customer_admin.go).
const serverName = "Use at most 100 characters for the name, on one line, without tabs or other control characters.";
const serverEmail = "Enter one email address, such as name@example.com: at most 254 characters, with no spaces. Or leave it empty.";

// A scenario is the server's state plus how it answers. sent: what the page
// sent for each change; asked: every API request, for a customer's session.
function scenario(name, change = {}) {
  return { name, who: adminSession, sites: [bakery, shop, studio], logins: startLogins(), capacity: 500, create: "ok", profile: "ok", oldServer: false, sent: [], asked: [], ...change };
}

const trim = (value) => (typeof value === "string" ? value.trim() : "");
const shape = (s, l) => {
  if (!s.oldServer) return l;
  const { name, email, ...rest } = l;
  return rest;
};

function answer(s) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const key = routeOf(method, url.pathname);
    const access = key ? table[key] : undefined;
    s.asked.push({ method, path: url.pathname, key, access });
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: typeof body === "string" ? body : JSON.stringify(body) });
    const refuse = (status, error, detail) => json(status, problem(status, error, detail), "application/problem+json");
    if (method === "POST") s.sent.push({ method, path: url.pathname, body: request.postData() ? JSON.parse(request.postData()) : undefined, csrf: request.headers()["x-csrf-token"] });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, s.who);
    const limited = s.who.role === "customer" || Boolean(s.who.view_as);
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/host-contact" && method === "GET") return json(200, { name: "", email: "", phone: "", url: "", revision: 1 });
    if (url.pathname === "/api/v1/websites/sites") {
      const own = limited ? s.logins.find((l) => l.username === "alice").websites : undefined;
      return json(200, { sites: own ? s.sites.filter((site) => own.includes(site.account_id)) : s.sites });
    }
    if (url.pathname === "/api/v1/websites/php-versions") return json(200, { installed: ["8.2", "8.3"], installable: [], installing: "" });
    if (url.pathname === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [] });
    if (url.pathname === "/api/v1/session/customers" && method === "GET") return json(200, { items: s.logins.map((l) => shape(s, l)), capacity: s.capacity });
    if (url.pathname === "/api/v1/session/customers" && method === "POST") {
      const body = JSON.parse(request.postData() ?? "{}");
      if (s.create === "invalid_email") return refuse(422, "invalid_email", serverEmail);
      const made = login(body.username, [...body.websites].sort(), { name: trim(body.name), email: trim(body.email), setup: "pending", setup_expires_at: expires, created_at: now.toISOString() });
      s.logins = [...s.logins, made].sort((a, b) => a.username.localeCompare(b.username));
      return json(200, { ...made, setup_link: `https://panel.example.com:2083/setup#${secret}` });
    }
    const profile = /^\/api\/v1\/session\/customers\/([^/]+)\/profile$/.exec(url.pathname);
    if (profile && method === "POST") {
      const username = decodeURIComponent(profile[1]);
      if (s.profile === "network") return route.abort("failed");
      if (s.profile === "invalid_name") return refuse(422, "invalid_name", serverName);
      if (s.profile === "gone") return refuse(404, "customer_not_found", "That customer is not on the list.");
      if (s.profile === "down") return refuse(503, "operator_customers_unavailable", "");
      const found = s.logins.find((l) => l.username === username);
      if (!found) return refuse(404, "customer_not_found", "That customer is not on the list.");
      const body = JSON.parse(request.postData() ?? "{}");
      const next = { ...found, name: trim(body.name), email: trim(body.email) };
      s.logins = s.logins.map((l) => (l.username === username ? next : l));
      return json(200, next);
    }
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

async function open(s, width, path) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone, timezoneId: "UTC", locale: "en-GB" });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${s.name} ${width}: pageerror: ${e.message}`));
  page.on("console", (m) => {
    if (m.type() !== "error") return;
    if (/\b(401|403|404|409|422|503)\b/.test(m.text())) return;
    // The "network" scenario aborts the request on purpose.
    if (s.profile === "network" && /ERR_FAILED/.test(m.text())) return;
    errors.push(`${s.name} ${width}: console: ${m.text()}`);
  });
  const api = answer(s);
  await context.route(`${base}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith("/api/")) return api(route);
    const response = await route.fetch({ url: `${origin}${url.pathname}${url.search}` });
    return route.fulfill({ response });
  });
  await page.goto(`${base}${path}`);
  await page.locator("#page-title").waitFor({ timeout: 15000 });
  await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
// Nothing inside the open dialog may stick out of it sideways.
const outsideDialog = (page) => page.evaluate(() => {
  const d = document.querySelector('[data-testid="customer-dialog"]');
  if (!d) return undefined;
  const box = d.getBoundingClientRect();
  const out = [];
  for (const el of d.querySelectorAll("*")) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    if (r.right > box.right + 1 || r.left < box.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} of ${Math.round(box.left)}..${Math.round(box.right)}`);
  }
  return out.slice(0, 4);
});
const shots = [];
const shot = async (page, name) => {
  await settled(page);
  const out = await outsideDialog(page);
  if (out) check(`${name}: nothing sticks out of the dialog sideways`, out.length === 0, out.join("; "));
  check(`${name}: no horizontal scroll`, await noOverflow(page));
  await page.screenshot({ path: join(outDir, `${name}.png`) });
  shots.push(name);
};
const dialog = (page) => page.getByTestId("customer-dialog");
const row = (page, username) => page.locator(`[data-testid="login-row"][data-username="${username}"]`);
const text = async (locator) => ((await locator.textContent()) ?? "").replace(/\s+/g, " ").trim();
// Focus moves into an opened dialog a frame or two after it shows (more
// under the proof's fixed clock), as in the earlier Customers proofs.
const focusLands = (page, testId) => page.waitForFunction((t) => document.activeElement?.getAttribute("data-testid") === t, testId, { timeout: 5000 }).then(() => true, () => false);
const active = (page) => page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? document.activeElement?.tagName ?? "");
const posts = (s, path) => s.sent.filter((r) => r.path === path);
const createBody = (s) => posts(s, "/api/v1/session/customers");
const profileBody = (s, username) => posts(s, `/api/v1/session/customers/${username}/profile`);
const usernames = (page) => page.getByTestId("login-row").evaluateAll((rows) => rows.map((r) => r.getAttribute("data-username")));
const openMenuItem = async (page, username, testId) => {
  await row(page, username).getByTestId("login-actions").click();
  await page.getByTestId(testId).click();
};
const pick = (page, domain) => page.locator(`[data-testid=pick-website][data-domain="${domain}"]`).click();
const done = async (page) => {
  await page.getByTestId("hide-setup-link").click();
  await dialog(page).waitFor({ state: "detached" }).catch(() => {});
};

for (const width of [390, 1440]) {
  const phone = width < 768;

  // ---- (a) The list shows who each customer is -----------------------------------------
  {
    const s = scenario("a");
    const { context, page } = await open(s, width, "/customers");
    const tag = `(a) list ${width}`;
    await row(page, "alice").waitFor();
    check(`${tag}: every login is listed`, JSON.stringify(await usernames(page)) === JSON.stringify(["alice", "amal", "bob", "kim", "zoe"]), (await usernames(page)).join(","));
    const alice = row(page, "alice");
    check(`${tag}: alice's row names Alice Baker`, (await text(alice.getByTestId("login-person"))) === "Alice Baker");
    check(`${tag}: and her contact email`, (await text(alice.getByTestId("login-email"))) === "owner@bakery.example.com");
    const tags = await alice.evaluate((r) => ["login-name", "login-person", "login-email"].map((t) => { const el = r.querySelector(`[data-testid=${t}]`); return `${el.tagName.toLowerCase()}:${el.getAttribute("translate")}`; }));
    check(`${tag}: username, name and email each sit in <bdi translate="no">`, tags.every((t) => t === "bdi:no"), tags.join(" "));
    const boxes = await alice.evaluate((r) => ["login-name", "login-person", "login-email"].map((t) => { const b = r.querySelector(`[data-testid=${t}]`).getBoundingClientRect(); return { top: b.top, left: b.left, width: b.width, height: b.height }; }));
    check(`${tag}: the name is beside the username, on its line`, Math.abs(boxes[0].top - boxes[1].top) < 4 && boxes[1].left > boxes[0].left, JSON.stringify(boxes.slice(0, 2)));
    check(`${tag}: the email shows under them`, boxes[2].width > 0 && boxes[2].height > 0 && boxes[2].top > boxes[0].top);
    const bob = row(page, "bob");
    check(`${tag}: bob, with no name or email kept, shows neither`, (await bob.getByTestId("login-person").count()) === 0 && (await bob.getByTestId("login-email").count()) === 0 && (await text(bob.getByTestId("login-name"))) === "bob");
    check(`${tag}: a right-to-left name is kept whole`, (await text(row(page, "amal").getByTestId("login-person"))) === "أمل للتصميم");
    const kim = await row(page, "kim").evaluate((r) => { const box = r.getBoundingClientRect(); return ["login-person", "login-email"].every((t) => { const b = r.querySelector(`[data-testid=${t}]`).getBoundingClientRect(); return b.right <= box.right + 1 && b.left >= box.left - 1; }); });
    check(`${tag}: a long name and email wrap inside the row`, kim);
    // A customer's name never reaches the address or a link.
    const addresses = await page.evaluate(() => [...document.querySelectorAll("[href]")].map((a) => a.getAttribute("href")).join(" "));
    check(`${tag}: no link carries a name or an email`, !addresses.includes("Baker") && !addresses.includes("owner%40") && !addresses.includes("owner@"));
    await shot(page, `a-list-${width}`);
    await context.close();
  }

  // ---- (b) New customer with a name and an email --------------------------------------
  {
    const s = scenario("b");
    const { context, page } = await open(s, width, "/customers");
    const tag = `(b) new customer with name and email ${width}`;
    await page.getByTestId("new-login").click();
    await page.getByTestId("create-login").waitFor();
    const steps = await page.getByTestId("new-customer-steps").locator("li").evaluateAll((items) => items.map((i) => i.textContent.trim()));
    check(`${tag}: the steps are 1 Customer, 2 Websites, 3 Setup link`, steps.join("|") === "1Customer|2Websites|3Setup link", steps.join("|"));
    const headings = await dialog(page).locator("h3").evaluateAll((hs) => hs.map((h) => h.textContent.replace(/\s+/g, " ").trim()));
    check(`${tag}: step 1 is named Customer`, headings[0] === "1. Customer", headings.join(" | "));
    const labels = await dialog(page).locator("label[for]").evaluateAll((ls) => ls.filter((l) => l.offsetParent !== null).map((l) => l.textContent.trim()));
    check(`${tag}: it asks for Username, Name (optional) and Contact email (optional), each with a visible label`, ["Username", "Name (optional)", "Contact email (optional)"].every((l) => labels.includes(l)), labels.join(" | "));
    const hint = await text(page.locator("#new-customer-email-hint"));
    check(`${tag}: the email hint says it is for the admin's records and the panel sends no email`, hint === "Kept for your records. The panel never sends email to it.", hint);
    const described = await page.getByTestId("customer-email").getAttribute("aria-describedby");
    check(`${tag}: the email field is described by its hint`, described === "new-customer-email-hint");
    await page.getByTestId("login-username").fill("dana");
    await page.getByTestId("customer-name").fill("  Dana Smith ");
    await page.getByTestId("customer-email").fill(" dana@example.com ");
    await pick(page, "studio.example.com");
    if (phone) check(`${tag}: the name and email fields are 44 px tall on a touch screen`, (await page.getByTestId("customer-name").boundingBox()).height >= 44 && (await page.getByTestId("customer-email").boundingBox()).height >= 44);
    await shot(page, `b-new-filled-${width}`);
    await page.getByTestId("create-login-submit").click();
    await page.getByTestId("setup-link-panel").waitFor();
    const sent = createBody(s);
    check(`${tag}: the create sends the name and email trimmed, with the username and website`, sent.length === 1 && JSON.stringify(sent[0].body) === JSON.stringify({ username: "dana", name: "Dana Smith", email: "dana@example.com", websites: [id("c")] }), JSON.stringify(sent[0]?.body));
    check(`${tag}: with the session's CSRF token`, sent[0]?.csrf === "c".repeat(43));
    await done(page);
    await row(page, "dana").waitFor();
    check(`${tag}: the list then shows dana with her name and email`, (await text(row(page, "dana").getByTestId("login-person"))) === "Dana Smith" && (await text(row(page, "dana").getByTestId("login-email"))) === "dana@example.com");
    await shot(page, `b-new-listed-${width}`);
    await context.close();
  }

  // ---- (c) New customer without them ---------------------------------------------------
  {
    const s = scenario("c");
    const { context, page } = await open(s, width, "/customers");
    const tag = `(c) new customer without name or email ${width}`;
    await page.getByTestId("new-login").click();
    await page.getByTestId("login-username").fill("erin");
    // Spaces alone are no name: nothing is sent for them.
    await page.getByTestId("customer-name").fill("   ");
    await pick(page, "shop.example.com");
    await page.getByTestId("create-login-submit").click();
    await page.getByTestId("setup-link-panel").waitFor();
    const sent = createBody(s);
    check(`${tag}: the create sends only the username and websites, as before`, sent.length === 1 && JSON.stringify(sent[0].body) === JSON.stringify({ username: "erin", websites: [id("b")] }), JSON.stringify(sent[0]?.body));
    await done(page);
    await row(page, "erin").waitFor();
    check(`${tag}: erin is listed with no name or email`, (await row(page, "erin").getByTestId("login-person").count()) === 0 && (await row(page, "erin").getByTestId("login-email").count()) === 0);
    await context.close();
  }

  // ---- (d) A refused name and email on New customer ---------------------------------------
  {
    const s = scenario("d");
    const { context, page } = await open(s, width, "/customers");
    const tag = `(d) new customer refused ${width}`;
    await page.getByTestId("new-login").click();
    await page.getByTestId("login-username").fill("fay");
    await page.getByTestId("customer-email").fill("fay at example.com");
    await page.getByTestId("customer-email").blur();
    const emailError = page.getByTestId("customer-email-error");
    check(`${tag}: leaving the email field says what is wrong`, (await emailError.count()) === 1 && (await text(emailError)) === "Remove the spaces: enter one email address, such as name@example.com.", await emailError.count() ? await text(emailError) : "none");
    check(`${tag}: the field is marked invalid and described by its error`, (await page.getByTestId("customer-email").getAttribute("aria-invalid")) === "true" && (await page.getByTestId("customer-email").getAttribute("aria-describedby")) === "new-customer-email-hint new-customer-email-error");
    await page.getByTestId("customer-name").fill("é".repeat(101));
    // Left on its own first: an error shown while a click is under way moves
    // the website list, and that click would be lost (see the report).
    await page.getByTestId("customer-name").blur();
    check(`${tag}: leaving the name says it is too long`, (await page.getByTestId("customer-name-error").count()) === 1);
    await pick(page, "shop.example.com");
    check(`${tag}: the website is picked`, (await page.locator("[data-testid=pick-website][data-domain='shop.example.com'][data-checked]").count()) === 1);
    const submit = page.getByTestId("create-login-submit");
    check(`${tag}: Create login stays enabled`, await submit.isEnabled());
    await submit.click();
    await page.getByTestId("customer-name-error").waitFor();
    check(`${tag}: the name says how long it is`, (await text(page.getByTestId("customer-name-error"))) === "Use at most 100 characters. This name has 101.");
    check(`${tag}: focus goes to the first field with a problem, the name`, (await active(page)) === "customer-name", await active(page));
    check(`${tag}: nothing was sent`, createBody(s).length === 0);
    await shot(page, `d-new-refused-${width}`);
    // A value the panel lets through but the server refuses: its words, at the field.
    await page.getByTestId("customer-name").fill("Fay");
    await page.getByTestId("customer-email").fill("fay@localhost");
    s.create = "invalid_email";
    await submit.click();
    const shown = await page.waitForFunction(() => document.querySelector("[data-testid=customer-email-error]")?.textContent.includes("254"), undefined, { timeout: 8000 }).then(() => true, () => false);
    if (!shown) console.log(`DEBUG ${tag}: sent ${JSON.stringify(s.sent.map((r) => r.path))}; active ${await active(page)}; errors ${await dialog(page).locator("[data-slot=field-error], [role=alert]").allTextContents()}`);
    check(`${tag}: the server's refusal of the email is shown at the email field, in its words`, (await text(emailError)) === serverEmail, await text(emailError));
    check(`${tag}: focus goes to the email`, (await active(page)) === "customer-email", await active(page));
    check(`${tag}: no setup link is shown and no login was made`, (await page.getByTestId("setup-link-panel").count()) === 0 && !s.logins.some((l) => l.username === "fay"));
    check(`${tag}: the name field has no error now`, (await page.getByTestId("customer-name-error").count()) === 0);
    await shot(page, `d-new-server-refused-${width}`);
    await context.close();
  }

  // ---- (e) Edit name and email: saved ---------------------------------------------------
  {
    const s = scenario("e");
    const { context, page } = await open(s, width, "/customers");
    const tag = `(e) edit name and email saved ${width}`;
    await row(page, "alice").getByTestId("login-actions").click();
    const item = page.getByTestId("edit-profile");
    await item.waitFor();
    check(`${tag}: the row menu offers Edit name and email`, (await text(item)) === "Edit name and email");
    if (phone) check(`${tag}: the menu entry is 44 px tall on a touch screen`, (await item.boundingBox()).height >= 44, String((await item.boundingBox()).height));
    await item.click();
    await page.getByTestId("profile-form").waitFor();
    check(`${tag}: the dialog is titled for alice`, (await text(dialog(page).getByRole("heading").first())) === "Name and email for alice", await text(dialog(page).getByRole("heading").first()));
    check(`${tag}: it starts with her name and email`, (await page.getByTestId("customer-name").inputValue()) === "Alice Baker" && (await page.getByTestId("customer-email").inputValue()) === "owner@bakery.example.com");
    check(`${tag}: the email hint says the panel sends no email`, (await text(page.locator("#edit-customer-email-hint"))) === "Kept for your records. The panel never sends email to it.");
    check(`${tag}: focus starts in the name`, await focusLands(page, "customer-name"), await active(page));
    await shot(page, `e-edit-${width}`);
    await page.getByTestId("customer-name").fill(" Alice Baker-Smith ");
    await page.getByTestId("customer-email").fill("");
    await page.getByTestId("confirm-profile").click();
    await dialog(page).waitFor({ state: "detached" });
    const sent = profileBody(s, "alice");
    check(`${tag}: Save sends both, trimmed, the empty email clearing it`, sent.length === 1 && JSON.stringify(sent[0].body) === JSON.stringify({ name: "Alice Baker-Smith", email: "" }), JSON.stringify(sent[0]?.body));
    check(`${tag}: to alice's profile, with the CSRF token`, sent[0]?.csrf === "c".repeat(43));
    await page.getByTestId("customers-notice").waitFor();
    check(`${tag}: the page says it was saved`, (await text(page.getByTestId("customers-notice"))) === "Saved the name and email of alice.", await text(page.getByTestId("customers-notice")));
    await page.waitForFunction(() => document.querySelector('[data-username="alice"] [data-testid=login-person]')?.textContent === "Alice Baker-Smith");
    check(`${tag}: the row shows the new name and no email`, (await text(row(page, "alice").getByTestId("login-person"))) === "Alice Baker-Smith" && (await row(page, "alice").getByTestId("login-email").count()) === 0);
    await shot(page, `e-saved-${width}`);
    await context.close();
  }

  // ---- (f) Edit name and email: refused --------------------------------------------------
  {
    const s = scenario("f");
    const { context, page } = await open(s, width, "/customers");
    const tag = `(f) edit name and email refused ${width}`;
    await openMenuItem(page, "alice", "edit-profile");
    await page.getByTestId("profile-form").waitFor();
    // By the panel: nothing is sent.
    await page.getByTestId("customer-email").fill("owner@");
    await page.getByTestId("confirm-profile").click();
    await page.getByTestId("customer-email-error").waitFor();
    check(`${tag}: a bad email is marked at its field`, (await text(page.getByTestId("customer-email-error"))) === "Enter one email address, such as name@example.com.");
    check(`${tag}: focus goes to the email`, (await active(page)) === "customer-email", await active(page));
    check(`${tag}: nothing was sent`, profileBody(s, "alice").length === 0);
    await page.getByTestId("customer-name").fill("Alice\tBaker");
    await page.getByTestId("confirm-profile").click();
    check(`${tag}: a tab in the name is marked at the name, focused first`, (await text(page.getByTestId("customer-name-error"))) === "Keep the name on one line, without tabs." && (await active(page)) === "customer-name");
    await shot(page, `f-edit-refused-panel-${width}`);
    // By the server, for a field: its words at the field.
    s.profile = "invalid_name";
    await page.getByTestId("customer-name").fill("Alice");
    await page.getByTestId("customer-email").fill("owner@bakery.example.com");
    await page.getByTestId("confirm-profile").click();
    await page.waitForFunction((t) => document.querySelector("[data-testid=customer-name-error]")?.textContent === t, serverName);
    check(`${tag}: the server's refusal of the name is at the name field, in its words`, (await text(page.getByTestId("customer-name-error"))) === serverName);
    check(`${tag}: focus goes to the name, the dialog stays open, the email has no error`, (await active(page)) === "customer-name" && (await page.getByTestId("profile-form").count()) === 1 && (await page.getByTestId("customer-email-error").count()) === 0);
    check(`${tag}: one request was sent`, profileBody(s, "alice").length === 1);
    // By the server, not for a field: what happened, why, next, with the code under Technical details.
    s.profile = "gone";
    await page.getByTestId("confirm-profile").click();
    const alert = page.getByTestId("profile-problem");
    await alert.waitFor();
    const words = await text(alert);
    check(`${tag}: a login removed meanwhile says what happened`, words.startsWith("The name and email were not saved."), words);
    check(`${tag}: why`, words.includes("That customer is not on the list."));
    check(`${tag}: and what to do next`, words.includes("Next step: Reload the page."));
    const details = alert.locator("details");
    check(`${tag}: the code is under Technical details, closed`, (await details.count()) === 1 && !(await details.evaluate((d) => d.open)) && (await text(details)).includes("POST /api/v1/session/customers/alice/profile returned HTTP 404 (customer_not_found)"), await text(details));
    check(`${tag}: role="alert" announces it`, (await alert.getAttribute("role")) === "alert");
    await details.locator("summary").click();
    await shot(page, `f-edit-refused-server-${width}`);
    await context.close();
  }

  // ---- (g) Edit name and email: failed ---------------------------------------------------
  {
    const s = scenario("g", { profile: "down" });
    const { context, page } = await open(s, width, "/customers");
    const tag = `(g) edit name and email failed ${width}`;
    await openMenuItem(page, "zoe", "edit-profile");
    await page.getByTestId("profile-form").waitFor();
    await page.getByTestId("customer-name").fill("Zoë Okafor-Lee");
    await page.getByTestId("confirm-profile").click();
    const alert = page.getByTestId("profile-problem");
    await alert.waitFor();
    let words = await text(alert);
    check(`${tag}: the server down: what happened`, words.startsWith("The name and email were not saved."), words);
    check(`${tag}: why`, words.includes("The server could not save or read the logins right now."));
    check(`${tag}: next`, words.includes("Next step: Try again in a minute. If it keeps failing, check the Sifruno service."));
    check(`${tag}: the code under Technical details`, (await text(alert.locator("details"))).includes("HTTP 503 (operator_customers_unavailable)"));
    check(`${tag}: the typed name is kept for another try`, (await page.getByTestId("customer-name").inputValue()) === "Zoë Okafor-Lee");
    check(`${tag}: Save is enabled again`, await page.getByTestId("confirm-profile").isEnabled());
    await shot(page, `g-edit-failed-${width}`);
    s.profile = "network";
    await page.getByTestId("confirm-profile").click();
    await page.waitForFunction(() => document.querySelector("[data-testid=profile-problem]")?.textContent.includes("could not reach"));
    words = await text(alert);
    check(`${tag}: no connection: says the panel could not reach its server, and what to check`, words.includes("The panel could not reach its server.") && words.includes("Check that Sifruno is running and this computer is online, then try again."), words);
    check(`${tag}: the list still shows the old name`, (await text(row(page, "zoe").getByTestId("login-person"))) === "Zoë Okafor");
    // Then it works.
    s.profile = "ok";
    await page.getByTestId("confirm-profile").click();
    await dialog(page).waitFor({ state: "detached" });
    await page.waitForFunction(() => document.querySelector('[data-username="zoe"] [data-testid=login-person]')?.textContent === "Zoë Okafor-Lee");
    check(`${tag}: a later try saves it`, (await text(row(page, "zoe").getByTestId("login-person"))) === "Zoë Okafor-Lee");
    await context.close();
  }

  // ---- (h) The list filter finds a customer by name and by email ------------------------------
  {
    const s = scenario("h");
    const { context, page } = await open(s, width, "/customers");
    const tag = `(h) filter ${width}`;
    const search = page.getByTestId("logins-search");
    check(`${tag}: the search says what it finds by`, (await search.getAttribute("placeholder")) === "Name, email, username or website…" && (await search.getAttribute("aria-label")) === "Search customer logins by name, email, username or website");
    await search.fill("okafor");
    await page.waitForFunction(() => document.querySelectorAll("[data-testid=login-row]").length === 1);
    check(`${tag}: by name: "okafor" finds zoe only`, JSON.stringify(await usernames(page)) === JSON.stringify(["zoe"]));
    check(`${tag}: and says how many are shown`, (await text(page.getByTestId("logins-shown"))) === "1 of 5 logins");
    // The address follows after a pause in typing.
    await page.waitForURL((u) => u.searchParams.get("q") === "okafor", { timeout: 5000 }).catch(() => {});
    check(`${tag}: the search is kept in the address`, new URL(page.url()).searchParams.get("q") === "okafor", page.url());
    await shot(page, `h-filter-name-${width}`);
    await search.fill("أمل");
    await page.waitForFunction(() => document.querySelectorAll("[data-testid=login-row]").length === 1);
    check(`${tag}: by a right-to-left name`, JSON.stringify(await usernames(page)) === JSON.stringify(["amal"]));
    await search.fill("owner@bakery");
    await page.waitForFunction(() => document.querySelector("[data-testid=login-row]")?.getAttribute("data-username") === "alice");
    check(`${tag}: by email: "owner@bakery" finds alice only`, JSON.stringify(await usernames(page)) === JSON.stringify(["alice"]));
    await search.fill("catering-and-events.example.org");
    await page.waitForFunction(() => document.querySelector("[data-testid=login-row]")?.getAttribute("data-username") === "kim");
    check(`${tag}: by an email's domain`, JSON.stringify(await usernames(page)) === JSON.stringify(["kim"]));
    await shot(page, `h-filter-email-${width}`);
    await search.fill("studio.example.com");
    await page.waitForFunction(() => document.querySelectorAll("[data-testid=login-row]").length === 2);
    check(`${tag}: still by website`, JSON.stringify(await usernames(page)) === JSON.stringify(["amal", "kim"]));
    await search.fill("nobody-here");
    await page.getByTestId("logins-no-match").waitFor();
    check(`${tag}: no match says where it looked`, (await text(page.getByTestId("logins-no-match"))).includes("has \"nobody-here\" in its username, name or email, or in the domain of one of its websites."), await text(page.getByTestId("logins-no-match")));
    await shot(page, `h-filter-none-${width}`);
    await context.close();
  }

  // ---- (i) Ctrl+K finds a customer by name and by email ------------------------------------
  {
    const s = scenario("i");
    const { context, page } = await open(s, width, "/customers");
    const tag = `(i) Ctrl+K ${width}`;
    await page.keyboard.press("Control+k");
    const input = page.getByRole("combobox", { name: "Search pages and actions" });
    await input.waitFor();
    await input.fill("okafor");
    const zoe = page.getByTestId("command-customer-zoe");
    await zoe.waitFor();
    const zoeLabel = await text(zoe);
    check(`${tag}: by name: "okafor" finds zoe, and the result shows her name`, zoeLabel.includes("zoe") && zoeLabel.includes("Zoë Okafor") && zoeLabel.includes("shop.example.com"), zoeLabel);
    check(`${tag}: the name is isolated for right-to-left text`, zoeLabel.includes("(⁨Zoë Okafor⁩)"));
    check(`${tag}: only zoe is found`, (await page.locator("[data-testid^=command-customer-]").count()) === 1);
    await shot(page, `i-palette-name-${width}`);
    await input.fill("owner@bakery");
    const alice = page.getByTestId("command-customer-alice");
    await alice.waitFor();
    check(`${tag}: by email: "owner@bakery" finds alice, shown with her name`, (await text(alice)).includes("Alice Baker") && (await page.locator("[data-testid^=command-customer-]").count()) === 1, await text(alice));
    await shot(page, `i-palette-email-${width}`);
    await input.fill("أمل");
    await page.getByTestId("command-customer-amal").waitFor();
    check(`${tag}: by a right-to-left name`, (await text(page.getByTestId("command-customer-amal"))).includes("أمل للتصميم"));
    await input.fill("owner@bakery");
    await alice.waitFor();
    // Choosing it by keyboard opens Customers filtered on the login.
    for (let i = 0; i < 12 && !(await alice.getAttribute("data-highlighted").then((v) => v !== null)); i += 1) await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
    await page.waitForURL((u) => u.pathname === "/customers" && u.searchParams.get("q") === "alice");
    await page.waitForFunction(() => document.querySelectorAll("[data-testid=login-row]").length === 1);
    check(`${tag}: Enter on the result opens Customers filtered on alice`, JSON.stringify(await usernames(page)) === JSON.stringify(["alice"]));
    await context.close();
  }

  // ---- (j) By keyboard only ------------------------------------------------------------------
  {
    const s = scenario("j");
    const { context, page } = await open(s, width, "/customers");
    const tag = `(j) keyboard only ${width}`;
    const focusOn = async (testId, within = "") => {
      for (let i = 0; i < 120; i += 1) {
        const ok = await page.evaluate(([t, w]) => { const a = document.activeElement; return a?.getAttribute("data-testid") === t && (!w || a.closest(`[data-username="${w}"]`) !== null || a.getAttribute("data-domain") === w); }, [testId, within]);
        if (ok) return true;
        await page.keyboard.press("Tab");
      }
      return false;
    };
    // Edit name and email from the row menu.
    let ok = await focusOn("login-actions", "alice");
    await page.keyboard.press("Enter");
    await page.getByTestId("edit-profile").waitFor();
    for (let i = 0; i < 10 && (await active(page)) !== "edit-profile"; i += 1) await page.keyboard.press("ArrowDown");
    ok = ok && (await active(page)) === "edit-profile";
    await page.keyboard.press("Enter");
    await page.getByTestId("profile-form").waitFor();
    ok = ok && await focusLands(page, "customer-name");
    await page.keyboard.press("ControlOrMeta+a");
    await page.keyboard.type("Alice B.");
    await page.keyboard.press("Tab");
    ok = ok && (await active(page)) === "customer-email";
    await page.keyboard.press("ControlOrMeta+a");
    await page.keyboard.type("alice@example.net");
    ok = ok && await focusOn("confirm-profile");
    await page.keyboard.press("Enter");
    const closed = await dialog(page).waitFor({ state: "detached", timeout: 8000 }).then(() => true, () => false);
    if (!closed) {
      console.log(`DEBUG ${tag}: ok ${ok}; active ${await active(page)}; sent ${JSON.stringify(s.sent)}; values ${await page.getByTestId("customer-name").inputValue()} | ${await page.getByTestId("customer-email").inputValue()}; errors ${await dialog(page).locator("[role=alert], [data-slot=field-error]").allTextContents()}`);
      await page.screenshot({ path: join(outDir, `debug-j-${width}.png`) });
      await page.keyboard.press("Escape");
    }
    const sent = profileBody(s, "alice");
    check(`${tag}: Edit name and email opened, filled and saved by Tab, arrows and Enter`, ok && sent.length === 1 && JSON.stringify(sent[0].body) === JSON.stringify({ name: "Alice B.", email: "alice@example.net" }), JSON.stringify(sent[0]?.body));
    await settled(page);
    const after = await page.evaluate(() => { const a = document.activeElement; return `${a?.getAttribute("data-testid") ?? a?.tagName}@${a?.closest("[data-username]")?.getAttribute("data-username") ?? ""}`; });
    check(`${tag}: focus comes back to alice's row menu button`, after === "login-actions@alice", after);
    // Escape leaves the dialog without saving.
    await page.keyboard.press("Enter");
    await page.getByTestId("edit-profile").waitFor();
    for (let i = 0; i < 10 && (await active(page)) !== "edit-profile"; i += 1) await page.keyboard.press("ArrowDown");
    await page.keyboard.press("Enter");
    await page.getByTestId("profile-form").waitFor();
    await focusLands(page, "customer-name");
    await page.keyboard.type("x");
    await page.keyboard.press("Escape");
    await dialog(page).waitFor({ state: "detached" });
    check(`${tag}: Escape closes it and sends nothing`, profileBody(s, "alice").length === 1);
    // New customer with a name and an email.
    ok = await focusOn("new-login");
    await page.keyboard.press("Enter");
    await page.getByTestId("create-login").waitFor();
    ok = ok && (await focusLands(page, "login-username") || await focusOn("login-username"));
    await page.keyboard.type("gil");
    await page.keyboard.press("Tab");
    ok = ok && (await active(page)) === "customer-name";
    await page.keyboard.type("Gil Example");
    await page.keyboard.press("Tab");
    ok = ok && (await active(page)) === "customer-email";
    await page.keyboard.type("gil@example.com");
    ok = ok && await focusOn("pick-website", "shop.example.com");
    await page.keyboard.press("Space");
    ok = ok && await focusOn("create-login-submit");
    await page.keyboard.press("Enter");
    await page.getByTestId("setup-link-panel").waitFor();
    const made = createBody(s);
    check(`${tag}: New customer with username, name, email and a website, all by keyboard`, ok && made.length === 1 && JSON.stringify(made[0].body) === JSON.stringify({ username: "gil", name: "Gil Example", email: "gil@example.com", websites: [id("b")] }), JSON.stringify(made[0]?.body));
    await page.keyboard.press("Enter");
    await dialog(page).waitFor({ state: "detached" });
    // The filter by keyboard.
    ok = await focusOn("logins-search");
    await page.keyboard.type("Gil Example");
    await page.waitForFunction(() => document.querySelectorAll("[data-testid=login-row]").length === 1);
    check(`${tag}: the filter finds the new customer by name, typed`, ok && JSON.stringify(await usernames(page)) === JSON.stringify(["gil"]));
    await context.close();
  }

  // ---- (k) A server from before names and emails --------------------------------------------
  {
    const s = scenario("k", { oldServer: true });
    const { context, page } = await open(s, width, "/customers");
    const tag = `(k) older server ${width}`;
    await row(page, "alice").waitFor();
    check(`${tag}: its list (no name or email in the answer) still loads`, (await page.getByTestId("login-row").count()) === 5 && (await page.getByTestId("customers-problem").count()) === 0);
    check(`${tag}: and shows no names or emails`, (await page.getByTestId("login-person").count()) === 0 && (await page.getByTestId("login-email").count()) === 0);
    await context.close();
  }

  // ---- (l) A customer's session, and an admin viewing as a customer ------------------------
  for (const [who, sessionOf] of [["customer", customerSession], ["view-as", viewAsSession]]) {
    const s = scenario(`l-${who}`, { who: sessionOf });
    const { context, page } = await open(s, width, "/");
    const tag = `(l) ${who} ${width}`;
    for (const path of ["/websites", "/customers", "/customers?q=alice"]) {
      await page.goto(`${base}${path}`);
      await page.locator("#page-title").waitFor({ timeout: 15000 });
      await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
    }
    await page.keyboard.press("Control+k");
    const input = page.getByRole("combobox", { name: "Search pages and actions" });
    if (await input.waitFor({ timeout: 3000 }).then(() => true, () => false)) {
      await input.fill("baker");
      await page.waitForTimeout(400);
      check(`${tag}: Ctrl+K lists no customer login`, (await page.locator("[data-testid^=command-customer-]").count()) === 0);
      await page.keyboard.press("Escape");
      await input.waitFor({ state: "detached" }).catch(() => {});
    }
    await settled(page);
    // Refused: a route the table gives only to admins, or one it does not list.
    const refused = s.asked.filter((r) => !r.key || !customerClasses.includes(r.access));
    check(`${tag}: no request the route table refuses a customer`, s.asked.length > 0 && refused.length === 0, refused.map((r) => `${r.method} ${r.path} (${r.access ?? "not in the table"})`).join("; "));
    check(`${tag}: nothing asked the profile route or the customers list`, !s.asked.some((r) => r.key === profileRoute || r.key === "GET /api/v1/session/customers"));
    check(`${tag}: nothing was sent`, s.sent.length === 0);
    const body = await page.evaluate(() => document.body.innerText);
    check(`${tag}: no customer's name or email is on the page`, !["Alice Baker", "owner@bakery.example.com", "Zoë Okafor"].some((t) => body.includes(t)));
    check(`${tag}: no Edit name and email anywhere`, (await page.getByTestId("edit-profile").count()) === 0 && (await page.getByTestId("profile-form").count()) === 0);
    check(`${tag}: no horizontal scroll`, await noOverflow(page));
    await page.screenshot({ path: join(outDir, `l-${who}-${width}.png`) });
    shots.push(`l-${who}-${width}`);
    console.log(`INFO  ${tag}: requests: ${[...new Set(s.asked.map((r) => `${r.method} ${r.path} [${r.access ?? "not in the table"}]`))].join("; ")}`);
    await context.close();
  }
}

check("no unexpected browser errors", errors.length === 0, errors.slice(0, 3).join(" | "));
await browser.close();
console.log(`screenshots: ${shots.length} (${shots.join(", ")})`);
console.log(`${pass} passed, ${fail} failed`);
process.exit(fail ? 1 : 0);
