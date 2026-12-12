// Browser proof for unit u02-dns-check (batch ux-first-day): "Check now" on
// a website's Main domain card (Domains and SSL). For each name the card
// lists, the panel says whether it points here, somewhere else (with the
// addresses DNS gave), has no record yet, or could not be checked (why,
// with Technical details); it says the check was made from this server and
// when, and that "not yet" right after a change is normal. Too soon (429)
// says how long to wait. No public address, or a login the route table
// refuses, gets no button.
//
// Stand-in API answers only. The dns-check answers are the Go handler's own,
// captured from internal/api's tests with their fake resolver
// (go-answers.json beside this script): status, Retry-After and body, byte
// for byte. Every other /api/ request gets the shapes of the u01 proof
// (docs/proofs/ux-plain-words/u01-point-domain). No panel server, no DNS,
// no dev VM. Names are example.com; addresses are documentation ranges.
//
//   NODE_PATH=/opt/node22/lib/node_modules node dns-check-proof.mjs <origin> <out-dir> <customer-routes.json> <go-answers.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, routesFile, answersFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile || !answersFile) { console.error("usage: node dns-check-proof.mjs <origin> <out-dir> <customer-routes.json> <go-answers.json>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const go = JSON.parse(readFileSync(answersFile, "utf8"));
const dnsRoute = "GET /api/v1/websites/sites/{account_id}/dns-check";
const customerMay = (access) => access === "customerOpen" || access === "ownWebsite" || access === "ownWebsites";
const customerRoutes = Object.keys(table).filter((route) => customerMay(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data -----------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const ids = go._account_ids.body;
const v4 = { type: "A", address: "203.0.113.10" };
const site = (change = {}) => ({
  account_id: ids.site, username: "bakery", domain: "example.com", kind: "wordpress", state: "active",
  https: { on: false, not_after: "" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "http://example.com/", admin_url: "http://example.com/wp-admin/", created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  aliases: [{ name: "www.example.com", https: "waiting_for_dns" }], redirect_count: 0, point_to: v4, ...change,
});
const detail = (s) => ({ ...s, php_versions: ["8.3"], php_installable: [], redirects: [] });

const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "bakery", role: "customer", routes: customerRoutes });
// A customer login whose route table leaves the check out (an older server's).
const customerWithout = session({ username: "bakery", role: "customer", routes: customerRoutes.filter((r) => r !== dnsRoute) });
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

// checks: the Go answers the dns-check route gives, in turn (the last one repeats).
function world(who, s, checks = [], change = {}) {
  return { who, site: s, checks, requests: [], refused: [], unanswered: [], dnsChecks: 0, ...change };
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
    const json = (status, body, headers = {}) => route.fulfill({ status, contentType: "application/json", headers: { "cache-control": "no-store", ...headers }, body: typeof body === "string" ? body : JSON.stringify(body) });
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login" && method === "GET") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (restricted(w.who) && (!customerMay(entry.access) || (w.who.routes && name && !w.who.routes.includes(name)))) { w.refused.push(entry); return json(403, refusal); }
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, hostContact);
    if (path === "/api/v1/platform") return json(200, platformReport);
    if (path === "/api/v1/server") return json(200, serverReport);
    if (path === "/api/v1/services") return json(200, servicesReport);
    if (path === "/api/v1/session/customers" && method === "GET") return json(200, { items: [], capacity: 500 });
    if (path === `/api/v1/websites/sites/${w.site.account_id}/usage`) return json(200, usage);
    if (path === `/api/v1/websites/sites/${w.site.account_id}/backups`) return json(200, backups(w.site));
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [w.site] });
    if (path === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [] });
    if (path === `/api/v1/websites/sites/${w.site.account_id}/dns-check` && method === "GET" && w.checks.length) {
      const answer = w.checks[Math.min(w.dnsChecks, w.checks.length - 1)];
      w.dnsChecks += 1;
      if (w.slow) await new Promise((r) => setTimeout(r, w.slow));
      return json(answer.status, JSON.stringify(answer.body), answer.retry_after ? { "Retry-After": answer.retry_after } : {});
    }
    if (path === `/api/v1/websites/sites/${w.site.account_id}` && method === "GET") {
      if (w.notTheirs) return json(go.customer_other_website.status, JSON.stringify(go.customer_other_website.body));
      return json(200, detail(w.site));
    }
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
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone, timezoneId: "UTC", locale: "en-GB" });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width} ${path}: pageerror: ${e.message}`));
  page.on("console", (msg) => { if (msg.type() === "error" && !/\b(403|404|409|429|503)\b/.test(msg.text())) errors.push(`${width} ${path}: console: ${msg.text()}`); });
  await serve(context, w);
  await page.goto(`${base}${path}`);
  await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {});
  await page.locator(marker.split(",").map((m) => `[data-testid=${m.trim()}]`).join(", ")).first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

// What a person reads: innerText, so separate blocks stay separate words.
const text = (locator) => locator.first().evaluate((el) => (el.innerText ?? el.textContent ?? "").replace(/\s+/g, " ").trim());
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
// The whole page, with no focus ring left from the keyboard checks.
const shot = async (page, name) => {
  await page.evaluate(() => { document.activeElement?.blur?.(); window.scrollTo(0, 0); });
  await page.waitForTimeout(150);
  const file = join(outDir, `${name}.png`);
  await page.screenshot({ path: file, fullPage: true });
  shots.push(file);
};
const height = (locator) => locator.evaluate((el) => Math.round(el.getBoundingClientRect().height));
const checkRequests = (w) => w.requests.filter((r) => r.path.endsWith("/dns-check"));

const domainsPath = (id) => `/websites/sites/${id}/domains`;
const where = "Checked from this server at";
const timingAll = "This is what DNS tells this server. Other places can see an older answer for a few hours after a change.";
const timingNot = "A change can take a few hours to be seen everywhere, so “not yet” right after a change is normal. Check again later.";
const line = (card, index) => card.getByTestId(`dns-main-domain-check-${index}`);

// Press "Check now" (by keyboard when asked) and wait for its outcome.
async function press(page, { keyboard = false } = {}) {
  const button = page.getByTestId("dns-check-now");
  if (keyboard) { await button.focus(); await page.keyboard.press("Enter"); } else await button.click();
  await page.waitForFunction(() => {
    const b = document.querySelector("[data-testid=dns-check-now]");
    return b && !b.disabled && /Check now/.test(b.textContent ?? "");
  }, null, { timeout: 10000 });
  await page.waitForTimeout(100);
}

const cases = [
  ["all here", (role) => [go.admin_all_here]],
  ["one points elsewhere", (role) => [go.admin_one_elsewhere]],
  ["partly here", (role) => [go.admin_partly_here]],
  ["no record yet", (role) => [go.admin_no_record]],
  ["could not be checked", (role) => [role === "admin" ? go.admin_not_checked : go.customer_not_checked]],
  ["too soon (429)", (role) => [go.admin_all_here, go.too_soon]],
];

for (const role of ["admin", "customer"]) {
  for (const width of [390, 1440]) {
    for (const [label, answers] of cases) {
      const tag = `${role} ${width} ${label}`;
      const checks = answers(role);
      const w = world(role === "admin" ? adminSession : customerSession, site(), checks);
      const { context, page } = await open(w, width, domainsPath(ids.site), "domains-section");
      const card = page.getByTestId("point-domain").getByTestId("dns-help");
      await page.getByTestId("point-domain").evaluate((el) => { el.open = true; });
      check(`${tag}: the button is offered on the Main domain's card`, (await card.getByTestId("dns-check-now").count()) === 1 && (await text(card.getByTestId("dns-check-now"))) === "Check now");
      check(`${tag}: nothing is looked up before the button is pressed`, checkRequests(w).length === 0, JSON.stringify(checkRequests(w)));
      check(`${tag}: before a check the card has its general timing line`, (await text(card.getByTestId("dns-help-timing"))) === "A change can take a few hours to reach everyone.");
      if (width === 390) check(`${tag}: the button is at least 44 px tall on touch`, (await height(card.getByTestId("dns-check-now"))) >= 44, String(await height(card.getByTestId("dns-check-now"))));
      // The first case of each role and width uses the keyboard.
      const keyboard = label === "all here";
      if (label === "all here") {
        // Busy state: hold the answer back to see "Checking…".
        w.slow = 600;
        const button = card.getByTestId("dns-check-now");
        await button.focus();
        await page.keyboard.press("Enter");
        await page.waitForTimeout(150);
        check(`${tag}: while it checks the button says so, is not pressable and keeps focus`, (await text(button)) === "Checking…" && await button.evaluate((el) => (el.disabled || el.getAttribute("aria-disabled") === "true") && document.activeElement === el) && (await text(card.getByTestId("dns-check-announcer"))) === "Checking…");
        await page.waitForFunction(() => /Check now/.test(document.querySelector("[data-testid=dns-check-now]")?.textContent ?? ""), null, { timeout: 10000 });
        await page.waitForTimeout(100);
        w.slow = 0;
        check(`${tag}: Enter on the button ran the check, and focus stays on it`, await button.evaluate((el) => document.activeElement === el));
      } else {
        await press(page, { keyboard });
      }
      const sent = checkRequests(w);
      check(`${tag}: one request, GET, the website's id only, no query`, sent.length === 1 && sent[0].method === "GET" && sent[0].path === `/api/v1/websites/sites/${ids.site}/dns-check` && sent[0].search === "", JSON.stringify(sent));
      const body = checks[0].body;
      if (label === "too soon (429)") {
        await press(page);
        const problem = card.getByTestId("dns-check-problem");
        check(`${tag}: a second check at once is refused, said as what happened, why and how long to wait`, (await problem.count()) === 1 && (await text(problem)).startsWith("The domain was not checked.") && (await text(problem)).includes("This website's domain was checked a moment ago. Wait a few seconds, then check again.") && (await text(problem)).includes(`Next step: Wait ${go.too_soon.retry_after} seconds, then check again.`), await text(problem));
        check(`${tag}: it is announced at once (role=alert)`, (await problem.getAttribute("role")) === "alert");
        await problem.locator("summary").click();
        check(`${tag}: Technical details name the request and Retry-After`, (await text(problem.locator("details"))).includes(`GET /api/v1/websites/sites/${ids.site}/dns-check returned HTTP 429 (Too Many Requests); Retry-After ${go.too_soon.retry_after}`), await text(problem.locator("details")));
        check(`${tag}: the last answer stays beside the records`, (await line(card, 0).getAttribute("data-state")) === "points_here" && (await line(card, 1).getAttribute("data-state")) === "points_here");
        check(`${tag}: no "ask your host" for a wait`, !(await text(problem)).includes("your host"), await text(problem));
      } else {
        check(`${tag}: the time and where from`, (await text(card.getByTestId("dns-check-when"))) === `${where} ${body.checked_at.slice(11, 16)}.`, await text(card.getByTestId("dns-check-when")));
        const allHere = body.names.every((n) => n.state === "points_here");
        check(`${tag}: ${allHere ? "what this server sees, and that others may lag" : "“not yet” right after a change is normal"}`, (await text(card.getByTestId("dns-check-timing"))) === (allHere ? timingAll : timingNot), await text(card.getByTestId("dns-check-timing")));
        check(`${tag}: the general timing line gives way to the check's, so it is said once`, (await card.getByTestId("dns-help-timing").count()) === 0);
        const announced = `Checked just now from this server. ${body.names.map((n) => `${n.name}: ${{ points_here: "Points here", partly_here: "Points here and somewhere else", points_elsewhere: "Points somewhere else", no_record: "No record yet", not_checked: "Could not be checked" }[n.state]}.`).join(" ")}`;
        check(`${tag}: the live region says the result`, (await text(card.getByTestId("dns-check-announcer"))) === announced && (await card.getByTestId("dns-check-announcer").getAttribute("role")) === "status", await text(card.getByTestId("dns-check-announcer")));
        // Each record line has its answer, by name.
        const records = await card.getByTestId("dns-record").evaluateAll((els) => els.map((el) => el.getAttribute("data-name")));
        check(`${tag}: each record line carries its own name's answer`, JSON.stringify(records) === JSON.stringify(body.names.map((n) => n.name)) && (await Promise.all(body.names.map(async (n, i) => (await line(card, i).getAttribute("data-state")) === n.state))).every(Boolean));
        for (const [i, n] of body.names.entries()) {
          const said = await text(line(card, i));
          if (n.state === "points_here") check(`${tag}: ${n.name} says "Points here"`, said === "Points here", said);
          if (n.state === "points_elsewhere") check(`${tag}: ${n.name} says "Points somewhere else" with every address DNS gave`, said.startsWith("Points somewhere else") && (await text(line(card, i).getByTestId(`dns-main-domain-check-${i}-addresses`))) === `DNS gave: ${n.addresses.join(", ")}` && said.includes("Set the record shown above"), said);
          if (n.state === "partly_here") check(`${tag}: ${n.name} says it points here and somewhere else, with the addresses`, said.startsWith("Points here and somewhere else") && said.includes(`DNS gave: ${n.addresses.join(", ")}`) && said.includes("some visitors still reach the other server"), said);
          if (n.state === "no_record") check(`${tag}: ${n.name} says "No record yet" and what to add`, said === "No record yet DNS has no address for this name yet. Add the record shown above.", said);
          if (n.state === "not_checked") {
            const why = n.problem === "timeout" ? "DNS did not answer within a few seconds." : "This server could not look the name up.";
            const next = role === "admin" ? "Check again in a minute. If it keeps failing, check that this server can look up names: its DNS servers are set in /etc/resolv.conf." : "Check again in a minute. If it keeps failing, contact HostLelo (your host).";
            check(`${tag}: ${n.name} could not be checked: why (${n.problem}), and ${role === "admin" ? "the admin's step" : "who to ask, by name"}`, said.startsWith("Could not be checked") && said.includes(why) && said.includes(next), said);
            const tech = line(card, i).getByTestId(`dns-main-domain-check-${i}-technical`);
            check(`${tag}: ${n.name}'s Technical details are closed until asked for`, !(await tech.evaluate((el) => el.open)));
            await tech.locator("summary").click();
            check(`${tag}: ${n.name}'s Technical details say the lookup's own words${role === "admin" ? ", with the resolver" : ", without the resolver"}`, (await text(tech)) === `Technical details ${n.technical}` && (role === "admin" ? n.technical.includes(" on 192.0.2.53:53") : !n.technical.includes("192.0.2.53")), await text(tech));
            if (width === 390) check(`${tag}: ${n.name}'s Technical details summary is at least 44 px tall on touch`, (await height(tech.locator("summary"))) >= 44, String(await height(tech.locator("summary"))));
          }
        }
        // u01's keyboard rule: the name's Copy is followed by the value's Copy.
        await card.getByTestId("dns-main-domain-name-0-copy").focus();
        await page.keyboard.press("Tab");
        check(`${tag}: the next Tab after a name's Copy is still its value's Copy`, await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "dns-main-domain-value-0-copy"));
      }
      if (label === "one points elsewhere" && width === 390 && role === "admin") {
        await page.evaluate(() => { document.documentElement.dir = "rtl"; });
        await page.waitForTimeout(150);
        check(`${tag}: right to left: no horizontal scroll, nothing sticks out`, await noOverflow(page) && (await outside(page, "[data-testid=dns-help]")).length === 0, JSON.stringify(await outside(page, "[data-testid=dns-help]")));
        await shot(page, `${role}-${width}-elsewhere-rtl`);
        await page.evaluate(() => { document.documentElement.dir = "ltr"; });
      }
      check(`${tag}: no horizontal scroll`, await noOverflow(page));
      const out = await outside(page, "[data-testid=dns-help]");
      check(`${tag}: nothing sticks out of the card sideways`, out.length === 0, out.join("; "));
      check(`${tag}: every request had a stand-in answer`, w.unanswered.length === 0, w.unanswered.join(", "));
      check(`${tag}: no request the route table refuses`, w.refused.filter((r) => !shellReadings.includes(r.path)).length === 0, JSON.stringify(w.refused));
      await shot(page, `${role}-${width}-${label.replace(/[^a-z0-9]+/g, "-").replace(/-+$/, "")}`);
      await context.close();
    }

    // No public address: no button, no request.
    {
      const tag = `${role} ${width} no public address`;
      const s = site();
      delete s.point_to;
      const w = world(role === "admin" ? adminSession : customerSession, s, [go.no_public_address]);
      const { context, page } = await open(w, width, domainsPath(ids.site), "domains-section");
      const card = page.getByTestId("point-domain").getByTestId("dns-help");
      check(`${tag}: the card says why it cannot show the value`, (await card.getByTestId("dns-help-address").count()) === 1);
      check(`${tag}: no "Check now"`, (await page.getByTestId("dns-check-now").count()) === 0 && (await page.getByTestId("dns-check").count()) === 0);
      await page.waitForTimeout(300);
      check(`${tag}: nothing was looked up`, checkRequests(w).length === 0, JSON.stringify(checkRequests(w)));
      check(`${tag}: every request had a stand-in answer`, w.unanswered.length === 0, w.unanswered.join(", "));
      await shot(page, `${role}-${width}-no-public-address`);
      await context.close();
    }
  }
}

// A customer: the route table refuses the check (no button), and another
// customer's website (404, no card, no button).
for (const width of [390, 1440]) {
  {
    const tag = `customer ${width} route refused`;
    const w = world(customerWithout, site(), [go.admin_all_here]);
    const { context, page } = await open(w, width, domainsPath(ids.site), "domains-section");
    const card = page.getByTestId("point-domain").getByTestId("dns-help");
    check(`${tag}: the card shows the records with the address`, (await card.getByTestId("dns-record").count()) === 2 && (await text(card.getByTestId("dns-record"))).includes("203.0.113.10"));
    check(`${tag}: no "Check now" for a login the route table refuses`, (await page.getByTestId("dns-check-now").count()) === 0);
    await page.waitForTimeout(300);
    check(`${tag}: nothing was asked`, checkRequests(w).length === 0 && w.refused.filter((r) => !shellReadings.includes(r.path)).length === 0, JSON.stringify([checkRequests(w), w.refused]));
    await shot(page, `customer-${width}-route-refused`);
    await context.close();
  }
  {
    const tag = `customer ${width} another customer's website`;
    const w = world(customerSession, site({ account_id: ids.other, domain: "other.example" }), [go.customer_other_website], { notTheirs: true });
    const { context, page } = await open(w, width, domainsPath(ids.other), "websites-problem, domains-problem, site-action-problem");
    const shown = page.locator("[data-testid=websites-problem], [data-testid=domains-problem], [data-testid=site-action-problem]").first();
    say(`OBSERVED  ${tag}: the page shows its problem as ${await shown.getAttribute("data-testid")}`);
    check(`${tag}: the website is not found, said plainly`, (await text(shown)).includes("That website was not found."), await text(shown));
    check(`${tag}: no card and no "Check now"`, (await page.getByTestId("point-domain").count()) === 0 && (await page.getByTestId("dns-check-now").count()) === 0);
    check(`${tag}: nothing was looked up`, checkRequests(w).length === 0, JSON.stringify(checkRequests(w)));
    await page.waitForTimeout(150);
    const file = join(outDir, `customer-${width}-another-website.png`);
    await page.screenshot({ path: file, fullPage: true });
    shots.push(file);
    await context.close();
  }
}

await browser.close();
check("no page errors or unexpected console errors", errors.length === 0, errors.slice(0, 5).join(" | "));
say(`${pass} PASS, ${fail} FAIL; ${shots.length} screenshots in ${outDir}`);
writeFileSync(join(outDir, "transcript.txt"), `${transcript.join("\n")}\n`);
process.exit(fail === 0 ? 0 : 1);
