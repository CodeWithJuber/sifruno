// Browser proof for unit u01-internal-api (batch ux-backup-status): the
// admin's Backups page (/server/backups) names each website whose last
// backup failed, with when, why, the next step and a link to that
// website's Backups tab; nothing extra when all is well.
//
// Stand-in API answers only: every /api/ request is answered in the browser
// with synthetic JSON. The backup storage answer has the exact shape the Go
// server sends (captured from internal/api's test of this unit:
// ux-r-capture-storage.json), with this proof's ids and domains. No panel
// server, no broker, no dev VM. Nothing here is a secret: the CSRF value is
// 43 letters "c"; names are example.com.
//
// Review fix (ux-r/fix) adds two cases: a website whose last backup
// succeeded three days ago is named and not called fine ("one-old"), and
// the server's answer when the list of websites did not come within its 5
// seconds ("list-slow", the Go constant backupWebsitesSlow; the stand-in
// holds the answer for those 5 seconds, as the server does).
//
//   NODE_PATH=/opt/node22/lib/node_modules node proof.mjs <origin> <out-dir>
import { createRequire } from "node:module";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir] = process.argv.slice(2);
if (!origin || !outDir) { console.error("usage: node proof.mjs <origin> <out-dir>"); process.exit(2); }
const shotsDir = join(outDir, "shots");
mkdirSync(shotsDir, { recursive: true });

// ---- Synthetic data --------------------------------------------------------------
const now = new Date();
const at = (hours) => new Date(now.getTime() + hours * 3600 * 1000).toISOString();
const second = (iso) => `${iso.slice(0, 19)}Z`;
const gib = 1024 ** 3, mib = 1024 ** 2;
const id = (d) => d.repeat(32);
const A = id("a"), B = id("b"), C = id("c"), D = id("d");
const month = now.toISOString().slice(0, 7);
const usage = (used, limit, traffic) => ({ disk_used_bytes: used, disk_limit_bytes: limit, traffic_month: month, traffic_bytes: traffic, traffic_complete: true });
const website = (account_id, username, domain, change = {}) => ({
  account_id, username, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 74) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: at(-24 * 36), revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: usage(Math.round(0.3 * gib), gib, Math.round(1.4 * gib)),
  aliases: [{ name: `www.${domain}`, https: "on" }], redirect_count: 0, ...change,
});
const sites = {
  [A]: website(A, "shopuser", "shop.example.com"),
  [B]: website(B, "bakery", "bakery.example.com", { kind: "php", wordpress_version: "", admin_url: "" }),
  [C]: website(C, "blog", "blog.example.com"),
  [D]: website(D, "newsite", "new.example.com", { created_at: at(-2) }),
};
const detail = (s) => ({ ...s, php_versions: ["8.2", "8.3"], php_installable: ["8.4"], redirects: [] });
const csrf = "c".repeat(43);
const adminSession = { authenticated: true, csrf_token: csrf, expires_at: at(12), username: "admin", role: "admin" };

// The last backups, in the Go answer's words (internal/api/backup_websites.go).
const failedConnect = (account_id, domain, hoursAgo) => ({ account_id, domain, status: "failed", finished_at: at(-hoursAgo), actor: "scheduler",
  reason: "The backup storage server could not be reached, so nothing was backed up.",
  next: "Check the storage server's address, user and host key on this page, and that this server's backup key is installed for that user, then back up the website again.",
  technical: "step: connect\ncheck the storage server's address, user and host key under Backups, and that this server's backup key is installed for that user\nssh: connect to host backup.example.com port 22: Connection refused" });
const failedSpace = (account_id, domain, hoursAgo) => ({ account_id, domain, status: "failed", finished_at: at(-hoursAgo), actor: "local-operator",
  reason: "There is not enough free disk space on this server, so nothing was backed up.",
  next: "Free up disk space on this server, then back up the website again.",
  technical: "step: space\nfree up disk space on the server, then try again\nThe server has less than 2.0 GiB of disk free, which must stay free for the server itself, so nothing was backed up. Free up disk space on the server, then try again." });
const succeeded = (account_id, domain, hoursAgo) => ({ account_id, domain, status: "succeeded", finished_at: at(-hoursAgo), actor: "scheduler", reason: "", next: "", technical: "" });
const never = (account_id, domain) => ({ account_id, domain, status: "never", finished_at: null, actor: "", reason: "", next: "", technical: "" });

const storageBase = { $schema: `${origin}/BackupStorage.json`, ready: true, public_key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleEx sifruno-backup", configured: true,
  target: { host: "backup.example.com", port: 22, user: "sifruno", path: "/srv/backups/panel1", host_keys: ["ssh-ed25519 AAAA"] }, password_saved: true, nightly_at: "02:30", timezone: "UTC",
  last_drill: { account_id: A, domain: "shop.example.com", passed: true, checked_at: at(-50), snapshot: "9".repeat(64), files: 1830, message: "The latest backup restored completely and matched its file list, and the checked part of the stored data was sound." },
  last_prune: { at: at(-48), passed: true, removed: 3, message: "Old backups beyond 7 daily and 4 weekly were removed." }, websites_error: "" };
const cases = {
  "one-failed": { storage: { ...storageBase, websites: [failedConnect(B, "bakery.example.com", 9.4), succeeded(C, "blog.example.com", 9.5), succeeded(A, "shop.example.com", 9.5)] }, websites: [A, B, C] },
  "two-failed": { storage: { ...storageBase, websites: [failedConnect(B, "bakery.example.com", 9.4), failedSpace(C, "blog.example.com", 1.2), never(D, "new.example.com"), succeeded(A, "shop.example.com", 9.5)] }, websites: [A, B, C, D] },
  "none-failed": { storage: { ...storageBase, websites: [succeeded(B, "bakery.example.com", 9.4), succeeded(C, "blog.example.com", 9.5), succeeded(A, "shop.example.com", 9.5)] }, websites: [A, B, C] },
  "not-set-up": { storage: { ...storageBase, configured: false, target: null, password_saved: false, last_drill: null, last_prune: null, websites: [never(B, "bakery.example.com"), never(C, "blog.example.com"), never(A, "shop.example.com")] }, websites: [A, B, C] },
  // The whole read failed, as the Go handler answers when the account service does not answer.
  "read-failed": { problem: { status: 503, title: "Service Unavailable", detail: "The server did not answer, so the panel cannot show the backups. Reload the page to try again.", errors: [{ message: "account service: dial unix /run/sifruno/hostbroker.sock: connect: connection refused" }] }, websites: [A, B, C] },
  // One website's last backup succeeded three days ago: nights were missed.
  "one-old": { storage: { ...storageBase, websites: [succeeded(B, "bakery.example.com", 9.4), succeeded(C, "blog.example.com", 9.5), succeeded(A, "shop.example.com", 72.5)] }, websites: [A, B, C] },
  // The list of websites did not come within the server's 5 seconds (internal/api/backup_websites.go).
  "list-slow": { delayMs: 5000, storage: { ...storageBase, websites: [], websites_error: "The list of websites did not come in time, likely because a change to a website is still running, so the panel cannot say which websites' last backups failed.", websites_error_technical: "account service: no list within 5s: context deadline exceeded" }, websites: [A, B, C] },
  // The storage read worked; the list of websites did not (the captured Go answer's words).
  "list-unread": { storage: { ...storageBase, websites: [], websites_error: "The hosting accounts wait for a check after an unfinished change, so the panel cannot say which websites' last backups failed.", websites_error_technical: "account service: native account recovery required; it refuses to list until it is checked: check its log (journalctl -u sifruno-broker), put it right, then reload" }, websites: [A, B, C] },
};
const snap = (d, h, bytes) => ({ id: d.repeat(64), time: at(h), bytes, files: 1830, databases: [] });
const siteBackups = (s, c) => {
  const last = c.storage?.websites?.find((w) => w.account_id === s.account_id);
  const failed = last?.status === "failed";
  return { configured: c.storage?.configured ?? true, ready: true, domain: s.domain, revision: s.revision, nightly_at: "02:30", timezone: "UTC", running: null, last_restore: null, last_drill: null, snapshots_error: "",
    last_backup: !last || last.status === "never" ? null : { kind: "backup", status: last.status, started_at: last.finished_at, finished_at: last.finished_at, actor: last.actor, message: failed ? last.reason : "The site and its databases were backed up.", ...(failed ? { step: last.technical.split("\n")[0].slice(6), detail: last.technical.split("\n").slice(1).join("\n") } : { snapshot: "e".repeat(64) }) },
    snapshots: [snap("e", -33.5, 41 * mib), snap("f", -57.5, 40 * mib)] };
};
const exportNone = { state: "none", step: "", bytes: 0, name: "", databases: [], certificate: false, has_certificate: true };
const hostContact = { name: "Example Hosting", email: "support@example.com", phone: "+1 555 0100", url: "https://help.example.com/", revision: 2 };
const alertsAnswer = { enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: second(at(-0.05)), last_delivery: null, revision: 2 };
const updates = { installed: { version: "v0.9.1", release: true }, latest: { state: "found", tag: "v0.9.1", published_at: second(at(-48)), notes_url: "https://github.com/CodeWithJuber/sifruno/releases/tag/v0.9.1", installable: true, checked_at: second(at(-1)) }, update_available: false, release_installable: false, can_update: false, run: null };
const budget = { month, cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 1200000, remaining_usd_micros: 8800000, approval_required: true, over_cap: false, reconciliation_required: false };

// ---- The stand-in server ---------------------------------------------------------
function serve(context, c, w) {
  return context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    w.requests.push(`${method} ${path}`);
    if (method !== "GET") w.posts.push(`${method} ${path}`);
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const problem = (status, detail, error = "") => json(status, { type: "about:blank", title: "Error", status, detail, error }, "application/problem+json");
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, adminSession);
    if (method === "GET") {
      if (path === "/api/v1/websites/backup-storage") {
        w.storageReads++;
        if (c.delayMs) await new Promise((resolve) => setTimeout(resolve, c.delayMs));
        return c.problem ? json(c.problem.status, c.problem, "application/problem+json") : json(200, c.storage);
      }
      if (path === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
      // The shell's server readings (the sidebar's state), as in the pattern proof.
      if (path === "/api/v1/server") return json(200, { sampled_at: now.toISOString(), os: "linux", arch: "amd64",
        collector: { name: "synthetic", version: "1", interval_seconds: 5, history_limit: 120, status: "available", reasons: [] },
        cpu: { available: true, reason: "", usage_percent: 12, logical_cores: 4, physical_cores: 2, model: "Synthetic CPU" },
        memory: { available: true, reason: "", total_bytes: 8 * gib, used_bytes: 3 * gib, available_bytes: 5 * gib, used_percent: 37.5 },
        storage: { available: true, reason: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40, disks: [{ available: true, reason: "", id: "disk-1", label: "/home", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40 }] },
        uptime: { available: true, reason: "", seconds: 864000 },
        network: { available: true, reason: "", bytes_received: 1e9, bytes_sent: 2e9, rx_bytes_per_second: 1000, tx_bytes_per_second: 2000 }, history: [] });
      if (path === "/api/v1/services") return json(200, { sampled_at: now.toISOString(), available: true, reason: "", manager: "systemd", truncated: false,
        items: [["lshttpd.service", "running"], ["mariadb.service", "running"], ["sifruno-hostbroker.service", "running"], ["crond.service", "running"], ["sshd.service", "running"]].map(([n, st]) => ({ id: n, name: n, display_name: n, status: st, start_type: "automatic" })) });
      if (path === "/api/v1/websites/sites") return json(200, { sites: c.websites.map((k) => sites[k]) });
      if (path === "/api/v1/websites/jobs") return json(200, { jobs: [] });
      if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
      if (path === "/api/v1/websites/migrations/stale-keys") return json(200, { keys: [] });
      if (path === "/api/v1/host-contact") return json(200, hostContact);
      if (path === "/api/v1/alerts") return json(200, alertsAnswer);
      if (path === "/api/v1/budget") return json(200, budget);
      if (path === "/api/v1/updates") return json(200, updates);
      if (path === "/api/v1/session/customers") return json(200, { items: [], capacity: 500 });
      const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})(\/.*)?$/.exec(path);
      if (m && sites[m[1]]) {
        const s = sites[m[1]], rest = m[2] ?? "";
        if (rest === "") return json(200, detail(s));
        if (rest === "/usage") return json(200, s.usage);
        if (rest === "/backups") { w.siteBackupReads.push(m[1]); return json(200, siteBackups(s, c)); }
        if (rest === "/backups/export") return json(200, exportNone);
      }
    }
    w.unanswered.push(`${method} ${path}`);
    return problem(404, "The stand-in has no answer for this request.", "not_found");
  });
}

// ---- The checks ------------------------------------------------------------------
const results = [];
const check = (name, ok, detail = "") => { results.push({ name, ok: Boolean(ok), ...(ok ? {} : { detail: String(detail).slice(0, 500) }) }); console.log(`${ok ? "PASS" : "FAIL"} ${name}${!ok && detail ? ` -- ${String(detail).slice(0, 500)}` : ""}`); };
const shots = [];
const browser = await chromium.launch();

async function open(name, width) {
  const phone = width < 768;
  const c = cases[name];
  const w = { requests: [], posts: [], unanswered: [], siteBackupReads: [], storageReads: 0 };
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone, timezoneId: "UTC", locale: "en-GB" });
  await serve(context, c, w);
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(`pageerror: ${String(e).slice(0, 300)}`));
  page.on("console", (m) => { if (m.type() === "error" && !/Failed to load resource/.test(m.text())) errors.push(`console: ${m.text().slice(0, 300)}`); });
  return { context, page, w, errors, c };
}
async function settle(page) {
  await page.waitForLoadState("networkidle", { timeout: 6000 }).catch(() => {});
  await page.waitForTimeout(400);
}
async function shot(page, name) {
  await page.evaluate(() => window.scrollTo(0, 0));
  await page.waitForTimeout(150);
  await page.screenshot({ path: join(shotsDir, `${name}.png`), fullPage: true });
  shots.push(`shots/${name}.png`);
  console.log(`  screenshot shots/${name}.png`);
}
const clean = (s) => (s ?? "").replace(/\s+/g, " ").trim();
const pathOf = (page) => new URL(page.url()).pathname;
async function backupsPage(name, width) {
  const o = await open(name, width);
  await o.page.goto(`${origin}/server/backups`, { waitUntil: "domcontentloaded" });
  await o.page.getByTestId("backup-storage").waitFor({ timeout: 15000 });
  await settle(o.page);
  return o;
}
// What a failed entry shows.
async function entries(page) {
  return page.getByTestId("failed-backup").evaluateAll((els) => els.map((el) => ({
    id: el.getAttribute("data-account-id"),
    domain: el.querySelector("h3")?.textContent.replace("Problem: ", "").trim(),
    when: el.querySelector('[data-testid="failed-backup-when"]')?.textContent.trim(),
    why: el.querySelector('[data-testid="failed-backup-why"]')?.textContent.trim(),
    next: el.querySelector('[data-testid="failed-backup-next"]')?.textContent.replace(/\s+/g, " ").trim(),
    href: el.querySelector('[data-testid="failed-backup-open"]')?.getAttribute("href"),
    link: el.querySelector('[data-testid="failed-backup-open"]')?.textContent.replace(/\s+/g, " ").trim(),
    technicalOpen: el.querySelector("details")?.open,
    technicalSummary: el.querySelector("details summary")?.textContent.trim(),
  })));
}
async function noOverflow(page) {
  return page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1);
}
const common = (label, o) => {
  check(`${label}: one read of the backup storage, no website's backups read, nothing changed or unanswered, no errors`,
    o.w.storageReads >= 1 && o.w.siteBackupReads.length === 0 && o.w.posts.length === 0 && o.w.unanswered.length === 0 && o.errors.length === 0,
    JSON.stringify({ storageReads: o.w.storageReads, siteBackupReads: o.w.siteBackupReads, posts: o.w.posts, unanswered: o.w.unanswered, errors: o.errors }));
};

for (const width of [1440, 390]) {
  // ---- One website failed ----
  {
    const o = await backupsPage("one-failed", width);
    const { page } = o;
    await shot(page, `one-failed-${width}`);
    const heading = clean(await page.locator("#failed-backups-heading").innerText().catch(() => ""));
    const list = await entries(page);
    console.log(`  entries: ${JSON.stringify(list)}`);
    check(`one failed ${width}: the section names one website whose last backup failed`, heading === "1 website's last backup failed" && list.length === 1 && list[0].domain === "bakery.example.com", `${heading} ${JSON.stringify(list)}`);
    check(`one failed ${width}: it says when it failed`, /^The nightly backup failed on \d{1,2} \w{3} \d{4}, \d{2}:\d{2}\.$/.test(list[0]?.when ?? ""), list[0]?.when);
    check(`one failed ${width}: it says why, in plain words`, list[0]?.why === "The backup storage server could not be reached, so nothing was backed up.", list[0]?.why);
    check(`one failed ${width}: it says what to do next`, list[0]?.next === "Next step: Check the storage server's address, user and host key on this page, and that this server's backup key is installed for that user, then back up the website again.", list[0]?.next);
    check(`one failed ${width}: its link opens that website's Backups tab`, list[0]?.href === `/websites/sites/${B}/backups` && list[0]?.link === "Open its Backups tab: bakery.example.com", `${list[0]?.href} ${list[0]?.link}`);
    check(`one failed ${width}: the step and the server's words wait under a closed Technical details`, list[0]?.technicalSummary === "Technical details" && list[0]?.technicalOpen === false);
    const why = await page.getByTestId("failed-backup-why").innerText();
    check(`one failed ${width}: the reason names no internal part`, !/restic|broker|account service|ssh:|step:/i.test(why), why);
    const fact = clean(await page.getByTestId("last-backups").innerText().catch(() => ""));
    check(`one failed ${width}: the storage's facts say "Last backups: 1 failed, 2 succeeded"`, fact === "1 failed, 2 succeeded" && (await page.getByTestId("last-backups").getAttribute("data-tone")) === "danger", fact);
    const first = await page.evaluate(() => { const main = document.querySelector('[data-testid="backup-storage"]'); return [...main.children].find((el) => el.matches('section, [role="alert"]'))?.getAttribute("data-testid"); });
    check(`one failed ${width}: the failed website comes first on the page`, first === "failed-backups", first);
    check(`one failed ${width}: nothing is wider than the screen`, await noOverflow(page));
    common(`one failed ${width}`, o);
    await o.context.close();
  }

  // ---- Two websites failed, one never backed up ----
  {
    const o = await backupsPage("two-failed", width);
    const { page } = o;
    await shot(page, `two-failed-${width}`);
    const heading = clean(await page.locator("#failed-backups-heading").innerText().catch(() => ""));
    const list = await entries(page);
    console.log(`  entries: ${JSON.stringify(list.map((e) => [e.domain, e.when, e.href]))}`);
    check(`two failed ${width}: both websites are named, by domain`, heading === "2 websites' last backups failed" && JSON.stringify(list.map((e) => e.domain)) === JSON.stringify(["bakery.example.com", "blog.example.com"]), `${heading} ${list.map((e) => e.domain)}`);
    check(`two failed ${width}: each links to its own Backups tab`, JSON.stringify(list.map((e) => e.href)) === JSON.stringify([`/websites/sites/${B}/backups`, `/websites/sites/${C}/backups`]), list.map((e) => e.href).join());
    check(`two failed ${width}: each has its own when, why and next step`, /^The nightly backup failed on /.test(list[0]?.when) && /^A backup started by an admin failed on /.test(list[1]?.when)
      && list[1]?.why === "There is not enough free disk space on this server, so nothing was backed up." && list[1]?.next === "Next step: Free up disk space on this server, then back up the website again.", JSON.stringify(list[1]));
    const fact = clean(await page.getByTestId("last-backups").innerText().catch(() => ""));
    check(`two failed ${width}: the facts say 2 failed, 1 not backed up yet, 1 succeeded, and name the website not backed up yet`, fact === "2 failed, 1 not backed up yet, 1 succeeded Not backed up yet: new.example.com.", fact);
    // Technical details open on request.
    await page.getByTestId("failed-backup").nth(1).locator("details summary").click();
    const technical = clean(await page.getByTestId("failed-backup").nth(1).locator("details").innerText());
    check(`two failed ${width}: Technical details hold the step and the server's own words`, technical.includes("step: space") && technical.includes("2.0 GiB of disk free"), technical);
    check(`two failed ${width}: nothing is wider than the screen`, await noOverflow(page));
    await shot(page, `two-failed-${width}-technical-open`);
    common(`two failed ${width}`, o);
    // The link opens the website's Backups tab, which shows the same failure.
    await page.getByTestId("failed-backup").first().getByRole("link", { name: /Open its Backups tab/ }).click();
    await page.waitForURL(`**/websites/sites/${B}/backups`, { timeout: 10000 }).catch(() => {});
    await page.getByTestId("site-backups").waitFor({ timeout: 10000 }).catch(() => {});
    await settle(page);
    const landed = pathOf(page);
    const tab = clean(await page.getByTestId("site-backups").innerText().catch(() => ""));
    check(`two failed ${width}: a click on the first entry opens bakery.example.com's Backups tab, which shows the same failure`, landed === `/websites/sites/${B}/backups` && tab.includes("Backup failed") && tab.includes("The backup storage server could not be reached"), `${landed} ${tab.slice(0, 200)}`);
    await shot(page, `two-failed-${width}-opened-bakery-backups`);
    await o.context.close();
  }

  // ---- None failed: nothing extra, one line ----
  {
    const o = await backupsPage("none-failed", width);
    const { page } = o;
    await shot(page, `none-failed-${width}`);
    check(`none failed ${width}: no failed-backups section and no entry`, (await page.getByTestId("failed-backups").count()) === 0 && (await page.getByTestId("failed-backup").count()) === 0);
    const fact = clean(await page.getByTestId("last-backups").innerText().catch(() => ""));
    check(`none failed ${width}: one line says "All 3 websites' last backups succeeded"`, fact === "All 3 websites' last backups succeeded" && (await page.getByTestId("last-backups").getAttribute("data-tone")) === "success", fact);
    check(`none failed ${width}: no problem shown`, (await page.getByTestId("last-backups-problem").count()) === 0 && (await page.getByTestId("backup-storage-problem").count()) === 0);
    check(`none failed ${width}: nothing is wider than the screen`, await noOverflow(page));
    common(`none failed ${width}`, o);
    await o.context.close();
  }

  // ---- Backup storage not set up ----
  {
    const o = await backupsPage("not-set-up", width);
    const { page } = o;
    await shot(page, `not-set-up-${width}`);
    check(`not set up ${width}: no failed-backups section and no Last backups line`, (await page.getByTestId("failed-backups").count()) === 0 && (await page.getByTestId("last-backups").count()) === 0);
    check(`not set up ${width}: the page's next step is still "Set up backup storage"`, (await page.getByTestId("set-up-storage").count()) === 1 && clean(await page.getByTestId("backup-target").innerText()) === "Not set up yet");
    check(`not set up ${width}: nothing is wider than the screen`, await noOverflow(page));
    common(`not set up ${width}`, o);
    await o.context.close();
  }

  // ---- The read itself failed ----
  {
    const o = await backupsPage("read-failed", width);
    const { page } = o;
    await page.getByTestId("backup-storage-problem").waitFor({ timeout: 10000 }).catch(() => {});
    await shot(page, `read-failed-${width}`);
    const alert = page.getByTestId("backup-storage-problem");
    const title = clean(await alert.locator('[data-slot="alert-title"]').innerText().catch(() => ""));
    const body = clean(await alert.innerText().catch(() => ""));
    console.log(`  the alert says: ${body}`);
    check(`read failed ${width}: it says what happened`, title === "The backup storage settings could not be loaded.", title);
    check(`read failed ${width}: it says why`, body.includes("The server did not answer, so the panel cannot show the backups. Reload the page to try again."), body);
    check(`read failed ${width}: it says what to do next, with Try again`, body.includes("Next step: Reload the page in a minute.") && (await alert.getByRole("button", { name: "Try again" }).count()) === 1, body);
    await alert.locator("details summary").click();
    const technical = clean(await alert.locator("details").innerText());
    check(`read failed ${width}: the request and the server's words are under Technical details`, technical.includes("GET /api/v1/websites/backup-storage returned HTTP 503") && technical.includes("connection refused"), technical);
    check(`read failed ${width}: no failed-backups section and no Last backups line`, (await page.getByTestId("failed-backups").count()) === 0 && (await page.getByTestId("last-backups").count()) === 0);
    check(`read failed ${width}: nothing is wider than the screen`, await noOverflow(page));
    await shot(page, `read-failed-${width}-technical-open`);
    check(`read failed ${width}: no website's backups read, nothing changed, no errors`, o.w.siteBackupReads.length === 0 && o.w.posts.length === 0 && o.w.unanswered.length === 0 && o.errors.length === 0, JSON.stringify({ siteBackupReads: o.w.siteBackupReads, posts: o.w.posts, unanswered: o.w.unanswered, errors: o.errors }));
    await o.context.close();
  }

  // ---- One website not backed up for over two days ----
  {
    const o = await backupsPage("one-old", width);
    const { page } = o;
    await shot(page, `one-old-${width}`);
    const fact = clean(await page.getByTestId("last-backups").innerText().catch(() => ""));
    const tone = await page.getByTestId("last-backups").getAttribute("data-tone");
    console.log(`  the facts say: ${fact} (${tone})`);
    check(`one old ${width}: a success three days old is not called fine`, tone === "warning" && !fact.includes("All 3 websites' last backups succeeded"), `${tone} ${fact}`);
    check(`one old ${width}: the facts say "1 not backed up for over 2 days, 2 succeeded" and name it with what to do`, fact === "1 not backed up for over 2 days, 2 succeeded Not backed up for over 2 days: shop.example.com (3 days). Back it up from its Backups tab.", fact);
    check(`one old ${width}: no failed-backups section`, (await page.getByTestId("failed-backups").count()) === 0);
    check(`one old ${width}: nothing is wider than the screen`, await noOverflow(page));
    common(`one old ${width}`, o);
    await o.context.close();
  }

  // ---- The list of websites did not come in time ----
  {
    const started = Date.now();
    const o = await backupsPage("list-slow", width);
    const { page } = o;
    await page.getByTestId("last-backups-problem").waitFor({ timeout: 15000 }).catch(() => {});
    const took = Date.now() - started;
    await shot(page, `list-slow-${width}`);
    const alert = page.getByTestId("last-backups-problem");
    const title = clean(await alert.locator('[data-slot="alert-title"]').innerText().catch(() => ""));
    const body = clean(await alert.innerText().catch(() => ""));
    console.log(`  after ${took} ms the alert says: ${body}`);
    check(`websites slow ${width}: after the server's 5 seconds the page says what happened, why and what to do next`, title === "The websites' last backups could not be checked."
      && body.includes("The list of websites did not come in time, likely because a change to a website is still running, so the panel cannot say which websites' last backups failed.") && body.includes("Next step: Reload the page in a minute.") && (await alert.getByRole("button", { name: "Try again" }).count()) === 1, body);
    check(`websites slow ${width}: no internal names outside Technical details`, !/account service|broker|deadline/i.test(body.replace(/Technical details.*$/, "")), body);
    await alert.locator("details summary").click();
    check(`websites slow ${width}: how long the server waited is under Technical details`, clean(await alert.locator("details").innerText()).includes("no list within 5s"));
    check(`websites slow ${width}: the storage, schedule and password still show, and the facts say Last backups: Not checked`, clean(await page.getByTestId("backup-target").innerText()).includes("backup.example.com") && (await page.getByTestId("backup-schedule").count()) === 1 && clean(await page.getByTestId("last-backups").innerText()) === "Not checked");
    check(`websites slow ${width}: nothing is wider than the screen`, await noOverflow(page));
    await shot(page, `list-slow-${width}-technical-open`);
    common(`websites slow ${width}`, o);
    await o.context.close();
  }

  // ---- The storage read worked, the websites could not be read ----
  {
    const o = await backupsPage("list-unread", width);
    const { page } = o;
    await shot(page, `list-unread-${width}`);
    const alert = page.getByTestId("last-backups-problem");
    const title = clean(await alert.locator('[data-slot="alert-title"]').innerText().catch(() => ""));
    const body = clean(await alert.innerText().catch(() => ""));
    console.log(`  the alert says: ${body}`);
    check(`websites unread ${width}: it says what happened, why and what to do next`, title === "The websites' last backups could not be checked."
      && body.includes("The hosting accounts wait for a check after an unfinished change, so the panel cannot say which websites' last backups failed.") && body.includes("Next step: Reload the page in a minute."), body);
    check(`websites unread ${width}: no internal names outside Technical details`, !/journalctl|account service|broker/i.test(body.replace(/Technical details.*$/, "")), body);
    await alert.locator("details summary").click();
    check(`websites unread ${width}: the server's words are under Technical details`, clean(await alert.locator("details").innerText()).includes("native account recovery required"));
    check(`websites unread ${width}: the storage still shows, and its facts say Last backups: Not checked`, clean(await page.getByTestId("backup-target").innerText()).includes("backup.example.com") && clean(await page.getByTestId("last-backups").innerText()) === "Not checked");
    check(`websites unread ${width}: no failed-backups section`, (await page.getByTestId("failed-backups").count()) === 0);
    check(`websites unread ${width}: nothing is wider than the screen`, await noOverflow(page));
    common(`websites unread ${width}`, o);
    await o.context.close();
  }
}
await browser.close();

const passed = results.filter((r) => r.ok).length;
console.log(`\n${passed}/${results.length} PASS, ${results.length - passed} FAIL`);
writeFileSync(join(outDir, "results.json"), JSON.stringify({ origin, ran_at: new Date().toISOString(), passed, failed: results.length - passed, results, shots }, null, 2));
process.exit(passed === results.length ? 0 : 1);
