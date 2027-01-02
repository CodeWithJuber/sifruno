// Security, Firewall and sign-in blocking: words, address checks, the
// answer's check and the requests, with synthetic answers; no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const source = readFileSync(new URL("./security-api.ts", import.meta.url), "utf8");
const api = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`);
const routes = JSON.parse(readFileSync(new URL("./customer-routes.json", import.meta.url), "utf8"));

const report = (change = {}) => ({
  $schema: "http://127.0.0.1/SecurityReport.json",
  firewall: { installed: true, running: true, zone: "public", services: ["http", "https", "ssh"], ports: ["8443/tcp"], zones: [{ name: "public", default: true, services: ["http", "https", "ssh"], ports: ["8443/tcp"] }, { name: "internal", default: false, services: ["ssh"], ports: [] }] },
  blocking: { installed: true, running: true, on: true, jails: ["sifruno-sshd", "sifruno-panel"], services: ["ssh", "panel"], max_retry: 5, find_time_minutes: 10, ban_time_minutes: 60 },
  blocked: [{ address: "198.51.100.7", service: "ssh", jail: "sifruno-sshd", since: "2027-01-01T10:00:00Z", until: "2027-01-01T11:00:00Z" }], blocked_total: 1,
  never_block: ["203.0.113.0/24"], server_addresses: ["192.0.2.1"], ssh_ports: [22], opens: ["http", "https", "8443/tcp", "22/tcp"],
  install: { state: "installed", started_at: "2027-01-01T09:00:00Z", ended_at: "2027-01-01T09:02:00Z" },
  your_address: "203.0.113.5", your_address_safe: true, ...change,
});
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

async function withFetch(answer, work) {
  const original = globalThis.fetch;
  const calls = [];
  globalThis.fetch = async (url, init) => { calls.push({ url, method: init.method, csrf: init.headers["X-CSRF-Token"], body: init.body }); return answer(url, init); };
  try { await work(); } finally { globalThis.fetch = original; }
  return calls;
}

test("every route is an admin's only", () => {
  assert.equal(routes[api.securityRoute], "adminOnly");
  for (const route of Object.values(api.changeRoutes)) assert.equal(routes[route], "adminOnly", route);
});

test("the server's answer is read strictly", () => {
  const r = api.parseSecurity(report());
  assert.equal(r.blocked[0].service, "ssh");
  assert.equal(r.firewall.zone, "public");
  assert.deepEqual(r.firewall.zones.map((z) => [z.name, z.default, z.ports.length]), [["public", true, 1], ["internal", false, 0]]);
  assert.match(api.technicalDetails(r), /zones in use public \(default\), internal/);
  assert.match(api.firewallWarning(r), /in every zone/);
  assert.equal(api.parseSecurity(report({ install: { state: "" } })).install.state, "");
  for (const wrong of [null, [], {}, report({ blocked: {} }), report({ blocked: [{ address: "x", service: "email", jail: "j", since: "2027-01-01T10:00:00Z", until: "2027-01-01T10:00:00Z" }] }),
    report({ install: { state: "done" } }), report({ ssh_ports: [0] }), report({ ssh_ports: ["22"] }), report({ blocking: { ...report().blocking, services: ["email"] } }),
    report({ your_address_safe: "yes" }), report({ blocked_total: 0 }), report({ blocked_total: undefined }), report({ blocked_total: 1.5 }), report({ never_block: [1] }), report({ firewall: { ...report().firewall, zones: undefined } }),
    report({ firewall: { ...report().firewall, zones: [{ name: "public", default: "yes", services: [], ports: [] }] } })]) {
    assert.equal(api.parseSecurity(wrong), undefined, JSON.stringify(wrong)?.slice(0, 80));
  }
});

test("addresses are IPv4 only, as the server reads them", () => {
  for (const [input, want] of [["192.0.2.7", "192.0.2.7"], [" 198.51.100.0/24 ", "198.51.100.0/24"], ["203.0.113.9/32", "203.0.113.9"], ["10.0.0.0/8", "10.0.0.0/8"]]) {
    assert.equal(api.parseAddress(input), want, input);
  }
  for (const input of ["", "2001:db8::1", "192.0.2.1/24", "0.0.0.0", "10.0.0.0/7", "192.0.2", "192.0.2.256", "01.2.3.4", "example.com", "192.0.2.7/33", "192.0.2.7/08"]) {
    assert.equal(api.parseAddress(input), undefined, input);
  }
  assert.match(api.addressProblem("2001:db8::1"), /IPv6/);
  assert.match(api.addressProblem("192.0.2.1/24"), /first address/);
  assert.match(api.addressProblem(""), /Type an address/);
});

test("the words say what is on, what is covered and what the firewall lets in", () => {
  const r = api.parseSecurity(report());
  assert.equal(api.firewallWords(r.firewall).title, "On");
  assert.match(api.firewallWords({ ...r.firewall, running: false }).title, /^Off/);
  assert.equal(api.blockingWords(r).title, "On");
  assert.equal(api.blockingWords({ ...r, blocking: { ...r.blocking, running: false } }).tone, "warn");
  assert.equal(api.blockingWords({ ...r, blocking: { ...r.blocking, on: false } }).title, "Off");
  assert.equal(api.rulesWords(r.blocking), "5 failed sign-ins within 10 minutes block the address for 1 hour. An address that comes back is blocked for longer each time, up to a week.");
  assert.equal(api.coversWords(r.blocking), "SSH and SFTP and Panel sign-in, from IPv4 addresses. Email sign-ins and IPv6 addresses are not covered yet.");
  assert.equal(api.openName("22/tcp", [22]), "SSH (port 22)");
  assert.equal(api.openName("2222/tcp", [2222]), "SSH (port 2222)");
  assert.equal(api.openName("8443/tcp", [22]), "The panel (port 8443)");
  assert.equal(api.openName("9999/tcp", [22]), "Port 9999 (TCP)");
  assert.deepEqual(api.openNames(["ssh", "http", "22/tcp", "2222/tcp"], [22, 2222]), ["SSH (port 22)", "Websites (HTTP, port 80)", "SSH (port 2222)"]);
  assert.match(api.firewallWarning(r), /SSH on port 22 is always let in first/);
  assert.match(api.firewallWarning({ ...r, ssh_ports: [] }), /will not turn the firewall on/);
  assert.match(api.technicalDetails(r), /jails sifruno-sshd, sifruno-panel/);
  for (const words of [...Object.values(api.whatFailed), ...Object.values(api.installWords).filter(Boolean)]) {
    assert.match(words, /^[A-Zf]/, words);
    assert.doesNotMatch(words, /broker/i, words);
  }
});

test("over loopback the page asks the admin to add their own address", () => {
  for (const a of ["127.0.0.1", "127.8.9.10", "::1"]) assert.equal(api.isLoopback(a), true, a);
  for (const a of ["203.0.113.5", "1127.0.0.1", "::ffff:127.0.0.1", ""]) assert.equal(api.isLoopback(a), false, a);
  assert.equal(api.blockedMoreWords(report()), "");
  assert.equal(api.blockedMoreWords(report({ blocked_total: 1200 })), "1200 addresses are blocked. These are the 1 whose block ends soonest. To let in an address that is not shown, add it under Never blocked: that unblocks it too.");
  assert.equal(api.parseSecurity(report({ blocked_total: 250000 }))?.blocked_total, 250000);
  assert.match(api.yourAddressWords(report({ your_address: "127.0.0.1", your_address_safe: true })), /cannot tell the address you connect from.*Add the address you connect to SSH from/);
  assert.match(api.yourAddressWords(report({ your_address: "", your_address_safe: false })), /could not tell.*Add the address/);
  assert.equal(api.yourAddressWords(report({ your_address: "203.0.113.5", your_address_safe: true })), "which is never blocked.");
  const off = { ...report().blocking, on: false };
  assert.match(api.yourAddressWords(report({ your_address: "198.51.100.9", your_address_safe: false, blocking: off })), /adds it to the list/);
  assert.match(api.yourAddressWords(report({ your_address: "127.0.0.1", your_address_safe: true, blocking: off })), /to the list below before you turn sign-in blocking on\.$/);
  // On already: nothing to turn on any more.
  assert.equal(api.yourAddressWords(report({ your_address: "198.51.100.9", your_address_safe: false })), "Add it to the list below, so that it is never blocked.");
  assert.match(api.yourAddressWords(report({ your_address: "127.0.0.1", your_address_safe: true })), /connect to SSH from to the list below\.$/);
});

test("the requests send only their own fields, with the CSRF header", async () => {
  const calls = await withFetch(() => json(report()), async () => {
    await api.getSecurity();
    await api.installSecurity("csrf");
    await api.setSigninBlocking(true, "csrf");
    await api.unblockAddress("198.51.100.7", "ssh", "csrf");
    await api.setNeverBlock(["203.0.113.0/24"], "csrf");
    await api.startFirewall("csrf");
  });
  assert.deepEqual(calls.map((c) => `${c.method} ${c.url} ${c.body ?? ""}`), [
    "GET /api/v1/security ",
    "POST /api/v1/security/install {}",
    'POST /api/v1/security/signin-blocking {"on":true}',
    'POST /api/v1/security/unblock {"address":"198.51.100.7","service":"ssh"}',
    'POST /api/v1/security/never-block {"addresses":["203.0.113.0/24"]}',
    "POST /api/v1/security/firewall/start {}",
  ]);
  assert.ok(calls.slice(1).every((c) => c.csrf === "csrf"));
  await assert.rejects(api.startFirewall(""), (e) => e.status === 401);
});

test("a refusal keeps the server's words and its code", async () => {
  const detail = "The panel could not read which port SSH uses from /etc/ssh/sshd_config, so nothing was changed: turning the firewall on could lock you out of SSH. Check that the file and the files it includes are there and readable by root, then try again.";
  await withFetch(() => json({ status: 409, detail, error: "ssh_port_unknown" }, 409), async () => {
    await assert.rejects(api.startFirewall("csrf"), (e) => e.message === "The firewall was not turned on." && e.why === detail && e.code === "ssh_port_unknown" && e.technical.includes("HTTP 409"));
  });
  await withFetch(() => json({ status: 422, detail: "x", errors: [{ message: "start: Job for fail2ban.service failed" }] }, 422), async () => {
    await assert.rejects(api.setSigninBlocking(true, "csrf"), (e) => e.technical.includes("Job for fail2ban.service failed"));
  });
  await withFetch(() => json({ nope: true }), async () => {
    await assert.rejects(api.getSecurity(), (e) => /not in the form/.test(e.why));
  });
});
