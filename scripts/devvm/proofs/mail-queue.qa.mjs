// Browser checks for the Mail queue page, run by `proof.sh mail-queue`
// against a panel in the dev VM and the real mail server there. First the
// queue is empty. The mailbox info then writes 60 letters to a domain whose
// mail server cannot be reached, and anna one there and one to a server that
// says to come back later. The page names info first and says why each letter
// waits; Try now delivers the one that is taken by then, and the others stay;
// Remove asks first and says how many. The page at 1440 and 390 px, dark and
// right-to-left. The admin's password and authenticator key and the API token
// exist only in this process.
//   node mail-queue.qa.mjs <origin> <key-file> <out-dir> <domain> <subject> <mailboxes-command> <send-command> <accept-command> <taken-command> [chrome-executable]
// The subject is the letters' own; no page and no answer may hold it. The
// commands run in the VM (mail-queue.guest.sh).
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, domain, subject, mailboxes, send, accept, taken, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const key = readFileSync(keyFile, "utf8").trim();
const adminPassword = `qa admin ${randomBytes(12).toString("hex")}`;
const MANY = 60, info = `info@${domain}`, anna = `anna@${domain}`;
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
  if (said.trim()) console.log(said.trim());
  check(what, ok);
  return said;
}
// The panel's API with the page's own sign-in.
const api = (path, body) => page.evaluate(async ({ path, body }) => {
  const ask = (url, more) => fetch(url, more).then(async (r) => ({ status: r.status, body: await r.json().catch(() => undefined) }));
  if (body === undefined) return ask(path);
  const { body: session } = await ask("/api/v1/session");
  return ask(path, { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": session.csrf_token }, body: JSON.stringify(body) });
}, { path, body });
let id = "";
// The Email page shows the websites the panel made itself, so it makes one;
// mail-queue.guest.sh finish deletes it.
async function makeWebsite() {
  let { status, body } = await api("/api/v1/websites/php", { domain, php_version: "8.3", database: "none" });
  for (const since = Date.now(); body?.job && !["succeeded", "failed"].includes(body.job.state) && Date.now() - since < 15 * 60_000;) {
    await sleep(3000);
    ({ body } = await api(`/api/v1/websites/jobs/${body.job.id}`));
  }
  check("the panel makes a website", body?.job?.state === "succeeded", body?.job?.state ?? `answer ${status}`);
  id = (await api("/api/v1/websites/sites")).body.sites.find((site) => site.domain === domain).account_id;
  inTheVM("it has email and two mailboxes", mailboxes);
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
async function looks(name) {
  await shot(`390-${name}`, 390);
  await shot(`390-${name}-dark-rtl`, 390, { dark: true, rtl: true });
  await shot(`1440-${name}`, 1440);
}

// The page, read anew. Other mail of this VM may wait too, so what is
// counted here is counted by sender.
async function queuePage(from) {
  await page.goto("about:blank");
  await page.goto(`${origin}/server/mail-queue${from ? `?from=${encodeURIComponent(from)}` : ""}`);
  await page.getByTestId("mail-queue-list").or(page.getByTestId("mail-queue-empty")).first().waitFor({ timeout: 120_000 });
}
const rows = page.getByTestId("mail-queue-message");
const row = (to) => rows.filter({ has: page.getByTestId("mail-queue-to").filter({ hasText: to }) });
const sender = (address) => page.getByTestId("mail-queue-sender").filter({ hasText: address });
const read = async (from) => (await api(`/api/v1/mail-queue${from ? `?sender=${encodeURIComponent(from)}` : ""}`)).body;
// until WHAT: the answer about a sender is as wanted within two minutes.
async function until(from, wanted) {
  let got;
  for (let i = 0; i < 40; i++) {
    got = await read(from);
    if (got && wanted(got)) break;
    await sleep(3000);
  }
  return got;
}
// What the page said about a removal, held to how many it was: a letter that
// was being tried at that moment stays, and the page says so. rest removes
// those, for as long as one is being tried.
const removed = (said, n) => {
  const done = Number(/^(\d+) messages? removed/.exec(said)?.[1] ?? 0);
  return done === n || done < n && said.includes(`${n - done} message`) && /being sent at that moment/.test(said);
};
async function rest(from) {
  let left = await read(from);
  for (let i = 0; i < 100 && left?.matching !== 0; i++) {
    if (left?.ids?.length) await api("/api/v1/mail-queue/remove", { ids: left.ids });
    await sleep(3000);
    left = await read(from);
  }
  return left;
}
const notice = () => page.getByTestId("mail-queue-notice").innerText();
const silent = async (what) => check(`${what} holds no subject`, !(await page.content()).includes(subject) && !JSON.stringify([await read(info), await read(anna)]).includes(subject));

async function empty() {
  await queuePage();
  const now = await read();
  check("before anything is sent the page is there, and the queue can be read", now?.available === true, JSON.stringify(now)?.slice(0, 200));
  if (now?.total === 0) {
    check("it says that nothing waits", await page.getByTestId("mail-queue-empty").isVisible());
    await looks("empty");
  }
}

async function filled() {
  inTheVM("the letters are sent in the VM", send);
  const first = await until(info, (q) => q.matching === MANY && q.messages.every((m) => m.attempts > 0));
  check(`all ${MANY} letters of info wait, each tried`, first?.matching === MANY && first.messages.every((m) => m.attempts > 0), `${first?.matching} wait`);
  await until(anna, (q) => q.matching === 2 && q.messages.every((m) => m.attempts > 0));
  await queuePage();
  check("who sends most is info, named as a mailbox of the website", (await page.getByTestId("mail-queue-sender").first().innerText()).includes(info) && (await sender(info).innerText()).includes(`Mailbox of ${domain}`), await page.getByTestId("mail-queue-sender").first().innerText());
  check("and it stands out", /Half of the queue or more is from this mailbox/.test(await sender(info).innerText()));
  check("anna does not", !/Half of the queue/.test(await sender(anna).innerText()));
  check("a page has 50 messages and there is a next one", await rows.count() === 50 && await page.getByTestId("mail-queue-next").isEnabled(), `${await rows.count()} rows`);
  await looks("filled");
  await silent("the page of the whole queue");

  await queuePage(anna);
  check("the page of one sender has hers alone", await rows.count() === 2, `${await rows.count()} rows`);
  const lost = await row("ben@unreachable.example.org").getByTestId("mail-queue-why").innerText();
  check("a server that cannot be reached is said so in words", /unreachable\.example\.org did not answer/.test(lost), lost);
  const later = row("carl@later.example.org");
  const words = await later.getByTestId("mail-queue-why").innerText();
  check("so is one that holds the letter back, without its code", /later\.example\.org/.test(words) && !/451|4\.7\.1/.test(words), words);
  await later.getByText("Technical details", { exact: true }).click();
  check("its own answer is under Technical details", /451 4\.7\.1 .*Come back later, says the proof/.test(await later.innerText()), await later.innerText());
  await shot("1440-one-sender", 1440);
  await later.getByTestId("mail-queue-email").click();
  await page.waitForURL(`**/websites/sites/${id}/email`);
  await page.getByTestId("website-email").waitFor({ timeout: 120_000 });
  check("Open Email leads to the website's Email page", await page.locator("[data-testid=mailbox][data-name=anna]").count() === 1);
}

async function tryNow() {
  inTheVM("the other server takes mail from now on", accept);
  await queuePage(anna);
  await row("carl@later.example.org").getByTestId("mail-queue-retry").click();
  await page.getByTestId("mail-queue-notice").waitFor({ timeout: 90_000 });
  check("Try now says that it is tried", /trying 1 message now/.test(await notice()), await notice());
  const left = await until(anna, (q) => q.matching === 1);
  check("the letter has left the queue", left?.matching === 1 && left.messages[0].to[0].address === "ben@unreachable.example.org", JSON.stringify(left?.ids));
  check("and the other server has it", /^carl@later\.example\.org$/m.test(inTheVM("what it took is read in the VM", taken)));
  const before = left.messages[0].attempts;
  await queuePage(anna);
  await row("ben@unreachable.example.org").getByTestId("mail-queue-retry").click();
  await page.getByTestId("mail-queue-notice").waitFor({ timeout: 90_000 });
  const again = await until(anna, (q) => q.messages[0]?.attempts > before);
  check("one that still cannot be delivered is tried once more and stays", again?.matching === 1 && again.messages[0].attempts > before, `${again?.messages[0]?.attempts} tries, ${before} before`);
}

async function refused() {
  const { body: made } = await api("/api/v1/session/tokens", { name: "Mail queue proof", expires_in_days: 1, scope: "admin" });
  const ids = (await read(anna)).ids;
  // No cookies: what a visitor and a program with a token have.
  for (const [who, headers, wanted] of [["a visitor who is not signed in", {}, 401], ["an API token with every right a token can have", { Authorization: `Bearer ${made?.token}` }, 403]]) {
    const call = async (path, body) => (await fetch(origin + path, { method: body ? "POST" : "GET", headers: { ...headers, Origin: origin, ...(body ? { "Content-Type": "application/json" } : {}) }, ...(body ? { body: JSON.stringify(body) } : {}) })).status;
    const got = [await call("/api/v1/mail-queue"), await call("/api/v1/mail-queue/retry", { ids }), await call("/api/v1/mail-queue/remove", { ids })];
    check(`${who} can neither read the queue nor change it`, Boolean(made?.token) && got.every((status) => status === wanted), got.join(", "));
  }
  for (const wrong of [["../x"], ["A"], [], Array(501).fill("a")]) {
    const { status } = await api("/api/v1/mail-queue/remove", { ids: wrong });
    check(`removing ${wrong.length === 1 ? `"${wrong[0]}"` : `${wrong.length} ids`} is refused`, status >= 400 && status < 500, `answer ${status}`);
  }
  check("and the letter still waits", (await read(anna)).matching === 1);
}

async function remove() {
  await queuePage(info);
  await page.getByTestId("mail-queue-tick-page").click();
  await page.getByTestId("mail-queue-tick-all").click();
  check("all of one sender's are ticked at once, also those of the next page", (await page.getByTestId("mail-queue-ticked").innerText()).startsWith(`${MANY} messages`));
  await page.getByTestId("mail-queue-remove-ticked").click();
  const dialog = page.getByTestId("mail-queue-confirm");
  await dialog.waitFor();
  const words = await dialog.innerText();
  check("Remove asks first: how many, and that nobody is told", words.includes(`Remove ${MANY} messages from the queue?`) && /senders are not told/i.test(words) && words.includes(info), words);
  await looks("remove");
  await page.getByTestId("mail-queue-cancel").click();
  await dialog.waitFor({ state: "detached" });
  check("Keep removes nothing", (await read(info)).matching === MANY);
  await page.getByTestId("mail-queue-remove-ticked").click();
  await page.getByTestId("mail-queue-confirm-remove").click();
  await dialog.waitFor({ state: "detached", timeout: 120_000 });
  check("removed, the page says how many", removed(await notice(), MANY), await notice());
  const left = await rest(info);
  check("the mail server has none of them any more", left?.matching === 0, `${left?.matching} wait`);
  check("anna's is still there", (await read(anna)).matching === 1);
  await queuePage(anna);
  await rows.first().getByTestId("mail-queue-remove").click();
  await page.getByTestId("mail-queue-confirm-remove").click();
  await dialog.waitFor({ state: "detached", timeout: 90_000 });
  check("one message is removed the same way", removed(await notice(), 1) && (await rest(anna))?.matching === 0, await notice());
}

try {
  await setUp();
  await makeWebsite();
  await empty();
  await filled();
  await tryNow();
  await refused();
  await remove();
  const { status, body } = await api("/api/v1/activity");
  check("Activity names both changes", status === 200 && ["retry-mail-queue", "remove-mail-queue"].every((operation) => body.items.some((e) => e.operation === operation)), `answer ${status}`);
  check("and holds no subject", status === 200 && !JSON.stringify(body).includes(subject));
  check("the page raised no error", errors.length === 0, errors.join("; "));
} catch (error) {
  check("the run finished", false, String(error).split("\n")[0]);
  await page.screenshot({ path: join(outDir, "failed.png"), fullPage: true }).catch(() => {});
} finally {
  await browser.close();
}
process.exit(failed ? 1 : 0);
