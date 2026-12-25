import type { CheckProblem, CheckState } from "./dns-help";
import type { DnsKey } from "./website-dns-api";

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
// broken, or will be once it uses this zone.
export interface DsResult { tone: "success" | "neutral" | "danger"; label: string; why: string; next: string; technical?: string }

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

// A DS record that fits no key of this zone. servers: which name servers the
// same check found. The domain is broken now when it already uses this zone,
// and breaks on the day it changes to it when not; so the old DS record goes
// first, the name servers change after its time is over, and a signed zone's
// own DS record comes last.
function misfit(ds: CheckedDs, servers: CheckState, signed: boolean): Pick<DsResult, "why" | "next"> {
  const kept = keptFor(ds.ttl);
  switch (servers) {
    case "points_here": case "partly_here": return signed ? {
      why: "This zone is signed with another key. Many internet providers check that and refuse this zone's answers, so the domain does not work for many visitors now.",
      next: `At the domain's registrar, enter the DS record below in place of the one there now, often under DNSSEC. Others can keep the old one for ${kept} after that.`,
    } : {
      why: "This zone is not signed with DNSSEC, but the registrar still says it is. Many internet providers check that and refuse this zone's answers, so the domain does not work for many visitors now.",
      next: `R${remove.slice(1)}. Others can keep it for ${kept} after that.` };
    case "points_elsewhere": case "no_record": return {
      why: "It belongs to the DNS host the domain uses now. If the name servers change while it is there, the domain stops working for many visitors.",
      next: `First ${remove}. Then wait ${kept}, as others can keep it that long. Only then change the name servers.${signed ? " Enter the DS record below last, once the domain uses them." : ""}` };
    case "not_checked": return {
      why: "If the domain already uses the name servers above, it does not work for many visitors now. If not, it stops working for them on the day it changes to them.",
      next: `R${remove.slice(1)}. If the name servers are still to change, first wait ${kept}, as others can keep it that long.${signed ? " Enter the DS record below once the domain uses the name servers above." : ""}` };
  }
}

// What the DS records at the registrar mean for the zone, which is signed or
// not, and for the name servers the same check found.
export function dsResult(ds: CheckedDs, servers: CheckState, signed = false): DsResult {
  const here = servers === "points_here" || servers === "partly_here";
  switch (ds.state) {
    case "none": return signed
      ? { tone: "neutral", label: "No DS record at the registrar yet", why: "The zone is signed, but nobody checks that until the registrar has its DS record.", next: here ? "Enter the DS record below at the domain's registrar, often under DNSSEC." : dsAfterServers }
      : { tone: "success", label: "No DS record at the registrar", why: "That is right for this zone, which is not signed with DNSSEC.", next: "" };
    case "fits":
      // The other host signs with another key, or not at all.
      if (servers === "points_elsewhere") return { tone: "danger", label: "The registrar has this zone's DS record, but the domain uses other name servers",
        why: "Many internet providers accept only answers signed with this zone's key. The other name servers do not give them, so the domain does not work for many visitors now.",
        next: "At the domain's registrar, set the name servers above, or remove the DS record until you do.", technical: recordsOf(ds) };
      return { tone: "success", label: "The DS record at the registrar fits this zone",
        why: servers === "points_here" ? "DNSSEC protects this domain." : servers === "partly_here" ? "An answer from any other name server does not fit it, and many internet providers refuse that one." : "", next: "" };
    case "does_not_fit": return { tone: "danger", label: "The DS record at the registrar does not fit this zone", ...misfit(ds, servers, signed), technical: recordsOf(ds) };
    case "not_checked": return { tone: "neutral", label: "The DS record could not be checked",
      why: ds.problem === "timeout" ? "DNS did not answer within a few seconds." : "This server could not tell whether the registrar has one.",
      next: signed
        ? "Check again in a minute, or look at the registrar yourself, often under DNSSEC. Once the domain uses the name servers above, it must have the DS record below and no other."
        : "Check again in a minute. Before you change the name servers, look at the registrar yourself, often under DNSSEC: a DS record of the old DNS host must go first.",
      technical: ds.technical };
  }
}

// Whether the answer is to remove the DS record before anything else at the
// registrar. A signed zone that the domain uses has its own put in its place
// instead, and one that fits stays.
export const dsGoesFirst = (ds: CheckedDs, servers: CheckState, signed: boolean) => ds.state === "does_not_fit" && !(signed && (servers === "points_here" || servers === "partly_here"));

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

export const dsAfterServers = "Enter the DS record below only once the domain uses the name servers above. Before that, it stops the domain working at the DNS host it uses now.";
export const signIntro = (admin: boolean) => admin
  ? "This zone is not signed. Signing it lets internet providers that check DNSSEC tell a real answer from a forged one. It is optional."
  : "This zone is not signed. That is optional.";
export const signedIntro = "This zone is signed. Internet providers check that once the domain's registrar has the DS record below. Registrars often ask for it under DNSSEC.";
export const signedNoKeys = "This zone is signed, but its keys were changed on the server by hand and none of them can be shown, so there is no DS record here.";
export const moreKeys = "This zone has more than one key, which this panel never makes. The registrar needs the DS record of one of them.";

// What the dialogs say before anything happens. where the keys are kept is
// for the admin who has to save them.
export const signEffects = [
  "Nothing changes for visitors until you enter the zone's DS record at the domain's registrar. The page shows it once the zone is signed.",
  "The key is only on this server, in /var/lib/pdns. No backup of Sifruno holds it. If this server is lost while the DS record is at the registrar, the domain works again only after you remove that record there.",
  "Before you stop signing, remove this zone or move the domain to another server or DNS host, first remove the DS record at the registrar and wait two days.",
];
export const stopEffects = [
  "The records stay. The zone's key is deleted, and signing again makes another one with another DS record.",
  "The panel first looks for the DS record at the domain's registrar. With it there, the domain would stop working for many visitors.",
  "That look can miss a change of the last day, and others can keep a removed DS record for up to two days. If you changed it at the registrar in that time, wait first.",
];
export const turnOffSigned = "The zone is signed, and its key is deleted with it. The panel first looks for the DS record at the domain's registrar: with it there, the domain would stop working for many visitors, at another DNS host too. If you removed it in the last two days, wait first, as others can keep it that long.";

// Said beside the name servers until a check has looked, and to those who are
// not offered one.
export const dsFirst = "If the domain has DNSSEC on at the DNS host it uses now, first remove its DS record at the registrar and wait two days. With it, the domain stops working when the name servers change.";
