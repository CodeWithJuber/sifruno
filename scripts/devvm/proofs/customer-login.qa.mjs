// Browser checks for customer logins, run by `proof.sh customer-login`
// against a panel in the dev VM that runs as sifpanel with the real broker.
// It reads the panel state's operator key for first-run setup and never
// prints it; the admin's and the customer's passwords, their authenticator
// keys and the customer's setup link exist only in this process.
//   node customer-login.qa.mjs <origin> <key-file> <out-dir> <sites> [chrome-executable] [https-origin] [guest-command]
// sites is "make:<domain>" to have the wizard make two PHP sites,
// a.<domain> and b.<domain>, or "existing" to use the first two websites the
// panel lists. With https-origin the customer works over the HTTPS listener,
// as from its own computer; its host name is mapped to 127.0.0.1. With
// guest-command (panel-screens.guest.sh in the VM) the customer also
// restores its website: "storage KEY" lets the broker's KEY into the
// stand-in backup storage there and prints its host key; "page DOMAIN PATH"
// prints what a visitor of the website gets.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { readFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, sitesMode, chrome, httpsOrigin, guestCommand] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const key = readFileSync(keyFile, "utf8").trim();
const run = Date.now().toString(36).slice(-5);
const customer = `qacust${run}`;
const adminPassword = `qa admin ${randomBytes(12).toString("hex")}`;
const customerPassword = `qa customer ${randomBytes(12).toString("hex")}`;
const customerNewWords = `qa customer new ${randomBytes(12).toString("hex")}`;
const customerOrigin = httpsOrigin || origin;
const checks = [];
const errors = [];
const check = (name, ok, detail = "") => { checks.push({ name, ok: Boolean(ok) }); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const path = (page) => new URL(page.url()).pathname;
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);

// RFC 6238 with the panel's parameters, to act as the authenticator apps.
function base32(s) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of s) bits += alphabet.indexOf(c).toString(2).padStart(5, "0");
  const out = [];
  for (let i = 0; i + 8 <= bits.length; i += 8) out.push(parseInt(bits.slice(i, i + 8), 2));
  return Buffer.from(out);
}
function totp(secret, step) {
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(step));
  const h = createHmac("sha1", base32(secret)).update(msg).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1000000).padStart(6, "0");
}
const stepNow = () => Math.floor(Date.now() / 30000);
const nextStep = async (used) => { while (stepNow() <= used) await sleep(1000); return stepNow(); };

// A JSON request from the page, with the session's CSRF token for a change.
const call = (page, method, url, body) => page.evaluate(async ({ method, url, body }) => {
  const headers = { Accept: "application/json" };
  if (method !== "GET") {
    const session = await (await fetch("/api/v1/session")).json();
    headers["Content-Type"] = "application/json";
    headers["X-CSRF-Token"] = session.csrf_token;
  }
  const response = await fetch(url, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  return { status: response.status, text: await response.text() };
}, { method, url, body });

// The website's Backups with fn's condition met, asked every 5 seconds.
async function backupsUntil(page, accountId, what, fn) {
  const since = Date.now();
  let last = {};
  while (Date.now() - since < 15 * 60 * 1000) {
    const answer = await call(page, "GET", `/api/v1/websites/sites/${accountId}/backups`);
    if (answer.status === 200 && fn(last = JSON.parse(answer.text))) return last;
    await sleep(5000);
  }
  check(what, false, `not within 15 minutes: ${JSON.stringify({ running: last.running, last_backup: last.last_backup, last_restore: last.last_restore })}`);
  return last;
}

// The menu of a website's panel, for a customer.
const websiteMenu = "Overview,Files,Databases,Domains and SSL,Protection,Email,Backups,Cron jobs,Logs,Settings";
// The controls only an admin may use, counted on the pages that carry them:
// Websites (with Move a website here since eb09a4b), one website's
// Settings page and its Backups page.
async function controlsOn(page, base, accountId) {
  const counts = {};
  const count = async (...ids) => { for (const id of ids) counts[id] = await page.getByTestId(id).count(); };
  await page.goto(base + "/websites");
  await shows(page, page.getByTestId("websites-count").filter({ hasText: "website" }));
  await count("new-website-link", "move-website-link", "menu-more");
  await page.goto(base + `/websites/sites/${accountId}/settings`);
  await shows(page, "site-settings");
  await count("site-action-php", "use-current-folder", "change-state", "delete-website");
  await page.goto(base + `/websites/sites/${accountId}/backups`);
  // The backups, or the problem that says why they could not be read.
  await page.locator('[data-testid="site-backups"][data-account-id], [data-testid="backups-problem"]').first().waitFor({ timeout: 60_000 });
  await count("back-up-now", "drill-now", "go-backup-storage");
  return counts;
}

const remoteHost = httpsOrigin ? new URL(httpsOrigin).hostname : "";
const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), ...(remoteHost ? { args: [`--host-resolver-rules=MAP ${remoteHost} 127.0.0.1`] } : {}) });
const open = [];
async function context(viewport = { width: 1440, height: 900 }) {
  const ctx = await browser.newContext({ viewport, ignoreHTTPSErrors: Boolean(httpsOrigin) });
  const page = await ctx.newPage();
  open.push(page);
  page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
  // Refusals are what this proof checks; the browser logs each one.
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429)\b/.test(m.text())) errors.push(`console: ${m.text()}`); });
  // A page asks again by itself after these, so the transcript says why it waited.
  page.on("response", async (r) => {
    if (r.request().method() !== "GET") return;
    const files = /\/files$/.test(new URL(r.url()).pathname);
    if (r.status() !== 409 && r.status() < (files ? 400 : 500)) return;
    const why = await r.json().then((v) => v.detail, () => "");
    console.log(`  the panel answered ${r.status()} to GET ${new URL(r.url()).pathname}: ${String(why ?? "").slice(0, 200)}`);
  });
  page.on("requestfailed", (r) => { if (/\/files$/.test(new URL(r.url()).pathname)) console.log(`  the browser gave up on GET ${new URL(r.url()).pathname}: ${r.failure()?.errorText}`); });
  return { ctx, page };
}

// Waits for a part of a page. The emulated VM can take longer than a page waits
// for a busy server; the page then says so and offers "Try again", which this
// presses as a person would.
async function shows(page, ready) {
  const part = (typeof ready === "string" ? page.getByTestId(ready) : ready).first();
  const again = page.getByRole("button", { name: "Try again", exact: true }).first();
  for (let tries = 0; tries < 5; tries++) {
    await part.or(again).first().waitFor({ timeout: 120_000 });
    if (await part.isVisible()) return;
    console.log(`  ${(await page.getByRole("alert").first().innerText()).split("\n")[0]} Pressing Try again.`);
    await again.click();
    // The page gives the server 10 seconds again.
    await part.waitFor({ timeout: 12_000 }).catch(() => {});
  }
  await part.waitFor({ timeout: 120_000 });
}

try {
  console.log("## Admin: first-run setup and sign-in");
  const { page: admin } = await context();
  await admin.goto(origin + "/customers");
  await admin.getByTestId("setup-key").waitFor();
  await admin.getByLabel("Access key", { exact: true }).fill(key);
  await admin.getByRole("button", { name: "Continue", exact: true }).click();
  await admin.getByTestId("setup-account").waitFor();
  await admin.getByLabel("Username", { exact: true }).fill("admin");
  await admin.getByLabel("Password", { exact: true }).fill(adminPassword);
  await admin.getByLabel("Password again", { exact: true }).fill(adminPassword);
  await admin.getByRole("button", { name: "Continue", exact: true }).click();
  await admin.getByTestId("setup-code").waitFor();
  const adminSecret = (await admin.getByTestId("setup-secret").textContent()).replace(/\s+/g, "");
  await admin.getByLabel("6-digit code from the app", { exact: true }).fill(totp(adminSecret, stepNow()));
  await admin.getByRole("button", { name: "Create admin account", exact: true }).click();
  // Argon2id is slow under the VM's software emulation.
  await admin.getByTestId("signed-in-as").waitFor({ timeout: 180_000 });
  check("the admin is signed in", true);

  console.log("## Two websites");
  let domains;
  if (sitesMode.startsWith("make:")) {
    const base = sitesMode.slice(5);
    domains = [`a.${base}`, `b.${base}`];
    for (const domain of domains) {
      const started = await call(admin, "POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" });
      const job = started.status === 202 ? JSON.parse(started.text).job : undefined;
      check(`the wizard starts a PHP site for ${domain}`, job, `HTTP ${started.status} ${started.text.slice(0, 300)}`);
      let state = job?.state;
      const since = Date.now();
      while (job && state !== "succeeded" && state !== "failed" && Date.now() - since < 15 * 60 * 1000) {
        await sleep(5000);
        state = JSON.parse((await call(admin, "GET", `/api/v1/websites/jobs/${job.id}`)).text).job.state;
      }
      check(`the site ${domain} is made`, state === "succeeded", state);
    }
  }
  const listed = JSON.parse((await call(admin, "GET", "/api/v1/websites/sites")).text).sites;
  if (!domains) domains = listed.slice(0, 2).map((s) => s.domain);
  const [siteA, siteB] = domains.map((d) => listed.find((s) => s.domain === d));
  check("the admin's list has both websites", siteA && siteB, JSON.stringify(listed.map((s) => s.domain)));
  console.log(`  websites: ${siteA?.domain} (the customer's) and ${siteB?.domain} (not the customer's)`);

  console.log("## Admin: a login for the first website");
  // The admin signed in on /customers, which read the website list before
  // the sites existed; opening Websites first, as an admin would, makes
  // Customers read it again.
  await admin.getByTestId("nav-websites").click();
  await shows(admin, admin.getByTestId("websites-count").filter({ hasText: "website" }));
  await admin.getByTestId("nav-customers").click();
  await shows(admin, "customers");
  check("Customers opens the customer logins page at /customers", path(admin) === "/customers");
  // The menu folds the older screens under More since e3c28a4.
  const accountsHidden = !(await admin.getByTestId("nav-accounts").isVisible());
  await admin.getByTestId("menu-more").click();
  check("the old hosting-accounts screen is in the menu, folded under More", accountsHidden && await admin.getByTestId("nav-accounts").isVisible());
  await admin.getByTestId("menu-more").click();
  // The new login's form is a dialog since 5bdd20d. Its picker lists the
  // websites once they load; when the slow VM did not answer in time the page
  // says so, and this closes the form and presses "Try again" as a person would.
  const pick = admin.locator(`[data-testid=pick-website][data-domain="${siteA.domain}"]`);
  const sitesProblem = admin.getByTestId("customer-sites-problem");
  for (let tries = 0; ; tries++) {
    await admin.getByTestId("new-login").click();
    await admin.getByTestId("create-login").waitFor();
    await pick.or(sitesProblem).first().waitFor({ timeout: 60000 }).catch(() => {});
    if (await pick.count()) break;
    const problem = await sitesProblem.count() > 0;
    await admin.screenshot({ path: join(outDir, problem ? "1440-admin-websites-problem.png" : "1440-admin-no-website-to-pick.png"), fullPage: true });
    console.log(problem ? `  the page could not list the websites: ${(await sitesProblem.innerText()).replace(/\s+/g, " ")}`
      : `  the form offered no ${siteA.domain} to pick; it shows: ${(await admin.getByTestId("create-login").innerText()).replace(/\s+/g, " ")}`);
    if (!problem || tries === 5) break;
    await admin.getByTestId("create-login").getByRole("button", { name: "Cancel", exact: true }).click();
    await sitesProblem.getByRole("button", { name: "Try again", exact: true }).click();
    await admin.waitForTimeout(12000);
  }
  await admin.getByTestId("login-username").fill(customer);
  await pick.check();
  await admin.getByTestId("create-login-submit").click();
  await admin.getByTestId("setup-link-panel").waitFor();
  const link = await admin.getByTestId("setup-link-value").inputValue();
  const linkPath = `/setup#${link.split("#")[1] ?? ""}`;
  check("the admin gets a one-time setup link with its secret after #", /\/setup#[A-Za-z0-9_-]{43}$/.test(link));
  await admin.screenshot({ path: join(outDir, "1440-admin-setup-link.png"), mask: [admin.getByTestId("setup-link-value")] });
  await admin.getByTestId("hide-setup-link").click();
  const row = admin.locator(`[data-testid=login-row][data-username="${customer}"]`);
  check("the new login waits for setup", (await row.getByTestId("login-state").innerText()).includes("Waiting for setup"));
  await admin.screenshot({ path: join(outDir, "1440-admin-customers.png") });

  console.log(`## Customer: setup from the link${httpsOrigin ? " over HTTPS" : ""}`);
  const { page: cust } = await context();
  await cust.goto(customerOrigin + linkPath);
  // The key for typing is under "Cannot scan? Type the key" since 55597cf;
  // the QR code and the app link come first.
  await cust.getByTestId("customer-setup-qr").waitFor();
  await cust.getByText("Cannot scan? Type the key", { exact: true }).click();
  await cust.getByTestId("customer-setup-secret").waitFor();
  check("the setup page takes the secret out of the address bar", !cust.url().includes("#"));
  check("the password field asks for a new password", (await cust.locator("#customer-password").getAttribute("autocomplete")) === "new-password");
  const customerSecret = (await cust.getByTestId("customer-setup-secret").textContent()).replace(/\s+/g, "");
  await cust.screenshot({ path: join(outDir, "1440-customer-setup.png"), mask: [cust.getByTestId("customer-setup-secret")] });
  await cust.locator("#customer-password").fill(customerPassword);
  await cust.locator("#customer-code").fill(totp(customerSecret, stepNow() + 5));
  await cust.getByTestId("customer-setup-submit").click();
  await cust.getByText("That code did not match").waitFor({ timeout: 120_000 });
  check("a wrong code does not finish the setup", true);
  let used = stepNow();
  await cust.locator("#customer-code").fill(totp(customerSecret, used));
  await cust.getByTestId("customer-setup-submit").click();
  // Setup ends on a welcome that says where to sign in next time; its
  // first button opens Home, which for a login with one website is that
  // website's own panel.
  await cust.getByTestId("customer-setup-welcome").waitFor({ timeout: 180_000 });
  check("setup signs the customer in and ends on the welcome", path(cust) === "/setup");
  await cust.getByTestId("setup-welcome-websites").click();
  await cust.waitForURL((url) => url.pathname === `/websites/sites/${siteA.account_id}`, { timeout: 60_000 });
  await shows(cust, "website-tools");
  check("the welcome's first button opens the panel of its one website", path(cust) === `/websites/sites/${siteA.account_id}`);
  const again = await call(cust, "POST", "/api/v1/session/customer-setup/begin", { token: linkPath.split("#")[1] });
  check("the setup link works only once", again.status === 404, `HTTP ${again.status}`);

  console.log("## Customer: what it sees");
  // A customer with one website has that website's pages for its menu, with
  // Account at the sidebar's foot and nothing folded under More.
  const menu = await cust.locator('[data-slot="sidebar-menu-button"]').evaluateAll((items) => items.map((i) => i.textContent.trim()));
  check("the customer's menu is its website's pages, with Account at its foot", menu.join(",") === websiteMenu
    && (await cust.getByTestId("nav-account").count()) === 1 && (await cust.getByTestId("menu-more").count()) === 0, menu.join(","));
  const offeredTools = await cust.locator('[data-testid="website-tools"] a').evaluateAll((links) => links.map((a) => a.dataset.testid.replace("website-tool-", "")));
  check("its Overview has the tools of a customer and none of the host's", ["files", "backups", "certificate", "dns", "databases", "cron", "account"].every((t) => offeredTools.includes(t)) && !["php-version", "terminal", "plan", "limits", "suspend"].some((t) => offeredTools.includes(t)), offeredTools.join(","));
  await cust.screenshot({ path: join(outDir, "1440-customer-panel.png"), fullPage: true });
  await cust.goto(customerOrigin + "/websites");
  await shows(cust, cust.getByTestId("websites-count").filter({ hasText: "website" }));
  check("the customer sees one website", (await cust.getByTestId("websites-count").innerText()).trim() === "1 website");
  check(`the customer's list shows ${siteA.domain} and not ${siteB.domain}`, (await cust.getByText(siteA.domain).count()) > 0 && (await cust.getByText(siteB.domain).count()) === 0);
  await cust.screenshot({ path: join(outDir, "1440-customer-websites.png") });
  await cust.goto(customerOrigin + `/websites/sites/${siteA.account_id}`);
  await shows(cust, cust.getByText(siteA.domain));
  check("the customer opens its own website's page", true);

  console.log("## Customer: only what it can use");
  const own = JSON.parse((await call(cust, "GET", "/api/v1/session")).text);
  check("the customer's session lists the routes it may use", Array.isArray(own.routes) && own.routes.includes("GET /api/v1/websites/sites") && !own.routes.includes("POST /api/v1/websites/sites/{account_id}/state"), JSON.stringify(own.routes ?? null).slice(0, 200));
  const offered = await controlsOn(cust, customerOrigin, siteA.account_id);
  for (const [name, n] of Object.entries(offered)) check(`the customer is not offered ${name}`, n === 0, String(n));
  await cust.screenshot({ path: join(outDir, "1440-customer-backups.png"), fullPage: true });

  console.log("## The admin's notice to every customer");
  {
    const notice = "/api/v1/customer-notice";
    const text = "We move to faster disks on Saturday night.\nYour website stays online.";
    const overview = async () => { await cust.goto(customerOrigin + `/websites/sites/${siteA.account_id}`); await shows(cust, "website-tools"); };
    const readBy = async (page) => JSON.parse((await call(page, "GET", notice)).text);
    await overview();
    check("without a notice the customer's Overview has none", (await cust.getByTestId("customer-notice").count()) === 0 && (await readBy(cust)).text === "");
    await admin.goto(origin + "/settings#customer-notice");
    await shows(admin, "customer-notice-state");
    check("Settings says there is none", (await admin.getByTestId("customer-notice-state").innerText()) === "There is none now.");
    await admin.getByTestId("customer-notice-change").click();
    await admin.getByTestId("customer-notice-field").fill(text);
    await admin.getByTestId("customer-notice-save").click();
    await admin.getByTestId("customer-notice-preview").waitFor({ timeout: 60_000 });
    const kept = await readBy(admin);
    const days = (Date.parse(kept.until) - Date.parse(kept.changed_at)) / 86_400_000;
    check("the admin writes one that stays three days", kept.text === text && kept.shown === true && kept.changed_by === "admin" && Math.abs(days - 3) < 0.1, JSON.stringify(kept));
    await admin.screenshot({ path: join(outDir, "1440-admin-notice.png"), fullPage: true });
    await overview();
    await cust.getByTestId("customer-notice").waitFor({ timeout: 60_000 });
    check("the customer reads it on its website's Overview, with its lines", (await cust.getByTestId("customer-notice-text").innerText()).replace(/\n+/g, "\n") === text);
    await cust.screenshot({ path: join(outDir, "1440-customer-notice.png"), fullPage: true });
    const seen = await readBy(cust);
    check("the customer is not told who wrote it", seen.text === text && !("changed_by" in seen) && seen.revision === 0, JSON.stringify(seen));
    const tried = await call(cust, "POST", notice, { text: "Mine", until: "", expected_revision: kept.revision });
    check("the customer cannot write one", tried.status === 403 && (await readBy(admin)).text === text, `HTTP ${tried.status}`);
    // Its end passes by the server's own clock.
    const until = new Date(Date.parse(kept.changed_at) + 1000 * Math.ceil((Date.now() - Date.parse(kept.changed_at)) / 1000) + 30_000).toISOString().replace(/\.\d+Z$/, "Z");
    const short = await call(admin, "POST", notice, { text, until, expected_revision: kept.revision });
    check("the admin gives it an end 30 seconds from now", short.status === 200, `HTTP ${short.status} ${short.text.slice(0, 300)}`);
    for (let tries = 0; tries < 40 && (await readBy(cust)).text !== ""; tries++) await sleep(3000);
    await overview();
    check("after its end the customer no longer sees it, and the admin still does", (await readBy(cust)).text === "" && (await cust.getByTestId("customer-notice").count()) === 0 && (await readBy(admin)).text === text);
    await admin.goto(origin + "/settings#customer-notice");
    // The page was there already, so only a reload reads the new end.
    await admin.reload();
    await shows(admin, "customer-notice-state");
    check("Settings says it has ended", (await admin.getByTestId("customer-notice-state").innerText()).startsWith("It ended on "));
    await admin.getByTestId("customer-notice-remove").click();
    await admin.getByTestId("customer-notice-state").filter({ hasText: "There is none now." }).waitFor({ timeout: 60_000 });
    check("the admin removes it", (await readBy(admin)).text === "");
  }

  console.log("## The customer asks its host for more");
  {
    const own = `/api/v1/websites/sites/${siteA.account_id}`, all = "/api/v1/customer-requests";
    const listedFor = async () => JSON.parse((await call(admin, "GET", all)).text);
    const text = "About 5 GB more, for photos.\nThank you.";
    await cust.goto(customerOrigin + `/websites/sites/${siteA.account_id}`);
    await cust.getByTestId("ask-host-open").click();
    await cust.getByTestId("ask-host-field").fill(text);
    await cust.getByTestId("ask-host-send").click();
    await cust.getByTestId("ask-host-request").waitFor({ timeout: 60_000 });
    const sent = (await listedFor()).items.find((r) => r.state === "open" && r.account_id === siteA.account_id);
    check("the admin has the customer's request", sent?.text === text && sent.kind === "disk" && sent.domain === siteA.domain, JSON.stringify(sent));
    const again = await call(cust, "POST", `${own}/request-send`, { kind: "disk", text });
    check("the same request again is not a second one", again.status === 200 && JSON.parse(again.text).items.length === 1, `HTTP ${again.status} ${again.text.slice(0, 300)}`);
    const other = await call(cust, "POST", `/api/v1/websites/sites/${siteB.account_id}/request-send`, { kind: "disk", text: "" });
    check("the customer cannot ask about the other website", other.status === 404, `HTTP ${other.status}`);
    const refused = [await call(cust, "GET", all), await call(cust, "POST", `${all}/${sent?.id}/answer`, { state: "done", note: "", expected_revision: 1 })].map((r) => r.status);
    check("the customer cannot read or answer everybody's requests", refused.every((status) => status === 403), refused.join());
    await admin.goto(origin + "/requests");
    await shows(admin, "requests-open-list");
    check("the menu counts it", (await admin.getByTestId("nav-requests-open").innerText()).startsWith("1"));
    await admin.screenshot({ path: join(outDir, "1440-admin-requests.png"), fullPage: true });
    await admin.getByTestId("requests-answer").first().click();
    await admin.getByTestId("requests-note-field").fill("You have 5 GB more now.");
    await admin.getByTestId("requests-done").click();
    await admin.getByTestId("requests-notice").waitFor({ timeout: 60_000 });
    await cust.reload();
    await shows(cust, "ask-host-note");
    check("the customer reads the answer where it asked", (await cust.getByTestId("ask-host-note").innerText()) === "You have 5 GB more now.");
    await cust.screenshot({ path: join(outDir, "1440-customer-request-answered.png"), fullPage: true });
    const kept = await call(admin, "GET", "/api/v1/activity?limit=50");
    check("Activity has it, without the words", kept.status === 200 && kept.text.includes("send-website-request") && !kept.text.includes("for photos") && !kept.text.includes("5 GB more"), `HTTP ${kept.status}`);
  }

  if (guestCommand) {
    console.log("## Customer: restores its own website from a backup");
    const storage = JSON.parse((await call(admin, "GET", "/api/v1/websites/backup-storage")).text);
    const knownHosts = execFileSync(guestCommand, ["storage", storage.public_key], { encoding: "utf8", timeout: 600_000 }).trim();
    const save = () => call(admin, "POST", "/api/v1/websites/backup-storage", { host: "127.0.0.1", port: 22, user: "sifbackup", path: `/srv/sifruno-backup-target/customer-${run}`, known_hosts: knownHosts });
    let saved = await save();
    // The storage of a proof that ran before may still be set, and a panel that
    // starts sends its copy there: the panel then says to try again.
    for (let tries = 0; tries < 60 && saved.status === 409 && saved.text.includes("Try again when it has finished"); tries++) {
      if (!tries) console.log("  the server's own copy is running; trying again when it has finished");
      await sleep(5000);
      saved = await save();
    }
    check("the admin sets up backup storage", saved.status === 200, `HTTP ${saved.status} ${saved.status === 200 ? "" : saved.text.slice(0, 300)}`);
    if (saved.status === 200 && JSON.parse(saved.text).password) await call(admin, "POST", "/api/v1/websites/backup-storage/password-saved", {});
    const files = `/api/v1/websites/sites/${siteA.account_id}/files`;
    const page = "public_html/hello.html";
    const write = async (text, path = page) => (await call(cust, "POST", `${files}/save`, { path, content: text, expected_version: (await read(path)).file?.version ?? "" })).status;
    const read = async (path = page) => { const got = await call(cust, "GET", `${files}/content?path=${encodeURIComponent(path)}`); return got.status === 200 ? JSON.parse(got.text) : {}; };
    check("the customer writes a page", (await write("the good page\n")) === 200);
    const album = "public_html/an album (old)", inAlbum = `${album}/first & last.html`;
    check("and a folder with a page in it", (await call(cust, "POST", `${files}/folder`, { path: album })).status === 200
      && (await call(cust, "POST", `${files}/save`, { path: inAlbum, content: "in the album\n", expected_version: "" })).status === 200);
    const own1 = `/api/v1/websites/sites/${siteA.account_id}/backups`;
    const backUp = await call(cust, "POST", own1, {});
    check("the customer runs no backup by itself", backUp.status === 403, `HTTP ${backUp.status}`);
    check("the admin backs the website up", (await call(admin, "POST", own1, {})).status === 202);
    const first = await backupsUntil(cust, siteA.account_id, "the backup ends", (b) => b.last_backup && !b.running);
    check("the backup succeeded", first.last_backup?.status === "succeeded" && first.snapshots?.length === 1, JSON.stringify(first.last_backup));
    check("the customer spoils the page", (await write("spoiled\n")) === 200);

    const restore = async (target, name) => {
      await target.goto(customerOrigin + `/websites/sites/${siteA.account_id}/backups`);
      await shows(target, "snapshots-table");
      await target.getByTestId("restore-snapshot").last().click();
      await target.getByTestId("restore-dialog").waitFor();
      await target.getByTestId("restore-what-files").click();
      const words = await target.getByTestId("restore-effect").innerText();
      check("the dialog says the website is backed up as it is first", words.includes("First, the website is backed up as it is now"), words);
      await target.screenshot({ path: join(outDir, `${name}.png`) });
      await target.getByTestId("confirm-restore").click();
      await target.locator("#restore-confirm-error").waitFor({ timeout: 30_000 }).catch(() => {});
      check("without the domain typed nothing starts", (await target.locator("#restore-confirm-error").count()) === 1);
      await target.getByTestId("restore-confirm").fill(siteA.domain);
      await target.getByTestId("confirm-restore").click();
      await target.getByTestId("restore-dialog").waitFor({ state: "detached", timeout: 180_000 });
    };
    await cust.goto(customerOrigin + `/websites/sites/${siteA.account_id}/backups`);
    await shows(cust, "snapshots-table");
    const says = await cust.getByTestId("backups-host-only").innerText();
    check("the page offers the customer a restore, and says who runs a backup now", await cust.getByTestId("restore-snapshot").first().isEnabled() && says.includes("can run a backup now"), says);
    check("no request to the host is offered instead", (await cust.getByTestId("ask-restore").count()) === 0);
    await restore(cust, "1440-customer-restore-dialog");
    const back = await backupsUntil(cust, siteA.account_id, "the restore ends", (b) => b.last_restore && !b.running);
    check("the restore succeeded", back.last_restore?.status === "succeeded" && back.last_restore.what === "files", JSON.stringify(back.last_restore));
    check("the good page is back", (await read()).content === "the good page\n");
    const before = back.last_restore?.before;
    check("the website as it was just before is a backup of its own", back.snapshots?.length === 2 && back.snapshots.some((s) => s.id === before) && before !== first.snapshots?.[0]?.id, JSON.stringify(back.snapshots?.map((s) => s.id.slice(0, 8))));
    await cust.reload();
    await shows(cust, "before-restore");
    check("the list marks the backup made before the restore", (await cust.getByTestId("before-restore").count()) === 1);
    await cust.screenshot({ path: join(outDir, "1440-customer-restored.png"), fullPage: true });

    // The way back: the backup made just before it, from the API as the page
    // sends it.
    const now = await backupsUntil(cust, siteA.account_id, "the list is read", (b) => b.configured);
    const undo = await call(cust, "POST", `${own1}/restore`, { snapshot: before, what: "files", confirm_domain: siteA.domain, expected_revision: now.revision });
    check("the customer restores the backup made before the restore", undo.status === 202, `HTTP ${undo.status} ${undo.text.slice(0, 300)}`);
    await backupsUntil(cust, siteA.account_id, "the second restore ends", (b) => b.last_restore?.snapshot === before && !b.running);
    check("the page is as it was before the first restore", (await read()).content === "spoiled\n");
    const siteBTry = await call(cust, "POST", `/api/v1/websites/sites/${siteB.account_id}/backups/restore`, { snapshot: before, what: "files", confirm_domain: siteB.domain, expected_revision: siteB.revision });
    check("a restore into the other website is refused like one that does not exist", siteBTry.status === 404, `HTTP ${siteBTry.status}`);

    console.log("## Customer: brings back one file, then one folder");
    const good = first.snapshots[0].id;
    const contentOf = async (path) => { const got = await call(cust, "GET", `${files}/content?path=${encodeURIComponent(path)}`); return got.status === 200 ? JSON.parse(got.text).content : `HTTP ${got.status}`; };
    // A listing that fails is a failed check of its own, so that no check
    // below passes on an empty one.
    const listOf = async (path) => {
      const got = await call(cust, "GET", `${files}?path=${encodeURIComponent(path)}`);
      if (got.status === 200) return JSON.parse(got.text).entries;
      check(`the website's folder ${path} is listed`, false, `HTTP ${got.status} ${got.text.slice(0, 200)}`);
      return [];
    };
    const restored = async (what, done) => { const got = await backupsUntil(cust, siteA.account_id, what, (b) => !b.running && b.last_restore?.what === "item" && done(b.last_restore)); return got; };
    const choose = async (name) => {
      await cust.goto(customerOrigin + `/websites/sites/${siteA.account_id}/backups`);
      await shows(cust, "snapshots-table");
      await cust.getByTestId("backup-menu").last().click();
      await cust.getByTestId("browse-snapshot").click();
      await cust.getByTestId("backup-files-list").waitFor({ timeout: 180_000 });
      const row = cust.getByTestId("backup-file").filter({ has: cust.getByText(name, { exact: true }) });
      await row.waitFor();
      return row;
    };
    const row = await choose("hello.html");
    check("the backup opens at the website's folder", (await cust.getByTestId("backup-files-current").innerText()).trim() === "public_html");
    await cust.screenshot({ path: join(outDir, "1440-customer-browse-backup.png") });
    // The website's folder is refused once, in the browser only: the dialog
    // says why, and Look again reads it from the server.
    const listing = (url) => url.pathname === files && url.searchParams.get("path") === "public_html";
    await cust.route(listing, (r) => r.fulfill({ status: 403, contentType: "application/problem+json", body: JSON.stringify({ title: "Forbidden", status: 403, detail: "Refused once by the proof." }) }));
    await row.getByTestId("backup-file-choose").click();
    const unread = cust.getByTestId("restore-item-unread");
    await unread.waitFor({ timeout: 60_000 });
    check("a website that cannot be looked at says why", (await unread.innerText()).includes("Refused once by the proof."), (await unread.innerText()).slice(0, 300));
    await cust.screenshot({ path: join(outDir, "1440-customer-restore-unread.png") });
    await cust.unroute(listing);
    await unread.getByRole("button", { name: "Look again" }).click();
    await cust.locator('[data-testid="restore-item-now"][data-state="there"]').waitFor({ timeout: 60_000 }).catch(async (error) => {
      console.log(`  the dialog says: ${(await unread.innerText().catch(() => "no reason")).slice(0, 600)}`);
      // What the page was given: a listing it cannot use has no status to show.
      const got = await call(cust, "GET", `${files}?path=public_html`);
      console.log(`  the website's folder, asked for again: HTTP ${got.status} ${got.text.slice(0, 1500)}`);
      throw error;
    });
    check("Look again shows it, and the reason is gone", (await unread.count()) === 0);
    // The panel keeps a size on one line with a no-break space.
    const both = `${await cust.getByTestId("restore-item-then").innerText()} | ${await cust.getByTestId("restore-item-now").innerText()}`.replaceAll("\u00a0", " ");
    check("the preview shows the backup's file beside the website's", both.startsWith("14 B, changed ") && both.includes("| 8 B, changed "), both);
    await cust.getByTestId("restore-copy").click();
    const proposed = await cust.getByTestId("restore-copy-name").inputValue();
    check("a copy's name is proposed, with the backup's day", /^hello-backup-\d{4}-\d\d-\d\d\.html$/.test(proposed), proposed);
    await cust.screenshot({ path: join(outDir, "1440-customer-restore-copy.png") });
    const kept = (await backupsUntil(cust, siteA.account_id, "the list is read", (b) => b.configured)).snapshots.length;
    await cust.getByTestId("restore-item-confirm").click();
    await cust.getByTestId("backup-files-dialog").waitFor({ state: "detached", timeout: 180_000 });
    const copied = await restored("the copy is there", (r) => r.copy_as === proposed);
    check("the copy was restored", copied.last_restore?.status === "succeeded", JSON.stringify(copied.last_restore));
    check("the copy holds the backup's page, and the page itself is untouched", (await contentOf(`public_html/${proposed}`)) === "the good page\n" && (await read()).content === "spoiled\n");
    check("a copy needs no backup first", copied.snapshots?.length === kept && !copied.last_restore?.before, `${copied.snapshots?.length} of ${kept}`);
    const modes = async () => Object.fromEntries((await listOf("public_html")).map((e) => [e.name, e.mode]));
    // Two permissions that are known and the same: two unknown ones are not.
    const sameMode = (one, two) => /^[0-7]{3,4}$/.test(one ?? "") && one === two;
    const modesNow = await modes();
    check("the copy has the page's own permissions", sameMode(modesNow[proposed], modesNow["hello.html"]), `${modesNow[proposed]} and ${modesNow["hello.html"]}`);

    // Another file that the backup has too, changed since: it must stay so.
    check("the customer changes another page the backup has", (await write("changed since the backup\n", inAlbum)) === 200 && (await contentOf(inAlbum)) === "changed since the backup\n");
    await (await choose("hello.html")).getByTestId("backup-file-choose").click();
    await cust.locator('[data-testid="restore-item-now"][data-state="there"]').waitFor({ timeout: 60_000 });
    check("Restore here says the website is backed up first", (await cust.getByTestId("restore-here-effect").innerText()).startsWith("First, the website is backed up as it is now."));
    await cust.screenshot({ path: join(outDir, "1440-customer-restore-here.png") });
    await cust.getByTestId("restore-item-confirm").click();
    await cust.getByTestId("backup-files-dialog").waitFor({ state: "detached", timeout: 180_000 });
    const here = await restored("the page is put back", (r) => r.path === page && !r.copy_as);
    check("the page was put back where it was", here.last_restore?.status === "succeeded" && (await read()).content === "the good page\n", JSON.stringify(here.last_restore));
    check("the website as it was just before is kept", here.snapshots?.length === kept + 1 && here.snapshots.some((s) => s.id === here.last_restore?.before), JSON.stringify(here.snapshots?.map((s) => s.id.slice(0, 8))));
    const stays = [await contentOf(inAlbum), await contentOf(`public_html/${proposed}`)];
    check("the rest of the website stays as it is now, a page the backup has too", stays[0] === "changed since the backup\n" && stays[1] === "the good page\n", JSON.stringify(stays));

    const albumMode = (await modes())["an album (old)"];
    const gone = await call(cust, "POST", `${files}/delete`, { path: album });
    check("the customer deletes the folder", gone.status === 200 && (await listOf("public_html")).every((e) => e.name !== "an album (old)"), `HTTP ${gone.status} ${gone.text.slice(0, 200)}`);
    const item = async (page, body, id = siteA.account_id) => call(page, "POST", `/api/v1/websites/sites/${id}/backups/restore-file`, { snapshot: good, path: album, copy_as: "", expected_revision: (await backupsUntil(cust, siteA.account_id, "the list is read", (b) => b.configured && !b.running)).revision, ...body });
    const lost = await item(cust, { path: inAlbum });
    check("a page whose folder is gone is asked for", lost.status === 202, `HTTP ${lost.status} ${lost.text.slice(0, 200)}`);
    const noFolder = await restored("it ends", (r) => r.path === inAlbum);
    check("and is not restored: its folder comes back instead", noFolder.last_restore?.status === "failed" && noFolder.last_restore.step === "place" && noFolder.last_restore.message.includes("so nothing was restored. Restore that folder instead"), JSON.stringify(noFolder.last_restore));
    const whole = await item(cust, {});
    check("the folder is asked for", whole.status === 202, `HTTP ${whole.status} ${whole.text.slice(0, 200)}`);
    const albumBack = await restored("the folder is back", (r) => r.path === album);
    check("the folder is back with what was in it, and its permissions", albumBack.last_restore?.status === "succeeded" && (await contentOf(inAlbum)) === "in the album\n" && sameMode((await modes())["an album (old)"], albumMode), JSON.stringify(albumBack.last_restore));
    const again1 = await item(cust, { copy_as: "hello.html" });
    check("a copy under a taken name is asked for", again1.status === 202, `HTTP ${again1.status} ${again1.text.slice(0, 200)}`);
    const takenName = await restored("it ends", (r) => r.copy_as === "hello.html");
    check("and replaces nothing", takenName.last_restore?.status === "failed" && takenName.last_restore.step === "place" && (await read()).content === "the good page\n", JSON.stringify(takenName.last_restore));
    const names = (await listOf("public_html")).map((e) => e.name);
    check("and no unfinished copy is left in the folder", names.includes("hello.html") && !names.some((n) => n.startsWith(".sifruno-")), names.join(", "));
    for (const [what, body, status, id] of [["the whole site folder", { path: "public_html" }, 422], ["a path out of the website", { path: "public_html/../../../etc/passwd" }, 422], ["a full path", { path: "/etc/passwd" }, 422], ["the other website", {}, 404, siteB.account_id]]) {
      const got = await item(cust, body, id);
      check(`${what} is refused`, got.status === status, `HTTP ${got.status} ${got.text.slice(0, 200)}`);
    }
    const look = async (query, id = siteA.account_id) => (await call(cust, "GET", `/api/v1/websites/sites/${id}/backups/files?${new URLSearchParams({ snapshot: good, path: "public_html", ...query })}`));
    const notThere = await look({ path: "public_html/never" }), notOurs = await look({ snapshot: "a".repeat(64) }), other = await look({}, siteB.account_id);
    check("a folder or a backup that is not there is not found", notThere.status === 404 && notOurs.status === 404 && other.status === 404, `${notThere.status} ${notOurs.status} ${other.status}`);
    // A backup that is real, but the other website's: the admin makes one,
    // of a page only that website has, and reads the page's name in it.
    const secret = "only-here.html", b = `/api/v1/websites/sites/${siteB.account_id}`;
    const wroteB = await call(admin, "POST", `${b}/files/save`, { path: `public_html/${secret}`, content: "the other website\n", expected_version: "" });
    const startB = await call(admin, "POST", `${b}/backups`, {});
    check("the admin backs up the other website, with a page of its own", wroteB.status === 200 && startB.status === 202, `HTTP ${wroteB.status} ${startB.status} ${startB.text.slice(0, 200)}`);
    const theirs = (await backupsUntil(admin, siteB.account_id, "the other website's backup ends", (at) => at.last_backup && !at.running)).snapshots?.[0]?.id;
    const inTheirs = await call(admin, "GET", `${b}/backups/files?${new URLSearchParams({ snapshot: theirs ?? "", path: "public_html" })}`);
    check("the admin finds that page in that website's backup", inTheirs.status === 200 && JSON.parse(inTheirs.text).entries.some((e) => e.name === secret), `HTTP ${inTheirs.status} ${inTheirs.text.slice(0, 200)}`);
    const peek = await look({ snapshot: theirs ?? "" });
    check("the customer's website does not list the other website's backup, and answers as for one that does not exist", peek.status === 404 && peek.text === notOurs.text && !peek.text.includes(secret), `HTTP ${peek.status} ${peek.text.slice(0, 200)}`);
    const take = await item(cust, { snapshot: theirs, path: `public_html/${secret}`, copy_as: "taken.html" });
    check("a page of the other website's backup is asked for", take.status === 202, `HTTP ${take.status} ${take.text.slice(0, 200)}`);
    const refusedB = await restored("it ends", (r) => r.copy_as === "taken.html");
    check("and is not restored into the customer's website", refusedB.last_restore?.status === "failed" && refusedB.last_restore.step === "snapshot" && (await contentOf("public_html/taken.html")) === "HTTP 404" && (await contentOf(`public_html/${secret}`)) === "HTTP 404", JSON.stringify(refusedB.last_restore));

    const revision = async () => JSON.parse((await call(admin, "GET", own1)).text).revision;
    const paused = await call(admin, "POST", `/api/v1/websites/sites/${siteA.account_id}/state`, { state: "suspended", expected_revision: await revision() });
    check("the admin suspends the website", paused.status === 200, `HTTP ${paused.status} ${paused.text.slice(0, 200)}`);
    const refusedNow = await call(cust, "POST", `${own1}/restore`, { snapshot: before, what: "files", confirm_domain: siteA.domain, expected_revision: await revision() });
    const oneNow = await item(cust, {});
    check("nor is one file of it", oneNow.status === 409 && oneNow.text.includes("suspended"), `HTTP ${oneNow.status} ${oneNow.text.slice(0, 200)}`);
    check("a suspended website is not restored by its customer", refusedNow.status === 409 && refusedNow.text.includes("suspended"), `HTTP ${refusedNow.status} ${refusedNow.text.slice(0, 200)}`);
    await cust.goto(customerOrigin + `/websites/sites/${siteA.account_id}/backups`);
    await shows(cust, "ask-restore");
    check("its page offers to ask the host instead", (await cust.getByTestId("restore-snapshot").count()) === 0 && (await cust.getByTestId("backups-host-only").innerText()).startsWith("This website is suspended."));
    await cust.screenshot({ path: join(outDir, "1440-customer-suspended-backups.png"), fullPage: true });
    const resumed = await call(admin, "POST", `/api/v1/websites/sites/${siteA.account_id}/state`, { state: "active", expected_revision: await revision() });
    check("the admin resumes the website", resumed.status === 200, `HTTP ${resumed.status}`);
    const small = await context({ width: 390, height: 844 });
    await small.ctx.addCookies(await cust.context().cookies());
    await small.page.goto(customerOrigin + `/websites/sites/${siteA.account_id}/backups`, { waitUntil: "domcontentloaded", timeout: 60_000 });
    await shows(small.page, "restore-snapshot");
    check("the customer's Backups has no horizontal overflow at 390", await noOverflow(small.page));
    await small.page.screenshot({ path: join(outDir, "390-customer-backups.png"), fullPage: true });
    await small.ctx.close();
  }

  console.log("## Customer: changes the PHP settings the admin allows");
  const phpURL = (id) => `/api/v1/websites/sites/${id}/php-settings`;
  const php = async (page) => JSON.parse((await call(page, "GET", phpURL(siteA.account_id))).text);
  // As the page sends it: with the limits the form was made from, which an
  // admin's answer has none of.
  const setPhp = async (page, settings) => { const now = await php(page); return call(page, "POST", phpURL(siteA.account_id), { settings, expected_revision: now.revision, limits_revision: now.limits_revision }); };
  const phpPage = customerOrigin + `/websites/sites/${siteA.account_id}/settings`;
  await cust.goto(phpPage);
  const section = cust.getByTestId("php-settings");
  await shows(cust, "php-settings-list");
  check("until the admin allows something the customer only reads them", (await section.getAttribute("data-mode")) === "read" && (await cust.getByTestId("change-php-settings").count()) === 0 && (await cust.getByTestId("php-settings-host").innerText()).startsWith("Only your host can change these"));
  const early = await setPhp(cust, [{ name: "max_input_vars", value: "3000" }]);
  check("and the server refuses a change", early.status === 403, `HTTP ${early.status} ${early.text.slice(0, 200)}`);

  await admin.goto(origin + "/settings#customers-php");
  await shows(admin, "customers-php-not-set");
  await admin.getByTestId("change-customers-php").click();
  await admin.getByTestId("customers-php-suggest").click();
  check("the suggested limits are filled in, not saved", (await admin.getByTestId("customers-php-max_input_vars").inputValue()) === "10000" && (await admin.getByTestId("customers-php-status").innerText()) === "Not saved yet.");
  for (const [name, value] of [["memory_limit", ""], ["upload_max_filesize", "64m"], ["post_max_size", "32M"], ["max_execution_time", ""], ["max_input_time", ""], ["max_input_vars", "5000"]]) await admin.getByTestId(`customers-php-${name}`).fill(value);
  await admin.getByTestId("customers-php-save").click();
  const formError = await admin.getByTestId("customers-php-post_max_size-error").innerText();
  check("a largest form post below the largest upload is not sent", formError.includes("at least the largest upload (64M)"), formError);
  await admin.getByTestId("customers-php-post_max_size").fill("64M");
  await admin.getByTestId("customers-php-save").click();
  await admin.getByTestId("customers-php-status").filter({ hasText: "Saved." }).waitFor({ timeout: 60_000 });
  check("the admin saves how far customers may go", (await admin.getByTestId("customers-php-status").innerText()) === "Saved. Customers can change 3 of the six settings, up to these limits.");
  await admin.getByTestId("customers-php").screenshot({ path: join(outDir, "1440-admin-customers-php.png") });
  const adminsView = await php(admin);
  check("the admin's own page of the website stays without limits", adminsView.editable.length === 6 && adminsView.limits.length === 0, JSON.stringify(adminsView));
  const other6 = await setPhp(admin, [{ name: "max_execution_time", value: "90" }]);
  check("the admin sets one the customer has no say in", other6.status === 200, `HTTP ${other6.status} ${other6.text.slice(0, 200)}`);

  await cust.reload();
  await shows(cust, "change-php-settings");
  check("the customer's page says how far it may go", (await section.getAttribute("data-mode")) === "customer" && (await cust.getByTestId("php-settings-host").innerText()).startsWith("You can change these up to the limits"));
  await cust.getByTestId("change-php-settings").click();
  await cust.getByTestId("php-settings-form").waitFor();
  const fields = await cust.getByTestId("php-setting-field").evaluateAll((all) => all.map((f) => f.dataset.name));
  check("the form has the allowed settings only", fields.join(",") === "upload_max_filesize,post_max_size,max_input_vars", fields.join(","));
  await cust.getByTestId("php-setting-input-upload_max_filesize").fill("65M");
  await cust.getByTestId("php-setting-input-post_max_size").fill("64M");
  await cust.getByTestId("php-setting-input-max_input_vars").fill("5000");
  await cust.getByTestId("save-php-settings").click();
  const tooMuch = await cust.getByTestId("php-setting-error-upload_max_filesize").innerText();
  check("a value above the limit is named by its field", tooMuch.includes("1M to 64M") && tooMuch.includes("Your host can allow more"), tooMuch);
  await cust.screenshot({ path: join(outDir, "1440-customer-php-form.png"), fullPage: true });
  await cust.getByTestId("php-setting-input-upload_max_filesize").fill("64M");
  await cust.getByTestId("save-php-settings").click();
  await cust.getByTestId("php-settings-outcome").waitFor({ timeout: 300_000 });
  const saidPhp = await cust.getByTestId("php-settings-outcome").innerText();
  check("the customer saves its PHP settings", saidPhp.includes("largest upload 64M") && saidPhp.includes("most form fields 5000"), saidPhp);
  await cust.screenshot({ path: join(outDir, "1440-customer-php-saved.png"), fullPage: true });
  const afterPhp = await php(cust);
  check("the admin's own setting is as it was", afterPhp.settings.some((s) => s.name === "max_execution_time" && s.value === "90"), JSON.stringify(afterPhp.settings));
  for (const [what, settings] of [["a value above the limit", [{ name: "max_input_vars", value: "5001" }]], ["a setting that is not open to it", [{ name: "memory_limit", value: "64M" }]]]) {
    const no = await setPhp(cust, settings);
    check(`sent past the page, ${what} is refused`, no.status === 422, `HTTP ${no.status} ${no.text.slice(0, 200)}`);
  }
  const oldForm = await call(cust, "POST", phpURL(siteA.account_id), { settings: [], expected_revision: afterPhp.revision, limits_revision: afterPhp.limits_revision - 1 });
  check("a form made from other limits is refused and changes nothing", oldForm.status === 409 && oldForm.text.includes("not the same as when this page loaded") && (await php(cust)).revision === afterPhp.revision, `HTTP ${oldForm.status} ${oldForm.text.slice(0, 200)}`);
  const limitsTry = await call(cust, "POST", "/api/v1/websites/php-limits", { memory_limit: "65536M", upload_max_filesize: "", post_max_size: "", max_execution_time: "", max_input_time: "", max_input_vars: "", expected_revision: 1 });
  check("the customer cannot move its own limits", limitsTry.status === 403, `HTTP ${limitsTry.status}`);
  const siteBPhp = await call(cust, "POST", phpURL(siteB.account_id), { settings: [], expected_revision: siteB.revision });
  check("the other website's PHP settings are refused like one that does not exist", siteBPhp.status === 404, `HTTP ${siteBPhp.status}`);
  if (guestCommand) {
    const wrote = await call(cust, "POST", `/api/v1/websites/sites/${siteA.account_id}/files/save`, { path: "public_html/limits.php", content: "<?php echo ini_get('upload_max_filesize'), ' ', ini_get('max_input_vars'), ' ', ini_get('max_execution_time');\n", expected_version: "" });
    let served = "";
    for (let i = 0; i < 24 && served !== "64M 5000 90"; i++) {
      served = execFileSync(guestCommand, ["page", siteA.domain, "limits.php"], { encoding: "utf8", timeout: 120_000 }).trim();
      if (served !== "64M 5000 90") await sleep(5000);
    }
    check("PHP runs the website with the customer's values and the admin's", wrote.status === 200 && served === "64M 5000 90", `HTTP ${wrote.status}, page: ${served.slice(0, 200)}`);
  }
  const smallPhp = await context({ width: 390, height: 844 });
  await smallPhp.ctx.addCookies(await cust.context().cookies());
  await smallPhp.page.goto(phpPage, { waitUntil: "domcontentloaded", timeout: 60_000 });
  await shows(smallPhp.page, "change-php-settings");
  check("the customer's PHP settings have no horizontal overflow at 390", await noOverflow(smallPhp.page));
  await smallPhp.page.screenshot({ path: join(outDir, "390-customer-php.png"), fullPage: true });
  await smallPhp.ctx.close();

  console.log("## Customer: another website is refused");
  await cust.goto(customerOrigin + `/websites/sites/${siteB.account_id}`);
  await sleep(3000);
  check(`the address of ${siteB.domain} does not show it`, (await cust.getByText(siteB.domain).count()) === 0);
  await cust.screenshot({ path: join(outDir, "1440-customer-other-site.png") });
  const other = await call(cust, "GET", `/api/v1/websites/sites/${siteB.account_id}`);
  const missing = await call(cust, "GET", `/api/v1/websites/sites/${"d".repeat(32)}`);
  check("the API refuses the other website like one that does not exist", other.status === 404 && other.text === missing.text, `HTTP ${other.status}`);
  const change = await call(cust, "POST", `/api/v1/websites/sites/${siteB.account_id}/domain-add`, { domain: `grab.${siteB.domain}`, expected_revision: siteB.revision });
  check("a change to the other website is refused", change.status === 404, `HTTP ${change.status}`);
  // On its own website, under the other one's domain: the revision is the
  // page's own, so nothing but the name can be what is refused.
  const mine = JSON.parse((await call(cust, "GET", `/api/v1/websites/sites/${siteA.account_id}`)).text);
  const inside = await call(cust, "POST", `/api/v1/websites/sites/${siteA.account_id}/domain-add`, { domain: `grab.${siteB.domain}`, expected_revision: mine.revision });
  check("a domain inside the other website's is refused on the customer's own", inside.status === 409 && inside.text.includes("was not added"), `HTTP ${inside.status} ${inside.text.slice(0, 200)}`);
  for (const [method, url] of [["GET", "/api/v1/server"], ["GET", "/api/v1/accounts"], ["GET", "/api/v1/session/customers"], ["GET", "/api/v1/websites/jobs"], ["POST", `/api/v1/websites/sites/${siteA.account_id}/state`]]) {
    const answer = await call(cust, method, url, method === "POST" ? { state: "suspended", expected_revision: siteA.revision } : undefined);
    check(`the customer cannot use ${method} ${url}`, answer.status === 403, `HTTP ${answer.status}`);
  }
  await cust.goto(customerOrigin + "/customers");
  await cust.getByTestId("admin-page-notice").waitFor();
  check("an admin page shows a notice to the customer, not its data", true);

  console.log("## Customer: sign out and sign in again");
  await cust.goto(customerOrigin + "/account");
  await cust.getByTestId("account-username").waitFor();
  await cust.getByRole("button", { name: "Sign out", exact: true }).first().click();
  await cust.getByTestId("admin-sign-in").waitFor();
  used = await nextStep(used);
  await cust.getByLabel("Username", { exact: true }).fill(customer);
  await cust.getByLabel("Password", { exact: true }).fill(customerPassword);
  await cust.getByLabel("6-digit code", { exact: true }).fill(totp(customerSecret, used));
  await cust.getByRole("button", { name: "Sign in", exact: true }).click();
  await cust.getByTestId("signed-in-as").waitFor({ timeout: 180_000 });
  check("the customer signs in with its password and a fresh code", (await cust.getByTestId("signed-in-as").innerText()).includes(customer));
  const phone = await context({ width: 390, height: 844 });
  await phone.ctx.addCookies(await cust.context().cookies());
  await phone.page.goto(customerOrigin + "/websites", { waitUntil: "domcontentloaded", timeout: 60_000 });
  await shows(phone.page, phone.page.getByTestId("websites-count").filter({ hasText: "website" }));
  check("the customer's Websites has no horizontal overflow at 390", await noOverflow(phone.page));
  await phone.page.screenshot({ path: join(outDir, "390-customer-websites.png") });

  console.log("## Customer: changes its password on Account");
  // Since 55597cf Account lists the sign-in methods, and each change opens
  // in a dialog.
  await cust.goto(customerOrigin + "/account");
  await cust.getByTestId("open-change-password").waitFor();
  check("Account offers the password and authenticator changes", (await cust.getByTestId("open-change-password").count()) === 1 && (await cust.getByTestId("open-new-authenticator").count()) === 1);
  await cust.getByTestId("open-change-password").click();
  await cust.getByTestId("account-password-form").waitFor();
  used = await nextStep(used);
  await cust.getByTestId("current-password").fill(customerPassword);
  await cust.getByTestId("new-password").fill(customerNewWords);
  await cust.getByTestId("password-code").fill(totp(customerSecret, used + 10));
  await cust.getByTestId("change-password-submit").click();
  await cust.getByTestId("password-problem").waitFor({ timeout: 180_000 });
  const refused = await cust.getByTestId("password-problem").innerText();
  check("a wrong current code is refused, saying what, why and what next", refused.includes("Your password was not changed") && refused.includes("wrong") && refused.includes("Next step"), refused);
  await cust.screenshot({ path: join(outDir, "1440-customer-password-refused.png") });
  await cust.getByTestId("password-code").fill(totp(customerSecret, used));
  await cust.getByTestId("change-password-submit").click();
  await cust.getByTestId("account-changed").filter({ hasText: "Your password was changed" }).waitFor({ timeout: 180_000 });
  // The dialog's content leaves the page once its closing transition ends.
  const closed = await cust.getByTestId("account-password-form").waitFor({ state: "detached", timeout: 10_000 }).then(() => true, () => false);
  const kept = JSON.parse((await call(cust, "GET", "/api/v1/session")).text).authenticated;
  check("the password change works, its dialog closes and this session stays", kept === true && closed, `signed in: ${kept}, dialog ${closed ? "closed" : "still open"}`);
  const fresh = await context();
  await fresh.page.goto(customerOrigin + "/websites");
  await fresh.page.getByTestId("admin-sign-in").waitFor();
  used = await nextStep(used);
  const oldTry = await fresh.page.evaluate(async (body) => (await fetch("/api/v1/session/login", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) })).status,
    { username: customer, password: customerPassword, totp_code: totp(customerSecret, used) });
  check("the old password stops working", oldTry === 401, `HTTP ${oldTry}`);
  await fresh.page.getByLabel("Username", { exact: true }).fill(customer);
  await fresh.page.getByLabel("Password", { exact: true }).fill(customerNewWords);
  await fresh.page.getByLabel("6-digit code", { exact: true }).fill(totp(customerSecret, used));
  await fresh.page.getByRole("button", { name: "Sign in", exact: true }).click();
  await fresh.page.getByTestId("signed-in-as").waitFor({ timeout: 180_000 });
  check("the new password signs in", (await fresh.page.getByTestId("signed-in-as").innerText()).includes(customer));

  console.log("## Admin: view as the customer");
  await admin.goto(origin + `/customers?q=${customer}`);
  await shows(admin, "customers");
  await row.getByTestId("view-as").click();
  await admin.getByTestId("view-as-banner").waitFor();
  const banner = await admin.getByTestId("view-as-banner").innerText();
  check("viewing as the customer shows a banner naming whose account it is", banner.includes(customer) && banner.includes("recorded as yours"), banner);
  await shows(admin, "website-tools");
  check("viewing opens the customer's Home, the panel of its one website", path(admin) === `/websites/sites/${siteA.account_id}`);
  await admin.screenshot({ path: join(outDir, "1440-admin-view-as-panel.png") });
  await admin.goto(origin + "/websites");
  await shows(admin, admin.getByTestId("websites-count").filter({ hasText: "website" }));
  check("while viewing, the admin sees only the customer's website", (await admin.getByTestId("websites-count").innerText()).trim() === "1 website");
  check("while viewing, New website is not offered", (await admin.getByTestId("new-website-link").count()) === 0);
  // The menu reads the websites on its own, apart from the page.
  await shows(admin, "menu-panel");
  const adminMenu = await admin.locator('[data-slot="sidebar-menu-button"]').evaluateAll((items) => items.map((i) => i.textContent.trim()));
  check("while viewing, the menu is the customer's", adminMenu.join(",") === websiteMenu && (await admin.getByTestId("menu-more").count()) === 0, adminMenu.join(","));
  const viewing = await call(admin, "GET", `/api/v1/websites/sites/${siteB.account_id}`);
  check("while viewing, the other website is refused", viewing.status === 404, `HTTP ${viewing.status}`);
  await admin.screenshot({ path: join(outDir, "1440-admin-view-as.png") });
  await admin.goto(`${origin}/websites/sites/${siteB.account_id}`);
  await shows(admin, "website-missing-back");
  check("at the other website's address the menu leads back to the customer's own", (await admin.getByTestId("menu-back").innerText()).trim() === "Back to your website");
  await admin.getByTestId("menu-back").click();
  await shows(admin, "website-tools");
  check("and that opens it", path(admin) === `/websites/sites/${siteA.account_id}`);
  const phoneAdmin = await context({ width: 390, height: 844 });
  await phoneAdmin.ctx.addCookies(await admin.context().cookies());
  await phoneAdmin.page.goto(origin + "/websites", { waitUntil: "domcontentloaded", timeout: 60_000 });
  await phoneAdmin.page.getByTestId("view-as-banner").waitFor();
  check("the banner fits at 390 with no horizontal overflow", await noOverflow(phoneAdmin.page));
  await phoneAdmin.page.screenshot({ path: join(outDir, "390-admin-view-as.png") });
  await admin.getByTestId("end-view-as").click();
  await shows(admin, "customers");
  check("Back to admin view ends viewing and returns to Customers", (await admin.getByTestId("view-as-banner").count()) === 0 && path(admin) === "/customers");
  check("with the search it began with", new URL(admin.url()).searchParams.get("q") === customer, admin.url());
  const both = JSON.parse((await call(admin, "GET", "/api/v1/websites/sites")).text).sites.length;
  check("the admin sees every website again", both >= 2, String(both));

  console.log("## Admin: the controls the customer is not offered");
  const adminOffered = await controlsOn(admin, origin, siteA.account_id);
  for (const name of ["new-website-link", "move-website-link", "menu-more", "site-action-php", "change-state", "delete-website"]) check(`the admin is offered ${name}`, adminOffered[name] > 0, String(adminOffered[name]));
  check("the admin is offered Back up now, or Set up backup storage before any", adminOffered["back-up-now"] + adminOffered["go-backup-storage"] > 0, JSON.stringify(adminOffered));
  await admin.screenshot({ path: join(outDir, "1440-admin-backups.png"), fullPage: true });
  await admin.goto(origin + "/account");
  await admin.getByTestId("open-change-password").waitFor();
  check("the admin's menu has Account, with the same password change", (await admin.getByTestId("nav-account").count()) === 1 && (await admin.getByTestId("account-websites-list").count()) === 0);
  await admin.goto(origin + "/customers");
  await shows(admin, "customers");

  console.log("## Admin: one customer's own page");
  {
    const part = (id) => admin.getByTestId(id);
    const words = async (id) => (await part(id).innerText()).replace(/\s+/g, " ").trim();
    await row.getByTestId("login-name").click();
    await shows(admin, "customer-details");
    check("the customer's name in the list opens its page", path(admin) === `/customers/logins/${customer}` && (await admin.locator("#page-title").innerText()).trim() === customer, path(admin));
    const site = part("customer-website");
    await shows(admin, site);
    check("it has the customer's one website, active, and not the other", (await site.count()) === 1 && (await site.getAttribute("data-domain")) === siteA.domain && (await site.getByTestId("website-status").getAttribute("data-state")) === "active" && !(await words("customer-websites")).includes(siteB.domain), await words("customer-websites"));
    check("its sign-in and two-step sign-in are as they are", (await words("customer-two-step")).includes("Set up"), await words("customer-details"));
    // The customer signed in by the setup link, then with its password.
    const signIns = JSON.parse((await call(admin, "GET", `/api/v1/activity?customer=${customer}&sign_ins=true&limit=1`)).text).items ?? [];
    await admin.locator('[data-testid="customer-last-sign-in"] time').waitFor({ timeout: 60_000 }).catch(() => {});
    const lastSeen = await admin.locator('[data-testid="customer-last-sign-in"] time').getAttribute("datetime").catch(() => "");
    check("the last sign-in is the newest one the server has of this customer", signIns.length === 1 && lastSeen === signIns[0].at && Date.now() - Date.parse(lastSeen) < 3 * 3600_000, `${lastSeen} / ${JSON.stringify(signIns)}`);
    await shows(admin, part("customer-activity").getByTestId("activity-entry"));
    const entries = await part("customer-activity").getByTestId("activity-entry").count();
    check("its newest changes are there, ten at most", entries > 0 && entries <= 10, String(entries));
    for (const [width, height] of [[390, 844], [1440, 900]]) {
      await admin.setViewportSize({ width, height });
      await sleep(600);
      check(`the page fits at ${width} px`, await noOverflow(admin));
      await admin.screenshot({ path: join(outDir, `${width}-admin-customer-page.png`), fullPage: true });
    }

    // Its whole record, back to its first entries.
    const whole = [];
    for (let cursor = "", pages = 0; pages < 50; pages++) {
      const next = JSON.parse((await call(admin, "GET", `/api/v1/activity?customer=${customer}&limit=200${cursor}`)).text);
      whole.push(...(next.items ?? []));
      if (!next.next_cursor) break;
      cursor = `&cursor=${next.next_cursor}`;
    }
    check("the customer's record has the making of its login", whole.some((e) => e.operation === "operator-create-customer" && e.ids.username === customer && e.status === 200), whole.slice(-3).map((e) => e.operation).join(" "));
    check("and an admin starting to view the panel as it", whole.some((e) => e.operation === "operator-view-as" && e.ids.username === customer));
    check("and of its website", whole.some((e) => e.operation.startsWith("create-") && e.operation.endsWith("-website") && e.ids.domain === siteA.domain), whole.slice(-3).map((e) => e.operation).join(" "));

    // What an admin does on the other website is not this customer's.
    const settingsOf = async (id) => JSON.parse((await call(admin, "GET", `/api/v1/websites/sites/${id}`)).text).revision;
    const paused = await call(admin, "POST", `/api/v1/websites/sites/${siteB.account_id}/state`, { state: "suspended", expected_revision: await settingsOf(siteB.account_id) });
    const back = await call(admin, "POST", `/api/v1/websites/sites/${siteB.account_id}/state`, { state: "active", expected_revision: await settingsOf(siteB.account_id) });
    check("the admin suspends the other website and resumes it", paused.status === 200 && back.status === 200, `HTTP ${paused.status} ${back.status}`);
    // The customer's own refused tries on that website, made above, stay in its
    // record; what the admin did there is in the record of everyone alone.
    const entriesOf = async (query) => JSON.parse((await call(admin, "GET", `/api/v1/activity?limit=100${query}`)).text).items ?? [];
    const everyone = await entriesOf(""), only = await entriesOf(`&customer=${customer}`);
    const onOther = (items) => items.filter((entry) => entry.ids?.account_id === siteB.account_id);
    const byCustomer = (entry) => entry.actor.includes(`customer:${customer}`);
    check("the record of everyone has that, and the customer's does not", ["suspended", "active"].every((variant) => onOther(everyone).some((entry) => !byCustomer(entry) && entry.variant === variant)) && onOther(only).every(byCustomer), JSON.stringify(onOther(only).map((entry) => [entry.actor, entry.operation, entry.variant])));
    check("its own website's changes are in it, the admin's too", only.some((entry) => entry.ids?.account_id === siteA.account_id && !byCustomer(entry)));
    await part("customer-all-activity").click();
    await shows(admin, "activity-customer");
    await shows(admin, "activity-entry");
    check("All activity opens Activity for this customer alone", path(admin) === "/activity" && new URL(admin.url()).searchParams.get("customer") === customer, admin.url());
    await admin.screenshot({ path: join(outDir, "1440-admin-customer-activity.png"), fullPage: true });
    await part("activity-tab-sign-ins").click();
    await shows(admin, part("activity-sign-ins").getByTestId("activity-entry"));
    const who = await part("activity-sign-ins").getByTestId("activity-who").allInnerTexts();
    check("its sign-ins are the customer's alone", who.length > 0 && who.every((name) => name.includes(customer)), who.join(", "));
    await part("activity-everyone").click();
    await admin.waitForURL((url) => !url.searchParams.has("customer"), { timeout: 60_000 });
    check("Show everyone goes back to the whole list", (await part("activity-customer").count()) === 0);
    const asked = await call(cust, "GET", `/api/v1/activity?customer=${customer}`);
    check("the customer may not read the record of itself", asked.status === 403, `HTTP ${asked.status}`);
    await admin.goto(origin + `/customers/logins/nobody-${run}`);
    await shows(admin, "customer-unknown");
    check("a name no customer has says so and leads back", (await words("customer-unknown")).includes("There is no customer login called") && (await part("back-to-customers").count()) === 1);
    await part("back-to-customers").click();
    await shows(admin, "customers");
  }

  // Turning a login off is in the row's menu and asks first since 5bdd20d.
  console.log("## Admin: turn the login off");
  await row.getByTestId("login-actions").click();
  await admin.getByTestId("turn-off").click();
  await admin.getByTestId("confirm-off").click();
  await admin.getByTestId("customers-notice").waitFor();
  // Nobody signed in is an answer of the session route, HTTP 200 with exactly
  // {"authenticated":false}; the customer's own routes refuse with 401.
  const [ended, list] = [await call(cust, "GET", "/api/v1/session"), await call(cust, "GET", "/api/v1/websites/sites")];
  check("turning the login off signs the customer out at once", ended.status === 200 && ended.text.trim() === '{"authenticated":false}', `HTTP ${ended.status} ${ended.text.slice(0, 200)}`);
  check("and its websites are closed to it", list.status === 401 && !list.text.includes(siteA.domain), `HTTP ${list.status} ${list.text.slice(0, 200)}`);

  check("no unexpected browser errors", errors.length === 0, errors.slice(0, 3).join(" | "));
} catch (error) {
  for (const [i, page] of open.entries()) await page.screenshot({ path: join(outDir, `stopped-here-${i + 1}.png`) }).catch(() => {});
  check("the browser run finished", false, error instanceof Error ? error.message.split("\n")[0] : String(error));
} finally {
  await browser.close();
}
const failed = checks.filter((c) => !c.ok).length;
console.log(`${checks.length - failed} passed, ${failed} failed`);
process.exit(failed ? 1 : 0);
