// Websites a reseller makes itself, run by `proof.sh reseller-websites`
// against a panel in the dev VM that runs as sifpanel with the real broker. An
// admin makes two plans and lets a reseller have two websites, on one of them;
// the reseller makes an empty PHP website for its customer, who signs in and
// works on it. What the reseller may not do is tried against the server, not
// only looked for on the page. Then the panel is stopped and started while a
// website is being made. guest-command reads a website's page and the limits
// systemd enforces for its account, and restarts the panel, in the VM.
// It prints no key, link, password, code or token; pictures cover the setup
// link.
//   node reseller-websites.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> <chrome-executable or ""> <https-origin or ""> <guest-command>
// The four websites it makes are left on the server when it ends.
import { execFile } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin, guestCommand] = process.argv.slice(2);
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
const guest = (...words) => new Promise((resolve, reject) => execFile(guestCommand, words, { encoding: "utf8", timeout: 600_000 }, (error, out) => error ? reject(error) : resolve(out.trim())));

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
// The sign-in routes name a refusal in "error"; the website routes say it in
// "detail", and name the field it is about.
const said = (answer) => `${answer.status} ${answer.value.error ?? answer.value.detail ?? ""}`.trim();
const field = (answer) => answer.value.errors?.[0]?.location;
const row = (page, name) => page.locator(`[data-testid="login-row"][data-username="${name}"]`);
// The part of the page that says it is ready. The panel gives up after 10
// seconds for a busy server; the page then says so and offers "Try again",
// which this presses as a person would.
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
async function choose(page, name, item) {
  await row(page, name).getByTestId("login-actions").click();
  await page.getByTestId(item).click();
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

// A setup, read until it has ended: the answer to whoever asks.
const over = (job) => ["succeeded", "failed"].includes(job?.state);
async function ended(read) {
  let job = await read();
  for (const since = Date.now(); !over(job) && Date.now() - since < 15 * 60_000;) { await sleep(2000); job = await read(); }
  return job;
}

try {
  step("1. Two plans, and a reseller that may have two websites, on one of them");
  const admin = new Client();
  check("the access key signs in on the server", (await admin.call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const root = { name: "admin", password: newPassword(), secret: (await admin.call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret };
  check("the admin is set up", (await admin.call("POST", "/api/v1/session/setup/admin", { username: "admin", password: root.password, totp_code: await code(root.secret) })).status < 300);
  const adminJob = async (id) => (await admin.call("GET", `/api/v1/websites/jobs/${id}`)).value.job;
  const sites = async (client = admin) => (await client.call("GET", "/api/v1/websites/sites")).value.sites ?? [];
  const makeWebsite = async (domain) => {
    const started = await admin.call("POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" });
    const job = started.value.job && await ended(() => adminJob(started.value.job.id));
    check(`the website ${domain} is made`, job?.state === "succeeded", JSON.stringify(started.value).slice(0, 200));
    return { ...(await sites()).find((s) => s.domain === domain), job: started.value.job?.id };
  };
  const domain = makeSite.replace(/^make:/, "");
  const [shop, late] = [`shop-${domain}`, `late-${domain}`];
  const [given, theirs] = [await makeWebsite(domain), await makeWebsite(`cafe-${domain}`)];
  const sitePath = (site) => `/api/v1/websites/sites/${site.account_id}`;
  const login = async (username) => (await admin.call("GET", "/api/v1/session/customers")).value.items.find((item) => item.username === username);
  const links = {};
  for (const [name, site] of [[agency, given], [cafe, theirs]]) {
    const made = await admin.call("POST", "/api/v1/session/customers", { username: name, websites: [site.account_id] });
    check(`the admin makes the login ${name}`, made.status === 200, said(made));
    links[name] = made.value.setup_link;
  }

  const a = await open("the admin's browser");
  check("the admin signs in", await signIn(a, root, "/customers") === 200);
  const makeReseller = async () => {
    await shows(a.page, "new-login");
    await choose(a.page, agency, "open-reseller");
    await a.page.getByTestId("reseller-form").waitFor();
  };
  await makeReseller();
  await a.page.getByTestId("reseller-websites").fill("2");
  await a.page.getByTestId("make-a-plan").waitFor();
  check("with no plan on the server the dialog says to make one first", /plan/i.test(await a.page.getByTestId("reseller-no-plan").innerText()));
  await shoot(a.page, "make-reseller-no-plan", { part: a.page.getByTestId("reseller-no-plan") });
  await a.page.getByTestId("make-a-plan").click();
  await shows(a.page, "new-plan");
  const [small, big] = [`Small ${stamp}`, `Big ${stamp}`];
  for (const [name, values] of [[small, { disk: "1", processes: "50", memory: "1", cpu: "1" }], [big, { disk: "3", processes: "150", memory: "2", cpu: "2" }]]) {
    await a.page.getByTestId("new-plan").click();
    await a.page.getByTestId("plan-form").getByText("More limits").click();
    for (const [part, value] of Object.entries({ name, ...values })) await a.page.getByTestId(`plan-${part}`).fill(value);
    await a.page.getByTestId("save-plan").click();
    await a.page.locator(`[data-testid="plan"][data-plan="${name}"]`).waitFor();
  }
  const saved = (await admin.call("GET", "/api/v1/websites/plans")).value.plans ?? [];
  const planId = (name) => saved.find((p) => p.name === name)?.id;
  check("the admin makes two plans", Boolean(planId(small) && planId(big)), JSON.stringify(saved).slice(0, 200));

  await a.page.goto(`${base}/customers`);
  await makeReseller();
  await a.page.getByTestId("reseller-customers").fill("5");
  await a.page.getByTestId("reseller-websites").fill("2");
  await a.page.getByTestId("reseller-plans").waitFor();
  await a.page.getByTestId("confirm-reseller").click();
  check("websites without a plan are refused at the plans", /plan/i.test(await a.page.getByTestId("reseller-plans-error").innerText()));
  await a.page.getByTestId("reseller-plans").locator("label").filter({ hasText: small }).click();
  await shoot(a.page, "make-reseller", { part: a.page.getByTestId("confirm-reseller") });
  check("the admin makes it a reseller", await press(a.page, "confirm-reseller") === 200);
  await a.page.getByTestId("customers-notice").waitFor();
  const adminRow = async () => (await row(a.page, agency).getByTestId("login-reseller").innerText()).trim();
  check("its row says so", await adminRow() === "Reseller, 0 of 5 customers, 1 of 2 websites", await adminRow());
  check("the server keeps two websites and one plan", JSON.stringify((await login(agency)).reseller) === JSON.stringify({ customers: 5, websites: 2, plans: [planId(small)] }), JSON.stringify((await login(agency)).reseller));

  step("2. The reseller makes a website for its customer");
  const c = await open("the other customer's browser");
  await setUp(c, links[cafe], cafe);
  const r = await open("the reseller's browser");
  const reseller = await setUp(r, links[agency], agency);
  const madeBakery = await send(r.page, "POST", "/api/v1/session/my-customers", { username: bakery, websites: [given.account_id] });
  check("the reseller has a customer", madeBakery.status === 200, said(madeBakery));
  await r.page.goto(`${base}/websites`);
  await shows(r.page, "new-website-link");
  await r.page.getByTestId("new-website-link").click();
  await shows(r.page, "new-website-form");
  const form = r.page.getByTestId("new-website-form");
  check("the form says how many it has", (await r.page.getByTestId("maker-allowance").innerText()).includes("You have 1 of 2 websites."), await r.page.getByTestId("maker-allowance").innerText());
  const words = await form.innerText();
  check("it offers no other plan, no limit of its own, and names no website or customer of others", await r.page.getByTestId("own-plan-choice").count() === 1 && words.includes(small) && !words.includes(big) && !words.includes(theirs.domain) && !words.includes(cafe) && await r.page.locator("#nw-quota-mib").count() === 0);
  await r.page.getByRole("radio", { name: /PHP website/ }).click();
  const pressCreate = async () => {
    const answer = r.page.waitForResponse((response) => response.request().method() === "POST" && response.url().endsWith("/api/v1/websites/php"));
    await r.page.getByTestId("create-website").click();
    return answer;
  };
  await r.page.locator("#nw-domain").fill(`shop.${theirs.domain}`);
  check("a name under another customer's domain is refused", (await pressCreate()).status() === 409);
  await r.page.locator("#nw-domain-error").waitFor();
  // Without the name that was typed, which holds the other customer's.
  const refusal = (await r.page.locator("#nw-domain-error").innerText()).replace(/^Error:\s*/, "").replaceAll(`shop.${theirs.domain}`, "The name");
  console.log(`  shown: ${refusal}`);
  check("the reason is at the domain, and does not say whose the other is", refusal.startsWith("The name ") && refusal.length > 40 && !refusal.includes(cafe) && !refusal.includes(theirs.domain), refusal);
  await shoot(r.page, "new-website-refused", { part: r.page.locator("#nw-domain") });
  await r.page.locator("#nw-domain").fill(shop);
  await shows(r.page, "for-customer");
  await r.page.getByTestId("for-customer").selectOption(bakery);
  await shoot(r.page, "new-website", { part: r.page.getByTestId("for-customer") });
  check("the reseller starts its website", (await pressCreate()).status() === 202);
  await r.page.waitForURL(/\/websites\/jobs\/[0-9a-f]{32}$/);
  const jobId = r.page.url().split("/").pop();
  // A quick server may have made it before the page shows a step.
  await shows(r.page, r.page.getByTestId("job-steps").or(r.page.getByTestId("job-succeeded")));
  await shoot(r.page, "job-running");
  const mine = async () => (await send(r.page, "GET", `/api/v1/websites/jobs/${jobId}`)).value.job;
  await r.page.reload();
  await shows(r.page, "job-for-customer");
  check("the page is there again after a reload, and names the customer it is for", (await r.page.getByTestId("job-for-customer").innerText()) === bakery);
  const done = await ended(mine);
  check("the website is made", done?.state === "succeeded" && done.for?.given === "customer", JSON.stringify(done ?? {}).slice(0, 300));
  await shows(r.page, "job-succeeded");
  check("the page says whose it is", (await r.page.getByTestId("website-whose").innerText()).includes(bakery));
  await shoot(r.page, "job-ready");
  const made = (await send(r.page, "GET", "/api/v1/websites/sites")).value.sites?.find((s) => s.domain === shop);
  check("it is on the reseller's list, and on its customer's", Boolean(made) && (await login(agency)).websites.includes(made?.account_id) && (await login(bakery)).websites.includes(made?.account_id));
  if (!made) throw new Error("no website to go on with");

  step("3. The website answers, within the plan's limits; the customer works on it");
  let page = "";
  for (let tries = 0; tries < 20 && !page.includes("It runs PHP."); tries++) { if (page) await sleep(3000); page = await guest("page", shop) || "nothing"; }
  check("the website answers on the server with its first page, which PHP wrote", page.includes("It runs PHP."), page.slice(0, 200));
  const limits = `${await guest("limits", made.username)}\n`;
  const disk = (await send(r.page, "GET", sitePath(made))).value.quota_mib;
  console.log(`  ${limits.trim().replaceAll("\n", "; ")}; disk ${disk} MiB`);
  check("it runs within the plan's processes, memory and CPU", limits.includes("TasksMax=50\n") && limits.includes(`MemoryMax=${1024 ** 3}\n`) && limits.includes("CPUQuotaPerSecUSec=1s\n"), limits);
  check("and the plan's disk", disk === 1024, String(disk));
  const b = await open("the reseller's customer's browser");
  // The link in the answer to the reseller's request, opened as the customer.
  const customer = await setUp(b, madeBakery.value.setup_link, bakery);
  await b.page.goto(`${base}/websites`);
  await shows(b.page, b.page.getByText(shop, { exact: true }));
  const wrote = await send(b.page, "POST", `${sitePath(made)}/files/save`, { path: "public_html/by-bakery.txt", content: "Made by the reseller's customer.", expected_version: "" });
  check("the customer signs in and makes a file on it", wrote.status < 300, said(wrote));
  check("which the website serves", (await guest("page", shop, "by-bakery.txt")).includes("Made by the reseller's customer."));
  check("the customer makes no website: no button, and the server refuses it", await b.page.getByTestId("new-website-link").count() === 0 && (await send(b.page, "POST", "/api/v1/websites/php", { domain: `own-${domain}`, php_version: "8.3", database: "none", plan: planId(small) })).status === 403);
  await shoot(b.page, "customer-websites");

  step("4. What the reseller may not do");
  await r.page.goto(`${base}/websites`);
  await shows(r.page, "websites-limit");
  const full = await r.page.getByTestId("websites-limit").innerText();
  check("at its number the button's place says how many it has, and to ask the host", /You have 2 websites, and your limit is 2\./.test(full) && /Ask/.test(full) && await r.page.getByTestId("new-website-link").count() === 0, full);
  await shoot(r.page, "websites-at-the-limit");
  await r.page.goto(`${base}/websites/new`);
  await shows(r.page, "new-website-full");
  await shoot(r.page, "new-website-full");
  const start = (body, page = r.page) => send(page, "POST", "/api/v1/websites/php", { domain: late, php_version: "8.3", database: "none", plan: planId(small), ...body });
  const third = await start({});
  check("the server refuses a third website, and says how many it has", third.status === 409 && /You have 2 websites/.test(said(third)) && !third.value.job, said(third));
  const raised = await admin.call("POST", `/api/v1/session/customers/${agency}/reseller`, { customers: 5, websites: 3, plans: [planId(small)] });
  check("the admin raises its number to three", raised.status === 200, said(raised));
  for (const [what, body, at, status] of [
    ["the other plan", { plan: planId(big) }, "body.plan", [409, 422]],
    ["no plan", { plan: undefined }, "body.plan", [409, 422]],
    ["a disk limit of its own beside the plan", { quota_mib: 50_000 }, undefined, [422]],
    ["a limit no form has", { processes: 5000 }, undefined, [400, 422]],
    ["a name under another customer's domain", { domain: `a.b.${theirs.domain}` }, "body.domain", [409]],
    ["another customer's domain", { domain: theirs.domain }, "body.domain", [409]],
    ["a name above everybody's", { domain: domain.replace(/^[^.]+\./, "") }, "body.domain", [409]],
    ["a customer that is not its own", { customer: cafe }, "body.customer", [409, 422]],
  ]) {
    const answer = await start(body);
    check(`it is refused ${what}, ${at ? "at that field and " : ""}with a reason`, status.includes(answer.status) && field(answer) === at && (answer.value.detail ?? "").length > 20 && !answer.value.job, `${said(answer)} ${field(answer)}`);
    console.log(`  ${answer.value.detail}`);
  }
  check("nothing of that was started", !(await admin.call("GET", "/api/v1/websites/jobs")).value.jobs.some((j) => j.domain !== shop && j.for));
  {
    const none = await send(r.page, "GET", `/api/v1/websites/jobs/${"0".repeat(32)}`);
    const other = await send(r.page, "GET", `/api/v1/websites/jobs/${theirs.job}`);
    check("another's setup answers it like one that does not exist", none.status === 404 && JSON.stringify([none.status, none.value.detail]) === JSON.stringify([other.status, other.value.detail]) && Boolean(theirs.job), `${said(none)} / ${said(other)}`);
    const listed = (await send(r.page, "GET", "/api/v1/websites/jobs")).value.jobs ?? [];
    check("it lists its own setup and no other", listed.map((j) => j.id).join() === jobId, listed.map((j) => j.domain).join());
    const plans = (await send(r.page, "GET", "/api/v1/websites/plans")).value;
    check("its plans are its own, and name no website", plans.plans?.length === 1 && plans.plans[0].name === small && !JSON.stringify(plans).includes(theirs.domain), JSON.stringify(plans).slice(0, 300));
    const off = await send(r.page, "POST", `${sitePath(made)}/state`, { state: "suspended", expected_revision: made.revision });
    check("it cannot suspend a website it made", off.status === 403, said(off));
  }

  step("5. The panel is stopped and started while a website is being made");
  await r.page.goto(`${base}/websites/new`);
  await shows(r.page, "new-website-form");
  await r.page.getByRole("radio", { name: /PHP website/ }).click();
  await r.page.locator("#nw-domain").fill(late);
  // Away from the panel meanwhile: what a page says while it is stopped is not
  // this proof's.
  for (const { page } of [a, b, c]) await page.goto("about:blank");
  check("the reseller starts another, for nobody yet", (await pressCreate()).status() === 202);
  await r.page.waitForURL(/\/websites\/jobs\/[0-9a-f]{32}$/);
  const lateId = r.page.url().split("/").pop();
  await r.page.goto("about:blank");
  const restarted = await guest("restart");
  console.log(`  ${restarted.replaceAll("\n", "; ")}`);
  const [, was, now, at] = /panel (\d+) then (\d+), told to stop at (\d+)/.exec(restarted) ?? [];
  check("the panel was stopped, and another one runs", Boolean(was && now) && was !== now, restarted);
  if (!(await admin.call("GET", "/api/v1/session")).value.authenticated) check("the admin signs in on the server again", (await admin.call("POST", "/api/v1/session/login", { username: root.name, password: root.password, totp_code: await code(root.secret) })).status === 200);
  // A session outlives a restart; a browser whose session did not signs in.
  const back = async (browser, login, path) => {
    await browser.page.goto(base + path);
    return await alive(browser.page) || await signIn(browser, login, path) === 200;
  };
  check("everybody's browser is back", await back(a, root, "/customers") && await back(b, customer, "/websites") && await back(r, reseller, "/websites"));
  // The setup's own address, reached by signing in.
  await r.page.evaluate(async () => { const token = (await (await fetch("/api/v1/session")).json()).csrf_token; await fetch("/api/v1/session/logout", { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": token }, body: "{}" }); });
  check("the reseller signs out, and in again at the setup's address", await signIn(r, reseller, `/websites/jobs/${lateId}`) === 200);
  await shows(r.page, "job-facts");
  const after = await ended(async () => (await send(r.page, "GET", `/api/v1/websites/jobs/${lateId}`)).value.job);
  check("the website was still being made when the panel was told to stop", Date.parse(after?.updated_at) > Number(at), `last change ${after?.updated_at}; ready before the panel stopped, so run it again`);
  check("the website is made all the same", after?.state === "succeeded" && after.for?.given === "reseller", JSON.stringify(after ?? {}).slice(0, 400));
  const lateSite = (await send(r.page, "GET", "/api/v1/websites/sites")).value.sites?.find((s) => s.domain === late);
  check("and is on the reseller's list, not on its customer's", Boolean(lateSite) && (await login(agency)).websites.includes(lateSite?.account_id) && !(await login(bakery)).websites.includes(lateSite?.account_id));

  step("6. Then it gives it to its customer");
  await shows(r.page, "job-succeeded");
  await shoot(r.page, "job-ready-for-nobody", { part: r.page.getByTestId("give-to-customer") });
  await r.page.getByTestId("give-to-customer").click();
  await shows(r.page, "websites-form");
  check("Change websites opens for the customer, with this one chosen", (await r.page.getByTestId("website-picked").innerText()).includes(late));
  await shoot(r.page, "give-to-customer");
  check("the reseller gives it", await press(r.page, "confirm-websites") === 200);
  check("the customer reaches it", (await send(b.page, "GET", sitePath(lateSite))).status === 200);
  await a.page.goto(`${base}/customers`);
  await shows(a.page, "new-login");
  check("the admin's row counts them", await adminRow() === "Reseller, 1 of 5 customers, 3 of 3 websites", await adminRow());
  await shoot(a.page, "admin-customers", { part: row(a.page, agency) });
  await choose(a.page, agency, "open-reseller");
  await a.page.getByTestId("reseller-form").waitFor();
  await a.page.getByTestId("reseller-websites").fill("1");
  check("a number below what it has is allowed, and the dialog says what that does", (await a.page.getByTestId("reseller-websites-reached").innerText()).length > 20 && await press(a.page, "confirm-reseller") === 200 && (await login(agency)).websites.length === 3);
  {
    const entries = (await admin.call("GET", "/api/v1/activity?limit=100")).value.items ?? [];
    const by = entries.filter((entry) => entry.actor === `customer:${agency}` && entry.method === "POST" && entry.route === "/api/v1/websites/php" && entry.status === 202);
    // The same change twice in a row is one entry with a count.
    const count = by.reduce((sum, entry) => sum + entry.count, 0);
    check("Activity names the reseller for the two websites it made", count === 2, `${count}, ${JSON.stringify(entries[0] ?? {}).slice(0, 300)}`);
  }
  check("the other customer's website and login are as they were", (await login(cafe)).websites.join() === theirs.account_id && (await login(cafe)).disabled !== true);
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
