// Browser checks of the panel's newer screens, run by `proof.sh panel-screens`
// against a real panel, broker, MariaDB, OpenLiteSpeed, PowerDNS and SFTP
// storage in the dev VM: a website's limits, a folder of it packed, unpacked
// and copied on its Files page, its DNS zone, its email when
// proof.sh email has set the mail server up, its customers, the admin's own
// note of it, which no customer is sent, the backup storage, the copy of the
// server's settings, and a deleted website brought back from its backup. It
// takes screenshots at 1440 and 390 px and checks that no page scrolls
// sideways. The admin's password, authenticator key and the backup password
// exist only in this process, and so does the mailbox's, which the VM reads
// from stdin.
//   node panel-screens.qa.mjs <origin> <key-file> <out-dir> <domain> <guest-command> [chrome]
// guest-command runs panel-screens.guest.sh in the VM with the words after it.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, domain, guestCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const run = Date.now().toString(36).slice(-5);
const adminPassword = `qa admin ${randomBytes(12).toString("hex")}`;
const checks = [], errors = [];
const check = (name, ok, detail = "") => { checks.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const guest = (...words) => execFileSync(guestCommand, words, { encoding: "utf8", timeout: 600_000 }).trim();
const guestReads = (input, ...words) => execFileSync(guestCommand, words, { encoding: "utf8", timeout: 600_000, input }).trim();

// RFC 6238 with the panel's parameters, to act as the authenticator app.
function totp(secret, step) {
  let bits = "";
  for (const c of secret) bits += "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0");
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)));
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(step));
  const h = createHmac("sha1", key).update(msg).digest();
  return String((h.readUInt32BE(h[h.length - 1] & 15) & 0x7fffffff) % 1000000).padStart(6, "0");
}

const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}) });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
const page = await context.newPage();
page.setDefaultTimeout(60_000);
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422)\b/.test(m.text())) errors.push(`console: ${m.text()} ${new Date().toISOString().slice(11, 19)} ${m.location().url}`); });
const by = (id) => page.getByTestId(id);
// A page as a person opens it. The emulated VM can take longer than a page
// waits for a busy server; the page then says so and offers "Try again".
async function open(path, ready) {
  await page.goto(origin + path);
  const again = page.getByRole("button", { name: "Try again", exact: true }).first();
  for (let tries = 0; tries < 5; tries++) {
    await by(ready).or(again).first().waitFor();
    if (await by(ready).isVisible()) return;
    console.log(`  ${(await page.getByRole("alert").first().innerText()).split("\n")[0]} Pressing Try again.`);
    await again.click();
    // The page gives the server 10 seconds again.
    await by(ready).waitFor({ timeout: 12_000 }).catch(() => {});
  }
}

const call = (method, url, body) => page.evaluate(async ({ method, url, body }) => {
  const headers = { Accept: "application/json" };
  if (method !== "GET") {
    headers["Content-Type"] = "application/json";
    headers["X-CSRF-Token"] = (await (await fetch("/api/v1/session")).json()).csrf_token;
  }
  const response = await fetch(url, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const text = await response.text();
  let json; try { json = JSON.parse(text); } catch { /* not JSON */ }
  return { status: response.status, text, json };
}, { method, url, body });
const siteOf = async (id) => (await call("GET", `/api/v1/websites/sites/${id}`)).json;
async function until(what, seconds, read) {
  const since = Date.now();
  while (Date.now() - since < seconds * 1000) {
    if (await read()) return true;
    await sleep(3000);
  }
  console.log(`  gave up after ${seconds} s waiting for ${what}`);
  return false;
}

// One screen at both widths: a screenshot each, and no sideways scrolling.
async function shoot(name) {
  for (const [width, height] of [[390, 844], [1440, 900]]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(() => scrollTo(0, 0)); // or the sticky bar lands in the middle of the picture
    // The browser draws a file's row only near the visible part of the page, so
    // a picture of the whole page would show those further down empty.
    const drawn = (how) => page.evaluate((how) => { for (const row of document.querySelectorAll('[data-testid="file-row"]')) row.style.contentVisibility = how; }, how);
    await drawn("visible");
    await sleep(600);
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    check(`${name} fits at ${width} px`, wide <= 1, `${wide} px too wide`);
    await page.screenshot({ path: join(outDir, `${width}-${name}.png`), fullPage: true, mask: [by("backup-password"), by("mailbox-password"), by("password-value")] });
    await drawn("");
  }
}

try {
  console.log("## The admin signs in");
  await page.goto(origin + "/");
  await by("setup-key").waitFor();
  await page.getByLabel("Access key", { exact: true }).fill(readFileSync(keyFile, "utf8").trim());
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await by("setup-account").waitFor();
  await page.getByLabel("Username", { exact: true }).fill("admin");
  await page.getByLabel("Password", { exact: true }).fill(adminPassword);
  await page.getByLabel("Password again", { exact: true }).fill(adminPassword);
  await page.getByRole("button", { name: "Continue", exact: true }).click();
  await by("setup-code").waitFor();
  const secret = (await by("setup-secret").textContent()).replace(/\s+/g, "");
  await page.getByLabel("6-digit code from the app", { exact: true }).fill(totp(secret, Math.floor(Date.now() / 30000)));
  await page.getByRole("button", { name: "Create admin account", exact: true }).click();
  await by("signed-in-as").waitFor({ timeout: 180_000 });
  check("the admin is signed in", true);

  const make = async (name) => {
    const started = await call("POST", "/api/v1/websites/php", { domain: name, php_version: "8.3", database: "create", database_password: `qa db ${randomBytes(12).toString("hex")}` });
    const job = started.json?.job;
    if (!job) throw new Error(`the panel did not start making ${name}: HTTP ${started.status} ${started.text.slice(0, 300)}`);
    let state;
    await until(`${name} to be made`, 900, async () => { state = (await call("GET", `/api/v1/websites/jobs/${job?.id}`)).json?.job?.state; return state === "succeeded" || state === "failed"; });
    check(`the website ${name} is made`, state === "succeeded", `${started.status} ${state}`);
    return (await call("GET", "/api/v1/websites/sites")).json.sites.find((s) => s.domain === name);
  };
  const saveHome = async (id, text) => call("POST", `/api/v1/websites/sites/${id}/files/save`, { path: "public_html/proof.html", content: text, expected_version: "" });
  const site = await make(domain);
  const id = site.account_id, words = `Kept words ${run}`;
  const wrote = await saveHome(id, `<h1>${words}</h1>\n`);
  check("it holds a page of its own", wrote.status === 200, `HTTP ${wrote.status} ${wrote.text.slice(0, 200)}`);

  console.log("## Limits on its Settings page");
  await open(`/websites/sites/${id}/settings`, "change-limits");
  await by("change-limits").click();
  await by("limits-processes").waitFor();
  await by("limits-processes").fill("50");
  await by("limits-speed").fill("20");
  await by("limits-operations").fill("500");
  await by("limits-note").fill("Proof of the limits form");
  await shoot("limits-form");
  // The form reads the website's plan before it can save; on a busy server
  // that read can fail, and the form then offers "Try again".
  for (let tries = 0; tries < 5 && await by("save-limits").isDisabled(); tries++) {
    await by("limits-plan-problem").waitFor({ timeout: 12_000 }).catch(() => {});
    if (!await by("limits-plan-problem").isVisible()) continue;
    console.log("  The website's plan could not be read in time. Pressing Try again.");
    await by("limits-plan-problem").getByRole("button", { name: "Try again", exact: true }).click();
    await by("limits-plan-problem").waitFor({ state: "hidden", timeout: 12_000 }).catch(() => {});
  }
  await by("save-limits").click();
  await by("site-limits-outcome").waitFor();
  const limits = (await siteOf(id)).limits;
  console.log(`  the panel answers: ${JSON.stringify(limits)}`);
  check("the new limits are in force", limits.processes === 50 && JSON.stringify(limits).includes("500"), JSON.stringify(limits));
  await shoot("limits-changed");

  console.log("## A folder is packed, unpacked and copied on its Files page");
  {
    const filesBase = `/api/v1/websites/sites/${id}/files`;
    for (const path of ["public_html/shop", "public_html/shop/pages", "kept"]) {
      const made = await call("POST", `${filesBase}/folder`, { path });
      check(`the folder ${path} is made`, made.status === 200, `HTTP ${made.status} ${made.text.slice(0, 200)}`);
    }
    const shopWords = `Shop words ${run}`;
    for (const [path, content] of [["public_html/shop/pages/tea.html", `<h1>${shopWords}</h1>\n`], ["public_html/shop/list.txt", "tea\n"]]) {
      const saved = await call("POST", `${filesBase}/save`, { path, content, expected_version: "" });
      check(`the file ${path} is saved`, saved.status === 200, `HTTP ${saved.status} ${saved.text.slice(0, 200)}`);
    }
    const row = (name) => page.locator(`[data-testid="file-row"][data-name="${name}"]`);
    const fromMenu = async (name, item) => { await row(name).getByTestId("entry-actions").click(); await by(item).click(); };
    // What the page says once the work is done; the dialog closes by itself.
    const outcome = async (dialog) => {
      await dialog.waitFor({ state: "hidden", timeout: 300_000 });
      await by("files-notice").waitFor();
      const said = (await by("files-notice").innerText()).replace(/\s+/g, " ").trim();
      console.log(`  the page says: ${said}`);
      return said;
    };
    await open(`/websites/sites/${id}/files?path=public_html`, "files-table");
    await fromMenu("shop", "compress-entry");
    await by("compress-form").waitFor();
    check("the .zip is named after the folder", (await by("compress-name").inputValue()) === "shop.zip", await by("compress-name").inputValue());
    await shoot("files-compress");
    await by("compress-submit").click();
    const packed = await outcome(by("compress-form"));
    check("the folder is packed into shop.zip", /^Made shop\.zip \(.+\) from 2 files and 1 folder\.$/.test(packed), packed);
    await row("shop.zip").waitFor();
    check("a visitor does not get the .zip", !guest("page", domain, "shop.zip").startsWith("PK"));
    await fromMenu("shop.zip", "extract-entry");
    await by("extract-form").waitFor();
    await by("extract-name").fill("shop-again");
    await shoot("files-extract");
    await by("extract-submit").click();
    const unpacked = await outcome(by("extract-form"));
    check("the .zip is unpacked into a new folder", unpacked.startsWith("Extracted 2 files and 1 folder into /public_html/shop-again."), unpacked);
    let served = "";
    await until("the website to serve the unpacked page", 240, async () => { served = guest("page", domain, "shop-again/pages/tea.html"); return served.includes(shopWords); });
    check("the website serves the unpacked page", served.includes(shopWords), served.slice(0, 200));
    await fromMenu("shop", "copy-entry");
    const picker = by("files-dialog");
    await picker.getByTestId("move-form").waitFor();
    await picker.getByTestId("move-crumb").first().click();
    await picker.locator('[data-testid="move-folder"][data-name="kept"]').click();
    await picker.getByTestId("move-current").filter({ hasText: "kept" }).waitFor();
    await picker.getByTestId("move-effect").first().waitFor();
    await shoot("files-copy");
    await picker.getByTestId("move-submit").click();
    const copied = await outcome(picker);
    check("the folder is copied to the home folder's kept", /^Copied 2 files and 2 folders\b.* into \/kept\./.test(copied), copied);
    const keptPage = await call("GET", `${filesBase}/content?path=${encodeURIComponent("kept/shop/pages/tea.html")}`);
    check("the copy holds the page", keptPage.json?.content?.includes(shopWords), `HTTP ${keptPage.status}`);
    const over = await call("POST", `${filesBase}/copy`, { path: "public_html", names: ["shop"], to: "kept" });
    check("a second copy over it is refused, naming the folder", over.status === 409 && over.text.includes("shop"), `HTTP ${over.status} ${over.text.slice(0, 200)}`);
    await shoot("files-done");
    // As the page is, without what shoot does for its pictures.
    await page.setViewportSize({ width: 390, height: 844 });
    const last = by("file-row").last();
    await last.scrollIntoViewIfNeeded();
    await sleep(600);
    check("on a phone, the last file of the list is drawn once scrolled to", await last.evaluate((row) => getComputedStyle(row).contentVisibility === "auto" && row.firstElementChild.checkVisibility({ contentVisibilityAuto: true })));
    await page.setViewportSize({ width: 1440, height: 900 });
  }

  console.log("## Its DNS zone, on real PowerDNS");
  await open(`/websites/sites/${id}/domains`, "enable-dns");
  await by("enable-dns").click();
  await by("dns-hosted").waitFor();
  check("dig reads the website's address from this server", guest("dig", domain, "A") === "203.0.113.10");
  await by("open-add-record").click();
  await by("record-type").selectOption("MX");
  await by("record-values").fill("10 mail.example.com");
  await by("save-record").click();
  await page.locator('[data-testid="zone-record"][data-type="MX"]').waitFor();
  const mx = guest("dig", domain, "MX");
  check("dig reads the MX record added in the browser", mx === "10 mail.example.com.", mx);
  await by("record-dialog").waitFor({ state: "detached" });
  await shoot("dns-zone");

  const other = await make(`other-${domain}`);
  console.log("## The server's DNS page: every website's zone in one list");
  const dnsRow = (name) => page.locator(`[data-testid="dns-page-row"][data-domain="${name}"]`);
  await open("/server/dns", "dns-page-table");
  const sets = (await call("GET", `/api/v1/websites/sites/${id}/dns`)).json.record_sets.length;
  check("the website's zone is listed as hosted here", (await dnsRow(domain).getAttribute("data-state")) === "hosted");
  check("with as many records as its own page has", (await dnsRow(domain).getByTestId("dns-page-records").innerText()).trim() === String(sets), `${await dnsRow(domain).getByTestId("dns-page-records").innerText()} against ${sets}`);
  check("nothing in it needs a look", (await dnsRow(domain).getAttribute("data-needs")) === null);
  check("the website without a zone is listed as not hosted here", (await dnsRow(`other-${domain}`).getAttribute("data-state")) === "none");
  const named = await by("dns-page-nameserver").allInnerTexts(), served = guest("dig", domain, "NS").split(/\s+/).map((name) => name.replace(/\.$/, ""));
  check("the page names the two name servers that dig reads from the zone", named.length === 2 && [...named].sort().join() === [...served].sort().join(), `${named.join()} against ${served.join()}`);
  await shoot("dns-page");
  await by("dns-page-show").selectOption("none");
  await dnsRow(domain).waitFor({ state: "detached" });
  check("the filter leaves the websites whose DNS is elsewhere, and the address keeps it", await dnsRow(`other-${domain}`).isVisible() && page.url().endsWith("/server/dns?show=none"), page.url());
  await by("dns-page-show").selectOption("all");
  await by("dns-page-search").fill(domain);
  await dnsRow(domain).getByTestId("dns-page-open").click();
  await by("dns-hosted").waitFor();
  check("its button opens the DNS records on the website's own page", new URL(page.url()).pathname === `/websites/sites/${id}/domains` && page.url().endsWith("#dns"), page.url());

  console.log("## The server's Certificates page: every website with its certificate");
  const certificateRow = (name) => page.locator(`[data-testid="certificate-row"][data-domain="${name}"]`);
  await open("/server/certificates", "certificates-table");
  const sites = (await call("GET", "/api/v1/websites/sites")).json.sites.filter((site) => site.state !== "partly_deleted");
  const certified = await by("certificate-row").evaluateAll((rows) => rows.map((row) => `${row.dataset.domain} ${row.dataset.state === "none" ? "none" : "has one"}`).sort().join());
  check("every website is listed, with a certificate where the server has one", certified === sites.map((site) => `${site.domain} ${site.https.on ? "has one" : "none"}`).sort().join(), certified);
  const setUp = sites.every((site) => site.certificates_set_up !== false);
  check("it says once whether the server gets certificates at all", (await by("certificates-off").count()) === (setUp ? 0 : 1), `${await by("certificates-off").count()} with set up ${setUp}`);
  await shoot("certificates-page");
  await by("certificates-search").fill(domain);
  await certificateRow(domain).getByTestId("certificate-open").click();
  await by("always-https-section").waitFor();
  check("a row opens the domains and certificate on the website's own page", new URL(page.url()).pathname === `/websites/sites/${id}/domains`, page.url());
  const mailHost = guest("mail-host");
  if (mailHost) {
    console.log(`## Its email, on the real mail server ${mailHost}`);
    await page.goto(`${origin}/email?site=${id}`);
    await by("open-enable-email").click();
    await shoot("email-turn-on");
    await by("allowance-dialog-confirm").click();
    await by("no-mailboxes").waitFor();
    check("email is on", (await by("email-state").innerText()) === "Email is on");
    await by("open-new-mailbox").click();
    await by("mailbox-name").fill("info");
    await by("generate-password").click();
    const mailPassword = await by("mailbox-password").inputValue();
    await shoot("email-new-mailbox");
    await by("new-mailbox-dialog-confirm").click();
    await page.locator('[data-testid="mailbox"][data-name="info"]').waitFor();
    // The server makes the signing keys right after it takes the domain.
    await until("the signing keys", 180, async () => { await page.reload(); await by("email-records").waitFor(); return (await by("dkim-pending").count()) === 0; });
    await shoot("email-mailboxes");
    await by("open-write-dns").click();
    await shoot("email-write-dns");
    await by("confirm-write-dns").click();
    await by("records-all-ok").waitFor();
    await shoot("email-records-written");
    const moved = guest("dig", domain, "MX"), spf = guest("dig", domain, "TXT");
    check("dig reads the MX record the page wrote, in place of the one before", moved === `10 ${mailHost}.`, moved);
    check("and the SPF record", spf.includes("v=spf1"), spf);
    const read = guestReads(mailPassword, "mail", `info@${domain}`);
    check("a message from outside is read with the password the page made", read.includes("from outside"), read);
    console.log("## Several mailboxes at once, from a list");
    const emailUrl = `/api/v1/websites/sites/${id}/email`;
    await by("open-several-mailboxes").click();
    await by("several-mailboxes-list").fill(`anna\nben@${domain}, ben-typed-password-42, 60\ninfo`);
    await by("several-mailboxes-size").fill("50");
    await by("several-mailboxes-size-unit").selectOption("MB");
    await by("several-mailboxes-confirm").click();
    const wrongLine = await by("several-mailboxes-error").innerText();
    check("a name that exists already is found before anything is made", wrongLine.includes(`Line 3: info@${domain} exists already`) && (await call("GET", emailUrl)).json.mailboxes.length === 1, wrongLine);
    await by("several-mailboxes-list").fill(`Email,Password,Size\nanna\nben@${domain}, ben-typed-password-42, 60`);
    await by("several-mailboxes-confirm").click();
    await by("several-mailboxes-result").getByText("Made 2 mailboxes.").waitFor({ timeout: 120_000 });
    const annaPassword = await page.locator('[data-testid="several-mailboxes-password"][data-name="anna"] code').innerText();
    check("the panel shows the password it made for anna, and not the one the list gave ben", annaPassword.length === 20 && (await by("several-mailboxes-password").count()) === 1, annaPassword.length);
    await shoot("email-several-mailboxes");
    await by("several-mailboxes-close").click();
    const sizes = (await call("GET", emailUrl)).json.mailboxes.map((m) => `${m.name} ${m.quota_mb}`).sort().join();
    check("both are on the mail server, each with its size", sizes === "anna 50,ben 60,info 1024", sizes);
    const annaRead = guestReads(annaPassword, "mail", `anna@${domain}`);
    check("a message to anna is read with the password the panel made", annaRead.includes("from outside"), annaRead);
    const benRead = guestReads("ben-typed-password-42", "mail", `ben@${domain}`);
    check("and one to ben with the password from the list", benRead.includes("from outside"), benRead);
    // The rest of this proof works with one mailbox.
    for (const name of ["anna", "ben"]) {
      const now = (await call("GET", emailUrl)).json;
      const gone = await call("POST", `${emailUrl}/mailboxes/delete`, { expected_revision: now.revision, expected_version: now.version, name });
      check(`${name} is deleted again`, gone.status === 200, `HTTP ${gone.status} ${gone.text.slice(0, 200)}`);
    }
    await page.reload();
    await page.locator('[data-testid="mailbox"][data-name="info"]').waitFor();
    const webmailHost = guest("webmail-host");
    if (webmailHost) {
      const opens = await by("open-webmail").getAttribute("href"), signIn = await by("open-webmail-mailbox").getAttribute("href");
      check("the page has a link to webmail at the mail server's name", opens === `https://${webmailHost}/`, opens);
      const filled = guest("webmail-filled", signIn);
      check("and one beside the mailbox, which opens webmail's sign-in page with its address filled in", filled === `info@${domain}`, `${signIn}: ${filled}`);
    } else console.log("SKIP  the links to webmail: proof.sh webmail installs it");
    console.log("## Its forwarders, and mail for addresses that do not exist");
    await page.reload();
    await by("open-new-forwarder").click();
    await by("forwarder-name").fill("sales");
    await by("forwarder-to").fill(`inof@${domain}`);
    await by("forwarder-dialog-confirm").click();
    const typo = await by("forwarder-to-error").innerText();
    check("a misspelled address of the website is found", typo.includes(`inof@${domain} does not exist`), typo);
    await by("forwarder-to").fill("someone@outside.example.org");
    const warned = await by("forward-elsewhere").innerText();
    check("before a forwarder to another provider is saved, the page says what may happen", /spam or refuse it/.test(warned) && /Nobody is told/.test(warned), warned);
    await shoot("email-new-forwarder");
    await by("forwarder-to").fill("someone@outside.example.con");
    await by("forwarder-dialog-confirm").click();
    const ending = await by("forwarder-dialog-problem").innerText();
    check("an ending the mail server does not know is named, and nothing is saved", ending.includes("someone@outside.example.con, so nothing was saved") && (await by("forwarder").count()) === 0, ending);
    await shoot("email-forwarder-refused");
    // Only addresses of this website are saved: no mail leaves the VM.
    await by("forwarder-to").fill(`info@${domain}`);
    await by("forwarder-dialog-confirm").click();
    await page.locator('[data-testid="forwarder"][data-name="sales"]').waitFor();
    await by("open-new-forwarder").click();
    await by("forwarder-name").fill("chain");
    await by("forwarder-to").fill(`sales@${domain}`);
    await by("forwarder-dialog-confirm").click();
    const chain = await by("forwarder-to-error").innerText();
    check("a forwarder to a forwarder is refused", chain.includes(`sales@${domain} is a forwarder itself`), chain);
    await by("forwarder-dialog").getByRole("button", { name: "Cancel" }).click();
    await by("open-catch-all").click();
    await by("catch-all-mailbox").selectOption("info");
    await shoot("email-catch-all");
    await by("catch-all-dialog-confirm").click();
    await page.locator('[data-testid="email-catch-all"][data-on="true"]').waitFor();
    await shoot("email-forwarders");
    const passedOn = guestReads(mailPassword, "mail", `info@${domain}`, `sales@${domain}`);
    check("a message to the forwarder is read in the mailbox", passedOn.includes(`from outside to sales@${domain}`), passedOn);
    // Someone else changes the catch-all while a dialog is open.
    await by("mailbox-actions").click();
    await by("open-delete-mailbox").click();
    const now = (await call("GET", `/api/v1/websites/sites/${id}/email`)).json;
    const crossed = await call("POST", `/api/v1/websites/sites/${id}/email/forwarders`, { expected_revision: now.revision, name: "extra", to: [`info@${domain}`] });
    await by("delete-mailbox-dialog-confirm").click();
    const stale = await by("delete-mailbox-dialog-problem").innerText();
    check("a deletion for an older page is refused, and nothing is deleted", crossed.status === 200 && stale.includes("changed after you opened the page") && (await by("mailbox").count()) === 1, `${crossed.status} ${stale}`);
    await shoot("email-changed-meanwhile");
    await by("delete-mailbox-dialog").getByRole("button", { name: "Keep it" }).click();
    // A suspended website's forwarders go on, and the admin may stop them.
    const state = async (to) => call("POST", `/api/v1/websites/sites/${id}/state`, { state: to, expected_revision: (await siteOf(id)).revision });
    const suspended = await state("suspended");
    await page.reload();
    await by("email-not-live").waitFor();
    check("a suspended website's page has no link to webmail", (await by("open-webmail").count()) + (await by("open-webmail-mailbox").count()) + (await by("email-webmail").count()) === 0);
    await shoot("email-suspended");
    await page.locator('[data-testid="forwarder"][data-name="extra"]').getByTestId("open-delete-forwarder").click();
    await by("delete-forwarder-dialog-confirm").click();
    await page.locator('[data-testid="forwarder"][data-name="extra"]').waitFor({ state: "detached" });
    check("while the website is suspended the admin deletes a forwarder, and can only turn the catch-all off besides", suspended.status === 200 && (await by("open-change-forwarder").count()) + (await by("open-new-forwarder").count()) === 0 && (await by("open-catch-all").innerText()) === "Turn off", `HTTP ${suspended.status}`);
    const resumed = await state("active");
    check("the website is resumed", resumed.status === 200, `HTTP ${resumed.status} ${resumed.text.slice(0, 200)}`);
    await page.reload();
    await by("mailbox-actions").waitFor();
    // Once this page is open, another website makes a forwarder to the mailbox.
    const theirs = `/api/v1/websites/sites/${other.account_id}/email`, seen = { expected_revision: (await siteOf(other.account_id)).revision };
    const theirOn = await call("POST", `${theirs}/enable`, { ...seen, allowance_mb: 100 });
    const theirForwarder = await call("POST", `${theirs}/forwarders`, { ...seen, name: "orders", to: [`info@${domain}`] });
    check("another website passes mail on to the mailbox", theirOn.status === 200 && theirForwarder.status === 200, `HTTP ${theirOn.status} ${theirForwarder.status} ${theirForwarder.text.slice(0, 200)}`);
    await by("mailbox-actions").click();
    await by("open-delete-mailbox").click();
    const goesToo = await by("goes-too").innerText();
    check("deleting the mailbox names the catch-all and the forwarder that go with it", goesToo.includes("catch-all is turned off") && goesToo.includes(`sales@${domain}`), goesToo);
    const alsoLost = await by("named-elsewhere").innerText();
    check("and says that the other website's mail is lost with it", alsoLost.includes(`passes mail on to this mailbox: ${other.domain}.`) && /cannot become a forwarder/.test(alsoLost), alsoLost);
    await shoot("email-delete-mailbox");
    await by("delete-mailbox-dialog-confirm").click();
    await by("no-mailboxes").waitFor();
    check("and that is what happens", (await by("no-forwarders").count()) === 1 && (await by("email-catch-all").getAttribute("data-on")) === "false");
    const missing = await by("missing-addresses").innerText();
    check("then the page names the address and whose forwarder leads to it", missing.includes(`info@${domain}`) && missing.includes(`From a forwarder of ${other.domain}`), missing);
    await by("open-new-forwarder").click();
    await by("forwarder-name").fill("info");
    await by("forwarder-to").fill("someone@outside.example.org");
    await by("forwarder-dialog-confirm").click();
    const taken = await by("forwarder-dialog-problem").innerText();
    check("and the name cannot become a forwarder", taken.includes(`A forwarder of ${other.domain} already passes mail on to this address`), taken);
    await shoot("email-forwarder-elsewhere");
    await by("forwarder-dialog").getByRole("button", { name: "Cancel" }).click();
    const theirOff = await call("POST", `${theirs}/disable`, { ...seen, domain: other.domain });
    check("the other website's email is off again", theirOff.status === 200, `HTTP ${theirOff.status} ${theirOff.text.slice(0, 200)}`);
    await by("open-disable-email").click();
    await by("disable-domain").fill(domain);
    await shoot("email-turn-off");
    await by("disable-email-dialog-confirm").click();
    await by("email-off").waitFor();
    check("email is off again", (await by("email-state").innerText()) === "Email is off");
    await by("email-recent").locator("summary").click();
    await shoot("email-off");
  }

  console.log("## Its customers, from the website's own page");
  const customer = `qacust${run}`;
  const login = await call("POST", "/api/v1/session/customers", { username: customer, websites: [other.account_id] });
  check("a customer login for another website is made", login.status < 300, `HTTP ${login.status} ${login.status < 300 ? "" : login.text.slice(0, 200)}`);
  await open(`/websites/sites/${id}`, "change-customers");
  await by("change-customers").click();
  const pick = page.locator(`[data-testid="pick-customer"][data-username="${customer}"]`);
  await pick.click();
  await shoot("customers-dialog");
  await by("confirm-customers").click();
  await page.locator(`[data-testid="website-customer"][data-username="${customer}"]`).waitFor();
  const websites = (await call("GET", "/api/v1/session/customers")).text;
  check("the login now has both websites", websites.includes(id) && websites.includes(other.account_id));

  console.log("## The admin's own note of a website");
  const private1 = `Pays by bank transfer ${run}`, private2 = `Ask before an update ${run}`;
  await open("/websites", "websites-table");
  const listed = page.locator(`[data-testid="website-row"][data-domain="${domain}"]`);
  await listed.getByTestId("website-actions").click();
  await by("row-note").click();
  await by("note-field").fill(`${private1}\n<b>${private2}</b>`);
  await by("note-save").click();
  await by("note-dialog").waitFor({ state: "detached" });
  check("its row shows the note, as plain text", (await listed.getByTestId("website-note-text").innerText()) === `${private1} <b>${private2}</b>`, await listed.getByTestId("website-note-text").innerText());
  await by("websites-search").fill(private2);
  check("the search finds the website by its note", await until("the search", 30, async () => (await by("website-row").count()) === 1) && (await listed.count()) === 1);
  await shoot("website-note");
  const noted = (await siteOf(id)).note;
  check("the note says who wrote it", noted?.changed_by === "admin" && noted.revision > 0, JSON.stringify(noted));
  const late = await call("POST", `/api/v1/websites/sites/${id}/note`, { note: "late", expected_note_revision: 0 });
  check("a save from a page that had not seen it is refused", late.status === 409 && (await siteOf(id)).note.revision === noted.revision, `HTTP ${late.status}`);
  // What a customer's own browser is sent, and an admin who views as them.
  const reads = ["/api/v1/websites/sites", `/api/v1/websites/sites/${id}`];
  const sent = async (on) => {
    const answers = [];
    for (const path of reads) answers.push(await on.evaluate(async (path) => { const r = await fetch(path); return { status: r.status, text: await r.text() }; }, path));
    return { ok: answers.every((a) => a.status === 200 && a.text.includes(domain)), noted: answers.some((a) => a.text.includes(private1) || /"note/.test(a.text)), statuses: answers.map((a) => a.status).join(", ") };
  };
  const own = await sent(page);
  check("the admin's pages are sent it", own.ok && own.noted, own.statuses);
  const theirs = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const customerPage = await theirs.newPage();
  customerPage.setDefaultTimeout(180_000);
  await customerPage.goto(`${origin}/setup#${login.json.setup_link.split("#")[1]}`);
  const customerSecret = (await customerPage.getByTestId("customer-setup-secret").textContent()).replace(/\s+/g, "");
  await customerPage.getByLabel("Password", { exact: true }).fill(`qa customer ${randomBytes(12).toString("hex")}`);
  await customerPage.getByTestId("customer-setup-code").fill(totp(customerSecret, Math.floor(Date.now() / 30000)));
  await customerPage.getByTestId("customer-setup-submit").click();
  await customerPage.getByTestId("customer-setup-welcome").waitFor();
  const customers = await sent(customerPage);
  check("the customer's own browser is sent both websites and no note", customers.ok && !customers.noted, customers.statuses);
  const tried = await customerPage.evaluate(async (path) => {
    const csrf = (await (await fetch("/api/v1/session")).json()).csrf_token;
    const r = await fetch(path, { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf }, body: JSON.stringify({ note: "mine", expected_note_revision: 0 }) });
    return { status: r.status, text: await r.text() };
  }, `/api/v1/websites/sites/${id}/note`);
  check("the customer cannot write one, and is not told of it", [403, 404].includes(tried.status) && !tried.text.includes(private1), `HTTP ${tried.status}`);
  await theirs.close();
  const viewing = await call("POST", "/api/v1/session/view-as", { username: customer });
  const viewed = await sent(page);
  check("viewing as the customer, the admin is not sent it either", viewing.status === 200 && viewed.ok && !viewed.noted, `${viewing.status}; ${viewed.statuses}`);
  const back = await call("POST", "/api/v1/session/view-as/end", {});
  await open(`/websites/sites/${id}`, "overview-open-note");
  check("back as the admin, the website's panel shows it", back.status === 200 && (await by("overview-note").innerText()) === `${private1}\n<b>${private2}</b>`, `HTTP ${back.status}`);
  await shoot("overview-note");
  await by("overview-open-note").click();
  await by("note-field").fill("");
  await by("note-save").click();
  await by("note-dialog").waitFor({ state: "detached" });
  check("emptied, the note is gone", (await siteOf(id)).note === undefined);

  console.log("## Backup storage, and the copy of the server's settings");
  await page.goto(`${origin}/server/backups`);
  // The page has the attribute once the storage's state has loaded.
  await page.locator('[data-testid="backup-storage"][data-configured]').waitFor();
  const configured = (await by("backup-storage").getAttribute("data-configured")) === "true";
  await by(configured ? "change-storage" : "set-up-storage").click();
  const hostKey = guest("storage", (await by("backup-public-key").innerText()).trim());
  await page.locator("#backup-target-host").fill("127.0.0.1");
  await page.locator("#backup-target-port").fill("22");
  await page.locator("#backup-target-user").fill("sifbackup");
  await page.locator("#backup-target-path").fill(`/srv/sifruno-backup-target/screens-${run}`);
  await page.locator("#backup-target-known_hosts").fill(hostKey);
  await shoot("backup-storage-form");
  await by("save-backup-target").click();
  await by("backup-storage-notice").or(by("password-dialog")).first().waitFor({ timeout: 180_000 });
  if (await by("password-dialog").count()) {
    check("the backup password is shown to save", (await by("backup-password").inputValue()).length === 43);
    await by("password-saved").click();
    await by("close-password").click();
    await by("password-dialog").waitFor({ state: "detached" });
  }
  const copies = async () => (await call("GET", "/api/v1/websites/backup-storage")).json.server_copies;
  const earlier = (await copies()).last?.finished_at;
  await by("server-copy-now").click();
  let copy;
  const copied = await until("the copy to end", 600, async () => { copy = await copies(); return !copy.running_since && copy.last && copy.last.finished_at !== earlier; });
  check("the copy of the server's settings succeeded", copied && copy.last.status === "succeeded", JSON.stringify(copy.last));
  await page.locator('[data-testid="server-copy"][data-status="succeeded"]').waitFor();
  check("the page says so", true);

  console.log("## Back the website up, delete it, and bring it back");
  await open(`/websites/sites/${id}/backups`, "back-up-now");
  await by("back-up-now").click();
  const backups = async (which) => (await call("GET", `/api/v1/websites/sites/${which}/backups`)).json;
  await until("the backup to end", 900, async () => { const b = await backups(id); return b.last_backup && !b.running; });
  const kept = await backups(id);
  check("the backup succeeded", kept.last_backup?.status === "succeeded" && kept.snapshots.length === 1, JSON.stringify(kept.last_backup));
  // The zone and the login hold the website; take both off first.
  await call("POST", `/api/v1/session/customers/${customer}/delete`, {});
  const zone = (await call("GET", `/api/v1/websites/sites/${id}/dns`)).json;
  const off = await call("POST", `/api/v1/websites/sites/${id}/dns/disable`, { expected_revision: zone.revision, expected_serial: zone.serial });
  if (off.status >= 300) console.log(`  turning DNS hosting off answered HTTP ${off.status} ${off.text.slice(0, 300)}`);
  const gone = await call("POST", `/api/v1/websites/sites/${id}/delete`, { confirm_domain: domain, expected_revision: (await siteOf(id)).revision });
  check("the website is deleted", gone.status < 300, `HTTP ${gone.status} ${gone.text.slice(0, 300)}`);
  const again = await make(domain);
  check("made again, it does not have the page", !guest("page", `${domain}`).includes(words) && again.account_id !== id);
  await page.goto(`${origin}/server/backups`);
  await by("old-websites").locator("summary").first().click();
  await by("find-old-websites").click();
  const old = page.locator(`[data-testid="old-website"][data-account-id="${id}"]`);
  await old.waitFor({ timeout: 180_000 });
  check("the storage lists the deleted website by its address", (await old.innerText()).includes(domain));
  await shoot("old-websites");
  await old.getByTestId("restore-old-website").click();
  await by("old-restore-confirm").fill(domain);
  check("the website with the same address is chosen", (await by("old-restore-target").inputValue()) === again.account_id);
  await shoot("old-restore-dialog");
  await by("old-restore-start").click();
  await by("old-restore-started").waitFor({ timeout: 180_000 });
  await until("the restore to end", 900, async () => { const b = await backups(again.account_id); return b.last_restore && !b.running; });
  const restored = (await backups(again.account_id)).last_restore;
  check("the restore succeeded", restored?.status === "succeeded", JSON.stringify(restored));
  const file = await call("GET", `/api/v1/websites/sites/${again.account_id}/files/content?path=${encodeURIComponent("public_html/proof.html")}`);
  check("the website has its page again", file.text.includes(words), `HTTP ${file.status}`);
  await open(`/websites/sites/${again.account_id}/backups`, "last-restore");
  await by("last-restore").waitFor();
  const left = await by("last-restore-message").innerText();
  check("the Backups page says what came back", left.includes("restored from its old backup"), left);
  await shoot("restored-backups-tab");
  await page.goto(`${origin}/server/backups`);
  await by("server-copy").waitFor();
  await shoot("backup-storage");

  console.log("## Activity");
  await page.goto(`${origin}/activity`);
  await page.getByText(domain).first().waitFor();
  const trail = await page.locator("main").innerText();
  check("Activity names the admin and the website", trail.includes("admin") && trail.includes(domain));
  check("Activity names the website that was deleted", !trail.includes("a deleted website"));
  check("Activity shows no raw route or account id", !/\/api\/v1\/|\b[0-9a-f]{32}\b/.test(trail), (trail.match(/\/api\/v1\/\S+|\b[0-9a-f]{32}\b/) ?? [""])[0]);
  await shoot("activity");

  console.log("## A new, empty panel takes the records from the server copy");
  // A new server has no websites when the records come in; they are made
  // again afterwards (docs/installation.md, steps 4, 5 and 7).
  const remove = async (site) => {
    const removed = await call("POST", `/api/v1/websites/sites/${site.account_id}/delete`, { confirm_domain: site.domain, expected_revision: (await siteOf(site.account_id)).revision });
    check(`${site.domain} is deleted`, removed.status < 300, `HTTP ${removed.status} ${removed.status < 300 ? "" : removed.text.slice(0, 200)}`);
  };
  await remove(again);
  await remove(other);
  // The panel is stopped and started here: a page left open would go on
  // reading from it and log each refused connection.
  await page.goto("about:blank");
  console.log(guest("rebuild").split("\n").filter((line) => line).join("\n"));
  await context.clearCookies();
  await page.goto(`${origin}/customers`);
  await by("admin-sign-in").waitFor();
  const step = Math.floor(Date.now() / 30000);
  await until("a fresh code", 60, async () => Math.floor(Date.now() / 30000) > step);
  await page.getByLabel("Username", { exact: true }).fill("admin");
  await page.getByLabel("Password", { exact: true }).fill(adminPassword);
  await page.getByLabel("6-digit code", { exact: true }).fill(totp(secret, Math.floor(Date.now() / 30000)));
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await by("signed-in-as").waitFor({ timeout: 180_000 });
  check("the admin signs in with the old password and app", true);
  await page.locator(`[data-testid="login-row"][data-username="${customer}"]`).waitFor();
  check("the customer login of the copy is back", true);
  await shoot("rebuilt-customers");
  // The login came back with the ids of websites that are gone. The website
  // made again has another, and an admin gives it back by hand.
  const last = await make(domain);
  await page.reload();
  const row = page.locator(`[data-testid="login-row"][data-username="${customer}"]`);
  await row.getByTestId("login-actions").click();
  await page.getByRole("menuitem", { name: "Change websites" }).click();
  await page.locator(`[data-testid="pick-website"][data-domain="${domain}"]`).click();
  await shoot("rebuilt-change-websites");
  await by("confirm-websites").click();
  await by("confirm-websites").waitFor({ state: "detached" });
  const given = (await call("GET", "/api/v1/session/customers")).text;
  check("the customer has its website again, and none of the lost ids", given.includes(last.account_id) && ![id, again.account_id, other.account_id].some((lost) => given.includes(lost)));

  console.log("## Tidy up");
  await remove(last);
  check("no unexpected browser errors", errors.length === 0, errors.slice(0, 3).join(" | "));
} catch (error) {
  await page.screenshot({ path: join(outDir, "stopped-here.png"), fullPage: true, mask: [by("backup-password"), by("setup-secret")] }).catch(() => {});
  check("the browser run finished", false, error instanceof Error ? error.message.split("\n").slice(0, 3).join(" ") : String(error));
} finally {
  await browser.close();
}
const failed = checks.filter((ok) => !ok).length;
console.log(`${checks.length - failed} passed, ${failed} failed`);
process.exit(failed ? 1 : 0);
