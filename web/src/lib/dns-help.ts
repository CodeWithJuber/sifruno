// The words of "Point a domain at this server": the DNS records a domain
// needs, with this server's address when the panel knows it, and the short
// email check that keeps a domain's mail arriving. Shown on a website's
// Domains and SSL page and at the end of New website
// (components/dns-help.tsx). Pure, so node tests check every sentence and
// every state without a browser (dns-help.test.mjs).
//
// Where the facts come from:
// - the address: the website's read carries point_to only when the panel's
//   --dns-ip is an address visitors can reach (websitePointTo in
//   internal/api/websites_domains.go); A for IPv4, AAAA for IPv6, as a
//   move's Cutover names them (dnsType in internal/wizard/migrate.go). No
//   website is served on an IPv6 address (IPv4 only, below), so an AAAA
//   point_to (a server installed with an IPv6 --public-ip, before the
//   installer refused one) is a problem the card names, not a record to
//   set; the Go side, which a move's cutover also uses, is left as it is;
// - www: a record for www.<domain> only when that name is one of the
//   website's own domains (an alias), as Cutover names www only when the
//   old site answered for it;
// - how an admin sets the address: the installer again with --public-ip
//   and the server's public IPv4 address (publicIpSetUp), which it passes
//   to the panel as --dns-ip and itself advises when it could not find a
//   public address; it refuses an IPv6 one;
// - email: the reviewed advice is on the Email page (email-page.ts,
//   sections email-dns and email-dns-admin). This card says only that the
//   MX record can carry email here and that this server takes it only for a
//   website whose email is on, and links there for the steps;
// - "Check now": what DNS says, from this server, about the names the
//   card lists (dns-check-api.ts and internal/api/dns_check.go). The words
//   for each answer are below, under "Check now";
// - IPv4 only: this server serves websites over IPv4 only. OpenLiteSpeed's
//   listeners on 80 and 443 are "*" (webServer in
//   internal/hostaccounts/web.go), which binds IPv4 only, as an IPv6
//   listener would see IPv4 visitors as ::ffff: addresses that a folder's
//   deny list misses (checkFolderListeners in internal/olsweb/access.go);
//   the Compat tier's Apache listens on one IPv4 address
//   (internal/hostweb/compiler.go). So the record to set is always an A
//   record, and an AAAA record for the name can send visitors on IPv6 to
//   another server, or to a port here where nothing listens. Browsers fall
//   back to IPv4, so the words say they "may".

import { hostLabel, hostLabelStart, onlyYourHostCan } from "./your-host";

export type RecordType = "A" | "AAAA";
export interface PointTo { type: RecordType; address: string }

// What the panel knows of this server's address. known: from the
// website's read. unknown: the read came without one, so the panel was not
// given a public address. unread: the read failed. loading: it is on its
// way.
export type Address =
  | { state: "known"; pointTo: PointTo }
  | { state: "unknown" }
  | { state: "unread" }
  | { state: "loading" };

export const addressFrom = (pointTo?: PointTo): Address => pointTo ? { state: "known", pointTo } : { state: "unknown" };

// Text with names in it. A name the panel did not write (a domain) is kept
// apart, so the screen can put it in <bdi>.
export type Part = string | { name: string };
export type Words = readonly Part[];
export const plain = (words: Words): string => words.map((part) => typeof part === "string" ? part : part.name).join("");

// One record to set: always an A record (IPv4 only, at the top of this
// file). value is undefined when the panel has no IPv4 address for this
// server: none given, not read yet, or an IPv6 one (addressProblem).
export interface DnsRecord { type: "A"; name: string; value?: string }

// install: the installer's step that gives the panel the address, for
// the admin (publicIpSetUp), shown after next with its command apart.
export interface AddressProblem { why: string; next: string; install?: InstallerStep }

export interface DnsHelpView {
  title: Words;
  where: string;
  records: DnsRecord[];
  // The record of the other type with the same name: this server serves
  // websites over IPv4 only, so a name keeps no AAAA record.
  otherType: string;
  timing: string;
  // Set when the card cannot show the value.
  address?: AddressProblem;
  email: { text: string; link: string; hash: string };
}

// The names a domain's card gives records for: the domain, and www.<domain>
// when that is one of the website's own names.
export function recordNames(domain: string, ownNames: readonly string[] = []): string[] {
  const www = `www.${domain}`;
  return !domain.startsWith("www.") && ownNames.includes(www) ? [domain, www] : [domain];
}

export const unknownValue = "This server's public IPv4 address";

export const timing = "A change can take a few hours to reach everyone.";

function where(count: number): string {
  const records = count > 1 ? "these records" : "this record";
  return `Set ${records} where the domain's DNS is managed, often at the company you registered it with. If a record with the same type and name is already there, change it.`;
}

// IPv4 only (see the top of this file): no AAAA record can point here.
// Customers read it too, so it names nothing of the server's own.
const ipv4Only = (count: number): string =>
  `Remove any AAAA (IPv6) record with ${count > 1 ? "these names" : "this name"}: this server serves websites over IPv4 only.`;

// This server's recorded address is IPv6 (an AAAA point_to): no website is
// served on it, so no record with it sends visitors here, and the panel has
// no IPv4 address to show. The admin sets one with the installer; a
// customer, who is never sent to the server, asks its host.
function ipv6Problem(admin: boolean, hostName?: string): AddressProblem {
  return admin
    ? { why: "This server's recorded public address is IPv6, and websites are served over IPv4 only, so no record with that address can send visitors here.", next: "Give the panel this server's public IPv4 address with the installer, on the server.", install: publicIpSetUp }
    : { why: `${hostLabelStart(hostName)} has not set this server's IPv4 address, so the panel cannot show the value to enter.`, next: `Ask ${hostLabel(hostName)} for the address to use.` };
}

// Why the card shows no value, and what to do. admin: the reader runs this
// server; anyone else is a customer, told to ask its host by name.
export function addressProblem(address: Address, admin: boolean, hostName?: string): AddressProblem | undefined {
  switch (address.state) {
    case "known": return address.pointTo.type === "A" ? undefined : ipv6Problem(admin, hostName);
    case "loading": return { why: "Reading this server's address…", next: "" };
    case "unread": return admin
      ? { why: "The panel could not read this server's address just now.", next: "Open the website's Domains and SSL page to see it there." }
      : { why: "The panel could not read this server's address just now.", next: "Reload the page to try again." };
    case "unknown": return admin
      ? { why: "The panel was not given this server's public IPv4 address, so it cannot show the value to enter.", next: "Give the panel the address with the installer, on the server.", install: publicIpSetUp }
      : { why: "The panel does not know this server's public IPv4 address, so it cannot show the value to enter.", next: `Ask ${hostLabel(hostName)} for the address to use.` };
  }
}

// The email check: short, with the Email page for the steps.
export function emailCheck(admin: boolean): DnsHelpView["email"] {
  return admin
    ? { text: "Email on this domain? If its MX record names the domain itself (or a CNAME of it), new email comes to this server after this change, which takes it only if email is on for the website here.", link: "What to check first, on the Email page", hash: "email-dns-admin" }
    : { text: "Email on this domain? If its MX record names the domain itself (or a CNAME of it), new email comes to this server after this change, which takes it only if email is on for your website here.", link: "What to check first, on the Email page", hash: "email-dns" };
}

export function dnsHelp({ domain, names, address, admin, hostName }: { domain: string; names?: readonly string[]; address: Address; admin: boolean; hostName?: string }): DnsHelpView {
  // Only an IPv4 address is a value to enter; an IPv6 one is the problem
  // the address note names.
  const value = address.state === "known" && address.pointTo.type === "A" ? address.pointTo.address : undefined;
  const records = recordNames(domain, names).map((name): DnsRecord => value ? { type: "A", name, value } : { type: "A", name });
  return {
    title: ["Point ", { name: domain }, " at this server"],
    where: where(records.length),
    records,
    otherType: ipv4Only(records.length),
    timing,
    address: addressProblem(address, admin, hostName),
    email: emailCheck(admin),
  };
}

// Whether a website's card starts open on Domains and SSL: while the API
// says a name of the card does not reach this server, or the website has
// no certificate of its own yet (none, or the one copied from its old
// server), or its certificate has missed its renewal or ended
// (renewalMissed). Otherwise it starts closed, one click away.
// certificatesOff: this server cannot renew certificates at all
// (certificatesNotSetUp in site-domains-api.ts), so pointing the domain
// does not renew a missed or ended one; the tab's notice says what does,
// and the card starts closed for that.
export function startsOpen(site: { https: { on: boolean; not_after: string; source?: "copied" | "own" }; aliases: readonly { name: string; https: string }[] }, names: readonly string[], now: Date = new Date(), certificatesOff = false): boolean {
  if (!site.https.on || site.https.source === "copied") return true;
  const left = msLeft(site.https, now);
  // The website's own certificate is not renewed here, whatever the DNS.
  if (!certificatesOff && site.https.source !== "own" && left !== undefined && left <= renewalOverdueDays * dayMs) return true;
  return site.aliases.some((alias) => alias.https === "waiting_for_dns" && names.includes(alias.name));
}

// ---- A certificate that has not renewed ---------------------------------------

// The panel renews a certificate 30 days before it ends, so one that ends
// within this many days has missed its renewal. The same line as Home's
// "<domain>: certificate not renewed" (renewalOverdueDays in
// shell/home-model.ts), which links to this tab, as the server's alert
// (internal/alerts/checks.go), and as the website's Overview
// (renewalOverdue in site-page.ts, for its checklist and its header);
// dns-help.test.mjs holds the numbers equal, website-view.test.mjs the
// verdicts at the edges.
export const renewalOverdueDays = 14;
const dayMs = 24 * 60 * 60 * 1000;

// Time left on the certificate, or undefined when it has none or its end
// cannot be read.
function msLeft(https: { on: boolean; not_after: string }, now: Date): number | undefined {
  if (!https.on || !https.not_after) return undefined;
  const until = new Date(https.not_after);
  return Number.isNaN(until.getTime()) ? undefined : until.getTime() - now.getTime();
}

// The Main domain's certificate when it has missed its renewal: still in
// force, and ending within renewalOverdueDays (Home's certificateOf, state
// "ending"). daysLeft is rounded up, so the last day is 1. An expired one
// is not here: the tab already says what to do about it, beside Always
// use HTTPS.
export function renewalMissed(https: { on: boolean; not_after: string }, now: Date = new Date()): { until: Date; daysLeft: number } | undefined {
  const left = msLeft(https, now);
  if (left === undefined || left <= 0 || left > renewalOverdueDays * dayMs) return undefined;
  return { until: new Date(https.not_after), daysLeft: Math.ceil(left / dayMs) };
}

// What the tab says first about such a certificate: what happened, when it
// ends, why, and the next step. The API does not say why a renewal failed
// (the certificate manager keeps its errors to the server's log), so the
// notice names a cause only where the read shows one, in this order:
// - certificatesOff: this server has no certificate manager (installed
//   without --acme-email), so the panel never renews; the read says so in
//   certificates_set_up, and a server before that field through an
//   alias's https "off" (certificatesOffFor, which certificatesNotSetUp
//   in site-domains-api.ts uses). The admin sets them up with the
//   installer (certificatesSetUp); a customer is told only its host can.
// - state: the renewal loop skips an account that is not active (Run in
//   internal/acme/acme.go), and the account service installs a
//   certificate only on an active one, so a suspended website, or one
//   whose hosting account needs a check (recovery_required), is not
//   renewed: no try was made, and the panel tries once it runs again. The
//   admin resumes or checks it in Settings; a customer is told only its
//   host can. The other states the server sends are active, and
//   partly_deleted, which has no certificate.
// - folderChanged: the website's folder was changed from inside the
//   hosting account, so the account service refuses the new certificate
//   and the panel tries again a week later (installRetryEvery in
//   internal/acme/acme.go). The admin fixes the folder in Settings. A
//   customer who may open Files is given the folder's own step
//   (folderBack): one that was only renamed or moved goes back there.
//   Files does not rename, delete or change the permissions of
//   public_html itself (lockedFile in internal/api/website_files.go), and
//   only an admin can use the folder as it is now, so otherwise a
//   customer contacts its host, and is told what to tell them.
// - otherwise the most common cause, said as that: the domain does not
//   point here. The step is the check on the Main domain's card below;
//   the panel tries again 6 hours after a failed try (retryEvery in
//   internal/acme/acme.go, "within 6 hours" as sslWhy in
//   internal/wizard/runner.go), or a week after the account service
//   refused the last certificate (retryWait): fixing the folder asks for
//   none sooner, so renewalRetry says both. If the domain already points
//   here, something else stops it: the admin reads the panel's own lines
//   for the domain in the log, a customer contacts its host at once.
// day: the end date in the reader's words (dayLabel). copied: the
// certificate in force is the one copied from the old server, which the
// panel replaces once the domain points here. canCheck: the card offers
// "Check now". address: this server's address as the card knows it;
// without it the record below has no value, so the step says why in the
// address note's words (addressProblem). admin: the reader runs this
// server; anyone else is a customer, told to contact its host by name.
export type RenewalWhy = "certificates-off" | "suspended" | "needs-check" | "folder-changed" | "dns";

export interface RenewalNotice {
  why: RenewalWhy;
  title: Words;
  when: string;
  cause: Words;
  next: Words;
  // Where the next step is taken: the check or the record on the Main
  // domain's card below, the website's Settings page, or its Files
  // tab for a customer who may open it. None where nothing on the panel
  // does it, or only the host can.
  go?: { label: string; to: "check" | "record" | "settings" | "files" };
  // What follows the step; for an admin, with the command it ends with,
  // and what to put in place of its capitalised words (fill).
  after?: string;
  command?: string;
  fill?: string;
}

// The most common cause of a failed renewal: the domain does not point
// here, or, for the certificate copied from the old server, still points
// there. here: "this server" on the tab; a customer's Home, which names no
// server, says "your website".
export const renewalCause = (domain: string, copied: boolean, here = "this server"): Words =>
  ["The panel does not show why. The most common cause is that ", { name: domain }, copied ? " still points at the old server." : ` no longer points at ${here}.`];

// When the panel tries again after a failed renewal, as the notice says
// it: 6 hours after a failed try, a week after the account service refused
// the last certificate (a changed folder; fixing it asks for none sooner).
// Home's "certificate not renewed" and the website's Overview say the same
// sentences (home-model.test.mjs and site-page.test.mjs hold them).
export const renewalRetry = "If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate.";
export const folderRetry = "Then the panel tries again by itself, within a week.";

// Certificates not set up: why, and a customer's step, as the notice says
// them. here: "this server" for the admin; a customer's words name
// "your website's server" (customerServer), on its Home as on the
// website's tabs. certificatesOffNone is why a website with no
// certificate gets none: the website's Overview, Home and Get started say
// it, "any" for more than one.
export const customerServer = "your website's server";
export const certificatesOffCause = (here = "this server") => `Certificates are not set up on ${here}, so the panel cannot renew it.`;
export const certificatesOffNone = (here = "this server", count = 1) => `Certificates are not set up on ${here}, so the panel cannot get ${count > 1 ? "any" : "one"}.`;
export const certificatesOffContact = (hostName?: string, here = "this server") => `contact ${hostLabel(hostName)} before then. ${onlyYourHostCan(`set up certificates on ${here}`, hostName)}`;

// ---- Running the installer again -----------------------------------------------

// How an admin changes what the server was installed with: the installer
// again, as the guide updates from the command line (docs/installation.md,
// Update Sifruno): the get.sh the installer leaves on the server, with the
// release it runs and install.sh's options after "--". A server installed
// the main way has no install.sh to run: the one-line installer runs it
// from a folder it then removes (get.sh), and installs get.sh, not
// install.sh (PROGRAMS in install.sh); sifruno-update runs the same get.sh
// the same way. A run without the options the server was installed with
// turns them off, the panel's name and port 8443 among them, so OPTIONS
// stands for them: /etc/sifruno/install-options keeps them as key=value
// lines (write_install_options in install.sh, read_options in
// sifruno-update), on a server installed since that file. The step adds
// only the option that changes, so a copy as shown changes nothing else;
// the last of an option given twice wins. Each capitalised word is said in
// fill, and copied as shown the command stops before it changes anything:
// get.sh finds no release named RELEASE, and install.sh refuses
// YOUR-ADDRESS and PUBLIC-IP. Let's Encrypt refuses an address at
// example.com, and the installer stops on one, so there is no example
// address. The guide runs it with sudo.
//
// Shown as after, then command in a block of its own, then fill
// (InstallerSteps in components/command-line.tsx): on the Domains tab's
// notice, under Always use HTTPS, in the address note, on Home and in Get
// started.
export interface InstallerStep { after: string; command: string; fill: string }

const installer = "/usr/local/lib/sifruno/bin/get.sh";
const rerun = (option: string) => `sudo bash ${installer} --version RELEASE -- OPTIONS ${option}`;
const optionExamples = [
  "panel_host=NAME is --panel-host NAME,",
  "acme_email=ADDRESS is --acme-email ADDRESS,",
  "public_ip=ADDRESS is --public-ip ADDRESS,",
  "firewall=no is --no-firewall.",
];
const optionNote = "A server installed before that file has none: give the options you installed it with.";
const optionHelp = "the options it was installed with, or nothing if there were none.";
const optionCommand = "sudo cat /etc/sifruno/install-options";
const optionIntro = "shows them, one key=value line each:";
const options = `${optionHelp} ${optionCommand} ${optionIntro} ${optionExamples.join(" ")} ${optionNote}`;
const rerunFill = `RELEASE: the release this server runs, as Updates shows it, such as v1.3.0. OPTIONS: ${options}`;
const yourAddress = "YOUR-ADDRESS: an email address you read, at a domain you own. Let's Encrypt refuses addresses at example.com.";

// Keep fill as plain text for notices that don't render InstallerSteps.
export function installerRows(fill: string) {
  return fill.split(/ (?=[A-Z-]+: )/).map((line) => {
    const label = line.match(/^([A-Z-]+): /)?.[1];
    const description = label ? line.slice(label.length + 2) : line;
    return label === "OPTIONS" && description === options
      ? { label, description: optionHelp, command: optionCommand, intro: optionIntro, examples: optionExamples, note: optionNote }
      : { label, description, command: "", intro: "", examples: [], note: "" };
  });
}

// Website certificates: --acme-email turns them on (install.sh).
export const certificatesSetUp: InstallerStep = {
  after: "On the server, run the installer again with the options it was installed with, adding an email address for certificates:",
  command: rerun("--acme-email YOUR-ADDRESS"),
  fill: `${rerunFill} ${yourAddress}`,
};

// The address visitors reach this server at, for the DNS card's record:
// its public IPv4 address (IPv4 only, at the top of this file). Given
// again after OPTIONS, it wins over an IPv6 public_ip an older installer
// recorded (install.sh keeps the last --public-ip and checks it after
// reading every option), which is how the IPv6 note's step works.
export const publicIpSetUp: InstallerStep = {
  after: "On the server, run the installer again with the options it was installed with, adding this server's public IPv4 address:",
  command: rerun("--public-ip PUBLIC-IP"),
  fill: `${rerunFill} PUBLIC-IP: this server's public IPv4 address, such as 203.0.113.10. The installer refuses an IPv6 address, as websites are served over IPv4 only.`,
};

// The panel's own name, with the address its certificate needs (Get
// started's "Give the panel its own address").
export const panelNameSetUp: InstallerStep = {
  after: "On the server, run the installer again with the options it was installed with, adding the panel's name and an email address for its certificate:",
  command: rerun("--panel-host PANEL-NAME --acme-email YOUR-ADDRESS"),
  fill: `${rerunFill} PANEL-NAME: the name you chose. ${yourAddress}`,
};

// Email hosting, on a server without it, and set up once more where an older
// release did it (the Mail queue page, MailQueue.tsx).
export const emailSetUp: InstallerStep = {
  after: "To host email here, run the installer again on the server with the options it was installed with, adding email and the mail server's name:",
  command: rerun("--email --mail-host MAIL-NAME"),
  fill: `${rerunFill} MAIL-NAME: the mail server's own name, such as mail.example.com, whose DNS record leads to this server.`,
};
export const emailSetUpAgain: InstallerStep = {
  after: "To add it, run the installer again on the server with the options it was installed with. Email stops for a moment; mailboxes and their mail stay:",
  command: rerun("").trim(),
  fill: rerunFill,
};

// Whether certificates are not set up on this server, by a website's read
// or its entry in the list: the server says it (certificates_set_up, the
// same for every website). A server before that field marks an alias its
// certificate does not cover "off" only then (websiteAliases in
// internal/api/websites_domains.go), so its aliases tell it; one without
// such an alias cannot tell. The one rule for the Domains tab
// (certificatesNotSetUp in site-domains-api.ts), the website's Overview
// (certificatesOff in site-page.ts, a copy held equal by its tests) and
// Home.
export const certificatesOffFor = (site: { certificates_set_up?: boolean; aliases: readonly { https: string }[] }): boolean =>
  site.certificates_set_up === undefined ? site.aliases.some((alias) => alias.https === "off") : !site.certificates_set_up;

// The same over the websites the panel read: the setting is the server's,
// so one website tells it for all.
export const certificatesOffOn = (sites: readonly { certificates_set_up?: boolean; aliases: readonly { https: string }[] }[]): boolean =>
  sites.some(certificatesOffFor);

// A website the panel does not renew, as it is not running: why, the
// admin's step on Settings, what only the host can do for a customer, and
// what follows.
const notRunning = {
  suspended: {
    cause: "The website is suspended, and the panel renews certificates only for websites that are running.",
    step: "resume the website on its Settings page before then.", hostCan: "resume it",
    after: "Once it runs again, the panel tries to renew it by itself.",
  },
  "needs-check": {
    cause: "The hosting account needs a check, and until then the panel does not renew the website's certificate.",
    step: "check the hosting account before then; the website's Settings page says what it needs.", hostCan: "run that check",
    after: "Once it is checked, the panel tries to renew it by itself.",
  },
} as const;

// The panel's own lines about this domain's certificate from the last two
// days: each starts "acme: " and the website's domain (internal/acme).
export const renewalLogCommand = (domain: string) => `journalctl -u sifruno --since -2d | grep 'acme: ${domain}'`;

// A customer's step for a changed folder: put back in Files one that was
// only renamed or moved. Files renames or moves another folder to
// public_html, but its Rename takes a name only (checkName in
// files-api.ts), so a folder moved into another one is moved to the home
// folder first. Files never changes public_html itself (lockedFile in
// internal/api/website_files.go). The website's Overview and Home say the
// same (folderChanged in site-page.ts, a copy held equal by its tests).
export const folderBack = "If it was only renamed or moved, put it back in Files: move it to the home folder if it is inside another folder, then rename it to public_html.";
const lowerFirst = (text: string) => text.charAt(0).toLowerCase() + text.slice(1);

// canFiles: a customer's session may open the website's Files page
// (siteTab("files").needs in site-page.ts), which then is its step for a
// changed folder, with the host for the rest.
export function renewalNotice({ domain, day, daysLeft, copied, canCheck, address, admin, hostName, certificatesOff = false, folderChanged = false, state = "active", canFiles = false }: { domain: string; day: string; daysLeft: number; copied: boolean; canCheck: boolean; address: Address; admin: boolean; hostName?: string; certificatesOff?: boolean; folderChanged?: boolean; state?: string; canFiles?: boolean }): RenewalNotice {
  const left = daysLeft <= 1 ? "1 day" : `${daysLeft} days`;
  const name = { name: domain };
  const title: Words = ["The certificate for ", name, " has not renewed"];
  const ends = `It ends on ${day}, ${left} from now.`;
  if (certificatesOff) {
    return admin
      ? { why: "certificates-off", title, when: ends, cause: [certificatesOffCause()], next: ["Next step: set up certificates on this server before then. The panel then renews it by itself."], ...certificatesSetUp }
      : { why: "certificates-off", title, when: ends, cause: [certificatesOffCause(customerServer)], next: [`Next step: ${certificatesOffContact(hostName, customerServer)}`] };
  }
  const idle = state === "suspended" ? "suspended" : state === "recovery_required" ? "needs-check" : undefined;
  if (idle) {
    const words = notRunning[idle];
    return admin
      ? { why: idle, title, when: ends, cause: [words.cause], next: [`Next step: ${words.step}`], go: { label: "Go to Settings", to: "settings" }, after: words.after }
      : { why: idle, title, when: ends, cause: [words.cause], next: [`Next step: contact ${hostLabel(hostName)} before then. ${onlyYourHostCan(words.hostCan, hostName)}`], after: words.after };
  }
  const tries = `${ends} The panel tries to renew from 30 days before the end, so every try since then has failed.`;
  if (folderChanged) {
    if (admin) {
      return { why: "folder-changed", title, when: tries, cause: ["The website's folder was changed from inside the hosting account, so the panel cannot install a new certificate."],
        next: ["Next step: fix the folder on the website's Settings page."], go: { label: "Go to Settings", to: "settings" }, after: folderRetry };
    }
    const contact = `contact ${hostLabel(hostName)} before then, and tell them the website's folder, public_html, was changed.`;
    return { why: "folder-changed", title, when: tries, cause: ["The website's folder, public_html, was renamed, replaced or removed, or its permissions changed, so the panel cannot install a new certificate."],
      ...(canFiles
        ? { next: [`Next step: ${lowerFirst(folderBack)} Otherwise, ${contact}`], go: { label: "Go to Files", to: "files" as const } }
        : { next: [`Next step: ${contact}`] }),
      after: folderRetry };
  }
  const noValue = addressProblem(address, admin, hostName);
  // A lookup is available even for a legacy IPv6 address, but it cannot
  // compare DNS with the IPv4 address the website needs.
  const useCheck = canCheck && !noValue;
  const next: Words = useCheck
    ? ["Next step: press ", checkLabel, " below to see where ", name, " points."]
    : noValue
      ? ["Next step: check that ", name, ` points at this server. ${noValue.why} ${noValue.next}`.trimEnd()]
      : ["Next step: check that ", name, " points at this server with the record below."];
  return {
    why: "dns",
    title,
    when: copied ? `${ends} It is the certificate copied from the old server, and the panel has not replaced it yet.` : tries,
    cause: renewalCause(domain, copied),
    next,
    go: useCheck ? { label: `Go to ${checkLabel}`, to: "check" } : { label: "Go to the record", to: "record" },
    ...(admin
      ? { after: `${renewalRetry} If it already points here, something else stops the renewal; the panel's log on the server says what:`, command: renewalLogCommand(domain) }
      : { after: `${renewalRetry} If it already points here, contact ${hostLabel(hostName)} now: only they can see why.` }),
  };
}

// ---- Check now ----------------------------------------------------------------

// What the server's check found for one name (WebsiteDNSName in
// internal/api/dns_check.go): its addresses, compared with this server's.
// points_here: this server's address only. partly_here: this server's and
// others. points_elsewhere: others only. no_record: no address at all.
// not_checked: a lookup did not answer (timeout) or failed; addresses are
// those the other lookup found, and technical is the lookup's own words.
export type CheckState = "points_here" | "partly_here" | "points_elsewhere" | "no_record" | "not_checked";
export type CheckProblem = "timeout" | "failed";
// second: set on the second name server's name only, the address it has to
// lead to instead of this server's (install.sh --dns-second).
export interface CheckedName { name: string; state: CheckState; addresses: string[]; second?: string; problem?: CheckProblem; technical?: string }

// One name's answer as its record line shows it: a light with a label, the
// addresses DNS gave when they are not just this server's (after
// addressesLead), why, and what to do next.
export interface CheckResult {
  tone: "success" | "warning" | "neutral";
  label: string;
  addressesLead: string;
  addresses: readonly string[];
  why: string;
  next: string;
  technical?: string;
}

export const checkLabel = "Check now";
export const checkingLabel = "Checking…";
export const checkIntro = "See where these names point right now.";

// A name with an AAAA record while the record to set is an A record
// (pointTo): websites are served over IPv4 only (see the top of this file),
// so its IPv6 addresses send visitors on IPv6 away, and an AAAA record
// cannot hold this server's IPv4 address: the step is to remove it. Other
// IPv4 addresses keep their own step, "A record" or "A records" by their
// count. The server sorts the addresses, IPv4 first, before it cuts the
// list at 16, so a list with no IPv4 address means the name has no A
// record. Undefined when the name has no IPv6 address besides this
// server's, or the record to set is not an A record: the general words fit
// then.
function aaaaWords(name: CheckedName, pointTo?: PointTo): { why: string; next: string } | undefined {
  if (pointTo?.type !== "A") return undefined;
  const other = name.addresses.filter((address) => address !== pointTo.address);
  const v6 = other.filter((address) => address.includes(":")).length;
  const v4 = other.length - v6;
  if (v6 === 0) return undefined;
  const records = v6 > 1 ? "AAAA records" : "AAAA record";
  const sent = `on IPv6 are sent to the ${v6 > 1 ? "addresses" : "address"} in its ${records}`;
  const otherA = v4 > 1 ? "the A records that give another address" : "the A record that gives another address";
  if (name.state === "partly_here") return v4 === 0
    ? { why: `Visitors ${sent}, but this server serves websites over IPv4 only, so they may not reach the website here.`, next: `Remove the ${records} for this name where you manage the domain's DNS.` }
    : { why: `It has this server's address and ${v4 > 1 ? "other IPv4 addresses" : "another IPv4 address"}, so some visitors still reach another server. Visitors ${sent}, but this server serves websites over IPv4 only.`,
      next: `Remove the ${records} for this name. Remove ${otherA} too, or change ${v4 > 1 ? "them" : "it"} to this server's address.` };
  return v4 === 0
    ? { why: `It has no A record, and visitors ${sent}. This server serves websites over IPv4 only.`, next: `Add the A record shown above, and remove the ${records}.` }
    : { why: `Its address is not this server's. Visitors ${sent}, but this server serves websites over IPv4 only.`, next: `Set the record shown above, and remove or change ${otherA}. Remove the ${records} too.` };
}

// The check against an AAAA pointTo: this server's recorded address is
// IPv6, where no website is served, and the panel has no IPv4 address, so
// no answer can say a name points here. A name with addresses says the
// panel cannot tell, one without has no record yet; both give the address
// note's next step (ipv6Problem). Undefined for a lookup that failed,
// which keeps its own words.
function ipv6Check(name: CheckedName, admin: boolean, hostName?: string): CheckResult | undefined {
  const { next } = ipv6Problem(admin, hostName);
  switch (name.state) {
    case "not_checked": return undefined;
    case "no_record": return { tone: "warning", label: "No record yet", addressesLead: "", addresses: [], why: "DNS has no address for this name yet.", next };
    default: return {
      tone: "neutral", label: "Cannot be compared", addressesLead: "DNS gave:", addresses: name.addresses,
      why: admin
        ? "This server's recorded public address is IPv6, and websites are served over IPv4 only, so the panel cannot tell whether this name reaches the website here."
        : `${hostLabelStart(hostName)} has not set this server's IPv4 address, so the panel cannot tell whether this name reaches the website here.`,
      next,
    };
  }
}

// admin: the reader runs this server. Anyone else is a customer: a lookup
// this server could not make is for its host, by name when the admin set
// one. A record is the domain owner's to change, so that step is the same
// for both. pointTo: the address the server compared with (the check's
// point_to); with an A record, a name's AAAA record gets its own words
// (aaaaWords); with an AAAA one, the panel cannot compare (ipv6Check).
export function checkResult(name: CheckedName, admin: boolean, hostName?: string, pointTo?: PointTo): CheckResult {
  const ipv6 = pointTo?.type === "AAAA" ? ipv6Check(name, admin, hostName) : undefined;
  if (ipv6) return ipv6;
  switch (name.state) {
    case "points_here": return { tone: "success", label: "Points here", addressesLead: "", addresses: [], why: "", next: "" };
    case "partly_here": return { tone: "warning", label: "Points here and somewhere else", addressesLead: "DNS gave:", addresses: name.addresses,
      ...(aaaaWords(name, pointTo) ?? { why: "It has this server's address and another one, so some visitors still reach the other server.", next: "Remove the records that give another address, or change them to this server's address." }) };
    case "points_elsewhere": return { tone: "warning", label: "Points somewhere else", addressesLead: "DNS gave:", addresses: name.addresses,
      ...(aaaaWords(name, pointTo) ?? { why: "Its address is not this server's.", next: "Set the record shown above, and remove or change the records that give another address." }) };
    case "no_record": return { tone: "warning", label: "No record yet", addressesLead: "", addresses: [], why: "DNS has no address for this name yet.", next: "Add the record shown above." };
    case "not_checked": return {
      tone: "neutral", label: "Could not be checked", addressesLead: "DNS gave:", addresses: name.addresses,
      why: name.problem === "timeout" ? "DNS did not answer within a few seconds." : "This server could not look the name up.",
      next: admin
        ? "Check again in a minute. If it keeps failing, check that this server can look up names: its DNS servers are set in /etc/resolv.conf."
        : `Check again in a minute. If it keeps failing, contact ${hostLabel(hostName)}.`,
      technical: name.technical,
    };
  }
}

// What the screen reader hears when a check ends, in the card's order, by
// the labels the record lines show (pointTo: the check's point_to).
export function checkSummary(names: readonly CheckedName[], pointTo?: PointTo): string {
  return `Checked just now from this server. ${names.map((name) => `${name.name}: ${checkResult(name, true, undefined, pointTo).label}.`).join(" ")}`;
}

// The line under the button: where and when the check was made. time is
// already in the reader's words (formatDateTime).
export const checkedWhen = (time: string) => `Checked from this server at ${time}.`;

// What a check right after a change means: DNS can take hours to agree.
export function checkTiming(names: readonly CheckedName[]): string {
  return names.every((name) => name.state === "points_here")
    ? "This is what DNS tells this server. Other places can see an older answer for a few hours after a change."
    : "A change can take a few hours to be seen everywhere, so “not yet” right after a change is normal. Check again later.";
}

// Said when the answer leaves out a name the card lists: the website's
// domains changed after the page read them.
export const checkNamesChanged = "This website's domains changed after the page read them. Reload the page, then check again.";

// ---- The name servers of a zone hosted here -----------------------------------

// What the check says of a domain whose zone this server hosts
// (WebsiteDNSNameServers in internal/api/dns_check.go): the zone's own name
// servers (expected), the ones DNS gives for the domain (found), and where
// each expected one's own A record leads. points_here: exactly the zone's.
// partly_here: some of them, with others or without the rest.
// points_elsewhere: none of them. no_record: no name server at all.
export interface CheckedNameServers { state: CheckState; expected: string[]; found: string[]; addresses: CheckedName[]; problem?: CheckProblem; technical?: string }

// The answer as the zone's box shows it: a light with a label, the name
// servers DNS gave when they are not the zone's (after foundLead), why, what
// to do next, and one entry per name server of the zone that does not lead
// to this server.
export interface NameServersResult {
  tone: CheckResult["tone"];
  label: string;
  foundLead: string;
  found: readonly string[];
  why: string;
  next: string;
  technical?: string;
  astray: readonly { name: string; what: Words; next: string; technical?: string }[];
}

export const nameServersCheckLabel = "Check the name servers";
export const nameServersCheckIntro = "See whether the domain uses them yet, and whether a DS record (DNSSEC) is in the way.";
// The answer comes from the DNS this server asks, which keeps answers.
export const nameServersTiming = "This is what DNS tells this server. After a change at the registrar, it can keep telling the older answer for up to two days.";
// Said when the answer has no name servers: the zone could not be read in
// the check's few seconds, or is no longer hosted here.
export const nameServersNotRead = "The zone's name servers could not be compared just now. Reload the page to see the zone as it is now, then check again.";
// Said when the zone's own changed after the check: its answer is old.
export const nameServersChanged = "The zone's name servers changed after this check. Check again.";

// A name server of the zone that DNS does not lead to this server. One
// inside the domain itself gets its address from the registrar too, or
// nobody could look it up; another's address record is the host's to set.
function astrayName(name: CheckedName, domain: string, ours: string, admin: boolean, hostName?: string): NameServersResult["astray"][number] {
  const self = { name: name.name };
  if (name.state === "not_checked") return { name: name.name, what: ["The address of ", self, " could not be checked."], next: "Check again in a minute.", technical: name.technical };
  const at = name.second ?? ours;
  const server = name.second ? "the second name server" : "this server";
  const what: Words = name.state === "no_record" ? [self, " has no address in DNS yet, so it cannot answer for the domain."]
    : name.state === "partly_here" ? [self, ` leads to ${server} and to another address (${name.addresses.filter((address) => address !== at).join(", ")}), so some visitors get no answer from this zone.`]
      : [self, ` leads to ${name.addresses.join(", ")}, not to ${server}.`];
  const next = name.name.endsWith(`.${domain}`) ? `At the domain's registrar, give ${at} as this name server's address. Registrars often call it a host record or a glue record.`
    : admin ? `Set its A record to ${at} where the DNS of its own domain is managed.`
      : `Contact ${hostLabel(hostName)}, and tell them which name server it is.`;
  return { name: name.name, what, next };
}

// dsWrong: the same check found a DS record that has to go first, and the
// page says so above (dsGoesFirst). It goes before any change of the name
// servers, and it is why a DNS server that checks DNSSEC cannot give them:
// this server's own settings are not the place to look then.
export function nameServersResult(servers: CheckedNameServers, domain: string, pointTo: PointTo, admin: boolean, hostName?: string, dsWrong = false): NameServersResult {
  const result = nameServersAlone(servers, domain, pointTo, admin, hostName);
  if (!dsWrong || !result.next) return result;
  if (servers.state === "not_checked") return { ...result, why: "The DS record above is the likely reason.", next: "Remove it first, then check again." };
  return { ...result, next: `First remove the DS record${servers.state === "points_elsewhere" ? " and wait" : ""}, as said above. ${result.next}` };
}

function nameServersAlone(servers: CheckedNameServers, domain: string, pointTo: PointTo, admin: boolean, hostName?: string): NameServersResult {
  const astray = servers.addresses.filter((name) => name.state !== "points_here").map((name) => astrayName(name, domain, pointTo.address, admin, hostName));
  const base = { foundLead: "", found: [], why: "", next: "", astray };
  const gave = { foundLead: "DNS gave:", found: servers.found };
  switch (servers.state) {
    case "points_here": return { ...base, tone: "success", label: "The domain uses these name servers" };
    case "partly_here": return servers.found.some((name) => !servers.expected.includes(name))
      ? { ...base, ...gave, tone: "warning", label: "The domain uses other name servers too", why: "Some visitors get their answers from another DNS host, which may differ from this zone.", next: "At the domain's registrar, set only the name servers above." }
      : { ...base, ...gave, tone: "warning", label: "The domain does not use all of these name servers", why: "When one name server does not answer, there may be no other to ask.", next: "At the domain's registrar, set all the name servers above." };
    case "points_elsewhere": return { ...base, ...gave, tone: "warning", label: "The domain uses other name servers", why: "Visitors get their answers from another DNS host, not from this zone.",
      next: "Check that this zone has every record the domain needs, the ones for email (MX) too. Then set the name servers above at the domain's registrar." };
    case "no_record": return { ...base, tone: "warning", label: "No name servers found", why: "DNS gives no name servers for this domain yet.",
      next: "Set the name servers above at the domain's registrar. When the domain is a part of another one, as shop.example.com is of example.com, add them as NS records in the other one's DNS instead." };
    case "not_checked": return {
      ...base, ...(servers.found.length > 0 ? gave : {}), tone: "neutral", label: "Could not be checked",
      why: servers.problem === "timeout" ? "DNS did not answer within a few seconds." : "This server could not look the domain's name servers up.",
      next: admin
        ? "Check again in a minute. If it keeps failing, check that this server can look up names: its DNS servers are set in /etc/resolv.conf."
        : `Check again in a minute. If it keeps failing, contact ${hostLabel(hostName)}.`,
      technical: servers.technical,
    };
  }
}

// What the screen reader hears when the name servers were checked.
export function nameServersSummary(result: NameServersResult): string {
  return ["Checked just now from this server.", `${result.label}.`, ...result.astray.map((name) => plain(name.what))].join(" ");
}

// ---- Reading the server's answer ----------------------------------------------

const ipv4 = /^(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])(\.(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3}$/;
const ipv6 = /^[0-9a-f:]{2,39}$/;

// An address as the server writes one (Go's netip): IPv4 in dotted
// decimal, or IPv6 in lowercase hex with colons and no zone.
export const validAddress = (address: string): boolean => ipv4.test(address) || (ipv6.test(address) && address.includes(":") && !address.includes(":::"));

// point_to as the API sends it (WebsitePointTo), or undefined when it is
// not in that form.
export function parsePointTo(v: unknown): PointTo | undefined {
  if (typeof v !== "object" || v === null || Array.isArray(v)) return undefined;
  const { type, address } = v as Record<string, unknown>;
  if (typeof address !== "string" || Object.keys(v).length !== 2) return undefined;
  if (type === "A" && ipv4.test(address)) return { type, address };
  if (type === "AAAA" && !ipv4.test(address) && validAddress(address)) return { type, address };
  return undefined;
}
