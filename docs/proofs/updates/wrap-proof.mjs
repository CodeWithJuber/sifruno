// The Updates page's failed update at 390 and 1440 px with Technical details
// open: the alert and its technical text stay inside the screen. Stand-in
// API answers only (no panel server, no broker); the log text is synthetic.
//   node wrap-proof.mjs <origin> <out-dir>
import { createRequire } from "node:module";
import { mkdirSync } from "node:fs";
const { chromium } = createRequire(import.meta.url)("playwright");
const [origin, out] = process.argv.slice(2);
mkdirSync(out, { recursive: true });
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-09T22:00:00Z", username: "admin", role: "admin" };
const log = [
  "Asking GitHub for release v1.4.0",
  "ok: running as root on AlmaLinux 9.6 (Sage Margay), x86_64",
  "Downloading sifruno-v1.4.0-linux-amd64.tar.gz",
  "",
  "get.sh: The downloaded tarball does not match its SHA-256, so get.sh stopped before unpacking it.",
  "  Technical details: expected 3f1c...e2a9, got 9b0d...41c7, from https://github.com/CodeWithJuber/sifruno/releases/download/v1.4.0/sifruno-v1.4.0-linux-amd64.tar.gz",
].join("\n");
const report = {
  installed: { version: "v1.3.0", release: true },
  latest: { state: "found", tag: "v1.4.0", published_at: "2026-12-09T00:00:00Z", notes_url: "https://github.com/CodeWithJuber/sifruno/releases/tag/v1.4.0", installable: true, checked_at: "2026-12-09T09:59:56Z" },
  update_available: true, can_update: true,
  run: { state: "failed", tag: "v1.4.0", started_at: "2026-12-09T09:58:00Z", finished_at: "2026-12-09T09:59:00Z", exit_status: 1, log },
};
let pass = 0, fail = 0;
const check = (n, ok, d = "") => { ok ? pass++ : fail++; console.log(`${ok ? "PASS" : "FAIL"}  ${n}${d ? `  [${d}]` : ""}`); };
const browser = await chromium.launch();
for (const width of [390, 1440]) {
  const phone = width < 768;
  const ctx = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, deviceScaleFactor: 2, isMobile: phone, hasTouch: phone });
  const page = await ctx.newPage();
  await page.clock.setFixedTime(new Date("2026-12-09T10:00:00Z"));
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await ctx.route("**/api/**", (route) => {
    const p = new URL(route.request().url()).pathname;
    const json = (s, b) => route.fulfill({ status: s, contentType: "application/json", body: JSON.stringify(b) });
    if (p === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (p === "/api/v1/session") return json(200, session);
    if (p === "/api/v1/updates") return json(200, report);
    if (p === "/api/v1/websites/sites") return json(200, { sites: [] });
    return route.fulfill({ status: 404, contentType: "application/problem+json", body: JSON.stringify({ type: "about:blank", title: "Not Found", status: 404, detail: "", error: "not_found" }) });
  });
  await page.goto(`${origin}/updates`);
  const alert = page.getByTestId("update-failed");
  await alert.waitFor();
  await alert.locator("details > summary").click();
  await page.waitForTimeout(200);
  const m = await page.evaluate(() => {
    const a = document.querySelector('[data-testid="update-failed"]').getBoundingClientRect();
    const t = document.querySelector('[data-testid="update-failed"] details > div').getBoundingClientRect();
    return { sw: document.documentElement.scrollWidth, iw: innerWidth, aRight: a.right, tRight: t.right };
  });
  check(`${width}: no sideways scrolling with Technical details open`, m.sw <= m.iw + 1, `scrollWidth ${m.sw}, innerWidth ${m.iw}`);
  check(`${width}: the alert ends inside the screen`, m.aRight <= m.iw + 1, `alert right ${Math.round(m.aRight)}`);
  check(`${width}: the technical text ends inside the alert`, m.tRight <= m.aRight + 1, `text right ${Math.round(m.tRight)}`);
  check(`${width}: no page errors`, errors.length === 0, errors.join(" | "));
  await page.screenshot({ path: `${out}/failed-details-open-${width}.png`, fullPage: true });
  await ctx.close();
}
await browser.close();
console.log(`\n${pass} PASS, ${fail} FAIL`);
process.exit(fail ? 1 : 0);
