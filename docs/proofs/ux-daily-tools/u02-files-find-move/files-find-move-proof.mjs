// Browser proof for unit u02-files-find-move (batch ux-daily-tools): a
// website's Files page gets "Find in this folder" (filter as typed, count,
// empty result, the note for a folder the server cut short) and "Move…" (an
// entry's menu opens a dialog that browses the website's folders, says what
// will happen, catches a name clash before sending, shows a server refusal
// with what to do next, and after a move says where it went with a link).
// As an admin, a customer of the website, and a customer login whose routes
// leave out the rename route; at 390 px and 1440 px; one move by keyboard only.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes web/src/lib/files-api.ts,
// websites-api.ts, ssh-keys.ts and auth-api.ts accept. No panel server, root
// broker or dev VM is involved. The rename route answers as
// internal/api/website_files.go's rename-website-file handler and the file
// helper (internal/sitefiles/serve_linux.go rename) do: body {path, to};
// 422 when to is path or inside it; 409 for .lsns or public_html itself;
// 404 when a folder on the way is missing; 409 when the name is taken
// (RENAME_NOREPLACE); 403 when the website's own permissions refuse.
// Nothing here is a secret: the CSRF token is 43 letters "c", the id is 32
// letters "a", names are example.com.
//
//   NODE_PATH=<global node_modules> node files-find-move-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node files-find-move-proof.mjs <origin> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
const renameRoute = "POST /api/v1/websites/sites/{account_id}/files/rename";
if (!customerRoutes.includes(renameRoute)) { console.error("the customer table no longer opens the rename route"); process.exit(2); }

// ---- Synthetic data ---------------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const gib = 1024 ** 3;
const accountId = "a".repeat(32);
const site = {
  account_id: accountId, username: "sitea", domain: "bakery.example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "https://bakery.example.com/", admin_url: "https://bakery.example.com/wp-admin/", created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false },
  aliases: [], redirect_count: 0,
};
const sftp = { host: "bakery.example.com", port: 22, username: "sitea", folder: "public_html", keys: [], max_keys: 10, revision: 3, state: "active" };

const when = "2026-12-01T09:00:00Z";
let versionSeq = 0;
const file = (name, size = 1200, mode = "0644") => ({ name, type: "file", size, mode, modified: when, version: (++versionSeq).toString(16).padStart(16, "0") });
const dir = (name, mode = "0755") => ({ name, type: "folder", size: 0, mode, modified: when });
const lsnsNote = "OpenLiteSpeed's working folder for this website's PHP. The web server makes it, so it is not changed here.";
const siteNote = "The folder the website serves. Change what is inside it.";

// public_html holds 340 entries, as a WordPress folder with plugins' leftovers might.
function makeTree() {
  const pub = [dir("wp-admin"), dir("wp-content"), dir("wp-includes"), dir("images"),
    file("index.php"), file("wp-config.php"), file("wp-login.php"), file("photo.jpg", 340000), file("readme.html"), file("café-menu.txt"), file("License.TXT"), file(".htaccess"),
    // A long name, for the check that a pattern with several * stays quick.
    file(`${"a".repeat(200)}.log`)];
  for (let i = 1; pub.length < 340; i += 1) pub.push(file(`cache-${String(i).padStart(3, "0")}.${i % 3 === 0 ? "php" : i % 3 === 1 ? "html" : "json"}`));
  const uploads = [];
  for (let i = 1; i <= 30; i += 1) uploads.push(file(`upload-${i}.${i % 2 ? "jpg" : "png"}`));
  return {
    "": { entries: [{ ...dir("public_html", "0750"), locked: siteNote }, { ...dir(".lsns"), locked: lsnsNote }, dir("backups", "0555"), file("notes.txt")] },
    "public_html": { entries: pub },
    "public_html/images": { entries: [dir("2025"), dir("2026"), file("logo.png"), file("readme.html")] },
    "public_html/images/2025": { entries: [] },
    "public_html/images/2026": { entries: [file("banner.jpg")] },
    "public_html/wp-content": { entries: [dir("uploads"), dir("plugins"), dir("themes")] },
    "public_html/wp-content/uploads": { entries: uploads, truncated: true, skipped: 2 },
    "public_html/wp-content/plugins": { entries: [] },
    "public_html/wp-content/themes": { entries: [] },
    "public_html/wp-admin": { entries: [] },
    "public_html/wp-includes": { entries: [] },
    ".lsns": { entries: [dir("tmp")], locked: lsnsNote },
    ".lsns/tmp": { entries: [], locked: lsnsNote },
    "backups": { entries: [file("old.zip")] },
  };
}

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const noRenameSession = session({ username: "bob", role: "customer", routes: customerRoutes.filter((r) => r !== renameRoute) });

const problem = (status, title, detail) => ({ type: "about:blank", title, status, detail });
// The server's own sentences (internal/api/website_files.go).
const said = {
  inside: "The new path is the same as the old one, or inside it. Choose another place.",
  siteFolder: "public_html is the folder the website serves, so the file manager does not delete, rename or change the permissions of it. Change what is inside it instead.",
  lsns: ".lsns is OpenLiteSpeed's working folder for this website: the website's PHP keeps its temporary files in .lsns/tmp, and the web server makes the folder again whenever it is gone. So the file manager does not rename, move, delete or change it, or anything in it. Nothing was changed. Your website's files are in public_html.",
  notFound: "That file or folder is not there: it may have been moved or deleted meanwhile. Reload the folder and choose it again.",
  exists: "A file or folder with that name is already there, so nothing was replaced. Choose another name, or delete the other one first.",
  permission: "The website's own permissions do not allow this: the file or folder is not readable or writable by the website's user. Change its permissions in the file manager, then try again.",
};

// ---- The stand-in server ----------------------------------------------------------

function makeServer(who) {
  const server = { who, tree: makeTree(), sent: [] };
  const parent = (p) => p.includes("/") ? p.slice(0, p.lastIndexOf("/")) : "";
  const base = (p) => p.slice(p.lastIndexOf("/") + 1);
  const locked = (p, whole) => p === ".lsns" || p.startsWith(".lsns/") ? said.lsns : whole && p === "public_html" ? said.siteFolder : "";
  server.handle = async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const json = (status, body) => route.fulfill({ status, contentType: status >= 400 ? "application/problem+json" : "application/json", headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const limited = server.who.role === "customer";
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, server.who);
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [site] });
    if (url.pathname === `/api/v1/websites/sites/${accountId}` && method === "GET") return json(200, { ...site, php_versions: ["8.2", "8.3"], php_installable: [] });
    if (url.pathname === `/api/v1/websites/sites/${accountId}/sftp-keys`) return json(200, sftp);
    if (url.pathname === `/api/v1/websites/sites/${accountId}/files` && method === "GET") {
      const path = url.searchParams.get("path") ?? "";
      const f = server.tree[path];
      if (!f) return json(404, problem(404, "Not Found", said.notFound));
      return json(200, { path, entries: f.entries, skipped: f.skipped ?? 0, truncated: f.truncated ?? false, ...(f.locked ? { locked: f.locked } : {}) });
    }
    if (url.pathname === `/api/v1/websites/sites/${accountId}/files/rename` && method === "POST") {
      const body = request.postDataJSON();
      server.sent.push({ method, path: url.pathname, body, csrf: request.headers()["x-csrf-token"] === "c".repeat(43), json: request.headers()["content-type"] === "application/json" });
      if (limited && !server.who.routes.includes(renameRoute)) return json(403, problem(403, "Forbidden", "Your login cannot use this part of the panel."));
      // prepareStrictJSONWithin: exactly these fields.
      if (Object.keys(body).sort().join(",") !== "path,to" || typeof body.path !== "string" || typeof body.to !== "string") return json(422, problem(422, "Unprocessable Entity", "bad body"));
      const { path: from, to } = body;
      if (to === from || to.startsWith(`${from}/`)) return json(422, problem(422, "Unprocessable Entity", said.inside));
      if (locked(from, true)) return json(409, problem(409, "Conflict", locked(from, true)));
      if (locked(to, false)) return json(409, problem(409, "Conflict", locked(to, false)));
      const src = server.tree[parent(from)];
      const dst = server.tree[parent(to)];
      const item = src?.entries.find((e) => e.name === base(from));
      if (!item || !dst) return json(404, problem(404, "Not Found", said.notFound));
      // backups is 0555: the website's user cannot write into it.
      if (parent(to) === "backups") return json(403, problem(403, "Forbidden", said.permission));
      if (dst.entries.some((e) => e.name === base(to))) return json(409, problem(409, "Conflict", said.exists));
      src.entries = src.entries.filter((e) => e !== item);
      const moved = { ...item, name: base(to) };
      dst.entries = [...dst.entries, moved];
      return json(200, moved);
    }
    if (url.pathname === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
    if (url.pathname === "/api/v1/websites/jobs") return json(200, { jobs: [] });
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
const filesURL = (path) => `/websites/sites/${accountId}/files${path ? `?path=${encodeURIComponent(path)}` : ""}`;

async function open(server, width, path) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|503)\b/.test(m.text())) errors.push(`${width}: console: ${m.text()}`); });
  await context.route(`${base}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith("/api/")) return server.handle(route).catch((e) => { if (!/closed|disposed/.test(e.message)) errors.push(`stand-in: ${e.message}`); });
    try { const response = await route.fetch({ url: `${origin}${url.pathname}${url.search}` }); await route.fulfill({ response }); } catch { /* context closed */ }
  });
  await page.goto(`${base}${filesURL(path)}`);
  await page.locator('[data-testid="file-row"]').first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
// Every element inside the open dialog, menu or popover stays inside its box
// sideways. Scrolled lists are measured by their own box too.
const insideBox = (page, selector) => page.evaluate((sel) => {
  const box = document.querySelector(sel);
  if (!box) return ["no box"];
  const outer = box.getBoundingClientRect();
  const out = [];
  if (outer.left < -1 || outer.right > innerWidth + 1) out.push(`box ${Math.round(outer.left)}..${Math.round(outer.right)} of ${innerWidth}`);
  for (const el of box.querySelectorAll("*")) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    if (r.left < outer.left - 1 || r.right > outer.right + 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} vs ${Math.round(outer.left)}..${Math.round(outer.right)}`);
  }
  return out.slice(0, 5);
}, selector);
const shot = (page, name) => page.screenshot({ path: join(outDir, `${name}.png`) });
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
const rows = (page) => page.locator('[data-testid="file-row"]');
const row = (page, name) => page.locator(`[data-testid="file-row"][data-name="${name}"]`);
const findInput = (page) => page.getByTestId("files-find-input");
const count = (page) => page.getByTestId("files-find-count").textContent();
const current = (page) => page.getByTestId("files-current").textContent();
const dialog = (page) => page.locator('[data-testid="files-dialog"]');
const moveCurrent = (page) => dialog(page).getByTestId("move-current").textContent();
const activeTestId = (page) => page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? document.activeElement?.tagName);
async function openFolderInPage(page, name, expect) {
  await row(page, name).getByTestId("open-folder").click();
  await page.waitForFunction((want) => document.querySelector('[data-testid="files-current"]')?.textContent === want, expect);
  await page.locator('[data-testid="file-row"], [data-testid="files-empty"]').first().waitFor();
}
async function menuFor(page, name) {
  await row(page, name).getByTestId("entry-actions").click();
  await page.getByRole("menu").waitFor();
  await settled(page);
  return page.getByRole("menu").locator('[role="menuitem"]').evaluateAll((items) => items.map((i) => i.textContent.trim()));
}
async function openMove(page, name) {
  await findInput(page).fill(name);
  await row(page, name).waitFor();
  await menuFor(page, name);
  await page.getByRole("menu").getByTestId("move-entry").click();
  await dialog(page).getByTestId("move-form").waitFor();
  await dialog(page).getByTestId("move-current").waitFor();
  await dialog(page).locator('[data-testid="move-folders"], [data-testid="move-no-folders"]').first().waitFor();
  await settled(page);
}
async function browseTo(page, folderName) {
  await dialog(page).locator(`[data-testid="move-folder"][data-name="${folderName}"]`).click();
  await page.waitForFunction((want) => document.querySelector('[data-testid="move-current"]')?.textContent === want, folderName);
  await dialog(page).locator('[data-testid="move-folders"], [data-testid="move-no-folders"]').first().waitFor();
}

// What the rules in files-find.ts should give, worked out here independently.
const fold = (s) => s.normalize("NFD").replace(/\p{M}+/gu, "").toLowerCase();
const pubNames = makeTree()["public_html"].entries.map((e) => e.name);
const expectedPhp = pubNames.filter((n) => /\.php$/i.test(n)).length;
const expectedWp = pubNames.filter((n) => fold(n).includes("wp")).length;

for (const width of [1440, 390]) {
  for (const [who, sessionValue] of [["admin", adminSession], ["customer", customerSession]]) {
    const tag = `${who} ${width}`;
    const server = makeServer(sessionValue);
    const { context, page } = await open(server, width, "public_html");

    // ---- Find in this folder ------------------------------------------------------
    check(`${tag}: no horizontal overflow on Files`, await noOverflow(page));
    check(`${tag}: the field is labelled "Find in this folder"`, await page.getByLabel("Find in this folder").count() === 1);
    check(`${tag}: the hint says it searches this folder only`, /Searches the names in \/public_html only, not inside its folders/.test(await page.getByTestId("files-find-hint").textContent()));
    check(`${tag}: before typing the count is the folder's size`, (await count(page)) === "340 entries", await count(page));
    await findInput(page).pressSequentially("wp", { delay: 30 });
    await page.waitForFunction(() => /of 340/.test(document.querySelector('[data-testid="files-find-count"]')?.textContent ?? ""));
    check(`${tag}: typing "wp" filters as typed with a count`, (await count(page)) === `${expectedWp} of 340 match`, await count(page));
    const listed = await rows(page).evaluateAll((list) => list.map((r) => r.dataset.name));
    check(`${tag}: every row shown matches and none is missing`, listed.length === expectedWp && listed.every((n) => fold(n).includes("wp")), `${listed.length} rows`);
    await page.waitForFunction(() => document.querySelector('[data-testid="files-find-announcer"]')?.textContent !== "", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: a screen reader hears the count once typing pauses`, (await page.getByTestId("files-find-announcer").textContent()) === `${expectedWp} of 340 match wp.`, await page.getByTestId("files-find-announcer").textContent());
    check(`${tag}: no overflow with the filter applied`, await noOverflow(page));
    await shot(page, `find-count-${who}-${width}`);
    await findInput(page).fill("CAFE");
    check(`${tag}: case and accents are ignored ("CAFE" finds café-menu.txt)`, JSON.stringify(await rows(page).evaluateAll((l) => l.map((r) => r.dataset.name))) === JSON.stringify(["café-menu.txt"]));
    await findInput(page).fill("*.php");
    check(`${tag}: "*.php" matches whole names ending in .php`, (await count(page)) === `${expectedPhp} of 340 match`, await count(page));
    {
      // Added at integration. Matched through a regular expression, this
      // pattern froze the page on the 200-letter name (19 s in Node with
      // four *; five did not end).
      const started = Date.now();
      await findInput(page).fill("*a*a*a*a*a*b");
      await page.getByTestId("files-find-empty").waitFor({ timeout: 5000 });
      const took = Date.now() - started;
      check(`${tag}: a pattern with five * answers at once on a 200-letter name`, took < 2000, `${took} ms`);
      await findInput(page).fill("*a*a*a*a*a*.log");
      await page.waitForFunction(() => /^1 of 340/.test(document.querySelector('[data-testid="files-find-count"]')?.textContent ?? ""), undefined, { timeout: 5000 }).catch(() => {});
      check(`${tag}: and it finds that name when the pattern fits it`, (await count(page)) === "1 of 340 matches", await count(page));
    }
    await findInput(page).fill("zzz-nothing");
    await page.getByTestId("files-find-empty").waitFor();
    check(`${tag}: an empty result says so`, /Nothing in this folder matches zzz-nothing/.test(await page.getByTestId("files-find-empty").textContent()));
    check(`${tag}: the empty result's count reads 0 of 340`, (await count(page)) === "0 of 340 match");
    check(`${tag}: no overflow on the empty result`, await noOverflow(page));
    await shot(page, `find-empty-${who}-${width}`);
    await page.getByTestId("files-find-clear-empty").click();
    check(`${tag}: "Clear the search" brings every entry back`, (await count(page)) === "340 entries" && (await findInput(page).inputValue()) === "");
    check(`${tag}: focus returns to the field after clearing`, (await activeTestId(page)) === "files-find-input");
    await findInput(page).fill("index");
    await findInput(page).press("Escape");
    check(`${tag}: Escape clears the field`, (await findInput(page).inputValue()) === "" && (await count(page)) === "340 entries");

    // Another folder empties the field.
    await findInput(page).fill("images");
    await openFolderInPage(page, "images", "images");
    check(`${tag}: opening another folder empties the field`, (await findInput(page).inputValue()) === "" && (await count(page)) === "4 entries", await count(page));

    // A folder the server cut short.
    await page.goto(`${base}${filesURL("public_html/wp-content/uploads")}`);
    await page.locator('[data-testid="file-row"]').first().waitFor();
    await findInput(page).fill("png");
    check(`${tag}: in a cut-short folder the hint says only the names listed are searched`, /Only the names listed here are searched/.test(await page.getByTestId("files-find-hint").textContent()));
    check(`${tag}: and the note under the list says so too`, await page.getByTestId("files-find-partial").isVisible() && /more than 5000 names/.test(await page.getByTestId("files-hidden-note").textContent()));
    check(`${tag}: count in the cut-short folder`, (await count(page)) === "15 of 30 match", await count(page));
    if (who === "customer") await shot(page, `find-truncated-${who}-${width}`);

    // ---- Move ---------------------------------------------------------------------
    await page.goto(`${base}${filesURL("public_html")}`);
    await page.locator('[data-testid="file-row"]').first().waitFor();
    await findInput(page).fill("photo");
    await row(page, "photo.jpg").waitFor();
    const items = await menuFor(page, "photo.jpg");
    check(`${tag}: the entry's menu offers Move… next to Rename`, items.indexOf("Move…") === items.indexOf("Rename") + 1, items.join(" | "));
    const menuOut = await insideBox(page, '[role="menu"]');
    check(`${tag}: nothing sticks out of the menu`, menuOut.length === 0, menuOut.join("; "));
    await page.keyboard.press("Escape");
    await page.getByRole("menu").waitFor({ state: "hidden" });
    await openMove(page, "photo.jpg");
    check(`${tag}: the dialog starts at the entry's own folder`, (await moveCurrent(page)) === "public_html");
    check(`${tag}: there it says the entry is already here and does not offer to send`, /already in \/public_html/.test(await dialog(page).getByTestId("move-check").textContent()) && await dialog(page).getByTestId("move-submit").isDisabled());
    await browseTo(page, "images");
    await browseTo(page, "2026");
    const summary = await dialog(page).getByTestId("move-summary").textContent();
    check(`${tag}: browsing two folders down shows the path being chosen`, (await dialog(page).getByTestId("move-trail").textContent()).replace(/\s+/g, "") === "Homefolder/public_html/images/2026");
    check(`${tag}: before sending it says what will happen and what breaks`, summary.startsWith("Move photo.jpg to /public_html/images/2026.") && /Links to it by its old address, in pages or code, stop working\./.test(summary), summary);
    const dialogOut = await insideBox(page, '[data-testid="files-dialog"]');
    check(`${tag}: nothing sticks out of the Move dialog`, dialogOut.length === 0, dialogOut.join("; "));
    check(`${tag}: no page overflow with the dialog open`, await noOverflow(page));
    await shot(page, `move-browsing-${who}-${width}`);
    await dialog(page).getByTestId("move-submit").click();
    await page.getByTestId("files-moved").waitFor();
    const sent = server.sent.at(-1);
    check(`${tag}: the request is the rename route's, as the Go handler takes it`, sent && sent.method === "POST" && sent.path === `/api/v1/websites/sites/${accountId}/files/rename` && JSON.stringify(sent.body) === JSON.stringify({ path: "public_html/photo.jpg", to: "public_html/images/2026/photo.jpg" }) && sent.csrf && sent.json, JSON.stringify(sent));
    check(`${tag}: one request for one move`, server.sent.length === 1);
    check(`${tag}: the status line says where it went`, (await page.getByTestId("files-notice").textContent()) === "Moved photo.jpg to /public_html/images/2026.");
    await page.waitForFunction(() => !document.querySelector('[data-testid="file-row"][data-name="photo.jpg"]'));
    check(`${tag}: the list no longer shows it`, await row(page, "photo.jpg").count() === 0);
    await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "files-moved-open", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: focus lands on the link to where it went`, (await activeTestId(page)) === "files-moved-open", await activeTestId(page));
    check(`${tag}: no overflow after the move`, await noOverflow(page));
    await shot(page, `move-done-${who}-${width}`);
    await page.getByTestId("files-moved-open").click();
    await page.waitForFunction(() => document.querySelector('[data-testid="files-current"]')?.textContent === "2026");
    await row(page, "photo.jpg").waitFor();
    check(`${tag}: the link opens the destination, which holds it`, await row(page, "photo.jpg").count() === 1);

    // A name clash the destination's listing shows: refused before sending.
    await page.goto(`${base}${filesURL("public_html")}`);
    await page.locator('[data-testid="file-row"]').first().waitFor();
    await openMove(page, "readme.html");
    await browseTo(page, "images");
    const clash = await dialog(page).getByTestId("move-check").textContent();
    check(`${tag}: a name already in the destination is shown before sending`, /already has a file or folder named readme\.html/.test(clash) && /Choose another folder, or rename one of the two first\./.test(clash), clash);
    check(`${tag}: and Move here is not offered`, await dialog(page).getByTestId("move-submit").isDisabled());
    await dialog(page).getByTestId("move-submit").click({ force: true });
    check(`${tag}: nothing was sent for the clash`, server.sent.length === 1);
    if (width === 390) await shot(page, `move-clash-${who}-${width}`);
    // Its own folder is not a destination, and a folder cannot go inside itself.
    await page.keyboard.press("Escape");
    await dialog(page).waitFor({ state: "hidden" });

    // A refusal only the server knows: typed path, then the server's words.
    await openMove(page, "index.php");
    await dialog(page).getByTestId("move-typed-input").fill("/backups/");
    await dialog(page).getByTestId("move-typed-open").click();
    await page.waitForFunction(() => document.querySelector('[data-testid="move-current"]')?.textContent === "backups");
    await dialog(page).locator('[data-testid="move-no-folders"]').waitFor();
    check(`${tag}: a typed path opens that folder`, (await moveCurrent(page)) === "backups");
    check(`${tag}: moving out of public_html says the website no longer serves it`, /no longer serves it/.test(await dialog(page).getByTestId("move-summary").textContent()));
    await dialog(page).getByTestId("move-submit").click();
    await dialog(page).getByTestId("dialog-problem").waitFor();
    const refusal = await dialog(page).getByTestId("dialog-problem").textContent();
    check(`${tag}: a server refusal says what happened, why and what to do`, /Nothing was moved\./.test(refusal) && /permissions do not allow this/.test(refusal) && /Change its permissions in the file manager, then try again\./.test(refusal), refusal.slice(0, 160));
    check(`${tag}: the refused request was sent as the Go handler takes it`, JSON.stringify(server.sent.at(-1).body) === JSON.stringify({ path: "public_html/index.php", to: "backups/index.php" }));
    const refusalOut = await insideBox(page, '[data-testid="files-dialog"]');
    check(`${tag}: nothing sticks out of the dialog with the refusal`, refusalOut.length === 0, refusalOut.join("; "));
    await settled(page);
    await shot(page, `move-refusal-${who}-${width}`);
    await dialog(page).getByTestId("move-typed-input").fill("a/../b");
    await dialog(page).getByTestId("move-typed-open").click();
    check(`${tag}: a typed path the server would refuse is caught`, /not a folder path the server accepts/.test(await dialog(page).textContent()));
    await page.keyboard.press("Escape");
    await dialog(page).waitFor({ state: "hidden" });
    check(`${tag}: the entry is still listed after the refusal`, await row(page, "index.php").count() === 1);

    // Moving a folder into itself is refused before sending.
    await findInput(page).fill("");
    await openMove(page, "wp-content");
    check(`${tag}: the folder being moved cannot be opened as its own destination`, await dialog(page).locator('[data-testid="move-folder"][data-name="wp-content"]').isDisabled());
    await dialog(page).getByTestId("move-typed-input").fill("public_html/wp-content/uploads");
    await dialog(page).getByTestId("move-typed-open").click();
    await page.waitForFunction(() => document.querySelector('[data-testid="move-current"]')?.textContent === "uploads");
    check(`${tag}: a destination inside the moved folder is refused before sending`, /inside wp-content itself/.test(await dialog(page).getByTestId("move-check").textContent()) && await dialog(page).getByTestId("move-submit").isDisabled());
    await page.keyboard.press("Escape");
    await dialog(page).waitFor({ state: "hidden" });
    check(`${tag}: still one successful and one refused request only`, server.sent.length === 2);
    await context.close();
  }

  // ---- A login without the rename route ------------------------------------------
  {
    const tag = `customer without rename ${width}`;
    const server = makeServer(noRenameSession);
    const { context, page } = await open(server, width, "public_html");
    const items = await menuFor(page, "index.php");
    check(`${tag}: no Move… (nor Rename) in the menu`, !items.includes("Move…") && !items.includes("Rename"), items.join(" | "));
    check(`${tag}: Find is still there`, await findInput(page).isVisible());
    await context.close();
  }

  // ---- The whole move by keyboard only ------------------------------------------
  {
    const tag = `keyboard ${width}`;
    const server = makeServer(customerSession);
    const { context, page } = await open(server, width, "public_html");
    const tabTo = async (want, limit = 60) => {
      for (let i = 0; i < limit; i += 1) {
        if (await page.evaluate((w) => { const a = document.activeElement; return Boolean(a && a.matches(w)); }, want)) return true;
        await page.keyboard.press("Tab");
      }
      return false;
    };
    check(`${tag}: Tab reaches the field`, await tabTo('[data-testid="files-find-input"]'));
    await page.keyboard.type("wp-config");
    await row(page, "wp-config.php").waitFor();
    check(`${tag}: Tab reaches the entry's menu`, await tabTo('[data-testid="file-row"][data-name="wp-config.php"] [data-testid="entry-actions"]'));
    await page.keyboard.press("Enter");
    await page.getByRole("menu").waitFor();
    await settled(page);
    let highlighted = "";
    for (let i = 0; i < 6 && highlighted !== "Move…"; i += 1) {
      await page.keyboard.press("ArrowDown");
      highlighted = await page.evaluate(() => document.activeElement?.textContent?.trim() ?? "");
    }
    check(`${tag}: arrow keys reach Move…`, highlighted === "Move…", highlighted);
    await page.keyboard.press("Enter");
    await dialog(page).locator('[data-testid="move-folders"]').waitFor();
    await settled(page);
    check(`${tag}: Tab reaches the folder images`, await tabTo('[data-testid="move-folder"][data-name="images"]', 20));
    await page.keyboard.press("Enter");
    await page.waitForFunction(() => document.querySelector('[data-testid="move-current"]')?.textContent === "images");
    await dialog(page).locator('[data-testid="move-folders"]').waitFor();
    await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "move-folder", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: after opening a folder focus is on its first folder`, (await activeTestId(page)) === "move-folder", await activeTestId(page));
    check(`${tag}: Tab reaches the folder 2025`, await tabTo('[data-testid="move-folder"][data-name="2025"]', 20));
    await page.keyboard.press("Enter");
    await page.waitForFunction(() => document.querySelector('[data-testid="move-current"]')?.textContent === "2025");
    await dialog(page).locator('[data-testid="move-no-folders"]').waitFor();
    check(`${tag}: Tab reaches Move here`, await tabTo('[data-testid="move-submit"]', 20));
    await page.keyboard.press("Enter");
    await page.getByTestId("files-moved").waitFor();
    check(`${tag}: the keyboard move sent the right request`, JSON.stringify(server.sent.at(-1)?.body) === JSON.stringify({ path: "public_html/wp-config.php", to: "public_html/images/2025/wp-config.php" }));
    await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "files-moved-open", undefined, { timeout: 3000 }).catch(() => {});
    check(`${tag}: focus lands on the link to the destination`, (await activeTestId(page)) === "files-moved-open", await activeTestId(page));
    await page.keyboard.press("Enter");
    await page.waitForFunction(() => document.querySelector('[data-testid="files-current"]')?.textContent === "2025");
    await row(page, "wp-config.php").waitFor();
    check(`${tag}: Enter on the link opens the destination`, await row(page, "wp-config.php").count() === 1);
    await context.close();
  }
}

await browser.close();
check("no page errors or unexpected console errors", errors.length === 0, errors.slice(0, 5).join(" | "));
console.log(`\n${pass} passed, ${fail} failed`);
process.exit(fail ? 1 : 0);
