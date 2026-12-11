// Browser proof for unit u03-files-several (batch ux-alerts): a website's
// Files page acts on several ticked entries at once (Move, Delete, one
// request per entry, progress, Stop, a report with each failure and a way to
// tick the failed ones again), offers only what the login may do, and keeps
// "Find in this folder" in the address.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes web/src/lib/files-api.ts,
// websites-api.ts, ssh-keys.ts and auth-api.ts accept. No panel server, root
// broker or dev VM is involved. The rename and delete routes answer as
// internal/api/website_files.go does (rename-website-file: body exactly
// {path, to}; delete-website-file: body exactly {path}; the server's own
// sentences for 403, 404 and 409). Nothing here is a secret: the CSRF token is
// 43 letters "c", the ids are 32 letters "a" and "b", names are example.com.
//
//   NODE_PATH=<global node_modules> node files-several-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node files-several-proof.mjs <origin> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
const route = (method, action) => `${method} /api/v1/websites/sites/{account_id}/files/${action}`;
const changeRoutes = ["upload", "folder", "save", "rename", "delete", "mode"].map((a) => route("POST", a));
for (const r of changeRoutes) if (!customerRoutes.includes(r)) { console.error(`the customer table no longer opens ${r}`); process.exit(2); }

// ---- Synthetic data ---------------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const gib = 1024 ** 3;
const accountId = "a".repeat(32);
const otherId = "b".repeat(32);
const siteOf = (id, domain) => ({
  account_id: id, username: id === accountId ? "sitea" : "siteb", domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false },
  aliases: [], redirect_count: 0,
});
const sites = { [accountId]: siteOf(accountId, "bakery.example.com"), [otherId]: siteOf(otherId, "florist.example.com") };
const sftpOf = (id) => ({ host: sites[id].domain, port: 22, username: sites[id].username, folder: "public_html", keys: [], max_keys: 10, revision: 3, state: "active" });

const when = "2026-12-01T09:00:00Z";
let versionSeq = 0;
const file = (name, size = 1200, mode = "0644") => ({ name, type: "file", size, mode, modified: when, version: (++versionSeq).toString(16).padStart(16, "0") });
const dir = (name, mode = "0755") => ({ name, type: "folder", size: 0, mode, modified: when });
const lsnsNote = "OpenLiteSpeed's working folder for this website's PHP. The web server makes it, so it is not changed here.";
const siteNote = "The folder the website serves. Change what is inside it.";
const longName = (letter, ext) => `${letter.repeat(150)}-report.${ext}`;

function makeTree() {
  const pub = [dir("wp-admin"), dir("wp-content"), dir("wp-includes"), dir("images"), dir("long"),
    file("index.php"), file("wp-config.php"), file("wp-login.php"), file("photo.jpg", 340000), file("readme.html"), file("café-menu.txt"), file("License.TXT"), file(".htaccess")];
  for (let i = 1; pub.length < 340; i += 1) pub.push(file(`cache-${String(i).padStart(3, "0")}.${i % 3 === 0 ? "php" : i % 3 === 1 ? "html" : "json"}`));
  const big = [];
  for (let i = 1; i <= 3000; i += 1) big.push(file(`c-${String(i).padStart(4, "0")}.tmp`));
  return {
    "": { entries: [{ ...dir("public_html", "0750"), locked: siteNote }, { ...dir(".lsns"), locked: lsnsNote }, dir("backups", "0555"), file("notes.txt")] },
    "public_html": { entries: pub },
    "public_html/images": { entries: [dir("2025"), dir("2026"), file("logo.png"), file("readme.html")] },
    "public_html/images/2025": { entries: [] },
    "public_html/images/2026": { entries: [file("banner.jpg")] },
    "public_html/wp-content": { entries: [dir("uploads"), dir("plugins"), dir("cache")] },
    "public_html/wp-content/uploads": { entries: [] },
    "public_html/wp-content/plugins": { entries: [] },
    "public_html/wp-content/cache": { entries: big },
    "public_html/wp-admin": { entries: [] },
    "public_html/wp-includes": { entries: [] },
    "public_html/long": { entries: [dir("dest"), file(longName("x", "log")), file(longName("y", "log")), file(longName("z", "txt"))] },
    "public_html/long/dest": { entries: [file(longName("y", "log"))] },
    ".lsns": { entries: [dir("tmp")], locked: lsnsNote },
    "backups": { entries: [file("old.zip")] },
  };
}

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const without = (...drop) => session({ username: "bob", role: "customer", routes: customerRoutes.filter((r) => !drop.includes(r)) });

const problem = (status, title, detail) => ({ type: "about:blank", title, status, detail });
// The server's own sentences (internal/api/website_files.go).
const said = {
  inside: "The new path is the same as the old one, or inside it. Choose another place.",
  siteFolder: "public_html is the folder the website serves, so the file manager does not delete, rename or change the permissions of it. Change what is inside it instead.",
  lsns: ".lsns is OpenLiteSpeed's working folder for this website. Nothing was changed.",
  notFound: "That file or folder is not there: it may have been moved or deleted meanwhile. Reload the folder and choose it again.",
  exists: "A file or folder with that name is already there, so nothing was replaced. Choose another name, or delete the other one first.",
  permission: "The website's own permissions do not allow this: the file or folder is not readable or writable by the website's user. Change its permissions in the file manager, then try again.",
};

// ---- The stand-in server ----------------------------------------------------------

// contact: the host's record (GET /api/v1/host-contact) when the admin set
// one; without it the route answers 404 and the page keeps "your host".
function makeServer(who, contact) {
  const server = { who, contact, trees: { [accountId]: makeTree(), [otherId]: makeTree() }, sent: [], fail: {}, lose: new Set(), delayMs: 0, listDelayMs: 0 };
  const parent = (p) => p.includes("/") ? p.slice(0, p.lastIndexOf("/")) : "";
  const base = (p) => p.slice(p.lastIndexOf("/") + 1);
  const locked = (p, whole) => p === ".lsns" || p.startsWith(".lsns/") ? said.lsns : whole && p === "public_html" ? said.siteFolder : "";
  server.handle = async (r) => {
    const request = r.request();
    const url = new URL(request.url());
    const method = request.method();
    const json = (status, body) => r.fulfill({ status, contentType: status >= 400 ? "application/problem+json" : "application/json", headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const limited = server.who.role === "customer";
    const m = /^\/api\/v1\/websites\/sites\/([a-f0-9]{32})(\/.*)?$/.exec(url.pathname);
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, server.who);
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: Object.values(sites) });
    if (url.pathname === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
    if (url.pathname === "/api/v1/websites/jobs") return json(200, { jobs: [] });
    if (url.pathname === "/api/v1/host-contact" && method === "GET" && server.contact) return json(200, { ...server.contact, revision: 1 });
    if (!m || !sites[m[1]]) return json(404, problem(404, "Not Found", ""));
    const id = m[1];
    const rest = m[2] ?? "";
    const tree = server.trees[id];
    if (rest === "" && method === "GET") return json(200, { ...sites[id], php_versions: ["8.2", "8.3"], php_installable: [] });
    if (rest === "/sftp-keys") return json(200, sftpOf(id));
    if (rest === "/files" && method === "GET") {
      const path = url.searchParams.get("path") ?? "";
      const f = tree[path];
      if (server.listDelayMs) await new Promise((done) => setTimeout(done, server.listDelayMs));
      if (!f) return json(404, problem(404, "Not Found", said.notFound));
      return json(200, { path, entries: f.entries, skipped: f.skipped ?? 0, truncated: f.truncated ?? false, ...(f.locked ? { locked: f.locked } : {}) });
    }
    if ((rest === "/files/rename" || rest === "/files/delete") && method === "POST") {
      const action = rest.slice("/files/".length);
      const body = request.postDataJSON();
      server.sent.push({ method, path: url.pathname, body, csrf: request.headers()["x-csrf-token"] === "c".repeat(43), json: request.headers()["content-type"] === "application/json", at: Date.now() });
      if (server.delayMs) await new Promise((done) => setTimeout(done, server.delayMs));
      if (server.lose.has(body.path)) return r.abort("connectionreset");
      if (limited && !server.who.routes.includes(route("POST", action))) return json(403, problem(403, "Forbidden", "Your login cannot use this part of the panel."));
      const fields = action === "rename" ? "path,to" : "path";
      if (Object.keys(body).sort().join(",") !== fields || Object.values(body).some((v) => typeof v !== "string")) return json(422, problem(422, "Unprocessable Entity", "bad body"));
      if (server.fail[body.path]) { const f = server.fail[body.path]; return json(f.status, problem(f.status, f.title, f.detail)); }
      const from = body.path;
      if (locked(from, true)) return json(409, problem(409, "Conflict", locked(from, true)));
      const src = tree[parent(from)];
      const item = src?.entries.find((e) => e.name === base(from));
      if (!item) return json(404, problem(404, "Not Found", said.notFound));
      if (action === "delete") { src.entries = src.entries.filter((e) => e !== item); return json(200, item); }
      const to = body.to;
      if (to === from || to.startsWith(`${from}/`)) return json(422, problem(422, "Unprocessable Entity", said.inside));
      if (locked(to, false)) return json(409, problem(409, "Conflict", locked(to, false)));
      const dst = tree[parent(to)];
      if (!dst) return json(404, problem(404, "Not Found", said.notFound));
      if (dst.entries.some((e) => e.name === base(to))) return json(409, problem(409, "Conflict", said.exists));
      src.entries = src.entries.filter((e) => e !== item);
      const moved = { ...item, name: base(to) };
      dst.entries = [...dst.entries, moved];
      return json(200, moved);
    }
    return json(404, problem(404, "Not Found", ""));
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
const filesURL = (path, find, id = accountId) => {
  const q = new URLSearchParams();
  if (path) q.set("path", path);
  if (find) q.set("find", find);
  const s = q.toString();
  return `/websites/sites/${id}/files${s ? `?${s}` : ""}`;
};

async function open(server, width, path) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|503)\b|ERR_CONNECTION_RESET|Failed to load resource/.test(m.text())) errors.push(`${width}: console: ${m.text()}`); });
  await context.route(`${base}/**`, async (r) => {
    const url = new URL(r.request().url());
    if (url.pathname.startsWith("/api/")) return server.handle(r).catch((e) => { if (!/closed|disposed|handled/.test(e.message)) errors.push(`stand-in: ${e.message}`); });
    try { const response = await r.fetch({ url: `${origin}${url.pathname}${url.search}` }); await r.fulfill({ response }); } catch { /* context closed */ }
  });
  await goto(page, path);
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}
async function goto(page, path, find) {
  await page.goto(`${base}${filesURL(path, find)}`);
  await page.locator('[data-testid="file-row"], [data-testid="files-empty"]').first().waitFor({ timeout: 15000 });
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const insideBox = (page, selector) => page.evaluate((sel) => {
  const box = document.querySelector(sel);
  if (!box) return ["no box"];
  const outer = box.getBoundingClientRect();
  const out = [];
  if (outer.left < -1 || outer.right > innerWidth + 1) out.push(`box ${Math.round(outer.left)}..${Math.round(outer.right)} of ${innerWidth}`);
  for (const el of box.querySelectorAll("*")) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    // A visually hidden form input (Base UI's checkbox input: clipped to
    // nothing, position fixed at 0,0) is not drawn and widens nothing.
    const cs = getComputedStyle(el);
    if (cs.clipPath === "inset(50%)" && r.width <= 1 && r.height <= 1) continue;
    if (r.left < outer.left - 1 || r.right > outer.right + 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} vs ${Math.round(outer.left)}..${Math.round(outer.right)}`);
  }
  return out.slice(0, 5);
}, selector);
const shot = async (page, name) => { await settled(page); await page.waitForTimeout(200); return page.screenshot({ path: join(outDir, `${name}.png`) }); };
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
const rows = (page) => page.locator('[data-testid="file-row"]');
const row = (page, name) => page.locator(`[data-testid="file-row"][data-name="${name}"]`);
const tick = (page, name) => row(page, name).getByTestId("file-select").click();
const findInput = (page) => page.getByTestId("files-find-input");
const count = (page) => page.getByTestId("files-find-count").textContent();
const bar = (page) => page.getByTestId("files-select-bar");
const barCount = (page) => page.getByTestId("files-select-count").textContent();
const dialog = (page) => page.locator('[data-testid="files-dialog"]');
const activeTestId = (page) => page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? document.activeElement?.tagName);
const runFinished = (page) => dialog(page).locator('[data-testid="files-run"][data-state="finished"]').waitFor({ timeout: 20000 });
const changes = (server) => server.sent.map((s) => ({ path: s.path.replace(`/api/v1/websites/sites/${accountId}/files/`, ""), body: s.body }));
const wellFormed = (server) => server.sent.every((s) => s.method === "POST" && s.csrf && s.json);
async function browseTo(page, folderName) {
  await dialog(page).locator(`[data-testid="move-folder"][data-name="${folderName}"]`).click();
  await page.waitForFunction((want) => document.querySelector('[data-testid="move-current"]')?.textContent === want, folderName);
  await dialog(page).locator('[data-testid="move-folders"], [data-testid="move-no-folders"]').first().waitFor();
}
async function openMoveMany(page) {
  await page.getByTestId("files-selected-move").click();
  await dialog(page).getByTestId("move-form").waitFor();
  await dialog(page).locator('[data-testid="move-folders"], [data-testid="move-no-folders"]').first().waitFor();
  await settled(page);
}
async function closeRun(page) {
  await dialog(page).getByTestId("files-run-close").click();
  await dialog(page).waitFor({ state: "hidden" });
}
async function menuItems(page, name) {
  await row(page, name).getByTestId("entry-actions").click();
  await page.getByRole("menu").waitFor();
  await settled(page);
  const items = await page.getByRole("menu").locator('[role="menuitem"]').evaluateAll((list) => list.map((i) => i.textContent.trim()));
  await page.keyboard.press("Escape");
  await page.getByRole("menu").waitFor({ state: "hidden" });
  return items;
}

// What the page should list, worked out here independently.
const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });
const sortNames = (names) => [...names].sort((a, b) => collator.compare(a, b));
const pubJson = makeTree()["public_html"].entries.filter((e) => e.name.endsWith(".json")).map((e) => e.name);

for (const width of [1440, 390]) {
  for (const [who, sessionValue] of [["admin", adminSession], ["customer", customerSession]]) {
    const tag = `${who} ${width}`;
    const server = makeServer(sessionValue);
    const { context, page } = await open(server, width, "public_html");

    // ---- The bar and ticking -----------------------------------------------------
    check(`${tag}: the bar is there with "Select all 340"`, (await barCount(page)) === "Select all 340", await barCount(page));
    check(`${tag}: every row has a tick box`, await page.getByTestId("file-select").count() === 340);
    check(`${tag}: no limits line for this login`, await page.getByTestId("files-login-limits").count() === 0);
    check(`${tag}: no Move or Delete before anything is ticked`, await page.getByTestId("files-selected-move").count() === 0 && await page.getByTestId("files-selected-delete").count() === 0);

    // ---- Tick three and move them --------------------------------------------------
    const three = ["photo.jpg", "License.TXT", "wp-login.php"];
    for (const name of three) await tick(page, name);
    check(`${tag}: three ticked: the bar says "3 selected"`, (await barCount(page)) === "3 selected", await barCount(page));
    check(`${tag}: the box for all shown shows some ticked`, (await page.getByTestId("files-select-all").getAttribute("aria-checked")) === "mixed");
    await page.waitForFunction(() => document.querySelectorAll('[data-testid="file-row"]:has([data-testid="file-select"][aria-checked="true"])').length === 3, undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: the ticked rows are marked`, await page.locator('[data-testid="file-row"]:has([data-testid="file-select"][aria-checked="true"])').count() === 3);
    await page.waitForFunction(() => document.querySelector('[data-testid="files-select-announcer"]')?.textContent === "3 selected.", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: the selection is announced`, (await page.getByTestId("files-select-announcer").textContent()) === "3 selected.", await page.getByTestId("files-select-announcer").textContent());
    check(`${tag}: Move, Delete and Clear are offered`, await page.getByTestId("files-selected-move").isVisible() && await page.getByTestId("files-selected-delete").isVisible() && await page.getByTestId("files-selected-clear").isVisible());
    check(`${tag}: no overflow with the bar`, await noOverflow(page));
    const barOut = await insideBox(page, '[data-testid="files-select-bar"]');
    check(`${tag}: nothing sticks out of the bar`, barOut.length === 0, barOut.join("; "));
    await bar(page).scrollIntoViewIfNeeded();
    await shot(page, `bar-${who}-${width}`);
    await openMoveMany(page);
    check(`${tag}: the Move dialog names how many`, /^Move 3 files$/.test((await dialog(page).getByRole("heading").first().textContent()).trim()), await dialog(page).getByRole("heading").first().textContent());
    check(`${tag}: it starts in their folder and says they are already there`, /They are already in \/public_html\./.test(await dialog(page).getByTestId("move-check").textContent()) && await dialog(page).getByTestId("move-submit").isDisabled());
    await browseTo(page, "images");
    await browseTo(page, "2025");
    const summary = await dialog(page).getByTestId("move-summary").textContent();
    check(`${tag}: before sending it says what will happen`, summary.startsWith("Move 3 entries to /public_html/images/2025.") && /Links to them by their old addresses/.test(summary), summary);
    const moveOut = await insideBox(page, '[data-testid="files-dialog"]');
    check(`${tag}: nothing sticks out of the Move dialog`, moveOut.length === 0, moveOut.join("; "));
    server.delayMs = 500;
    await dialog(page).getByTestId("move-submit").click();
    await dialog(page).locator('[data-testid="files-run"][data-state="running"]').waitFor();
    await page.waitForFunction(() => /^Moving [23] of 3/.test(document.querySelector('[data-testid="files-run-progress"]')?.textContent ?? ""), undefined, { timeout: 5000 }).catch(() => {});
    const progressText = await dialog(page).getByTestId("files-run-progress").textContent();
    check(`${tag}: progress says "N of 3" and names the entry`, /^Moving [123] of 3/.test(progressText) && three.some((n) => progressText.includes(n)), progressText);
    check(`${tag}: Stop is offered while it runs`, await dialog(page).getByTestId("files-run-stop").isVisible());
    const progressOut = await insideBox(page, '[data-testid="files-dialog"]');
    check(`${tag}: nothing sticks out of the progress`, progressOut.length === 0, progressOut.join("; "));
    await shot(page, `progress-${who}-${width}`);
    await runFinished(page);
    server.delayMs = 0;
    const expectedMoves = sortNames(three).map((n) => ({ path: "rename", body: { path: `public_html/${n}`, to: `public_html/images/2025/${n}` } }));
    check(`${tag}: three requests, one per entry, in the list's order, as the rename handler takes them`, JSON.stringify(changes(server)) === JSON.stringify(expectedMoves) && wellFormed(server), JSON.stringify(changes(server)));
    check(`${tag}: one after another, not at once`, server.sent[1].at - server.sent[0].at >= 450 && server.sent[2].at - server.sent[1].at >= 450, `${server.sent[1].at - server.sent[0].at} ms, ${server.sent[2].at - server.sent[1].at} ms`);
    check(`${tag}: the report says all three moved, and where`, (await dialog(page).getByTestId("files-run-summary").textContent()) === "Moved all 3 to /public_html/images/2025.", await dialog(page).getByTestId("files-run-summary").textContent());
    await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "files-run-close", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: focus is on Close at the end`, (await activeTestId(page)) === "files-run-close", await activeTestId(page));
    await closeRun(page);
    for (const n of three) await page.waitForFunction((name) => !document.querySelector(`[data-testid="file-row"][data-name="${name}"]`), n);
    check(`${tag}: they are gone from the list and nothing is ticked`, (await barCount(page)) === "Select all 337", await barCount(page));
    check(`${tag}: the status line keeps the report's first line`, (await page.getByTestId("files-notice").textContent()) === "Moved all 3 to /public_html/images/2025.");
    check(`${tag}: a run that did all of them shows the mark for done`, (await page.getByTestId("files-notice").getAttribute("data-tone")) === null && await page.getByTestId("files-notice").locator("svg.text-success").count() === 1);
    await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "files-select-all", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: focus returns to the bar`, (await activeTestId(page)) === "files-select-all", await activeTestId(page));

    // ---- One refused by the server ------------------------------------------------
    server.sent = [];
    server.fail["public_html/wp-config.php"] = { status: 403, title: "Forbidden", detail: said.permission };
    for (const name of ["index.php", "wp-config.php", "café-menu.txt"]) await tick(page, name);
    await openMoveMany(page);
    await browseTo(page, "images");
    await dialog(page).getByTestId("move-submit").click();
    await runFinished(page);
    const refusedReport = await dialog(page).getByTestId("files-run-summary").textContent();
    check(`${tag}: one refused: the report says 2 of 3 moved and 1 could not be`, refusedReport === "Moved 2 of 3 to /public_html/images. 1 could not be moved; it is listed below with why.", refusedReport);
    const failure = dialog(page).locator('[data-testid="files-run-failure"]');
    check(`${tag}: the failure names the entry and why, with the next step`, await failure.count() === 1 && (await failure.getAttribute("data-name")) === "wp-config.php"
      && /wp-config\.php: Nothing was moved\./.test(await failure.textContent()) && /permissions do not allow this/.test(await failure.textContent()), (await failure.textContent()).slice(0, 160));
    check(`${tag}: the hash-like details sit under Technical details`, /returned HTTP 403/.test(await failure.locator("details").textContent()));
    check(`${tag}: the others were still tried`, server.sent.length === 3);
    const reportOut = await insideBox(page, '[data-testid="files-dialog"]');
    check(`${tag}: nothing sticks out of the report`, reportOut.length === 0, reportOut.join("; "));
    await shot(page, `report-failure-${who}-${width}`);
    await dialog(page).getByTestId("files-run-select-failed").click();
    await dialog(page).waitFor({ state: "hidden" });
    await page.waitForFunction(() => !document.querySelector('[data-testid="file-row"][data-name="index.php"]'));
    check(`${tag}: the status line of a run that left one behind shows a warning mark, not the mark for done`, (await page.getByTestId("files-notice").getAttribute("data-tone")) === "attention"
      && (await page.getByTestId("files-notice").textContent()) === refusedReport && await page.getByTestId("files-notice").locator("svg.text-warning").count() === 1 && await page.getByTestId("files-notice").locator("svg.text-success").count() === 0,
      `${await page.getByTestId("files-notice").getAttribute("data-tone")} | ${await page.getByTestId("files-notice").textContent()}`);
    check(`${tag}: "Select the 1 not moved" ticks just the failed one`, (await barCount(page)) === "1 selected" && (await row(page, "wp-config.php").getByTestId("file-select").getAttribute("aria-checked")) === "true", await barCount(page));
    await page.getByTestId("files-selected-clear").click();
    check(`${tag}: Clear empties the selection`, (await barCount(page)).startsWith("Select all"));
    delete server.fail["public_html/wp-config.php"];

    // ---- A name clash: caught before sending, and one only the server knew --------
    server.sent = [];
    for (const name of ["readme.html", "cache-001.html"]) await tick(page, name);
    await openMoveMany(page);
    await browseTo(page, "images");
    const clash = await dialog(page).getByTestId("move-check").textContent();
    check(`${tag}: a name already there is named before anything is sent`, (await dialog(page).locator('[data-testid="move-refusal"]').getAttribute("data-name")) === "readme.html" && /already has a file or folder named readme\.html/.test(clash), clash.slice(0, 200));
    check(`${tag}: and Move here is not offered`, await dialog(page).getByTestId("move-submit").isDisabled());
    if (width === 390) await shot(page, `move-clash-${who}-${width}`);
    await dialog(page).getByTestId("move-leave-out").click();
    await dialog(page).getByTestId("move-refusals").waitFor({ state: "detached" });
    check(`${tag}: "Leave it out" keeps the rest`, (await dialog(page).getByTestId("move-summary").textContent()).startsWith("Move 1 entry to /public_html/images."));
    // The server finds a clash the listing did not show (made meanwhile).
    server.trees[accountId]["public_html/images"].entries.push(file("cache-001.html"));
    await dialog(page).getByTestId("move-submit").click();
    await runFinished(page);
    const clashFail = dialog(page).locator('[data-testid="files-run-failure"]');
    check(`${tag}: a clash only the server knew is reported, nothing replaced`, (await clashFail.getAttribute("data-name")) === "cache-001.html" && /already there, so nothing was replaced/.test(await clashFail.textContent()));
    check(`${tag}: the clash sent exactly one request, nothing for the one left out`, JSON.stringify(changes(server)) === JSON.stringify([{ path: "rename", body: { path: "public_html/cache-001.html", to: "public_html/images/cache-001.html" } }]));
    await closeRun(page);

    // ---- Stop after the first ----------------------------------------------------
    server.sent = [];
    server.delayMs = 700;
    for (const name of ["cache-004.html", "cache-005.json", "cache-006.php"]) await tick(page, name);
    await openMoveMany(page);
    await browseTo(page, "images");
    await browseTo(page, "2026");
    await dialog(page).getByTestId("move-submit").click();
    await dialog(page).getByTestId("files-run-stop").click();
    check(`${tag}: Stop says it finishes the one being moved`, (await dialog(page).getByTestId("files-run-stop").textContent()) === "Stopping after this one…");
    await runFinished(page);
    server.delayMs = 0;
    check(`${tag}: after Stop only the first was sent`, server.sent.length === 1 && server.sent[0].body.path === "public_html/cache-004.html", JSON.stringify(changes(server)));
    check(`${tag}: the report says 1 moved and 2 not tried because of Stop`, (await dialog(page).getByTestId("files-run-summary").textContent()) === "Moved 1 of 3 to /public_html/images/2026. 2 were not tried because you pressed Stop.", await dialog(page).getByTestId("files-run-summary").textContent());
    check(`${tag}: the ones not tried are named`, /cache-005\.json, cache-006\.php/.test(await dialog(page).getByTestId("files-run-untried").textContent()));
    await dialog(page).getByTestId("files-run-select-failed").click();
    await dialog(page).waitFor({ state: "hidden" });
    await page.waitForFunction(() => !document.querySelector('[data-testid="file-row"][data-name="cache-004.html"]'));
    check(`${tag}: and they can be ticked again`, (await barCount(page)) === "2 selected", await barCount(page));
    await page.getByTestId("files-selected-clear").click();

    // ---- A lost connection --------------------------------------------------------
    server.sent = [];
    server.lose.add("public_html/cache-008.json");
    for (const name of ["cache-007.html", "cache-008.json", "cache-009.php"]) await tick(page, name);
    await openMoveMany(page);
    await browseTo(page, "wp-content");
    await browseTo(page, "uploads");
    await dialog(page).getByTestId("move-submit").click();
    await runFinished(page);
    server.lose.clear();
    const lostSummary = await dialog(page).getByTestId("files-run-summary").textContent();
    check(`${tag}: a lost connection stops the rest and says so`, lostSummary === "Moved 1 of 3 to /public_html/wp-content/uploads. 1 could not be moved; it is listed below with why. 1 was not tried because the panel lost its connection to the server.", lostSummary);
    const lost = await dialog(page).locator('[data-testid="files-run-failure"]').textContent();
    check(`${tag}: the lost one says the change may still finish and to reload`, /cache-008\.json: The panel could not confirm the change\./.test(lost) && /lost its connection/.test(lost) && /Reload the folder/.test(lost), lost.slice(0, 200));
    check(`${tag}: nothing was sent after the lost one`, server.sent.length === 2);
    await closeRun(page);

    // ---- All shown with a search typed, then delete ------------------------------
    server.sent = [];
    await findInput(page).fill("*.json");
    await page.waitForFunction(() => /match/.test(document.querySelector('[data-testid="files-find-count"]')?.textContent ?? ""));
    const jsonLeft = await rows(page).evaluateAll((list) => list.map((r) => r.dataset.name));
    check(`${tag}: with a search the box offers to tick only the matches`, (await barCount(page)) === `Select the ${jsonLeft.length} that match`, await barCount(page));
    await page.getByTestId("files-select-all").click();
    // The rows follow the bar (useDeferredValue).
    await page.waitForFunction((n) => document.querySelectorAll('[data-testid="file-row"]:has([data-testid="file-select"][aria-checked="true"])').length === n, jsonLeft.length, { timeout: 3000 }).catch(() => {});
    check(`${tag}: "all shown" ticked exactly the matches`, (await barCount(page)) === `${jsonLeft.length} selected` && await page.locator('[data-testid="file-row"]:has([data-testid="file-select"][aria-checked="true"])').count() === jsonLeft.length && jsonLeft.every((n) => n.endsWith(".json")), `${jsonLeft.length} matches`);
    check(`${tag}: the box for all shown is ticked`, (await page.getByTestId("files-select-all").getAttribute("aria-checked")) === "true");
    await page.getByTestId("files-selected-delete").click();
    await dialog(page).getByTestId("delete-many-form").waitFor();
    await settled(page);
    const title = await dialog(page).getByTestId("delete-many-title").textContent();
    const names = await dialog(page).getByTestId("delete-many-names").locator("li").evaluateAll((l) => l.map((i) => i.textContent));
    const sorted = sortNames(jsonLeft);
    check(`${tag}: the question names how many files`, title === `Delete ${jsonLeft.length} files?`, title);
    check(`${tag}: it lists the first five names and how many more`, JSON.stringify(names) === JSON.stringify([...sorted.slice(0, 5), `and ${jsonLeft.length - 5} more`]), names.join(" | "));
    check(`${tag}: it says it cannot be undone here`, (await dialog(page).getByTestId("delete-many-body").textContent()) === "This cannot be undone here; a backup can bring them back.");
    check(`${tag}: Cancel has focus`, (await page.evaluate(() => document.activeElement?.textContent)) === "Cancel");
    const delOut = await insideBox(page, '[data-testid="files-dialog"]');
    check(`${tag}: nothing sticks out of the delete question`, delOut.length === 0, delOut.join("; "));
    await shot(page, `delete-question-${who}-${width}`);
    await dialog(page).getByTestId("delete-many-confirm").click();
    await runFinished(page);
    const expectedDeletes = sorted.map((n) => ({ path: "delete", body: { path: `public_html/${n}` } }));
    check(`${tag}: one delete request per match, in order, exactly {path}`, JSON.stringify(changes(server)) === JSON.stringify(expectedDeletes) && wellFormed(server), `${server.sent.length} sent`);
    check(`${tag}: the report says all deleted`, (await dialog(page).getByTestId("files-run-summary").textContent()) === `Deleted all ${jsonLeft.length}.`);
    await closeRun(page);
    await page.getByTestId("files-find-empty").waitFor();
    check(`${tag}: nothing matches any more`, (await count(page)).startsWith("0 of"));
    // Moved before: 3, then 2, then 1 after Stop, then 1 before the lost connection.
    check(`${tag}: only the matches were deleted; the rest are still there`, pubJson.length === jsonLeft.length && (await count(page)) === `0 of ${340 - 7 - jsonLeft.length} match`, await count(page));
    await findInput(page).fill("");

    // ---- The search is kept in the address --------------------------------------
    await findInput(page).fill("wp");
    await page.waitForFunction(() => new URL(location.href).searchParams.get("find") === "wp", undefined, { timeout: 3000 }).catch(() => {});
    const typedURL = new URL(page.url());
    check(`${tag}: what is typed goes into the address beside the folder`, typedURL.searchParams.get("find") === "wp" && typedURL.searchParams.get("path") === "public_html", page.url());
    const before = await count(page);
    await page.reload();
    await page.locator('[data-testid="file-row"]').first().waitFor();
    check(`${tag}: after a reload the same search and count`, (await findInput(page).inputValue()) === "wp" && (await count(page)) === before, `${await findInput(page).inputValue()} / ${await count(page)}`);
    await row(page, "wp-content").getByTestId("open-folder").click();
    await page.waitForFunction(() => document.querySelector('[data-testid="files-current"]')?.textContent === "wp-content");
    await page.locator('[data-testid="file-row"]').first().waitFor();
    check(`${tag}: opening another folder empties it, also in the address`, (await findInput(page).inputValue()) === "" && !new URL(page.url()).searchParams.has("find"), page.url());
    await page.goBack();
    await page.waitForFunction(() => document.querySelector('[data-testid="files-current"]')?.textContent === "public_html");
    await page.waitForFunction(() => document.querySelector('[data-testid="files-find-input"]')?.value === "wp", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: Back returns to the folder with its search`, (await findInput(page).inputValue()) === "wp");
    // The website switcher drops the folder and the search.
    await page.getByTestId("website-switcher").click();
    await page.getByTestId("website-switcher-option").first().waitFor();
    await page.locator(`[data-testid="website-switcher-option"][data-account-id="${otherId}"]`).click();
    await page.waitForFunction((id) => location.pathname.includes(id), otherId);
    check(`${tag}: the website switcher opens the other website without the search or folder`, new URL(page.url()).search === "", page.url());
    await page.locator('[data-testid="file-row"]').first().waitFor();
    check(`${tag}: and its find field is empty`, (await findInput(page).inputValue()) === "");

    // ---- 3,000 entries ----------------------------------------------------------
    await goto(page, "public_html/wp-content/cache");
    // Timed in the page: from the click to the bar's count, and to every
    // drawn row's box showing the change. The rows follow the bar
    // (useDeferredValue), so the bar answers first.
    const timeIt = (testId, want, rowsTicked) => page.evaluate(async ([id, text, ticked]) => {
      const start = performance.now();
      document.querySelector(`[data-testid="${id}"]`).click();
      const until = (ok) => new Promise((done) => { const step = () => ok() ? done(performance.now() - start) : requestAnimationFrame(step); step(); });
      const bar = await until(() => document.querySelector('[data-testid="files-select-count"]')?.textContent === text);
      const rows = await until(() => [...document.querySelectorAll('[data-testid="file-select"]')].every((b) => (b.getAttribute("aria-checked") === "true") === ticked));
      return { bar, rows, drawn: document.querySelectorAll('[data-testid="file-select"]').length };
    }, [testId, want, rowsTicked]);
    const ticked = await timeIt("files-select-all", "3,000 selected", true);
    check(`${tag}: "all shown" on 3,000 entries: the bar answers at once`, ticked.bar < 300, `${Math.round(ticked.bar)} ms`);
    check(`${tag}: and every drawn row (${ticked.drawn}) shows its tick within a second`, ticked.rows < 1000, `${Math.round(ticked.rows)} ms`);
    const cleared = await timeIt("files-selected-clear", "Select all 3,000", false);
    check(`${tag}: clearing 3,000: the bar answers at once`, cleared.bar < 300, `${Math.round(cleared.bar)} ms`);
    check(`${tag}: and every drawn row shows it unticked within a second`, cleared.rows < 1000, `${Math.round(cleared.rows)} ms`);

    // ---- Long names at 390: the bar, the question, the refusal, the report -------
    await goto(page, "public_html/long");
    for (const n of [longName("x", "log"), longName("y", "log"), longName("z", "txt")]) await tick(page, n);
    check(`${tag}: no overflow with long names ticked`, await noOverflow(page));
    const longBar = await insideBox(page, '[data-testid="files-select-bar"]');
    check(`${tag}: nothing sticks out of the bar with long names`, longBar.length === 0, longBar.join("; "));
    await page.getByTestId("files-selected-delete").click();
    await dialog(page).getByTestId("delete-many-form").waitFor();
    await settled(page);
    const longDel = await insideBox(page, '[data-testid="files-dialog"]');
    check(`${tag}: nothing sticks out of the delete question with long names`, longDel.length === 0, longDel.join("; "));
    await page.keyboard.press("Escape");
    await dialog(page).waitFor({ state: "hidden" });
    await openMoveMany(page);
    await browseTo(page, "dest");
    await dialog(page).getByTestId("move-refusals").waitFor();
    const longMove = await insideBox(page, '[data-testid="files-dialog"]');
    check(`${tag}: nothing sticks out of the refusal with a long name`, longMove.length === 0, longMove.join("; "));
    await dialog(page).getByTestId("move-leave-out").click();
    server.fail[`public_html/long/${longName("x", "log")}`] = { status: 403, title: "Forbidden", detail: said.permission };
    await dialog(page).getByTestId("move-submit").click();
    await runFinished(page);
    const longRun = await insideBox(page, '[data-testid="files-dialog"]');
    check(`${tag}: nothing sticks out of the report with a long name`, longRun.length === 0, longRun.join("; "));
    if (width === 390) await shot(page, `report-long-${who}-${width}`);
    await closeRun(page);
    check(`${tag}: no page overflow at the end`, await noOverflow(page));
    await context.close();
  }

  // ---- Only what the login may do ----------------------------------------------
  for (const [name, sess, expectLine, contact] of [
    ["read-only, host named", without(...changeRoutes), "Your login can open and download these files, but not change them. Only HostLelo (your host) can change what your login may do.", { name: "HostLelo", email: "", phone: "", url: "" }],
    ["without delete", without(route("POST", "delete")), "Your login cannot delete here. Only your host can change what your login may do."],
    ["without upload", without(route("POST", "upload")), "Your login cannot upload files here. Only your host can change what your login may do."],
    ["read-only", without(...changeRoutes), "Your login can open and download these files, but not change them. Only your host can change what your login may do."],
  ]) {
    const tag = `customer ${name} ${width}`;
    const server = makeServer(sess, contact);
    const { context, page } = await open(server, width, "public_html");
    if (contact) await page.waitForFunction(() => /HostLelo/.test(document.querySelector('[data-testid="files-login-limits"]')?.textContent ?? ""), undefined, { timeout: 5000 }).catch(() => {});
    check(`${tag}: one line says what the login cannot do and who can`, (await page.getByTestId("files-login-limits").textContent()) === expectLine, await page.getByTestId("files-login-limits").textContent());
    check(`${tag}: it never sends a customer to a screen it cannot open`, !/Settings|Customers|Server|Security/.test(expectLine));
    const items = name.startsWith("read-only") ? [] : await menuItems(page, "index.php");
    if (name === "without delete") {
      check(`${tag}: no Delete in the entry's menu`, !items.includes("Delete") && items.includes("Move…"), items.join(" | "));
      await tick(page, "index.php");
      check(`${tag}: no Delete in the bar, Move still there`, await page.getByTestId("files-selected-delete").count() === 0 && await page.getByTestId("files-selected-move").isVisible());
      check(`${tag}: upload is still there`, await page.getByTestId("files-upload").isVisible());
    }
    if (name === "without upload") {
      check(`${tag}: no Upload files`, await page.getByTestId("files-upload").count() === 0 && await page.getByTestId("files-upload-input").count() === 0);
      check(`${tag}: New folder and Delete are still there`, await page.getByTestId("files-new-folder").isVisible() && items.includes("Delete"), items.join(" | "));
    }
    if (name === "read-only") {
      check(`${tag}: no Upload, New folder or New file`, await page.getByTestId("files-upload").count() === 0 && await page.getByTestId("files-new-folder").count() === 0 && await page.getByTestId("files-new-file").count() === 0);
      check(`${tag}: no tick boxes and no bar`, await page.getByTestId("file-select").count() === 0 && await page.getByTestId("files-select-bar").count() === 0);
      check(`${tag}: no actions menu on any entry`, await page.getByTestId("entry-actions").count() === 0);
      check(`${tag}: Find, open (Read) and download are still there`, await findInput(page).isVisible() && await page.getByTestId("download-file").count() > 0 && /^Read /.test(await row(page, "index.php").getByTestId("edit-file").textContent()));
      check(`${tag}: no overflow`, await noOverflow(page));
      await shot(page, `read-only-${width}`);
      await row(page, "index.php").getByTestId("edit-file").click().catch(() => {});
    }
    await context.close();
  }

  // ---- The whole several-entries move by keyboard only -------------------------
  {
    const tag = `keyboard ${width}`;
    const server = makeServer(customerSession);
    const { context, page } = await open(server, width, "public_html");
    const at = (want) => page.evaluate((w) => { const a = document.activeElement; return Boolean(a && a.matches(w)); }, want);
    const tabTo = async (want, limit = 80, key = "Tab") => {
      for (let i = 0; i < limit; i += 1) {
        if (await at(want)) return true;
        await page.keyboard.press(key);
      }
      return at(want);
    };
    check(`${tag}: Tab reaches the find field`, await tabTo('[data-testid="files-find-input"]'));
    await page.keyboard.type("cache-01");
    await page.waitForFunction(() => document.querySelectorAll('[data-testid="file-row"]').length === 10);
    check(`${tag}: Tab reaches the bar's box`, await tabTo('[data-testid="files-select-all"]', 5));
    for (const n of ["cache-010.html", "cache-011.json", "cache-012.php"]) {
      check(`${tag}: Tab reaches the tick box of ${n}`, await tabTo(`[data-testid="file-row"][data-name="${n}"] [data-testid="file-select"]`, 20));
      await page.keyboard.press("Space");
    }
    check(`${tag}: Space ticked three`, (await barCount(page)) === "3 selected", await barCount(page));
    await page.waitForFunction(() => document.querySelector('[data-testid="files-select-announcer"]')?.textContent === "3 selected.", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: and it was announced`, (await page.getByTestId("files-select-announcer").textContent()) === "3 selected.");
    check(`${tag}: Shift+Tab reaches Move in the bar`, await tabTo('[data-testid="files-selected-move"]', 40, "Shift+Tab"));
    await page.keyboard.press("Enter");
    await dialog(page).locator('[data-testid="move-folders"]').waitFor();
    await settled(page);
    check(`${tag}: Tab reaches the folder images`, await tabTo('[data-testid="move-folder"][data-name="images"]', 20));
    // The folder's list is slow here, so Tab gets to Move here before the
    // list arrives: the button is not usable yet, and focus must stay on it.
    server.listDelayMs = 1200;
    await page.keyboard.press("Enter");
    await page.waitForFunction(() => document.querySelector('[data-testid="move-current"]')?.textContent === "images");
    check(`${tag}: Tab reaches Move here`, await tabTo('[data-testid="move-submit"]', 20));
    check(`${tag}: Move here is not usable while the folder is being read`, (await dialog(page).getByTestId("move-submit").getAttribute("aria-disabled")) === "true" && await dialog(page).getByTestId("move-folder").count() === 0);
    await page.waitForFunction(() => document.querySelector('[data-testid="move-submit"]')?.getAttribute("aria-disabled") !== "true" && document.querySelectorAll('[data-testid="move-folder"]').length > 0, undefined, { timeout: 10000 });
    server.listDelayMs = 0;
    await settled(page);
    check(`${tag}: when the folder's list arrives, focus stays on Move here`, (await activeTestId(page)) === "move-submit", await activeTestId(page));
    await page.keyboard.press("Enter");
    await runFinished(page);
    check(`${tag}: three requests by keyboard`, JSON.stringify(changes(server).map((c) => c.body.path)) === JSON.stringify(["public_html/cache-010.html", "public_html/cache-011.json", "public_html/cache-012.php"]));
    await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "files-run-close", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: focus is on Close`, (await activeTestId(page)) === "files-run-close", await activeTestId(page));
    await page.keyboard.press("Enter");
    await dialog(page).waitFor({ state: "hidden" });
    await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "files-select-all", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: focus is back on the bar after closing`, (await activeTestId(page)) === "files-select-all", await activeTestId(page));
    await context.close();
  }
}

await browser.close();
check("no page errors or unexpected console errors", errors.length === 0, errors.slice(0, 5).join(" | "));
console.log(`\n${pass} passed, ${fail} failed`);
process.exit(fail ? 1 : 0);
