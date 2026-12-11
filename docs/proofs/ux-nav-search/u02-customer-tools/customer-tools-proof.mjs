// Browser proof for unit u02-customer-tools (batch ux-nav-search): a
// customer's Home as a tools page, with website cards, a search box and the
// account at a glance; and the admin's Home, which must not change.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/*-api.ts, auth-api.ts). No panel server, no root broker and
// no dev VM are involved. Nothing here is a secret: the session token is 43
// letters "c", the ids are one repeated hex digit, the names are example.com.
//
//   node customer-tools-proof.mjs <origin> <before|after> <out-dir> <customer-routes.json>
//
// before: the base commit's build. Records the admin's Home (text and
//         screenshots) and what a customer with three websites sees.
// after:  the unit's build. Every promise is a PASS/FAIL line; the admin's
//         Home is compared with the before run, pixel by pixel.
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync, existsSync } from "node:fs";
import { join } from "node:path";

// Playwright is installed globally in this container (NODE_PATH); nothing is installed for this proof.
const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, phase, outDir, routesFile] = process.argv.slice(2);
if (!origin || !["before", "after"].includes(phase) || !outDir || !routesFile) {
  console.error("usage: node customer-tools-proof.mjs <origin> <before|after> <out-dir> <customer-routes.json>");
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
const usage = (used, limit, traffic, complete = false) => ({ disk_used_bytes: Math.round(used * gib), disk_limit_bytes: limit * gib, traffic_month: "2026-12", traffic_bytes: Math.round(traffic * gib), traffic_complete: complete });
const website = (digit, domain, change = {}) => ({
  account_id: id(digit), username: `site${digit}`, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: usage(1.2, 5, 3.4), aliases: [], redirect_count: 0, ...change,
});
const phpSite = { kind: "php", wordpress_version: "", admin_url: "", php_version: "8.2" };
const studio = website("a", "studio.example.com");
const workshop = website("b", "workshop.example.com", { ...phpSite, usage: usage(0.3, 2, 0.012, true) });
const bakery = website("c", "bakery.example.com", { usage: usage(4.4, 5, 3.4) });
const shop = website("d", "shop.example.com", { ...phpSite, usage: usage(0.3, 2, 0.012, true) });
const garden = website("e", "garden.example.com", { usage: usage(0.8, 5, 0.5, true) });
const cafe = website("f", "cafe.example.com", { ...phpSite, usage: usage(0.1, 1, 0.05) });
const atelier = website("1", "atelier.example.com", { usage: usage(2.0, 10, 1.1) });

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-08T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "bakery", role: "customer", routes: customerRoutes });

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
  last_drill: { account_id: id("c"), domain: "bakery.example.com", passed: true, checked_at: "2026-12-07T02:40:00Z", files: 10, message: "" }, last_prune: null };
const customerList = { items: [{ username: "bakery", websites: [id("c"), id("d")], disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z" }], capacity: 500 };

const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel. It manages your own websites; ask whoever runs this server for anything else.", error: "customer_not_allowed" };

const scenarios = {
  "one-wp": { who: customerSession, sites: [studio], what: "a customer with one WordPress website" },
  "one-php": { who: customerSession, sites: [workshop], what: "a customer with one PHP website" },
  three: { who: customerSession, sites: [bakery, shop, garden], what: "a customer with three websites, one at 88% of its disk space" },
  five: { who: customerSession, sites: [bakery, shop, garden, cafe, atelier], what: "a customer with five websites" },
  admin: { who: adminSession, sites: [bakery, shop, studio, garden], what: "the admin" },
};

// ---- Answering the API --------------------------------------------------------

function answer(scenario, requests) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    requests.push({ method, path: url.pathname, name, access });
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, scenario.who);
    // A restricted session is refused every admin-only route, as the server does.
    const limited = scenario.who.role === "customer" || Boolean(scenario.who.view_as);
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites") return json(200, { sites: scenario.sites });
    const one = /^\/api\/v1\/websites\/sites\/([a-f0-9]{32})$/.exec(url.pathname);
    if (one && method === "GET") {
      const site = scenario.sites.find((s) => s.account_id === one[1]);
      return site ? json(200, { ...site, php_versions: ["8.2", "8.3"], php_installable: [] }) : json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "", error: "website_not_found" }, "application/problem+json");
    }
    if (url.pathname === "/api/v1/platform") return json(200, platformReport);
    if (url.pathname === "/api/v1/server") return json(200, serverReport);
    if (url.pathname === "/api/v1/services") return json(200, servicesReport);
    if (url.pathname === "/api/v1/websites/jobs") return json(200, { jobs: [] });
    if (url.pathname === "/api/v1/websites/backup-storage") return json(200, backupStorage);
    if (url.pathname === "/api/v1/session/customers") return json(200, customerList);
    // Anything else (a website tab's own reads when the proof follows a tile) has no stand-in.
    return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "", error: "not_found" }, "application/problem+json");
  };
}

// ---- Checks -------------------------------------------------------------------

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? ` (${detail})` : ""}`); };
const observed = (name, value) => console.log(`OBSERVED  ${name}: ${value}`);
const errors = [];

const browser = await chromium.launch();
const widths = [390, 1440];
const heightOf = (width) => (width === 390 ? 844 : 900);
// The panel is opened at a name, as a customer opens it from its own
// computer: on 127.0.0.1 the panel takes the browser to be on the server
// itself. Every request to the name is answered from the preview server or
// the stand-ins.
const host = `panel.example.test:${new URL(origin).port || "80"}`;
const base = `http://${host}`;

async function open(scenarioName, width, context) {
  const scenario = scenarios[scenarioName];
  const ctx = context ?? await browser.newContext({ viewport: { width, height: heightOf(width) }, deviceScaleFactor: 2 });
  const page = await ctx.newPage();
  // The same moment in every run, so a time on screen does not differ between runs.
  await page.clock.setFixedTime(now);
  const requests = [];
  page.on("pageerror", (e) => errors.push(`${scenarioName} ${width}: pageerror: ${e.message}`));
  // Refusals and missing stand-ins are expected; the browser logs each one.
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|503)\b/.test(m.text())) errors.push(`${scenarioName} ${width}: console: ${m.text()}`); });
  const api = answer(scenario, requests);
  await page.route(`${base}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith("/api/")) return api(route);
    const response = await route.fetch({ url: `${origin}${url.pathname}${url.search}` });
    return route.fulfill({ response });
  });
  return { ctx, page, requests, scenario };
}

async function settle(page) {
  await page.locator("#page-title").waitFor({ timeout: 15000 });
  await page.waitForLoadState("networkidle");
  await page.evaluate(() => document.fonts.ready);
  await page.waitForFunction(() => !document.querySelector('#panel-main [data-slot="skeleton"]'), undefined, { timeout: 15000 });
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const shot = async (page, name, fullPage = true) => { const file = join(outDir, `${name}.png`); await page.screenshot({ path: file, fullPage }); return file; };
const mainText = (page) => page.evaluate(() => document.getElementById("panel-main")?.innerText ?? "");
const testIds = (page, prefix) => page.evaluate((p) => [...document.querySelectorAll(`[data-testid^="${p}"]`)].map((e) => e.getAttribute("data-testid")), prefix);

// The tiles on screen, in order: [tool id, href, target, rel].
const tiles = (page) => page.evaluate(() => [...document.querySelectorAll('[data-testid="customer-tools"] a[data-testid^="customer-tool-"]')]
  .map((a) => [a.getAttribute("data-testid").replace("customer-tool-", ""), a.getAttribute("href"), a.getAttribute("target") ?? "", a.getAttribute("rel") ?? ""]));
const groupsShown = (page) => page.evaluate(() => [...document.querySelectorAll('[data-testid^="customer-tool-group-"]')].map((g) => g.getAttribute("data-testid").replace("customer-tool-group-", "")));

// The panel's own rule for a page a customer may open (shell/pages.ts, customerPage).
const customerPath = (path) => path === "/" || path === "/websites" || path === "/websites/files" || path === "/account" || path === "/setup" || /^\/websites\/sites\/[a-f0-9]{32}(\/(domains|files|databases|backups|cron|logs|settings))?$/.test(path);

// The expected tiles of a running website, by site-page.ts's segments.
const expected = (site) => {
  const b = `/websites/sites/${site.account_id}`;
  return [
    ["visit", site.url, "_blank", "noopener noreferrer"],
    ...(site.kind === "wordpress" ? [["wordpress-admin", site.admin_url, "_blank", "noopener noreferrer"]] : []),
    ["overview", b, "", ""], ["files", `${b}/files`, "", ""], ["databases", `${b}/databases`, "", ""], ["domains", `${b}/domains`, "", ""],
    ["backups", `${b}/backups`, "", ""], ["cron", `${b}/cron`, "", ""], ["logs", `${b}/logs`, "", ""], ["account", "/account", "", ""],
  ];
};

// Where things sit on the first screen, in CSS pixels from the top of the viewport.
const layout = (page) => page.evaluate(() => {
  const box = (sel) => { const e = document.querySelector(sel); if (!e) return null; const r = e.getBoundingClientRect(); return { top: Math.round(r.top), bottom: Math.round(r.bottom) }; };
  return {
    innerHeight, header: box("header"), attention: box('[data-testid="customer-attention"]'), websites: box('[data-testid="customer-websites"]'),
    search: box('[data-testid="customer-tool-search"]'), groups: [...document.querySelectorAll('[data-testid^="customer-tool-group-"]')].slice(0, 2).map((g) => { const r = g.getBoundingClientRect(); return { id: g.getAttribute("data-testid"), top: Math.round(r.top), bottom: Math.round(r.bottom) }; }),
    account: box('[data-testid="customer-account"]'),
  };
});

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

console.log(`# u02-customer-tools: "/" as a customer and as the admin, phase "${phase}", build served at ${origin}, opened at ${base}`);
console.log("# Stand-in API answers (synthetic JSON answered in the browser). No panel server, no root broker, no dev VM.");

try {
  // -- The admin's Home: unchanged --------------------------------------------------
  for (const width of widths) {
    console.log(`\n## ${scenarios.admin.what}, ${width} px`);
    const { ctx, page } = await open("admin", width);
    await page.goto(`${base}/`);
    await settle(page);
    await page.getByTestId("get-started").waitFor();
    const file = await shot(page, `${phase}-admin-${width}`);
    const text = await mainText(page);
    writeFileSync(join(outDir, `${phase}-admin-${width}.txt`), text);
    const customerHome = await page.getByTestId("customer-home").count();
    if (phase === "before") {
      observed(`admin ${width}`, `customer Home ${customerHome ? "shown" : "absent"}; text ${text.length} characters`);
    } else {
      check(`admin ${width}: the admin's Home, not the customer's`, customerHome === 0 && (await page.getByTestId("server-overview").count()) === 1 && (await page.getByTestId("home-new-website").count()) === 1);
      const beforeText = join(outDir, `before-admin-${width}.txt`);
      const beforeShot = join(outDir, `before-admin-${width}.png`);
      if (existsSync(beforeText) && existsSync(beforeShot)) {
        check(`admin ${width}: Home's text is the same as on the base build`, readFileSync(beforeText, "utf8") === text);
        const diff = await differingPixels(page, beforeShot, file);
        check(`admin ${width}: Home's screenshot is the same as on the base build, pixel for pixel`, diff.sameSize && diff.differing === 0, JSON.stringify(diff));
      } else {
        check(`admin ${width}: the before run's files exist`, false, "run the before phase first");
      }
      check(`admin ${width}: no horizontal overflow`, await noOverflow(page));
    }
    await ctx.close();
  }

  if (phase === "before") {
    for (const width of widths) {
      const { ctx, page } = await open("three", width);
      await page.goto(`${base}/`);
      await settle(page);
      await shot(page, `before-customer-three-${width}`);
      observed(`customer with three websites ${width}`, (await mainText(page)).replace(/\s+/g, " ").slice(0, 300));
      await ctx.close();
    }
  } else {
    // -- One WordPress website -------------------------------------------------------
    for (const width of widths) {
      console.log(`\n## ${scenarios["one-wp"].what}, ${width} px`);
      const { ctx, page, requests } = await open("one-wp", width);
      await page.goto(`${base}/`);
      await settle(page);
      await page.getByTestId("customer-tools").waitFor();
      await shot(page, `after-one-wp-${width}`);
      await shot(page, `after-one-wp-${width}-first-screen`, false);
      const got = await tiles(page);
      console.log(`        tiles: ${got.map(([t, h]) => `${t} -> ${h}`).join(", ")}`);
      check(`one-wp ${width}: every tile in group order, each with its href, external ones in a new tab with noopener noreferrer`, JSON.stringify(got) === JSON.stringify(expected(studio)), JSON.stringify(got));
      check(`one-wp ${width}: WordPress admin present`, got.some(([t]) => t === "wordpress-admin"));
      check(`one-wp ${width}: the groups in order`, (await groupsShown(page)).join(",") === "website,files,databases,domains,backups,advanced,account", (await groupsShown(page)).join(","));
      check(`one-wp ${width}: one card, no "Working on" mark, no toggle`, (await page.getByTestId("customer-website").count()) === 1 && (await page.getByTestId("customer-working-on").count()) === 0 && (await page.locator("[aria-pressed]").count()) === 0);
      const card = page.getByTestId("customer-website");
      const cardText = (await card.innerText()).replace(/\s+/g, " ");
      check(`one-wp ${width}: the card shows the domain, state, kind, PHP version and HTTPS`, ["studio.example.com", "Running", "WordPress", "PHP 8.3", "HTTPS until"].every((w) => cardText.includes(w)), cardText);
      check(`one-wp ${width}: the card's quick buttons are Visit and WordPress admin`, (await card.getByTestId("customer-website-visit").count()) === 1 && (await card.getByTestId("customer-website-admin").count()) === 1 && (await card.getByTestId("customer-website-files").count()) === 0);
      const internal = got.filter(([, , target]) => target !== "_blank").map(([, h]) => h);
      check(`one-wp ${width}: every internal tile leads to a page a customer may open`, internal.length === 8 && internal.every(customerPath), internal.filter((h) => !customerPath(h)).join(","));
      const account = (await page.getByTestId("customer-account").innerText()).replace(/\s+/g, " ");
      check(`one-wp ${width}: the account column shows the login, the Customer chip, disk space and traffic`, /Signed in as bakery Customer/.test(account) && /Disk space [A-Za-z ]{0,30}1\.2\sGiB of 5\sGiB \(24%\)/.test(account) && /Traffic 3\.4\sGiB in December 2026 so far/.test(account), account);
      check(`one-wp ${width}: the account column names the host`, /Your host Need another website, more disk space or a backup restored\? Contact your host\./.test(account));
      check(`one-wp ${width}: Home made no request the customer table refuses`, requests.every((r) => r.access !== "adminOnly"), requests.filter((r) => r.access === "adminOnly").map((r) => r.path).join(","));
      check(`one-wp ${width}: no horizontal overflow`, await noOverflow(page));
      const l = await layout(page);
      if (width === 1440) {
        check(`one-wp 1440: the card, the search box and the first two tool groups are on the first screen`, l.websites.bottom <= l.innerHeight && l.search.bottom <= l.innerHeight && l.groups.every((g) => g.bottom <= l.innerHeight), JSON.stringify(l));
      } else {
        check(`one-wp 390: the search box and the first group are on the first screen`, l.search.bottom <= l.innerHeight && l.groups[0].bottom <= l.innerHeight, JSON.stringify(l));
      }

      // Search: "ftp", "ssl", "zzz", Clear search and Escape.
      const search = page.getByTestId("customer-tool-search");
      await search.fill("ftp");
      check(`one-wp ${width}: "ftp" shows only File manager`, JSON.stringify((await tiles(page)).map(([t]) => t)) === '["files"]' && (await groupsShown(page)).join(",") === "files", JSON.stringify(await tiles(page)));
      await shot(page, `after-search-ftp-${width}`, false);
      await search.fill("ssl");
      check(`one-wp ${width}: "ssl" shows only Domains and SSL`, JSON.stringify((await tiles(page)).map(([t]) => t)) === '["domains"]' && (await groupsShown(page)).join(",") === "domains");
      await search.fill("zzz");
      const empty = page.getByTestId("customer-tools-empty");
      check(`one-wp ${width}: "zzz" shows the empty state with Clear search`, (await empty.count()) === 1 && (await empty.innerText()).includes("No tool matches “zzz”") && (await page.getByRole("button", { name: "Clear search", exact: true }).count()) === 1 && (await tiles(page)).length === 0);
      await shot(page, `after-search-zzz-${width}`, false);
      check(`one-wp ${width}: the result is said to screen readers`, (await page.locator('[data-testid="customer-tools"] [role="status"]').innerText()).includes("No tool matches “zzz”"));
      await page.getByRole("button", { name: "Clear search", exact: true }).click();
      check(`one-wp ${width}: Clear search empties the field, brings every tile back and leaves the cursor in the field`, (await search.inputValue()) === "" && (await tiles(page)).length === 10 && await search.evaluate((e) => e === document.activeElement));
      await search.fill("backup");
      await search.press("Escape");
      check(`one-wp ${width}: Escape clears the field`, (await search.inputValue()) === "" && (await tiles(page)).length === 10);
      check(`one-wp ${width}: no horizontal overflow after searching`, await noOverflow(page));

      if (width === 1440) {
        // Follow every internal tile: the page it opens asks the server for nothing the customer table refuses.
        for (const href of internal) {
          const before = requests.length;
          await page.goto(`${base}${href}`);
          await page.waitForLoadState("networkidle");
          await page.waitForTimeout(300);
          const made = requests.slice(before);
          const refused = made.filter((r) => r.access === "adminOnly");
          const notice = await page.getByTestId("admin-page-notice").count();
          check(`one-wp 1440: ${href} opens for the customer and reads only routes it may use`, refused.length === 0 && notice === 0, refused.map((r) => r.path).join(",") || `requests: ${[...new Set(made.map((r) => r.name ?? r.path))].join(", ")}`);
        }
      }
      await ctx.close();
    }

    // -- One PHP website ---------------------------------------------------------------
    for (const width of widths) {
      console.log(`\n## ${scenarios["one-php"].what}, ${width} px`);
      const { ctx, page } = await open("one-php", width);
      await page.goto(`${base}/`);
      await settle(page);
      await page.getByTestId("customer-tools").waitFor();
      await shot(page, `after-one-php-${width}`);
      const got = await tiles(page);
      check(`one-php ${width}: WordPress admin absent, every other tile there with its href`, JSON.stringify(got) === JSON.stringify(expected(workshop)) && !got.some(([t]) => t === "wordpress-admin"), JSON.stringify(got));
      const card = page.getByTestId("customer-website");
      const cardText = (await card.innerText()).replace(/\s+/g, " ");
      check(`one-php ${width}: the card says PHP 8.2 (kind and version in one), with Visit and Files`, cardText.includes("PHP 8.2") && !cardText.includes("PHP PHP") && !cardText.includes("WordPress") && (await card.getByTestId("customer-website-files").getAttribute("href")) === `/websites/sites/${workshop.account_id}/files` && (await card.getByTestId("customer-website-admin").count()) === 0, cardText);
      check(`one-php ${width}: no horizontal overflow`, await noOverflow(page));
      await ctx.close();
    }

    // -- Three websites: pick a card, reload ---------------------------------------------
    for (const width of widths) {
      console.log(`\n## ${scenarios.three.what}, ${width} px`);
      const { ctx, page } = await open("three", width);
      await page.goto(`${base}/`);
      await settle(page);
      await page.getByTestId("customer-tools").waitFor();
      await shot(page, `after-three-${width}`);
      await shot(page, `after-three-${width}-first-screen`, false);
      const cards = page.getByTestId("customer-website");
      const order = await cards.evaluateAll((els) => els.map((e) => e.getAttribute("data-account-id")));
      check(`three ${width}: three cards`, order.length === 3, order.join(","));
      const marks = async () => page.evaluate(() => ({
        working: [...document.querySelectorAll('[data-testid="customer-website"][data-working="true"]')].map((e) => e.getAttribute("data-account-id")),
        pressed: [...document.querySelectorAll('[data-testid="customer-website-pick"][aria-pressed="true"]')].map((e) => e.closest('[data-testid="customer-website"]').getAttribute("data-account-id")),
        badges: document.querySelectorAll('[data-testid="customer-working-on"]').length,
        tools: document.querySelector('[data-testid="customer-tools"]')?.getAttribute("data-account-id"),
        toolsFor: document.querySelector('[data-testid="customer-tools-for"]')?.textContent ?? "",
      }));
      const first = await marks();
      check(`three ${width}: the first card is marked "Working on" and pressed, and the tools are for it`, first.working.join() === order[0] && first.pressed.join() === order[0] && first.badges === 1 && first.tools === order[0], JSON.stringify(first));
      const firstTiles = await tiles(page);
      // Pick the second card by its body: a mouse click where its state line
      // is, not on its name. The card's toggle covers the card, so the click
      // lands on the toggle, as a person's does.
      const second = cards.nth(1);
      await second.scrollIntoViewIfNeeded();
      const spot = await second.locator('[data-slot="status-light"]').first().boundingBox();
      await page.mouse.click(spot.x + spot.width / 2, spot.y + spot.height / 2);
      const after = await marks();
      const secondId = order[1];
      const secondDomain = [bakery, shop, garden].find((s) => s.account_id === secondId).domain;
      check(`three ${width}: picking the second card moves the mark and aria-pressed to it`, after.working.join() === secondId && after.pressed.join() === secondId && after.badges === 1, JSON.stringify(after));
      const secondTiles = await tiles(page);
      const internalIds = (list) => list.filter(([, , t]) => t !== "_blank").map(([, h]) => h).filter((h) => h.startsWith("/websites/sites/"));
      check(`three ${width}: the tiles now open the second website`, after.tools === secondId && after.toolsFor.includes(secondDomain) && internalIds(secondTiles).length === 7 && internalIds(secondTiles).every((h) => h.includes(secondId))
        && JSON.stringify(firstTiles) !== JSON.stringify(secondTiles), JSON.stringify(secondTiles.map(([t, h]) => `${t} ${h}`)));
      console.log(`        before: ${firstTiles.map(([t, h]) => `${t} -> ${h}`).join(", ")}`);
      console.log(`        after:  ${secondTiles.map(([t, h]) => `${t} -> ${h}`).join(", ")}`);
      const stored = await page.evaluate(() => localStorage.getItem("sifruno-home-website:bakery"));
      check(`three ${width}: the pick is kept in this browser for the login`, stored === secondId, String(stored));
      await shot(page, `after-three-picked-${width}`);
      await page.reload();
      await settle(page);
      await page.getByTestId("customer-tools").waitFor();
      const reloaded = await marks();
      check(`three ${width}: after a reload the second card is still the one "Working on"`, reloaded.working.join() === secondId && reloaded.pressed.join() === secondId && reloaded.tools === secondId, JSON.stringify(reloaded));
      // Keyboard: the card's toggle is a button; Enter picks it.
      await page.getByTestId("customer-website-pick").nth(2).focus();
      await page.keyboard.press("Enter");
      const keyed = await marks();
      check(`three ${width}: Enter on the third card's name picks it`, keyed.working.join() === order[2] && keyed.tools === order[2], JSON.stringify(keyed));
      // Visit and WordPress admin on a card are links of their own, above the card's toggle.
      const visitTarget = await cards.nth(0).getByTestId("customer-website-visit").evaluate((a) => { const r = a.getBoundingClientRect(); const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2); return hit === a || a.contains(hit); });
      check(`three ${width}: a card's Visit button is clickable above the card's toggle`, visitTarget);
      // Each card's quick buttons share one row (their tops line up).
      const buttonRows = await cards.evaluateAll((els) => els.map((card) => new Set([...card.querySelectorAll("[data-testid^='customer-website-']:not([data-testid='customer-website-pick'])")].map((b) => Math.round(b.getBoundingClientRect().top))).size));
      check(`three ${width}: each card's quick buttons sit on one row`, buttonRows.every((n) => n === 1), JSON.stringify(buttonRows));
      check(`three ${width}: the attention list stays above the cards`, (await page.getByTestId("customer-attention").count()) === 1);
      check(`three ${width}: no horizontal overflow`, await noOverflow(page));
      const l = await layout(page);
      if (width === 1440) {
        check(`three 1440: the attention list, the cards, the search box and the first two tool groups are on the first screen (no scrolling)`,
          l.attention.bottom <= l.innerHeight && l.websites.bottom <= l.innerHeight && l.search.bottom <= l.innerHeight && l.groups.length === 2 && l.groups.every((g) => g.bottom <= l.innerHeight), JSON.stringify(l));
      } else {
        const room = l.innerHeight - l.header.bottom;
        const span = l.groups[0].bottom - l.websites.top;
        check(`three 390: from the cards to the end of the first tool group fits in one screen below the header (after the attention items)`, span <= room, `span ${span} px, room ${room} px`);
        await page.evaluate(() => window.scrollTo(0, document.querySelector('[data-testid="customer-websites"]').getBoundingClientRect().top + scrollY - document.querySelector("header").getBoundingClientRect().height));
        await shot(page, "after-three-390-after-attention", false);
      }
      await ctx.close();
    }

    // -- Three websites on a touch phone (coarse pointer: 44 px buttons) ----------------------
    {
      console.log(`\n## ${scenarios.three.what}, 390 px on a touch screen`);
      const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true });
      const { page } = await open("three", 390, ctx);
      await page.goto(`${base}/`);
      await settle(page);
      await page.getByTestId("customer-tools").waitFor();
      const coarse = await page.evaluate(() => matchMedia("(pointer: coarse)").matches);
      const l = await layout(page);
      const room = l.innerHeight - l.header.bottom;
      const span = l.groups[0].bottom - l.websites.top;
      observed("touch phone", `pointer coarse ${coarse}; ${JSON.stringify(l)}`);
      check(`three 390 touch: from the cards to the end of the first tool group fits in one screen below the header (after the attention items)`, coarse && span <= room, `span ${span} px, room ${room} px`);
      await shot(page, "after-three-390-touch-first-screen", false);
      await page.evaluate(() => window.scrollTo(0, document.querySelector('[data-testid="customer-websites"]').getBoundingClientRect().top + scrollY - document.querySelector("header").getBoundingClientRect().height));
      await shot(page, "after-three-390-touch-after-attention", false);
      check("three 390 touch: no horizontal overflow", await noOverflow(page));
      await ctx.close();
    }

    // -- Five websites ---------------------------------------------------------------------
    for (const width of widths) {
      console.log(`\n## ${scenarios.five.what}, ${width} px`);
      const { ctx, page } = await open("five", width);
      await page.goto(`${base}/`);
      await settle(page);
      await page.getByTestId("customer-tools").waitFor();
      await shot(page, `after-five-${width}`);
      const all = page.getByTestId("customer-all-websites");
      check(`five ${width}: three cards and "All websites (5)" to the websites list`, (await page.getByTestId("customer-website").count()) === 3 && (await all.innerText()).trim() === "All websites (5)" && (await all.getAttribute("href")) === "/websites");
      const account = (await page.getByTestId("customer-account").innerText()).replace(/\s+/g, " ");
      check(`five ${width}: the account column lists each website with its state, disk space and traffic`, [bakery, shop, garden, cafe, atelier].every((s) => account.includes(s.domain)) && (account.match(/Disk space/g) ?? []).length === 5 && (account.match(/Traffic/g) ?? []).length === 5, account.slice(0, 200));
      check(`five ${width}: no horizontal overflow`, await noOverflow(page));
      await ctx.close();
    }

    // -- Dark theme, one screenshot each width (not a promise; for review) ------------------
    for (const width of widths) {
      const ctx = await browser.newContext({ viewport: { width, height: heightOf(width) }, deviceScaleFactor: 2, colorScheme: "dark" });
      const { page } = await open("three", width, ctx);
      await page.addInitScript(() => { try { localStorage.setItem("sifruno-theme", "dark"); } catch { /* storage refused */ } });
      await page.goto(`${base}/`);
      await settle(page);
      await page.getByTestId("customer-tools").waitFor();
      await shot(page, `after-three-dark-${width}`);
      await ctx.close();
    }
  }
} catch (error) {
  fail += 1;
  console.log(`FAIL  the run stopped: ${error instanceof Error ? error.stack : error}`);
} finally {
  await browser.close();
}

for (const e of errors) console.log(`ERROR ${e}`);
if (phase === "after") check("no page errors and no unexpected console errors", errors.length === 0, errors.length ? `${errors.length}` : "");
console.log(`\n# ${pass} PASS, ${fail} FAIL`);
process.exit(fail ? 1 : 0);
