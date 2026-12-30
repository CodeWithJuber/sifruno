// The shell's behaviour behind its screens: the admin's Home (strip,
// attention list and primary action) and a customer's Home (its websites,
// what needs attention and who can act, usage), both in shell/home-model.ts;
// the Server pages' words for their readings (shell/server-model.ts),
// Ctrl+K's lists (shell/palette.ts) and the sidebar (shell/pages.ts).
// Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const yourHostURL = moduleURL(read("./your-host.ts"));
// get-started.ts takes the installer's step and whether certificates are set up from dns-help.ts.
const dnsURL = moduleURL(read("./dns-help.ts").replace('"./your-host"', JSON.stringify(yourHostURL)));
const getStartedURL = moduleURL(read("./get-started.ts").replace('"./your-host"', JSON.stringify(yourHostURL)).replaceAll('"./dns-help"', JSON.stringify(dnsURL)));
const formatURL = moduleURL(read("./format.ts"));
// The customer's Home takes each tab's label, address and routes from
// site-page.ts, and the words for disk space and limits from the API modules.
const sitesURL = moduleURL(read("./sites-api.ts"));
const websitesURL = moduleURL(read("./websites-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)));
const toolsURL = moduleURL(read("./site-tools-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const backupsURL = moduleURL(read("./site-backups-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const sitePageURL = moduleURL(read("./site-page.ts")
  .replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-tools-api"', JSON.stringify(toolsURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)));
// A customer's Home words a failed backup as website-view.ts does (backupNote).
const viewURL = moduleURL(read("./website-view.ts")
  .replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)).replaceAll('"./site-page"', JSON.stringify(sitePageURL)));
// The admin's Home folds in the server's checks (alerts-api.ts: a finding's words, order and fix).
const alertsURL = moduleURL(read("./alerts-api.ts"));
// A certificate not renewed is said in Domains and SSL's words (dns-help.ts
// renewalNotice), and a website's old or missing backup in the Backups
// page's (backup-status.ts).
const backupStatusURL = moduleURL(read("./backup-status.ts").replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)).replaceAll('"./site-page"', JSON.stringify(sitePageURL)));
const home = await import(moduleURL(read("../shell/home-model.ts").replace('"../lib/get-started"', JSON.stringify(getStartedURL)).replace('"../lib/format"', JSON.stringify(formatURL))
  .replace('"../lib/site-page"', JSON.stringify(sitePageURL)).replace('"../lib/site-tools-api"', JSON.stringify(toolsURL)).replaceAll('"../lib/websites-api"', JSON.stringify(websitesURL))
  .replace('"../lib/your-host"', JSON.stringify(yourHostURL)).replace('"../lib/alerts-api"', JSON.stringify(alertsURL)).replace('"../lib/website-view"', JSON.stringify(viewURL))
  .replace('"../lib/dns-help"', JSON.stringify(dnsURL)).replace('"../lib/backup-status"', JSON.stringify(backupStatusURL)).replace('"../lib/site-backups-api"', JSON.stringify(backupsURL))));
const dns = await import(dnsURL);
const backupStatus = await import(backupStatusURL);
const yourHost = await import(yourHostURL);
// The server's customer table: the routes a customer's session carries.
const table = JSON.parse(read("./customer-routes.json"));
const customerRoutes = Object.keys(table).filter((route) => ["customerOpen", "ownWebsite", "ownWebsites"].includes(table[route]));
const server = await import(moduleURL(read("../shell/server-model.ts")));
// pages.ts and tools.ts take their icons from lucide-react, which a data:
// module cannot load; palette.ts reads the customer's tools from tools.ts.
const noIcons = (source) => source.replace(/^import \{([^}]+)\} from "lucide-react";$/m, (_, names) => `const {${names}} = new Proxy({}, { get: () => () => null });`);
const shellToolsURL = moduleURL(noIcons(read("../shell/tools.ts")));
const palette = await import(moduleURL(read("../shell/palette.ts").replace('"./tools"', JSON.stringify(shellToolsURL))));
const pages = await import(moduleURL(noIcons(read("../shell/pages.ts"))));

const id = (n) => n.toString(16).padStart(32, "0");
const now = new Date("2026-12-01T12:00:00Z");
// Last night's backup, as the website list carries it (last_backup).
const lastNight = { kind: "backup", status: "succeeded", started_at: "2026-12-01T02:30:00Z", finished_at: "2026-12-01T02:31:00Z", actor: "scheduler", message: "The site and its databases were backed up." };
const site = (n, change = {}) => ({
  account_id: id(n), username: `site${n}`, domain: `site${n}.example.com`, kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-01T00:00:00Z" }, always_https: true, php_version: "8.3", wordpress_version: "6.9",
  url: "", admin_url: "", created_at: "2026-11-27T00:00:00Z", revision: 1, site_folder_changed: false, aliases: [], redirect_count: 0, last_backup: lastNight, ...change,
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
  assert.deepEqual(m.strip.map((f) => [f.id, f.value, f.tone]), [["websites", "2 of 2", "success"], ["certificates", "2 of 2", "success"], ["backups", "Nightly", "success"], ["disk", "40%", "success"]]);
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
  assert.deepEqual(m.sites.rows[0].state, { tone: "success", word: "Live" });
});

test("a failed job, a full disk and an expired certificate lead: what stops visitors first", () => {
  const m = home.homeModel({ ...ready,
    websites: ok([site(1), site(2, { https: { on: true, not_after: "2026-11-20T00:00:00Z" } })]),
    jobs: ok([job(3, { state: "failed", error: { step: "wordpress", what: "WordPress was not downloaded", why: "", next: "", technical: "" } })]),
    server: report(disk(1, 40), disk(2, 88)) });
  assert.deepEqual(m.attention.map((a) => [a.tone, a.title]), [
    ["danger", "site2.example.com: certificate expired"], ["danger", "Creating site3.example.com failed"], ["warning", "Disk 2 is 88% full"]]);
  assert.equal(m.attention[1].detail, "WordPress was not downloaded");
  const why = home.homeModel({ ...ready, jobs: ok([job(3, { state: "failed", error: { step: "wordpress", what: "WordPress was not installed", why: "wordpress.org did not answer.", next: "", technical: "" } })]) });
  assert.equal(why.attention[0].detail, "wordpress.org did not answer.");
  assert.deepEqual(m.attention[1].action, { label: "See what happened", to: `/websites/jobs/${id(103)}` });
  assert.deepEqual(m.primary, { label: "Open Domains and SSL", to: `/websites/sites/${id(2)}/domains`, source: "attention" });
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

test("Health's one line: what needs a look, or that nothing does", () => {
  const figure = (label, value, tone, word, to) => ({ label, value, tone, word, to });
  const service = (id, title, status) => ({ item: { id, status }, title });
  const calm = [figure("CPU", "23%", undefined, "Normal"), figure("Disk in use", "40%", "success", "Plenty of room")];
  assert.deepEqual(server.verdict(calm, [service("ssh", "SSH", "running")]), { tone: "success", title: "This server is fine.", looks: [] });
  // Not "fine" while something could not be read.
  for (const hosting of [undefined, [], [service("web", "Web server", "unknown")]]) assert.equal(server.verdict(calm, hosting).tone, "neutral");
  assert.equal(server.verdict(calm, [service("ssh", "SSH", "running")], false).tone, "neutral");
  assert.equal(server.verdict([figure("CPU", "Unavailable", "neutral", "Not measured")], []).title, "Nothing needs a look in what could be read.");
  const found = server.verdict([figure("Disk in use", "91%", "warning", "Getting full", "/server/storage")], [service("db", "Databases", "stopped")]);
  assert.deepEqual([found.tone, found.title, found.looks.map((l) => l.key)], ["danger", "2 things need a look.", ["db", "Disk in use"]]);
  assert.equal(found.looks[1].to, "/server/storage");
});

test("a server without a website starts with Get started, unless something is broken", () => {
  const none = { ...ready, websites: ok([]), jobs: ok([]), customers: ok({ items: [], capacity: 50 }), backups: ok(storage({ configured: false, last_drill: null })), server: report(disk(1, 91)) };
  const m = home.homeModel(none);
  assert.equal(m.fresh, true);
  assert.deepEqual(m.attention.map((a) => a.tone), ["warning"]);
  assert.deepEqual(m.primary, { label: "Create a website", to: "/websites/new", source: "setup" });
  const broken = home.homeModel({ ...none, jobs: ok([job(1, { state: "failed", error: { what: "x", why: "y", next: "z", technical: "" } })]) });
  assert.deepEqual([broken.fresh, broken.attention[0].tone, broken.primary.source], [true, "danger", "attention"]);
  // Not while the list is being read or could not be, nor with a website.
  assert.equal(home.homeModel({ ...none, websites: { loading: true } }).fresh, false);
  assert.equal(home.homeModel({ ...none, websites: { error: "no" } }).fresh, false);
  assert.equal(home.homeModel(ready).fresh, false);
});

test("every problem is in Needs attention, also when Get started covers it", () => {
  const fresh = { ...ready, backups: ok(storage({ configured: false, last_drill: null })), websites: ok([site(1, { https: { on: false, not_after: "" } })]) };
  const m = home.homeModel(fresh);
  assert.equal(m.setup.shown, true);
  assert.deepEqual(m.attention.map((a) => [a.id, a.tone]), [["backups-off", "danger"], ["no-certificate", "warning"]]);
  assert.deepEqual(m.strip.map((f) => [f.id, f.value, f.tone]).slice(1, 3), [["certificates", "0 of 1", "warning"], ["backups", "Off", "danger"]]);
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

// ---- The server's checks on the admin's Home (GET /api/v1/alerts) -------------------

const alertsAnswer = (findings = [], change = {}) => ok({ enabled: false, webhook_set: false, webhook_host: "", findings, checked_at: "2026-12-01T11:55:00Z", last_delivery: null, revision: 1, ...change });
const finding = {
  disk: (diskId = "disk-9", percent = 91) => ({ key: `disk:${diskId}`, kind: "disk", title: `Volume 9 is ${percent}% full`, detail: "9.0 GB of 100.0 GB is free. When it is full, websites cannot save uploads and backups fail. Delete files or old backups you no longer need, or add space to the server.", since: "2026-12-01T11:20:00Z" }),
  ending: (n) => ({ key: `certificate:${id(n)}`, kind: "certificate", title: `The certificate of site${n}.example.com expires in 9 days`, detail: "It ends on 10 December 2026 (UTC). The panel renews certificates 30 days before they end, so this one is not renewing. Open the website's Domains and SSL tab and check that its domains still point at this server.", since: "2026-12-01T09:00:00Z", website: id(n) }),
  expired: (n) => ({ key: `certificate:${id(n)}`, kind: "certificate", title: `The certificate of site${n}.example.com has expired`, detail: "It ended on 20 November 2026 (UTC), so visitors get a security warning or plain http://. Open the website's Domains and SSL tab and check that its domains still point at this server.", since: "2026-11-20T00:05:00Z", website: id(n) }),
  backup: (n) => ({ key: `backup:${id(n)}`, kind: "backup", title: `The last backup of site${n}.example.com failed`, detail: "The backup that ended at 02:41 on 1 December 2026 (UTC) failed: The backup storage could not be reached. Open the website's Backups tab to see why, then back it up again.", since: "2026-12-01T02:45:00Z", website: id(n) }),
};

test("the server's checks join Needs attention: one item each, short, with the screen that fixes it", () => {
  const m = home.homeModel({ ...ready, alerts: alertsAnswer([finding.disk(), finding.ending(1), finding.backup(2)]) });
  // A failed backup loses data: before a disk getting full and a certificate not renewed (both "soon"), which keep the checks' order.
  assert.deepEqual(m.attention.map((a) => [a.id, a.tone, a.source]), [
    [`alert-backup:${id(2)}`, "danger", "alerts"], ["alert-disk:disk-9", "warning", "alerts"], [`alert-certificate:${id(1)}`, "warning", "alerts"]]);
  assert.deepEqual(m.attention.map((a) => a.title), ["The last backup of site2.example.com failed", "Volume 9 is 91% full", "The certificate of site1.example.com expires in 9 days"]);
  // The detail is short on Home: its first sentence; the long text stays on Settings.
  assert.deepEqual(m.attention.map((a) => a.detail), [
    "The backup that ended at 02:41 on 1 December 2026 (UTC) failed: The backup storage could not be reached.",
    "9.0 GB of 100.0 GB is free.", "It ends on 10 December 2026 (UTC)."]);
  assert.deepEqual(m.attention.map((a) => a.action), [
    { label: "Open its Backups tab", to: `/websites/sites/${id(2)}/backups` },
    { label: "Open Server, Storage", to: "/server/storage" },
    { label: "Open its Domains and SSL tab", to: `/websites/sites/${id(1)}/domains` }]);
  assert.deepEqual(m.primary, { label: "Open its Backups tab", to: `/websites/sites/${id(2)}/backups`, source: "attention" });
  assert.deepEqual(m.alerts, { state: "read", offerMessages: true });
  assert.equal(m.allClear, false);
  // An expired certificate stops visitors: it leads, as Home's own expired certificate does.
  const expired = home.homeModel({ ...ready, alerts: alertsAnswer([finding.backup(2), finding.expired(3)]) });
  assert.deepEqual(expired.attention.map((a) => [a.id, a.tone]), [[`alert-certificate:${id(3)}`, "danger"], [`alert-backup:${id(2)}`, "danger"]]);
  // A finding that names no website opens Settings at Alerts.
  const { website: _, ...loose } = finding.backup(4);
  const orphan = home.homeModel({ ...ready, alerts: alertsAnswer([loose]) });
  assert.deepEqual(orphan.attention[0].action, { label: "Open Alerts", to: "/settings", hash: "alerts" });
  assert.deepEqual(orphan.primary, { label: "Open Alerts", to: "/settings", hash: "alerts", source: "attention" });
});

test("a problem Home already shows is not listed twice: Home's own item stays", () => {
  // Disk 2 at 88% (Home's live reading) and the checks' finding about the
  // same volume; site 2's certificate expired (Home) and the checks' finding
  // about it; site 1's backup failed (the checks' alone).
  const m = home.homeModel({ ...ready,
    websites: ok([site(1), site(2, { https: { on: true, not_after: "2026-11-20T00:00:00Z" } })]),
    server: report(disk(1, 40), disk(2, 88)),
    alerts: alertsAnswer([finding.disk("disk-2", 88), finding.expired(2), finding.backup(1)]) });
  assert.deepEqual(m.attention.map((a) => [a.id, a.source]), [[`cert-${id(2)}`, "home"], [`alert-backup:${id(1)}`, "alerts"], ["disk-disk-2", "home"]]);
  assert.equal(m.attention.filter((a) => /disk|Disk|Volume/.test(a.title)).length, 1);
  assert.equal(m.attention.filter((a) => a.title.includes("site2.example.com")).length, 1);
  // A certificate not renewed, on Home and in the checks: one.
  const ending = home.homeModel({ ...ready, websites: ok([site(1, { https: { on: true, not_after: "2026-12-10T00:00:00Z" } })]), alerts: alertsAnswer([finding.ending(1)]) });
  assert.deepEqual(ending.attention.map((a) => a.id), [`cert-${id(1)}`]);
  // Another volume than Home's, or Home's reading not there: the finding shows.
  const other = home.homeModel({ ...ready, server: undefined, alerts: alertsAnswer([finding.disk("disk-2", 88)]) });
  assert.deepEqual(other.attention.map((a) => a.id), ["alert-disk:disk-2"]);
});

test("the order: what stops visitors, then what loses data, then what failed, then what needs a look soon", () => {
  assert.deepEqual([...home.attentionOrder], ["visitors", "data", "failed", "soon"]);
  const item = (id, impact, tone) => ({ id, impact, tone, title: id, detail: "", action: { label: "Open", to: "/" }, source: "home" });
  const ordered = home.orderAttention([item("soon-warning", "soon", "warning"), item("failed", "failed", "danger"), item("soon-danger", "soon", "danger"),
    item("data", "data", "danger"), item("visitors-b", "visitors", "danger"), item("data-warning", "data", "warning"), item("visitors-a", "visitors", "danger")]);
  assert.deepEqual(ordered.map((a) => a.id), ["visitors-b", "visitors-a", "data", "data-warning", "failed", "soon-danger", "soon-warning"]);
  // Everything Home finds by itself, in that order: a website that needs repair, an expired certificate,
  // no backups, a restore test that failed, a disk about to fill, a failed setup, a certificate not
  // renewed, a disk getting full, a website with none.
  const m = home.homeModel({ ...ready,
    websites: ok([site(1, { state: "recovery_required" }), site(2, { https: { on: true, not_after: "2026-11-20T00:00:00Z" } }), site(3, { https: { on: true, not_after: "2026-12-10T00:00:00Z" } }), site(4, { https: { on: false, not_after: "" } })]),
    backups: ok(storage({ configured: false, last_drill: { ...storage().last_drill, passed: false } })),
    jobs: ok([job(5, { state: "failed" })]),
    server: report(disk(1, 97), disk(2, 88)) });
  assert.deepEqual(m.attention.map((a) => a.id), [`site-${id(1)}`, `cert-${id(2)}`, "disk-disk-1", "backups-off", "drill-failed", `job-${id(105)}`, `cert-${id(3)}`, "disk-disk-2", "no-certificate"]);
});

test("Nothing needs attention: only when Home's own checks are clean and the server's checks were read and are empty", () => {
  const clean = { ...ready, setupHidden: true };
  assert.equal(home.homeModel(clean).setup.shown, false);
  const cases = [
    ["clean, checks empty", clean, alertsAnswer([]), true, "read"],
    ["clean, checks with a finding", clean, alertsAnswer([finding.backup(1)]), false, "read"],
    ["clean, checks unreadable", clean, { error: "Alerts could not be loaded" }, false, "unread"],
    ["clean, checks still loading", clean, { loading: true }, false, "loading"],
    // A viewer that does not read the checks is told what Home's own readings say, as before.
    ["clean, checks not for this viewer", clean, undefined, true, "none"],
    ["a failed setup, checks empty", { ...clean, jobs: ok([job(3, { state: "failed" })]) }, alertsAnswer([]), false, "read"],
    ["websites still loading, checks empty", { ...clean, websites: { loading: true } }, alertsAnswer([]), false, "read"],
    ["backups unreadable, checks empty", { ...clean, backups: { error: "timed out" } }, alertsAnswer([]), false, "read"],
    ["Get started shown, checks empty", { ...ready, customers: ok({ items: [], capacity: 50 }) }, alertsAnswer([]), false, "read"],
  ];
  for (const [name, input, alerts, clear, state] of cases) {
    const m = home.homeModel({ ...input, ...(alerts ? { alerts } : {}) });
    assert.equal(m.allClear, clear, name);
    assert.equal(m.alerts.state, state, name);
  }
  // Unreadable or loading, Home still has its own items.
  const unread = home.homeModel({ ...ready, server: report(disk(2, 88)), alerts: { error: "Alerts could not be loaded" } });
  assert.deepEqual(unread.attention.map((a) => a.id), ["disk-disk-2"]);
  assert.equal(unread.alerts.offerMessages, false);
});

test("Get these as messages: offered when something needs attention and no webhook is saved, never when all is fine", () => {
  assert.equal(home.homeModel({ ...ready, alerts: alertsAnswer([finding.backup(1)]) }).alerts.offerMessages, true);
  assert.equal(home.homeModel({ ...ready, alerts: alertsAnswer([finding.backup(1)], { webhook_set: true, webhook_host: "hooks.example.com" }) }).alerts.offerMessages, false);
  assert.equal(home.homeModel({ ...ready, alerts: alertsAnswer([]) }).alerts.offerMessages, false);
  // Findings that Home already showed still count: the checks found something.
  assert.equal(home.homeModel({ ...ready, server: report(disk(2, 88)), alerts: alertsAnswer([finding.disk("disk-2", 88)]) }).alerts.offerMessages, true);
});

test("certificates: renewal missed, expired, none", () => {
  assert.equal(home.certificateOf(site(1), now).state, "valid");
  assert.equal(home.certificateOf(site(1, { https: { on: true, not_after: "2026-12-10T00:00:00Z" } }), now).state, "ending");
  assert.equal(home.certificateOf(site(1, { https: { on: true, not_after: "2026-11-30T00:00:00Z" } }), now).state, "expired");
  assert.equal(home.certificateOf(site(1, { https: { on: false, not_after: "" } }), now).state, "none");
  assert.deepEqual(home.siteState("recovery_required"), { tone: "danger", word: "Needs repair" });
});

// ---- A customer's Home ---------------------------------------------------------

const gib = 1024 ** 3;
const usage = (used, limit, change = {}) => ({ disk_used_bytes: used, disk_limit_bytes: limit, traffic_month: "2026-12", traffic_bytes: 3 * gib, traffic_complete: false, ...change });
const limits = { processes: 100, memory_mib: 1024, cpu_percent: 100 };
const own = (n, domain, change = {}) => site(n, { domain, url: `https://${domain}/`, admin_url: `https://${domain}/wp-admin/`, limits, usage: usage(gib, 5 * gib), ...change });
const php = { kind: "php", wordpress_version: "", admin_url: "" };
// A customer's session answers viewer.can from its routes.
const can = (route) => customerRoutes.includes(route);
const customer = (websites, change = {}) => home.customerHome({ websites, can, username: "bakery", now, ...change });
const tabs = (n) => ["files", "databases", "backups", "domains"].map((tab) => `/websites/sites/${id(n)}/${tab}`);
// Every address the model can send a customer to, and every word it shows.
const addresses = (m) => [...m.sites.flatMap((s) => [s.to, ...s.links.map((l) => l.to)]), ...m.attention.map((a) => a.action?.to), m.primary?.to].filter(Boolean);
const words = (m) => JSON.stringify([m.sites.map((s) => [s.state.word, s.https?.word, s.links.map((l) => l.label)]), m.attention.map((a) => [a.title, a.detail, a.next, a.action?.label]), m.usage.map((u) => [u.word, u.disk, u.traffic, u.limits]), m.primary?.label, m.help, m.problem]);
// The panel's rule for a page a customer may open (shell/pages.ts): Home, Websites, Files, Account, and a website's own tabs.
const customerMayOpen = (path) => pages.visiblePages("customer").some((p) => p.path === path) || /^\/websites\/sites\/[a-f0-9]{32}(\/(domains|files|databases|backups|cron|logs|settings))?$/.test(path);
const adminScreens = /\b(Settings|Server page|Customers|Security|New website|Move a website|Get started|This server|this server|whoever runs|hosting provider)\b/;

test("a customer with two websites, one suspended: its websites, what needs attention and who can act", () => {
  const m = customer([own(1, "bakery.example.com", { usage: usage(4.4 * gib, 5 * gib) }), own(2, "shop.example.com", { ...php, state: "suspended", usage: usage(300 * 1024 ** 2, 2 * gib, { traffic_bytes: 12 * 1024 ** 2, traffic_complete: true }) })]);
  assert.equal(m.view, "many");
  // The website with a problem is first; each has its state in words.
  assert.deepEqual(m.sites.map((s) => [s.domain, s.kind, s.state.word, s.state.tone]), [["shop.example.com", "PHP", "Suspended", "warning"], ["bakery.example.com", "WordPress", "Live", "success"]]);
  // Straight to each job's tab, for each website, and to the website's own page.
  for (const s of m.sites) {
    const n = s.domain.startsWith("bakery") ? 1 : 2;
    assert.deepEqual(s.links.map((l) => [l.label, l.to]), [["Files", tabs(n)[0]], ["Databases", tabs(n)[1]], ["Backups", tabs(n)[2]], ["Domains and SSL", tabs(n)[3]]]);
    assert.equal(s.to, `/websites/sites/${id(n)}`);
  }
  // A website that does not run is not offered as a place to visit.
  assert.deepEqual(m.sites.map((s) => [s.visit, s.admin, s.https?.word.replace(/ until .*/, "")]), [[undefined, undefined, undefined], ["https://bakery.example.com/", "https://bakery.example.com/wp-admin/", "HTTPS"]]);

  // The suspended website leads. Only the host can resume it, so it says so and offers no button.
  assert.deepEqual(m.attention.map((a) => a.id), [`suspended-${id(2)}`, `disk-${id(1)}`]);
  const [suspended, disk] = m.attention;
  assert.equal(suspended.title, "shop.example.com is suspended");
  assert.equal(suspended.detail, "Visitors see an error page instead of the website.");
  assert.equal(suspended.next, yourHost.onlyYourHostCan("resume this website"));
  assert.equal(suspended.next, "Only your host can resume this website.");
  assert.equal(suspended.action, undefined);
  // No reason was kept for it, so none is shown; one that was kept is carried in the admin's own words.
  assert.equal(suspended.reason, undefined);
  const told = customer([own(2, "shop.example.com", { ...php, state: "suspended", suspension: { reason: "Invoice 1042 is unpaid", suspended_at: "2026-12-09T08:15:00Z" } })]).attention[0];
  assert.deepEqual([told.title, told.reason, told.next], ["shop.example.com is suspended", "Invoice 1042 is unpaid", "Only your host can resume this website."]);
  assert.equal(customer([own(2, "shop.example.com", { ...php, state: "suspended", suspension: { reason: "", suspended_at: "2026-12-09T08:15:00Z" } })]).attention[0].reason, undefined);
  // 88% of its disk space: a warning with what the customer can do, and what only the host can.
  assert.equal(disk.tone, "warning");
  assert.equal(disk.title, "bakery.example.com has used 88% of its disk space");
  assert.match(disk.detail, /^4\.4\sGB of 5\sGB\. /);
  assert.equal(disk.next, "Delete files you do not need. Only your host can give this website more disk space.");
  assert.deepEqual(disk.action, { label: "Open Files", to: tabs(1)[0] });
  // The one filled button is the first thing the customer can do itself.
  assert.deepEqual(m.primary, { label: "Open Files", to: tabs(1)[0], source: "attention" });

  // Usage, per website, in words.
  assert.deepEqual(m.usage.map((u) => [u.domain, u.tone, u.word]), [["shop.example.com", "success", "Plenty of room"], ["bakery.example.com", "warning", "Getting full"]]);
  assert.match(m.usage[0].disk, /^300\sMB of 2\sGB \(15%\)$/);
  assert.match(m.usage[0].traffic, /^12\sMB in December 2026$/);
  assert.match(m.usage[1].disk, /^4\.4\sGB of 5\sGB \(88%\)$/);
  assert.match(m.usage[1].traffic, /^3\sGB in December 2026 so far$/);
  assert.equal(m.usage[1].limits, "Up to 100 processes, 1 GB of memory and 1 CPU");
  assert.equal(m.usage[1].usage.disk_limit_bytes, 5 * gib);

  assert.equal(m.help, "Need another website or more disk space? Contact your host. Your username is bakery.");
  assert.ok(m.help.includes(yourHost.contactYourHost));
  assert.equal(m.problem, undefined);
  assert.equal(m.stale, false);
});

test("a customer with one website: the website is the centre, and Manage website is the button", () => {
  const m = customer([own(3, "studio.example.com")]);
  assert.equal(m.view, "one");
  assert.equal(m.sites.length, 1);
  assert.deepEqual(m.attention, []);
  assert.deepEqual(m.sites[0].links.map((l) => l.to), tabs(3));
  assert.deepEqual(m.primary, { label: "Manage website", to: `/websites/sites/${id(3)}`, source: "website" });
  assert.deepEqual(m.usage.map((u) => [u.word, u.tone]), [["Plenty of room", "success"]]);
  // Something the customer can act on takes the filled button instead.
  const none = customer([own(3, "studio.example.com", { https: { on: false, not_after: "" } })]);
  assert.deepEqual(none.primary, { label: "Open Domains and SSL", to: tabs(3)[3], source: "attention" });
  // Each job has a line that says what its tab is for.
  assert.deepEqual(Object.keys(home.customerJobHelp), ["files", "databases", "backups", "domains"]);
});

test("a customer with no website: said as it is, with no New website", () => {
  const m = customer([]);
  assert.equal(m.view, "none");
  assert.deepEqual([m.sites, m.attention, m.usage, m.primary], [[], [], [], undefined]);
  assert.equal(home.customerNoWebsites.detail, "Your host has not given this login a website yet.");
  assert.equal(m.help, "Expecting a website here? Contact your host. Your username is bakery.");
  assert.doesNotMatch(words(m) + JSON.stringify(home.customerNoWebsites), adminScreens);
});

test("the list still loading, and a list that could not be read", () => {
  const loading = home.customerHome({ can, now });
  assert.equal(loading.view, "loading");
  assert.deepEqual([loading.sites, loading.attention, loading.usage, loading.primary, loading.problem], [[], [], [], undefined, undefined]);
  assert.equal(loading.help, "Need help? Contact your host.");
  // HTTP 503 as the API client words it: its reason names the panel's
  // internals and its next step the server's services.
  const unavailable = { what: "Your websites could not be loaded.", why: "The Panel helper or the website setup service is not available right now.",
    next: "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", technical: "GET /api/v1/websites/sites returned HTTP 503 (Service Unavailable)", status: 503 };
  const unread = home.customerHome({ problem: unavailable, can, username: "bakery", now });
  assert.equal(unread.view, "unread");
  assert.deepEqual(unread.problem, { what: "Your websites could not be loaded.", why: "The panel cannot read your websites right now.", next: "Try again in a minute. If it keeps failing, contact your host.",
    technical: "GET /api/v1/websites/sites returned HTTP 503 (Service Unavailable)\nThe Panel helper or the website setup service is not available right now.", status: 503 });
  // No answer at all, and an answer the panel cannot read: a step the customer can take, then who to ask.
  const offline = home.customerProblem({ what: "Your websites could not be loaded.", why: "The panel could not reach its server.", next: "Check that Sifruno is running and this computer is online, then try again.", technical: "GET /api/v1/websites/sites: network error", status: 0 });
  assert.deepEqual([offline.why, offline.next], ["The panel could not reach its server.", "Check that this computer is online, then try again. If it keeps failing, contact your host."]);
  const slow = home.customerProblem({ what: "Your websites could not be loaded.", why: "The server did not answer within 10 seconds.", next: "Try again. If it keeps happening, check the server's load.", technical: "", status: 0 });
  assert.equal(slow.next, "Check that this computer is online, then try again. If it keeps failing, contact your host.");
  const unreadable = home.customerProblem({ what: "Your websites could not be loaded.", why: "The server's answer was not in the form the panel expects.", next: "Reload the page. If it happens again, the panel and the server may be different versions.", technical: "GET /api/v1/websites/sites: response did not match the websites contract", status: 0 });
  assert.equal(unreadable.next, "Reload the page and try again. If it keeps failing, contact your host.");
  const other = home.customerProblem({ what: "Your websites could not be loaded.", why: "The server answered with an error (HTTP 500).", next: "Try again. If it keeps failing, check the Sifruno service log.", technical: "", status: 500 });
  assert.equal(other.next, "Reload the page and try again. If it keeps failing, contact your host.");
  // The server's refusal names "whoever runs this server": a customer reads the panel's own words.
  const refused = home.customerProblem({ what: "Your websites could not be loaded.", why: "Your login cannot use this part of the panel. It manages your own websites; ask whoever runs this server for anything else.", next: "Reload the page, sign in if asked, and try again.", technical: "GET /api/v1/websites/sites returned HTTP 403 (Forbidden)", status: 403 });
  assert.equal(refused.why, "The panel cannot read your websites right now.");
  assert.match(refused.technical, /whoever runs this server/);
  for (const p of [unread.problem, offline, slow, unreadable, other, refused]) assert.doesNotMatch(`${p.why} ${p.next}`, /Sifruno|service log|this server|account service|[Pp]anel helper|whoever/);
  // A sign-in that ended keeps its own step.
  const ended = { what: "Your websites could not be loaded.", why: "Your sign-in has ended.", next: "Sign in again to see your websites.", technical: "GET /api/v1/websites/sites returned HTTP 401", status: 401 };
  assert.deepEqual(home.customerProblem(ended), ended);
  // A refresh that failed keeps the websites of the last answer, and says so.
  const stale = customer([own(1, "bakery.example.com")], { problem: unavailable });
  assert.equal(stale.view, "one");
  assert.equal(stale.stale, true);
  assert.equal(stale.problem.why, "The panel cannot read your websites right now. Home shows your websites as the panel last read them.");
});

test("disk space: a warning from 80% of the limit, almost full from 90%, full, no limit, not measured", () => {
  const at = (used, limit) => customer([own(1, "bakery.example.com", { usage: usage(used, limit) })]);
  assert.equal(home.quotaWarnPercent, 80);
  const below = at(Math.floor(0.799 * 5 * gib), 5 * gib);
  assert.deepEqual([below.attention, below.usage[0].word, below.usage[0].tone], [[], "Plenty of room", "success"]);
  // 79.9% shows as 80% in whole percents and is still below the mark.
  assert.match(below.usage[0].disk, /\(80%\)$/);
  const warn = at(4 * gib, 5 * gib);
  assert.deepEqual([warn.attention.map((a) => [a.id, a.tone]), warn.usage[0].word, warn.usage[0].tone], [[[`disk-${id(1)}`, "warning"]], "Getting full", "warning"]);
  const bad = at(4.5 * gib, 5 * gib);
  assert.deepEqual([bad.attention.map((a) => [a.tone, a.title]), bad.usage[0].word, bad.usage[0].tone], [[["danger", "bakery.example.com has used 90% of its disk space"]], "Almost full", "danger"]);
  const full = at(5 * gib + 1, 5 * gib);
  assert.deepEqual([full.attention.map((a) => [a.tone, a.title]), full.usage[0].word, full.usage[0].tone], [[["danger", "bakery.example.com has used all of its disk space"]], "Full", "danger"]);
  assert.match(full.attention[0].detail, /can fail until there is room\.$/);
  // No limit: nothing to warn against, and it says so.
  const free = at(40 * gib, 0);
  assert.deepEqual([free.attention, free.usage[0].word, free.usage[0].tone], [[], "No limit set", "neutral"]);
  assert.match(free.usage[0].disk, /^40\sGB, no limit set$/);
  // The server did not measure one website in time: no number is made up for it.
  const partly = customer([own(1, "bakery.example.com", { usage: undefined }), own(2, "shop.example.com")]);
  assert.deepEqual(partly.usage.map((u) => [u.domain, u.word, u.disk, u.traffic, u.usage === undefined]), [["bakery.example.com", "Not measured", "Not measured right now", "", true], ["shop.example.com", "Plenty of room", partly.usage[1].disk, partly.usage[1].traffic, false]]);
  // A list that carries no usage and no limits: Home has no Usage part.
  assert.deepEqual(customer([own(1, "bakery.example.com", { usage: undefined, limits: undefined })]).usage, []);
});

test("a link shows only when this login may open its tab, and never leads to an admin's screen", () => {
  const all = [own(1, "bakery.example.com", { usage: usage(4.6 * gib, 5 * gib), https: { on: true, not_after: "2026-11-20T00:00:00Z" } }), own(2, "shop.example.com", { state: "suspended" }),
    own(3, "studio.example.com", { state: "recovery_required" }), own(4, "garden.example.com", { state: "partly_deleted", usage: undefined, limits: undefined }), own(5, "cafe.example.com", { state: "moving" }),
    own(6, "atelier.example.com", { site_folder_changed: true }), own(7, "depot.example.com", { https: { on: false, not_after: "" } }), own(8, "forge.example.com", { https: { on: true, not_after: "2026-12-10T00:00:00Z" } })];
  const m = customer(all);
  // Every tab the model links to needs only routes the customer table opens.
  assert.equal(m.sites.filter((s) => s.links.length === 4).length, 7);
  assert.ok(addresses(m).length > 30);
  for (const to of addresses(m)) assert.ok(customerMayOpen(to), to);
  assert.doesNotMatch(words(m), adminScreens);
  // States in a customer's words; a partly deleted website has no tabs to open.
  assert.deepEqual(Object.fromEntries(m.sites.map((s) => [s.domain.split(".")[0], s.state.word])), { bakery: "Live", shop: "Suspended", studio: "Needs a check", garden: "Partly deleted", cafe: "Unknown", atelier: "Live", depot: "Live", forge: "Live" });
  assert.deepEqual(m.sites.find((s) => s.domain === "garden.example.com").links, []);
  // The websites' states lead, in the order of the list (the worst state first, then by name);
  // then what is broken now, then what needs a look soon.
  assert.deepEqual(m.sites.map((s) => s.domain.split(".")[0]), ["garden", "studio", "shop", "cafe", "atelier", "bakery", "depot", "forge"]);
  assert.deepEqual(m.attention.map((a) => a.id), [`deleted-${id(4)}`, `check-${id(3)}`, `suspended-${id(2)}`, `state-${id(5)}`, `folder-${id(6)}`, `cert-${id(1)}`, `disk-${id(1)}`, `cert-${id(7)}`, `cert-${id(8)}`]);
  const item = (key) => m.attention.find((a) => a.id === key);
  // Where only the host can act, it says so and offers no button.
  assert.equal(item(`check-${id(3)}`).next, "Only your host can check this website. Contact your host.");
  assert.equal(item(`deleted-${id(4)}`).next, "Only your host can finish deleting this website.");
  assert.equal(item(`state-${id(5)}`).next, "Contact your host.");
  for (const key of [`suspended-${id(2)}`, `check-${id(3)}`, `deleted-${id(4)}`, `state-${id(5)}`]) assert.equal(item(key).action, undefined, key);
  // A renamed folder is the customer's to rename back, in Files; the rest is its host's.
  assert.equal(item(`folder-${id(6)}`).next, "If it was only renamed or moved, put it back in Files: move it to the home folder if it is inside another folder, then rename it to public_html. Only your host can make the website use public_html as it is now.");
  assert.deepEqual(item(`folder-${id(6)}`).action, { label: "Open Files", to: `/websites/sites/${id(6)}/files` });
  // Where the customer can act, the button opens the tab that does it.
  assert.deepEqual(item(`cert-${id(1)}`).action, { label: "Open Domains and SSL", to: `/websites/sites/${id(1)}/domains` });
  assert.equal(item(`cert-${id(1)}`).tone, "danger");
  assert.match(item(`cert-${id(1)}`).title, /certificate expired$/);
  assert.match(item(`cert-${id(7)}`).next, /^Point depot\.example\.com at your website with the DNS record shown in Domains and SSL\./);
  assert.match(item(`cert-${id(8)}`).title, /certificate not renewed$/);
  assert.deepEqual(item(`disk-${id(1)}`).action, { label: "Open Files", to: `/websites/sites/${id(1)}/files` });
  // A partly deleted website is left out of Usage.
  assert.equal(m.usage.some((u) => u.domain === "garden.example.com"), false);

  // A login whose session lacks a route loses the links that need it, and is told who to ask instead.
  const without = (...routes) => (route) => can(route) && !routes.includes(route);
  const noFiles = customer(all, { can: without("GET /api/v1/websites/sites/{account_id}/files") });
  assert.equal(noFiles.sites.some((s) => s.links.some((l) => l.id === "files")), false);
  assert.equal(noFiles.sites.find((s) => s.domain === "bakery.example.com").links.length, 3);
  const noFilesDisk = noFiles.attention.find((a) => a.id === `disk-${id(1)}`);
  assert.deepEqual([noFilesDisk.action, noFilesDisk.next], [undefined, "Only your host can give this website more disk space. Contact your host."]);
  // Databases also reads the panel's certificate state for the note beside phpMyAdmin.
  assert.equal(customer(all, { can: without("GET /api/v1/session/passkey-login") }).sites.some((s) => s.links.some((l) => l.id === "databases")), false);
  // Without the website's own read only Backups, which reads nothing else, is left to open.
  const nothing = customer(all, { can: without("GET /api/v1/websites/sites/{account_id}") });
  assert.deepEqual(addresses(nothing).sort(), [1, 2, 3, 5, 6, 7, 8].map((n) => `/websites/sites/${id(n)}/backups`));
  assert.equal(nothing.sites.some((s) => s.to), false);
  assert.equal(nothing.attention.find((a) => a.id === `cert-${id(7)}`).next, "Contact your host.");
  assert.equal(nothing.primary, undefined);
  // A session with no routes at all (an admin's, which is never restricted): no links.
  assert.deepEqual(addresses(customer(all, { can: () => false })), []);
});

// ---- A customer's own backups: a failed one is in Needs attention ----

// The website list carries each website's last backup (last_backup, the
// panel's own record), so Home reads nothing more: a failed one is worded
// as website-view.ts's backupNote words it, the rule behind the website
// page's "Last backup failed".
const backupsApi = await import(backupsURL);
const shellTools = await import(shellToolsURL);
const failedRun = (message = "The backup storage could not be reached.") => ({ kind: "backup", status: "failed", started_at: "2026-12-01T02:30:00Z", finished_at: "2026-12-01T02:31:00Z", actor: "scheduler", message });
const workedRun = (finished = "2026-12-01T02:31:00Z") => ({ kind: "backup", status: "succeeded", started_at: "2026-12-01T02:30:00Z", finished_at: finished, actor: "scheduler", message: "The site and its databases were backed up." });
const worked = (n, domain, change = {}) => own(n, domain, { last_backup: workedRun(), ...change });
const failing = (n, domain, change = {}) => own(n, domain, { last_backup: failedRun(), ...change });

test("a customer's own failed backup is in Needs attention from the website list alone: when, why, the step the customer can take, and its Backups tab", () => {
  const websites = [worked(1, "bakery.example.com"), failing(2, "shop.example.com")];
  const m = customer(websites);
  assert.deepEqual(m.attention.map((a) => a.id), [`backup-${id(2)}`]);
  const [failed] = m.attention;
  assert.equal(failed.tone, "danger");
  assert.equal(failed.title, "shop.example.com: the last backup failed");
  // On the reader's clock. The list says nothing of the backups kept in the
  // storage, so Home neither names the newest one nor says there is none.
  assert.equal(failed.detail, `It failed ${backupsApi.formatWhen("2026-12-01T02:31:00Z")}. The backup storage could not be reached.`);
  assert.doesNotMatch(failed.detail, /no backup|newest backup/i);
  // A failed job does not confirm that another backup is scheduled.
  assert.equal(failed.next, "Ask your host to check the failure and run another backup.");
  assert.deepEqual(failed.action, { label: "Open Backups", to: tabs(2)[2] });
  assert.ok(customerMayOpen(failed.action.to));
  assert.deepEqual(m.primary, { label: "Open Backups", to: tabs(2)[2], source: "attention" });
  assert.doesNotMatch(words(m), adminScreens);
  assert.equal(m.allClear, false);

  // The host by its name; a reason in the server's words is said in the customer's.
  const named = customer([worked(1, "bakery.example.com"), failing(2, "shop.example.com", { last_backup: failedRun("The backup storage is full. Ask whoever runs this server to free space.") })], { hostName: "HostLelo" }).attention[0];
  assert.equal(named.next, "Ask HostLelo (your host) to check the failure and run another backup.");
  assert.match(named.detail, /The backup storage is full\. Ask HostLelo \(your host\) to free space\.$/);
  assert.doesNotMatch(named.detail, /whoever runs/);
  // The backup tools could not run (restic missing or not the expected
  // version): the night's backup failed, and the server says so in plain words.
  const tools = customer([failing(2, "shop.example.com", { last_backup: failedRun("The server's backup tools could not run, so nothing was backed up.") })]);
  assert.deepEqual([tools.attention.map((a) => a.id), tools.allClear], [[`backup-${id(2)}`], false]);

  // Not listed: a last backup that worked last night, and a partly deleted
  // website (no hosting account, so its own item instead). An old one, or
  // none at all, has its own item (below).
  assert.deepEqual(customer([worked(1, "bakery.example.com"), worked(2, "shop.example.com", { last_backup: workedRun("2026-11-30T02:31:00Z") })]).attention, []);
  assert.deepEqual(customer([failing(3, "garden.example.com", { state: "partly_deleted", usage: undefined, limits: undefined })]).attention.map((a) => a.id), [`deleted-${id(3)}`]);
  assert.deepEqual(customer([own(3, "garden.example.com", { state: "partly_deleted", usage: undefined, limits: undefined, last_backup: undefined })]).attention.map((a) => a.id), [`deleted-${id(3)}`]);
  // Without the Backups tab's route the item stays, with no button: who to ask is in its next step.
  const noTab = customer(websites, { can: (route) => can(route) && route !== "GET /api/v1/websites/sites/{account_id}/backups" });
  assert.deepEqual([noTab.attention[0].id, noTab.attention[0].action], [`backup-${id(2)}`, undefined]);
  assert.equal(noTab.attention[0].next, failed.next);
  const suspended = customer([failing(2, "shop.example.com", { state: "suspended", last_backup: { ...failedRun(), actor: "local-operator" } })]);
  assert.equal(suspended.attention.find((item) => item.id === failed.id)?.next, failed.next);
});

test("a failed backup ranks with what is broken now: after a website's state, before what needs a look soon", () => {
  const m = customer([worked(1, "bakery.example.com", { state: "suspended" }), failing(2, "shop.example.com"), failing(3, "cafe.example.com", { usage: usage(4.2 * gib, 5 * gib) }), worked(4, "deli.example.com", { usage: usage(4.8 * gib, 5 * gib) })]);
  assert.deepEqual(m.attention.map((a) => a.id), [`suspended-${id(1)}`, `backup-${id(3)}`, `disk-${id(4)}`, `backup-${id(2)}`, `disk-${id(3)}`]);
});

test("the website the attention list leads with comes first, so Home's tools open it until the customer picks another", () => {
  // Two running websites; only shop needs attention. By name alone bakery would come first.
  const websites = [own(1, "bakery.example.com"), own(2, "shop.example.com", { https: { on: false, not_after: "" } })];
  const m = customer(websites);
  assert.deepEqual(m.attention.map((a) => a.id), [`cert-${id(2)}`]);
  assert.deepEqual(m.sites.map((s) => s.domain), ["shop.example.com", "bakery.example.com"]);
  const order = m.sites.map((s) => s.id);
  assert.equal(shellTools.pickWorkingSite(order, null), id(2), "nothing picked yet: the tools open the website the items are about");
  assert.equal(shellTools.pickWorkingSite(order, id(1)), id(1), "the customer's own pick stays");
  // Usage follows the same order.
  assert.deepEqual(m.usage.map((u) => u.domain), ["shop.example.com", "bakery.example.com"]);
  // A failed backup counts too, from the same answer as the rest; with
  // nothing listed, the list's own order (state, then name) stays.
  assert.equal(customer([worked(1, "bakery.example.com"), failing(2, "shop.example.com")]).sites[0].domain, "shop.example.com");
  assert.deepEqual(customer([own(2, "shop.example.com"), own(1, "bakery.example.com")]).sites.map((s) => s.domain), ["bakery.example.com", "shop.example.com"]);
  // The worst item decides: a suspended website comes before one with a failed backup.
  const both = customer([worked(1, "bakery.example.com", { state: "suspended" }), failing(2, "shop.example.com")]);
  assert.deepEqual(both.sites.map((s) => s.domain), ["bakery.example.com", "shop.example.com"]);
});

test("Nothing needs attention: from the one answer of the website list, when it lists nothing", () => {
  const quiet = [worked(1, "bakery.example.com"), own(2, "shop.example.com")];
  assert.deepEqual([customer(quiet).attention, customer(quiet).allClear], [[], true]);
  // A failed backup, or a partly deleted website, is listed: not all clear.
  assert.equal(customer([...quiet, failing(3, "cafe.example.com")]).allClear, false);
  const withGarden = customer([...quiet, own(3, "garden.example.com", { state: "partly_deleted", usage: undefined, limits: undefined })]);
  assert.deepEqual([withGarden.attention.map((a) => a.id), withGarden.allClear], [[`deleted-${id(3)}`], false]);
  // While the list loads there is nothing to say yet.
  assert.equal(home.customerHome({ can, now }).allClear, false);
});

// ---- A website not backed up for over 2 days, or never ---------------------------
//
// The rule is the Backups page's and the website Overview's (backupDaysOld
// in site-page.ts: the last backup ended more than recentBackupHours ago),
// and their words: "not backed up for over 2 days", "The last backup is 3
// days old, …", "No backup yet". A website with no backup waits for its
// first nightly backup by their one rule (awaitsFirstNightly in
// site-page.ts), as the server says in the Websites list
// (waits_first_nightly: the nightly backup takes it, none of it has ended,
// backup storage is set up and the nightly backups are on time). Both
// Homes read it there; a server older than it does not send it, and both
// keep the rule they had: made less than recentBackupHours ago.

const view = await import(viewURL);
const pageModule = await import(sitePageURL);
const formatModule = await import(formatURL);
const dateOf = (iso) => formatModule.formatDateTime(iso, "date");
const idsOf = (m) => m.attention.map((a) => a.id);
const itemIn = (m, key) => m.attention.find((a) => a.id === key);
const backupItem = (m, n) => m.attention.find((a) => a.id === `backup-${id(n)}`);

test("a customer's website whose last backup succeeded more than 2 days ago is named, with when, who can act and its Backups tab", () => {
  assert.equal(backupsApi.recentBackupHours, 48);
  const old = (finished) => customer([worked(1, "bakery.example.com"), worked(2, "shop.example.com", { last_backup: workedRun(finished) })]);
  const m = old("2026-11-28T02:31:00Z");
  assert.deepEqual(m.attention.map((a) => a.id), [`backup-${id(2)}`]);
  const item = backupItem(m, 2);
  assert.equal(item.tone, "warning");
  assert.equal(item.title, "shop.example.com: not backed up for over 2 days");
  assert.equal(item.detail, `The last backup is 3 days old, ${backupsApi.formatWhen("2026-11-28T02:31:00Z")}.`);
  // A customer cannot back up itself: only its host can.
  assert.equal(item.next, "Only your host can run a backup now. Contact your host.");
  assert.deepEqual(item.action, { label: "Open Backups", to: tabs(2)[2] });
  assert.deepEqual(m.primary, { label: "Open Backups", to: tabs(2)[2], source: "attention" });
  assert.equal(m.allClear, false);
  assert.doesNotMatch(words(m), adminScreens);
  for (const to of addresses(m)) assert.ok(customerMayOpen(to), to);
  // The edge: exactly 48 hours is still recent; a minute more is not, and says "2 days".
  assert.deepEqual(old("2026-11-29T12:00:00Z").attention, []);
  assert.equal(backupItem(old("2026-11-29T11:59:00Z"), 2).detail, `The last backup is 2 days old, ${backupsApi.formatWhen("2026-11-29T11:59:00Z")}.`);
  // The host by its name.
  assert.equal(backupItem(customer([worked(2, "shop.example.com", { last_backup: workedRun("2026-11-28T02:31:00Z") })], { hostName: "HostLelo" }), 2).next,
    "Only HostLelo (your host) can run a backup now. Contact HostLelo (your host).");
  // A suspended website is still backed up every night, so it is named too.
  assert.ok(backupItem(customer([worked(2, "shop.example.com", { state: "suspended", last_backup: workedRun("2026-11-28T02:31:00Z") })]), 2));
  // Without the Backups tab's route: the item stays, with no button.
  const noTab = customer([worked(2, "shop.example.com", { last_backup: workedRun("2026-11-28T02:31:00Z") })], { can: (route) => can(route) && route !== "GET /api/v1/websites/sites/{account_id}/backups" });
  assert.equal(backupItem(noTab, 2).action, undefined);
});

// Finding 4: the list's last_backup is the panel's own record of its backup
// jobs and "says nothing of the backups kept there" (Website.LastBackup in
// internal/api/websites.go), so Home says what it knows: no record of a
// backup. The website's Backups tab lists the backups kept; a customer
// looks there, and contacts its host when none is listed.
test("a customer's website the panel has no backup record of is named once it is no longer new; its Backups tab says whether any is kept", () => {
  const none = (n, domain, change = {}) => own(n, domain, { last_backup: undefined, ...change });
  const m = customer([worked(1, "bakery.example.com"), none(3, "cafe.example.com")]);
  assert.deepEqual(m.attention.map((a) => a.id), [`backup-${id(3)}`]);
  const item = backupItem(m, 3);
  assert.equal(item.tone, "warning");
  assert.equal(item.title, "cafe.example.com: no backup yet");
  assert.equal(item.detail, "The panel has no record of a backup of it.");
  assert.equal(item.detail, view.noBackupRecord, "website-view.ts's words");
  assert.doesNotMatch(`${item.detail} ${item.next}`, /nothing to restore|There is no backup|Only your host can set up backups/);
  assert.equal(item.next, "Check its Backups tab. If no backup is listed there, contact your host.");
  assert.deepEqual(item.action, { label: "Open Backups", to: tabs(3)[2] });
  // Without the Backups tab's route: who to ask.
  const noTab = customer([none(3, "cafe.example.com")], { can: (route) => can(route) && route !== "GET /api/v1/websites/sites/{account_id}/backups" });
  assert.deepEqual([backupItem(noTab, 3).action, backupItem(noTab, 3).next], [undefined, "Ask your host whether it is backed up."]);
  assert.equal(m.allClear, false);
  // Backup storage not set up: every website is named, not "Nothing needs attention".
  const off = customer([none(1, "bakery.example.com"), none(2, "shop.example.com")]);
  assert.deepEqual([off.attention.map((a) => a.id), off.allClear], [[`backup-${id(1)}`, `backup-${id(2)}`], false]);
  // The server says whether a website waits for its first nightly backup
  // (waits_first_nightly in the Websites list), however long ago it was
  // made: waiting, it is not named; not waiting (the nightly backups are
  // late, or no backup storage was found at night), it is, however new.
  assert.deepEqual(customer([none(4, "new.example.com", { created_at: "2026-11-20T00:00:00Z", waits_first_nightly: true })]).attention, []);
  assert.deepEqual(customer([none(4, "new.example.com", { created_at: "2026-11-20T00:00:00Z", waits_first_nightly: true })]).allClear, true);
  assert.deepEqual(customer([none(4, "new.example.com", { created_at: "2026-12-01T11:00:00Z", waits_first_nightly: false })]).attention.map((a) => a.id), [`backup-${id(4)}`]);
  const stopped = customer([none(1, "bakery.example.com", { waits_first_nightly: false }), none(2, "shop.example.com", { created_at: "2026-12-01T11:00:00Z", waits_first_nightly: false })]);
  assert.deepEqual([stopped.attention.map((a) => a.id), stopped.allClear], [[`backup-${id(1)}`, `backup-${id(2)}`], false]);
  // A server older than the flag: the one rule (site-page.ts) keeps the
  // 48-hour rule: made less than recentBackupHours ago.
  assert.equal(pageModule.awaitsFirstNightly(undefined, "2026-11-29T12:00:01Z", now), true);
  assert.deepEqual(customer([none(4, "new.example.com", { created_at: "2026-11-29T12:00:01Z" })]).attention, []);
  assert.deepEqual(customer([none(4, "new.example.com", { created_at: "2026-11-29T12:00:01Z" })]).allClear, true);
  assert.equal(pageModule.awaitsFirstNightly(undefined, "2026-11-29T11:59:00Z", now), false);
  assert.deepEqual(customer([none(4, "new.example.com", { created_at: "2026-11-29T11:59:00Z" })]).attention.map((a) => a.id), [`backup-${id(4)}`]);
  // The host by its name, in every sentence.
  const named = backupItem(customer([none(3, "cafe.example.com")], { hostName: "HostLelo" }), 3);
  assert.equal(named.next, "Check its Backups tab. If no backup is listed there, contact HostLelo (your host).");
  // A failed last backup keeps its own item; a partly deleted website has none.
  assert.equal(backupItem(customer([failing(3, "cafe.example.com")]), 3).title, "cafe.example.com: the last backup failed");
});

test("a website's old or missing backup needs a look soon: after what is broken now", () => {
  const m = customer([worked(1, "bakery.example.com", { last_backup: workedRun("2026-11-28T02:31:00Z") }), failing(2, "shop.example.com"), own(3, "cafe.example.com", { last_backup: undefined }), worked(4, "deli.example.com", { usage: usage(4.2 * gib, 5 * gib) })]);
  assert.deepEqual(m.attention.map((a) => a.id), [`backup-${id(2)}`, `backup-${id(1)}`, `backup-${id(3)}`, `disk-${id(4)}`]);
});

test("Home, the website Overview and the Backups page name the same old backups, in the same words", () => {
  const finishes = ["2026-12-01T02:31:00Z", "2026-11-29T12:00:00Z", "2026-11-29T11:59:00Z", "2026-11-28T02:31:00Z", "2026-11-20T02:31:00Z"];
  const websites = finishes.map((finished, i) => worked(i + 1, `w${i + 1}.example.com`, { last_backup: workedRun(finished) }));
  const named = customer(websites).attention.filter((a) => a.id.startsWith("backup-")).map((a) => a.title.split(":")[0]);
  // The Backups page's list (GET /api/v1/backups/storage websites), from the same record.
  const storageAnswer = storage({ websites: websites.map((w) => ({ account_id: w.account_id, domain: w.domain, status: "succeeded", finished_at: w.last_backup.finished_at, actor: "scheduler", reason: "", next: "", technical: "" })) });
  const page = backupStatus.backupStatus(storageAnswer, now);
  assert.deepEqual(named, page.old.map((o) => o.domain));
  assert.deepEqual(named, ["w3.example.com", "w4.example.com", "w5.example.com"]);
  assert.match(page.line, /not backed up for over 2 days/);
  // The Overview's checklist line and header light. The Overview names the
  // reader's zone when the server's clock differs; Home, which does not read
  // the server's zone, does not, so here both run on the reader's clock.
  const readerZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  for (const w of websites) {
    const backups = { configured: true, ready: true, domain: w.domain, revision: 1, nightly_at: "02:30", timezone: readerZone, running: null, last_backup: w.last_backup, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "" };
    const line = pageModule.healthChecklist({ ...w, php_versions: ["8.3"] }, { failed: true }, { data: backups, failed: false }, now).find((l) => l.id === "backups");
    const item = backupItem(customer([w]), Number.parseInt(w.account_id, 16));
    assert.equal(line.state === "attention", Boolean(item), w.domain);
    assert.equal(view.backupFact(backups, false, now).tone === "attention", Boolean(item), w.domain);
    if (item) assert.ok(line.detail.startsWith(item.detail), `${line.detail} | ${item.detail}`);
  }
});

// ---- A certificate not renewed: why, in Domains and SSL's words ----------------------
//
// Home names the cause the website's Domains and SSL tab names
// (renewalNotice in dns-help.ts): certificates not set up on this server,
// when any website's alias says so; the website's folder when it was
// changed; otherwise that the panel does not show why and DNS is the most
// common cause. Home lists a certificate not renewed only for a website
// that runs, so a suspended one, which the panel does not renew, is not
// among them.

const renewal = (change = {}) => dns.renewalNotice({ domain: "forge.example.com", day: "10 Dec 2026", daysLeft: 9, copied: false, canCheck: false, address: { state: "unknown" }, admin: false, ...change });

test("a customer's certificate not renewed: the most common cause, where to check and that the panel tries again within 6 hours", () => {
  const m = customer([own(8, "forge.example.com", { https: { on: true, not_after: "2026-12-10T00:00:00Z" } })]);
  const item = m.attention.find((a) => a.id === `cert-${id(8)}`);
  assert.equal(item.title, "forge.example.com: certificate not renewed");
  // The notice's cause, said of "your website": a customer's Home names no server.
  assert.equal(item.detail, `It ends ${dateOf("2026-12-10T00:00:00Z")}. The panel does not show why. The most common cause is that forge.example.com no longer points at your website.`);
  assert.deepEqual(renewal().cause, dns.renewalCause("forge.example.com", false), "the tab's notice says it with renewalCause");
  assert.ok(item.detail.endsWith(dns.plain(dns.renewalCause("forge.example.com", false, "your website"))), "the notice's cause");
  assert.equal(item.next, "Check in Domains and SSL that forge.example.com still points at your website. If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate. If it already points here, contact your host now: only they can see why.");
  assert.ok(item.next.endsWith(renewal().after), "the notice's next words");
  assert.deepEqual(item.action, { label: "Open Domains and SSL", to: tabs(8)[3] });
  assert.doesNotMatch(`${item.detail} ${item.next}`, /a month before|every few hours|within a day|this server/);
  // A certificate copied from the old server: it still points there.
  const copied = customer([own(8, "forge.example.com", { https: { on: true, not_after: "2026-12-10T00:00:00Z", source: "copied" } })]).attention[0];
  assert.match(copied.detail, /The most common cause is that forge\.example\.com still points at the old server\.$/);
  // The host by its name.
  const named = customer([own(8, "forge.example.com", { https: { on: true, not_after: "2026-12-10T00:00:00Z" } })], { hostName: "HostLelo" }).attention[0];
  assert.match(named.next, /contact HostLelo \(your host\) now: only they can see why\.$/);
  // Without Domains and SSL: who to ask.
  const noTab = customer([own(8, "forge.example.com", { https: { on: true, not_after: "2026-12-10T00:00:00Z" } })], { can: (route) => can(route) && route !== "GET /api/v1/websites/sites/{account_id}" });
  assert.equal(noTab.attention.find((a) => a.id === `cert-${id(8)}`).next, "Contact your host.");
});

// One cause, one step: a changed folder stops the certificate as well, and
// what puts the folder back is the folder's own item's step (folderChanged
// in site-page.ts): Files renames or moves another folder to public_html,
// so one that was only renamed or moved goes back, and the panel then
// tries again. Files never changes public_html itself, and only an admin
// can use the folder as it is now, so otherwise the customer contacts its
// host and tells them what changed. The Domains tab's notice says the same.
test("expired certificates point to the changed folder before suggesting DNS", () => {
  const expired = { site_folder_changed: true, https: { on: true, not_after: "2026-11-20T00:00:00Z" } };
  const admin = home.homeModel({ ...ready, websites: ok([site(1, expired)]) }).attention.find(a => a.id === `cert-${id(1)}`);
  assert.match(admin.action.to, /\/settings$/);
  assert.match(admin.detail, /folder/);
  const website = own(1, "shop.example.com", expired);
  const notice = customer([website]).attention.find(a => a.id === `cert-${id(1)}`);
  assert.match(notice.action.to, /\/files$/);
  assert.doesNotMatch(notice.next, /every few hours|Settings/);
  const limited = customer([website], { can: route => can(route) && !route.endsWith("/files") }).attention.find(a => a.id === `cert-${id(1)}`);
  assert.equal(limited.action, undefined);
  assert.match(limited.next, /host/);
});

test("a customer's certificate not renewed while the website's folder is changed: the folder is the cause, with the folder's step", () => {
  const ending = { site_folder_changed: true, https: { on: true, not_after: "2026-12-10T00:00:00Z" } };
  const m = customer([own(6, "atelier.example.com", ending)]);
  const item = m.attention.find((a) => a.id === `cert-${id(6)}`);
  assert.equal(item.tone, "warning");
  assert.equal(item.detail, `It ends ${dateOf("2026-12-10T00:00:00Z")}. The website's folder, public_html, was renamed, replaced or removed, or its permissions changed, so the panel cannot install a new certificate.`);
  assert.ok(item.detail.endsWith(dns.plain(renewal({ folderChanged: true }).cause)));
  assert.equal(item.next, "Next step: if it was only renamed or moved, put it back in Files: move it to the home folder if it is inside another folder, then rename it to public_html. Otherwise, contact your host before then, and tell them the website's folder, public_html, was changed. Then the panel tries again by itself, within a week.");
  assert.equal(item.next, `${dns.plain(renewal({ folderChanged: true, canFiles: true }).next)} ${renewal({ folderChanged: true, canFiles: true }).after}`);
  assert.ok(item.next.includes(dns.folderBack.replace(/^I/, "i")));
  assert.equal(pageModule.folderChanged.renameBack, dns.folderBack, "the folder item's words");
  assert.deepEqual(item.action, { label: "Open Files", to: `/websites/sites/${id(6)}/files` });
  assert.doesNotMatch(`${item.detail} ${item.next}`, /points at|6 hours|Settings/);
  // The folder's own item is still there, first, with Files, where a renamed folder goes back.
  assert.deepEqual(m.attention.map((a) => a.id), [`folder-${id(6)}`, `cert-${id(6)}`]);
  assert.deepEqual(m.attention[0].action, { label: "Open Files", to: `/websites/sites/${id(6)}/files` });
  // The host by its name.
  const named = customer([own(6, "atelier.example.com", ending)], { hostName: "HostLelo" }).attention.find((a) => a.id === `cert-${id(6)}`);
  assert.match(named.next, /Otherwise, contact HostLelo \(your host\) before then, and tell them/);
  // A login that cannot open Files: only its host, with no link.
  const noFiles = customer([own(6, "atelier.example.com", ending)], { can: (route) => can(route) && route !== "GET /api/v1/websites/sites/{account_id}/files" }).attention.find((a) => a.id === `cert-${id(6)}`);
  assert.equal(noFiles.next, "Next step: contact your host before then, and tell them the website's folder, public_html, was changed. Then the panel tries again by itself, within a week.");
  assert.equal(noFiles.action, undefined);
});

test("the admin's certificate not renewed: the folder is the cause when it changed, with the website's Settings; otherwise DNS, with Domains and SSL", () => {
  const ending = { https: { on: true, not_after: "2026-12-10T00:00:00Z" } };
  const dnsItem = home.homeModel({ ...ready, websites: ok([site(3, ending)]) }).attention.find((a) => a.id === `cert-${id(3)}`);
  assert.equal(dnsItem.title, "site3.example.com: certificate not renewed");
  assert.equal(dnsItem.detail, `Ends ${dateOf("2026-12-10T00:00:00Z")}. The panel does not show why. The most common cause is that site3.example.com no longer points at this server. If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate.`);
  assert.ok(dnsItem.detail.includes(dns.plain(renewal({ domain: "site3.example.com", admin: true }).cause)));
  assert.ok(renewal({ admin: true }).after.startsWith(dns.renewalRetry), "the notice's own retry sentence");
  assert.ok(dnsItem.detail.endsWith(dns.renewalRetry));
  assert.deepEqual(dnsItem.action, { label: "Open Domains and SSL", to: `/websites/sites/${id(3)}/domains` });
  const folder = home.homeModel({ ...ready, websites: ok([site(3, { ...ending, site_folder_changed: true })]) }).attention.find((a) => a.id === `cert-${id(3)}`);
  assert.equal(folder.detail, `Ends ${dateOf("2026-12-10T00:00:00Z")}. The website's folder was changed from inside the hosting account, so the panel cannot install a new certificate. Next step: fix the folder on the website's Settings tab.`);
  const notice = renewal({ domain: "site3.example.com", admin: true, folderChanged: true });
  assert.ok(folder.detail.endsWith(`${dns.plain(notice.cause)} ${dns.plain(notice.next)}`));
  assert.deepEqual(folder.action, { label: "Open Settings", to: `/websites/sites/${id(3)}/settings` });
  for (const item of [dnsItem, folder]) assert.doesNotMatch(item.detail, /a month before|every few hours|within a day/);
});

// Finding 1: with no --acme-email the panel has no certificate manager
// (cmd/sifruno/main.go) and never renews; a certificate copied from an old
// server is "not renewed here" (internal/wizard/migrate.go). The list says
// so only through an alias with https "off" (websiteAliases in
// internal/api/websites_domains.go), and the setting is the server's, so
// Home asks it of every website it lists: one website's alias tells it for
// all. Where no website has such an alias, Home cannot tell, and keeps the
// most common cause.
const offAlias = [{ name: "www.example.net", https: "off" }];
test("the admin's certificate not renewed: certificates not set up on this server are the cause, for every website, when any website's alias says so", () => {
  const ending = { https: { on: true, not_after: "2026-12-10T00:00:00Z" } };
  // The website whose certificate ends has no alias; another website's alias says "off".
  const m = home.homeModel({ ...ready, websites: ok([site(3, ending), site(4, { aliases: offAlias })]) });
  const item = m.attention.find((a) => a.id === `cert-${id(3)}`);
  const notice = renewal({ domain: "site3.example.com", admin: true, certificatesOff: true });
  assert.equal(item.title, "site3.example.com: certificate not renewed");
  assert.equal(item.detail, `Ends ${dateOf("2026-12-10T00:00:00Z")}. Certificates are not set up on this server, so the panel cannot renew it. Next step: set up certificates on this server before then. The panel then renews it by itself.`);
  assert.equal(item.detail, `Ends ${dateOf("2026-12-10T00:00:00Z")}. ${dns.plain(notice.cause)} ${dns.plain(notice.next)}`);
  // Domains and SSL shows the installer's command (the notice's after and command).
  assert.deepEqual(item.action, { label: "Open Domains and SSL", to: `/websites/sites/${id(3)}/domains` });
  assert.doesNotMatch(item.detail, /6 hours|most common cause|points at|Settings/);
  // The folder changed as well: certificates being off is still the cause.
  const folder = home.homeModel({ ...ready, websites: ok([site(3, { ...ending, site_folder_changed: true, aliases: offAlias })]) }).attention.find((a) => a.id === `cert-${id(3)}`);
  assert.match(folder.detail, /Certificates are not set up on this server/);
  assert.deepEqual(folder.action, { label: "Open Domains and SSL", to: `/websites/sites/${id(3)}/domains` });
  // No website has an alias that says so: it cannot be told, and the most common cause stays.
  for (const aliases of [[], [{ name: "www.site4.example.com", https: "on" }]]) {
    const dnsItem = home.homeModel({ ...ready, websites: ok([site(3, ending), site(4, { aliases })]) }).attention.find((a) => a.id === `cert-${id(3)}`);
    assert.match(dnsItem.detail, /The most common cause is that site3\.example\.com no longer points at this server\./, JSON.stringify(aliases));
  }
});

test("a customer's certificate not renewed: certificates not set up, said of its website's server, and only its host can act", () => {
  const ending = { https: { on: true, not_after: "2026-12-10T00:00:00Z" } };
  const m = customer([own(8, "forge.example.com", ending), own(9, "deli.example.com", { aliases: offAlias })]);
  const item = m.attention.find((a) => a.id === `cert-${id(8)}`);
  assert.equal(item.title, "forge.example.com: certificate not renewed");
  // The notice's words: a customer's name "your website's server", on its Home as on the tab.
  assert.equal(item.detail, `It ends ${dateOf("2026-12-10T00:00:00Z")}. Certificates are not set up on your website's server, so the panel cannot renew it.`);
  assert.equal(dns.certificatesOffCause(dns.customerServer), dns.plain(renewal({ certificatesOff: true }).cause));
  assert.ok(item.detail.endsWith(dns.certificatesOffCause("your website's server")));
  assert.equal(item.next, "Contact your host before then. Only your host can set up certificates on your website's server.");
  assert.equal(`Next step: ${dns.certificatesOffContact(undefined, dns.customerServer)}`, dns.plain(renewal({ certificatesOff: true }).next), "the notice's step");
  assert.equal(item.action, undefined, "only its host can act: no link");
  assert.doesNotMatch(words(m), adminScreens);
  assert.doesNotMatch(`${item.detail} ${item.next}`, /6 hours|most common cause|points at|install/);
  const named = customer([own(8, "forge.example.com", { ...ending, aliases: offAlias })], { hostName: "HostLelo" }).attention.find((a) => a.id === `cert-${id(8)}`);
  assert.equal(named.next, "Contact HostLelo (your host) before then. Only HostLelo (your host) can set up certificates on your website's server.");
  // No alias that says so: the most common cause stays.
  assert.match(customer([own(8, "forge.example.com", ending)]).attention[0].detail, /The most common cause is that forge\.example\.com no longer points at your website\./);
});

// The server says whether it has a certificate manager
// (certificates_set_up in the Websites list, the same for every website),
// so a website with no certificate is not promised one that will never
// come: the admin is told to set certificates up, with the installer; a
// customer, that only its host can. A server before the field is read by
// its aliases, as above.
const noCertificate = { https: { on: false, not_after: "" } };
const coveredAlias = (domain) => [{ name: `www.${domain}`, https: "on" }];
test("the admin's website with no certificate while certificates are not set up on this server: why, and the installer, not a promise", () => {
  // One website has every alias covered, the other none; the server says certificates are not set up.
  const m = home.homeModel({ ...ready, websites: ok([site(1, { certificates_set_up: false, aliases: coveredAlias("site1.example.com") }), site(2, { ...noCertificate, certificates_set_up: false })]) });
  const item = m.attention.find((a) => a.id === "no-certificate");
  assert.equal(item.title, "site2.example.com has no certificate");
  // Why, then the installer's step as the Domains tab's notice shows it,
  // its command in a block of its own (Home.tsx).
  assert.equal(item.detail, "Certificates are not set up on this server, so the panel cannot get one.");
  assert.equal(item.detail, dns.certificatesOffNone());
  assert.deepEqual(item.install, dns.certificatesSetUp);
  assert.deepEqual(item.action, { label: "Open Domains and SSL", to: `/websites/sites/${id(2)}/domains` });
  assert.doesNotMatch(item.detail, /comes once|points here/);
  // Several websites: "any", not "one", and the list.
  const many = home.homeModel({ ...ready, websites: ok([site(1, { ...noCertificate, certificates_set_up: false }), site(2, { ...noCertificate, certificates_set_up: false })]) }).attention.find((a) => a.id === "no-certificate");
  assert.deepEqual([many.title, many.detail, many.install, many.action], ["2 websites have no certificate", "Certificates are not set up on this server, so the panel cannot get any.", dns.certificatesSetUp, { label: "Open Websites", to: "/websites" }]);
  assert.equal(many.detail, dns.certificatesOffNone("this server", 2));
  // Get started's Always use HTTPS agrees: it promises no certificate either.
  const step = m.setup.steps.find((s) => s.id === "always-https");
  assert.equal(step.state, "todo");
  assert.match(step.status, /Certificates are not set up on this server, so the panel cannot get one\.$/);
  assert.doesNotMatch(step.status, /once its certificate comes|by itself/);
  // Certificates set up, or an older server that cannot tell: it comes once the domain points here.
  for (const change of [{ certificates_set_up: true }, {}]) {
    const set = home.homeModel({ ...ready, websites: ok([site(2, { ...noCertificate, ...change })]) }).attention.find((a) => a.id === "no-certificate");
    assert.equal(set.detail, "It comes once the domain points here.", JSON.stringify(change));
    assert.equal(set.install, undefined, JSON.stringify(change));
  }
  // An older server: another website's alias that says off tells it.
  const older = home.homeModel({ ...ready, websites: ok([site(1, { aliases: offAlias }), site(2, noCertificate)]) }).attention.find((a) => a.id === "no-certificate");
  assert.deepEqual([older.detail, older.install], [item.detail, item.install]);
  // A certificate not renewed, on a website with no alias: the server's word is enough.
  const ending = home.homeModel({ ...ready, websites: ok([site(3, { https: { on: true, not_after: "2026-12-10T00:00:00Z" }, certificates_set_up: false })]) }).attention.find((a) => a.id === `cert-${id(3)}`);
  assert.match(ending.detail, /Certificates are not set up on this server, so the panel cannot renew it\./);
  // An expired certificate is not renewed either.
  const expired = home.homeModel({ ...ready, websites: ok([site(2, { https: { on: true, not_after: "2026-11-20T00:00:00Z" }, certificates_set_up: false })]) }).attention.find((a) => a.id === `cert-${id(2)}`);
  assert.equal(expired.detail, `Ended ${dateOf("2026-11-20T00:00:00Z")}. ${dns.certificatesOffCause()}`);
  assert.equal(home.homeModel({ ...ready, websites: ok([site(2, { https: { on: true, not_after: "2026-11-20T00:00:00Z" }, certificates_set_up: true })]) }).attention.find((a) => a.id === `cert-${id(2)}`).detail, `Ended ${dateOf("2026-11-20T00:00:00Z")}`);
});

test("a changed folder blocks a first certificate on customer Home before DNS advice", () => {
  const site = own(7, "depot.example.com", { ...noCertificate, site_folder_changed: true, certificates_set_up: true });
  const item = customer([site]).attention.find(entry => entry.id === `cert-${id(7)}`);
  assert.match(item.detail, /public_html/);
  assert.doesNotMatch(item.next, /DNS|comes by itself|within a day/);
  assert.match(item.next, /host/);
});

test("a customer's website with no certificate while certificates are not set up: why, and only its host can act", () => {
  const off = { ...noCertificate, certificates_set_up: false };
  const m = customer([own(7, "depot.example.com", off), own(8, "forge.example.com", { certificates_set_up: false, aliases: coveredAlias("forge.example.com") })]);
  const item = m.attention.find((a) => a.id === `cert-${id(7)}`);
  assert.equal(item.title, "depot.example.com has no certificate");
  assert.equal(item.detail, "Visitors cannot open the website over https:// without a security warning. Certificates are not set up on your website's server, so the panel cannot get one.");
  assert.ok(item.detail.endsWith(dns.certificatesOffNone("your website's server")));
  assert.equal(item.next, "Contact your host. Only your host can set up certificates on your website's server.");
  assert.equal(item.action, undefined, "only its host can act: no link");
  assert.doesNotMatch(`${item.detail} ${item.next}`, /comes by itself|within a day|Point |install/);
  assert.doesNotMatch(words(m), adminScreens);
  // The website whose certificate covers it all has no item.
  assert.equal(m.attention.some((a) => a.id === `cert-${id(8)}`), false);
  assert.equal(customer([own(7, "depot.example.com", off)], { hostName: "HostLelo" }).attention[0].next, "Contact HostLelo (your host). Only HostLelo (your host) can set up certificates on your website's server.");
  // Set up, or an older server that cannot tell: as before.
  for (const change of [{ certificates_set_up: true }, {}]) {
    assert.match(customer([own(7, "depot.example.com", { ...noCertificate, ...change })]).attention[0].next, /^Point depot\.example\.com at your website/, JSON.stringify(change));
  }
  // An expired certificate is not renewed either.
  const expired = customer([own(7, "depot.example.com", { https: { on: true, not_after: "2026-11-20T00:00:00Z" }, certificates_set_up: false })]).attention[0];
  assert.equal(expired.detail, `It ended ${dateOf("2026-11-20T00:00:00Z")}, so browsers warn visitors who open the website over https://. ${dns.certificatesOffCause("your website's server")}`);
  assert.deepEqual([expired.next, expired.action], [item.next, undefined]);
  assert.doesNotMatch(expired.next, /every few hours/);
});

// A changed folder (site_folder_changed): Files renames another folder to
// public_html, so one that was only renamed or moved goes back; Files never
// changes public_html itself or the home, and using the folder as it is
// now is the admin's. The website's Overview says the same
// (folderChanged in site-page.ts).
test("a customer's changed folder: rename it back in Files if it was only renamed; only its host can use the folder as it is now", () => {
  const m = customer([own(6, "atelier.example.com", { site_folder_changed: true })]);
  const item = m.attention.find((a) => a.id === `folder-${id(6)}`);
  assert.equal(item.detail, "public_html in the website's home folder was renamed, replaced or removed, or its permissions changed, so the website may not load.");
  assert.equal(item.next, "If it was only renamed or moved, put it back in Files: move it to the home folder if it is inside another folder, then rename it to public_html. Only your host can make the website use public_html as it is now.");
  assert.equal(item.next, `${pageModule.folderChanged.renameBack} ${yourHost.onlyYourHostCan(pageModule.folderChanged.hostCan)}`);
  assert.deepEqual(item.action, { label: "Open Files", to: tabs(6)[0] });
  const named = customer([own(6, "atelier.example.com", { site_folder_changed: true })], { hostName: "HostLelo" }).attention[0];
  assert.match(named.next, /Only HostLelo \(your host\) can make the website use public_html as it is now\.$/);
  // A login without Files: only its host.
  const noFiles = customer([own(6, "atelier.example.com", { site_folder_changed: true })], { can: (route) => can(route) && route !== "GET /api/v1/websites/sites/{account_id}/files" }).attention[0];
  assert.deepEqual([noFiles.action, noFiles.next], [undefined, "Only your host can make the website use public_html as it is now. Contact your host."]);
  assert.doesNotMatch(words(m), adminScreens);
});

// Finding 5: the nightly backup takes only active and suspended websites
// (liveSites in internal/sitebackups/manager.go), and Back up now answers
// 503 for a hosting account that needs a check (backupReadySite in
// internal/api/backups.go), so "Back it up from its Backups tab" cannot be
// done for it: Home leaves it out of the old and missing backups. It has
// its own item ("needs repair", "needs a check").
test("a website that needs a check is not named for its backup: the nightly backup skips it and Back up now refuses it", () => {
  const old = { last_backup: { ...lastNight, finished_at: "2026-11-25T02:31:00Z" } };
  for (const change of [old, { last_backup: undefined }]) {
    const m = home.homeModel({ ...ready, websites: ok([site(1), site(2, { state: "recovery_required", ...change })]) });
    assert.deepEqual(idsOf(m).filter((key) => key.startsWith("backup")), [], JSON.stringify(change));
    assert.ok(idsOf(m).includes(`site-${id(2)}`), "its own item");
    assert.equal(home.backupAge(site(2, { state: "recovery_required", ...change }), now), undefined);
    const c = customer([own(2, "cafe.example.com", { state: "recovery_required", ...change })]);
    assert.deepEqual(c.attention.map((a) => a.id), [`check-${id(2)}`], JSON.stringify(change));
  }
  // Active and suspended websites are backed up every night, so they are named.
  for (const state of ["active", "suspended"]) {
    assert.equal(home.backupAge(site(2, { state, ...old }), now)?.state, "old", state);
    assert.equal(home.backupAge(site(2, { state, last_backup: undefined }), now)?.state, "none", state);
  }
  // A state the panel does not know is not one the nightly backup takes.
  assert.equal(home.backupAge(site(2, { state: "something_new", ...old }), now), undefined);
});

test("the admin's Home names websites not backed up for over 2 days, and never backed up, while backup storage is set up", () => {
  const old = (n, finished = "2026-11-28T02:31:00Z") => site(n, { last_backup: { ...lastNight, finished_at: finished } });
  const never = (n, change = {}) => site(n, { last_backup: undefined, ...change });
  const m = home.homeModel({ ...ready, websites: ok([site(1), old(2), never(3), never(4, { created_at: "2026-12-01T00:00:00Z" })]) });
  assert.deepEqual(m.attention.map((a) => [a.id, a.tone, a.impact, a.source]), [["backup-old", "warning", "data", "home"], ["backup-never", "warning", "data", "home"]]);
  const [oldItem, neverItem] = m.attention;
  assert.equal(oldItem.title, "site2.example.com: not backed up for over 2 days");
  assert.equal(oldItem.detail, `The last backup is 3 days old, ${backupsApi.formatWhen("2026-11-28T02:31:00Z")}. Back it up from its Backups tab.`);
  assert.deepEqual(oldItem.action, { label: "Open its Backups tab", to: `/websites/sites/${id(2)}/backups` });
  assert.equal(neverItem.title, "site3.example.com: no backup yet");
  assert.equal(neverItem.detail, "The panel has no record of a backup of it. Back it up from its Backups tab.");
  assert.deepEqual(neverItem.action, { label: "Open its Backups tab", to: `/websites/sites/${id(3)}/backups` });
  assert.equal(m.allClear, false);
  // Several: one item each, named as the Backups page names them, with that page.
  const many = home.homeModel({ ...ready, websites: ok([old(1, "2026-11-27T02:31:00Z"), old(2), old(3, "2026-11-26T02:31:00Z"), old(4, "2026-11-25T02:31:00Z"), never(5), never(6)]) });
  const oldMany = itemIn(many, "backup-old");
  assert.equal(oldMany.title, "4 websites not backed up for over 2 days");
  assert.equal(oldMany.detail, "site1.example.com (4 days), site2.example.com (3 days), site3.example.com (5 days) and 1 more. Back each one up from its Backups tab.");
  assert.deepEqual(oldMany.action, { label: "Open Backups", to: "/server/backups" });
  const neverMany = itemIn(many, "backup-never");
  assert.equal(neverMany.title, "2 websites have no backup yet");
  assert.equal(neverMany.detail, "site5.example.com and site6.example.com. Back each one up from its Backups tab.");
  assert.deepEqual(neverMany.action, { label: "Open Backups", to: "/server/backups" });
  // Backup storage not set up: one item says no website is backed up, as before; none per website.
  const off = home.homeModel({ ...ready, backups: ok(storage({ configured: false, last_drill: null })), websites: ok([old(2), never(3)]) });
  assert.deepEqual(idsOf(off).filter((key) => key.startsWith("backup")), ["backups-off"]);
  assert.equal(itemIn(off, "backups-off").title, "No website is backed up");
  // Backup storage not read yet, or not readable: nothing said either way.
  for (const backups of [{ loading: true }, { error: "timed out" }]) {
    assert.deepEqual(idsOf(home.homeModel({ ...ready, backups, websites: ok([old(2), never(3)]) })).filter((key) => key.startsWith("backup")), []);
  }
  // A partly deleted website has no hosting account to back up; a failed backup is the server's checks' item.
  const quiet = home.homeModel({ ...ready, websites: ok([never(2, { state: "partly_deleted" }), site(3, { last_backup: { ...lastNight, status: "failed" } })]) });
  assert.deepEqual(idsOf(quiet).filter((key) => key.startsWith("backup")), []);
  // After what fails now: a failed restore test first.
  const drill = home.homeModel({ ...ready, backups: ok(storage({ last_drill: { ...storage().last_drill, passed: false } })), websites: ok([old(2)]) });
  assert.deepEqual(idsOf(drill), ["drill-failed", "backup-old"]);
});

test("the admin's Home and a customer's say the same of the same website's backup", () => {
  const websites = [site(1), site(2, { last_backup: { ...lastNight, finished_at: "2026-11-28T02:31:00Z" } }), site(3, { last_backup: undefined }), site(4, { last_backup: undefined, created_at: "2026-12-01T00:00:00Z" })];
  const admin = home.homeModel({ ...ready, websites: ok(websites) });
  const named = (n) => customer([websites[n - 1]]).attention.find((a) => a.id === `backup-${id(n)}`)?.title;
  assert.equal(named(2), itemIn(admin, "backup-old").title);
  assert.equal(named(3), itemIn(admin, "backup-never").title);
  assert.equal(named(1), undefined);
  assert.equal(named(4), undefined);
});

// The admin's Home reads whether a website waits for its first nightly
// backup where a customer's Home does, from the Websites list
// (waits_first_nightly), and names a website with no backup only when the
// server says it does not wait: the nightly backup should have taken it,
// or no backup is sure to come. The backup storage answer's
// last_nightly_started_at decides nothing here. The rule is site-page.ts's
// awaitsFirstNightly.
test("the admin's Home names a website with no backup only when the server says it does not wait for its first nightly backup", () => {
  const never = (n, created_at, waits_first_nightly) => site(n, { last_backup: undefined, created_at, ...(waits_first_nightly === undefined ? {} : { waits_first_nightly }) });
  const neverIn = (m) => {
    const item = itemIn(m, "backup-never");
    if (!item) return [];
    return item.action.to === "/server/backups" ? item.detail.split(". ")[0].split(/, | and /) : [item.title.split(":")[0]];
  };
  const websites = [site(1), never(2, "2026-11-27T00:00:00Z", false), never(3, "2026-12-01T05:00:00Z", true), never(4, "2026-12-01T11:00:00Z", false), never(5, "2026-10-01T00:00:00Z", true)];
  for (const last_nightly_started_at of ["2026-12-01T02:30:00Z", null, undefined]) {
    const answer = storage(last_nightly_started_at === undefined ? {} : { last_nightly_started_at });
    const m = home.homeModel({ ...ready, backups: ok(answer), websites: ok(websites) });
    // Not waiting: named, however new (the nightly backups stopped). Waiting: not named, however old.
    assert.deepEqual(neverIn(m), ["site2.example.com", "site4.example.com"], String(last_nightly_started_at));
    assert.equal(itemIn(m, "backup-never").title, "2 websites have no backup yet");
  }
  // Without the flag (an older server) the 48-hour rule: the websites made
  // this morning wait; the ones made days ago are named.
  const older = websites.map(({ waits_first_nightly: _, ...w }) => w);
  assert.deepEqual(neverIn(home.homeModel({ ...ready, websites: ok(older) })), ["site2.example.com", "site5.example.com"]);
  // An old backup is still old: the rule is only for a website with none.
  const old = site(6, { last_backup: { ...lastNight, finished_at: "2026-11-28T02:31:00Z" }, waits_first_nightly: true });
  assert.ok(itemIn(home.homeModel({ ...ready, websites: ok([old]) }), "backup-old"));
  // backupAge takes the website alone, for both Homes.
  assert.equal(home.backupAge.length, 2);
  assert.equal(home.backupAge(never(4, "2026-12-01T11:00:00Z", false), now)?.state, "none");
  assert.equal(home.backupAge(never(5, "2026-10-01T00:00:00Z", true), now), undefined);
  assert.equal(home.backupAge(never(4, "2026-12-01T11:00:00Z"), now), undefined);
  const source = read("../shell/home-model.ts");
  assert.match(source, /awaitsFirstNightly\(site\.waits_first_nightly, site\.created_at, now\)/);
  assert.equal(source.match(/backupAge\(site, now\)/g)?.length, 2, "the admin's Home and a customer's");
  assert.doesNotMatch(source, /last_nightly_started_at/);
  assert.doesNotMatch(source, /isNew/);
});

// One rule in four places: the admin's Home, a customer's Home, the
// Backups page and the website's Overview (its header light and its health
// checklist, for an admin and a customer) name the same websites with no
// backup, from the server's waits_first_nightly in each answer, or by the
// 48-hour rule from a server older than it.
test("both Homes, the Backups page and the website Overview agree on which websites with no backup wait for their first nightly backup", () => {
  const readerZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  // When each website was made, and whether the server says it waits.
  const made = [["2026-10-01T00:00:00Z", false], ["2026-11-30T06:00:00Z", false], ["2026-12-01T02:29:00Z", true], ["2026-12-01T09:00:00Z", false], ["2026-10-01T00:00:00Z", true]];
  for (const flags of [true, false]) {
    const websites = made.map(([created_at, waits], i) => site(i + 1, { last_backup: undefined, created_at, ...(flags ? { waits_first_nightly: waits } : {}) }));
    const answer = storage({ last_nightly_started_at: "2026-12-01T02:30:00Z", websites: websites.map((w) => ({ account_id: w.account_id, domain: w.domain, state: "active", created_at: w.created_at, status: "never", finished_at: null, actor: "", reason: "", next: "", technical: "",
      ...(flags ? { nightly: true, waits_first_nightly: w.waits_first_nightly } : {}) })) });
    const parsed = backupsApi.parseBackupStorage(answer);
    assert.ok(parsed, String(flags));
    const page = backupStatus.backupStatus(parsed, now).never.map((w) => w.domain);
    const admin = home.homeModel({ ...ready, backups: ok(parsed), websites: ok(websites) });
    const adminNamed = admin.attention.filter((a) => a.id === "backup-never").flatMap((a) => a.action.to === "/server/backups" ? a.detail.split(". ")[0].split(/, | and /) : [a.title.split(":")[0]]);
    const customerNamed = customer(websites).attention.filter((a) => a.id.startsWith("backup-")).map((a) => a.title.split(":")[0]).sort();
    const overview = websites.filter((w) => {
      const backups = { configured: true, ready: true, domain: w.domain, revision: 1, nightly_at: "02:30", timezone: readerZone, running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "",
        ...(flags ? { waits_first_nightly: w.waits_first_nightly } : {}) };
      const fact = view.backupFact(backups, false, now, w.created_at, w.state);
      for (const restricted of [false, true]) {
        const line = pageModule.healthChecklist({ ...w, php_versions: ["8.3"] }, { failed: true }, { data: backups, failed: false }, now, restricted).find((l) => l.id === "backups");
        assert.equal(line.state === "attention", fact.tone === "attention", `${w.domain} ${flags} ${restricted}`);
      }
      return fact.tone === "attention";
    }).map((w) => w.domain);
    const want = flags ? ["site1.example.com", "site2.example.com", "site4.example.com"] : ["site1.example.com", "site5.example.com"];
    assert.deepEqual(page, want, `Backups page, flags ${flags}`);
    assert.deepEqual(adminNamed, want, `admin's Home, flags ${flags}`);
    assert.deepEqual(customerNamed, want, `customer's Home, flags ${flags}`);
    assert.deepEqual(overview, want, `Overview, flags ${flags}`);
  }
});

test("the admin's Home is not a restricted viewer's: no Get started steps, hidden or not", () => {
  // The same readings give the admin its steps.
  assert.equal(home.homeModel(ready).setup.steps.length, 6);
  const m = home.homeModel({ ...ready, restricted: true, customers: { error: "Your login cannot use this part of the panel." }, jobs: { error: "refused" }, backups: { error: "refused" } });
  assert.deepEqual(m.setup, { shown: false, steps: [], done: 0, total: 0, complete: true, next: undefined, checking: false });
  assert.notEqual(m.primary.source, "setup");
});

test("server readings get a word and a tone", () => {
  assert.deepEqual(server.meter("disk", 89), { tone: "warning", word: "Getting full" });
  assert.deepEqual(server.meter("disk", 97), { tone: "danger", word: "Almost full" });
  assert.deepEqual(server.meter("cpu", 3), { tone: "success", word: "Normal" });
  assert.deepEqual(server.meter("memory", null), { tone: "neutral", word: "Not measured" });
  assert.equal(server.uptimeReading(60).word, "Restarted recently");
  const unit = (name, status = "running") => ({ id: name, name, display_name: name, status, start_type: "automatic" });
  const { hosting, other } = server.splitServices([unit("apt-daily.service", "stopped"), unit("sshd.service"), unit("mariadb.service"), unit("lshttpd.service"), unit("stalwart.service"), unit("pdns.service"), unit("sifruno.service")]);
  assert.deepEqual(hosting.map((h) => h.title), ["Web server", "Databases", "DNS", "Email", "Panel", "SSH"]);
  assert.deepEqual(other.map((o) => o.name), ["apt-daily.service"]);
  assert.equal(server.serviceReading("stopped", true).tone, "danger");
  assert.equal(server.serviceReading("stopped", false).tone, "neutral");
});

test("Ctrl+K: actions, websites by domain and alias, pages with their search words", () => {
  const shown = pages.visiblePages("admin");
  const blog = { account_id: id(1), domain: "blog.example.com", aliases: [{ name: "www.blog.example.com", https: "on" }] };
  const groupsFor = (query, websites = [blog]) => palette.paletteGroups({ pages: shown, placeLabel: (p) => pages.pagePlace(p, "admin"),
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
  const customer = palette.paletteGroups({ pages: pages.visiblePages("customer"), placeLabel: (p) => pages.pagePlace(p, "customer"), admin: false, signedIn: true, theme: "dark", websites: [], services: [] });
  assert.deepEqual(customer[0].items.map((c) => c.id), ["theme", "refresh", "sign-out"]);
  // What the palette shows first for what people type, words in any order, plurals too.
  const first = (query) => groupsFor(query).flatMap((g) => g.items).find((c) => palette.paletteMatch(c.search, query))?.to;
  assert.equal(first("disk usage"), "/server/storage");
  assert.equal(first("customer logins"), "/customers");
  assert.equal(first("logins customer"), "/customers");
  assert.equal(first("blog files"), `/websites/sites/${id(1)}/files`);
  assert.equal(palette.paletteMatch("Server › Storage disk space", "zzz"), false);
  // Each page carries the heading it sits under in the sidebar.
  const label = (to) => groupsFor("").find((g) => g.value === "Pages").items.find((c) => c.to === to)?.label;
  assert.equal(label("/server/backups"), "Server › Backups");
  assert.equal(label("/server/storage"), "Server › Storage");
  // The server's own page is the Health entry under the Server heading (ux-batch-q).
  assert.equal(label("/server"), "Server › Health");
  assert.equal(label("/customers"), "Websites and customers › Customers");
  assert.equal(label("/security/api-tokens"), "This panel › API tokens");
  assert.equal(label("/activity"), "This panel › Activity");
  assert.equal(label("/"), "Home");
  assert.equal(customer.find((g) => g.value === "Pages").items.find((c) => c.to === "/websites/files")?.label, "Websites › Files");
});

test("the sidebar: every job under its heading, the older screens under More, Account at the foot", () => {
  const admin = pages.sidebarMenu("admin");
  assert.deepEqual(admin.main.map((p) => p.label), ["Home", "Websites", "Files", "Customers", "Backups", "Health", "Security", "Settings", "Updates", "Activity"]);
  assert.deepEqual(admin.more.map((p) => p.label), ["Hosting accounts", "Static sites (old)", "Static site backups (old)"]);
  assert.equal(admin.account?.label, "Account");
  const customer = pages.sidebarMenu("customer");
  assert.deepEqual(customer.main.map((p) => p.label), ["Home", "Websites", "Files", "Email"]);
  assert.deepEqual(customer.more, []);
  // A page lights its own entry or the nearest one above it.
  assert.equal(pages.menuEntry(pages.pageById("storage")), "server");
  assert.equal(pages.menuEntry(pages.pageById("site-domains")), "websites");
  assert.equal(pages.menuEntry(pages.pageById("api-tokens")), "security");
  assert.equal(pages.menuEntry(pages.pageById("static-files")), "static-sites");
  // New website and Move a website here sit under Websites in the admin's
  // sidebar and light themselves; a customer's menu has neither.
  assert.deepEqual(pages.sidebarActions(pages.pageById("websites"), "admin").map((p) => p.label), ["New website", "Move a website here"]);
  assert.deepEqual(pages.sidebarActions(pages.pageById("websites"), "customer"), []);
  assert.equal(pages.litEntry(pages.pageById("new-website")), "new-website");
  assert.equal(pages.litEntry(pages.pageById("website-job")), "websites");
});

test("a customer's Home names the host in every sentence when a name is set, and keeps today's words without one", () => {
  const sites = [
    own(1, "paused.example.com", { state: "suspended" }), own(2, "check.example.com", { state: "recovery_required" }),
    own(3, "gone.example.com", { state: "partly_deleted" }), own(4, "odd.example.com", { state: "moving" }),
    own(5, "full.example.com", { usage: usage(5 * gib, 5 * gib), site_folder_changed: true, https: { on: false, not_after: "" } }),
  ];
  const unavailable = { what: "Your websites could not be loaded.", why: "The panel could not reach its server.", next: "", technical: "", status: 0 };
  for (const change of [{}, { problem: unavailable }]) {
    const plain = words(customer(sites, change));
    const named = words(customer(sites, { ...change, hostName: "HostLelo" }));
    assert.ok(plain.includes("your host"), "the generic words are there to replace");
    assert.doesNotMatch(plain, /HostLelo/);
    assert.equal(named, plain.replaceAll("your host", "HostLelo (your host)"));
  }
  assert.equal(home.customerHome({ can, now, hostName: "HostLelo" }).help, "Need help? Contact HostLelo (your host).");
  assert.equal(home.customerNoWebsitesFor("HostLelo").detail, "HostLelo (your host) has not given this login a website yet.");
  assert.deepEqual(home.customerNoWebsitesFor(), home.customerNoWebsites);
  // A reseller that makes its own: it starts here, and asks its host for more room only.
  assert.match(home.customerNoWebsitesFor("HostLelo", true).detail, /^Create the first one/);
  assert.equal(home.customerHome({ can, now, makes: true, websites: [own(1, "a.example.com", php)] }).help, "Need a higher website limit or more disk space? Contact your host.");
  assert.equal(home.customerProblem(unavailable, "HostLelo").next, "Check that this computer is online, then try again. If it keeps failing, contact HostLelo (your host).");
});

// ---- What runs out: a website's disk space, an API token, a setup link ---------------
//
// The admin's Home warns before each runs out, from readings it already
// takes (the website list, the customer logins) and the API tokens, which
// only a viewer that may read them asks for.

const format = await import(formatURL);
const tools = await import(toolsURL);
const sitePage = await import(sitePageURL);
const dayOf = (iso) => format.formatDateTime(iso, "date");
const ids = (m) => m.attention.map((a) => a.id);
const itemOf = (m, key) => m.attention.find((a) => a.id === key);
const newIds = (m) => ids(m).filter((key) => key === "website-disk" || key === "setup-link" || key.startsWith("token-"));
const filled = (n, share, change = {}) => site(n, { usage: usage(Math.round(share * 5 * gib), 5 * gib), ...change });
const token = (n, expires, change = {}) => ({ id: id(500 + n), name: `Billing ${n}`, prefix: "sfr_abcdef", created_at: "2026-09-01T00:00:00Z", expires_at: expires, last_used_at: null, expired: false, ...change });
const tokenList = (...items) => ok({ items, capacity: 32 });
const login = (username, setup, expires, change = {}) => ({ username, websites: [id(1)], disabled: false, setup, setup_expires_at: setup === "done" ? null : expires, created_at: "2026-11-01T00:00:00Z", ...change });
const logins = (...items) => ok({ items: [login("bakery", "done", null), ...items], capacity: 50 });

test("Home counts live problems once and keeps alerts for websites it could not read", () => {
  const alert = (kind, n, suffix = "") => ({ ...finding.backup(n), kind, key: `${kind}:${id(n)}${suffix}` });
  const alerts = alertsAnswer([
    alert("website-disk", 1, ":near"), alert("website-disk", 2, ":full"),
    alert("recovery", 3), alert("restore-test", 1), alert("website-disk", 4, ":near"),
  ]);
  const model = home.homeModel({
    ...ready, alerts, websites: ok([filled(1, 1), filled(2, 0.85), site(3, { state: "recovery_required" })]),
    backups: ok(storage({ last_drill: { ...storage().last_drill, passed: false } })),
  });
  assert.deepEqual(ids(model).sort(), [`site-${id(3)}`, "website-disk", "drill-failed", `alert-website-disk:${id(4)}:near`].sort());
  assert.equal(itemOf(model, "website-disk").tone, "danger");
  const resolved = home.homeModel({
    ...ready, alerts, websites: ok([filled(1, 0.5), site(2, { usage: undefined }), site(3)]),
  });
  assert.deepEqual(ids(resolved), [`alert-website-disk:${id(2)}:full`, `alert-website-disk:${id(4)}:near`]);
  const unread = home.homeModel({ ...ready, alerts, websites: { error: "Unavailable" }, backups: { error: "Unavailable" } });
  assert.equal(unread.attention.filter(item => item.source === "alerts").length, 5);
});

test("a website near its own disk limit: from the website page's line, not rounded, linking to its page", () => {
  assert.equal(tools.usageWarningPercent, 80);
  // 79.6% shows as 80% in whole percents and is still below the line.
  const below = home.homeModel({ ...ready, websites: ok([filled(1, 0.796), site(2)]) });
  assert.equal(tools.diskUse(usage(Math.round(0.796 * 5 * gib), 5 * gib)).percent, 80);
  assert.deepEqual(newIds(below), []);
  // At the line: a warning that needs a look soon, with the website's own page.
  const warn = home.homeModel({ ...ready, websites: ok([filled(1, 0.8), site(2)]) });
  const item = itemOf(warn, "website-disk");
  assert.deepEqual([item.tone, item.impact, item.source], ["warning", "soon", "home"]);
  assert.equal(item.title, "site1.example.com has used 80% of its disk space");
  assert.match(item.detail, /^4\sGB of 5\sGB\. When it is full, uploads and updates of the website can fail\.$/);
  assert.deepEqual(item.action, { label: "Open the website", to: `/websites/sites/${id(1)}` });
  assert.deepEqual(warn.primary, { label: "Open the website", to: `/websites/sites/${id(1)}`, source: "attention" });
  // At or over its limit: a problem that stops data being kept.
  const full = home.homeModel({ ...ready, websites: ok([filled(1, 1.02), site(2)]) });
  const fullItem = itemOf(full, "website-disk");
  assert.deepEqual([fullItem.tone, fullItem.impact, fullItem.title], ["danger", "data", "site1.example.com has used all of its disk space"]);
  assert.match(fullItem.detail, /^5\.1\sGB of 5\sGB\. Uploads and updates of the website can fail until there is room\.$/);
  assert.equal(home.homeModel({ ...ready, websites: ok([filled(1, 1)]) }).attention[0].title, "site1.example.com has used all of its disk space");
  // No limit, not measured, or partly deleted: nothing to warn against.
  const none = home.homeModel({ ...ready, websites: ok([site(1, { usage: usage(40 * gib, 0) }), site(2, { usage: undefined }), filled(3, 1.5, { state: "partly_deleted" })]) });
  assert.deepEqual(newIds(none), []);
  // A suspended website still fills its disk.
  assert.deepEqual(newIds(home.homeModel({ ...ready, websites: ok([filled(4, 0.9, { state: "suspended" })]) })), ["website-disk"]);
});

test("Home and the website page never disagree about a website's disk space", () => {
  const detail = (u) => ({ ...site(1), php_versions: ["8.3"], usage: u });
  const tones = [];
  for (const share of [0, 0.5, 0.79, 0.7999, 0.8, 0.8001, 0.85, 0.9, 0.95, 0.999, 1, 1.2]) {
    const u = usage(Math.round(share * 5 * gib), 5 * gib);
    const line = sitePage.healthChecklist(detail(u), { data: u, failed: false }, { failed: true }, now).find((l) => l.id === "disk");
    const shown = itemOf(home.homeModel({ ...ready, websites: ok([site(1, { usage: u })]) }), "website-disk");
    // The page's "attention" is Home's warning, its "problem" Home's danger.
    assert.equal(shown?.tone, line.state === "problem" ? "danger" : line.state === "attention" ? "warning" : undefined, `${share * 100}%`);
    tones.push(shown?.tone ?? "none");
  }
  assert.deepEqual(tones, ["none", "none", "none", "none", "warning", "warning", "warning", "warning", "warning", "warning", "danger", "danger"]);
});

test("several websites near their disk limit: one item, fullest first, the list's Disk column", () => {
  const several = home.homeModel({ ...ready, websites: ok([filled(1, 0.85), filled(2, 1), filled(3, 0.81), filled(4, 0.5), site(5, { usage: usage(9 * gib, 0) })]) });
  assert.deepEqual(newIds(several), ["website-disk"]);
  const item = itemOf(several, "website-disk");
  assert.deepEqual([item.tone, item.impact], ["danger", "data"]);
  assert.equal(item.title, "3 websites are at or near their disk limit");
  assert.equal(item.detail, "site2.example.com (full), site1.example.com (85%) and site3.example.com (81%). A website whose disk space is full cannot take uploads or updates.");
  assert.deepEqual(item.action, { label: "Open Websites", to: "/websites" });
  // None full: a warning; all full: said so.
  const near = itemOf(home.homeModel({ ...ready, websites: ok([filled(1, 0.85), filled(2, 0.9)]) }), "website-disk");
  assert.deepEqual([near.tone, near.impact, near.title], ["warning", "soon", "2 websites are near their disk limit"]);
  assert.equal(itemOf(home.homeModel({ ...ready, websites: ok([filled(1, 1), filled(2, 1.1)]) }), "website-disk").title, "2 websites have used all of their disk space");
  // Past namesShown, the rest are counted.
  const many = itemOf(home.homeModel({ ...ready, websites: ok([1, 2, 3, 4, 5].map((n) => filled(n, 0.8 + n / 100))) }), "website-disk");
  assert.match(many.detail, /^site5\.example\.com \(85%\), site4\.example\.com \(84%\), site3\.example\.com \(83%\) and 2 more\. /);
  assert.equal(home.nameList(["a"]), "a");
  assert.equal(home.nameList(["a", "b"]), "a and b");
  assert.equal(home.nameList(["a", "b", "c", "d"]), "a, b, c and 1 more");
});

test("an API token about to end: its name and day, from 14 days before; one that ended and is still listed: said so", () => {
  assert.equal(home.tokenWarnDays, 14);
  const list = tokenList(
    token(1, "2027-03-01T00:00:00Z"), // months away
    token(2, "2026-12-10T08:00:00Z"), // in 9 days
    token(3, "2026-12-15T12:00:00Z"), // exactly 14 days
    token(4, "2026-12-15T12:01:00Z"), // 14 days and a minute
    token(5, "2026-11-20T00:00:00Z", { expired: true, last_used_at: "2026-11-19T10:00:00Z" }),
    token(6, "2026-12-01T11:00:00Z"), // ended an hour ago; the server's flag was set when it read the list
  );
  const m = home.homeModel({ ...ready, tokens: list });
  assert.deepEqual(newIds(m), [`token-${id(505)}`, `token-${id(506)}`, `token-${id(502)}`, `token-${id(503)}`]);
  const ended = itemOf(m, `token-${id(505)}`);
  assert.deepEqual([ended.tone, ended.impact], ["warning", "soon"]);
  assert.equal(ended.title, `The API token Billing 5 ended on ${dayOf("2026-11-20T00:00:00Z")}`);
  assert.equal(ended.detail, "Programs that still use it are refused. Make a new token for them, then revoke this one.");
  assert.equal(itemOf(m, `token-${id(506)}`).title, `The API token Billing 6 ended on ${dayOf("2026-12-01T11:00:00Z")}`);
  const ending = itemOf(m, `token-${id(502)}`);
  assert.equal(ending.title, `The API token Billing 2 ends on ${dayOf("2026-12-10T08:00:00Z")}`);
  assert.equal(ending.detail, "Programs that use it stop working then. Make a new token and put it in them before that day.");
  // Each opens the API tokens page, at the path the sidebar has for it.
  for (const key of newIds(m)) assert.deepEqual(itemOf(m, key).action, { label: "Open API tokens", to: pages.pageById("api-tokens").path });
  assert.equal(pages.pageById("api-tokens").path, "/security/api-tokens");
  assert.equal(m.allClear, false);
  // Nothing about to end: nothing to say, and Home is clear.
  const quiet = home.homeModel({ ...ready, setupHidden: true, tokens: tokenList(token(1, "2027-03-01T00:00:00Z")) });
  assert.deepEqual([newIds(quiet), quiet.allClear], [[], true]);
});

test("API tokens: never for a viewer that does not read them, and a read that fails leaves only their items out", () => {
  const ending = tokenList(token(2, "2026-12-10T08:00:00Z"));
  const others = { ...ready, server: report(disk(2, 88)) };
  // Not this viewer's to read: no tokens reading at all, and Home is as before.
  const none = home.homeModel({ ...ready, setupHidden: true });
  assert.deepEqual([newIds(none), none.allClear], [[], true]);
  // A restricted viewer gets none, whatever it is handed.
  assert.deepEqual(newIds(home.homeModel({ ...ready, restricted: true, tokens: ending })), []);
  // Refused or failed: Home keeps its other items, and does not say all is clear.
  for (const tokens of [{ error: "Your login cannot use this part of the panel." }, { error: "The server did not answer within 10 seconds." }, { loading: true }]) {
    const m = home.homeModel({ ...others, setupHidden: true, tokens });
    assert.deepEqual(ids(m), ["disk-disk-2"]);
    assert.equal(m.allClear, false);
    assert.equal(home.homeModel({ ...ready, setupHidden: true, tokens }).allClear, false);
  }
});

test("a setup link that ran out: which customer, and a new link on Customers; not for done, still valid or turned-off logins", () => {
  const cases = [
    ["done", [], []],
    ["pending, still valid", [login("shop", "pending", "2026-12-02T09:00:00Z")], []],
    ["expired", [login("shop", "expired", "2026-11-30T09:00:00Z")], ["setup-link"]],
    // The server marks a link expired when it reads the list; one that ran out since is expired too.
    ["pending, ran out since", [login("shop", "pending", "2026-12-01T11:59:00Z")], ["setup-link"]],
    ["expired, sign-in turned off", [login("shop", "expired", "2026-11-30T09:00:00Z", { disabled: true })], []],
  ];
  for (const [name, items, expected] of cases) assert.deepEqual(newIds(home.homeModel({ ...ready, customers: logins(...items) })), expected, name);
  const one = itemOf(home.homeModel({ ...ready, customers: logins(login("shop", "expired", "2026-11-30T09:00:00Z")) }), "setup-link");
  assert.deepEqual([one.tone, one.impact, one.source], ["warning", "soon", "home"]);
  assert.equal(one.title, "The setup link for shop has expired");
  assert.equal(one.detail, `It ended ${dayOf("2026-11-30T09:00:00Z")}, so shop cannot sign in yet. Make a new setup link on Customers and send it to them.`);
  assert.deepEqual(one.action, { label: "Open Customers", to: pages.pageById("customers").path });
  assert.equal(pages.pageById("customers").path, "/customers");
  // Several: one item that names each login.
  const several = itemOf(home.homeModel({ ...ready, customers: logins(login("shop", "expired", "2026-11-30T09:00:00Z"), login("studio", "expired", "2026-11-29T09:00:00Z"), login("cafe", "pending", "2026-12-03T09:00:00Z")) }), "setup-link");
  assert.equal(several.title, "2 setup links have expired");
  assert.equal(several.detail, "shop and studio cannot sign in yet. Make each a new setup link on Customers and send it to them.");
  // A customer list that could not be read: no item, and Home is not clear.
  const unread = home.homeModel({ ...ready, setupHidden: true, customers: { error: "The customer logins could not be loaded." } });
  assert.deepEqual(newIds(unread), []);
  assert.equal(unread.allClear, false);
  assert.deepEqual(newIds(home.homeModel({ ...ready, restricted: true, customers: logins(login("shop", "expired", "2026-11-30T09:00:00Z")) })), []);
});

test("what runs out takes its place in the order: a full website with what loses data, the rest with what needs a look soon", () => {
  const m = home.homeModel({ ...ready,
    websites: ok([site(1, { state: "recovery_required" }), filled(2, 1), site(3, { https: { on: true, not_after: "2026-12-10T00:00:00Z" } }), site(4, { https: { on: false, not_after: "" } })]),
    jobs: ok([job(5, { state: "failed" })]),
    server: report(disk(1, 88)),
    customers: logins(login("shop", "expired", "2026-11-30T09:00:00Z")),
    tokens: tokenList(token(2, "2026-12-10T08:00:00Z")) });
  assert.deepEqual(ids(m), [`site-${id(1)}`, "website-disk", `job-${id(105)}`, `cert-${id(3)}`, "disk-disk-1", "no-certificate", `token-${id(502)}`, "setup-link"]);
  // Getting full, not full: with the soon warnings, after the server's own disk.
  const soon = home.homeModel({ ...ready, websites: ok([filled(2, 0.85)]), server: report(disk(1, 88)), tokens: tokenList(token(2, "2026-12-10T08:00:00Z")) });
  assert.deepEqual(ids(soon), ["disk-disk-1", "website-disk", `token-${id(502)}`]);
});

test("a customer's Home has none of them: its own disk item, no API token or setup link", () => {
  const m = customer([own(1, "bakery.example.com", { usage: usage(5 * gib, 5 * gib) }), own(2, "shop.example.com", { usage: usage(4.2 * gib, 5 * gib) })]);
  assert.deepEqual(m.attention.map((a) => a.id), [`disk-${id(1)}`, `disk-${id(2)}`]);
  assert.doesNotMatch(words(m), /API token|setup link|Customers|disk limit/);
});
