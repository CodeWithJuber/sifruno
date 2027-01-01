// A test copy of a WordPress website, run by `proof.sh staging` against a
// panel in the dev VM that runs as sifpanel with the real broker and MariaDB.
// The wizard makes a WordPress website on a plan; it gets a post with a
// picture, a user, a plugin and a setting that holds its address. The admin
// makes its test copy in the browser while the website is asked for its page
// every second. What both hold is read on the server and as a visitor. Then
// what is refused: an address the website has, one that is taken, more files
// than the plan gives, and a reseller at its number of websites. Last, the
// Panel helper is restarted in the middle of a copy.
// It deletes its websites however it ends, and stops itself after 75 minutes.
// It prints no password, key, link or code.
//   node staging.qa.mjs <origin> <key-file> <out-dir> <domain> <guest-command> [chrome]
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, domain, guestCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const copyDomain = `test.${domain}`, halfDomain = `test2.${domain}`;
const agency = `agency${Date.now().toString(36).slice(-4)}`;
const title = "Sifruno test copy proof";
const deadline = Date.now() + 75 * 60 * 1000;
// What is left of the run, at most `ms`: no wait outlasts the run.
const within = (ms) => Math.max(1000, Math.min(ms, deadline - Date.now()));
const checks = [], errors = [];
const check = (name, ok, detail = "") => { checks.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const need = (name, ok, detail) => { if (!check(name, ok, detail)) throw new Error(`cannot go on: ${name}`); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const guest = (...words) => execFileSync(guestCommand, words, { encoding: "utf8", timeout: 900_000, stdio: ["ignore", "pipe", "inherit"] }).trim();
const values = (text) => Object.fromEntries(text.split("\n").map((line) => [line.slice(0, line.indexOf("=")), line.slice(line.indexOf("=") + 1)]));
const oneLine = (text) => text.replace(/\s+/g, " ").trim();

// RFC 6238 with the panel's parameters, to act as the authenticator app.
function totp(secret, step) {
  let bits = "";
  for (const c of secret) bits += "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(step));
  const h = createHmac("sha1", key).update(msg).digest();
  return String((h.readUInt32BE(h[h.length - 1] & 15) & 0x7fffffff) % 1000000).padStart(6, "0");
}
const code = (secret) => totp(secret, Math.floor((Date.now() - 2000) / 30000));

const browser = await chromium.launch({ headless: true, handleSIGINT: false, handleSIGTERM: false, handleSIGHUP: false, ...(chrome ? { executablePath: chrome } : {}) });
async function open() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  page.setDefaultTimeout(60_000);
  page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|503)\b/.test(m.text())) errors.push(`console: ${m.text()}`); });
  return page;
}
let page = await open();
const admins = page.context();
// Being stopped, or out of time, is a failed step like any other: the page is
// gone, the step that needs it fails, and the end of the run cleans up.
const stop = (why) => { console.log(`  stopped: ${why}`); void page.close(); };
for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) process.on(signal, () => stop(signal));
const watchdog = setTimeout(() => stop("75 minutes are over"), within(Infinity));
process.stdout.on("error", () => {});
const by = (id) => page.getByTestId(id);

const callIn = (tab, method, url, body) => tab.evaluate(async ({ method, url, body }) => {
  const headers = { Accept: "application/json" };
  if (method !== "GET") {
    headers["Content-Type"] = "application/json";
    headers["X-CSRF-Token"] = (await (await fetch("/api/v1/session")).json()).csrf_token;
  }
  const response = await fetch(url, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const text = await response.text();
  let json; try { json = JSON.parse(text); } catch { /* not JSON */ }
  return { status: response.status, text, json };
}, { method, url, body });
const call = (method, url, body) => callIn(page, method, url, body);
const sites = async () => (await call("GET", "/api/v1/websites/sites")).json?.sites ?? [];
const siteOf = async (name) => (await sites()).find((s) => s.domain === name);
const readJob = async (id) => (await call("GET", `/api/v1/websites/jobs/${id}`)).json?.job;
async function ended(id) {
  let job = await readJob(id);
  while ((!job || job.state === "running") && Date.now() < deadline) { await sleep(3000); job = await readJob(id) ?? job; }
  return job;
}

// Waits for a part of a page. The emulated VM can take longer than a page
// waits for a busy server; the page then says so and offers "Try again",
// which this presses as a person would.
async function shows(ready, tab = page) {
  const part = tab.getByTestId(ready).first();
  const again = tab.getByRole("button", { name: "Try again", exact: true }).first();
  for (let tries = 0; tries < 5; tries++) {
    await part.or(again).first().waitFor({ timeout: within(120_000) });
    if (await part.isVisible()) return;
    await again.click();
    // The page gives the server 10 seconds again.
    await part.waitFor({ timeout: 12_000 }).catch(() => {});
  }
  await part.waitFor({ timeout: within(120_000) });
}

// The page as it is, at a phone's and a desktop's width and right to left:
// nothing runs out at the side.
async function shoot(name) {
  for (const [width, height] of [[390, 844], [1440, 900]]) for (const dir of ["rtl", "ltr"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate((dir) => { document.documentElement.dir = dir; }, dir);
    await sleep(500);
    const wide = await page.evaluate(() => Math.max(...[document.documentElement, ...document.querySelectorAll('[role="dialog"]')].map((e) => e.scrollWidth - e.clientWidth)));
    check(`${name} fits at ${width} px, ${dir}`, wide <= 1, `${wide} px too wide`);
    await page.screenshot({ path: join(outDir, `${width}-${dir}-${name}.png`) });
  }
}

// What a visitor gets, asked a few times: WordPress and the web server can
// take a moment after a change.
async function visit(name, path = "", words = title) {
  let status = "", body = "";
  for (let tries = 0; tries < 10 && Date.now() < deadline; tries++) {
    [status, ...body] = guest("page", name, path).split("\n");
    body = body.join("\n");
    if (status === "200" && body.includes(words)) break;
    await sleep(3000);
  }
  return { ok: status === "200" && body.includes(words), status, body };
}
// A page's addresses under a name, however they are written.
const addressesOf = (body, name) => (body.match(/(?:\/\/|\\\/\\\/|%2F%2F)[a-z0-9.-]+/gi) ?? []).filter((address) => address.replace(/^.*(?:\/|%2F)/i, "") === name).length;

// Opens the dialog on the website's page and starts a copy at a domain. The
// answer is the server's.
async function startCopy(site, name) {
  await page.goto("about:blank"); // or the same address keeps the dialog of before
  await page.goto(`${origin}/websites/sites/${site.account_id}#test-copy`);
  await shows("test-copy-open");
  await by("test-copy-open").click();
  await by("test-copy-form").waitFor();
  const suggested = await by("test-copy-domain").inputValue();
  await by("test-copy-domain").fill(name);
  return { suggested, press: async () => {
    const answer = page.waitForResponse((r) => r.request().method() === "POST" && r.url().endsWith("/copy"));
    await by("test-copy-start").click();
    return (await answer).status();
  } };
}
// What a copy that was not made has to leave: nothing.
function nothingLeft(name, username, what) {
  const left = values(guest("left", name, username));
  return check(what, left.account === "no" && left.home === "no" && left.databases === "0" && left.users === "0" && left.vhosts === "0", JSON.stringify(left));
}

try {
  console.log("## The admin signs in");
  const adminPassword = `qa staging ${randomBytes(12).toString("hex")}`;
  await page.goto(origin + "/");
  await by("setup-key").waitFor();
  await page.getByLabel("Access key", { exact: true }).fill(readFileSync(keyFile, "utf8").trim());
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await by("setup-account").waitFor();
  await page.getByLabel("Username", { exact: true }).fill("admin");
  await page.getByLabel("Password", { exact: true }).fill(adminPassword);
  await page.getByLabel("Password again", { exact: true }).fill(adminPassword);
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await by("setup-code").waitFor();
  const secret = (await by("setup-secret").textContent()).replace(/\s+/g, "");
  await page.getByLabel("6-digit code from the app", { exact: true }).fill(totp(secret, Math.floor(Date.now() / 30000)));
  await page.getByRole("button", { name: "Create admin account", exact: true }).click();
  await by("signed-in-as").waitFor({ timeout: within(180_000) });
  check("the admin is signed in", true);

  console.log("## The wizard makes a WordPress website on a plan, and it is filled");
  const plans = (await call("GET", "/api/v1/websites/plans")).json;
  const planned = await call("POST", "/api/v1/websites/plans", { name: "Small", disk_mib: 1024, processes: 100, memory_mib: 1024, cpu_percent: 100, io_mib_per_second: 50, iops: 2000, expected_revision: plans.revision });
  need("the admin makes a plan", planned.status === 200, `HTTP ${planned.status} ${planned.text.slice(0, 300)}`);
  const plan = (await call("GET", "/api/v1/websites/plans")).json.plans.find((p) => p.name === "Small");
  const started = await call("POST", "/api/v1/websites/wordpress", { domain, title, admin_user: "proofadmin", admin_email: "proof@proof.test", admin_password: randomBytes(15).toString("base64url"), php_version: "8.3", plan: plan.id });
  need("the wizard starts", started.status === 202, `HTTP ${started.status} ${started.text.slice(0, 300)}`);
  const first = await ended(started.json.job.id);
  need(`${domain} is made`, first.state === "succeeded", JSON.stringify(first.error ?? ""));
  let source = await siteOf(domain);
  const user = source.username;
  need("the website gets a post with a picture, a user, a plugin and a setting with its address", guest("seed", user, domain).endsWith("seeded"));
  const before = values(guest("state", user)), named = values(guest("names", user, domain, user));
  check("the website holds them", before.posts.includes("A post with a picture") && before.users === "proofadmin second" && before.plugins.includes("classic-editor") && Number(before.pictures) > 0 && before.setting.includes(domain), JSON.stringify(before));
  // So that "none in the copy" cannot pass on a search that finds nothing.
  check("its database is full of its own address", Number(named.database) > 3, JSON.stringify(named));
  const visited = await visit(domain);
  check("it answers, and its page holds its address", visited.ok && addressesOf(visited.body, domain) > 0, `HTTP ${visited.status}`);

  console.log("## A reseller that may have two websites has it");
  const made = await call("POST", "/api/v1/session/customers", { username: agency, websites: [source.account_id] });
  need("the admin makes the login", made.status === 200, `HTTP ${made.status}`);
  const granted = await call("POST", `/api/v1/session/customers/${agency}/reseller`, { customers: 1, websites: 2, plans: [plan.id] });
  check("and makes it a reseller that may have two", granted.status === 200, `HTTP ${granted.status} ${granted.text.slice(0, 200)}`);

  console.log("## An address that a copy cannot have");
  const digest = guest("digest", user);
  const same = await startCopy(source, `www.${domain}`);
  check("the form suggests a subdomain of the website's own", same.suggested === copyDomain, same.suggested);
  const facts = oneLine(await by("test-copy-form").innerText());
  check("the form says that mail is held, what can still go out, and that there is no way to put it live yet",
    facts.includes("Mail the website sends is held on the copy") && facts.includes("An order or a payment made on the copy can be real") && facts.includes("Putting a test copy live in place of the website is not in this version"), facts);
  await shoot("dialog");
  check("the website's own other address is refused", await same.press() === 409);
  await by("test-copy-domain-error").waitFor();
  console.log(`  the page says: ${oneLine(await by("test-copy-domain-error").innerText())}`);
  await shoot("dialog-refused");

  console.log("## The test copy is made, while the website is asked for its page every second");
  guest("watch-start", domain);
  const go = await startCopy(source, copyDomain);
  need("the copy starts", await go.press() === 202);
  await page.waitForURL(/\/websites\/jobs\/[0-9a-f]{32}$/);
  const jobId = page.url().split("/").pop();
  await shows("job-copy-of");
  await shoot("job-running");
  // The page is left and come back to.
  await page.goto(`${origin}/websites`);
  await page.goto(`${origin}/websites/jobs/${jobId}`);
  const job = await ended(jobId);
  const watched = values(guest("watch-stop"));
  need(`${copyDomain} is made`, job.state === "succeeded", JSON.stringify(job.error ?? ""));
  for (const step of job.steps) console.log(`  ${step.title}: ${step.message}`);
  check("the job names what was changed in the database, and how often", /Addresses changed to .* in the database/.test(job.steps.at(-1).message), job.steps.at(-1).message);
  console.log(`  the website was asked ${watched.asked} times meanwhile`);
  check("the website answered every time meanwhile", Number(watched.asked) >= 10 && watched.other === "0", JSON.stringify(watched));
  check("nothing in the website's files or database changed", guest("digest", user) === digest);
  await shows("job-succeeded");
  await shoot("job-ready");

  console.log("## What the copy holds");
  const copy = await siteOf(copyDomain);
  source = await siteOf(domain);
  const now = values(guest("state", copy.username));
  check("it is a website of its own: another account, on the same plan", copy.username !== user && copy.plan?.name === "Small", JSON.stringify(copy.plan));
  check("with the same posts, users, plugins and pictures", now.posts === before.posts && now.users === before.users && now.plugins === before.plugins && now.pictures === before.pictures, JSON.stringify(now));
  check("its WordPress has the copy's address", now.home === `http://${copyDomain}` && now.siteurl === `http://${copyDomain}`, `${now.home} ${now.siteurl}`);
  check("so has the setting, which is still whole", now.setting.replaceAll("\\/", "/") === before.setting.replaceAll("\\/", "/").replaceAll(`//${domain}`, `//${copyDomain}`).replaceAll(`/home/${user}/`, `/home/${copy.username}/`), now.setting);
  const names = values(guest("names", copy.username, domain, user));
  check("no address and no folder of the website is left in its database or files", names.database === "0" && names.files === "0", JSON.stringify(names));
  const keys = values(guest("secrets", user, copy.username));
  check("no password or key of the website is the copy's too", keys.of === "9 9" && keys.shared === "0", JSON.stringify(keys));
  check("every file is the copy's user's", now.foreign === "0", now.foreign);
  check("search engines are asked to stay away, and timed jobs do not run", now.blog_public === "0" && now.cron_off === "yes" && before.cron_off === "no", JSON.stringify(now));
  check("mail is held", guest("mail", copy.username) === "false");

  console.log("## What a visitor gets");
  const home = await visit(copyDomain);
  check("the copy answers", home.ok, `HTTP ${home.status}`);
  check("its page holds its own address and none of the website's", addressesOf(home.body, copyDomain) > 0 && addressesOf(home.body, domain) === 0, `${addressesOf(home.body, domain)} of the website`);
  check("and asks search engines to stay away", /<meta name='robots' content='[^']*noindex/.test(home.body));
  const post = (at) => visit(at, "?name=a-post-with-a-picture", "Proof text.");
  const copied = await post(copyDomain);
  const picture = /<img[^>]*src="http:\/\/[^"/]+\/([^"]+\.png)"[^>]*alt="Proof picture"/.exec(copied.body)?.[1] ?? "";
  check("so does its post", copied.ok && addressesOf(copied.body, domain) === 0, `HTTP ${copied.status}`);
  check("whose picture answers on the copy", picture !== "" && guest("page", copyDomain, picture).startsWith("200"), picture);
  const still = await visit(domain);
  check("the website answers as before, open to search engines", still.ok && addressesOf(still.body, copyDomain) === 0 && !still.body.includes("noindex"), `HTTP ${still.status}`);

  console.log("## A change on one is not on the other");
  guest("post", copy.username, "Written on the copy");
  guest("post", user, "Written on the website");
  const posts = [values(guest("state", user)).posts, values(guest("state", copy.username)).posts];
  check("a post on the copy is not on the website", !posts[0].includes("Written on the copy") && posts[1].includes("Written on the copy"), posts[0]);
  check("nor the other way round", posts[0].includes("Written on the website") && !posts[1].includes("Written on the website"), posts[1]);
  check("visitors see each where it was written", (await visit(copyDomain, "?s=Written", "Written on the copy")).ok && !(await visit(domain, "?s=Written", "Written on the website")).body.includes("Written on the copy"));

  console.log("## Both say what they are to each other");
  await page.goto(`${origin}/websites`);
  await shows("website-copy-line");
  const lines = (await by("website-copy-line").allInnerTexts()).map(oneLine);
  check("in the list", lines.includes(`Test copy of ${domain}`) && lines.includes(`Has a test copy: ${copyDomain}`), lines.join(" | "));
  await shoot("list");
  await page.goto(`${origin}/websites/sites/${copy.account_id}`);
  await shows("website-copy-of");
  check("on the copy's page", oneLine(await by("website-copy-of").innerText()) === `Test copy of ${domain}`);
  await shoot("copy");
  await page.goto(`${origin}/websites/sites/${source.account_id}`);
  await shows("website-copies");
  check("on the website's page", oneLine(await by("website-copies").innerText()) === `Has a test copy: ${copyDomain}`);

  console.log("## The number of websites a reseller may have");
  const tab = await open();
  await tab.goto(`${origin}/setup#${made.json.setup_link.split("#")[1]}`);
  const theirs = (await tab.getByTestId("customer-setup-secret").textContent()).replace(/\s+/g, "");
  await tab.getByLabel("Password", { exact: true }).fill(`qa agency ${randomBytes(12).toString("hex")}`);
  await tab.getByTestId("customer-setup-code").fill(code(theirs));
  await tab.getByTestId("customer-setup-submit").click();
  await tab.getByTestId("customer-setup-welcome").waitFor();
  const has = (await callIn(tab, "GET", "/api/v1/websites/sites")).json.sites.map((s) => s.domain).sort();
  check("the copy is on the list of the customer who has the website", JSON.stringify(has) === JSON.stringify([domain, copyDomain].sort()), has.join(", "));
  await tab.goto(`${origin}/websites/sites/${source.account_id}#test-copy`);
  await shows("test-copy-open", tab);
  await tab.getByTestId("test-copy-open").click();
  await tab.getByTestId("test-copy-allowance").waitFor();
  check("with two of its two the form starts none", await tab.getByTestId("test-copy-start").isDisabled(), oneLine(await tab.getByTestId("test-copy-allowance").innerText()));
  await tab.screenshot({ path: join(outDir, "1440-reseller-full.png") });
  const more = await callIn(tab, "POST", `/api/v1/websites/sites/${source.account_id}/copy`, { domain: halfDomain, expected_revision: source.revision });
  check("nor does the server", more.status === 409 && more.text.includes("You have 2 websites"), `HTTP ${more.status} ${more.text.slice(0, 300)}`);
  await tab.context().close();

  console.log("## An address that is taken, and too little space");
  const taken = await startCopy(source, copyDomain);
  check("the form suggests the next name", taken.suggested === halfDomain, taken.suggested);
  check("an address that another website has is refused", await taken.press() === 409);
  await by("test-copy-domain-error").waitFor();
  const raised = await call("POST", `/api/v1/websites/sites/${source.account_id}/disk`, { quota_mib: 3072, expected_revision: source.revision });
  need("the website gets more disk than its plan gives", raised.status === 200, `HTTP ${raised.status} ${raised.text.slice(0, 200)}`);
  guest("fill", user);
  source = await siteOf(domain);
  const tooLarge = await startCopy(source, halfDomain);
  need("a copy of a website with more files than the plan gives starts", await tooLarge.press() === 202);
  await page.waitForURL(/\/websites\/jobs\/[0-9a-f]{32}$/);
  const refused = await ended(page.url().split("/").pop());
  console.log(`  the page says: ${refused.error?.what} ${refused.error?.why} ${refused.error?.next}`);
  check("and is refused for its size, at the first step", refused.state === "failed" && refused.error?.why.includes("the copy's disk limit is 1 GB") && refused.steps.slice(1).every((step) => step.state === "pending" || step.state === "skipped"), JSON.stringify(refused.steps.map((step) => step.state)));
  const halfUser = refused.username || halfDomain.split(".")[0];
  nothingLeft(halfDomain, halfUser, "nothing was made for it");
  const failedAt = Date.now();
  await shows("job-failed");
  await shoot("too-large");
  guest("empty", user);

  console.log("## After a copy failed, the next copy of that website waits");
  source = await siteOf(domain);
  const soon = await call("POST", `/api/v1/websites/sites/${source.account_id}/copy`, { domain: halfDomain, expected_revision: source.revision });
  check("another copy right away is refused, and says when to try again", soon.status === 409 && soon.text.includes("failed a moment ago") && /try again after/.test(soon.text), `HTTP ${soon.status} ${soon.text.slice(0, 300)}`);
  nothingLeft(halfDomain, halfUser, "and nothing was made for it");
  // The wait is five minutes from the failure; a little more, then go on.
  const rest = 5 * 60_000 + 10_000 - (Date.now() - failedAt);
  if (rest > 0) {
    console.log(`  waiting ${Math.ceil(rest / 1000)} s for the wait after a failed copy to end`);
    await new Promise((done) => setTimeout(done, rest));
  }

  console.log("## The Panel helper is restarted in the middle of a copy");
  source = await siteOf(domain);
  const half = await startCopy(source, halfDomain);
  need("another copy starts", await half.press() === 202);
  await page.waitForURL(/\/websites\/jobs\/[0-9a-f]{32}$/);
  const halfId = page.url().split("/").pop();
  let running = await readJob(halfId);
  const copying = (j) => j.state === "running" && j.steps.at(-1).state === "running" && j.steps.at(-1).message.startsWith("Copying ");
  while (running.state === "running" && !copying(running) && Date.now() < deadline) { await sleep(500); running = await readJob(halfId); }
  need("its files and database are being copied", copying(running), JSON.stringify(running.steps.map((step) => step.state)));
  await sleep(2000);
  check("the Panel helper stops and starts again", guest("restart-broker") === "restarted");
  const broken = await ended(halfId);
  check("the job ends, and did not finish before the restart", broken.state === "failed", `${broken.state}; a copy that was ready before is no proof, so run it again`);
  console.log(`  the page says: ${broken.error?.what} ${broken.error?.why} ${broken.error?.next}`);
  check("it says why and what to do next", Boolean(broken.error?.why && broken.error?.next));
  // What it could not remove while the helper started, the panel tries again.
  let gone = false;
  for (let tries = 0; tries < 60 && !gone && Date.now() < deadline; tries++) { gone = values(guest("left", halfDomain, broken.username)).account === "no"; if (!gone) await sleep(5000); }
  nothingLeft(halfDomain, broken.username, "no half copy stays: no account, folder, database, database user or web server entry");
  check("nor is it on the list", !(await siteOf(halfDomain)));
  await shows("job-failed");
  await shoot("restarted");
  await by("back-to-source").click();
  await shows("test-copy-open");
  check("the page leads back to the website", page.url().includes(`/websites/sites/${source.account_id}`), page.url());
  check("the website and its first copy still answer", (await visit(domain)).ok && (await visit(copyDomain)).ok);

  console.log("## The website is deleted, and its copy stays");
  source = await siteOf(domain);
  const deleted = await call("POST", `/api/v1/websites/sites/${source.account_id}/delete`, { confirm_domain: domain, expected_revision: source.revision });
  check("the website is deleted", deleted.status === 200, `HTTP ${deleted.status} ${deleted.text.slice(0, 200)}`);
  check("its copy answers as before, with its pictures", (await visit(copyDomain)).ok && guest("page", copyDomain, picture).startsWith("200"));
  await page.goto(`${origin}/websites/sites/${copy.account_id}`);
  await shows("website-copy-of");
  check("and says what it was a copy of", oneLine(await by("website-copy-of").innerText()) === `Test copy of ${domain} (deleted)`, oneLine(await by("website-copy-of").innerText()));
} catch (error) {
  check("the run finishes", false, error.stack);
  await page.screenshot({ path: join(outDir, "failed-run.png"), fullPage: true }).catch(() => {});
}
clearTimeout(watchdog);
check("no page errors", errors.length === 0, errors.join("; "));
try {
  console.log("## The websites are deleted");
  page = await admins.newPage(); // the run's own may be closed
  await page.goto(origin + "/");
  // A website still being made is let finish, for a while.
  for (let tries = 0; tries < 60; tries++) {
    const jobs = (await call("GET", "/api/v1/websites/jobs")).json?.jobs ?? [];
    if (!jobs.some((j) => j.state === "running")) break;
    await sleep(5000);
  }
  const mine = [copyDomain, halfDomain, domain];
  for (const name of mine) for (let tries = 0; tries < 12; tries++) {
    const left = await siteOf(name);
    if (!left) break;
    const answer = await call("POST", `/api/v1/websites/sites/${left.account_id}/delete`, { confirm_domain: name, expected_revision: left.revision });
    if (answer.status !== 409) break;
    await sleep(10_000);
  }
  const listed = (await call("GET", "/api/v1/websites/sites")).json?.sites;
  check("no website of this run is left", Array.isArray(listed) && !listed.some((s) => mine.includes(s.domain)));
} catch (error) {
  check("no website of this run is left", false, `${error.message}; the guest script tries again`);
} finally {
  await browser.close();
}
const failures = checks.filter((ok) => !ok).length;
console.log(`${checks.length - failures} passed, ${failures} failed`);
process.exit(failures ? 1 : 0);
