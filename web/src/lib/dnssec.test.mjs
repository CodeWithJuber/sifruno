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

// How the domain stands to the zone's name servers (CheckedNameServers).
const ours = ["ns1.host.test", "ns2.host.test"];
const at = (state, found = [], addresses = ours.map((name) => ({ name, state: "points_here", addresses: ["203.0.113.10"] }))) => ({ state, expected: ours, found, addresses });
const second = (state, addresses = []) => [{ name: ours[0], state: "points_here", addresses: ["203.0.113.10"] }, { name: ours[1], state, addresses }];
const servers = {
  points_here: at("points_here", ours),
  not_all_of_ours: at("partly_here", ours.slice(0, 1)),
  others_too: at("partly_here", [...ours, "ns1.old.test"]),
  astray: at("points_here", ours, second("points_elsewhere", ["198.51.100.7"])),
  astray_no_address: at("points_here", ours, second("no_record")),
  address_not_checked: at("points_here", ours, second("not_checked")),
  points_elsewhere: at("points_elsewhere", ["ns1.old.test"]),
  no_record: at("no_record"),
  not_checked: at("not_checked"),
};
const stands = Object.keys(servers);
const here = ["points_here", "not_all_of_ours", "others_too", "astray", "astray_no_address", "address_not_checked"];
const result = (ds, stand, signed, on) => sec.dsResult(ds, servers[stand], signed, on);
const rule = /two days after the last of these two: the domain's name servers were changed to (the ones above|this server's), and this zone was signed/;

test("how long a DS record is kept is said in whole hours, never too short", () => {
  assert.deepEqual([undefined, 1, 300, 1800, 3600, 3601, 7200, 86400, 172800].map(sec.keptFor), ["two days", "1 minute", "5 minutes", "30 minutes", "1 hour", "2 hours", "2 hours", "24 hours", "48 hours"]);
});

test("a DS record that does not fit is an alert whose step comes in the right order", () => {
  for (const s of stands) for (const signed of [false, true]) {
    const r = result(misfit, s, signed);
    assert.equal(r.tone, "danger");
    assert.equal(r.label, "The DS record at the registrar does not fit this zone");
    assert.equal(r.technical, "DS record: 12345 13 2 2d71");
    assert.match(r.next, /remove the DS record at the domain's registrar/i);
    assert.match(r.next, /24 hours/);
  }
  // Still at the old host: the record first, its time next, the name servers last.
  for (const s of ["points_elsewhere", "no_record"]) assert.match(result(misfit, s).next, /first remove the DS record[^]*Then wait 24 hours[^]*Only then set the name servers above\.$/i);
  // Already here: it is broken now, and the page does not tell people to wait first.
  for (const s of here) {
    assert.match(result(misfit, s).why, /does not work for many visitors now/);
    assert.match(result(misfit, s).next, /^Remove the DS record/);
  }
  assert.match(result({ ...misfit, ttl: undefined }, "points_elsewhere").next, /wait two days/);
  // Whose it is cannot be known: the host's the domain uses, or an earlier key's.
  assert.match(result(misfit, "points_elsewhere").why, /can be that DNS host's, or left from a key that was used earlier/);
  for (const s of stands) for (const signed of [false, true]) assert.doesNotMatch(result(misfit, s, signed).why, /belongs to/);
});

test("no DS record is right for a zone that is not signed, and no answer is not taken for none", () => {
  assert.deepEqual(result({ state: "none", found: [] }, "points_elsewhere"), { tone: "success", label: "No DS record at the registrar", why: "That is right for this zone, which is not signed with DNSSEC.", next: "" });
  const r = result(failed, "points_elsewhere");
  assert.deepEqual([r.tone, r.label, r.technical], ["neutral", "The DS record could not be checked", failed.technical]);
  assert.match(r.next, /look at the registrar yourself/);
  assert.match(result({ ...failed, problem: "timeout" }, "points_here").why, /did not answer within a few seconds/);
});

// A key and its DS record as PowerDNS 5.1.8 made them.
const key = { key_tag: 46288, algorithm: 13, algorithm_name: "ECDSAP256SHA256", digest_type: 2, digest: "c2a774fc67f167b0e8d9df2fa46095ff819b462cfe856355726f0b2503cc2cb3", flags: 257, public_key: "44AwtOe3b6DLzWmVxdKq8g==" };
const fits = { state: "fits", found: [{ ...old, fits: true }], ttl: 86400 };
const none = { state: "none", found: [] };
const withAnother = { state: "fits", found: [{ ...old, fits: true, key_tag: 7 }, old], ttl: 86400 };

// The one rule: two days after the last of the name servers' change and the
// signing. Sooner, whoever remembers the old name servers or an answer from
// before the signing refuses the domain (dnssec.guest.sh shows both).
test("whoever is told to enter the DS record is told when, everywhere", () => {
  const texts = [sec.dsRule(), sec.dsRule("Dec 25, 2026, 10:12"), ...sec.signEffects];
  for (const ds of [misfit, failed, none, fits, withAnother]) for (const s of stands) {
    const r = result(ds, s, true, "Dec 25, 2026, 10:12");
    texts.push(r.next, r.enter ?? "");
  }
  const told = texts.filter((text) => /(?<!not )enter (the|this zone's) DS record/i.test(text));
  assert.ok(told.length > 20);
  for (const text of told) assert.match(text, rule, text);
  assert.match(sec.dsRule("Dec 25, 2026, 10:12"), /this zone was signed, which the panel did on Dec 25, 2026, 10:12\. Until then, many internet providers can still have the answers from before/);
  // No time to live of a record here is over the two days.
  const go = readFileSync(new URL("../../../internal/hostaccounts/dns.go", import.meta.url), "utf8");
  assert.ok(Number(/dnsMaxTTL\s+= (\d+)/.exec(go)[1]) <= 2 * 86400);
});

test("the name servers come before the DS record, all of them and no others", () => {
  for (const s of stands) assert.equal(result(none, s, true).tone, "neutral");
  for (const ds of [none, failed]) {
    for (const s of ["points_here", "not_all_of_ours", "not_checked"]) assert.match(result(ds, s, true).enter, /^Enter the DS record below two days after/);
    assert.match(result(ds, "others_too", true).enter, /^First set only the name servers above at the domain's registrar\. Then enter the DS record below two days/);
    for (const s of ["points_elsewhere", "no_record"]) assert.match(result(ds, s, true).enter, /^First set the name servers above at the domain's registrar\. Then enter the DS record below two days/);
    for (const s of ["astray", "astray_no_address", "address_not_checked"]) assert.match(result(ds, s, true).enter, /^Do not enter the DS record below yet\./);
  }
  for (const s of stands) assert.equal(result(none, s, true).next, result(none, s, true).enter);
  for (const s of ["astray", "astray_no_address"]) assert.match(result(none, s, true).next, /First correct the name server that does not lead to this server\. That counts as a change of the name servers\.$/);
  // An old one is still there: it goes first, whatever comes after.
  for (const s of stands) {
    assert.match(result(misfit, s, true).enter, /^Do not enter the DS record below yet\. First remove the one that is there/);
    assert.match(result(misfit, s, true).next, /remove the DS record at the domain's registrar[^]*24 hours/i);
  }
  for (const s of ["astray", "astray_no_address", "address_not_checked"]) assert.match(result(misfit, s, true).next, /Do not enter the DS record below yet/);
  assert.match(result(misfit, "others_too", true).next, /^Remove the DS record[^]*Then set only the name servers above there\. Then enter the DS record below two days/);
  assert.match(result(misfit, "points_elsewhere", true).next, /first remove the DS record[^]*Then wait 24 hours[^]*Only then set the name servers above\. Then enter the DS record below two days/);
  // Not signed: nothing to enter.
  for (const ds of [misfit, failed, none]) for (const s of stands) assert.doesNotMatch(result(ds, s).next, /enter the DS record/i);
  for (const ds of [misfit, failed, none]) for (const s of stands) assert.equal(result(ds, s).enter, undefined);
});

test("a DS record that fits is green only when the domain uses this zone", () => {
  for (const s of ["points_here", "not_all_of_ours", "address_not_checked"]) {
    const r = result(fits, s, true);
    assert.deepEqual([r.tone, r.label], ["success", "The DS record at the registrar fits this zone"]);
  }
  assert.match(result(fits, "points_here", true).why, /^DNSSEC protects this domain\. [^]*in the last two days, some visitors may not reach it/);
  // The old host does not sign with this key, so this is likely why DNS gives
  // no name servers: the DS record goes, or the name servers come.
  for (const s of ["points_elsewhere", "no_record", "not_checked"]) {
    const r = result(fits, s, true);
    assert.equal(r.tone, "danger");
    assert.match(r.next, /^Remove the DS record at the domain's registrar, often under DNSSEC\. Others can keep it for 24 hours after that\.[^]*set the[^]*Then enter the DS record again two days/);
    assert.equal(r.technical, "DS record: 12345 13 2 2d71");
  }
  for (const s of ["no_record", "not_checked"]) assert.match(result(fits, s, true).why, /^The DS record is the likely reason\./);
  for (const s of ["others_too", "astray"]) {
    assert.equal(result(fits, s, true).tone, "warning");
    assert.match(result(fits, s, true).why, /refuse (its|their) answers/);
  }
  for (const s of stands) assert.equal(result(fits, s, true).enter, undefined, "it is there");
});

test("another DS record beside the one that fits has to go", () => {
  const r = result(withAnother, "points_here", true);
  assert.deepEqual([r.tone, r.label], ["warning", "The DS record at the registrar fits this zone, but another one there does not"]);
  assert.match(r.why, /Some internet providers can go by the other one and refuse the domain/);
  assert.equal(r.next, "At the domain's registrar, keep this zone's and remove the one with key tag 12345, digest type 2.");
  assert.equal(r.technical, "DS record: 7 13 2 2d71\nDS record: 12345 13 2 2d71");
  // One that resolvers leave out does no harm.
  const sha1 = { ...withAnother, found: [withAnother.found[0], { ...old, digest_type: 1, ignored: true }] };
  assert.equal(result(sha1, "points_here", true).tone, "success");
});

test("the name server row sends nobody elsewhere while a DS record is the reason", () => {
  for (const s of stands) for (const signed of [false, true]) assert.equal(sec.dsGoesFirst(misfit, servers[s]), true);
  for (const s of stands) for (const ds of [none, failed]) assert.equal(sec.dsGoesFirst(ds, servers[s]), false);
  for (const s of stands) assert.equal(sec.dsGoesFirst(fits, servers[s]), s === "no_record" || s === "not_checked", s);
});

test("the hint about an old DS record stays until a check has looked, signed or not", () => {
  assert.deepEqual([undefined, failed, none, fits, misfit].map(sec.dsFirstStands), [true, true, false, false, false]);
  assert.match(sec.dsFirst({ signed: false, keys: [] }), /first remove its DS record at the registrar and wait two days/);
  assert.match(sec.dsFirst({ signed: true, keys: [key] }), /a DS record that is not the one under DNSSEC below, remove it[^]*wait two days before you change them/);
  assert.equal(sec.dsFirst({ signed: true, keys: [] }), sec.dsFirst({ signed: false, keys: [] }), "no DS record below to compare with");
});

test("a check's answer outlives signing, and not the keys", () => {
  const unsigned = sec.zoneKeys({ signed: false, keys: [] }), first = sec.zoneKeys({ signed: true, keys: [key] }), other = sec.zoneKeys({ signed: true, keys: [{ ...key, digest: "ab" }] });
  const rounds = [];
  let round = { keys: "", round: 0 };
  for (const keys of [unsigned, first, first, unsigned, other, first, unsigned]) rounds.push((round = sec.checkRound(round, keys)).round);
  assert.deepEqual(rounds, [0, 0, 0, 1, 1, 2, 3]);
  assert.equal(sec.checkRound(round, unsigned), round, "the same zone is the same round");
  assert.notEqual(sec.zoneKeys({ signed: true, keys: [] }), "", "signed, with no key to show");
});

test("when the zone was signed comes from its newest changes", () => {
  const event = (action, day) => ({ sequence: 1, action, actor: "admin", recorded_at: `2026-12-${day}T10:12:00Z` });
  const signedOn = (signed, ...recent) => sec.signedAt({ signed, recent });
  assert.equal(signedOn(true, event("enabled", 20), event("signed", 21), event("set", 22)), "2026-12-21T10:12:00Z");
  assert.equal(signedOn(true, event("signed", 20), event("unsigned", 21), event("signed", 22)), "2026-12-22T10:12:00Z", "after stopping, the new date");
  assert.equal(signedOn(true, event("signed", 20), event("unsigned", 21), event("failed", 21)), undefined, "a stop that was not confirmed");
  assert.equal(signedOn(true, event("set", 22)), undefined, "older than the newest changes");
  assert.equal(signedOn(false, event("signed", 20)), undefined);
});

test("a signed zone's key is shown as a registrar's form asks for it", () => {
  const w = sec.keyWords(key);
  assert.deepEqual(w.ds.map((p) => [p.label, p.value, p.name]), [["key tag", "46288", undefined], ["algorithm", "13", "ECDSAP256SHA256"], ["digest type", "2", "SHA-256"], ["digest", key.digest, undefined]]);
  assert.equal(w.whole, `46288 13 2 ${key.digest}`);
  assert.deepEqual(w.dnskey.map((p) => p.value), ["257", "3", "13", key.public_key]);
  assert.equal(w.wholeKey, `257 3 13 ${key.public_key}`);
});

test("the dialogs say that no backup holds the key, and the order that keeps the domain working", () => {
  assert.match(sec.signEffects[0], /^First of all, if the domain's registrar has a DS record now, of another DNS host or of an earlier signing here, remove it there/);
  assert.match(sec.signEffects[1], /^Signing alone changes nothing for visitors\./);
  assert.match(sec.signEffects[1], rule);
  assert.match(sec.signEffects.join(" "), /only on this server, in \/var\/lib\/pdns\. No backup of Sifruno holds it\./);
  assert.match(sec.signEffects.join(" "), /If this server is lost/);
  assert.match(sec.stopEffects.join(" "), /signing again makes another one/);
  // Both ways to lose the key say the same, and neither trusts the look.
  assert.deepEqual(sec.stopEffects.slice(1), sec.turnOffSignedEffects.slice(1));
  assert.match(sec.stopEffects.join(" "), /that does not settle it: one entered within the last day may not be seen yet\. Look at the registrar yourself/);
  assert.match(sec.stopEffects.join(" "), /Remove the DS record first and wait two days/);
  assert.match(sec.beforeMoving, /^Before the domain moves to another DNS host, have its DS record removed at the registrar, and wait two days\.$/);
});

test("the words are plain, and a customer reads the same ones", () => {
  const sentences = [sec.dsFirst({ signed: false, keys: [] }), sec.dsFirst({ signed: true, keys: [key] }), sec.dsRule("today"), sec.signIntro(true), sec.signIntro(false), sec.signedIntro, sec.signedNoKeys, sec.moreKeys, sec.beforeMoving, ...sec.turnOffSignedEffects, ...sec.signEffects, ...sec.stopEffects];
  for (const ds of [misfit, failed, none, fits, withAnother]) for (const s of stands) for (const signed of [false, true]) {
    const r = result(ds, s, signed);
    sentences.push(r.label, r.why, r.next, r.enter ?? "");
  }
  for (const text of sentences) assert.doesNotMatch(text, /\bsites?\b|whoever runs this server|resolver|resolv\.conf|nxdomain|servfail|\bbroker\b|install\.sh|--dns|chain of trust|undefined/i, text);
});

test("the zone's box shows the alert above the name servers, and what stands by the DS record", () => {
  const box = read("../websites/DnsZoneSection.tsx"), dnssec = read("../websites/DnssecBox.tsx");
  assert.ok(box.indexOf('testId="ds-problem"') > 0 && box.indexOf('testId="ds-problem"') < box.indexOf('data-testid="nameservers-result"'));
  assert.match(box, /<AtRegistrar key=\{next\.round\}/, "an answer about other keys is not kept, one from before the signing is");
  assert.match(box, /\{dsFirstStands\(ds && found\) && <span [^>]*data-testid="ds-first">\{dsFirst\(zone\)\}<\/span>\}/);
  assert.match(box, /<Effects items=\{turnOffSignedEffects\} \/>/);
  assert.match(dnssec, /\{\(!ds \|\| ds\.enter\) && <p [^>]*data-testid="dnssec-when">\{ds\?\.enter \?\? dsRule\(signedOn\)\}<\/p>\}/);
  assert.match(dnssec, /data-testid="dnssec-before-moving">\{beforeMoving\}/);
});
