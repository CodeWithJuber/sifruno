import { certificatesOffOn, renewalNotice, renewalOverdueDays } from "./dns-help";
import type { Words } from "./dns-help";
import { dayLabel, httpsState } from "./websites-api";
import type { Website } from "./websites-api";

// The server's Certificates page: every website of the Websites list with
// its certificate, which of its domains it covers, and what to do about one
// that is missing, ends or has ended. It reads that list and nothing else;
// a change is made on the website's own pages, which each row opens. The
// causes are those of the website's Domains and SSL page (renewalNotice in
// dns-help.ts). Home names the websites' own certificates only; this page
// and the website's also look at each of its other domains.

// valid: in force. ending: in force, but its renewal is overdue (at most
// renewalOverdueDays are left). expired: past its end. none: there is none.
export type CertificateState = "valid" | "ending" | "expired" | "none";

export interface CertificateLine {
  account_id: string;
  domain: string;
  // The website runs. The panel gets and renews no certificate for one that
  // does not, so it never needs attention here and is not counted, as on
  // Home.
  runs: boolean;
  // Why it does not run, in a word, where no reason below says it too.
  stopped: string;
  state: CertificateState;
  until?: Date;
  daysLeft?: number;
  // The certificate came along from the old server.
  copied: boolean;
  // The website's own certificate, installed on its Domains and SSL page:
  // the panel neither renews nor replaces it (lib/own-certificate.ts).
  own: boolean;
  // The website's other domains, and which of them the certificate does not
  // cover: not reached by the last check, or for another reason. Both are
  // empty while there is no certificate at all.
  others: string[];
  unreached: string[];
  uncovered: string[];
  // Visitors on http:// are sent to https://. undefined while the switch is
  // on and waits for a certificate in force.
  forced?: boolean;
  needs: boolean;
  // Why, when something is wrong and the page's own notice does not say it
  // for every website.
  why?: Words;
  // Where it is put right.
  fix: "domains" | "settings";
}

const dayMs = 86_400_000;
// The panel renews from here on (renewBefore in internal/acme).
const renewsFromDays = 30;
// The words of the Websites list (stateFact in website-view.ts).
const stoppedWords: Record<string, string> = { suspended: "Suspended", recovery_required: "Needs review" };
const folderCause: Words = ["The website's folder was changed from inside the hosting account, so the panel cannot install a new certificate."];
const ownCause: Words = ["It is the website's own certificate, which the panel does not renew. Install a new one, or go back to a free certificate, on its Domains and SSL page."];

const inForce = (line: Pick<CertificateLine, "state">) => line.state === "valid" || line.state === "ending";

// A website without a certificate: what keeps it from one.
function noneYet(site: Website): Words {
  if (site.state === "suspended") return ["The website is suspended, and the panel gets certificates only for websites that are running."];
  if (site.state !== "active") return ["The hosting account needs a check, and until then the panel gets no certificate for it."];
  if (site.site_folder_changed) return folderCause;
  return ["Most often because ", { name: site.domain }, " does not point at this server yet. The panel keeps trying by itself."];
}

export function certificateLine(site: Website, now: Date, certificatesOff: boolean): CertificateLine {
  const https = httpsState(site.https, now);
  const until = https.kind === "on" ? https.until : https.kind === "expired" ? https.since : undefined;
  const known = until && !Number.isNaN(until.getTime()) ? until : undefined;
  const left = known ? known.getTime() - now.getTime() : undefined;
  const state: CertificateState = https.kind === "off" ? "none" : https.kind === "expired" ? "expired" : left !== undefined && left <= renewalOverdueDays * dayMs ? "ending" : "valid";
  const runs = site.state === "active";
  const names = (is: (https: string) => boolean) => state === "none" ? [] : site.aliases.filter((alias) => is(alias.https)).map((alias) => alias.name);
  const unreached = names((https) => https === "waiting_for_dns"), uncovered = names((https) => https !== "on" && https !== "waiting_for_dns");
  const daysLeft = left === undefined ? undefined : Math.ceil(left / dayMs);
  const copied = https.kind !== "off" && site.https.source === "copied";
  const own = https.kind !== "off" && site.https.source === "own";
  const notice = !own && (state === "ending" || state === "expired")
    ? renewalNotice({ domain: site.domain, day: "", daysLeft: daysLeft ?? 0, copied, canCheck: false, address: { state: "unknown" }, admin: true, certificatesOff, folderChanged: site.site_folder_changed, state: site.state }) : undefined;
  // In a list the likely cause is enough: the website's own page says that
  // the panel does not know it for sure, and has the check.
  const cause = notice?.why === "dns" && !copied ? ["Most often because ", { name: site.domain }, " no longer points at this server."] : notice?.cause;
  // While the folder is changed the panel neither renews nor adds a domain,
  // also where the certificate itself is still in force.
  const blocked = site.site_folder_changed && (unreached.length + uncovered.length > 0 || (left !== undefined && left <= renewsFromDays * dayMs));
  const why = own ? state !== "valid" ? ownCause : undefined : certificatesOff ? undefined : state !== "valid" ? cause ?? noneYet(site) : blocked && runs ? folderCause : undefined;
  const settings = why !== undefined && (!runs || site.site_folder_changed);
  return {
    account_id: site.account_id, domain: site.domain, runs, stopped: runs || why ? "" : stoppedWords[site.state] ?? "Not running", state, ...(known ? { until: known, daysLeft } : {}), copied, own,
    others: site.aliases.map((alias) => alias.name), unreached: blocked ? [] : unreached, uncovered: blocked ? [...unreached, ...uncovered] : uncovered,
    ...(site.always_https === false ? { forced: false } : inForce({ state }) ? { forced: true } : {}),
    needs: runs && (state !== "valid" || unreached.length > 0 || blocked), ...(why ? { why } : {}), fix: settings ? "settings" : "domains",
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

export function stateWords(line: Pick<CertificateLine, "state"> & { own?: boolean }, off: boolean): { tone: "success" | "warning" | "danger"; label: string } {
  switch (line.state) {
    case "valid": return { tone: "success", label: "Valid" };
    // The panel does not renew the website's own certificate: it ends.
    case "ending": return { tone: "warning", label: line.own ? "Ends soon" : "Not renewed" };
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

export type CertificateShow = "all" | "attention" | "none" | "http" | "own";
export interface CertificateFilter { query: string; show: CertificateShow }
export const noCertificateFilter: CertificateFilter = { query: "", show: "all" };
export const certificateShowOptions: readonly { value: CertificateShow; label: string }[] = [
  { value: "all", label: "Every website" },
  { value: "attention", label: "Needs attention" },
  { value: "none", label: "No valid certificate" },
  { value: "http", label: "Always use HTTPS is off" },
  { value: "own", label: "Uses its own certificate" },
];

export function certificateFilterFrom(search: Readonly<Record<string, unknown>>): CertificateFilter {
  const show = certificateShowOptions.find((o) => o.value === search.show)?.value ?? "all";
  // The router reads ?q=123 as a number.
  const query = typeof search.q === "string" || typeof search.q === "number" ? String(search.q).slice(0, 100) : "";
  return { query, show };
}
export const certificateFilterSearch = (filter: CertificateFilter): Record<string, string | undefined> => ({ q: filter.query.trim() || undefined, show: filter.show === "all" ? undefined : filter.show });
export const certificateFilterActive = (filter: CertificateFilter): boolean => filter.query.trim() !== "" || filter.show !== "all";

export function filterCertificates(lines: readonly CertificateLine[], filter: CertificateFilter): CertificateLine[] {
  const terms = filter.query.toLowerCase().split(/\s+/).filter(Boolean);
  return lines.filter((line) => terms.every((term) => [line.domain, ...line.others].some((name) => name.toLowerCase().includes(term)))
    && (filter.show === "all" || (filter.show === "attention" ? line.needs : filter.show === "none" ? !inForce(line) : filter.show === "own" ? line.own : line.forced === false)));
}

// One line over the list: how many of the websites that run have a
// certificate in force, as Home counts them, and with a search or a filter
// how many the list shows.
export function certificatesCount(lines: readonly CertificateLine[], shown: number, active: boolean): string {
  if (active) return `${shown} of ${lines.length === 1 ? "1 website" : `${lines.length} websites`}`;
  const running = lines.filter((line) => line.runs), valid = running.filter(inForce).length;
  const kind = running.length === lines.length ? "" : "running ";
  if (running.length === 0) return "No website is running.";
  if (running.length === 1) return `The only ${kind}website has ${valid ? "a" : "no"} valid certificate.`;
  if (valid === 0) return `None of the ${running.length} ${kind}websites has a valid certificate.`;
  return valid === running.length ? `All ${valid} ${kind}websites have a valid certificate.` : `${valid} of ${running.length} ${kind}websites ${valid === 1 ? "has" : "have"} a valid certificate.`;
}
