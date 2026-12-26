// Several admins, in two browsers at once, run by `proof.sh admins` against a
// panel with throwaway state. It reads that state's access key for the first
// admin and prints no key, link, password, code or token; pictures cover the
// setup link. The panel serves https for its --panel-host name with a
// certificate of a throwaway authority that the panel's process trusts, so
// passkeys work there; Chromium accepts that one key only.
//   node admins.qa.mjs <http-origin> <https-origin> <certificate-spki>
//     <access-key-file> <out-dir> <reset-command> [chrome-executable]
// reset-command NAME runs `panelctl admin reset --username NAME` on the server.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [http, https, spki, keyFile, outDir, resetCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const step = (title) => console.log(`\n## ${title}`);
const errors = [];
const secretWords = [];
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
  const now = () => Math.floor(Date.now() / 30000);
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
const newPassword = () => { const p = `proof ${randomBytes(12).toString("hex")}`; secretWords.push(p); return p; };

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
  secretWords.push(link.split("#")[1]);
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
  check("its page lists the admins, says to sign in with a username, and has no button that changes one", await k.page.getByTestId("admin-add").count() + await k.page.getByTestId("admin-remove").count() + await k.page.getByTestId("admin-reset").count() === 0);
  await k.page.screenshot({ path: join(outDir, "1280-light-ltr-access-key.png") });
  await k.context.close();
  const a = await open("asha's browser");
  check("asha signs in", await signIn(a, asha) === 200);
  await a.page.getByTestId("admins-list").waitFor();
  const about = await a.page.getByTestId("admins").innerText();
  check("the page says an admin can do everything on this server", /everything on this server: every website, customer, file, database, backup and setting/.test(about));
  check("it says what being the only admin means", /only admin who can sign in/.test(about));
  check("asha is marked You, with no button to remove or reset itself", await row(a.page, "asha").getByTestId("admin-you").count() === 1 && await a.page.getByTestId("admin-remove").count() + await a.page.getByTestId("admin-reset").count() === 0);
  await shoot(a.page, "one-admin");
  const made = await a.page.evaluate(async () => { const s = await (await fetch("/api/v1/session")).json(); return (await fetch("/api/v1/session/tokens", { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": s.csrf_token }, body: JSON.stringify({ name: "Billing", expires_in_days: 7, scope: "admin" }) })).json(); });
  secretWords.push(made.token);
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
  await row(a.page, "ravi").getByTestId("admin-new-link").click();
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
  check("ravi sees both, and can act on asha only", await setupOf(b.page, "asha") === "done" && await row(b.page, "ravi").getByTestId("admin-remove").count() === 0 && await row(b.page, "asha").getByTestId("admin-remove").count() === 1);
  await b.page.goto(`${https}/security`);
  await b.page.getByTestId("access-other-row").first().waitFor();
  const rows = await b.page.getByTestId("access-other-row").allInnerTexts();
  check("Security names whose session each one is", rows.some((r) => /asha/.test(r)) && /ravi/.test(await b.page.getByTestId("access-current-row").innerText()), rows.join(" | "));
  await b.page.getByTestId("access-revoke-others").click();
  check("signing out the others says that it reaches asha", /also the other admins: asha/.test(await b.page.getByTestId("access-confirm").innerText()));
  await shoot(b.page, "sessions");
  await b.page.keyboard.press("Escape");

  step("4. Both remove each other at the same moment");
  for (const [me, other] of [[a, "ravi"], [b, "asha"]]) {
    await me.page.goto(`${https}/security/admins`);
    await row(me.page, other).getByTestId("admin-remove").click();
    await me.page.getByTestId("admin-remove-tokens").getByText("Billing").waitFor();
  }
  const stays = await a.page.getByTestId("admin-remove-stays").innerText();
  check("the dialog says API tokens stay, names them, and that nobody recorded who made one", /API tokens belong to the panel/.test(stays) && /does not record who made one/.test(stays) && /Billing/.test(stays));
  await shoot(a.page, "remove-dialog");
  await confirm(a.page, asha);
  await confirm(b.page, ravi);
  const statuses = await Promise.all([send(a.page), send(b.page)]);
  check("exactly one of the two is done", statuses.filter((s) => s === 200).length === 1, statuses.join(","));
  const asWon = statuses[0] === 200;
  const [winner, loser] = asWon ? [a, b] : [b, a];
  const [won, lost] = asWon ? [asha, ravi] : [ravi, asha];
  console.log(`      ${won.name} was first; ${lost.name} got ${asWon ? statuses[1] : statuses[0]}`);
  await loser.page.getByTestId("admin-problem").waitFor();
  await loser.page.screenshot({ path: join(outDir, "1280-light-ltr-removed-meanwhile.png") });
  check("the removed admin's browser is signed out at once, the other's is not", await alive(loser.page) === false && await alive(winner.page) === true);
  await loser.page.goto(`${https}/security/admins`);
  await loser.page.getByTestId("admin-sign-in").waitFor();
  check("its password and a right code do not sign in any more", await signIn(loser, lost) === 401);
  await winner.page.getByTestId("admins-notice").waitFor();
  check("the one who stays is the only admin on the list", await winner.page.getByTestId("admin-row").count() === 1 && await setupOf(winner.page, won.name) === "done");
  check("the API token still works", (await token.call("GET", "/api/v1/activity")).status !== 401);

  step("5. Resetting another admin's sign-in");
  let back = await setUp(loser, await add(winner.page, won, lost.name), lost.name);
  await winner.page.goto(`${https}/security/admins`);
  await row(winner.page, back.name).getByTestId("admin-reset").click();
  await shoot(winner.page, "reset-dialog");
  await confirm(winner.page, won);
  check("the reset answers with a link", await send(winner.page) === 200);
  const after = await takeLink(winner.page);
  check("the other admin's open browser is signed out", await alive(loser.page) === false);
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
  const kept = winner.page.waitForResponse((r) => /\/session\/passkeys/.test(r.url()) && r.request().method() === "POST" && !/begin/.test(r.url()));
  await winner.page.getByTestId("add-passkey").click();
  check("the admin adds a passkey to its own login", (await kept).status() < 300);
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
  await shoot(winner.page, "three-admins");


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
  await row(winner.page, "noor").getByTestId("admin-remove").click();
  check("removing one who has not set up says what ends", /Their setup link stops working/.test(await winner.page.getByTestId("admin-dialog").innerText()));
  await turn(won.name);
  await winner.page.getByTestId("admin-confirm-passkey").click();
  await row(winner.page, "noor").waitFor({ state: "detached" });
  check("noor is removed, confirmed with the passkey", /noor was removed/.test(await winner.page.getByTestId("admins-notice").innerText()));

  step("8. The recovery on the server, with several admins");
  let said = "";
  try { said = execFileSync(resetCommand, [won.name], { encoding: "utf8" }); } catch (e) { said = `${e.stdout ?? ""}${e.stderr ?? ""}`; }
  const link = /https:\/\/\S+\/setup#[A-Za-z0-9_-]{43}/.exec(said)?.[0];
  if (link) secretWords.push(link.split("#")[1]);
  check("panelctl admin reset gives a link for the admin it names", Boolean(link));
  check("that admin is signed out, the other is not", await alive(winner.page) === false && await alive(loser.page) === true);
  await loser.page.goto(`${https}/security/admins`);
  await loser.page.getByTestId("admins-list").waitFor();
  check("the other admin sees the two who wait for a setup link", await setupOf(loser.page, won.name) === "pending" && await setupOf(loser.page, "meera") === "pending");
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
  check("the refused tries are there too", of("operator-add-admin", 422).includes("asha>ravi") && items.some((i) => i.operation === "operator-remove-admin" && i.status !== 200 && i.ids.username === won.name));
  check("the reset on the server is the access key's", of("operator-reset-admin-sign-in").includes(`access key>${won.name}`));
  check("Activity holds no link, password or token", !secretWords.some((word) => JSON.stringify(items).includes(word)));
  check("no page error in either browser", errors.length === 0, errors.slice(0, 3).join(" | "));
} catch (error) {
  // A stack may quote the address of a page, so links are taken out.
  for (const context of browser.contexts()) for (const page of context.pages()) for (const text of await page.getByRole("alert").allInnerTexts().catch(() => [])) console.log(`      on screen: ${text.replace(/\s+/g, " ")}`);
  check("the run went to its end", false, secretWords.reduce((text, word) => text.replaceAll(word, "[hidden]"), String(error.message ?? error)).slice(0, 900));
} finally { await browser.close(); }
console.log(failed ? `\n${failed} check(s) failed.` : "\nAll checks passed.");
process.exit(failed ? 1 : 0);
