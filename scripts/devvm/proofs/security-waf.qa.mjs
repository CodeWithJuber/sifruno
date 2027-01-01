// The web application firewall, run by `proof.sh security-waf` against a panel
// in the dev VM that runs as sifpanel with the real broker (--waf): the
// firewall is installed as install.sh --waf does it, an admin turns it on in
// Security, a visitor sends SQL injection in the query, a form, a JSON body and
// a multipart body to a real WordPress website and a PHP one, in Detect only
// and in Block, a real WordPress sign-in and a post through its editor's REST
// API go through, a page the page cache kept while the firewall was off is
// checked once it is on, a rule switched off for one website stops firing
// there only, and a customer sees and changes only their own website's part.
// It prints no key, link, password or code.
//   node security-waf.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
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
const secretWords = [];
const safe = (text) => secretWords.reduce((t, word) => t.replaceAll(word, "(secret)"), text);
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${safe(String(detail))})` : ""}`); return ok; };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const errors = [];
const inGuest = (...args) => execFileSync(guest, args, { encoding: "utf8" });
const withInput = (input, ...args) => execFileSync(guest, args, { encoding: "utf8", input });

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
const lastStep = new Map();
async function code(secret) {
  const now = () => Math.floor((Date.now() - 2000) / 30000);
  const next = Math.max(now(), (lastStep.get(secret) ?? 0) + 1);
  while (next > now() + 1) await sleep(500);
  lastStep.set(secret, next);
  return hotp(secret, next);
}
const newPassword = () => { const p = `proof ${randomBytes(12).toString("hex")}`; secretWords.push(p); return p; };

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
async function open(name) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, ignoreHTTPSErrors: Boolean(httpsOrigin) });
  const page = await context.newPage();
  page.setDefaultTimeout(180_000);
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503)\b/.test(m.text())) errors.push(`${name}: ${m.text()}`); });
  return { name, context, page };
}
async function signIn({ page }, login, path = "/security") {
  await page.goto(base + path);
  await page.getByLabel("Username", { exact: true }).fill(login.name);
  await page.getByLabel("Password", { exact: true }).fill(login.password);
  await page.getByLabel("6-digit code", { exact: true }).fill(await code(login.secret));
  const answer = page.waitForResponse((r) => r.url().endsWith("/api/v1/session/login"));
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  return (await answer).status();
}
async function setUp({ page }, link, name) {
  await page.goto("about:blank");
  await page.goto(`${base}/setup#${link.split("#")[1]}`);
  const secret = (await page.getByTestId("customer-setup-secret").textContent()).replace(/\s+/g, "");
  secretWords.push(secret);
  const login = { name, password: newPassword(), secret };
  await page.getByLabel("Password", { exact: true }).fill(login.password);
  await page.getByTestId("customer-setup-code").fill(await code(secret));
  await page.getByTestId("customer-setup-submit").click();
  await page.getByTestId("customer-setup-welcome").waitFor();
  return login;
}
// Light and dark, left to right and right to left, at a desktop's and a
// phone's width: nothing runs out at the side.
async function shoot(page, name, part) {
  const wide = [];
  for (const [width, height] of [[1440, 900], [390, 844]]) for (const theme of ["light", "dark"]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(([dark, d]) => { document.documentElement.classList.toggle("dark", dark); document.documentElement.dir = d; }, [theme === "dark", dir]);
    await page.getByTestId(part).scrollIntoViewIfNeeded();
    await page.waitForTimeout(250);
    const label = `${width}-${theme}-${dir}-${name}`;
    if (await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('[role="dialog"]')].some((e) => e.scrollWidth > e.clientWidth + 1))) wide.push(label);
    if ((theme === "light") === (dir === "ltr")) await page.screenshot({ path: join(outDir, `${label}.png`) });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  check(`${name}: nothing runs out at the side at 1440 and 390 px, light and dark, both directions`, wide.length === 0, wide.join(", "));
}
const attr = (page, id, name) => page.getByTestId(id).first().getAttribute(name);
async function until(page, id, name, value) {
  await page.waitForFunction(([id, name, value]) => document.querySelector(`[data-testid="${id}"]`)?.getAttribute(name) === value, [id, name, value], { timeout: 12 * 60_000 });
}

// ---- The visitor ------------------------------------------------------------------

// The same attack four ways: rule 942100 alone finds it (lab, docs/proofs/security-waf-lab).
const inject = "admin' OR '1'='1";
// The WordPress website answers at /, the PHP one at its own /shop.php.
const pages = new Map();
const at = (h) => pages.get(h) ?? "/";
// Every request asks for an address not asked for before. The wizard's
// WordPress has LiteSpeed Cache, whose pages OpenLiteSpeed keeps for each
// query string (qsCache 1), and OpenLiteSpeed answers a page it keeps without
// the firewall: its cache module turns ModSecurity off for a cache hit. A
// GET asked again would test the cache, not the rules.
let visits = 0;
const fresh = () => `visit=${Date.now().toString(36)}${(++visits).toString(36)}`;
const attacks = [
  ["in the query", (h) => withInput("", "ask", h, "GET", `${at(h)}?id=${encodeURIComponent(inject)}&${fresh()}`)],
  ["in a form's body", (h) => withInput(`user=${encodeURIComponent(inject)}&pass=x`, "ask", h, "POST", `${at(h)}?q=form&${fresh()}`, "application/x-www-form-urlencoded")],
  ["in a JSON body", (h) => withInput(JSON.stringify({ user: inject, pass: "x" }), "ask", h, "POST", `${at(h)}?q=json&${fresh()}`, "application/json")],
  ["in a multipart body", (h) => withInput(`user=${inject}\npass=x\n`, "multipart", h, `${at(h)}?q=upload&${fresh()}`)],
];
const answers = (h) => attacks.map(([, ask]) => Number(ask(h).trim()));
// Waits until every answer is the one expected: the web server's old workers
// finish their requests after a graceful restart.
async function becomes(h, wanted) {
  const since = Date.now();
  let got = answers(h);
  while (!got.every((s) => s === wanted) && Date.now() - since < 120_000) { await sleep(2000); got = answers(h); }
  return { ok: got.every((s) => s === wanted), got: got.join(" ") };
}
// A page, a search and a contact form. The form's fields are named as
// Contact Form 7 names them: WordPress reads its own query variables (name,
// p, s and others) from a POST's body too, and name=Anna asks it for the
// post called "anna", which is not there (404).
const normal = (h) => [withInput("", "ask", h, "GET", `${at(h)}?${fresh()}`), withInput("", "ask", h, "GET", `${at(h)}?s=sourdough+bread&${fresh()}`), withInput("your-name=Anna&your-message=Two+loaves+please%2C+thanks%21", "ask", h, "POST", `${at(h)}?q=contact&${fresh()}`, "application/x-www-form-urlencoded")].map((s) => Number(s.trim()));
// The query attack at one address, asked twice with the firewall off, so the
// page cache keeps it, twice in Detect only and again in Block: the answer
// and OpenLiteSpeed's X-LiteSpeed-Cache header. Turning the firewall on
// empties the website's page cache, and so does the switch to Block, since
// Detect only lets the attack through and the cache keeps that page again.
const kept = `/?id=${encodeURIComponent(inject)}`;
const cached = (h) => withInput("", "cached", h, kept).trim();

let admin, serverFirewall;
try {
  step("1. The firewall is installed as install.sh --waf does it");
  console.log(`  ${inGuest("prepare").trim()}`);
  admin = new Client();
  check("the access key signs in on the server", (await admin.call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const root = { name: "admin", password: newPassword(), secret: (await admin.call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret };
  secretWords.push(root.secret);
  check("the admin is set up", (await admin.call("POST", "/api/v1/session/setup/admin", { username: "admin", password: root.password, totp_code: await code(root.secret) })).status < 300);
  serverFirewall = (await admin.call("GET", "/api/v1/websites/firewall")).value;
  check("the panel finds it set up and ready, off, in Detect only", serverFirewall.offered === true && serverFirewall.ready === true && serverFirewall.enabled === false && serverFirewall.mode === "detect", JSON.stringify(serverFirewall));
  check("the web server's config has no module block yet", inGuest("engine").trim() === "none");

  step("2. A WordPress website, a PHP website and a customer");
  const domain = makeSite.replace(/^make:/, ""), neighbour = `php-${domain}`;
  const wpPassword = newPassword();
  const started = await admin.call("POST", "/api/v1/websites/wordpress", { domain, title: "Proof bakery", admin_user: "proofadmin", admin_email: "proof@proof.test", admin_password: wpPassword, php_version: "8.3" });
  let job = started.value.job;
  for (const since = Date.now(); job && !["succeeded", "failed"].includes(job.state) && Date.now() - since < 25 * 60_000;) { await sleep(4000); job = (await admin.call("GET", `/api/v1/websites/jobs/${job.id}`)).value.job ?? job; }
  const php = await admin.call("POST", "/api/v1/websites/php", { domain: neighbour, php_version: "8.3", database: "none" });
  let phpJob = php.value.job;
  for (const since = Date.now(); phpJob && !["succeeded", "failed"].includes(phpJob.state) && Date.now() - since < 15 * 60_000;) { await sleep(3000); phpJob = (await admin.call("GET", `/api/v1/websites/jobs/${phpJob.id}`)).value.job ?? phpJob; }
  const sites = (await admin.call("GET", "/api/v1/websites/sites")).value.sites ?? [];
  const wp = sites.find((s) => s.domain === domain), other = sites.find((s) => s.domain === neighbour);
  if (!check("both websites are made", job?.state === "succeeded" && phpJob?.state === "succeeded" && wp && other, `${job?.state} ${phpJob?.state}`)) throw new Error("no websites to go on with");
  // A page of its own on the PHP website, which answers a POST too.
  const saved = await admin.call("POST", `/api/v1/websites/sites/${other.account_id}/files/save`, { path: "public_html/shop.php", content: "<?php echo 'the neighbour: ', $_SERVER['REQUEST_METHOD'];\n", expected_version: "" });
  pages.set(neighbour, "/shop.php");
  check("the PHP website has a page of its own that answers a POST too", saved.status === 200, String(saved.status));
  const wpFirewall = `/api/v1/websites/sites/${wp.account_id}/firewall`, otherFirewall = `/api/v1/websites/sites/${other.account_id}/firewall`;
  const wpState = (await admin.call("GET", wpFirewall)).value, otherState = (await admin.call("GET", otherFirewall)).value;
  check("the WordPress website has the WordPress exclusions on by default, the PHP one not", wpState.wordpress === true && otherState.wordpress === false, `${JSON.stringify(wpState)} ${JSON.stringify(otherState)}`);
  const made = await admin.call("POST", "/api/v1/session/customers", { username: customer, websites: [wp.account_id] });
  check("the admin makes a login for the WordPress website's customer", made.status === 200 && /\/setup#/.test(made.value.setup_link ?? ""), String(made.status));
  check("off: the attacks reach both websites", (await becomes(domain, 200)).ok && (await becomes(neighbour, 200)).ok);
  const twice = [cached(domain), cached(domain)];
  console.log(`  the query attack at one address on the WordPress website, asked twice: ${twice.join(", ")}`);
  check("off: the page cache keeps that address, the second answer is a cache hit", /^200 /.test(twice[0]) && twice[1] === "200 cache=hit", twice.join(", "));

  step("3. Security: the admin turns the firewall on, in Detect only");
  const a = await open("the admin's browser");
  check("the admin signs in", await signIn(a, root) === 200);
  const { page } = a, by = (id) => page.getByTestId(id);
  await by("firewall-enabled").waitFor();
  check("the Security page shows the firewall off", await attr(page, "server-firewall", "data-enabled") === "false");
  await shoot(page, "security-off", "server-firewall");
  await by("firewall-enabled").click();
  await until(page, "server-firewall", "data-enabled", "true");
  check("it says it is on, in Detect only", /on, in Detect only/.test(await by("firewall-notice").innerText()));
  check("the web server's module block reads DetectionOnly", /SecRuleEngine DetectionOnly/.test(inGuest("engine")), inGuest("engine"));
  let mark = Number(inGuest("log-lines").trim());
  check("Detect only refuses nothing", (await becomes(domain, 200)).ok && (await becomes(neighbour, 200)).ok);
  const detected = inGuest("log-since", String(mark), domain).trim().split("\n").filter(Boolean);
  console.log(detected.map((l) => `  ${l}`).join("\n"));
  const inDetect = [cached(domain), cached(domain)];
  console.log(`  that address asked twice in Detect only: ${inDetect.join(", ")}`);
  check("turning the firewall on emptied the page cache: that address is made again, then kept", inDetect[0] === "200 cache=miss" && inDetect[1] === "200 cache=hit", inDetect.join(", "));
  check("and the log has the four requests, let through by rule 942100", detected.filter((l) => /^200 let-through (GET|POST) .*\b942100\b/.test(l)).length >= 4, detected.join(" | "));
  await page.reload();
  await by("firewall-event").first().waitFor();
  const listed = await page.locator(`[data-testid="firewall-event"][data-account-id="${wp.account_id}"][data-blocked="false"]`).count();
  check("Security lists them for the WordPress website, marked let through", listed >= 4, String(listed));

  step("4. Block: the attacks are refused, WordPress works");
  await by("firewall-mode-block").click();
  await until(page, "server-firewall", "data-mode", "block");
  check("the web server's module block reads On", /SecRuleEngine On/.test(inGuest("engine")), inGuest("engine"));
  mark = Number(inGuest("log-lines").trim());
  for (const h of [domain, neighbour]) {
    const got = await becomes(h, 403);
    check(`${h === domain ? "WordPress" : "PHP"}: SQL injection ${attacks.map(([where]) => where).join(", ")} gets 403`, got.ok, got.got);
  }
  // The page the cache kept in Detect only went with the switch to Block,
  // so the rules see that address again.
  const again = cached(domain);
  console.log(`  that address asked again: ${again}`);
  check("the address the page cache kept in Detect only now gets 403", /^403 /.test(again), again);
  const ordinary = [...normal(domain), ...normal(neighbour)];
  check("a visitor's ordinary pages, search and form still get 200 on both", ordinary.every((s) => s === 200), ordinary.join(" "));
  const wpRun = withInput(`${wpPassword}\n`, "wp", domain, "proofadmin");
  console.log(wpRun.trim().split("\n").map((l) => `  ${l}`).join("\n"));
  check("WordPress: the administrator signs in", /^signin 302 to=\S*\/wp-admin\/?$/m.test(wpRun), wpRun);
  check("opens the editor", /^editor 200 nonce=yes$/m.test(wpRun), wpRun);
  // The wizard leaves WordPress's plain permalinks, so the editor saves
  // through /index.php?rest_route=; with pretty ones, through /wp-json/.
  check("publishes a post with a heading, a link with a query, quotes and a list", /^save 201 link=yes through=(\/wp-json\/wp\/v2\/posts|\/index\.php)$/m.test(wpRun), wpRun);
  check("and a visitor reads it", /^view 200 shown=yes$/m.test(wpRun), wpRun);
  // A large editor save is not refused for its size (sifruno-waf.conf): a
  // 1.3 MB JSON body reaches WordPress, which wants a sign-in (401); with an
  // SQL injection at its end it is refused (403).
  const long = "Our sourdough is baked every morning with flour, water and salt. ".repeat(21000);
  const big = (extra) => Number(withInput(JSON.stringify({ title: "Week", content: long, ...extra }), "ask", domain, "POST", "/index.php?rest_route=/wp/v2/posts", "application/json").trim());
  const clean = big({}), attack = big({ q: "1' UNION SELECT password FROM wp_users--" });
  check("a 1.3 MB JSON body reaches WordPress, and one with an attack at its end is refused", ![400, 403].includes(clean) && attack === 403, `${clean} ${attack}`);
  const blocked = inGuest("log-since", String(mark), domain).trim().split("\n").filter(Boolean);
  check("the log has the refused requests, and none of the sign-in or the post", blocked.filter((l) => /^403 refused/.test(l)).length >= 4 && !blocked.some((l) => /^(200|201|302) /.test(l)), blocked.join(" | "));
  const privateLog = inGuest("log-private");
  check("the log's folder is root's alone, and the log holds no cookie or credential header", /^folder root 700,/m.test(privateLog) && /: 0$/m.test(privateLog), privateLog);
  await page.reload();
  await by("firewall-event").first().waitFor();
  check("Security lists the refused requests", await page.locator(`[data-testid="firewall-event"][data-account-id="${wp.account_id}"][data-blocked="true"]`).count() >= 4);
  await by("firewall-event-details").first().locator("summary").click();
  await shoot(page, "security-block", "server-firewall");

  step("5. A rule switched off for one website stops firing there only");
  await page.goto(`${base}/websites/sites/${other.account_id}/protection`);
  await by("site-firewall-rule-input").waitFor();
  await by("site-firewall-rule-input").fill("949110");
  await by("site-firewall-rule-add").click();
  check("a score rule is refused at the field, before anything is sent", await by("site-firewall-rule-error").isVisible());
  await by("site-firewall-rule-input").fill("942100");
  await by("site-firewall-rule-add").click();
  await until(page, "site-firewall", "data-rules-off", "942100");
  check("the PHP website's config leaves rule 942100 out", /SecRuleRemoveById 942100/.test(inGuest("site", other.account_id)), inGuest("site", other.account_id));
  const off = await becomes(neighbour, 200);
  check("there the four attacks get through", off.ok, off.got);
  const still = await becomes(domain, 403);
  check("on the WordPress website they are still refused", still.ok, still.got);
  await shoot(page, "site-rule-off", "site-firewall");
  await by("site-firewall-rule-on").first().click();
  await until(page, "site-firewall", "data-rules-off", "");
  check("switched on again, it refuses them there too", (await becomes(neighbour, 403)).ok);

  step("6. The customer sees and changes only their own website's part");
  const c = await open("the customer's browser");
  await setUp(c, made.value.setup_link, customer);
  await c.page.goto(`${base}/websites/sites/${wp.account_id}/protection`);
  await c.page.getByTestId("site-firewall-on").waitFor();
  await c.page.getByTestId("firewall-event").first().waitFor();
  const theirs = await c.page.getByTestId("firewall-event").evaluateAll((rows) => rows.map((r) => r.getAttribute("data-account-id")));
  check("the customer's list has their website's requests only", theirs.length > 0 && theirs.every((id) => id === wp.account_id), theirs.join(" "));
  const call = (path, body) => c.page.evaluate(async ([path, body]) => { const s = await (await fetch("/api/v1/session")).json(); const r = await fetch(path, body ? { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": s.csrf_token }, body: JSON.stringify(body) } : {}); return { status: r.status, text: await r.text() }; }, [path, body]);
  const server = await call("/api/v1/websites/firewall"), serverEvents = await call("/api/v1/websites/firewall/events");
  check("the server's setting and its list of every website are refused to the customer", server.status === 403 && serverEvents.status === 403, `${server.status} ${serverEvents.status}`);
  const elsewhere = await call(`${otherFirewall}/events`), change = await call(otherFirewall, { off: true, rules_off: [], expected_revision: 1 });
  check("the other website's list and setting are not theirs", [403, 404].includes(elsewhere.status) && [403, 404].includes(change.status) && !elsewhere.text.includes(neighbour), `${elsewhere.status} ${change.status}`);
  await shoot(c.page, "customer", "site-firewall");
  await c.page.getByTestId("site-firewall-on").click();
  await until(c.page, "site-firewall", "data-off", "true");
  check("the customer turns the firewall off for their website: the attacks reach it", (await becomes(domain, 200)).ok);
  check("and the PHP website is still protected", (await becomes(neighbour, 403)).ok);
  await c.page.getByTestId("site-firewall-on").click();
  await until(c.page, "site-firewall", "data-off", "false");
  check("turned on again, it refuses them", (await becomes(domain, 403)).ok);
  // The admin's setting "Customers may change the firewall on their websites".
  await page.goto(`${base}/security`);
  await by("firewall-customers").waitFor();
  await by("firewall-customers").click();
  await until(page, "server-firewall", "data-customers", "false");
  await c.page.reload();
  await c.page.getByTestId("site-firewall-locked").waitFor();
  check("with customers' changes off, their Protection page is read-only and says so", (await c.page.getByTestId("site-firewall-on").isDisabled()) && /can change the firewall on this website now/.test(await c.page.getByTestId("site-firewall-locked").innerText()));
  const mySetting = JSON.parse((await call(`/api/v1/websites/sites/${wp.account_id}/firewall`)).text);
  const locked = await call(`/api/v1/websites/sites/${wp.account_id}/firewall`, { off: true, rules_off: mySetting.rules_off, expected_revision: mySetting.revision });
  check("and a change from their session is refused (403) with a plain message", locked.status === 403 && /Only an admin of this server can change the firewall on a website now/.test(locked.text), `${locked.status} ${locked.text.slice(0, 200)}`);
  await shoot(c.page, "customer-locked", "site-firewall");
  await by("firewall-customers").click();
  await until(page, "server-firewall", "data-customers", "true");
  await c.context.close();

  step("7. What Activity says");
  const activity = (await admin.call("GET", "/api/v1/activity?limit=200")).value.items ?? [];
  const mine = activity.filter((e) => ["set-firewall", "set-website-firewall"].includes(e.operation));
  check("Activity has the server's and the websites' changes, the customer's among them", mine.some((e) => e.operation === "set-firewall" && e.status === 200) && mine.some((e) => e.operation === "set-website-firewall" && String(e.actor).includes(customer)), JSON.stringify(mine.slice(0, 3)));
  check("no page reports a script error", errors.length === 0, errors.join(" | "));
} catch (error) {
  check("the run finished", false, String(error?.stack ?? error).slice(0, 900));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`), mask: [page.getByTestId("customer-setup-secret")] }).catch(() => {});
} finally {
  // Off again, so that no website's config reads the rules, then what prepare added goes.
  try {
    const now = (await admin?.call("GET", "/api/v1/websites/firewall"))?.value;
    if (now?.enabled) {
      const offAgain = await admin.call("POST", "/api/v1/websites/firewall", { enabled: false, mode: "detect", expected_revision: now.revision });
      check("the admin turns the firewall off at the end", offAgain.status === 200, String(offAgain.status));
    }
    console.log(`  ${inGuest("finish").trim()}`);
  } catch (error) { console.log(`  the firewall's files may still be on the server: ${String(error?.message ?? error).split("\n")[0]}`); }
  await browser.close();
}
console.log(failed ? `\n${failed} check(s) FAILED` : "\nall checks passed");
process.exit(failed ? 1 : 0);
