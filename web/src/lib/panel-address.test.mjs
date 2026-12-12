// Settings, Panel address: the server's answer read strictly, where the
// panel answers, the certificate it serves in words (Let's Encrypt in place,
// pending or ended; the admin's own file; the self-signed one and why),
// how to change the names, the technical details, and the request, with
// synthetic answers; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const pa = await import(`data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(read("./panel-address.ts"), { mode: "transform" })).toString("base64")}`);
const table = JSON.parse(read("./customer-routes.json"));

const fp = (b) => Array.from({ length: 32 }, () => b).join(":");
const selfFP = fp("AA");
const leFP = fp("BB");
const day = (iso) => iso.slice(0, 10);
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

const loopbackOnly = (over = {}) => ({ $schema: "http://127.0.0.1:8080/PanelAddressReport.json", loopback: "http://127.0.0.1:8080", release: "v0.2.0", https: null, ...over });
const https = (over = {}) => ({
  listen: "0.0.0.0:8443",
  names: ["panel.example.com", "www.panel.example.com", "203.0.113.9"],
  addresses: ["https://panel.example.com:8443", "https://www.panel.example.com:8443", "https://203.0.113.9:8443"],
  serves: "self_signed",
  certificate: { kind: "self_signed", not_after: "2028-01-13T10:00:00Z", renew_from: "2027-12-14T10:00:00Z", fingerprint_sha256: selfFP },
  lets_encrypt: null,
  ...over,
});
const report = (h = {}, over = {}) => ({ loopback: "http://127.0.0.1:8080", release: "v0.2.0", https: https(h), ...over });
const le = (over = {}) => ({ state: "pending", names: ["panel.example.com", "www.panel.example.com"], covered: [], last_failure: null, ...over });
const inPlace = (over = {}) => le({ state: "in_place", covered: ["panel.example.com"], not_after: "2027-03-12T08:00:00Z", renew_from: "2027-02-10T08:00:00Z", fingerprint_sha256: leFP, ...over });
// Saved before the installer renamed the panel (internal/api: other_names).
const otherNames = (over = {}) => le({ state: "other_names", covered: ["old.example.com", "www.panel.example.com"], not_after: "2027-03-02T06:00:00Z", fingerprint_sha256: leFP, ...over });
const ago = (days) => new Date(now.getTime() - days * 24 * 60 * 60 * 1000).toISOString();
const ahead = (days) => new Date(now.getTime() + days * 24 * 60 * 60 * 1000).toISOString();
// Every word a view shows, for checks that look at all of them.
const allWords = (v) => [v.title, v.status, ...v.lines, ...v.problems.flatMap((p) => [p.what, p.why, p.next]), ...(v.whyNot ? [v.whyNot.why, v.whyNot.next] : [])].join("\n");
const now = new Date("2026-12-12T09:00:00Z");

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("the route the section reads is admin only in the server's table", () => {
  assert.equal(pa.readRoute, "GET /api/v1/settings/panel-address");
  assert.equal(table[pa.readRoute], "adminOnly");
  assert.equal(pa.panelAddressURL, "/api/v1/settings/panel-address");
});

test("the server's answer is read strictly", () => {
  assert.deepEqual(pa.parsePanelAddress(loopbackOnly()), { loopback: "http://127.0.0.1:8080", release: "v0.2.0", https: null });
  const self = pa.parsePanelAddress(report({ why_not_lets_encrypt: "no_public_name" }));
  assert.equal(self.https.why_not_lets_encrypt, "no_public_name");
  assert.equal(self.https.certificate.renew_from, "2027-12-14T10:00:00Z");
  const placed = pa.parsePanelAddress(report({ serves: "lets_encrypt", lets_encrypt: inPlace() }));
  assert.equal(placed.https.lets_encrypt.state, "in_place");
  const failed = pa.parsePanelAddress(report({ lets_encrypt: le({ last_failure: { at: "2026-12-12T08:03:00Z", reason: "dns" } }) }));
  assert.deepEqual(failed.https.lets_encrypt.last_failure, { at: "2026-12-12T08:03:00Z", reason: "dns" });
  const own = pa.parsePanelAddress(report({ serves: "operator", certificate: { kind: "operator", not_after: "2027-03-01T00:00:00Z", fingerprint_sha256: selfFP } }));
  assert.equal(own.https.serves, "operator");
  const renamed = pa.parsePanelAddress(report({ lets_encrypt: otherNames() }));
  assert.equal(renamed.https.lets_encrypt.state, "other_names");
  assert.deepEqual(renamed.https.lets_encrypt.covered, ["old.example.com", "www.panel.example.com"]);
  assert.equal(renamed.https.lets_encrypt.renew_from, undefined);
  assert.equal(pa.parsePanelAddress(loopbackOnly({ release: "" })).release, "");

  const bad = [
    (v) => { v.extra = 1; }, (v) => { delete v.https; }, (v) => { v.loopback = "ftp://127.0.0.1"; }, (v) => { v.release = "latest; rm -rf /"; },
    (v) => { v.https.names.push("bad name"); }, (v) => { v.https.addresses[0] = "javascript:alert(1)"; }, (v) => { v.https.addresses = [1]; },
    (v) => { v.https.serves = "maybe"; }, (v) => { v.https.certificate.kind = "letsencrypt"; }, (v) => { v.https.certificate.not_after = "soon"; },
    (v) => { v.https.certificate.fingerprint_sha256 = "AA"; }, (v) => { v.https.certificate.key_path = "/var/lib/sifpanel/state/tls/panel-key.pem"; },
    (v) => { v.https.why_not_lets_encrypt = "because"; }, (v) => { v.https.listen = "0.0.0.0:8443\n"; },
    // What the panel serves must follow from its certificates.
    (v) => { v.https.serves = "lets_encrypt"; }, (v) => { v.https.serves = "operator"; },
    (v) => { v.https.lets_encrypt = inPlace(); },
    (v) => { v.https.lets_encrypt = le({ state: "pending", not_after: "2027-03-12T08:00:00Z" }); },
    (v) => { v.https.lets_encrypt = le({ last_failure: { at: "yesterday", reason: "dns" } }); },
    (v) => { v.https.lets_encrypt = le({ last_failure: { at: "2026-12-12T08:03:00Z", reason: "<b>dns</b>" } }); },
    (v) => { v.https.lets_encrypt = le({ covered: "panel.example.com" }); },
    (v) => { v.https.why_not_lets_encrypt = "no_contact_email"; v.https.lets_encrypt = le(); },
    (v) => { v.https.serves = "operator"; v.https.certificate = { kind: "operator", not_after: "2027-03-01T00:00:00Z", fingerprint_sha256: selfFP }; v.https.lets_encrypt = le(); },
    // A certificate for other names: not served at the first name, never
    // renewed, and with its end and fingerprint.
    (v) => { v.https.serves = "lets_encrypt"; v.https.lets_encrypt = otherNames(); },
    (v) => { v.https.lets_encrypt = otherNames({ renew_from: "2027-01-31T06:00:00Z" }); },
    (v) => { v.https.lets_encrypt = otherNames({ not_after: undefined }); },
    (v) => { v.https.lets_encrypt = otherNames({ fingerprint_sha256: "AA" }); },
    (v) => { v.https.lets_encrypt = le({ state: "renamed" }); },
  ];
  for (const change of bad) {
    const value = report();
    change(value);
    assert.equal(pa.parsePanelAddress(value), undefined, change.toString());
  }
  assert.equal(pa.parsePanelAddress(null), undefined);
  assert.equal(pa.parsePanelAddress([]), undefined);
});

test("where the panel answers", () => {
  assert.deepEqual(pa.reachView(pa.parsePanelAddress(report())), { kind: "https", addresses: ["https://panel.example.com:8443", "https://www.panel.example.com:8443", "https://203.0.113.9:8443"], loopback: "http://127.0.0.1:8080" });
  const only = pa.reachView(pa.parsePanelAddress(loopbackOnly()));
  assert.equal(only.kind, "loopback");
  assert.equal(only.loopback, "http://127.0.0.1:8080");
  assert.equal(only.tunnel, "ssh -L 8080:127.0.0.1:8080 YOUR-USER@SERVER");
  assert.equal(pa.reachView(pa.parsePanelAddress(loopbackOnly({ loopback: "http://127.0.0.1:9090" }))).tunnel, "ssh -L 9090:127.0.0.1:9090 YOUR-USER@SERVER");
  assert.equal(pa.reachView(pa.parsePanelAddress(loopbackOnly({ loopback: "http://[::1]:8080" }))).tunnel, "ssh -L 8080:[::1]:8080 YOUR-USER@SERVER");
});

test("a Let's Encrypt certificate in place", () => {
  const v = pa.certificateView(pa.parsePanelAddress(report({ serves: "lets_encrypt", lets_encrypt: inPlace() })), now, day);
  assert.equal(v.kind, "lets_encrypt");
  assert.equal(v.tone, "success");
  assert.equal(v.title, "Let's Encrypt certificate");
  assert.equal(v.status, "In place");
  assert.deepEqual(v.lines, [
    "Browsers trust it. It covers panel.example.com.",
    "It ends on 2027-03-12. The panel renews it by itself from 2027-02-10, 30 days before it ends.",
    "www.panel.example.com is not on it yet: the panel adds it once the name points at this server.",
    "At 203.0.113.9 the panel shows its self-signed certificate, which browsers warn about: Sifruno asks Let's Encrypt only for host names, so an IP address keeps the self-signed certificate.",
    "The self-signed certificate ends on 2028-01-13; the panel makes a new one when it starts on or after 2027-12-14.",
  ]);
  assert.deepEqual(v.problems, []);
  assert.doesNotMatch(allWords(v), /does not issue certificates for IP addresses/);
  // A name outside public DNS among them.
  const test = pa.certificateView(pa.parsePanelAddress(report({ names: ["panel.example.com", "panel.test"], addresses: ["https://panel.example.com:8443", "https://panel.test:8443"], serves: "lets_encrypt", lets_encrypt: inPlace({ names: ["panel.example.com"] }) })), now, day);
  assert.equal(test.lines[2], "At panel.test the panel shows its self-signed certificate, which browsers warn about: Sifruno asks Let's Encrypt only for host names in public DNS, so an IP address or a name such as panel.test keeps the self-signed certificate.");
  // Every name covered, no IP address: just the first two lines.
  const all = pa.certificateView(pa.parsePanelAddress(report({ names: ["panel.example.com"], addresses: ["https://panel.example.com:8443"], serves: "lets_encrypt", lets_encrypt: inPlace({ names: ["panel.example.com"] }) })), now, day);
  assert.equal(all.lines.length, 2);
  // A renewal that should have happened a day ago and did not.
  const late = pa.certificateView(pa.parsePanelAddress(report({ serves: "lets_encrypt", lets_encrypt: inPlace() })), new Date("2027-02-11T09:00:00Z"), day);
  assert.equal(late.tone, "warning");
  assert.equal(late.problems.length, 1);
  assert.equal(late.problems[0].what, "The panel's certificate was not renewed on time");
  assert.match(late.problems[0].why, /renewed it from 2027-02-10/);
  assert.match(late.problems[0].next, /journalctl -u sifruno \| grep -e 'Panel certificate:' -e '\(account panel\)'/);
  assert.match(late.problems[0].next, /2027-03-12/);
  assert.match(late.problems[0].next, /6 hours later, or a week later when it could not save the certificate it got\.$/);
});

test("a renewal that fails while the certificate is in place is not hidden", () => {
  const dt = (iso) => `${iso.slice(0, 16).replace("T", " ")} UTC`;
  // The real answer of the review (x-in-window-too-soon): 10 days left,
  // the renewal check's tries fail, and a restart within the hour of one
  // finds the request at start too soon.
  const window = (failure, at = now) => pa.certificateView(pa.parsePanelAddress(report({ names: ["panel.example.com", "203.0.113.9"], addresses: ["https://panel.example.com:8443", "https://203.0.113.9:8443"], serves: "lets_encrypt", lets_encrypt: inPlace({ names: ["panel.example.com"], not_after: ahead(10), renew_from: ago(20), last_failure: failure }) })), at, day, dt);
  const soon = window({ at: "2026-12-12T08:58:00Z", reason: "too_soon" });
  assert.equal(soon.tone, "warning");
  assert.deepEqual(soon.problems.map((p) => p.what), ["The panel's certificate was not renewed on time"]);
  assert.match(soon.problems[0].why, /When the panel started, at 2026-12-12 08:58 UTC, it did not ask Let's Encrypt for panel\.example\.com: it had asked less than an hour before/);
  assert.match(soon.problems[0].why, /How that earlier try went is in the panel's log, not on this page\./);
  assert.match(soon.problems[0].next, /journalctl -u sifruno/);
  assert.equal(soon.problems[0].technical, "Let's Encrypt request at start: too_soon, 2026-12-12T08:58:00Z");
  // Another reason: what Let's Encrypt said, and that it is late.
  const dns = window({ at: "2026-12-12T08:03:00Z", reason: "dns" });
  assert.deepEqual(dns.problems.map((p) => p.what), ["Let's Encrypt gave the panel no new certificate", "The panel's certificate was not renewed on time"]);
  assert.match(dns.problems[0].why, /The panel keeps serving the one it has, until /);
  // Too soon before the renewal is late: the words are true, and nothing
  // says that nothing needs changing.
  const early = pa.certificateView(pa.parsePanelAddress(report({ serves: "lets_encrypt", lets_encrypt: inPlace({ last_failure: { at: "2026-12-12T08:58:00Z", reason: "too_soon" } }) })), now, day, dt);
  assert.deepEqual(early.problems.map((p) => p.what), ["Let's Encrypt gave the panel no new certificate"]);
  assert.match(early.problems[0].why, /^When the panel started, at 2026-12-12 08:58 UTC, it did not ask Let's Encrypt for panel\.example\.com: it had asked less than an hour before \(or less than a week before, after a certificate it could not save\), and it does not ask again that soon\./);
  assert.match(early.problems[0].next, /^On the server, run journalctl -u sifruno .*: its latest lines say whether the panel got a certificate since and, if not, why\. The panel asks again 6 hours after that earlier try, or a week after it if it could not save the certificate it got then\.$/);
  for (const v of [soon, dns, early]) assert.doesNotMatch(allWords(v), /nothing needs changing/i);
});

test("an ended or ending self-signed certificate is reported beside a Let's Encrypt problem", () => {
  // In place: the IP address still gets the self-signed one, which has ended.
  const ended = { kind: "self_signed", not_after: ago(1), renew_from: ago(31), fingerprint_sha256: selfFP };
  const placed = pa.certificateView(pa.parsePanelAddress(report({ certificate: ended, serves: "lets_encrypt", lets_encrypt: inPlace() })), now, day);
  assert.equal(placed.tone, "danger");
  assert.equal(placed.kind, "lets_encrypt");
  assert.deepEqual(placed.problems.map((p) => [p.tone, p.what]), [["danger", "The panel's self-signed certificate has ended"]]);
  assert.match(placed.problems[0].why, /It is what the panel shows at www\.panel\.example\.com and 203\.0\.113\.9\./);
  assert.match(placed.problems[0].next, /sudo systemctl restart sifruno/);
  // Every name on Let's Encrypt's: nobody who opens the panel by a name
  // gets the self-signed one, so it is not a problem there.
  const covered = pa.certificateView(pa.parsePanelAddress(report({ names: ["panel.example.com"], addresses: ["https://panel.example.com:8443"], certificate: ended, serves: "lets_encrypt", lets_encrypt: inPlace({ names: ["panel.example.com"] }) })), now, day);
  assert.deepEqual(covered.problems, []);
  // Waiting, with a failed request: both, the ended one first.
  const waiting = pa.certificateView(pa.parsePanelAddress(report({ certificate: ended, lets_encrypt: le({ last_failure: { at: "2026-12-12T08:03:00Z", reason: "dns" } }) })), now, day);
  assert.equal(waiting.tone, "danger");
  assert.deepEqual(waiting.problems.map((p) => [p.tone, p.what]), [["danger", "The panel's self-signed certificate has ended"], ["warning", "Let's Encrypt gave the panel no certificate"]]);
  // The lines say it in the past tense too, beside the problem.
  const endedLine = `The self-signed certificate ended on ${day(ago(1))}.`;
  assert.ok(placed.lines.includes(endedLine), placed.lines.join("\n"));
  assert.ok(waiting.lines.includes(endedLine), waiting.lines.join("\n"));
  for (const v of [placed, waiting]) assert.ok(!v.lines.some((l) => l.includes(`ends on ${day(ago(1))}`)), v.lines.join("\n"));
  const alone = pa.certificateView(pa.parsePanelAddress(report({ certificate: ended, why_not_lets_encrypt: "no_public_name" })), now, day);
  assert.equal(alone.lines[1], `It ended on ${day(ago(1))}.`);
  // Ending soon, beside an ended Let's Encrypt certificate.
  const ending = { kind: "self_signed", not_after: ahead(10), renew_from: ago(20), fingerprint_sha256: selfFP };
  const lapsed = pa.certificateView(pa.parsePanelAddress(report({ certificate: ending, lets_encrypt: inPlace({ state: "expired", not_after: ago(11), renew_from: ago(41) }) })), now, day);
  assert.deepEqual(lapsed.problems.map((p) => [p.tone, p.what]), [["danger", "The panel's Let's Encrypt certificate has ended"], ["warning", "The panel's self-signed certificate ends soon"]]);
});

test("a Let's Encrypt certificate asked for and not in place yet", () => {
  const waiting = pa.certificateView(pa.parsePanelAddress(report({ lets_encrypt: le() })), now, day);
  assert.equal(waiting.kind, "self_signed");
  assert.equal(waiting.tone, "warning");
  assert.equal(waiting.title, "Self-signed certificate, until Let's Encrypt's arrives");
  assert.equal(waiting.status, "Waiting for Let's Encrypt");
  assert.equal(waiting.lines[0], "The panel has asked Let's Encrypt for a certificate for panel.example.com and www.panel.example.com, and has none yet. Until then browsers warn about the self-signed certificate it shows: compare its fingerprint, under Technical details, with the one your browser shows before you continue.");
  assert.equal(waiting.lines[1], "The panel asks within a few minutes of starting, unless it asked shortly before. After a try that gets no certificate, the panel asks again 6 hours later, or a week later when it could not save the certificate it got.");
  assert.match(waiting.lines[2], /^The self-signed certificate ends on 2028-01-13; the panel makes a new one when it starts on or after 2027-12-14\.$/);
  assert.deepEqual(waiting.problems, []);

  // The request at start failed: what, why and what to do, for each reason.
  const failed = pa.certificateView(pa.parsePanelAddress(report({ lets_encrypt: le({ last_failure: { at: "2026-12-12T08:03:00Z", reason: "dns" } }) })), now, day, (iso) => `${iso.slice(0, 16).replace("T", " ")} UTC`);
  assert.equal(failed.problems.length, 1);
  assert.equal(failed.problems[0].what, "Let's Encrypt gave the panel no certificate");
  assert.equal(failed.problems[0].why, "Let's Encrypt could not find panel.example.com in DNS. This was the panel's request at 2026-12-12 08:03 UTC, after it started.");
  assert.match(failed.problems[0].next, /^Add an A record for panel\.example\.com with this server's IP address at your DNS provider\. The panel asks again 6 hours after that try\. On the server, journalctl -u sifruno .* shows each try since\.$/);
  assert.equal(failed.problems[0].technical, "Let's Encrypt request at start: dns, 2026-12-12T08:03:00Z");
  // A certificate it could not save: a week, in the problem and nowhere
  // a word against it.
  const install = pa.certificateView(pa.parsePanelAddress(report({ lets_encrypt: le({ last_failure: { at: "2026-12-12T08:03:00Z", reason: "install" } }) })), now, day);
  assert.match(install.problems[0].next, /The panel asks again a week after that try\./);
  assert.match(install.lines[1], /or a week later when it could not save the certificate it got\./);
  assert.doesNotMatch(allWords(install), /every 6 hours|within 6 hours|within 12 hours/);
});

test("a Let's Encrypt certificate saved for the names the panel had before", () => {
  const v = pa.certificateView(pa.parsePanelAddress(report({ lets_encrypt: otherNames() })), now, day);
  assert.equal(v.kind, "self_signed");
  assert.equal(v.tone, "warning");
  assert.equal(v.title, "Self-signed certificate, until Let's Encrypt's arrives");
  assert.equal(v.status, "Waiting for Let's Encrypt");
  assert.deepEqual(v.lines, [
    "The panel has asked Let's Encrypt for a certificate for panel.example.com and www.panel.example.com, and has none for panel.example.com yet. Until then browsers warn about the self-signed certificate it shows there: compare its fingerprint, under Technical details, with the one your browser shows before you continue.",
    "The Let's Encrypt certificate it has is for old.example.com and www.panel.example.com, from before its names changed. It still shows that one at www.panel.example.com, until 2027-03-02, and does not renew it.",
    "The panel asks within a few minutes of starting, unless it asked shortly before. After a try that gets no certificate, the panel asks again 6 hours later, or a week later when it could not save the certificate it got.",
    "The self-signed certificate ends on 2028-01-13; the panel makes a new one when it starts on or after 2027-12-14.",
  ]);
  assert.deepEqual(v.problems, []);
  assert.doesNotMatch(allWords(v), /Browsers trust it|In place|renews it by itself/);
  // None of the panel's names on it.
  const gone = pa.certificateView(pa.parsePanelAddress(report({ lets_encrypt: otherNames({ covered: ["old.example.com"] }) })), now, day);
  assert.equal(gone.lines[1], "The Let's Encrypt certificate it has is for old.example.com, from before its names changed, so the panel does not show it at its names now or renew it.");
  const one = pa.certificateView(pa.parsePanelAddress(report({ names: ["new.example.com", "203.0.113.9"], addresses: ["https://new.example.com:8443", "https://203.0.113.9:8443"], lets_encrypt: otherNames({ names: ["new.example.com"], covered: ["old.example.com"] }) })), now, day);
  assert.match(one.lines[0], /^The panel has asked Let's Encrypt for a certificate for new\.example\.com, and has none for it yet\. /);
  // Ended, and the request at start failed.
  const failed = pa.certificateView(pa.parsePanelAddress(report({ lets_encrypt: otherNames({ not_after: ago(1), last_failure: { at: "2026-12-12T08:03:00Z", reason: "connection" } }) })), now, day);
  assert.equal(failed.lines[1], "The Let's Encrypt certificate it has is for old.example.com and www.panel.example.com, from before its names changed, so the panel does not show it at its names now or renew it.");
  assert.deepEqual(failed.problems.map((p) => p.what), ["Let's Encrypt gave the panel no certificate"]);
  assert.match(failed.problems[0].next, /^Point the name's DNS at this server and open TCP port 80 to the internet\./);
  assert.match(pa.technicalDetails(pa.parsePanelAddress(report({ lets_encrypt: otherNames() }))), new RegExp(`Let's Encrypt certificate for old\\.example\\.com, www\\.panel\\.example\\.com: SHA-256 ${leFP}, ends 2027-03-02T06:00:00Z`));
});

test("each reason Let's Encrypt gave none has its own words", () => {
  const reasons = ["contact", "rate_limited", "rejected_name", "caa", "dns", "connection", "elsewhere", "no_answer", "refused", "install", "too_soon", "other"];
  const seen = new Set();
  for (const reason of reasons) {
    const w = pa.failureWords(reason, "panel.example.com");
    assert.ok(w.why.length > 20 && w.next.length > 20, reason);
    assert.ok(w.why.endsWith(".") && w.next.endsWith("."), reason);
    seen.add(w.why);
  }
  assert.equal(seen.size, reasons.length, "every reason says something of its own");
  assert.match(pa.failureWords("contact", "p.example.com").next, /--acme-email/);
  assert.match(pa.failureWords("rejected_name", "p.example.com").next, /--panel-host/);
  assert.match(pa.failureWords("connection", "p.example.com").next, /port 80/);
  assert.match(pa.failureWords("no_answer", "p.example.com").next, /acme-v02\.api\.letsencrypt\.org on port 443/);
  assert.deepEqual(pa.failureWords("something new", "p.example.com"), pa.failureWords("other", "p.example.com"));
  for (const reason of reasons) assert.doesNotMatch(`${pa.failureWords(reason, "p.example.com").why} ${pa.failureWords(reason, "p.example.com").next}`, /nothing needs changing/i, reason);
  // When the panel asks again (internal/acme: 6 hours, a week after a
  // certificate it could not save).
  assert.equal(pa.asksAgain("dns"), "The panel asks again 6 hours after that try.");
  assert.equal(pa.asksAgain("install"), "The panel asks again a week after that try.");
  assert.match(pa.asksAgain("too_soon"), /^The panel asks again 6 hours after that earlier try, or a week after it/);
});

test("a Let's Encrypt certificate that has ended", () => {
  const v = pa.certificateView(pa.parsePanelAddress(report({ lets_encrypt: inPlace({ state: "expired", not_after: "2026-12-01T08:00:00Z", renew_from: "2026-11-01T08:00:00Z" }) })), now, day);
  assert.equal(v.kind, "self_signed");
  assert.equal(v.tone, "danger");
  assert.equal(v.status, "Let's Encrypt's has ended");
  assert.equal(v.problems.length, 1);
  assert.equal(v.problems[0].what, "The panel's Let's Encrypt certificate has ended");
  assert.equal(v.problems[0].why, "It ended on 2026-12-01 without being renewed, so browsers get the panel's self-signed certificate and warn.");
  assert.match(v.problems[0].next, /journalctl -u sifruno/);
  assert.match(v.problems[0].next, /6 hours later, or a week later when it could not save the certificate it got\.$/);
  // The real answer of the review (le-expired-failed): too soon at start.
  const soon = pa.certificateView(pa.parsePanelAddress(report({ lets_encrypt: inPlace({ state: "expired", not_after: "2026-12-01T08:00:00Z", renew_from: "2026-11-01T08:00:00Z", last_failure: { at: "2026-12-12T08:58:00Z", reason: "too_soon" } }) })), now, day);
  assert.deepEqual(soon.problems.map((p) => p.what), ["The panel's Let's Encrypt certificate has ended"]);
  assert.match(soon.problems[0].why, /it did not ask Let's Encrypt for panel\.example\.com/);
  assert.doesNotMatch(allWords(soon), /nothing needs changing|within 12 hours/i);
  // Another reason: what Let's Encrypt said, as a problem of its own.
  const dns = pa.certificateView(pa.parsePanelAddress(report({ lets_encrypt: inPlace({ state: "expired", not_after: "2026-12-01T08:00:00Z", renew_from: "2026-11-01T08:00:00Z", last_failure: { at: "2026-12-12T08:03:00Z", reason: "dns" } }) })), now, day);
  assert.deepEqual(dns.problems.map((p) => [p.tone, p.what]), [["danger", "The panel's Let's Encrypt certificate has ended"], ["warning", "Let's Encrypt gave the panel no new certificate"]]);
});

test("the admin's own certificate file", () => {
  const own = (notAfter) => pa.parsePanelAddress(report({ serves: "operator", certificate: { kind: "operator", not_after: notAfter, fingerprint_sha256: selfFP } }));
  const v = pa.certificateView(own("2027-06-01T00:00:00Z"), now, day);
  assert.equal(v.kind, "operator");
  assert.equal(v.tone, "success");
  assert.equal(v.title, "Your own certificate");
  assert.deepEqual(v.lines, [
    "The panel shows the certificate file it was started with (--tls-cert and --tls-key).",
    "It ends on 2027-06-01. Sifruno does not renew it: put a renewed certificate in the same files before then, and restart the panel.",
  ]);
  assert.deepEqual(v.problems, []);
  const soon = pa.certificateView(own("2026-12-30T00:00:00Z"), now, day);
  assert.equal(soon.tone, "warning");
  assert.equal(soon.problems[0].what, "The panel's certificate ends soon");
  assert.match(soon.problems[0].next, /sudo systemctl restart sifruno/);
  const ended = pa.certificateView(own("2026-12-01T00:00:00Z"), now, day);
  assert.equal(ended.tone, "danger");
  assert.equal(ended.problems[0].what, "The panel's certificate has ended");
  assert.match(ended.problems[0].why, /browsers refuse/);
});

test("the self-signed certificate, and why the panel asks Let's Encrypt for none", () => {
  for (const [code, words] of [
    ["no_public_name", /None of the panel's names is a public domain name/],
    ["no_contact_email", /without a contact address for Let's Encrypt \(--acme-email\)/],
    ["no_website_certificates", /without the account service \(--accounts-socket\)/],
  ]) {
    const v = pa.certificateView(pa.parsePanelAddress(report({ why_not_lets_encrypt: code })), now, day);
    assert.equal(v.kind, "self_signed");
    assert.equal(v.tone, "warning");
    assert.equal(v.title, "Self-signed certificate");
    assert.equal(v.status, "Browsers warn");
    assert.match(v.lines[0], /^Browsers warn about it: compare its fingerprint, under Technical details/);
    assert.equal(v.lines[1], "It ends on 2028-01-13; the panel makes a new one when it starts on or after 2027-12-14.");
    assert.equal(v.whyNot.title, "Why not Let's Encrypt");
    assert.match(v.whyNot.why, words);
    assert.match(v.whyNot.next, /installer/);
    assert.deepEqual(v.whyNot, { title: "Why not Let's Encrypt", ...pa.whyNotWords(code) });
    assert.deepEqual(v.problems, []);
  }
  assert.equal(pa.whyNotWords("no_public_name").why, "None of the panel's names is a public domain name. Sifruno asks Let's Encrypt only for host names in public DNS, so an IP address or a name such as panel.test keeps the self-signed certificate.");
  assert.doesNotMatch(pa.whyNotWords("no_public_name").why, /does not issue certificates for IP addresses/);
  assert.equal(pa.certificateView(pa.parsePanelAddress(loopbackOnly()), now, day), undefined);
});

test("how to change the names or the certificate", () => {
  const release = pa.changeView(pa.parsePanelAddress(report()));
  assert.deepEqual(release.commands, [
    "curl -fsSL -o get.sh https://get.hostlelo.com",
    "sudo --preserve-env=SSH_CONNECTION bash get.sh --version v0.2.0 -- --panel-host panel.example.com,www.panel.example.com,203.0.113.9 --acme-email YOUR-ADDRESS",
  ]);
  // The note explains the command as copied, and gives no other one.
  const sshNote = release.notes.find((n) => n.includes("SSH_CONNECTION"));
  assert.equal(sshNote, "The command keeps the SSH connection's details under sudo (--preserve-env=SSH_CONNECTION) for the installer's check that you can still sign in. Add --dry-run after -- to see what the installer would do first.");
  assert.match(release.intro, /^The panel's names and its certificate are set when Sifruno is installed, and this page cannot change them\./);
  assert.ok(release.notes.some((n) => n.includes("sudo cat /etc/sifruno/install-options")));
  assert.ok(release.notes.some((n) => n.includes("YOUR-ADDRESS")));
  assert.ok(!release.notes.some((n) => n.includes("--tls-cert")));
  const dev = pa.changeView(pa.parsePanelAddress(report({}, { release: "" })));
  assert.deepEqual(dev.commands, ["sudo --preserve-env=SSH_CONNECTION ./install.sh --panel-host panel.example.com,www.panel.example.com,203.0.113.9 --acme-email YOUR-ADDRESS"]);
  assert.ok(dev.notes.some((n) => n === "The command keeps the SSH connection's details under sudo (--preserve-env=SSH_CONNECTION) for the installer's check that you can still sign in. Add --dry-run to see what the installer would do first."));
  assert.match(dev.intro, /in the folder of the Sifruno build you installed/);
  const none = pa.changeView(pa.parsePanelAddress(loopbackOnly()));
  assert.equal(none.commands[1], "sudo --preserve-env=SSH_CONNECTION bash get.sh --version v0.2.0 -- --panel-host PANEL-NAME --acme-email YOUR-ADDRESS");
  assert.ok(none.notes.some((n) => n.includes("PANEL-NAME")));
  const own = pa.changeView(pa.parsePanelAddress(report({ serves: "operator", certificate: { kind: "operator", not_after: "2027-06-01T00:00:00Z", fingerprint_sha256: selfFP } })));
  const file = own.notes.find((n) => /does not take a certificate file/.test(n));
  assert.equal(file, "The installer does not take a certificate file, and a run rewrites the panel's service file. If the panel was started with --tls-cert and --tls-key from that file, it starts without them after the run and shows Let's Encrypt's certificate or its self-signed one: to keep your own, add them again the way you did before, then run sudo systemctl restart sifruno. If they come from a file of your own that sets the panel's command line, such as a systemd drop-in, that file still applies after the run: put the new names in its --panel-host too.");
});

test("the technical details name the certificates by fingerprint", () => {
  const placed = pa.technicalDetails(pa.parsePanelAddress(report({ serves: "lets_encrypt", lets_encrypt: inPlace({ last_failure: null }) })));
  assert.equal(placed, [
    "HTTPS listener: 0.0.0.0:8443",
    "On this server: http://127.0.0.1:8080",
    `Let's Encrypt certificate: SHA-256 ${leFP}, ends 2027-03-12T08:00:00Z`,
    `Self-signed certificate: SHA-256 ${selfFP}, ends 2028-01-13T10:00:00Z`,
  ].join("\n"));
  assert.equal(pa.technicalDetails(pa.parsePanelAddress(loopbackOnly())), "On this server: http://127.0.0.1:8080\nNo HTTPS listener (--https-listen is not set)");
  assert.match(pa.technicalDetails(pa.parsePanelAddress(report({ serves: "operator", certificate: { kind: "operator", not_after: "2027-06-01T00:00:00Z", fingerprint_sha256: selfFP } }))), /Your certificate file: SHA-256 /);
});

test("the response date keeps renewal and expiry guidance independent of browser clock skew", async () => {
  const readAt = async (value, date, browserTime) => {
    const response = json(value);
    if (date) response.headers.set("Date", date);
    let view;
    await withFetch(async () => response, async () => {
      view = pa.certificateView(await pa.getPanelAddress(), browserTime, day);
    });
    return view;
  };
  const overdue = report({ serves: "lets_encrypt", lets_encrypt: inPlace({
    renew_from: ago(20), not_after: ahead(10), last_failure: { at: ago(1), reason: "too_soon" },
  }) });
  const late = await readAt(overdue, now.toUTCString(), new Date(ago(25)));
  assert.match(late.problems[0].what, /not renewed on time/);

  const own = report({ serves: "operator", certificate: { kind: "operator", not_after: ahead(60), fingerprint_sha256: selfFP } });
  const fast = new Date(ahead(61));
  assert.equal((await readAt(own, now.toUTCString(), fast)).status, "In place");
  for (const date of [null, "invalid"]) {
    assert.equal((await readAt(own, date, fast)).status, "Ended");
  }
});

test("the request, and its errors in words", async () => {
  const calls = [];
  await withFetch(async (url, init) => { calls.push({ url, method: init.method, credentials: init.credentials }); return json(report()); }, async () => {
    const got = await pa.getPanelAddress();
    assert.equal(got.https.listen, "0.0.0.0:8443");
  });
  assert.deepEqual(calls, [{ url: "/api/v1/settings/panel-address", method: "GET", credentials: "same-origin" }]);

  const failure = async (answer) => {
    let caught;
    await withFetch(answer, async () => { try { await pa.getPanelAddress(); } catch (error) { caught = error; } });
    assert.ok(caught instanceof pa.PanelAddressError);
    assert.equal(caught.message, "The panel's address could not be loaded");
    return caught;
  };
  let e = await failure(async () => json({ status: 403, error: "customer_not_allowed" }, 403));
  assert.equal(e.why, "Only an admin of this server can see how the panel is reached.");
  e = await failure(async () => json({ status: 401, error: "login_required" }, 401));
  assert.equal(e.why, "Your sign-in has ended.");
  // The server's own words go under Technical details; why and next are
  // the panel's, and agree.
  const unknown = "This panel was started without the details of how it is reached, so they cannot be shown. Restart Sifruno; if it keeps happening, check the Sifruno service log.";
  e = await failure(async () => json({ status: 503, title: "Service Unavailable", detail: unknown }, 503));
  assert.equal(e.why, "The panel was started without the details of how it is reached, so the server cannot show them.");
  assert.equal(e.next, "On the server, run sudo systemctl restart sifruno. If it keeps happening, read the Sifruno service log: journalctl -u sifruno.");
  assert.equal(e.technical, `GET /api/v1/settings/panel-address returned HTTP 503: ${unknown}`);
  e = await failure(async () => json({ status: 503, error: "operator_unavailable", detail: "Operator authentication unavailable" }, 503));
  assert.equal(e.why, "The panel's sign-in service is not available, so the server could not check who is asking.");
  assert.equal(e.next, "On the server, run sudo systemctl restart sifruno. If it keeps happening, read the Sifruno service log: journalctl -u sifruno.");
  assert.equal(e.technical, "GET /api/v1/settings/panel-address returned HTTP 503 (operator_unavailable): Operator authentication unavailable");
  // The real answer for another origin (review: err-origin).
  e = await failure(async () => new Response('{"type":"about:blank","title":"Forbidden","status":403,"detail":"Origin not allowed","error":"origin_not_allowed","authenticated":false}\n', { status: 403, headers: { "Content-Type": "application/json" } }));
  assert.equal(e.why, "The server refused the request because this page was opened at an address the panel does not take requests from.");
  assert.equal(e.next, "Open the panel at the address you use for it, sign in, and try again.");
  assert.equal(e.technical, "GET /api/v1/settings/panel-address returned HTTP 403 (origin_not_allowed): Origin not allowed");
  for (const [status, code, detail] of [[403, "origin_not_allowed", "Origin not allowed"], [503, "", unknown], [403, "something_new", "Refused"], [500, "", "boom"]]) {
    const w = pa.explain(status, code);
    assert.ok(!w.why.includes(detail) && !w.next.includes(detail), `${status} ${code}`);
    assert.doesNotMatch(`${w.why} ${w.next}`, /Try again in a minute.*[Rr]estart|[Rr]estart.*Try again in a minute/, `${status} ${code}`);
  }
  e = await failure(async () => json({ loopback: "http://127.0.0.1:8080" }));
  assert.equal(e.why, "The server's answer was not in the form the panel expects.");
  e = await failure(async () => { throw new TypeError("offline"); });
  assert.equal(e.why, "The panel could not reach its server.");
  assert.match(e.next, /^Check that Sifruno is running/);
});
