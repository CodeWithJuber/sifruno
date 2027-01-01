// The Servers page, run by `proof.sh servers` against two real panels in the
// dev VM (servers.guest.sh). It prints no key, password, code or token.
//   node servers.qa.mjs <origin> <key-file> <other-origin> <other-key-file> <other-tls-port> <off-port> <out-dir> <stamp> <chrome> <guest-command>
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, otherOrigin, otherKeyFile, tlsPort, offPort, outDir, stamp, chrome, guestCommand] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
// A guest command prints its own PASS and FAIL lines; the token goes on stdin.
const guestChecks = (input, ...args) => { try { console.log(execFileSync(guestCommand, args, { encoding: "utf8", input, stdio: ["pipe", "pipe", "inherit"] }).trim()); } catch (error) { failed++; console.log(error.stdout?.trim() || `FAIL  ${args[0]} could not run`); } };

function totp(secret) {
  let bits = "";
  for (const c of secret) bits += "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const message = Buffer.alloc(8);
  message.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000)));
  const h = createHmac("sha1", key).update(message).digest();
  return String((h.readUInt32BE(h[h.length - 1] & 15) & 0x7fffffff) % 1000000).padStart(6, "0");
}

const OTHER = "other.sifruno.test";
const otherHTTPS = `https://${OTHER}:${tlsPort}`;
const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", `--host-resolver-rules=MAP ${OTHER} 127.0.0.1`] });
const errors = [];
// Everything the first panel answered the browser, to look for the token in.
const answers = [];
async function open(name, base, key) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, ignoreHTTPSErrors: true });
  const page = await context.newPage();
  page.setDefaultTimeout(180_000);
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  if (name === "here") page.on("response", (r) => { if (r.url().startsWith(`${base}/api/`)) answers.push(r.text().catch(() => "")); });
  const call = async (method, path, body) => {
    const session = await (await context.request.get(`${base}/api/v1/session`)).json().catch(() => ({}));
    const response = await context.request.fetch(base + path, { method, headers: { Origin: base, ...(session.csrf_token ? { "X-CSRF-Token": session.csrf_token } : {}) }, ...(method === "GET" ? {} : { data: body ?? {} }) });
    const text = await response.text();
    if (name === "here") answers.push(Promise.resolve(text));
    let value = {};
    try { value = JSON.parse(text); } catch { /* not JSON */ }
    return { status: response.status(), value };
  };
  check(`${name}: the access key signs in`, (await call("POST", "/api/v1/session/login", { access_key: readFileSync(key, "utf8").trim() })).status === 200);
  const secret = (await call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret;
  check(`${name}: the admin is set up`, (await call("POST", "/api/v1/session/setup/admin", { username: "admin", password: `proof ${randomBytes(12).toString("hex")}`, totp_code: totp(secret) })).status < 300);
  return { context, page, call, base };
}
// Every website this run may have made, noted before it is asked for, so that
// a run that stops leaves none behind: its ID is looked up at the end.
const made = [];
async function website(panel, domain) {
  made.push([panel, domain]);
  let job = (await panel.call("POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" })).value.job;
  for (const since = Date.now(); job && !["succeeded", "failed"].includes(job.state) && Date.now() - since < 15 * 60_000;) { await sleep(3000); job = (await panel.call("GET", `/api/v1/websites/jobs/${job.id}`)).value.job; }
  check(`the website ${domain} is made`, job?.state === "succeeded");
  return (await panel.call("GET", "/api/v1/websites/sites")).value.sites?.find((s) => s.domain === domain);
}
// Light and dark, both directions, at a desktop's and a phone's width.
async function shoot(page, name) {
  const wide = [];
  for (const [width, height] of [[1440, 900], [390, 844]]) for (const theme of ["light", "dark"]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(([dark, dir]) => { document.documentElement.classList.toggle("dark", dark); document.documentElement.dir = dir; }, [theme === "dark", dir]);
    await page.waitForTimeout(250);
    const label = `${width}-${theme}-${dir}-${name}`;
    if (await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('[role="dialog"]')].some((e) => e.scrollWidth > e.clientWidth + 1))) wide.push(label);
    if ((theme === "light") === (dir === "ltr")) await page.screenshot({ path: join(outDir, `${label}.png`), fullPage: true });
  }
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  check(`${name}: nothing runs out at the side at 1440 and 390 px, light and dark, both directions`, wide.length === 0, wide.join(", "));
}

try {
  step("1. Two panels, each with an admin and a website of its own");
  const here = await open("here", origin, keyFile);
  const there = await open("there", otherOrigin, otherKeyFile);
  const mine = `here${stamp}.proof.test`, theirs = `there${stamp}.proof.test`;
  await website(here, mine);
  const theirSite = (await website(there, theirs))?.account_id;
  check("each panel lists only its own", (await here.call("GET", "/api/v1/websites/sites")).value.sites?.every((s) => s.domain !== theirs) === true);

  step("2. On the other server: a Look only token, which opens one reading");
  await there.page.goto(`${otherOrigin}/security/api-tokens`);
  await there.page.getByTestId("new-token-open").click();
  await there.page.getByTestId("token-name").fill("Head office");
  await there.page.getByTestId("token-scope-look").click();
  await there.page.getByTestId("create-token-submit").click();
  const token = await there.page.getByTestId("new-token-value").inputValue();
  await there.page.getByTestId("hide-token").click();
  check("the token is made", /^sfr_[A-Za-z0-9_-]{43}$/.test(token));
  const bearer = (method, path) => fetch(otherOrigin + path, { method, headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" }, ...(method === "GET" ? {} : { body: "{}" }) });
  // A reading leaves out what the server cannot read in 3.5 seconds, as on a
  // busy host: it then says the websites are not known, and is asked again.
  let look, reading;
  for (let tries = 0; tries < 20; tries++) {
    look = await bearer("GET", "/api/v1/look");
    reading = await look.text();
    if (look.status !== 200 || JSON.parse(reading).websites_known) break;
    await there.page.waitForTimeout(3000);
  }
  check("it reads /api/v1/look, which names the website", look.status === 200 && reading.includes(theirs), `${look.status} ${reading.slice(0, 300)}`);
  check("with no user name or path", !/username|\/home\/|sfr_/.test(reading));
  const account = `/api/v1/websites/sites/${theirSite}`;
  const changes = ["/api/v1/websites/php", "/api/v1/websites/wordpress", `${account}/state`, `${account}/php`, `${account}/disk`, `${account}/delete`, `${account}/customer-login`,
    "/api/v1/websites/php-versions", "/api/v1/session/customers", "/api/v1/session/tokens", "/api/v1/alerts", "/api/v1/outgoing-email", "/api/v1/updates", "/api/v1/settings/host-contact", "/api/v1/servers", "/api/v1/accounts"];
  const opened = [];
  for (const path of changes) {
    const answer = await bearer("POST", path);
    if (![401, 403, 404, 405].includes(answer.status)) opened.push(`${path} ${answer.status}`);
  }
  for (const path of ["/api/v1/websites/sites", account, "/api/v1/session/tokens", "/api/v1/activity", "/api/v1/servers", "/openapi.json"]) {
    const answer = await bearer("GET", path);
    if (![401, 403].includes(answer.status)) opened.push(`GET ${path} ${answer.status}`);
  }
  check(`it is refused for ${changes.length} change routes and six readings`, opened.length === 0, opened.join(", "));
  const after = (await there.call("GET", "/api/v1/websites/sites")).value.sites ?? [];
  check("the other server's website is as it was", after.length === 1 && after[0].state === "active" && after[0].domain === theirs);

  step("3. Before a server is added: not in the menu, reached from Settings");
  const { page } = here;
  await page.goto(`${origin}/settings`);
  await page.locator('#other-settings a[href="/servers"]').click();
  await page.getByTestId("servers-none").waitFor();
  check("the menu has no Servers", await page.getByTestId("nav-servers").count() === 0);
  await shoot(page, "none");

  step("4. Adding: a wrong name is not trusted, the right one answers, one is off");
  const add = async (address, value) => {
    await page.getByTestId("add-server").click();
    await page.getByTestId("server-address").fill(address);
    await page.getByTestId("server-token").fill(value);
    await page.getByTestId("server-save").click();
    await page.getByTestId("server-form").waitFor({ state: "detached" });
  };
  const card = (address) => page.locator(`[data-testid="server-card"][data-address="${address}"]`);
  const byNumber = `https://10.213.45.1:${tlsPort}`;
  await add(byNumber, token);
  await card(byNumber).getByTestId("server-problem").waitFor();
  check("a certificate for another name is refused, and says what to do", /certificate is not trusted/.test(await card(byNumber).textContent()));
  await card(byNumber).getByTestId("server-actions").click();
  await page.getByTestId("server-change").click();
  await page.getByTestId("server-address").fill(otherHTTPS);
  await page.getByTestId("server-save").click();
  check("a new address asks for the token again", await page.getByTestId("server-token-error").count() === 1);
  await page.getByTestId("server-token").fill(token);
  await page.getByTestId("server-save").click();
  await page.getByTestId("server-form").waitFor({ state: "detached" });
  await card(otherHTTPS).getByTestId("server-websites").waitFor();
  const off = `https://off.sifruno.test:${offPort}`;
  // Its own made-up token: after step 6 no saved server may hold the real one.
  await add(off, `sfr_${"o".repeat(43)}`);
  await card(off).getByTestId("server-problem").waitFor();
  check("the one that is off says it could not be reached", /could not be reached/.test(await card(off).textContent()));
  // That server's reading may come back without its websites, as in step 2, and
  // is kept here for a minute: the page is loaded again until it has them.
  const until = async (ready) => {
    for (let tries = 0; tries < 25 && !await ready(); tries++) {
      await page.waitForTimeout(3000);
      await page.reload();
      await card(otherHTTPS).waitFor();
    }
  };
  const seen = (locator) => until(() => locator.waitFor({ timeout: 10_000 }).then(() => true, () => false));
  await until(() => card(otherHTTPS).getByTestId("server-websites").textContent({ timeout: 30_000 }).then((t) => t.startsWith("1"), () => false));
  const shown = await card(otherHTTPS).textContent();
  check("the other one is still shown, with disk, memory and one website", /Answering/.test(shown) && /GB of/.test(shown) && await card(otherHTTPS).getByTestId("server-websites").textContent().then((t) => t.startsWith("1")));
  const runs = (place) => place.getByTestId("server-offers").textContent({ timeout: 30_000 }).catch(() => "");
  check("each server says that it runs websites", (await runs(card(otherHTTPS))).includes("Websites") && (await runs(page.locator('[data-testid="server-card"][data-this="true"]'))).includes("Websites"));
  check("with this token the panel can only look", await card(otherHTTPS).getByTestId("server-access").getAttribute("data-manage") === "false" && await page.getByTestId("website-actions").count() === 0);
  check("the menu has Servers now", await page.getByTestId("nav-servers").count() === 1);
  const row = (domain) => page.locator(`[data-testid="website-row"][data-domain="${domain}"]`);
  check("one list holds both websites, each leading to its own server", await row(theirs).locator("a").getAttribute("href") === `${otherHTTPS}/websites/sites/${theirSite}` && (await row(mine).locator("a").getAttribute("href")).startsWith("/websites/sites/"));
  check("the list says it is not complete", (await page.getByTestId("servers-missing").textContent()).includes("off.sifruno.test"));
  await page.getByTestId("servers-search").fill(theirs.slice(0, 8));
  check("the search finds by domain", await page.getByTestId("website-row").count() === 1 && await row(theirs).count() === 1);
  await page.getByTestId("servers-search").fill("");
  check("Open leads to that server's panel", await card(otherHTTPS).getByTestId("server-open").getAttribute("href") === `${otherHTTPS}/`);
  await shoot(page, "list");
  const [opened2] = await Promise.all([here.context.waitForEvent("page"), row(theirs).locator("a").click()]);
  await opened2.locator('input[type="password"]').first().waitFor();
  check("there the person signs in as always", new URL(opened2.url()).origin === otherHTTPS);
  await opened2.close();
  guestChecks(`${token}\n`, "token", tlsPort, offPort);
  guestChecks(`${token}\n`, "kept");

  step("5. A token with more access, and one the server does not know");
  const wide = (await there.call("POST", "/api/v1/session/tokens", { name: "Too much", scope: "admin", expires_in_days: 1 })).value.token;
  const change = async (value) => {
    await card(otherHTTPS).getByTestId("server-actions").click();
    await page.getByTestId("server-change").click();
    await page.getByTestId("server-token").fill(value);
    await page.getByTestId("server-save").click();
    await page.getByTestId("server-form").waitFor({ state: "detached" });
  };
  const says = (words) => card(otherHTTPS).filter({ hasText: words }).waitFor({ timeout: 30_000 }).then(() => true, () => false);
  await change(wide);
  check("a Full admin access token is refused", await says("has the wrong access"));
  await change(`sfr_${"x".repeat(43)}`);
  check("a token the server does not know says so", await says("refused the token"));
  await change(token);
  await card(otherHTTPS).getByTestId("server-websites").waitFor();

  step("6. A second token: suspend, resume and make a website there");
  const pick = async (item) => { await card(otherHTTPS).getByTestId("server-actions").click(); await page.getByTestId(item).click(); };
  await pick("server-manage");
  const warned = await page.getByTestId("server-manage-warning").textContent();
  check("the form says what the token allows, the danger, and how to end it", /delete websites/.test(warned) && /breaks into this server/.test(warned) && /Revoking the token/.test(warned));
  await shoot(page, "manage");
  await page.getByTestId("server-manage-token").fill(wide);
  await page.getByTestId("server-manage-save").click();
  check("a Full admin access token is not taken", /was not saved/.test(await page.getByTestId("server-manage-problem").textContent()));
  const second = (await there.call("POST", "/api/v1/session/tokens", { name: "Head office websites", scope: "websites", expires_in_days: 1 })).value;
  await page.getByTestId("server-manage-token").fill(second.token);
  await page.getByTestId("server-manage-save").click();
  await page.getByTestId("server-manage-form").waitFor({ state: "detached" });
  await card(otherHTTPS).locator('[data-manage="true"]').waitFor();
  guestChecks(`${second.token}\n`, "kept-manage");
  const visitors = async () => (await fetch(`http://${theirs}/`, { redirect: "manual" }).catch(() => undefined))?.status;
  const state = async () => (await there.call("GET", account)).value;
  const ask = async () => {
    await seen(row(theirs).getByTestId("website-actions"));
    await row(theirs).getByTestId("website-actions").click();
    await page.getByTestId("website-state").click();
    await page.locator('[data-testid="server-state-form"][data-wanted]').waitFor();
  };
  await ask();
  await page.getByTestId("server-state-reason").fill("Invoice 1042 is unpaid");
  await shoot(page, "suspend");
  await page.getByTestId("server-state-confirm").click();
  await page.getByTestId("server-state-form").waitFor({ state: "detached" });
  const suspended = await state();
  check("the website is suspended on its own server, with the reason", suspended.state === "suspended" && JSON.stringify(suspended).includes("Invoice 1042 is unpaid"), suspended.state);
  await seen(row(theirs).getByText("Suspended"));
  check("the list shows it as suspended", await row(theirs).getByText("Suspended").count() === 1);
  console.log(`      a visitor gets ${await visitors() ?? "no answer (the name does not lead here from this computer)"}`);
  await ask();
  await page.getByTestId("server-state-confirm").click();
  await page.getByTestId("server-state-form").waitFor({ state: "detached" });
  check("and resumed from here", (await state()).state === "active");
  const fresh = `new${stamp}.proof.test`;
  const create = async (domain) => {
    await pick("server-create");
    for (const [name, value] of Object.entries({ domain, title: "Made from head office", admin_user: "siteadmin", admin_email: "admin@example.com", admin_password: `proof ${randomBytes(12).toString("hex")}` })) await page.getByTestId(`server-create-${name}`).fill(value);
    await page.getByTestId("server-create-confirm").click();
  };
  await create(theirs);
  check("a domain it already has is refused there, in its own words", /That server refused it/.test(await page.getByTestId("server-create-domain-error").textContent()));
  await page.keyboard.press("Escape");
  made.push([there, fresh]);
  await create(fresh);
  await page.getByTestId("server-job").waitFor();
  await shoot(page, "making");
  await page.locator('[data-testid="server-job"]:is([data-state="succeeded"], [data-state="failed"])').waitFor({ timeout: 15 * 60_000 });
  const freshSite = (await there.call("GET", "/api/v1/websites/sites")).value.sites?.filter((s) => s.domain === fresh) ?? [];
  check("a WordPress website is made there, once, and followed to its end", await page.getByTestId("server-job").getAttribute("data-state") === "succeeded" && freshSite.length === 1, await page.getByTestId("server-job").textContent());
  await page.getByTestId("server-job-close").click();
  await seen(row(fresh));
  check("the list has the new website", await row(fresh).count() === 1);
  const theirRecord = JSON.stringify((await there.call("GET", "/api/v1/activity")).value);
  check("the other server's Activity has the changes, by that token", ["set-website-state", "create-wordpress-website"].every((op) => theirRecord.includes(op)) && theirRecord.includes("Head office websites"));
  check("the token is revoked there", (await there.call("POST", `/api/v1/session/tokens/${second.id}/revoke`)).status < 300);
  await seen(row(theirs).getByTestId("website-actions"));
  await row(theirs).getByTestId("website-actions").click();
  await page.getByTestId("website-state").click();
  check("and from then on this panel changes nothing there", /refused the token/.test(await page.getByTestId("server-state-look-problem").textContent()));
  await page.keyboard.press("Escape");
  await pick("server-unmanage");
  await page.getByTestId("server-unmanage-confirm").click();
  await page.getByTestId("server-unmanage-form").waitFor({ state: "detached" });
  await card(otherHTTPS).locator('[data-manage="false"]').waitFor();
  guestChecks(`${second.token}\n`, "gone");

  step("7. Removing, and what is recorded");
  await card(otherHTTPS).getByTestId("server-actions").click();
  await page.getByTestId("server-remove").click();
  check("Remove says the token still exists there", /still exists/.test(await page.getByTestId("server-remove-form").textContent()));
  await shoot(page, "remove");
  await page.getByTestId("server-remove-confirm").click();
  await page.getByTestId("server-remove-form").waitFor({ state: "detached" });
  await card(otherHTTPS).waitFor({ state: "detached" });
  check("it is gone from the list", await row(theirs).count() === 0);
  guestChecks(`${token}\n`, "gone");
  check("and the token still works there, until it is revoked there", (await bearer("GET", "/api/v1/look")).status === 200);
  const activity = JSON.stringify((await here.call("GET", "/api/v1/activity")).value);
  check("Activity has adding, changing and removing, and what was changed there", ["add-server", "change-server", "remove-server", "set-server-manage", "set-server-website-state", "create-server-website", "remove-server-manage"].every((op) => activity.includes(op)));
  const said = await Promise.all(answers);
  check("there are answers to look through", said.length > 20);
  check("the token is in no page or answer of this panel", !said.some((a) => a.includes(token) || a.includes(wide) || a.includes(second.token)) && !(await page.content()).includes(token));
  check("no page error", errors.length === 0, errors.join("; "));
} catch (error) {
  failed++;
  console.log(`FAIL  the run stopped: ${error.message.split("\n")[0]}`);
} finally {
  for (const [panel, domain] of made) {
    try {
      // A website may still be being made when the run stops.
      const going = async () => (await panel.call("GET", "/api/v1/websites/jobs")).value.jobs?.some((j) => j.domain === domain && j.state === "running");
      for (const since = Date.now(); Date.now() - since < 15 * 60_000 && await going();) await sleep(5000);
      const { sites } = (await panel.call("GET", "/api/v1/websites/sites")).value;
      const id = sites.find((s) => s.domain === domain)?.account_id;
      if (!id) { console.log(`      ${domain} was not made, so there is nothing to delete`); continue; }
      const { revision } = (await panel.call("GET", `/api/v1/websites/sites/${id}`)).value;
      check(`the website ${domain} is deleted again`, (await panel.call("POST", `/api/v1/websites/sites/${id}/delete`, { expected_revision: revision, confirm_domain: domain })).status < 300);
    } catch { check(`the website ${domain} is deleted again`, false); }
  }
  await browser.close();
}
console.log(failed ? `\nRESULT: ${failed} check(s) failed` : "\nRESULT: all checks passed");
process.exit(failed ? 1 : 0);
