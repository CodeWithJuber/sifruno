// Browser proof for unit u03-server-words-2 (batch ux-own-account): the
// refusals of customer-reachable website routes that this unit reworded, as
// the server now answers them, read by an admin and by a customer (with and
// without a host name) at 1440 px and 390 px.
//
//   A. Add domain refused: domains not set up      POST …/domain-add 503      Domains tab, Add domain
//   B. Always use HTTPS refused the same way       POST …/always-https 503    Domains tab, the switch
//   C. a domain change on a suspended website      POST …/domain-add 409      Domains tab, Add domain
//   D. a cPanel backup file refused                POST …/backups/export 503  Backups tab, Make the file
//   E. Backups tab, backups could not be listed    GET  …/backups             snapshots_error + snapshots_error_technical
//      (the answer once root adds the field to internal/api/backups.go)
//   F. Backups tab, as this branch's server answers today: snapshots_error only
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept. The
// refusals carry the server's sentences read from the Go source of this
// worktree (detail) and the Go notes (errors[0].message), as huma writes
// them. No panel server, no account service, no dev VM. Nothing here is a
// secret: the CSRF value is 43 letters "c", names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node server-words-2-proof.mjs <origin> <out-dir> <worktree>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, tree] = process.argv.slice(2);
if (!origin || !outDir || !tree) { console.error("usage: node server-words-2-proof.mjs <origin> <out-dir> <worktree>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

// ---- The server's own sentences, from the Go source -------------------------

const source = (rel) => readFileSync(join(tree, rel), "utf8");
const str = (raw) => JSON.parse(`"${raw}"`);
const goConst = (rel, name) => {
  const m = new RegExp(`\\b${name}\\s+=\\s+"((?:[^"\\\\]|\\\\.)*)"`).exec(source(rel));
  if (!m) throw new Error(`${name} not found in ${rel}`);
  return str(m[1]);
};
const goNote = (rel, name) => {
  const m = new RegExp(`\\b${name}\\s+=\\s+errors\\.New\\("((?:[^"\\\\]|\\\\.)*)"\\)`).exec(source(rel));
  if (!m) throw new Error(`${name} not found in ${rel}`);
  return str(m[1]);
};
// explainList's "connect" case: its reason (+ cannot) and the admin's line.
const explain = source("internal/sitebackups/explain.go");
const cannot = str(/const cannot = "((?:[^"\\]|\\.)*)"/.exec(explain)[1]);
// The admin's line is a string, or (since ux-attention) a named constant.
const found = /case "connect":\s*return "((?:[^"\\]|\\.)*)" \+ cannot, failed\.Step, lines\((?:"((?:[^"\\]|\\.)*)"|(\w+)), said\)/.exec(explain);
if (!found) throw new Error("the connect case of explainList not found in explain.go");
const named = (name) => {
  const m = new RegExp(`\\b${name}\\s+=\\s+"((?:[^"\\\\]|\\\\.)*)"`).exec(explain);
  if (!m) throw new Error(`${name} not found in explain.go`);
  return m[1];
};
const connect = [found[0], found[1], found[2] ?? named(found[3])];

const api = "internal/api/";
const said = {
  domainsNotSetUp: goConst(`${api}websites_domains.go`, "domainsNotSetUp"),
  alwaysHTTPSNotSetUp: goConst(`${api}websites_domains.go`, "alwaysHTTPSNotSetUp"),
  domainsNotActive: goConst(`${api}websites_domains.go`, "domainsNotActive"),
  exportNoDBList: goConst(`${api}website_export.go`, "exportNoDBList"),
  listConnect: str(connect[1]) + cannot,
};
const brokerSaid = "ssh: connect to host backup.example.com port 22: Connection timed out";
const technical = {
  domainsNotSetUp: goNote(`${api}websites_domains.go`, "domainsNotSetUpNote"),
  alwaysHTTPSNotSetUp: goNote(`${api}websites_domains.go`, "alwaysHTTPSNotSetUpNote"),
  domainsNotActive: goNote(`${api}websites_domains.go`, "websiteSuspendedNote"),
  // The registry's own error, as website_export.go wraps it.
  exportNoDBList: "database registry: read databases.json: permission denied",
  // As sitebackups.ExplainList writes it: the step, the admin's line, the broker's words.
  listConnect: `step: connect\n${str(connect[2])}\n${brokerSaid}`,
};

// ---- Synthetic data ----------------------------------------------------------

const routes = JSON.parse(source("web/src/lib/customer-routes.json"));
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
const id = "a".repeat(32);
const site = {
  account_id: id, username: "bakery", domain: "bakery.example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: false, php_version: "8.3", wordpress_version: "6.9",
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
const backups = (scenario) => ({
  configured: true, ready: true, domain: site.domain, revision: 3, nightly_at: "02:30", timezone: "UTC",
  running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [],
  snapshots_error: scenario === "E" || scenario === "F" ? said.listConnect : "",
  ...(scenario === "E" ? { snapshots_error_technical: technical.listConnect } : {}),
});
const exportNone = { state: "none", step: "", bytes: 0, name: "", databases: [], certificate: false, has_certificate: true };
const huma = (status, title, text, tech) => ({ title, status, detail: text, errors: [{ message: tech }] });
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };

function world(who, hostName, scenario) {
  return { who, hostName, scenario, requests: [], refused: [], unanswered: [], posts: [] };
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
    // The admin's website header names the website's customer login.
    if (path === "/api/v1/session/customers" && method === "GET") return json(200, { items: [{ username: "bakery", websites: [id], disabled: false, setup: "done", setup_expires_at: null, created_at: at(-24 * 30) }], capacity: 100 });
    const base = `/api/v1/websites/sites/${id}`;
    if (!path.startsWith(base)) { w.unanswered.push(`${method} ${path}`); return json(404, { title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." }); }
    const rest = path.slice(base.length);
    if (method === "GET") {
      if (rest === "") return json(200, detail);
      if (rest === "/usage") return json(200, site.usage);
      if (rest === "/backups") return json(200, backups(w.scenario));
      if (rest === "/backups/export") return json(200, exportNone);
    }
    if (method === "POST") {
      w.posts.push(rest);
      if (rest === "/domain-add" && w.scenario === "A") return problem(503, "Service Unavailable", "domainsNotSetUp");
      if (rest === "/always-https" && w.scenario === "B") return problem(503, "Service Unavailable", "alwaysHTTPSNotSetUp");
      if (rest === "/domain-add" && w.scenario === "C") return problem(409, "Conflict", "domainsNotActive");
      if (rest === "/backups/export" && w.scenario === "D") return problem(503, "Service Unavailable", "exportNoDBList");
    }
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
const flat = (s) => s.replace(/\s+/g, " ").trim();
// Internal names and words GLOSSARY.md retires, for what is read first.
const internalWords = /account service|\bbroker\b|sifruno-broker|journalctl|install\.sh|--[a-z]|\brestic\b|\bmariadb\b|\bregistry\b|\bsnapshots?\b|\brepositor(y|ies)\b|\bexports?\b|\boperator\b/i;
// Steps only an admin can take: a command, a service restart, an admin-only screen.
const adminOnlyStep = /Sifruno service|server's log|installer|Check that Sifruno|Settings tab|under Backups|restart|update Sifruno|resume the website|Delete the website|free up disk space/i;
const firstSentence = (s) => s.split(/(?<=[.!?])\s+/)[0];
const seeItNow = "Reload the page to see the website as it is now before you try again.";

const addDomain = async (page) => {
  await page.locator(tid("open-add-domain")).first().click();
  await page.locator(tid("add-domain-input")).fill("shop.example.com");
  await page.keyboard.press("Enter");
};
const scenarios = [
  { id: "A", name: "Add domain refused: domains not set up (503)", tab: "domains", alert: "domains-change-problem", key: "domainsNotSetUp", what: "The domain was not added.",
    adminNext: `${seeItNow} If it keeps failing, check the Sifruno services on this server.`, customerNext: (host) => `${seeItNow} If it keeps failing, contact ${host}.`, act: addDomain, post: "/domain-add" },
  { id: "B", name: "Always use HTTPS refused: not set up (503)", tab: "domains", alert: "always-https-problem", key: "alwaysHTTPSNotSetUp", what: "Always use HTTPS did not change.",
    adminNext: `${seeItNow} If it keeps failing, check the Sifruno services on this server.`, customerNext: (host) => `${seeItNow} If it keeps failing, contact ${host}.`, post: "/always-https",
    act: async (page) => {
      // By keyboard: focus the switch and press Space.
      const sw = page.locator("#always-https");
      await sw.waitFor({ state: "visible", timeout: 15000 });
      await sw.focus();
      await page.keyboard.press("Space");
    } },
  { id: "C", name: "Add domain on a website that was suspended meanwhile (409)", tab: "domains", alert: "domains-change-problem", key: "domainsNotActive", what: "The domain was not added.",
    adminNext: seeItNow, customerNext: () => seeItNow, act: addDomain, post: "/domain-add" },
  { id: "D", name: "cPanel backup file refused: the databases could not be listed (503)", tab: "backups", alert: "export-action-problem", key: "exportNoDBList", what: "The cPanel backup file was not started.",
    adminNext: "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", customerNext: (host) => `Try again in a minute. If it keeps failing, contact ${host}.`, post: "/backups/export",
    act: async (page) => {
      await page.locator(tid("export-open")).first().click();
      const start = page.locator(tid("export-start")).first();
      await start.waitFor({ state: "visible", timeout: 15000 });
      await start.focus();
      await page.keyboard.press("Enter");
    } },
  { id: "E", name: "Backups tab: the backups could not be listed (with the technical part, after root's backups.go change)", tab: "backups", alert: "snapshots-error", key: "listConnect", what: "The backups could not be listed",
    adminNext: "Open Technical details to see what to check, then try again.", customerNext: (host) => `Try again. If it keeps failing, contact ${host}.`, act: async () => {} },
  { id: "F", name: "Backups tab: the backups could not be listed (as this branch's server answers: no technical part)", tab: "backups", alert: "snapshots-error", key: "listConnect", what: "The backups could not be listed", noTechnical: true,
    adminNext: "Check that the backup storage answers, then try again.", customerNext: (host) => `Try again. If it keeps failing, contact ${host}.`, act: async () => {} },
];

// Wider than the screen: the page, the alert, or anything in it.
const overflow = (page, selector) => page.evaluate((sel) => {
  const out = [];
  if (document.documentElement.scrollWidth > innerWidth + 1) out.push(`page ${document.documentElement.scrollWidth} > ${innerWidth}`);
  const alert = document.querySelector(sel);
  if (alert) {
    if (alert.scrollWidth > alert.clientWidth + 1) out.push(`alert scrolls ${alert.scrollWidth} > ${alert.clientWidth}`);
    for (const el of [alert, ...alert.querySelectorAll("*")]) {
      const r = el.getBoundingClientRect();
      if (r.width > 0 && (r.right > innerWidth + 1 || r.left < -1)) { out.push(`${el.tagName.toLowerCase()} ${Math.round(r.left)}..${Math.round(r.right)}`); break; }
    }
    const dialog = alert.closest('[role="dialog"]');
    if (dialog && dialog.scrollWidth > dialog.clientWidth + 1) out.push(`dialog scrolls ${dialog.scrollWidth} > ${dialog.clientWidth}`);
  }
  return out;
}, selector);

const browser = await chromium.launch();
const report = [];
const shell = ["/api/v1/platform", "/api/v1/server", "/api/v1/services"];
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
      const file = `${sc.id}-${role}-${width}`;
      try {
        await page.goto(`${origin}/websites/sites/${id}/${sc.tab}`, { waitUntil: "domcontentloaded" });
        await page.waitForLoadState("networkidle", { timeout: 6000 }).catch(() => {});
        await sc.act(page);
        const sel = tid(sc.alert);
        const alert = page.locator(sel).first();
        await alert.waitFor({ state: "visible", timeout: 15000 });
        await page.waitForTimeout(300);
        await alert.scrollIntoViewIfNeeded();
        if (sc.post) check(`${label}: the request reached the server once`, w.posts.filter((p) => p === sc.post).length === 1, w.posts.join(", "));
        // What a person reads before opening Technical details.
        const visible = flat(await alert.innerText());
        const what = flat(await alert.locator('[data-slot="alert-title"]').first().innerText().catch(() => ""));
        const body = flat(await alert.locator('[data-slot="alert-description"] > div').first().innerText());
        const nextLine = /Next step: (.*)$/.exec(body)?.[1] ?? "";
        const why = flat(body.replace(/Next step: .*$/, ""));
        const server = said[sc.key];
        const host = hostName ? `${hostName} (your host)` : "your host";
        const expectWhy = role === "customer" ? server.replace(/Whoever runs this server/g, host[0].toUpperCase() + host.slice(1)).replace(/whoever runs this server/g, host) : server;
        check(`${label}: what happened reads "${sc.what}"`, what === sc.what, what);
        check(`${label}: the reason is the server's sentence${role === "customer" ? ", with the host named for the customer" : ""}`, why === expectWhy, `got ${JSON.stringify(why)}`);
        const first = firstSentence(why);
        check(`${label}: the first sentence holds no internal name, no admin-only step and no "whoever runs this server"`, !internalWords.test(first) && !adminOnlyStep.test(first) && !/whoever runs this server/i.test(first), first);
        check(`${label}: nothing above Technical details names an internal part`, !internalWords.test(visible), internalWords.exec(visible)?.[0]);
        if (role === "customer") {
          const expectNext = sc.customerNext(host);
          check(`${label}: the customer's next step is the customer's`, nextLine === expectNext, `got ${JSON.stringify(nextLine)}`);
          check(`${label}: the customer never reads "whoever runs this server"`, !/whoever runs this server/i.test(visible));
          check(`${label}: no step only an admin can take above Technical details`, !adminOnlyStep.test(visible), adminOnlyStep.exec(visible)?.[0]);
          if (/whoever runs this server/i.test(server) || /contact/.test(expectNext)) check(`${label}: the step or the reason names the host`, `${why} ${nextLine}`.toLowerCase().includes(host.toLowerCase()), `${why} | ${nextLine}`);
        } else {
          check(`${label}: the admin's next step is the admin's`, nextLine === sc.adminNext, `got ${JSON.stringify(nextLine)}`);
          check(`${label}: the admin is not told about "your host"`, !/your host/i.test(visible));
        }
        const closed = await overflow(page, sel);
        check(`${label}: no horizontal scroll with Technical details closed`, closed.length === 0, closed.join("; "));
        await page.screenshot({ path: join(outDir, `${file}-closed.png`), fullPage: false });
        let tech = "";
        if (sc.noTechnical) {
          check(`${label}: an answer without the technical part shows no empty Technical details`, (await alert.locator("summary").count()) === 0);
        } else {
          // Technical details by keyboard: focus the summary, press Enter.
          const summary = alert.locator("summary").first();
          await summary.focus();
          const focused = await page.evaluate(() => document.activeElement?.tagName === "SUMMARY");
          await page.keyboard.press("Enter");
          await page.waitForTimeout(150);
          tech = flat(await alert.locator("details > div").first().innerText());
          check(`${label}: Technical details open from the keyboard and hold the internal part`, focused && tech.includes(flat(technical[sc.key])), tech);
          await alert.locator("details").first().scrollIntoViewIfNeeded();
          const open = await overflow(page, sel);
          check(`${label}: no horizontal scroll with Technical details open`, open.length === 0, open.join("; "));
          await page.screenshot({ path: join(outDir, `${file}-open.png`), fullPage: false });
        }
        if (role === "customer") {
          // The shell (web/src/shell/AppShell.tsx, not this unit's) reads the server's state before it
          // knows who is signed in when the panel is opened on 127.0.0.1, as here; the committed
          // proof docs/proofs/ux-flows-a/u03-website-page records the same. Those are told apart.
          const fromPage = w.refused.filter((r) => !shell.includes(r.split(" ")[1].split("?")[0]));
          check(`${label}: the website's page made no request the route table refuses`, fromPage.length === 0, fromPage.join(", "));
          const fromShell = [...new Set(w.refused.filter((r) => !fromPage.includes(r)))];
          if (fromShell.length) say(`      OBSERVED  the shell's first readings before the session is known, refused: ${fromShell.join(", ")}`);
        }
        report.push({ scenario: sc.id, role, width, hostName: hostName ?? "", what, why, next: nextLine, technical: tech });
        say(`      what: ${what}\n      why:  ${why}\n      next: ${nextLine}\n      tech: ${tech || "(none)"}`);
      } catch (error) {
        check(`${label}: the refusal shows`, false, String(error).slice(0, 300));
        await page.screenshot({ path: join(outDir, `${file}-FAILED.png`), fullPage: true });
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
