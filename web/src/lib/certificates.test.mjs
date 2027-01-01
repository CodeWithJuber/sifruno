// The server panel's Certificates page (lib/certificates.ts): what each
// website's certificate is, why one is missing or ends, what is listed
// first, and the words and the filter. Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const dnsURL = moduleURL(read("./dns-help.ts").replace('"./your-host"', JSON.stringify(moduleURL(read("./your-host.ts")))));
const websitesURL = moduleURL(read("./websites-api.ts").replace('"./sites-api"', JSON.stringify(moduleURL(read("./sites-api.ts")))));
const certificates = await import(moduleURL(read("./certificates.ts").replaceAll('"./dns-help"', JSON.stringify(dnsURL)).replaceAll('"./websites-api"', JSON.stringify(websitesURL))));
const { plain } = await import(dnsURL);

const now = new Date("2027-01-01T12:00:00Z");
const inDays = (days) => new Date(now.getTime() + days * 86_400_000).toISOString();
const site = (digit, domain, change = {}) => ({ account_id: digit.repeat(32), domain, state: "active", https: { on: true, not_after: inDays(60) }, always_https: true, site_folder_changed: false, certificates_set_up: true, aliases: [], ...change });
const line = (change, off = false) => certificates.certificateLine(site("a", "shop.example", change), now, off);
const none = { on: false, not_after: "" };

test("a certificate in force needs nothing, and its renewal is overdue from 14 days on", () => {
  const valid = line({ aliases: [{ name: "www.shop.example", https: "on" }] });
  assert.deepEqual([valid.unreached, valid.uncovered], [[], []]);
  assert.equal(valid.state, "valid"); assert.equal(valid.needs, false); assert.equal(valid.why, undefined); assert.equal(valid.forced, true); assert.equal(valid.fix, "domains");
  assert.deepEqual(valid.others, ["www.shop.example"]); assert.equal(valid.daysLeft, 60);
  assert.equal(line({ https: { on: true, not_after: inDays(14.01) } }).state, "valid");
  const ending = line({ https: { on: true, not_after: inDays(14) } });
  assert.equal(ending.state, "ending"); assert.equal(ending.needs, true); assert.equal(ending.forced, true);
  assert.match(plain(ending.why), /^Most often because shop\.example no longer points at this server\.$/);
  assert.deepEqual(certificates.stateWords(ending, false), { tone: "warning", label: "Not renewed" });
  assert.equal(line({ https: { on: true, not_after: inDays(0.3) } }).daysLeft, 1);
  // No end known: in force, and no day is made up.
  const unknown = line({ https: { on: true, not_after: "" } });
  assert.equal(unknown.state, "valid"); assert.equal(certificates.endWords(unknown), undefined);
});

test("one that ended, and one that never came, say why and where it is put right", () => {
  const ended = line({ https: { on: true, not_after: inDays(-3) } });
  assert.equal(ended.state, "expired"); assert.equal(ended.needs, true); assert.equal(ended.forced, undefined);
  assert.deepEqual(certificates.stateWords(ended, false), { tone: "danger", label: "Expired" });
  assert.equal(certificates.endWords(ended, "en").left, undefined);
  const missing = line({ https: none });
  assert.equal(plain(missing.why), "Most often because shop.example does not point at this server yet. The panel keeps trying by itself."); assert.equal(missing.fix, "domains"); assert.equal(missing.needs, true);
  assert.equal(certificates.stateWords(missing, false).label, "None yet");
  for (const https of [none, { on: true, not_after: inDays(5) }, { on: true, not_after: inDays(-5) }]) {
    const folder = line({ https, site_folder_changed: true });
    assert.match(plain(folder.why), /folder was changed from inside/); assert.equal(folder.fix, "settings");
    // One that does not run gets and renews none: nothing to do before it does.
    const suspended = line({ https, state: "suspended" });
    assert.match(plain(suspended.why), /is suspended, and the panel (gets|renews) certificates only for websites that are running/);
    assert.equal(suspended.needs, false); assert.equal(suspended.fix, "settings");
    // The reason says that it is suspended, so the word is not put there twice.
    assert.equal(suspended.stopped, "");
    assert.match(plain(line({ https, state: "recovery_required" }).why), /needs a check/);
  }
  assert.equal(line({ state: "suspended" }).stopped, "Suspended"); assert.equal(line({ state: "recovery_required" }).stopped, "Needs review");
  // A valid one with a changed folder is fine until the panel would renew it
  // or add a domain: it skips both while the folder is changed.
  const changed = (over) => line({ site_folder_changed: true, ...over });
  assert.equal(changed({}).needs, false); assert.equal(changed({}).fix, "domains");
  for (const over of [{ https: { on: true, not_after: inDays(20) } }, { aliases: [{ name: "www.shop.example", https: "waiting_for_dns" }] }, { aliases: [{ name: "www.shop.example", https: "pending" }] }]) {
    const blocked = changed(over);
    assert.deepEqual([blocked.state, blocked.needs, blocked.fix, blocked.unreached], ["valid", true, "settings", []]);
    assert.match(plain(blocked.why), /folder was changed from inside/); assert.deepEqual(blocked.uncovered, (over.aliases ?? []).map((a) => a.name));
    assert.equal(changed({ ...over, state: "suspended" }).needs, false);
  }
  assert.match(plain(line({ https: { on: true, not_after: inDays(5), source: "copied" } }).why), /still points at the old server/);
});

test("the other domains: covered, not reached, and not yet", () => {
  const aliases = [{ name: "a.example", https: "on" }, { name: "b.example", https: "waiting_for_dns" }, { name: "c.example", https: "pending" }];
  const some = line({ aliases });
  assert.deepEqual([some.others, some.unreached, some.uncovered], [["a.example", "b.example", "c.example"], ["b.example"], ["c.example"]]);
  assert.equal(some.state, "valid"); assert.equal(some.needs, true); assert.equal(some.fix, "domains");
  assert.equal(line({ aliases: aliases.slice(2) }).needs, false);
  // Without a certificate at all, that is said once; every domain is still
  // named, and found by the search.
  const bare = line({ aliases, https: none });
  assert.deepEqual([bare.unreached, bare.uncovered, bare.others.length], [[], [], 3]);
  assert.equal(certificates.filterCertificates([bare], { query: "C.example", show: "all" }).length, 1);
  // Certificates not set up, and one from the old server without this name.
  assert.deepEqual(line({ aliases: [{ name: "www.shop.example", https: "off" }], certificates_set_up: false }, true).uncovered, ["www.shop.example"]);
  assert.equal(plain(certificates.namesWords(["a", "b"])), "a and b"); assert.equal(plain(certificates.namesWords(["a", "b", "c"])), "a, b and c");
  assert.equal(plain(certificates.namesWords(["a", "b", "c", "d"])), "a, b and 2 more"); assert.equal(plain(certificates.namesWords(["a"])), "a");
});

test("certificates not set up on the server: said once for all, not for each website", () => {
  const { off, lines } = certificates.certificateLines([site("a", "shop.example", { https: none, certificates_set_up: false }), site("b", "blog.example", { https: { on: true, not_after: inDays(3) }, certificates_set_up: false })], now);
  assert.equal(off, true);
  assert.deepEqual(lines.map((l) => [l.domain, l.why, l.needs, certificates.stateWords(l, off).label]), [["shop.example", undefined, true, "None"], ["blog.example", undefined, true, "Not renewed"]]);
});

const sites = [
  site("1", "zebra.example"), site("2", "apple.example", { always_https: false }),
  site("3", "ending.example", { https: { on: true, not_after: inDays(4) } }), site("4", "none.example", { https: none }),
  site("5", "ended.example", { https: { on: true, not_after: inDays(-1) } }), site("6", "gone.example", { state: "partly_deleted", https: none }),
  site("7", "paused.example", { state: "suspended", https: { on: true, not_after: inDays(-9) } }),
  site("8", "alias.example", { aliases: [{ name: "www.alias.example", https: "waiting_for_dns" }] }),
];
const { lines } = certificates.certificateLines(sites, now);

test("what needs attention comes first, the worst first, then by name", () => {
  assert.deepEqual(lines.map((l) => l.domain), ["ended.example", "none.example", "ending.example", "alias.example", "apple.example", "paused.example", "zebra.example"]);
});

test("search and filter, and the address that keeps them", () => {
  const shown = (query, show = "all") => certificates.filterCertificates(lines, { query, show }).map((l) => l.domain);
  assert.deepEqual(shown("WWW.alias"), ["alias.example"]);
  assert.deepEqual(shown("example  end"), ["ended.example", "ending.example"]);
  assert.deepEqual(shown("", "attention"), ["ended.example", "none.example", "ending.example", "alias.example"]);
  assert.deepEqual(shown("", "none"), ["ended.example", "none.example", "paused.example"]);
  assert.deepEqual(shown("", "http"), ["apple.example"]);
  assert.deepEqual(certificates.certificateFilterFrom({ q: 12, show: "attention" }), { query: "12", show: "attention" });
  assert.deepEqual(certificates.certificateFilterFrom({ show: "else" }), certificates.noCertificateFilter);
  assert.deepEqual(certificates.certificateFilterSearch({ query: " a ", show: "http" }), { q: "a", show: "http" });
  assert.deepEqual(certificates.certificateFilterSearch(certificates.noCertificateFilter), { q: undefined, show: undefined });
});

test("the switch is off whether or not there is a certificate, and waits while it is on without one", () => {
  const forced = (always_https, https) => line({ always_https, https }).forced;
  assert.deepEqual([forced(true, { on: true, not_after: inDays(9) }), forced(false, { on: true, not_after: inDays(9) }), forced(true, none), forced(false, none)], [true, false, undefined, false]);
});

test("the count: one in force is valid until it ends, and only websites that run are counted, as on Home", () => {
  const count = (...states) => certificates.certificatesCount(states.map((state) => ({ state, runs: true })), 0, false);
  const stopped = { state: "expired", runs: false };
  assert.equal(certificates.certificatesCount([{ state: "valid", runs: true }, { state: "valid", runs: true }, stopped], 0, false), "All 2 running websites have a valid certificate.");
  assert.equal(certificates.certificatesCount([{ state: "valid", runs: true }, stopped], 0, false), "The only running website has a valid certificate.");
  assert.equal(certificates.certificatesCount([stopped], 0, false), "No website is running.");
  assert.equal(count("valid", "ending", "none"), "2 of 3 websites have a valid certificate.");
  assert.equal(count("valid", "none"), "1 of 2 websites has a valid certificate.");
  assert.equal(count("valid", "valid"), "All 2 websites have a valid certificate."); assert.equal(count("none", "expired"), "None of the 2 websites has a valid certificate.");
  assert.equal(count("valid"), "The only website has a valid certificate."); assert.equal(count("expired"), "The only website has no valid certificate.");
  assert.equal(certificates.certificatesCount(lines, 3, true), "3 of 7 websites");
  assert.equal(certificates.endWords({ state: "valid", until: new Date(inDays(1)), daysLeft: 1 }, "en").left, "1 day left");
});
