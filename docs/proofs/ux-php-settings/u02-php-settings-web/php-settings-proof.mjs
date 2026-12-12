// Browser proof for unit u02-php-settings-web (batch ux-php-settings): a
// website's PHP settings on its Settings tab, as an admin who changes them,
// a customer who reads them, and an admin viewing as that customer, at
// 1440 px and 390 px (touch).
//
//   L. the list: moved, panel and default values, a locked one, the other moved settings
//   E. editing and saving: "Use PHP's default", the POST body, the new values, the live region
//   C. each field's own check in the browser: nothing is sent
//   V. the server refuses two values (422): each message by its row, focus on the first
//   S. the page was stale (409): the page reads the website again and says so
//   U. the server is not available (503)
//   K. keyboard order and focus
//   R. right to left at 390 px
//   N. a customer opens another customer's website (404)
//
// Stand-in API answers only, in the browser (page.route), in the shape of
// the batch contract (contract.md, "Panel API"). The server unit is built
// at the same time, so no Go handler answered here. No panel server,
// account service or dev VM. Nothing here is a secret: the CSRF value is
// 43 letters "c", names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node php-settings-proof.mjs <origin> <out-dir> <worktree>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, tree] = process.argv.slice(2);
if (!origin || !outDir || !tree) { console.error("usage: node php-settings-proof.mjs <origin> <out-dir> <worktree>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

// ---- The route table ---------------------------------------------------------------

const routes = JSON.parse(readFileSync(join(tree, "web/src/lib/customer-routes.json"), "utf8"));
const phpRead = "GET /api/v1/websites/sites/{account_id}/php-settings";
const phpSave = "POST /api/v1/websites/sites/{account_id}/php-settings";
// The server unit adds these two to the table; the stand-in has them as the contract says.
const table = { ...routes, [phpRead]: "ownWebsite", [phpSave]: "adminOnly" };
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((r) => customerMay(table[r]));
const patterns = Object.keys(table).filter((k) => k.includes(" ")).map((k) => {
  const [method, path] = k.split(" ");
  return { key: k, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data ------------------------------------------------------------------

const now = new Date();
const at = (hours) => new Date(now.getTime() + hours * 3600 * 1000).toISOString();
const gib = 1024 ** 3;
const id = "a".repeat(32);
const otherId = "b".repeat(32);
const domain = "bakery.example.com";
const site = (revision, state = "active") => ({
  account_id: id, username: "bakery", domain, kind: "wordpress", state,
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: at(-24 * 36), revision, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 512, cpu_percent: 100 },
  usage: { disk_used_bytes: 2 * gib, disk_limit_bytes: 5 * gib, traffic_month: now.toISOString().slice(0, 7), traffic_bytes: gib, traffic_complete: true },
  aliases: [{ name: `www.${domain}`, https: "on" }], redirect_count: 0,
  php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [],
});
const six = ["memory_limit", "upload_max_filesize", "post_max_size", "max_execution_time", "max_input_time", "max_input_vars"];
// What the move brought: max_execution_time and max_input_vars locked (php_admin_value).
const moved = [
  { name: "display_errors", value: "off", locked: false },
  { name: "max_execution_time", value: "120", locked: true },
  { name: "max_input_time", value: "-1", locked: false },
  { name: "max_input_vars", value: "2000", locked: true },
  { name: "memory_limit", value: "1024M", locked: false },
  { name: "session.gc_maxlifetime", value: "1440", locked: true },
];
const memoryMax = "512M";
const mib = (v) => { const m = /^(\d+)([KMG])$/i.exec(v); return m ? Number(m[1]) * { k: 1 / 1024, m: 1, g: 1024 }[m[2].toLowerCase()] : NaN; };
// The server's merge (contract, "Rendering"): the move's settings, each
// panel setting replacing the move's one of the same name; a locked moved
// setting stays locked; memory_limit capped at the website's memory.
function view(revision, panel) {
  const byName = new Map(moved.map((s) => [s.name, { ...s, source: "move" }]));
  for (const p of panel) byName.set(p.name, { name: p.name, value: p.value, source: "panel", locked: byName.get(p.name)?.locked ?? false });
  const ml = byName.get("memory_limit");
  if (ml && mib(ml.value) > mib(memoryMax)) ml.value = memoryMax;
  const settings = [...byName.values()].sort((a, b) => a.name < b.name ? -1 : 1).map(({ name, value, source, locked }) => ({ name, value, source, locked }));
  return { account_id: id, revision, memory_limit_max: memoryMax, editable: [...six], settings };
}
const startPanel = [{ name: "memory_limit", value: "256M" }, { name: "max_input_vars", value: "5000" }];

const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const sessions = {
  admin: session({ username: "admin", role: "admin" }),
  customer: session({ username: "bakery", role: "customer", routes: customerRoutes }),
  "admin-as-customer": session({ username: "admin", role: "admin", view_as: "bakery", routes: customerRoutes }),
};
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };
const notFound = { title: "Not Found", status: 404, detail: "That website was not found. It may have been removed, or it was not made with New website." };
const stale = "This website changed after the page loaded it, so nothing changed. Reload the page, check the website, then try again.";
const noAnswer = "The server did not answer, so the panel cannot tell whether the change was made. Reload the page to see the website as it is now.";

function world(role, hostName) {
  return { role, who: sessions[role], hostName, requests: [], posts: [], refused: [], unanswered: [], revision: 8, panel: [...startPanel], mode: "ok" };
}

async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    w.requests.push({ method, path, t: Date.now() });
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, body) => json(status, body, "application/problem+json");
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: false, detail: "Passkeys work at the panel's name over HTTPS." });
    if (method === "POST" && path.endsWith("/php-settings")) w.posts.push({ path, body: request.postDataJSON(), csrf: request.headers()["x-csrf-token"] });
    if (w.who.role === "customer" || w.who.view_as) {
      if (!customerMay(name ? table[name] : undefined)) { w.refused.push(`${method} ${path}`); return problem(403, refusal); }
    }
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, { name: w.hostName ?? "", email: w.hostName ? "help@example.com" : "", phone: "", url: "", revision: w.hostName ? 1 : 0 });
    if (path === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
    if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
    if (path === "/api/v1/session/customers" && method === "GET") return json(200, { items: [], capacity: 100 });
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [site(w.revision)] });
    // Another customer's website answers as a missing one (ownWebsite).
    if (path.startsWith(`/api/v1/websites/sites/${otherId}`)) return problem(404, notFound);
    const base = `/api/v1/websites/sites/${id}`;
    if (path === base && method === "GET") return json(200, site(w.revision));
    if (path === `${base}/usage`) return json(200, site(w.revision).usage);
    if (path === `${base}/backups` && method === "GET") return json(200, { configured: true, ready: true, domain, revision: 3, nightly_at: "02:30", timezone: "UTC", running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "" });
    if (path === `${base}/php-settings` && method === "GET") return json(200, view(w.revision, w.panel));
    if (path === `${base}/php-settings` && method === "POST") {
      const body = request.postDataJSON();
      const keys = Object.keys(body ?? {}).sort().join(",");
      if (keys !== "expected_revision,settings") return problem(422, { title: "Unprocessable Entity", status: 422, detail: "unexpected fields" });
      if (body.expected_revision !== w.revision) return problem(409, { title: "Conflict", status: 409, detail: stale, errors: [{ message: `account service: stale revision ${body.expected_revision}, have ${w.revision}` }] });
      if (w.mode === "409") {
        // Someone else saved meanwhile: the upload is 32M now, at revision 9.
        w.revision = 9; w.panel = [...startPanel, { name: "upload_max_filesize", value: "32M" }]; w.mode = "ok";
        return problem(409, { title: "Conflict", status: 409, detail: stale, errors: [{ message: "account service: stale revision 8, have 9" }] });
      }
      if (w.mode === "422") {
        const at = (n) => body.settings.findIndex((s) => s.name === n);
        // Listed in the reverse order of the rows: the panel must place them by index.
        return problem(422, { title: "Unprocessable Entity", status: 422, detail: "Two values are outside what this server allows, so nothing changed.", errors: [
          { location: `body.settings[${at("max_input_vars")}].value`, message: "max_input_vars must be from 100 to 100000, and at most 2000 on this server's PHP.", value: "100" },
          { location: `body.settings[${at("memory_limit")}].value`, message: "memory_limit must be from 32M to 512M (this website's memory).", value: "500M" },
        ] });
      }
      if (w.mode === "503") return problem(503, { title: "Service Unavailable", status: 503, detail: noAnswer, errors: [{ message: "account service: dial unix /run/sifruno/accounts.sock: connect: no such file or directory" }] });
      w.revision += 1; w.panel = body.settings.map((s) => ({ name: s.name, value: s.value }));
      return json(200, view(w.revision, w.panel));
    }
    if (!["/api/v1/server", "/api/v1/services"].includes(path)) w.unanswered.push(`${method} ${path}`);
    return json(404, { title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." });
  });
}

// ---- Checks ---------------------------------------------------------------------------

const checks = [];
const transcript = [];
const say = (line) => { console.log(line); transcript.push(line); };
const check = (label, ok, info = "") => { checks.push({ label, ok: Boolean(ok) }); say(`${ok ? "PASS" : "FAIL"}  ${label}${!ok && info ? ` (${info})` : ""}`); };
const tid = (name) => `[data-testid="${name}"]`;
const flat = (s) => (s ?? "").replace(/\s+/g, " ").trim();
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const overflowReport = (page) => page.evaluate(() => [...document.querySelectorAll("body *")].filter((el) => { const r = el.getBoundingClientRect(); return r.width > 0 && (r.right > innerWidth + 1 || r.left < -1); }).slice(0, 4).map((el) => `${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(el.getBoundingClientRect().left)}..${Math.round(el.getBoundingClientRect().right)}`));
const focused = (page) => page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? document.activeElement?.tagName.toLowerCase() ?? "");
const hostOf = (hostName) => hostName ? `${hostName} (your host)` : "your host";
const note = "PHP reads these settings from here. php_value lines in .htaccess and .user.ini files are ignored on this server.";
const labels = ["Memory per request", "Largest upload", "Largest form post", "Longest run time", "Longest input time", "Most form fields"];
const internalWords = /account service|\bbroker\b|journalctl|whoever runs this server/i;

async function rowsOf(page) {
  return page.locator(tid("php-setting-row")).evaluateAll((rows) => rows.map((r) => ({
    name: r.getAttribute("data-name"), source: r.getAttribute("data-source"), locked: r.getAttribute("data-locked"),
    label: r.querySelector("dt span span")?.textContent ?? "", code: r.querySelector("dt code")?.textContent ?? "",
    value: r.querySelector('[data-testid="php-setting-value"]')?.textContent ?? "", from: r.querySelector('[data-testid="php-setting-source"]')?.textContent ?? "",
    range: (r.querySelector('[data-testid="php-setting-range"]')?.textContent ?? "").replace(/\s+/g, " ").trim(), lock: r.querySelector('[data-testid="php-setting-lock"]')?.textContent ?? "",
  })));
}
async function readAlert(alert) {
  const what = flat(await alert.locator('[data-slot="alert-title"]').first().innerText().catch(() => ""));
  const lines = alert.locator('[data-slot="alert-description"] > div').first().locator(":scope > div");
  const why = flat(await lines.nth(0).innerText());
  const next = (await lines.count()) > 1 ? flat((await lines.nth(1).innerText()).replace(/^\s*Next step:/, "")) : "";
  return { what, why, next };
}
async function openTechnical(page, scope) {
  const summary = scope.locator("details > summary").first();
  await summary.focus();
  const onSummary = await page.evaluate(() => document.activeElement?.tagName === "SUMMARY");
  await page.keyboard.press("Enter");
  await page.waitForTimeout(150);
  const open = await scope.locator("details").first().evaluate((d) => d.open);
  const text = flat(await scope.locator("details > :not(summary)").first().innerText());
  return { onSummary, open, text };
}
// The touch targets in the section that are smaller than 44 px.
const smallTargets = (page) => page.locator(`${tid("php-settings")} :is(button, input, summary, a)`).evaluateAll((els) => els.filter((e) => { const r = e.getBoundingClientRect(); return r.width > 0 && r.height < 43.5; }).map((e) => `${e.getAttribute("data-testid") ?? e.tagName.toLowerCase()} ${Math.round(e.getBoundingClientRect().height)}px`));

const browser = await chromium.launch();
const report = [];
const widths = [1440, 390];

async function run(sc, role, width, body, options = {}) {
  // The customer's host has a name at 1440 px and none at 390 px, so both forms of the words are seen.
  const hostName = role !== "admin" && width === 1440 ? "Example Hosting" : undefined;
  const label = `${sc} ${role} ${width} px${options.rtl ? " rtl" : ""}${hostName ? " (host named)" : ""}`;
  const w = world(role, hostName);
  const touch = width < 600;
  const context = await browser.newContext({ viewport: { width, height: touch ? 844 : 900 }, deviceScaleFactor: 2, hasTouch: touch, isMobile: touch });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (error) => { errors.push(String(error)); say(`PAGE ERROR  ${String(error).slice(0, 300)}`); });
  await serve(page, w);
  // Scrolled to the top first, so the sticky bar sits at the top of the full-page picture.
  const shot = async (name) => { await page.evaluate(() => window.scrollTo(0, 0)); await page.waitForTimeout(100); return page.screenshot({ path: join(outDir, `${sc}-${role}-${width}${options.rtl ? "-rtl" : ""}-${name}.png`), fullPage: true }); };
  try {
    await body({ page, w, role, width, hostName, label, shot });
  } catch (error) {
    check(`${label}: the scenario ran`, false, String(error).slice(0, 400));
    await shot("FAILED").catch(() => {});
  }
  check(`${label}: no error in the page`, errors.length === 0, errors.join(" | ").slice(0, 300));
  if (w.unanswered.length) say(`      not answered by the stand-in (404): ${[...new Set(w.unanswered)].join(", ")}`);
  await context.close();
  return w;
}

async function openSettings(page, accountId = id) {
  await page.goto(`${origin}/websites/sites/${accountId}/settings`, { waitUntil: "domcontentloaded" });
  await page.waitForLoadState("networkidle", { timeout: 6000 }).catch(() => {});
}
async function section(page) {
  const s = page.locator(tid("php-settings")).first();
  await s.waitFor({ state: "visible", timeout: 15000 });
  await page.locator(tid("php-settings-list")).first().waitFor({ state: "visible", timeout: 15000 });
  return s;
}
async function openForm(page) {
  await page.locator(tid("change-php-settings")).click();
  await page.locator(tid("php-settings-form")).waitFor({ state: "visible", timeout: 5000 });
}
const input = (page, name) => page.locator(tid(`php-setting-input-${name}`));

// The list as each reader sees it at the start.
const startRows = [
  { name: "memory_limit", source: "panel", locked: "false", label: labels[0], value: "256M", from: "Set here", range: "Allowed: 32M to 512M (this website's memory)", lock: "" },
  { name: "upload_max_filesize", source: "default", locked: "false", label: labels[1], value: "", from: "PHP's default", range: "Allowed: 1M to 2G", lock: "" },
  { name: "post_max_size", source: "default", locked: "false", label: labels[2], value: "", from: "PHP's default", range: "Allowed: 1M to 2G", lock: "" },
  { name: "max_execution_time", source: "move", locked: "true", label: labels[3], value: "120 seconds", from: "From the move", range: "Allowed: 1 to 3600 seconds", lock: "Locked by the move: the website's own PHP code cannot change it with ini_set." },
  { name: "max_input_time", source: "move", locked: "false", label: labels[4], value: "-1 (no limit of its own)", from: "From the move", range: "Allowed: 1 to 3600 seconds", lock: "" },
  { name: "max_input_vars", source: "panel", locked: "true", label: labels[5], value: "5000", from: "Set here", range: "Allowed: 100 to 100000", lock: "Locked, as the move left it: the website's own PHP code cannot change it with ini_set." },
];

// ---- L. The list, for each reader -------------------------------------------------------
say("== L. the list: moved, panel and default values, a locked one, the other moved settings");
for (const role of ["admin", "customer", "admin-as-customer"]) for (const width of widths) await run("L", role, width, async ({ page, w, hostName, label, shot }) => {
  await openSettings(page);
  const s = await section(page);
  const rows = await rowsOf(page);
  check(`${label}: six rows in the table's order, each named in words with its PHP name`, JSON.stringify(rows.map((r) => [r.label, r.code])) === JSON.stringify(six.map((n, i) => [labels[i], n])), JSON.stringify(rows.map((r) => [r.label, r.code])));
  for (const expect of startRows) {
    const got = rows.find((r) => r.name === expect.name) ?? {};
    const same = ["source", "locked", "value", "from", "range", "lock"].every((k) => got[k] === expect[k]);
    check(`${label}: ${expect.name} shows ${expect.value || "no value"} · ${expect.from}${expect.lock ? " · locked" : ""}`, same, JSON.stringify(got));
  }
  const memory = rows.find((r) => r.name === "memory_limit");
  check(`${label}: the move's 1024M memory_limit is not shown (the panel's 256M replaces it)`, memory?.value === "256M");
  const others = await page.locator(tid("php-other-row")).evaluateAll((els) => els.map((e) => [e.getAttribute("data-name"), e.querySelector("dd bdi")?.textContent, e.getAttribute("data-locked")]));
  check(`${label}: the other moved settings are listed read-only`, JSON.stringify(others) === JSON.stringify([["display_errors", "off", "false"], ["session.gc_maxlifetime", "1440", "true"]]), JSON.stringify(others));
  const shownNote = flat(await page.locator(tid("php-settings-note")).innerText());
  check(`${label}: the note says PHP reads these from here and .htaccess and .user.ini lines are ignored`, shownNote === note, shownNote);
  const text = flat(await s.innerText());
  check(`${label}: nothing names an internal part`, !internalWords.test(text), internalWords.exec(text)?.[0]);
  if (role === "admin") {
    check(`${label}: the admin can open the form ("Change PHP settings")`, await page.locator(tid("change-php-settings")).isVisible());
    check(`${label}: the admin is not told about "your host"`, !/your host/i.test(text));
    check(`${label}: the section sits after the PHP version and before Limits`, await page.evaluate(() => {
      const order = ["site-actions", "php-settings", "site-limits"].map((t) => document.querySelector(`[data-testid="${t}"]`));
      return order.every(Boolean) && order[0].compareDocumentPosition(order[1]) & Node.DOCUMENT_POSITION_FOLLOWING && order[1].compareDocumentPosition(order[2]) & Node.DOCUMENT_POSITION_FOLLOWING;
    }));
  } else {
    const host = flat(await page.locator(tid("php-settings-host")).innerText());
    check(`${label}: says only the host can change these, by its name`, host === `Only ${hostOf(hostName)} can change these.`, host);
    check(`${label}: no form, no Save and no Change button`, (await page.locator(`${tid("php-settings-form")}, ${tid("save-php-settings")}, ${tid("change-php-settings")}`).count()) === 0);
    check(`${label}: no control at all in the section`, (await s.locator("button, input, select, textarea").count()) === 0);
    check(`${label}: the Settings tab still says who changes the rest`, (await page.locator(tid("site-settings-none")).count()) === 1);
    check(`${label}: the read-only view sent no POST`, w.posts.length === 0 && !w.requests.some((r) => r.method === "POST"), JSON.stringify(w.requests.filter((r) => r.method === "POST")));
    check(`${label}: the page made no request the route table refuses`, w.refused.length === 0, w.refused.join(", "));
    check(`${label}: the PHP settings were read with the customer's own route`, w.requests.some((r) => r.method === "GET" && r.path === `/api/v1/websites/sites/${id}/php-settings`));
  }
  check(`${label}: no sideways scroll`, await noOverflow(page), (await overflowReport(page)).join("; "));
  if (width < 600 && role === "admin") {
    const small = await smallTargets(page);
    check(`${label}: every control in the section is a 44 px touch target`, small.length === 0, small.join(", "));
  }
  report.push({ scenario: "L", role, width, rows, others });
  await shot("list");
});

// ---- E. Editing and saving ------------------------------------------------------------------
say("== E. editing and saving: Use PHP's default, the POST body, the new values, the live region");
for (const width of widths) await run("E", "admin", width, async ({ page, w, label, shot }) => {
  await openSettings(page);
  await section(page);
  await openForm(page);
  check(`${label}: opening the form puts focus on the first field`, await focused(page) === "php-setting-input-memory_limit", await focused(page));
  const values = await page.locator(tid("php-settings-form")).locator("input").evaluateAll((els) => els.map((e) => e.value));
  check(`${label}: the form opens with the panel's values and the rest empty`, JSON.stringify(values) === JSON.stringify(["256M", "", "", "", "", "5000"]), JSON.stringify(values));
  const hint = flat(await page.locator(`${tid("php-setting-field")}[data-name="max_execution_time"] [data-slot="field-description"]`).innerText());
  check(`${label}: a moved row says its value and that empty keeps it`, hint.endsWith("Now 120 seconds, from the move. Leave it empty to keep that."), hint);
  check(`${label}: "Use PHP's default" is offered only on the rows the panel set`, JSON.stringify(await page.locator('[data-testid^="php-setting-default-"]').evaluateAll((els) => els.map((e) => e.getAttribute("data-testid")))) === JSON.stringify(["php-setting-default-memory_limit", "php-setting-default-max_input_vars"]));
  if (width < 600) {
    const small = await smallTargets(page);
    check(`${label}: every input and button in the form is a 44 px touch target`, small.length === 0, small.join(", "));
  }
  await shot("form");
  await input(page, "memory_limit").fill("384m");
  await input(page, "upload_max_filesize").fill("64M");
  await input(page, "post_max_size").fill("128M");
  await page.locator(tid("php-setting-default-max_input_vars")).click();
  check(`${label}: "Use PHP's default" empties the field and moves focus to it`, (await input(page, "max_input_vars").inputValue()) === "" && await focused(page) === "php-setting-input-max_input_vars");
  check(`${label}: the cleared row says what happens once saved`, /^.*Empty: once saved, the website uses the move's value if it brought one, else PHP's default\.$/.test(flat(await page.locator(`${tid("php-setting-field")}[data-name="max_input_vars"] [data-slot="field-description"]`).innerText())));
  await page.waitForTimeout(700);
  const cleared = flat(await page.locator(tid("website-announcer")).innerText());
  check(`${label}: the page's live region says the field was cleared`, cleared === "Most form fields cleared. It takes effect when you save.", cleared);
  check(`${label}: nothing was sent while editing`, w.posts.length === 0);
  await page.locator(tid("save-php-settings")).click();
  await page.locator(tid("php-settings-form")).waitFor({ state: "detached", timeout: 15000 });
  const sent = w.posts[0];
  check(`${label}: the POST body is exactly the contract's: the whole set and the revision`, JSON.stringify(sent?.body) === JSON.stringify({ settings: [{ name: "memory_limit", value: "384M" }, { name: "upload_max_filesize", value: "64M" }, { name: "post_max_size", value: "128M" }], expected_revision: 8 }), JSON.stringify(sent?.body));
  check(`${label}: the POST carries the session's CSRF token`, sent?.csrf === csrf);
  say(`      POST body: ${JSON.stringify(sent?.body)}`);
  await page.waitForTimeout(800);
  const rows = await rowsOf(page);
  const pick = (n) => rows.find((r) => r.name === n) ?? {};
  check(`${label}: the list shows the new values, set here`, pick("memory_limit").value === "384M" && pick("upload_max_filesize").value === "64M" && pick("post_max_size").value === "128M" && ["memory_limit", "upload_max_filesize", "post_max_size"].every((n) => pick(n).from === "Set here"), JSON.stringify(rows.map((r) => [r.name, r.value, r.from])));
  check(`${label}: the cleared row is back to the move's locked value`, pick("max_input_vars").value === "2000" && pick("max_input_vars").from === "From the move" && pick("max_input_vars").locked === "true", JSON.stringify(pick("max_input_vars")));
  const sentence = `Saved the PHP settings of ${domain}: memory per request 384M, largest upload 64M, largest form post 128M.`;
  const outcome = flat(await page.locator(tid("php-settings-outcome")).innerText());
  const live = flat(await page.locator(tid("website-announcer")).innerText());
  check(`${label}: the outcome is shown under the heading`, outcome === sentence, outcome);
  check(`${label}: the page's live region announces it`, live === sentence, live);
  check(`${label}: focus is on the section's heading`, await page.evaluate(() => document.activeElement?.tagName === "H2" && document.activeElement?.textContent === "PHP settings"));
  check(`${label}: the section now holds the new revision`, (await page.locator(tid("php-settings")).getAttribute("data-revision")) === "9");
  check(`${label}: no sideways scroll`, await noOverflow(page), (await overflowReport(page)).join("; "));
  report.push({ scenario: "E", width, body: sent?.body, outcome, live });
  await shot("saved");
});

// ---- C. Each field's own check ------------------------------------------------------------------
say("== C. each field's own check in the browser: nothing is sent");
const bad = [
  { name: "memory_limit", fill: { memory_limit: "1G" }, error: "Memory per request must be from 32M to 512M (this website's memory)." },
  { name: "upload_max_filesize", fill: { upload_max_filesize: "64MB" }, error: "Write a size as a number of up to 5 digits, then K, M or G, such as 64M. Largest upload can be 1M to 2G." },
  { name: "post_max_size", fill: { upload_max_filesize: "64M", post_max_size: "32M" }, error: "Largest form post must be at least the largest upload (64M): an upload travels inside a form post." },
  { name: "max_execution_time", fill: { max_execution_time: "0" }, error: "Write whole seconds in digits only, such as 120: no unit, no 0 and no -1. Longest run time can be 1 to 3600 seconds." },
  { name: "max_input_time", fill: { max_input_time: "3601" }, error: "Longest input time must be from 1 to 3600 seconds." },
  { name: "max_input_vars", fill: { max_input_vars: "99" }, error: "Most form fields must be from 100 to 100000." },
];
for (const width of widths) await run("C", "admin", width, async ({ page, w, label, shot }) => {
  await openSettings(page);
  await section(page);
  for (const b of bad) {
    await openForm(page);
    for (const [name, value] of Object.entries(b.fill)) await input(page, name).fill(value);
    await page.locator(tid("save-php-settings")).click();
    await page.waitForTimeout(250);
    const error = flat(await page.locator(tid(`php-setting-error-${b.name}`)).innerText().catch(() => ""));
    const field = input(page, b.name);
    const describedBy = (await field.getAttribute("aria-describedby")) ?? "";
    const errorId = await page.locator(tid(`php-setting-error-${b.name}`)).getAttribute("id").catch(() => "");
    check(`${label}: ${b.name}: the message is by its row`, error === b.error, error);
    check(`${label}: ${b.name}: the field is marked invalid and points at the message`, (await field.getAttribute("aria-invalid")) === "true" && Boolean(errorId) && describedBy.split(" ").includes(errorId));
    check(`${label}: ${b.name}: focus moved to the field`, await focused(page) === `php-setting-input-${b.name}`, await focused(page));
    check(`${label}: ${b.name}: nothing was sent`, w.posts.length === 0);
    if (b.name === "post_max_size") { await shot("post-below-upload"); check(`${label}: no sideways scroll with a message shown`, await noOverflow(page), (await overflowReport(page)).join("; ")); }
    await page.locator(tid("cancel-php-settings")).click();
  }
  // All at once: the first row in order takes focus.
  await openForm(page);
  const allWrong = { memory_limit: "1G", upload_max_filesize: "64MB", post_max_size: "0M", max_execution_time: "0", max_input_time: "3601", max_input_vars: "99" };
  for (const [name, value] of Object.entries(allWrong)) await input(page, name).fill(value);
  await page.locator(tid("save-php-settings")).click();
  await page.waitForTimeout(250);
  const shown = await page.locator('[data-testid^="php-setting-error-"]').evaluateAll((els) => els.map((e) => e.getAttribute("data-testid").replace("php-setting-error-", "")));
  check(`${label}: all six wrong at once: each row has its message`, JSON.stringify(shown) === JSON.stringify(six), JSON.stringify(shown));
  check(`${label}: all six wrong at once: focus on the first`, await focused(page) === "php-setting-input-memory_limit");
  check(`${label}: still nothing sent`, w.posts.length === 0);
  check(`${label}: no sideways scroll`, await noOverflow(page), (await overflowReport(page)).join("; "));
  await shot("all-wrong");
  await page.locator(tid("cancel-php-settings")).click();
  // Leaving a field with the keyboard still shows its message at once.
  await openForm(page);
  await input(page, "max_input_vars").fill("99");
  await page.keyboard.press("Tab");
  await page.waitForTimeout(150);
  const onLeave = flat(await page.locator(tid("php-setting-error-max_input_vars")).innerText().catch(() => ""));
  check(`${label}: leaving a wrong field with Tab shows its message`, onLeave === "Most form fields must be from 100 to 100000.", onLeave);
  check(`${label}: and still nothing sent`, w.posts.length === 0);
  await page.locator(tid("cancel-php-settings")).click();
});

// ---- V. The server refuses two values (422) ------------------------------------------------
say("== V. the server refuses two values (422)");
for (const width of widths) await run("V", "admin", width, async ({ page, w, label, shot }) => {
  w.mode = "422";
  await openSettings(page);
  await section(page);
  await openForm(page);
  await input(page, "memory_limit").fill("500M");
  await input(page, "max_input_vars").fill("100");
  await page.locator(tid("save-php-settings")).click();
  const alert = page.locator(tid("php-settings-problem")).first();
  await alert.waitFor({ state: "visible", timeout: 15000 });
  await page.waitForTimeout(200);
  check(`${label}: the body sent memory_limit first and max_input_vars second`, JSON.stringify(w.posts[0]?.body) === JSON.stringify({ settings: [{ name: "memory_limit", value: "500M" }, { name: "max_input_vars", value: "100" }], expected_revision: 8 }), JSON.stringify(w.posts[0]?.body));
  const byRow = {};
  for (const n of six) byRow[n] = flat(await page.locator(tid(`php-setting-error-${n}`)).innerText().catch(() => ""));
  check(`${label}: memory_limit's message is by its row`, byRow.memory_limit === "memory_limit must be from 32M to 512M (this website's memory).", byRow.memory_limit);
  check(`${label}: max_input_vars's message is by its row`, byRow.max_input_vars === "max_input_vars must be from 100 to 100000, and at most 2000 on this server's PHP.", byRow.max_input_vars);
  check(`${label}: no other row is marked`, six.filter((n) => byRow[n]).join(",") === "memory_limit,max_input_vars", JSON.stringify(byRow));
  check(`${label}: focus moved to the first refused row`, await focused(page) === "php-setting-input-memory_limit", await focused(page));
  const a = await readAlert(alert);
  check(`${label}: the alert says what happened, why and what next`, a.what === "The PHP settings were not changed." && a.why === "Two values are outside what this server allows, so nothing changed." && a.next === "Change the values marked below, then save again.", JSON.stringify(a));
  check(`${label}: the form stays open with what was typed`, (await input(page, "memory_limit").inputValue()) === "500M");
  await shot("refused-both");
  // Correcting a row takes its message away.
  await input(page, "memory_limit").fill("480M");
  check(`${label}: editing a refused row clears its message`, (await page.locator(tid("php-setting-error-memory_limit")).count()) === 0);
  check(`${label}: no sideways scroll`, await noOverflow(page), (await overflowReport(page)).join("; "));
  report.push({ scenario: "V", width, byRow, alert: a });
  await shot("refused-one-corrected");
});

// ---- S. A stale page (409) -------------------------------------------------------------------
say("== S. the page was stale (409): it reads the website again and says so");
for (const width of widths) await run("S", "admin", width, async ({ page, w, label, shot }) => {
  w.mode = "409";
  await openSettings(page);
  await section(page);
  await openForm(page);
  await input(page, "upload_max_filesize").fill("16M");
  const before = w.requests.length;
  await page.locator(tid("save-php-settings")).click();
  const alert = page.locator(tid("php-settings-problem")).first();
  await alert.waitFor({ state: "visible", timeout: 15000 });
  await page.waitForTimeout(800);
  const a = await readAlert(alert);
  check(`${label}: says nothing changed and why`, a.what === "The PHP settings were not changed." && a.why === stale, JSON.stringify(a));
  check(`${label}: says the page read the website again`, a.next === "The page has read the website again and shows it as it is now. Check the values, then change them again if you still want to.", a.next);
  const after = w.requests.slice(before).map((r) => `${r.method} ${r.path}`);
  check(`${label}: after the 409 the page read the PHP settings and the website again`, after.includes(`GET /api/v1/websites/sites/${id}/php-settings`) && after.includes(`GET /api/v1/websites/sites/${id}`), after.join(", "));
  check(`${label}: the form closed`, (await page.locator(tid("php-settings-form")).count()) === 0);
  const rows = await rowsOf(page);
  const upload = rows.find((r) => r.name === "upload_max_filesize");
  check(`${label}: the list shows the website as it is now (32M set here, revision 9)`, upload?.value === "32M" && upload?.from === "Set here" && (await page.locator(tid("php-settings")).getAttribute("data-revision")) === "9", JSON.stringify(upload));
  check(`${label}: focus is on the section's heading`, await page.evaluate(() => document.activeElement?.tagName === "H2" && document.activeElement?.textContent === "PHP settings"));
  const t = await openTechnical(page, alert);
  check(`${label}: Technical details open from the keyboard and hold the request and the server's own words`, t.onSummary && t.open && t.text.includes("returned HTTP 409") && t.text.includes("account service: stale revision 8, have 9") && t.text.includes("expected revision 8"), t.text);
  check(`${label}: no sideways scroll`, await noOverflow(page), (await overflowReport(page)).join("; "));
  await shot("stale");
  // Trying again now sends the new revision and works.
  await openForm(page);
  await input(page, "upload_max_filesize").fill("16M");
  await page.locator(tid("save-php-settings")).click();
  await page.locator(tid("php-settings-form")).waitFor({ state: "detached", timeout: 15000 });
  check(`${label}: the second try sends revision 9 and is saved`, w.posts[1]?.body.expected_revision === 9 && w.revision === 10, JSON.stringify(w.posts[1]?.body));
  report.push({ scenario: "S", width, alert: a, technical: t.text, retried: w.posts[1]?.body });
});

// ---- U. The server is not available (503) -------------------------------------------------------
say("== U. the server is not available (503)");
for (const width of widths) await run("U", "admin", width, async ({ page, w, label, shot }) => {
  w.mode = "503";
  await openSettings(page);
  await section(page);
  await openForm(page);
  await input(page, "max_input_time").fill("60");
  await page.locator(tid("save-php-settings")).click();
  const alert = page.locator(tid("php-settings-problem")).first();
  await alert.waitFor({ state: "visible", timeout: 15000 });
  const a = await readAlert(alert);
  check(`${label}: says nothing is confirmed, why, and the admin's next step`, a.what === "The PHP settings were not changed." && a.why === noAnswer && a.next === "Reload the page to see the website as it is now before you try again. If it keeps failing, check the Sifruno services on this server.", JSON.stringify(a));
  check(`${label}: the form keeps what was typed`, (await input(page, "max_input_time").inputValue()) === "60");
  const shown = flat(await alert.innerText());
  check(`${label}: no internal name above Technical details`, !/account service|accounts\.sock/.test(shown.replace(/Technical details.*$/, "")), shown);
  const t = await openTechnical(page, alert);
  check(`${label}: Technical details hold the request and the server's words`, t.onSummary && t.open && t.text.includes("returned HTTP 503") && t.text.includes("account service: dial unix"), t.text);
  check(`${label}: no sideways scroll with Technical details open`, await noOverflow(page), (await overflowReport(page)).join("; "));
  await shot("unavailable");
  const before = w.requests.length;
  await alert.getByRole("button", { name: "Reload this website" }).click();
  await page.waitForTimeout(800);
  const after = w.requests.slice(before).map((r) => `${r.method} ${r.path}`);
  check(`${label}: "Reload this website" closes the form and reads again`, (await page.locator(tid("php-settings-form")).count()) === 0 && after.includes(`GET /api/v1/websites/sites/${id}/php-settings`), after.join(", "));
  report.push({ scenario: "U", width, alert: a, technical: t.text });
});

// ---- K. Keyboard order and focus -------------------------------------------------------------------
say("== K. keyboard order and focus");
for (const width of widths) await run("K", "admin", width, async ({ page, label, shot }) => {
  await openSettings(page);
  await section(page);
  const open = page.locator(tid("change-php-settings"));
  await open.focus();
  await page.keyboard.press("Enter");
  await page.locator(tid("php-settings-form")).waitFor({ state: "visible", timeout: 5000 });
  const order = [await focused(page)];
  for (let i = 0; i < 9; i++) { await page.keyboard.press("Tab"); order.push(await focused(page)); }
  const expected = ["php-setting-input-memory_limit", "php-setting-default-memory_limit", "php-setting-input-upload_max_filesize", "php-setting-input-post_max_size", "php-setting-input-max_execution_time", "php-setting-input-max_input_time", "php-setting-input-max_input_vars", "php-setting-default-max_input_vars", "save-php-settings", "cancel-php-settings"];
  check(`${label}: Tab goes through the rows in order, then Save, then Cancel`, JSON.stringify(order) === JSON.stringify(expected), order.join(" > "));
  say(`      Tab order: ${order.join(" > ")}`);
  const ring = await page.evaluate(() => { const s = getComputedStyle(document.activeElement); return `${s.outlineStyle} ${s.outlineWidth}`; });
  check(`${label}: the focused control shows the focus outline`, /solid 2px/.test(ring), ring);
  await page.keyboard.press("Enter");
  await page.waitForTimeout(200);
  check(`${label}: Cancel by keyboard closes the form and gives focus back to "Change PHP settings"`, (await page.locator(tid("php-settings-form")).count()) === 0 && await focused(page) === "change-php-settings", await focused(page));
  // Enter in a field saves (the form's submit), and a wrong value keeps focus there.
  await page.keyboard.press("Enter");
  await page.locator(tid("php-settings-form")).waitFor({ state: "visible", timeout: 5000 });
  await page.keyboard.type("9");
  await page.keyboard.press("Enter");
  await page.waitForTimeout(250);
  check(`${label}: Enter in a field submits, and the field's message is read with it`, await focused(page) === "php-setting-input-memory_limit" && (await page.locator(tid("php-setting-error-memory_limit")).count()) === 1);
  await shot("keyboard");
  report.push({ scenario: "K", width, order });
});

// ---- R. Right to left at 390 px --------------------------------------------------------------------
say("== R. right to left at 390 px");
for (const role of ["admin", "customer"]) await run("R", role, 390, async ({ page, label, shot }) => {
  await openSettings(page);
  const s = await section(page);
  await page.evaluate(() => document.documentElement.setAttribute("dir", "rtl"));
  await page.waitForTimeout(200);
  const layout = await s.evaluate((el) => {
    const box = el.getBoundingClientRect();
    const h3 = el.querySelector("h3").getBoundingClientRect();
    const dt = el.querySelector('[data-testid="php-setting-row"] dt').getBoundingClientRect();
    return { direction: getComputedStyle(el).direction, headingGapEnd: Math.round(box.right - h3.right), headingGapStart: Math.round(h3.left - box.left), dtGapEnd: Math.round(box.right - dt.right) };
  });
  check(`${label}: the section reads right to left, the heading and labels starting at the right`, layout.direction === "rtl" && layout.headingGapEnd <= 25 && layout.dtGapEnd <= 25, JSON.stringify(layout));
  check(`${label}: no sideways scroll`, await noOverflow(page), (await overflowReport(page)).join("; "));
  const value = await page.locator(`${tid("php-setting-row")}[data-name="memory_limit"] ${tid("php-setting-value")}`).innerText();
  check(`${label}: a value stays whole ("256M")`, value === "256M", value);
  await shot("list");
  if (role === "admin") {
    await openForm(page);
    await input(page, "upload_max_filesize").fill("64MB");
    await page.locator(tid("save-php-settings")).click();
    await page.waitForTimeout(250);
    const field = await page.locator(`${tid("php-setting-field")}[data-name="upload_max_filesize"]`).evaluate((el) => { const box = el.closest("form").getBoundingClientRect(); const label = el.querySelector("label").getBoundingClientRect(); return Math.round(box.right - label.right); });
    check(`${label}: in the form, labels start at the right`, field <= 4, `${field}px from the end`);
    check(`${label}: no sideways scroll with the form and a message`, await noOverflow(page), (await overflowReport(page)).join("; "));
    await shot("form");
  }
}, { rtl: true });

// ---- N. Another customer's website (404) ------------------------------------------------------------
say("== N. a customer opens another customer's website (404)");
for (const width of widths) await run("N", "customer", width, async ({ page, w, label, shot }) => {
  await openSettings(page, otherId);
  const alert = page.locator(tid("websites-problem")).first();
  await alert.waitFor({ state: "visible", timeout: 15000 });
  const a = await readAlert(alert);
  check(`${label}: the page says the website could not be loaded, as for a missing one`, a.what === "This website could not be loaded." && a.why.startsWith("That website was not found."), JSON.stringify(a));
  check(`${label}: no PHP settings and no form are shown`, (await page.locator(`${tid("php-settings")}, ${tid("php-settings-form")}`).count()) === 0);
  check(`${label}: nothing was sent to change anything`, w.posts.length === 0 && !w.requests.some((r) => r.method === "POST"));
  check(`${label}: no request the route table refuses`, w.refused.length === 0, w.refused.join(", "));
  check(`${label}: no sideways scroll`, await noOverflow(page), (await overflowReport(page)).join("; "));
  report.push({ scenario: "N", width, alert: a });
  await shot("not-found");
});

await browser.close();

const passed = checks.filter((c) => c.ok).length;
const failed = checks.length - passed;
say(`\n${passed}/${checks.length} checks passed; PASS ${passed}, FAIL ${failed}`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "report.json"), `${JSON.stringify({ checks, report }, null, 2)}\n`);
process.exit(failed === 0 ? 0 : 1);
