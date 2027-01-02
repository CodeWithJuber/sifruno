// One website's page: its tabs in Simple and Advanced view, the stored view,
// the Overview's health checklist and recent activity, for an admin and for
// a customer, and the next step of an error by who reads it (problemFrom in
// websites/state.ts). Synthetic data only.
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
const hostURL = moduleURL(read("./your-host.ts"));
const reasonURL = moduleURL(read("./suspend-reason.ts").replace('"./your-host"', JSON.stringify(hostURL)));
const page = await import(moduleURL(read("./site-page.ts")
  .replaceAll('"./websites-api"', JSON.stringify(websitesURL)).replaceAll('"./site-tools-api"', JSON.stringify(toolsURL)).replaceAll('"./site-backups-api"', JSON.stringify(backupsURL))
));
const reasons = await import(reasonURL);
const tools = await import(toolsURL);
const websites = await import(websitesURL);
const host = await import(hostURL);
// Domains and SSL's notice (dns-help.ts renewalNotice), whose words the
// Overview's HTTPS line keeps a copy of: held equal below.
const dns = await import(moduleURL(read("./dns-help.ts").replace('"./your-host"', JSON.stringify(hostURL))));
// The Domains tab's rule for certificates not set up (certificatesNotSetUp),
// which the Overview's copy (certificatesOff) is held to.
const dnsURL = moduleURL(read("./dns-help.ts").replace('"./your-host"', JSON.stringify(hostURL)));
const domainsApi = await import(moduleURL(read("./site-domains-api.ts").replace('"./dns-help"', JSON.stringify(dnsURL)).replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./your-host"', JSON.stringify(hostURL)).replace('"./websites-api"', JSON.stringify(websitesURL))));
// state.ts holds the screens' hooks too; the checks need problemFrom only,
// so React and the shell are stand-ins that are never called.
const hooksURL = moduleURL("export const useCallback = (f) => f, useEffect = () => {}, useMemo = (f) => f(), useRef = (v) => ({ current: v }), useState = (v) => [v, () => {}];");
const shellURL = moduleURL("export const useShell = () => ({ viewer: { restricted: false } });");
const retryURL = moduleURL(read("../hooks/use-retry.ts").replace('"react"', JSON.stringify(hooksURL)));
const state = await import(moduleURL(read("../websites/state.ts").replace('"@/hooks/use-retry"', JSON.stringify(retryURL))
  .replace('"react"', JSON.stringify(hooksURL)).replace('"@/lib/your-host"', JSON.stringify(hostURL)).replace('"@/shell/context"', JSON.stringify(shellURL))));

const accountId = "0123456789abcdef0123456789abcdef";
const now = new Date("2026-11-24T10:00:00Z");
const site = (change = {}) => ({
  account_id: accountId, username: "example", domain: "example.com", kind: "wordpress", state: "active",
  https: { on: true, not_after: "2027-02-21T12:30:00Z" }, php_version: "8.3", php_versions: ["8.2", "8.3"],
  wordpress_version: "7.1.5", url: "https://example.com/", admin_url: "https://example.com/wp-admin/",
  created_at: "2026-11-20T10:00:00Z", revision: 4, site_folder_changed: false, aliases: [], redirect_count: 0, ...change,
});
const usage = (used, limit) => ({ disk_used_bytes: used, disk_limit_bytes: limit, traffic_month: "2026-11", traffic_bytes: 2048, traffic_complete: true });
const gib = 1024 ** 3;
const backups = (change = {}) => ({
  configured: true, ready: true, domain: "example.com", revision: 4, nightly_at: "02:30", timezone: "UTC",
  running: null, last_backup: null, last_restore: null, last_drill: null, snapshots: [], snapshots_error: "", ...change,
});
const job = (kind, status, finished, change = {}) => ({ kind, status, started_at: finished, finished_at: finished, actor: "scheduler", message: status === "failed" ? "The storage server did not answer." : "Done.", ...change });
const line = (lines, id) => lines.find((l) => l.id === id);
const ok = { failed: false };

test("Simple view shows the eight everyday pages; Advanced adds Cron jobs and Logs before Settings", () => {
  assert.deepEqual(page.tabsFor("simple", "active").map((t) => t.id), ["overview", "files", "databases", "domains", "protection", "email", "backups", "settings"]);
  assert.deepEqual(page.tabsFor("advanced", "active").map((t) => t.id), ["overview", "files", "databases", "domains", "protection", "email", "backups", "cron", "logs", "settings"]);
});

test("an Advanced tab opened by its address in Simple view stays while it is current", () => {
  assert.deepEqual(page.tabsFor("simple", "active", "logs").map((t) => t.id), ["overview", "files", "databases", "domains", "protection", "email", "backups", "logs", "settings"]);
  assert.deepEqual(page.tabsFor("simple", "active", "cron").map((t) => t.id), ["overview", "files", "databases", "domains", "protection", "email", "backups", "cron", "settings"]);
});

test("a partly deleted site has only Overview and Settings", () => {
  for (const mode of ["simple", "advanced"]) assert.deepEqual(page.tabsFor(mode, "partly_deleted", "files").map((t) => t.id), ["overview", "settings"]);
});

test("Settings holds cron jobs and logs in Simple view only; repairs and technical facts are Advanced", () => {
  assert.deepEqual(page.viewShows("simple"), { cronInSettings: true, logsInSettings: true, repair: false, technical: false });
  assert.deepEqual(page.viewShows("advanced"), { cronInSettings: false, logsInSettings: false, repair: true, technical: true });
});

test("addresses map to tabs and back", () => {
  assert.equal(page.tabFromPath(`/websites/sites/${accountId}`), "overview");
  assert.equal(page.tabFromPath(`/websites/sites/${accountId}/`), "overview");
  for (const tab of page.siteTabs.filter((t) => t.segment)) {
    assert.equal(page.tabFromPath(`/websites/sites/${accountId}/${tab.segment}`), tab.id);
    assert.equal(page.tabRoute(tab.id), `/websites/sites/$accountId/${tab.segment}`);
  }
  assert.equal(page.tabRoute("overview"), "/websites/sites/$accountId");
  assert.equal(page.tabFromPath(`/websites/sites/${accountId}/mail`), undefined);
  assert.equal(page.tabFromPath("/websites"), undefined);
  assert.equal(page.tabFromPath(`/websites/sites/${accountId}/files/more`), undefined);
});

test("the view is read and saved safely, and starts Simple when storage fails", () => {
  const store = new Map();
  const storage = () => ({ getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, v) });
  assert.equal(page.readViewMode(storage), "simple");
  assert.equal(page.saveViewMode("advanced", storage), true);
  assert.equal(store.get(page.viewModeKey), "advanced");
  assert.equal(page.readViewMode(storage), "advanced");
  store.set(page.viewModeKey, "expert");
  assert.equal(page.readViewMode(storage), "simple", "an unknown value is Simple");
  const refused = () => { throw new DOMException("blocked", "SecurityError"); };
  assert.equal(page.readViewMode(refused), "simple");
  assert.equal(page.saveViewMode("advanced", refused), false);
  const throwing = () => ({ getItem: () => { throw new Error("quota"); }, setItem: () => { throw new Error("quota"); } });
  assert.equal(page.readViewMode(throwing), "simple");
  assert.equal(page.saveViewMode("simple", throwing), false);
});

test("a failed backup leads to Backups only where the reader has that page", () => {
  const failed = { data: backups({ snapshots: [], last_backup: { kind: "backup", status: "failed", started_at: "2026-11-24T02:30:00Z", finished_at: "2026-11-24T02:31:00Z", message: "It stopped." } }), failed: false };
  const backup = (...who) => line(page.healthChecklist(site(), ok, failed, now, ...who), "backups");
  assert.equal(backup(false).fix, "backups");
  assert.deepEqual([backup(true).fix, backup(true).host], ["backups", "run a backup now"]);
  assert.deepEqual([backup(true, true, false).fix, backup(true, true, false).host], [undefined, "run a backup now"]);
});

test("a healthy site passes every line, in a fixed order", () => {
  const lines = page.healthChecklist(site(), { data: usage(2 * gib, 10 * gib), failed: false },
    { data: backups({ last_backup: job("backup", "succeeded", "2026-11-24T02:31:00Z") }), failed: false }, now);
  assert.deepEqual(lines.map((l) => l.id), ["serving", "https", "php", "backups", "disk"]);
  assert.deepEqual(lines.map((l) => l.state), ["ok", "ok", "ok", "ok", "ok"]);
  assert.equal(lines.some((l) => l.fix), false, "a passing line offers no fix");
  assert.match(line(lines, "serving").detail, /set to serve/, "worded from the state, not a fetch");
  assert.match(line(lines, "https").detail, /^Valid until /);
  assert.equal(line(lines, "php").detail, "PHP 8.3, installed on this server.");
  assert.equal(line(lines, "disk").detail, "2\u00a0GB of 10\u00a0GB (20%).");
});

test("reads still running say Checking, and failed reads say unknown", () => {
  let lines = page.healthChecklist(site(), ok, ok, now);
  assert.equal(line(lines, "disk").state, "checking");
  assert.equal(line(lines, "backups").state, "checking");
  lines = page.healthChecklist(site(), { failed: true }, { failed: true }, now);
  assert.equal(line(lines, "disk").state, "unknown");
  assert.equal(line(lines, "backups").state, "unknown");
  assert.equal(line(lines, "disk").fix, undefined);
});

test("the serving line follows the account state and the site folder", () => {
  const serving = (change) => line(page.healthChecklist(site(change), ok, ok, now), "serving");
  assert.deepEqual([serving({ state: "suspended" }).state, serving({ state: "suspended" }).fix], ["attention", "settings"]);
  assert.equal(serving({ state: "recovery_required" }).state, "problem");
  assert.equal(serving({ site_folder_changed: true }).state, "problem");
  assert.equal(serving({ state: "something_new" }).state, "unknown");
  const partly = page.healthChecklist(site({ state: "partly_deleted" }), ok, ok, now);
  assert.deepEqual(partly.map((l) => [l.id, l.state, l.fix]), [["serving", "problem", "settings"]]);
});

test("HTTPS: missing and expired are problems, near its end needs attention", () => {
  const https = (value) => line(page.healthChecklist(site({ https: value }), ok, ok, now), "https");
  assert.deepEqual([https({ on: false, not_after: "" }).state, https({ on: false, not_after: "" }).fix], ["problem", "domains"]);
  assert.equal(https({ on: true, not_after: "2026-11-20T00:00:00Z" }).state, "problem");
  assert.match(https({ on: true, not_after: "2026-11-20T00:00:00Z" }).detail, /expired/);
  const soon = https({ on: true, not_after: "2026-12-01T10:00:00Z" });
  assert.equal(soon.state, "attention");
  assert.match(soon.detail, /7 days from now/);
  assert.equal(https({ on: true, not_after: "2026-12-09T10:00:00Z" }).state, "ok", "15 days left is fine");
  assert.equal(https({ on: true, not_after: "" }).state, "ok");
  // 14 days or fewer, and more than none: Domains and SSL's "has not renewed".
  assert.equal(https({ on: true, not_after: "2026-12-08T10:00:00Z" }).state, "attention", "exactly 14 days left");
  assert.match(https({ on: true, not_after: "2026-12-08T10:00:00Z" }).detail, /14 days from now/);
  assert.equal(https({ on: true, not_after: "2026-12-07T22:00:00Z" }).state, "attention", "13.5 days left");
  assert.equal(https({ on: true, not_after: "2026-12-08T10:01:00Z" }).state, "ok", "a minute over 14 days");
});

// A certificate that missed its renewal says why, as Domains and SSL's
// notice does (renewalNotice in dns-help.ts), word for word: certificates
// not set up on this server, when an alias of the read says so; a website
// that is not running (suspended, or its hosting account needs a check),
// which the panel does not renew; the folder when it was changed, with the
// step that fixes it (Settings for an admin; a customer's step is its host,
// which the Domains tab's notice names); otherwise that the panel does not
// show why, the most common cause, and when the panel tries again.
// site-page.ts cannot import dns-help.ts (the tests that load it give it
// no such module), so this test is what keeps the two the same.
const ending = { on: true, not_after: "2026-12-01T10:00:00Z" };
const httpsOf = (change, restricted = false) => line(page.healthChecklist(site(change), ok, ok, now, restricted), "https");
const renewalNotice = (change) => dns.renewalNotice({ domain: "example.com", day: "unused", daysLeft: 7, copied: false, canCheck: false, address: { state: "unknown" }, admin: true, ...change });
const validFor = `Valid until ${websites.dayLabel(new Date(ending.not_after))}, 7 days from now.`;
const whenOf = (notice) => notice.when.replace(/^It ends on unused, 7 days from now\.( |$)/, "");
// Lower case after "Next step: " in the notice; a sentence of its own here.
const stepOf = (words) => dns.plain(words).replace(/^Next step: (.)/, (_, c) => c.toUpperCase());
const offAlias = [{ name: "www.example.com", https: "on" }, { name: "example.net", https: "off" }];

test("HTTPS: a renewal missed says why in Domains and SSL's words, for an admin and a customer", () => {
  const notice = renewalNotice;
  const valid = validFor;
  for (const restricted of [false, true]) {
    const admin = !restricted;
    const dnsLine = httpsOf({ https: ending }, restricted);
    assert.deepEqual([dnsLine.state, dnsLine.fix], ["attention", "domains"]);
    assert.equal(dnsLine.detail, `${valid} ${whenOf(notice({ admin }))} ${dns.plain(notice({ admin }).cause)} ${dns.renewalRetry}`);
    assert.equal(dnsLine.detail, `${valid} The panel tries to renew from 30 days before the end, so every try since then has failed. The panel does not show why. The most common cause is that example.com no longer points at this server. If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate.`);
    const copied = httpsOf({ https: { ...ending, source: "copied" } }, restricted);
    assert.equal(copied.detail, `${valid} ${whenOf(notice({ admin, copied: true }))} ${dns.plain(notice({ admin, copied: true }).cause)} ${dns.renewalRetry}`);
    assert.match(copied.detail, /still points at the old server\./);
    const folder = httpsOf({ https: ending, site_folder_changed: true }, restricted);
    const folderNotice = notice({ admin, folderChanged: true });
    assert.equal(folder.state, "attention");
    assert.doesNotMatch(`${dnsLine.detail} ${folder.detail}`, /renews certificates 30 days before they end|renewal has not worked yet|every few hours/);
    if (admin) {
      assert.equal(folder.fix, "settings");
      assert.equal(folder.detail, `${valid} ${whenOf(folderNotice)} ${dns.plain(folderNotice.cause)} ${stepOf(folderNotice.next)} ${dns.folderRetry}`);
      assert.ok(folderNotice.after.startsWith(dns.folderRetry));
    } else {
      // A customer's step is the folder's own, as the Domains tab's notice
      // says it to a login that can open Files: put a public_html that was
      // only renamed or moved back in Files; the rest only its host can do
      // (the screen adds "Only <host> can …"). One cause, one step, the
      // same as the Serving visitors line and Home.
      const filesNotice = notice({ admin, folderChanged: true, canFiles: true });
      assert.deepEqual([folder.fix, folder.host], ["files", page.folderChanged.hostCan]);
      assert.equal(folder.detail, `${valid} ${whenOf(filesNotice)} ${dns.plain(filesNotice.cause)} ${dns.folderBack} ${filesNotice.after}`);
      assert.ok(stepOf(filesNotice.next).startsWith(`${dns.folderBack} Otherwise, contact `), stepOf(filesNotice.next));
      assert.equal(page.folderChanged.renameBack, dns.folderBack);
      assert.deepEqual(filesNotice.go, { label: "Go to Files", to: "files" });
    }
  }
  assert.equal(httpsOf({ https: ending, site_folder_changed: true }).detail, `${valid} The panel tries to renew from 30 days before the end, so every try since then has failed. The website's folder was changed from inside the hosting account, so the panel cannot install a new certificate. Fix the folder on the website's Settings page. Then the panel tries again by itself, within a week.`);
  assert.equal(httpsOf({ https: ending, site_folder_changed: true }, true).detail, `${valid} The panel tries to renew from 30 days before the end, so every try since then has failed. The website's folder, public_html, was renamed, replaced or removed, or its permissions changed, so the panel cannot install a new certificate. If it was only renamed or moved, put it back in Files: move it to the home folder if it is inside another folder, then rename it to public_html. Then the panel tries again by itself, within a week.`);
  // A customer is never sent to Settings for it, and nothing names the server's insides.
  assert.doesNotMatch(httpsOf({ https: ending, site_folder_changed: true }, true).detail, /Settings|journalctl|on the server/);
  const expiredFolder = { https: { on: true, not_after: "2026-11-20T00:00:00Z" }, site_folder_changed: true };
  assert.match(httpsOf(expiredFolder).detail, /^The certificate expired on .*cannot install a new certificate/);
  assert.equal(httpsOf(expiredFolder).fix, "settings");
  assert.equal(httpsOf(expiredFolder, true).fix, "files");
  assert.equal(httpsOf(expiredFolder, true).host, page.folderChanged.hostCan);
  for (const item of page.healthChecklist(site(expiredFolder), ok, ok, now, true, false).filter(item => ["serving", "https"].includes(item.id))) {
    assert.equal(item.fix, undefined);
    assert.doesNotMatch(item.detail, /Files/);
    assert.equal(item.host, page.folderChanged.hostCan);
  }
});

// Finding 1: with no certificate manager (installed without --acme-email)
// the panel never renews. The Overview reads the same answer as the
// Domains tab (GET /api/v1/websites/sites/{account_id}), whose aliases say
// https "off" only then (websiteAliases in internal/api/websites_domains.go),
// so it says so, in the notice's words. A website without such an alias
// cannot tell, and keeps the most common cause.
test("HTTPS: certificates not set up on this server are the cause, when an alias of the read says so", () => {
  const admin = httpsOf({ https: ending, aliases: offAlias });
  const notice = renewalNotice({ certificatesOff: true });
  assert.deepEqual([admin.state, admin.fix, admin.host], ["attention", "domains", undefined]);
  assert.equal(admin.detail, `${validFor} ${dns.plain(notice.cause)} ${stepOf(notice.next)}`);
  assert.equal(admin.detail, `${validFor} Certificates are not set up on this server, so the panel cannot renew it. Set up certificates on this server before then. The panel then renews it by itself.`);
  const customer = httpsOf({ https: ending, aliases: offAlias }, true);
  const customerNotice = renewalNotice({ certificatesOff: true, admin: false });
  assert.deepEqual([customer.state, customer.fix], ["attention", undefined]);
  assert.equal(customer.detail, `${validFor} ${dns.plain(customerNotice.cause)}`);
  // The screen adds "Only <host> can …" (WebsiteLayout.tsx): the notice's own sentence.
  assert.ok(dns.plain(customerNotice.next).endsWith(host.onlyYourHostCan(customer.host)), host.onlyYourHostCan(customer.host));
  assert.ok(dns.plain(renewalNotice({ certificatesOff: true, admin: false, hostName: "HostLelo" }).next).endsWith(host.onlyYourHostCan(customer.host, "HostLelo")));
  for (const l of [admin, customer]) assert.doesNotMatch(l.detail, /6 hours|most common cause|every try|points at/);
  // Whatever else is true, certificates being off is the cause.
  for (const change of [{ site_folder_changed: true }, { state: "suspended" }, { state: "recovery_required" }, { https: { ...ending, source: "copied" } }]) {
    assert.match(httpsOf({ https: ending, aliases: offAlias, ...change }).detail, /Certificates are not set up on this server/, JSON.stringify(change));
  }
  // Without an alias that says so, the read cannot tell: the most common cause stays.
  for (const aliases of [[], [{ name: "www.example.com", https: "on" }], [{ name: "www.example.com", https: "waiting_for_dns" }, { name: "x.example.com", https: "pending" }]]) {
    assert.match(httpsOf({ https: ending, aliases }).detail, /The most common cause is that example\.com no longer points at this server\./, JSON.stringify(aliases));
  }
  // The Overview's rule is the Domains tab's (certificatesNotSetUp in site-domains-api.ts).
  for (const a of ["on", "pending", "waiting_for_dns", "off"]) for (const b of ["on", "off"]) {
    const aliases = [{ name: "www.example.com", https: a }, { name: "example.net", https: b }];
    assert.equal(page.certificatesOff({ aliases }), domainsApi.certificatesNotSetUp({ aliases }), `${a} ${b}`);
  }
  assert.equal(page.certificatesOff({ aliases: [] }), false);
});

// The server says whether it has a certificate manager
// (certificates_set_up in GET /api/v1/websites/sites/{account_id}, the
// same for every website), so a website with no other domain is told too.
// A server before the field is read by its aliases, as before.
test("HTTPS: certificates not set up, as the server says it, for any website; an older server by its aliases", () => {
  const off = { https: ending, certificates_set_up: false };
  const admin = httpsOf(off);
  const notice = renewalNotice({ certificatesOff: true });
  assert.deepEqual([admin.state, admin.fix, admin.host], ["attention", "domains", undefined]);
  assert.equal(admin.detail, `${validFor} ${dns.plain(notice.cause)} ${stepOf(notice.next)}`);
  const customer = httpsOf(off, true);
  // A customer's words name "your website's server", as the notice and its Home do.
  assert.deepEqual([customer.state, customer.fix, customer.host], ["attention", undefined, "set up certificates on your website's server"]);
  assert.equal(customer.detail, `${validFor} Certificates are not set up on your website's server, so the panel cannot renew it.`);
  assert.equal(customer.detail, `${validFor} ${dns.plain(renewalNotice({ certificatesOff: true, admin: false }).cause)}`);
  // The server's word wins over the aliases: set up, an alias that says off is not the cause.
  assert.match(httpsOf({ https: ending, aliases: offAlias, certificates_set_up: true }).detail, /The most common cause is that example\.com no longer points at this server\./);
  // One rule, the Domains tab's and Home's (certificatesOffFor in dns-help.ts).
  for (const setUp of [undefined, true, false]) for (const aliases of [[], offAlias, [{ name: "www.example.com", https: "on" }], [{ name: "www.example.com", https: "pending" }]]) {
    const read = { aliases, ...(setUp === undefined ? {} : { certificates_set_up: setUp }) };
    const want = setUp === undefined ? aliases.some((a) => a.https === "off") : !setUp;
    assert.equal(page.certificatesOff(read), want, JSON.stringify(read));
    assert.equal(page.certificatesOff(read), domainsApi.certificatesNotSetUp(read), JSON.stringify(read));
    assert.equal(page.certificatesOff(read), dns.certificatesOffFor(read), JSON.stringify(read));
  }
});

// No certificate at all, on a server without a certificate manager: the
// panel will never get one, so the line does not say "yet". The admin's
// step is the Domains tab's (alwaysHttps there shows the installer's
// command); a customer's is its host's.
test("HTTPS: no certificate while certificates are not set up says why, and who sets them up", () => {
  const none = { on: false, not_after: "" };
  const admin = httpsOf({ https: none, certificates_set_up: false });
  assert.deepEqual([admin.state, admin.fix, admin.host], ["problem", "domains", undefined]);
  assert.equal(admin.detail, "No certificate: visitors reach the website over http. Certificates are not set up on this server, so the panel cannot get one. Set up certificates on this server; websites then get certificates by themselves.");
  const customer = httpsOf({ https: none, certificates_set_up: false }, true);
  assert.deepEqual([customer.state, customer.fix, customer.host], ["problem", undefined, "set up certificates on your website's server"]);
  assert.equal(customer.detail, "No certificate: visitors reach the website over http. Certificates are not set up on your website's server, so the panel cannot get one.");
  // The cause in the words Home and the Domains tab use (dns-help.ts).
  assert.ok(admin.detail.includes(dns.certificatesOffNone()), admin.detail);
  assert.ok(customer.detail.includes(dns.certificatesOffNone(dns.customerServer)), customer.detail);
  assert.equal(dns.certificatesOffNone(), "Certificates are not set up on this server, so the panel cannot get one.");
  // An older server: an alias that says off tells it as well.
  assert.equal(httpsOf({ https: none, aliases: offAlias }).detail, admin.detail);
  // Certificates set up, or a server that cannot tell: the certificate comes once the domain points here.
  for (const change of [{ certificates_set_up: true }, {}, { certificates_set_up: true, aliases: offAlias }]) {
    assert.equal(httpsOf({ https: none, ...change }).detail, "No certificate yet: visitors reach the website over http.", JSON.stringify(change));
  }
  // With a temporary certificate the line stays a problem and does not
  // say the website has http only.
  const temporary = { ...none, temporary: true };
  const reach = "visitors reach the website over http, and over https only with a temporary certificate that browsers warn about.";
  const waiting = httpsOf({ https: temporary, certificates_set_up: true });
  assert.deepEqual([waiting.state, waiting.detail], ["problem", `No certificate yet: ${reach}`]);
  assert.equal(httpsOf({ https: temporary, certificates_set_up: false }).detail, `No certificate: ${reach} ${dns.certificatesOffNone()} Set up certificates on this server; websites then get certificates by themselves.`);
  // An expired certificate is not renewed either.
  const expired = { on: true, not_after: "2026-11-20T00:00:00Z" };
  const ended = `The certificate expired on ${websites.dayLabel(new Date(expired.not_after))}. Visitors see a security warning.`;
  assert.equal(httpsOf({ https: expired, certificates_set_up: false }).detail, `${ended} ${dns.certificatesOffCause()} Set up certificates on this server; the panel then gets a new one by itself.`);
  const expiredCustomer = httpsOf({ https: expired, certificates_set_up: false }, true);
  assert.deepEqual([expiredCustomer.detail, expiredCustomer.fix, expiredCustomer.host], [`${ended} ${dns.certificatesOffCause(dns.customerServer)}`, undefined, "set up certificates on your website's server"]);
  assert.equal(httpsOf({ https: expired, certificates_set_up: true }).detail, ended);
});

// Finding 2: the renewal loop skips an account that is not active (Run in
// internal/acme/acme.go) and the account service installs a certificate
// only on an active one (store_certificate.go), so a suspended website, or
// one whose hosting account needs a check, gets no DNS cause and no 6
// hours: the panel tries once it runs again. An admin acts in Settings; a
// customer's host does (WebsiteLayout.tsx adds "Only <host> can …").
test("HTTPS: a suspended website, or one that needs a check, is renewed once it runs again", () => {
  for (const [state, why, hostCan] of [["suspended", "suspended", "resume it"], ["recovery_required", "needs-check", "run that check"]]) {
    const notice = renewalNotice({ state });
    assert.equal(notice.why, why);
    const admin = httpsOf({ https: ending, state });
    assert.deepEqual([admin.state, admin.fix, admin.host], ["attention", "settings", undefined], state);
    assert.equal(admin.detail, `${validFor} ${dns.plain(notice.cause)} ${stepOf(notice.next)} ${notice.after}`);
    assert.equal(whenOf(notice), "", "no try has failed: none was made");
    const customer = httpsOf({ https: ending, state }, true);
    const customerNotice = renewalNotice({ state, admin: false });
    assert.deepEqual([customer.state, customer.fix, customer.host], ["attention", undefined, hostCan], state);
    assert.equal(customer.detail, `${validFor} ${dns.plain(customerNotice.cause)} ${customerNotice.after}`);
    assert.ok(dns.plain(customerNotice.next).endsWith(host.onlyYourHostCan(hostCan)), state);
    for (const l of [admin, customer]) {
      assert.doesNotMatch(l.detail, /6 hours|most common cause|every try|points at|public_html/, `${state}: ${l.detail}`);
    }
    // The folder changed as well: the website is not renewed while it does not run, whatever its folder.
    assert.equal(httpsOf({ https: ending, state, site_folder_changed: true }).detail, admin.detail);
  }
  assert.equal(httpsOf({ https: ending, state: "suspended" }).detail, `${validFor} The website is suspended, and the panel renews certificates only for websites that are running. Resume the website on its Settings page before then. Once it runs again, the panel tries to renew it by itself.`);
  assert.equal(httpsOf({ https: ending, state: "recovery_required" }, true).detail, `${validFor} The hosting account needs a check, and until then the panel does not renew the website's certificate. Once it is checked, the panel tries to renew it by itself.`);
  // A certificate that is not near its end is fine whatever the state.
  assert.equal(httpsOf({ state: "suspended" }).state, "ok");
});

// Backups run every night, so a last backup older than recentBackupHours
// means nights were missed. One rule for the Overview, its header light,
// the Backups page and Home.
test("a backup more than 48 hours old: whole days since it, by one rule", () => {
  const hour = 60 * 60 * 1000;
  assert.equal(page.recentBackupHours, 48);
  for (const [age, days] of [[0, undefined], [47 * hour, undefined], [48 * hour, undefined], [48 * hour + 60_000, 2], [72 * hour, 3], [95 * hour, 3], [10 * 24 * hour, 10]]) {
    assert.equal(page.backupDaysOld(now.getTime() - age, now), days, `${age / hour} hours`);
  }
  assert.equal(page.backupDaysOld(Number.NaN, now), undefined);
  assert.equal(page.lastBackupAge(1, "24 Nov 2026, 02:31"), "The last backup is 1 day old, 24 Nov 2026, 02:31.");
  assert.equal(page.lastBackupAge(3, "21 Nov 2026, 02:31"), "The last backup is 3 days old, 21 Nov 2026, 02:31.");
  assert.equal(page.notBackedUpFor, "not backed up for over 2 days");
});

// A website with no backup waits for its first nightly backup when the
// server says so (waits_first_nightly: the nightly backup takes it, no
// backup of it has ended, backup storage is set up and the nightly backups
// are on time; WaitsFirstNightly in internal/sitebackups/manager.go),
// however long ago it was made, and not when the server says it does not
// (the nightly backups are late, say), however new it is. An answer from a
// server older than the flag keeps the rule it had: made less than
// recentBackupHours ago. The one rule for the Backups page, both Homes and
// the website's Overview.
const firstNightlyCases = [
  ["the server says it waits, made 4 days ago", true, "2026-11-20T10:00:00Z", true],
  ["the server says it waits, made when not known", true, undefined, true],
  ["the server says it does not, made 2 hours ago", false, "2026-11-24T08:00:00Z", false],
  ["the server says it does not, made 30 hours ago", false, "2026-11-23T04:00:00Z", false],
  ["older server: made 2 hours ago", undefined, "2026-11-24T08:00:00Z", true],
  ["older server: made 30 hours ago", undefined, "2026-11-23T04:00:00Z", true],
  ["older server: made 48 hours ago", undefined, "2026-11-22T10:00:00Z", false],
  ["older server: made when not known", undefined, undefined, false],
];
test("a website with no backup waits for its first nightly backup, by one rule", () => {
  for (const [name, flag, made, waits] of firstNightlyCases) assert.equal(page.awaitsFirstNightly(flag, made, now), waits, name);
  // The older server's edge is recentBackupHours, not a copy of it.
  const hour = 60 * 60 * 1000;
  for (const [age, waits] of [[47 * hour, true], [48 * hour - 1000, true], [48 * hour, false]]) {
    assert.equal(page.awaitsFirstNightly(undefined, new Date(now.getTime() - age).toISOString(), now), waits, `${age / hour} hours`);
  }
  assert.equal(page.awaitsFirstNightly(undefined, "not a date", now), false);
  assert.equal(page.firstNightly("02:30"), "First backup at the next nightly backup, 02:30 server time.");
  assert.equal(page.firstNightly(""), "First backup at the next nightly backup, 02:30 server time.");
});

// The Overview's checklist: a website waiting for its first nightly backup
// needs no look, and the line says when that backup comes; one never backed
// up needs a look, with its Backups page (an admin) or its host (a customer).
test("the backup line: waiting for the first nightly backup is fine; never backed up needs a look", () => {
  for (const [name, flag, made, waits] of firstNightlyCases) {
    const read = { data: backups(flag === undefined ? {} : { waits_first_nightly: flag }), failed: false };
    for (const restricted of [false, true]) {
      const got = line(page.healthChecklist(site({ created_at: made }), ok, read, now, restricted), "backups");
      if (waits) {
        assert.deepEqual([got.state, got.detail, got.fix, got.host], ["ok", "First backup at the next nightly backup, 02:30 server time.", undefined, undefined], name);
      } else {
        assert.deepEqual([got.state, got.detail], ["attention", "No backup yet. Backups run every night at 02:30."], name);
        assert.deepEqual([got.fix, got.host], restricted ? [undefined, "run a backup now"] : ["backups", undefined], name);
      }
    }
  }
  // A backup made, or a failed one, is said as before, whatever the flag.
  const made = backups({ waits_first_nightly: true, last_backup: job("backup", "succeeded", "2026-11-24T02:31:00Z") });
  assert.equal(line(page.healthChecklist(site({ created_at: "2026-11-24T08:00:00Z" }), ok, { data: made, failed: false }, now), "backups").state, "ok");
  const failed = backups({ waits_first_nightly: true, last_backup: job("backup", "failed", "2026-11-24T02:31:00Z") });
  assert.equal(line(page.healthChecklist(site({ created_at: "2026-11-24T08:00:00Z" }), ok, { data: failed, failed: false }, now), "backups").state, "problem");
});

// A website whose hosting account needs a check (recovery_required): the
// nightly backup skips it and Back up now refuses it (backupReadySite in
// internal/api/backups.go). With no backup its line promises no nightly
// backup and sends no one to back it up: it says why there is none, and
// what to do, the check, on its Settings page (an admin) or by its host (a
// customer). From an older server, without the flag, the same: its state
// says the nightly backup skips it, however new it is.
test("the backup line of a website that needs a check says the nightly backup skips it until it is checked", () => {
  const skipped = "No backup yet. The nightly backup skips this website until its hosting account is checked.";
  for (const flag of [false, undefined, true]) {
    const read = { data: backups(flag === undefined ? {} : { waits_first_nightly: flag }), failed: false };
    for (const restricted of [false, true]) {
      const got = line(page.healthChecklist(site({ state: "recovery_required", created_at: "2026-11-24T08:00:00Z" }), ok, read, now, restricted), "backups");
      const name = `flag ${flag} (${restricted ? "customer" : "admin"})`;
      assert.equal(got.state, "attention", name);
      assert.equal(got.detail, restricted ? skipped : `${skipped} Its Settings page says what to do.`, name);
      assert.deepEqual([got.fix, got.host], restricted ? [undefined, "run that check"] : ["settings", undefined], name);
      assert.doesNotMatch(got.detail, /next nightly backup|every night|Back (it )?up/, name);
    }
  }
  // An old backup: the line says how old it is, and the same, not that
  // backups run every night.
  const old = { data: backups({ waits_first_nightly: false, last_backup: job("backup", "succeeded", "2026-11-20T02:31:00Z") }), failed: false };
  for (const restricted of [false, true]) {
    const got = line(page.healthChecklist(site({ state: "recovery_required" }), ok, old, now, restricted), "backups");
    assert.equal(got.state, "attention");
    assert.match(got.detail, /^The last backup is \d+ days old, .*\. The nightly backup skips this website until its hosting account is checked\.( Its Settings page says what to do\.)?$/);
    assert.equal(got.detail.endsWith("Its Settings page says what to do."), !restricted);
    assert.deepEqual([got.fix, got.host], restricted ? [undefined, "run that check"] : ["settings", undefined]);
  }
  // Its serving line says the same check is needed, with the same step.
  const serving = line(page.healthChecklist(site({ state: "recovery_required" }), ok, { data: backups(), failed: false }, now, true), "serving");
  assert.equal(serving.host, "run that check");
});

test("renewal overdue: more than 0 and at most 14 days left", () => {
  const day = 24 * 60 * 60 * 1000;
  for (const [ms, overdue] of [[14 * day, true], [13.5 * day, true], [1, true], [14 * day + 1, false], [0, false], [-day, false], [40 * day, false]]) {
    assert.equal(page.renewalOverdue(new Date(now.getTime() + ms), now), overdue, `${ms / day} days left`);
  }
});

test("PHP: a version not installed on the server is a problem; unreported is unknown", () => {
  const php = (change) => line(page.healthChecklist(site(change), ok, ok, now), "php");
  assert.deepEqual([php({ php_version: "8.1" }).state, php({ php_version: "8.1" }).fix], ["problem", "settings"]);
  assert.match(php({ php_version: "8.1" }).detail, /\(8\.2, 8\.3\)/);
  assert.equal(php({ php_version: "" }).state, "unknown");
  // Installed, and its makers fix nothing in it any more.
  const old = (customer) => line(page.healthChecklist(site({ php_version: "7.4", php_versions: ["7.4", "8.3"] }), ok, ok, now, customer), "php");
  assert.deepEqual([old(false).state, old(false).fix, old(true).state, old(true).fix, old(true).host], ["attention", "settings", "attention", undefined, "change the website's PHP version"]);
  assert.match(old(false).detail, /^PHP 7\.4 gets no more security fixes: they ended on .*2022.*\. Change the website to a newer version/);
  assert.equal(php({ php_versions: [] }).state, "unknown");
});

test("disk: no limit is fine, it warns from 80%, and full is a problem with a way to Files", () => {
  const disk = (u) => line(page.healthChecklist(site(), { data: u, failed: false }, ok, now), "disk");
  assert.deepEqual([disk(usage(5 * gib, 0)).state, disk(usage(5 * gib, 0)).detail], ["ok", "5\u00a0GB used. No disk limit is set."]);
  assert.equal(disk(usage(7.9 * gib, 10 * gib)).state, "ok", "79% does not warn yet");
  assert.equal(disk(usage(7.9 * gib, 10 * gib)).fix, undefined);
  const near = disk(usage(8 * gib, 10 * gib));
  assert.deepEqual([near.state, near.fix], ["attention", "files"], "80% warns");
  assert.equal(near.detail, "8\u00a0GB of 10\u00a0GB (80%). Getting full: when it is full, new files cannot be written. Delete files you do not need in Files.");
  assert.match(disk(usage(9.2 * gib, 10 * gib)).detail, /\(92%\)\. Almost full: /);
  assert.deepEqual([disk(usage(9.2 * gib, 10 * gib)).state, disk(usage(9.2 * gib, 10 * gib)).fix], ["attention", "files"]);
  assert.deepEqual([disk(usage(10 * gib, 10 * gib)).state, disk(usage(10 * gib, 10 * gib)).fix], ["problem", "files"]);
  assert.equal(disk(usage(8 * gib, 10 * gib)).host, undefined, "an admin is not told about a host");
});

// ---- The same checklist for a customer ---------------------------------------

// The tabs a customer's login can act on. Settings holds only what an admin
// may do (PHP, the folder, suspend, delete), so no line sends a customer there.
const customerLines = (change, usageRead = ok, backupsRead = ok) => page.healthChecklist(site(change), usageRead, backupsRead, now, true);
const adminWords = /Settings|Hosting accounts|installer|install\.sh|journalctl|whoever|restic|broker|account service|panel helper/i;

test("a plan counts for a customer's view only", () => {
  const site = { plan: { name: "Starter", tools_off: ["git"] } };
  assert.deepEqual(page.toolsOffFor(site, true), ["git"]);
  assert.deepEqual(page.toolsOffFor(site, false), []);
  assert.deepEqual(page.toolsOffFor({ plan: { name: "Starter" } }, true), []);
  assert.deepEqual(page.toolsOffFor(undefined, true), []);
  assert.equal(page.tabLeftOut("overview", ["files", "git", "email"]), false);
  assert.equal(page.tabLeftOut("files", ["files"]), false);
  assert.equal(page.tabLeftOut("files", ["git", "files"]), true);
});

test("disk: a customer without Files is not sent there; its host can still raise the limit", () => {
  const usage = { data: { disk_used_bytes: 8 * 1024 ** 3, disk_limit_bytes: 10 * 1024 ** 3 }, failed: false };
  const line = (...rest) => page.healthChecklist(site(), usage, { failed: false }, now, ...rest).find((l) => l.id === "disk");
  assert.equal(line(true, true).fix, "files");
  const without = line(true, false);
  assert.equal(without.fix, undefined);
  assert.equal(without.host, "raise the disk limit");
  assert.ok(!without.detail.includes("Files"), without.detail);
  assert.ok(line(false, false).detail.includes("in Files"), "an admin always has Files");
});

test("the admin's checklist is the default: leaving the role out is the same as false", () => {
  for (const change of [{}, { state: "suspended" }, { state: "recovery_required" }, { site_folder_changed: true }, { php_version: "8.1" }]) {
    assert.deepEqual(page.healthChecklist(site(change), ok, ok, now), page.healthChecklist(site(change), ok, ok, now, false));
  }
});

test("a customer's suspended website says its host suspended it and only its host can resume it", () => {
  const serving = line(customerLines({ state: "suspended" }), "serving");
  assert.equal(serving.state, "attention");
  assert.equal(serving.fix, undefined, "no link to Settings, which a customer cannot use");
  assert.equal(serving.detail, `Suspended by ${host.yourHost}: visitors get an error page instead of the website.`);
  assert.equal(host.onlyYourHostCan(serving.host), "Only your host can resume it.");
  // The admin keeps the step that names its own screen.
  const admin = line(page.healthChecklist(site({ state: "suspended" }), ok, ok, now), "serving");
  assert.deepEqual([admin.fix, admin.host, admin.detail], ["settings", undefined, "Suspended: visitors get an error page instead of the website."]);
});

test("a suspended website's line carries the admin's reason for both readers, and names the host for a customer", () => {
  const suspension = { reason: "Invoice 1042 is unpaid", suspended_at: "2026-12-11T09:30:00Z" };
  const named = line(page.healthChecklist(site({ state: "suspended", suspension }), ok, ok, now, true), "serving");
  // The screen draws a byHost line's detail with the host's name.
  assert.equal(named.byHost, true);
  assert.equal(named.detail, reasons.customerSuspendedLine());
  assert.equal(reasons.customerSuspendedLine("HostLelo"), "Suspended by HostLelo (your host): visitors get an error page instead of the website.");
  assert.equal(named.reason, "Invoice 1042 is unpaid");
  assert.equal(host.onlyYourHostCan(named.host, "HostLelo"), "Only HostLelo (your host) can resume it.");
  const admin = line(page.healthChecklist(site({ state: "suspended", suspension }), ok, ok, now), "serving");
  assert.deepEqual([admin.fix, admin.reason, admin.byHost], ["settings", "Invoice 1042 is unpaid", undefined]);
  // No reason kept, or an empty one: today's words and no reason.
  for (const change of [{}, { suspension: { reason: "", suspended_at: "2026-12-11T09:30:00Z" } }]) {
    const plain = line(customerLines({ state: "suspended", ...change }), "serving");
    assert.equal(plain.detail, "Suspended by your host: visitors get an error page instead of the website.");
    assert.equal("reason" in plain, false);
  }
  // A reason left from before is never shown on a live website.
  assert.equal("reason" in line(customerLines({ suspension }), "serving"), false);
});

test("no line of a customer's checklist sends it to Settings or names an admin's tool", () => {
  const states = [
    {}, { state: "suspended" }, { state: "recovery_required" }, { state: "partly_deleted" }, { state: "something_new" }, { site_folder_changed: true },
    { php_version: "8.1" }, { https: { on: false, not_after: "" } }, { https: { on: true, not_after: "2026-11-20T00:00:00Z" } },
    // A certificate that missed its renewal, for every cause the line can name.
    { https: ending }, { https: { ...ending, source: "copied" } }, { https: ending, site_folder_changed: true }, { https: ending, aliases: offAlias },
    { https: ending, state: "suspended" }, { https: ending, state: "recovery_required" },
    // Certificates not set up on this server, as the server says it.
    { https: { on: false, not_after: "" }, certificates_set_up: false }, { https: { on: true, not_after: "2026-11-20T00:00:00Z" }, certificates_set_up: false },
    { https: ending, certificates_set_up: false }, { https: ending, certificates_set_up: false, site_folder_changed: true },
  ];
  const backupReads = [ok, { failed: true }, { data: backups({ configured: false }), failed: false }, { data: backups({ ready: false }), failed: false }, { data: backups(), failed: false },
    { data: backups({ last_backup: job("backup", "failed", "2026-11-24T02:31:00Z") }), failed: false }];
  const usageReads = [ok, { data: usage(8.5 * gib, 10 * gib), failed: false }, { data: usage(10 * gib, 10 * gib), failed: false }];
  let checked = 0;
  for (const change of states) for (const backupsRead of backupReads) for (const usageRead of usageReads) {
    for (const l of customerLines(change, usageRead, backupsRead)) {
      checked++;
      assert.notEqual(l.fix, "settings", `${l.id} in ${JSON.stringify(change)}`);
      assert.doesNotMatch(`${l.detail} ${l.host ?? ""}`, adminWords, `${l.id} in ${JSON.stringify(change)}`);
      if (l.state === "attention" || l.state === "problem") assert.ok(l.fix || l.host, `${l.id} in ${JSON.stringify(change)} ends in a step the customer can take, or in who can`);
      if (l.host) assert.match(host.onlyYourHostCan(l.host), /^Only your host can [a-z].*[a-z]\.$/);
    }
  }
  assert.ok(checked > 500);
});

test("a customer's lines say what only its host can do, and where it can act itself", () => {
  const serving = (change) => line(customerLines(change), "serving");
  assert.deepEqual([serving({ state: "recovery_required" }).fix, serving({ state: "recovery_required" }).host], [undefined, "run that check"]);
  assert.deepEqual([serving({ state: "partly_deleted" }).fix, serving({ state: "partly_deleted" }).host], [undefined, "delete the rest"]);
  // A renamed folder is its own to put back, in Files; the rest is its host's.
  const folder = serving({ site_folder_changed: true });
  assert.deepEqual([folder.state, folder.fix, folder.host], ["problem", "files", "make the website use public_html as it is now"]);
  assert.ok(folder.detail.endsWith(" If it was only renamed or moved, put it back in Files: move it to the home folder if it is inside another folder, then rename it to public_html."), folder.detail);
  const php = line(customerLines({ php_version: "8.1" }), "php");
  assert.deepEqual([php.state, php.fix, php.host], ["problem", undefined, "change the website's PHP version"]);
  assert.equal(php.detail, "PHP 8.1 is not one of the versions installed on this server (8.2, 8.3).");
  assert.match(line(page.healthChecklist(site({ php_version: "8.1" }), ok, ok, now), "php").detail, /Change the website to an installed version\.$/);
  // A certificate is got on Domains and SSL by both.
  assert.equal(line(customerLines({ https: { on: false, not_after: "" } }), "https").fix, "domains");
  // The disk: free space in Files; only the host raises the limit.
  const disk = line(customerLines({}, { data: usage(8.5 * gib, 10 * gib), failed: false }), "disk");
  assert.deepEqual([disk.state, disk.fix, disk.host], ["attention", "files", "raise the disk limit"]);
});

// A changed folder (site_folder_changed) for the website's customer: Files
// renames another folder to public_html, so a public_html that was only
// renamed or moved goes back, the same folder, and the website serves
// again; Files never renames, deletes or re-permissions public_html itself
// or the home (TestWebsiteFilesPutARenamedSiteFolderBack in
// internal/api/website_files_test.go). Using public_html as it is now is
// the admin's folder action (adminOnly), on Settings.
// Files' Rename takes a name only (checkName in files-api.ts refuses "/"),
// and its Move keeps the name, so a folder moved into another folder takes
// both: a Move to the home folder, then a Rename.
test("the serving line of a changed folder: a customer puts it back in Files, and only its host can use the folder as it is now", () => {
  const customer = line(customerLines({ site_folder_changed: true }), "serving");
  assert.deepEqual([customer.state, customer.fix, customer.host], ["problem", "files", "make the website use public_html as it is now"]);
  assert.equal(customer.detail, "The website's folder, public_html, was renamed, replaced or removed, or its permissions changed, so the website may not load. If it was only renamed or moved, put it back in Files: move it to the home folder if it is inside another folder, then rename it to public_html.");
  const files = read("./files-api.ts");
  assert.match(files, /if \(name\.includes\("\/"\)\) return "A name cannot hold a slash/);
  assert.match(files, /a move is a rename that keeps the name and changes\n\/\/ the folder/);
  assert.equal(`${customer.detail} ${host.onlyYourHostCan(customer.host)}`, `${page.folderChanged.cause} ${page.folderChanged.renameBack} Only your host can make the website use public_html as it is now.`);
  assert.doesNotMatch(`${customer.detail} ${customer.host}`, adminWords);
  // Nothing promises Files can change public_html itself, its permissions or the home.
  assert.doesNotMatch(customer.detail, /Put the old public_html back|permissions (in|back)|chmod/i);
  // The admin is sent to the folder action on Settings, as before.
  const admin = line(page.healthChecklist(site({ site_folder_changed: true }), ok, ok, now), "serving");
  assert.deepEqual([admin.state, admin.fix, admin.host, admin.detail], ["problem", "settings", undefined, "The website's folder was changed from inside the hosting account, so the website may not load."]);
});

test("backups for a customer: only its host sets up storage, repairs or runs a backup; the tool's name is technical", () => {
  const backup = (data, restricted) => line(page.healthChecklist(site(), ok, { data, failed: false }, now, restricted), "backups");
  assert.deepEqual([backup(backups({ configured: false }), true).fix, backup(backups({ configured: false }), true).host], [undefined, "set up backup storage"]);
  for (const restricted of [false, true]) {
    const notReady = backup(backups({ ready: false }), restricted);
    assert.equal(notReady.detail, "Backups cannot run on this server right now: the backup program is missing or is not the expected version.");
    assert.equal(notReady.technical, "restic is missing or is not the expected version");
    assert.deepEqual([notReady.fix, notReady.host], restricted ? [undefined, "repair backups on this server"] : ["backups", undefined]);
  }
  const failed = backups({ snapshots: [{ id: "d".repeat(64), time: "2026-11-23T02:31:00Z", bytes: 1, files: 1, databases: [] }], last_backup: job("backup", "failed", "2026-11-24T02:31:00Z") });
  // The Backups page shows what the failed backup said, so it stays open to both.
  assert.deepEqual([backup(failed, true).fix, backup(failed, true).host], ["backups", "run a backup now"]);
  assert.deepEqual([backup(failed, false).fix, backup(failed, false).host], ["backups", undefined]);
  const none = backup(backups(), true);
  assert.deepEqual([none.state, none.fix, none.host], ["attention", undefined, "run a backup now"]);
  assert.match(none.detail, /^No backup yet\. /);
});

// ---- An error's next step, by who reads it --------------------------------------

const adminSteps = /Sifruno service|Sifruno is running|service log|server's load|different versions|installer|database server's log/;

test("problemFrom keeps the admin's step by default and gives a customer one it can take", () => {
  const failure = new tools.SiteToolsApiError(503, "The cron jobs could not be loaded.", "A part of the server that this needs is not available right now.",
    "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", "GET /api/v1/websites/sites/x/cron returned HTTP 503", "Try again in a minute.");
  const admin = state.problemFrom(failure, "unused");
  assert.deepEqual(admin, { what: "The cron jobs could not be loaded.", why: failure.why, next: failure.next, technical: failure.technical, status: 503 });
  assert.deepEqual(state.problemFrom(failure, "unused", false), admin);
  const customer = state.problemFrom(failure, "unused", true);
  assert.equal(customer.next, `Try again in a minute. If it keeps failing, contact ${host.yourHost}.`);
  assert.deepEqual({ ...customer, next: "" }, { ...admin, next: "" }, "only the step differs");
});

test("a step that suits both readers is left alone, and an empty own step still names the host", () => {
  const signIn = new tools.SiteToolsApiError(401, "The cron jobs were not saved.", "Your sign-in has ended.", "Sign in again, then try again.", "nothing was sent");
  assert.equal(signIn.customerNext, undefined);
  assert.equal(state.problemFrom(signIn, "unused", true).next, "Sign in again, then try again.");
  const none = new tools.SiteToolsApiError(502, "The log could not be loaded.", "The server answered with an error (HTTP 502).", "Check the Sifruno service log.", "GET … returned HTTP 502", "");
  assert.equal(state.problemFrom(none, "unused", true).next, `If it keeps failing, contact ${host.yourHost}.`);
});

test("a client that does not know customers yet: a customer is not sent to the server", () => {
  // websites-api.ts carries next only. Its steps for a server that failed
  // name the server; its steps for the person's own mistakes do not.
  const failed = new websites.WebsitesApiError(503, "This website could not be loaded.", "The Panel helper is not available right now.", "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", "GET … returned HTTP 503");
  const noAnswer = new websites.WebsitesApiError(0, "This website could not be loaded.", "The panel could not reach its server.", "Check that Sifruno is running and this computer is online, then try again.", "GET …: network error");
  for (const failure of [failed, noAnswer]) {
    assert.equal(state.problemFrom(failure, "unused").next, failure.next, "the admin's step is unchanged");
    const next = state.problemFrom(failure, "unused", true).next;
    assert.equal(next, `Reload the page, then try again. If it keeps failing, contact ${host.yourHost}.`);
    assert.doesNotMatch(next, adminSteps);
  }
  const gone = new websites.WebsitesApiError(404, "This website could not be loaded.", "That website was not found.", "Go back to Websites and choose it again.", "GET … returned HTTP 404");
  assert.equal(state.problemFrom(gone, "unused", true).next, "Go back to Websites and choose it again.");
});

test("anything that is not an API error is the panel's own failure, for both readers", () => {
  for (const restricted of [false, true]) {
    assert.deepEqual(state.problemFrom(new TypeError("x"), "The folder could not be opened.", restricted),
      { what: "The folder could not be opened.", why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: "TypeError", status: 0 });
  }
});

test("backups: not set up, not ready, failed, missing and old each say so", () => {
  const backup = (data) => line(page.healthChecklist(site(), ok, { data, failed: false }, now), "backups");
  assert.deepEqual([backup(backups({ configured: false })).state, backup(backups({ configured: false })).fix], ["problem", "backups"]);
  assert.equal(backup(backups({ ready: false })).state, "problem");
  assert.match(backup(backups()).detail, /^No backup yet\. Backups run every night at 02:30\.$/);
  assert.equal(backup(backups()).state, "attention");
  const old = backup(backups({ snapshots: [{ id: "d".repeat(64), time: "2026-11-20T02:31:00Z", bytes: 1, files: 1, databases: [] }] }));
  assert.equal(old.state, "attention");
  assert.match(old.detail, /4 days old/);
  const failed = backup(backups({ snapshots: [{ id: "d".repeat(64), time: "2026-11-23T02:31:00Z", bytes: 1, files: 1, databases: [] }], last_backup: job("backup", "failed", "2026-11-24T02:31:00Z") }));
  assert.equal(failed.state, "problem");
  assert.match(failed.detail, /^The last backup failed/);
  // The backup storage could not list the backups: the line says why, and never "No backup yet".
  const unlisted = backup(backups({ snapshots_error: "The backup storage server could not be reached, so the backups cannot be listed." }));
  assert.deepEqual([unlisted.state, unlisted.detail], ["unknown", "The backup storage server could not be reached, so the backups cannot be listed."]);
  assert.equal(backup(backups({ snapshots_error: "The server did not answer, so the backups cannot be listed.", last_backup: job("backup", "failed", "2026-11-24T02:31:00Z") })).state, "problem");
  const recovered = backup(backups({ last_backup: job("backup", "succeeded", "2026-11-24T02:31:00Z") }));
  assert.equal(recovered.state, "ok");
  assert.equal(page.lastBackupAt(backups({ snapshots: [{ id: "d".repeat(64), time: "2026-11-24T05:00:00Z", bytes: 1, files: 1, databases: [] }], last_backup: job("backup", "succeeded", "2026-11-24T02:31:00Z") })), Date.parse("2026-11-24T05:00:00Z"));
});

test("recent activity lists what the API records for this site, newest first", () => {
  assert.deepEqual(page.recentActivity(site()).map((i) => i.id), ["created"]);
  const items = page.recentActivity(site(), backups({
    last_backup: job("backup", "failed", "2026-11-24T02:31:00Z"),
    last_restore: job("restore", "succeeded", "2026-11-22T09:00:00Z", { what: "database", actor: "admin" }),
    last_drill: { account_id: accountId, domain: "example.com", passed: true, checked_at: "2026-11-23T03:00:00Z", files: 12, message: "The backup restored and matched." },
  }));
  assert.deepEqual(items.map((i) => i.id), ["backup", "drill", "restore", "created"]);
  assert.deepEqual(items.map((i) => i.ok), [false, true, true, true]);
  assert.equal(items[0].title, "Backup failed");
  assert.equal(items[0].detail, "Started by the nightly schedule. The storage server did not answer.");
  assert.equal(items[2].title, "Restored the database from a backup");
  assert.equal(items[2].detail, "Started by admin.");
  // One file or folder: which one, and whether it came back as a copy.
  const one = (status, change) => {
    const item = page.recentActivity(site(), backups({ last_restore: job("restore", status, "2026-11-22T09:00:00Z", { what: "item", actor: "admin", ...change }) })).find((i) => i.id === "restore");
    return [item.title, item.ok];
  };
  assert.deepEqual(one("succeeded", { path: "public_html/shop/index.php" }), ["Restored public_html/shop/index.php from a backup", true]);
  assert.deepEqual(one("succeeded", { path: "public_html/shop", copy_as: "shop-old" }), ["Restored public_html/shop from a backup as a copy, shop-old", true]);
  assert.deepEqual(one("failed", { path: "public_html/shop", copy_as: "shop-old" }), ["Restoring public_html/shop failed", false]);
  assert.deepEqual(one("succeeded", {}), ["Restored one file or folder from a backup", true]);
  const other = page.recentActivity(site(), backups({ last_drill: { account_id: "f".repeat(32), domain: "other.example", passed: false, checked_at: "2026-11-23T03:00:00Z", files: 0, message: "x" } }));
  assert.deepEqual(other.map((i) => i.id), ["created"], "another site's drill is not this site's activity");
});

test("recent activity says which .htaccess access rules apply, and why others do not", () => {
  const rule = (file) => ({ file: `public_html/${file}/.htaccess`, path: `/${file}/`, rule: "closed to everyone (403)" });
  const applied = page.recentActivity(site({ access_rules: { changed_at: "2026-11-25T10:00:00Z", applied: [rule("a"), rule("b")], not_applied: [] } }));
  assert.deepEqual(applied.map((i) => [i.id, i.ok, i.title]), [["access", true, "Applied the access rules of 2 .htaccess files"], ["created", true, "Website created"]]);
  const notes = [
    { file: "public_html/odd/.htaccess", line: 2, directive: "Frobnicate on", reason: "a directive this panel does not know" },
    { file: "public_html/odd/.htaccess", line: 5, directive: "Frobnicate off", reason: "a directive this panel does not know" },
    { file: "public_html/big/.htaccess", line: 0, directive: "", reason: "the file larger than 1 MB" },
    { file: "", line: 0, directive: "", reason: "more files or folders than the check reads" },
    { file: "public_html/c/.htaccess", line: 1, directive: "", reason: "x" },
  ];
  const items = page.recentActivity(site({ access_rules: { changed_at: "2026-11-25T10:00:00Z", applied: [rule("a")], not_applied: notes } }));
  const problem = items.find((i) => i.id === "access-not-applied");
  assert.equal(problem.ok, false);
  assert.equal(problem.title, "Some .htaccess access rules are not applied");
  assert.equal(problem.detail, "public_html/odd/.htaccess, line 2: a directive this panel does not know. public_html/big/.htaccess: the file larger than 1 MB. Part of the website was not checked: more files or folders than the check reads. And 1 more. The web server ignores these rules, as it did before. Change or remove what is named; the panel checks the website again after each .htaccess change.");
  assert.equal(items.find((i) => i.id === "access").title, "Applied the access rules of 1 .htaccess file");
});

test("the checklist names a cron job whose last run failed, and has no line otherwise", () => {
  const at = "2026-11-24T10:05:00+04:00";
  const entry = (command, last_run) => ({ schedule: "0 3 * * *", command, next_run: at, ...(last_run ? { last_run } : {}) });
  const failed = { result: "failed", started: at, ended: at, exit_code: 3, output: "secret" };
  const check = (...jobs) => line(page.healthChecklist(site(), { failed: true }, { failed: true }, now, true, true, true, { jobs, max_jobs: 50, server_time: at, revision: 4, state: "active", recorded: true }), "cron");
  assert.equal(line(page.healthChecklist(site(), { failed: true }, { failed: true }, now, true), "cron"), undefined);
  assert.equal(check(), undefined);
  assert.equal(check(entry("new"), entry("worked", { result: "worked", started: at, ended: at, exit_code: 0 })), undefined);
  const one = check(entry("fine"), entry("php ~/report.php", failed));
  assert.equal(one.state, "attention");
  assert.equal(one.fix, "cron");
  // A customer can act on it itself, so the line names no host.
  assert.equal(one.host, undefined);
  assert.match(one.detail, /^The last run of “php ~\/report\.php” failed with exit code 3, .*2026.*\.$/);
  assert.doesNotMatch(one.detail, /secret/);
  assert.match(check(entry("a", { result: "stopped", started: at, exit_code: 0 })).detail, /“a” was stopped before it finished/);
  assert.match(check(entry("a", failed), entry("b", failed)).detail, /^The last runs of 2 cron jobs failed\. The first is “a”/);
  assert.match(check(entry("x".repeat(200), failed)).detail, /“x{57}…”/);
});
