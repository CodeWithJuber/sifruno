// The panel in Roman Urdu, Hindi and Arabic, run by `proof.sh translations` against a
// panel in the dev VM that runs as sifpanel with the real broker: two PHP
// websites and a customer login for them. The admin chooses Roman Urdu on the
// account page, reloads, signs out and reads the sign-in screen; the customer
// chooses Hindi. Then both choose Arabic, which runs from right to left. Each
// translated screen is searched for English that has a
// translation, at 1440 and 390 px, light and dark. It reads the panel state's
// operator key for first-run setup and prints no key, link, password or code.
//   node translations.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin]
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const key = readFileSync(keyFile, "utf8").trim();
// The admin works on loopback, where the access key of first-run setup is
// taken; customers sign in over HTTPS when the proof has it.
const base = httpsOrigin || origin;
const catalog = (code) => JSON.parse(readFileSync(new URL(`../../../web/src/locales/${code}.json`, import.meta.url), "utf8"));
const catalogs = { "ur-Latn": catalog("ur-Latn"), hi: catalog("hi"), ar: catalog("ar") };
const customer = `lang${Date.now().toString(36).slice(-5)}`;
const adminPassword = `qa admin ${randomBytes(12).toString("hex")}`;
const customerPassword = `qa customer ${randomBytes(12).toString("hex")}`;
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

// Every word on the screen, and every name a screen reader is given; only
// inside the parts named, where the rest of the page is not translated yet.
const words = (page, parts = "body") => page.evaluate((parts) => {
  const out = [];
  for (const root of document.querySelectorAll(parts)) {
    const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    while (walk.nextNode()) out.push(walk.currentNode.textContent);
    for (const e of [root, ...root.querySelectorAll("*")]) for (const a of ["aria-label", "placeholder", "title", "data-label"]) if (e.getAttribute(a)) out.push(e.getAttribute(a));
  }
  return out.map((s) => s.replace(/\s+/g, " ").trim()).filter(Boolean);
}, parts);
// On the account page: the menu and the Language setting.
const accountParts = '[data-slot=sidebar], [data-testid=account-language]';

// One screen at both widths and both themes: no English that has a
// translation, and nothing scrolls sideways.
async function screen(page, lang, name, parts) {
  const english = new Set(Object.entries(catalogs[lang]).filter(([k, v]) => k !== v && !k.includes("{")).map(([k]) => k));
  for (const width of [1440, 390]) for (const colorScheme of ["light", "dark"]) {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ colorScheme });
    await page.evaluate((dark) => document.documentElement.classList.toggle("dark", dark), colorScheme === "dark");
    await page.waitForTimeout(500);
    const left = [...new Set((await words(page, parts)).filter((s) => english.has(s)))];
    check(`${lang} ${width} ${colorScheme} ${name}: no English that has a translation`, left.length === 0, left.join(" | "));
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    check(`${lang} ${width} ${colorScheme} ${name}: nothing scrolls sideways`, wide <= 1, `${wide}px`);
    await page.screenshot({ path: join(outDir, `${lang}-${width}-${colorScheme}-${name}.png`), fullPage: true });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
}

async function choose(page, lang, at = base) {
  await page.goto(at + "/account");
  await page.getByTestId("language-select").selectOption(lang, { timeout: 120_000 });
  await page.waitForFunction((code) => document.documentElement.lang === code, lang);
}
const held = async (page, lang, who) => {
  await page.reload();
  await page.getByTestId("language-select").waitFor({ timeout: 120_000 });
  check(`${who}: ${lang} is still chosen after a reload`, await page.evaluate(() => document.documentElement.lang) === lang && (await words(page)).includes(catalogs[lang].Language));
};
// The page's direction, and that the layout follows it: the menu is on the side
// the text starts from. A reload may not draw the other direction first.
async function direction(page, dir, who) {
  await page.addInitScript(() => {
    window.directionsSeen = [];
    const look = () => {
      if (document.querySelector("#root")?.childElementCount) window.directionsSeen.push(document.documentElement.dir || "ltr");
      if (window.directionsSeen.length < 120) requestAnimationFrame(look);
    };
    requestAnimationFrame(look);
  });
  await page.reload();
  await page.getByTestId("language-select").waitFor({ timeout: 120_000 });
  const seen = await page.evaluate(() => ({ now: document.documentElement.dir || "ltr", drawn: [...new Set(window.directionsSeen)] }));
  check(`${who}: the page runs ${dir}, from its first drawing`, seen.now === dir && seen.drawn.every((d) => d === dir), JSON.stringify(seen));
  const menu = await page.locator("[data-slot=sidebar-container]").boundingBox();
  const middle = await page.evaluate(() => innerWidth / 2);
  check(`${who}: the menu is on the ${dir === "rtl" ? "right" : "left"}`, Boolean(menu) && (menu.x > middle) === (dir === "rtl"), JSON.stringify(menu));
}
// The next tab is where the arrow points: to the left in Arabic.
async function arrowKeys(page, who) {
  await page.goto(new URL("/activity", page.url()).href);
  const tabs = page.getByRole("tab");
  await tabs.first().waitFor({ timeout: 120_000 });
  await tabs.first().focus();
  await page.keyboard.press("ArrowLeft");
  check(`${who}: the left arrow key goes to the next tab`, await tabs.nth(1).evaluate((tab) => tab === document.activeElement));
}
async function palette(page, query, who) {
  await page.keyboard.press("Control+k");
  const input = page.getByRole("combobox").last();
  await input.fill(query);
  await page.getByRole("option").first().waitFor({ timeout: 60_000 }).catch(() => {});
  check(`${who}: search finds "${query}"`, await page.getByRole("option").count() > 0);
  await page.keyboard.press("Escape");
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

  console.log("## Two websites and a customer login for them");
  const domains = [`a.${makeSite.slice(5)}`, `b.${makeSite.slice(5)}`];
  for (const domain of domains) {
    const started = await call(admin, "POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" });
    let state = started.value.job?.state;
    const since = Date.now();
    while (state && state !== "succeeded" && state !== "failed" && Date.now() - since < 15 * 60 * 1000) {
      await sleep(5000);
      state = (await call(admin, "GET", `/api/v1/websites/jobs/${started.value.job.id}`)).value.job.state;
    }
    check(`the site ${domain} is made`, state === "succeeded", String(state ?? started.status));
  }
  const sites = (await call(admin, "GET", "/api/v1/websites/sites")).value.sites;
  const login = await call(admin, "POST", "/api/v1/session/customers", { username: customer, websites: sites.map((s) => s.account_id) });
  check("the customer login is made", Boolean(login.value.setup_link), `HTTP ${login.status}`);

  console.log("## Admin: Roman Urdu");
  await choose(admin, "ur-Latn", origin);
  await held(admin, "ur-Latn", "admin");
  await screen(admin, "ur-Latn", "admin-account-menu", accountParts);
  await admin.goto(origin + "/websites");
  await admin.getByTestId("websites-table").waitFor({ timeout: 120_000 });
  await screen(admin, "ur-Latn", "admin-websites");
  await admin.getByTestId("website-actions").first().click();
  await screen(admin, "ur-Latn", "admin-row-menu");
  await admin.keyboard.press("Escape");
  await palette(admin, "website banao", "admin, Roman Urdu");
  await palette(admin, "वेबसाइट बनाओ", "admin, Roman Urdu");
  await palette(admin, "New website", "admin, Roman Urdu");

  console.log("## Admin: Arabic");
  await choose(admin, "ar", origin);
  await held(admin, "ar", "admin");
  await direction(admin, "rtl", "admin, Arabic");
  await screen(admin, "ar", "admin-account-menu", accountParts);
  await admin.goto(origin + "/websites");
  await admin.getByTestId("websites-table").waitFor({ timeout: 120_000 });
  await screen(admin, "ar", "admin-websites");
  await admin.getByTestId("website-actions").first().click();
  await screen(admin, "ar", "admin-row-menu");
  await admin.keyboard.press("Escape");
  await palette(admin, "انشاء موقع", "admin, Arabic");
  await palette(admin, "New website", "admin, Arabic");
  await arrowKeys(admin, "admin, Arabic");
  await choose(admin, "ur-Latn", origin);
  await direction(admin, "ltr", "admin, back to Roman Urdu");

  await admin.getByRole("button", { name: catalogs["ur-Latn"]["Sign out"] }).click();
  await admin.getByTestId("language-select").waitFor({ state: "detached" });
  await admin.locator("#sign-in-username").waitFor({ timeout: 120_000 });
  await screen(admin, "ur-Latn", "sign-in");
  await admin.evaluate(() => localStorage.setItem("sifruno-language", "ar"));
  await admin.reload();
  await admin.locator("#sign-in-username").waitFor({ timeout: 120_000 });
  await screen(admin, "ar", "sign-in");

  console.log("## Customer: Hindi");
  const own = await open();
  await own.goto(base + "/");
  const token = login.value.setup_link?.split("#")[1];
  const begun = await call(own, "POST", "/api/v1/session/customer-setup/begin", { token });
  const finished = await call(own, "POST", "/api/v1/session/customer-setup/finish", { token, password: customerPassword, totp_code: totp(begun.value.secret ?? "A".repeat(32)) });
  check("the customer is signed in", finished.value.authenticated === true, `HTTP ${finished.status}`);
  await choose(own, "hi");
  await held(own, "hi", "customer");
  await screen(own, "hi", "customer-account-menu", accountParts);
  await own.goto(base + "/");
  await own.getByTestId("customer-home").waitFor({ timeout: 120_000 });
  await screen(own, "hi", "customer-home");
  await own.goto(base + "/websites");
  await own.getByTestId("websites-table").waitFor({ timeout: 120_000 });
  await screen(own, "hi", "customer-websites");
  await palette(own, "backup wapas", "customer, Hindi");

  console.log("## Customer: Arabic");
  await choose(own, "ar");
  await held(own, "ar", "customer");
  await direction(own, "rtl", "customer, Arabic");
  await screen(own, "ar", "customer-account-menu", accountParts);
  await own.goto(base + "/");
  await own.getByTestId("customer-home").waitFor({ timeout: 120_000 });
  await screen(own, "ar", "customer-home");
  await own.goto(base + "/websites");
  await own.getByTestId("websites-table").waitFor({ timeout: 120_000 });
  await screen(own, "ar", "customer-websites");
  await palette(own, "استعادة نسخة", "customer, Arabic");
  await choose(own, "en");
  const english = await words(own);
  check("back to English restores the words", english.includes("Language") && !english.includes(catalogs.ar.Language));
  await own.evaluate(() => localStorage.setItem("sifruno-language", "xx"));
  await own.reload();
  await own.getByTestId("language-select").waitFor({ timeout: 120_000 });
  check("a language the panel does not have reads as English", await own.evaluate(() => document.documentElement.lang) === "en");
  check("no page error", errors.length === 0, errors.join("; "));
} catch (error) {
  check("the run finished", false, String(error.message).split("\n")[0]);
} finally {
  await browser.close();
}
console.log(`\n${failed} failed`);
process.exit(failed ? 1 : 0);
