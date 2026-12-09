// Browser proof of the Updates page against real panel binaries (stamped
// v1.2.3 and v1.3.0), a stand-in GitHub on loopback and a stand-in broker
// (broker-standin.py: answers the update routes, runs no updater). The
// panel runs as nobody with throwaway state; this script reads that state's
// access key for first-run setup and never prints it, and the admin's and
// customer's passwords and authenticator keys exist only in this process.
// Every process it starts is stopped by PID. Screenshots at 1440 and 390 px,
// deviceScaleFactor 2.
//   node updates-browser.mjs <proof-root> <out-dir> <evidence-dir>
import { createRequire } from "node:module";
import { spawn } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import fs from "node:fs";
import path from "node:path";

const require = createRequire("/opt/node22/lib/node_modules/");
const { chromium } = require("playwright");

const [root, out, evidence] = process.argv.slice(2);
fs.mkdirSync(out, { recursive: true });
const PORT = 18760, SITES = 18762, FEED = 18761, DEAD = 18769;
const origin = `http://127.0.0.1:${PORT}`;
const brokerDir = "/run/sifruno-proof-broker";
const socket = `${brokerDir}/control.sock`;
const state = path.join(root, "state");
const modeFile = path.join(root, "feed-mode");
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const checks = [];
const check = (name, ok, detail = "") => { checks.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? `  (${detail})` : ""}`); };
const password = `qa ${randomBytes(12).toString("hex")}`;
const customerPassword = `qa ${randomBytes(12).toString("hex")}`;
const secrets = [password, customerPassword];

// RFC 6238 with the panel's parameters, as the authenticator app.
function base32(s) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of s) bits += alphabet.indexOf(c).toString(2).padStart(5, "0");
  const bytes = [];
  for (let i = 0; i + 8 <= bits.length; i += 8) bytes.push(parseInt(bits.slice(i, i + 8), 2));
  return Buffer.from(bytes);
}
function totp(secret, step = Math.floor(Date.now() / 30000)) {
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(step));
  const h = createHmac("sha1", base32(secret)).update(msg).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1000000).padStart(6, "0");
}

// ---- Processes --------------------------------------------------------------

const children = new Set();
function start(name, command, args) {
  const log = fs.openSync(path.join(evidence, `${name}.log`), "a");
  const child = spawn(command, args, { stdio: ["ignore", log, log] });
  children.add(child);
  console.log(`started ${name}: pid ${child.pid}`);
  return child;
}
async function stop(child, name) {
  if (child.exitCode === null && child.signalCode === null) {
    const exited = new Promise((resolve) => child.once("exit", resolve));
    child.kill("SIGTERM");
    if (await Promise.race([exited.then(() => true), sleep(10000).then(() => false)]) === false) { child.kill("SIGKILL"); await exited; }
  }
  children.delete(child);
  console.log(`stopped ${name}: pid ${child.pid} (${child.signalCode ?? child.exitCode})`);
}
async function answering(timeoutMs = 20000) {
  const end = Date.now() + timeoutMs;
  while (Date.now() < end) {
    try { const r = await fetch(`${origin}/api/v1/session`, { signal: AbortSignal.timeout(1000) }); if (r.status === 200 || r.status === 401) return true; } catch { /* starting */ }
    await sleep(200);
  }
  return false;
}
let panel;
// While the harness restarts the panel, the open pages' own reads fail;
// those console lines are the harness's doing, not the page's.
let restarting = false;
async function startPanel(version, feed = `http://127.0.0.1:${FEED}/file/repos/CodeWithJuber/sifruno/releases/latest`) {
  restarting = true;
  if (panel) await stop(panel, "panel");
  panel = start("panel", "/usr/bin/setpriv", ["--reuid=65534", "--regid=65534", "--clear-groups", "--", path.join(root, "bin", `sifruno-${version}`),
    "--listen", `127.0.0.1:${PORT}`, "--sites-listen", `127.0.0.1:${SITES}`, "--state", state, "--ui", path.join(root, "ui"),
    "--accounts-socket", socket, "--release-feed", feed]);
  check(`panel ${version} answers (pid ${panel.pid}, running as nobody)`, await answering());
  await sleep(1000);
  restarting = false;
}
const feedMode = (mode) => fs.writeFileSync(modeFile, `${mode}\n`);

// ---- Run --------------------------------------------------------------------

fs.rmSync(state, { recursive: true, force: true });
fs.mkdirSync(state, { mode: 0o700 });
fs.chownSync(state, 65534, 65534);
fs.rmSync(brokerDir, { recursive: true, force: true });
fs.mkdirSync(brokerDir, { mode: 0o755 });
feedMode("newer");
const here = path.dirname(new URL(import.meta.url).pathname);
const github = start("github-standin", "/usr/bin/python3", ["-I", path.join(here, "..", "api", "github-standin.py"), String(FEED), modeFile]);
let broker = start("broker-standin", "/usr/bin/python3", ["-I", path.join(here, "broker-standin.py"), socket, "65534"]);
let browser;
const errors = [];
try {
  await sleep(700);
  await startPanel("v1.2.3");
  browser = await chromium.launch({ headless: true });
  const desktop = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 2, reducedMotion: "reduce" });
  const api = desktop.request;
  const headers = (csrf) => ({ Origin: origin, ...(csrf ? { "X-CSRF-Token": csrf } : {}) });

  // First-run setup as the installer leaves it: the access key on this
  // machine, then the admin's username, password and authenticator code.
  let key = fs.readFileSync(path.join(state, "operator", "access.key"), "ascii").trim();
  secrets.push(key);
  let r = await api.post(`${origin}/api/v1/session/login`, { data: { access_key: key }, headers: headers() });
  key = undefined;
  check("access key opens a setup session", r.status() === 200);
  let csrf = (await r.json()).csrf_token;
  r = await api.post(`${origin}/api/v1/session/setup/totp`, { data: { username: "admin" }, headers: headers(csrf) });
  const adminSecret = (await r.json()).secret;
  secrets.push(adminSecret);
  r = await api.post(`${origin}/api/v1/session/setup/admin`, { data: { username: "admin", password, totp_code: totp(adminSecret) }, headers: headers(csrf) });
  check("admin created and signed in with password and code", r.status() === 200);
  csrf = (await r.json()).csrf_token;

  const mobile = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true, reducedMotion: "reduce" });
  await mobile.addCookies(await desktop.cookies());
  const page = await desktop.newPage();
  const phone = await mobile.newPage();
  // Console errors, except the failed requests while the panel restarts.
  for (const p of [page, phone]) p.on("console", (m) => { if (m.type() === "error" && !(restarting && /Failed to load resource|ERR_CONNECTION_REFUSED/.test(m.text()))) errors.push(m.text()); });
  for (const p of [page, phone]) p.on("pageerror", (e) => errors.push(String(e)));
  const noOverflow = (p) => p.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
  const shot = async (name) => {
    await page.screenshot({ path: path.join(out, `${name}-1440.png`), fullPage: true });
    await phone.screenshot({ path: path.join(out, `${name}-390.png`), fullPage: true });
    check(`${name}: no sideways scrolling at 1440 and 390 px`, await noOverflow(page) && await noOverflow(phone));
  };
  const text = (p, id) => p.getByTestId(id).innerText();

  // 1. A newer release: what is installed, the latest release, Update now.
  await page.goto(`${origin}/updates`);
  await page.getByTestId("updates-installed").waitFor();
  await phone.goto(`${origin}/updates`);
  await phone.getByTestId("updates-installed").waitFor();
  check("installed: \"Sifruno v1.2.3 is installed\"", await text(page, "updates-installed") === "Sifruno v1.2.3 is installed");
  const latestLine = await text(page, "updates-latest");
  check("latest: v1.3.0 with its date and What's new", /^v1\.3\.0 \(.*2026.*\) — What's new/.test(latestLine), latestLine);
  check("What's new links to the release's notes on GitHub, in a new tab", await page.getByTestId("updates-notes").getAttribute("href") === "https://github.com/CodeWithJuber/sifruno/releases/tag/v1.3.0" && await page.getByTestId("updates-notes").getAttribute("target") === "_blank");
  check("Update now is offered", await page.getByTestId("update-now").isEnabled());
  check("the admin's sidebar lists Updates", await page.getByTestId("nav-updates").isVisible() && await page.getByTestId("nav-updates").getAttribute("href") === "/updates");
  check("the page heading is Updates", (await page.locator("#page-title").innerText()).trim() === "Updates");
  await shot("01-available");

  // 2. Confirm first: the panel restarts, websites keep running.
  await page.getByTestId("update-now").click();
  await page.getByTestId("update-confirm").waitFor();
  const dialog = await text(page, "update-confirm");
  check("confirm dialog: title names the release", dialog.includes("Update Sifruno to v1.3.0?"));
  check("confirm dialog: the panel restarts and may be unreachable a minute or two; websites keep running", dialog.includes("The panel restarts and may not answer for a minute or two.") && dialog.includes("Websites keep running."));
  check("confirm dialog: the safe button has focus", await page.evaluate(() => document.activeElement?.getAttribute("data-testid")) === "update-cancel");
  await phone.getByTestId("update-now").click();
  await phone.getByTestId("update-confirm").waitFor();
  await shot("02-confirm");
  await phone.getByTestId("update-cancel").click();
  await phone.getByTestId("update-confirm").waitFor({ state: "detached" });
  check("Not now closes the dialog and starts nothing", !fs.readFileSync(path.join(evidence, "broker-standin.log"), "utf8").includes("start asked"));

  // 3. Update now: the broker is asked for exactly v1.3.0; progress shows.
  await page.getByTestId("update-confirm-start").click();
  await page.getByTestId("update-running").waitFor();
  check("the broker was asked to start v1.3.0 with the page's reason", /start asked for 'v1\.3\.0' by '[a-z-]+', reason "Update started on the panel's Updates page"/.test(fs.readFileSync(path.join(evidence, "broker-standin.log"), "utf8")));
  check("running: \"Updating to Sifruno v1.3.0…\" with 1 of 4 steps", (await text(page, "update-running")).includes("Updating to Sifruno v1.3.0…") && (await text(page, "update-running")).includes("1 of 4 steps done"));
  check("running: Update now and Check again are gone", await page.getByTestId("update-now").count() === 0 && await page.getByTestId("updates-check").count() === 0);
  await phone.reload();
  await phone.getByTestId("update-running").waitFor();
  r = await api.post(`${origin}/api/v1/updates`, { data: { tag: "v1.3.0" }, headers: headers(csrf) });
  const second = await r.json();
  check("a second press while one runs is refused (409, nothing else started)", r.status() === 409 && /already running/.test(second.detail), `${r.status()} ${second.detail}`);
  await shot("03-running");

  // 4. The installer restarts the panel: no answer for a while.
  restarting = true;
  await stop(panel, "panel v1.2.3 (as install.sh restarts it)");
  panel = undefined;
  await page.locator('[data-testid="update-running"][data-restarting="true"]').waitFor({ timeout: 15000 });
  await phone.locator('[data-testid="update-running"][data-restarting="true"]').waitFor({ timeout: 15000 });
  check("restarting: the page says the panel is restarting and keeps asking", (await text(page, "update-running")).includes("The panel is restarting and does not answer yet."));
  await shot("04-restarting");

  // 5. The panel comes back on v1.3.0 while the updater finishes.
  await startPanel("v1.3.0");
  await page.waitForFunction(() => document.querySelector('[data-testid="update-running"]')?.textContent?.includes("3 of 4 steps done"), null, { timeout: 15000 });
  await phone.waitForFunction(() => document.querySelector('[data-testid="update-running"]')?.textContent?.includes("Restarting the panel"), null, { timeout: 15000 });
  check("back on v1.3.0 while the update finishes: 3 of 4 steps", (await text(page, "updates-installed")) === "Sifruno v1.3.0 is installed");
  await shot("05-finishing");

  // 6. The updater ends: success.
  broker.kill("SIGUSR1");
  await page.getByTestId("update-succeeded").waitFor({ timeout: 15000 });
  await phone.getByTestId("update-succeeded").waitFor({ timeout: 15000 });
  const success = await text(page, "update-succeeded");
  check("success: \"Sifruno v1.3.0 is installed\" and websites kept running", success.includes("Sifruno v1.3.0 is installed") && success.includes("Websites kept running."));
  check("success: the page offers Reload the page for the new panel", await page.getByTestId("update-reload").isVisible());
  check("success is announced to screen readers", (await page.getByTestId("updates-announcer").textContent()) === "Sifruno v1.3.0 is installed.");
  await shot("06-succeeded");

  // 7. Reloaded on the new panel: done, up to date, Check again.
  await page.getByTestId("update-reload").click();
  await page.getByTestId("update-succeeded").waitFor();
  await phone.reload();
  await phone.getByTestId("update-succeeded").waitFor();
  check("reloaded: \"Sifruno v1.3.0 is installed\", up to date, with Check again", (await text(page, "update-succeeded")).includes("Sifruno is up to date") && await page.getByTestId("updates-check").isVisible() && await page.getByTestId("update-reload").count() === 0);
  const refresh = page.waitForRequest((q) => q.url() === `${origin}/api/v1/updates?refresh=true`);
  await page.getByTestId("updates-check").click();
  await refresh;
  check("Check again asks the server to ask GitHub again", true);
  await page.getByText("Check again", { exact: true }).waitFor();
  await shot("07-reloaded");

  // 8. A failed update: the panel's error style, the log under Technical details.
  feedMode("newer2");
  await startPanel("v1.3.0");
  await page.goto(`${origin}/updates`);
  await page.getByTestId("update-now").click();
  await page.getByTestId("update-confirm-start").click();
  await page.getByTestId("update-running").waitFor();
  broker.kill("SIGUSR2");
  await page.getByTestId("update-failed").waitFor({ timeout: 15000 });
  await phone.goto(`${origin}/updates`);
  await phone.getByTestId("update-failed").waitFor();
  for (const p of [page, phone]) await p.getByTestId("update-failed").locator("summary").click();
  const failed = await text(page, "update-failed");
  check("failure: what (title), why (exit status, still v1.3.0), next step", failed.includes("The update to Sifruno v1.4.0 failed") && failed.includes("exit status 1") && failed.includes("still runs Sifruno v1.3.0") && failed.includes("Next step:"));
  check("failure: the log's last lines under Technical details", failed.includes("Technical details") && failed.includes("does not match its SHA-256"));
  check("failure: Update now is offered again", await page.getByTestId("update-now").isVisible());
  await shot("08-failed");

  // 9. Up to date on a server where no update has run (a fresh broker
  // stand-in): said so, with Check again.
  feedMode("newer");
  await stop(broker, "broker-standin");
  broker = start("broker-standin", "/usr/bin/python3", ["-I", path.join(here, "broker-standin.py"), socket, "65534"]);
  await sleep(700);
  await startPanel("v1.3.0");
  for (const p of [page, phone]) { await p.goto(`${origin}/updates`); await p.getByTestId("updates-current").waitFor(); }
  check("up to date: \"Sifruno is up to date\", \"v1.3.0 is the latest release.\", Check again", (await text(page, "updates-current")).includes("Sifruno is up to date") && (await text(page, "updates-current")).includes("v1.3.0 is the latest release.") && await page.getByTestId("updates-check").isVisible());
  check("up to date: no Update now", await page.getByTestId("update-now").count() === 0);
  await shot("09-up-to-date");

  // 10. No release published: said plainly.
  feedMode("none");
  await startPanel("v1.3.0");
  for (const p of [page, phone]) { await p.goto(`${origin}/updates`); await p.getByTestId("updates-none").waitFor(); }
  check("no release: \"No release of Sifruno has been published yet\" with Check again", (await text(page, "updates-none")).includes("No release of Sifruno has been published yet") && await page.getByTestId("updates-check").isVisible());
  check("no release: no error is shown", await page.getByRole("alert").count() === 0);
  await shot("10-none");

  // 11. GitHub unreachable: what happened, why, what to do.
  await startPanel("v1.3.0", `http://127.0.0.1:${DEAD}/repos/CodeWithJuber/sifruno/releases/latest`);
  for (const p of [page, phone]) { await p.goto(`${origin}/updates`); await p.getByTestId("updates-release-problem").waitFor(); await p.getByTestId("updates-release-problem").locator("summary").click(); }
  const unreachable = await text(page, "updates-release-problem");
  check("unreachable: what, why and the next step (api.github.com, port 443, Check again)", unreachable.includes("The panel could not ask GitHub for the latest release") && unreachable.includes("api.github.com over HTTPS (port 443)") && unreachable.includes("connection refused"));
  await shot("11-unreachable");

  // 12. A customer: no Updates in the menu, the admin notice on /updates, 403 from the API.
  r = await api.post(`${origin}/api/v1/session/customers`, { data: { username: "alice", websites: ["0123456789abcdef0123456789abcdef"] }, headers: headers(csrf) });
  check("admin gives customer alice a login", r.status() === 200, String(r.status()));
  const token = new URL((await r.json()).setup_link, origin).hash.slice(1);
  secrets.push(token);
  const customerDesktop = await browser.newContext({ viewport: { width: 1440, height: 1000 }, deviceScaleFactor: 2, reducedMotion: "reduce" });
  r = await customerDesktop.request.post(`${origin}/api/v1/session/customer-setup/begin`, { data: { token }, headers: headers() });
  const customerSecret = (await r.json()).secret;
  secrets.push(customerSecret);
  r = await customerDesktop.request.post(`${origin}/api/v1/session/customer-setup/finish`, { data: { token, password: customerPassword, totp_code: totp(customerSecret) }, headers: headers() });
  const customerSession = await r.json();
  check("alice finishes setup and is signed in as a customer", r.status() === 200 && customerSession.role === "customer");
  const customerPhone = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true, reducedMotion: "reduce" });
  await customerPhone.addCookies(await customerDesktop.cookies());
  const cpage = await customerDesktop.newPage();
  const cphone = await customerPhone.newPage();
  for (const p of [cpage, cphone]) p.on("pageerror", (e) => errors.push(String(e)));
  await cpage.goto(`${origin}/`);
  await cpage.getByTestId("nav-websites").waitFor();
  check("customer: the sidebar has no Updates", await cpage.getByTestId("nav-updates").count() === 0);
  r = await customerDesktop.request.get(`${origin}/api/v1/updates`, { headers: headers() });
  const refused = await r.json();
  check("customer: GET /api/v1/updates answers 403 customer_not_allowed", r.status() === 403 && refused.error === "customer_not_allowed", `${r.status()} ${refused.error}`);
  r = await customerDesktop.request.post(`${origin}/api/v1/updates`, { data: { tag: "v1.4.0" }, headers: headers(customerSession.csrf_token) });
  check("customer: POST /api/v1/updates answers 403", r.status() === 403, String(r.status()));
  for (const p of [cpage, cphone]) { await p.goto(`${origin}/updates`); await p.getByTestId("admin-page-notice").waitFor(); }
  check("customer: /updates shows the admin-only notice, not the page", await cpage.getByTestId("updates").count() === 0);
  await cpage.screenshot({ path: path.join(out, "12-customer-1440.png"), fullPage: true });
  await cphone.screenshot({ path: path.join(out, "12-customer-390.png"), fullPage: true });
  await cphone.getByRole("button", { name: "Menu" }).click();
  await cphone.getByTestId("nav-websites").waitFor();
  await sleep(800);
  check("customer: the phone menu has no Updates", await cphone.getByTestId("nav-updates").count() === 0);
  await cphone.screenshot({ path: path.join(out, "12-customer-menu-390.png"), fullPage: true });
  const anon = await browser.newContext();
  r = await anon.request.get(`${origin}/api/v1/updates`, { headers: headers() });
  check("no session: GET /api/v1/updates answers 401", r.status() === 401, String(r.status()));
  await anon.close();

  // Nothing secret on any page, and no page errors.
  const shown = [await page.content(), await phone.content(), await cpage.content(), await cphone.content()].join("\n");
  check("no access key, password, authenticator key or setup token in the pages", secrets.every((s) => !shown.includes(s)));
  check("no console or page errors (outside the restart)", errors.length === 0, errors.slice(0, 3).join(" | "));
  await customerDesktop.close(); await customerPhone.close(); await mobile.close(); await desktop.close();
} catch (error) {
  check("the proof ran to the end", false, String(error?.message ?? error).split("\n")[0]);
  process.exitCode = 1;
} finally {
  if (browser) await browser.close();
  if (panel) await stop(panel, "panel");
  await stop(broker, "broker-standin");
  await stop(github, "github-standin");
  for (const child of children) await stop(child, "leftover");
  fs.rmSync(brokerDir, { recursive: true, force: true });
  console.log(`TOTAL: ${checks.filter(Boolean).length} PASS, ${checks.filter((c) => !c).length} FAIL`);
  if (checks.some((c) => !c)) process.exitCode = 1;
}
