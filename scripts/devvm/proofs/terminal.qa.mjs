// A terminal on a website, run by `proof.sh terminal` against a panel in the
// dev VM that runs as sifpanel with the real broker: an admin turns terminals
// on, opens one on a website and works in it; the server is asked who runs in
// it, where and with what rights; everybody else is refused; a word typed in
// it is looked for everywhere; and each way it ends leaves nothing running.
// It prints no key, link, password, code or token, nor the word it typed.
// It takes 40 minutes or more: one terminal is left alone for 15.
//   node terminal.qa.mjs <origin> <key-file> <out-dir> <make:DOMAIN> [chrome-executable] [https-origin] <guest>
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, makeSite, chrome, httpsOrigin, guest] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const base = httpsOrigin || origin;
const stamp = Date.now().toString(36).slice(-4);
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const step = (title) => console.log(`\n## ${title}`);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const errors = [];
// While the proof itself does what the Content-Security-Policy refuses.
let probing = false;
const secretWords = [];
const unsaid = (text) => secretWords.reduce((out, word) => word ? out.replaceAll(word, "[secret]") : out, text);
const inGuest = (...args) => execFileSync(guest, args, { encoding: "utf8" });
// What guest scripts say with PASS and FAIL counts here too.
const guestChecks = (out) => { console.log(out.trimEnd()); failed += (out.match(/^FAIL /gm) ?? []).length; return out; };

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

// ---- The panel without a browser, over plain HTTP on the server's own address ---

class Client {
  constructor(token = "") { this.token = token; this.cookie = ""; this.csrf = ""; }
  headers() {
    return { "Content-Type": "application/json", ...(this.token ? { Authorization: `Bearer ${this.token}` } : { Origin: origin, ...(this.cookie ? { Cookie: this.cookie, "X-CSRF-Token": this.csrf } : {}) }) };
  }
  async call(method, path, body) {
    const response = await fetch(origin + path, { method, headers: this.headers(), body: method === "GET" ? undefined : JSON.stringify(body ?? {}), signal: AbortSignal.timeout(180_000) });
    const cookie = response.headers.get("set-cookie");
    if (cookie) this.cookie = cookie.split(";")[0];
    const value = await response.json().catch(() => ({}));
    if (value?.csrf_token) this.csrf = value.csrf_token;
    return { status: response.status, value };
  }
}
// A terminal opened and read by this script, as the page does it.
async function terminalByAPI(client, terminals) {
  const opened = await client.call("POST", terminals, { columns: 100, rows: 30 });
  if (opened.status !== 200) return { status: opened.status, value: opened.value };
  const path = `${terminals}/${opened.value.id}`;
  const answer = await fetch(`${origin}${path}/output`, { headers: client.headers() });
  const seen = { text: "", over: false };
  const reading = (async () => {
    let rest = Buffer.alloc(0);
    for await (const chunk of answer.body) {
      rest = Buffer.concat([rest, chunk]);
      while (rest.length >= 3 && rest.length >= 3 + rest.readUInt16BE(1)) {
        const end = 3 + rest.readUInt16BE(1);
        if (rest[0] === 3) seen.text += rest.toString("latin1", 3, end);
        rest = rest.subarray(end);
      }
    }
  })().catch(() => {}).finally(() => { seen.over = true; });
  let sequence = 0;
  const until = async (ok, ms) => { for (const since = Date.now(); Date.now() - since < ms; await sleep(200)) if (ok()) return true; return false; };
  return {
    status: opened.status, path, seen,
    type: (text) => client.call("POST", `${path}/input`, { sequence: ++sequence, data: Buffer.from(text).toString("base64"), columns: 0, rows: 0 }),
    shows: (wanted, ms = 120_000) => until(() => wanted.test(seen.text), ms),
    close: async () => { const closed = await client.call("POST", `${path}/close`); await until(() => seen.over, 60_000); await reading; return closed.status; },
  };
}

// ---- Browsers -------------------------------------------------------------------

const host = httpsOrigin ? new URL(httpsOrigin).hostname : "";
const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}), args: ["--no-proxy-server", ...(host ? [`--host-resolver-rules=MAP ${host} 127.0.0.1`] : [])] });
async function open(name, viewport = { width: 1440, height: 900 }) {
  const context = await browser.newContext({ viewport, ignoreHTTPSErrors: Boolean(httpsOrigin), permissions: ["clipboard-read", "clipboard-write"] });
  // What the page's Content-Security-Policy refused.
  await context.addInitScript(() => { window.refusals = []; document.addEventListener("securitypolicyviolation", (e) => window.refusals.push(`${e.violatedDirective} ${e.sourceFile}`)); });
  const page = await context.newPage();
  page.setDefaultTimeout(180_000);
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429|503)\b/.test(m.text()) && !(probing && /Content Security Policy/.test(m.text()))) errors.push(`${name}: ${m.text()}`); });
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
async function setUp({ page }, link, name, ready = "customer-setup-welcome") {
  await page.goto("about:blank");
  await page.goto(`${base}/setup#${link.split("#")[1]}`);
  const secret = (await page.getByTestId("customer-setup-secret").textContent()).replace(/\s+/g, "");
  secretWords.push(secret);
  const login = { name, password: newPassword(), secret };
  await page.getByLabel("Password", { exact: true }).fill(login.password);
  await page.getByTestId("customer-setup-code").fill(await code(secret));
  await page.getByTestId("customer-setup-submit").click();
  await page.getByTestId(ready).waitFor();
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
    // The page gives the server 10 seconds again.
    await part.waitFor({ timeout: 12_000 }).catch(() => {});
  }
  await part.waitFor();
}
// Light and dark, left to right and right to left, at a desktop's and a
// phone's width: nothing runs out at the side.
async function shoot(page, name, part) {
  const wide = [];
  for (const [width, height] of [[1440, 900], [390, 844]]) for (const theme of ["light", "dark"]) for (const dir of ["ltr", "rtl"]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(([dark, dir]) => { document.documentElement.classList.toggle("dark", dark); document.documentElement.dir = dir; }, [theme === "dark", dir]);
    if (part) await page.getByTestId(part).first().scrollIntoViewIfNeeded();
    await page.waitForTimeout(500);
    const label = `${width}-${theme}-${dir}-${name}`;
    if (await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('[role="dialog"]')].some((e) => e.scrollWidth > e.clientWidth + 1))) wide.push(label);
    if ((theme === "light") === (dir === "ltr")) await page.screenshot({ path: join(outDir, `${label}.png`) });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  check(`${name}: nothing runs out at the side at 1440 and 390 px, light and dark, both directions`, wide.length === 0, wide.join(", "));
}
// A call as the page itself makes one, with its session.
const send = (page, method, path, body) => page.evaluate(async ([method, path, body]) => {
  const session = await (await fetch("/api/v1/session")).json();
  const r = await fetch(path, { method, signal: AbortSignal.timeout(120_000), headers: { "Content-Type": "application/json", "X-CSRF-Token": session.csrf_token ?? "" }, body: method === "GET" ? undefined : JSON.stringify(body ?? {}) });
  // An output that is not refused goes on; its first bytes are enough.
  if (r.ok && r.headers.get("content-type") === "application/octet-stream") { await r.body.cancel(); return { status: r.status, value: {} }; }
  return { status: r.status, value: await r.json().catch(() => ({})) };
}, [method, path, body]);

// ---- The terminal on the page --------------------------------------------------

const screen = (page) => page.evaluate(() => [...document.querySelectorAll(".xterm-rows > div")].map((r) => r.textContent.replace(/\u00a0/g, " ").trimEnd()).join("\n"));
async function sees(page, wanted, ms = 120_000) {
  for (const since = Date.now(); Date.now() - since < ms; await sleep(100)) if (wanted.test(await screen(page))) return true;
  console.log(unsaid((await screen(page)).split("\n").filter(Boolean).slice(-8).map((line) => `  | ${line}`).join("\n")));
  return false;
}
async function openTerminal(page, address) {
  if (address) await page.goto(address);
  await shows(page, "site-terminal-open");
  await page.getByTestId("site-terminal-open").click();
  await page.locator('[data-testid="terminal"][data-phase="open"]').waitFor();
  return sees(page, /\$ *$/m);
}
// Types a command and answers what it printed. The mark after it is a sum, so
// that the line as it was typed does not hold it.
let marks = 0;
async function say(page, command, ms = 120_000) {
  const n = ++marks;
  await page.keyboard.type(`clear; { ${command}; } 2>&1; echo mark$((1000+${n}))\n`);
  await sees(page, new RegExp(`^mark${1000 + n}$`, "m"), ms);
  return (await screen(page)).split(`\nmark${1000 + n}`)[0].trim();
}
const why = async (page) => { await page.getByTestId("site-terminal-ended-why").waitFor(); return (await page.getByTestId("site-terminal-ended-why").innerText()).trim(); };
// Things that would go on by themselves: a job in the background, and one
// that left the shell's session.
const goOn = "sleep 86399 & setsid nohup sleep 86398 >/dev/null 2>&1 & sleep 1; echo \"$(pgrep -c -u \"$(id -u)\" -x sleep) go on\"";
const nothing = /^scopes 0 sleep 0$/m;
// Whether a killed broker left something that goes on by itself. Only then does
// "nothing is left" with the next broker say what that one did.
const leftByKilled = (out) => /^before: scopes 1 sleep 2$/m.test(out) && /^without a broker: scopes [1-9]\d* sleep [1-9]\d*$/m.test(out);

try {
  step("1. Two websites, a customer, a reseller and two admins");
  const started = inGuest("start");
  console.log(started.trimEnd());
  check("no terminal is left from another run", /^leftovers: 0$/m.test(started));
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
  const account = async (id) => (await admin.call("GET", "/api/v1/accounts")).value.items.find((a) => a.id === id);
  const before = await account(site.account_id);
  // Few processes and half a CPU, for the fork bomb: the VM is slow.
  const limited = await admin.call("POST", `/api/v1/accounts/${site.account_id}/plan`, { plan: before.plan, limits: { ...before.limits, processes: 40, cpu_percent: 50 }, expected_revision: before.revision, reason: "terminal proof" });
  check("the website may run 40 processes and use half a CPU", limited.status === 200, `${limited.status} ${JSON.stringify(limited.value).slice(0, 200)}`);
  const [uid, otherUid] = [String(before.uid), String((await account(other.account_id)).uid)];
  const home = (await account(site.account_id)).home;
  const otherHome = (await account(other.account_id)).home;
  const terminals = `/api/v1/websites/sites/${site.account_id}/terminals`;
  const page = `${base}/websites/sites/${site.account_id}/terminal`;
  const bakery = `bakery${stamp}`, agency = `agency${stamp}`;
  const madeBakery = await admin.call("POST", "/api/v1/session/customers", { username: bakery, websites: [site.account_id] });
  const madeAgency = await admin.call("POST", "/api/v1/session/customers", { username: agency, websites: [other.account_id] });
  const resells = await admin.call("POST", `/api/v1/session/customers/${agency}/reseller`, { customers: 2 });
  check("a customer has the website, and a reseller the other", madeBakery.status === 200 && madeAgency.status === 200 && resells.status === 200, [madeBakery, madeAgency, resells].map((r) => `${r.status} ${r.value.error ?? ""}`).join(", "));
  const token = (await admin.call("POST", "/api/v1/session/tokens", { name: "Terminal proof", expires_in_days: 1, scope: "admin" })).value.token;
  secretWords.push(token);
  const a = await open("the admin's browser");
  check("the admin signs in", await signIn(a, root, "/") === 200);
  await turn(root.name);
  const madeSecond = await send(a.page, "POST", "/api/v1/session/admins/noor/add", { current_password: root.password, totp_code: await code(root.secret) });
  check("the admin adds a second one", madeSecond.status === 200, `${madeSecond.status} ${madeSecond.value.error ?? ""}`);
  const [b, r, c, again] = [await open("the second admin's browser"), await open("the reseller's browser"), await open("the customer's browser"), await open("the admin's second sign-in")];
  await setUp(b, madeSecond.value.setup_link, "noor", "signed-in-as");
  await setUp(r, madeAgency.value.setup_link, agency);
  await setUp(c, madeBakery.value.setup_link, bakery);
  const signedInAgain = await signIn(again, root, "/");
  check("the first admin signs in again elsewhere", signedInAgain === 200, `HTTP ${signedInAgain}`);

  step("2. Off until an admin turns it on");
  await a.page.goto(page);
  await shows(a.page, "site-terminal-off");
  check("the tab says that terminals are off and has no button to open one", await a.page.getByTestId("site-terminal-open").count() === 0);
  const refusedOff = await admin.call("POST", terminals, { columns: 80, rows: 24 });
  check("the server opens none either", refusedOff.status === 409 && /turned off/.test(JSON.stringify(refusedOff.value)), JSON.stringify(refusedOff).slice(0, 200));
  await shoot(a.page, "off");
  await a.page.getByTestId("site-terminal-settings").click();
  await a.page.getByTestId("terminals-on").click();
  await a.page.getByTestId("terminals-status").filter({ hasText: "Terminals are on" }).waitFor();
  await shoot(a.page, "settings", "terminals");

  step("3. A shell as the website's own user, in its folder");
  check("Open terminal gives a prompt", await openTerminal(a.page, page));
  const openedAt = Date.now();
  const warning = await a.page.getByTestId("site-terminal-warning").innerText();
  check("the page says that the website's programs can see what is typed", /website's own programs can/.test(warning) && /password/.test(warning), warning);
  const who = await say(a.page, "id; pwd; echo \"$HOME $USER $TERM $(umask)\"");
  console.log(who.split("\n").map((line) => `  | ${line}`).join("\n"));
  check("id says the website's user and its one group", new RegExp(`^uid=${uid}\\(${site.username}\\) gid=${uid}\\([^)]*\\) groups=${uid}\\([^)]*\\)( context=\\S+)?$`, "m").test(who));
  check("it starts in public_html, with the website's home", who.includes(`\n${home}/public_html\n`) && who.includes(`${home} ${site.username} xterm-256color 0022`));
  const php = await say(a.page, "command -v php; php -v | head -n 1");
  check("php is the website's own version", /\/lsphp83\/bin\/php\nPHP 8\.3\./.test(php), php);
  if (/^wp yes$/m.test(started)) check("wp answers", /^WP-CLI \d/m.test(await say(a.page, "wp --version")));
  else console.log("  WP-CLI is not on this server, so wp was not tried.");
  await say(a.page, "printf '\\e[31mred\\e[0m \\e[1mbold\\e[0m \\e[38;5;208mc256\\e[0m \\e[38;2;10;200;90mtrue\\e[0m \\e[48;2;120;0;60mback\\e[0m\\n'");
  const looks = await a.page.evaluate(() => { const plain = getComputedStyle(document.querySelector(".xterm-rows")).color; const o = { plain }; for (const s of document.querySelectorAll(".xterm-rows span")) { const c = getComputedStyle(s); o[s.textContent.trim()] = { color: c.color, back: c.backgroundColor, weight: Number(c.fontWeight) }; } return o; });
  check("16, 256 and true colours, a background and bold show", ["red", "c256", "true"].every((t) => looks[t] && looks[t].color !== looks.plain) && new Set(["red", "c256", "true"].map((t) => looks[t]?.color)).size === 3 && looks.back?.back === "rgb(120, 0, 60)" && looks.bold?.weight >= 600, JSON.stringify(looks).slice(0, 300));
  const size = async () => { const said = (await say(a.page, "stty size")).split(" ").map(Number); return { rows: said[0], columns: said[1], drawn: await a.page.locator(".xterm-rows > div").count() }; };
  const wide = await size();
  await a.page.setViewportSize({ width: 900, height: 900 });
  await sleep(2000);
  const narrow = await size();
  await a.page.setViewportSize({ width: 1440, height: 900 });
  await sleep(2000);
  const back = await size();
  check("the shell follows the size of the page, smaller and larger", wide.rows === wide.drawn && narrow.columns < wide.columns && narrow.columns > 20 && back.columns === wide.columns, JSON.stringify([wide, narrow, back]));
  // As it ends, such a program throws away what was typed ahead.
  const quits = async () => { await a.page.keyboard.type("q"); return sees(a.page, /\$ *$/m); };
  await a.page.keyboard.type("top\n");
  check("top draws its screen", await sees(a.page, /load average[\s\S]*PID\s+USER/));
  await shoot(a.page, "top", "terminal");
  await quits();
  await a.page.keyboard.type("clear; seq 1 5000 | less\n");
  check("less shows the first page", await sees(a.page, /^1\n2\n3\n/m));
  await a.page.keyboard.type("G");
  check("and the last", await sees(a.page, /^5000$/m));
  await quits();
  await a.page.keyboard.type("clear; sleep 600\n");
  await sleep(3000);
  await a.page.keyboard.press("Control+c");
  await a.page.keyboard.type("echo \"ended with $?\"\n");
  check("Ctrl+C interrupts", await sees(a.page, /^ended with 130$/m));
  const flood = Date.now();
  await a.page.keyboard.type("clear; head -c 3932160 /dev/zero | base64; echo all$((5+0))\n");
  check("5 MB of output arrive", await sees(a.page, /^all5$/m, 15 * 60_000));
  console.log(`  in ${Math.round((Date.now() - flood) / 1000)} s`);
  await a.page.evaluate(() => navigator.clipboard.writeText("echo pasted-$((6*7))"));
  await a.page.getByTestId("terminal-paste").click();
  await sees(a.page, /echo pasted-/);
  await a.page.keyboard.press("Enter");
  check("Paste pastes", await sees(a.page, /^pasted-42$/m));
  // A copied text that ends the paste in its middle, for a shell that is told
  // where a paste begins and ends, as this one is. It is told so at its prompt
  // only, not while clear runs.
  await a.page.keyboard.type("clear\n");
  await sees(a.page, /^[^\n]*\$\s*$/);
  await a.page.evaluate(() => navigator.clipboard.writeText("echo one\x1b[201~\necho escaped-$((6*7))\n"));
  await a.page.getByTestId("terminal-paste").click();
  const whole = await sees(a.page, /echo one\[201~\s+echo escaped-/);
  await sleep(3000);
  check("a copied text cannot end its own paste and run what follows", whole && !/^escaped-42$/m.test(await screen(a.page)));
  await a.page.keyboard.press("Control+c");
  // A program that reads nothing, and more than the kernel keeps for it.
  await a.page.keyboard.type("clear; sleep 600\n");
  await sleep(3000);
  await a.page.evaluate(() => navigator.clipboard.writeText(Array.from({ length: 2000 }, (_, n) => `echo ran-$((${n}+0)) a line of a long paste\n`).join("")));
  await a.page.getByTestId("terminal-paste").click();
  const told = await a.page.getByTestId("terminal-note").filter({ hasText: "took nothing for 5 seconds" }).waitFor().then(() => true, () => false);
  await shoot(a.page, "dropped", "terminal-note");
  await a.page.keyboard.press("Control+c");
  await a.page.keyboard.type("echo \"went on $((40+2))\"\n");
  const wentOn = await sees(a.page, /^went on 42$/m);
  check("a paste that the program does not take is dropped, and the page says so", told);
  check("Ctrl+C still reaches the program, and no line of that paste ran", wentOn && !/^ran-\d/m.test(await screen(a.page)));
  probing = true;
  const refusals = await a.page.evaluate(async () => {
    const real = [...window.refusals], styles = document.querySelectorAll("style").length;
    const probe = document.head.appendChild(document.createElement("style"));
    probe.textContent = "body{}";
    await new Promise((r) => setTimeout(r, 500));
    probe.remove();
    return { real, styles, seen: window.refusals.length - real.length };
  });
  probing = false;
  check("the Content-Security-Policy refused nothing, and one that it refuses is seen", refusals.real.length === 0 && refusals.styles === 0 && refusals.seen >= 1, JSON.stringify(refusals).slice(0, 300));
  await shoot(a.page, "open", "terminal");

  step("4. Where it runs, and what is closed to it");
  check("two things that would go on by themselves are started", /^2 go on$/m.test(await say(a.page, goOn)));
  const running = inGuest("look", uid);
  console.log(running.trimEnd());
  const processes = running.split("\n").filter((line) => line.startsWith("process "));
  check("the shell and what it started are the website's user, in one scope of the website's slice, with no new privileges and no capability",
    /^scopes 1$/m.test(running) && processes.length >= 3 && processes.some((line) => line.startsWith("process bash ")) && processes.filter((line) => line.startsWith("process sleep ")).length === 2
    && processes.every((line) => new RegExp(`^process \\S+ uid ${uid},${uid},${uid} gid ${uid},${uid},${uid} groups \\[\\] NoNewPrivs 1 capabilities none in /user\\.slice/user-${uid}\\.slice/sifruno-terminal-${uid}-[0-9a-f]{16}\\.scope$`).test(line)));
  const files = inGuest("files", uid).trim().split("\n");
  check("the shell holds its terminal open and nothing of the broker's", files.length >= 3 && files.every((line) => /^bash \d+ \/dev\/(pts\/\d+|tty)$/.test(line)), files.join(", "));
  const limits = inGuest("limits", uid);
  console.log(limits.trimEnd());
  check("the website's limits hold for it", /^website pids\.max 40 .* cpu\.max 50000 100000$/m.test(limits) && /^terminal pids\.max 40 /m.test(limits));
  const folder = inGuest("folder").trim();
  const closed = [`${otherHome}/public_html`, `${folder}/state/operator/access.key`, "/var/lib/sifruno-broker/hostaccounts.db", "/etc/shadow"];
  const socket = "/run/sifruno-broker/control.sock";
  const there = inGuest("there", ...closed, socket);
  check("the places that must be closed are there", closed.concat(socket).every((path) => there.includes(`there ${path}\n`)), there);
  // Opened and closed again: nothing of them would show if one were open.
  for (const path of closed) check(`closed to it: ${path.replace(folder, "PANEL")}`, /Permission denied/.test(await say(a.page, `[ -d ${path} ] && ls ${path} >/dev/null || : < ${path}`)));
  check("closed to it: the broker's socket", /^refused 13$/m.test(await say(a.page, `php -r '$s = @stream_socket_client("unix://${socket}", $n, $e, 5); echo $s ? "open" : "refused $n", "\\n";'`)));
  const raise = await say(a.page, "sudo -n id -u; echo \"sudo $?\"; su -c 'id -u' </dev/null; echo \"su $?\"");
  check("sudo and su give it nothing", /^sudo [1-9]\d*$/m.test(raise) && /^su [1-9]\d*$/m.test(raise) && !/^0$/m.test(raise), raise);
  const same = inGuest("same-user", uid);
  console.log(same.trimEnd());
  check("as the page says, another program of the website can open the terminal; another user cannot", /^the website's user opens it$/m.test(same) && /^another user is refused$/m.test(same) && new RegExp(`^terminal ${uid} 600$`, "m").test(same));

  step("5. Everybody else");
  check("on the server's own address, over plain HTTP, a second one opens on the website", await (async () => {
    const plain = await terminalByAPI(admin, terminals);
    if (plain.status !== 200) return false;
    await plain.type("echo \"plain $(id -u)\"\r");
    const ok = await plain.shows(new RegExp(`plain ${uid}\\r`));
    const third = await admin.call("POST", terminals, { columns: 80, rows: 24 });
    check("a third is refused, and why", third.status === 409 && /at most 2 for one website/.test(JSON.stringify(third.value)), JSON.stringify(third).slice(0, 200));
    return await plain.close() === 204 && ok;
  })());
  // One terminal of this admin's, on the other website, is left alone from
  // here on, for the end of the proof.
  const alone = await open("the one left alone");
  check("the admin signs in a third time and opens one on the other website", await signIn(alone, root, "/") === 200 && await openTerminal(alone.page, `${base}/websites/sites/${other.account_id}/terminal`));
  // Its own clock says when, whatever this script does meanwhile.
  await alone.page.evaluate(() => {
    const parts = ["terminal-quiet", "site-terminal-ended"];
    window.seen = { from: Date.now() };
    new MutationObserver(() => { for (const id of parts) if (!window.seen[id] && document.querySelector(`[data-testid="${id}"]`)) window.seen[id] = Date.now(); }).observe(document.body, { subtree: true, childList: true });
  });
  const pictured = alone.page.getByTestId("terminal-quiet").waitFor({ timeout: 20 * 60_000 }).then(() => alone.page.screenshot({ path: join(outDir, "1440-light-ltr-warning.png") })).catch(() => {});
  // The first terminal's own address, from its requests.
  const typed = a.page.waitForRequest((q) => /\/terminals\/[^/]+\/input$/.test(q.url()));
  await a.page.locator(".xterm-helper-textarea").focus();
  await a.page.keyboard.type("clear\n");
  const mine = new URL((await typed).url()).pathname.replace(/\/input$/, "");
  const setting = (await admin.call("GET", "/api/v1/websites/terminals")).value;
  const routes = [
    ["GET", "/api/v1/websites/terminals"], ["POST", "/api/v1/websites/terminals", { on: false, expected_revision: setting.revision }], ["POST", terminals, { columns: 80, rows: 24 }],
    ["GET", `${mine}/output`], ["POST", `${mine}/input`, { sequence: 1, data: Buffer.from("echo not-mine\r").toString("base64"), columns: 0, rows: 0 }], ["POST", `${mine}/close`, {}],
  ];
  const refused = async (name, call, status, error, list = routes) => {
    const said = [];
    for (const route of list) { const answer = await call(...route); said.push(`${answer.status} ${answer.value.error ?? ""}`.trim()); }
    check(`${name}: refused by the server on all ${list.length} routes`, said.every((s) => s === `${status} ${error}`.trim()), said.join(", "));
  };
  const outsiders = [[c, "a customer, on its own website", site], [r, "a reseller", other]];
  for (const [who, name, theirs] of outsiders) {
    await who.page.goto(`${base}/websites/sites/${theirs.account_id}`);
    await shows(who.page, "site-tab-overview");
    check(`${name}: has no Terminal page`, await who.page.getByTestId("site-tab-terminal").count() === 0);
    await refused(name, (...route) => send(who.page, ...route), 403, "customer_not_allowed");
  }
  await refused("an API token with full access", (...route) => new Client(token).call(...route), 403, "token_not_allowed");
  await refused("nobody's session", (...route) => new Client().call(...route), 401, "unauthorized");
  const theirs = routes.slice(3);
  await b.page.goto(page);
  await shows(b.page, "site-terminal-open");
  const notTheirs = async (name, who) => {
    const said = [];
    for (const route of theirs) { const answer = await send(who.page, ...route); said.push(`${answer.status} ${/another sign-in opened it/.test(JSON.stringify(answer.value))}`); }
    check(`${name}: cannot read, type in or end it`, said.every((s) => s === "404 true"), said.join(", "));
  };
  await notTheirs("a second admin's session", b);
  await notTheirs("the same admin, signed in again", again);
  check("the second admin views the panel as the customer", (await send(b.page, "POST", "/api/v1/session/view-as", { username: bakery })).status === 200);
  await refused("an admin who views the panel as a customer", (...route) => send(b.page, ...route), 403, "customer_not_allowed");
  await b.page.goto(`${base}/websites/sites/${site.account_id}`);
  await shows(b.page, "site-tab-overview");
  check("and has no Terminal page meanwhile", await b.page.getByTestId("site-tab-terminal").count() === 0);
  await send(b.page, "POST", "/api/v1/session/view-as/end");
  // The HTTPS listener gives an answer 120 seconds; a terminal's goes on.
  await sleep(Math.max(0, openedAt + 200_000 - Date.now()));
  const still = await say(a.page, "echo \"still $(id -u)\"");
  check(`after ${Math.round((Date.now() - openedAt) / 1000)} s and all of that the terminal is as it was, and nobody typed in it`, still.includes(`still ${uid}`) && !(await screen(a.page)).includes("not-mine"));

  step("6. A word typed in it is kept nowhere");
  // 24 letters: typed, pasted and shown, and typed at a prompt that does not
  // show it. In base64 too, as the page sends it.
  const word = `words${randomBytes(12).toString("hex")}`.slice(0, 24);
  secretWords.push(word);
  await a.page.keyboard.type(`clear; echo ${word}\n`);
  const shown = await sees(a.page, new RegExp(`^${word}$`, "m"));
  await a.page.keyboard.type("clear\n");
  await a.page.evaluate((word) => navigator.clipboard.writeText(word), word);
  await a.page.getByTestId("terminal-paste").click();
  await sees(a.page, new RegExp(`\\$ ${word}`));
  await a.page.keyboard.press("Enter");
  check("the word was typed, pasted and shown", shown && await sees(a.page, new RegExp(`${word}: command not found`)));
  await a.page.keyboard.type("clear; read -rsp 'hidden: ' answer; echo \"took ${#answer}\"\n");
  await sees(a.page, /^hidden:/m);
  await a.page.keyboard.type(`${word}\n`);
  check("and typed at a prompt that does not show it", await sees(a.page, /took 24$/m) && !(await screen(a.page)).includes(word));
  await a.page.keyboard.type("clear\n");

  step("7. A fork bomb stays inside the website's limits");
  await a.page.keyboard.type("clear; bomb() { bomb | bomb & }; bomb\n");
  const bombs = [];
  for (let look = 0; look < 6; look++) { await sleep(5000); bombs.push(inGuest("limits", uid)); }
  console.log(bombs.at(-1).trimEnd());
  const most = Math.max(...bombs.map((out) => Number(/^website .*pids\.current (\d+)/m.exec(out)?.[1] ?? NaN)));
  const stopped = [...bombs.at(-1).matchAll(/ max (\d+)/g)].some(([, n]) => Number(n) > 0);
  check("it never ran more than 40 processes, and the kernel refused it more", most >= 20 && most <= 40 && stopped, `at most ${most}`);
  const [panelAnswers, otherAnswers] = [(await admin.call("GET", "/api/v1/websites/sites")).status, inGuest("page", other.domain).trim()];
  check("the panel and the other website answer meanwhile", panelAnswers === 200 && otherAnswers === "200", `${panelAnswers} ${otherAnswers}`);
  await a.page.getByTestId("terminal-end").click();
  check("End terminal ends it", await why(a.page) === "You ended it, and everything that ran in it.");
  const leaves = (name, who = uid) => { const out = inGuest("left", who); check(`${name}: nothing is left running`, nothing.test(out), out.trim()); };
  leaves("after the bomb");
  await shoot(a.page, "ended", "site-terminal-ended");

  step("8. Each way it ends");
  // Without two things that would go on, "nothing is left" would say nothing.
  const starts = async (page, address) => { const ok = await openTerminal(page, address) && /^2 go on$/m.test(await say(page, goOn)); if (!ok) check("a terminal opens, and two things that would go on are started in it", false); return ok; };
  check("Open again opens another", await starts(a.page));
  await a.page.keyboard.type("exit 3\n");
  check("the shell's own end says so", await why(a.page) === "The shell ended with exit status 3.");
  leaves("after exit");

  await starts(a.page);
  await a.page.keyboard.type("sleep 600\n");
  const change = async (state) => { const at = Date.now(); const { revision } = await account(site.account_id); return { ...await admin.call("POST", `/api/v1/websites/sites/${site.account_id}/state`, { state, expected_revision: revision }), seconds: Math.round((Date.now() - at) / 1000) }; };
  const suspended = await change("suspended");
  check(`the website is suspended with a terminal open, in ${suspended.seconds} s`, suspended.status === 200, `${suspended.status} ${JSON.stringify(suspended.value).slice(0, 200)}`);
  check("the page says that it ended with the suspend", await why(a.page) === "The website was suspended, which ends everything that runs on it.");
  leaves("after the suspend");
  const whileSuspended = await admin.call("POST", terminals, { columns: 80, rows: 24 });
  check("a suspended website gets none", whileSuspended.status === 409 && /suspended/.test(JSON.stringify(whileSuspended.value)), JSON.stringify(whileSuspended).slice(0, 200));
  await a.page.goto(page);
  await shows(a.page, "site-terminal-suspended");
  check("the tab says so and its button is off", await a.page.getByTestId("site-terminal-open").isDisabled());
  check("the website is resumed", (await change("active")).status === 200);

  check("another opens on the resumed website", await starts(a.page, page));
  await a.page.getByTestId("site-tab-overview").click();
  await a.page.getByTestId("site-terminal").waitFor({ state: "detached" });
  leaves("after going to another tab of the website");
  const extra = await a.context.newPage();
  extra.setDefaultTimeout(180_000);
  await starts(extra, page);
  await extra.close();
  leaves("after closing the page");

  await starts(again.page, page);
  const elsewhere = await again.context.newPage();
  await elsewhere.goto(`${base}/account`);
  const out = await send(elsewhere, "POST", "/api/v1/session/logout");
  check("signing out in another tab ends it, and the page says so", out.status < 300 && await why(again.page) === "The sign-in that opened it has ended.", String(out.status));
  leaves("after signing out");

  console.log("  waiting for the one left alone");
  await alone.page.getByTestId("site-terminal-ended-why").waitFor({ timeout: 20 * 60_000 });
  const words = await why(alone.page);
  const seen = await alone.page.evaluate(() => window.seen);
  const [warned, idle] = [seen["terminal-quiet"], seen["site-terminal-ended"]].map((at) => Math.round((at - seen.from) / 1000));
  await pictured;
  check(`the one left alone was warned after ${warned} s and ended after ${idle} s`, words === "No key was pressed in it for 15 minutes." && warned >= 810 && warned <= 870 && idle >= 870 && idle <= 930, words);
  leaves("after 15 minutes without a key", otherUid);

  await starts(a.page, page);
  await starts(b.page, `${base}/websites/sites/${other.account_id}/terminal`);
  const settings = await b.context.newPage();
  settings.setDefaultTimeout(180_000);
  await settings.goto(`${base}/settings`);
  await shows(settings, "terminals-on");
  await settings.getByTestId("terminals-on").click();
  await settings.getByTestId("terminals-status").filter({ hasText: "Terminals are off" }).waitFor();
  check("turning them off ends both admins' terminals, and says so", await why(a.page) === "An admin turned terminals off in Settings." && await why(b.page) === "An admin turned terminals off in Settings.");
  leaves("after the switch");
  leaves("after the switch, on the other website", otherUid);
  await settings.getByTestId("terminals-on").click();
  await settings.getByTestId("terminals-status").filter({ hasText: "Terminals are on" }).waitFor();
  await settings.close();

  await starts(b.page, `${base}/websites/sites/${other.account_id}/terminal`);
  const at = Date.now();
  const deleted = await admin.call("POST", `/api/v1/websites/sites/${other.account_id}/delete`, { expected_revision: (await account(other.account_id)).revision, confirm_domain: other.domain });
  check(`the other website is deleted with a terminal open, in ${Math.round((Date.now() - at) / 1000)} s`, deleted.status === 200, `${deleted.status} ${JSON.stringify(deleted.value).slice(0, 200)}`);
  check("the page says that it ended with the website", await why(b.page) === "The website was deleted.");
  leaves("after the delete", otherUid);

  await starts(a.page, page);
  const stopping = inGuest("broker", "stop", uid);
  console.log(stopping.trimEnd());
  check("a broker that is told to stop ends its terminals itself", /^before: scopes 1 sleep 2$/m.test(stopping) && /^without a broker: scopes 0 sleep 0$/m.test(stopping));
  check("the page says so", await why(a.page) === "The Panel helper on this server restarted.");
  check("with the next broker one opens again", await starts(a.page));
  const killed = inGuest("broker", "kill", uid);
  console.log(killed.trimEnd());
  check("a killed broker leaves what goes on by itself", leftByKilled(killed), "nothing was left while no broker ran, so this run does not show that the next one ends it");
  check("the next broker ends that", leftByKilled(killed) && /^with the next: scopes 0 sleep 0$/m.test(killed));
  check("the page says that the broker was lost", await why(a.page) === "The panel lost its connection to the Panel helper on this server.");

  step("9. What is kept");
  const kept = (await send(a.page, "GET", "/api/v1/activity?limit=200")).value.items ?? [];
  const mineOnly = (operation) => kept.filter((entry) => entry.operation === operation && entry.ids?.account_id === site.account_id);
  const opens = mineOnly("open-website-terminal").filter((entry) => entry.status === 200), ends = mineOnly("close-website-terminal");
  const total = (entries) => entries.reduce((n, entry) => n + (entry.count || 1), 0);
  const variants = new Set(kept.filter((entry) => entry.operation === "close-website-terminal").map((entry) => entry.variant));
  console.log(`  ${total(opens)} opened on the website, ${total(ends)} ended: ${[...variants].sort().join(", ")}`);
  check("Activity has each opening on the website and one end for each", total(opens) >= 10 && total(opens) === total(ends), `${total(opens)} and ${total(ends)}`);
  check("with the admin's name", opens.some((entry) => entry.admin === "admin") && opens.every((entry) => entry.admin === "admin" || entry.access_key) && kept.some((entry) => entry.operation === "open-website-terminal" && entry.admin === "noor"));
  const wanted = ["closed", "deleted", "exited", "idle", "left", "lost", "signed-out", "stopping", "suspended", "switched-off"];
  check("and why each ended", wanted.every((variant) => variants.has(variant)), wanted.filter((variant) => !variants.has(variant)).join(", "));
  check("typing is no entry", kept.length > 0 && !kept.some((entry) => entry.operation === "type-in-website-terminal"));
  await a.page.goto(`${base}/activity`);
  await a.page.getByTestId("activity-entry").first().waitFor();
  check("the Activity page says it in words", /Opened a terminal on a website/.test(await a.page.locator("main").innerText()));
  await shoot(a.page, "activity");
  const places = guestChecks(execFileSync(guest, ["secret", uid], { encoding: "utf8", input: `${word}\n${Buffer.from(word).toString("base64")}\n` }));
  check("no history file and no memory image was left", /^history files: 0$/m.test(places) && /^memory images: 0$/m.test(places));
  check("no error in any browser", errors.length === 0, unsaid(errors.slice(0, 5).join(" | ")));

  // Last, as every page loses its answer.
  await starts(a.page, page);
  console.log(`  ${inGuest("restart").trim()}`);
  leaves("after the panel was restarted");
} catch (error) {
  check("the run finished", false, unsaid(String(error?.stack ?? error)).slice(0, 600));
  for (const [n, context] of browser.contexts().entries()) for (const page of context.pages()) await page.screenshot({ path: join(outDir, `stopped-${n}.png`), mask: [page.getByTestId("customer-setup-secret"), page.getByTestId("terminal-screen")] }).catch(() => {});
} finally {
  await browser.close();
  inGuest("finish");
}
console.log(failed ? `\n${failed} check(s) FAILED` : "\nall checks passed");
process.exit(failed ? 1 : 0);
