import type { ServerReport } from "../lib/api";
import { getStartedProgress, getStartedSteps, nextStep } from "../lib/get-started";
import type { Reading, ServerState, Step, StepId } from "../lib/get-started";
import type { Website } from "../lib/websites-api";
import type { WebsiteJob } from "../lib/wordpress-api";
import type { StatusTone } from "../components/ui/status-light";
import { formatBytes, formatDateTime, formatNumber } from "../lib/format";

// What Home shows, from what the API reports: the "This server" strip (the
// figures that matter, each with a status light), what needs attention now,
// the Get started steps while setup is not done, the websites, and the one
// primary action. Pure: the readings come in, the screen's content comes
// out, so the rules are tested without a browser (home-model.test.mjs).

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
  action: { label: string; to: string };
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
}

export interface HomeModel {
  strip: Figure[];
  attention: Attention[];
  setup: { shown: boolean; steps: Step[]; done: number; total: number; complete: boolean; next?: StepId; checking: boolean };
  sites: { rows: SiteRow[]; total: number; loading: boolean; error?: string };
  // The one filled button on Home: what to do first.
  primary: { label: string; to: string; source: "attention" | "setup" | "default" };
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

export function certificateOf(site: Pick<Website, "https">, now: Date): { state: "none" | "valid" | "ending" | "expired"; until?: Date } {
  if (!site.https.on) return { state: "none" };
  if (!site.https.not_after) return { state: "valid" };
  const until = new Date(site.https.not_after);
  if (Number.isNaN(until.getTime())) return { state: "valid" };
  if (until.getTime() <= now.getTime()) return { state: "expired", until };
  if (until.getTime() - now.getTime() <= renewalOverdueDays * dayMs) return { state: "ending", until };
  return { state: "valid", until };
}

export function siteState(state: string): { tone: Tone; word: string } {
  if (state === "active") return { tone: "success", word: "Running" };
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
  // not flash; it comes back if a step stops being done.
  const setupShown = !(input.setupHidden && (progress.complete || checking));
  const sites = data(input.websites) ?? [];
  const active = sites.filter((s) => s.state === "active");
  const storage = data(input.backups);
  const jobs = data(input.jobs) ?? [];

  // The strip.
  const broken = sites.filter((s) => siteState(s.state).tone === "danger").length;
  const websites: Figure = !data(input.websites)
    ? { id: "websites", label: "Websites", value: "–", detail: failed(input.websites) ? "Could not read" : "Reading", tone: "neutral", to: "/websites" }
    : { id: "websites", label: "Websites up", value: `${active.length}/${sites.length}`, detail: sites.length === 0 ? "None yet" : broken ? `${broken} need repair` : active.length === sites.length ? "All running" : `${sites.length - active.length} suspended`,
      tone: sites.length === 0 ? "neutral" : broken ? "danger" : active.length === sites.length ? "success" : "warning", to: "/websites" };
  const certs = active.map((s) => ({ site: s, ...certificateOf(s, now) }));
  const valid = certs.filter((c) => c.state === "valid" || c.state === "ending");
  const expired = certs.filter((c) => c.state === "expired");
  const ending = certs.filter((c) => c.state === "ending");
  const next = valid.filter((c) => c.until).sort((a, b) => a.until!.getTime() - b.until!.getTime())[0];
  const certificates: Figure = {
    id: "certificates", label: "Certificates", value: active.length ? `${valid.length}/${active.length}` : "–",
    detail: !active.length ? "None yet" : expired.length ? `${plural(expired.length, "expired", "expired")}` : valid.length < active.length ? `${plural(active.length - valid.length, "website has none", "websites have none")}` : next ? `Next ends ${day(next.until!.toISOString())}` : "All valid",
    tone: !active.length ? "neutral" : expired.length ? "danger" : ending.length || valid.length < active.length ? "warning" : "success", to: "/websites",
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
  const attention: Attention[] = [];
  for (const job of failedJobs(jobs)) {
    const move = job.kind === "migration";
    const name = job.domain || "a website";
    attention.push({ id: `job-${job.id}`, tone: "danger", title: move ? `The move of ${name} stopped` : `Creating ${name} failed`,
      detail: job.error?.why || job.error?.what || day(job.updated_at), action: { label: "See what happened", to: move ? `/websites/move/${job.id}` : `/websites/jobs/${job.id}` } });
  }
  for (const site of sites.filter((s) => siteState(s.state).tone === "danger")) {
    attention.push({ id: `site-${site.account_id}`, tone: "danger", title: `${site.domain} ${siteState(site.state).word.toLowerCase()}`, detail: "Its page says what to do.", action: { label: "Open it", to: sitePage(site) } });
  }
  for (const c of expired) attention.push({ id: `cert-${c.site.account_id}`, tone: "danger", title: `${c.site.domain}: certificate expired`, detail: `Ended ${day(c.until!.toISOString())}`, action: { label: "Open Domains and SSL", to: sitePage(c.site, "domains") } });
  for (const c of ending) attention.push({ id: `cert-${c.site.account_id}`, tone: "warning", title: `${c.site.domain}: certificate not renewed`, detail: `Ends ${day(c.until!.toISOString())}`, action: { label: "Open Domains and SSL", to: sitePage(c.site, "domains") } });
  const disks = input.server?.storage.available ? input.server.storage.disks : [];
  disks.forEach((d, index) => {
    if (!d.available || d.used_percent === null || d.used_percent < diskWarnPercent) return;
    attention.push({ id: `disk-${d.id}`, tone: d.used_percent >= diskBadPercent ? "danger" : "warning", title: `${diskName(d, index)} is ${Math.round(d.used_percent)}% full`,
      detail: gib(d.free_bytes), action: { label: "Open Storage", to: "/server/storage" } });
  });
  if (storage && !storage.configured && sites.length) attention.push({ id: "backups-off", tone: "danger", title: "No website is backed up", detail: "Backup storage is not set up.", action: { label: "Set up backups", to: "/server/backups" } });
  if (drill && !drill.passed) attention.push({ id: "drill-failed", tone: "danger", title: `Restore test failed on ${drill.domain || "a website"}`, detail: day(drill.checked_at), action: { label: "Open Backups", to: "/server/backups" } });
  const none = certs.filter((c) => c.state === "none").map((c) => c.site);
  if (none.length) attention.push({ id: "no-certificate", tone: "warning", title: none.length === 1 ? `${none[0].domain} has no certificate` : `${none.length} websites have no certificate`,
    detail: "It comes once the domain points here.", action: none.length === 1 ? { label: "Open Domains and SSL", to: sitePage(none[0], "domains") } : { label: "Open Websites", to: "/websites" } });
  attention.sort((a, b) => (a.tone === b.tone ? 0 : a.tone === "danger" ? -1 : 1));

  // The websites, the ones with a problem first.
  // Ranked once per site, not per comparison: a server can have 2000.
  const order = { danger: 0, warning: 1, neutral: 2, info: 2, success: 3 };
  const rank = new Map(sites.map((s) => [s, order[siteState(s.state).tone] * 2 + (certificateOf(s, now).state === "valid" ? 1 : 0)]));
  const rows = [...sites].sort((a, b) => rank.get(a)! - rank.get(b)! || a.domain.localeCompare(b.domain)).slice(0, 6).map((s) => ({
    id: s.account_id, domain: s.domain, kind: s.kind === "php" ? "PHP" : "WordPress", state: siteState(s.state), https: httpsWord(s, now), to: sitePage(s),
  }));

  const nextId = nextStep(steps);
  const nextAction = steps.find((s) => s.id === nextId)?.action;
  const primary = attention[0] ? { label: attention[0].action.label, to: attention[0].action.to, source: "attention" as const }
    : setupShown && !progress.complete && nextAction?.kind === "page" ? { label: nextAction.label, to: nextAction.to, source: "setup" as const }
    : { label: "New website", to: "/websites/new", source: "default" as const };

  return {
    strip: [websites, certificates, backups, disk],
    attention,
    setup: { shown: setupShown, steps, ...progress, next: nextId, checking },
    sites: { rows, total: sites.length, loading: "loading" in input.websites, error: failed(input.websites) },
    primary,
  };
}
