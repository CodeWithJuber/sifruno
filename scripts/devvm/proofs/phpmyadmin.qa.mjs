// Browser checks for phpMyAdmin's one-click sign-in, run by `proof.sh
// phpmyadmin` against a panel in the dev VM that runs as sifpanel with the
// real broker, MariaDB and phpMyAdmin behind OpenLiteSpeed. The panel has
// three addresses, each reached through an SSH forward: loopback (first-run
// setup with the access key), HTTPS for panel.proof.test (the admin), and
// phpMyAdmin's own HTTPS origin on another port. It makes two PHP sites with
// a database each, opens phpMyAdmin from the first one's Databases page, and
// downloads the database there, and
// asks the VM (phpmyadmin.guest.sh) to check the temporary user and, later,
// that it expired. The access key is read from the seeded state and never
// printed; the admin's password, its authenticator key and the sites'
// database passwords exist only here.
//   node phpmyadmin.qa.mjs <loopback-origin> <panel-origin> <phpmyadmin-origin>
//     <state-dir> <out-dir> <domain> <vm.sh> <guest-dir> [chrome-executable]
import { createHmac, randomBytes } from "node:crypto";
import { execFileSync } from "node:child_process";
import { readFileSync, mkdirSync, statSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import { join } from "node:path";
import https from "node:https";
import { chromium } from "playwright";

const [loopback, panelOrigin, pmaOrigin, stateDir, outDir, domain, vmsh, guestDir, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const guest = "/opt/sifruno-proof/phpmyadmin.guest.sh";
const admissionCookie = "__Host-sifruno_phpmyadmin";
const key = readFileSync(join(stateDir, "operator/access.key"), "utf8").trim();
const panelPassword = `qa ${randomBytes(12).toString("hex")}`;
const checks = [];
const errors = [];
const check = (name, ok, detail = "") => { checks.push({ name, ok: Boolean(ok) }); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// RFC 6238 with the panel's parameters, to act as the admin's authenticator app.
function base32(s) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of s) bits += alphabet.indexOf(c).toString(2).padStart(5, "0");
  const out = [];
  for (let i = 0; i + 8 <= bits.length; i += 8) out.push(parseInt(bits.slice(i, i + 8), 2));
  return Buffer.from(out);
}
const step = () => Math.floor(Date.now() / 30000);
function totp(secret) {
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(step()));
  const h = createHmac("sha1", base32(secret)).update(msg).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1000000).padStart(6, "0");
}

// The VM's own checks; their PASS and FAIL lines go to the transcript.
function guestStep(args) {
  try {
    execFileSync(vmsh, ["ssh", `${guest} ${args}`], { stdio: "inherit" });
    return true;
  } catch {
    return false;
  }
}

const host = new URL(panelOrigin).hostname;
// A request outside the browser that still reaches the panel's host name on
// this machine (Playwright's request client ignores Chrome's host mapping)
// and carries the browser context's cookies for that address.
async function hostRequest(ctx, method, url, headers = {}, body) {
  const u = new URL(url);
  const cookies = (await ctx.cookies(url)).map((c) => `${c.name}=${c.value}`).join("; ");
  return new Promise((resolve, reject) => {
    const req = https.request({
      method, hostname: u.hostname, port: u.port, path: u.pathname + u.search, servername: u.hostname, rejectUnauthorized: false,
      lookup: (_name, options, cb) => (options && options.all ? cb(null, [{ address: "127.0.0.1", family: 4 }]) : cb(null, "127.0.0.1", 4)),
      headers: { ...headers, ...(cookies ? { Cookie: cookies } : {}) },
    }, (res) => { res.resume(); res.on("end", () => resolve({ status: () => res.statusCode, headers: () => res.headers })); });
    req.on("error", reject);
    if (body) req.write(body);
    req.end();
  });
}
// Waits for a part of a page. The emulated VM can take longer than a page waits
// for a busy server; the page then says so and offers "Try again", which this
// presses as a person would.
async function shows(page, ready) {
  const part = page.getByTestId(ready).first();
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
let shown;
const browser = await chromium.launch({ headless: true, args: [`--host-resolver-rules=MAP ${host} 127.0.0.1`], ...(chrome ? { executablePath: chrome } : {}) });
try {
  // The certificate is the panel's self-signed one.
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, ignoreHTTPSErrors: true });
  const page = shown = await ctx.newPage();
  page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
  // The proof asks for refusals on purpose (the panel's 404 for
  // /api/v1/phpmyadmin/, the fourth sign-in's 429); the browser logs each.
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|404|409|422|429)\b/.test(m.text())) errors.push(`console: ${m.text()}`); });
  const signonURLs = [];
  ctx.on("request", (r) => { if (r.url().includes("/sifruno-signon.php?code=")) signonURLs.push(r.url()); });
  // The routes of phpMyAdmin's own POSTs that it answered "Token mismatch".
  const mismatches = [];
  ctx.on("response", async (r) => {
    if (!r.url().startsWith(`${pmaOrigin}/`) || r.request().method() !== "POST") return;
    if ((await r.text().catch(() => "")).includes("Token mismatch")) mismatches.push(new URL(r.url()).searchParams.get("route") ?? new URL(r.url()).pathname);
  });

  console.log("## Browser: phpMyAdmin's origin without a code or an admission");
  const stranger = await browser.newContext({ ignoreHTTPSErrors: true });
  const anon = await stranger.newPage();
  const anonAnswer = await anon.goto(`${pmaOrigin}/index.php`);
  check("phpMyAdmin's origin answers 401 with a page that says to open phpMyAdmin from the panel", anonAnswer?.status() === 401 && (await anon.locator("h1").innerText()) === "phpMyAdmin needs a new sign-in.");
  await anon.screenshot({ path: join(outDir, "1440-phpmyadmin-no-admission.png") });
  await stranger.close();

  console.log("## Browser: first-run setup on the server's loopback address, then the admin over HTTPS");
  await page.goto(loopback + "/websites");
  await page.getByTestId("setup-key").waitFor();
  await page.getByLabel("Access key", { exact: true }).fill(key);
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await page.getByTestId("setup-account").waitFor();
  await page.getByLabel("Username", { exact: true }).fill("admin");
  await page.getByLabel("Password", { exact: true }).fill(panelPassword);
  await page.getByLabel("Password again", { exact: true }).fill(panelPassword);
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await page.getByTestId("setup-code").waitFor();
  const secret = (await page.getByTestId("setup-secret").textContent()).replace(/\s+/g, "");
  await page.getByLabel("6-digit code from the app", { exact: true }).fill(totp(secret));
  let lastStep = step();
  await page.getByRole("button", { name: "Create admin account", exact: true }).click();
  await page.getByTestId("signed-in-as").waitFor({ timeout: 180_000 });
  check("the admin account is made on the server", true);
  // Each sign-in needs a code from a later 30-second step than the last one.
  const signIn = async () => {
    while (step() <= lastStep) await sleep(1000);
    lastStep = step();
    await page.goto(panelOrigin + "/");
    return page.evaluate(async ({ password, code }) => (await fetch("/api/v1/session/login", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ username: "admin", password, totp_code: code }) })).status,
      { password: panelPassword, code: totp(secret) });
  };
  check("the admin signs in over HTTPS", (await signIn()) === 200);

  console.log("## Two PHP sites, each with its own database");
  const sites = [];
  for (const name of [`a-${domain}`, `b-${domain}`]) {
    const dbPassword = randomBytes(15).toString("base64url");
    const made = await page.evaluate(async ({ name, dbPassword }) => {
      const session = await (await fetch("/api/v1/session")).json();
      const r = await fetch("/api/v1/websites/php", { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": session.csrf_token },
        body: JSON.stringify({ domain: name, php_version: "8.3", database: "create", database_password: dbPassword }) });
      return { status: r.status, body: await r.json() };
    }, { name, dbPassword });
    const jobId = made.body?.job?.id;
    check(`the wizard starts ${name}`, made.status === 202, `${made.status} ${JSON.stringify(made.body).slice(0, 200)}`);
    let job;
    const started = Date.now();
    while (jobId && Date.now() - started < 15 * 60 * 1000) {
      job = (await page.evaluate(async (id) => (await fetch(`/api/v1/websites/jobs/${id}`)).json(), jobId)).job;
      if (job?.state === "succeeded" || job?.state === "failed") break;
      await sleep(5000);
    }
    console.log(`  ${name}: ${job?.state ?? "no job"} after ${Math.round((Date.now() - started) / 1000)} s, account ${job?.username ?? "?"}`);
    check(`${name} is made, with the database ${job?.username}_wp`, job?.state === "succeeded" && job?.result?.database?.startsWith(`${job.username}_wp`), job?.error ? JSON.stringify(job.error).slice(0, 300) : "");
    sites.push({ domain: name, user: job?.username, id: job?.result?.account_id });
  }
  const [a, b] = sites;
  // A fresh 15-minute panel session for the click.
  check("the admin signs in again", (await signIn()) === 200);

  console.log("## The panel's origin no longer serves phpMyAdmin");
  const onPanel = await page.evaluate(async () => (await fetch("/api/v1/phpmyadmin/")).status);
  check("the panel answers 404 for /api/v1/phpmyadmin/ to a signed-in admin", onPanel === 404, String(onPanel));

  console.log(`## Browser: Open phpMyAdmin on ${a.domain}'s Databases page`);
  await page.goto(`${panelOrigin}/websites/sites/${a.id}/databases`);
  const button = page.getByTestId("open-phpmyadmin");
  await shows(page, "open-phpmyadmin");
  check("the Databases page has an Open phpMyAdmin button", (await button.innerText()).includes("Open phpMyAdmin") && !(await button.isDisabled()));
  // The notes are folded under "About phpMyAdmin" since 1919cf9.
  await page.getByText("About phpMyAdmin", { exact: true }).click();
  check("it says phpMyAdmin opens on its own address, for this website's databases only", (await page.getByTestId("open-phpmyadmin-hint").innerText()).includes("opens on its own address, signed in to this website's databases only"));
  check("it says triggers, views and stored routines need the website's own database user", (await page.getByTestId("phpmyadmin-definers").innerText()).includes("Triggers, views and stored routines need this website's own database user"));
  await page.screenshot({ path: join(outDir, "1440-databases-tab.png"), fullPage: true });
  const [tab] = await Promise.all([ctx.waitForEvent("page"), button.click()]);
  const tabErrors = [];
  tab.on("console", (m) => { if (m.type() === "error") tabErrors.push(m.text()); });
  tab.on("pageerror", (e) => tabErrors.push(e.message));
  await tab.waitForURL((u) => u.origin === pmaOrigin && u.pathname === "/index.php", { timeout: 60000 });
  await tab.locator("#pma_navigation_tree").waitFor({ timeout: 60000 });
  await tab.waitForLoadState("networkidle").catch(() => {});
  check("one click lands in phpMyAdmin on its own origin, signed in (its database tree, no login form)", (await tab.locator("#input_username").count()) === 0);
  check("the new tab has no opener", await tab.evaluate(() => window.opener === null));
  check("the sign-in link was on phpMyAdmin's origin, opened once, with a code", signonURLs.length === 1 && signonURLs[0].startsWith(`${pmaOrigin}/sifruno-signon.php?code=`) && /\?code=[A-Za-z0-9_-]{43}$/.test(signonURLs[0]), signonURLs.join(" "));
  const tree = (await tab.locator("#pma_navigation_tree").innerText()).replace(/\s+/g, " ");
  console.log(`  phpMyAdmin's database tree: ${tree.slice(0, 300)}`);
  check(`it lists ${a.user}_wp`, tree.includes(`${a.user}_wp`));
  check(`it does not list ${b.user}_wp, the other website's`, !tree.includes(`${b.user}_wp`));
  const csp = await tab.evaluate(async () => (await fetch(location.href)).headers.get("content-security-policy"));
  check("phpMyAdmin's pages may connect and post only to their own origin", csp?.includes("connect-src 'self'") && csp.includes("form-action 'self'") && csp.includes("frame-ancestors 'none'"), csp ?? "none");
  check("no script or style was blocked on phpMyAdmin's page", !tabErrors.some((t) => /Content Security Policy/i.test(t)), tabErrors.slice(0, 2).join(" | "));
  const pmaCookies = await ctx.cookies(pmaOrigin);
  const admission = pmaCookies.find((c) => c.name === admissionCookie);
  check("the admission cookie is __Host-, HttpOnly, Secure, SameSite=Strict, Path=/, ending within the hour",
    admission && admission.httpOnly && admission.secure && admission.sameSite === "Strict" && admission.path === "/" && admission.expires > Date.now() / 1000 && admission.expires <= Date.now() / 1000 + 3600,
    JSON.stringify(admission ?? {}));
  check("the panel's session cookie stays on /api/v1", (await ctx.cookies(panelOrigin)).filter((c) => c.name === "sifruno_operator").every((c) => c.path === "/api/v1"));
  // Over HTTPS phpMyAdmin 5.2.2 and later name their session cookie
  // __Secure-phpMyAdmin_https. Without it each request starts a new session,
  // and the page's own POSTs fail with "Error: Token mismatch".
  check("phpMyAdmin's own session cookie reaches the browser (__Secure-phpMyAdmin_https, Secure, HttpOnly)",
    pmaCookies.some((c) => c.name === "__Secure-phpMyAdmin_https" && c.secure && c.httpOnly), pmaCookies.map((c) => c.name).join(" "));
  const pmaErrors = (await tab.locator(".alert-danger, .error, #pma_errors").allInnerTexts()).map((t) => t.trim()).filter(Boolean);
  check("phpMyAdmin's first page shows no error", pmaErrors.length === 0, pmaErrors.join(" | "));
  check("none of phpMyAdmin's own POSTs on that page answered Token mismatch", mismatches.length === 0, mismatches.join(" "));
  await tab.screenshot({ path: join(outDir, "1440-phpmyadmin-signed-in.png") });

  console.log("## phpMyAdmin's origin cannot use the panel's API");
  const fromTab = await tab.evaluate(async (url) => {
    try { const r = await fetch(url, { credentials: "include" }); return `answered ${r.status}`; } catch (e) { return `blocked: ${e.name}`; }
  }, `${panelOrigin}/api/v1/session`);
  check("a fetch from a phpMyAdmin page to the panel's API gets nothing", fromTab.startsWith("blocked"), fromTab);
  const withOrigin = await hostRequest(ctx, "GET", `${panelOrigin}/api/v1/session`, { Origin: pmaOrigin, "Sec-Fetch-Site": "same-site" });
  const without = await hostRequest(ctx, "GET", `${panelOrigin}/api/v1/session`);
  check("the panel refuses its API to a request from phpMyAdmin's origin, cookie and all (403)", withOrigin.status() === 403 && without.status() === 200, `${withOrigin.status()} / ${without.status()}`);
  const post = await hostRequest(ctx, "POST", `${panelOrigin}/api/v1/websites/sites/${a.id}/databases/phpmyadmin`, { Origin: pmaOrigin, "Content-Type": "application/json" }, "{}");
  check("and refuses a change from there too", post.status() === 403, String(post.status()));
  check("there are no CORS headers on the panel's answer", !withOrigin.headers()["access-control-allow-origin"]);
  const apiThere = await hostRequest(ctx, "GET", `${pmaOrigin}/api/v1/session`);
  check("phpMyAdmin's origin answers 404 for the panel's API path", apiThere.status() === 404, String(apiThere.status()));

  console.log("## Browser: the same link again, and the admission cookie alone");
  const again = await ctx.newPage();
  const reused = await again.goto(signonURLs[0] ?? `${pmaOrigin}/sifruno-signon.php?code=${"A".repeat(43)}`);
  check("a used code is refused (403, and says to open phpMyAdmin again)", reused?.status() === 403 && (await again.locator("h1").innerText()) === "This phpMyAdmin link no longer works.");
  await again.screenshot({ path: join(outDir, "1440-phpmyadmin-code-reused.png") });
  const alone = await again.goto(`${pmaOrigin}/index.php`);
  await again.locator("#pma_navigation_tree").waitFor({ timeout: 30000 }).catch(() => {});
  check("the admission cookie alone, with no code, lets the browser back in", alone?.status() === 200 && (await again.locator("#pma_navigation_tree").count()) === 1);

  console.log(`## Browser: Download database on ${a.domain}'s Databases page`);
  check("the VM gives the database tables, a trigger, a procedure, a view and a view that is broken", guestStep(`seed ${a.user}`));
  const row = page.locator(`[data-testid="database-row"][data-name="${a.user}_wp"]`);
  const openMenu = async () => { await row.getByTestId("database-actions").click(); await page.getByTestId("download-database").waitFor(); };
  await openMenu();
  await page.screenshot({ path: join(outDir, "1440-database-menu.png") });
  const [file] = await Promise.all([page.waitForEvent("download", { timeout: 120_000 }), page.getByTestId("download-database").click()]);
  const saved = join(outDir, "download.sql.gz");
  await file.saveAs(saved);
  const sqlText = gunzipSync(readFileSync(saved)).toString("utf8");
  console.log(`  ${file.suggestedFilename().replace(a.user, "USER")}: ${statSync(saved).size} bytes, ${sqlText.length} characters of SQL`);
  check("one click downloads NAME-DATE.sql.gz, whole to its last line", (await file.failure()) === null && new RegExp(`^${a.user}_wp-\\d{4}-\\d\\d-\\d\\d\\.sql\\.gz$`).test(file.suggestedFilename()) && /-- Dump completed on [^\n]+\n?$/.test(sqlText), sqlText.slice(-80));
  const said = await page.getByTestId("databases-notice").innerText();
  check("the page says that it started, and names the broken view it left out", said.includes(`The download of ${a.user}_wp started.`) && said.includes("proof_broken") && !said.includes("proof_good"), said);
  await page.screenshot({ path: join(outDir, "1440-database-download.png") });
  check(`nothing of ${b.user}'s is in it`, !sqlText.includes(b.user) && !sqlText.includes("proof_broken"));
  execFileSync(vmsh, ["put", saved, `${guestDir}/download.sql.gz`]);
  check("the VM loads the file into an empty database and finds the same", guestStep(`downloaded ${guestDir} ${a.user}`));
  const stopped = await page.evaluate(async (path) => {
    const session = await (await fetch("/api/v1/session")).json();
    const post = await fetch(path, { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": session.csrf_token }, body: "{}" });
    const { url } = await post.json();
    const control = new AbortController();
    const answer = await fetch(url, { signal: control.signal });
    const first = await answer.body.getReader().read();
    // A second download of this website while the first one runs.
    const second = await fetch(path, { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": session.csrf_token }, body: "{}" });
    const detail = (await second.json()).detail ?? "";
    control.abort();
    const used = await fetch(url);
    return { answer: answer.status, first: first.value?.length ?? 0, second: second.status, detail, used: used.status };
  }, `/api/v1/websites/sites/${a.id}/databases/${a.user}_wp/download`);
  check("a second download of the same website waits for the first (429, with the reason)", stopped.answer === 200 && stopped.first > 0 && stopped.second === 429 && stopped.detail.includes("being downloaded already"), JSON.stringify(stopped));
  check("the address works once (404 after it)", stopped.used === 404, String(stopped.used));
  check("the VM sees the stopped download's database user dropped", guestStep("stopped"));

  console.log("## VM: the temporary user and its password");
  check("the VM's checks of the temporary user pass", guestStep(`check ${guestDir} ${a.user} ${b.user}`));

  console.log("## At most 3 open sign-ins per website and person");
  // The first sign-in may have ended by now (2 minutes in the proof build):
  // then a third click opens too, and the one after three open ones is refused.
  const opens = await page.evaluate(async (url) => {
    const out = [];
    for (let i = 0; i < 4 && out.at(-1)?.status !== 429; i++) {
      const session = await (await fetch("/api/v1/session")).json();
      const r = await fetch(url, { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": session.csrf_token }, body: "{}" });
      out.push({ status: r.status, detail: (await r.json()).detail ?? "" });
    }
    return out;
  }, `/api/v1/websites/sites/${a.id}/databases/phpmyadmin`);
  console.log(`  more clicks answered ${opens.map((o) => o.status).join(", ")}`);
  const over = opens.at(-1), within = opens.slice(0, -1);
  check("the second and third sign-in open, one more than three is refused with 429 and says why", within.length >= 2 && within.every((o) => o.status === 201) && over.status === 429 && over.detail.includes("already have 3 phpMyAdmin sign-ins open for this website"), JSON.stringify(opens));
  const other = await page.evaluate(async (url) => {
    const session = await (await fetch("/api/v1/session")).json();
    return (await fetch(url, { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": session.csrf_token }, body: "{}" })).status;
  }, `/api/v1/websites/sites/${b.id}/databases/phpmyadmin`);
  check("another website still opens", other === 201, String(other));

  console.log("## A customer whose login is turned off");
  // Asked in a page of the panel, with that page's session.
  const ask = (on, path, body) => on.evaluate(async ({ path, body }) => {
    const session = await (await fetch("/api/v1/session")).json();
    const r = await fetch(path, { method: "POST", headers: { "Content-Type": "application/json", ...(session.csrf_token ? { "X-CSRF-Token": session.csrf_token } : {}) }, body: JSON.stringify(body) });
    return { status: r.status, body: await r.json().catch(() => ({})) };
  }, { path, body });
  const login = `cust${randomBytes(3).toString("hex")}`;
  const customer = await browser.newContext({ ignoreHTTPSErrors: true });
  const theirs = await customer.newPage();
  await theirs.goto(panelOrigin + "/");
  const invited = await ask(page, "/api/v1/session/customers", { username: login, websites: [b.id] });
  const token = (invited.body.setup_link ?? "").split("#")[1] ?? "";
  const begun = await ask(theirs, "/api/v1/session/customer-setup/begin", { token });
  const ready = await ask(theirs, "/api/v1/session/customer-setup/finish", { token, password: panelPassword, totp_code: totp(begun.body.secret ?? "") });
  const theirClick = `/api/v1/websites/sites/${b.id}/databases/phpmyadmin`;
  const opened = await ask(theirs, theirClick, {});
  check("a customer sets up their login and opens phpMyAdmin for their website", ready.status === 200 && opened.status === 201, `${invited.status} ${begun.status} ${ready.status} ${opened.status}`);
  const theirFile = await ask(theirs, `/api/v1/websites/sites/${b.id}/databases/${b.user}_wp/download`, {});
  const notTheirs = [await ask(theirs, `/api/v1/websites/sites/${a.id}/databases/${a.user}_wp/download`, {}), await ask(theirs, `/api/v1/websites/sites/${b.id}/databases/${a.user}_wp/download`, {})];
  const got = await theirs.evaluate(async (url) => { const r = await fetch(url); return `${r.status} ${r.headers.get("content-type")} ${(await r.arrayBuffer()).byteLength > 100}`; }, theirFile.body.url ?? "/");
  check("they can download their own database, and not another website's", theirFile.status === 201 && got === "200 application/gzip true" && notTheirs.every((r) => r.status === 403 || r.status === 404), `${theirFile.status} ${got} ${notTheirs.map((r) => r.status).join(" ")}`);
  const theirTab = await customer.newPage();
  await theirTab.goto(opened.body.url ?? pmaOrigin);
  await theirTab.locator("#pma_navigation_tree").waitFor({ timeout: 60000 }).catch(() => {});
  check("phpMyAdmin lists their database", (await theirTab.locator("#pma_navigation_tree").innerText().catch(() => "")).includes(`${b.user}_wp`));
  // One more of the admin's own, which must stay, and a second link of the
  // customer's, not used before the login is turned off.
  const mine = await ask(page, theirClick, {});
  const unused = await ask(theirs, theirClick, {});
  const unusedAt = Date.now();
  check("the VM sees their two temporary users, and the admin's", mine.status === 201 && unused.status === 201 && guestStep(`opened ${guestDir} customer:${login} 2`), `${mine.status} ${unused.status}`);
  const off = await ask(page, `/api/v1/session/customers/${login}/state`, { disabled: true });
  const shut = await theirTab.reload();
  check("once the admin turns their login off, their open phpMyAdmin asks for a new sign-in (401)", off.status === 200 && shut?.status() === 401 && (await theirTab.locator("h1").innerText()) === "phpMyAdmin needs a new sign-in.", `${off.status} ${shut?.status()}`);
  await theirTab.screenshot({ path: join(outDir, "1440-phpmyadmin-login-off.png") });
  const late = await theirTab.goto(unused.body.url ?? pmaOrigin);
  check("the link they had not used is refused (403)", late?.status() === 403, String(late?.status()));
  console.log(`  ${Math.round((Date.now() - unusedAt) / 1000)} s after it was made; a link works for 60 s`);
  check("the VM sees both temporary users dropped, and the others left", guestStep(`ended ${guestDir} customer:${login}`));
  await customer.close();

  console.log("## VM: the temporary users expire (proof build: 2 minutes)");
  check("the VM sees the sweeper drop it", guestStep("expire"));
  const after = await again.goto(`${pmaOrigin}/index.php`);
  check("then the admission cookie no longer lets the browser in (401)", after?.status() === 401 && (await again.locator("h1").innerText()) === "phpMyAdmin needs a new sign-in.");
  await again.screenshot({ path: join(outDir, "1440-phpmyadmin-expired.png") });
  await tab.reload();
  check("the open phpMyAdmin tab asks for a new sign-in too", (await tab.locator("h1").first().innerText().catch(() => "")).trim() === "phpMyAdmin needs a new sign-in.");

  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await shows(page, "open-phpmyadmin");
  check("the Databases page fits a phone screen", await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1));
  await page.screenshot({ path: join(outDir, "390-databases-tab.png"), fullPage: true });
  check("no browser errors on the panel's pages", errors.length === 0, errors.slice(0, 3).join(" | "));
} catch (e) {
  await shown?.screenshot({ path: join(outDir, "1440-stopped-here.png") }).catch(() => {});
  check("the browser run finished", false, String(e).slice(0, 300));
} finally {
  await browser.close();
}
const failed = checks.filter((c) => !c.ok).length;
console.log(`RESULT (browser): ${checks.length - failed} passed, ${failed} failed`);
process.exit(failed ? 1 : 0);
