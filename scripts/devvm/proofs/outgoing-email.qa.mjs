// Browser checks for outgoing email and alerts by email, run by
// `proof.sh outgoing-email` against a panel in the dev VM and a mail server
// there. A wrong password is refused and said so, for the test and for an
// alert; the right one sends both, and then a customer's setup link, which
// must arrive as the page shows it and open. That customer asks for more disk
// space and is emailed when the admin answers, and then chooses a new
// password from an emailed link. A failed cron job and a disk that
// fills are emailed to the customer. The page at 1440, 1280 and 390 px, dark
// and right-to-left. The admin's password and authenticator key exist only in
// this process; the mail password is read from a file and never printed.
//   node outgoing-email.qa.mjs <origin> <key-file> <out-dir> <mail-server> <port> <starttls|tls>
//       <username> <password-file> <recipient> <restart-command> <link-command> <fill-command> [chrome-executable]
// The restart command restarts the panel, whose checks run 30 seconds after
// it starts, so the proof does not wait 5 minutes for an alert. Something
// must need attention on the server, or no alert is sent. The link command
// prints the setup link that arrived; it is compared here, never printed. The
// fill command, with a number of MiB, writes that much into the website.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, server, port, security, username, passwordFile, recipient, restart, readLink, fill, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const key = readFileSync(keyFile, "utf8").trim();
const password = readFileSync(passwordFile, "utf8").trim();
const wrong = `wrong ${randomBytes(9).toString("hex")}`;
const adminPassword = `qa admin ${randomBytes(12).toString("hex")}`;
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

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

const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}) });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const page = await context.newPage();
const errors = [];
const answers = [];
page.on("pageerror", (e) => errors.push(e.message));
// The text of an answer the page left behind never comes; those are counted.
const unread = [];
page.on("response", (r) => {
  if (!r.url().includes("/api/")) return;
  let read = false;
  const text = r.text().catch(() => "").then((t) => { read = true; return t; });
  answers.push(Promise.race([text, sleep(20_000).then(() => { if (!read) unread.push(new URL(r.url()).pathname); return ""; })]));
});

let adminSecret = "";
let usedStep = 0;
let setupSecret = "";
// The customer whose login the emailed setup link sets up.
const firstPassword = `qa customer ${randomBytes(12).toString("hex")}`;
const nextPassword = `qa customer ${randomBytes(12).toString("hex")}`;
let customerName = "";
let customerStep = 0;
async function setUp() {
  await page.goto(`${origin}/settings`);
  await page.getByTestId("setup-key").waitFor();
  await page.getByLabel("Access key", { exact: true }).fill(key);
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await page.getByTestId("setup-account").waitFor();
  await page.getByLabel("Username", { exact: true }).fill("admin");
  await page.getByLabel("Password", { exact: true }).fill(adminPassword);
  await page.getByLabel("Password again", { exact: true }).fill(adminPassword);
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await page.getByTestId("setup-code").waitFor();
  adminSecret = (await page.getByTestId("setup-secret").textContent()).replace(/\s+/g, "");
  usedStep = stepNow();
  await page.getByLabel("6-digit code from the app", { exact: true }).fill(totp(adminSecret, usedStep));
  await page.getByRole("button", { name: "Create admin account", exact: true }).click();
  await page.getByTestId("signed-in-as").waitFor({ timeout: 180_000 });
}
// One of the section's forms, opened by its row's button: "email-account",
// "recipients" or "webhook". What was typed in another stays.
const openForm = (name, on = page) => on.getByTestId(`change-alerts-${name}`).click();
// Opens the Alerts section, signing in again when a restart ended the session.
async function alertsPage() {
  // A second goto to the same address would change only the hash, and read
  // nothing again.
  await page.goto("about:blank");
  await page.goto(`${origin}/settings#alerts`);
  const section = page.getByTestId("email-sending");
  const signIn = page.getByTestId("sign-in-username");
  await section.or(signIn).first().waitFor({ timeout: 120_000 });
  if (await signIn.count()) {
    while (stepNow() <= usedStep) await sleep(1000);
    usedStep = stepNow();
    await signIn.fill("admin");
    await page.getByLabel("Password", { exact: true }).fill(adminPassword);
    await page.getByLabel("6-digit code", { exact: true }).fill(totp(adminSecret, usedStep));
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
    await page.getByTestId("signed-in-as").waitFor({ timeout: 180_000 });
    await page.goto(`${origin}/settings#alerts`);
  }
  await section.waitFor({ timeout: 120_000 });
  await page.getByTestId("change-alerts-email-account").waitFor();
}
// The panel is restarted and, after its first check, the last alert email is read.
async function alertSent(delivered) {
  execFileSync("bash", ["-c", restart], { stdio: "ignore" });
  for (let i = 0; i < 60; i++) { try { if ((await fetch(origin)).ok) break; } catch {} await sleep(1000); }
  const line = page.locator(`[data-testid=email-last-delivery][data-delivered=${delivered}]`);
  for (let i = 0; i < 24; i++) {
    await sleep(5000);
    await alertsPage();
    if (await line.count()) return line.innerText();
  }
  return "";
}
async function saveAccount(word) {
  await page.getByTestId("email-password").fill(word);
  await page.getByTestId("email-save").click();
  await page.getByTestId("email-account-status").filter({ hasText: "Saved" }).waitFor();
}
async function sendTest() {
  await page.getByTestId("open-alerts-email-test").click();
  await page.getByTestId("email-test-to").fill(recipient);
  await page.getByTestId("email-test-send").click();
  const result = page.getByTestId("email-test-result");
  await result.waitFor({ timeout: 60_000 });
  return { delivered: await result.getAttribute("data-delivered"), text: await result.innerText() };
}
// Another admin saves while this page has changes in its forms, the webhook's
// too: a refresh keeps the changes, the save is refused, and loading what is
// saved touches that form alone. The webhook stays off, so nothing is posted.
async function savedMeanwhile() {
  const theirs = "Another admin", mine = `${recipient}\nsecond@example.com`;
  await openForm("email-account");
  await page.getByTestId("email-from_name").fill("My change");
  await openForm("recipients");
  await page.getByTestId("email-recipients").fill(mine);
  await openForm("webhook");
  await page.getByTestId("alerts-enabled").click();
  const other = await context.newPage();
  await other.goto(`${origin}/settings#alerts`);
  await openForm("email-account", other);
  await other.getByTestId("email-from_name").fill(theirs);
  await other.getByTestId("email-save").click();
  await other.getByTestId("email-account-status").filter({ hasText: "Saved" }).waitFor();
  await openForm("webhook", other);
  await other.getByTestId("alerts-webhook-input").fill("https://hooks.example.com/proof");
  await other.getByTestId("alerts-save").click();
  await other.getByTestId("alerts-status").filter({ hasText: "Saved" }).waitFor();
  await other.close();
  const read = page.waitForResponse((r) => r.url().endsWith("/api/v1/outgoing-email") && r.request().method() === "GET");
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await read;
  await sleep(500);
  await openForm("email-account");
  await page.getByTestId("email-save").click();
  const problem = page.getByTestId("email-save-problem");
  await problem.waitFor();
  check("a save made from older settings is refused after a refresh", /Someone saved these settings/.test(await problem.innerText()), await problem.innerText());
  await problem.getByRole("button", { name: "Load what is saved now" }).click();
  await page.waitForFunction((v) => document.querySelector("[data-testid=email-from_name]").value === v, theirs);
  check("loading what is saved shows the other admin's save", await problem.count() === 0);
  await openForm("recipients");
  check("and keeps the other form's changes", (await page.getByTestId("email-recipients").inputValue()) === mine);
  await page.getByTestId("email-recipients").fill(recipient);
  await openForm("webhook");
  await page.getByTestId("alerts-save").click();
  const webhook = page.getByTestId("alerts-save-problem");
  await webhook.waitFor();
  check("nor does the webhook's form replace the other admin's save", /Someone saved/.test(await webhook.innerText()), await webhook.innerText());
  await page.getByTestId("alerts-load-saved").click();
  await webhook.waitFor({ state: "detached" });
}
// The panel offers a new customer the websites it made itself, so it makes
// one; outgoing-email.guest.sh finish deletes it.
async function makeWebsite() {
  const made = await page.evaluate(async (domain) => {
    const ask = async (path, body, csrf) => (await fetch(path, body ? { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf }, body: JSON.stringify(body) } : {})).json();
    const { csrf_token: csrf } = await ask("/api/v1/session");
    let { job } = await ask("/api/v1/websites/php", { domain, php_version: "8.3", database: "none" }, csrf);
    for (const since = Date.now(); job && !["succeeded", "failed"].includes(job.state) && Date.now() - since < 15 * 60_000;) {
      await new Promise((resolve) => setTimeout(resolve, 3000));
      job = (await ask(`/api/v1/websites/jobs/${job.id}`)).job;
    }
    return job?.state ?? "no job";
  }, `made-${recipient.split("@")[1]}`);
  check("the panel makes a website to give the customer", made === "succeeded", made);
}
// An admin makes a customer login and has the panel email the setup link.
async function emailedLink() {
  await makeWebsite();
  await page.goto(`${origin}/customers`);
  await page.getByTestId("new-login").click();
  await page.getByTestId("login-username").fill("mailed");
  await page.getByTestId("customer-email").fill(recipient);
  await page.getByTestId("pick-website").first().check();
  await page.getByTestId("create-login-submit").click();
  await page.getByTestId("setup-link-panel").waitFor();
  const link = await page.getByTestId("setup-link-value").inputValue();
  const to = page.getByTestId("setup-link-email-to");
  await to.waitFor();
  check("beside the setup link the customer's address is filled in", (await to.inputValue()) === recipient);
  await to.fill("not an address");
  await page.getByTestId("setup-link-email-send").click();
  check("an address that is none is refused before it is sent", /Enter one email address/.test(await page.getByTestId("setup-link-email-wrong").innerText()));
  await to.fill("j\u00fcrgen@example.com");
  await page.getByTestId("setup-link-email-send").click();
  check("one with letters the panel cannot send to says so", /plain letters/.test(await page.getByTestId("setup-link-email-wrong").innerText()));
  await to.fill(recipient);
  // The request is held for a moment, to try to leave while it is on its way.
  await page.route("**/api/v1/outgoing-email/setup-link", async (route) => { await sleep(1500); await route.continue(); });
  await page.getByTestId("setup-link-email-send").click();
  const done = page.getByTestId("hide-setup-link");
  await page.waitForFunction((id) => document.querySelector(`[data-testid=${id}]`)?.getAttribute("aria-disabled") === "true", "hide-setup-link", { timeout: 1400 }).catch(() => {});
  check("while it is on its way, Done waits", (await done.getAttribute("aria-disabled")) === "true");
  await page.keyboard.press("Escape");
  await sleep(300);
  check("and Escape does not close the link", await page.getByTestId("setup-link-value").isVisible());
  const result = page.getByTestId("setup-link-email-result");
  await result.waitFor({ timeout: 60_000 });
  check("the setup link is emailed", (await result.getAttribute("data-delivered")) === "true", await result.innerText());
  const mask = [page.getByTestId("setup-link-value")];
  await shot("1440-setup-link", 1440, { mask });
  await shot("390-setup-link", 390, { mask });
  await shot("390-setup-link-dark-rtl", 390, { dark: true, rtl: true, mask });
  let arrived = "";
  try { arrived = execFileSync("bash", ["-c", readLink], { stdio: ["ignore", "pipe", "ignore"] }).toString().trim(); } catch {}
  check("the link that arrived is the one the page shows", arrived === link && /^https:\/\/[^/]+\/setup#[A-Za-z0-9_-]{43}$/.test(link));
  const opened = await context.request.post(`${origin}/api/v1/session/customer-setup/begin`, { headers: { Origin: origin }, data: { token: arrived.split("#")[1] ?? "" } });
  check("and it opens the login's setup", opened.status() === 200 && (await opened.json()).username === "mailed", `answer ${opened.status()}`);
  setupSecret = (await opened.json()).secret;
  await page.getByTestId("hide-setup-link").click();
  await page.goto(`${origin}/activity`);
  await page.getByText("Emailed a setup link").first().waitFor();
  // The whole entry as the panel answers it, and not only what the page shows.
  const recorded = await context.request.get(`${origin}/api/v1/activity`);
  const activity = await recorded.text();
  const entry = recorded.status() === 200 && JSON.parse(activity).items?.find((e) => e.operation === "email-setup-link");
  check("Activity names the login the link was for", Boolean(entry) && entry.ids?.username === "mailed" && entry.variant === "", JSON.stringify(entry));
  check("and holds neither the link nor the address", !activity.includes(link.split("#")[1]) && !activity.includes(recipient));
  return link.split("#")[1];
}
// The customer sets its login up, asks for more disk space, and the admin
// answers: the customer is emailed, and the page says so by itself. The words
// of both stay in the panel; outgoing-email.guest.sh check looks for them in
// the mailbox.
async function answeredRequest(token) {
  const customer = await browser.newContext({ ignoreHTTPSErrors: true });
  const theirs = await customer.newPage();
  await theirs.goto(`${origin}/`);
  const ask = (path, body) => theirs.evaluate(async ({ path, body }) => {
    const { csrf_token: csrf } = await (await fetch("/api/v1/session")).json();
    const r = await fetch(path, body ? { method: "POST", headers: { "Content-Type": "application/json", ...(csrf ? { "X-CSRF-Token": csrf } : {}) }, body: JSON.stringify(body) } : {});
    return { status: r.status, body: await r.json().catch(() => ({})) };
  }, { path, body });
  customerStep = stepNow();
  const ready = await ask("/api/v1/session/customer-setup/finish", { token, password: firstPassword, totp_code: totp(setupSecret, customerStep) });
  customerName = ready.body.username;
  const site = (await ask("/api/v1/websites/sites")).body.sites?.[0]?.account_id;
  const own = `/api/v1/websites/sites/${site}`;
  const sent = await ask(`${own}/request-send`, { kind: "disk", text: "customer words for the panel only" });
  check("the customer sets its login up and asks for more disk space", ready.status === 200 && sent.status === 200, `${ready.status} ${sent.status}`);
  await page.goto(`${origin}/requests`);
  await page.getByTestId("requests-answer").click();
  const tick = page.getByTestId("requests-email");
  check("the answer's email to the customer is ticked, with the address", (await tick.getAttribute("aria-checked")) === "true" && (await page.getByTestId("requests-answer-form").innerText()).includes(recipient));
  await page.getByTestId("requests-note-field").fill("admin words for the panel only");
  await shot("1440-request-answer", 1440);
  await shot("390-request-answer", 390);
  await page.getByTestId("requests-done").click();
  const told = page.getByTestId("requests-told");
  await page.locator("[data-testid=requests-told][data-told=sent]").waitFor({ timeout: 90_000 }).catch(() => {});
  check("without a reload the page says that the customer was emailed", (await told.getAttribute("data-told").catch(() => "")) === "sent", await told.innerText().catch(() => "no word"));
  await shot("390-request-emailed", 390);
  const read = await ask(`${own}/requests`);
  check("the customer reads the answer in the panel, and nothing of the email", read.body.items?.[0]?.note === "admin words for the panel only" && !JSON.stringify(read.body).includes("told"), JSON.stringify(read.body));
  await customer.close();
}
// The customer's next code: each one is taken once.
async function customerCode() {
  while (stepNow() <= customerStep) await sleep(1000);
  customerStep = stepNow();
  return totp(setupSecret, customerStep);
}
// The customer forgot the password. Nothing is offered until the admin turns
// it on; then the emailed link, with a code from the customer's own app,
// takes a new password and signs in. The link alone changes nothing.
async function forgottenPassword() {
  const customer = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const own = await customer.newPage();
  own.on("pageerror", (e) => errors.push(e.message));
  const settled = async () => { await own.goto("about:blank"); await own.goto(origin); await own.getByTestId("admin-sign-in").waitFor(); await sleep(1500); };
  const picture = async (name) => {
    await sleep(400);
    check(`${name}: nothing runs off the screen`, await own.evaluate(() => document.documentElement.scrollWidth - innerWidth) <= 1);
    await own.screenshot({ path: join(outDir, `${name}.png`), fullPage: true });
  };
  await settled();
  check("before an admin turns it on, the sign-in page offers no link for a new password", await own.getByTestId("forgot-open").count() === 0);
  await alertsPage();
  const state = page.getByTestId("password-emails-state");
  check("links for a forgotten password are off at first", await state.innerText() === "Off", await state.innerText());
  await page.getByTestId("change-password-emails").click();
  await shot("1440-password-emails", 1440);
  await page.getByTestId("password-emails-on").click();
  await page.getByTestId("password-emails-off").waitFor();
  const asked = async (name) => {
    await settled();
    await own.getByTestId("forgot-open").click();
    await own.getByTestId("forgot-username").fill(name);
    await own.getByTestId("forgot-submit").click();
    await own.getByTestId("forgot-sent").waitFor();
    return own.getByTestId("forgot-sent").innerText();
  };
  const [nobody, customerWords] = [await asked("nobody-here"), await asked(customerName)];
  check("a username nobody has and the customer's get the same words", nobody === customerWords && nobody.length > 0, `${nobody} | ${customerWords}`);
  await picture("390-forgot-sent");
  const link = execFileSync("bash", ["-c", `${readLink} password`], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] }).trim();
  const secret = new URL(link).hash.slice(1);
  check("the link arrives, at the panel's own address", new URL(link).hostname === "panel.proof.test" && /^[A-Za-z0-9_-]{43}$/.test(secret));
  const open = async () => { await own.goto("about:blank"); await own.goto(`${origin}/new-password#${secret}`); await own.getByTestId("new-password").waitFor(); };
  await open();
  await own.getByTestId("new-password-field").waitFor();
  check("it opens a page for this login, and its secret leaves the address bar", (await own.getByTestId("new-password").innerText()).includes(customerName) && !own.url().includes("#"), own.url().split("#")[0]);
  await picture("390-new-password");
  await own.getByTestId("new-password-field").fill(nextPassword);
  await own.getByTestId("new-password-code").fill("000000");
  await own.getByTestId("new-password-submit").click();
  const wrongCode = own.locator("#new-password-code-error");
  await wrongCode.waitFor();
  check("without the right code from the app nothing is saved", await own.getByTestId("new-password-field").isVisible(), await wrongCode.innerText());
  await own.getByTestId("new-password-code").fill(await customerCode());
  await own.getByTestId("new-password-submit").click();
  await own.getByTestId("new-password").waitFor({ state: "detached" });
  const session = await customer.request.get(`${origin}/api/v1/session`);
  check("with it the customer is signed in", (await session.json()).username === customerName, `${session.status()}`);
  await customer.clearCookies();
  await open();
  await own.getByTestId("new-password-problem").waitFor();
  check("the link does not work a second time", /This link does not work/.test(await own.getByTestId("new-password-problem").innerText()));
  const signIn = async (phrase) => {
    const code = await customerCode();
    return own.evaluate(async (body) => (await fetch("/api/v1/session/login", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) })).status, { username: customerName, password: phrase, totp_code: code });
  };
  const [before, after] = [await signIn(firstPassword), await signIn(nextPassword)];
  check("the old password is refused, and the new one signs in with the same app", before === 401 && after === 200, `${before} ${after}`);
  await customer.close();
  await alertsPage();
  await state.waitFor();
  const lines = await page.getByTestId("password-emails-sent").locator("li").allTextContents();
  check("the admin sees both emails: the link, and that the password was changed", lines.length === 2 && lines[0].startsWith(`${customerName}, told that the password was changed: to ${recipient}, `) && lines[1].startsWith(`${customerName}, a link for a new password: to ${recipient}, `), lines.join(" | "));
  check("and never the link's secret", !(await page.content()).includes(secret) && !(await Promise.all(answers)).join().includes(secret));
  await shot("390-password-emails", 390);
}
// The website is almost full at the standard limit of 80%. With a limit of 95%
// it is no alert any more, and its customer hears nothing of the change.
async function alertLimits(domain, state) {
  const near = page.locator("[data-testid=alerts-finding][data-kind=website-disk]").filter({ hasText: domain });
  const list = page.getByTestId("alerts-checked");
  const save = async (percent) => {
    await page.getByTestId("change-alert-limits").click();
    await page.getByTestId("alert-limit-website_disk").fill(String(percent));
    await page.getByTestId("alert-limits-save").click();
  };
  // The customer's email goes out while the round of checks is still running;
  // what it found is on the page once all of them are done.
  for (let i = 0; i < 24 && await near.count() === 0; i++) { await sleep(5000); await alertsPage(); }
  check("at 80% the almost full website is an alert", await near.count() === 1, `${await near.count()}`);
  await save(40);
  check("a limit below 50 is refused beside its field", /from 50 to 99/.test(await page.getByTestId("alert-limit-website_disk-error").innerText()));
  await shot("390-alert-limits", 390);
  await page.getByTestId("cancel-alert-limits").click();
  for (const [percent, alerts] of [[95, 0], [80, 1]]) {
    await save(percent);
    await page.getByTestId("alert-limits-status").filter({ hasText: "Saved" }).waitFor();
    execFileSync("bash", ["-c", restart], { stdio: "ignore" });
    for (let i = 0; i < 60; i++) { try { if ((await fetch(origin)).ok) break; } catch {} await sleep(1000); }
    await sleep(60_000); // the first check after a start
    await alertsPage();
    await state.waitFor();
    await list.locator("summary").click();
    check(`the limit of ${percent}% is kept over a restart`, (await list.innerText()).includes(`A website has used ${percent}% or more of its disk space.`), await list.innerText());
    check(`with it the website is ${alerts ? "an alert again" : "no alert"}`, await near.count() === alerts, `${await near.count()}`);
    check("and its customer got no further email", await page.getByTestId("customer-emails-sent").locator("li").count() === 1);
  }
}

// The customer with the website that the panel made is emailed when its disk
// is almost full, and once more when it is full.
async function diskEmails() {
  const domain = `made-${recipient.split("@")[1]}`;
  execFileSync("bash", ["-c", `${fill} 900`], { stdio: "ignore" }); // of 1024
  await alertsPage();
  const state = page.getByTestId("customer-emails-state");
  check("emails to customers are off at first", await state.innerText() === "Off", await state.innerText());
  await page.getByTestId("change-customer-emails").click();
  await shot("1440-customer-emails", 1440);
  await page.getByTestId("customer-emails-on").click();
  await page.getByTestId("customer-emails-off").waitFor();
  const told = async (n, words) => {
    execFileSync("bash", ["-c", restart], { stdio: "ignore" });
    for (let i = 0; i < 60; i++) { try { if ((await fetch(origin)).ok) break; } catch {} await sleep(1000); }
    let lines = [];
    for (let i = 0; i < 24 && lines.length < n; i++) {
      await sleep(5000);
      await alertsPage();
      await state.waitFor();
      lines = await page.getByTestId("customer-emails-sent").locator("li").allTextContents();
    }
    check(words, lines.length === n && lines.every((line) => line.startsWith(`${domain} is `) && line.includes(` to ${recipient}, `)) && /almost full/.test(lines.at(-1)) && (n === 1 || / is full:/.test(lines[0])), lines.join(" | "));
    check("and nothing failed", await page.getByTestId("customer-emails-failed").count() === 0, (await page.getByTestId("customer-emails-failed").allInnerTexts()).join(" | "));
  };
  await told(1, "a website almost full: its customer is emailed once");
  await shot("390-customer-emails", 390);
  await alertLimits(domain, state);
  execFileSync("bash", ["-c", `${fill} 200`], { stdio: "ignore" }); // more than is left
  await told(2, "the website is full: its customer is emailed once more");
  // Longer than one more check after a start, which finds it full again.
  execFileSync("bash", ["-c", restart], { stdio: "ignore" });
  await sleep(60_000);
  await alertsPage();
  await state.waitFor();
  const looked = await page.getByTestId("customer-emails-now").innerText();
  check("and not again while it stays full", await page.getByTestId("customer-emails-sent").locator("li").count() === 2 && /^1 website has used 80% or more/.test(looked), looked);
  await page.getByTestId("customer-emails-off").click();
  await page.getByTestId("change-customer-emails").waitFor();
  check("turned off again", await state.innerText() === "Off");
}
// A cron job of the same website that fails is written about once: turned off
// and on again, and after the restarts of diskEmails, the customer gets no
// second email that day. What the job runs and prints stays out of the page.
async function cronEmails() {
  const domain = `made-${recipient.split("@")[1]}`;
  const sites = await context.request.get(`${origin}/api/v1/websites/sites`);
  const id = (await sites.json()).sites?.find((site) => site.domain === domain)?.account_id;
  check("the website is listed, to give it cron jobs", Boolean(id), `answer ${sites.status()}`);
  const jobs = async () => {
    await page.goto("about:blank");
    await page.goto(`${origin}/websites/sites/${id}/cron`);
    await page.getByTestId("site-cron").waitFor();
  };
  await jobs();
  for (const command of ["true", "echo proof-cron-secret >&2; exit 3"]) {
    await page.getByTestId("cron-open-add").click();
    await page.getByTestId("cron-command").fill(command);
    await page.getByTestId("cron-preset").selectOption("custom");
    await page.getByTestId("cron-schedule").fill("* * * * *");
    await page.getByTestId("cron-add").click();
    await page.getByTestId("cron-add-dialog").waitFor({ state: "detached" });
  }
  const row = page.getByTestId("cron-row").filter({ hasText: "exit 3" });
  let last = "";
  for (let i = 0; i < 30 && !/3/.test(last); i++) {
    await sleep(5000);
    await jobs();
    await row.waitFor();
    last = await row.getByTestId("cron-row-last").innerText();
  }
  check("one of its two cron jobs has failed with exit code 3", /failed/i.test(last) && /3/.test(last), last);
  await alertsPage();
  const state = page.getByTestId("cron-emails-state");
  check("emails to customers about cron jobs are off at first", await state.innerText() === "Off", await state.innerText());
  await page.getByTestId("change-cron-emails").click();
  await shot("1440-cron-emails", 1440);
  const sent = page.getByTestId("cron-emails-sent").locator("li");
  const turnOn = async () => {
    await page.getByTestId("cron-emails-on").click();
    await page.getByTestId("cron-emails-off").waitFor();
  };
  await turnOn();
  let lines = [];
  for (let i = 0; i < 24 && !lines.length; i++) {
    await sleep(5000);
    await alertsPage();
    await state.waitFor();
    lines = await sent.allTextContents();
  }
  check("turned on, the customer is emailed about the one that failed", lines.length === 1 && lines[0].startsWith(`${domain}, 1 failed cron job: to ${recipient}, `), lines.join(" | "));
  check("and nothing failed", await page.getByTestId("cron-emails-failed").count() === 0, (await page.getByTestId("cron-emails-failed").allInnerTexts()).join(" | "));
  const text = await page.locator("body").innerText();
  check("the page holds neither the command nor what it printed", !text.includes("proof-cron-secret"));
  await shot("390-cron-emails", 390);
  await page.getByTestId("cron-emails-off").click();
  await page.getByTestId("change-cron-emails").click();
  await turnOn();
  await sleep(20_000); // it looks at once, as it did before
  await alertsPage();
  await state.waitFor();
  check("turned off and on again, no second email the same day", JSON.stringify(await sent.allTextContents()) === JSON.stringify(lines), (await sent.allTextContents()).join(" | "));
}

async function shot(name, width, { dark = false, rtl = false, mask = [] } = {}) {
  await page.setViewportSize({ width, height: 900 });
  await page.evaluate(({ dark, rtl }) => {
    document.documentElement.classList.toggle("dark", dark);
    document.documentElement.dir = rtl ? "rtl" : "ltr";
  }, { dark, rtl });
  await sleep(600);
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
  check(`${name}: nothing runs off a ${width} px screen`, overflow <= 1, `${overflow} px`);
  await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true, mask });
}

try {
  await setUp();
  await alertsPage();
  await openForm("email-account");
  check("the empty form asks for what is missing", await (async () => { await page.getByTestId("email-save").click(); return page.getByTestId("email-server-error").isVisible(); })());
  await page.getByTestId("email-security").selectOption(security);
  await page.getByTestId("email-server").fill(server);
  await page.getByTestId("email-port").fill(port);
  await page.getByTestId("email-username").fill(username);
  await page.getByTestId("email-from_name").fill("Sifruno proof");
  await page.getByTestId("email-from_address").fill(username);
  await saveAccount(wrong);
  await openForm("email-account");
  check("the password field is empty once saved", (await page.getByTestId("email-password").inputValue()) === "");
  let test = await sendTest();
  check("a wrong password: the test says the sign-in was refused", test.delivered === "false" && /refused the sign-in/.test(test.text), test.text);
  await page.getByTestId("email-test-result").locator("summary").click();
  check("the server's reply is under Technical details", /535/.test(await page.getByTestId("email-test-result").innerText()));
  await shot("1440-test-refused", 1440);
  await openForm("recipients");
  await page.getByTestId("email-recipients").fill(recipient);
  await page.getByTestId("email-enabled").setChecked(true);
  await page.getByTestId("email-recipients-save").click();
  await page.getByTestId("email-sending").filter({ hasText: "On, to" }).waitFor();
  check("who gets alerts is saved", true);
  let line = await alertSent(false);
  check("an alert that could not be sent shows on the page", /not sent/.test(line) && /sign-in/.test(line), line);
  await shot("1440-alert-not-sent", 1440);
  // Another server name asks for the password again.
  await openForm("email-account");
  await page.getByTestId("email-server").fill("smtp.example.com");
  await page.getByTestId("email-save").click();
  check("another server name asks for the password again", /again/.test(await page.getByTestId("email-password-error").innerText()));
  await page.getByTestId("email-server").fill(server);
  await saveAccount(password);
  test = await sendTest();
  check("the right password: the test email is sent", test.delivered === "true", test.text);
  await savedMeanwhile();
  line = await alertSent(true);
  check("the alert is sent by email", /: sent\./.test(line), line);
  await shot("1280-sent", 1280);
  await shot("390-sent", 390);
  await shot("390-dark", 390, { dark: true });
  await shot("1280-dark-rtl", 1280, { dark: true, rtl: true });
  await shot("390-rtl", 390, { rtl: true });
  await answeredRequest(await emailedLink());
  await forgottenPassword();
  await cronEmails();
  await diskEmails();
  const all = (await Promise.all(answers)).join("\n") + (await page.content());
  if (unread.length) console.log(`  not read, the page had moved on: ${[...new Set(unread)].join(", ")}`);
  check("no answer and no page holds a mail password", !all.includes(password) && !all.includes(wrong));
  check("the page raised no error", errors.length === 0, errors.join("; "));
} catch (error) {
  check("the run finished", false, String(error).split("\n")[0]);
  await page.screenshot({ path: join(outDir, "failed.png"), fullPage: true, mask: [page.getByTestId("setup-link-value"), page.getByTestId("setup-message-text")] }).catch(() => {});
} finally {
  await browser.close();
}
process.exit(failed ? 1 : 0);
