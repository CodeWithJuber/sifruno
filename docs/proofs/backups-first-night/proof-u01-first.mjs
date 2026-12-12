// backups-first-night u01, proof: one rule for "waiting for the first
// nightly backup" versus "never backed up", from the server's
// last_nightly_started_at (internal/api/backups.go) and each website's
// nightly flag (internal/api/backup_websites.go), on the Backups page, the
// admin's Home and the website Overview (admin and customer).
//
// Worlds, at 1440 and 390 px (the server's timezone and the browser's: UTC):
// - fresh: right after backup storage is set up. last_nightly_started_at is
//   null; before (made 10 days ago), missed (made 30 hours ago) and after
//   (made after the last 02:30) have no backup. Nothing is named: all wait.
// - night: a nightly backup ended; it began at the last 02:30 (L).
//   shop has a backup from that night; after was made after L and waits;
//   before (10 days) and missed (30 hours, so before L: that night did not
//   take it) are named as never backed up.
// - older: the same websites, from a server older than the fields (no
//   last_nightly_started_at, no nightly): the 48-hour rule, so missed waits.
//
// Stand-in answers only, in the pattern of docs/proofs/backups-list-state/proof.mjs
// and docs/proofs/ux-home-followups/proof.mjs: every /api/ request is answered
// in the browser with synthetic JSON shaped like the Go handlers. No panel
// server, no broker, no dev VM. The CSRF value is 43 letters "c".
//
//   NODE_PATH=/opt/node22/lib/node_modules node proof.mjs <origin> <out-dir> <worktree>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, tree] = process.argv.slice(2);
if (!origin || !outDir || !tree) { console.error("usage: node proof.mjs <origin> <out-dir> <worktree>"); process.exit(2); }
mkdirSync(join(outDir, "shots"), { recursive: true });
const timezoneId = "UTC";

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
const hour = 3600 * 1000;
const at = (hours) => new Date(now.getTime() + hours * hour).toISOString();
const second = (iso) => `${iso.slice(0, 19)}Z`;
const gib = 1024 ** 3, mib = 1024 ** 2;
const month = now.toISOString().slice(0, 7);
// The last nightly backup began at the last 02:30 UTC (the nightly time on
// that night's date in the server's timezone, UTC here), as lastNightlyStart
// in internal/sitebackups/manager.go builds it.
const today0230 = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate(), 2, 30);
const L = today0230 <= now.getTime() ? today0230 : today0230 - 24 * hour;
const lastBegan = new Date(L).toISOString().replace(".000Z", "Z");
const afterMade = second(new Date(L + Math.max(60 * 1000, (now.getTime() - L) / 2)).toISOString());
const usage = (used, limit, traffic) => ({ disk_used_bytes: used, disk_limit_bytes: limit, traffic_month: month, traffic_bytes: traffic, traffic_complete: true });
const shopRun = { kind: "backup", status: "succeeded", started_at: second(new Date(L).toISOString()), finished_at: second(new Date(L + Math.min(60 * 1000, (now.getTime() - L) / 4)).toISOString()), actor: "scheduler", message: "The website and its databases were backed up." };

const website = (account_id, username, domain, change = {}) => ({
  account_id, username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: second(at(-24 * 36)), revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: usage(Math.round(0.42 * gib), gib, Math.round(3.4 * gib)),
  aliases: [{ name: `www.${domain}`, https: "on" }], redirect_count: 0, ...change,
});
const without = (o, key) => { const { [key]: _, ...rest } = o; return rest; };
const id = (n) => n.toString(16).padStart(32, "0");
const AFTER = id(0xa1), BEFORE = id(0xa2), MISSED = id(0xa3), SHOP = id(0xa4);
const base = {
  [AFTER]: website(AFTER, "after", "after.example.com", { created_at: afterMade }),
  [BEFORE]: website(BEFORE, "before", "before.example.com", { created_at: second(at(-24 * 10)) }),
  [MISSED]: website(MISSED, "missed", "missed.example.com", { created_at: second(at(-30)) }),
};
const worlds = {
  fresh: { sites: base, lastNightly: null },
  night: { sites: { ...base, [SHOP]: website(SHOP, "shopuser", "shop.example.com", { last_backup: shopRun }) }, lastNightly: lastBegan },
  older: { sites: { ...base, [SHOP]: website(SHOP, "shopuser", "shop.example.com", { last_backup: shopRun }) }, lastNightly: undefined },
};

const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const restricted = (who) => who.role === "customer" || Boolean(who.view_as);
const hostContact = { name: "Example Hosting", email: "support@example.com", phone: "+1 555 0100", url: "https://help.example.com/", revision: 2 };
const budget = { month, cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 1200000, remaining_usd_micros: 8800000, approval_required: true, over_cap: false, reconciliation_required: false };
const updates = { installed: { version: "v0.9.1", release: true }, latest: { state: "found", tag: "v0.9.1", published_at: second(at(-48)), notes_url: "https://example.com/releases/v0.9.1", installable: true, checked_at: second(at(-1)) }, update_available: false, release_installable: false, can_update: true, run: null };
const alertsAnswer = { enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: second(at(-0.05)), last_delivery: null, revision: 2 };

// The Backups page's list as lastBackups (backup_websites.go) sends it:
// state, nightly and created_at, failed first, then never, then succeeded,
// each by domain. A server older than the fields sends no nightly.
const lastBackupsOf = (world) => {
  const rank = { failed: 0, never: 1, succeeded: 2 };
  return Object.values(world.sites).map((s) => {
    const last = s.last_backup;
    const entry = { account_id: s.account_id, domain: s.domain, state: s.state, nightly: true, created_at: s.created_at,
      ...(last ? { status: last.status, finished_at: last.finished_at, actor: last.actor } : { status: "never", finished_at: null, actor: "" }), reason: "", next: "", technical: "" };
    return world.lastNightly === undefined ? without(entry, "nightly") : entry;
  }).sort((a, b) => rank[a.status] - rank[b.status] || (a.domain < b.domain ? -1 : a.domain > b.domain ? 1 : 0));
};
// The two answers carry last_nightly_started_at: a time, or null before any
// nightly backup has ended; an older server sends neither.
const nightlyField = (world) => world.lastNightly === undefined ? {} : { last_nightly_started_at: world.lastNightly };
const storageOf = (world) => ({ ready: true, public_key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleEx sifruno-backup", configured: true,
  target: { host: "backup.example.com", port: 22, user: "sifruno", path: "/srv/backups/panel1", host_keys: [] }, password_saved: true, nightly_at: "02:30", timezone: "UTC", ...nightlyField(world),
  last_drill: null, last_prune: null, websites: lastBackupsOf(world), websites_error: "" });
const pointTo = { type: "A", address: "203.0.113.10" };
const detail = (s) => ({ ...s, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [], point_to: pointTo });
const backupsOf = (world, s) => {
  const last = s.last_backup ?? null;
  return { configured: true, ready: true, domain: s.domain, revision: s.revision, nightly_at: "02:30", timezone: "UTC", ...nightlyField(world), running: null, last_restore: null, last_drill: null, snapshots_error: "",
    last_backup: last, snapshots: last ? [{ id: "d".repeat(64), time: last.started_at, bytes: 52 * mib, files: 1830, databases: [`${s.username}_wp`] }] : [] };
};

// ---- The stand-in server ---------------------------------------------------------
async function serve(context, w) {
  await context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    w.requests.push(`${method} ${path}`);
    if (method !== "GET" && method !== "HEAD") w.writes.push(`${method} ${path}`);
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, detail_, error = "") => json(status, { type: "about:blank", title: "Error", status, detail: detail_, error }, "application/problem+json");
    const world = worlds[w.world];
    const sites = world.sites;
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
      if (path === "/api/v1/websites/sites") return json(200, { sites: Object.values(sites) });
      if (path === "/api/v1/websites/jobs") return json(200, { jobs: [] });
      if (path === "/api/v1/websites/backup-storage") return json(200, storageOf(world));
      if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
      if (path === "/api/v1/websites/migrations/stale-keys") return json(200, { keys: [] });
      if (path === "/api/v1/session/customers") return json(200, { items: [{ username: "alice", name: "Alice Example", email: "alice@example.com", websites: Object.keys(sites), disabled: false, setup: "done", setup_expires_at: null, created_at: at(-24 * 30) }], capacity: 500 });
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
        if (rest === "/backups") return json(200, backupsOf(world, s));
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

async function open(role, width, world) {
  const phone = width < 768;
  const w = { who: role === "admin" ? adminSession : customerSession, world, requests: [], writes: [], refused: [], unanswered: [] };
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
const seen = async (loc) => (await loc.count()) ? loc.first().evaluate((el) => { const c = el.cloneNode(true); c.querySelectorAll(".sr-only").forEach((n) => n.remove()); return c.textContent.replace(/\s+/g, " ").trim(); }) : "";
const overflow = (page) => page.evaluate(() => ({ doc: document.documentElement.scrollWidth, body: document.body.scrollWidth, view: window.innerWidth }));
const finish = async (label, page, w, errors) => {
  const o = await overflow(page);
  check(o.doc <= o.view && o.body <= o.view, `${label}: no sideways scrolling (${o.doc}/${o.body} <= ${o.view})`);
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  check(w.unanswered.length === 0 && w.refused.length === 0, `${label}: every request answered, none refused${w.unanswered.length || w.refused.length ? ` (${[...w.unanswered, ...w.refused].join(", ")})` : ""}`);
  check(w.writes.length === 0, `${label}: no writes${w.writes.length ? ` (${w.writes.join(", ")})` : ""}`);
};

say(`now ${now.toISOString()}; last nightly began (night world) ${lastBegan}; after.example.com made ${afterMade}; missed.example.com made ${base[MISSED].created_at}; before.example.com made ${base[BEFORE].created_at}`);

const backupsPage = { fresh: {}, night: {}, older: {} };
for (const width of [1440, 390]) {
  // ---- The Backups page -----------------------------------------------------------
  for (const world of ["fresh", "night", "older"]) {
    const label = `admin ${width} Backups page (${world})`;
    say(`== ${label}`);
    const { context, page, w, errors } = await open("admin", width, world);
    await go(page, "/server/backups");
    await page.locator(tid("last-backups")).waitFor({ timeout: 15000 });
    const facts = page.locator(tid("last-backups"));
    const tone = await facts.getAttribute("data-tone");
    const line = await seen(facts.locator('[data-slot="status-light"], span').first());
    const all = await seen(facts);
    const never = await seen(page.locator(tid("last-backups-never")));
    const first = await seen(page.locator(tid("last-backups-first-nightly")));
    say(`  facts (${tone}): "${all}"`);
    say(`  never: "${never}"`);
    say(`  first nightly note: "${first}"`);
    backupsPage[world][width] = { tone, all, never, first };
    if (world === "fresh") {
      check(all.startsWith("3 waiting for their first nightly backup"), `${label}: the line says all three wait for their first nightly backup`);
      check(tone === "neutral", `${label}: neutral, not a warning`);
      check(never === "", `${label}: no list of websites to back up by hand`);
      check(/^No nightly backup has run since backup storage was set up\. The first one runs at .+, your time\.$/.test(first), `${label}: says the first nightly backup is still to come, and when`);
    } else if (world === "night") {
      check(all.startsWith("2 not backed up yet, 1 succeeded, 1 waiting for its first nightly backup"), `${label}: the line counts each case once`);
      check(tone === "warning", `${label}: warning (two missed a night)`);
      check(never === "Not backed up yet: before.example.com, missed.example.com. Back each one up from its Backups tab.", `${label}: before (10 days) and missed (30 hours, before the night began) are named`);
      // The restore-test picker lists every website; the last-backups facts are where websites are named.
      check(!all.includes("after.example.com"), `${label}: after.example.com (made after the night began) is not named in the last backups`);
      check(first === "", `${label}: no first-nightly note once a nightly backup has run`);
    } else {
      check(all.startsWith("1 not backed up yet, 1 succeeded, 2 waiting for their first nightly backup"), `${label}: an older server's answer keeps the 48-hour rule`);
      check(never === "Not backed up yet: before.example.com. Back it up from its Backups tab.", `${label}: only the website made 10 days ago is named; missed (30 hours) waits under the 48-hour rule`);
      check(first === "", `${label}: no first-nightly note without the field`);
    }
    void line;
    await shot(page, `backups-${width}-${world}`, true);
    await finish(label, page, w, errors);
    await context.close();
  }
  // ---- The admin's Home -----------------------------------------------------------
  for (const world of ["fresh", "night", "older"]) {
    const label = `admin ${width} Home (${world})`;
    say(`== ${label}`);
    const { context, page, w, errors } = await open("admin", width, world);
    await go(page, "/");
    await page.locator(tid("attention")).first().waitFor({ timeout: 15000 }).catch(() => {});
    await settle(page);
    const item = page.locator(tid("attention-backup-never"));
    const itemText = await seen(item);
    const attention = await page.locator('[data-testid^="attention-"]').evaluateAll((li) => li.map((el) => el.getAttribute("data-testid")).filter((t) => t !== "attention-action"));
    say(`  attention: ${JSON.stringify(attention)}`);
    say(`  backup-never: "${itemText}"`);
    if (world === "fresh") check(itemText === "", `${label}: no website is named for having no backup right after storage is set up`);
    else if (world === "night") check(/2 websites have no backup yet/.test(itemText) && /before\.example\.com and missed\.example\.com/.test(itemText) && !itemText.includes("after.example.com"), `${label}: names before and missed, as the Backups page does, not after`);
    else check(/before\.example\.com: no backup yet/.test(itemText) && !itemText.includes("missed.example.com"), `${label}: an older server's answer: the 48-hour rule, only before is named`);
    await shot(page, `home-admin-${width}-${world}`, true);
    await finish(label, page, w, errors);
    await context.close();
  }
  // ---- The website Overview, admin and customer --------------------------------------
  const overviews = [
    ["fresh", BEFORE, "neutral", false],
    ["night", AFTER, "neutral", false],
    ["night", BEFORE, "attention", true],
    ["night", MISSED, "attention", true],
    ["older", MISSED, "neutral", false],
    ["older", BEFORE, "attention", true],
  ];
  for (const role of ["admin", "customer"]) {
    for (const [world, account, lightTone, line] of overviews) {
      const s = worlds[world].sites[account];
      const label = `${role} ${width} Overview of ${s.domain} (${world})`;
      say(`== ${label}`);
      const { context, page, w, errors } = await open(role, width, world);
      await go(page, `/websites/sites/${account}`);
      await page.locator(tid("website-backup")).waitFor({ timeout: 15000 });
      await page.locator(tid("website-overview")).waitFor({ timeout: 15000 }).catch(() => {});
      await settle(page);
      const light = page.locator(`${tid("website-backup")} [data-tone]`).first();
      const tone = await light.getAttribute("data-tone");
      const lightText = await text(page.locator(tid("website-backup")));
      const backupLine = page.locator(`${tid("health-line")}[data-check="backups"]`);
      const lineText = await text(backupLine);
      say(`  backup light (${tone}): "${lightText}"`);
      say(`  needs-a-look backup line: "${lineText}"`);
      check(tone === lightTone, `${label}: the backup light is ${lightTone}`);
      if (lightTone === "neutral") check(/^First backup at the next nightly backup 02:30 server time$/.test(lightText), `${label}: the light says when the first backup comes`);
      else check(lightText === "No backup yet", `${label}: the light says no backup yet`);
      check((await backupLine.count() > 0) === line, `${label}: the backup ${line ? "is" : "is not"} in "needs a look"`);
      if (line) {
        check(lineText.includes("No backup yet. Backups run every night at 02:30."), `${label}: the line says what is wrong`);
        if (role === "customer") check(lineText.includes("Only Example Hosting (your host) can run a backup now"), `${label}: a customer is told who can act`);
        else check((await text(backupLine.locator(tid("health-fix")))).startsWith("Open Backups"), `${label}: an admin gets its Backups tab`);
      }
      await shot(page, `overview-${role}-${width}-${world}-${s.username}`);
      await finish(label, page, w, errors);
      await context.close();
    }
  }
  // ---- A customer's Home: reads only the Websites list (no last nightly) ------------
  {
    const label = `customer ${width} Home (night)`;
    say(`== ${label}`);
    const { context, page, w, errors } = await open("customer", width, "night");
    await go(page, "/");
    await page.locator(tid("customer-attention")).first().waitFor({ timeout: 15000 }).catch(() => {});
    await settle(page);
    const named = await page.locator('[data-testid^="customer-attention-backup-"]').evaluateAll((li) => li.map((el) => el.textContent.replace(/\s+/g, " ").trim().replace(/^(Problem|Warning): /, "")));
    say(`  backup items: ${JSON.stringify(named)}`);
    check(named.some((t) => t?.startsWith("before.example.com")), `${label}: before.example.com is named`);
    check(!named.some((t) => t?.startsWith("after.example.com")), `${label}: after.example.com is not named`);
    // Recorded, not hidden: the customer's Home has no last nightly backup's
    // time (the Websites list does not carry it), so missed.example.com
    // (30 hours) waits by the 48-hour rule there, while its Overview names it.
    say(`  NOTE missed.example.com on a customer's Home: ${named.some((t) => t?.startsWith("missed.example.com")) ? "named" : "not named (48-hour rule: the Websites list carries no last nightly time)"}`);
    await shot(page, `home-customer-${width}-night`, true);
    await finish(label, page, w, errors);
    await context.close();
  }
}

await browser.close();
const failedChecks = results.filter((r) => !r.ok);
say(`\n${results.length - failedChecks.length} PASS, ${failedChecks.length} FAIL`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "results.json"), `${JSON.stringify({ origin, ran_at: now.toISOString(), timezoneId, last_nightly_started_at: lastBegan, pass: results.length - failedChecks.length, fail: failedChecks.length, results, shots }, null, 2)}\n`);
process.exit(failedChecks.length ? 1 : 0);
