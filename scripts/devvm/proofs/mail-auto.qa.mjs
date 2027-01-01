// Browser checks for a mailbox's automatic reply and spam settings, run by
// `proof.sh mail-auto` against a panel in the dev VM and the real mail server
// there. The panel makes a website first. The mail server starts as an older
// release set it up: the page says so, and the rest of it works. The
// installer's email steps run, and then a
// reply with dates is turned on and off and the spam settings are changed;
// each is read back after a reload, and compared with what the panel helper
// reads from the mail server. The page at 1440 and 390 px, dark and
// right-to-left. The admin's password and authenticator key exist only in
// this process.
//   node mail-auto.qa.mjs <origin> <key-file> <out-dir> <domain> <mailboxes-command> <upgrade-command> <shown-command> [chrome-executable]
// In the VM the mailboxes command turns email on for the website and makes its
// mailboxes, the upgrade command runs the installer's email steps, and the
// shown command prints what the mail server has for the mailbox info, as JSON.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, domain, mailboxes, upgrade, shownCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const key = readFileSync(keyFile, "utf8").trim();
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

const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}) });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));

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
  const secret = (await page.getByTestId("setup-secret").textContent()).replace(/\s+/g, "");
  await page.getByLabel("6-digit code from the app", { exact: true }).fill(totp(secret, Math.floor(Date.now() / 30000)));
  await page.getByRole("button", { name: "Create admin account", exact: true }).click();
  await page.getByTestId("signed-in-as").waitFor({ timeout: 180_000 });
}

// A part of the guest script, whose checks go into this output.
function inTheVM(what, command) {
  let said = "", ok = true;
  try { said = execFileSync("bash", ["-c", command], { stdio: ["ignore", "pipe", "pipe"] }).toString(); } catch (error) { ok = false; said = `${error.stdout ?? ""}${error.stderr ?? ""}`; }
  console.log(said.trim());
  check(what, ok);
}
let id = "";
// The panel shows the websites it made itself, so it makes one;
// mail-auto.guest.sh finish deletes it.
async function makeWebsite() {
  let { status, body } = await api("/api/v1/websites/php", { domain, php_version: "8.3", database: "none" });
  for (const since = Date.now(); body?.job && !["succeeded", "failed"].includes(body.job.state) && Date.now() - since < 15 * 60_000;) {
    await sleep(3000);
    ({ body } = await api(`/api/v1/websites/jobs/${body.job.id}`));
  }
  check("the panel makes a website", body?.job?.state === "succeeded", body?.job?.state ?? `answer ${status}`);
  id = (await api("/api/v1/websites/sites")).body.sites.find((site) => site.domain === domain).account_id;
  inTheVM("its email is turned on in the VM", mailboxes);
}

// The website's Email page, read anew.
async function emailPage() {
  await page.goto("about:blank");
  await page.goto(`${origin}/websites/sites/${id}/email`);
  await page.getByTestId("website-email").waitFor({ timeout: 120_000 });
  await box("info").waitFor();
}
const box = (name) => page.locator(`[data-testid=mailbox][data-name=${name}]`);
const replies = async (name) => (await box(name).getByTestId("mailbox-replies").allInnerTexts()).join(" | ");
async function open(name, what) {
  await box(name).getByTestId("mailbox-actions").click();
  await page.getByTestId(`open-${what}`).click();
  await page.getByTestId(what === "reply" ? "reply-on" : "spam-never").waitFor({ timeout: 60_000 });
}
async function save(what) {
  await page.getByTestId(`${what}-dialog-confirm`).click();
  await page.getByTestId(`${what}-dialog`).waitFor({ state: "detached", timeout: 90_000 });
  await page.getByTestId("email-notice").waitFor();
  return page.getByTestId("email-notice").innerText();
}
async function close(what) {
  await page.keyboard.press("Escape");
  await page.getByTestId(`${what}-dialog`).waitFor({ state: "detached" });
}
// What the mail server has, asked by the panel helper and not by the panel.
const shown = () => JSON.parse(execFileSync("bash", ["-c", shownCommand], { stdio: ["ignore", "pipe", "ignore"] }).toString());
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
// The panel's API with the page's own sign-in, as another person's page would.
const api = (path, body) => page.evaluate(async ({ path, body }) => {
  const ask = (url, more) => fetch(url, more).then(async (r) => ({ status: r.status, body: await r.json().catch(() => undefined) }));
  if (!body) return ask(path);
  const { body: session } = await ask("/api/v1/session");
  return ask(path, { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": session.csrf_token }, body: JSON.stringify(body) });
}, { path, body });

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
async function looks(name) {
  await shot(`390-${name}`, 390);
  await shot(`390-${name}-dark-rtl`, 390, { dark: true, rtl: true });
  await shot(`1440-${name}`, 1440);
}

async function olderInstallation() {
  await emailPage();
  const note = page.getByTestId("settings-off");
  await note.waitFor();
  check("an older installation: the page says that the installer must run again", /Run the installer again/.test(await note.innerText()), await note.innerText());
  await box("info").getByTestId("mailbox-actions").click();
  await page.getByRole("menuitem").first().waitFor();
  const items = await page.getByRole("menuitem").allInnerTexts();
  check("and a mailbox's menu has the rest without the two settings", items.length > 0 && await page.getByTestId("open-reply").count() === 0 && await page.getByTestId("open-spam").count() === 0, items.join(", "));
  await page.keyboard.press("Escape");
  await shot("1440-older", 1440);
  inTheVM("the installer's email steps ran in the VM", upgrade);
  await emailPage();
  check("after them the note is gone", await page.getByTestId("settings-off").count() === 0);
  const visitor = await browser.newContext();
  const answer = await visitor.request.get(`${origin}/api/v1/websites/sites/${id}/email/mailboxes/info/settings`);
  check("a visitor who is not signed in gets no settings", answer.status() === 401, `answer ${answer.status()}`);
  await visitor.close();
}

async function automaticReply() {
  await open("info", "reply");
  check("the reply is off at first", await page.getByTestId("reply-on").getAttribute("aria-checked") === "false");
  const hint = async () => page.getByTestId("reply-days-hint").innerText();
  const { body: now } = await api(`/api/v1/websites/sites/${id}/email/mailboxes/info/settings`);
  const day = (n) => new Date(Date.parse(`${now.today}T00:00:00Z`) + n * 86_400_000).toISOString().slice(0, 10);
  await page.getByTestId("reply-on").click();
  check("the form says whose days they are", (await hint()).includes(now.timezone), await hint());
  await page.getByTestId("reply-dialog-confirm").click();
  check("an empty reply asks for its subject and its text", await page.getByTestId("reply-subject-error").isVisible() && await page.getByTestId("reply-text-error").isVisible());
  const typed = { subject: `Away: "back" soon; غائب ${randomBytes(3).toString("hex")}`, text: "I am away.\n.\ntext:\n\"}] stop; \\ 中文\n\nAnna" };
  await page.getByTestId("reply-subject").fill(typed.subject);
  await page.getByTestId("reply-text").fill(typed.text);
  await page.getByTestId("reply-first").fill(day(3));
  await page.getByTestId("reply-last").fill(day(2));
  await page.getByTestId("reply-dialog-confirm").click();
  check("a last day before the first is refused beside the field", await page.getByTestId("reply-last-error").isVisible());
  await looks("reply-refused");
  await page.getByTestId("reply-first").fill(day(0));
  await page.getByTestId("reply-last").fill(day(7));
  const notice = await save("reply");
  check("saved, the page says until when it replies", /^info@.* replies automatically.* until /.test(notice), notice);
  // The list reads the mailboxes again after the notice; wait for that read.
  await box("info").getByTestId("mailbox-replies").waitFor({ timeout: 60_000 }).catch(() => {});
  check("and so does the list", /^Replies automatically until /.test(await replies("info")) && await replies("quiet") === "", await replies("info"));
  await looks("reply-on");
  const want = { on: true, subject: typed.subject, text: typed.text, first_day: day(0), last_day: day(7) };
  check("the mail server has what was typed", same(shown().reply, want), JSON.stringify(shown().reply));
  await emailPage();
  check("after a reload the list still says it", /^Replies automatically until /.test(await replies("info")), await replies("info"));
  await open("info", "reply");
  const read = { on: await page.getByTestId("reply-on").getAttribute("aria-checked") === "true", subject: await page.getByTestId("reply-subject").inputValue(), text: await page.getByTestId("reply-text").inputValue(), first_day: await page.getByTestId("reply-first").inputValue(), last_day: await page.getByTestId("reply-last").inputValue() };
  check("and the form has it all", same(read, want), JSON.stringify(read));

  // Somebody else changes the mailbox while this form is open.
  const path = `/api/v1/websites/sites/${id}/email/mailboxes`;
  const { body: seen } = await api(`${path}/info/settings`);
  const theirs = await api(`${path}/spam`, { expected_revision: seen.revision, expected_version: seen.version, name: "info", folder: "inbox", never: [], always: [] });
  check("another page changes the same mailbox", theirs.status === 200, `answer ${theirs.status}`);
  await page.getByTestId("reply-subject").fill("From an old form");
  await page.getByTestId("reply-dialog-confirm").click();
  const problem = page.getByTestId("reply-dialog-problem");
  await problem.waitFor({ timeout: 60_000 });
  check("a save from before that is refused and says why", /changed/i.test(await problem.innerText()), await problem.innerText());
  check("and the mail server has neither lost nor taken anything", shown().reply.subject === typed.subject && shown().spam.folder === "inbox");
  await shot("1440-reply-stale", 1440);
  await close("reply");

  await emailPage();
  await open("info", "reply");
  await page.getByTestId("reply-on").click();
  const off = await save("reply");
  check("turned off, the page says so", /no longer replies automatically/.test(off), off);
  await emailPage();
  check("and the list names no reply, also after a reload", await replies("info") === "", await replies("info"));
  check("nor does the mail server send one", shown().reply.on === false);
  return [typed.subject, "I am away."];
}

async function spamSettings() {
  await open("info", "spam");
  check("the form shows what another page chose", await page.getByTestId("spam-inbox").getAttribute("aria-checked") === "true");
  await page.getByTestId("spam-junk").click();
  const both = `partner@${domain}`;
  await page.getByTestId("spam-never").fill(both);
  await page.getByTestId("spam-always").fill(both);
  await page.getByTestId("spam-dialog-confirm").click();
  const wrong = page.getByTestId("spam-always-error");
  check("a sender on both lists is refused beside the field", await wrong.isVisible() && /both lists/.test(await wrong.innerText()));
  await page.getByTestId("spam-always").fill("not a sender!");
  await page.getByTestId("spam-dialog-confirm").click();
  check("so is what is no sender, and the sentence quotes it", await wrong.isVisible() && /^“not” is not a sender\. /.test(await wrong.innerText()), await wrong.innerText());
  await looks("spam-refused");
  await page.getByTestId("spam-never").fill(`Partner@Example.com\n@shop.example.org`);
  await page.getByTestId("spam-always").fill("ads.example.net");
  const notice = await save("spam");
  check("saved, the page says so", /Saved the spam settings of info@/.test(notice), notice);
  const have = shown().spam;
  check("the mail server has the folder and the two lists", have.folder === "junk" && same([...have.never].sort(), ["@shop.example.org", "partner@example.com"]) && same(have.always, ["@ads.example.net"]), JSON.stringify(have));
  await emailPage();
  await open("info", "spam");
  const never = (await page.getByTestId("spam-never").inputValue()).split("\n").sort(), always = await page.getByTestId("spam-always").inputValue();
  check("after a reload the form has them", await page.getByTestId("spam-junk").getAttribute("aria-checked") === "true" && same(never, ["@shop.example.org", "partner@example.com"]) && always === "@ads.example.net", `${never.join(", ")} | ${always}`);
  await looks("spam");
  await page.getByTestId("spam-never").fill("");
  await page.getByTestId("spam-always").fill("");
  await save("spam");
  check("emptied, the lists are empty on the mail server", same(shown().spam, { folder: "junk", never: [], always: [] }), JSON.stringify(shown().spam));
  return ["partner@example.com", "ads.example.net"];
}

try {
  await setUp();
  await makeWebsite();
  await olderInstallation();
  const typed = [...await automaticReply(), ...await spamSettings()];
  await page.goto(`${origin}/activity`);
  await page.getByText("Turned a mailbox's automatic reply on or off").first().waitFor();
  const { status, body } = await api("/api/v1/activity");
  const activity = JSON.stringify(body);
  check("Activity names both changes", status === 200 && ["set-website-mailbox-reply", "set-website-mailbox-spam"].every((operation) => body.items.some((e) => e.operation === operation)), `answer ${status}`);
  check("and nothing of what was typed", status === 200 && typed.every((words) => !activity.includes(JSON.stringify(words).slice(1, -1))));
  check("the page raised no error", errors.length === 0, errors.join("; "));
} catch (error) {
  check("the run finished", false, String(error).split("\n")[0]);
  await page.screenshot({ path: join(outDir, "failed.png"), fullPage: true }).catch(() => {});
} finally {
  await browser.close();
}
process.exit(failed ? 1 : 0);
