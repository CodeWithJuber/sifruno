// The Mail health client and its words (mail-health-api.ts, mail-health.ts):
// the answer is read strictly in every state, every refusal says what
// happened, why and what to do, and every line of every check has its words
// by who reads it and where the domain's DNS is. The answers below are the Go
// handler's own (internal/api/website_mail_health.go, from its tests' fake
// DNS), so a change on either side shows here. No browser, no server, no DNS.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const hostURL = moduleURL(read("./your-host.ts"));
const dnsURL = moduleURL(read("./dns-help.ts").replace('"./your-host"', JSON.stringify(hostURL)));
const checkURL = moduleURL(read("./dns-check-api.ts").replace('"./dns-help"', JSON.stringify(dnsURL)));
const api = await import(moduleURL(read("./mail-health-api.ts").replace('"./dns-check-api"', JSON.stringify(checkURL))));
const words = await import(moduleURL(read("./mail-health.ts").replace('"./your-host"', JSON.stringify(hostURL))));

const id = "acc00000000000000000000000000001";
const schema = { $schema: "http://127.0.0.1:8080/WebsiteMailHealth.json" };

// The handler's answers.
const go = {
  ok: {"checked_at": "2026-12-11T10:00:00Z", "domain": "example.com", "mail_host": "mail.host.test", "address": "203.0.113.10", "verdict": "ok", "to_fix": 0, "zone": "hosted", "name_server": "ns1.dns.test", "checks": [{"check": "mx", "state": "ok", "name": "example.com", "source": "name_server", "found": ["10 mail.host.test"]}, {"check": "spf", "state": "ok", "name": "example.com", "source": "name_server", "found": ["v=spf1 mx -all"]}, {"check": "dkim", "state": "ok", "name": "sel._domainkey.example.com", "source": "name_server", "found": ["v=DKIM1; k=ed25519; h=sha256; p=abc"]}, {"check": "dmarc", "state": "ok", "name": "_dmarc.example.com", "source": "name_server", "found": ["v=DMARC1; p=quarantine"]}, {"check": "ptr", "state": "ok", "name": "10.113.0.203.in-addr.arpa", "source": "resolver", "found": ["mail.host.test"]}]},
  spam: {"checked_at": "2026-12-11T10:00:00Z", "domain": "example.com", "mail_host": "mail.host.test", "address": "203.0.113.10", "verdict": "spam", "to_fix": 2, "zone": "hosted", "name_server": "ns1.dns.test", "fallback": "TXT record: lookup example.com. on 198.51.100.53:53: i/o timeout", "checks": [{"check": "mx", "state": "ok", "name": "example.com", "source": "name_server", "found": ["10 mail.host.test"]}, {"check": "spf", "state": "fix", "problem": "not_allowed", "name": "example.com", "source": "name_server", "found": ["v=spf1 ip4:198.51.100.0/24 -all"], "records": [{"name": "@", "type": "TXT", "value": "v=spf1 ip4:198.51.100.0/24 mx -all"}]}, {"check": "dkim", "state": "ok", "name": "sel._domainkey.example.com", "source": "resolver", "found": ["v=DKIM1; k=ed25519; h=sha256; p=abc"]}, {"check": "dmarc", "state": "fix", "problem": "missing", "name": "_dmarc.example.com", "source": "name_server", "found": [], "records": [{"name": "_dmarc", "type": "TXT", "value": "v=DMARC1; p=quarantine"}]}, {"check": "ptr", "state": "ok", "name": "10.113.0.203.in-addr.arpa", "source": "resolver", "found": ["mail.host.test"]}]},
  refused: {"checked_at": "2026-12-11T10:00:00Z", "domain": "example.com", "mail_host": "mail.host.test", "address": "203.0.113.10", "verdict": "refused", "to_fix": 2, "zone": "hosted", "name_server": "ns1.dns.test", "checks": [{"check": "mx", "state": "ok", "name": "example.com", "source": "name_server", "found": ["10 mail.host.test"]}, {"check": "spf", "state": "fix", "problem": "several", "name": "example.com", "source": "name_server", "found": ["v=spf1 mx -all", "v=spf1 -all"]}, {"check": "dkim", "state": "ok", "name": "sel._domainkey.example.com", "source": "name_server", "found": ["v=DKIM1; k=ed25519; h=sha256; p=abc"]}, {"check": "dmarc", "state": "ok", "name": "_dmarc.example.com", "source": "name_server", "found": ["v=DMARC1; p=quarantine"]}, {"check": "ptr", "state": "fix", "problem": "missing", "name": "10.113.0.203.in-addr.arpa", "source": "resolver", "found": [], "records": [{"name": "10.113.0.203.in-addr.arpa", "type": "PTR", "value": "mail.host.test"}]}]},
  unknown: {"checked_at": "2026-12-11T10:00:00Z", "domain": "example.com", "mail_host": "mail.host.test", "verdict": "unknown", "to_fix": 0, "zone": "hosted", "name_server": "ns1.dns.test", "fallback": "MX record: lookup example.com.: i/o timeout", "checks": [{"check": "mx", "state": "not_checked", "problem": "timeout", "name": "example.com", "source": "resolver", "found": [], "technical": "MX record: lookup example.com.: i/o timeout"}, {"check": "spf", "state": "not_checked", "problem": "timeout", "name": "example.com", "source": "name_server", "found": ["v=spf1 mx -all"], "technical": "While following the SPF record: lookup example.com.: i/o timeout"}, {"check": "dkim", "state": "ok", "name": "sel._domainkey.example.com", "source": "name_server", "found": ["v=DKIM1; k=ed25519; h=sha256; p=abc"]}, {"check": "dmarc", "state": "ok", "note": "policy_none", "name": "_dmarc.example.com", "source": "name_server", "found": ["v=DMARC1; p=none"]}, {"check": "ptr", "state": "not_checked", "problem": "no_address", "name": "", "found": []}]},
};
const answer = (name) => ({ ...schema, ...structuredClone(go[name]) });
// The parsed form: records is always a list.
const parsed = (name) => ({ ...go[name], checks: go[name].checks.map((c) => ({ ...c, records: c.records ?? [] })) });
const check = (name, kind) => api.parseMailHealth(answer(name)).checks.find((c) => c.check === kind);

test("every verdict the server sends is read as it is", () => {
  for (const name of Object.keys(go)) assert.deepEqual(api.parseMailHealth(answer(name)), parsed(name), name);
});

test("an answer whose parts do not agree is not read", () => {
  const bad = [
    (h) => { h.verdict = "unknown"; },
    (h) => { h.to_fix = 1; },
    (h) => { h.checks.reverse(); },
    (h) => { h.checks.pop(); },
    (h) => { h.checks[0].state = "fix"; },
    (h) => { h.checks[0].problem = "several"; h.checks[0].state = "fix"; h.verdict = "spam"; h.to_fix = 1; },
    (h) => { h.checks[1].records = [{ name: "@", type: "MX", value: "10 mail.host.test" }]; },
    (h) => { h.checks[3].note = "other_name"; },
    (h) => { h.checks[4].state = "not_checked"; h.checks[4].problem = "pending"; },
    (h) => { h.checks[2].found = Array(17).fill("v=DKIM1"); },
    (h) => { h.checks[2].source = "cache"; },
    (h) => { h.domain = "Example.com"; },
    (h) => { h.address = "2001:db8::10"; },
    (h) => { delete h.address; },
    (h) => { h.zone = "nowhere"; },
    (h) => { h.checked_at = "yesterday"; },
  ];
  for (const [index, change] of bad.entries()) {
    const h = answer("ok");
    change(h);
    assert.equal(api.parseMailHealth(h), undefined, String(index));
  }
  // A record to add only with something to fix.
  const spam = answer("spam");
  spam.checks[3].records[0].type = "PTR";
  assert.equal(api.parseMailHealth(spam), undefined);
  // Without this server's address there is no address in the answer.
  const unknown = answer("unknown");
  unknown.address = "203.0.113.10";
  assert.equal(api.parseMailHealth(unknown), undefined);
  // What the resolver said is cleaned of control characters and cut short.
  const odd = answer("unknown");
  odd.checks[0].technical = `MX record:\u0007 ${"x".repeat(2000)}`;
  const technical = api.parseMailHealth(odd).checks[0].technical;
  assert.match(technical, /^MX record: +x+$/);
  assert.equal(technical.length, 900);
});

test("the verdict is the server's rule: a wrong reverse name, or neither SPF nor DKIM, is refused", () => {
  const states = (spf, dkim, ptr, rest = "ok") => ["mx", "spf", "dkim", "dmarc", "ptr"].map((check) => ({ check, state: { spf, dkim, ptr }[check] ?? rest }));
  assert.equal(api.verdictOf(states("ok", "ok", "ok")), "ok");
  assert.equal(api.verdictOf(states("fix", "ok", "ok")), "spam");
  assert.equal(api.verdictOf(states("fix", "fix", "ok")), "refused");
  assert.equal(api.verdictOf(states("ok", "ok", "fix")), "refused");
  assert.equal(api.verdictOf(states("ok", "ok", "not_checked")), "unknown");
  assert.equal(api.verdictOf(states("ok", "ok", "not_checked", "fix")), "spam");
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
  const calls = server(200, answer("spam"));
  assert.deepEqual(await api.checkMailHealth(id), parsed("spam"));
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, `/api/v1/websites/sites/${id}/email/health`);
  assert.equal(calls[0].init.method, "GET");
  assert.equal(calls[0].init.credentials, "same-origin");
  assert.equal(calls[0].init.cache, "no-store");
  assert.equal(calls[0].init.body, undefined);
  const none = server(200, answer("ok"));
  await assert.rejects(api.checkMailHealth("../../session"), (e) => e.status === 404 && /nothing was sent/.test(e.technical));
  assert.equal(none.length, 0);
});

test("too soon: the server's words, and how long to wait from Retry-After", async () => {
  const tooSoon = { title: "Too Many Requests", status: 429, detail: "This website's mail was checked a moment ago. Wait a few seconds, then check again." };
  server(429, tooSoon, { "Retry-After": "4" });
  await assert.rejects(api.checkMailHealth(id), (e) => {
    assert.ok(e instanceof api.MailHealthApiError);
    assert.equal(e.message, "The mail was not checked.");
    assert.equal(e.why, "This website's mail was checked a moment ago.");
    assert.equal(e.next, "Wait 4 seconds, then check again.");
    assert.equal(e.retryAfter, 4);
    assert.equal(e.customerNext, undefined);
    assert.equal(e.technical, `GET /api/v1/websites/sites/${id}/email/health returned HTTP 429 (Too Many Requests); Retry-After 4`);
    return true;
  });
  const stillOn = { title: "Too Many Requests", status: 429, detail: "A check of this website's mail is still running. Wait for its answer, then check again if you need to." };
  server(429, stillOn);
  await assert.rejects(api.checkMailHealth(id), (e) => e.why === stillOn.detail && e.next === "" && e.retryAfter === undefined);
});

test("email off, another website, the server or the network failing: what happened and what to do", async () => {
  const off = { title: "Conflict", status: 409, detail: "Email is not on for this website, so there is no mail to check. Reload the page to see it as it is now." };
  server(409, off);
  await assert.rejects(api.checkMailHealth(id), (e) => e.why === off.detail && e.next === "");
  server(404, { title: "Not Found", status: 404, detail: "That website was not found." });
  await assert.rejects(api.checkMailHealth(id), (e) => e.status === 404 && e.next === "Go back to Websites and choose it again. If it is not listed, it was removed.");
  server(503, { title: "Service Unavailable", status: 503 });
  await assert.rejects(api.checkMailHealth(id), (e) => /Sifruno services/.test(e.next) && e.customerNext === "Try again in a minute.");
  server(500, undefined);
  await assert.rejects(api.checkMailHealth(id), (e) => e.why === "The server answered with an error (HTTP 500)." && e.customerNext === "Try again.");
  globalThis.fetch = async () => { throw new TypeError("Failed to fetch"); };
  await assert.rejects(api.checkMailHealth(id), (e) => e.status === 0 && e.why === "The panel could not reach its server." && /network error$/.test(e.technical));
  globalThis.fetch = (url, init) => new Promise((_, reject) => init.signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError"))));
  await assert.rejects(api.checkMailHealth(id, { timeoutMs: 20 }), (e) => /^The server did not answer within \d+ seconds\.$/.test(e.why));
  server(200, { ...answer("ok"), verdict: "spam" });
  await assert.rejects(api.checkMailHealth(id), (e) => /did not match the mail health contract/.test(e.technical) && e.customerNext === "Reload the page.");
});

const admin = { customer: false, canWrite: true };
const customer = { customer: true, hostName: "HostLelo", canWrite: true };
const plain = (w) => (w ?? []).map((part) => typeof part === "string" ? part : part.name).join("");

test("the verdict and the lines in the order to read them", () => {
  assert.equal(words.verdictWords(go.ok).words, "Mail from this domain should reach inboxes.");
  assert.equal(words.verdictWords(go.spam).words, "Some mail may land in spam: 2 things to fix.");
  assert.equal(words.verdictWords({ verdict: "spam", to_fix: 1 }).words, "Some mail may land in spam: 1 thing to fix.");
  assert.equal(words.verdictWords(go.refused).words, "Mail from this domain is refused by big providers: fix this first.");
  assert.equal(words.verdictWords(go.refused).tone, "danger");
  assert.equal(words.verdictWords(go.unknown).tone, "neutral");
  const { problems, ok } = words.ordered(api.parseMailHealth(answer("unknown")).checks);
  assert.deepEqual(problems.map((c) => c.check), ["mx", "spf", "ptr"]);
  assert.deepEqual(ok.map((c) => c.check), ["dkim", "dmarc"]);
  assert.deepEqual(words.ordered(api.parseMailHealth(answer("refused")).checks).problems.map((c) => c.check), ["spf", "ptr"]);
  for (const kind of api.mailChecks) assert.ok(words.checkWords[kind].title && words.checkWords[kind].technical);
});

test("a record missing from a zone hosted here is written here; elsewhere it is added at the DNS company", () => {
  const health = api.parseMailHealth(answer("spam"));
  const dmarc = health.checks[3];
  assert.deepEqual(words.lineView(dmarc, health, admin), { why: ["The domain has no DMARC record, so providers decide alone what to do with mail that fakes it."], next: ["Write the records above puts it into the domain's zone on this server."], fix: "write" });
  // A customer whose login may write them writes them too.
  assert.equal(words.lineView(dmarc, health, customer).fix, "write");
  // One who may not asks the host, by name.
  assert.deepEqual(words.lineView(dmarc, health, { ...customer, canWrite: false }).next, ["Ask HostLelo (your host) to write the email records for this website."]);
  const elsewhere = { ...health, zone: "elsewhere" };
  assert.deepEqual(words.lineView(dmarc, elsewhere, customer), { why: words.lineView(dmarc, health, customer).why, fix: "add", lead: "Add this record at the company that runs your DNS, then check again:" });
  // An SPF record there is changed, not added beside: two would break both.
  assert.equal(words.lineView(health.checks[1], elsewhere, admin).lead, "Change the SPF record at the company that runs your DNS to this value, then check again:");
  assert.equal(words.lineView(health.checks[1], { ...health, zone: "unread" }, admin).fix, "add");
});

test("every problem of every check says why, and what to do", () => {
  const base = api.parseMailHealth(answer("ok"));
  const line = (kind, state, problem, extra = {}, reader = admin, zone = "hosted") => {
    const c = { ...base.checks.find((x) => x.check === kind), state, problem, ...extra };
    return words.lineView(c, { ...base, zone }, reader);
  };
  const rec = (type) => ({ records: [{ name: "@", type, value: "x" }] });
  const cases = [
    ["mx", "missing", rec("MX"), /no MX record/], ["mx", "elsewhere", rec("MX"), /names another mail server/], ["mx", "partly", rec("MX"), /this server and others/], ["mx", "no_mail", rec("MX"), /takes no mail/],
    ["spf", "missing", rec("TXT"), /no SPF record/], ["spf", "several", {}, /more than one SPF record/], ["spf", "not_allowed", rec("TXT"), /does not let this server send/],
    ["spf", "too_many_lookups", {}, /more than 10 DNS lookups/], ["spf", "broken", {}, /has a mistake/],
    ["dkim", "missing", rec("TXT"), /no DKIM record/], ["dkim", "different", rec("TXT"), /another key/],
    ["dmarc", "missing", rec("TXT"), /no DMARC record/], ["dmarc", "several", {}, /more than one DMARC record/], ["dmarc", "broken", {}, /no valid policy/],
    ["ptr", "missing", { records: [{ name: "10.113.0.203.in-addr.arpa", type: "PTR", value: "mail.host.test" }] }, /has no name\. Big providers refuse/],
    ["ptr", "not_back", { found: ["vps.provider.test"] }, /is called vps\.provider\.test, but that name does not lead back/],
  ];
  for (const [kind, problem, extra, why] of cases) {
    const view = line(kind, "fix", problem, extra);
    assert.match(plain(view.why), why, `${kind} ${problem}`);
    assert.ok(view.next || view.fix === "add", `${kind} ${problem} has a next step`);
    // Nothing in the words is a raw value except the names set apart.
    assert.doesNotMatch(plain(view.why), /undefined/);
  }
  // A problem that no record alone puts right has no button.
  for (const [kind, problem] of [["spf", "several"], ["spf", "too_many_lookups"], ["spf", "broken"], ["dmarc", "several"], ["dmarc", "broken"]]) assert.equal(line(kind, "fix", problem).fix, "none");
  // SPF that is right once MX is: fix MX first.
  assert.match(plain(line("spf", "fix", "not_allowed", { note: "needs_mx" }).next), /Fix where mail comes first/);
  // Could not be checked: why, and when to look again.
  assert.match(plain(line("mx", "not_checked", "timeout").why), /did not answer in time/);
  assert.match(plain(line("dmarc", "not_checked", "failed").why), /answered with an error/);
  assert.match(plain(line("dkim", "not_checked", "pending").next), /few minutes/);
  assert.match(plain(line("ptr", "not_checked", "no_address").next), /install\.sh --public-ip/);
  assert.equal(plain(line("spf", "not_checked", "no_address", {}, customer).next), "Ask HostLelo (your host) to look at this.");
  // OK, with a note.
  assert.match(plain(line("dmarc", "ok", undefined, { note: "policy_none" }).why), /p=none/);
  assert.match(plain(line("ptr", "ok", undefined, { note: "other_name", found: ["vps.provider.test"] }).why), /^The name is vps\.provider\.test, not mail\.host\.test\./);
  assert.deepEqual(line("mx", "ok", undefined), { fix: "none" });
});

test("a wrong reverse name: the customer asks the host, the admin is told what to set where", () => {
  const health = api.parseMailHealth(answer("refused"));
  const ptr = health.checks[4];
  const theirs = words.lineView(ptr, health, customer);
  assert.equal(theirs.fix, "none");
  assert.equal(plain(theirs.next), "Only the company that runs this server can set it. Ask HostLelo (your host) to give the address the name mail.host.test.");
  const ours = words.lineView(ptr, health, admin);
  assert.equal(ours.fix, "address");
  assert.equal(plain(ours.next), "Only the company that runs this server can set it, often as Reverse DNS or PTR in its control panel. Give 203.0.113.10 the name mail.host.test, and make sure that name leads to the address.");
  // The address and the name stand apart, for <bdi>.
  assert.ok(ours.next.some((part) => typeof part === "object" && part.name === "203.0.113.10"));
});

test("technical details: the name looked up, who answered, and what DNS gave", () => {
  const health = api.parseMailHealth(answer("spam"));
  assert.deepEqual(words.technicalLines(health.checks[1], health), ["SPF of example.com", "Asked the domain's name server ns1.dns.test.", "DNS gave: v=spf1 ip4:198.51.100.0/24 -all"]);
  assert.deepEqual(words.technicalLines(health.checks[3], health).slice(-1), ["DNS gave no record."]);
  assert.match(words.technicalLines(health.checks[2], health)[1], /this server's DNS resolver/);
  const unknown = api.parseMailHealth(answer("unknown"));
  assert.deepEqual(words.technicalLines(unknown.checks[0], unknown).slice(-1), ["MX record: lookup example.com.: i/o timeout"]);
  // Without an address nothing was looked up.
  assert.deepEqual(words.technicalLines(unknown.checks[4], unknown), []);
});

test("the panel and the Go handler agree on the answer", () => {
  const source = readFileSync(new URL("../../../internal/api/website_mail_health.go", import.meta.url), "utf8");
  for (const key of ["checked_at", "domain", "mail_host", "address,omitempty", "verdict", "to_fix", "zone", "name_server,omitempty", "fallback,omitempty", "checks", "check", "state", "problem,omitempty", "note,omitempty", "name", "source,omitempty", "found", "records,omitempty", "technical,omitempty", "type", "value"]) assert.ok(source.includes(`json:"${key}"`), key);
  assert.match(source, /`json:"verdict" enum:"ok,spam,refused,unknown"/);
  assert.match(source, /`json:"zone" enum:"hosted,elsewhere,unread"/);
  assert.match(source, /`json:"check" enum:"mx,spf,dkim,dmarc,ptr"/);
  assert.match(source, /`json:"state" enum:"ok,fix,not_checked"/);
  assert.match(source, /`json:"problem,omitempty" enum:"missing,elsewhere,partly,no_mail,several,not_allowed,too_many_lookups,broken,different,pending,not_back,no_address,timeout,failed"/);
  assert.match(source, /`json:"note,omitempty" enum:"policy_none,needs_mx,other_name"/);
  assert.match(source, new RegExp(`mailFoundMost = ${api.maxFound}\\n`));
  assert.match(source, /Path: emailRoute \+ "\/health"/);
  // The server stops looking after a few seconds; the panel waits longer.
  const check = readFileSync(new URL("../../../internal/api/dns_check.go", import.meta.url), "utf8");
  const limit = Number(/dnsCheckLimit = (\d+) \* time\.Second/.exec(check)?.[1]);
  assert.ok(limit > 0 && limit * 1000 < api.healthTimeoutMs, String(limit));
});
