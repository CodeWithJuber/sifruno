// Alerts: the wording, the webhook check, where each finding is fixed,
// the answer's shape, and the three requests, with synthetic values and
// fetch answers; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./alerts-api.ts", import.meta.url), "utf8");
const al = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const hook = "https://hooks.example.test/services/SYNTHETIC";
const csrf = "c".repeat(43);
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const disk = { key: "disk:disk-1", kind: "disk", title: "Volume 1 is 91% full", detail: "9.0 GB of 100.0 GB is free.", since: "2026-12-11T12:00:00Z" };
const siteId = "a".repeat(32);
const cert = { key: `certificate:${siteId}`, kind: "certificate", title: "The certificate of shop.example.com expires in 9 days", detail: "It ends on 20 December 2026 (UTC).", since: "2026-12-11T12:00:00Z", website: siteId };
// The three kinds the server added (internal/alerts/checks.go), in its words.
const otherId = "b".repeat(32);
const since = "2026-12-11T12:00:00Z";
const diskNext = "On the website's Settings page, increase the limit under Disk space if available, or delete unneeded files on the Files page.";
const usageNear = { key: `website-disk:${siteId}:near`, kind: "website-disk", title: "shop.example.com has used 84% of its disk space", detail: `It uses 870 MB of its 1.0 GB disk limit. When it is full, it cannot take uploads, and new files fail to save. ${diskNext}`, since, website: siteId };
const usageFull = { ...usageNear, key: `website-disk:${siteId}:full`, title: "shop.example.com has used all of its disk space", detail: `It uses 1.0 GB of its 1.0 GB disk limit, so it cannot take uploads, and new files fail to save. ${diskNext}` };
const recovery = { key: `recovery:${siteId}`, kind: "recovery", title: "The hosting account of shop.example.com needs a check", detail: "Until it is checked, the server refuses every change to every hosting account. New websites and moves … all wait.", since, website: siteId };
const recoveryAccount = { key: `recovery:${otherId}`, kind: "recovery", title: "The hosting account of plain.example.com needs a check", detail: "Until it is checked, the server refuses every change to every hosting account.", since };
const restore = { key: `restore-test:${siteId}`, kind: "restore-test", title: "The last restore test failed on shop.example.com", detail: "The test that ran at 03:12 on 10 December 2026 (UTC) failed: The drill could not restore the latest backup.", since, website: siteId };
const state = (over = {}) => ({ enabled: true, webhook_set: true, webhook_host: "hooks.example.test", findings: [disk, cert], checked_at: "2026-12-11T12:05:00Z", last_delivery: null, revision: 3, ...over });

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("the checks are stated with their thresholds", () => {
  assert.deepEqual([...al.whatIsChecked(al.standardLimits)], [
    "A disk volume is 85% full or more.",
    "A website has used 80% or more of its disk space.",
    "A website has used 80% or more of the traffic its plan names for a month.",
    "A website's certificate ends within 14 days, or has ended.",
    "A website's last backup failed, or the last copy of the server's own settings did.",
    "A hosting account needs a check, which holds up every change to every hosting account.",
    "The last restore test failed.",
    "OpenLiteSpeed, MariaDB, the Panel helper, or the DNS or mail server, where this server has one, has stopped.",
    "A second name server, where this server has one, does not answer or stays behind.",
    "AI help raised a website's PHP limit by itself, where an admin turned that on, or gave up on one.",
  ]);
  assert.match(al.webhookHow, /incoming webhook/);
  assert.doesNotMatch(al.webhookHow, /Slack|Discord|Teams|Zapier/);
  assert.equal(al.webhookState({ enabled: true, webhook_set: true, webhook_host: "hooks.example.net" }), "On, to hooks.example.net");
  assert.equal(al.webhookState({ enabled: false, webhook_set: true, webhook_host: "hooks.example.net" }), "Off. An address at hooks.example.net is saved.");
  assert.equal(al.webhookState({ enabled: false, webhook_set: false, webhook_host: "" }), "Off");
  assert.doesNotMatch(al.webhookHelp, /Slack|Discord|Teams|Zapier/);
});

test("service outages link to Server health and distinguish visitor impact", () => {
  for (const kind of ["web-service", "database-service", "broker-service", "dns-service", "mail-service"]) {
    const finding = { ...disk, kind, key: `${kind}:stopped` };
    assert.equal(al.fixHref(al.fixLink(finding)), "/server");
    assert.equal(al.findingTone(finding), "danger");
    assert.equal(al.findingImpact(finding), ["broker-service", "mail-service"].includes(kind) ? "data" : "visitors");
  }
});

test("each finding links to the screen that fixes it", () => {
  assert.deepEqual(al.fixLink(disk), { page: "storage", label: "Open Server, Storage" });
  assert.deepEqual(al.fixLink(cert), { page: "site-domains", accountId: siteId, label: "Open its Domains and SSL page" });
  assert.deepEqual(al.fixLink({ ...cert, kind: "backup", key: `backup:${siteId}` }), { page: "site-backups", accountId: siteId, label: "Open its Backups page" });
  assert.equal(al.fixLink({ ...cert, website: undefined }), undefined);
  assert.deepEqual(al.fixLink(usageNear), { page: "site-settings", accountId: siteId, label: "Open its Settings page" });
  assert.deepEqual(al.fixLink(usageFull), { page: "site-settings", accountId: siteId, label: "Open its Settings page" });
  assert.equal(al.fixLink({ ...usageNear, website: undefined }), undefined);
  // A hosting account that needs a check: a website's Settings page, where
  // Use current public_html is; another hosting account's list.
  assert.deepEqual(al.fixLink(recovery), { page: "site-settings", accountId: siteId, label: "Open its Settings page" });
  assert.deepEqual(al.fixLink(recoveryAccount), { page: "accounts", label: "Open Hosting accounts" });
  // The restore test is the server's: Server, Backups, whatever website it was.
  assert.deepEqual(al.fixLink(restore), { page: "backups", label: "Open Server, Backups" });
  assert.deepEqual(al.fixLink({ ...restore, website: undefined }), { page: "backups", label: "Open Server, Backups" });
  // The copy of the server's own settings is a failed backup of no website.
  assert.deepEqual(al.fixLink({ ...cert, kind: "backup", key: "backup:server", website: undefined }), { page: "backups", label: "Open Server, Backups" });
  // A kind this page does not know has no link of its own.
  assert.equal(al.fixLink({ ...disk, kind: "cpu" }), undefined);
});

test("the status line and the sending line", () => {
  const now = new Date("2026-12-11T12:08:30Z");
  assert.equal(al.statusLine({ findings: [], checked_at: null }, now), "Not checked yet. The first check runs within a minute of the panel starting, then every 5 minutes.");
  assert.equal(al.statusLine({ findings: [], checked_at: "2026-12-11T12:05:00Z" }, now), "Everything checked is fine. Last checked 3 minutes ago.");
  assert.equal(al.statusLine({ findings: [disk], checked_at: "2026-12-11T12:08:00Z" }, now), "1 thing needs attention. Last checked just now.");
  assert.equal(al.statusLine({ findings: [disk, cert], checked_at: "2026-12-11T11:07:00Z" }, now), "2 things need attention. Last checked 1 hour ago.");
  assert.equal(al.ago("2026-12-08T12:00:00Z", now), "3 days ago");
  assert.equal(al.ago("not a time", now), "at an unknown time");
  assert.equal(al.sendingLine({ enabled: true, webhook_set: false, webhook_host: "" }), "No address is set, so alerts are shown here only.");
  assert.equal(al.sendingLine({ enabled: false, webhook_set: true, webhook_host: "hooks.example.test" }), "Alerts are off: nothing is sent to hooks.example.test. Turn them on to be told.");
  assert.match(al.sendingLine({ enabled: true, webhook_set: true, webhook_host: "hooks.example.test" }), /^Alerts are on: the panel tells hooks.example.test/);
});

test("the last delivery in words", () => {
  const d = al.deliveryLine({ at: "2026-12-11T12:00:00Z", test: true, delivered: true, status: 200, reason: "Delivered: the receiver answered HTTP 200." }, "en-GB");
  assert.equal(d.ok, true);
  assert.match(d.headline, /^Test alert, .*2026.*: delivered\.$/);
  const f = al.deliveryLine({ at: "2026-12-11T12:00:00Z", test: false, delivered: false, status: 404, reason: "Not delivered: the receiver refused it (HTTP 404)." });
  assert.equal(f.ok, false);
  assert.match(f.headline, /^Last alert, .*: not delivered\.$/);
});

test("the webhook address is checked as the server checks it", () => {
  for (const ok of [hook, "https://10.0.0.5:8443/hook", "https://chat.example.com/hooks/abc?x=1"]) assert.equal(al.webhookProblem(ok), "", ok);
  for (const bad of ["http://hooks.example.test/x", "ftp://x", "https://", "https:///x", "https://@hooks.example.test/x", "https://u:p@hooks.example.test/x", "https://hooks.example.test\\x", "javascript:alert(1)"]) {
    assert.match(al.webhookProblem(bad), /whole https:\/\/ address/, bad);
  }
  assert.match(al.webhookProblem("https://hooks.example.test/a b"), /space or a line break/);
  assert.match(al.webhookProblem("https://hooks.example.test/a\nb"), /space or a line break/);
  assert.match(al.webhookProblem("https://hooks.example.test/a\u0085b"), /space or a line break/);
  assert.equal(al.webhookProblem(`https://h.example.test/${"a".repeat(2048 - 23)}`), "");
  assert.match(al.webhookProblem(`https://h.example.test/${"a".repeat(2049 - 23)}`), /longer than 2048 characters/);
  assert.equal(al.webhookProblem(""), "Enter the webhook address, or choose Cancel.");
  // A long hostile value is answered at once.
  const start = performance.now();
  al.webhookProblem(`https://${"@".repeat(200000)}`);
  al.webhookProblem("https://" + "a/".repeat(200000));
  assert.ok(performance.now() - start < 500);
});

test("the save body sends the address only when it changes", () => {
  assert.deepEqual(al.saveBody(true, undefined, 3), { enabled: true, expected_revision: 3 });
  assert.deepEqual(al.saveBody(false, "", 3), { enabled: false, webhook: "", expected_revision: 3 });
  assert.deepEqual(al.saveBody(true, hook, 0), { enabled: true, webhook: hook, expected_revision: 0 });
});

test("the answer's shape", () => {
  assert.deepEqual(al.parseAlerts({ $schema: "x", ...state() }), state());
  assert.deepEqual(al.parseAlerts(state({ findings: [], checked_at: null })), state({ findings: [], checked_at: null }));
  const delivered = { at: "2026-12-11T12:00:00Z", test: true, delivered: true, status: 200, reason: "Delivered." };
  assert.deepEqual(al.parseAlerts(state({ last_delivery: delivered })).last_delivery, delivered);
  for (const bad of [
    null, [], state({ webhook: hook }), state({ enabled: "yes" }), state({ revision: -1 }), state({ checked_at: 5 }),
    state({ findings: [{ ...cert, website: "../x" }] }), state({ findings: [{ ...cert, website: "A".repeat(32) }] }), state({ findings: [{ ...disk, extra: 1 }] }),
    state({ last_delivery: { ...delivered, status: "200" } }), state({ last_delivery: undefined }),
    // A kind is a plain word: anything else refuses the answer.
    ...["", "CPU", "a b", "<img>", "x".repeat(41), 5, null].map((kind) => state({ findings: [{ ...disk, kind }] })),
  ]) assert.equal(al.parseAlerts(bad), undefined, JSON.stringify(bad));
});

test("the answer with the new kinds, and a kind this page does not know", () => {
  const all = [usageNear, usageFull, recovery, recoveryAccount, restore];
  assert.deepEqual(al.parseAlerts(state({ findings: all })).findings, all);
  // A newer server's kind is kept with its own words, so one finding the
  // page does not know neither hides the others nor the form; it has no
  // link of its own (Home sends it to Settings, Alerts) and is not urgent.
  const newer = { key: "cpu:1", kind: "cpu-load", title: "The processor has been busy for an hour", detail: "Something runs all the time.", since };
  const read = al.parseAlerts(state({ findings: [disk, newer] }));
  assert.deepEqual(read.findings, [disk, newer]);
  assert.equal(al.fixLink(newer), undefined);
  assert.equal(al.findingImpact(newer), "soon");
  assert.equal(al.findingTone(newer), "warning");
  assert.equal(al.knownKind(newer.kind), false);
  for (const f of [disk, cert, ...all]) assert.equal(al.knownKind(f.kind), true, f.kind);
});

test("what AI help did by itself leads to the website's Settings page", () => {
  const website = "a".repeat(32);
  const raised = { key: `ai-help:${website}:memory_limit:1`, kind: "ai-help", title: "AI help raised memory_limit on bakery.example.com from 128M to 256M", detail: "x", since, website };
  assert.deepEqual(al.parseAlerts(state({ findings: [raised] })).findings, [raised]);
  assert.equal(al.fixHref(al.fixLink(raised)), `/websites/sites/${website}/settings`);
  assert.equal(al.fixLink({ ...raised, website: undefined }), undefined);
});

// The numbers and kinds the page states are the server's: the Go
// constants (internal/alerts/alerts.go), and the website page's own disk
// line (site-tools-api.ts usageWarningPercent).
test("the thresholds and kinds are the server's", () => {
  const go = readFileSync(new URL("../../../internal/alerts/alerts.go", import.meta.url), "utf8");
  const tools = readFileSync(new URL("./site-tools-api.ts", import.meta.url), "utf8");
  const number = (name) => Number(new RegExp(`\\b${name}\\s*=\\s*(\\d+)`).exec(go)[1]);
  assert.equal(al.diskFullPercent, number("DiskFullPercent"));
  assert.equal(al.certificateDays, number("CertificateDays"));
  assert.equal(al.websiteDiskPercent, number("WebsiteDiskNearPercent"));
  assert.equal(al.websiteTrafficPercent, number("WebsiteTrafficNearPercent"));
  assert.equal(al.websiteTrafficPercent, Number(/export const trafficNearPercent = (\d+);/.exec(tools)[1]));
  assert.equal(al.websiteDiskPercent, Number(/export const usageWarningPercent = (\d+);/.exec(tools)[1]));
  const limits = readFileSync(new URL("../../../internal/alerts/limits.go", import.meta.url), "utf8");
  assert.deepEqual([al.minLimit, al.maxLimit], ["MinLimit", "MaxLimit"].map((name) => Number(new RegExp(`\\b${name}\\s*=\\s*(\\d+)`).exec(limits)[1])));
  const kinds = [...go.matchAll(/\bKind[A-Za-z]+\s*=\s*"([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual([...al.findingKinds].sort(), [...kinds].sort());
  assert.equal(kinds.length, 14);
});

test("read: the answer, and a failure in the house form", async () => {
  await withFetch(async (url, init) => {
    assert.equal(url, "/api/v1/alerts"); assert.equal(init.method, "GET"); assert.equal(init.body, undefined);
    return json(state());
  }, async () => assert.deepEqual(await al.getAlerts(), state()));
  await withFetch(async () => json({ status: 403, error: "customer_not_allowed", detail: "x" }, 403), async () => {
    await assert.rejects(al.getAlerts(), (e) => e instanceof al.AlertsError && e.message === "Alerts could not be loaded" && e.why === "Only an admin of this server can see and change alerts." && e.technical.includes("HTTP 403 (customer_not_allowed)"));
  });
  await withFetch(async () => json({ webhook: hook }), async () => {
    await assert.rejects(al.getAlerts(), (e) => e.why === "The server's answer was not in the form the panel expects.");
  });
  await withFetch(async () => { throw new TypeError("offline"); }, async () => {
    await assert.rejects(al.getAlerts(), (e) => e.status === 0 && e.why === "The panel could not reach its server.");
  });
});

test("save: what is sent, and what is not", async () => {
  const sent = [];
  await withFetch(async (url, init) => { sent.push({ url, method: init.method, body: JSON.parse(init.body), csrf: init.headers["X-CSRF-Token"] }); return json(state({ revision: 4 })); }, async () => {
    const saved = await al.saveAlerts(true, hook, 3, csrf);
    assert.equal(saved.revision, 4);
    await al.saveAlerts(false, undefined, 4, csrf);
    await al.saveAlerts(true, "", 4, csrf);
  });
  assert.deepEqual(sent, [
    { url: "/api/v1/alerts", method: "POST", body: { enabled: true, webhook: hook, expected_revision: 3 }, csrf },
    { url: "/api/v1/alerts", method: "POST", body: { enabled: false, expected_revision: 4 }, csrf },
    { url: "/api/v1/alerts", method: "POST", body: { enabled: true, webhook: "", expected_revision: 4 }, csrf },
  ]);
  let called = false;
  await withFetch(async () => { called = true; return json(state()); }, async () => {
    await assert.rejects(al.saveAlerts(true, "http://hooks.example.test/x", 3, csrf), (e) => e.status === 422 && e.field === "webhook" && !e.technical.includes("hooks.example.test"));
    await assert.rejects(al.saveAlerts(true, hook, 3, ""), (e) => e.status === 401);
  });
  assert.equal(called, false);
});

test("save: a stale save and a refused address", async () => {
  await withFetch(async () => json({ status: 409, detail: "Someone saved." }, 409), async () => {
    await assert.rejects(al.saveAlerts(true, undefined, 1, csrf), (e) => e.stale && e.message === "The alert settings were not saved" && e.next.startsWith("Load what is saved now"));
  });
  await withFetch(async () => json({ status: 422, detail: "The webhook address was not saved: the address must be a whole https:// address.", errors: [{ message: "alerts: the address failed the shape check", location: "body.webhook" }] }, 422), async () => {
    await assert.rejects(al.saveAlerts(true, hook, 1, csrf), (e) => e.field === "webhook" && e.why.startsWith("The webhook address was not saved"));
  });
});

test("test: what is sent, a delivered and a refused test", async () => {
  const sent = [];
  const delivered = { at: "2026-12-11T12:00:00Z", test: true, delivered: true, status: 200, reason: "Delivered: the receiver answered HTTP 200." };
  await withFetch(async (url, init) => { sent.push({ url, method: init.method, body: init.body }); return json(state({ last_delivery: delivered })); }, async () => {
    assert.deepEqual((await al.sendTestAlert(csrf)).last_delivery, delivered);
  });
  assert.deepEqual(sent, [{ url: "/api/v1/alerts/test", method: "POST", body: "{}" }]);
  await withFetch(async () => json({ status: 422, detail: "There is no address to send alerts to, so no test was sent." }, 422), async () => {
    await assert.rejects(al.sendTestAlert(csrf), (e) => e.message === "The test alert was not sent" && e.why.startsWith("There is no address") && e.next === "Save a webhook address first, then send a test.");
  });
});

// ---- A finding on Home ---------------------------------------------------------------

test("Home's short detail: the finding's first sentence, cut at a word when long", () => {
  assert.equal(al.shortDetail(disk), "9.0 GB of 100.0 GB is free.");
  assert.equal(al.shortDetail({ detail: "It ends on 20 December 2026 (UTC). The panel renews certificates 30 days before they end." }), "It ends on 20 December 2026 (UTC).");
  // A decimal point or a version is not the end of a sentence.
  assert.equal(al.shortDetail({ detail: "PHP 8.3 needs 1.5 GB more. Then try again." }), "PHP 8.3 needs 1.5 GB more.");
  assert.equal(al.shortDetail({ detail: "No full stop at all" }), "No full stop at all");
  assert.equal(al.shortDetail({ detail: "  Spaces around.  " }), "Spaces around.");
  const long = `The backup failed: ${"the storage did not answer and ".repeat(8)}nothing was kept. Open its Backups page.`;
  const short = al.shortDetail({ detail: long });
  assert.ok(Array.from(short).length <= al.shortDetailLetters, short);
  assert.ok(short.endsWith("…") && !short.endsWith(" …"), short);
  assert.ok(long.startsWith(short.slice(0, -1)), short);
  // A long hostile value (no spaces, many dots, letters outside Latin) is cut in one pass.
  const started = Date.now();
  const hostile = al.shortDetail({ detail: `${".".repeat(50000)}x${"é".repeat(50000)}` });
  const odd = al.shortDetail({ detail: "ب".repeat(200000) });
  assert.ok(Date.now() - started < 1000, "one pass, not a search that backtracks (a time limit: depends on how busy the machine is)");
  assert.ok(Array.from(hostile).length <= al.shortDetailLetters && Array.from(odd).length === al.shortDetailLetters, `${hostile.length} ${odd.length}`);
});

test("what a finding puts at risk, which orders Home's list", () => {
  assert.equal(al.findingImpact({ kind: "backup", title: "The last backup of shop.example.com failed" }), "data");
  assert.equal(al.findingImpact({ kind: "certificate", title: "The certificate of shop.example.com has expired" }), "visitors");
  assert.equal(al.findingImpact(cert), "soon");
  assert.equal(al.findingImpact(disk), "soon");
  assert.deepEqual([disk, cert, { kind: "backup", title: "x" }, { kind: "certificate", title: "The certificate of a.example.com has expired" }].map(al.findingTone), ["warning", "warning", "danger", "danger"]);
  // A full website loses what it cannot save; a near one needs a look soon.
  assert.equal(al.findingImpact(usageNear), "soon");
  assert.equal(al.findingImpact(usageFull), "data");
  // A hosting account that needs a check stops every change, its own
  // backups among them; a failed restore test leaves the backups unproven.
  assert.equal(al.findingImpact(recovery), "data");
  assert.equal(al.findingImpact(recoveryAccount), "data");
  assert.equal(al.findingImpact(restore), "data");
  assert.deepEqual([usageNear, usageFull, recovery, recoveryAccount, restore].map(al.findingTone), ["warning", "danger", "danger", "danger", "danger"]);
});

test("each fix link as an address, and Settings at Alerts", () => {
  assert.equal(al.fixHref(al.fixLink(disk)), "/server/storage");
  assert.equal(al.fixHref(al.fixLink(cert)), `/websites/sites/${siteId}/domains`);
  assert.equal(al.fixHref(al.fixLink({ ...cert, kind: "backup", key: `backup:${siteId}` })), `/websites/sites/${siteId}/backups`);
  assert.equal(al.fixHref(al.fixLink(usageNear)), `/websites/sites/${siteId}/settings`);
  assert.equal(al.fixHref(al.fixLink(usageFull)), `/websites/sites/${siteId}/settings`);
  assert.equal(al.fixHref(al.fixLink(recovery)), `/websites/sites/${siteId}/settings`);
  assert.equal(al.fixHref(al.fixLink(recoveryAccount)), "/customers/accounts");
  assert.equal(al.fixHref(al.fixLink(restore)), "/server/backups");
  assert.deepEqual({ ...al.alertSettings }, { to: "/settings", hash: "alerts" });
  assert.equal(al.homeAlertWords.settingsLink, "Alert settings");
  assert.equal(al.homeAlertWords.offerLink, "Get these as messages");
  assert.equal(al.homeAlertWords.unread, "The server checks (services, disk space, certificates, backups, hosting accounts) could not be read, so this list may be missing something.");
});

test("Get these as messages: findings and no webhook address saved", () => {
  assert.equal(al.offerMessages(state({ webhook_set: false })), true);
  assert.equal(al.offerMessages(state({ webhook_set: false, email_on: true })), false);
  assert.equal(al.sendingLine({ enabled: true, webhook_set: false, webhook_host: "", email_on: true }), "No webhook address is set. Alerts still go by email.");
  assert.equal(al.parseAlerts(state({ email_on: true })).email_on, true);
  assert.equal(al.parseAlerts(state({ email_on: "yes" })), undefined);
  assert.equal(al.offerMessages(state()), false);
  assert.equal(al.offerMessages(state({ webhook_set: false, findings: [] })), false);
});

const savedLimits = (over = {}) => ({ disk: 85, website_disk: 80, website_traffic: 80, standard: { disk: 85, website_disk: 80, website_traffic: 80 }, revision: 0, ...over });

test("the list says the limits an admin set", () => {
  const list = al.whatIsChecked({ disk: 70, website_disk: 90, website_traffic: 95 });
  assert.deepEqual(list.slice(0, 3), ["A disk volume is 70% full or more.", "A website has used 90% or more of its disk space.", "A website has used 95% or more of the traffic its plan names for a month."]);
  assert.equal(list.length, al.whatIsChecked(al.standardLimits).length);
});

test("a limit is a whole number from 50 to 99", () => {
  assert.deepEqual(["50", " 99 ", "85"].map(al.limitOf), [50, 99, 85]);
  for (const typed of ["", "49", "100", "80.5", "80%", "8e1", "-80", "0x50", "abc"]) assert.equal(al.limitProblem(typed), "Enter a whole number from 50 to 99.", typed);
  assert.equal(al.limitProblem("85"), "");
});

test("the limits are read, saved with their revision, and refused by name", async () => {
  await withFetch(async (url, init) => { assert.equal(url, "/api/v1/alerts/limits"); assert.equal(init.method, "GET"); return Response.json(savedLimits()); },
    async () => assert.deepEqual(await al.getLimits(), savedLimits()));
  const mine = { disk: 90, website_disk: 70, website_traffic: 60 };
  await withFetch(async (url, init) => {
    assert.equal(init.method, "POST"); assert.equal(init.headers["X-CSRF-Token"], "csrf"); assert.deepEqual(JSON.parse(init.body), { ...mine, expected_revision: 4 });
    return Response.json(savedLimits({ ...mine, revision: 5 }));
  }, async () => assert.equal((await al.saveLimits(mine, 4, "csrf")).revision, 5));
  await withFetch(async () => Response.json({ detail: "A limit is a whole number.", errors: [{ location: "body.website_disk", message: "alerts: website_disk" }] }, { status: 422 }),
    async () => assert.rejects(al.saveLimits(mine, 4, "csrf"), (e) => e.field === "website_disk" && e.message === "The limits were not saved" && e.next === "Correct it, then save again."));
  await withFetch(async () => Response.json({ detail: "x" }, { status: 409 }), async () => assert.rejects(al.saveLimits(mine, 4, "csrf"), (e) => e.stale));
  await withFetch(async () => { throw new Error("sent"); }, async () => assert.rejects(al.saveLimits(mine, 4, ""), (e) => e.status === 401));
});

test("an answer that is not limits is refused", () => {
  assert.deepEqual(al.parseLimits({ $schema: "s", ...savedLimits() }), savedLimits());
  for (const over of [{ disk: "85" }, { disk: 0 }, { website_disk: 80.5 }, { website_traffic: 101 }, { revision: -1 }, { standard: undefined }, { standard: { disk: 85 } }, { more: 1 }]) assert.equal(al.parseLimits(savedLimits(over)), undefined, JSON.stringify(over));
});
