// Browser proof for unit u02-panel-words (batch ux-plain-words): the screens
// whose sentences changed show the new words, and no retired word, in the
// text a person sees, as the reader who sees them, at 1440 px and 390 px,
// with no horizontal scroll; a customer makes no request the route table
// refuses. Stand-in API answers only (every /api/ request is answered in the
// browser with synthetic JSON); no panel server, no broker, no dev VM.
// Names are example.com; the CSRF value is 43 letters "c".
//
//   NODE_PATH=/opt/node22/lib/node_modules node panel-words-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) { console.error("usage: node panel-words-proof.mjs <origin> <out-dir> <customer-routes.json>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// The retired words, as the guard test (web/src/lib/panel-words.test.mjs)
// holds them, checked against visible text.
const retired = /\bwhoever (runs|gave)\b|\baccount service\b|\bbroker\b|\brestic\b|\boperators?\b|\bnative\b|\binventory\b|\bscheduled (jobs?|tasks?)\b|(?<!\bstatic[ -])\bsites?\b(?! title)/i;

// ---- Synthetic data ---------------------------------------------------------
const gib = 1024 ** 3;
const hid = (n) => `${n.toString(16).padStart(2, "0")}${"a".repeat(30)}`;
const website = (n, domain, change = {}) => ({
  account_id: hid(n), username: `acct${n}`, domain, kind: "php", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "",
  url: `https://${domain}/`, admin_url: "", created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(0.4 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: gib, traffic_complete: true },
  aliases: [], redirect_count: 0, ...change,
});
const sites = () => [website(1, "alpha.example.com"), website(2, "bravo.example.com", { kind: "wordpress", wordpress_version: "6.8", admin_url: "https://bravo.example.com/wp-admin/" }),
  website(3, "recover.example.com", { state: "recovery_required" }), website(4, "folder.example.com", { site_folder_changed: true })];
const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-31T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const problem = (status, title, detail, error = "") => ({ type: "about:blank", title, status, ...(detail ? { detail } : {}), ...(error ? { error } : {}) });
const storage = { ready: false, public_key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFakeFakeFakeFakeFakeFakeFakeFakeFakeFakeFake sifruno-backup", configured: false, target: null, password_saved: false, nightly_at: "02:30", timezone: "UTC", last_drill: null, last_prune: null };

// fail: route key -> [status, body]; preview: inject the public-demo meta.
async function serve(page, who, w = {}) {
  const requests = [];
  if (w.preview) await page.route((url) => url.origin === origin && !url.pathname.startsWith("/api/") && !/\.[a-z0-9]+$/i.test(url.pathname), async (route) => {
    const response = await route.fetch();
    const body = (await response.text()).replace("<head>", '<head><meta name="sifruno-public-preview" content="1">');
    await route.fulfill({ response, body, headers: { ...response.headers(), "content-type": "text/html" } });
  });
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const key = routeOf(method, path);
    requests.push({ method, path, key, access: key ? table[key] : undefined });
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const limited = who.role === "customer";
    if (w.fail && key && w.fail[key]) { const [status, body] = w.fail[key]; return json(status, body, "application/problem+json"); }
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, who);
    if (path === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (limited && key && table[key] === "adminOnly") return json(403, problem(403, "Forbidden", "Your login cannot use this part of the panel.", "customer_not_allowed"), "application/problem+json");
    if (path === "/api/v1/host-contact") return json(200, { name: "", email: "", phone: "", url: "", revision: 1 });
    if (path === "/api/v1/session/customers") return json(200, { items: [], capacity: 500 });
    const all = sites();
    const own = limited ? all.slice(0, 2) : all;
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: own });
    const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})$/.exec(path);
    const site = m ? own.find((s) => s.account_id === m[1]) : undefined;
    if (site && method === "GET") { const { usage, ...rest } = site; return json(200, { ...rest, php_versions: ["8.2", "8.3"], php_installable: [] }); }
    if (path === "/api/v1/websites/backup-storage") return json(200, storage);
    if (path === "/api/v1/sites" && method === "GET") return json(200, { items: [] });
    if (path === "/api/v1/accounts/capability") return json(200, { available: true, reason: "ready", backend: "linux", restrictions: [] });
    return json(404, problem(404, "Not Found", "The stand-in has no answer for this request."), "application/problem+json");
  });
  return requests;
}

// ---- Checks -----------------------------------------------------------------
let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();

// One screen as one reader: open it, wait for the marker, check the words,
// the scroll and the requests, take a screenshot.
async function screen({ name, who, path, width, marker, expect = [], w = {}, act, technical }) {
  const context = await browser.newContext({ viewport: { width, height: width === 390 ? 844 : 1000 }, colorScheme: "light", reducedMotion: "reduce" });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(`${name} ${width}: ${e.message}`));
  const requests = await serve(page, who, w);
  const tag = `${name}, ${width} px`;
  try {
    await page.goto(`${origin}${path}`);
    await page.getByText(marker, { exact: false }).first().waitFor({ timeout: 15000 });
    if (act) await act(page);
    await page.waitForTimeout(300);
    const visible = await page.evaluate(() => document.body.innerText);
    for (const words of expect) check(`${tag}: shows "${words}"`, visible.includes(words), visible.slice(0, 400).replace(/\n/g, " | "));
    const found = visible.split("\n").filter((line) => retired.test(line));
    check(`${tag}: no retired word in the visible text`, found.length === 0, found.join(" | "));
    if (technical) {
      const all = await page.evaluate(() => document.body.textContent ?? "");
      check(`${tag}: the internal name sits under Technical details ("${technical}")`, all.includes(technical) && !visible.includes(technical));
    }
    const scroll = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    check(`${tag}: no horizontal scroll`, scroll <= 1, `overflow ${scroll}px`);
    if (who.role === "customer") {
      const shellReads = /^GET \/api\/v1\/(platform|server|services)$/;
      const refused = requests.filter((r) => r.key && !customerRoutes.includes(r.key) && !shellReads.test(r.key));
      const shell = [...new Set(requests.filter((r) => r.key && shellReads.test(r.key)).map((r) => r.key))];
      if (shell.length) console.log(`OBSERVED  ${tag}: the shell also asked ${shell.join(", ")} (refused for a customer by the table; not this unit's code)`);
      check(`${tag}: a customer makes no request the route table refuses`, refused.length === 0, refused.map((r) => r.key).join(", "));
    }
    await page.screenshot({ path: join(outDir, `${name}-${width}.png`), fullPage: true });
  } catch (e) {
    check(`${tag}: opened`, false, String(e.message).split("\n")[0]);
    await page.screenshot({ path: join(outDir, `${name}-${width}-FAILED.png`), fullPage: true }).catch(() => {});
  }
  await context.close();
}

const unavailable = (status = 503) => [status, problem(status, "Service Unavailable")];
for (const width of [1440, 390]) {
  // Websites list: the Type column, admin and customer.
  await screen({ name: "websites-admin", who: adminSession, path: "/websites", width, marker: "alpha.example.com", expect: ["PHP website"] });
  await screen({ name: "websites-customer", who: customerSession, path: "/websites", width, marker: "alpha.example.com", expect: ["PHP website"] });
  // The list fails with a 503 and no detail: the internal name is technical.
  await screen({ name: "websites-503-admin", who: adminSession, path: "/websites", width, marker: "not available right now", w: { fail: { "GET /api/v1/websites/sites": unavailable() } },
    expect: ["A part of the server that this needs is not available right now."], technical: "account service or the website setup service" });
  await screen({ name: "websites-503-customer", who: customerSession, path: "/websites", width, marker: "not available right now", w: { fail: { "GET /api/v1/websites/sites": unavailable() } },
    expect: ["A part of the server that this needs is not available right now.", "contact your host"], technical: "account service or the website setup service" });
  // A website's Settings tab, admin: the folder notices.
  await screen({ name: "settings-recovery-admin", who: adminSession, path: `/websites/sites/${hid(3)}/settings`, width, marker: "needs a check",
    expect: ["The Panel helper found a change it did not make", "Otherwise check the hosting account on the server."] });
  await screen({ name: "settings-folder-admin", who: adminSession, path: `/websites/sites/${hid(4)}/settings`, width, marker: "folder was changed",
    expect: ["The website's folder was changed from inside the hosting account.", "this website cannot change, and the website may not load", "Ask the website's owner"] });
  // Server › Backups when the backup program is missing.
  await screen({ name: "backup-storage-not-ready", who: adminSession, path: "/server/backups", width, marker: "No backup can run",
    expect: ["The backup program is missing, or is not the version the panel needs.", "it installs the version the panel needs"], technical: "restic is missing" });
  // Updates when the server answers 503 without detail.
  await screen({ name: "updates-503", who: adminSession, path: "/updates", width, marker: "not available right now", w: { fail: { "GET /api/v1/updates": unavailable() } },
    expect: ["A part of the server that this needs is not available right now."], technical: "account service is not running" });
  // The older screens under More, admin only, with no static sites.
  await screen({ name: "static-sites", who: adminSession, path: "/websites/static", width, marker: "Static site list",
    expect: ["Static site list", "Import static site ZIP", "No static sites yet. Create one or import a static site ZIP to get started."] });
  await screen({ name: "static-sites-import", who: adminSession, path: "/websites/static", width, marker: "Static site list",
    act: async (page) => { await page.getByRole("button", { name: "Import static site ZIP", exact: true }).click(); await page.getByRole("dialog").waitFor(); },
    expect: ["This accepts static site ZIPs made by Sifruno only; cPanel backup files are not compatible.", "Static site ZIP"] });
  await screen({ name: "static-backups", who: adminSession, path: "/websites/backups", width, marker: "Import static site ZIP", expect: ["Import static site ZIP"] });
  await screen({ name: "static-files", who: adminSession, path: "/websites/static/files", width, marker: "Static sites (old) to manage",
    expect: ["Create a static site in Static sites (old) to manage its files."] });
  await screen({ name: "hosting-accounts-503", who: adminSession, path: "/customers/accounts", width, marker: "Panel helper is not available",
    w: { fail: { "GET /api/v1/accounts": unavailable() } }, expect: ["The Panel helper is not available. No hosting account change was confirmed."] });
  // The public demo's tour (preview build only), its Backups and Websites notes.
  for (const [tab, note] of [["Backups", "In the private panel, Backups manages static site ZIPs made by Sifruno."], ["Websites", "In the private panel, Websites connects website records, file content and ZIP snapshots."]])
    await screen({ name: `tour-${tab.toLowerCase()}`, who: { authenticated: false }, path: "/tour", width, marker: "Panel tour", w: { preview: true },
      act: async (page) => { await page.getByRole("tab").filter({ hasText: tab }).first().click(); await page.getByText(note).waitFor(); },
      expect: [note] });
}
check("no page errors", errors.length === 0, errors.join(" | "));
await browser.close();
console.log(`TOTAL ${pass} PASS, ${fail} FAIL`);
process.exitCode = fail ? 1 : 0;
