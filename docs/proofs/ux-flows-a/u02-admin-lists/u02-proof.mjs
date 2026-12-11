// Unit u02-admin-lists: browser proof of the admin's Websites list (search,
// filters, the Customer column), the Customers list, the "Turn off sign-in"
// dialog, the Hosting accounts suspend dialog, and a customer's own list.
// Taken over from the earlier worker's draft script, reviewed, updated for
// the final wording and rerun on the final state.
//
// Every /api answer here is a stand-in written in this file: no Sifruno
// server, broker or dev VM is used. All names are synthetic (example.com,
// "a".repeat(32)); the CSRF value is 43 letters "c" and opens nothing.
//
// Run from anywhere: node u02-proof.mjs   (the panel must be built first:
// npm run panel:build in the worktree). It starts `vite preview` on the
// unit's port, drives it with Playwright, and stops the server by its PID.
import { spawn } from "node:child_process";
import { createRequire } from "node:module";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { setTimeout as sleep } from "node:timers/promises";

// Playwright is installed globally (NODE_PATH); a bare ESM import does not
// read NODE_PATH, so it is loaded with require. Nothing is installed.
const { chromium } = createRequire(import.meta.url)("playwright");

const here = dirname(fileURLToPath(import.meta.url));
const worktree = process.env.WORKTREE ?? "/home/user/sifruno-ux/.forge/worktrees/ux-flows-a/u02-admin-lists";
const port = Number(process.env.PORT ?? 4101);
const base = `http://127.0.0.1:${port}`;

let passed = 0, failed = 0;
const check = (name, ok, detail = "") => {
  if (ok) passed += 1; else failed += 1;
  console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? `  [${detail}]` : ""}`);
};
const section = (title) => console.log(`\n== ${title}`);

// ---- Stand-in data -----------------------------------------------------------

const id = (letter) => letter.repeat(32);
const gb = 1024 ** 3, mb = 1024 ** 2;
const site = (letter, domain, o = {}) => {
  const kind = o.kind ?? "wordpress";
  return {
    account_id: id(letter), username: `site_${letter}`, domain, kind, state: o.state ?? "active",
    https: { on: true, not_after: "2027-06-01T00:00:00Z" }, always_https: true, php_version: "8.3",
    wordpress_version: kind === "wordpress" ? "6.8.1" : "", url: `https://${domain}/`, admin_url: kind === "wordpress" ? `https://${domain}/wp-admin/` : "",
    created_at: "2026-11-01T10:00:00Z", revision: 3, site_folder_changed: false,
    limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
    ...(o.disk === null ? {} : { usage: { disk_used_bytes: o.disk ?? 512 * mb, disk_limit_bytes: 10 * gb, traffic_month: "2026-12", traffic_bytes: 123456789, traffic_complete: true } }),
    aliases: (o.aliases ?? []).map((name) => ({ name, https: "on" })), redirect_count: o.redirects ?? 0,
  };
};
// 12 websites: shop is on two logins, garden and legacy have no customer,
// bakery is suspended, legacy needs review, docs reports no disk use.
const allSites = [
  site("a", "blog.example.com", { disk: 1.5 * gb }),
  site("b", "shop.example.com", { disk: 3 * gb, aliases: ["www.shop.example.com"], redirects: 1 }),
  site("c", "docs.example.com", { kind: "php", disk: null }),
  site("d", "bakery.example.net", { state: "suspended", disk: 800 * mb }),
  site("e", "studio.example.org", { disk: 2 * gb }),
  site("f", "garden.example.net", { kind: "php", disk: 64 * mb }),
  site("0", "legacy.example.org", { state: "recovery_required", disk: 5 * gb }),
  site("1", "news.example.com", { disk: 700 * mb }),
  site("2", "wiki.example.org", { kind: "php", disk: 300 * mb }),
  site("3", "forum.example.net", { disk: 4 * gb }),
  site("4", "cafe.example.com", { disk: 256 * mb }),
  site("5", "photos.example.org", { kind: "php", disk: 6 * gb }),
];
const login = (username, websites, o = {}) => ({
  username, websites: websites.map(id), disabled: o.disabled ?? false, setup: o.setup ?? "done",
  setup_expires_at: (o.setup ?? "done") === "done" ? null : (o.expires ?? "2026-12-09T10:00:00Z"), created_at: "2026-11-20T10:00:00Z",
});
// 4 customer logins: set up, link waiting, sign-in turned off, link expired.
const freshLogins = () => [
  login("alice", ["a", "b", "4"]),
  login("bob", ["b", "c", "5"], { setup: "pending", expires: "2099-01-01T10:00:00Z" }),
  login("carol", ["d", "e"], { disabled: true }),
  login("dave", ["1", "2", "3"], { setup: "expired", expires: "2026-11-21T10:00:00Z" }),
];
const account = (letter, username, state) => ({
  id: id(letter), username, domain: `${username}.example.test`, home: `/home/${username}`, public_html: `/home/${username}/public_html`, state,
  uid: 2001 + letter.charCodeAt(0) % 50, gid: 2001 + letter.charCodeAt(0) % 50, revision: 3, created_at: "2026-10-01T10:00:00Z", updated_at: "2026-10-02T11:00:00Z",
});
const accounts = [account("a", "atlas", "active"), account("b", "studio", "active"), account("c", "archive", "suspended")];

const csrf = "c".repeat(43);
// The routes a customer's session may use: every row of the panel's own
// table that is not adminOnly.
const routeTable = JSON.parse(readFileSync(join(worktree, "web/src/lib/customer-routes.json"), "utf8"));
const customerRoutes = Object.entries(routeTable).filter(([, who]) => who !== "adminOnly").map(([route]) => route);
const customersRoute = "GET /api/v1/session/customers";
const sessions = {
  admin: () => ({ authenticated: true, csrf_token: csrf, expires_at: new Date(Date.now() + 3600e3).toISOString(), username: "admin", role: "admin" }),
  customer: () => ({ authenticated: true, csrf_token: csrf, expires_at: new Date(Date.now() + 3600e3).toISOString(), username: "alice", role: "customer", routes: customerRoutes }),
  "view-as": () => ({ authenticated: true, csrf_token: csrf, expires_at: new Date(Date.now() + 3600e3).toISOString(), username: "admin", role: "admin", view_as: "alice", routes: customerRoutes }),
};
const measurement = (extra = {}) => ({ available: false, reason: "synthetic fixture", ...extra });
const now = () => new Date().toISOString();
const serverReport = () => ({
  sampled_at: now(), os: "linux", arch: "amd64",
  collector: { name: "fixture", version: "1", interval_seconds: 5, history_limit: 60, status: "unavailable", reasons: ["synthetic fixture"] },
  cpu: measurement({ usage_percent: 1, logical_cores: 2, physical_cores: 1, model: "fixture" }),
  memory: measurement({ total_bytes: 1024, used_bytes: 512, available_bytes: 512, used_percent: 50 }),
  storage: measurement({ total_bytes: 1024, used_bytes: 128, free_bytes: 896, used_percent: 12.5, disks: [] }),
  uptime: measurement({ seconds: 60 }), network: measurement({ bytes_received: 1, bytes_sent: 1, rx_bytes_per_second: 0, tx_bytes_per_second: 0 }), history: [],
});

// One browser page with its own stand-in server state.
function scenario({ role = "admin", customers = "ok", sites, logins } = {}) {
  const state = { role, customers, logins: logins ?? freshLogins(), calls: [], unhandled: [], posts: [] };
  const mine = () => role === "admin" ? (sites ?? allSites) : (sites ?? allSites.filter((s) => freshLogins()[0].websites.includes(s.account_id)));
  const json = (route, status, value) => route.fulfill({ status, contentType: "application/json; charset=utf-8", body: JSON.stringify(value) });
  state.handle = (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname, method = request.method();
    state.calls.push(`${method} ${path}`);
    if (method === "GET") {
      if (path === "/api/v1/session") return json(route, 200, sessions[role]());
      if (path === "/api/v1/session/setup") return json(route, 200, { admin_required: false });
      if (path === "/api/v1/platform") return json(route, 200, { os: "linux", arch: "amd64", os_name: "Fixture Linux", mode: "control-plane", control_plane_supported: true, hosting_runtime: "unverified", compatibility_verified: false, profiles: [] });
      if (path === "/api/v1/server") return json(route, 200, serverReport());
      if (path === "/api/v1/services") return json(route, 200, { sampled_at: now(), available: true, reason: "", manager: "systemd", truncated: false, items: [] });
      if (path === "/api/v1/websites/sites") return json(route, 200, { sites: mine() });
      if (path === "/api/v1/session/customers") {
        // The real server refuses a customer and a view-as session (403 admin_only).
        if (role !== "admin") return json(route, 403, { title: "Forbidden", status: 403, error: "admin_only", detail: "Only an admin can do this. Your login manages your own websites." });
        if (state.customers === "fail") return json(route, 503, { title: "Service Unavailable", status: 503, detail: "The server could not read the customer logins right now." });
        return json(route, 200, { items: state.logins, capacity: 500 });
      }
      if (path === "/api/v1/accounts/capability") return json(route, 200, { available: true, reason: "", backend: "linux-local", restrictions: [] });
      // The host's name and contact (added by ux-customer-help): none set.
      if (path === "/api/v1/host-contact") return json(route, 200, { name: "", email: "", phone: "", url: "", revision: 1 });
      if (path === "/api/v1/accounts") return json(route, 200, { items: accounts });
      const one = /^\/api\/v1\/websites\/sites\/([a-f0-9]{32})$/.exec(path);
      if (one) {
        const found = mine().find((s) => s.account_id === one[1]);
        if (found) { const { usage: _usage, ...detail } = found; return json(route, 200, { ...detail, php_versions: ["8.2", "8.3"], php_installable: [] }); }
      }
    }
    if (method === "POST") {
      const change = /^\/api\/v1\/session\/customers\/([a-z][a-z0-9._-]+)\/state$/.exec(path);
      if (change && role === "admin") {
        const body = request.postDataJSON();
        state.posts.push({ path, body, csrf: request.headers()["x-csrf-token"] });
        const item = state.logins.find((l) => l.username === change[1]);
        if (item && typeof body?.disabled === "boolean") { item.disabled = body.disabled; return json(route, 200, item); }
      }
    }
    state.unhandled.push(`${method} ${path}`);
    return json(route, 404, { title: "Not Found", status: 404, detail: "This stand-in has no answer for the request." });
  };
  return state;
}

// ---- Helpers -----------------------------------------------------------------

const widths = [{ name: "1440", width: 1440, height: 900 }, { name: "390", width: 390, height: 844 }];
const shot = (page, name) => page.screenshot({ path: join(here, `${name}.png`), fullPage: true });
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);
const overflowDetail = (page) => page.evaluate(() => `scrollWidth ${document.documentElement.scrollWidth}, innerWidth ${window.innerWidth}`);
const rowDomains = (page) => page.getByTestId("website-row").evaluateAll((rows) => rows.map((row) => row.getAttribute("data-domain")));
const search = (page) => Object.fromEntries(new URL(page.url()).searchParams);
const text = async (locator) => (await locator.innerText()).replace(/\s+/g, " ").trim();
const settled = (page, what, timeout = 5000) => page.waitForFunction(what, undefined, { timeout }).then(() => true, () => false);
const countIs = (page, value) => page.waitForFunction((v) => document.querySelector('[data-testid="websites-count"]')?.textContent?.trim() === v, value, { timeout: 5000 }).then(() => true, () => false);
const addressHas = (page, key, value) => page.waitForFunction(([k, v]) => new URL(location.href).searchParams.get(k) === v, [key, value], { timeout: 5000 }).then(() => true, () => false);

// What the two lists look like right now: is anything wider than the window,
// does the websites table scroll sideways inside its panel, is a name of up to
// 16 letters split over two lines, does the sign-in state sit on top of a name.
const lineCount = `(el) => { const range = document.createRange(); range.selectNodeContents(el); return new Set([...range.getClientRects()].filter((r) => r.width > 0).map((r) => Math.round(r.top))).size; }`;
const websitesLayout = (page) => page.evaluate(`(() => {
  const lines = ${lineCount};
  const table = document.querySelector('[data-testid="websites-table"]');
  const region = table.parentElement;
  const split = [];
  for (const link of document.querySelectorAll('[data-testid="website-customer-link"] bdi')) if (link.textContent.length <= 16 && lines(link) > 1) split.push(link.textContent);
  for (const cell of document.querySelectorAll('[data-testid="website-customer"][data-customers="No customer"] > span')) if (lines(cell) > 1) split.push(cell.textContent);
  for (const name of document.querySelectorAll('[data-testid="website-name-link"]')) if (name.textContent.length <= 24 && lines(name) > 1) split.push(name.textContent);
  return { page: document.documentElement.scrollWidth <= window.innerWidth + 1, inner: region.scrollWidth <= region.clientWidth + 1, split: [...new Set(split)], mode: getComputedStyle(table).display === "table" ? "table" : "cards" };
})()`);
const customersLayout = (page) => page.evaluate(`(() => {
  const lines = ${lineCount};
  const hit = (a, b) => !(a.right <= b.left + 0.5 || b.right <= a.left + 0.5 || a.bottom <= b.top + 0.5 || b.bottom <= a.top + 0.5);
  const split = [], covered = [], outside = [];
  for (const row of document.querySelectorAll('[data-testid="login-row"]')) {
    const name = row.querySelector('[data-testid="login-name"]'), badge = row.querySelector('[data-testid="login-state"]');
    if (name.textContent.length <= 16 && lines(name) > 1) split.push(name.textContent);
    if (hit(name.getBoundingClientRect(), badge.getBoundingClientRect())) covered.push(name.textContent);
    for (const cell of row.querySelectorAll("th, td")) { const box = cell.getBoundingClientRect(); if (box.left < -1 || box.right > window.innerWidth + 1) outside.push(name.textContent); }
  }
  return { page: document.documentElement.scrollWidth <= window.innerWidth + 1, split, covered, outside: [...new Set(outside)], mode: getComputedStyle(document.querySelector('[data-testid="logins-list"]')).display === "table" ? "table" : "cards" };
})()`);

async function open(browser, size, state, path) {
  const context = await browser.newContext({ viewport: { width: size.width, height: size.height }, deviceScaleFactor: 2 });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (error) => errors.push(String(error)));
  await page.route("**/api/**", state.handle);
  await page.goto(`${base}${path}`);
  return { context, page, errors };
}

// ---- The admin's Websites list -------------------------------------------------

async function adminWebsites(browser, size) {
  section(`Admin · Websites list · ${size.name} px`);
  const tag = `admin websites ${size.name}`;
  const state = scenario();
  const { context, page, errors } = await open(browser, size, state, "/websites");
  await page.getByTestId("website-row").first().waitFor();
  await page.getByTestId("website-customer-link").first().waitFor();

  check(`${tag}: all 12 websites are listed and the count says so`, (await rowDomains(page)).length === 12 && await countIs(page, "12 websites"));
  check(`${tag}: the customers were read once, from the admin's route`, state.calls.filter((c) => c === customersRoute).length === 1, state.calls.filter((c) => c.includes("customers")).join(", "));
  check(`${tag}: every row has a Customer cell`, await page.getByTestId("website-customer").count() === 12);
  if (size.width >= 1200) check(`${tag}: the table has a Customer column heading`, await page.getByRole("columnheader", { name: "Customer", exact: true }).count() === 1);
  const cell = (domain) => page.locator(`[data-testid="website-row"][data-domain="${domain}"] [data-testid="website-customer"]`);
  check(`${tag}: a website on two logins names both`, await cell("shop.example.com").getAttribute("data-customers") === "alice and bob" && await cell("shop.example.com").getByTestId("website-customer-link").count() === 2, await cell("shop.example.com").getAttribute("data-customers"));
  check(`${tag}: each name links to that customer on Customers`, (await cell("blog.example.com").getByTestId("website-customer-link").getAttribute("href")) === "/customers?q=alice", await cell("blog.example.com").getByTestId("website-customer-link").getAttribute("href"));
  check(`${tag}: the two websites without a customer say "No customer" plainly`, await text(cell("garden.example.net")) === "No customer" && await text(cell("legacy.example.org")) === "No customer" && await cell("garden.example.net").getByRole("link").count() === 0);
  if (size.width < 600) {
    // Stacked rows: the customer sits directly under the website's name.
    const order = await page.locator('[data-testid="website-row"][data-domain="shop.example.com"]').evaluate((row) => {
      const name = row.querySelector('[data-testid="website-name-link"]').getBoundingClientRect();
      const customer = row.querySelector('[data-testid="website-customer"]').getBoundingClientRect();
      const status = row.querySelector('[data-testid="website-status"]').getBoundingClientRect();
      return { under: customer.top >= name.bottom - 1, beforeStatus: customer.bottom <= status.top + 1, label: getComputedStyle(row.querySelector('[data-testid="website-customer"]'), "::before").content };
    });
    check(`${tag}: on a phone the customer is under the name, before the status, with its label`, order.under && order.beforeStatus && order.label.includes("Customer"), JSON.stringify(order));
  }
  check(`${tag}: no sideways scrolling`, await noOverflow(page), await overflowDetail(page));
  const layout = await websitesLayout(page);
  check(`${tag}: no name or "No customer" is split over two lines, and the table does not scroll sideways in its panel`, layout.split.length === 0 && layout.inner && layout.mode === (size.width >= 1200 ? "table" : "cards"), JSON.stringify(layout));
  await shot(page, `admin-websites-${size.name}`);

  // Search as you type: by name and other domain, then by customer.
  const box = page.getByTestId("websites-search");
  await box.click();
  await box.pressSequentially("www.shop", { delay: 35 });
  check(`${tag}: typing narrows the list by another domain of the website`, await countIs(page, "1 of 12 websites") && (await rowDomains(page)).join() === "shop.example.com");
  check(`${tag}: the box keeps what was typed and the focus while the address follows`, await addressHas(page, "q", "www.shop") && await box.inputValue() === "www.shop" && await box.evaluate((el) => el === document.activeElement), `${page.url()} | ${await box.inputValue()}`);
  await box.fill("EXAMPLE.org");
  check(`${tag}: the search ignores case and matches the name`, await countIs(page, "4 of 12 websites") && (await rowDomains(page)).every((d) => d.endsWith(".example.org")), (await rowDomains(page)).join());
  await box.fill("dave");
  check(`${tag}: a customer's name finds that customer's websites`, await countIs(page, "3 of 12 websites") && (await rowDomains(page)).sort().join() === "forum.example.net,news.example.com,wiki.example.org", (await rowDomains(page)).join());
  await shot(page, `admin-websites-search-${size.name}`);
  await box.fill("");
  check(`${tag}: emptying the box shows everything again and takes q out of the address`, await countIs(page, "12 websites") && await settled(page, () => !new URL(location.href).searchParams.has("q")));

  // Status filter, kept in the address.
  await page.getByTestId("websites-status-filter").selectOption("suspended");
  check(`${tag}: Status "Suspended" leaves the suspended website`, await countIs(page, "1 of 12 websites") && (await rowDomains(page)).join() === "bakery.example.net", (await rowDomains(page)).join());
  check(`${tag}: the status is in the address`, await addressHas(page, "status", "suspended"), page.url());
  await page.getByTestId("websites-status-filter").selectOption("attention");
  check(`${tag}: Status "Needs attention" leaves the website that needs review`, await countIs(page, "1 of 12 websites") && (await rowDomains(page)).join() === "legacy.example.org", (await rowDomains(page)).join());
  await page.getByTestId("websites-status-filter").selectOption("all");

  // "No customer" filter, then a reload.
  await page.getByTestId("websites-customer-filter").selectOption("none");
  check(`${tag}: "No customer" leaves the two websites nobody can open`, await countIs(page, "2 of 12 websites") && (await rowDomains(page)).sort().join() === "garden.example.net,legacy.example.org", (await rowDomains(page)).join());
  check(`${tag}: the customer filter is in the address`, await addressHas(page, "customer", "none"), page.url());
  await page.getByTestId("websites-status-filter").selectOption("live");
  check(`${tag}: filters combine: live and no customer`, await countIs(page, "1 of 12 websites") && (await rowDomains(page)).join() === "garden.example.net" && await addressHas(page, "status", "live"), `${(await rowDomains(page)).join()} ${page.url()}`);
  await shot(page, `admin-websites-no-customer-${size.name}`);
  const before = page.url();
  await page.reload();
  await page.getByTestId("website-row").first().waitFor();
  check(`${tag}: a reload keeps the address`, page.url() === before && search(page).status === "live" && search(page).customer === "none", page.url());
  check(`${tag}: after the reload the same filter is on: controls, rows and count`, await countIs(page, "1 of 12 websites") && (await rowDomains(page)).join() === "garden.example.net"
    && await page.getByTestId("websites-status-filter").inputValue() === "live" && await page.getByTestId("websites-customer-filter").inputValue() === "none", (await rowDomains(page)).join());
  check(`${tag}: no sideways scrolling with filters on`, await noOverflow(page), await overflowDetail(page));

  // Nothing matches, then Clear.
  await page.getByTestId("websites-search").fill("zzz-nothing");
  await page.getByTestId("websites-no-match").waitFor();
  const none = await text(page.getByTestId("websites-no-match"));
  check(`${tag}: nothing matching says "No website matches" and what was asked`, none.includes("No website matches") && none.includes('None of the 12 websites matches the search "zzz-nothing", the status Live, "No customer".'), none);
  check(`${tag}: the count is honest when nothing matches`, await countIs(page, "0 of 12 websites") && await page.getByTestId("website-row").count() === 0);
  check(`${tag}: no sideways scrolling in the empty result`, await noOverflow(page), await overflowDetail(page));
  await shot(page, `admin-websites-no-match-${size.name}`);
  await page.getByTestId("websites-clear-empty").click();
  check(`${tag}: Clear brings all 12 back`, await countIs(page, "12 websites") && (await rowDomains(page)).length === 12 && await page.getByTestId("websites-search").inputValue() === "");
  check(`${tag}: Clear empties the address`, await settled(page, () => new URL(location.href).search === ""), page.url());
  await page.getByTestId("websites-search").fill("blog");
  await page.getByTestId("websites-clear").waitFor();
  await page.getByTestId("websites-clear").click();
  check(`${tag}: the Clear beside the filters does the same`, await countIs(page, "12 websites") && await page.getByTestId("websites-clear").count() === 0);

  // A shared link opens with its filter, and a customer link leads to Customers.
  await page.goto(`${base}/websites?q=example.com&status=live`);
  await page.getByTestId("website-row").first().waitFor();
  check(`${tag}: a shared link opens with its search and filter`, await countIs(page, "5 of 12 websites") && await page.getByTestId("websites-search").inputValue() === "example.com", `${await text(page.getByTestId("websites-count"))} ${(await rowDomains(page)).join()}`);
  await page.locator('[data-testid="website-row"][data-domain="shop.example.com"] [data-testid="website-customer-link"]').first().click();
  await page.getByTestId("login-row").first().waitFor();
  check(`${tag}: a customer's name opens Customers searched for that customer`, new URL(page.url()).pathname === "/customers" && search(page).q === "alice" && await page.getByTestId("logins-search").inputValue() === "alice"
    && (await page.getByTestId("login-row").evaluateAll((rows) => rows.map((r) => r.getAttribute("data-username")))).join() === "alice", page.url());
  check(`${tag}: no unexpected request and no page error`, state.unhandled.length === 0 && errors.length === 0, [...state.unhandled, ...errors].join(" | "));
  await context.close();
}

// The customers could not be read: the list still works.
async function adminCustomersUnread(browser, size) {
  section(`Admin · Websites list when the customers cannot be read · ${size.name} px`);
  const tag = `admin websites, customers unread ${size.name}`;
  const state = scenario({ customers: "fail" });
  const { context, page, errors } = await open(browser, size, state, "/websites?customer=none");
  await page.getByTestId("website-row").first().waitFor();
  await page.getByTestId("website-customers-problem").waitFor();
  const problem = await text(page.getByTestId("website-customers-problem"));
  check(`${tag}: all 12 websites are still listed, counted as the whole list`, (await rowDomains(page)).length === 12 && await countIs(page, "12 websites"));
  check(`${tag}: the Customer column says it could not be read`, (await page.getByTestId("website-customer").allInnerTexts()).every((t) => t.replace(/\s+/g, " ").trim().endsWith("Could not be read")), (await page.getByTestId("website-customer").first().innerText()));
  check(`${tag}: the problem says what happened, why and what next`, problem.includes("The customers of these websites could not be read.") && problem.includes("The server could not read the customer logins right now.") && problem.includes("Next step:") && problem.includes("No customer filter is not applied"), problem);
  check(`${tag}: the Customer filter is off while it cannot be answered`, await page.getByTestId("websites-customer-filter").isDisabled());
  await page.getByTestId("websites-search").fill("bakery");
  check(`${tag}: search by name still works`, await countIs(page, "1 of 12 websites") && (await rowDomains(page)).join() === "bakery.example.net");
  check(`${tag}: no sideways scrolling`, await noOverflow(page), await overflowDetail(page));
  await shot(page, `admin-websites-customers-unread-${size.name}`);
  // Try again works once the server answers. The address still asks for
  // "No customer", so the filter is applied as soon as it can be answered.
  await page.getByTestId("websites-search").fill("");
  await countIs(page, "12 websites");
  state.customers = "ok";
  await page.getByTestId("website-customers-problem").getByRole("button", { name: "Try again" }).click();
  check(`${tag}: Try again reads the customers, the problem goes and the filter is applied`, await countIs(page, "2 of 12 websites") && (await rowDomains(page)).sort().join() === "garden.example.net,legacy.example.org"
    && await page.getByTestId("website-customers-problem").count() === 0 && !(await page.getByTestId("websites-customer-filter").isDisabled()) && await page.getByTestId("websites-customer-filter").inputValue() === "none", `${await text(page.getByTestId("websites-count"))} ${(await rowDomains(page)).join()}`);
  check(`${tag}: no page error`, errors.length === 0, errors.join(" | "));
  await context.close();
}

// ---- The Customers list --------------------------------------------------------

async function adminCustomers(browser, size) {
  section(`Admin · Customers list and its dialogs · ${size.name} px`);
  const tag = `admin customers ${size.name}`;
  const state = scenario();
  const { context, page, errors } = await open(browser, size, state, "/customers");
  await page.getByTestId("login-row").first().waitFor();
  await page.locator('[data-testid="login-row"][data-username="alice"] [data-testid="login-websites"] a').first().waitFor();
  const row = (name) => page.locator(`[data-testid="login-row"][data-username="${name}"]`);
  const part = (name, testId) => text(row(name).getByTestId(testId));

  check(`${tag}: the four logins are listed`, await page.getByTestId("login-row").count() === 4 && (await text(page.getByTestId("logins-count"))) === "4 of at most 500", await text(page.getByTestId("logins-count")));
  const aliceSites = await part("alice", "login-websites");
  check(`${tag}: a login's websites are named, not IDs, with how many`, aliceSites.includes("blog.example.com") && aliceSites.includes("cafe.example.com") && aliceSites.includes("1 more") && !/[a-f0-9]{32}/.test(aliceSites) && await part("alice", "login-websites-count") === "3 websites", aliceSites);
  check(`${tag}: the count says when a website is suspended`, await part("carol", "login-websites-count") === "2 websites · 1 suspended", await part("carol", "login-websites-count"));
  const disks = { alice: await part("alice", "login-disk"), bob: await part("bob", "login-disk"), carol: await part("carol", "login-disk") };
  // alice: 1.5 GiB + 3 GiB + 256 MiB = 4.75 GiB; bob: 3 GiB + 6 GiB, docs reports none;
  // carol: 800 MiB + 2 GiB = 2.78 GiB. The panel's formatBytes prints binary units
  // with at most one decimal, so these read "4.8 GiB", "9 GiB" and "2.8 GiB".
  check(`${tag}: disk use is the total across the login's websites`, /(^|[^\d.,])4[.,]8\sGiB/.test(disks.alice) && /(^|[^\d.,])2[.,]8\sGiB/.test(disks.carol), JSON.stringify(disks));
  check(`${tag}: a website that reported no disk use is said, not counted as zero`, /(^|[^\d.,])9\sGiB/.test(disks.bob) && disks.bob.includes("2 of 3 websites reported"), disks.bob);
  const cards = await customersLayout(page);
  check(`${tag}: no name is split and the sign-in state does not cover a name`, cards.split.length === 0 && cards.covered.length === 0 && cards.outside.length === 0, JSON.stringify(cards));
  const states = { alice: await part("alice", "login-state"), bob: await part("bob", "login-state"), carol: await part("carol", "login-state"), dave: await part("dave", "login-state") };
  check(`${tag}: sign-in reads set up, link waiting, turned off and link expired`, states.alice === "Can sign in" && states.bob === "Waiting for setup" && states.carol === "Sign-in turned off" && states.dave === "Setup link expired", JSON.stringify(states));
  if (size.width >= 1200) check(`${tag}: the columns are Customer, Websites, Disk used, Sign-in`, (await page.getByTestId("logins-list").getByRole("columnheader").allInnerTexts()).map((t) => t.trim()).slice(0, 4).join("|") === "Customer|Websites|Disk used|Sign-in");
  else check(`${tag}: on a phone the disk line names itself`, disks.alice.startsWith("Disk used:"), disks.alice);
  check(`${tag}: "and 1 more" opens the Websites list searched for the customer`, await row("alice").getByTestId("login-more-websites").getAttribute("href") === "/websites?q=alice", await row("alice").getByTestId("login-more-websites").getAttribute("href"));
  check(`${tag}: no sideways scrolling`, await noOverflow(page), await overflowDetail(page));
  await shot(page, `admin-customers-${size.name}`);

  // Search by website, kept in the address.
  await page.getByTestId("logins-search").fill("shop.example");
  const shown = () => page.getByTestId("login-row").evaluateAll((rows) => rows.map((r) => r.getAttribute("data-username")).join());
  check(`${tag}: a website's name finds every login that can open it`, await settled(page, () => document.querySelectorAll('[data-testid="login-row"]').length === 2) && await shown() === "alice,bob" && await text(page.getByTestId("logins-shown")) === "2 of 4 logins", await shown());
  check(`${tag}: the search is in the address and a reload keeps it`, await addressHas(page, "q", "shop.example") && await page.reload().then(() => page.getByTestId("login-row").first().waitFor()).then(() => settled(page, () => document.querySelectorAll('[data-testid="login-row"]').length === 2)) && await page.getByTestId("logins-search").inputValue() === "shop.example", page.url());
  await page.getByTestId("logins-search").fill("nobody-here");
  await page.getByTestId("logins-no-match").waitFor();
  check(`${tag}: nothing matching says so, with a way back`, (await text(page.getByTestId("logins-no-match"))).includes("No customer login matches") && await page.getByTestId("logins-clear-empty").count() === 1);
  await page.getByTestId("logins-clear-empty").click();
  check(`${tag}: Clear search shows the four logins again`, await settled(page, () => document.querySelectorAll('[data-testid="login-row"]').length === 4) && await settled(page, () => new URL(location.href).search === ""), page.url());

  // The menu words, then the "Turn off sign-in" dialog.
  await row("bob").getByTestId("login-actions").click();
  const bobMenu = await page.getByRole("menu").innerText();
  check(`${tag}: a login that has not finished setup is offered "New setup link"`, bobMenu.includes("New setup link") && !bobMenu.includes("Reset sign-in"), bobMenu.replace(/\n/g, " | "));
  await page.keyboard.press("Escape");
  await row("alice").getByTestId("login-actions").click();
  const menu = await page.getByRole("menu").innerText();
  check(`${tag}: the menu names the job: Reset sign-in, Turn off sign-in, Remove login`, ["Change websites", "Reset sign-in", "Turn off sign-in", "Remove login"].every((label) => menu.split("\n").map((l) => l.trim()).includes(label)), menu.replace(/\n/g, " | "));
  await page.getByTestId("turn-off").click();
  await page.getByTestId("off-form").waitFor();
  const off = await text(page.getByTestId("off-form"));
  check(`${tag}: the dialog says what turning sign-in off does`, off.includes("Turn off sign-in for alice?") && off.includes("signed out now and cannot sign in to the panel until you turn sign-in on again"), off);
  check(`${tag}: and what it does not do: the websites are not suspended`, off.includes("This does not suspend their websites") && off.includes("a live website stays live for visitors") && off.includes("cron jobs and SFTP keys keep working"), off);
  const stay = await page.getByTestId("stay-website").evaluateAll((items) => items.map((item) => item.textContent.replace(/\s+/g, " ").trim()));
  check(`${tag}: it lists the login's websites with their state`, stay.length === 3 && stay.every((line) => line.includes("Live")) && stay.some((line) => line.startsWith("shop.example.com")), stay.join(" | "));
  check(`${tag}: it points to suspending a website, with a link to each one's Settings`, off.includes("To take a website offline instead") && off.includes("Suspend website") && (await page.getByTestId("stay-website").first().getByRole("link").getAttribute("href")).endsWith("/settings"), await page.getByTestId("stay-website").first().getByRole("link").getAttribute("href"));
  check(`${tag}: the safe button keeps sign-in on, and has the focus`, await page.getByRole("button", { name: "Keep sign-in on" }).evaluate((el) => el === document.activeElement) && await text(page.getByTestId("confirm-off")) === "Turn off sign-in");
  check(`${tag}: no sideways scrolling with the dialog open`, await noOverflow(page), await overflowDetail(page));
  await shot(page, `admin-turn-off-dialog-${size.name}`);
  await page.getByTestId("confirm-off").click();
  await page.getByTestId("customers-notice").waitFor();
  const notice = await text(page.getByTestId("customers-notice"));
  check(`${tag}: confirming sends only the sign-in change, with the session's CSRF token`, state.posts.length === 1 && state.posts[0].path === "/api/v1/session/customers/alice/state" && JSON.stringify(state.posts[0].body) === '{"disabled":true}' && state.posts[0].csrf === csrf, JSON.stringify(state.posts.map((p) => ({ path: p.path, body: p.body }))));
  check(`${tag}: the notice repeats that the websites keep running`, notice.includes("alice is signed out and cannot sign in until you turn sign-in on again") && notice.includes("Their websites are not changed and keep running"), notice);
  check(`${tag}: the row now reads "Sign-in turned off"`, await settled(page, () => document.querySelector('[data-testid="login-row"][data-username="alice"] [data-testid="login-state"]')?.textContent?.trim() === "Sign-in turned off"));
  check(`${tag}: no website change was sent`, !state.calls.some((c) => c.startsWith("POST /api/v1/websites")), state.calls.filter((c) => c.startsWith("POST")).join(", "));
  await shot(page, `admin-customers-after-turn-off-${size.name}`);

  // Remove: says which websites lose their only customer login. Nothing is sent.
  await row("dave").getByTestId("login-actions").click();
  await page.getByTestId("remove-login").click();
  await page.getByTestId("remove-form").waitFor();
  const remove = await text(page.getByTestId("remove-form"));
  check(`${tag}: Remove says the websites stay and that no customer login will open them`, remove.includes("Remove the login of dave?") && remove.includes("Their websites stay on the server") && remove.includes("Nothing is deleted") && remove.includes("After this, no customer login can open any of them."), remove);
  await shot(page, `admin-remove-dialog-${size.name}`);
  await page.getByRole("button", { name: "Keep the login" }).click();
  await page.getByTestId("remove-form").waitFor({ state: "detached" });

  // Reset sign-in for a login that finished setup (carol). Nothing is sent.
  await row("carol").getByTestId("login-actions").click();
  await page.getByTestId("new-link").click();
  await page.getByTestId("link-form").waitFor();
  const reset = await text(page.getByTestId("link-form"));
  check(`${tag}: Reset sign-in says the password, authenticator app and passkeys stop working`, reset.includes("Reset sign-in for carol?") && reset.includes("password, authenticator app and passkeys stop working") && reset.includes("Reset and make link"), reset);
  await page.getByRole("button", { name: "Cancel" }).click();
  check(`${tag}: only the one sign-in change was posted`, state.posts.length === 1, String(state.posts.length));
  check(`${tag}: no unexpected request and no page error`, state.unhandled.length === 0 && errors.length === 0, [...state.unhandled, ...errors].join(" | "));
  await context.close();
}

// ---- Hosting accounts: the suspend dialog --------------------------------------

async function adminHostingAccounts(browser, size) {
  section(`Admin · Hosting accounts suspend dialog · ${size.name} px`);
  const tag = `admin hosting accounts ${size.name}`;
  const state = scenario();
  const { context, page, errors } = await open(browser, size, state, "/customers/accounts");
  await page.getByTestId("account-details").waitFor();
  check(`${tag}: the search placeholder uses the screen's own words`, await page.getByRole("searchbox", { name: "Search hosting accounts" }).getAttribute("placeholder") === "Username, domain, UID or home folder…");
  await page.getByRole("button", { name: "Suspend hosting account" }).click();
  const dialog = page.getByRole("dialog", { name: "Suspend this hosting account?" });
  await dialog.waitFor();
  const suspend = await text(page.getByTestId("account-state-effect"));
  check(`${tag}: the dialog says the website stops answering`, suspend.includes("If this hosting account has a website, the website stops: visitors see an error page at once."), suspend);
  check(`${tag}: it says the processes end and sign-ins are blocked`, suspend.includes("Its running processes end: PHP, cron jobs and open SFTP sessions.") && suspend.includes("New sign-ins to it are blocked."), suspend);
  check(`${tag}: it says what is left alone and how to undo it`, suspend.includes("Nothing is deleted.") && suspend.includes("files, databases and email are not changed") && suspend.includes("Activate brings it back"), suspend);
  check(`${tag}: the wrong sentence is gone`, !(await text(dialog)).includes("keep running"), await text(dialog));
  check(`${tag}: the reason counter has no "bytes"`, (await text(page.locator("#account-state-reason-help"))) === "0 of 500 used", await text(page.locator("#account-state-reason-help")));
  check(`${tag}: no sideways scrolling with the dialog open`, await noOverflow(page), await overflowDetail(page));
  await shot(page, `admin-hosting-account-suspend-dialog-${size.name}`);
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await page.getByRole("button", { name: /archive/ }).click();
  await page.getByRole("button", { name: "Activate hosting account" }).click();
  await page.getByRole("dialog", { name: "Activate this hosting account?" }).waitFor();
  const activate = await text(page.getByTestId("account-state-effect"));
  check(`${tag}: Activate says the website answers again`, activate.includes("If this hosting account has a website, it answers visitors again.") && activate.includes("Its password stays locked and it has no shell."), activate);
  await shot(page, `admin-hosting-account-activate-dialog-${size.name}`);
  await page.getByRole("dialog", { name: "Activate this hosting account?" }).getByRole("button", { name: "Cancel" }).click();
  check(`${tag}: nothing was changed on the stand-in`, !state.calls.some((c) => c.startsWith("POST")), state.calls.filter((c) => c.startsWith("POST")).join(", "));
  check(`${tag}: no page error`, errors.length === 0, errors.join(" | "));
  await context.close();
}

// ---- A website's Suspend dialog (the text is in WebsitesPage.tsx) ---------------

async function adminWebsiteSuspend(browser, size) {
  section(`Admin · Suspend website dialog · ${size.name} px`);
  const tag = `admin suspend website ${size.name}`;
  const state = scenario();
  const { context, page } = await open(browser, size, state, `/websites/sites/${id("a")}/settings`);
  const opened = await page.getByTestId("change-state").waitFor({ timeout: 15000 }).then(() => true, () => false);
  check(`${tag}: the website's Settings tab shows Suspend website`, opened, `unhandled: ${state.unhandled.join(", ")}`);
  if (opened) {
    await page.getByTestId("change-state").click();
    await page.getByTestId("suspend-website-dialog").waitFor();
    const words = await text(page.getByTestId("suspend-website-dialog"));
    check(`${tag}: the dialog says what stops`, words.includes("Visitors see an error page at once.") && words.includes("PHP, cron jobs and open SFTP sessions stop") && words.includes("Nothing is deleted; Resume brings it back."), words);
    check(`${tag}: it says a customer login keeps working, and where to stop the sign-in`, words.includes("A customer login that can open this website keeps working") && words.includes("read or download the files, but not change them") && (await page.getByTestId("suspend-customers-link").getAttribute("href")) === "/customers?q=blog.example.com", words);
    check(`${tag}: no sideways scrolling with the dialog open`, await noOverflow(page), await overflowDetail(page));
    await shot(page, `admin-suspend-website-dialog-${size.name}`);
    await page.getByTestId("cancel-suspend").click();
    check(`${tag}: nothing was changed on the stand-in`, !state.calls.some((c) => c.startsWith("POST")), state.calls.filter((c) => c.startsWith("POST")).join(", "));
  }
  // A website whose hosting account needs a check: the admin's line names no
  // service in the main text; the service and its log are under Technical details.
  await page.goto(`${base}/websites/sites/${id("0")}/settings`);
  const needs = await page.getByTestId("state-needs-check").waitFor({ timeout: 15000 }).then(() => true, () => false);
  check(`${tag}: a website that needs a check says so on its Settings tab`, needs, `unhandled: ${state.unhandled.join(", ")}`);
  if (needs) {
    const line = page.getByTestId("state-needs-check");
    const details = line.locator("details");
    const shown = (await line.evaluate((el) => el.firstElementChild.textContent)).trim();
    check(`${tag}: its main line has no service name or command, and the log is under closed Technical details`, shown === "The hosting account needs a check first. Until then it cannot be suspended or resumed." && !(await details.evaluate((el) => el.open)) && (await details.locator("summary").innerText()).trim() === "Technical details" && (await details.innerText()).includes("journalctl -u sifruno-broker") === false, shown);
    await details.locator("summary").click();
    check(`${tag}: opened, Technical details names the Panel helper's log`, (await text(details)).includes("The Panel helper logs the step that needs a check. On the server: journalctl -u sifruno-broker"), await text(details));
    check(`${tag}: no sideways scrolling on the Settings tab`, await noOverflow(page), await overflowDetail(page));
    await shot(page, `admin-website-needs-check-${size.name}`);
  }
  // Requests of the website's page that this stand-in does not answer are another unit's screen; listed, not judged.
  if (state.unhandled.length) console.log(`NOTE  ${tag}: the website page also asked for ${[...new Set(state.unhandled)].join(", ")} (answered 404 here)`);
  await context.close();
}

// ---- A customer, and an admin viewing as one -----------------------------------

async function restrictedList(browser, size, role) {
  const who = role === "customer" ? "Customer" : "Admin viewing as a customer";
  section(`${who} · Websites list · ${size.name} px`);
  const tag = `${role} websites ${size.name}`;
  const state = scenario({ role });
  // Integrated with u01: "/" is now the customer's own Home, so the
  // customer's Websites list is opened at /websites.
  const { context, page, errors } = await open(browser, size, state, "/websites");
  await page.getByTestId("website-row").first().waitFor();
  check(`${tag}: Websites lists only this customer's three websites`, (await rowDomains(page)).sort().join() === "blog.example.com,cafe.example.com,shop.example.com" && await countIs(page, "3 websites"), (await rowDomains(page)).join());
  check(`${tag}: there is no Customer column, cell or filter`, await page.getByTestId("website-customer").count() === 0 && await page.getByRole("columnheader", { name: "Customer" }).count() === 0 && await page.getByTestId("websites-customer-filter").count() === 0 && !(await text(page.getByTestId("websites-table"))).includes("Customer"));
  check(`${tag}: the search box asks for a domain only`, await page.getByTestId("websites-search").getAttribute("placeholder") === "Domain…");
  await page.getByTestId("websites-search").fill("cafe");
  check(`${tag}: search narrows its own list`, await countIs(page, "1 of 3 websites") && (await rowDomains(page)).join() === "cafe.example.com");
  await page.getByTestId("websites-search").fill("bob");
  await page.getByTestId("websites-no-match").waitFor();
  check(`${tag}: another customer's name finds nothing`, await countIs(page, "0 of 3 websites"));
  await page.getByTestId("websites-clear-empty").click();
  await page.getByTestId("websites-status-filter").selectOption("suspended");
  await page.getByTestId("websites-no-match").waitFor();
  check(`${tag}: the status filter works for a customer too`, await countIs(page, "0 of 3 websites") && await addressHas(page, "status", "suspended"));
  check(`${tag}: no sideways scrolling`, await noOverflow(page), await overflowDetail(page));
  await page.getByTestId("websites-clear").click();
  await countIs(page, "3 websites");
  await shot(page, `${role}-websites-${size.name}`);
  // An admin's link with ?customer=none must not hide the customer's websites.
  await page.goto(`${base}/websites?customer=none`);
  await page.getByTestId("website-row").first().waitFor();
  check(`${tag}: a link with the admin's "No customer" filter still shows all of its websites`, await countIs(page, "3 websites") && (await rowDomains(page)).length === 3 && await page.getByTestId("website-customer").count() === 0, await text(page.getByTestId("websites-count")));
  await sleep(700);
  const asked = state.calls.filter((c) => c.includes("/api/v1/session/customers"));
  check(`${tag}: no request was made to the customers route`, asked.length === 0, asked.join(", "));
  check(`${tag}: no unexpected request and no page error`, state.unhandled.length === 0 && errors.length === 0, [...state.unhandled, ...errors].join(" | "));
  await context.close();
}

// A customer with no website is told who can add one, in the your-host words.
async function customerEmpty(browser, size) {
  section(`Customer · no websites yet · ${size.name} px`);
  const tag = `customer empty ${size.name}`;
  const state = scenario({ role: "customer", sites: [] });
  const { context, page } = await open(browser, size, state, "/websites");
  await page.getByTestId("websites-empty").waitFor();
  const words = await text(page.getByTestId("websites-empty"));
  check(`${tag}: it says who can act, with the your-host words`, words.includes("Only your host can add a website to your login. Contact your host.") && !/whoever|Settings/.test(words), words);
  check(`${tag}: no search box for an empty list, no customers request`, await page.getByTestId("websites-filter").count() === 0 && !state.calls.some((c) => c.includes("/api/v1/session/customers")));
  check(`${tag}: no sideways scrolling`, await noOverflow(page), await overflowDetail(page));
  await shot(page, `customer-no-websites-${size.name}`);
  await context.close();
}

// ---- Every width, with the longest names the server accepts --------------------

// A customer username holds at most 32 letters (internal/operator/admins.go).
const longName = "bakery-and-coffee-house-owner-01";
const longDomain = "the-longest-blog-name-we-could-think-of.customers.example.com";
const longSites = allSites.map((s) => s.account_id === id("a") ? site("a", longDomain, { disk: 1.5 * gb }) : s);
const longLogins = () => [
  login(longName, ["a", "b", "4"], { setup: "pending", expires: "2099-01-01T10:00:00Z" }),
  login("bob", ["b", "c", "5"], { setup: "pending", expires: "2099-01-01T10:00:00Z" }),
  login("carol", ["d", "e"], { disabled: true }),
  login("dave-of-the-garden", ["1", "2", "3"], { setup: "expired", expires: "2026-11-21T10:00:00Z" }),
];
const sweep = [320, 360, 390, 414, 480, 560, 640, 700, 768, 800, 834, 880, 920, 960, 1000, 1024, 1060, 1100, 1140, 1180, 1220, 1260, 1280, 1300, 1320, 1340, 1366, 1400, 1440, 1536, 1680, 1920];

async function everyWidth(browser) {
  section(`Admin · both lists at ${sweep.length} widths from ${sweep[0]} to ${sweep.at(-1)} px, with a 32-letter username and a ${longDomain.length}-letter domain`);
  const tag = "admin, every width";
  const frame = (page) => page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(true)))));
  for (const [path, name, wait, measure] of [["/websites", "Websites", "website-customer-link", websitesLayout], ["/customers", "Customers", "login-name", customersLayout]]) {
    const state = scenario({ sites: longSites, logins: longLogins() });
    const { context, page, errors } = await open(browser, { width: sweep[0], height: 900 }, state, path);
    await page.getByTestId(wait).first().waitFor();
    if (path === "/customers") await page.locator('[data-testid="login-websites"] a').first().waitFor();
    const bad = { page: [], inner: [], split: [], covered: [], outside: [] };
    const modes = [];
    for (const width of sweep) {
      await page.setViewportSize({ width, height: 900 });
      await frame(page);
      const now = await measure(page);
      if (!now.page) bad.page.push(width);
      if (now.inner === false) bad.inner.push(width);
      if (now.split.length) bad.split.push(`${width}: ${now.split.join(", ")}`);
      if (now.covered?.length) bad.covered.push(`${width}: ${now.covered.join(", ")}`);
      if (now.outside?.length) bad.outside.push(`${width}: ${now.outside.join(", ")}`);
      if (modes.at(-1)?.mode !== now.mode) modes.push({ mode: now.mode, from: width });
      if ([390, 1280, 1440].includes(width)) await shot(page, `long-names-${name.toLowerCase()}-${width}`);
    }
    check(`${tag}: ${name} never scrolls sideways`, bad.page.length === 0, `wider than the window at ${bad.page.join(", ")} px`);
    if (path === "/websites") check(`${tag}: the Websites table never scrolls sideways inside its panel`, bad.inner.length === 0, `scrolls at ${bad.inner.join(", ")} px`);
    check(`${tag}: ${name} never splits a customer name of up to 16 letters, a website name of the fixture (16 to 18 letters), or "No customer"`, bad.split.length === 0, bad.split.join(" | "));
    if (path === "/customers") check(`${tag}: on Customers the sign-in state never covers a name and no cell leaves the window`, bad.covered.length === 0 && bad.outside.length === 0, [...bad.covered, ...bad.outside].join(" | "));
    console.log(`NOTE  ${tag}: ${name} is ${modes.map((m) => `${m.mode} from ${m.from} px`).join(", ")}`);
    check(`${tag}: ${name}: no unexpected request and no page error`, state.unhandled.length === 0 && errors.length === 0, [...state.unhandled, ...errors].join(" | "));
    await context.close();
  }
}

// ---- Run ---------------------------------------------------------------------

const vite = spawn(join(worktree, "web/node_modules/.bin/vite"), ["preview", "--host", "127.0.0.1", "--port", String(port), "--strictPort"], { cwd: join(worktree, "web"), stdio: ["ignore", "pipe", "pipe"] });
let serverLog = "";
vite.stdout.on("data", (chunk) => { serverLog += chunk; });
vite.stderr.on("data", (chunk) => { serverLog += chunk; });
const stop = () => { if (vite.exitCode === null) vite.kill("SIGTERM"); };
process.on("exit", stop);

let browser;
try {
  let up = false;
  for (let attempt = 0; attempt < 60 && !up; attempt += 1) {
    if (vite.exitCode !== null) break;
    up = await fetch(`${base}/`).then((r) => r.ok, () => false);
    if (!up) await sleep(250);
  }
  if (!up) throw new Error(`the preview server did not start on ${base}: ${serverLog.trim()}`);
  console.log(`Preview server: ${base} (pid ${vite.pid}), serving ${join(worktree, "web/dist")}`);
  console.log("Every /api answer is a stand-in from this script. No Sifruno server, broker or dev VM is used.");
  browser = await chromium.launch();
  for (const size of widths) {
    await adminWebsites(browser, size);
    await adminCustomersUnread(browser, size);
    await adminCustomers(browser, size);
    await adminHostingAccounts(browser, size);
    await adminWebsiteSuspend(browser, size);
    await restrictedList(browser, size, "customer");
    await restrictedList(browser, size, "view-as");
    await customerEmpty(browser, size);
  }
  await everyWidth(browser);
} catch (error) {
  failed += 1;
  console.log(`FAIL  the proof stopped early  [${error?.stack ?? error}]`);
} finally {
  await browser?.close();
  stop();
  await new Promise((resolve) => { if (vite.exitCode !== null) resolve(); else vite.once("exit", resolve); });
  console.log(`\nPreview server stopped (pid ${vite.pid}, exit ${vite.exitCode ?? vite.signalCode}).`);
  console.log(`TOTAL  ${passed} passed, ${failed} failed`);
  process.exitCode = failed === 0 ? 0 : 1;
}
