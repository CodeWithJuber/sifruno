// Browser checks of "WordPress admin", run by `proof.sh wordpress-login` against
// a panel in the dev VM that runs as sifpanel with the real broker, MariaDB and
// OpenLiteSpeed. The wizard makes a WordPress website and, for the refusals, a
// PHP website. One press on the website's page opens its wp-admin in a new tab,
// signed in. Then a visitor outside the VM tries the link again, a changed one,
// one that has ended, one on the other website and one twice at once; the
// website gets a second administrator, an address at www., at https behind a
// proxy and from wp-config.php, a WordPress that does not start, one that
// hangs, an address that is not its own, and is suspended. A customer
// presses the button, and a plan takes it away. At the end no file of a
// sign-in is in the website, nothing else in it changed, and none of the
// links' secrets is in a log. They exist only here. It deletes both websites
// however it ends, and stops itself after 60 minutes.
//   node wordpress-login.qa.mjs <origin> <web-port> <key-file> <out-dir> <domain>
//     <other-domain> <guest-command> [chrome]
// web-port: this computer's port for the web server's port 80 in the VM.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import http from "node:http";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, webPort, keyFile, outDir, domain, other, guestCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const adminPassword = `qa login ${randomBytes(12).toString("hex")}`;
const wordpressPassword = randomBytes(15).toString("base64url");
const began = Math.floor(Date.now() / 1000);
const deadline = Date.now() + 60 * 60 * 1000;
// What is left of the run, at most `ms`: no wait outlasts the run.
const within = (ms) => Math.max(1000, Math.min(ms, deadline - Date.now()));
const checks = [], errors = [], secrets = [];
// A link's secret is never printed, whatever a check has to say.
const clean = (text) => secrets.reduce((all, secret) => all.replaceAll(secret, "(secret)"), String(text));
const check = (name, ok, detail = "") => { checks.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${clean(detail)})` : ""}`); return Boolean(ok); };
const need = (name, ok, detail) => { if (!check(name, ok, detail)) throw new Error(`cannot go on: ${name}`); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const guest = (...words) => execFileSync(guestCommand, words, { encoding: "utf8", timeout: 600_000, maxBuffer: 256 << 20, stdio: ["ignore", "pipe", "inherit"] }).trim();
const values = (text) => Object.fromEntries(text.split("\n").map((line) => [line.slice(0, line.indexOf("=")), line.slice(line.indexOf("=") + 1)]));
const oneLine = (text) => text.replace(/\s+/g, " ").trim();
const over = "This sign-in link no longer works", again = "press \"WordPress admin\" again";

// RFC 6238 with the panel's parameters, to act as the authenticator app.
function totp(secret, step) {
  let bits = "";
  for (const c of secret) bits += "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(step));
  const h = createHmac("sha1", key).update(msg).digest();
  return String((h.readUInt32BE(h[h.length - 1] & 15) & 0x7fffffff) % 1000000).padStart(6, "0");
}

// A visitor outside the VM: one request to the web server, for that website.
const visit = (url, { secret, host } = {}) => new Promise((resolve, reject) => {
  const at = new URL(url), body = secret === undefined ? undefined : new URLSearchParams({ secret }).toString();
  const request = http.request({ host: "127.0.0.1", port: Number(webPort), path: at.pathname, method: body === undefined ? "GET" : "POST", timeout: 120_000,
    headers: { Host: host ?? at.host, ...(body === undefined ? {} : { "Content-Type": "application/x-www-form-urlencoded", "Content-Length": Buffer.byteLength(body) }) } }, (response) => {
    const parts = [];
    response.on("data", (part) => parts.push(part));
    response.on("end", () => resolve({ status: response.statusCode, headers: response.headers, body: Buffer.concat(parts).toString("utf8") }));
  });
  request.on("timeout", () => request.destroy(new Error("no answer in 2 minutes")));
  request.on("error", reject);
  request.end(body);
});
const signsIn = (answer) => answer.status === 303 && answer.headers.location === `http://${domain}/wp-admin/` && (answer.headers["set-cookie"] ?? []).some((c) => c.startsWith("wordpress_logged_in_"));
const refuses = (answer) => answer.status === 403 && answer.body.includes(over) && answer.body.includes(again) && !answer.headers["set-cookie"];
const said = (answer) => `HTTP ${answer.status} ${oneLine(answer.body.replace(/<style.*?<\/style>/s, "").replace(/<[^>]*>/g, " ")).slice(0, 200)}`;

const browser = await chromium.launch({ headless: true, handleSIGINT: false, handleSIGTERM: false, handleSIGHUP: false, ...(chrome ? { executablePath: chrome } : {}),
  args: ["--no-proxy-server", `--host-resolver-rules=MAP ${domain}:80 127.0.0.1:${webPort}, MAP ${other}:80 127.0.0.1:${webPort}`] });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
let page = await context.newPage();
// Being stopped, or out of time, is a failed step like any other: the page is
// gone, the step that needs it fails, and the end of the run cleans up.
const stop = (why) => { console.log(`  stopped: ${why}`); void page.close(); };
for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) process.on(signal, () => stop(signal));
const watchdog = setTimeout(() => stop("60 minutes are over"), within(Infinity));
process.stdout.on("error", () => {});
page.setDefaultTimeout(60_000);
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503|504)\b/.test(m.text())) errors.push(`console: ${m.text()}`); });
const by = (id) => page.getByTestId(id);

const call = (method, url, body) => page.evaluate(async ({ method, url, body }) => {
  const headers = { Accept: "application/json" };
  if (method !== "GET") {
    headers["Content-Type"] = "application/json";
    headers["X-CSRF-Token"] = (await (await fetch("/api/v1/session")).json()).csrf_token;
  }
  const response = await fetch(url, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const text = await response.text();
  let json; try { json = JSON.parse(text); } catch { /* not JSON */ }
  return { status: response.status, text, json };
}, { method, url, body });
const keep = (link) => { secrets.push(link.slice(link.indexOf("#") + 1)); return link; };

async function until(what, seconds, ready) {
  for (const end = Date.now() + within(seconds * 1000); Date.now() < end;) { if (await ready()) return true; await sleep(5000); }
  console.log(`  waited ${seconds} s for ${what}`);
  return false;
}
async function shoot(name) {
  for (const [width, height] of [[390, 844], [1440, 900]]) {
    await page.setViewportSize({ width, height });
    await sleep(600);
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    check(`${name} fits at ${width} px`, wide <= 1, `${wide} px too wide`);
    await page.screenshot({ path: join(outDir, `${width}-${name}.png`) });
  }
}

// Presses what opens WordPress admin, in a browser that is not signed in to the
// website, and answers the new tab, and the link the panel got for it.
async function press(button) {
  await context.clearCookies({ domain });
  const [tab, response] = await Promise.all([context.waitForEvent("page"), page.waitForResponse((r) => r.url().endsWith("/wordpress-login"), { timeout: within(200_000) }), button.click()]);
  const answer = await response.json().catch(() => ({}));
  return { tab, status: response.status(), answer, link: answer.url ? keep(answer.url) : undefined };
}
async function atAdmin(tab, who, what) {
  const arrived = await tab.waitForURL(`http://${domain}/wp-admin/`, { timeout: within(180_000) }).then(() => true, () => false);
  const name = arrived ? oneLine(await tab.locator("#wp-admin-bar-my-account").innerText({ timeout: within(120_000) }).catch(() => "")) : "";
  return check(`${what}: wp-admin is open in the new tab, signed in as ${who}`, arrived && name.includes(who), `${tab.url()} ${name}`);
}
// The words of the panel's dialog when WordPress admin did not open.
async function refusal() {
  await by("wordpress-admin-problem").waitFor({ timeout: within(200_000) });
  return oneLine(await by("wordpress-admin-problem").innerText());
}
const closeDialog = async () => { await page.keyboard.press("Escape"); await by("wordpress-admin-dialog").waitFor({ state: "detached" }); };

let id, user;
try {
  console.log("## The admin signs in");
  await page.goto(origin + "/");
  await by("setup-key").waitFor();
  await page.getByLabel("Access key", { exact: true }).fill(readFileSync(keyFile, "utf8").trim());
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await by("setup-account").waitFor();
  await page.getByLabel("Username", { exact: true }).fill("admin");
  await page.getByLabel("Password", { exact: true }).fill(adminPassword);
  await page.getByLabel("Password again", { exact: true }).fill(adminPassword);
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await by("setup-code").waitFor();
  const secret = (await by("setup-secret").textContent()).replace(/\s+/g, "");
  await page.getByLabel("6-digit code from the app", { exact: true }).fill(totp(secret, Math.floor(Date.now() / 30000)));
  await page.getByRole("button", { name: "Create admin account", exact: true }).click();
  await by("signed-in-as").waitFor({ timeout: within(180_000) });
  check("the admin is signed in", true);

  console.log("## A WordPress website, and a PHP website beside it");
  const make = async (kind, body) => {
    const started = await call("POST", `/api/v1/websites/${kind}`, { php_version: "8.3", ...body });
    need(`the wizard starts for ${body.domain}`, started.status === 202, `HTTP ${started.status} ${started.text.slice(0, 300)}`);
    let job = started.json.job;
    await until(`${body.domain} to be made`, 1200, async () => { job = (await call("GET", `/api/v1/websites/jobs/${job.id}`)).json?.job ?? job; return job.state !== "running"; });
    need(`${body.domain} is made`, job.state === "succeeded", `${job.state} ${JSON.stringify(job.error ?? "")}`);
    return (await call("GET", "/api/v1/websites/sites")).json.sites.find((s) => s.domain === body.domain);
  };
  const site = await make("wordpress", { domain, title: "Sifruno sign-in proof", admin_user: "proofadmin", admin_email: "proof@proof.test", admin_password: wordpressPassword });
  const plain = await make("php", { domain: other, database: "none" });
  id = site.account_id; user = site.username;
  const api = (of, body = {}) => call("POST", `/api/v1/websites/sites/${of}/wordpress-login`, body);
  // A link asked for, and not opened in the browser. Who it is for is named
  // once there are several administrators.
  let who = {};
  const fresh = async () => {
    const r = await api(id, who);
    if (!r.json?.url) throw new Error(`no link: HTTP ${r.status} ${r.text.slice(0, 300)}`);
    const [url, secret] = keep(r.json.url).split("#");
    return { url, secret };
  };
  const pages = () => guest("pages", user).split("\n").filter(Boolean).map((line) => { const [name, type, owner, mode, waiting] = line.split("\t"); return { name, type, owner, mode, waiting: waiting ?? "" }; });
  const before = values(guest("state", user));
  need("the website's own state can be read", before.plugins !== "" && before.foreign === "0", JSON.stringify(before));

  console.log("## One press on the website's page");
  await page.goto(`${origin}/websites/sites/${id}`);
  await by("open-admin").waitFor({ timeout: within(120_000) });
  check("the button keeps WordPress's own address", (await by("open-admin").getAttribute("href")) === `http://${domain}/wp-admin/`, await by("open-admin").getAttribute("href"));
  const first = await press(by("open-admin"));
  need("the panel answers with a link on the website's own address", first.link?.startsWith(`http://${domain}/sifruno-login-`), `HTTP ${first.status} ${JSON.stringify(first.answer)}`);
  // The one-time page is taken away 3 to 4 minutes after the press: what it
  // must show comes before anything slow.
  await first.tab.waitForURL(`http://${domain}/wp-admin/`, { waitUntil: "commit", timeout: within(150_000) }).catch(() => {});
  const [usedUrl, usedSecret] = first.link.split("#");
  const second = await visit(usedUrl, { secret: usedSecret });
  const usedPage = pages();
  const usedTab = await context.newPage();
  await usedTab.goto(first.link, { timeout: within(120_000) });
  await sleep(2000);
  const words = oneLine(await usedTab.locator("main").innerText().catch(() => usedTab.url().split("#")[0]));
  await usedTab.screenshot({ path: join(outDir, "1440-used-link.png") });
  await usedTab.close();
  if (!(await atAdmin(first.tab, "proofadmin", "one press"))) throw new Error("cannot go on: nobody is signed in");
  check("the used link signs nobody in", refuses(second), said(second));
  check("the browser gets a plain page that says to press the button again", words.includes(over) && words.includes(again), words);
  check("the website holds one page of a sign-in, its own user's, and nothing waits in it", usedPage.length === 1 && usedPage[0].type === "f" && usedPage[0].owner === `${user}:${user}` && usedPage[0].waiting === "", JSON.stringify(usedPage));
  check("no dialog was in the way", await by("wordpress-admin-dialog").count() === 0);
  check("the tab cannot reach the panel", await first.tab.evaluate(() => window.opener === null));
  const past = (await (await context.newCDPSession(first.tab)).send("Page.getNavigationHistory")).entries.map((entry) => entry.url);
  check("the tab's history holds no secret", past.length > 0 && !past.some((url) => url.includes(secrets[0])), past.join(" "));
  await first.tab.screenshot({ path: join(outDir, "1440-wp-admin.png") });
  await first.tab.goto(`http://${domain}/wp-admin/users.php`, { timeout: within(180_000) });
  check("it may do what an administrator may: it lists the users", await first.tab.locator("#the-list").innerText().then((t) => t.includes("proofadmin"), () => false));
  await first.tab.close();

  console.log("## What a visitor gets");
  let link = await fresh();
  const waiting = pages().filter((p) => p.waiting);
  check("what waits is the secret's digest, its end and the user, and not the secret", waiting.length === 1 && /^\{"secret_sha256":"[a-f0-9]{64}","ends":\d+,"user":\d+\}$/.test(waiting[0].waiting) && !waiting[0].waiting.includes(link.secret), clean(JSON.stringify(waiting)));
  const opened = [await visit(link.url), await visit(link.url)];
  check("opening the address without the secret signs nobody in and is never kept by a cache", opened.every((a) => a.status === 200 && !a.headers["set-cookie"] && /no-store/.test(a.headers["cache-control"] ?? "") && !/hit/i.test(a.headers["x-litespeed-cache"] ?? "")), JSON.stringify(opened.map((a) => a.headers)));
  const elsewhere = await visit(link.url, { secret: link.secret, host: other });
  check("the other website does not know the link", elsewhere.status === 404 && !elsewhere.headers["set-cookie"], said(elsewhere));
  const wrong = await visit(link.url, { secret: link.secret.slice(0, -1) + (link.secret.endsWith("A") ? "B" : "A") });
  check("a changed secret is refused", refuses(wrong), said(wrong));
  const late = await visit(link.url, { secret: link.secret });
  check("and the link is used up by that, also for the right one", refuses(late), said(late));

  link = await fresh();
  const both = await Promise.all([visit(link.url, { secret: link.secret }), visit(link.url, { secret: link.secret })]);
  check("of two at once exactly one is signed in", both.filter(signsIn).length === 1 && both.filter(refuses).length === 1, both.map(said).join(" | "));

  link = await fresh();
  await sleep(66_000);
  const ended = await visit(link.url, { secret: link.secret });
  check("after its minute the link is refused", refuses(ended), said(ended));

  console.log("## Several administrators");
  guest("people", user);
  await page.goto(`${origin}/websites`);
  await page.locator(`[data-testid="website-row"][data-domain="${domain}"]`).getByTestId("website-actions").click({ timeout: within(120_000) });
  const choice = await press(by("open-admin"));
  await by("wordpress-administrators").waitFor();
  const names = await by("wordpress-administrator").locator("bdi").allInnerTexts();
  check("the panel asks who, and lists the administrators and not the editor", JSON.stringify(names) === JSON.stringify(["proofadmin", "second"]), names.join(", "));
  check("the tab that waited is closed", choice.tab.isClosed());
  await shoot("who-to-sign-in-as");
  const chosen = await press(by("wordpress-administrator").nth(1));
  await atAdmin(chosen.tab, "second", "the second administrator, from the list of websites");
  await chosen.tab.close();
  const nobody = await api(id, { user_id: 3 });
  check("the editor cannot be asked for", nobody.status === 409 && !nobody.json?.url, `HTTP ${nobody.status} ${clean(nobody.text.slice(0, 200))}`);
  who = { user_id: (await api(id)).json?.administrators?.find((p) => p.login === "proofadmin")?.id };

  console.log("## The address WordPress has");
  const signsInAt = async (what, address, cookie) => {
    const made = await fresh();
    const answer = await visit(made.url, { secret: made.secret });
    check(what, made.url.startsWith(`${address}/sifruno-login-`) && answer.status === 303 && answer.headers.location === `${address}/wp-admin/` && (answer.headers["set-cookie"] ?? []).some((c) => c.startsWith(cookie)), `${made.url} ${said(answer)}`);
  };
  guest("address", user, `http://www.${domain}`);
  await signsInAt("at www., which is not listed as a domain of the website", `http://www.${domain}`, "wordpress_logged_in_");
  guest("address", user, `https://${domain}`);
  // A proxy such as Cloudflare speaks https to the browser and http to here.
  await signsInAt("at https that ends before this server: wp-admin gets the secure cookie it asks for", `https://${domain}`, "wordpress_sec_");
  guest("address", user, `http://${domain}`);
  guest("ask-address", user, "on");
  await signsInAt("at the address that wp-config.php takes from the request", `http://${domain}`, "wordpress_logged_in_");
  guest("ask-address", user, "off");

  console.log("## What the panel says when it cannot");
  await page.goto(`${origin}/websites/sites/${id}`);
  const refused = async (what, status, sentence, shot) => {
    const { tab, status: got } = await press(by("open-admin"));
    const text = await refusal();
    check(what, got === status && text.includes(sentence) && tab.isClosed(), `HTTP ${got} ${text}`);
    if (shot) await shoot(shot);
    await closeDialog();
  };
  link = await fresh();
  guest("break", user, "fatal");
  const broken = await visit(link.url, { secret: link.secret });
  check("WordPress that breaks between the press and the sign-in: a plain page says so, and nobody is signed in", broken.status === 500 && broken.body.includes("WordPress could not start") && !broken.headers["set-cookie"] && !broken.headers.location, said(broken));
  await refused("WordPress that does not start: the panel says so", 422, "WordPress stopped with an error, so nobody was signed in.", "wordpress-broken");
  guest("break", user, "slow");
  await refused("WordPress that hangs: the panel says it did not answer in time", 504, "WordPress did not answer in time, so nobody was signed in.");
  guest("mend", user);
  const calm = values(guest("state", user));
  check("nothing of the attempt that hung still runs", calm.wpcli === "0" && calm.units === "", JSON.stringify(calm));
  guest("address", user, "http://elsewhere.proof.test");
  await refused("WordPress with an address that is not this website's: nobody is sent there", 409, "WordPress uses an address that is not one of this website's domains");
  guest("address", user, `http://${domain}`);
  const php = await api(plain.account_id);
  check("a website without WordPress is told so", php.status === 409 && php.text.includes("found no WordPress"), `HTTP ${php.status} ${php.text.slice(0, 200)}`);

  console.log("## A customer, and a plan without it");
  const customer = `login-${randomBytes(3).toString("hex")}`;
  const made = await call("POST", "/api/v1/session/customers", { username: customer, websites: [id] });
  need("the website has a customer", made.status < 300, `HTTP ${made.status} ${made.text.slice(0, 200)}`);
  const view = async () => { await call("POST", "/api/v1/session/view-as", { username: customer }); await page.goto(`${origin}/websites/sites/${id}`); await by("open-admin").waitFor({ timeout: within(120_000) }); };
  const back = () => call("POST", "/api/v1/session/view-as/end", {});
  await view();
  const asked = await press(by("open-admin"));
  await by("wordpress-administrators").waitFor();
  await shoot("customer");
  const own = await press(by("wordpress-administrator").first());
  await atAdmin(own.tab, "proofadmin", "the website's customer");
  await own.tab.close();
  check("the customer was asked the same question", asked.status === 200 && asked.answer.administrators?.length === 2, JSON.stringify(asked.answer));
  const notOwn = await api(plain.account_id);
  check("another website's is not the customer's to open", notOwn.status === 404, `HTTP ${notOwn.status} ${clean(notOwn.text.slice(0, 200))}`);
  await back();
  const plans = (await call("GET", "/api/v1/websites/plans")).json;
  const saved = await call("POST", "/api/v1/websites/plans", { name: `No sign-in ${customer}`, disk_mib: 5120, processes: 100, memory_mib: 1024, cpu_percent: 100, io_mib_per_second: 50, iops: 2000, tools_off: ["wordpress"], expected_revision: plans.revision });
  const plan = saved.json?.plans?.find((p) => p.tools_off.includes("wordpress"));
  need("a plan without it is saved", plan, `HTTP ${saved.status} ${saved.text.slice(0, 300)}`);
  const put = await call("POST", `/api/v1/websites/sites/${id}/plan`, { plan: plan.id, expected_revision: (await call("GET", `/api/v1/websites/sites/${id}`)).json.revision });
  need("the website is on it", put.status === 200, `HTTP ${put.status} ${put.text.slice(0, 300)}`);
  await view();
  const without = await api(id);
  check("the server refuses the customer, in the plan's words", without.status === 403 && without.text.includes("plan does not include that"), `HTTP ${without.status} ${clean(without.text.slice(0, 200))}`);
  await context.clearCookies({ domain });
  const [login] = await Promise.all([context.waitForEvent("page"), by("open-admin").click()]);
  await login.waitForURL((url) => url.pathname === "/wp-login.php", { timeout: within(180_000) }).catch(() => {});
  check("the customer's button opens WordPress's own sign-in page", new URL(login.url()).pathname === "/wp-login.php" && await login.locator("#user_login").count() === 1, login.url());
  await login.close();
  await back();

  console.log("## Suspended, with a link that nobody used, and the Panel helper restarted");
  link = await fresh();
  const unused = link.url.slice(link.url.lastIndexOf("/") + 1);
  const revision = async () => (await call("GET", `/api/v1/websites/sites/${id}`)).json.revision;
  const suspended = await call("POST", `/api/v1/websites/sites/${id}/state`, { state: "suspended", expected_revision: await revision() });
  need("the website is suspended", suspended.status === 200, `HTTP ${suspended.status}`);
  const off = await visit(link.url, { secret: link.secret });
  check("the link made before that signs nobody in", !signsIn(off) && !off.headers["set-cookie"], said(off));
  need("the unused page is still there", pages().some((p) => p.name === unused), JSON.stringify(pages().map((p) => p.name)));
  const restarted = guest("restart-broker");
  need("the Panel helper is another process now", restarted === "restarted", restarted);
  check("it takes the unused page away, and every other one", await until("the pages to go", 360, async () => pages().length === 0), JSON.stringify(pages().map((p) => p.name)));
  await page.goto(`${origin}/websites/sites/${id}`);
  await refused("a suspended website: the panel says so, and who can resume it", 409, "This website is suspended or not set up yet, so its WordPress admin cannot be opened.", "suspended");
  const resumed = await call("POST", `/api/v1/websites/sites/${id}/state`, { state: "active", expected_revision: await revision() });
  need("the website is resumed", resumed.status === 200, `HTTP ${resumed.status}`);

  console.log("## What is left");
  await page.goto(`${origin}/websites/sites/${id}`);
  const last = await press(by("open-admin"));
  await by("wordpress-administrator").first().waitFor();
  const final = await press(by("wordpress-administrator").first());
  await atAdmin(final.tab, "proofadmin", "after all of it");
  check("the first tab of that press is closed", last.tab.isClosed());
  check("its page goes too", await until("the last page to go", 360, async () => pages().length === 0), JSON.stringify(pages().map((p) => p.name)));
  const after = values(guest("state", user));
  // "people" changed the users; the proof's own administrator is told apart by
  // a sign-in with the password the wizard was given.
  check("no plugin came or went, no file is left, and every file is the website's user's", after.plugins === before.plugins && after.extra === before.extra && after.foreign === "0", `${JSON.stringify(before)} ${JSON.stringify(after)}`);
  check("no WP-CLI and no unit is left", after.wpcli === "0" && after.units === "", JSON.stringify(after));
  check("no WordPress password changed since the second administrator came", after.passwords === calm.passwords, `${calm.passwords} ${after.passwords}`);
  const old = await browser.newContext();
  const form = await old.newPage();
  await form.goto(`http://${domain}/wp-login.php`, { timeout: within(180_000) });
  await form.locator("#user_login").fill("proofadmin");
  await form.locator("#user_pass").fill(wordpressPassword);
  await form.locator("#wp-submit").click();
  check("the WordPress password from before still signs in", await form.waitForURL((url) => url.pathname.startsWith("/wp-admin"), { timeout: within(180_000) }).then(() => true, () => false), form.url());
  await old.close();

  const logs = guest("logs", id, String(began));
  const lines = logs.split("\n");
  check("the access log has the visits to the one-time pages", lines.filter((line) => line.includes("sifruno-login-") && line.includes("POST")).length >= 8, `${lines.length} lines`);
  check(`none of the ${secrets.length} links' secrets is in a log of the website, the web server, the panel or the Panel helper`, secrets.length >= 8 && !secrets.some((s) => logs.includes(s)));
  const activity = await call("GET", "/api/v1/activity?limit=200");
  const entries = (activity.json?.items ?? []).filter((e) => e.operation === "open-website-wordpress");
  check("Activity says who opened it and as which WordPress user", entries.some((e) => e.actor === "local-operator" && e.admin === "admin" && e.status === 200 && e.ids?.wordpress_user === "proofadmin") && entries.some((e) => e.ids?.wordpress_user === "second") && entries.some((e) => e.actor.includes(`customer:${customer}`)), JSON.stringify(entries.slice(0, 3)));
  check("and holds no secret", activity.status === 200 && !secrets.some((s) => activity.text.includes(s)));
  await page.goto(`${origin}/activity`);
  await page.getByText("Opened WordPress admin, signed in").first().waitFor();
  await shoot("activity");
} catch (error) {
  check("the run finishes", false, error.stack);
  await page.screenshot({ path: join(outDir, "failed-run.png"), fullPage: true }).catch(() => {});
}
clearTimeout(watchdog);
check("no page errors", errors.length === 0, errors.join("; "));
try {
  console.log("## Both websites are deleted");
  page = await context.newPage(); // the run's own may be closed
  await page.goto(origin + "/");
  // A run that stopped while it viewed the panel as the customer may not
  // delete anything there. Answers the same when nobody is viewed.
  await call("POST", "/api/v1/session/view-as/end", {});
  for (const name of [domain, other]) {
    // A website still being made is let finish, for a while.
    await until(`${name}'s job to end`, 300, async () => !((await call("GET", "/api/v1/websites/jobs")).json?.jobs ?? []).some((j) => j.domain === name && j.state === "running"));
    let gone;
    await until(`${name} to be deleted`, 240, async () => {
      const there = (await call("GET", "/api/v1/websites/sites")).json?.sites?.find((s) => s.domain === name);
      if (!there) return true;
      gone = await call("POST", `/api/v1/websites/sites/${there.account_id}/delete`, { confirm_domain: name, expected_revision: there.revision });
      return gone.status !== 409; // busy
    });
    const still = (await call("GET", "/api/v1/websites/sites")).json?.sites?.some((s) => s.domain === name);
    check(`${name} is deleted`, still === false, gone ? `HTTP ${gone.status} ${gone.text.slice(0, 200)}` : "the list could not be read");
  }
} catch (error) {
  check("both websites are deleted", false, `${error.message}; the guest script tries again`);
} finally {
  await browser.close();
}
const failures = checks.filter((ok) => !ok).length;
console.log(`${checks.length - failures} passed, ${failures} failed`);
process.exit(failures ? 1 : 0);
