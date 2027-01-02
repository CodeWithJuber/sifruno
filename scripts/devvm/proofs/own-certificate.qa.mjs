// A website uses its own certificate, run by `proof.sh own-certificate`
// against a panel in the dev VM that runs as sifpanel with the real broker
// and Pebble as its certificate authority. This computer makes a throwaway
// authority and a certificate for the website with openssl, in a private
// folder it removes at the end. In a browser the website's customer is
// refused a key that is not the certificate's, in plain words, then
// installs the certificate (the key from a file); the web server serves it
// to a visitor who trusts only that authority, the admin's Certificates
// page lists it as the website's own, and neither a domain added to the
// website nor the certificate manager's renewal check after a restart
// replaces it, though it ends within 30 days. The customer goes back to a
// free certificate, and Pebble's comes. It prints no key, link, password
// or code.
//   node own-certificate.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin, guest] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const base = httpsOrigin || origin;
const customer = `own${Date.now().toString(36).slice(-5)}`;
let failed = 0;
const secretWords = [];
const safe = (text) => secretWords.reduce((t, word) => t.replaceAll(word, "(secret)"), text);
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${safe(String(detail))})` : ""}`); return ok; };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const errors = [];
const inGuest = (...args) => execFileSync(guest, args, { encoding: "utf8" });
const withInput = (input, ...args) => execFileSync(guest, args, { encoding: "utf8", input });

// ---- An authenticator app (RFC 6238, the panel's parameters) ------------------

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
  const now = () => Math.floor((Date.now() - 2000) / 30000);
  const next = Math.max(now(), (lastStep.get(secret) ?? 0) + 1);
  while (next > now() + 1) await sleep(500);
  lastStep.set(secret, next);
  return hotp(secret, next);
}
const newPassword = () => { const p = `proof ${randomBytes(12).toString("hex")}`; secretWords.push(p); return p; };

// ---- The panel without a browser ---------------------------------------------

class Client {
  constructor() { this.cookie = ""; this.csrf = ""; }
  async call(method, path, body) {
    const response = await fetch(origin + path, { method, headers: { Origin: origin, "Content-Type": "application/json", ...(this.cookie ? { Cookie: this.cookie, "X-CSRF-Token": this.csrf } : {}) },
      body: method === "GET" ? undefined : JSON.stringify(body ?? {}) });
    const cookie = response.headers.get("set-cookie");
    if (cookie) this.cookie = cookie.split(";")[0];
    const value = await response.json().catch(() => ({}));
    if (value?.csrf_token) this.csrf = value.csrf_token;
    return { status: response.status, value };
  }
}

// ---- A throwaway authority and certificate, made here with openssl -----------

const work = mkdtempSync(join(tmpdir(), "sifruno-own-certificate-"));
const file = (name) => join(work, name);
const openssl = (...args) => execFileSync("openssl", args, { cwd: work, stdio: ["ignore", "pipe", "pipe"], encoding: "utf8" });
const fingerprint = (pem) => openssl("x509", "-in", pem, "-noout", "-fingerprint", "-sha256").trim().replace(/^.*=/, "").replaceAll(":", "").toLowerCase();
// The key's base64 lines, to look for where it must not be, and to keep out
// of anything this prints.
const keyLines = (name) => readFileSync(file(name), "utf8").split("\n").filter((line) => line && !line.startsWith("-----"));
function makeCertificates(domain, run) {
  openssl("req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-keyout", "ca.key", "-out", "ca.pem", "-days", "60",
    "-subj", `/O=Sifruno proof/CN=Sifruno Proof CA ${run}`, "-addext", "basicConstraints=critical,CA:TRUE", "-addext", "keyUsage=critical,keyCertSign,cRLSign");
  openssl("req", "-new", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-keyout", "site.key", "-out", "site.csr", "-subj", `/CN=${domain}`);
  writeFileSync(file("site.ext"), `subjectAltName=DNS:${domain}\nbasicConstraints=CA:FALSE\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\n`);
  // 20 days: within the 30 days in which the panel renews its own.
  openssl("x509", "-req", "-in", "site.csr", "-CA", "ca.pem", "-CAkey", "ca.key", "-CAcreateserial", "-days", "20", "-extfile", "site.ext", "-out", "site.pem");
  // Another key, of no certificate here.
  openssl("genpkey", "-algorithm", "EC", "-pkeyopt", "ec_paramgen_curve:P-256", "-out", "other.key");
  for (const name of ["ca.key", "site.key", "other.key"]) secretWords.push(...keyLines(name));
}

// ---- Browsers -------------------------------------------------------------------

const host = httpsOrigin ? new URL(httpsOrigin).hostname : "";
const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", ...(host ? [`--host-resolver-rules=MAP ${host} 127.0.0.1`] : [])] });
async function open(name) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, ignoreHTTPSErrors: Boolean(httpsOrigin) });
  const page = await context.newPage();
  page.setDefaultTimeout(180_000);
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503)\b/.test(m.text())) errors.push(`${name}: ${m.text()}`); });
  return { name, context, page };
}
async function signIn({ page }, login, path) {
  await page.goto(base + path);
  await page.getByLabel("Username", { exact: true }).fill(login.name);
  await page.getByLabel("Password", { exact: true }).fill(login.password);
  await page.getByLabel("6-digit code", { exact: true }).fill(await code(login.secret));
  const answer = page.waitForResponse((r) => r.url().endsWith("/api/v1/session/login"));
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  return (await answer).status();
}
async function setUp({ page }, link, name) {
  await page.goto("about:blank");
  await page.goto(`${base}/setup#${link.split("#")[1]}`);
  const secret = (await page.getByTestId("customer-setup-secret").textContent()).replace(/\s+/g, "");
  secretWords.push(secret);
  const login = { name, password: newPassword(), secret };
  await page.getByLabel("Password", { exact: true }).fill(login.password);
  await page.getByTestId("customer-setup-code").fill(await code(secret));
  await page.getByTestId("customer-setup-submit").click();
  await page.getByTestId("customer-setup-welcome").waitFor();
  return login;
}
// Light and dark, at a desktop's and a phone's width, left to right and right
// to left: nothing runs out at the side. The key's box is empty whenever a
// picture is taken.
async function shoot(page, name, part) {
  const wide = [];
  for (const [width, height] of [[1440, 900], [390, 844]]) for (const theme of ["light", "dark"]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(([dark, d]) => { document.documentElement.classList.toggle("dark", dark); document.documentElement.dir = d; }, [theme === "dark", dir]);
    await page.getByTestId(part).scrollIntoViewIfNeeded();
    await page.waitForTimeout(250);
    const label = `${width}-${theme}-${dir}-${name}`;
    if (await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('[role="dialog"]')].some((e) => e.scrollWidth > e.clientWidth + 1))) wide.push(label);
    if ((theme === "light") === (dir === "ltr")) await page.screenshot({ path: join(outDir, `${label}.png`), mask: [page.getByTestId("own-certificate-key")] });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  check(`${name}: nothing runs out at the side at 1440 and 390 px, light and dark, both directions`, wide.length === 0, wide.join(", "));
}
const until = async (what, test, ms = 6 * 60_000) => { for (const since = Date.now(); Date.now() - since < ms; await sleep(5000)) if (test()) return true; return test(); };
const served = (domain) => inGuest("served", domain).trim();

let admin, site, domain;
try {
  domain = makeSite.replace(/^make:/, "");
  const www = `www.${domain}`, run = domain.split(".")[0];
  step("1. Pebble, the names, and a throwaway authority made here");
  console.log(`  ${inGuest("prepare", domain, www).trim()}`);
  makeCertificates(domain, run);
  const ours = fingerprint(file("site.pem"));
  console.log(`  the website's certificate: SHA-256 ${ours.slice(0, 16)}…, for ${domain} only, 20 days, issued by "Sifruno Proof CA ${run}"`);

  step("2. A PHP website with the free certificate, and its customer");
  admin = new Client();
  check("the access key signs in on the server", (await admin.call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const root = { name: "admin", password: newPassword(), secret: (await admin.call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret };
  secretWords.push(root.secret);
  check("the admin is set up", (await admin.call("POST", "/api/v1/session/setup/admin", { username: "admin", password: root.password, totp_code: await code(root.secret) })).status < 300);
  const made = await admin.call("POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" });
  let job = made.value.job;
  for (const since = Date.now(); job && !["succeeded", "failed"].includes(job.state) && Date.now() - since < 15 * 60_000;) { await sleep(3000); job = (await admin.call("GET", `/api/v1/websites/jobs/${job.id}`)).value.job ?? job; }
  site = ((await admin.call("GET", "/api/v1/websites/sites")).value.sites ?? []).find((s) => s.domain === domain);
  if (!check("the website is made", job?.state === "succeeded" && site, job?.state)) throw new Error("no website to go on with");
  check("it gets Pebble's certificate", await until("Pebble", () => /issuer=.*Pebble/i.test(served(domain))), served(domain));
  console.log(`  served: ${served(domain)}`);
  const login = await admin.call("POST", "/api/v1/session/customers", { username: customer, websites: [site.account_id] });
  check("the admin makes a login for the website's customer", login.status === 200 && /\/setup#/.test(login.value.setup_link ?? ""), String(login.status));

  step("3. The customer: a key that is not the certificate's is refused, in plain words");
  const c = await open("the customer's browser");
  const me = await setUp(c, login.value.setup_link, customer);
  const { page } = c, by = (id) => page.getByTestId(id);
  const domainsPage = `${base}/websites/sites/${site.account_id}/domains`;
  await page.goto(domainsPage);
  await by("own-certificate-open").waitFor();
  check("the Domains and SSL page offers Use your own certificate", await by("own-certificate-section").getAttribute("data-own") === "false");
  await shoot(page, "offered", "own-certificate-section");
  await by("own-certificate-open").click();
  const chain = readFileSync(file("site.pem"), "utf8") + readFileSync(file("ca.pem"), "utf8");
  await by("own-certificate-chain").fill(chain);
  await by("own-certificate-key").fill(readFileSync(file("other.key"), "utf8"));
  check("the form says the key stays on this server", /The key stays on this server/.test(await page.locator("#own-certificate-key-hint").innerText()));
  const refused = page.waitForResponse((r) => r.url().endsWith(`/${site.account_id}/own-certificate`));
  await by("own-certificate-install").click();
  const refusedAnswer = await refused;
  const refusedBody = await refusedAnswer.text();
  await by("own-certificate-problem").waitFor();
  const problem = await by("own-certificate-problem").innerText();
  check("the server refuses it (422) and the page says why and what to do", refusedAnswer.status() === 422 && /The private key does not belong to this certificate/.test(problem) && /keeps the certificate it had/.test(problem), `${refusedAnswer.status()} ${problem}`);
  check("the answer holds no key", !/PRIVATE KEY/.test(refusedBody) && !keyLines("other.key").some((line) => refusedBody.includes(line)));
  check("the key's box is empty again", await by("own-certificate-key").inputValue() === "");
  check("the website still serves Pebble's certificate", /Pebble/i.test(served(domain)), served(domain));
  await shoot(page, "refused", "own-certificate-section");

  step("4. The customer installs the certificate, the key from a file");
  await by("own-certificate-key-file").setInputFiles(file("site.key"));
  await page.waitForFunction(() => document.querySelector('[data-testid="own-certificate-key"]')?.value.includes("PRIVATE KEY"));
  const installed = page.waitForResponse((r) => r.url().endsWith(`/${site.account_id}/own-certificate`));
  await by("own-certificate-install").click();
  const installedAnswer = await installed;
  const installedBody = await installedAnswer.text();
  check("the server installs it (200)", installedAnswer.status() === 200, `${installedAnswer.status()} ${installedBody.slice(0, 300)}`);
  check("the answer holds no key", !/PRIVATE KEY/.test(installedBody) && !keyLines("site.key").some((line) => installedBody.includes(line)));
  await page.locator('[data-testid="own-certificate-section"][data-own="true"]').waitFor();
  check("the card names it, its issuer and its end", (await by("own-certificate-names").innerText()).includes(domain) && (await by("own-certificate-issuer").innerText()).includes(`Sifruno Proof CA ${run}`) && (await by("own-certificate-ends").innerText()).trim() !== "");
  check("and says the panel does not renew it, and browsers do not know its authority", /does not renew your own certificate/.test(await by("own-certificate-end-words").innerText()) && await by("own-certificate-untrusted").isVisible());
  check("the key's box is gone with the form", await by("own-certificate-key").count() === 0);
  await shoot(page, "installed", "own-certificate-section");
  check("the web server serves it", served(domain).includes(`fingerprint=${ours}`), served(domain));
  const visitor = withInput(readFileSync(file("ca.pem"), "utf8"), "verify", domain).trim();
  console.log(`  a visitor who trusts only the throwaway authority: ${visitor}`);
  check("a visitor who trusts only that authority gets the page over https, verified", /^curl=200 verify=0 \(ok\)$/.test(visitor), visitor);
  const record = inGuest("record");
  console.log(record.trim().split("\n").map((l) => `  ${l}`).join("\n"));
  check("the panel's record is its own and private, names the certificate by fingerprint, and holds no PEM", /^sifpanel 600, PEM blocks: 0$/m.test(record) && record.includes(ours.slice(0, 16)) && record.includes(customer), record);
  const nowhere = withInput(`${keyLines("site.key").join("\n")}\n`, "nowhere").trim();
  check("no file of the panel (its state, its log) holds the key", nowhere === "0", nowhere);

  step("5. The admin's Certificates page lists it as the website's own");
  const a = await open("the admin's browser");
  check("the admin signs in", await signIn(a, root, "/server/certificates") === 200);
  await a.page.goto(`${base}/server/certificates`);
  const row = a.page.locator(`[data-testid="certificate-row"][data-domain="${domain}"]`);
  await row.waitFor();
  check("its row says The website's own certificate", (await row.getByTestId("certificate-own").innerText()).includes("own certificate"));
  await shoot(a.page, "certificates", "certificates-page");

  step("6. Neither a new domain nor the renewal check replaces it");
  let mark = Number(inGuest("log-lines").trim());
  const now = (await admin.call("GET", `/api/v1/websites/sites/${site.account_id}`)).value;
  const added = await admin.call("POST", `/api/v1/websites/sites/${site.account_id}/domain-add`, { domain: www, expected_revision: now.revision });
  check(`the admin adds ${www}`, added.status === 200 && added.value.aliases?.[0]?.https === "not_in_certificate", `${added.status} ${JSON.stringify(added.value.aliases)}`);
  await sleep(20_000);
  check("the website still serves its own certificate", served(domain).includes(`fingerprint=${ours}`), served(domain));
  await page.reload();
  await by("own-certificate-not-named").waitFor();
  check(`the page says it does not name ${www}, which is on http`, (await by("own-certificate-not-named").innerText()).includes(www) && await page.locator(`[data-testid="domain-row"][data-domain="${www}"]`).getAttribute("data-https") === "not_in_certificate");
  await shoot(page, "not-named", "domains-section");
  // The panel stops, and the certificate manager's last attempts move two
  // hours back: at its first check after the start, two minutes later, a
  // certificate with 20 days left would be renewed if it were not the
  // website's own.
  // No page stays open over the stop: one that reads on would report the
  // refused connections as its errors. Step 7 opens the customer's again.
  await a.page.close();
  await page.goto("about:blank");
  const stopped = inGuest("stop-backdate").trim();
  console.log(`  ${stopped}`);
  const back = /moved to (\S+)$/.exec(stopped)?.[1] ?? "";
  console.log(`  ${inGuest("panel").trim().split("\n").join(" | ")}`);
  mark = Number(inGuest("log-lines").trim());
  console.log("  waiting for the renewal check, two minutes after the start…");
  await sleep(150_000);
  const after = inGuest("log-since", String(mark), site.account_id).trim();
  console.log(after ? after.split("\n").map((l) => `    ${l}`).join("\n") : "    (the certificate manager wrote nothing about the website)");
  const attempt = inGuest("attempt", site.account_id).trim();
  // The access key's session ends with a restart; password sessions are saved.
  if (!(await admin.call("GET", "/api/v1/session")).value.authenticated) check("the admin signs in on the server again", (await admin.call("POST", "/api/v1/session/login", { username: root.name, password: root.password, totp_code: await code(root.secret) })).status === 200);
  check("the renewal check, free to act and with 20 days left, leaves it: still served", served(domain).includes(`fingerprint=${ours}`), served(domain));
  check("the certificate manager made no attempt for the website (its last attempt is the one moved back)", back !== "" && Date.parse(attempt) === Date.parse(back), `${attempt} ${back}`);
  check("and its log says nothing about asking for one", !/certificate installed|asks for|no certificate asked for/.test(after), after);

  step("7. The customer goes back to a free certificate");
  await page.goto(domainsPage);
  if (!await by("own-certificate-section").waitFor({ timeout: 30_000 }).then(() => true, () => false)) check("the customer signs in again after the restart", await signIn(c, me, `/websites/sites/${site.account_id}/domains`) === 200);
  await by("free-certificate-open").waitFor();
  await by("free-certificate-open").click();
  await by("free-certificate-dialog").waitFor();
  await shoot(page, "free-ask", "free-certificate-dialog");
  await by("free-certificate-confirm").click();
  await page.locator('[data-testid="own-certificate-section"][data-free-asked="true"]').waitFor();
  check("the card says the own certificate stays until the free one is installed", /stays in force until the free one is installed/.test(await by("own-certificate-end-words").innerText()));
  check("Pebble's certificate comes, for both names", await until("Pebble", () => /Pebble/i.test(served(domain)) && /curl=200 verify=0 \(ok\)/.test(inGuest("pebble", www))), `${served(domain)} ${inGuest("pebble", www)}`);
  console.log(`  served: ${served(domain)}; ${www}: ${inGuest("pebble", www).trim()}`);
  await page.reload();
  await page.locator('[data-testid="own-certificate-section"][data-own="false"]').waitFor();
  check(`the page offers Use your own certificate again, and ${www} is on https`, await page.locator(`[data-testid="domain-row"][data-domain="${www}"]`).getAttribute("data-https") === "on");
  await shoot(page, "free-again", "domains-section");

  step("8. What Activity says");
  const activity = (await admin.call("GET", "/api/v1/activity?limit=200")).value.items ?? [];
  const mine = activity.filter((e) => ["install-website-own-certificate", "free-website-certificate"].includes(e.operation));
  console.log(`  ${mine.map((e) => `${e.operation} ${e.status}`).join(", ")}`);
  check("Activity has the customer's install and going back to free", mine.some((e) => e.operation === "install-website-own-certificate" && e.status === 200 && String(e.actor).includes(customer))
    && mine.some((e) => e.operation === "free-website-certificate" && e.status === 200 && String(e.actor).includes(customer)), JSON.stringify(mine.slice(0, 4)));
  check("no Activity entry holds the key", !keyLines("site.key").some((line) => JSON.stringify(activity).includes(line)));
  check("no page reports a script error", errors.length === 0, errors.join(" | "));
} catch (error) {
  check("the run finished", false, String(error?.stack ?? error).slice(0, 900));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`), mask: [page.getByTestId("customer-setup-secret"), page.getByTestId("own-certificate-key")] }).catch(() => {});
} finally {
  try {
    if (site) {
      const now = (await admin.call("GET", `/api/v1/websites/sites/${site.account_id}`)).value;
      const gone = await admin.call("POST", `/api/v1/websites/sites/${site.account_id}/delete`, { confirm_domain: domain, expected_revision: now.revision });
      console.log(`  the proof's website deleted at the end: HTTP ${gone.status}`);
    }
    console.log(`  ${inGuest("finish").trim()}`);
  } catch (error) { console.log(`  the proof's website or its /etc/hosts line may still be on the server: ${String(error?.message ?? error).split("\n")[0]}`); }
  rmSync(work, { recursive: true, force: true });
  await browser.close();
}
console.log(failed ? `\n${failed} check(s) FAILED` : "\nall checks passed");
process.exit(failed ? 1 : 0);
