// Browser checks of named plans, run by `proof.sh plans` against a real panel,
// broker, MariaDB and OpenLiteSpeed in the dev VM: two plans made on the Plans
// page, a website made with one, moved to the other, and a changed plan applied
// to it. What the server enforces is read from the account's systemd slice. It
// also tries a plan with less disk than the website uses, and deleting a plan in
// use. Screenshots at 1440 and 390 px; no page may scroll sideways. However it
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
} catch (error) {
  check("the run finishes", false, error.stack);
  await page.screenshot({ path: join(outDir, "failed.png"), fullPage: true }).catch(() => {});
}
check("no page errors", errors.length === 0, errors.join("; "));
try {
  console.log("## The website is deleted");
  page = await context.newPage(); // the run's own may be closed
  await page.goto(origin + "/");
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
