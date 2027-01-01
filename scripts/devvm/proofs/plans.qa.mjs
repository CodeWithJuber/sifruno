// Browser checks of named plans, run by `proof.sh plans` against a real panel,
// broker, MariaDB and OpenLiteSpeed in the dev VM: two plans made on the Plans
// page, a website made with one, moved to the other, and a changed plan applied
// to it. What the server enforces is read from the account's systemd slice. It
// also tries a plan with less disk than the website uses, and deleting a plan in
// use. Then the plan leaves tools out, and the panel is viewed as the website's
// customer. Screenshots at 1440 and 390 px; no page may scroll sideways. However it
// ends, a failed step or Ctrl-C included, it deletes the website and the file
// it filled the disk with: the VM's /home is then as it was.
//   node plans.qa.mjs <origin> <key-file> <out-dir> <domain> <guest-command> [chrome]
// guest-command reads an account's slice, or fills or empties its folder.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, domain, guestCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const run = Date.now().toString(36).slice(-5);
const adminPassword = `qa plans ${randomBytes(12).toString("hex")}`;
const checks = [], errors = [];
const check = (name, ok, detail = "") => { checks.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const guest = (...words) => execFileSync(guestCommand, words, { encoding: "utf8", timeout: 600_000 }).trim();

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

const browser = await chromium.launch({ headless: true, handleSIGINT: false, handleSIGTERM: false, handleSIGHUP: false, ...(chrome ? { executablePath: chrome } : {}) });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
let page = await context.newPage();
// Being stopped is a failed step like any other: the page is gone, the step
// that needs it fails, and the end of the run cleans up. tee may be gone too.
for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) process.on(signal, () => { console.log(`  stopped by ${signal}`); void page.close(); });
process.stdout.on("error", () => {});
page.setDefaultTimeout(60_000);
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422)\b/.test(m.text())) errors.push(`console: ${m.text()} ${new Date().toISOString().slice(11, 19)} ${m.location().url}`); });
const by = (id) => page.getByTestId(id);

const call = (method, url, body) => page.evaluate(async ({ method, url, body }) => {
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
const siteOf = async (id) => (await call("GET", `/api/v1/websites/sites/${id}`)).json;
async function until(what, seconds, read) {
  const since = Date.now();
  while (Date.now() - since < seconds * 1000) {
    if (await read()) return true;
    await sleep(3000);
  }
  console.log(`  gave up after ${seconds} s waiting for ${what}`);
  return false;
}

// One screen at both widths: a screenshot each, and no sideways scrolling.
async function shoot(name) {
  for (const [width, height] of [[390, 844], [1440, 900]]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(() => scrollTo(0, 0)); // or the sticky bar lands in the middle of the picture
    await sleep(600);
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    check(`${name} fits at ${width} px`, wide <= 1, `${wide} px too wide`);
    await page.screenshot({ path: join(outDir, `${width}-${name}.png`), fullPage: true });
  }
}

try {
  console.log("## The admin signs in");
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
  await by("signed-in-as").waitFor({ timeout: 180_000 });
  check("the admin is signed in", true);

  const starter = `Proof Starter ${run}`, business = `Proof Business ${run}`;
  const card = (name) => page.locator(`[data-testid="plan"][data-plan="${name}"]`);
  const fillPlan = async (values) => { for (const [field, value] of Object.entries(values)) await by(`plan-${field}`).fill(value); };

  console.log("## Two plans");
  await page.goto(`${origin}/customers/plans`);
  for (const [name, values] of [
    [starter, { disk: "2", processes: "60", memory: "1", cpu: "1", speed: "20", operations: "500" }],
    [business, { disk: "4", processes: "120", memory: "2", cpu: "2", speed: "40", operations: "1000" }],
  ]) {
    await by("new-plan").click();
    await by("plan-form").getByText("More limits").click();
    await fillPlan({ name, ...values });
    await by("save-plan").click();
    await card(name).waitFor();
  }
  await shoot("plans");

  console.log("## A website made with a plan");
  await page.goto(`${origin}/websites/new`);
  await page.getByRole("radio", { name: /PHP website/ }).click();
  await page.locator("#nw-domain").fill(domain);
  await by("plan-choice").selectOption({ label: starter });
  await shoot("new-website-plan");
  await by("create-website").click();
  let site;
  await until(`${domain} to be made`, 900, async () => {
    site = (await call("GET", "/api/v1/websites/sites")).json?.sites.find((s) => s.domain === domain);
    return Boolean(site);
  });
  if (!check("the website is made", site)) throw new Error("no website to go on with");
  const id = site.account_id, user = site.username;
  // What systemd enforces for the account, one Name=value a line.
  const slice = () => `${guest("slice", user)}\n`;
  const enforced = async (name, tasks, memoryGiB, cpu, diskMiB) => {
    const read = slice(), now = await siteOf(id);
    console.log(`  ${read.replaceAll("\n", "; ")}; disk ${now.quota_mib} MiB`);
    check(`${name}: the server enforces its processes, memory and CPU`, read.includes(`TasksMax=${tasks}\n`) && read.includes(`MemoryMax=${memoryGiB * 1024 ** 3}\n`) && read.includes(`CPUQuotaPerSecUSec=${cpu}s`), read);
    check(`${name}: its disk limit is ${diskMiB} MiB`, now.quota_mib === diskMiB, String(now.quota_mib));
  };
  await until("the job to finish", 300, async () => (await siteOf(id)).quota_mib === 2048);
  await enforced("the new website", 60, 1, 1, 2048);

  console.log("## Moved to the other plan on its Settings");
  const settings = `${origin}/websites/sites/${id}/settings`;
  const choose = async (name) => {
    await page.goto(settings);
    await by("change-plan").click();
    await by("site-plan-select").selectOption({ label: name });
    await by("site-plan-save").click();
  };
  await choose(business);
  await by("site-plan-outcome").waitFor({ timeout: 300_000 });
  await enforced("after the move", 120, 2, 2, 4096);
  await shoot("site-plan");

  console.log("## The plan's websites in the Websites list");
  await page.goto(`${origin}/customers/plans`);
  await card(business).getByTestId("plan-websites").locator("button, summary").first().click();
  await card(business).getByTestId("plan-websites-list").click();
  await by("websites-plan-filter").waitFor();
  const listed = () => by("website-plan").allInnerTexts();
  check("Plans opens the list with only the websites of that plan", (await listed()).length === 1 && (await listed())[0] === business && await page.getByRole("link", { name: domain, exact: true }).count() === 1, (await listed()).join());
  await shoot("websites-of-a-plan");
  await page.goto(`${origin}/websites?plan=${encodeURIComponent(starter)}`);
  await by("websites-clear-empty").waitFor();
  check("a plan that no website is on any more says so", (await page.locator("main").innerText()).includes(`the plan ${starter}`));

  console.log("## A changed plan, applied from the Plans page");
  await page.goto(`${origin}/customers/plans`);
  await card(business).getByTestId("plan-actions").click();
  await by("edit-plan").click();
  await fillPlan({ memory: "3" });
  await by("save-plan").click();
  await card(business).getByTestId("plan-difference").waitFor();
  check("saving the plan changed no website", slice().includes(`MemoryMax=${2 * 1024 ** 3}\n`), slice());
  await shoot("plan-differs");
  await card(business).getByTestId("review-plan").click();
  await by("apply-now").click();
  await by("apply-finished").filter({ hasText: "now" }).waitFor({ timeout: 300_000 });
  await shoot("plan-applied");
  await enforced("after Apply", 120, 3, 2, 4096);

  console.log("## A plan with less disk than the website uses");
  guest("fill", user);
  await choose(starter);
  await by("site-plan-change-problem").waitFor({ timeout: 300_000 });
  await shoot("plan-refused");
  await enforced("after the refusal", 120, 3, 2, 4096);
  guest("empty", user);

  console.log("## A plan in use is kept");
  await page.goto(`${origin}/customers/plans`);
  await card(business).getByTestId("plan-actions").click();
  await by("delete-plan").click();
  await by("confirm-delete-plan").click();
  await by("delete-plan-problem").waitFor();
  check("the answer names the website", (await by("delete-plan-problem").innerText()).includes(domain));
  await shoot("plan-in-use");

  console.log("## What the plan's customers can use");
  const customer = `plans-${run}`, api = `/api/v1/websites/sites/${id}`;
  const made = await call("POST", "/api/v1/session/customers", { username: customer, websites: [id] });
  check("the website has a customer", made.status < 300, `HTTP ${made.status} ${made.text.slice(0, 200)}`);
  // Every page's own read, by the plan's word for the tool.
  const reads = { files: `${api}/files?path=public_html`, git: `${api}/git`, dns: `${api}/dns`, email: `${api}/email`, databases: `${api}/databases`, cron: `${api}/cron`, logs: `${api}/logs/access` };
  const answers = async () => Object.fromEntries(await Promise.all(Object.entries(reads).map(async ([tool, url]) => { const r = await call("GET", url); return [tool, { status: r.status, words: r.json?.detail ?? "" }]; })));
  const left = ["git", "dns", "email", "cron"], words = "This website's plan does not include that. Ask your host if you need it.";
  const refusedIn = (got) => Object.entries(got).filter(([, a]) => a.status === 403 && a.words === words).map(([tool]) => tool);
  const view = async () => { const r = await call("POST", "/api/v1/session/view-as", { username: customer }); await page.goto(`${origin}/websites/sites/${id}`); await by("website-tools").waitFor(); return r.status; };
  const back = async () => (await call("POST", "/api/v1/session/view-as/end", {})).status;
  const before = await answers();
  check("the panel answers every one of these reads for the admin", Object.values(before).every((a) => a.status === 200), JSON.stringify(before));
  check("viewing as the customer begins", await view() === 200);
  const whole = await answers();
  check("with nothing left out the customer has them all", Object.values(whole).every((a) => a.status === 200), JSON.stringify(whole));
  await back();
  await page.goto(`${origin}/customers/plans`);
  await card(business).getByTestId("plan-actions").click();
  await by("edit-plan").click();
  for (const tool of left) await by("plan-tools").locator(`[data-tool="${tool}"]`).click();
  await shoot("plan-tools");
  await by("save-plan").click();
  await card(business).getByTestId("plan-left-out").waitFor();
  check("the plan names what it leaves out", await card(business).getByTestId("plan-left-out").innerText() === "Not included: Deploy from Git, DNS records, Email, Cron jobs.", await card(business).getByTestId("plan-left-out").innerText());
  check("the website's limits are as they were", slice().includes(`MemoryMax=${3 * 1024 ** 3}\n`) && (await siteOf(id)).quota_mib === 4096);
  const own = await answers();
  check("the admin keeps every tool", Object.values(own).every((a) => a.status === 200), JSON.stringify(own));
  await view();
  const less = await answers();
  check("the server refuses the customer those four, in the plan's words, and answers the rest", JSON.stringify(refusedIn(less)) === JSON.stringify(left) && Object.entries(less).every(([tool, a]) => left.includes(tool) || a.status === 200), JSON.stringify(less));
  const change = await call("POST", `${api}/cron`, { jobs: [], expected_revision: 0 });
  check("and a change as well as a read", change.status === 403 && change.json?.detail === words, `HTTP ${change.status} ${change.text.slice(0, 200)}`);
  const tiles = await by("website-tools").locator("a").allInnerTexts(), menu = await page.locator("nav a").allInnerTexts();
  check("the customer's panel has no such tool", !tiles.some((t) => /Git|DNS|Mailboxes|Forwarders|Cron/.test(t)) && tiles.some((t) => /File manager/.test(t)) && tiles.some((t) => /Databases/.test(t)), tiles.join(", "));
  check("nor such a page in its menu", !menu.some((t) => /^(Email|Cron jobs)$/.test(t.trim())) && menu.some((t) => t.trim() === "Files"), menu.join(", "));
  await shoot("customer-panel-less");
  await page.goto(`${origin}/websites/sites/${id}/email`);
  await by("site-tab-not-in-plan").waitFor();
  await shoot("customer-not-in-plan");
  await back();
  await page.goto(`${origin}/customers/plans`);
  await card(business).getByTestId("plan-actions").click();
  await by("edit-plan").click();
  await by("plan-tools").locator('[data-tool="email"]').click();
  await by("save-plan").click();
  await card(business).getByTestId("plan-left-out").filter({ hasNotText: "Email" }).waitFor();
  await view();
  const again = await answers();
  check("a tool put back is there from the next request on", again.email.status === 200 && JSON.stringify(refusedIn(again)) === JSON.stringify(["git", "dns", "cron"]), JSON.stringify(again));
  await back();

  console.log("## How many its customers can have");
  const count = async (field, n) => { await by("plan-counts-fields").locator("input").nth(field).fill(n); };
  const numbers = async (list) => {
    await page.goto(`${origin}/customers/plans`);
    await card(business).getByTestId("plan-actions").click();
    await by("edit-plan").click();
    for (const [i, n] of list.entries()) await count(i, n);
  };
  const databases = async () => (await call("GET", `${api}/databases`)).json?.databases?.length;
  const has = await databases();
  await numbers(["", "0", ""]);
  await by("save-plan").click();
  check("0 is refused in the form, with how to give none", (await by("plan-counts-fields").innerText()).includes("untick “Databases” below"), await by("plan-counts-fields").innerText());
  await shoot("plan-counts-form");
  await count(1, String(has + 1));
  await count(2, "1");
  await by("plan-traffic_gib").fill("1");
  await by("save-plan").click();
  await card(business).getByTestId("plan-counts").waitFor();
  const sentence = await card(business).getByTestId("plan-counts").innerText();
  const dbs = has + 1 === 1 ? "1 database" : `${has + 1} databases`;
  check("the plan says its numbers", sentence === `1 GB of traffic a month. Up to ${dbs} and 1 extra domain on a website.`, sentence);
  check("and the website's own limits are as they were", slice().includes(`MemoryMax=${3 * 1024 ** 3}\n`) && (await siteOf(id)).quota_mib === 4096);
  await view();
  const first = await call("POST", `${api}/databases`, { name_suffix: `one${run}` });
  check("the customer makes the last database the plan allows", first.status < 300 && await databases() === has + 1, `HTTP ${first.status} ${first.text.slice(0, 200)}`);
  const second = await call("POST", `${api}/databases`, { name_suffix: `two${run}` });
  const full = `This website's plan allows ${dbs}, and it has ${has + 1}, so nothing was added. Remove one you do not need, or ask your host for a larger plan.`;
  check("one more is refused, in words, and none is made", second.status === 409 && second.json?.detail === full && await databases() === has + 1, `HTTP ${second.status} ${second.text.slice(0, 200)}`);
  const alias = await call("POST", `${api}/domain-add`, { domain: `extra1.${domain}`, expected_revision: (await siteOf(id)).revision });
  check("the customer adds the one extra domain", alias.status < 300, `HTTP ${alias.status} ${alias.text.slice(0, 200)}`);
  const www = await call("POST", `${api}/domain-add`, { domain: `www.extra1.${domain}`, expected_revision: (await siteOf(id)).revision });
  check("the same one with www is no second domain", www.status < 300, `HTTP ${www.status} ${www.text.slice(0, 200)}`);
  const more = await call("POST", `${api}/domain-add`, { domain: `extra2.${domain}`, expected_revision: (await siteOf(id)).revision });
  check("a second one is refused", more.status === 409 && /allows 1 extra domain, and it has 1/.test(more.json?.detail ?? ""), `HTTP ${more.status} ${more.text.slice(0, 200)}`);
  await page.goto(`${origin}/websites/sites/${id}`);
  await by("usage-traffic").waitFor();
  check("the customer sees the traffic beside the plan's", /of 1\s?GB in /.test(await by("usage-traffic").innerText()), await by("usage-traffic").innerText());
  await page.goto(`${origin}/websites/sites/${id}/databases`);
  await by("plan-room").waitFor();
  check("the page says the plan is full, and its button is off", /and it has \d+\. To add another, remove one you do not need, or ask/.test(await by("plan-room").innerText()) && await by("open-new-database").isDisabled(), await by("plan-room").innerText());
  await shoot("customer-plan-full");
  await page.goto(`${origin}/websites/sites/${id}/domains`);
  await by("plan-room").waitFor();
  check("so does the Domains page", /allows 1 extra domain, and it has 1/.test(await by("plan-room").innerText()), await by("plan-room").innerText());
  await back();
  const mine = await call("POST", `${api}/databases`, { name_suffix: `two${run}` });
  check("the admin adds one more all the same", mine.status < 300 && await databases() === has + 2, `HTTP ${mine.status} ${mine.text.slice(0, 200)}`);
  await numbers(["", "", ""]);
  await by("plan-traffic_gib").fill("");
  await by("save-plan").click();
  await by("plan-form").waitFor({ state: "detached" });
  check("empty fields take the numbers away", await card(business).getByTestId("plan-counts").count() === 0);
  await view();
  const free = await call("POST", `${api}/databases`, { name_suffix: `three${run}` });
  check("and the customer adds another", free.status < 300 && await databases() === has + 3, `HTTP ${free.status} ${free.text.slice(0, 200)}`);
  await back();
  check("the customer is deleted", (await call("POST", `/api/v1/session/customers/${customer}/delete`, {})).status < 300);
} catch (error) {
  check("the run finishes", false, error.stack);
  await page.screenshot({ path: join(outDir, "failed.png"), fullPage: true }).catch(() => {});
}
check("no page errors", errors.length === 0, errors.join("; "));
try {
  console.log("## The website is deleted");
  page = await context.newPage(); // the run's own may be closed
  await page.goto(origin + "/");
  // A run that stopped while it viewed the panel as the customer may not
  // delete anything there. Answers the same when nobody is viewed.
  await call("POST", "/api/v1/session/view-as/end", {});
  // A website is listed once its job is done; one stopped before that still
  // makes it.
  await until("the website's job to end", 900, async () => !(await call("GET", "/api/v1/websites/jobs")).json?.jobs?.some((j) => j.domain === domain && j.state === "running"));
  const made = (await call("GET", "/api/v1/websites/sites")).json?.sites?.find((s) => s.domain === domain);
  if (made) {
    guest("empty", made.username);
    const gone = await call("POST", `/api/v1/websites/sites/${made.account_id}/delete`, { confirm_domain: domain, expected_revision: made.revision });
    check(`${domain} is deleted`, gone.status < 300, `HTTP ${gone.status} ${gone.text.slice(0, 200)}`);
  } else console.log(`  ${domain} was not made`);
} catch (error) {
  check(`${domain} is deleted`, false, `${error.message}; delete it before the next proof`);
} finally {
  await browser.close();
}
const failed = checks.filter((ok) => !ok).length;
console.log(`${checks.length - failed} passed, ${failed} failed`);
process.exit(failed ? 1 : 0);
