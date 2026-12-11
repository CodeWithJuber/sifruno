// Browser proof for unit u03-server-words (batch ux-plain-words): four
// representative refusals of a customer-reachable route, as the reworded
// server now answers them, read by an admin and by a customer at 1440 px and
// 390 px.
//
//   A. SSH keys not offered (GET …/sftp-keys, 503)           Files tab, SFTP access
//   B. the server's disk is full (POST …/files/folder, 507)   Files tab, New folder
//   C. a hosting account that needs a check (GET …/cron, 503)  Cron jobs tab
//   D. the web server's configuration test failed (POST …/domain-add, 422)  Domains tab
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept. The
// refusals carry the server's sentences read from the Go source of this
// worktree (detail), and the internal name in errors[0].message, as huma
// writes them. No panel server, no account service, no dev VM. Nothing here
// is a secret: the CSRF value is 43 letters "c", names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node server-words-proof.mjs <origin> <out-dir> <worktree>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, tree] = process.argv.slice(2);
if (!origin || !outDir || !tree) { console.error("usage: node server-words-proof.mjs <origin> <out-dir> <worktree>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

// ---- The server's own sentences, from the Go source -------------------------

const go = (file) => readFileSync(join(tree, "internal/api", file), "utf8");
const goConst = (file, name) => {
  const m = new RegExp(`\\b${name}\\s+=\\s+"((?:[^"\\\\]|\\\\.)*)"`).exec(go(file));
  if (!m) throw new Error(`${name} not found in ${file}`);
  return JSON.parse(`"${m[1]}"`);
};
const goMap = (file, code) => {
  const m = new RegExp(`sitefiles\\.${code}:\\s+\\{\\d+, "((?:[^"\\\\]|\\\\.)*)"\\}`).exec(go(file));
  if (!m) throw new Error(`${code} not found in ${file}`);
  return JSON.parse(`"${m[1]}"`);
};
const goLiteral = (file, start) => {
  const m = new RegExp(`"(${start}(?:[^"\\\\]|\\\\.)*)"`).exec(go(file));
  if (!m) throw new Error(`"${start}…" not found in ${file}`);
  return JSON.parse(`"${m[1]}"`);
};
const said = {
  sftpMissing: goConst("sftp_keys.go", "sftpKeysMissing"),
  noSpace: goMap("website_files.go", "ErrNoSpace"),
  cronDamaged: goConst("site_tools.go", "cronDamaged"),
  // websites_domains.go is another unit's file; its sentence passes through
  // websiteChangeError (websites.go) unchanged.
  configTest: goLiteral("websites_domains.go", "The web server's configuration test failed with this change"),
};
const technical = {
  sftpMissing: "account service: no SSH key operations; update Sifruno, then restart the account service (sifruno-broker)",
  noSpace: "account service: file operation failed: no_space",
  cronDamaged: "account service: native account recovery required",
  configTest: "account service: web configuration rejected",
};

// ---- Synthetic data ----------------------------------------------------------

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
const second = (iso) => `${iso.slice(0, 19)}Z`;
const gib = 1024 ** 3;
const id = "a".repeat(32);
const site = {
  account_id: id, username: "bakery", domain: "bakery.example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "https://bakery.example.com/", admin_url: "https://bakery.example.com/wp-admin/", created_at: at(-24 * 36), revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: 2 * gib, disk_limit_bytes: 5 * gib, traffic_month: now.toISOString().slice(0, 7), traffic_bytes: gib, traffic_complete: true },
  aliases: [{ name: "www.bakery.example.com", https: "on" }], redirect_count: 0,
};
const detail = { ...site, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [] };
const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "bakery", role: "customer", routes: customerRoutes });
const folder = (path) => ({ path, skipped: 0, truncated: false, entries: path === ""
  ? [{ name: "public_html", type: "folder", size: 0, mode: "0755", modified: at(-30) }]
  : [{ name: "index.php", type: "file", size: 405, mode: "0644", modified: at(-30), version: "0123456789abcdef" }] });
const sftp = { host: "panel.example.com", port: 22, username: "bakery", folder: "public_html", keys: [], max_keys: 10, revision: 3, state: "active" };
const cron = { jobs: [], max_jobs: 50, server_time: second(at(0)), revision: 3, state: "active" };
const huma = (status, title, text, tech) => ({ title, status, detail: text, errors: [{ message: tech }] });
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };

function world(who, hostName, scenario) {
  return { who, hostName, scenario, requests: [], refused: [], unanswered: [] };
}

async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    w.requests.push({ method, path, name, access: name ? routes[name] : undefined });
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, title, key) => json(status, huma(status, title, said[key], technical[key]), "application/problem+json");
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (w.who.role === "customer" && !customerMay(name ? routes[name] : undefined)) { w.refused.push(`${method} ${path}`); return json(403, refusal); }
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, { name: w.hostName ?? "", email: w.hostName ? "help@example.com" : "", phone: "", url: "", revision: w.hostName ? 1 : 0 });
    if (path === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
    if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [site] });
    const base = `/api/v1/websites/sites/${id}`;
    if (!path.startsWith(base)) { w.unanswered.push(`${method} ${path}`); return json(404, { title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." }); }
    const rest = path.slice(base.length);
    if (method === "GET") {
      if (rest === "") return json(200, detail);
      if (rest === "/usage") return json(200, site.usage);
      if (rest === "/files") return json(200, folder(url.searchParams.get("path") ?? ""));
      if (rest === "/sftp-keys") return w.scenario === "A" ? problem(503, "Service Unavailable", "sftpMissing") : json(200, sftp);
      if (rest === "/cron") return w.scenario === "C" ? problem(503, "Service Unavailable", "cronDamaged") : json(200, cron);
    }
    if (method === "POST" && rest === "/files/folder" && w.scenario === "B") return problem(507, "Insufficient Storage", "noSpace");
    if (method === "POST" && rest === "/domain-add" && w.scenario === "D") return problem(422, "Unprocessable Entity", "configTest");
    w.unanswered.push(`${method} ${path}`);
    return json(404, { title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." });
  });
}

// ---- Checks --------------------------------------------------------------------

const checks = [];
const transcript = [];
const say = (line) => { console.log(line); transcript.push(line); };
const check = (label, ok, info = "") => { checks.push({ label, ok: Boolean(ok) }); say(`${ok ? "PASS" : "FAIL"}  ${label}${!ok && info ? ` (${info})` : ""}`); };
const tid = (name) => `[data-testid="${name}"]`;
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const flat = (s) => s.replace(/\s+/g, " ").trim();
const internalWords = /account service|\bbroker\b|hostbroker|journalctl|install\.sh|--[a-z]|\brestic\b/i;
const firstSentence = (s) => s.split(/(?<=[.!?])\s+/)[0];

const scenarios = [
  { id: "A", name: "SSH keys not offered (503)", tab: "files", alert: "sftp-problem", key: "sftpMissing",
    adminNext: /check the Sifruno services on this server/, act: async () => {} },
  { id: "B", name: "the server's disk is full (507)", tab: "files", alert: "dialog-problem", key: "noSpace",
    adminNext: null, act: async (page) => {
      await page.locator(tid("files-new-folder")).first().click();
      await page.locator(tid("name-input")).fill("assets");
      await page.keyboard.press("Enter");
    } },
  { id: "C", name: "a hosting account that needs a check (503)", tab: "cron", alert: "cron-problem", key: "cronDamaged",
    adminNext: /check the Sifruno services on this server/, act: async () => {} },
  { id: "D", name: "the web server's configuration test failed (422)", tab: "domains", alert: "domains-change-problem", key: "configTest",
    adminNext: /./, act: async (page) => {
      await page.locator(tid("open-add-domain")).first().click();
      await page.locator(tid("add-domain-input")).fill("shop.example.com");
      await page.keyboard.press("Enter");
    } },
];
const segment = { files: "/files", cron: "/cron", domains: "/domains" };

const browser = await chromium.launch();
const report = [];
for (const sc of scenarios) {
  say(`== ${sc.id}. ${sc.name}`);
  for (const role of ["admin", "customer"]) {
    for (const width of [1440, 390]) {
      // The customer's host has a name at 1440 px and none at 390 px, so both forms of the words are seen.
      const hostName = role === "customer" && width === 1440 ? "Example Hosting" : undefined;
      const label = `${sc.id} ${role} ${width} px${hostName ? " (host named)" : role === "customer" ? " (no host name)" : ""}`;
      const w = world(role === "admin" ? adminSession : customerSession, hostName, sc.id);
      const context = await browser.newContext({ viewport: { width, height: width < 600 ? 844 : 900 }, deviceScaleFactor: 2 });
      const page = await context.newPage();
      page.on("pageerror", (error) => say(`PAGE ERROR  ${String(error).slice(0, 300)}`));
      await serve(page, w);
      try {
        await page.goto(`${origin}/websites/sites/${id}${segment[sc.tab]}`, { waitUntil: "domcontentloaded" });
        await page.waitForLoadState("networkidle", { timeout: 6000 }).catch(() => {});
        await sc.act(page);
        const alert = page.locator(tid(sc.alert)).first();
        await alert.waitFor({ state: "visible", timeout: 15000 });
        await page.waitForTimeout(250);
        // What a person reads before opening Technical details.
        const visible = flat(await alert.innerText());
        const what = flat(await alert.locator('[data-slot="alert-title"]').first().innerText().catch(() => ""));
        const body = flat(await alert.locator('[data-slot="alert-description"] > div').first().innerText());
        const nextLine = /Next step: (.*)$/.exec(body)?.[1] ?? "";
        const why = flat(body.replace(/Next step: .*$/, ""));
        const server = said[sc.key];
        const host = hostName ? `${hostName} (your host)` : "your host";
        const expectWhy = role === "customer" ? server.replace(/Whoever runs this server/g, host[0].toUpperCase() + host.slice(1)).replace(/whoever runs this server/g, host) : server;
        check(`${label}: the reason is the server's sentence${role === "customer" ? ", with the host named for the customer" : ""}`, why === expectWhy, `got ${JSON.stringify(why)}`);
        const first = firstSentence(why);
        check(`${label}: the first-read sentence holds no internal name and no "whoever runs this server"`, !internalWords.test(first) && !/whoever runs this server/i.test(first), first);
        check(`${label}: nothing above Technical details names an internal part`, !internalWords.test(visible), internalWords.exec(visible)?.[0]);
        if (role === "customer") {
          check(`${label}: the customer never reads "whoever runs this server"`, !/whoever runs this server/i.test(visible));
          check(`${label}: no step only an admin can take`, !/Sifruno service|server's log|install|Check that Sifruno|Settings tab/i.test(visible), visible);
          check(`${label}: the step or the reason names the host`, `${why} ${nextLine}`.includes(host), `${why} | ${nextLine}`);
        } else {
          if (sc.adminNext) check(`${label}: the admin's next step is the admin's`, sc.adminNext.test(nextLine), nextLine);
          check(`${label}: the admin is not told about "your host"`, !/your host/i.test(visible));
        }
        check(`${label}: no horizontal scroll with Technical details closed`, await noOverflow(page));
        await page.screenshot({ path: join(outDir, `${sc.id}-${role}-${width}-closed.png`), fullPage: false });
        // Technical details by keyboard: focus the summary, press Enter.
        const summary = alert.locator("summary").first();
        await summary.focus();
        const focused = await page.evaluate(() => document.activeElement?.tagName === "SUMMARY");
        await page.keyboard.press("Enter");
        await page.waitForTimeout(150);
        const tech = flat(await alert.locator("details > div").first().innerText());
        check(`${label}: Technical details open from the keyboard and hold the internal name`, focused && tech.includes(technical[sc.key]), tech);
        const wide = await page.evaluate(() => [...document.querySelectorAll("body *")].filter((el) => { const r = el.getBoundingClientRect(); return r.width > 0 && r.right > innerWidth + 1; }).slice(0, 4).map((el) => `${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(el.getBoundingClientRect().right)} "${(el.textContent ?? "").trim().slice(0, 50)}"`));
        check(`${label}: no horizontal scroll with Technical details open`, await noOverflow(page), wide.join("; "));
        // The shell (web/src/shell/AppShell.tsx, not this unit's) reads the server's state before it
        // knows who is signed in when the panel is opened on 127.0.0.1, as here; the committed
        // proof docs/proofs/ux-flows-a/u03-website-page records the same. Those are told apart.
        if (role === "customer") {
          const shell = ["/api/v1/platform", "/api/v1/server", "/api/v1/services"];
          const fromPage = w.refused.filter((r) => !shell.includes(r.split(" ")[1].split("?")[0]));
          check(`${label}: the website's page made no request the route table refuses`, fromPage.length === 0, fromPage.join(", "));
          const fromShell = [...new Set(w.refused.filter((r) => !fromPage.includes(r)))];
          if (fromShell.length) say(`      OBSERVED  the shell's first readings before the session is known, refused: ${fromShell.join(", ")}`);
        }
        report.push({ scenario: sc.id, role, width, hostName: hostName ?? "", what, why, next: nextLine, technical: tech });
        await page.screenshot({ path: join(outDir, `${sc.id}-${role}-${width}.png`), fullPage: true });
        say(`      what: ${what}\n      why:  ${why}\n      next: ${nextLine}\n      tech: ${tech}`);
      } catch (error) {
        check(`${label}: the refusal shows`, false, String(error).slice(0, 300));
        await page.screenshot({ path: join(outDir, `${sc.id}-${role}-${width}-FAILED.png`), fullPage: true });
      }
      if (w.unanswered.length) say(`      unanswered: ${[...new Set(w.unanswered)].join(", ")}`);
      await context.close();
    }
  }
}
await browser.close();

const passed = checks.filter((c) => c.ok).length;
say(`\n${passed}/${checks.length} checks passed`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "report.json"), `${JSON.stringify({ checks, report }, null, 2)}\n`);
process.exit(passed === checks.length ? 0 : 1);
