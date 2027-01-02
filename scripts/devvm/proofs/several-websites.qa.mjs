// Several websites at once from the admin's Websites list, run by
// `proof.sh several-websites` against a panel in the dev VM that runs as
// sifpanel with the real broker, MariaDB and OpenLiteSpeed. An admin makes
// three PHP websites, ticks two and suspends them with one reason, resumes
// them, puts all three on a plan, gives two another PHP version, and takes the
// list as a file. What the server does is read from the server: each website's
// page over http, the limits systemd enforces for its account, and the PHP
// version its own script answers with. Screenshots at 1440 and 390 px; no
// page may scroll sideways. However it ends, it deletes the three websites.
// It prints no key, password or code.
//   node several-websites.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> <chrome or ""> <https-origin> <guest-command>
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin, guestCommand] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const base = httpsOrigin || origin;
const host = new URL(base).hostname;
const domain = makeSite.replace(/^make:/, "");
const domains = [`one-${domain}`, `two-${domain}`, `three-${domain}`];
const checks = [], errors = [];
const check = (name, ok, detail = "") => { checks.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const guest = (...words) => execFileSync(guestCommand, words, { encoding: "utf8", timeout: 300_000 }).trim();

// RFC 6238 with the panel's parameters, to act as the authenticator app.
function totp(secret, counter) {
  let bits = "";
  for (const c of secret) bits += "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0");
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(counter));
  const h = createHmac("sha1", Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)))).update(msg).digest();
  return String((h.readUInt32BE(h[h.length - 1] & 15) & 0x7fffffff) % 1000000).padStart(6, "0");
}
// A code works once; two seconds late, for a VM clock a little behind.
let last = 0;
async function code(secret) {
  const now = () => Math.floor((Date.now() - 2000) / 30000);
  const next = Math.max(now(), last + 1);
  while (next > now()) await sleep(500);
  last = next;
  return totp(secret, next);
}

// The panel without a browser: makes the websites and reads what it holds.
const admin = { cookie: "", csrf: "" };
async function call(method, path, body) {
  const response = await fetch(origin + path, { method, headers: { "Content-Type": "application/json", Origin: origin, ...(admin.cookie ? { Cookie: admin.cookie, "X-CSRF-Token": admin.csrf } : {}) }, body: method === "GET" ? undefined : JSON.stringify(body ?? {}) });
  const cookie = response.headers.get("set-cookie");
  if (cookie) admin.cookie = cookie.split(";")[0];
  const value = await response.json().catch(() => ({}));
  if (value?.csrf_token) admin.csrf = value.csrf_token;
  return { status: response.status, value };
}
// A version in a list to choose from: one without security fixes says so.
// The dates are php.net's, for the versions that ended before this was written.
const ended = ["7.4", "8.0", "8.1", "8.2"];
const phpLabel = (version) => `PHP ${version}${ended.includes(version) ? " (no more security fixes)" : ""}`;
const listed = async () => (await call("GET", "/api/v1/websites/sites")).value.sites?.filter((site) => domains.includes(site.domain)) ?? [];
const states = async () => { const all = await listed(); return domains.map((name) => all.find((site) => site.domain === name)?.state).join(); };
async function until(what, seconds, read) {
  const since = Date.now();
  while (Date.now() - since < seconds * 1000) { if (await read()) return true; await sleep(3000); }
  console.log(`  gave up after ${seconds} s waiting for ${what}`);
  return false;
}

const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", `--host-resolver-rules=MAP ${host} 127.0.0.1`] });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2, ignoreHTTPSErrors: Boolean(httpsOrigin), acceptDownloads: true });
const page = await context.newPage();
page.setDefaultTimeout(180_000);
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|503)\b/.test(m.text())) errors.push(`console: ${m.text()} ${new Date().toISOString().slice(11, 19)}`); });
const by = (id) => page.getByTestId(id);
const row = (name) => page.locator(`[data-testid="website-row"][data-domain="${name}"]`);
const active = () => page.evaluate(() => document.activeElement?.getAttribute("data-testid"));

async function shoot(name) {
  for (const [width, height] of [[390, 844], [1440, 900]]) {
    await page.setViewportSize({ width, height });
    await sleep(600);
    const wide = await page.evaluate(() => Math.max(0, ...[document.documentElement, ...document.querySelectorAll('[role="dialog"]')].map((e) => e.scrollWidth - e.clientWidth)));
    check(`${name} fits at ${width} px`, wide <= 1, `${wide} px too wide`);
    await page.screenshot({ path: join(outDir, `${width}-${name}.png`) });
  }
}

try {
  step("1. Three websites and two plans");
  check("the access key signs in on the server", (await call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const password = `proof ${randomBytes(12).toString("hex")}`, secret = (await call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret;
  check("the admin is set up", (await call("POST", "/api/v1/session/setup/admin", { username: "admin", password, totp_code: await code(secret) })).status < 300);
  for (const name of domains) {
    let { job } = (await call("POST", "/api/v1/websites/php", { domain: name, php_version: "8.3", database: "none" })).value;
    for (const since = Date.now(); job && !["succeeded", "failed"].includes(job.state) && Date.now() - since < 15 * 60_000;) { await sleep(3000); job = (await call("GET", `/api/v1/websites/jobs/${job.id}`)).value.job; }
    if (!check(`${name} is made`, job?.state === "succeeded", JSON.stringify(job ?? {}).slice(0, 300))) throw new Error("no website to go on with");
  }
  await page.goto(`${base}/customers/plans`);
  await page.getByLabel("Username", { exact: true }).fill("admin");
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByLabel("6-digit code", { exact: true }).fill(await code(secret));
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  for (const [name, values] of [["Small", { disk: "1", processes: "60", memory: "1", cpu: "1" }], ["Large", { disk: "6", processes: "150", memory: "2", cpu: "2" }]]) {
    await by("new-plan").click();
    await by("plan-form").getByText("More limits").click(); // Processes is under it
    for (const [field, value] of Object.entries({ name, ...values })) await by(`plan-${field}`).fill(value);
    await by("save-plan").click();
    await page.locator(`[data-testid="plan"][data-plan="${name}"]`).waitFor();
  }
  const answers = async () => domains.map((name) => guest("page", name));
  const open = await answers();
  check("a visitor gets each website's own page", open.every((text) => text.length > 0 && !/suspended|unavailable|error/i.test(text.slice(0, 400))), open.map((text) => text.slice(0, 120)).join(" | "));

  step("2. Two are ticked and suspended with one reason");
  // The VM may hold websites of other proofs: the search keeps them out of
  // what "every website in this list" ticks.
  await page.goto(`${base}/websites?q=${domain}`);
  await row(domains[2]).waitFor();
  check("the list shows the three", await by("website-row").count() === 3, String(await by("website-row").count()));
  check("there is no bar before a website is ticked", await by("several-bar").count() === 0);
  await row(domains[0]).getByTestId("tick-website").click();
  await row(domains[1]).getByTestId("tick-website").click();
  check("the bar counts them", await by("several-text").innerText() === "2 websites ticked", await by("several-text").innerText());
  await shoot("two-ticked");
  await by("websites-search").fill(domains[2]);
  await page.waitForFunction(() => document.querySelectorAll('[data-testid="website-row"]').length === 1);
  check("a search hides them and keeps them ticked", await by("several-text").innerText() === "2 websites ticked, 2 not in this list", await by("several-text").innerText());
  await by("websites-search").fill(domain);
  await row(domains[0]).waitFor();
  await by("several-suspend").click();
  await by("customer-websites-dialog").getByRole("textbox").fill("Invoice 1042 is unpaid");
  await shoot("suspend-question");
  await page.getByRole("button", { name: "Suspend 2 websites", exact: true }).click();
  await by("customer-websites-close").waitFor({ timeout: 600_000 });
  await shoot("suspend-report");
  await by("customer-websites-close").click();
  await by("customer-websites-notice").waitFor();
  check("the page says both are suspended", (await by("customer-websites-notice").innerText()).trim() === "Suspended both websites.", await by("customer-websites-notice").innerText());
  // The focus goes back once the dialog has faded out, after the notice.
  await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "tick-all", null, { timeout: 10_000 }).catch(() => {});
  check("the ticks are gone, and the focus is over the list", await by("several-bar").count() === 0 && await active() === "tick-all", String(await active()));
  check("the server has two suspended and one live", await states() === "suspended,suspended,active", await states());
  check("each keeps the reason", (await listed()).filter((site) => site.suspension?.reason === "Invoice 1042 is unpaid").length === 2);
  const closed = await answers();
  check("a visitor no longer gets the two, and still gets the third", closed[0] !== open[0] && closed[1] !== open[1] && closed[2] === open[2], closed.map((text) => text.slice(0, 120)).join(" | "));

  step("3. A plan for all three while two are suspended");
  await by("tick-all").click();
  check("the box over the list ticks all three", await by("several-text").innerText() === "3 websites ticked", await by("several-text").innerText());
  await by("several-plan").click();
  await by("several-plan-select").selectOption({ label: "Large" });
  const left = by("several-plan-row").filter({ hasText: "Left out" });
  check("the suspended ones are left out, with why: the plan has another disk limit", await left.count() === 2 && /only change while it is live/.test(await left.first().innerText()), String(await left.count()));
  check("the button names the one that changes", await by("several-plan-confirm").innerText() === "Change the plan of 1 website", await by("several-plan-confirm").innerText());
  await shoot("plan-left-out");
  await by("several-plan-cancel").click();
  await by("several-plan-dialog").waitFor({ state: "detached" });

  step("4. Both are resumed");
  await by("several-resume").click();
  await page.getByRole("button", { name: "Resume 2 websites", exact: true }).click();
  await by("customer-websites-close").waitFor({ timeout: 600_000 });
  await by("customer-websites-close").click();
  await by("customer-websites-notice").waitFor();
  check("the server has all three live", await states() === "active,active,active", await states());
  const again = await answers();
  check("a visitor gets each website's own page again", again.every((text, n) => text === open[n]), again.map((text) => text.slice(0, 120)).join(" | "));

  step("5. All three go on a plan");
  if (await by("several-bar").count() === 0) await by("tick-all").click();
  await by("several-plan").click();
  await by("several-plan-select").selectOption({ label: "Large" });
  await shoot("plan-question");
  await by("several-plan-confirm").click();
  await by("several-plan-close").waitFor({ timeout: 900_000 });
  await shoot("plan-report");
  const said = (await by("several-plan-finished").innerText()).trim();
  check("the report says all three are on it", said === "All 3 websites are on Large now.", said);
  await by("several-plan-close").click();
  await by("several-plan-dialog").waitFor({ state: "detached" });
  for (const name of domains) {
    const site = (await listed()).find((one) => one.domain === name), enforced = `${guest("limits", site.username)}\n`;
    check(`${name}: the server enforces the plan's processes, memory and CPU`, enforced.includes("TasksMax=150\n") && enforced.includes(`MemoryMax=${2 * 1024 ** 3}\n`) && enforced.includes("CPUQuotaPerSecUSec=2s\n"), enforced);
    const held = (await call("GET", `/api/v1/websites/sites/${site.account_id}`)).value;
    check(`${name}: its disk limit is 6 GB, and it is on the plan`, held.quota_mib === 6144 && held.plan?.name === "Large" && held.plan?.standing === "same", `${held.quota_mib} ${JSON.stringify(held.plan)}`);
  }
  check("the list shows the plan on each row", (await by("website-plan").allInnerTexts()).every((text) => text === "Large"), (await by("website-plan").allInnerTexts()).join());

  step("6. Two of the three get another PHP version");
  let versions = (await call("GET", "/api/v1/websites/php-versions")).value.installed ?? [];
  // The installer puts in 8.3 only.
  if (versions.join() === "8.3") versions = (await call("POST", "/api/v1/websites/php-versions", { version: "8.4" })).value.installed ?? versions;
  const other = versions.find((version) => version !== "8.3" && !ended.includes(version)) ?? versions.find((version) => version !== "8.3");
  check("the server has a PHP version beside 8.3 to change to", Boolean(other), versions.join());
  if (other) {
    const runs = async () => { const all = await listed(); return domains.map((name) => guest("php", name, all.find((site) => site.domain === name).username)); };
    const first = await runs();
    check("each website runs PHP 8.3", first.every((version) => version.startsWith("8.3.")), first.join());
    if (await by("several-bar").count() === 0) await by("tick-all").click();
    await by("several-php").click();
    await by("several-php-select").selectOption({ label: phpLabel(other) });
    check("only the versions the server has are offered", (await by("several-php-select").locator("option").allInnerTexts()).slice(1).join() === versions.map(phpLabel).join());
    await page.locator(`[data-testid="several-php-row"][data-domain="${domains[2]}"]`).getByRole("checkbox").click();
    check("the button names the two that are still ticked", await by("several-php-confirm").innerText() === "Change PHP on 2 websites", await by("several-php-confirm").innerText());
    await shoot("php-question");
    await by("several-php-confirm").click();
    await by("several-php-close").waitFor({ timeout: 900_000 });
    await shoot("php-report");
    const told = (await by("several-php-finished").innerText()).trim();
    check("the report says both run it, and that one was left out", told === `Both websites run PHP ${other} now. 1 ticked website was left out.`, told);
    await by("several-php-close").click();
    await by("several-php-dialog").waitFor({ state: "detached" });
    const then = await runs();
    check("the two answer with the new version, and the third with its own", then[0].startsWith(`${other}.`) && then[1].startsWith(`${other}.`) && then[2] === first[2], then.join());
    check("their plan and disk limit are as they were", (await listed()).every((site) => site.plan?.name === "Large" && site.plan?.standing === "same"), JSON.stringify((await listed()).map((site) => site.plan)));
    await by("websites-sort").selectOption("php");
    await page.waitForURL(/sort=php/);
    const order = await by("website-row").evaluateAll((rows) => rows.map((one) => one.dataset.domain)), last = Number(other) < 8.3 ? order[2] : order[0];
    check("the order Oldest PHP version puts 8.3 where it belongs", last === domains[2], order.join());
    await shoot("by-php");
  }

  step("7. A PHP version without security fixes is marked");
  await page.goto(`${base}/websites/new`);
  await by("new-website-more").waitFor();
  const php = by("php-version-select");
  if (!await php.isVisible()) await by("new-website-more").locator("summary").first().click();
  await page.waitForFunction(() => [...document.querySelectorAll('[data-testid="php-version-select"] option')].some((o) => o.dataset.state === "installed"));
  const offers = await php.locator("option").allInnerTexts();
  check("New website marks 8.1 and 8.2, and not 8.3 and 8.4", offers.length === 4 && offers.every((text) => text.includes("no more security fixes") === /^PHP 8\.[12]\b/.test(text)), offers.join());
  check("it starts with one that still gets them", await php.inputValue() === "8.3" && await by("php-version-ended").count() === 0, await php.inputValue());
  await php.selectOption("8.1");
  const note = (await by("php-version-ended").innerText()).trim();
  check("choosing 8.1 says since when, and it stays a choice", /^PHP 8\.1 gets no more security fixes: they ended on .*2025\. Choose it only for an old website/.test(note) && await php.inputValue() === "8.1", note);
  await by("php-version-hint").scrollIntoViewIfNeeded();
  await shoot("new-website-old-php");
  await php.selectOption("8.3");
  if (!versions.includes("8.1")) versions = (await call("POST", "/api/v1/websites/php-versions", { version: "8.1" })).value.installed ?? versions;
  const third = (await listed()).find((site) => site.domain === domains[2]);
  const moved = await call("POST", `/api/v1/websites/sites/${third.account_id}/php`, { php_version: "8.1", expected_revision: third.revision });
  check("the third website runs PHP 8.1", moved.status === 200 && moved.value.php_version === "8.1", `HTTP ${moved.status}`);
  await page.goto(`${base}/websites/sites/${third.account_id}`);
  const health = page.locator('[data-testid="health-line"]', { hasText: "PHP version" });
  await health.waitFor();
  check("its Overview says it under what needs attention", (await health.innerText()).includes("PHP 8.1 gets no more security fixes"), await health.innerText());
  await shoot("overview-old-php");
  await health.getByTestId("health-fix").click();
  await by("php-ended").waitFor();
  check("and so do its Settings", (await by("php-ended").innerText()).startsWith("PHP 8.1 gets no more security fixes"), await by("php-ended").innerText());
  await shoot("settings-old-php");
  await page.goto(`${base}/websites`);
  await row(domains[0]).waitFor();

  step("8. The order, and the list as a file");
  await by("websites-sort").selectOption("name");
  await page.waitForURL(/sort=name/);
  const names = await by("website-row").evaluateAll((rows) => rows.map((one) => one.dataset.domain));
  check("by name", names.join() === [...domains].sort().join(), names.join());
  await page.reload();
  await row(domains[0]).waitFor();
  check("a reload keeps the order", (await by("website-row").evaluateAll((rows) => rows.map((one) => one.dataset.domain))).join() === names.join());
  const [file] = await Promise.all([page.waitForEvent("download"), by("websites-download").click()]);
  const lines = readFileSync(await file.path(), "utf8").trim().split("\r\n");
  check("the file has a line for each, in the list's order, with its plan", lines.length === 4 && lines.slice(1).every((line, n) => line.startsWith(`${names[n]},`) && line.includes(",Live,") && line.includes(",Large,")), lines.join(" | ").slice(0, 500));
  await shoot("by-name");
} catch (error) {
  check("the script ran to its end", false, String(error.stack ?? error).slice(0, 700));
  await page.screenshot({ path: join(outDir, "stopped.png") }).catch(() => {});
}
check("no page error and no unexpected message in the browser", errors.length === 0, errors.slice(0, 3).join(" | ").slice(0, 400));
await browser.close();

step("9. The three websites are deleted");
await until("the websites' jobs to end", 900, async () => !(await call("GET", "/api/v1/websites/jobs")).value.jobs?.some((job) => domains.includes(job.domain) && job.state === "running")).catch(() => false);
for (const site of await listed().catch(() => [])) {
  const gone = await call("POST", `/api/v1/websites/sites/${site.account_id}/delete`, { confirm_domain: site.domain, expected_revision: site.revision }).catch((error) => ({ status: 0, value: { error: error.message } }));
  check(`${site.domain} is deleted`, gone.status >= 200 && gone.status < 300, `HTTP ${gone.status} ${JSON.stringify(gone.value).slice(0, 200)}`);
}
check("none is left in the list", (await listed().catch(() => [{}])).length === 0);
const failed = checks.filter((ok) => !ok).length;
console.log(`\n${checks.length - failed} passed, ${failed} failed`);
process.exit(failed ? 1 : 0);
