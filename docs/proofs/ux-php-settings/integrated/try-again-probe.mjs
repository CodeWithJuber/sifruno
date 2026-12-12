// Which sections show a "Try again" button when the stand-in answers 404 to the PHP settings read?
import { createRequire } from "node:module";
const { chromium } = createRequire(import.meta.url)("playwright");
const [origin] = process.argv.slice(2);
const id = "a".repeat(32), domain = "bakery.example.com", gib = 1024 ** 3, now = new Date();
const site = { account_id: id, username: "bakery", domain, kind: "wordpress", state: "active", https: { on: true, not_after: new Date(now.getTime() + 864e5 * 70).toISOString() }, always_https: true, php_version: "8.3", wordpress_version: "6.9", url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, created_at: now.toISOString(), revision: 3, site_folder_changed: false, limits: { processes: 100, memory_mib: 1024, cpu_percent: 100 }, usage: { disk_used_bytes: gib, disk_limit_bytes: 5 * gib, traffic_month: now.toISOString().slice(0, 7), traffic_bytes: 0, traffic_complete: true }, aliases: [], redirect_count: 0, php_versions: ["8.3"], php_installable: [], redirects: [] };
const browser = await chromium.launch();
const page = await (await browser.newContext({ viewport: { width: 1440, height: 900 } })).newPage();
await page.route((u) => u.pathname.startsWith("/api/"), (route) => {
  const p = new URL(route.request().url()).pathname;
  const j = (s, b) => route.fulfill({ status: s, contentType: s < 300 ? "application/json" : "application/problem+json", body: JSON.stringify(b) });
  if (p === "/api/v1/session/setup") return j(200, { admin_required: false });
  if (p === "/api/v1/session") return j(200, { authenticated: true, csrf_token: "c".repeat(43), expires_at: new Date(now.getTime() + 36e5).toISOString(), username: "admin", role: "admin" });
  if (p === "/api/v1/websites/sites") return j(200, { sites: [site] });
  if (p === `/api/v1/websites/sites/${id}`) return j(200, site);
  return j(404, { title: "Not Found", status: 404, detail: "" });
});
await page.goto(`${origin}/websites/sites/${id}/settings`);
await page.waitForLoadState("networkidle").catch(() => {});
await page.waitForTimeout(1000);
const where = await page.getByRole("button", { name: "Try again" }).evaluateAll((els) => els.map((e) => e.closest("[data-testid]")?.closest("section")?.getAttribute("data-testid") ?? e.closest("[data-testid]")?.getAttribute("data-testid")));
console.log(`Try again buttons before opening Limits: ${where.length} in ${JSON.stringify(where)}`);
const phpText = (await page.locator('[data-testid="php-settings"]').first().innerText().catch(() => "")).replace(/\s+/g, " ").slice(0, 300);
console.log(`PHP settings section says: ${phpText}`);
await browser.close();
