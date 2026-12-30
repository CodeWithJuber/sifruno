// The apps of "New website", run by `proof.sh apps` against the real panel and
// broker in the dev VM. A browser makes a Joomla and a Nextcloud website from
// the wizard, sees a wrong download refused, and makes a WordPress website
// afterwards; apps.guest.sh says what the server has. It prints no password,
// key or code. The VM needs to reach update.joomla.org and
// download.nextcloud.com.
//   node apps.qa.mjs <origin> <key-file> <out-dir> <domain-suffix> <guest> <guest-dir> <port> [chrome-executable]
import { spawnSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, suffix, guest, dir, port, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
let failed = 0;
const check = (name, ok, detail = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); };
const step = (title) => console.log(`\n## ${title}`);
const passwords = [];
const newPassword = () => { const p = `proof-${randomBytes(12).toString("hex")}`; passwords.push(p); return p; };
// server ARGS: one command of apps.guest.sh; input goes to its stdin. A
// failed check there fails this run.
function server(args, input = "", quiet = false) {
  const run = spawnSync(guest, args, { input, encoding: "utf8", maxBuffer: 1 << 24 });
  if (!quiet) process.stdout.write(run.stdout);
  if (run.status !== 0) { failed++; process.stdout.write(`FAIL  apps.guest.sh ${args[0]} exit ${run.status}\n${run.stderr.slice(-2000)}`); }
  return run.stdout.trim();
}

const browser = await chromium.launch(chrome ? { executablePath: chrome } : {});
const page = await (await browser.newContext({ viewport: { width: 1280, height: 900 } })).newPage();
const shot = (name) => page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true });

async function setUpAdmin() {
  await page.goto(origin + "/");
  await page.locator("#access-key").fill(readFileSync(keyFile, "utf8").trim());
  await page.keyboard.press("Enter");
  await page.getByLabel("Username", { exact: true }).fill("proofadmin");
  const password = newPassword();
  for (const field of await page.locator("#setup-password, #setup-confirm").all()) await field.fill(password);
  await page.getByRole("button", { name: "Continue" }).click();
  const secret = (await page.getByTestId("setup-secret").textContent()).replace(/\s+/g, "");
  const bits = [...secret].map((c) => "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0")).join("");
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000)));
  const hash = createHmac("sha1", Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)))).update(counter).digest();
  await page.getByLabel("6-digit code from the app").fill(String((hash.readUInt32BE(hash[19] & 15) & 0x7fffffff) % 1000000).padStart(6, "0"));
  await page.getByRole("button", { name: "Create admin account" }).click();
  await page.getByRole("button", { name: "Create admin account" }).waitFor({ state: "detached" });
}

// make fills "New website" and waits for the job to end; answers "succeeded"
// or "failed".
async function make(kind, domain, password) {
  await page.goto(origin + "/websites/new");
  await page.getByTestId("new-website-form").waitFor();
  if (kind !== "wordpress") {
    await page.getByText("Another app", { exact: true }).click();
    await page.getByTestId("app-choice").getByText(kind === "joomla" ? "Joomla" : "Nextcloud", { exact: true }).click();
  }
  await page.locator("#nw-domain").fill(domain);
  await page.locator("#nw-admin-user").fill("siteadmin");
  await page.locator("#nw-admin-email").fill("admin@example.com");
  await page.locator("#nw-admin-password").fill(password);
  await shot(`${domain}-form`);
  await page.getByTestId("create-website").click();
  const ok = page.getByTestId("job-succeeded"), bad = page.getByTestId("job-failed");
  // As long as the panel itself gives an app (AppTimeout), and a little more, so
  // that an install that takes too long ends with the panel's own words.
  await ok.or(bad).waitFor({ timeout: 35 * 60_000 });
  await shot(`${domain}-end`);
  return (await ok.count()) ? "succeeded" : "failed";
}

const domains = { joomla: `joomla-${suffix}`, nextcloud: `cloud-${suffix}`, wordpress: `wp-${suffix}` };
const users = {};
try {
  step("The admin's sign-in");
  await setUpAdmin();
  server(["sample", dir]);
  for (const kind of ["joomla", "nextcloud"]) {
    step(`A ${kind} website from the wizard`);
    const domain = domains[kind], password = newPassword();
    const state = await make(kind, domain, password);
    check(`the wizard makes ${domain}`, state === "succeeded", state === "failed" ? await page.getByTestId("job-failed").innerText() : "");
    if (state !== "succeeded") throw new Error(`no ${kind} website`);
    check("the last page has Open and Open admin", (await page.getByTestId("open-site").count()) === 1 && (await page.getByTestId("open-admin").count()) === 1);
    check("it says that the panel does not update the app, and where to", /The panel does not update .+: use its own admin pages\./.test(await page.getByTestId("app-after").innerText()));
    users[kind] = server(["user", domain, dir, port], "", true);
    server(["visit", kind, domain, users[kind]]);
    server(["signin", kind, domain, "siteadmin"], `${password}\n`);
  }
  server(["stop-sample", dir]);

  step("A file in Nextcloud, a backup and a restore");
  const cloudPassword = `${passwords.at(-1)}\n`, cloud = domains.nextcloud;
  server(["put", cloud, "siteadmin", "proof.txt", "kept by the backup"], cloudPassword);
  server(["get", cloud, "siteadmin", "proof.txt", "kept by the backup"], cloudPassword);
  server(["put", cloud, "siteadmin", "dump.sql", "a person's own file"], cloudPassword);
  server(["get", cloud, "siteadmin", "dump.sql", "a person's own file"], cloudPassword);
  server(["chunked", cloud, "siteadmin", "large.bin"], cloudPassword);
  server(["storage", dir, port]);
  const backup = server(["roundtrip", cloud, dir, port], "", true);
  check("the Nextcloud website is backed up", /^[0-9a-f]{64}$/.test(backup), backup);
  server(["del", cloud, "siteadmin", "proof.txt"], cloudPassword);
  server(["restore", cloud, backup, dir, port]);
  server(["get", cloud, "siteadmin", "proof.txt", "kept by the backup"], cloudPassword);

  step("A download that is not the listed file");
  server(["badsum", "on"]);
  const bad = `bad-${suffix}`;
  const state = await make("joomla", bad, newPassword());
  server(["badsum", "off"]);
  check("the job fails", state === "failed");
  check("it stopped at the checksum", /checksum/.test(await page.getByTestId("job-failed").innerText()));
  check("what the job made is removed", server(["user", bad, dir, port], "", true) === "");

  step("A WordPress website afterwards");
  const made = await make("wordpress", domains.wordpress, newPassword());
  check("the wizard makes WordPress", made === "succeeded");
  users.wordpress = server(["user", domains.wordpress, dir, port], "", true);
  server(["visit", "wordpress", domains.wordpress, users.wordpress]);

  step("No password left behind");
  server(["leaks", dir], passwords.join("\n") + "\n");

  step("Delete");
  for (const kind of Object.keys(users)) {
    server(["delete", domains[kind], dir, port]);
    server(["gone", users[kind]]);
  }
} catch (error) {
  failed++;
  console.log(`FAIL  the run stopped: ${String(error.message ?? error).split("\n")[0]}`);
  await shot("stopped").catch(() => {});
} finally {
  await browser.close();
}
console.log(`\n# failures: ${failed}`);
process.exit(failed ? 1 : 0);
