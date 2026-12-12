// Browser proof for unit u01-own-sessions (batch ux-own-account): on the
// Account page a customer sees where its login is signed in (this browser
// marked, when each started, whether it is kept signed in, when it ends) and
// signs one other session out, or all of them, each after a confirmation;
// its errors give what happened, why, its own next step or its host, and
// Technical details. An admin reads one line linking to Security; an admin
// viewing as a customer reads that the sessions are the customer's own and
// sends no request for them. Also the two wording fixes on Account: a
// customer's next step names its host, an admin's is its own.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept. The
// session routes are answered as internal/operator/sessions.go answers them
// after this unit: a customer reads and ends only its own login's sessions
// (capacity 4), another's handle answers 404 session_not_found, its own
// handle 409 current_session, and an admin viewing as a customer 403
// admin_only. The API's table gate is applied from the routes file given
// (adminOnly answers a restricted session 403 customer_not_allowed). No
// panel server, no root broker and no dev VM. Nothing here is a secret: the
// CSRF value is 43 letters "c"; names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node own-sessions-proof.mjs <origin> <out-dir> <patched customer-routes.json> <base customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, patchedFile, baseFile] = process.argv.slice(2);
if (!origin || !outDir || !patchedFile || !baseFile) { console.error("usage: node own-sessions-proof.mjs <origin> <out-dir> <patched routes.json> <base routes.json>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

function tableFrom(file) {
  const table = JSON.parse(readFileSync(file, "utf8"));
  const open = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
  const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
    const [method, path] = key.split(" ");
    return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
  });
  return { table, open, routeOf: (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key };
}
const patched = tableFrom(patchedFile);
const base = tableFrom(baseFile);
const sessionRoutes = ["GET /api/v1/session/sessions", "POST /api/v1/session/sessions/{id}/revoke", "POST /api/v1/session/revoke-others"];

// ---- Synthetic data ---------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const hour = 3600_000;
const iso = (ms) => new Date(ms).toISOString().replace(/\.000Z$/, "Z");
const hid = (n, fill = "a") => `${n.toString(16).padStart(2, "0")}${fill.repeat(30)}`;
const gib = 1024 ** 3;
const website = (n, domain) => ({
  account_id: hid(n), username: `acct${n}`, domain, kind: "php", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "",
  url: `https://${domain}/`, admin_url: "", created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(0.4 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: gib, traffic_complete: true },
  aliases: [], redirect_count: 0,
});
// owner: "alice" (the customer), "bob" (another customer) or "admin";
// viewer: the admin's session viewing as alice.
const entry = (n, owner, created, kept) => ({ id: hid(n, "b"), owner, created_at: created, expires_at: iso(Date.parse(created) + (kept ? 7 * 24 : 12) * hour), kept_signed_in: kept });
const sessions = () => [
  entry(1, "alice", "2026-12-11T08:00:00Z", true), // this browser, kept
  entry(2, "alice", "2026-12-11T06:15:00Z", false), // another, 12 hours
  entry(3, "alice", "2026-12-09T21:05:00Z", true), // another, kept
  entry(4, "bob", "2026-12-11T07:00:00Z", false),
  entry(5, "admin", "2026-12-11T09:00:00Z", false),
  entry(6, "viewer", "2026-12-11T09:30:00Z", false),
];
const currentOf = { alice: hid(1, "b"), admin: hid(5, "b"), viewer: hid(6, "b") };

const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-18T08:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = (t = patched) => session({ username: "alice", role: "customer", routes: t.open });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "alice", routes: patched.open });
const problem = (status, title, detail, error = "") => ({ type: "about:blank", title, status, detail, error });
const hostContact = { name: "HostLelo", email: "help@example.com", phone: "", url: "", revision: 2 };

// fail: "METHOD path-pattern" -> { status, error, detail } or "abort",
// answered once. gone: handles ended elsewhere after the page read them.
function world(who, change = {}) {
  return { who, t: patched, sessions: sessions(), sent: [], unanswered: [], fail: new Map(), ...change };
}
const whoKey = (who) => (who.view_as ? "viewer" : who.role === "customer" ? who.username : "admin");

async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const key = w.t.routeOf(method, path);
    const access = key ? w.t.table[key] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const limited = w.who.role === "customer" || Boolean(w.who.view_as);
    w.sent.push({ method, path, key, access, limited, csrf: request.headers()["x-csrf-token"] === csrf, at: Date.now() });
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (limited && access === "adminOnly") return json(403, problem(403, "Forbidden", "Your login cannot use this part of the panel.", "customer_not_allowed"), "application/problem+json");
    const failure = key && w.fail.get(key);
    if (failure) {
      w.fail.delete(key);
      if (failure === "abort") return route.abort("connectionreset");
      return json(failure.status, problem(failure.status, "Error", failure.detail ?? "", failure.error ?? ""), "application/problem+json");
    }
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, hostContact);
    if (path === "/api/v1/session/passkeys" && method === "GET") return json(200, { items: [], capacity: 10, available: true });
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [website(1, "alpha.example.com"), website(2, "bravo.example.com")] });
    // The session list and its sign-outs, as sessions.go answers them.
    const me = whoKey(w.who);
    const manages = (e) => (me === "viewer" ? false : w.who.role === "customer" ? e.owner === me : e.owner === "admin" || e.owner === "viewer");
    if (sessionRoutes.includes(key) && me === "viewer") return json(403, problem(403, "Forbidden", "You are viewing the panel as a customer. Go back to your admin view first, then try again.", "admin_only"), "application/problem+json");
    if (key === "GET /api/v1/session/sessions") {
      const items = w.sessions.filter(manages).map((e) => ({ id: e.id, created_at: e.created_at, expires_at: e.expires_at, current: e.id === currentOf[me], kept_signed_in: e.kept_signed_in }));
      return json(200, { items, capacity: w.who.role === "customer" ? 4 : 128, idle_seconds: 1800, kept_idle_seconds: 86400 });
    }
    if (sessionRoutes.includes(key) && request.headers()["x-csrf-token"] !== csrf) return json(403, problem(403, "Forbidden", "CSRF token required", "csrf_invalid"), "application/problem+json");
    if (key === "POST /api/v1/session/sessions/{id}/revoke") {
      const id = path.split("/")[5];
      if (id === currentOf[me]) return json(409, problem(409, "Conflict", "Use logout for the current session", "current_session"), "application/problem+json");
      const at = w.sessions.findIndex((e) => e.id === id && manages(e));
      if (at < 0) return json(404, problem(404, "Not Found", "Managed session not found", "session_not_found"), "application/problem+json");
      w.sessions.splice(at, 1);
      return json(200, { revoked_count: 1 });
    }
    if (key === "POST /api/v1/session/revoke-others") {
      const before = w.sessions.length;
      w.sessions = w.sessions.filter((e) => e.id === currentOf[me] || !manages(e));
      return json(200, { revoked_count: before - w.sessions.length });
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
  page.on("console", (msg) => { if (msg.type() === "error" && !/\b(403|404|409|503)\b|ERR_CONNECTION_RESET/.test(msg.text())) errors.push(`${width} ${path}: console: ${msg.text()}`); });
  await serve(page, w);
  await page.goto(`${origin}${path}`);
  await page.getByTestId(marker).first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}
const settled = async (page) => {
  await page.evaluate(() => Promise.all(document.getAnimations().filter((a) => Number.isFinite(a.effect?.getComputedTiming?.().endTime ?? Infinity)).map((a) => a.finished.catch(() => {})))).catch(() => {});
  await page.waitForTimeout(200);
};
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
// Viewport shots: the shell's sidebar, top bar and skip link are fixed, and a
// full-page shot draws them in the middle of the page. at scrolls a part of
// the page into view first; without it the shot is of the top (or of an
// open dialog, which is fixed too).
const shot = async (page, name, at) => {
  if (at) await page.locator(at).first().evaluate((el) => el.scrollIntoView({ block: "start" }));
  else if (!(await page.getByRole("dialog").count())) await page.evaluate(() => window.scrollTo(0, 0));
  await settled(page);
  await page.screenshot({ path: join(outDir, `${name}.png`) });
};
const sectionShot = async (page, name) => { await settled(page); await page.getByTestId("own-sessions").screenshot({ path: join(outDir, `${name}.png`) }); };
const text = (locator) => locator.first().evaluate((el) => (el.textContent ?? "").replace(/\s+/g, " ").trim());
const focusedTestId = (page) => page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? document.activeElement?.id ?? document.activeElement?.tagName);
const waitFocus = (page, fn, arg) => page.waitForFunction(fn, arg, { timeout: 5000 }).then(() => true, () => false);
const rows = (page) => page.getByTestId("own-session-row");
const sessionCalls = (w) => w.sent.filter((s) => sessionRoutes.includes(s.key));
// Every request a restricted page sent is one the table lets through. The
// shell's server readings (platform, server, services) used to go out once
// at first paint, before the shell had read the session; since ux-attention
// they wait for the sign-in check (AppShell.tsx readingsAllowed), so a
// customer sends none. They are counted apart, in shellFirstPaint, and
// checked once to be sent not at all.
const firstPaint = /^\/api\/v1\/(platform|server|services)$/;
const refused = (w) => w.sent.filter((s) => s.limited && (!s.key || s.access === "adminOnly") && !firstPaint.test(s.path)).map((s) => `${s.method} ${s.path}`);
const shellFirstPaint = (w) => w.sent.filter((s) => firstPaint.test(s.path)).map((s) => `${s.method} ${s.path}`);
async function problemParts(alert) {
  const all = await text(alert);
  const title = await text(alert.locator("[data-slot=alert-title]"));
  const tech = await alert.locator("details").evaluate((d) => d.textContent ?? "").catch(() => "");
  return { all, title, tech };
}

// ---- 1. A customer with three sessions: the list --------------------------------------------

for (const width of [390, 1440]) {
  const tag = `customer ${width} list`;
  const w = world(customerSession());
  const { context, page } = await open(w, width, "/account", "own-sessions-list");
  await rows(page).nth(2).waitFor();
  const n = await rows(page).count();
  check(`${tag}: three sessions, all alice's own`, n === 3, `${n}`);
  const names = await page.getByTestId("own-session-name").allTextContents();
  check(`${tag}: this browser first, then newest first`, names[0] === "This browser" && /^Signed in 11 Dec 2026, 06:15$/.test(names[1]) && /^Signed in 9 Dec 2026, 21:05$/.test(names[2]), names.join(" | "));
  const current = rows(page).nth(0);
  check(`${tag}: this browser is marked current and kept signed in`, (await current.getAttribute("data-current")) === "true" && (await current.getAttribute("data-kept")) === "true" && (await text(current)).includes("Kept signed in"));
  const meta = await page.getByTestId("own-session-meta").allTextContents();
  check(`${tag}: this browser says when it signed in and when it ends`, /^Signed in 08:00\. Ends after 1 day unused, and by 18 Dec 2026, 08:00 at the latest\.$/.test(meta[0].replace(/\s+/g, " ").trim()), meta[0]);
  check(`${tag}: a 12-hour session ends after 30 minutes unused, by its hard limit today`, /^Ends after 30 minutes unused, and by 18:15 at the latest\.$/.test(meta[1].replace(/\s+/g, " ").trim()), meta[1]);
  check(`${tag}: a kept session ends after 1 day unused`, /^Ends after 1 day unused, and by 16 Dec 2026, 21:05 at the latest\.$/.test(meta[2].replace(/\s+/g, " ").trim()), meta[2]);
  check(`${tag}: kept and not kept are marked`, (await rows(page).nth(1).getAttribute("data-kept")) === null && (await rows(page).nth(2).getAttribute("data-kept")) === "true");
  check(`${tag}: a Sign out button on each other session only`, (await page.getByTestId("own-session-signout").count()) === 2 && (await current.getByTestId("own-session-signout").count()) === 0);
  check(`${tag}: Sign out everywhere else is on`, await page.getByTestId("own-sessions-revoke-others").isEnabled());
  const names2 = await page.getByTestId("own-session-signout").evaluateAll((els) => els.map((e) => (e.textContent ?? "").trim()));
  check(`${tag}: each Sign out names its session for a screen reader`, /^Sign out the session signed in 11 Dec 2026, 06:15$/.test(names2[0]), names2.join(" | "));
  check(`${tag}: no other person's session is read`, !(await page.content()).includes(hid(4, "b")) && !(await page.content()).includes(hid(5, "b")));
  check(`${tag}: the heading is "Where you are signed in"`, (await text(page.locator("#own-sessions-heading"))) === "Where you are signed in");
  check(`${tag}: the admin's line and the view-as line are not shown`, (await page.getByTestId("account-sessions-admin").count()) === 0 && (await page.getByTestId("account-sessions-view-as").count()) === 0);
  check(`${tag}: no horizontal overflow`, await noOverflow(page));
  if (width < 768) {
    const heights = await page.locator("[data-testid=own-session-signout], [data-testid=own-sessions-revoke-others]").evaluateAll((els) => els.map((e) => e.getBoundingClientRect().height));
    check(`${tag}: buttons are at least 44 px tall on a touch screen`, heights.every((h) => h >= 44), heights.join(","));
  }
  await page.locator("details", { hasText: "How sessions end" }).locator("summary").click();
  const how = await text(page.locator("details", { hasText: "How sessions end" }));
  check(`${tag}: "How sessions end" gives the rules`, how.includes("after 30 minutes unused, or 1 day when kept signed in") && how.includes("signed in on 4 browsers at once"), how);
  await shot(page, `customer-list-${width}`, "[data-testid=own-sessions]");
  await sectionShot(page, `customer-list-section-${width}`);
  check(`${tag}: one list read, nothing sent`, sessionCalls(w).length === 1 && sessionCalls(w)[0].method === "GET");
  check(`${tag}: every request is one the patched table lets a customer make`, refused(w).length === 0, refused(w).join(", "));
  const early = w.unanswered.filter((r) => !firstPaint.test(r.split(" ")[1]));
  check(`${tag}: every request was answered, but for the shell's first-paint readings`, early.length === 0, early.join(", "));
  if (width === 390) {
    // The server reading repeats every 5 seconds while readings are allowed;
    // a customer's page waits for the sign-in check and sends none of them.
    await page.waitForTimeout(6000);
    const seen = shellFirstPaint(w);
    check(`${tag}: the shell sent none of its server readings, at first paint or after (seen: ${seen.join(", ") || "none"})`, seen.length === 0, seen.join(", "));
  }
  await context.close();
}

// ---- 2. Sign out one, after the confirmation; Keep sends nothing --------------------------------

for (const width of [390, 1440]) {
  const tag = `customer ${width} sign out one`;
  const w = world(customerSession());
  const { context, page } = await open(w, width, "/account", "own-sessions-list");
  await rows(page).nth(2).waitFor();
  const target = rows(page).nth(1);
  const name = await text(target.getByTestId("own-session-name"));
  // Keep first: nothing is sent, focus goes back to the button.
  await target.getByTestId("own-session-signout").click();
  const dialog = page.getByTestId("own-sessions-confirm");
  await dialog.waitFor();
  check(`${tag}: the confirmation asks and names the session`, (await text(dialog)).startsWith(`Sign out this session?The browser ${name.replace(/^Signed in /, "signed in ")} must sign in again. This browser stays signed in.`), await text(dialog));
  check(`${tag}: the safe button has focus`, await waitFocus(page, () => document.activeElement?.getAttribute("data-testid") === "own-sessions-keep"));
  if (width < 768) {
    const heights = await dialog.locator("button").evaluateAll((els) => els.map((e) => e.getBoundingClientRect().height));
    check(`${tag}: the dialog's buttons are at least 44 px tall on a touch screen`, heights.every((h) => h >= 44), heights.join(","));
  }
  await shot(page, `customer-confirm-one-${width}`);
  await dialog.getByTestId("own-sessions-keep").click();
  await dialog.waitFor({ state: "hidden" });
  check(`${tag}: Keep it signed in sends nothing`, sessionCalls(w).filter((s) => s.method === "POST").length === 0);
  check(`${tag}: and focus is back on that Sign out`, await waitFocus(page, () => document.activeElement?.getAttribute("data-testid") === "own-session-signout"));
  // Then sign it out.
  await target.getByTestId("own-session-signout").click();
  await dialog.waitFor();
  await dialog.getByTestId("own-sessions-confirm-signout").click();
  const notice = page.getByTestId("own-sessions-notice");
  await notice.filter({ hasText: "Signed out" }).waitFor({ timeout: 5000 });
  const posts = sessionCalls(w).filter((s) => s.method === "POST");
  check(`${tag}: one revoke for that session's handle, with the CSRF token`, posts.length === 1 && posts[0].path === `/api/v1/session/sessions/${hid(2, "b")}/revoke` && posts[0].csrf);
  check(`${tag}: the notice says what happened`, (await text(notice)) === `Signed out the session ${name.replace(/^Signed in /, "from ")}. This browser stays signed in.`, await text(notice));
  await page.getByTestId("own-session-row").nth(2).waitFor({ state: "detached", timeout: 5000 }).catch(() => {});
  check(`${tag}: the list is read again and has two sessions`, (await rows(page).count()) === 2 && sessionCalls(w).filter((s) => s.method === "GET").length === 2);
  check(`${tag}: focus is on the section's heading`, await waitFocus(page, () => document.activeElement?.id === "own-sessions-heading"), await focusedTestId(page));
  check(`${tag}: bob, the admin and the viewing session are untouched`, ["bob", "admin", "viewer"].every((o) => w.sessions.some((e) => e.owner === o)));
  check(`${tag}: no horizontal overflow`, await noOverflow(page));
  await shot(page, `customer-signed-out-one-${width}`, "[data-testid=own-sessions]");
  check(`${tag}: every request is one the patched table lets a customer make`, refused(w).length === 0, refused(w).join(", "));
  await context.close();
}

// ---- 3. Sign out everywhere else --------------------------------------------------------------

for (const width of [390, 1440]) {
  const tag = `customer ${width} everywhere else`;
  const w = world(customerSession());
  const { context, page } = await open(w, width, "/account", "own-sessions-list");
  await rows(page).nth(2).waitFor();
  await page.getByTestId("own-sessions-revoke-others").click();
  const dialog = page.getByTestId("own-sessions-confirm");
  await dialog.waitFor();
  check(`${tag}: the confirmation counts the others`, (await text(dialog)) === "Sign out everywhere else?The 2 other browsers where you are signed in must sign in again. This browser stays signed in.Keep them signed inSign them out", await text(dialog));
  await shot(page, `customer-confirm-others-${width}`);
  await dialog.getByTestId("own-sessions-confirm-signout").click();
  const notice = page.getByTestId("own-sessions-notice");
  await notice.filter({ hasText: "Signed out" }).waitFor({ timeout: 5000 });
  const posts = sessionCalls(w).filter((s) => s.method === "POST");
  check(`${tag}: one revoke-others with the CSRF token`, posts.length === 1 && posts[0].path === "/api/v1/session/revoke-others" && posts[0].csrf);
  check(`${tag}: the notice counts them`, (await text(notice)) === "Signed out 2 other sessions. This browser stays signed in.", await text(notice));
  await page.getByTestId("own-sessions-only-this").waitFor({ timeout: 5000 });
  check(`${tag}: only this browser is left, and said so`, (await rows(page).count()) === 1 && (await text(page.getByTestId("own-sessions-only-this"))) === "Only this browser is signed in.");
  check(`${tag}: Sign out everywhere else is now off`, !(await page.getByTestId("own-sessions-revoke-others").isEnabled()));
  check(`${tag}: other people's sessions are untouched`, ["bob", "admin", "viewer"].every((o) => w.sessions.some((e) => e.owner === o)));
  check(`${tag}: focus is on the section's heading`, await waitFocus(page, () => document.activeElement?.id === "own-sessions-heading"), await focusedTestId(page));
  check(`${tag}: no horizontal overflow`, await noOverflow(page));
  await shot(page, `customer-signed-out-others-${width}`, "[data-testid=own-sessions]");
  check(`${tag}: every request is one the patched table lets a customer make`, refused(w).length === 0, refused(w).join(", "));
  await context.close();
}

// ---- 4. Failures, each in the customer's own words -----------------------------------------------

{
  const tag = "customer 1440 list fails";
  const w = world(customerSession());
  w.fail.set("GET /api/v1/session/sessions", { status: 503, error: "", detail: "The server is busy." });
  const { context, page } = await open(w, 1440, "/account", "own-sessions-problem");
  const p = await problemParts(page.getByTestId("own-sessions-problem"));
  check(`${tag}: what happened`, p.title === "Your sessions could not be shown", p.title);
  check(`${tag}: why, and the next step names the host`, p.all.includes("The panel could not answer this request.") && p.all.includes("Next step: Reload the page, then try again. If it keeps failing, contact HostLelo (your host)."), p.all);
  check(`${tag}: the request is under Technical details`, p.tech.includes("HTTP 503 (request_failed)"), p.tech);
  check(`${tag}: no admin's words`, !/whoever|operator|Sifruno services|Security/i.test(p.all), p.all);
  await shot(page, "customer-list-failed-1440", "[data-testid=own-sessions]");
  await page.getByTestId("own-sessions-problem").getByRole("button", { name: "Try again" }).click();
  await page.getByTestId("own-sessions-list").waitFor({ timeout: 5000 });
  check(`${tag}: Try again reads the list`, (await rows(page).count()) === 3 && (await page.getByTestId("own-sessions-problem").count()) === 0);
  await context.close();
}

{
  const tag = "customer 390 already gone";
  const w = world(customerSession());
  const { context, page } = await open(w, 390, "/account", "own-sessions-list");
  await rows(page).nth(2).waitFor();
  // Ended elsewhere after the page read the list.
  w.sessions = w.sessions.filter((e) => e.id !== hid(3, "b"));
  await rows(page).nth(2).getByTestId("own-session-signout").click();
  await page.getByTestId("own-sessions-confirm").waitFor();
  await page.getByTestId("own-sessions-confirm-signout").click();
  const alert = page.getByTestId("own-sessions-action-problem");
  await alert.waitFor({ timeout: 5000 });
  const p = await problemParts(alert);
  check(`${tag}: what happened`, p.title === "That session was not signed out", p.title);
  check(`${tag}: why and next`, p.all.includes("That session had already ended: it was signed out elsewhere, or it ran out of time.") && p.all.includes("Next step: Nothing else changed. The list is read again."), p.all);
  check(`${tag}: Technical details`, p.tech.includes("HTTP 404 (session_not_found)"), p.tech);
  await page.waitForFunction(() => document.querySelectorAll("[data-testid=own-session-row]").length === 2, null, { timeout: 5000 }).catch(() => {});
  check(`${tag}: the list was read again`, (await rows(page).count()) === 2);
  check(`${tag}: no horizontal overflow`, await noOverflow(page));
  await shot(page, "customer-already-gone-390", "[data-testid=own-sessions-action-problem]");
  await context.close();
}

{
  const tag = "customer 1440 refused";
  const w = world(customerSession());
  w.fail.set("POST /api/v1/session/revoke-others", { status: 403, error: "customer_not_allowed", detail: "Your login cannot use this part of the panel." });
  const { context, page } = await open(w, 1440, "/account", "own-sessions-list");
  await rows(page).nth(2).waitFor();
  await page.getByTestId("own-sessions-revoke-others").click();
  await page.getByTestId("own-sessions-confirm-signout").click();
  const alert = page.getByTestId("own-sessions-action-problem");
  await alert.waitFor({ timeout: 5000 });
  const p = await problemParts(alert);
  check(`${tag}: what happened`, p.title === "Your other sessions were not signed out", p.title);
  check(`${tag}: why, and a step the customer can take, then its host`, p.all.includes("This panel does not let your login see or end its sessions.") && p.all.includes("Next step: Change your password to sign out everywhere else. If you need this list, contact HostLelo (your host)."), p.all);
  check(`${tag}: Technical details`, p.tech.includes("HTTP 403 (customer_not_allowed)"), p.tech);
  check(`${tag}: nothing ended`, w.sessions.length === 6);
  await shot(page, "customer-refused-1440", "[data-testid=own-sessions]");
  await context.close();
}

{
  const tag = "customer 390 no answer";
  const w = world(customerSession());
  w.fail.set("POST /api/v1/session/revoke-others", "abort");
  const { context, page } = await open(w, 390, "/account", "own-sessions-list");
  await rows(page).nth(2).waitFor();
  await page.getByTestId("own-sessions-revoke-others").click();
  await page.getByTestId("own-sessions-confirm-signout").click();
  const alert = page.getByTestId("own-sessions-action-problem");
  await alert.waitFor({ timeout: 15000 });
  const p = await problemParts(alert);
  check(`${tag}: why and next`, p.all.includes("The panel did not answer.") && p.all.includes("Next step: Check that this device is online, then try again."), p.all);
  check(`${tag}: Technical details`, p.tech.includes("HTTP none (connection_failed)"), p.tech);
  await shot(page, "customer-no-answer-390", "[data-testid=own-sessions-action-problem]");
  await context.close();
}

// The wording fixes: the websites list and the passkeys on Account.
{
  const tag = "customer 1440 websites and passkeys fail";
  const w = world(customerSession());
  w.fail.set("GET /api/v1/websites/sites", { status: 503, error: "", detail: "" });
  w.fail.set("GET /api/v1/session/passkeys", { status: 503, error: "", detail: "The panel could not read the passkeys right now." });
  const { context, page } = await open(w, 1440, "/account", "account-websites-problem");
  await page.getByTestId("passkeys-load-problem").waitFor({ timeout: 10000 });
  const sites = await problemParts(page.getByTestId("account-websites-problem"));
  check(`${tag}: the websites list's next step names the host`, sites.all.includes("Next step: Reload the page, then try again. If it keeps failing, contact HostLelo (your host).") && !/Sifruno services|whoever/i.test(sites.all), sites.all);
  const keys = await problemParts(page.getByTestId("passkeys-load-problem"));
  check(`${tag}: the passkeys' next step names the host`, keys.all.includes("Next step: Reload the page and try again. If it keeps failing, contact HostLelo (your host).") && !/whoever|Sifruno services/i.test(keys.all), keys.all);
  await shot(page, "customer-passkeys-failed-1440", "[data-testid=passkeys-load-problem]");
  await shot(page, "customer-websites-failed-1440", "[data-testid=account-websites-problem]");
  await context.close();
}

{
  const tag = "admin 1440 passkeys fail";
  const w = world(adminSession);
  w.fail.set("GET /api/v1/session/passkeys", { status: 503, error: "", detail: "The panel could not read the passkeys right now." });
  const { context, page } = await open(w, 1440, "/account", "passkeys-load-problem");
  const keys = await problemParts(page.getByTestId("passkeys-load-problem"));
  check(`${tag}: an admin reads a step it can take itself`, keys.all.includes("Next step: Reload the page and try again. If it keeps failing, check the Sifruno services on this server.") && !/whoever|your host/i.test(keys.all), keys.all);
  await shot(page, "admin-passkeys-failed-1440", "[data-testid=passkeys-load-problem]");
  await context.close();
}

// ---- 5. The admin's Account page: one line to Security -------------------------------------------

for (const width of [390, 1440]) {
  const tag = `admin ${width}`;
  const w = world(adminSession);
  const { context, page } = await open(w, width, "/account", "account-sessions-admin");
  const line = await text(page.getByTestId("account-sessions-admin"));
  check(`${tag}: one line points to Security`, line === "See where you are signed in, and sign other browsers out, on Security.", line);
  check(`${tag}: no session list on Account`, (await page.getByTestId("own-sessions").count()) === 0 && (await page.getByTestId("own-sessions-unlisted").count()) === 0);
  await page.waitForTimeout(500);
  check(`${tag}: Account sends no request for sessions`, sessionCalls(w).length === 0, JSON.stringify(sessionCalls(w)));
  check(`${tag}: no horizontal overflow`, await noOverflow(page));
  await shot(page, `admin-account-${width}`);
  await page.getByTestId("account-sessions-security").click();
  await page.waitForURL(/\/security$/, { timeout: 5000 }).catch(() => {});
  check(`${tag}: the link opens Security`, new URL(page.url()).pathname === "/security", page.url());
  await context.close();
}

// ---- 6. An admin viewing as a customer: no list, no buttons, no request --------------------------

for (const width of [390, 1440]) {
  const tag = `view-as ${width}`;
  const w = world(viewAsSession);
  const { context, page } = await open(w, width, "/account", "account-sessions-view-as");
  const line = await text(page.getByTestId("account-sessions-view-as"));
  check(`${tag}: one line says the sessions are the customer's own`, line === "Where alice is signed in is not shown here: the sessions are the customer's own.", line);
  check(`${tag}: the customer's name is in <bdi>`, (await page.getByTestId("account-sessions-view-as").locator("bdi").count()) === 1);
  check(`${tag}: no list and no Sign out buttons`, (await page.getByTestId("own-sessions").count()) === 0 && (await page.locator("[data-testid=own-session-signout], [data-testid=own-sessions-revoke-others]").count()) === 0);
  await page.getByTestId("account-websites-list").waitFor({ timeout: 5000 }).catch(() => {});
  check(`${tag}: no request for sessions`, sessionCalls(w).length === 0, JSON.stringify(sessionCalls(w)));
  check(`${tag}: every request is one the patched table lets a viewing admin make`, refused(w).length === 0, refused(w).join(", "));
  check(`${tag}: no horizontal overflow`, await noOverflow(page));
  await shot(page, `view-as-account-${width}`);
  await context.close();
}

// ---- 7. Before root applies the route patch: the base table refuses the routes ------------------

{
  const tag = "customer 1440 base table";
  const w = world(customerSession(base), { t: base });
  const { context, page } = await open(w, 1440, "/account", "own-sessions-unlisted");
  const words = await text(page.getByTestId("own-sessions-unlisted"));
  check(`${tag}: the section says how to sign out elsewhere without the list`, words === "Where you are signed inThis panel does not list where you are signed in. Changing your password signs out every other browser.", words);
  await page.waitForTimeout(500);
  check(`${tag}: no request for sessions, so nothing is refused`, sessionCalls(w).length === 0 && refused(w).length === 0, refused(w).join(", "));
  await shot(page, "customer-base-table-1440", "[data-testid=own-sessions-unlisted]");
  await context.close();
}

// ---- 8. Keyboard only ----------------------------------------------------------------------------

{
  const tag = "keyboard 1440";
  const w = world(customerSession());
  const { context, page } = await open(w, 1440, "/account", "own-sessions-list");
  await rows(page).nth(2).waitFor();
  let reached = false;
  for (let i = 0; i < 80 && !reached; i++) {
    await page.keyboard.press("Tab");
    reached = (await focusedTestId(page)) === "own-sessions-revoke-others";
  }
  check(`${tag}: Tab reaches Sign out everywhere else`, reached);
  await page.keyboard.press("Tab");
  check(`${tag}: the next Tab is the first session's Sign out`, (await focusedTestId(page)) === "own-session-signout");
  await page.keyboard.press("Enter");
  await page.getByTestId("own-sessions-confirm").waitFor();
  check(`${tag}: Enter opens the confirmation with focus on Keep`, await waitFocus(page, () => document.activeElement?.getAttribute("data-testid") === "own-sessions-keep"));
  await page.keyboard.press("Escape");
  await page.getByTestId("own-sessions-confirm").waitFor({ state: "hidden" });
  check(`${tag}: Escape closes it, sends nothing, and focus returns`, sessionCalls(w).filter((s) => s.method === "POST").length === 0 && (await waitFocus(page, () => document.activeElement?.getAttribute("data-testid") === "own-session-signout")));
  await page.keyboard.press("Enter");
  await page.getByTestId("own-sessions-confirm").waitFor();
  await waitFocus(page, () => document.activeElement?.getAttribute("data-testid") === "own-sessions-keep");
  await page.keyboard.press("Tab");
  check(`${tag}: Tab moves to Sign it out`, (await focusedTestId(page)) === "own-sessions-confirm-signout");
  await page.keyboard.press("Enter");
  await page.getByTestId("own-sessions-notice").filter({ hasText: "Signed out" }).waitFor({ timeout: 5000 });
  check(`${tag}: Enter signs it out`, sessionCalls(w).filter((s) => s.method === "POST").length === 1);
  check(`${tag}: focus lands on the heading, not on nothing`, await waitFocus(page, () => document.activeElement?.id === "own-sessions-heading"), await focusedTestId(page));
  const ring = await page.evaluate(() => { const b = document.querySelector("[data-testid=own-sessions-revoke-others]"); b?.focus(); const s = b ? getComputedStyle(b) : null; return s ? `${s.outlineStyle} ${s.boxShadow}` : ""; });
  check(`${tag}: a focused button shows a ring`, /solid|rgb/.test(ring), ring);
  await context.close();
}

// ---- 9. Right to left, once ----------------------------------------------------------------------

{
  const tag = "rtl 390";
  const w = world(customerSession());
  const { context, page } = await open(w, 390, "/account", "own-sessions-list");
  await rows(page).nth(2).waitFor();
  await page.evaluate(() => { document.documentElement.dir = "rtl"; });
  check(`${tag}: no horizontal overflow with dir=rtl`, await noOverflow(page));
  await sectionShot(page, "customer-rtl-section-390");
  await context.close();
}

await browser.close();
for (const e of errors) check(`no page error: ${e}`, false);
console.log(`\nTOTAL  ${pass} PASS, ${fail} FAIL`);
process.exit(fail ? 1 : 0);
