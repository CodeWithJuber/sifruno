// backups-list-state u01, proof: the Backups page's last-backups facts with
// each website's state and creation time (internal/api/backup_websites.go
// WebsiteLastBackup state and created_at).
//
// Cases, at 1440 and 390 px, admin, /server/backups:
// - fresh.example.com: no backup record, made 2 hours ago: not named (counted
//   as "1 new (first backup tonight)").
// - month.example.com: no backup record, made 30 days ago: named, "Not backed
//   up yet", with its Backups tab.
// - older.example.com: active, last backup 5 days ago: named in the old line.
// - repair.example.com: needs a check (recovery_required), last backup 4 days
//   ago: not in the old line; named on the "Waiting for a check" line, a link
//   to its Settings tab.
// - broken.example.com: needs a check, last backup failed: not in the failed
//   section; named on the check line.
// - paused.example.com: suspended, last backup 4 days ago: named in the old
//   line (the nightly backup takes it).
// - shop.example.com: active, last backup failed: the failed section.
// - gone.example.com: partly deleted: in the Websites list, not in the
//   backup list (the Go server leaves it out), so not named.
// - an older server's answer, without state or created_at: the page reads
//   it and names what it named before (fresh and month as not backed up
//   yet, repair in the old line, broken among the failed).
// - added by root after the review: unsure.example.com, with a state the
//   panel does not know ("pending", which today's server never sends) and
//   a failed last backup: counted in the facts line, not named, not in the
//   failed section.
//
// Stand-in answers only, in the pattern of docs/proofs/ux-home-followups/proof.mjs:
// every /api/ request is answered in the browser with synthetic JSON shaped
// like the Go handlers. No panel server, no broker, no dev VM. Nothing here
// is a secret: the CSRF value is 43 letters "c"; names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node proof.mjs <origin> <out-dir>
import { createRequire } from "node:module";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir] = process.argv.slice(2);
if (!origin || !outDir) { console.error("usage: node proof.mjs <origin> <out-dir>"); process.exit(2); }
mkdirSync(join(outDir, "shots"), { recursive: true });
const timezoneId = "UTC";

// ---- Synthetic data --------------------------------------------------------------
const now = new Date();
const at = (hours) => new Date(now.getTime() + hours * 3600 * 1000).toISOString();
const second = (iso) => `${iso.slice(0, 19)}Z`;
const gib = 1024 ** 3, mib = 1024 ** 2;
const month = now.toISOString().slice(0, 7);
const usage = (used, limit, traffic) => ({ disk_used_bytes: used, disk_limit_bytes: limit, traffic_month: month, traffic_bytes: traffic, traffic_complete: true });
const run = (finishedHours, status = "succeeded") => ({ kind: "backup", status, started_at: second(at(finishedHours - 0.05)), finished_at: second(at(finishedHours)), actor: "scheduler",
  message: status === "succeeded" ? "The website and its databases were backed up." : "The backup storage server could not be reached, so nothing was backed up.", ...(status === "failed" ? { step: "connect", detail: "ssh: connect to host backup.example.com port 22: Connection refused" } : {}) });
const lastNight = () => run(-9.45);

const website = (account_id, username, domain, change = {}) => ({
  account_id, username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: second(at(-24 * 36)), revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: usage(Math.round(0.42 * gib), gib, Math.round(3.4 * gib)),
  aliases: [{ name: `www.${domain}`, https: "on" }], redirect_count: 0, last_backup: lastNight(), ...change,
});
const without = (o, key) => { const { [key]: _, ...rest } = o; return rest; };
const id = (n) => n.toString(16).padStart(32, "0");

const UNSURE = id(0xfa);
const FRESH = id(0xf1), MONTH = id(0xf2), OLDER = id(0xf3), REPAIR = id(0xf4), BROKEN = id(0xf5), PAUSED = id(0xf6), SHOP = id(0xf7), GONE = id(0xf8), BAKERY = id(0xf9);
const sites = {
  [FRESH]: without(website(FRESH, "fresh", "fresh.example.com", { created_at: second(at(-2)) }), "last_backup"),
  [MONTH]: without(website(MONTH, "month", "month.example.com", { created_at: second(at(-24 * 30)) }), "last_backup"),
  [OLDER]: website(OLDER, "older", "older.example.com", { last_backup: run(-24 * 5 - 1) }),
  [REPAIR]: website(REPAIR, "repair", "repair.example.com", { state: "recovery_required", last_backup: run(-24 * 4 - 1) }),
  [BROKEN]: website(BROKEN, "broken", "broken.example.com", { state: "recovery_required", last_backup: run(-9.45, "failed") }),
  [PAUSED]: website(PAUSED, "paused", "paused.example.com", { state: "suspended", last_backup: run(-24 * 4 - 1) }),
  [SHOP]: website(SHOP, "shopuser", "shop.example.com", { last_backup: run(-9.45, "failed") }),
  // A partly deleted website, as listWebsites sends it (partlyDeletedWebsite):
  // no limits, usage or last backup.
  [GONE]: { ...without(without(without(website(GONE, "gone", "gone.example.com", { state: "partly_deleted", php_version: "", https: { on: false }, aliases: [] }), "last_backup"), "usage"), "limits") },
  [BAKERY]: website(BAKERY, "bakery", "bakery.example.com", { kind: "php", wordpress_version: "", admin_url: "" }),
};

const csrf = "c".repeat(43);
const adminSession = { authenticated: true, csrf_token: csrf, expires_at: at(12), username: "admin", role: "admin" };
const hostContact = { name: "Example Hosting", email: "support@example.com", phone: "+1 555 0100", url: "https://help.example.com/", revision: 2 };
const budget = { month, cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 1200000, remaining_usd_micros: 8800000, approval_required: true, over_cap: false, reconciliation_required: false };
const updates = { installed: { version: "v0.9.1", release: true }, latest: { state: "found", tag: "v0.9.1", published_at: second(at(-48)), notes_url: "https://example.com/releases/v0.9.1", installable: true, checked_at: second(at(-1)) }, update_available: false, release_installable: false, can_update: true, run: null };
const alertsAnswer = { enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: second(at(-0.05)), last_delivery: null, revision: 2 };

// The Backups page's list as lastBackups (backup_websites.go) sends it: a
// website with a hosting account (not a partly deleted one), its state and
// created_at, failed first, then never, then succeeded, each by domain. A
// failed one carries the plain reason, next step and Technical details.
const lastBackupsOf = (all, older) => {
  const rank = { failed: 0, never: 1, succeeded: 2 };
  return Object.values(all).filter((s) => s.state !== "partly_deleted").map((s) => {
    const last = s.last_backup;
    const entry = last
      ? { account_id: s.account_id, domain: s.domain, state: s.state, created_at: s.created_at, status: last.status, finished_at: last.finished_at, actor: last.actor,
        reason: last.status === "failed" ? last.message : "", next: last.status === "failed" ? "Check the storage server's address, user and host key on this page, and that this server's backup key is installed for that user, then back up the website again." : "",
        technical: last.status === "failed" ? `step: ${last.step}\n${last.detail}` : "" }
      : { account_id: s.account_id, domain: s.domain, state: s.state, created_at: s.created_at, status: "never", finished_at: null, actor: "", reason: "", next: "", technical: "" };
    // An older server (before state and created_at) sent neither.
    return older === true ? without(without(entry, "state"), "created_at") : entry;
  }).concat(older === "unknown" ? [{ account_id: UNSURE, domain: "unsure.example.com", state: "pending", created_at: second(at(-24 * 30)), status: "failed", finished_at: second(at(-10)), actor: "scheduler", reason: "The storage server refused the connection.", next: "Check the storage server.", technical: "step: upload" }] : []).sort((a, b) => rank[a.status] - rank[b.status] || (a.domain < b.domain ? -1 : a.domain > b.domain ? 1 : 0));
};
const storageOf = (older) => ({ ready: true, public_key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleEx sifruno-backup", configured: true,
  target: { host: "backup.example.com", port: 22, user: "sifruno", path: "/srv/backups/panel1", host_keys: [] }, password_saved: true, nightly_at: "02:30", timezone: "UTC",
  last_drill: { account_id: BAKERY, domain: "bakery.example.com", passed: true, checked_at: second(at(-20)), files: 1830, message: "" }, last_prune: null,
  websites: lastBackupsOf(sites, older), websites_error: "" });
const pointTo = { type: "A", address: "203.0.113.10" };
const detail = (s) => ({ ...s, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [], point_to: pointTo });
const backupsOf = (s) => {
  const last = s.last_backup ?? null;
  return { configured: true, ready: true, domain: s.domain, revision: s.revision, nightly_at: "02:30", timezone: "UTC", running: null, last_restore: null, last_drill: null, snapshots_error: "",
    last_backup: last, snapshots: last && last.status === "succeeded" ? [{ id: "d".repeat(64), time: last.started_at, bytes: 52 * mib, files: 1830, databases: s.kind === "wordpress" ? [`${s.username}_wp`] : [] }] : [] };
};

// ---- The stand-in server ---------------------------------------------------------
async function serve(context, w) {
  await context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    w.requests.push(`${method} ${path}`);
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, detail_, error = "") => json(status, { type: "about:blank", title: "Error", status, detail: detail_, error }, "application/problem+json");
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, adminSession);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: true, address: "https://panel.example.com:8443" });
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
      if (path === "/api/v1/websites/sites") return json(200, { sites: Object.values(sites) });
      if (path === "/api/v1/websites/jobs") return json(200, { jobs: [] });
      if (path === "/api/v1/websites/backup-storage") return json(200, storageOf(w.older));
      if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
      if (path === "/api/v1/websites/migrations/stale-keys") return json(200, { keys: [] });
      if (path === "/api/v1/session/customers") return json(200, { items: [], capacity: 500 });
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
        const s = sites[m[1]];
        if (!s) return problem(404, "That website was not found.", "website_not_found");
        const rest = m[2] ?? "";
        if (rest === "") return json(200, detail(s));
        if (rest === "/usage") return json(200, s.usage);
        if (rest === "/backups") return json(200, backupsOf(s));
        // The Settings tab's PHP settings, in the shape of the captured Go answer
        // (docs/proofs/ux-php-settings/u01-php-settings-server/answers/get-move-and-panel.json).
        if (rest === "/php-settings") return json(200, { account_id: s.account_id, editable: ["memory_limit", "upload_max_filesize", "post_max_size", "max_execution_time", "max_input_time", "max_input_vars"], memory_limit_max: "512M", revision: s.revision,
          settings: [{ locked: false, name: "max_input_vars", source: "panel", value: "3000" }, { locked: false, name: "post_max_size", source: "panel", value: "128M" }, { locked: false, name: "upload_max_filesize", source: "panel", value: "64M" }] });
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

async function open(width, older) {
  const phone = width < 768;
  const w = { older, requests: [], unanswered: [] };
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone, timezoneId, locale: "en-US" });
  await serve(context, w);
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(`pageerror: ${String(e).slice(0, 300)}`));
  page.on("console", (m) => { if (m.type() === "error" && !/Failed to load resource/.test(m.text())) errors.push(`console: ${m.text().slice(0, 300)}`); });
  page.on("requestfailed", (r) => { if (new URL(r.url()).pathname.startsWith("/api/")) errors.push(`requestfailed: ${r.url()} ${r.failure()?.errorText}`); });
  return { context, page, w, errors };
}
const settle = (page) => page.waitForTimeout(900);
const go = async (page, path) => { await page.goto(`${origin}${path}`, { waitUntil: "domcontentloaded" }); await page.locator("#page-title, h1").first().waitFor({ timeout: 15000 }).catch(() => {}); await settle(page); };
const shot = async (page, name, full = false) => { const file = `shots/${name}.png`; await page.screenshot({ path: join(outDir, file), fullPage: full }); shots.push(file); return file; };
const text = async (loc) => ((await loc.count()) ? (await loc.first().innerText()).replace(/\s+/g, " ").trim() : "");
// What is seen: the line without the links' screen-reader words (", Backups tab").
const seen = async (loc) => (await loc.count()) ? loc.first().evaluate((el) => { const c = el.cloneNode(true); c.querySelectorAll(".sr-only").forEach((n) => n.remove()); return c.textContent.replace(/\s+/g, " ").trim(); }) : "";
const links = (page, testId) => page.locator(tid(testId)).evaluateAll((as) => as.map((a) => [a.textContent, a.getAttribute("href")]));
const overflow = (page) => page.evaluate(() => ({ doc: document.documentElement.scrollWidth, body: document.body.scrollWidth, view: window.innerWidth }));
const finish = async (label, page, w, errors) => {
  const o = await overflow(page);
  check(o.doc <= o.view && o.body <= o.view, `${label}: no sideways scrolling (${o.doc}/${o.body} <= ${o.view})`);
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  check(w.unanswered.length === 0, `${label}: every request answered, none refused${w.unanswered.length ? ` (${w.unanswered.join(", ")})` : ""}`);
};
const backupsTab = (account) => `/websites/sites/${account}/backups`;
const settingsTab = (account) => `/websites/sites/${account}/settings`;

for (const width of [1440, 390]) {
  // ---- Today's server: state and created_at --------------------------------------
  {
    const label = `admin ${width} Backups page (state and created_at)`;
    say(`== ${label}`);
    const { context, page, w, errors } = await open(width, false);
    await go(page, "/server/backups");
    await page.locator(tid("last-backups")).waitFor({ timeout: 15000 });
    const facts = page.locator(tid("last-backups"));
    const tone = await facts.getAttribute("data-tone");
    const all = await seen(facts);
    const neverLine = await seen(page.locator(tid("last-backups-never")));
    const oldLine = await seen(page.locator(tid("last-backups-old")));
    const checkLine = await seen(page.locator(tid("last-backups-check")));
    const failed = await page.locator(tid("failed-backup")).evaluateAll((li) => li.map((el) => el.getAttribute("data-account-id")));
    const neverLinks = await links(page, "last-backups-never-link");
    const oldLinks = await links(page, "last-backups-old-link");
    const checkLinks = await links(page, "last-backups-check-link");
    const body = await text(page.locator("main"));
    say(`  facts (${tone}): "${all}"`);
    say(`  never: "${neverLine}" links ${JSON.stringify(neverLinks)}`);
    say(`  old: "${oldLine}" links ${JSON.stringify(oldLinks)}`);
    say(`  check: "${checkLine}" links ${JSON.stringify(checkLinks)}`);
    say(`  failed section: ${JSON.stringify(failed)}`);
    check(all.startsWith("1 failed, 2 not backed up for over 2 days, 1 not backed up yet, 2 waiting for a check, 1 succeeded, 1 new (first backup tonight)"), `${label}: the facts line counts each case once`);
    check(tone === "danger", `${label}: a failure still leads (danger)`);
    check(!body.includes("fresh.example.com"), `${label}: the website made 2 hours ago with no record is not named anywhere on the page`);
    check(neverLine === "Not backed up yet: month.example.com. Back it up from its Backups tab." && JSON.stringify(neverLinks) === JSON.stringify([["month.example.com, Backups tab", backupsTab(MONTH)]]), `${label}: the website made 30 days ago with no record is named, with its Backups tab and what to do`);
    check(oldLine === "Not backed up for over 2 days: older.example.com (5 days), paused.example.com (4 days). Back each one up from its Backups tab.", `${label}: the old line names the active and the suspended website`);
    check(JSON.stringify(oldLinks) === JSON.stringify([["older.example.com, Backups tab", backupsTab(OLDER)], ["paused.example.com, Backups tab", backupsTab(PAUSED)]]), `${label}: each old one links to its Backups tab`);
    check(!oldLine.includes("repair.example.com"), `${label}: the website that needs a check is not in the old line`);
    check(checkLine === "Waiting for a check: broken.example.com, repair.example.com. Their hosting accounts need a check, and until then the panel does not back them up. Each one's Settings tab says what to do.", `${label}: the websites that need a check are named on their own line: what happens, why, what next`);
    check(JSON.stringify(checkLinks) === JSON.stringify([["broken.example.com, Settings tab", settingsTab(BROKEN)], ["repair.example.com, Settings tab", settingsTab(REPAIR)]]), `${label}: each links to its Settings tab`);
    check(JSON.stringify(failed) === JSON.stringify([SHOP]), `${label}: the failed section names only the active website's failure (not broken.example.com, which needs a check)`);
    check(!body.includes("gone.example.com"), `${label}: the partly deleted website is not named`);
    await shot(page, `backups-${width}-state`, true);
    await facts.scrollIntoViewIfNeeded();
    await shot(page, `backups-${width}-state-facts`);
    await finish(label, page, w, errors);
    // Following a check link lands on the website's Settings tab.
    await page.locator(tid("last-backups-check-link")).nth(1).click();
    await page.waitForURL(`**${settingsTab(REPAIR)}`, { timeout: 10000 }).catch(() => {});
    await settle(page);
    const landed = new URL(page.url()).pathname;
    check(landed === settingsTab(REPAIR), `${label}: the repair.example.com link opens its Settings tab (${landed})`);
    await shot(page, `backups-${width}-followed-settings`);
    await finish(`${label}, Settings tab`, page, w, errors);
    await context.close();
  }
  // ---- An older server: no state, no created_at -----------------------------------
  {
    const label = `admin ${width} Backups page (older server)`;
    say(`== ${label}`);
    const { context, page, w, errors } = await open(width, true);
    await go(page, "/server/backups");
    await page.locator(tid("last-backups")).waitFor({ timeout: 15000 });
    const facts = page.locator(tid("last-backups"));
    const all = await seen(facts);
    const neverLine = await seen(page.locator(tid("last-backups-never")));
    const oldLine = await seen(page.locator(tid("last-backups-old")));
    const checkCount = await page.locator(tid("last-backups-check")).count();
    const failed = await page.locator(tid("failed-backup")).evaluateAll((li) => li.map((el) => el.getAttribute("data-account-id")));
    say(`  facts: "${all}"`);
    say(`  failed section: ${JSON.stringify(failed)}`);
    check(neverLine === "Not backed up yet: fresh.example.com, month.example.com. Back each one up from its Backups tab.", `${label}: without created_at every website is old enough: both named, as before`);
    check(oldLine === "Not backed up for over 2 days: older.example.com (5 days), paused.example.com (4 days), repair.example.com (4 days). Back each one up from its Backups tab.", `${label}: without state every website is taken as active: repair.example.com is in the old line, as before`);
    check(checkCount === 0, `${label}: no check line`);
    check(JSON.stringify(failed) === JSON.stringify([BROKEN, SHOP]), `${label}: both failures are in the failed section, as before`);
    check(all.startsWith("2 failed, 3 not backed up for over 2 days, 2 not backed up yet, 1 succeeded"), `${label}: the facts line, as before`);
    await facts.scrollIntoViewIfNeeded();
    await shot(page, `backups-${width}-older-server`);
    await finish(label, page, w, errors);
    await context.close();
  }
  // ---- Root's review case: a state the panel does not know (counted, not named) ----
  {
    const label = `admin ${width} Backups page (a state the panel does not know)`;
    say(`== ${label}`);
    const { context, page, w, errors } = await open(width, "unknown");
    await go(page, "/server/backups");
    await page.locator(tid("last-backups")).waitFor({ timeout: 15000 });
    const facts = page.locator(tid("last-backups"));
    const tone = await facts.getAttribute("data-tone");
    const all = await seen(facts);
    const failed = await page.locator(tid("failed-backup")).evaluateAll((li) => li.map((el) => el.getAttribute("data-account-id")));
    const body = (await page.locator("main").innerText()).replace(/\s+/g, " ");
    say(`  facts (${tone}): "${all}"`);
    check(all.includes("1 with a state the panel does not know"), `${label}: the website is counted in the facts line`);
    check(!body.includes("unsure.example.com"), `${label}: it is not named among the backups`);
    check(!failed.includes(UNSURE), `${label}: its failed last backup is not in the failed section`);
    check(tone === "danger", `${label}: the other websites' failures still lead (danger)`);
    await facts.scrollIntoViewIfNeeded();
    await shot(page, `backups-${width}-unknown-state`);
    await finish(label, page, w, errors);
    await context.close();
  }
}

await browser.close();
const failedChecks = results.filter((r) => !r.ok);
say(`\n${results.length - failedChecks.length} PASS, ${failedChecks.length} FAIL`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "results.json"), `${JSON.stringify({ origin, ran_at: now.toISOString(), timezoneId, pass: results.length - failedChecks.length, fail: failedChecks.length, results, shots }, null, 2)}\n`);
process.exit(failedChecks.length ? 1 : 0);
