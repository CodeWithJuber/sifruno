// A customer that has customers of its own (a reseller), run by
// `proof.sh customer-resellers` against a panel in the dev VM that runs as
// sifpanel with the real broker. An admin lets a customer with two websites
// be a reseller; the reseller adds a customer and gives it one of them; that
// customer signs in and reaches that website only. What a reseller may not do
// is tried against the server, not only looked for on the page. The reseller is
// a billing system's client: an API token makes its login and its sign-in links.
// It prints no key, link, password, code or token; pictures cover the setup
// link.
//   node customer-resellers.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin]
// It makes the reseller's two websites, and one for another customer, whose
// login is left on the server when it ends.
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const base = httpsOrigin || origin;
const stamp = Date.now().toString(36).slice(-4);
const [agency, bakery, cafe] = [`agency${stamp}`, `bakery${stamp}`, `cafe${stamp}`];
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const errors = [];
const secretWords = [];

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
const newPassword = () => { const p = `proof ${randomBytes(12).toString("hex")}`; secretWords.push(p); return p; };

// ---- The panel without a browser ---------------------------------------------

// With an API token it is a billing system, which has no session and no Origin.
class Client {
  constructor(token = "") { this.token = token; this.cookie = ""; this.csrf = ""; }
  async call(method, path, body) {
    const own = this.token ? { Authorization: `Bearer ${this.token}` } : { Origin: origin, ...(this.cookie ? { Cookie: this.cookie, "X-CSRF-Token": this.csrf } : {}) };
    const response = await fetch(origin + path, { method, headers: { "Content-Type": "application/json", ...own },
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
  page.setDefaultTimeout(180_000);
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503)\b/.test(m.text())) errors.push(`${name}: ${m.text()} ${whereFrom(m)} at ${new Date().toISOString().slice(11, 19)}`); });
  return { name, context, page };
}
async function signIn({ page }, login, path = "/account") {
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
const session = (page) => page.evaluate(async () => (await fetch("/api/v1/session")).json());
const alive = async (page) => (await session(page)).authenticated;
// A request as the signed-in browser makes it, with its cookie and token.
const send = (page, method, path, body) => page.evaluate(async ([method, path, body]) => {
  const token = method === "GET" ? {} : { "Content-Type": "application/json", "X-CSRF-Token": (await (await fetch("/api/v1/session")).json()).csrf_token };
  const r = await fetch(path, { method, headers: token, body: method === "GET" ? undefined : JSON.stringify(body ?? {}) });
  return { status: r.status, value: await r.json().catch(() => ({})) };
}, [method, path, body]);
const said = (answer) => `${answer.status} ${answer.value.error ?? ""}`.trim();
const row = (page, name) => page.locator(`[data-testid="login-row"][data-username="${name}"]`);
// The menu is there: the list-level one, or for a customer with one website
// that website's own.
const menuReady = (page) => page.getByTestId("nav-websites").or(page.getByTestId("menu-panel")).first().waitFor();
// Whether the menu has Customers, asked once the menu is there.
async function menuHasCustomers(page) {
  await menuReady(page);
  return await page.getByTestId("nav-customers").count() > 0;
}
async function choose(page, name, item) {
  await row(page, name).getByTestId("login-actions").click();
  await page.getByTestId(item).click();
}
// Opens the new login's form and waits for the websites to choose from. When
// the slow VM did not answer in time the page behind says so: this closes the
// form and presses "Try again", as a person would.
async function newLogin(page) {
  const pick = page.getByTestId("pick-website"), problem = page.getByTestId("customer-sites-problem");
  for (let tries = 0; ; tries++) {
    await page.getByTestId("new-login").click();
    await page.getByTestId("create-login").waitFor();
    await pick.or(problem).first().waitFor({ timeout: 60_000 }).catch(() => {});
    if (await pick.count() || !await problem.count() || tries === 5) return;
    console.log(`  ${(await problem.innerText()).split("\n")[0]} Pressing Try again.`);
    await page.getByTestId("create-login").getByRole("button", { name: "Cancel", exact: true }).click();
    await problem.getByRole("button", { name: "Try again", exact: true }).click();
    await page.waitForTimeout(12_000);
  }
}
// Presses a dialog's button and answers what the server said.
async function press(page, button) {
  const answer = page.waitForResponse((r) => r.request().method() === "POST" && /\/api\/v1\/session\/(my-)?customers/.test(r.url()));
  await page.getByTestId(button).click();
  return (await answer).status();
}
// The setup link on screen, read, then its view closed.
async function takeLink(page) {
  const field = page.getByTestId("customer-link-value");
  await field.waitFor();
  const link = await field.inputValue();
  secretWords.push(link.split("#")[1]);
  await page.getByTestId("customer-link-done").click();
  await field.waitFor({ state: "detached" });
  return link;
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

try {
  step("1. Two customers with websites; one becomes a reseller");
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
  const domain = makeSite.replace(/^make:/, "");
  const [given, kept, other] = [await makeWebsite(domain), await makeWebsite(`kept-${domain}`), await makeWebsite(`other-${domain}`)];
  const sitePath = (site) => `/api/v1/websites/sites/${site.account_id}`;
  const login = async (username) => (await admin.call("GET", "/api/v1/session/customers")).value.items.find((item) => item.username === username);
  const madeCafe = await admin.call("POST", "/api/v1/session/customers", { username: cafe, websites: [other.account_id] });
  check("the admin makes one login", madeCafe.status === 200, said(madeCafe));
  const madeToken = await admin.call("POST", "/api/v1/session/tokens", { name: `Billing ${stamp}`, expires_in_days: 1, scope: "websites_sign_in" });
  check("the admin makes a billing system's token", madeToken.status === 200 && Boolean(madeToken.value.token), said(madeToken));
  secretWords.push(madeToken.value.token);
  const billing = new Client(madeToken.value.token);
  // A website's sign-in link, and who it signs in when it is opened.
  const signInLink = async (client, site) => { const made = await client.call("POST", `${sitePath(site)}/sign-in-link`); secretWords.push(made.value.url?.split("#")[1]); return made; };
  const opens = async (made) => (await new Client().call("POST", "/api/v1/session/sign-in-link/finish", { token: made.value.url.split("#")[1] })).value.username;
  const billed = [];
  for (const site of [given, kept]) billed.push((await billing.call("POST", `${sitePath(site)}/customer-login`, { username: agency })).status);
  const madeAgency = await signInLink(billing, given);
  check("the billing system makes the other, for two websites, with its setup link", billed.join() === "200,200" && madeAgency.status === 201 && madeAgency.value.setup === true, `${billed.join()}, ${said(madeAgency)}`);
  const c = await open("the other customer's browser");
  await setUp(c, madeCafe.value.setup_link, cafe);
  const r = await open("the reseller's browser");
  const reseller = await setUp(r, madeAgency.value.url, agency);
  await r.page.goto(base + "/");
  check("before, its menu has no Customers, and the server refuses it that list", !(await menuHasCustomers(r.page)) && said(await send(r.page, "GET", "/api/v1/session/my-customers")) === "403 reseller_only");
  const a = await open("the admin's browser");
  check("the admin signs in", await signIn(a, root, "/customers") === 200);
  await choose(a.page, agency, "open-reseller");
  await a.page.getByTestId("reseller-form").waitFor();
  await a.page.getByTestId("reseller-customers").fill("0");
  await a.page.getByTestId("confirm-reseller").click();
  check("a number that cannot be is said at its field", /from 1 to 100/.test(await a.page.getByTestId("reseller-customers-error").innerText()));
  await a.page.getByTestId("reseller-customers").fill("1");
  await shoot(a.page, "make-reseller");
  check("the admin makes it a reseller with room for one customer", await press(a.page, "confirm-reseller") === 200);
  await a.page.getByTestId("customers-notice").waitFor();
  check("its row says so", (await row(a.page, agency).getByTestId("login-reseller").innerText()) === "Reseller, 0 of 1 customer");

  step("2. The reseller adds a customer and gives it one website");
  await r.page.reload();
  await r.page.getByTestId("nav-customers").click();
  await r.page.getByTestId("customers-empty").waitFor();
  check("without signing in again it has a Customers page, empty, with its number", (await r.page.getByTestId("logins-count").innerText()) === "0 of at most 1");
  await shoot(r.page, "reseller-empty");
  await newLogin(r.page);
  await r.page.getByTestId("login-username").fill(bakery);
  const choices = r.page.getByTestId("create-login").locator("label").filter({ has: r.page.getByTestId("pick-website") });
  const offered = await choices.allInnerTexts();
  check("it chooses among its own two websites, and no other", offered.length === 2 && offered.some((t) => t.includes(kept.domain)) && !offered.some((t) => t.includes(other.domain)), offered.join(" / "));
  await choices.filter({ hasNotText: kept.domain }).click();
  await shoot(r.page, "reseller-new-customer");
  // Escape while the answer is on its way: the link is in that answer only.
  await r.page.route("**/api/v1/session/my-customers", async (route) => { if (route.request().method() === "POST") await sleep(1500); await route.continue(); });
  const adding = press(r.page, "create-login-submit");
  await sleep(700);
  await r.page.keyboard.press("Escape");
  check("the login is made", await adding === 200);
  check("Escape meanwhile does not lose the setup link", await r.page.getByTestId("customer-link-value").waitFor({ timeout: 20_000 }).then(() => true, () => false));
  await r.page.unroute("**/api/v1/session/my-customers");
  await r.page.keyboard.press("Escape");
  await sleep(400);
  check("nor does Escape close it", await r.page.getByTestId("customer-link-value").isVisible());
  await shoot(r.page, "reseller-setup-link", { masks: [r.page.getByTestId("customer-link-value")] });
  const link = await takeLink(r.page);
  await row(r.page, bakery).waitFor();
  check("the login has that website and is under the reseller", await (async () => { const made = await login(bakery); return made?.under === agency && made.websites.join() === given.account_id; })());
  check("it is full now: the page says to ask the host, and offers no other", /Ask your host/.test(await r.page.getByTestId("customers-full").innerText()) && await r.page.getByTestId("new-login").isDisabled());
  check("and the server refuses one more", said(await send(r.page, "POST", "/api/v1/session/my-customers", { username: `more${stamp}`, websites: [kept.account_id] })) === "409 reseller_limit");
  await shoot(r.page, "reseller-customers");

  step("3. Its customer signs in, and is a customer like any other");
  const b = await open("the reseller's customer's browser");
  let customer = await setUp(b, link, bakery);
  await b.page.goto(base + "/");
  await menuReady(b.page);
  {
    const sites = (await send(b.page, "GET", "/api/v1/websites/sites")).value.sites ?? [];
    check("it sees its website and no other", sites.map((s) => s.account_id).join() === given.account_id, sites.map((s) => s.domain).join());
    const reached = await send(b.page, "GET", `${sitePath(given)}/files?path=public_html`);
    check("it reaches that website", reached.status === 200, said(reached));
    const wrote = await send(b.page, "POST", `${sitePath(given)}/files/save`, { path: "public_html/by-bakery.txt", content: "Made by a reseller's customer.", expected_version: "" });
    check("it makes a file on it", wrote.status < 300, said(wrote));
    const refused = [];
    for (const site of [kept, other]) refused.push((await send(b.page, "GET", sitePath(site))).status, (await send(b.page, "GET", `${sitePath(site)}/files?path=public_html`)).status);
    check("the reseller's other website, and another customer's, answer it 404", refused.length === 4 && refused.every((status) => status === 404), refused.join());
  }
  check("its menu has no Customers, and the server refuses it that list", !(await menuHasCustomers(b.page)) && said(await send(b.page, "GET", "/api/v1/session/my-customers")) === "403 reseller_only");
  await shoot(b.page, "resellers-customer-home");

  step("The customer asks its host in the panel, and that is the reseller");
  {
    const ours = "/api/v1/my-customer-requests", all = "/api/v1/customer-requests", words = `About 5 GB more, for photos ${stamp}.`;
    const read = async (page, path) => (await send(page, "GET", path)).value;
    const theirs = (list) => (list.items ?? []).filter((r) => r.customer === bakery);
    await b.page.goto(`${base}/websites/sites/${given.account_id}`);
    await b.page.getByTestId("ask-host-open").click();
    await b.page.getByTestId("ask-host-field").fill(words);
    await b.page.getByTestId("ask-host-send").click();
    await b.page.getByTestId("ask-host-request").waitFor();
    check("the customer is told nothing of a reseller", !/reseller/i.test(await b.page.getByTestId("ask-host").innerText()) && !(await b.page.getByTestId("ask-host").innerText()).includes(agency));
    check("its reseller has no brand, so the page says Your host and not the server's own name", /\. Your host reads it and answers here\./.test(await b.page.getByTestId("ask-host").innerText()) && (await read(b.page, `${sitePath(given)}/requests`)).host === "");
    await shoot(b.page, "resellers-customer-asks", { part: b.page.getByTestId("ask-host") });
    const sent = theirs(await read(r.page, ours))[0];
    check("the reseller has the request", sent?.text === words && sent.kind === "disk" && sent.state === "open" && sent.domain === given.domain, JSON.stringify(sent));
    check("the admin's page has none of it", theirs(await read(a.page, all)).length === 0);
    const refused = [await send(b.page, "GET", ours), await send(c.page, "GET", ours), await send(a.page, "GET", ours), await send(r.page, "GET", all),
      await send(b.page, "POST", `${ours}/${sent?.id}/answer`, { state: "done", note: "", expected_revision: 1 }), await send(a.page, "POST", `${ours}/${sent?.id}/answer`, { state: "done", note: "", expected_revision: 1 })].map((answer) => answer.status);
    check("its customer, another customer and the admin do not read or answer there, nor the reseller the admin's", refused.join() === "403,403,403,403,403,403", refused.join());
    check("nor does a billing system's token", (await billing.call("GET", ours)).status === 403);
    await r.page.goto(base + "/requests");
    await r.page.getByTestId("requests-open-list").waitFor();
    check("the reseller's menu counts it", (await r.page.getByTestId("nav-requests-open").innerText()).startsWith("1"));
    check("more disk space is its host's to give, and the page leads there", /#ask-host$/.test(await r.page.getByTestId("requests-change").first().getAttribute("href")));
    await shoot(r.page, "reseller-requests");
    await r.page.getByTestId("requests-answer").first().click();
    await r.page.getByTestId("requests-note-field").fill("You have 5 GB more now.");
    await shoot(r.page, "reseller-answers");
    await r.page.getByTestId("requests-done").click();
    await r.page.getByTestId("requests-notice").waitFor();
    await b.page.reload();
    await b.page.getByTestId("ask-host-note").waitFor();
    check("the customer reads the answer where it asked", (await b.page.getByTestId("ask-host-note").innerText()) === "You have 5 GB more now.");
    await shoot(b.page, "resellers-customer-answered", { part: b.page.getByTestId("ask-host") });
    const kept = JSON.stringify(await read(a.page, "/api/v1/activity?limit=50"));
    check("Activity has both, without the words", kept.includes("send-website-request") && kept.includes("answer-my-customer-request") && !kept.includes("for photos") && !kept.includes("5 GB more"));
    await r.page.goto(base + "/customers");
  }

  step("4. What the reseller may not do");
  {
    const mine = "/api/v1/session/my-customers";
    const tries = [["state", { disabled: true }], ["websites", { websites: [given.account_id] }], ["profile", { name: "x", email: "" }], ["setup-link", {}], ["delete", {}]];
    for (const [who, name] of [["a customer that is not its own", cafe], ["itself", agency]]) {
      const answers = [];
      for (const [action, body] of tries) answers.push(said(await send(r.page, "POST", `${mine}/${name}/${action}`, body)));
      check(`it cannot change ${who}: turn off, websites, name, link or remove`, answers.length === 5 && answers.every((answer) => answer === "404 customer_not_found"), answers.join(", "));
    }
    check("that customer is still signed in, with its website", await alive(c.page) && (await login(cafe)).websites.join() === other.account_id && !(await login(cafe)).disabled);
    const taken = await send(r.page, "POST", `${mine}/${bakery}/websites`, { websites: [given.account_id, other.account_id] });
    check("it cannot give a website that is not its own", taken.status === 422 && (await login(bakery)).websites.join() === given.account_id, said(taken));
    const admins = [["GET", "/api/v1/session/customers"], ["POST", "/api/v1/session/customers", { username: `more${stamp}`, websites: [given.account_id] }], ["POST", `/api/v1/session/customers/${agency}/reseller`, { customers: 100 }], ["POST", `/api/v1/session/customers/${cafe}/delete`, {}]];
    const answers = [];
    for (const [method, path, body] of admins) answers.push((await send(r.page, method, path, body)).status);
    check("the admin's customer routes refuse it, also to raise its own limit", answers.length === 4 && answers.every((status) => status === 403) && (await login(agency)).reseller.customers === 1, answers.join());
    const off = await send(r.page, "POST", `${sitePath(given)}/state`, { state: "suspended", expected_revision: given.revision });
    check("it cannot suspend a website, its own included", off.status === 403, said(off));
  }

  step("5. The admin sees who belongs to whom, and is told why a website stays");
  await a.page.reload();
  await row(a.page, bakery).waitFor();
  check("the rows say it", (await row(a.page, agency).getByTestId("login-reseller").innerText()) === "Reseller, 1 of 1 customer" && (await row(a.page, bakery).getByTestId("login-reseller").innerText()) === `Under ${agency}`);
  check("the other customer's row says neither", await row(a.page, cafe).isVisible() && await row(a.page, cafe).getByTestId("login-reseller").count() === 0);
  await shoot(a.page, "admin-customers", { part: row(a.page, bakery) });
  await a.page.goto(`${base}/customers?q=${agency}`);
  await row(a.page, agency).waitFor();
  check("searching for the reseller finds it and its customer, not the other", await row(a.page, bakery).count() === 1 && await row(a.page, cafe).count() === 0);
  await choose(a.page, agency, "change-websites");
  const websites = a.page.getByTestId("websites-form");
  // The dialog opens before the server has answered which websites there are.
  const held = websites.locator("label").filter({ hasText: domain }).filter({ hasNotText: `-${domain}` });
  await held.waitFor();
  check("beside the website its customer has, the dialog says so", (await websites.innerText()).includes(`With its customer ${bakery}`));
  await held.click();
  check("the server refuses to take that website away", await press(a.page, "confirm-websites") === 409);
  await a.page.getByTestId("websites-problem").waitFor();
  check("and the dialog says who has it", (await a.page.getByTestId("websites-problem").innerText()).includes(bakery));
  await shoot(a.page, "website-with-customer", { part: a.page.getByTestId("websites-problem") });
  check("nothing changed", (await login(agency)).websites.length === 2 && (await login(bakery)).websites.join() === given.account_id && await alive(b.page));
  await a.page.keyboard.press("Escape");
  await websites.waitFor({ state: "detached" });
  await choose(a.page, agency, "remove-login");
  await a.page.getByTestId("reseller-stays").waitFor();
  check("Remove says its customer goes first, and offers nothing to press that removes it", (await a.page.getByTestId("reseller-stays").innerText()).includes(bakery) && await a.page.getByTestId("confirm-remove").count() === 0);
  await shoot(a.page, "remove-reseller");
  check("the server refuses it too", said(await admin.call("POST", `/api/v1/session/customers/${agency}/delete`)) === "409 reseller_has_customers" && Boolean(await login(agency)));
  await a.page.getByTestId("show-resellers-customers").click();
  await row(a.page, bakery).waitFor();
  check("its button shows that customer", await row(a.page, agency).count() === 0);
  await a.page.getByTestId("logins-clear").click();

  step("6. The reseller looks after its customer");
  await choose(r.page, bakery, "edit-profile");
  await r.page.locator("#edit-customer-name").fill("The Bakery");
  await r.page.locator("#edit-customer-email").fill("owner@bakery.example");
  check("it writes down a name and an email", await press(r.page, "confirm-profile") === 200 && (await login(bakery)).name === "The Bakery");
  await r.page.getByTestId("profile-form").waitFor({ state: "detached" });
  await choose(r.page, bakery, "change-websites");
  await r.page.getByTestId("websites-form").locator("label").filter({ hasText: kept.domain }).click();
  check("it gives its other website as well", await press(r.page, "confirm-websites") === 200);
  await r.page.getByTestId("websites-form").waitFor({ state: "detached" });
  check("the customer reaches that one at once", (await send(b.page, "GET", `${sitePath(kept)}/files?path=public_html`)).status === 200);
  await choose(r.page, bakery, "new-link");
  check("it resets the customer's sign-in", await press(r.page, "confirm-link") === 200);
  const again = await takeLink(r.page);
  check("the customer is signed out at once", await alive(b.page) === false);
  check("its old password and code do not sign in", await signIn(b, customer) === 401);
  customer = await setUp(b, again, bakery);
  check("the new link lets it in again", await alive(b.page));
  await r.page.reload();
  await choose(r.page, bakery, "turn-off");
  await r.page.getByTestId("off-websites").waitFor();
  check("turning a sign-in off sends it to its host for the website itself", /ask your host/.test(await r.page.getByTestId("off-websites").innerText()));
  await shoot(r.page, "reseller-turn-off");
  check("it turns the customer's sign-in off", await press(r.page, "confirm-off") === 200);
  check("the customer is signed out, and cannot sign in", await alive(b.page) === false && await signIn(b, customer) === 401);
  await r.page.getByTestId("off-form").waitFor({ state: "detached" });
  await choose(r.page, bakery, "turn-on");
  await r.page.getByTestId("customers-notice").waitFor();
  check("and turns it on again", !(await login(bakery)).disabled && await signIn(b, customer) === 200 && await alive(b.page));

  step("7. The admin turns the reseller off: its customer carries on");
  await a.page.reload();
  await choose(a.page, agency, "turn-off");
  await a.page.getByTestId("customers-stay").waitFor();
  check("the dialog says its customer is not changed", (await a.page.getByTestId("customers-stay").innerText()).includes(`${bakery}, its customer, is not changed`));
  await shoot(a.page, "turn-reseller-off");
  check("the admin turns it off", await press(a.page, "confirm-off") === 200);
  check("the reseller is signed out, and cannot sign in", await alive(r.page) === false && await signIn(r, reseller) === 401);
  check("its customer stays signed in, on its website", await alive(b.page) && (await send(b.page, "GET", `${sitePath(given)}/files?path=public_html`)).status === 200);
  await b.page.goto(`${base}/websites/sites/${given.account_id}`);
  await b.page.getByTestId("ask-host-closed").waitFor();
  check("its customer can ask nothing meanwhile, and still reads the answer it has", await b.page.getByTestId("ask-host-open").count() === 0 && await b.page.getByTestId("ask-host-note").count() === 1
    && (await send(b.page, "POST", `${sitePath(given)}/request-send`, { kind: "php", text: "" })).status === 403);
  await shoot(b.page, "resellers-customer-host-off", { part: b.page.getByTestId("ask-host") });
  check("the admin turns it on again", (await admin.call("POST", `/api/v1/session/customers/${agency}/state`, { disabled: false })).status === 200);
  check("and it signs in again", await signIn(r, reseller, "/customers") === 200);
  // The reset makes its login forget which token made it.
  const reset = await admin.call("POST", `/api/v1/session/customers/${agency}/setup-link`);
  check("the admin resets the reseller's sign-in", reset.status === 200 && await alive(r.page) === false && await alive(b.page), said(reset));
  const early = await signInLink(billing, given);
  check("until it is set up, the billing system gets no link for its customer's website", early.status === 409 && !early.value.url, said(early));
  await setUp(r, reset.value.setup_link, agency);
  const client = await signInLink(billing, given);
  check("then that link opens the reseller, the billing system's client", client.status === 201 && client.value.setup === false && await opens(client) === agency, said(client));
  const theirs = await signInLink(admin, given);
  check("and an admin's link opens its customer", theirs.status === 201 && await opens(theirs) === bakery, said(theirs));
  await r.page.goto(base + "/customers");

  step("8. An admin viewing the panel as the reseller; then the end of it");
  await a.page.reload();
  await row(a.page, agency).getByTestId("view-as").click();
  await a.page.getByTestId("view-as-banner").waitFor();
  await a.page.goto(base + "/customers");
  await a.page.getByTestId("customers-read-only").waitFor();
  await row(a.page, bakery).waitFor();
  check("the admin reads the reseller's list, with nothing to change it", await row(a.page, cafe).count() === 0 && await a.page.getByTestId("login-actions").count() === 0 && await a.page.getByTestId("new-login").count() === 0);
  check("and the server refuses a change", (await send(a.page, "POST", `/api/v1/session/my-customers/${bakery}/state`, { disabled: true })).status === 403 && !(await login(bakery)).disabled);
  await shoot(a.page, "admin-views-as-reseller");
  await a.page.goto(base + "/requests");
  await a.page.getByTestId("requests-viewing").waitFor();
  check("the admin reads the reseller's requests too, with no button to answer", await a.page.getByTestId("requests-answer").count() === 0);
  await a.page.getByTestId("end-view-as").click();
  await a.page.getByTestId("view-as-banner").waitFor({ state: "detached" });
  await row(r.page, bakery).waitFor();
  await choose(r.page, bakery, "remove-login");
  check("the reseller removes its customer", await press(r.page, "confirm-remove") === 200);
  await r.page.getByTestId("customers-empty").waitFor();
  check("who is signed out at once and cannot sign in", await alive(b.page) === false && await signIn(b, customer) === 401 && !(await login(bakery)));
  check("both websites are still the reseller's", (await login(agency)).websites.length === 2 && (await send(r.page, "GET", sitePath(given))).status === 200);
  await a.page.goto(base + "/customers");
  await choose(a.page, agency, "open-reseller");
  await a.page.getByTestId("end-reseller").waitFor();
  await shoot(a.page, "change-reseller");
  check("the admin makes it an ordinary customer again", await press(a.page, "end-reseller") === 200 && (await login(agency)).reseller === null);
  await r.page.reload();
  await r.page.getByTestId("admin-page-notice").waitFor();
  check("its Customers page is gone, and the server refuses it that list", !(await menuHasCustomers(r.page)) && said(await send(r.page, "GET", "/api/v1/session/my-customers")) === "403 reseller_only");
  {
    const entries = (await admin.call("GET", "/api/v1/activity?limit=100")).value.items ?? [];
    const by = entries.filter((entry) => entry.route?.includes("/my-customers") && entry.actor === `customer:${agency}`);
    check("Activity names the reseller for what it did", by.some((entry) => entry.route.endsWith("/delete")) && by.some((entry) => entry.route.endsWith("/state")), JSON.stringify(entries[0] ?? {}).slice(0, 300));
  }
  check("the other customer noticed nothing of all this", (await session(c.page)).username === cafe);
} catch (error) {
  check("the script ran to its end", false, String(error.stack ?? error).slice(0, 700));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`), mask: [page.getByTestId("customer-link-value")] }).catch(() => {});
}
const shown = secretWords.filter(Boolean).filter((word) => errors.some((e) => e.includes(word)));
check("no page error and no unexpected message in any browser", errors.length === 0, errors.slice(0, 3).join(" | ").slice(0, 400));
check("no secret in those messages", shown.length === 0);
await browser.close();
console.log(failed === 0 ? "\nAll checks passed." : `\n${failed} check(s) failed.`);
process.exit(failed === 0 ? 0 : 1);
