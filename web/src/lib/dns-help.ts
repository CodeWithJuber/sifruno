// The words of "Point a domain at this server": the DNS records a domain
// needs, with this server's address when the panel knows it, and the short
// email check that keeps a domain's mail arriving. Shown on a website's
// Domains and SSL tab and at the end of New website
// (components/dns-help.tsx). Pure, so node tests check every sentence and
// every state without a browser (dns-help.test.mjs).
//
// Where the facts come from:
// - the address: the website's read carries point_to only when the panel's
//   --dns-ip is an address visitors can reach (websitePointTo in
//   internal/api/websites_domains.go); A for IPv4, AAAA for IPv6, as a
//   move's Cutover names them (dnsType in internal/wizard/migrate.go);
// - www: a record for www.<domain> only when that name is one of the
//   website's own domains (an alias), as Cutover names www only when the
//   old site answered for it;
// - how an admin sets the address: install.sh --public-ip, which the
//   installer passes to the panel as --dns-ip and itself advises when it
//   could not find a public address;
// - email: the reviewed advice is on the Email page (email-page.ts,
//   sections email-dns and email-dns-admin). This card says only that the
//   MX record can carry email here and that this server receives none, and
//   links there for the steps.

import { hostLabel } from "./your-host";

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

// One record to set. value is undefined when the panel does not know the
// address; typeNote then says which type an IPv6 address takes.
export interface DnsRecord { type: RecordType; typeNote?: string; name: string; value?: string }

export interface AddressProblem { why: string; next: string }

export interface DnsHelpView {
  title: Words;
  where: string;
  records: DnsRecord[];
  // The record of the other type with the same name.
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

export const unknownValue = "This server's public address";
export const unknownTypeNote = "AAAA for an IPv6 address";

export const timing = "A change can take a few hours to reach everyone.";

function where(count: number): string {
  return count > 1
    ? "Set these records where you manage the domain's DNS, often at the company you registered it with. Where a record with the same type and name is already there, change it instead of adding another."
    : "Set this record where you manage the domain's DNS, often at the company you registered it with. Where a record with the same type and name is already there, change it instead of adding another.";
}

function otherType(type: RecordType): string {
  const other = type === "AAAA" ? "an A record (IPv4)" : "an AAAA record (IPv6)";
  return `If there is also ${other} with the same name that points at another server, remove it or point it here too. Otherwise some visitors still reach the other server.`;
}

// Why the card shows no value, and what to do. admin: the reader runs this
// server; anyone else is a customer, told to ask its host by name.
export function addressProblem(address: Address, admin: boolean, hostName?: string): AddressProblem | undefined {
  switch (address.state) {
    case "known": return undefined;
    case "loading": return { why: "Reading this server's address…", next: "" };
    case "unread": return admin
      ? { why: "The panel could not read this server's address just now.", next: "Open the website's Domains and SSL tab to see it there." }
      : { why: "The panel could not read this server's address just now.", next: "Reload the page to try again." };
    case "unknown": return admin
      ? { why: "The panel was not given this server's public address, so it cannot show the value to enter.", next: "On the server, as root, run install.sh again with --public-ip and the address visitors reach this server at, such as --public-ip 203.0.113.10." }
      : { why: "The panel does not know this server's public address, so it cannot show the value to enter.", next: `Ask ${hostLabel(hostName)} for the address to use.` };
  }
}

// The email check: short, with the Email page for the steps.
export function emailCheck(admin: boolean): DnsHelpView["email"] {
  return admin
    ? { text: "Check the domain's email first. If its MX record names the domain itself, or a name that is an alias (CNAME) of it, this change sends the domain's new email to this server, which receives none.", link: "What to check first, on the Email page", hash: "email-dns-admin" }
    : { text: "Check your email first. If your domain's MX record names the domain itself, or a name that is an alias (CNAME) of it, this change sends your new email to this server, which does not receive email.", link: "What to check first, on the Email page", hash: "email-dns" };
}

export function dnsHelp({ domain, names, address, admin, hostName }: { domain: string; names?: readonly string[]; address: Address; admin: boolean; hostName?: string }): DnsHelpView {
  const known = address.state === "known" ? address.pointTo : undefined;
  const type: RecordType = known?.type ?? "A";
  const records = recordNames(domain, names).map((name): DnsRecord => known
    ? { type, name, value: known.address }
    : { type, typeNote: unknownTypeNote, name });
  return {
    title: ["Point ", { name: domain }, " at this server"],
    where: where(records.length),
    records,
    otherType: otherType(type),
    timing,
    address: addressProblem(address, admin, hostName),
    email: emailCheck(admin),
  };
}

// Whether a website's card starts open on Domains and SSL: while the API
// says a name of the card does not reach this server, or the website has
// no certificate of its own yet (none, expired, or the one copied from its
// old server). Otherwise it starts closed, one click away.
export function startsOpen(site: { https: { on: boolean; not_after: string; source?: "copied" }; aliases: readonly { name: string; https: string }[] }, names: readonly string[], now: Date = new Date()): boolean {
  if (!site.https.on || site.https.source === "copied") return true;
  const until = site.https.not_after ? new Date(site.https.not_after) : undefined;
  if (until && !Number.isNaN(until.getTime()) && until.getTime() <= now.getTime()) return true;
  return site.aliases.some((alias) => alias.https === "waiting_for_dns" && names.includes(alias.name));
}

// ---- Reading the server's answer ----------------------------------------------

const ipv4 = /^(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])(\.(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3}$/;
const ipv6 = /^[0-9a-f:]{2,39}$/;

// point_to as the API sends it (WebsitePointTo), or undefined when it is
// not in that form.
export function parsePointTo(v: unknown): PointTo | undefined {
  if (typeof v !== "object" || v === null || Array.isArray(v)) return undefined;
  const { type, address } = v as Record<string, unknown>;
  if (typeof address !== "string" || Object.keys(v).length !== 2) return undefined;
  if (type === "A" && ipv4.test(address)) return { type, address };
  if (type === "AAAA" && ipv6.test(address) && address.includes(":") && !address.includes(":::")) return { type, address };
  return undefined;
}
