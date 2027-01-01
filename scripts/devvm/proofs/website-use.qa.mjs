// CPU and memory use of a website, run by `proof.sh website-use` against a
// panel in the dev VM that runs as sifpanel with the real broker: two PHP
// websites, pages that burn CPU and hold memory, and what the panel says
// about them to an admin and to the website's customer. It prints no key,
// link, password, code or token.
//   node website-use.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
import { execFile, execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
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

const get = (page, path) => page.evaluate(async (path) => { const r = await fetch(path); return { status: r.status, value: await r.json().catch(() => ({})) }; }, path);
// Pages the websites serve. Each ends by itself.
const pages = {
  "burn.php": "<?php set_time_limit(290); $end = microtime(true) + 265; while (microtime(true) < $end) { md5(random_bytes(64)); } echo 'done';",
  "hold.php": "<?php ini_set('memory_limit', '512M'); $held = str_repeat('a', 150 << 20); sleep(200); echo strlen($held);",
  "fill.php": "<?php ini_set('memory_limit', '2G'); $held = []; for ($i = 0; $i < 64; $i++) { $held[] = str_repeat('a', 16 << 20); } echo 'kept';",
};
const MiB = 1 << 20;

try {
  step("1. Two websites, one with a customer");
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
  const account = async () => (await admin.call("GET", "/api/v1/accounts")).value.items.find((a) => a.id === site.account_id);
  const before = await account();
  const limited = await admin.call("POST", `/api/v1/accounts/${site.account_id}/plan`, { plan: before.plan, limits: { ...before.limits, cpu_percent: 25, memory_mib: 256 }, expected_revision: before.revision, reason: "website-use proof" });
  check("the website is limited to a quarter of a CPU and 256 MB", limited.status === 200, `${limited.status} ${JSON.stringify(limited.value).slice(0, 200)}`);
  const { uid } = await account();
  for (const [name, content] of Object.entries(pages)) {
    const saved = await admin.call("POST", `/api/v1/websites/sites/${site.account_id}/files/save`, { path: `public_html/${name}`, content, expected_version: "" });
    check(`${name} is saved in the website`, saved.status === 200, `${saved.status} ${JSON.stringify(saved.value).slice(0, 200)}`);
  }
  const made = await admin.call("POST", "/api/v1/session/customers", { username: customer, websites: [site.account_id] });
  check("the admin makes a login for the customer", made.status === 200 && /\/setup#/.test(made.value.setup_link), `${made.status} ${made.value.error ?? ""}`);
  const c = await open("the customer's browser");
  await setUp(c, made.value.setup_link, customer);
  const a = await open("the admin's browser");
  const adminLogin = await signIn(a, root, "/");
  check("the admin signs in in a browser", adminLogin === 200, String(adminLogin));
  // Over HTTP/1.1 with this self-signed certificate Chromium now and then
  // gives up on the page's style sheet: cmd/sifruno/https.go.
  for (const { name, page } of [c, a]) {
    const over = await page.evaluate(() => [...performance.getEntriesByType("navigation"), ...performance.getEntriesByType("resource")].map((e) => e.nextHopProtocol).filter(Boolean));
    check(`${name} gets the panel's page and its files over HTTP/2`, over.length > 20 && over.every((p) => p === "h2"), `${over.length} answers: ${[...new Set(over)].join(", ")}`);
  }

  const use = async (id) => (await admin.call("GET", `/api/v1/websites/sites/${id}/resource-use`)).value;
  // Reads both websites until ok says so, or the time is up.
  const until = async (seconds, ok) => {
    let mine, theirs;
    for (const since = Date.now(); Date.now() - since < seconds * 1000; await sleep(10_000)) {
      [mine, theirs] = [await use(site.account_id), await use(other.account_id)];
      if (ok(mine, theirs)) return { ok: true, mine, theirs };
    }
    return { ok: false, mine, theirs };
  };
  const said = (r) => JSON.stringify({ now: r.mine?.now, other: r.theirs?.now }).slice(0, 300);
  const quiet = (u) => u?.now && typeof u.now.cpu_percent === "number" && u.now.cpu_percent < 5;

  step("2. Before anything runs");
  const idle = await until(180, (m, t) => m.available && quiet(m) && quiet(t));
  check("both websites are read and use next to no CPU", idle.ok, said(idle));
  check("the limits are beside the numbers", idle.mine?.cpu_limit_percent === 25 && idle.mine?.memory_limit_bytes === 256 * MiB, JSON.stringify(idle.mine).slice(0, 200));

  step("3. A page burns CPU");
  inGuest("hit", domain, "burn.php");
  const busy = await until(150, (m, t) => m.now?.cpu_percent >= 15 && m.now.held_back && quiet(t));
  check("CPU use rises to the limit, the panel says it is held back, and the other website stays near zero", busy.ok, said(busy));
  check("it does not go far over the limit", busy.mine?.now?.cpu_percent <= 35, said(busy));
  // An SSH login makes systemd look at user.slice again. OpenLiteSpeed's
  // scope is not a unit systemd knows of, so it might stop the website's
  // slice, or turn its CPU controller off.
  const login = inGuest("login", String(uid));
  console.log(login.trimEnd());
  check("an admin logs in over SSH while PHP is busy", /^ssh_status 0$/m.test(login));
  check("the website's slice keeps its CPU limit across the login", ["before", "during", "after"].every((when) => new RegExp(`^${when}: ActiveState=\\S+ subtree_control=.*\\bcpu\\b.* cpu\\.max=25000 100000$`, "m").test(login)));
  // Two readings further on, so the second covers a whole minute after it.
  const first = (await use(site.account_id)).now?.at;
  const next = await until(90, (m) => m.now && m.now.at !== first);
  const whole = await until(90, (m) => m.now && m.now.at !== next.mine?.now?.at && m.day.held_back_seconds >= 60);
  check("the CPU limit still holds after the login", whole.ok && whole.mine.now.held_back && whole.mine.now.cpu_percent >= 15 && whole.mine.now.cpu_percent <= 35, said(whole));
  const slice = inGuest("slice", String(uid));
  console.log(slice.trimEnd());
  check("sifpanel reads every file the panel needs", (slice.match(/^readable /gm) ?? []).length === 5 && !/^unreadable/m.test(slice));
  check("the kernel has the website's limit", /^cpu\.max 25000 100000$/m.test(slice));
  check("the page's PHP runs in the website's slice", new RegExp(`^process .*php.* in /user\\.slice/user-${uid}\\.slice/`, "m").test(slice));
  await a.page.goto(`${base}/websites/sites/${site.account_id}`);
  const section = a.page.getByTestId("site-resources");
  await shows(a.page, section.getByTestId("resources-event-cpu").first());
  check("the admin's page says the CPU limit was reached, and what to do", /Held back by its CPU limit/.test(await section.innerText()) && /Raise the CPU limit/.test(await section.innerText()) && await section.getByRole("link", { name: "Change limits" }).isVisible());
  await shoot(a.page, "admin-held-back", { part: section });
  await a.page.goto(`${base}/websites`);
  const rows = a.page.getByTestId("website-at-cpu-limit");
  await shows(a.page, rows.first());
  check("the list of websites marks that website and no other", await rows.count() === 1);
  await shoot(a.page, "websites-list");
  await c.page.goto(`${base}/websites/sites/${site.account_id}`);
  const mine = c.page.getByTestId("site-resources");
  await shows(c.page, mine.getByTestId("resources-next").first());
  check("the customer's page says to ask the host", /Ask .+ for a larger plan/.test(await mine.innerText()) && await mine.getByRole("link", { name: "Change limits" }).count() === 0);
  await shoot(c.page, "customer-held-back", { part: mine });
  await mine.getByTestId("resources-week").click();
  await mine.getByTestId("resources-numbers-week").click();
  check("the week has its numbers in a table", await mine.getByTestId("resources-table-week").locator("tbody tr").count() >= 1);
  await shoot(c.page, "customer-week", { part: mine });
  const own = await get(c.page, `/api/v1/websites/sites/${site.account_id}/resource-use`);
  check("the customer reads its own website's use", own.status === 200 && own.value.day.points.length > 0, String(own.status));
  const theirs = await get(c.page, `/api/v1/websites/sites/${other.account_id}/resource-use`);
  const unknown = await get(c.page, `/api/v1/websites/sites/${"f".repeat(32)}/resource-use`);
  check("another website's use is not found, as one that does not exist", theirs.status === 404 && unknown.status === 404 && theirs.value.detail === unknown.value.detail, `${theirs.status} ${unknown.status}`);
  const fallen = await until(300, (m) => quiet(m));
  check("CPU use falls after the page ends", fallen.ok, said(fallen));

  step("4. A page holds memory");
  const low = fallen.mine?.now?.memory_bytes ?? 0;
  inGuest("hit", domain, "hold.php");
  const held = await until(150, (m, t) => m.now?.memory_bytes >= low + 130 * MiB && t.now && t.now.memory_bytes < 100 * MiB);
  check("memory in use rises by what the page holds, and the other website's does not", held.ok, said(held));
  const freed = await until(330, (m) => m.now && m.now.memory_bytes < low + 60 * MiB);
  check("memory in use falls after the page ends", freed.ok, said(freed));

  step("5. A page asks for more memory than the website may have");
  const swap = Number(/^swap_kib (\d+)$/m.exec(slice)?.[1]);
  if (swap === 0) {
    inGuest("hit", domain, "fill.php");
    const killed = await until(150, (m) => m.day.oom_kills > 0 && m.day.server_oom_kills === 0);
    check("the panel counts the process the kernel stopped", killed.ok, said(killed));
    await a.page.goto(`${base}/websites/sites/${site.account_id}`);
    await shows(a.page, section.getByTestId("resources-event-memory").first());
    check("the page says why and what to do", /out of memory/.test(await section.innerText()) && /Raise the .*memory limit/.test(await section.innerText()));
    await shoot(a.page, "admin-out-of-memory", { part: section });
  } else {
    console.log(`SKIP  running out of memory: the server has ${swap} KiB of swap, so the page would swap instead. Not proven by this run.`);
  }

  step("6. A folder in /home that is no website's");
  // What an ordinary "useradd jane" leaves. Everything stops, and the answer
  // says which folder it is.
  const listed = await admin.call("GET", "/api/v1/accounts");
  check("the panel lists the hosting accounts", listed.status === 200 && listed.value.items.some((a) => a.id === site.account_id));
  try {
    inGuest("stray", "add");
    const stopped = await admin.call("GET", "/api/v1/accounts");
    check("the panel names the folder that stops every change", stopped.status === 503 && /\/home\/sifproofstray is not the home of a website/.test(stopped.value.detail), JSON.stringify(stopped.value).slice(0, 300));
    check("the broker's log names it too", /\/home\/sifproofstray is no account's home/.test(inGuest("stray", "log")));
  } finally {
    inGuest("stray", "remove");
  }
  check("once it is gone, everything goes on", (await admin.call("GET", "/api/v1/accounts")).status === 200);

  step('7. The server does not answer, and "Try again" is pressed twice');
  const read = `/api/v1/websites/sites/${site.account_id}`;
  let reads = 0;
  a.page.on("request", (r) => { if (new URL(r.url()).pathname === read) reads++; });
  const problem = a.page.getByTestId("websites-problem"), again = problem.getByRole("button", { name: "Try again", exact: true });
  const busyNow = async () => await again.getAttribute("aria-disabled") === "true" && await again.locator("svg.lucide-loader-circle").count() === 1;
  try {
    inGuest("broker", "pause");
    await a.page.goto(`${base}/websites/sites/${site.account_id}`);
    await problem.waitFor();
    check("the page says it could not read the website, and offers to try again", await again.isEnabled());
    reads = 0;
    await again.click();
    await sleep(1000);
    check("while it tries, the button shows it and keeps the focus", await busyNow() && await again.evaluate((e) => e === document.activeElement));
    await a.page.screenshot({ path: join(outDir, "1440-light-ltr-trying-again.png") });
    await again.click({ force: true }); // where the button is, as an impatient person does
    await sleep(1000);
    check("a second press does not start the read over", reads === 1 && await busyNow(), `${reads} reads`);
    await a.page.waitForFunction((e) => e.getAttribute("aria-disabled") !== "true", await again.elementHandle(), { timeout: 30_000 });
    check("still no answer: the page says so and offers it again", await problem.isVisible() && await again.isEnabled() && reads === 1, `${reads} reads`);
    reads = 0;
    // The way into a slow VM can take as long as the page waits, so the server
    // is told to go on first and the press comes while it is still silent.
    const resumed = new Promise((done) => execFile(guest, ["broker", "resume"], done));
    await again.click();
    await resumed;
  } finally {
    inGuest("broker", "resume");
  }
  const domainHeading = a.page.getByRole("heading", { name: domain }).first();
  await domainHeading.waitFor({ timeout: 30_000 }).catch(() => {});
  check("the server answers again: the page opens without another press", await domainHeading.isVisible() && await problem.count() === 0 && reads === 1, `${reads} reads; the page says: ${(await problem.innerText().catch(() => "nothing")).replaceAll("\n", " ").slice(0, 200)}`);

  step("8. A larger file goes up and comes back");
  // More than the panel lets one HTTP/2 request have under way.
  const file = await c.page.evaluate(async ({ files, size }) => {
    const bytes = new Uint8Array(size);
    for (let i = 0; i < size; i += 65536) crypto.getRandomValues(bytes.subarray(i, i + 65536));
    const sum = async (b) => [...new Uint8Array(await crypto.subtle.digest("SHA-256", b))].join(" ");
    const { csrf_token } = await (await fetch("/api/v1/session")).json();
    performance.clearResourceTimings(); // the browser lists 250 at most, and this tab has been open a while
    const up = await fetch(`${files}/upload?path=public_html/big.bin&overwrite=false`, { method: "POST", headers: { "Content-Type": "application/octet-stream", "X-CSRF-Token": csrf_token }, body: bytes });
    await up.text();
    const back = await fetch(`${files}/download?path=public_html/big.bin`);
    const same = await sum(await back.arrayBuffer()) === await sum(bytes);
    // A request is listed once its answer has been read whole.
    const over = performance.getEntriesByType("resource").filter((e) => /\/files\/(up|down)load/.test(e.name)).map((e) => e.nextHopProtocol);
    return { up: up.status, back: back.status, same, over: over.join(", ") };
  }, { files: `${read}/files`, size: 12 << 20 });
  check("the customer uploads 12 MiB over HTTP/2 and downloads the same bytes", file.up === 200 && file.back === 200 && file.same && file.over === "h2, h2", JSON.stringify(file));

  step("9. Disk and traffic by day and by month");
  // The website serves that file, and the panel asks for every website's use
  // every 15 minutes. Both websites were made while it was recording, so all
  // they sent is counted.
  inGuest("hit", domain, "big.bin");
  const total = (history) => (history?.days ?? []).reduce((n, day) => n + (day.traffic_bytes ?? 0), 0);
  let mineByDay, theirsByDay;
  for (const end = Date.now() + 20 * 60_000; Date.now() < end; await sleep(20_000)) {
    mineByDay = (await get(c.page, `${read}/usage-history`)).value;
    theirsByDay = (await admin.call("GET", `/api/v1/websites/sites/${other.account_id}/usage-history`)).value;
    if (total(mineByDay) >= 12 * MiB && theirsByDay?.days?.length > 0) break;
  }
  const byDay = JSON.stringify(mineByDay), day = mineByDay?.days?.at(-1);
  check("the customer's own record has the 12 MiB the website sent", total(mineByDay) >= 12 * MiB && total(mineByDay) < 20 * MiB, byDay);
  check("the month has as much as its days, and none of them is partly counted", mineByDay.months.reduce((n, month) => n + month.traffic_bytes, 0) === total(mineByDay) && mineByDay.days.every((one) => !one.part && !one.includes_earlier), byDay);
  check("the day's disk use has the file in it", day?.disk_bytes >= 12 * MiB && mineByDay.months.at(-1).highest_disk_bytes >= day.disk_bytes, byDay);
  check("the other website sent next to nothing", total(theirsByDay) < MiB, JSON.stringify(theirsByDay));
  const notMine = await get(c.page, `/api/v1/websites/sites/${other.account_id}/usage-history`);
  const none = await get(c.page, `/api/v1/websites/sites/${"f".repeat(32)}/usage-history`);
  check("another website's record is not found, as one that does not exist", notMine.status === 404 && none.status === 404 && notMine.value.detail === none.value.detail, `${notMine.status} ${none.status}`);
  for (const [who, page] of [["customer", c.page], ["admin", a.page]]) {
    await page.goto(`${base}/websites/sites/${site.account_id}#disk-traffic`);
    // The page has been open since before that reading, and a move within it
    // reads nothing again: Refresh does.
    await page.getByRole("button", { name: "Refresh", exact: true }).first().click();
    const record = page.getByTestId("usage-history");
    await shows(page, record.getByTestId("usage-history-words-traffic-days"));
    await record.getByTestId("usage-history-numbers-days").click();
    check(`the ${who}'s page shows the sum and a row for each day`, / in all/.test(await record.getByTestId("usage-history-words-traffic-days").innerText()) && await record.getByTestId("usage-history-table-days").locator("tbody tr").count() === mineByDay.days.length, await record.innerText());
    await shoot(page, `${who}-disk-traffic`, { part: record });
  }

  check("no page reports a script error", errors.length === 0, errors.join(" | "));
} catch (error) {
  check("the run finished", false, String(error?.stack ?? error).slice(0, 600));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`), mask: [page.getByTestId("customer-setup-secret")] }).catch(() => {});
} finally {
  await browser.close();
}
console.log(failed ? `\n${failed} check(s) FAILED` : "\nall checks passed");
process.exit(failed ? 1 : 0);
