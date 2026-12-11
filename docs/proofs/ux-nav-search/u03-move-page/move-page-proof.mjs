// Browser proof for unit u03-move-page (batch ux-nav-search): a move's page
// and the "Move a website here" steps, read on a phone (390 px) and a
// desktop (1440 px).
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/wordpress-api.ts parseJob, migration-record.ts,
// migration-api.ts, migration-server.ts, migration-archive.ts). No panel
// server, no root broker and no dev VM are involved. Nothing here is a
// secret: the session token is 43 letters "c", ids are one repeated hex
// digit, names are example.com / TEST-NET addresses. The one non-synthetic
// text is the maintainer's error (its database name is already public in
// the repository's history, commit ea9798d).
//
//   node move-page-proof.mjs <origin> <out-dir> <before|after>
import { createRequire } from "node:module";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, label] = process.argv.slice(2);
if (!origin || !outDir || !label) {
  console.error("usage: node move-page-proof.mjs <origin> <out-dir> <before|after>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });
const after = label === "after";

// ---- Synthetic data ----------------------------------------------------------

const now = new Date();
const at = (minutes) => new Date(now.getTime() + minutes * 60 * 1000).toISOString();
const id = (digit) => digit.repeat(32);
const csrf = "c".repeat(43);
const adminSession = { authenticated: true, csrf_token: csrf, expires_at: at(600), username: "admin", role: "admin" };
const customerSession = { authenticated: true, csrf_token: csrf, expires_at: at(600), username: "bakery", role: "customer", routes: ["GET /api/v1/session", "GET /api/v1/websites/sites"] };

const host = "srv1.my-cloud-server.example.com";
const titles = [
  ["source", "Read the website on the old server"], ["php", "Install the site's PHP version"], ["account", "Create the hosting account"],
  ["web", "Put the site live with PHP"], ["files", "Copy the website's files"], ["database", "Copy the databases"], ["cron", "Copy the scheduled jobs"],
  ["ssl", "Copy the website's certificate"], ["verify", "Compare the copy with the old site"], ["key", "Remove the migration key from the old server"],
];
const steps = (states, messages = {}) => titles.map(([name, title], i) => ({
  name, title, state: states[i], message: messages[name] ?? (states[i] === "done" ? "Done." : ""), technical: "",
  started_at: states[i] === "pending" ? "" : at(-30 + i), finished_at: ["done", "failed", "skipped"].includes(states[i]) ? at(-29 + i) : "",
}));
const verifyOk = { running: false, ran: true, cutover_allowed: true, verdict: "CUTOVER ALLOWED: every compared page and closed URL matches the old site",
  pages_compared: 12, pages_pass: 12, pages_warn: 0, pages_fail: 0, probes_pass: 2, probes_fail: 0, problems: [], lines: ["PASS / 200", "PASS /shop 200"], finished_at: at(-2), why: "", next: "" };
const activity = [
  { at: at(-31), actor: "admin", what: "Started the move of the hosting account from the old server." },
  { at: at(-20), actor: "local-operator", what: "Copied the website's files." },
];
const migration = (change = {}) => ({
  source: id("e"), source_host: host, source_user: "shop", tier: "native", php_source: "ea-php81", wordpress: true,
  databases: ["shop_wp"], database_users: ["shop_wp"], tables: [], notes: [], verify: null, gate: "closed", accepted: null,
  address: "203.0.113.10", dns: [], key_removed: true, activity, certificate: null, ...change,
});
const job = (digit, change) => ({
  id: id(digit), kind: "migration", domain: "shop.example.com", username: "shop", php_version: "8.1", state: "running",
  steps: steps(Array(10).fill("pending")), error: null, result: null, actor: "local-operator", created_at: at(-31), updated_at: at(-1),
  migration: migration(), ...change,
});

// The maintainer's error, word for word (internal/wizard runner.go stepWhat + migrate.go ExplainMigration on base e08b136).
const sourceWhat = "The website on the old server cannot be moved as it is.";
const sourceWhy = "The old server's account cannot be moved as it is. a database name lacks the account's prefix: the database \"becoming_backup-5.26.2024_17-48-04_thinkli1.tar\" does not carry the account's becoming_ prefix. Rename it on the old server to start with the account's name and _ first.";
const databaseWhy = "A database could not be copied. The old server's dump of shop_wp stopped part-way: mysqldump lost the connection after 214 of 380 tables.";

// Notes as the Go side words them (sitemodel.go, migrate.go, cpsource.go of PR #71, migrate_archive.go).
const notes = [
  "The database \"shop_backup-5.26.2024_17-48-04_shop.tar\" stays on the old server and is not copied: its name holds characters other than letters, digits and _, which a database name here cannot hold. The rest of the website moves without it. If a website uses it, export it there (phpMyAdmin, Export) and import it into a new database on the website's Databases tab.",
  "The database user \"shop-legacy\" is not copied, nor its grants: its name holds characters other than letters, digits and _, or is longer than 47 characters, which a database user name here cannot. If a website signs in with it, make a database user on the website's Databases tab, grant it the database, and put the new name and password in the website's settings (wp-config.php for WordPress).",
  "The site's other domains (shop-old.example.com, shop.example.net) were not added; this version moves the main domain. Add them on the website's Domains tab.",
  "A scheduled-job line was not copied: MAILTO=\"ops@example.com\".",
  "A scheduled job calls a program path from cPanel (such as /usr/local/bin/php or /opt/cpanel). It was copied as it is; change the path on the website's Jobs tab.",
  "Check before cutover: .htaccess line 12 (Header always set X-Frame-Options SAMEORIGIN): this server sends the header itself; check the response once the website is here.",
  "The move leaves out 2 link(s) outside public_html: nodevenv/app/20 (to /opt/alt/alt-nodejs20/root), virtualenv/api/3.11 (to /opt/alt/python311). Each names a place outside the account's home, or the old home by its full path, as the links of an app set up with CloudLinux's Python or Node.js selector do (to /opt/alt); a copy would not keep working here. Set that app up again on this server once the website is here.",
  "The old server runs PHP \"ea-php56\"; this server offers 7.4 to 8.4, so the copy runs PHP 7.4. Check the preview for errors.",
];

const jobs = {
  running: job("a", { steps: steps(["done", "skipped", "done", "done", "running", "pending", "pending", "pending", "pending", "pending"]) }),
  "failed-source": job("b", {
    domain: "", username: "becoming", php_version: "", state: "failed",
    steps: steps(["failed", "skipped", "skipped", "skipped", "skipped", "skipped", "skipped", "skipped", "skipped", "done"], { source: sourceWhy, key: "The migration key was removed from the old server." }),
    error: { step: "source", what: sourceWhat, why: sourceWhy, next: "Fix what the message names on the old server, then move the website again.", technical: "step source" },
    migration: migration({ source_user: "becoming", wordpress: false, databases: [], database_users: [] }),
  }),
  "failed-database": job("c", {
    state: "failed",
    steps: steps(["done", "skipped", "done", "done", "done", "failed", "skipped", "skipped", "skipped", "done"], { database: databaseWhy }),
    error: { step: "database", what: "The databases could not be copied.", why: databaseWhy, next: "Fix what the message names, and check that MariaDB runs on both servers (Technical details has its own message), then move the website again.", technical: "step database; the old server printed: mysqldump: Error 2013: Lost connection to server during query when dumping table `wp_posts` at row: 51234" },
  }),
  "finished-notes": job("d", {
    state: "succeeded", steps: steps(Array(10).fill("done").map((s, i) => (i === 1 ? "skipped" : s))),
    result: { url: "https://shop.example.com/", admin_url: "https://shop.example.com/wp-admin/", wordpress_version: "", account_id: id("f"), database: "shop_wp" },
    migration: migration({ notes, tables: [{ database: "shop_wp", table: "wp_options", source: 412, copy: 410 }], verify: verifyOk, gate: "closed" }),
  }),
  "waiting-cutover": job("1", {
    state: "succeeded", steps: steps(Array(10).fill("done").map((s, i) => (i === 1 ? "skipped" : s))),
    result: { url: "https://shop.example.com/", admin_url: "https://shop.example.com/wp-admin/", wordpress_version: "", account_id: id("f"), database: "shop_wp" },
    migration: migration({ notes: [notes[7]], verify: verifyOk, gate: "ready",
      dns: [{ name: "shop.example.com", type: "A", value: "203.0.113.10" }, { name: "www.shop.example.com", type: "A", value: "203.0.113.10" }],
      certificate: { copied: true, not_after: at(60 * 24 * 60), issuer: "CN=Example CA", why: "" } }),
  }),
};

// The wizard: another Linux server (resumed at "add the key"), and a cPanel backup file.
const fp = "SHA256:" + "A".repeat(43);
// Not all digits: the router reads an all-digit search value as a number.
const serverId = "5a".repeat(16);
const sourceOf = (sid, via, pinned) => ({ source: {
  id: sid, host, port: 22, key_line: `ssh-ed25519 AAAAC3Nza${"B".repeat(60)} sifruno-migration-${sid}`,
  install_command: `mkdir -p /root/.ssh && echo 'ssh-ed25519 AAAAC3Nza${"B".repeat(60)} sifruno-migration-${sid}' >> /root/.ssh/authorized_keys`,
  host_keys: [{ type: "ssh-ed25519", fingerprint: fp }], pinned_fingerprint: pinned ? fp : "", via, expires_at: at(60 * 24) } });
const serverSites = { sites: [
  { domain: "blog.example.com", aliases: [], www: true, server: "nginx", where: "/etc/nginx/sites-enabled/blog.conf", doc_root: "/var/www/blog", owner: "www-data", account: "blog",
    php_source: "php8.2-fpm", php: "8.2", php_exact: true, php_installed: true, php_nearest: "", wordpress: false, database: "", certificate: true, movable: true, refused: [],
    not_carried: [
      { part: "mail", text: "Email, DNS and FTP accounts stay on the old server; this moves the website's files, its database and its jobs.", where: "" },
      { part: "database", text: "The site has no wp-config.php, so Sifruno cannot tell which database it uses, and none is copied. If it has one, move the website again and type the database's name, its user and the user's password, as the website's configuration gives them, or copy it by hand (the Databases tab makes one here).", where: "" },
      { part: "rule", text: "return 301: the old server sent every http request to https. Turn on Always use HTTPS on the website's page once it has a certificate.", where: "/etc/nginx/sites-enabled/blog.conf line 9" },
      { part: "rule", text: "The folder /private answered 404 there; here it is closed and answers 403.", where: "/etc/nginx/sites-enabled/blog.conf line 21" },
      { part: "php", text: "This fastcgi_param PHP_VALUE is not carried: no location of the site hands requests to PHP, so it did nothing there.", where: "/etc/nginx/sites-enabled/blog.conf line 30" },
      { part: "domain", text: "The site's other domains (blog.example.net) are not added; this version moves the main domain. Add them on the website's Domains tab.", where: "/etc/nginx/sites-enabled/blog.conf line 3" },
    ] },
  { domain: "wiki.example.com", aliases: [], www: false, server: "apache", where: "/etc/apache2/sites-enabled/wiki.conf", doc_root: "/var/www/wiki", owner: "www-data", account: "wiki",
    php_source: "php8.1-fpm", php: "8.1", php_exact: true, php_installed: true, php_nearest: "", wordpress: true, database: "wiki_wp", certificate: false, movable: true, refused: [], not_carried: [] },
] };
const archiveSource = { source: { id: id("9"), via: "archive", expires_at: at(60 * 24), php: { php: "8.1", php_exact: true, php_installed: true, php_nearest: "" },
  archive: { user: "becoming", domain: "becoming.example.com", databases: ["becoming_wp"], bytes: 512 * 1024 * 1024, home_bytes: 480 * 1024 * 1024, php_source: "ea-php81", www: true,
    not_carried: [
      { part: "database", text: notes[0].replace("shop_backup-5.26.2024_17-48-04_shop.tar", "becoming_backup-5.26.2024_17-48-04_example.tar"), where: "" },
      { part: "files", text: notes[6], where: "" },
      { part: "mail", text: "Email accounts, forwarders and DNS zones in the file stay where they are.", where: "" },
      { part: "cron", text: "A scheduled-job line was not copied: MAILTO=\"ops@example.com\".", where: "cron/becoming" },
    ] } } };

// ---- Answering the API --------------------------------------------------------

function world(who) { return { who, unanswered: [], posts: [] }; }
async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const json = (status, body) => route.fulfill({ status, contentType: "application/json", headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (w.who.role === "customer" && !path.startsWith("/api/v1/session") && path !== "/api/v1/websites/sites") return json(403, { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" });
    if (method !== "GET") w.posts.push(`${method} ${path}`);
    const m = /^\/api\/v1\/websites\/jobs\/([0-9a-f]{32})$/.exec(path);
    if (m && method === "GET") {
      const found = Object.values(jobs).find((j) => j.id === m[1]);
      if (found) return json(200, { job: found });
    }
    if (path === "/api/v1/websites/migrations/stale-keys") return json(200, { keys: [] });
    if (path === `/api/v1/websites/migrations/sources/${serverId}`) return json(200, sourceOf(serverId, "server", true));
    if (path === `/api/v1/websites/migrations/sources/${serverId}/sites`) return json(200, serverSites);
    if (path === "/api/v1/websites/migrations/archive" && method === "POST") return json(200, archiveSource);
    if (path === "/api/v1/websites/sites") return json(200, { sites: [] });
    w.unanswered.push(`${method} ${path}`);
    return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "The stand-in has no answer for this request." });
  });
}

// ---- Checks --------------------------------------------------------------------

const checks = [];
const transcript = [];
const measures = {};
const say = (line) => { console.log(line); transcript.push(line); };
const check = (name, ok, detail = "") => { checks.push({ name, ok: Boolean(ok), detail }); say(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? `  [${detail}]` : ""}`); };
const tid = (name) => `[data-testid="${name}"]`;
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const height = (page) => page.evaluate(() => document.documentElement.scrollHeight);
const top = (page) => page.evaluate(() => { window.scrollTo(0, 0); for (const el of document.querySelectorAll("*")) if (el.scrollTop) el.scrollTop = 0; });
const bottomOf = async (page, selector) => { const l = page.locator(selector).first(); if (!(await l.count())) return Infinity; const box = await l.boundingBox(); return box ? Math.round(box.y + box.height) : Infinity; };
const textOf = async (page, selector) => { const l = page.locator(selector).first(); return (await l.count()) ? (await l.innerText()).replace(/\s+/g, " ").trim() : ""; };
const occurrences = (haystack, needle) => haystack.split(needle).length - 1;

async function pageOf(browser, width, who) {
  const context = await browser.newContext({ viewport: { width, height: width < 600 ? 844 : 900 }, deviceScaleFactor: 2 });
  const page = await context.newPage();
  page.on("pageerror", (error) => say(`PAGE ERROR  ${String(error).slice(0, 300)}`));
  const w = world(who);
  await serve(page, w);
  return { context, page, w };
}
const settle = async (page) => { await page.waitForLoadState("networkidle", { timeout: 4000 }).catch(() => {}); await page.waitForTimeout(250); };
const shot = (page, name, fullPage = true) => page.screenshot({ path: join(outDir, `${label}-${name}.png`), fullPage });

const browser = await chromium.launch();
say(`# u03-move-page browser proof (${label}), ${origin}, ${new Date().toISOString()}`);
say("# Stand-in API answers in the browser; no panel server, no broker, no dev VM.");

for (const width of [390, 1440]) {
  for (const [state, j] of Object.entries(jobs)) {
    say(`\n## Admin, move page, ${state}, ${width} px`);
    const { context, page, w } = await pageOf(browser, width, adminSession);
    await page.goto(`${origin}/websites/move/${j.id}`, { waitUntil: "domcontentloaded" });
    await page.locator(tid("move-job")).waitFor({ state: "visible", timeout: 20000 });
    await settle(page);
    await top(page);
    const h = await height(page);
    measures[`${state}-${width}-height`] = h;
    say(`MEASURE  page height ${h} px`);
    // The base folds Steps into a closed <details>; the maintainer's screenshot shows it open.
    const folded = page.locator(`details${tid("move-steps-details")}`);
    if (await folded.count()) {
      await folded.evaluate((d) => { d.open = true; });
      await page.waitForTimeout(100);
      measures[`${state}-${width}-height-steps-open`] = await height(page);
      say(`MEASURE  page height with Steps opened ${measures[`${state}-${width}-height-steps-open`]} px`);
      if (width === 390 && state === "failed-source") await shot(page, `${state}-${width}-steps-open`);
      await folded.evaluate((d) => { d.open = false; });
      await page.waitForTimeout(100);
      await top(page);
    }
    check(`no horizontal overflow (${state}, ${width} px)`, await noOverflow(page));

    // The old server's host name: on one line, cut with an ellipsis, the whole name in a title.
    const hostBox = await page.evaluate((full) => {
      const li = document.querySelector('[data-testid="move-route"] li[data-state]');
      const el = [...(li?.querySelectorAll("span, bdi") ?? [])].find((n) => n.textContent?.trim() === full && n.children.length <= 1 && !n.querySelector("span"));
      if (!el) return null;
      const box = el.getBoundingClientRect();
      const lh = parseFloat(getComputedStyle(el).lineHeight) || 16;
      const holder = el.closest("[title]");
      return { height: Math.round(box.height), lines: Math.round(box.height / lh), title: holder?.getAttribute("title") ?? "", cut: el.scrollWidth > el.clientWidth + 1 || (el.parentElement?.scrollWidth ?? 0) > (el.parentElement?.clientWidth ?? 0) + 1 };
    }, host);
    measures[`${state}-${width}-host-lines`] = hostBox?.lines ?? -1;
    say(`MEASURE  host name in the route: ${hostBox ? `${hostBox.lines} line(s), ${hostBox.height} px high, title "${hostBox.title}", cut ${hostBox.cut}` : "not found"}`);
    check(`the old server's name sits on one line in the route (${state}, ${width} px)`, hostBox && hostBox.lines === 1, hostBox ? `${hostBox.lines} lines` : "not found");
    check(`the route keeps the whole name in a title (${state}, ${width} px)`, hostBox && hostBox.title === host);
    check(`the page still names the whole old server (${state}, ${width} px)`, (await page.locator(tid("move-job")).innerText()).includes(host));

    // Steps: folded to the step that matters, with Show all.
    const stepsShown = await page.locator(`${tid("job-steps")} li`).count();
    const toggle = page.getByRole("button", { name: /^Show all 10 steps$/ });
    if (state.startsWith("failed") || state === "running") {
      check(`Steps shows only the ${state === "running" ? "current" : "failed"} step at first (${state}, ${width} px)`, stepsShown === 1, `${stepsShown} shown`);
      const which = await page.locator(`${tid("job-steps")} li`).first().getAttribute("data-state").catch(() => "");
      check(`that step is the ${state === "running" ? "running" : "failed"} one (${state}, ${width} px)`, which === (state === "running" ? "running" : "failed"), String(which));
    } else {
      check(`Steps shows no step list at first on a copied move (${state}, ${width} px)`, stepsShown === 0, `${stepsShown} shown`);
    }
    check(`"Show all 10 steps" is offered and closed (${state}, ${width} px)`, (await toggle.count()) === 1 && (await toggle.getAttribute("aria-expanded")) === "false");
    if (await toggle.count()) {
      await toggle.click();
      await page.waitForTimeout(150);
      const all = await page.locator(`${tid("job-steps")} li`).count();
      check(`Show all opens the 10 steps (${state}, ${width} px)`, all === 10 && (await page.getByRole("button", { name: "Show fewer steps" }).getAttribute("aria-expanded")) === "true", `${all} shown`);
      check(`no horizontal overflow with all steps open (${state}, ${width} px)`, await noOverflow(page));
      if (width === 390 && state === "failed-source") await shot(page, `${state}-${width}-steps-open`);
      await page.getByRole("button", { name: "Show fewer steps" }).click();
      await page.waitForTimeout(100);
      await top(page);
    }

    if (state.startsWith("failed")) {
      const alert = await textOf(page, tid("move-problem"));
      const what = j.error.what;
      const body = await page.evaluate(() => document.querySelector('[data-testid="move-job"]')?.innerText ?? "");
      check(`the error's heading appears once on the page (${state}, ${width} px)`, occurrences(body, what) === 1, `${occurrences(body, what)} times`);
      if (state === "failed-source") {
        check(`the body does not repeat the heading in other words (${width} px)`, !alert.includes("The old server's account cannot be moved as it is."));
        check(`the broker's detail is the body, from its own first word (${width} px)`, alert.includes("A database name lacks the account's prefix: the database \"becoming_backup-5.26.2024_17-48-04_thinkli1.tar\" does not carry the account's becoming_ prefix."));
      } else {
        check(`the body does not repeat the heading in other words (${width} px)`, !alert.includes("A database could not be copied."));
        check(`the broker's detail is the body (${width} px)`, alert.includes("The old server's dump of shop_wp stopped part-way"));
      }
      check(`"Next step" is kept (${state}, ${width} px)`, alert.includes("Next step:"));
      check(`the failed step's message is not printed a second time (${state}, ${width} px)`, occurrences(body, j.error.why.split(". ").slice(1).join(". ").slice(0, 60)) <= 1);
      const action = await bottomOf(page, tid("move-start-new"));
      const alertBottom = await bottomOf(page, tid("move-problem"));
      measures[`${state}-${width}-action-bottom`] = action;
      say(`MEASURE  Start a new move ends at ${action} px (viewport ${width < 600 ? 844 : 900}); the error card ends at ${alertBottom} px`);
      const box = await page.locator(tid("move-problem")).boundingBox();
      const actionBox = await page.locator(tid("move-start-new")).boundingBox();
      const under = actionBox && box && actionBox.y >= box.y + 40 && actionBox.y - (box.y + box.height) <= 80;
      check(`the action sits in or right under the error, not above it (${state}, ${width} px)`, under, actionBox && box ? `card ${Math.round(box.y)}-${Math.round(box.y + box.height)}, action at ${Math.round(actionBox.y)}` : "missing");
      check(`the action is within the first screen (${state}, ${width} px)`, action <= (width < 600 ? 844 : 900), `${action} px`);
      const tech = page.locator(tid("move-job")).getByText("Technical details", { exact: true });
      check(`Technical details is closed and holds the step and job (${state}, ${width} px)`, (await tech.count()) >= 1 && (await page.locator(tid("move-job")).innerText()).includes(j.id) === false);
      await tech.first().click();
      await page.waitForTimeout(100);
      const techText = await page.locator(tid("move-job")).innerText();
      check(`Technical details shows the job id when opened (${state}, ${width} px)`, techText.includes(j.id));
      check(`Technical details names the step once (${state}, ${width} px)`, occurrences(techText.toLowerCase(), `step: ${j.error.step}`) + occurrences(techText.toLowerCase(), `step ${j.error.step}`) === 1, `${occurrences(techText.toLowerCase(), `step: ${j.error.step}`)}+${occurrences(techText.toLowerCase(), `step ${j.error.step}`)}`);
      await tech.first().click();
      await top(page);
    }

    if (state === "finished-notes") {
      const groups = await page.evaluate(() => [...document.querySelectorAll('[data-testid="move-notes"] details[data-part]')].map((d) => ({ part: d.getAttribute("data-part"), open: d.open, summary: d.querySelector("summary")?.innerText.replace(/\s+/g, " ").trim(), items: d.querySelectorAll("li").length })));
      say(`MEASURE  note groups: ${JSON.stringify(groups)}`);
      const by = Object.fromEntries(groups.map((g) => [g.part, g]));
      check(`notes are grouped by part (${width} px)`, ["database", "domain", "rule", "php", "cron", "link"].every((p) => by[p]), groups.map((g) => g.part).join(","));
      check(`each group says its count (${width} px)`, groups.every((g) => g.summary?.includes(`(${g.items})`)));
      check(`database notes are open, with the left-out database and the table (${width} px)`, by.database?.open === true && by.database.items === 3);
      check(`every other group is closed until opened (${width} px)`, groups.filter((g) => g.part !== "database").every((g) => g.open === false));
      check(`every note is in a group, once (${width} px)`, groups.reduce((n, g) => n + g.items, 0) === notes.length + 1);
      if (by.cron) {
        await page.locator(`${tid("move-notes")} details[data-part="cron"] summary`).click();
        await page.waitForTimeout(100);
        check(`a closed group opens (${width} px)`, await page.locator(`${tid("move-notes")} details[data-part="cron"]`).evaluate((d) => d.open));
        check(`no horizontal overflow with a group open (${width} px)`, await noOverflow(page));
        await page.locator(`${tid("move-notes")} details[data-part="cron"] summary`).click();
      }
      await top(page);
    }
    if (state === "waiting-cutover") {
      check(`the DNS records come first (${width} px)`, (await bottomOf(page, tid("move-dns"))) < (await bottomOf(page, tid("move-verify"))));
    }
    await shot(page, `${state}-${width}`);
    if (w.unanswered.length) say(`NOTE  unanswered: ${[...new Set(w.unanswered)].join(", ")}`);
    check(`nothing was sent but reads (${state}, ${width} px)`, w.posts.length === 0, w.posts.join(", "));
    await context.close();
  }

  // ---- The wizard ----
  say(`\n## Admin, Move a website here: another Linux server, choose, ${width} px`);
  {
    const { context, page, w } = await pageOf(browser, width, adminSession);
    await page.goto(`${origin}/websites/move?from=server&source=${serverId}`, { waitUntil: "domcontentloaded" });
    await page.locator(tid("move-letin")).waitFor({ state: "visible", timeout: 20000 });
    await settle(page);
    await top(page);
    measures[`server-letin-${width}-height`] = await height(page);
    check(`no horizontal overflow (server, add the key, ${width} px)`, await noOverflow(page));
    measures[`server-letin-${width}-continue-bottom`] = await bottomOf(page, tid("move-letin-go"));
    say(`MEASURE  add the key: height ${measures[`server-letin-${width}-height`]} px, Continue ends at ${measures[`server-letin-${width}-continue-bottom`]} px`);
    await shot(page, `server-letin-${width}`);
    await page.getByTestId("move-letin-go").click();
    await page.locator(tid("move-choose")).waitFor({ state: "visible", timeout: 20000 });
    await settle(page);
    await top(page);
    measures[`server-choose-${width}-height`] = await height(page);
    say(`MEASURE  choose: height ${measures[`server-choose-${width}-height`]} px`);
    check(`no horizontal overflow (server, choose, ${width} px)`, await noOverflow(page));
    if (after) {
      const groups = await page.evaluate(() => [...document.querySelectorAll('[data-testid="move-site-not-carried"] details[data-part]')].map((d) => ({ part: d.getAttribute("data-part"), open: d.open, items: d.querySelectorAll(":scope > ul > li").length, summary: d.querySelector("summary")?.textContent.replace(/\s+/g, " ").trim() })));
      say(`MEASURE  not-carried groups: ${JSON.stringify(groups)}`);
      check(`what will not move is grouped by part, database open, the rest closed (${width} px)`, groups.length === 5 && groups[0].part === "database" && groups[0].open && groups.slice(1).every((g) => !g.open));
      check(`each group says its count (${width} px)`, groups.every((g) => g.summary?.includes(`(${g.items})`)) && groups.reduce((n, g) => n + g.items, 0) === 6);
      const why = page.getByText("What Sifruno does with them", { exact: true });
      check(`the typed database's long explanation is folded (${width} px)`, (await why.count()) === 1 && !(await page.locator(tid("move-site-database")).locator("details").evaluate((d) => d.open)));
      check(`what will not move stays folded at first (${width} px)`, !(await page.locator(tid("move-site-not-carried")).evaluate((d) => d.open)));
    }
    check(`Move this website is still offered (${width} px)`, (await page.getByTestId("move-site-start").count()) === 1);
    await shot(page, `server-choose-${width}`);
    if (after) {
      await page.locator(`${tid("move-site-not-carried")} > summary`).click();
      await page.waitForTimeout(150);
      check(`no horizontal overflow with what will not move open (server, ${width} px)`, await noOverflow(page));
      await top(page);
      await shot(page, `server-choose-${width}-not-carried-open`);
    }
    check(`nothing was sent but reads (server, ${width} px)`, w.posts.length === 0, w.posts.join(", "));
    await context.close();
  }

  say(`\n## Admin, Move a website here: cPanel backup file, check, ${width} px`);
  {
    const { context, page, w } = await pageOf(browser, width, adminSession);
    await page.goto(`${origin}/websites/move?from=archive`, { waitUntil: "domcontentloaded" });
    await page.locator(tid("move-backup-upload")).waitFor({ state: "visible", timeout: 20000 });
    await settle(page);
    await page.getByTestId("move-backup-file").setInputFiles({ name: "backup-5.26.2024_17-48-04_example.tar.gz", mimeType: "application/gzip", buffer: Buffer.from("synthetic, not a real backup") });
    await page.getByTestId("move-backup-send").click();
    await page.locator(tid("move-backup-check")).waitFor({ state: "visible", timeout: 20000 });
    await settle(page);
    await top(page);
    measures[`backup-check-${width}-height`] = await height(page);
    measures[`backup-check-${width}-start-bottom`] = await bottomOf(page, tid("move-backup-start"));
    say(`MEASURE  backup check: height ${measures[`backup-check-${width}-height`]} px, Move this website ends at ${measures[`backup-check-${width}-start-bottom`]} px`);
    check(`no horizontal overflow (backup check, ${width} px)`, await noOverflow(page));
    if (after) {
      const groups = await page.evaluate(() => [...document.querySelectorAll('[data-testid="move-backup-not-carried"] details[data-part]')].map((d) => ({ part: d.getAttribute("data-part"), open: d.open })));
      say(`MEASURE  backup not-carried groups: ${JSON.stringify(groups)}`);
      check(`what will not move is grouped, database open (${width} px)`, groups.length === 4 && groups[0].part === "database" && groups[0].open && groups.slice(1).every((g) => !g.open));
      await page.locator(`${tid("move-backup-not-carried")} > summary`).click();
      await page.waitForTimeout(150);
      check(`no horizontal overflow with what will not move open (backup, ${width} px)`, await noOverflow(page));
      await shot(page, `backup-check-${width}-not-carried-open`);
      await page.locator(`${tid("move-backup-not-carried")} > summary`).click();
      await top(page);
    }
    check(`Move this website is within the first screen (backup check, ${width} px)`, measures[`backup-check-${width}-start-bottom`] <= (width < 600 ? 844 : 900), `${measures[`backup-check-${width}-start-bottom`]} px`);
    await shot(page, `backup-check-${width}`);
    check(`only the upload was sent (backup, ${width} px)`, w.posts.join(",") === "POST /api/v1/websites/migrations/archive", w.posts.join(", "));
    await context.close();
  }
}

say("\n## Customer, a move's page (the move page is the admin's)");
{
  const { context, page } = await pageOf(browser, 390, customerSession);
  await page.goto(`${origin}/websites/move/${jobs["failed-source"].id}`, { waitUntil: "domcontentloaded" });
  await settle(page);
  await page.waitForTimeout(800);
  check("a customer is not shown a move's page", (await page.locator(tid("move-job")).count()) === 0);
  await shot(page, "customer-move-390", false);
  await context.close();
}

await browser.close();
const passed = checks.filter((c) => c.ok).length, failed = checks.length - passed;
say(`\n${passed} PASS, ${failed} FAIL`);
writeFileSync(join(outDir, `${label}-transcript.txt`), `${transcript.join("\n")}\n`);
writeFileSync(join(outDir, `${label}-measures.json`), `${JSON.stringify(measures, null, 2)}\n`);
process.exit(failed && after ? 1 : 0);
