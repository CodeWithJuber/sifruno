// Browser proof for unit u01-website-switcher (batch ux-daily-tools):
// "Switch website" in a website's header opens the same tab of another
// website.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/websites-api.ts, files-api.ts). No panel server, no root
// broker and no dev VM are involved. Nothing here is a secret: the CSRF
// token is 43 letters "c", the ids are repeated hex letters, the names are
// example.com/.net/.org.
//
//   node website-switcher-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node website-switcher-proof.mjs <origin> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((route) => customerMay(table[route]));

// ---- Synthetic data ----------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const csrf = "c".repeat(43);
const gib = 1024 ** 3;
const A = "a".repeat(32), B = "b".repeat(32), C = "c".repeat(32), D = "d".repeat(32), E = "e".repeat(32);
const mk = (id, username, domain, state, kind = "php", aliases = []) => ({
  account_id: id, username, domain, kind, state,
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: kind === "wordpress" ? "6.9" : "",
  url: `https://${domain}/`, admin_url: kind === "wordpress" ? `https://${domain}/wp-admin/` : "", created_at: "2026-11-02T09:00:00Z",
  revision: 3, site_folder_changed: false, limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 }, aliases: aliases.map((name) => ({ name, https: "on" })), redirect_count: 0,
});
const alpha = mk(A, "alpha", "alpha.example.com", "active", "wordpress");
const bakery = mk(B, "bakery", "bakery.example.com", "active", "php", ["bakery-shop.example.net"]);
const craft = mk(C, "craft", "craft.example.org", "suspended");
const old = mk(D, "oldsite", "old.example.net", "partly_deleted");
const solo = mk(E, "solo", "solo.example.com", "active");
const many = Array.from({ length: 200 }, (_, i) => mk(`${"f".repeat(29)}${String(i).padStart(3, "0")}`, `site${String(i).padStart(3, "0")}`, `site${String(i).padStart(3, "0")}.example.com`, i % 17 === 5 ? "suspended" : "active"));

const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const who = {
  admin: session({ username: "admin", role: "admin" }),
  customer: session({ username: "baker", role: "customer", routes: customerRoutes }),
  solo: session({ username: "solo1", role: "customer", routes: customerRoutes }),
  viewAs: session({ username: "admin", role: "admin", view_as: "baker", routes: customerRoutes }),
};
const problem = (status, title, detail) => ({ type: "about:blank", title, status, detail });
const usage = { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false };
const folder = (path) => ({
  path, skipped: 0, truncated: false,
  entries: path === "" ? [
    { name: "public_html", type: "folder", size: 0, mode: "0755", modified: "2026-12-01T10:00:00Z" },
    { name: "notes.txt", type: "file", size: 120, mode: "0644", modified: "2026-12-01T10:00:00Z", version: "0123456789abcdef" },
  ] : [{ name: "logo.png", type: "file", size: 2048, mode: "0644", modified: "2026-12-01T10:00:00Z", version: "fedcba9876543210" }],
});

// sites: what the list read answers (the server filters for a customer;
// the stand-in answers what that customer's server would). failList: the
// list read answers 503.
function server(viewer, sites, { failList = false } = {}) {
  const state = { requests: [], sent: [] };
  const byId = new Map(sites.map((s) => [s.account_id, s]));
  state.handle = async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    state.requests.push(`${method} ${url.pathname}${url.search}`);
    if (method !== "GET") state.sent.push({ method, path: url.pathname, body: request.postData() });
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, viewer);
    if (url.pathname === "/api/v1/websites/sites") {
      if (failList) return json(503, problem(503, "Service Unavailable", "Linux account broker unavailable"), "application/problem+json");
      return json(200, { sites });
    }
    const m = /^\/api\/v1\/websites\/sites\/([a-f0-9]{32})(\/.*)?$/.exec(url.pathname);
    if (m) {
      const site = byId.get(m[1]);
      if (!site) return json(404, problem(404, "Not Found", "website not found"), "application/problem+json");
      const rest = m[2] ?? "";
      if (rest === "" && method === "GET") return json(200, { ...site, php_versions: ["8.2", "8.3"], php_installable: [] });
      if (rest === "/usage") return json(200, usage);
      if (rest === "/files" && method === "GET") return json(200, folder(url.searchParams.get("path") ?? ""));
    }
    if (url.pathname === "/api/v1/session/customers") return json(200, { items: [{ username: "baker", websites: [B, C], disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z" }], capacity: 500 });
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

async function open(width, viewer, sites, path, options = {}) {
  const ctx = await browser.newContext({ viewport: { width, height: width === 390 ? 844 : 900 }, deviceScaleFactor: 2 });
  const page = await ctx.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|503)\b/.test(m.text())) errors.push(`${width}: console: ${m.text()}`); });
  const state = server(viewer, sites, options);
  await page.route(`${base}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith("/api/")) return state.handle(route);
    const response = await route.fetch({ url: `${origin}${url.pathname}${url.search}` });
    return route.fulfill({ response });
  });
  await page.goto(`${base}${path}`);
  await page.locator('[data-testid="website-domain"]').waitFor({ timeout: 15000 });
  await page.waitForTimeout(500);
  await page.evaluate(() => document.fonts.ready);
  return { ctx, page, state };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
// Every element inside the open popover stays inside its box sideways.
const popupContained = (page) => page.evaluate(() => {
  const popup = document.querySelector('[data-testid="website-switcher-popup"]');
  if (!popup) return { ok: false, why: "no popup" };
  const box = popup.getBoundingClientRect();
  const out = [...popup.querySelectorAll("*")].filter((e) => { const r = e.getBoundingClientRect(); return r.width > 0 && (r.left < box.left - 1 || r.right > box.right + 1); })
    .map((e) => `${e.tagName}.${e.getAttribute("data-testid") ?? ""}`);
  const inView = box.left >= -1 && box.right <= innerWidth + 1;
  return { ok: out.length === 0 && inView, why: `${out.slice(0, 5).join(",")} box ${Math.round(box.left)}..${Math.round(box.right)} of ${innerWidth}` };
});
const text = (page, sel) => page.locator(sel).first().evaluate((e) => e.textContent.replace(/\s+/g, " ").trim());
const active = (page) => page.evaluate(() => { const a = document.activeElement; return a?.getAttribute("data-testid") ?? `${a?.tagName}:${(a?.textContent ?? "").trim().slice(0, 40)}`; });
const options = (page) => page.locator('[data-testid="website-switcher-option"]').evaluateAll((els) => els.map((e) => e.textContent.replace(/\s+/g, " ").trim()));
const shot = (page, name) => page.screenshot({ path: join(outDir, `${name}.png`) });
const switcher = '[data-testid="website-switcher"]';
const popup = '[data-testid="website-switcher-popup"]';
const listReads = (state) => state.requests.filter((r) => r === "GET /api/v1/websites/sites").length;
// The new website's page has drawn: its header names it and the tab has read.
const landed = async (page, id, tab) => {
  await page.locator(`[data-testid="website-page"][data-account-id="${id}"][data-tab="${tab}"]`).waitFor({ timeout: 10000 });
  if (tab === "files") await page.locator(`[data-testid="site-files"][data-account-id="${id}"] [data-testid="files-current"]`).waitFor({ timeout: 10000 });
  if (tab === "overview") await page.locator('[data-testid="website-overview"]').waitFor({ timeout: 10000 });
  await page.waitForTimeout(1000);
};

for (const width of [390, 1440]) {
  console.log(`\n== Admin with 4 websites, ${width} px ==`);
  {
    const { ctx, page, state } = await open(width, who.admin, [alpha, bakery, craft, old], `/websites/sites/${A}/files?path=public_html#top`);
    await page.locator('[data-testid="files-current"]').waitFor();
    check(`${width}: on alpha's Files in a sub-folder`, (await text(page, '[data-testid="files-current"]')) === "public_html");
    check(`${width}: "Switch website" is in the header beside the name`, await page.locator(`[data-testid="website-header"] ${switcher}`).count() === 1);
    check(`${width}: back-to-websites is kept`, await page.locator('[data-testid="back-to-websites"]').count() === 1);
    const geo = await page.evaluate(() => { const h = document.querySelector('[data-testid="website-domain"]').getBoundingClientRect(); const s = document.querySelector('[data-testid="website-switcher"]').getBoundingClientRect(); return { h: [h.left, h.right, h.top, h.bottom], s: [s.left, s.right, s.top, s.bottom], w: innerWidth }; });
    observed(`${width}: heading box / switcher box`, JSON.stringify(geo));
    check(`${width}: the name is fully on screen`, geo.h[0] >= 0 && geo.h[1] <= geo.w);
    check(`${width}: the switcher is fully on screen`, geo.s[0] >= 0 && geo.s[1] <= geo.w);
    check(`${width}: no page overflow, switcher closed`, await noOverflow(page));
    await shot(page, `a-header-${width}`);

    await page.click(switcher);
    await page.locator(popup).waitFor();
    await page.waitForTimeout(300);
    check(`${width}: opening puts focus in the filter`, await active(page) === "website-switcher-filter");
    const rows = await options(page);
    check(`${width}: the other 3 websites are listed, alpha (current) is not`, rows.length === 3 && !rows.some((r) => r.includes("alpha")), rows.join(" | "));
    check(`${width}: a suspended website shows its state`, rows.some((r) => r === "craft.example.orgSuspended" || r === "craft.example.org Suspended"), rows.join(" | "));
    check(`${width}: a partly deleted website shows its state`, rows.some((r) => /old\.example\.net ?Partly deleted/.test(r)));
    check(`${width}: a live website shows no state word`, rows.some((r) => r === "bakery.example.com"));
    check(`${width}: the count line`, (await text(page, '[data-testid="website-switcher-count"]')) === "3 other websites.");
    const inside = await popupContained(page);
    check(`${width}: nothing sticks out of the popover`, inside.ok, inside.why);
    check(`${width}: no page overflow, switcher open`, await noOverflow(page));
    await shot(page, `b-open-${width}`);

    await page.keyboard.type("bak");
    await page.waitForTimeout(200);
    const filtered = await options(page);
    check(`${width}: typing "bak" leaves bakery only`, filtered.length === 1 && filtered[0].startsWith("bakery.example.com"), filtered.join(" | "));
    check(`${width}: the count follows`, (await text(page, '[data-testid="website-switcher-count"]')) === "1 website matches.");
    await page.keyboard.press("Backspace"); await page.keyboard.press("Backspace"); await page.keyboard.press("Backspace");
    await page.keyboard.type("shop");
    await page.waitForTimeout(200);
    const byAlias = await options(page);
    check(`${width}: typing another domain ("shop") finds bakery and says which`, byAlias.length === 1 && byAlias[0].includes("Also bakery-shop.example.net"), byAlias.join(" | "));
    const inside2 = await popupContained(page);
    check(`${width}: nothing sticks out of the popover, filtered`, inside2.ok, inside2.why);
    await shot(page, `c-filtered-${width}`);

    const readsBefore = listReads(state);
    await page.locator('[data-testid="website-switcher-option"]').first().click();
    await landed(page, B, "files");
    const url = new URL(page.url());
    check(`${width}: bakery opens on its Files tab`, url.pathname === `/websites/sites/${B}/files`, url.pathname);
    check(`${width}: the folder and the # of alpha are dropped`, url.search === "" && url.hash === "", `search "${url.search}" hash "${url.hash}"`);
    check(`${width}: bakery's Files reads its top folder`, state.requests.includes(`GET /api/v1/websites/sites/${B}/files`) && !state.requests.some((r) => r.startsWith(`GET /api/v1/websites/sites/${B}/files?`)));
    check(`${width}: Files shows the top folder`, (await text(page, '[data-testid="files-current"]')) !== "public_html", await text(page, '[data-testid="files-current"]'));
    check(`${width}: the heading names bakery`, (await text(page, '[data-testid="website-domain"]')) === "bakery.example.com");
    check(`${width}: the tab title names bakery`, (await page.title()).includes("bakery.example.com"), await page.title());
    if (width >= 1024) check(`${width}: the breadcrumb names bakery`, (await text(page, '[data-testid="breadcrumb-crumb"]')) === "bakery.example.com");
    else observed(`${width}: breadcrumb`, "hidden below 1024 px by the shell (lg:block); not checked here");
    check(`${width}: no "gone" message`, await page.locator('[data-testid="site-tab-gone"]').count() === 0);
    const focus = await active(page);
    observed(`${width}: focus after the switch`, focus);
    check(`${width}: focus is on the new page's heading (name or Files), not the body`, focus === "website-domain" || focus === "files-heading", focus);
    check(`${width}: the live region says the new website's name`, (await text(page, '[data-testid="website-announcer"]')) === "Switched to bakery.example.com, Files.", await text(page, '[data-testid="website-announcer"]'));
    check(`${width}: switching did not read the list again`, listReads(state) === readsBefore, `${readsBefore} -> ${listReads(state)}`);
    check(`${width}: the page sent nothing but reads`, state.sent.length === 0, JSON.stringify(state.sent));
    check(`${width}: no page overflow after the switch`, await noOverflow(page));
    await shot(page, `d-after-switch-${width}`);

    // From Files to a website without Files (partly deleted): its Overview.
    await page.click(switcher);
    await page.locator(popup).waitFor();
    // The filter takes focus a moment after the list opens; keys typed before that are lost.
    await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "website-switcher-filter", undefined, { timeout: 5000 });
    await page.keyboard.type("old");
    await page.waitForTimeout(200);
    await page.locator('[data-testid="website-switcher-option"]').first().click();
    await landed(page, D, "overview");
    check(`${width}: a website without Files opens on its Overview`, new URL(page.url()).pathname === `/websites/sites/${D}`, page.url());
    check(`${width}: no "gone" message flashed`, await page.locator('[data-testid="site-tab-gone"]').count() === 0);
    check(`${width}: the heading names old.example.net`, (await text(page, '[data-testid="website-domain"]')) === "old.example.net");
    check(`${width}: the live region names it and the tab`, (await text(page, '[data-testid="website-announcer"]')) === "Switched to old.example.net, Overview.");
    observed(`${width}: list reads in this session`, listReads(state));
    await shot(page, `e-fallback-overview-${width}`);
    await ctx.close();
  }

  console.log(`\n== Admin, keyboard only, ${width} px ==`);
  {
    const { ctx, page } = await open(width, who.admin, [alpha, bakery, craft, old], `/websites/sites/${A}/files?path=public_html`);
    await page.locator('[data-testid="files-current"]').waitFor();
    await page.evaluate(() => { document.activeElement?.blur(); window.scrollTo(0, 0); });
    let reached = false;
    for (let i = 0; i < 60 && !reached; i += 1) { await page.keyboard.press("Tab"); reached = (await active(page)) === "website-switcher"; }
    check(`${width}: Tab reaches "Switch website"`, reached);
    await page.keyboard.press("Enter");
    await page.locator(popup).waitFor(); await page.waitForTimeout(300);
    check(`${width}: Enter opens it with focus in the filter`, await active(page) === "website-switcher-filter");
    const hl = () => page.evaluate(() => document.querySelector('[data-testid="website-switcher-option"][data-highlighted]')?.textContent ?? "");
    const first = await hl();
    await page.keyboard.press("ArrowDown"); const second = await hl();
    await page.keyboard.press("ArrowUp"); const back = await hl();
    check(`${width}: arrows move the highlight`, first !== second && back === first, `${first} -> ${second} -> ${back}`);
    await page.keyboard.press("Escape");
    await page.waitForTimeout(400);
    check(`${width}: Escape closes it`, await page.locator(popup).count() === 0 || !(await page.locator(popup).isVisible()));
    check(`${width}: Escape returns focus to the control`, await active(page) === "website-switcher", await active(page));
    await page.keyboard.press(" ");
    await page.locator(popup).waitFor(); await page.waitForTimeout(300);
    check(`${width}: Space opens it too`, await active(page) === "website-switcher-filter");
    await page.keyboard.type("craft");
    await page.waitForTimeout(200);
    await page.keyboard.press("Enter");
    await landed(page, C, "files");
    check(`${width}: Enter chooses: craft's Files opens`, new URL(page.url()).pathname === `/websites/sites/${C}/files`);
    observed(`${width}: focus after the keyboard switch`, await active(page));
    check(`${width}: the live region names craft`, (await text(page, '[data-testid="website-announcer"]')) === "Switched to craft.example.org, Files.");
    await shot(page, `f-keyboard-after-${width}`);
    await ctx.close();
  }

  console.log(`\n== Customer with 2 websites, ${width} px ==`);
  {
    const { ctx, page, state } = await open(width, who.customer, [bakery, craft], `/websites/sites/${B}/databases`);
    check(`${width}: the switcher shows for a customer with 2 websites`, await page.locator(switcher).count() === 1);
    check(`${width}: the customer logins were not read`, !state.requests.some((r) => r.startsWith("GET /api/v1/session/customers")));
    await page.click(switcher); await page.locator(popup).waitFor(); await page.waitForTimeout(300);
    const rows = await options(page);
    check(`${width}: only its other website is listed`, rows.length === 1 && rows[0].startsWith("craft.example.org"), rows.join(" | "));
    const inside = await popupContained(page);
    check(`${width}: nothing sticks out of the popover (customer)`, inside.ok, inside.why);
    await shot(page, `g-customer-open-${width}`);
    await page.keyboard.press("Enter");
    await page.locator(`[data-testid="website-page"][data-account-id="${C}"][data-tab="databases"]`).waitFor({ timeout: 10000 });
    check(`${width}: Databases stays Databases`, new URL(page.url()).pathname === `/websites/sites/${C}/databases`);
    await ctx.close();
  }

  console.log(`\n== Customer with 1 website, ${width} px ==`);
  {
    const { ctx, page, state } = await open(width, who.solo, [solo], `/websites/sites/${E}/files`);
    await page.waitForTimeout(500);
    check(`${width}: the list was read`, listReads(state) >= 1);
    check(`${width}: no switcher with one website`, await page.locator(switcher).count() === 0);
    await shot(page, `h-one-website-${width}`);
    await ctx.close();
  }

  console.log(`\n== 200 websites, ${width} px ==`);
  {
    const { ctx, page } = await open(width, who.admin, many, `/websites/sites/${many[0].account_id}/files`);
    const t0 = Date.now();
    await page.click(switcher);
    await page.locator('[data-testid="website-switcher-option"]').first().waitFor();
    const openMs = Date.now() - t0;
    const drawn = (await options(page)).length;
    observed(`${width}: open to first row (ms, includes Playwright round trips)`, openMs);
    const inPage = await page.evaluate(async () => {
      const input = document.querySelector('[data-testid="website-switcher-filter"]');
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set;
      const t = performance.now();
      setter.call(input, "site19"); input.dispatchEvent(new Event("input", { bubbles: true }));
      await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
      return { ms: performance.now() - t, rows: document.querySelectorAll('[data-testid="website-switcher-option"]').length };
    });
    observed(`${width}: typing "site19" to drawn (ms, in the page, two frames)`, inPage.ms.toFixed(1));
    check(`${width}: 50 rows are drawn of 199`, drawn === 50, String(drawn));
    check(`${width}: filtering leaves 10`, inPage.rows === 10, String(inPage.rows));
    check(`${width}: opening took under 1 s`, openMs < 1000, `${openMs} ms`);
    const inside = await popupContained(page);
    check(`${width}: nothing sticks out of the popover (200)`, inside.ok, inside.why);
    await page.locator('[data-testid="website-switcher-filter"]').fill("");
    await page.waitForTimeout(200);
    check(`${width}: the count says how many are drawn`, (await text(page, '[data-testid="website-switcher-count"]')) === "Showing 50 of 199. Type part of a domain to narrow the list.");
    await shot(page, `i-200-${width}`);
    await ctx.close();
  }

  console.log(`\n== The list cannot be read, ${width} px ==`);
  {
    const { ctx, page } = await open(width, who.admin, [alpha, bakery], `/websites/sites/${A}/files`, { failList: true });
    await page.locator('[data-testid="files-current"]').waitFor();
    check(`${width}: the switcher shows so it can say what happened`, await page.locator(switcher).count() === 1);
    await page.click(switcher); await page.locator(popup).waitFor(); await page.waitForTimeout(300);
    const said = await text(page, '[data-testid="website-switcher-failed"] p');
    observed(`${width}: the popover says`, said);
    check(`${width}: it says what happened and what to do`, /could not be loaded/.test(said) && /try again/i.test(said) && /not affected/.test(said));
    check(`${width}: Try again is there`, await page.locator('[data-testid="website-switcher-retry"]').count() === 1);
    check(`${width}: the internal request is under Technical details`, /503/.test(await page.locator(`${popup} details`).evaluate((e) => e.textContent)));
    const inside = await popupContained(page);
    check(`${width}: nothing sticks out of the popover (failed)`, inside.ok, inside.why);
    await shot(page, `j-failed-${width}`);
    await page.keyboard.press("Escape");
    check(`${width}: the page still works: its Files list is there`, await page.locator('[data-testid="files-current"]').count() === 1 && (await text(page, '[data-testid="website-domain"]')) === "alpha.example.com");
    check(`${width}: no page overflow (failed)`, await noOverflow(page));
    await ctx.close();
  }
}

console.log("\n== Admin viewing as a customer, 1440 px ==");
{
  const { ctx, page, state } = await open(1440, who.viewAs, [bakery, craft], `/websites/sites/${B}`);
  await page.click(switcher); await page.locator(popup).waitFor(); await page.waitForTimeout(300);
  const rows = await options(page);
  check("viewAs: the customer's other website is listed", rows.length === 1 && rows[0].startsWith("craft.example.org"), rows.join(" | "));
  check("viewAs: the customer logins were not read", !state.requests.some((r) => r.startsWith("GET /api/v1/session/customers")));
  await ctx.close();
}

await browser.close();
console.log(`\nErrors in the page: ${errors.length ? errors.join("\n  ") : "none"}`);
console.log(`\nTOTAL  PASS ${pass}  FAIL ${fail}`);
process.exit(fail || errors.length ? 1 : 0);
