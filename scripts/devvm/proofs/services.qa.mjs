// Server health's "Restart…" and its Logs tab, run by `proof.sh services`
// against a panel in the dev VM that runs as sifpanel with the real broker.
// An admin starts each service of the server again in a browser, and the
// server says that it is another process, and that websites, mail and DNS
// answer after it. Then what must not go wrong: an error in the web server's
// settings, a name server that cannot start, a service that was stopped, a
// backup that needs the databases, and people who are no admin. However it
// ends, it takes back what it broke and deletes its website. It prints no
// key, link, password, code or token.
//   node services.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin, guest] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const base = httpsOrigin || origin;
const domain = makeSite.replace(/^make:/, "");
const customer = `bakery${Date.now().toString(36).slice(-4)}`;
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const errors = [];
const secretWords = [];
const inGuest = (...args) => execFileSync(guest, args, { encoding: "utf8", timeout: 600_000 }).trim();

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
  constructor(token = "") { this.cookie = ""; this.csrf = ""; this.token = token; }
  async call(method, path, body, csrf = this.csrf) {
    const response = await fetch(origin + path, { method, headers: { "Content-Type": "application/json", ...(this.token ? { Authorization: `Bearer ${this.token}` } : { Origin: origin }), ...(this.cookie ? { Cookie: this.cookie, "X-CSRF-Token": csrf } : {}) },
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
// The path a message is about, without a query or fragment: a setup link's
// secret is in its fragment.
const whereFrom = (message) => { try { return new URL(message.location().url).pathname; } catch { return ""; } };
async function open(name, viewport = { width: 1440, height: 900 }) {
  const context = await browser.newContext({ viewport, ignoreHTTPSErrors: Boolean(httpsOrigin) });
  const page = await context.newPage();
  page.setDefaultTimeout(180_000);
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503)\b/.test(m.text())) errors.push(`${name}: ${m.text()} ${whereFrom(m)} at ${new Date().toISOString().slice(11, 19)}`); });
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
async function shows(page, part) {
  const again = page.getByRole("button", { name: "Try again", exact: true }).first();
  for (let tries = 0; tries < 5; tries++) {
    await part.or(again).first().waitFor();
    if (await part.isVisible()) return;
    console.log(`  ${(await page.getByRole("alert").first().innerText()).split("\n")[0]} Pressing Try again.`);
    await again.click();
    // The page gives the server 10 seconds again.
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

// What the admin of the server sees of its services.
const api = "/api/v1/hosting-services";
const services = [["web", "lsws", "Web server"], ["database", "mariadb", "Databases"], ["email", "stalwart", "Email"], ["dns", "pdns", "DNS"], ["cron", "crond", "Cron jobs"]];
const unit = (name) => { const said = Object.fromEntries(inGuest("unit", name).split("\n").map((line) => line.split("="))); return { state: said.ActiveState, pid: said.MainPID, since: Number(String(said.ActiveEnterTimestamp).replace("@", "")) }; };
async function until(seconds, read) {
  for (const since = Date.now(); Date.now() - since < seconds * 1000; await sleep(2000)) if (await read()) return true;
  return false;
}

let admin, site;
try {
  step("1. A WordPress website, a customer and an admin in a browser");
  admin = new Client();
  check("the access key signs in on the server", (await admin.call("POST", "/api/v1/session/login", { access_key: readFileSync(keyFile, "utf8").trim() })).status === 200);
  const root = { name: "admin", password: newPassword(), secret: (await admin.call("POST", "/api/v1/session/setup/totp", { username: "admin" })).value.secret };
  check("the admin is set up", (await admin.call("POST", "/api/v1/session/setup/admin", { username: "admin", password: root.password, totp_code: await code(root.secret) })).status < 300);
  const title = `Bread ${randomBytes(4).toString("hex")}`;
  const started = await admin.call("POST", "/api/v1/websites/wordpress", { domain, title, admin_user: "shopowner", admin_email: "owner@example.test", admin_password: newPassword(), php_version: "8.3" });
  let job = started.value.job;
  for (const since = Date.now(); job && !["succeeded", "failed"].includes(job.state) && Date.now() - since < 25 * 60_000;) { await sleep(4000); job = (await admin.call("GET", `/api/v1/websites/jobs/${job.id}`)).value.job ?? job; }
  site = (await admin.call("GET", "/api/v1/websites/sites")).value.sites.find((s) => s.domain === domain);
  if (!check("the WordPress website is made", job?.state === "succeeded" && site, JSON.stringify(started.value).slice(0, 200))) throw new Error("no website to go on with");
  const answers = () => inGuest("page", domain).includes(title);
  check("it shows its title, which is in the database", answers());
  const zone = await admin.call("POST", `/api/v1/websites/sites/${site.account_id}/dns/enable`, { expected_revision: site.revision });
  const resolves = () => inGuest("dig", domain, "A") !== "";
  check("this server answers for its DNS zone", resolves(), `${zone.status} ${JSON.stringify(zone.value).slice(0, 200)}`);
  check("the mail server greets", inGuest("greets") === "220");
  const made = await admin.call("POST", "/api/v1/session/customers", { username: customer, websites: [site.account_id] });
  const c = await open("the customer's browser");
  await setUp(c, made.value.setup_link, customer);
  const a = await open("the admin's browser");
  check("the admin signs in in a browser", await signIn(a, root, "/server") === 200);
  const { page } = a, by = (id) => page.getByTestId(id);
  const atHealth = async () => { await page.goto(`${base}/server`); await shows(page, by("service-restart-web")); };
  await shows(page, by("service-restart-web"));

  step("2. The list is what systemd says");
  const list = (await admin.call("GET", api)).value;
  const row = (id, now = list) => now.items?.find((item) => item.id === id);
  check("it holds the web server, databases, email, DNS, cron and SSH, in that order", list.items?.map((i) => i.id).filter((id) => !["panel", "helper"].includes(id)).join() === "web,database,email,dns,cron,ssh", JSON.stringify(list.items));
  for (const [id, name] of [...services, ["ssh", "sshd"]]) {
    const real = unit(name);
    check(`${id} runs, since the moment systemd names`, row(id)?.state === "running" && real.state === "active" && Date.parse(row(id).since) / 1000 === real.since, JSON.stringify([row(id), real]));
  }
  check("SSH has a log and no restart", row("ssh").restart === false && await by("service-log-ssh").count() === 1 && await by("service-restart-ssh").count() === 0);
  await shoot(page, "health");

  step("3. Each service is started again");
  // The panel keeps the restarts of earlier runs on this server too; count only this run's.
  const restartsFrom = Date.now() - 5_000;
  const works = { web: answers, database: answers, email: () => inGuest("greets") === "220", dns: resolves, cron: () => unit("crond").state === "active" };
  for (const [id, name, label] of services) {
    const before = unit(name);
    if (id === "web") { inGuest("watch", domain, "/root/sifproof-watch"); await sleep(3000); }
    await by(`service-restart-${id}`).click();
    await by("service-confirm").waitFor();
    if (id === "web") await shoot(page, "restart-question");
    const at = Date.now();
    await by("service-confirm-restart").click();
    await by("service-confirm").waitFor({ state: "detached", timeout: 240_000 });
    const took = ((Date.now() - at) / 1000).toFixed(1), after = unit(name);
    check(`${label}: another process runs, and the page says so`, after.state === "active" && after.pid !== before.pid && /was restarted and is running\.$/.test((await by("service-outcome").innerText()).trim()), `${JSON.stringify([before, after])} ${await by("service-outcome").innerText()}`);
    check(`${label}: what needs it answers again`, await until(60, works[id]));
    console.log(`  the answer came after ${took} s`);
    if (id === "web") console.log(`  the website meanwhile: ${inGuest("watched", "/root/sifproof-watch")}`);
  }
  const now = (await admin.call("GET", api)).value;
  check("the panel remembers the restarts, the newest first, and names nobody", now.recent?.filter((r) => Date.parse(r.at) >= restartsFrom).map((r) => `${r.service} ${r.result}`).join() === [...services].reverse().map(([id]) => `${id} restarted`).join() && !JSON.stringify(now.recent).includes("admin"), JSON.stringify(now.recent));
  await page.goto(`${base}/activity`);
  const done = page.getByTestId("activity-entry").filter({ hasText: "Restarted a service of the server" });
  await done.first().waitFor();
  check("Activity has each of them, with who did it and which service", await done.count() === services.length && /\badmin\b/i.test(await done.first().innerText()), `${await done.count()} ${await done.first().innerText()}`);

  step("4. The logs");
  for (const [id, file] of [["web", "/usr/local/lsws/logs/error.log"], ["database", "/var/log/mariadb/mariadb.log"]]) {
    const log = (await admin.call("GET", `${api}/${id}/log`)).value, last = inGuest("last-line", file);
    const text = log.lines?.at(-1)?.text ?? "";
    // The program may write one more line between the two readings.
    check(`${id}: the log is the end of ${file}`, text.length > 0 && (last.includes(text.slice(0, 80)) || log.lines.length > 10), `${text.slice(0, 120)} | ${last.slice(0, 120)}`);
    check(`${id}: and has lines of the restart a moment ago`, log.lines?.some((l) => Date.parse(l.at) > Date.now() - 30 * 60_000), JSON.stringify(log.lines?.at(-1)));
  }
  for (const id of ["email", "dns", "cron", "ssh"]) {
    const log = await admin.call("GET", `${api}/${id}/log`);
    check(`${id}: the log is its own part of the journal`, log.status === 200 && log.value.lines.length > 0 && log.value.lines.every((l) => l.text !== undefined && Date.parse(l.at) > 0), `${log.status} ${JSON.stringify(log.value).slice(0, 200)}`);
  }
  const run = `run-${Date.now().toString(36)}`;
  inGuest("journal", run);
  const all = (await admin.call("GET", `${api}/server/log?problems=true`)).value.lines ?? [];
  const mine = all.filter((l) => l.program === "sifproof" && l.text.endsWith(run));
  check("the whole server's problems have a program's error and warning, and not its ordinary line", mine.map((l) => l.level).join() === "error,warning" && mine[0].text === `the disk of the proof is on fire ${run}`, JSON.stringify(mine));
  check("no line holds a control character", !all.some((l) => /\p{Cc}/u.test(l.text)), JSON.stringify(mine));
  await atHealth();
  await by("service-log-web").click();
  await shows(page, by("server-log-lines"));
  check("Log beside the web server opens its log, at the end", page.url().endsWith("/server/logs?service=web") && await by("server-log-lines").evaluate((box) => box.scrollHeight - box.scrollTop - box.clientHeight < 3), page.url());
  await shoot(page, "log-web");
  await by("server-logs-service").selectOption("server");
  await by("server-log-lines").filter({ hasText: "sifproof" }).waitFor();
  // Only this run's warning ends in "end <run>"; its error line ends "fire <run>".
  await by("server-logs-find").fill(`END ${run.toUpperCase()}`);
  check("Find shows the one line, its markup as text", /^1 line found/.test(await by("server-logs-summary").innerText()) && await by("server-log-lines").locator("b").count() === 0 && (await by("server-log-lines").innerText()).includes("<b>not bold</b>"), await by("server-logs-summary").innerText());
  await shoot(page, "log-server");

  step("5. An error in the web server's settings");
  const running = unit("lsws");
  console.log(`  ${inGuest("break", "web").split("\n")[0].slice(0, 200)}`);
  await atHealth();
  await by("service-restart-web").click();
  await by("service-confirm-restart").click();
  await by("service-problem").waitFor({ timeout: 240_000 });
  check("it is not restarted: the same process runs and the website answers", unit("lsws").pid === running.pid && answers(), JSON.stringify([running, unit("lsws")]));
  check("the page says that its settings have an error and what to do", /settings have an error/.test(await by("service-problem").innerText()), await by("service-problem").innerText());
  await shoot(page, "web-settings");
  inGuest("mend", "web");
  await by("service-confirm-restart").click();
  await by("service-confirm").waitFor({ state: "detached", timeout: 240_000 });
  check("once that is mended, Try again restarts it", unit("lsws").pid !== running.pid && await until(60, answers));

  step("6. A name server that cannot start, and a service that was stopped");
  inGuest("break", "dns");
  await by("service-restart-dns").click();
  await by("service-confirm-restart").click();
  await by("service-problem").waitFor({ timeout: 240_000 });
  check("the page says that DNS did not start again", /did not start again/.test(await by("service-problem").innerText()), await by("service-problem").innerText());
  await shoot(page, "dns-failed");
  await by("service-cancel").click();
  await page.waitForFunction(() => document.querySelector('[data-testid="service-restart-dns"]')?.textContent?.startsWith("Start"), null, { timeout: 60_000 }).catch(() => {});
  check("its line offers Start now", /^Start…/.test(await by("service-restart-dns").innerText()), await by("service-restart-dns").innerText());
  check("and the panel calls it down", ["failed", "stopped"].includes(row("dns", (await admin.call("GET", api)).value)?.state));
  await shoot(page, "dns-down");
  inGuest("mend", "dns");
  await by("service-restart-dns").click();
  await by("service-confirm-restart").click();
  await by("service-confirm").waitFor({ state: "detached", timeout: 240_000 });
  check("once that is mended, Start starts it", /is running again/.test(await by("service-outcome").innerText()) && await until(60, resolves), await by("service-outcome").innerText());
  inGuest("stop", "crond");
  await atHealth();
  check("a service stopped at a terminal is listed as stopped", row("cron", (await admin.call("GET", api)).value)?.state === "stopped" && /^Start…/.test(await by("service-restart-cron").innerText()));
  await by("service-restart-cron").click();
  check("the question says that it does not run", /It does not run now/.test(await by("service-confirm").innerText()), await by("service-confirm").innerText());
  await by("service-confirm-restart").click();
  await by("service-confirm").waitFor({ state: "detached", timeout: 240_000 });
  check("Start starts it", unit("crond").state === "active");

  step("7. A backup needs the databases");
  const storage = (await admin.call("GET", "/api/v1/websites/backup-storage")).value;
  const place = { host: "127.0.0.1", port: 22, user: "sifbackup", path: `/srv/sifruno-backup-target/services-${domain.split(".")[0]}`, known_hosts: inGuest("storage", storage.public_key) };
  let saved = await admin.call("POST", "/api/v1/websites/backup-storage", place);
  for (let n = 0; n < 60 && saved.status === 409; n++) { await sleep(5000); saved = await admin.call("POST", "/api/v1/websites/backup-storage", place); }
  check("the admin sets up backup storage", saved.status === 200, `${saved.status} ${saved.status === 200 ? "" : JSON.stringify(saved.value).slice(0, 300)}`);
  if (saved.value.password) { secretWords.push(saved.value.password); await admin.call("POST", "/api/v1/websites/backup-storage/password-saved", {}); }
  const backups = `/api/v1/websites/sites/${site.account_id}/backups`;
  // The server's own copy goes there first, now that there is a place for it.
  await until(600, async () => { const b = (await admin.call("GET", backups)).value; return b.configured && !b.running; });
  const maria = unit("mariadb");
  const began = await admin.call("POST", backups, {});
  await by("service-restart-database").click();
  await by("service-confirm-restart").click();
  await by("service-problem").or(by("service-outcome").filter({ hasText: "database" })).first().waitFor({ timeout: 240_000 });
  const busy = await by("service-problem").count() ? await by("service-problem").innerText() : "restarted";
  check("the databases are not restarted under it, and the page says why", began.status < 300 && /backup/i.test(busy) && unit("mariadb").pid === maria.pid, `${began.status} ${busy}`);
  check("Restart anyway is a choice", await by("service-confirm-restart").innerText() === "Restart anyway", await by("service-confirm-restart").innerText().catch(() => "no dialog"));
  await shoot(page, "database-busy");
  await by("service-cancel").click();
  let kept;
  await until(900, async () => { kept = (await admin.call("GET", backups)).value; return kept.configured && !kept.running; });
  check("the backup ends well", kept.last_backup?.status === "succeeded" && kept.snapshots?.length > 0, JSON.stringify(kept).slice(0, 400));
  // And when it is pressed: that backup fails, and the next one is made.
  await admin.call("POST", backups, {});
  const anyway = await admin.call("POST", `${api}/database/restart`, { even_if_busy: true });
  check("with Restart anyway they are", anyway.status === 200 && unit("mariadb").pid !== maria.pid && await until(60, answers), `${anyway.status} ${JSON.stringify(anyway.value).slice(0, 200)}`);
  await until(900, async () => { kept = (await admin.call("GET", backups)).value; return kept.configured && !kept.running; });
  check("the backup under it has ended", kept.configured && !kept.running, JSON.stringify(kept.last_backup));
  console.log(`  it ${kept.last_backup?.status}`);
  const next = await admin.call("POST", backups, {});
  await until(900, async () => { kept = (await admin.call("GET", backups)).value; return kept.configured && !kept.running; });
  check("the next backup works", next.status < 300 && kept.last_backup?.status === "succeeded", `${next.status} ${JSON.stringify(kept).slice(0, 400)}`);

  step("8. Who may not, and what is no service");
  for (const [method, path] of [["GET", api], ["GET", `${api}/web/log`], ["POST", `${api}/cron/restart`]]) {
    const answer = await c.page.evaluate(async ([method, path]) => {
      const csrf = (await (await fetch("/api/v1/session")).json()).csrf_token ?? "";
      const r = await fetch(path, { method, headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf }, ...(method === "POST" ? { body: "{}" } : {}) });
      return r.status;
    }, [method, path]);
    check(`a customer gets 403 for ${method} ${path}`, answer === 403, String(answer));
  }
  await c.page.goto(`${base}/server/logs`);
  await sleep(3000);
  check("and has no Logs page", await c.page.getByTestId("server-logs").count() === 0);
  const token = new Client((await admin.call("POST", "/api/v1/session/tokens", { name: "Proof", expires_in_days: 30 })).value.token);
  check("an API token works for websites", (await token.call("GET", "/api/v1/websites/sites")).status === 200);
  const byToken = [(await token.call("GET", api)).status, (await token.call("GET", `${api}/web/log`)).status, (await token.call("POST", `${api}/cron/restart`, {})).status];
  check("and not for services or logs", byToken.every((status) => status === 403), byToken.join());
  check("no request without the page's token restarts", (await admin.call("POST", `${api}/cron/restart`, {}, "")).status === 403);
  const cron = unit("crond");
  const refused = [];
  for (const [path, body] of [["ssh/restart", {}], ["panel/restart", {}], ["sshd.service/restart", {}], ["cron%3Breboot/restart", {}], ["cron/restart", { unit: "sshd" }], ["cron/restart", { even_if_busy: "yes" }]]) refused.push((await admin.call("POST", `${api}/${path}`, body)).status);
  check("SSH, a unit's name, a command and an unknown field are refused", refused.every((status) => status >= 400 && status < 500) && unit("crond").pid === cron.pid, refused.join());
  check("the log of a path is none", (await admin.call("GET", `${api}/..%2F..%2Fetc%2Fshadow/log`)).status >= 400);

  step("9. After the Panel helper starts again");
  const before = (await admin.call("GET", api)).value.recent;
  inGuest("panel");
  const again = (await admin.call("GET", api)).value;
  check("the restarts are still remembered", JSON.stringify(again.recent) === JSON.stringify(before) && before.length > 0, JSON.stringify(again).slice(0, 300));
  check("no page reports a script error", errors.length === 0, errors.join(" | "));
} catch (error) {
  check("the run finished", false, String(error?.stack ?? error).slice(0, 600));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`), mask: [page.getByTestId("customer-setup-secret")] }).catch(() => {});
} finally {
  await browser.close();
  inGuest("finish");
  for (let n = 0; site && n < 20; n++) {
    const at = (await admin.call("GET", "/api/v1/websites/sites")).value.sites?.find((s) => s.account_id === site.account_id);
    // The proof turned DNS hosting on, and a hosted zone keeps the website.
    const zone = at && (await admin.call("GET", `/api/v1/websites/sites/${at.account_id}/dns`)).value;
    if (zone?.hosted) {
      const off = await admin.call("POST", `/api/v1/websites/sites/${at.account_id}/dns/disable`, { expected_revision: at.revision, expected_serial: zone.serial });
      if (off.status < 300) continue;
      console.log(`  turning DNS hosting off answered HTTP ${off.status} ${JSON.stringify(off.value).slice(0, 200)}`);
    }
    const gone = at ? await admin.call("POST", `/api/v1/websites/sites/${at.account_id}/delete`, { confirm_domain: at.domain, expected_revision: at.revision }) : { status: 0 };
    if (gone.status >= 200 && gone.status < 300) { check("the proof's website is deleted", true); break; }
    if (n === 19) check("the proof's website is deleted", false, `${gone.status} ${JSON.stringify(gone.value).slice(0, 200)}`);
    await sleep(3000);
  }
}
console.log(failed ? `\n${failed} check(s) FAILED` : "\nall checks passed");
process.exit(failed ? 1 : 0);
