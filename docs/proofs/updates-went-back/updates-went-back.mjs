// The Updates page for an update that went back, one that ended with an error, and one still going on with a silent helper. Stand-in answers.
// usage: node updates-went-back.mjs <web/dist> <out-dir>; SIFRUNO_PROOF_CHROME names another Chromium.
import { createServer } from "node:http";
import { readFileSync, existsSync } from "node:fs";
import { createRequire } from "node:module";
const { chromium } = createRequire(import.meta.url)("playwright");
const [ui, out] = process.argv.slice(2);
const mime = { js: "text/javascript", css: "text/css", html: "text/html", svg: "image/svg+xml", woff2: "font/woff2", png: "image/png" };
const server = createServer((q, r) => { let p = new URL(q.url, "http://x").pathname; if (p === "/" || !existsSync(ui + p) ) p = "/index.html"; r.setHeader("content-type", mime[p.split(".").pop()] ?? "application/octet-stream"); r.end(readFileSync(ui + p)); });
await new Promise((ok) => server.listen(0, "127.0.0.1", ok));
const origin = `http://127.0.0.1:${server.address().port}`;
const now = Date.now(), ago = (min) => new Date(now - min * 60000).toISOString().replace(/\.\d+Z/, "Z");
const latest = { state: "found", tag: "v0.9.11", published_at: ago(300), notes_url: "https://github.com/CodeWithJuber/sifruno/releases/tag/v0.9.11", installable: true, checked_at: ago(1) };
const at = (v, more) => ({ installed: { version: v, release: true }, latest, update_available: v !== "v0.9.11", release_installable: false, can_update: true, run: null, ...more });
const run = (state, more) => ({ state, tag: "v0.9.11", started_at: ago(6), ...more });
const cases = {
  back: [at("v0.9.10", { run: run("failed", { finished_at: ago(2), exit_status: 20, log: "==> Going back to v0.9.10, the release from before this update\nRestored 20270102-031500-000000000. Both services are active.\n" }) }), /v0\.9\.11 did not start, so this server went back to v0\.9\.10/],
  half: [at("v0.9.11", { run: run("failed", { finished_at: ago(2), exit_status: 1, log: "install.sh: The broker did not start.\n" }) }), /v0\.9\.11 stopped before it finished/],
  going: [at("v0.9.11", { run: run("running") }), /The update is not finished yet/],
  none: [at("v0.9.10"), /v0\.9\.11 is ready/],
};
let failed = 0; const check = (n, ok, d = "") => { if (!ok) failed++; console.log(`${ok ? "PASS" : "FAIL"}  ${n}${ok ? "" : ` [${d}]`}`); };
const browser = await chromium.launch(process.env.SIFRUNO_PROOF_CHROME ? { executablePath: process.env.SIFRUNO_PROOF_CHROME, args: ["--no-proxy-server"] } : {});
await Promise.all(Object.entries(cases).flatMap(([name, [report, want]]) => [1280, 390].map(async (width) => {
  const ctx = await browser.newContext({ viewport: { width, height: width < 600 ? 844 : 900 }, deviceScaleFactor: 2, reducedMotion: "reduce" });
  const page = await ctx.newPage(); const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await ctx.route("**/api/**", (route) => {
    const p = new URL(route.request().url()).pathname, json = (s, b) => route.fulfill({ status: s, contentType: "application/json", body: JSON.stringify(b) });
    if (p === "/api/v1/session/setup") return json(200, { admin_required: false });
    if (p === "/api/v1/session") return json(200, { authenticated: true, csrf_token: "c".repeat(43), expires_at: new Date(now + 36e5).toISOString(), username: "admin", role: "admin" });
    if (p === "/api/v1/updates") return json(200, report);
    return json(404, { status: 404, title: "Not Found" });
  });
  await page.goto(`${origin}/updates`); await page.getByTestId("updates-installed").waitFor();
  const text = (await page.getByTestId("updates").innerText()).replace(/\s+/g, " ");
  check(`${name} ${width}: says it`, want.test(text), text.slice(0, 300));
  if (name === "back") check(`${name} ${width}: does not tell how to go back, nor calls the release ready`, !/is ready/.test(text) && !/To go back/.test(text.split("Latest release")[0]) && /Try this update again/.test(text));
  if (name === "going") check(`${name} ${width}: the restart is behind it`, /3 of 4 steps done/.test(text), text.slice(0, 400));
  if (name === "going") check(`${name} ${width}: does not call it installed`, !/is installed/.test(text));
  check(`${name} ${width}: no sideways scroll, no script error`, await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth) && !errors.length, errors.join("|"));
  await page.screenshot({ path: `${out}/${name}-${width}.png`, fullPage: true });
  if (name === "none") { await page.getByTestId("update-now").click(); await page.getByTestId("update-confirm").waitFor(); check(`${name} ${width}: the question names going back by itself`, /goes back to it by itself/.test(await page.getByTestId("update-confirm").innerText())); await page.screenshot({ path: `${out}/confirm-${width}.png` }); }
  await ctx.close();
})));
await browser.close(); server.close(); console.log(`${failed} failed`);
