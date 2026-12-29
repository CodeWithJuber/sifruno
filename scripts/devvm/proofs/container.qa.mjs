// An app in a container, run by `proof.sh container` against a panel in the
// dev VM that runs as sifpanel with the real broker: an admin puts a Node app
// from Docker Hub on a PHP website, a visitor reaches it over the website's own
// certificate, and another website of the server tries to reach it.
// It prints no key, link, password, code, token or variable's value.
//   node container.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
import { execFileSync } from "node:child_process";
import { createHash, createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { isIP } from "node:net";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin, guest] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const base = httpsOrigin || origin;
const customer = `bakery${Date.now().toString(36).slice(-4)}`;
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const errors = [];
const secretWords = [];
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
// A code works once; the panel takes the next 30 seconds' code too.
const lastStep = new Map();
async function code(secret) {
  // Two seconds late: the VM's clock can be a little behind this one, and the
  // panel refuses a code that is further ahead of its own clock.
  const now = () => Math.floor((Date.now() - 2000) / 30000);
  const next = Math.max(now(), (lastStep.get(secret) ?? 0) + 1);
  while (next > now() + 1) await sleep(500);
  lastStep.set(secret, next);
  return hotp(secret, next);
}
// Sign-ins and confirmations share one limit per login: five tries, then one
// a minute. A person is slower than this script.
const tries = new Map();
async function turn(name) {
  const now = Date.now();
  const last = tries.get(name) ?? { left: 5, at: now };
  let left = Math.min(5, last.left + (now - last.at) / 60000);
  if (left < 1) { await sleep((1 - left) * 60000 + 1000); left = 1; }
  tries.set(name, { left: left - 1, at: Date.now() });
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

// ---- Browsers -------------------------------------------------------------------

const host = httpsOrigin ? new URL(httpsOrigin).hostname : "";
const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", ...(host ? [`--host-resolver-rules=MAP ${host} 127.0.0.1`] : [])] });
async function open(name, viewport = { width: 1440, height: 900 }) {
  const context = await browser.newContext({ viewport, ignoreHTTPSErrors: Boolean(httpsOrigin) });
  const page = await context.newPage();
  page.setDefaultTimeout(180_000);
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503)\b/.test(m.text())) errors.push(`${name}: ${m.text()}`); });
  return { name, context, page };
}
async function signIn({ page }, login, path = "/account") {
  await page.goto(base + path);
  await page.getByLabel("Username", { exact: true }).fill(login.name);
  await page.getByLabel("Password", { exact: true }).fill(login.password);
  await turn(login.name);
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
// Waits for a part of a page. The emulated VM can take longer than a page waits
// for a busy server; the page then says so and offers "Try again", which this
// presses as a person would.
async function shows(page, ready) {
  const part = page.getByTestId(ready).first();
  const again = page.getByRole("button", { name: "Try again", exact: true }).first();
  for (let tries = 0; tries < 5; tries++) {
    await part.or(again).first().waitFor();
    if (await part.isVisible()) return;
    console.log(`  ${(await page.getByRole("alert").first().innerText()).split("\n")[0]} Pressing Try again.`);
    await again.click();
    // The page gives the server 10 seconds again. A second press before that
    // would drop the request and begin anew.
    await part.waitFor({ timeout: 12_000 }).catch(() => {});
  }
  await part.waitFor();
}
// Light and dark, left to right and right to left, at a desktop's and a
// phone's width: nothing runs out at the side.
async function shoot(page, name, { masks = [], part } = {}) {
  const wide = [];
  for (const [width, height] of [[1440, 900], [390, 844]]) for (const theme of ["light", "dark"]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(([dark, dir]) => { document.documentElement.classList.toggle("dark", dark); document.documentElement.dir = dir; }, [theme === "dark", dir]);
    if (part) await part.scrollIntoViewIfNeeded();
    await page.waitForTimeout(250);
    const label = `${width}-${theme}-${dir}-${name}`;
    if (await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('[role="dialog"]')].some((e) => e.scrollWidth > e.clientWidth + 1))) wide.push(label);
    if ((theme === "light") === (dir === "ltr")) await page.screenshot({ path: join(outDir, `${label}.png`), mask: masks });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  check(`${name}: nothing runs out at the side at 1440 and 390 px, light and dark, both directions`, wide.length === 0, wide.join(", "));
}

const get = (page, path) => page.evaluate(async (path) => { const r = await fetch(path); return { status: r.status, value: await r.json().catch(() => ({})) }; }, path);
const image = "docker.io/library/node:24-alpine";
const appSource = readFileSync(new URL("container.app.mjs", import.meta.url), "utf8");
const secret = `proof-${randomBytes(18).toString("hex")}`;
secretWords.push(secret);
const secretHash = createHash("sha256").update(secret).digest("hex");
// A change downloads an image and starts it; the emulated VM is slow at both.
const long = { timeout: 20 * 60_000 };

try {
  step("1. Two websites, one with a customer");
  console.log(inGuest("start").trimEnd());
  const admin = new Client();
  check("the access key signs in on the server", (await admin.call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const root = { name: "admin", password: newPassword(), secret: (await admin.call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret };
  check("the admin is set up", (await admin.call("POST", "/api/v1/session/setup/admin", { username: "admin", password: root.password, totp_code: await code(root.secret) })).status < 300);
  const makeWebsite = async (domain) => {
    const started = await admin.call("POST", "/api/v1/websites/php", { domain, php_version: "8.3", database: "none" });
    let job = started.value.job;
    for (const since = Date.now(); job && !["succeeded", "failed"].includes(job.state) && Date.now() - since < 15 * 60_000;) { await sleep(3000); job = (await admin.call("GET", `/api/v1/websites/jobs/${job.id}`)).value.job; }
    check(`the website ${domain} is made`, job?.state === "succeeded", JSON.stringify(started.value).slice(0, 200));
    return (await admin.call("GET", "/api/v1/websites/sites")).value.sites.find((s) => s.domain === domain);
  };
  const domain = makeSite.replace(/^make:/, "");
  const site = await makeWebsite(domain);
  const other = await makeWebsite(`other-${domain}`);
  const accounts = (await admin.call("GET", "/api/v1/accounts")).value.items;
  const uid = String(accounts.find((a) => a.id === site.account_id).uid);
  const otherUid = String(accounts.find((a) => a.id === other.account_id).uid);
  const made = await admin.call("POST", "/api/v1/session/customers", { username: customer, websites: [site.account_id] });
  check("the admin makes a login for the customer", made.status === 200 && /\/setup#/.test(made.value.setup_link), `${made.status} ${made.value.error ?? ""}`);
  const container = `/api/v1/websites/sites/${site.account_id}/container`;
  const save = async (id, path, content) => {
    const files = `/api/v1/websites/sites/${id}/files`;
    const now = await admin.call("GET", `${files}/content?path=${encodeURIComponent(path)}`);
    return (await admin.call("POST", `${files}/save`, { path, content, expected_version: now.status === 200 ? now.value.file.version : "" })).status;
  };
  // What a visitor gets, once it is what is expected: lsphp starts cold.
  const ask = (url, ...options) => inGuest("ask", url, ...options);
  const serves = async (url, wanted, limit = 240_000) => {
    let out = "";
    for (const since = Date.now(); Date.now() - since < limit; await sleep(2000)) { out = ask(url); if (wanted.test(out)) return { ok: true, out }; }
    return { ok: false, out };
  };
  const json = (out) => { try { return JSON.parse(out.split("\n")[0]); } catch { return {}; } };
  check("the website has a page of its own", await save(site.account_id, "public_html/index.php", '<?php echo "the website\'s own page";') === 200 && (await serves(`http://${domain}/`, /the website's own page/)).ok);
  check("the app's program is put into app-data in the file manager", (await admin.call("POST", `/api/v1/websites/sites/${site.account_id}/files/folder`, { path: "app-data" })).status < 300 && await save(site.account_id, "app-data/server.mjs", appSource) === 200);

  step("2. The form, and an image that does not exist");
  const a = await open("the admin's browser");
  check("the admin signs in", await signIn(a, root) === 200);
  const page = a.page, by = (id) => page.getByTestId(id);
  const settings = `${base}/websites/sites/${site.account_id}/settings#container`;
  await page.goto(settings);
  await shows(page, "container-empty");
  const section = by("site-container");
  await shoot(page, "not-set-up", { part: section });
  await by("container-open").click();
  await by("container-submit").click();
  check("an empty form says what is missing", /Enter the image/.test(await by("container-error-image").innerText()) && /Enter the port/.test(await by("container-error-port").innerText()));
  const fill = async (values) => { for (const [name, value] of Object.entries(values)) await by(`container-input-${name}`).fill(value); };
  await fill({ image: "registry.example.com/app:1", port: "3000", command: "node /data/server.mjs" });
  for (const [name, value] of [["API_KEY", secret], ["APP_VERSION", "one"]]) {
    await by("container-variable-add").click();
    await by("container-variable-name").last().fill(name);
    await by("container-variable-value").last().fill(value);
  }
  await by("container-submit").click();
  await by("container-error-image").waitFor(long);
  check("an image from another place is not taken, and the form says from where", /docker\.io, ghcr\.io or quay\.io/.test(await by("container-error-image").innerText()));
  await fill({ image: "node:this-tag-does-not-exist" });
  await by("container-submit").click();
  await by("container-form-problem").waitFor(long);
  const missing = await by("container-form-problem").innerText();
  console.log(`  ${missing.split("\n").slice(0, 2).join(" ")}`);
  check("an image that does not exist: the page says so, and the website stays as it is", /has no image docker\.io\/library\/node:this-tag-does-not-exist/.test(missing) && /still shows its own files/.test(missing) && /the website's own page/.test(ask(`http://${domain}/`)), missing.slice(0, 400));
  // The value typed in the form is on the page: the pictures cover it.
  const typed = page.getByTestId("container-variable-value");
  await shoot(page, "no-such-image", { part: by("container-form-problem"), masks: [typed] });
  check("and nothing of it is left on the server", /, the app's 0, units 0, unit files 0, .* in \/run 0, records 0,/.test(inGuest("left", uid)), inGuest("left", uid));

  step("3. A Node app from Docker Hub");
  await fill({ image: "node:24-alpine" });
  const began = Date.now();
  await by("container-submit").click();
  await page.waitForTimeout(3000);
  check("the page says what the server is at", /Downloading/.test(await by("container-working").innerText()), await by("container-working").innerText());
  await shoot(page, "starting", { part: by("container-working"), masks: [typed] });
  await by("container-outcome").or(by("container-form-problem")).waitFor(long);
  check("the app runs", await by("container-outcome").count() === 1 && /Running/.test(await by("container-status").innerText()), (await section.innerText()).slice(0, 500));
  console.log(`  it took ${Math.round((Date.now() - began) / 1000)} seconds`);
  const first = json(ask(`http://${domain}/`));
  check("the website's domain shows it instead of public_html", first.app?.startsWith("node v24.") && first.version === "one", JSON.stringify(first).slice(0, 200));
  await by("container-log").filter({ hasText: "listening on 3000" }).waitFor();
  check("the page shows its last lines", true);
  await shoot(page, "running", { part: section });
  await page.setViewportSize({ width: 1440, height: 900 });
  const answer = JSON.stringify((await admin.call("GET", container)).value);
  check("the server's answer has the variables' names and no value", answer.includes("API_KEY") && !answer.includes(secret));

  step("4. What it runs as, and what it reaches");
  const server = inGuest("look", uid);
  console.log(server.trimEnd().replace(/^/gm, "  "));
  check("it runs as the website's user, in its slice, without a user session", new RegExp(`^app: uid ${uid} cgroup /user\\.slice/user-${uid}\\.slice/sifruno-app-${uid}\\.service`, "m").test(server) && /^lingering: 0, user managers: 0$/m.test(server));
  check("with no capability, no new privileges, a system call filter and SELinux on", /CapEff: 0000000000000000/.test(server) && /CapBnd: 0000000000000000/.test(server) && /NoNewPrivs: 1/.test(server) && /Seccomp: 2/.test(server) && /^selinux: system_u:system_r:container_t:s0:c\d+,c\d+ Enforcing$/m.test(server));
  const limits = /^limits: (\d+) of (\d+) bytes$/m.exec(server);
  check("under the website's own memory limit", Boolean(limits) && limits[1] === limits[2], limits?.[0]);
  check("no port of the server is opened, and only the web server's user may open its socket", /^opened: 0 ports/m.test(server) && (([, owner, mode, web] = []) => owner === web && mode === "600")(/^socket: (\S+) (\d+), web server runs as (\S+)$/m.exec(server) ?? []));
  check("its image is in the website's home, and every file there is the website's", /^image: [1-9]\d* MB in the home, owned by others: 0$/m.test(server));
  const look = json(ask(`http://${domain}/look`));
  console.log(`  ${JSON.stringify({ ...look, key: "(compared)" })}`);
  check("it gets the variable's value", look.key === secretHash);
  check("it has one user, and writes to /data and /tmp alone", look.uids === "1 1" && look.writes?.["/data/x"] === "yes" && look.writes?.["/tmp/x"] === "yes" && look.writes?.["/x"] === "EROFS" && look.writes?.["/usr/x"] === "EROFS", JSON.stringify(look.writes));
  check("it reaches itself on 127.0.0.1, and not the server's MariaDB or phpMyAdmin there, which do listen", look.reaches?.own === "HTTP 200" && look.reaches?.["3306"] === "ECONNREFUSED" && look.reaches?.["8090"] === "ECONNREFUSED" && /^server's own: 2 of 2/m.test(server), JSON.stringify(look.reaches));
  const places = withInput(secret, "secret", uid, "PANEL-DIR");
  console.log(places.trimEnd().replace(/^/gm, "  "));
  check("the variable's value is in the broker's root-only file, and found nowhere else on the server", /^the root-only file: yes, root 600, folder root 700$/m.test(places) && (places.match(/: no( in [1-9]\d*)?$/gm) ?? []).length === 8 && (places.match(/: yes/g) ?? []).length === 1);

  step("5. Another website of the server tries to reach it");
  check("it gets a page that tries", await save(other.account_id, "public_html/try.php", inGuest("try-page", site.account_id, uid)) === 200);
  const tries = json((await serves(`http://other-${domain}/try.php`, /its own file/)).out);
  console.log(`  ${JSON.stringify(tries)}`);
  const { "its own file": ownFile, "the server's web port": webPort, ...rest } = tries;
  check("its PHP reads its own file and reaches the web port, so it can try", ownFile === "YES" && webPort === "YES");
  check("and gets nothing of the app: not its socket, port, files, variables, process, record or log", Object.keys(rest).length === 11 && Object.values(rest).every((v) => v === "no"), JSON.stringify(rest));
  const targets = inGuest("targets", site.account_id, uid, site.username, "3000", otherUid, `other-${domain}`);
  console.log(targets.trimEnd().replace(/^/gm, "  "));
  check("its .htaccess reaches the app by none of the names it could guess, and would by the true one", /^with the app's true name, before: reached yes$/m.test(targets) && /^with the app's true name, after: reached yes$/m.test(targets) && /^guesses: 21, tried: 21, reached: 0$/m.test(targets));
  check("the true name is in no unit file, no line of the journal, and no file a website can read", /^the true name: in 0 unit files, 0 journal lines, 0 of the [1-9]\d{2,} files/m.test(targets));

  step("6. The website's own certificate");
  check("a certificate is installed", inGuest("cert", site.account_id, domain).trim() === "installed");
  const secure = await serves(`https://${domain}/over/tls?a=1`, /"app":"node/);
  check("the app answers over it, and knows that it is https", json(secure.out).path === "/over/tls?a=1" && json(secure.out)["x-forwarded-proto"] === "https", secure.out.slice(0, 300));
  const redirect = ask(`http://${domain}/a?b=1`);
  check("http goes to https", redirect.includes(`status 301 https://${domain}/a?b=1`), redirect.slice(-200));
  const socket = inGuest("websocket", domain);
  check("a WebSocket opens over https and answers", /101 Switching Protocols/.test(socket) && /answer: hello from outside/.test(socket), socket);
  const upload = json(inGuest("upload", `https://${domain}/upload`, "100"));
  check("100 MB go up", upload.bytes === 100_000_000, JSON.stringify(upload).slice(0, 200));
  // From outside the VM: its own requests carry no address of a visitor.
  // A visitor's own X-Forwarded-For must not reach the app. The address to
  // expect is the one the web server logs for a request without a claim:
  // what it is depends on how this computer reaches the server.
  const mark = `/who-${randomBytes(6).toString("hex")}`;
  inGuest("from-outside", domain, mark);
  const seen = inGuest("client", site.account_id, mark).trim();
  check("the web server's access log names this computer's address", isIP(seen) !== 0 && !/^(127\.|::1$)/.test(seen), seen || "nothing logged");
  const visitor = json(inGuest("from-outside", domain, "/who", "X-Forwarded-For: 192.0.2.66"));
  check("the app gets the visitor's address, and not the one the visitor claims", visitor["x-forwarded-for"] === seen, `the app got ${visitor["x-forwarded-for"]}, the server saw ${seen}`);
  // Nor from the server itself, where another website's program could claim
  // to be anybody. CF-Connecting-IP goes through as it was sent, as any
  // header the server does not write (docs/installation.md says so); it must
  // not change the ones an app may trust. For a request over HTTP/1.1 from
  // the server itself OpenLiteSpeed writes no X-Forwarded-For unless
  // CF-Connecting-IP came with it (HttpSession::shouldIncludePeerAddr in
  // 1.9.6), so the app may also get none.
  const claims = { "X-Forwarded-For": "192.0.2.66", "X-Real-IP": "192.0.2.67", "CF-Connecting-IP": "192.0.2.68" };
  for (const version of ["1.1", "2"]) for (const [header, address] of Object.entries(claims)) {
    const out = ask(`https://${domain}/claim`, version === "2" ? "--http2" : "--http1.1", "-H", `${header}: ${address}`);
    const got = json(out);
    const given = Object.fromEntries(["x-forwarded-for", "x-real-ip"].map((h) => [h, got[h]]));
    check(`a made-up ${header} sent on the server itself names no other visitor to the app, over HTTP/${version}`,
      got.path === "/claim" && out.trimEnd().endsWith(`http/${version}`) && /^(127\.0\.0\.1|::1|)$/.test(given["x-forwarded-for"]) && given["x-real-ip"] === "",
      `the app got ${JSON.stringify(given)}; ${out.trimEnd().slice(-60)}`);
  }
  const www = `www.${domain}`, sitePath = `/api/v1/websites/sites/${site.account_id}`;
  const added = await admin.call("POST", `${sitePath}/domain-add`, { domain: www, expected_revision: (await admin.call("GET", sitePath)).value.revision });
  check("another domain of the website shows the app too, and the first one goes on", added.status === 200 && (await serves(`http://${www}/`, /"app":"node/)).ok && (await serves(`https://${domain}/`, /"app":"node/)).ok, `${added.status} ${added.value.error ?? ""}`);
  check("with a new certificate for both, both answer over https", inGuest("cert", site.account_id, domain, www).trim() === "installed" && (await serves(`https://${www}/`, /"app":"node/)).ok && (await serves(`https://${domain}/`, /"app":"node/)).ok);
  const open80 = await admin.call("POST", `${sitePath}/always-https`, { always_https: false, expected_revision: (await admin.call("GET", sitePath)).value.revision });
  check("without Always use HTTPS the app answers over http", open80.status === 200 && (await serves(`http://${domain}/`, /"app":"node/)).ok, String(open80.status));

  step("7. The customer sees it and changes nothing");
  const c = await open("the customer's browser");
  await setUp(c, made.value.setup_link, customer);
  await c.page.goto(settings);
  await shows(c.page, "site-container");
  await c.page.getByTestId("container-log").waitFor();
  const theirs = await c.page.getByTestId("site-container").innerText();
  check("the customer sees that it runs and its last lines", /Running/.test(theirs) && /listening on 3000/.test(theirs) && /Only your host can stop, start or change the app/.test(theirs), theirs.slice(0, 400));
  check("and no command, variable or button", !/server\.mjs|API_KEY/.test(theirs) && await c.page.getByTestId("site-container").getByRole("button").count() === 0);
  await shoot(c.page, "customer", { part: c.page.getByTestId("site-container") });
  const denied = await c.page.evaluate(async (path) => { const s = await (await fetch("/api/v1/session")).json(); return (await fetch(`${path}/stop`, { method: "POST", headers: { "Content-Type": "application/json", "X-CSRF-Token": s.csrf_token }, body: '{"expected_revision":1}' })).status; }, container);
  const elsewhere = await get(c.page, `/api/v1/websites/sites/${other.account_id}/container`);
  check("a customer's request to stop it is refused, and another website's app is not found", denied === 403 && elsewhere.status === 404, `${denied} ${elsewhere.status}`);
  await c.context.close();

  step("8. Stop, start, change, the newest image");
  await page.goto(settings);
  await shows(page, "container-stop");
  await by("container-stop").click();
  await by("container-start").waitFor(long);
  const stopped = ask(`https://${domain}/`);
  check("stopped: visitors get an error, not public_html, and no process is left", /status 50\d/.test(stopped) && !/own page/.test(stopped) && /, the app's 0,/.test(inGuest("left", uid)), `${stopped.slice(-80)} ${inGuest("left", uid)}`);
  await shoot(page, "stopped", { part: section });
  await by("container-newest").click();
  await by("container-outcome").filter({ hasText: "It stays stopped" }).or(by("container-change-problem")).waitFor(long);
  check("Get the newest leaves a stopped app stopped", await by("container-start").isVisible() && /, the app's 0,/.test(inGuest("left", uid)), (await section.innerText()).slice(0, 300));
  await by("container-start").click();
  await by("container-stop").waitFor(long);
  check("started: the app answers", (await serves(`https://${domain}/`, /"version":"one"/)).ok);
  await by("container-change").click();
  await by("container-variable-value").nth(1).fill("two");
  await shoot(page, "change", { part: section, masks: [typed] });
  await by("container-submit").click();
  await by("container-outcome").or(by("container-form-problem")).waitFor(long);
  const changed = json((await serves(`https://${domain}/look`, /"version":"two"/)).out);
  check("a changed variable is there, and one left alone keeps its value", changed.version === "two" && changed.key === secretHash, changed.version);
  await by("container-newest").click();
  await by("container-outcome").filter({ hasText: "newest version" }).or(by("container-change-problem")).waitFor(long);
  check("Get the newest says that it has it", /has the newest version of its image already/.test(await by("container-outcome").innerText()), (await section.innerText()).slice(0, 300));

  step("9. A change that does not work");
  await by("container-change").click();
  await fill({ port: "3001", command: `node -e "require('node:http').createServer().listen(8123)"` });
  await by("container-submit").click();
  await by("container-form-problem").waitFor(long);
  const wrong = await by("container-form-problem").innerText();
  console.log(`  ${wrong.split("\n").slice(0, 2).join(" ")}`);
  check("the page says which port the app does listen on", /nothing in it listens on port 3001/.test(wrong) && /It listens on port 8123/.test(wrong), wrong.slice(0, 400));
  check("and the website still shows the app as it was", (await serves(`https://${domain}/`, /"version":"two"/)).ok);
  await by("container-cancel").click();

  step("10. It ends by itself, and is killed");
  // The app says when it was started, so that the one of before does not count.
  const startedAt = async () => json((await serves(`https://${domain}/`, /"version":"two"/)).out).started;
  const one = await startedAt();
  ask(`https://${domain}/exit`);
  await sleep(1000);
  const two = await startedAt();
  check("ended by itself: the server starts it again", Number(two) > Number(one), `${one} ${two}`);
  console.log(`  ${inGuest("kill", uid).trim()} ended with kill -9`);
  await sleep(1000);
  const three = await startedAt();
  check("killed: it comes back", Number(three) > Number(two), `${two} ${three}`);

  step("11. Suspended against its will, resumed, and a restart of the server");
  // A program of the website's own holds the app and the way to it, so that
  // they do not end when they are told to.
  const hold = () => { const held = inGuest("hold", uid).trim(); console.log(`  ${held}`); return /conmon 1\/1/.test(held) && /systemd-socket- (\d+)\/\1\b/.test(held); };
  const state = async (to) => { const now = (await admin.call("GET", `/api/v1/websites/sites/${site.account_id}`)).value; return admin.call("POST", `/api/v1/websites/sites/${site.account_id}/state`, { state: to, expected_revision: now.revision }); };
  check("a program of the website holds the app and the way to it", hold());
  const since = Date.now();
  const suspended = await state("suspended");
  console.log(`  suspended in ${Math.round((Date.now() - since) / 1000)} seconds`);
  check("the admin suspends the website all the same", suspended.status === 200, `${suspended.status} ${suspended.value.error ?? ""}`);
  const asleep = inGuest("left", uid);
  check("suspended: nothing of the app runs or is mounted, and visitors get the error page", /^processes 0, the app's 0, units 0, .* mounts 0, in \/run 0,/.test(asleep) && /status 403/.test(ask(`https://${domain}/`)), asleep);
  check("a suspended website's app cannot be started", (await admin.call("POST", `${container}/start`, { expected_revision: (await admin.call("GET", container)).value.revision })).status === 409);
  check("the admin resumes it", (await state("active")).status === 200);
  check("resumed: the app answers", (await serves(`https://${domain}/`, /"version":"two"/)).ok);
  await page.goto("about:blank");
  const beforeRestart = await startedAt();
  console.log(inGuest("reboot").trimEnd().replace(/^/gm, "  "));
  const back = await serves(`https://${domain}/`, /"version":"two"/, 15 * 60_000);
  check("after a restart of the server the app is back, before the panel or its helper runs", back.ok && Number(json(back.out).started) > Number(beforeRestart) && inGuest("broker-runs").trim() === "no", back.out.slice(0, 200));
  // What going back to an older release and forward again leaves behind.
  check("a web server config without the app, as an older release writes it, takes the domain away from it", inGuest("older", site.account_id).trim() === "2" && (await serves(`https://${domain}/`, /^(?![\s\S]*"version")[\s\S]*status [234]\d\d/)).ok);
  console.log(inGuest("panel").trimEnd().replace(/^/gm, "  "));
  check("with this release's helper back the domain is the app's again, and the app went on", Number(json((await serves(`https://${domain}/`, /"version":"two"/)).out).started) === Number(json(back.out).started));

  step("12. Back to PHP, and a deleted website");
  // The panel keeps its sessions over a restart.
  await page.goto(settings);
  await shows(page, "container-remove");
  await by("container-remove").click();
  await shoot(page, "back-to-php");
  await by("container-remove-confirm").click();
  await by("container-empty").waitFor(long);
  check("the website shows public_html again", (await serves(`https://${domain}/`, /the website's own page/)).ok);
  const gone = inGuest("left", uid);
  check("nothing of the app is left but app-data", /^processes \d+, the app's 0, units 0, unit files 0, mounts 0, in \/run 0, records 0, .* and in \/home 0$/.test(gone.trim()) && (await admin.call("GET", `/api/v1/websites/sites/${site.account_id}/files/content?path=app-data%2Fserver.mjs`)).status === 200, gone);
  // The first website had an app when it is deleted here, too.
  const again = await admin.call("POST", container, { image, port: 3000, command: "node /data/server.mjs", env: [], expected_revision: (await admin.call("GET", container)).value.revision });
  check("an app is set up again", again.status === 200 && again.value.status?.state === "running", JSON.stringify(again.value).slice(0, 300));
  await serves(`https://${domain}/`, /"app":"node/);
  check("a program of the website holds the app and the way to it again", hold());
  const last = (await admin.call("GET", `/api/v1/websites/sites/${site.account_id}`)).value;
  const removed = await admin.call("POST", `/api/v1/websites/sites/${site.account_id}/delete`, { expected_revision: last.revision, confirm_domain: domain });
  check("the website is deleted all the same", removed.status === 200, JSON.stringify(removed.value).slice(0, 300));
  await sleep(10_000);
  const clean = inGuest("left", uid);
  check("nothing of it is left running, mounted or on the disk", /^processes 0, the app's 0, units 0, unit files 0, mounts 0, in \/run 0, records 0, shared memory 0, files of its number 0 and in \/home 0$/.test(clean.trim()), clean);

  const activity = (await admin.call("GET", "/api/v1/activity")).value.items ?? [];
  const has = (operation, status) => activity.some((e) => e.operation === operation && e.status === status);
  check("Activity has each change, the refused ones too", ["set", "start", "stop", "newest", "remove"].every((op) => has(`${op}-website-container`, 200)) && has("set-website-container", 422), JSON.stringify(activity.map((e) => `${e.operation} ${e.status}`)).slice(0, 400));
  check("and no value of a variable", !JSON.stringify(activity).includes(secret));
  check("no page reports a script error", errors.length === 0, secretWords.reduce((text, word) => text.replaceAll(word, "(secret)"), errors.join(" | ")));
} catch (error) {
  check("the run finished", false, String(error?.stack ?? error).slice(0, 600).replaceAll(secret, "(secret)"));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`), mask: [page.getByTestId("customer-setup-secret"), page.getByTestId("container-variable-value")] }).catch(() => {});
} finally {
  await browser.close();
}
console.log(failed ? `\n${failed} check(s) FAILED` : "\nall checks passed");
process.exit(failed ? 1 : 0);
