// Browser proof for unit u01-admin-nav (batch ux-nav-search): the sidebar
// under headings, the search field a person can see, the role chip, and
// the palette's words, as an admin, as a customer and as an admin viewing as
// a customer, at 390 px (a touch phone) and 1440 px.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/*-api.ts, auth-api.ts), as docs/proofs/ux-flows-a/*/ do. No
// panel server, no root broker and no dev VM are involved. Nothing here is a
// secret: the session token is 43 letters "c", the ids are one repeated hex
// digit, the names are example.com.
//
//   node admin-nav-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node admin-nav-proof.mjs <origin> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });

// ---- The server's customer table ------------------------------------------------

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
const shop = website("b", "shop.example.com", { kind: "php", wordpress_version: "", admin_url: "" });
const studio = website("c", "studio.example.com");
const garden = website("d", "garden.example.com", { kind: "php", wordpress_version: "", admin_url: "" });

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-09T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "studio", role: "customer", routes: customerRoutes });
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
  last_drill: { account_id: id("a"), domain: "bakery.example.com", passed: true, checked_at: "2026-12-08T02:40:00Z", files: 10, message: "" }, last_prune: null };
const customerList = { items: [{ username: "bakery", websites: [id("a"), id("b")], disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z" }], capacity: 500 };
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };

const scenarios = {
  admin: { who: adminSession, sites: [bakery, shop, studio, garden], role: "Server admin" },
  customer: { who: customerSession, sites: [studio], role: "Customer" },
  "view-as": { who: viewAsSession, sites: [bakery, shop], role: "Customer" },
};

function answer(scenario) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, scenario.who);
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

async function open(scenarioName, width) {
  const scenario = scenarios[scenarioName];
  const phone = width < 768;
  // The phone is a touch screen (pointer: coarse), so buttons take their 44 px size.
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${scenarioName} ${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|503)\b/.test(m.text())) errors.push(`${scenarioName} ${width}: console: ${m.text()}`); });
  const api = answer(scenario);
  await context.route(`${base}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith("/api/")) return api(route);
    const response = await route.fetch({ url: `${origin}${url.pathname}${url.search}` });
    return route.fulfill({ response });
  });
  await page.goto(`${base}/`);
  await page.locator("#page-title").waitFor({ timeout: 15000 });
  await page.waitForLoadState("networkidle");
  await page.evaluate(() => document.fonts.ready);
  return { context, page, scenario };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const shot = (page, name) => page.screenshot({ path: join(outDir, `${name}.png`) });
const visibleTexts = (page, selector) => page.locator(selector).evaluateAll((items) => items.filter((i) => i.checkVisibility()).map((i) => i.textContent.trim()));
const nav = 'nav[aria-label="Panel sections"]';
const headings = (page) => visibleTexts(page, `${nav} [data-testid="menu-heading"]`);
// The menu's page entries and the jobs under Websites, as a person reads them.
const entries = (page) => visibleTexts(page, `${nav} [data-slot="sidebar-menu-button"], ${nav} [data-slot="sidebar-menu-sub-button"]`);
const paletteInput = (page) => page.getByRole("combobox", { name: "Search pages and actions" });
const palettePopup = '[role="dialog"][aria-label="Search pages and actions"]';
const highlighted = (page) => page.locator(`${palettePopup} [data-highlighted]`).first().innerText().then((t) => t.replace(/\s+/g, " ").trim(), () => "");
// Opening the phone menu slides it in; screenshots wait for it to stop.
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
// The field's placeholder fits inside it, not cut short.
const placeholderFits = (page) => page.getByTestId("menu-search").evaluate((input) => {
  const style = getComputedStyle(input);
  const context = document.createElement("canvas").getContext("2d");
  context.font = `${style.fontWeight} ${style.fontSize} ${style.fontFamily}`;
  // The box's width less its borders and padding (an input's clientWidth already leaves the padding out in Chromium).
  const room = input.getBoundingClientRect().width - parseFloat(style.borderInlineStartWidth) - parseFloat(style.borderInlineEndWidth) - parseFloat(style.paddingInlineStart) - parseFloat(style.paddingInlineEnd);
  return { fits: context.measureText(input.placeholder).width <= room, text: input.placeholder, room: Math.round(room), needs: Math.round(context.measureText(input.placeholder).width) };
});

async function roleChecks(page, scenarioName, width, scenario) {
  const tag = `${scenarioName} ${width}`;
  const phone = width < 768;
  if (phone) {
    const chip = page.getByTestId("role-chip-header");
    check(`${tag}: the header's role chip reads "${scenario.role}"`, await chip.isVisible() && (await chip.innerText()).includes(scenario.role), await chip.innerText().catch(() => "absent"));
    const search = page.getByTestId("open-search");
    const word = (await search.innerText()).trim();
    check(`${tag}: the header's search button says "Search"`, await search.isVisible() && word === "Search", word);
  } else {
    const chip = page.getByTestId("role-chip");
    check(`${tag}: the sidebar's role chip reads "${scenario.role}"`, await chip.isVisible() && (await chip.innerText()).trim() === scenario.role, await chip.innerText().catch(() => "absent"));
    const scope = (await page.getByTestId("role-scope").innerText()).trim();
    check(`${tag}: the role's scope is one line under the chip`, scope === (scenario.role === "Server admin" ? "Every website, customer and service on this server" : "Your websites on this server"), scope);
    check(`${tag}: the header's chip is hidden beside the sidebar`, !(await page.getByTestId("role-chip-header").isVisible()));
    // One search box on a wide screen: the sidebar's field. The header's
    // Search button is for the phone, where the sidebar is a drawer.
    check(`${tag}: the header's Search button is hidden beside the sidebar's field`, !(await page.getByTestId("open-search").isVisible()) && await page.getByTestId("menu-search").isVisible());
  }
}

for (const width of [1440, 390]) {
  const phone = width < 768;

  // ---- Admin ------------------------------------------------------------------
  {
    const { context, page, scenario } = await open("admin", width);
    const tag = `admin ${width}`;
    await roleChecks(page, "admin", width, scenario);
    check(`${tag}: no horizontal overflow on Home`, await noOverflow(page));
    await shot(page, `admin-home-${width}`);
    if (phone) {
      await page.getByRole("button", { name: "Menu", exact: true }).click();
      await page.getByTestId("menu-search").waitFor();
      await settled(page);
      const field = await page.getByTestId("menu-search").boundingBox();
      const firstEntry = await page.getByTestId("nav-overview").boundingBox();
      check(`${tag}: the menu opens with the search field at its top, above the entries`, Boolean(field && firstEntry && field.y < firstEntry.y && field.y < 260), `field y=${field?.y}, Home y=${firstEntry?.y}`);
      const chip = (await page.getByTestId("role-chip").innerText()).trim();
      check(`${tag}: the menu shows the role chip and its scope`, chip === "Server admin" && (await page.getByTestId("role-scope").isVisible()), chip);
    }
    const heads = await headings(page);
    check(`${tag}: the sidebar's headings in order`, heads.join(" | ") === "Websites and customers | Server | This panel", heads.join(" | "));
    const all = await entries(page);
    check(`${tag}: Home on top, New website and Move a website here under Websites`, all.join(",") === "Home,Websites,New website,Move a website here,Files,Customers,Backups,Health,Security,API tokens,Settings,Updates", all.join(","));
    const qaMenu = await page.locator('[data-slot="sidebar-menu-button"]').evaluateAll((items) => items.filter((i) => i.checkVisibility()).map((i) => i.textContent.trim()));
    check(`${tag}: the 9 jobs the QA scripts count are unchanged`, qaMenu.join(",") === "Home,Websites,Files,Customers,Backups,Health,Security,Settings,Updates", qaMenu.join(","));
    check(`${tag}: New website links to /websites/new`, (await page.getByTestId("nav-new-website").getAttribute("href")) === "/websites/new");
    check(`${tag}: no horizontal overflow with the menu open`, await noOverflow(page));
    await shot(page, `admin-sidebar-${width}`);

    const field = page.getByTestId("menu-search");
    if (phone) await field.tap(); else {
      // `/` from the page focuses the field.
      await page.locator("#panel-main").focus();
      await page.keyboard.press("/");
      check(`${tag}: "/" focuses the search field`, await field.evaluate((el) => el === document.activeElement));
    }
    check(`${tag}: the field is labelled "Search tools and websites"`, (await page.getByRole("searchbox", { name: "Search tools and websites" }).count()) === 1);
    const fit = await placeholderFits(page);
    check(`${tag}: its words "${fit.text}" fit in the field`, fit.fits, `needs ${fit.needs}px, has ${fit.room}px`);
    await page.keyboard.type("back");
    const filtered = await entries(page);
    const filteredHeads = await headings(page);
    check(`${tag}: "back" leaves only the Backups entries`, filtered.join(",") === "Backups,Static site backups (old)", filtered.join(","));
    check(`${tag}: their headings stay (Server, More)`, filteredHeads.join(" | ") === "Server | More", filteredHeads.join(" | "));
    check(`${tag}: a row offers the full search for "back"`, (await page.getByTestId("menu-search-everything").innerText()).startsWith("Search everything for “back”"));
    check(`${tag}: no horizontal overflow while filtering`, await noOverflow(page));
    await shot(page, `admin-filter-back-${width}`);
    await page.keyboard.press("Enter");
    await paletteInput(page).waitFor();
    const typed = await paletteInput(page).inputValue();
    check(`${tag}: Enter opens the palette with "back" typed`, typed === "back", typed);
    const top = await highlighted(page);
    check(`${tag}: the palette's first match is a backups entry`, /backup/i.test(top), top);
    const labels = await page.locator(`${palettePopup} [data-testid^="command-page-"]`).evaluateAll((items) => items.map((i) => i.textContent.trim()));
    check(`${tag}: palette pages show their heading ("Server › Backups")`, labels.some((l) => l.startsWith("Server › Backups")), labels.join(" / "));
    check(`${tag}: no horizontal overflow with the palette open`, await noOverflow(page));
    await settled(page);
    await shot(page, `admin-palette-back-${width}`);
    await page.keyboard.press("Escape");
    await paletteInput(page).waitFor({ state: "detached" });
    if (phone && !(await field.isVisible())) await page.getByRole("button", { name: "Menu", exact: true }).click();
    check(`${tag}: closing the palette keeps "back" in the field`, (await field.inputValue()) === "back");
    await field.focus();
    await page.keyboard.press("Escape");
    check(`${tag}: Escape empties the field and the whole menu is back`, (await field.inputValue()) === "" && (await entries(page)).length === 12);
    if (phone) check(`${tag}: that Escape leaves the phone menu open`, await field.isVisible());
    await field.fill("sec");
    await page.getByTestId("menu-search-clear").click();
    check(`${tag}: the field's clear button empties it`, (await field.inputValue()) === "" && (await entries(page)).length === 12);
    // A job under Websites, found by a word people use for it.
    await field.fill("cpanel");
    const cpanel = await entries(page);
    check(`${tag}: "cpanel" finds Move a website here, under Websites`, cpanel.join(",") === "Websites,Move a website here", cpanel.join(","));
    await field.fill("");
    if (phone) {
      await page.getByRole("button", { name: "Close menu" }).click();
      await page.getByTestId("open-search").click();
      await paletteInput(page).waitFor();
      check(`${tag}: the header's Search button opens the full search`, await paletteInput(page).isVisible());
      await page.keyboard.press("Escape");
    } else {
      await page.keyboard.press("Control+k");
      await paletteInput(page).waitFor();
      check(`${tag}: Ctrl+K still opens the palette`, await paletteInput(page).isVisible());
      await page.keyboard.press("Escape");
    }
    await context.unrouteAll({ behavior: "ignoreErrors" });
    await context.close();
  }

  // ---- Customer ---------------------------------------------------------------
  {
    const { context, page, scenario } = await open("customer", width);
    const tag = `customer ${width}`;
    await roleChecks(page, "customer", width, scenario);
    check(`${tag}: no horizontal overflow on Home`, await noOverflow(page));
    await shot(page, `customer-home-${width}`);
    {
      // Home's own "Search your tools" (u02): "/" typed there is a letter,
      // not the shortcut that jumps to the sidebar's field or opens the palette.
      const toolSearch = page.getByTestId("customer-tool-search");
      const present = (await toolSearch.count()) === 1;
      check(`${tag}: Home has its "Search your tools" field`, present);
      if (present) {
        if (phone) await toolSearch.tap(); else await toolSearch.click();
        await page.keyboard.type("a/b");
        const stays = await toolSearch.evaluate((el) => document.activeElement === el && el.value === "a/b");
        check(`${tag}: "/" typed in "Search your tools" stays in that field and opens nothing`, stays && !(await paletteInput(page).isVisible()), `stays=${stays}`);
        await toolSearch.fill("");
      }
    }
    if (phone) {
      await page.getByRole("button", { name: "Menu", exact: true }).click();
      await page.getByTestId("menu-search").waitFor();
      await settled(page);
      check(`${tag}: the menu shows "Customer" and the field`, (await page.getByTestId("role-chip").innerText()).trim() === "Customer" && await page.getByTestId("menu-search").isVisible());
    }
    check(`${tag}: a customer's sidebar has no headings`, (await headings(page)).length === 0);
    const menu = await entries(page);
    check(`${tag}: a customer's sidebar is Home, Websites, Files, Email`, menu.join(",") === "Home,Websites,Files,Email", menu.join(","));
    await shot(page, `customer-sidebar-${width}`);
    const field = page.getByTestId("menu-search");
    if (phone) await field.tap(); else await field.click();
    await page.keyboard.type("back");
    await page.getByTestId("menu-tool-backups").waitFor({ timeout: 5000 }).catch(() => {});
    const left = await entries(page);
    const toolsShown = await visibleTexts(page, `${nav} [data-testid^="menu-tool-"]`);
    check(`${tag}: "back" leaves no other menu entry, and lists the Backups tool`, left.length === 0 && toolsShown.join(",") === "Backups", `${left.join(",")} | ${toolsShown.join(",")}`);
    check(`${tag}: the Backups tool opens the website's Backups tab`, (await page.getByTestId("menu-tool-backups").getAttribute("href")) === `/websites/sites/${id("c")}/backups`);
    check(`${tag}: no horizontal overflow while filtering`, await noOverflow(page));
    await shot(page, `customer-filter-back-${width}`);
    await page.keyboard.press("Enter");
    await paletteInput(page).waitFor();
    check(`${tag}: Enter opens the palette with "back" typed`, (await paletteInput(page).inputValue()) === "back");
    const groupsShown = await page.locator(`${palettePopup} [role="group"] > div:first-child`).evaluateAll((items) => items.map((i) => i.textContent.trim()));
    check(`${tag}: the palette leads with the customer's Tools`, groupsShown[0] === "Tools", groupsShown.join(","));
    await paletteInput(page).fill("ftp");
    await page.waitForTimeout(150);
    const top = await highlighted(page);
    check(`${tag}: "ftp" in the palette finds File manager`, top.startsWith("File manager"), top);
    check(`${tag}: no horizontal overflow with the palette open`, await noOverflow(page));
    await settled(page);
    await shot(page, `customer-palette-ftp-${width}`);
    await page.keyboard.press("Enter");
    await page.waitForURL(`**/websites/sites/${id("c")}/files**`, { timeout: 10000 }).catch(() => {});
    // Wait for the Files tab itself: its code is loaded on arrival, and
    // "networkidle" was already reached by this document. Ending the
    // stand-in answers before that left the tab's files to the real network,
    // where the stand-in host name does not resolve (one run in three).
    await page.locator('[data-testid="site-files"]').waitFor({ timeout: 10000 }).catch(() => {});
    await page.waitForLoadState("networkidle").catch(() => {});
    check(`${tag}: choosing it opens the website's Files tab`, new URL(page.url()).pathname === `/websites/sites/${id("c")}/files`, new URL(page.url()).pathname);
    await context.unrouteAll({ behavior: "ignoreErrors" });
    await context.close();
  }

  // ---- An admin viewing as a customer ----------------------------------------
  {
    const { context, page, scenario } = await open("view-as", width);
    const tag = `view-as ${width}`;
    await roleChecks(page, "view-as", width, scenario);
    check(`${tag}: the viewing-as bar stays`, await page.getByTestId("view-as-banner").isVisible() && (await page.getByTestId("view-as-banner").innerText()).includes("bakery"));
    check(`${tag}: no horizontal overflow`, await noOverflow(page));
    await shot(page, `view-as-home-${width}`);
    if (phone) {
      await page.getByRole("button", { name: "Menu", exact: true }).click();
      await page.getByTestId("role-chip").waitFor();
      await settled(page);
      check(`${tag}: the menu's chip reads "Customer"`, (await page.getByTestId("role-chip").innerText()).trim() === "Customer");
      await shot(page, `view-as-sidebar-${width}`);
    }
    await context.unrouteAll({ behavior: "ignoreErrors" });
    await context.close();
  }
}

await browser.close();
for (const e of errors) console.log(`ERROR  ${e}`);
console.log(`\n${pass} PASS, ${fail} FAIL, ${errors.length} page errors`);
process.exit(fail || errors.length ? 1 : 0);
