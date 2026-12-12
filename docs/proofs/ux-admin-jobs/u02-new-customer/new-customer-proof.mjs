// Browser proof for unit u02-new-customer (batch ux-admin-jobs): the admin
// makes a new customer in one job (username, websites, setup link), from
// Customers and from New website's ready page, with its dead ends, at 390 px
// (a touch phone) and 1440 px; a customer is offered none of it.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/customers-api.ts, websites-api.ts, wordpress-api.ts,
// auth-api.ts). No panel server, no root broker and no dev VM are involved.
// Nothing here is a secret: the session token is 43 letters "c", the setup
// link's secret is 43 letters "s", ids are one repeated hex digit, names are
// example.com.
//
//   node new-customer-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node new-customer-proof.mjs <origin> <out-dir> <customer-routes.json>");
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

const now = new Date("2026-12-09T10:00:00Z");
const gib = 1024 ** 3;
const id = (digit) => digit.repeat(32);
const website = (digit, domain, change = {}) => ({
  account_id: id(digit), username: `site${digit}`, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false },
  aliases: [], redirect_count: 0, ...change,
});
const bakery = website("a", "bakery.example.com");
const studio = website("c", "studio.example.com");
const fresh = website("e", "newshop.example.com");
const login = (username, websites, change = {}) => ({ username, websites, disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z", ...change });
const alice = login("alice", [id("a")]);
const secret = "s".repeat(43);
const expires = "2026-12-10T10:00:00Z";

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-09T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };
const problem = (status, error, detail) => ({ type: "about:blank", title: "Error", status, detail, error });

const jobId = "f".repeat(32);
const step = (name, title, state = "done") => ({ name, title, state, message: "", technical: "" });
const job = (state, accountId = id("e"), domain = "newshop.example.com") => ({
  id: jobId, kind: "wordpress", domain, username: "newshop", php_version: "8.3", state,
  steps: [step("account", "Create the hosting account"), step("wordpress", "Install WordPress", state === "running" ? "running" : "done")],
  error: null, result: state === "succeeded" ? { url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, wordpress_version: "6.9", account_id: accountId } : null,
  actor: "admin", created_at: now.toISOString(), updated_at: now.toISOString(), migration: null,
});

// A scenario is the server's state plus how it answers the create. sent
// collects what the page sent for each change.
function scenario(name, change = {}) {
  return { name, who: adminSession, sites: [bakery, studio], logins: [alice], capacity: 500, create: "ok", listCalls: 0, jobReads: 0, sent: [], ...change };
}

function answer(s) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: typeof body === "string" ? body : JSON.stringify(body) });
    if (method === "POST") s.sent.push({ method, path: url.pathname, body: request.postData() ? JSON.parse(request.postData()) : undefined, csrf: request.headers()["x-csrf-token"] });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, s.who);
    const limited = s.who.role === "customer";
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites") return json(200, { sites: s.sites });
    if (url.pathname === "/api/v1/websites/php-versions") return json(200, { installed: ["8.2", "8.3"], installable: [], installing: "" });
    if (url.pathname === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [] });
    if (url.pathname === "/api/v1/websites/wordpress" && method === "POST") return json(202, { job: job("running") });
    if (url.pathname === `/api/v1/websites/jobs/${jobId}`) {
      s.jobReads += 1;
      // The first read runs; the next has finished and the website is listed.
      if (s.jobReads >= 2 && !s.sites.some((site) => site.account_id === id("e"))) s.sites = [...s.sites, fresh];
      return json(200, { job: job(s.jobReads >= 2 || s.jobDone ? "succeeded" : "running") });
    }
    if (url.pathname === "/api/v1/session/customers" && method === "GET") {
      s.listCalls += 1;
      if (s.meanwhile && s.listCalls >= 2) s.logins = s.logins.some((l) => l.username === "bob") ? s.logins : [...s.logins, login("bob", [id("c")])];
      return json(200, { items: s.logins, capacity: s.capacity });
    }
    if (url.pathname === "/api/v1/session/customers" && method === "POST") {
      const body = JSON.parse(request.postData() ?? "{}");
      const made = login(body.username, [...body.websites].sort(), { setup: "pending", setup_expires_at: expires, created_at: now.toISOString() });
      if (s.create === "taken") return json(409, problem(409, "username_taken", "Someone already signs in with this username. Choose another one."), "application/problem+json");
      if (s.create === "limit") return json(409, problem(409, "customer_limit", "This panel already has 500 customer logins, the most it keeps. Remove one that is no longer used, then try again."), "application/problem+json");
      if (s.create === "gone") return json(422, problem(422, "unknown_website", "One of the chosen websites is not on this server any more. Reload the page and choose again."), "application/problem+json");
      s.logins = [...s.logins, made];
      // "lost": the login is made but the answer does not reach the page in
      // a form it can read, so the link is lost.
      if (s.create === "lost") return json(200, "{\"truncated\":");
      return json(200, { ...made, setup_link: `https://panel.example.com:2083/setup#${secret}` });
    }
    const relink = /^\/api\/v1\/session\/customers\/([^/]+)\/setup-link$/.exec(url.pathname);
    if (relink && method === "POST") {
      const found = s.logins.find((l) => l.username === decodeURIComponent(relink[1]));
      if (!found) return json(404, problem(404, "customer_not_found", "That customer is not on the list."), "application/problem+json");
      return json(200, { ...found, setup: "pending", setup_expires_at: expires, setup_link: `https://panel.example.com:2083/setup#${"t".repeat(43)}` });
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
const clicks = { count: 0 };

async function open(s, width, path) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone });
  await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: base }).catch(() => {});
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
  await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
// Nothing inside the open dialog may stick out of it sideways. The page's own
// width does not show that, because the dialog sits above the page. Added at
// integration, after a screenshot showed the form cut off at 390 px.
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
const shot = async (page, name) => {
  await settled(page);
  const out = await outsideDialog(page);
  if (out) check(`${name}: nothing sticks out of the dialog sideways`, out.length === 0, out.join("; "));
  await page.screenshot({ path: join(outDir, `${name}.png`) });
};
const click = async (locator) => { clicks.count += 1; await locator.click(); };
const dialog = (page) => page.getByTestId("customer-dialog");
const pathAndSearch = (page) => { const u = new URL(page.url()); return u.pathname + u.search; };
// Every address on the page: none may carry the setup link.
const hrefs = (page) => page.evaluate(() => [...document.querySelectorAll("[href], [src], [action], [formaction]")].map((el) => el.getAttribute("href") ?? el.getAttribute("src") ?? el.getAttribute("action") ?? el.getAttribute("formaction") ?? ""));
const linkInNoAddress = async (page) => { const all = await hrefs(page); return !all.some((h) => h.includes("/setup#") || h.includes(secret) || h.includes("t".repeat(43)) || h.startsWith("mailto:")); };
const pickedDomains = (page) => page.locator("[data-testid=pick-website][data-checked]").evaluateAll((els) => els.map((e) => e.getAttribute("data-domain")));
const createBody = (s) => s.sent.filter((r) => r.path === "/api/v1/session/customers");

async function linkStep(page, s, tag, width, label) {
  await page.getByTestId("setup-link-panel").waitFor();
  const value = await page.getByTestId("setup-link-value").inputValue();
  check(`${tag}: the last step shows the setup link`, /\/setup#[A-Za-z0-9_-]{43}$/.test(value));
  const steps = await page.getByTestId("new-customer-steps").locator("li").evaluateAll((items) => items.map((i) => `${i.textContent.trim()}:${i.getAttribute("data-state")}`));
  check(`${tag}: the steps read Customer and Websites done, Setup link now`, steps.join("|") === "Customer (done):done|Websites (done):done|3Setup link:now", steps.join("|"));
  const lifetime = await page.getByTestId("setup-link-lifetime").textContent();
  check(`${tag}: it says how long the link works (24 hours, from setupLinkLifetime)`, lifetime.includes("for 24 hours") && lifetime.includes("until"), lifetime);
  const purpose = await page.getByTestId("setup-link-purpose").textContent();
  check(`${tag}: it says what the link is for`, purpose.includes("choose a password and connect an authenticator app"), purpose);
  const tell = await page.getByTestId("setup-link-tell").textContent();
  check(`${tag}: it says what to tell the customer`, tell.includes("private message") && tell.includes("username is"), tell.replace(/\s+/g, " "));
  check(`${tag}: Copy is the way to hand it over`, await page.getByTestId("copy-setup-link").isVisible());
  check(`${tag}: the setup link is in no href, src or action, and there is no mailto`, await linkInNoAddress(page));
  check(`${tag}: no horizontal overflow on the link step`, await noOverflow(page));
  await shot(page, `${label}-3-link-${width}`);
}

for (const width of [1440, 390]) {
  // ---- (a) a free website: username, pick, link -------------------------------------
  {
    const s = scenario("a");
    const { context, page } = await open(s, width, "/customers");
    const tag = `(a) free website ${width}`;
    const button = page.getByTestId("new-login");
    check(`${tag}: Customers has New customer`, (await button.innerText()).trim() === "New customer", await button.innerText());
    await click(button);
    await page.getByTestId("create-login").waitFor();
    const headings = await dialog(page).locator("h3").allTextContents();
    check(`${tag}: the form names its steps 1. Customer and 2. Websites`, headings[0] === "1. Customer" && headings[1] === "2. Websites", headings.join(" | "));
    check(`${tag}: each step says what it is for`, (await dialog(page).textContent()).includes("What they type to sign in, and for your records who they are.") && (await dialog(page).textContent()).includes("The websites this customer may open and manage."));
    const domains = await page.getByTestId("pick-website").evaluateAll((els) => els.map((e) => e.getAttribute("data-domain")));
    const notes = await page.getByTestId("pick-website-note").allTextContents();
    check(`${tag}: the free website comes first and each says who it opens for`, domains.join(",") === "studio.example.com,bakery.example.com" && notes.join(",") === "No customer yet,Opens for alice", `${domains} / ${notes}`);
    check(`${tag}: with a free website the big "Make a new website" notice is not shown`, (await page.getByTestId("no-free-website").count()) === 0 && (await page.getByTestId("make-website-for-customer").count()) === 1);
    check(`${tag}: no horizontal overflow on the form`, await noOverflow(page));
    await shot(page, `a-1-form-${width}`);
    await page.getByTestId("login-username").fill("dana");
    await click(page.locator('[data-testid=pick-website][data-domain="studio.example.com"]'));
    await shot(page, `a-2-filled-${width}`);
    await click(page.getByTestId("create-login-submit"));
    await linkStep(page, s, tag, width, "a");
    const sent = createBody(s);
    check(`${tag}: one create was sent, POST /api/v1/session/customers with exactly {username, websites} as createCustomer in customer_admin.go:184-187 reads`, sent.length === 1 && JSON.stringify(Object.keys(sent[0].body).sort()) === '["username","websites"]' && sent[0].body.username === "dana" && JSON.stringify(sent[0].body.websites) === JSON.stringify([id("c")]) && sent[0].csrf === "c".repeat(43), JSON.stringify(sent.map((r) => r.body)));
    check(`${tag}: the logins were read again just before the create`, s.listCalls >= 2, `GET customers ${s.listCalls} times`);
    await click(page.getByTestId("hide-setup-link"));
    await context.close();
  }

  // ---- (b) no free website: make one for this customer and come back ---------------
  {
    const s = scenario("b", { sites: [bakery] });
    clicks.count = 0;
    const { context, page } = await open(s, width, "/customers");
    const tag = `(b) no free website ${width}`;
    await click(page.getByTestId("new-login"));
    await page.getByTestId("create-login").waitFor();
    await page.getByTestId("no-free-website").waitFor();
    check(`${tag}: the websites step says every website has a customer and offers to make one`, (await page.getByTestId("no-free-website").textContent()).includes("Every website already has a customer") && (await page.getByTestId("make-website-for-customer").innerText()).includes("Make a new website for this customer"));
    // Without a username it asks for one first.
    await page.getByTestId("make-website-for-customer").click();
    check(`${tag}: without a username it asks for one before leaving`, (await page.getByTestId("login-username-error").count()) === 1 && new URL(page.url()).pathname === "/customers");
    await page.getByTestId("login-username").fill("dana");
    await shot(page, `b-1-no-free-${width}`);
    await click(page.getByTestId("make-website-for-customer"));
    await page.getByTestId("new-website").waitFor();
    check(`${tag}: it opens New website for dana`, pathAndSearch(page) === "/websites/new?customer=dana", pathAndSearch(page));
    check(`${tag}: New website says who it is for`, (await page.getByTestId("new-website-for-customer").textContent()).includes("dana"));
    check(`${tag}: no horizontal overflow on New website`, await noOverflow(page));
    await shot(page, `b-2-new-website-${width}`);
    await page.locator("#nw-domain").fill("newshop.example.com");
    await page.locator("#nw-admin-user").fill("shopadmin");
    await page.locator("#nw-admin-email").fill("owner@example.com");
    await page.locator("#nw-admin-password").fill("x".repeat(16));
    await click(page.getByTestId("create-website"));
    await page.getByTestId("job-running").or(page.getByTestId("job-succeeded")).first().waitFor();
    check(`${tag}: the setup's page keeps the customer in its address`, pathAndSearch(page) === `/websites/jobs/${jobId}?customer=dana`, pathAndSearch(page));
    await page.getByTestId("job-succeeded").waitFor({ timeout: 10000 });
    check(`${tag}: the ready page leads on to dana's login`, (await page.getByTestId("continue-new-customer").innerText()).includes("Continue with dana"));
    check(`${tag}: the general "Give a customer a login" is not shown beside it`, (await page.getByTestId("give-customer-login").count()) === 0);
    check(`${tag}: Open site is still there`, (await page.getByTestId("open-site").count()) === 1);
    check(`${tag}: no horizontal overflow on the ready page`, await noOverflow(page));
    await shot(page, `b-3-ready-${width}`);
    await click(page.getByTestId("continue-new-customer"));
    await page.getByTestId("create-login").waitFor();
    await page.locator('[data-testid=pick-website][data-domain="newshop.example.com"]').waitFor();
    await page.waitForFunction(() => document.querySelector('[data-testid=pick-website][data-domain="newshop.example.com"]')?.hasAttribute("data-checked"), undefined, { timeout: 5000 }).catch(() => {});
    check(`${tag}: back in the job, the username dana is kept`, (await page.getByTestId("login-username").inputValue()) === "dana");
    check(`${tag}: back in the job, the new website is picked and only it`, JSON.stringify(await pickedDomains(page)) === '["newshop.example.com"]', JSON.stringify(await pickedDomains(page)));
    await page.waitForFunction(() => !location.search.includes("new="), undefined, { timeout: 5000 }).catch(() => {});
    check(`${tag}: the job's values left the address once it opened`, pathAndSearch(page) === "/customers", pathAndSearch(page));
    await shot(page, `b-4-back-${width}`);
    await click(page.getByTestId("create-login-submit"));
    await linkStep(page, s, tag, width, "b");
    const sent = createBody(s);
    check(`${tag}: the create sent dana with the new website`, sent.length === 1 && sent[0].body.username === "dana" && JSON.stringify(sent[0].body.websites) === JSON.stringify([id("e")]), JSON.stringify(sent.map((r) => r.body)));
    // New customer, Make a new website, Create website, Continue, Create login, Copy link.
    await click(page.getByTestId("copy-setup-link"));
    console.log(`INFO  ${tag}: clicks for a new website plus its customer login, from Customers: ${clicks.count} (typing not counted)`);
    await context.close();
  }

  // ---- (c) from New website's ready page ----------------------------------------------
  {
    const s = scenario("c", { sites: [bakery, studio, fresh], jobDone: true });
    const { context, page } = await open(s, width, `/websites/jobs/${jobId}`);
    const tag = `(c) from the ready page ${width}`;
    await page.getByTestId("job-succeeded").waitFor();
    const give = page.getByTestId("give-customer-login");
    check(`${tag}: the ready page offers "Give a customer a login to it"`, (await give.innerText()).includes("Give a customer a login to it"));
    check(`${tag}: its address carries the website, never a secret`, (await give.getAttribute("href")) === `/customers?new=1&website=${id("e")}`, await give.getAttribute("href"));
    check(`${tag}: no horizontal overflow`, await noOverflow(page));
    await shot(page, `c-1-ready-${width}`);
    await click(give);
    await page.getByTestId("create-login").waitFor();
    await page.waitForFunction(() => document.querySelector('[data-testid=pick-website][data-domain="newshop.example.com"]')?.hasAttribute("data-checked"), undefined, { timeout: 5000 }).catch(() => {});
    check(`${tag}: the job opens with that website picked`, JSON.stringify(await pickedDomains(page)) === '["newshop.example.com"]', JSON.stringify(await pickedDomains(page)));
    check(`${tag}: and an empty username`, (await page.getByTestId("login-username").inputValue()) === "");
    await shot(page, `c-2-job-${width}`);
    await context.close();
  }

  // ---- (d) dead ends --------------------------------------------------------------------
  const startJob = async (s, user = "dana", pick = "studio.example.com") => {
    const opened = await open(s, width, "/customers");
    await opened.page.getByTestId("new-login").click();
    await opened.page.getByTestId("create-login").waitFor();
    await opened.page.getByTestId("login-username").fill(user);
    await opened.page.locator(`[data-testid=pick-website][data-domain="${pick}"]`).click();
    await opened.page.getByTestId("create-login-submit").click();
    return opened;
  };
  {
    const s = scenario("d-taken", { create: "taken" });
    const { context, page } = await startJob(s);
    const tag = `(d) username taken ${width}`;
    await page.getByTestId("login-username-error").waitFor();
    const text = await page.getByTestId("login-username-error").textContent();
    check(`${tag}: says who has it and what to do`, text.includes("Someone already signs in with the username dana") && text.includes("Choose another username"), text);
    check(`${tag}: focus is on the username`, await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "login-username"));
    await shot(page, `d-taken-${width}`);
    await context.close();
  }
  {
    // The name is on the list read just before the create: said before sending.
    const s = scenario("d-taken-list");
    const opened = await open(s, width, "/customers");
    s.logins = [...s.logins, login("dana", [id("a")])];
    await opened.page.getByTestId("new-login").click();
    await opened.page.getByTestId("login-username").fill("dana");
    await opened.page.locator('[data-testid=pick-website][data-domain="studio.example.com"]').click();
    await opened.page.getByTestId("create-login-submit").click();
    await opened.page.getByTestId("login-username-error").waitFor();
    check(`(d) username taken meanwhile ${width}: found on the fresh read, nothing sent`, createBody(s).length === 0 && (await opened.page.getByTestId("login-username-error").textContent()).includes("Another login has this username"));
    await opened.context.close();
  }
  {
    const s = scenario("d-meanwhile", { meanwhile: true });
    const { context, page } = await startJob(s);
    const tag = `(d) website given meanwhile ${width}`;
    await page.getByTestId("given-meanwhile").waitFor();
    const text = await page.getByTestId("given-meanwhile").textContent();
    check(`${tag}: says what happened, why and the next step`, text.includes("studio.example.com was given to another customer a moment ago") && text.includes("now opens for bob") && text.includes("Next step:") && text.includes("Press Create login again to share it"), text.replace(/\s+/g, " "));
    check(`${tag}: nothing was sent yet`, createBody(s).length === 0);
    check(`${tag}: the list now says studio opens for bob`, (await page.locator('[data-testid=pick-website-note]').allTextContents()).includes("Opens for bob"));
    await shot(page, `d-meanwhile-${width}`);
    await page.getByTestId("create-login-submit").click();
    await page.getByTestId("setup-link-panel").waitFor();
    check(`${tag}: a second press shares it and makes the login`, createBody(s).length === 1);
    await context.close();
  }
  {
    const s = scenario("d-limit", { create: "limit" });
    const { context, page } = await startJob(s);
    const tag = `(d) customer limit at create ${width}`;
    await page.getByTestId("create-login-problem").waitFor();
    const text = await page.getByTestId("create-login-problem").textContent();
    check(`${tag}: says the panel keeps at most 500 and what to remove`, text.includes("already has 500 customer logins") && text.includes("remove a login that is no longer used"), text.replace(/\s+/g, " "));
    check(`${tag}: the server's code is under Technical details`, text.includes("(customer_limit)"));
    await shot(page, `d-limit-${width}`);
    await context.close();
  }
  {
    const s = scenario("d-full", { capacity: 1 });
    const { context, page } = await open(s, width, `/customers?new=1&website=${id("c")}&username=dana`);
    const tag = `(d) list already full ${width}`;
    await page.getByTestId("create-login").waitFor();
    await page.getByTestId("customer-limit").waitFor();
    check(`${tag}: the job says so before anything is typed, and Create login is off`, (await page.getByTestId("customer-limit").textContent()).includes("already has 1 customer logins") && await page.getByTestId("create-login-submit").isDisabled());
    await shot(page, `d-full-${width}`);
    await context.close();
  }
  {
    const s = scenario("d-gone", { create: "gone" });
    const { context, page } = await startJob(s);
    const tag = `(d) website removed meanwhile ${width}`;
    await page.getByText("no longer on this server").first().waitFor();
    const text = await dialog(page).textContent();
    check(`${tag}: says it and that the list was read again`, text.includes("One of the chosen websites is no longer on this server") && text.includes("The list of websites was read again"));
    await shot(page, `d-gone-${width}`);
    await context.close();
  }
  {
    const s = scenario("d-lost", { create: "lost" });
    const { context, page } = await startJob(s);
    const tag = `(d) link lost after the login was made ${width}`;
    await page.getByTestId("made-no-link").waitFor();
    const text = await page.getByTestId("made-no-link").textContent();
    check(`${tag}: says the login exists and the link did not arrive`, text.includes("The login dana was made, but its setup link did not reach this page") && text.includes("The login is on the list now") && text.includes("Make the link again"), text.replace(/\s+/g, " "));
    check(`${tag}: Create login is off, so it is not made twice`, await page.getByTestId("create-login-submit").isDisabled());
    await shot(page, `d-lost-${width}`);
    await page.getByTestId("make-link-again").click();
    await page.getByTestId("setup-link-panel").waitFor();
    const again = s.sent.filter((r) => r.path === "/api/v1/session/customers/dana/setup-link");
    check(`${tag}: Make the link again sent POST .../dana/setup-link with exactly {} (customer_admin.go:298-301)`, again.length === 1 && JSON.stringify(again[0].body) === "{}", JSON.stringify(again.map((r) => r.body)));
    check(`${tag}: and shows the new link`, (await page.getByTestId("setup-link-value").inputValue()).endsWith("t".repeat(43)));
    check(`${tag}: the setup link is in no href`, await linkInNoAddress(page));
    await context.close();
  }

  // ---- (e) bad values in the address are ignored ------------------------------------------
  for (const [label, query] of [["bad-both", "new=1&website=zzzz&username=Bad%21"], ["unknown-id", `new=1&website=${id("9").replace(/9/g, "d")}&username=ab`]]) {
    const s = scenario(`e-${label}`);
    const { context, page } = await open(s, width, `/customers?${query}`);
    const tag = `(e) address ${label} ${width}`;
    await page.getByTestId("create-login").waitFor();
    await page.getByTestId("pick-website").first().waitFor();
    check(`${tag}: the job opens without the bad values`, (await page.getByTestId("login-username").inputValue()) === "" && (await pickedDomains(page)).length === 0);
    if (label === "bad-both") await shot(page, `e-bad-address-${width}`);
    await context.close();
  }

  // ---- (g) the job by keyboard only ------------------------------------------------------
  {
    const s = scenario("g");
    const { context, page } = await open(s, width, "/customers");
    const tag = `(g) keyboard only ${width}`;
    const focusOn = async (testId, extra = "") => {
      for (let i = 0; i < 80; i += 1) {
        const ok = await page.evaluate(([t, e]) => { const a = document.activeElement; return a?.getAttribute("data-testid") === t && (!e || a.getAttribute("data-domain") === e); }, [testId, extra]);
        if (ok) return true;
        await page.keyboard.press("Tab");
      }
      return false;
    };
    let ok = await focusOn("new-login");
    await page.keyboard.press("Enter");
    await page.getByTestId("create-login").waitFor();
    ok = ok && await focusOn("login-username");
    await page.keyboard.type("erin");
    ok = ok && await focusOn("pick-website", "studio.example.com");
    await page.keyboard.press("Space");
    ok = ok && await focusOn("create-login-submit");
    await page.keyboard.press("Enter");
    await page.getByTestId("setup-link-panel").waitFor();
    check(`${tag}: New customer, username, website and Create login all by Tab, Enter and Space`, ok && createBody(s)[0]?.body.username === "erin" && JSON.stringify(createBody(s)[0]?.body.websites) === JSON.stringify([id("c")]));
    check(`${tag}: focus lands on Done in the link step`, await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "hide-setup-link"));
    await page.keyboard.press("Enter");
    await page.getByTestId("customer-dialog").waitFor({ state: "detached" }).catch(() => {});
    check(`${tag}: Done closes the job by keyboard`, (await page.getByTestId("customer-dialog").count()) === 0);
    await context.close();
  }

  // ---- A customer: none of it is offered ----------------------------------------------------
  {
    const s = scenario("customer", { who: customerSession });
    const { context, page } = await open(s, width, `/customers?new=1&website=${id("c")}&username=dana`);
    const tag = `customer ${width}`;
    await page.waitForTimeout(500);
    check(`${tag}: /customers?new=1 opens no New customer job`, (await page.getByTestId("create-login").count()) === 0 && (await page.getByTestId("customer-dialog").count()) === 0);
    check(`${tag}: there is no New customer button`, (await page.getByTestId("new-login").count()) === 0);
    check(`${tag}: no customer-login request was sent`, s.sent.length === 0);
    await shot(page, `customer-customers-${width}`);
    await page.goto(`${base}/websites/jobs/${jobId}?customer=dana`);
    await page.locator("#page-title").waitFor();
    await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
    check(`${tag}: a setup's page offers no customer login`, (await page.getByTestId("give-customer-login").count()) === 0 && (await page.getByTestId("continue-new-customer").count()) === 0);
    await page.goto(`${base}/websites/new?customer=dana`);
    await page.locator("#page-title").waitFor();
    await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
    check(`${tag}: New website does not say it leads to a customer login`, (await page.getByTestId("new-website-for-customer").count()) === 0);
    await context.close();
  }
}

check("no unexpected browser errors", errors.length === 0, errors.slice(0, 3).join(" | "));
await browser.close();
console.log(`${pass} passed, ${fail} failed`);
process.exit(fail ? 1 : 0);
