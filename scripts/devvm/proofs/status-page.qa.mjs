// The status page, run by `proof.sh status-page` against a panel in the dev
// VM that runs as sifpanel with the real broker: a PHP website and a customer
// login for it. While the page is off, its address answers as one that does
// not exist. An admin turns it on, and a visitor without a sign-in reads it in
// a browser. MariaDB and then the web server are stopped for real: their group
// says so, and works again once they run. The admin writes, updates and closes
// messages. What the page says is searched for everything it must not give
// away. Everyone but an admin is refused; a flood is cut off and the Panel
// helper is not needed for an answer. Screens at 1440 and 390 px, light and
// dark. Prints no key, link, password, code or token.
//   node status-page.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
// It needs MariaDB and OpenLiteSpeed; Email and DNS are held against what
// systemd says of them, also when the VM has none.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin, guest] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const key = readFileSync(keyFile, "utf8").trim();
const base = httpsOrigin || origin;
const inGuest = (...args) => execFileSync(guest, args, { encoding: "utf8", timeout: 300_000 }).trim();
const domain = makeSite.slice(5);
const customer = `status${Date.now().toString(36).slice(-5)}`;
const adminPassword = `qa admin ${randomBytes(12).toString("hex")}`;
const customerPassword = `qa customer ${randomBytes(12).toString("hex")}`;
const pageAPI = "/api/v1/status-page", settingsAPI = `${pageAPI}/settings`;
let failed = 0;
const errors = [];
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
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

// A visitor without a browser, a cookie or a page: over plain loopback.
async function visit(path, init = {}) {
  const response = await fetch(origin + path, { redirect: "manual", ...init });
  const headers = Object.fromEntries(response.headers);
  for (const own of ["date", "content-length"]) delete headers[own];
  return { status: response.status, headers, body: await response.text() };
}
const states = async () => {
  const { status, body } = await visit(pageAPI);
  return status === 200 ? Object.fromEntries(JSON.parse(body).groups.map((g) => [g.id, g])) : {};
};
// The panel looks every 30 seconds, at a list of services that is as old.
async function until(id, state, seconds = 240) {
  const began = Date.now();
  let now;
  do {
    now = (await states())[id];
    if (now?.state === state) return { ...now, took: Math.round((Date.now() - began) / 1000) };
    await sleep(5000);
  } while (Date.now() - began < seconds * 1000);
  return { ...now, took: seconds };
}

const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", ...(httpsOrigin ? [`--host-resolver-rules=MAP ${new URL(httpsOrigin).hostname} 127.0.0.1`] : [])] });
async function open(options = {}) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, ignoreHTTPSErrors: Boolean(httpsOrigin), ...options });
  const page = await context.newPage();
  page.setDefaultTimeout(120_000);
  page.on("pageerror", (e) => errors.push(e.message));
  return page;
}
async function shoot(page, name, part) {
  for (const width of [1440, 390]) for (const theme of ["light", "dark"]) {
    await page.setViewportSize({ width, height: 900 });
    await page.evaluate((dark) => document.documentElement.classList.toggle("dark", dark), theme === "dark");
    await page.waitForTimeout(400);
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    check(`${name} ${width} ${theme}: nothing scrolls sideways`, wide <= 1, `${wide}px`);
    const path = join(outDir, `${name}-${width}-${theme}.png`);
    await (part ? page.getByTestId(part).screenshot({ path }) : page.screenshot({ path, fullPage: true }));
  }
  await page.setViewportSize({ width: 1440, height: 900 });
}
const message = (page, words) => page.locator("[data-testid=status-page-message]", { hasText: words });

try {
  console.log("## Admin: first-run setup");
  const admin = await open();
  await admin.goto(origin + "/");
  await admin.getByLabel("Access key", { exact: true }).fill(key);
  await admin.getByRole("button", { name: "Continue", exact: true }).click();
  await admin.getByTestId("setup-account").waitFor();
  await admin.getByLabel("Username", { exact: true }).fill("admin");
  await admin.getByLabel("Password", { exact: true }).fill(adminPassword);
  await admin.getByLabel("Password again", { exact: true }).fill(adminPassword);
  await admin.getByRole("button", { name: "Continue", exact: true }).click();
  await admin.getByTestId("setup-code").waitFor();
  const adminSecret = (await admin.getByTestId("setup-secret").textContent()).replace(/\s+/g, "");
  await admin.getByLabel("6-digit code from the app", { exact: true }).fill(totp(adminSecret));
  await admin.getByRole("button", { name: "Create admin account", exact: true }).click();
  await admin.getByTestId("signed-in-as").waitFor({ timeout: 180_000 });

  console.log("## A website and a customer login for it");
  const started = await call(admin, "POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" });
  let job = started.value.job?.state;
  const since = Date.now();
  while (job && job !== "succeeded" && job !== "failed" && Date.now() - since < 15 * 60 * 1000) {
    await sleep(5000);
    job = (await call(admin, "GET", `/api/v1/websites/jobs/${started.value.job.id}`)).value.job.state;
  }
  check("the website is made", job === "succeeded", String(job ?? started.status));
  const site = (await call(admin, "GET", "/api/v1/websites/sites")).value.sites[0];
  const login = await call(admin, "POST", "/api/v1/session/customers", { username: customer, websites: [site.account_id] });
  check("the customer login is made", Boolean(login.value.setup_link), `HTTP ${login.status}`);

  console.log("## Off: as an address that does not exist");
  const off = await visit(pageAPI), unknown = await visit("/api/v1/no-such-address");
  check(`the same answer, HTTP ${off.status}`, off.status >= 400 && JSON.stringify(off) === JSON.stringify(unknown));
  check("so for a signed-in admin", (await call(admin, "GET", pageAPI)).status === (await call(admin, "GET", "/api/v1/no-such-address")).status);
  const visitor = await open();
  await visitor.goto(base + "/status");
  await visitor.getByTestId("signed-out").waitFor();
  check("in a browser there is the sign-in page and no status page", (await visitor.getByTestId("status-page").count()) === 0);

  console.log("## On, from Settings");
  await admin.goto(origin + "/settings#status-page");
  await admin.getByTestId("status-page-state").waitFor();
  check("Settings says it is off", (await admin.getByTestId("status-page-state").innerText()).startsWith("Off."));
  await admin.getByTestId("status-page-on").click();
  await admin.getByTestId("status-page-switched").filter({ hasText: "Anyone can open the page now." }).waitFor();
  const first = await visit(pageAPI);
  check("a visitor reads it, without a cookie set", first.status === 200 && !("set-cookie" in first.headers) && !("access-control-allow-origin" in first.headers), `HTTP ${first.status}`);
  check("it has the panel's security headers", unknown.headers["content-security-policy"] === first.headers["content-security-policy"] && Boolean(first.headers["x-content-type-options"]) && first.headers["cache-control"]?.includes("no-store"), Object.keys(first.headers).join());

  console.log("## The groups, against what systemd says");
  await until("databases", "works");
  await until("websites", "works");
  const runs = Object.fromEntries(inGuest("runs").split("\n").map((line) => line.split(" ")));
  let now = await states();
  for (const [id, group] of Object.entries(now)) console.log(`      ${id}: ${group.state}${group.since ? ` since ${group.since}` : ""}`);
  check("the groups are the five, in their order", Object.keys(now).join() === "websites,email,databases,dns,panel", Object.keys(now).join());
  for (const [id, unit] of [["websites", "lsws"], ["databases", "mariadb"], ["email", "stalwart"], ["dns", "pdns"]]) check(`${id}: ${now[id]?.state}, and ${unit} is ${runs[unit]}`, (now[id]?.state === "works") === (runs[unit] === "active"));
  // This proof runs the helper under another unit's name, so the panel cannot
  // see the one the page looks for: it must not say that it works.
  check("the control panel's helper is not seen here, so it is not said to work", now.panel?.state !== "works", now.panel?.state);

  for (const [unit, id, name] of [["mariadb", "databases", "Databases"], ["lsws", "websites", "Websites"]]) {
    console.log(`## ${unit} is stopped for real`);
    console.log(`      ${inGuest("stop", unit)}`);
    try {
      const down = await until(id, "problem");
      check(`${name} has a problem, after ${down.took} s, and says since when`, down.state === "problem" && Math.abs(Date.now() - Date.parse(down.since)) < 6 * 60_000, JSON.stringify(down));
      if (id === "databases") {
        check("Websites does not", (await states()).websites.state === "works");
        await visitor.goto(base + "/status");
        await visitor.getByTestId("status-page").waitFor();
        check("a visitor reads it in a browser", (await visitor.getByTestId("status-databases").innerText()).includes("Has a problem") && await visitor.getByTestId("status-summary").getAttribute("data-state") === "problem");
        await shoot(visitor, "problem");
      }
    } finally {
      console.log(`      ${inGuest("start", unit)}`);
    }
    const up = await until(id, "works");
    check(`${name} works again, after ${up.took} s`, up.state === "works", up.state);
  }

  console.log("## The admin's words");
  const words = `Email was slow <b>for some</b>.\nWe are on it. ${randomBytes(3).toString("hex")}`;
  await admin.goto(origin + "/settings#status-page");
  await admin.getByTestId("status-page-write").click();
  await admin.getByTestId("status-page-save").click();
  check("an empty message is not sent", await admin.getByTestId("status-page-text-error").isVisible());
  await admin.getByTestId("status-page-text").fill(words);
  await admin.getByTestId("status-page-save").click();
  await message(admin, "We are on it.").waitFor();
  await admin.getByTestId("status-page-write").click();
  await admin.getByTestId("status-page-kind").selectOption("maintenance");
  await admin.getByTestId("status-page-text").fill("New disks.");
  await admin.getByTestId("status-page-save").click();
  await message(admin, "New disks.").waitFor();
  await message(admin, "We are on it.").getByTestId("status-page-update").click();
  await admin.getByTestId("status-page-text").fill("It is nearly done.");
  await admin.getByTestId("status-page-update-form").getByTestId("status-page-save").click();
  await message(admin, "It is nearly done.").waitFor();
  await shoot(admin, "settings", "status-page-settings");
  await visitor.goto(base + "/status");
  await visitor.getByTestId("status-message").first().waitFor();
  const shown = await visitor.locator("[data-testid=status-message][data-state=open]").innerText();
  check("a visitor reads both texts, the markup as text", shown.includes("It is nearly done.") && shown.includes("<b>for some</b>") && (await visitor.locator("[data-testid=status-message] b").count()) === 0);
  check("and the planned maintenance", await visitor.locator("[data-testid=status-message][data-state=planned]").count() === 1);
  await shoot(visitor, "messages");
  await message(admin, "We are on it.").getByTestId("status-page-close").click();
  await admin.getByTestId("status-page-text").fill("It works again.");
  await admin.getByTestId("status-page-close-form").getByTestId("status-page-save").click();
  await admin.locator("[data-testid=status-page-message][data-state=closed]").waitFor();
  await visitor.reload();
  const closed = visitor.locator("[data-testid=status-message][data-state=closed]");
  await closed.waitFor();
  check("closed, it stays readable", (await closed.innerText()).includes("It works again."));
  const activity = JSON.stringify((await call(admin, "GET", "/api/v1/activity")).value);
  check("Activity has the changes, without the words", ["save-status-page", "write-status-message", "update-status-message", "close-status-message"].every((op) => activity.includes(op)) && !activity.includes("It is nearly done."));
  const file = inGuest("file").split("\n");
  check("its file and folder are the panel's alone", file[0] === "600 sifpanel:sifpanel" && file[1] === "700 sifpanel:sifpanel", file.join(", "));

  console.log("## In Hindi and Roman Urdu, by the browser");
  for (const [locale, lang] of [["hi-IN", "hi"], ["ur-PK", "ur-Latn"]]) {
    const other = await open({ locale });
    await other.goto(base + "/status");
    await other.getByTestId("status-page").waitFor();
    const title = JSON.parse(readFileSync(new URL(`../../../web/src/locales/${lang}.json`, import.meta.url), "utf8"))["Server status"];
    check(`${locale}: ${title}`, await other.locator("h1").innerText() === title && await other.evaluate(() => document.documentElement.lang) === lang);
    await shoot(other, lang);
    await other.context().close();
  }

  console.log("## What the page gives away");
  const answer = await visit(pageAPI);
  const allowed = new Set(["checked_at", "groups", "id", "state", "since", "messages", "kind", "starts", "ends", "closed_at", "texts", "at", "text"]);
  const extra = [];
  const walk = (value) => { if (Array.isArray(value)) value.forEach(walk); else if (value && typeof value === "object") for (const [name, inner] of Object.entries(value)) { if (!allowed.has(name)) extra.push(name); walk(inner); } };
  walk(JSON.parse(answer.body));
  check("the answer has the known fields and no other", extra.length === 0, extra.join());
  const pageWords = await visitor.locator("body").innerText();
  const secret = [...inGuest("names").split("\n"), domain, customer, site.account_id, "admin", "sifpanel", "sifruno", "openlitespeed", "lsws", "lshttpd", "litespeed", "mariadb", "mysql", "stalwart", "pdns", "powerdns", "systemd", ".service", "journal"].filter(Boolean);
  for (const [where, said] of [["the answer", answer.body + JSON.stringify(answer.headers)], ["the page", pageWords]]) {
    const found = secret.filter((word) => said.toLowerCase().includes(word.toLowerCase()));
    check(`${where} names no host, address, website, customer or program`, found.length === 0, `${found.length} of ${secret.length} words found`);
    check(`${where} has no version or address`, !/\b\d+\.\d+\.\d+/.test(said));
  }
  check("the visitor got no cookie", (await visitor.context().cookies()).length === 0);

  console.log("## Who may change it, and how it may be asked for");
  const own = await open();
  await own.goto(base + "/");
  const token = login.value.setup_link?.split("#")[1];
  const begun = await call(own, "POST", "/api/v1/session/customer-setup/begin", { token });
  const finished = await call(own, "POST", "/api/v1/session/customer-setup/finish", { token, password: customerPassword, totp_code: totp(begun.value.secret ?? "A".repeat(32)) });
  check("the customer is signed in", finished.value.authenticated === true, `HTTP ${finished.status}`);
  const before = (await call(admin, "GET", settingsAPI)).value;
  const id = before.messages[0].id, expected_revision = before.revision;
  const changes = [["GET", settingsAPI], ["POST", settingsAPI, { enabled: false, expected_revision }], ["POST", `${pageAPI}/messages`, { kind: "problem", text: "x", expected_revision }], ["POST", `${pageAPI}/messages/update`, { id, text: "x", expected_revision }], ["POST", `${pageAPI}/messages/close`, { id, expected_revision }], ["POST", `${pageAPI}/messages/remove`, { id, expected_revision }]];
  const bearer = (await call(admin, "POST", "/api/v1/session/tokens", { name: "Proof", expires_in_days: 1 })).value.token;
  check("an API token is made", Boolean(bearer));
  for (const [method, url, body] of changes) {
    const asCustomer = (await call(own, method, url, body)).status;
    const asToken = (await visit(url, { method, headers: { Authorization: `Bearer ${bearer}`, "Content-Type": "application/json" }, ...(body ? { body: JSON.stringify(body) } : {}) })).status;
    const asNobody = (await visit(url, { method, headers: { Origin: origin, "Content-Type": "application/json" }, ...(body ? { body: JSON.stringify(body) } : {}) })).status;
    check(`refused to a customer, an API token and a visitor: ${method} ${url}`, asCustomer === 403 && asToken === 403 && (asNobody === 401 || asNobody === 403), `${asCustomer}, ${asToken}, ${asNobody}`);
  }
  check("nothing changed", (await call(admin, "GET", settingsAPI)).value.revision === expected_revision);
  for (const method of ["POST", "PUT", "DELETE", "OPTIONS"]) {
    const { status, headers } = await visit(pageAPI, { method, headers: { Origin: "https://elsewhere.example.com" } });
    check(`${method} from another site is refused`, status >= 400 && !("access-control-allow-origin" in headers), `HTTP ${status}`);
  }

  console.log("## A flood, while the Panel helper hangs");
  console.log(`      ${inGuest("helper", "hang")}`);
  try {
    const began = Date.now();
    const flood = await Promise.all(Array.from({ length: 300 }, () => visit(pageAPI).then((r) => r.status)));
    const good = flood.filter((status) => status === 200).length, cut = flood.filter((status) => status === 429).length;
    check(`300 requests in ${((Date.now() - began) / 1000).toFixed(1)} s: ${good} answered, ${cut} told to wait`, good > 0 && cut > 0 && good + cut === 300);
  } finally {
    console.log(`      ${inGuest("helper", "answer")}`);
  }

  console.log("## Off again");
  await admin.goto(origin + "/settings#status-page");
  await admin.getByTestId("status-page-on").click();
  await admin.getByTestId("status-page-switched").filter({ hasText: "The page is off." }).waitFor();
  check("the address does not exist again", JSON.stringify(await visit(pageAPI)) === JSON.stringify(await visit("/api/v1/no-such-address")));
  check("no page error", errors.length === 0, errors.join("; "));
} catch (error) {
  check("the run finished", false, String(error.message).split("\n")[0]);
} finally {
  await browser.close();
}
console.log(`\n${failed} failed`);
process.exit(failed ? 1 : 0);
