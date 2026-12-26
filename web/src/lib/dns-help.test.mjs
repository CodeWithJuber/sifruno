// The words of "Point a domain at this server" in every state: the address
// known (IPv4; IPv6, which no website is served on), not known, not read,
// being read; a customer and an admin; a host with a name and without; a
// domain with www and without.
// Also holds the card to the Email page's reviewed advice and to the Go
// rule for the address. No browser, no server.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const read = (path) => readFileSync(new URL(path, import.meta.url), "utf8");
const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const hostURL = moduleURL(read("./your-host.ts"));
const dns = await import(moduleURL(read("./dns-help.ts").replace('"./your-host"', JSON.stringify(hostURL))));

const v4 = { state: "known", pointTo: { type: "A", address: "203.0.113.10" } };
const v6 = { state: "known", pointTo: { type: "AAAA", address: "2001:db8::10" } };
const unknown = { state: "unknown" };
const unread = { state: "unread" };
const loading = { state: "loading" };

const whereOne = "Set this record where you manage the domain's DNS, often at the company you registered it with. Where a record with the same type and name is already there, change it instead of adding another.";
const whereTwo = "Set these records where you manage the domain's DNS, often at the company you registered it with. Where a record with the same type and name is already there, change it instead of adding another.";
// Websites are served over IPv4 only (the web server's listeners are IPv4:
// internal/hostaccounts/web.go webServer, and why in
// internal/olsweb/access.go checkFolderListeners), so an AAAA record for
// the name can send visitors on IPv6 elsewhere, or nowhere. Browsers fall
// back to IPv4, so the words say "may". The record to set is always an A
// record, so the card says so whatever it knows of the address.
const ipv4OnlyOne = "This server serves websites over IPv4 only, so the A record is all you need. If the name also has an AAAA record (IPv6), remove it. Otherwise visitors on IPv6 may reach another server or fail to connect.";
const ipv4OnlyTwo = "This server serves websites over IPv4 only, so the A records are all you need. If either name also has an AAAA record (IPv6), remove it. Otherwise visitors on IPv6 may reach another server or fail to connect.";
// The words the card gave before, which told people to point an AAAA
// record here, or offered one for an IPv6 address.
const oldWords = /point it here too|AAAA for an IPv6 address|an A record \(IPv4\) with the same name|reach another server or cannot connect/;
// This server's recorded address is IPv6 (installed with an IPv6
// --public-ip before the installer refused one; websitePointTo still sends
// it as AAAA): no record with it reaches a website here, so the card shows
// no value and says why, and how to set the IPv4 address.
const ipv6Admin = { why: "This server's recorded public address is IPv6, and websites are served over IPv4 only, so no record with that address can send visitors here.", next: "Give the panel this server's public IPv4 address with the installer, on the server.", install: dns.publicIpSetUp };
const ipv6Customer = (host = "your host", start = "Your host") => ({ why: `${start} has not set this server's IPv4 address, so the panel cannot show the value to enter.`, next: `Ask ${host} for the address to use.` });
// Words a customer, who also sees the card, must not be given: the
// server's own options, commands or installer.
const serverWords = /install|--[a-z]|\bflags?\b|\boptions?\b|command|as root|on the server|whoever runs/i;
const timing = "A change can take a few hours to reach everyone.";
const customerEmail = { text: "Check your email first. If your domain's MX record names the domain itself, or a name that is an alias (CNAME) of it, this change sends your new email to this server, which takes it only if email is on for your website here.", link: "What to check first, on the Email page", hash: "email-dns" };
const adminEmail = { text: "Check the domain's email first. If its MX record names the domain itself, or a name that is an alias (CNAME) of it, this change sends the domain's new email to this server, which takes it only if email is on for the website here.", link: "What to check first, on the Email page", hash: "email-dns-admin" };

test("www gets a record only when it is one of the website's own names", () => {
  assert.deepEqual(dns.recordNames("example.com"), ["example.com"]);
  assert.deepEqual(dns.recordNames("example.com", ["shop.example.net"]), ["example.com"]);
  assert.deepEqual(dns.recordNames("example.com", ["shop.example.net", "www.example.com"]), ["example.com", "www.example.com"]);
  // Never www.www.
  assert.deepEqual(dns.recordNames("www.example.com", ["www.www.example.com", "example.com"]), ["www.example.com"]);
});

test("the address known, IPv4: A records with the address, for the domain and its www", () => {
  for (const admin of [false, true]) {
    const one = dns.dnsHelp({ domain: "example.com", names: [], address: v4, admin });
    assert.deepEqual(one.title, ["Point ", { name: "example.com" }, " at this server"]);
    assert.equal(dns.plain(one.title), "Point example.com at this server");
    assert.deepEqual(one.records, [{ type: "A", name: "example.com", value: "203.0.113.10" }]);
    assert.equal(one.where, whereOne);
    assert.equal(one.otherType, ipv4OnlyOne);
    assert.equal(one.timing, timing);
    assert.equal(one.address, undefined);
    assert.deepEqual(one.email, admin ? adminEmail : customerEmail);
    const two = dns.dnsHelp({ domain: "example.com", names: ["www.example.com"], address: v4, admin });
    assert.deepEqual(two.records, [{ type: "A", name: "example.com", value: "203.0.113.10" }, { type: "A", name: "www.example.com", value: "203.0.113.10" }]);
    assert.equal(two.where, whereTwo);
    assert.equal(two.otherType, ipv4OnlyTwo);
  }
});

// The line about the other record type was "remove it or point it here
// too", which no AAAA record can do on this server. With an A record it
// now says the A record is all a name needs, and why an AAAA record must
// go, kindly and in a customer's words.
test("the address known, IPv4: the card says websites are served over IPv4 only, so a name keeps no AAAA record", () => {
  for (const admin of [false, true]) for (const hostName of [undefined, "HostLelo"]) {
    for (const [names, line] of [[[], ipv4OnlyOne], [["www.example.com"], ipv4OnlyTwo]]) {
      const view = dns.dnsHelp({ domain: "example.com", names, address: v4, admin, hostName });
      assert.equal(view.otherType, line);
      assert.doesNotMatch(view.otherType, /point it here|\bsites?\b/);
      assert.doesNotMatch(view.otherType, serverWords, view.otherType);
      if (!admin) assert.doesNotMatch(JSON.stringify(view), serverWords);
    }
  }
});

// Finding 1 of the IPv4-only review: with an IPv6 address recorded, the
// card listed AAAA records with it and told people to remove the A record,
// which sent every visitor to an address no website is served on. The API
// still sends that address as AAAA (websitePointTo, which a move's cutover
// also uses, is left as it is), so the card says what is wrong instead:
// A records with no value, the IPv4-only line, and why there is no value,
// with the admin's step, or a customer's, in a customer's words.
test("the address known, IPv6: no AAAA record and no value; the card says why, and who sets the IPv4 address", () => {
  for (const hostName of [undefined, "HostLelo"]) for (const [names, line] of [[[], ipv4OnlyOne], [["www.example.com"], ipv4OnlyTwo]]) {
    const admin = dns.dnsHelp({ domain: "example.com", names, address: v6, admin: true, hostName });
    assert.deepEqual(admin.records, names.length ? [{ type: "A", name: "example.com" }, { type: "A", name: "www.example.com" }] : [{ type: "A", name: "example.com" }]);
    assert.equal(admin.otherType, line);
    assert.deepEqual(admin.address, ipv6Admin);
    assert.equal(admin.where, names.length ? whereTwo : whereOne);
    const customer = dns.dnsHelp({ domain: "example.com", names, address: v6, admin: false, hostName });
    assert.deepEqual(customer.records, admin.records);
    assert.equal(customer.otherType, line);
    assert.deepEqual(customer.address, hostName ? ipv6Customer("HostLelo (your host)", "HostLelo (your host)") : ipv6Customer());
    for (const view of [admin, customer]) {
      const text = JSON.stringify(view);
      assert.doesNotMatch(text, /"AAAA"|2001:db8::10/, "no AAAA record and not the IPv6 address");
      assert.doesNotMatch(text, oldWords);
      assert.doesNotMatch(text, /remove the A record|an A record \(IPv4\)/i, "nobody is told to remove the A record");
    }
    // A customer is never sent to the server or the installer.
    assert.doesNotMatch(JSON.stringify(customer), serverWords);
  }
  assert.deepEqual(dns.addressProblem(v6, true), ipv6Admin);
  assert.deepEqual(dns.addressProblem(v6, false, "HostLelo"), ipv6Customer("HostLelo (your host)", "HostLelo (your host)"));
});

// Without the address the record to set is still an A record: websites
// are served over IPv4 only, so the card no longer offers AAAA for an IPv6
// address, and the admin's step asks for the IPv4 address.
test("the address not known: an A record with no value, IPv4 words, and who can fix it", () => {
  const customer = dns.dnsHelp({ domain: "example.com", names: [], address: unknown, admin: false });
  assert.deepEqual(customer.records, [{ type: "A", name: "example.com" }]);
  assert.equal(dns.unknownValue, "This server's public IPv4 address");
  assert.equal(dns.unknownTypeNote, undefined, "no note offers AAAA");
  assert.equal(customer.otherType, ipv4OnlyOne);
  assert.deepEqual(customer.address, { why: "The panel does not know this server's public IPv4 address, so it cannot show the value to enter.", next: "Ask your host for the address to use." });
  const named = dns.dnsHelp({ domain: "example.com", names: [], address: unknown, admin: false, hostName: "HostLelo" });
  assert.equal(named.address.next, "Ask HostLelo (your host) for the address to use.");
  const admin = dns.dnsHelp({ domain: "example.com", names: ["www.example.com"], address: unknown, admin: true, hostName: "HostLelo" });
  assert.deepEqual(admin.records, [{ type: "A", name: "example.com" }, { type: "A", name: "www.example.com" }]);
  assert.equal(admin.otherType, ipv4OnlyTwo);
  // The installer again, as the guide runs it (installerSteps below): the
  // admin gives the address with --public-ip.
  assert.deepEqual(admin.address, { why: "The panel was not given this server's public IPv4 address, so it cannot show the value to enter.", next: "Give the panel the address with the installer, on the server.", install: dns.publicIpSetUp });
  assert.equal(dns.publicIpSetUp.after, "On the server, run the installer again with the options it was installed with, adding this server's public IPv4 address:");
  assert.equal(dns.publicIpSetUp.command, "sudo bash /usr/local/lib/sifruno/bin/get.sh --version RELEASE -- OPTIONS --public-ip PUBLIC-IP");
  assert.ok(dns.publicIpSetUp.fill.endsWith("PUBLIC-IP: this server's public IPv4 address, such as 203.0.113.10. The installer refuses an IPv6 address, as websites are served over IPv4 only."));
  // The last --public-ip wins and is checked after every option is read,
  // so the step's own --public-ip, after OPTIONS, replaces an IPv6 one an
  // older installer recorded.
  const installSh = readFileSync(new URL("../../../scripts/install/install.sh", import.meta.url), "utf8");
  assert.match(installSh, /--public-ip\)\n(?:.*\n){0,2}\s+PUBLIC_IP="\$2"/);
  assert.ok(installSh.indexOf('PUBLIC_IP="$2"') < installSh.indexOf('die "--public-ip is an IPv6 address'));
  for (const view of [customer, named, admin]) assert.doesNotMatch(JSON.stringify(view), oldWords);
  // A customer is never sent to the server or to the installer.
  for (const hostName of [undefined, "HostLelo"]) {
    const text = JSON.stringify(dns.dnsHelp({ domain: "example.com", address: unknown, admin: false, hostName }));
    assert.doesNotMatch(text, /install\.sh|get\.sh|installer|--public-ip|--dns-ip|as root|whoever runs/);
  }
});

test("the address not read, or being read", () => {
  // The record and the line about AAAA records are the same as without it.
  for (const address of [unread, loading]) for (const admin of [false, true]) {
    const view = dns.dnsHelp({ domain: "example.com", names: ["www.example.com"], address, admin });
    assert.deepEqual(view.records, [{ type: "A", name: "example.com" }, { type: "A", name: "www.example.com" }]);
    assert.equal(view.otherType, ipv4OnlyTwo);
    assert.doesNotMatch(JSON.stringify(view), oldWords);
  }
  assert.deepEqual(dns.addressProblem(unread, true), { why: "The panel could not read this server's address just now.", next: "Open the website's Domains and SSL tab to see it there." });
  assert.deepEqual(dns.addressProblem(unread, false), { why: "The panel could not read this server's address just now.", next: "Reload the page to try again." });
  assert.deepEqual(dns.addressProblem(loading, true), { why: "Reading this server's address…", next: "" });
  assert.equal(dns.addressProblem(v4, true), undefined);
  assert.deepEqual(dns.addressFrom(undefined), unknown);
  assert.deepEqual(dns.addressFrom({ type: "A", address: "203.0.113.10" }), v4);
});

test("the card starts open while a name does not reach this server or the website has no certificate of its own", () => {
  const now = new Date("2026-12-11T12:00:00Z");
  const on = { on: true, not_after: "2027-03-01T00:00:00Z" };
  const names = ["example.com", "www.example.com"];
  assert.equal(dns.startsOpen({ https: on, aliases: [] }, names, now), false);
  assert.equal(dns.startsOpen({ https: { on: false, not_after: "" }, aliases: [] }, names, now), true);
  assert.equal(dns.startsOpen({ https: { ...on, not_after: "2026-12-01T00:00:00Z" }, aliases: [] }, names, now), true, "expired");
  assert.equal(dns.startsOpen({ https: { ...on, source: "copied" }, aliases: [] }, names, now), true, "copied from the old server");
  assert.equal(dns.startsOpen({ https: on, aliases: [{ name: "www.example.com", https: "waiting_for_dns" }] }, names, now), true);
  // Another domain waiting has its own card on its row.
  assert.equal(dns.startsOpen({ https: on, aliases: [{ name: "shop.example.net", https: "waiting_for_dns" }] }, names, now), false);
  assert.equal(dns.startsOpen({ https: on, aliases: [{ name: "www.example.com", https: "pending" }] }, names, now), false);
});

// ---- A certificate that has not renewed -------------------------------------------

const day = 24 * 60 * 60 * 1000;
const now = new Date("2026-12-11T12:00:00Z");
const ends = (ms) => ({ on: true, not_after: new Date(now.getTime() + ms).toISOString() });

test("the card also starts open once the certificate has missed its renewal: 14 days or fewer left", () => {
  const names = ["example.com"];
  for (const [ms, open] of [[10 * day, true], [14 * day, true], [14 * day + 60_000, false], [40 * day, false], [2 * 60 * 60 * 1000, true], [-day, true]]) {
    assert.equal(dns.startsOpen({ https: ends(ms), aliases: [] }, names, now), open, `${ms / day} days left`);
  }
  // A copied certificate starts open whatever its end, as before.
  assert.equal(dns.startsOpen({ https: { ...ends(60 * day), source: "copied" }, aliases: [] }, names, now), true);
});

// With certificates not set up on this server (certificatesNotSetUp in
// site-domains-api.ts: an alias the certificate does not cover reads "off")
// the panel cannot renew, so pointing the domain does not help: the card
// starts closed for a renewal missed, or a certificate that ended. A website
// with no certificate, or a copied one, still needs its domain pointed here
// for visitors to reach it at all, so the card starts open as before.
test("the card starts closed for a missed renewal when certificates are not set up on this server", () => {
  const names = ["example.com"];
  const off = [{ name: "www.example.com", https: "off" }];
  for (const ms of [10 * day, 14 * day, 2 * 60 * 60 * 1000, -day]) {
    assert.equal(dns.startsOpen({ https: ends(ms), aliases: off }, names, now, true), false, `${ms / day} days left, certificates off`);
    assert.equal(dns.startsOpen({ https: ends(ms), aliases: off }, names, now, false), true, `${ms / day} days left, certificates on`);
    assert.equal(dns.startsOpen({ https: ends(ms), aliases: off }, names, now), true, "certificates on unless the screen says otherwise");
  }
  assert.equal(dns.startsOpen({ https: { on: false, not_after: "" }, aliases: off }, names, now, true), true, "no certificate: the domain still has to point here");
  assert.equal(dns.startsOpen({ https: { ...ends(10 * day), source: "copied" }, aliases: off }, names, now, true), true, "copied: the website moved, its domain has to point here");
  assert.equal(dns.startsOpen({ https: ends(40 * day), aliases: off }, names, now, true), false);
  // Domains and SSL tells it by the read's only sign, as the notice does.
  const screen = read("../SiteDomains.tsx");
  assert.match(screen, /startsOpen\(site, names, new Date\(\), certificatesNotSetUp\(site\)\)/);
});

test("renewal missed: on, ending within 14 days and not yet ended, as Home's certificate not renewed", () => {
  assert.deepEqual(dns.renewalMissed(ends(10 * day), now), { until: new Date(now.getTime() + 10 * day), daysLeft: 10 });
  assert.equal(dns.renewalMissed(ends(14 * day), now).daysLeft, 14);
  assert.equal(dns.renewalMissed(ends(9.2 * day), now).daysLeft, 10, "rounded up");
  assert.equal(dns.renewalMissed(ends(2 * 60 * 60 * 1000), now).daysLeft, 1, "the last day is 1");
  for (const [https, why] of [[ends(14 * day + 60_000), "more than 14 days"], [ends(40 * day), "40 days"], [ends(0), "ends now: expired"], [ends(-day), "expired"],
    [{ on: false, not_after: "" }, "none"], [{ on: true, not_after: "" }, "no end date"], [{ on: true, not_after: "not a date" }, "unreadable"]]) {
    assert.equal(dns.renewalMissed(https, now), undefined, why);
  }
});

test("renewal missed: the threshold is Home's and the website Overview's", () => {
  const home = read("../shell/home-model.ts");
  const sitePage = read("./site-page.ts");
  assert.equal(dns.renewalOverdueDays, 14);
  assert.equal(Number(/export const renewalOverdueDays = (\d+);/.exec(home)?.[1]), dns.renewalOverdueDays, "shell/home-model.ts renewalOverdueDays");
  assert.equal(Number(/export const certificateWarningDays = (\d+);/.exec(sitePage)?.[1]), dns.renewalOverdueDays, "site-page.ts certificateWarningDays");
  // Home's item links to this tab, or to the website's Settings when its folder is the cause,
  // and words the cause with this notice's own words (home-model.test.mjs holds the sentences).
  assert.match(home, /certificate not renewed`[^\n]*action: folder \? \{ label: `Open \$\{siteTab\("settings"\)\.label\}`, to: sitePage\(c\.site, "settings"\) \} : \{ label: "Open Domains and SSL", to: sitePage\(c\.site, "domains"\) \}/);
  assert.match(home, /import \{[^}]*renewalNotice[^}]*\} from "\.\.\/lib\/dns-help";/);
  // The Overview cannot import this module (the tests that load site-page.ts
  // do not give it one), so it keeps a copy that site-page.test.mjs holds
  // equal to this notice's words, word for word.
  assert.doesNotMatch(sitePage, /The panel renews certificates 30 days before they end/);
  // The Overview's checklist and header warn by one rule (renewalOverdue);
  // website-view.test.mjs holds it to renewalMissed at the edges.
  assert.match(sitePage, /export function renewalOverdue\(/);
  assert.match(sitePage, /function httpsLine[^]*?if \(renewalOverdue\(https\.until, now\)\)/);
  assert.match(read("./website-view.ts"), /export function certificateFact[^]*?renewalOverdue\(state\.until, now\)/);
});

const notice = (change = {}) => dns.renewalNotice({ domain: "example.com", day: "22 Dec 2026", daysLeft: 10, copied: false, canCheck: true, address: v4, admin: true, ...change });
const all = (view) => [dns.plain(view.title), view.when, dns.plain(view.cause), dns.plain(view.next), view.go?.label ?? "", view.after ?? "", view.command ?? "", view.fill ?? ""].join("\n");
const narrowed = "journalctl -u sifruno --since -2d | grep 'acme: example.com'";

test("renewal missed: what happened, when it ends, the most common cause and the next step, the check below", () => {
  const admin = notice();
  assert.equal(admin.why, "dns");
  assert.equal(dns.plain(admin.title), "The certificate for example.com has not renewed");
  assert.deepEqual(admin.title[1], { name: "example.com" }, "the domain is kept apart for <bdi>");
  assert.equal(admin.when, "It ends on 22 Dec 2026, 10 days from now. The panel tries to renew from 30 days before the end, so every try since then has failed.");
  assert.equal(dns.plain(admin.cause), "The panel does not show why. The most common cause is that example.com no longer points at this server.");
  assert.equal(dns.plain(admin.next), "Next step: press Check now below to see where example.com points.");
  assert.deepEqual(admin.go, { label: "Go to Check now", to: "check" });
  assert.equal(admin.after, "If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate. If it already points here, something else stops the renewal; the panel's log on the server says what:");
  assert.equal(notice({ daysLeft: 1 }).when, "It ends on 22 Dec 2026, 1 day from now. The panel tries to renew from 30 days before the end, so every try since then has failed.");
  // Without the check (a login that may not use it), but with the address: the record.
  const record = notice({ canCheck: false });
  assert.equal(dns.plain(record.next), "Next step: check that example.com points at this server with the record below.");
  assert.deepEqual(record.go, { label: "Go to the record", to: "record" });
});

// The renewal loop tries a failed website again 6 hours after the try
// (retryEvery in internal/acme/acme.go; sslWhy in internal/wizard/runner.go
// says "within 6 hours"), so a day's wait is no step. After the account
// service refused to install what was issued (a changed folder), it waits
// a week (installRetryEvery, retryWait), and fixing the folder
// asks for nothing sooner (use-website-folder in internal/api/websites.go
// calls no Refresh): the sentence says both, so it is true after the fix.
test("renewal missed: the retry sentence promises 6 hours only where a week can follow a refused certificate", () => {
  assert.equal(dns.renewalRetry, "If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate.");
  for (const change of [{}, { admin: false }, { copied: true }, { canCheck: false }]) {
    assert.ok(notice(change).after.startsWith(dns.renewalRetry), JSON.stringify(change));
  }
  assert.equal(dns.folderRetry, "Then the panel tries again by itself, within a week.");
});

test("renewal missed: when Check now finds the domain pointing here, the notice already says what to do next", () => {
  const admin = notice();
  assert.match(admin.after, /If it already points here, something else stops the renewal; the panel's log on the server says what:$/);
  assert.equal(admin.command, narrowed, "the panel's own lines for this domain, from the last two days");
  const customer = notice({ admin: false, hostName: "HostLelo" });
  assert.equal(customer.after, "If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate. If it already points here, contact HostLelo (your host) now: only they can see why.");
  assert.equal(notice({ admin: false }).after, "If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate. If it already points here, contact your host now: only they can see why.");
  for (const change of [{}, { admin: false }, { copied: true }, { canCheck: false }, { canCheck: false, address: unknown }]) {
    assert.doesNotMatch(all(notice(change)), /within a day|every few hours|\bwait\b/i, JSON.stringify(change));
  }
});

test("renewal missed: the log command is narrowed to the domain's own lines", () => {
  // Every certificate line of the panel starts "acme: " and the website's
  // domain (internal/acme/acme.go), and the unit is sifruno.service.
  assert.equal(notice({ domain: "shop.example.net" }).command, "journalctl -u sifruno --since -2d | grep 'acme: shop.example.net'");
  assert.equal(notice({ copied: true }).command, narrowed);
  assert.equal(notice({ canCheck: false }).command, narrowed);
});

test("renewal missed: a certificate copied from the old server is not replaced yet", () => {
  const copied = notice({ copied: true });
  assert.equal(copied.when, "It ends on 22 Dec 2026, 10 days from now. It is the certificate copied from the old server, and the panel has not replaced it yet.");
  assert.equal(dns.plain(copied.cause), "The panel does not show why. The most common cause is that example.com still points at the old server.");
  assert.equal(dns.plain(copied.title), "The certificate for example.com has not renewed");
  assert.deepEqual(copied.go, { label: "Go to Check now", to: "check" });
});

// Finding 11: without this server's address the record below shows no
// value, so the step says why in the address note's own words.
test("renewal missed: without this server's address, the step says why the record has no value, in the address note's words", () => {
  const admin = notice({ canCheck: false, address: unknown });
  const why = dns.addressProblem(unknown, true);
  assert.equal(dns.plain(admin.next), `Next step: check that example.com points at this server. ${why.why} ${why.next}`);
  assert.doesNotMatch(dns.plain(admin.next), /with the record below/);
  assert.deepEqual(admin.go, { label: "Go to the record", to: "record" });
  const customer = notice({ canCheck: false, address: unknown, admin: false, hostName: "HostLelo" });
  const customerWhy = dns.addressProblem(unknown, false, "HostLelo");
  assert.equal(dns.plain(customer.next), `Next step: check that example.com points at this server. ${customerWhy.why} ${customerWhy.next}`);
  assert.match(dns.plain(customer.next), /Ask HostLelo \(your host\) for the address to use\.$/);
  assert.doesNotMatch(all(customer), /journalctl|on the server|as root|install\.sh|\blog\b/i);
});

// With an IPv6 address recorded, the record below has no value either: the
// step says why in the card's own words.
test("renewal missed: with an IPv6 address recorded, the step says why the record has no value", () => {
  const admin = notice({ canCheck: false, address: v6 });
  assert.equal(dns.plain(admin.next), `Next step: check that example.com points at this server. ${ipv6Admin.why} ${ipv6Admin.next}`);
  const customer = notice({ canCheck: false, address: v6, admin: false, hostName: "HostLelo" });
  const words = ipv6Customer("HostLelo (your host)", "HostLelo (your host)");
  assert.equal(dns.plain(customer.next), `Next step: check that example.com points at this server. ${words.why} ${words.next}`);
  assert.doesNotMatch(all(customer), /journalctl|on the server|as root|install\.sh|\blog\b/i);
});

for (const admin of [true, false]) {
  test(`renewal missed: ${admin ? "admin" : "customer"} can run a lookup but cannot compare against IPv6`, () => {
    const view = notice({ address: v6, admin, hostName: "HostLelo", canCheck: true });
    assert.doesNotMatch(all(view), /Check now/);
    assert.deepEqual(view.go, { label: "Go to the record", to: "record" });
    assert.match(dns.plain(view.next), /IPv4/);
    assert.ok(dns.plain(view.next).endsWith(admin ? ipv6Admin.next : ipv6Customer("HostLelo (your host)").next));
    if (!admin) assert.doesNotMatch(all(view), /installer|journalctl|--public-ip/);
  });
}

// Finding 1: with no certificate manager (installed without --acme-email)
// the panel never renews; the read says so only through an alias's https
// "off" (websiteAliases in internal/api/websites_domains.go).
test("renewal missed: with certificates not set up on this server, the admin is told to set them up, with the installer", () => {
  const admin = notice({ certificatesOff: true });
  assert.equal(admin.why, "certificates-off");
  assert.equal(dns.plain(admin.title), "The certificate for example.com has not renewed");
  assert.equal(admin.when, "It ends on 22 Dec 2026, 10 days from now.");
  assert.equal(dns.plain(admin.cause), "Certificates are not set up on this server, so the panel cannot renew it.");
  assert.equal(dns.plain(admin.next), "Next step: set up certificates on this server before then. The panel then renews it by itself.");
  assert.equal(admin.go, undefined, "nothing on this tab sets them up");
  // The installer again, with the options the server was installed with:
  // a run without them turns them off (docs/installation.md). The
  // one-line installer leaves no ./install.sh behind: the get.sh it
  // installs runs it (installerSteps below).
  assert.equal(admin.after, "On the server, run the installer again with the options it was installed with, adding an email address for certificates:");
  assert.equal(admin.command, "sudo bash /usr/local/lib/sifruno/bin/get.sh --version RELEASE -- OPTIONS --acme-email YOUR-ADDRESS");
  assert.equal(admin.fill, dns.certificatesSetUp.fill);
  assert.equal(admin.after, dns.certificatesSetUp.after);
  assert.equal(admin.command, dns.certificatesSetUp.command);
  assert.match(all(admin), /--acme-email/);
  // Whatever else is true, certificates being off is the cause.
  for (const change of [{}, { copied: true }, { canCheck: false }, { canCheck: false, address: unknown }, { folderChanged: true }]) {
    const view = notice({ ...change, certificatesOff: true });
    assert.equal(view.why, "certificates-off", JSON.stringify(change));
    assert.doesNotMatch(all(view), /30 days|every few hours|journalctl|within 6 hours|points at/i, JSON.stringify(change));
  }
});

// A customer's words name "your website's server", as its Home does.
test("renewal missed: with certificates not set up on this server, a customer is told only its host can set them up", () => {
  const customer = notice({ certificatesOff: true, admin: false, hostName: "HostLelo" });
  assert.equal(dns.plain(customer.cause), "Certificates are not set up on your website's server, so the panel cannot renew it.");
  assert.equal(dns.plain(customer.next), "Next step: contact HostLelo (your host) before then. Only HostLelo (your host) can set up certificates on your website's server.");
  assert.equal(dns.plain(notice({ certificatesOff: true, admin: false }).next), "Next step: contact your host before then. Only your host can set up certificates on your website's server.");
  assert.equal(dns.plain(customer.cause), dns.certificatesOffCause(dns.customerServer));
  assert.equal(customer.fill, undefined);
  assert.doesNotMatch(all(customer), /this server/);
  assert.equal(customer.go, undefined);
  assert.equal(customer.after, undefined);
  assert.equal(customer.command, undefined);
  assert.doesNotMatch(all(customer), /30 days|every few hours|journalctl|install\.sh|as root|--acme-email/i);
});

// Finding 2: while the website's folder is changed the account service
// refuses the new certificate, and the panel waits a week after a refused
// install (installRetryEvery in internal/acme/acme.go).
test("renewal missed: a changed website folder is the cause, with the step that fixes it", () => {
  const admin = notice({ folderChanged: true });
  assert.equal(admin.why, "folder-changed");
  assert.equal(admin.when, "It ends on 22 Dec 2026, 10 days from now. The panel tries to renew from 30 days before the end, so every try since then has failed.");
  assert.equal(dns.plain(admin.cause), "The website's folder was changed from inside the hosting account, so the panel cannot install a new certificate.");
  assert.equal(dns.plain(admin.next), "Next step: fix the folder on the website's Settings tab.");
  assert.deepEqual(admin.go, { label: "Go to Settings", to: "settings" });
  assert.equal(admin.after, "Then the panel tries again by itself, within a week.");
  assert.equal(admin.command, undefined);
  // A customer's step is the folder's own (folderChanged in site-page.ts):
  // Files renames or moves another folder to public_html, so one that was
  // only renamed or moved goes back; Files never changes public_html
  // itself, and only an admin can use the folder as it is now
  // (use-website-folder is adminOnly), so for the rest the customer
  // contacts its host, with what to tell them. One cause, one step: Home
  // and the Overview say the same.
  const customer = notice({ folderChanged: true, admin: false, hostName: "HostLelo", canFiles: true });
  assert.equal(customer.why, "folder-changed");
  assert.equal(dns.plain(customer.cause), "The website's folder, public_html, was renamed, replaced or removed, or its permissions changed, so the panel cannot install a new certificate.");
  assert.equal(dns.plain(customer.next), "Next step: if it was only renamed or moved, put it back in Files: move it to the home folder if it is inside another folder, then rename it to public_html. Otherwise, contact HostLelo (your host) before then, and tell them the website's folder, public_html, was changed.");
  assert.equal(dns.folderBack, "If it was only renamed or moved, put it back in Files: move it to the home folder if it is inside another folder, then rename it to public_html.");
  assert.deepEqual(customer.go, { label: "Go to Files", to: "files" });
  assert.equal(customer.after, "Then the panel tries again by itself, within a week.");
  // A login that cannot open Files: its host only, and no button.
  const noFiles = notice({ folderChanged: true, admin: false, hostName: "HostLelo" });
  assert.equal(dns.plain(noFiles.next), "Next step: contact HostLelo (your host) before then, and tell them the website's folder, public_html, was changed.");
  assert.equal(dns.plain(notice({ folderChanged: true, admin: false }).next), "Next step: contact your host before then, and tell them the website's folder, public_html, was changed.");
  assert.equal(noFiles.go, undefined, "no Files button");
  assert.doesNotMatch(all(noFiles), /\bFiles\b|put the old public_html back/);
  // The admin fixes it on Settings, whatever Files allows.
  assert.deepEqual(notice({ folderChanged: true, canFiles: true }).go, { label: "Go to Settings", to: "settings" });
  for (const change of [{}, { admin: false }, { copied: true }, { canCheck: false, address: unknown }]) {
    const view = notice({ ...change, folderChanged: true });
    assert.match(dns.plain(view.cause), /folder/, JSON.stringify(change));
    assert.doesNotMatch(all(view), /every few hours|within 6 hours|Check now|journalctl/i, JSON.stringify(change));
  }
  assert.doesNotMatch(all(customer), /Settings|on the server|as root|install\.sh|\blog\b/i);
});

// Finding 2: the renewal loop skips a website whose account is not active
// (Run in internal/acme/acme.go: `if !s.Active { continue }`), and the
// account service installs a certificate only on an active account
// (store_certificate.go), so for a suspended website, or one whose hosting
// account needs a check, DNS is no cause and no 6 hours are promised: the
// panel tries again once it runs again. Certificates not set up stay the
// cause before it, as nothing renews then.
test("renewal missed: a suspended website, or one that needs a check, is renewed once it runs again", () => {
  const suspended = notice({ state: "suspended" });
  assert.equal(suspended.why, "suspended");
  assert.equal(suspended.when, "It ends on 22 Dec 2026, 10 days from now.", "no try has failed: the panel has not tried");
  assert.equal(dns.plain(suspended.cause), "The website is suspended, and the panel renews certificates only for websites that are running.");
  assert.equal(dns.plain(suspended.next), "Next step: resume the website on its Settings tab before then.");
  assert.deepEqual(suspended.go, { label: "Go to Settings", to: "settings" });
  assert.equal(suspended.after, "Once it runs again, the panel tries to renew it by itself.");
  assert.equal(suspended.command, undefined);
  const check = notice({ state: "recovery_required" });
  assert.equal(check.why, "needs-check");
  assert.equal(check.when, "It ends on 22 Dec 2026, 10 days from now.");
  assert.equal(dns.plain(check.cause), "The hosting account needs a check, and until then the panel does not renew the website's certificate.");
  assert.equal(dns.plain(check.next), "Next step: check the hosting account before then; the website's Settings tab says what it needs.");
  assert.deepEqual(check.go, { label: "Go to Settings", to: "settings" });
  assert.equal(check.after, "Once it is checked, the panel tries to renew it by itself.");
  // A customer cannot resume or check it: its host can, by name.
  const customer = notice({ state: "suspended", admin: false, hostName: "HostLelo" });
  assert.equal(dns.plain(customer.cause), dns.plain(suspended.cause));
  assert.equal(dns.plain(customer.next), "Next step: contact HostLelo (your host) before then. Only HostLelo (your host) can resume it.");
  assert.equal(customer.go, undefined);
  assert.equal(customer.after, suspended.after);
  const customerCheck = notice({ state: "recovery_required", admin: false });
  assert.equal(dns.plain(customerCheck.next), "Next step: contact your host before then. Only your host can run that check.");
  assert.equal(customerCheck.go, undefined);
  assert.equal(customerCheck.after, check.after);
  for (const state of ["suspended", "recovery_required"]) for (const change of [{}, { admin: false }, { copied: true }, { canCheck: false, address: unknown }, { folderChanged: true }]) {
    const view = notice({ ...change, state });
    assert.equal(view.why, state === "suspended" ? "suspended" : "needs-check", `${state} ${JSON.stringify(change)}`);
    assert.doesNotMatch(all(view), /6 hours|most common cause|points at|every try|Check now|journalctl|public_html|\bFiles\b/i, `${state} ${JSON.stringify(change)}`);
    assert.equal(notice({ ...change, state, certificatesOff: true }).why, "certificates-off", "certificates not set up come first");
  }
  // An active website keeps the causes it had.
  assert.equal(notice({ state: "active" }).why, "dns");
  assert.equal(notice({ state: "active", folderChanged: true }).why, "folder-changed");
});

test("renewal missed: a customer is told to contact its host, never sent to the server", () => {
  const customer = notice({ admin: false });
  assert.equal(customer.command, undefined);
  for (const change of [{}, { copied: true }, { canCheck: false }, { canCheck: false, address: unknown }, { hostName: "HostLelo" }, { certificatesOff: true }, { folderChanged: true }, { state: "suspended" }, { state: "recovery_required" }]) {
    const text = all(notice({ ...change, admin: false }));
    assert.doesNotMatch(text, /journalctl|on the server|as root|install\.sh|\blog\b/i, JSON.stringify(change));
  }
});

test("renewal missed: the words follow the glossary and invent no reason", () => {
  for (const admin of [false, true]) for (const copied of [false, true]) for (const canCheck of [false, true]) for (const state of [{}, { certificatesOff: true }, { folderChanged: true }, { address: unknown }, { state: "suspended" }, { state: "recovery_required" }]) {
    const view = notice({ admin, copied, canCheck, hostName: "HostLelo", ...state });
    for (const text of [dns.plain(view.title), view.when, dns.plain(view.cause), dns.plain(view.next), view.go?.label ?? "", view.after ?? ""]) {
      assert.doesNotMatch(text, /\bsites?\b|SSL certificate|TLS certificate|whoever runs|hosting provider|\bACME\b|Let's Encrypt|rate limit|challenge/i, text);
    }
    // The API does not say why a renewal failed: a cause the page cannot
    // read from it is said as the most common one, never as the reason.
    if (view.why === "dns") assert.match(dns.plain(view.cause), /^The panel does not show why\. The most common cause is /);
  }
});

test("point_to is read only in the form the API sends", () => {
  assert.deepEqual(dns.parsePointTo({ type: "A", address: "198.51.100.7" }), { type: "A", address: "198.51.100.7" });
  assert.deepEqual(dns.parsePointTo({ type: "AAAA", address: "2001:db8::10" }), { type: "AAAA", address: "2001:db8::10" });
  for (const bad of [undefined, null, [], "203.0.113.10", { type: "A" }, { type: "A", address: "1.2.3" }, { type: "A", address: "999.1.1.1" }, { type: "AAAA", address: "2001:DB8::10" }, { type: "AAAA", address: "fe80::1%eth0" }, { type: "MX", address: "203.0.113.10" }]) {
    assert.equal(dns.parsePointTo(bad), undefined, JSON.stringify(bad));
  }
});

test("the card agrees with the Email page and links to the section it means", () => {
  const source = read("./email-page.ts");
  // The sections the links name exist, under the headings the card points at.
  assert.match(source, /id: "email-dns",\s*heading: "Before you point your domain here"/);
  assert.match(source, /id: "email-dns-admin",\s*heading: "Before a domain points here"/);
  // The page says the same: the MX record can name the domain or an alias
  // (CNAME) of it, and this server takes mail only where email is on.
  assert.match(source, /names your domain itself \(such as example\.com\), or a name that is an alias \(CNAME\) of it/);
  assert.match(source, /This server takes mail only for a website whose email is on here/);
  // The card leaves DKIM, DMARC and SPF to the Email page.
  for (const admin of [false, true]) assert.doesNotMatch(JSON.stringify(dns.emailCheck(admin)), /DKIM|DMARC|SPF/);
});

test("the address rule is the API's: the panel shows only what the server sent", () => {
  const go = readFileSync(new URL("../../../internal/api/websites_domains.go", import.meta.url), "utf8");
  assert.match(go, /json:"type" enum:"A,AAAA"/);
  assert.match(go, /json:"address"/);
  // An IPv6 address the panel was given still comes as AAAA (websitePointTo;
  // a move's cutover names AAAA for it too, dnsType in migrate.go). The Go
  // side is left as it is, so the card shows the problem (above).
  assert.match(go, /return &WebsitePointTo\{Type: "AAAA", Address: a\.String\(\)\}/);
  const migrate = readFileSync(new URL("../../../internal/wizard/migrate.go", import.meta.url), "utf8");
  assert.match(migrate, /if strings\.Contains\(address, ":"\) \{\n\t\treturn "AAAA"/);
  // How an admin sets it: the installer's --public-ip becomes --dns-ip.
  const install = readFileSync(new URL("../../../scripts/install/install.sh", import.meta.url), "utf8");
  assert.match(install, /remote="\$remote --dns-ip \$PUBLIC_IP"/);
  assert.match(install, /run install\.sh again with --public-ip ADDR/);
  // The installer now refuses an IPv6 --public-ip, so the steps ask for IPv4.
  assert.match(install, /die "--public-ip is an IPv6 address: \$PUBLIC_IP"/);
});

// How an admin sets up certificates, in the installer's and the guide's
// words: --acme-email turns on website certificates; the options of the
// last run are kept in /etc/sifruno/install-options; a run without them
// turns them off; and Let's Encrypt refuses an address at example.com, on
// which the installer stops, so the address is a placeholder.
test("installer help keeps every placeholder and saved option in command order without changing desktop text", () => {
  for (const step of [dns.certificatesSetUp, dns.publicIpSetUp, dns.panelNameSetUp]) {
    const rows = dns.installerRows(step.fill);
    assert.deepEqual(rows.map(row => row.label), step.command.match(/\b[A-Z][A-Z-]+\b/g));
    assert.deepEqual(rows[1].examples, [
      "panel_host=NAME is --panel-host NAME,",
      "acme_email=ADDRESS is --acme-email ADDRESS,",
      "public_ip=ADDRESS is --public-ip ADDRESS,",
      "firewall=no is --no-firewall.",
    ]);
    assert.equal(rows[1].command, "sudo cat /etc/sifruno/install-options");
    assert.equal(rows.flatMap(row => [row.label + ":", row.description, row.command, row.intro, ...row.examples, row.note]).filter(Boolean).join(" "), step.fill);
  }
});

test("setting up certificates: the installer again, with the options it was installed with and --acme-email", () => {
  const install = readFileSync(new URL("../../../scripts/install/install.sh", import.meta.url), "utf8");
  const guide = readFileSync(new URL("../../../docs/installation.md", import.meta.url), "utf8");
  assert.match(install, /readonly INSTALL_OPTIONS=\/etc\/sifruno\/install-options/);
  assert.match(install, /--acme-email ADDR {3}contact address for Let's Encrypt\. It turns on website\n\s+certificates/);
  assert.match(guide, /A run without them installs the release as if they had never been given: the panel answers on loopback only instead of on its host name and port 8443, Let's Encrypt is off/);
  assert.match(guide, /Let's Encrypt refuses addresses at example\.com/);
  assert.ok(dns.certificatesSetUp.after.includes("the options it was installed with"));
  assert.equal(dns.certificatesSetUp.command, "sudo bash /usr/local/lib/sifruno/bin/get.sh --version RELEASE -- OPTIONS --acme-email YOUR-ADDRESS");
  // Only --acme-email turns website certificates on (panel_unit in
  // install.sh): the step adds nothing else, so nothing that changes who
  // can reach the panel, such as a --panel-host of an example name.
  assert.doesNotMatch(dns.certificatesSetUp.command, /--panel-host|--public-ip|--no-firewall|example\.com/);
  assert.match(install, /if \[ -n "\$ACME_EMAIL" \]; then\n\s+remote="\$remote --acme-email \$ACME_EMAIL"/);
  // The address: one the admin reads, at a domain it owns, as the installer and the guide say.
  assert.ok(dns.certificatesSetUp.fill.endsWith("YOUR-ADDRESS: an email address you read, at a domain you own. Let's Encrypt refuses addresses at example.com."));
  assert.match(install, /Type an address you read, at a domain you own/);
});

// Running the installer again: the one-line installer, the guide's main
// way, runs install.sh from a folder it removes (get.sh), and installs
// get.sh, not install.sh (PROGRAMS); the guide updates from the command
// line with that get.sh, --version and install.sh's options after "--".
// install-options holds key=value lines, as sifruno-update reads them, on
// a server installed since that file.
test("the installer again: the get.sh on the server, with the release, the options it was installed with and the one that changes", () => {
  const install = readFileSync(new URL("../../../scripts/install/install.sh", import.meta.url), "utf8");
  const get = readFileSync(new URL("../../../scripts/install/get.sh", import.meta.url), "utf8");
  const update = readFileSync(new URL("../../../scripts/install/sifruno-update", import.meta.url), "utf8");
  const guide = readFileSync(new URL("../../../docs/installation.md", import.meta.url), "utf8");
  // No ./install.sh on a server installed the main way.
  assert.match(get, /WORK="\$\(mktemp -d /);
  assert.match(get, /rm -rf -- "\$WORK"/);
  const programs = /^readonly PROGRAMS=\(([^)]*)\)$/m.exec(install)?.[1].split(/\s+/) ?? [];
  assert.ok(programs.includes("get.sh") && !programs.includes("install.sh"), programs.join(" "));
  assert.match(install, /readonly PREFIX=\/usr\/local\/lib\/sifruno\nreadonly BIN_DIR="\$PREFIX\/bin"/);
  assert.match(update, /^readonly GET=\/usr\/local\/lib\/sifruno\/bin\/get\.sh$/m);
  assert.match(update, /"\$GET" --version "\$TAG" -- /);
  // The guide's command line, and its sudo.
  assert.match(guide, /sudo bash get\.sh --version v1\.3\.0 -- --panel-host panel\.example\.com --acme-email YOUR-ADDRESS/);
  assert.match(guide, /`\/usr\/local\/lib\/sifruno\/bin\/sifruno --version` prints the release this server runs/);
  // What install-options holds, and how each line becomes an option.
  for (const [key, option] of [["panel_host", "--panel-host"], ["acme_email", "--acme-email"], ["public_ip", "--public-ip"]]) {
    assert.match(install, new RegExp(`printf '${key}=%s\\\\n'`), key);
    assert.match(update, new RegExp(`${key}\\) INSTALL_OPTIONS\\+=\\(${option} "\\$value"\\)`), key);
  }
  assert.match(install, /echo "firewall=no"/);
  assert.match(update, /INSTALL_OPTIONS\+=\(--no-firewall\)/);
  assert.match(guide, /A server installed before that file existed has none/);
  const steps = { certificates: dns.certificatesSetUp, address: dns.publicIpSetUp, panel: dns.panelNameSetUp };
  for (const [name, step] of Object.entries(steps)) {
    assert.match(step.command, /^sudo bash \/usr\/local\/lib\/sifruno\/bin\/get\.sh --version RELEASE -- OPTIONS --[a-z]/, name);
    assert.ok(step.after.startsWith("On the server, run the installer again with the options it was installed with"), name);
    assert.ok(step.after.endsWith(":"), name);
    assert.doesNotMatch(`${step.after} ${step.command} ${step.fill}`, /\.\/install\.sh|as root|you@example|\(\/etc\/sifruno\/install-options lists them\)/, name);
    // Every capitalised word of the command is said in fill.
    for (const word of step.command.match(/\b[A-Z][A-Z-]+[A-Z]\b/g)) assert.ok(step.fill.includes(`${word}: `), `${name}: ${word}`);
    assert.ok(step.fill.startsWith("RELEASE: the release this server runs, as Updates shows it, such as v1.3.0. OPTIONS: the options it was installed with, or nothing if there were none. sudo cat /etc/sifruno/install-options shows them, one key=value line each: panel_host=NAME is --panel-host NAME, acme_email=ADDRESS is --acme-email ADDRESS, public_ip=ADDRESS is --public-ip ADDRESS, firewall=no is --no-firewall. A server installed before that file has none: give the options you installed it with."), name);
  }
  // Copied as shown, it stops before it changes anything: install.sh refuses each placeholder value.
  const email = new RegExp(/\[\[ "\$ACME_EMAIL" =~ (\^.*?\$) \]\]/.exec(install)[1]);
  assert.ok(email.test("admin@example.net") && !email.test("YOUR-ADDRESS"));
  assert.match(install, /if \[ -n "\$PUBLIC_IP" \] && ! public_ip_literal "\$PUBLIC_IP"; then/);
  assert.equal(dns.panelNameSetUp.command, "sudo bash /usr/local/lib/sifruno/bin/get.sh --version RELEASE -- OPTIONS --panel-host PANEL-NAME --acme-email YOUR-ADDRESS");
});

// Whether certificates are not set up on this server: the server says it
// (certificates_set_up, the same for every website); a server before the
// field marks an alias a certificate does not cover "off" only then.
test("certificates not set up: the server's word, else an alias that says off; over a list, any website tells it for all", () => {
  assert.equal(dns.certificatesOffFor({ certificates_set_up: false, aliases: [] }), true);
  assert.equal(dns.certificatesOffFor({ certificates_set_up: true, aliases: [{ https: "off" }] }), false, "the server's word wins");
  assert.equal(dns.certificatesOffFor({ aliases: [{ https: "off" }] }), true, "an older server: its aliases");
  assert.equal(dns.certificatesOffFor({ aliases: [{ https: "on" }, { https: "pending" }] }), false);
  assert.equal(dns.certificatesOffFor({ aliases: [] }), false, "an older server with no alias cannot tell");
  assert.equal(dns.certificatesOffOn([{ certificates_set_up: true, aliases: [] }, { certificates_set_up: false, aliases: [] }]), true);
  assert.equal(dns.certificatesOffOn([{ certificates_set_up: true, aliases: [] }]), false);
  assert.equal(dns.certificatesOffOn([{ aliases: [] }, { aliases: [{ https: "off" }] }]), true);
  assert.equal(dns.certificatesOffOn([]), false);
});

// ---- Check now ----------------------------------------------------------------

const here = { name: "example.com", state: "points_here", addresses: ["203.0.113.10"] };
const partly = { name: "example.com", state: "partly_here", addresses: ["203.0.113.10", "2001:db8::99"] };
const elsewhere = { name: "www.example.com", state: "points_elsewhere", addresses: ["198.51.100.7", "198.51.100.8"] };
const none = { name: "www.example.com", state: "no_record", addresses: [] };
const timedOut = { name: "example.com", state: "not_checked", addresses: ["203.0.113.10"], problem: "timeout", technical: "AAAA record: lookup example.com.: i/o timeout" };
const failed = { name: "www.example.com", state: "not_checked", addresses: [], problem: "failed", technical: "A record: lookup www.example.com.: server misbehaving" };

// The address the server compared with (the check's point_to).
const ours = { type: "A", address: "203.0.113.10" };
const ours6 = { type: "AAAA", address: "2001:db8::10" };
const partlyV4 = { name: "example.com", state: "partly_here", addresses: ["198.51.100.7", "203.0.113.10"] };
const partlyBoth = { name: "example.com", state: "partly_here", addresses: ["198.51.100.7", "203.0.113.10", "2001:db8::99"] };
const partlyTwoV6 = { name: "example.com", state: "partly_here", addresses: ["203.0.113.10", "2001:db8::98", "2001:db8::99"] };
const elsewhereV6 = { name: "www.example.com", state: "points_elsewhere", addresses: ["2001:db8::99"] };
const elsewhereBoth = { name: "www.example.com", state: "points_elsewhere", addresses: ["198.51.100.7", "2001:db8::99"] };
const partlyBothPlural = { name: "example.com", state: "partly_here", addresses: ["198.51.100.7", "198.51.100.8", "203.0.113.10", "2001:db8::98", "2001:db8::99"] };
const elsewhereBothPlural = { name: "www.example.com", state: "points_elsewhere", addresses: ["198.51.100.7", "198.51.100.8", "2001:db8::98", "2001:db8::99"] };
// Answers to a check against this server's recorded IPv6 address.
const here6 = { name: "example.com", state: "points_here", addresses: ["2001:db8::10"] };
const partly6 = { name: "example.com", state: "partly_here", addresses: ["203.0.113.7", "2001:db8::10"] };
const elsewhere6 = { name: "www.example.com", state: "points_elsewhere", addresses: ["203.0.113.7"] };
const partlyWords = { why: "It has this server's address and another one, so some visitors still reach the other server.", next: "Remove the records that give another address, or change them to this server's address." };
const elsewhereWords = { why: "Its address is not this server's.", next: "Set the record shown above, and remove or change the records that give another address." };
const result = (name, words) => ({ tone: "warning", label: name.state === "partly_here" ? "Points here and somewhere else" : "Points somewhere else", addressesLead: "DNS gave:", addresses: name.addresses, ...words });

test("check now: each state, in words, beside its record", () => {
  for (const admin of [false, true]) {
    assert.deepEqual(dns.checkResult(here, admin, undefined, ours), { tone: "success", label: "Points here", addressesLead: "", addresses: [], why: "", next: "" });
    assert.deepEqual(dns.checkResult(partlyV4, admin, undefined, ours), result(partlyV4, partlyWords));
    assert.deepEqual(dns.checkResult(elsewhere, admin, undefined, ours), result(elsewhere, elsewhereWords));
    assert.deepEqual(dns.checkResult(none, admin, undefined, ours), { tone: "warning", label: "No record yet", addressesLead: "", addresses: [], why: "DNS has no address for this name yet.", next: "Add the record shown above." });
  }
});

// An AAAA record cannot hold this server's IPv4 address, so "change them to
// this server's address" cannot be done for it. Websites are served over
// IPv4 only, so with an A record to set, an IPv6 address DNS gave sends
// visitors on IPv6 there: the step is to remove the AAAA record. Browsers
// fall back to IPv4, so they "may not" reach the website. Other IPv4
// addresses keep their own step, "A record" or "A records" by their count
// (finding 5). The server lists IPv4 first, so a list with no IPv4 address
// means the name has no A record.
test("check now: an AAAA record beside an A record: visitors on IPv6 go there, and the step is to remove it", () => {
  for (const admin of [false, true]) for (const hostName of [undefined, "HostLelo"]) {
    assert.deepEqual(dns.checkResult(partly, admin, hostName, ours), result(partly, {
      why: "Visitors on IPv6 are sent to the address in its AAAA record, but this server serves websites over IPv4 only, so they may not reach the website here.",
      next: "Remove the AAAA record for this name where you manage the domain's DNS.",
    }));
    assert.deepEqual(dns.checkResult(partlyTwoV6, admin, hostName, ours), result(partlyTwoV6, {
      why: "Visitors on IPv6 are sent to the addresses in its AAAA records, but this server serves websites over IPv4 only, so they may not reach the website here.",
      next: "Remove the AAAA records for this name where you manage the domain's DNS.",
    }));
    assert.deepEqual(dns.checkResult(partlyBoth, admin, hostName, ours), result(partlyBoth, {
      why: "It has this server's address and another IPv4 address, so some visitors still reach another server. Visitors on IPv6 are sent to the address in its AAAA record, but this server serves websites over IPv4 only.",
      next: "Remove the AAAA record for this name. Remove the A record that gives another address too, or change it to this server's address.",
    }));
    assert.deepEqual(dns.checkResult(partlyBothPlural, admin, hostName, ours), result(partlyBothPlural, {
      why: "It has this server's address and other IPv4 addresses, so some visitors still reach another server. Visitors on IPv6 are sent to the addresses in its AAAA records, but this server serves websites over IPv4 only.",
      next: "Remove the AAAA records for this name. Remove the A records that give another address too, or change them to this server's address.",
    }));
    assert.deepEqual(dns.checkResult(elsewhereV6, admin, hostName, ours), result(elsewhereV6, {
      why: "It has no A record, and visitors on IPv6 are sent to the address in its AAAA record. This server serves websites over IPv4 only.",
      next: "Add the A record shown above, and remove the AAAA record.",
    }));
    assert.deepEqual(dns.checkResult(elsewhereBoth, admin, hostName, ours), result(elsewhereBoth, {
      why: "Its address is not this server's. Visitors on IPv6 are sent to the address in its AAAA record, but this server serves websites over IPv4 only.",
      next: "Set the record shown above, and remove or change the A record that gives another address. Remove the AAAA record too.",
    }));
    assert.deepEqual(dns.checkResult(elsewhereBothPlural, admin, hostName, ours), result(elsewhereBothPlural, {
      why: "Its address is not this server's. Visitors on IPv6 are sent to the addresses in its AAAA records, but this server serves websites over IPv4 only.",
      next: "Set the record shown above, and remove or change the A records that give another address. Remove the AAAA records too.",
    }));
    // Other IPv4 addresses only: the words as they were.
    assert.deepEqual(dns.checkResult(partlyV4, admin, hostName, ours), result(partlyV4, partlyWords));
    assert.deepEqual(dns.checkResult(elsewhere, admin, hostName, ours), result(elsewhere, elsewhereWords));
  }
  // "Points here" is this server's IPv4 address alone (the server's rule,
  // held below), so it says nothing more.
  assert.deepEqual(dns.checkResult(here, false, undefined, ours), { tone: "success", label: "Points here", addressesLead: "", addresses: [], why: "", next: "" });
});

// Without the address compared with, the words are as they were.
test("check now: with no address to compare with, the words are as they were", () => {
  assert.deepEqual(dns.checkResult(partly, true), result(partly, partlyWords));
  assert.deepEqual(dns.checkResult(elsewhereV6, false), result(elsewhereV6, elsewhereWords));
});

// Finding 1: with an IPv6 address recorded the server compares DNS with an
// address no website is served on, and the panel has no IPv4 address, so
// no answer can say the name points here. "Points here" was green for a
// name whose AAAA record held that IPv6 address. Now a name with addresses
// says the panel cannot tell, a name with none has no record yet, and both
// give the card's next step. A lookup that failed keeps its own words.
const cannotWhy = { admin: "This server's recorded public address is IPv6, and websites are served over IPv4 only, so the panel cannot tell whether this name reaches the website here.",
  customer: (start = "Your host") => `${start} has not set this server's IPv4 address, so the panel cannot tell whether this name reaches the website here.` };
test("check now: with an IPv6 address recorded, nothing says points here; each name says the panel cannot tell, with the card's next step", () => {
  for (const name of [here6, partly6, elsewhere6]) {
    const admin = dns.checkResult(name, true, "HostLelo", ours6);
    assert.deepEqual(admin, { tone: "neutral", label: "Cannot be compared", addressesLead: "DNS gave:", addresses: name.addresses, why: cannotWhy.admin, next: ipv6Admin.next }, name.state);
    const customer = dns.checkResult(name, false, "HostLelo", ours6);
    assert.deepEqual(customer, { tone: "neutral", label: "Cannot be compared", addressesLead: "DNS gave:", addresses: name.addresses, why: cannotWhy.customer("HostLelo (your host)"), next: "Ask HostLelo (your host) for the address to use." }, name.state);
    assert.equal(dns.checkResult(name, false, undefined, ours6).why, cannotWhy.customer());
    for (const result of [admin, customer]) assert.notEqual(result.tone, "success");
  }
  assert.deepEqual(dns.checkResult(none, true, undefined, ours6), { tone: "warning", label: "No record yet", addressesLead: "", addresses: [], why: "DNS has no address for this name yet.", next: ipv6Admin.next });
  assert.deepEqual(dns.checkResult(none, false, undefined, ours6), { tone: "warning", label: "No record yet", addressesLead: "", addresses: [], why: "DNS has no address for this name yet.", next: "Ask your host for the address to use." });
  assert.deepEqual(dns.checkResult(timedOut, true, undefined, ours6), dns.checkResult(timedOut, true));
  // What the live region says: no "Points here" either.
  assert.equal(dns.checkSummary([here6, none], ours6), "Checked just now from this server. example.com: Cannot be compared. www.example.com: No record yet.");
  assert.equal(dns.checkSummary([here], ours), "Checked just now from this server. example.com: Points here.");
});

test("check now: the record line is given the address the server compared with", () => {
  const card = read("../components/dns-help.tsx");
  assert.match(card, /checkResult\(name, admin, hostName, pointTo\)/);
  assert.match(card, /<CheckedLine name=\{answer\} pointTo=\{dns\.check\.point_to\}/);
  // The live region too, so it never says "Points here" for an IPv6 address.
  assert.match(card, /setSaid\(checkSummary\(check\.names, check\.point_to\)\)/);
  // No type note offers AAAA.
  assert.doesNotMatch(card, /typeNote/);
});

// What the words above rely on, from internal/api/dns_check.go: a name
// points here only when this server's address is its only one, and the
// addresses are sorted, IPv4 first (netip's Compare), before the list is
// cut at 16.
test("check now: points here is this server's address alone, and IPv4 comes first: the server's rule", () => {
  const go = readFileSync(new URL("../../../internal/api/dns_check.go", import.meta.url), "utf8");
  assert.match(go, /case here && len\(found\) == 1:\n\t\t\tentry\.State = dnsPointsHere\n\t\tcase here:\n\t\t\tentry\.State = dnsPartlyHere/);
  assert.match(go, /slices\.SortFunc\(found, func\(x, y netip\.Addr\) int \{ return x\.Compare\(y\) \}\)[^]*?found\[:min\(len\(found\), dnsCheckAddresses\)\]/);
  // The web server's listeners are IPv4 ("*"), on 80 and 443.
  const web = readFileSync(new URL("../../../internal/hostaccounts/web.go", import.meta.url), "utf8");
  assert.match(web, /\{Name: "http", Address: "\*", Port: 80\}/);
  assert.match(web, /\{Name: "https", Address: "\*", Port: 443, Secure: true/);
});

test("check now: a name that could not be checked says why; the admin checks the server, a customer asks its host", () => {
  const admin = dns.checkResult(timedOut, true);
  assert.deepEqual(admin, { tone: "neutral", label: "Could not be checked", addressesLead: "DNS gave:", addresses: ["203.0.113.10"], why: "DNS did not answer within a few seconds.", next: "Check again in a minute. If it keeps failing, check that this server can look up names: its DNS servers are set in /etc/resolv.conf.", technical: timedOut.technical });
  assert.equal(dns.checkResult(failed, true).why, "This server could not look the name up.");
  assert.equal(dns.checkResult(failed, false).next, "Check again in a minute. If it keeps failing, contact your host.");
  assert.equal(dns.checkResult(failed, false, "HostLelo").next, "Check again in a minute. If it keeps failing, contact HostLelo (your host).");
  assert.equal(dns.checkResult(failed, false).technical, failed.technical);
  // A customer is never sent to the server.
  for (const name of [here, partly, partlyV4, partlyBoth, partlyBothPlural, partlyTwoV6, elsewhere, elsewhereV6, elsewhereBoth, elsewhereBothPlural, here6, partly6, elsewhere6, none, timedOut, failed]) {
    for (const hostName of [undefined, "HostLelo"]) for (const pointTo of [undefined, ours, ours6]) {
      const result = dns.checkResult(name, false, hostName, pointTo);
      assert.doesNotMatch(`${result.label} ${result.why} ${result.next}`, /resolv\.conf|install\.sh|--public-ip|--dns-ip|as root|whoever runs|on the server/i, name.state);
      if (name.state !== "not_checked") assert.doesNotMatch(`${result.label} ${result.why} ${result.next}`, serverWords, name.state);
    }
  }
});

test("check now: what the live region says, when and from where, and why not yet is normal", () => {
  assert.equal(dns.checkSummary([here, none]), "Checked just now from this server. example.com: Points here. www.example.com: No record yet.");
  assert.equal(dns.checkedWhen("14:05"), "Checked from this server at 14:05.");
  assert.equal(dns.checkTiming([here, { ...here, name: "www.example.com" }]), "This is what DNS tells this server. Other places can see an older answer for a few hours after a change.");
  for (const other of [partly, elsewhere, none, timedOut]) {
    assert.equal(dns.checkTiming([here, other]), "A change can take a few hours to be seen everywhere, so “not yet” right after a change is normal. Check again later.");
  }
  assert.equal(dns.checkLabel, "Check now");
  assert.equal(dns.checkingLabel, "Checking…");
  assert.equal(dns.checkIntro, "See where these names point right now.");
  assert.equal(dns.checkNamesChanged, "This website's domains changed after the page read them. Reload the page, then check again.");
});

test("check now: the words follow the glossary and keep the server's parts under Technical details", () => {
  const sentences = [dns.checkIntro, dns.checkNamesChanged, dns.checkedWhen("14:05"), dns.checkTiming([here]), dns.checkTiming([none]), dns.checkSummary([here, elsewhere, none, timedOut])];
  for (const name of [here, partly, partlyV4, partlyBoth, partlyBothPlural, partlyTwoV6, elsewhere, elsewhereV6, elsewhereBoth, elsewhereBothPlural, here6, partly6, elsewhere6, none, timedOut, failed]) {
    for (const pointTo of [undefined, ours, ours6]) for (const admin of [false, true]) {
      const result = dns.checkResult(name, admin, "HostLelo", pointTo);
      sentences.push(result.label, result.why, result.next);
    }
  }
  for (const address of [v4, v6, unknown, unread]) for (const admin of [false, true]) for (const names of [[], ["www.example.com"]]) {
    const view = dns.dnsHelp({ domain: "example.com", names, address, admin, hostName: "HostLelo" });
    sentences.push(view.otherType, view.address?.why, view.address?.next, dns.unknownValue);
  }
  for (const text of sentences.filter(Boolean)) {
    // GLOSSARY: Website, not site; Your host, not whoever runs this server.
    assert.doesNotMatch(text, /\bsites?\b|whoever runs this server|hosting provider/i, text);
    assert.doesNotMatch(text, /nxdomain|servfail|resolver|\bbroker\b/i, text);
  }
});

// The same check's answer for a zone hosted here: does the domain use the
// zone's own name servers, and do those lead to this server.
const nsHere = (name) => ({ name, state: "points_here", addresses: ["203.0.113.10"] });
const zoneNs = { state: "points_here", expected: ["ns1.host.test", "ns2.host.test"], found: ["ns1.host.test", "ns2.host.test"], addresses: [nsHere("ns1.host.test"), nsHere("ns2.host.test")] };
const nsStates = [
  zoneNs,
  { ...zoneNs, state: "partly_here", found: ["ns1.host.test"] },
  { ...zoneNs, state: "partly_here", found: ["ns1.host.test", "ns1.old.example"] },
  { ...zoneNs, state: "points_elsewhere", found: ["ns1.old.example"] },
  { ...zoneNs, state: "no_record", found: [] },
  { ...zoneNs, state: "not_checked", found: [], problem: "timeout", technical: "NS record: lookup example.com. on 192.0.2.53:53: i/o timeout" },
  { ...zoneNs, state: "not_checked", found: [], problem: "failed", technical: "NS record: lookup example.com.: server misbehaving" },
];
const nsAstray = [
  { name: "ns1.host.test", state: "no_record", addresses: [] },
  { name: "ns1.host.test", state: "points_elsewhere", addresses: ["198.51.100.7"] },
  { name: "ns1.host.test", state: "partly_here", addresses: ["198.51.100.7", "203.0.113.10"] },
  { name: "ns1.host.test", state: "not_checked", addresses: [], problem: "timeout", technical: "A record: lookup ns1.host.test.: i/o timeout" },
];

test("name servers: each state says what DNS gives, why it matters and what to set at the registrar", () => {
  const result = (servers, admin = true) => dns.nameServersResult(servers, "example.com", ours, admin, "HostLelo");
  assert.deepEqual(nsStates.map((s) => result(s).label), ["The domain uses these name servers", "The domain does not use all of these name servers", "The domain uses other name servers too", "The domain uses other name servers", "No name servers found", "Could not be checked", "Could not be checked"]);
  assert.deepEqual(nsStates.map((s) => result(s).tone), ["success", "warning", "warning", "warning", "warning", "neutral", "neutral"]);
  for (const s of nsStates) {
    const r = result(s);
    // Only the right answer needs no step, and only a wrong one lists names.
    assert.equal(r.why === "" && r.next === "", s.state === "points_here", r.label);
    assert.deepEqual(r.found, ["partly_here", "points_elsewhere"].includes(s.state) ? s.found : [], r.label);
    assert.equal(r.technical, s.technical);
    assert.equal(r.astray.length, 0);
  }
  // Changing the registrar without the mail records would lose email.
  assert.match(result(nsStates[3]).next, /email \(MX\)[^]*Then set the name servers above/);
});

test("name servers: a DS record that does not fit goes first, and is why they could not be looked up", () => {
  const next = (s) => dns.nameServersResult(s, "example.com", ours, true, undefined, true).next;
  for (const s of nsStates.slice(1, 5)) assert.equal(next(s), `First remove the DS record${s.state === "points_elsewhere" ? " and wait" : ""}, as said above. ${dns.nameServersResult(s, "example.com", ours, true).next}`);
  assert.equal(next(nsStates[0]), "");
  for (const s of nsStates.slice(5)) {
    const r = dns.nameServersResult(s, "example.com", ours, false, "HostLelo", true);
    assert.deepEqual([r.why, r.next, r.technical], ["The DS record above is the likely reason.", "Remove it first, then check again.", s.technical]);
  }
});

test("name servers: one that does not lead to this server is named, with who can fix it", () => {
  const astray = (name, admin, domain = "example.com") => dns.nameServersResult({ ...zoneNs, addresses: [name, nsHere("ns2.host.test")] }, domain, ours, admin, "HostLelo").astray[0];
  assert.deepEqual(nsAstray.map((n) => dns.plain(astray(n, true).what)), [
    "ns1.host.test has no address in DNS yet, so it cannot answer for the domain.",
    "ns1.host.test leads to 198.51.100.7, not to this server.",
    "ns1.host.test leads to this server and to another address (198.51.100.7), so some visitors get no answer from this zone.",
    "The address of ns1.host.test could not be checked.",
  ]);
  assert.equal(astray(nsAstray[1], true).next, "Set its A record to 203.0.113.10 where the DNS of its own domain is managed.");
  assert.equal(astray(nsAstray[1], false).next, "Contact HostLelo (your host), and tell them which name server it is.");
  // Inside the domain itself, the registrar holds its address.
  for (const admin of [true, false]) assert.match(astray(nsAstray[0], admin, "host.test").next, /^At the domain's registrar, give 203\.0\.113\.10 as this name server's address\./);
  assert.equal(astray(nsAstray[3], false).technical, nsAstray[3].technical);
  const r = dns.nameServersResult({ ...zoneNs, addresses: [nsAstray[1], nsHere("ns2.host.test")] }, "example.com", ours, true);
  assert.equal(dns.nameServersSummary(r), "Checked just now from this server. The domain uses these name servers. ns1.host.test leads to 198.51.100.7, not to this server.");
});

test("name servers: the page says whose view it is and that it can be old, and no words send a customer to the server", () => {
  assert.equal(dns.nameServersTiming, "This is what DNS tells this server. After a change at the registrar, it can keep telling the older answer for up to two days.");
  const sentences = [dns.nameServersCheckLabel, dns.nameServersCheckIntro, dns.nameServersTiming, dns.nameServersNotRead, dns.nameServersChanged];
  for (const s of nsStates) for (const name of [nsHere("ns1.host.test"), ...nsAstray]) for (const domain of ["example.com", "host.test"]) {
    const r = dns.nameServersResult({ ...s, addresses: [name, nsHere("ns2.host.test")] }, domain, ours, false, "HostLelo");
    sentences.push(r.label, r.why, r.next, ...r.astray.flatMap((a) => [dns.plain(a.what), a.next]));
  }
  for (const text of sentences) assert.doesNotMatch(text, /\bsites?\b|whoever runs this server|resolver|resolv\.conf|nxdomain|servfail|\bbroker\b|install\.sh|--dns/i, text);
  const box = read("../websites/DnsZoneSection.tsx");
  assert.match(box, /checkedWhen\(formatDateTime\(dns\.check\.checked_at, "auto"\)\)\} \{nameServersTiming\}/);
  // Shown only while the zone is hosted here, and only on a press.
  assert.match(box, /\{zone\.hosted && <>\s*<AtRegistrar /);
  assert.equal(box.match(/<Nameservers /g).length, 1);
  assert.match(box, /onClick=\{\(\) => void dns\.run\(\)\}/);
});

test("an address as the server writes one", () => {
  for (const good of ["203.0.113.10", "198.51.100.7", "2001:db8::10", "2001:db8:0:1::99", "::1"]) assert.equal(dns.validAddress(good), true, good);
  for (const bad of ["", "203.0.113", "203.0.113.256", "2001:DB8::10", "fe80::1%eth0", "2001:db8:::1", "example.com", "1234"]) assert.equal(dns.validAddress(bad), false, bad);
});
