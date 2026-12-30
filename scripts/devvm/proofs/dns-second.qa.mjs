// The second name server's line on Server health, run by `proof.sh
// dns-second` against a real panel and broker in the dev VM, after the guest
// script set the second server up: in step, behind on a named website, not
// answering with its alert, and in step again. Screenshots at 1440 and 390 px,
// light and dark, left to right and right to left.
//   node dns-second.qa.mjs <origin> <key-file> <out-dir> <guest-command> [chrome]
// guest-command makes the second server lag, catch up, stop and start.
import { execFileSync } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, guestCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const adminPassword = `qa second ${randomBytes(12).toString("hex")}`;
const checks = [], errors = [];
const check = (name, ok, detail = "") => { checks.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const guest = (...words) => {
  const out = execFileSync(guestCommand, words, { encoding: "utf8", timeout: 600_000 }).trim();
  console.log(out.replace(/^/gm, "    "));
  return out;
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
const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
const page = await context.newPage();
page.setDefaultTimeout(90_000);
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422)\b/.test(m.text())) errors.push(`console: ${m.text()} ${m.location().url}`); });
const by = (id) => page.getByTestId(id);
const line = () => by("second-name-server");
const json = (url) => page.evaluate(async (url) => (await fetch(url, { headers: { Accept: "application/json" } })).text(), url);

// waits, loading the page again, until the line shows state.
async function shows(state, seconds, what) {
  const since = Date.now();
  let got = "nothing";
  while (Date.now() - since < seconds * 1000) {
    await page.goto(`${origin}/server`);
    await line().waitFor();
    got = await line().getAttribute("data-state");
    if (got === state) return check(`${what}: ${(await line().innerText()).replace(/\s+/g, " ")}`, true);
    await sleep(5000);
  }
  return check(what, false, `it shows ${got}`);
}

async function shoot(name) {
  for (const [width, height] of [[1440, 900], [390, 844]]) {
    await page.setViewportSize({ width, height });
    for (const [look, dir] of [["light", "ltr"], ["dark", "ltr"], ["rtl", "rtl"]]) {
      // The panel's own switch, not the computer's: it sets this class.
      await page.evaluate(([dark, dir]) => {
        document.documentElement.classList.toggle("dark", dark);
        document.documentElement.dir = dir;
        scrollTo(0, 0);
      }, [look === "dark", dir]);
      await sleep(600);
      const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
      check(`${name}, ${look}, fits at ${width} px`, wide <= 1, `${wide} px too wide`);
      await page.screenshot({ path: join(outDir, `${width}-${look}-${name}.png`) });
    }
    await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
}

try {
  console.log("## 8. Server health in a browser");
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
  await by("signed-in-as").waitFor({ timeout: 180_000 });

  await shows("in_step", 120, "in step");
  await shoot("in-step");

  guest("lag");
  const behind = guest("domain");
  await shows("behind", 120, "behind after a zone it cannot copy");
  check(`it names ${behind}`, (await line().innerText()).includes(behind));
  await shoot("behind");
  guest("catch-up");
  await shows("in_step", 120, "in step again");

  guest("stop-second");
  await shows("no_answer", 120, "with the second server off");
  await shoot("no-answer");
  // The checks run every five minutes and report what two in a row found.
  const since = Date.now();
  let alerts = "";
  while (Date.now() - since < 900_000 && !alerts.includes("The second name server does not answer")) {
    await sleep(20_000);
    alerts = await json("/api/v1/alerts");
  }
  check(`the alert is raised, after ${Math.round((Date.now() - since) / 1000)} s`, alerts.includes("The second name server does not answer"), alerts.slice(0, 300));
  guest("start-second");
  await shows("in_step", 180, "in step after it is back");
  check("no errors in the browser", errors.length === 0, errors.join("; "));
} catch (error) {
  check("the browser checks ran to the end", false, error.message);
} finally {
  await browser.close();
}
const failed = checks.filter((ok) => !ok).length;
console.log(`${checks.length - failed} passed, ${failed} failed`);
process.exit(failed || !checks.length ? 1 : 0);
