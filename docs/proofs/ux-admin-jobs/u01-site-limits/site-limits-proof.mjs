// Browser proof for unit u01-site-limits (batch ux-admin-jobs): the admin
// changes a website's limits from its Settings.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/websites-api.ts, site-tools-api.ts, site-limits.ts). No panel
// server, no root broker and no dev VM are involved. Nothing here is a
// secret: the CSRF token is 43 letters "c", the ids are one repeated hex
// letter, the names are example.com.
//
//   node site-limits-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node site-limits-proof.mjs <origin> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });

// ---- The server's customer table -------------------------------------------

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((route) => customerMay(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data ----------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const gib = 1024 ** 3;
const accountId = "a".repeat(32);
const csrf = "c".repeat(43);
const defaults = { processes: 100, memory_mib: 1024, cpu_percent: 100 };
const defaultReason = "Limits changed on the website's Settings";
const baseSite = () => ({
  account_id: accountId, username: "bakery", domain: "bakery.example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "https://bakery.example.com/", admin_url: "https://bakery.example.com/wp-admin/", created_at: "2026-11-02T09:00:00Z",
  revision: 3, site_folder_changed: false, limits: { ...defaults }, aliases: [], redirect_count: 0,
});
const usage = { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false };
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const who = {
  admin: session({ username: "admin", role: "admin" }),
  customer: session({ username: "bakery", role: "customer", routes: customerRoutes }),
  viewAs: session({ username: "admin", role: "admin", view_as: "bakery", routes: customerRoutes }),
};
const problem = (status, title, detail) => ({ type: "about:blank", title, status, detail });
const refusal = { ...problem(403, "Forbidden", "Your login cannot use this part of the panel."), error: "customer_not_allowed" };

// mode: "ok" answers the plan change as the Go handler does (the account,
// revision + 1, new limits); "stale" answers 409 as accountError does for
// ErrConflict; "planFail" answers the account list with 503.
function server(viewer, mode = "ok", change = {}) {
  const state = { site: { ...baseSite(), ...change }, plan: "Business", requests: [], posts: [] };
  const account = () => ({
    id: accountId, username: "bakery", domain: state.site.domain, plan: state.plan, home: "/home/bakery", public_html: "/home/bakery/public_html",
    state: state.site.state, uid: 20001, gid: 20001, revision: state.site.revision, created_at: "2026-11-02T09:00:00Z", updated_at: "2026-12-10T09:00:00Z",
    limits: state.site.limits,
  });
  state.handle = async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    state.requests.push(`${method} ${url.pathname}`);
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, viewer);
    const limited = viewer.role === "customer" || Boolean(viewer.view_as);
    if (limited && name && table[name] === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/websites/sites") return json(200, { sites: [state.site] });
    if (url.pathname === `/api/v1/websites/sites/${accountId}` && method === "GET") return json(200, { ...state.site, php_versions: ["8.2", "8.3"], php_installable: [] });
    if (url.pathname === `/api/v1/websites/sites/${accountId}/usage`) return json(200, usage);
    if (url.pathname === "/api/v1/accounts" && method === "GET") {
      if (mode === "planFail") return json(503, problem(503, "Service Unavailable", "Linux account broker unavailable; refresh accounts to reconcile any interrupted request"), "application/problem+json");
      return json(200, { items: [account()] });
    }
    if (url.pathname === `/api/v1/accounts/${accountId}/plan` && method === "POST") {
      const body = JSON.parse(request.postData() ?? "null");
      const headers = request.headers();
      state.posts.push({ method, path: url.pathname, body, csrf: headers["x-csrf-token"], contentType: headers["content-type"] });
      if (mode === "stale") return json(409, problem(409, "Conflict", "Account identity, domain or revision changed; refresh and review before retrying"), "application/problem+json");
      if (body.expected_revision !== state.site.revision) return json(409, problem(409, "Conflict", "Account identity, domain or revision changed; refresh and review before retrying"), "application/problem+json");
      state.plan = body.plan;
      state.site = { ...state.site, limits: body.limits, revision: state.site.revision + 1 };
      return json(200, account());
    }
    if (url.pathname === "/api/v1/session/customers") return json(200, { items: [{ username: "bakery", websites: [accountId], disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z" }], capacity: 500 });
    return json(404, problem(404, "Not Found", ""), "application/problem+json");
  };
  return state;
}

// ---- Checks -------------------------------------------------------------------

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? ` (${detail})` : ""}`); };
const observed = (name, value) => console.log(`OBSERVED  ${name}: ${value}`);
const errors = [];

const browser = await chromium.launch();
const host = `panel.example.test:${new URL(origin).port || "80"}`;
const base = `http://${host}`;
const settingsPath = `/websites/sites/${accountId}/settings`;

async function open(width, viewer, mode, change) {
  const ctx = await browser.newContext({ viewport: { width, height: width === 390 ? 844 : 900 }, deviceScaleFactor: 2 });
  const page = await ctx.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|503)\b/.test(m.text())) errors.push(`${width}: console: ${m.text()}`); });
  const state = server(viewer, mode, change);
  await page.route(`${base}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith("/api/")) return state.handle(route);
    const response = await route.fetch({ url: `${origin}${url.pathname}${url.search}` });
    return route.fulfill({ response });
  });
  await page.goto(`${base}${settingsPath}`);
  await page.locator('[data-testid="site-settings"]').waitFor({ timeout: 15000 });
  await page.waitForFunction(() => document.querySelector('[data-testid="site-settings"] [data-testid="site-manage"], [data-testid="site-settings"] [data-testid="site-actions"], [data-testid="site-settings-none"]'), undefined, { timeout: 15000 });
  await page.waitForTimeout(400);
  await page.evaluate(() => document.fonts.ready);
  return { ctx, page, state };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const text = (page, testId) => page.locator(`[data-testid="${testId}"]`).first().evaluate((e) => e.textContent.replace(/\s+/g, " ").trim());
const active = (page) => page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? document.activeElement?.tagName + (document.activeElement?.textContent ? `:${document.activeElement.textContent.trim()}` : ""));
const shotOf = async (page, name, testId) => {
  const file = join(outDir, `${name}.png`);
  if (testId) {
    // The whole element, even when it is taller than the viewport. At the
    // top of the page the shell's sticky bar stays above the element.
    await page.evaluate(() => scrollTo(0, 0));
    const box = await page.locator(`[data-testid="${testId}"]`).evaluate((e) => { const r = e.getBoundingClientRect(); return { x: r.x + scrollX, y: r.y + scrollY, width: r.width, height: r.height }; });
    await page.screenshot({ path: file, fullPage: true, clip: box });
  }
  else await page.screenshot({ path: file, fullPage: true });
  return file;
};
const fill = async (page, field, value) => { await page.fill(`[data-testid="limits-${field}"]`, value); };
const waitPlan = (page) => page.locator('[data-testid="save-limits"]:not([disabled])').waitFor({ timeout: 10000 });

const expectedState = "Up to 100 processes, 1 GB of memory and 1 CPU at one time. Shared by its PHP, SFTP sessions and cron jobs.";
const newLimits = { processes: 200, memory_mib: 2048, cpu_percent: 200 };
const newWords = "Up to 200 processes, 2 GB of memory and 2 CPUs";

for (const width of [390, 1440]) {
  console.log(`\n== Admin, ${width} px ==`);
  {
    const { ctx, page, state } = await open(width, who.admin, "ok");
    const section = page.locator('[data-testid="site-limits"]');
    check(`${width}: the Limits section shows on Settings`, await section.count() === 1);
    check(`${width}: the section has id "limits" and a focusable heading`, await page.evaluate(() => {
      const s = document.getElementById("limits"); const h = s && document.getElementById(s.getAttribute("aria-labelledby"));
      return Boolean(s && h && h.tabIndex === -1 && h.textContent === "Limits");
    }));
    const stateText = await text(page, "site-limits-state");
    check(`${width}: the state line says the limits in force`, stateText === expectedState, stateText);
    check(`${width}: the section sits between PHP version and Suspend/Delete`, await page.evaluate(() => {
      const order = [...document.querySelectorAll('[data-testid="site-actions"], [data-testid="site-limits"], [data-testid="site-manage"]')].map((e) => e.getAttribute("data-testid"));
      return order.join(",") === "site-actions,site-limits,site-manage";
    }));
    check(`${width}: no overflow, section closed`, await noOverflow(page));
    await shotOf(page, `section-${width}`, "site-limits");

    await page.click('[data-testid="change-limits"]');
    await waitPlan(page);
    check(`${width}: opening the form focuses the first field`, await active(page) === "limits-processes");
    check(`${width}: the plan was read from the account list`, state.requests.includes("GET /api/v1/accounts"));
    const effect = await text(page, "limits-effect");
    check(`${width}: the form says what saving does to the live website`, /applies the new limits at once/.test(effect) && /restarts its PHP/.test(effect), effect);
    await fill(page, "processes", "200"); await fill(page, "memory", "2"); await fill(page, "cpu", "2");
    const preview = await text(page, "limits-preview");
    check(`${width}: the live result is in plain words`, preview === `This website may use: ${newWords} at one time.`, preview);
    check(`${width}: no overflow, form open`, await noOverflow(page));
    await shotOf(page, `form-live-${width}`, "site-limits");

    // Out of range, field by field.
    for (const [field, value, range] of [["processes", "5000", "32 to 4096"], ["memory", "100", "0.25 GB (256 MB) to 64 GB"], ["cpu", "0.05", "0.1 to 64"]]) {
      const before = state.posts.length;
      const keep = await page.inputValue(`[data-testid="limits-${field}"]`);
      await fill(page, field, value);
      await page.locator(`[data-testid="limits-${field}"]`).blur();
      const shown = await page.locator(`[data-testid="limits-${field}-error"]`).count() ? await text(page, `limits-${field}-error`) : "";
      check(`${width}: ${field} ${value} says its range next to the field`, shown.includes(range), shown);
      check(`${width}: ${field} ${value} is marked invalid`, await page.getAttribute(`[data-testid="limits-${field}"]`, "aria-invalid") === "true");
      if (field === "memory") await shotOf(page, `out-of-range-${width}`, "site-limits");
      await page.click('[data-testid="save-limits"]');
      check(`${width}: ${field} out of range sends nothing and focuses the field`, state.posts.length === before && await active(page) === `limits-${field}`);
      await fill(page, field, keep);
      check(`${width}: ${field} back in range clears its message`, await page.locator(`[data-testid="limits-${field}-error"]`).count() === 0);
    }

    // Defaults in one click; unchanged limits send nothing.
    await page.click('[data-testid="limits-defaults"]');
    const values = await Promise.all(["processes", "memory", "cpu"].map((f) => page.inputValue(`[data-testid="limits-${f}"]`)));
    check(`${width}: Use the defaults sets 100, 1 GB, 1 CPU`, values.join(",") === "100,1,1", values.join(","));
    const before = state.posts.length;
    await page.click('[data-testid="save-limits"]');
    check(`${width}: saving the limits already in force sends nothing and says so`, state.posts.length === before && (await text(page, "limits-unchanged")).includes("already"));

    // The change.
    await fill(page, "processes", "200"); await fill(page, "memory", "2"); await fill(page, "cpu", "2");
    await page.click('[data-testid="save-limits"]');
    await page.locator('[data-testid="site-limits-outcome"]').waitFor({ timeout: 10000 });
    const post = state.posts.at(-1);
    observed(`${width}: sent`, JSON.stringify(post));
    check(`${width}: one POST to the plan route`, state.posts.length === 1 && post.method === "POST" && post.path === `/api/v1/accounts/${accountId}/plan`);
    check(`${width}: the body has exactly plan, limits, expected_revision, reason`, JSON.stringify(Object.keys(post.body)) === JSON.stringify(["plan", "limits", "expected_revision", "reason"]));
    check(`${width}: the plan name goes back unchanged`, post.body.plan === "Business");
    check(`${width}: the limits are whole numbers in the server's units`, JSON.stringify(post.body.limits) === JSON.stringify(newLimits), JSON.stringify(post.body.limits));
    check(`${width}: expected_revision is the website's revision`, post.body.expected_revision === 3);
    check(`${width}: an empty note sends the fixed reason`, post.body.reason === defaultReason);
    check(`${width}: the CSRF token and JSON content type are sent`, post.csrf === csrf && /^application\/json/.test(post.contentType));
    const after = await text(page, "site-limits-state");
    check(`${width}: Settings shows the new limits`, after.startsWith(`${newWords} at one time.`), after);
    const outcome = await text(page, "site-limits-outcome");
    check(`${width}: the result is shown in the section`, outcome === `The limits of bakery.example.com changed. It may now use: ${newWords} at one time.`, outcome);
    check(`${width}: focus moves to the section's heading`, await page.evaluate(() => document.activeElement?.closest("#limits") !== null && document.activeElement?.tagName === "H2"));
    await page.waitForTimeout(700);
    const live = await page.evaluate(() => [...document.querySelectorAll('[aria-live="polite"], [role="status"]')].map((e) => e.textContent).join(" | "));
    check(`${width}: the result is announced`, live.includes("The limits of bakery.example.com changed"), live.slice(0, 160));
    check(`${width}: no reload of the website was needed`, state.requests.filter((r) => r === `GET /api/v1/websites/sites/${accountId}`).length === 1);
    check(`${width}: no overflow, after the change`, await noOverflow(page));
    await shotOf(page, `after-change-${width}`, "site-limits");

    // Overview, by the page's own tabs (no reload: the page keeps what the change answered).
    if (width === 390) { await page.click('[data-testid="site-sections-button"]'); await page.click('[data-testid="site-section-overview"]'); }
    else await page.click('[data-testid="site-tab-overview"]');
    await page.locator('[data-testid="usage-limits"]').waitFor({ timeout: 10000 });
    const overview = await text(page, "usage-limits");
    check(`${width}: Overview shows the new limits`, overview.startsWith(newWords), overview);
    check(`${width}: still no second read of the website`, state.requests.filter((r) => r === `GET /api/v1/websites/sites/${accountId}`).length === 1);
    await shotOf(page, `overview-after-${width}`);

    // The Overview's link to the form: Settings at #limits, focus on the
    // section's heading, the section in view below the shell's sticky bar.
    const link = page.locator('[data-testid="usage-change-limits"]');
    check(`${width}: Overview: the admin gets a Change limits link`, await link.count() === 1 && (await link.textContent()) === "Change limits");
    check(`${width}: Overview: the Limits line keeps its own words`, overview === `${newWords} at one time, shared by its PHP, SFTP sessions and cron jobs`, overview);
    await link.focus();
    await page.keyboard.press("Enter");
    await page.locator('[data-testid="site-limits"]').waitFor({ timeout: 10000 });
    await page.waitForTimeout(500);
    const at = new URL(page.url());
    check(`${width}: Overview link: opens Settings at #limits`, at.pathname === settingsPath && at.hash === "#limits", `${at.pathname}${at.hash}`);
    check(`${width}: Overview link: focus lands on the Limits heading`, await page.evaluate(() => document.activeElement?.tagName === "H2" && document.activeElement.textContent === "Limits"), await active(page));
    const seen = await page.locator('[data-testid="site-limits"]').evaluate((e) => { const r = e.getBoundingClientRect(); return { top: Math.round(r.top), height: innerHeight }; });
    observed(`${width}: Limits section's top after the link`, `${seen.top} px of ${seen.height}`);
    check(`${width}: Overview link: the Limits section's top is in view`, seen.top >= 0 && seen.top < seen.height - 100, JSON.stringify(seen));
    check(`${width}: Overview link: Tab from the heading reaches Change limits`, (await page.keyboard.press("Tab"), await active(page)) === "change-limits", await active(page));
    check(`${width}: Overview link: still one read of the website`, state.requests.filter((r) => r === `GET /api/v1/websites/sites/${accountId}`).length === 1);
    await page.screenshot({ path: join(outDir, `from-overview-${width}.png`) });
    await ctx.close();
  }

  {
    // A stale revision.
    const { ctx, page, state } = await open(width, who.admin, "stale");
    await page.click('[data-testid="change-limits"]');
    await waitPlan(page);
    await fill(page, "processes", "200");
    await page.click('[data-testid="save-limits"]');
    await page.locator('[data-testid="limits-problem"]').waitFor({ timeout: 10000 });
    const alert = await text(page, "limits-problem");
    observed(`${width}: stale refusal`, alert);
    check(`${width}: stale: says what happened`, alert.includes("The limits were not changed."));
    check(`${width}: stale: says why`, alert.includes("The website changed after this page was loaded, or another change to it is still running."));
    check(`${width}: stale: says the next step`, alert.includes("Next step: Reload this website to see the limits in force, then try again."));
    check(`${width}: stale: the server's words sit under Technical details`, await page.locator('[data-testid="limits-problem"] details:not([open])').count() === 1 && alert.includes("HTTP 409"));
    check(`${width}: stale: offers Reload this website`, await page.getByRole("button", { name: "Reload this website" }).count() === 1);
    check(`${width}: no overflow, stale refusal`, await noOverflow(page));
    await shotOf(page, `stale-${width}`, "site-limits");
    const reads = state.requests.filter((r) => r === `GET /api/v1/websites/sites/${accountId}`).length;
    await page.getByRole("button", { name: "Reload this website" }).click();
    await page.waitForTimeout(800);
    check(`${width}: Reload this website reads the website again and closes the form`, state.requests.filter((r) => r === `GET /api/v1/websites/sites/${accountId}`).length === reads + 1 && await page.locator('[data-testid="site-limits-form"]').count() === 0);
    await ctx.close();
  }

  {
    // A plan that cannot be read.
    const { ctx, page, state } = await open(width, who.admin, "planFail");
    await page.click('[data-testid="change-limits"]');
    await page.locator('[data-testid="limits-plan-problem"]').waitFor({ timeout: 10000 });
    const alert = await text(page, "limits-plan-problem");
    observed(`${width}: plan refusal`, alert);
    check(`${width}: plan: says what happened`, alert.includes("The website's plan could not be read, so the limits cannot be changed yet."));
    check(`${width}: plan: says why without naming the broker outside Technical details`, alert.includes("The service that reads hosting accounts is not available right now.") && !alert.split("Technical details")[0].includes("broker") && alert.split("Technical details")[1].includes("broker"));
    check(`${width}: plan: says the next step`, alert.includes("Next step: Try again in a minute."));
    // Counted inside the Limits section: other sections on the tab (PHP settings since ux-php-settings) have their own.
    check(`${width}: plan: offers Try again`, await page.locator('[data-testid="site-limits"]').getByRole("button", { name: "Try again" }).count() === 1);
    check(`${width}: plan: Save is disabled and nothing was sent`, await page.isDisabled('[data-testid="save-limits"]') && state.posts.length === 0);
    check(`${width}: no overflow, plan refusal`, await noOverflow(page));
    await shotOf(page, `plan-unreadable-${width}`, "site-limits");
    await ctx.close();
  }

  {
    // Keyboard only: Tab to the button, Enter, type, Enter.
    const { ctx, page, state } = await open(width, who.admin, "ok");
    await page.evaluate(() => document.activeElement?.blur());
    let reached = false;
    for (let i = 0; i < 80 && !reached; i += 1) { await page.keyboard.press("Tab"); reached = await active(page) === "change-limits"; }
    check(`${width}: keyboard: Tab reaches Change limits`, reached);
    await page.keyboard.press("Enter");
    await waitPlan(page);
    check(`${width}: keyboard: the first field has focus`, await active(page) === "limits-processes");
    await page.keyboard.press("ControlOrMeta+a"); await page.keyboard.type("300");
    await page.keyboard.press("Tab"); await page.keyboard.press("ControlOrMeta+a"); await page.keyboard.type("1.5");
    await page.keyboard.press("Tab"); await page.keyboard.press("ControlOrMeta+a"); await page.keyboard.type("0.5");
    // Past the CPU hint to Use the defaults, then the note.
    await page.keyboard.press("Tab");
    check(`${width}: keyboard: Use the defaults comes after the fields`, await active(page) === "limits-defaults");
    await page.keyboard.press("Tab");
    check(`${width}: keyboard: then the note`, await active(page) === "limits-note");
    await page.keyboard.type("Busier in December");
    await page.keyboard.press("Enter");
    await page.locator('[data-testid="site-limits-outcome"]').waitFor({ timeout: 10000 });
    const post = state.posts.at(-1);
    observed(`${width}: keyboard sent`, JSON.stringify(post?.body));
    check(`${width}: keyboard: Enter sends the change with the note as reason`, JSON.stringify(post?.body) === JSON.stringify({ plan: "Business", limits: { processes: 300, memory_mib: 1536, cpu_percent: 50 }, expected_revision: 3, reason: "Busier in December" }));
    check(`${width}: keyboard: focus lands on the Limits heading`, await page.evaluate(() => document.activeElement?.tagName === "H2" && document.activeElement.textContent === "Limits"));
    // Cancel by keyboard returns focus to the button.
    await page.keyboard.press("Tab");
    check(`${width}: keyboard: Tab from the heading reaches Change limits`, await active(page) === "change-limits");
    await page.keyboard.press("Enter"); await waitPlan(page);
    for (let i = 0; i < 12 && await active(page) !== "cancel-limits"; i += 1) await page.keyboard.press("Tab");
    await page.keyboard.press("Enter");
    check(`${width}: keyboard: Cancel closes the form and focus returns to Change limits`, await page.locator('[data-testid="site-limits-form"]').count() === 0 && await active(page) === "change-limits");
    await ctx.close();
  }

  {
    // A website whose hosting account needs a check: one line, no form.
    const { ctx, page } = await open(width, who.admin, "ok", { state: "recovery_required" });
    const line = await text(page, "site-limits-state");
    check(`${width}: needs a check: the section says the limits cannot change`, line.includes("The limits cannot change until the hosting account has been checked."), line);
    check(`${width}: needs a check: no Change limits button`, await page.locator('[data-testid="change-limits"]').count() === 0);
    await ctx.close();
  }

  for (const [label, viewer] of [["customer", who.customer], ["admin viewing as a customer", who.viewAs]]) {
    const { ctx, page, state } = await open(width, viewer, "ok");
    check(`${width}: ${label}: no Limits section on Settings`, await page.locator('[data-testid="site-limits"]').count() === 0 && await page.locator("#limits").count() === 0);
    check(`${width}: ${label}: the account list was never asked for`, !state.requests.includes("GET /api/v1/accounts"));
    check(`${width}: ${label}: no overflow`, await noOverflow(page));
    if (width === 390 && label === "customer") await shotOf(page, `customer-settings-${width}`);
    // The Overview states the limits but offers no way to change them.
    await page.goto(`${base}/websites/sites/${accountId}`);
    await page.locator('[data-testid="usage-limits"]').waitFor({ timeout: 15000 });
    check(`${width}: ${label}: Overview states the limits`, (await text(page, "usage-limits")) === "Up to 100 processes, 1 GB of memory and 1 CPU at one time, shared by its PHP, SFTP sessions and cron jobs", await text(page, "usage-limits"));
    check(`${width}: ${label}: Overview has no Change limits link`, await page.locator('[data-testid="usage-change-limits"]').count() === 0);
    await ctx.close();
  }
}

await browser.close();
for (const e of errors) console.log(`ERROR  ${e}`);
check("no page errors or unexpected console errors", errors.length === 0, `${errors.length}`);
console.log(`\n${pass} PASS, ${fail} FAIL`);
process.exit(fail ? 1 : 0);
