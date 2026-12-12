// ux-batch-t u01 proof: the problem shows where the person works on it.
//
// Finding 4: a website's Domains and SSL tab says, near the top, that the
// certificate has not renewed (14 days or fewer left), when it ends, the
// usual cause and the next step, and the Main domain's card starts open; with
// 40 days left the card starts closed and nothing is said; expired and copied
// certificates keep their own words. Home's "certificate not renewed" item
// lands on it, for the admin and the customer.
// Finding 8: a WordPress website's Overview and New website's WordPress email
// field say that password resets may not arrive, in each reader's words, with
// a link to the Email page's section that says it in full.
//
// Stand-in answers only, in the pattern of ux-q/u02/proof.mjs: every /api/
// request is answered in the browser with synthetic JSON shaped like the Go
// handlers (internal/api/websites.go Website/WebsiteDetail/WebsiteHTTPS,
// websites_domains.go WebsiteDomain/WebsitePointTo, dns_check.go
// WebsiteDNSCheck). No panel server, no broker, no dev VM. Nothing here is a
// secret: the CSRF value is 43 letters "c"; names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node proof.mjs <origin> <out-dir> <worktree>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, tree] = process.argv.slice(2);
if (!origin || !outDir || !tree) { console.error("usage: node proof.mjs <origin> <out-dir> <worktree>"); process.exit(2); }
const shotsDir = join(outDir, "shots");
mkdirSync(shotsDir, { recursive: true });

// ---- The server's customer table ----------------------------------------------
const table = JSON.parse(readFileSync(join(tree, "web/src/lib/customer-routes.json"), "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((r) => customerMay(table[r]));
const patterns = Object.keys(table).filter((k) => k.includes(" ")).map((k) => {
  const [method, path] = k.split(" ");
  return { key: k, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data --------------------------------------------------------------
const now = new Date();
const at = (hours) => new Date(now.getTime() + hours * 3600 * 1000).toISOString();
const second = (iso) => `${iso.slice(0, 19)}Z`;
const gib = 1024 ** 3, mib = 1024 ** 2;
const id = (d) => d.repeat(32);
const month = now.toISOString().slice(0, 7);
const usage = (used, limit, traffic) => ({ disk_used_bytes: used, disk_limit_bytes: limit, traffic_month: month, traffic_bytes: traffic, traffic_complete: true });

const website = (account_id, username, domain, change = {}) => ({
  account_id, username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: at(-24 * 36), revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: usage(Math.round(0.42 * gib), gib, Math.round(3.4 * gib)),
  aliases: [{ name: `www.${domain}`, https: "on" }], redirect_count: 0, ...change,
});
// The certificate cases. Each website has its own domain, so Home lists each.
const A = id("a"), B = id("b"), C = id("c"), D = id("d"), E = id("e");
const sites = {
  // 10 days left: renewal missed.
  [A]: website(A, "shopuser", "shop.example.com", { https: { on: true, not_after: at(24 * 10 - 1) } }),
  // 40 days left: fine; a PHP website (no WordPress note).
  [B]: website(B, "bakery", "bakery.example.com", { kind: "php", wordpress_version: "", admin_url: "", php_version: "8.2", https: { on: true, not_after: at(24 * 40) } }),
  // Expired 3 days ago.
  [C]: website(C, "blog", "blog.example.com", { https: { on: true, not_after: at(-24 * 3) } }),
  // Copied from the old server, 10 days left.
  [D]: website(D, "moved", "moved.example.com", { https: { on: true, not_after: at(24 * 10 - 1), source: "copied" } }),
  // Copied from the old server, 60 days left.
  [E]: website(E, "store", "store.example.com", { https: { on: true, not_after: at(24 * 60), source: "copied" }, aliases: [] }),
};
const pointTo = { type: "A", address: "203.0.113.10" };
const detail = (s) => ({ ...s, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [], point_to: pointTo });

const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const restricted = (who) => who.role === "customer" || Boolean(who.view_as);
const ownSites = () => [A, B, C, D, E];

const logins = [{ username: "alice", name: "Alice Example", email: "alice@example.com", websites: [A, B, C, D, E], disabled: false, setup: "done", setup_expires_at: null, created_at: at(-24 * 30) }];
const hostContact = { name: "Example Hosting", email: "support@example.com", phone: "+1 555 0100", url: "https://help.example.com/", revision: 2 };
const budget = { month, cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 1200000, remaining_usd_micros: 8800000, approval_required: true, over_cap: false, reconciliation_required: false };
const updates = { installed: { version: "v0.9.1", release: true }, latest: { state: "found", tag: "v0.9.1", published_at: second(at(-48)), notes_url: "https://github.com/CodeWithJuber/sifruno/releases/tag/v0.9.1", installable: true, checked_at: second(at(-1)) }, update_available: false, release_installable: false, can_update: true, run: null };
const alertsAnswer = { enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: second(at(-0.05)), last_delivery: null, revision: 2 };
const backupStorage = { ready: true, public_key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleEx sifruno-backup", configured: true,
  target: { host: "backup.example.com", port: 22, user: "sifruno", path: "/srv/backups/panel1", host_keys: [] }, password_saved: true, nightly_at: "02:30", timezone: "UTC",
  last_drill: null, last_prune: null };
const snap = (d, h, bytes, dbs) => ({ id: d.repeat(64), time: at(h), bytes, files: 1830, databases: dbs });
const backupsOf = (s) => {
  const dbs = s.kind === "wordpress" ? [`${s.username}_wp`] : [];
  return { configured: true, ready: true, domain: s.domain, revision: s.revision, nightly_at: "02:30", timezone: "UTC", running: null, last_restore: null, last_drill: null, snapshots_error: "",
    last_backup: { kind: "backup", status: "succeeded", started_at: at(-9.5), finished_at: at(-9.45), actor: "scheduler", snapshot: "d".repeat(64), message: "The website and its databases were backed up." },
    snapshots: [snap("d", -9.5, 52 * mib, dbs), snap("9", -33.5, 51 * mib, dbs)] };
};
// What DNS says now about the names the Main domain's card lists (the
// domain, and www when it is one of the website's own domains).
const dnsOf = (s) => ({ checked_at: second(at(0)), point_to: pointTo,
  names: [s.domain, ...(s.aliases.some((a) => a.name === `www.${s.domain}`) ? [`www.${s.domain}`] : [])].map((name) => ({ name, state: "points_elsewhere", addresses: ["198.51.100.7"] })) });

// ---- The stand-in server ---------------------------------------------------------
function world(who) { return { who, requests: [], refused: [], unanswered: [] }; }
async function serve(context, w) {
  await context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    w.requests.push(`${method} ${path}`);
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, detail, error = "") => json(status, { type: "about:blank", title: "Error", status, detail, error }, "application/problem+json");
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (restricted(w.who) && !customerMay(name ? table[name] : undefined)) { w.refused.push(`${method} ${path}`); return problem(403, "Your login cannot use this part of the panel.", "customer_not_allowed"); }
    if (method === "GET") {
      if (path === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
      if (path === "/api/v1/server") return json(200, { sampled_at: now.toISOString(), os: "linux", arch: "amd64",
        collector: { name: "synthetic", version: "1", interval_seconds: 5, history_limit: 120, status: "available", reasons: [] },
        cpu: { available: true, reason: "", usage_percent: 12, logical_cores: 4, physical_cores: 2, model: "Synthetic CPU" },
        memory: { available: true, reason: "", total_bytes: 8 * gib, used_bytes: 3 * gib, available_bytes: 5 * gib, used_percent: 37.5 },
        storage: { available: true, reason: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40, disks: [{ available: true, reason: "", id: "disk-1", label: "/home", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40 }] },
        uptime: { available: true, reason: "", seconds: 864000 },
        network: { available: true, reason: "", bytes_received: 1e9, bytes_sent: 2e9, rx_bytes_per_second: 1000, tx_bytes_per_second: 2000 }, history: [] });
      if (path === "/api/v1/services") return json(200, { sampled_at: now.toISOString(), available: true, reason: "", manager: "systemd", truncated: false,
        items: [["lshttpd.service", "running"], ["mariadb.service", "running"], ["sifruno-hostbroker.service", "running"]].map(([n, st]) => ({ id: n, name: n, display_name: n, status: st, start_type: "automatic" })) });
      if (path === "/api/v1/websites/sites") return json(200, { sites: ownSites(w.who).map((k) => sites[k]) });
      if (path === "/api/v1/websites/jobs") return json(200, { jobs: [] });
      if (path === "/api/v1/websites/backup-storage") return json(200, backupStorage);
      if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
      if (path === "/api/v1/websites/migrations/stale-keys") return json(200, { keys: [] });
      if (path === "/api/v1/session/customers") return json(200, { items: logins, capacity: 500 });
      if (path === "/api/v1/session/tokens") return json(200, { items: [], capacity: 32 });
      if (path === "/api/v1/host-contact") return json(200, hostContact);
      if (path === "/api/v1/alerts") return json(200, alertsAnswer);
      if (path === "/api/v1/budget") return json(200, budget);
      if (path === "/api/v1/updates") return json(200, updates);
      if (path === "/api/v1/activity") return json(200, { items: [], next_cursor: "" });
      if (path === "/api/v1/accounts") return json(200, { items: [] });
      if (path === "/api/v1/accounts/capability") return json(200, { available: true, reason: "", backend: "linux-local", restrictions: [] });
      if (path === "/api/v1/sites") return json(200, { items: [] });
      const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})(\/.*)?$/.exec(path);
      if (m) {
        if (!ownSites(w.who).includes(m[1]) || !sites[m[1]]) return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "That website was not found.", error: "website_not_found" }, "application/problem+json");
        const s = sites[m[1]], rest = m[2] ?? "";
        if (rest === "") return json(200, detail(s));
        if (rest === "/usage") return json(200, s.usage);
        if (rest === "/backups") return json(200, backupsOf(s));
        if (rest === "/dns-check") return json(200, dnsOf(s));
      }
    }
    w.unanswered.push(`${method} ${path}`);
    return problem(404, "The stand-in has no answer for this request.", "not_found");
  });
}

// ---- Running ---------------------------------------------------------------------
const browser = await chromium.launch();
const tid = (n) => `[data-testid="${n}"]`;
const transcript = [];
const results = [];
const say = (line) => { console.log(line); transcript.push(line); };
const check = (ok, what) => { results.push({ ok: Boolean(ok), what }); say(`${ok ? "PASS" : "FAIL"} ${what}`); };
const shots = [];
// Observations that are not this change's to pass or fail (outside its files).
const notes = [];
const note = (line) => { notes.push(line); say(`NOTE ${line}`); };

async function open(role, width) {
  const phone = width < 768;
  const who = role === "admin" ? adminSession : customerSession;
  const w = world(who);
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone });
  await serve(context, w);
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(`pageerror: ${String(e).slice(0, 300)}`));
  page.on("console", (m) => { if (m.type() === "error" && !/Failed to load resource/.test(m.text())) errors.push(`console: ${m.text().slice(0, 300)}`); });
  return { context, page, w, errors };
}
const settle = (page) => page.waitForTimeout(900);
const go = async (page, path) => { await page.goto(`${origin}${path}`, { waitUntil: "domcontentloaded" }); await page.locator("#page-title, h1").first().waitFor({ timeout: 15000 }).catch(() => {}); await settle(page); };
const shot = async (page, name, full = false) => { const file = `shots/${name}.png`; await page.screenshot({ path: join(outDir, file), fullPage: full }); shots.push(file); return file; };
const where = (page) => { const u = new URL(page.url()); return `${u.pathname}${u.hash}`; };
const text = async (loc) => ((await loc.count()) ? (await loc.first().innerText()).replace(/\s+/g, " ").trim() : "");
const overflow = (page) => page.evaluate(() => ({ doc: document.documentElement.scrollWidth, body: document.body.scrollWidth, view: window.innerWidth }));
const noOverflow = (o) => o.doc <= o.view && o.body <= o.view;
const box = (loc) => loc.first().evaluate((el) => { const r = el.getBoundingClientRect(); return { top: Math.round(r.top + window.scrollY), viewTop: Math.round(r.top), bottom: Math.round(r.bottom), h: innerHeight }; });
const domains = (site) => `/websites/sites/${site}/domains`;
const host = "Example Hosting (your host)";

// ---- Finding 4: the Domains and SSL tab ------------------------------------------------
const cases = [
  { key: "10-days", site: A, domain: "shop.example.com", open: true, notice: true, copied: false },
  { key: "40-days", site: B, domain: "bakery.example.com", open: false, notice: false },
  { key: "expired", site: C, domain: "blog.example.com", open: true, notice: false, expired: true },
  { key: "copied-10-days", site: D, domain: "moved.example.com", open: true, notice: true, copied: true },
  { key: "copied-60-days", site: E, domain: "store.example.com", open: true, notice: false, copiedLine: true },
];
for (const role of ["admin", "customer"]) for (const width of [1440, 390]) for (const c of cases) {
  const label = `${role} ${width} ${c.key}`;
  say(`== Domains and SSL: ${label} (${c.domain})`);
  const { context, page, w, errors } = await open(role, width);
  await go(page, domains(c.site));
  await page.locator(tid("site-domains")).waitFor({ timeout: 15000 });
  await page.locator(tid("point-domain")).waitFor({ timeout: 15000 });
  const cardOpen = await page.locator(tid("point-domain")).evaluate((el) => el.open);
  const notice = page.locator(tid("certificate-not-renewed"));
  const shown = await notice.count() > 0;
  const certLine = await text(page.locator(tid("certificate-line")));
  say(`  certificate line: "${certLine}"; card ${cardOpen ? "open" : "closed"}; notice ${shown ? "shown" : "absent"}`);
  check(cardOpen === c.open, `${label}: the Main domain's card starts ${c.open ? "open" : "closed"}`);
  check(shown === c.notice, `${label}: the not-renewed notice is ${c.notice ? "shown" : "absent"}`);
  if (shown) {
    const title = await text(page.locator(tid("certificate-not-renewed-title")));
    const when = await text(page.locator(tid("certificate-not-renewed-when")));
    const cause = await text(page.locator(tid("certificate-not-renewed-cause")));
    const next = await text(page.locator(tid("certificate-not-renewed-next")));
    const after = await text(page.locator(tid("certificate-not-renewed-after")));
    const goLabel = await text(page.locator(tid("certificate-not-renewed-go")));
    say(`  notice: "${title}" | "${when}" | "${cause}" | "${next}" | [${goLabel}] | "${after}"`);
    check(title === `The certificate for ${c.domain} has not renewed`, `${label}: the notice says the certificate has not renewed`);
    check(/^It ends on .+, 10 days from now\. /.test(when), `${label}: the notice says when it ends (10 days from now)`);
    check(c.copied ? /copied from the old server, and the panel has not replaced it yet/.test(when) : /renews certificates 30 days before they end, so renewal has not worked yet/.test(when), `${label}: ${c.copied ? "it is the copied certificate, not replaced yet" : "renewal has not worked"}`);
    check(c.copied ? cause === `Usually this is because ${c.domain} still points at the old server, so the panel cannot get a certificate of its own.` : cause === `Usually this is because ${c.domain} no longer points at this server, so the panel cannot get a new certificate.`, `${label}: the notice gives the usual cause`);
    check(next === `Next step: press Check now below to see where ${c.domain} points.` && goLabel === "Go to Check now", `${label}: the next step is the check below`);
    check(role === "admin" ? /see why in the panel's log on the server: journalctl -u sifruno \| grep acme$/.test(after) : after.endsWith(`contact ${host}.`) && !/journalctl|server:/.test(after), `${label}: ${role === "admin" ? "the admin is told where to look on the server" : "the customer is told to contact its host by name"}`);
    // Near the top: before the certificate and HTTPS section, on the first screen.
    const n = await box(notice), https = await box(page.locator(tid("always-https-section")));
    say(`  notice top=${n.top} (viewport ${n.h}); certificate section top=${https.top}`);
    check(n.top < https.top, `${label}: the notice comes before the certificate and HTTPS section`);
    check(n.top < n.h, `${label}: the notice is on the first screen without scrolling (top ${n.top} < ${n.h})`);
  }
  if (c.expired) {
    const blocked = await text(page.locator(tid("always-https-blocked")));
    say(`  expired: "${blocked}"`);
    check(/has expired/.test(blocked) && /still points at this server as shown below/.test(blocked), `${label}: the expired certificate keeps its own words beside Always use HTTPS`);
    check(/Certificate expired/.test(certLine), `${label}: the certificate light says expired`);
  }
  if (c.copiedLine) {
    const origin = await text(page.locator(tid("domain-certificate-origin")));
    say(`  copied: "${origin}"`);
    check(/^Copied from the old server when the website moved here, valid until/.test(origin), `${label}: the copied certificate keeps its own line`);
  }
  const o = await overflow(page);
  check(noOverflow(o), `${label}: no horizontal overflow (${o.doc}/${o.body} <= ${o.view})`);
  await shot(page, `domains-${role}-${width}-${c.key}`);
  await shot(page, `domains-${role}-${width}-${c.key}-full`, true);
  if (c.key === "10-days") {
    // The button takes the reader to the check, which then answers.
    await page.locator(tid("certificate-not-renewed-go")).click();
    await page.waitForTimeout(500);
    const focused = await page.evaluate(() => document.activeElement?.getAttribute("data-testid"));
    const inView = await page.locator(tid("dns-check-now")).evaluate((el) => { const r = el.getBoundingClientRect(); return r.top >= 0 && r.bottom <= innerHeight; });
    say(`  after Go to Check now: focus on ${focused}; Check now in view: ${inView}`);
    check(focused === "dns-check-now" && inView, `${label}: "Go to Check now" moves focus to Check now, on screen`);
    await shot(page, `domains-${role}-${width}-${c.key}-go`);
    await page.keyboard.press("Enter");
    await page.locator(tid("dns-check-when")).waitFor({ timeout: 8000 }).catch(() => {});
    const line = await text(page.locator(tid("dns-main-domain-check-0")));
    say(`  check: "${line}"`);
    check(/Points somewhere else/.test(line) && /198\.51\.100\.7/.test(line), `${label}: Check now answers where ${c.domain} points`);
    await shot(page, `domains-${role}-${width}-${c.key}-checked`);
    // Closed by hand, the button opens the card again.
    await page.locator(tid("show-point-domain")).click();
    await page.waitForTimeout(200);
    const closed = !(await page.locator(tid("point-domain")).evaluate((el) => el.open));
    await page.locator(tid("certificate-not-renewed-go")).click();
    await page.waitForTimeout(400);
    const reopened = await page.locator(tid("point-domain")).evaluate((el) => el.open);
    check(closed && reopened && await page.evaluate(() => document.activeElement?.getAttribute("data-testid")) === "dns-check-now", `${label}: after the card is closed, "Go to Check now" opens it again and focuses the check`);
  }
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  check(w.refused.length === 0 && w.unanswered.length === 0, `${label}: every request answered, none refused${w.refused.length || w.unanswered.length ? ` (${[...w.refused, ...w.unanswered].join(", ")})` : ""}`);
  await context.close();
}

// Home's item, unchanged, lands on the tab that now says why.
for (const role of ["admin", "customer"]) for (const width of [1440, 390]) {
  const label = `${role} ${width} Home`;
  say(`== ${label}: "certificate not renewed" -> Domains and SSL`);
  const { context, page, errors } = await open(role, width);
  await go(page, "/");
  const item = page.locator(tid(role === "admin" ? `attention-cert-${A}` : `customer-attention-cert-${A}`));
  await item.waitFor({ timeout: 15000 }).catch(() => {});
  const itemText = await text(item);
  say(`  item: "${itemText}"`);
  check(/shop\.example\.com: certificate not renewed/.test(itemText), `${label}: Home lists shop.example.com: certificate not renewed`);
  await item.scrollIntoViewIfNeeded().catch(() => {});
  await shot(page, `home-${role}-${width}-item`);
  await item.getByRole("link", { name: "Open Domains and SSL" }).click();
  await page.locator(tid("certificate-not-renewed")).waitFor({ timeout: 15000 }).catch(() => {});
  await settle(page);
  say(`  landed: ${where(page)}`);
  check(where(page) === domains(A), `${label}: the item opens shop.example.com's Domains and SSL tab`);
  check(await page.locator(tid("certificate-not-renewed")).count() === 1 && await page.locator(tid("point-domain")).evaluate((el) => el.open), `${label}: the tab says the certificate has not renewed, with the card open`);
  await shot(page, `home-${role}-${width}-landed`);
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  await context.close();
}

// ---- Finding 8: WordPress email ---------------------------------------------------------
const expected = {
  customer: {
    text: "This panel does not set up a way for your website to send email, so it may not arrive. To send it reliably, send it through your email provider's SMTP server.",
    link: "How to send it, on the Email page", hash: "email-website",
  },
  admin: {
    text: "Sifruno does not set up a way for websites to send email, so it may not arrive. Tell customers to send it through their email provider's SMTP server: their Email page says how.",
    link: "More on the Email page", hash: "email-server",
  },
};
// The Email page's section the link names is on screen and holds the sentence.
async function landedSection(page, hash, sentence) {
  await page.locator(tid("email-page")).waitFor({ timeout: 15000 }).catch(() => {});
  await page.waitForTimeout(1200);
  return page.evaluate(({ hash, sentence }) => {
    const el = document.getElementById(hash);
    if (!el) return { exists: false };
    const r = el.getBoundingClientRect();
    return { exists: true, inView: r.top < innerHeight && r.bottom > 0, top: Math.round(r.top), scrollY: Math.round(window.scrollY), holds: el.innerText.replace(/\s+/g, " ").includes(sentence) };
  }, { hash, sentence });
}

for (const role of ["admin", "customer"]) for (const width of [1440, 390]) {
  const label = `${role} ${width} Overview`;
  say(`== ${label}: a WordPress website's note`);
  const { context, page, errors } = await open(role, width);
  await go(page, `/websites/sites/${A}`);
  const noteBox = page.locator(tid("website-email-note"));
  await noteBox.waitFor({ timeout: 15000 }).catch(() => {});
  const title = await text(page.locator(tid("website-email-note-title")));
  const body = await text(page.locator(tid("website-email-note-text")));
  const link = page.locator(tid("website-email-note-link"));
  const href = await link.getAttribute("href").catch(() => "");
  say(`  note: "${title}" | "${body}" | href=${href}`);
  check(title === "WordPress password resets may not arrive", `${label}: the note says WordPress password resets may not arrive`);
  check(body === `${expected[role].text} ${expected[role].link}`, `${label}: the note's words are the ${role}'s`);
  check(href === `/email#${expected[role].hash}`, `${label}: the note links to /email#${expected[role].hash}`);
  if (role === "customer") check(!/Tell customers|Sifruno/.test(body), `${label}: a customer is not told the admin's words`);
  else check(/Tell customers to send it through their email provider's SMTP server/.test(body), `${label}: the admin is told what to tell customers`);
  await noteBox.scrollIntoViewIfNeeded();
  const o = await overflow(page);
  check(noOverflow(o), `${label}: no horizontal overflow (${o.doc}/${o.body} <= ${o.view})`);
  await shot(page, `overview-${role}-${width}-note`);
  await shot(page, `overview-${role}-${width}-full`, true);
  // A PHP website has no WordPress note.
  await go(page, `/websites/sites/${B}`);
  await page.locator(tid("website-type")).waitFor({ timeout: 15000 }).catch(() => {});
  check(await page.locator(tid("website-email-note")).count() === 0 && /PHP website/.test(await text(page.locator(tid("website-type")))), `${label}: a PHP website shows no WordPress note`);
  // The link lands on the Email page's section that says it in full.
  await go(page, `/websites/sites/${A}`);
  await page.locator(tid("website-email-note-link")).click();
  const part = await landedSection(page, expected[role].hash, expected[role].text.split(". ")[0]);
  say(`  link -> ${where(page)} ${JSON.stringify(part)}`);
  check(where(page) === `/email#${expected[role].hash}` && part.exists && part.holds, `${label}: the link opens the Email page at #${expected[role].hash}, whose section holds the same sentence`);
  note(`${label}: Email page section #${expected[role].hash} ${part.inView ? "is on screen" : `is not scrolled into view (top ${part.top}px)`}, page scrolled ${part.scrollY}px, after the link`);
  await shot(page, `overview-${role}-${width}-email-landed`);
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  await context.close();
}

for (const width of [1440, 390]) {
  const label = `admin ${width} New website`;
  say(`== ${label}: the WordPress email field`);
  const { context, page, errors } = await open("admin", width);
  await go(page, "/websites/new");
  const input = page.locator("#nw-admin-email");
  await input.waitFor({ timeout: 15000 });
  const hint = await text(page.locator("#nw-admin-email-hint"));
  const describedBy = await input.getAttribute("aria-describedby");
  const link = page.locator(tid("admin-email-hint-link"));
  const href = await link.getAttribute("href");
  say(`  hint: "${hint}" | aria-describedby=${describedBy} | href=${href}`);
  check(hint === `WordPress sends password resets to this address. ${expected.admin.text} ${expected.admin.link}`, `${label}: the field says what the address is for, that the email may not arrive, and what to tell customers`);
  check(!/^For password resets$/.test(hint), `${label}: the old "For password resets" alone is gone`);
  check((describedBy ?? "").split(" ").includes("nw-admin-email-hint"), `${label}: the field reads its hint`);
  check(href === "/email#email-server", `${label}: the hint links to /email#email-server`);
  await input.scrollIntoViewIfNeeded();
  await page.evaluate(() => window.scrollBy(0, -120));
  const o = await overflow(page);
  check(noOverflow(o), `${label}: no horizontal overflow (${o.doc}/${o.body} <= ${o.view})`);
  await shot(page, `new-website-admin-${width}-email-field`);
  await shot(page, `new-website-admin-${width}-full`, true);
  await link.click();
  const part = await landedSection(page, "email-server", "Sifruno does not set up a way for websites to send email");
  say(`  link -> ${where(page)} ${JSON.stringify(part)}`);
  check(where(page) === "/email#email-server" && part.exists && part.holds, `${label}: the link opens the Email page at #email-server, whose section holds the same sentence`);
  note(`${label}: Email page section #email-server ${part.inView ? "is on screen" : `is not scrolled into view (top ${part.top}px)`}, page scrolled ${part.scrollY}px, after the link`);
  await shot(page, `new-website-admin-${width}-email-landed`);
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  await context.close();
}

// Probe, for comparison: the Main domain card's existing email link
// (components/dns-help.tsx, not changed here) to /email#email-dns.
for (const width of [1440, 390]) {
  const label = `customer ${width} probe`;
  const { context, page } = await open("customer", width);
  await go(page, domains(B));
  await page.locator(tid("show-point-domain")).click();
  await page.locator(tid("dns-help-email-link")).click();
  const part = await landedSection(page, "email-dns", "Before you change anything, look at your domain's MX record");
  say(`  ${label}: existing card link -> ${where(page)} ${JSON.stringify(part)}`);
  note(`${label}: the existing Domains card link to #email-dns ${part.inView ? "is on screen" : `is not scrolled into view either (top ${part.top}px)`}, page scrolled ${part.scrollY}px`);
  await shot(page, `probe-customer-${width}-existing-email-dns-link`);
  // And a fresh visit to the address the note links to.
  await go(page, "/email#email-website");
  const direct = await landedSection(page, "email-website", "This panel does not set up a way for your website to send email");
  say(`  ${label}: direct visit /email#email-website ${JSON.stringify(direct)}`);
  note(`${label}: a fresh visit to /email#email-website ${direct.inView ? "shows the section" : `does not scroll to the section (top ${direct.top}px)`}, page scrolled ${direct.scrollY}px`);
  await context.close();
}

await browser.close();
const failed = results.filter((r) => !r.ok);
say(`\n${results.length - failed.length} PASS, ${failed.length} FAIL`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "results.json"), `${JSON.stringify({ origin, ran_at: now.toISOString(), pass: results.length - failed.length, fail: failed.length, results, notes, shots }, null, 2)}\n`);
process.exit(failed.length ? 1 : 0);
