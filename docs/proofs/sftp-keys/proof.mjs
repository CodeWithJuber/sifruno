// SFTP keys on a real server: the panel adds and removes a website's SSH
// keys, and the sftp command signs in with them. Run from the machine the
// server's firewall admits, with the panel's loopback port forwarded to
// ORIGIN.
//   SFTP_ADDR=<server address> node proof.mjs <origin> <access-key-file> <out-dir> <key-dir> <known-hosts> [chrome]
// The access key, the admin's and the customer's passwords, their
// authenticator keys and the throwaway SSH keys stay in this process and in
// key-dir (mode 0700, emptied at the end); none is printed. The server's
// address is printed as SERVER_IP.
import { createHmac, randomBytes } from "node:crypto";
import { spawnSync } from "node:child_process";
import { mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, keyDir, knownHosts, chrome] = process.argv.slice(2);
const addr = process.env.SFTP_ADDR ?? "";
if (!origin || !keyFile || !outDir || !keyDir || !knownHosts || !addr) throw new Error("usage: SFTP_ADDR=... node proof.mjs <origin> <access-key-file> <out-dir> <key-dir> <known-hosts> [chrome]");
mkdirSync(outDir, { recursive: true });
mkdirSync(keyDir, { recursive: true, mode: 0o700 });
const accessKey = readFileSync(keyFile, "utf8").trim();
const run = Date.now().toString(36).slice(-5);
const domain = `sftp${run}.example.com`;
const otherDomain = `other${run}.example.com`;
const customer = `sftpcust${run}`;
const adminPassword = `sftp admin ${randomBytes(12).toString("hex")}`;
const customerPassword = `sftp customer ${randomBytes(12).toString("hex")}`;
const results = [];
const errors = [];
const clean = (s) => String(s).split(addr).join("SERVER_IP");
const log = (s) => console.log(clean(s));
const check = (name, ok, detail = "") => { results.push(Boolean(ok)); log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);

// RFC 6238 with the panel's parameters, to act as the authenticator app.
function base32(s) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const c of s) bits += alphabet.indexOf(c).toString(2).padStart(5, "0");
  const out = [];
  for (let i = 0; i + 8 <= bits.length; i += 8) out.push(parseInt(bits.slice(i, i + 8), 2));
  return Buffer.from(out);
}
function totp(secret, step) {
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(step));
  const h = createHmac("sha1", base32(secret)).update(msg).digest();
  const o = h[h.length - 1] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1000000).padStart(6, "0");
}
const stepNow = () => Math.floor(Date.now() / 30000);

// A JSON request from the page, with the session's CSRF token for a change.
const call = (page, method, url, body) => page.evaluate(async ({ method, url, body }) => {
  const headers = { Accept: "application/json" };
  if (method !== "GET") {
    const session = await (await fetch("/api/v1/session")).json();
    headers["Content-Type"] = "application/json";
    headers["X-CSRF-Token"] = session.csrf_token;
  }
  const response = await fetch(url, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  return { status: response.status, text: await response.text() };
}, { method, url, body });

// A throwaway key pair made here; the private half never leaves key-dir.
function makeKey(name, type, bits) {
  const file = join(keyDir, name);
  const made = spawnSync("ssh-keygen", ["-q", "-t", type, ...(bits ? ["-b", String(bits)] : []), "-N", "", "-C", `proof-${name}`, "-f", file], { encoding: "utf8" });
  if (made.status !== 0) throw new Error(`ssh-keygen ${type} failed`);
  return { file, pub: readFileSync(`${file}.pub`, "utf8").trim() };
}

// sftp as the website's user with one key, running a batch of commands.
function sftp(username, key, commands) {
  const r = spawnSync("sftp", ["-q", "-i", key.file, "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
    "-o", `UserKnownHostsFile=${knownHosts}`, "-o", "ConnectTimeout=20", "-b", "-", `${username}@${addr}`], { input: commands.join("\n") + "\n", encoding: "utf8", timeout: 60_000 });
  return { ok: r.status === 0, out: clean(`${r.stdout ?? ""}${r.stderr ?? ""}`).trim() };
}

const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}) });
async function context(viewport = { width: 1440, height: 900 }) {
  const ctx = await browser.newContext({ viewport });
  const page = await ctx.newPage();
  page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422)\b/.test(m.text())) errors.push(`console: ${m.text()}`); });
  return { ctx, page };
}
async function shot(page, name, viewport) {
  if (viewport) await page.setViewportSize(viewport);
  await sleep(400);
  const width = page.viewportSize().width;
  check(`${name} at ${width} px has no horizontal scroll`, await noOverflow(page));
  // A full-page capture of a scrolled page draws the hidden skip link (fixed,
  // above the top) into view; from the top it stays hidden. Focus is kept.
  await page.evaluate(() => window.scrollTo(0, 0));
  // With a dialog open, the screen as seen; else the whole page.
  await page.screenshot({ path: join(outDir, `${name}-${width}.png`), fullPage: !(await page.getByRole("dialog").count()) });
}
const both = async (page, name) => { await shot(page, name, { width: 1440, height: 900 }); await shot(page, name, { width: 390, height: 844 }); await page.setViewportSize({ width: 1440, height: 900 }); };
const keyRows = (page) => page.getByTestId("sftp-key");
const filesURL = (id, path) => `${origin}/websites/sites/${id}/files${path ? `?path=${path}` : ""}`;

async function makeSite(page, name) {
  const started = await call(page, "POST", "/api/v1/websites/php", { domain: name, php_version: "8.3", database: "none" });
  const job = started.status === 202 ? JSON.parse(started.text).job : undefined;
  check(`the wizard starts a PHP website for ${name}`, job, `HTTP ${started.status} ${started.text.slice(0, 300)}`);
  let state = job?.state;
  const since = Date.now();
  while (job && state !== "succeeded" && state !== "failed" && Date.now() - since < 15 * 60 * 1000) {
    await sleep(5000);
    state = JSON.parse((await call(page, "GET", `/api/v1/websites/jobs/${job.id}`)).text).job.state;
  }
  check(`the website ${name} is made`, state === "succeeded", state);
  return job;
}

async function addKey(page, pub) {
  await page.getByTestId("sftp-open-add").click();
  await page.getByTestId("sftp-add-dialog").waitFor();
  await page.getByTestId("sftp-key-input").fill(pub);
  await page.getByTestId("sftp-add-submit").click();
  await page.getByTestId("sftp-add-dialog").waitFor({ state: "detached", timeout: 60_000 });
}

const keys = {};
try {
  log("## Admin: first-run setup and a PHP website");
  const { page } = await context();
  await page.goto(origin + "/websites");
  const firstRun = page.getByTestId("setup-key");
  await firstRun.or(page.getByTestId("admin-sign-in")).first().waitFor();
  if (await firstRun.isVisible()) {
    await page.getByLabel("Access key", { exact: true }).fill(accessKey);
    await page.getByRole("button", { name: "Continue", exact: true }).click();
    await page.getByTestId("setup-account").waitFor();
    await page.getByLabel("Username", { exact: true }).fill("admin");
    await page.getByLabel("Password", { exact: true }).fill(adminPassword);
    await page.getByLabel("Password again", { exact: true }).fill(adminPassword);
    await page.getByRole("button", { name: "Continue", exact: true }).click();
    await page.getByTestId("setup-code").waitFor();
    const adminSecret = (await page.getByTestId("setup-secret").innerText()).replace(/\s+/g, "");
    await page.getByLabel("6-digit code from the app", { exact: true }).fill(totp(adminSecret, stepNow()));
    await page.getByRole("button", { name: "Create admin account", exact: true }).click();
  } else {
    // An earlier run set up the admin; the access key still signs in on the server.
    // The first click can be lost: leaving the empty Username field moves the
    // link (reported by the qa-scripts proof), so click again if needed.
    const useKey = page.getByRole("button", { name: "Sign in with the server's access key instead", exact: true });
    await useKey.click();
    if (!await page.getByLabel("Access key", { exact: true }).isVisible().catch(() => false)) { await sleep(1000); if (await useKey.isVisible()) await useKey.click(); }
    await page.getByLabel("Access key", { exact: true }).fill(accessKey);
    await page.getByTestId("key-sign-in").locator('button[type="submit"]').click();
  }
  await page.getByTestId("signed-in-as").waitFor({ timeout: 180_000 });
  check("the admin is signed in", true);
  const job = await makeSite(page, domain);
  await makeSite(page, otherDomain);
  const sites = JSON.parse((await call(page, "GET", "/api/v1/websites/sites")).text).sites;
  const site = sites.find((s) => s.domain === domain);
  const other = sites.find((s) => s.domain === otherDomain);
  check("both websites are listed", site && other);
  log(`  websites: ${domain} (user ${site.username}) and ${otherDomain} (user ${other.username})`);

  log("## The new website's page points to SFTP access");
  await page.goto(`${origin}/websites/jobs/${job.id}`);
  await page.getByTestId("job-succeeded").waitFor();
  await page.getByText("Upload with SFTP").click();
  const link = page.getByTestId("sftp-access-link");
  check("the SFTP line links to SFTP access on the Files tab", (await link.innerText()) === "SFTP access on the Files tab");
  check("the SFTP line no longer says the panel cannot add keys", !(await page.getByTestId("upload-files").innerText()).includes("cannot add keys"));
  log(`  line: ${(await page.getByTestId("upload-files").locator("details > div").innerText()).replace(/\s+/g, " ")}`);
  await both(page, "job-sftp-line");
  await link.click();
  await page.getByTestId("sftp-access").waitFor();
  await page.getByTestId("sftp-status").waitFor();
  check("the link opens the Files tab at #sftp-access", new URL(page.url()).hash === "#sftp-access" && new URL(page.url()).pathname.endsWith("/files"));
  check("focus is on the SFTP access heading", await page.evaluate(() => document.activeElement?.textContent === "SFTP access"));

  log("## SFTP access with no key");
  const host = await page.getByTestId("sftp-host").innerText();
  check("it shows the server, the username and public_html", host.length > 0 && (await page.getByTestId("sftp-username").innerText()) === site.username && (await page.getByTestId("sftp-folder").innerText()) === "public_html");
  log(`  server: ${host}; username: ${site.username}; folder: public_html`);
  check("the status says off: no SSH keys yet", (await page.getByTestId("sftp-status").innerText()).trim() === "Off: no SSH keys yet");
  check("the empty state shows", await page.getByTestId("sftp-empty").isVisible());
  check("no port is stated outside the help", !/\bport\b/i.test((await page.getByTestId("sftp-access").innerText()).split("Connect with an SFTP app")[0]));
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  await page.getByTestId("sftp-username-copy").click();
  check("Copy puts the username on the clipboard", (await page.evaluate(() => navigator.clipboard.readText())) === site.username);
  await both(page, "sftp-empty");
  keys.one = makeKey("k1", "ed25519");
  keys.two = makeKey("k2", "rsa", 3072);
  keys.three = makeKey("k3", "ecdsa", 256);
  const before = sftp(site.username, keys.one, ["pwd"]);
  check("before any key, sftp with the key is refused", !before.ok, before.out);
  log(`  sftp: ${before.out.split("\n").pop()}`);

  log("## Add an ed25519 key in the panel");
  await page.getByTestId("sftp-open-add").click();
  await page.getByTestId("sftp-add-dialog").waitFor();
  check("the dialog opens with focus in the key field", await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "sftp-key-input"));
  await page.getByTestId("sftp-key-input").fill(keys.one.pub);
  await both(page, "sftp-add-dialog");
  await page.getByTestId("sftp-add-submit").click();
  await page.getByTestId("sftp-add-dialog").waitFor({ state: "detached", timeout: 60_000 });
  await keyRows(page).first().waitFor();
  const fp1 = await keyRows(page).first().getAttribute("data-fingerprint");
  const local1 = spawnSync("ssh-keygen", ["-lf", `${keys.one.file}.pub`], { encoding: "utf8" }).stdout.split(" ")[1];
  check("the row shows the key's SHA256 fingerprint, as ssh-keygen -l prints it", fp1 === local1, `${fp1} vs ${local1}`);
  check("the row shows its type and comment", (await keyRows(page).first().getByTestId("sftp-key-type").innerText()) === "Ed25519" && (await keyRows(page).first().getByTestId("sftp-key-comment").innerText()) === "proof-k1");
  check("the status says on: 1 SSH key", (await page.getByTestId("sftp-status").innerText()).trim() === "On: 1 SSH key");
  log(`  outcome: ${await page.getByTestId("sftp-outcome").innerText()}`);

  log("## sftp signs in with it and lists public_html");
  const list = sftp(site.username, keys.one, ["cd public_html", "ls -1"]);
  check("sftp with the ed25519 key connects and lists public_html", list.ok && /index\.(php|html)/.test(list.out), list.out);
  log(list.out.split("\n").map((l) => `  | ${l}`).join("\n"));
  const shell = spawnSync("ssh", ["-i", keys.one.file, "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", `UserKnownHostsFile=${knownHosts}`, `${site.username}@${addr}`, "id"], { encoding: "utf8", timeout: 60_000 });
  check("the same key gets no shell (a command is not run)", !/uid=/.test(shell.stdout ?? ""), clean(shell.stdout));

  log("## Upload a file over SFTP, then see it in the File manager");
  const upload = join(keyDir, "hello-sftp.txt");
  writeFileSync(upload, `uploaded over SFTP ${run}\n`);
  const put = sftp(site.username, keys.one, ["cd public_html", `put ${upload} hello-sftp.txt`, "ls -l hello-sftp.txt"]);
  check("sftp uploads hello-sftp.txt into public_html", put.ok && put.out.includes("hello-sftp.txt"), put.out);
  await page.goto(filesURL(site.account_id, "public_html"));
  const row = page.locator('[data-testid=file-row][data-name="hello-sftp.txt"]');
  await row.waitFor({ timeout: 30_000 });
  check("the File manager lists hello-sftp.txt in public_html", await row.isVisible());
  await shot(page, "files-uploaded", { width: 1440, height: 900 });

  log("## A second key; the first still works");
  await page.getByTestId("sftp-access").scrollIntoViewIfNeeded();
  await addKey(page, keys.two.pub);
  await page.waitForFunction(() => document.querySelectorAll("[data-testid=sftp-key]").length === 2);
  check("the list has two keys, the RSA one marked RSA 3,072", (await keyRows(page).nth(1).getByTestId("sftp-key-type").innerText()).replace(/\s/g, " ") === "RSA 3,072");
  check("sftp with the first key still works", sftp(site.username, keys.one, ["pwd"]).ok);
  check("sftp with the second key works", sftp(site.username, keys.two, ["pwd"]).ok);
  await both(page, "sftp-two-keys");

  log("## Remove one of two, then Undo");
  await keyRows(page).first().getByTestId("sftp-remove").click();
  await page.getByTestId("sftp-undo").waitFor({ timeout: 60_000 });
  check("removing takes effect at once: one key left", await keyRows(page).count() === 1);
  check("focus moves to Undo", await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "sftp-undo"));
  log(`  outcome: ${await page.getByTestId("sftp-outcome").innerText()}`);
  const removed = sftp(site.username, keys.one, ["pwd"]);
  check("the removed key can no longer sign in", !removed.ok, removed.out);
  check("the other key still signs in", sftp(site.username, keys.two, ["pwd"]).ok);
  await both(page, "sftp-removed-undo");
  await page.getByTestId("sftp-undo").click();
  await page.waitForFunction(() => document.querySelectorAll("[data-testid=sftp-key]").length === 2, null, { timeout: 60_000 });
  check("Undo puts the key back in its place", (await keyRows(page).first().getAttribute("data-fingerprint")) === fp1);
  check("focus moves to the key that came back", await page.evaluate((fp) => document.activeElement?.closest("[data-testid=sftp-key]")?.getAttribute("data-fingerprint") === fp, fp1));
  log(`  outcome: ${await page.getByTestId("sftp-outcome").innerText()}`);
  check("after Undo the key signs in again", sftp(site.username, keys.one, ["pwd"]).ok);

  log("## A pasted private key is refused without being echoed");
  const puts = [];
  page.on("request", (r) => { if (r.method() === "PUT" && r.url().includes("/sftp-keys")) puts.push(r.url()); });
  const secret = readFileSync(keys.two.file, "utf8");
  const secretLines = secret.split("\n").filter((l) => l.length > 20 && !l.startsWith("-----"));
  await page.getByTestId("sftp-open-add").click();
  await page.getByTestId("sftp-add-dialog").waitFor();
  await page.getByTestId("sftp-key-input").fill(secret);
  await page.getByTestId("sftp-key-error").waitFor();
  check("the field is cleared at once", (await page.getByTestId("sftp-key-input").inputValue()) === "");
  const said = await page.getByTestId("sftp-key-error").innerText();
  check("the field says it was a private key and nothing was sent", said.includes("That was a private key, so the panel cleared it and sent nothing."));
  log(`  error: ${said.replace(/\s+/g, " ")}`);
  const pageText = await page.evaluate(() => document.body.innerText + [...document.querySelectorAll("textarea,input")].map((e) => e.value).join(" "));
  check("no part of the private key is on the page", secretLines.every((l) => !pageText.includes(l.slice(0, 24))));
  await both(page, "sftp-private-refused");
  await page.getByTestId("sftp-add-submit").click();
  check("pressing Add key sends nothing", puts.length === 0, String(puts.length));
  // The server refuses it too, in words that do not quote it.
  const direct = await call(page, "PUT", `/api/v1/websites/sites/${site.account_id}/sftp-keys`, { keys: [keys.one.pub, secret], expected_revision: JSON.parse((await call(page, "GET", `/api/v1/websites/sites/${site.account_id}/sftp-keys`)).text).revision });
  check("the API refuses a private key with 422 and does not quote it", direct.status === 422 && secretLines.every((l) => !direct.text.includes(l.slice(0, 24))), `HTTP ${direct.status}`);
  log(`  API: HTTP ${direct.status} ${JSON.parse(direct.text).detail}`);
  // That PUT was this proof's own; count only what the form sends from here.
  puts.length = 0;
  await page.keyboard.press("Escape");
  await page.getByTestId("sftp-add-dialog").waitFor({ state: "detached" });

  log("## Two other refusals at the field");
  await page.getByTestId("sftp-open-add").click();
  await page.getByTestId("sftp-key-input").fill(`restrict,command="x" ${keys.three.pub}`);
  await page.getByTestId("sftp-add-submit").click();
  log(`  options: ${(await page.getByTestId("sftp-key-error").innerText()).replace(/\s+/g, " ")}`);
  check("options in front of the key are refused at the field", (await page.getByTestId("sftp-key-error").innerText()).includes("Remove what comes before the key type"));
  await page.getByTestId("sftp-key-input").fill(keys.one.pub.replace("proof-k1", "again"));
  await page.getByTestId("sftp-add-submit").click();
  log(`  duplicate: ${(await page.getByTestId("sftp-key-error").innerText()).replace(/\s+/g, " ")}`);
  check("the same key again is refused at the field", (await page.getByTestId("sftp-key-error").innerText()).includes("This key is already on the list, as proof-k1."));
  check("neither refusal sent anything", puts.length === 0);
  await page.keyboard.press("Escape");

  log("## A change made meanwhile is a conflict, then the keys are read again");
  const now = JSON.parse((await call(page, "GET", `/api/v1/websites/sites/${site.account_id}/sftp-keys`)).text);
  const stale = await call(page, "PUT", `/api/v1/websites/sites/${site.account_id}/sftp-keys`, { keys: [], expected_revision: now.revision - 1 });
  check("a stale revision is refused with 409 and changes nothing", stale.status === 409 && JSON.parse((await call(page, "GET", `/api/v1/websites/sites/${site.account_id}/sftp-keys`)).text).keys.length === 2, `HTTP ${stale.status}`);

  log("## A customer manages its own website's keys and not another's");
  await page.goto(origin + "/customers");
  await page.getByTestId("new-login").click();
  await page.getByTestId("create-login").waitFor();
  await page.getByTestId("login-username").fill(customer);
  await page.locator(`[data-testid=pick-website][data-domain="${domain}"]`).check();
  await page.getByTestId("create-login-submit").click();
  await page.getByTestId("setup-link-panel").waitFor();
  const setupLink = await page.getByTestId("setup-link-value").inputValue();
  await page.getByTestId("hide-setup-link").click();
  const { page: cust } = await context();
  await cust.goto(`${origin}/setup#${setupLink.split("#")[1] ?? ""}`);
  await cust.getByTestId("customer-setup-qr").waitFor();
  await cust.getByText("Cannot scan? Type the key", { exact: true }).click();
  const customerSecret = (await cust.getByTestId("customer-setup-secret").innerText()).replace(/\s+/g, "");
  await cust.locator("#customer-password").fill(customerPassword);
  await cust.locator("#customer-code").fill(totp(customerSecret, stepNow()));
  await cust.getByTestId("customer-setup-submit").click();
  // Setup ends on a welcome; its first button opens Websites.
  await cust.getByTestId("customer-setup-welcome").waitFor({ timeout: 180_000 });
  await cust.getByTestId("setup-welcome-websites").click();
  await cust.waitForURL((url) => url.pathname === "/websites", { timeout: 60_000 });
  check("the customer is signed in", (await cust.getByTestId("signed-in-as").innerText()).includes(customer));
  await cust.goto(filesURL(site.account_id, "") + "#sftp-access");
  await cust.getByTestId("sftp-status").waitFor();
  check("the customer sees its website's two keys", await keyRows(cust).count() === 2);
  await addKey(cust, keys.three.pub);
  await cust.waitForFunction(() => document.querySelectorAll("[data-testid=sftp-key]").length === 3);
  check("the customer adds an ECDSA key", (await keyRows(cust).nth(2).getByTestId("sftp-key-type").innerText()) === "ECDSA P-256");
  check("sftp with the customer's key works", sftp(site.username, keys.three, ["cd public_html", "ls -1"]).ok);
  await both(cust, "customer-sftp");
  const theirs = await call(cust, "GET", `/api/v1/websites/sites/${other.account_id}/sftp-keys`);
  const missing = await call(cust, "GET", `/api/v1/websites/sites/${"d".repeat(32)}/sftp-keys`);
  check("the customer cannot read another website's keys: the same 404 as a missing website", theirs.status === 404 && theirs.text === missing.text, `HTTP ${theirs.status}`);
  const grab = await call(cust, "PUT", `/api/v1/websites/sites/${other.account_id}/sftp-keys`, { keys: [keys.three.pub], expected_revision: other.revision });
  check("the customer cannot change another website's keys (404)", grab.status === 404, `HTTP ${grab.status}`);
  check("the other website's user does not accept the customer's key", !sftp(other.username, keys.three, ["pwd"]).ok);
  await cust.goto(filesURL(other.account_id, ""));
  await sleep(3000);
  check("the other website's Files page shows no SFTP access to the customer", (await cust.getByTestId("sftp-access").count()) === 0 && (await cust.getByText(otherDomain).count()) === 0);
  const adminView = JSON.parse((await call(page, "GET", `/api/v1/websites/sites/${other.account_id}/sftp-keys`)).text);
  check("the admin reads the other website's keys: none", Array.isArray(adminView.keys) && adminView.keys.length === 0);

  log("## Right to left");
  await page.goto(filesURL(site.account_id, "") + "#sftp-access");
  await page.getByTestId("sftp-status").waitFor();
  await page.evaluate(() => { document.documentElement.dir = "rtl"; document.documentElement.lang = "ar"; });
  await both(page, "sftp-rtl");
  await page.evaluate(() => { document.documentElement.dir = "ltr"; document.documentElement.lang = "en"; });

  check("no page error or unexpected console error", errors.length === 0, errors.slice(0, 3).join(" | "));
} catch (error) {
  check("the run finished", false, clean(error?.stack ?? error));
} finally {
  await browser.close();
  rmSync(keyDir, { recursive: true, force: true });
  log(`## ${results.filter(Boolean).length} passed, ${results.filter((ok) => !ok).length} failed`);
  process.exitCode = results.every(Boolean) ? 0 : 1;
}
