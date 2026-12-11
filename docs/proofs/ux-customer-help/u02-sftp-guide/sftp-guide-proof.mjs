// Browser proof for unit u02-sftp-guide (batch ux-customer-help): a
// website's Files tab replaces "How SFTP works" with an SFTP guide: the
// website's own values in each app's steps with Copy buttons, apps chosen
// with tabs (FileZilla, WinSCP, Cyberduck, Terminal) by mouse and keyboard,
// what the add step says with no key and with one, the port never stated as
// certain, what to do when it does not connect, and a guide that still reads
// sensibly when the SFTP API fails. As a customer (with the host's name set)
// and as an admin, at 390 px and 1440 px.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON shaped as the real handlers answer
// (internal/api/sftp_keys.go WebsiteSFTP; host-contact; websites). No panel
// server, root broker, SSH server or dev VM is involved, so no real SFTP
// connection is made. The SSH key below is a made-up example: its key text
// is a well-formed ed25519 public key built from 32 zero bytes, not anyone's
// key. Nothing here is a secret: the CSRF token is 43 letters "c".
//
//   NODE_PATH=<global node_modules> node sftp-guide-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node sftp-guide-proof.mjs <origin> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });
const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));

// ---- Synthetic data ---------------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const gib = 1024 ** 3;
const accountId = "a".repeat(32);
const site = {
  account_id: accountId, username: "sitea", domain: "bakery.example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "https://bakery.example.com/", admin_url: "https://bakery.example.com/wp-admin/", created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false },
  aliases: [], redirect_count: 0,
};
// A made-up EXAMPLE key: "ssh-ed25519" and 32 zero bytes, in the wire format.
const exampleBlob = Buffer.concat([Buffer.from([0, 0, 0, 11]), Buffer.from("ssh-ed25519"), Buffer.from([0, 0, 0, 32]), Buffer.alloc(32)]).toString("base64");
const exampleKey = { type: "ssh-ed25519", fingerprint: "SHA256:EXAMPLEEXAMPLEEXAMPLEEXAMPLEEXAMPLEEXAMPLEE", comment: "example-laptop", line: `ssh-ed25519 ${exampleBlob} example-laptop` };
// GET .../sftp-keys as websiteSFTP builds it: the panel's host name (or the
// domain without one), port 22, the user, public_html.
const sftpFor = (change = {}) => ({ host: "bakery.example.com", port: 22, username: "sitea", folder: "public_html", keys: [], max_keys: 10, revision: 3, state: "active", ...change });

const session = (change = {}) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const problem = (status, title, detail) => ({ type: "about:blank", title, status, detail });
const missing = "This server's account service does not offer SFTP keys. Update and restart the account service, then try again.";

function makeServer(who, sftp, contactName = "") {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const json = (status, body) => route.fulfill({ status, contentType: status >= 400 ? "application/problem+json" : "application/json", headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, who);
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/host-contact") return json(200, { name: contactName, email: "", phone: "", url: "", revision: 1 });
    if (url.pathname === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: [site] });
    if (url.pathname === `/api/v1/websites/sites/${accountId}` && method === "GET") return json(200, { ...site, php_versions: ["8.2", "8.3"], php_installable: [] });
    if (url.pathname === `/api/v1/websites/sites/${accountId}/sftp-keys`) return sftp === "fail" ? json(503, problem(503, "Service Unavailable", missing)) : json(200, sftp);
    if (url.pathname === `/api/v1/websites/sites/${accountId}/files` && method === "GET") return json(200, { path: url.searchParams.get("path") ?? "", entries: [{ name: "index.php", type: "file", size: 120, mode: "0644", modified: "2026-12-01T09:00:00Z", version: "0000000000000001" }], skipped: 0, truncated: false });
    if (url.pathname === "/api/v1/platform") return json(200, { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] });
    if (url.pathname === "/api/v1/websites/jobs") return json(200, { jobs: [] });
    return json(404, problem(404, "Not Found", ""));
  };
}

// ---- Checks -----------------------------------------------------------------------

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();

async function open(handler, width) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone });
  await context.grantPermissions(["clipboard-read", "clipboard-write"], { origin });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|503)\b/.test(m.text())) errors.push(`${width}: console: ${m.text()}`); });
  await context.route(`${origin}/api/**`, (route) => handler(route).catch((e) => { if (!/closed|disposed/.test(e.message)) errors.push(`stand-in: ${e.message}`); }));
  await page.goto(`${origin}/websites/sites/${accountId}/files?path=public_html`);
  await page.getByTestId("sftp-guide").waitFor({ timeout: 15000 });
  await page.locator('[data-testid="sftp-host"], [data-testid="sftp-problem"]').first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const guide = (page) => page.getByTestId("sftp-guide");
const panelText = (page, id) => page.getByTestId(`sftp-guide-panel-${id}`).innerText();
// The whole page, from the top, so the sticky top bar sits where it belongs;
// a small part (the tab list) on its own, with focus kept for that one.
const shot = async (page, name, locator) => {
  if (locator) { await locator.screenshot({ path: join(outDir, `${name}.png`) }); return; }
  await page.evaluate(() => { if (!document.activeElement?.matches('[role="tab"]')) document.activeElement?.blur(); window.scrollTo(0, 0); });
  await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true });
};
// A value's own status line says "<Label> copied" after a copy.
const copied = (page, testId, words) => page.getByTestId("sftp-guide-connect").getByTestId(`${testId}-status`).filter({ hasText: words }).waitFor({ state: "attached", timeout: 5000 });
const apps = [["filezilla", "FileZilla"], ["winscp", "WinSCP"], ["cyberduck", "Cyberduck"], ["terminal", "Terminal"]];

async function eachApp(page, tag, host, user, who) {
  for (const [id, name] of apps) {
    await page.getByRole("tab", { name }).click();
    await page.getByTestId(`sftp-guide-panel-${id}`).waitFor();
    const text = await panelText(page, id);
    if (id === "terminal") {
      check(`${tag}: Terminal shows the website's own sftp command`, text.includes(`sftp ${user}@${host}`), text.match(/Run .*/)?.[0]);
    } else {
      check(`${tag}: ${name} shows the server ${host} and the username ${user}`, text.includes(host) && text.includes(user));
    }
    check(`${tag}: ${name} says which file is the public half`, id === "winscp" ? text.includes("Public key for pasting into OpenSSH authorized_keys file") : text.includes("id_ed25519.pub"));
    check(`${tag}: ${name} never asks for a server password`, !/enter (your|the) password/i.test(text));
    const key = await page.getByTestId(`sftp-guide-panel-${id}`).getByTestId("sftp-guide-key").innerText();
    check(`${tag}: ${name} says to use the key you have and make no new one`, /make no new one/.test(key));
    if (id !== "winscp") check(`${tag}: ${name} looks for a key before ssh-keygen and says to answer n to an overwrite`, key.indexOf("First see whether you already have a key") < key.indexOf("ssh-keygen -t ed25519") && /overwrite a file, answer\s*n\b/.test(key));
    if (id !== "winscp") check(`${tag}: ${name} sends a reader with a key on to the add section by its name`, key.includes("go on to “Add its public half to this website” below"));
    check(`${tag}: ${name} never advises an empty passphrase`, /passphrase/.test(key) && !/leave (it|the passphrase) (empty|blank)/i.test(key));
    check(`${tag}: ${name}'s connect step explains the host key question`, /first time you connect, the app shows the server's host key/.test(await page.getByTestId(`sftp-guide-panel-${id}`).getByTestId("sftp-guide-hostkey").innerText()));
    if (who === "customer") check(`${tag}: ${name}'s steps name no server internals`, !/\/etc\/ssh|sshd|firewall/i.test(text));
  }
}

// ---- 1. A customer, the host's name set, no key yet --------------------------------

for (const width of [390, 1440]) {
  const tag = `customer ${width}`;
  const { context, page } = await open(makeServer(customerSession, sftpFor(), "Example Hosting"), width);
  check(`${tag}: the old "How SFTP works" block is gone`, await page.getByText("How SFTP works").count() === 0);
  check(`${tag}: the guide has its heading`, await guide(page).getByRole("heading", { name: "Connect with an SFTP app" }).count() === 1);
  check(`${tag}: it says sign-in is by key, never a password`, /SFTP signs in with an SSH key, never with a password/.test(await guide(page).innerText()));
  const tabs = page.getByRole("tablist", { name: "Your SFTP app" }).getByRole("tab");
  check(`${tag}: four app tabs in a tablist`, await tabs.count() === 4, (await tabs.allInnerTexts()).join(", "));
  check(`${tag}: FileZilla is chosen first`, await page.getByRole("tab", { name: "FileZilla" }).getAttribute("aria-selected") === "true");
  const port = await page.getByTestId("sftp-port").innerText();
  check(`${tag}: the port is "usually 22", never certain`, /usually 22/.test(port) && /cannot see whether this server moved it/.test(port), port);
  check(`${tag}: a refused connection points to the host by name`, /ask Example Hosting \(your host\) which port to use/.test(port));
  check(`${tag}: with no key, the add step says to press Add SSH key`, /^Press Add SSH key above/.test(await page.getByTestId("sftp-guide-add-step").innerText()));
  // Measured before the first full-page screenshot: in this Playwright, a
  // full-page shot of a phone context drops its coarse-pointer emulation.
  const box = await page.getByTestId("sftp-guide-connect").getByTestId("sftp-guide-value-host-copy").evaluate((el) => { const r = el.getBoundingClientRect(); return [r.width, r.height]; });
  check(`${tag}: a Copy button is a 24 px target on a mouse, 44 px on touch`, width < 768 ? box[0] >= 44 && box[1] >= 44 : box[0] >= 24 && box[1] >= 24, `${box[0]} x ${box[1]}`);
  check(`${tag}: no horizontal scroll`, await noOverflow(page));
  await shot(page, `guide-filezilla-customer-${width}`);

  // Copy from a step.
  await page.getByTestId("sftp-guide-connect").getByTestId("sftp-guide-value-username-copy").click();
  await copied(page, "sftp-guide-value-username", "Username copied");
  check(`${tag}: Copy in a step puts the username on the clipboard`, await page.evaluate(() => navigator.clipboard.readText()) === "sitea");
  await page.getByTestId("sftp-guide-connect").getByTestId("sftp-guide-value-host-copy").click();
  await copied(page, "sftp-guide-value-host", "Server copied");
  check(`${tag}: Copy in a step puts the server on the clipboard`, await page.evaluate(() => navigator.clipboard.readText()) === "bakery.example.com");
  // A second copy of the same value is read out again: its status empties first.
  await page.evaluate(() => navigator.clipboard.writeText(""));
  await page.getByTestId("sftp-guide-connect").getByTestId("sftp-guide-value-host-copy").click();
  await copied(page, "sftp-guide-value-host", "Server copied");
  check(`${tag}: a second Copy of the same value copies and says so again`, await page.evaluate(() => navigator.clipboard.readText()) === "bakery.example.com");
  check(`${tag}: each Copy button has a name`, (await guide(page).getByRole("button", { name: /^Copy / }).count()) >= 2);

  await eachApp(page, tag, "bakery.example.com", "sitea", "customer");
  await page.getByTestId("sftp-guide-command-copy").click();
  await copied(page, "sftp-guide-command", "Command copied");
  check(`${tag}: Copy puts the sftp command on the clipboard`, await page.evaluate(() => navigator.clipboard.readText()) === "sftp sitea@bakery.example.com");
  check(`${tag}: no horizontal scroll on the Terminal tab`, await noOverflow(page));
  if (width === 390) await shot(page, `guide-terminal-customer-${width}`);

  await page.getByRole("tab", { name: "WinSCP" }).click();
  check(`${tag}: no horizontal scroll on the WinSCP tab`, await noOverflow(page));
  await shot(page, `guide-winscp-customer-${width}`);

  // What goes wrong.
  await page.getByTestId("sftp-guide-troubles").locator("summary").click();
  // The visible words: each value's Copy button's hidden name left out, and
  // the line breaks around an inline value joined.
  const troubles = (await page.getByTestId("sftp-guide-troubles").innerText()).replace(/\s*\nCopy (username|server|website folder|port|command)\n/g, " ").replace(/\s+/g, " ").replace(/ ,/g, ",");
  check(`${tag}: troubles name "Permission denied (publickey)"`, troubles.includes("Permission denied (publickey)"));
  check(`${tag}: troubles check the exact username`, troubles.includes("the username is exactly sitea"));
  check(`${tag}: the host key step asks the host by name, mid-sentence`, troubles.includes("so ask Example Hosting (your host) for the server's SSH host key fingerprint"));
  check(`${tag}: a refused connection: ask the host which port`, troubles.includes("Ask Example Hosting (your host) which port to use for SFTP on this server"));
  check(`${tag}: the address is the domain, so DNS is named`, troubles.includes("reaches this server only once the domain's DNS points here"));
  check(`${tag}: the host key question is explained without a made-up fingerprint`, troubles.includes("The panel cannot show its fingerprint") && !/SHA256:[A-Za-z0-9+/]{20,}/.test(troubles));
  check(`${tag}: where files go names public_html`, troubles.includes("The website's files are in public_html"));
  check(`${tag}: the customer's troubles name no server internals`, !/\/etc\/ssh|sshd|firewall|ssh_host_/i.test(troubles));
  check(`${tag}: no horizontal scroll with troubles open`, await noOverflow(page));
  await shot(page, `guide-troubles-customer-${width}`);

  // Keyboard: Tab reaches the chosen tab, arrows move, Enter picks.
  if (width === 1440) {
    await page.getByRole("tab", { name: "WinSCP" }).focus();
    await page.keyboard.press("Shift+Tab");
    await page.keyboard.press("Tab");
    check(`${tag}: Tab lands on the chosen tab`, await page.evaluate(() => document.activeElement?.textContent) === "WinSCP");
    await page.keyboard.press("ArrowRight");
    check(`${tag}: ArrowRight moves focus to Cyberduck`, await page.evaluate(() => document.activeElement?.textContent) === "Cyberduck");
    const ring = await page.evaluate(() => { const s = getComputedStyle(document.activeElement); return `${s.outlineStyle} ${s.outlineWidth}`; });
    check(`${tag}: the focused tab shows the focus outline`, ring === "solid 2px", ring);
    await page.keyboard.press("Enter");
    await page.getByTestId("sftp-guide-panel-cyberduck").waitFor();
    check(`${tag}: Enter shows Cyberduck's steps`, await page.getByRole("tab", { name: "Cyberduck" }).getAttribute("aria-selected") === "true");
    await page.keyboard.press("ArrowRight");
    await page.keyboard.press("ArrowRight");
    check(`${tag}: arrows wrap round to FileZilla`, await page.evaluate(() => document.activeElement?.textContent) === "FileZilla");
    await page.keyboard.press("Space");
    check(`${tag}: Space picks FileZilla`, await page.getByRole("tab", { name: "FileZilla" }).getAttribute("aria-selected") === "true");
    await page.getByRole("tab", { name: "Cyberduck" }).focus();
    await page.keyboard.press("Enter");
    await shot(page, `guide-keyboard-focus-customer-${width}`, page.getByTestId("sftp-guide-apps"));
  }
  await context.close();
}

// ---- 2. An admin, a panel host name, one key ----------------------------------------

for (const width of [1440, 390]) {
  const tag = `admin ${width}`;
  const { context, page } = await open(makeServer(adminSession, sftpFor({ host: "panel.example.com", keys: [exampleKey] })), width);
  check(`${tag}: the key list shows the example key`, await page.getByTestId("sftp-key").count() === 1);
  const add = await page.getByTestId("sftp-guide-add-step").innerText();
  check(`${tag}: with one key, the add step says it may be skipped`, add.includes("already has 1 SSH key; if it is the key on your computer, skip this step"), add);
  const port = await page.getByTestId("sftp-port").innerText();
  check(`${tag}: the admin's port line names its own step`, port.includes("If SSH was moved to another port on this server, give that one instead.") && !/ask/i.test(port));
  await eachApp(page, tag, "panel.example.com", "sitea", "admin");
  await page.getByTestId("sftp-guide-troubles").locator("summary").click();
  const troubles = await page.getByTestId("sftp-guide-troubles").innerText();
  check(`${tag}: the admin is told to check sshd's port and the firewall`, troubles.includes("Check which port sshd listens on"));
  check(`${tag}: the admin reads the host key on the server`, troubles.includes("ssh-keygen -l -f /etc/ssh/ssh_host_ed25519_key.pub"));
  check(`${tag}: no DNS note when the address is the panel's own name`, !troubles.includes("DNS"));
  check(`${tag}: the admin is never told to ask the host`, !/Ask your host|Still stuck/.test(troubles));
  check(`${tag}: no horizontal scroll`, await noOverflow(page));
  await page.getByRole("tab", { name: "FileZilla" }).click();
  await shot(page, `guide-one-key-admin-${width}`);
  await context.close();
}

// ---- 3. The SFTP API fails ----------------------------------------------------------

for (const width of [390, 1440]) {
  const tag = `api failing ${width}`;
  const { context, page } = await open(makeServer(customerSession, "fail"), width);
  await page.getByTestId("sftp-problem").waitFor();
  check(`${tag}: the section's alert says what happened`, (await page.getByTestId("sftp-problem").innerText()).length > 20);
  const unread = await page.getByTestId("sftp-guide-unread").innerText();
  check(`${tag}: the guide says why its values are missing and what to do`, unread.includes("could not read this website's SFTP details") && unread.includes("The alert above says why and what to do") && !/Try again/.test(unread), unread);
  check(`${tag}: steps name the values instead of showing them`, await page.getByTestId("sftp-guide-missing-host").first().innerText() === "the server address");
  check(`${tag}: no Copy for a value the panel does not have`, await guide(page).getByRole("button", { name: /^Copy / }).count() === 0);
  check(`${tag}: the add step waits for the section`, /once that section shows this website's keys/.test(await page.getByTestId("sftp-guide-add-step").innerText()));
  check(`${tag}: the port is still "usually 22"`, /usually 22/.test(await page.getByTestId("sftp-port").innerText()));
  await page.getByRole("tab", { name: "Terminal" }).click();
  check(`${tag}: the command uses placeholders`, (await panelText(page, "terminal")).includes("sftp USERNAME@SERVER"));
  check(`${tag}: no horizontal scroll`, await noOverflow(page));
  await page.getByRole("tab", { name: "FileZilla" }).click();
  await shot(page, `guide-api-failed-customer-${width}`);
  await context.close();
}

// ---- 4. A suspended website ---------------------------------------------------------

for (const [who, sess] of [["admin", adminSession], ["customer", customerSession]]) {
  const tag = `suspended ${who} ${who === "admin" ? 1440 : 390}`;
  const { context, page } = await open(makeServer(sess, sftpFor({ state: "suspended", keys: [exampleKey] }), "Example Hosting"), who === "admin" ? 1440 : 390);
  check(`${tag}: the guide says SFTP cannot sign in while suspended`, /cannot sign in while the website is suspended/.test(await page.getByTestId("sftp-guide-signin").innerText()));
  check(`${tag}: Add SSH key is still offered`, await page.getByTestId("sftp-open-add").count() === 1);
  const add = await page.getByTestId("sftp-guide-add-step").innerText();
  check(`${tag}: the add step says the key signs in once the website is resumed`, /^Press Add SSH key above/.test(add) && add.includes("It can sign in once the website is resumed.") && !add.includes("as soon as it is added"), add);
  check(`${tag}: no horizontal scroll`, await noOverflow(page));
  await shot(page, `guide-suspended-${who}-${who === "admin" ? 1440 : 390}`);
  await context.close();
}

// ---- 5. A full key list ---------------------------------------------------------------

{
  const tag = "ten keys customer 1440";
  // Ten made-up EXAMPLE keys: the same zero key text with its own comment and a made-up fingerprint each.
  const keys = Array.from({ length: 10 }, (_, i) => ({ ...exampleKey, comment: `example-${i + 1}`, fingerprint: `SHA256:EXAMPLE${String(i).padStart(2, "0")}${"E".repeat(34)}`, line: `ssh-ed25519 ${exampleBlob} example-${i + 1}` }));
  const { context, page } = await open(makeServer(customerSession, sftpFor({ keys }), "Example Hosting"), 1440);
  check(`${tag}: the list shows ten keys`, await page.getByTestId("sftp-key").count() === 10);
  check(`${tag}: Add SSH key is not offered`, await page.getByTestId("sftp-open-add").count() === 0);
  const add = await page.getByTestId("sftp-guide-add-step").innerText();
  check(`${tag}: the add step says to remove a key first, never just "press Add"`, add.includes("has 10 SSH keys, the most it can have, so Add SSH key is not offered") && add.includes("remove a key you no longer use above") && !/^Press Add SSH key above/.test(add), add);
  await page.getByTestId("sftp-guide-add").scrollIntoViewIfNeeded();
  await shot(page, "guide-ten-keys-customer-1440");
  await context.close();
}

// ---- 6. The clipboard refuses ---------------------------------------------------------

for (const width of [390, 1440]) {
  const tag = `clipboard refused ${width}`;
  const handler = makeServer(customerSession, sftpFor(), "Example Hosting");
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone });
  // The browser refuses every write, as one without clipboard permission does.
  await context.addInitScript(() => { Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: () => Promise.reject(new DOMException("Write permission denied.", "NotAllowedError")), readText: () => Promise.resolve("") } }); });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(`${tag}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|503)\b/.test(m.text())) errors.push(`${tag}: console: ${m.text()}`); });
  await context.route(`${origin}/api/**`, (route) => handler(route).catch(() => {}));
  await page.goto(`${origin}/websites/sites/${accountId}/files?path=public_html`);
  await page.getByTestId("sftp-host").waitFor({ timeout: 15000 });
  const button = page.getByTestId("sftp-guide-connect").getByTestId("sftp-guide-value-username-copy");
  const status = page.getByTestId("sftp-guide-connect").getByTestId("sftp-guide-value-username-status");
  await button.click();
  await status.filter({ hasText: "Copy failed" }).waitFor({ timeout: 5000 });
  check(`${tag}: a refused copy says so in visible text`, await status.isVisible() && (await status.innerText()) === "Copy failed. Select the text and copy it with the keyboard.");
  check(`${tag}: the failure sits in a status role`, await status.getAttribute("role") === "status");
  check(`${tag}: no horizontal scroll with the failure shown`, await noOverflow(page));
  await page.getByTestId("sftp-guide-connect").scrollIntoViewIfNeeded();
  await shot(page, `guide-copy-refused-customer-${width}`);
  await context.close();
}

// ---- 7. A server address or username that is not a plain name -----------------------

{
  const tag = "ipv6 host admin 1440";
  const { context, page } = await open(makeServer(adminSession, sftpFor({ host: "2001:db8::1" })), 1440);
  await page.getByRole("tab", { name: "Terminal" }).click();
  check(`${tag}: the command puts an IPv6 address in brackets`, await page.getByTestId("sftp-guide-command").innerText() === "sftp sitea@[2001:db8::1]");
  await page.getByTestId("sftp-guide-command-copy").click();
  await copied(page, "sftp-guide-command", "Command copied");
  check(`${tag}: Copy puts the bracketed command on the clipboard`, await page.evaluate(() => navigator.clipboard.readText()) === "sftp sitea@[2001:db8::1]");
  await page.getByRole("tab", { name: "FileZilla" }).click();
  check(`${tag}: FileZilla's Host field gets the address as it is`, (await page.getByTestId("sftp-guide-connect").getByTestId("sftp-guide-value-host").innerText()) === "2001:db8::1");
  await page.getByRole("tab", { name: "Terminal" }).click();
  await shot(page, "guide-ipv6-terminal-admin-1440");
  await context.close();
}
{
  // The panel's parser takes only a Linux user name (lib/ssh-keys.ts), so a
  // username that is not plain never reaches the page; a host it takes can
  // still hold a shell character.
  const tag = "odd host admin 390";
  const { context, page } = await open(makeServer(adminSession, sftpFor({ host: "srv$1.example.com" })), 390);
  await page.getByRole("tab", { name: "Terminal" }).click();
  const command = await page.getByTestId("sftp-guide-command").innerText();
  check(`${tag}: a host that cannot go in a command line becomes SERVER`, command === "sftp sitea@SERVER", JSON.stringify(command));
  check(`${tag}: a command with a placeholder has no Copy button`, await page.getByTestId("sftp-guide-command-copy").count() === 0);
  check(`${tag}: no horizontal scroll`, await noOverflow(page));
  await shot(page, "guide-odd-host-terminal-admin-390");
  await context.close();
}

await browser.close();
check("zero page errors and no unexpected console errors", errors.length === 0, errors.slice(0, 5).join(" | "));
console.log(`## ${pass} passed, ${fail} failed`);
process.exit(fail ? 1 : 0);
