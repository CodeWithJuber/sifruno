// A website's own certificate in the panel (lib/own-certificate.ts, and
// where the website's reads, its Domains page and the Certificates page
// carry it). Synthetic data only: no server, no real certificate or key.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const sitesURL = moduleURL(read("./sites-api.ts"));
const hostURL = moduleURL(read("./your-host.ts"));
const dnsURL = moduleURL(read("./dns-help.ts").replace('"./your-host"', JSON.stringify(hostURL)));
const websitesURL = moduleURL(read("./websites-api.ts").replace('"./sites-api"', JSON.stringify(sitesURL)));
const websites = await import(websitesURL);
const own = await import(moduleURL(read("./own-certificate.ts")));
const domains = await import(moduleURL(read("./site-domains-api.ts").replace('"./dns-help"', JSON.stringify(dnsURL)).replace('"./sites-api"', JSON.stringify(sitesURL)).replace('"./your-host"', JSON.stringify(hostURL)).replace('"./websites-api"', JSON.stringify(websitesURL))));
const certificates = await import(moduleURL(read("./certificates.ts").replaceAll('"./dns-help"', JSON.stringify(dnsURL)).replaceAll('"./websites-api"', JSON.stringify(websitesURL))));

const accountId = "0123456789abcdef0123456789abcdef";
const now = new Date("2027-01-01T12:00:00Z");
const inDays = (days) => new Date(now.getTime() + days * 86_400_000).toISOString();
const ownCert = (change = {}) => ({ names: ["example.test", "www.example.test"], issuer: "Example Test CA", trusted: true, installed_at: "2027-01-01T10:00:00Z", free_asked: false, not_named: [], ...change });
const detail = (change = {}) => ({
  account_id: accountId, username: "example", domain: "example.test", kind: "wordpress", state: "active",
  https: { on: true, not_after: inDays(60), source: "own", own: ownCert() }, php_version: "8.3", wordpress_version: "7.1.5",
  url: "https://example.test/", admin_url: "https://example.test/wp-admin/", created_at: "2026-11-23T10:00:00Z", revision: 7, site_folder_changed: false, always_https: true,
  certificates_set_up: true, aliases: [{ name: "www.example.test", https: "on" }, { name: "shop.example.test", https: "not_in_certificate" }], redirect_count: 0, redirects: [], ...change,
});
const pem = (kind) => `-----BEGIN ${kind}-----\nAAAA\n-----END ${kind}-----\n`;

test("the reads carry the website's own certificate, and one they cannot read is a certificate like any", () => {
  const site = domains.parseSiteDomains(detail());
  assert.equal(site.https.source, "own");
  assert.deepEqual(site.https.own, ownCert());
  assert.equal(site.aliases[1].https, "not_in_certificate");
  const listed = websites.parseWebsite(detail());
  assert.equal(listed.https.source, "own"); assert.equal(listed.https.own.issuer, "Example Test CA");
  // An own certificate the page cannot read: the website is still shown.
  const odd = domains.parseSiteDomains(detail({ https: { on: true, not_after: inDays(60), source: "own", own: { names: [] } } }));
  assert.equal(odd.https.source, undefined); assert.equal(odd.https.own, undefined); assert.equal(odd.https.on, true);
  assert.equal(websites.parseOwnCertificate({ ...ownCert(), issuer: "x\u0000y" }), undefined);
  assert.equal(websites.parseOwnCertificate({ ...ownCert(), installed_at: "yesterday" }), undefined);
  // Another source is still refused, as before.
  assert.equal(domains.parseSiteDomains(detail({ https: { on: true, not_after: inDays(60), source: "bought" } })), undefined);
});

test("the form says before sending what it can, and the rest is the server's", () => {
  const say = (text) => text;
  assert.match(own.checkPem("certificate", "  ", say), /^Paste the certificate/);
  assert.match(own.checkPem("key", "", say), /^Paste the private key/);
  assert.match(own.checkPem("certificate", pem("PRIVATE KEY"), say), /holds a private key/);
  assert.match(own.checkPem("key", pem("CERTIFICATE"), say), /holds a certificate/);
  assert.match(own.checkPem("certificate", "hello", say), /PEM form/);
  assert.match(own.checkPem("key", pem("ENCRYPTED PRIVATE KEY"), say), /passphrase/);
  assert.match(own.checkPem("key", "-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nAAAA\n-----END RSA PRIVATE KEY-----\n", say), /passphrase/);
  assert.match(own.checkPem("certificate", "x".repeat(own.maxPemBytes + 1), say), /larger than 64 KB/);
  for (const kind of ["PRIVATE KEY", "EC PRIVATE KEY", "RSA PRIVATE KEY"]) assert.equal(own.checkPem("key", pem(kind), say), undefined);
  assert.equal(own.checkPem("certificate", `subject=CN = example.test\n${pem("CERTIFICATE")}${pem("CERTIFICATE")}`, say), undefined);
  assert.equal(own.fileTooLarge(own.maxPemBytes), false); assert.equal(own.fileTooLarge(own.maxPemBytes + 1), true);
  // The sentences go through the translator the page hands in.
  assert.equal(own.checkPem("key", "", (text) => `[${text}]`), "[Paste the private key, or choose its file.]");
});

test("its end in words: the panel does not renew it, and from 30 days a new one is needed", () => {
  const ends = (days) => own.ownEnds(inDays(days), now, "en-GB");
  assert.deepEqual(ends(60), { day: new Intl.DateTimeFormat("en-GB", { year: "numeric", month: "long", day: "numeric", timeZone: "UTC" }).format(new Date(inDays(60))), ended: false, daysLeft: 60 });
  assert.match(own.ownEndWords(ownCert(), ends(60)), /^It ends on .+\. The panel does not renew your own certificate\.$/);
  assert.match(own.ownEndWords(ownCert(), ends(20)), /install a new one before then, or go back to a free certificate/);
  assert.match(own.ownEndWords(ownCert(), ends(-2)), /^It ended on .+ security warning/);
  assert.match(own.ownEndWords(ownCert({ free_asked: true }), ends(60)), /^A free certificate was asked for/);
  assert.equal(own.ownEnds("", now), undefined);
  assert.equal(own.ownEndWords(ownCert(), undefined), "The panel does not renew your own certificate.");
});

test("a domain the certificate does not name says why it is on http, and an expired one says who renews it", () => {
  const fact = domains.aliasHttps("not_in_certificate");
  assert.equal(fact.label, "http only"); assert.match(fact.detail, /own certificate does not name this domain/);
  const site = domains.parseSiteDomains(detail({ https: { on: true, not_after: inDays(-1), source: "own", own: ownCert() } }));
  const state = domains.alwaysHttps(site, now, true);
  assert.equal(state.kind, "expired");
  assert.match(state.why, /own certificate, which the panel does not renew/);
  assert.match(state.next, /Use your own certificate/);
  assert.doesNotMatch(state.next, /journalctl/);
});

test("the Certificates page shows which websites use their own certificate, and why one ends", () => {
  const site = (change) => ({ account_id: "a".repeat(32), domain: "example.test", state: "active", https: { on: true, not_after: inDays(60), source: "own", own: ownCert() }, always_https: true, site_folder_changed: false, certificates_set_up: true, aliases: [], ...change });
  const valid = certificates.certificateLine(site({}), now, false);
  assert.equal(valid.own, true); assert.equal(valid.copied, false); assert.equal(valid.needs, false); assert.equal(valid.why, undefined);
  const ending = certificates.certificateLine(site({ https: { on: true, not_after: inDays(5), source: "own", own: ownCert() } }), now, false);
  assert.equal(ending.state, "ending"); assert.equal(ending.needs, true);
  assert.deepEqual(certificates.stateWords(ending, false), { tone: "warning", label: "Ends soon" });
  assert.match(ending.why.join(""), /own certificate, which the panel does not renew/);
  const uncovered = certificates.certificateLine(site({ aliases: [{ name: "shop.example.test", https: "not_in_certificate" }] }), now, false);
  assert.deepEqual(uncovered.uncovered, ["shop.example.test"]);
  // Another website is not marked.
  const free = certificates.certificateLine(site({ https: { on: true, not_after: inDays(60) } }), now, false);
  assert.equal(free.own, false);
  const lines = [valid, free].map((line, i) => ({ ...line, domain: `${i}.example.test` }));
  assert.deepEqual(certificates.filterCertificates(lines, { query: "", show: "own" }).map((line) => line.own), [true]);
  assert.ok(certificates.certificateShowOptions.some((o) => o.value === "own"));
});
