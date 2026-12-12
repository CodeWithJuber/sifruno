// Browser proof for batch panel-address, unit u01: Settings, Panel address.
// Updated by the review-fix pass: a certificate for other names (M1), an
// overdue renewal with a "too soon" start (M2), an ended self-signed
// certificate beside Let's Encrypt's (L3), every problem listed with its
// own tone and role, the new words (L1, L2, L4, L5, L6) and the error
// words for a 503 and a 403 for another origin (L7).
// An admin sees the section for each kind of certificate (Let's Encrypt in
// place, Let's Encrypt asked for and failing, Let's Encrypt ended, the
// admin's own file, self-signed and why there is no Let's Encrypt, no HTTPS
// listener), the read failing, the Settings entry in the menu leading
// there, a customer and an admin viewing as a customer never getting the
// section or asking for it; at 390 px and 1440 px, and right to left.
//
// Stand-in API answers only: every /api/ request is answered here, in the
// browser, with synthetic JSON in the shapes internal/api/panel_address.go
// answers (web/src/lib/panel-address.ts parsePanelAddress accepts them). No
// panel server, no broker, no dev VM. Names are example.com / 203.0.113.0/24;
// fingerprints are synthetic; the CSRF value is 43 letters "c".
//
//   node panel-address-proof.mjs <origin> <out-dir> <customer-routes.json>
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const { chromium } = createRequire(import.meta.url)("playwright");

const [origin, outDir, routesFile] = process.argv.slice(2);
if (!origin || !outDir || !routesFile) {
  console.error("usage: node panel-address-proof.mjs <origin> <out-dir> <customer-routes.json>");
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

// ---- Synthetic data ---------------------------------------------------------------

const now = new Date("2026-12-12T09:00:00Z");
const csrf = "c".repeat(43);
const session = (change = {}) => ({ authenticated: true, csrf_token: csrf, expires_at: "2026-12-12T22:00:00Z", ...change });
const adminSession = session({ username: "admin", role: "admin" });
const customerSession = session({ username: "alice", role: "customer", routes: customerRoutes });
const viewingSession = session({ username: "admin", role: "admin", view_as: "alice", routes: customerRoutes });
const refusal = { type: "about:blank", title: "Forbidden", status: 403, detail: "Your login cannot use this part of the panel.", error: "customer_not_allowed" };
const budget = { month: "2026-12", cap_usd_micros: 10000000, reserved_usd_micros: 0, spent_usd_micros: 0, remaining_usd_micros: 10000000, approval_required: true, over_cap: false, reconciliation_required: false };
const fp = (b) => Array.from({ length: 32 }, () => b).join(":");
const selfFP = fp("5A");
const leFP = fp("C3");
const names3 = ["panel.example.com", "www.panel.example.com", "203.0.113.9"];
const https = (over = {}) => ({
  listen: "0.0.0.0:8443", names: names3, addresses: names3.map((n) => `https://${n}:8443`), serves: "self_signed",
  certificate: { kind: "self_signed", not_after: "2028-01-13T10:00:00Z", renew_from: "2027-12-14T10:00:00Z", fingerprint_sha256: selfFP },
  lets_encrypt: null, ...over,
});
const report = (h, over = {}) => ({ $schema: "http://127.0.0.1:8080/PanelAddressReport.json", loopback: "http://127.0.0.1:8080", release: "v0.2.0", https: h, ...over });
const le = (over = {}) => ({ state: "pending", names: ["panel.example.com", "www.panel.example.com"], covered: [], last_failure: null, ...over });
const placed = (over = {}) => le({ state: "in_place", covered: ["panel.example.com"], not_after: "2027-03-12T08:00:00Z", renew_from: "2027-02-10T08:00:00Z", fingerprint_sha256: leFP, ...over });
const selfEnded = { kind: "self_signed", not_after: "2026-12-09T08:00:00Z", renew_from: "2026-11-09T08:00:00Z", fingerprint_sha256: selfFP };

const kinds = {
  "le-in-place": report(https({ serves: "lets_encrypt", lets_encrypt: placed() })),
  "le-pending": report(https({ lets_encrypt: le({ last_failure: { at: "2026-12-12T08:03:00Z", reason: "dns" } }) })),
  "le-expired": report(https({ lets_encrypt: placed({ state: "expired", not_after: "2026-12-01T08:00:00Z", renew_from: "2026-11-01T08:00:00Z" }) })),
  operator: report(https({ serves: "operator", certificate: { kind: "operator", not_after: "2027-06-01T00:00:00Z", fingerprint_sha256: selfFP } })),
  "self-signed": report(https({ names: ["203.0.113.9"], addresses: ["https://203.0.113.9:8443"], why_not_lets_encrypt: "no_public_name" })),
  "self-signed-no-email": report(https({ why_not_lets_encrypt: "no_contact_email" }), { release: "" }),
  loopback: report(null),
  // M1: the panel was renamed from old.example.com; the certificate it holds
  // is for the old name, so it serves its self-signed one at the first name.
  "le-other-names": report(https({ lets_encrypt: { state: "other_names", names: ["panel.example.com", "www.panel.example.com"], covered: ["old.example.com", "www.panel.example.com"], not_after: "2027-03-02T08:00:00Z", fingerprint_sha256: leFP, last_failure: { at: "2026-12-12T08:03:00Z", reason: "connection" } } })),
  // M2: inside the renewal window, and the request at start was "too soon".
  "le-in-window-too-soon": report(https({ serves: "lets_encrypt", lets_encrypt: placed({ not_after: "2026-12-22T08:00:00Z", renew_from: "2026-11-22T08:00:00Z", last_failure: { at: "2026-12-12T08:55:00Z", reason: "too_soon" } }) })),
  // L3: the self-signed certificate has ended, beside a failed request and
  // beside Let's Encrypt's in place (the IP address still gets it).
  "le-pending-self-ended": report(https({ certificate: selfEnded, lets_encrypt: le({ last_failure: { at: "2026-12-12T08:03:00Z", reason: "connection" } }) })),
  "le-in-place-self-ended": report(https({ serves: "lets_encrypt", certificate: selfEnded, lets_encrypt: placed() })),
};

function scenario(name, change = {}) {
  return { name, who: adminSession, answer: kinds["le-in-place"], read: "ok", reads: 0, sent: [], ...change };
}

function answer(s) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const method = request.method();
    const name = routeOf(method, url.pathname);
    const access = name ? table[name] : undefined;
    const json = (status, body, type = "application/json") => route.fulfill({ status, contentType: type, headers: { "cache-control": "no-store" }, body: JSON.stringify(body) });
    if (method !== "GET" && method !== "HEAD") s.sent.push({ method, path: url.pathname });
    if (url.pathname === "/api/v1/settings/panel-address") s.reads += 1;
    if (url.pathname === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (url.pathname === "/api/v1/session" && method === "GET") return json(200, s.who);
    const limited = s.who.role === "customer" || Boolean(s.who.view_as);
    if (limited && access === "adminOnly") return json(403, refusal, "application/problem+json");
    if (url.pathname === "/api/v1/settings/panel-address" && method === "GET") {
      if (s.read === "origin") return json(403, { type: "about:blank", title: "Forbidden", status: 403, detail: "Origin not allowed", error: "origin_not_allowed", authenticated: false }, "application/problem+json");
      if (s.read === "fail") return json(503, { $schema: "http://127.0.0.1:8080/ErrorModel.json", title: "Service Unavailable", status: 503, detail: "This panel was started without the details of how it is reached, so they cannot be shown. Restart Sifruno; if it keeps happening, check the Sifruno service log." }, "application/problem+json");
      return json(200, s.answer);
    }
    if (url.pathname === "/api/v1/alerts" && method === "GET") return json(200, { $schema: "http://127.0.0.1:8080/Alerts.json", enabled: false, webhook_set: false, webhook_host: "", findings: [], checked_at: "2026-12-12T08:55:00Z", last_delivery: null, revision: 0 });
    if (url.pathname === "/api/v1/host-contact" && method === "GET") return json(200, { name: "", email: "", phone: "", url: "", revision: 0 });
    if (url.pathname === "/api/v1/budget") return json(200, budget);
    if (url.pathname === "/api/v1/websites/sites") return json(200, { sites: [] });
    if (url.pathname === "/api/v1/websites/jobs" && method === "GET") return json(200, { jobs: [] });
    return json(404, { type: "about:blank", title: "Not Found", status: 404, detail: "", error: "not_found" }, "application/problem+json");
  };
}

// ---- Checks -----------------------------------------------------------------------

let pass = 0, fail = 0;
const check = (name, ok, detail = "") => { if (ok) pass += 1; else fail += 1; console.log(`${ok ? "PASS" : "FAIL"}  ${name}${detail ? `  [${detail}]` : ""}`); };
const errors = [];
const browser = await chromium.launch();
const host = `panel.example.test:${new URL(origin).port || "80"}`;
const base = `http://${host}`;

async function open(s, width, path, marker, rtl = false) {
  const phone = width < 768;
  const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone });
  const page = await context.newPage();
  await page.clock.setFixedTime(now);
  page.on("pageerror", (e) => errors.push(`${s.name} ${width}: pageerror: ${e.message}`));
  page.on("console", (m) => { if (m.type() === "error" && !/\b(401|403|404|503)\b/.test(m.text())) errors.push(`${s.name} ${width}: console: ${m.text()}`); });
  const api = answer(s);
  await context.route(`${base}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith("/api/")) return api(route);
    const response = await route.fetch({ url: `${origin}${url.pathname}${url.search}` });
    return route.fulfill({ response });
  });
  await page.goto(`${base}${path}`);
  await page.locator("#page-title").waitFor({ timeout: 15000 });
  if (marker) await page.getByTestId(marker).first().waitFor({ timeout: 15000 });
  if (rtl) await page.evaluate(() => { document.documentElement.dir = "rtl"; });
  await page.evaluate(() => document.fonts.ready);
  return { context, page };
}

const noOverflow = (page) => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1);
const settled = (page) => page.waitForFunction(() => document.getAnimations().every((a) => a.playState !== "running"), undefined, { timeout: 5000 }).catch(() => {});
const outside = (page, selector) => page.evaluate((sel) => {
  const box = document.querySelector(sel);
  if (!box) return undefined;
  const b = box.getBoundingClientRect();
  const out = [];
  for (const el of box.querySelectorAll("*")) {
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    // A scrolling <pre> may hold a wider line; the <pre> itself is checked.
    if (el.closest("pre") && el.tagName !== "PRE") continue;
    if (r.right > b.right + 1 || r.left < b.left - 1) out.push(`${el.tagName.toLowerCase()}${el.dataset.testid ? `[${el.dataset.testid}]` : ""} ${Math.round(r.left)}..${Math.round(r.right)} of ${Math.round(b.left)}..${Math.round(b.right)}`);
  }
  return out.slice(0, 4);
}, selector);
const inside = async (page, tag, selector, label) => {
  const out = await outside(page, selector);
  check(`${tag}: nothing sticks out of ${label} sideways`, Array.isArray(out) && out.length === 0, out === undefined ? "not found" : out.join("; "));
};
// The page's footer bar is fixed to the bottom of the window: make the
// window as tall as the page first, so it does not cover the section.
const shotSection = async (page, name) => {
  const size = page.viewportSize();
  const height = await page.evaluate(() => document.documentElement.scrollHeight);
  await page.setViewportSize({ width: size.width, height: Math.max(size.height, height + 200) });
  await settled(page);
  await page.getByTestId("panel-address").screenshot({ path: join(outDir, `${name}.png`) });
  await page.setViewportSize(size);
};
const text = async (page, id) => ((await page.getByTestId(id).first().textContent()) ?? "").replace(/\s+/g, " ").trim();
const sectionText = (page) => text(page, "panel-address");
// Nothing that looks like key material or a key's file in the section.
const leaksKey = (t) => /PRIVATE|BEGIN |\.pem|tls-key=|\/var\/lib|key_path/.test(t);

// ---- A: each kind, as an admin, wide and narrow, and right to left ----------------

const ipWords = "Sifruno asks Let's Encrypt only for host names, so an IP address keeps the self-signed certificate.";
const retryRule = "After a try that gets no certificate, the panel asks again 6 hours later, or a week later when it could not save the certificate it got.";
const asks = "The panel asks within a few minutes of starting, unless it asked shortly before.";
// problems: [tone, words...] for each, in the order shown.
const expect = {
  "le-in-place": {
    kind: "lets_encrypt", tone: "success", title: "Let's Encrypt certificate", status: "In place",
    has: ["Browsers trust it. It covers panel.example.com.", "The panel renews it by itself from", "30 days before it ends.", "www.panel.example.com is not on it yet", "At 203.0.113.9 the panel shows its self-signed certificate", ipWords, "The self-signed certificate ends on"],
    problems: [], whyNot: null, reach: "https", addresses: 3,
  },
  "le-pending": {
    kind: "self_signed", tone: "warning", title: "Self-signed certificate, until Let's Encrypt's arrives", status: "Waiting for Let's Encrypt",
    has: ["The panel has asked Let's Encrypt for a certificate for panel.example.com and www.panel.example.com, and has none yet.", asks, retryRule],
    problems: [["warning", "Let's Encrypt gave the panel no certificate", "Let's Encrypt could not find panel.example.com in DNS.", "This was the panel's request at", "Add an A record for panel.example.com", "The panel asks again 6 hours after that try.", "shows each try since"]], whyNot: null, reach: "https", addresses: 3,
  },
  "le-expired": {
    kind: "self_signed", tone: "danger", title: "Self-signed certificate, since Let's Encrypt's ended", status: "Let's Encrypt's has ended",
    has: ["Browsers warn about it: compare its fingerprint"],
    problems: [["danger", "The panel's Let's Encrypt certificate has ended", "without being renewed, so browsers get the panel's self-signed certificate and warn.", "journalctl -u sifruno", "Fix what the latest one names.", retryRule]], whyNot: null, reach: "https", addresses: 3,
  },
  operator: {
    kind: "operator", tone: "success", title: "Your own certificate", status: "In place",
    has: ["The panel shows the certificate file it was started with (--tls-cert and --tls-key).", "Sifruno does not renew it: put a renewed certificate in the same files before then, and restart the panel."],
    problems: [], whyNot: null, reach: "https", addresses: 3,
    notes: ["The installer does not take a certificate file, and a run rewrites the panel's service file.", "If the panel was started with --tls-cert and --tls-key from that file", "such as a systemd drop-in, that file still applies after the run", "sudo systemctl restart sifruno"],
  },
  "self-signed": {
    kind: "self_signed", tone: "warning", title: "Self-signed certificate", status: "Browsers warn",
    has: ["Browsers warn about it: compare its fingerprint, under Technical details", "the panel makes a new one when it starts on or after"],
    problems: [], whyNot: ["Why not Let's Encrypt", "None of the panel's names is a public domain name.", "Sifruno asks Let's Encrypt only for host names in public DNS, so an IP address or a name such as panel.test keeps the self-signed certificate.", "run the installer again"], reach: "https", addresses: 1,
  },
  "self-signed-no-email": {
    kind: "self_signed", tone: "warning", title: "Self-signed certificate", status: "Browsers warn",
    has: ["Browsers warn about it"], problems: [], whyNot: ["Why not Let's Encrypt", "without a contact address for Let's Encrypt (--acme-email)"], reach: "https", addresses: 3, dev: true,
  },
  loopback: { reach: "loopback" },
  "le-other-names": {
    kind: "self_signed", tone: "warning", title: "Self-signed certificate, until Let's Encrypt's arrives", status: "Waiting for Let's Encrypt",
    has: ["The panel has asked Let's Encrypt for a certificate for panel.example.com and www.panel.example.com, and has none for panel.example.com yet.", "the self-signed certificate it shows there", "The Let's Encrypt certificate it has is for old.example.com and www.panel.example.com, from before its names changed.", "It still shows that one at www.panel.example.com, until", "and does not renew it.", asks],
    problems: [["warning", "Let's Encrypt gave the panel no certificate", "Let's Encrypt could not check panel.example.com over http on port 80 of this server.", "The panel asks again 6 hours after that try."]], whyNot: null, reach: "https", addresses: 3,
    technical: [`Let's Encrypt certificate for old.example.com, www.panel.example.com: SHA-256 ${leFP}`],
  },
  "le-in-window-too-soon": {
    kind: "lets_encrypt", tone: "warning", title: "Let's Encrypt certificate", status: "In place",
    has: ["Browsers trust it. It covers panel.example.com.", "The panel renews it by itself from"],
    problems: [["warning", "The panel's certificate was not renewed on time", "The panel should have renewed it from", "it did not ask Let's Encrypt for panel.example.com: it had asked less than an hour before (or less than a week before, after a certificate it could not save), and it does not ask again that soon.", "How that earlier try went is in the panel's log, not on this page.", "shows each try and why it failed", "when browsers start to warn", retryRule]], whyNot: null, reach: "https", addresses: 3,
  },
  "le-pending-self-ended": {
    kind: "self_signed", tone: "danger", title: "Self-signed certificate, until Let's Encrypt's arrives", status: "Waiting for Let's Encrypt",
    has: ["and has none yet.", "The self-signed certificate ended on"],
    problems: [["danger", "The panel's self-signed certificate has ended", "and the panel makes a new one only when it starts.", "On the server, run sudo systemctl restart sifruno."], ["warning", "Let's Encrypt gave the panel no certificate", "Let's Encrypt could not check panel.example.com over http on port 80 of this server."]], whyNot: null, reach: "https", addresses: 3,
  },
  "le-in-place-self-ended": {
    kind: "lets_encrypt", tone: "danger", title: "Let's Encrypt certificate", status: "In place",
    has: ["Browsers trust it. It covers panel.example.com.", ipWords, "The self-signed certificate ended on"],
    problems: [["danger", "The panel's self-signed certificate has ended", "It is what the panel shows at www.panel.example.com and 203.0.113.9.", "On the server, run sudo systemctl restart sifruno."]], whyNot: null, reach: "https", addresses: 3,
  },
};

for (const [kind, want] of Object.entries(expect)) {
  for (const [width, rtl] of [[1440, false], [390, false], [390, true]]) {
    const tag = `${kind} ${width}${rtl ? " rtl" : ""}`;
    const s = scenario(`${kind}-${width}${rtl ? "-rtl" : ""}`, { answer: kinds[kind] });
    const { context, page } = await open(s, width, "/settings", "panel-address-change", rtl);
    const all = await sectionText(page);
    if (!rtl) {
      const headings = await page.locator("h2").allTextContents();
      check(`${tag}: Settings has the heading "Panel address" after "Alerts"`, headings.indexOf("Panel address") === headings.indexOf("Alerts") + 1, headings.join(" | "));
      check(`${tag}: the section was read once, with GET`, s.reads === 1 && s.sent.length === 0, `${s.reads} reads, ${s.sent.length} changes`);
      const reach = page.getByTestId("panel-address-reach");
      check(`${tag}: "Where it answers" is the ${want.reach} kind`, (await reach.getAttribute("data-kind")) === want.reach);
      if (want.reach === "https") {
        const addresses = await page.locator("[data-testid=panel-address-addresses] li").allTextContents();
        check(`${tag}: it lists the ${want.addresses} https:// address(es)`, addresses.length === want.addresses && addresses.every((a) => a.startsWith("https://") && a.endsWith(":8443")), addresses.join(" | "));
        check(`${tag}: it names the address on the server itself`, (await text(page, "panel-address-reach")).includes("On the server itself it also answers at http://127.0.0.1:8080."));
        const cert = page.getByTestId("panel-address-certificate");
        check(`${tag}: the certificate is the ${want.kind} kind, tone ${want.tone}`, (await cert.getAttribute("data-kind")) === want.kind && (await cert.getAttribute("data-tone")) === want.tone, `${await cert.getAttribute("data-kind")} ${await cert.getAttribute("data-tone")}`);
        check(`${tag}: its title is "${want.title}"`, (await text(page, "panel-address-certificate-title")) === want.title, await text(page, "panel-address-certificate-title"));
        const light = await page.locator("[data-testid=panel-address-certificate] [data-slot=status-light]").first();
        check(`${tag}: its status reads "${want.status}"`, ((await light.textContent()) ?? "").trim() === want.status && (await light.getAttribute("data-tone")) === want.tone, (await light.textContent()) ?? "");
        const lines = await text(page, "panel-address-certificate-lines");
        for (const words of want.has) check(`${tag}: it says "${words.slice(0, 60)}"`, lines.includes(words), lines.slice(0, 300));
        check(`${tag}: it gives an end date`, /ends on /.test(lines) || /It ended on /.test(all), lines.slice(0, 200));
        const shown = await page.getByTestId("panel-address-certificate-problem").evaluateAll((els) => els.map((el) => ({ tone: el.dataset.tone, role: el.getAttribute("role"), text: (el.textContent ?? "").replace(/\s+/g, " ").trim() })));
        check(`${tag}: ${want.problems.length} certificate problem(s) shown, in order ${want.problems.map((p) => p[0]).join(", ") || "none"}`, shown.length === want.problems.length && shown.every((p, i) => p.tone === want.problems[i][0]), shown.map((p) => `${p.tone}: ${p.text.slice(0, 60)}`).join(" | "));
        for (const [i, [tone, ...words]] of want.problems.entries()) {
          const p = shown[i] ?? { text: "", role: "missing" };
          for (const w of words) check(`${tag}: problem ${i + 1} (${tone}) says "${w.slice(0, 60)}"`, p.text.includes(w), p.text.slice(0, 400));
          check(`${tag}: problem ${i + 1} has "Next step:"`, p.text.includes("Next step:"));
          check(`${tag}: problem ${i + 1} has role ${tone === "danger" ? "alert" : "none"}, never status`, p.role === (tone === "danger" ? "alert" : null), String(p.role));
        }
        if (want.status === "In place") check(`${tag}: "In place" only where Let's Encrypt's or the admin's own certificate is served at the first name`, kinds[kind].https.serves !== "self_signed");
        const whyNot = page.getByTestId("panel-address-why-not");
        if (want.whyNot) {
          const w = await text(page, "panel-address-why-not");
          for (const words of want.whyNot) check(`${tag}: "Why not Let's Encrypt" says "${words.slice(0, 60)}"`, w.includes(words), w);
        } else {
          check(`${tag}: no "Why not Let's Encrypt" is shown`, (await whyNot.count()) === 0);
        }
      } else {
        const loop = await text(page, "panel-address-loopback");
        check(`${tag}: it says the panel answers on this server only`, loop.includes("The panel answers on this server only") && loop.includes("http://127.0.0.1:8080"), loop.slice(0, 200));
        check(`${tag}: it gives the SSH tunnel to open it from outside, as YOUR-USER@SERVER`, (await text(page, "panel-address-tunnel")).includes("ssh -L 8080:127.0.0.1:8080 YOUR-USER@SERVER"));
        check(`${tag}: it says what to put in place of YOUR-USER and SERVER`, loop.includes("putting the user you sign in to the server with in place of YOUR-USER and your server's address in place of SERVER"), loop.slice(0, 300));
        check(`${tag}: there is no certificate part`, (await page.getByTestId("panel-address-certificate").count()) === 0);
      }
      // How to change the names: the installer's real command.
      const command = await text(page, want.dev ? "panel-address-command-1" : "panel-address-command-2");
      const names = want.reach === "loopback" ? "PANEL-NAME" : kinds[kind].https.names.join(",");
      const shape = want.dev ? `sudo --preserve-env=SSH_CONNECTION ./install.sh --panel-host ${names} --acme-email YOUR-ADDRESS` : `sudo --preserve-env=SSH_CONNECTION bash get.sh --version v0.2.0 -- --panel-host ${names} --acme-email YOUR-ADDRESS`;
      check(`${tag}: the change command is the installer's: ${shape.slice(0, 50)}…`, command.startsWith(shape), command);
      if (!want.dev) check(`${tag}: the download step is get.hostlelo.com's`, (await text(page, "panel-address-command-1")).startsWith("curl -fsSL -o get.sh https://get.hostlelo.com"));
      const change = await text(page, "panel-address-change");
      check(`${tag}: it says this page cannot change them`, change.includes("The panel's names and its certificate are set when Sifruno is installed, and this page cannot change them."));
      check(`${tag}: it points at the recorded options`, change.includes("sudo cat /etc/sifruno/install-options"));
      check(`${tag}: a note explains --preserve-env=SSH_CONNECTION`, change.includes("The command keeps the SSH connection's details under sudo (--preserve-env=SSH_CONNECTION) for the installer's check that you can still sign in."));
      for (const words of want.notes ?? []) check(`${tag}: a note says "${words}"`, change.includes(words));
      if (!want.notes) check(`${tag}: no note about --tls-cert when the panel has no file of its own`, !change.includes("--tls-cert"));
      // Technical details: closed, then the fingerprint when opened.
      const details = page.locator("[data-testid=panel-address] > details");
      check(`${tag}: Technical details are closed until asked for`, (await details.count()) === 1 && !(await details.getAttribute("open")));
      await details.locator("summary").click();
      const tech = await text(page, "panel-address-technical");
      if (want.reach === "https") check(`${tag}: Technical details hold the SHA-256 fingerprint`, tech.includes(`SHA-256 ${kind.startsWith("le-in") ? leFP : selfFP}`) && tech.includes("HTTPS listener: 0.0.0.0:8443"), tech);
      else check(`${tag}: Technical details say there is no HTTPS listener`, tech.includes("No HTTPS listener (--https-listen is not set)"), tech);
      for (const words of want.technical ?? []) check(`${tag}: Technical details say "${words.slice(0, 60)}"`, tech.includes(words), tech);
      check(`${tag}: the fingerprint is shown only under Technical details`, !(await text(page, "panel-address-certificate").catch(() => "")).includes(selfFP.slice(0, 20)));
      check(`${tag}: nothing in the section looks like key material or a key's file`, !leaksKey(await sectionText(page)));
      check(`${tag}: no "undefined" or "NaN" in the section`, !/undefined|NaN|Invalid Date|Unknown time/.test(await sectionText(page)));
      check(`${tag}: none of the old words (IP issuance, root@SERVER, "within 12 hours", "every 6 hours", "nothing needs changing")`, !/does not issue certificates for IP|root@SERVER|within 12 hours|every 6 hours|nothing needs changing/i.test(await sectionText(page)));
    } else {
      // Right to left: the commands and addresses stay left to right.
      const dirs = await page.evaluate(() => [...document.querySelectorAll("[data-testid=panel-address] pre, [data-testid=panel-address-addresses] bdi")].map((el) => getComputedStyle(el).direction));
      check(`${tag}: commands and addresses stay left to right`, dirs.length > 0 && dirs.every((d) => d === "ltr"), dirs.join(","));
      const heading = await page.locator("#panel-address-heading").evaluate((el) => { const r = el.getBoundingClientRect(); return { right: r.right, width: innerWidth }; });
      check(`${tag}: the heading sits at the start (right) edge`, heading.width - heading.right < 80, JSON.stringify(heading));
    }
    check(`${tag}: no page overflow`, await noOverflow(page));
    await inside(page, tag, "[data-testid=panel-address]", "the section");
    if (width === 1440 || rtl || ["le-in-place", "le-pending", "loopback", "le-other-names", "le-pending-self-ended"].includes(kind)) await shotSection(page, `panel-address-${kind}-${width}${rtl ? "-rtl" : ""}`);
    await context.close();
  }
}

// ---- B: the read fails ------------------------------------------------------------------

{
  const tag = "read fails 1440";
  const s = scenario("fail", { read: "fail" });
  const { context, page } = await open(s, 1440, "/settings", "panel-address-problem");
  // innerText leaves out a closed <details>: what the admin sees first.
  const seen = (await page.getByTestId("panel-address-problem").innerText()).replace(/\s+/g, " ").trim();
  check(`${tag}: what happened: "The panel's address could not be loaded"`, seen.includes("The panel's address could not be loaded"), seen);
  check(`${tag}: why, in the panel's words`, seen.includes("The panel was started without the details of how it is reached, so the server cannot show them."), seen);
  check(`${tag}: what to do next, which agrees with why`, seen.includes("Next step:") && seen.includes("On the server, run sudo systemctl restart sifruno. If it keeps happening, read the Sifruno service log: journalctl -u sifruno.") && !seen.includes("Try again in a minute"), seen);
  check(`${tag}: the server's own text is not in why or next`, !seen.includes("Restart Sifruno;"), seen);
  await page.locator("[data-testid=panel-address-problem] details summary").click();
  check(`${tag}: the request and the server's text are under Technical details`, (await text(page, "panel-address-problem")).includes("GET /api/v1/settings/panel-address returned HTTP 503: This panel was started without the details of how it is reached, so they cannot be shown. Restart Sifruno; if it keeps happening, check the Sifruno service log."));
  await page.getByTestId("panel-address-problem").screenshot({ path: join(outDir, "panel-address-read-fails-1440.png") });
  check(`${tag}: "Try again" reads again`, await (async () => { s.read = "ok"; await page.getByTestId("panel-address-problem").getByRole("button", { name: "Try again" }).click(); await page.getByTestId("panel-address-change").waitFor({ timeout: 10000 }); return s.reads === 2; })(), String(s.reads));
  await shotSection(page, "panel-address-after-retry-1440");
  await context.close();
}

{
  const tag = "another origin 1440";
  const s = scenario("origin", { read: "origin" });
  const { context, page } = await open(s, 1440, "/settings", "panel-address-problem");
  const seen = (await page.getByTestId("panel-address-problem").innerText()).replace(/\s+/g, " ").trim();
  check(`${tag}: why, in the panel's words`, seen.includes("The server refused the request because this page was opened at an address the panel does not take requests from."), seen);
  check(`${tag}: what to do next`, seen.includes("Open the panel at the address you use for it, sign in, and try again."), seen);
  check(`${tag}: the server's "Origin not allowed" is not in why or next`, !seen.includes("Origin not allowed"), seen);
  await page.locator("[data-testid=panel-address-problem] details summary").click();
  check(`${tag}: the request, code and server's text are under Technical details`, (await text(page, "panel-address-problem")).includes("GET /api/v1/settings/panel-address returned HTTP 403 (origin_not_allowed): Origin not allowed"));
  await page.getByTestId("panel-address-problem").screenshot({ path: join(outDir, "panel-address-another-origin-1440.png") });
  await context.close();
}

// ---- C: the menu's Settings entry leads there ------------------------------------------

for (const width of [1440, 390]) {
  const tag = `menu ${width}`;
  const s = scenario(`menu-${width}`);
  const { context, page } = await open(s, width, "/");
  if (width < 768) await page.getByRole("button", { name: "Menu" }).click();
  const entry = page.getByTestId("nav-budget").first();
  await entry.waitFor({ timeout: 10000 });
  check(`${tag}: the admin's menu has "Settings"`, ((await entry.textContent()) ?? "").includes("Settings"));
  await entry.click();
  await page.getByTestId("panel-address-change").waitFor({ timeout: 15000 });
  check(`${tag}: Settings opens with the Panel address section`, new URL(page.url()).pathname === "/settings" && (await page.locator("#panel-address-heading").textContent()) === "Panel address");
  await page.locator("#panel-address").scrollIntoViewIfNeeded();
  await page.screenshot({ path: join(outDir, `menu-to-settings-${width}.png`) });
  await context.close();
}

// ---- D: a customer, and an admin viewing as a customer ---------------------------------

for (const [who, sessionValue] of [["customer", customerSession], ["viewing as", viewingSession]]) {
  for (const width of [1440, 390]) {
    const tag = `${who} ${width}`;
    const s = scenario(`${who}-${width}`, { who: sessionValue });
    const { context, page } = await open(s, width, "/");
    await page.waitForTimeout(800);
    if (width < 768) await page.getByRole("button", { name: "Menu" }).click().catch(() => {});
    await page.waitForTimeout(400);
    const settingsEntries = await page.getByTestId("nav-budget").count();
    if (who === "customer") check(`${tag}: the customer's menu has no Settings entry`, settingsEntries === 0, String(settingsEntries));
    const navText = await page.locator("nav, [data-sidebar=sidebar]").allTextContents();
    check(`${tag}: no menu names "Panel address"`, !navText.join(" ").includes("Panel address"));
    await page.goto(`${base}/settings`);
    await page.locator("#page-title").waitFor({ timeout: 15000 });
    await page.waitForTimeout(1500);
    check(`${tag}: /settings shows no Panel address section`, (await page.getByTestId("panel-address").count()) === 0);
    check(`${tag}: the page never asked for the panel's address`, s.reads === 0, String(s.reads));
    check(`${tag}: nothing was sent`, s.sent.length === 0);
    check(`${tag}: no page overflow`, await noOverflow(page));
    await page.screenshot({ path: join(outDir, `${who.replace(" ", "-")}-settings-${width}.png`), fullPage: true });
    await context.close();
  }
}

// ---- E: Ctrl+K, as it stands ----------------------------------------------------------

{
  const tag = "ctrl+k 1440";
  const s = scenario("palette");
  const { context, page } = await open(s, 1440, "/settings", "panel-address-change");
  await page.keyboard.press("Control+k");
  await page.keyboard.type("panel address");
  await page.waitForTimeout(600);
  const dialog = await page.getByRole("dialog").textContent().catch(() => "");
  // Recorded, not asserted: the section is not in shell/tools.ts's list
  // (not owned by this unit), so Ctrl+K does not name it.
  console.log(`NOTE  ${tag}: Ctrl+K "panel address" shows: ${(dialog ?? "").replace(/\s+/g, " ").trim().slice(0, 200)}`);
  await page.screenshot({ path: join(outDir, "ctrl-k-panel-address-1440.png") });
  await context.close();
}

await browser.close();
for (const e of errors) console.log(`ERROR ${e}`);
console.log(`\n${pass} PASS, ${fail} FAIL, ${errors.length} page errors`);
process.exit(fail || errors.length ? 1 : 0);
