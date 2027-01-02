// A test copy that is put live over its website, run by `proof.sh copy-live`
// against a panel in the dev VM that runs as sifpanel with the real broker,
// MariaDB and backup storage. The wizard makes a WordPress website and its test
// copy; both are changed, and the admin puts the copy live in the browser:
// everything, back again from the backup the page leads to, then the files only.
// What the website holds is read on the server and as a visitor, which is asked
// for its page every second. Both have a folder of their own that is closed to
// visitors, and an uploads folder that is a link is refused with the files only.
// Then the Panel helper is restarted in the middle, while visitors go on ordering,
// and the panel is killed in the middle: the website is put back by itself, with
// every order it took, also when PHP never looks again at a file it has read. One
// that cannot be put back, with 40 MB left in its disk limit, says so, is not backed up, and
// is whole again once the admin presses "Put the website back". One that its owner
// opens by hand meanwhile is left alone, also when wp-config.php is deleted then,
// until the admin presses that button. Last it answers on https only, and a copy whose pages fail
// there does not stay live.
// It deletes its websites however it ends, and stops itself after 180 minutes.
// It prints no password, key, link or code.
//   node copy-live.qa.mjs <origin> <key-file> <out-dir> <domain> <guest-command> [chrome]
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, domain, guestCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const copyDomain = `test.${domain}`;
const customer = `client${Date.now().toString(36).slice(-4)}`;
const title = "Sifruno copy live proof";
const deadline = Date.now() + 180 * 60 * 1000;
// What is left of the run, at most `ms`: no wait outlasts the run.
const within = (ms) => Math.max(1000, Math.min(ms, deadline - Date.now()));
const checks = [], errors = [];
const check = (name, ok, detail = "") => { checks.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const need = (name, ok, detail) => { if (!check(name, ok, detail)) throw new Error(`cannot go on: ${name}`); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const guest = (...words) => execFileSync(guestCommand, words, { encoding: "utf8", timeout: 900_000, stdio: ["ignore", "pipe", "inherit"] }).trim();
const values = (text) => Object.fromEntries(text.split("\n").map((line) => [line.slice(0, line.indexOf("=")), line.slice(line.indexOf("=") + 1)]));
const oneLine = (text) => text.replace(/\s+/g, " ").trim();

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
const code = (secret) => totp(secret, Math.floor((Date.now() - 2000) / 30000));

const browser = await chromium.launch({ headless: true, handleSIGINT: false, handleSIGTERM: false, handleSIGHUP: false, ...(chrome ? { executablePath: chrome } : {}) });
async function open() {
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  page.setDefaultTimeout(60_000);
  page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|503)\b/.test(m.text())) errors.push(`console: ${m.text()}`); });
  return page;
}
let page = await open();
const admins = page.context();
// Being stopped, or out of time, is a failed step like any other: the page is
// gone, the step that needs it fails, and the end of the run cleans up.
const stop = (why) => { console.log(`  stopped: ${why}`); void page.close(); };
for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) process.on(signal, () => stop(signal));
const watchdog = setTimeout(() => stop("180 minutes are over"), within(Infinity));
process.stdout.on("error", () => {});
const by = (id) => page.getByTestId(id);

const callIn = (tab, method, url, body) => tab.evaluate(async ({ method, url, body }) => {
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
const call = (method, url, body) => callIn(page, method, url, body);
const sites = async () => (await call("GET", "/api/v1/websites/sites")).json?.sites ?? [];
const siteOf = async (name) => (await sites()).find((s) => s.domain === name);
const readJob = async (id) => (await call("GET", `/api/v1/websites/jobs/${id}`)).json?.job;
async function ended(id) {
  let job = await readJob(id);
  while ((!job || job.state === "running") && Date.now() < deadline) { await sleep(3000); job = await readJob(id) ?? job; }
  return job;
}

// Waits for a part of a page. The emulated VM can take longer than a page
// waits for a busy server; the page then says so and offers "Try again",
// which this presses as a person would.
async function shows(ready, tab = page) {
  const part = tab.getByTestId(ready).first();
  const again = tab.getByRole("button", { name: "Try again", exact: true }).first();
  for (let tries = 0; tries < 5; tries++) {
    await part.or(again).first().waitFor({ timeout: within(120_000) });
    if (await part.isVisible()) return;
    await again.click();
    // The page gives the server 10 seconds again.
    await part.waitFor({ timeout: 12_000 }).catch(() => {});
  }
  await part.waitFor({ timeout: within(120_000) });
}

// The page as it is, at a phone's and a desktop's width and right to left:
// nothing runs out at the side.
async function shoot(name) {
  for (const [width, height] of [[390, 844], [1440, 900]]) for (const dir of ["rtl", "ltr"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate((dir) => { document.documentElement.dir = dir; }, dir);
    await sleep(500);
    const wide = await page.evaluate(() => Math.max(...[document.documentElement, ...document.querySelectorAll('[role="dialog"]')].map((e) => e.scrollWidth - e.clientWidth)));
    check(`${name} fits at ${width} px, ${dir}`, wide <= 1, `${wide} px too wide`);
    await page.screenshot({ path: join(outDir, `${width}-${dir}-${name}.png`) });
  }
}

// What a visitor gets, asked a few times: WordPress and the web server can
// take a moment after a change.
async function visit(name, path = "", words = title) {
  let status = "", body = "";
  for (let tries = 0; tries < 10 && Date.now() < deadline; tries++) {
    [status, ...body] = guest("page", name, path).split("\n");
    body = body.join("\n");
    if (status === "200" && body.includes(words)) break;
    await sleep(3000);
  }
  return { ok: status === "200" && body.includes(words), status, body };
}
// A folder's page answers 403: its .htaccess counts. The web server reads a new
// one after a few seconds.
async function closes(name, folder) {
  let status = "";
  for (let tries = 0; tries < 40 && Date.now() < deadline; tries++) {
    status = guest("page", name, `${folder}/list.txt`).split("\n")[0];
    if (status === "403") break;
    await sleep(3000);
  }
  return status === "403";
}
// A certificate for the website of an authority nobody trusts, as one that made
// its own has. It answers the chain and the key, and keeps neither.
function certificateFor(name) {
  const work = mkdtempSync(join(tmpdir(), "sifruno-copy-live-"));
  const openssl = (...args) => execFileSync("openssl", args, { cwd: work, stdio: "ignore" });
  const key = ["-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes"];
  try {
    openssl("req", "-x509", ...key, "-keyout", "ca.key", "-out", "ca.pem", "-days", "60", "-subj", "/CN=Sifruno Proof CA", "-addext", "basicConstraints=critical,CA:TRUE", "-addext", "keyUsage=critical,keyCertSign,cRLSign");
    openssl("req", "-new", ...key, "-keyout", "site.key", "-out", "site.csr", "-subj", `/CN=${name}`);
    writeFileSync(join(work, "site.ext"), `subjectAltName=DNS:${name}\nbasicConstraints=CA:FALSE\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\n`);
    openssl("x509", "-req", "-in", "site.csr", "-CA", "ca.pem", "-CAkey", "ca.key", "-CAcreateserial", "-days", "60", "-extfile", "site.ext", "-out", "site.pem");
    const read = (file) => readFileSync(join(work, file), "utf8");
    return { certificate: read("site.pem") + read("ca.pem"), private_key: read("site.key") };
  } finally { rmSync(work, { recursive: true, force: true }); }
}
// A page's addresses under a name, however they are written.
const addressesOf = (body, name) => (body.match(/(?:\/\/|\\\/\\\/|%2F%2F)[a-z0-9.-]+/gi) ?? []).filter((address) => address.replace(/^.*(?:\/|%2F)/i, "") === name).length;

// How putting the copy live goes, or went last. A panel that starts again does
// not answer for a while.
const live = async (id) => (await call("GET", `/api/v1/websites/sites/${id}/put-live`).catch(() => ({}))).json;
async function reaches(id, phase) {
  for (let now = await live(id); Date.now() < deadline; now = await live(id)) {
    if (now?.running?.phase === phase) return true;
    if (now && !now.running) return false; // it ended before
    await sleep(300);
  }
  return false;
}
async function result(id) {
  for (let now = await live(id); Date.now() < deadline; now = await live(id)) {
    if (now && !now.running) return now.last;
    await sleep(3000);
  }
}
// Opens the dialog on one of the two pages.
async function openDialog(id) {
  await page.goto("about:blank");
  await page.goto(`${origin}/websites/sites/${id}#test-copy`);
  await shows("put-live-open");
  await by("put-live-open").first().click();
}
async function start(id, what) {
  await openDialog(id);
  await by(`put-live-what-${what}`).click();
  await by("put-live-confirm").fill(domain);
  const answer = page.waitForResponse((r) => r.request().method() === "POST" && r.url().endsWith("/put-live"));
  await by("put-live-start").click();
  return (await answer).status();
}

try {
  console.log("## The admin signs in");
  const adminPassword = `qa copylive ${randomBytes(12).toString("hex")}`;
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
  await by("signed-in-as").waitFor({ timeout: within(180_000) });
  check("the admin is signed in", true);

  console.log("## The wizard makes a WordPress website and its test copy");
  const started = await call("POST", "/api/v1/websites/wordpress", { domain, title, admin_user: "proofadmin", admin_email: "proof@proof.test", admin_password: randomBytes(15).toString("base64url"), php_version: "8.3" });
  need("the wizard starts", started.status === 202, `HTTP ${started.status} ${started.text.slice(0, 300)}`);
  const first = await ended(started.json.job.id);
  need(`${domain} is made`, first.state === "succeeded", JSON.stringify(first.error ?? ""));
  let site = await siteOf(domain);
  const user = site.username, id = site.account_id;
  need("it gets a post with a picture, a user, a plugin and a setting with its address", guest("seed", user, domain).endsWith("seeded"));
  const asked = await call("POST", `/api/v1/websites/sites/${id}/copy`, { domain: copyDomain, expected_revision: site.revision });
  need("the copy starts", asked.status === 202, `HTTP ${asked.status} ${asked.text.slice(0, 300)}`);
  const made = await ended(asked.json.job.id);
  need(`${copyDomain} is made`, made.state === "succeeded", JSON.stringify(made.error ?? ""));
  const copy = await siteOf(copyDomain);

  console.log("## Without backup storage it does not start");
  if ((await live(id)).configured) console.log("  the storage of a proof that ran before is still set, so this is not looked at");
  else {
    await openDialog(copy.account_id);
    await by("put-live-no-storage").waitFor();
    check("the dialog says what to set up, with the way there", await by("put-live-set-up-storage").isVisible() && await by("put-live-start").count() === 0);
    await shoot("no-storage");
    site = await siteOf(domain);
    const refused = await call("POST", `/api/v1/websites/sites/${id}/put-live`, { copy_account_id: copy.account_id, what: "both", confirm_domain: domain, expected_revision: site.revision, expected_copy_revision: copy.revision });
    check("nor does the server start it", refused.status === 409 && refused.text.includes("Backup storage is not set up"), `HTTP ${refused.status} ${refused.text.slice(0, 200)}`);
  }
  const storage = (await call("GET", "/api/v1/websites/backup-storage")).json;
  const knownHosts = guest("storage", storage.public_key);
  const save = () => call("POST", "/api/v1/websites/backup-storage", { host: "127.0.0.1", port: 22, user: "sifbackup", path: `/srv/sifruno-backup-target/${domain.split(".")[0]}`, known_hosts: knownHosts });
  let saved = await save();
  for (let tries = 0; tries < 60 && saved.status === 409 && saved.text.includes("Try again when it has finished"); tries++) { await sleep(5000); saved = await save(); }
  need("the admin sets up backup storage", saved.status === 200, `HTTP ${saved.status}`);
  if (saved.json?.password) await call("POST", "/api/v1/websites/backup-storage/password-saved", {});

  console.log("## Both are changed, and everything of the copy goes live");
  guest("post", copy.username, "Changed on the copy");
  guest("mark", copy.username);
  guest("post", user, "Written on the website since");
  // The web server has read the website's folders before the copy's come.
  guest("close-folder", copy.username, "theirs");
  guest("close-folder", user, "mine");
  need("each has a folder that is closed to visitors", await closes(copyDomain, "theirs") && await closes(domain, "mine"));
  const was = values(guest("state", user)), kept = guest("kept", user);
  await openDialog(copy.account_id);
  await by("put-live-lost").waitFor();
  const everything = oneLine(await by("put-live-form").innerText());
  check("the dialog names both, and says what is lost", everything.includes(domain) && everything.includes(copyDomain) && /Orders, comments, posts.*gone from the live website/.test(everything), everything);
  await shoot("dialog-everything");
  await by("put-live-what-files").click();
  check("with the files only it says what stays", /Orders, comments, posts and uploads stay/.test(oneLine(await by("put-live-lost").innerText())));
  await by("put-live-confirm").fill(copyDomain);
  await by("put-live-start").click();
  await page.getByText(`Type ${domain} exactly`).waitFor();
  check("the copy's domain does not confirm it", await by("put-live-running").count() === 0);
  await shoot("dialog-files");
  guest("watch-start", domain);
  // The other website is read slowly once: there is no button before it is there.
  const slow = async (route) => { await sleep(3000); await route.continue(); };
  await page.route(`**/api/v1/websites/sites/${id}`, slow);
  await openDialog(copy.account_id);
  await page.getByText("Reading both websites…").waitFor();
  check("there is no button to start before both websites are read", await by("put-live-start").count() === 0);
  await by("put-live-start").waitFor();
  await page.unroute(`**/api/v1/websites/sites/${id}`, slow);
  need("it starts", await start(copy.account_id, "both") === 202);
  await shows("put-live-running");
  await shoot("running");
  const both = await result(id);
  let watched = values(guest("watch-stop"));
  need("the copy is live", both?.website === "live", JSON.stringify(both));
  console.log(`  the page says: ${both.message}`);
  await shows("put-live-result");
  await shoot("done");
  check("visitors got the page, or 503 while it was filled, and the page at the end", watched.answers === "200 503" && watched.last === "200", JSON.stringify(watched));
  let now = values(guest("state", user)), named = values(guest("names", user, copyDomain, copy.username)), marks = values(guest("marked", user));
  check("the folder that only the copy closed is closed here too", guest("page", domain, "theirs/list.txt").split("\n")[0] === "403");
  check("it has what was changed on the copy", now.posts.includes("Changed on the copy") && marks.mark === "1", now.posts);
  check("and not what came to it since", !now.posts.includes("Written on the website since"), now.posts);
  check("it keeps its address, its search engine setting and its timed jobs", ["home", "siteurl", "blog_public", "cron_off", "setting"].every((key) => now[key] === was[key]), JSON.stringify(now));
  check("its wp-config.php and its folder are the same", guest("kept", user) === kept);
  check("no address or folder of the copy is in its database or files", named.database === "0" && named.files === "0", JSON.stringify(named));
  check("what held the copy's mail is not in it, and the copy keeps its own", marks.mail_held === "0" && values(guest("marked", copy.username)).mail_held !== "0", JSON.stringify(marks));
  check("everything in it is its own user's", now.foreign === "0", now.foreign);
  const visited = await visit(domain, "?s=Changed", "Changed on the copy");
  check("a visitor sees it under the website's address", visited.ok && addressesOf(visited.body, copyDomain) === 0, `HTTP ${visited.status}`);
  check("the copy is as it was", (await visit(copyDomain)).ok && values(guest("state", copy.username)).posts.includes("Changed on the copy"));

  console.log("## The way back");
  await by("put-live-open-backup").click();
  await shows("before-copy");
  await shoot("way-back");
  await page.locator("[data-testid=snapshot-row][data-asked]").getByTestId("restore-snapshot").click();
  await by("restore-confirm").fill(domain);
  await by("confirm-restore").click();
  let back;
  for (let tries = 0; tries < 200 && Date.now() < deadline; tries++) { back = (await call("GET", `/api/v1/websites/sites/${id}/backups`)).json; if (back && !back.running && back.last_restore) break; await sleep(3000); }
  check("the backup made just before is restored", back?.last_restore?.status === "succeeded", JSON.stringify(back?.last_restore));
  now = values(guest("state", user));
  check("what came to the website since the copy is there again", now.posts === was.posts, now.posts);
  check("the page no longer says that the copy is live", (await live(id)).last === null);

  console.log("## The files only");
  const filesBefore = guest("digest", user).split("\n");
  need("it starts on the website's own page", await start(id, "files") === 202);
  const files = await result(id);
  need("the files are live", files?.website === "live", JSON.stringify(files));
  const filesAfter = guest("digest", user).split("\n");
  check("the database is the same", filesAfter[1] === filesBefore[1]);
  check("the copy's change to a file is there", values(guest("marked", user)).mark === "1" && filesAfter[0] !== filesBefore[0]);
  check("so are the website's uploads", values(guest("state", user)).pictures === was.pictures && (await visit(domain)).ok);

  console.log("## The files only, with an uploads folder that is a link");
  guest("link-uploads", user);
  const linked = guest("digest", user);
  need("it starts", await start(id, "files") === 202);
  const refusedLink = await result(id);
  check("it is refused, and the page names the link", refusedLink?.website === "unchanged" && refusedLink.message.includes("is a link that leads elsewhere: wp-content/uploads"), JSON.stringify(refusedLink));
  check("nothing of the website is gone", guest("digest", user) === linked && (await visit(domain)).ok);
  guest("unlink-uploads", user);

  for (const [what, words] of [["restart-broker", "The Panel helper is restarted in the middle, and visitors order meanwhile"], ["restart-panel", "The panel is killed in the middle"]]) {
    console.log(`## ${words}`);
    const orders = what === "restart-broker";
    guest("post", user, `Before ${what}`);
    if (orders) {
      const php = values(guest("opcache-forever", user, domain));
      check("PHP never looks again at a file it has read, and the website's .user.ini does not count", php.timestamps === "0" && php.seconds !== "" && php.seconds !== "600", JSON.stringify(php));
      guest("order-start", user, domain);
    } else guest("marker", user);
    const before = guest("digest", user).split("\n");
    need("it starts", await start(copy.account_id, "both") === 202);
    need("the website is being filled", await reaches(id, "filling"));
    // Any earlier the website may still be open, and then nothing is put back.
    if (orders) need("its database and files are being replaced", guest("order-wait", user) === "replaced");
    else need("its files are being replaced", guest("marker-wait", user) === "replaced");
    check("it stops and starts again", guest(what) === "restarted");
    const broken = await result(id);
    check("the website is put back by itself", broken?.website === "restored", `${JSON.stringify(broken)}; a copy that was live before is no proof, so run it again`);
    console.log(`  the page says: ${broken?.message} ${broken?.next ?? ""}`);
    if (orders) {
      const backup = (await call("GET", `/api/v1/websites/sites/${id}/backups`)).json?.last_backup;
      const files = guest("digest", user).split("\n")[0];
      const taken = values(guest("order-stop", user, String(Math.ceil(Date.parse(backup?.finished_at) / 1000) || 0)));
      console.log(`  orders: ${taken.taken} taken, ${taken.late} of them after the backup and before it was closed, ${taken.refused} refused while it was`);
      check("orders were taken between the backup and the closing", Number(taken.late) > 0, JSON.stringify(taken));
      check("every order that was taken is there", taken.lost === "0" && Number(taken.refused) > 0, JSON.stringify(taken));
      check("the page says that nothing is lost", broken?.message.includes("nothing of it is lost"), broken?.message);
      check("its files are as they were", files === before[0]);
    } else check("its files and its database are as they were", guest("digest", user) === before.join("\n"));
    check("it answers", (await visit(domain)).ok);
    if (orders) guest("opcache-normal", user);
    await page.goto(`${origin}/websites/sites/${id}#test-copy`);
    await shows("put-live-result");
    await shoot(what);
  }

  console.log("## The website cannot be put back, and 40 MB are left in its disk limit");
  guest("marker", user);
  check("its disk limit is as good as full", guest("fill-limit", user) === "full");
  const whole = guest("digest", user);
  need("it starts", await start(copy.account_id, "both") === 202);
  need("the website is being filled", await reaches(id, "filling"));
  need("its files are being replaced", guest("marker-wait", user) === "replaced");
  need("the backup storage is away", guest("hide-storage", domain) === "moved");
  guest("restart-broker");
  const closed = await result(id);
  check("the page says that it is closed, and can be put back", closed?.website === "closed" && closed.put_back === true, JSON.stringify(closed));
  console.log(`  the page says: ${closed?.message} ${closed?.next ?? ""}`);
  check("visitors get 503", guest("page", domain).split("\n")[0] === "503");
  await page.goto(`${origin}/websites/sites/${id}#test-copy`);
  await shows("put-back-open");
  await shoot("closed");
  const noBackup = await call("POST", `/api/v1/websites/sites/${id}/backups`, {});
  let refusedBackup;
  for (let tries = 0; tries < 60 && Date.now() < deadline; tries++) { const now = (await call("GET", `/api/v1/websites/sites/${id}/backups`)).json; if (now && !now.running) { refusedBackup = now.last_backup; break; } await sleep(3000); }
  check("no backup is made of it, and the page says why", noBackup.status === 202 && refusedBackup?.status === "failed" && /closed to visitors/.test(refusedBackup.message), `HTTP ${noBackup.status} ${JSON.stringify(refusedBackup)}`);
  need("the backup storage is there again", guest("show-storage", domain) === "moved");
  await by("put-back-open").click();
  await by("put-back-form").waitFor();
  await shoot("put-back");
  await by("put-back-confirm").fill(domain);
  await by("put-back-start").click();
  await shows("put-live-running");
  const again = await result(id);
  check("it is put back within that limit", again?.website === "restored" && !again.put_back, JSON.stringify(again));
  check("its files and its database are as they were, and it answers", guest("digest", user) === whole && (await visit(domain)).ok);
  guest("empty-limit", user);

  console.log("## One that is opened by hand is left alone, also without its wp-config.php");
  guest("marker", user);
  const own = guest("digest", user);
  need("it starts", await start(copy.account_id, "both") === 202);
  need("the website is being filled", await reaches(id, "filling"));
  need("its files are being replaced", guest("marker-wait", user) === "replaced");
  need("the backup storage is away", guest("hide-storage", domain) === "moved");
  guest("restart-broker");
  const left = await result(id);
  need("it is closed", left?.website === "closed" && left.put_back === true, JSON.stringify(left));
  need("its owner opens it", guest("open-by-hand", user, id) === "opened");
  need("the backup storage is there again", guest("show-storage", domain) === "moved");
  let told;
  for (let tries = 0; tries < 60 && Date.now() < deadline; tries++) { told = (await live(id))?.last; if (told?.website === "live") break; await sleep(3000); }
  check("the page says that it is open, and not put back", told?.website === "live" && told.put_back === true, JSON.stringify(told));
  need("its owner deletes wp-config.php", guest("no-config", user) === "deleted");
  const half = guest("digest", user);
  // The panel's first try by itself would be due 15 minutes after it ended.
  const due = Date.parse(left.finished_at) + 17 * 60_000;
  await sleep(within(Math.max(2 * 60_000, due - Date.now())));
  const after = await live(id);
  check("nothing of it was touched", guest("digest", user) === half && !after?.running && after?.last?.website === "live" && after.last.finished_at === left.finished_at, JSON.stringify(after));
  await page.goto(`${origin}/websites/sites/${id}#test-copy`);
  await shows("keep-open");
  await shoot("opened-by-hand");
  await by("put-back-open").click();
  await by("put-back-confirm").fill(domain);
  await by("put-back-start").click();
  await shows("put-live-running");
  const pressed = await result(id);
  check("a person's press puts it back", pressed?.website === "restored" && !pressed.put_back, JSON.stringify(pressed));
  check("its files and its database are as they were, and it answers", guest("digest", user) === own && (await visit(domain)).ok);

  console.log("## The website answers on https, and the copy's pages fail there");
  site = await siteOf(domain);
  const installed = await call("POST", `/api/v1/websites/sites/${id}/own-certificate`, { ...certificateFor(domain), expected_revision: site.revision });
  need("it gets a certificate of its own", installed.status === 200, `HTTP ${installed.status} ${installed.json?.detail ?? ""}`);
  let first80 = "";
  for (let tries = 0; tries < 20 && first80 !== "301"; tries++) { first80 = guest("plain", domain); if (first80 !== "301") await sleep(3000); }
  need("plain http leads to https, where it answers", first80 === "301" && (await visit(domain)).ok, first80);
  guest("break-https", copy.username);
  const beforeHTTPS = guest("digest", user);
  need("it starts", await start(copy.account_id, "files") === 202);
  const failing = await result(id);
  check("the copy does not stay live", failing?.website === "restored" && /home page/.test(failing.message), JSON.stringify(failing));
  check("the website is as it was, and answers", guest("digest", user) === beforeHTTPS && (await visit(domain)).ok);
  guest("mend-https", copy.username);
  need("it starts again, with the copy put right", await start(copy.account_id, "files") === 202);
  const mended = await result(id);
  check("now the files are live, under a certificate no browser trusts", mended?.website === "live" && mended.status === "succeeded" && (await visit(domain)).ok, JSON.stringify(mended));

  console.log("## A customer who has the website and not the copy");
  const login = await call("POST", "/api/v1/session/customers", { username: customer, websites: [id] });
  need("the admin makes the login", login.status === 200, `HTTP ${login.status}`);
  const tab = await open();
  await tab.goto(`${origin}/setup#${login.json.setup_link.split("#")[1]}`);
  const theirs = (await tab.getByTestId("customer-setup-secret").textContent()).replace(/\s+/g, "");
  await tab.getByLabel("Password", { exact: true }).fill(`qa client ${randomBytes(12).toString("hex")}`);
  await tab.getByTestId("customer-setup-code").fill(code(theirs));
  await tab.getByTestId("customer-setup-submit").click();
  await tab.getByTestId("customer-setup-welcome").waitFor();
  site = await siteOf(domain);
  const not = await callIn(tab, "POST", `/api/v1/websites/sites/${id}/put-live`, { copy_account_id: copy.account_id, what: "both", confirm_domain: domain, expected_revision: site.revision, expected_copy_revision: copy.revision });
  check("cannot put it live", not.status === 404, `HTTP ${not.status}`);
  const seen = await callIn(tab, "GET", `/api/v1/websites/sites/${id}/put-live`);
  check("and does not read its name", seen.status === 200 && !seen.text.includes(copyDomain), seen.text.slice(0, 300));
  await tab.context().close();
} catch (error) {
  check("the run finishes", false, error.stack);
  await page.screenshot({ path: join(outDir, "failed-run.png"), fullPage: true }).catch(() => {});
}
clearTimeout(watchdog);
check("no page errors", errors.length === 0, errors.join("; "));
try {
  console.log("## The websites are deleted");
  page = await admins.newPage(); // the run's own may be closed
  await page.goto(origin + "/");
  // A website still being made is let finish, for a while.
  for (let tries = 0; tries < 60; tries++) {
    const jobs = (await call("GET", "/api/v1/websites/jobs")).json?.jobs ?? [];
    if (!jobs.some((j) => j.state === "running")) break;
    await sleep(5000);
  }
  const mine = [copyDomain, domain];
  for (const name of mine) for (let tries = 0; tries < 12; tries++) {
    const left = await siteOf(name);
    if (!left) break;
    const answer = await call("POST", `/api/v1/websites/sites/${left.account_id}/delete`, { confirm_domain: name, expected_revision: left.revision });
    if (answer.status !== 409) break;
    await sleep(10_000);
  }
  const listed = (await call("GET", "/api/v1/websites/sites")).json?.sites;
  check("no website of this run is left", Array.isArray(listed) && !listed.some((s) => mine.includes(s.domain)));
} catch (error) {
  check("no website of this run is left", false, `${error.message}; the guest script tries again`);
} finally {
  await browser.close();
}
const failures = checks.filter((ok) => !ok).length;
console.log(`${checks.length - failures} passed, ${failures} failed`);
process.exit(failures ? 1 : 0);
