// Browser proof for unit u03-row-actions (batch ux-admin-jobs): the Websites
// list's row menu for the admin (View as customer, Give a customer a login,
// Suspend… and Resume in place with the Settings tab's own question), and
// Ctrl+K finding customer logins by username and by a website's domain; as an
// admin, a customer and an admin viewing as a customer, at 390 px and 1440 px.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/websites-api.ts, customers-api.ts, auth-api.ts). No panel
// server, root broker or dev VM is involved. Nothing here is a secret: the
// CSRF token is 43 letters "c", ids are one repeated hex digit, names are
// example.com. The state route answers as internal/api/websites.go's
// set-website-state handler does (409 for a stale revision, 422 for a
// refused change, 503 while the account service has an unfinished change).
//
//   node row-actions-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node row-actions-proof.mjs <origin> <out-dir> <customer-routes.json>");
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
const id = (digit) => digit.repeat(32);
const website = (digit, domain, change = {}) => ({
  account_id: id(digit), username: `site${digit}`, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false },
  aliases: [], redirect_count: 0, ...change,
});
// One customer, several, none; live, suspended, partly deleted.
const allSites = () => [
  website("a", "bakery.example.com", { aliases: [{ name: "www.bakery.example.com", https: "on" }] }),
  website("b", "shop.example.com", { state: "suspended", kind: "php", wordpress_version: "", admin_url: "", revision: 7 }),
  website("c", "studio.example.com", { revision: 5 }),
  website("d", "old.example.com", { state: "partly_deleted", limits: undefined, usage: undefined, revision: 2 }),
];
const login = (username, websites) => ({ username, websites, disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z" });
const customerList = { items: [login("alice", [id("a")]), login("bob", [id("b")]), login("carol", [id("b")])], capacity: 500 };

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const viewAsSession = (who) => session({ username: "admin", role: "admin", view_as: who, routes: customerRoutes });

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
const problem = (status, title, detail, error) => ({ type: "about:blank", title, status, detail, error });
// The server's own sentences (internal/api/websites.go).
const websiteStale = "This website changed after the page loaded it, so nothing changed. Reload the page, check the website, then try again.";
const websiteRecovery = "The hosting account has an unfinished change, and the server refuses every other change until someone has checked it. Nothing changed.";
const suspendRejected = "The web server's configuration test failed with the site suspended, so the site was not suspended and nothing changed. Ask whoever runs this server to check the web server.";

// ---- The stand-in server ----------------------------------------------------------

function makeServer(who, { customers = "ok", state = "ok" } = {}) {
  const server = { who, sites: allSites(), customers, state, sent: [], requests: [] };
  server.handle = async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    server.requests.push(`${method} ${url.pathname}`);
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const limited = server.who.role === "customer" || Boolean(server.who.view_as);
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, server.who);
    if (limited && access === "adminOnly") return json(403, problem(403, "Forbidden", "Your login cannot use this part of the panel.", "customer_not_allowed"), "application/problem+json");
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    const visible = () => limited ? server.sites.filter((s) => s.account_id === id("a")) : server.sites;
    if (url.pathname === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: visible() });
    const one = /^\/api\/v1\/websites\/sites\/([a-f0-9]{32})$/.exec(url.pathname);
    if (one && method === "GET") {
      const site = visible().find((s) => s.account_id === one[1]);
      return site ? json(200, { ...site, php_versions: ["8.2", "8.3"], php_installable: [] }) : json(404, problem(404, "Not Found", "", "website_not_found"), "application/problem+json");
    }
    const stateChange = /^\/api\/v1\/websites\/sites\/([a-f0-9]{32})\/state$/.exec(url.pathname);
    if (stateChange && method === "POST") {
      const body = request.postDataJSON();
      server.sent.push({ method, path: url.pathname, body, csrf: request.headers()["x-csrf-token"] === "c".repeat(43) });
      const site = server.sites.find((s) => s.account_id === stateChange[1]);
      // As websites.go: only state and expected_revision, state active|suspended, the revision must match.
      const keys = Object.keys(body).sort().join(",");
      if (keys !== "expected_revision,state" || !["active", "suspended"].includes(body.state)) return json(422, problem(422, "Unprocessable Entity", "state must be active or suspended.", ""), "application/problem+json");
      if (server.state === "stale" || body.expected_revision !== site.revision) return json(409, problem(409, "Conflict", websiteStale, ""), "application/problem+json");
      if (server.state === "busy") return json(503, problem(503, "Service Unavailable", websiteRecovery, ""), "application/problem+json");
      if (server.state === "refused") return json(422, problem(422, "Unprocessable Entity", suspendRejected, ""), "application/problem+json");
      site.state = body.state; site.revision += 1;
      return json(200, { ...site, usage: undefined, php_versions: ["8.2", "8.3"], php_installable: [] });
    }
    if (url.pathname === "/api/v1/session/view-as" && method === "POST") {
      const body = request.postDataJSON();
      server.sent.push({ method, path: url.pathname, body });
      server.who = viewAsSession(body.username);
      return json(200, server.who);
    }
    if (url.pathname === "/api/v1/session/customers" && method === "GET") {
      if (server.customers === "fail") return json(503, problem(503, "Service Unavailable", "The customer list could not be read.", "store_unavailable"), "application/problem+json");
      return json(200, customerList);
    }
    if (url.pathname === "/api/v1/platform") return json(200, platformReport);
    if (url.pathname === "/api/v1/server") return json(200, serverReport);
    if (url.pathname === "/api/v1/services") return json(200, servicesReport);
    if (url.pathname === "/api/v1/websites/jobs") return json(200, { jobs: [] });
    return json(404, problem(404, "Not Found", "", "not_found"), "application/problem+json");
  };
  return server;
}

// ---- Checks -----------------------------------------------------------------------

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();
const host = `panel.example.test:${new URL(origin).port || "80"}`;
const base = `http://${host}`;

async function open(server, width, path = "/websites") {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|503)\b/.test(m.text())) errors.push(`${width}: console: ${m.text()}`); });
  await context.route(`${base}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith("/api/")) return server.handle(route).catch((e) => { if (!/closed|disposed/.test(e.message)) errors.push(`stand-in: ${e.message}`); });
    // A page closed while an asset is on its way drops it; that is not a failure.
    try { const response = await route.fetch({ url: `${origin}${url.pathname}${url.search}` }); await route.fulfill({ response }); } catch { /* context closed */ }
  });
  await page.goto(`${base}${path}`);
  await page.locator("#panel-main").waitFor({ timeout: 15000 });
  await page.waitForLoadState("networkidle");
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const shot = (page, name) => page.screenshot({ path: join(outDir, `${name}.png`) });
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
const row = (page, domain) => page.locator(`[data-testid="website-row"][data-domain="${domain}"]`);
const menu = (page) => page.getByRole("menu");
async function openMenu(page, domain) {
  await row(page, domain).getByTestId("website-actions").click();
  await menu(page).waitFor();
  await settled(page);
}
async function closeMenu(page) {
  await page.keyboard.press("Escape");
  await menu(page).waitFor({ state: "hidden" });
}
const menuItems = (page) => menu(page).locator('[role="menuitem"]').evaluateAll((items) => items.map((i) => i.textContent.replace(/\s+/g, " ").replace(" (opens in a new tab)", "").trim()));
const menuGroups = (page) => menu(page).locator('[data-testid="menu-group"]').evaluateAll((groups) => groups.map((g) => g.dataset.group));
const paletteInput = (page) => page.getByRole("combobox", { name: "Search pages and actions" });
const palettePopup = '[role="dialog"][aria-label="Search pages and actions"]';
const pathAndSearch = (page) => { const url = new URL(page.url()); return `${url.pathname}${url.search}`; };
const statusOf = async (page, domain) => row(page, domain).getByTestId("website-status").getAttribute("data-state");

for (const width of [1440, 390]) {
  // ---- Admin: each row's menu ---------------------------------------------------
  {
    const server = makeServer(adminSession);
    const { context, page } = await open(server, width);
    const tag = `admin ${width}`;
    await page.locator('[data-testid="website-customer"][data-customers="alice"]').waitFor();
    check(`${tag}: no horizontal overflow on Websites`, await noOverflow(page));

    await openMenu(page, "bakery.example.com");
    const one = await menuItems(page);
    check(`${tag}: one customer, live: Open, Customer and Change groups`, JSON.stringify(await menuGroups(page)) === JSON.stringify(["Open", "Customer", "Change"]), (await menuGroups(page)).join(","));
    check(`${tag}: one customer, live: the entries`, JSON.stringify(one) === JSON.stringify(["Manage website", "Open website", "WordPress admin", "Files", "Backups", "View as customer", "Suspend…"]), one.join(" | "));
    check(`${tag}: the existing test ids are kept`, await menu(page).getByTestId("website-details-link").count() === 1 && await menu(page).getByTestId("open-site").count() === 1 && await menu(page).getByTestId("open-admin").count() === 1);
    check(`${tag}: the menu has separators between its groups`, await menu(page).locator('[role="separator"]').count() === 2);
    check(`${tag}: no horizontal overflow with the menu open`, await noOverflow(page));
    await shot(page, `row-menu-one-customer-live-${width}`);
    await closeMenu(page);

    await openMenu(page, "shop.example.com");
    const several = await menuItems(page);
    check(`${tag}: several customers, suspended: View as customer… and Resume`, JSON.stringify(several) === JSON.stringify(["Manage website", "Open website", "Files", "Backups", "View as customer…", "Resume"]), several.join(" | "));
    await shot(page, `row-menu-several-suspended-${width}`);
    await menu(page).getByTestId("row-view-as").click();
    await page.waitForURL((url) => url.pathname === "/customers");
    check(`${tag}: several customers: View as customer… opens Customers filtered on the website`, pathAndSearch(page) === "/customers?q=shop.example.com", pathAndSearch(page));
    await page.goBack();
    await page.locator('[data-testid="website-row"]').first().waitFor();

    await openMenu(page, "studio.example.com");
    const none = await menuItems(page);
    check(`${tag}: no customer: Give a customer a login`, JSON.stringify(none) === JSON.stringify(["Manage website", "Open website", "WordPress admin", "Files", "Backups", "Give a customer a login", "Suspend…"]), none.join(" | "));
    await shot(page, `row-menu-no-customer-${width}`);
    // With the New customer unit in the same build (changed at integration):
    // the entry asks for /customers?new=1&website=<account id>, the job
    // opens with that website picked, and the job's values leave the
    // address so a reload or Back does not open it again.
    const asked = [];
    const note = (frame) => { if (frame === page.mainFrame()) asked.push(new URL(frame.url())); };
    page.on("framenavigated", note);
    await menu(page).getByTestId("row-give-login").click();
    await page.getByTestId("create-login").waitFor({ timeout: 10000 });
    page.off("framenavigated", note);
    const first = asked.find((url) => url.pathname === "/customers");
    check(`${tag}: Give a customer a login asks for /customers?new=1&website=<account id>`, first?.searchParams.get("new") === "1" && first?.searchParams.get("website") === id("c"), asked.map((url) => url.pathname + url.search).join(" then "));
    const pickedNow = await page.locator("[data-testid=pick-website][data-checked]").evaluateAll((els) => els.map((e) => e.getAttribute("data-domain")));
    check(`${tag}: the New customer job opens with that website picked`, JSON.stringify(pickedNow) === JSON.stringify(["studio.example.com"]), pickedNow.join(","));
    await page.waitForURL((url) => url.pathname === "/customers" && url.search === "", { timeout: 5000 }).catch(() => {});
    check(`${tag}: the job's values leave the address`, pathAndSearch(page) === "/customers", pathAndSearch(page));
    check(`${tag}: nothing was sent by opening the job`, !server.requests.some((r) => r.startsWith("POST /api/v1/session/customers")), server.requests.filter((r) => r.startsWith("POST")).join(","));
    await shot(page, `row-give-login-job-${width}`);
    await page.goto(`${base}/websites`);
    await page.locator('[data-testid="website-row"]').first().waitFor();

    await openMenu(page, "old.example.com");
    const gone = await menuItems(page);
    check(`${tag}: partly deleted, no customer: Manage website only (no new login, no Suspend or Resume)`, JSON.stringify(gone) === JSON.stringify(["Manage website"]), gone.join(" | "));
    await shot(page, `row-menu-partly-deleted-${width}`);
    await closeMenu(page);

    // Suspend from the row: the Settings tab's question, then the change.
    await openMenu(page, "bakery.example.com");
    await menu(page).getByTestId("row-suspend").click();
    const dialog = page.getByTestId("suspend-website-dialog");
    await dialog.waitFor();
    await settled(page);
    const dialogText = (await dialog.textContent()).replace(/\s+/g, " ");
    check(`${tag}: the row's Suspend… asks the Settings tab's question`, dialogText.includes("Suspend bakery.example.com?") && dialogText.includes("Visitors see an error page at once. Its PHP, cron jobs and open SFTP sessions stop, and its hosting account cannot sign in. Nothing is deleted; Resume brings it back.")
      && dialogText.includes("A customer login that can open this website keeps working"), dialogText.slice(0, 160));
    check(`${tag}: the dialog links to Customers for the sign-in`, await dialog.getByTestId("suspend-customers-link").count() === 1);
    check(`${tag}: no horizontal overflow with the dialog open`, await noOverflow(page));
    await shot(page, `row-suspend-dialog-${width}`);
    const before = server.sent.length;
    await dialog.getByTestId("cancel-suspend").click();
    await dialog.waitFor({ state: "hidden" });
    check(`${tag}: Keep it live sends nothing`, server.sent.length === before);
    await openMenu(page, "bakery.example.com");
    await menu(page).getByTestId("row-suspend").click();
    await page.getByTestId("confirm-suspend").click();
    await page.getByTestId("row-action-outcome").waitFor();
    const sent = server.sent.at(-1);
    check(`${tag}: Suspend sends POST /api/v1/websites/sites/{id}/state with exactly {state, expected_revision} and the row's revision`,
      sent?.method === "POST" && sent.path === `/api/v1/websites/sites/${id("a")}/state` && JSON.stringify(sent.body) === JSON.stringify({ state: "suspended", expected_revision: 3 }) && sent.csrf, JSON.stringify(sent));
    check(`${tag}: the row shows Suspended`, await statusOf(page, "bakery.example.com") === "suspended");
    const outcome = (await page.getByTestId("row-action-outcome").innerText()).trim();
    check(`${tag}: the outcome is shown`, outcome === "bakery.example.com is suspended. Visitors see an error page.", outcome);
    await page.waitForFunction(() => document.querySelector('[data-testid="row-action-announcer"]')?.textContent.includes("is suspended"), undefined, { timeout: 3000 }).then(() => check(`${tag}: the outcome is announced`, true), () => check(`${tag}: the outcome is announced`, false));
    await openMenu(page, "bakery.example.com");
    check(`${tag}: the row now offers Resume`, (await menuItems(page)).includes("Resume"));
    await menu(page).getByTestId("row-resume").click();
    await page.waitForFunction(() => document.querySelector('[data-testid="row-action-outcome"]')?.textContent.includes("live again"));
    const resumed = server.sent.at(-1);
    check(`${tag}: Resume sends {state: active} with the new revision, without asking`, JSON.stringify(resumed.body) === JSON.stringify({ state: "active", expected_revision: 4 }), JSON.stringify(resumed.body));
    check(`${tag}: the row shows Live again`, await statusOf(page, "bakery.example.com") === "active");
    await shot(page, `row-resumed-${width}`);

    // Refusal, stale revision, unfinished operation.
    for (const [mode, expectWhy, label] of [["refused", suspendRejected, "a refusal"], ["stale", websiteStale, "a stale revision"], ["busy", websiteRecovery, "an unfinished change (503)"]]) {
      server.state = mode;
      await openMenu(page, "studio.example.com");
      await menu(page).getByTestId("row-suspend").click();
      await page.getByTestId("confirm-suspend").click();
      const alert = page.getByTestId("row-action-problem");
      await alert.waitFor();
      await page.getByTestId("suspend-website-dialog").waitFor({ state: "hidden" });
      await settled(page);
      const text = (await alert.textContent()).replace(/\s+/g, " ");
      check(`${tag}: ${label} says what happened, why and the next step`, text.includes("studio.example.com was not suspended.") && text.includes(expectWhy) && text.includes("Next step:"), text.slice(0, 200));
      check(`${tag}: ${label}: the row is unchanged`, await statusOf(page, "studio.example.com") === "active");
      check(`${tag}: ${label}: the revision stays under Technical details`, (await alert.locator("details").textContent()).includes("expected revision 5"));
      const reread = alert.getByRole("button", { name: "Read the list again" });
      check(`${tag}: ${label} offers to read the list again`, await reread.count() === 1);
      if (mode === "stale") await shot(page, `row-stale-revision-${width}`);
      if (mode === "refused") await shot(page, `row-refusal-${width}`);
      const reads = server.requests.filter((r) => r === "GET /api/v1/websites/sites").length;
      await reread.click();
      await alert.waitFor({ state: "hidden" });
      await page.waitForFunction(() => true);
      await page.waitForLoadState("networkidle");
      check(`${tag}: ${label}: Read the list again reads it and clears the problem`, server.requests.filter((r) => r === "GET /api/v1/websites/sites").length === reads + 1);
    }
    server.state = "ok";
    check(`${tag}: no horizontal overflow after the changes`, await noOverflow(page));

    // View as customer with one login: through the shell.
    await openMenu(page, "bakery.example.com");
    await menu(page).getByTestId("row-view-as").click();
    await page.getByTestId("end-view-as").waitFor();
    const viewSent = server.sent.at(-1);
    check(`${tag}: View as customer sends POST /api/v1/session/view-as {username}`, viewSent.path === "/api/v1/session/view-as" && JSON.stringify(viewSent.body) === JSON.stringify({ username: "alice" }), JSON.stringify(viewSent));
    check(`${tag}: the panel now views as alice, on Websites`, new URL(page.url()).pathname === "/websites" && (await page.getByTestId("end-view-as").isVisible()));
    await shot(page, `row-view-as-alice-${width}`);
    await context.close();
  }

  // ---- Admin: the Settings tab's suspend still works with the shared dialog ------
  {
    const server = makeServer(adminSession);
    const { context, page } = await open(server, width, `/websites/sites/${id("c")}/settings`);
    const tag = `admin settings ${width}`;
    await page.getByTestId("change-state").waitFor();
    await page.getByTestId("change-state").click();
    const dialog = page.getByTestId("suspend-website-dialog");
    await dialog.waitFor();
    check(`${tag}: the Settings tab asks the same question`, (await dialog.textContent()).includes("Suspend studio.example.com?"));
    await page.getByTestId("confirm-suspend").click();
    await page.getByTestId("site-action-outcome").waitFor();
    const sent = server.sent.at(-1);
    check(`${tag}: Settings' Suspend sends {state: suspended, expected_revision: 5}`, JSON.stringify(sent?.body) === JSON.stringify({ state: "suspended", expected_revision: 5 }), JSON.stringify(sent?.body));
    check(`${tag}: Settings now offers Resume`, (await page.getByTestId("change-state").innerText()).includes("Resume website"));
    check(`${tag}: no horizontal overflow`, await noOverflow(page));
    await context.close();
  }

  // ---- Admin: Ctrl+K finds customers --------------------------------------------
  {
    const server = makeServer(adminSession);
    const { context, page } = await open(server, width, "/");
    const tag = `admin search ${width}`;
    if (width < 768) await page.getByTestId("open-search").click(); else await page.keyboard.press("Control+k");
    await paletteInput(page).waitFor();
    await page.waitForLoadState("networkidle");
    check(`${tag}: opening search reads the customer logins`, server.requests.includes("GET /api/v1/session/customers"));
    const placeholder = await paletteInput(page).getAttribute("placeholder");
    check(`${tag}: the placeholder names customers`, placeholder === "Search websites, customers, pages and actions…", placeholder);
    await paletteInput(page).fill("ali");
    const alice = page.locator(`${palettePopup} [data-testid="command-customer-alice"]`);
    await alice.waitFor();
    const aliceText = (await alice.innerText()).replace(/\s+/g, " ");
    check(`${tag}: "ali" finds alice by username, with her website and the hint Customer`, aliceText.includes("alice · bakery.example.com") && aliceText.includes("Customer"), aliceText);
    await paletteInput(page).fill("shop");
    await page.locator(`${palettePopup} [data-testid="command-customer-bob"]`).waitFor();
    const groups = await page.locator(`${palettePopup} [role="group"]`).evaluateAll((items) => items.map((g) => g.querySelector('[id]')?.textContent?.trim() ?? g.textContent.trim().split(/\s/)[0]));
    const found = await page.locator(`${palettePopup} [data-testid^="command-customer-"]`).evaluateAll((items) => items.map((i) => i.dataset.testid));
    check(`${tag}: "shop" finds bob and carol by their website's domain`, JSON.stringify(found) === JSON.stringify(["command-customer-bob", "command-customer-carol"]), found.join(","));
    check(`${tag}: no horizontal overflow with search open`, await noOverflow(page));
    await settled(page);
    await shot(page, `search-customer-by-domain-${width}`);
    await paletteInput(page).fill("www.bakery");
    await page.locator(`${palettePopup} [data-testid="command-customer-alice"]`).waitFor();
    check(`${tag}: an alias finds its website's customer`, await page.locator(`${palettePopup} [data-testid^="command-customer-"]`).count() === 1);
    // By keyboard: type, move to the customer, Enter.
    await paletteInput(page).fill("");
    await paletteInput(page).pressSequentially("alice");
    await alice.waitFor();
    for (let i = 0; i < 20 && !(await alice.getAttribute("data-highlighted").then((v) => v !== null)); i += 1) await page.keyboard.press("ArrowDown");
    await settled(page);
    await shot(page, `search-customer-by-username-${width}`);
    await page.keyboard.press("Enter");
    await page.waitForURL((url) => url.pathname === "/customers");
    check(`${tag}: choosing alice opens Customers filtered on her login`, pathAndSearch(page) === "/customers?q=alice", pathAndSearch(page));
    await context.close();
  }

  // ---- Admin: the customer list cannot be read ---------------------------------
  {
    const server = makeServer(adminSession, { customers: "fail" });
    const { context, page } = await open(server, width, "/");
    const tag = `admin search, customers fail ${width}`;
    if (width < 768) await page.getByTestId("open-search").click(); else await page.keyboard.press("Control+k");
    await paletteInput(page).waitFor();
    await paletteInput(page).fill("bakery");
    await page.locator(`${palettePopup} [data-testid="command-site-${id("a")}"]`).waitFor();
    check(`${tag}: search still finds the website`, true);
    check(`${tag}: and no customer`, await page.locator(`${palettePopup} [data-testid^="command-customer-"]`).count() === 0);
    await paletteInput(page).fill("backups");
    await page.locator(`${palettePopup} [data-testid="command-page-backups"]`).waitFor({ timeout: 3000 }).then(() => check(`${tag}: search still finds pages`, true), async () => {
      const ids = await page.locator(`${palettePopup} [data-testid^="command-page-"]`).evaluateAll((items) => items.map((i) => i.dataset.testid));
      check(`${tag}: search still finds pages`, ids.length > 0, ids.join(","));
    });
    check(`${tag}: no error is shown in search`, await page.locator(`${palettePopup} [role="alert"]`).count() === 0);
    await context.close();
  }

  // ---- A customer, and an admin viewing as one ----------------------------------
  for (const [who, label] of [[customerSession, "customer"], [viewAsSession("alice"), "view-as"]]) {
    const server = makeServer(who);
    const { context, page } = await open(server, width);
    const tag = `${label} ${width}`;
    await row(page, "bakery.example.com").waitFor();
    await openMenu(page, "bakery.example.com");
    const items = await menuItems(page);
    check(`${tag}: the row menu only opens pages, as before`, JSON.stringify(items) === JSON.stringify(["Manage website", "Open website", "WordPress admin", "Files", "Backups"]), items.join(" | "));
    check(`${tag}: no group labels`, (await menuGroups(page)).length === 0);
    await shot(page, `row-menu-${label}-${width}`);
    await closeMenu(page);
    if (width < 768) await page.getByTestId("open-search").click(); else await page.keyboard.press("Control+k");
    await paletteInput(page).waitFor();
    await paletteInput(page).fill("alice");
    await page.waitForLoadState("networkidle");
    check(`${tag}: search finds no customer`, await page.locator(`${palettePopup} [data-testid^="command-customer-"]`).count() === 0);
    check(`${tag}: no request for the customer list`, !server.requests.some((r) => r.includes("/api/v1/session/customers")), server.requests.filter((r) => r.includes("customers")).join(","));
    check(`${tag}: no state change was sent`, server.sent.length === 0);
    check(`${tag}: no horizontal overflow`, await noOverflow(page));
    await context.close();
  }
}

// ---- Keyboard only: the row menu, Suspend…, confirm ------------------------------
{
  const server = makeServer(adminSession);
  const { context, page } = await open(server, 1440);
  const tag = "keyboard 1440";
  await page.locator('[data-testid="website-customer"][data-customers="alice"]').waitFor();
  const trigger = row(page, "studio.example.com").getByTestId("website-actions");
  let reached = false;
  for (let i = 0; i < 120 && !reached; i += 1) {
    await page.keyboard.press("Tab");
    reached = await trigger.evaluate((el) => el === document.activeElement);
  }
  check(`${tag}: Tab reaches studio's Actions button`, reached);
  await page.keyboard.press("Enter");
  await menu(page).waitFor();
  const target = menu(page).getByTestId("row-suspend");
  let on = false;
  for (let i = 0; i < 12 && !on; i += 1) {
    await page.keyboard.press("ArrowDown");
    on = await target.evaluate((el) => el === document.activeElement || el.hasAttribute("data-highlighted"));
  }
  check(`${tag}: the arrow keys reach Suspend…`, on);
  await shot(page, "keyboard-row-menu-1440");
  await page.keyboard.press("Enter");
  const dialog = page.getByTestId("suspend-website-dialog");
  await dialog.waitFor();
  await settled(page);
  // Focus starts in the dialog; Tab to Suspend website.
  const confirm = page.getByTestId("confirm-suspend");
  let ready = false;
  for (let i = 0; i < 8 && !ready; i += 1) {
    ready = await confirm.evaluate((el) => el === document.activeElement);
    if (!ready) await page.keyboard.press("Tab");
  }
  check(`${tag}: Tab reaches Suspend website in the dialog`, ready);
  await page.keyboard.press("Enter");
  await page.getByTestId("row-action-outcome").waitFor();
  check(`${tag}: suspended by keyboard: the request and the row`, JSON.stringify(server.sent.at(-1)?.body) === JSON.stringify({ state: "suspended", expected_revision: 5 }) && await statusOf(page, "studio.example.com") === "suspended");
  await page.waitForTimeout(100);
  const focused = await page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? document.activeElement?.tagName);
  check(`${tag}: focus goes back to the row's Actions button`, focused === "website-actions", focused);
  await context.close();
}

await browser.close();
for (const e of errors) console.log(`ERROR ${e}`);
check("no page errors or unexpected console errors", errors.length === 0, String(errors.length));
console.log(`\n${pass} PASS, ${fail} FAIL`);
process.exit(fail ? 1 : 0);
