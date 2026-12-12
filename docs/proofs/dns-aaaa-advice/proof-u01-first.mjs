// Browser proof for unit u01 (batch dns-aaaa-advice): this server serves
// websites over IPv4 only (OpenLiteSpeed's "*" listeners on 80 and 443,
// internal/hostaccounts/web.go; why: internal/olsweb/access.go), so:
// - with an A record to set, the "Point a domain at this server" card says
//   so in one plain line: the A record is all a name needs, and an AAAA
//   record must go, or visitors on IPv6 reach another server or cannot
//   connect. A customer sees the card too, so it names no server option;
// - "Check now" says what an AAAA record does (visitors on IPv6 are sent to
//   its address), that websites are served over IPv4 only, and that the
//   step is to remove it; other IPv4 addresses keep their own step;
// - with an AAAA record to set (an admin gave an IPv6 public address) the
//   card and the check say what they said before: no IPv4-only line.
// On the Domains and SSL tab, for an admin and a customer, at 1440 and 390
// pixels wide, and at the end of New website (an admin's page).
//
// Stand-in API answers only. The website reads and the dns-check answers
// are the Go handlers' own on this base (66c3d30), captured from
// internal/api with the package's test resolver by a scratch test laid over
// the package with go test -overlay (go/capture_test.go beside this
// script; go-answers.json): status and body, byte for byte, the admin's
// and the customer's. Every other /api/ request gets the shapes of the
// earlier proofs. No panel server, no DNS, no dev VM. Names are
// example.com; 203.0.113.10, 198.51.100.7, 203.0.113.7 and 2001:db8::/32
// are documentation addresses.
//
//   NODE_PATH=/opt/node22/lib/node_modules node proof.mjs <origin> <out-dir> <customer-routes.json> <go-answers.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, routesFile, answersFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile || !answersFile) { console.error("usage: node proof.mjs <origin> <out-dir> <customer-routes.json> <go-answers.json>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const go = JSON.parse(readFileSync(answersFile, "utf8"));
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((route) => customerMay(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data -----------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const accountId = go.a_account_id.body;
const v4 = "203.0.113.10";
const v6 = "2001:db8::10";
const reads = { a: { admin: go.a_read_admin.body, customer: go.a_read_customer.body }, aaaa: { admin: go.aaaa_read_admin.body, customer: go.aaaa_read_customer.body } };
if (accountId !== go.aaaa_account_id.body || reads.a.admin.point_to?.type !== "A" || reads.a.admin.point_to.address !== v4 || reads.aaaa.admin.point_to?.type !== "AAAA" || reads.aaaa.admin.point_to.address !== v6
  || "point_to_ipv6" in reads.a.admin || !reads.a.admin.aliases.some((a) => a.name === "www.example.com")) throw new Error("go-answers.json is not the expected capture");
// The websites list: the shape of the earlier proofs, for the same website.
const listed = (read) => ({
  account_id: read.account_id, username: read.username, domain: read.domain, kind: read.kind, state: read.state,
  https: read.https, always_https: read.always_https, php_version: read.php_version, wordpress_version: read.wordpress_version,
  url: read.url, admin_url: read.admin_url, created_at: read.created_at, revision: read.revision, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  aliases: read.aliases, redirect_count: 0, point_to: read.point_to,
});

const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "example", role: "customer", routes: customerRoutes });
const restricted = (who) => who.role === "customer" || Boolean(who.view_as);
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };
const hostContact = { name: "HostLelo", email: "support@example.com", phone: "", url: "", revision: 1 };
const gib = 1024 ** 3;
const usage = { disk_used_bytes: Math.round(0.4 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: gib, traffic_complete: true };
const backups = (s) => ({ configured: false, ready: true, domain: s.domain, revision: s.revision, nightly_at: "02:30", timezone: "UTC", running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "" });
const serverReport = {
  sampled_at: now.toISOString(), os: "linux", arch: "amd64",
  collector: { name: "synthetic", version: "1", interval_seconds: 5, history_limit: 120, status: "available", reasons: [] },
  cpu: { available: true, reason: "", usage_percent: 12, logical_cores: 4, physical_cores: 2, model: "Synthetic CPU" },
  memory: { available: true, reason: "", total_bytes: 8 * gib, used_bytes: 3 * gib, available_bytes: 5 * gib, used_percent: 37.5 },
  storage: { available: true, reason: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40, disks: [{ available: true, reason: "", id: "disk-1", label: "", total_bytes: 100 * gib, used_bytes: 40 * gib, free_bytes: 60 * gib, used_percent: 40 }] },
  uptime: { available: true, reason: "", seconds: 864000 },
  network: { available: true, reason: "", bytes_received: 1e9, bytes_sent: 2e9, rx_bytes_per_second: 1000, tx_bytes_per_second: 2000 },
  history: [],
};
const servicesReport = { sampled_at: now.toISOString(), available: true, reason: "", manager: "systemd", truncated: false, items: [{ id: "lshttpd.service", name: "lshttpd.service", display_name: "lshttpd.service", status: "running", start_type: "automatic" }] };
const platformReport = { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] };

const jobId = "f".repeat(32);
const step = (name, title, state = "done", message = "") => ({ name, title, state, message, technical: "" });
const job = { id: jobId, kind: "wordpress", domain: "example.com", username: "example", php_version: "8.3", state: "succeeded",
  steps: [step("account", "Create the hosting account"), step("wordpress", "Install WordPress"), step("ssl", "Get a certificate", "skipped", "example.com does not point at this server yet, so no certificate was asked for.")],
  error: null, result: { url: "http://example.com/", admin_url: "http://example.com/wp-admin/", wordpress_version: "7.1.5", account_id: accountId },
  actor: "admin", created_at: now.toISOString(), updated_at: now.toISOString(), migration: null };

// checks: the Go answers the dns-check route gives, in turn (the last one repeats).
function world(who, read, checks = []) {
  return { who, read, checks, requests: [], refused: [], unanswered: [], dnsChecks: 0 };
}

const base = origin;
const shellReadings = ["/api/v1/platform", "/api/v1/server", "/api/v1/services"];

async function serve(context, w) {
  await context.route(`${base}/**`, async (route) => {
    if (!new URL(route.request().url()).pathname.startsWith("/api/")) {
      const u = new URL(route.request().url());
      return route.fulfill({ response: await route.fetch({ url: `${origin}${u.pathname}${u.search}` }) });
    }
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const name = routeOf(method, path);
    const entry = { method, path, name, access: name ? table[name] : undefined, search: url.search };
    w.requests.push(entry);
    const json = (status, body) => route.fulfill({ status, contentType: "application/json", headers: { "cache-control": "no-store" }, body: typeof body === "string" ? body : JSON.stringify(body) });
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (restricted(w.who) && (!customerMay(entry.access) || (w.who.routes && name && !w.who.routes.includes(name)))) { w.refused.push(entry); return json(403, refusal); }
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, hostContact);
    if (path === "/api/v1/platform") return json(200, platformReport);
    if (path === "/api/v1/server") return json(200, serverReport);
    if (path === "/api/v1/services") return json(200, servicesReport);
    if (path === "/api/v1/session/customers" && method === "GET") return json(200, { items: [], capacity: 500 });
    if (path === `/api/v1/websites/sites/${accountId}/usage`) return json(200, usage);
    if (path === `/api/v1/websites/sites/${accountId}/backups`) return json(200, backups(w.read));
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [listed(w.read)] });
    if (path === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [job] });
    if (path === `/api/v1/websites/jobs/${jobId}` && method === "GET") return json(200, { job });
    if (path === `/api/v1/websites/sites/${accountId}/dns-check` && method === "GET" && w.checks.length) {
      const answer = w.checks[Math.min(w.dnsChecks, w.checks.length - 1)];
      w.dnsChecks += 1;
      return json(answer.status, JSON.stringify(answer.body));
    }
    if (path === `/api/v1/websites/sites/${accountId}` && method === "GET") return json(200, JSON.stringify(w.read));
    w.unanswered.push(`${method} ${path}`);
    return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." });
  });
}

// ---- Checks -------------------------------------------------------------------

const transcript = [];
let pass = 0, fail = 0;
const shots = [];
const say = (line) => { console.log(line); transcript.push(line); };
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; say(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();

async function open(w, width, path, marker) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 1, isMobile: phone, hasTouch: phone, timezoneId: "UTC", locale: "en-GB" });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width} ${path}: pageerror: ${e.message}`));
  page.on("console", (msg) => { if (msg.type() === "error" && !/\b(403|404)\b/.test(msg.text())) errors.push(`${width} ${path}: console: ${msg.text()}`); });
  await serve(context, w);
  await page.goto(`${base}${path}`);
  await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
  await page.getByTestId(marker).first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

// What a person reads: innerText, so separate blocks stay separate words.
const text = async (locator) => (await locator.count()) === 0 ? "" : locator.first().evaluate((el) => (el.innerText ?? el.textContent ?? "").replace(/\s+/g, " ").trim());
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const outside = (page, selector) => page.evaluate((sel) => {
  const out = [];
  for (const box of document.querySelectorAll(sel)) {
    const b = box.getBoundingClientRect();
    for (const el of box.querySelectorAll("*")) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0 || el.closest(".sr-only")) continue;
      if (r.right > b.right + 1 || r.left < b.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} of ${Math.round(b.left)}..${Math.round(b.right)}`);
    }
  }
  return out.slice(0, 4);
}, selector);
const shot = async (page, name) => {
  await page.evaluate(() => { document.activeElement?.blur?.(); window.scrollTo(0, 0); });
  await page.waitForTimeout(150);
  const file = join(outDir, `${name}.png`);
  await page.screenshot({ path: file, fullPage: true });
  shots.push(file);
};
const records = (card) => card.getByTestId("dns-record").evaluateAll((els) => els.map((el) => ({ name: el.getAttribute("data-name"), type: el.getAttribute("data-type") })));
const checkRequests = (w) => w.requests.filter((r) => r.path.endsWith("/dns-check"));

// The words, written out here so the proof does not lean on the panel's own.
const ipv4OnlyTwo = "This server serves websites over IPv4 only, so the A records are all you need. If either name also has an AAAA record (IPv6), remove it. Otherwise visitors on IPv6 reach another server or cannot connect.";
const otherA = "If there is also an A record (IPv4) with the same name that points at another server, remove it or point it here too. Otherwise some visitors still reach the other server.";
// Words a customer must not be shown: the server's own options and tools.
const serverWords = /install|--[a-z]|\bflags?\b|\boptions?\b|command|as root|on the server|whoever runs/i;

const labels = { points_here: "Points here", partly_here: "Points here and somewhere else", points_elsewhere: "Points somewhere else", no_record: "No record yet", not_checked: "Could not be checked" };
const oldPartly = { why: "It has this server's address and another one, so some visitors still reach the other server.", next: "Remove the records that give another address, or change them to this server's address." };
// Each check: the Go answer's key, and per name its state and, where there
// is more to say than the label, the words.
const aCases = [
  { key: "here", label: "points here", want: [{ state: "points_here" }, { state: "points_here" }] },
  { key: "partly_aaaa", label: "partly here, an AAAA address", want: [{ state: "partly_here",
    why: "Visitors on IPv6 are sent to the address in its AAAA record, but this server serves websites over IPv4 only, so they do not reach the website here.",
    next: "Remove the AAAA record for this name where you manage the domain's DNS." }, { state: "points_here" }] },
  { key: "partly_v4", label: "partly here, another IPv4 address", want: [{ state: "partly_here", ...oldPartly }, { state: "points_here" }] },
  { key: "partly_both", label: "partly here, another IPv4 and an AAAA address", want: [{ state: "partly_here",
    why: "It has this server's address and another IPv4 address, so some visitors still reach another server. Visitors on IPv6 are sent to the address in its AAAA record, but this server serves websites over IPv4 only.",
    next: "Remove the AAAA record for this name. Remove the A records that give another address too, or change them to this server's address." }, { state: "points_here" }] },
  { key: "elsewhere_aaaa", label: "points elsewhere, an AAAA address only", want: [{ state: "points_here" }, { state: "points_elsewhere",
    why: "It has no A record, and visitors on IPv6 are sent to the address in its AAAA record. This server serves websites over IPv4 only.",
    next: "Add the A record shown above, and remove the AAAA record." }] },
];
const aaaaCases = [
  { key: "here", label: "points here", want: [{ state: "points_here" }, { state: "points_here" }] },
  { key: "partly_v4", label: "partly here, an A address", want: [{ state: "partly_here", ...oldPartly }, { state: "points_here" }] },
];

async function press(page) {
  await page.getByTestId("dns-check-now").click();
  await page.waitForFunction(() => {
    const b = document.querySelector("[data-testid=dns-check-now]");
    return b && !b.disabled && /Check now/.test(b.textContent ?? "");
  }, null, { timeout: 10000 });
  await page.waitForTimeout(100);
}

// The card before any check: the records, and the line about the other type.
async function cardWords(tag, card, id, kind, role) {
  const got = await records(card);
  const type = kind === "a" ? "A" : "AAAA";
  const value = kind === "a" ? v4 : v6;
  check(`${tag}: one ${type} record per name, for example.com and www`, JSON.stringify(got) === JSON.stringify([{ name: "example.com", type }, { name: "www.example.com", type }]), JSON.stringify(got));
  check(`${tag}: the values are ${value}`, (await text(card.getByTestId(`${id}-value-0`))) === value && (await text(card.getByTestId(`${id}-value-1`))) === value);
  const other = await text(card.getByTestId("dns-help-other-type"));
  if (kind === "a") {
    check(`${tag}: the card says websites are served over IPv4 only, so the A records are all you need and an AAAA record must go`, other === ipv4OnlyTwo, other);
    check(`${tag}: it no longer says to point an AAAA record here`, !(await text(card)).includes("point it here too"));
  } else {
    check(`${tag}: with an AAAA record to set, the other-type line is as before`, other === otherA, other);
    check(`${tag}: and there is no IPv4-only line`, !(await text(card)).includes("IPv4 only"), (await text(card)).match(/[^.]*IPv4 only[^.]*/)?.[0]);
  }
  if (role === "customer") check(`${tag}: a customer is shown no server options, commands or installer`, !serverWords.test(await text(card)), (await text(card)).match(serverWords)?.[0]);
}

const domainsPath = `/websites/sites/${accountId}/domains`;

for (const role of ["admin", "customer"]) {
  for (const width of [1440, 390]) {
    for (const [kind, cases] of [["a", aCases], ["aaaa", aaaaCases]]) {
      for (const c of cases) {
        const tag = `domains ${role} ${width} ${kind === "a" ? "A" : "AAAA"} record to set, ${c.label}`;
        const answer = go[`${kind}_check_${c.key}_${role}`];
        const w = world(role === "admin" ? adminSession : customerSession, reads[kind][role], [answer]);
        const { context, page } = await open(w, width, domainsPath, "domains-section");
        await page.getByTestId("point-domain").evaluate((el) => { el.open = true; });
        const card = page.getByTestId("point-domain").getByTestId("dns-help");
        await page.locator('[data-testid=point-domain] [data-testid=dns-help][data-address="known"]').waitFor({ timeout: 10000 });
        await cardWords(tag, card, "dns-main-domain", kind, role);
        if (c.key === "here") {
          check(`${tag}: nothing is looked up before the button is pressed`, checkRequests(w).length === 0);
          await shot(page, `domains-${role}-${width}-${kind}-card`);
        }
        await press(page);
        const body = answer.body;
        check(`${tag}: one check request, GET, no query`, checkRequests(w).length === 1 && checkRequests(w)[0].search === "", JSON.stringify(checkRequests(w)));
        for (const [i, n] of body.names.entries()) {
          const want = c.want[i];
          const lineId = `dns-main-domain-check-${i}`;
          const lineEl = card.getByTestId(lineId);
          const said = await text(lineEl);
          check(`${tag}: ${n.name} (DNS gave ${n.addresses.join(", ")}) says "${labels[want.state]}"`, n.state === want.state && (await lineEl.getAttribute("data-state")) === want.state && said.startsWith(labels[want.state]), `${n.state} | ${said}`);
          if (want.state === "points_here") {
            check(`${tag}: ${n.name}: points here is this server's address alone, and nothing more is said`, n.addresses.length === 1 && n.addresses[0] === body.point_to.address && said === "Points here", `${n.addresses} | ${said}`);
            continue;
          }
          const addresses = await text(card.getByTestId(`${lineId}-addresses`));
          check(`${tag}: ${n.name}: the addresses DNS gave`, addresses === `DNS gave: ${n.addresses.join(", ")}`, addresses);
          const why = await text(card.getByTestId(`${lineId}-why`));
          const next = await text(card.getByTestId(`${lineId}-next`));
          check(`${tag}: ${n.name}: why: "${want.why}"`, why === want.why, why);
          check(`${tag}: ${n.name}: next: "${want.next}"`, next === want.next, next);
        }
        const announced = `Checked just now from this server. ${body.names.map((n) => `${n.name}: ${labels[n.state]}.`).join(" ")}`;
        check(`${tag}: the live region says the result`, (await text(card.getByTestId("dns-check-announcer"))) === announced, await text(card.getByTestId("dns-check-announcer")));
        if (kind === "aaaa") check(`${tag}: no IPv4-only words after the check either`, !(await text(card)).includes("IPv4 only"));
        if (role === "customer") check(`${tag}: a customer is shown no server options after the check`, !serverWords.test(await text(card)), (await text(card)).match(serverWords)?.[0]);
        check(`${tag}: no horizontal scroll`, await noOverflow(page));
        const out = await outside(page, "[data-testid=dns-help]");
        check(`${tag}: nothing sticks out of the card sideways`, out.length === 0, out.join("; "));
        check(`${tag}: every request had a stand-in answer`, w.unanswered.length === 0, w.unanswered.join(", "));
        check(`${tag}: no request the route table refuses`, w.refused.filter((r) => !shellReadings.includes(r.path)).length === 0, JSON.stringify(w.refused));
        await shot(page, `domains-${role}-${width}-${kind}-check-${c.key.replace(/_/g, "-")}`);
        await context.close();
      }
    }
  }
}

// The end of New website (an admin's page: the route table keeps jobs to
// admins), with an A record to set and an AAAA one.
for (const width of [1440, 390]) {
  for (const kind of ["a", "aaaa"]) {
    const tag = `new website admin ${width} ${kind === "a" ? "A" : "AAAA"} record to set`;
    const w = world(adminSession, reads[kind].admin);
    const { context, page } = await open(w, width, `/websites/jobs/${jobId}`, "job-succeeded");
    const point = page.getByTestId("point-new-domain");
    check(`${tag}: the card is offered while the website is on http`, (await point.count()) === 1 && (await text(page.getByTestId("set-up-dns"))) === "Point example.com at this server", await text(page.getByTestId("set-up-dns")));
    await page.getByTestId("set-up-dns").click();
    const card = point.getByTestId("dns-help");
    await page.locator('[data-testid=point-new-domain] [data-testid=dns-help][data-address="known"]').waitFor({ timeout: 10000 });
    await cardWords(tag, card, "dns-help", kind, "admin");
    check(`${tag}: no "Check now" at the end of New website`, (await point.getByTestId("dns-check-now").count()) === 0);
    check(`${tag}: no horizontal scroll`, await noOverflow(page));
    const out = await outside(page, "[data-testid=dns-help]");
    check(`${tag}: nothing sticks out of the card sideways`, out.length === 0, out.join("; "));
    check(`${tag}: every request had a stand-in answer`, w.unanswered.length === 0, w.unanswered.join(", "));
    await shot(page, `new-website-admin-${width}-${kind}`);
    await context.close();
  }
}

await browser.close();
check("no page errors or unexpected console errors", errors.length === 0, errors.slice(0, 5).join(" | "));
say(`${pass} PASS, ${fail} FAIL; ${shots.length} screenshots in ${outDir}`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
process.exit(fail === 0 ? 0 : 1);
