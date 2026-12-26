// Browser part of `proof.sh migrate-mail`: a website moves here from the
// cPanel stand-in, and the card on its Email page makes its old mailboxes
// here with their old passwords, on the real panel, broker and mail server
// in the dev VM. migrate-mail.guest.sh asks the mail server who can sign in.
// It takes screenshots at 1280 and 390 px. The admin's password and
// authenticator key and the locked mailbox's new password exist only in this
// process; the VM reads that password from stdin.
//   node migrate-mail.qa.mjs <origin> <key-file> <out-dir> <guest-command> [chrome]
// guest-command runs migrate-mail.guest.sh in the VM with the words after it.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, guestCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const adminPassword = `qa admin ${randomBytes(12).toString("hex")}`;
const checks = [], errors = [];
const check = (name, ok, detail = "") => { checks.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const guest = (input, ...words) => execFileSync(guestCommand, words, { encoding: "utf8", timeout: 600_000, input }).trim();
// A part of the guest's own checks: its lines go into this transcript.
const guestChecks = (input, ...words) => {
  let out;
  try { out = guest(input, ...words); } catch (error) { out = String(error.stdout ?? "").trim() || `FAIL  the VM answered nothing to ${words[0]}`; }
  console.log(out);
  for (const line of out.split("\n")) if (/^(PASS|FAIL) /.test(line)) checks.push(line.startsWith("PASS"));
};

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
const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
const page = await context.newPage();
page.setDefaultTimeout(60_000);
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422)\b/.test(m.text())) errors.push(`console: ${m.text()} ${m.location().url}`); });
const by = (id) => page.getByTestId(id);
const words = async (id) => (await by(id).first().innerText()).replace(/\s+/g, " ").trim();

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
async function wanted(what, answer, status = 200) {
  if (answer.status !== status) throw new Error(`${what}: HTTP ${answer.status} ${answer.text.slice(0, 300)}`);
  return answer.json;
}
async function until(what, seconds, read) {
  const since = Date.now();
  while (Date.now() - since < seconds * 1000) {
    if (await read()) return true;
    await sleep(2000);
  }
  console.log(`  gave up after ${seconds} s waiting for ${what}`);
  return false;
}
async function shoot(name) {
  for (const [width, height] of [[390, 844], [1280, 900]]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(() => scrollTo(0, 0));
    await sleep(600);
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    check(`${name} fits at ${width} px`, wide <= 1, `${wide} px too wide`);
    await page.screenshot({ path: join(outDir, `${width}-${name}.png`), fullPage: true, mask: [by("mailbox-password"), by("password-value")] });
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
  const secret = (await by("setup-secret").innerText()).replace(/\s+/g, "");
  await page.getByLabel("6-digit code from the app", { exact: true }).fill(totp(secret, Math.floor(Date.now() / 30000)));
  await page.getByRole("button", { name: "Create admin account", exact: true }).click();
  await by("signed-in-as").waitFor({ timeout: 180_000 });
  check("the admin is signed in", true);

  const [user, domain, address, fingerprint] = ["user", "domain", "address", "fingerprint"].map((name) => guest("", "fact", name));
  console.log(`## ${domain} moves here from the stand-in, without its mail`);
  const sources = "/api/v1/websites/migrations/sources";
  const { source } = await wanted("connecting for the move", await call("POST", sources, { host: address, port: 22 }));
  guest(source.install_command, "old-root");
  await wanted("confirming the old server's key", await call("POST", `${sources}/${source.id}/host-key`, { fingerprint }));
  const { job } = await wanted("starting the move", await call("POST", "/api/v1/websites/migrations", { source: source.id, username: user }), 202);
  let moved;
  await until("the move", 900, async () => { moved = (await call("GET", `/api/v1/websites/jobs/${job.id}`)).json?.job; return moved && moved.state !== "running" && moved.steps.at(-1).state !== "running" && moved.steps.at(-1).state !== "pending"; });
  check("the website is here", moved.state === "succeeded", `${moved.state} ${moved.error?.why ?? ""}`);
  const id = moved.result.account_id;

  console.log("## Its Email page");
  await page.goto(`${origin}/email?site=${id}`);
  await by("open-enable-email").waitFor();
  check("while email is off, the page says that the old mailboxes can come", (await words("email-off-move")).includes("with their old passwords"));
  await by("open-enable-email").click();
  await by("allowance-dialog-confirm").click();
  await by("mail-move-open").waitFor();
  check("the card says that the old mail does not come yet", (await words("mail-move-lead")).includes("Sifruno cannot copy the old mail yet"), await words("mail-move-lead"));
  await shoot("start");
  await by("mail-move-open").click();
  check("the old server is filled in", (await by("move-host").inputValue()) === address, await by("move-host").inputValue());
  await by("move-connect").click();
  await by("move-fp-ssh-ed25519").waitFor();
  check("the key it shows is the old server's", (await words("mail-move")).includes(fingerprint));
  await shoot("confirm");
  guest(await page.locator("#move-install").innerText(), "old-root");
  await by("move-fp-ssh-ed25519").click();
  await by("move-confirm-fp").click();
  await by("mail-move-boxes").waitFor({ timeout: 180_000 });

  const row = (name) => page.locator(`[data-testid="mail-move-box"][data-name="${name}"]`);
  const ticked = async (name) => (await row(name).getByTestId("mail-move-tick").getAttribute("aria-checked")) === "true";
  check("the card lists the domain's three mailboxes", (await by("mail-move-box").count()) === 3);
  check("info and sales are ticked, former is not: it needs a new password", await ticked("info") && await ticked("sales") && !await ticked("former") && (await row("former").innerText()).includes("Needs a new password"));
  check("the second domain's mailbox and the account's own stay, and it says so", (await words("mail-move-stays")).includes(`second-${domain}`) && (await words("mail-move-main-account")).includes("Main Account"));
  await shoot("choose");
  await row("former").getByTestId("mail-move-password").click();
  await by("generate-password").click();
  const given = await by("mailbox-password").inputValue();
  await by("moved-password-dialog-confirm").click();
  check("with a password, former is ticked too", await ticked("former"));
  const since = Date.now();
  await by("mail-move-bring").click();
  await by("mail-move-made").waitFor({ timeout: 600_000 });
  await by("mail-move-progress").waitFor({ state: "detached", timeout: 600_000 });
  console.log(`  the three mailboxes took ${((Date.now() - since) / 1000).toFixed(1)} s`);
  const made = await words("mail-move-made");
  check("the card says who has which password, and that the old mail is not here", made.startsWith("3 mailboxes are here: 2 with their old passwords, 1 with a new one") && made.includes("Their old mail is not here yet"), made);
  // The page reads its list again when the mailboxes are made.
  await by("mailbox").nth(2).waitFor({ timeout: 60_000 }).catch(() => {});
  check("the page's list has the three", (await by("mailbox").count()) === 3);
  check("the page no longer says to make a mailbox next", (await by("email-notice").count()) === 0);
  await shoot("made");

  console.log("## Who can sign in, and where nothing may be");
  guestChecks(given, "mail", id);
  const answers = (await Promise.all([`/email/move`, `/email`, ``].map((path) => call("GET", `/api/v1/websites/sites/${id}${path}`)))).map((a) => a.text).join("\n") + (await call("GET", "/api/v1/activity")).text;
  check("no answer of the panel holds a hash or the new password", !/\$(1|5|6|2[aby])\$/.test(answers) && !answers.includes(given));
  check("Activity names the look and the mailboxes made", answers.includes("look-website-email-move") && answers.includes("bring-website-mailboxes"));

  console.log("## Disconnected");
  const connection = new URL(page.url()).searchParams.get("source");
  await by("mail-move-disconnect").click();
  await by("mail-move-disconnect-yes").click();
  await by("mail-move-notice").waitFor();
  await shoot("disconnected");
  guestChecks("", "disconnected", connection);

  console.log("## Tidy up");
  const revision = async () => (await call("GET", `/api/v1/websites/sites/${id}`)).json.revision;
  const off = await call("POST", `/api/v1/websites/sites/${id}/email/disable`, { expected_revision: await revision(), domain });
  check("email is turned off", off.status === 200, `HTTP ${off.status} ${off.text.slice(0, 200)}`);
  const removed = await call("POST", `/api/v1/websites/sites/${id}/delete`, { expected_revision: await revision(), confirm_domain: domain });
  check("the website is deleted", removed.status < 300, `HTTP ${removed.status} ${removed.text.slice(0, 200)}`);
  guestChecks("", "deleted", id);
  check("no unexpected browser errors", errors.length === 0, errors.slice(0, 3).join(" | "));
} catch (error) {
  await page.screenshot({ path: join(outDir, "stopped-here.png"), fullPage: true, mask: [by("setup-secret"), by("mailbox-password"), by("password-value")] }).catch(() => {});
  check("the browser run finished", false, error instanceof Error ? error.message.split("\n").slice(0, 3).join(" ") : String(error));
} finally {
  await browser.close();
}
const failed = checks.filter((ok) => !ok).length;
console.log(`${checks.length - failed} passed, ${failed} failed`);
process.exit(failed ? 1 : 0);
