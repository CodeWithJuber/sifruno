// Browser proof for unit u01-customer-home (batch ux-flows-a): what "/" shows
// a customer and an admin, before and after the change.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/*-api.ts, auth-api.ts). No panel server, no root broker and
// no dev VM are involved. Nothing here is a secret: the session token is 43
// letters "c", the ids are one repeated hex digit, the names are example.com.
//
//   node home-proof.mjs <origin> <phase> <out-dir> <customer-routes.json>
//
// phase:
//   before     the base commit's build: records what each role sees (OBSERVED)
//   committed  the unit's commit as it is: the admin's Home must not change,
//              and records what a customer sees without the integrator's change
//   after      the unit's commit plus the one-line change in shell/views.tsx
//              that the integrator makes: every promise is a PASS/FAIL line
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync, existsSync } from "node:fs";
import { join } from "node:path";

// Playwright is installed globally in this container (NODE_PATH); nothing is installed for this proof.
const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, phase, outDir, routesFile] = process.argv.slice(2);
if (!origin || !["before", "committed", "after"].includes(phase) || !outDir || !routesFile) {
  console.error("usage: node home-proof.mjs <origin> <before|committed|after> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });

// ---- The server's customer table, to tell which routes a customer may use ----

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((route) => customerMay(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
// The table's name for a request ("GET /api/v1/websites/sites/{account_id}"), or undefined.
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data ----------------------------------------------------------

const now = new Date("2026-12-08T10:00:00Z");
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
const bakery = website("a", "bakery.example.com", { usage: { disk_used_bytes: Math.round(4.4 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false } });
const shop = website("b", "shop.example.com", { kind: "php", state: "suspended", wordpress_version: "", admin_url: "",
  usage: { disk_used_bytes: 300 * 1024 ** 2, disk_limit_bytes: 2 * gib, traffic_month: "2026-12", traffic_bytes: 12 * 1024 ** 2, traffic_complete: true } });
const studio = website("c", "studio.example.com", { usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(0.8 * gib), traffic_complete: true } });
const garden = website("d", "garden.example.com", { kind: "php", wordpress_version: "", admin_url: "" });

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-08T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "bakery", role: "customer", routes: customerRoutes });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "bakery", routes: customerRoutes });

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
const backupStorage = { ready: true, public_key: "", configured: true, target: null, password_saved: true, nightly_at: "02:30", timezone: "UTC",
  last_drill: { account_id: id("a"), domain: "bakery.example.com", passed: true, checked_at: "2026-12-07T02:40:00Z", files: 10, message: "" }, last_prune: null };
const customerList = { items: [{ username: "bakery", websites: [id("a"), id("b")], disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z" }], capacity: 500 };

const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel. It manages your own websites; ask whoever runs this server for anything else.", error: "customer_not_allowed" };

// One scenario: who is signed in and what the website list answers.
const scenarios = {
  "customer-two": { who: customerSession, sites: [bakery, shop], what: "a customer with two websites, one suspended" },
  "customer-one": { who: customerSession, sites: [studio], what: "a customer with one website" },
  "customer-none": { who: customerSession, sites: [], what: "a customer with no website" },
  "customer-unread": { who: customerSession, sites: null, what: "a customer whose website list cannot be read (HTTP 503)" },
  "view-as": { who: viewAsSession, sites: [bakery, shop], what: "an admin viewing as the customer bakery" },
  admin: { who: adminSession, sites: [bakery, shop, studio, garden], what: "the admin" },
};

// ---- Answering the API --------------------------------------------------------

function answer(scenario, requests, state = { signedIn: true }) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    requests.push({ method, path: url.pathname, name, access });
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, state.signedIn ? scenario.who : { authenticated: false });
    if (url.pathname === "/api/v1/session/login" && method === "POST") { state.signedIn = true; return json(200, scenario.who); }
    if (!state.signedIn) return json(401, { type: "about:blank", title: "Unauthorized", status: 401, detail: "Sign in first.", error: "unauthorized" }, "application/problem+json");
    // A restricted session is refused every admin-only route, as the server does.
    const limited = scenario.who.role === "customer" || Boolean(scenario.who.view_as);
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites") return scenario.sites ? json(200, { sites: scenario.sites }) : json(503, { type: "about:blank", title: "Service Unavailable", status: 503, detail: "", error: "unavailable" }, "application/problem+json");
    const one = /^\/api\/v1\/websites\/sites\/([a-f0-9]{32})$/.exec(url.pathname);
    if (one && method === "GET") {
      const site = (scenario.sites ?? []).find((s) => s.account_id === one[1]);
      return site ? json(200, { ...site, php_versions: ["8.2", "8.3"], php_installable: [] }) : json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "", error: "website_not_found" }, "application/problem+json");
    }
    if (url.pathname === "/api/v1/platform") return json(200, platformReport);
    if (url.pathname === "/api/v1/server") return json(200, serverReport);
    if (url.pathname === "/api/v1/services") return json(200, servicesReport);
    if (url.pathname === "/api/v1/websites/jobs") return json(200, { jobs: [] });
    if (url.pathname === "/api/v1/websites/backup-storage") return json(200, backupStorage);
    if (url.pathname === "/api/v1/session/customers") return json(200, customerList);
    // Anything else (a website tab's own reads when the proof follows a link) has no stand-in.
    return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "", error: "not_found" }, "application/problem+json");
  };
}

// ---- Checks -------------------------------------------------------------------

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const observed = (name, value) => console.log(`OBSERVED  ${name}: ${value}`);
const errors = [];

const browser = await chromium.launch();
const widths = [390, 1440];
// The panel is opened at a name, as a customer opens it from its own
// computer: on 127.0.0.1 the panel takes the browser to be on the server
// itself and reads the server's readings before anyone signs in. Every
// request to the name is answered from the preview server or the stand-ins.
const host = `panel.example.test:${new URL(origin).port || "80"}`;
const base = `http://${host}`;

async function open(scenarioName, width, { signedIn = true } = {}) {
  const scenario = scenarios[scenarioName];
  const context = await browser.newContext({ viewport: { width, height: width === 390 ? 844 : 900 }, deviceScaleFactor: 2 });
  const page = await context.newPage();
  // The same moment in every run, so a time on screen ("checked 10:00") does not differ between runs.
  await page.clock.setFixedTime(now);
  const requests = [];
  const state = { signedIn };
  page.on("pageerror", (e) => errors.push(`${scenarioName} ${width}: pageerror: ${e.message}`));
  // Refusals and missing stand-ins are expected; the browser logs each one.
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|503)\b/.test(m.text())) errors.push(`${scenarioName} ${width}: console: ${m.text()}`); });
  const api = answer(scenario, requests, state);
  await context.route(`${base}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith("/api/")) return api(route);
    const response = await route.fetch({ url: `${origin}${url.pathname}${url.search}` });
    return route.fulfill({ response });
  });
  return { context, page, requests, scenario };
}

async function settle(page) {
  // The page's own heading is there only once the sign-in check has answered
  // and the panel is drawn (the phone layout keeps the menu, with "Signed in
  // as", out of the document until it is opened).
  await page.locator("#page-title").waitFor({ timeout: 15000 });
  await page.waitForLoadState("networkidle");
  await page.evaluate(() => document.fonts.ready);
  // Skeletons gone.
  await page.waitForFunction(() => !document.querySelector('#panel-main [data-slot="skeleton"]'), undefined, { timeout: 15000 });
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const count = (page, selector) => page.locator(selector).count();
const mainText = (page) => page.evaluate(() => document.getElementById("panel-main")?.innerText ?? "");
const shot = async (page, name) => { const file = join(outDir, `${name}.png`); await page.screenshot({ path: file, fullPage: true }); return file; };

// What is on the page, by the ids and words each Home uses.
async function inventory(page) {
  const text = await mainText(page);
  return {
    path: new URL(page.url()).pathname,
    heading: (await page.locator("#page-title").innerText().catch(() => "")).trim(),
    customerHome: await count(page, '#panel-main [data-testid="customer-home"]'),
    websitesList: await count(page, '#panel-main [data-testid="websites-page"]'),
    serverStrip: await count(page, '#panel-main [data-testid="server-overview"]'),
    getStarted: await count(page, '#panel-main [data-testid="get-started"]'),
    homeNewWebsite: await count(page, '#panel-main [data-testid="home-new-website"]'),
    newWebsiteLinks: await count(page, '#panel-main a[href="/websites/new"]'),
    moveLinks: await count(page, '#panel-main a[href^="/websites/move"]'),
    saysThisServer: /\bThis server\b/.test(text),
    saysNewWebsite: /New website/i.test(text),
    saysGetStarted: /Get started/i.test(text),
    saysMoveAWebsite: /Move a website/i.test(text),
    freshness: (await page.getByTestId("freshness").innerText().catch(() => "(not shown)")).replace(/\s+/g, " ").trim(),
  };
}

// The panel's own rule for a page a customer may open (shell/pages.ts, customerPage).
const customerPath = (path) => path === "/" || path === "/websites" || path === "/websites/files" || path === "/account" || path === "/setup" || /^\/websites\/sites\/[a-f0-9]{32}(\/(domains|files|databases|backups|cron|logs|settings))?$/.test(path);
const adminOnlyPath = (path) => /^\/(settings|server|customers|security)(\/|$)/.test(path) || path === "/websites/new" || path.startsWith("/websites/move") || path.startsWith("/websites/static") || path === "/activity";

// Two screenshots, pixel by pixel, in the browser (no image library is installed).
async function differingPixels(page, fileA, fileB) {
  const [a, b] = [fileA, fileB].map((f) => readFileSync(f).toString("base64"));
  return page.evaluate(async ([a, b]) => {
    const bitmap = async (b64) => createImageBitmap(await (await fetch(`data:image/png;base64,${b64}`)).blob());
    const [ia, ib] = [await bitmap(a), await bitmap(b)];
    if (ia.width !== ib.width || ia.height !== ib.height) return { sameSize: false, a: `${ia.width}x${ia.height}`, b: `${ib.width}x${ib.height}`, differing: -1 };
    const data = (image) => { const c = new OffscreenCanvas(image.width, image.height); const g = c.getContext("2d"); g.drawImage(image, 0, 0); return g.getImageData(0, 0, image.width, image.height).data; };
    const [da, db] = [data(ia), data(ib)];
    let differing = 0;
    for (let i = 0; i < da.length; i += 4) if (da[i] !== db[i] || da[i + 1] !== db[i + 1] || da[i + 2] !== db[i + 2] || da[i + 3] !== db[i + 3]) differing += 1;
    return { sameSize: true, differing, total: da.length / 4 };
  }, [a, b]);
}

// ---- The run ------------------------------------------------------------------

console.log(`# u01-customer-home: "/" as each role, phase "${phase}", build served at ${origin}, opened at ${base}`);
console.log("# Stand-in API answers (synthetic JSON answered in the browser). No panel server, no root broker, no dev VM.");

try {
  // -- The admin's Home ---------------------------------------------------------
  for (const width of widths) {
    console.log(`\n## ${scenarios.admin.what}, ${width} px`);
    const { context, page, requests } = await open("admin", width);
    await page.goto(`${base}/`);
    await settle(page);
    await page.getByTestId("get-started").waitFor();
    const file = await shot(page, `${phase}-admin-${width}`);
    const text = await mainText(page);
    const seen = await inventory(page);
    writeFileSync(join(outDir, `${phase}-admin-${width}.txt`), text);
    if (phase === "before") {
      observed("the admin's Home", `"This server" strip ${seen.serverStrip ? "shown" : "absent"}, Get started ${seen.getStarted ? "shown" : "absent"}, "New website" ${seen.homeNewWebsite ? "shown" : "absent"}`);
      observed("requests", [...new Set(requests.map((r) => `${r.method} ${r.path}`))].join(", "));
    } else {
      check(`admin ${width}: Home still shows "This server", Get started and "New website"`, seen.serverStrip === 1 && seen.getStarted === 1 && seen.homeNewWebsite === 1 && seen.customerHome === 0, JSON.stringify(seen));
      const beforeText = join(outDir, `before-admin-${width}.txt`);
      const beforeShot = join(outDir, `before-admin-${width}.png`);
      if (existsSync(beforeText) && existsSync(beforeShot)) {
        check(`admin ${width}: every word on Home is the same as before the change`, readFileSync(beforeText, "utf8") === text);
        const diff = await differingPixels(page, beforeShot, file);
        check(`admin ${width}: the screenshot is the same as before the change, pixel for pixel`, diff.sameSize && diff.differing === 0, JSON.stringify(diff));
      } else check(`admin ${width}: a "before" run to compare with`, false, "run phase before first");
    }
    check(`admin ${width}: no sideways scroll`, await noOverflow(page));
    await context.close();
  }

  // -- A customer's "/" ----------------------------------------------------------
  const customerScenarios = phase === "after" ? ["customer-two", "customer-one", "customer-none", "customer-unread", "view-as"] : ["customer-two", "customer-one", "customer-none"];
  for (const name of customerScenarios) {
    for (const width of widths) {
      const { context, page, requests, scenario } = await open(name, width);
      console.log(`\n## ${scenario.what}, ${width} px`);
      await page.goto(`${base}/`);
      await settle(page);
      await shot(page, `${phase}-${name}-${width}`);
      const text = await mainText(page);
      writeFileSync(join(outDir, `${phase}-${name}-${width}.txt`), text);
      const seen = await inventory(page);
      const asked = [...new Set(requests.map((r) => `${r.method} ${r.path}`))];
      const refused = [...new Set(requests.filter((r) => r.access === "adminOnly").map((r) => r.name))];

      if (phase !== "after") {
        observed("address and heading", `${seen.path}, h1 "${seen.heading}"`);
        observed("what fills the page", seen.customerHome ? "the customer's Home" : seen.websitesList ? "the Websites list (WebsitesList, the same component as /websites)" : seen.serverStrip ? "the admin's Home" : "something else");
        observed("admin's Home parts", `"This server" strip ${seen.serverStrip ? "SHOWN" : "absent"}, Get started ${seen.getStarted ? "SHOWN" : "absent"}, "New website" ${seen.saysNewWebsite ? "SHOWN" : "absent"}, "Move a website" ${seen.saysMoveAWebsite ? "SHOWN" : "absent"}`);
        observed("top bar's light (1440 px only)", seen.freshness);
        observed("requests", asked.join(", "));
        observed("admin-only routes asked for", refused.length ? refused.join(", ") : "none");
        observed("no sideways scroll", String(await noOverflow(page)));
        await context.close();
        continue;
      }

      const tag = `${name} ${width}`;
      check(`${tag}: "/" shows the customer's Home`, seen.customerHome === 1 && seen.websitesList === 0 && seen.path === "/", JSON.stringify(seen));
      check(`${tag}: no "New website" control`, !seen.saysNewWebsite && seen.homeNewWebsite === 0 && seen.newWebsiteLinks === 0);
      check(`${tag}: no server readings ("This server")`, seen.serverStrip === 0 && !seen.saysThisServer);
      check(`${tag}: no Get started steps`, seen.getStarted === 0 && !seen.saysGetStarted);
      check(`${tag}: no "Move a website"`, !seen.saysMoveAWebsite && seen.moveLinks === 0);
      check(`${tag}: nothing about other customers or the admin's screens in the words`, !/\b(Customers|Settings|Security|Server page|whoever runs this server|hosting provider)\b/.test(text), text.match(/\b(Customers|Settings|Security|Server page|whoever runs this server|hosting provider)\b/)?.[0]);
      check(`${tag}: Home asked for no admin-only route`, refused.length === 0, refused.join(", "));
      check(`${tag}: Home asked only for routes in the customer table`, requests.every((r) => r.name && customerMay(r.access)), requests.filter((r) => !r.name || !customerMay(r.access)).map((r) => `${r.method} ${r.path}`).join(", "));
      check(`${tag}: the help line says who to ask ("Contact your host.")`, /Contact your host\./.test(await page.getByTestId("customer-home-help").innerText().catch(() => "")));
      check(`${tag}: no sideways scroll`, await noOverflow(page));

      // Every link in the page's content.
      const links = await page.locator("#panel-main a[href]").evaluateAll((as) => as.map((a) => ({ href: a.getAttribute("href"), text: a.textContent.replace(/\s+/g, " ").trim(), external: a.target === "_blank" })));
      const internal = [...new Set(links.filter((l) => !l.external).map((l) => l.href.split("?")[0]))];
      const external = links.filter((l) => l.external);
      const ownAddresses = (scenario.sites ?? []).flatMap((s) => [s.url, s.admin_url].filter(Boolean));
      check(`${tag}: every link in the page goes to a page a customer can open (${internal.length} addresses)`, internal.every(customerPath), internal.filter((p) => !customerPath(p)).join(", "));
      check(`${tag}: no link to Settings, Server, Customers, Security, New website or Move`, !internal.some(adminOnlyPath), internal.filter(adminOnlyPath).join(", "));
      check(`${tag}: links that leave the panel go only to the customer's own websites (${external.length})`, external.every((l) => ownAddresses.includes(l.href)), external.filter((l) => !ownAddresses.includes(l.href)).map((l) => l.href).join(", "));

      if (name === "customer-two" || name === "view-as") {
        const rows = page.getByTestId("customer-website");
        check(`${tag}: both websites are listed with their state in words`, await rows.count() === 2 && /Running/.test(await rows.nth(0).innerText() + await rows.nth(1).innerText()) && /Suspended/.test(await rows.nth(0).innerText() + await rows.nth(1).innerText()));
        const suspended = page.getByTestId(`customer-attention-suspended-${id("b")}`);
        const suspendedText = await suspended.innerText().catch(() => "");
        check(`${tag}: the suspended website says only your host can resume it`, /shop\.example\.com/.test(suspendedText) && /Only your host can resume this website\./.test(suspendedText), suspendedText);
        check(`${tag}: the suspended website offers no button to resume it`, await suspended.locator("a, button").count() === 0);
        const disk = page.getByTestId(`customer-attention-disk-${id("a")}`);
        const diskText = await disk.innerText().catch(() => "");
        check(`${tag}: a website at 88% of its disk space is in Needs attention, with what to do`, /bakery\.example\.com/.test(diskText) && /88%/.test(diskText) && await disk.locator(`a[href="/websites/sites/${id("a")}/files"]`).count() === 1, diskText);
        const usage = page.getByTestId("customer-usage");
        const usageText = await usage.innerText().catch(() => "");
        check(`${tag}: Usage shows each website's disk space and traffic in words`, /4\.4\sGiB of 5\sGiB/.test(usageText) && /300\sMiB of 2\sGiB/.test(usageText) && /December 2026/.test(usageText), usageText);
        check(`${tag}: Usage marks the website at 88% as a warning and the other as fine`, await usage.locator(`[data-testid="customer-usage-${id("a")}"][data-tone="warning"]`).count() === 1 && await usage.locator(`[data-testid="customer-usage-${id("b")}"][data-tone="success"]`).count() === 1);
        for (const job of ["files", "databases", "backups", "domains"]) {
          check(`${tag}: the running website has a ${job} link straight to that tab`, await page.locator(`[data-testid="customer-website"][data-account-id="${id("a")}"] a[href="/websites/sites/${id("a")}/${job}"]`).count() === 1);
        }
      }
      if (name === "view-as") check(`${tag}: the "Viewing as" banner is still above the page`, await count(page, '[data-testid="view-as-banner"]') === 1);
      if (name === "customer-one") {
        const centre = page.getByTestId("customer-one-website");
        check(`${tag}: the one website is the centre of the page, not a one-row list`, await centre.count() === 1 && await page.getByTestId("customer-website").count() === 0 && /studio\.example\.com/.test(await centre.locator("h2").innerText()));
        check(`${tag}: its state is in words`, /Running/.test(await centre.innerText()));
        for (const job of ["files", "databases", "backups", "domains"]) {
          check(`${tag}: a ${job} link straight to that tab`, await centre.locator(`a[href="/websites/sites/${id("c")}/${job}"]`).count() === 1);
        }
        check(`${tag}: nothing needs attention, and the page says so`, await count(page, '[data-testid="customer-attention"]') === 0 && await count(page, '[data-testid="customer-all-clear"]') === 1);
        check(`${tag}: Usage shows its disk space and traffic`, /1\.2\sGiB of 5\sGiB/.test(await page.getByTestId("customer-usage").innerText().catch(() => "")));
      }
      if (name === "customer-none") {
        check(`${tag}: an honest empty state`, /Your host has not given this login a website yet\./.test(text), text);
        check(`${tag}: no Usage and no Needs attention without a website`, await count(page, '[data-testid="customer-usage"]') === 0 && await count(page, '[data-testid="customer-attention"]') === 0);
      }
      if (name === "customer-unread") {
        const problem = await page.getByTestId("customer-home-problem").innerText().catch(() => "");
        check(`${tag}: a list that cannot be read says what happened, why and what to do, with a retry`, /could not be loaded/.test(problem) && /Next step:/.test(problem) && /contact your host/i.test(problem) && await page.getByTestId("customer-home-problem").getByRole("button", { name: "Try again" }).count() === 1, problem);
        check(`${tag}: the problem does not send the customer to the server's services or logs`, !/Sifruno service|on this server|service log/.test(problem), problem);
      }

      // The same page in the dark theme and right-to-left: the layout holds (screenshots to look at).
      if (name === "customer-two" || name === "customer-one") {
        // Colours fade from one theme to the other: the screenshot waits for the fade to end.
        await page.evaluate(() => document.documentElement.classList.add("dark"));
        await page.waitForTimeout(600);
        await shot(page, `${phase}-${name}-${width}-dark`);
        check(`${tag}: dark theme: no sideways scroll`, await noOverflow(page));
        await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "rtl"; });
        await page.waitForTimeout(600);
        await shot(page, `${phase}-${name}-${width}-rtl`);
        check(`${tag}: right-to-left (dir="rtl" on the page): no sideways scroll`, await noOverflow(page));
        await page.evaluate(() => { document.documentElement.dir = "ltr"; });
      }

      // Follow each link once (1440 px): the page it opens is not the "for the server's admin" notice.
      if (width === 1440 && internal.length) {
        let refusedPages = 0;
        for (const path of internal) {
          await page.goto(`${base}${path}`);
          await page.locator("#panel-main").waitFor();
          await page.waitForLoadState("networkidle");
          if (await count(page, '[data-testid="admin-page-notice"]') > 0 || new URL(page.url()).pathname !== path) refusedPages += 1;
        }
        check(`${tag}: following each of the ${internal.length} links opens its page, never "This page is for the server's admin"`, refusedPages === 0, `${refusedPages} refused`);
      }
      await context.close();
    }
  }

  // -- Where sign-in lands a customer --------------------------------------------
  // Opened at a name (not on the server itself), signed out, at "/": the sign-in form, then the page.
  {
    console.log("\n## a customer signs in at the panel's address (/), 1440 px");
    const { context, page } = await open("customer-two", 1440, { signedIn: false });
    await page.goto(`${base}/`);
    await page.getByTestId("admin-sign-in").waitFor();
    await page.locator("#sign-in-username").fill("bakery");
    await page.locator("#sign-in-password").fill("synthetic stand-in, not a password");
    await page.locator("#sign-in-code").fill("000000");
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
    await settle(page);
    await shot(page, `${phase}-customer-after-sign-in-1440`);
    const seen = await inventory(page);
    if (phase === "after") check(`sign-in at "/" lands the customer on its Home`, seen.path === "/" && seen.customerHome === 1 && seen.serverStrip === 0, JSON.stringify(seen));
    else {
      observed("after sign-in at /", `stays on ${seen.path}, h1 "${seen.heading}", ${seen.customerHome ? "the customer's Home" : seen.websitesList ? "the Websites list" : seen.serverStrip ? "the admin's Home" : "something else"}`);
    }
    await context.close();
  }
} finally {
  await browser.close();
}

console.log("");
for (const e of errors) console.log(`PAGE ERROR  ${e}`);
if (phase !== "before") check("no page errors or unexpected console errors in any scenario", errors.length === 0, `${errors.length}`);
console.log(`\n${phase}: ${pass} PASS, ${fail} FAIL`);
process.exit(fail ? 1 : 0);
