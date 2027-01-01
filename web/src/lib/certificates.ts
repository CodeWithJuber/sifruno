import { certificatesOffOn, renewalNotice, renewalOverdueDays } from "./dns-help";
import type { Words } from "./dns-help";
import { dayLabel, httpsState } from "./websites-api";
import type { Website } from "./websites-api";

// The server's Certificates page: every website of the Websites list with
// its certificate, which of its domains it covers, and what to do about one
// that is missing, ends or has ended. It reads that list and nothing else;
// a change is made on the website's own pages, which each row opens. The
// causes are those of the website's Domains and SSL page (renewalNotice in
// dns-help.ts), so the two never disagree.

// valid: in force. ending: in force, but its renewal is overdue (at most
// renewalOverdueDays are left). expired: past its end. none: there is none.
export type CertificateState = "valid" | "ending" | "expired" | "none";

export interface CertificateLine {
  account_id: string;
  domain: string;
  // The website runs. The panel gets and renews no certificate for one that
  // does not, so it never needs attention here, as on Home.
  runs: boolean;
  // Why it does not run, in a word; empty for one that runs.
  stopped: string;
  state: CertificateState;
  until?: Date;
  daysLeft?: number;
  // The certificate came along from the old server.
  copied: boolean;
  // The website's other domains: covered by the certificate, not reached by
  // the last check, and without one for another reason.
  covered: string[];
  unreached: string[];
  waiting: string[];
  // Visitors on http:// are sent to https://. undefined while there is no
  // certificate in force, as the switch then waits.
  forced?: boolean;
  needs: boolean;
  // Why, when something is wrong and the page's own notice does not say it
  // for every website.
  why?: Words;
  // Where it is put right.
  fix: "domains" | "settings";
}

const dayMs = 86_400_000;
const stoppedWords: Record<string, string> = { suspended: "Suspended", recovery_required: "Needs a check" };

// A website without a certificate: what keeps it from one.
function noneYet(site: Website): Words {
  if (site.state === "suspended") return ["The website is suspended, and the panel gets certificates only for websites that are running."];
  if (site.state !== "active") return ["The hosting account needs a check, and until then the panel gets no certificate for it."];
  if (site.site_folder_changed) return ["The website's folder was changed from inside the hosting account, so the panel cannot install a certificate."];
  return ["The panel gets one by itself once ", { name: site.domain }, " points at this server."];
}

export function certificateLine(site: Website, now: Date, certificatesOff: boolean): CertificateLine {
  const https = httpsState(site.https, now);
  const until = https.kind === "on" ? https.until : https.kind === "expired" ? https.since : undefined;
  const known = until && !Number.isNaN(until.getTime()) ? until : undefined;
  const left = known ? known.getTime() - now.getTime() : undefined;
  const state: CertificateState = https.kind === "off" ? "none" : https.kind === "expired" ? "expired" : left !== undefined && left <= renewalOverdueDays * dayMs ? "ending" : "valid";
  const runs = site.state === "active";
  const names = (https: string) => site.aliases.filter((alias) => alias.https === https).map((alias) => alias.name);
  const unreached = names("waiting_for_dns");
  const daysLeft = left === undefined ? undefined : Math.ceil(left / dayMs);
  const copied = https.kind !== "off" && site.https.source === "copied";
  const notice = state === "ending" || state === "expired"
    ? renewalNotice({ domain: site.domain, day: "", daysLeft: daysLeft ?? 0, copied, canCheck: false, address: { state: "unknown" }, admin: true, certificatesOff, folderChanged: site.site_folder_changed, state: site.state }) : undefined;
  // In a list the likely cause is enough: the website's own page says that
  // the panel does not know it for sure, and has the check.
  const cause = notice?.why === "dns" && !copied ? ["Most often because ", { name: site.domain }, " no longer points at this server."] : notice?.cause;
  const why = certificatesOff || state === "valid" ? undefined : cause ?? noneYet(site);
  const settings = state !== "valid" && !certificatesOff && (!runs || site.site_folder_changed);
  return {
    account_id: site.account_id, domain: site.domain, runs, stopped: runs ? "" : stoppedWords[site.state] ?? "Not running", state, ...(known ? { until: known, daysLeft } : {}), copied,
    covered: names("on"), unreached, waiting: state === "none" ? [] : names("pending"),
    ...(state === "valid" || state === "ending" ? { forced: site.always_https !== false } : {}),
    needs: runs && (state !== "valid" || unreached.length > 0), ...(why ? { why } : {}), fix: settings ? "settings" : "domains",
  };
}

// Every website with a hosting account, what needs attention first, then by
// name. A partly deleted website has no account, and so no certificate.
const urgency: Record<CertificateState, number> = { expired: 0, none: 1, ending: 2, valid: 3 };
export function certificateLines(sites: readonly Website[], now: Date = new Date()): { off: boolean; lines: CertificateLine[] } {
  const off = certificatesOffOn(sites);
  const rank = (line: CertificateLine) => line.needs ? urgency[line.state] : 4;
  const lines = sites.filter((site) => site.state !== "partly_deleted").map((site) => certificateLine(site, now, off))
    .sort((a, b) => rank(a) - rank(b) || a.domain.localeCompare(b.domain, "en"));
  return { off, lines };
}

// ---- Words ------------------------------------------------------------------

export function stateWords(line: Pick<CertificateLine, "state">, off: boolean): { tone: "success" | "warning" | "danger"; label: string } {
  switch (line.state) {
    case "valid": return { tone: "success", label: "Valid" };
    case "ending": return { tone: "warning", label: "Not renewed" };
    case "expired": return { tone: "danger", label: "Expired" };
    default: return { tone: "warning", label: off ? "None" : "None yet" };
  }
}

export function endWords(line: Pick<CertificateLine, "state" | "until" | "daysLeft">, locale?: string): { day: string; left?: string } | undefined {
  if (!line.until || line.daysLeft === undefined) return undefined;
  const day = dayLabel(line.until, locale);
  // The state beside it says that it is over.
  if (line.state === "expired") return { day };
  return { day, left: line.daysLeft === 1 ? "1 day left" : `${line.daysLeft} days left` };
}

// "a.example, b.example and 3 more"
export function namesWords(names: readonly string[], most = 2): Words {
  const shown = names.slice(0, names.length === most + 1 ? most + 1 : most), rest = names.length - shown.length;
  return shown.flatMap((name, i): Words => [...(i === 0 ? [] : [rest === 0 && i === shown.length - 1 ? " and " : ", "]), { name }]).concat(rest > 0 ? [` and ${rest} more`] : []);
}

// ---- Search and filter, kept in the address -----------------------------------

export type CertificateShow = "all" | "attention" | "none" | "http";
export interface CertificateFilter { query: string; show: CertificateShow }
export const noCertificateFilter: CertificateFilter = { query: "", show: "all" };
export const certificateShowOptions: readonly { value: CertificateShow; label: string }[] = [
  { value: "all", label: "Every website" },
  { value: "attention", label: "Needs attention" },
  { value: "none", label: "No valid certificate" },
  { value: "http", label: "Always use HTTPS is off" },
];

export function certificateFilterFrom(search: Readonly<Record<string, unknown>>): CertificateFilter {
  const show = certificateShowOptions.find((o) => o.value === search.show)?.value ?? "all";
  // The router reads ?q=123 as a number.
  const query = typeof search.q === "string" || typeof search.q === "number" ? String(search.q).slice(0, 100) : "";
  return { query, show };
}
export const certificateFilterSearch = (filter: CertificateFilter): Record<string, string | undefined> => ({ q: filter.query.trim() || undefined, show: filter.show === "all" ? undefined : filter.show });
export const certificateFilterActive = (filter: CertificateFilter): boolean => filter.query.trim() !== "" || filter.show !== "all";

const inForce = (line: Pick<CertificateLine, "state">) => line.state === "valid" || line.state === "ending";

export function filterCertificates(lines: readonly CertificateLine[], filter: CertificateFilter): CertificateLine[] {
  const words = filter.query.trim().toLowerCase();
  return lines.filter((line) => [line.domain, ...line.covered, ...line.unreached, ...line.waiting].some((name) => name.toLowerCase().includes(words))
    && (filter.show === "all" || (filter.show === "attention" ? line.needs : filter.show === "none" ? !inForce(line) : line.forced === false)));
}

// One line over the list: how many have a certificate in force, and with a
// search or a filter how many of them the list shows.
export function certificatesCount(lines: readonly CertificateLine[], shown: number, active: boolean): string {
  const sites = lines.length === 1 ? "1 website" : `${lines.length} websites`;
  if (active) return `${shown} of ${sites}`;
  const valid = lines.filter(inForce).length;
  if (lines.length === 1) return `The only website has ${valid ? "a" : "no"} valid certificate.`;
  if (valid === 0) return `None of the ${sites} has a valid certificate.`;
  return valid === lines.length ? `All ${sites} have a valid certificate.` : `${valid} of ${sites} ${valid === 1 ? "has" : "have"} a valid certificate.`;
}
