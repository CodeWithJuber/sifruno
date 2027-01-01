// Local look at the firewall screens: the real panel (no broker), with the
// firewall and one website's answers stood in by page.route. Not a proof.
//   sifruno --listen 127.0.0.1:PORT --sites-listen "" --state DIR --ui web/dist
//   node look.mjs http://127.0.0.1:PORT DIR/operator/access.key OUT-DIR [chrome-executable]
import { createHmac } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
function hotp(secret, counter) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of secret) bits += alphabet.indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const msg = Buffer.alloc(8); msg.writeBigUInt64BE(BigInt(counter));
  const h = createHmac("sha1", key).update(msg).digest(); const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1000000).padStart(6, "0");
}
let cookie = "", csrf = "";
async function call(method, path, body) {
  const r = await fetch(origin + path, { method, headers: { Origin: origin, "Content-Type": "application/json", ...(cookie ? { Cookie: cookie, "X-CSRF-Token": csrf } : {}) }, body: method === "GET" ? undefined : JSON.stringify(body ?? {}) });
  const c = r.headers.get("set-cookie"); if (c) cookie = c.split(";")[0];
  const v = await r.json().catch(() => ({})); if (v?.csrf_token) csrf = v.csrf_token;
  return { status: r.status, value: v };
}
check("access key signs in", (await call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
const secret = (await call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret;
const setup = await call("POST", "/api/v1/session/setup/admin", { username: "admin", password: "a long local password 123", totp_code: hotp(secret, Math.floor(Date.now() / 30000)) });
check("admin set up", setup.status < 300, String(setup.status));

const id = "0123456789abcdef0123456789abcdef";
let server = { offered: true, ready: true, enabled: false, mode: "detect", rule_set: "OWASP CRS 4.32.0 (paranoia level 1)", customers_may_change: true, revision: 1 };
let site = { offered: true, server_enabled: false, server_mode: "detect", server_ready: true, can_change: true, off: false, rules_off: [942100], wordpress: true, revision: 1 };
const event = (i, change = {}) => ({ at: new Date(Date.now() - i * 60000).toISOString(), account_id: id, website: "shop.example.com", host: "shop.example.com", address: `198.51.100.${i + 7}`, method: "POST",
  path: `/wp-login.php?redirect_to=${"%2F".repeat(i)}&x=1' UNION SELECT password FROM wp_users--`, status: 403, blocked: true, rule_id: 942100, message: "SQL Injection Attack Detected via libinjection",
  rules: [{ id: 942100, message: "SQL Injection Attack Detected via libinjection", matched: "1' UNION SELECT password FROM wp_users--" }, { id: 949110, message: "Inbound Anomaly Score Exceeded (Total Score: 5)" }], id: `17672616${i}0.00000${i}`, ...change });
const events = { items: [event(0), event(1, { rule_id: 941100, message: "XSS Attack Detected via libinjection", blocked: false, status: 200, website: "a-very-long-domain-name-for-a-bakery-in-the-city.example.co.uk", host: "www.a-very-long-domain-name-for-a-bakery-in-the-city.example.co.uk" }), event(2, { account_id: undefined, website: undefined, host: "203.0.113.5" }),
  event(3, { summary: true, rules: [], rule_id: 0, message: "", method: "", path: "", status: 0 })], more: true };
const websiteJSON = { account_id: id, username: "shop", domain: "shop.example.com", kind: "wordpress", state: "active", https: { on: true, not_after: "" }, php_version: "8.3", wordpress_version: "6.8.1",
  url: "https://shop.example.com/", admin_url: "https://shop.example.com/wp-admin/", created_at: "2026-12-01T10:00:00Z", revision: 3, site_folder_changed: false, plan: { name: "Default" }, php_versions: ["8.3"] };
const protection = { account_id: id, revision: 3, folders: [], blocked: [], file_rules: [], container: false, folders_left: 30, users_left: 60, blocked_left: 60 };

const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server"] });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const [name, value] = cookie.split("=");
await context.addCookies([{ name, value, url: origin }]);
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const json = (route, body, status = 200) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
await page.route("**/api/v1/websites/firewall", async (route) => {
  if (route.request().method() === "POST") { const b = route.request().postDataJSON(); await sleep(600); server = { ...server, enabled: b.enabled, mode: b.mode, ...(b.customers_may_change === undefined ? {} : { customers_may_change: b.customers_may_change }), revision: server.revision + 1 }; site = { ...site, server_enabled: server.enabled, server_mode: server.mode }; }
  return json(route, server);
});
await page.route("**/api/v1/websites/firewall/events", (route) => json(route, events));
await page.route(`**/api/v1/websites/sites/${id}/firewall`, async (route) => {
  if (route.request().method() === "POST") { const b = route.request().postDataJSON(); await sleep(600); site = { ...site, off: b.off, rules_off: b.rules_off, ...(b.wordpress === undefined ? {} : { wordpress: b.wordpress }), revision: site.revision + 1 }; }
  return json(route, site);
});
await page.route(`**/api/v1/websites/sites/${id}/firewall/events`, (route) => json(route, { items: events.items.slice(0, 2).map((e) => ({ ...e, account_id: id, website: "shop.example.com" })), more: false }));
await page.route(`**/api/v1/websites/sites/${id}/protection`, (route) => json(route, protection));
await page.route(`**/api/v1/websites/sites/${id}`, (route) => json(route, websiteJSON));

async function shoot(label) {
  const wide = [];
  for (const [width, height] of [[1440, 900], [390, 844]]) for (const theme of ["light", "dark"]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(([dark, d]) => { document.documentElement.classList.toggle("dark", dark); document.documentElement.dir = d; }, [theme === "dark", dir]);
    await page.getByTestId(label.startsWith("security") ? "server-firewall" : "site-firewall").scrollIntoViewIfNeeded();
    await page.waitForTimeout(200);
    const tag = `${width}-${theme}-${dir}-${label}`;
    if (await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1)) wide.push(tag);
    await page.screenshot({ path: join(outDir, `${tag}.png`), fullPage: width === 390 });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  check(`${label}: nothing runs out at the side`, wide.length === 0, wide.join(", "));
}

await page.goto(`${origin}/security`);
if (await page.getByLabel("Username", { exact: true }).isVisible().catch(() => false) || await page.getByLabel("Username", { exact: true }).waitFor({ timeout: 5000 }).then(() => true, () => false)) {
  const used = Math.floor(Date.now() / 30000);
  while (Math.floor(Date.now() / 30000) === used) await sleep(500);
  await page.getByLabel("Username", { exact: true }).fill("admin");
  await page.getByLabel("Password", { exact: true }).fill("a long local password 123");
  await page.getByLabel("6-digit code", { exact: true }).fill(hotp(secret, Math.floor(Date.now() / 30000)));
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await page.waitForTimeout(2000);
  await page.goto(`${origin}/security`);
}
await page.getByTestId("firewall-enabled").waitFor({ timeout: 15000 }).catch(async () => { await page.screenshot({ path: join(outDir, "stuck.png"), fullPage: true }); console.log(errors.join("; ")); console.log((await page.locator("main").innerText().catch(() => "")).slice(0, 1500)); process.exit(1); });
check("Security page shows the firewall, off", await page.getByTestId("server-firewall").getAttribute("data-enabled") === "false");
await page.getByTestId("firewall-enabled").click();
await page.getByTestId("firewall-notice").waitFor();
check("turning it on says so", /on, in Detect only/.test(await page.getByTestId("firewall-notice").innerText()));
await page.getByTestId("firewall-mode-block").click();
await page.waitForFunction(() => document.querySelector('[data-testid="server-firewall"]')?.getAttribute("data-mode") === "block");
check("Block is chosen", true);
check("events list four, website named", await page.getByTestId("firewall-event").count() === 4 && (await page.getByTestId("firewall-event-website").first().innerText()) === "shop.example.com");
check("a summary says many rules matched, with no rule or status", /matched many rules/.test(await page.locator('[data-testid="firewall-event"][data-summary="true"]').innerText()) && await page.locator('[data-testid="firewall-event"][data-summary="true"] [data-slot="badge"]').count() === 0);
check("the list says only recent matches are shown", /Only recent matches are shown/.test(await page.getByTestId("firewall-events-more").innerText()));
check("the raw request is left to right", await page.getByTestId("firewall-event-details").first().locator("[dir=ltr]").count() === 1);
await page.getByTestId("firewall-customers").click();
await page.waitForFunction(() => document.querySelector('[data-testid="server-firewall"]')?.getAttribute("data-customers") === "false");
check("customers' changes off says so", /Only admins can change the firewall on a website now/.test(await page.getByTestId("firewall-notice").innerText()));
await page.getByTestId("firewall-event-details").first().click();
await shoot("security");

await page.goto(`${origin}/websites/sites/${id}/protection`);
await page.getByTestId("site-firewall").waitFor({ timeout: 15000 }).catch(async () => { await page.screenshot({ path: join(outDir, "stuck-site.png"), fullPage: true }); console.log(errors.join("; ")); console.log((await page.locator("main").innerText().catch(() => "")).slice(0, 1500)); process.exit(1); });
await page.getByTestId("site-firewall-rule-input").waitFor();
await page.getByTestId("site-firewall-rule-input").fill("949110");
await page.getByTestId("site-firewall-rule-add").click();
check("a score rule is refused at the field", /not a rule/.test(await page.getByTestId("site-firewall-rule-error").innerText()));
await page.getByTestId("site-firewall-rule-input").fill("941100 942110");
await page.getByTestId("site-firewall-rule-add").click();
await page.getByTestId("site-firewall-rules-notice").waitFor();
check("two rules switched off", (await page.getByTestId("site-firewall").getAttribute("data-rules-off")) === "941100 942100 942110");
await page.getByTestId("site-firewall-rule-on").first().click();
await page.waitForFunction(() => document.querySelector('[data-testid="site-firewall"]')?.getAttribute("data-rules-off") === "942100 942110");
check("one switched on again", true);
await page.getByTestId("site-firewall-wordpress").click();
await page.waitForFunction(() => document.querySelector('[data-testid="site-firewall"]')?.getAttribute("data-wordpress") === "false");
check("WordPress exclusions off", true);
await shoot("site");
// On, with its files gone: both pages say so, with the next step.
server = { ...server, ready: false }; site = { ...site, server_ready: false };
await page.goto(`${origin}/security`);
await page.getByTestId("firewall-missing").waitFor({ timeout: 15000 });
check("Security says the firewall is on but protects nothing, and what to do", /on, but it protects no website/.test(await page.getByTestId("firewall-missing").innerText()) && /Turn the firewall off here, or run the installer again with --waf/.test(await page.getByTestId("firewall-missing").innerText()));
check("it can still be turned off, not changed in mode", !(await page.getByTestId("firewall-enabled").isDisabled()) && await page.getByTestId("firewall-mode-block").isDisabled());
await shoot("security-not-ready");
// A customer's page while only admins may change it (can_change false).
site = { ...site, server_ready: true, can_change: false };
await page.goto(`${origin}/websites/sites/${id}/protection`);
await page.getByTestId("site-firewall-locked").waitFor({ timeout: 15000 });
check("a website whose setting the viewer may not change is read-only and says so", await page.getByTestId("site-firewall-on").isDisabled() && await page.getByTestId("site-firewall-rule-input").count() === 0);
await shoot("site-locked");
check("no page errors", errors.length === 0, errors.join("; "));
await browser.close();
console.log(failed ? `${failed} failed` : "all passed");
process.exit(failed ? 1 : 0);
