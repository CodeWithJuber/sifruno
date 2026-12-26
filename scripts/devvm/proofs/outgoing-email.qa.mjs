// Browser checks for outgoing email and alerts by email, run by
// `proof.sh outgoing-email` against a panel in the dev VM and a mail server
// there. A wrong password is refused and said so, for the test and for an
// alert; the right one sends both. The page at 1440, 1280 and 390 px, dark
// and right-to-left. The admin's password and authenticator key exist only in
// this process; the mail password is read from a file and never printed.
//   node outgoing-email.qa.mjs <origin> <key-file> <out-dir> <mail-server> <port> <starttls|tls>
//       <username> <password-file> <recipient> <restart-command> [chrome-executable]
// The restart command restarts the panel, whose checks run 30 seconds after
// it starts, so the proof does not wait 5 minutes for an alert. Something
// must need attention on the server, or no alert is sent.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, server, port, security, username, passwordFile, recipient, restart, chrome] = process.argv.slice(2);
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
page.on("response", (r) => { if (r.url().includes("/api/")) answers.push(r.text().catch(() => "")); });

let adminSecret = "";
let usedStep = 0;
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
  adminSecret = (await page.getByTestId("setup-secret").innerText()).replace(/\s+/g, "");
  usedStep = stepNow();
  await page.getByLabel("6-digit code from the app", { exact: true }).fill(totp(adminSecret, usedStep));
  await page.getByRole("button", { name: "Create admin account", exact: true }).click();
  await page.getByTestId("signed-in-as").waitFor({ timeout: 180_000 });
}
// Opens the Alerts section, signing in again when a restart ended the session.
async function alertsPage() {
  // A second goto to the same address would change only the hash, and read
  // nothing again.
  await page.goto("about:blank");
  await page.goto(`${origin}/settings#alerts`);
  const section = page.getByTestId("email-recipients-form");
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
  await page.getByTestId("email-account").waitFor();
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
  await page.getByTestId("email-from_name").fill("My change");
  await page.getByTestId("email-recipients").fill(mine);
  await page.getByTestId("alerts-enabled").click();
  const other = await context.newPage();
  await other.goto(`${origin}/settings#alerts`);
  await other.getByTestId("email-from_name").fill(theirs);
  await other.getByTestId("email-save").click();
  await other.getByTestId("email-account-status").filter({ hasText: "Saved" }).waitFor();
  await other.getByTestId("alerts-webhook-input").fill("https://hooks.example.com/proof");
  await other.getByTestId("alerts-save").click();
  await other.getByTestId("alerts-status").filter({ hasText: "Saved" }).waitFor();
  await other.close();
  const read = page.waitForResponse((r) => r.url().endsWith("/api/v1/outgoing-email") && r.request().method() === "GET");
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await read;
  await sleep(500);
  await page.getByTestId("email-save").click();
  const problem = page.getByTestId("email-save-problem");
  await problem.waitFor();
  check("a save made from older settings is refused after a refresh", /Someone saved these settings/.test(await problem.innerText()), await problem.innerText());
  await problem.getByRole("button", { name: "Load what is saved now" }).click();
  await page.waitForFunction((v) => document.querySelector("[data-testid=email-from_name]").value === v, theirs);
  check("loading what is saved shows the other admin's save", await problem.count() === 0);
  check("and keeps the other form's changes", (await page.getByTestId("email-recipients").inputValue()) === mine);
  await page.getByTestId("email-recipients").fill(recipient);
  await page.getByTestId("alerts-save").click();
  const webhook = page.getByTestId("alerts-save-problem");
  await webhook.waitFor();
  check("nor does the webhook's form replace the other admin's save", /Someone saved/.test(await webhook.innerText()), await webhook.innerText());
  await page.getByTestId("alerts-load-saved").click();
  await webhook.waitFor({ state: "detached" });
}
async function shot(name, width, { dark = false, rtl = false } = {}) {
  await page.setViewportSize({ width, height: 900 });
  await page.evaluate(({ dark, rtl }) => {
    document.documentElement.classList.toggle("dark", dark);
    document.documentElement.dir = rtl ? "rtl" : "ltr";
  }, { dark, rtl });
  await sleep(600);
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
  check(`${name}: nothing runs off a ${width} px screen`, overflow <= 1, `${overflow} px`);
  await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true });
}

try {
  await setUp();
  await alertsPage();
  check("the empty form asks for what is missing", await (async () => { await page.getByTestId("email-save").click(); return page.getByTestId("email-server-error").isVisible(); })());
  await page.getByTestId("email-security").selectOption(security);
  await page.getByTestId("email-server").fill(server);
  await page.getByTestId("email-port").fill(port);
  await page.getByTestId("email-username").fill(username);
  await page.getByTestId("email-from_name").fill("Sifruno proof");
  await page.getByTestId("email-from_address").fill(username);
  await saveAccount(wrong);
  check("the password field is empty once saved", (await page.getByTestId("email-password").inputValue()) === "");
  let test = await sendTest();
  check("a wrong password: the test says the sign-in was refused", test.delivered === "false" && /refused the sign-in/.test(test.text), test.text);
  await page.getByTestId("email-test-result").locator("summary").click();
  check("the server's reply is under Technical details", /535/.test(await page.getByTestId("email-test-result").innerText()));
  await shot("1440-test-refused", 1440);
  await page.getByTestId("email-recipients").fill(recipient);
  await page.getByTestId("email-enabled").click();
  await page.getByTestId("email-recipients-save").click();
  await page.getByTestId("email-sending").filter({ hasText: "are on" }).waitFor();
  check("who gets alerts is saved", true);
  let line = await alertSent(false);
  check("an alert that could not be sent shows on the page", /not sent/.test(line) && /sign-in/.test(line), line);
  await shot("1440-alert-not-sent", 1440);
  // Another server name asks for the password again.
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
  const all = (await Promise.all(answers)).join("\n") + (await page.content());
  check("no answer and no page holds a mail password", !all.includes(password) && !all.includes(wrong));
  check("the page raised no error", errors.length === 0, errors.join("; "));
} catch (error) {
  check("the run finished", false, String(error).split("\n")[0]);
  await page.screenshot({ path: join(outDir, "failed.png"), fullPage: true }).catch(() => {});
} finally {
  await browser.close();
}
process.exit(failed ? 1 : 0);
