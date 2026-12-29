// Deploy from Git, run by `proof.sh git-deploy` against a panel in the dev VM
// that runs as sifpanel with the real broker and file helper: a website takes
// its files from a private repository on a Git server of the VM's own, over
// SSH with the website's key, on a press and by itself, and from a public one
// on GitHub, over HTTPS.
// It prints no key, link, password, code or token.
//   node git-deploy.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
import { execFileSync, spawn } from "node:child_process";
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
// While the Git server shows another key, the panel answers 502.
let refusedByHost = false;
const secretWords = [];
const inGuest = (...args) => execFileSync(guest, args, { encoding: "utf8" });
// The guest script's watch: it is in place once the first promise is kept,
// and has seen a git process, or gave up, once the second one is.
function watchGit(uid) {
  const child = spawn(guest, ["watch", uid], { stdio: ["ignore", "pipe", "inherit"] });
  let out = "";
  const ready = new Promise((resolve) => { child.stdout.on("data", (chunk) => { out += chunk; if (out.includes("ready\n")) resolve(); }); child.on("close", resolve); });
  const seen = new Promise((resolve) => child.on("close", () => resolve(out.replace("ready\n", "").trim())));
  return { ready, seen };
}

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
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503)\b/.test(m.text()) && !(refusedByHost && /\b502\b/.test(m.text()))) errors.push(`${name}: ${m.text()}`); });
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
// GitHub's own sample repository: one file, README, on the branch master.
const publicRepository = "https://github.com/octocat/Hello-World.git";

try {
  step("1. A Git server, and two websites, one with a customer");
  console.log(inGuest("start").trimEnd());
  const first = inGuest("commit", "First page", "index.php", "<?php echo 'page one from git';", "old.txt", "leaves later", "css/site.css", "body{}").trim();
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
  const other = await makeWebsite(`other-${domain}`);
  const uid = String((await admin.call("GET", "/api/v1/accounts")).value.items.find((a) => a.id === site.account_id).uid);
  const made = await admin.call("POST", "/api/v1/session/customers", { username: customer, websites: [site.account_id] });
  check("the admin makes a login for the customer", made.status === 200 && /\/setup#/.test(made.value.setup_link), `${made.status} ${made.value.error ?? ""}`);
  const git = `/api/v1/websites/sites/${site.account_id}/git`;
  // What the website serves, once it is what is expected: lsphp starts cold.
  const serves = async (path, wanted, limit = 240_000) => {
    let out = "";
    for (const since = Date.now(); Date.now() - since < limit; await sleep(2000)) { out = inGuest("page", domain, path); if (wanted.test(out)) return { ok: true, out }; }
    return { ok: false, out };
  };
  const files = `/api/v1/websites/sites/${site.account_id}/files`;
  const save = async (path, content) => {
    const now = await admin.call("GET", `${files}/content?path=${encodeURIComponent(path)}`);
    return admin.call("POST", `${files}/save`, { path, content, expected_version: now.status === 200 ? now.value.file.version : "" });
  };

  step("2. The customer connects the repository");
  const c = await open("the customer's browser");
  await setUp(c, made.value.setup_link, customer);
  const page = c.page, by = (id) => page.getByTestId(id);
  await page.goto(`${base}/websites/sites/${site.account_id}/files#git`);
  const section = by("site-git");
  await shows(page, "git-empty");
  await by("git-open-connect").click();
  await by("git-input-url").fill("https://me:not-a-real-token@github.com/owner/site");
  await by("git-save").click();
  check("an address with a password in it is not taken, and the form says what to do", /Leave the user name, password or token out/.test(await by("git-error-url").innerText()));
  await by("git-input-url").fill(repository);
  await by("git-save").click();
  await by("git-key").waitFor();
  const key = (await by("git-key").innerText()).trim();
  check("the website has a key of its own to add to the repository", /^ssh-ed25519 [A-Za-z0-9+/=]+ \S+$/.test(key), key.slice(0, 40));
  await shoot(page, "connected", { part: section });

  step("3. Before the repository has the key");
  await by("git-deploy").click();
  await by("git-deploy-problem").waitFor();
  check("the deploy is refused, and the page says to add the key", /did not accept this website's key, so nothing was deployed/.test(await by("git-deploy-problem").innerText()), (await by("git-deploy-problem").innerText()).slice(0, 300));
  await shoot(page, "key-refused", { part: section });

  step("4. The first deploy, over the website's placeholder page");
  inGuest("key", key);
  // Deploys are pressed in the browser; this looks at the server meanwhile.
  const watched = watchGit(uid);
  await watched.ready;
  await by("git-deploy").click();
  await by("git-in-the-way").waitFor();
  const ran = await watched.seen;
  console.log(`  ${ran}`);
  check("git runs as the website's user, in its slice, with no new privileges and no capability", new RegExp(`^git runs as uid ${uid} in /user\\.slice/user-${uid}\\.slice/sifruno-site-\\S+ NoNewPrivs: 1 CapEff: 0000000000000000$|^git runs as uid ${uid} in /user\\.slice/user-${uid}\\.slice/sifruno-site-\\S+ CapEff: 0000000000000000 NoNewPrivs: 1$`).test(ran), ran);
  const question = await by("git-in-the-way").innerText();
  check("the page names the file in the way and changes nothing", /index\.php/.test(question) && !/page one from git/.test(inGuest("page", domain, "")), question.slice(0, 300));
  await shoot(page, "files-in-the-way", { part: section });
  await by("git-replace").click();
  await by("git-last").waitFor();
  const said = await by("git-outcome").innerText();
  console.log(`  ${said}`);
  check("the page says what was deployed", said.includes(`Deployed commit ${first.slice(0, 7)} to public_html`) && /2 files added/.test(said) && /replaced 1 file that did not come from Git/.test(said), said);
  const one = await serves("", /page one from git/);
  check("the website serves the repository's page", one.ok, one.out.slice(0, 200));
  await shoot(page, "deployed", { part: section });
  const look = inGuest("look", uid);
  console.log(look.trimEnd());
  check("the website's Git folder and key are its own alone", new RegExp(`^ ${uid} 700$`, "m").test(look) && new RegExp(`^key ${uid} 600$`, "m").test(look));
  check("nothing of Git's own is in the folder visitors reach, and every file there is the website's", /^inside public_html: 0 of/m.test(look) && /^not the website's: 0$/m.test(look));
  check("no git or ssh is left running", /^left running: 0$/m.test(look));

  step("5. A second commit");
  check("a file of the website's own is saved beside them", (await save("public_html/uploads/own.txt", "mine")).status === 200 || (await admin.call("POST", `${files}/folder`, { path: "public_html/uploads" })).status < 300 && (await save("public_html/uploads/own.txt", "mine")).status === 200);
  const second = inGuest("commit", "Second page", "index.php", "<?php echo 'page two from git';", "new.txt", "is new", "-old.txt", "").trim();
  await by("git-deploy").click();
  await by("git-outcome").filter({ hasText: second.slice(0, 7) }).waitFor();
  const change = await by("git-outcome").innerText();
  check("one file is added, one changed and one removed", /1 file added, 1 changed and 1 removed/.test(change), change);
  check("the website serves the new page", (await serves("", /page two from git/)).ok);
  check("the new file is there, the one that left the repository is gone, and the website's own stays", /is new\n?\nstatus 200/.test(inGuest("page", domain, "new.txt")) && !/leaves later/.test(inGuest("page", domain, "old.txt")) && /mine\nstatus 200/.test(inGuest("page", domain, "uploads/own.txt")));
  await by("git-deploy").click();
  await by("git-outcome").filter({ hasText: "Nothing to change" }).waitFor();
  check("a deploy with nothing new changes nothing", true);

  step("6. Into another folder, and back");
  // Answers what the page says: the outcome, or its question about files.
  const deployInto = async (folder) => {
    await by("git-settings").click();
    await by("git-input-into").fill(folder);
    await by("git-save").click();
    await by("git-outcome").filter({ hasText: "Saved." }).waitFor();
    await by("git-deploy").click();
    await by("git-outcome").filter({ hasNotText: "Saved." }).filter({ hasText: /\S/ }).or(by("git-in-the-way")).or(by("git-deploy-problem")).first().waitFor();
    return section.innerText();
  };
  const copied = await deployInto("public_html/copy");
  check("into a folder of the website, which was empty", copied.includes("to public_html/copy") && (await serves("copy/", /page two from git/)).ok, copied.slice(-400));
  const back = await deployInto("public_html");
  check("back in the first folder nothing is asked about the files Git put there", await by("git-in-the-way").count() === 0 && await by("git-deploy-problem").count() === 0, back.slice(-400));
  console.log(`  ${await by("git-outcome").innerText().catch(() => "no outcome")}`);
  check("the website serves the same page, and its own file is still there", /page two from git/.test(inGuest("page", domain, "")) && /mine\nstatus 200/.test(inGuest("page", domain, "uploads/own.txt")));

  step("7. A file changed on the website since");
  check("the admin changes the page in the file manager", (await save("public_html/index.php", "<?php echo 'edited on the website';")).status === 200);
  check("the website serves the edit", (await serves("", /edited on the website/)).ok);
  inGuest("commit", "Third page", "index.php", "<?php echo 'page three from git';");
  await by("git-deploy").click();
  await by("git-in-the-way").waitFor();
  check("the deploy stops and names it", /1 file came from Git and was changed on the website since[\s\S]*index\.php/.test(await by("git-in-the-way").innerText()));
  await by("git-keep").click();
  check("kept: the website still serves the edit", /edited on the website/.test(inGuest("page", domain, "")));
  await by("git-deploy").click();
  await by("git-replace").click();
  await by("git-outcome").filter({ hasText: "was changed on the website" }).waitFor();
  check("told to replace: the website serves the repository's page", (await serves("", /page three from git/)).ok);

  step("8. New commits by themselves");
  const nextLook = 9 * 60_000;
  // The page stops reading again after 10 minutes in which nobody touched it
  // (pollWhileUsed), so somebody is at it here: the pointer moves now and then.
  const showsInTime = async (locator) => {
    for (let until = Date.now() + nextLook, x = 700; Date.now() < until && !await locator.isVisible(); x = 1400 - x + 1) {
      await page.mouse.move(x, 500);
      await sleep(15_000);
    }
    await locator.waitFor({ timeout: 30_000 });
  };
  await by("git-automatic-switch").click();
  await by("git-automatic-hint").filter({ hasText: "Last looked at the branch" }).waitFor();
  check("the customer turns automatic deploys on, and the page says when the branch was last looked at", await by("git-automatic").getAttribute("data-on") === "true", await by("git-automatic").innerText());
  inGuest("commit", "Fourth page", "index.php", "<?php echo 'page four from git';");
  const four = await serves("", /page four from git/, nextLook);
  check("the website serves the next commit, and nobody pressed anything", four.ok, four.out.slice(0, 200));
  await showsInTime(by("git-last-subject").filter({ hasText: "Fourth page" }));
  check("the page left open shows it", true);
  await shoot(page, "automatic", { part: by("git-automatic") });
  check("the admin changes the page in the file manager again", (await save("public_html/index.php", "<?php echo 'edited again';")).status === 200);
  check("the website serves that edit", (await serves("", /edited again/)).ok);
  const fifth = inGuest("commit", "Fifth page", "index.php", "<?php echo 'page five from git';").trim();
  await showsInTime(by("git-automatic-waiting"));
  const waits = await by("git-automatic-waiting").innerText();
  check("the next commit waits for the customer, and the page says why", waits.includes(fifth.slice(0, 7)) && /1 file was changed on the website/.test(waits) && /edited again/.test(inGuest("page", domain, "")), waits);
  await shoot(page, "waits", { part: by("git-automatic") });
  await by("git-deploy").click();
  await by("git-replace").click();
  await by("git-outcome").filter({ hasText: fifth.slice(0, 7) }).waitFor();
  check("the customer deploys it by hand, and nothing waits any more", (await serves("", /page five from git/)).ok && await by("git-automatic-waiting").count() === 0);
  await by("git-automatic-switch").click();
  await by("git-outcome").filter({ hasText: "Automatic deploys are off" }).waitFor();
  check("the customer turns them off", (await admin.call("GET", git)).value.automatic?.on === false);

  step("9. A Git server with another host key");
  refusedByHost = true;
  inGuest("new-host-key");
  inGuest("commit", "Sixth page", "index.php", "<?php echo 'page six from git';");
  await by("git-deploy").click();
  await by("git-deploy-problem").waitFor();
  const stranger = await by("git-deploy-problem").innerText();
  console.log(`  ${stranger.split("\n")[1] ?? stranger}`);
  check("the deploy stops, and nothing changed", /so nothing was sent to it or deployed/.test(stranger) && /page five from git/.test(inGuest("page", domain, "")), stranger.slice(0, 300));
  await shoot(page, "another-host-key", { part: section });
  refusedByHost = false;

  step("10. A public repository over HTTPS, into a folder of the website");
  await by("git-settings").click();
  await by("git-input-url").fill(publicRepository);
  await by("git-input-branch").fill("master");
  await by("git-input-into").fill("public_html/hello");
  await by("git-save").click();
  await by("git-settings-dialog").waitFor({ state: "hidden" });
  check("a repository that anyone can read needs no key", await by("git-key").count() === 0);
  await by("git-deploy").click();
  await by("git-outcome").filter({ hasText: "public_html/hello" }).or(by("git-deploy-problem")).waitFor();
  check("its file is served, and the website's other files stay", /Hello World!/.test(inGuest("page", domain, "hello/README")) && /page five from git/.test(inGuest("page", domain, "")), await section.innerText().then((t) => t.slice(-400)));
  await shoot(page, "public-repository", { part: section });

  step("11. Who may, and when");
  const theirs = await get(page, `/api/v1/websites/sites/${other.account_id}/git`);
  const unknown = await get(page, `/api/v1/websites/sites/${"f".repeat(32)}/git`);
  check("another website's Git settings are not found, as those of one that does not exist", theirs.status === 404 && unknown.status === 404 && theirs.value.detail === unknown.value.detail, `${theirs.status} ${unknown.status}`);
  const state = async (to) => { const now = (await admin.call("GET", `/api/v1/websites/sites/${site.account_id}`)).value; return admin.call("POST", `/api/v1/websites/sites/${site.account_id}/state`, { state: to, expected_revision: now.revision }); };
  check("the admin suspends the website", (await state("suspended")).status === 200);
  const frozen = await admin.call("POST", `${git}/deploy`, { replace: "" });
  check("a suspended website takes no deploy", frozen.status === 409, `${frozen.status} ${frozen.value.detail ?? ""}`);
  check("its settings can still be read", (await admin.call("GET", git)).value.connected === true);
  check("the admin resumes it", (await state("active")).status === 200);
  const activity = (await admin.call("GET", "/api/v1/activity")).value.items ?? [];
  check("Activity has the deploys, and who pressed", activity.some((e) => e.operation === "deploy-website-git" && e.actor === `customer:${customer}` && e.status === 200), JSON.stringify(activity.slice(0, 2)).slice(0, 300));
  check("and the automatic ones, the one that waited too", activity.some((e) => e.operation === "deploy-website-git" && e.actor === "automatic" && !e.variant) && activity.some((e) => e.operation === "deploy-website-git" && e.actor === "automatic" && e.variant === "stopped"), JSON.stringify(activity.filter((e) => e.actor === "automatic")).slice(0, 300));

  step("12. Disconnect");
  await page.reload();
  await shows(page, "git-open-disconnect");
  await by("git-open-disconnect").click();
  await by("git-disconnect").click();
  await shows(page, "git-empty");
  check("the settings and the key are gone from the server", inGuest("gone", uid).trim() === "gone");
  check("the website's files stay", /page five from git/.test((await serves("", /page five from git/)).out) && /Hello World!/.test(inGuest("page", domain, "hello/README")));

  check("no page reports a script error", errors.length === 0, errors.join(" | "));
} catch (error) {
  check("the run finished", false, String(error?.stack ?? error).slice(0, 600));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`), mask: [page.getByTestId("customer-setup-secret")] }).catch(() => {});
} finally {
  await browser.close();
  inGuest("stop");
}
console.log(failed ? `\n${failed} check(s) FAILED` : "\nall checks passed");
process.exit(failed ? 1 : 0);
