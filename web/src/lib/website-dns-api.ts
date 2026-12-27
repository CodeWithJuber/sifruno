// Client for a website's DNS zone on its Domains and SSL tab:
// GET /api/v1/websites/sites/{account_id}/dns, its six changes and the
// import of a zone file, which has a preview
// (internal/api/website_dns.go), which reach PowerDNS through the root
// broker. The name servers and the address a new zone uses are the panel's
// own; a change names the zone serial the page showed, so two edits never
// overwrite each other unseen. A customer reads the zone too and changes
// the records its host does not keep; the server marks the kept ones. This
// module reads every answer strictly, checks a record before it is sent,
// and says what went wrong.

import { validSession } from "./sites-api";
import { hostLabel } from "./your-host";

export type DnsRecordType = "A" | "AAAA" | "CNAME" | "MX" | "TXT";
// Why the host keeps a record, in a customer's answer only (WebsiteDNSRecordSet).
export type DnsKept = "website" | "server" | "answer";
export interface DnsRecordSet { name: string; type: string; ttl: number; values: string[]; kept?: DnsKept }
export interface DnsEvent { sequence: number; action: "enabled" | "set" | "nameservers" | "signed" | "unsigned" | "disabled" | "failed"; name?: string; type?: string; values?: string[]; actor: string; recorded_at: string }
// A signed zone's public key: the DS record the domain's registrar needs, and
// the DNSKEY for one that asks for that instead (WebsiteDNSKey).
export interface DnsKey { key_tag: number; algorithm: number; algorithm_name: string; digest_type: number; digest: string; flags: number; public_key: string }
export interface WebsiteDns {
  account_id: string;
  revision: number;
  available: boolean;
  domain: string;
  hosted: boolean;
  serial: number;
  record_sets: DnsRecordSet[];
  recent: DnsEvent[];
  nameservers: string[];
  address: string;
  // The second name server's name and address, where the server has one.
  second?: { name: string; address: string };
  ready: boolean;
  not_ready: string;
  signed: boolean; // with DNSSEC
  keys: DnsKey[]; // empty while the zone is not signed, or when its keys were changed by hand and none may be shown
  old_records: string; // when the website's move read the domain's old zone; "" when none is kept
}

export const dnsRoute = "GET /api/v1/websites/sites/{account_id}/dns";
export const editableTypes: DnsRecordType[] = ["A", "AAAA", "CNAME", "MX", "TXT"];
export const defaultTtl = 3600;
export const minTtl = 60;
export const maxTtl = 86400;
// The broker's bounds (internal/hostaccounts/dns.go).
const maxSets = 500;
const maxValues = 100;
const maxText = 4000;
const maxKeys = 16;
const maxSetBytes = 16 * 1024;
const readTimeoutMs = 20000;
const changeTimeoutMs = 60000;
// An import writes up to 500 record sets one at a time.
const importTimeoutMs = 600000;
// The server's bounds for a zone file (internal/zonefile).
export const maxZoneFileBytes = 256 * 1024;
const maxZoneRecords = 2000;

// ---- Reading the server's answer ----------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const moment = (v: unknown): v is string => text(v) && !Number.isNaN(Date.parse(v));
const whole = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v) && v >= 0;
const validAccountId = (v: unknown): v is string => text(v) && /^[a-f0-9]{32}$/.test(v);
// The broker's validDNSLabel: letters, digits, hyphens and underscores, no
// hyphen at either end.
const label = /^(?:[a-z0-9_](?:[a-z0-9_-]{0,61}[a-z0-9_])?)$/;
const validHost = (v: string) => v.length <= 253 && v.split(".").length >= 2 && v.split(".").every((l) => label.test(l)) && !/^[0-9]+$/.test(v.split(".").pop() ?? "");
const validDomain = (v: unknown): v is string => text(v) && validHost(v);
const validName = (v: unknown): v is string => text(v) && (v === "@" || (v.length <= 253 && v.split(".").every((l, i) => (i === 0 && l === "*") || label.test(l))));
const textList = (v: unknown, max: number, limit: number): v is string[] => Array.isArray(v) && v.length <= max && v.every((s) => text(s) && s.length <= limit);

const keptReasons = new Set(["website", "server", "answer"]);
function parseSets(v: unknown): DnsRecordSet[] | undefined {
  if (!Array.isArray(v) || v.length > maxSets) return undefined;
  const out: DnsRecordSet[] = [];
  for (const s of v) {
    if (!object(s) || !validName(s.name) || !text(s.type) || !/^[A-Z0-9]{1,10}$/.test(s.type) || !whole(s.ttl) || !textList(s.values, maxValues, maxText) || s.values.length === 0) return undefined;
    if (s.kept !== undefined && !(text(s.kept) && keptReasons.has(s.kept))) return undefined;
    out.push({ name: s.name, type: s.type, ttl: s.ttl, values: [...s.values], ...(s.kept !== undefined ? { kept: s.kept as DnsKept } : {}) });
  }
  return out;
}

const actions = new Set(["enabled", "set", "nameservers", "signed", "unsigned", "disabled", "failed"]);
function parseEvents(v: unknown, domain: string): DnsEvent[] | undefined {
  if (!Array.isArray(v) || v.length > 50) return undefined;
  const out: DnsEvent[] = [];
  for (const e of v) {
    if (!object(e) || !whole(e.sequence) || !text(e.action) || !actions.has(e.action) || !text(e.actor) || !text(e.recorded_at) || e.domain !== domain) return undefined;
    if ((e.name !== undefined && !validName(e.name)) || (e.type !== undefined && !text(e.type)) || (e.values !== undefined && !textList(e.values, maxValues, maxText))) return undefined;
    out.push({ sequence: e.sequence, action: e.action as DnsEvent["action"], actor: e.actor, recorded_at: e.recorded_at, ...(e.name !== undefined ? { name: e.name as string } : {}), ...(e.type !== undefined ? { type: e.type as string } : {}), ...(e.values !== undefined ? { values: [...(e.values as string[])] } : {}) });
  }
  return out;
}

function parseKeys(v: unknown): DnsKey[] | undefined {
  if (!Array.isArray(v) || v.length > maxKeys) return undefined;
  const within = (n: unknown, least: number, most: number): n is number => whole(n) && n >= least && n <= most;
  const out: DnsKey[] = [];
  for (const k of v) {
    if (!object(k) || !within(k.key_tag, 0, 65535) || !within(k.algorithm, 1, 255) || !within(k.flags, 0, 65535) || k.digest_type !== 2 || !text(k.algorithm_name) || !/^[A-Za-z0-9 -]{1,40}$/.test(k.algorithm_name)) return undefined;
    if (!text(k.digest) || !/^[0-9a-f]{64}$/.test(k.digest) || !text(k.public_key) || k.public_key.length > maxText || !/^[A-Za-z0-9+/]+={0,2}$/.test(k.public_key)) return undefined;
    out.push({ key_tag: k.key_tag, algorithm: k.algorithm, algorithm_name: k.algorithm_name, digest_type: 2, digest: k.digest, flags: k.flags, public_key: k.public_key });
  }
  return out;
}

export function parseWebsiteDns(v: unknown): WebsiteDns | undefined {
  if (!object(v) || !validAccountId(v.account_id) || !whole(v.revision) || typeof v.available !== "boolean" || typeof v.hosted !== "boolean" || typeof v.ready !== "boolean" || !validDomain(v.domain) || !text(v.address) || !textList(v.nameservers, 2, 253)) return undefined;
  const serial = v.serial === undefined ? 0 : v.serial;
  if (!whole(serial) || (v.hosted && serial === 0) || (v.not_ready !== undefined && !text(v.not_ready)) || (v.old_records !== undefined && !moment(v.old_records)) || (v.hosted && !v.available)) return undefined;
  const sets = parseSets(v.record_sets), recent = parseEvents(v.recent, v.domain), keys = parseKeys(v.keys);
  if (!sets || !recent || !keys || typeof v.signed !== "boolean" || (!v.hosted && (sets.length > 0 || v.signed)) || (!v.signed && keys.length > 0)) return undefined;
  return { account_id: v.account_id, revision: v.revision, available: v.available, domain: v.domain, hosted: v.hosted, serial, record_sets: sets, recent, nameservers: [...v.nameservers], address: v.address, ready: v.ready, ...(object(v.second) && text(v.second.name) && text(v.second.address) ? { second: { name: v.second.name, address: v.second.address } } : {}), not_ready: text(v.not_ready) ? v.not_ready : "", signed: v.signed, keys, old_records: moment(v.old_records) ? v.old_records : "" };
}

// ---- Importing a zone file ----------------------------------------------------

// One record set of a zone file, and what taking it would do
// (WebsiteDNSImportRecord in internal/api/dns_import_plan.go).
export type DnsImportState = "new" | "adds" | "replaces" | "same" | "left_out";
export interface DnsImportRecord { name: string; outside: boolean; type: string; ttl: number; state: DnsImportState; file: string[]; current: string[]; after: string[]; take: boolean; note: string }
export interface DnsImportPreview { account_id: string; revision: number; domain: string; serial: number; plan: string; records: DnsImportRecord[]; ttl_limited: boolean; has_mx: boolean }

const importStates = new Set(["new", "adds", "replaces", "same", "left_out"]);
export function parseDnsImport(v: unknown): DnsImportPreview | undefined {
  if (!object(v) || !validAccountId(v.account_id) || !whole(v.revision) || !validDomain(v.domain) || !whole(v.serial) || v.serial === 0 || !text(v.plan) || !/^[0-9a-f]{64}$/.test(v.plan) || typeof v.ttl_limited !== "boolean" || typeof v.has_mx !== "boolean" || !Array.isArray(v.records) || v.records.length > maxZoneRecords + maxValues) return undefined;
  const records: DnsImportRecord[] = [];
  for (const r of v.records) {
    // What is left out is the file's own words, which may be anything.
    if (!object(r) || !text(r.name) || r.name === "" || typeof r.outside !== "boolean" || !text(r.type) || !whole(r.ttl) || !text(r.state) || !importStates.has(r.state) || typeof r.take !== "boolean" || (r.note !== undefined && !text(r.note))) return undefined;
    if (![r.file, r.current, r.after].every((list) => textList(list, maxZoneRecords, 4 * maxZoneFileBytes))) return undefined;
    const can = r.state === "new" || r.state === "adds" || r.state === "replaces";
    if (can !== ((r.after as string[]).length > 0) || (r.take && !can) || (can && (r.outside || !validName(r.name) || !(editableTypes as string[]).includes(r.type)))) return undefined;
    records.push({ name: r.name, outside: r.outside, type: r.type, ttl: r.ttl, state: r.state as DnsImportState, file: [...(r.file as string[])], current: [...(r.current as string[])], after: [...(r.after as string[])], take: r.take, note: text(r.note) ? r.note : "" });
  }
  return { account_id: v.account_id, revision: v.revision, domain: v.domain, serial: v.serial, plan: v.plan, records, ttl_limited: v.ttl_limited, has_mx: v.has_mx };
}

// The zone file a website's move from cPanel read on the old server.
export interface DnsOldZone { read_at: string; text: string }

// ---- Checking a record before it is sent --------------------------------------

// The name as the zone holds it, relative to the domain: "@" for the domain
// itself. A full name under the domain is shortened ("www.example.com" ->
// "www"); a trailing dot is dropped.
export function relativeName(input: string, domain: string): string {
  const n = input.trim().toLowerCase().replace(/\.$/, "");
  if (n === "" || n === "@" || n === domain) return "@";
  return n.endsWith(`.${domain}`) ? n.slice(0, -(domain.length + 1)) : n;
}

export function checkName(input: string, domain: string): string | undefined {
  const n = relativeName(input, domain);
  if (n === "@") return undefined;
  if (!validName(n)) return "Enter a name made of letters, digits, hyphens and underscores, such as www or _dmarc; use @ for the domain itself, or *.name for every name under it.";
  if (`${n}.${domain}`.length > 253) return "That name is too long: with the domain it may have at most 253 characters.";
  return undefined;
}

export function checkTtl(input: string): string | undefined {
  const n = Number(input.trim());
  return /^[0-9]+$/.test(input.trim()) && n >= minTtl && n <= maxTtl ? undefined : `Enter a time to live between ${minTtl} and ${maxTtl} seconds (an hour is 3600).`;
}

const ipv4 = /^(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])(\.(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3}$/;
// An IPv6 address as Go writes it (RFC 5952): lowercase, no leading zeros,
// the longest run of two or more zero groups as "::". The broker takes only
// that form; undefined for text that is not an address.
export function canonicalIPv6(input: string): string | undefined {
  const v = input.toLowerCase();
  if (!/^[0-9a-f:]+$/.test(v) || v.length > 39) return undefined;
  const halves = v.split("::");
  if (halves.length > 2) return undefined;
  const [head, tail] = halves.map((h) => (h === "" ? [] : h.split(":")));
  const given = [...head, ...(tail ?? [])];
  if (given.some((g) => !/^[0-9a-f]{1,4}$/.test(g))) return undefined;
  if (halves.length === 2 ? given.length > 7 : given.length !== 8) return undefined;
  const groups = [...head, ...Array(8 - given.length).fill("0"), ...(tail ?? [])].map((g) => parseInt(g, 16).toString(16));
  // An IPv4 address written as IPv6 (::ffff:a.b.c.d) belongs in an A record.
  if (groups.slice(0, 5).every((g) => g === "0") && groups[5] === "ffff") return undefined;
  let start = -1, length = 0;
  for (let i = 0; i < 8; ) {
    let j = i;
    while (j < 8 && groups[j] === "0") j++;
    if (j - i > length && j - i >= 2) { start = i; length = j - i; }
    i = j === i ? i + 1 : j;
  }
  if (start < 0) return groups.join(":");
  return `${groups.slice(0, start).join(":")}::${groups.slice(start + length).join(":")}`;
}
// A host name as the broker takes it: lowercase, without a final dot.
const hostForm = (v: string) => v.toLowerCase().replace(/\.$/, "");

// What is wrong with one value of a record type, or undefined.
export function checkValue(type: DnsRecordType, value: string): string | undefined {
  const v = value.trim();
  switch (type) {
    case "A": return ipv4.test(v) ? undefined : "Enter an IPv4 address, such as 203.0.113.10.";
    case "AAAA": return canonicalIPv6(v) ? undefined : "Enter an IPv6 address, such as 2001:db8::10.";
    case "CNAME": return validHost(hostForm(v)) ? undefined : "Enter the host name this name stands for, such as shop.example.net.";
    case "MX": {
      const m = /^([0-9]{1,5})\s+(\S+)$/.exec(v);
      return m && Number(m[1]) <= 65535 && validHost(hostForm(m[2])) ? undefined : "Enter a priority and a mail server, such as 10 mail.example.com.";
    }
    case "TXT":
      if (v.length === 0) return "Enter the text.";
      if (v.length > maxText) return `The text may have at most ${maxText} characters.`;
      // The untrimmed line, as it is sent: a tab at either end counts too.
      return /^[\x20-\x7e]+$/.test(value) ? undefined : "The text may hold only printable ASCII characters (letters, digits, spaces and punctuation).";
  }
}

// A checked value in the exact form the broker takes, which is also how it
// lists it back, so an unchanged edit saves the same text.
function sendForm(type: DnsRecordType, value: string): string {
  switch (type) {
    case "AAAA": return canonicalIPv6(value.trim()) ?? value;
    case "CNAME": return hostForm(value.trim());
    case "MX": {
      const [priority, server] = value.trim().split(/\s+/);
      return `${Number(priority)} ${hostForm(server ?? "")}`;
    }
    case "TXT": return value;
    default: return value.trim();
  }
}

// The size of a set's records in a DNS answer, as the broker counts it
// (dnsSetBytes): 12 bytes a record and its data.
export function setBytes(type: DnsRecordType, values: string[]): number {
  const data = (v: string) => {
    switch (type) {
      case "A": return 4;
      case "AAAA": return 16;
      case "CNAME": return v.length + 2;
      case "MX": return 2 + (v.split(" ")[1] ?? "").length + 2;
      case "TXT": return v.length + Math.ceil(v.length / 255);
    }
  };
  return values.reduce((sum, v) => sum + 12 + data(v), 0);
}

// The values typed one per line, checked: the list to send, or what is
// wrong. A TXT line keeps its spaces; other values are trimmed.
export function checkValues(type: DnsRecordType, input: string): { values: string[] } | { problem: string } {
  const lines = input.split("\n").map((l) => l.replace(/\r$/, "")).filter((l) => l.trim() !== "");
  const values = type === "TXT" ? lines : lines.map((l) => l.trim());
  if (values.length === 0) return { problem: "Enter at least one value." };
  if (values.length > maxValues) return { problem: `One record may have at most ${maxValues} values.` };
  if (type === "CNAME" && values.length > 1) return { problem: "A CNAME record has exactly one value." };
  if (new Set(values).size !== values.length) return { problem: "A value is listed twice. List each value once." };
  for (const v of values) {
    const problem = checkValue(type, v);
    if (problem) return { problem: values.length > 1 ? `${v}: ${problem}` : problem };
  }
  const sent = values.map((v) => sendForm(type, v));
  if (new Set(sent).size !== sent.length) return { problem: "A value is listed twice. List each value once." };
  if (setBytes(type, sent) > maxSetBytes) return { problem: "These values are together too large for one DNS answer. Shorten them or remove some, so that they take less than about 16,000 characters in all." };
  return { values: sent };
}

// The name servers the zone itself names (its NS set): what the domain's
// registrar must be set to, whatever the panel's own options say now.
export const zoneNameservers = (zone: Pick<WebsiteDns, "record_sets">): string[] => zone.record_sets.find((s) => s.name === "@" && s.type === "NS")?.values ?? [];

// Whether the zone read is older than the website's own read beside it: a
// change to the website's domains or HTTPS raises its revision, a zone
// change that names the old one is refused, and the rows its host keeps go
// by its domains. The section then reads the zone again.
export const zoneBehind = (zone: Pick<WebsiteDns, "revision"> | undefined, revision: number): boolean => zone !== undefined && zone.revision < revision;

// What is wrong between a hosted zone and the panel's two name servers:
// other is true when the zone names other ones, and noAddress are the
// panel's names inside the zone that have no address record there, so that
// nobody can look them up; the repair puts both right. elsewhere are those
// with an address record that is not this server's alone: the repair keeps
// it, since it may be another DNS server of the admin's. undefined when
// nothing is wrong or the panel has no name servers.
// The address a name server's name has to lead to: the second name server's
// name leads to that server, every other one here.
export const nameserverAddress = (zone: Pick<WebsiteDns, "address" | "second">, name: string): string => zone.second?.name === name ? zone.second.address : zone.address;
export interface NameserverRepair { other: boolean; noAddress: string[]; elsewhere: { name: string; values: string[] }[] }
export function nameserverRepair(zone: Pick<WebsiteDns, "hosted" | "domain" | "record_sets" | "nameservers" | "ready" | "address" | "second">): NameserverRepair | undefined {
  if (!zone.hosted || zone.nameservers.length !== 2) return undefined;
  const own = zoneNameservers(zone);
  const other = own.length !== 2 || !zone.nameservers.every((ns) => own.includes(ns));
  const inside = (ns: string) => ns === zone.domain || ns.endsWith(`.${zone.domain}`);
  const addresses = zone.nameservers.filter(inside).map((name) => ({ name, values: zone.record_sets.find((s) => s.type === "A" && s.name === relativeName(name, zone.domain))?.values }));
  const noAddress = addresses.filter((ns) => !ns.values).map((ns) => ns.name);
  // Without a public address of its own (not ready) the panel cannot tell.
  const elsewhere = zone.ready ? addresses.flatMap(({ name, values }) => (values && values.some((v) => v !== nameserverAddress(zone, name)) ? [{ name, values }] : [])) : [];
  return other || noAddress.length > 0 || elsewhere.length > 0 ? { other, noAddress, elsewhere } : undefined;
}

export const canEdit = (set: Pick<DnsRecordSet, "type" | "kept">) => (editableTypes as string[]).includes(set.type) && !set.kept;

// Why a customer may not change a record, in its row. The rule is the
// server's (DNSKept in internal/hostaccounts/dns_kept.go).
export function keptWords(set: Pick<DnsRecordSet, "type" | "kept">, hostName?: string): string {
  const by = `Kept by ${hostLabel(hostName)}: `;
  switch (set.kept) {
    case undefined: return "";
    case "website": return `${by}it brings visitors to this website.`;
    case "answer": return `${by}it also decides where another name that the website or its hosting needs leads.`;
    case "server": return set.type === "SOA" || set.type === "NS" ? `${by}the zone does not work without it.` : `${by}the hosting itself uses this name.`;
  }
}
// What a customer may do in the zone, above its records.
export const customerIntro = (hostName?: string) => `Add, change or remove records here, such as the ones for email (MX) and for proving that the domain is yours (TXT). A few records keep the website working, and only ${hostLabel(hostName)} can change those.`;
export const displayName = (name: string, domain: string) => (name === "@" ? domain : `${name}.${domain}`);

// One journal row in words, for "Recent changes".
export function eventWords(e: DnsEvent): string {
  const what = e.name && e.type ? `${e.type} ${e.name}` : "";
  switch (e.action) {
    case "enabled": return "Turned on DNS hosting";
    case "disabled": return "Turned off DNS hosting";
    case "set": return e.values && e.values.length > 0 ? `Saved ${what}` : `Removed ${what}`;
    case "nameservers": return `Set the zone's name servers to ${(e.values ?? []).join(" and ")}`;
    case "signed": return "Signed the zone (DNSSEC)";
    case "unsigned": return "Stopped signing the zone (DNSSEC)";
    case "failed": return what ? `A change to ${what} was not confirmed by the DNS server` : "A change was not confirmed by the DNS server";
  }
}

// Who made a change. A customer's answer says you, customer or host and
// never a name (dnsActorFor in internal/api/website_dns.go); an admin's is
// the name as it was recorded.
export function actorWords(actor: string, customer: boolean, hostName?: string): string {
  if (!customer) return actor;
  switch (actor) {
    case "you": return "you";
    case "customer": return "another login of this website";
    default: return hostLabel(hostName);
  }
}

// ---- Errors -------------------------------------------------------------------

export type Operation = "read" | "enable" | "save" | "remove" | "nameservers" | "sign" | "unsign" | "disable" | "preview" | "old" | "import";
export const whatFailed: Record<Operation, string> = {
  read: "This website's DNS zone could not be loaded.",
  enable: "DNS hosting was not turned on.",
  save: "The record was not saved.",
  remove: "The record was not removed.",
  nameservers: "The zone's name servers were not changed.",
  sign: "The zone was not signed.",
  unsign: "Signing was not stopped.",
  disable: "DNS hosting was not turned off.",
  preview: "The zone file was not read.",
  old: "The old server's records were not read.",
  import: "The import did not finish.",
};
// A preview is sent as a change is, and changes nothing; neither does a look
// at the old server's records.
const reads = (operation: Operation) => operation === "read" || operation === "preview" || operation === "old";
const versions = "Reload the page. If it happens again, the panel and the server may be different versions.";
const seeItNow = "Reload the page to see the zone as it is now before you try again.";
const notConfirmed = "The panel could not confirm the change.";
// The server's own words for a change it cannot vouch for
// (internal/api/website_dns.go dnsNotConfirmed): it may have been made, so
// it is never titled as one that was not.
const cannotTell = /cannot tell whether/;

// The same shape as the websites area's other errors (problemFrom in
// websites/state.ts): what happened, why, the next step, and the request.
// next is the admin's step and may name the server; customerNext is a
// customer's, where it differs.
export class DnsApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly customerNext: string | undefined;
  // The server goes ahead only with the domain typed (body.confirm_domain).
  readonly typeDomain: boolean;
  constructor(status: number, what: string, why: string, next: string, technical: string, customerNext?: string, typeDomain = false) {
    super(what);
    this.name = "DnsApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext; this.typeDomain = typeDomain;
  }
}

function serverText(v: unknown, limit = 600): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// The server's 409, 422, 429 and 503 sentences already end with what to do,
// so their step stands alone; the steps here stand in when it sent none.
function explain(operation: Operation, status: number, detail: string): { why: string; next: string; customerNext?: string } {
  const change = !reads(operation);
  switch (status) {
    case 400: case 413: case 415: return { why: detail || "The server could not read the request.", next: versions, customerNext: "Reload the page." };
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return operation === "old" && detail ? { why: detail, next: "" } : { why: detail || "That website was not found.", next: "Go back to Websites and choose it again. If it is not listed, it was removed." };
    case 409: return detail ? { why: detail, next: "" } : { why: "The website or its zone changed.", next: seeItNow };
    case 422: return detail ? { why: detail, next: "" } : { why: "The server did not accept the record.", next: "Change what you entered, then try again." };
    case 429: return detail ? { why: detail, next: "" } : { why: "This website's DNS records were changed many times in a short while, so nothing was changed now.", next: "Wait a few minutes, then try again." };
    case 503: return detail ? { why: detail, next: "" } : { why: "A part of the server that this needs is not available right now.", ...(change ? { next: seeItNow } : { next: "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", customerNext: "Try again in a minute." }) };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, ...(change ? { next: seeItNow } : { next: "Try again. If it keeps failing, check the Sifruno service log.", customerNext: "Try again." }) };
  }
}

// ---- Requests -----------------------------------------------------------------

interface RequestOptions { method?: "GET" | "POST"; body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal; note?: string }

async function request(operation: Operation, url: string, options: RequestOptions): Promise<unknown> {
  const method = options.method ?? "GET";
  const where = `${method} ${url}`;
  const note = options.note ? `; ${options.note}` : "";
  const post = method === "POST";
  const sent = post && !reads(operation);
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, options.timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(post ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const what = sent ? notConfirmed : whatFailed[operation];
      const seconds = Math.round(options.timeoutMs / 1000);
      if (timedOut) throw new DnsApiError(0, what, `The server did not answer within ${seconds} seconds.`, sent ? seeItNow : "Try again. If it keeps happening, check the server's load.", `${where}: no answer within ${seconds} s${note}`, sent ? undefined : "Try again.");
      const cancelled = Boolean(options.signal?.aborted);
      const why = cancelled ? "The request was cancelled." : sent ? "The panel lost its connection to the server before it answered. The change may still finish." : "The panel could not reach its server.";
      throw new DnsApiError(0, what, why, sent ? seeItNow : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}${note}`, sent ? undefined : "Check that this computer is online, then try again.");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const title = serverText(problem.title, 100);
      const said = Array.isArray(problem.errors) ? problem.errors.map((e) => (object(e) ? serverText(e.message, 300) : "")).filter(Boolean).join("; ") : "";
      const detail = serverText(problem.detail, 900);
      const { why, next, customerNext } = explain(operation, response.status, detail);
      // An answer that is not one of the handler's own refusals (a proxy's
      // 502, a crash's 500) says nothing about the change either.
      const unknown = sent && (cannotTell.test(detail) || (response.status >= 500 && detail === ""));
      throw new DnsApiError(response.status, unknown ? notConfirmed : whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${title ? ` (${title})` : ""}${said ? `; ${said}` : ""}${note}`, customerNext, Array.isArray(problem.errors) && problem.errors.some((e) => object(e) && e.location === "body.confirm_domain"));
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

const notAWebsite = (operation: Operation) => new DnsApiError(404, whatFailed[operation], "This address does not point to a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent");

function unexpected(operation: Operation, where: string): DnsApiError {
  return reads(operation)
    ? new DnsApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", versions, `${where}: response did not match the website DNS contract`, "Reload the page.")
    : new DnsApiError(0, notConfirmed, "The server's answer was not in the form the panel expects, so the panel cannot tell whether the change was made.", seeItNow, `${where}: response did not match the website DNS contract`);
}

export async function getWebsiteDns(accountId: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteDns> {
  if (!validAccountId(accountId)) throw notAWebsite("read");
  const url = `/api/v1/websites/sites/${accountId}/dns`;
  const zone = parseWebsiteDns(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!zone || zone.account_id !== accountId) throw unexpected("read", `GET ${url}`);
  return zone;
}

// The CSRF token comes from the current session. Nothing was sent if this fails.
async function csrfToken(operation: Operation, signal?: AbortSignal): Promise<string> {
  const ended = (technical: string) => new DnsApiError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", technical);
  let value: unknown;
  try {
    value = await request(operation, "/api/v1/session", { timeoutMs: readTimeoutMs, signal });
  } catch (error) {
    if (error instanceof DnsApiError && error.status === 401) throw ended("GET /api/v1/session returned HTTP 401");
    throw error;
  }
  if (!validSession(value)) throw new DnsApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", versions, "GET /api/v1/session: response did not match the session contract; nothing was changed", "Reload the page.");
  if (!value.authenticated) throw ended("GET /api/v1/session: not signed in");
  return value.csrf_token;
}

async function change(operation: Operation, zone: WebsiteDns, action: "enable" | "records" | "nameservers" | "sign" | "unsign" | "disable" | "import", body: Record<string, unknown>, signal?: AbortSignal): Promise<WebsiteDns> {
  if (!validAccountId(zone.account_id)) throw notAWebsite(operation);
  const csrf = await csrfToken(operation, signal);
  const url = `/api/v1/websites/sites/${zone.account_id}/dns/${action}`;
  const value = await request(operation, url, { method: "POST", body: { expected_revision: zone.revision, ...body }, csrf, timeoutMs: operation === "import" ? importTimeoutMs : changeTimeoutMs, signal, note: `expected revision ${zone.revision}${zone.serial ? `, serial ${zone.serial}` : ""}` });
  const next = parseWebsiteDns(value);
  if (!next || next.account_id !== zone.account_id) throw unexpected(operation, `POST ${url}`);
  return next;
}

export const enableDns = (zone: WebsiteDns, options: { signal?: AbortSignal } = {}) => change("enable", zone, "enable", {}, options.signal);
// typed: the domain, once the server asked for it (typeDomain).
export const disableDns = (zone: WebsiteDns, typed = "", options: { signal?: AbortSignal } = {}) => change("disable", zone, "disable", { expected_serial: zone.serial, ...(typed ? { confirm_domain: typed } : {}) }, options.signal);
export const signDns = (zone: WebsiteDns, options: { signal?: AbortSignal } = {}) => change("sign", zone, "sign", { expected_serial: zone.serial }, options.signal);
export const unsignDns = (zone: WebsiteDns, typed = "", options: { signal?: AbortSignal } = {}) => change("unsign", zone, "unsign", { expected_serial: zone.serial, ...(typed ? { confirm_domain: typed } : {}) }, options.signal);
export const repairNameservers = (zone: WebsiteDns, options: { signal?: AbortSignal } = {}) => change("nameservers", zone, "nameservers", { expected_serial: zone.serial }, options.signal);
export const saveRecords = (zone: WebsiteDns, name: string, type: DnsRecordType, ttl: number, values: string[], options: { signal?: AbortSignal } = {}) =>
  change("save", zone, "records", { expected_serial: zone.serial, name: relativeName(name, zone.domain), type, ttl, values }, options.signal);
export const removeRecords = (zone: WebsiteDns, set: Pick<DnsRecordSet, "name" | "type">, options: { signal?: AbortSignal } = {}) =>
  change("remove", zone, "records", { expected_serial: zone.serial, name: set.name, type: set.type }, options.signal);

// What importing a zone file would do. Nothing changes.
export async function previewDnsImport(zone: Pick<WebsiteDns, "account_id" | "revision">, file: string, options: { signal?: AbortSignal } = {}): Promise<DnsImportPreview> {
  if (!validAccountId(zone.account_id)) throw notAWebsite("preview");
  const csrf = await csrfToken("preview", options.signal);
  const url = `/api/v1/websites/sites/${zone.account_id}/dns/import/preview`;
  const preview = parseDnsImport(await request("preview", url, { method: "POST", body: { expected_revision: zone.revision, text: file }, csrf, timeoutMs: changeTimeoutMs, signal: options.signal, note: `expected revision ${zone.revision}` }));
  if (!preview || preview.account_id !== zone.account_id) throw unexpected("preview", `POST ${url}`);
  return preview;
}
// The zone file a move kept, for that preview. Nothing changes.
export async function readOldZone(accountId: string, options: { signal?: AbortSignal } = {}): Promise<DnsOldZone> {
  if (!validAccountId(accountId)) throw notAWebsite("old");
  const url = `/api/v1/websites/sites/${accountId}/dns/import/old`;
  const v = await request("old", url, { timeoutMs: readTimeoutMs, signal: options.signal });
  if (!object(v) || v.account_id !== accountId || !moment(v.read_at) || !text(v.text) || v.text === "") throw unexpected("old", `GET ${url}`);
  return { read_at: v.read_at, text: v.text };
}
// The write names the zone and the website as the preview had them, and the
// server judges the file again.
export const importDnsRecords = (zone: WebsiteDns, preview: Pick<DnsImportPreview, "revision" | "serial" | "plan">, file: string, take: Pick<DnsImportRecord, "name" | "type">[], options: { signal?: AbortSignal } = {}) =>
  change("import", { ...zone, revision: preview.revision, serial: preview.serial }, "import", { expected_serial: preview.serial, expected_plan: preview.plan, text: file, take: take.map(({ name, type }) => ({ name, type })) }, options.signal);
