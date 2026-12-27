// The "Check now" client (dns-check-api.ts): it reads the server's answer
// strictly, in every state, and turns every refusal into what happened,
// why and what to do next. The answers below are the Go handler's own
// (internal/api/dns_check.go, captured from its tests' fake resolver), so
// a change on either side shows here. No browser, no server, no DNS.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const hostURL = moduleURL(read("./your-host.ts"));
const dnsURL = moduleURL(read("./dns-help.ts").replace('"./your-host"', JSON.stringify(hostURL)));
const api = await import(moduleURL(read("./dns-check-api.ts").replace('"./dns-help"', JSON.stringify(dnsURL))));

const id = "acc00000000000000000000000000001";
const pointTo = { type: "A", address: "203.0.113.10" };
const schema = { $schema: "http://127.0.0.1:8080/WebsiteDNSCheck.json" };

// The handler's answers.
const go = {
  allHere: { ...schema, checked_at: "2026-12-11T10:01:00Z", point_to: pointTo, names: [{ name: "example.com", state: "points_here", addresses: ["203.0.113.10"] }, { name: "www.example.com", state: "points_here", addresses: ["203.0.113.10"] }] },
  oneElsewhere: { ...schema, checked_at: "2026-12-11T10:02:00Z", point_to: pointTo, names: [{ name: "example.com", state: "points_here", addresses: ["203.0.113.10"] }, { name: "www.example.com", state: "points_elsewhere", addresses: ["198.51.100.7", "198.51.100.8", "2001:db8::99"] }] },
  partlyHere: { ...schema, checked_at: "2026-12-11T10:03:00Z", point_to: pointTo, names: [{ name: "example.com", state: "partly_here", addresses: ["203.0.113.10", "2001:db8::99"] }, { name: "www.example.com", state: "points_here", addresses: ["203.0.113.10"] }] },
  noRecord: { ...schema, checked_at: "2026-12-11T10:04:00Z", point_to: pointTo, names: [{ name: "example.com", state: "points_here", addresses: ["203.0.113.10"] }, { name: "www.example.com", state: "no_record", addresses: [] }] },
  notChecked: { ...schema, checked_at: "2026-12-11T10:05:00Z", point_to: pointTo, names: [
    { name: "example.com", state: "not_checked", addresses: ["203.0.113.10"], problem: "timeout", technical: "AAAA record: lookup example.com. on 192.0.2.53:53: i/o timeout" },
    { name: "www.example.com", state: "not_checked", addresses: [], problem: "failed", technical: "A record: lookup www.example.com. on 192.0.2.53:53: server misbehaving" },
  ] },
  ipv6: { ...schema, checked_at: "2026-12-11T10:06:00Z", point_to: { type: "AAAA", address: "2001:db8::10" }, names: [{ name: "example.com", state: "points_here", addresses: ["2001:db8::10"] }] },
  tooSoon: { $schema: "http://127.0.0.1:8080/ErrorModel.json", title: "Too Many Requests", status: 429, detail: "This website's domain was checked a moment ago. Wait a few seconds, then check again." },
  noAddress: { $schema: "http://127.0.0.1:8080/ErrorModel.json", title: "Conflict", status: 409, detail: "This server's public address is not set, so there is nothing to compare the domain's records with. Whoever runs this server can set it.", errors: [{ message: "the panel's --dns-ip is not an address visitors can reach (loopback, private, unspecified or not set); on the server, as root, run install.sh again with --public-ip and the server's public address" }] },
  notFound: { type: "about:blank", title: "Not Found", status: 404, detail: "That website was not found. It may have been removed, or it was not made with New website.", error: "website_not_found", authenticated: false },
};
const strip = ({ $schema, ...rest }) => rest;
// The same with the hosted zone's name servers (WebsiteDNSNameServers).
const leadsHere = (name) => ({ name, state: "points_here", addresses: ["203.0.113.10"] });
const nameServers = { state: "points_here", expected: ["ns1.host.test", "ns2.host.test"], found: ["ns1.host.test", "ns2.host.test"], addresses: [leadsHere("ns1.host.test"), leadsHere("ns2.host.test")] };
// And with them the DS records at the registrar (WebsiteDNSDS).
const noDs = { state: "none", found: [] };
const oldDs = { key_tag: 12345, algorithm: 13, digest_type: 2, digest: "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881", fits: false };
const withServers = (change) => ({ ...strip(go.allHere), name_servers: { ...nameServers, ...change }, ds: noDs });
const withDs = (ds) => ({ ...withServers({}), ds });

test("every state the server sends is read as it is", () => {
  for (const [name, answer] of Object.entries(go).filter(([name]) => !["tooSoon", "noAddress", "notFound"].includes(name))) {
    assert.deepEqual(api.parseDnsCheck(answer), strip(answer), name);
  }
});

test("the hosted zone's name servers are read in every state, and only when their parts agree", () => {
  const sixteen = Array.from({ length: 16 }, (_, i) => `n${String(i).padStart(2, "0")}.old.example`);
  const good = {
    here: {},
    "one of them": { state: "partly_here", found: ["ns2.host.test"] },
    "one of them and another": { state: "partly_here", found: ["ns1.host.test", "ns_1.old.example"] },
    "a list cut short before the zone's": { state: "partly_here", found: sixteen },
    others: { state: "points_elsewhere", found: ["ns1.old.example"] },
    none: { state: "no_record", found: [] },
    "no answer": { state: "not_checked", found: [], problem: "timeout", technical: "NS record: lookup example.com. on 192.0.2.53:53: i/o timeout" },
    "no address to compare with": { addresses: [] },
    "one that leads elsewhere": { addresses: [leadsHere("ns1.host.test"), { name: "ns2.host.test", state: "points_elsewhere", addresses: ["198.51.100.7"] }] },
  };
  for (const [name, change] of Object.entries(good)) assert.deepEqual(api.parseDnsCheck(withServers(change)), withServers(change), name);
  const bad = {
    "an unknown state": { state: "maybe" },
    "no zone name server": { expected: [], addresses: [] },
    "here with one missing": { found: ["ns1.host.test"] },
    "here with another": { found: ["ns1.host.test", "ns2.host.test", "ns3.old.example"] },
    "partly, but the same": { state: "partly_here" },
    "partly, but none of them": { state: "partly_here", found: ["ns1.old.example"] },
    "elsewhere with one of them": { state: "points_elsewhere", found: ["ns1.host.test", "ns1.old.example"] },
    "elsewhere with none": { state: "points_elsewhere", found: [] },
    "no record with one": { state: "no_record", found: ["ns1.old.example"] },
    "not a host name": { state: "points_elsewhere", found: ["<b>ns1</b>"] },
    "one twice": { state: "points_elsewhere", found: ["ns1.old.example", "ns1.old.example"] },
    "seventeen": { state: "points_elsewhere", found: [...sixteen, "n16.old.example"] },
    "an address for another name": { addresses: [leadsHere("ns1.host.test"), leadsHere("ns3.host.test")] },
    "an address missing": { addresses: [leadsHere("ns1.host.test")] },
    "not checked without why": { state: "not_checked", found: [] },
    "a problem beside an answer": { problem: "failed", technical: "x" },
  };
  for (const [name, change] of Object.entries(bad)) assert.equal(api.parseDnsCheck(withServers(change)), undefined, name);
  assert.equal(api.parseDnsCheck({ ...strip(go.allHere), name_servers: null, ds: noDs }), undefined);
});

test("the DS records at the registrar are read in every state, and only when their parts agree", () => {
  const ourDs = { ...oldDs, key_tag: 7, fits: true };
  const good = {
    none: noDs,
    "one that does not fit": { state: "does_not_fit", found: [oldDs], ttl: 86400 },
    "without its time": { state: "does_not_fit", found: [oldDs, { ...oldDs, algorithm: 8, digest_type: 1 }] },
    "one that fits, and an old one": { state: "fits", found: [ourDs, oldDs], ttl: 3600 },
    "one that fits and does not count": { state: "does_not_fit", found: [oldDs, { ...ourDs, digest_type: 1, ignored: true }], ttl: 3600 },
    "no answer": { state: "not_checked", found: [], problem: "failed", technical: "DS record: lookup example.com.: SERVFAIL" },
  };
  for (const [name, ds] of Object.entries(good)) assert.deepEqual(api.parseDnsCheck(withDs(ds)), withDs(ds), name);
  const bad = {
    "an unknown state": { state: "maybe", found: [] },
    "none with one": { state: "none", found: [oldDs] },
    "a misfit that fits": { state: "does_not_fit", found: [ourDs] },
    "a fit that does not": { state: "fits", found: [oldDs] },
    "a fit that does not count": { state: "fits", found: [oldDs, { ...ourDs, ignored: true }] },
    "ignored that is no mark": { state: "does_not_fit", found: [{ ...oldDs, ignored: "yes" }] },
    "a misfit without records": { state: "does_not_fit", found: [] },
    "seventeen": { state: "does_not_fit", found: Array(17).fill(oldDs) },
    "a digest that is none": { state: "does_not_fit", found: [{ ...oldDs, digest: "<b>" }] },
    "a key tag too large": { state: "does_not_fit", found: [{ ...oldDs, key_tag: 65536 }] },
    "a time of none": { state: "none", found: [], ttl: 60 },
    "a time of zero": { state: "does_not_fit", found: [oldDs], ttl: 0 },
    "not checked without why": { state: "not_checked", found: [] },
    "a problem beside an answer": { ...noDs, problem: "failed", technical: "x" },
    "missing beside the name servers": undefined,
  };
  for (const [name, ds] of Object.entries(bad)) assert.equal(api.parseDnsCheck(withDs(ds)), undefined, name);
  assert.equal(api.parseDnsCheck({ ...strip(go.allHere), ds: noDs }), undefined, "without the name servers");
});

test("an answer whose parts do not agree is not read", () => {
  const name = (entry) => ({ ...strip(go.allHere), names: [entry] });
  const sixteen = Array.from({ length: 16 }, (_, i) => `198.51.100.${i + 1}`);
  const bad = {
    "not an object": [],
    "no checked_at": { ...strip(go.allHere), checked_at: undefined },
    "checked_at not UTC": { ...strip(go.allHere), checked_at: "2026-12-11T10:01:00+01:00" },
    "checked_at not a time": { ...strip(go.allHere), checked_at: "2026-13-41T10:01:00Z" },
    "no point_to": { ...strip(go.allHere), point_to: undefined },
    "point_to with a zone": { ...strip(go.allHere), point_to: { type: "AAAA", address: "fe80::1%eth0" } },
    "no names": { ...strip(go.allHere), names: [] },
    "three names": { ...strip(go.allHere), names: [...go.allHere.names, { name: "shop.example.net", state: "no_record", addresses: [] }] },
    "a name twice": { ...strip(go.allHere), names: [go.allHere.names[0], go.allHere.names[0]] },
    "a name that is not a domain": name({ name: "Example.com", state: "points_here", addresses: ["203.0.113.10"] }),
    "an unknown state": name({ name: "example.com", state: "maybe", addresses: [] }),
    "addresses not a list": name({ name: "example.com", state: "no_record" }),
    "an address that is not one": name({ name: "example.com", state: "points_elsewhere", addresses: ["198.51.100.300"] }),
    "an IPv6 address in capitals": name({ name: "example.com", state: "points_elsewhere", addresses: ["2001:DB8::99"] }),
    "an address twice": name({ name: "example.com", state: "points_elsewhere", addresses: ["198.51.100.7", "198.51.100.7"] }),
    "seventeen addresses": name({ name: "example.com", state: "points_elsewhere", addresses: [...sixteen, "198.51.100.17"] }),
    "points_here with another address": name({ name: "example.com", state: "points_here", addresses: ["198.51.100.7"] }),
    "points_here with two": name({ name: "example.com", state: "points_here", addresses: ["198.51.100.7", "203.0.113.10"] }),
    "partly_here with only ours": name({ name: "example.com", state: "partly_here", addresses: ["203.0.113.10"] }),
    "partly_here without ours in a full list": name({ name: "example.com", state: "partly_here", addresses: ["198.51.100.7", "198.51.100.8"] }),
    "points_elsewhere with ours": name({ name: "example.com", state: "points_elsewhere", addresses: ["203.0.113.10", "198.51.100.7"] }),
    "points_elsewhere with none": name({ name: "example.com", state: "points_elsewhere", addresses: [] }),
    "no_record with an address": name({ name: "example.com", state: "no_record", addresses: ["198.51.100.7"] }),
    "a problem without not_checked": name({ name: "example.com", state: "no_record", addresses: [], problem: "timeout" }),
    "technical without not_checked": name({ name: "example.com", state: "no_record", addresses: [], technical: "x" }),
    "not_checked without a problem": name({ name: "example.com", state: "not_checked", addresses: [], technical: "x" }),
    "not_checked with another problem": name({ name: "example.com", state: "not_checked", addresses: [], problem: "nxdomain", technical: "x" }),
    "not_checked without technical": name({ name: "example.com", state: "not_checked", addresses: [], problem: "failed" }),
  };
  for (const [why, answer] of Object.entries(bad)) assert.equal(api.parseDnsCheck(answer), undefined, why);
  // The server decides on all of a name's addresses and lists the first 16,
  // so this server's address can be past the end of a full list.
  const full = name({ name: "example.com", state: "partly_here", addresses: sixteen });
  assert.deepEqual(api.parseDnsCheck(full)?.names[0].addresses, sixteen);
  // Technical text is kept short and on one line.
  const odd = api.parseDnsCheck(name({ name: "example.com", state: "not_checked", addresses: [], problem: "failed", technical: `A record:\u0007lookup\n${"x".repeat(2000)}` }));
  assert.match(odd.names[0].technical, /^A record: lookup x+$/);
  assert.equal(odd.names[0].technical.length, 600);
});

// A stand-in for fetch: the request it was given, and one answer.
function server(status, body, headers = {}) {
  const calls = [];
  globalThis.fetch = async (url, init) => {
    calls.push({ url, init });
    return new Response(body === undefined ? "" : JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });
  };
  return calls;
}

test("a check asks for the website by its id only, and reads the answer", async () => {
  const calls = server(200, go.oneElsewhere);
  assert.deepEqual(await api.checkDns(id), strip(go.oneElsewhere));
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, `/api/v1/websites/sites/${id}/dns-check`);
  assert.equal(calls[0].init.method, "GET");
  assert.equal(calls[0].init.credentials, "same-origin");
  assert.equal(calls[0].init.cache, "no-store");
  assert.equal(calls[0].init.body, undefined);
});

test("a website id that is not one is not sent", async () => {
  const calls = server(200, go.allHere);
  await assert.rejects(api.checkDns("../../session"), (e) => e.status === 404 && /nothing was sent/.test(e.technical));
  assert.equal(calls.length, 0);
});

test("too soon: the server's words, and how long to wait from Retry-After", async () => {
  server(429, go.tooSoon, { "Retry-After": "3" });
  await assert.rejects(api.checkDns(id), (e) => {
    assert.ok(e instanceof api.DnsCheckApiError);
    assert.equal(e.message, "The domain was not checked.");
    assert.equal(e.status, 429);
    assert.equal(e.why, go.tooSoon.detail);
    assert.equal(e.next, "Wait 3 seconds, then check again.");
    // The same step for a customer: no host to ask.
    assert.equal(e.customerNext, undefined);
    assert.equal(e.retryAfter, 3);
    assert.equal(e.technical, `GET /api/v1/websites/sites/${id}/dns-check returned HTTP 429 (Too Many Requests); Retry-After 3`);
    return true;
  });
  server(429, go.tooSoon, { "Retry-After": "1" });
  await assert.rejects(api.checkDns(id), (e) => e.next === "Wait 1 second, then check again.");
  server(429, go.tooSoon);
  await assert.rejects(api.checkDns(id), (e) => e.next === "Wait a few seconds, then check again." && e.retryAfter === undefined && /Retry-After not sent/.test(e.technical));
  assert.equal(api.retryAfterSeconds("Wed, 21 Oct 2026 07:28:00 GMT"), undefined);
  assert.equal(api.retryAfterSeconds("0"), 1);
  assert.equal(api.retryAfterSeconds(" 9 "), 9);
});

test("no public address, or another website: what happened, and the server's own words under Technical details", async () => {
  server(409, go.noAddress);
  await assert.rejects(api.checkDns(id), (e) => {
    assert.equal(e.why, go.noAddress.detail);
    assert.equal(e.next, "Reload the page to see the website as it is now.");
    assert.equal(e.customerNext, undefined);
    assert.match(e.technical, /returned HTTP 409 \(Conflict\); the panel's --dns-ip is not an address visitors can reach/);
    return true;
  });
  server(404, go.notFound);
  await assert.rejects(api.checkDns(id), (e) => e.status === 404 && e.why === go.notFound.detail && e.next === "Go back to Websites and choose it again. If it is not listed, it was removed.");
});

test("the server or the network failing: the admin's step names the server, the customer's does not", async () => {
  server(503, { title: "Service Unavailable", status: 503 });
  await assert.rejects(api.checkDns(id), (e) => e.why === "A part of the server that this needs is not available right now." && /Sifruno services/.test(e.next) && e.customerNext === "Try again in a minute.");
  server(500, undefined);
  await assert.rejects(api.checkDns(id), (e) => e.why === "The server answered with an error (HTTP 500)." && e.customerNext === "Try again.");
  server(401, { title: "Unauthorized", status: 401 });
  await assert.rejects(api.checkDns(id), (e) => e.why === "Your sign-in has ended." && e.next === "Sign in again, then check again.");
  globalThis.fetch = async () => { throw new TypeError("Failed to fetch"); };
  await assert.rejects(api.checkDns(id), (e) => e.status === 0 && e.why === "The panel could not reach its server." && e.customerNext === "Check that this computer is online, then try again." && /network error$/.test(e.technical));
  globalThis.fetch = (url, init) => new Promise((_, reject) => init.signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError"))));
  await assert.rejects(api.checkDns(id, { timeoutMs: 20 }), (e) => /^The server did not answer within \d+ seconds\.$/.test(e.why) && /: no answer within \d+ s$/.test(e.technical) && e.customerNext === "Try again.");
  const cancel = new AbortController();
  const pending = api.checkDns(id, { signal: cancel.signal });
  cancel.abort();
  await assert.rejects(pending, (e) => e.why === "The check was cancelled." && /cancelled$/.test(e.technical));
});

test("an answer not in the expected form says so", async () => {
  server(200, { ...go.allHere, names: [{ name: "example.com", state: "points_here", addresses: ["198.51.100.7"] }] });
  await assert.rejects(api.checkDns(id), (e) => e.why === "The server's answer was not in the form the panel expects." && e.customerNext === "Reload the page." && /did not match the dns-check contract/.test(e.technical));
});

test("the panel and the Go handler agree on the answer", () => {
  const source = readFileSync(new URL("../../../internal/api/dns_check.go", import.meta.url), "utf8");
  assert.match(source, /`json:"checked_at"/);
  assert.match(source, /`json:"point_to"/);
  assert.match(source, /`json:"names"/);
  assert.match(source, /`json:"name_servers,omitempty"/);
  assert.match(source, /`json:"ds,omitempty"/);
  const ds = readFileSync(new URL("../../../internal/api/dns_ds.go", import.meta.url), "utf8");
  assert.match(ds, /`json:"state" enum:"none,fits,does_not_fit,not_checked"/);
  for (const key of ["found", "ttl,omitempty", "key_tag", "algorithm", "digest_type", "digest", "fits", "ignored,omitempty"]) assert.ok(ds.includes(`json:"${key}"`), key);
  for (const key of ["expected", "found"]) assert.match(source, new RegExp(`\\[\\]string +\`json:"${key}"`));
  assert.match(source, /Addresses \[\]WebsiteDNSName `json:"addresses"/);
  assert.equal([...source.matchAll(/`json:"state" enum:"points_here,partly_here,points_elsewhere,no_record,not_checked"/g)].length, 2);
  assert.match(source, /`json:"state" enum:"points_here,partly_here,points_elsewhere,no_record,not_checked"/);
  assert.match(source, /`json:"addresses"/);
  assert.match(source, /`json:"problem,omitempty" enum:"timeout,failed"/);
  assert.match(source, /`json:"technical,omitempty"/);
  assert.match(source, new RegExp(`const dnsCheckAddresses = ${api.maxAddresses}\\n`));
  assert.match(source, /Path: "\/api\/v1\/websites\/sites\/\{account_id\}\/dns-check"/);
  // The server stops looking after a few seconds; the panel waits longer.
  const limit = Number(/dnsCheckLimit = (\d+) \* time\.Second/.exec(source)?.[1]);
  assert.ok(limit > 0 && limit * 1000 < api.checkTimeoutMs, String(limit));
  // The names it looks up are the card's (recordNames in dns-help.ts).
  assert.match(source, /www := "www\." \+ site\.Domain\n\tif !strings\.HasPrefix\(site\.Domain, "www\."\) && slices\.ContainsFunc\(site\.Aliases, func\(d WebsiteDomain\) bool \{ return d\.Name == www \}\)/);
});

test("the second name server's name is compared with that server's address, and worded so", async () => {
  const there = { name: "ns2.host.test", state: "points_elsewhere", addresses: ["203.0.113.10"], point_to: "198.51.100.20" };
  const { nameServersResult } = await import(dnsURL);
  const { parseCheckedName } = api;
  const name = parseCheckedName(there, "203.0.113.10");
  assert.equal(name.second, "198.51.100.20");
  const servers = { state: "points_here", expected: [there.name], found: [there.name], addresses: [name] };
  const [astray] = nameServersResult(servers, "host.test", { type: "A", address: "203.0.113.10" }, true).astray;
  assert.match(astray.what.map((part) => typeof part === "string" ? part : part.name).join(""), /not to the second name server\.$/);
  assert.match(astray.next, /198\.51\.100\.20/);
  assert.equal(parseCheckedName({ ...there, state: "points_here" }, "203.0.113.10"), undefined);
  assert.ok(parseCheckedName({ ...there, state: "points_here", addresses: ["198.51.100.20"] }, "203.0.113.10"));
});
