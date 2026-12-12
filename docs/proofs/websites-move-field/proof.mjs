// Root's rerun of the unit's proof (proof-u01-first.mjs), with the review
// fixes' checks: under-way reads each busy move on its own, and the
// Suspend race. transcript.txt is this file on a740f73 (299/0);
// transcript-pre-fix.txt is this file on the merged unit f016f46 (286/13).

// websites-move-field u01 proof: the Websites list marks a website being
// moved in from the move the website carries itself (internal/api
// websites.go Website.Move, read from the move's own record), not from the
// server's newest 20 jobs. A running move, which has no row yet, is still
// the one line above the table, from the jobs. Cases:
//  (a) a moved website waiting for Cutover whose move is not among the 20
//      jobs is marked, and its link opens the move;
//  (b) gates: open and accepted say "Next: mark it ready for Cutover.";
//      a website marked ready for Cutover has no mark (as before, the rule
//      of PR #109: Get started counts it as moved);
//  (c) a website made with New website (no move) and one marked ready have
//      no mark: v1 has no later "done" state, marking it ready is v1's Cutover;
//  (d) a running move with no row yet is one line above the table, and its
//      row is marked once it is copied, without a reload;
//  (e) the jobs read fails (503, 500, a lost connection): the row marks
//      still show, only the running move's line is missing;
//  (f) a customer, and an admin viewing as one, see no move marks.
// Also: a row still comparing or finishing reads its own move again every
// 5 s (GET /api/v1/websites/jobs/{id}), not the whole list, and the list
// once that move has ended; a list answer that was on its way when a
// Suspend answered does not put the row back (root review fixes).
//
// Stand-in answers only, in the pattern of docs/proofs/ux-moves-list/
// proof.mjs: every /api/ request is answered in the browser with synthetic
// JSON shaped like the Go handlers. No panel server, no broker, no dev VM.
// Nothing here is a secret: the CSRF value is 43 letters "c"; names are
// example.com/example.net.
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
const SHOP = hex("a"), BAKERY = hex("b"), BLOG = hex("c"), STORE = hex("d"), NEWS = hex("9");
// The moves. Ids are 32 hex characters (wizard.ValidID).
const ids = { old: hex("3"), open: hex("4"), accepted: hex("5"), ready: hex("6"), step5: hex("2"), comparing: hex("7"), finishing: hex("8"), cafe: hex("1") };
// websites.go WebsiteMove: { job_id, state, gate }.
const moveOf = (job_id, state, gate) => ({ move: { job_id, state, gate } });
const sites = {
  bakery: website(BAKERY, "bakery", "bakery.example.com", { kind: "php", wordpress_version: "", admin_url: "", php_version: "8.2" }),
  // (a) moved 40 days ago, not yet checked: its move is older than the 20 jobs.
  shopOld: website(SHOP, "shopuser", "shop.example.com", { created_at: at(-24 * 40), ...moveOf(ids.old, "copied", "closed") }),
  shopOpen: website(SHOP, "shopuser", "shop.example.com", { created_at: at(-24 * 20), ...moveOf(ids.open, "copied", "open") }),
  storeAccepted: website(STORE, "storeuser", "store.example.com", { created_at: at(-24 * 25), ...moveOf(ids.accepted, "copied", "accepted") }),
  blogReady: website(BLOG, "bloguser", "blog.example.com", { created_at: at(-24 * 30), ...moveOf(ids.ready, "ready", "ready") }),
  // Made with New website: no move field.
  news: website(NEWS, "newsuser", "news.example.com", { created_at: at(-24 * 2) }),
  shopComparing: website(SHOP, "shopuser", "shop.example.com", { created_at: at(-1), ...moveOf(ids.comparing, "comparing", "closed") }),
  storeFinishing: website(STORE, "storeuser", "store.example.com", { created_at: at(-0.5), ...moveOf(ids.finishing, "finishing", "open") }),
};
// The restricted answer: the server leaves the move out for a customer's
// session and for an admin viewing as one (websites.go listWebsites,
// mayNameOthers). "leaky" sends it anyway, to see the panel's own guard.
const strip = ({ move, ...site }) => site;

const moveSteps = [
  ["source", "Read the website on the old server"], ["php", "Install the site's PHP version"], ["account", "Create the hosting account"],
  ["web", "Put the site live with PHP"], ["files", "Copy the website's files"], ["database", "Copy the databases"],
  ["cron", "Copy the scheduled jobs"], ["ssl", "Copy the website's certificate"], ["verify", "Compare the copy with the old site"],
  ["key", "Remove the migration key from the old server"],
];
const createSteps = [["account", "Create the hosting account"], ["web", "Put the site live with PHP"], ["ssl", "Turn on https"], ["database", "Create the database"], ["wordpress", "Install WordPress"]];
const stateOf = { d: "done", r: "running", p: "pending", f: "failed", s: "skipped" };
function steps(defs, states, start) {
  return defs.map(([name, title], i) => {
    const state = stateOf[states[i]];
    const began = state === "pending" || state === "skipped" ? "" : second(at(start + i * 0.02));
    const ended = state === "done" || state === "failed" ? second(at(start + i * 0.02 + 0.01)) : "";
    return { name, title, state, message: state === "done" ? "Done." : "", started_at: began, finished_at: ended };
  });
}
const verifyDone = (finishedAt) => ({ running: false, ran: true, cutover_allowed: false, verdict: "differences", pages_compared: 12, pages_pass: 10, pages_warn: 2, pages_fail: 0,
  probes_pass: 0, probes_fail: 0, lines: [], finished_at: finishedAt, problems: ["2 pages differ from the old website."], why: "", next: "" });
function move({ id, domain = "", user, host = "old.example.net", state, states, startH, account = "", gate = "closed", verify, keyRemoved }) {
  const created = second(at(startH));
  const job = {
    id, kind: "migration", domain, username: user, php_version: domain ? "8.2" : "", state,
    steps: steps(moveSteps, states, startH), error: null,
    result: account ? { url: `http://${domain}/`, admin_url: `http://${domain}/wp-admin/`, wordpress_version: "", account_id: account, database: `${user}_wp` } : null,
    actor: "admin", created_at: created, updated_at: second(at(startH + 0.2)),
    migration: {
      source: hex("8"), source_host: host, source_user: user, via: "whm", tier: domain ? "standard" : undefined,
      www: Boolean(domain), php_source: domain ? "ea-php82" : undefined, wordpress: Boolean(domain),
      databases: account ? [`${user}_wp`] : [], database_users: account ? [`${user}_wp`] : [], tables: [], notes: [], converted: null, probes: [],
      verify, gate, address: "203.0.113.10",
      dns: account ? [{ name: domain, type: "A", value: "203.0.113.10" }] : undefined,
      key_removed: Boolean(keyRemoved),
      activity: [{ at: created, actor: "admin", what: `Started moving the account ${user} from ${host}.` }],
    },
  };
  return JSON.parse(JSON.stringify(job));
}
function create({ id, domain, user, kind = "wordpress", startH }) {
  return { id, kind, domain, username: user, php_version: "8.3", state: "succeeded", steps: steps(createSteps, "ddddd", startH), error: null,
    result: { url: `https://${domain}/`, admin_url: kind === "wordpress" ? `https://${domain}/wp-admin/` : "", wordpress_version: kind === "wordpress" ? "6.9" : "", account_id: hex("f") },
    actor: "admin", created_at: second(at(startH)), updated_at: second(at(startH + 0.1)) };
}
// The server's 20 newest jobs: 20 websites created since the move.
const creates = (n, fromH) => Array.from({ length: n }, (_, i) => create({ id: (i + 16).toString(16).padStart(2, "0").repeat(16), domain: `site${i + 1}.example.com`, user: `site${i + 1}user`, kind: i % 3 === 0 ? "php" : "wordpress", startH: fromH - i * 2 }));
// The old move's own record, read by its page (GET /api/v1/websites/jobs/{id}).
const oldMove = () => move({ id: ids.old, domain: "shop.example.com", user: "shopuser", state: "succeeded", states: "dddddddddd", startH: -24 * 40, account: SHOP, verify: verifyDone(second(at(-24 * 40 + 0.3))), keyRemoved: true });
const step5 = (state = "running") => state === "running"
  ? move({ id: ids.step5, domain: "shop.example.com", user: "shopuser", state: "running", states: "ddddrppppp", startH: -0.2 })
  : move({ id: ids.step5, domain: "shop.example.com", user: "shopuser", state: "succeeded", states: "dddddddddd", startH: -0.2, account: SHOP, verify: verifyDone(second(at(0))), keyRemoved: true });

// Another move, still copying, of a website that has no row here.
// The two moves the under-way rows carry, read on their own: comparing
// (its comparison runs) and finishing (its key step runs); then ended.
const comparingJob = (busy) => move({ id: ids.comparing, domain: "shop.example.com", user: "shopuser", state: "succeeded", states: "dddddddddd", startH: -1, account: SHOP, gate: busy ? "closed" : "open", verify: { ...verifyDone(second(at(-0.9))), running: busy }, keyRemoved: true });
const finishingJob = (busy) => move({ id: ids.finishing, domain: "store.example.com", user: "storeuser", state: "succeeded", states: busy ? "dddddddddr" : "dddddddddd", startH: -0.5, account: STORE, gate: "open", verify: verifyDone(second(at(-0.4))), keyRemoved: !busy });
const cafe = () => move({ id: ids.cafe, domain: "cafe.example.com", user: "cafeuser", state: "running", states: "ddddrppppp", startH: -0.1 });
const arrivingCafe = "Moving cafe.example.com here from old.example.net: step 5 of 10. It is listed below once it is copied.";

const markClosed = "Being moved here. Next: check the differences with the old website.";
const markOpen = "Being moved here. Next: mark it ready for Cutover.";
const markComparing = "Being moved here. Comparing the copy with the old website.";
const markFinishing = "Being moved here. Copied; its last step is running.";
const arrivingStep5 = "Moving shop.example.com here from old.example.net: step 5 of 10. It is listed below once it is copied.";

const cases = [
  { key: "a-older-than-20", why: "(a) the move is not among the 20 jobs", jobs: () => creates(20, -1), older: () => [oldMove()], sites: () => [sites.shopOld, sites.bakery, sites.news],
    arriving: [], marks: { "shop.example.com": [ids.old, "copied", markClosed] }, notInJobs: ids.old, open: "shop.example.com" },
  { key: "b-gates", why: "(b)/(c) gates open, accepted and ready; a website made with New website", jobs: () => creates(20, -1), sites: () => [sites.shopOpen, sites.storeAccepted, sites.blogReady, sites.news, sites.bakery],
    arriving: [], marks: { "shop.example.com": [ids.open, "copied", markOpen], "store.example.com": [ids.accepted, "copied", markOpen] }, unmarked: ["blog.example.com", "news.example.com", "bakery.example.com"] },
  { key: "d-arriving", why: "(d) a running move with no row yet", jobs: () => [step5()], sites: () => [sites.bakery],
    arriving: [[ids.step5, arrivingStep5]], marks: {}, copiedLater: true },
  { key: "d-no-double", why: "(d) the websites were read after the move was copied, the jobs before: one mark, no line", jobs: () => [step5()], sites: () => [website(SHOP, "shopuser", "shop.example.com", { created_at: at(-0.1), ...moveOf(ids.step5, "copied", "closed") }), sites.bakery],
    arriving: [], marks: { "shop.example.com": [ids.step5, "copied", markClosed] } },
  { key: "e-503", why: "(e) the jobs read fails with 503", fail: Infinity, failStatus: 503, jobs: () => [cafe()], sites: () => [sites.shopOld, sites.blogReady, sites.bakery],
    arriving: [], marks: { "shop.example.com": [ids.old, "copied", markClosed] }, fails: "Moves cannot start on this server until website creation is set up. Every website is still listed.", afterRetry: [[ids.cafe, arrivingCafe]] },
  { key: "e-500", why: "(e) the jobs read fails with 500", fail: Infinity, failStatus: 500, jobs: () => [], sites: () => [sites.shopOpen, sites.bakery],
    arriving: [], marks: { "shop.example.com": [ids.open, "copied", markOpen] }, fails: "Press Try again; the page also tries again by itself. Every website is still listed; only a move that is still copying is not shown.", afterRetry: [] },
  { key: "e-lost", why: "(e) the jobs read loses the connection", abortAfter: 0, jobs: () => [cafe()], sites: () => [sites.shopOld, sites.bakery],
    arriving: [], marks: { "shop.example.com": [ids.old, "copied", markClosed] }, fails: "If the panel restarted, a move that was running has stopped. Press Try again to see where it is; the page also tries again by itself. Every website is still listed.", afterRetry: [[ids.cafe, arrivingCafe]] },
  { key: "under-way", why: "rows still comparing or finishing", jobs: () => creates(20, -2), older: () => [comparingJob(true), finishingJob(true)], sites: () => [sites.shopComparing, sites.storeFinishing, sites.bakery],
    arriving: [], marks: { "shop.example.com": [ids.comparing, "comparing", markComparing], "store.example.com": [ids.finishing, "finishing", markFinishing] }, underWay: true },
];

const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "alice", routes: customerRoutes });
const restricted = (who) => who.role === "customer" || Boolean(who.view_as);
const logins = [{ username: "alice", name: "Alice Example", email: "alice@example.com", websites: [BAKERY], disabled: false, setup: "done", setup_expires_at: null, created_at: at(-24 * 30) }];
const hostContact = { name: "Example Hosting", email: "support@example.com", phone: "+1 555 0100", url: "https://help.example.com/", revision: 2 };
const budget = { month, cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 1200000, remaining_usd_micros: 8800000, approval_required: true, over_cap: false, reconciliation_required: false };
const updates = { installed: { version: "v0.9.1", release: true }, latest: { state: "found", tag: "v0.9.1", published_at: second(at(-48)), notes_url: "https://github.com/CodeWithJuber/sifruno/releases/tag/v0.9.1", installable: true, checked_at: second(at(-1)) }, update_available: false, release_installable: false, can_update: true, run: null };
const alertsAnswer = { enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: second(at(-0.05)), last_delivery: null, revision: 2 };

// ---- The stand-in server ---------------------------------------------------------
// restrictedSites: what a customer's session is answered ("mirror": the
// server's answer, no move; "leaky": the move left in).
function world(who, c, restrictedSites = "mirror") {
  return { who, c, jobs: c.jobs(), older: c.older ? c.older() : [], sites: c.sites(), restrictedSites, fail: c.fail ?? 0, failStatus: c.failStatus ?? 503, abortAfter: c.abortAfter ?? -1, abort: true,
    okReads: 0, aborted: 0, jobReads: 0, siteReads: 0, oneReads: 0, holdSites: 0, held: 0, requests: [], refused: [], unanswered: [] };
}
async function serve(context, w) {
  await context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    w.requests.push(`${method} ${path}`);
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, detail, error = "") => json(status, { type: "about:blank", title: status === 503 ? "Service Unavailable" : status === 500 ? "Internal Server Error" : "Error", status, detail, error }, "application/problem+json");
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (path === "/api/v1/session/view-as" && method === "POST" && !restricted(w.who)) { w.who = viewAsSession; return json(200, viewAsSession); }
    if (restricted(w.who) && !customerMay(name ? table[name] : undefined)) { w.refused.push(`${method} ${path}`); return problem(403, "Your login cannot use this part of the panel.", "customer_not_allowed"); }
    if (method === "GET") {
      if (path === "/api/v1/websites/jobs") {
        w.jobReads++;
        if (w.fail > 0) { w.fail--; return w.failStatus === 503 ? problem(503, "Website creation is not set up on this server") : problem(500, "The panel hit an unexpected error.", ""); }
        if (w.abortAfter >= 0 && w.okReads >= w.abortAfter && w.abort) { w.aborted++; return route.abort("connectionreset"); }
        w.okReads++;
        return json(200, { jobs: w.jobs });
      }
      const one = /^\/api\/v1\/websites\/jobs\/([0-9a-f]{32})$/.exec(path);
      if (one) { w.oneReads++; const job = [...w.jobs, ...w.older].find((j) => j.id === one[1]); return job ? json(200, { job }) : problem(404, "That job was not found.", "job_not_found"); }
      if (path === "/api/v1/websites/sites") {
        w.siteReads++;
        // A held read is answered with the websites as they were when it
        // arrived, holdSites ms later.
        if (w.holdSites > 0 && !restricted(w.who)) { const ms = w.holdSites, body = { sites: JSON.parse(JSON.stringify(w.sites)) }; w.holdSites = 0; w.held++; await new Promise((r) => setTimeout(r, ms)); return json(200, body); }
        if (!restricted(w.who)) return json(200, { sites: w.sites });
        const own = w.sites.filter((s) => s.account_id === BAKERY);
        return json(200, { sites: w.restrictedSites === "leaky" ? own : own.map(strip) });
      }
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
    const state = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})\/state$/.exec(path);
    if (method === "POST" && state && !restricted(w.who)) {
      const body = request.postDataJSON() ?? {};
      const i = w.sites.findIndex((s) => s.account_id === state[1]);
      if (i < 0 || body.expected_revision !== w.sites[i].revision) return problem(409, "The website changed since this page read it.", "revision_conflict");
      w.sites[i] = { ...w.sites[i], state: body.state, revision: w.sites[i].revision + 1 };
      w.posts = [...(w.posts ?? []), `${state[1]} ${body.state}`];
      return json(200, { ...w.sites[i], php_versions: ["8.2", "8.3"] });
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

async function open(role, width, c, restrictedSites) {
  const phone = width < 768;
  const who = role === "admin" ? adminSession : customerSession;
  const w = world(who, c, restrictedSites);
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
const moveHref = (id) => `/websites/move/${id}`;
const row = (page, domain) => page.locator(`${tid("website-row")}[data-domain="${domain}"]`);
const tidy = (w, errors, label) => {
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  check(w.refused.length === 0 && w.unanswered.length === 0, `${label}: every request answered, none refused${w.refused.length || w.unanswered.length ? ` (${[...w.refused, ...w.unanswered].join(", ")})` : ""}`);
};

async function checkArriving(page, label, want) {
  const arriving = page.locator(tid("website-move-arriving"));
  const na = await arriving.count();
  check(na === want.length, `${label}: ${want.length ? "one line above the table for the running move" : "no line above the table"}`);
  for (let i = 0; i < Math.min(na, want.length); i++) {
    const [id, words] = want[i];
    const said = await text(arriving.nth(i).locator(tid("website-move-arriving-text")));
    const href = await arriving.nth(i).locator(tid("website-move-arriving-link")).getAttribute("href");
    say(`  arriving: "${said}" -> ${href}`);
    check(said === words && href === moveHref(id), `${label}: it says "${words}" and links to ${moveHref(id)}`);
    if (await page.locator(tid("website-row")).count()) check(await top(arriving.nth(i)) < await top(page.locator(tid("website-row"))), `${label}: the running move's line is above the table`);
  }
}
async function checkMarks(page, label, marks, unmarked = []) {
  const want = Object.entries(marks);
  const all = page.locator(tid("website-move"));
  check(await all.count() === want.length, `${label}: ${want.length ? `${want.length} row${want.length === 1 ? "" : "s"} marked as being moved here` : "no row marked as being moved here"} (${await all.count()} seen)`);
  for (const [domain, [id, state, words]] of want) {
    const mark = row(page, domain).locator(tid("website-move"));
    const said = await text(mark.locator(tid("website-move-text")));
    const href = await mark.locator(tid("website-move-link")).getAttribute("href").catch(() => "");
    say(`  ${domain}: [${await mark.getAttribute("data-state").catch(() => "")}] "${said}" -> ${href}`);
    check(await mark.getAttribute("data-state").catch(() => "") === state && said === words, `${label}: ${domain}'s row says "${words}"`);
    check(href === moveHref(id), `${label}: ${domain}'s row links to its move (${moveHref(id)})`);
  }
  for (const domain of unmarked) {
    const n = await row(page, domain).locator(tid("website-move")).count();
    say(`  ${domain}: ${n ? "marked" : "no mark"}`);
    check(await row(page, domain).count() === 1 && n === 0, `${label}: ${domain} is listed with no mark`);
  }
}

for (const width of [1440, 390]) for (const c of cases) {
  const label = `Websites admin ${width} ${c.key}`;
  say(`== ${label}: ${c.why}`);
  const { context, page, w, errors } = await open("admin", width, c);
  await go(page, "/websites");
  await page.locator(tid("website-row")).first().waitFor({ timeout: 15000 });
  await page.waitForTimeout(600);
  const rows = page.locator(tid("website-row"));
  const domains = [];
  for (let i = 0; i < await rows.count(); i++) domains.push(await rows.nth(i).getAttribute("data-domain"));
  const listed = c.sites().map((s) => s.domain).sort();
  say(`  rows: ${domains.join(", ")}`);
  check(JSON.stringify([...domains].sort()) === JSON.stringify(listed), `${label}: the table lists the server's websites and no made-up row (${listed.join(", ")})`);
  if (c.notInJobs) {
    check(w.jobReads >= 1 && w.jobs.length === 20 && !w.jobs.some((j) => j.id === c.notInJobs), `${label}: the jobs answer holds 20 jobs, none of them this move (${c.notInJobs.slice(0, 4)}...)`);
  }
  if (c.fails) {
    const alert = page.locator(tid("website-moves-problem"));
    await alert.waitFor({ timeout: 8000 }).catch(() => {});
    const said = await text(alert);
    say(`  read problem: "${said}"`);
    check(said.includes("Moves still being copied could not be read.") && said.includes(c.fails), `${label}: it says the moves could not be read, and "${c.fails}"`);
    await checkArriving(page, `${label} (jobs unread)`, []);
    await checkMarks(page, `${label} (jobs unread)`, c.marks, c.unmarked);
    const o = await overflow(page);
    check(noOverflow(o), `${label}: no horizontal overflow while the jobs cannot be read (${o.doc}/${o.body} <= ${o.view})`);
    await shot(page, `websites-${width}-${c.key}-jobs-unread`);
    if (width === 390) await shot(page, `websites-${width}-${c.key}-jobs-unread-full`, true);
    w.fail = 0; w.abort = false;
    const reads = w.jobReads;
    await alert.getByRole("button", { name: /Try again/ }).click();
    await alert.waitFor({ state: "detached", timeout: 8000 }).catch(() => {});
    await page.waitForTimeout(500);
    check(w.jobReads > reads && await alert.count() === 0, `${label}: Try again reads the moves again and the problem goes`);
    await checkArriving(page, `${label} (after Try again)`, c.afterRetry);
    await checkMarks(page, `${label} (after Try again)`, c.marks, c.unmarked);
  } else {
    await checkArriving(page, label, c.arriving);
    await checkMarks(page, label, c.marks, c.unmarked);
  }
  const all = await text(page.locator("main"));
  check(!/\bjobs?\b|\bmigrations?\b/i.test(all), `${label}: no "job" or "migration" on the page`);
  const o = await overflow(page);
  check(noOverflow(o), `${label}: no horizontal overflow (${o.doc}/${o.body} <= ${o.view})`);
  await shot(page, `websites-${width}-${c.key}`);
  await shot(page, `websites-${width}-${c.key}-full`, true);
  if (c.copiedLater) {
    // The running move is copied while the list is open: its line goes and
    // its row shows, marked from the move it carries.
    const siteReads = w.siteReads;
    w.jobs = [step5("succeeded")];
    w.sites = [website(SHOP, "shopuser", "shop.example.com", { created_at: at(0), ...moveOf(ids.step5, "copied", "closed") }), sites.bakery];
    await row(page, "shop.example.com").locator(tid("website-move")).waitFor({ timeout: 12000 }).catch(() => {});
    await page.waitForTimeout(300);
    say(`  after the move is copied: websites read ${w.siteReads - siteReads} more time(s)`);
    await checkArriving(page, `${label} (copied)`, []);
    await checkMarks(page, `${label} (copied)`, { "shop.example.com": [ids.step5, "copied", markClosed] });
    check(w.siteReads > siteReads, `${label}: the copied website's row shows without a reload`);
    await shot(page, `websites-${width}-${c.key}-after-copied`);
  }
  if (c.underWay) {
    // Comparing and finishing change soon: each of those moves is read again
    // on its own every 5 s while it does (a cheap read), not the whole list
    // (a disk-use reading per website on the server), and the list once a
    // move has ended; then nothing more.
    const before = w.siteReads, oneBefore = w.oneReads;
    await page.waitForTimeout(11000);
    say(`  while comparing/finishing: websites read ${w.siteReads - before} more time(s), the two moves ${w.oneReads - oneBefore} time(s) in 11 s`);
    check(w.oneReads - oneBefore >= 4, `${label}: each busy row's own move is read again by itself every 5 s`);
    check(w.siteReads === before, `${label}: the whole websites list is not read again while its rows' moves are still busy`);
    w.older = [comparingJob(false), finishingJob(false)];
    w.sites = [{ ...sites.shopComparing, ...moveOf(ids.comparing, "copied", "open") }, { ...sites.storeFinishing, ...moveOf(ids.finishing, "copied", "open") }, sites.bakery];
    await page.waitForTimeout(5700);
    await checkMarks(page, `${label} (compared and finished)`, { "shop.example.com": [ids.comparing, "copied", markOpen], "store.example.com": [ids.finishing, "copied", markOpen] });
    say(`  once both moves ended: websites read ${w.siteReads - before} time(s)`);
    check(w.siteReads - before === 1, `${label}: once the moves have ended, the websites are read once for the new marks`);
    const settled = w.siteReads, oneSettled = w.oneReads;
    await page.waitForTimeout(6000);
    say(`  once copied: websites read ${w.siteReads - settled} more time(s), moves ${w.oneReads - oneSettled} time(s) in 6 s`);
    check(w.siteReads === settled && w.oneReads === oneSettled, `${label}: once no row compares or finishes, nothing is read again by itself`);
    await shot(page, `websites-${width}-${c.key}-after`);
  }
  if (c.open && width === 1440) {
    const link = row(page, c.open).locator(tid("website-move-link"));
    const href = await link.getAttribute("href");
    await link.click();
    await page.locator(tid("move-job")).waitFor({ timeout: 15000 }).catch(() => {});
    await page.waitForTimeout(500);
    check(where(page) === href && await page.locator(tid("move-job")).count() === 1, `${label}: the row's link opens the move's own page (${where(page)}), read from its own record`);
    await shot(page, `websites-${width}-${c.key}-move-page`);
  }
  tidy(w, errors, label);
  await context.close();
}

// ---- A list answer overtaken by a Suspend ------------------------------------------
// The comparing row's move ends, so the list is read again; that read is
// held 4 s, and bakery.example.com is suspended while it is on its way. The
// held answer (bakery still active) must not put the row back.
{
  const raceCase = { key: "suspend-race", jobs: () => creates(20, -2), older: () => [comparingJob(true)], sites: () => [sites.shopComparing, sites.bakery] };
  const width = 1440, label = `Websites admin ${width} (a list answer overtaken by a Suspend)`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("admin", width, raceCase);
  await go(page, "/websites");
  await row(page, "shop.example.com").locator(tid("website-move")).waitFor({ timeout: 15000 }).catch(() => {});
  const before = w.siteReads;
  w.holdSites = 4000;
  w.older = [comparingJob(false)];
  w.sites = [{ ...sites.shopComparing, ...moveOf(ids.comparing, "copied", "open") }, sites.bakery];
  for (let i = 0; i < 80 && w.held === 0; i++) await page.waitForTimeout(100);
  check(w.held === 1, `${label}: the list is read again once the move has ended, and that read is held`);
  await row(page, "bakery.example.com").getByTestId("website-actions").click();
  await page.getByRole("menu").getByTestId("row-suspend").click();
  await page.getByTestId("confirm-suspend").click();
  await row(page, "bakery.example.com").locator(`${tid("website-status")}[data-state="suspended"]`).waitFor({ timeout: 5000 }).catch(() => {});
  check(await row(page, "bakery.example.com").locator(`${tid("website-status")}[data-state="suspended"]`).count() === 1, `${label}: Suspend answers and the row says Suspended`);
  await shot(page, `websites-${width}-suspend-race-suspended`);
  await page.waitForTimeout(6000);
  const reads = w.siteReads - before;
  say(`  after the held answer landed: websites read ${reads} time(s); posts ${JSON.stringify(w.posts ?? [])}; bakery suspended: ${await row(page, "bakery.example.com").locator(`${tid("website-status")}[data-state="suspended"]`).count()}`);
  check(await row(page, "bakery.example.com").locator(`${tid("website-status")}[data-state="suspended"]`).count() === 1, `${label}: the older list answer does not put the row back to Active`);
  await checkMarks(page, `${label} (after)`, { "shop.example.com": [ids.comparing, "copied", markOpen] });
  await shot(page, `websites-${width}-suspend-race-after`);
  tidy(w, errors, label);
  await context.close();
}

// ---- (f) A customer's Websites list: no move, no read of the moves ---------------
const custCase = { key: "f", jobs: () => [cafe()], older: () => [oldMove()], sites: () => [{ ...sites.bakery, ...moveOf(ids.old, "copied", "closed") }, sites.shopOld] };
for (const width of [1440, 390]) for (const answer of ["mirror", "leaky"]) {
  const label = `Websites customer ${width} (${answer === "mirror" ? "the server's answer, no move" : "a move left in the answer"})`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("customer", width, custCase, answer);
  await go(page, "/websites");
  await page.locator(tid("website-row")).first().waitFor({ timeout: 15000 });
  await page.waitForTimeout(800);
  check(await page.locator(tid("website-row")).count() === 1, `${label}: alice's one website is listed`);
  check(!w.requests.some((r) => r.startsWith("GET /api/v1/websites/jobs")), `${label}: the list does not ask for the server's moves`);
  check(await page.locator(tid("website-move")).count() === 0 && await page.locator(tid("website-move-arriving")).count() === 0 && await page.locator(tid("website-moves-problem")).count() === 0, `${label}: no move mark, no move line and no problem about moves`);
  const o = await overflow(page);
  check(noOverflow(o), `${label}: no horizontal overflow (${o.doc}/${o.body} <= ${o.view})`);
  await shot(page, `websites-customer-${width}-${answer}`);
  tidy(w, errors, label);
  await context.close();
}

// ---- (f) Viewing as a customer from a row the admin saw marked ----------------------
for (const width of [1440, 390]) for (const answer of ["mirror", "leaky"]) {
  const label = `Websites view as customer ${width} (${answer === "mirror" ? "the server's answer, no move" : "a move left in the answer"})`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("admin", width, custCase, answer);
  await go(page, "/websites");
  await row(page, "bakery.example.com").locator(tid("website-move")).waitFor({ timeout: 15000 }).catch(() => {});
  check(await row(page, "bakery.example.com").locator(tid("website-move")).count() === 1 && await page.locator(tid("website-move-arriving")).count() === 1, `${label}: as the admin, bakery.example.com's row is marked and the running move's line shows`);
  await shot(page, `websites-view-as-${width}-${answer}-before`);
  await row(page, "bakery.example.com").getByTestId("website-actions").click();
  await page.getByRole("menu").getByTestId("row-view-as").click();
  await page.getByTestId("end-view-as").waitFor({ timeout: 15000 }).catch(() => {});
  const switched = w.requests.length;
  await page.waitForTimeout(6000);
  const later = w.requests.slice(switched).filter((r) => r.startsWith("GET /api/v1/websites/jobs"));
  say(`  after the switch: ${where(page)}; rows ${await page.locator(tid("website-row")).count()}, marks ${await page.locator(tid("website-move")).count()}, arriving ${await page.locator(tid("website-move-arriving")).count()}, moves problem ${await page.locator(tid("website-moves-problem")).count()}; reads of the moves since: ${later.length}`);
  check(where(page) === "/websites" && await page.getByTestId("end-view-as").isVisible(), `${label}: the panel views as alice, on Websites`);
  check(await page.locator(tid("website-move")).count() === 0 && await page.locator(tid("website-move-arriving")).count() === 0 && await page.locator(tid("website-moves-problem")).count() === 0, `${label}: no move mark, no move line and no problem about moves in the customer's view`);
  check(later.length === 0, `${label}: the customer's view does not read the server's moves`);
  const o = await overflow(page);
  check(noOverflow(o), `${label}: no horizontal overflow (${o.doc}/${o.body} <= ${o.view})`);
  await shot(page, `websites-view-as-${width}-${answer}`);
  tidy(w, errors, label);
  await context.close();
}

await browser.close();
const failed = results.filter((r) => !r.ok);
say(`\n${results.length - failed.length} PASS, ${failed.length} FAIL`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "results.json"), `${JSON.stringify({ origin, ran_at: now.toISOString(), timezoneId, pass: results.length - failed.length, fail: failed.length, results, shots }, null, 2)}\n`);
process.exit(failed.length ? 1 : 0);
