// "How safe is this server", run by `proof.sh security-advice` against a panel
// in the dev VM that runs as sifpanel with the real broker: a PHP website and
// a customer login for it. An admin reads the checks, which are held against
// what the panel's own pages say; each button opens its screen; a check is set
// aside with a reason, holds over a reload, is in Activity, and is brought
// back. Then the Panel helper is made to hang: the page still answers, and
// what it reads from there is "Not known", never good. The customer is
// refused. Screens at 1440 and 390 px, light and dark, in three languages. It
// reads the panel state's operator key for first-run setup and prints no key,
// link, password or code.
//   node security-advice.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] [guest]
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin, guest] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const key = readFileSync(keyFile, "utf8").trim();
// The admin works on loopback, where the access key of first-run setup is
// taken; the customer signs in over HTTPS when the proof has it.
const base = httpsOrigin || origin;
const inGuest = (...args) => execFileSync(guest, args, { encoding: "utf8", timeout: 120_000 }).trim();
const customer = `advice${Date.now().toString(36).slice(-5)}`;
const adminPassword = `qa admin ${randomBytes(12).toString("hex")}`;
const customerPassword = `qa customer ${randomBytes(12).toString("hex")}`;
const reason = "We read alerts in the other panel.";
let failed = 0;
const errors = [];
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// RFC 6238 with the panel's parameters, to act as the authenticator apps.
function totp(secret, step = Math.floor(Date.now() / 30000)) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of secret) bits += alphabet.indexOf(c).toString(2).padStart(5, "0");
  const bytes = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(step));
  const h = createHmac("sha1", bytes).update(msg).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1000000).padStart(6, "0");
}

// A JSON request from the page, with the session's CSRF token for a change.
const call = (page, method, url, body) => page.evaluate(async ({ method, url, body }) => {
  const headers = { Accept: "application/json" };
  if (method !== "GET") {
    const session = await (await fetch("/api/v1/session")).json();
    headers["Content-Type"] = "application/json";
    if (session.csrf_token) headers["X-CSRF-Token"] = session.csrf_token;
  }
  const response = await fetch(url, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  return { status: response.status, value: await response.json().catch(() => ({})) };
}, { method, url, body });

const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), ...(httpsOrigin ? { args: [`--host-resolver-rules=MAP ${new URL(httpsOrigin).hostname} 127.0.0.1`] } : {}) });
async function open() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, ignoreHTTPSErrors: Boolean(httpsOrigin) });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(e.message));
  return page;
}
const advice = "/api/v1/security/advice";
const show = async (page) => { await page.goto(origin + "/security"); await page.getByTestId("advice-score").waitFor({ timeout: 120_000 }); };
const row = (page, id) => page.locator(`[data-testid=advice-check][data-check=${id}]`);

// The card at both widths and both themes: nothing scrolls sideways.
async function shoot(page, name) {
  for (const width of [1440, 390]) for (const colorScheme of ["light", "dark"]) {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ colorScheme });
    await page.evaluate((dark) => document.documentElement.classList.toggle("dark", dark), colorScheme === "dark");
    await page.waitForTimeout(400);
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    check(`${name} ${width} ${colorScheme}: nothing scrolls sideways`, wide <= 1, `${wide}px`);
    await page.getByTestId("security-advice").screenshot({ path: join(outDir, `${name}-${width}-${colorScheme}.png`) });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
}

try {
  console.log("## Admin: first-run setup");
  const admin = await open();
  await admin.goto(origin + "/");
  await admin.getByLabel("Access key", { exact: true }).fill(key);
  await admin.getByRole("button", { name: "Continue", exact: true }).click();
  await admin.getByTestId("setup-account").waitFor({ timeout: 120_000 });
  await admin.getByLabel("Username", { exact: true }).fill("admin");
  await admin.getByLabel("Password", { exact: true }).fill(adminPassword);
  await admin.getByLabel("Password again", { exact: true }).fill(adminPassword);
  await admin.getByRole("button", { name: "Continue", exact: true }).click();
  await admin.getByTestId("setup-code").waitFor({ timeout: 120_000 });
  const adminSecret = (await admin.getByTestId("setup-secret").textContent()).replace(/\s+/g, "");
  await admin.getByLabel("6-digit code from the app", { exact: true }).fill(totp(adminSecret));
  await admin.getByRole("button", { name: "Create admin account", exact: true }).click();
  await admin.getByTestId("signed-in-as").waitFor({ timeout: 180_000 });

  console.log("## A website and a customer login for it");
  const started = await call(admin, "POST", "/api/v1/websites/php", { domain: makeSite.slice(5), php_version: "8.3", database: "none" });
  let state = started.value.job?.state;
  const since = Date.now();
  while (state && state !== "succeeded" && state !== "failed" && Date.now() - since < 15 * 60 * 1000) {
    await sleep(5000);
    state = (await call(admin, "GET", `/api/v1/websites/jobs/${started.value.job.id}`)).value.job.state;
  }
  check("the website is made", state === "succeeded", String(state ?? started.status));
  const site = (await call(admin, "GET", "/api/v1/websites/sites")).value.sites[0];
  const login = await call(admin, "POST", "/api/v1/session/customers", { username: customer, websites: [site.account_id] });
  check("the customer login is made", Boolean(login.value.setup_link), `HTTP ${login.status}`);

  console.log("## The checks, against what the panel's own pages say");
  let now = (await call(admin, "GET", advice)).value;
  const of = (id) => now.checks.find((c) => c.id === id) ?? {};
  for (const c of now.checks) console.log(`      ${c.state.padEnd(7)} ${c.id}: ${c.code}${c.count ? ` (${c.count} of ${c.total})` : ""}`);
  const server = (await call(admin, "GET", "/api/v1/security")).value;
  check("the firewall's check says what its page says", of("firewall").state === (server.firewall.installed && server.firewall.running ? "good" : "bad"));
  check("so does sign-in blocking's", of("signin_blocking").state === (server.blocking.installed && server.blocking.on && server.blocking.running ? "good" : "bad"));
  check("the admin signs in with a second step", of("admins").code === "second_step", of("admins").code);
  check("the release is not known before the panel has looked, and looking is not done here", of("updates").state === "unknown", of("updates").code);
  check("no storage is set up, so backups need work", of("backups").code === "no_storage", of("backups").code);
  check("PHP 8.3 is judged by its end date", of("php_versions").state === (Date.now() < Date.UTC(2028, 0, 1) ? "good" : "bad"), of("php_versions").code);
  check("the web server's version is read, and a current one is good", of("web_server").state === "good" && /^\d+\.\d+\.\d+$/.test(of("web_server").version), `${of("web_server").code} ${of("web_server").version}`);
  check("the website never scanned is not called clean", of("malware_found").state !== "good", of("malware_found").code);
  const counted = now.checks.filter((c) => !c.aside && c.state !== "unknown");
  check("the score counts only what is known", now.counted === counted.length && now.good === counted.filter((c) => c.state === "good").length);

  console.log("## The card");
  await show(admin);
  check("the card shows the same score", await admin.getByTestId("advice-score").getAttribute("data-good") === String(now.good) && (await admin.getByTestId("advice-score").innerText()).startsWith(`${now.good} of ${now.counted} checks`));
  check("the good checks are folded", !(await admin.getByTestId("advice-good-check").first().isVisible()));
  await shoot(admin, "some-bad");
  for (const id of await admin.getByTestId("advice-check").evaluateAll((rows) => rows.map((r) => r.dataset.check))) {
    await show(admin);
    const button = row(admin, id).getByTestId("advice-open"), href = await button.getAttribute("href"), label = await button.innerText();
    await button.click();
    await admin.waitForURL(origin + href, { timeout: 30_000 }).catch(() => {});
    const { pathname, hash } = new URL(admin.url());
    // The part of the page may come once its page has read.
    const lands = !hash || await admin.locator(hash).waitFor({ state: "attached", timeout: 30_000 }).then(() => true, () => false);
    check(`${id}: "${label}" opens ${href.replace(site.account_id, "ID")}`, pathname + hash === href && lands && !(await admin.getByText("Page not found").count()), admin.url());
  }

  console.log("## Set aside, and brought back");
  await show(admin);
  await row(admin, "alerts").getByTestId("advice-dismiss").click();
  await row(admin, "alerts").getByTestId("advice-dismiss-save").click();
  check("a reason is asked for", await row(admin, "alerts").getByTestId("advice-reason-error").isVisible());
  await row(admin, "alerts").getByTestId("advice-reason").fill(reason);
  await row(admin, "alerts").getByTestId("advice-dismiss-save").click();
  await admin.getByTestId("advice-aside-list").waitFor({ timeout: 60_000 });
  await show(admin);
  await admin.getByTestId("advice-aside-list").locator("summary").first().click();
  check("after a reload it is set aside, with the reason", await admin.getByTestId("advice-aside-reason").innerText() === reason && await row(admin, "alerts").count() === 0);
  now = (await call(admin, "GET", advice)).value;
  check("it no longer counts", now.counted === counted.length - 1);
  await shoot(admin, "set-aside");
  if (guest) { const file = inGuest("aside"); console.log(`      ${file.replace("\n", ", ")}`); check("its file is the panel's alone", file.startsWith("600 sifpanel:sifpanel")); }
  const activity = JSON.stringify((await call(admin, "GET", "/api/v1/activity")).value);
  check("Activity has the change, without the reason", activity.includes("dismiss-security-check") && !activity.includes(reason));
  await admin.getByTestId("advice-bring-back").click();
  await row(admin, "alerts").waitFor({ timeout: 60_000 });
  check("brought back, it counts again", (await call(admin, "GET", advice)).value.counted === counted.length);

  console.log("## In Roman Urdu and Hindi");
  for (const lang of ["ur-Latn", "hi"]) {
    await admin.evaluate((code) => localStorage.setItem("sifruno-language", code), lang);
    await show(admin);
    const title = JSON.parse(readFileSync(new URL(`../../../web/src/locales/${lang}.json`, import.meta.url), "utf8"))["How safe is this server"];
    await admin.getByRole("heading", { name: title }).waitFor({ timeout: 30_000 });
    await shoot(admin, lang);
  }
  await admin.evaluate(() => localStorage.setItem("sifruno-language", "en"));

  console.log("## The customer");
  const own = await open();
  await own.goto(base + "/");
  const token = login.value.setup_link?.split("#")[1];
  const begun = await call(own, "POST", "/api/v1/session/customer-setup/begin", { token });
  const finished = await call(own, "POST", "/api/v1/session/customer-setup/finish", { token, password: customerPassword, totp_code: totp(begun.value.secret ?? "A".repeat(32)) });
  check("the customer is signed in", finished.value.authenticated === true, `HTTP ${finished.status}`);
  for (const [method, url, body] of [["GET", advice], ["POST", `${advice}/dismiss`, { check: "alerts", reason: "x", expected_revision: 2 }], ["POST", `${advice}/bring-back`, { check: "alerts", expected_revision: 2 }]]) {
    const answer = await call(own, method, url, body);
    check(`the customer is refused: ${method} ${url}`, answer.status === 403 && !answer.value.checks, `HTTP ${answer.status}`);
  }

  if (guest) {
    console.log("## The Panel helper hangs");
    console.log(`      ${inGuest("helper", "hang")}`);
    try {
      const began = Date.now();
      now = (await call(admin, "GET", advice)).value;
      const took = (Date.now() - began) / 1000;
      check(`the page answers all the same, after ${took.toFixed(1)} s`, Array.isArray(now.checks) && took < 15);
      for (const id of ["firewall", "signin_blocking", "web_firewall", "malware_scanner"]) check(`${id} is not known, and not good`, of(id).state === "unknown", `${of(id).state} ${of(id).code}`);
      check("what the panel keeps itself is still read", of("admins").state === "good" && of("alerts").state === "bad");
    } finally {
      console.log(`      ${inGuest("helper", "answer")}`);
    }
    await sleep(3000);
    now = (await call(admin, "GET", advice)).value;
    check("once it answers, the checks are read again", of("firewall").state !== "unknown", of("firewall").technical);
  }
  check("no page error", errors.length === 0, errors.join("; "));
} catch (error) {
  check("the run finished", false, String(error.message).split("\n")[0]);
} finally {
  await browser.close();
}
console.log(`\n${failed} failed`);
process.exit(failed ? 1 : 0);
