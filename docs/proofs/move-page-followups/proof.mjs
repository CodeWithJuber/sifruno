// move-page-followups u01 proof: a move's page for a website deleted since
// and for a partly deleted one, a copied move still running its own last
// steps (comparison, then removing its key), a copied move that is fine,
// and the list of several moves with a failed move the server is still
// undoing beside a normal running one.
//
// Root's copy after the review against the Go server: case 4b, a failed
// move whose key removal still runs (its Steps read in progress, not
// "Stopped"), and the partly deleted notice's "may still be". The unit's
// own first run is proof-u01-first.mjs with transcript-u01-first.txt.
//
// Stand-in answers only, in the pattern of docs/proofs/ux-moves-list/
// proof.mjs: every /api/ request is answered in the browser with synthetic
// JSON shaped like the Go handlers (internal/wizard job.go Job/Step/Failure/
// Result with removed_at and delete_revision, migrate.go Migration/
// VerifySummary; internal/api websites.go Website/WebsiteDetail). No panel
// server, no broker, no dev VM. Nothing here is a secret: the CSRF value is
// 43 letters "c"; names are example.com/example.net.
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

// The server's route table, to name each request the page sends.
const table = JSON.parse(readFileSync(join(tree, "web/src/lib/customer-routes.json"), "utf8"));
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
const website = (account_id, username, domain, change = {}) => ({
  account_id, username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.2", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: at(-24 * 2), revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(0.42 * gib), disk_limit_bytes: gib, traffic_month: month, traffic_bytes: Math.round(3.4 * gib), traffic_complete: true },
  aliases: [], redirect_count: 0, ...change,
});
// websites.go WebsiteDetail: the website, the PHP versions, its redirects.
const detail = (site) => ({ ...site, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [] });

const moveSteps = [
  ["source", "Read the website on the old server"], ["php", "Install the site's PHP version"], ["account", "Create the hosting account"],
  ["web", "Put the site live with PHP"], ["files", "Copy the website's files"], ["database", "Copy the databases"],
  ["cron", "Copy the scheduled jobs"], ["ssl", "Copy the website's certificate"], ["verify", "Compare the copy with the old site"],
  ["key", "Remove the migration key from the old server"],
];
// states: one letter per step: d done, r running, p pending, f failed, s skipped.
const stateOf = { d: "done", r: "running", p: "pending", f: "failed", s: "skipped" };
function steps(states, start) {
  return moveSteps.map(([name, title], i) => {
    const state = stateOf[states[i]];
    const began = state === "pending" || state === "skipped" ? "" : second(at(start + i * 0.02));
    const ended = state === "done" || state === "failed" ? second(at(start + i * 0.02 + 0.01)) : "";
    return { name, title, state, message: state === "done" ? "Done." : "", started_at: began, finished_at: ended };
  });
}
// migrate.go VerifySummary: a comparison with differences, and one that passed.
const differs = (finishedAt) => ({ running: false, ran: true, cutover_allowed: false, verdict: "2 pages differ from the old website.", pages_compared: 12, pages_pass: 10, pages_warn: 0, pages_fail: 2,
  probes_pass: 0, probes_fail: 0, lines: [], finished_at: finishedAt, problems: ["2 pages differ from the old website."], why: "", next: "" });
const passes = (finishedAt) => ({ running: false, ran: true, cutover_allowed: true, verdict: "The copy matches the old website.", pages_compared: 12, pages_pass: 12, pages_warn: 0, pages_fail: 0,
  probes_pass: 0, probes_fail: 0, lines: [], finished_at: finishedAt, problems: [], why: "", next: "" });

// A move (kind "migration"), shaped like job.go Job with migrate.go Migration.
function move({ id, domain, user, host = "old.example.net", state, states, startH, error = null, account = "", gate = "closed", verify, keyRemoved, extra = {} }) {
  const created = second(at(startH));
  const job = {
    id, kind: "migration", domain, username: user, php_version: "8.2", state,
    steps: steps(states, startH), error,
    result: account ? { url: `http://${domain}/`, admin_url: `http://${domain}/wp-admin/`, wordpress_version: "", account_id: account, database: `${user}_wp` } : null,
    actor: "admin", created_at: created, updated_at: second(at(-0.01)),
    migration: {
      source: hex("8"), source_host: host, source_user: user, via: "whm", tier: "standard",
      www: true, php_source: "ea-php82", wordpress: true,
      databases: account ? [`${user}_wp`] : [], database_users: account ? [`${user}_wp`] : [], tables: [], notes: [], converted: null, probes: [],
      verify, gate, address: "203.0.113.10",
      dns: account ? [{ name: domain, type: "A", value: "203.0.113.10" }] : undefined,
      key_removed: Boolean(keyRemoved),
      activity: [{ at: created, actor: "admin", what: `Started moving the account ${user} from ${host}.` }],
    },
    ...extra,
  };
  return JSON.parse(JSON.stringify(job)); // drops the undefined (omitempty) fields
}

const SHOP = hex("a"), OLDSHOP = hex("9"), PARTLY = hex("b"), BUSY = hex("c"), STORE = hex("d"), BLOG = hex("e");
const ids = { removed: hex("1"), open: hex("2"), differs: hex("3"), partly: hex("4"), deleteAsked: hex("5"), compare: hex("6"), key: hex("7"), between: hex("0"), undoing: hex("8"), running: "0123456789abcdef".repeat(2) };
const sites = {
  partly: { ...website(PARTLY, "partlyuser", "partly.example.com"), state: "partly_deleted", https: { on: false, not_after: "" }, revision: 9 },
  busy: website(BUSY, "cafeuser", "cafe.example.com", { revision: 4 }),
};
const J = {
  // job.go RemovedAt: the website this move made was deleted from its page since.
  removed: () => move({ id: ids.removed, domain: "oldshop.example.com", user: "oldshop", state: "succeeded", states: "dddddddddd", startH: -50, account: OLDSHOP, verify: differs(second(at(-49.7))), keyRemoved: true,
    extra: { removed_at: second(at(-40)), delete_revision: 5 } }),
  // A copied move, fine: the comparison passed and Cutover is allowed.
  open: () => move({ id: ids.open, domain: "shop.example.com", user: "shopuser", state: "succeeded", states: "dddddddddd", startH: -3, account: SHOP, verify: passes(second(at(-2.7))), keyRemoved: true, gate: "open" }),
  // A copied move, fine: 2 pages differ; Compare again and Accept.
  differs: () => move({ id: ids.differs, domain: "blog.example.com", user: "bloguser", state: "succeeded", states: "dddddddddd", startH: -4, account: BLOG, verify: differs(second(at(-3.7))), keyRemoved: true }),
  // job.go DeleteRevision with the account gone: websites.go partlyDeletedWebsite.
  partly: () => move({ id: ids.partly, domain: "partly.example.com", user: "partlyuser", state: "succeeded", states: "dddddddddd", startH: -20, account: PARTLY, verify: passes(second(at(-19.7))), keyRemoved: true, gate: "open",
    extra: { delete_revision: 9 } }),
  // A delete was asked and refused before anything was removed (remove.go
  // markDeleting runs first): delete_revision is set, the website is whole.
  deleteAsked: () => move({ id: ids.deleteAsked, domain: "cafe.example.com", user: "cafeuser", state: "succeeded", states: "dddddddddd", startH: -8, account: BUSY, verify: passes(second(at(-7.7))), keyRemoved: true, gate: "open",
    extra: { delete_revision: 4 } }),
  // migrate.go executeMigration: "succeeded" is saved, then verifyStep, then removeKey.
  compare: () => move({ id: ids.compare, domain: "store.example.com", user: "storeuser", state: "succeeded", states: "ddddddddrp", startH: -0.5, account: STORE }),
  key: () => move({ id: ids.key, domain: "store.example.com", user: "storeuser", state: "succeeded", states: "dddddddddr", startH: -0.5, account: STORE, verify: passes(second(at(-0.05))), gate: "open" }),
  // Between the two: the comparison ended, the key step has not begun.
  between: () => move({ id: ids.between, domain: "store.example.com", user: "storeuser", state: "succeeded", states: "dddddddddp", startH: -0.5, account: STORE, verify: passes(second(at(-0.05))), gate: "open" }),
  ended: (id) => move({ id, domain: "store.example.com", user: "storeuser", state: "succeeded", states: "dddddddddd", startH: -0.5, account: STORE, verify: passes(second(at(-0.05))), gate: "open", keyRemoved: true }),
  // runner.go fail(): the failed step, the later steps skipped and the error
  // are saved while the state is still "running"; "failed" comes after undo().
  // Once undone: "failed", then removeKey ends the key step (migrate.go
  // removeKey; lib/move-queue.ts holdsSlot frees the slot only then).
  undoing: (state = "running", states = "ddddfsssss") => move({ id: ids.undoing, domain: "cafe.example.com", user: "cafeuser", state, states, startH: -0.3,
    error: { step: "files", what: "The website's files could not be copied.", why: "The old server stopped sending files part way through.", next: "Check that the old server is running and has free disk space, then start the move again.", technical: "rsync: exit status 12" } }),
  running: () => move({ id: ids.running, domain: "shop.example.com", user: "shopuser", state: "running", states: "ddddrppppp", startH: -0.2 }),
};

const csrf = "c".repeat(43);
const adminSession = { authenticated: true, csrf_token: csrf, expires_at: at(12), username: "admin", role: "admin" };
const updates = { installed: { version: "v0.9.1", release: true }, latest: { state: "found", tag: "v0.9.1", published_at: second(at(-48)), notes_url: "https://github.com/CodeWithJuber/sifruno/releases/tag/v0.9.1", installable: true, checked_at: second(at(-1)) }, update_available: false, release_installable: false, can_update: true, run: null };

// ---- The stand-in server ---------------------------------------------------------
// w.jobs: the job each read answers; w.after: the job once w.ended is set
// (the run ended between two of the page's reads).
function world(c) { return { c, jobs: c.jobs(), after: c.after ? c.after() : undefined, ended: false, sites: c.sites ? c.sites() : {}, requests: [], writes: [], unanswered: [], jobReads: {}, siteReads: 0 }; }
async function serve(context, w) {
  await context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    w.requests.push(`${method} ${path}`);
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, detail, error = "") => json(status, { type: "about:blank", title: "Error", status, detail, error }, "application/problem+json");
    if (method !== "GET") { w.writes.push(`${method} ${path}`); w.unanswered.push(`${method} ${path}`); return problem(405, "The stand-in takes no changes.", "not_allowed"); }
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session") return json(200, adminSession);
    if (path === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    const one = /^\/api\/v1\/websites\/jobs\/([0-9a-f]{32})$/.exec(path);
    if (one) {
      w.jobReads[one[1]] = (w.jobReads[one[1]] ?? 0) + 1;
      const from = w.ended && w.after ? w.after : w.jobs;
      const job = from.find((j) => j.id === one[1]);
      return job ? json(200, { job }) : problem(404, "That job was not found.", "job_not_found");
    }
    if (path === "/api/v1/websites/jobs") return json(200, { jobs: w.ended && w.after ? w.after : w.jobs });
    const site = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})$/.exec(path);
    if (site) { w.siteReads++; const s = w.sites[site[1]]; return s ? json(200, detail(s)) : problem(404, "This website was not found.", "website_not_found"); }
    if (path === "/api/v1/websites/sites") return json(200, { sites: Object.values(w.sites) });
    if (path === "/api/v1/websites/migrations/stale-keys") return json(200, { keys: [] });
    if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
    if (path === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
    if (path === "/api/v1/updates") return json(200, updates);
    if (path === "/api/v1/server") return json(200, { sampled_at: now.toISOString(), os: "linux", arch: "amd64",
      collector: { name: "synthetic", version: "1", interval_seconds: 5, history_limit: 120, status: "available", reasons: [] },
      cpu: { available: true, reason: "", usage_percent: 12, logical_cores: 4, physical_cores: 2, model: "Synthetic CPU" },
      memory: { available: true, reason: "", total_bytes: 8 * gib, used_bytes: 3 * gib, available_bytes: 5 * gib, used_percent: 37.5 },
      storage: { available: true, reason: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40, disks: [{ available: true, reason: "", id: "disk-1", label: "/home", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40 }] },
      uptime: { available: true, reason: "", seconds: 864000 },
      network: { available: true, reason: "", bytes_received: 1e9, bytes_sent: 2e9, rx_bytes_per_second: 1000, tx_bytes_per_second: 2000 }, history: [] });
    if (path === "/api/v1/services") return json(200, { sampled_at: now.toISOString(), available: true, reason: "", manager: "systemd", truncated: false,
      items: [["lshttpd.service", "running"], ["mariadb.service", "running"], ["sifruno-hostbroker.service", "running"]].map(([n, st]) => ({ id: n, name: n, display_name: n, status: st, start_type: "automatic" })) });
    if (path === "/api/v1/alerts") return json(200, { enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: second(at(-0.05)), last_delivery: null, revision: 2 });
    if (path === "/api/v1/host-contact") return json(200, { name: "Example Hosting", email: "support@example.com", phone: "+1 555 0100", url: "https://help.example.com/", revision: 2 });
    w.unanswered.push(`${method} ${path}`);
    return problem(404, "The stand-in has no answer for this request.", "not_found");
  });
}

// ---- Running ---------------------------------------------------------------------
const browser = await chromium.launch();
const tid = (n) => `[data-testid="${n}"]`;
const transcript = [];
const results = [];
const shots = [];
const say = (line) => { console.log(line); transcript.push(line); };
const check = (ok, what) => { results.push({ ok: Boolean(ok), what }); say(`${ok ? "PASS" : "FAIL"} ${what}`); };
const text = async (loc) => ((await loc.count()) ? (await loc.first().innerText()).replace(/\s+/g, " ").trim() : "");
const content = async (loc) => ((await loc.count()) ? (await loc.first().textContent()).replace(/\s+/g, " ").trim() : "");
const count = (page, n) => page.locator(tid(n)).count();
const visible = async (page, n) => (await page.locator(tid(n)).count()) > 0 && await page.locator(tid(n)).first().isVisible();
const overflow = (page) => page.evaluate(() => ({ doc: document.documentElement.scrollWidth, body: document.body.scrollWidth, view: window.innerWidth }));
const shot = async (page, name) => { const file = `shots/${name}.png`; await page.screenshot({ path: join(outDir, file), fullPage: true }); shots.push(file); return file; };

async function open(width, c, init) {
  const phone = width < 768;
  const w = world(c);
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone, timezoneId, locale: "en-US" });
  if (init) await context.addInitScript(init.script, init.arg);
  await serve(context, w);
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(`pageerror: ${String(e).slice(0, 300)}`));
  page.on("console", (m) => { if (m.type() === "error" && !/Failed to load resource/.test(m.text())) errors.push(`console: ${m.text().slice(0, 300)}`); });
  return { context, page, w, errors };
}
async function go(page, path, ready) {
  await page.goto(`${origin}${path}`, { waitUntil: "domcontentloaded" });
  await page.locator(ready).first().waitFor({ timeout: 15000 }).catch(() => {});
  await page.waitForTimeout(700);
}
async function common(label, page, w, errors, { reads = true } = {}) {
  const o = await overflow(page);
  check(o.doc <= o.view && o.body <= o.view, `${label}: no sideways scroll (page ${o.doc}px, body ${o.body}px, window ${o.view}px)`);
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  check(w.unanswered.length === 0, `${label}: every request answered, none refused${w.unanswered.length ? ` (${w.unanswered.join(", ")})` : ""}`);
  check(w.writes.length === 0, `${label}: the page changed nothing on the server (no POST, PUT or DELETE)`);
  if (reads) say(`  requests: ${[...new Set(w.requests.map((r) => `${r} [${routeOf(...r.split(" ")) ?? "shell"}]`))].join(", ")}`);
}

// Words the page must show (lib/move-page.ts), written out here as a user reads them.
const finishingNote = "The move is still finishing its last steps. Compare again, Accept the differences and Mark ready for Cutover come once every step has ended; this page shows them by itself.";
const words = {
  removedStatus: "The website was deleted from this server after the move, so its last steps no longer apply.",
  removedWhat: "The website was deleted from this server.",
  removedWhy: "Compare again, Accept the differences and Mark ready for Cutover act on the website here, so the server refuses them for this move. The website on the old server is not changed by the delete.",
  removedNext: "Next step: If you still want the website here, start a new move.",
  partlyStatus: "The website was partly deleted from this server after the move, so its last steps no longer apply.",
  partlyWhat: "The website was partly deleted from this server.",
  partlyWhy: "Its hosting account is gone, so it no longer serves visitors, and some of its databases or database users may still be on this server. Compare again, Accept the differences and Mark ready for Cutover would act on a website that is not here.",
  partlyNext: "Next step: Delete it again on the website's page to remove the rest. Then, if you still want the website here, start a new move.",
  compareStatus: "Copied. Comparing the copy with the old website; then the move removes its key from the old server.",
  keyStatus: "Copied. Its last step removes the move's key from the old server.",
};
const actions = ["move-ready", "move-verify-again", "move-accept-open", "move-dns"];
async function noActions(page, label) {
  const shown = [];
  for (const a of actions) if (await count(page, a)) shown.push(a);
  check(shown.length === 0, `${label}: no Mark ready, Compare again, Accept the differences or DNS records${shown.length ? ` (shown: ${shown.join(", ")})` : ""}`);
}
const cutoverPoint = async (page) => page.locator(`${tid("move-route")} li`).nth(3).getAttribute("data-state");
const comparePoint = async (page) => page.locator(`${tid("move-route")} li`).nth(2).getAttribute("data-state");

for (const width of [1440, 390]) {
  // ---- 1. A move whose website was deleted since ----------------------------------
  {
    const label = `removed ${width}`;
    say(`\n== ${label}: a copied move whose website was deleted since (removed_at) ==`);
    const { context, page, w, errors } = await open(width, { jobs: () => [J.removed()] });
    await go(page, `/websites/move/${ids.removed}`, tid("move-job"));
    const gone = page.locator(tid("move-gone"));
    check(await gone.getAttribute("data-gone") === "removed" && await gone.isVisible(), `${label}: the page says the website is gone (deleted since)`);
    const title = await text(page.locator("#move-job-heading"));
    check(title === "oldshop.example.com was deleted after the move", `${label}: its heading is "${title}"`);
    const light = await text(page.locator(tid("move-gate")));
    check(light === "Website deleted", `${label}: its light says "${light}"`);
    const status = await text(page.locator(tid("move-status")));
    check(status === words.removedStatus, `${label}: its status line says "${status}"`);
    const note = await text(gone);
    say(`  notice: "${note}"`);
    check(note.includes(words.removedWhat) && note.includes(words.removedWhy) && note.includes(words.removedNext), `${label}: the notice says what happened, why the last steps are gone, and what to do next`);
    const when = await page.locator(`${tid("move-gone-when")} time`).getAttribute("datetime");
    check(when === J.removed().removed_at, `${label}: it says when the website was deleted (${await text(page.locator(tid("move-gone-when")))})`);
    const tech = await content(gone.locator("details"));
    check(tech.includes(`Job: ${ids.removed}`) && tech.includes("answer 409"), `${label}: the job id and the server's 409 are under Technical details`);
    check(!(await gone.locator("details").first().evaluate((d) => d.open)), `${label}: Technical details start folded`);
    await noActions(page, label);
    check(await count(page, "move-comparison") === 0 && await count(page, "move-finishing") === 0, `${label}: no comparison block and no finishing note`);
    check(await cutoverPoint(page) === "none", `${label}: the route's Cutover point says it does not apply`);
    check(await comparePoint(page) === "none", `${label}: the route's Compare point, whose pages differed, is not "waiting for you" either`);
    const start = page.locator(`${tid("move-gone")} ${tid("move-start-new")}`);
    check(await start.getAttribute("href") === "/websites/move" && await text(start) === "Start a new move", `${label}: one way on: "Start a new move" to /websites/move`);
    check(await page.getByRole("link", { name: "Open the website's page" }).count() === 0, `${label}: no link to the website's page, which is gone`);
    check(w.siteReads === 0, `${label}: the website is not read (removed_at says it all)`);
    await shot(page, `removed-${width}`);
    await common(label, page, w, errors);
    await context.close();
  }

  // ---- 2. Copied moves that are fine: the actions are still offered ----------------
  for (const [key, job, expect] of [
    ["copied-open", J.open, { status: "Next: mark it ready for Cutover.", has: ["move-ready", "move-verify-again"], not: ["move-accept-open"], light: "Cutover allowed" }],
    ["copied-differences", J.differs, { status: "Next: check the differences with the old website.", has: ["move-verify-again", "move-accept-open"], not: ["move-ready"], light: "Cutover locked" }],
  ]) {
    const label = `${key} ${width}`;
    say(`\n== ${label}: a copied move that is fine, every step ended ==`);
    const { context, page, w, errors } = await open(width, { jobs: () => [job()] });
    await go(page, `/websites/move/${job().id}`, tid("move-comparison"));
    const status = await text(page.locator(tid("move-status")));
    check(status === expect.status, `${label}: its status line says "${status}"`);
    const light = await text(page.locator(tid("move-gate")));
    check(light === expect.light, `${label}: its light says "${light}"`);
    for (const a of expect.has) check(await visible(page, a), `${label}: ${a} is offered`);
    for (const a of expect.not) check(await count(page, a) === 0, `${label}: ${a} is not offered here (the gate decides)`);
    check(await count(page, "move-gone") === 0 && await count(page, "move-finishing") === 0, `${label}: no gone notice and no finishing note`);
    check(await page.getByRole("link", { name: "Open the website's page" }).count() === 1, `${label}: "Open the website's page" is offered`);
    check(w.siteReads === 0, `${label}: the website is not read (no delete was asked)`);
    await shot(page, `${key}-${width}`);
    await common(label, page, w, errors);
    await context.close();
  }

  // ---- 3. A partly deleted website's move ------------------------------------------
  {
    const label = `partly ${width}`;
    say(`\n== ${label}: a copied move whose website was partly deleted (account gone, delete_revision 9) ==`);
    const { context, page, w, errors } = await open(width, { jobs: () => [J.partly()], sites: () => ({ [PARTLY]: sites.partly }) });
    await go(page, `/websites/move/${ids.partly}`, tid("move-gone"));
    const gone = page.locator(tid("move-gone"));
    check(await gone.getAttribute("data-gone") === "partly", `${label}: the page says the website was partly deleted`);
    const title = await text(page.locator("#move-job-heading"));
    check(title === "partly.example.com was partly deleted after the move", `${label}: its heading is "${title}"`);
    const light = await text(page.locator(tid("move-gate")));
    check(light === "Partly deleted", `${label}: its light says "${light}"`);
    const status = await text(page.locator(tid("move-status")));
    check(status === words.partlyStatus, `${label}: its status line says "${status}"`);
    const note = await text(gone);
    say(`  notice: "${note}"`);
    check(note.includes(words.partlyWhat) && note.includes(words.partlyWhy) && note.includes(words.partlyNext), `${label}: the notice says what happened, why the last steps are gone, and what to do next`);
    const tech = await content(gone.locator("details"));
    check(tech.includes(`Job: ${ids.partly}`) && tech.includes(`Hosting account ${PARTLY}: partly_deleted, delete asked at revision 9`), `${label}: the job and account ids are under Technical details`);
    const site = page.locator(tid("move-gone-site"));
    check(await site.getAttribute("href") === `/websites/sites/${PARTLY}` && await text(site) === "Open the website's page", `${label}: "Open the website's page" leads to where it can be deleted again`);
    check(await page.locator(`${tid("move-gone")} ${tid("move-start-new")}`).getAttribute("href") === "/websites/move", `${label}: "Start a new move" is offered after it`);
    await noActions(page, label);
    check(await count(page, "move-comparison") === 0, `${label}: no comparison block`);
    check(await cutoverPoint(page) === "none", `${label}: the route's Cutover point says it does not apply`);
    check(w.siteReads === 1, `${label}: the website was read once (GET /api/v1/websites/sites/{account_id}), as the job has a delete_revision`);
    await shot(page, `partly-${width}`);
    await common(label, page, w, errors);
    await context.close();
  }

  // ---- 3b. A delete was asked but refused: the website is whole --------------------
  {
    const label = `delete-asked ${width}`;
    say(`\n== ${label}: a delete was asked (delete_revision 4) and refused; the website is active ==`);
    const { context, page, w, errors } = await open(width, { jobs: () => [J.deleteAsked()], sites: () => ({ [BUSY]: sites.busy }) });
    await go(page, `/websites/move/${ids.deleteAsked}`, tid("move-comparison"));
    check(await count(page, "move-gone") === 0, `${label}: no gone notice: the website's read says it is active`);
    check(await visible(page, "move-ready") && await visible(page, "move-verify-again"), `${label}: Mark ready and Compare again are offered`);
    check(w.siteReads === 1, `${label}: the website was read once`);
    await shot(page, `delete-asked-${width}`);
    await common(label, page, w, errors, { reads: false });
    await context.close();
  }

  // ---- 4. Gap 4: a copied move still running its own last steps --------------------
  for (const [key, job, expect] of [
    ["finishing-compare", J.compare, { step: "compare", light: "Comparing", status: words.compareStatus, verdict: "Comparing the copy with the old website…", running: "Compare the copy with the old site" }],
    ["finishing-key", J.key, { step: "key", light: "Finishing", status: words.keyStatus, verdict: "The copy matches the old website.", running: "Remove the migration key from the old server" }],
    ["finishing-between", J.between, { step: "key", light: "Finishing", status: words.keyStatus, verdict: "The copy matches the old website.", running: "" }],
  ]) {
    const label = `${key} ${width}`;
    const id = job().id;
    say(`\n== ${label}: state "succeeded", ${job().steps.filter((s) => s.state !== "done").map((s) => `${s.name} ${s.state}`).join(", ")} ==`);
    const { context, page, w, errors } = await open(width, { jobs: () => [job()], after: () => [J.ended(id)] });
    await go(page, `/websites/move/${id}`, tid("move-finishing"));
    const fin = page.locator(tid("move-finishing"));
    check(await fin.count() === 1 && await fin.getAttribute("data-step") === expect.step && await text(fin) === finishingNote, `${label}: the page says "${await text(fin)}"`);
    const light = await text(page.locator(tid("move-gate")));
    check(light.startsWith(expect.light), `${label}: its light says "${light}"`);
    const status = await text(page.locator(tid("move-status")));
    check(status === expect.status, `${label}: its status line says "${status}"`);
    const verdict = await text(page.locator(`${tid("move-verify-running")}, ${tid("move-verdict")}`));
    check(verdict.startsWith(expect.verdict), `${label}: the comparison says "${verdict}"`);
    await noActions(page, label);
    check(await cutoverPoint(page) === "next", `${label}: the route's Cutover point is "not yet"`);
    const runningSteps = await page.locator(`${tid("job-steps")} li[data-state="running"]`).allInnerTexts();
    const stopped = await page.locator(`${tid("job-steps")} li[data-state="stopped"]`).count();
    check(stopped === 0 && (expect.running ? runningSteps.some((t) => t.includes(expect.running)) : runningSteps.length === 0), `${label}: Steps show ${expect.running ? `"${expect.running}" as running` : "no running step"}, none as stopped`);
    await shot(page, `${key}-${width}`);
    // The run ends: the page reads again by itself and offers the actions.
    const before = w.jobReads[id] ?? 0;
    w.ended = true;
    const shown = await page.locator(tid("move-ready")).waitFor({ timeout: 8000 }).then(() => true, () => false);
    check(shown && await count(page, "move-finishing") === 0, `${label}: once every step has ended, the page reads again by itself (${(w.jobReads[id] ?? 0) - before} more read${(w.jobReads[id] ?? 0) - before === 1 ? "" : "s"}) and offers Mark ready, with no finishing note`);
    const after = await text(page.locator(tid("move-status")));
    check(after === "Next: mark it ready for Cutover.", `${label}: then its status line says "${after}"`);
    await shot(page, `${key}-ended-${width}`);
    await common(label, page, w, errors, { reads: false });
    await context.close();
  }

  // ---- 4b. Root's case after the review: a failed move removing its key ------------
  // migrate.go executeMigration: fail() saves "failed" after undo(), then
  // removeKey runs (up to 3 minutes). The key step is live, not cut short:
  // Steps show it in progress, never "Stopped", and the page keeps reading.
  {
    const label = `failed-key ${width}`;
    say(`\n== ${label}: state "failed", files failed, key step running ==`);
    const { context, page, w, errors } = await open(width, { jobs: () => [J.undoing("failed", "ddddfssssr")], after: () => [J.undoing("failed", "ddddfssssd")] });
    await go(page, `/websites/move/${ids.undoing}`, tid("job-steps"));
    const all = page.locator(`${tid("job-steps")}`);
    const showAll = page.getByRole("button", { name: /Show all/ });
    if (await showAll.count()) await showAll.first().click();
    const keyLine = page.locator(`${tid("job-steps")} li`, { hasText: "Remove the migration key from the old server" });
    const keyState = await keyLine.getAttribute("data-state");
    check(keyState === "running", `${label}: the key step reads in progress (data-state ${keyState}), not stopped`);
    check(await page.locator(`${tid("job-steps")} li[data-state="stopped"]`).count() === 0, `${label}: no step reads "Stopped"`);
    check(await all.count() > 0, `${label}: Steps are shown`);
    await shot(page, `failed-key-${width}`);
    const before = w.jobReads[ids.undoing] ?? 0;
    w.ended = true;
    const done = await keyLine.and(page.locator('li[data-state="done"]')).waitFor({ timeout: 8000 }).then(() => true, () => false);
    check(done, `${label}: the page reads again by itself (${(w.jobReads[ids.undoing] ?? 0) - before} more reads) and the key step then reads done`);
    await shot(page, `failed-key-ended-${width}`);
    await common(label, page, w, errors, { reads: false });
    await context.close();
  }

  // ---- 5. The list of several moves -------------------------------------------------
  const queue = (items) => ({ host: "old.example.net", address: "https://old.example.net:2087", ssh_port: "22", started: at(-1), stopping: false, items });
  const seed = { script: ([key, value]) => { if (!sessionStorage.getItem("proof-seeded")) { localStorage.setItem(key, value); sessionStorage.setItem("proof-seeded", "1"); } } };
  for (const [key, c, items, expect] of [
    ["queue-undoing", { jobs: () => [J.undoing()], after: () => [J.undoing("failed", "ddddfssssd")] },
      [{ user: "cafeuser", domain: "cafe.example.com", state: "waiting", job: ids.undoing }, { user: "shopuser", domain: "shop.example.com", state: "waiting" }],
      { user: "cafeuser", state: "failed", label: "Failed", detail: "The old server stopped sending files part way through. The server is removing what the move made here.", status: "1 of 2 done." }],
    ["queue-running", { jobs: () => [J.running()] },
      [{ user: "shopuser", domain: "shop.example.com", state: "waiting", job: ids.running }, { user: "cafeuser", domain: "cafe.example.com", state: "waiting" }],
      { user: "shopuser", state: "copying", label: "Copying", detail: "Step 5 of 10: Copy the website's files", status: "0 of 2 done." }],
  ]) {
    const label = `${key} ${width}`;
    say(`\n== ${label}: the list of several moves, ${expect.user}'s move ${key === "queue-undoing" ? "failed and the server still undoes it (state running, a step failed)" : "copying"} ==`);
    const { context, page, w, errors } = await open(width, c, { script: seed.script, arg: ["sifruno.move-queue.v1", JSON.stringify(queue(items))] });
    await go(page, "/websites/move?from=cpanel", tid("move-queue-lines"));
    await page.locator(`${tid("move-queue-lines")} li[data-user="${expect.user}"][data-state="${expect.state}"]`).waitFor({ timeout: 8000 }).catch(() => {});
    const line = page.locator(`${tid("move-queue-lines")} li[data-user="${expect.user}"]`);
    const state = await line.getAttribute("data-state");
    const all = await text(line);
    say(`  line ${expect.user}: [${state}] "${all}"`);
    check(state === expect.state && all.endsWith(expect.label), `${label}: ${expect.user}'s line reads "${expect.label}" (state ${state})`);
    check(all.includes(expect.detail), `${label}: it says "${expect.detail}"`);
    const copying = await page.locator(`${tid("move-queue-lines")} li[data-state="copying"]`).count();
    check(copying === (expect.state === "copying" ? 1 : 0), `${label}: ${copying} line${copying === 1 ? "" : "s"} read as copying`);
    const status = await text(page.locator(tid("move-queue-status")));
    check(status.startsWith(expect.status), `${label}: the list says "${status.slice(0, 60)}…"`);
    const other = await text(page.locator(`${tid("move-queue-lines")} li:not([data-user="${expect.user}"])`));
    check(other.endsWith("Waiting"), `${label}: the other website waits ("${other}")`);
    // The server still holds its one job slot (lib/move-queue.ts holdsSlot): the next move is not started.
    check(await count(page, "move-queue-login") === 0, `${label}: the next website does not start while the server still works on this move (no WHM login asked)`);
    await shot(page, `${key}-${width}`);
    if (key === "queue-undoing") {
      // The undo ends ("failed") and the move's key is removed: the line stays Failed, and the list goes on (the login for the next website).
      w.ended = true;
      const asked = await page.locator(tid("move-queue-login")).waitFor({ timeout: 8000 }).then(() => true, () => false);
      const now2 = await text(line);
      check(asked && now2.startsWith("cafe.example.com") && now2.endsWith("Failed") && !now2.includes("The server is removing"), `${label}: once the server has undone it and removed its key, the line still reads Failed ("${now2}") and the list asks for the WHM login for the next website`);
      await shot(page, `${key}-undone-${width}`);
    }
    await common(label, page, w, errors);
    await context.close();
  }
}

await browser.close();
const failed = results.filter((r) => !r.ok);
say(`\n${results.length - failed.length} PASS, ${failed.length} FAIL`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "results.json"), `${JSON.stringify({ origin, ran_at: now.toISOString(), timezoneId, pass: results.length - failed.length, fail: failed.length, results, shots }, null, 2)}\n`);
process.exit(failed.length ? 1 : 0);
