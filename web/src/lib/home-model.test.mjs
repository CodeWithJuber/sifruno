// The shell's behaviour behind its screens: Home's strip, attention list and
// primary action (shell/home-model.ts), the Server pages' words for their
// readings (shell/server-model.ts), Ctrl+K's lists (shell/palette.ts) and the
// sidebar (shell/pages.ts). Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const getStartedURL = moduleURL(read("./get-started.ts"));
const formatURL = moduleURL(read("./format.ts"));
const home = await import(moduleURL(read("../shell/home-model.ts").replace('"../lib/get-started"', JSON.stringify(getStartedURL)).replace('"../lib/format"', JSON.stringify(formatURL))));
const server = await import(moduleURL(read("../shell/server-model.ts")));
const palette = await import(moduleURL(read("../shell/palette.ts")));
// pages.ts takes its icons from lucide-react, which a data: module cannot load.
const pages = await import(moduleURL(read("../shell/pages.ts").replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`)));

const id = (n) => n.toString(16).padStart(32, "0");
const now = new Date("2026-12-01T12:00:00Z");
const site = (n, change = {}) => ({
  account_id: id(n), username: `site${n}`, domain: `site${n}.example.com`, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-01T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "", admin_url: "", created_at: "2026-11-27T00:00:00Z", revision: 1, site_folder_changed: false, aliases: [], redirect_count: 0, ...change,
});
const storage = (change = {}) => ({ ready: true, public_key: "", configured: true, target: null, password_saved: true, nightly_at: "02:30", timezone: "UTC",
  last_drill: { account_id: id(1), domain: "site1.example.com", passed: true, checked_at: "2026-11-30T02:40:00Z", files: 10, message: "" }, last_prune: null, ...change });
const job = (n, change = {}) => ({ id: id(100 + n), kind: "wordpress", domain: `site${n}.example.com`, username: "", php_version: "", state: "succeeded", steps: [],
  error: null, result: null, actor: "", created_at: `2026-11-2${n}T00:00:00Z`, updated_at: `2026-11-2${n}T00:10:00Z`, migration: null, ...change });
const disk = (n, used) => ({ available: true, reason: "", id: `disk-${n}`, label: "", total_bytes: 100 * 2 ** 30, used_bytes: used * 2 ** 30, free_bytes: (100 - used) * 2 ** 30, used_percent: used });
const report = (...disks) => ({ storage: { available: true, reason: "", total_bytes: 0, used_bytes: 0, free_bytes: 0, used_percent: 0, disks } });
const ok = (data) => ({ data });
const ready = {
  address: ok({ available: true, address: "https://panel.example.com:8443" }),
  websites: ok([site(1), site(2)]),
  jobs: ok([job(1), job(2)]),
  backups: ok(storage()),
  customers: ok({ items: [{ username: "bakery", websites: [id(1)], disabled: false, setup: "done", setup_expires_at: null, created_at: "" }], capacity: 50 }),
  origin: "https://panel.example.com:8443",
  server: report(disk(1, 40)),
  now,
};

test("a healthy server: a quiet strip, nothing to attend to, New website first", () => {
  const m = home.homeModel(ready);
  assert.deepEqual(m.strip.map((f) => [f.id, f.value, f.tone]), [["websites", "2/2", "success"], ["certificates", "2/2", "success"], ["backups", "Nightly", "success"], ["disk", "40%", "success"]]);
  assert.match(m.strip[1].detail, /^Next ends/);
  assert.match(m.strip[2].detail, /^At .+ · restore test passed/);
  // The server's "02:30" shows on the reader's clock, wherever the server is.
  const clock = (iso) => new Intl.DateTimeFormat(undefined, { timeStyle: "short" }).format(new Date(iso));
  assert.equal(home.nightlyTime("02:30", "UTC", now), clock("2026-12-01T02:30:00Z"));
  assert.equal(home.nightlyTime("02:30", "Asia/Dubai", now), clock("2026-11-30T22:30:00Z"));
  assert.equal(home.nightlyTime("bad", "UTC", now), "bad");
  assert.deepEqual(m.attention, []);
  assert.equal(m.setup.complete, true);
  assert.deepEqual(m.primary, { label: "New website", to: "/websites/new", source: "default" });
  assert.equal(m.sites.rows.length, 2);
  assert.deepEqual(m.sites.rows[0].state, { tone: "success", word: "Running" });
});

test("a failed job, a full disk and an expired certificate lead, worst first", () => {
  const m = home.homeModel({ ...ready,
    websites: ok([site(1), site(2, { https: { on: true, not_after: "2026-11-20T00:00:00Z" } })]),
    jobs: ok([job(3, { state: "failed", error: { step: "wordpress", what: "WordPress was not downloaded", why: "", next: "", technical: "" } })]),
    server: report(disk(1, 40), disk(2, 88)) });
  assert.deepEqual(m.attention.map((a) => [a.tone, a.title]), [
    ["danger", "Creating site3.example.com failed"], ["danger", "site2.example.com: certificate expired"], ["warning", "Disk 2 is 88% full"]]);
  assert.equal(m.attention[0].detail, "WordPress was not downloaded");
  const why = home.homeModel({ ...ready, jobs: ok([job(3, { state: "failed", error: { step: "wordpress", what: "WordPress was not installed", why: "wordpress.org did not answer.", next: "", technical: "" } })]) });
  assert.equal(why.attention[0].detail, "wordpress.org did not answer.");
  assert.deepEqual(m.attention[0].action, { label: "See what happened", to: `/websites/jobs/${id(103)}` });
  assert.deepEqual(m.primary, { label: "See what happened", to: `/websites/jobs/${id(103)}`, source: "attention" });
  assert.deepEqual(m.strip.map((f) => f.tone), ["success", "danger", "success", "warning"]);
  assert.equal(m.strip[3].value, "88%");
  // The site with the expired certificate is listed first.
  assert.equal(m.sites.rows[0].domain, "site2.example.com");
});

test("a failure that a later try fixed is not news", () => {
  const jobs = [job(1, { state: "failed", created_at: "2026-11-21T00:00:00Z" }), job(1, { id: id(200), state: "succeeded", created_at: "2026-11-22T00:00:00Z" })];
  assert.deepEqual(home.failedJobs(jobs), []);
  const move = job(4, { kind: "migration", state: "failed" });
  const m = home.homeModel({ ...ready, jobs: ok([move]) });
  assert.equal(m.attention[0].title, "The move of site4.example.com stopped");
  assert.equal(m.attention[0].action.to, `/websites/move/${move.id}`);
});

test("every problem is in Needs attention, also when Get started covers it", () => {
  const fresh = { ...ready, backups: ok(storage({ configured: false, last_drill: null })), websites: ok([site(1, { https: { on: false, not_after: "" } })]) };
  const m = home.homeModel(fresh);
  assert.equal(m.setup.shown, true);
  assert.deepEqual(m.attention.map((a) => [a.id, a.tone]), [["backups-off", "danger"], ["no-certificate", "warning"]]);
  assert.deepEqual(m.strip.map((f) => [f.id, f.value, f.tone]).slice(1, 3), [["certificates", "0/1", "warning"], ["backups", "Off", "danger"]]);
  assert.deepEqual(m.primary, { label: "Set up backups", to: "/server/backups", source: "attention" });
  // With nothing wrong, the next setup step is the primary action.
  const setup = home.homeModel({ ...ready, customers: ok({ items: [], capacity: 50 }) });
  assert.deepEqual(setup.attention, []);
  assert.equal(setup.primary.source, "setup");
  // Hidden by the admin: only once complete, so here it still shows.
  assert.equal(home.homeModel({ ...fresh, setupHidden: true }).setup.shown, true);
  assert.equal(home.homeModel({ ...ready, setupHidden: true }).setup.shown, false);
  // A failed restore test undoes a step, so Get started comes back, and the failure is attention.
  const failedDrill = home.homeModel({ ...ready, setupHidden: true, backups: ok(storage({ last_drill: { ...storage().last_drill, passed: false } })) });
  assert.equal(failedDrill.setup.shown, true);
  assert.deepEqual(failedDrill.attention.map((a) => a.id), ["drill-failed"]);
});

test("unread sources show as such, not as healthy", () => {
  const m = home.homeModel({ ...ready, websites: { loading: true }, backups: { error: "timed out" }, server: undefined });
  assert.deepEqual(m.strip.map((f) => [f.value, f.detail, f.tone]), [["–", "Reading", "neutral"], ["–", "None yet", "neutral"], ["–", "Could not read", "neutral"], ["–", "Reading", "neutral"]]);
  assert.equal(m.sites.loading, true);
});

test("certificates: renewal missed, expired, none", () => {
  assert.equal(home.certificateOf(site(1), now).state, "valid");
  assert.equal(home.certificateOf(site(1, { https: { on: true, not_after: "2026-12-10T00:00:00Z" } }), now).state, "ending");
  assert.equal(home.certificateOf(site(1, { https: { on: true, not_after: "2026-11-30T00:00:00Z" } }), now).state, "expired");
  assert.equal(home.certificateOf(site(1, { https: { on: false, not_after: "" } }), now).state, "none");
  assert.deepEqual(home.siteState("recovery_required"), { tone: "danger", word: "Needs repair" });
});

test("server readings get a word and a tone", () => {
  assert.deepEqual(server.meter("disk", 89), { tone: "warning", word: "Getting full" });
  assert.deepEqual(server.meter("disk", 97), { tone: "danger", word: "Almost full" });
  assert.deepEqual(server.meter("cpu", 3), { tone: "success", word: "Normal" });
  assert.deepEqual(server.meter("memory", null), { tone: "neutral", word: "Not measured" });
  assert.equal(server.uptimeReading(60).word, "Restarted recently");
  const unit = (name, status = "running") => ({ id: name, name, display_name: name, status, start_type: "automatic" });
  const { hosting, other } = server.splitServices([unit("apt-daily.service", "stopped"), unit("sshd.service"), unit("mariadb.service"), unit("lshttpd.service"), unit("sifruno.service")]);
  assert.deepEqual(hosting.map((h) => h.title), ["Web server", "Databases", "Panel", "SSH"]);
  assert.deepEqual(other.map((o) => o.name), ["apt-daily.service"]);
  assert.equal(server.serviceReading("stopped", true).tone, "danger");
  assert.equal(server.serviceReading("stopped", false).tone, "neutral");
});

test("Ctrl+K: actions, websites by domain and alias, pages with their search words", () => {
  const shown = pages.visiblePages(false, "admin");
  const blog = { account_id: id(1), domain: "blog.example.com", aliases: [{ name: "www.blog.example.com", https: "on" }] };
  const groupsFor = (query, websites = [blog]) => palette.paletteGroups({ pages: shown, parentLabel: (p) => p.parent ? pages.pageById(p.parent).label : undefined,
    admin: true, signedIn: true, theme: "light", websites, services: [{ id: "a", name: "apt-daily.service", display_name: "apt-daily.service" }], query });
  // Websites wait for something typed.
  assert.deepEqual(groupsFor("").map((g) => g.value), ["Actions", "Pages", "Services"]);
  assert.deepEqual(groupsFor("blog").map((g) => g.value), ["Actions", "Websites", "Pages", "Services"]);
  const find = (query) => groupsFor(query).flatMap((g) => g.items).find((c) => c.search.toLowerCase().includes(query));
  for (const [query, to] of [["new website", "/websites/new"], ["move a website", "/websites/move"], ["backup", "/server/backups"], ["blog", `/websites/sites/${id(1)}`],
    ["www.blog", `/websites/sites/${id(1)}`], ["customer login", "/customers"], ["api token", "/security/api-tokens"], ["disk", "/server/storage"], ["settings", "/settings"]]) {
    assert.equal(find(query)?.to, to, query);
  }
  assert.equal(find("sign out").run, "sign-out");
  // A server with 2000 websites lists at most siteLimit of the matches.
  const lots = Array.from({ length: 2000 }, (_, n) => ({ account_id: id(n + 10), domain: `site${n}.example.com` }));
  const sites = groupsFor("example", lots).find((g) => g.value === "Websites").items;
  assert.equal(sites.filter((c) => !c.id.includes("-files") && !c.id.includes("-backups")).length, palette.siteLimit);
  const customer = palette.paletteGroups({ pages: pages.visiblePages(false, "customer"), parentLabel: () => undefined, admin: false, signedIn: true, theme: "dark", websites: [], services: [] });
  assert.deepEqual(customer[0].items.map((c) => c.id), ["theme", "refresh", "sign-out"]);
  // What the palette shows first for what people type, words in any order, plurals too.
  const first = (query) => groupsFor(query).flatMap((g) => g.items).find((c) => palette.paletteMatch(c.search, query))?.to;
  assert.equal(first("disk usage"), "/server/storage");
  assert.equal(first("customer logins"), "/customers");
  assert.equal(first("logins customer"), "/customers");
  assert.equal(first("blog files"), `/websites/sites/${id(1)}/files`);
  assert.equal(palette.paletteMatch("Server › Storage disk space", "zzz"), false);
});

test("the sidebar: eight jobs, the older screens under More, Account at the foot", () => {
  const admin = pages.sidebarMenu(false, "admin");
  assert.deepEqual(admin.main.map((p) => p.label), ["Home", "Websites", "Files", "Customers", "Backups", "Server", "Security", "Settings"]);
  assert.deepEqual(admin.more.map((p) => p.label), ["Activity", "Hosting accounts", "Static sites (old)", "Static site backups (old)"]);
  assert.equal(admin.account?.label, "Account");
  const customer = pages.sidebarMenu(false, "customer");
  assert.deepEqual(customer.main.map((p) => p.label), ["Home", "Websites", "Files"]);
  assert.deepEqual(customer.more, []);
  assert.deepEqual(pages.sidebarMenu(true).main.map((p) => p.label), ["Home", "Panel tour", "Server"]);
  // A page lights its own entry or the nearest one above it.
  assert.equal(pages.menuEntry(pages.pageById("storage")), "server");
  assert.equal(pages.menuEntry(pages.pageById("site-domains")), "websites");
  assert.equal(pages.menuEntry(pages.pageById("api-tokens")), "security");
  assert.equal(pages.menuEntry(pages.pageById("static-files")), "static-sites");
});
