// Protected folders and blocked addresses, run by `proof.sh folder-guard`
// against a panel in the dev VM that runs as sifpanel with the real broker: a
// person protects a folder of a PHP website and blocks addresses on its
// Protection page, and two visitors with addresses of their own ask for it
// with curl, before and after, in every spelling of the path, over restarts.
// It prints no key, link, password or code.
//   node folder-guard.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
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
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${safe(String(detail))})` : ""}`); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const errors = [];
const secretWords = [];
const safe = (text) => secretWords.reduce((t, word) => t.replaceAll(word, "(secret)"), text);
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
async function open(name, viewport = { width: 1440, height: 900 }) {
  const context = await browser.newContext({ viewport, ignoreHTTPSErrors: Boolean(httpsOrigin) });
  const page = await context.newPage();
  page.setDefaultTimeout(180_000);
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503)\b/.test(m.text())) errors.push(`${name}: ${m.text()}`); });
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
  secretWords.push(secret);
  const login = { name, password: newPassword(), secret };
  await page.getByLabel("Password", { exact: true }).fill(login.password);
  await page.getByTestId("customer-setup-code").fill(await code(secret));
  await page.getByTestId("customer-setup-submit").click();
  await page.getByTestId("customer-setup-welcome").waitFor();
  return login;
}
// Waits for a part of a page. The emulated VM can take longer than a page waits
// for a busy server; the page then says so and offers "Try again", which this
// presses as a person would.
async function shows(page, ready) {
  const part = page.getByTestId(ready).first();
  const again = page.getByRole("button", { name: "Try again", exact: true }).first();
  for (let tries = 0; tries < 5; tries++) {
    await part.or(again).first().waitFor();
    if (await part.isVisible()) return;
    console.log(`  ${(await page.getByRole("alert").first().innerText()).split("\n")[0]} Pressing Try again.`);
    await again.click();
    // The page gives the server 10 seconds again. A second press before that
    // would drop the request and begin anew.
    await part.waitFor({ timeout: 12_000 }).catch(() => {});
  }
  await part.waitFor();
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

// ---- The visitors -----------------------------------------------------------------

const [near, far] = ["192.0.2.2", "192.0.2.3"];
// What a visitor gets: the page, and its status, place to go, page cache and
// question for a password on the last line. login: "user:password".
function ask(from, url, login = "", ...header) {
  const out = withInput(`${login}\n`, "ask", from, url, ...header).trimEnd();
  const line = out.slice(out.lastIndexOf("\n") + 1), [, status, to, cache, asks] = /^status (\d+) to=(\S*) cache=(\S*) asks=(.*)$/.exec(line) ?? [];
  return { status: Number(status), to, cache, asks, page: out.slice(0, out.lastIndexOf("\n")), out };
}
// Waits until the answer is the one expected: a worker of the web server
// finishes its requests before the new one takes over.
async function becomes(from, url, wanted, login = "") {
  const since = Date.now();
  let got = ask(from, url, login);
  while (!wanted(got) && Date.now() - since < 120_000) { await sleep(1000); got = ask(from, url, login); }
  return { ok: wanted(got), got, seconds: Math.round((Date.now() - since) / 1000) };
}
const is = (status) => (a) => a.status === status;
const word = `members-only-${randomBytes(6).toString("hex")}`;
const opens = (a) => a.status === 200 && a.page.includes(word);

// The same files written in other ways. The plain ones and the website's own
// rewrite rule open them before; of the rest it depends on how the web server
// reads such a path. None may open once the folder is protected.
const long = `/members/page.php/${"a/".repeat(1050)}`, twiceCoded = "/%256dembers/page.txt";
const plain = ["/members/", "/members/page.txt", "/members/page.txt?x=1", "/members/page.php", "/members/page.php?x=1", "/members/inner/deep.php", "/door"];
const spellings = [...plain, "/members/page.php/extra", "//members/page.txt", "/members//page.php", "/%6dembers/page.txt", twiceCoded, "/members/%70age.php", "/./members/page.txt", "/members/../members/page.php",
  "/members", "/members/inner/", "///members///page.txt", "/%6D%65mbers/page.php", "/members%2fpage.txt", "/x/../members/page.txt", "/%2e%2e/members/page.txt", "/members/%2e/page.txt", "/members%2F..%2Fmembers%2Fpage.txt",
  "/members/page.txt/", "/members/page.txt%00", "/members;x/page.txt", "/members%5cpage.txt", "/members/.%2fpage.php", "/MEMBERS/page.txt", "/Members/page.php", "/door-kept", long];
// Nobody is asked for the password on these two: they are closed, with it too.
const shut = [long, twiceCoded];
const told = (s) => `${s.status} ${s.shown ? "shown" : "-    "} ${s.path.length > 80 ? `${s.path.slice(0, 40)}... (${s.path.length} bytes)` : s.path}`;
const spell = (from, domain) => withInput(`${spellings.join("\n")}\n`, "paths", from, domain, word).trim().split("\n").map((line) => { const [, status, shown, path] = /^(\d+) (shown|-) (.*)$/.exec(line) ?? []; return { status: Number(status), shown: shown === "shown", path }; });

try {
  step("1. Two websites, two visitors");
  console.log(inGuest("start").trimEnd());
  const admin = new Client();
  check("the access key signs in on the server", (await admin.call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const root = { name: "admin", password: newPassword(), secret: (await admin.call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret };
  check("the admin is set up", (await admin.call("POST", "/api/v1/session/setup/admin", { username: "admin", password: root.password, totp_code: await code(root.secret) })).status < 300);
  const makeWebsite = async (domain) => {
    const started = await admin.call("POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" });
    let job = started.value.job;
    for (const since = Date.now(); job && !["succeeded", "failed"].includes(job.state) && Date.now() - since < 15 * 60_000;) { await sleep(3000); job = (await admin.call("GET", `/api/v1/websites/jobs/${job.id}`)).value.job; }
    check(`the website ${domain} is made`, job?.state === "succeeded", JSON.stringify(started.value).slice(0, 200));
    return (await admin.call("GET", "/api/v1/websites/sites")).value.sites.find((s) => s.domain === domain);
  };
  const domain = makeSite.replace(/^make:/, ""), neighbour = `other-${domain}`, www = `www.${domain}`;
  const site = await makeWebsite(domain), other = await makeWebsite(neighbour);
  const sitePath = `/api/v1/websites/sites/${site.account_id}`, protection = `${sitePath}/protection`;
  const made = await admin.call("POST", "/api/v1/session/customers", { username: customer, websites: [site.account_id] });
  check("the admin makes a login for a customer of the first one", made.status === 200 && /\/setup#/.test(made.value.setup_link), String(made.status));
  const folder = async (id, path) => (await admin.call("POST", `/api/v1/websites/sites/${id}/files/folder`, { path })).status < 300;
  const save = async (id, path, content) => {
    const files = `/api/v1/websites/sites/${id}/files`, now = await admin.call("GET", `${files}/content?path=${encodeURIComponent(path)}`);
    return (await admin.call("POST", `${files}/save`, { path, content, expected_version: now.status === 200 ? now.value.file.version : "" })).status === 200;
  };
  const php = (text, lines = "") => `<?php ${lines} echo ${JSON.stringify(text)};`;
  // A page that asks to be kept in the page cache, as LiteSpeed Cache does for WordPress.
  const keptPage = php(`${word} kept `, 'header("X-LiteSpeed-Cache-Control: public,max-age=3600");').replace(/;$/, ", microtime(true);");
  let written = true;
  for (const path of ["public_html/members", "public_html/members/inner", "public_html/closed", "public_html/names"]) written = await folder(site.account_id, path) && written;
  for (const [path, content] of [["index.php", php("the front page")], ["members/index.php", php(`${word} front`)], ["members/page.php", php(`${word} page`)], ["members/page.txt", `${word} text\n`], ["members/inner/deep.php", php(`${word} deep`)],
    ["members/kept.php", keptPage], ["closed/kept.php", keptPage], ["closed/page.txt", "closed page\n"], ["names/kept.php", keptPage], ["names/page.txt", `${word} text\n`],
    // The website's own rewrite rules lead into the folder from outside it.
    [".htaccess", "RewriteEngine On\nRewriteRule ^door$ members/page.php [L]\nRewriteRule ^door-kept$ members/kept.php [L]\n"]]) written = await save(site.account_id, `public_html/${path}`, content) && written;
  check("the website has a folder members, with pages, pictures of them and a page that is kept in the page cache", written && await save(other.account_id, "public_html/index.php", php("the neighbour's page")));
  const added = await admin.call("POST", `${sitePath}/domain-add`, { domain: www, expected_revision: (await admin.call("GET", sitePath)).value.revision });
  check("it has a second domain", added.status === 200, String(added.status));
  check("both visitors open the website", (await becomes(near, `http://${domain}/`, is(200))).ok && (await becomes(far, `http://${domain}/`, is(200))).ok && (await becomes(far, `http://${www}/`, is(200))).ok);

  step("2. Before: everybody opens the folder");
  check("the website's own rewrite rule leads into it", (await becomes(near, `http://${domain}/door`, opens)).ok);
  const before = spell(near, domain);
  for (const s of before) console.log(`  ${told(s)}`);
  const showed = before.filter((s) => s.shown).map((s) => s.path);
  check("a visitor sees the folder's files", plain.every((path) => showed.includes(path)), plain.filter((path) => !showed.includes(path)).join(", "));
  check("and by other spellings of the address too, so there is something to close", showed.length >= plain.length + 5, String(showed.length));
  check("with other capitals it is no folder here", before.filter((s) => /^\/M/.test(s.path)).every((s) => !s.shown));
  for (const path of ["/members/kept.php", "/door-kept", "/closed/kept.php", "/names/kept.php"]) { const kept = inGuest("kept", near, `http://${domain}${path}`); check(`${path} comes from the page cache`, kept.startsWith("cache=hit") && kept.includes(word), kept.slice(0, 200)); }
  check("the website gets .htaccess files that close a folder, and a file name in another one", await save(site.account_id, "public_html/closed/.htaccess", "Require all denied\n") && await save(site.account_id, "public_html/names/.htaccess", '<Files "kept.php">\nRequire all denied\n</Files>\n'));
  check("the website's own .htaccess closes a folder", (await becomes(near, `http://${domain}/closed/page.txt`, is(403))).ok);
  check("and the file name, while the other files there stay open", (await becomes(near, `http://${domain}/names/kept.php`, is(403))).ok && opens(ask(near, `http://${domain}/names/page.txt`)));
  for (const path of ["/closed/kept.php", "/names/kept.php"]) {
    const answers = [near, far].map((from) => ask(from, `http://${domain}${path}`));
    check(`${path}, kept in the page cache before, is closed too`, answers.every((a) => a.status === 403 && !a.page.includes(word)), answers.map((a) => `${a.status} ${a.cache}`).join(", "));
  }

  step("3. The Protection page: a folder asks for a password");
  inGuest("steady", "start", `http://${domain}/`, `http://${neighbour}/`);
  const a = await open("the admin's browser");
  check("the admin signs in", await signIn(a, root) === 200);
  const page = a.page, by = (id) => page.getByTestId(id), dialogGone = (id) => by(id).waitFor({ state: "detached" });
  const address = `${base}/websites/sites/${site.account_id}`;
  await page.goto(address);
  await page.getByRole("link", { name: "Protected folders", exact: true }).first().click();
  await shows(page, "folders-empty");
  check("the tool Protected folders on the website's first page leads to it", page.url().startsWith(`${address}/protection`));
  const closedRow = by("file-rule").filter({ hasText: "/closed/" });
  await closedRow.waitFor();
  check("the rule of the website's own .htaccess is listed there, to read only", /public_html\/closed\/\.htaccess/.test(await closedRow.innerText()) && await closedRow.getByRole("button").count() === 0, await closedRow.innerText());
  await shoot(page, "empty");
  await by("open-protect").click();
  const password = page.locator("#protect-password"), submit = (name) => page.getByRole("dialog").getByRole("button", { name, exact: true }).click();
  await submit("Protect folder");
  await by("protect-folder-error").waitFor();
  check("an empty form says what is missing, at each field", await by("protect-folder-error").isVisible() && await by("protect-user-error").isVisible() && await password.getAttribute("aria-invalid") === "true");
  const anna = { name: "anna", password: newPassword() }, bo = { name: "bo@example.com", password: newPassword() };
  await by("protect-user").fill(anna.name);
  await password.fill(anna.password);
  // Each is refused for what it is, and nothing typed is lost.
  for (const [folder, why] of [["../members", /without \. or \.\./], ["%6dembers", /without % codes/], ["members//inner", /one \//], ["Members", /no folder Members/], ["shop", /no folder shop/], ["/", /whole website/], [".well-known", /starts with a dot/]]) {
    await by("protect-folder").fill(folder);
    await submit("Protect folder");
    const said = by("protect-folder-error").filter({ hasText: why });
    await said.waitFor().catch(() => {});
    check(`the folder ${folder} is refused, and the page says why`, await said.count() === 1, await by("protect-dialog").innerText());
  }
  await shoot(page, "no-such-folder", { masks: [password] });
  check("the folder is open until then", opens(ask(near, `http://${domain}/members/page.txt`)));
  await by("protect-folder").fill("members");
  await submit("Protect folder");
  await dialogGone("protect-dialog");
  const row = page.locator('[data-testid="protected-folder"][data-path="/members/"]');
  check("the page lists the folder with its user", /anna/.test(await row.innerText()), await row.innerText());
  const login = (who) => `${who.name}:${who.password}`;
  const asked = await becomes(near, `http://${domain}/members/page.txt`, is(401));
  console.log(`  the folder asked ${asked.seconds} seconds after the page said so`);
  check("a visitor is asked for a user name and a password", asked.ok && /^Basic realm=/.test(asked.got.asks) && !asked.got.page.includes(word), asked.got.out.slice(-200));
  await shoot(page, "protected");

  step("4. As a visitor");
  for (const host of [domain, www]) for (const path of ["/members/page.txt", "/members/page.php", "/members/inner/deep.php"]) {
    const [without, wrong, right] = [ask(near, `http://${host}${path}`), ask(near, `http://${host}${path}`, `${anna.name}:not ${anna.password}`), ask(near, `http://${host}${path}`, login(anna))];
    check(`http://${host}${path}: 401 without the password and with a wrong one, 200 with it`, without.status === 401 && wrong.status === 401 && opens(right), `${without.status} ${wrong.status} ${right.status}`);
  }
  const guarded = (when) => {
    const now = spell(near, domain), open = now.filter((s) => s.shown || s.status === 200).map(told);
    for (const line of open) console.log(`  ${line}`);
    check(`${when}: written in none of ${spellings.length} ways does the address show anything of the folder`, now.length === spellings.length && open.length === 0, open.join(", ") || `${now.length} answers`);
    return now;
  };
  const after = guarded("without a password");
  console.log(`  ${Object.entries(Object.groupBy(after, (s) => s.status)).map(([status, all]) => `${status}: ${all.length}`).join(", ")}`);
  const asks = showed.filter((path) => !shut.includes(path)), unasked = after.filter((s) => asks.includes(s.path) && s.status !== 401);
  check(`${asks.length} of the ways that showed the files before are now asked for the password`, unasked.length === 0, unasked.map(told).join(", "));
  check("the address written in codes twice and the one of more than 2,000 bytes are closed", after.filter((s) => shut.includes(s.path) && s.status === 403).length === shut.length, after.filter((s) => shut.includes(s.path)).map(told).join(", "));
  check("with the password the rewrite rule still leads into it", opens(ask(near, `http://${domain}/door`, login(anna))));
  for (const path of ["/members/kept.php", "/door-kept"]) {
    const without = ask(far, `http://${domain}${path}`), right = ask(near, `http://${domain}${path}`, login(anna)), again = ask(far, `http://${domain}${path}`);
    check(`${path}, kept in the page cache before, is not shown without the password, nor after somebody signed in`, without.status === 401 && again.status === 401 && !`${without.page}${again.page}`.includes(word) && opens(right), `${without.status} ${right.status} ${again.status}`);
    if (path.startsWith("/members")) check("and with it the page is made anew, not taken from the cache", !/^hit/.test(right.cache) && !/^hit/.test(ask(near, `http://${domain}${path}`, login(anna)).cache), right.cache);
  }
  check("the rest of the website and the other website stay open", ask(near, `http://${domain}/`).status === 200 && ask(near, `http://${neighbour}/`).status === 200);
  check("the folder its .htaccess closes stays closed", ask(near, `http://${domain}/closed/page.txt`, login(anna)).status === 403);
  const challenge = `proof-${randomBytes(6).toString("hex")}`, challengeURL = (host) => `http://${host}/.well-known/acme-challenge/folder-guard-${challenge}`;
  console.log(`  ${inGuest("challenge", challenge, `answer ${challenge}`).trim()}`);
  check("Let's Encrypt reaches the file for a certificate on both domains", [domain, www].every((host) => ask(far, challengeURL(host)).page.includes(`answer ${challenge}`)));

  step("5. A second user, a new password, a user less");
  const member = (name) => row.locator(`[data-testid="folder-user"][data-user="${name}"]`);
  await row.getByTestId("folder-actions").click();
  await by("open-add-user").click();
  await by("protect-user").fill(anna.name);
  await password.fill(bo.password);
  await submit("Add user");
  await by("protect-user-error").waitFor();
  check("a name the folder has already is refused at the field", /anna/.test(await by("protect-user-error").innerText()), await by("protect-user-error").innerText());
  await by("protect-user").fill(bo.name);
  await page.getByRole("dialog").getByRole("button", { name: "Generate a password", exact: true }).click();
  bo.password = await password.inputValue();
  secretWords.push(bo.password);
  await shoot(page, "add-user", { masks: [password] });
  await submit("Add user");
  await dialogGone("add-user-dialog");
  const text = `http://${domain}/members/page.txt`;
  check("the second user opens the folder with a password the page made", bo.password.length >= 16 && (await becomes(near, text, opens, login(bo))).ok);
  check("and the first one still does", opens(ask(near, text, login(anna))));
  const old = { ...anna };
  anna.password = newPassword();
  await member(anna.name).getByTestId("user-actions").click();
  await by("open-password").click();
  await password.fill(anna.password);
  await submit("Set password");
  await dialogGone("folder-password-dialog");
  check("the new password opens the folder", (await becomes(near, text, opens, login(anna))).ok);
  check("the old one no longer does, and the second user's does", (await becomes(near, text, is(401), login(old))).ok && opens(ask(near, text, login(bo))));
  await member(bo.name).getByTestId("user-actions").click();
  await by("open-remove-user").click();
  await submit("Remove user");
  await dialogGone("remove-user-dialog");
  check("a removed user is asked again, and the one left opens the folder", (await becomes(near, text, is(401), login(bo))).ok && opens(ask(near, text, login(anna))));
  check("the last user has no Remove user", await member(anna.name).getByTestId("user-actions").click().then(async () => { await by("open-password").waitFor(); return await by("open-remove-user").count() === 0; }));
  await page.keyboard.press("Escape");

  step("6. Blocked addresses");
  const block = async (what, note = "") => { await by("open-block").click(); await by("block-address").fill(what); await by("block-note").fill(note); await submit("Block address"); };
  await by("open-block").click();
  for (const [what, why] of [["192.0.2.0/28", /192\.0\.2\.1, an address of this server/], ["0.0.0.0/0", /every address there is/], ["127.0.0.1", /server/], ["2001:db8::1", /IPv6/], ["192.0.2.3/28", /not the start of a network/], ["192.0.2", /Write one address/]]) {
    await by("block-address").fill(what);
    await submit("Block address");
    const said = by("block-address-error").filter({ hasText: why });
    await said.waitFor().catch(() => {});
    check(`${what} is refused, and the page says why`, await said.count() === 1, await by("block-dialog").innerText());
  }
  await shoot(page, "not-blocked");
  await page.keyboard.press("Escape");
  await dialogGone("block-dialog");
  await block(far, "Tried passwords");
  await dialogGone("block-dialog");
  const blocked = page.locator(`[data-testid="blocked-address"][data-address="${far}"]`);
  check("the page lists the address with its note", /Tried passwords/.test(await blocked.innerText()), await blocked.innerText());
  const refused = await becomes(far, `http://${domain}/`, is(403));
  console.log(`  the visitor was refused ${refused.seconds} seconds after the page said so`);
  check("the visitor from there gets 403 on the front page", refused.ok, refused.got.out.slice(-200));
  check("on every other page, on both domains, and in the folder with the right password", ["/members/", "/door", "/no-such-page", "//", "/%69ndex.php", "/members/kept.php"].every((path) => ask(far, `http://${domain}${path}`, login(anna)).status === 403) && ask(far, `http://${www}/index.php`).status === 403);
  check("the other visitor, this server and the other website go on", ask(near, `http://${domain}/`).status === 200 && ask("server", `http://${domain}/`).status === 200 && ask(far, `http://${neighbour}/`).status === 200);
  check("naming another address in X-Forwarded-For or CF-Connecting-IP opens nothing, and blocks nobody", ["X-Forwarded-For", "CF-Connecting-IP"].every((header) => ask(far, `http://${domain}/`, "", `${header}: ${near}`).status === 403 && ask(near, `http://${domain}/`, "", `${header}: ${far}`).status === 200));
  check("a certificate can still be had from there", ask(far, challengeURL(domain)).page.includes(`answer ${challenge}`));
  await shoot(page, "blocked");
  await blocked.getByTestId("unblock").click();
  await by("blocked-empty").waitFor();
  check("unblocked: the visitor is back", (await becomes(far, `http://${domain}/`, is(200))).ok);
  await block("192.0.2.2/31");
  await dialogGone("block-dialog");
  check("a network of two addresses blocks both visitors, and not this server", (await becomes(far, `http://${domain}/`, is(403))).ok && (await becomes(near, `http://${domain}/`, is(403))).ok && ask("server", `http://${domain}/`).status === 200);
  await block("192.0.2.2");
  await by("block-address-error").waitFor();
  check("an address in it is blocked already, and the page says by what", /192\.0\.2\.2\/31/.test(await by("block-address-error").innerText()), await by("block-address-error").innerText());
  await page.keyboard.press("Escape");
  await dialogGone("block-dialog");
  await by("unblock").click();
  await by("blocked-empty").waitFor();
  check("unblocked: both are back", (await becomes(far, `http://${domain}/`, is(200))).ok && (await becomes(near, `http://${domain}/`, is(200))).ok);
  const steady = inGuest("steady", "stop").trim();
  console.log(`  ${steady}`);
  check("through all these changes a visitor of both websites always got the page, at the second request where a connection was cut", /^answers [1-9]\d+, not 200: 0 /.test(steady), steady);

  step("7. Restarts, and a suspended website");
  await block(far);
  await dialogGone("block-dialog");
  const holds = async (when) => {
    const [front, closedTo] = [await becomes(near, `http://${domain}/`, is(200)), await becomes(far, `http://${domain}/`, is(403))];
    check(`${when}: the address is refused and the other one is not`, front.ok && closedTo.ok, `${front.got.status} ${closedTo.got.status}`);
    guarded(when);
    check(`${when}: the password opens the folder`, opens(ask(near, text, login(anna))) && opens(ask(near, `http://${domain}/members/page.php`, login(anna))));
  };
  const web = inGuest("restart-web").trim();
  check("the web server is stopped and started", web === "the web server runs: active, another process: yes", web);
  await holds("after a restart of the web server");
  // The panel is stopped on purpose here: the admin's page leaves it first, as
  // a person would, so its reads do not count as the page's own errors.
  await page.goto("about:blank");
  const stopped = inGuest("stop-panel").trim();
  check("the panel and its helper are stopped", stopped === "panel 0, helper 0", stopped);
  await holds("without the panel and its helper");
  console.log(inGuest("panel").trimEnd().replace(/^/gm, "  "));
  // The helper renders every website again a little after its start.
  await sleep(60_000);
  await holds("after they are started again");
  await page.goto(`${address}/protection`);
  await shows(page, "blocked-addresses");
  check("and the page shows the folder, its user and the address", /anna/.test(await row.innerText()) && await blocked.count() === 1);
  const state = async (to) => admin.call("POST", `${sitePath}/state`, { state: to, expected_revision: (await admin.call("GET", sitePath)).value.revision });
  check("the admin suspends the website", (await state("suspended")).status === 200 && (await becomes(near, `http://${domain}/`, is(403))).ok && !opens(ask(near, text, login(anna))));
  check("suspended: its protection cannot be changed", (await admin.call("POST", protection, { change: "unprotect_folder", folder: "/members/", expected_revision: (await admin.call("GET", protection)).value.revision })).status === 409);
  check("the admin resumes it", (await state("active")).status === 200 && (await becomes(near, `http://${domain}/`, is(200))).ok);
  await holds("after the website was suspended and resumed");

  step("8. The customer, and a plan without it");
  const c = await open("the customer's browser");
  await setUp(c, made.value.setup_link, customer);
  await c.page.goto(`${address}/protection`);
  await shows(c.page, "protected-folders");
  check("the customer sees the folder and the address", /\/members\//.test(await c.page.getByTestId("protected-folder").innerText()) && await c.page.getByTestId("blocked-address").count() === 1);
  await shoot(c.page, "customer");
  await c.page.getByTestId("unblock").click();
  await c.page.getByTestId("blocked-empty").waitFor();
  check("and unblocks the address", (await becomes(far, `http://${domain}/`, is(200))).ok);
  const theirs = (path, body) => c.page.evaluate(async ([path, body]) => { const s = await (await fetch("/api/v1/session")).json(); const r = await fetch(path, body ? { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": s.csrf_token }, body: JSON.stringify(body) } : {}); return r.status; }, [path, body]);
  const elsewhere = `/api/v1/websites/sites/${other.account_id}/protection`;
  check("the other website's protection is not found for this customer, to read or to change", await theirs(elsewhere) === 404 && await theirs(elsewhere, { change: "block_address", address: near, expected_revision: 1 }) === 404);
  const stale = await theirs(protection, { change: "block_address", address: far, expected_revision: 1 });
  check("a change to an older state of the website is refused", stale === 409, String(stale));
  const plans = await admin.call("POST", "/api/v1/websites/plans", { name: `Small ${customer}`, disk_mib: (await admin.call("GET", sitePath)).value.quota_mib, processes: 200, memory_mib: 1024, cpu_percent: 100, io_mib_per_second: 50, iops: 2000, tools_off: ["domains"], expected_revision: (await admin.call("GET", "/api/v1/websites/plans")).value.revision });
  const plan = plans.value.plans?.find((entry) => entry.name === `Small ${customer}`);
  const put = await admin.call("POST", `${sitePath}/plan`, { plan: plan?.id ?? "", expected_revision: (await admin.call("GET", sitePath)).value.revision });
  check("the website goes on a plan without more domains, redirects and protection", Boolean(plan) && put.status === 200, `${plans.status} ${put.status}`);
  await c.page.goto(address);
  await c.page.getByRole("link", { name: "File manager", exact: true }).first().waitFor();
  check("its customer finds neither the page nor the tools", await c.page.getByRole("link", { name: /^(Protection|Protected folders|Blocked addresses)$/ }).count() === 0);
  check("and the server refuses both requests", await theirs(protection) === 403 && await theirs(protection, { change: "block_address", address: far, expected_revision: 1 }) === 403);
  check("the folder still asks", ask(near, text).status === 401 && opens(ask(near, text, login(anna))));
  await c.context.close();

  step("9. What the server keeps");
  const kept = inGuest("realms", site.account_id, site.username);
  console.log(kept.trimEnd().replace(/^/gm, "  "));
  check("one password file, root's, that the website's own user cannot read", /^files 1, folder root 750, files root 640$/m.test(kept) && /^the website's user reads them: no$/m.test(kept));
  check("with a bcrypt hash", /^hashes\s+1 \$2[aby]\$\d\d\$$/m.test(kept), kept);
  const found = withInput(`${[anna.password, old.password, bo.password].join("\n")}\n`, "passwords");
  console.log(found.trimEnd().replace(/^/gm, "  "));
  check("no password is in the helper's or the panel's state, the web server's files, the journal or a program's arguments", (found.match(/: no, in [1-9]\d* files$/gm) ?? []).length === 6 && !/FOUND/.test(found));
  const activity = (await admin.call("GET", "/api/v1/activity")).value.items ?? [];
  const entries = activity.filter((e) => e.route?.endsWith("/protection"));
  check("Activity has the changes and the refused ones, with no password in it", entries.some((e) => e.status === 200) && entries.some((e) => e.status === 409) && ![anna, old, bo].some((who) => JSON.stringify(activity).includes(who.password)), JSON.stringify(entries).slice(0, 300));
  await page.goto(`${base}/activity`);
  await page.getByText("Unblocked an address on a website", { exact: true }).first().waitFor();
  check("and says in words what was done", await page.getByText("Blocked an address on a website", { exact: true }).count() > 0);

  step("10. The protection is taken off");
  await page.goto(`${address}/protection`);
  await shows(page, "protected-folders");
  await row.getByTestId("folder-actions").click();
  await by("open-unprotect").click();
  await shoot(page, "unprotect");
  await submit("Remove protection");
  await by("folders-empty").waitFor();
  check("the folder opens without a password again", (await becomes(near, text, opens)).ok && opens(ask(far, `http://${domain}/members/page.php`)));
  check("and its password file is gone", /^files 0/.test(inGuest("realms", site.account_id, site.username)));
  check("the rule of the website's own .htaccess stays", ask(near, `http://${domain}/closed/page.txt`).status === 403 && await closedRow.count() === 1);
  check("no page reports a script error", errors.length === 0, errors.join(" | "));
} catch (error) {
  check("the run finished", false, String(error?.stack ?? error).slice(0, 900));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`), mask: [page.getByTestId("customer-setup-secret"), page.locator("#protect-password")] }).catch(() => {});
} finally {
  try { inGuest("finish"); } catch { console.log("  the visitors' network may still be there"); }
  await browser.close();
}
console.log(failed ? `\n${failed} check(s) FAILED` : "\nall checks passed");
process.exit(failed ? 1 : 0);
