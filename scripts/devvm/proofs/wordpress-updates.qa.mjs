// Browser checks of a website's "Check for updates" and "Update all", run by
// `proof.sh wordpress-updates` against a panel in the dev VM that runs as
// sifpanel with the real broker, MariaDB and backup storage. The wizard makes
// a WordPress website, an old Classic Editor is put in it as its own user,
// and the admin updates it on the website's page. What changed, who ran
// WP-CLI and what a visitor gets are read on the server. Then an update whose
// download fails, and a check of a suspended website, show the words the page
// has for them. In between, the website gets an old WordPress and an old
// theme and loses its administrator, and one update brings it all up to date.
// Then the website's customer signs in, checks and updates it from its own
// Overview, reloads the page while the update runs, and meets its limits. It
// deletes the website and the login however it ends. The whole run stops
// itself after 90 minutes.
//   node wordpress-updates.qa.mjs <origin> <key-file> <out-dir> <domain> <guest-command> [chrome]
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, domain, guestCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const adminPassword = `qa updates ${randomBytes(12).toString("hex")}`;
const wordpressPassword = randomBytes(15).toString("base64url");
const title = "Sifruno updates proof";
const plugin = "classic-editor", oldVersion = "1.6.5";
const oldWordPress = "7.1.5", theme = "twentytwentyfour", oldTheme = "1.1";
const customer = `qawpc${Date.now().toString(36).slice(-5)}`;
const deadline = Date.now() + 90 * 60 * 1000;
// What is left of the run, at most `ms`: no wait outlasts the run.
const within = (ms) => Math.max(1000, Math.min(ms, deadline - Date.now()));
const checks = [], errors = [];
const check = (name, ok, detail = "") => { checks.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const need = (name, ok, detail) => { if (!check(name, ok, detail)) throw new Error(`cannot go on: ${name}`); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const guest = (...words) => execFileSync(guestCommand, words, { encoding: "utf8", timeout: 600_000, stdio: ["ignore", "pipe", "inherit"] }).trim();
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

const browser = await chromium.launch({ headless: true, handleSIGINT: false, handleSIGTERM: false, handleSIGHUP: false, ...(chrome ? { executablePath: chrome } : {}) });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
let page = await context.newPage();
// Being stopped, or out of time, is a failed step like any other: the page is
// gone, the step that needs it fails, and the end of the run cleans up.
const stop = (why) => { console.log(`  stopped: ${why}`); void page.close(); };
for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"]) process.on(signal, () => stop(signal));
const watchdog = setTimeout(() => stop("90 minutes are over"), within(Infinity));
process.stdout.on("error", () => {});
const watch = (tab) => {
  tab.setDefaultTimeout(60_000);
  tab.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
  tab.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429)\b/.test(m.text())) errors.push(`console: ${m.text()}`); });
};
watch(page);
const by = (id) => page.getByTestId(id);

const call = (method, url, body) => page.evaluate(async ({ method, url, body }) => {
  const headers = { Accept: "application/json" };
  if (method !== "GET") {
    headers["Content-Type"] = "application/json";
    headers["X-CSRF-Token"] = (await (await fetch("/api/v1/session")).json()).csrf_token;
  }
  const response = await fetch(url, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const text = await response.text();
  let json; try { json = JSON.parse(text); } catch { /* not JSON */ }
  return { status: response.status, text, json, retryAfter: response.headers.get("Retry-After") };
}, { method, url, body });

// Waits for a part of a page. The emulated VM can take longer than a page
// waits for a busy server; the page then says so and offers "Try again",
// which this presses as a person would.
async function shows(ready) {
  const part = by(ready).first();
  const again = page.getByRole("button", { name: "Try again", exact: true }).first();
  for (let tries = 0; tries < 5; tries++) {
    await part.or(again).first().waitFor({ timeout: within(120_000) });
    if (await part.isVisible()) return;
    console.log(`  ${oneLine(await page.getByRole("alert").first().innerText())} Pressing Try again.`);
    await again.click();
    // The page gives the server 10 seconds again.
    await part.waitFor({ timeout: 12_000 }).catch(() => {});
  }
  await part.waitFor({ timeout: within(120_000) });
}

// The section as it is, at both widths: no sideways scrolling.
async function shoot(name) {
  for (const [width, height] of [[390, 844], [1440, 900]]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(() => scrollTo(0, 0)); // or the menu lands in the middle of the picture
    await sleep(600);
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    check(`${name} fits at ${width} px`, wide <= 1, `${wide} px too wide`);
    await page.screenshot({ path: join(outDir, `${width}-${name}.png`), fullPage: true });
  }
}

// What a visitor gets, asked a few times: WordPress and the web server can
// take a moment after a change.
async function answers(name) {
  let status = "", body = "";
  for (let tries = 0; tries < 10 && Date.now() < deadline; tries++) {
    [status, ...body] = guest("page", domain).split("\n");
    body = body.join("\n");
    if (status === "200" && body.includes(title)) break;
    await sleep(3000);
  }
  check(name, status === "200" && body.includes(title), `HTTP ${status}`);
}

// Presses the check button and waits until it has an answer or a problem.
async function checkForUpdates() {
  await by("wordpress-updates-check").click();
  await page.waitForTimeout(1000);
  await page.waitForFunction(() => {
    const button = document.querySelector('[data-testid="wordpress-updates-check"]');
    return button && !button.disabled && document.querySelector('[data-testid="wordpress-updates-result"], [data-testid="wordpress-updates-problem"]');
  }, undefined, { timeout: within(6 * 60_000) });
  if (await by("wordpress-updates-problem").count()) console.log(`  the page says: ${oneLine(await by("wordpress-updates-problem").innerText())}`);
}
// The parts the page lists: "name from to".
const listed = async () => {
  const rows = [];
  for (const part of ["core", "plugins", "themes"]) {
    for (const row of await by(`wordpress-updates-${part}`).locator("li").all()) rows.push([await row.getAttribute("data-name"), ...await row.locator("bdi").allInnerTexts()].join(" "));
  }
  return rows;
};

// Presses Update all and its confirmation, and waits for what the page says.
// during: what the reader does while the update runs.
async function updateAll(shot, during = async () => {}) {
  await by("wordpress-update-open").click();
  const dialog = oneLine(await by("wordpress-update-dialog").innerText());
  check("the dialog says the website is backed up first", dialog.includes("backs the website up first"), dialog);
  await by("wordpress-update-confirm").click();
  await by("wordpress-updates-progress").filter({ hasText: "Backing up the website" }).waitFor({ timeout: within(60_000) });
  await page.screenshot({ path: join(outDir, `1440-${shot}-running.png`), fullPage: true });
  await during();
  await by("wordpress-update-result").or(by("wordpress-update-problem")).first().waitFor({ timeout: within(15 * 60_000) });
  if (await by("wordpress-update-problem").count()) console.log(`  the page says: ${oneLine(await by("wordpress-update-problem").innerText())}`);
  need("the page shows the update's result", await by("wordpress-update-result").count() === 1);
  const result = by("wordpress-update-result");
  console.log(`  the page says: ${oneLine(await result.innerText())}`);
  return { status: await result.getAttribute("data-status"), words: oneLine(await result.innerText()), all: oneLine(await result.textContent()) };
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
  await by("signed-in-as").waitFor({ timeout: within(180_000) });
  check("the admin is signed in", true);

  console.log("## Backup storage, which an update needs");
  const storage = (await call("GET", "/api/v1/websites/backup-storage")).json;
  const knownHosts = guest("storage", storage.public_key);
  const save = () => call("POST", "/api/v1/websites/backup-storage", { host: "127.0.0.1", port: 22, user: "sifbackup", path: `/srv/sifruno-backup-target/${domain.split(".")[0]}`, known_hosts: knownHosts });
  let saved = await save();
  // The storage of a proof that ran before may still be set, and a panel that
  // starts sends its copy there: the panel then says to try again.
  for (let tries = 0; tries < 60 && saved.status === 409 && saved.text.includes("Try again when it has finished"); tries++) {
    if (!tries) console.log("  the server's own copy is running; trying again when it has finished");
    await sleep(5000);
    saved = await save();
  }
  need("the admin sets up backup storage", saved.status === 200, `HTTP ${saved.status} ${saved.status === 200 ? "" : saved.text.slice(0, 300)}`);
  if (saved.json?.password) await call("POST", "/api/v1/websites/backup-storage/password-saved", {});

  console.log("## The wizard makes a WordPress website");
  const started = await call("POST", "/api/v1/websites/wordpress", { domain, title, admin_user: "proofadmin", admin_email: "proof@proof.test", admin_password: wordpressPassword, php_version: "8.3" });
  need("the wizard starts", started.status === 202, `HTTP ${started.status} ${started.text.slice(0, 300)}`);
  let job = started.json.job;
  while (job.state === "running" && Date.now() < deadline) {
    await sleep(5000);
    job = (await call("GET", `/api/v1/websites/jobs/${job.id}`)).json?.job ?? job;
  }
  need(`${domain} is made`, job.state === "succeeded", `${job.state} ${JSON.stringify(job.error ?? "")}`);
  const site = (await call("GET", "/api/v1/websites/sites")).json.sites.find((s) => s.domain === domain);
  const user = site.username, id = site.account_id;
  await answers("the website answers");

  console.log(`## An old ${plugin}, put in as the website's own user`);
  guest("old-plugin", user);
  const before = values(guest("state", user));
  need(`${plugin} ${oldVersion} is installed`, before.plugin_version === oldVersion && Number(before.plugin_files) > 0, `version ${before.plugin_version}, ${before.plugin_files} files`);
  check("every file of the website is its user's before the update", before.foreign === "0", before.foreign);

  console.log("## Check for updates");
  await page.goto(`${origin}/websites/sites/${id}`);
  await shows("wordpress-updates");
  guest("watch-start");
  await checkForUpdates();
  const checked = guest("watch-stop").split("\n").filter(Boolean);
  const found = await listed();
  console.log(`  listed: ${found.join(", ")}`);
  const row = found.find((line) => line.startsWith(`${plugin} ${oldVersion} `));
  need(`the page lists ${plugin} ${oldVersion} and a newer version`, row, found.join(", "));
  const newVersion = row.split(" ")[2];
  // "Seen" first, so that no line at all cannot pass.
  const asUser = (lines, command) => lines.some((l) => command.test(l)) && lines.every((l) => l.startsWith(`${before.uid} `));
  check("the check's WP-CLI ran as the website's user, never as root or another", asUser(checked, /plugin list --update=available/), checked.join(" | ") || "no WP-CLI was seen");
  check("the check changed nothing", values(guest("state", user)).plugin_version === oldVersion);
  await shoot("updates-found");

  console.log("## Update all");
  guest("watch-start");
  const done = await updateAll("update");
  const ran = guest("watch-stop").split("\n").filter(Boolean);
  check("the page says it finished and the home page answers as before", done.status === "succeeded" && done.words.includes("the home page answers as it did before"), done.words);
  const core = found.some((line) => line.startsWith("WordPress "));
  check("it names what was updated, and WordPress itself only if that was listed", core ? /WordPress was updated to \d/.test(done.words) : /\d+ (plugin|theme)s? (and \d+ themes? )?(was|were) updated/.test(done.words) && !done.words.includes("WordPress was updated"), done.words);
  const backedUp = by("website-backup").filter({ hasText: "Backed up" });
  await backedUp.waitFor({ timeout: within(60_000) }).catch(() => {});
  check("the website's header says it is backed up now", await backedUp.count() === 1, oneLine(await by("website-backup").innerText()));
  check("the update's WP-CLI ran as the website's user, never as root or another", asUser(ran, new RegExp(`plugin update .*${plugin}`)), ran.join(" | ") || "no WP-CLI was seen");
  await shoot("updated");
  const backups = (await call("GET", `/api/v1/websites/sites/${id}/backups`)).json;
  check("a backup was made just before, and is listed first", backups.last_update?.snapshot && backups.snapshots?.[0]?.id === backups.last_update.snapshot, JSON.stringify(backups.last_update));
  const after = values(guest("state", user));
  check(`${plugin} on the server is now ${newVersion}`, after.plugin_version === newVersion && newVersion !== oldVersion, after.plugin_version);
  check("every file of the website is still its user's", after.foreign === "0" && Number(after.plugin_files) > 0, `${after.foreign} of another user`);
  check("nothing is left behind: no maintenance file, unpacked download, WP-CLI or unit",
    after.maintenance === "no" && after.leftovers === "" && after.wpcli_running === "0" && after.units === "", JSON.stringify(after));
  await answers("the website still answers");
  await checkForUpdates();
  const left = await listed();
  check("a new check finds nothing left to update", await by("wordpress-updates-result").getAttribute("data-due") === "false", left.join(", "));

  console.log("## An update that cannot be downloaded");
  guest("old-plugin", user);
  await checkForUpdates();
  const due = await listed();
  need(`only ${plugin} is due again`, due.length === 1 && due[0].startsWith(`${plugin} ${oldVersion} `), due.join(", "));
  const blocked = values(guest("block", user));
  need("downloads.wordpress.org answered before the block and does not now", blocked.reached_before === "yes" && blocked.reached_after === "no", JSON.stringify(blocked));
  const failed = await updateAll("failed-update");
  check("the page says the update failed while updating the plugins, and to restore if the website does not work",
    failed.status === "failed" && failed.words.includes("The update stopped while updating the plugins.") && failed.words.includes("restore the backup taken just before the update"), failed.words);
  check("it says where that backup is", oneLine(await by("wordpress-update-restore").innerText()).includes("listed first on the Backups page"));
  check("WordPress's own words are under Technical details", /download/i.test(failed.all), failed.all);
  await shoot("failed");
  guest("unblock");
  const kept = values(guest("state", user));
  check(`${plugin} is still ${oldVersion}, whole and its user's`, kept.plugin_version === oldVersion && Number(kept.plugin_files) > 0 && kept.foreign === "0", JSON.stringify(kept));
  check("the failure leaves no maintenance file, WP-CLI or unit", kept.maintenance === "no" && kept.wpcli_running === "0" && kept.units === "", JSON.stringify(kept));
  await answers("the website answers after the failed update");

  console.log("## An old WordPress, theme and plugin, on a website without an administrator");
  guest("old-wordpress", user);
  const old = values(guest("wordpress-state", user));
  console.log(`  on the server: ${JSON.stringify(old)}`);
  need(`WordPress ${oldWordPress} with its database, and ${theme} ${oldTheme}, are installed`, old.wordpress === oldWordPress && old.db === old.files_db && old.db !== "" && old.theme === oldTheme, JSON.stringify(old));
  need("the website has no administrator", old.administrators === "0", old.administrators);
  await answers("the website answers with the old WordPress");
  await checkForUpdates();
  const all = await listed();
  console.log(`  listed: ${all.join(", ")}`);
  const target = (start) => all.find((line) => line.startsWith(`${start} `))?.split(" ").at(-1);
  const to = { wordpress: target(`WordPress ${oldWordPress}`), theme: target(`${theme} ${oldTheme}`), plugin: target(`${plugin} ${oldVersion}`) };
  need("the page lists WordPress, the theme and the plugin with newer versions", to.wordpress && to.theme && to.plugin === newVersion, all.join(", "));
  await shoot("all-found");
  guest("watch-start");
  const whole = await updateAll("all");
  const wholeRan = guest("watch-stop").split("\n").filter(Boolean);
  check(`the page says WordPress was updated to ${to.wordpress}, with a plugin and a theme`,
    whole.status === "succeeded" && whole.words.includes(`WordPress was updated to ${to.wordpress}, with `) && /with \d+ plugins? and \d+ themes?/.test(whole.words) && whole.words.includes("the home page answers as it did before"), whole.words);
  for (const [part, command] of [["WordPress", /core update --/], ["the database", /core update-db/], ["the plugin", new RegExp(`plugin update .*${plugin}`)], ["the theme", new RegExp(`theme update .*${theme}`)]]) {
    check(`the WP-CLI that updated ${part} ran as the website's user, and none as root or another`, asUser(wholeRan, command), wholeRan.join(" | ") || "no WP-CLI was seen");
  }
  const now = values(guest("wordpress-state", user)), disk = values(guest("state", user));
  console.log(`  on the server: ${JSON.stringify(now)}`);
  check(`WordPress on the server is now ${to.wordpress}, each of its files as wordpress.org has it`, now.wordpress === to.wordpress && now.checksums === "ok", JSON.stringify(now));
  check("its database was upgraded with it", now.db === now.files_db && Number(now.db) > Number(old.db), `${old.db} to ${now.db}, the files want ${now.files_db}`);
  check(`${theme} is now ${to.theme}, although its folder is a Git checkout`, now.theme === to.theme && now.theme !== oldTheme, now.theme);
  check(`${plugin} is now ${to.plugin}`, disk.plugin_version === to.plugin, disk.plugin_version);
  check("the website still has no administrator", now.administrators === "0", now.administrators);
  check("every file is still its user's, and nothing is left behind", disk.foreign === "0" && disk.maintenance === "no" && disk.leftovers === "" && disk.wpcli_running === "0" && disk.units === "", JSON.stringify(disk));
  await answers("the website answers with the new WordPress");
  await shoot("all-updated");

  console.log("## The website's customer checks and updates it");
  guest("old-plugin", user);
  const admin = page;
  const login = await call("POST", "/api/v1/session/customers", { username: customer, websites: [id] });
  need("the admin makes a login for the website's customer", login.status === 200, `HTTP ${login.status} ${login.status === 200 ? "" : login.text.slice(0, 300)}`);
  // From here the steps work on the customer's own browser.
  page = await (await browser.newContext({ viewport: { width: 1440, height: 900 } })).newPage();
  watch(page);
  await page.goto(`${origin}/setup#${login.json.setup_link.split("#")[1]}`);
  const customerSecret = (await by("customer-setup-secret").textContent()).replace(/\s+/g, "");
  await page.locator("#customer-password").fill(`qa client ${randomBytes(12).toString("hex")}`);
  await page.locator("#customer-code").fill(totp(customerSecret, Math.floor(Date.now() / 30000)));
  await by("customer-setup-submit").click();
  await by("customer-setup-welcome").waitFor({ timeout: within(180_000) });
  await page.goto(`${origin}/websites/sites/${id}`);
  await shows("wordpress-updates");
  check("the customer finds WordPress updates on its website's Overview", (await call("GET", "/api/v1/session")).json.username === customer && await by("wordpress-updates-check").isEnabled());
  guest("watch-start");
  await checkForUpdates();
  const customerChecked = guest("watch-stop").split("\n").filter(Boolean);
  const theirs = await listed();
  check(`its check lists ${plugin} ${oldVersion}, and its WP-CLI ran as the website's user`, theirs.some((line) => line.startsWith(`${plugin} ${oldVersion} `)) && asUser(customerChecked, /plugin list --update=available/), `${theirs.join(", ")} / ${customerChecked.join(" | ")}`);
  await shoot("customer-found");
  const updates = `/api/v1/websites/sites/${id}/wordpress-updates`;
  const parts = async (plugins) => ({ expected_revision: (await call("GET", `/api/v1/websites/sites/${id}`)).json.revision, core: false, plugins, themes: [] });
  const unlisted = await call("POST", updates, await parts(["hello-dolly-not-listed"]));
  check("it cannot name a plugin that its check did not list", unlisted.status === 422 && unlisted.text.includes("did not list everything"), `HTTP ${unlisted.status} ${unlisted.text.slice(0, 300)}`);
  const byCustomer = await updateAll("customer", async () => {
    await page.reload();
    await shows("wordpress-updates");
    await by("wordpress-updates-progress").filter({ hasText: "Backing up the website" }).waitFor({ timeout: within(60_000) });
    check("after a reload the page goes on following the update", true);
    await page.screenshot({ path: join(outDir, "1440-customer-reloaded.png"), fullPage: true });
  });
  check("the customer reads that it finished and the home page answers as before", byCustomer.status === "succeeded" && byCustomer.words.includes("the home page answers as it did before"), byCustomer.words);
  const theirDisk = values(guest("state", user));
  check(`${plugin} on the server is ${newVersion}, every file its user's, and nothing is left behind`, theirDisk.plugin_version === newVersion && theirDisk.foreign === "0" && theirDisk.maintenance === "no" && theirDisk.leftovers === "" && theirDisk.wpcli_running === "0" && theirDisk.units === "", JSON.stringify(theirDisk));
  await answers("the website answers after the customer's update");
  await page.reload();
  await shows("wordpress-update-result");
  check("the result is still there after another reload", await by("wordpress-update-result").getAttribute("data-status") === "succeeded");
  await shoot("customer-updated");

  console.log("## How often a customer may");
  const backupsOf = async () => (await call("GET", `/api/v1/websites/sites/${id}/backups`)).json;
  // One more update of the same plugin, to its end.
  const again = async () => {
    const answer = await call("POST", updates, await parts([plugin]));
    if (answer.status !== 202) return { answer };
    const begun = Date.now();
    await sleep(3000);
    let now = await backupsOf();
    while (now?.running?.kind === "update" && Date.now() - begun < within(15 * 60_000)) { await sleep(5000); now = await backupsOf(); }
    return { answer, last: now?.last_update };
  };
  let last = (await backupsOf()).last_update;
  for (const which of ["second", "third"]) {
    const done = await again();
    check(`a ${which} update of the day starts and makes its backup`, done.answer.status === 202 && done.last?.snapshot && done.last.snapshot !== last.snapshot, `HTTP ${done.answer.status} ${JSON.stringify(done.last ?? done.answer.text)}`);
    last = done.last ?? last;
  }
  const fourth = await again();
  check("the fourth is refused, and says why and when it may be tried again",
    fourth.answer.status === 429 && fourth.answer.text.includes("3 times in 24 hours") && fourth.answer.text.includes("Nothing was started") && Number(fourth.answer.retryAfter) > 3600, `HTTP ${fourth.answer.status} ${fourth.answer.text.slice(0, 400)}`);
  check("nothing was started for it", (await backupsOf()).last_update.snapshot === last.snapshot && !(await backupsOf()).running);
  await page.context().close();
  page = admin;
  const byAdmin = await again();
  check("the admin may still update the website", byAdmin.answer.status === 202 && byAdmin.last?.snapshot && byAdmin.last.snapshot !== last.snapshot, `HTTP ${byAdmin.answer.status} ${JSON.stringify(byAdmin.last ?? byAdmin.answer.text)}`);
  await page.reload();
  await shows("wordpress-updates");

  console.log("## A website suspended after its page was opened");
  const revision = async () => (await call("GET", `/api/v1/websites/sites/${id}`)).json.revision;
  const suspended = await call("POST", `/api/v1/websites/sites/${id}/state`, { state: "suspended", expected_revision: await revision() });
  need("the website is suspended", suspended.status === 200, `HTTP ${suspended.status}`);
  await checkForUpdates();
  const refusal = await by("wordpress-updates-problem").count() ? oneLine(await by("wordpress-updates-problem").innerText()) : "";
  check("Check for updates says the website is suspended and who can resume it",
    refusal.includes("This website is suspended or not set up yet, so it cannot be checked for updates.") && refusal.includes("can resume it"), refusal || "no problem was shown");
  await shoot("suspended");
  const resumed = await call("POST", `/api/v1/websites/sites/${id}/state`, { state: "active", expected_revision: await revision() });
  check("the website is resumed", resumed.status === 200, `HTTP ${resumed.status}`);
} catch (error) {
  check("the run finishes", false, error.stack);
  await page.screenshot({ path: join(outDir, "failed-run.png"), fullPage: true }).catch(() => {});
}
clearTimeout(watchdog);
check("no page errors", errors.length === 0, errors.join("; "));
try {
  console.log("## The website is deleted");
  guest("unblock");
  page = await context.newPage(); // the run's own may be closed
  await page.goto(origin + "/");
  // A website still being made or updated is let finish, for a while.
  for (let tries = 0; tries < 60; tries++) {
    const jobs = (await call("GET", "/api/v1/websites/jobs")).json?.jobs ?? [];
    if (!jobs.some((j) => j.domain === domain && j.state === "running")) break;
    await sleep(5000);
  }
  let gone;
  for (let tries = 0; tries < 24; tries++) {
    const made = (await call("GET", "/api/v1/websites/sites")).json?.sites?.find((s) => s.domain === domain);
    if (!made) break;
    gone = await call("POST", `/api/v1/websites/sites/${made.account_id}/delete`, { confirm_domain: domain, expected_revision: made.revision });
    if (gone.status !== 409) break; // busy: an update or a backup still runs
    await sleep(10_000);
  }
  const listedStill = (await call("GET", "/api/v1/websites/sites")).json?.sites?.some((s) => s.domain === domain);
  await call("POST", `/api/v1/session/customers/${customer}/delete`, {});
  check(`${domain} is deleted`, listedStill === false, gone ? `HTTP ${gone.status} ${gone.text.slice(0, 200)}` : "the list could not be read");
} catch (error) {
  check(`${domain} is deleted`, false, `${error.message}; the guest script tries again`);
} finally {
  await browser.close();
}
const failures = checks.filter((ok) => !ok).length;
console.log(`${checks.length - failures} passed, ${failures} failed`);
process.exit(failures ? 1 : 0);
