// Batch aj (cert-off-followups), proof in a browser, with checks for the
// review's findings (F1-F8, F11, F12).
//
// The websites' answers are the Go handlers' own (answers.json, from
// capture_test.go.txt laid over internal/api with go test -overlay; see
// README.md):
// the Websites list and each website's read, for an admin and a customer
// session, on a server with a certificate manager ("on") and on one
// installed without --acme-email ("off"). Every other /api/ request
// (session, server, backups, usage, host contact) is a synthetic stand-in.
// No panel server, no broker, no dev VM. Nothing here is a secret: the CSRF
// value is 43 letters "c"; names are example names.
//
// Websites: covered.example (alias www.covered.example, a certificate
// covering both that ends in 10 days: every alias covered, so no alias says
// "off"), bare.example (no alias, no certificate), ended.example (no alias,
// a certificate that ended 3 days ago), folder.example (public_html
// changed, a certificate valid 70 days), folderend.example (public_html
// changed and a certificate that ends in 10 days).
//
//   NODE_PATH=/opt/node22/lib/node_modules node proof.mjs <origin> <out-dir> <worktree> <answers.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, tree, answersPath] = process.argv.slice(2);
if (!origin || !outDir || !tree || !answersPath) { console.error("usage: node proof.mjs <origin> <out-dir> <worktree> <answers.json>"); process.exit(2); }
mkdirSync(join(outDir, "shots"), { recursive: true });
const answers = JSON.parse(readFileSync(answersPath, "utf8"));
const body = (key) => { const a = answers[key]; if (!a) throw new Error(`no answer ${key}`); return a.body; };

// ---- The server's customer table (as the worktree has it) -------------------
const table = JSON.parse(readFileSync(join(tree, "web/src/lib/customer-routes.json"), "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((r) => customerMay(table[r]));
const patterns = Object.keys(table).filter((k) => k.includes(" ")).map((k) => {
  const [method, path] = k.split(" ");
  return { key: k, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Stand-ins ----------------------------------------------------------------
const now = new Date();
const at = (hours) => new Date(now.getTime() + hours * 3600 * 1000).toISOString();
const second = (iso) => `${iso.slice(0, 19)}Z`;
const gib = 1024 ** 3;
const month = now.toISOString().slice(0, 7);
const csrf = "c".repeat(43);
const session = (change) => ({ authenticated: true, csrf_token: csrf, expires_at: at(12), ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "bakery", role: "customer", routes: customerRoutes });
const restricted = (who) => who.role === "customer";
const hostContact = { name: "Example Hosting", email: "support@example.com", phone: "+1 555 0100", url: "https://help.example.com/", revision: 2 };
const host = "Example Hosting (your host)";
const storage = { ready: true, public_key: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleExampleExampleExampleExampleEx sifruno-backup", configured: true,
  target: { host: "backup.example.com", port: 22, user: "sifruno", path: "/srv/backups/panel1", host_keys: [] }, password_saved: true, nightly_at: "02:30", timezone: "UTC",
  last_drill: null, last_prune: null, websites: [], websites_error: "" };
const usage = { disk_used_bytes: Math.round(0.4 * gib), disk_limit_bytes: gib, traffic_month: month, traffic_bytes: gib, traffic_complete: true };
const ids = (world) => Object.fromEntries(["covered.example", "bare.example", "ended.example", "folder.example", "folderend.example", "example.com"].map((d) => [d, body(`${world}_id_${d}`)]));

async function serve(context, w) {
  await context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    w.requests.push(`${method} ${path}`);
    const json = (status, b, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(b) });
    const problem = (status, detail, error = "") => json(status, { type: "about:blank", title: "Error", status, detail, error }, "application/problem+json");
    const who = w.who.role === "customer" ? "customer" : "admin";
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, w.passkey ?? { available: true, address: "https://panel.example.com:8443" });
    if (restricted(w.who) && !customerMay(name ? table[name] : undefined)) { w.refused.push(`${method} ${path}`); return problem(403, "Your login cannot use this part of the panel.", "customer_not_allowed"); }
    if (method === "GET") {
      // The Go handlers' own answers.
      if (path === "/api/v1/websites/sites") { w.go.push(path); return json(200, body(`${w.world}_list_${who}`)); }
      const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})(\/.*)?$/.exec(path);
      if (m) {
        const domain = Object.entries(ids(w.world)).find(([, v]) => v === m[1])?.[0];
        const rest = m[2] ?? "";
        if (rest === "" && domain && answers[`${w.world}_read_${who}_${domain}`]) { w.go.push(path); return json(200, body(`${w.world}_read_${who}_${domain}`)); }
        if (rest === "/usage") return json(200, usage);
        if (rest === "/backups") return json(200, { configured: true, ready: true, domain, revision: 1, nightly_at: "02:30", timezone: "UTC", running: null, last_restore: null, last_drill: null, snapshots_error: "", last_backup: null, snapshots: [] });
        if (rest === "/dns-check") return json(200, { checked_at: second(at(0)), names: [{ name: domain, state: "points_here", addresses: ["203.0.113.10"] }] });
      }
      if (path === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
      if (path === "/api/v1/server") return json(200, { sampled_at: now.toISOString(), os: "linux", arch: "amd64",
        collector: { name: "synthetic", version: "1", interval_seconds: 5, history_limit: 120, status: "available", reasons: [] },
        cpu: { available: true, reason: "", usage_percent: 12, logical_cores: 4, physical_cores: 2, model: "Synthetic CPU" },
        memory: { available: true, reason: "", total_bytes: 8 * gib, used_bytes: 3 * gib, available_bytes: 5 * gib, used_percent: 37.5 },
        storage: { available: true, reason: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40, disks: [{ available: true, reason: "", id: "disk-1", label: "/home", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40 }] },
        uptime: { available: true, reason: "", seconds: 864000 },
        network: { available: true, reason: "", bytes_received: 1e9, bytes_sent: 2e9, rx_bytes_per_second: 1000, tx_bytes_per_second: 2000 }, history: [] });
      if (path === "/api/v1/services") return json(200, { sampled_at: now.toISOString(), available: true, reason: "", manager: "systemd", truncated: false, items: [] });
      if (path === "/api/v1/websites/jobs") return json(200, { jobs: [] });
      if (path === "/api/v1/websites/backup-storage") return json(200, storage);
      if (path === "/api/v1/websites/php-versions") return json(200, { version: "8.3", installed: ["8.2", "8.3"], installable: ["8.4"] });
      if (path === "/api/v1/websites/migrations/stale-keys") return json(200, { keys: [] });
      if (path === "/api/v1/session/customers") return json(200, { items: [{ username: "bakery", name: "Bakery", email: "bakery@example.com", websites: [], disabled: false, setup: "done", setup_expires_at: null, created_at: at(-24 * 30) }], capacity: 500 });
      if (path === "/api/v1/session/tokens") return json(200, { items: [], capacity: 32 });
      if (path === "/api/v1/host-contact") return json(200, hostContact);
      if (path === "/api/v1/alerts") return json(200, { enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: second(at(-0.05)), last_delivery: null, revision: 2 });
      if (path === "/api/v1/budget") return json(200, { month, cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 0, remaining_usd_micros: 10000000, approval_required: true, over_cap: false, reconciliation_required: false });
      if (path === "/api/v1/updates") return json(200, { installed: { version: "v0.9.1", release: true }, latest: { state: "found", tag: "v0.9.1", published_at: second(at(-48)), notes_url: "https://example.com/releases/v0.9.1", installable: true, checked_at: second(at(-1)) }, update_available: false, release_installable: false, can_update: true, run: null });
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
const transcript = [], results = [], shots = [];
const say = (line) => { console.log(line); transcript.push(line); };
const check = (ok, what) => { results.push({ ok: Boolean(ok), what }); say(`${ok ? "PASS" : "FAIL"} ${what}`); };
async function open(role, width, world, dir = "ltr", extra = {}) {
  const phone = width < 768;
  const w = { who: role === "admin" ? adminSession : customerSession, world, requests: [], refused: [], unanswered: [], go: [], ...extra };
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone, timezoneId: "UTC", locale: "en-US" });
  await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin });
  await serve(context, w);
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(`pageerror: ${String(e).slice(0, 300)}`));
  page.on("console", (m) => { if (m.type() === "error" && !/Failed to load resource/.test(m.text())) errors.push(`console: ${m.text().slice(0, 300)}`); });
  return { context, page, w, errors, dir };
}
const go = async (page, path, dir) => {
  await page.goto(`${origin}${path}`, { waitUntil: "domcontentloaded" });
  await page.locator("#page-title, h1").first().waitFor({ timeout: 15000 }).catch(() => {});
  if (dir === "rtl") await page.evaluate(() => { document.documentElement.dir = "rtl"; document.documentElement.lang = "ar"; });
  await page.waitForTimeout(900);
};
const shot = async (page, name, full = false) => { const file = `shots/${name}.png`; await page.screenshot({ path: join(outDir, file), fullPage: full }); shots.push(file); };
const text = async (loc) => ((await loc.count()) ? (await loc.first().innerText()).replace(/\s+/g, " ").trim() : "");
const textContent = async (loc) => ((await loc.count()) ? (await loc.first().textContent()).replace(/\s+/g, " ").trim() : "");
const finish = async (label, page, w, errors) => {
  const o = await page.evaluate(() => ({ doc: document.documentElement.scrollWidth, body: document.body.scrollWidth, view: window.innerWidth }));
  check(o.doc <= o.view && o.body <= o.view, `${label}: no horizontal overflow (${o.doc}/${o.body} <= ${o.view})`);
  check(errors.length === 0, `${label}: no page errors${errors.length ? ` (${errors.join(" | ")})` : ""}`);
  check(w.refused.length === 0 && w.unanswered.length === 0, `${label}: every request answered, none refused${w.refused.length || w.unanswered.length ? ` (${[...w.refused, ...w.unanswered].join(", ")})` : ""}`);
  check(w.go.length > 0, `${label}: the websites came from the Go handlers' answers (${w.go.length} reads)`);
};
async function item(page, testId) {
  const li = page.locator(tid(testId));
  if (!(await li.count())) return undefined;
  const title = (await text(li.locator("h3"))).replace(/^(Problem|Warning): /, "");
  const all = await text(li);
  const a = li.locator("a");
  const link = (await a.count()) ? { label: await text(a), href: await a.first().getAttribute("href") } : undefined;
  return { title, all, link };
}
const show = (k, v) => say(`  ${k}: ${v ? `"${v.title}" | "${v.all}" | [${v.link?.label} -> ${v.link?.href}]` : "absent"}`);

// The words the fixes say.
const server = "this server", customerServer = "your website's server";
const offNone = (here) => `Certificates are not set up on ${here}, so the panel cannot get one.`;
const offCause = (here) => `Certificates are not set up on ${here}, so the panel cannot renew it.`;
const hostOff = `Only ${host} can set up certificates on your website's server.`;
const certAfter = "On the server, run the installer again with the options it was installed with, adding an email address for certificates:";
const rerun = (option) => `sudo bash /usr/local/lib/sifruno/bin/get.sh --version RELEASE -- OPTIONS ${option}`;
const certCommand = rerun("--acme-email YOUR-ADDRESS");
const ipCommand = rerun("--public-ip PUBLIC-IP");
const nameCommand = rerun("--panel-host PANEL-NAME --acme-email YOUR-ADDRESS");
const fillStart = "RELEASE: the release this server runs, as Updates shows it, such as v1.3.0. OPTIONS: the options it was installed with, or nothing if there were none. sudo cat /etc/sifruno/install-options shows them, one key=value line each:";
const yourAddress = "YOUR-ADDRESS: an email address you read, at a domain you own. Let's Encrypt refuses addresses at example.com.";
const folderBack = "If it was only renamed or moved, put it back in Files: move it to the home folder if it is inside another folder, then rename it to public_html.";
const folderHost = `Only ${host} can make the website use public_html as it is now.`;
const folderCause = "The website's folder, public_html, was renamed, replaced or removed, or its permissions changed, so the website may not load.";
const folderRetry = "Then the panel tries again by itself, within a week.";
const adminWords = /install\.sh|get\.sh|as root|RELEASE|this server/;

// A command in a block of its own (components/command-line.tsx): its
// text, left to right in any page direction, not translated, no word split
// across lines, inside its block, with a Copy button.
async function commandBlock(page, testId, want, label) {
  const code = page.locator(tid(testId));
  if (!(await code.count())) { check(false, `${label}: the command block ${testId} is there`); return; }
  await code.first().scrollIntoViewIfNeeded().catch(() => {});
  const info = await code.first().evaluate((el) => {
    const words = [...el.querySelectorAll("span")];
    const line = parseFloat(getComputedStyle(el).lineHeight) || 16;
    return {
      text: el.textContent, tag: el.tagName, dir: el.getAttribute("dir"), computedDir: getComputedStyle(el).direction, translate: el.getAttribute("translate"),
      split: words.filter((s) => s.getBoundingClientRect().height > line * 1.5).map((s) => s.textContent),
      overflow: el.scrollWidth > el.clientWidth + 1, lines: new Set(words.map((s) => Math.round(s.getBoundingClientRect().top))).size,
    };
  });
  say(`  command ${testId}: "${info.text}" (${info.lines} line(s), dir ${info.computedDir})`);
  check(info.text === want, `${label}: the command is "${want}"`);
  check(info.tag === "CODE" && info.dir === "ltr" && info.computedDir === "ltr" && info.translate === "no", `${label}: a code block, left to right, not translated`);
  check(info.split.length === 0 && !info.overflow, `${label}: no word of the command is split across lines, and it stays in its block${info.split.length ? ` (split: ${info.split.join(" ")})` : ""}`);
  check(await page.locator(tid(`${testId}-copy`)).count() === 1, `${label}: a Copy command button beside it`);
}
async function copies(page, testId, want, label) {
  await page.locator(tid(`${testId}-copy`)).first().click();
  await page.waitForTimeout(300);
  const got = await page.evaluate(() => navigator.clipboard.readText()).catch((e) => `error: ${e}`);
  const status = await text(page.locator(tid(`${testId}-copy`)).locator("xpath=following-sibling::*[@role='status']"));
  check(got === want && status === "Copied", `${label}: Copy command puts the whole command on the clipboard ("${got}"), and says "${status}"`);
}

// ---- Home ------------------------------------------------------------------------
for (const [width, dir] of [[1440, "ltr"], [390, "ltr"], [1440, "rtl"]]) for (const world of ["off", "on"]) {
  const I = ids(world);
  const sfx = `${width}${dir === "rtl" ? "-rtl" : ""}-${world}`;
  // Admin.
  {
    const label = `admin ${width}${dir === "rtl" ? " rtl" : ""} Home (certificates ${world === "on" ? "set up" : "not set up"})`;
    say(`== ${label}`);
    const { context, page, w, errors } = await open("admin", width, world, dir);
    await go(page, "/", dir);
    await page.locator(tid("attention")).waitFor({ timeout: 15000 }).catch(() => {});
    const none = await item(page, "attention-no-certificate");
    const covered = await item(page, `attention-cert-${I["covered.example"]}`);
    const ended = await item(page, `attention-cert-${I["ended.example"]}`);
    for (const [k, v] of Object.entries({ none, covered, ended })) show(k, v);
    check(none?.title === "bare.example has no certificate" && none.link?.label === "Open Domains and SSL" && none.link.href === `/websites/sites/${I["bare.example"]}/domains`, `${label}: bare.example has no certificate, with Domains and SSL`);
    // F2: Get started's Always use HTTPS.
    const step = page.locator(tid("get-started-always-https"));
    const stepState = (await step.count()) ? await step.getAttribute("data-state") : "absent";
    const stepStatus = (await text(page.locator(tid("get-started-always-https-status")))).replace(/^(Done|To do|Waiting|Unknown|[A-Za-z ]+): /, "");
    const stepTo = await page.locator(tid("get-started-always-https-action")).getAttribute("href").catch(() => null);
    say(`  Get started always-https: ${stepState}: "${stepStatus}" [-> ${stepTo}]`);
    if (world === "off") {
      const detail = await text(page.locator(`${tid("attention-no-certificate")} .text-muted-foreground`).first());
      check(detail === offNone(server) && !/comes once the domain points here/.test(none?.all ?? ""), `${label}: F1 no certificate: why ("${detail}"), no promise`);
      check(await text(page.locator(tid("attention-no-certificate-install-after"))) === certAfter, `${label}: F1/F5 the installer's step: run it again with the options it was installed with`);
      await commandBlock(page, "attention-no-certificate-install-command", certCommand, `${label}: F1/F4/F12 Home`);
      const fill = await text(page.locator(tid("attention-no-certificate-install-fill")));
      check(fill.startsWith(fillStart) && fill.includes("firewall=no is --no-firewall") && fill.endsWith(yourAddress), `${label}: F5 what each capitalised word is, what install-options holds, an address at a domain you own`);
      check(covered?.all.includes(offCause(server)) && !/most common cause/.test(covered.all), `${label}: covered.example (every alias covered): not renewed because certificates are not set up`);
      check(ended?.title === "ended.example: certificate expired" && ended.all.includes(offCause(server)), `${label}: ended.example: expired, and why`);
      check(stepState === "todo" && /^\d+ websites send visitors to https:\/\/\. 1 website has no certificate\. Certificates are not set up on this server, so the panel cannot get one\.$/.test(stepStatus) && stepTo === `/websites/sites/${I["bare.example"]}/domains`,
        `${label}: F2 Get started's Always use HTTPS is to do, says no certificate comes, and opens bare.example's Domains and SSL`);
      check(!/once its certificate comes|by itself/.test(stepStatus), `${label}: F2 Get started promises no certificate`);
    } else {
      check(none?.all.includes("It comes once the domain points here.") && !/not set up/.test(none.all) && !(await page.locator(tid("attention-no-certificate-install")).count()), `${label}: no certificate: it comes once the domain points here; no installer`);
      check(covered?.all.includes("The most common cause is that covered.example no longer points at this server.") && !/not set up/.test(covered.all), `${label}: covered.example: the DNS cause`);
      check(ended?.title === "ended.example: certificate expired" && !/not set up/.test(ended.all), `${label}: ended.example: expired, nothing about set up`);
      check(stepState === "done" && /1 website follows once its certificate comes\.$/.test(stepStatus), `${label}: F2 with certificates set up, Get started is as before`);
    }
    const all = await text(page.locator("main"));
    check(!/\.\/install\.sh|as root|you@example\.com|--panel-host panel\.example\.com/.test(all), `${label}: F1/F4/F8 no ./install.sh, "as root", you@example.com or --panel-host panel.example.com anywhere`);
    await shot(page, `home-admin-${sfx}`, true);
    await finish(label, page, w, errors);
    await context.close();
  }
  // Customer.
  {
    const label = `customer ${width}${dir === "rtl" ? " rtl" : ""} Home (certificates ${world === "on" ? "set up" : "not set up"})`;
    say(`== ${label}`);
    const { context, page, w, errors } = await open("customer", width, world, dir);
    await go(page, "/", dir);
    await page.locator(tid("customer-attention")).waitFor({ timeout: 15000 }).catch(() => {});
    const bare = await item(page, `customer-attention-cert-${I["bare.example"]}`);
    const covered = await item(page, `customer-attention-cert-${I["covered.example"]}`);
    const ended = await item(page, `customer-attention-cert-${I["ended.example"]}`);
    const folder = await item(page, `customer-attention-folder-${I["folder.example"]}`);
    const folderend = await item(page, `customer-attention-cert-${I["folderend.example"]}`);
    for (const [k, v] of Object.entries({ bare, covered, ended, folder, folderend })) show(k, v);
    const contact = `Contact ${host}. ${hostOff}`;
    if (world === "off") {
      check(bare?.title === "bare.example has no certificate" && bare.all.includes(offNone(customerServer)) && bare.all.includes(contact) && !bare.link && !/comes by itself|within a day/.test(bare.all), `${label}: bare.example: not set up on its server; only its host can; no link, no promise`);
      check(covered?.all.includes(offCause(customerServer)) && !covered.link, `${label}: covered.example (every alias covered): not renewed because certificates are not set up`);
      check(ended?.all.includes(offCause(customerServer)) && ended.all.includes(contact) && !/every few hours/.test(ended.all) && !ended.link, `${label}: ended.example: expired, why, and only its host can`);
      check(folderend?.all.includes(offCause(customerServer)) && !folderend.link, `${label}: folderend.example: certificates not set up is the cause first`);
    } else {
      check(bare?.all.includes("Point bare.example at your website with the DNS record shown in Domains and SSL.") && bare.link?.href === `/websites/sites/${I["bare.example"]}/domains`, `${label}: bare.example: point the domain, with Domains and SSL`);
      check(covered?.all.includes("The most common cause is that covered.example no longer points at your website.") && !/not set up/.test(covered.all), `${label}: covered.example: the DNS cause`);
      check(ended && /every few hours/.test(ended.all) && !/not set up/.test(ended.all), `${label}: ended.example: expired, a new one is asked for`);
      check(folderend?.all.includes(`Next step: ${folderBack.replace(/^I/, "i")} Otherwise, contact ${host} before then, and tell them the website's folder, public_html, was changed. ${folderRetry}`)
        && folderend.link?.label === "Open Files" && folderend.link.href === `/websites/sites/${I["folderend.example"]}/files`,
        `${label}: F6/F7 folderend.example's certificate: the folder's own step, with Files, then the host for the rest`);
    }
    check(folder?.all.includes(`${folderBack} ${folderHost}`) && folder.link?.label === "Open Files" && folder.link.href === `/websites/sites/${I["folder.example"]}/files`, `${label}: F7 folder.example: put it back in Files (move, then rename); only the host can use the folder as it is now; Open Files`);
    const all = await text(page.locator(tid("customer-attention")));
    check(!adminWords.test(all) && !/Settings/.test(all), `${label}: F11 no admin's words (installer, Settings, "this server")`);
    await shot(page, `home-customer-${sfx}`, true);
    await finish(label, page, w, errors);
    await context.close();
  }
}

// ---- Get started's "Give the panel its own address": the installer's step (F8) ----
for (const [width, dir] of [[1440, "ltr"], [390, "ltr"], [390, "rtl"]]) {
  const label = `admin ${width}${dir === "rtl" ? " rtl" : ""} Get started, panel without a name`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open("admin", width, "on", dir, { passkey: { available: false, detail: "no name" } });
  await go(page, "/", dir);
  await page.locator(tid("get-started-panel-address-action")).click();
  await page.waitForTimeout(300);
  const how = await text(page.locator(tid("get-started-panel-address")).locator("ol"));
  say(`  how: "${how}"`);
  check(await text(page.locator(tid("get-started-panel-address-how-1-after"))) === "On the server, run the installer again with the options it was installed with, adding the panel's name and an email address for its certificate:", `${label}: F8 the installer again, with the options it was installed with`);
  await commandBlock(page, "get-started-panel-address-how-1-command", nameCommand, `${label}: F8 Get started`);
  const fill = await text(page.locator(tid("get-started-panel-address-how-1-fill")));
  check(fill.startsWith(fillStart) && fill.includes("PANEL-NAME: the name you chose.") && fill.endsWith(yourAddress), `${label}: F8 what to put in place of RELEASE, OPTIONS, PANEL-NAME and YOUR-ADDRESS`);
  check(!/\.\/install\.sh|you@example\.com|as root/.test(how), `${label}: F8 no ./install.sh, no you@example.com`);
  if (width === 1440) await copies(page, "get-started-panel-address-how-1-command", nameCommand, label);
  await page.locator(tid("get-started-panel-address")).scrollIntoViewIfNeeded();
  await shot(page, `get-started-name-${width}${dir === "rtl" ? "-rtl" : ""}`);
  await finish(label, page, w, errors);
  await context.close();
}

// ---- The website's Overview --------------------------------------------------------
for (const [width, dir] of [[1440, "ltr"], [390, "ltr"], [390, "rtl"]]) for (const role of ["admin", "customer"]) for (const world of ["off", "on"]) {
  const I = ids(world);
  for (const domain of ["bare.example", "covered.example", "ended.example", "folder.example", "folderend.example"]) {
    const label = `${role} ${width}${dir === "rtl" ? " rtl" : ""} Overview ${domain} (certificates ${world === "on" ? "set up" : "not set up"})`;
    if (dir === "rtl" && !(domain === "bare.example" || domain === "folderend.example")) continue;
    const site = I[domain];
    const { context, page, w, errors } = await open(role, width, world, dir);
    await go(page, `/websites/sites/${site}`, dir);
    await page.locator(tid("health-line")).first().waitFor({ timeout: 15000 }).catch(() => {});
    await page.waitForTimeout(500);
    const lineOf = async (id) => {
      const line = page.locator(`${tid("health-line")}[data-check="${id}"]`);
      const state = (await line.count()) ? await line.first().getAttribute("data-state") : "absent";
      const fix = line.locator(tid("health-fix"));
      const detail = line.locator(tid("health-detail"));
      const words = (await detail.count()) ? await detail.first().evaluate((el) => { const c = el.cloneNode(true); c.querySelectorAll('[data-testid="health-host"]').forEach((n) => n.remove()); return c.textContent.replace(/\s+/g, " ").trim(); }) : "";
      return { line, state, words, host: await text(line.locator(tid("health-host"))), fixTo: (await fix.count()) ? await fix.first().getAttribute("href") : undefined };
    };
    const https = await lineOf("https");
    const serving = await lineOf("serving");
    const light = await text(page.locator(tid("website-https")));
    say(`== ${label}`);
    say(`  header certificate: "${light}"`);
    say(`  https: ${https.state} "${https.words}" [host: ${https.host}] [fix -> ${https.fixTo}]`);
    say(`  serving: ${serving.state} "${serving.words}" [host: ${serving.host}] [fix -> ${serving.fixTo}]`);
    const admin = role === "admin";
    const here = admin ? server : customerServer;
    const tab = (t) => `/websites/sites/${site}/${t}`;
    if (domain === "bare.example") {
      check(light === (world === "off" ? "No certificate" : "No certificate yet"), `${label}: F3 the header's light says "${world === "off" ? "No certificate" : "No certificate yet"}" (got "${light}")`);
      if (world === "off") {
        const want = `No certificate: visitors reach the website over http. ${offNone(here)}`;
        if (admin) check(https.state === "problem" && https.words === `${want} Set up certificates on this server; websites then get certificates by themselves.` && https.fixTo === tab("domains"), `${label}: no certificate: not set up on this server, set them up; Domains and SSL`);
        else check(https.state === "problem" && https.words === want && https.host === hostOff && https.fixTo === undefined, `${label}: F11 no certificate: not set up on your website's server; only the host can set them up`);
      } else check(https.state === "problem" && https.words === "No certificate yet: visitors reach the website over http." && https.fixTo === tab("domains"), `${label}: no certificate yet, with Domains and SSL`);
    }
    if (domain === "covered.example") {
      if (world === "off") {
        if (admin) check(https.state === "attention" && https.words.includes(`${offCause(here)} Set up certificates on this server before then. The panel then renews it by itself.`) && !/most common cause/.test(https.words), `${label}: every alias covered, still: not renewed because certificates are not set up`);
        else check(https.state === "attention" && https.words.includes(offCause(here)) && https.host === hostOff && !/most common cause/.test(https.words), `${label}: F11 every alias covered, still: not set up on your website's server; only the host can`);
      } else check(https.state === "attention" && https.words.includes("The most common cause is that covered.example no longer points at this server.") && !/not set up/.test(https.words), `${label}: the DNS cause`);
    }
    if (domain === "ended.example") {
      if (world === "off") {
        if (admin) check(https.state === "problem" && /^The certificate expired on .+\. Visitors see a security warning\. /.test(https.words) && https.words.endsWith(`${offCause(here)} Set up certificates on this server; the panel then gets a new one by itself.`) && https.fixTo === tab("domains"), `${label}: expired, and why, with the step`);
        else check(https.state === "problem" && https.words.endsWith(offCause(here)) && https.host === hostOff, `${label}: F11 expired, and why; only the host can`);
      } else check(https.state === "problem" && /^The certificate expired on .+\. Visitors see a security warning\.$/.test(https.words), `${label}: expired, as before`);
    }
    if (domain === "folder.example" || domain === "folderend.example") {
      if (admin) check(serving.state === "problem" && serving.words === "The website's folder was changed from inside the hosting account, so the website may not load." && serving.fixTo === tab("settings") && !serving.host, `${label}: Serving visitors: the folder changed, with Settings (the folder action)`);
      else check(serving.state === "problem" && serving.words === `${folderCause} ${folderBack}` && serving.host === folderHost && serving.fixTo === tab("files"), `${label}: F7 Serving visitors: put it back in Files (move, then rename); only the host can use the folder as it is now`);
    }
    if (domain === "folderend.example") {
      if (world === "on") {
        if (admin) check(https.state === "attention" && https.words.endsWith(`Fix the folder on the website's Settings tab. ${folderRetry}`) && https.fixTo === tab("settings"), `${label}: the certificate: the folder, with Settings`);
        else check(https.state === "attention" && https.words.endsWith(`${folderBack} ${folderRetry}`) && https.host === folderHost && https.fixTo === tab("files"), `${label}: F6 the certificate line gives the folder's own step, with Files, as Serving visitors does`);
      } else check(https.state === "attention" && https.words.includes(offCause(here)), `${label}: certificates not set up is the cause first`);
    }
    const whole = await text(page.locator("main"));
    if (!admin) check(!/install\.sh|get\.sh|as root|Settings tab|set up certificates on this server/.test(whole), `${label}: F11 no admin's words`);
    await (domain === "folder.example" ? serving : https).line.first().scrollIntoViewIfNeeded().catch(() => {});
    await shot(page, `overview-${role}-${width}${dir === "rtl" ? "-rtl" : ""}-${world}-${domain.split(".")[0]}`);
    await finish(label, page, w, errors);
    await context.close();
  }
}

// ---- Websites list: the Certificate column (F3) ---------------------------------------
for (const width of [1440, 390]) for (const role of ["admin", "customer"]) for (const world of ["off", "on"]) {
  const label = `${role} ${width} Websites list (certificates ${world === "on" ? "set up" : "not set up"})`;
  say(`== ${label}`);
  const { context, page, w, errors } = await open(role, width, world);
  await go(page, "/websites");
  await page.locator(tid("websites-table")).waitFor({ timeout: 15000 }).catch(() => {});
  const cell = await text(page.locator(`${tid("website-row")}[data-domain="bare.example"] ${tid("website-https")}`));
  const covered = await text(page.locator(`${tid("website-row")}[data-domain="covered.example"] ${tid("website-https")}`));
  say(`  bare.example: "${cell}"; covered.example: "${covered}"`);
  check(cell === (world === "off" ? "No certificate" : "No certificate yet"), `${label}: F3 bare.example's Certificate says "${world === "off" ? "No certificate" : "No certificate yet"}"`);
  check(/^HTTPS until /.test(covered), `${label}: a website with a certificate reads as before`);
  await page.locator(`${tid("website-row")}[data-domain="bare.example"]`).scrollIntoViewIfNeeded().catch(() => {});
  await shot(page, `websites-${role}-${width}-${world}`);
  await finish(label, page, w, errors);
  await context.close();
}

// ---- Domains and SSL ---------------------------------------------------------------
for (const [width, dir] of [[1440, "ltr"], [390, "ltr"], [390, "rtl"]]) for (const role of ["admin", "customer"]) for (const world of ["off", "on"]) {
  const I = ids(world);
  for (const domain of ["bare.example", "covered.example", "folderend.example"]) {
    if (dir === "rtl" && domain === "folderend.example" && world === "off") continue;
    const label = `${role} ${width}${dir === "rtl" ? " rtl" : ""} Domains and SSL ${domain} (certificates ${world === "on" ? "set up" : "not set up"})`;
    say(`== ${label}`);
    const { context, page, w, errors } = await open(role, width, world, dir);
    await go(page, `/websites/sites/${I[domain]}/domains`, dir);
    await page.locator(tid("point-domain")).waitFor({ timeout: 15000 }).catch(() => {});
    const admin = role === "admin";
    const blockedWords = await textContent(page.locator("#always-https-blocked"));
    const notice = page.locator(tid("certificate-not-renewed"));
    const why = (await notice.count()) ? await notice.getAttribute("data-why") : null;
    const after = await text(page.locator(tid("certificate-not-renewed-after")));
    const next = await text(page.locator(tid("certificate-not-renewed-next")));
    const goButton = page.locator(tid("certificate-not-renewed-go"));
    const goTo = (await goButton.count()) ? { label: await text(goButton), href: await goButton.getAttribute("href") } : undefined;
    const mainLight = await text(page.locator(tid("domain-https")));
    const certLine = await text(page.locator(tid("certificate-line")));
    say(`  lights: main domain "${mainLight}"; "${certLine}"`);
    say(`  always-https: "${blockedWords}"; notice: ${why}; next "${next}"; after "${after}"; go ${goTo ? `${goTo.label} -> ${goTo.href}` : "none"}`);
    if (domain === "bare.example") {
      const want = world === "off" ? "No certificate" : "No certificate yet";
      check(mainLight === want && certLine.endsWith(want), `${label}: F3 the Main domain card and "Certificate for" say "${want}"`);
    }
    if (world === "off" && domain === "bare.example") {
      if (admin) {
        check(blockedWords === "Certificates are not set up on this server, so the website has none and stays on http://. Set up certificates on this server; websites then get certificates by themselves.", `${label}: F12 Always use HTTPS: why and the step, in what the switch's description reads (no command in it)`);
        check(await text(page.locator(tid("always-https-install-after"))) === certAfter, `${label}: F1/F5 the installer again, with the options it was installed with`);
        await commandBlock(page, "always-https-install-command", certCommand, `${label}: F1/F4/F12 Always use HTTPS`);
        check((await text(page.locator(tid("always-https-install-fill")))).startsWith(fillStart), `${label}: F5 what to put in place of the capitalised words`);
        if (width === 1440 && dir === "ltr") await copies(page, "always-https-install-command", certCommand, label);
        // The DNS card's address note: the installer again with --public-ip (F8).
        await commandBlock(page, "dns-main-domain-address-install-command", ipCommand, `${label}: F8 the DNS card's address note`);
      } else {
        check(blockedWords === "" || blockedWords === `Certificates are not set up on your website's server, so the website has none and stays on http://. ${hostOff}`, `${label}: F11 a customer: your website's server, only the host can (${blockedWords ? "switch shown" : "no switch for a customer"})`);
        check(!(await page.locator(tid("always-https-install")).count()) && !(await page.locator(tid("dns-main-domain-address-install")).count()), `${label}: a customer is given no installer step`);
      }
    }
    if (world === "off" && domain === "covered.example") {
      check(why === "certificates-off", `${label}: the not-renewed notice says certificates are off (every alias covered)`);
      if (admin) {
        check(after === certAfter, `${label}: F1/F5 the notice's step: the installer with the options it was installed with`);
        await commandBlock(page, "certificate-not-renewed-command", certCommand, `${label}: F1/F4/F12 the notice`);
        const fill = await text(page.locator(tid("certificate-not-renewed-fill")));
        check(fill.startsWith(fillStart) && fill.endsWith(yourAddress), `${label}: F5 the notice says what each capitalised word is`);
      } else check(next === `Next step: contact ${host} before then. ${hostOff}` && !after && !(await page.locator(tid("certificate-not-renewed-command")).count()), `${label}: F11 contact the host; only they can set them up on your website's server`);
    }
    if (world === "on" && domain === "covered.example") {
      check(why === "dns", `${label}: the notice names the most common cause`);
      if (admin) await commandBlock(page, "certificate-not-renewed-command", "journalctl -u sifruno --since -2d | grep 'acme: covered.example'", `${label}: F12 the log command in a block`);
      else check(!(await page.locator(tid("certificate-not-renewed-command")).count()), `${label}: a customer gets no command`);
    }
    if (world === "on" && domain === "folderend.example") {
      check(why === "folder-changed", `${label}: the notice names the folder`);
      if (admin) check(next === "Next step: fix the folder on the website's Settings tab." && goTo?.label === "Go to Settings" && goTo.href === `/websites/sites/${I[domain]}/settings`, `${label}: the admin fixes the folder on Settings`);
      else check(next === `Next step: ${folderBack.replace(/^I/, "i")} Otherwise, contact ${host} before then, and tell them the website's folder, public_html, was changed.` && goTo?.label === "Go to Files" && goTo.href === `/websites/sites/${I[domain]}/files` && after === folderRetry,
        `${label}: F6/F7 the folder's own step, with Go to Files; the host for the rest`);
    }
    if (!admin) check(!/install\.sh|get\.sh|as root|set up certificates on this server/.test(await text(page.locator("main"))), `${label}: F11 no admin's words`);
    await (await notice.count() ? notice : page.locator(tid("always-https-section"))).first().scrollIntoViewIfNeeded().catch(() => {});
    await shot(page, `domains-${role}-${width}${dir === "rtl" ? "-rtl" : ""}-${world}-${domain.split(".")[0]}`);
    await finish(label, page, w, errors);
    await context.close();
  }
}

await browser.close();
const failed = results.filter((r) => !r.ok);
say(`\n${results.length - failed.length} PASS, ${failed.length} FAIL`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "results.json"), `${JSON.stringify({ origin, ran_at: now.toISOString(), pass: results.length - failed.length, fail: failed.length, results, shots }, null, 2)}\n`);
process.exit(failed.length ? 1 : 0);
