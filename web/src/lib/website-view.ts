import type { Say } from "@/lib/i18n";
import { dayLabel, httpsState } from "./websites-api";
import type { WebsiteDetail, WebsiteHttps } from "./websites-api";
import { formatWhen, jobFailure } from "./site-backups-api";
import type { JobResult, SiteBackups } from "./site-backups-api";
import { awaitsFirstNightly, backupDaysOld, certificatesOff, lastBackupAt, renewalOverdue, tabsFor } from "./site-page";
import type { HealthLine, SiteTab, SiteTabId } from "./site-page";
import type { AliasHttps } from "./site-domains-api";

// A sentence kept as data; it is translated where it is drawn (lib/i18n.ts).
const msg = <Text extends string>(text: Text): Text => text;

// What a website's page shows first: its state, certificate and last backup
// as status lights (a dot in the state's tone, the state in words, and the
// time when it matters), and the sections it has. Built only from what the
// API reports.

export type Tone = "ok" | "attention" | "problem" | "neutral";
export interface Fact { id: "state" | "https" | "backup"; tone: Tone; text: string; when?: string }

// Without a translator the words are the English as written, with each
// {name} filled in.
const english: Say = (text, params) => text.replace(/\{(\w+)\}/g, (whole, name: string) => params && name in params ? String(params[name]) : whole);

export function stateFact(state: string): Fact {
  switch (state) {
    case "active": return { id: "state", tone: "ok", text: msg("Live") };
    case "suspended": return { id: "state", tone: "attention", text: msg("Suspended") };
    case "recovery_required": return { id: "state", tone: "problem", text: msg("Needs review") };
    case "partly_deleted": return { id: "state", tone: "problem", text: msg("Partly deleted") };
    default: return { id: "state", tone: "neutral", text: msg("Status unknown") };
  }
}

// The Main domain's certificate. Renewal starts 30 days before the end, so
// one that has missed it (renewalOverdue, the checklist's rule too) needs
// attention. certificatesOffHere: certificates are not set up on this
// server (certificatesOff in site-page.ts, certificatesOffFor in
// dns-help.ts), so none comes and the light does not say "yet", as the
// Overview's line says the panel cannot get one. The header, the Websites
// list and Domains and SSL show this light.
export function certificateFact(https: WebsiteHttps, now: Date = new Date(), certificatesOffHere = false): Fact {
  const state = httpsState(https, now);
  if (state.kind === "off") return { id: "https", tone: "attention", text: certificatesOffHere ? msg("No certificate") : msg("No certificate yet") };
  if (state.kind === "expired") return { id: "https", tone: "problem", text: msg("Certificate expired"), when: dayLabel(state.since) };
  if (!state.until) return { id: "https", tone: "ok", text: msg("HTTPS") };
  return { id: "https", tone: renewalOverdue(state.until, now) ? "attention" : "ok", text: msg("HTTPS until"), when: dayLabel(state.until) };
}

// Said of a website the backups were listed for and none was found.
export const noBackupYet = "There is no backup of the website yet.";
// Said on Home of a website the panel has no backup record of: Home reads
// only the list's last_backup, the panel's own record of its backup jobs,
// which "says nothing of the backups kept" (Website.LastBackup in
// internal/api/websites.go). The website's Backups page lists those.
export const noBackupRecord = msg("The panel has no record of a backup of it.");

// What is known of a website's backups. Its page reads them all
// (SiteBackups); a customer's Home has only the last backup the Websites
// list carries, with no list of the backups kept and no time zone.
export type BackupRecord = Pick<SiteBackups, "last_backup"> & Partial<Pick<SiteBackups, "configured" | "ready" | "snapshots" | "snapshots_error" | "timezone">>;

// The backups kept, when they were listed: not from the Websites list, and
// not when the backup storage could not list them (snapshots_error, with
// snapshots empty).
const listedBackups = (backups: BackupRecord): Pick<SiteBackups, "snapshots" | "last_backup"> | undefined =>
  backups.snapshots && !backups.snapshots_error ? { snapshots: backups.snapshots, last_backup: backups.last_backup } : undefined;

// The last backup when it failed and none was made after it: what the
// header's light calls "Last backup failed", and a customer's Home lists
// under Needs attention (shell/home-model.ts), so the two never disagree.
// Backups known not to be set up, or not able to run, have their own words
// first on the website's page. Home does not know that, so it lists the
// failure, which says why in the server's words.
export function failedBackup(backups: BackupRecord): JobResult | undefined {
  const last = backups.last_backup;
  if (backups.configured === false || backups.ready === false || last?.status !== "failed") return undefined;
  const failedAt = Date.parse(last.finished_at);
  const newest = lastBackupAt({ snapshots: backups.snapshots ?? [], last_backup: last });
  return Number.isFinite(failedAt) && (newest === undefined || failedAt > newest) ? last : undefined;
}

// What a customer's Home says of a failed last backup (failedBackup): when
// it failed, why, what the customer can do, and, only when the backups kept
// were listed, the newest one or that there is none. detail is those in one
// paragraph. Times are on the reader's clock (the backups' time zone named
// when known). Empty when the last backup did not fail. host names the host
// in the next step ("your host" without it).
export interface FailedBackupWords { when: string; why: string; next: string; newest?: string; detail: string }
export interface BackupNote { failed?: FailedBackupWords }

export function backupNote(backups: BackupRecord, host = "your host"): BackupNote {
  const failed = failedBackup(backups);
  if (!failed) return {};
  const failure = jobFailure(failed, host);
  const when = formatWhen(failed.finished_at, backups.timezone);
  const listed = listedBackups(backups);
  const newestAt = listed ? lastBackupAt(listed) : undefined;
  const newest = newestAt === undefined ? undefined : formatWhen(new Date(newestAt).toISOString(), backups.timezone);
  const kept = !listed ? "" : newest ? `The newest backup is from ${newest}.` : noBackupYet;
  return { failed: { when, why: failure.why, next: failure.customerNext, ...(newest === undefined ? {} : { newest }),
    detail: [`It failed ${when}.`, failure.why.trim(), kept].filter(Boolean).join(" ") } };
}

// The newest backup, or why there is none. failed: the backups could not
// be read; no data and not failed is still being read. A website with no
// backup that waits for its first nightly backup (awaitsFirstNightly in
// site-page.ts, by the answer's waits_first_nightly) is not a problem: the
// light says when that backup comes, at the server's nightly time. One
// whose hosting account needs a check (state recovery_required) is skipped
// by the nightly backup, so with no backup it needs a look, whatever an
// older server's answer would let the 48-hour rule say.
export function backupFact(backups: SiteBackups | undefined, failed: boolean, now: Date = new Date(), createdAt?: string, state?: string): Fact {
  if (!backups) return failed ? { id: "backup", tone: "neutral", text: "Backups not read" } : { id: "backup", tone: "neutral", text: "Reading backups" };
  if (!backups.configured) return { id: "backup", tone: "problem", text: "Backups not set up" };
  if (!backups.ready) return { id: "backup", tone: "problem", text: "Backups cannot run" };
  const last = lastBackupAt(backups);
  const lastFailed = failedBackup(backups);
  if (lastFailed) return { id: "backup", tone: "problem", text: "Last backup failed", when: formatWhen(lastFailed.finished_at, backups.timezone) };
  // The backups could not be listed: there may well be some.
  if (last === undefined && backups.snapshots_error) return { id: "backup", tone: "neutral", text: "Backups not listed" };
  if (last === undefined) {
    return state !== "recovery_required" && awaitsFirstNightly(backups.waits_first_nightly, createdAt, now)
      ? { id: "backup", tone: "neutral", text: "First backup at the next nightly backup", when: `${backups.nightly_at || "02:30"} server time` }
      : { id: "backup", tone: "attention", text: "No backup yet" };
  }
  const when = formatWhen(new Date(last).toISOString(), backups.timezone);
  return { id: "backup", tone: backupDaysOld(last, now) === undefined ? "ok" : "attention", text: "Backed up", when };
}

// The header's lights, in reading order. A partly deleted website has no
// hosting account, so only its state is said. aliases and
// certificates_set_up tell whether certificates are set up on this server.
export function headerFacts(site: Pick<WebsiteDetail, "state" | "https" | "created_at"> & Partial<Pick<WebsiteDetail, "aliases" | "certificates_set_up">>, backups: SiteBackups | undefined, backupsFailed: boolean, now: Date = new Date()): Fact[] {
  if (site.state === "partly_deleted") return [stateFact(site.state)];
  return [stateFact(site.state), certificateFact(site.https, now, certificatesOff({ aliases: site.aliases ?? [], certificates_set_up: site.certificates_set_up })), backupFact(backups, backupsFailed, now, site.created_at, site.state)];
}

// Whether the viewer may change the website's PHP, folder or state, or
// delete it: the Settings page's own actions. A customer's login may not.
export const siteActionsFor = (can: (route: string) => boolean): boolean => can("POST /api/v1/websites/sites/{account_id}/php") || can("POST /api/v1/websites/sites/{account_id}/folder")
  || can("POST /api/v1/websites/sites/{account_id}/state") || can("POST /api/v1/websites/sites/{account_id}/delete");

// The pages of a website's panel, in its menu's order. Settings
// is there for a login that may change PHP, suspend or delete (an admin's,
// siteActions), and for one that may read the website's PHP settings
// (readsPhpSettings: a customer's, which reads them there and is told who
// can change them). A partly deleted website has no PHP settings left to
// read, so a customer's login has no Settings page on it, unless it is the
// page being shown.
// admin: an admin in its own view, who also has Terminal. toolsOff: what the
// website's plan leaves out for this login (toolsOffFor in site-page.ts).
export function websiteSections(state: string, siteActions: boolean, current?: SiteTabId, readsPhpSettings = false, admin = false, toolsOff: readonly string[] = []): SiteTab[] {
  return tabsFor("advanced", state, current, siteActions || (readsPhpSettings && state !== "partly_deleted"), admin, toolsOff);
}

// Pending says the alias lacks coverage, not that an order is in progress.
// temporary: the website answers https with a temporary certificate, every
// alias with it, so none is "http only".
export function aliasFact(https: AliasHttps, temporary = false): Pick<Fact, "tone" | "text"> {
  switch (https) {
    case "on": return { tone: "ok", text: "HTTPS" };
    case "pending": return { tone: "neutral", text: "No certificate yet" };
    case "waiting_for_dns": return { tone: "attention", text: "Check DNS" };
    case "not_in_certificate": return { tone: "attention", text: "Not in your certificate" };
    default: return { tone: "neutral", text: temporary ? "No certificate" : "http only" };
  }
}

// The checklist's lines that need the person: the rest is already in the
// header's lights. A website waiting for its first nightly backup has a
// line that needs no look (backupLine in site-page.ts), so it is not one.
export function needsAttention(lines: HealthLine[]): HealthLine[] {
  return lines.filter((line) => line.state === "attention" || line.state === "problem");
}

// ---- The websites list ----------------------------------------------------------

// Search, filters and order of the list of websites. They are kept in the
// address (?q=, ?status=, ?customer=, ?sort=), so a reload or a shared link
// shows the same list. Only what the list already knows is offered: a website's name and
// other domains, its state and, for an admin, the customer logins that can
// open it.

export type WebsiteStatusFilter = "all" | "live" | "suspended" | "attention";
export type WebsiteCustomerFilter = "any" | "none";
export type WebsiteSort = "newest" | "name" | "disk" | "full" | "traffic" | "php";
// plan: a plan's name, noPlan for the websites without one, "" for any.
export interface WebsiteListFilter { query: string; status: WebsiteStatusFilter; customer: WebsiteCustomerFilter; plan: string; sort: WebsiteSort }

// What the Plan column calls a website without a plan. The server lets no
// plan have this name (ValidateName in internal/plans).
export const noPlan = "custom";

export const noWebsiteFilter: WebsiteListFilter = { query: "", status: "all", customer: "any", plan: "", sort: "newest" };

// A list with fewer rows than this is read at a glance and gets no search
// box, unless the address already carries a filter.
export const searchFromRows = 2;

// The status filter's choices. Every state is in exactly one of them: Live
// (active), Suspended, and Needs attention for the rest (needs review,
// partly deleted, or a state this panel does not know).
export const websiteStatusOptions: readonly { value: WebsiteStatusFilter; label: string }[] = [
  { value: "all", label: msg("All statuses") },
  { value: "live", label: msg("Live") },
  { value: "suspended", label: msg("Suspended") },
  { value: "attention", label: msg("Needs attention") },
];

// The plan filter's choices: each plan that a website of the list is on, by
// name, then the websites without one. asked: what the address asks for,
// which stays a choice when no website is on it (a link from before the plan
// had another name), so that the list says why it is empty. Fewer than two
// choices tell nothing apart, and there is no filter.
export function websitePlanOptions(sites: readonly PlannedWebsite[], asked: string): { value: string; label: string }[] {
  const names = new Map<string, string>();
  for (const site of sites) if (site.plan) names.set(site.plan.name.toLowerCase(), site.plan.name);
  const wanted = asked.toLowerCase();
  if (asked && wanted !== noPlan && !names.has(wanted)) names.set(wanted, asked);
  const choices = [...names.values()].sort((a, b) => a.localeCompare(b)).map((name) => ({ value: name, label: name }));
  if (wanted === noPlan || sites.some(withoutPlan)) choices.push({ value: noPlan, label: msg("Custom, no plan") });
  return asked || choices.length > 1 ? [{ value: "", label: msg("Any plan") }, ...choices] : [];
}

interface PlannedWebsite { state: string; plan?: { name: string }; plan_unknown?: boolean }
// A partly deleted website has no plan and no limits of its own either.
const withoutPlan = (site: PlannedWebsite) => !site.plan && !site.plan_unknown && site.state !== "partly_deleted";

// Whether the plan filter keeps a website. One whose plan the server could
// not tell stays: the list never hides a website for a reason it cannot show.
function onPlan(site: PlannedWebsite, asked: string): boolean {
  if (!asked || site.plan_unknown) return true;
  return asked.toLowerCase() === noPlan ? withoutPlan(site) : site.plan?.name.toLowerCase() === asked.toLowerCase();
}

// The order's choices; the server's own order is the first.
export const websiteSortOptions: readonly { value: WebsiteSort; label: string }[] = [
  { value: "newest", label: msg("Newest first") },
  { value: "name", label: msg("Name, A to Z") },
  { value: "disk", label: msg("Most disk space used") },
  { value: "full", label: msg("Closest to its disk limit") },
  { value: "traffic", label: msg("Most traffic this month") },
  { value: "php", label: msg("Oldest PHP version") },
];

// The websites in the order asked for. One whose use or PHP version the
// server did not report, or that has no disk limit to be close to, comes
// last; equal ones keep the order they came in.
export function sortWebsites<T extends { domain: string; php_version?: string; usage?: { disk_used_bytes: number; disk_limit_bytes: number; traffic_bytes: number } }>(sites: readonly T[], sort: WebsiteSort): T[] {
  if (sort === "newest") return [...sites];
  if (sort === "name") return [...sites].sort((a, b) => a.domain.localeCompare(b.domain));
  if (sort === "php") {
    // "8.10" is newer than "8.9".
    const age = ({ php_version }: T) => { const [major, minor] = (php_version ?? "").split(".").map(Number); return major ? major * 1000 + (minor || 0) : Infinity; };
    return [...sites].sort((a, b) => { const x = age(a), y = age(b); return x === y ? 0 : x < y ? -1 : 1; });
  }
  const measure = ({ usage }: T) => !usage ? -1 : sort === "disk" ? usage.disk_used_bytes : sort === "traffic" ? usage.traffic_bytes : usage.disk_limit_bytes ? usage.disk_used_bytes / usage.disk_limit_bytes : -1;
  return [...sites].sort((a, b) => measure(b) - measure(a));
}

// The table's own name, for a screen reader.
const captions: Record<WebsiteSort, string> = { newest: msg("Your websites, newest first"), name: msg("Your websites, by name, A to Z"), disk: msg("Your websites, most disk space used first"), full: msg("Your websites, closest to the disk limit first"), traffic: msg("Your websites, most traffic this month first"), php: msg("Your websites, oldest PHP version first") };
export const websitesCaption = (sort: WebsiteSort, say: Say = english): string => say(captions[sort]);

export function websiteStatusGroup(state: string): Exclude<WebsiteStatusFilter, "all"> {
  return state === "active" ? "live" : state === "suspended" ? "suspended" : "attention";
}

const maxQuery = 100;
// One value of the address's search part. The router reads ?q=12 as a
// number and ?q=true as a boolean; both are text someone typed.
const searchText = (value: unknown): string => typeof value === "string" ? value : typeof value === "number" || typeof value === "boolean" ? String(value) : "";
// The words of a search, lowercase. Every word must be found.
const words = (query: string): string[] => query.toLowerCase().split(/\s+/).filter(Boolean);

// What the address asks for. A value it does not know reads as no filter,
// so an old or mistyped link still shows the list.
export function websiteListFilter(search: Readonly<Record<string, unknown>>): WebsiteListFilter {
  const status = searchText(search.status), sort = searchText(search.sort);
  return {
    query: searchText(search.q).slice(0, maxQuery),
    status: status === "live" || status === "suspended" || status === "attention" ? status : "all",
    customer: searchText(search.customer) === "none" ? "none" : "any",
    plan: searchText(search.plan).slice(0, maxQuery),
    sort: sort === "name" || sort === "disk" || sort === "full" || sort === "traffic" || sort === "php" ? sort : "newest",
  };
}

// The filter as the address keeps it: only what differs from the whole
// list, newest first. undefined takes the key out of the address.
export function websiteListSearch(filter: WebsiteListFilter): { q: string | undefined; status: string | undefined; customer: string | undefined; plan: string | undefined; sort: string | undefined } {
  return {
    q: filter.query.trim() ? filter.query.slice(0, maxQuery) : undefined,
    status: filter.status === "all" ? undefined : filter.status,
    customer: filter.customer === "any" ? undefined : filter.customer,
    plan: filter.plan || undefined,
    sort: filter.sort === "newest" ? undefined : filter.sort,
  };
}

export function websiteFilterActive(filter: WebsiteListFilter): boolean {
  return filter.query.trim() !== "" || filter.status !== "all" || filter.customer !== "any" || filter.plan !== "";
}

interface ListedWebsite extends PlannedWebsite { account_id: string; domain: string; username?: string; aliases: readonly { name: string }[]; note?: { text: string } }

// The websites the search and filters leave, in the order given. customers
// is each website's ID to the usernames of the customer logins that can open
// it. Without it (a customer's own list, or the customers could not be read)
// the customer filter is not applied and names are not searched: the list
// never hides a website for a reason it cannot show.
export function filterWebsites<T extends ListedWebsite>(sites: readonly T[], filter: WebsiteListFilter, customers?: ReadonlyMap<string, readonly string[]>): T[] {
  const terms = words(filter.query);
  return sites.filter((site) => {
    if (filter.status !== "all" && websiteStatusGroup(site.state) !== filter.status) return false;
    if (!onPlan(site, filter.plan)) return false;
    const names = customers?.get(site.account_id) ?? [];
    if (customers && filter.customer === "none" && names.length > 0) return false;
    if (terms.length === 0) return true;
    const fields = [site.domain, ...(site.username ? [site.username] : []), ...site.aliases.map((alias) => alias.name), ...names, ...(site.note ? [site.note.text] : [])].map((value) => value.toLowerCase());
    return terms.every((term) => fields.some((field) => field.includes(term)));
  });
}

// What was asked, for the sentence that says nothing matches ("None of
// the 12 websites matches …"): the search "shop", the status Suspended,
// "No customer", the plan Starter.
export function websiteFilterWords(filter: WebsiteListFilter, say: Say = english): string {
  const query = filter.query.trim();
  return [
    ...(query ? [say('the search "{query}"', { query })] : []),
    ...(filter.status !== "all" ? [say("the status {status}", { status: say(websiteStatusOptions.find((option) => option.value === filter.status)?.label ?? filter.status) })] : []),
    ...(filter.customer === "none" ? [`"${say("No customer")}"`] : []),
    ...(filter.plan ? [filter.plan.toLowerCase() === noPlan ? `"${say("Custom, no plan")}"` : say("the plan {plan}", { plan: filter.plan })] : []),
  ].join(", ");
}

// "12 websites", or "3 of 12 websites" while a search or filter is on, so
// the count never reads as the whole list when it is not.
export function websitesCountText(shown: number, total: number, filtered: boolean, say: Say = english): string {
  if (total === 0) return "";
  const all = total === 1 ? say("1 website") : say("{n} websites", { n: total });
  return filtered ? say("{shown} of {all}", { shown, all }) : all;
}

// The Customer column of one website, as names that can each be a link. It
// reads the same as customerLabel (lib/website-customers): one or two names
// in full, then the first name "and N more".
export function customerNames(usernames: readonly string[]): { shown: string[]; more: number } {
  if (usernames.length <= 2) return { shown: [...usernames], more: 0 };
  return { shown: [usernames[0]], more: usernames.length - 1 };
}
