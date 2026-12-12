// Root proof for batch ux-php-settings after both units are merged: the
// panel built from claude/ux-php-settings, fed the answers the real panel
// handler gave (captured by the server unit with api.New and the unit
// tests' fake account service), and the Limits form's lost click.
//
//   G. the admin's list from the real GET answer
//   B. the browser's own check of the two values the server refused (422)
//   P. a save whose request matches the real POST, answered with the real 200
//   C. the website's customer reads the real customer GET answer; no form
//   N. a customer opens another customer's website: the real 404 body
//   L. Limits: pressing Cancel and "Use the defaults" with the mouse while
//      an empty field has focus (the click must land)
//
// The answers' bodies are served as captured; only the transport is a
// stand-in (page.route). No panel server or account service ran here.
// Nothing here is a secret: the CSRF value is 43 letters "c".
//
//   NODE_PATH=/opt/node22/lib/node_modules node integrated-proof.mjs <origin> <out-dir> <worktree> <answers-dir> [L-only-control]
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, tree, answersDir, mode] = process.argv.slice(2);
if (!origin || !outDir || !tree || !answersDir) { console.error("usage: node integrated-proof.mjs <origin> <out-dir> <worktree> <answers-dir> [control]"); process.exit(2); }
const control = mode === "control";
mkdirSync(outDir, { recursive: true });

const answer = (name) => JSON.parse(readFileSync(join(answersDir, name), "utf8"));
const realGet = answer("get-move-and-panel.json");
const realPost200 = answer("post-200.json");
const real422 = answer("post-422-two-bad-entries.json");
const realCustomerGet = answer("get-200-customer-own.json");
const real404 = answer("get-404-other-customers-website.json");

const routes = JSON.parse(readFileSync(join(tree, "web/src/lib/customer-routes.json"), "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(routes).filter((r) => customerMay(routes[r]));
const patterns = Object.keys(routes).filter((k) => k.includes(" ")).map((k) => {
  const [method, path] = k.split(" ");
  return { key: k, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

const now = new Date();
const at = (hours) => new Date(now.getTime() + hours * 3600 * 1000).toISOString();
const gib = 1024 ** 3;
const id = realGet.body.account_id;
const otherId = "b".repeat(32);
const domain = "bakery.example.com";
const site = (revision) => ({
  account_id: id, username: "bakery", domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: at(-24 * 36), revision, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 512, cpu_percent: 100 },
  usage: { disk_used_bytes: 2 * gib, disk_limit_bytes: 5 * gib, traffic_month: now.toISOString().slice(0, 7), traffic_bytes: gib, traffic_complete: true },
  aliases: [{ name: `www.${domain}`, https: "on" }], redirect_count: 0,
  php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [],
});
const strip = (body) => { const { $schema, ...rest } = body; return rest; };

const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const sessions = {
  admin: session({ username: "admin", role: "admin" }),
  customer: session({ username: "bakery", role: "customer", routes: customerRoutes }),
};
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };

function world(role) {
  return { role, who: sessions[role], requests: [], posts: [], refused: [], unanswered: [], revision: realGet.body.revision, phpGet: realGet.body, phpPost: undefined };
}

async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    w.requests.push({ method, path });
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, body) => json(status, body, "application/problem+json");
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: false, detail: "Passkeys work at the panel's name over HTTPS." });
    if (method === "POST" && path.endsWith("/php-settings")) w.posts.push({ path, body: request.postDataJSON(), csrf: request.headers()["x-csrf-token"] });
    if (method === "POST" && path.includes("/limits")) w.posts.push({ path, body: request.postDataJSON() });
    if (w.who.role === "customer" && !customerMay(name ? routes[name] : undefined)) { w.refused.push(`${method} ${path}`); return problem(403, refusal); }
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, { name: "", email: "", phone: "", url: "", revision: 0 });
    if (path === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
    if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
    if (path === "/api/v1/session/customers" && method === "GET") return json(200, { items: [], capacity: 100 });
    if (path === "/api/v1/accounts" && method === "GET") return json(200, { items: [{ id, plan: "standard", revision: w.revision }] });
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [site(w.revision)] });
    // The real answer for another customer's website, byte for byte the server's body.
    if (path.startsWith(`/api/v1/websites/sites/${otherId}`)) return problem(404, real404.body);
    const base = `/api/v1/websites/sites/${id}`;
    if (path === base && method === "GET") return json(200, site(w.revision));
    if (path === `${base}/usage`) return json(200, site(w.revision).usage);
    if (path === `${base}/backups` && method === "GET") return json(200, { configured: true, ready: true, domain, revision: 3, nightly_at: "02:30", timezone: "UTC", running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "" });
    if (path === `${base}/php-settings` && method === "GET") return json(200, w.phpGet);
    if (path === `${base}/php-settings` && method === "POST") {
      if (!w.phpPost) return problem(500, { title: "Internal Server Error", status: 500, detail: "The proof did not expect this POST." });
      const [status, body] = w.phpPost;
      if (status === 200) { w.revision = body.revision; w.phpGet = body; }
      return json(status, body, status === 200 ? "application/json" : "application/problem+json");
    }
    if (!["/api/v1/server", "/api/v1/services"].includes(path)) w.unanswered.push(`${method} ${path}`);
    return json(404, { title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." });
  });
}

const checks = [];
const transcript = [];
const say = (line) => { console.log(line); transcript.push(line); };
const check = (label, ok, info = "") => { checks.push({ label, ok: Boolean(ok) }); say(`${ok ? "PASS" : "FAIL"}  ${label}${!ok && info ? ` (${info})` : ""}`); };
const tid = (name) => `[data-testid="${name}"]`;
const flat = (s) => (s ?? "").replace(/\s+/g, " ").trim();
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);

async function rowsOf(page) {
  return page.locator(tid("php-setting-row")).evaluateAll((rows) => rows.map((r) => ({
    name: r.getAttribute("data-name"), source: r.getAttribute("data-source"), locked: r.getAttribute("data-locked"),
    value: r.querySelector('[data-testid="php-setting-value"]')?.textContent ?? "",
  })));
}
async function othersOf(page) {
  return page.locator(tid("php-setting-other")).evaluateAll((rows) => rows.map((r) => r.getAttribute("data-name")));
}
// Every setting in a real answer must appear once on the page, as a row
// (the six) or in the list of other settings the move brought.
async function sameAsAnswer(page, body, label) {
  const rows = await rowsOf(page);
  const others = await othersOf(page).catch(() => []);
  check(`${label}: six rows, one per setting the page can change, in the answer's "editable" order`, JSON.stringify(rows.map((r) => r.name)) === JSON.stringify(body.editable), JSON.stringify(rows.map((r) => r.name)));
  for (const s of body.settings) {
    const row = rows.find((r) => r.name === s.name);
    if (row) {
      check(`${label}: ${s.name} shows the answer's source "${s.source}"${s.locked ? " and its lock" : ""} and value ${s.value}`,
        row.source === s.source && row.locked === String(s.locked) && flat(row.value).includes(s.value.replace(/[KMG]$/i, "")), JSON.stringify(row));
    } else {
      check(`${label}: ${s.name}, which the page cannot change, is listed with the move's other settings`, others.includes(s.name) || (await page.locator(tid("php-settings")).first().innerText()).includes(s.name), JSON.stringify(others));
    }
  }
}

const browser = await chromium.launch();
async function run(sc, role, width, body) {
  const label = `${sc} ${role} ${width} px${control ? " (control build)" : ""}`;
  const w = world(role);
  const context = await browser.newContext({ viewport: { width, height: 900 }, deviceScaleFactor: 2 });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (error) => { errors.push(String(error)); say(`PAGE ERROR  ${String(error).slice(0, 300)}`); });
  await serve(page, w);
  const shot = async (name) => { await page.evaluate(() => window.scrollTo(0, 0)); await page.waitForTimeout(100); return page.screenshot({ path: join(outDir, `${sc}-${role}-${width}${control ? "-control" : ""}-${name}.png`), fullPage: true }); };
  try { await body({ page, w, label, shot }); } catch (error) { check(`${label}: the scenario ran`, false, String(error).slice(0, 400)); await shot("FAILED").catch(() => {}); }
  check(`${label}: no error in the page`, errors.length === 0, errors.join(" | ").slice(0, 300));
  if (w.unanswered.length) say(`      not answered by the stand-in (404): ${[...new Set(w.unanswered)].join(", ")}`);
  await context.close();
  return w;
}
async function openSettings(page, accountId = id) {
  await page.goto(`${origin}/websites/sites/${accountId}/settings`, { waitUntil: "domcontentloaded" });
  await page.waitForLoadState("networkidle", { timeout: 6000 }).catch(() => {});
}
async function openPhpForm(page) {
  await page.locator(tid("php-settings-list")).first().waitFor({ state: "visible", timeout: 15000 });
  await page.locator(tid("change-php-settings")).click();
  await page.locator(tid("php-settings-form")).waitFor({ state: "visible", timeout: 5000 });
}

if (!control) {
  say("== G. the admin's list from the real GET answer");
  await run("G", "admin", 1440, async ({ page, label, shot }) => {
    await openSettings(page);
    await page.locator(tid("php-settings-list")).first().waitFor({ state: "visible", timeout: 15000 });
    await sameAsAnswer(page, realGet.body, label);
    check(`${label}: the highest memory_limit is the answer's ${realGet.body.memory_limit_max}`, (await page.locator(tid("php-settings")).first().innerText()).includes(realGet.body.memory_limit_max.replace("M", "")));
    await shot("list");
  });

  say("== B. the browser's own check of the two values the server refused");
  await run("B", "admin", 1440, async ({ page, w, label, shot }) => {
    await openSettings(page);
    await openPhpForm(page);
    const req = Object.fromEntries(real422.request.body.settings.map((s) => [s.name, s.value]));
    await page.locator(tid("php-setting-input-memory_limit")).fill(req.memory_limit);
    await page.locator(tid("php-setting-input-max_execution_time")).fill(req.max_execution_time);
    await page.locator(tid("save-php-settings")).click();
    await page.waitForTimeout(400);
    check(`${label}: memory_limit ${req.memory_limit} and max_execution_time ${req.max_execution_time} are refused before anything is sent`, w.posts.length === 0, JSON.stringify(w.posts));
    const fieldError = async (n) => flat(await page.locator(`[data-testid="php-setting-field"][data-name="${n}"] [data-slot="field-error"]`).first().innerText().catch(() => ""));
    for (const e of real422.body.errors) {
      const index = Number(/\[(\d+)\]/.exec(e.location)[1]);
      const n = real422.request.body.settings[index].name;
      const browserSays = await fieldError(n);
      check(`${label}: ${n} shows a message under its own field`, browserSays.length > 0, browserSays);
      say(`      ${n} ${e.value}: the server says "${e.message}"`);
      say(`      ${n} ${e.value}: the browser says "${browserSays}"`);
      const range = (text) => /(\d+[KMG]?) to (\d+[KMG]?)/.exec(text)?.slice(1, 3).join(" to ") ?? "";
      check(`${label}: ${n}: the browser names the same range as the server (${range(e.message)})`, range(e.message) !== "" && range(browserSays) === range(e.message), `${range(browserSays)} vs ${range(e.message)}`);
    }
    await shot("refused");
  });

  say("== P. a save whose request matches the real POST, answered with the real 200");
  await run("P", "admin", 1440, async ({ page, w, label, shot }) => {
    w.phpPost = [200, strip(realPost200.body)];
    await openSettings(page);
    await openPhpForm(page);
    const want = realPost200.request.body;
    for (const s of want.settings) await page.locator(tid(`php-setting-input-${s.name}`)).fill(s.value);
    await page.locator(tid("save-php-settings")).click();
    await page.locator(tid("php-settings-form")).waitFor({ state: "detached", timeout: 15000 });
    const sent = w.posts.find((p) => p.path.endsWith("/php-settings"));
    const norm = (body) => JSON.stringify({ revision: body?.expected_revision, settings: [...(body?.settings ?? [])].map((s) => `${s.name}=${String(s.value).toUpperCase()}`).sort() });
    check(`${label}: the panel sent what the real request sent (names, values, revision; size letters compared in capitals)`, norm(sent?.body) === norm(want), `${norm(sent?.body)} vs ${norm(want)}`);
    check(`${label}: the panel sent its CSRF value`, sent?.csrf === csrf);
    say(`      sent: ${JSON.stringify(sent?.body)}`);
    say(`      real: ${JSON.stringify(want)}`);
    await page.locator(tid("php-settings-list")).first().waitFor({ state: "visible", timeout: 15000 });
    await sameAsAnswer(page, realPost200.body, `${label} after the save`);
    check(`${label}: the section holds the answer's revision ${realPost200.body.revision}`, (await page.locator(tid("php-settings")).first().getAttribute("data-revision")) === String(realPost200.body.revision));
    await shot("saved");
  });

  say("== C. the website's customer reads the real customer GET answer");
  await run("C", "customer", 390, async ({ page, w, label, shot }) => {
    w.phpGet = strip(realCustomerGet.body);
    await openSettings(page);
    await page.locator(tid("php-settings-list")).first().waitFor({ state: "visible", timeout: 15000 });
    await sameAsAnswer(page, realCustomerGet.body, label);
    check(`${label}: no form, no Save and no Change button`, (await page.locator(`${tid("php-settings-form")}, ${tid("save-php-settings")}, ${tid("change-php-settings")}`).count()) === 0);
    check(`${label}: no request the route table refuses`, w.refused.length === 0, w.refused.join(", "));
    check(`${label}: no sideways scroll`, await noOverflow(page));
    await shot("read-only");
  });

  say("== N. a customer opens another customer's website: the real 404 body");
  await run("N", "customer", 390, async ({ page, w, label, shot }) => {
    await openSettings(page, otherId);
    const alert = page.locator(tid("websites-problem")).first();
    await alert.waitFor({ state: "visible", timeout: 15000 });
    const text = flat(await alert.innerText());
    check(`${label}: the page shows the server's own words: "${real404.body.detail}"`, text.includes(real404.body.detail), text);
    check(`${label}: no PHP settings and no form are shown`, (await page.locator(`${tid("php-settings")}, ${tid("php-settings-form")}`).count()) === 0);
    check(`${label}: nothing was sent to change anything`, w.posts.length === 0);
    await shot("not-found");
  });
}

say(`== L. Limits: a mouse press on a button while an empty field has focus${control ? " (control build: the click is expected to be lost)" : ""}`);
for (const width of [1440, 390]) for (const button of ["cancel-limits", "limits-defaults"]) {
  await run(`L-${button}`, "admin", width, async ({ page, w, label, shot }) => {
    await openSettings(page);
    const section = page.locator(tid("site-limits")).first();
    await section.waitFor({ state: "visible", timeout: 15000 });
    await page.locator(tid("change-limits")).click();
    await page.locator(tid("site-limits-form")).waitFor({ state: "visible", timeout: 5000 });
    await page.locator(tid("limits-plan-reading")).waitFor({ state: "detached", timeout: 5000 }).catch(() => {});
    const input = page.locator(tid("limits-processes"));
    await input.fill("");
    await input.focus();
    const target = page.locator(tid(button));
    await target.scrollIntoViewIfNeeded();
    const box = await target.boundingBox();
    // Near the top edge, where a message appearing above would move the button away.
    const x = box.x + box.width / 2, y = box.y + 3;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.waitForTimeout(150);
    const after = await target.boundingBox().catch(() => null);
    const messageWhilePressed = await page.locator(tid("limits-processes-error")).count();
    await page.mouse.up();
    await page.waitForTimeout(300);
    const moved = after ? Math.round(after.y - box.y) : NaN;
    let landed;
    if (button === "cancel-limits") landed = (await section.getAttribute("data-open")) === "false";
    else landed = (await input.inputValue()) === "100";
    say(`      ${button}: while pressed, ${messageWhilePressed ? "the field's message showed" : "no message showed"} and the button moved ${moved}px (1px is the pressed look); the click ${landed ? "landed" : "was lost"}`);
    if (control) check(`${label}: ${button}: the old build loses the click (the bug the fix is for)`, !landed);
    else {
      check(`${label}: ${button}: the click lands`, landed);
      check(`${label}: ${button}: while pressed, the empty field shows no message and the button stays under the pointer (at most the 1px pressed look)`, messageWhilePressed === 0 && moved <= 1, `${messageWhilePressed} message, ${moved}px`);
      check(`${label}: ${button}: nothing was sent`, w.posts.length === 0, JSON.stringify(w.posts));
    }
    await shot(button);
  });
}

await browser.close();
const passed = checks.filter((c) => c.ok).length;
const failed = checks.length - passed;
say(`\n${passed}/${checks.length} checks passed; PASS ${passed}, FAIL ${failed}`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
process.exit(failed === 0 ? 0 : 1);
