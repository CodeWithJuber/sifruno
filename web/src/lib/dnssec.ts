import type { CheckedNameServers, CheckProblem } from "./dns-help";
import type { DnsKey, WebsiteDns } from "./website-dns-api";

// The words for DNSSEC on a website's DNS zone: what the DS record at the
// domain's registrar means for the zone this server hosts. The DS record
// tells everyone who checks DNSSEC which key signs the domain. When it fits
// no key of the zone, they refuse every answer and the domain stops working
// for them. The usual cause is a domain that moves here with the DS record
// of its old DNS host still at the registrar. A signed zone's own DS record
// fits only this zone, so it does the same harm while the domain uses
// another DNS host.

// ---- What the check found (WebsiteDNSDS in internal/api/dns_ds.go) --------------

export type DsState = "none" | "fits" | "does_not_fit" | "not_checked";
export interface DsRecord { key_tag: number; algorithm: number; digest_type: number; digest: string; fits: boolean; ignored?: true }
export interface CheckedDs { state: DsState; found: DsRecord[]; ttl?: number; problem?: CheckProblem; technical?: string }

// The answer as the zone's box shows it. danger is an alert: the domain is
// broken, or will be once it uses this zone. enter is what the zone's own DS
// record says beside it of when it goes to the registrar, and is missing once
// it is there.
export interface DsResult { tone: "success" | "warning" | "neutral" | "danger"; label: string; why: string; next: string; technical?: string; enter?: string }

// ---- When a signed zone's DS record goes to the registrar ------------------------

// The one rule. A resolver that still has the old name servers asks a DNS
// host that does not sign with this key, and one that still has an answer
// from before the signing has no signature for it. Both refuse the domain
// once the DS record is there. Two days is how long .com lets name servers be
// kept, and no record of a zone here is kept for more than one (dnsMaxTTL in
// internal/hostaccounts/dns.go).
function rule(start: string, servers: string, signedOn?: string): string {
  return `${start} two days after the last of these two: the domain's name servers were changed to ${servers}, and this zone was signed${signedOn ? `, which the panel did on ${signedOn}` : ""}. Until then, many internet providers can still have the answers from before, and would refuse the domain.`;
}
export const dsRule = (signedOn?: string, start = "Enter the DS record below") => rule(start, "the ones above", signedOn);

// When the panel signed the zone, by its newest changes. Undefined when they
// do not go back so far, or end with a stop that the server did not confirm.
export function signedAt(zone: Pick<WebsiteDns, "signed" | "recent">): string | undefined {
  const last = [...zone.recent].reverse().find((e) => ["signed", "unsigned", "enabled", "disabled"].includes(e.action));
  return zone.signed && last?.action === "signed" ? last.recorded_at : undefined;
}

// How the domain stands to the zone's name servers, for its DS record.
// astray: only the zone's own, and one of them does not lead to this server,
// or could not be checked (unread). others_too: another DNS host answers
// beside this one.
type Servers = Pick<CheckedNameServers, "state" | "expected" | "found" | "addresses">;
type Standing = "here" | "astray" | "unread" | "others_too" | "elsewhere" | "none" | "unknown";
function standing(servers: Servers): Standing {
  switch (servers.state) {
    case "points_elsewhere": return "elsewhere";
    case "no_record": return "none";
    case "not_checked": return "unknown";
    case "partly_here": if (servers.found.some((name) => !servers.expected.includes(name))) return "others_too";
  }
  const wrong = servers.addresses.filter((name) => name.state !== "points_here");
  return wrong.length === 0 ? "here" : wrong.every((name) => name.state === "not_checked") ? "unread" : "astray";
}

// The second name server's name has to lead to that server, so where it is
// the wrong one, "this server" would be untrue.
const correctFirst = (servers: Servers) => `correct the name server that does not lead ${whereTo(servers)}. That counts as a change of the name servers`;
const whereTo = (servers: Servers) => servers.addresses.some((name) => name.second && name.state !== "points_here") ? "where it should" : "to this server";
function whenToEnter(stand: Standing, servers: Servers, signedOn?: string): string {
  switch (stand) {
    case "here": case "unknown": return dsRule(signedOn);
    case "astray": return `Do not enter the DS record below yet. First ${correctFirst(servers)}.`;
    case "unread": return "Do not enter the DS record below yet. A name server's address could not be checked: check again first.";
    case "others_too": return `First set only the name servers above at the domain's registrar. ${dsRule(signedOn, "Then enter the DS record below")}`;
    case "elsewhere": case "none": return `First set the name servers above at the domain's registrar. ${dsRule(signedOn, "Then enter the DS record below")}`;
  }
}

// ---- What the DS records there mean ----------------------------------------------

// A DS record in the order every registrar and zone file writes it.
export const dsText = (ds: Omit<DsRecord, "fits">): string => `${ds.key_tag} ${ds.algorithm} ${ds.digest_type} ${ds.digest}`;

// How long others may keep a DS record after it is gone: the registry's own
// time when the check could read it, or two days, twice what .com sets. The
// server says the same (dsKept in internal/api/website_dns_sign.go).
export function keptFor(ttl?: number): string {
  const count = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;
  if (ttl === undefined) return "two days";
  if (ttl <= 3600) return count(Math.max(1, Math.ceil(ttl / 60)), "minute").replace(/^60 minutes$/, "1 hour");
  return count(Math.ceil(ttl / 3600), "hour");
}

const recordsOf = (ds: CheckedDs) => ds.found.map((r) => `DS record: ${dsText(r)}`).join("\n");
const remove = "remove the DS record at the domain's registrar, often under DNSSEC";

// A DS record that fits no key of this zone. The domain is broken now when it
// already uses this zone, and breaks on the day it changes to it when not. So
// the DS record goes first, the name servers change after its time is over,
// and a signed zone's own comes last. Whose it is cannot be known: the DNS
// host's that the domain uses now, or left from a key that was used earlier,
// here or there. What to do is the same.
function misfit(ds: CheckedDs, stand: Standing, servers: Servers, signed: boolean, signedOn?: string): Pick<DsResult, "why" | "next"> {
  const kept = keptFor(ds.ttl);
  const then = signed ? ` ${dsRule(signedOn, "Then enter the DS record below")}` : "";
  const now = `R${remove.slice(1)}. Others can keep it for ${kept} after that.`;
  const first = (start: string) => `${start} ${remove}. Then wait ${kept}, as others can keep it that long. Only then set the name servers above.${then}`;
  switch (stand) {
    case "elsewhere": return {
      why: "The domain uses other name servers now. The DS record can be that DNS host's, or left from a key that was used earlier. Either way, if the name servers change to the ones above while it is there, the domain stops working for many visitors.",
      next: first("If the domain is to use this zone, first") };
    case "none": return { why: "If the domain gets the name servers above while it is there, the domain does not work for many visitors.", next: first("First") };
    case "unknown": return {
      why: "If the domain already uses the name servers above, it does not work for many visitors now. If not, it stops working for them on the day it changes to them.",
      next: `R${remove.slice(1)}. If the name servers are still to change, first wait ${kept}, as others can keep it that long.${then}` };
  }
  const why = signed
    ? "This zone is signed with another key. Many internet providers check that and refuse this zone's answers, so the domain does not work for many visitors now."
    : "This zone is not signed with DNSSEC, but the registrar still says it is. Many internet providers check that and refuse this zone's answers, so the domain does not work for many visitors now.";
  if (!signed) return { why, next: now };
  switch (stand) {
    case "astray": return { why, next: `${now} Then ${correctFirst(servers)}. Do not enter the DS record below yet.` };
    case "unread": return { why, next: `${now} Do not enter the DS record below yet: a name server's address could not be checked.` };
    case "others_too": return { why, next: `${now} Then set only the name servers above there.${then}` };
    default: return { why, next: `${now}${then}` };
  }
}

// A DS record of this zone's key. It is right only when every name server of
// the domain answers from this zone. The lookup that found no name servers,
// or none it could trust, most likely failed because of it.
function fitting(ds: CheckedDs, stand: Standing, servers: Servers, signedOn?: string): DsResult {
  const danger = { tone: "danger" as const, technical: recordsOf(ds) };
  const fits = "The DS record at the registrar fits this zone";
  const out = `R${remove.slice(1)}. Others can keep it for ${keptFor(ds.ttl)} after that.`;
  const again = dsRule(signedOn, "Then enter the DS record again");
  switch (stand) {
    case "elsewhere": return { ...danger, label: "The registrar has this zone's DS record, but the domain uses other name servers",
      why: "Many internet providers accept only answers signed with this zone's key. The other name servers do not give them, so the domain does not work for many visitors now.",
      next: `${out} If the domain should use this zone, set the name servers above. ${again}` };
    case "none": case "unknown": return { ...danger, label: "The registrar has this zone's DS record, but DNS gives no name servers for the domain",
      why: "The DS record is the likely reason. With it, many internet providers accept only answers signed with this zone's key, and a DNS host that the domain uses, or used until a short while ago, does not give them. The domain does not work for many visitors now.",
      next: `${out} If the domain does not have the name servers above yet, set them. ${again}` };
    case "others_too": return { tone: "warning", label: fits, why: "The other name servers do not sign with this zone's key, and many internet providers refuse their answers. The domain fails for some visitors now.",
      next: "At the domain's registrar, set only the name servers above.", technical: recordsOf(ds) };
    case "astray": return { tone: "warning", label: fits, why: `One of the name servers does not lead ${whereTo(servers)}. Many internet providers refuse its answers, as they are not signed with this zone's key.`, next: "", technical: recordsOf(ds) };
  }
  // Most resolvers take any DS record that fits. A strict one goes by the
  // strongest digest type, or wants every algorithm, and refuses the domain.
  const wrong = ds.found.filter((r) => !r.fits && !r.ignored);
  if (wrong.length > 0) return { tone: "warning", label: `${fits}, but another one there does not`,
    why: "Some internet providers can go by the other one and refuse the domain.",
    next: `At the domain's registrar, keep this zone's and remove the one with ${wrong.map((r) => `key tag ${r.key_tag}, digest type ${r.digest_type}`).join(", and the one with ")}.`, technical: recordsOf(ds) };
  return { tone: "success", label: fits, why: "DNSSEC protects this domain. If its name servers changed or the zone was signed in the last two days, some visitors may not reach it until they are over.", next: "" };
}

// What the DS records at the registrar mean for the zone, which is signed or
// not, and for the name servers the same check found. signedOn is when the
// panel signed it, in words.
export function dsResult(ds: CheckedDs, servers: Servers, signed = false, signedOn?: string): DsResult {
  const stand = standing(servers);
  const enter = signed ? { enter: whenToEnter(stand, servers, signedOn) } : {};
  switch (ds.state) {
    case "none": return signed
      ? { tone: "neutral", label: "No DS record at the registrar yet", why: "The zone is signed, but nobody checks that until the registrar has its DS record.", next: whenToEnter(stand, servers, signedOn), ...enter }
      : { tone: "success", label: "No DS record at the registrar", why: "That is right for this zone, which is not signed with DNSSEC.", next: "" };
    case "fits": return fitting(ds, stand, servers, signedOn);
    case "does_not_fit": return { tone: "danger", label: "The DS record at the registrar does not fit this zone", ...misfit(ds, stand, servers, signed, signedOn), technical: recordsOf(ds), ...(signed ? { enter: "Do not enter the DS record below yet. First remove the one that is there, as said above." } : {}) };
    case "not_checked": return { tone: "neutral", label: "The DS record could not be checked",
      why: ds.problem === "timeout" ? "DNS did not answer within a few seconds." : "This server could not tell whether the registrar has one.",
      next: "Check again in a minute, or look at the registrar yourself, often under DNSSEC.", technical: ds.technical, ...enter };
  }
}

// Whether the answer is to remove the DS record before anything else at the
// registrar: it does not fit, or it fits and is likely why DNS gives no name
// servers.
export const dsGoesFirst = (ds: CheckedDs, servers: Servers) => ds.state === "does_not_fit" || (ds.state === "fits" && ["none", "unknown"].includes(standing(servers)));

// ---- How long a check's answer holds ---------------------------------------------

// Signing changes nothing at the registrar, and a DS record that was there
// before fits the new key no more than it fitted none: the answer stays, with
// its warning. When the keys go or change, what fitted does not any more, so
// the round ends and the answer with it.
export interface CheckRound { keys: string; round: number }
export const zoneKeys = (zone: Pick<WebsiteDns, "signed" | "keys">): string => zone.signed ? `signed ${zone.keys.map((k) => k.digest).join(" ")}` : "";
export const checkRound = (before: CheckRound, keys: string): CheckRound => before.keys === keys ? before : { keys, round: before.keys === "" ? before.round : before.round + 1 };

// ---- A signed zone's own DS record ----------------------------------------------

const digestTypes: Record<number, string> = { 1: "SHA-1", 2: "SHA-256", 4: "SHA-384" };

// The parts a registrar's form asks for, each with a copy button; whole is
// for one that takes the record in one line. Numbers and names of algorithms
// are not words: every registrar writes them so.
export interface KeyWords { ds: { id: string; label: string; value: string; name?: string }[]; whole: string; dnskey: { id: string; label: string; value: string }[]; wholeKey: string }
export function keyWords(key: DnsKey): KeyWords {
  return {
    ds: [
      { id: "key-tag", label: "key tag", value: String(key.key_tag) },
      { id: "algorithm", label: "algorithm", value: String(key.algorithm), name: key.algorithm_name },
      { id: "digest-type", label: "digest type", value: String(key.digest_type), name: digestTypes[key.digest_type] },
      { id: "digest", label: "digest", value: key.digest },
    ],
    whole: dsText(key),
    dnskey: [
      { id: "flags", label: "flags", value: String(key.flags) },
      { id: "protocol", label: "protocol", value: "3" },
      { id: "key-algorithm", label: "algorithm", value: String(key.algorithm) },
      { id: "public-key", label: "public key", value: key.public_key },
    ],
    wholeKey: `${key.flags} 3 ${key.algorithm} ${key.public_key}`,
  };
}

export const signIntro = (admin: boolean) => admin
  ? "This zone is not signed. Signing it lets internet providers that check DNSSEC tell a real answer from a forged one. It is optional."
  : "This zone is not signed. That is optional.";
export const signedIntro = "This zone is signed. Internet providers check that once the domain's registrar has the DS record below. Registrars often ask for it under DNSSEC.";
export const signedNoKeys = "This zone is signed, but its keys were changed on the server by hand and none of them can be shown, so there is no DS record here.";
export const moreKeys = "This zone has more than one key, which this panel never makes. The registrar needs the DS record of one of them.";
// For whoever moves the domain later, a customer too: it is the only step of
// a move that cannot be made good at the new DNS host.
export const beforeMoving = "Before the domain moves to another DNS host, have its DS record removed at the registrar, and wait two days.";

// What the dialogs say before anything happens. where the keys are kept is
// for the admin who has to save them.
export const signEffects = [
  "First of all, if the domain's registrar has a DS record now, of another DNS host or of an earlier signing here, remove it there. It does not fit this zone's new key. If the name servers are still to change, wait two days before you change them.",
  `Signing alone changes nothing for visitors. ${rule("Enter this zone's DS record, which the page shows then, at the registrar", "this server's")}`,
  "The key is only on this server, in /var/lib/pdns. No backup of Sifruno holds it. If this server is lost while the DS record is at the registrar, the domain works again only after you remove that record there.",
  "Before you stop signing, remove this zone or move the domain to another server or DNS host, first remove the DS record at the registrar and wait two days.",
];
// The same for both ways to lose the key. The panel's look is a help and no
// proof: its resolver keeps "no DS record" for up to a day.
const beforeTheKeyGoes = [
  "Without the key, the domain does not work for many visitors while its registrar has this zone's DS record, and for up to two days after that, at another DNS host too. Remove the DS record first and wait two days.",
  "The panel looks for a DS record before it goes on, but that does not settle it: one entered within the last day may not be seen yet. Look at the registrar yourself, often under DNSSEC.",
];
export const stopEffects = ["The records stay. The zone's key is deleted, and signing again makes another one with another DS record.", ...beforeTheKeyGoes];
export const turnOffSignedEffects = ["The zone is signed, and its key is deleted with it.", ...beforeTheKeyGoes];

// Said beside the name servers until a check has found that no DS record is
// in the way, and to those who are not offered one.
const dsFirstUnsigned = "If the domain has DNSSEC on at the DNS host it uses now, or had it on here, first remove its DS record at the registrar and wait two days. With it, the domain stops working when the name servers change.";
const dsFirstSigned = "If the registrar has a DS record that is not the one under DNSSEC below, remove it: with it, the domain does not work here for many visitors. If the name servers are still to change, wait two days before you change them.";
export const dsFirst = (zone: Pick<WebsiteDns, "signed" | "keys">) => zone.signed && zone.keys.length > 0 ? dsFirstSigned : dsFirstUnsigned;
// Not once a check has looked: there is none, one that fits, or the alert.
export const dsFirstStands = (ds: CheckedDs | undefined) => ds === undefined || ds.state === "not_checked";
