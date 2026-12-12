// Browser proof for unit u01-email-page (batch ux-customer-help): the Email
// page in the menu, as a customer and as an admin, with and without the
// host's contact (Settings, Your business), at 390 px (a touch phone) and
// 1440 px.
//
// Stand-in API answers only, as docs/proofs/ux-nav-search/*/ do: every /api/
// request is answered here with synthetic JSON. No panel server, no root
// broker and no dev VM are involved. Nothing here is a secret: the session
// token is 43 letters "c", the ids are one repeated hex digit, the names are
// example.com.
//
//   node email-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node email-proof.mjs <origin> <out-dir> <customer-routes.json>");
  process.exit(2);
}
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

const now = new Date("2026-12-11T10:00:00Z");
const gib = 1024 ** 3;
const id = (digit) => digit.repeat(32);
const website = (digit, domain) => ({
  account_id: id(digit), username: `site${digit}`, domain, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(1.2 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: Math.round(3.4 * gib), traffic_complete: false },
  aliases: [], redirect_count: 0,
});
const studio = website("c", "studio.example.com");
const session = (change) => ({ authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "studio", role: "customer", routes: customerRoutes });
const contactSet = { name: "HostLelo", email: "support@example.com", phone: "+1 555 0100", url: "https://help.example.com/", revision: 2 };
const contactEmpty = { name: "", email: "", phone: "", url: "", revision: 0 };
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };
const platformReport = { os: "linux", arch: "amd64", os_name: "AlmaLinux 9", mode: "local", control_plane_supported: true, hosting_runtime: "openlitespeed", compatibility_verified: false, profiles: [] };

function answer(who, contact, requests) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    requests.push({ path: url.pathname, name, access });
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, who);
    const limited = who.role === "customer";
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/host-contact") {
      // "loading": never answered while the page is looked at; "failed": a
      // server error. Both leave the page without the host's record.
      if (contact === "loading") return new Promise(() => {});
      if (contact === "failed") return json(500, { type: "about:blank", title: "Internal Server Error", status: 500, detail: "", error: "internal" }, "application/problem+json");
      return json(200, contact);
    }
    if (url.pathname === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (url.pathname === "/api/v1/websites/sites") return json(200, { sites: [studio] });
    if (url.pathname === "/api/v1/platform") return json(200, platformReport);
    if (url.pathname === "/api/v1/websites/jobs") return json(200, { jobs: [] });
    return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "", error: "not_found" }, "application/problem+json");
  };
}

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();
const host = `panel.example.test:${new URL(origin).port || "80"}`;
const base = `http://${host}`;
const nav = 'nav[aria-label="Panel sections"]';
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);

const expected = {
  customer: {
    lead: "This panel does not handle email",
    headings: ["What this panel does for email", "Before you point your domain here", "Email sent by your website", "Who to ask"],
    sentences: [
      "Your mailboxes and the mail in them stay where they are now: with your email provider, or with your old host. Moving your website here does not move them, but changing your domain's DNS can change where new email goes. Check it first, as below.",
      "This panel does not create mailboxes, forwarders or webmail, and it has no email settings to change.",
      "If your mailboxes are with your old host, they end when that hosting account is closed. Move them to an email provider before then, and ask your old host,",
      "Pointing your website here means changing your domain's A record to this server's address, and the A record of www when your website uses it. If the domain has AAAA records (IPv6), they need to point here too, or be removed.",
      "That change can also send your email here, because a domain's email record often names the domain itself. This server does not receive email, so mail sent to you would not arrive.",
      "Before you change anything, look at your domain's MX record, or ask whoever manages your DNS to:",
      "If it names your domain itself (such as example.com), or a name that is an alias (CNAME) of it, first give your mail server a name of its own: for example mail.example.com, with an A record holding the address of the server your email is on now. Point the MX record at that name. Only then change the website's records.",
      "If your domain has an SPF record (a TXT record starting with v=spf1) that says a or mx, it trusts the servers those records name. After the change, those include this server, so ask your email provider what the SPF record should say.",
      "Names your email programs or webmail use, such as mail.example.com, webmail.example.com or autodiscover.example.com, can be aliases (CNAME) of your domain as well. An alias follows your domain to this server, so change each one you use to an A record holding the address of the server your email is on now.",
      "Leave the other email records as they are, such as DKIM and DMARC (TXT records).",
      "This page cannot see your DNS, so it cannot tell you whether your email keeps arriving. If you are unsure, send this section to whoever manages your DNS, or ask your email provider.",
      "This panel does not set up a way to send that email, so it may not arrive. Nothing on this panel shows whether it did.",
      "WordPress: add an SMTP plugin and enter those details in it.",
      "Another PHP website: set its mail settings, or its mail library, to send through that SMTP server. Whoever built the website can do this.",
    ],
  },
  admin: {
    lead: "Sifruno does not host email",
    headings: ["What this server does for email", "Before a domain points here", "What your customers see", "What a move leaves out"],
    sentences: [
      "The older cPanel-compatible API (WHM API 1), for admins only, still answers its email calls and keeps what they create in the panel's own files. The installer sets up no mail server to use them, so a mailbox made that way receives no mail.",
      "The installer sets up no mail server and opens no mail port. When firewalld runs and you did not choose --no-firewall, it opens HTTP and HTTPS, and the panel's port when you gave a panel host name; otherwise it opens nothing.",
      "The panel itself sends no email. Its alerts go to a webhook.",
      "In a zone made the cPanel way, the MX record names the domain itself and SPF says +a +mx. Point that domain's A record here and its incoming email follows it to this server, where it is not received.",
      "A name email programs use, such as mail or webmail, follows the domain too when it is an alias (CNAME) of it; it needs an A record with the mail server's address instead.",
      "Customers have Email in their menu. It tells them:",
      "from a cPanel server, it copies the website's files, database and cron jobs; the account's mail folder and its email settings stay on the old server;",
      "from a cPanel backup file, it copies the website's files, databases and cron jobs; email accounts and their mail, email forwarders and autoresponders, and mailing lists are not carried;",
      "from another Linux server, it copies the website's files, one database (the one WordPress names, or one you type in) and its cron jobs; email, DNS and FTP accounts stay on the old server.",
      "At Cutover, the move asks you to check the domain's MX record before you change its records.",
      "If that server also runs the domain's DNS, move the DNS first, with its MX and TXT records.",
    ],
  },
};

const transcriptText = [];
for (const width of [1440, 390]) {
  const phone = width < 768;
  for (const role of ["customer", "admin"]) {
    for (const contactName of ["set", "empty", "loading", "failed"]) {
      // The two unread states once per role, at desktop width.
      if (phone && (contactName === "loading" || contactName === "failed")) continue;
      const tag = `${role} ${width} contact-${contactName}`;
      const contact = contactName === "set" ? contactSet : contactName === "empty" ? contactEmpty : contactName;
      const requests = [];
      const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: phone ? 2 : 1, isMobile: phone, hasTouch: phone });
      const page = await context.newPage();
      await page.clock.setFixedTime(now);
      page.on("pageerror", (e) => errors.push(`${tag}: pageerror: ${e.message}`));
      page.on("requestfailed", (r) => console.log(`NOTE  ${tag}: request failed: ${r.method()} ${new URL(r.url()).pathname} ${r.failure()?.errorText}`));
      page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|503)\b/.test(m.text()) && !(contactName === "failed" && /\b500\b/.test(m.text()))) errors.push(`${tag}: console: ${m.text()}`); });
      const api = answer(role === "admin" ? adminSession : customerSession, contact, requests);
      await context.route(`${base}/**`, async (route) => {
        const url = new URL(route.request().url());
        if (url.pathname.startsWith("/api/")) return api(route);
        const response = await route.fetch({ url: `${origin}${url.pathname}${url.search}` });
        return route.fulfill({ response });
      });
      await page.goto(`${base}/`);
      await page.locator("#page-title").waitFor({ timeout: 15000 });
      await page.waitForLoadState("networkidle", { timeout: 5000 }).catch(() => console.log(`NOTE  ${tag}: Home kept the network busy; requests so far: ${[...new Set(requests.map((r) => r.path))].join(",")}`));

      // The customer's menu has "Email"; the admin's does not (the plan in
      // docs/ux-workflows.md), and the admin reaches the page from Settings,
      // Other settings.
      if (phone) {
        await page.getByRole("button", { name: "Menu", exact: true }).click();
        await page.locator(`${nav} [data-slot="sidebar-menu-button"]`).first().waitFor();
        await settled(page);
      }
      const entry = page.locator(`${nav} [data-testid="nav-email"]`);
      const menu = await page.locator(`${nav} [data-slot="sidebar-menu-button"]`).evaluateAll((items) => items.filter((i) => i.checkVisibility()).map((i) => i.textContent.trim()));
      const wantMenu = role === "admin" ? "Home,Websites,Files,Customers,Backups,Health,Security,Settings,Updates" : "Home,Websites,Files,Email";
      check(`${tag}: the menu's entries`, menu.join(",") === wantMenu, menu.join(","));
      if (contactName === "set") await page.screenshot({ path: join(outDir, `${role}-menu-${width}.png`) });
      if (role === "customer") {
        check(`${tag}: the menu has "Email"`, await entry.isVisible() && (await entry.innerText()).trim() === "Email", await entry.innerText().catch(() => "absent"));
        check(`${tag}: "Email" links to /email`, (await entry.getAttribute("href")) === "/email");
        await entry.click();
      } else {
        check(`${tag}: the admin's menu has no "Email"`, (await entry.count()) === 0);
        if (phone) {
          await page.getByRole("button", { name: "Close menu" }).click();
          await settled(page);
        }
        await page.goto(`${base}/settings#other-settings`);
        const other = page.locator('#other-settings a[href="/email"]');
        await other.waitFor({ timeout: 15000 });
        check(`${tag}: Settings, Other settings links to /email`, (await other.innerText()).includes("Email") && (await other.innerText()).includes("Where customers' email lives"), (await other.innerText()).replace(/\s+/g, " "));
        if (contactName === "set") { await other.scrollIntoViewIfNeeded(); await page.screenshot({ path: join(outDir, `admin-settings-other-${width}.png`) }); }
        await other.click();
      }
      await page.getByTestId("email-page").waitFor({ timeout: 10000 });
      await page.waitForTimeout(300);
      await settled(page);
      check(`${tag}: the link opens /email`, new URL(page.url()).pathname === "/email");
      if (role === "customer") {
        if (phone) {
          await page.getByRole("button", { name: "Menu", exact: true }).click();
          await page.getByTestId("nav-email").waitFor();
          await settled(page);
        }
        check(`${tag}: the menu entry is lit`, (await entry.getAttribute("aria-current")) === "page" || (await entry.getAttribute("data-active")) === "true", `${await entry.getAttribute("aria-current")} ${await entry.getAttribute("data-active")}`);
        if (phone) {
          await page.getByRole("button", { name: "Close menu" }).click();
          await settled(page);
        }
      }
      check(`${tag}: the page shows the ${role}'s view`, (await page.getByTestId("email-page").getAttribute("data-view")) === role);

      // Headings: one h1, then the sections' h2s, no level skipped.
      const heads = await page.locator("#panel-main").evaluate((main) => [...main.querySelectorAll("h1, h2, h3, h4")].filter((h) => h.checkVisibility()).map((h) => `${h.tagName}:${h.textContent.trim()}`));
      const want = [`H1:Email`, ...expected[role].headings.map((h) => `H2:${h}`)];
      check(`${tag}: headings h1 then h2 in order`, JSON.stringify(heads) === JSON.stringify(want), heads.join(" | "));
      const subtitle = await page.locator("#page-title + div").innerText().catch(() => "");
      check(`${tag}: the subtitle`, subtitle.trim() === "Where email lives, and what this panel does for it.", subtitle);
      const body = (await page.getByTestId("email-page").innerText()).replace(/\s+/g, " ");
      check(`${tag}: the lead says "${expected[role].lead}"`, (await page.getByTestId("email-lead").innerText()).includes(expected[role].lead));
      for (const sentence of expected[role].sentences) check(`${tag}: says "${sentence.slice(0, 60)}…"`, body.includes(sentence));
      check(`${tag}: no button or form control on the page`, (await page.locator('[data-testid="email-page"] button, [data-testid="email-page"] input, [data-testid="email-page"] select, [data-testid="email-page"] textarea').count()) === 0);

      // The host's contact.
      if (role === "customer") {
        if (contactName === "set") {
          check(`${tag}: names the host`, body.includes("About this panel and your website: contact HostLelo (your host)."));
          check(`${tag}: the host's email, phone and support page are links`, (await page.getByTestId("email-host-email").getAttribute("href")) === "mailto:support@example.com"
            && (await page.getByTestId("email-host-phone").getAttribute("href")) === "tel:+15550100" && (await page.getByTestId("email-host-url").getAttribute("href")) === "https://help.example.com/");
          check(`${tag}: no "no contact" line`, (await page.getByTestId("email-no-contact").count()) === 0);
        } else if (contactName === "empty") {
          check(`${tag}: says contact your host, generic`, body.includes("About this panel and your website: contact your host."));
          check(`${tag}: says the panel has no contact for the host`, (await page.getByTestId("email-no-contact").innerText()).includes("The panel has no email address, phone number or support page for your host."));
          check(`${tag}: no empty contact box`, (await page.getByTestId("email-host").count()) === 0);
        } else {
          // Not read (still loading, or the read failed): the page says only
          // "contact your host", and nothing about whether a contact is set.
          check(`${tag}: says contact your host, generic`, body.includes("About this panel and your website: contact your host."));
          check(`${tag}: no "no contact" line`, (await page.getByTestId("email-no-contact").count()) === 0);
          check(`${tag}: no contact box`, (await page.getByTestId("email-host").count()) === 0);
          check(`${tag}: no claim the host set nothing`, !/has not put|has no email address, phone number or support page/.test(body));
        }
        check(`${tag}: no link to an admin screen`, (await page.locator('[data-testid="email-page"] a[href^="/settings"], [data-testid="email-page"] a[href^="/customers"]').count()) === 0);
        check(`${tag}: no request the customer table refuses`, requests.every((r) => r.access !== "adminOnly"), requests.filter((r) => r.access === "adminOnly").map((r) => r.path).join(","));
      } else {
        const said = await page.getByTestId("email-customers-contact").innerText();
        const wantSaid = { set: "They are told to contact HostLelo (your host)", empty: "Settings, Your business is empty", loading: "with what Settings, Your business holds", failed: "with what Settings, Your business holds" }[contactName];
        check(`${tag}: says what customers see of the contact`, said.includes(wantSaid), said);
        if (contactName === "loading" || contactName === "failed") check(`${tag}: no claim Your business is empty`, !/is empty|has none/.test(said), said);
        check(`${tag}: links to Settings' Alerts and Your business`, (await page.getByTestId("email-link-alerts").getAttribute("href")) === "/settings#alerts" && (await page.getByTestId("email-link-business").getAttribute("href")) === "/settings#your-business");
      }

      check(`${tag}: no horizontal scroll`, await noOverflow(page));
      if (contactName !== "empty" || role === "customer") await page.screenshot({ path: join(outDir, `${role}-email-${width}-contact-${contactName}.png`), fullPage: true });

      // Keyboard: Tab from the page's top reaches each link of the page in
      // reading order, each with a visible focus outline.
      if (!phone) {
        await page.locator("#panel-main").focus();
        const links = await page.locator('[data-testid="email-page"] a').evaluateAll((as) => as.map((a) => a.getAttribute("data-testid") || a.getAttribute("href")));
        const seen = [];
        for (let i = 0; i < 12 && seen.length < links.length; i += 1) {
          await page.keyboard.press("Tab");
          const f = await page.evaluate(() => {
            const el = document.activeElement;
            const inPage = Boolean(el?.closest('[data-testid="email-page"]'));
            const s = el ? getComputedStyle(el) : null;
            return { inPage, key: el?.getAttribute("data-testid") || el?.getAttribute("href"), outline: s ? `${s.outlineStyle} ${s.outlineWidth}` : "" };
          });
          if (!f.inPage) break;
          seen.push(f);
        }
        check(`${tag}: Tab reaches the page's links in reading order`, JSON.stringify(seen.map((s) => s.key)) === JSON.stringify(links), `${seen.map((s) => s.key).join(",")} vs ${links.join(",")}`);
        check(`${tag}: each has a visible focus outline`, seen.every((s) => s.outline.startsWith("solid") && !s.outline.endsWith(" 0px")), seen.map((s) => s.outline).join(","));
        if (seen.length) {
          await page.screenshot({ path: join(outDir, `${role}-email-${width}-contact-${contactName}-focus.png`) });
        }
      }
      if (role === "customer" && contactName === "set" && width === 1440) transcriptText.push(`--- customer page text ---\n${await page.getByTestId("email-page").innerText()}`);
      if (role === "admin" && contactName === "set" && width === 1440) transcriptText.push(`--- admin page text ---\n${await page.getByTestId("email-page").innerText()}`);
      await context.unrouteAll({ behavior: "ignoreErrors" });
      await context.close();
    }
  }
}

await browser.close();
writeFileSync(join(outDir, "page-text.txt"), `${transcriptText.join("\n\n")}\n`);
for (const e of errors) console.log(`ERROR  ${e}`);
console.log(`\n${pass} PASS, ${fail} FAIL, ${errors.length} page errors`);
process.exit(fail || errors.length ? 1 : 0);
