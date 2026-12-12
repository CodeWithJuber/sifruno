// ux-site-warnings-fix u01 proof: Domains and SSL's "certificate not
// renewed" notice tells the true cause, one threshold and one date
// everywhere, and New website's email hint stays on the form.
//
// Review findings (scratchpad ux-t/fix/review.md) shown here:
// 1 certificates off on this server (an alias says https "off"): the admin
//   is told to run the installer again with --acme-email, a customer that
//   only its host can set them up; no "30 days", "every few hours" or
//   journalctl; no button.
// 2 the website's folder changed: the folder is the cause, with Settings
//   (admin) or Files (customer) as the step.
// 3 Check now says the domain points here: the notice already says what
//   next (admin: the narrowed log command; customer: contact the host now).
// 5 13.5 days left: Domains, the Overview's checklist and its header agree.
// 6 a copied certificate's line and the notice say the same day, in the
//   reader's time zone (America/Los_Angeles here, 03:00 UTC end).
// 8 the log command is narrowed to the domain.
// 9 New website's email field: a short description with no link.
// 11 no public address: the step says why, in the address note's words.
//
// Stand-in answers only, in the pattern of ux-t/u01/proof.mjs: every /api/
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
const timezoneId = "America/Los_Angeles";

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
// The certificate cases. Each website has its own domain.
const A = id("a"), B = id("b"), C = id("c"), D = id("d"), E = id("e"), F = id("f"), G = id("1"), H = id("2"), I = id("3"), J = id("4");
// 03:00 UTC ten days on: still the day before in Los Angeles.
const tenDaysAt3 = (() => { const d = new Date(now.getTime() + 10 * 24 * 3600 * 1000); return new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate(), 3, 0, 0)).toISOString(); })();
const sites = {
  // 10 days left: renewal missed; DNS points elsewhere.
  [A]: website(A, "shopuser", "shop.example.com", { https: { on: true, not_after: at(24 * 10 - 1) } }),
  // 40 days left: fine; a PHP website.
  [B]: website(B, "bakery", "bakery.example.com", { kind: "php", wordpress_version: "", admin_url: "", php_version: "8.2", https: { on: true, not_after: at(24 * 40) } }),
  // Expired 3 days ago.
  [C]: website(C, "blog", "blog.example.com", { https: { on: true, not_after: at(-24 * 3) } }),
  // Copied from the old server, ending at 03:00 UTC about 10 days on.
  [D]: website(D, "moved", "moved.example.com", { https: { on: true, not_after: tenDaysAt3, source: "copied" } }),
  // Copied from the old server, 60 days left.
  [E]: website(E, "store", "store.example.com", { https: { on: true, not_after: at(24 * 60), source: "copied" }, aliases: [] }),
  // Certificates not set up on this server: the alias the copied
  // certificate does not cover says "off" (websiteAliases, certs == nil).
  [F]: website(F, "plain", "plain.example.com", { https: { on: true, not_after: at(24 * 10 - 1) }, aliases: [{ name: "www.plain.example.com", https: "on" }, { name: "plain.example.net", https: "off" }] }),
  // The website's folder was changed from inside the hosting account.
  [G]: website(G, "folder", "folder.example.com", { https: { on: true, not_after: at(24 * 10 - 1) }, site_folder_changed: true }),
  // DNS points here, and the renewal still failed.
  [H]: website(H, "here", "here.example.com", { https: { on: true, not_after: at(24 * 10 - 1) } }),
  // The panel was not given this server's public address.
  [I]: website(I, "noaddr", "noaddr.example.com", { https: { on: true, not_after: at(24 * 10 - 1) } }),
  // 13.5 days left: the edge the checklist used to miss.
  [J]: website(J, "edge", "edge.example.com", { https: { on: true, not_after: at(24 * 13.5) } }),
};
const pointTo = { type: "A", address: "203.0.113.10" };
const withoutAddress = new Set([I]);
const detail = (s) => ({ ...s, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [], ...(withoutAddress.has(s.account_id) ? {} : { point_to: pointTo }) });

const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const restricted = (who) => who.role === "customer" || Boolean(who.view_as);
const ownSites = () => [A, B, C, D, E, F, G, H, I, J];

const logins = [{ username: "alice", name: "Alice Example", email: "alice@example.com", websites: [A, B, C, D, E, F, G, H, I, J], disabled: false, setup: "done", setup_expires_at: null, created_at: at(-24 * 30) }];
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
const pointsHere = new Set([H]);
const dnsOf = (s) => ({ checked_at: second(at(0)), point_to: pointTo,
  names: [s.domain, ...(s.aliases.some((a) => a.name === `www.${s.domain}`) ? [`www.${s.domain}`] : [])].map((name) => pointsHere.has(s.account_id)
    ? { name, state: "points_here", addresses: [pointTo.address] }
    : { name, state: "points_elsewhere", addresses: ["198.51.100.7"] }) });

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
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone, timezoneId, locale: "en-US" });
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

// ---- The Domains and SSL tab ---------------------------------------------------------
const narrowed = (d) => `journalctl -u sifruno --since -2d | grep 'acme: ${d}'`;
const retry = "If it points elsewhere, point it here; the panel tries again within 6 hours.";
const cases = [
  { key: "dns-10-days", site: A, domain: "shop.example.com", open: true, why: "dns", go: "card-check", check: "Points somewhere else" },
  { key: "40-days", site: B, domain: "bakery.example.com", open: false },
  { key: "expired", site: C, domain: "blog.example.com", open: true, expired: true },
  { key: "copied-10-days", site: D, domain: "moved.example.com", open: true, why: "dns", copied: true, go: "card-check", sameDay: true, days: "\\d+" },
  { key: "copied-60-days", site: E, domain: "store.example.com", open: true, copiedLine: true },
  { key: "certificates-off", site: F, domain: "plain.example.com", open: true, why: "certificates-off" },
  { key: "folder-changed", site: G, domain: "folder.example.com", open: true, why: "folder-changed" },
  { key: "points-here", site: H, domain: "here.example.com", open: true, why: "dns", go: "card-check", check: "Points here" },
  { key: "no-address", site: I, domain: "noaddr.example.com", open: true, why: "dns", go: "card-record" },
  { key: "13.5-days", site: J, domain: "edge.example.com", open: true, why: "dns", go: "card-check", days: 14 },
];
const expectWords = (c, role) => {
  const d = c.domain;
  const ends = new RegExp(`^It ends on .+, ${c.days ?? 10} days from now\\.`);
  if (c.why === "certificates-off") return role === "admin"
    ? { ends, cause: "Certificates are not set up on this server, so the panel cannot renew it.", next: "Next step: set up certificates on this server before then. The panel then renews it by itself.", go: undefined, after: "On the server, as root, run the installer again with your email address: ./install.sh --acme-email you@example.com" }
    : { ends, cause: "Certificates are not set up on this server, so the panel cannot renew it.", next: `Next step: contact ${host} before then. Only ${host} can set up certificates on this server.`, go: undefined, after: undefined };
  if (c.why === "folder-changed") return role === "admin"
    ? { ends, cause: "The website's folder was changed from inside the hosting account, so the panel cannot install a new certificate.", next: "Next step: fix the folder on the website's Settings tab.", go: "Go to Settings", href: `/websites/sites/${c.site}/settings`, after: "Then the panel tries again by itself, within a week." }
    : { ends, cause: "The website's folder, public_html, was renamed, replaced or removed, or its permissions changed, so the panel cannot install a new certificate.", next: "Next step: put the old public_html back in Files.", go: "Go to Files", href: `/websites/sites/${c.site}/files`, after: `Then the panel tries again by itself, within a week. If you cannot put it back, contact ${host}.` };
  const cause = `The panel does not show why. The most common cause is that ${d} ${c.copied ? "still points at the old server." : "no longer points at this server."}`;
  const next = c.go === "card-record"
    ? (role === "admin"
      ? `Next step: check that ${d} points at this server. The panel was not given this server's public address, so it cannot show the value to enter. On the server, as root, run install.sh again with --public-ip and the address visitors reach this server at, such as --public-ip 203.0.113.10.`
      : `Next step: check that ${d} points at this server. The panel does not know this server's public address, so it cannot show the value to enter. Ask ${host} for the address to use.`)
    : `Next step: press Check now below to see where ${d} points.`;
  const after = role === "admin"
    ? `${retry} If it already points here, something else stops the renewal; the panel's log on the server says what: ${narrowed(d)}`
    : `${retry} If it already points here, contact ${host} now: only they can see why.`;
  return { ends, cause, next, go: c.go === "card-record" ? "Go to the record" : "Go to Check now", after };
};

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
  check(shown === Boolean(c.why), `${label}: the not-renewed notice is ${c.why ? "shown" : "absent"}`);
  if (shown) {
    const why = await notice.getAttribute("data-why");
    const title = await text(page.locator(tid("certificate-not-renewed-title")));
    const when = await text(page.locator(tid("certificate-not-renewed-when")));
    const cause = await text(page.locator(tid("certificate-not-renewed-cause")));
    const next = await text(page.locator(tid("certificate-not-renewed-next")));
    const after = await text(page.locator(tid("certificate-not-renewed-after")));
    const goButton = page.locator(tid("certificate-not-renewed-go"));
    const goLabel = await text(goButton);
    const all = await text(notice);
    const want = expectWords(c, role);
    say(`  notice [${why}]: "${title}" | "${when}" | "${cause}" | "${next}" | [${goLabel || "no button"}] | "${after}"`);
    check(why === c.why, `${label}: the notice's cause is ${c.why}`);
    check(title === `The certificate for ${c.domain} has not renewed`, `${label}: the notice says the certificate has not renewed`);
    check(want.ends.test(when), `${label}: the notice says when it ends (${c.days ?? 10} days from now)`);
    check(cause === want.cause, `${label}: the cause is the ${c.why === "dns" ? "most common one, said as that" : "true one"}`);
    check(next === want.next, `${label}: the next step is the ${c.why === "dns" ? (c.go === "card-record" ? "record, with why it has no value" : "check below") : c.why === "folder-changed" ? "folder's" : role === "admin" ? "installer" : "host's"}`);
    check(goLabel === (want.go ?? ""), `${label}: the button is ${want.go ? `"${want.go}"` : "absent: nothing on the panel does it"}`);
    check(after === (want.after ?? ""), `${label}: what follows: ${want.after ? `"${want.after.slice(0, 60)}…"` : "nothing"}`);
    if (c.why === "certificates-off" || c.why === "folder-changed") check(!/30 days before|every few hours|journalctl|within 6 hours/.test(c.why === "certificates-off" ? all : all.replace(/30 days before the end/, "")), `${label}: no promise of a retry that does not come`);
    if (c.why === "certificates-off") check(role === "admin" ? /--acme-email/.test(all) : !/install\.sh|as root|--acme-email|journalctl|30 days/.test(all), `${label}: ${role === "admin" ? "the admin gets --acme-email" : "a customer gets no server step"}`);
    if (role === "customer") check(!/journalctl|on the server|as root|install\.sh|\blog\b/i.test(all), `${label}: a customer is never sent to the server`);
    check(!/within a day|every few hours/.test(all), `${label}: no "within a day" and no "every few hours"`);
    if (want.href) {
      const href = await goButton.getAttribute("href");
      const tag = await goButton.evaluate((el) => el.tagName);
      say(`  go: <${tag.toLowerCase()} href=${href}>`);
      check(tag === "A" && href === want.href, `${label}: "${want.go}" links to ${want.href}`);
    }
    // Near the top: before the certificate and HTTPS section, on the first screen.
    const n = await box(notice), https = await box(page.locator(tid("always-https-section")));
    say(`  notice top=${n.top} (viewport ${n.h}); certificate section top=${https.top}`);
    check(n.top < https.top, `${label}: the notice comes before the certificate and HTTPS section`);
    check(n.top < n.h, `${label}: the notice starts on the first screen without scrolling (top ${n.top} < ${n.h})`);
    if (c.sameDay) {
      const origin = await text(page.locator(tid("domain-certificate-origin")));
      const noticeDay = /^It ends on (.+), \d+ days? from now\./.exec(when)?.[1];
      const originDay = /valid until (.+?)\. The panel replaces it/.exec(origin)?.[1];
      const utcDay = new Intl.DateTimeFormat("en-US", { dateStyle: "medium", timeZone: "UTC" }).format(new Date(tenDaysAt3));
      say(`  same day? notice "${noticeDay}", copied line "${originDay}", the UTC day would be "${utcDay}" (time zone ${timezoneId})`);
      check(noticeDay && noticeDay === originDay && noticeDay !== utcDay, `${label}: the copied line and the notice say one day, the reader's (${noticeDay}), not UTC's (${utcDay})`);
    }
  }
  if (c.expired) {
    const blocked = await text(page.locator(tid("always-https-blocked")));
    say(`  expired: "${blocked}"`);
    check(/has expired/.test(blocked) && /still points at this server as shown below/.test(blocked), `${label}: the expired certificate keeps its own words beside Always use HTTPS`);
  }
  if (c.copiedLine) {
    const originLine = await text(page.locator(tid("domain-certificate-origin")));
    say(`  copied: "${originLine}"`);
    check(/^Copied from the old server when the website moved here, valid until/.test(originLine), `${label}: the copied certificate keeps its own line`);
  }
  const o = await overflow(page);
  check(noOverflow(o), `${label}: no horizontal overflow (${o.doc}/${o.body} <= ${o.view})`);
  await shot(page, `domains-${role}-${width}-${c.key}`);
  await shot(page, `domains-${role}-${width}-${c.key}-full`, true);
  if (c.go === "card-check" && c.check) {
    await page.locator(tid("certificate-not-renewed-go")).click();
    await page.waitForTimeout(500);
    const focused = await page.evaluate(() => document.activeElement?.getAttribute("data-testid"));
    const inView = await page.locator(tid("dns-check-now")).evaluate((el) => { const r = el.getBoundingClientRect(); return r.top >= 0 && r.bottom <= innerHeight; });
    say(`  after Go to Check now: focus on ${focused}; Check now in view: ${inView}`);
    check(focused === "dns-check-now" && inView, `${label}: "Go to Check now" moves focus to Check now, on screen`);
    await page.keyboard.press("Enter");
    await page.locator(tid("dns-check-when")).waitFor({ timeout: 8000 }).catch(() => {});
    const line = await text(page.locator(tid("dns-main-domain-check-0")));
    say(`  check: "${line}"`);
    check(line.startsWith(c.check), `${label}: Check now answers "${c.check}"`);
    await shot(page, `domains-${role}-${width}-${c.key}-checked`);
    if (c.key === "points-here") {
      // The answer is "Points here", and the notice above already says what
      // to do then: no wait, the admin's log command or the host now.
      const after = await text(page.locator(tid("certificate-not-renewed-after")));
      check(role === "admin" ? after.includes(`If it already points here, something else stops the renewal; the panel's log on the server says what: ${narrowed(c.domain)}`) : after.includes(`If it already points here, contact ${host} now: only they can see why.`), `${label}: with "Points here", the notice gives the next step (${role === "admin" ? "the narrowed log command" : "contact the host now"})`);
      await notice.scrollIntoViewIfNeeded();
      await shot(page, `domains-${role}-${width}-${c.key}-notice-after-check`);
    }
  }
  if (c.go === "card-record") {
    await page.locator(tid("certificate-not-renewed-go")).click();
    await page.waitForTimeout(500);
    const focused = await page.evaluate(() => { const el = document.activeElement; return el?.tagName === "SUMMARY" ? el.closest("details")?.getAttribute("data-testid") : el?.getAttribute("data-testid"); });
    const record = await text(page.locator('[data-testid="point-domain"]'));
    say(`  after Go to the record: focus on the summary of ${focused}; card says: "${record.slice(0, 200)}…"`);
    check(focused === "point-domain", `${label}: "Go to the record" moves focus to the Main domain's card`);
    check(/This server's public address/.test(record), `${label}: the card's record shows no value, as the notice says`);
    await shot(page, `domains-${role}-${width}-${c.key}-go`);
  }
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  check(w.refused.length === 0 && w.unanswered.length === 0, `${label}: every request answered, none refused${w.refused.length || w.unanswered.length ? ` (${[...w.refused, ...w.unanswered].join(", ")})` : ""}`);
  await context.close();
}

// ---- Finding 5: the Overview agrees at 13.5 days -------------------------------------------
for (const role of ["admin", "customer"]) for (const width of [1440, 390]) {
  const label = `${role} ${width} Overview 13.5 days`;
  say(`== ${label} (edge.example.com)`);
  const { context, page, w, errors } = await open(role, width);
  await go(page, `/websites/sites/${J}`);
  await page.locator(tid("website-https")).waitFor({ timeout: 15000 });
  await page.waitForTimeout(600);
  const header = page.locator(`${tid("website-https")} [data-tone]`);
  const tone = await header.first().getAttribute("data-tone");
  const headerText = await text(page.locator(tid("website-https")));
  const line = page.locator(`${tid("health-line")}[data-check="https"]`);
  const lineState = await line.count() ? await line.first().getAttribute("data-state") : "absent (not listed: ok)";
  const lineText = await text(line);
  say(`  header: "${headerText}" tone=${tone}; checklist https: ${lineState} "${lineText}"`);
  check(tone === "attention", `${label}: the header's certificate light needs attention`);
  check(lineState === "attention", `${label}: the checklist's HTTPS line needs attention`);
  check(/14 days from now/.test(lineText), `${label}: the checklist counts 14 days, as Domains and SSL does`);
  await line.first().scrollIntoViewIfNeeded().catch(() => {});
  await shot(page, `overview-${role}-${width}-13.5-days`);
  await shot(page, `overview-${role}-${width}-13.5-days-full`, true);
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  check(w.refused.length === 0 && w.unanswered.length === 0, `${label}: every request answered, none refused${w.refused.length || w.unanswered.length ? ` (${[...w.refused, ...w.unanswered].join(", ")})` : ""}`);
  await context.close();
}

// ---- Finding 9: New website's email field ----------------------------------------------------
const hintWords = "WordPress sends password resets to this address. Sifruno does not set up a way for websites to send email, so it may not arrive.";
for (const width of [1440, 390]) {
  const label = `admin ${width} New website`;
  say(`== ${label}: the WordPress email field`);
  const { context, page, errors } = await open("admin", width);
  await go(page, "/websites/new");
  const input = page.locator("#nw-admin-email");
  await input.waitFor({ timeout: 15000 });
  const hintBox = page.locator("#nw-admin-email-hint");
  const hint = await text(hintBox);
  const describedBy = await input.getAttribute("aria-describedby");
  const links = await hintBox.locator("a, button").count();
  say(`  hint: "${hint}" | aria-describedby=${describedBy} | links or buttons in it: ${links}`);
  check(hint === hintWords, `${label}: the field says what the address is for and that email may not arrive, in two sentences`);
  check(links === 0 && await page.locator(tid("admin-email-hint-link")).count() === 0, `${label}: the description holds no link that leaves the form`);
  check((describedBy ?? "").split(" ").includes("nw-admin-email-hint"), `${label}: the field reads its description`);
  // Typing and then tabbing through the field stays on the form.
  await input.fill("admin@example.com");
  await input.press("Tab");
  await page.waitForTimeout(300);
  check(where(page) === "/websites/new" && await input.inputValue() === "admin@example.com", `${label}: after typing and tabbing on, the form and its entry are still there`);
  await input.scrollIntoViewIfNeeded();
  await page.evaluate(() => window.scrollBy(0, -120));
  const o = await overflow(page);
  check(noOverflow(o), `${label}: no horizontal overflow (${o.doc}/${o.body} <= ${o.view})`);
  await shot(page, `new-website-admin-${width}-email-field`);
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  await context.close();
}

await browser.close();
const failed = results.filter((r) => !r.ok);
say(`\n${results.length - failed.length} PASS, ${failed.length} FAIL`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "results.json"), `${JSON.stringify({ origin, ran_at: now.toISOString(), timezoneId, pass: results.length - failed.length, fail: failed.length, results, notes, shots }, null, 2)}\n`);
process.exit(failed.length ? 1 : 0);
