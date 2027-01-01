// "Try again" on every screen that has it, run by `proof.sh try-again` against
// a panel in the dev VM that runs as sifpanel with the real broker: two PHP
// websites, one of them a customer's with a backup in a stand-in backup
// storage. The browser holds one of the page's requests back and answers it
// with an error, as a busy server does; on each screen the button must show
// that it is trying, keep the focus, start nothing on a second press, and go
// once the answer is there. The last answer is the real server's, except where
// a line below says "a made-up answer": moves from an old server, a mail
// server and AI help, which this VM does not have. It prints no key, link,
// password, code or token.
//   node try-again.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin, guest] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const base = httpsOrigin || origin;
const customer = `bakery${Date.now().toString(36).slice(-4)}`;
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const errors = [];
const inGuest = (...args) => execFileSync(guest, args, { encoding: "utf8", timeout: 600_000 });

// ---- An authenticator app (RFC 6238, the panel's parameters) ------------------

function hotp(secret, counter) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of secret) bits += alphabet.indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(counter));
  const h = createHmac("sha1", key).update(msg).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1000000).padStart(6, "0");
}
// A code works once; the panel takes the next 30 seconds' code too.
const lastStep = new Map();
async function code(secret) {
  // Two seconds late: the VM's clock can be a little behind this one, and the
  // panel refuses a code that is further ahead of its own clock.
  const now = () => Math.floor((Date.now() - 2000) / 30000);
  const next = Math.max(now(), (lastStep.get(secret) ?? 0) + 1);
  while (next > now() + 1) await sleep(500);
  lastStep.set(secret, next);
  return hotp(secret, next);
}
// Sign-ins and confirmations share one limit per login: five tries, then one
// a minute. A person is slower than this script.
const tries = new Map();
async function turn(name) {
  const now = Date.now();
  const last = tries.get(name) ?? { left: 5, at: now };
  let left = Math.min(5, last.left + (now - last.at) / 60000);
  if (left < 1) { await sleep((1 - left) * 60000 + 1000); left = 1; }
  tries.set(name, { left: left - 1, at: Date.now() });
}
const newPassword = () => `proof ${randomBytes(12).toString("hex")}`;

// ---- The panel without a browser ---------------------------------------------

class Client {
  constructor() { this.cookie = ""; this.csrf = ""; }
  async call(method, path, body) {
    const response = await fetch(origin + path, { method, headers: { Origin: origin, "Content-Type": "application/json", ...(this.cookie ? { Cookie: this.cookie, "X-CSRF-Token": this.csrf } : {}) },
      body: method === "GET" ? undefined : JSON.stringify(body ?? {}) });
    const cookie = response.headers.get("set-cookie");
    if (cookie) this.cookie = cookie.split(";")[0];
    const value = await response.json().catch(() => ({}));
    if (value?.csrf_token) this.csrf = value.csrf_token;
    return { status: response.status, value };
  }
}

// ---- Browsers -------------------------------------------------------------------

const host = httpsOrigin ? new URL(httpsOrigin).hostname : "";
const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", ...(host ? [`--host-resolver-rules=MAP ${host} 127.0.0.1`] : [])] });
// The path a message is about, without a query or fragment: a setup link's
// secret is in its fragment.
const whereFrom = (message) => { try { return new URL(message.location().url).pathname; } catch { return ""; } };
async function open(name, viewport = { width: 1440, height: 900 }) {
  const context = await browser.newContext({ viewport, ignoreHTTPSErrors: Boolean(httpsOrigin) });
  const page = await context.newPage();
  page.setDefaultTimeout(90_000);
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503)\b/.test(m.text())) errors.push(`${name}: ${m.text()} ${whereFrom(m)} at ${new Date().toISOString().slice(11, 19)}`); });
  return { name, context, page };
}
async function signIn({ page }, login, path = "/account") {
  await page.goto(base + path);
  await page.getByLabel("Username", { exact: true }).fill(login.name);
  await page.getByLabel("Password", { exact: true }).fill(login.password);
  await turn(login.name);
  await page.getByLabel("6-digit code", { exact: true }).fill(await code(login.secret));
  const answer = page.waitForResponse((r) => r.url().endsWith("/api/v1/session/login"));
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  return (await answer).status();
}
async function setUp({ page }, link, name) {
  await page.goto("about:blank");
  await page.goto(`${base}/setup#${link.split("#")[1]}`);
  const secret = (await page.getByTestId("customer-setup-secret").textContent()).replace(/\s+/g, "");
  const login = { name, password: newPassword(), secret };
  await page.getByLabel("Password", { exact: true }).fill(login.password);
  await page.getByTestId("customer-setup-code").fill(await code(secret));
  await page.getByTestId("customer-setup-submit").click();
  await page.getByTestId("customer-setup-welcome").waitFor();
  return login;
}
// Light and dark, left to right and right to left, at a desktop's and a
// phone's width: nothing runs out at the side.
async function shoot(page, name, { masks = [], part } = {}) {
  const wide = [];
  for (const [width, height] of [[1440, 900], [390, 844]]) for (const theme of ["light", "dark"]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(([dark, dir]) => { document.documentElement.classList.toggle("dark", dark); document.documentElement.dir = dir; }, [theme === "dark", dir]);
    if (part) await part.scrollIntoViewIfNeeded();
    await page.waitForTimeout(250);
    const label = `${width}-${theme}-${dir}-${name}`;
    if (await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('[role="dialog"]')].some((e) => e.scrollWidth > e.clientWidth + 1))) wide.push(label);
    if ((theme === "light") === (dir === "ltr")) await page.screenshot({ path: join(outDir, `${label}.png`), mask: masks });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  check(`${name}: nothing runs out at the side at 1440 and 390 px, light and dark, both directions`, wide.length === 0, wide.join(", "));
}

// ---- One screen -----------------------------------------------------------------

// The server's own words for a busy server (internal/operator WriteError).
const busyServer = { status: 503, contentType: "application/problem+json", body: JSON.stringify({ type: "about:blank", title: "Service Unavailable", status: 503, detail: "The server is busy.", error: "unavailable", authenticated: false }) };
const until = async (ok, ms = 20_000) => { for (const since = Date.now(); Date.now() - since < ms; await sleep(100)) if (await ok()) return true; return false; };
const said = async (part) => (await part.first().innerText().catch(() => "nothing")).replaceAll("\n", " ").slice(0, 200);
// A button can go between two looks at it, so none of them waits for it.
const disabled = (button) => button.getAttribute("aria-disabled", { timeout: 500 }).catch(() => undefined);
const isBusy = async (button) => await disabled(button) === "true" && await button.locator("svg.lucide-loader-circle").count() === 1;
const hasFocus = (button) => button.evaluate((e) => e === document.activeElement);

// Answers what the page asks at a path: "refuse" says that the server is busy,
// "answer" gives ok, or what the real server says. While it holds, a request
// waits for the answer that is set when it lets go.
async function door(page, { at, method = "GET", ok }) {
  const it = { asked: 0, says: "answer", gate: undefined, open: () => {} };
  it.hold = () => { it.gate = new Promise((resolve) => { it.open = () => { it.gate = undefined; resolve(); }; }); };
  const match = (url) => typeof at === "string" ? url.pathname === at : at.test(url.pathname);
  const handler = async (route) => {
    if (route.request().method() !== method) return route.fallback();
    it.asked++;
    await it.gate;
    // The page may have gone, or have given the request up.
    if (it.says === "refuse") return route.fulfill(busyServer).catch(() => {});
    return (ok ? route.fulfill({ json: ok }) : route.continue()).catch(() => {});
  };
  await page.route(match, handler);
  it.close = async () => { it.open(); await page.unroute(match, handler); };
  return it;
}

// A website's own page, its files or its PHP settings come before what is on
// them, and the emulated VM can take longer over those than a page waits. A
// person then presses that Try again first, and so does this, until part is
// there. box is the one that part itself is in. On a busy host the VM has
// needed more than six presses.
async function reached(page, part, box) {
  const first = page.locator(`main [data-testid$="-problem"]${typeof box === "string" ? `:not([data-testid="${box}"])` : ""}`);
  const late = first.getByRole("button", { name: "Try again", exact: true }).first();
  for (let n = 0; n < 20; n++) {
    await part.or(late).first().waitFor({ timeout: 90_000 });
    if (await part.first().isVisible()) return;
    console.log(`  ${await said(first)} Pressing again.`);
    await late.click({ timeout: 20_000 }).catch(() => {});
    await sleep(300);
    await until(async () => await part.first().isVisible() || await disabled(late) !== "true", 30_000);
  }
  await part.first().waitFor({ timeout: 20_000 });
}

const seen = [];
// tryAgain opens a screen whose request at fails, and presses its button: once
// with the server still busy, once with an answer. before brings the page to
// where the request is made and show makes it; box holds the button; done is
// there only once the answer is.
async function tryAgain({ page }, name, { before, show, box, label = "Try again", done, picture, masks = [], ...request }) {
  if (page.isClosed()) return;
  let server;
  try {
    if (before) await before();
    server = await door(page, request);
    server.says = "refuse";
    await show();
    const part = typeof box === "string" ? page.getByTestId(box) : box, again = part.getByRole("button", { name: label, exact: true });
    await reached(page, again, box);
    // The very button that is pressed: one put in its place has lost the focus.
    const pressed = await again.elementHandle();
    const press = async () => {
      server.hold();
      server.asked = 0;
      // A page that reads by itself every few seconds may have just begun to.
      await again.click({ timeout: 5000 }).catch(async () => { server.open(); await sleep(500); server.hold(); server.asked = 0; await again.click({ timeout: 20_000 }); });
      const sent = await until(() => server.asked > 0);
      await sleep(300);
      const shown = await until(() => isBusy(again), 1000), kept = shown && await hasFocus(again), before = server.asked;
      return { sent, shown, kept, before };
    };
    const first = await press();
    if (picture) await page.screenshot({ path: join(outDir, `trying-${picture}.png`), mask: masks });
    if (first.shown) await again.click({ force: true }); // where the button is, as an impatient person does
    await sleep(700);
    check(`${name}: while it tries, the button shows it, keeps the focus, and a second press starts nothing`, first.sent && first.shown && first.kept && server.asked === first.before && await isBusy(again),
      `sent ${first.sent}, busy ${first.shown}, focus ${first.kept}, requests ${first.before} then ${server.asked}`);
    server.open();
    const offered = await until(async () => await again.count() === 1 && await disabled(again) !== "true");
    const same = offered && await pressed.evaluate((e) => e.isConnected && e === document.activeElement).catch(() => false);
    check(`${name}: still no answer, so the problem stays, with the same button and the focus on it`, offered && same, `offered ${offered}, the same button with the focus ${same}: ${await said(part)}`);
    let gone = false;
    // The emulated VM can take longer than a page waits; a person presses again.
    for (let n = 0; n < 4 && !gone; n++) {
      if (n > 0) console.log(`  ${await said(part)} Pressing again.`);
      const next = await press();
      if (n === 0 && !next.shown) check(`${name}: the next press shows that it tries, too`, false, `sent ${next.sent}`);
      server.says = "answer";
      server.open();
      await until(async () => await disabled(again) !== "true", 90_000);
      gone = await until(async () => await again.count() === 0, 1500);
    }
    if (gone && done) await done.first().waitFor({ timeout: 20_000 }).catch(() => {});
    check(`${name}: the answer takes the problem away`, gone && (!done || await done.first().isVisible()), await said(gone ? page.locator("main") : part));
    seen.push(name);
  } catch (error) {
    check(`${name}: the screen was reached`, false, String(error?.message ?? error).split("\n").slice(0, 3).join(" "));
    await page.screenshot({ path: join(outDir, `stopped-${name.replace(/[^a-z0-9]+/gi, "-")}.png`), mask: masks }).catch(() => {});
  } finally {
    await server?.close().catch(() => {});
  }
}

// ---- Made-up answers: an old server, its moves, a mail server, AI help --------------

const hex = (c) => c.repeat(32);
const now = () => new Date().toISOString().replace(/\.\d+/, "");
const hostKey = { type: "ssh-ed25519", fingerprint: "SHA256:proofproofproofproofproofproofproofproofpro" };
const oldServer = (id, change = {}) => ({ id, host: "old.example.net", port: 22, key_line: `ssh-ed25519 AAAA sifruno-migration-${id}`, install_command: "echo proof", host_keys: [hostKey], pinned_fingerprint: "", via: "whm", expires_at: new Date(Date.now() + 86_400_000).toISOString(), ...change });
const moveSteps = [["source", "Read the website on the old server"], ["php", "Install the site's PHP version"], ["account", "Create the hosting account"], ["web", "Put the site live with PHP"], ["files", "Copy the website's files"], ["database", "Copy the databases"],
  ["cron", "Copy the scheduled jobs"], ["ssl", "Copy the website's certificate"], ["verify", "Compare the copy with the old site"], ["key", "Remove the migration key from the old server"]];
const moveJob = (id, user) => ({ job: { id, kind: "migration", domain: `${user}.example.com`, username: user, php_version: "", state: "running", actor: "admin", created_at: now(), updated_at: now(), error: null, result: null,
  steps: moveSteps.map(([name, title], i) => ({ name, title, state: i < 4 ? "done" : i === 4 ? "running" : "pending", message: "", technical: "", started_at: "", finished_at: "" })),
  migration: { source: hex("e"), source_host: "old.example.net", source_user: user, tier: "", php_source: "ea-php83", wordpress: false, databases: [], database_users: [], tables: [], notes: [], verify: null, gate: "closed", accepted: null, address: "203.0.113.10", dns: [], key_removed: false, activity: [], certificate: null } } });
const oldAccount = (user) => ({ user, domain: `${user}.example.com`, disk_used_mib: 12, disk_limit_mib: 0, suspended: false });
const mailbox = { name: "info", state: "ready", password: "old", copy: { state: "done", found: 10, copied: 9, not_copied: 1, added: 0, started_at: "2026-12-26T09:00:00Z", changed_at: "2026-12-26T10:05:00Z" } };
const emailOf = (account_id, domain) => ({ account_id, revision: 7, live: true, available: true, domain, hosted: true, mail_host: "mail.proof.test", allowance_mb: 2048, mailboxes: [{ name: "info", quota_mb: 1024, used_bytes: 5, created_at: "2026-12-25T10:00:00Z" }],
  forwarders: [], catch_all: "", version: "0a".repeat(16), records: [], dns: { state: "elsewhere" }, recent: [] });

try {
  step("1. Two websites, a customer, and a backup");
  const admin = new Client();
  check("the access key signs in on the server", (await admin.call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const root = { name: "admin", password: newPassword(), secret: (await admin.call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret };
  check("the admin is set up", (await admin.call("POST", "/api/v1/session/setup/admin", { username: "admin", password: root.password, totp_code: await code(root.secret) })).status < 300);
  const waitFor = async (path, over, minutes = 15) => {
    let value;
    for (const since = Date.now(); Date.now() - since < minutes * 60_000; await sleep(3000)) { value = (await admin.call("GET", path)).value; if (over(value)) break; }
    return value;
  };
  let setupJob = "";
  const makeWebsite = async (domain) => {
    const started = await admin.call("POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" });
    setupJob = started.value.job?.id ?? "";
    const made = setupJob ? await waitFor(`/api/v1/websites/jobs/${setupJob}`, (v) => ["succeeded", "failed"].includes(v.job?.state)) : undefined;
    check(`the website ${domain} is made`, made?.job?.state === "succeeded", JSON.stringify(started.value).slice(0, 200));
    return (await admin.call("GET", "/api/v1/websites/sites")).value.sites.find((s) => s.domain === domain);
  };
  const domain = makeSite.replace(/^make:/, "");
  const site = await makeWebsite(domain);
  await makeWebsite(`other-${domain}`);
  const storage = (await admin.call("GET", "/api/v1/websites/backup-storage")).value;
  // On a VM that had backup storage before, the copy of the server's own
  // settings may be running: the panel says to try again after it.
  const place = { host: "127.0.0.1", port: 22, user: "sifbackup", path: `/srv/sifruno-backup-target/try-${Date.now().toString(36)}`, known_hosts: inGuest("storage", storage.public_key).trim() };
  let saved;
  for (let n = 0; n < 60; n++) { saved = await admin.call("POST", "/api/v1/websites/backup-storage", place); if (saved.status !== 409) break; await sleep(5000); }
  check("the admin sets up backup storage", saved.status === 200, `${saved.status} ${saved.value.detail ?? ""}`);
  const siteAPI = `/api/v1/websites/sites/${site.account_id}`, sitePage = `${base}/websites/sites/${site.account_id}`;
  await admin.call("POST", `${siteAPI}/backups`, {});
  const backups = await waitFor(`${siteAPI}/backups`, (v) => !v.running && v.snapshots?.length > 0);
  check("the website has a backup", backups?.snapshots?.length > 0, JSON.stringify(backups).slice(0, 300));
  const made = await admin.call("POST", "/api/v1/session/customers", { username: customer, websites: [site.account_id] });
  check("the admin makes a login for the customer", made.status === 200 && /\/setup#/.test(made.value.setup_link), `${made.status} ${made.value.error ?? ""}`);

  step("2. The customer's setup link and Account page");
  const c = await open("the customer's browser");
  const link = made.value.setup_link.split("#")[1];
  await tryAgain(c, "the setup link", { at: "/api/v1/session/customer-setup/begin", method: "POST", box: "customer-setup-problem", done: c.page.getByTestId("customer-setup-code"), picture: "setup-link", show: () => c.page.goto(`${base}/setup#${link}`) });
  const mine = await setUp(c, made.value.setup_link, customer);
  check("the customer's login is set up", Boolean(mine.secret));
  await tryAgain(c, "passkeys", { at: "/api/v1/session/passkeys", box: "passkeys-load-problem", picture: "passkeys", show: () => c.page.goto(`${base}/account`) });
  await tryAgain(c, "people who sign in", { at: "/api/v1/session/people", box: "people-problem", show: () => c.page.goto(`${base}/account`) });
  await tryAgain(c, "a customer's own sessions", { at: "/api/v1/session/sessions", box: "own-sessions-problem", show: () => c.page.goto(`${base}/account`) });
  await tryAgain(c, "a customer's Home", { at: "/api/v1/websites/sites", box: "customer-home-problem", show: () => c.page.goto(`${base}/`) });
  await tryAgain(c, "a customer's log", { at: `${siteAPI}/logs/access`, box: "log-problem", done: c.page.getByTestId("log-summary"), picture: "log", show: () => c.page.goto(`${sitePage}/logs`) });

  step("3. An admin's lists and server pages");
  const a = await open("the admin's browser");
  const adminLogin = await signIn(a, root, "/");
  check("the admin signs in in a browser", adminLogin === 200, String(adminLogin));
  const p = a.page, go = (path) => () => p.goto(base + path), sites = "/api/v1/websites/sites", jobs = "/api/v1/websites/jobs", plans = "/api/v1/websites/plans", logins = "/api/v1/session/customers";
  await tryAgain(a, "the websites on Home", { at: sites, box: "home-websites", done: p.getByTestId("home-websites").getByText(domain, { exact: true }), picture: "home", show: go("/") });
  await tryAgain(a, "the server's readings", { at: "/api/v1/server", box: "data-problem", show: go("/server/storage") });
  await tryAgain(a, "the panel's own records", { at: "/api/v1/trail", box: "data-problem", show: go("/activity") });
  await tryAgain(a, "the list of websites", { at: sites, box: "websites-problem", done: p.getByText(domain, { exact: true }), show: go("/websites") });
  await tryAgain(a, "a new website's setup", { at: `${jobs}/${setupJob}`, box: "job-problem", show: go(`/websites/jobs/${setupJob}`) });
  await tryAgain(a, "choosing a website for Files", { at: sites, box: "files-sites-problem", show: go("/websites/files") });
  await tryAgain(a, "the plans", { at: plans, box: "plans-problem", show: go("/customers/plans") });
  await tryAgain(a, "the plans on New website", { at: plans, box: "plan-choice-problem", show: go("/websites/new") });
  await tryAgain(a, "the customers", { at: logins, box: "customers-problem", done: p.getByText(customer, { exact: true }), show: go("/customers") });
  await tryAgain(a, "the plans for a reseller", { at: plans, box: "reseller-plans-problem", done: p.getByTestId("reseller-no-plan"), before: async () => { await go("/customers")(); await p.locator(`[data-testid="login-row"][data-username="${customer}"]`).getByTestId("login-actions").click(); }, show: async () => {
    // Its plans are asked for only when it may make websites.
    await p.getByTestId("open-reseller").click();
    await p.getByTestId("reseller-websites").fill("1");
  } });
  await tryAgain(a, "the sessions", { at: "/api/v1/session/sessions", box: "access-problem", done: p.getByTestId("access-count"), show: go("/security") });
  await tryAgain(a, "the admins", { at: "/api/v1/session/admins", box: "admins-problem", show: go("/security/admins") });
  await tryAgain(a, "updates", { at: "/api/v1/updates", box: "updates-problem", done: p.getByTestId("updates-installed"), show: go("/updates") });

  step("4. An admin's website");
  await tryAgain(a, "a website", { at: siteAPI, box: "websites-problem", done: p.getByTestId("website-domain"), show: () => p.goto(sitePage) });
  await tryAgain(a, "whose website it is", { at: logins, box: "website-customers", done: p.getByTestId("website-customer"), show: () => p.goto(sitePage) });
  await tryAgain(a, "changing a website's customers", { at: logins, box: "change-customers-problem", done: p.getByTestId("pick-customer"), before: async () => { await p.goto(sitePage); await reached(p, p.getByTestId("change-customers")); }, show: () => p.getByTestId("change-customers").click() });
  await tryAgain(a, "switching to another website", { at: sites, box: "website-switcher-failed", done: p.getByTestId("website-switcher-filter"), picture: "switcher", show: async () => { await p.goto(sitePage); await reached(p, p.getByTestId("website-switcher")); await p.getByTestId("website-switcher").click(); } });
  await tryAgain(a, "a folder in Files", { at: `${siteAPI}/files`, box: "files-problem", done: p.getByRole("link", { name: "public_html" }), show: () => p.goto(`${sitePage}/files`) });
  // By way of another page: from Files itself a link with only another # does
  // not load the page again.
  await tryAgain(a, "SFTP access", { at: `${siteAPI}/sftp-keys`, box: "sftp-problem", done: p.getByTestId("sftp-username"), show: async () => { await p.goto(sitePage); await p.goto(`${sitePage}/files#sftp-access`); } });
  await tryAgain(a, "cron jobs", { at: `${siteAPI}/cron`, box: "cron-problem", done: p.getByTestId("cron-empty"), show: () => p.goto(`${sitePage}/cron`) });
  await tryAgain(a, "PHP settings", { at: `${siteAPI}/php-settings`, box: "php-settings-read-problem", show: () => p.goto(`${sitePage}/settings`) });
  await tryAgain(a, "a website's plan", { at: plans, box: "site-plan-problem", show: () => p.goto(`${sitePage}/settings`) });
  await tryAgain(a, "a website's limits", { at: "/api/v1/accounts", box: "limits-plan-problem", before: async () => { await p.goto(`${sitePage}/settings`); await reached(p, p.getByTestId("change-limits")); }, show: () => p.getByTestId("change-limits").click() });
  await tryAgain(a, "AI help by itself", { at: `/api/v1/ai-help/websites/${site.account_id}/automatic`, box: "ai-automatic-read-problem", show: () => p.goto(`${sitePage}/settings`) });

  step("5. Backups");
  await tryAgain(a, "backup storage", { at: "/api/v1/websites/backup-storage", box: "backup-storage-problem", done: p.getByTestId("old-websites"), show: go("/server/backups") });
  const password = p.locator('[data-testid="show-password-problem"] ~ *, code');
  // Once the password was said to be saved, the panel never shows it again: on
  // a VM whose storage an earlier proof set up, both answers are made up.
  const kept = (await admin.call("GET", "/api/v1/websites/backup-storage")).value;
  const unsaved = kept.password_saved ? await door(p, { at: "/api/v1/websites/backup-storage", ok: { ...kept, password_saved: false } }) : undefined;
  if (unsaved) console.log("  The password was saved in an earlier proof: made-up answers for the next step.");
  await tryAgain(a, "showing the backup password", { at: "/api/v1/websites/backup-storage/password", method: "POST", ok: unsaved && { password: randomBytes(32).toString("base64url") }, box: "show-password-problem", masks: [password], before: async () => { await go("/server/backups")(); await reached(p, p.getByTestId("show-password")); }, show: () => p.getByTestId("show-password").click() });
  await unsaved?.close();
  await tryAgain(a, "a lost server's websites", { at: "/api/v1/websites/backup-storage/old-websites", box: "old-websites-problem", done: p.getByTestId("old-websites-status").filter({ hasText: "holds no backup" }), before: async () => { await go("/server/backups")(); await p.getByTestId("old-websites").locator("summary").first().click(); await reached(p, p.getByTestId("find-old-websites")); }, show: () => p.getByTestId("find-old-websites").click() });
  const browse = async () => { await p.getByTestId("backup-menu").first().click(); await p.getByTestId("browse-snapshot").click(); };
  await tryAgain(a, "the files in a backup", { at: `${siteAPI}/backups/files`, box: "backup-files-problem", done: p.getByTestId("backup-files-dialog").getByRole("list").last(), picture: "backup-files", before: async () => { await p.goto(`${sitePage}/backups`); await reached(p, p.getByTestId("backup-menu")); }, show: browse });
  // A folder that failed once is read again when it is opened again: what it
  // failed with then is over.
  const files = await door(p, { at: `${siteAPI}/backups/files` }), dialog = p.getByTestId("backup-files-dialog"), folder = dialog.getByRole("button", { name: "public_html", exact: true });
  files.says = "refuse";
  await p.goto(`${sitePage}/backups`);
  await reached(p, p.getByTestId("backup-menu"));
  await browse();
  await p.getByTestId("backup-files-problem").waitFor();
  files.says = "answer";
  await dialog.getByRole("button", { name: "Go to the home folder" }).click();
  await folder.waitFor({ timeout: 90_000 });
  files.hold(); files.asked = 0;
  await folder.click();
  await until(() => files.asked > 0);
  await sleep(500);
  check("a folder in a backup that failed, opened again: the old problem is not shown while it is read", files.asked === 1 && await p.getByTestId("backup-files-problem").count() === 0, await said(dialog));
  await files.close();

  step("6. Moves from an old server (a made-up answer)");
  await tryAgain(a, "recent moves (the real answer)", { at: jobs, box: "move-history-read-problem", done: p.getByTestId("move-history-empty"), show: go("/websites/move") });
  await tryAgain(a, "a move", { at: `${jobs}/${hex("d")}`, ok: moveJob(hex("d"), "gamma"), box: "move-problem", done: p.getByTestId("move-job"), picture: "move", show: go(`/websites/move/${hex("d")}`) });
  await tryAgain(a, "an open connection to an old server", { at: `/api/v1/websites/migrations/sources/${hex("e")}`, ok: { source: oldServer(hex("e")) }, box: "move-problem", done: p.getByText(hostKey.fingerprint), show: go(`/websites/move?from=cpanel&source=${hex("e")}`) });

  // A list of two websites that this browser kept, as after a reload.
  const listed = () => JSON.stringify({ host: "old.example.net", address: "https://old.example.net:2087", ssh_port: "22", started: now(), stopping: false, items: ["alpha", "beta"].map((user) => ({ user, domain: `${user}.example.com`, state: "waiting" })) });
  await p.evaluate(([key, value]) => localStorage.setItem(key, value), ["sifruno.move-queue.v1", listed()]);
  const id = hex("e"), typed = "PROOFproofPROOF0123456789";
  const whm = await door(p, { at: "/api/v1/websites/migrations/whm", method: "POST", ok: { source: oldServer(id), accounts: ["alpha", "beta"].map(oldAccount), certificate: { fingerprint: Array(32).fill("AB").join(":"), trusted: true, subject: "old.example.net", issuer: "Proof", not_after: "2027-12-25T10:00:00Z" } } });
  const pinned = await door(p, { at: `/api/v1/websites/migrations/sources/${id}/host-key`, method: "POST", ok: { source: oldServer(id, { pinned_fingerprint: hostKey.fingerprint }) } });
  const read = await door(p, { at: `${jobs}/${hex("a")}`, ok: moveJob(hex("a"), "alpha") });
  await go("/websites/move?from=cpanel")();
  const token = p.getByTestId("move-queue-secret"), connect = p.getByTestId("move-queue-connect");
  await token.fill(typed);
  whm.says = "refuse"; whm.hold();
  await connect.click();
  await until(() => whm.asked === 1);
  await sleep(500);
  check("the next website's WHM login: the form stays while it connects, and the button shows it and keeps the focus", await connect.isVisible() && await connect.getAttribute("aria-disabled") === "true" && /Connecting/.test(await connect.innerText()) && await hasFocus(connect), await said(p.getByTestId("move-queue")));
  whm.open();
  await p.getByTestId("move-queue-login").getByRole("alert").waitFor().catch(() => {});
  check("the old server does not answer: the problem is said, and the login that was typed is still there", await token.count() === 1 && await token.inputValue() === typed && /Try again/.test(await connect.innerText()), await said(p.getByTestId("move-queue")));
  whm.says = "answer";
  await connect.click();
  await p.getByTestId("move-queue-confirm-fp").waitFor();
  await tryAgain(a, "starting the next website of a list", { at: "/api/v1/websites/migrations", method: "POST", ok: moveJob(hex("a"), "alpha"), box: p.getByTestId("move-queue"), done: p.locator('[data-testid="move-queue-lines"] [data-user="alpha"][data-state="copying"]'), picture: "move-list", show: () => p.getByTestId("move-queue-confirm-fp").click() });

  // The same list again. "Stop after this one" is pressed in another tab while
  // this one tries a refused start again.
  await p.evaluate(([key, value]) => localStorage.setItem(key, value), ["sifruno.move-queue.v1", listed()]);
  const start = await door(p, { at: "/api/v1/websites/migrations", method: "POST" });
  const ended = await door(p, { at: `/api/v1/websites/migrations/sources/${id}/cancel`, method: "POST", ok: { removed_from_source: true, detail: "" } });
  start.says = "refuse";
  await go("/websites/move?from=cpanel")();
  await token.fill(typed);
  await connect.click();
  await p.getByTestId("move-queue-confirm-fp").click();
  const retryStart = p.getByTestId("move-queue-retry");
  await retryStart.waitFor();
  start.hold(); start.asked = 0;
  await retryStart.click();
  await until(() => start.asked === 1);
  const other = await a.context.newPage();
  await other.goto(`${base}/`);
  await other.evaluate((key) => { const list = JSON.parse(localStorage.getItem(key)); localStorage.setItem(key, JSON.stringify({ ...list, stopping: true, items: list.items.map((i) => ({ ...i, state: "stopped" })) })); }, "sifruno.move-queue.v1");
  await other.close();
  await sleep(500);
  const early = ended.asked;
  start.open();
  await until(() => ended.asked > 0);
  check("a list stopped in another tab while a refused start is tried again: the connection is ended, so its key leaves the old server", early === 0 && ended.asked === 1 && await retryStart.count() === 0, `ended ${early} then ${ended.asked} times`);
  await start.close(); await ended.close();
  await p.evaluate((key) => localStorage.removeItem(key), "sifruno.move-queue.v1");
  await p.goto(`${base}/`);
  for (const one of [whm, pinned, read]) await one.close();

  step("7. Old mail and AI help (a made-up answer)");
  const email = await door(p, { at: `${siteAPI}/email`, ok: emailOf(site.account_id, domain) });
  const record = { account_id: site.account_id, revision: 7, domain, offered: true, source_host: "old.example.net", mailboxes: [mailbox] };
  await tryAgain(a, "the mailboxes that were moved", { at: `${siteAPI}/email/move`, ok: record, box: "mail-move-record-problem", done: p.getByTestId("mail-copy-details"), show: () => p.goto(`${base}/email?site=${site.account_id}`) });
  const moved = await door(p, { at: `${siteAPI}/email/move`, ok: record });
  await tryAgain(a, "what was not copied of a mailbox", { at: `${siteAPI}/email/move/report/info`, ok: { name: "info", not_copied: [{ folder: "INBOX", date: "2026-12-26T10:05:00Z", bytes: 60e6, reason: "too_large" }], folders: [] }, box: "mail-copy-report-problem", done: p.getByTestId("mail-copy-reason"),
    before: async () => { await p.goto(`${base}/email?site=${site.account_id}`); await p.getByTestId("mail-copy-details").waitFor(); }, show: () => p.getByTestId("mail-copy-details").click() });
  // The connection to the old server, opened again after a reload, and the
  // look at its mailboxes that follows.
  const box = { name: "sales", status: "free", used_bytes: 5e6, quota_bytes: 0, size_mb: 1024, password: "old", problem: "", suspended: false, format: "", missing: 0 };
  const opened = { source: oldServer(id, { pinned_fingerprint: hostKey.fingerprint }) }, looked = { domain, source_host: "old.example.net", source_user: "alpha", mailboxes: [box], others: [], account_bytes: 5e6, passwords_unread: false };
  const source = `/api/v1/websites/migrations/sources/${id}`, emailPage = () => p.goto(`${base}/email?site=${site.account_id}&source=${id}`);
  const looks = await door(p, { at: `${siteAPI}/email/move/look`, method: "POST", ok: looked });
  await tryAgain(a, "the connection to an old mail server", { at: source, ok: opened, box: "mail-move-problem", done: p.getByTestId("mail-move-connected"), show: emailPage });
  await looks.close();
  const connection = await door(p, { at: source, ok: opened });
  await tryAgain(a, "the mailboxes on an old mail server", { at: `${siteAPI}/email/move/look`, method: "POST", ok: looked, box: "mail-move-problem", done: p.getByTestId("mail-move-connected"), picture: "old-mailboxes", show: emailPage });
  await connection.close(); await moved.close(); await email.close();
  const helps = await door(p, { at: "/api/v1/ai-help", ok: { on: true, kind: "claude", address: "", model: "proof", key_saved: true, service: "Claude (Anthropic)", local: false, revision: 1, automatic: [] } });
  const log = await door(p, { at: `${siteAPI}/logs/error`, ok: { kind: "error", lines: ["PHP Warning: proof"], truncated: false, size_bytes: 18, missing: false } });
  await tryAgain(a, "the text for AI help", { at: `/api/v1/ai-help/websites/${site.account_id}/preview`, method: "POST", ok: { id: hex("b"), text: "PHP Warning: proof", lines: 1, service: "Claude (Anthropic)", model: "proof", local: false }, label: "Show the text again", box: "explain-problem", done: p.getByTestId("explain-text"),
    before: async () => { await p.goto(`${sitePage}/logs`); await reached(p, p.getByTestId("log-tab-error")); await p.getByTestId("log-tab-error").click(); await p.getByTestId("explain-errors").waitFor(); }, show: () => p.getByTestId("explain-errors").click() });
  await helps.close(); await log.close();

  step("8. The button in both themes, both directions, and on a phone");
  const held = await door(c.page, { at: "/api/v1/session/passkeys" });
  held.says = "refuse";
  await c.page.goto(`${base}/account`);
  const passkeys = c.page.getByTestId("passkeys-load-problem"), again = passkeys.getByRole("button", { name: "Try again", exact: true });
  await again.waitFor();
  held.hold();
  await again.click();
  await until(() => isBusy(again));
  await shoot(c.page, "account-trying-again", { part: passkeys });
  await held.close();

  step("9. A setup step that expired");
  // What a setup has begun is in the panel's memory only, so a panel that
  // starts again knows the link but not the step.
  const second = await admin.call("POST", "/api/v1/session/customers", { username: `${customer}-two`, websites: [site.account_id] });
  check("the admin makes a second login", second.status === 200, `${second.status} ${second.value.detail ?? ""}`);
  await c.context.close(); await a.context.close(); // the panel stops for a moment
  const s = await open("the second person's browser");
  await s.page.goto(`${base}/setup#${second.value.setup_link.split("#")[1]}`);
  const secretText = s.page.getByTestId("customer-setup-secret"), firstSecret = (await secretText.textContent()).replace(/\s+/g, "");
  console.log(`  ${inGuest("restart").trim().replace(/, told.*/, "")}`);
  const theirs = newPassword(), submit = s.page.getByTestId("customer-setup-submit"), problem = s.page.getByTestId("customer-setup-problem"), expired = s.page.getByTestId("customer-setup-expired");
  await s.page.getByLabel("Password", { exact: true }).fill(theirs);
  await s.page.getByTestId("customer-setup-code").fill(await code(firstSecret));
  const finish = await door(s.page, { at: "/api/v1/session/customer-setup/finish", method: "POST" });
  finish.says = "refuse";
  await submit.click();
  await problem.waitFor();
  check("a setup that could not finish offers no new entry for the app: the one that was added stays, and so does Finish setup", await problem.getByRole("button").count() === 0 && (await secretText.textContent()).replace(/\s+/g, "") === firstSecret && await submit.isEnabled(), await said(problem));
  await finish.close();
  const begin = await door(s.page, { at: "/api/v1/session/customer-setup/begin", method: "POST" });
  begin.says = "refuse";
  await s.page.getByTestId("customer-setup-code").fill(await code(firstSecret));
  await submit.click();
  const retry = problem.getByRole("button", { name: "Try again", exact: true });
  await retry.waitFor();
  check("the step expired and the new entry does not come: the old entry is gone, and nothing speaks of a new one yet", await secretText.count() === 0 && await expired.count() === 0, await said(s.page.locator("main")));
  begin.says = "answer";
  await retry.click();
  await secretText.waitFor({ state: "attached" });
  await sleep(2000);
  await begin.close();
  const nextSecret = (await secretText.textContent()).replace(/\s+/g, "");
  check("the panel says that the setup step expired, beside the new entry for the app", nextSecret !== firstSecret && await expired.isVisible() && /The setup step expired/.test(await expired.innerText()) && /new entry below/.test(await expired.innerText()) && await problem.count() === 0, await said(expired));
  await s.page.screenshot({ path: join(outDir, "setup-expired.png"), mask: [s.page.getByTestId("customer-setup-qr")], maskColor: "#cfdad8" }); // the key is folded away
  await s.page.getByLabel("Password", { exact: true }).fill(theirs);
  await s.page.getByTestId("customer-setup-code").fill(await code(nextSecret));
  await s.page.getByTestId("customer-setup-submit").click();
  await s.page.getByTestId("customer-setup-welcome").waitFor();
  check("with the new entry the setup finishes, and the message is gone", await expired.count() === 0);

  console.log(`\n${seen.length} screens pressed: ${seen.join(", ")}.`);
  check("no page reports a script error", errors.length === 0, errors.join(" | "));
} catch (error) {
  check("the run finished", false, String(error?.stack ?? error).slice(0, 600));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`), mask: [page.getByTestId("customer-setup-secret"), page.locator("code")] }).catch(() => {});
} finally {
  await browser.close();
}
console.log(failed ? `\n${failed} check(s) FAILED` : "\nall checks passed");
process.exit(failed ? 1 : 0);
