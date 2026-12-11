// Browser proof for unit u03-move-several (batch ux-customer-jobs): moving
// several hosting accounts from one cPanel server as one list.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, by a small simulation of the panel's server that follows what
// the Go handlers do (base 12def30):
// - POST /api/v1/websites/migrations/whm: confirm_certificate first when no
//   tls_fingerprint is sent (migrations.go:506), else a new source and the
//   accounts (migrations.go:534);
// - POST .../sources/{id}/host-key pins the key (migrations.go:332);
// - POST /api/v1/websites/migrations starts a job (202), and is refused with
//   409 while another website job runs (wizard runner.go:237, maxRunning 1)
//   or when the connection has ended (migrate.go:369);
// - each job ends its connection when it finishes (migrate.go:500, removeKey);
// - GET /api/v1/websites/jobs/{id} and GET /api/v1/websites/jobs.
// Fix round (review findings), the stand-in now also does what the server
// does at the end of a move: it saves "succeeded" first and then runs the
// comparison and the key step (migrate.go:485-500); a failure saves
// "failed" with the key step skipped, then runs it (runner.go:847,
// migrate.go:1223); the one slot is held until the key step has ended
// (migrate.go:421 defers release after executeMigration). A start in that
// window is answered 409 "Another website is being created right now."
// (runner.go:238). created_at is written to the second (job.go:170).
// Scenarios G-M cover the findings; ONLY=A,G limits the run.
// No panel server, no root broker and no dev VM are involved. Nothing here is
// a secret: the WHM token is 32 letters "A", ids are hex with a letter,
// names are example.com, the address is TEST-NET.
//
//   node move-several-proof.mjs <origin> <out-dir>
import { createRequire } from "node:module";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir] = process.argv.slice(2);
if (!origin || !outDir) { console.error("usage: node move-several-proof.mjs <origin> <out-dir>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

// ---- Synthetic data ----------------------------------------------------------------

const now = Date.now();
const at = (minutes) => new Date(now + minutes * 60_000).toISOString();
const csrf = "c".repeat(43);
const token = "A".repeat(32);
const adminSession = { authenticated: true, csrf_token: csrf, expires_at: at(600), username: "admin", role: "admin" };
const customerSession = { authenticated: true, csrf_token: csrf, expires_at: at(600), username: "bakery", role: "customer", routes: ["GET /api/v1/session", "GET /api/v1/websites/sites"] };
const host = "old-cpanel.example.com";
const certFp = Array(32).fill("AB").join(":");
const hostKey = "SHA256:" + "Q".repeat(43);

const php = (v, installed, nearest = v) => ({ php: v, php_exact: true, php_installed: installed, php_nearest: nearest });
// 200 accounts: 195 ordinary ones and 5 whose domain holds "shop".
const accounts = [];
for (let n = 1; n <= 195; n++) accounts.push({ user: `acct${String(n).padStart(3, "0")}`, domain: `site${String(n).padStart(3, "0")}.example.com`, disk_used_mib: 100 + n, disk_limit_mib: 0, suspended: false, php_source: "ea-php82", ...php("8.2", true) });
const shop = [
  { user: "shopa", domain: "shop-alpha.example.com", disk_used_mib: 900, disk_limit_mib: 0, suspended: false, php_source: "ea-php82", ...php("8.2", true) },
  { user: "shopb", domain: "shop-bravo.example.com", disk_used_mib: 300, disk_limit_mib: 0, suspended: false, php_source: "ea-php74", ...php("7.4", false, "8.2") },
  { user: "shopc", domain: "shop-charlie.example.com", disk_used_mib: 50, disk_limit_mib: 0, suspended: true, problem: "The account is suspended on the old server. Unsuspend it there first.", php_source: "ea-php82", ...php("8.2", true) },
  { user: "shopd", domain: "shop-delta.example.com", disk_used_mib: 4000, disk_limit_mib: 0, suspended: false, php_source: "ea-php82", ...php("8.2", true) },
  { user: "shope_with_a_long_account_name1", domain: "a-very-long-shop-domain-name-that-goes-on-and-on-without-a-break.example.com", disk_used_mib: 70, disk_limit_mib: 0, suspended: false, php_source: "ea-php82", ...php("8.2", true) },
];
accounts.splice(40, 0, shop[0], shop[1]);
accounts.splice(120, 0, shop[2], shop[3], shop[4]);
const filterText = "shop";
const matching = accounts.filter((a) => a.user.includes(filterText) || a.domain.includes(filterText));
const cannot = matching.filter((a) => a.problem);
const choose = matching.filter((a) => !a.problem && !a.php_installed);
const ready = matching.filter((a) => !a.problem && a.php_installed);
const moving = accounts.filter((a) => matching.includes(a) && !a.problem); // the list's order: the old server's
const failsAt = "shopd";

const titles = [["source", "Read the website on the old server"], ["php", "Install the site's PHP version"], ["account", "Create the hosting account"], ["web", "Put the site live with PHP"],
  ["files", "Copy the website's files"], ["database", "Copy the databases"], ["cron", "Copy the scheduled jobs"], ["ssl", "Copy the website's certificate"], ["verify", "Compare the copy with the old site"], ["key", "Remove the migration key from the old server"]];
const notesFor = {
  shopa: ["A scheduled-job line was not copied: MAILTO=\"ops@example.com\"."],
  shope_with_a_long_account_name1: ["The site's other domains (another-very-long-shop-alias-name-that-goes-on-and-on.example.net) were not added; this version moves the main domain. Add them on the website's Domains tab."],
};

// ---- The stand-in server ------------------------------------------------------------

let seq = 0;
const hexId = (prefix) => (prefix + (++seq).toString(16)).padEnd(32, "0");
function world(who) {
  return { who, sources: {}, jobs: {}, order: [], sent: [], violations: [], maxRunning: 0, connects: 0, unanswered: [], refusals: [], startHook: undefined, jobHook: undefined, jobReads: [] };
}
// The server's time stamp: RFC3339 to the second (job.go:170).
const seconds = (ms) => new Date(Math.floor(ms / 1000) * 1000).toISOString().replace(/\.\d{3}Z$/, "Z");
function jobView(w, j) {
  const states = j.st;
  return {
    id: j.id, kind: "migration", domain: j.domain, username: j.user, php_version: "8.2", state: j.state,
    steps: titles.map(([name, title], i) => ({ name, title, state: states[i], message: states[i] === "failed" ? "The copy of the files stopped: the old server closed the connection." : "", technical: "", started_at: at(-5), finished_at: "" })),
    error: j.state === "failed" ? { step: "files", what: "The website was not moved.", why: "The copy of the files stopped: the old server closed the connection.", next: "Check the old server, then move the website again.", technical: "step files: rsync exit 12" } : null,
    result: j.state === "succeeded" ? { url: `http://${j.domain}/`, admin_url: "", wordpress_version: "", account_id: j.account, database: "" } : null,
    actor: "admin", created_at: j.created, updated_at: seconds(Date.now()),
    migration: { source: j.source, source_host: host, source_user: j.user, tier: "native", php_source: "ea-php82", wordpress: false, databases: [], database_users: [], tables: [],
      notes: j.state === "running" ? [] : notesFor[j.user] ?? [], verify: null, gate: "closed", accepted: null, address: "203.0.113.10", dns: [], key_removed: j.phase === "done", activity: [], certificate: null },
  };
}
// The slot: a job holds it until its key step has ended (phase "done").
const running = (w) => Object.values(w.jobs).filter((j) => j.phase !== "done");
const VERIFY = 8, KEY = 9;
// One read of the job moves it on one step of the server's own order.
function tick(w, j) {
  if (j.phase === "done") return;
  if (j.phase === "copy") {
    j.polls++;
    if (j.user === failsAt && j.polls >= 2) {
      // runner.go:847 fail: the step failed, every later step skipped (the key step too), state failed.
      j.st = titles.map((_, i) => i < 4 ? "done" : i === 4 ? "failed" : "skipped"); j.state = "failed"; j.phase = "prekey";
    } else if (j.polls >= 4) {
      // migrate.go:485: succeeded is saved, then the comparison runs.
      j.st = titles.map((_, i) => i < VERIFY ? "done" : i === VERIFY ? "running" : "pending"); j.state = "succeeded"; j.phase = "verify";
    } else { const at = Math.min(j.polls * 2, 7); j.st = titles.map((_, i) => i < at ? "done" : i === at ? "running" : "pending"); }
    return;
  }
  if (j.phase === "verify") { j.st[VERIFY] = "done"; j.phase = "between"; return; } // compared; the key step has not begun
  if (j.phase === "between" || j.phase === "prekey") { j.st[KEY] = "running"; j.phase = "key"; return; }
  if (j.phase === "key") { j.st[KEY] = "done"; j.phase = "done"; w.sources[j.source].ended = true; } // removeKey ended the connection; the slot is free
}
async function serve(page, w, tag = "") {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    let body = {};
    try { body = request.postDataJSON() ?? {}; } catch { body = {}; }
    const json = (status, value) => route.fulfill({ status, contentType: "application/json", headers: { "cache-control": "no-store" }, body: JSON.stringify(value) });
    const problem = (status, detail) => json(status, { type: "about:blank", title: status === 409 ? "Conflict" : "Error", status, detail });
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (w.who.role === "customer" && !path.startsWith("/api/v1/session") && path !== "/api/v1/websites/sites") { w.sent.push({ method, path, customer: true }); return problem(403, "Your login cannot use this part of the panel."); }
    if (method !== "GET") {
      const shown = { ...body };
      if (shown.token) shown.token = `(${shown.token.length} letters)`;
      if (shown.password) shown.password = "(hidden)";
      w.sent.push({ method, path, body: shown, at: Date.now(), tag });
    }
    if (path === "/api/v1/websites/migrations/stale-keys") return json(200, { keys: [] });
    if (path === "/api/v1/websites/sites") return json(200, { sites: [] });
    if (path === "/api/v1/websites/migrations/whm" && method === "POST") {
      const cert = { fingerprint: certFp, trusted: false, subject: `CN=${host}`, issuer: `CN=${host}`, not_after: at(60 * 24 * 300) };
      if (!body.tls_fingerprint) return json(200, { confirm_certificate: true, accounts: [], certificate: cert });
      if (body.tls_fingerprint !== certFp) return problem(422, "WHM now presents another certificate.");
      w.connects++;
      const id = hexId("b");
      w.sources[id] = { pinned: "", used: false, ended: false };
      const source = { id, host, port: Number(body.ssh_port ?? 22), key_line: `ssh-ed25519 AAAAC3Nza${"B".repeat(60)} sifruno-migration-${id}`, install_command: "", host_keys: [{ type: "ssh-ed25519", fingerprint: hostKey }], pinned_fingerprint: "", via: "whm", expires_at: at(60 * 24) };
      return json(200, { confirm_certificate: false, source, accounts, certificate: cert });
    }
    let m = /^\/api\/v1\/websites\/migrations\/sources\/([0-9a-f]{32})\/host-key$/.exec(path);
    if (m && method === "POST") {
      const s = w.sources[m[1]];
      if (!s || s.ended) return problem(404, "That connection to the old server has ended.");
      s.pinned = body.fingerprint;
      return json(200, { source: { id: m[1], host, port: 22, key_line: `ssh-ed25519 AAAAC3Nza${"B".repeat(60)} sifruno-migration-${m[1]}`, install_command: "", host_keys: [{ type: "ssh-ed25519", fingerprint: hostKey }], pinned_fingerprint: body.fingerprint, via: "whm", expires_at: at(60 * 24) } });
    }
    // GET a source, as migrations.go:319 answers it (the single flow reads it back once the address names it).
    m = /^\/api\/v1\/websites\/migrations\/sources\/([0-9a-f]{32})$/.exec(path);
    if (m && method === "GET") {
      const s = w.sources[m[1]];
      w.sourceReads = (w.sourceReads ?? 0) + 1;
      if (!s || s.ended) return problem(404, "That connection to the old server has ended (it lasts 24 hours), so Sifruno no longer holds its key.");
      return json(200, { source: { id: m[1], host, port: 22, key_line: `ssh-ed25519 AAAAC3Nza${"B".repeat(60)} sifruno-migration-${m[1]}`, install_command: "", host_keys: [{ type: "ssh-ed25519", fingerprint: hostKey }], pinned_fingerprint: s.pinned, via: "whm", expires_at: at(60 * 24) } });
    }
    m = /^\/api\/v1\/websites\/migrations\/sources\/([0-9a-f]{32})\/cancel$/.exec(path);
    if (m && method === "POST") {
      // The server's cancel has no "in use" check (migrations.go:370, store_migrate.go:1267): a cancel of a source a start is in flight on is a fault of the page.
      if (w.inFlight?.has(m[1])) w.violations.push(`cancel of ${m[1].slice(0, 6)}… while a start was in flight on it`);
      if (w.sources[m[1]]?.used && !w.sources[m[1]]?.ended) w.violations.push(`cancel of ${m[1].slice(0, 6)}… while a move used it`);
      w.cancels = [...(w.cancels ?? []), { id: m[1], at: Date.now() }];
      if (w.sources[m[1]]) w.sources[m[1]].ended = true;
      return json(200, { removed_from_source: true, detail: "The old server no longer accepts the migration key." });
    }
    if (path === "/api/v1/websites/migrations" && method === "POST") {
      const s = w.sources[body.source];
      w.inFlight = w.inFlight ?? new Set();
      w.inFlight.add(body.source);
      try {
        // A scenario's own answer first (an outside job holds the slot, a dead connection, a slow answer).
        const hooked = w.startHook ? await w.startHook(body, s) : undefined;
        if (hooked) { w.refusals.push({ user: body.username, source: body.source, ...hooked }); return await problem(hooked.status, hooked.detail).catch(() => undefined); }
        const busy = running(w);
        if (busy.length) { w.violations.push(`start of ${body.username} while ${busy.map((j) => `${j.user} (${j.state}, ${j.phase})`).join(",")} held the slot`); w.refusals.push({ user: body.username, status: 409 }); return problem(409, "Another website is being created right now. Wait for it to finish, then try again."); }
        if (!s || s.ended || s.used) { w.violations.push(`start of ${body.username} on an ended or used connection`); return problem(409, "That connection to the old server has ended (it lasts 24 hours). Connect to the old server again."); }
        if (!s.pinned) return problem(409, "Confirm the old server's fingerprint first.");
        const a = accounts.find((x) => x.user === body.username);
        s.used = true;
        const j = { id: hexId("a"), user: body.username, domain: a?.domain ?? "", source: body.source, state: "running", phase: "copy", st: titles.map((_, i) => i === 0 ? "running" : "pending"), polls: 0, created: seconds(w.createdAt ? await w.createdAt() : Date.now()), account: hexId("c") };
        w.jobs[j.id] = j; w.order.push(j.user);
        w.maxRunning = Math.max(w.maxRunning, running(w).length);
        if (w.hangStart) { w.hung = j; await new Promise(() => undefined); }
        return await json(202, { job: jobView(w, j) });
      } finally { w.inFlight.delete(body.source); }
    }
    m = /^\/api\/v1\/websites\/jobs\/([0-9a-f]{32})$/.exec(path);
    if (m && method === "GET") {
      w.jobReads.push({ id: m[1], at: Date.now() });
      const hooked = w.jobHook ? w.jobHook(m[1]) : undefined;
      if (hooked) return problem(hooked.status, hooked.detail);
      const j = w.jobs[m[1]];
      if (!j) return problem(404, "That website job was not found. The panel keeps the newest 50 jobs.");
      tick(w, j);
      w.served = [...(w.served ?? []), `${j.user}:${j.state}:${j.phase}`];
      return json(200, { job: jobView(w, j) });
    }
    if (path === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: Object.values(w.jobs).slice(-20).reverse().map((j) => jobView(w, j)) });
    // The shell's own reads (platform, server, services, host contact) are not this unit's; only a move route left unanswered counts.
    if (path.includes("/migrations") || path.includes("/websites/jobs")) w.unanswered.push(`${method} ${path} (page at ${new URL(page.url()).pathname}${new URL(page.url()).search})`);
    return problem(404, "The stand-in has no answer for this request.");
  });
}

// ---- Checks -----------------------------------------------------------------------

const transcript = [];
let pass = 0, fail = 0;
const say = (line) => { console.log(line); transcript.push(line); };
const check = (name, ok, detail = "") => { if (ok) pass++; else fail++; say(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? `  [${detail}]` : ""}`); };
const tid = (name) => `[data-testid="${name}"]`;
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
// Nothing inside the box sticks out of it sideways.
const insideBox = (page, selector) => page.evaluate((sel) => {
  const box = document.querySelector(sel);
  if (!box) return { ok: false, why: "missing" };
  const r = box.getBoundingClientRect();
  // A visually hidden form input (Base UI's radio and checkbox keep one, clipped) draws nothing.
  const hidden = (el) => { const cs = getComputedStyle(el); return el.tagName === "INPUT" && (cs.clipPath !== "none" || (cs.clip && cs.clip !== "auto") || cs.opacity === "0"); };
  const out = [...box.querySelectorAll("*")].filter((el) => { const b = el.getBoundingClientRect(); return b.width > 0 && !hidden(el) && (b.left < r.left - 1 || b.right > r.right + 1); });
  return { ok: out.length === 0, why: out.slice(0, 3).map((el) => `${el.tagName.toLowerCase()}.${String(el.className).slice(0, 40)}`).join(" | ") };
}, selector);
// Finite animations only (a spinner runs forever), and at most 3 s.
const settle = async (page) => { await page.evaluate(() => Promise.race([Promise.all(document.getAnimations().filter((a) => a.effect?.getComputedTiming().iterations !== Infinity).map((a) => a.finished.catch(() => undefined))), new Promise((r) => setTimeout(r, 3000))])); await page.waitForTimeout(250); };
const shot = async (page, name, fullPage = true) => { if (fullPage) await page.evaluate(() => window.scrollTo(0, 0)); await settle(page); await page.screenshot({ path: join(outDir, `${name}.png`), fullPage }); };
const visible = (page, name, timeout = 30000) => page.locator(tid(name)).first().waitFor({ state: "visible", timeout });
const focusIs = (page, selector) => page.waitForFunction((sel) => document.activeElement?.matches(sel) || document.activeElement?.closest(sel) === document.activeElement, selector, { timeout: 5000 }).then(() => true, () => false);

async function pageOf(browser, width, who, w = world(who)) {
  const context = await browser.newContext({ viewport: { width, height: width < 600 ? 844 : 900 }, deviceScaleFactor: 2 });
  const page = await context.newPage();
  page.on("pageerror", (error) => say(`PAGE ERROR  ${String(error).slice(0, 300)}`));
  await serve(page, w);
  return { context, page, w };
}

// Connect with WHM, trust the certificate, confirm the key: the single flow's steps.
async function connect(page) {
  await page.goto(`${origin}/websites/move?from=cpanel`, { waitUntil: "domcontentloaded" });
  await visible(page, "move-whm-address");
  await page.getByTestId("move-whm-address").fill(`${host}:2087`);
  await page.getByTestId("move-whm-secret").fill(token);
  await page.getByTestId("move-whm-connect").click();
  await visible(page, "move-certificate-trust");
  await page.getByTestId("move-certificate-trust").click();
  await visible(page, "move-confirm-fp");
  await page.getByTestId("move-confirm-fp").click();
  await visible(page, "move-choose");
  await visible(page, "move-list-count");
}
async function selectShop(page) {
  await page.getByTestId("move-filter").fill(filterText);
  await page.waitForFunction((n) => document.querySelector('[data-testid="move-list-count"]')?.textContent?.startsWith(`${n} of`), matching.length);
  await page.getByTestId("move-select-shown").click();
  await page.waitForFunction((n) => document.querySelector('[data-testid="move-list-count"]')?.textContent?.endsWith(`${n} selected`), matching.length);
}
// Signs in for the next account when the list asks.
async function nextLogin(page) {
  await visible(page, "move-queue-login", 40000);
  await page.getByTestId("move-queue-secret").fill(token);
  await page.getByTestId("move-queue-connect").click();
}
const queueOver = (page, timeout = 240000) => visible(page, "move-queue-report", timeout);
const sentStarts = (w) => w.sent.filter((s) => s.method === "POST" && s.path === "/api/v1/websites/migrations");

const only = (process.env.ONLY ?? "").split(",").filter(Boolean);
const runs = (name) => only.length === 0 || only.includes(name);
const browser = await chromium.launch();
say(`# u03-move-several browser proof, ${origin}, ${new Date().toISOString()}`);
say("# Stand-in API answers in the browser (a simulation of the Go handlers); no panel server, no broker, no dev VM.");
say(`# Stand-in data: ${accounts.length} accounts; "${filterText}" matches ${matching.length}: cannot ${cannot.length}, needs a choice ${choose.length}, ready ${ready.length}; ${failsAt} fails during its copy.`);

// ---- A: the whole list at 1440 px, with a failure in the middle --------------------------
for (const width of runs("A") ? [1440, 390] : []) {
  say(`\n## A. Admin, ${width} px: filter, select, review, run with one failure, report`);
  const { context, page, w } = await pageOf(browser, width, adminSession);
  await connect(page);
  check(`the list counts all ${accounts.length} accounts (${width})`, (await page.getByTestId("move-list-count").innerText()) === `${accounts.length} hosting accounts`);
  const rowSel = width < 640 ? `${tid("move-accounts-stacked")} li` : `${tid("move-accounts")} tbody tr`;
  check(`all ${accounts.length} rows are listed (${width})`, (await page.locator(rowSel).count()) === accounts.length);
  // Both layouts are in the page (one hidden by width), each with a Move button per movable account.
  check(`every movable row keeps its single Move button testid (${width})`, (await page.locator(`[data-testid^="move-start-"]`).count()) === accounts.filter((a) => !a.problem).length * 2);
  await selectShop(page);
  check(`the filter shows the ${matching.length} matching rows (${width})`, (await page.locator(rowSel).count()) === matching.length);
  check(`the count says ${matching.length} of ${accounts.length} shown, ${matching.length} selected (${width})`, (await page.getByTestId("move-list-count").innerText()) === `${matching.length} of ${accounts.length} hosting accounts shown, ${matching.length} selected`);
  check(`the button says Move the selected (${matching.length}) (${width})`, (await page.getByTestId("move-selected").innerText()).includes(`Move the selected (${matching.length})`));
  check(`no horizontal overflow on the list (${width})`, await noOverflow(page));
  await shot(page, `A-list-${width}`, width < 640);
  await page.getByTestId("move-selected").click();
  await visible(page, "move-queue-review");
  const review = page.getByTestId("move-queue-review");
  const order = await review.evaluate((el) => [...el.querySelectorAll("section[data-testid]")].map((s) => s.getAttribute("data-testid")));
  check(`the review puts Not carried first (${width})`, order[0] === "move-queue-not-carried", order.join(","));
  check(`the review lists ${cannot.length} that cannot be moved, with the reason (${width})`, (await page.locator(`${tid("move-queue-cannot")} li`).count()) === cannot.length && (await page.getByTestId("move-queue-cannot").innerText()).includes(cannot[0].problem));
  check(`the review lists ${choose.length} that need a choice (${width})`, (await page.locator(`${tid("move-queue-choose")} li`).count()) === choose.length);
  check(`the review lists ${ready.length} ready (${width})`, (await page.locator(`${tid("move-queue-ready")} li`).count()) === ready.length);
  check(`install is the default choice (${width})`, (await page.getByTestId(`move-queue-php-${choose[0].user}-install`).getAttribute("aria-checked")) === "true" || (await page.getByTestId(`move-queue-php-${choose[0].user}-install`).getAttribute("data-checked")) !== null);
  await page.getByTestId(`move-queue-php-${choose[0].user}-nearest`).click();
  await page.waitForFunction((d) => document.querySelector('[data-testid="move-queue-not-carried"]')?.textContent?.includes(`${d} runs PHP`), choose[0].domain);
  check(`choosing the nearest PHP adds it to Not carried (${width})`, (await page.getByTestId("move-queue-not-carried").innerText()).includes(`${choose[0].domain} runs PHP ${choose[0].php_nearest} here instead of PHP ${choose[0].php}`));
  check(`the Start button names ${moving.length} websites (${width})`, (await page.getByTestId("move-queue-start").innerText()) === `Start moving ${moving.length} websites`);
  const rv = await insideBox(page, tid("move-queue-review"));
  check(`nothing sticks out of the review sideways (${width})`, rv.ok, rv.why);
  check(`no horizontal overflow on the review (${width})`, await noOverflow(page));
  await shot(page, `A-review-${width}`);
  await page.getByTestId("move-queue-start").click();
  await visible(page, "move-queue");
  // The first copy runs on the connection the admin made.
  await page.waitForFunction(() => document.querySelector('[data-testid="move-queue-lines"] li[data-state="copying"]'), null, { timeout: 15000 });
  check(`a line shows the copy with its progress (${width})`, /Step \d+ of 10/.test(await page.locator(`${tid("move-queue-lines")} li[data-state="copying"]`).innerText()));
  check(`the others wait (${width})`, (await page.locator(`${tid("move-queue-lines")} li[data-state="waiting"]`).count()) === moving.length - 1);
  check(`the address no longer names the ended connection (${width})`, !new URL(page.url()).searchParams.get("source"));
  const stored = await page.evaluate(() => localStorage.getItem("sifruno.move-queue.v1") ?? "");
  check(`the browser keeps the list without the token or a fingerprint (${width})`, stored.includes("shopa") && !stored.includes(token) && !/fingerprint|token|password|SHA256|AB:AB/.test(stored), stored.slice(0, 120));
  await shot(page, `A-running-${width}`);
  // Each next account: sign in again.
  for (let k = 1; k < moving.length; k++) {
    await nextLogin(page);
    if (k === 1) {
      check(`the next account asks for the WHM login again, with the address filled in (${width})`, (await page.getByTestId("move-queue-address").inputValue()) === `${host}:2087`);
    }
  }
  await queueOver(page);
  const starts = sentStarts(w);
  check(`the starts went out in the order shown (${width})`, JSON.stringify(starts.map((s) => s.body.username)) === JSON.stringify(moving.map((a) => a.user)), starts.map((s) => s.body.username).join(","));
  check(`the account that needed a choice was sent php "nearest" (${width})`, starts.find((s) => s.body.username === choose[0].user)?.body.php === "nearest");
  check(`ready accounts were sent no PHP choice (${width})`, starts.filter((s) => ready.some((a) => a.user === s.body.username)).every((s) => s.body.php === undefined));
  check(`the account that cannot be moved was never sent (${width})`, !starts.some((s) => s.body.username === cannot[0].user));
  check(`no more than one copy ran at once, and the server refused nothing (${width})`, w.maxRunning === 1 && w.violations.length === 0, `max ${w.maxRunning}; ${w.violations.join("; ")}`);
  const whm = w.sent.filter((s) => s.path === "/api/v1/websites/migrations/whm");
  check(`one WHM connection per account; the trusted certificate was resent, not asked again (${width})`, w.connects === moving.length && whm.slice(2).every((s) => s.body.tls_fingerprint === certFp), `${w.connects} connections`);
  check(`each later connection's same SSH key was confirmed without a click (${width})`, w.sent.filter((s) => s.path.endsWith("/host-key")).length === moving.length);
  const failedLine = page.locator(`${tid("move-queue-report-lines")} li[data-user="${failsAt}"]`);
  check(`the report names the failed account and why, and the list went on after it (${width})`, (await failedLine.getAttribute("data-state")) === "failed" && (await failedLine.innerText()).includes("closed the connection") && moving.findIndex((a) => a.user === failsAt) < moving.length - 1 && starts.length === moving.length);
  const reportOrder = await page.getByTestId("move-queue-report").evaluate((el) => [...el.querySelectorAll("[data-testid]")].map((n) => n.getAttribute("data-testid")).filter((t) => ["move-queue-report-not-carried", "move-queue-report-lines"].includes(t)));
  check(`the report puts Not carried first (${width})`, reportOrder[0] === "move-queue-report-not-carried", reportOrder.join(","));
  const nc = await page.getByTestId("move-queue-report-not-carried").evaluate((el) => el.textContent ?? "");
  check(`Not carried holds each move's own notes (${width})`, Object.values(notesFor).flat().every((n) => nc.includes(n)));
  const summary = await page.getByTestId("move-queue-summary").innerText();
  const copied = moving.filter((a) => a.user !== failsAt).length;
  check(`the summary is a warning with ${copied} of ${moving.length} copied (${width})`, summary.includes(`${copied} of ${moving.length} websites copied.`) && summary.includes("1 failed") && (await page.getByTestId("move-queue-summary").getAttribute("class")).includes("warning"), summary.replace(/\s+/g, " "));
  check(`the summary says nothing was switched over (${width})`, summary.includes("No website was switched over"));
  check(`each started account links to its own move (${width})`, (await page.locator(`${tid("move-queue-report-lines")} a[href^="/websites/move/"]`).count()) === moving.length);
  check(`no ready or cutover call was sent (${width})`, !w.sent.some((s) => /\/(ready|accept|verify)$/.test(s.path)));
  const rp = await insideBox(page, tid("move-queue"));
  check(`nothing sticks out of the report sideways (${width})`, rp.ok, rp.why);
  check(`no horizontal overflow on the report (${width})`, await noOverflow(page));
  await shot(page, `A-report-${width}`);
  say(`SENT  ${w.sent.filter((s) => s.method === "POST").map((s) => `${s.method} ${s.path.replace(/[0-9a-f]{32}/g, "{id}")} ${JSON.stringify(s.body)}`).join("\n      ")}`);
  // Opening one move's page from the report.
  say(`URL before opening a move: ${new URL(page.url()).search}`);
  await page.locator(`${tid("move-queue-report-lines")} li[data-user="shopa"] a`).first().click();
  await visible(page, "move-job");
  check(`"Its last steps" opens that website's move page (${width})`, page.url().includes("/websites/move/a"));
  await page.goBack();
  await visible(page, "move-queue-finish");
  say(`URL after Back: ${new URL(page.url()).search}`);
  await page.getByTestId("move-queue-finish").click();
  await visible(page, "move-whm-address");
  check(`Done with this list forgets it and shows the connect form (${width})`, !(await page.evaluate(() => localStorage.getItem("sifruno.move-queue.v1"))));
  check(`no stand-in request went unanswered (${width})`, w.unanswered.length === 0, w.unanswered.join(", "));
  await context.close();
}

// ---- B: Stop after the second, at 390 px ---------------------------------------------
if (runs("B")) {
  say("\n## B. Admin, 390 px: Stop after the second account");
  const { context, page, w } = await pageOf(browser, 390, adminSession);
  await connect(page);
  await selectShop(page);
  await page.getByTestId("move-selected").click();
  await visible(page, "move-queue-start");
  await page.getByTestId("move-queue-start").click();
  await nextLogin(page); // the second account
  await page.waitForFunction(() => document.querySelector('[data-testid="move-queue-lines"] li[data-state="copying"]'), null, { timeout: 20000 });
  await page.getByTestId("move-queue-stop").click();
  await visible(page, "move-queue-stop-confirm");
  const dlg = await insideBox(page, tid("move-queue-stop-confirm"));
  check("nothing sticks out of the Stop dialog sideways (390)", dlg.ok, dlg.why);
  await shot(page, "B-stop-dialog-390", false);
  await page.getByTestId("move-queue-stop-yes").click();
  await queueOver(page);
  const starts = sentStarts(w);
  check("after Stop, the running copy finished and nothing else started", starts.length === 2 && w.violations.length === 0, starts.map((s) => s.body.username).join(","));
  const notStarted = await page.locator(`${tid("move-queue-report-lines")} li[data-state="stopped"]`).count();
  check(`the report lists the ${moving.length - 2} not started`, notStarted === moving.length - 2);
  check("the copy that ran during Stop is reported copied", (await page.locator(`${tid("move-queue-report-lines")} li[data-user="${moving[1].user}"]`).getAttribute("data-state")) === "copied");
  check("no horizontal overflow on the stopped report (390)", await noOverflow(page));
  await shot(page, "B-report-stopped-390");
  await context.close();
}

// ---- C: reload in the middle of a run, at 1440 px --------------------------------------
if (runs("C")) {
  say("\n## C. Admin, 1440 px: reload while a copy runs");
  const w = world(adminSession);
  const { context, page } = await pageOf(browser, 1440, adminSession, w);
  await connect(page);
  await selectShop(page);
  await page.getByTestId("move-selected").click();
  await visible(page, "move-queue-start");
  await page.getByTestId("move-queue-start").click();
  await page.waitForFunction(() => document.querySelector('[data-testid="move-queue-lines"] li[data-state="copying"]'), null, { timeout: 20000 });
  await page.reload({ waitUntil: "domcontentloaded" });
  await visible(page, "move-queue");
  await visible(page, "move-queue-resumed");
  const note = await page.getByTestId("move-queue-resumed").innerText();
  check("after the reload the list is back, with what only this browser knew said plainly", note.includes("read back from the server") && note.includes("kept by this browser only"), note.replace(/\s+/g, " "));
  check(`all ${moving.length} accounts are listed again`, (await page.locator(`${tid("move-queue-lines")} li`).count()) === moving.length);
  await shot(page, "C-after-reload-1440");
  await nextLogin(page);
  // The certificate is not kept in the browser: it is asked again after a reload.
  await visible(page, "move-queue-certificate-trust");
  check("after a reload WHM's certificate is asked again (it was not kept)", (await page.getByTestId("move-queue-certificate").innerText()).includes(certFp));
  await page.getByTestId("move-queue-certificate-trust").click();
  await visible(page, "move-queue-confirm-fp");
  check("after a reload the SSH key is confirmed once more by the admin, not by the page", (await page.getByTestId("move-queue-confirm").innerText()).includes(hostKey) && (await page.getByTestId("move-queue-confirm").getAttribute("data-other")) === null);
  await shot(page, "C-confirm-after-reload-1440");
  await page.getByTestId("move-queue-confirm-fp").click();
  await page.waitForFunction(() => document.querySelectorAll('[data-testid="move-queue-lines"] li[data-state="copied"]').length >= 1 && document.querySelector('[data-testid="move-queue-lines"] li[data-state="copying"]'), null, { timeout: 30000 });
  check("the list went on after the reload, one copy at a time", w.maxRunning === 1 && w.violations.length === 0 && sentStarts(w).length === 2);
  await page.getByTestId("move-queue-stop").click();
  await page.getByTestId("move-queue-stop-yes").click();
  await queueOver(page);
  check("the report after a reload reads each move back", (await page.locator(`${tid("move-queue-report-lines")} li[data-state="copied"]`).count()) === 2);
  await context.close();
}

// ---- D: keyboard only through the selection and the review -----------------------------
if (runs("D")) {
  say("\n## D. Admin, 1440 px: keyboard only, selection and review");
  const { context, page, w } = await pageOf(browser, 1440, adminSession);
  await connect(page);
  await page.getByTestId("move-filter").focus();
  check("the filter has focus", await focusIs(page, tid("move-filter")));
  await page.keyboard.type(filterText);
  await page.waitForFunction((n) => document.querySelector('[data-testid="move-list-count"]')?.textContent?.startsWith(`${n} of`), matching.length);
  await page.keyboard.press("Tab");
  check("Tab reaches Select all shown", await focusIs(page, tid("move-select-shown")));
  await page.keyboard.press("Space");
  await page.waitForFunction((n) => document.querySelector('[data-testid="move-list-count"]')?.textContent?.endsWith(`${n} selected`), matching.length);
  await page.keyboard.press("Tab");
  check("Tab reaches Move the selected", await focusIs(page, tid("move-selected")));
  await page.keyboard.press("Enter");
  await visible(page, "move-queue-review");
  check("the review's heading takes focus", await focusIs(page, "#move-queue-review-heading"));
  // Tab to the PHP choice, pick the nearest with an arrow key.
  for (let i = 0; i < 20 && !(await page.evaluate(() => document.activeElement?.getAttribute("data-testid")?.startsWith("move-queue-php-"))); i++) await page.keyboard.press("Tab");
  check("Tab reaches the PHP choice", await page.evaluate(() => Boolean(document.activeElement?.getAttribute("data-testid")?.startsWith("move-queue-php-"))));
  await page.keyboard.press("ArrowDown");
  await page.waitForFunction(() => document.querySelector('[data-testid="move-queue-not-carried"]')?.textContent?.includes("runs PHP"));
  for (let i = 0; i < 20 && !(await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "move-queue-start")); i++) await page.keyboard.press("Tab");
  check("Tab reaches Start", await focusIs(page, tid("move-queue-start")));
  await page.keyboard.press("Enter");
  await visible(page, "move-queue");
  await page.waitForFunction(() => document.querySelector('[data-testid="move-queue-lines"] li[data-state="copying"]'), null, { timeout: 15000 });
  check("the keyboard started the list with the first account", sentStarts(w)[0]?.body.username === moving[0].user);
  await page.getByTestId("move-queue-stop").focus();
  await page.keyboard.press("Enter");
  await visible(page, "move-queue-stop-confirm");
  check("the Stop dialog opens with Keep going focused", await page.evaluate(() => document.activeElement?.textContent === "Keep going"));
  await page.keyboard.press("Tab");
  await page.keyboard.press("Enter");
  await queueOver(page);
  check("keyboard Stop ends the list after the running copy", sentStarts(w).length === 1);
  await context.close();
}

// ---- E: the single-account flow is unchanged --------------------------------------------
if (runs("E")) {
  say("\n## E. Admin, 1440 px: one account, as before");
  const { context, page, w } = await pageOf(browser, 1440, adminSession);
  await connect(page);
  await page.locator(`${tid(`move-start-${accounts[0].user}`)}:visible`).click();
  await visible(page, "move-job");
  const starts = sentStarts(w);
  check("Move on one row starts that account alone and opens its move page", starts.length === 1 && starts[0].body.username === accounts[0].user && page.url().includes("/websites/move/a"));
  check("the single flow kept no list in the browser", !(await page.evaluate(() => localStorage.getItem("sifruno.move-queue.v1"))));
  await context.close();
}

// ---- F: a customer is offered none of it -----------------------------------------------
if (runs("F")) {
  say("\n## F. Customer, 390 px");
  const { context, page, w } = await pageOf(browser, 390, customerSession);
  await page.goto(`${origin}/websites/move?from=cpanel`, { waitUntil: "domcontentloaded" });
  await page.waitForTimeout(2500);
  check("a customer sees no list, filter or Move the selected", (await page.locator(`${tid("move-several")}, ${tid("move-selected")}, ${tid("move-queue")}, ${tid("move-whm-address")}`).count()) === 0);
  check("a customer's page sent no move request", !w.sent.some((s) => s.path.includes("/migrations")));
  await shot(page, "F-customer-390", false);
  await context.close();
}

// ==== Fix round: one scenario per review finding ===========================================

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const until = async (fn, timeout = 60000) => { const end = Date.now() + timeout; while (Date.now() < end) { if (await fn()) return true; await sleep(100); } return false; };
const conflict = { busy: "Another website is being created right now. Wait for it to finish, then try again.", ended: "That connection to the old server has ended (it lasts 24 hours). Connect to the old server again.", login: "This panel no longer holds the WHM login for that connection: it keeps it in memory only, and the panel restarted. Press Stop and remove the key, then connect with the WHM login again.", other: `This server already has an account named ${moving[1].user}. The moved site keeps its name, so remove that account first or move another site.` };
async function startList(page) {
  await connect(page);
  await selectShop(page);
  await page.getByTestId("move-selected").click();
  await visible(page, "move-queue-start");
  await page.getByTestId("move-queue-start").click();
  await visible(page, "move-queue");
}
async function stopNow(page) {
  await page.getByTestId("move-queue-stop").click();
  await visible(page, "move-queue-stop-confirm");
  await page.getByTestId("move-queue-stop-yes").click();
}
const lineState = (page, user) => page.locator(`${tid("move-queue-lines")} li[data-user="${user}"], ${tid("move-queue-report-lines")} li[data-user="${user}"]`).first().getAttribute("data-state");

// ---- G (finding 1): the slot is held until the key step ends; a busy refusal waits and asks again, 390 px
if (runs("G")) {
  say("\n## G. Admin, 390 px: the next account waits for the previous move's last steps; a refused start (slot taken) is retried by itself");
  const { context, page, w } = await pageOf(browser, 390, adminSession);
  // Another website (not this list's) holds the slot when the second account's start first goes out.
  let outside = 1;
  w.startHook = async (body) => body.username === moving[1].user && outside-- > 0 ? { status: 409, detail: conflict.busy, outside: true } : undefined;
  await startList(page);
  await nextLogin(page);
  await visible(page, "move-queue-waiting", 40000);
  const line = await page.getByTestId("move-queue-waiting").innerText();
  check("a start refused because the slot is taken shows a waiting line, not a refusal to act on", line.includes("Waiting:") && line.includes(`${moving[1].domain} starts by itself`) && line.includes("every 10 seconds") && (await page.getByTestId("move-queue-retry").count()) === 0 && (await page.getByTestId("move-queue-leave-out").count()) === 0, line.replace(/\s+/g, " "));
  const wl = await insideBox(page, tid("move-queue"));
  check("nothing sticks out of the list with the waiting line (390)", wl.ok && await noOverflow(page), wl.why);
  await shot(page, "G-waiting-390");
  const tryAt = Date.now();
  await until(() => sentStarts(w).filter((s) => s.body.username === moving[1].user).length === 2, 30000);
  const second = sentStarts(w).filter((s) => s.body.username === moving[1].user);
  check("the list asked again by itself about 10 seconds later, on the same connection", second.length === 2 && second[1].at - second[0].at >= 9000 && second[1].body.source === second[0].body.source, `${second.length} starts, ${second.length === 2 ? second[1].at - second[0].at : "-"} ms apart`);
  await page.waitForFunction((u) => document.querySelector(`[data-testid="move-queue-lines"] li[data-user="${u}"]`)?.getAttribute("data-state") === "copying", moving[1].user, { timeout: 15000 });
  check("the waiting line is gone once the start was taken", (await page.getByTestId("move-queue-waiting").count()) === 0);
  check("the page kept reading the first move while it read succeeded with its key step not ended", (w.served ?? []).some((x) => x.startsWith(`${moving[0].user}:succeeded:between`)) || (w.served ?? []).some((x) => x.startsWith(`${moving[0].user}:succeeded:verify`)), (w.served ?? []).filter((x) => x.startsWith(moving[0].user)).join(" "));
  check("no start of this list went out while its previous move held the slot (only the outside refusal)", w.violations.length === 0 && w.refusals.length === 1 && w.refusals[0].outside, w.violations.join("; "));
  void tryAt;
  await stopNow(page);
  await queueOver(page);
  check("after Stop the report shows the first two copied", (await page.locator(`${tid("move-queue-report-lines")} li[data-state="copied"]`).count()) === 2);
  await context.close();
}

// ---- G2 (finding 1, the failure path): a failed move holds the slot until its key step ends, 1440 px
if (runs("G")) {
  say("\n## G2. Admin, 1440 px: a failed move's key step still runs; the next start waits for it");
  const { context, page, w } = await pageOf(browser, 1440, adminSession);
  await startList(page);
  for (let k = 1; k < 4; k++) { await nextLogin(page); }
  await queueOver(page);
  check("the list read the failed move while it was failed with its key step not run yet", (w.served ?? []).some((x) => x.startsWith(`${failsAt}:failed:prekey`)) || (w.served ?? []).some((x) => x.startsWith(`${failsAt}:failed:key`)), (w.served ?? []).filter((x) => x.startsWith(failsAt)).join(" "));
  check("the next start went out only after the failed move's key step ended (server refused nothing)", w.violations.length === 0 && w.refusals.length === 0, w.violations.join("; "));
  await context.close();
}

// ---- H (finding 2): Stop while a start is in flight never cancels its connection, 1440 px
if (runs("H")) for (const outcome of ["taken", "refused"]) {
  say(`\n## H. Admin, 1440 px: Stop while the second account's start is in flight (${outcome})`);
  const { context, page, w } = await pageOf(browser, 1440, adminSession);
  let answeredAt = 0;
  w.startHook = async (body) => {
    if (body.username !== moving[1].user) return undefined;
    await sleep(4000);
    answeredAt = Date.now();
    return outcome === "refused" ? { status: 409, detail: conflict.other } : undefined;
  };
  await startList(page);
  await nextLogin(page);
  check(`the second start is in flight (${outcome})`, await until(() => w.inFlight?.size > 0, 40000));
  const flying = [...w.inFlight][0];
  await page.getByTestId("move-queue-stop").click();
  await visible(page, "move-queue-stop-confirm");
  await page.getByTestId("move-queue-stop-yes").click();
  await until(() => answeredAt > 0, 10000);
  await queueOver(page);
  const cancels = (w.cancels ?? []).filter((c) => c.id === flying);
  check(`no cancel reached the connection while its start was in flight (${outcome})`, !w.violations.some((v) => v.startsWith("cancel")) && cancels.every((c) => c.at >= answeredAt), w.violations.join("; "));
  if (outcome === "taken") {
    check("the start that was in flight ran its move on that connection, and its connection was never cancelled", cancels.length === 0 && (await lineState(page, moving[1].user)) === "copied");
  } else {
    check("the refused start's connection was ended after its answer (no move took it)", cancels.length === 1 && cancels[0].at >= answeredAt);
    check("the account whose start was refused after Stop is reported not started", (await page.locator(`${tid("move-queue-report-lines")} li[data-user="${moving[1].user}"]`).getAttribute("data-state")) === "stopped");
  }
  check(`after Stop nothing else started (${outcome})`, sentStarts(w).length === 2, sentStarts(w).map((s) => s.body.username).join(","));
  await context.close();
}

// ---- I (finding 3): a dead connection is dropped and the WHM login is asked again, 390 px
if (runs("I")) {
  say("\n## I. Admin, 390 px: the server says the connection ended, then that it lost the WHM login");
  const { context, page, w } = await pageOf(browser, 390, adminSession);
  const once = { [moving[1].user]: "ended", [moving[2].user]: "login" };
  w.startHook = async (body, s) => {
    const kind = once[body.username];
    if (!kind) return undefined;
    delete once[body.username];
    if (kind === "ended") s.ended = true; // the broker no longer knows it
    return { status: 409, detail: conflict[kind], kind };
  };
  await startList(page);
  await nextLogin(page);
  await visible(page, "move-queue-dropped", 40000);
  await visible(page, "move-queue-login");
  const d1 = await page.getByTestId("move-queue-dropped").innerText();
  check("an ended connection is dropped: the login is asked again and says why (24 hours)", d1.includes("24 hours") && d1.includes("Sign in to WHM again") && (await page.getByTestId("move-queue-retry").count()) === 0 && (await page.getByTestId("move-queue-leave-out").count()) === 0, d1.replace(/\s+/g, " "));
  const dl = await insideBox(page, tid("move-queue"));
  check("nothing sticks out of the list with the dropped connection's note (390)", dl.ok && await noOverflow(page), dl.why);
  await shot(page, "I-dropped-390");
  const dead1 = w.refusals[0].source;
  await page.getByTestId("move-queue-secret").fill(token);
  await page.getByTestId("move-queue-connect").click();
  await page.waitForFunction((u) => document.querySelector(`[data-testid="move-queue-lines"] li[data-user="${u}"]`)?.getAttribute("data-state") === "copying", moving[1].user, { timeout: 30000 });
  const s1 = sentStarts(w).filter((s) => s.body.username === moving[1].user);
  check("after signing in again the account started on a new connection, not the dead one", s1.length === 2 && s1[1].body.source !== dead1);
  await nextLogin(page);
  await visible(page, "move-queue-dropped", 60000);
  const d2 = await page.getByTestId("move-queue-dropped").innerText();
  const dead2 = w.refusals[1]?.source;
  check("a lost WHM login is dropped too, and says the panel restarted", d2.includes("panel restarted") && !d2.includes("Press Stop"), d2.replace(/\s+/g, " "));
  check("the connection whose WHM login the panel lost had its key removed (cancel sent)", await until(() => (w.cancels ?? []).some((c) => c.id === dead2), 5000));
  await page.getByTestId("move-queue-secret").fill(token);
  await page.getByTestId("move-queue-connect").click();
  await page.waitForFunction((u) => document.querySelector(`[data-testid="move-queue-lines"] li[data-user="${u}"]`)?.getAttribute("data-state") === "copying", moving[2].user, { timeout: 30000 });
  check("no start was sent again on a dead connection", sentStarts(w).filter((s) => s.body.source === dead1).length === 1 && sentStarts(w).filter((s) => s.body.source === dead2).length === 1);
  await stopNow(page);
  await queueOver(page);
  await context.close();
}

// ---- J (finding 4): after a reload, a move made in the same second as the list is picked up, 1440 px
if (runs("J")) {
  say("\n## J. Admin, 1440 px: the page reloads before the first start's answer arrives");
  const { context, page, w } = await pageOf(browser, 1440, adminSession);
  w.hangStart = true;
  let listStarted = "";
  w.createdAt = async () => { const raw = await page.evaluate(() => localStorage.getItem("sifruno.move-queue.v1")); listStarted = JSON.parse(raw).started; return Date.parse(listStarted); };
  await startList(page);
  await until(() => Boolean(w.hung), 15000);
  w.hangStart = false;
  const created = w.hung.created;
  say(`list started ${listStarted}; the server wrote created_at ${created}`);
  check("the server's created_at reads earlier than the list's start when compared to the millisecond (the case under test)", Date.parse(created) < Date.parse(listStarted) || listStarted.endsWith(".000Z"), `${created} vs ${listStarted}`);
  await page.reload({ waitUntil: "domcontentloaded" });
  await visible(page, "move-queue-resumed");
  await page.waitForFunction((u) => ["copying", "copied"].includes(document.querySelector(`[data-testid="move-queue-lines"] li[data-user="${u}"]`)?.getAttribute("data-state") ?? ""), moving[0].user, { timeout: 15000 });
  const note = await page.getByTestId("move-queue-resumed").innerText();
  check("the first account's move is picked up after the reload", (await lineState(page, moving[0].user)) !== "waiting" && note.includes("1 move read back"), note.replace(/\s+/g, " "));
  check("the first account was not started twice", sentStarts(w).filter((s) => s.body.username === moving[0].user).length === 1);
  await stopNow(page);
  await queueOver(page);
  await context.close();
}

// ---- K (finding 5): a failing read backs off and says so; a 401 stops reading and leads to sign-in, 1440 px
if (runs("K")) {
  say("\n## K. Admin, 1440 px: reads of the move fail (503), then the sign-in ends (401)");
  const { context, page, w } = await pageOf(browser, 1440, adminSession);
  await startList(page);
  await page.waitForFunction(() => document.querySelector('[data-testid="move-queue-lines"] li[data-state="copying"]'), null, { timeout: 15000 });
  let fails = 3;
  w.jobHook = () => fails-- > 0 ? { status: 503, detail: "The account service is not answering." } : undefined;
  const from = w.jobReads.length;
  await visible(page, "move-queue-read-problem", 15000);
  const box = await page.getByTestId("move-queue-read-problem").innerText();
  check("a failed read says what happened, why and what next", box.includes("could not read its moves") && box.includes("tries again by itself in") && box.includes("Next step"), box.replace(/\s+/g, " "));
  await shot(page, "K-read-problem-1440");
  await until(() => fails < 0, 60000);
  const failing = w.jobReads.slice(from, from + 4).map((r) => r.at);
  const gaps = failing.slice(1).map((t, i) => t - failing[i]);
  check("each read after a failure waits longer than the one before (4, 8, 16 s)", gaps.length >= 3 && gaps[0] >= 3500 && gaps[1] >= 7500 && gaps[2] >= 15000, gaps.join(", ") + " ms");
  await page.getByTestId("move-queue-read-problem").waitFor({ state: "detached", timeout: 40000 });
  check("once reads work again the problem is gone and the list goes on", (await page.locator(`${tid("move-queue-lines")} li[data-state="copying"], ${tid("move-queue-lines")} li[data-state="copied"]`).count()) >= 1);
  // The sign-in ends while the next account's move runs: its reads answer 401.
  await visible(page, "move-queue-login", 60000);
  w.jobHook = () => ({ status: 401, detail: "Sign in to use this part of the panel." });
  const before401 = w.jobReads.length;
  await page.getByTestId("move-queue-secret").fill(token);
  await page.getByTestId("move-queue-connect").click();
  const got401 = await until(() => w.jobReads.length > before401, 30000);
  if (got401) {
    await visible(page, "move-queue-read-problem", 10000);
    const ended = await page.getByTestId("move-queue-read-problem").innerText();
    check("a 401 says the sign-in ended and offers Sign in again", ended.includes("Your sign-in has ended") && (await page.getByTestId("move-queue-sign-in").count()) === 1 && !ended.includes("tries again"), ended.replace(/\s+/g, " "));
    const after = w.jobReads.length;
    await sleep(10000);
    check("after a 401 the page stops reading the moves", w.jobReads.length === after, `${w.jobReads.length - after} reads in 10 s`);
    await shot(page, "K-signed-out-1440");
    w.who = { authenticated: false };
    await page.getByTestId("move-queue-sign-in").click();
    const signIn = await page.locator(`${tid("admin-sign-in")}, ${tid("key-sign-in")}`).first().waitFor({ state: "visible", timeout: 15000 }).then(() => true, () => false);
    check("Sign in again leads to the panel's own sign-in form", signIn);
    check("the list is still kept in this browser for after the sign-in", Boolean(await page.evaluate(() => localStorage.getItem("sifruno.move-queue.v1"))));
  } else check("a read went out after the sign-in ended", false, "no read in 30 s");
  await context.close();
}

// ---- M (finding 6): the limit's words say what the server keeps, 1440 px
if (runs("M")) {
  say("\n## M. Admin, 1440 px: more than 50 selected");
  const { context, page } = await pageOf(browser, 1440, adminSession);
  await connect(page);
  await page.getByTestId("move-select-shown").click();
  await page.getByTestId("move-selected").click();
  const err = await page.locator("#move-selected-error").innerText().catch(() => "");
  check("the limit says the server keeps the newest 50 jobs that did not succeed", err.includes("at most 50") && err.includes("newest 50 jobs that did not succeed") && !err.includes("newest 50 moves"), err);
  await context.close();
}

// ---- L (finding 7): two tabs on one list follow each other; only one drives, 1440 px
if (runs("L")) {
  say("\n## L. Admin, 1440 px: the same list open in two tabs");
  const w = world(adminSession);
  const { context, page: a } = await pageOf(browser, 1440, adminSession, w);
  const b = await context.newPage();
  b.on("pageerror", (error) => say(`PAGE ERROR (B)  ${String(error).slice(0, 300)}`));
  await serve(b, w, "B");
  await startList(a);
  await b.goto(`${origin}/websites/move?from=cpanel`, { waitUntil: "domcontentloaded" });
  await visible(b, "move-queue");
  check("the second tab shows the same list", (await b.locator(`${tid("move-queue-lines")} li`).count()) === moving.length);
  await visible(b, "move-queue-login", 60000);
  await visible(a, "move-queue-login", 10000);
  check("the second tab says another tab ran the list, and signing in here takes it over", (await b.getByTestId("move-queue-other-tab").count()) === 1);
  await b.getByTestId("move-queue-secret").fill(token);
  await b.getByTestId("move-queue-connect").click();
  // A tab that did not trust the certificate and confirm the SSH key itself asks once (as after a reload); that logic is unchanged.
  await visible(b, "move-queue-certificate-trust", 20000);
  await b.getByTestId("move-queue-certificate-trust").click();
  await visible(b, "move-queue-confirm-fp", 20000);
  await b.getByTestId("move-queue-confirm-fp").click();
  await a.waitForFunction((u) => ["copying", "copied"].includes(document.querySelector(`[data-testid="move-queue-lines"] li[data-user="${u}"]`)?.getAttribute("data-state") ?? ""), moving[1].user, { timeout: 30000 });
  check("the first tab follows the second tab's move", true);
  const starts = sentStarts(w);
  check("the second account's start came from the tab that signed in, and only once", starts.length === 2 && starts[0].tag !== "B" && starts[1].tag === "B", starts.map((s) => `${s.tag}:${s.body.username}`).join(","));
  const kept = JSON.parse(await a.evaluate(() => localStorage.getItem("sifruno.move-queue.v1")));
  check("the stored list keeps both moves (neither tab overwrote the other)", kept.items.filter((i) => i.job).length === 2 && kept.driver, JSON.stringify(kept.items.map((i) => i.job ? i.user : "-")));
  await stopNow(a);
  await visible(b, "move-queue-report", 240000);
  await visible(a, "move-queue-report", 10000);
  check("Stop in one tab stops the list in the other; nothing else started", sentStarts(w).length === 2 && w.violations.length === 0, w.violations.join("; "));
  await context.close();
}

await browser.close();
say(`\nTOTAL  ${pass} PASS, ${fail} FAIL`);
writeFileSync(join(outDir, "transcript.txt"), transcript.join("\n") + "\n");
process.exit(fail ? 1 : 0);
