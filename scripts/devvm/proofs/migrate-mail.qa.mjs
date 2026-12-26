// Browser part of `proof.sh migrate-mail`: a website moves here from the
// cPanel stand-in, and the card on its Email page makes its old mailboxes
// here with their old passwords, copies their old mail, makes its forwarders
// and default address here too, leads through the switch of the domain's new
// mail and finishes, on the real panel, broker and mail server in the dev VM.
// migrate-mail.guest.sh asks the mail server who can sign in and what is
// there, and the panel's resolver where mail goes; what the page says of the
// copy is checked here, against a count made on the old server.
// It takes screenshots at 1280 and 390 px. The admin's password and
// authenticator key and the locked mailbox's new password exist only in this
// process; the VM reads that password from stdin.
//   node migrate-mail.qa.mjs <origin> <key-file> <out-dir> <guest-command> [chrome] [whm|file]
// guest-command runs migrate-mail.guest.sh in the VM with the words after it.
// With whm the website and its mailboxes come with the WHM login instead of
// root SSH, and the run is shorter: the panel is started again while the mail
// is copied, which takes the login from it, and someone signs in to WHM again
// meanwhile. It is started once more after that, and new mail and Finish go on
// without the login. The stand-in's token exists here and on the stand-in.
// With file nobody can sign in to the old server once the website is here: its
// mailboxes and their mail come out of a backup file of the old account, and
// newer mail out of a second one. Both lie beside guest-command, whose folder
// proof.sh removes: they hold the hashes of the stand-in's passwords.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { closeSync, mkdirSync, openSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, guestCommand, chrome, mode] = process.argv.slice(2);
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
// What the panel said of the old server, whole.
const looks = [];
page.on("response", (r) => { if (r.url().endsWith("/email/move/look") && r.ok()) void r.text().then((text) => looks.push(text), () => {}); });
page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429)\b/.test(m.text())) errors.push(`console: ${m.text()} ${m.location().url}`); });
const by = (id) => page.getByTestId(id);
const words = async (id) => (await by(id).first().innerText()).replace(/\s+/g, " ").trim();
const there = async (id) => (await by(id).count()) > 0;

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
    await page.screenshot({ path: join(outDir, `${width}-${name}.png`), fullPage: true, mask: [by("mailbox-password"), by("password-value"), by("move-whm-secret")] });
  }
}

// zoned: this server has the domain's zone too.
const tidyUp = async (id, domain, zoned) => {
  console.log("## Tidy up");
  const revision = async () => (await call("GET", `/api/v1/websites/sites/${id}`)).json.revision;
  const off = await call("POST", `/api/v1/websites/sites/${id}/email/disable`, { expected_revision: await revision(), domain });
  check("email is turned off", off.status === 200, `HTTP ${off.status} ${off.text.slice(0, 200)}`);
  if (zoned) {
    const zone = (await call("GET", `/api/v1/websites/sites/${id}/dns`)).json;
    const unhosted = await call("POST", `/api/v1/websites/sites/${id}/dns/disable`, { expected_revision: await revision(), expected_serial: zone.serial });
    check("its DNS zone is no longer hosted here", unhosted.status === 200, `HTTP ${unhosted.status} ${unhosted.text.slice(0, 200)}`);
  }
  const removed = await call("POST", `/api/v1/websites/sites/${id}/delete`, { expected_revision: await revision(), confirm_domain: domain });
  check("the website is deleted", removed.status < 300, `HTTP ${removed.status} ${removed.text.slice(0, 200)}`);
  guestChecks("", "deleted", id);
  check("no unexpected browser errors", errors.length === 0, errors.slice(0, 3).join(" | "));
};
const leave = async () => {
  await browser.close();
  const failed = checks.filter((ok) => !ok).length;
  console.log(`${checks.length - failed} passed, ${failed} failed`);
  process.exit(failed ? 1 : 0);
};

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
  const file = mode === "file";
  const whm = mode === "whm" ? { token: guest("", "fact", "token"), certificate: guest("", "fact", "certificate") } : undefined;
  const { source } = await wanted("connecting for the move", whm
    ? await call("POST", "/api/v1/websites/migrations/whm", { address: `https://${address}:2087`, token: whm.token, tls_fingerprint: whm.certificate })
    : await call("POST", sources, { host: address, port: 22 }));
  if (!whm) guest(source.install_command, "old-root");
  await wanted("confirming the old server's key", await call("POST", `${sources}/${source.id}/host-key`, { fingerprint }));
  const { job } = await wanted("starting the move", await call("POST", "/api/v1/websites/migrations", { source: source.id, username: user }), 202);
  let moved;
  await until("the move", 900, async () => { moved = (await call("GET", `/api/v1/websites/jobs/${job.id}`)).json?.job; return moved && moved.state !== "running" && moved.steps.at(-1).state !== "running" && moved.steps.at(-1).state !== "pending"; });
  check("the website is here", moved.state === "succeeded", `${moved.state} ${moved.error?.why ?? ""}`);
  const id = moved.result.account_id;
  if (file) {
    // The move's own connection, if the panel still has it.
    await call("POST", `${sources}/${source.id}/cancel`, {});
    guestChecks("", "old-server-off");
  }

  console.log("## Its Email page");
  await page.goto(`${origin}/email?site=${id}`);
  await by("open-enable-email").waitFor();
  check("while email is off, the page says that the old mailboxes can come", (await words("email-off-move")).includes("with their old passwords"));
  await by("open-enable-email").click();
  await by("allowance-dialog-confirm").click();
  await by("mail-move-open").waitFor();
  check("the card says that the old mail comes after the mailboxes", (await words("mail-move-lead")).includes("Their old mail can be copied after that"), await words("mail-move-lead"));
  await shoot("start");
  // Connects to the old server on the card, and says which connection it is.
  const atStage = (stage) => page.locator(`[data-testid="mail-move"][data-stage="${stage}"]`).waitFor({ timeout: 300_000 });
  const connect = async (name) => {
    await by("mail-move-open").click();
    if (whm) {
      check("the old server's WHM is filled in, and no token", (await by("move-whm-address").inputValue()) === `${address}:2087` && (await by("move-whm-secret").inputValue()) === "", await by("move-whm-address").inputValue());
      await by("move-whm-secret").fill(whm.token);
      await by("move-whm-connect").click();
      await by("move-certificate").waitFor();
      check("before the login is sent the page shows the certificate of the old server's WHM", (await words("move-certificate-fingerprint")) === whm.certificate, await words("move-certificate"));
      await shoot(`${name}-certificate`);
      await by("move-certificate-trust").click();
      await by("move-fp").waitFor();
      check("the SSH key it shows is the old server's, and there is no line to run", (await words("move-fp")) === fingerprint && (await page.locator("#move-install").count()) === 0, await words("mail-move"));
      check("the login is not on the page any more", !(await page.content()).includes(whm.token) && !(await page.locator("input").evaluateAll((all) => all.map((one) => one.value))).includes(whm.token));
      await shoot(name);
      await by("move-confirm-fp").click();
      await atStage("choose");
      return new URL(page.url()).searchParams.get("source");
    }
    await by("move-use-ssh").click();
    check("the old server is filled in", (await by("move-host").inputValue()) === address, await by("move-host").inputValue());
    await by("move-connect").click();
    await by("move-fp-ssh-ed25519").waitFor();
    check("the key it shows is the old server's", (await words("mail-move")).includes(fingerprint));
    await shoot(name);
    guest(await page.locator("#move-install").innerText(), "old-root");
    await by("move-fp-ssh-ed25519").click();
    await by("move-confirm-fp").click();
    await by("mail-move-boxes").waitFor({ timeout: 180_000 });
    return new URL(page.url()).searchParams.get("source");
  };
  // Saves a backup file of the old account as it is now.
  const backup = (name) => {
    const path = join(dirname(guestCommand), name), to = openSync(path, "w", 0o600);
    try { execFileSync(guestCommand, ["backup"], { stdio: ["ignore", to, "inherit"], timeout: 600_000 }); } finally { closeSync(to); }
    console.log(`  ${name}: ${(statSync(path).size / 2 ** 20).toFixed(1)} MiB`);
    return path;
  };
  const chooseFile = async (path) => {
    if (await there("mail-move-open")) await by("mail-move-open").click();
    if (await there("mail-move-use-file")) await by("mail-move-use-file").click();
    await by("mail-move-file").setInputFiles(path);
  };
  const connectFile = async (path) => {
    await chooseFile(path);
    const began = Date.now();
    await by("mail-move-send").click();
    await atStage("choose");
    console.log(`  uploaded and unpacked in ${((Date.now() - began) / 1000).toFixed(1)} s`);
    const says = await words("mail-move-connected");
    check("the page says whose backup file it is, that later mail is not in it, and that the link, the link to a folder and the pipe were left out", says.includes(`backup file of the hosting account ${user}.`) && /The newest message in it is from /.test(says) && says.includes("Mail that came to the old server after the backup was made is not in it.") && says.includes("3 entries among its mail were left out."), says);
    return new URL(page.url()).searchParams.get("source");
  };
  const firstFile = async () => {
    const path = backup(`cpmove-${user}.tar.gz`);
    console.log("## A file that is cut off, and an upload that is stopped");
    const half = join(dirname(guestCommand), "cpmove-half.tar.gz"), whole = readFileSync(path);
    writeFileSync(half, whole.subarray(0, whole.length >> 1), { mode: 0o600 });
    await chooseFile(half);
    await by("mail-move-send").click();
    await by("mail-move-problem").waitFor({ timeout: 300_000 });
    const problem = await words("mail-move-problem");
    check("half a file is refused: the page says what it is, that nothing was kept and what to do", problem.includes("The backup file is damaged, cut off") && problem.includes("nothing of the file was kept") && problem.includes("press Upload"), problem);
    await shoot("cut-off");
    guestChecks("", "nothing-kept");
    await chooseFile(path);
    // Slowly enough to be stopped on the way.
    const network = await context.newCDPSession(page), slow = (uploadThroughput) => network.send("Network.emulateNetworkConditions", { offline: false, latency: 0, downloadThroughput: -1, uploadThroughput });
    await network.send("Network.enable");
    await slow(1024 * 1024);
    await by("mail-move-send").click();
    check("the page shows how much of the file is sent", await until("the upload to be on its way", 60, async () => /[1-9][0-9.]*\s[KM]iB of [0-9]+\sMiB sent/.test(await by("mail-move-upload").innerText().catch(() => ""))));
    await shoot("uploading");
    await by("mail-move-stop-upload").click();
    await by("mail-move-notice").waitFor();
    check("Stop ends it, and the page says that nothing was kept", (await words("mail-move-notice")).includes("Nothing of the file was kept") && !await there("mail-move-upload"), await words("mail-move-notice"));
    await slow(-1);
    await network.detach();
    guestChecks("", "nothing-kept");
    console.log("## The whole file");
    const connection = await connectFile(path);
    guestChecks("", "unpacked", id, connection);
    return connection;
  };
  const connection = file ? await firstFile() : await connect("confirm");

  const row = (name) => page.locator(`[data-testid="mail-move-box"][data-name="${name}"]`);
  const ticked = async (name) => (await row(name).getByTestId("mail-move-tick").getAttribute("aria-checked")) === "true";
  check("the card lists the domain's three mailboxes", (await by("mail-move-box").count()) === 3);
  check("info and sales are ticked, former is not: it needs a new password", await ticked("info") && await ticked("sales") && !await ticked("former") && (await row("former").innerText()).includes("Needs a new password"));
  if (file) {
    const named = (await row("sales").innerText()).replace(/\s+/g, " ");
    check("the row of sales says that the file only names one of its messages, and what brings it", named.includes("The backup file only names 1 of its messages") && named.includes("over SSH or with the WHM login brings it."), named);
  }
  check("the second domain's mailbox and the account's own stay, and it says so", (await words("mail-move-stays")).includes(`second-${domain}`) && (await words("mail-move-main-account")).includes("Main Account"));
  // The old server's forwarders, and its default address ("").
  const forwards = async () => Object.fromEntries(await by("old-forward").evaluateAll((rows) => rows.map((r) => [r.dataset.name, r.dataset.status + (r.dataset.state === "selected" ? ", ticked" : "")])));
  const forwardsAre = async (wanted) => { const now = await forwards(); return Object.keys(now).length === Object.keys(wanted).length && Object.entries(wanted).every(([name, status]) => now[name] === status); };
  const forward = async (name) => (await page.locator(`[data-testid="old-forward"][data-name="${name}"]`).innerText()).replace(/\s+/g, " ");
  check("its forwarders and its default address wait for the mailboxes they lead to", await forwardsAre({ all: "needs", gone: "stays", partner: "free, ticked", robot: "stays", sales: "mailbox", team: "needs", "": "needs" }) && (await forward("team")).includes(`Bring the mailboxes info@${domain} and sales@${domain} first.`), JSON.stringify(await forwards()));
  check("the one that runs a program is named as that, and stays", (await forward("robot")).includes("a program on the old server"), await forward("robot"));
  check("the page says which list the old server did not show, and where it is there", (await words("old-forwards-unread")).includes(file ? "could not read the domain's autoresponders and mailing lists out of the backup file" : "did not show its mailing lists") && (await words("old-forwards-unread")).includes("cPanel"), await words("old-forwards-unread").catch(() => "nothing"));
  check("neither the page nor the panel's answer has the program's command", looks.length > 0 && !/tickets\.php|--token/.test(looks.join("\n") + await page.content()));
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
  check("and what comes after that", made.includes("Once the old mail is here, this card leads you through moving the new mail too") && !await there("mail-switch"), made);
  // The page reads its list again when the mailboxes are made.
  await by("mailbox").nth(2).waitFor({ timeout: 60_000 }).catch(() => {});
  check("the page's list has the three", (await by("mailbox").count()) === 3);
  check("the page no longer says to make a mailbox next", (await by("email-notice").count()) === 0);
  check("the forwarders can be made now, and are ticked", await until("the forwarders' ticks", 60, () => forwardsAre({ all: "free, ticked", gone: "stays", partner: "free, ticked", robot: "stays", sales: "mailbox", team: "free, ticked", "": "free, ticked" })), JSON.stringify(await forwards()));
  check("with the default address ticked, its row and gone's say that this mailbox then gets what the old server refuses", (await forward("")).includes(`Mail to gone@${domain}, which the old server refuses, then goes there as well.`) && (await forward("gone")).includes(`Here it goes to info@${domain} with the tick at`), `${await forward("")} | ${await forward("gone")}`);
  await shoot("made");

  console.log("## Who can sign in, and where nothing may be");
  guestChecks(given, "mail", id);
  const answers = (await Promise.all([`/email/move`, `/email`, ``].map((path) => call("GET", `/api/v1/websites/sites/${id}${path}`)))).map((a) => a.text).join("\n") + (await call("GET", "/api/v1/activity")).text;
  check("no answer of the panel holds a hash or the new password", !/\$(1|5|6|2[aby])\$/.test(answers) && !answers.includes(given));
  if (whm) check("nor the WHM login", !answers.includes(whm.token) && !looks.join("\n").includes(whm.token));
  check("Activity names the look and the mailboxes made", answers.includes("look-website-email-move") && answers.includes("bring-website-mailboxes"));

  console.log("## Their old mail is copied");
  const names = ["info", "sales", "former"];
  // Counted on the old server with find, not by the program that copies: the
  // messages of each mailbox, and those larger than the 50 MiB that the mail
  // server here takes.
  const old = Object.fromEntries(guest(`for box in ${names.join(" ")}; do
    all() { find "/home/${user}/mail/${domain}/$box" -type f \\( -path '*/cur/*' -o -path '*/new/*' \\) "$@" | wc -l; }
    echo "$box $(all) $(all -size +52428800c)"
  done`, "old-root").split("\n").map((line) => { const [name, all, large] = line.split(" "); return [name, { all: Number(all), large: Number(large) }]; }));
  const large = names.find((name) => old[name].large > 0);
  check("the old server has enough mail for this, and a message over 50 MiB", names.some((name) => old[name].all >= (file ? 200 : 1000)) && large !== undefined, JSON.stringify(old));
  const copyBox = (name) => page.locator(`[data-testid="mail-copy-box"][data-name="${name}"]`);
  const copyRows = async () => (await Promise.all(names.map((name) => copyBox(name).innerText()))).map((text) => text.replace(/\s+/g, " ").trim());
  // What the panel keeps of it, also while no page is on it.
  const kept = async () => wanted("reading the copy", await call("GET", `/api/v1/websites/sites/${id}/email/move`));
  const counts = async () => JSON.stringify((await kept()).mailboxes.map(({ name, copy }) => [name, copy?.found, copy?.copied, copy?.not_copied, copy?.doubled ?? 0]));
  check("nothing is copied before someone asks", (await copyRows()).every((text) => text.includes("Not copied yet.")), (await copyRows()).join(" | "));
  check("the page says before the copy what becomes of mail in Trash and Junk", (await words("mail-copy-trash")).includes("deletes mail that has been in those two folders for 30 days"));
  // Copies what is new and waits for what the page then says of it.
  const copyNew = async (what, says) => {
    const began = Date.now();
    // It may be over in a moment, so the server's answer says that it began.
    const [begun] = await Promise.all([page.waitForResponse((r) => r.request().method() === "POST" && r.url().endsWith("/email/move/copy"), { timeout: 200_000 }), by("mail-copy-new").click()]);
    check(`${what}: the copy began and ended`, begun.status() === 200 && await until("the copy of new mail", 600, async () => (await kept()).copy === undefined), `HTTP ${begun.status()}`);
    check(`${what}: the page says so`, await until("what the page says of it", 60, async () => !await there("mail-copy-stop") && await there("mail-came") && says.test(await words("mail-came"))), await words("mail-switch"));
    // The time is this server's, so a clock that is a little off is no fault.
    if (file) check(`${what}: nothing says up to when all mail is here, for a file cannot`, (await kept()).mailboxes.every((m) => m.copy?.from_file && !m.copy.up_to), JSON.stringify((await kept()).mailboxes));
    else check(`${what}: all mail up to then is here`, (await kept()).mailboxes.every((m) => m.finish || Date.parse(m.copy?.up_to) >= began - 60_000), JSON.stringify((await kept()).mailboxes));
  };
  const nothing = /^Nothing new on the old server \(looked at .*\)\.$/;
  // What the panel and the page say of each mailbox once the copy is at its end.
  const allCopied = async () => {
    const done = (await kept()).mailboxes, rows = await copyRows();
    for (const [i, name] of names.entries()) {
      const { all, large: tooLarge } = old[name], copy = done.find((m) => m.name === name)?.copy;
      check(`${name}: all ${all} messages are copied or counted as not copied`, copy?.state === "done" && copy.found === all && copy.copied + copy.not_copied === all && copy.not_copied >= tooLarge, JSON.stringify(copy));
      const from = "that the backup file has of it";
      const said = file ? all === 0 ? "The backup file has no mail of it." : copy?.not_copied ? `${copy.not_copied} message${copy.not_copied === 1 ? "" : "s"} could not be copied` : all === 1 ? `The one message ${from} was copied` : `All ${all.toLocaleString("en-US")} messages ${from} were copied` : all === 0 ? "The old server had no mail of it." : all === 1 && copy?.copied === 1 ? "Its one message was copied" : copy?.not_copied ? `${copy.not_copied} message${copy.not_copied === 1 ? "" : "s"} could not be copied` : `All ${all.toLocaleString("en-US")} messages were copied`;
      check(`${name}: the page says so`, rows[i].includes(said), rows[i]);
    }
    return done;
  };

  if (file) {
    await by("mail-copy-start").click();
    check("the copy gets to its end", await until("the copy", 900, async () => { const now = await kept(); return now.copy === undefined && now.mailboxes.every((m) => m.copy?.state === "done"); }) && await until("the finished state", 60, () => there("mail-copy-finished")), JSON.stringify(await kept()));
    await allCopied();
    const first = await words("mail-old-words");
    check("the first step claims no more than the file has", /^What could be copied out of the backup file is here\. The newest message in it is from .* What came to the old server after the backup was made is not in it\. 3 messages could not be copied\.$/.test(first), first);
    check("newer mail comes with a newer backup file", (await words("mail-new-file")).includes("make a new backup in cPanel on the old server"), await words("mail-new-file"));
    await shoot("copied");
    await copyBox("sales").getByTestId("mail-copy-details").click();
    await by("mail-copy-reason").first().waitFor();
    const report = await words("mail-copy-report");
    check("what is not here of sales is named: why, and what brings it", report.includes("The backup file only names it") && report.includes("Connect to the old server over SSH or with the WHM login, and copy again."), report);
    await shoot("only-named");
    await page.getByRole("button", { name: "Close", exact: true }).click();
    guestChecks("", "copied", id, connection);

    console.log("## Two messages come to the old server, and a second backup file is made of it");
    guestChecks("", "new-mail", id);
    const newer = backup(`backup-12.26.2026_10-00-00_${user}.tar.gz`);
    const unpackedGone = /The hashes of the passwords out of the backup file were deleted from this server\. The mail that was unpacked of it is being deleted too, which can take some minutes\.$/;
    await by("mail-move-disconnect").click();
    await by("mail-move-disconnect-yes").click();
    await by("mail-move-notice").waitFor();
    check("Disconnect says what it deleted here, and nothing of a key on the old server", unpackedGone.test(await words("mail-move-notice")) && !(await words("mail-move-notice")).includes("key"), await words("mail-move-notice"));
    guestChecks("", "nothing-kept");
    const second = await connectFile(newer);
    check("the second file is a connection of its own", second !== connection);
    guestChecks("", "unpacked", id, second);
    await copyNew("two messages are new", /^The last copy brought 2 new messages\. The newest message in the backup file is from .*\.$/);
    guestChecks("", "brought", id, "1");
    check("nowhere does the page say that nothing is new on the old server", !(await words("mail-move")).includes("Nothing new on the old server"));
    await shoot("new-mail");

    console.log("## Finish");
    await by("mail-finish").click();
    await by("mail-finish-arrival").waitFor({ timeout: 90_000 });
    const ends = await words("mail-finish-dialog");
    check("the dialog says up to when the file goes, and offers to delete what was unpacked", ends.includes("The mail that the backup file has of it is here.") && ends.includes("What could be copied of it out of the backup file is here.") && ends.includes("What came later is not in it.") && ends.includes("Also delete what this server unpacked of the backup file") && (await by("mail-finish-disconnect").getAttribute("aria-checked")) === "true", ends);
    await shoot("finish");
    await by("mail-finish-dialog-confirm").click();
    check("the move is finished", await until("the end of the move", 540, () => there("mail-copy-ended")) && (await kept()).mailboxes.every((m) => m.finish === "done"), await words("mail-move"));
    check("the page says that what was unpacked is gone", await until("the connection to close", 120, async () => /is finished\. /.test(await words("mail-move-notice")) && unpackedGone.test(await words("mail-move-notice"))), await words("mail-move").catch(() => ""));
    await shoot("finished");
    guestChecks("", "finished", id, second);
    guestChecks("", "nothing-kept");
    check("Activity names the upload", (await call("GET", "/api/v1/activity")).text.includes("upload-website-mail-file"));
    await tidyUp(id, domain, false);
    await leave();
  }

  if (whm) {
    // The panel is started again, and its page opened after that: the login
    // was in the panel's memory only.
    const restart = async (what) => {
      const at = page.url();
      await page.goto("about:blank");
      guestChecks("", "restart");
      await page.goto(at);
      await atStage("sign_in");
      const says = await words("mail-move-problem");
      check(`${what}: the page says that the panel has no WHM login any more, and asks for it`, says.includes("This panel no longer has the WHM login for the old server") && says.includes("Sign in to WHM again") && await there("move-whm-secret"), says);
    };
    await by("mail-copy-start").click();
    await by("mail-copy-stop").waitFor({ timeout: 180_000 });
    const copying = Date.now();
    await restart("while the mail is copied");
    check("the copy goes on after that", (await kept()).copy !== undefined && await there("mail-copy-stop"), JSON.stringify(await kept()));
    await shoot("signed-out");

    console.log("## Signing in to WHM again, while the mail is copied");
    check("the card asks for the login of the open connection: it names the server, and asks for no address", (await words("mail-move-signed-out")).includes(address) && !await there("move-whm-address") && !await there("move-use-ssh"), await words("mail-move"));
    const before = looks.length;
    await by("move-whm-secret").fill(whm.token);
    await by("move-whm-connect").click();
    await by("move-certificate").waitFor();
    check("before the login is sent the page shows WHM's certificate", (await words("move-certificate-fingerprint")) === whm.certificate, await words("move-certificate"));
    await by("move-certificate-trust").click();
    await atStage("choose");
    check("the card has looked at the old server again, with no key to confirm", looks.length > before && !await there("move-fp"));
    check("over the connection it had", new URL(page.url()).searchParams.get("source") === connection, page.url());
    console.log(`  signed in again ${((Date.now() - copying) / 1000).toFixed(1)} s after the copy began`);
    check("and the copy is still on", (await kept()).copy !== undefined && await there("mail-copy-stop"), JSON.stringify(await kept()));
    guestChecks("", "signed-in", connection);
    await shoot("signed-in-again");
    await page.reload();
    await atStage("choose");
    check("after a reload the card needs no login, and has the same connection", new URL(page.url()).searchParams.get("source") === connection && !await there("move-whm-secret"), await words("mail-move"));
    check("the copy goes on to its end", await until("the copy", 900, async () => (await kept()).copy === undefined));
    check("which the page says", await until("the finished state", 60, () => there("mail-copy-finished")), (await copyRows()).join(" | "));
    await allCopied();
    guestChecks("", "copied", id, connection);

    console.log("## The page that moves a website asks for the login again too");
    const card = page.url(), mover = page.locator('[data-testid="move-website"]'), moverAt = (stage) => page.locator(`[data-testid="move-website"][data-stage="${stage}"]`).waitFor({ timeout: 180_000 });
    await page.goto("about:blank");
    guestChecks("", "restart");
    await page.goto(new URL(`/websites/move?from=cpanel&source=${connection}`, card).href);
    await moverAt("signin");
    const asks = (await mover.innerText()).replace(/\s+/g, " ");
    check("it says why, names the server, and asks for no address", asks.includes("This panel no longer holds the WHM login") && asks.includes(address) && !asks.includes("Press Stop and remove the key, then connect with the WHM login") && !await there("move-whm-address"), asks);
    await shoot("move-signed-out");
    await by("move-whm-secret").fill(whm.token);
    await by("move-whm-connect").click();
    await by("move-certificate").waitFor();
    check("before the login is sent it shows WHM's certificate", (await words("move-certificate-fingerprint")) === whm.certificate, await words("move-certificate"));
    await by("move-certificate-trust").click();
    await moverAt("choose");
    check("then it lists the hosting accounts, over the connection it had", (await by("move-accounts").innerText()).includes(domain) && new URL(page.url()).searchParams.get("source") === connection, page.url());
    guestChecks("", "signed-in", connection);
    await shoot("move-signed-in-again");
    await page.goto(card);

    console.log("## New mail comes to the old server, and the panel has no login once more");
    guestChecks("", "new-mail", id);
    await restart("before the new mail");
    await by("mail-copy-new").waitFor();
    await copyNew("two messages are new", /^The last copy brought 2 new messages \(looked at .*\)\.$/);
    guestChecks("", "brought", id, "1");
    await shoot("new-mail");

    console.log("## Finish, without the login");
    await by("mail-finish").click();
    await by("mail-finish-arrival").waitFor({ timeout: 90_000 });
    check("closing the connection is offered, and ticked", (await by("mail-finish-disconnect").getAttribute("aria-checked")) === "true");
    await shoot("finish");
    await by("mail-finish-dialog-confirm").click();
    check("the move is finished", await until("the end of the move", 540, () => there("mail-copy-ended")) && (await kept()).mailboxes.every((m) => m.finish === "done"), await words("mail-move"));
    check("the page says that the keys are gone, the old server's too", await until("the connection to close", 120, async () => /is finished\. .* are gone\. .*Disconnected\. The old server no longer accepts Sifruno's key/.test(await words("mail-move-notice"))), await words("mail-move").catch(() => ""));
    await shoot("finished");
    guestChecks("", "finished", id, connection);
    guestChecks("", "asked");
    await tidyUp(id, domain, false);
    await leave();
  }

  await by("mail-copy-start").click();
  // At once, before all is here.
  await by("mail-copy-stop").waitFor({ timeout: 180_000 });
  check("the copy begins, and the page says that it can be closed", (await words("mail-copy-status")).includes("You can close this page"));
  await by("mail-copy-stop").click();
  check("Stop ends it", await until("the copy to stop", 200, async () => !await there("mail-copy-stop")) && !await there("mail-copy-problem"));
  const stopped = await counts();
  check("before all was here", (await copyRows()).some((text) => /The copy was stopped|Not copied yet/.test(text)), (await copyRows()).join(" | "));
  await sleep(10_000);
  check("and nothing more is copied after it", (await counts()) === stopped, `${stopped} and then ${await counts()}`);
  await shoot("copy-stopped");

  const again = Date.now(), emailPage = page.url();
  await by("mail-copy-start").click();
  check("it can be started again", await by("mail-copy-stop").waitFor({ timeout: 180_000 }).then(() => true, () => false));
  await shoot("copying");
  await page.goto(`${origin}/websites`);
  check("with its page closed the copy goes on to the end", await until("the copy", 900, async () => (await kept()).copy === undefined));
  console.log(`  the mail that was left took ${((Date.now() - again) / 1000).toFixed(1)} s`);
  await page.goto(emailPage);
  await by("mail-copy").waitFor();
  check("the page then says that it is done", await until("the finished state", 60, () => there("mail-copy-finished")), (await copyRows()).join(" | "));
  const done = await allCopied();
  check("it says once more what becomes of mail in Trash and Junk", (await words("mail-copy-trash")).includes("30 days"));
  // The steps that move the domain's new mail.
  const step = async (name) => (await by(`mail-step-${name}`).getAttribute("data-done")) === "true";
  const looked = () => until("where new mail arrives", 90, () => there("mail-arrival"));
  check("the steps that follow are there: the old mail is here, up to a time", await until("the steps", 60, () => there("mail-switch")) && await step("old") && /^What had arrived on the old server before .* is here/.test(await words("mail-old-words")) && done.every((m) => m.copy.up_to), await words("mail-old-words").catch(() => "no steps"));
  check("no step is ticked for what was not seen: new mail does not arrive here, and Email Routing is not known", await looked() && !await step("mx") && !await step("routing") && (await words("mail-step-routing")).includes("Sifruno cannot see whether this was done"), await words("mail-switch"));
  await shoot("copied");
  if (large) {
    await copyBox(large).getByTestId("mail-copy-details").click();
    await by("mail-copy-reason").first().waitFor();
    const report = await words("mail-copy-report");
    check("what was not copied is named: too large, its folder, date and size", report.includes("stay on the old server") && report.includes("Larger than 50 MiB") && /\d{4}, \d+ MiB/.test(report), report);
    const listed = await wanted("the list", await call("GET", `/api/v1/websites/sites/${id}/email/move/report/${large}`));
    check("the panel gives no sender and no subject of it", listed.not_copied.length > 0 && listed.not_copied.every((m) => Object.keys(m).every((key) => ["folder", "date", "bytes", "reason"].includes(key))), JSON.stringify(listed.not_copied[0]));
    await shoot("not-copied");
    await page.getByRole("button", { name: "Close", exact: true }).click();
  }
  const before = await counts();
  await copyNew("copied again", nothing);
  check("which adds nothing that is here", (await counts()) === before, `${before} and then ${await counts()}`);
  const activity = (await call("GET", "/api/v1/activity")).text;
  check("Activity names the start and the stop", activity.includes("copy-website-mail") && activity.includes("stop-website-mail-copy"));

  // What came, and a copy that is cut off.
  for (const part of ["copied", "cut-off"]) guestChecks("", part, id, connection);

  console.log("## New mail comes to the old server, and a copied message is deleted here");
  guestChecks("", "new-mail", id);
  await page.reload();
  await by("mail-copy-new").waitFor();
  // One of the two is in a mailbox that was empty until now, so that all it
  // has is new.
  await copyNew("two messages are new", /^The last copy brought 2 new messages \(looked at .*\)\.$/);
  check("and nowhere that nothing is new", !(await words("mail-move")).includes("Nothing new"), await words("mail-came"));
  await shoot("new-mail");
  guestChecks("", "brought", id, "1");
  await copyNew("nothing is new", nothing);
  guestChecks("", "brought", id, "0");

  console.log("## The domain's new mail moves here");
  guestChecks("", "old-dns", id);
  guestChecks("", "mx", "old");
  await page.reload();
  await looked();
  // The look before this one was a moment ago; the resolver may keep it.
  const arrives = async (says) => until("where the page says that new mail arrives", 180, async () => {
    // While a look is on, the page does not say where new mail arrives.
    if (await by("mail-step-mx").getByRole("status").count() > 0) return false;
    if (says.test(await words("mail-arrival").catch(() => ""))) return true;
    await sleep(4000);
    await by("mail-look-again").click({ timeout: 10_000 }).catch(() => {});
    return false;
  });
  check("the page says that new mail arrives at the old server", await arrives(new RegExp(`^New mail arrives at mail\\.${domain.replaceAll(".", "\\.")}, not here\\.`)) && !await step("mx"), await words("mail-step-mx"));
  check("that a day before the MX record should live 5 minutes, and which button changes it", (await words("mail-ttl")).includes("5 minutes") && (await by("mail-mx-fix").getAttribute("data-fix")) === "write" && (await words("mail-mx-fix")).includes("Press Write these records"));
  // The old server is looked through again after the reload.
  await by("old-forwards-rows").waitFor({ timeout: 180_000 });
  const refused = await words("mail-refused").catch(() => "");
  check("and before that, that this server will refuse mail to addresses it does not have", refused.includes("this server refuses mail to every address that it does not have") && !refused.includes("may have"), refused);
  const unknown = "The old server did not show its mailing lists, so nobody can tell from here what else changes. Look in cPanel there, under Email, Mailing Lists.";
  const missing = `4 forwarders of the old server are not here: all@${domain}, partner@${domain}, robot@${domain} and team@${domain}. Mail to them will be refused once new mail arrives here. Then mail to sales@${domain} is no longer passed on as on the old server. Mail to addresses that do not exist goes to info@${domain} on the old server, and will be refused here. ${unknown}`;
  check("it names the old server's forwarders that are not here, the mailbox whose forwarding stops, the default address, and the list that nobody saw", (await words("mail-forwarders-missing").catch(() => "")) === missing, await words("mail-forwarders-missing").catch(() => "nothing"));
  await shoot("mail-elsewhere");
  // Finishing now would leave mail behind, and the dialog says so.
  const finishDialog = async () => {
    await by("mail-finish").click();
    await by("mail-finish-arrival").waitFor({ timeout: 90_000 });
    return words("mail-finish-dialog");
  };
  const aDay = "Other mail servers may go on delivering to the old server for up to a day after the MX record changed. Copy new mail once more after that day, and finish the move after that.";
  const early = await finishDialog();
  check("Finish says that new mail still goes to the old server and stays there", early.includes("not here. What arrives there after the last copy stays there") && early.includes(aDay), early);
  check("and which forwarders are not here", early.includes(missing), early);
  await by("mail-finish-dialog").getByRole("button", { name: "Not yet", exact: true }).click();
  await by("mail-finish-dialog").waitFor({ state: "detached" });
  check("and nothing is finished by looking at it", (await kept()).mailboxes.every((m) => !m.finish));

  console.log("## The old server's forwarders and default address are made here");
  await by("old-forwards-make").click();
  await by("old-forwards-said").waitFor({ timeout: 300_000 });
  check("the page says what was made", (await words("old-forwards-said")) === `Made 3 forwarders. Mail to addresses of ${domain} that do not exist now goes to info@${domain}.`, await words("old-forwards-said"));
  check("the rows say that they are here, and there is no more to make", await forwardsAre({ all: "here", gone: "stays", partner: "here", robot: "stays", sales: "mailbox", team: "here", "": "here" }) && !await there("old-forwards-make"), JSON.stringify(await forwards()));
  const email = await wanted("reading the website's email", await call("GET", `/api/v1/websites/sites/${id}/email`));
  const both = [`info@${domain}`, `sales@${domain}`];
  check("each leads to where its mail came to in the end, all by way of team, and partner out of this server", JSON.stringify(email.forwarders.map((f) => [f.name, [...f.to].sort()]).sort()) === JSON.stringify([["all", both], ["partner", [`old@second-${domain}`]], ["team", both]]) && email.catch_all === `info@${domain}`, JSON.stringify([email.forwarders, email.catch_all]));
  check("the page's own list has them too", (await by("forwarder").count()) === 3 && (await words("catch-all-now")).includes(`info@${domain}`), await words("catch-all-now"));
  const stops = `mail to sales@${domain} is no longer passed on as on the old server, and mail to gone@${domain}, which the old server refuses, goes to the catch-all info@${domain}.`;
  check("what is missing now is the one that runs a program, whose mail the catch-all will get, as it does what the old server refuses", (await words("mail-forwarders-missing")) === `1 forwarder of the old server is not here: robot@${domain}. Mail to it will go to the catch-all info@${domain} once new mail arrives here. Then ${stops} ${unknown}`, await words("mail-forwarders-missing"));
  await shoot("forwarders");

  await by("mail-to-records").click();
  await by("open-write-dns").click();
  await by("confirm-write-dns").click();
  const here = await arrives(/^New mail arrives here: /);
  guestChecks("", "mx", "here");
  // The tick needs an address for this server's mail host. No DNS has one
  // here: the guest script puts it in the hosts file that the panel reads.
  check("after Write these records the page says that new mail arrives here (the mail host's address comes from this proof's hosts file)", here && await step("mx") && !await there("mail-ttl") && !await there("mail-refused"), await words("mail-step-mx"));
  check("and still that a day has to pass before the move is finished", (await words("mail-step-finish")).includes(aDay), await words("mail-step-finish"));
  check("Email Routing on the old server still has no tick", !await step("routing"));
  await shoot("mail-here");
  await copyNew("the last copy", nothing);

  console.log("## Finish");
  const ends = await finishDialog();
  check("the dialog says before what ends", ends.includes("mail that is still on the old server can no longer be copied") && ends.includes("The mailboxes here, their mail and their passwords stay as they are") && ends.includes(aDay), ends);
  check("and what became of the forwarder that is not here, and of the rest", ends.includes(`robot@${domain}. Mail to it goes to the catch-all info@${domain}. Here, ${stops}`), ends);
  const last = (await kept()).mailboxes, box = (name) => page.locator(`[data-testid="mail-finish-box"][data-name="${name}"]`);
  for (const { name, copy } of last) {
    const text = (await box(name).innerText()).replace(/\s+/g, " ");
    check(`${name}: up to when its mail is here, and how much of it stays there`, /Old mail is here up to /.test(text) && text.includes("on the old server") === copy.not_copied > 0 && (copy.not_copied === 0 || text.includes(`${copy.not_copied} message`)), text);
  }
  check("closing the connection is offered, and ticked", (await by("mail-finish-disconnect").getAttribute("aria-checked")) === "true");
  await shoot("finish");
  await by("mail-finish-dialog-confirm").click();
  check("the move is finished", await until("the end of the move", 540, () => there("mail-copy-ended")) && (await kept()).mailboxes.every((m) => m.finish === "done"), await words("mail-move"));
  check("the page says that the keys are gone, the old server's too", await until("the connection to close", 120, async () => /is finished\. .* are gone\. .*Disconnected\. The old server no longer accepts Sifruno's key/.test(await words("mail-move-notice"))), await words("mail-move").catch(() => ""));
  check("there is no step and no copy left to ask for", !await there("mail-switch") && !await there("mail-copy-new") && !await there("mail-copy-start"));
  await shoot("finished");
  if (large) {
    await copyBox(large).getByTestId("mail-copy-details").click();
    check("what was not copied can still be read", await by("mail-copy-reason").first().waitFor().then(() => true, () => false));
    await page.getByRole("button", { name: "Close", exact: true }).click();
  }
  check("Activity names the finish", (await call("GET", "/api/v1/activity")).text.includes("finish-website-mail-move"));
  guestChecks("", "finished", id, connection);

  console.log("## Another mailbox comes after that");
  const another = guest("", "another");
  const second = await connect("confirm-again");
  check("the card lists that one alone", (await by("mail-move-box").count()) === 1 && await ticked(another), await words("mail-move"));
  await by("mail-move-bring").click();
  await row(another).waitFor({ state: "detached", timeout: 600_000 });
  check("it is here, and the others stay finished", (await kept()).mailboxes.every((m) => m.name === another ? m.state === "ready" && !m.finish : m.finish === "done"), JSON.stringify((await kept()).mailboxes));
  await copyBox(another).waitFor();
  check("it alone can be copied", (await by("mail-copy-tick").count()) === 1 && (await copyRows()).every((text) => text.includes("Its move is finished.")), (await copyRows()).join(" | "));
  await by("mail-copy-start").click();
  check("its old mail is copied", await until("the copy", 600, async () => { const now = await kept(); return now.copy === undefined && now.mailboxes.find((m) => m.name === another)?.copy?.state === "done"; }), JSON.stringify((await kept()).mailboxes));
  check("and the steps are there for it", await until("the steps", 60, () => there("mail-switch")) && await step("old"));
  await shoot("another");
  guestChecks("", "another-copied", id, second);
  // After this the mailboxes hold mail that is not from the old server.
  guestChecks("", "forwarded", id);

  console.log("## Disconnected");
  await by("mail-move-disconnect").click();
  await by("mail-move-disconnect-yes").click();
  await by("mail-move-notice").waitFor();
  check("the copied mail stays, and copying new mail needs a connection", await there("mail-copy-finished") && (await words("mail-new-connect")).startsWith("Connect to the old server first"));
  await shoot("disconnected");
  guestChecks("", "disconnected", second);

  await tidyUp(id, domain, true);
} catch (error) {
  await page.screenshot({ path: join(outDir, "stopped-here.png"), fullPage: true, mask: [by("setup-secret"), by("mailbox-password"), by("password-value"), by("move-whm-secret")] }).catch(() => {});
  check("the browser run finished", false, error instanceof Error ? error.message.split("\n").slice(0, 3).join(" ") : String(error));
}
await leave();
