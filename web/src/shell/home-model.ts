import type { ServerReport } from "../lib/api";
import type { Params, Say } from "@/lib/i18n";
import { alertSettings, findingImpact, findingTone, fixHref, fixLink, homeAlertWords, offerMessages, shortDetail } from "../lib/alerts-api";
import type { AlertsState, FindingImpact } from "../lib/alerts-api";
import type { CustomerLogin } from "../lib/customers-api";
import { getStartedProgress, getStartedSteps, nextStep } from "../lib/get-started";
import type { Reading, ServerState, Step, StepId } from "../lib/get-started";
import { backUpStep, daysNote } from "../lib/backup-status";
import { certificatesOffCause, certificatesOffNone, certificatesOffOn, certificatesSetUp, customerServer, plain, renewalNotice, renewalRetry } from "../lib/dns-help";
import type { InstallerStep } from "../lib/dns-help";
import { formatWhen, recentBackupHours } from "../lib/site-backups-api";
import { awaitsFirstNightly, backupDaysOld, folderChanged, lastBackupAge, notBackedUpFor, siteTab, tabLeftOut, toolsOffFor } from "../lib/site-page";
import { diskUse, trafficUse } from "../lib/site-tools-api";
import type { ApiToken, TokenList } from "../lib/tokens-api";
import { limitsSummary, websiteKindName } from "../lib/websites-api";
import type { Website, WebsiteUsage } from "../lib/websites-api";
import type { WebsiteJob } from "../lib/wordpress-api";
import { backupNote, noBackupRecord } from "../lib/website-view";
import { hostLabel, serverWordsForCustomer } from "../lib/your-host";
import type { Problem } from "../components/problem-alert";
import type { StatusTone } from "../components/ui/status-light";
import { formatBytes, formatDateTime, formatNumber } from "../lib/format";

// What Home shows, from what the API reports. The admin's Home (homeModel):
// the "This server" strip (the figures that matter, each with a status
// light), what needs attention now, the Get started steps while setup is not
// done, the websites, and the one primary action. A customer's Home
// (customerHome, at the end): its own websites and nothing of the server.
// Pure: the readings come in, the screen's content comes out, so the rules
// are tested without a browser (home-model.test.mjs).

// The status light's tones (components/ui/status-light): success, as it should be;
// warning, needs a look soon; danger, broken or at risk now; neutral,
// nothing to judge yet (no websites, still reading).
export type Tone = StatusTone;

export interface Figure {
  id: "websites" | "certificates" | "backups" | "disk";
  label: string;
  // The large figure: a count, a percentage or one word.
  value: string;
  // One short line under it.
  detail: string;
  tone: Tone;
  to: string;
}

export interface Attention {
  id: string;
  tone: "warning" | "danger";
  title: string;
  detail: string;
  // hash: a part of the page to land on ("alerts" on Settings).
  action: { label: string; to: string; hash?: string };
  // The installer's step, shown under detail with its command in a block
  // (Home.tsx): certificates not set up on this server.
  install?: InstallerStep;
  // What it puts at risk, which orders the list (attentionOrder).
  impact: Impact;
  // Where it came from: Home's own readings, or the server's checks
  // (GET /api/v1/alerts).
  source: "home" | "alerts";
}

// The order of "Needs attention": what stops visitors reaching a website
// first (a website that needs repair, an expired certificate), then what
// loses data or stops it being kept (no backups, a failed backup or
// restore test, a disk about to fill, a website out of disk space, a
// website not backed up for over 2 days or not yet), then a
// setup or move that failed, then what needs a look soon (a disk or a
// website getting full, a certificate not renewed, a website with none, an
// API token or a setup link that ends or ended). Within each, problems
// before warnings, then the order they were found.
export type Impact = FindingImpact | "failed";
export const attentionOrder: readonly Impact[] = ["visitors", "data", "failed", "soon"];
export function orderAttention(items: readonly Attention[]): Attention[] {
  const rank = (a: Attention) => attentionOrder.indexOf(a.impact) * 2 + (a.tone === "danger" ? 0 : 1);
  return items.map((item, index) => ({ item, index })).sort((a, b) => rank(a.item) - rank(b.item) || a.index - b.index).map((x) => x.item);
}

// The server's checks, as Home shows them. none: this viewer does not read
// them (a customer, an admin viewing as one).
export interface HomeAlerts {
  state: "none" | "loading" | "read" | "unread";
  // Findings exist and no webhook address is saved: "Get these as messages".
  offerMessages: boolean;
}

export interface SiteRow {
  id: string;
  domain: string;
  kind: string;
  state: { tone: Tone; word: string };
  https: { tone: Tone; word: string };
  to: string;
}

export interface HomeInput extends ServerState {
  server?: ServerReport;
  now?: Date;
  // The admin hid Get started once it was complete (this browser only).
  setupHidden?: boolean;
  // The server's checks (GET /api/v1/alerts); left out for a viewer that
  // may not read them.
  alerts?: Reading<AlertsState>;
  // The API tokens (GET /api/v1/session/tokens), for the ones about to
  // end; left out for a viewer that may not read them.
  tokens?: Reading<TokenList>;
}

export interface HomeModel {
  strip: Figure[];
  attention: Attention[];
  setup: { shown: boolean; steps: Step[]; done: number; total: number; complete: boolean; next?: StepId; checking: boolean };
  sites: { rows: SiteRow[]; total: number; loading: boolean; error?: string };
  // No website yet: Get started leads the page, and the empty list is left out.
  fresh: boolean;
  // The one filled button on Home: what to do first.
  primary: { label: string; to: string; hash?: string; source: "attention" | "setup" | "default" };
  alerts: HomeAlerts;
  // "Nothing needs attention": Home's own readings arrived and found nothing,
  // Get started is not shown, AND the server's checks were read and found
  // nothing (or this viewer does not read them). Not while anything is still
  // reading or could not be read: the websites, the jobs, backup storage,
  // the customer logins, and the API tokens when this viewer reads them.
  allClear: boolean;
}

const day = (iso: string) => formatDateTime(iso, "date");
const plural = (n: number, one: string, many: string) => `${formatNumber(n)} ${n === 1 ? one : many}`;
const sitePage = (site: Pick<Website, "account_id">, tab = "") => `/websites/sites/${site.account_id}${tab ? `/${tab}` : ""}`;
const dayMs = 86_400_000;

// A certificate that ends within this many days has missed its renewal: the
// panel renews 30 days before the end.
export const renewalOverdueDays = 14;
// Disk in use, in percent, from which a volume needs a look, and from which
// it is about to fill up.
export const diskWarnPercent = 85;
export const diskBadPercent = 95;
// An API token that ends within this many days needs a new one made and
// put in the programs that use it.
export const tokenWarnDays = 14;
// At most this many names in an item that groups several.
export const namesShown = 3;

// "a", "a and b", "a, b and c", "a, b, c and 2 more".
export function nameList(names: readonly string[], shown = namesShown): string {
  const rest = names.length - shown;
  const parts = rest > 0 ? [...names.slice(0, shown), `${formatNumber(rest)} more`] : [...names];
  return parts.length <= 1 ? parts.join("") : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;
}

// A website that has reached the line the website page warns from
// (site-tools-api.ts diskUse: usageWarningPercent of its own disk limit,
// not rounded, so 79.6% is not yet 80%), fullest first. A partly deleted
// website has no hosting account left to fill; no limit, nothing to reach.
export function websitesNearDiskLimit(sites: readonly Website[]): { site: Website; disk: ReturnType<typeof diskUse>; share: number }[] {
  return sites.flatMap((site) => {
    if (site.state === "partly_deleted" || !site.usage) return [];
    const disk = diskUse(site.usage);
    return disk.near ? [{ site, disk, share: site.usage.disk_used_bytes / site.usage.disk_limit_bytes }] : [];
  }).sort((a, b) => b.share - a.share);
}

// An API token that has ended and is still listed (the server keeps it
// until it is revoked), or that ends within tokenWarnDays: the first to end
// first.
export function tokensEnding(tokens: readonly ApiToken[], now: Date): { token: ApiToken; ended: boolean }[] {
  return tokens.flatMap((token) => {
    const ends = Date.parse(token.expires_at);
    if (!token.expired && !(ends - now.getTime() <= tokenWarnDays * dayMs)) return [];
    return [{ token, ended: token.expired || ends <= now.getTime() }];
  }).sort((a, b) => Date.parse(a.token.expires_at) - Date.parse(b.token.expires_at));
}

// A customer login whose setup link ran out before the customer used it,
// as the Customers page marks it ("Setup link expired"). A login whose
// sign-in the admin turned off is left out, as Customers and Get started
// leave it out.
export function setupLinksExpired(logins: readonly CustomerLogin[], now: Date): CustomerLogin[] {
  return logins.filter((login) => !login.disabled && login.setup !== "done"
    && (login.setup === "expired" || (login.setup_expires_at !== null && Date.parse(login.setup_expires_at) <= now.getTime())));
}

export function certificateOf(site: Pick<Website, "https">, now: Date): { state: "none" | "valid" | "ending" | "expired"; until?: Date } {
  if (!site.https.on) return { state: "none" };
  if (!site.https.not_after) return { state: "valid" };
  const until = new Date(site.https.not_after);
  if (Number.isNaN(until.getTime())) return { state: "valid" };
  if (until.getTime() <= now.getTime()) return { state: "expired", until };
  if (until.getTime() - now.getTime() <= renewalOverdueDays * dayMs) return { state: "ending", until };
  return { state: "valid", until };
}

// A certificate not renewed (certificateOf, state "ending"), in the words
// of the website's Domains and SSL page (renewalNotice in dns-help.ts): its
// cause, and what follows. certificatesOff: certificates are not set up on
// this server, as the list shows it (certificatesOffOn: the server's
// certificates_set_up, or from a server before it any website's alias
// with https "off"; the setting is the server's, so one website tells it
// for all; where an older server's websites have no such alias, Home
// cannot tell). Otherwise the
// list says whether the website's folder was changed, so that cause is
// named; otherwise the notice's own: the panel does not show why, and DNS
// is the most common cause. Home lists it only for a website that runs.
// canFiles: a customer's login may open the website's Files, its step for
// a changed folder.
function notRenewed(site: Website, until: Date, now: Date, admin: boolean, certificatesOff: boolean, hostName?: string, canFiles = false) {
  return renewalNotice({ domain: site.domain, day: day(until.toISOString()), daysLeft: Math.ceil((until.getTime() - now.getTime()) / dayMs), copied: site.https.source === "copied",
    canCheck: false, address: { state: "unknown" }, admin, hostName, certificatesOff, folderChanged: site.site_folder_changed, state: site.state, canFiles });
}

// A website's last backup as the list carries it (last_backup, the panel's
// own record), by the rule of the website's Overview and the Backups page:
// old, when it succeeded more than recentBackupHours ago (backupDaysOld, in
// whole days); none, when the panel has no record of one and a nightly
// backup should have taken it or none is sure to come (not
// awaitsFirstNightly: the server's waits_first_nightly in the Websites
// list, which both Homes read; from a server older than it, made more than
// recentBackupHours ago). A failed one has its own item. Only a
// website the nightly backup takes, active or suspended (TakesNightly in
// internal/sitebackups/manager.go; the list carries no nightly flag): one
// whose hosting account needs a check is skipped at night and refused by
// Back up now (backupReadySite in internal/api/backups.go), and has its
// own item; a partly deleted one has nothing to back up.
export function backupAge(site: Website, now: Date): { state: "old"; days: number; when: string } | { state: "none" } | undefined {
  if (site.state !== "active" && site.state !== "suspended") return undefined;
  const last = site.last_backup;
  if (!last) return awaitsFirstNightly(site.waits_first_nightly, site.created_at, now) ? undefined : { state: "none" };
  if (last.status !== "succeeded") return undefined;
  const days = backupDaysOld(Date.parse(last.finished_at), now);
  return days === undefined ? undefined : { state: "old", days, when: formatWhen(last.finished_at) };
}

export function siteState(state: string): { tone: Tone; word: string } {
  if (state === "active") return { tone: "success", word: "Live" };
  if (state === "suspended") return { tone: "warning", word: "Suspended" };
  if (state === "recovery_required") return { tone: "danger", word: "Needs repair" };
  if (state === "partly_deleted") return { tone: "danger", word: "Partly deleted" };
  return { tone: "neutral", word: "Unknown" };
}

function httpsWord(site: Website, now: Date): { tone: Tone; word: string } {
  const c = certificateOf(site, now);
  if (c.state === "none") return { tone: "warning", word: "No certificate" };
  if (c.state === "expired") return { tone: "danger", word: "Certificate expired" };
  if (c.state === "ending") return { tone: "warning", word: `HTTPS until ${day(c.until!.toISOString())}` };
  return { tone: "success", word: c.until ? `HTTPS until ${day(c.until.toISOString())}` : "HTTPS" };
}

const data = <T>(r: Reading<T>): T | undefined => "data" in r ? r.data : undefined;
const failed = (r: Reading<unknown>): string | undefined => "error" in r ? r.error : undefined;

// The latest job for each domain, newest first: a failure that a later try
// fixed is not news any more.
export function failedJobs(jobs: readonly WebsiteJob[]): WebsiteJob[] {
  const latest = new Map<string, WebsiteJob>();
  for (const job of [...jobs].sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at))) {
    const key = `${job.kind === "migration" ? "move" : "create"} ${job.domain || job.id}`;
    if (!latest.has(key)) latest.set(key, job);
  }
  return [...latest.values()].filter((job) => job.state === "failed");
}

type Disk = ServerReport["storage"]["disks"][number];
const diskName = (disk: Disk, index: number) => disk.label || `Disk ${index + 1}`;
function fullest(server?: ServerReport): { disk: Disk; index: number } | undefined {
  const disks = server?.storage.available ? server.storage.disks : [];
  let best: { disk: Disk; index: number } | undefined;
  disks.forEach((disk, index) => {
    if (!disk.available || disk.used_percent === null) return;
    if (!best || disk.used_percent > (best.disk.used_percent ?? 0)) best = { disk, index };
  });
  return best;
}
const gib = (bytes: number | null) => bytes === null ? "" : `${formatBytes(bytes)} free`;

// The nightly backup time is the server's wall clock ("02:30" in its time
// zone); the reader sees it on their own clock. Today's date in that zone
// fixes which offset applies (summer time).
export function nightlyTime(hhmm: string, timeZone: string, now: Date): string {
  const match = /^(\d{1,2}):(\d{2})$/.exec(hhmm);
  if (!match) return hhmm;
  let zone: Intl.DateTimeFormat;
  try { zone = new Intl.DateTimeFormat("en-US", { timeZone, hourCycle: "h23", year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric" }); }
  catch { return hhmm; }
  const wall = (at: Date) => {
    const p = Object.fromEntries(zone.formatToParts(at).map((x) => [x.type, Number(x.value)]));
    return Date.UTC(p.year, p.month - 1, p.day, p.hour % 24, p.minute);
  };
  const today = Object.fromEntries(zone.formatToParts(now).map((x) => [x.type, Number(x.value)]));
  const guess = Date.UTC(today.year, today.month - 1, today.day, Number(match[1]), Number(match[2]));
  const offset = wall(new Date(guess)) - guess;
  return formatDateTime(new Date(guess - offset), "time");
}

export function homeModel(input: HomeInput): HomeModel {
  const now = input.now ?? new Date();
  const steps = getStartedSteps(input);
  const progress = getStartedProgress(steps);
  const checking = steps.some((s) => s.status === "Checking…");
  // Hidden once complete, and kept away while the readings load so it does
  // not flash; it comes back if a step stops being done. A restricted viewer
  // has no steps, so no Get started.
  const setupShown = steps.length > 0 && !(input.setupHidden && (progress.complete || checking));
  const sites = data(input.websites) ?? [];
  const active = sites.filter((s) => s.state === "active");
  const storage = data(input.backups);
  const jobs = data(input.jobs) ?? [];

  // The strip.
  const broken = sites.filter((s) => siteState(s.state).tone === "danger").length;
  const websites: Figure = !data(input.websites)
    ? { id: "websites", label: "Websites", value: "–", detail: failed(input.websites) ? "Could not read" : "Reading", tone: "neutral", to: "/websites" }
    : { id: "websites", label: "Websites up", value: `${active.length} of ${sites.length}`, detail: sites.length === 0 ? "None yet" : broken ? `${broken} need repair` : active.length === sites.length ? "All running" : `${sites.length - active.length} suspended`,
      tone: sites.length === 0 ? "neutral" : broken ? "danger" : active.length === sites.length ? "success" : "warning", to: "/websites" };
  const certs = active.map((s) => ({ site: s, ...certificateOf(s, now) }));
  const valid = certs.filter((c) => c.state === "valid" || c.state === "ending");
  const expired = certs.filter((c) => c.state === "expired");
  const ending = certs.filter((c) => c.state === "ending");
  const next = valid.filter((c) => c.until).sort((a, b) => a.until!.getTime() - b.until!.getTime())[0];
  const certificates: Figure = {
    id: "certificates", label: "Certificates", value: active.length ? `${valid.length} of ${active.length}` : "–",
    detail: !active.length ? "None yet" : expired.length ? `${plural(expired.length, "expired", "expired")}` : valid.length < active.length ? `${plural(active.length - valid.length, "website has none", "websites have none")}` : next ? `Next ends ${day(next.until!.toISOString())}` : "All valid",
    tone: !active.length ? "neutral" : expired.length ? "danger" : ending.length || valid.length < active.length ? "warning" : "success", to: input.restricted ? "/websites" : "/server/certificates",
  };
  const drill = storage?.last_drill;
  const backups: Figure = !storage
    ? { id: "backups", label: "Backups", value: "–", detail: failed(input.backups) ? "Could not read" : "Reading", tone: "neutral", to: "/server/backups" }
    : !storage.configured
      ? { id: "backups", label: "Backups", value: "Off", detail: "No backup storage", tone: sites.length ? "danger" : "neutral", to: "/server/backups" }
      : { id: "backups", label: "Backups", value: "Nightly", detail: `At ${nightlyTime(storage.nightly_at || "02:30", storage.timezone || "UTC", now)} · ${drill ? `restore test ${drill.passed ? "passed" : "failed"} ${day(drill.checked_at)}` : "no restore test yet"}`,
        tone: drill ? (drill.passed ? "success" : "danger") : "warning", to: "/server/backups" };
  const top = fullest(input.server);
  const used = top?.disk.used_percent ?? null;
  const disk: Figure = top && used !== null
    ? { id: "disk", label: "Disk in use", value: `${Math.round(used)}%`, detail: `${diskName(top.disk, top.index)} · ${gib(top.disk.free_bytes)}`, tone: used >= diskBadPercent ? "danger" : used >= diskWarnPercent ? "warning" : "success", to: "/server/storage" }
    : { id: "disk", label: "Disk in use", value: "–", detail: input.server ? "Not measured" : "Reading", tone: "neutral", to: "/server/storage" };

  // What needs attention: every problem in one list, worst first, also when
  // a Get started step covers it, so the count is the whole story.
  // `covers` names the problem as the server's checks key it
  // (internal/alerts: "disk:<volume id>", "certificate:<website id>"), so a
  // finding about the same thing is not listed twice.
  const own: (Attention & { covers?: string })[] = [];
  const add = (item: Omit<Attention, "source">, covers?: string) => own.push({ ...item, source: "home", ...(covers ? { covers } : {}) });
  for (const job of failedJobs(jobs)) {
    const move = job.kind === "migration";
    const name = job.domain || "a website";
    add({ id: `job-${job.id}`, tone: "danger", impact: "failed", title: move ? `The move of ${name} stopped` : `Creating ${name} failed`,
      detail: job.error?.why || job.error?.what || day(job.updated_at), action: { label: "See what happened", to: move ? `/websites/move/${job.id}` : `/websites/jobs/${job.id}` } });
  }
  for (const site of sites.filter((s) => siteState(s.state).tone === "danger")) {
    const recovery = site.state === "recovery_required";
    add({ id: `site-${site.account_id}`, tone: "danger", impact: "visitors", title: `${site.domain} ${siteState(site.state).word.toLowerCase()}`,
      detail: recovery ? "Changes to hosting accounts are on hold until this account is checked." : "Its page says what to do.",
      action: recovery ? { label: "Open its Settings page", to: sitePage(site, "settings") } : { label: "Open it", to: sitePage(site) } });
  }
  // Certificates not set up on this server (certificatesOffOn): an expired
  // certificate is not renewed and a missing one never comes, so Home says
  // why instead of promising one.
  const certificatesOff = certificatesOffOn(sites);
  for (const c of expired) {
    const folder = !certificatesOff && c.site.state === "active" && c.site.site_folder_changed;
    const ended = `Ended ${day(c.until!.toISOString())}`;
    const detail = certificatesOff ? `${ended}. ${certificatesOffCause()}` : folder
      ? `${ended}. The website's folder changed, so the panel cannot install a new certificate.` : ended;
    add({ id: `cert-${c.site.account_id}`, tone: "danger", impact: "visitors", title: `${c.site.domain}: certificate expired`, detail,
      action: folder ? { label: "Open Settings", to: sitePage(c.site, "settings") } : { label: "Open Domains and SSL", to: sitePage(c.site, "domains") } }, `certificate:${c.site.account_id}`);
  }
  // A certificate not renewed: why, as its Domains and SSL page says it.
  // Certificates not set up: the step, with Domains and SSL, which shows
  // the installer's command. A changed folder is fixed on the website's
  // Settings page; otherwise the domain is checked on Domains and SSL.
  for (const c of ending) {
    const notice = notRenewed(c.site, c.until!, now, true, certificatesOff);
    const folder = notice.why === "folder-changed";
    const ends = `Ends ${day(c.until!.toISOString())}. ${plain(notice.cause)}`;
    add({ id: `cert-${c.site.account_id}`, tone: "warning", impact: "soon", title: `${c.site.domain}: certificate not renewed`, detail: notice.why === "dns" ? `${ends} ${renewalRetry}` : `${ends} ${plain(notice.next)}`, action: folder ? { label: `Open ${siteTab("settings").label}`, to: sitePage(c.site, "settings") } : { label: "Open Domains and SSL", to: sitePage(c.site, "domains") } }, `certificate:${c.site.account_id}`);
  }
  const disks = input.server?.storage.available ? input.server.storage.disks : [];
  disks.forEach((d, index) => {
    if (!d.available || d.used_percent === null || d.used_percent < diskWarnPercent) return;
    const bad = d.used_percent >= diskBadPercent;
    add({ id: `disk-${d.id}`, tone: bad ? "danger" : "warning", impact: bad ? "data" : "soon", title: `${diskName(d, index)} is ${Math.round(d.used_percent)}% full`,
      detail: gib(d.free_bytes), action: { label: "Open Storage", to: "/server/storage" } }, `disk:${d.id}`);
  });
  // A website near its own disk limit, at the website page's line: its page,
  // or the list (whose Disk column shows each) when several are.
  const filling = websitesNearDiskLimit(sites);
  if (filling.length) {
    const full = filling.filter((f) => f.disk.full).length;
    const one = filling.length === 1 ? filling[0] : undefined;
    add({ id: "website-disk", tone: full ? "danger" : "warning", impact: full ? "data" : "soon",
      title: one ? (one.disk.full ? `${one.site.domain} has used all of its disk space` : `${one.site.domain} has used ${one.disk.percent}% of its disk space`)
        : full === filling.length ? `${filling.length} websites have used all of their disk space`
        : full ? `${filling.length} websites are at or near their disk limit` : `${filling.length} websites are near their disk limit`,
      detail: one ? `${one.disk.used} of ${one.disk.limit}. ${one.disk.full ? "Uploads and updates of the website can fail until there is room." : "When it is full, uploads and updates of the website can fail."}`
        : `${nameList(filling.map((f) => `${f.site.domain} (${f.disk.full ? "full" : `${f.disk.percent}%`})`))}. A website whose disk space is full cannot take uploads or updates.`,
      action: one ? { label: "Open the website", to: sitePage(one.site) } : { label: "Open Websites", to: "/websites" } });
  }
  if (storage && !storage.configured && sites.length) add({ id: "backups-off", tone: "danger", impact: "data", title: "No website is backed up", detail: "Backup storage is not set up.", action: { label: "Set up backups", to: "/server/backups" } });
  if (drill && !drill.passed) add({ id: "drill-failed", tone: "danger", impact: "data", title: `Restore test failed on ${drill.domain || "a website"}`, detail: day(drill.checked_at), action: { label: "Open Backups", to: "/server/backups" } });
  // Websites not backed up for over 2 days, and never backed up, as the
  // Backups page names them (backup-status.ts), while backup storage is set
  // up (without it, "No website is backed up" says it of all of them). One
  // website: its Backups page, where it is backed up; several: the Backups
  // page, which names each with a link.
  if (storage?.configured) {
    const ages = sites.flatMap((site) => { const age = backupAge(site, now); return age ? [{ site, age }] : []; });
    const old = ages.flatMap(({ site, age }) => age.state === "old" ? [{ site, ...age }] : []);
    const never = ages.filter(({ age }) => age.state === "none").map(({ site }) => site);
    const one = (site: Website) => ({ label: "Open its Backups page", to: sitePage(site, "backups") });
    if (old.length) add({ id: "backup-old", tone: "warning", impact: "data",
      title: old.length === 1 ? `${old[0].site.domain}: ${notBackedUpFor}` : `${old.length} websites ${notBackedUpFor}`,
      detail: old.length === 1 ? `${lastBackupAge(old[0].days, old[0].when)} ${backUpStep(1)}` : `${nameList(old.map((o) => `${o.site.domain}${daysNote(o.days)}`))}. ${backUpStep(old.length)}`,
      action: old.length === 1 ? one(old[0].site) : { label: "Open Backups", to: "/server/backups" } });
    if (never.length) add({ id: "backup-never", tone: "warning", impact: "data",
      title: never.length === 1 ? `${never[0].domain}: no backup yet` : `${never.length} websites have no backup yet`,
      detail: never.length === 1 ? `${noBackupRecord} ${backUpStep(1)}` : `${nameList(never.map((site) => site.domain))}. ${backUpStep(never.length)}`,
      action: never.length === 1 ? one(never[0]) : { label: "Open Backups", to: "/server/backups" } });
  }
  // No certificate: it comes once the domain points here, unless
  // certificates are not set up on this server; then why, and the
  // installer's step as the Domains and SSL page shows it (certificatesSetUp),
  // its command in a block of its own.
  const none = certs.filter((c) => c.state === "none").map((c) => c.site);
  if (none.length) add({ id: "no-certificate", tone: "warning", impact: "soon", title: none.length === 1 ? `${none[0].domain} has no certificate` : `${none.length} websites have no certificate`,
    detail: certificatesOff ? certificatesOffNone("this server", none.length) : "It comes once the domain points here.",
    ...(certificatesOff ? { install: certificatesSetUp } : {}),
    action: none.length === 1 ? { label: "Open Domains and SSL", to: sitePage(none[0], "domains") } : input.restricted ? { label: "Open Websites", to: "/websites" } : { label: "Open Certificates", to: "/server/certificates" } });
  // An API token about to end, or ended and still listed: one item each,
  // with its name and day. Only for a viewer that reads the tokens.
  const tokens = input.tokens && !input.restricted ? data(input.tokens)?.items ?? [] : [];
  for (const { token, ended } of tokensEnding(tokens, now)) {
    add({ id: `token-${token.id}`, tone: "warning", impact: "soon",
      title: ended ? `The API token ${token.name} ended on ${day(token.expires_at)}` : `The API token ${token.name} ends on ${day(token.expires_at)}`,
      detail: ended ? "Programs that still use it are refused. Make a new token for them, then revoke this one."
        : "Programs that use it stop working then. Make a new token and put it in them before that day.",
      action: { label: "Open API tokens", to: "/security/api-tokens" } });
  }
  // A customer's setup link that ran out: the customer cannot sign in until
  // the admin makes a new one. One item, naming each login.
  const lapsed = input.restricted ? [] : setupLinksExpired(data(input.customers)?.items ?? [], now);
  if (lapsed.length) {
    const only = lapsed.length === 1 ? lapsed[0] : undefined;
    const when = only?.setup_expires_at ? `It ended ${day(only.setup_expires_at)}, so ` : "";
    add({ id: "setup-link", tone: "warning", impact: "soon",
      title: only ? `The setup link for ${only.username} has expired` : `${lapsed.length} setup links have expired`,
      detail: only ? `${when}${only.username} cannot sign in yet. Make a new setup link on Customers and send it to them.`
        : `${nameList(lapsed.map((l) => l.username))} cannot sign in yet. Make each a new setup link on Customers and send it to them.`,
      action: { label: "Open Customers", to: "/customers" } });
  }

  // Home's readings are newer than the five-minute checks. One disk row
  // can cover several websites, even if their severity has since changed.
  const alertsState = input.alerts && data(input.alerts);
  const covered = new Set(own.flatMap((a) => a.covers ? [a.covers] : []));
  for (const site of sites) {
    if (["active", "suspended", "recovery_required", "partly_deleted"].includes(site.state)) {
      covered.add(`recovery:${site.account_id}`);
    }
    if (!site.usage) continue;
    covered.add(`website-disk:${site.account_id}:near`);
    covered.add(`website-disk:${site.account_id}:full`);
  }
  // Only one restore test is current across the entire server.
  const found: Attention[] = (alertsState?.findings ?? []).filter((f) =>
    !covered.has(f.key) && !(f.kind === "restore-test" && drill)
  ).map((f) => {
    const link = fixLink(f);
    return { id: `alert-${f.key}`, tone: findingTone(f), impact: findingImpact(f), title: f.title, detail: shortDetail(f), source: "alerts",
      action: link ? { label: link.label, to: fixHref(link) } : { label: homeAlertWords.openAlerts, to: alertSettings.to, hash: alertSettings.hash } };
  });
  const attention = orderAttention([...own.map(({ covers: _, ...item }) => item), ...found]);

  // The websites, the ones with a problem first.
  // Ranked once per site, not per comparison: a server can have 2000.
  const order = { danger: 0, warning: 1, neutral: 2, info: 2, success: 3 };
  const rank = new Map(sites.map((s) => [s, order[siteState(s.state).tone] * 2 + (certificateOf(s, now).state === "valid" ? 1 : 0)]));
  const rows = [...sites].sort((a, b) => rank.get(a)! - rank.get(b)! || a.domain.localeCompare(b.domain)).slice(0, 6).map((s) => ({
    id: s.account_id, domain: s.domain, kind: websiteKindName(s), state: siteState(s.state), https: httpsWord(s, now), to: sitePage(s),
  }));

  const nextId = nextStep(steps);
  const nextAction = steps.find((s) => s.id === nextId)?.action;
  const fresh = "data" in input.websites && sites.length === 0 && setupShown && !progress.complete;
  const setupFirst = fresh && nextAction?.kind === "page" && attention[0]?.tone !== "danger";
  const primary = attention[0] && !setupFirst ? { ...attention[0].action, source: "attention" as const }
    : setupShown && !progress.complete && nextAction?.kind === "page" ? { label: nextAction.label, to: nextAction.to, source: "setup" as const }
    : { label: "New website", to: "/websites/new", source: "default" as const };

  const alerts: HomeAlerts = !input.alerts ? { state: "none", offerMessages: false }
    : alertsState ? { state: "read", offerMessages: offerMessages(alertsState) }
    : { state: "loading" in input.alerts ? "loading" : "unread", offerMessages: false };
  const ownRead = [input.websites, input.jobs, input.backups, input.customers, ...(input.tokens ? [input.tokens] : [])].every((r) => "data" in r);
  return {
    strip: [websites, certificates, backups, disk],
    attention,
    setup: { shown: setupShown, steps, ...progress, next: nextId, checking },
    sites: { rows, total: sites.length, loading: "loading" in input.websites, error: failed(input.websites) },
    fresh,
    primary,
    alerts,
    allClear: attention.length === 0 && !setupShown && ownRead && (alerts.state === "read" || alerts.state === "none"),
  };
}

// ---- A customer's Home ---------------------------------------------------------
//
// What Home shows a customer's login, and an admin viewing as one: its own
// websites with a link straight to each job, what needs attention on them
// and who can act, their disk space and traffic, and who to ask. All of it
// comes from the one answer of the website list (GET /api/v1/websites/sites),
// a failed, old or missing backup included: each entry carries its last
// backup from the panel's own record, so Home reads no website's backups.
// Nothing here names the server, another customer, or a screen a customer
// cannot open: where only the host can act, it says so.

// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;
// Without a translator the words are the English as written, with each
// {name} filled in.
const english: Say = (text, params) => text.replace(/\{(\w+)\}/g, (whole, name: string) => params && name in params ? String(params[name]) : whole);

export type CustomerJob = "files" | "databases" | "backups" | "domains";
const customerJobs: readonly CustomerJob[] = ["files", "databases", "backups", "domains"];

export interface CustomerLink { id: CustomerJob; label: string; to: string }

// What each job's tab is for, said beside its link when one website is the
// centre of Home. Each names only what a customer's login can do there.
export const customerJobHelp: Record<CustomerJob, string> = {
  files: "Upload, edit and delete the website's files.",
  databases: "Databases, their users and phpMyAdmin.",
  backups: "See the backups and download a copy of the website.",
  domains: "Other domains, redirects and HTTPS.",
};

export interface CustomerSite {
  id: string;
  domain: string;
  kind: string;
  state: { tone: Tone; word: string };
  // The certificate in words, for a website that runs.
  https?: { tone: Tone; word: string };
  // The website's own page (its Overview), when this login may open it.
  to?: string;
  // Straight to each job's tab: only the tabs this login may open.
  links: CustomerLink[];
  // The website itself and WordPress's own admin, in a new tab, while it runs.
  visit?: string;
  admin?: string;
  // With admin, on a WordPress website: what opening it signed in needs to know.
  signIn?: Pick<Website, "account_id" | "domain" | "kind" | "state" | "plan">;
  // The PHP version the list reports ("8.3"), for the website's card. Left
  // out when the list reports none.
  php?: string;
}

export interface CustomerAttention {
  id: string;
  tone: "warning" | "danger";
  title: string;
  // What it means for the website.
  detail: string;
  // What to do, or who can.
  next: string;
  // A suspended website's reason, in its host's own words: drawn as quoted
  // text of its own (websites/SuspensionReason.tsx), between the two.
  reason?: string;
  // A page this login may open. Left out where only the host can act.
  action?: { label: string; to: string };
}

export interface CustomerUsage {
  id: string;
  domain: string;
  tone: Tone;
  // "Plenty of room", "Getting full", "Almost full", "Full", "No limit set" or "Not measured".
  word: string;
  // "4.4 GiB of 5 GiB (88%)", "1.2 GiB, no limit set", "Not measured right now".
  disk: string;
  // "3.4 GiB in December 2026 so far"; empty when not measured.
  traffic: string;
  // "Up to 100 processes, 1 GB of memory and 1 CPU", when the list carries the plan's limits.
  limits?: string;
  // The reading itself, for the gauge. Left out when the list carried none.
  usage?: WebsiteUsage;
}

export interface CustomerHomeInput {
  // The last answer of the website list, kept while a newer read runs or
  // fails. Left out until the first answer arrives.
  websites?: readonly Website[];
  // The read that failed, as the API client words it.
  problem?: Problem;
  // viewer.can: whether this login may use a route of the server's customer table.
  can: (route: string) => boolean;
  // The customer login's name, for the help line.
  username?: string;
  // A reseller that makes its own websites, up to a number its host set.
  makes?: boolean;
  // The host's name (Settings, Your business), checked by contactView; the
  // sentences say "your host" without it.
  hostName?: string;
  now?: Date;
  // The translator (lib/i18n.ts t). Left out, Home's words are English.
  say?: Say;
}

export interface CustomerHomeModel {
  // loading: the first read has not answered. unread: it failed and there is
  // no earlier answer to show. Otherwise by how many websites the login has.
  view: "loading" | "unread" | "none" | "one" | "many";
  // The failed read in a customer's words. With websites still shown (stale),
  // they are the last answer that arrived.
  problem?: Problem;
  stale: boolean;
  sites: CustomerSite[];
  attention: CustomerAttention[];
  // Empty when the list carries no usage and no limits: Home then has no Usage part.
  usage: CustomerUsage[];
  // The one filled button: the first thing the customer can do itself.
  primary?: { label: string; to: string; source: "attention" | "website" };
  help: string;
  // "Nothing needs attention": the list answered and nothing is listed.
  allClear: boolean;
}

// The empty state: said as it is, with no "New website" (only the host makes
// one), except for a reseller that makes its own (makes).
export function customerNoWebsitesFor(hostName?: string, makes = false, say: Say = english) {
  return { title: say("No websites yet"), detail: makes ? say("Create the first one, for yourself or for one of your customers.") : hostName ? say("{name} (your host) has not given this login a website yet.", { name: hostName }) : say("Your host has not given this login a website yet.") };
}
export const customerNoWebsites = customerNoWebsitesFor();

// From this share of its disk space a website needs a look, and from this
// one it is about to fill up: the marks of the gauge beside the words, the
// same as on a website's Overview (DiskMeter in SiteTools.tsx).
export const quotaWarnPercent = 80;
export const quotaBadPercent = 90;

// The ranks of a customer's Needs attention: 0 the website's state, 1 what is
// broken or at risk now, 2 what needs a look soon. A website with nothing
// listed sorts after them all.
const attentionRanks = 3;

function customerHttpsWord(site: Website, now: Date, say: Say): { tone: Tone; word: string } {
  const { tone } = httpsWord(site, now);
  const c = certificateOf(site, now);
  const word = c.state === "none" ? say("No certificate") : c.state === "expired" ? say("Certificate expired") : c.until ? say("HTTPS until {day}", { day: day(c.until.toISOString()) }) : "HTTPS";
  return { tone, word };
}

// A website's state in a customer's words.
export function customerSiteState(state: string): { tone: Tone; word: string } {
  if (state === "active") return { tone: "success", word: msg("Live") };
  if (state === "suspended") return { tone: "warning", word: msg("Suspended") };
  if (state === "recovery_required") return { tone: "danger", word: msg("Needs a check") };
  if (state === "partly_deleted") return { tone: "danger", word: msg("Partly deleted") };
  return { tone: "neutral", word: msg("Unknown") };
}

// A failed read of the list in a customer's words. The API client's next
// step can name the server's services and logs, which a customer cannot
// reach, and its reason can name the panel's internals: those go under
// Technical details. A sign-in that ended keeps its own step.
export function customerProblem(problem: Problem, hostName?: string, say: Say = english): Problem {
  if (problem.status === 401) return problem;
  const internal = /panel helper|account service|setup service|broker|Sifruno|whoever runs this server/i.test(problem.why);
  const why = internal ? say("The panel cannot read your websites right now.") : problem.why;
  const technical = internal ? [problem.technical, problem.why].filter(Boolean).join("\n") : problem.technical;
  // No answer at all (the panel was not reached, or did not answer in time).
  const noAnswer = problem.status === 0 && /could not reach|did not answer/.test(problem.why);
  const first = problem.status === 503 || problem.status === 429 ? say("Try again in a minute.")
    : noAnswer ? say("Check that this computer is online, then try again.")
    : say("Reload the page and try again.");
  const then = hostName ? say("If it keeps failing, contact {name} (your host).", { name: hostName }) : say("If it keeps failing, contact your host.");
  return { ...problem, why, technical, next: `${first} ${then}` };
}

// Percent of the disk limit in use, not rounded: 79.6% is not yet 80%.
const quotaShare = (usage: WebsiteUsage) => usage.disk_limit_bytes > 0 ? (usage.disk_used_bytes / usage.disk_limit_bytes) * 100 : 0;

function customerUsage(site: Website, say: Say): CustomerUsage {
  const limits = site.limits ? limitsSummary(site.limits) : undefined;
  const base = { id: site.account_id, domain: site.domain, ...(limits ? { limits } : {}) };
  const usage = site.usage;
  if (!usage) return { ...base, tone: "neutral", word: say("Not measured"), disk: say("Not measured right now"), traffic: "" };
  const traffic = trafficUse(usage, site.plan?.traffic_gib, say).words;
  const disk = diskUse(usage);
  if (disk.percent === undefined) return { ...base, tone: "neutral", word: say("No limit set"), disk: say("{used}, no limit set", { used: disk.used }), traffic, usage };
  const share = quotaShare(usage);
  const reading = disk.full ? { tone: "danger" as const, word: say("Full") }
    : share >= quotaBadPercent ? { tone: "danger" as const, word: say("Almost full") }
    : share >= quotaWarnPercent ? { tone: "warning" as const, word: say("Getting full") }
    : { tone: "success" as const, word: say("Plenty of room") };
  return { ...base, ...reading, disk: say("{used} of {limit} ({percent}%)", { used: disk.used, limit: disk.limit ?? "", percent: disk.percent }), traffic, usage };
}

export function customerHome(input: CustomerHomeInput): CustomerHomeModel {
  const now = input.now ?? new Date();
  const websites = input.websites;
  const host = input.hostName;
  const say = input.say ?? english;
  // A sentence about the host has two forms: with its name, and without one.
  const hosted = (named: string, unnamed: string, params: Params = {}) => host ? say(named, { name: host, ...params }) : say(unnamed, params);
  const contactYourHost = hosted(msg("Contact {name} (your host)."), msg("Contact your host."));
  const yourHost = hostLabel(host);
  const problem = input.problem ? customerProblem(input.problem, host, say) : undefined;
  const who = input.username ? ` ${say("Your username is {username}.", { username: input.username })}` : "";
  const help = (text: string) => `${text} ${contactYourHost}${who}`;
  if (!websites) {
    return { view: problem ? "unread" : "loading", ...(problem ? { problem } : {}), stale: false, sites: [], attention: [], usage: [], help: help(say("Need help?")), allClear: false };
  }

  const open = (id: CustomerJob | "overview") => siteTab(id).needs.every(input.can);
  const jobs = customerJobs.filter(open);
  const overview = open("overview");
  // The pages a website's plan leaves out are no step for its customer. Files
  // can be there for Git alone: then it has no files to open.
  const has = (site: Website, job: CustomerJob) => { const off = toolsOffFor(site, true); return !tabLeftOut(job, off) && !(job === "files" && off.includes("files")); };
  const link = (site: Website, job: CustomerJob) => jobs.includes(job) && has(site, job) && site.state !== "partly_deleted" ? sitePage(site, siteTab(job).segment) : undefined;

  // The websites by state, the ones with a problem first, then by name.
  const order = { danger: 0, warning: 1, neutral: 2, info: 2, success: 3 };
  const sorted = [...websites].sort((a, b) => order[customerSiteState(a.state).tone] - order[customerSiteState(b.state).tone] || a.domain.localeCompare(b.domain));

  // What needs attention, each with what it means and what to do. The
  // website's state leads (it decides whether visitors reach it at all),
  // then what is broken or at risk now, then what needs a look soon.
  const ranked: { rank: number; site: string; item: CustomerAttention }[] = [];
  // Certificates not set up on the server, as the list shows it (notRenewed).
  const certificatesOff = certificatesOffOn(websites);
  const add = (rank: number, site: Website, item: CustomerAttention) => ranked.push({ rank, site: site.account_id, item });
  const openTab = (site: Website, job: CustomerJob) => { const to = link(site, job); return to ? { action: { label: say("Open {page}", { page: say(siteTab(job).label) }), to } } : {}; };
  for (const site of sorted) {
    const name = site.domain;
    if (site.state === "suspended") {
      add(0, site, { id: `suspended-${site.account_id}`, tone: "warning", title: say("{domain} is suspended", { domain: name }), detail: say("Visitors see an error page instead of the website."), next: hosted(msg("Only {name} (your host) can resume this website."), msg("Only your host can resume this website.")), ...(site.suspension?.reason ? { reason: site.suspension.reason } : {}) });
    } else if (site.state === "recovery_required") {
      add(0, site, { id: `check-${site.account_id}`, tone: "danger", title: say("{domain} needs a check", { domain: name }), detail: say("The panel found a change to its hosting account that it did not make or did not finish, and refuses changes to the hosting account until it is checked."), next: `${hosted(msg("Only {name} (your host) can check this website."), msg("Only your host can check this website."))} ${contactYourHost}` });
    } else if (site.state === "partly_deleted") {
      add(0, site, { id: `deleted-${site.account_id}`, tone: "danger", title: say("{domain} is partly deleted", { domain: name }), detail: say("Its hosting account is gone, and its database is still there."), next: hosted(msg("Only {name} (your host) can finish deleting this website."), msg("Only your host can finish deleting this website.")) });
      continue;
    } else if (site.state !== "active") {
      add(0, site, { id: `state-${site.account_id}`, tone: "warning", title: say("{domain} has a state the panel does not know", { domain: name }), detail: say("The panel cannot tell whether visitors reach the website."), next: contactYourHost });
    }
    if (site.state === "active" && site.site_folder_changed) {
      // A public_html that was only renamed or moved goes back in Files; the
      // rest is its host's (folderChanged in site-page.ts, as the website's
      // Overview says).
      const hostCan = hosted(msg("Only {name} (your host) can make the website use public_html as it is now."), msg("Only your host can make the website use public_html as it is now."));
      add(1, site, { id: `folder-${site.account_id}`, tone: "danger", title: say("{domain}: the website's folder was changed", { domain: name }), detail: say("public_html in the website's home folder was renamed, replaced or removed, or its permissions changed, so the website may not load."),
        next: link(site, "files") ? `${say(folderChanged.renameBack)} ${hostCan}` : `${hostCan} ${contactYourHost}`, ...openTab(site, "files") });
    }
    if (site.state === "active") {
      const certificate = certificateOf(site, now);
      const renews = hosted(msg("The panel asks for a new certificate every few hours. If none comes within a day, contact {name} (your host)."), msg("The panel asks for a new certificate every few hours. If none comes within a day, contact your host."));
      const pointsAt = say("Check in {page} that {domain} still points at your website.", { page: say(siteTab("domains").label), domain: name });
      const check = link(site, "domains") ? `${pointsAt} ${renews}` : contactYourHost;
      const folderHostCan = hosted(msg("Only {name} (your host) can make the website use public_html as it is now."), msg("Only your host can make the website use public_html as it is now."));
      // Certificates not set up: none comes, and only its host can set them
      // up, so there is no link. Said of "your website's server", as the
      // website's tabs say it to a customer (customerServer).
      const here = customerServer;
      const hostSetsUp = `${contactYourHost} ${hosted(msg("Only {name} (your host) can set up certificates on your website's server."), msg("Only your host can set up certificates on your website's server."))}`;
      const notSetUp = say("Certificates are not set up on your website's server, so the panel cannot renew it.");
      if (certificate.state === "expired") {
        const ended = say("It ended {day}, so browsers warn visitors who open the website over https://.", { day: day(certificate.until!.toISOString()) });
        const expired = { id: `cert-${site.account_id}`, tone: "danger", title: say("{domain}: certificate expired", { domain: name }) } as const;
        if (certificatesOff) {
          add(1, site, { ...expired, detail: `${ended} ${notSetUp}`, next: hostSetsUp });
        } else if (site.site_folder_changed) {
          const next = link(site, "files") ? `${say(folderChanged.renameBack)} ${folderHostCan}` : contactYourHost;
          add(1, site, { ...expired, detail: `${ended} ${say("The changed public_html folder prevents installation of a new certificate.")}`, next, ...openTab(site, "files") });
        } else {
          add(1, site, { ...expired, detail: ended, next: check, ...openTab(site, "domains") });
        }
      } else if (certificate.state === "ending") {
        // Why, as its Domains and SSL page says it; the most common cause is
        // said of "your website". Certificates not set up: its host acts,
        // so there is no link. A changed folder: the folder's own step
        // (folderBack in dns-help.ts, the folder item's words), with Files
        // when this login may open it, else its host. Otherwise the domain
        // is checked on Domains and SSL.
        const notice = notRenewed(site, certificate.until!, now, false, certificatesOff, host, Boolean(link(site, "files")));
        const title = say("{domain}: certificate not renewed", { domain: name });
        const ends = say("It ends {day}.", { day: day(certificate.until!.toISOString()) });
        if (notice.why === "certificates-off") {
          const contact = hosted(msg("Contact {name} (your host) before then."), msg("Contact your host before then."));
          add(2, site, { id: `cert-${site.account_id}`, tone: "warning", title, detail: `${ends} ${notSetUp}`, next: `${contact} ${hosted(msg("Only {name} (your host) can set up certificates on your website's server."), msg("Only your host can set up certificates on your website's server."))}` });
        } else if (notice.why === "folder-changed") {
          add(2, site, { id: `cert-${site.account_id}`, tone: "warning", title, detail: `${ends} ${plain(notice.cause)}`, next: `${plain(notice.next)} ${notice.after}`, ...(notice.go?.to === "files" ? openTab(site, "files") : {}) });
        } else {
          const cause = site.https.source === "copied"
            ? say("The panel does not show why. The most common cause is that {domain} still points at the old server.", { domain: name })
            : say("The panel does not show why. The most common cause is that {domain} no longer points at your website.", { domain: name });
          const retry = hosted(msg("If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate. If it already points here, contact {name} (your host) now: only they can see why."),
            msg("If it points elsewhere, point it here; the panel tries again within 6 hours, or within a week if it could not install the last certificate. If it already points here, contact your host now: only they can see why."));
          add(2, site, { id: `cert-${site.account_id}`, tone: "warning", title, detail: `${ends} ${cause}`,
            next: link(site, "domains") ? `${pointsAt} ${retry}` : contactYourHost, ...openTab(site, "domains") });
        }
      } else if (certificate.state === "none") {
        const warns = say("Visitors cannot open the website over https:// without a security warning.");
        const missing = { id: `cert-${site.account_id}`, tone: "warning", title: say("{domain} has no certificate", { domain: name }) } as const;
        if (certificatesOff) {
          add(2, site, { ...missing, detail: `${warns} ${say("Certificates are not set up on your website's server, so the panel cannot get one.")}`, next: hostSetsUp });
        } else if (site.site_folder_changed) {
          const next = link(site, "files") ? `${say(folderChanged.renameBack)} ${folderHostCan}` : contactYourHost;
          add(2, site, { ...missing, detail: `${warns} ${say("The changed public_html folder prevents installation of a certificate.")}`, next, ...openTab(site, "files") });
        } else {
          add(2, site, { ...missing, detail: warns,
            next: link(site, "domains") ? `${say("Point {domain} at your website with the DNS record shown in {page}.", { domain: name, page: say(siteTab("domains").label) })} ${hosted(msg("If no certificate comes within a day, contact {name} (your host)."), msg("If no certificate comes within a day, contact your host."))}` : contactYourHost, ...openTab(site, "domains") });
        }
      }
    }
    if (site.usage && site.usage.disk_limit_bytes > 0 && quotaShare(site.usage) >= quotaWarnPercent) {
      const disk = diskUse(site.usage);
      const bad = disk.full || quotaShare(site.usage) >= quotaBadPercent;
      const more = hosted(msg("Only {name} (your host) can give this website more disk space."), msg("Only your host can give this website more disk space."));
      add(bad ? 1 : 2, site, { id: `disk-${site.account_id}`, tone: bad ? "danger" : "warning",
        title: disk.full ? say("{domain} has used all of its disk space", { domain: name }) : say("{domain} has used {percent}% of its disk space", { domain: name, percent: disk.percent ?? 0 }),
        detail: `${say("{used} of {limit}.", { used: disk.used, limit: disk.limit ?? "" })} ${disk.full ? say("Uploads and updates of the website can fail until there is room.") : say("When it is full, uploads and updates of the website can fail.")}`,
        next: link(site, "files") ? `${say("Delete files you do not need.")} ${more}` : `${more} ${contactYourHost}`, ...openTab(site, "files") });
    }
    // The list reports the failure but not the backups kept or a future
    // retry. Use the same host guidance as the website's Backups page.
    const failed = site.last_backup ? backupNote({ last_backup: site.last_backup }, yourHost).failed : undefined;
    if (failed) {
      add(1, site, { id: `backup-${site.account_id}`, tone: "danger", title: say("{domain}: the last backup failed", { domain: name }),
        detail: serverWordsForCustomer(failed.detail, host), next: failed.next, ...openTab(site, "backups") });
    }
    // Not backed up for over 2 days, or no record of a backup, by the rule
    // and in the words of its Overview (backupAge). Only its host can back
    // it up now. The list's record says nothing of the backups kept, so for
    // one with no record the customer looks on its Backups page, which lists
    // them, and contacts its host when none is listed. Whether a website
    // with no record waits for its first nightly backup is the list's own
    // waits_first_nightly, as on the admin's Home.
    const age = backupAge(site, now);
    if (age?.state === "old") {
      add(2, site, { id: `backup-${site.account_id}`, tone: "warning", title: say("{domain}: not backed up for over {days} days", { domain: name, days: recentBackupHours / 24 }), detail: age.days === 1 ? say("The last backup is 1 day old, {when}.", { when: age.when }) : say("The last backup is {days} days old, {when}.", { days: age.days, when: age.when }),
        next: `${hosted(msg("Only {name} (your host) can run a backup now."), msg("Only your host can run a backup now."))} ${contactYourHost}`, ...openTab(site, "backups") });
    } else if (age?.state === "none") {
      add(2, site, { id: `backup-${site.account_id}`, tone: "warning", title: say("{domain}: no backup yet", { domain: name }), detail: say(noBackupRecord),
        next: link(site, "backups") ? hosted(msg("Check its Backups page. If no backup is listed there, contact {name} (your host)."), msg("Check its Backups page. If no backup is listed there, contact your host.")) : hosted(msg("Ask {name} (your host) whether it is backed up."), msg("Ask your host whether it is backed up.")), ...openTab(site, "backups") });
    }
  }

  // The websites in the order of what needs attention: the website the
  // first items are about comes first (so it is the one the tools open
  // until the customer picks another), then the rest by state and name.
  const none = attentionRanks;
  const worst = new Map<string, number>();
  for (const r of ranked) worst.set(r.site, Math.min(worst.get(r.site) ?? none, r.rank));
  const byAttention = [...sorted].sort((a, b) => (worst.get(a.account_id) ?? none) - (worst.get(b.account_id) ?? none));
  const place = new Map(byAttention.map((site, index) => [site.account_id, index]));
  const attention = ranked.map((r, index) => ({ ...r, index })).sort((a, b) => a.rank - b.rank || place.get(a.site)! - place.get(b.site)! || a.index - b.index).map((r) => r.item);

  const sites: CustomerSite[] = byAttention.map((site) => {
    const running = site.state === "active";
    return {
      id: site.account_id, domain: site.domain, kind: websiteKindName(site), state: ((state) => ({ ...state, word: say(state.word) }))(customerSiteState(site.state)),
      ...(running ? { https: customerHttpsWord(site, now, say) } : {}),
      ...(overview ? { to: sitePage(site) } : {}),
      // A partly deleted website has no hosting account, so no files, databases, backups or domains.
      links: site.state === "partly_deleted" ? [] : jobs.filter((job) => has(site, job)).map((job) => ({ id: job, label: say(siteTab(job).label), to: sitePage(site, siteTab(job).segment) })),
      ...(running && site.url ? { visit: site.url } : {}),
      ...(running && site.kind !== "php" && site.admin_url ? { admin: site.admin_url, signIn: site } : {}),
      ...(site.php_version ? { php: site.php_version } : {}),
    };
  });

  // Usage: only what the list carries. A partly deleted website has none.
  const measured = byAttention.filter((s) => s.state !== "partly_deleted");
  const usage = measured.some((s) => s.usage || s.limits) ? measured.map((site) => customerUsage(site, say)) : [];

  const act = attention.find((a) => a.action)?.action;
  const only = sites.length === 1 ? sites[0] : undefined;
  const primary = act ? { ...act, source: "attention" as const } : only?.to ? { label: say("Open panel"), to: only.to, source: "website" as const } : undefined;
  const helpLine = help(websites.length === 0 ? say("Expecting a website here?") : input.makes ? say("Need a higher website limit or more disk space?") : say("Need another website or more disk space?"));

  // A newer read failed: the websites shown are the last answer that arrived.
  const kept = problem ? { ...problem, why: `${problem.why} ${say("Home shows your websites as the panel last read them.")}` } : undefined;
  return { view: websites.length === 0 ? "none" : websites.length === 1 ? "one" : "many", ...(kept ? { problem: kept } : {}), stale: Boolean(kept), sites, attention, usage, ...(primary ? { primary } : {}), help: helpLine,
    allClear: attention.length === 0 };
}
