// The words for DNSSEC on a website's DNS zone (dnssec.ts). A DS record that
// does not fit the zone breaks the domain for everyone who checks DNSSEC, so
// each answer must say what to do, in the right order. No browser, no server,
// no DNS.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const sec = await import(moduleURL(read("./dnssec.ts")));

const old = { key_tag: 12345, algorithm: 13, digest_type: 2, digest: "2d71", fits: false };
const misfit = { state: "does_not_fit", found: [old], ttl: 86400 };
const failed = { state: "not_checked", found: [], problem: "failed", technical: "DS record: lookup example.com.: SERVFAIL" };
const servers = ["points_here", "partly_here", "points_elsewhere", "no_record", "not_checked"];

test("how long a DS record is kept is said in whole hours, never too short", () => {
  assert.deepEqual([undefined, 1, 300, 1800, 3600, 3601, 7200, 86400, 172800].map(sec.keptFor), ["two days", "1 minute", "5 minutes", "30 minutes", "1 hour", "2 hours", "2 hours", "24 hours", "48 hours"]);
});

test("a DS record that does not fit is an alert whose step comes in the right order", () => {
  for (const s of servers) {
    const r = sec.dsResult(misfit, s);
    assert.equal(r.tone, "danger");
    assert.equal(r.label, "The DS record at the registrar does not fit this zone");
    assert.equal(r.technical, "DS record: 12345 13 2 2d71");
    assert.match(r.next, /remove the DS record at the domain's registrar/i);
    assert.match(r.next, /24 hours/);
  }
  // Still at the old host: the record first, its time next, the name servers last.
  for (const s of ["points_elsewhere", "no_record"]) assert.match(sec.dsResult(misfit, s).next, /^First remove the DS record[^]*Then wait 24 hours[^]*Only then change the name servers\.$/);
  // Already here: it is broken now, and the page does not tell people to wait first.
  for (const s of ["points_here", "partly_here"]) {
    assert.match(sec.dsResult(misfit, s).why, /does not work for many visitors now/);
    assert.match(sec.dsResult(misfit, s).next, /^Remove the DS record/);
  }
  assert.match(sec.dsResult({ ...misfit, ttl: undefined }, "points_elsewhere").next, /wait two days/);
});

test("no DS record is right for a zone that is not signed, and no answer is not taken for none", () => {
  assert.deepEqual(sec.dsResult({ state: "none", found: [] }, "points_elsewhere"), { tone: "success", label: "No DS record at the registrar", why: "That is right for this zone, which is not signed with DNSSEC.", next: "" });
  const r = sec.dsResult(failed, "points_elsewhere");
  assert.deepEqual([r.tone, r.label, r.technical], ["neutral", "The DS record could not be checked", failed.technical]);
  assert.match(r.next, /Before you change the name servers, look at the registrar yourself/);
  assert.match(sec.dsResult({ ...failed, problem: "timeout" }, "points_here").why, /did not answer within a few seconds/);
});

// A key and its DS record as PowerDNS 5.1.8 made them.
const key = { key_tag: 46288, algorithm: 13, algorithm_name: "ECDSAP256SHA256", digest_type: 2, digest: "c2a774fc67f167b0e8d9df2fa46095ff819b462cfe856355726f0b2503cc2cb3", flags: 257, public_key: "44AwtOe3b6DLzWmVxdKq8g==" };
const fits = { state: "fits", found: [{ ...old, fits: true }], ttl: 86400 };
const none = { state: "none", found: [] };

test("a signed zone's DS record goes to the registrar only once the domain uses the zone", () => {
  assert.match(sec.dsResult(none, "points_here", true).next, /^Enter the DS record below/);
  for (const s of ["points_elsewhere", "no_record", "not_checked"]) assert.match(sec.dsResult(none, s, true).next, /only once the domain uses the name servers above\. Before that, it stops the domain working/);
  for (const s of servers) assert.equal(sec.dsResult(none, s, true).tone, "neutral");
  assert.equal(sec.dsResult(fits, "points_here", true).why, "DNSSEC protects this domain.");
  // Entered too early: the other host's answers do not fit it.
  const early = sec.dsResult(fits, "points_elsewhere", true);
  assert.equal(early.tone, "danger");
  assert.match(early.next, /set the name servers above, or remove the DS record until you do/);
});

test("a DS record that does not fit a signed zone is replaced here, and goes first elsewhere", () => {
  for (const s of ["points_here", "partly_here"]) {
    assert.match(sec.dsResult(misfit, s, true).next, /enter the DS record below in place of the one there now[^]*24 hours/);
    assert.equal(sec.dsGoesFirst(misfit, s, true), false);
    assert.equal(sec.dsGoesFirst(misfit, s, false), true);
  }
  for (const s of ["points_elsewhere", "no_record"]) {
    assert.match(sec.dsResult(misfit, s, true).next, /^First remove the DS record[^]*Then wait 24 hours[^]*Only then change the name servers\. Enter the DS record below last/);
    assert.equal(sec.dsGoesFirst(misfit, s, true), true);
  }
  for (const s of servers) for (const ds of [fits, none, failed]) assert.equal(sec.dsGoesFirst(ds, s, true), false);
});

test("a signed zone's key is shown as a registrar's form asks for it", () => {
  const w = sec.keyWords(key);
  assert.deepEqual(w.ds.map((p) => [p.label, p.value, p.name]), [["key tag", "46288", undefined], ["algorithm", "13", "ECDSAP256SHA256"], ["digest type", "2", "SHA-256"], ["digest", key.digest, undefined]]);
  assert.equal(w.whole, `46288 13 2 ${key.digest}`);
  assert.deepEqual(w.dnskey.map((p) => p.value), ["257", "3", "13", key.public_key]);
  assert.equal(w.wholeKey, `257 3 13 ${key.public_key}`);
});

test("the dialogs say that no backup holds the key, and the order that keeps the domain working", () => {
  assert.match(sec.signEffects[0], /^Nothing changes for visitors until/);
  assert.match(sec.signEffects.join(" "), /only on this server, in \/var\/lib\/pdns\. No backup of Sifruno holds it\./);
  assert.match(sec.signEffects.join(" "), /If this server is lost/);
  assert.match(sec.stopEffects.join(" "), /signing again makes another one/);
  for (const text of [sec.stopEffects.join(" "), sec.turnOffSigned]) assert.match(text, /two days/);
});

test("the words are plain, and a customer reads the same ones", () => {
  const sentences = [sec.dsFirst, sec.dsAfterServers, sec.signIntro(true), sec.signIntro(false), sec.signedIntro, sec.signedNoKeys, sec.moreKeys, sec.turnOffSigned, ...sec.signEffects, ...sec.stopEffects];
  for (const ds of [misfit, failed, none, fits]) for (const s of servers) for (const signed of [false, true]) {
    const r = sec.dsResult(ds, s, signed);
    sentences.push(r.label, r.why, r.next);
  }
  for (const text of sentences) assert.doesNotMatch(text, /\bsites?\b|whoever runs this server|resolver|resolv\.conf|nxdomain|servfail|\bbroker\b|install\.sh|--dns|chain of trust/i, text);
});

test("the zone's box shows the alert above the name servers, and the hint until a check has looked", () => {
  const box = read("../websites/DnsZoneSection.tsx");
  assert.ok(box.indexOf('testId="ds-problem"') > 0 && box.indexOf('testId="ds-problem"') < box.indexOf('data-testid="nameservers-result"'));
  assert.match(box, /<AtRegistrar key=\{`\$\{zone\.signed\} \$\{zone\.keys\.map\(\(k\) => k\.digest\)/, "an answer about other keys is not kept");
  assert.match(box, /\{!ds && !zone\.signed && <span [^>]*data-testid="ds-first">\{dsFirst\}<\/span>\}/);
});
