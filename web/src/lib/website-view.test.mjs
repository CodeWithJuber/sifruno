// A website's page header: its status lights and its sections. Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const formatURL = moduleURL(read("./format.ts"));
const websitesURL = moduleURL(read("./websites-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)));
const toolsURL = moduleURL(read("./site-tools-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const backupsURL = moduleURL(read("./site-backups-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL)));
const pageURL = moduleURL(read("./site-page.ts")
  .replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-tools-api"', JSON.stringify(toolsURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)));
const backupsApi = await import(backupsURL);
const page = await import(pageURL);
const hostURL = moduleURL(read("./your-host.ts"));
const dns = await import(moduleURL(read("./dns-help.ts").replace('"./your-host"', JSON.stringify(hostURL))));
const view = await import(moduleURL(read("./website-view.ts")
  .replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL)).replaceAll('"./site-page"', JSON.stringify(pageURL))));

const now = new Date("2026-11-24T10:00:00Z");
const backups = (change = {}) => ({
  configured: true, ready: true, domain: "example.com", revision: 4, nightly_at: "02:30", timezone: "UTC",
  running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "", ...change,
});
const snapshot = (time) => ({ id: "a".repeat(64), time, bytes: 1024, files: 3, databases: [] });

test("the state light names each website state in words", () => {
  assert.deepEqual(view.stateFact("active"), { id: "state", tone: "ok", text: "Live" });
  assert.equal(view.stateFact("suspended").tone, "attention");
  assert.equal(view.stateFact("recovery_required").text, "Needs review");
  assert.equal(view.stateFact("partly_deleted").tone, "problem");
  assert.equal(view.stateFact("something-new").tone, "neutral");
});

test("the certificate light says until when, and warns when renewal is late", () => {
  assert.deepEqual(view.certificateFact({ on: false }, now), { id: "https", tone: "attention", text: "No certificate yet" });
  const valid = view.certificateFact({ on: true, not_after: "2027-02-21T12:30:00Z" }, now);
  assert.equal(valid.tone, "ok");
  assert.equal(valid.text, "HTTPS until");
  assert.ok(valid.when && valid.when.length > 0);
  assert.equal(view.certificateFact({ on: true, not_after: "2026-12-01T00:00:00Z" }, now).tone, "attention");
  const expired = view.certificateFact({ on: true, not_after: "2026-11-01T00:00:00Z" }, now);
  assert.equal(expired.tone, "problem");
  assert.equal(expired.text, "Certificate expired");
  assert.equal(view.certificateFact({ on: true }, now).text, "HTTPS");
});

// Certificates not set up on this server (certificates_set_up false, or on
// an older server an alias that says off): no certificate comes, so the
// light does not say "yet" where the Overview's line says the panel cannot
// get one. The website's header, the Websites list and Domains and SSL
// (its Main domain card and "Certificate for …") show this light.
test("the certificate light: no certificate, and none coming while certificates are not set up", () => {
  const overviewSite = { account_id: "a".repeat(32), username: "example", domain: "example.com", kind: "wordpress", state: "active", https: { on: false, not_after: "" }, php_version: "8.3", php_versions: ["8.3"],
    wordpress_version: "7.1.5", url: "", admin_url: "", created_at: "2026-11-20T10:00:00Z", revision: 4, site_folder_changed: false, aliases: [], redirect_count: 0 };
  assert.deepEqual(view.certificateFact({ on: false }, now, true), { id: "https", tone: "attention", text: "No certificate" });
  assert.deepEqual(view.certificateFact({ on: false }, now, false), { id: "https", tone: "attention", text: "No certificate yet" });
  // A certificate in force, or one that ended, reads the same either way.
  for (const https of [{ on: true, not_after: "2027-02-21T12:30:00Z" }, { on: true, not_after: "2026-12-01T00:00:00Z" }, { on: true, not_after: "2026-11-01T00:00:00Z" }, { on: true }]) {
    assert.deepEqual(view.certificateFact(https, now, true), view.certificateFact(https, now), JSON.stringify(https));
  }
  const header = (change) => view.headerFacts({ state: "active", https: { on: false, not_after: "" }, created_at: "2026-11-01T00:00:00Z", aliases: [], ...change }, backups(), false, now).find((f) => f.id === "https").text;
  assert.equal(header({ certificates_set_up: false }), "No certificate");
  assert.equal(header({ certificates_set_up: true }), "No certificate yet");
  assert.equal(header({}), "No certificate yet", "an older server without an alias that says off cannot tell");
  assert.equal(header({ aliases: [{ name: "www.example.com", https: "off" }] }), "No certificate", "an older server: its alias");
  assert.equal(header({ certificates_set_up: true, aliases: [{ name: "www.example.com", https: "off" }] }), "No certificate yet", "the server's word wins");
  // The Overview's line says why, by the same rule.
  assert.match(page.healthChecklist({ ...overviewSite, certificates_set_up: false }, { failed: false }, { failed: false }, now).find((l) => l.id === "https").detail, /^No certificate: /);
  // Each screen that shows the light gives it the rule.
  const list = read("../WebsitesPage.tsx");
  assert.match(list, /const certificatesOff = certificatesOffOn\(sites\);/);
  assert.match(list, /const https = certificateFact\(site\.https, now, certificatesOff\);/);
  assert.match(list, /<HttpsLine fact=\{https\} on=\{site\.https\.on\} \/>/);
  // The list shows the light only when something is wrong, in its own words; a certificate that is fine is said to a screen reader.
  assert.match(list, /className=\{fact\.tone === "ok" \? "sr-only" : undefined\}/);
  assert.match(list, /: <StatusLight fact=\{fact\} \/>\}/);
  const domains = read("../SiteDomains.tsx");
  assert.equal(domains.match(/certificateFact\(site\.https, new Date\(\), certificatesNotSetUp\(site\)\)/g)?.length, 2, "the Main domain card and Certificate for …");
  assert.doesNotMatch(domains, /No certificate yet/);
  assert.match(read("./website-view.ts"), /certificateFact\(site\.https, now, certificatesOff\(\{ aliases: site\.aliases \?\? \[\], certificates_set_up: site\.certificates_set_up \}\)\)/);
});

// A website waiting for its first nightly backup is told by site-page.ts's
// awaitsFirstNightly, which the Backups page and Home call too (its cases
// are in site-page.test.mjs); the 48-hour rule is not copied here. The
// light warns of an old backup by site-page.ts's backupDaysOld, as the
// checklist, the Backups page and Home do.
test("a website waiting for its first nightly backup, and an old backup, by the rules Home shares", () => {
  const source = read("./website-view.ts");
  assert.match(source, /awaitsFirstNightly\(backups\.waits_first_nightly, createdAt, now\)/);
  assert.doesNotMatch(source, /last_nightly_started_at/);
  assert.doesNotMatch(source, /\bisNew\b|recentBackupHours/);
  assert.equal(view.isNew, undefined);
  const hour = 60 * 60 * 1000;
  for (const age of [47 * hour, 48 * hour, 48 * hour + 60_000, 100 * hour]) {
    const at = new Date(now.getTime() - age).toISOString();
    const fact = view.backupFact(backups({ snapshots: [snapshot(at)] }), false, now);
    assert.equal(fact.tone === "attention", page.backupDaysOld(Date.parse(at), now) !== undefined, `${age / hour} hours`);
  }
  assert.equal(view.noBackupYet, "There is no backup of the website yet.");
  // Home reads only the panel's record of its backup jobs, which says
  // nothing of the backups kept (Website.LastBackup in
  // internal/api/websites.go), so it says what that record shows.
  assert.equal(view.noBackupRecord, "The panel has no record of a backup of it.");
});

test("the backup light says when the website was last backed up, or why not", () => {
  assert.equal(view.backupFact(undefined, false, now).text, "Reading backups");
  assert.equal(view.backupFact(undefined, true, now).text, "Backups not read");
  assert.equal(view.backupFact(backups({ configured: false }), false, now).tone, "problem");
  assert.equal(view.backupFact(backups({ ready: false }), false, now).text, "Backups cannot run");
  assert.deepEqual(view.backupFact(backups(), false, now), { id: "backup", tone: "attention", text: "No backup yet" });
  // The server says whether the website waits for its first nightly
  // backup (waits_first_nightly), however long ago it was made.
  const first = { id: "backup", tone: "neutral", text: "First backup at the next nightly backup", when: "02:30 server time" };
  assert.deepEqual(view.backupFact(backups({ waits_first_nightly: true }), false, now, "2026-11-20T08:00:00Z"), first, "the server says it waits");
  assert.deepEqual(view.backupFact(backups({ waits_first_nightly: false }), false, now, "2026-11-24T08:00:00Z"), { id: "backup", tone: "attention", text: "No backup yet" }, "the server says it does not");
  // An answer without waits_first_nightly (an older server): the 48-hour
  // rule it had.
  assert.deepEqual(view.backupFact(backups(), false, now, "2026-11-24T08:00:00Z"), first, "a website made today");
  assert.deepEqual(view.backupFact(backups(), false, now, "2026-11-23T04:00:00Z"), first, "a website made 30 hours ago");
  assert.equal(view.backupFact(backups(), false, now, "2026-11-20T08:00:00Z").tone, "attention");
  const fresh = view.backupFact(backups({ snapshots: [snapshot("2026-11-24T02:30:00Z")] }), false, now);
  assert.equal(fresh.tone, "ok");
  assert.equal(fresh.text, "Backed up");
  // On the browser's clock; named only where the server's (UTC) differs.
  const zone = process.env.TZ;
  try {
    process.env.TZ = "UTC";
    assert.match(view.backupFact(backups({ snapshots: [snapshot("2026-11-24T02:30:00Z")] }), false, now).when, /24.*2026.*\b(0?2[:.]30)(\s?AM)?$/);
    process.env.TZ = "Asia/Dubai";
    assert.match(view.backupFact(backups({ snapshots: [snapshot("2026-11-24T02:30:00Z")] }), false, now).when, /24.*2026.*\b(0?6[:.]30)(\s?AM)? \S+$/);
  } finally {
    if (zone === undefined) delete process.env.TZ; else process.env.TZ = zone;
  }
  assert.equal(view.backupFact(backups({ snapshots: [snapshot("2026-11-20T02:30:00Z")] }), false, now).tone, "attention");
  const failed = view.backupFact(backups({ snapshots: [snapshot("2026-11-20T02:30:00Z")], last_backup: { kind: "backup", status: "failed", started_at: "2026-11-24T02:30:00Z", finished_at: "2026-11-24T02:31:00Z", actor: "scheduler", message: "no space" } }), false, now);
  assert.equal(failed.tone, "problem");
  assert.equal(failed.text, "Last backup failed");
});

// Finding 5: Domains and SSL says "has not renewed" (renewalMissed in
// dns-help.ts, as Home and the server's alert) with more than 0 and at most
// 14 days left. The Overview's checklist and its header light say the same
// for the same certificate: one rule, renewalOverdue in site-page.ts.
test("at 13.5 and at exactly 14 days left, Domains, the Overview checklist and the Overview header agree", () => {
  const day = 24 * 60 * 60 * 1000;
  const detail = (https) => ({ account_id: "0123456789abcdef0123456789abcdef", username: "example", domain: "example.com", kind: "wordpress", state: "active",
    https, php_version: "8.3", php_versions: ["8.3"], wordpress_version: "7.1.5", url: "https://example.com/", admin_url: "", created_at: "2026-11-01T00:00:00Z",
    revision: 4, site_folder_changed: false, aliases: [], redirect_count: 0 });
  for (const [ms, warns] of [[13.5 * day, true], [14 * day, true], [14 * day + 60_000, false], [13 * day, true], [20 * day, false], [2 * 60 * 60 * 1000, true]]) {
    const https = { on: true, not_after: new Date(now.getTime() + ms).toISOString() };
    const said = {
      domains: dns.renewalMissed(https, now) !== undefined,
      checklist: page.healthChecklist(detail(https), { failed: false }, { failed: false }, now).find((line) => line.id === "https").state === "attention",
      header: view.certificateFact(https, now).tone === "attention",
      rule: page.renewalOverdue(new Date(https.not_after), now),
    };
    assert.deepEqual(said, { domains: warns, checklist: warns, header: warns, rule: warns }, `${ms / day} days left`);
  }
  // The checklist counts the days as the notice does: 13.5 days left is 14.
  const half = { on: true, not_after: new Date(now.getTime() + 13.5 * day).toISOString() };
  assert.match(page.healthChecklist(detail(half), { failed: false }, { failed: false }, now).find((line) => line.id === "https").detail, /, 14 days from now\./);
  assert.equal(dns.renewalMissed(half, now).daysLeft, 14);
});

test("the header shows state, certificate and backup, or only the state of a partly deleted website", () => {
  const live = view.headerFacts({ state: "active", https: { on: true, not_after: "2027-02-21T12:30:00Z" }, created_at: "2026-11-01T00:00:00Z" }, backups(), false, now);
  assert.deepEqual(live.map((fact) => fact.id), ["state", "https", "backup"]);
  assert.deepEqual(view.headerFacts({ state: "partly_deleted", https: { on: false } }, undefined, false, now).map((fact) => fact.id), ["state"]);
});

test("every section is a tab, and a customer's login has a Settings page to read its PHP settings", () => {
  const ids = (tabs) => tabs.map((tab) => tab.id);
  const all = ["overview", "files", "databases", "domains", "protection", "email", "backups", "cron", "logs", "settings"];
  assert.deepEqual(ids(view.websiteSections("active", true)), all);
  // An admin in its own view has Terminal too, on a website that still runs.
  assert.deepEqual(ids(view.websiteSections("active", true, undefined, true, true)), [...all.slice(0, -1), "terminal", "settings"]);
  assert.deepEqual(ids(view.websiteSections("partly_deleted", true, "terminal", true, true)), ["overview", "settings"]);
  assert.ok(!ids(view.websiteSections("active", true, "terminal", true)).includes("terminal"), "its address does not open it for anyone else");
  // A customer's login: no Settings actions, and it may read the PHP settings.
  assert.deepEqual(ids(view.websiteSections("active", false, undefined, true)), all);
  assert.deepEqual(ids(view.websiteSections("suspended", false, "overview", true)), all, "a suspended website's PHP settings are read there too");
  // A login that may do neither (a session without the PHP settings route) has no Settings page,
  // unless its address is the page being shown.
  assert.deepEqual(ids(view.websiteSections("active", false)), all.slice(0, -1));
  assert.deepEqual(ids(view.websiteSections("active", false, "settings")).at(-1), "settings");
  // A partly deleted website: only Overview, and Settings where it is deleted again (an admin's).
  assert.deepEqual(ids(view.websiteSections("partly_deleted", true)), ["overview", "settings"]);
  assert.deepEqual(ids(view.websiteSections("partly_deleted", false, "overview", true)), ["overview"], "no PHP settings are left to read");
  assert.deepEqual(ids(view.websiteSections("partly_deleted", true, "overview", true)), ["overview", "settings"]);
});

test("a plan takes its pages from the menu; Files stays while it has Git", () => {
  const ids = (tabs) => tabs.map((tab) => tab.id);
  const menu = (...off) => ids(view.websiteSections("active", false, undefined, true, false, off));
  const whole = menu();
  for (const tool of ["databases", "email", "backups", "cron", "logs"]) assert.deepEqual(menu(tool), whole.filter((id) => id !== tool), tool);
  assert.deepEqual(menu("files"), whole);
  assert.deepEqual(menu("git"), whole);
  assert.deepEqual(menu("files", "git"), whole.filter((id) => id !== "files"));
  // Domains and SSL keeps the certificate and where the domain points.
  assert.deepEqual(menu("domains", "dns"), whole.filter((id) => id !== "protection"));
  // The page being shown has no way around the plan.
  assert.ok(!ids(view.websiteSections("active", false, "cron", true, false, ["cron"])).includes("cron"));
});

test("the last backup failed only when no backup was made after it, as the header's light says", () => {
  const failedJob = (finished) => ({ kind: "backup", status: "failed", started_at: finished, finished_at: finished, actor: "scheduler", message: "The backup storage could not be reached." });
  const late = failedJob("2026-11-24T02:31:00Z");
  // Failed, with only older backups: failed.
  assert.equal(view.failedBackup(backups({ snapshots: [snapshot("2026-11-23T02:30:00Z")], last_backup: late })), late);
  assert.equal(view.failedBackup(backups({ last_backup: late })), late, "no backup at all");
  // A backup made after the failure: not failed any more.
  assert.equal(view.failedBackup(backups({ snapshots: [snapshot("2026-11-24T09:00:00Z")], last_backup: late })), undefined);
  // A last backup that worked, none, or a failure the light words otherwise.
  assert.equal(view.failedBackup(backups({ last_backup: { ...late, status: "succeeded" } })), undefined);
  assert.equal(view.failedBackup(backups()), undefined);
  assert.equal(view.failedBackup(backups({ configured: false, last_backup: late })), undefined, "Backups not set up says more");
  assert.equal(view.failedBackup(backups({ ready: false, last_backup: late })), undefined, "Backups cannot run says more");
  assert.equal(view.failedBackup(backups({ last_backup: failedJob("not a time") })), undefined);
  // The light and the rule agree in every case above.
  for (const change of [{ last_backup: late }, { snapshots: [snapshot("2026-11-24T09:00:00Z")], last_backup: late }, { configured: false, last_backup: late }, {}]) {
    assert.equal(view.backupFact(backups(change), false, now).text === "Last backup failed", view.failedBackup(backups(change)) !== undefined, JSON.stringify(change));
  }
});

test("a customer's Home words a failed backup: when, why, the step the customer can take, the newest backup that worked", () => {
  const { formatWhen } = backupsApi;
  const late = { kind: "backup", status: "failed", started_at: "2026-11-24T02:30:00Z", finished_at: "2026-11-24T02:31:00Z", actor: "scheduler", message: "The backup storage could not be reached." };
  assert.deepEqual(view.backupNote(backups({ snapshots: [snapshot("2026-11-23T02:30:00Z")], last_backup: late })), { failed: {
    when: formatWhen("2026-11-24T02:31:00Z", "UTC"), why: "The backup storage could not be reached.",
    next: "Ask your host to check the failure and run another backup.", newest: formatWhen("2026-11-23T02:30:00Z", "UTC"),
    detail: `It failed ${formatWhen("2026-11-24T02:31:00Z", "UTC")}. The backup storage could not be reached. The newest backup is from ${formatWhen("2026-11-23T02:30:00Z", "UTC")}.` } });
  // In the backups' time zone, and with the host named when it has a name.
  const named = view.backupNote(backups({ timezone: "Asia/Karachi", last_backup: late }), "HostLelo (your host)").failed;
  assert.equal(named.when, formatWhen("2026-11-24T02:31:00Z", "Asia/Karachi"));
  assert.equal(named.next, "Ask HostLelo (your host) to check the failure and run another backup.");
  assert.equal(named.newest, undefined, "no backup was ever made");
  assert.match(named.detail, / There is no backup of the website yet\.$/, "the backups were listed, and there are none");
  // Nothing to say when the last backup did not fail (failedBackup's rule).
  assert.deepEqual(view.backupNote(backups({ snapshots: [snapshot("2026-11-24T09:00:00Z")], last_backup: late })), {});
  assert.deepEqual(view.backupNote(backups({ configured: false, last_backup: late })), {});
  assert.deepEqual(view.backupNote(backups()), {});
});

test("a failed backup never claims there is no backup when the backups were not listed", () => {
  const { formatWhen } = backupsApi;
  const late = { kind: "backup", status: "failed", started_at: "2026-11-24T02:30:00Z", finished_at: "2026-11-24T02:31:00Z", actor: "scheduler", message: "The backup storage could not be reached." };
  // The backup storage could not list them: the read answers snapshots [] and says why.
  const unlisted = view.backupNote(backups({ snapshots: [], snapshots_error: "The backup storage server could not be reached, so the backups cannot be listed.", last_backup: late }));
  assert.equal(unlisted.failed.detail, `It failed ${formatWhen("2026-11-24T02:31:00Z", "UTC")}. The backup storage could not be reached.`);
  assert.doesNotMatch(JSON.stringify(unlisted), /There is no backup/);
  assert.equal(unlisted.failed.newest, undefined);
  // The Websites list carries the last backup alone (no list, no time zone): the same, on the reader's clock.
  const fromList = view.backupNote({ last_backup: late });
  assert.equal(fromList.failed.detail, `It failed ${formatWhen("2026-11-24T02:31:00Z")}. The backup storage could not be reached.`);
  assert.doesNotMatch(JSON.stringify(fromList), /There is no backup/);
  // Without the backups' state, a failure is still a failure: the backup tools
  // that could not run are the server's reason, not a reason to say nothing.
  assert.equal(view.failedBackup({ last_backup: late }), late);
  assert.equal(view.backupNote({ last_backup: { ...late, status: "succeeded" } }).failed, undefined);
  assert.equal(view.backupNote({ last_backup: null }).failed, undefined);
  // The website's page says the same: its light and its checklist line do not say "No backup yet".
  const page = backups({ snapshots: [], snapshots_error: "The backup storage server could not be reached, so the backups cannot be listed." });
  assert.deepEqual(view.backupFact(page, false, now), { id: "backup", tone: "neutral", text: "Backups not listed" });
  assert.equal(view.backupFact(page, false, now, "2026-11-24T08:00:00Z").text, "Backups not listed");
  assert.equal(view.backupFact({ ...page, last_backup: late }, false, now).text, "Last backup failed");
});

test("an alias without coverage distinguishes pending from a DNS problem without promising issuance", () => {
  assert.deepEqual(view.aliasFact("on"), { tone: "ok", text: "HTTPS" });
  assert.deepEqual(view.aliasFact("pending"), { tone: "neutral", text: "No certificate yet" });
  assert.deepEqual(view.aliasFact("waiting_for_dns"), { tone: "attention", text: "Check DNS" });
  assert.equal(view.aliasFact("off").text, "http only");
  // With a temporary certificate the alias answers https too.
  assert.equal(view.aliasFact("off", true).text, "No certificate");
});

test("only the checklist lines that need the person are kept", () => {
  const lines = [
    { id: "serving", label: "Serving visitors", state: "ok", detail: "" },
    { id: "https", label: "HTTPS certificate", state: "problem", detail: "", fix: "domains" },
    { id: "disk", label: "Disk space", state: "checking", detail: "" },
    { id: "backups", label: "Recent backup", state: "attention", detail: "", fix: "backups" },
  ];
  assert.deepEqual(view.needsAttention(lines).map((line) => line.id), ["https", "backups"]);
  // The checklist's own line says whether a missing backup needs a look
  // (site-page.ts): needsAttention takes it as it is.
  const noBackup = [{ id: "backups", label: "Recent backup", state: "attention", detail: "No backup yet. Backups run every night at 02:30.", fix: "backups" }];
  assert.equal(view.needsAttention(noBackup).length, 1);
  assert.equal(view.needsAttention.length, 1, "it takes the lines alone");
});

// The Overview's header light and its "needs a look" list say the same of
// a website with no backup, for an admin and a customer, by the one rule
// (site-page.ts awaitsFirstNightly): waiting for its first nightly backup,
// with when it comes, or never backed up, which needs a look. The answer
// is the website's own backups (GET /api/v1/websites/sites/{account_id}/
// backups), whose waits_first_nightly the server decides; an older server
// does not send it, and the 48-hour rule decides.
const noBackupCases = [
  ["the server says it waits, made weeks ago", "2026-11-01T10:00:00Z", true, true],
  ["the server says it waits, made this morning", "2026-11-24T08:00:00Z", true, true],
  ["the nightly backups stopped: made this morning, no backup is sure to come", "2026-11-24T08:00:00Z", false, false],
  ["the server says it does not, made 4 days ago", "2026-11-20T10:00:00Z", false, false],
  ["an older server: made 30 hours ago", "2026-11-23T04:00:00Z", undefined, true],
  ["an older server: made 4 days ago", "2026-11-20T10:00:00Z", undefined, false],
];
const checklistDetail = (site) => ({ account_id: "a".repeat(32), username: "example", domain: "example.com", kind: "wordpress", php_version: "8.3", php_versions: ["8.3"], revision: 4, site_folder_changed: false, aliases: [], redirect_count: 0, ...site });
test("the Overview's light and its needs-a-look list agree on a website with no backup", () => {
  for (const [name, made, flag, waits] of noBackupCases) {
    const answer = backups(flag === undefined ? {} : { waits_first_nightly: flag });
    const site = { state: "active", https: { on: true, not_after: "2027-02-21T12:30:00Z" }, created_at: made };
    const fact = view.headerFacts(site, answer, false, now).find((f) => f.id === "backup");
    assert.deepEqual(fact, waits ? { id: "backup", tone: "neutral", text: "First backup at the next nightly backup", when: "02:30 server time" } : { id: "backup", tone: "attention", text: "No backup yet" }, name);
    for (const restricted of [false, true]) {
      const lines = page.healthChecklist(checklistDetail(site), { failed: false }, { data: answer, failed: false }, now, restricted);
      assert.equal(view.needsAttention(lines).some((l) => l.id === "backups"), !waits, `${name} (${restricted ? "customer" : "admin"})`);
    }
  }
});

// A website whose hosting account needs a check (recovery_required): the
// nightly backup skips it (TakesNightly in internal/sitebackups/manager.go),
// so with no backup neither its light nor its checklist promises a first
// nightly backup, whatever the answer says and however new it is, and
// both readers are told it needs a look.
test("the Overview of a website that needs a check promises no nightly backup", () => {
  for (const flag of [true, false, undefined]) {
    const answer = backups(flag === undefined ? {} : { waits_first_nightly: flag });
    const site = { state: "recovery_required", https: { on: true, not_after: "2027-02-21T12:30:00Z" }, created_at: "2026-11-24T08:00:00Z" };
    const facts = view.headerFacts(site, answer, false, now);
    assert.deepEqual(facts.find((f) => f.id === "backup"), { id: "backup", tone: "attention", text: "No backup yet" }, `flag ${flag}`);
    for (const restricted of [false, true]) {
      const lines = page.healthChecklist(checklistDetail(site), { failed: false }, { data: answer, failed: false }, now, restricted);
      const said = JSON.stringify([facts, view.needsAttention(lines)]);
      assert.ok(view.needsAttention(lines).some((l) => l.id === "backups"), `flag ${flag} (${restricted ? "customer" : "admin"})`);
      assert.doesNotMatch(said, /next nightly backup|every night/, `flag ${flag} (${restricted ? "customer" : "admin"})`);
    }
  }
});

// ---- The websites list: search, filters, the address and the Customer column ----

const customersLib = await import(moduleURL(read("./website-customers.ts")));
const siteId = (letter) => letter.repeat(32);
const listed = (letter, domain, state = "active", aliases = []) => ({ account_id: siteId(letter), domain, state, aliases: aliases.map((name) => ({ name, https: "on" })) });
const listedSites = [
  listed("a", "blog.example.com"),
  listed("b", "shop.example.com", "suspended"),
  listed("c", "old.example.org", "recovery_required"),
  listed("d", "bakery.example.net", "active", ["www.bakery.example.net", "cakes.example.net"]),
  listed("e", "gone.example.org", "partly_deleted"),
  listed("f", "new.example.com", "something_new"),
];
const whose = customersLib.loginsByWebsite([
  { username: "alice", websites: [siteId("a"), siteId("d")] },
  { username: "bob", websites: [siteId("d")] },
  { username: "carol", websites: [siteId("b")] },
]);
const domains = (sites) => sites.map((site) => site.domain);
const filter = (change = {}) => ({ ...view.noWebsiteFilter, ...change });

test("the address is read into a filter, and anything unknown is no filter", () => {
  assert.deepEqual(view.websiteListFilter({}), view.noWebsiteFilter);
  assert.deepEqual(view.websiteListFilter({ q: "shop", status: "suspended", customer: "none", plan: "Starter", sort: "disk" }), { query: "shop", status: "suspended", customer: "none", plan: "Starter", sort: "disk" });
  // The router reads ?q=12 as a number and ?q=true as a boolean.
  assert.equal(view.websiteListFilter({ q: 12 }).query, "12");
  assert.equal(view.websiteListFilter({ q: true }).query, "true");
  assert.deepEqual(view.websiteListFilter({ q: ["a"], status: "deleted", customer: "alice", sort: "oldest" }), view.noWebsiteFilter);
  assert.deepEqual(view.websiteListFilter({ status: 1, customer: null }), view.noWebsiteFilter);
  assert.equal(view.websiteListFilter({ q: "x".repeat(300) }).query.length, 100);
});

test("the address keeps only what differs from the whole list, and round-trips", () => {
  assert.deepEqual(view.websiteListSearch(view.noWebsiteFilter), { q: undefined, status: undefined, customer: undefined, plan: undefined, sort: undefined });
  assert.deepEqual(view.websiteListSearch(filter({ query: "   " })), { q: undefined, status: undefined, customer: undefined, plan: undefined, sort: undefined });
  const chosen = { query: "shop ", status: "attention", customer: "none", plan: "Big sites", sort: "full" };
  assert.deepEqual(view.websiteListSearch(chosen), { q: "shop ", status: "attention", customer: "none", plan: "Big sites", sort: "full" });
  assert.deepEqual(view.websiteListFilter(view.websiteListSearch(chosen)), chosen);
  for (const option of view.websiteStatusOptions) assert.equal(view.websiteListFilter({ status: option.value }).status, option.value);
  for (const option of view.websiteSortOptions) assert.equal(view.websiteListFilter({ sort: option.value }).sort, option.value);
});

test("the order: as the server gave them, by name, by disk use, or by how close to the limit", () => {
  const used = (domain, disk_used_bytes, disk_limit_bytes) => ({ domain, ...(disk_limit_bytes === undefined ? {} : { usage: { disk_used_bytes, disk_limit_bytes } }) });
  const list = [used("m.example", 50, 100), used("b.example", 300, 1000), used("z.example"), used("a.example", 400, 0), used("c.example", 60, 50)];
  const order = (sort) => view.sortWebsites(list, sort).map((site) => site.domain[0]).join("");
  assert.equal(order("newest"), "mbzac");
  assert.equal(order("name"), "abcmz");
  assert.equal(order("disk"), "abcmz");
  const visited = [["a", 5], ["b"], ["c", 900], ["d", 0]].map(([domain, traffic_bytes]) => ({ domain, ...(traffic_bytes === undefined ? {} : { usage: { disk_used_bytes: 1, disk_limit_bytes: 2, traffic_bytes } }) }));
  assert.equal(view.sortWebsites(visited, "traffic").map((site) => site.domain).join(""), "cadb");
  // No limit to be close to, or no reading: last, in the order they came.
  assert.equal(order("full"), "cmbza");
  assert.equal(list.map((site) => site.domain[0]).join(""), "mbzac");
  assert.equal(view.websitesCaption("newest"), "Your websites, newest first");
  for (const option of view.websiteSortOptions) assert.match(view.websitesCaption(option.value), /^Your websites, [a-z]/);
  // The oldest PHP version first, as versions and not as numbers; not reported: last.
  const php = ["8.3", "", "7.4", "8.10", "8.3", "8.9"].map((php_version, n) => ({ domain: `${n}.example`, php_version }));
  assert.equal(view.sortWebsites(php, "php").map((site) => site.domain[0]).join(""), "204531");
});

test("a filter is active when it can hide a website", () => {
  assert.equal(view.websiteFilterActive(view.noWebsiteFilter), false);
  assert.equal(view.websiteFilterActive(filter({ query: "  " })), false);
  assert.equal(view.websiteFilterActive(filter({ sort: "disk" })), false);
  assert.equal(view.websiteFilterActive(filter({ query: "a" })), true);
  assert.equal(view.websiteFilterActive(filter({ status: "live" })), true);
  assert.equal(view.websiteFilterActive(filter({ customer: "none" })), true);
});

test("every state is in exactly one status choice", () => {
  assert.equal(view.websiteStatusGroup("active"), "live");
  assert.equal(view.websiteStatusGroup("suspended"), "suspended");
  for (const state of ["recovery_required", "partly_deleted", "something_new", ""]) assert.equal(view.websiteStatusGroup(state), "attention", state);
  const counted = ["live", "suspended", "attention"].map((status) => view.filterWebsites(listedSites, filter({ status })).length);
  assert.deepEqual(counted, [2, 1, 3]);
  assert.equal(counted.reduce((sum, count) => sum + count, 0), listedSites.length);
  assert.deepEqual(view.websiteStatusOptions.map((option) => option.label), ["All statuses", "Live", "Suspended", "Needs attention"]);
});

test("search narrows by name and other domains, whatever the case, and keeps the order", () => {
  assert.deepEqual(view.filterWebsites(listedSites, view.noWebsiteFilter), listedSites);
  assert.deepEqual(domains(view.filterWebsites(listedSites, filter({ query: "EXAMPLE.org" }))), ["old.example.org", "gone.example.org"]);
  assert.deepEqual(domains(view.filterWebsites(listedSites, filter({ query: " cakes " }))), ["bakery.example.net"]);
  // Every word must be found, in any of the website's names.
  assert.deepEqual(domains(view.filterWebsites(listedSites, filter({ query: "bakery www" }))), ["bakery.example.net"]);
  assert.deepEqual(view.filterWebsites(listedSites, filter({ query: "bakery shop" })), []);
  assert.deepEqual(view.filterWebsites(listedSites, filter({ query: "nothing-like-this" })), []);
  assert.deepEqual(domains(view.filterWebsites(listedSites, filter({ query: "example", status: "suspended" }))), ["shop.example.com"]);
});

test("a search finds a website by its hosting account's name", () => {
  const named = listedSites.map((site, i) => ({ ...site, username: `acct${i}` }));
  assert.deepEqual(domains(view.filterWebsites(named, filter({ query: "ACCT1" }))), [named[1].domain]);
  assert.deepEqual(view.filterWebsites(listedSites, filter({ query: "acct1" })), []);
});

test("a search finds a website by the admin's note of it", () => {
  const noted = listedSites.map((site) => site.domain === "shop.example.com" ? { ...site, note: { text: "Pays by bank\ntransfer" } } : site);
  assert.deepEqual(domains(view.filterWebsites(noted, filter({ query: "TRANSFER" }))), ["shop.example.com"]);
  assert.deepEqual(domains(view.filterWebsites(noted, filter({ query: "shop transfer" }))), ["shop.example.com"]);
  assert.deepEqual(view.filterWebsites(listedSites, filter({ query: "transfer" })), []);
});

test("with the customers known, a search finds their names and No customer can be filtered for", () => {
  assert.deepEqual(domains(view.filterWebsites(listedSites, filter({ query: "alice" }), whose)), ["blog.example.com", "bakery.example.net"]);
  assert.deepEqual(domains(view.filterWebsites(listedSites, filter({ query: "bob" }), whose)), ["bakery.example.net"]);
  assert.deepEqual(domains(view.filterWebsites(listedSites, filter({ customer: "none" }), whose)), ["old.example.org", "gone.example.org", "new.example.com"]);
  assert.deepEqual(domains(view.filterWebsites(listedSites, filter({ customer: "none", status: "attention", query: "old" }), whose)), ["old.example.org"]);
});

test("without the customers, nothing is hidden for a reason the list cannot show", () => {
  // A customer's own list, or the customers could not be read.
  assert.deepEqual(view.filterWebsites(listedSites, filter({ customer: "none" })), listedSites);
  assert.deepEqual(view.filterWebsites(listedSites, filter({ query: "alice" })), []);
  // An empty map is an answer: no website has a customer.
  assert.deepEqual(view.filterWebsites(listedSites, filter({ customer: "none" }), new Map()), listedSites);
});

// A list with two plans, a website without one, and a partly deleted one.
const planned = [
  { ...listed("a", "blog.example.com"), plan: { name: "Starter" } },
  { ...listed("b", "shop.example.com"), plan: { name: "Business" } },
  listed("c", "own.example.org"),
  listed("d", "gone.example.org", "partly_deleted"),
  { ...listed("e", "old.example.org"), plan: { name: "Starter" } },
];

test("the list can be narrowed to one plan, or to the websites without one", () => {
  assert.deepEqual(domains(view.filterWebsites(planned, filter({ plan: "Starter" }))), ["blog.example.com", "old.example.org"]);
  assert.deepEqual(domains(view.filterWebsites(planned, filter({ plan: "starter", query: "old" }))), ["old.example.org"]);
  assert.deepEqual(domains(view.filterWebsites(planned, filter({ plan: view.noPlan }))), ["own.example.org"]);
  assert.deepEqual(view.filterWebsites(planned, filter({ plan: "Gone" })), []);
  assert.equal(view.websiteFilterActive(filter({ plan: "Starter" })), true);
  assert.equal(view.websiteFilterWords(filter({ query: "shop", plan: "Starter" })), 'the search "shop", the plan Starter');
  assert.equal(view.websiteFilterWords(filter({ plan: view.noPlan })), '"Custom, no plan"');
});

test("a website whose plan the server could not tell is not hidden by it", () => {
  const unknown = [{ ...listed("a", "blog.example.com"), plan_unknown: true }, planned[1]];
  assert.deepEqual(domains(view.filterWebsites(unknown, filter({ plan: "Starter" }))), ["blog.example.com"]);
  assert.deepEqual(domains(view.filterWebsites(unknown, filter({ plan: view.noPlan }))), ["blog.example.com"]);
});

test("the plan choices are the plans of the list, and none when there is nothing to tell apart", () => {
  const values = (sites, asked = "") => view.websitePlanOptions(sites, asked).map((option) => option.value);
  assert.deepEqual(view.websitePlanOptions(planned, ""), [{ value: "", label: "Any plan" }, { value: "Business", label: "Business" }, { value: "Starter", label: "Starter" }, { value: "custom", label: "Custom, no plan" }]);
  assert.deepEqual(values([planned[0], planned[4]]), []);
  assert.deepEqual(values([planned[2], planned[3]]), []);
  assert.deepEqual(values([planned[0], planned[2]]), ["", "Starter", "custom"]);
  // What a link asks for is a choice, also when no website is on it.
  assert.deepEqual(values([planned[0]], "Old name"), ["", "Old name", "Starter"]);
  assert.deepEqual(values([planned[0]], "starter"), ["", "Starter"]);
  assert.deepEqual(values([planned[0]], "Custom"), ["", "Starter", "custom"]);
});

test("the count says how many of how many while a filter is on", () => {
  assert.equal(view.websitesCountText(0, 0, false), "");
  assert.equal(view.websitesCountText(1, 1, false), "1 website");
  assert.equal(view.websitesCountText(12, 12, false), "12 websites");
  assert.equal(view.websitesCountText(3, 12, true), "3 of 12 websites");
  assert.equal(view.websitesCountText(0, 12, true), "0 of 12 websites");
  assert.equal(view.websitesCountText(1, 1, true), "1 of 1 website");
  assert.equal(view.websitesCountText(12, 12, true), "12 of 12 websites");
});

test("an empty result says what was asked", () => {
  assert.equal(view.websiteFilterWords(filter({ query: " shop " })), 'the search "shop"');
  assert.equal(view.websiteFilterWords(filter({ status: "attention" })), "the status Needs attention");
  assert.equal(view.websiteFilterWords(filter({ customer: "none" })), '"No customer"');
  assert.equal(view.websiteFilterWords(filter({ query: "shop", status: "suspended", customer: "none" })), 'the search "shop", the status Suspended, "No customer"');
  assert.equal(view.websiteFilterWords(view.noWebsiteFilter), "");
});

test("the Customer column's names read the same as the shared label", () => {
  const spoken = ({ shown, more }) => shown.length === 0 ? "No customer" : more > 0 ? `${shown.join(" and ")} and ${more} more` : shown.join(" and ");
  for (const names of [[], ["alice"], ["alice", "bob"], ["alice", "bob", "carol"], ["alice", "bob", "carol", "dave", "erin"]]) {
    assert.equal(spoken(view.customerNames(names)), customersLib.customerLabel(names), names.join(","));
  }
  assert.deepEqual(view.customerNames(["alice", "bob", "carol"]), { shown: ["alice"], more: 2 });
  assert.deepEqual(view.customerNames(whose.get(siteId("d"))), { shown: ["alice", "bob"], more: 0 });
});
