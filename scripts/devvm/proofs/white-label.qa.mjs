// The brand customers see in place of Sifruno's, run by `proof.sh white-label`
// against a panel in the dev VM that runs as sifpanel with the real broker.
// The admin sets a brand on Settings; a customer and the sign-in page show it.
// A reseller sets its own on Account; its customer shows that one and nothing
// of the server's. What may not be changed is refused. Then the server's brand
// is removed with one press. Each has a browser of its own. Prints no key,
// link, password or code.
//   node white-label.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] [guest]
// It makes two PHP websites, and leaves the reseller's brand on the server.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin, guest] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const base = httpsOrigin || origin;
const stamp = Date.now().toString(36).slice(-4);
const [agency, bakery, cafe] = [`agency${stamp}`, `bakery${stamp}`, `cafe${stamp}`];
const server = { name: "North Hosting", support: "https://north.example.test/help", accent: "#e8590c" };
const own = { name: "Agency Web", support: "help@agency.example.test" };
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const errors = [];

// An authenticator app (RFC 6238, the panel's parameters). A code works once;
// the panel takes the next 30 seconds' code too.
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
const lastStep = new Map();
async function code(secret) {
  // Two seconds late: the VM's clock can be a little behind this one.
  const now = () => Math.floor((Date.now() - 2000) / 30000);
  const next = Math.max(now(), (lastStep.get(secret) ?? 0) + 1);
  while (next > now() + 1) await sleep(500);
  lastStep.set(secret, next);
  return hotp(secret, next);
}
const newPassword = () => `proof ${randomBytes(12).toString("hex")}`;

const host = httpsOrigin ? new URL(httpsOrigin).hostname : "";
const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", ...(host ? [`--host-resolver-rules=MAP ${host} 127.0.0.1`] : [])] });
async function open(name) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, ignoreHTTPSErrors: Boolean(httpsOrigin) });
  const page = await context.newPage();
  page.setDefaultTimeout(180_000);
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503)\b/.test(m.text())) errors.push(`${name}: ${m.text()}`); });
  return page;
}
// A request as the browser makes it, with its cookie and token.
const send = (page, method, path, body) => page.evaluate(async ([method, path, body]) => {
  const headers = {};
  if (method !== "GET") {
    headers["Content-Type"] = "application/json";
    const session = await (await fetch("/api/v1/session")).json();
    if (session.csrf_token) headers["X-CSRF-Token"] = session.csrf_token;
  }
  const r = await fetch(path, { method, headers, body: method === "GET" ? undefined : JSON.stringify(body ?? {}) });
  return { status: r.status, value: await r.json().catch(() => ({})) };
}, [method, path, body]);
async function setUp(page, link) {
  await page.goto(`${base}/setup#${link.split("#")[1]}`);
  const secret = (await page.getByTestId("customer-setup-secret").textContent()).replace(/\s+/g, "");
  await page.getByLabel("Password", { exact: true }).fill(newPassword());
  await page.getByTestId("customer-setup-code").fill(await code(secret));
  await page.getByTestId("customer-setup-submit").click();
  await page.getByTestId("customer-setup-welcome").waitFor();
}
// Light and dark at a desktop's and a phone's width: nothing runs out at the side.
async function shoot(page, name, part) {
  const wide = [];
  for (const [width, height] of [[1440, 900], [390, 844]]) for (const theme of ["light", "dark"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate((dark) => document.documentElement.classList.toggle("dark", dark), theme === "dark");
    if (part) await part.scrollIntoViewIfNeeded();
    await page.waitForTimeout(400);
    if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1)) wide.push(`${width} ${theme}`);
    await page.screenshot({ path: join(outDir, `${width}-${theme}-${name}.png`) });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.evaluate(() => document.documentElement.classList.remove("dark"));
  check(`${name}: nothing runs out at the side`, wide.length === 0, wide.join(", "));
}
// A logo drawn in the browser, as its bytes.
const picture = (page, width, height, type) => page.evaluate(async ([width, height, type]) => {
  const canvas = document.createElement("canvas"); canvas.width = width; canvas.height = height;
  const c = canvas.getContext("2d");
  c.fillStyle = "#5b3fd0"; c.fillRect(0, 0, height, height); c.font = `bold ${height / 2}px sans-serif`; c.fillText("North Hosting", height * 1.2, height * 0.7);
  const blob = await new Promise((done) => canvas.toBlob(done, type));
  return [...new Uint8Array(await blob.arrayBuffer())];
}, [width, height, type]).then((bytes) => Buffer.from(bytes));
async function fillBrand(page, brand, logo) {
  await page.getByTestId("brand-change").click();
  await page.getByTestId("brand-name").fill(brand.name);
  await page.getByTestId("brand-support").fill(brand.support);
  await page.getByTestId("brand-accent").fill(brand.accent ?? "");
  await page.getByTestId("brand-logo-file").setInputFiles(logo);
  await page.getByTestId("brand-preview").locator("img").first().waitFor();
  await page.getByTestId("brand-save").click();
  await page.getByTestId("brand-saved").waitFor();
}
// The brand of the page's own menu: its name, its picture and the tab's title.
async function shows(page, who, name, never) {
  await page.goto(base + "/");
  await page.getByRole("link", { name: `${name} home` }).first().waitFor();
  check(`${who} sees ${name} in the menu and on the tab`, (await page.title()).endsWith(`· ${name}`), await page.title());
  const html = await page.content(), found = never.filter((word) => html.includes(word));
  check(`${who}'s page does not hold ${never.join(", ")}`, found.length === 0, found.join(", "));
}

try {
  step("1. An admin, a reseller with a website, and another customer");
  const admin = await open("the admin's browser");
  await admin.goto(origin + "/");
  const setup = await picture(admin, 1600, 400, "image/webp");
  check("the access key signs in on the server", (await send(admin, "POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const secret = (await send(admin, "POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret;
  check("the admin is set up", (await send(admin, "POST", "/api/v1/session/setup/admin", { username: "admin", password: newPassword(), totp_code: await code(secret) })).status < 300);
  const makeWebsite = async (domain) => {
    let job = (await send(admin, "POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" })).value.job;
    for (const since = Date.now(); job && !["succeeded", "failed"].includes(job.state) && Date.now() - since < 15 * 60_000;) { await sleep(3000); job = (await send(admin, "GET", `/api/v1/websites/jobs/${job.id}`)).value.job; }
    check(`the website ${domain} is made`, job?.state === "succeeded", job?.state);
    return (await send(admin, "GET", "/api/v1/websites/sites")).value.sites.find((s) => s.domain === domain);
  };
  const domain = makeSite.replace(/^make:/, "");
  const [given, other] = [await makeWebsite(domain), await makeWebsite(`other-${domain}`)];
  const make = async (username, site) => (await send(admin, "POST", "/api/v1/session/customers", { username, websites: [site.account_id] })).value.setup_link;
  const [c, r, b] = [await open("the customer's browser"), await open("the reseller's browser"), await open("the reseller's customer's browser")];
  await setUp(c, await make(cafe, other));
  await setUp(r, await make(agency, given));
  check("the admin makes one a reseller", (await send(admin, "POST", `/api/v1/session/customers/${agency}/reseller`, { customers: 2 })).status === 200);
  await r.goto(base + "/");
  const made = await send(r, "POST", "/api/v1/session/my-customers", { username: bakery, websites: [given.account_id] });
  check("the reseller makes a customer", made.status === 200, `HTTP ${made.status}`);
  await setUp(b, made.value.setup_link);

  step("2. With nothing set, all is Sifruno");
  await shows(c, "the customer", "Sifruno", []);

  step("3. The admin's brand");
  await admin.goto(origin + "/settings#brand");
  await admin.getByTestId("brand-not-set").waitFor();
  await admin.getByTestId("brand-change").click();
  await admin.getByTestId("brand-logo-file").setInputFiles({ name: "logo.png", mimeType: "image/png", buffer: Buffer.from("<svg xmlns='http://www.w3.org/2000/svg'/>") });
  check("an SVG named .png is refused, with the reason", /SVG/.test(await admin.getByTestId("brand-logo-error").innerText()));
  await admin.getByTestId("brand-accent").fill("#ffd43b");
  await admin.getByTestId("brand-save").click();
  check("a colour too light to see is refused", /too light/.test(await admin.getByTestId("brand-accent-error").innerText()));
  check("a name is asked for", await admin.getByTestId("brand-name-error").isVisible());
  await admin.getByTestId("brand-cancel").click();
  await fillBrand(admin, server, { name: "logo.webp", mimeType: "image/webp", buffer: setup });
  await shoot(admin, "settings", admin.getByTestId("brand"));
  check("the admin keeps Sifruno", (await admin.title()).endsWith("· Sifruno"), await admin.title());
  await shows(c, "the customer", server.name, ["Sifruno home"]);
  await shoot(c, "customer");
  const visitor = await open("a visitor's browser");
  await visitor.goto(base + "/");
  await visitor.getByTestId("sign-in-support").waitFor();
  check("the sign-in page has it", await visitor.title() === `Sign in · ${server.name}`, await visitor.title());
  await shoot(visitor, "sign-in");

  step("4. The reseller's own");
  await shows(b, "the reseller's customer, before,", server.name, [agency]);
  await r.goto(base + "/account");
  await fillBrand(r, own, { name: "a.png", mimeType: "image/png", buffer: await picture(r, 400, 400, "image/png") });
  await shoot(r, "reseller-account", r.getByTestId("brand"));
  await shows(b, "the reseller's customer", own.name, [server.name, "north.example.test", "Sifruno home"]);
  await shoot(b, "reseller-customer");
  await shows(c, "the other customer", server.name, [own.name]);
  await visitor.reload();
  await visitor.getByTestId("sign-in-support").waitFor();
  check("the sign-in page names no reseller", !(await visitor.content()).includes(own.name) && !JSON.stringify((await send(visitor, "GET", "/api/v1/session/brand")).value).includes(own.name));

  step("5. Who may not");
  for (const [who, page, path] of [["a visitor", visitor, "server"], ["a customer", c, "server"], ["a customer", c, "mine"], ["a reseller", r, "server"], ["a reseller's customer", b, "mine"]]) {
    const saved = await send(page, "POST", `/api/v1/brand/${path}`, { name: "Not mine", support: "", accent: "", expected_revision: 0 });
    const reset = await send(page, "POST", `/api/v1/brand/${path}/reset`, { expected_revision: 0 });
    check(`${who} cannot change or remove the ${path} brand`, [401, 403].includes(saved.status) && [401, 403].includes(reset.status), `${saved.status}, ${reset.status}`);
  }
  const svg = await send(admin, "POST", "/api/v1/brand/server", { ...server, logo: Buffer.from("<svg xmlns='http://www.w3.org/2000/svg'/>").toString("base64"), expected_revision: 1 });
  check("the server takes no SVG either", svg.status === 422, `HTTP ${svg.status}`);

  step("6. What the server kept");
  if (guest) {
    try { process.stdout.write(execFileSync(guest, ["brand"], { encoding: "utf8" })); } catch (error) { process.stdout.write(String(error.stdout ?? "")); check("the files are as they should be", false); }
  }

  step("7. Removed with one press");
  await admin.goto(origin + "/settings#brand");
  await admin.getByTestId("brand-reset").click();
  await admin.getByTestId("brand-not-set").waitFor();
  await shows(c, "the customer", "Sifruno", [server.name]);
  await shows(b, "the reseller's customer", own.name, [server.name]);
  const sentences = JSON.stringify((await send(admin, "GET", "/api/v1/activity?limit=100")).value);
  check("Activity has the changes", ["save-server-brand", "reset-server-brand", "save-my-brand"].every((op) => sentences.includes(op)));
  check("no page error", errors.length === 0, errors.join("; "));
} catch (error) {
  check("the run finished", false, String(error.message).split("\n")[0]);
} finally {
  await browser.close();
}
console.log(`\n${failed} failed`);
process.exit(failed ? 1 : 0);
