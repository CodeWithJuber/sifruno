// The people who sign in for a customer beside its own login, run by
// `proof.sh customer-people` against a panel in the dev VM that runs as
// sifpanel with the real broker. The customer adds a person, who works on its
// website; resets and removes them; an admin does the same from Customers.
// It prints no key, link, password, code or token; pictures cover the setup
// link. Passkeys need a certificate the browser trusts, so confirming with
// one is the admins proof's part: both use the same form.
//   node customer-people.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin]
// It makes the customer's website, and one more for another customer, whose
// login is left on the server when it ends.
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const base = httpsOrigin || origin;
const customer = `bakery${Date.now().toString(36).slice(-4)}`;
const [ali, eve] = [`${customer}.ali`, `${customer}.eve`];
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
async function open(name, viewport = { width: 1280, height: 900 }) {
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
const session = (page) => page.evaluate(async () => (await fetch("/api/v1/session")).json());
const alive = async (page) => (await session(page)).authenticated;
const get = (page, path) => page.evaluate(async (path) => { const r = await fetch(path); return { status: r.status, value: await r.json().catch(() => ({})) }; }, path);
const row = (page, name) => page.locator(`[data-testid="person-row"][data-username="${name}"]`);
// A person's actions are in the row's menu.
const choose = async (page, username, action) => { await row(page, username).getByTestId("person-actions").click(); await page.getByTestId(action).click(); };
async function confirm(page, login, password = login.password) {
  await turn(login.name);
  await page.getByTestId("person-confirm-password").fill(password);
  await page.getByTestId("person-confirm-code").fill(await code(login.secret));
}
async function send(page) {
  const answer = page.waitForResponse((r) => r.request().method() === "POST" && /\/api\/v1\/session\/(people|customers)\//.test(r.url()));
  await page.getByTestId("person-submit").click();
  return (await answer).status();
}
// The link on screen, read, then its view closed.
async function takeLink(page) {
  const field = page.getByTestId("person-link-value");
  await field.waitFor();
  const link = await field.inputValue();
  secretWords.push(link.split("#")[1]);
  await page.getByTestId("person-link-done").click();
  await field.waitFor({ state: "detached" });
  return link;
}
// Light and dark, left to right and right to left, at a desktop's and a
// phone's width: nothing runs out at the side.
async function shoot(page, name, { masks = [], part } = {}) {
  const wide = [];
  for (const [width, height] of [[1280, 900], [390, 844]]) for (const theme of ["light", "dark"]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(([dark, dir]) => { document.documentElement.classList.toggle("dark", dark); document.documentElement.dir = dir; }, [theme === "dark", dir]);
    if (part) await part.scrollIntoViewIfNeeded();
    await page.waitForTimeout(250);
    const label = `${width}-${theme}-${dir}-${name}`;
    if (await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('[role="dialog"]')].some((e) => e.scrollWidth > e.clientWidth + 1))) wide.push(label);
    if ((theme === "light") === (dir === "ltr")) await page.screenshot({ path: join(outDir, `${label}.png`), mask: masks });
  }
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  check(`${name}: nothing runs out at the side at 1280 and 390 px, light and dark, both directions`, wide.length === 0, wide.join(", "));
}

try {
  step("1. A customer with a website");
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
  const site = await makeWebsite(domain);
  const otherSite = await makeWebsite(`other-${domain}`);
  const other = `cafe${customer.slice(6)}`;
  const madeOther = await admin.call("POST", "/api/v1/session/customers", { username: other, websites: [otherSite.account_id] });
  const x = await open("another customer's browser");
  await setUp(x, madeOther.value.setup_link, other);
  const made = await admin.call("POST", "/api/v1/session/customers", { username: customer, websites: [site.account_id] });
  check("the admin makes a login for the customer", made.status === 200 && /\/setup#/.test(made.value.setup_link), `${made.status} ${made.value.error ?? ""}`);
  const o = await open("the customer's browser");
  const owner = await setUp(o, made.value.setup_link, customer);
  await o.page.goto(base + "/account");
  const people = o.page.getByTestId("account-people");
  await people.getByTestId("people-none").waitFor();
  check("its Account page says who can sign in, and that only it does now", /never share yours/.test(await people.innerText()) && /0 of 10/.test(await people.innerText()));
  await shoot(o.page, "account-nobody", { part: people.getByTestId("people-none") });

  step("2. The customer adds a person");
  await o.page.getByTestId("person-add").click();
  await o.page.getByTestId("person-submit").click();
  check("an empty name is said at its field, which takes focus", await o.page.getByTestId("person-username-error").isVisible() && await o.page.evaluate(() => document.activeElement?.id === "person-username"));
  await o.page.getByTestId("person-username").fill("ALI");
  await o.page.getByTestId("person-name").fill("Ali, web designer");
  check("capitals become small letters", await o.page.getByTestId("person-username").inputValue() === "ali");
  await shoot(o.page, "add-person");
  await confirm(o.page, owner, "not the password");
  const wrong = await send(o.page);
  await o.page.getByTestId("person-problem").waitFor();
  check("a wrong password adds nobody, and the dialog says so", wrong >= 400 && (await get(o.page, "/api/v1/session/people")).value.items.length === 0, String(wrong));
  // Escape while the answer is on its way: the link is in that answer only.
  await o.page.route("**/api/v1/session/people/*/add", async (route) => { await sleep(1500); await route.continue(); });
  await confirm(o.page, owner);
  const added = send(o.page);
  await sleep(400);
  await o.page.keyboard.press("Escape");
  check("the right password and code add the person", await added === 200);
  check("Escape meanwhile does not close the dialog, so the setup link is shown", await o.page.getByTestId("person-link-value").waitFor({ timeout: 20_000 }).then(() => true, () => false));
  await o.page.unroute("**/api/v1/session/people/*/add");
  await o.page.keyboard.press("Escape");
  await sleep(400);
  check("nor does Escape close the link", await o.page.getByTestId("person-link-value").isVisible());
  await shoot(o.page, "person-link", { masks: [o.page.getByTestId("person-link-value")] });
  const aliLink = await takeLink(o.page);
  await row(o.page, ali).waitFor();
  check("the list has the person, waiting for setup", await row(o.page, ali).getAttribute("data-setup") === "pending" && /Ali, web designer/.test(await row(o.page, ali).innerText()));
  check("the page says they were added", (await o.page.getByTestId("people-notice").innerText()).includes(ali));

  step("3. The person signs in and works on the customer's website");
  const p = await open("the person's browser");
  let person = await setUp(p, aliLink, ali);
  check("the setup link signs them in under their own name", (await session(p.page)).username === ali);
  await p.page.goto(base + "/account");
  await p.page.getByTestId("account-person").waitFor();
  check("their Account page says for whom they sign in", (await p.page.getByTestId("account-person").innerText()).includes(customer));
  check("it does not offer them the list of people", await p.page.getByTestId("account-people").count() === 0);
  const refused = await get(p.page, "/api/v1/session/people");
  check("the server refuses them that list too", refused.status === 403 && refused.value.error === "main_login_only", `${refused.status} ${refused.value.error}`);
  await shoot(p.page, "person-account");
  {
    const sites = (await get(p.page, "/api/v1/websites/sites")).value.sites ?? [];
    check("they see the customer's website, and no other", sites.map((s) => s.account_id).join() === site.account_id, JSON.stringify(sites.map((s) => s.domain)));
    const reached = await get(p.page, `/api/v1/websites/sites/${otherSite.account_id}`);
    check("another customer's website answers them as one that does not exist", reached.status === 404, String(reached.status));
    const wrote = await p.page.evaluate(async (id) => {
      const s = await (await fetch("/api/v1/session")).json();
      const answer = await fetch(`/api/v1/websites/sites/${id}/files/save`, { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": s.csrf_token }, body: JSON.stringify({ path: "public_html/by-ali.txt", content: "Made by a person the customer added.", expected_version: "" }) });
      return { status: answer.status, text: (await answer.text()).slice(0, 200) };
    }, site.account_id);
    check("they make a file on it", wrote.status < 300, `${wrote.status} ${wrote.text}`);
    const activity = (await admin.call("GET", "/api/v1/activity?limit=100")).value.items ?? [];
    const saved = activity.filter((entry) => JSON.stringify(entry).includes(site.account_id) && entry.route.endsWith("/files/save"));
    check("Activity names the person, not the customer, for it", saved.length > 0 && saved.every((entry) => entry.actor === `customer:${ali}`), JSON.stringify(activity[0] ?? {}).slice(0, 300));
  }
  await row(o.page, ali).waitFor();
  await o.page.reload();
  await row(o.page, ali).waitFor();
  check("the customer's list says the person can sign in", await row(o.page, ali).getAttribute("data-setup") === "done" && (await row(o.page, ali).getByTestId("person-state").innerText()) === "Can sign in");
  await shoot(o.page, "account-one-person", { part: row(o.page, ali) });

  step("4. The customer resets the person's sign-in, then removes them");
  await choose(o.page, ali, "person-new-link");
  await o.page.getByTestId("person-form").waitFor();
  check("the reset says what it ends, and Cancel has the focus", /signed out everywhere now/.test(await o.page.getByTestId("person-form").innerText()) && await o.page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "person-cancel"));
  await shoot(o.page, "reset-person");
  await confirm(o.page, owner);
  check("the reset is made", await send(o.page) === 200);
  const again = await takeLink(o.page);
  check("the person is signed out at once", await alive(p.page) === false);
  await p.page.goto(base + "/account");
  check("their old password and code do not sign in", await signIn(p, person) !== 200);
  person = await setUp(p, again, ali);
  check("the new link lets them in again", await alive(p.page));
  await o.page.reload();
  await choose(o.page, ali, "person-remove");
  await o.page.getByTestId("person-remove-stays").waitFor();
  await shoot(o.page, "remove-person");
  await confirm(o.page, owner);
  check("the removal is made", await send(o.page) === 200);
  await o.page.getByTestId("people-none").waitFor();
  check("the person is signed out at once, and off the list", await alive(p.page) === false && await row(o.page, ali).count() === 0);
  check("they cannot sign in any more", await signIn(p, person) !== 200);

  step("5. An admin does it from Customers");
  const a = await open("the admin's browser");
  check("the admin signs in", await signIn(a, root, "/customers") === 200);
  const login = a.page.locator(`[data-testid="login-row"][data-username="${customer}"]`);
  await login.getByTestId("login-actions").click();
  await a.page.getByTestId("open-people").click();
  await a.page.getByTestId("people-none").waitFor();
  await a.page.getByTestId("person-add").click();
  await a.page.getByTestId("person-username").fill("eve");
  check("an admin is asked for no confirmation", await a.page.getByTestId("person-confirm-password").count() === 0);
  await shoot(a.page, "admin-add-person");
  check("the admin adds a person", await send(a.page) === 200);
  const eveLink = await takeLink(a.page);
  await row(a.page, eve).waitFor();
  await shoot(a.page, "admin-people");
  const e = await open("the second person's browser");
  const second = await setUp(e, eveLink, eve);
  check("that person signs in", (await session(e.page)).username === eve);
  await a.page.getByTestId("people-close").click();
  await a.page.reload();
  await login.getByTestId("login-people-count").waitFor();
  check("the customer's row says one more person signs in", /1 more person signs in/.test(await login.innerText()));
  await login.getByTestId("login-actions").click();
  await a.page.getByTestId("open-people").click();
  await choose(a.page, eve, "person-turn-off");
  check("the admin turns their sign-in off", await send(a.page) === 200);
  const turnedOff = row(a.page, eve).getByTestId("person-state").filter({ hasText: "Sign-in turned off" });
  await turnedOff.waitFor();
  check("they are signed out at once", await alive(e.page) === false);
  await o.page.reload();
  await row(o.page, eve).waitFor();
  await row(o.page, eve).getByTestId("person-actions").click();
  await o.page.getByTestId("person-remove").waitFor();
  check("the customer sees that the host turned it off, and cannot turn it on", /Your host turned this off/.test(await row(o.page, eve).innerText()) && await o.page.getByTestId("person-turn-on").count() === 0);
  await choose(a.page, eve, "person-turn-on");
  await turnedOff.waitFor({ state: "detached" });
  check("the admin turns it on again", /can sign in again/.test(await a.page.getByTestId("people-notice").innerText()));
  check("and they sign in again", await signIn(e, second) === 200 && await alive(e.page));
  await a.page.getByTestId("people-close").click();
  await a.page.getByTestId("person-dialog").waitFor({ state: "detached" });

  step("6. What happens to the people when the customer's own login changes");
  await login.getByTestId("login-actions").click();
  await a.page.getByTestId("turn-off").click();
  await a.page.getByTestId("change-people").waitFor();
  check("turning the customer off says the person stops too", (await a.page.getByTestId("change-people").innerText()).includes(eve));
  await a.page.keyboard.press("Escape");
  check("while the admin views as the customer, the people are not shown", await (async () => {
    const csrf = (await session(a.page)).csrf_token;
    const viewed = await a.page.evaluate(async ([name, csrf]) => (await fetch("/api/v1/session/view-as", { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf }, body: JSON.stringify({ username: name }) })).status, [customer, csrf]);
    if (viewed !== 200) return false;
    await a.page.goto(base + "/account");
    await a.page.getByTestId("customer-account").waitFor();
    return await a.page.getByTestId("account-people").count() === 0;
  })());
  const off = await admin.call("POST", `/api/v1/session/customers/${customer}/state`, { disabled: true });
  check("with the customer's sign-in off, its own session ends", off.status === 200 && await alive(o.page) === false);
  check("and its person's, who cannot sign in either", await alive(e.page) === false && await signIn(e, second) !== 200);
  const gone = await admin.call("POST", `/api/v1/session/customers/${customer}/delete`);
  check("removing the customer removes its people", gone.status === 200 && !JSON.stringify((await admin.call("GET", "/api/v1/session/customers")).value).includes(eve), String(gone.status));
  check("the other customer noticed nothing of all this", (await session(x.page)).username === other);
} catch (error) {
  check("the script ran to its end", false, String(error.stack ?? error).slice(0, 700));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`) }).catch(() => {});
}
const shown = secretWords.filter(Boolean).filter((word) => errors.some((e) => e.includes(word)));
check("no page error and no unexpected message in any browser", errors.length === 0, errors.slice(0, 3).join(" | ").slice(0, 400));
check("no secret in those messages", shown.length === 0);
await browser.close();
console.log(failed === 0 ? "\nAll checks passed." : `\n${failed} check(s) failed.`);
process.exit(failed === 0 ? 0 : 1);
