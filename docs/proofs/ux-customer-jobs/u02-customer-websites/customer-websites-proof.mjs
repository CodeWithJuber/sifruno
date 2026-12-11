// Browser proof for unit u02-customer-websites (batch ux-customer-jobs): on
// Customers, an admin suspends or resumes all of one customer's websites in
// one job with one reason: the dialog (ticks, the shared website, the
// already-suspended one), the run (one request per website, in order, with
// progress, Stop, a refusal in the middle and a conflict), the report, the
// row after, and that a customer session sees none of it.
//
// Review fixes (u02-fix): an answer that does not say whether the change was
// made (the handler's 503 websiteNoAnswer, or a lost connection) is read
// again once and reported as what it is now; the handler's 503
// websiteReasonNoStore stops the run with its true cause; after a website
// that could not be checked, the list read on close settles the page notice.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes the panel's parsers accept
// (web/src/lib/websites-api.ts, customers-api.ts). The state route is
// answered as internal/api/websites.go answers it: only state,
// expected_revision and reason; a reason trimmed and checked; a reason with
// active refused; a stale revision answers 409. No panel server, no root
// broker and no dev VM. Nothing here is a secret: the CSRF value is 43
// letters "c"; names are example.com.
//
//   NODE_PATH=/opt/node22/lib/node_modules node customer-websites-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) { console.error("usage: node customer-websites-proof.mjs <origin> <out-dir> <customer-routes.json>"); process.exit(2); }
mkdirSync(outDir, { recursive: true });

const table = JSON.parse(readFileSync(routesFile, "utf8"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
const patterns = Object.keys(table).filter((key) => key.includes(" ")).map((key) => {
  const [method, path] = key.split(" ");
  return { key, method, regex: new RegExp(`^${path.replace(/\{[a-zA-Z_]+\}/g, "[^/]+")}$`) };
});
const routeOf = (method, pathname) => patterns.find((p) => p.method === method && p.regex.test(pathname))?.key;

// ---- Synthetic data ---------------------------------------------------------

const now = new Date("2026-12-11T10:00:00Z");
const gib = 1024 ** 3;
// 32 hex characters with a letter in them.
const hid = (n) => `${n.toString(16).padStart(2, "0")}${"a".repeat(30)}`;
const website = (n, domain, change = {}) => ({
  account_id: hid(n), username: `acct${n}`, domain, kind: "php", state: "active",
  https: { on: true, not_after: "2027-02-20T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "",
  url: `https://${domain}/`, admin_url: "", created_at: "2026-11-02T09:00:00Z", revision: 3, site_folder_changed: false,
  limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 },
  usage: { disk_used_bytes: Math.round(0.4 * gib), disk_limit_bytes: 5 * gib, traffic_month: "2026-12", traffic_bytes: gib, traffic_complete: true },
  aliases: [], redirect_count: 0, ...change,
});
const oldReason = "Invoice 1042 is unpaid";
const suspended = (reason, since = "2026-12-01T08:15:00Z") => ({ state: "suspended", revision: 7, suspension: { reason, suspended_at: since, suspended_by: "local-operator" } });
const longDomain = (n) => `a-very-long-subdomain-name-for-website-number-${n}-that-keeps-going.shop.example.com`;

function allSites() {
  const list = [
    website(1, "alpha.example.com"), website(2, "bravo.example.com"), website(3, "charlie.example.com"),
    website(4, "delta.example.com", suspended(oldReason)), website(5, "echo.example.com"),
    website(6, "sierra.example.com"),
    website(7, "kilo.example.com"), website(8, "lima.example.com"),
    website(9, "c1.example.com"), website(10, "c2.example.com"), website(11, "c3.example.com"),
    website(12, "s1.example.com"), website(13, "s2.example.com"), website(14, "s3.example.com"), website(15, "s4.example.com"),
    website(16, "slow1.example.com"), website(17, "slow2.example.com"), website(18, "slow3.example.com"), website(19, "lone.example.com"),
  ];
  for (let n = 0; n < 40; n++) list.push(website(32 + n, n % 4 === 0 ? longDomain(n) : `m${String(n).padStart(2, "0")}.example.com`));
  return Object.fromEntries(list.map((s) => [s.account_id, s]));
}
const login = (username, websites, change = {}) => ({ username, websites, disabled: false, setup: "done", setup_expires_at: null, created_at: "2026-11-27T00:00:00Z", ...change });
const logins = () => [
  login("alice", [hid(1), hid(2), hid(3), hid(4), hid(5)]),
  login("bob", [hid(5)]),
  login("carla", [hid(9), hid(10), hid(11)]),
  login("emptyco", []),
  login("kim", [hid(7), hid(8)]),
  login("lone", [hid(19)]),
  login("many", Array.from({ length: 40 }, (_, n) => hid(32 + n))),
  login("slowco", [hid(16), hid(17), hid(18)]),
  login("solo", [hid(6)]),
  login("stopper", [hid(12), hid(13), hid(14), hid(15)]),
];

const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-11T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const viewAsSession = session({ username: "admin", role: "admin", view_as: "alice", routes: customerRoutes });
const problem = (status, title, detail, error = "") => ({ type: "about:blank", title, status, detail, error });

// The server's own sentences (internal/api/websites.go).
const websiteStale = "This website changed after the page loaded it, so nothing changed. Reload the page, check the website, then try again.";
const rejectedSuspend = "The web server's configuration test failed with the site suspended, so the site was not suspended and nothing changed. Ask whoever runs this server to check the web server.";
const reasonOnResume = "A reason goes with a suspension only; resuming removes it. Send the resume without a reason. Nothing changed.";
const websiteNoAnswer = "The server did not answer, so the panel cannot tell whether the change was made. Reload the page to see the website as it is now.";
const websiteReasonNoStore = "This panel cannot keep a suspension's reason, so nothing changed. Suspend without a reason, or ask whoever runs this server to check the panel's state folder (suspend-notes).";
const websitesNoBroker = "The server did not answer with the hosting accounts, so the panel cannot show the websites.";
// A huma problem as the server writes it: detail, and the broker's own word in errors[0].message when there is one.
const huma = (status, title, detail, technical) => ({ title, status, detail, ...(technical ? { errors: [{ message: technical }] } : {}) });
const ws = "\\t\\n\\v\\f\\r \\u0085\\u00a0\\u1680\\u2000-\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000";
const spaces = new RegExp(`^[${ws}]+|[${ws}]+$`, "g");
function cleanReason(raw) {
  const r = raw.replace(spaces, "");
  if (new RegExp("[\\n\\r\\v\\f\\u0085\\u2028\\u2029]").test(r)) return { why: "The reason has a line break. Write it on one line. Nothing changed." };
  if (/\p{Cc}/u.test(r)) return { why: "The reason has a control character, such as a tab. Remove it. Nothing changed." };
  const n = [...r].length;
  if (n > 200) return { why: `The reason is ${n} letters long; it can be at most 200. Shorten it. Nothing changed.` };
  return { reason: r };
}

// refuse: account id -> 422 with the server's words; stale: account id ->
// changed elsewhere before the POST arrives (another admin suspended it);
// delay: ms before each state answer.
// noAnswer: account id -> 503 websiteNoAnswer (websiteChangeError's default),
// after making the change when noAnswerApplies; lose: account id -> the
// change is made and the connection drops before the answer; unreadable:
// account id -> its GET answers 503 websitesNoBroker (findWebsite's list
// failed); noStore: the server has no reason store (o.SuspendNotes nil).
function world(who, change = {}) {
  return { who, sites: allSites(), logins: logins(), sent: [], unanswered: [], refuse: new Set(), stale: new Set(), delay: 0, noAnswer: new Set(), noAnswerApplies: false, lose: new Set(), unreadable: new Set(), noStore: false, reads: [], ...change };
}

async function serve(page, w) {
  await page.route((url) => url.pathname.startsWith("/api/"), async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method(), path = url.pathname;
    const access = routeOf(method, path) ? table[routeOf(method, path)] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    const limited = w.who.role === "customer" || Boolean(w.who.view_as);
    const own = w.logins.find((l) => l.username === "alice").websites;
    const visible = (site) => !limited || own.includes(site.account_id);
    if (path === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (path === "/api/v1/session" && method === "GET") return json(200, w.who);
    if (path === "/api/v1/session/passkey-login") return json(200, { available: true, address: "https://panel.example.com:8443" });
    if (method !== "GET") w.sent.push({ method, path, body: request.postData() ?? "", csrf: request.headers()["x-csrf-token"] === csrf, at: Date.now() });
    if (limited && access === "adminOnly") return json(403, problem(403, "Forbidden", "Your login cannot use this part of the panel.", "customer_not_allowed"), "application/problem+json");
    if (path === "/api/v1/host-contact" && method === "GET") return json(200, { name: "", email: "", phone: "", url: "", revision: 1 });
    if (path === "/api/v1/session/customers" && method === "GET") return json(200, { items: w.logins, capacity: 500 });
    if (path === "/api/v1/websites/sites" && method === "GET") return json(200, { sites: Object.values(w.sites).filter(visible) });
    const m = /^\/api\/v1\/websites\/sites\/([0-9a-f]{32})(\/.*)?$/.exec(path);
    const site = m ? w.sites[m[1]] : undefined;
    if (site && !visible(site)) return json(404, problem(404, "Not Found", "That website was not found."), "application/problem+json");
    if (site && method === "GET" && !m[2]) w.reads.push(site.account_id);
    if (site && method === "GET" && !m[2] && w.unreadable.has(site.account_id)) return json(503, huma(503, "Service Unavailable", websitesNoBroker), "application/problem+json");
    if (site && method === "GET" && !m[2]) { const { usage, ...rest } = site; return json(200, { ...rest, php_versions: ["8.3"], php_installable: [] }); }
    if (site && method === "POST" && m[2] === "/state") {
      if (w.delay) await new Promise((r) => setTimeout(r, w.delay));
      const body = JSON.parse(request.postData() ?? "{}");
      const extra = Object.keys(body).filter((k) => !["state", "expected_revision", "reason"].includes(k));
      if (extra.length) return json(422, problem(422, "Unprocessable Entity", "The request has a field this form does not use."), "application/problem+json");
      if (!["active", "suspended"].includes(body.state)) return json(422, problem(422, "Unprocessable Entity", "state must be active or suspended."), "application/problem+json");
      let given;
      if ("reason" in body) {
        if (body.state === "active") return json(422, problem(422, "Unprocessable Entity", reasonOnResume), "application/problem+json");
        if (w.noStore) return json(503, huma(503, "Service Unavailable", websiteReasonNoStore), "application/problem+json");
        const c = cleanReason(body.reason);
        if (c.why) return json(422, problem(422, "Unprocessable Entity", c.why), "application/problem+json");
        given = c.reason;
      }
      if (w.stale.has(site.account_id)) { w.stale.delete(site.account_id); Object.assign(site, suspended("Changed by another admin", now.toISOString()), { revision: 9 }); }
      if (body.expected_revision !== site.revision) return json(409, problem(409, "Conflict", websiteStale), "application/problem+json");
      if (w.refuse.has(site.account_id)) return json(422, problem(422, "Unprocessable Entity", rejectedSuspend, "account service: web rejected"), "application/problem+json");
      const apply = () => {
        const was = site.state === "suspended" ? site.suspension : undefined;
        site.state = body.state; site.revision += 1;
        if (body.state === "active") delete site.suspension;
        else site.suspension = { reason: given ?? was?.reason ?? "", suspended_at: was?.suspended_at ?? now.toISOString(), suspended_by: "local-operator" };
      };
      if (w.lose.has(site.account_id)) { apply(); return route.abort("connectionreset"); }
      if (w.noAnswer.has(site.account_id)) {
        if (w.noAnswerApplies) apply();
        return json(503, huma(503, "Service Unavailable", websiteNoAnswer, "account service: context deadline exceeded"), "application/problem+json");
      }
      apply();
      const { usage, ...rest } = site;
      return json(200, { ...rest, php_versions: ["8.3"], php_installable: [] });
    }
    w.unanswered.push(`${method} ${path}`);
    return json(404, problem(404, "Not Found", "The stand-in has no answer for this request."), "application/problem+json");
  });
}

// ---- Checks -----------------------------------------------------------------

let pass = 0, fail = 0;
const started = Date.now();
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  [${Math.round((Date.now() - started) / 1000)}s] ${name}${!ok && detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();

async function open(w, width, path, marker) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone, timezoneId: "UTC", locale: "en-GB" });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${width} ${path}: pageerror: ${e.message}`));
  page.on("console", (msg) => { if (msg.type() === "error" && !/\b(403|404|409|422|503)\b/.test(msg.text())) errors.push(`${width} ${path}: console: ${msg.text()}`); });
  await serve(page, w);
  await page.goto(`${origin}${path}`);
  await page.getByTestId(marker).first().waitFor({ timeout: 15000 });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const settled = async (page) => {
  await page.evaluate(() => Promise.all(document.getAnimations().filter((a) => Number.isFinite(a.effect?.getComputedTiming?.().endTime ?? Infinity)).map((a) => a.finished.catch(() => {})))).catch(() => {});
  await page.waitForTimeout(200);
};
const outside = (page, selector) => page.evaluate((sel) => {
  const box = document.querySelector(sel);
  if (!box) return undefined;
  const b = box.getBoundingClientRect();
  const out = [];
  for (const el of box.querySelectorAll("*")) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    const style = getComputedStyle(el);
    if ((style.position === "absolute" || style.position === "fixed") && (style.clipPath !== "none" || style.clip !== "auto") && r.width <= 1) continue;
    if (r.right > b.right + 1 || r.left < b.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} of ${Math.round(b.left)}..${Math.round(b.right)}`);
  }
  return out.slice(0, 4);
}, selector);
const inside = async (page, tag, selector, label) => {
  const out = await outside(page, selector);
  check(`${tag}: nothing sticks out of ${label} sideways`, Array.isArray(out) && out.length === 0, out === undefined ? "not found" : out.join("; "));
};
const dialogSel = "[data-testid=customer-websites-dialog]";
const shot = async (page, name) => { await settled(page); await page.screenshot({ path: join(outDir, `${name}.png`), fullPage: true }); };
const dialogShot = async (page, name, grow = true) => {
  const size = page.viewportSize();
  if (grow) {
    const tall = await page.locator(dialogSel).evaluate((el) => el.scrollHeight + 80);
    await page.setViewportSize({ width: size.width, height: Math.max(size.height, tall) });
  }
  await settled(page);
  await page.screenshot({ path: join(outDir, `${name}.png`) });
  if (grow) await page.setViewportSize(size);
};
const text = (locator) => locator.first().evaluate((el) => (el.textContent ?? "").replace(/\s+/g, " ").trim());
const rowOf = (page, username) => page.locator(`[data-testid="login-row"][data-username="${username}"]`);
const posts = (w) => w.sent.filter((s) => s.method === "POST" && s.path.endsWith("/state")).map((s) => ({ id: s.path.split("/")[5], body: JSON.parse(s.body), csrf: s.csrf }));
const domainOf = (w, accountId) => w.sites[accountId]?.domain;
const focusedIs = (page, username) => page.waitForFunction((u) => {
  const el = document.activeElement;
  return el?.getAttribute("data-testid") === "login-actions" && el.closest("[data-testid=login-row]")?.getAttribute("data-username") === u;
}, username, { timeout: 5000 }).then(() => true, () => false);

async function menuItems(page, username) {
  await rowOf(page, username).getByTestId("login-actions").click();
  const menu = page.getByRole("menu");
  await menu.waitFor();
  const items = await menu.getByRole("menuitem").allTextContents();
  const ids = await menu.locator("[data-testid]").evaluateAll((els) => els.map((e) => e.getAttribute("data-testid")));
  return { menu, items: items.map((t) => t.trim()), ids };
}
async function openJob(page, username, job) {
  const { menu } = await menuItems(page, username);
  await menu.getByTestId(`${job}-websites`).click();
  await page.locator(dialogSel).getByTestId("customer-websites-form").waitFor();
  await settled(page);
  return page.locator(dialogSel);
}
const items = (dialog) => dialog.getByTestId("customer-websites-item").evaluateAll((els) => els.map((el) => ({
  domain: el.getAttribute("data-domain"), group: el.getAttribute("data-group"),
  ticked: el.querySelector("[role=checkbox]")?.getAttribute("aria-checked") === "true",
  disabled: el.querySelector("[role=checkbox]")?.hasAttribute("data-disabled") ?? false,
  text: (el.textContent ?? "").replace(/\s+/g, " ").trim(),
})));
const waitFinished = (page) => page.locator(`${dialogSel} [data-testid=customer-websites-run][data-state=finished]`).waitFor({ timeout: 20000 });

// ---- Admin at 1440 and 390: the menu, the dialog, a run with a refusal ------------

for (const width of [1440, 390]) {
  const tag = `admin ${width}`;
  const w = world(adminSession, { refuse: new Set([hid(2)]) });
  const { context, page } = await open(w, width, "/customers", "logins-list");
  await rowOf(page, "alice").getByTestId("login-websites-count").filter({ hasText: "5 websites" }).waitFor();

  // Which rows offer which job: computed from the stand-in data.
  for (const l of w.logins) {
    const states = l.websites.map((x) => w.sites[x]?.state);
    const live = states.filter((s) => s === "active").length, susp = states.filter((s) => s === "suspended").length;
    const { ids, items: names } = await menuItems(page, l.username);
    const wantS = live > 0, wantR = susp > 0;
    const okS = ids.includes("suspend-websites") === wantS, okR = ids.includes("resume-websites") === wantR;
    const sLabel = names.find((n) => n.startsWith("Suspend")), rLabel = names.find((n) => n.startsWith("Resume"));
    const wantSLabel = live === 1 ? "Suspend website…" : "Suspend websites…", wantRLabel = susp === 1 ? "Resume website…" : "Resume websites…";
    check(`${tag}: ${l.username}'s menu offers ${wantS ? `"${wantSLabel}"` : "no Suspend"} and ${wantR ? `"${wantRLabel}"` : "no Resume"}`, okS && okR && (!wantS || sLabel === wantSLabel) && (!wantR || rLabel === wantRLabel), JSON.stringify(names));
    await page.keyboard.press("Escape");
    await page.getByRole("menu").waitFor({ state: "hidden" });
  }

  const dialog = await openJob(page, "alice", "suspend");
  const list = await items(dialog);
  const alice = w.logins.find((l) => l.username === "alice");
  const sharedIds = alice.websites.filter((x) => w.logins.some((l) => l.username !== "alice" && l.websites.includes(x)));
  const expectTicked = alice.websites.filter((x) => w.sites[x].state === "active" && !sharedIds.includes(x)).map((x) => w.sites[x].domain).sort();
  const byGroup = (g) => list.filter((i) => i.group === g).map((i) => i.domain);
  const wantChange = alice.websites.filter((x) => w.sites[x].state === "active").map((x) => w.sites[x].domain).sort();
  const wantAlready = alice.websites.filter((x) => w.sites[x].state === "suspended").map((x) => w.sites[x].domain).sort();
  check(`${tag}: the dialog lists all ${alice.websites.length} websites: the live ones by domain, then the suspended ones`, list.map((i) => i.domain).join() === [...wantChange, ...wantAlready].join() && byGroup("change").join() === wantChange.join(), JSON.stringify(list.map((i) => i.domain)));
  check(`${tag}: the live websites no one else opens are ticked`, list.filter((i) => i.ticked).map((i) => i.domain).sort().join() === expectTicked.join(), JSON.stringify(list.filter((i) => i.ticked).map((i) => i.domain)));
  const echo = list.find((i) => i.domain === "echo.example.com");
  check(`${tag}: the shared website is unticked and says who else opens it`, echo && !echo.ticked && echo.text.includes("Also opened by bob: suspending it takes it from them too"), echo?.text);
  const delta = list.find((i) => i.domain === "delta.example.com");
  check(`${tag}: the already suspended one is left out, unticked and disabled, with its reason and since when`, delta && delta.group === "already" && !delta.ticked && delta.disabled && delta.text.includes(`Reason: “${oldReason}”`) && delta.text.includes("Suspended since"), delta?.text);
  check(`${tag}: it says it is left out`, (await text(dialog.getByTestId("customer-websites-already"))) === "Already suspended, so left out");
  check(`${tag}: the title names the customer's websites`, (await text(dialog.getByTestId("customer-websites-title"))) === "Suspend alice's websites?");
  const signin = await text(dialog.getByTestId("customer-websites-signin"));
  check(`${tag}: one line tells this from turning sign-in off`, signin === "This suspends websites, not the sign-in: alice can still sign in and read your reason. Turn off sign-in, in this row's menu, is the other control.", signin);
  check(`${tag}: the reason field has the per-website label`, (await text(dialog.locator("label").first())) === "Reason, shown to the customer");
  check(`${tag}: the button counts what is ticked`, (await text(dialog.getByTestId("customer-websites-confirm"))) === `Suspend ${expectTicked.length} websites`);
  check(`${tag}: "Also give this reason…" is off and disabled while the reason is empty`, await dialog.getByTestId("customer-websites-again").evaluate((el) => el.getAttribute("aria-checked") === "false" && el.hasAttribute("data-disabled")));
  check(`${tag}: no horizontal overflow on the page with the dialog open`, await noOverflow(page));
  await inside(page, tag, dialogSel, "the suspend dialog");
  const aliceOverlaps = await dialog.getByTestId("customer-websites-item").evaluateAll((els) => els.slice(1).filter((el, i) => el.getBoundingClientRect().top < els[i].getBoundingClientRect().bottom - 1).length);
  check(`${tag}: no website row overlaps the next`, aliceOverlaps === 0, String(aliceOverlaps));
  await dialogShot(page, `suspend-dialog-${width}`);

  // 201 letters: refused before anything is sent; 200 letters: accepted.
  const reason = dialog.getByTestId("customer-websites-reason");
  await reason.fill("x".repeat(201));
  const before = posts(w).length;
  await reason.press("Enter");
  await page.waitForTimeout(300);
  check(`${tag}: a 201-letter reason shows the server's words and sends nothing`, (await text(dialog.getByTestId("customer-websites-reason-error"))) === "The reason is 201 letters long; it can be at most 200. Shorten it. Nothing changed." && posts(w).length === before);
  check(`${tag}: the count says by how much`, (await text(dialog.getByTestId("customer-websites-reason-count"))) === "201 of 200 letters: 1 too many");
  check(`${tag}: the confirm button is marked not usable`, (await dialog.getByTestId("customer-websites-confirm").getAttribute("aria-disabled")) === "true");
  await inside(page, tag, dialogSel, "the dialog with the 201-letter error");
  await reason.fill("x".repeat(200));
  check(`${tag}: a 200-letter reason is accepted`, (await dialog.getByTestId("customer-websites-reason-error").count()) === 0 && (await dialog.getByTestId("customer-websites-confirm").getAttribute("aria-disabled")) === null && (await text(dialog.getByTestId("customer-websites-reason-count"))) === "200 of 200 letters");
  await inside(page, tag, dialogSel, "the dialog with a 200-letter reason");
  const given = "  Invoice 2001 is unpaid  ";
  await reason.fill(given);
  check(`${tag}: with a reason, "Also give this reason…" can be ticked`, await dialog.getByTestId("customer-websites-again").evaluate((el) => !el.hasAttribute("data-disabled")));

  // Run: one refusal in the middle.
  await dialog.getByTestId("customer-websites-confirm").click();
  await waitFinished(page);
  const sent = posts(w);
  const expectOrder = expectTicked.map((d) => Object.values(w.sites).find((s) => s.domain === d).account_id);
  check(`${tag}: one request per ticked website, in list order`, sent.map((p) => p.id).join() === expectOrder.join(), JSON.stringify(sent.map((p) => domainOf(w, p.id))));
  check(`${tag}: each sends only state, the trimmed reason and the revision it read, with the CSRF token`, sent.every((p) => JSON.stringify(Object.keys(p.body).sort()) === JSON.stringify(["expected_revision", "reason", "state"]) && p.body.state === "suspended" && p.body.reason === given.trim() && p.body.expected_revision === 3 && p.csrf), JSON.stringify(sent.map((p) => p.body)));
  check(`${tag}: nothing was sent for the shared or the already suspended website`, !sent.some((p) => [hid(4), hid(5)].includes(p.id)));
  const run = dialog.getByTestId("customer-websites-run");
  check(`${tag}: a partial run gets the warning mark, not the done mark`, (await run.getAttribute("data-tone")) === "partial" && (await dialog.getByTestId("customer-websites-mark-warning").count()) === 1 && (await dialog.getByTestId("customer-websites-mark-done").count()) === 0);
  const done = expectOrder.length - 1;
  const summary = await text(dialog.getByTestId("customer-websites-summary"));
  check(`${tag}: the summary counts what was done`, summary === `Suspended ${done} of alice's ${expectOrder.length} websites. 1 was not suspended; it is listed below with why.`, summary);
  const failure = dialog.locator('[data-testid=customer-websites-failure][data-domain="bravo.example.com"]');
  check(`${tag}: the report names the refused website with the server's own words`, (await failure.count()) === 1 && (await text(failure.getByTestId("customer-websites-failure-why"))) === rejectedSuspend);
  check(`${tag}: and says what to do next`, (await text(failure)).includes("Next step: Try again after the web server has been checked."));
  check(`${tag}: the request is under Technical details`, (await failure.locator("details").evaluate((d) => d.textContent)).includes(`POST /api/v1/websites/sites/${hid(2)}/state returned HTTP 422`));
  await inside(page, tag, dialogSel, "the report");
  await dialogShot(page, `suspend-report-${width}`);
  check(`${tag}: focus is on Close when the run ends`, await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "customer-websites-close", null, { timeout: 5000 }).then(() => true, () => false));
  await page.keyboard.press("Enter");
  await page.locator(dialogSel).waitFor({ state: "hidden" });
  check(`${tag}: focus returns to alice's row button`, await focusedIs(page, "alice"));
  const notice = page.getByTestId("customer-websites-notice");
  await notice.waitFor();
  check(`${tag}: the page notice keeps the warning mark and the summary`, (await notice.getAttribute("data-tone")) === "partial" && (await text(notice)).startsWith(summary));
  const suspendedNow = alice.websites.filter((x) => w.sites[x].state === "suspended").length;
  await rowOf(page, "alice").getByTestId("login-websites-count").filter({ hasText: `${suspendedNow} suspended` }).waitFor({ timeout: 5000 }).catch(() => {});
  check(`${tag}: the row shows the new states without reloading the page`, (await text(rowOf(page, "alice").getByTestId("login-websites-count"))) === `5 websites · ${suspendedNow} suspended`, await text(rowOf(page, "alice").getByTestId("login-websites-count")));
  check(`${tag}: no horizontal overflow after the run`, await noOverflow(page));
  await page.evaluate(() => window.scrollTo(0, 0));
  await shot(page, `customers-after-suspend-${width}`);

  // Resume: lists the suspended ones with each reason; reasons differ.
  const resume = await openJob(page, "alice", "resume");
  const rlist = await items(resume);
  const susp = alice.websites.filter((x) => w.sites[x].state === "suspended").map((x) => w.sites[x]);
  check(`${tag}: Resume ticks every suspended website`, rlist.filter((i) => i.ticked).map((i) => i.domain).sort().join() === susp.map((s) => s.domain).sort().join(), JSON.stringify(rlist));
  check(`${tag}: Resume shows each one's reason`, susp.every((s) => rlist.find((i) => i.domain === s.domain)?.text.includes(`Reason: “${s.suspension.reason}”`)));
  check(`${tag}: Resume says the reasons differ`, (await text(resume.getByTestId("customer-websites-reasons-differ"))) === "These websites were not all suspended for the same reason. Read each reason before you resume them.");
  check(`${tag}: a live shared website on Resume carries no "gives it back" note`, !(rlist.find((i) => i.domain === "echo.example.com")?.text ?? "x").includes("Also opened by") && rlist.some((i) => i.domain === "echo.example.com"));
  check(`${tag}: Resume has no reason field`, (await resume.getByTestId("customer-websites-reason").count()) === 0);
  check(`${tag}: the live ones are listed as already live`, (await text(resume.getByTestId("customer-websites-already"))) === `Already live (${alice.websites.length - susp.length})`);
  await inside(page, tag, dialogSel, "the resume dialog");
  await dialogShot(page, `resume-dialog-${width}`);
  const mark = posts(w).length;
  await resume.getByTestId("customer-websites-confirm").click();
  await waitFinished(page);
  const rsent = posts(w).slice(mark);
  check(`${tag}: Resume sends state active and the revision, never a reason`, rsent.length === susp.length && rsent.every((p) => JSON.stringify(Object.keys(p.body).sort()) === JSON.stringify(["expected_revision", "state"]) && p.body.state === "active"), JSON.stringify(rsent.map((p) => p.body)));
  check(`${tag}: a full run gets the done mark`, (await dialog.getByTestId("customer-websites-run").getAttribute("data-tone")) === "done" && (await dialog.getByTestId("customer-websites-mark-done").count()) === 1);
  check(`${tag}: and says it plainly`, (await text(dialog.getByTestId("customer-websites-summary"))) === `Resumed all ${susp.length} of alice's websites.`);
  await dialogShot(page, `resume-report-${width}`);
  await dialog.getByTestId("customer-websites-close").click();
  await page.locator(dialogSel).waitFor({ state: "hidden" });
  check(`${tag}: focus returns to the row after Resume too`, await focusedIs(page, "alice"));
  await rowOf(page, "alice").getByTestId("login-websites-count").filter({ hasText: /^5 websites$/ }).waitFor({ timeout: 5000 }).catch(() => {});
  check(`${tag}: the row shows them live again`, (await text(rowOf(page, "alice").getByTestId("login-websites-count"))) === "5 websites");
  // The shell's own reads (server, platform, services) are not this job's and get a 404 here.
  const ours = w.unanswered.filter((r) => /\/websites\/|\/customers/.test(r));
  check(`${tag}: every websites and customers request was answered by the stand-in`, ours.length === 0, ours.join(", "));
  await context.close();
}

// ---- The already-suspended get the new reason, by choice ----------------------------

{
  const tag = "admin 1440 again";
  const w = world(adminSession);
  const { context, page } = await open(w, 1440, "/customers", "logins-list");
  await rowOf(page, "alice").getByTestId("login-websites-count").filter({ hasText: "5 websites" }).waitFor();
  const dialog = await openJob(page, "alice", "suspend");
  await dialog.getByTestId("customer-websites-reason").fill("Invoice 3003 is unpaid");
  await dialog.getByTestId("customer-websites-again").click();
  const list = await items(dialog);
  check(`${tag}: ticking it ticks the already suspended website`, list.find((i) => i.domain === "delta.example.com")?.ticked === true);
  check(`${tag}: and says what that does`, (await text(dialog.getByTestId("customer-websites-again-hint"))) === "They stay suspended since the same day; their customer sees this reason instead of the one before.");
  await dialog.getByTestId("customer-websites-confirm").click();
  await waitFinished(page);
  const d = posts(w).find((p) => p.id === hid(4));
  check(`${tag}: the suspended one is sent state suspended with the new reason`, d && d.body.state === "suspended" && d.body.reason === "Invoice 3003 is unpaid");
  check(`${tag}: its since-when stays (stand-in keeps it as the server's keepSuspension does)`, w.sites[hid(4)].suspension.suspended_at === "2026-12-01T08:15:00Z");
  await context.close();
}

// ---- A conflict, and Stop after the second ---------------------------------------------

{
  const tag = "admin 1440 conflict";
  const w = world(adminSession, { stale: new Set([hid(10)]) });
  const { context, page } = await open(w, 1440, "/customers", "logins-list");
  await rowOf(page, "carla").getByTestId("login-websites-count").filter({ hasText: "3 websites" }).waitFor();
  const dialog = await openJob(page, "carla", "suspend");
  await dialog.getByTestId("customer-websites-confirm").click();
  await waitFinished(page);
  const sent = posts(w);
  check(`${tag}: each website is sent once; the conflicting one is not sent again`, sent.map((p) => p.id).join() === [hid(9), hid(10), hid(11)].join(), JSON.stringify(sent.map((p) => domainOf(w, p.id))));
  check(`${tag}: no reason key is sent when the field is empty`, sent.every((p) => !("reason" in p.body)));
  const f = dialog.locator('[data-testid=customer-websites-failure][data-domain="c2.example.com"]');
  check(`${tag}: the report has the server's words for the conflict`, (await text(f.getByTestId("customer-websites-failure-why"))) === websiteStale);
  check(`${tag}: it read the website again once and says what it is now`, (await text(f.getByTestId("customer-websites-failure-now"))) === "Read again just now: it is suspended already, by another change. Nothing was sent again.");
  check(`${tag}: and what to do next`, (await text(f)).includes("Next step: Open Suspend websites… again: it lists the websites as they are now."));
  check(`${tag}: the rest still ran`, (await text(dialog.getByTestId("customer-websites-summary"))) === "Suspended 2 of carla's 3 websites. 1 was not suspended; it is listed below with why.");
  await dialogShot(page, "conflict-report-1440");
  await context.close();
}
{
  const tag = "admin 390 stop";
  const w = world(adminSession, { delay: 700 });
  const { context, page } = await open(w, 390, "/customers", "logins-list");
  await rowOf(page, "stopper").getByTestId("login-websites-count").filter({ hasText: "4 websites" }).waitFor();
  const dialog = await openJob(page, "stopper", "suspend");
  await dialog.getByTestId("customer-websites-confirm").click();
  const progress = dialog.getByTestId("customer-websites-progress");
  await progress.filter({ hasText: "Suspending 2 of 4" }).waitFor({ timeout: 10000 });
  const parts = await progress.evaluate((el) => [...el.children].map((c) => c.textContent.trim()));
  check(`${tag}: progress says "Suspending 2 of 4" and names the website`, parts.join(" | ") === "Suspending 2 of 4 | s2.example.com", parts.join(" | "));
  await dialogShot(page, "progress-390", false);
  await dialog.getByTestId("customer-websites-stop").click();
  check(`${tag}: Stop says it finishes the one in flight`, (await text(dialog.getByTestId("customer-websites-stop"))) === "Stopping after this one…");
  await waitFinished(page);
  await page.waitForTimeout(1600);
  const sent = posts(w);
  check(`${tag}: after Stop on the second, exactly two were sent`, sent.length === 2, String(sent.length));
  check(`${tag}: the report says the rest was not tried because of Stop`, (await text(dialog.getByTestId("customer-websites-summary"))) === "Suspended 2 of stopper's 4 websites. 2 were not tried because you pressed Stop.");
  check(`${tag}: and names each one not tried`, (await dialog.getByTestId("customer-websites-untried-item").allTextContents()).join() === "s3.example.com,s4.example.com");
  check(`${tag}: a stopped run gets the warning mark`, (await dialog.getByTestId("customer-websites-run").getAttribute("data-tone")) === "partial");
  await inside(page, tag, dialogSel, "the stopped report");
  await dialogShot(page, "stop-report-390");
  await context.close();
}

// ---- One website, no website, 40 websites ------------------------------------------------

{
  const tag = "admin 390 one";
  const w = world(adminSession);
  const { context, page } = await open(w, 390, "/customers", "logins-list");
  await rowOf(page, "solo").getByTestId("login-websites-count").filter({ hasText: "1 website" }).waitFor();
  const dialog = await openJob(page, "solo", "suspend");
  const words = [await text(dialog.getByTestId("customer-websites-title")), await text(dialog.getByTestId("customer-websites-confirm")), await text(dialog.getByTestId("customer-websites-cancel")), await text(dialog.getByTestId("customer-websites-ticked"))];
  check(`${tag}: one website is spoken of in the singular`, words.join(" | ") === "Suspend solo's website? | Suspend 1 website | Keep it live | Ticked", words.join(" | "));
  await dialogShot(page, "one-website-390");
  await dialog.getByTestId("customer-websites-tick").first().click();
  await dialog.getByTestId("customer-websites-list-error").waitFor({ timeout: 3000 }).catch(() => {});
  check(`${tag}: with nothing ticked it says so and the button is not usable`, (await dialog.getByTestId("customer-websites-list-error").count()) === 1 && (await text(dialog.getByTestId("customer-websites-list-error"))) === "Tick at least one website to suspend." && (await dialog.getByTestId("customer-websites-confirm").getAttribute("aria-disabled")) === "true");
  await dialog.getByTestId("customer-websites-tick").first().click();
  await dialog.getByTestId("customer-websites-confirm").click();
  await waitFinished(page);
  const all = `${await text(dialog.getByTestId("customer-websites-report-title"))} ${await text(dialog.getByTestId("customer-websites-summary"))}`;
  check(`${tag}: the report never says "all 1" or "1 websites"`, all === "Suspended the website Suspended solo's website." && !/all 1|1 websites/.test(all), all);
  await context.close();
}
{
  const tag = "admin 390 none";
  const w = world(adminSession);
  const { context, page } = await open(w, 390, "/customers", "logins-list");
  await rowOf(page, "emptyco").getByTestId("login-websites-count").waitFor();
  const { ids } = await menuItems(page, "emptyco");
  check(`${tag}: a customer with no websites is offered neither job`, !ids.includes("suspend-websites") && !ids.includes("resume-websites") && ids.includes("new-link"), JSON.stringify(ids));
  await context.close();
}
{
  const tag = "admin 390 forty";
  const w = world(adminSession);
  const { context, page } = await open(w, 390, "/customers", "logins-list");
  await rowOf(page, "many").getByTestId("login-websites-count").filter({ hasText: "40 websites" }).waitFor();
  const dialog = await openJob(page, "many", "suspend");
  check(`${tag}: all 40 are listed`, (await dialog.getByTestId("customer-websites-item").count()) === 40);
  const scroll = await dialog.getByTestId("customer-websites-scroll").evaluate((el) => ({ sh: el.scrollHeight, ch: el.clientHeight }));
  check(`${tag}: the list scrolls inside the dialog`, scroll.sh > scroll.ch + 10, JSON.stringify(scroll));
  const box = await page.locator(dialogSel).boundingBox();
  check(`${tag}: the dialog fits the screen`, box && box.y >= 0 && box.y + box.height <= 844 + 1, JSON.stringify(box));
  const confirm = dialog.getByTestId("customer-websites-confirm");
  await confirm.scrollIntoViewIfNeeded();
  const cb = await confirm.boundingBox();
  check(`${tag}: the confirm button is reachable on a 390 px screen`, cb && cb.y >= 0 && cb.y + cb.height <= 844 && cb.x >= 0 && cb.x + cb.width <= 390, JSON.stringify(cb));
  check(`${tag}: no horizontal overflow on the page`, await noOverflow(page));
  await inside(page, tag, dialogSel, "the dialog with 40 websites and long domains");
  await inside(page, tag, `${dialogSel} [data-testid=customer-websites-scroll]`, "the scrolling list");
  const overlaps = await dialog.getByTestId("customer-websites-item").evaluateAll((els) => {
    const out = [];
    for (let i = 1; i < els.length; i++) {
      const a = els[i - 1].getBoundingClientRect(), b = els[i].getBoundingClientRect();
      if (b.top < a.bottom - 1) out.push(`${els[i - 1].dataset.domain} over ${els[i].dataset.domain}`);
      // Nothing inside a row reaches below the row.
      for (const c of els[i - 1].querySelectorAll("*")) { const r = c.getBoundingClientRect(); if (r.height && r.bottom > a.bottom + 1) { out.push(`${els[i - 1].dataset.domain}: text below its row`); break; } }
    }
    return out.slice(0, 4);
  });
  check(`${tag}: no website row overlaps the next (long domains wrap inside their row)`, overlaps.length === 0, overlaps.join("; "));
  await page.evaluate((sel) => { const d = document.querySelector(sel); if (d) d.scrollTop = 0; }, dialogSel);
  await dialogShot(page, "forty-websites-390", false);
  await context.close();
}

// ---- Review fix 1: an answer that does not say whether the change was made ------------------

for (const width of [390, 1440]) {
  for (const applied of [true, false]) {
    const tag = `admin ${width} unknown ${applied ? "applied" : "not applied"}`;
    const w = world(adminSession, { noAnswer: new Set([hid(17)]), noAnswerApplies: applied });
    const { context, page } = await open(w, width, "/customers", "logins-list");
    await rowOf(page, "slowco").getByTestId("login-websites-count").filter({ hasText: "3 websites" }).waitFor();
    const dialog = await openJob(page, "slowco", "suspend");
    await dialog.getByTestId("customer-websites-reason").fill("Invoice 5005 is unpaid");
    await dialog.getByTestId("customer-websites-confirm").click();
    await waitFinished(page);
    const sent = posts(w);
    check(`${tag}: slow1 and slow2 were sent, then the run stopped`, sent.map((p) => p.id).join() === [hid(16), hid(17)].join(), JSON.stringify(sent.map((p) => domainOf(w, p.id))));
    check(`${tag}: slow2 was read again exactly once, and nothing else was`, w.reads.join() === hid(17), JSON.stringify(w.reads));
    const state = w.sites[hid(17)].state;
    check(`${tag}: the stand-in's slow2 is ${applied ? "suspended" : "live"} as set up`, state === (applied ? "suspended" : "active"), state);
    const f = dialog.locator('[data-testid=customer-websites-failure][data-domain="slow2.example.com"]');
    check(`${tag}: slow2 is reported as not confirmed, not as refused`, (await f.getAttribute("data-result")) === "unknown" && (await text(f)).startsWith("slow2.example.com: The panel could not confirm the change."), await text(f));
    check(`${tag}: it says the server could not tell, in plain words`, (await text(f.getByTestId("customer-websites-failure-why"))) === "The server answered that it could not tell whether the change was made.");
    const nowWant = applied ? "Read again just now: it is suspended after all. Nothing was sent again." : "Read again just now: it is still live, so it was not suspended. Nothing was sent again.";
    check(`${tag}: it was read again and says what it is now`, (await text(f.getByTestId("customer-websites-failure-now"))) === nowWant && (await f.getAttribute("data-now")) === state, await text(f.getByTestId("customer-websites-failure-now")));
    const nextWant = applied ? "Next step: Nothing more to do for it. Open the website to check the reason its customer reads." : "Next step: Open Suspend websites… again: it lists the websites as they are now.";
    check(`${tag}: and what to do next`, (await text(f)).includes(nextWant), await text(f));
    const tech = await f.locator("details").evaluate((d) => d.textContent);
    check(`${tag}: the server's own words and the request are under Technical details`, tech.includes(`POST /api/v1/websites/sites/${hid(17)}/state returned HTTP 503`) && tech.includes(websiteNoAnswer) && tech.includes("account service: context deadline exceeded"), tech);
    const summary = await text(dialog.getByTestId("customer-websites-summary"));
    const wantSummary = applied
      ? "2 of slowco's 3 websites are suspended now. 1 was not tried because the panel could not tell whether the change to slow2.example.com was made."
      : "Suspended 1 of slowco's 3 websites. 1 was not suspended; it is listed below with why. 1 was not tried because the panel could not tell whether the change to slow2.example.com was made.";
    check(`${tag}: the summary counts slow2 by what the read found`, summary === wantSummary, summary);
    if (applied) check(`${tag}: it never says slow2 was not suspended`, !/was not suspended/.test(summary));
    check(`${tag}: the title agrees`, (await text(dialog.getByTestId("customer-websites-report-title"))) === (applied ? "2 of 3 suspended now" : "Suspended 1 of 3"));
    check(`${tag}: the warning mark, not the done mark`, (await dialog.getByTestId("customer-websites-run").getAttribute("data-tone")) === "partial" && (await dialog.getByTestId("customer-websites-mark-done").count()) === 0);
    check(`${tag}: slow3 is named as not tried`, (await dialog.getByTestId("customer-websites-untried-item").allTextContents()).join() === "slow3.example.com");
    check(`${tag}: no horizontal overflow`, await noOverflow(page));
    await inside(page, tag, dialogSel, "the report");
    await dialogShot(page, `unknown-${applied ? "applied" : "not-applied"}-report-${width}`);
    await dialog.getByTestId("customer-websites-close").click();
    await page.locator(dialogSel).waitFor({ state: "hidden" });
    const notice = page.getByTestId("customer-websites-notice");
    await notice.waitFor();
    check(`${tag}: the page notice says the same`, (await text(notice)).startsWith(wantSummary), await text(notice));
    const want = `3 websites · ${applied ? 2 : 1} suspended`;
    await rowOf(page, "slowco").getByTestId("login-websites-count").filter({ hasText: want }).waitFor({ timeout: 5000 }).catch(() => {});
    check(`${tag}: the row agrees with the notice`, (await text(rowOf(page, "slowco").getByTestId("login-websites-count"))) === want, await text(rowOf(page, "slowco").getByTestId("login-websites-count")));
    await context.close();
  }
}

// ---- Review fixes 1 and 3: a lost answer that cannot be checked, then the list read on close ----

for (const width of [390, 1440]) {
  const tag = `admin ${width} unchecked`;
  const w = world(adminSession, { lose: new Set([hid(19)]), unreadable: new Set([hid(19)]) });
  const { context, page } = await open(w, width, "/customers", "logins-list");
  await rowOf(page, "lone").getByTestId("login-websites-count").filter({ hasText: "1 website" }).waitFor();
  const dialog = await openJob(page, "lone", "suspend");
  await dialog.getByTestId("customer-websites-confirm").click();
  await waitFinished(page);
  check(`${tag}: one request was sent and the stand-in made the change`, posts(w).length === 1 && w.sites[hid(19)].state === "suspended");
  check(`${tag}: it tried to read it again exactly once`, w.reads.join() === hid(19), JSON.stringify(w.reads));
  const f = dialog.locator('[data-testid=customer-websites-failure][data-domain="lone.example.com"]');
  check(`${tag}: the lost answer is reported as not confirmed`, (await f.getAttribute("data-result")) === "unknown" && (await text(f.getByTestId("customer-websites-failure-why"))) === "The panel lost its connection to the server before it answered. The change may still finish.");
  check(`${tag}: it could not be checked and says how to see it`, (await text(f.getByTestId("customer-websites-failure-now"))) === "It could not be checked: open the website to see its state. Nothing was sent again." && (await text(f)).includes("Next step: Open the website to see its state. If it is still live, open Suspend websites… again."), await text(f));
  const summary = await text(dialog.getByTestId("customer-websites-summary"));
  check(`${tag}: the summary does not say it was not suspended`, summary === "No website of lone is known to be suspended now. 1 could not be checked: open it to see its state; it is listed below." && !/was not suspended/.test(summary), summary);
  check(`${tag}: the title does not claim a count it does not know`, (await text(dialog.getByTestId("customer-websites-report-title"))) === "0 of 1 known to be suspended");
  await inside(page, tag, dialogSel, "the report");
  await dialogShot(page, `unchecked-report-${width}`);
  // The server answers again; closing reads the list, which settles it.
  w.unreadable.clear();
  await dialog.getByTestId("customer-websites-close").click();
  await page.locator(dialogSel).waitFor({ state: "hidden" });
  const notice = page.getByTestId("customer-websites-notice");
  await notice.filter({ hasText: "lone's website is suspended now." }).waitFor({ timeout: 5000 }).catch(() => {});
  const nt = await text(notice);
  check(`${tag}: after the list is read on close, the notice says what it found`, nt.startsWith("lone's website is suspended now.") && !/known to be|could not be checked|was not suspended/.test(nt), nt);
  check(`${tag}: and the row says the same`, (await text(rowOf(page, "lone").getByTestId("login-websites-count"))) === "1 website · 1 suspended", await text(rowOf(page, "lone").getByTestId("login-websites-count")));
  check(`${tag}: no horizontal overflow`, await noOverflow(page));
  await page.evaluate(() => window.scrollTo(0, 0));
  await shot(page, `unchecked-settled-notice-${width}`);
  await context.close();
}

// ---- Review fix 2: the server cannot keep a suspension's reason ---------------------------

for (const width of [390, 1440]) {
  const tag = `admin ${width} no reason store`;
  const w = world(adminSession, { noStore: true });
  const { context, page } = await open(w, width, "/customers", "logins-list");
  await rowOf(page, "carla").getByTestId("login-websites-count").filter({ hasText: "3 websites" }).waitFor();
  const dialog = await openJob(page, "carla", "suspend");
  await dialog.getByTestId("customer-websites-reason").fill("Invoice 6006 is unpaid");
  await dialog.getByTestId("customer-websites-confirm").click();
  await waitFinished(page);
  check(`${tag}: it stopped after the first website, which the server refused`, posts(w).length === 1 && posts(w)[0].body.reason === "Invoice 6006 is unpaid" && ["c1", "c2", "c3"].every((n, i) => w.sites[hid(9 + i)].state === "active"));
  const f = dialog.locator('[data-testid=customer-websites-failure][data-domain="c1.example.com"]');
  check(`${tag}: it is reported as refused`, (await f.getAttribute("data-result")) === "failed" && (await text(f)).startsWith("c1.example.com: The website was not suspended."));
  check(`${tag}: it says the true cause`, (await text(f.getByTestId("customer-websites-failure-why"))) === "This panel cannot keep a suspension's reason, so the server refused the suspension and nothing changed.");
  check(`${tag}: and the next step: suspend without a reason, or have reasons kept`, (await text(f)).includes("Next step: Empty the reason and open Suspend websites… again to suspend them without one (the customer then reads no reason), or check the panel's state folder on the server so it can keep suspension reasons (Technical details)."), await text(f));
  check(`${tag}: the server's own words are under Technical details`, (await f.locator("details").evaluate((d) => d.textContent)).includes(websiteReasonNoStore));
  const summary = await text(dialog.getByTestId("customer-websites-summary"));
  const want = "No website of carla was suspended. 1 was not suspended; it is listed below with why. 2 were not tried because the panel cannot keep a suspension's reason, so each website would be refused the same way.";
  check(`${tag}: the summary gives the true cause for stopping`, summary === want && !/not answering/.test(summary), summary);
  await inside(page, tag, dialogSel, "the report");
  await dialogShot(page, `no-reason-store-report-${width}`);
  await dialog.getByTestId("customer-websites-close").click();
  await page.locator(dialogSel).waitFor({ state: "hidden" });
  const notice = page.getByTestId("customer-websites-notice");
  await notice.waitFor();
  check(`${tag}: the page notice says the same`, (await text(notice)).startsWith(want));
  // The next step works: without a reason the same server suspends them.
  const again = await openJob(page, "carla", "suspend");
  await again.getByTestId("customer-websites-confirm").click();
  await waitFinished(page);
  check(`${tag}: suspending without a reason then works on the same server`, (await text(again.getByTestId("customer-websites-summary"))) === "Suspended all 3 of carla's websites." && posts(w).slice(1).every((p) => !("reason" in p.body)));
  await context.close();
}

// ---- Keyboard only, once through -----------------------------------------------------------

{
  const tag = "keyboard 1440";
  const w = world(adminSession);
  const { context, page } = await open(w, 1440, "/customers", "logins-list");
  await rowOf(page, "kim").getByTestId("login-websites-count").filter({ hasText: "2 websites" }).waitFor();
  let reached = false;
  for (let i = 0; i < 120 && !reached; i++) {
    await page.keyboard.press("Tab");
    reached = await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "login-actions" && document.activeElement.closest("[data-testid=login-row]")?.getAttribute("data-username") === "kim");
  }
  check(`${tag}: Tab reaches kim's row menu`, reached);
  await page.keyboard.press("Enter");
  await page.getByRole("menu").waitFor();
  let onItem = false;
  for (let i = 0; i < 8 && !onItem; i++) {
    await page.keyboard.press("ArrowDown");
    onItem = await page.evaluate(() => document.activeElement?.getAttribute("data-testid") === "suspend-websites" || document.querySelector("[data-testid=suspend-websites][data-highlighted]") !== null);
  }
  check(`${tag}: the arrow keys reach "Suspend websites…"`, onItem);
  await page.keyboard.press("Enter");
  const field = page.locator(dialogSel).getByTestId("customer-websites-reason");
  await field.waitFor();
  const focusedField = await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "customer-websites-reason", null, { timeout: 5000 }).then(() => true, () => false);
  check(`${tag}: the reason field has focus when the dialog opens`, focusedField);
  await page.keyboard.type("Invoice 4004 is unpaid");
  await page.keyboard.press("Enter");
  await waitFinished(page);
  const sent = posts(w);
  check(`${tag}: Enter in the field sends both websites with the reason`, sent.length === 2 && sent.every((p) => p.body.reason === "Invoice 4004 is unpaid"));
  const closeFocused = await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "customer-websites-close", null, { timeout: 5000 }).then(() => true, () => false);
  check(`${tag}: focus is on Close`, closeFocused);
  await page.keyboard.press("Enter");
  await page.locator(dialogSel).waitFor({ state: "hidden" });
  check(`${tag}: focus is back on kim's row menu`, await focusedIs(page, "kim"));
  await context.close();
}

// ---- A customer's session, and an admin viewing as a customer --------------------------------

for (const [tag, who] of [["customer 390", customerSession], ["view-as 1440", viewAsSession]]) {
  const w = world(who);
  const width = tag.endsWith("390") ? 390 : 1440;
  const context = await browser.newContext({ viewport: { width, height: 844 }, deviceScaleFactor: 2, timezoneId: "UTC", locale: "en-GB" });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  await serve(page, w);
  await page.goto(`${origin}/customers`);
  await page.waitForFunction(() => document.querySelector("main, [data-testid=customers], [data-testid=home]") !== null, null, { timeout: 15000 }).catch(() => {});
  await page.waitForTimeout(1500);
  const rows = await page.getByTestId("login-row").count();
  const jobs = await page.locator("[data-testid=suspend-websites], [data-testid=resume-websites], [data-testid=customer-websites-dialog]").count();
  check(`${tag}: the customer sees no customer rows and no Suspend or Resume websites`, rows === 0 && jobs === 0, `rows ${rows}, jobs ${jobs}`);
  check(`${tag}: nothing was sent to the state route`, posts(w).length === 0);
  await page.screenshot({ path: join(outDir, `${tag.replace(" ", "-")}-customers.png`) });
  await context.close();
}

await browser.close();
// A dropped connection is the point of the "unchecked" scenario; Chromium logs it.
for (const e of errors.filter((e) => !/ERR_CONNECTION_RESET/.test(e))) check(`no page error: ${e}`, false);
console.log(`\nTOTAL  ${pass} PASS, ${fail} FAIL`);
process.exit(fail ? 1 : 0);
