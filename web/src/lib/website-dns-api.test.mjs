// The website DNS client (website-dns-api.ts): it reads the server's answer
// strictly, checks a record before it is sent, names the zone serial in
// every change, and turns every refusal into what happened, why and what to
// do next. The answers have the Go handler's shape
// (internal/api/website_dns.go). No browser, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const sitesURL = moduleURL(readFileSync(new URL("./sites-api.ts", import.meta.url), "utf8"));
const hostURL = moduleURL(readFileSync(new URL("./your-host.ts", import.meta.url), "utf8"));
const api = await import(moduleURL(readFileSync(new URL("./website-dns-api.ts", import.meta.url), "utf8").replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./your-host"', JSON.stringify(hostURL))));

const id = "0123456789abcdef0123456789abcdef";
const off = {
  $schema: "http://127.0.0.1/schemas/WebsiteDNS.json",
  account_id: id, revision: 7, available: true, domain: "example.com", hosted: false, record_sets: [], recent: [],
  nameservers: ["ns1.host.test", "ns2.host.test"], address: "203.0.113.10", ready: true, signed: false, keys: [],
};
// A key and its DS record as PowerDNS 5.1.8 made them for example.com.
const key = {
  key_tag: 46288, algorithm: 13, algorithm_name: "ECDSAP256SHA256", digest_type: 2, digest: "c2a774fc67f167b0e8d9df2fa46095ff819b462cfe856355726f0b2503cc2cb3",
  flags: 257, public_key: "44AwtOe3b6DLzWmVxdKq8iXCDaP2SqFB4FJzytUgl3L1Bld6XiZI9+x9YyyCz2dpK71BiO2SXmYdiZU/kRPozA==",
};
const hosted = {
  ...off, hosted: true, serial: 2026122001,
  record_sets: [
    { name: "@", type: "A", ttl: 3600, values: ["203.0.113.10"] },
    { name: "@", type: "NS", ttl: 3600, values: ["ns1.host.test", "ns2.host.test"] },
    { name: "@", type: "SOA", ttl: 3600, values: ["ns1.host.test. hostmaster.example.com. 2026122001 10800 3600 604800 3600"] },
    { name: "www", type: "A", ttl: 3600, values: ["203.0.113.10"] },
  ],
  recent: [{ sequence: 1, account_id: id, domain: "example.com", action: "enabled", actor: "local-operator", recorded_at: "2026-12-20T09:00:00Z" }],
};
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-12-20T10:15:00Z" };

function server(...answers) {
  const calls = [];
  globalThis.fetch = async (url, init) => {
    calls.push({ url, init });
    const [status, body] = answers.shift() ?? [500, {}];
    return new Response(body === undefined ? "" : JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  };
  return calls;
}

test("a read asks for the website's zone by its id and reads it", async () => {
  const calls = server([200, hosted]);
  const zone = await api.getWebsiteDns(id);
  assert.equal(calls[0].url, `/api/v1/websites/sites/${id}/dns`);
  assert.equal(calls[0].init.method, "GET");
  assert.equal(zone.serial, 2026122001);
  assert.equal(zone.record_sets.length, 4);
  assert.equal(zone.not_ready, "");
  assert.deepEqual(api.parseWebsiteDns(off).serial, 0);
});

test("every change the broker journals is read, and has words", () => {
  const go = readFileSync(new URL("../../../internal/hostaccounts/dns.go", import.meta.url), "utf8");
  const valid = /\nfunc \(e DNSEvent\) valid\(\) bool \{\n([\s\S]*?)\n\}\n/.exec(go)[1];
  const actions = [...valid.matchAll(/\tcase ([^\n]+):\n/g)].flatMap((m) => [...m[1].matchAll(/"([a-z]+)"/g)].map((a) => a[1]));
  assert.ok(actions.length >= 5, actions.join());
  for (const action of actions) {
    const about = { set: { name: "www", type: "A", values: ["192.0.2.1"] }, nameservers: { values: ["ns1.host.test", "ns2.host.test"] } };
    const event = { ...hosted.recent[0], action, ...about[action] };
    const zone = api.parseWebsiteDns({ ...hosted, recent: [event] });
    assert.ok(zone, action);
    assert.ok(api.eventWords(zone.recent[0]).length > 10, action);
  }
  assert.equal(api.eventWords({ action: "nameservers", values: ["ns1.host.test", "ns2.host.test"] }), "Set the zone's name servers to ns1.host.test and ns2.host.test");
});

test("an answer the panel does not expect is refused whole", () => {
  const bad = {
    "another account": { ...hosted, account_id: "x" },
    "hosted with no serial": { ...hosted, serial: undefined },
    "records while not hosted": { ...off, record_sets: hosted.record_sets },
    "hosted while not available": { ...hosted, available: false },
    "a name with markup": { ...hosted, record_sets: [{ name: "<b>", type: "A", ttl: 60, values: ["192.0.2.1"] }] },
    "a set with no values": { ...hosted, record_sets: [{ name: "@", type: "A", ttl: 60, values: [] }] },
    "an event of another domain": { ...hosted, recent: [{ ...hosted.recent[0], domain: "other.test" }] },
    "an unknown event": { ...hosted, recent: [{ ...hosted.recent[0], action: "deleted" }] },
    "keys of a zone that is not signed": { ...hosted, keys: [key] },
    "signed while not hosted": { ...off, signed: true },
    "no word on signing": { ...hosted, signed: undefined },
    "no keys": { ...hosted, signed: true, keys: undefined },
    "a digest cut short": { ...hosted, signed: true, keys: [{ ...key, digest: key.digest.slice(2) }] },
    "another digest type": { ...hosted, signed: true, keys: [{ ...key, digest_type: 4 }] },
    "a public key that is none": { ...hosted, signed: true, keys: [{ ...key, public_key: "Private-key-format: v1.2" }] },
    "a key tag too large": { ...hosted, signed: true, keys: [{ ...key, key_tag: 65536 }] },
    "three name servers": { ...off, nameservers: ["a.test", "b.test", "c.test"] },
  };
  for (const [why, answer] of Object.entries(bad)) assert.equal(api.parseWebsiteDns(answer), undefined, why);
});

test("a signed zone is read with its DS record, and one changed by hand without", () => {
  const zone = api.parseWebsiteDns({ ...hosted, signed: true, keys: [{ ...key, private_key: "never" }] });
  assert.equal(zone.signed, true);
  assert.deepEqual(zone.keys, [key]);
  assert.deepEqual(api.parseWebsiteDns({ ...hosted, signed: true }).keys, []);
  assert.deepEqual([api.parseWebsiteDns(hosted).signed, api.parseWebsiteDns(hosted).keys], [false, []]);
});

// Stopping a signed zone, and removing one, first go without the domain; the
// server's refusal marks that it has to be typed, and only then it is sent.
test("signing names the serial, and stopping sends the domain only once it was typed", async () => {
  const signed = { ...hosted, signed: true, keys: [key], serial: 2026122002 };
  const calls = server([200, session], [200, signed], [200, session], [409, { title: "Conflict", status: 409, detail: "The domain's registrar has the DS record of this zone's key, so nothing was changed. Wait 2 hours, then try again.", errors: [{ message: "DS records at the registrar: 46288 13 2 c2a7", location: "body.confirm_domain" }] }], [200, session], [200, hosted], [200, session], [429, { title: "Too Many Requests", status: 429, detail: "Wait a few seconds, then try again." }], [200, session], [200, off]);
  const zone = await api.signDns(api.parseWebsiteDns(hosted));
  assert.equal(zone.keys.length, 1);
  await assert.rejects(api.unsignDns(zone), (e) => e.typeDomain === true && e.message === "Signing was not stopped." && /^The domain's registrar has/.test(e.why) && e.next === "" && /46288 13 2 c2a7/.test(e.technical));
  assert.equal((await api.unsignDns(zone, "example.com")).signed, false);
  await assert.rejects(api.disableDns(zone), (e) => e.typeDomain === false && e.message === "DNS hosting was not turned off.");
  await api.disableDns(zone, "example.com");
  const sent = calls.filter((c) => c.init.method === "POST").map((c) => [c.url.split("/dns/")[1], JSON.parse(c.init.body)]);
  assert.deepEqual(sent, [
    ["sign", { expected_revision: 7, expected_serial: 2026122001 }],
    ["unsign", { expected_revision: 7, expected_serial: 2026122002 }],
    ["unsign", { expected_revision: 7, expected_serial: 2026122002, confirm_domain: "example.com" }],
    ["disable", { expected_revision: 7, expected_serial: 2026122002 }],
    ["disable", { expected_revision: 7, expected_serial: 2026122002, confirm_domain: "example.com" }],
  ]);
});

test("the registrar's name servers are the zone's own, and an admin is told when the panel's differ", () => {
  const made = { ...hosted, record_sets: hosted.record_sets.map((s) => (s.type === "NS" ? { ...s, values: ["ns1.old.test", "ns2.old.test"] } : s)) };
  const zone = api.parseWebsiteDns(made);
  assert.deepEqual(api.zoneNameservers(zone), ["ns1.old.test", "ns2.old.test"]);
  assert.deepEqual(api.nameserverRepair(zone), { other: true, noAddress: [], elsewhere: [] });
  // The same two, in either order, are the same.
  assert.equal(api.nameserverRepair(api.parseWebsiteDns({ ...hosted, nameservers: ["ns2.host.test", "ns1.host.test"] })), undefined);
  // A panel with no name servers of its own has nothing to change it to.
  assert.equal(api.nameserverRepair(api.parseWebsiteDns({ ...made, nameservers: [], ready: false, not_ready: "Set them." })), undefined);
  assert.equal(api.nameserverRepair(api.parseWebsiteDns(off)), undefined);
  // Name servers inside the zone need an address there.
  const inside = { ...hosted, nameservers: ["ns1.example.com", "ns2.example.com"], record_sets: [
    { name: "@", type: "NS", ttl: 3600, values: ["ns1.example.com", "ns2.example.com"] }, { name: "ns1", type: "A", ttl: 3600, values: ["203.0.113.10"] },
  ] };
  assert.deepEqual(api.nameserverRepair(api.parseWebsiteDns(inside)), { other: false, noAddress: ["ns2.example.com"], elsewhere: [] });
  // The page shows the zone's own, never the panel's options.
  const page = readFileSync(new URL("../websites/DnsZoneSection.tsx", import.meta.url), "utf8");
  assert.match(page, /At the domain's registrar, set its name servers to:<\/span>\s*<ul[^>]*>\{zoneNameservers\(zone\)\.map/);
});

test("a name server that leads to another machine is said, whether or not the zone names it yet", () => {
  const at = (ns2, more = {}) => api.nameserverRepair(api.parseWebsiteDns({ ...hosted, nameservers: ["ns1.example.com", "ns2.example.com"], record_sets: [
    { name: "@", type: "NS", ttl: 3600, values: ["ns1.example.com", "ns2.example.com"] }, { name: "ns1", type: "A", ttl: 3600, values: ["203.0.113.10"] }, { name: "ns2", type: "A", ttl: 3600, values: ns2 },
  ], ...more }));
  assert.equal(at(["203.0.113.10"]), undefined);
  assert.deepEqual(at(["192.0.2.66"]), { other: false, noAddress: [], elsewhere: [{ name: "ns2.example.com", values: ["192.0.2.66"] }] });
  assert.equal(at(["203.0.113.10", "192.0.2.66"]).elsewhere.length, 1);
  assert.deepEqual(at(["192.0.2.66"], { nameservers: ["ns2.example.com", "ns1.host.test"] }), { other: true, noAddress: [], elsewhere: [{ name: "ns2.example.com", values: ["192.0.2.66"] }] });
  // A panel with no public address has none to compare with.
  assert.equal(at(["192.0.2.66"], { ready: false, address: "127.0.0.1", not_ready: "Set --dns-ip." }), undefined);
  // The repair keeps such an address, so its outcome does not call it good,
  // and the page offers the button only for what the repair puts right.
  const page = readFileSync(new URL("../websites/DnsZoneSection.tsx", import.meta.url), "utf8");
  assert.match(page, /if \(!wrong\.other && wrong\.noAddress\.length === 0\) return <div[^\n]*data-testid="dns-nameservers-elsewhere">\{elsewhere\}<\/div>;/);
  const hook = readFileSync(new URL("../websites/use-website-dns.ts", import.meta.url), "utf8");
  assert.match(hook, /nameserverRepair\(next\)\?\.elsewhere\.length\s*\? "[^"]*not every one leads to this server/);
});

test("the zone is read again once the website's own revision is ahead of it", () => {
  const zone = api.parseWebsiteDns(hosted);
  assert.equal(api.zoneBehind(zone, 7), false);
  assert.equal(api.zoneBehind(zone, 8), true);
  assert.equal(api.zoneBehind(zone, 6), false);
  assert.equal(api.zoneBehind(undefined, 8), false);
  // Adding a domain above the section changes the tab's own read, whose
  // revision goes to the section, whose hook reads the zone again.
  assert.match(readFileSync(new URL("../SiteDomains.tsx", import.meta.url), "utf8"), /<DnsZoneSection accountId=\{site\.account_id\} revision=\{site\.revision\}/);
  assert.match(readFileSync(new URL("../websites/DnsZoneSection.tsx", import.meta.url), "utf8"), /useWebsiteDns\(accountId, revision\)/);
  assert.match(readFileSync(new URL("../websites/use-website-dns.ts", import.meta.url), "utf8"), /useEffect\(\(\) => \{\s*if \(zoneBehind\([^\n]*, revision\)\) retry\(\);\s*\}, \[zoneRevision, revision, retry\]\);/);
});

test("a record is checked before it is sent", () => {
  assert.equal(api.relativeName("WWW.Example.com.", "example.com"), "www");
  assert.equal(api.relativeName("example.com", "example.com"), "@");
  assert.equal(api.relativeName("", "example.com"), "@");
  assert.equal(api.checkName("_dmarc", "example.com"), undefined);
  assert.equal(api.checkName("*.shop", "example.com"), undefined);
  assert.ok(api.checkName("bad name", "example.com"));
  assert.ok(api.checkName("a.*", "example.com"));
  assert.equal(api.checkTtl("300"), undefined);
  assert.ok(api.checkTtl("30"));
  assert.ok(api.checkTtl("1e3"));
  const ok = { A: "203.0.113.10", AAAA: "2001:db8::10", CNAME: "shop.example.net", MX: "10 mail.example.com", TXT: "v=spf1 -all" };
  for (const [type, value] of Object.entries(ok)) assert.equal(api.checkValue(type, value), undefined, type);
  const wrong = { A: "256.1.1.1", AAAA: "2001:db8:::1", CNAME: "203.0.113.10", MX: "mail.example.com", TXT: "caf\u00e9" };
  for (const [type, value] of Object.entries(wrong)) assert.ok(api.checkValue(type, value), type);
  assert.deepEqual(api.checkValues("A", " 192.0.2.1\n\n192.0.2.2 "), { values: ["192.0.2.1", "192.0.2.2"] });
  assert.ok("problem" in api.checkValues("CNAME", "a.example.net\nb.example.net"));
  assert.ok("problem" in api.checkValues("A", "192.0.2.1\n192.0.2.1"));
  assert.ok("problem" in api.checkValues("TXT", ""));
  assert.equal(api.canEdit({ type: "SOA" }), false);
  assert.equal(api.canEdit({ type: "MX" }), true);
  assert.equal(api.displayName("@", "example.com"), "example.com");
  assert.equal(api.eventWords({ action: "set", name: "www", type: "A", values: [] }), "Removed A www");
});

test("values are sent in the exact form the broker takes and lists back", () => {
  assert.deepEqual(api.checkValues("CNAME", "Shop.Example.NET."), { values: ["shop.example.net"] });
  assert.deepEqual(api.checkValues("MX", "010   Mail.Example.com.\n20 backup.example.com"), { values: ["10 mail.example.com", "20 backup.example.com"] });
  assert.deepEqual(api.checkValues("AAAA", "2001:DB8:0:0:0:0:0:10"), { values: ["2001:db8::10"] });
  assert.deepEqual(api.checkValues("TXT", "  spaced text \r\n\n"), { values: ["  spaced text "] });
  assert.ok("problem" in api.checkValues("CNAME", "a.example.net\nA.example.net"));
  assert.ok("problem" in api.checkValues("TXT", "v=spf1 -all\t"));
  assert.ok("problem" in api.checkValues("AAAA", "2001:db8::1\n2001:DB8:0::1"));
  // Go's netip.Addr.String for each (RFC 5952).
  const go = { "2001:db8:0:0:1:0:0:1": "2001:db8::1:0:0:1", "0:0:0:0:0:0:0:0": "::", "2001:db8:0:1:1:1:1:1": "2001:db8:0:1:1:1:1:1", "fe80::0001": "fe80::1", "1:0:0:2:0:0:0:3": "1:0:0:2::3", "2001:0db8::": "2001:db8::" };
  for (const [given, want] of Object.entries(go)) assert.equal(api.canonicalIPv6(given), want, given);
  for (const bad of ["1::2::3", "12345::", "1:2:3:4:5:6:7:8:9", "1:2:3:4:5:6:7", "::ffff:1.2.3.4", "::ffff:102:304", "g::1"]) assert.equal(api.canonicalIPv6(bad), undefined, bad);
});

test("one record set is held to the broker's size before it is sent", () => {
  const go = readFileSync(new URL("../../../internal/hostaccounts/dns.go", import.meta.url), "utf8");
  const bound = 1024 * Number(/\tmaxDNSSetBytes = (\d+) << 10\n/.exec(go)[1]);
  const texts = (...sizes) => sizes.map((n, i) => String.fromCharCode(97 + i) + "x".repeat(n - 1));
  // The same set as TestDNSRecordSetSizeIsBounded: exactly the bound.
  const full = texts(4000, 4000, 4000, 4000, 258);
  assert.equal(api.setBytes("TXT", full), bound);
  assert.deepEqual(api.checkValues("TXT", full.join("\n")), { values: full });
  assert.match(api.checkValues("TXT", texts(4000, 4000, 4000, 4000, 259).join("\n")).problem, /too large for one DNS answer/);
  const host = `${"a".repeat(60)}.${"b".repeat(60)}.${"c".repeat(60)}`;
  assert.match(api.checkValues("MX", Array.from({ length: 100 }, (_, i) => `${i} ${host}.m${i}.example.net`).join("\n")).problem, /too large/);
  assert.ok("values" in api.checkValues("AAAA", Array.from({ length: 100 }, (_, i) => `2001:db8::${(i + 1).toString(16)}`).join("\n")));
});

test("a name the broker allows, ending in an underscore, is read", () => {
  const zone = api.parseWebsiteDns({ ...hosted, record_sets: [...hosted.record_sets, { name: "foo_", type: "TXT", ttl: 300, values: ["x"] }] });
  assert.ok(zone);
  assert.equal(api.checkName("foo_", "example.com"), undefined);
  assert.ok(api.checkName("foo-", "example.com"));
});

test("a change sends the session's CSRF token, the revision and the serial", async () => {
  const zone = api.parseWebsiteDns(hosted);
  const next = { ...hosted, serial: 2026122002 };
  const calls = server([200, session], [200, next]);
  const got = await api.saveRecords(zone, "_dmarc.example.com", "TXT", 300, ["v=DMARC1; p=none"]);
  assert.equal(got.serial, 2026122002);
  assert.equal(calls[1].url, `/api/v1/websites/sites/${id}/dns/records`);
  assert.equal(calls[1].init.headers["X-CSRF-Token"], session.csrf_token);
  assert.deepEqual(JSON.parse(calls[1].init.body), { expected_revision: 7, expected_serial: 2026122001, name: "_dmarc", type: "TXT", ttl: 300, values: ["v=DMARC1; p=none"] });
  const removed = server([200, session], [200, next]);
  await api.removeRecords(zone, { name: "www", type: "A" });
  assert.deepEqual(JSON.parse(removed[1].init.body), { expected_revision: 7, expected_serial: 2026122001, name: "www", type: "A" });
  const enabled = server([200, session], [200, hosted]);
  await api.enableDns(api.parseWebsiteDns(off));
  assert.deepEqual(JSON.parse(enabled[1].init.body), { expected_revision: 7 });
  const repaired = server([200, session], [200, next]);
  await api.repairNameservers(zone);
  assert.equal(repaired[1].url, `/api/v1/websites/sites/${id}/dns/nameservers`);
  assert.deepEqual(JSON.parse(repaired[1].init.body), { expected_revision: 7, expected_serial: 2026122001 });
  const disabled = server([200, session], [200, off]);
  await api.disableDns(zone);
  assert.deepEqual(JSON.parse(disabled[1].init.body), { expected_revision: 7, expected_serial: 2026122001 });
});

test("a refusal says what happened, why and what to do, with the server's words", async () => {
  const zone = api.parseWebsiteDns(hosted);
  server([200, session], [409, { title: "Conflict", status: 409, detail: "The DNS zone changed after the page loaded it, so nothing was changed. Reload the page to see the zone as it is now, then try again.", errors: [{ message: "hostaccounts: conflict" }] }]);
  await assert.rejects(api.saveRecords(zone, "www", "A", 300, ["192.0.2.1"]), (e) => e instanceof api.DnsApiError && e.status === 409 && e.message === api.whatFailed.save && e.why.startsWith("The DNS zone changed") && e.next === "" && e.technical.includes("hostaccounts: conflict") && e.technical.includes("serial 2026122001"));
  server([503, {}]);
  await assert.rejects(api.getWebsiteDns(id), (e) => e.status === 503 && e.why.length > 0 && e.next.includes("Try again"));
  server([200, { ...hosted, account_id: "fedcba9876543210fedcba9876543210" }]);
  await assert.rejects(api.getWebsiteDns(id), (e) => e.status === 0 && e.why.includes("not in the form"));
  server([200, { authenticated: false }]);
  await assert.rejects(api.disableDns(zone), (e) => e.status === 401);
});

test("a change the server cannot vouch for is never called not made", async () => {
  const go = readFileSync(new URL("../../../internal/api/website_dns.go", import.meta.url), "utf8");
  const detail = /\tdnsNotConfirmed +(?:= )"([^"]+)"/.exec(go)[1];
  const zone = api.parseWebsiteDns(hosted);
  for (const change of [() => api.saveRecords(zone, "www", "A", 300, ["192.0.2.1"]), () => api.removeRecords(zone, { name: "www", type: "A" }), () => api.repairNameservers(zone), () => api.disableDns(zone), () => api.signDns(zone), () => api.unsignDns(zone), () => api.enableDns(api.parseWebsiteDns(off))]) {
    server([200, session], [503, { title: "Service Unavailable", status: 503, detail, errors: [{ message: "hostaccounts: unavailable" }] }]);
    await assert.rejects(change(), (e) => e.status === 503 && e.message === "The panel could not confirm the change." && e.why === detail && e.technical.includes("hostaccounts: unavailable"));
    server([200, session], [502, undefined]);
    await assert.rejects(change(), (e) => e.status === 502 && e.message === "The panel could not confirm the change." && e.next.includes("Reload the page to see the zone"));
  }
  // A 503 that came before any change keeps its own title.
  server([200, session], [503, { status: 503, detail: "This panel cannot manage DNS zones yet, so none are shown. Whoever runs this server can add that by updating Sifruno." }]);
  await assert.rejects(api.disableDns(zone), (e) => e.message === api.whatFailed.disable);
});

// A customer's answer (customerDNS in internal/api/website_dns.go): the rows
// the host keeps are marked, the panel's own settings are left out, and who
// made a change is you, customer or host.
const mine = {
  ...hosted, nameservers: [], address: "", ready: false,
  record_sets: [
    ...hosted.record_sets.map((s) => ({ ...s, kept: s.type === "A" ? "website" : "server" })),
    { name: "*", type: "A", ttl: 3600, values: ["203.0.113.10"], kept: "answer" },
    { name: "@", type: "MX", ttl: 3600, values: ["10 mail.example.net"] },
    { name: "ns1", type: "A", ttl: 3600, values: ["203.0.113.10"], kept: "server" },
  ],
  recent: ["host", "customer", "you"].map((actor, i) => ({ ...hosted.recent[0], sequence: i + 1, actor })),
};

test("a customer changes the records its host does not keep, and reads why the others are kept", () => {
  const zone = api.parseWebsiteDns(mine);
  assert.deepEqual(zone.record_sets.filter(api.canEdit).map((s) => `${s.name} ${s.type}`), ["@ MX"]);
  const words = zone.record_sets.map((s) => api.keptWords(s));
  for (const [i, s] of zone.record_sets.entries()) assert.equal(words[i] === "", s.kept === undefined, `${s.name} ${s.type}`);
  assert.equal(api.keptWords({ type: "A", kept: "website" }, "HostLelo"), "Kept by HostLelo (your host): it brings visitors to this website.");
  assert.match(api.keptWords({ type: "NS", kept: "server" }), /^Kept by your host: the zone does not work without it\.$/);
  // Every reason the server gives has words here, and no other is read.
  const go = readFileSync(new URL("../../../internal/hostaccounts/dns_kept.go", import.meta.url), "utf8");
  const reasons = [...go.matchAll(/\tDNSKept[A-Z][a-z]+ = "([a-z]+)"/g)].map((m) => m[1]);
  assert.equal(reasons.length, 3);
  for (const kept of reasons) {
    assert.ok(api.parseWebsiteDns({ ...mine, record_sets: [{ ...mine.record_sets[0], kept }] }), kept);
    assert.ok(api.keptWords({ type: "A", kept }).length > 30, kept);
  }
  assert.equal(api.parseWebsiteDns({ ...mine, record_sets: [{ ...mine.record_sets[0], kept: "because" }] }), undefined);
  // An admin's answer marks none.
  assert.equal(api.parseWebsiteDns(hosted).record_sets.filter(api.canEdit).length, 2);
  // The panel's name servers are not a customer's to compare with.
  assert.equal(api.nameserverRepair(zone), undefined);
  assert.deepEqual(zone.recent.map((e) => api.actorWords(e.actor, true)), ["your host", "another login of this website", "you"]);
  // An admin reads the name as it was recorded, even one called "you".
  assert.equal(api.actorWords("you", false), "you");
  assert.equal(api.actorWords("local-operator", false), "local-operator");
});

test("a customer is shown the zone only while it is hosted here, with controls only for its own changes", () => {
  const page = readFileSync(new URL("../websites/DnsZoneSection.tsx", import.meta.url), "utf8");
  assert.match(page, /if \(customer && \(zone \? !zone\.hosted : !d\.problem\)\) return null;/);
  assert.match(page, /viewer\.can\("POST [^"]*\/dns\/disable"\) && <div><Button[^]*?Turn off DNS hosting<\/Button>/);
  assert.match(page, /\{canChange && canEdit\(set\) &&/);
});

test("a customer's errors never send it to the server, and too many changes says to wait", async () => {
  const zone = api.parseWebsiteDns(mine);
  const go = readFileSync(new URL("../../../internal/api/website_dns.go", import.meta.url), "utf8");
  for (const name of ["dnsTooManyChanges", "dnsChangeStillOn"]) {
    const detail = new RegExp(`\\t${name} +(?:= )?"([^"]+)"`).exec(go)[1];
    server([200, session], [429, { title: "Too Many Requests", status: 429, detail }]);
    await assert.rejects(api.saveRecords(zone, "blog", "A", 300, ["192.0.2.1"]), (e) => e.status === 429 && e.message === api.whatFailed.save && e.why === detail && e.next === "" && e.customerNext === undefined);
  }
  for (const answer of [[503, {}], [500, {}], [400, {}], [200, {}]]) {
    server(answer);
    await assert.rejects(api.getWebsiteDns(id), (e) => typeof e.customerNext === "string" && !/service|server|log/i.test(e.customerNext), String(answer[0]));
  }
});

test("nothing is sent for an address that does not name a website", async () => {
  const calls = server([200, hosted]);
  await assert.rejects(api.getWebsiteDns("../x"), (e) => e.status === 404 && e.technical.includes("nothing was sent"));
  assert.equal(calls.length, 0);
});

test("the second name server's name leads to that server, and is not said to be elsewhere", () => {
  const zone = { address: "203.0.113.10", second: { name: "ns2.example.com", address: "198.51.100.20" } };
  assert.equal(api.nameserverAddress(zone, "ns2.example.com"), "198.51.100.20");
  assert.equal(api.nameserverAddress(zone, "ns1.example.com"), "203.0.113.10");
  assert.equal(api.nameserverAddress({ address: "203.0.113.10" }, "ns2.example.com"), "203.0.113.10");
});
