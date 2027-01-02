// Settings, Tell other programs, run by `proof.sh webhooks` against a panel in
// the dev VM that runs as sifpanel with the real broker, and a receiver there
// that checks each signature by itself (webhooks.guest.sh). It prints no key,
// password, code, link, token, secret or address. The shipped waits are
// unchanged: a message that was refused comes again after about a minute.
//   node webhooks.qa.mjs <origin> <key-file> <out-dir> <domain> <chrome> <https-origin> <guest-command>
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, domain, chrome, httpsOrigin, guestCommand] = process.argv.slice(2);
const receiver = "hooks.proof.test";
// As a program's own address can hold one.
const pathToken = `in-${randomBytes(12).toString("hex")}`;
mkdirSync(outDir, { recursive: true });
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const guest = (args, lines = []) => execFileSync(guestCommand, args, { encoding: "utf8", input: lines.map((line) => `${line}\n`).join(""), stdio: ["pipe", "pipe", "inherit"] }).trim();
// A guest command that checks prints its own PASS and FAIL lines.
const guestChecks = (args, lines) => { try { console.log(guest(args, lines)); } catch (error) { failed++; console.log(error.stdout?.trim() || `FAIL  ${args[0]} could not run`); } };
const got = () => JSON.parse(guest(["got"])).map((m) => ({ ...m, message: JSON.parse(m.body) }));
// The messages that say this, once at least many are there or the time is up.
async function told(type, { many = 1, within = 60_000 } = {}) {
  let found = [];
  for (const since = Date.now(); ; await sleep(2000)) {
    found = got().filter((m) => m.message.type === type);
    if (found.length >= many || Date.now() - since > within) return found;
  }
}

function totp(secret) {
  let bits = "";
  for (const c of secret) bits += "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const message = Buffer.alloc(8);
  message.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000)));
  const h = createHmac("sha1", key).update(message).digest();
  return String((h.readUInt32BE(h[h.length - 1] & 15) & 0x7fffffff) % 1000000).padStart(6, "0");
}

const host = new URL(httpsOrigin).hostname;
const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", `--host-resolver-rules=MAP ${host} 127.0.0.1`] });
const errors = [];
async function open(name, base) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, ignoreHTTPSErrors: true });
  const page = await context.newPage();
  page.setDefaultTimeout(180_000);
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  // From the page itself: only the browser resolves the HTTPS name.
  const call = async (method, path, body) => {
    if (!page.url().startsWith(base)) await page.goto(base);
    return page.evaluate(async ([method, path, body]) => {
      const session = await (await fetch("/api/v1/session")).json().catch(() => ({}));
      const response = await fetch(path, { method, headers: { ...(session.csrf_token ? { "X-CSRF-Token": session.csrf_token } : {}), ...(method === "GET" ? {} : { "Content-Type": "application/json" }) }, ...(method === "GET" ? {} : { body: JSON.stringify(body ?? {}) }) });
      return { status: response.status, value: await response.json().catch(() => ({})) };
    }, [method, path, body]);
  };
  return { page, call };
}
// Light and dark, both directions, at a desktop's and a phone's width.
async function shoot(page, name) {
  const wide = [];
  for (const [width, height] of [[1440, 900], [390, 844]]) for (const theme of ["light", "dark"]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(([dark, dir]) => { document.documentElement.classList.toggle("dark", dark); document.documentElement.dir = dir; }, [theme === "dark", dir]);
    await page.waitForTimeout(250);
    const label = `${width}-${theme}-${dir}-${name}`;
    if (await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth + 1)) wide.push(label);
    if ((theme === "light") === (dir === "ltr")) { await page.getByTestId("tell-programs").scrollIntoViewIfNeeded(); await page.screenshot({ path: join(outDir, `${label}.png`) }); }
  }
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  check(`${name}: nothing runs out at the side at 1440 and 390 px, light and dark, both directions`, wide.length === 0, wide.join(", "));
}

try {
  step("1. An admin adds a program");
  const { page, call } = await open("admin", origin);
  check("the access key signs in", (await call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const code = (await call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret;
  check("the admin is set up", (await call("POST", "/api/v1/session/setup/admin", { username: "admin", password: `proof ${randomBytes(12).toString("hex")}`, totp_code: totp(code) })).status < 300);
  const hooks = async () => (await call("GET", "/api/v1/webhooks")).value;
  // With a reload: going to the address the page has already loads nothing.
  const settings = async () => { await page.goto(`${origin}/settings#tell-programs`); await page.reload(); await page.getByTestId("program-add-row").waitFor(); };
  await settings();
  check("no program is told of anything to start with", (await hooks()).webhooks.length === 0 && (await page.getByTestId("tell-programs").textContent()).includes("No program is told of anything yet."));
  await page.getByTestId("program-add").click();
  await page.getByTestId("program-name").fill("Billing");
  await page.getByTestId("program-address").fill(`https://${receiver}/${pathToken}`);
  await page.getByTestId("program-all").click();
  await shoot(page, "form");
  await page.getByTestId("program-save").click();
  const first = await page.getByTestId("program-secret-value").inputValue();
  check("the page shows a secret of 32 bytes", /^whsec_/.test(first) && Buffer.from(first.slice(6), "base64").length === 32);
  guest(["secret"], [first]);
  await page.getByTestId("program-secret-done").click();
  await settings();
  check("after that neither the secret nor the address is on the page or in an answer", ![await page.content(), JSON.stringify(await hooks())].some((text) => text.includes(first) || text.includes(pathToken)));

  step("2. A test, signed");
  await page.getByTestId("program-test").click();
  await page.getByTestId("program-said").getByText("The test arrived").waitFor();
  const [test] = await told("webhook.test");
  check("the receiver got it at the address, with a signature it made itself", test?.path === `/${pathToken}` && test.signed_with.join() === "0" && test.signatures === 1 && test.type === "application/json");
  check("signed for now", test?.age !== null && test?.age < 60, `${test?.age} s`);
  check("and marked as a test", test?.message.data.test === true);

  step("3. A website and a customer: one message for each thing that happened");
  let job = (await call("POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" })).value.job;
  // What had arrived is read first: a job that still runs after that was not
  // done when it was read.
  let early = false;
  for (const since = Date.now(); job && Date.now() - since < 15 * 60_000; await sleep(3000)) {
    const arrived = got().some((m) => m.message.type === "website.created");
    job = (await call("GET", `/api/v1/websites/jobs/${job.id}`)).value.job;
    if (["succeeded", "failed"].includes(job?.state)) break;
    early ||= arrived;
  }
  check("nothing is told of it before it is made", !early);
  check(`the website ${domain} is made`, job?.state === "succeeded");
  const site = async () => (await call("GET", "/api/v1/websites/sites")).value.sites.find((s) => s.domain === domain);
  const { account_id: id } = await site();
  const customer = `shop${Date.now().toString(36).slice(-4)}`;
  const about = (m) => JSON.stringify(m?.message.data);
  const isSite = (m, more = {}) => m && m.signed_with.join() === "0" && m.message.data.website.id === id && m.message.data.website.domain === domain && m.message.data.by === "admin" && Object.entries(more).every(([key, value]) => JSON.stringify(m.message.data[key]) === JSON.stringify(value));
  const isCustomer = (m) => m && m.signed_with.join() === "0" && about(m) === JSON.stringify({ customer, by: "admin" });
  const [created] = await told("website.created");
  check("website.created: its id, domain and kind, and that an admin did it", isSite(created, { kind: "php" }), about(created));
  const made = await call("POST", "/api/v1/session/customers", { username: customer, websites: [id] });
  const [added] = await told("customer.created");
  check("customer.created: the username and nothing else", isCustomer(added), about(added));
  for (const [state, event] of [["suspended", "website.suspended"], ["active", "website.resumed"]]) {
    const now = await site();
    check(`the website is ${state}`, (await call("POST", `/api/v1/websites/sites/${id}/state`, { state, expected_revision: now.revision })).status === 200);
    const [m] = await told(event);
    check(`${event}: whose website it is`, isSite(m, { customers: [customer] }), about(m));
  }
  for (const [disabled, event] of [[true, "customer.turned_off"], [false, "customer.turned_on"]]) {
    check(`the customer's sign-in is turned ${disabled ? "off" : "on"}`, (await call("POST", `/api/v1/session/customers/${customer}/state`, { disabled })).status === 200);
    const [m] = await told(event);
    check(`${event}: the username and nothing else`, isCustomer(m), about(m));
  }

  step("4. Nobody else can read or change it");
  const theirs = await open("customer", httpsOrigin);
  await theirs.page.goto(`${httpsOrigin}/setup#${made.value.setup_link.split("#")[1]}`);
  const secret = (await theirs.page.getByTestId("customer-setup-secret").textContent()).replace(/\s+/g, "");
  await theirs.page.getByLabel("Password", { exact: true }).fill(`proof ${randomBytes(12).toString("hex")}`);
  await theirs.page.getByTestId("customer-setup-code").fill(totp(secret));
  await theirs.page.getByTestId("customer-setup-submit").click();
  await theirs.page.getByTestId("customer-setup-welcome").waitFor();
  check("the customer is signed in", (await theirs.call("GET", "/api/v1/session")).value.authenticated === true);
  const token = (await call("POST", "/api/v1/session/tokens", { name: "Webhooks proof", expires_in_days: 1, scope: "admin" })).value.token;
  check("an API token is made, and works elsewhere", Boolean(token) && (await fetch(`${origin}/api/v1/websites/sites`, { headers: { Authorization: `Bearer ${token}` } })).status === 200);
  const { webhooks: [hook], revision } = await hooks();
  for (const [method, path, body] of [["GET", "/api/v1/webhooks"], ["POST", `/api/v1/webhooks/${hook.id}/secret`, { expected_revision: revision }], ["POST", `/api/v1/webhooks/${hook.id}/remove`, { expected_revision: revision }]]) {
    const byToken = await fetch(origin + path, { method, headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" }, ...(body ? { body: JSON.stringify(body) } : {}) });
    check(`an API token is refused (${method} ${path.split("/").at(-1)})`, byToken.status === 403, `${byToken.status}`);
    const byCustomer = await theirs.call(method, path, body);
    check(`the customer is refused (${method} ${path.split("/").at(-1)})`, byCustomer.status === 403, `${byCustomer.status}`);
  }

  step("5. The receiver refuses a message, and the panel restarts");
  guest(["answer", "500"]);
  check("the customer is removed", (await call("POST", `/api/v1/session/customers/${customer}/delete`, {})).status < 300);
  const [refused] = await told("customer.removed");
  check("customer.removed came, and was refused", isCustomer(refused) && refused.answered === 500, about(refused));
  await settings();
  await page.getByTestId("program-note").filter({ hasText: "1 event waits to be sent." }).waitFor();
  await page.getByTestId("program-last").locator("summary").click();
  check("the page says that it is tried again", (await page.getByTestId("program-delivery").first().textContent()).includes("Next try"));
  await shoot(page, "waiting");
  guestChecks(["waits"]);
  console.log(`  ${guest(["restart", new URL(origin).port, new URL(httpsOrigin).port])}`);
  guest(["answer", "204"]);
  // On a slow server the second try may come before the receiver takes it
  // again; then it is the third, 5 minutes later.
  let tries = [];
  for (const since = Date.now(); ; await sleep(2000)) {
    tries = got().filter((m) => m.message.type === "customer.removed");
    if (tries.at(-1).answered === 204 || Date.now() - since > 9 * 60_000) break;
  }
  const last = tries.at(-1);
  check("the message arrived after the restart", tries.length > 1 && last.answered === 204, `${tries.length} tries`);
  check("under the same id, with the same words", tries.every((m) => m.id === refused.id && m.body === refused.body));
  check("signed anew for its own time", last.signed_with.join() === "0" && last.age < 60, `${last.age} s`);
  check("not before its time", tries.length > 1 && tries[1].at - tries[0].at > 50, `${Math.round(tries[1]?.at - tries[0].at)} s`);
  for (let i = 0; i < 20 && (await hooks()).webhooks[0].waiting; i++) await sleep(1000);
  check("nothing waits any more, and nothing is failing", (await hooks()).webhooks[0].waiting === 0 && (await hooks()).webhooks[0].failing_since === null);

  step("6. The secret is replaced");
  await settings();
  await page.getByTestId("program-more").click();
  await page.getByTestId("program-replace-secret").click();
  await page.getByTestId("program-confirm").click();
  const second = await page.getByTestId("program-secret-value").inputValue();
  check("the page shows another secret", /^whsec_/.test(second) && second !== first);
  await page.getByTestId("program-secret-done").click();
  guest(["secret"], [first, second]);
  // The form was opened before another admin's change, and the page is read
  // again under it.
  await page.getByTestId("program-change").click();
  const theirsNow = await hooks();
  const rename = (name, expected_revision) => call("POST", `/api/v1/webhooks/${hook.id}`, { name, events: theirsNow.events, on: true, expected_revision });
  check("another admin renames the program", (await rename("Billing two", theirsNow.revision)).status === 200);
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await page.getByTestId("program").getByText("Billing two", { exact: true }).waitFor();
  await page.getByTestId("program-save").click();
  await page.getByTestId("program-load-saved").waitFor();
  check("a form from before that is refused, and the change stays", (await hooks()).webhooks[0].name === "Billing two");
  await page.getByTestId("program-load-saved").click();
  await page.getByTestId("program-form").waitFor({ state: "detached" });
  check("the name is put back", (await rename("Billing", (await hooks()).revision)).status === 200);
  check("the website is deleted", (await call("POST", `/api/v1/websites/sites/${id}/delete`, { confirm_domain: domain, expected_revision: (await site()).revision })).status === 200);
  const [deleted] = await told("website.deleted", { within: 2 * 60_000 });
  check("website.deleted: signed with the new secret and the old one", deleted?.signed_with.join() === "0,1" && deleted.signatures === 2 && deleted.message.data.website.domain === domain, JSON.stringify(deleted?.signed_with));
  await settings();
  await shoot(page, "told");

  step("7. Turned off, and removed");
  const now = await hooks();
  check("the program is turned off", (await call("POST", `/api/v1/webhooks/${hook.id}`, { name: "Billing", events: now.events, on: false, expected_revision: now.revision })).status === 200);
  const before = got().length;
  // It was told of one like this while it was on.
  let another = (await call("POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" })).value.job;
  for (const since = Date.now(); another && !["succeeded", "failed"].includes(another.state) && Date.now() - since < 15 * 60_000;) { await sleep(3000); another = (await call("GET", `/api/v1/websites/jobs/${another.id}`)).value.job; }
  check("a website is made again", another?.state === "succeeded");
  await sleep(10_000);
  check("and nothing is sent", got().length === before, `${got().length - before}`);
  await settings();
  await page.getByTestId("program-more").click();
  await page.getByTestId("program-remove").click();
  await page.getByTestId("program-confirm").click();
  await page.getByTestId("program-status").getByText("Billing was removed.").waitFor();
  check("the program is removed", (await hooks()).webhooks.length === 0);

  step("8. What is kept where");
  const all = got();
  const ids = (type) => new Set(all.filter((m) => m.message.type === type).map((m) => m.id)).size;
  const once = ["website.created", "customer.created", "website.suspended", "website.resumed", "customer.turned_off", "customer.turned_on", "customer.removed", "website.deleted"];
  check("each thing that happened was told of once, and nothing else was", once.every((type) => ids(type) === 1) && all.every((m) => [...once, "webhook.test"].includes(m.message.type)), once.map((type) => `${type} ${ids(type)}`).join(", "));
  check("every message had a signature of the secret that was shown", all.length > 0 && all.every((m) => m.signed_with.includes(0)), `${all.filter((m) => !m.signed_with.includes(0)).length} of ${all.length}`);
  const activity = JSON.stringify((await call("GET", "/api/v1/activity")).value);
  check("Activity has each change", ["add-webhook", "send-test-webhook", "replace-webhook-secret", "change-webhook", "remove-webhook"].every((operation) => activity.includes(`"${operation}"`)));
  check("without the address or a secret", ![receiver, pathToken, first, second].some((word) => activity.includes(word)));
  guestChecks(["check"], [pathToken, first, second]);
  check("no page error", errors.length === 0, errors.join("; "));
} catch (error) {
  failed++;
  console.log(`FAIL  the run stopped: ${error.message.split("\n")[0]}`);
  // What each page showed then, without a secret that may be on it.
  for (const [i, page] of browser.contexts().flatMap((context) => context.pages()).entries()) {
    console.log(`  page ${i + 1}: ${(await page.locator("main").innerText({ timeout: 10_000 }).catch(() => "")).replace(/\s+/g, " ").slice(0, 600)}`);
  }
} finally {
  await browser.close();
}
console.log(failed ? `\nRESULT: ${failed} check(s) failed` : "\nRESULT: all checks passed");
process.exit(failed ? 1 : 0);
