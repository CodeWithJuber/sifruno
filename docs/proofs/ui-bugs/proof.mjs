// The ui-bugs slice on a real server: the sign-in link's first click, the
// Domains tab with 253-character names, the console while Move reads an
// untrusted WHM certificate, and the cPanel backup file's check.
//   <print the access key> | node proof.mjs <origin> <out-dir> <label> [chrome]
// The access key comes on stdin and stays in this process; nothing prints
// it. <origin> is the panel's loopback port forwarded here, so the access
// key sign-in shows, as on the server. A stand-in WHM with a self-signed
// certificate answers at whm.example.com:2087 (the server's /etc/hosts
// names its own address so), so no address appears on screen.
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright";

const [origin, outDir, label, chrome] = process.argv.slice(2);
if (!origin || !outDir || !label) throw new Error("usage: <key> | node proof.mjs <origin> <out-dir> <label> [chrome]");
mkdirSync(outDir, { recursive: true });
const accessKey = readFileSync(0, "utf8").trim();
if (accessKey.length !== 43) throw new Error("the access key on stdin is not 43 characters");
const results = [];
const record = {};
const check = (name, ok, detail = "") => { results.push(Boolean(ok)); console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? ` (${detail})` : ""}`); };
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const browser = await chromium.launch({ headless: true, ...(chrome ? { executablePath: chrome } : {}) });
const keyLink = (page) => page.getByRole("button", { name: "Sign in with the server's access key instead", exact: true });
const shot = (page, name, fullPage = false) => page.screenshot({ path: join(outDir, `${name}-${label}.png`), fullPage });

// Every failed answer and console error a page meets.
function watch(page) {
  const seen = [];
  page.on("response", (r) => { if (r.status() >= 400) seen.push(`${r.request().method()} ${new URL(r.url()).pathname} ${r.status()}`); });
  page.on("console", (m) => { if (m.type() === "error") seen.push(`console: ${m.text()}`); });
  page.on("pageerror", (e) => seen.push(`pageerror: ${e.message}`));
  return seen;
}

async function signIn(page) {
  await page.goto(origin + "/websites");
  await page.getByTestId("admin-sign-in").waitFor();
  await keyLink(page).click();
  const opened = await page.getByTestId("key-sign-in").waitFor({ timeout: 3000 }).then(() => true, () => false);
  if (opened) {
    await page.getByLabel("Access key", { exact: true }).fill(accessKey);
    await page.getByTestId("key-sign-in").locator('button[type="submit"]').click();
    await page.getByTestId("signed-in-as").waitFor({ timeout: 60_000 });
  }
  return opened;
}

const call = (page, method, url, body) => page.evaluate(async ({ method, url, body }) => {
  const headers = { Accept: "application/json" };
  if (method !== "GET") {
    const session = await (await fetch("/api/v1/session")).json();
    headers["Content-Type"] = "application/json";
    headers["X-CSRF-Token"] = session.csrf_token;
  }
  const response = await fetch(url, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  return { status: response.status, text: await response.text() };
}, { method, url, body });

try {
  console.log(`## 1. One click on "Sign in with the server's access key instead" (${label})`);
  const ways = {
    "untouched (Username has focus)": async () => {},
    "a letter typed in Username, then deleted": async (page) => { await page.getByTestId("sign-in-username").pressSequentially("a"); await page.getByTestId("sign-in-username").press("Backspace"); },
    "2 digits typed in the 6-digit code": async (page) => { await page.getByLabel("6-digit code").click(); await page.getByLabel("6-digit code").pressSequentially("12"); },
  };
  record.firstClick = [];
  for (const width of [1440, 390]) {
    for (const [way, use] of Object.entries(ways)) {
      const ctx = await browser.newContext({ viewport: { width, height: 844 } });
      const page = await ctx.newPage();
      await page.goto(origin + "/websites");
      await page.getByTestId("admin-sign-in").waitFor();
      await sleep(400);
      await use(page);
      const before = await keyLink(page).boundingBox();
      await keyLink(page).click();
      const opened = await page.getByTestId("key-sign-in").waitFor({ timeout: 3000 }).then(() => true, () => false);
      const after = opened ? null : await keyLink(page).boundingBox();
      record.firstClick.push({ width, way, opened, moved: after ? Math.round(after.y - before.y) : 0 });
      check(`${width} px, ${way}: one click opens the access-key form`, opened, opened ? "" : `the link moved ${Math.round(after.y - before.y)} px down`);
      if (way.startsWith("2 digits")) await shot(page, `sign-in-one-click-${width}`);
      await ctx.close();
    }
  }
  {
    const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true });
    const page = await ctx.newPage();
    await page.goto(origin + "/websites");
    await page.getByTestId("admin-sign-in").waitFor();
    await page.getByLabel("6-digit code").tap();
    await page.getByLabel("6-digit code").pressSequentially("12");
    await keyLink(page).tap();
    const opened = await page.getByTestId("key-sign-in").waitFor({ timeout: 3000 }).then(() => true, () => false);
    record.firstTap = opened;
    check("390 px touch screen, 2 digits typed in the code: one tap opens the access-key form", opened);
    await ctx.close();
  }

  console.log("\n## Sign in with the access key (one click on the link)");
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await ctx.newPage();
  const seen = watch(page);
  check("one click on the link, then the key, signs in", await signIn(page));

  console.log("\n## 2. The Domains tab with 253-character names");
  // A website whose Main domain is 253 characters (63-character labels),
  // made with New website's own API before the before-run, and an alias of
  // the same length added and removed through the tab's own dialogs.
  const labels = (...parts) => parts.join(".");
  const mainDomain = labels("l".repeat(63), "m".repeat(63), "n".repeat(63), "o".repeat(49), "example", "com");
  const longAlias = labels("p".repeat(63), "q".repeat(63), "r".repeat(63), "s".repeat(49), "example", "com");
  const site = JSON.parse((await call(page, "GET", "/api/v1/websites/sites")).text).sites.find((s) => s.domain === mainDomain);
  check(`the website with a ${mainDomain.length}-character Main domain is there`, site);
  const domainsURL = `${origin}/websites/sites/${site.account_id}/domains`;
  // Where the page or a dialog reaches past the viewport, if anywhere.
  const measure = (scope) => page.evaluate((scope) => {
    document.scrollingElement.scrollLeft = 0;
    const vw = document.documentElement.clientWidth;
    const past = [...document.querySelectorAll(`${scope} *`)].filter((el) => { const b = el.getBoundingClientRect(); return b.width > 0 && (b.right > vw + 1 || b.left < -1); });
    return { page: document.documentElement.scrollWidth, viewport: vw, past: past.length };
  }, scope);
  const fits = (m) => m.page <= m.viewport + 1 && m.past === 0;
  const say = (m) => `page ${m.page} px in a ${m.viewport} px viewport, ${m.past} element(s) past its edge`;
  record.domains = [];
  // Remove the alias if an earlier run added it, then add it: each change's
  // notice names the domain.
  await page.setViewportSize({ width: 390, height: 900 });
  await page.goto(domainsURL);
  await page.getByTestId("domains-list").waitFor();
  if (await page.locator(`[data-testid=domain-row][data-domain="${longAlias}"]`).count()) {
    await page.locator(`[data-testid=domain-row][data-domain="${longAlias}"]`).getByTestId("remove-domain").click();
    await page.getByTestId("remove-domain-dialog").waitFor();
    await sleep(300);
    const dialog = await measure("[data-testid=remove-domain-dialog]");
    record.domains.push({ view: "Remove dialog, 390", ...dialog });
    check(`390 px, the Remove dialog for the long alias: ${say(dialog)}`, fits(dialog));
    await shot(page, "domains-long-remove-390");
    await page.getByTestId("confirm-remove-domain").click();
    await page.getByTestId("remove-domain-dialog").waitFor({ state: "detached", timeout: 11 * 60_000 });
    await page.getByTestId("domains-notice").waitFor();
    const removed = await measure("main");
    record.domains.push({ view: "after Remove, 390", ...removed });
    check(`390 px, the tab with "Removed ..." showing: ${say(removed)}`, fits(removed));
  }
  await page.getByTestId("open-add-domain").click();
  await page.getByTestId("add-domain-input").fill(longAlias);
  await page.getByTestId("add-domain").click();
  await page.getByTestId("add-domain-dialog").waitFor({ state: "detached", timeout: 11 * 60_000 });
  await page.getByTestId("domains-notice").waitFor();
  for (const width of [390, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await sleep(300);
    const added = await measure("main");
    record.domains.push({ view: `after Add, ${width}`, ...added });
    check(`${width} px, the tab with "Added ..." showing: ${say(added)}`, fits(added));
    await shot(page, `domains-long-added-${width}`, true);
  }
  for (const dir of ["ltr", "rtl"]) {
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(domainsURL);
      await page.getByTestId("domains-list").waitFor();
      if (dir === "rtl") await page.evaluate(() => { document.documentElement.dir = "rtl"; document.documentElement.lang = "ar"; });
      await sleep(400);
      const tab = await measure("main");
      await shot(page, `domains-long-${dir}-${width}`, true);
      await page.getByTestId("open-add-domain").click();
      await page.getByTestId("add-domain-dialog").waitFor();
      await sleep(300);
      const dialog = await measure("[data-testid=add-domain-dialog]");
      if (dir === "ltr" || width === 390) await shot(page, `domains-long-add-${dir}-${width}`);
      await page.keyboard.press("Escape");
      await page.getByTestId("add-domain-dialog").waitFor({ state: "detached" });
      record.domains.push({ view: `${dir} ${width} tab`, ...tab }, { view: `${dir} ${width} Add domain dialog`, ...dialog });
      check(`${dir} ${width} px, the tab: ${say(tab)}`, fits(tab));
      check(`${dir} ${width} px, the Add domain dialog: ${say(dialog)}`, fits(dialog));
    }
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  const text = await page.evaluate(() => document.querySelector("main").innerText.replace(/\s+/g, ""));
  check("both full names are on the page as text, to read and copy", text.includes(mainDomain) && text.includes(longAlias));

  console.log("\n## 3. Move from a cPanel server whose WHM certificate is self-signed");
  await page.goto(origin + "/websites/move");
  await page.getByTestId("move-from-cpanel").click();
  await page.getByTestId("move-whm-address").fill("whm.example.com:2087");
  await page.getByTestId("move-whm-secret").fill("A".repeat(32));
  seen.length = 0;
  await page.getByTestId("move-whm-connect").click();
  await page.getByTestId("move-certificate").waitFor({ timeout: 60_000 });
  await sleep(1000);
  record.whmConsole = [...seen];
  console.log(`  failed answers and console errors at Connect: ${seen.length ? seen.join(" | ") : "none"}`);
  check("the certificate step shows its fingerprint", /([0-9A-F]{2}:){31}[0-9A-F]{2}/.test(await page.getByTestId("move-certificate-fingerprint").innerText()));
  check("reading WHM's certificate logs no HTTP error in the console", seen.length === 0);
  await shot(page, "move-certificate-1440");
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(300);
  await shot(page, "move-certificate-390", true);
  await page.setViewportSize({ width: 1440, height: 900 });

  console.log("\n## 6. A file that is not a cPanel backup file");
  await page.goto(origin + "/websites/move");
  await page.getByTestId("move-from-archive").click();
  const picker = page.getByTestId("move-backup-file");
  check("the backup file picker is the Input's file variant", (await picker.getAttribute("data-variant")) === "file");
  await picker.setInputFiles({ name: "site.zip", mimeType: "application/zip", buffer: Buffer.from("PK") });
  await page.getByTestId("move-backup-send").click();
  const said = await page.locator("#move-backup-file-error").innerText();
  record.archiveError = said;
  console.log(`  the field says: ${said}`);
  check("it says what is wrong in the glossary's words, without cpmove", /cPanel backup file/.test(said) && !/cpmove/.test(said));
  await shot(page, "move-backup-wrong-file-1440");
  await ctx.close();
} catch (error) {
  check("run completed", false, String(error?.message ?? error).slice(0, 400));
}
await browser.close();
writeFileSync(join(outDir, `results-${label}.json`), JSON.stringify(record, null, 1));
const failed = results.filter((ok) => !ok).length;
console.log(`\n${results.length - failed} passed, ${failed} failed`);
process.exitCode = failed ? 1 : 0;
