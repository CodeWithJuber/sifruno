// Several admins, in two browsers at once, run by `proof.sh admins` against a
// panel with throwaway state. It reads that state's access key for the first
// admin and prints no key, link, password, code or token; pictures cover the
// setup link. The panel serves https for its --panel-host name with a
// certificate of a throwaway authority that the panel's process trusts, so
// passkeys work there; Chromium accepts that one key only.
//   node admins.qa.mjs <http-origin> <https-origin> <certificate-spki>
//     <access-key-file> <out-dir> <reset-command> <never-stored-file> [chrome-executable]
// reset-command NAME runs `panelctl admin reset --username NAME` on the server.
// never-stored-file is written (0600) with this run's passwords, setup links'
// secrets and API token, one a line, for admins.guest.sh to look for in what
// the panel stored and logged.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [http, https, spki, keyFile, outDir, resetCommand, neverStoredFile, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const step = (title) => console.log(`\n## ${title}`);
const errors = [];
const secretWords = []; // Not to be seen anywhere.
const neverStored = []; // Of those, what the server must not keep either (it keeps authenticator secrets).
const keepOut = (word) => { secretWords.push(word); neverStored.push(word); };
// The one request whose answer this script loses on purpose (step 7).
const lostAnswer = "/api/v1/session/admins/noor/add";

// ---- An admin's authenticator app (RFC 6238, the panel's parameters) ----------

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
// A code works once. The panel takes the next 30 seconds' code too, so one
// more change does not always wait.
const lastStep = new Map();
async function code(secret) {
  // Two seconds late: the VM's clock can be a little behind this one, and the
  // panel refuses a code that is further ahead of its own clock.
  const now = () => Math.floor((Date.now() - 2000) / 30000);
  const next = Math.max(now(), (lastStep.get(secret) ?? 0) + 1);
  while (next > now() + 1) await new Promise((resolve) => setTimeout(resolve, 500));
  lastStep.set(secret, next);
  return hotp(secret, next);
}
// Sign-ins and confirmations share one limit per login: five tries, then one
// a minute, whether they work or not. A person is slower than this script.
const tries = new Map();
async function turn(name) {
  const now = Date.now();
  const last = tries.get(name) ?? { left: 5, at: now };
  let left = Math.min(5, last.left + (now - last.at) / 60000);
  if (left < 1) { await new Promise((resolve) => setTimeout(resolve, (1 - left) * 60000 + 1000)); left = 1; }
  tries.set(name, { left: left - 1, at: Date.now() });
}
const newPassword = () => { const p = `proof ${randomBytes(12).toString("hex")}`; keepOut(p); return p; };

// ---- The panel without a browser ---------------------------------------------

class Client {
  constructor(token) { this.token = token; this.cookie = ""; this.csrf = ""; }
  async call(method, path, body) {
    const response = await fetch(http + path, { method, headers: { Origin: http, "Content-Type": "application/json", ...(this.token ? { Authorization: `Bearer ${this.token}` } : {}), ...(this.cookie ? { Cookie: this.cookie, "X-CSRF-Token": this.csrf } : {}) },
      body: method === "GET" ? undefined : JSON.stringify(body ?? {}) });
    const cookie = response.headers.get("set-cookie");
    if (cookie) this.cookie = cookie.split(";")[0];
    const value = await response.json().catch(() => ({}));
    if (value?.csrf_token) this.csrf = value.csrf_token;
    return { status: response.status, value };
  }
}

// ---- Browsers -------------------------------------------------------------------

const host = new URL(https).hostname;
const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", `--host-resolver-rules=MAP ${host} 127.0.0.1`, `--ignore-certificate-errors-spki-list=${spki}`] });
async function open(name, viewport = { width: 1280, height: 900 }) {
  const context = await browser.newContext({ viewport, permissions: ["clipboard-read", "clipboard-write"] });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  // This panel runs without the account service: the pages that read
  // websites get 503, which the shell's own proofs cover.
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503)\b/.test(m.text()) && !m.location().url.endsWith(lostAnswer)) errors.push(`${name}: ${m.text()}`); });
  return { name, context, page };
}
async function signIn({ page }, admin) {
  await page.goto(`${https}/security/admins`);
  await page.getByTestId("admin-sign-in").waitFor();
  await page.getByLabel("Username", { exact: true }).fill(admin.name);
  await page.getByLabel("Password", { exact: true }).fill(admin.password);
  await turn(admin.name);
  await page.getByLabel("6-digit code", { exact: true }).fill(await code(admin.secret));
  const answer = page.waitForResponse((r) => r.url().endsWith("/api/v1/session/login"));
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  return (await answer).status();
}
const row = (page, name) => page.locator(`[data-testid="admin-row"][data-name="${name}"]`);
// One of an admin's other actions, in the "…" menu of its row.
const choose = async (page, name, action) => {
  await row(page, name).getByTestId("admin-actions").click();
  await page.getByTestId(action).click();
};
const setupOf = async (page, name) => await row(page, name).count() ? row(page, name).getAttribute("data-setup") : "none";
async function confirm(page, admin, password = admin.password) {
  await turn(admin.name);
  await page.getByTestId("admin-confirm-password").fill(password);
  await page.getByTestId("admin-confirm-code").fill(await code(admin.secret));
}
// Sends the open dialog and gives the server's answer.
async function send(page) {
  const answer = page.waitForResponse((r) => r.request().method() === "POST" && r.url().includes("/api/v1/session/admins/"));
  await page.getByTestId("admin-submit").click();
  return (await answer).status();
}
// The link on screen, read, then the dialog closed.
async function takeLink(page) {
  const field = page.getByTestId("admin-link-value");
  await field.waitFor();
  const link = await field.inputValue();
  keepOut(link.split("#")[1]);
  await page.getByTestId("admin-link-done").click();
  await page.getByTestId("admin-dialog").waitFor({ state: "detached" });
  return link;
}
async function add(page, me, name) {
  await page.getByTestId("admin-add").click();
  await page.getByTestId("admin-username").fill(name);
  await confirm(page, me);
  const status = await send(page);
  if (status !== 200) throw new Error(`adding ${name}: ${status}`);
  return takeLink(page);
}
async function setUp({ page }, link, name) {
  await page.goto("about:blank");
  await page.goto(link);
  const secret = (await page.getByTestId("customer-setup-secret").textContent()).replace(/\s+/g, "");
  secretWords.push(secret);
  const admin = { name, password: newPassword(), secret };
  await page.getByLabel("Password", { exact: true }).fill(admin.password);
  await page.getByTestId("customer-setup-code").fill(await code(admin.secret));
  await page.getByTestId("customer-setup-submit").click();
  await page.getByTestId("signed-in-as").waitFor();
  return admin;
}
// Opens a link that must not work, and gives the server's answer.
async function tryLink(page, link) {
  await page.goto("about:blank");
  const answer = page.waitForResponse((r) => r.url().endsWith("/api/v1/session/customer-setup/begin"));
  await page.goto(link);
  const status = (await answer).status();
  await page.getByTestId("customer-setup-problem").waitFor();
  return status;
}
const beginByAPI = async (link) => (await new Client().call("POST", "/api/v1/session/customer-setup/begin", { token: link.split("#")[1] })).status;
const signedInAs = async (page) => (await page.getByTestId("signed-in-as").innerText()).trim();
const alive = (page) => page.evaluate(async () => (await (await fetch("/api/v1/session")).json()).authenticated);

// Every screen in light and dark, left to right and right to left, at a
// desktop's and a phone's width: nothing runs out at the side.
async function shoot(page, name, masks = []) {
  const wide = [];
  for (const [width, height] of [[1280, 900], [390, 844]]) for (const theme of ["light", "dark"]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(([dark, dir]) => { document.documentElement.classList.toggle("dark", dark); document.documentElement.dir = dir; }, [theme === "dark", dir]);
    await page.waitForTimeout(250);
    const label = `${width}-${theme}-${dir}-${name}`;
    const out = await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('[role="dialog"]')].some((e) => e.scrollWidth > e.clientWidth + 1));
    if (out) wide.push(label);
    if ((theme === "light") === (dir === "ltr")) await page.screenshot({ path: join(outDir, `${label}.png`), mask: masks });
  }
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  check(`${name}: nothing runs out at the side at 1280 and 390 px, light and dark, both directions`, wide.length === 0, wide.join(", "));
}

try {
  step("1. One admin, and what the page says before another is added");
  const key = new Client();
  check("the access key signs in on the server", (await key.call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const asha = { name: "asha", password: newPassword(), secret: (await key.call("POST", "/api/v1/session/setup/totp", { username: "asha" })).value.secret };
  check("the first admin is set up", (await key.call("POST", "/api/v1/session/setup/admin", { username: "asha", password: asha.password, totp_code: await code(asha.secret) })).status < 300);
  check("the access key's session is asked for an admin's own sign-in instead", (await key.call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200
    && (await key.call("POST", "/api/v1/session/admins/ravi/add", { current_password: asha.password, totp_code: "000000" })).value.error === "admin_sign_in_required");
  const k = await open("the access key's browser");
  const [cookieName, ...cookieValue] = key.cookie.split("=");
  await k.context.addCookies([{ name: cookieName, value: cookieValue.join("="), url: http }]);
  await k.page.goto(`${http}/security/admins`);
  await k.page.getByTestId("admins-key-session").waitFor();
  await k.page.getByTestId("admins-list").waitFor();
  check("its page lists the admins, says to sign in with a username, and has no button that changes one", await k.page.getByTestId("admin-add").count() + await k.page.getByTestId("admin-actions").count() + await k.page.getByTestId("admin-reset").count() === 0);
  await k.page.screenshot({ path: join(outDir, "1280-light-ltr-access-key.png") });
  await k.context.close();
  const a = await open("asha's browser");
  check("asha signs in", await signIn(a, asha) === 200);
  await a.page.getByTestId("admins-list").waitFor();
  const about = await a.page.getByTestId("admins").innerText();
  check("the page says under its name that an admin can do everything on this server", await a.page.getByText("Who can do everything on this server.", { exact: true }).isVisible());
  check("it says what being the only admin means", /only admin who can sign in/.test(about));
  check("asha is marked You, with no button to remove or reset itself", await row(a.page, "asha").getByTestId("admin-you").count() === 1 && await a.page.getByTestId("admin-actions").count() === 0);
  await shoot(a.page, "one-admin");
  const made = await a.page.evaluate(async () => { const s = await (await fetch("/api/v1/session")).json(); return (await fetch("/api/v1/session/tokens", { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": s.csrf_token }, body: JSON.stringify({ name: "Billing", expires_in_days: 7, scope: "admin" }) })).json(); });
  keepOut(made.token);
  const token = new Client(made.token);
  const byToken = [(await token.call("GET", "/api/v1/session/admins")).status, (await token.call("POST", "/api/v1/session/admins/ravi/add")).status];
  check("an API token with full admin access can neither list nor add admins", byToken.every((s) => s === 401 || s === 403), byToken.join(","));

  step("2. Adding an admin");
  await a.page.getByTestId("admin-add").click();
  await a.page.getByTestId("admin-submit").click();
  check("an empty username is said at its field, which takes focus", await a.page.getByTestId("admin-username-error").isVisible() && await a.page.evaluate(() => document.activeElement?.id === "admin-username"));
  await a.page.getByTestId("admin-username").fill("asha");
  await a.page.getByTestId("admin-submit").click();
  check("a name that is an admin's already is said at the field", /already has this username/.test(await a.page.getByTestId("admin-username-error").innerText()));
  await a.page.getByTestId("admin-username").fill("ravi");
  await shoot(a.page, "add-dialog");
  check("the form says what another admin can do, and that they can remove you", /everything on this server, as you can: every website, customer, backup and setting\. They can also remove you\./.test(await a.page.getByTestId("admin-dialog").innerText()));
  await confirm(a.page, asha, "not the password at all");
  check("a wrong password is refused, and the dialog stays with what to do", await send(a.page) === 422 && /not added/.test(await a.page.getByTestId("admin-problem").innerText()) && /your own password and the newest code/.test(await a.page.getByTestId("admin-problem").innerText()));
  await confirm(a.page, asha);
  check("with asha's own password and code, ravi is added", await send(a.page) === 200);
  await a.page.getByTestId("admin-link-value").waitFor();
  await a.page.getByTestId("admin-link-copy").click();
  await a.page.getByText("Copied", { exact: true }).waitFor();
  const shown = await a.page.getByTestId("admin-link-value").inputValue();
  check("the copied link is the one shown, at the panel's name", shown === await a.page.evaluate(() => navigator.clipboard.readText()) && shown.startsWith(`${https}/setup#`));
  await shoot(a.page, "link", [a.page.getByTestId("admin-link-value")]);
  const first = await takeLink(a.page);
  check("the list shows ravi waiting, and the link is nowhere on the page", await setupOf(a.page, "ravi") === "pending" && !(await a.page.content()).includes(first.split("#")[1]));
  await choose(a.page, "ravi", "admin-new-link");
  await confirm(a.page, asha);
  check("a new link is made for an admin who has not set up", await send(a.page) === 200);
  const second = await takeLink(a.page);

  step("3. The second admin, in its own browser");
  const b = await open("ravi's browser");
  await b.page.goto(first);
  await b.page.getByTestId("customer-setup-problem").waitFor();
  check("the replaced link is refused and says who makes a new one", /another admin/.test(await b.page.getByTestId("customer-setup-problem").innerText()));
  await b.page.screenshot({ path: join(outDir, "1280-light-ltr-old-link.png") });
  let ravi = await setUp(b, second, "ravi");
  check("the link signs ravi in as an admin, on Home and not a customer's welcome", /Signed in as\s+ravi/.test(await signedInAs(b.page)) && new URL(b.page.url()).pathname === "/");
  await b.page.goto(`${https}/security/admins`);
  await b.page.getByTestId("admins-list").waitFor();
  check("ravi sees both, and can act on asha only", await setupOf(b.page, "asha") === "done" && await row(b.page, "ravi").getByTestId("admin-actions").count() === 0 && await row(b.page, "asha").getByTestId("admin-actions").count() === 1);
  await b.page.goto(`${https}/security`);
  await b.page.getByTestId("access-other-row").first().waitFor();
  const rows = await b.page.getByTestId("access-other-row").allInnerTexts();
  check("Security names whose session each one is", rows.some((r) => /asha/.test(r)) && /ravi/.test(await b.page.getByTestId("access-current-row").innerText()), rows.join(" | "));
  await b.page.getByTestId("access-revoke-others").click();
  check("signing out the others says that it reaches asha", /also the other admins: asha/.test(await b.page.getByTestId("access-confirm").innerText()));
  await shoot(b.page, "sessions");
  await b.page.keyboard.press("Escape");

  step("4. Both remove each other at the same moment");
  // Each has added somebody and kept the setup link, half used.
  await a.page.goto(`${https}/security/admins`);
  await b.page.goto(`${https}/security/admins`);
  const kept = { asha: await add(a.page, asha, "tara"), ravi: await add(b.page, ravi, "temp") };
  check("each adds an admin and keeps a setup link that works", await beginByAPI(kept.asha) === 200 && await beginByAPI(kept.ravi) === 200);
  for (const [me, other] of [[a, "ravi"], [b, "asha"]]) {
    await me.page.goto(`${https}/security/admins`);
    await choose(me.page, other, "admin-remove");
    await me.page.getByTestId("admin-remove-tokens").getByText("Billing").waitFor();
  }
  const stays = await a.page.getByTestId("admin-remove-stays").innerText();
  check("the dialog says API tokens stay, names them, and that nobody recorded who made one", /API tokens belong to the panel/.test(stays) && /does not record who made one/.test(stays) && /Billing/.test(stays));
  const ends = await a.page.getByTestId("admin-links-end").innerText();
  check("it names the admins whose setup links end too", /setup links stop working too\. Make a new one for each you still want: tara, temp$/.test(ends.trim()), ends);
  await shoot(a.page, "remove-dialog");
  await confirm(a.page, asha);
  await confirm(b.page, ravi);
  const statuses = await Promise.all([send(a.page), send(b.page)]);
  check("exactly one of the two is done", statuses.filter((s) => s === 200).length === 1, statuses.join(","));
  const asWon = statuses[0] === 200;
  const [winner, loser] = asWon ? [a, b] : [b, a];
  const [won, lost] = asWon ? [asha, ravi] : [ravi, asha];
  // Refused in the middle of its change, or (401) its session had ended before
  // the request arrived, and then the page may be the sign-in form already.
  const refusal = asWon ? statuses[1] : statuses[0];
  console.log(`      ${won.name} was first; ${lost.name} got ${refusal}`);
  await loser.page.getByTestId("admin-problem").or(loser.page.getByTestId("admin-sign-in")).first().waitFor();
  await loser.page.screenshot({ path: join(outDir, "1280-light-ltr-removed-meanwhile.png") });
  check("the removed admin's browser is signed out at once, the other's is not", await alive(loser.page) === false && await alive(winner.page) === true);
  check("the setup link it kept does not open", await tryLink(loser.page, kept[lost.name]) === 404);
  await loser.page.screenshot({ path: join(outDir, "1280-light-ltr-kept-link.png") });
  await loser.page.goto(`${https}/security/admins`);
  await loser.page.getByTestId("admin-sign-in").waitFor();
  check("its password and a right code do not sign in any more", await signIn(loser, lost) === 401);
  await winner.page.getByTestId("admins-notice").waitFor();
  await winner.page.locator('[data-testid="admin-row"][data-name="temp"][data-setup="expired"]').waitFor();
  check("the one who stays is the only admin who can sign in; the two who wait need a new link", await winner.page.getByTestId("admin-row").count() === 3 && await setupOf(winner.page, won.name) === "done" && await setupOf(winner.page, "tara") === "expired");
  check("the API token still works", (await token.call("GET", "/api/v1/activity")).status !== 401);

  step("5. Resetting another admin's sign-in");
  let back = await setUp(loser, await add(winner.page, won, lost.name), lost.name);
  await loser.page.goto(`${https}/security/admins`);
  await choose(loser.page, "temp", "admin-new-link");
  await confirm(loser.page, back);
  check("the other admin makes a new link for one whose link ended", await send(loser.page) === 200);
  const keptAgain = await takeLink(loser.page);
  check("and that one works", await setupOf(loser.page, "temp") === "pending" && await beginByAPI(keptAgain) === 200);
  await winner.page.goto(`${https}/security/admins`);
  await choose(winner.page, back.name, "admin-reset");
  check("the reset names the one whose setup link ends too, not one that had ended", /for each you still want: temp$/.test((await winner.page.getByTestId("admin-links-end").innerText()).trim()));
  await shoot(winner.page, "reset-dialog");
  await confirm(winner.page, won);
  check("the reset answers with a link", await send(winner.page) === 200);
  const after = await takeLink(winner.page);
  check("the other admin's open browser is signed out", await alive(loser.page) === false);
  check("the setup link it kept does not open", await tryLink(loser.page, keptAgain) === 404 && await setupOf(winner.page, "temp") === "expired");
  check("its old password and code are refused", await signIn(loser, back) === 401);
  back = await setUp(loser, after, back.name);
  check("the link sets it up again", await alive(loser.page) === true);

  step("6. Confirming with a passkey");
  const cdp = await winner.context.newCDPSession(winner.page);
  await cdp.send("WebAuthn.enable");
  await cdp.send("WebAuthn.addVirtualAuthenticator", { options: { protocol: "ctap2", transport: "internal", hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });
  await winner.page.goto(`${https}/account`);
  await winner.page.getByTestId("open-add-passkey").click();
  await winner.page.getByTestId("passkey-name").fill("Proof laptop");
  await winner.page.getByTestId("passkey-password").fill(won.password);
  await turn(won.name);
  await winner.page.getByTestId("passkey-code").fill(await code(won.secret));
  const added = winner.page.waitForResponse((r) => /\/session\/passkeys/.test(r.url()) && r.request().method() === "POST" && !/begin/.test(r.url()));
  await winner.page.getByTestId("add-passkey").click();
  check("the admin adds a passkey to its own login", (await added).status() < 300);
  await winner.page.goto(`${https}/security/admins`);
  await winner.page.getByTestId("admins-list").waitFor();
  await winner.page.getByTestId("admin-add").click();
  await winner.page.getByTestId("admin-username").fill("meera");
  await winner.page.getByTestId("admin-confirm-passkey").waitFor();
  await shoot(winner.page, "add-dialog-passkey");
  await turn(won.name);
  const sent = winner.page.waitForRequest((r) => r.url().endsWith("/session/admins/meera/add"));
  await winner.page.getByTestId("admin-confirm-passkey").click();
  const body = JSON.parse((await sent).postData());
  await takeLink(winner.page);
  check("a third admin is added with the passkey alone: no password or code was sent", await setupOf(winner.page, "meera") === "pending" && Object.keys(body).sort().join() === "ceremony,credential");
  await shoot(winner.page, "all-admins");

  step("7. An answer that never arrives, and an admin who has not set up");
  await cdp.send("Fetch.enable", { patterns: [{ urlPattern: `*${lostAnswer}`, requestStage: "Response" }] });
  // The panel has made the change by now; its answer is lost on the way.
  cdp.once("Fetch.requestPaused", ({ requestId }) => { void cdp.send("Fetch.failRequest", { requestId, errorReason: "ConnectionReset" }); });
  await winner.page.getByTestId("admin-add").click();
  await winner.page.getByTestId("admin-username").fill("noor");
  await turn(won.name);
  await winner.page.getByTestId("admin-confirm-passkey").click();
  await winner.page.getByTestId("admin-problem").waitFor();
  const unknown = await winner.page.getByTestId("admin-problem").innerText();
  check("the dialog says that it is not known, and how to find out", /not known whether the change was made/.test(unknown) && /If noor is on the list, make a new setup link/.test(unknown));
  await winner.page.screenshot({ path: join(outDir, "1280-light-ltr-not-known.png") });
  await cdp.send("Fetch.disable");
  await winner.page.getByTestId("admin-cancel").click();
  await row(winner.page, "noor").waitFor();
  check("closing it reads the list again: noor is there, waiting", await setupOf(winner.page, "noor") === "pending");
  await choose(winner.page, "noor", "admin-remove");
  check("removing one who has not set up says what ends", /Their setup link stops working/.test(await winner.page.getByTestId("admin-dialog").innerText()) && /for each you still want: meera$/.test((await winner.page.getByTestId("admin-links-end").innerText()).trim()));
  await turn(won.name);
  await winner.page.getByTestId("admin-confirm-passkey").click();
  await row(winner.page, "noor").waitFor({ state: "detached" });
  check("noor is removed, confirmed with the passkey", /noor was removed/.test(await winner.page.getByTestId("admins-notice").innerText()));

  await choose(winner.page, "meera", "admin-new-link");
  await turn(won.name);
  await winner.page.getByTestId("admin-confirm-passkey").click();
  const third = await takeLink(winner.page);

  step("8. The recovery on the server, with several admins");
  let said = "";
  try { said = execFileSync(resetCommand, [won.name], { encoding: "utf8" }); } catch (e) { said = `${e.stdout ?? ""}${e.stderr ?? ""}`; }
  const link = /https:\/\/\S+\/setup#[A-Za-z0-9_-]{43}/.exec(said)?.[0];
  if (link) keepOut(link.split("#")[1]);
  check("panelctl admin reset gives a link for the admin it names", Boolean(link));
  check("that admin is signed out, the other is not", await alive(winner.page) === false && await alive(loser.page) === true);
  await loser.page.goto(`${https}/security/admins`);
  await loser.page.getByTestId("admins-list").waitFor();
  check("the other admin sees that one waiting, and the link of the third has ended", await setupOf(loser.page, won.name) === "pending" && await setupOf(loser.page, "meera") === "expired" && await beginByAPI(third) === 404);
  await setUp(winner, link, won.name);
  check("the link brings that admin back", await alive(winner.page) === true);

  step("9. Activity says who did it to whom");
  await loser.page.goto(`${https}/activity`);
  await loser.page.getByText("Removed an admin").first().waitFor();
  await shoot(loser.page, "activity");
  const items = (await loser.page.evaluate(async () => (await fetch("/api/v1/activity?limit=200")).json())).items;
  const of = (operation, status = 200) => items.filter((i) => i.operation === operation && i.status === status).map((i) => `${i.admin || (i.access_key ? "access key" : "")}>${i.ids.username}`);
  for (const i of [...items].reverse().filter((i) => /admin/.test(i.operation))) console.log(`      ${i.operation}: ${i.access_key ? "access key" : i.admin} about ${i.ids.username ?? ""} (${i.status})`);
  check("adding, the new link, the reset and the removal name both", of("operator-add-admin").includes("asha>ravi") && of("operator-admin-setup-link").includes("asha>ravi") && of("operator-reset-other-admin").includes(`${won.name}>${lost.name}`) && of("operator-remove-admin").includes(`${won.name}>${lost.name}`) && of("operator-remove-admin").length === 2);
  check("a refused try is there too", of("operator-add-admin", 422).includes("asha>ravi"));
  // A request whose session had ended has nobody to name, so Activity has no line for it.
  if (refusal === 401) console.log("      the refused removal came after its session ended: nobody to name in Activity");
  else check("so is the refused removal", of("operator-remove-admin", refusal).includes(`${lost.name}>${won.name}`));
  check("the reset on the server is the access key's", of("operator-reset-admin-sign-in").includes(`access key>${won.name}`));
  check("Activity holds no link, password or token", !secretWords.some((word) => JSON.stringify(items).includes(word)));

  step("10. Activity says who signed in, how and from where");
  check("the changes have no sign-in among them", !items.some((i) => /login|setup-finish/.test(i.operation) || i.address));
  await loser.page.getByTestId("activity-tab-sign-ins").click();
  const list = loser.page.getByTestId("activity-sign-ins");
  await list.getByTestId("activity-entry").first().waitFor();
  await shoot(loser.page, "sign-ins");
  const signIns = (await loser.page.evaluate(async () => (await fetch("/api/v1/activity?limit=200&sign_ins=true")).json())).items;
  for (const i of [...signIns].reverse()) console.log(`      ${i.access_key ? "access key" : i.admin}: ${i.operation} from ${i.address}, ${i.count} time(s)`);
  const signedIn = (name, operation) => signIns.some((i) => i.admin === name && i.operation === operation && i.status === 200);
  check("the access key's sign-in names nobody", signIns.some((i) => i.access_key && i.admin === "" && i.operation === "operator-login"));
  check("a password and a code name the admin", signedIn("asha", "operator-login"));
  check("so does a setup link", signedIn(won.name, "operator-customer-setup-finish"));
  check("each has the internet address it came from", signIns.length > 0 && signIns.every((i) => /^[0-9a-f.:]{3,45}$/.test(i.address)));
  const lines = await list.getByTestId("activity-entry").allInnerTexts();
  check("the page says it in words", lines.length === Math.min(signIns.length, 50) && lines.some((l) => /Signed in with a password and a code/.test(l) && /Admin asha/.test(l)) && lines.some((l) => /Signed in with the server's access key/.test(l)) && lines.every((l) => /from (the server itself|[0-9a-f.:]+)/.test(l)));
  await list.getByTestId("activity-search").fill(`setting up ${won.name}`);
  check("the search finds who and how", (await list.getByTestId("activity-entry").allInnerTexts()).every((l) => l.includes(won.name) && l.includes("setting up")) && await list.getByTestId("activity-entry").count() > 0);
  const refused = await new Client().call("POST", "/api/v1/session/login", { access_key: "A".repeat(43) });
  const later = (await loser.page.evaluate(async () => (await fetch("/api/v1/activity?limit=200&sign_ins=true")).json())).items;
  check("a refused sign-in is not listed", refused.status === 401 && later.length === signIns.length && later[0].count === signIns[0].count);
  check("the sign-ins hold no link, password or token", !secretWords.some((word) => JSON.stringify(later).includes(word)));
  check("no page error in either browser", errors.length === 0, errors.slice(0, 3).join(" | "));
} catch (error) {
  // A stack may quote the address of a page, so links are taken out.
  for (const context of browser.contexts()) for (const page of context.pages()) for (const text of await page.getByRole("alert").allInnerTexts().catch(() => [])) console.log(`      on screen: ${text.replace(/\s+/g, " ")}`);
  check("the run went to its end", false, secretWords.reduce((text, word) => text.replaceAll(word, "[hidden]"), String(error.message ?? error)).slice(0, 900));
} finally {
  await browser.close();
  writeFileSync(neverStoredFile, neverStored.map((word) => `${word}\n`).join(""), { mode: 0o600 });
}
console.log(failed ? `\n${failed} check(s) failed.` : "\nAll checks passed.");
process.exit(failed ? 1 : 0);
