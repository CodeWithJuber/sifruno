// Browser proof for files-copy: a website's Files page offers "Copy to…" in
// a file's or folder's menu and "Copy…" beside Move for ticked entries,
// asks for the destination in Move's folder picker, names what cannot go
// there before sending, shows that it is working, then one line that says
// what was copied and links to where. A refusal is the server's own
// sentence with the code under Technical details. Admin and customer,
// 1440 and 390 px.
//
// Stand-in API answers only, in the browser: synthetic JSON in the shapes
// web/src/lib/files-api.ts accepts. The copy route answers as
// internal/api/website_files.go does: body exactly {path, names, to}, a
// WebsiteFileCopied answer, and for a taken name the filesCopyTakenName
// sentence read from that file. No panel server, root broker or helper is
// involved. Nothing here is a secret: the CSRF token is 43 letters "c", the
// ids are 32 letters "a", names are example.com.
//
//   NODE_PATH=<node_modules with playwright> node copy-proof.mjs <origin> <out-dir> <worktree>
// CHROME_PATH, when set, is the browser to drive instead of Playwright's own.
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, worktree] = process.argv.slice(2);
if (!origin || !outDir || !worktree) { console.error("usage: node copy-proof.mjs <origin> <out-dir> <worktree>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(join(worktree, "web/src/lib/customer-routes.json"), "utf8"));
const customerRoutes = Object.keys(table).filter((r) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[r]));
const copyRoute = "POST /api/v1/websites/sites/{account_id}/files/copy";
if (table[copyRoute] !== "ownWebsite") { console.error("the customer table does not open the copy route"); process.exit(2); }
const go = readFileSync(join(worktree, "internal/api/website_files.go"), "utf8");
const takenText = (name) => JSON.parse(/filesCopyTakenName = ("(?:[^"\\]|\\.)*")/.exec(go)[1]).replace("%s", JSON.stringify(name));

const now = new Date("2026-12-19T10:00:00Z");
const gib = 1024 ** 3;
const accountId = "a".repeat(32);
const site = () => ({
  account_id: accountId, username: "sitea", domain: "bakery.example.com", kind: "wordpress", state: "active",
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
  "": { entries: [{ ...dir("public_html"), locked: "The folder the website serves. Change what is inside it." }, dir("backup"), file("notes.txt")] },
  "public_html": { entries: [dir("blog"), dir("images"), file("index.php"), file("notes.txt"), { name: "to-etc", type: "link", size: 0, mode: "0777", modified: when }] },
  "public_html/blog": { entries: [file("index.php")] },
  "public_html/images": { entries: [] },
  "backup": { entries: [file("notes.txt")] },
});

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-19T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const noCopySession = session({ username: "bob", role: "customer", routes: customerRoutes.filter((r) => r !== copyRoute) });
const problem = (status, detail, code) => ({ title: { 403: "Forbidden", 404: "Not Found", 409: "Conflict" }[status] ?? "Error", status, detail, ...(code ? { errors: [{ message: `account service: file operation failed: ${code}` }] } : {}) });

function makeServer(who) {
  const server = { who, tree: makeTree(), sent: [], delayMs: 0 };
  server.handle = async (r) => {
    const request = r.request();
    const url = new URL(request.url());
    const method = request.method();
    const json = (status, body) => r.fulfill({ status, contentType: status >= 400 ? "application/problem+json" : "application/json", headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const m = /^\/api\/v1\/websites\/sites\/([a-f0-9]{32})(\/.*)?$/.exec(url.pathname);
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, server.who);
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [site()] });
    if (url.pathname === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
    if (url.pathname === "/api/v1/websites/jobs") return json(200, { jobs: [] });
    if (!m || m[1] !== accountId) return json(404, problem(404, ""));
    const rest = m[2] ?? "";
    if (rest === "" && method === "GET") return json(200, { ...site(), php_versions: ["8.2", "8.3"], php_installable: [] });
    if (rest === "/sftp-keys") return json(200, { host: "bakery.example.com", port: 22, username: "sitea", folder: "public_html", keys: [], max_keys: 10, revision: 3, state: "active" });
    if (rest === "/files" && method === "GET") {
      const path = url.searchParams.get("path") ?? "";
      const f = server.tree[path];
      if (!f) return json(404, problem(404, "That file or folder is not there."));
      return json(200, { path, entries: f.entries, skipped: 0, truncated: false });
    }
    if (rest === "/files/copy" && method === "POST") {
      const body = request.postDataJSON();
      server.sent.push({ body, csrf: request.headers()["x-csrf-token"] === "c".repeat(43) });
      if (server.delayMs) await new Promise((done) => setTimeout(done, server.delayMs));
      if (Object.keys(body).sort().join(",") !== "names,path,to") return json(422, problem(422, "bad body"));
      const into = server.tree[body.to];
      const taken = body.names.find((n) => into.entries.some((e) => e.name === n));
      if (taken) return json(409, problem(409, takenText(taken), "exists"));
      for (const n of body.names) into.entries.push(server.tree[body.path].entries.find((e) => e.name === n));
      return json(200, { to: body.to, files: 3, folders: 1, bytes: 4096, links: 1, special: 0, unusable: 0 });
    }
    return json(404, problem(404, ""));
  };
  return server;
}

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch(process.env.CHROME_PATH ? { executablePath: process.env.CHROME_PATH } : {});
const host = `panel.example.test:${new URL(origin).port || "80"}`;
const baseURL = `http://${host}`;
const filesURL = (path) => `/websites/sites/${accountId}/files${path ? `?path=${encodeURIComponent(path)}` : ""}`;

async function open(server, width, path) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width}: pageerror: ${e.message}`));
  page.on("console", (msg) => { if (msg.type() === "error" && !/\b(403|404|409|422)\b|Failed to load resource/.test(msg.text())) errors.push(`${width}: console: ${msg.text()}`); });
  await context.route(`${baseURL}/**`, async (r) => {
    const url = new URL(r.request().url());
    if (url.pathname.startsWith("/api/")) return server.handle(r).catch((e) => { if (!/closed|disposed|handled/.test(e.message)) errors.push(`stand-in: ${e.message}`); });
    try { const response = await r.fetch({ url: `${origin}${url.pathname}${url.search}` }); await r.fulfill({ response }); } catch { /* context closed */ }
  });
  await page.goto(`${baseURL}${filesURL(path)}`);
  await page.locator('[data-testid="file-row"]').first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const dialogInside = (page) => page.evaluate(() => {
  const box = document.querySelector('[data-testid="files-dialog"]');
  if (!box) return "no dialog";
  const outer = box.getBoundingClientRect();
  if (outer.left < -1 || outer.right > innerWidth + 1) return `dialog ${Math.round(outer.left)}..${Math.round(outer.right)} of ${innerWidth}`;
  for (const el of box.querySelectorAll("*")) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0 || (r.width <= 1 && r.height <= 1)) continue;
    if (r.left < outer.left - 1 || r.right > outer.right + 1) return `${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} overflows`;
  }
  return "";
});
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
const shot = async (page, name) => { await settled(page); await page.waitForTimeout(150); await page.screenshot({ path: join(outDir, `${name}.png`) }); };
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
async function openCopy(page, name) {
  await row(page, name).getByTestId("entry-actions").click();
  await page.getByRole("menu").waitFor();
  await page.getByTestId("copy-entry").click();
  await dialog(page).locator('[data-testid="move-form"][data-job="copy"]').waitFor();
  await settled(page);
}
// Opens the home folder in the picker, then a folder in it.
async function chooseHomeFolder(page, name) {
  await dialog(page).getByTestId("move-crumb").first().click();
  await dialog(page).locator(`[data-testid="move-folder"][data-name="${name}"]`).waitFor();
  await dialog(page).locator(`[data-testid="move-folder"][data-name="${name}"]`).click();
  await dialog(page).getByTestId("move-current").filter({ hasText: name }).waitFor();
  // The checks need the folder's list.
  await dialog(page).locator('[data-testid="move-effect"], [data-testid="move-check"]').first().waitFor();
}

for (const width of [1440, 390]) {
  for (const [who, sessionValue] of [["admin", adminSession], ["customer", customerSession]]) {
    const tag = `${who} ${width}`;
    const server = makeServer(sessionValue);
    const { context, page } = await open(server, width, "public_html");

    const folderMenu = await menuItems(page, "blog");
    check(`${tag}: a folder's menu offers Copy to… after Move…`, folderMenu.indexOf("Copy to…") === folderMenu.indexOf("Move…") + 1, folderMenu.join(" | "));
    const fileMenu = await menuItems(page, "index.php");
    check(`${tag}: a file's menu offers Copy to…`, fileMenu.includes("Copy to…"), fileMenu.join(" | "));
    const linkActions = await row(page, "to-etc").getByTestId("entry-actions").count();
    const linkMenu = linkActions ? await menuItems(page, "to-etc") : [];
    check(`${tag}: a link offers no Copy`, !linkMenu.includes("Copy to…"), linkMenu.join(" | "));

    // One folder, from its menu, into /backup.
    await openCopy(page, "blog");
    const title = (await dialog(page).getByRole("heading").first().textContent()).trim();
    check(`${tag}: the dialog is titled for the copy`, title === "Copy blog", title);
    check(`${tag}: the folder being copied is not a destination`, await dialog(page).locator('[data-testid="move-folder"][data-name="blog"]').isDisabled());
    const same = await dialog(page).getByTestId("move-check").textContent();
    check(`${tag}: the same folder is refused before sending`, /already in \/public_html, and a copy never replaces anything\. Choose another folder\./.test(same) && await dialog(page).getByTestId("move-submit").isDisabled(), same);
    if (width === 390) await shot(page, `dialog-same-folder-${who}-${width}`);
    await chooseHomeFolder(page, "backup");
    const summary = (await dialog(page).getByTestId("move-summary").textContent()).replace(/\s+/g, " ");
    check(`${tag}: the summary says what will happen`, summary.includes("Copy 1 entry into /backup.") && summary.includes("The original stays where it is.") && summary.includes("nothing is left behind"), summary);
    check(`${tag}: the dialog fits the screen`, (await dialogInside(page)) === "", await dialogInside(page));
    await shot(page, `dialog-${who}-${width}`);
    server.delayMs = 1200;
    await dialog(page).getByTestId("move-submit").click();
    await dialog(page).getByTestId("copy-progress").waitFor();
    check(`${tag}: it says it is copying, and the button says so`, (await dialog(page).getByTestId("move-submit").textContent()).includes("Copying…"));
    await page.keyboard.press("Escape");
    check(`${tag}: the dialog stays open while it copies`, await dialog(page).isVisible());
    if (width === 1440 && who === "admin") await shot(page, `progress-${who}-${width}`);
    await dialog(page).waitFor({ state: "hidden", timeout: 10000 });
    server.delayMs = 0;
    const sent = server.sent.at(-1);
    check(`${tag}: one POST with exactly path, names and to, and the CSRF token`, JSON.stringify(sent?.body) === JSON.stringify({ path: "public_html", names: ["blog"], to: "backup" }) && sent.csrf, JSON.stringify(sent));
    const notice = (await page.getByTestId("files-notice").textContent()).replace(/\s+/g, " ");
    check(`${tag}: one line says what was copied, and what was left out`, notice.includes("Copied 3 files and 1 folder") && notice.includes("into /backup.") && notice.includes("1 link was left out."), notice);
    await page.getByTestId("files-notice").scrollIntoViewIfNeeded();
    await shot(page, `done-${who}-${width}`);

    // Two ticked, into a folder that already has one of the names.
    // The rows' boxes follow the count as React gets to them (a deferred
    // value), so the bar's count is what is waited on.
    await row(page, "index.php").getByTestId("file-select").click();
    await page.locator('[data-testid="files-select-bar"][data-count="1"]').waitFor();
    await row(page, "notes.txt").getByTestId("file-select").click();
    await page.locator('[data-testid="files-select-bar"][data-count="2"]').waitFor();
    const bar = await page.getByTestId("files-select-bar").locator("button").evaluateAll((list) => list.map((b) => b.textContent.trim()));
    check(`${tag}: the selection bar offers Copy… beside Move…`, bar.indexOf("Copy…") === bar.indexOf("Move…") + 1, bar.join(" | "));
    await page.getByTestId("files-selected-copy").focus();
    await page.keyboard.press("Enter");
    await dialog(page).locator('[data-testid="move-form"][data-job="copy"]').waitFor();
    await chooseHomeFolder(page, "backup");
    const refusals = await dialog(page).getByTestId("move-refusal").allTextContents();
    check(`${tag}: a name the folder already has is named before sending`, refusals.length === 1 && refusals[0].startsWith("notes.txt: /backup already has"), refusals.join(" | "));
    check(`${tag}: nothing is sent while a name cannot go there`, await dialog(page).getByTestId("move-submit").isDisabled());
    if (width === 390) await shot(page, `refusal-${who}-${width}`);
    await dialog(page).getByTestId("move-leave-out").click();
    await dialog(page).getByTestId("move-summary").filter({ hasText: "Copy 1 entry into /backup." }).waitFor();
    // The server's own refusal: a taken name it found and the list did not show.
    server.tree.backup.entries.push(file("index.php"));
    await dialog(page).getByTestId("move-submit").click();
    await dialog(page).getByTestId("dialog-problem").waitFor();
    const refused = (await dialog(page).getByTestId("dialog-problem").textContent()).replace(/\s+/g, " ");
    check(`${tag}: the server's refusal names the taken name, what to do, and keeps the code under Technical details`, refused.includes('"index.php" is already in the folder you chose') && refused.includes("Technical details"), refused.slice(0, 200));
    await shot(page, `server-refusal-${who}-${width}`);
    check(`${tag}: no sideways scroll`, await noOverflow(page));
    await context.close();
  }
}

// A login without the copy route is offered no Copy anywhere.
{
  const server = makeServer(noCopySession);
  const { context, page } = await open(server, 390, "public_html");
  const items = await menuItems(page, "blog");
  check("customer without the copy route: no Copy to… in the menu", !items.includes("Copy to…"), items.join(" | "));
  await row(page, "index.php").getByTestId("file-select").click().catch(() => {});
  await page.waitForTimeout(300);
  check("customer without the copy route: no Copy… in the selection bar", (await page.getByTestId("files-selected-copy").count()) === 0);
  await context.close();
}

await browser.close();
for (const e of errors) console.log(`ERROR ${e}`);
console.log(`${pass} passed, ${fail} failed, ${errors.length} page errors`);
process.exit(fail || errors.length ? 1 : 0);
