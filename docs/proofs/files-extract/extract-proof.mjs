// Browser proof for batch files-extract, unit u01, after the re-review
// fixes (fix2: the denied line says to extract again with replacing on, by
// the dialog's own label; the permission and no_space refusals are read
// from website_files.go as before): a website's Files page
// offers Extract on archive rows (in the row's menu), asks where (a new
// folder next to the archive, or this folder) and whether to replace files,
// shows that it is working, then one line that says what was written and
// what was not; every refusal is the server's own sentence with the code
// under Technical details. Admin and customer, 1440 and 390 px.
//
// Stand-in API answers only, in the browser: synthetic JSON in the shapes
// web/src/lib/files-api.ts and websites-api.ts accept. The extract route
// answers as internal/api/website_files.go does: body exactly
// {path, to, overwrite}, a WebsiteFileExtracted answer, and for a refusal
// the detail text of extractErrorText, read from that file here, with
// errors[0].message "account service: file operation failed: <code>" as
// huma writes it. No panel server, root broker or helper is involved.
// Nothing here is a secret: the CSRF token is 43 letters "c", the ids are 32
// letters "a", names are example.com.
//
//   NODE_PATH=<global node_modules> node extract-proof.mjs <origin> <out-dir> <worktree>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, worktree] = process.argv.slice(2);
if (!origin || !outDir || !worktree) { console.error("usage: node extract-proof.mjs <origin> <out-dir> <worktree>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(join(worktree, "web/src/lib/customer-routes.json"), "utf8"));
const customerRoutes = Object.keys(table).filter((r) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[r]));
const extractRoute = "POST /api/v1/websites/sites/{account_id}/files/extract";
if (table[extractRoute] !== "ownWebsite") { console.error("the customer table does not open the extract route"); process.exit(2); }

// The server's own sentences, as internal/api/website_files.go has them.
const go = readFileSync(join(worktree, "internal/api/website_files.go"), "utf8");
const codes = { NotArchive: "not_archive", Unsafe: "unsafe_entry", TooMany: "too_many", TooLarge: "too_large", Exists: "exists", IsLink: "is_link", IsAFolder: "is_a_folder", NotAFolder: "not_a_folder", NotAFile: "not_a_file", NotFound: "not_found", Changed: "changed", Permission: "permission", Quota: "quota", NoSpace: "no_space", Locked: "locked" };
const block = go.slice(go.indexOf("var extractErrorText"), go.indexOf("}\n\n", go.indexOf("var extractErrorText")));
const refusals = [...block.matchAll(/sitefiles\.Err(\w+):\s*\{(\d+), "((?:[^"\\]|\\.)*)"\}/g)].map(([, name, status, detail]) => ({ code: codes[name], status: Number(status), detail: JSON.parse(`"${detail}"`) }));
if (refusals.length !== 15 || refusals.some((r) => !r.code)) { console.error(`read ${refusals.length} refusals from website_files.go`); process.exit(2); }
const suspendedText = JSON.parse(/filesSuspended\s+= ("(?:[^"\\]|\\.)*")/.exec(go)[1]);
const titles = { 403: "Forbidden", 404: "Not Found", 409: "Conflict", 413: "Request Entity Too Large", 422: "Unprocessable Entity", 507: "Insufficient Storage" };

// ---- Synthetic data ---------------------------------------------------------------

const now = new Date("2026-12-12T10:00:00Z");
const gib = 1024 ** 3;
const accountId = "a".repeat(32);
const site = (state = "active") => ({
  account_id: accountId, username: "sitea", domain: "bakery.example.com", kind: "wordpress", state,
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "https://bakery.example.com/", admin_url: "https://bakery.example.com/wp-admin/", created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false },
  aliases: [], redirect_count: 0,
});
const when = "2026-12-01T09:00:00Z";
let versionSeq = 0;
const file = (name, size = 1200) => ({ name, type: "file", size, mode: "0644", modified: when, version: (++versionSeq).toString(16).padStart(16, "0") });
const dir = (name) => ({ name, type: "folder", size: 0, mode: "0755", modified: when });
const makeTree = () => ({
  "": { entries: [{ ...dir("public_html"), locked: "The folder the website serves. Change what is inside it." }, file("notes.txt")] },
  "public_html": { entries: [dir("images"), dir("backup"), file("shop.zip", 5_400_000), file("backup.tgz", 22_000_000), file("theme.tar", 900_000), file("index.php"), file("notes.txt"), file("dump.sql.gz", 40_000)] },
  "public_html/images": { entries: [] },
  "public_html/backup": { entries: [] },
});

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-12T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const noExtractSession = session({ username: "bob", role: "customer", routes: customerRoutes.filter((r) => r !== extractRoute) });
const problem = (status, detail, code) => ({ $schema: "http://panel.example.test/schemas/ErrorModel.json", title: titles[status] ?? "Error", status, detail, ...(code ? { errors: [{ message: `account service: file operation failed: ${code}` }] } : {}) });

// ---- The stand-in server ----------------------------------------------------------

function makeServer(who, state = "active") {
  const server = { who, state, tree: makeTree(), sent: [], refuse: undefined, result: undefined, delayMs: 0 };
  const parent = (p) => p.includes("/") ? p.slice(0, p.lastIndexOf("/")) : "";
  const base = (p) => p.slice(p.lastIndexOf("/") + 1);
  server.handle = async (r) => {
    const request = r.request();
    const url = new URL(request.url());
    const method = request.method();
    const json = (status, body) => r.fulfill({ status, contentType: status >= 400 ? "application/problem+json" : "application/json", headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const m = /^\/api\/v1\/websites\/sites\/([a-f0-9]{32})(\/.*)?$/.exec(url.pathname);
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, server.who);
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [site(server.state)] });
    if (url.pathname === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
    if (url.pathname === "/api/v1/websites/jobs") return json(200, { jobs: [] });
    if (!m || m[1] !== accountId) return json(404, problem(404, ""));
    const rest = m[2] ?? "";
    if (rest === "" && method === "GET") return json(200, { ...site(server.state), php_versions: ["8.2", "8.3"], php_installable: [] });
    if (rest === "/sftp-keys") return json(200, { host: "bakery.example.com", port: 22, username: "sitea", folder: "public_html", keys: [], max_keys: 10, revision: 3, state: server.state });
    if (rest === "/files" && method === "GET") {
      const path = url.searchParams.get("path") ?? "";
      const f = server.tree[path];
      if (!f) return json(404, problem(404, "That file or folder is not there."));
      return json(200, { path, entries: f.entries, skipped: 0, truncated: false });
    }
    if (rest === "/files/extract" && method === "POST") {
      const body = request.postDataJSON();
      server.sent.push({ body, csrf: request.headers()["x-csrf-token"] === "c".repeat(43), json: request.headers()["content-type"] === "application/json" });
      if (server.delayMs) await new Promise((done) => setTimeout(done, server.delayMs));
      if (server.who.role === "customer" && !server.who.routes.includes(extractRoute)) return json(403, problem(403, "Your login cannot use this part of the panel."));
      if (Object.keys(body).sort().join(",") !== "overwrite,path,to" || typeof body.path !== "string" || typeof body.to !== "string" || typeof body.overwrite !== "boolean") return json(422, problem(422, "bad body"));
      if (server.state !== "active") return json(409, problem(409, suspendedText));
      if (server.refuse) return json(server.refuse.status, problem(server.refuse.status, server.refuse.detail, server.refuse.code));
      const isNew = !server.tree[body.to];
      if (isNew) { server.tree[parent(body.to)].entries.push(dir(base(body.to))); server.tree[body.to] = { entries: [] }; }
      const result = { files: 214, folders: 31, replaced: 0, bytes: 5_812_311, links: 2, special: 0, unusable: 0, not_placed: 0, denied: 0, ...server.result };
      return json(200, { $schema: "http://panel.example.test/schemas/WebsiteFileExtracted.json", path: body.to, new_folder: isNew, ...result });
    }
    return json(404, problem(404, ""));
  };
  return server;
}

// ---- Checks -----------------------------------------------------------------------

let pass = 0, fail = 0;
const shots = [];
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();
const host = `panel.example.test:${new URL(origin).port || "80"}`;
const baseURL = `http://${host}`;
const filesURL = (path) => `/websites/sites/${accountId}/files${path ? `?path=${encodeURIComponent(path)}` : ""}`;

async function open(server, width, path) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(403|404|409|413|422|507)\b|Failed to load resource/.test(m.text())) errors.push(`${width}: console: ${m.text()}`); });
  await context.route(`${baseURL}/**`, async (r) => {
    const url = new URL(r.request().url());
    if (url.pathname.startsWith("/api/")) return server.handle(r).catch((e) => { if (!/closed|disposed|handled/.test(e.message)) errors.push(`stand-in: ${e.message}`); });
    try { const response = await r.fetch({ url: `${origin}${url.pathname}${url.search}` }); await r.fulfill({ response }); } catch { /* context closed */ }
  });
  await page.goto(`${baseURL}${filesURL(path)}`);
  await page.locator('[data-testid="file-row"], [data-testid="files-empty"]').first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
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
    const cs = getComputedStyle(el);
    if (cs.clipPath === "inset(50%)" && r.width <= 1 && r.height <= 1) continue;
    if (r.left < outer.left - 1 || r.right > outer.right + 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} vs ${Math.round(outer.left)}..${Math.round(outer.right)}`);
  }
  return out.slice(0, 5);
}, selector);
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
const shot = async (page, name) => { await settled(page); await page.waitForTimeout(150); await page.screenshot({ path: join(outDir, `${name}.png`) }); shots.push(`${name}.png`); };
const row = (page, name) => page.locator(`[data-testid="file-row"][data-name="${name}"]`);
const dialog = (page) => page.locator('[data-testid="files-dialog"]');
async function menuItems(page, name) {
  await row(page, name).getByTestId("entry-actions").click();
  await page.getByRole("menu").waitFor();
  await settled(page);
  const items = await page.getByRole("menu").locator('[role="menuitem"]').evaluateAll((list) => list.map((i) => i.textContent.trim()));
  await page.keyboard.press("Escape");
  await page.getByRole("menu").waitFor({ state: "hidden" });
  return items;
}
async function openExtract(page, name) {
  await row(page, name).getByTestId("entry-actions").click();
  await page.getByRole("menu").waitFor();
  await page.getByTestId("extract-entry").click();
  await dialog(page).getByTestId("extract-form").waitFor();
  await settled(page);
}
const technical = async (page) => {
  const alert = dialog(page).getByTestId("dialog-problem");
  await alert.locator("summary").click();
  return (await alert.locator("details div").textContent()).trim();
};

for (const width of [1440, 390]) {
  for (const [who, sessionValue] of [["admin", adminSession], ["customer", customerSession]]) {
    const tag = `${who} ${width}`;
    const server = makeServer(sessionValue);
    const { context, page } = await open(server, width, "public_html");

    // ---- The action ------------------------------------------------------------------
    const zipMenu = await menuItems(page, "shop.zip");
    check(`${tag}: shop.zip's menu offers Extract… first`, zipMenu[0] === "Extract…", zipMenu.join(", "));
    check(`${tag}: backup.tgz and theme.tar offer Extract…`, (await menuItems(page, "backup.tgz")).includes("Extract…") && (await menuItems(page, "theme.tar")).includes("Extract…"));
    check(`${tag}: index.php, dump.sql.gz and a folder do not`, !(await menuItems(page, "index.php")).includes("Extract…") && !(await menuItems(page, "dump.sql.gz")).includes("Extract…") && !(await menuItems(page, "images")).includes("Extract…"));
    await row(page, "shop.zip").getByTestId("entry-actions").click();
    await page.getByRole("menu").waitFor();
    await shot(page, `action-${who}-${width}`);
    await page.keyboard.press("Escape");
    await page.getByRole("menu").waitFor({ state: "hidden" });

    // ---- The dialog --------------------------------------------------------------------
    await openExtract(page, "shop.zip");
    const d = dialog(page);
    check(`${tag}: the dialog is titled "Extract shop.zip"`, (await d.getByRole("heading").first().textContent()).trim() === "Extract shop.zip");
    check(`${tag}: it says links and devices are never extracted and a failure keeps nothing`, /^Links and devices in the archive are never extracted/.test(await d.getByTestId("extract-rules").textContent()) && /nothing is kept/.test(await d.getByTestId("extract-rules").textContent()));
    check(`${tag}: a new folder is chosen, named after the archive`, (await d.getByTestId("extract-new").getAttribute("aria-checked")) === "true" && (await d.getByTestId("extract-name").inputValue()) === "shop");
    check(`${tag}: it says where the files go`, /The files go into \/public_html\/shop\./.test(await d.textContent()));
    check(`${tag}: no Replace box for a new folder`, await d.getByTestId("extract-overwrite").count() === 0);
    check(`${tag}: the button says what it does`, (await d.getByTestId("extract-submit").textContent()).trim() === "Extract into the new folder");
    check(`${tag}: nothing sticks out of the dialog`, (await insideBox(page, '[data-testid="files-dialog"]')).length === 0, (await insideBox(page, '[data-testid="files-dialog"]')).join("; "));
    check(`${tag}: no sideways scroll with the dialog`, await noOverflow(page));
    await shot(page, `dialog-${who}-${width}`);

    // A name already here is refused before anything is sent.
    await d.getByTestId("extract-name").fill("images");
    await d.getByTestId("extract-submit").click();
    const nameError = await d.locator('[data-slot="field-error"]').textContent().catch(() => "");
    check(`${tag}: a taken name is refused in place, nothing sent`, /A file or folder named images is already here/.test(nameError) && server.sent.length === 0, nameError);
    await d.getByTestId("extract-name").fill("a/b");
    await d.getByTestId("extract-submit").click();
    check(`${tag}: a name with a slash is refused in place, nothing sent`, (await d.locator('[data-slot="field-error"]').count()) === 1 && server.sent.length === 0);
    if (who === "customer" && width === 390) await shot(page, `name-taken-${who}-${width}`);
    await d.getByTestId("extract-name").fill("shop");

    // ---- Working, then the result --------------------------------------------------------
    server.delayMs = 4000;
    await d.getByTestId("extract-submit").click();
    await d.getByTestId("extract-progress").waitFor();
    check(`${tag}: while it works the line says so and the button is busy`, /^Extracting shop\.zip\. A large archive can take a few minutes/.test(await d.getByTestId("extract-progress").textContent()) && /Extracting…/.test(await d.getByTestId("extract-submit").textContent()));
    // The spinner turns for as long as it works, so this shot does not wait
    // for animations to stop.
    await page.waitForTimeout(300);
    await page.screenshot({ path: join(outDir, `progress-${who}-${width}.png`) }); shots.push(`progress-${who}-${width}.png`);
    await page.keyboard.press("Escape");
    await page.waitForTimeout(300);
    const stillOpen = await d.isVisible(); const busyNow = await d.getByTestId("extract-progress").count();
    check(`${tag}: Escape does not close it while it works`, stillOpen && busyNow === 1 && server.sent.length === 1, `visible ${stillOpen}, progress ${busyNow}, sent ${server.sent.length}`);
    await d.waitFor({ state: "hidden", timeout: 10000 });
    server.delayMs = 0;
    check(`${tag}: one request, as the extract handler takes it`, server.sent.length === 1 && JSON.stringify(server.sent[0].body) === JSON.stringify({ path: "public_html/shop.zip", to: "public_html/shop", overwrite: false }) && server.sent[0].csrf && server.sent[0].json, JSON.stringify(server.sent[0]?.body));
    await page.getByTestId("files-notice").waitFor();
    const notice = await page.getByTestId("files-notice").textContent();
    check(`${tag}: the result line says what was written and what was not`, notice === "Extracted 214 files and 31 folders into /public_html/shop. 2 links were not extracted.", notice);
    await row(page, "shop").waitFor();
    check(`${tag}: the new folder is in the list`, await row(page, "shop").count() === 1);
    check(`${tag}: no sideways scroll after`, await noOverflow(page));
    await page.getByTestId("files-notice").scrollIntoViewIfNeeded();
    await page.evaluate(() => window.scrollBy(0, -120));
    await shot(page, `success-${who}-${width}`);

    // ---- Into this folder, replacing ------------------------------------------------------
    await openExtract(page, "backup.tgz");
    check(`${tag}: backup.tgz's new folder is backup-2 (backup is taken)`, (await d.getByTestId("extract-name").inputValue()) === "backup-2");
    await d.getByTestId("extract-here").click();
    check(`${tag}: choosing this folder offers Replace, unticked`, (await d.getByTestId("extract-overwrite").getAttribute("aria-checked")) === "false" && (await d.getByTestId("extract-submit").textContent()).trim() === "Extract here");
    await d.getByTestId("extract-overwrite").click();
    if (width === 390 || who === "admin") await shot(page, `dialog-here-${who}-${width}`);
    server.result = { files: 5, folders: 0, replaced: 3, links: 0 };
    await d.getByTestId("extract-submit").click();
    await d.waitFor({ state: "hidden", timeout: 10000 });
    check(`${tag}: replacing sends overwrite true into the archive's folder`, JSON.stringify(server.sent.at(-1).body) === JSON.stringify({ path: "public_html/backup.tgz", to: "public_html", overwrite: true }));
    await page.waitForFunction(() => /^Extracted 5 files into/.test(document.querySelector('[data-testid="files-notice"]')?.textContent ?? ""));
    const replacedNotice = await page.getByTestId("files-notice").textContent();
    check(`${tag}: the line counts the replaced files`, replacedNotice === "Extracted 5 files into /public_html. 3 of them replaced files that were already there.", replacedNotice);
    if (width === 390 && who === "customer") { await page.getByTestId("files-notice").scrollIntoViewIfNeeded(); await page.evaluate(() => window.scrollBy(0, -120)); await shot(page, `replaced-${who}-${width}`); }
    server.result = undefined;

    // ---- Kept out by the website's own permissions ------------------------------------------
    // A folder made read-only while the archive was extracted: the line
    // tells that apart from a folder that changed, and shows as attention.
    await openExtract(page, "backup.tgz");
    await d.getByTestId("extract-here").click();
    const replaceLabels = await d.locator("label").filter({ hasText: /^Replace files that are already there$/ }).count();
    check(`${tag}: the dialog's Replace option has the label the line names`, replaceLabels === 1, `${replaceLabels} labels`);
    server.result = { files: 4, folders: 0, replaced: 0, links: 0, not_placed: 1, denied: 3 };
    await d.getByTestId("extract-submit").click();
    await d.waitFor({ state: "hidden", timeout: 10000 });
    await page.waitForFunction(() => /^Extracted 4 files into/.test(document.querySelector('[data-testid="files-notice"]')?.textContent ?? ""));
    const deniedNotice = page.getByTestId("files-notice");
    const deniedText = await deniedNotice.textContent();
    check(`${tag}: denied and not placed are told apart, each with what to do`, deniedText === "Extracted 4 files into /public_html. 1 file or folder was not put in place because the folder changed while the archive was extracted. Reload the folder to see it as it is now. 3 files or folders were not put in place because the website's own permissions no longer allow adding files to the folder they go in. Change that folder's permissions in the file manager, then extract into the same folder again with “Replace files that are already there” ticked.", deniedText);
    check(`${tag}: a partial extract shows as attention`, (await deniedNotice.getAttribute("data-tone")) === "attention");
    check(`${tag}: no sideways scroll with the long line`, await noOverflow(page));
    if ((who === "customer" && width === 390) || (who === "admin" && width === 1440)) { await deniedNotice.scrollIntoViewIfNeeded(); await page.evaluate(() => window.scrollBy(0, -120)); await shot(page, `denied-${who}-${width}`); }
    server.result = undefined;

    // ---- Every refusal ----------------------------------------------------------------------
    for (const refusal of refusals) {
      server.refuse = refusal;
      await openExtract(page, "theme.tar");
      await d.getByTestId("extract-here").click();
      await d.getByTestId("extract-submit").click();
      await d.getByTestId("dialog-problem").waitFor({ timeout: 10000 });
      const alert = d.getByTestId("dialog-problem");
      const title = (await alert.locator('[data-slot="alert-title"]').textContent()).trim();
      const body = await alert.textContent();
      const tech = await technical(page);
      // A customer reads "your host" where the server hands a step to
      // "whoever runs this server" (serverWordsForCustomer in lib/your-host.ts).
      const words = who === "customer" ? refusal.detail.replace(/\b([Ww])hoever runs this server\b/g, (_, w) => w === "W" ? "Your host" : "your host") : refusal.detail;
      check(`${tag}: ${refusal.code} (${refusal.status}): what, why and next in words, the code under Technical details`,
        title === "Nothing was extracted." && body.includes(words) && new RegExp(`returned HTTP ${refusal.status} \\(.*\\); account service: file operation failed: ${refusal.code}$`).test(tech) && !body.replace(tech, "").includes("account service"), `${title} | ${tech}`);
      check(`${tag}: ${refusal.code}: the dialog stays open and fits`, await d.isVisible() && (await insideBox(page, '[data-testid="files-dialog"]')).length === 0 && await noOverflow(page));
      if ((who === "customer" && width === 390) || (who === "admin" && width === 1440)) await shot(page, `refusal-${refusal.code}-${who}-${width}`);
      await page.keyboard.press("Escape");
      await d.waitFor({ state: "hidden" });
    }
    server.refuse = undefined;
    await context.close();
  }
}

// ---- What the page leaves out ------------------------------------------------------------

{
  const server = makeServer(noExtractSession);
  const { context, page } = await open(server, 390, "public_html");
  const items = await menuItems(page, "shop.zip");
  check("customer without the extract route: no Extract… in the menu", !items.includes("Extract…"), items.join(", "));
  await context.close();
}
{
  const server = makeServer(adminSession, "suspended");
  const { context, page } = await open(server, 1440, "public_html");
  check("suspended website: no menu with Extract… (files are read-only)", await row(page, "shop.zip").getByTestId("entry-actions").count() === 0);
  await shot(page, "suspended-admin-1440");
  await context.close();
}

await browser.close();
check("no page errors or unexpected console errors", errors.length === 0, errors.slice(0, 5).join(" | "));
console.log(`\n${pass} passed, ${fail} failed`);
console.log(`screenshots (${shots.length}): ${shots.join(", ")}`);
process.exit(fail ? 1 : 0);
