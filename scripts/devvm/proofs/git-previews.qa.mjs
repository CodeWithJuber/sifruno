// Previews of pull requests, run by `proof.sh git-previews` against a panel in
// the dev VM that runs as sifpanel with the real broker and file helper: a
// website takes its files from a repository on a Git server of the VM's own,
// an admin turns previews on, and the pull requests of the repository's own
// branches get a website each, behind a password. The pull request of a fork
// gets none. It prints no key, link, password, code or token.
// The panel looks every 5 minutes, so this takes about an hour.
//   node git-previews.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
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
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const errors = [];
const secretWords = [];
const inGuest = (...args) => execFileSync(guest, args, { encoding: "utf8", input: "" });
// What a host serves, with the previews' password or without one. The
// password goes in on standard input, so no process list shows it.
const pageOf = (host, path, login = "") => execFileSync(guest, ["page", host, path], { encoding: "utf8", input: `${login}\n` });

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

const get = (page, path) => page.evaluate(async (path) => { const r = await fetch(path); return { status: r.status, value: await r.json().catch(() => ({})) }; }, path);
const repository = "ssh://sifproofgit@127.0.0.1:2222/srv/sifproof-git/site.git";

try {
  step("1. A Git server, and a website with a customer that takes its files from it");
  console.log(inGuest("start").trimEnd());
  inGuest("commit", "First page", "index.php", "<?php echo 'the website itself';");
  const admin = new Client();
  check("the access key signs in on the server", (await admin.call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const root = { name: "admin", password: newPassword(), secret: (await admin.call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret };
  check("the admin is set up", (await admin.call("POST", "/api/v1/session/setup/admin", { username: "admin", password: root.password, totp_code: await code(root.secret) })).status < 300);
  const domain = makeSite.replace(/^make:/, "");
  let job = (await admin.call("POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" })).value.job;
  for (const since = Date.now(); job && !["succeeded", "failed"].includes(job.state) && Date.now() - since < 15 * 60_000;) { await sleep(3000); job = (await admin.call("GET", `/api/v1/websites/jobs/${job.id}`)).value.job; }
  check("the website is made", job?.state === "succeeded");
  const sites = async () => (await admin.call("GET", "/api/v1/websites/sites")).value.sites;
  const accounts = async () => (await admin.call("GET", "/api/v1/accounts")).value.items;
  const site = (await sites()).find((s) => s.domain === domain);
  const uid = String((await accounts()).find((a) => a.id === site.account_id).uid);
  const made = await admin.call("POST", "/api/v1/session/customers", { username: customer, websites: [site.account_id] });
  check("the admin makes a login for the customer", made.status === 200 && /\/setup#/.test(made.value.setup_link), `${made.status} ${made.value.error ?? ""}`);
  const git = `/api/v1/websites/sites/${site.account_id}/git`;
  const now = async () => (await admin.call("GET", git)).value;
  const connected = await admin.call("POST", `${git}/connect`, { url: repository, branch: "main", folder: "", into: "public_html" });
  inGuest("key", connected.value.public_key);
  const asked = await admin.call("POST", `${git}/deploy`, { replace: "" });
  const deployed = asked.value.run?.question ? await admin.call("POST", `${git}/deploy`, { replace: asked.value.run.question }) : asked;
  check("the website takes its files from the repository", deployed.value.run?.placed === true, JSON.stringify(deployed.value).slice(0, 300));
  // lsphp starts cold.
  const serves = async (host, path, wanted, login, limit = 240_000) => {
    let out = "";
    for (const since = Date.now(); Date.now() - since < limit; await sleep(3000)) { out = pageOf(host, path, login); if (wanted.test(out)) return { ok: true, out }; }
    return { ok: false, out };
  };
  check("and serves them", (await serves(domain, "", /the website itself/)).ok);
  // Waits until the previews are as asked. Two looks are 10 minutes apart.
  const until = async (ready, limit = 14 * 60_000) => {
    let previews;
    for (const since = Date.now(); Date.now() - since < limit; await sleep(5000)) { previews = (await now()).previews; if (previews && ready(previews)) return { ok: true, previews }; }
    return { ok: false, previews };
  };
  const said = ({ previews }) => JSON.stringify({ problem: previews?.problem, list: previews?.list?.map((p) => [p.number, p.state, p.live.slice(0, 7), p.problem]), waiting: previews?.waiting }).slice(0, 500);

  step("2. Pull requests: one of a branch, and one of a fork");
  const first = inGuest("branch", "new-menu", "A new menu", "index.php", "<?php echo 'the new menu';").trim();
  inGuest("pull", "7", "new-menu");
  inGuest("fork", "8", "index.php", "<?php echo 'code of a stranger';");
  const sitesBefore = (await sites()).length;
  const a = await open("the admin's browser");
  check("the admin signs in", await signIn(a, root, "/account") === 200);
  const page = a.page, by = (id) => page.getByTestId(id);
  const at = `${base}/websites/sites/${site.account_id}/files#git`;
  await page.goto(at);
  await shows(page, "git-toggle");
  await by("git-previews").waitFor();
  check("the page says what previews are, and that forks get none", /forks\) never do/.test(await by("git-previews").innerText()));
  await shoot(page, "off", { part: by("git-previews") });
  await by("git-previews-switch").click();
  await by("git-outcome").filter({ hasText: "Previews are on" }).waitFor();
  const one = await until((p) => p.list.some((x) => x.number === 7 && x.state === "ready"));
  check("the branch's pull request has a preview with its newest commit", one.ok && one.previews.list.length === 1 && one.previews.list[0].live === first, said(one));
  await page.reload();
  await shows(page, "git-preview-link");
  await shoot(page, "ready", { part: by("git-previews"), masks: [by("git-previews-password")] });
  const row = one.previews.list[0];
  const login = `${one.previews.user}:${one.previews.password}`;
  secretWords.push(one.previews.password);
  const host = new URL(row.url).hostname;
  check("its address holds the server's own, so nobody made a DNS record", /^pr7-[0-9a-f]{6}\.203-0-113-10\.sslip\.io$/.test(host), host);

  step("3. What a visitor gets");
  for (const path of ["", "index.php", "nothing-here"]) check(`without the password /${path} is refused`, /status 401/.test(pageOf(host, path)) && !/the new menu/.test(pageOf(host, path)));
  check("with a wrong one too", /status 401/.test(pageOf(host, "", `${one.previews.user}:wrong`)));
  const shown = await serves(host, "", /the new menu/, login);
  check("with the password the branch's page is shown", shown.ok && /status 200/.test(shown.out), shown.out.slice(0, 200));
  check("the website itself is as it was, and asks for no password", /the website itself\nstatus 200/.test(pageOf(domain, "")));

  step("4. What a preview can reach, and where it is listed");
  const apart = inGuest("apart", "the new menu", uid);
  console.log(apart.trimEnd());
  check("the preview's user reads its own page, and neither the website's page nor its key", /^reads its own page: yes$/m.test(apart) && /^reads the website's page: no$/m.test(apart) && /^reads the website's key: no$/m.test(apart));
  check("it has no Git folder, and no packed branch is left behind", /^has a Git folder: no$/m.test(apart) && /^packed branch left behind: 0$/m.test(apart));
  check("nothing of the fork is on the server's previews", inGuest("has", "code of a stranger").trim() === "no" && inGuest("has", "the new menu").trim() === "yes");
  check("Websites does not list it, Hosting accounts does", (await sites()).length === sitesBefore && (await accounts()).some((x) => x.domain === host));

  // Without an older helper (proof.sh git-previews OLD-HOSTBROKER) this is not run.
  const back = inGuest("rollback");
  const older = !/^older helper: not given$/m.test(back);
  console.log(back.trimEnd());
  if (older) check("going back to a release from before previews is refused, in plain words, and to this one is not",
    /^older helper: refused$/m.test(back) && /What to do: Turn previews of pull requests off/.test(back) && /^this helper: accepted$/m.test(back));
  else console.log("NOT RUN  the refusal to go back to a release from before previews");

  step("5. A new commit, and a second pull request");
  const second = inGuest("branch", "new-menu", "A shorter menu", "index.php", "<?php echo 'a shorter menu';").trim();
  inGuest("pull", "7", "new-menu");
  inGuest("branch", "footer", "A footer", "index.php", "<?php echo 'a footer';");
  inGuest("pull", "9", "footer");
  const two = await until((p) => p.list.length === 2 && p.list.every((x) => x.state === "ready") && p.list.some((x) => x.live === second));
  check("the first preview has the new commit, and the second pull request has one of its own", two.ok, said(two));
  check("each shows its own branch", (await serves(host, "", /a shorter menu/, login)).ok && (await serves(new URL(two.previews.list.find((p) => p.number === 9).url).hostname, "", /a footer/, login)).ok);

  step("6. The customer");
  const c = await open("the customer's browser");
  await setUp(c, made.value.setup_link, customer);
  await c.page.goto(at);
  await shows(c.page, "git-toggle");
  await c.page.getByTestId("git-preview").first().waitFor();
  check("sees the previews and the password, and no switch", await c.page.getByTestId("git-preview").count() === 2 && await c.page.getByTestId("git-previews-password").count() === 1 && await c.page.getByTestId("git-previews-switch").count() === 0);
  await shoot(c.page, "customer", { part: c.page.getByTestId("git-previews"), masks: [c.page.getByTestId("git-previews-password")] });
  const tried = await c.page.evaluate(async (path) => {
    const session = await (await fetch("/api/v1/session")).json();
    return (await fetch(path, { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": session.csrf_token }, body: JSON.stringify({ on: false }) })).status;
  }, `${git}/previews`);
  check("and may not turn them off", tried === 403 && (await now()).previews.on === true, String(tried));

  step("7. Suspend and resume");
  const state = async (to) => { const s = (await admin.call("GET", `/api/v1/websites/sites/${site.account_id}`)).value; return admin.call("POST", `/api/v1/websites/sites/${site.account_id}/state`, { state: to, expected_revision: s.revision }); };
  check("the admin suspends the website", (await state("suspended")).status === 200);
  const asleep = await until((p) => p.list.length === 2 && p.list.every((x) => x.state === "suspended"), 4 * 60_000);
  check("its previews are suspended with it", asleep.ok && !/a shorter menu/.test(pageOf(host, "", login)), said(asleep));
  check("the admin resumes it", (await state("active")).status === 200);
  const awake = await until((p) => p.list.length === 2 && p.list.every((x) => x.state === "ready"), 4 * 60_000);
  check("and they are back", awake.ok && (await serves(host, "", /a shorter menu/, login)).ok, said(awake));

  step("8. A branch is deleted, and its pull request's ref stays");
  inGuest("drop", "new-menu");
  const gone = await until((p) => p.list.length === 1, 20 * 60_000);
  check("after two looks without it the preview is gone, and the other stays", gone.ok && gone.previews.list[0]?.number === 9, said(gone));
  check("so is its account", inGuest("accounts").trim() === "previews: 1" && !(await accounts()).some((x) => x.domain === host), inGuest("accounts"));
  check("its address shows nothing of it", !/a shorter menu/.test(pageOf(host, "", login)));

  step("9. Off, on again, and Disconnect");
  await page.goto("about:blank");
  await page.goto(at);
  await shows(page, "git-previews-switch");
  await by("git-previews-switch").click();
  await by("git-outcome").filter({ hasText: "Previews are off" }).waitFor();
  const none = await until((p) => !p.on && p.list.length === 0, 5 * 60_000);
  check("turned off, the previews are removed", none.ok && inGuest("accounts").trim() === "previews: 0", said(none));
  if (older) {
    const free = inGuest("rollback");
    check("then going back to the older release is no longer refused", /^older helper: accepted$/m.test(free), free.slice(0, 400));
  }
  await by("git-previews-switch").click();
  await by("git-outcome").filter({ hasText: "Previews are on" }).waitFor();
  check("turned on, the open pull request has one again", (await until((p) => p.list.some((x) => x.number === 9 && x.state === "ready"))).ok);
  check("Git is disconnected", (await admin.call("POST", `${git}/disconnect`, {})).status === 200);
  for (const since = Date.now(); Date.now() - since < 5 * 60_000 && inGuest("accounts").trim() !== "previews: 0";) await sleep(5000);
  check("and the previews go with it, while the website's files stay", inGuest("accounts").trim() === "previews: 0" && /the website itself/.test(pageOf(domain, "")), inGuest("accounts"));
  const activity = (await admin.call("GET", "/api/v1/activity")).value.items ?? [];
  check("Activity has who turned them on and off", activity.some((e) => e.operation === "set-website-git-previews" && e.variant === "on") && activity.some((e) => e.operation === "set-website-git-previews" && e.variant === "off"), JSON.stringify(activity.slice(0, 3)).slice(0, 300));
  check("and not the password", !JSON.stringify(activity).includes(one.previews.password));

  check("no page reports a script error", errors.length === 0, errors.join(" | "));
} catch (error) {
  check("the run finished", false, String(error?.stack ?? error).slice(0, 600));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`), mask: [page.getByTestId("customer-setup-secret"), page.getByTestId("git-previews-password")] }).catch(() => {});
} finally {
  await browser.close();
  inGuest("stop");
}
console.log(failed ? `\n${failed} check(s) FAILED` : "\nall checks passed");
process.exit(failed ? 1 : 0);
