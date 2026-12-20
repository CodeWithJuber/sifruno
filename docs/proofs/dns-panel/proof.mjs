// #159 part 3b proof: the DNS zone section on a website's Domains and SSL
// tab, for an admin, at 1440 and 390 px. Stand-in answers only, in the
// pattern of docs/proofs/ux-site-warnings/proof.mjs: every /api/ request is
// answered in the browser with synthetic JSON shaped like the Go handlers
// (internal/api/website_dns.go WebsiteDNS). No panel server, no broker, no
// PowerDNS. Names are example.com; the CSRF value is 43 letters "c".
//
//   node proof.mjs <origin> <out-dir>
import { createRequire } from "node:module";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir] = process.argv.slice(2);
if (!origin || !outDir) { console.error("usage: node proof.mjs <origin> <out-dir>"); process.exit(2); }
mkdirSync(join(outDir, "shots"), { recursive: true });

const now = new Date();
const at = (hours) => new Date(now.getTime() + hours * 3600 * 1000).toISOString();
const A = "a".repeat(32);
const site = {
  account_id: A, username: "shopuser", domain: "shop.example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: at(24 * 70) }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "https://shop.example.com/", admin_url: "https://shop.example.com/wp-admin/", created_at: at(-24 * 30), revision: 7, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: 1e8, disk_limit_bytes: 1e9, traffic_month: now.toISOString().slice(0, 7), traffic_bytes: 1e8, traffic_complete: true },
  aliases: [{ name: "www.shop.example.com", https: "on" }], redirect_count: 0,
};
const detail = { ...site, php_versions: ["8.3"], php_installable: [], redirects: [], point_to: { type: "A", address: "203.0.113.10" } };
const ns = ["ns1.host.example.net", "ns2.host.example.net"];
const off = { account_id: A, revision: 7, available: true, domain: site.domain, hosted: false, record_sets: [], recent: [], nameservers: ns, address: "203.0.113.10", ready: true };
const soa = { name: "@", type: "SOA", ttl: 3600, values: ["ns1.host.example.net. hostmaster.shop.example.com. 2026122001 10800 3600 604800 3600"] };
const event = (sequence, action, extra = {}) => ({ sequence, account_id: A, domain: site.domain, action, actor: "local-operator", recorded_at: at(-1 + sequence / 100), ...extra });
const hostedZone = (serial, sets, recent) => ({ ...off, hosted: true, serial, record_sets: [{ name: "@", type: "A", ttl: 3600, values: ["203.0.113.10"] }, { name: "@", type: "NS", ttl: 3600, values: ns.map((n) => `${n}.`) }, soa, ...sets], recent });
const csrf = "c".repeat(43);
const session = { authenticated: true, csrf_token: csrf, expires_at: at(12), username: "admin", role: "admin" };

function serve(context, state) {
  return context.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname, method = request.method();
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, body: JSON.stringify(body) });
    state.requests.push(`${method} ${path}`);
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session") return json(200, session);
    if (path === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
    if (path === "/api/v1/websites/sites") return json(200, { sites: [site] });
    if (path === "/api/v1/websites/jobs") return json(200, { jobs: [] });
    if (path === "/api/v1/host-contact") return json(200, { name: "", email: "", phone: "", url: "", revision: 1 });
    if (path === "/api/v1/server") return json(200, { sampled_at: at(0), os: "linux", arch: "amd64", collector: { name: "synthetic", version: "1", interval_seconds: 5, history_limit: 120, status: "available", reasons: [] }, history: [] });
    if (path === "/api/v1/services") return json(200, { sampled_at: at(0), available: true, reason: "", manager: "systemd", truncated: false, items: [] });
    if (path === "/api/v1/session/customers") return json(200, { items: [], capacity: 500 });
    if (path === `/api/v1/websites/sites/${A}`) return json(200, detail);
    if (path === `/api/v1/websites/sites/${A}/usage`) return json(200, site.usage);
    if (path === `/api/v1/websites/sites/${A}/backups`) return json(200, { configured: false, ready: false, domain: site.domain, revision: 7, nightly_at: "02:30", timezone: "UTC", running: null, last_restore: null, last_drill: null, snapshots_error: "", last_backup: null, snapshots: [] });
    if (path === `/api/v1/websites/sites/${A}/dns-check`) return json(200, { checked_at: at(0), point_to: detail.point_to, names: [] });
    if (path === `/api/v1/websites/sites/${A}/dns` && method === "GET") return json(200, state.zone);
    const change = /\/dns\/(enable|records|disable)$/.exec(path);
    if (change && method === "POST") {
      state.sent.push({ path, csrf: request.headers()["x-csrf-token"], body: request.postDataJSON() });
      if (state.refuse) return json(409, { title: "Conflict", status: 409, detail: state.refuse, errors: [{ message: "hostaccounts: conflict" }] }, "application/problem+json");
      state.zone = state.next(change[1], request.postDataJSON());
      return json(200, state.zone);
    }
    state.unanswered.push(`${method} ${path}`);
    return json(404, { title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." }, "application/problem+json");
  });
}

const browser = await chromium.launch();
const tid = (n) => `[data-testid="${n}"]`;
const transcript = [], results = [], shots = [];
const say = (line) => { console.log(line); transcript.push(line); };
const check = (ok, what) => { results.push({ ok: Boolean(ok), what }); say(`${ok ? "PASS" : "FAIL"} ${what}`); };
const text = async (loc) => ((await loc.count()) ? (await loc.first().innerText()).replace(/\s+/g, " ").trim() : "");
const shot = async (page, name) => { const file = `shots/${name}.png`; await page.locator(tid("dns-section")).screenshot({ path: join(outDir, file) }); shots.push(file); };
const dialogShot = async (page, name, id) => { const file = `shots/${name}.png`; await page.locator(tid(id)).screenshot({ path: join(outDir, file) }); shots.push(file); };

async function open(width, zone) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, isMobile: phone, hasTouch: phone, locale: "en-US" });
  const state = { zone, next: () => zone, refuse: "", sent: [], requests: [], unanswered: [] };
  await serve(context, state);
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(String(e).slice(0, 300)));
  page.on("console", (m) => { if (m.type() === "error" && !/Failed to load resource/.test(m.text())) errors.push(m.text().slice(0, 300)); });
  await page.goto(`${origin}/websites/sites/${A}/domains`, { waitUntil: "domcontentloaded" });
  await page.locator(tid("dns-section")).waitFor({ timeout: 15000 });
  await page.locator(`${tid("dns-section")}[data-hosted]`).waitFor({ timeout: 15000 });
  await page.locator(tid("dns-section")).scrollIntoViewIfNeeded();
  return { context, page, state, errors };
}
const overflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth && document.body.scrollWidth <= innerWidth);

for (const width of [1440, 390]) {
  // 1. Off, then Host DNS here.
  {
    const label = `${width} off`;
    say(`== ${label}`);
    const { context, page, state, errors } = await open(width, off);
    check(await page.locator(tid("dns-not-hosted")).count() === 1, `${label}: the section offers to host DNS here`);
    check(await page.locator(tid("enable-dns")).isEnabled(), `${label}: "Host DNS here" can be pressed`);
    await shot(page, `dns-${width}-off`);
    state.next = () => hostedZone(2026122001, [{ name: "www", type: "A", ttl: 3600, values: ["203.0.113.10"] }], [event(1, "enabled")]);
    await page.locator(tid("enable-dns")).click();
    await page.locator(tid("dns-nameservers")).waitFor({ timeout: 8000 });
    const sent = state.sent[0];
    check(sent?.csrf === csrf && JSON.stringify(sent?.body) === JSON.stringify({ expected_revision: 7 }), `${label}: enable sends the CSRF token and only the revision (${JSON.stringify(sent?.body)})`);
    const nsText = await text(page.locator(tid("dns-nameservers")));
    check(ns.every((n) => nsText.includes(n)), `${label}: the registrar's name servers are shown`);
    check(/DNS hosting is on/.test(await text(page.locator(tid("dns-notice")))), `${label}: the outcome is said`);
    check(await overflow(page), `${label}: no horizontal overflow`);
    await shot(page, `dns-${width}-enabled`);
    check(errors.length === 0 && state.unanswered.length === 0, `${label}: no page errors, every request answered${errors.length || state.unanswered.length ? ` (${[...errors, ...state.unanswered].join(" | ")})` : ""}`);
    await context.close();
  }
  // 2. Not ready: no public address.
  {
    const label = `${width} not ready`;
    say(`== ${label}`);
    const why = "The panel does not know this server's public IPv4 address, so a new zone could not point the domain here. Start the panel with --dns-ip set to this server's public address.";
    const { context, page, errors } = await open(width, { ...off, address: "127.0.0.1", ready: false, not_ready: why });
    check(await text(page.locator(tid("dns-not-ready"))) === why, `${label}: the reason and the fix are shown`);
    check(await page.locator(tid("enable-dns")).isDisabled(), `${label}: "Host DNS here" cannot be pressed`);
    await shot(page, `dns-${width}-not-ready`);
    check(errors.length === 0, `${label}: no page errors`);
    await context.close();
  }
  // 3. Hosted: add an MX, edit, remove, refused change, turn off.
  {
    const label = `${width} hosted`;
    say(`== ${label}`);
    const recent = [event(1, "enabled"), event(2, "set", { name: "www", type: "A", values: ["203.0.113.10"] })];
    const { context, page, state, errors } = await open(width, hostedZone(2026122002, [{ name: "www", type: "A", ttl: 3600, values: ["203.0.113.10"] }], recent));
    const rows = page.locator(tid("zone-record"));
    const listed = await rows.evaluateAll((els) => els.map((el) => `${el.dataset.type} ${el.dataset.name}`));
    check(listed.join(",") === "A @,NS @,SOA @,A www", `${label}: the four record sets are listed (${listed.join(", ")})`);
    check(await page.locator(`${tid("zone-record")}[data-type="SOA"] ${tid("edit-record")}`).count() === 0, `${label}: SOA and NS have no edit or remove button`);
    await shot(page, `dns-${width}-hosted`);
    // A wrong value is refused before anything is sent.
    await page.locator(tid("open-add-record")).click();
    await page.locator(tid("record-dialog")).waitFor();
    await page.locator(tid("record-type")).selectOption("MX");
    await page.locator(tid("record-values")).fill("mail.example.com");
    await page.locator(tid("save-record")).click();
    const problem = await text(page.locator(tid("record-values-error")));
    check(/priority and a mail server/.test(problem) && state.sent.length === 0, `${label}: an MX without a priority is refused in the form, nothing sent ("${problem}")`);
    await dialogShot(page, `dns-${width}-add-mx-problem`, "record-dialog");
    state.next = (_, body) => hostedZone(2026122003, [{ name: "www", type: "A", ttl: 3600, values: ["203.0.113.10"] }, { name: "@", type: "MX", ttl: body.ttl, values: body.values }], [...recent, event(3, "set", { name: "@", type: "MX", values: body.values })]);
    await page.locator(tid("record-values")).fill("10 mail.example.com\n20 backup.example.com");
    await page.locator(tid("save-record")).click();
    await page.locator(tid("record-dialog")).waitFor({ state: "detached", timeout: 8000 });
    const body = state.sent[0]?.body;
    check(JSON.stringify(body) === JSON.stringify({ expected_revision: 7, expected_serial: 2026122002, name: "@", type: "MX", ttl: 3600, values: ["10 mail.example.com", "20 backup.example.com"] }), `${label}: the MX is sent with the serial the page showed (${JSON.stringify(body)})`);
    check(await page.locator(`${tid("zone-record")}[data-type="MX"]`).count() === 1, `${label}: the new MX is listed`);
    await shot(page, `dns-${width}-mx-added`);
    // Someone else changed the zone: the server's sentence is shown.
    state.refuse = "The DNS zone changed after the page loaded it, so nothing was changed. Reload the page to see the zone as it is now, then try again.";
    await page.locator(`${tid("zone-record")}[data-name="www"] ${tid("edit-record")}`).click();
    await page.locator(tid("record-values")).fill("203.0.113.11");
    await page.locator(tid("save-record")).click();
    await page.locator(tid("record-problem")).waitFor({ timeout: 8000 });
    const refusal = await text(page.locator(tid("record-problem")));
    check(refusal.includes("The record was not saved.") && refusal.includes("The DNS zone changed"), `${label}: a stale change says what happened and what to do`);
    await dialogShot(page, `dns-${width}-stale`, "record-dialog");
    await page.locator(tid("cancel-record")).click();
    state.refuse = "";
    // Remove the www record.
    state.next = () => hostedZone(2026122004, [], [...recent, event(4, "set", { name: "www", type: "A", values: [] })]);
    await page.locator(`${tid("zone-record")}[data-name="www"] ${tid("remove-record")}`).click();
    await page.locator(tid("remove-record-dialog")).waitFor();
    await dialogShot(page, `dns-${width}-remove`, "remove-record-dialog");
    await page.locator(tid("confirm-remove-record")).click();
    await page.locator(tid("remove-record-dialog")).waitFor({ state: "detached", timeout: 8000 });
    const removeBody = state.sent.at(-1)?.body;
    check(JSON.stringify(removeBody) === JSON.stringify({ expected_revision: 7, expected_serial: 2026122003, name: "www", type: "A" }), `${label}: remove sends no values (${JSON.stringify(removeBody)})`);
    // Turn off.
    state.next = () => ({ ...off, recent: [...recent, event(5, "disabled")] });
    await page.locator(tid("open-disable-dns")).click();
    await page.locator(tid("disable-dns-dialog")).waitFor();
    await dialogShot(page, `dns-${width}-disable`, "disable-dns-dialog");
    await page.locator(tid("confirm-disable-dns")).click();
    await page.locator(tid("dns-not-hosted")).waitFor({ timeout: 8000 });
    check(/DNS hosting is off/.test(await text(page.locator(tid("dns-notice")))), `${label}: turning off says so and offers to host again`);
    await page.locator(`${tid("dns-recent")} summary`).click();
    check(await page.locator(tid("dns-event")).count() >= 3, `${label}: recent changes are listed`);
    check(await overflow(page), `${label}: no horizontal overflow`);
    await shot(page, `dns-${width}-off-again`);
    check(errors.length === 0 && state.unanswered.length === 0, `${label}: no page errors, every request answered${errors.length || state.unanswered.length ? ` (${[...errors, ...state.unanswered].join(" | ")})` : ""}`);
    await context.close();
  }
}

await browser.close();
const failed = results.filter((r) => !r.ok);
say(`\n${results.length - failed.length} PASS, ${failed.length} FAIL`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, "results.json"), `${JSON.stringify({ origin, ran_at: now.toISOString(), pass: results.length - failed.length, fail: failed.length, results, shots }, null, 2)}\n`);
process.exit(failed.length ? 1 : 0);
