// Mail health on a website's Email page, run by `proof.sh email-health` in a
// browser against the panel in the dev VM, after email-health.guest.sh start
// made the websites: the verdict and its lines for a website whose records
// are in place; its DMARC record deleted (by the guest script), "Check again"
// saying it needs fixing; and "Write the records" bringing it back, checked
// again by itself. The browser signs in with the panel's access key, as the
// admin on the server itself. Screenshots at 1440 and 390 px, light and dark,
// left to right and right to left. It prints no key.
//   node email-health.qa.mjs <origin> <key-file> <out-dir> <guest-command> [chrome]
// guest-command runs a step of email-health.guest.sh in the VM: website
// prints the first website's domain and account id, remove-dmarc deletes its
// DMARC record.
import { execFileSync } from "node:child_process";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, keyFile, outDir, guestCommand, chrome] = process.argv.slice(2);
mkdirSync(outDir, { recursive: true });
const checks = [], errors = [];
const check = (name, ok, detail = "") => { checks.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${!ok && detail ? ` (${detail})` : ""}`); return Boolean(ok); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const guest = (...words) => {
  const out = execFileSync(guestCommand, words, { encoding: "utf8", timeout: 600_000 }).trim();
  console.log(out.replace(/^/gm, "    "));
  return out;
};

const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}) });
const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
const page = await context.newPage();
page.setDefaultTimeout(90_000);
page.on("pageerror", (e) => errors.push(`pageerror: ${e.message}`));
// A check made too soon answers 429, which the page waits out.
page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|409|422|429)\b/.test(m.text())) errors.push(`console: ${m.text()} ${m.location().url}`); });
const by = (id) => page.getByTestId(id);
const health = () => by("mail-health");
const text = async (locator) => (await locator.innerText()).replace(/\s+/g, " ").trim();

// The section only, opened up, in each look.
async function shoot(name) {
  for (const [width, height] of [[1440, 900], [390, 844]]) {
    await page.setViewportSize({ width, height });
    for (const [look, dir] of [["light", "ltr"], ["dark", "ltr"], ["rtl", "rtl"]]) {
      // The panel's own switch, not the computer's: it sets this class.
      await page.evaluate(([dark, dir]) => {
        document.documentElement.classList.toggle("dark", dark);
        document.documentElement.dir = dir;
      }, [look === "dark", dir]);
      await health().scrollIntoViewIfNeeded();
      await sleep(400);
      const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
      check(`${name}, ${look}, fits at ${width} px`, wide <= 1, `${wide} px too wide`);
      await health().screenshot({ path: join(outDir, `${width}-${look}-${name}.png`) });
    }
    await page.evaluate(() => { document.documentElement.classList.remove("dark"); document.documentElement.dir = "ltr"; });
  }
  await page.setViewportSize({ width: 1440, height: 900 });
}

// The state of one check's line.
const line = (check) => by(`mail-health-${check}`).getAttribute("data-state");

// Presses "Check again" until the line shows the state, a few seconds apart.
async function until(checkName, state, seconds, what) {
  const since = Date.now();
  let got = "";
  while (Date.now() - since < seconds * 1000) {
    await by("mail-health-check").click();
    await page.waitForFunction(() => document.querySelector('[data-testid="mail-health"]')?.getAttribute("aria-busy") === "false");
    got = await line(checkName).catch(() => "");
    if (got === state) return check(what, true);
    await sleep(6000);
  }
  return check(what, false, `${checkName} shows ${got || "nothing"}`);
}

try {
  console.log("\n## 6. Mail health in a browser");
  const [domain, account] = guest("website").split(/\s+/);
  const signIn = await page.request.post(`${origin}/api/v1/session/login`, { data: { access_key: readFileSync(keyFile, "utf8").trim() }, headers: { Origin: origin } });
  check("the browser signs in with the access key", signIn.status() === 200, String(signIn.status()));
  await page.goto(`${origin}/websites/sites/${account}/email`);
  await by("mail-health-verdict").waitFor();
  const verdict = await health().getAttribute("data-verdict");
  console.log(`  ${await text(by("mail-health-verdict"))}`);
  check(`the verdict for ${domain} is shown: ${verdict}`, ["unknown", "refused", "ok"].includes(verdict), verdict);
  const ok = await by("mail-health-ok").innerText().catch(() => "");
  check(`the lines that are OK are folded away: ${ok.split("\n")[0]}`, /checks? (is|are) OK|Show the checks/.test(ok), ok);
  for (const name of ["mx", "spf", "dkim", "dmarc"]) check(`${name} is OK`, await line(name) === "ok", await line(name));
  const ptr = await text(by("mail-health-ptr"));
  console.log(`  ${ptr}`);
  check("the reverse name's line comes first and says why", (await by("mail-health-problems").innerText()).startsWith("This server's address has a matching name"), ptr);
  check("the page says that the answers came from this server's resolver", await by("mail-health-fallback").isVisible());
  await by("mail-health-ok").locator(":scope > summary").click();
  await shoot("in-place");
  await by("mail-health-ok").locator(":scope > summary").click();

  guest("remove-dmarc");
  await until("dmarc", "fix", 90, "after the DMARC record is deleted, Check again says it needs fixing");
  console.log(`  ${await text(by("mail-health-verdict"))}`);
  console.log(`  ${await text(by("mail-health-dmarc"))}`);
  check("the verdict counts it", /Some mail may land in spam: \d+ things? to fix\.|refused by big providers/.test(await text(by("mail-health-verdict"))));
  check("and the line says why and what to do", /no DMARC record/.test(await text(by("mail-health-dmarc-why"))) && /Write the records above/.test(await text(by("mail-health-dmarc-next"))));
  await shoot("needs-fixing");

  await by("mail-health-write").click();
  await by("write-dns-dialog").waitFor();
  await page.waitForFunction(() => [...document.querySelectorAll('[data-testid="dns-change"]')].some((li) => li.textContent.includes("_dmarc")), null, { timeout: 60_000 });
  check("Write the records opens the dialog, which lists the DMARC record", true);
  await by("confirm-write-dns").click();
  await by("write-dns-dialog").waitFor({ state: "detached" });
  // The page checks again by itself after the write.
  const since = Date.now();
  while (Date.now() - since < 60_000 && await line("dmarc").catch(() => "") !== "ok") await sleep(2000);
  if (await line("dmarc").catch(() => "") !== "ok") await until("dmarc", "ok", 90, "a later check finds it");
  check("after writing, Mail health checks again and DMARC is OK", await line("dmarc") === "ok");
  console.log(`  ${await text(by("mail-health-verdict"))}`);
  await shoot("written");
  check("no errors in the browser", errors.length === 0, errors.join("; "));
} catch (error) {
  check("the browser checks ran to the end", false, error.message);
} finally {
  await browser.close();
}
const failed = checks.filter((ok) => !ok).length;
console.log(`${checks.length - failed} passed, ${failed} failed`);
process.exit(failed || !checks.length ? 1 : 0);
