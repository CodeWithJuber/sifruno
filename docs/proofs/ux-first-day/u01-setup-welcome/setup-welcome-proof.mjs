// Browser proof for unit u01-setup-welcome (batch ux-first-day): a
// customer's setup ends on a welcome (the panel's address with Copy, what
// each sign-in needs, who to ask, buttons to Websites and Account); the
// setup page's refusals and Account's turned-off login name the host; the
// admin's setup-link step has "Copy message". At 390 px (a touch phone) and
// 1440 px.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/auth-api.ts, customers-api.ts, host-contact.ts,
// websites-api.ts, access-api.ts). No panel server, root broker or dev VM
// is involved. Nothing here is a secret: the session token is 43 letters
// "c", the setup link's secret 43 letters "s", the authenticator key a
// textbook example, the password a made-up phrase.
//
//   node setup-welcome-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node setup-welcome-proof.mjs <origin> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));

// ---- Synthetic data -----------------------------------------------------------------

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
const studio = website("c", "studio.example.com");
const login = (username, websites, change = {}) => ({ username, name: "", email: "", websites, disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z", ...change });
const linkSecret = "s".repeat(43);
const panelLink = (secret) => `https://panel.example.com:2083/setup#${secret}`;
const expires = "2026-12-12T10:00:00Z";
const totpKey = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP";
const password = "four unrelated words here";

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customer = (username) => session({ username, role: "customer", routes: customerRoutes });
const problem = (status, error, detail) => ({ type: "about:blank", title: "Error", status, detail, error, authenticated: false });
const setupLinkWrong = "This setup link does not work. It may be cut short, already used, turned off, or more than a day old. Ask whoever sent it for a new link.";
const loginOffServer = "Your panel login was turned off or removed, so you were signed out. Ask your host to turn it on again or to send you a new setup link.";
const ownSessions = { items: [{ id: id("9"), created_at: "2026-12-11T09:00:00Z", expires_at: "2026-12-11T21:00:00Z", current: true, kept_signed_in: false }], capacity: 4, idle_seconds: 1800, kept_idle_seconds: 86400 };

// A scenario is the server's state. who: the session GET /api/v1/session
// answers (null: nobody). sent collects every POST.
function scenario(name, change = {}) {
  return { name, who: null, hostName: "HostLelo", begin: "ok", finish: "ok", account: "ok", logins: [login("alice", [id("a")])], sites: [bakery, studio], sent: [], contactReads: 0, ...change };
}

function answer(s) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const json = (status, body) => route.fulfill({ status, contentType: status >= 400 ? "application/problem+json" : "application/json", headers: { "cache-control": "no-store" }, body: typeof body === "string" ? body : JSON.stringify(body) });
    const body = request.postData() ? JSON.parse(request.postData()) : undefined;
    if (method === "POST") s.sent.push({ path: url.pathname, body, csrf: request.headers()["x-csrf-token"] });
    const p = url.pathname;
    if (p === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (p === "/api/v1/session" && method === "GET") return json(200, s.who ?? { authenticated: false });
    if (p === "/api/v1/session/customer-setup/begin") {
      if (s.begin === "invalid") return json(404, problem(404, "setup_link_invalid", setupLinkWrong));
      return json(200, { username: "alice", secret: totpKey, otpauth_uri: `otpauth://totp/Sifruno:alice?secret=${totpKey}&issuer=Sifruno`, expires_at: "2026-12-11T10:10:00Z" });
    }
    if (p === "/api/v1/session/customer-setup/finish") {
      if (s.finish === "unsaved") return json(503, problem(503, "operator_unavailable", "Your login could not be saved on the server, so nothing changed. Try again; if it keeps failing, tell whoever sent the link."));
      s.who = customer("alice");
      return json(200, s.who);
    }
    if (!s.who) return json(401, problem(401, "unauthorized", "Sign in first."));
    if (p === "/api/v1/host-contact" && method === "GET") { s.contactReads += 1; return json(200, { name: s.hostName, email: "", phone: "", url: "", revision: 1 }); }
    if (p === "/api/v1/websites/sites") return json(200, { sites: s.who.role === "customer" ? [bakery] : s.sites });
    if (p === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [] });
    if (p === "/api/v1/session/passkeys" && method === "GET") {
      if (s.account === "off") return json(401, problem(401, "login_disabled", loginOffServer));
      if (s.account === "ended") return json(401, problem(401, "unauthorized", "Your session ended. Sign in again."));
      return json(200, { available: false, detail: "Passkeys work only at the panel's name over HTTPS.", items: [], capacity: 10 });
    }
    if (p === "/api/v1/session/sessions" && method === "GET") {
      if (s.account === "off") return json(401, problem(401, "login_disabled", loginOffServer));
      return json(200, ownSessions);
    }
    if (p === "/api/v1/session/password" && method === "POST") return json(401, problem(401, "login_disabled", loginOffServer));
    if (p === "/api/v1/session/customers" && method === "GET") return json(200, { items: s.logins, capacity: 500 });
    if (p === "/api/v1/session/customers" && method === "POST") {
      const made = login(body.username, [...body.websites].sort(), { name: body.name ?? "", email: body.email ?? "", setup: "pending", setup_expires_at: expires, created_at: now.toISOString() });
      s.logins = [...s.logins, made];
      return json(200, { ...made, setup_link: panelLink(linkSecret) });
    }
    const relink = /^\/api\/v1\/session\/customers\/([^/]+)\/setup-link$/.exec(p);
    if (relink && method === "POST") {
      const found = s.logins.find((l) => l.username === decodeURIComponent(relink[1]));
      return json(200, { ...found, setup: "pending", setup_expires_at: expires, setup_link: panelLink("t".repeat(43)) });
    }
    return json(404, problem(404, "not_found", "Not found."));
  };
}

// ---- Checks -------------------------------------------------------------------------

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? `  [${String(detail).replace(/\s+/g, " ").slice(0, 400)}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();
const port = new URL(origin).port || "80";
const host = `panel.example.test:${port}`;
const named = `http://${host}`;

// The clipboard: a stand-in in the page (the address above is not a secure
// context, so the browser has none), which keeps what was written and
// refuses while window.__refuseCopy is set. realClipboard: the browser's
// own clipboard on the loopback origin, with permission granted.
async function open(s, width, path, { base = named, realClipboard = false } = {}) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone });
  if (realClipboard) await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin: base });
  else await context.addInitScript(() => {
    window.__copied = [];
    const stand = {
      writeText: async (text) => { if (window.__refuseCopy) throw new DOMException("Write permission denied.", "NotAllowedError"); window.__copied.push(String(text)); },
      readText: async () => window.__copied.at(-1) ?? "",
    };
    Object.defineProperty(Navigator.prototype, "clipboard", { configurable: true, get: () => stand });
  });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${s.name} ${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|503)\b/.test(m.text())) errors.push(`${s.name} ${width}: console: ${m.text()}`); });
  const api = answer(s);
  await context.route(`${base}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith("/api/")) return api(route);
    if (base === named) return route.fulfill({ response: await route.fetch({ url: `${origin}${url.pathname}${url.search}` }) });
    return route.continue();
  });
  await page.goto(`${base}${path}`);
  await page.waitForLoadState("networkidle", { timeout: 5000 }).catch(() => {});
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
const outsideDialog = (page) => page.evaluate(() => {
  const d = document.querySelector('[data-testid="customer-dialog"]');
  if (!d) return undefined;
  const box = d.getBoundingClientRect();
  const out = [];
  for (const el of d.querySelectorAll("*")) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    if (r.right > box.right + 1 || r.left < box.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""}`);
  }
  return out.slice(0, 4);
});
const shot = async (page, name) => {
  await settled(page);
  const out = await outsideDialog(page);
  if (out) check(`${name}: nothing sticks out of the dialog sideways`, out.length === 0, out.join("; "));
  await page.screenshot({ path: join(outDir, `${name}.png`) });
};
const text = async (locator) => ((await locator.textContent()) ?? "").replace(/\s+/g, " ").trim();
const focusedTestId = (page) => page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? document.activeElement?.tagName ?? "");
const copied = (page) => page.evaluate(() => window.__copied ?? []);
const waitStatus = (page, testId, prefix) => page.waitForFunction(([t, p]) => (document.querySelector(`[data-testid="${t}"]`)?.textContent ?? "").startsWith(p), [testId, prefix], { timeout: 4000 }).catch(() => {});
const retired = /whoever runs this server|whoever gave you|whoever sent|hosting provider/i;

async function finishSetup(page) {
  await page.getByTestId("customer-setup-qr").waitFor({ timeout: 15000 });
  await page.locator("#customer-password").fill(password);
  await page.locator("#customer-code").fill("123456");
  await page.getByTestId("customer-setup-submit").click();
}

async function welcomeChecks(page, s, width, tag, { hostWords, address }) {
  await page.getByTestId("customer-setup-welcome").waitFor({ timeout: 10000 });
  await page.waitForFunction(() => document.activeElement?.id === "setup-welcome-heading", undefined, { timeout: 3000 }).catch(() => {});
  check(`${tag}: the welcome appears after Finish setup`, await page.getByTestId("customer-setup-welcome").isVisible());
  check(`${tag}: its heading has focus on arrival`, await page.evaluate(() => document.activeElement?.id === "setup-welcome-heading"), await focusedTestId(page));
  check(`${tag}: the heading says the login is ready`, (await text(page.getByTestId("setup-welcome-heading"))) === "Your login is ready");
  check(`${tag}: the address stays /setup, with no secret in it`, new URL(page.url()).pathname === "/setup" && !page.url().includes("#"), page.url());
  const finishes = s.sent.filter((r) => r.path === "/api/v1/session/customer-setup/finish");
  check(`${tag}: one finish was sent with exactly {token, password, totp_code}, as before`, finishes.length === 1 && JSON.stringify(Object.keys(finishes[0].body).sort()) === '["password","token","totp_code"]' && finishes[0].body.token === linkSecret && finishes[0].body.totp_code === "123456", JSON.stringify(finishes.map((f) => Object.keys(f.body))));
  check(`${tag}: the panel's address is shown in full`, (await page.getByTestId("setup-welcome-address").inputValue()) === address, await page.getByTestId("setup-welcome-address").inputValue());
  check(`${tag}: it says to sign in there next time and to bookmark it`, (await text(page.getByTestId("customer-setup-welcome"))).includes("Sign in here next time") && (await text(page.getByTestId("setup-welcome-bookmark"))).startsWith("Bookmark this address"));
  const needs = await page.getByTestId("setup-welcome-needs").locator("li").allTextContents();
  check(`${tag}: it lists what each sign-in needs: username, password, the app's code`, needs.length === 3 && needs[0] === "Your username: alice" && needs[1] === "Your password" && needs[2].includes("6-digit code from the authenticator app"), needs.join(" | "));
  check(`${tag}: it says a passkey can be added on Account`, (await text(page.getByTestId("setup-welcome-passkey"))).includes("You can add one on Account."));
  const lost = await text(page.getByTestId("setup-welcome-lost"));
  check(`${tag}: it says who to ask on a lost phone or password: ${hostWords}`, lost.startsWith(`Ask ${hostWords} for a new setup link.`), lost);
  check(`${tag}: no retired phrase for the host`, !retired.test(await text(page.getByTestId("customer-setup-welcome"))));
  check(`${tag}: the buttons go to Websites and Account`, (await page.getByTestId("setup-welcome-websites").getAttribute("href")) === "/websites" && (await page.getByTestId("setup-welcome-account").getAttribute("href")) === "/account");
  // At 390 the menu (with "Signed in as") is closed; the session the shell
  // holds is checked through the server's answer instead.
  if (width < 768) check(`${tag}: the shell is signed in as alice (menu closed at ${width}: the session answer says alice)`, s.who?.username === "alice" && (await page.locator("#customer-password").count()) === 0);
  else check(`${tag}: the shell is signed in as alice`, (await text(page.getByTestId("signed-in-as").first())).includes("alice"), await text(page.getByTestId("signed-in-as").first()));
  check(`${tag}: no horizontal overflow`, await noOverflow(page));
}

for (const width of [1440, 390]) {
  // ---- (a) setup finishes into the welcome, host named -----------------------------
  {
    const s = scenario("a");
    const { context, page } = await open(s, width, `/setup#${linkSecret}`);
    const tag = `(a) welcome, host named ${width}`;
    await finishSetup(page);
    await page.waitForFunction(() => document.querySelector('[data-testid="setup-welcome-lost"]')?.textContent?.includes("HostLelo"), undefined, { timeout: 5000 }).catch(() => {});
    await welcomeChecks(page, s, width, tag, { hostWords: "HostLelo (your host)", address: named });
    check(`${tag}: the host's name was read once the login was signed in`, s.contactReads >= 1, `${s.contactReads} reads`);
    await shot(page, `a-1-welcome-named-${width}`);

    await page.getByTestId("copy-panel-address").click();
    await waitStatus(page, "copy-panel-address-status", "Copied");
    check(`${tag}: Copy address copies the address and says Copied`, (await copied(page)).at(-1) === named && (await text(page.getByTestId("copy-panel-address-status"))) === "Copied", JSON.stringify(await copied(page)));
    await page.evaluate(() => { window.__refuseCopy = true; });
    await page.getByTestId("copy-panel-address").click();
    await waitStatus(page, "copy-panel-address-status", "Copy failed");
    const refused = await text(page.getByTestId("copy-panel-address-status"));
    check(`${tag}: a refused copy says so and selects the address for the keyboard`, refused === "Copy failed. The address is selected: press Ctrl+C or ⌘C." && await page.evaluate(() => { const a = document.activeElement; return a?.id === "setup-welcome-address" && a.selectionStart === 0 && a.selectionEnd === a.value.length; }), refused);
    await shot(page, `a-2-copy-refused-${width}`);
    await page.evaluate(() => { window.__refuseCopy = false; });

    // A reload keeps the welcome (kept for this tab).
    await page.reload();
    await page.getByTestId("customer-setup-welcome").waitFor({ timeout: 10000 });
    await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
    await page.waitForFunction(() => document.activeElement?.id === "setup-welcome-heading", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: a reload shows the welcome again, heading focused`, await page.getByTestId("customer-setup-welcome").isVisible() && await page.evaluate(() => document.activeElement?.id === "setup-welcome-heading"));
    check(`${tag}: after the reload there is no "needs the whole setup link" dead end`, (await page.getByTestId("customer-setup-missing").count()) === 0);

    // Keyboard only: from the heading, Tab reaches the address, Copy address,
    // then Go to your websites; Enter opens /websites.
    const order = [];
    for (let i = 0; i < 6; i += 1) { await page.keyboard.press("Tab"); order.push(await focusedTestId(page)); if (order.at(-1) === "setup-welcome-websites") break; }
    check(`${tag}: Tab from the heading goes address, Copy address, Go to your websites`, order.join(",") === "setup-welcome-address,copy-panel-address,setup-welcome-websites", order.join(","));
    await page.keyboard.press("Enter");
    await page.waitForURL((u) => u.pathname === "/websites", { timeout: 5000 }).catch(() => {});
    check(`${tag}: Enter on Go to your websites lands on /websites`, new URL(page.url()).pathname === "/websites", page.url());
    await page.getByText("bakery.example.com").first().waitFor({ timeout: 8000 }).catch(() => {});
    check(`${tag}: Websites lists alice's website`, await page.getByText("bakery.example.com").first().isVisible().catch(() => false));
    await shot(page, `a-3-websites-${width}`);
    // Back comes to the welcome again, not to a dead end.
    await page.goBack();
    await page.getByTestId("customer-setup-welcome").waitFor({ timeout: 5000 }).catch(() => {});
    check(`${tag}: Back from Websites shows the welcome again`, await page.getByTestId("customer-setup-welcome").isVisible().catch(() => false));
    await page.getByTestId("setup-welcome-account").click();
    await page.waitForURL((u) => u.pathname === "/account", { timeout: 5000 }).catch(() => {});
    await page.getByTestId("customer-account").waitFor({ timeout: 5000 }).catch(() => {});
    check(`${tag}: Add a passkey on Account lands on /account`, new URL(page.url()).pathname === "/account" && await page.getByTestId("customer-account").isVisible().catch(() => false), page.url());
    check(`${tag}: Account names the host for a lost phone or password`, (await text(page.getByTestId("account-lost"))) === "Lost your phone or password? Ask HostLelo (your host) for a new setup link.", await text(page.getByTestId("account-lost")));
    await context.close();
  }

  // ---- (b) host unnamed ----------------------------------------------------------------
  {
    const s = scenario("b", { hostName: "" });
    const { context, page } = await open(s, width, `/setup#${linkSecret}`);
    const tag = `(b) welcome, host unnamed ${width}`;
    await finishSetup(page);
    await page.getByTestId("customer-setup-welcome").waitFor({ timeout: 10000 });
    await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
    await welcomeChecks(page, s, width, tag, { hostWords: "your host", address: named });
    check(`${tag}: no host name in brackets`, !(await text(page.getByTestId("setup-welcome-lost"))).includes("("));
    await shot(page, `b-1-welcome-unnamed-${width}`);
    await context.close();
  }

  // ---- (c) someone was signed in: the page stays mounted ----------------------------------
  {
    const s = scenario("c", { who: customer("bob") });
    const { context, page } = await open(s, width, `/setup#${linkSecret}`);
    const tag = `(c) someone was signed in ${width}`;
    await page.getByTestId("setup-replaces-session").waitFor({ timeout: 10000 });
    check(`${tag}: the page warns that bob will be signed out`, (await text(page.getByTestId("setup-replaces-session"))).includes("bob"));
    await finishSetup(page);
    await welcomeChecks(page, s, width, tag, { hostWords: "HostLelo (your host)", address: named });
    check(`${tag}: the warning is gone with the welcome`, (await page.getByTestId("setup-replaces-session").count()) === 0);
    await context.close();
  }

  // ---- (d) the setup page's refusals name the host ---------------------------------------------
  {
    const s = scenario("d1", { who: customer("bob"), begin: "invalid" });
    const { context, page } = await open(s, width, `/setup#${linkSecret}`);
    const tag = `(d1) used link, host named ${width}`;
    await page.getByTestId("customer-setup-problem").waitFor({ timeout: 10000 });
    await page.waitForFunction(() => document.querySelector('[data-testid="customer-setup-problem"]')?.textContent?.includes("HostLelo"), undefined, { timeout: 5000 }).catch(() => {});
    const words = await text(page.getByTestId("customer-setup-problem"));
    check(`${tag}: the next step names the host`, words.includes("Next step: Ask HostLelo (your host) for a new link, then open the new one."), words);
    check(`${tag}: the server's reason reads the host too, never "whoever sent it"`, words.includes("Ask HostLelo (your host) for a new link.") && !retired.test(words), words);
    check(`${tag}: what happened and the code under Technical details`, words.startsWith("This setup link does not work") && words.includes("HTTP 404 (setup_link_invalid)"), words);
    check(`${tag}: no horizontal overflow`, await noOverflow(page));
    await shot(page, `d1-refusal-named-${width}`);
    await context.close();
  }
  {
    const s = scenario("d2", { begin: "invalid" });
    const { context, page } = await open(s, width, `/setup#${linkSecret}`);
    const tag = `(d2) used link, nobody signed in ${width}`;
    await page.getByTestId("customer-setup-problem").waitFor({ timeout: 10000 });
    const words = await text(page.getByTestId("customer-setup-problem"));
    check(`${tag}: without a session the host's name cannot be read, so it says "your host"`, words.includes("Next step: Ask your host for a new link, then open the new one.") && words.includes("Ask your host for a new link.") && !retired.test(words) && s.contactReads === 0, words);
    await shot(page, `d2-refusal-unnamed-${width}`);
    await context.close();
  }
  {
    const s = scenario("d3", { who: customer("bob"), finish: "unsaved" });
    const { context, page } = await open(s, width, `/setup#${linkSecret}`);
    const tag = `(d3) finish not saved, host named ${width}`;
    await page.waitForFunction(() => document.querySelector('[data-testid="setup-replaces-session"]'), undefined, { timeout: 5000 }).catch(() => {});
    await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
    await finishSetup(page);
    await page.getByTestId("customer-setup-problem").waitFor({ timeout: 10000 });
    const words = await text(page.getByTestId("customer-setup-problem"));
    check(`${tag}: the step names the host, and the reason too`, words.includes("Next step: Try again in a minute. If it keeps failing, tell HostLelo (your host).") && words.includes("if it keeps failing, tell HostLelo (your host).") && !retired.test(words), words);
    check(`${tag}: no welcome without a finished setup`, (await page.getByTestId("customer-setup-welcome").count()) === 0);
    await context.close();
  }
  {
    const s = scenario("d4", { who: customer("bob") });
    const { context, page } = await open(s, width, "/setup");
    const tag = `(d4) link without its code ${width}`;
    await page.getByTestId("customer-setup-missing").waitFor({ timeout: 10000 });
    await page.waitForFunction(() => document.querySelector('[data-testid="customer-setup-missing"]')?.textContent?.includes("HostLelo"), undefined, { timeout: 5000 }).catch(() => {});
    const words = await text(page.getByTestId("customer-setup-missing"));
    check(`${tag}: the next step names the host`, words.includes("ask HostLelo (your host) for a new one."), words);
    check(`${tag}: someone already set up is shown where to sign in`, words.includes(`Already set up your login? Sign in at ${named}.`) && (await page.getByTestId("setup-missing-sign-in").locator("a").getAttribute("href")) === "/", words);
    check(`${tag}: bob's session sees no welcome of someone else`, (await page.getByTestId("customer-setup-welcome").count()) === 0);
    await shot(page, `d4-missing-${width}`);
    await context.close();
  }

  // ---- (e) Account: a login turned off -----------------------------------------------------------
  {
    const s = scenario("e", { who: customer("alice"), account: "off" });
    const { context, page } = await open(s, width, "/account");
    const tag = `(e) Account, login turned off ${width}`;
    await page.getByTestId("passkeys-load-problem").waitFor({ timeout: 10000 });
    await page.waitForFunction(() => document.querySelector('[data-testid="passkeys-load-problem"]')?.textContent?.includes("HostLelo"), undefined, { timeout: 5000 }).catch(() => {});
    const words = await text(page.getByTestId("passkeys-load-problem"));
    check(`${tag}: it says sign-in is off and this browser was signed out`, words.includes("Sign-in is off for your login, or your login was removed, so this browser was signed out."), words);
    check(`${tag}: the next step is the host, by name, not "sign in again"`, words.includes("Next step: Ask HostLelo (your host) to turn sign-in on again or to send you a new setup link.") && !words.includes("sign in again") && !words.includes("Reload the page"), words);
    check(`${tag}: the code is under Technical details`, words.includes("HTTP 401 (login_disabled)"));
    await shot(page, `e-1-account-off-${width}`);
    await page.getByTestId("open-change-password").click();
    await page.getByTestId("account-password-form").waitFor();
    await page.getByTestId("current-password").fill(password);
    await page.getByTestId("new-password").fill("another four words here");
    await page.getByTestId("password-code").fill("654321");
    await page.getByTestId("change-password-submit").click();
    await page.getByTestId("password-problem").waitFor({ timeout: 5000 });
    const changed = await text(page.getByTestId("password-problem"));
    check(`${tag}: a password change refused the same way gives the same next step`, changed.startsWith("Your password was not changed") && changed.includes("Next step: Ask HostLelo (your host) to turn sign-in on again or to send you a new setup link."), changed);
    await shot(page, `e-2-account-off-password-${width}`);
    await context.close();
  }
  {
    const s = scenario("e2", { who: customer("alice"), account: "ended" });
    const { context, page } = await open(s, width, "/account");
    const tag = `(e2) Account, session ended (unchanged) ${width}`;
    await page.getByTestId("passkeys-load-problem").waitFor({ timeout: 10000 });
    const words = await text(page.getByTestId("passkeys-load-problem"));
    check(`${tag}: an ended session still says to reload and sign in again`, words.includes("Next step: Reload the page and sign in again.") && words.includes("HTTP 401 (unauthorized)"), words);
    await context.close();
  }

  // ---- (f) admin: Copy message on the setup link step ----------------------------------------------
  {
    const s = scenario("f", { who: adminSession });
    const { context, page } = await open(s, width, "/customers");
    const tag = `(f) New customer, Copy message ${width}`;
    await page.getByTestId("new-login").click();
    await page.getByTestId("create-login").waitFor();
    await page.getByTestId("login-username").fill("dana");
    await page.getByTestId("customer-name").fill("Dana Fischer");
    await page.locator('[data-testid=pick-website][data-domain="studio.example.com"]').click();
    await page.getByTestId("create-login-submit").click();
    await page.getByTestId("setup-link-panel").waitFor({ timeout: 10000 });
    const link = await page.getByTestId("setup-link-value").inputValue();
    check(`${tag}: the last step shows the link and both Copy link and Copy message`, link === panelLink(linkSecret) && await page.getByTestId("copy-setup-link").isVisible() && await page.getByTestId("copy-setup-message").isVisible(), link);
    await page.getByTestId("copy-setup-link").click();
    await waitStatus(page, "setup-link-panel", "");
    await page.waitForTimeout(150);
    check(`${tag}: Copy link still copies the link alone`, (await copied(page)).at(-1) === link, JSON.stringify((await copied(page)).at(-1)));
    await page.getByTestId("copy-setup-message").click();
    await waitStatus(page, "copy-setup-message-status", "Copied");
    const message = (await copied(page)).at(-1) ?? "";
    check(`${tag}: Copy message says Copied`, (await text(page.getByTestId("copy-setup-message-status"))) === "Copied");
    check(`${tag}: the message greets the customer by the name kept`, message.split("\n")[0] === "Hello Dana Fischer,", message.split("\n")[0]);
    check(`${tag}: the message holds the link on its own line`, message.split("\n").includes(link));
    check(`${tag}: the message says it works once for 24 hours`, message.includes("The link works once, and only for 24 hours."));
    check(`${tag}: the message says to have an authenticator app on the phone`, message.includes("have an authenticator app on your phone"));
    check(`${tag}: the message gives the username`, message.includes("Your username is dana."));
    check(`${tag}: the message says where to sign in afterwards: the link's own address`, message.includes("After setup, sign in here: https://panel.example.com:2083"));
    check(`${tag}: the message has no retired phrase and no internal words`, !retired.test(message) && !/TOTP|2FA|\bOTP\b/.test(message));
    check(`${tag}: the message shown matches what was copied`, (await page.getByTestId("setup-message-text").inputValue()) === message);
    check(`${tag}: the link is still in no href, and there is no mailto`, await page.evaluate((secret) => ![...document.querySelectorAll("[href], [src], [action], [formaction]")].some((el) => { const v = el.getAttribute("href") ?? el.getAttribute("src") ?? el.getAttribute("action") ?? el.getAttribute("formaction") ?? ""; return v.includes(secret) || v.startsWith("mailto:"); }), linkSecret));
    await shot(page, `f-1-copy-message-${width}`);
    // A refused copy: the message is shown and selected for the keyboard.
    await page.evaluate(() => { window.__refuseCopy = true; });
    await page.getByTestId("copy-setup-message").click();
    await waitStatus(page, "copy-setup-message-status", "Copy failed");
    const refused = await text(page.getByTestId("copy-setup-message-status"));
    check(`${tag}: a refused copy says so and where the message is`, refused === "Copy failed. The message is selected below: press Ctrl+C or ⌘C.", refused);
    check(`${tag}: the message opens, focused and wholly selected`, await page.evaluate(() => { const d = document.querySelector('[data-testid="setup-message-details"]'); const a = document.activeElement; return d?.open === true && a?.getAttribute("data-testid") === "setup-message-text" && a.selectionStart === 0 && a.selectionEnd === a.value.length; }));
    check(`${tag}: the link's own copy status is not touched by it`, (await page.getByTestId("setup-link-panel").locator('[role="status"]').first().textContent() ?? "").trim() !== refused);
    check(`${tag}: no horizontal overflow`, await noOverflow(page));
    await shot(page, `f-2-copy-message-refused-${width}`);
    await page.evaluate(() => { window.__refuseCopy = false; });
    await page.getByTestId("hide-setup-link").click();

    // New setup link (a login without a name): the greeting is the username.
    s.logins = [login("erin", [id("c")], { setup: "expired", setup_expires_at: "2026-12-01T00:00:00Z" }), ...s.logins];
    await page.reload();
    await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
    const row = page.locator('[data-testid="login-row"][data-username="erin"]');
    await row.getByTestId("login-actions").click();
    await page.getByTestId("new-link").click();
    await page.getByTestId("confirm-link").click();
    await page.getByTestId("setup-link-panel").waitFor({ timeout: 10000 });
    await page.getByTestId("copy-setup-message").click();
    await waitStatus(page, "copy-setup-message-status", "Copied");
    const erin = (await copied(page)).at(-1) ?? "";
    check(`(f) New setup link ${width}: Copy message is there and greets by the username when no name is kept`, erin.split("\n")[0] === "Hello erin," && erin.includes(panelLink("t".repeat(43))), erin.split("\n")[0]);
    await page.getByTestId("hide-setup-link").click();
    // Reset sign-in (a login that finished setup) shows the same step.
    const alice = page.locator('[data-testid="login-row"][data-username="alice"]');
    await alice.getByTestId("login-actions").click();
    await page.getByTestId("new-link").click();
    await page.getByTestId("confirm-link").click();
    await page.getByTestId("setup-link-panel").waitFor({ timeout: 10000 });
    check(`(f) Reset sign-in ${width}: the link step has Copy message too`, await page.getByTestId("copy-setup-message").isVisible());
    await context.close();
  }
}

// ---- The browser's own clipboard, on the loopback origin (a secure context) ---------------------
{
  const s = scenario("real-welcome");
  const { context, page } = await open(s, 1440, `/setup#${linkSecret}`, { base: origin, realClipboard: true });
  await finishSetup(page);
  await page.getByTestId("customer-setup-welcome").waitFor({ timeout: 10000 });
  await page.getByTestId("copy-panel-address").click();
  await waitStatus(page, "copy-panel-address-status", "Copied");
  const read = await page.evaluate(() => navigator.clipboard.readText());
  check(`real clipboard 1440: Copy address puts ${origin} on the clipboard`, read === origin, read);
  await context.close();
}
{
  const s = scenario("real-message", { who: adminSession });
  const { context, page } = await open(s, 1440, "/customers", { base: origin, realClipboard: true });
  await page.getByTestId("new-login").click();
  await page.getByTestId("login-username").fill("dana");
  await page.locator('[data-testid=pick-website][data-domain="studio.example.com"]').click();
  await page.getByTestId("create-login-submit").click();
  await page.getByTestId("setup-link-panel").waitFor({ timeout: 10000 });
  await page.getByTestId("copy-setup-message").click();
  await waitStatus(page, "copy-setup-message-status", "Copied");
  const read = await page.evaluate(() => navigator.clipboard.readText());
  check("real clipboard 1440: Copy message puts the whole message on the clipboard (no name kept: the username)", read.startsWith("Hello dana,\n") && read.includes(panelLink(linkSecret)) && read.includes("24 hours") && read.includes("authenticator app on your phone") && read.includes("After setup, sign in here: https://panel.example.com:2083"), read.split("\n")[0]);
  await context.close();
}

check("no unexpected browser errors", errors.length === 0, errors.slice(0, 3).join(" | "));
await browser.close();
console.log(`${pass} passed, ${fail} failed`);
process.exit(fail ? 1 : 0);
