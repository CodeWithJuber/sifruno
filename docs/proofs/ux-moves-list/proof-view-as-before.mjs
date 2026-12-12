// Only the view-as section of proof-fix.mjs, run against the pre-fix build (c436153) to see whether finding 5 happens.
// ux-moves-list u01 proof, after the review fixes: Move a website here lists
// the moves in progress and the recent ones, and the Websites list marks a
// website being moved in (a running move, which has no row yet, is one line
// above the table). Added cases for the review's findings: a move that
// failed while the server still says "running" (it removes what the move
// made), a moved website deleted since (removed_at), a partly deleted row,
// a lost connection (the request aborted) then Try again, 503 on the read
// with the page reading again by itself, and viewing as a customer from a
// Websites row after the admin's own list showed moves.
//
// Stand-in answers only, in the pattern of docs/proofs/ux-site-warnings/
// proof.mjs: every /api/ request is answered in the browser with synthetic
// JSON shaped like the Go handlers (internal/wizard job.go Job/Step/Failure/
// Result, migrate.go Migration/VerifySummary; internal/api websites.go
// Website; the list is { jobs: [...] }, at most 20). No panel server, no
// broker, no dev VM. Nothing here is a secret: the CSRF value is 43 letters
// "c"; names are example.com/example.net.
//
//   NODE_PATH=/opt/node22/lib/node_modules node proof-fix.mjs <origin> <out-dir> <worktree>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, tree] = process.argv.slice(2);
if (!origin || !outDir || !tree) { console.error("usage: node proof-fix.mjs <origin> <out-dir> <worktree>"); process.exit(2); }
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
const gib = 1024 ** 3;
const hex = (d) => d.repeat(32);
const month = now.toISOString().slice(0, 7);
const usage = (used, limit, traffic) => ({ disk_used_bytes: used, disk_limit_bytes: limit, traffic_month: month, traffic_bytes: traffic, traffic_complete: true });
const website = (account_id, username, domain, change = {}) => ({
  account_id, username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: at(-24 * 36), revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: usage(Math.round(0.42 * gib), gib, Math.round(3.4 * gib)),
  aliases: [], redirect_count: 0, ...change,
});

// Hosting accounts here (the website's account_id).
const SHOP = hex("a"), BAKERY = hex("b"), BLOG = hex("c"), STORE = hex("d");
const sites = {
  shop: website(SHOP, "shopuser", "shop.example.com", { created_at: at(-3) }),
  bakery: website(BAKERY, "bakery", "bakery.example.com", { kind: "php", wordpress_version: "", admin_url: "", php_version: "8.2" }),
  blog: website(BLOG, "bloguser", "blog.example.com", { created_at: at(-30) }),
  store: website(STORE, "storeuser", "store.example.com", { created_at: at(-1) }),
};

// The migration's steps (internal/wizard job.go migrationStepTitles), and a
// backup file's own words for two of them (sitemodel.go archiveStepTitles).
const moveSteps = [
  ["source", "Read the website on the old server"], ["php", "Install the site's PHP version"], ["account", "Create the hosting account"],
  ["web", "Put the site live with PHP"], ["files", "Copy the website's files"], ["database", "Copy the databases"],
  ["cron", "Copy the scheduled jobs"], ["ssl", "Copy the website's certificate"], ["verify", "Compare the copy with the old site"],
  ["key", "Remove the migration key from the old server"],
];
const archiveTitles = { source: "Read the website from the backup file", key: "Delete the uploaded backup file" };
const createSteps = [["account", "Create the hosting account"], ["web", "Put the site live with PHP"], ["ssl", "Turn on https"], ["database", "Create the database"], ["wordpress", "Install WordPress"]];
const restartWhat = "The panel restarted while this website was being created.";
const restartWhy = "The panel stopped before the job finished, so it does not know how far the last step got.";
const restartNext = "Check Websites and Accounts, remove what was left, then create it again.";

// states: one letter per step: d done, r running, p pending, f failed, s skipped.
const stateOf = { d: "done", r: "running", p: "pending", f: "failed", s: "skipped" };
function steps(defs, states, start, archive = false) {
  return defs.map(([name, title], i) => {
    const state = stateOf[states[i]];
    const began = state === "pending" || state === "skipped" ? "" : second(at(start + i * 0.02));
    const ended = state === "done" || state === "failed" ? second(at(start + i * 0.02 + 0.01)) : "";
    return { name, title: archive && archiveTitles[name] ? archiveTitles[name] : title, state, message: state === "done" ? "Done." : "", started_at: began, finished_at: ended };
  });
}
const verifyDone = (finishedAt) => ({ running: false, ran: true, cutover_allowed: false, verdict: "differences", pages_compared: 12, pages_pass: 10, pages_warn: 2, pages_fail: 0,
  probes_pass: 0, probes_fail: 0, lines: [], finished_at: finishedAt, problems: ["2 pages differ from the old website."], why: "", next: "" });

// A move (kind "migration"), shaped like job.go Job with migrate.go Migration.
function move({ id, domain = "", user, host = "old.example.net", via = "whm", state, states, startH, error = null, account = "", gate = "closed", verify, keyRemoved, accepted }) {
  const archive = via === "archive";
  const created = second(at(startH));
  const job = {
    id, kind: "migration", domain, username: user, php_version: domain ? "8.2" : "", state,
    steps: steps(moveSteps, states, startH, archive), error,
    result: account ? { url: `http://${domain}/`, admin_url: `http://${domain}/wp-admin/`, wordpress_version: "", account_id: account, database: `${user}_wp` } : null,
    actor: "admin", created_at: created, updated_at: second(at(startH + 0.2)),
    migration: {
      source: hex(id[0] === "e" ? "9" : "8"), source_host: archive ? "a cPanel backup file" : host, source_user: user, via, tier: domain ? "standard" : undefined,
      www: Boolean(domain), php_source: domain ? "ea-php82" : undefined, wordpress: Boolean(domain),
      databases: account ? [`${user}_wp`] : [], database_users: account ? [`${user}_wp`] : [], tables: [], notes: [], converted: null, probes: [],
      verify, gate, accepted, address: "203.0.113.10",
      dns: account ? [{ name: domain, type: "A", value: "203.0.113.10" }] : undefined,
      key_removed: Boolean(keyRemoved),
      activity: [{ at: created, actor: "admin", what: archive ? `Started moving the account ${user} from a cPanel backup file.` : `Started moving the account ${user} from ${host}.` }],
    },
  };
  return JSON.parse(JSON.stringify(job)); // drops the undefined (omitempty) fields
}
// A website the wizard created (kind wordpress or php): no migration field.
function create({ id, domain, user, kind = "wordpress", state = "succeeded", states = "ddddd", startH, account = "" }) {
  return { id, kind, domain, username: user, php_version: "8.3", state, steps: steps(createSteps, states, startH), error: null,
    result: state === "succeeded" ? { url: `https://${domain}/`, admin_url: kind === "wordpress" ? `https://${domain}/wp-admin/` : "", wordpress_version: kind === "wordpress" ? "6.9" : "", account_id: account || hex("f") } : null,
    actor: "admin", created_at: second(at(startH)), updated_at: second(at(startH + 0.1)) };
}

// The moves of the cases. Ids are 32 hex characters (validJobId).
const ids = { noDomain: hex("1"), step5: hex("2"), copied: hex("3"), ready: hex("4"), finishing: hex("5"), failed: hex("6"), stopped: hex("7"), archive: hex("e"), creating: hex("0"), undoing: hex("8"), removed: hex("a") };
const J = {
  noDomain: () => move({ id: ids.noDomain, user: "olduser", state: "running", states: "rppppppppp", startH: -0.01 }),
  step5: () => move({ id: ids.step5, domain: "shop.example.com", user: "shopuser", state: "running", states: "ddddrppppp", startH: -0.2 }),
  copied: () => move({ id: ids.copied, domain: "shop.example.com", user: "shopuser", state: "succeeded", states: "dddddddddd", startH: -3, account: SHOP, verify: verifyDone(second(at(-2.7))), keyRemoved: true }),
  ready: () => move({ id: ids.ready, domain: "blog.example.com", user: "bloguser", state: "succeeded", states: "dddddddddd", startH: -30, account: BLOG, verify: verifyDone(second(at(-29.7))), keyRemoved: true, gate: "ready", accepted: { actor: "admin", at: second(at(-29)), reason: "The two differing pages show today's date." } }),
  finishing: () => move({ id: ids.finishing, domain: "store.example.com", user: "storeuser", state: "succeeded", states: "dddddddddr", startH: -1, account: STORE, verify: verifyDone(second(at(-0.9))) }),
  failed: () => move({ id: ids.failed, domain: "cafe.example.com", user: "cafeuser", state: "failed", states: "dddddfsssd", startH: -6,
    error: { step: "database", what: "The databases could not be copied.", why: "The old server stopped sending the database cafeuser_wp part way through.", next: "Check that the old server is running and has free disk space, then start the move again.", technical: "mysqldump: exit status 2: Lost connection to server during query" } }),
  stopped: () => move({ id: ids.stopped, domain: "news.example.com", user: "newsuser", state: "failed", states: "ddddfsssss", startH: -10,
    error: { step: "files", what: restartWhat, why: restartWhy, next: restartNext, technical: "job was running when the panel stopped; nothing was undone" } }),
  archive: () => move({ id: ids.archive, domain: "photos.example.com", user: "photos", via: "archive", state: "failed", states: "dddfsssssd", startH: -12,
    error: { step: "web", what: "The website could not be put live.", why: "The web server did not accept the website's settings.", next: "Start the move again. If it fails the same way, look at Technical details.", technical: "lswsctrl: config test failed" } }),
  creating: () => create({ id: ids.creating, domain: "new.example.com", user: "newuser", state: "running", states: "ddrpp", startH: -0.02 }),
  // runner.go fail(): the failed step, the later steps skipped and the error
  // are saved while the state is still "running"; "failed" comes after undo().
  undoing: () => move({ id: ids.undoing, domain: "cafe.example.com", user: "cafeuser", state: "running", states: "ddddfsssss", startH: -0.3,
    error: { step: "files", what: "The website's files could not be copied.", why: "The old server stopped sending files part way through.", next: "Check that the old server is running and has free disk space, then start the move again.", technical: "rsync: exit status 12" } }),
  // job.go RemovedAt: the website this move made was deleted from its page since.
  removed: () => ({ ...move({ id: ids.removed, domain: "oldshop.example.com", user: "oldshop", state: "succeeded", states: "dddddddddd", startH: -50, account: hex("9"), verify: verifyDone(second(at(-49.7))), keyRemoved: true }), removed_at: second(at(-40)) }),
  // job.go DeleteRevision: its hosting account was deleted, its database not yet.
  copiedPartly: () => ({ ...J.copied(), delete_revision: 9 }),
};
const finishedSites = () => [sites.shop, sites.bakery, sites.blog];
const creates = (n, fromH) => Array.from({ length: n }, (_, i) => create({ id: (i + 16).toString(16).padStart(2, "0").repeat(16), domain: `site${i + 1}.example.com`, user: `site${i + 1}user`, kind: i % 3 === 0 ? "php" : "wordpress", startH: fromH - i * 2 }));

const cases = [
  { key: "no-moves", jobs: () => [], sites: () => [sites.bakery] },
  { key: "running-no-domain", jobs: () => [J.noDomain()], sites: () => [sites.bakery] },
  { key: "running-step-5", jobs: () => [J.step5(), create({ id: hex("9"), domain: "bakery.example.com", user: "bakery", kind: "php", startH: -48, account: BAKERY })], sites: () => [sites.bakery] },
  { key: "finished", jobs: () => [J.copied(), J.ready()], sites: finishedSites },
  { key: "finishing", jobs: () => [J.finishing()], sites: () => [sites.store, sites.bakery] },
  { key: "failed", jobs: () => [J.failed()], sites: () => [sites.bakery] },
  { key: "stopped", jobs: () => [J.stopped()], sites: () => [sites.bakery] },
  // 20 jobs: the newest is a website being created; 5 moves among 15 creates.
  { key: "mixed-20", jobs: () => [J.creating(), J.copied(), J.ready(), J.failed(), J.stopped(), J.archive(), ...creates(14, -4)], sites: finishedSites },
  { key: "twenty-no-moves", jobs: () => creates(20, -1), sites: () => [sites.bakery] },
  // The list read fails with 503 (the server's detail when no runner is set
  // up), then answers on Try again.
  // It keeps failing until Try again, so the page's own reads again show.
  { key: "read-fails", fail: Infinity, jobs: () => [J.copied(), J.ready()], sites: finishedSites },
  { key: "undoing", jobs: () => [J.undoing()], sites: () => [sites.bakery] },
  { key: "removed", jobs: () => [J.removed(), J.ready()], sites: () => [sites.blog, sites.bakery] },
  // websites.go partlyDeletedWebsite: the row stays, as "partly_deleted".
  { key: "partly-deleted", jobs: () => [J.copiedPartly()], sites: () => [{ ...sites.shop, state: "partly_deleted", https: { on: false, not_after: "" }, revision: 9 }, sites.bakery] },
  // The first read answers; later ones lose the connection (the request is
  // aborted) until Try again.
  { key: "lost-connection", abortAfter: 1, jobs: () => [J.step5()], sites: () => [sites.bakery] },
];

const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
// The admin viewing as alice: the session takes her access (auth-api.ts restricted).
const viewAsSession = session({ username: "admin", role: "admin", view_as: "alice", routes: customerRoutes });
const restricted = (who) => who.role === "customer" || Boolean(who.view_as);
const logins = [{ username: "alice", name: "Alice Example", email: "alice@example.com", websites: [BAKERY], disabled: false, setup: "done", setup_expires_at: null, created_at: at(-24 * 30) }];
const hostContact = { name: "Example Hosting", email: "support@example.com", phone: "+1 555 0100", url: "https://help.example.com/", revision: 2 };
const budget = { month, cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 1200000, remaining_usd_micros: 8800000, approval_required: true, over_cap: false, reconciliation_required: false };
const updates = { installed: { version: "v0.9.1", release: true }, latest: { state: "found", tag: "v0.9.1", published_at: second(at(-48)), notes_url: "https://github.com/CodeWithJuber/sifruno/releases/tag/v0.9.1", installable: true, checked_at: second(at(-1)) }, update_available: false, release_installable: false, can_update: true, run: null };
const alertsAnswer = { enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: second(at(-0.05)), last_delivery: null, revision: 2 };

// ---- The stand-in server ---------------------------------------------------------
function world(who, c) { return { who, c, jobs: c.jobs(), sites: c.sites(), fail: c.fail ?? 0, abortAfter: c.abortAfter ?? -1, abort: true, okReads: 0, aborted: 0, jobReads: 0, siteReads: 0, requests: [], refused: [], unanswered: [] }; }
async function serve(context, w) {
  await context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    w.requests.push(`${method} ${path}`);
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, detail, error = "") => json(status, { type: "about:blank", title: status === 503 ? "Service Unavailable" : "Error", status, detail, error }, "application/problem+json");
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (path === "/api/v1/session/view-as" && method === "POST" && !restricted(w.who)) { w.who = viewAsSession; return json(200, viewAsSession); }
    if (restricted(w.who) && !customerMay(name ? table[name] : undefined)) { w.refused.push(`${method} ${path}`); return problem(403, "Your login cannot use this part of the panel.", "customer_not_allowed"); }
    if (method === "GET") {
      if (path === "/api/v1/websites/jobs") {
        w.jobReads++;
        if (w.fail > 0) { w.fail--; return problem(503, "Website creation is not set up on this server"); }
        if (w.abortAfter >= 0 && w.okReads >= w.abortAfter && w.abort) { w.aborted++; return route.abort("connectionreset"); }
        w.okReads++;
        return json(200, { jobs: w.jobs });
      }
      const one = /^\/api\/v1\/websites\/jobs\/([0-9a-f]{32})$/.exec(path);
      if (one) { const job = w.jobs.find((j) => j.id === one[1]); return job ? json(200, { job }) : problem(404, "That job was not found.", "job_not_found"); }
      if (path === "/api/v1/websites/sites") { w.siteReads++; return json(200, { sites: restricted(w.who) ? [sites.bakery] : w.sites }); }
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
      if (path === "/api/v1/websites/backup-storage") return json(200, { ready: false, public_key: "", configured: false, target: null, password_saved: false, nightly_at: "02:30", timezone: "UTC", last_drill: null, last_prune: null });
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

async function open(role, width, c) {
  const phone = width < 768;
  const who = role === "admin" ? adminSession : customerSession;
  const w = world(who, c);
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
const where = (page) => { const u = new URL(page.url()); return `${u.pathname}${u.search}`; };
const text = async (loc) => ((await loc.count()) ? (await loc.first().innerText()).replace(/\s+/g, " ").trim() : "");
const overflow = (page) => page.evaluate(() => ({ doc: document.documentElement.scrollWidth, body: document.body.scrollWidth, view: window.innerWidth }));
const noOverflow = (o) => o.doc <= o.view && o.body <= o.view;
const top = (loc) => loc.first().evaluate((el) => Math.round(el.getBoundingClientRect().top + window.scrollY));
const localWhen = (iso) => new Intl.DateTimeFormat("en-US", { dateStyle: "medium", timeStyle: "short", timeZone: timezoneId }).format(new Date(iso)).replace(/\s+/g, " ");
const moveHref = (id) => `/websites/move/${id}`;

// What each move's line on Move a website here must say.
const lead = "Moves under way and recent ones, among the server's 20 newest attempts to create or move a website (failed ones included). An older move is not listed.";
const busyMove = "This server moves or creates one website at a time, so a new move can start once this one has ended.";
const busyCreate = "A website is being created on this server right now. It makes one website at a time, so a new move can start once that has ended.";
const want = {
  [ids.noDomain]: { state: "running", name: "Hosting account olduser", badge: "Copying", origin: "From old.example.net", note: "Its domain shows once the website has been read.", detail: "Step 1 of 10: Read the website on the old server", open: "Open the move" },
  [ids.step5]: { state: "running", name: "shop.example.com", badge: "Copying", origin: "From old.example.net into hosting account shopuser", detail: "Step 5 of 10: Copy the website's files", open: "Open the move" },
  [ids.copied]: { state: "copied", name: "shop.example.com", badge: "Copied", origin: "From old.example.net into hosting account shopuser", detail: "Next: check the differences with the old website.", open: "Its last steps" },
  [ids.ready]: { state: "ready", name: "blog.example.com", badge: "Ready for Cutover", origin: "From old.example.net into hosting account bloguser", detail: "Next: change the domain's DNS records.", open: "Open the move" },
  [ids.finishing]: { state: "finishing", name: "store.example.com", badge: "Finishing", origin: "From old.example.net into hosting account storeuser", detail: "Copied. Its last step removes the move's key from the old server.", open: "Open the move" },
  [ids.failed]: { state: "failed", name: "cafe.example.com", badge: "Failed", origin: "From old.example.net into hosting account cafeuser", detail: "", open: "See what happened",
    problem: ["The databases could not be copied.", "The old server stopped sending the database cafeuser_wp part way through.", "Next step: Check that the old server is running and has free disk space, then start the move again."], technical: [`Job: ${ids.failed}`, "mysqldump: exit status 2"] },
  [ids.stopped]: { state: "stopped", name: "news.example.com", badge: "Stopped", origin: "From old.example.net into hosting account newsuser", detail: "", open: "See what happened",
    // The server's restart words are said for a move; its own words stay under Technical details.
    problem: ["The panel restarted while this website was being moved.", "The panel stopped before the move ended, so it does not know how far the last step got.", "Next step: Check Websites and Accounts, remove what was left, then start the move again."], technical: [`Job: ${ids.stopped}`, "job was running when the panel stopped"] },
  [ids.archive]: { state: "failed", name: "photos.example.com", badge: "Failed", origin: "From a cPanel backup file into hosting account photos", detail: "", open: "See what happened",
    problem: ["The website could not be put live.", "The web server did not accept the website's settings.", "Next step: Start the move again. If it fails the same way, look at Technical details."], technical: [`Job: ${ids.archive}`] },
  // Failed while the server still says "running": never "Copying" or "Finishing".
  [ids.undoing]: { state: "failed", name: "cafe.example.com", badge: "Failed", origin: "From old.example.net into hosting account cafeuser", detail: "The server is removing what the move made here.", open: "See what happened",
    problem: ["The website's files could not be copied.", "The old server stopped sending files part way through.", "Next step: Check that the old server is running and has free disk space, then start the move again."], technical: [`Job: ${ids.undoing}`, "rsync: exit status 12"] },
  // Deleted since: no "Its last steps" as the main action.
  [ids.removed]: { state: "removed", name: "oldshop.example.com", badge: "Website deleted", origin: "From old.example.net into hosting account oldshop", detail: "The website was deleted from this server after the move, so its last steps no longer apply.", open: "Open the move", outline: true },
};
const forbidden = /\bjobs?\b|\bmigrations?\b|\bkind\b/i;

async function checkLines(page, label, expectIds, jobs) {
  const lines = page.locator(tid("move-history-line"));
  const n = await lines.count();
  const got = [];
  for (let i = 0; i < n; i++) got.push(await lines.nth(i).getAttribute("data-job"));
  say(`  lines: ${got.map((id) => id.slice(0, 4)).join(", ") || "none"}`);
  check(JSON.stringify(got) === JSON.stringify(expectIds), `${label}: the list shows ${expectIds.length} move${expectIds.length === 1 ? "" : "s"}, newest first, and nothing else`);
  for (let i = 0; i < n; i++) {
    const line = lines.nth(i), id = got[i], e = want[id];
    if (!e) continue;
    const job = jobs.find((j) => j.id === id);
    const state = await line.getAttribute("data-state");
    const name = await text(line.locator(tid("move-history-name")));
    const badge = await text(line.locator(tid("move-history-state")));
    const originLine = await text(line.locator(tid("move-history-origin")));
    const note = await text(line.locator(tid("move-history-name-note")));
    const detail = await text(line.locator(tid("move-history-detail")));
    const when = await text(line.locator(tid("move-history-when")));
    const datetime = await line.locator(`${tid("move-history-when")} time`).getAttribute("datetime");
    const link = line.locator(tid("move-history-open"));
    const href = await link.getAttribute("href");
    const linkText = await link.evaluate((el) => [...el.childNodes].filter((c) => !(c.nodeType === 1 && c.classList.contains("sr-only"))).map((c) => c.textContent).join("").trim());
    const all = await text(line);
    say(`  [${id.slice(0, 4)} ${state}] "${name}" | ${badge} | "${originLine}" | "${note}" | "${detail}" | "${when}" | <a href=${href}>${linkText}</a>`);
    const sub = `${label} ${e.name} (${e.badge})`;
    check(state === e.state && badge === e.badge, `${sub}: its state is "${e.badge}"`);
    check(name === e.name, `${sub}: it is named "${e.name}"`);
    check(originLine === e.origin, `${sub}: it says where it comes from: "${e.origin}"`);
    check(note === (e.note ?? ""), `${sub}: ${e.note ? `it says why it has no domain: "${e.note}"` : "no note about its name"}`);
    check(detail === e.detail, `${sub}: ${e.detail ? `it says "${e.detail}"` : "no line beyond its problem"}`);
    check(datetime === job.created_at && when === `Started ${localWhen(job.created_at)}`, `${sub}: it says when it started on the reader's clock (${when})`);
    check(href === moveHref(id) && linkText === e.open, `${sub}: one link, "${e.open}", to ${moveHref(id)}`);
    check(await line.locator("a").count() === 1, `${sub}: the line has exactly one link`);
    if (e.outline) check(!(await link.getAttribute("class")).split(/\s+/).includes("bg-primary"), `${sub}: its link is not the main action`);
    check(!forbidden.test(all.replace(/Technical details.*/s, "")), `${sub}: no "job", "migration" or "kind" in its words`);
    if (e.problem) {
      const p = await text(line.locator(tid("move-history-problem")));
      const details = line.locator(`${tid("move-history-problem")} details`);
      const isOpen = await details.evaluate((el) => el.open);
      check(e.problem.every((s) => p.includes(s)), `${sub}: it says what happened, why, and the next step`);
      check(!isOpen && !p.includes(id), `${sub}: the ids are not shown until Technical details is opened`);
      await details.locator("summary").click();
      const tech = await text(details);
      say(`  technical: "${tech.slice(0, 160)}"`);
      check(e.technical.every((s) => tech.includes(s)), `${sub}: Technical details holds the move's id and the server's own words`);
      check(await line.locator('[role="alert"]').count() === 0, `${sub}: an old failure is not announced as an alert`);
    }
  }
}

// ---- A lost connection on Move a website here -----------------------------------
// The first read answered; the next one (5 s later, while the move runs)
// loses the connection. The running move's line is then what the last read
// found, with no spinner, and the one-at-a-time note goes; Try again, once
// the connection is back, reads it afresh.
async function lostOnMovePage(page, label, w, width) {
  const alert = page.locator(tid("move-history-read-problem"));
  await alert.waitFor({ timeout: 12000 }).catch(() => {});
  await page.waitForTimeout(300);
  const said = await text(alert);
  say(`  lost connection: "${said}" (reads aborted: ${w.aborted})`);
  check(w.aborted >= 1 && said.includes("The recent moves could not be read.") && said.includes("The panel could not reach its server."), `${label}: a lost connection says the list could not be read, and why`);
  check(said.includes("If the panel restarted, a move that was running has stopped. Press Try again to see where each move is; the page also tries again by itself."), `${label}: it says a restart stops a running move, and to press Try again to see where it is`);
  const line = page.locator(tid("move-history-line")).first();
  const badge = await text(line.locator(tid("move-history-state")));
  const detail = await text(line.locator(tid("move-history-detail")));
  const spinning = await page.locator(`${tid("move-history")} .motion-safe\\:animate-spin`).count();
  say(`  stale line: [${await line.getAttribute("data-stale")}] ${badge} | "${detail}" | spinners ${spinning}`);
  check(await line.getAttribute("data-stale") === "true" && badge === "Not known now" && detail === "When last read: Step 5 of 10: Copy the website's files", `${label}: the running move's line says it is what the last read found`);
  check(spinning === 0, `${label}: no spinner in the list while it could not be read`);
  check(await page.locator(tid("move-busy")).count() === 0, `${label}: no one-at-a-time note from the old answer`);
  const o = await overflow(page);
  check(noOverflow(o), `${label}: no horizontal overflow while the connection is lost (${o.doc}/${o.body} <= ${o.view})`);
  await page.locator(tid("move-history")).scrollIntoViewIfNeeded();
  await shot(page, `move-${width}-lost-connection-stale`);
  w.abort = false;
  await alert.getByRole("button", { name: /Try again/ }).click();
  await alert.waitFor({ state: "detached", timeout: 8000 }).catch(() => {});
  await page.waitForTimeout(300);
  const again = await text(line.locator(tid("move-history-state")));
  check(await alert.count() === 0 && await line.getAttribute("data-stale") === null && again === "Copying" && await page.locator(tid("move-busy")).count() === 1, `${label}: Try again reads the list afresh: the line is "Copying" again and the note is back`);
  await shot(page, `move-${width}-lost-connection-after-try-again`);
}

// ---- Move a website here --------------------------------------------------------
const moveExpect = {
  "no-moves": { ids: [], empty: "Moves you start below are listed here while they run and after they end.", busy: "" },
  "running-no-domain": { ids: [ids.noDomain], busy: busyMove, holder: ids.noDomain },
  "running-step-5": { ids: [ids.step5], busy: busyMove, holder: ids.step5 },
  finished: { ids: [ids.copied, ids.ready], busy: "" },
  finishing: { ids: [ids.finishing], busy: busyMove, holder: ids.finishing },
  failed: { ids: [ids.failed], busy: "" },
  stopped: { ids: [ids.stopped], busy: "" },
  "mixed-20": { ids: [ids.copied, ids.failed, ids.stopped, ids.archive, ids.ready], busy: busyCreate },
  "twenty-no-moves": { ids: [], empty: "None of the server's 20 newest attempts to create or move a website was a move, so an older move is not listed. Moves you start below are listed here.", busy: "" },
  "read-fails": { ids: [ids.copied, ids.ready], busy: "", fails: true },
  // It still holds the server's one slot while it removes what it made.
  undoing: { ids: [ids.undoing], busy: busyMove, holder: ids.undoing },
  removed: { ids: [ids.ready, ids.removed], busy: "" },
  "partly-deleted": { ids: [ids.copied], busy: "" },
  "lost-connection": { ids: [ids.step5], busy: busyMove, holder: ids.step5, lost: true },
};

// ---- Viewing as a customer from a Websites row, after the admin's own list showed moves
// AppShell's switchView navigates to /websites; the list may stay mounted,
// so it must drop the admin's moves, not show them to the customer's view.
for (const width of [1440, 390]) {
  const label = `Websites view as customer ${width}`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("admin", width, cases.find((c) => c.key === "running-step-5"));
  await go(page, "/websites");
  await page.locator(tid("website-move-arriving")).first().waitFor({ timeout: 15000 }).catch(() => {});
  check(await page.locator(tid("website-move-arriving")).count() === 1, `${label}: as the admin, the running move's line shows above the table`);
  await page.locator(`${tid("website-row")}[data-domain="bakery.example.com"]`).getByTestId("website-actions").click();
  await page.getByRole("menu").getByTestId("row-view-as").click();
  await page.getByTestId("end-view-as").waitFor({ timeout: 15000 }).catch(() => {});
  const switched = w.requests.length;
  await page.waitForTimeout(6000); // longer than the 5 s the admin's list read again while the move ran
  const later = w.requests.slice(switched).filter((r) => r.startsWith("GET /api/v1/websites/jobs"));
  say(`  after the switch: ${where(page)}; arriving ${await page.locator(tid("website-move-arriving")).count()}, marks ${await page.locator(tid("website-move")).count()}, moves problem ${await page.locator(tid("website-moves-problem")).count()}; reads of the moves since: ${later.length}`);
  check(where(page) === "/websites" && await page.getByTestId("end-view-as").isVisible(), `${label}: the panel views as alice, on Websites`);
  check(await page.locator(tid("website-move-arriving")).count() === 0 && await page.locator(tid("website-move")).count() === 0 && await page.locator(tid("website-moves-problem")).count() === 0, `${label}: no move line, no mark and no problem about moves in the customer's view`);
  check(later.length === 0, `${label}: the customer's view does not read the server's moves`);
  await shot(page, `websites-view-as-${width}`);
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  check(w.refused.length === 0 && w.unanswered.length === 0, `${label}: every request answered, none refused${w.refused.length || w.unanswered.length ? ` (${[...w.refused, ...w.unanswered].join(", ")})` : ""}`);
  await context.close();
}

await browser.close();
const failed = results.filter((r) => !r.ok);
say(`\n${results.length - failed.length} PASS, ${failed.length} FAIL`);
writeFileSync(join(outDir, "transcript-viewas-old.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "results-viewas-old.json"), `${JSON.stringify({ origin, ran_at: now.toISOString(), timezoneId, pass: results.length - failed.length, fail: failed.length, results, shots }, null, 2)}\n`);
process.exit(failed.length ? 1 : 0);
