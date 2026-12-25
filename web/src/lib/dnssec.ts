import type { CheckProblem, CheckState } from "./dns-help";

// The words for DNSSEC on a website's DNS zone: what the DS record at the
// domain's registrar means for the zone this server hosts. The DS record
// tells everyone who checks DNSSEC which key signs the domain. When it fits
// no key of the zone, they refuse every answer and the domain stops working
// for them. The usual cause is a domain that moves here with the DS record
// of its old DNS host still at the registrar.

// ---- What the check found (WebsiteDNSDS in internal/api/dns_ds.go) --------------

export type DsState = "none" | "fits" | "does_not_fit" | "not_checked";
export interface DsRecord { key_tag: number; algorithm: number; digest_type: number; digest: string; fits: boolean }
export interface CheckedDs { state: DsState; found: DsRecord[]; ttl?: number; problem?: CheckProblem; technical?: string }

// The answer as the zone's box shows it. danger is an alert: the domain is
// broken, or will be once it uses this zone.
export interface DsResult { tone: "success" | "neutral" | "danger"; label: string; why: string; next: string; technical?: string }

// A DS record in the order every registrar and zone file writes it.
export const dsText = (ds: Omit<DsRecord, "fits">): string => `${ds.key_tag} ${ds.algorithm} ${ds.digest_type} ${ds.digest}`;

// How long others may keep a DS record after it is gone: the registry's own
// time when the check could read it, or two days, longer than any large
// registry sets.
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
// and breaks on the day it changes to it when not; so the DS record goes
// first, and the name servers change after its time is over.
function misfit(ds: CheckedDs, servers: CheckState): Pick<DsResult, "why" | "next"> {
  const kept = keptFor(ds.ttl);
  switch (servers) {
    case "points_here": case "partly_here": return {
      why: "This zone is not signed with DNSSEC, but the registrar still says it is. Many internet providers check that and refuse this zone's answers, so the domain does not work for many visitors now.",
      next: `R${remove.slice(1)}. Others can keep it for ${kept} after that.` };
    case "points_elsewhere": case "no_record": return {
      why: "It belongs to the DNS host the domain uses now. If the name servers change while it is there, the domain stops working for many visitors.",
      next: `First ${remove}. Then wait ${kept}, as others can keep it that long. Only then change the name servers.` };
    case "not_checked": return {
      why: "If the domain already uses the name servers above, it does not work for many visitors now. If not, it stops working for them on the day it changes to them.",
      next: `R${remove.slice(1)}. If the name servers are still to change, first wait ${kept}, as others can keep it that long.` };
  }
}

export function dsResult(ds: CheckedDs, servers: CheckState): DsResult {
  switch (ds.state) {
    case "none": return { tone: "success", label: "No DS record at the registrar", why: "That is right for this zone, which is not signed with DNSSEC.", next: "" };
    case "fits": return { tone: "success", label: "The DS record at the registrar fits this zone", why: "", next: "" };
    case "does_not_fit": return { tone: "danger", label: "The DS record at the registrar does not fit this zone", ...misfit(ds, servers), technical: recordsOf(ds) };
    case "not_checked": return { tone: "neutral", label: "The DS record could not be checked",
      why: ds.problem === "timeout" ? "DNS did not answer within a few seconds." : "This server could not tell whether the registrar has one.",
      next: "Check again in a minute. Before you change the name servers, look at the registrar yourself, often under DNSSEC: a DS record of the old DNS host must go first.",
      technical: ds.technical };
  }
}

// Said beside the name servers until a check has looked, and to those who are
// not offered one.
export const dsFirst = "If the domain has DNSSEC on at the DNS host it uses now, first remove its DS record at the registrar and wait two days. With it, the domain stops working when the name servers change.";
