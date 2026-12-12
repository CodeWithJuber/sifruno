// The words of "Point a domain at this server" in every state: the address
// known (IPv4, IPv6), not known, not read, being read; a customer and an
// admin; a host with a name and without; a domain with www and without.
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
const otherAAAA = "If there is also an AAAA record (IPv6) with the same name that points at another server, remove it or point it here too. Otherwise some visitors still reach the other server.";
const otherA = "If there is also an A record (IPv4) with the same name that points at another server, remove it or point it here too. Otherwise some visitors still reach the other server.";
const timing = "A change can take a few hours to reach everyone.";
const customerEmail = { text: "Check your email first. If your domain's MX record names the domain itself, or a name that is an alias (CNAME) of it, this change sends your new email to this server, which does not receive email.", link: "What to check first, on the Email page", hash: "email-dns" };
const adminEmail = { text: "Check the domain's email first. If its MX record names the domain itself, or a name that is an alias (CNAME) of it, this change sends the domain's new email to this server, which receives none.", link: "What to check first, on the Email page", hash: "email-dns-admin" };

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
    assert.equal(one.otherType, otherAAAA);
    assert.equal(one.timing, timing);
    assert.equal(one.address, undefined);
    assert.deepEqual(one.email, admin ? adminEmail : customerEmail);
    const two = dns.dnsHelp({ domain: "example.com", names: ["www.example.com"], address: v4, admin });
    assert.deepEqual(two.records, [{ type: "A", name: "example.com", value: "203.0.113.10" }, { type: "A", name: "www.example.com", value: "203.0.113.10" }]);
    assert.equal(two.where, whereTwo);
  }
});

test("the address known, IPv6: AAAA records, and the A record is the other type", () => {
  const view = dns.dnsHelp({ domain: "example.com", names: ["www.example.com"], address: v6, admin: false });
  assert.deepEqual(view.records, [{ type: "AAAA", name: "example.com", value: "2001:db8::10" }, { type: "AAAA", name: "www.example.com", value: "2001:db8::10" }]);
  assert.equal(view.otherType, otherA);
  assert.equal(view.address, undefined);
});

test("the address not known: no value, the type says what IPv6 takes, and who can fix it", () => {
  const customer = dns.dnsHelp({ domain: "example.com", names: [], address: unknown, admin: false });
  assert.deepEqual(customer.records, [{ type: "A", typeNote: "AAAA for an IPv6 address", name: "example.com" }]);
  assert.equal(dns.unknownValue, "This server's public address");
  assert.equal(customer.otherType, otherAAAA);
  assert.deepEqual(customer.address, { why: "The panel does not know this server's public address, so it cannot show the value to enter.", next: "Ask your host for the address to use." });
  const named = dns.dnsHelp({ domain: "example.com", names: [], address: unknown, admin: false, hostName: "HostLelo" });
  assert.equal(named.address.next, "Ask HostLelo (your host) for the address to use.");
  const admin = dns.dnsHelp({ domain: "example.com", names: ["www.example.com"], address: unknown, admin: true, hostName: "HostLelo" });
  assert.equal(admin.records.length, 2);
  // The installer again, as the guide runs it (installerSteps below): the
  // admin gives the address with --public-ip.
  assert.deepEqual(admin.address, { why: "The panel was not given this server's public address, so it cannot show the value to enter.", next: "Give the panel the address with the installer, on the server.", install: dns.publicIpSetUp });
  assert.equal(dns.publicIpSetUp.after, "On the server, run the installer again with the options it was installed with, adding this server's public address:");
  assert.equal(dns.publicIpSetUp.command, "sudo bash /usr/local/lib/sifruno/bin/get.sh --version RELEASE -- OPTIONS --public-ip PUBLIC-IP");
  assert.ok(dns.publicIpSetUp.fill.endsWith("PUBLIC-IP: the address visitors reach this server at, such as 203.0.113.10."));
  // A customer is never sent to the server or to the installer.
  for (const hostName of [undefined, "HostLelo"]) {
    const text = JSON.stringify(dns.dnsHelp({ domain: "example.com", address: unknown, admin: false, hostName }));
    assert.doesNotMatch(text, /install\.sh|get\.sh|installer|--public-ip|--dns-ip|as root|whoever runs/);
  }
});

test("the address not read, or being read", () => {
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
  assert.deepEqual(admin.go, { label: "Go to Check now", to: "card" });
  assert.equal(admin.after, "If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate. If it already points here, something else stops the renewal; the panel's log on the server says what:");
  assert.equal(notice({ daysLeft: 1 }).when, "It ends on 22 Dec 2026, 1 day from now. The panel tries to renew from 30 days before the end, so every try since then has failed.");
  // Without the check (a login that may not use it), but with the address: the record.
  const record = notice({ canCheck: false });
  assert.equal(dns.plain(record.next), "Next step: check that example.com points at this server with the record below.");
  assert.deepEqual(record.go, { label: "Go to the record", to: "card" });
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
  assert.deepEqual(copied.go, { label: "Go to Check now", to: "card" });
});

// Finding 11: without this server's address the record below shows no
// value, so the step says why in the address note's own words.
test("renewal missed: without this server's address, the step says why the record has no value, in the address note's words", () => {
  const admin = notice({ canCheck: false, address: unknown });
  const why = dns.addressProblem(unknown, true);
  assert.equal(dns.plain(admin.next), `Next step: check that example.com points at this server. ${why.why} ${why.next}`);
  assert.doesNotMatch(dns.plain(admin.next), /with the record below/);
  assert.deepEqual(admin.go, { label: "Go to the record", to: "card" });
  const customer = notice({ canCheck: false, address: unknown, admin: false, hostName: "HostLelo" });
  const customerWhy = dns.addressProblem(unknown, false, "HostLelo");
  assert.equal(dns.plain(customer.next), `Next step: check that example.com points at this server. ${customerWhy.why} ${customerWhy.next}`);
  assert.match(dns.plain(customer.next), /Ask HostLelo \(your host\) for the address to use\.$/);
  assert.doesNotMatch(all(customer), /journalctl|on the server|as root|install\.sh|\blog\b/i);
});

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
  // (CNAME) of it, and this server does not receive email.
  assert.match(source, /names your domain itself \(such as example\.com\), or a name that is an alias \(CNAME\) of it/);
  assert.match(source, /This server does not receive email/);
  // The card leaves DKIM, DMARC and SPF to the Email page.
  for (const admin of [false, true]) assert.doesNotMatch(JSON.stringify(dns.emailCheck(admin)), /DKIM|DMARC|SPF/);
});

test("the address rule is the API's: the panel shows only what the server sent", () => {
  const go = readFileSync(new URL("../../../internal/api/websites_domains.go", import.meta.url), "utf8");
  assert.match(go, /json:"type" enum:"A,AAAA"/);
  assert.match(go, /json:"address"/);
  // dnsType in migrate.go: AAAA for an address with a colon, as the card says.
  const migrate = readFileSync(new URL("../../../internal/wizard/migrate.go", import.meta.url), "utf8");
  assert.match(migrate, /if strings\.Contains\(address, ":"\) \{\n\t\treturn "AAAA"/);
  // How an admin sets it: the installer's --public-ip becomes --dns-ip.
  const install = readFileSync(new URL("../../../scripts/install/install.sh", import.meta.url), "utf8");
  assert.match(install, /remote="\$remote --dns-ip \$PUBLIC_IP"/);
  assert.match(install, /run install\.sh again with --public-ip ADDR/);
});

// How an admin sets up certificates, in the installer's and the guide's
// words: --acme-email turns on website certificates; the options of the
// last run are kept in /etc/sifruno/install-options; a run without them
// turns them off; and Let's Encrypt refuses an address at example.com, on
// which the installer stops, so the address is a placeholder.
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

test("check now: each state, in words, beside its record", () => {
  for (const admin of [false, true]) {
    assert.deepEqual(dns.checkResult(here, admin), { tone: "success", label: "Points here", addressesLead: "", addresses: [], why: "", next: "" });
    assert.deepEqual(dns.checkResult(partly, admin), { tone: "warning", label: "Points here and somewhere else", addressesLead: "DNS gave:", addresses: partly.addresses, why: "It has this server's address and another one, so some visitors still reach the other server.", next: "Remove the records that give another address, or change them to this server's address." });
    assert.deepEqual(dns.checkResult(elsewhere, admin), { tone: "warning", label: "Points somewhere else", addressesLead: "DNS gave:", addresses: elsewhere.addresses, why: "Its address is not this server's.", next: "Set the record shown above, and remove or change the records that give another address." });
    assert.deepEqual(dns.checkResult(none, admin), { tone: "warning", label: "No record yet", addressesLead: "", addresses: [], why: "DNS has no address for this name yet.", next: "Add the record shown above." });
  }
});

test("check now: a name that could not be checked says why; the admin checks the server, a customer asks its host", () => {
  const admin = dns.checkResult(timedOut, true);
  assert.deepEqual(admin, { tone: "neutral", label: "Could not be checked", addressesLead: "DNS gave:", addresses: ["203.0.113.10"], why: "DNS did not answer within a few seconds.", next: "Check again in a minute. If it keeps failing, check that this server can look up names: its DNS servers are set in /etc/resolv.conf.", technical: timedOut.technical });
  assert.equal(dns.checkResult(failed, true).why, "This server could not look the name up.");
  assert.equal(dns.checkResult(failed, false).next, "Check again in a minute. If it keeps failing, contact your host.");
  assert.equal(dns.checkResult(failed, false, "HostLelo").next, "Check again in a minute. If it keeps failing, contact HostLelo (your host).");
  assert.equal(dns.checkResult(failed, false).technical, failed.technical);
  // A customer is never sent to the server.
  for (const name of [here, partly, elsewhere, none, timedOut, failed]) {
    for (const hostName of [undefined, "HostLelo"]) {
      const result = dns.checkResult(name, false, hostName);
      assert.doesNotMatch(`${result.label} ${result.why} ${result.next}`, /resolv\.conf|install\.sh|--public-ip|--dns-ip|as root|whoever runs|on the server/i, name.state);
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
  for (const name of [here, partly, elsewhere, none, timedOut, failed]) {
    const result = dns.checkResult(name, false, "HostLelo");
    sentences.push(result.label, result.why, result.next);
  }
  for (const text of sentences.filter(Boolean)) {
    // GLOSSARY: Website, not site; Your host, not whoever runs this server.
    assert.doesNotMatch(text, /\bsites?\b|whoever runs this server|hosting provider/i, text);
    assert.doesNotMatch(text, /nxdomain|servfail|resolver|\bbroker\b/i, text);
  }
});

test("an address as the server writes one", () => {
  for (const good of ["203.0.113.10", "198.51.100.7", "2001:db8::10", "2001:db8:0:1::99", "::1"]) assert.equal(dns.validAddress(good), true, good);
  for (const bad of ["", "203.0.113", "203.0.113.256", "2001:DB8::10", "fe80::1%eth0", "2001:db8:::1", "example.com", "1234"]) assert.equal(dns.validAddress(bad), false, bad);
});
