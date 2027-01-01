// The server panel's DNS page (lib/dns-zones.ts): the answer is read
// strictly, and the filter, the count and the words say what it holds.
// Synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./dns-zones.ts", import.meta.url), "utf8");
const dns = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);

const line = (digit, domain, change = {}) => ({ account_id: digit.repeat(32), domain, state: "hosted", records: 9, signed: false, ...change });
const lines = [
  line("a", "astray.example", { needs: "name_servers" }),
  line("b", "blog.example", { state: "none", records: 0 }),
  line("c", "shop.example", { signed: true }),
  line("d", "silent.example", { state: "not_read", records: 0 }),
];
const answer = (change = {}) => ({ available: true, nameservers: ["ns1.host.example", "ns2.host.example"], address: "203.0.113.10", ready: true, zones: lines, ...change });

test("the server's answer is read strictly", () => {
  const read = dns.parseDnsZones(answer({ second: { name: "ns2.host.example", address: "203.0.113.20" } }));
  assert.deepEqual(read.zones, lines);
  assert.equal(read.not_ready, "");
  assert.equal(dns.leadsTo(read, "ns1.host.example"), "203.0.113.10");
  assert.equal(dns.leadsTo(read, "ns2.host.example"), "203.0.113.20");
  for (const wrong of [undefined, [], answer({ available: "yes" }), answer({ zones: {} }), answer({ nameservers: ["a", "b", "c"] }), answer({ second: { name: 1 } }),
    answer({ zones: [line("a", "")] }), answer({ zones: [line("x", "a.example")] }), answer({ zones: [line("a", "a.example", { state: "maybe" })] }),
    answer({ zones: [line("a", "a.example", { records: -1 })] }), answer({ zones: [line("a", "a.example", { needs: "love" })] }),
    // A zone that is not here holds nothing.
    answer({ zones: [line("a", "a.example", { state: "none" })] }), answer({ zones: [line("a", "a.example", { state: "not_read", records: 0, signed: true })] })]) {
    assert.equal(dns.parseDnsZones(wrong), undefined, JSON.stringify(wrong)?.slice(0, 200));
  }
});

test("search and filter are kept in the address and find the right rows", () => {
  const names = (filter) => dns.filterZones(lines, { ...dns.noZoneFilter, ...filter }).map((z) => z.domain);
  assert.deepEqual(names({}), lines.map((z) => z.domain));
  assert.deepEqual(names({ show: "hosted" }), ["astray.example", "shop.example"]);
  assert.deepEqual(names({ show: "none" }), ["blog.example"]);
  // A zone that was not read is not called "not hosted", and needs a look.
  assert.deepEqual(names({ show: "attention" }), ["astray.example", "silent.example"]);
  assert.deepEqual(names({ query: " SHOP " }), ["shop.example"]);
  const filter = { query: "shop", show: "hosted" };
  assert.deepEqual(dns.zoneFilterFrom(dns.zoneFilterSearch(filter)), filter);
  assert.deepEqual(dns.zoneFilterSearch(dns.noZoneFilter), { q: undefined, show: undefined });
  assert.deepEqual(dns.zoneFilterFrom({ q: 123, show: "everything" }), { query: "123", show: "all" });
});

test("the count says how many are here, and never that an unread one is not", () => {
  assert.equal(dns.zonesCount(lines, 4, false), "The DNS of 2 of 4 websites is hosted here.");
  assert.equal(dns.zonesCount(lines, 1, true), "1 of 4 websites");
  assert.equal(dns.zonesCount([lines[0], lines[2]], 2, false), "The DNS of all 2 websites is hosted here.");
  assert.equal(dns.zonesCount([lines[2]], 1, false), "The DNS of the only website is hosted here.");
});

test("each row's button names the job", () => {
  assert.deepEqual(lines.map((z) => dns.zoneAction(z, true)), ["Edit records", "Host DNS here", "Edit records", "Open"]);
  assert.equal(dns.zoneAction(lines[1], false), "Open", "a server that is not ready offers no zone");
});

test("a refusal says why in the server's words, and a lost connection what to check", async () => {
  const real = globalThis.fetch;
  const readWith = async (fetch) => { globalThis.fetch = fetch; try { return await dns.readDnsZones().then(() => undefined, (e) => e); } finally { globalThis.fetch = real; } };
  const json = (status, body) => async () => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  const refused = await readWith(json(503, { detail: "The Panel helper did not answer.", errors: [{ message: "account service: unavailable" }] }));
  assert.deepEqual([refused.message, refused.why, refused.next, refused.status], ["The websites' DNS could not be read.", "The Panel helper did not answer.", "", 503]);
  assert.match(refused.technical, /HTTP 503; account service: unavailable$/);
  assert.equal((await readWith(json(401, {}))).why, "Your sign-in has ended.");
  assert.match((await readWith(async () => { throw new TypeError("offline"); })).why, /lost its connection/);
  assert.match((await readWith(json(200, { zones: [] }))).why, /not in the form/);
  assert.equal(await readWith(json(200, answer())), undefined);
});
