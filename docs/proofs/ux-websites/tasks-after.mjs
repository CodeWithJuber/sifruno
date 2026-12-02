// tasks-before.mjs [TASK,...]: the six key tasks of the websites area as a
// busy admin does them in the AFTER panel (this branch), typed and clicked in
// Chrome at 1440x900, counting clicks, fields, keystrokes and screens.
// Writes S/tasks/before.json and a screenshot at the end of each task.
import { mkdirSync, readFileSync, writeFileSync, existsSync } from "node:fs";
import { join } from "node:path";
import { launch, signedIn, origin, host, settle, say, mask, leaks, S } from "./lib.mjs";

const set = "after";
const only = process.argv[2] ? process.argv[2].split(",") : null;
const out = join(S, "tasks");
mkdirSync(join(out, set), { recursive: true });
const resultFile = join(out, `${set}.json`);
const results = existsSync(resultFile) ? JSON.parse(readFileSync(resultFile, "utf8")) : {};

const WP = host("wp-a"), PHP = host("php-a");
const secret = (n = 20) => Array.from({ length: n }, () => "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"[Math.floor(Math.random() * 55)]).join("");

function counter(page) {
  const c = { clicks: 0, fields: new Set(), keystrokes: 0, screens: [], dialogs: 0, steps: [] };
  const seen = (url) => { const u = new URL(url); const s = u.pathname.replace(/[0-9a-f]{32}/g, ":id") + (u.searchParams.get("path") ? `?path=${u.searchParams.get("path")}` : ""); if (u.origin === origin && c.screens.at(-1) !== s) c.screens.push(s); };
  page.on("framenavigated", (f) => { if (f === page.mainFrame()) seen(f.url()); });
  return Object.assign(c, {
    async click(loc, what) { await loc.click(); c.clicks++; c.steps.push(`click ${what}`); },
    async fill(loc, text, field) { await loc.fill(text); c.fields.add(field); c.keystrokes += text.length; c.steps.push(`type ${field} (${text.length})`); },
    async select(loc, value, field) { await loc.selectOption(value); c.fields.add(field); c.clicks += 2; c.steps.push(`choose ${field}`); },
    key(n, what) { c.keystrokes += n; c.steps.push(`key ${what}`); },
    dialog(what) { c.dialogs++; c.screens.push(`dialog: ${what}`); },
    summary() { return { clicks: c.clicks, fields: c.fields.size, keystrokes: c.keystrokes, screens: c.screens.length, screenList: c.screens, steps: c.steps }; },
  });
}

async function waitFor(page, check, ms, what) {
  const end = Date.now() + ms;
  while (Date.now() < end) { if (await check()) return true; await page.waitForTimeout(2000); }
  throw new Error(`timed out waiting for ${what}`);
}

const tasks = {
  // 1a. A WordPress website, from New website to its finished setup. The
  // Site title follows the Domain, so it is not typed.
  async "1-wordpress"(page, c) {
    await page.goto(`${origin}/websites`); await settle(page);
    await c.click(page.getByTestId("new-website-link").first(), "New website");
    await settle(page);
    await c.fill(page.locator("#nw-domain"), WP, "domain");
    await c.fill(page.locator("#nw-admin-user"), "blogadmin", "username");
    await c.fill(page.locator("#nw-admin-email"), "owner@example.com", "email");
    await c.fill(page.locator("#nw-admin-password"), secret(), "password");
    await c.click(page.getByTestId("create-website"), "Create website");
    await waitFor(page, async () => (await page.getByTestId("job-succeeded").count()) + (await page.getByTestId("job-failed").count()) > 0, 15 * 60000, "the WordPress setup");
    const ok = await page.getByTestId("job-succeeded").count() > 0;
    return { ok, outcome: ok ? await page.getByTestId("site-protocol").innerText() : await page.getByTestId("job-failed").innerText() };
  },
  async "1-php"(page, c) {
    await page.goto(`${origin}/websites`); await settle(page);
    await c.click(page.getByTestId("new-website-link").first(), "New website");
    await settle(page);
    await c.click(page.locator('label[for="nw-kind-php"]'), "PHP site");
    await c.fill(page.locator("#nw-domain"), PHP, "domain");
    await c.click(page.getByTestId("create-website"), "Create website");
    await waitFor(page, async () => (await page.getByTestId("job-succeeded").count()) + (await page.getByTestId("job-failed").count()) > 0, 10 * 60000, "the PHP setup");
    const ok = await page.getByTestId("job-succeeded").count() > 0;
    return { ok, outcome: ok ? await page.getByTestId("site-protocol").innerText() : await page.getByTestId("job-failed").innerText() };
  },
  // 2. An alias, the certificate's state, Always use HTTPS.
  async "2-domains"(page, c) {
    await page.goto(`${origin}/websites`); await settle(page);
    await c.click(page.getByRole("link", { name: WP, exact: true }), "the website's name");
    await settle(page);
    await c.click(page.getByTestId("site-tab-domains"), "Domains and SSL");
    await settle(page);
    await c.click(page.getByTestId("open-add-domain"), "Add domain");
    c.dialog("Add a domain");
    await c.fill(page.getByTestId("add-domain-input"), `www.${WP}`, "alias");
    await c.click(page.getByTestId("add-domain"), "Add domain (in the dialog)");
    await page.getByTestId("domains-notice").waitFor({ timeout: 60000 });
    const certificate = await page.getByTestId("certificate-line").getAttribute("data-state");
    const sw = page.getByTestId("always-https-switch");
    const wasOn = (await sw.getAttribute("aria-checked")) === "true" || (await sw.getAttribute("data-checked")) !== null;
    let https = wasOn ? "already on" : "off";
    if (!wasOn && !(await sw.isDisabled())) {
      await c.click(sw, "Always use HTTPS");
      await page.getByTestId("always-https-status").waitFor({ timeout: 60000 });
      https = "turned on";
    }
    return { ok: true, outcome: `certificate ${certificate}; Always use HTTPS ${https}` };
  },
  // 3. Find a website's files from the menu, upload a file, edit a file.
  async "3-files"(page, c) {
    await page.goto(`${origin}/`); await settle(page);
    await c.click(page.getByTestId("nav-files"), "Files in the menu");
    await settle(page);
    await c.click(page.getByTestId("files-site").filter({ hasText: PHP }).getByTestId("files-site-open"), "Open files (opens public_html)");
    await settle(page);
    const chooser = page.waitForEvent("filechooser");
    await c.click(page.getByTestId("files-upload"), "Upload files");
    await (await chooser).setFiles({ name: "hello.txt", mimeType: "text/plain", buffer: Buffer.from("hello from the proof\n") });
    c.clicks += 2; c.steps.push("pick the file in the browser's file dialog (2 clicks)");
    await page.getByTestId("upload-row").filter({ hasText: "hello.txt" }).and(page.locator('[data-state="done"]')).waitFor({ timeout: 60000 });
    await settle(page);
    await c.click(page.getByRole("button", { name: "Edit hello.txt" }), "Edit hello.txt");
    await page.getByTestId("editor-text").waitFor();
    await c.click(page.getByTestId("editor-text"), "into the text");
    await page.keyboard.press("End"); await page.keyboard.type(" edited"); c.key(8, "End + ' edited'"); c.fields.add("file text");
    await c.click(page.getByTestId("editor-save"), "Save");
    await page.getByTestId("editor-status").filter({ hasText: "Saved" }).waitFor({ timeout: 30000 });
    await c.click(page.getByTestId("editor-close"), "Close");
    await settle(page);
    return { ok: true, outcome: "uploaded hello.txt and saved an edit" };
  },
  // 4. A database and a user, then phpMyAdmin.
  async "4-databases"(page, c) {
    await page.goto(`${origin}/websites`); await settle(page);
    await c.click(page.getByRole("link", { name: PHP, exact: true }), "the website's name");
    await settle(page);
    await c.click(page.getByTestId("site-tab-databases"), "Databases");
    await settle(page);
    await c.click(page.getByTestId("open-new-database"), "New database");
    c.dialog("New database");
    await c.fill(page.locator("#new-database-suffix"), process.env.DB || "shop", "database name");
    await c.click(page.getByTestId("new-database-dialog-submit"), "Create database");
    await page.getByTestId("databases-notice").filter({ hasText: "Created the database" }).waitFor({ timeout: 60000 });
    await settle(page);
    await c.click(page.getByTestId("open-new-user"), "New user");
    c.dialog("New database user");
    await c.fill(page.locator("#new-user-suffix"), process.env.DBU || "app", "user name");
    await c.fill(page.locator("#new-user-password"), secret(), "password");
    const chosen = await page.locator("#new-user-database").inputValue();
    if (!chosen) { const db = await page.locator("#new-user-database option").nth(1).getAttribute("value"); await c.select(page.locator("#new-user-database"), db, "database"); }
    await c.click(page.getByTestId("new-user-dialog-submit"), "Create user");
    await page.getByTestId("databases-notice").filter({ hasText: "with full access" }).waitFor({ timeout: 60000 });
    const popup = page.context().waitForEvent("page");
    await c.click(page.getByTestId("open-phpmyadmin"), "Open phpMyAdmin");
    const tab = await popup;
    await tab.waitForURL(/index\.php|sifruno-signon/, { timeout: 60000 }).catch(() => {});
    await tab.waitForLoadState("load", { timeout: 60000 }).catch(() => {});
    const title = await tab.title().catch(() => "closed");
    await tab.close().catch(() => {});
    return { ok: /phpMyAdmin/i.test(title), outcome: `phpMyAdmin tab title: ${title.replace(/^[^/]*\/ /, "")}` };
  },
  // 5. Back up now, restore, download as a cPanel backup.
  async "5-backups"(page, c) {
    await page.goto(`${origin}/websites`); await settle(page);
    await c.click(page.getByRole("link", { name: WP, exact: true }), "the website's name");
    await settle(page);
    await c.click(page.getByTestId("site-tab-backups"), "Backups");
    await settle(page);
    await c.click(page.getByTestId("back-up-now"), "Back up now");
    await waitFor(page, async () => (await page.getByTestId("snapshot-row").count()) > 0 && (await page.getByTestId("backup-running").count()) === 0 && await page.getByTestId("back-up-now").isEnabled(), 10 * 60000, "the backup");
    await c.click(page.getByTestId("restore-snapshot").first(), "Restore");
    c.dialog("Restore");
    await page.getByTestId("restore-form").waitFor();
    await c.fill(page.getByTestId("restore-confirm"), WP, "confirm domain");
    await c.click(page.getByTestId("confirm-restore"), "Restore files and database");
    await page.getByTestId("restore-dialog").waitFor({ state: "hidden", timeout: 60000 });
    await waitFor(page, async () => (await page.getByTestId("backup-running").count()) === 0 && (await page.getByTestId("last-restore").count()) > 0, 10 * 60000, "the restore");
    const restore = await page.getByTestId("last-restore").innerText();
    await c.click(page.getByTestId("export-open"), "Download as a cPanel backup");
    c.dialog("Download as a cPanel backup");
    await c.click(page.getByTestId("export-start"), "Make the file");
    await page.getByTestId("export-ready").waitFor({ timeout: 10 * 60000 });
    const download = page.waitForEvent("download");
    await c.click(page.getByTestId("export-download"), "Download the file");
    const file = await download;
    const name = file.suggestedFilename();
    await file.cancel().catch(() => {});
    return { ok: /cpmove-/.test(name), outcome: `restore: ${restore.split("\n")[0]}; download: ${name.replace(/[a-z0-9]+\.tar/, "USER.tar")}` };
  },
  // 6. A cron job, the logs, the usage.
  async "6-tools"(page, c) {
    await page.goto(`${origin}/websites`); await settle(page);
    await c.click(page.getByRole("link", { name: PHP, exact: true }), "the website's name");
    await settle(page);
    await c.click(page.getByTestId("site-tab-cron"), "Cron jobs");
    await settle(page);
    await c.click(page.getByTestId("cron-open-add"), "Add cron job");
    c.dialog("Add cron job");
    await c.fill(page.getByTestId("cron-command"), "php ~/public_html/index.php", "command");
    await c.click(page.getByTestId("cron-add"), "Add cron job (in the dialog)");
    await page.getByTestId("cron-outcome").waitFor({ timeout: 60000 });
    await c.click(page.getByTestId("site-tab-logs"), "Logs");
    await page.getByTestId("log-summary").first().waitFor();
    await c.click(page.getByTestId("log-tab-error"), "Error log");
    await settle(page);
    // Usage: the header shows the disk on every tab.
    await page.getByTestId("site-header-disk").waitFor({ timeout: 30000 });
    const usage = await page.getByTestId("site-header-disk").innerText();
    return { ok: true, outcome: `usage: ${usage}` };
  },
};

const browser = await launch();
const context = await signedIn(browser, "light", { width: 1440, height: 900 });
for (const [name, run] of Object.entries(tasks)) {
  if (only && !only.includes(name)) continue;
  const page = await context.newPage();
  page.setDefaultTimeout(30000);
  const errors = [];
  page.on("console", (m) => { if (m.type() === "error" || m.type() === "warning") errors.push(`${m.type()}: ${m.text()}`); });
  const c = counter(page);
  const started = Date.now();
  try {
    const r = await run(page, c);
    await mask(page);
    if (!(await leaks(page))) await page.screenshot({ path: join(out, set, `${name}.png`), fullPage: false });
    results[name] = { ...r, ...c.summary(), seconds: Math.round((Date.now() - started) / 1000), console: errors.map((e) => e.replaceAll(origin, "PANEL")) };
    say(`ok   ${name}: ${r.ok ? "PASS" : "FAIL"} ${r.outcome} | clicks ${c.clicks}, fields ${c.fields.size}, keys ${c.keystrokes}, screens ${c.summary().screens}`);
  } catch (error) {
    results[name] = { ok: false, error: String(error.message).split("\n")[0], ...c.summary(), console: errors };
    say(`FAIL ${name}: ${String(error.message).split("\n")[0]}`);
    await mask(page).catch(() => {});
    await page.screenshot({ path: join(out, set, `${name}-fail.png`) }).catch(() => {});
  }
  writeFileSync(resultFile, JSON.stringify(results, null, 2).replaceAll(origin, "PANEL"));
  await page.close();
}
await browser.close();
