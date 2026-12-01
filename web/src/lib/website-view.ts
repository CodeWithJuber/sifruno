import { dayLabel, httpsState } from "./websites-api";
import type { WebsiteDetail, WebsiteHttps } from "./websites-api";
import { formatWhen } from "./site-backups-api";
import type { SiteBackups } from "./site-backups-api";
import { certificateWarningDays, lastBackupAt, recentBackupHours, tabsFor } from "./site-page";
import type { HealthLine, SiteTab, SiteTabId } from "./site-page";
import type { AliasHttps } from "./site-domains-api";

// What a website's page shows first: its state, certificate and last backup
// as status lights (a dot in the state's tone, the state in words, and the
// time when it matters), and the sections it has. Built only from what the
// API reports.

export type Tone = "ok" | "attention" | "problem" | "neutral";
export interface Fact { id: "state" | "https" | "backup"; tone: Tone; text: string; when?: string }

const day = 24 * 60 * 60 * 1000;

export function stateFact(state: string): Fact {
  switch (state) {
    case "active": return { id: "state", tone: "ok", text: "Live" };
    case "suspended": return { id: "state", tone: "attention", text: "Suspended" };
    case "recovery_required": return { id: "state", tone: "problem", text: "Needs review" };
    case "partly_deleted": return { id: "state", tone: "problem", text: "Partly deleted" };
    default: return { id: "state", tone: "neutral", text: "Status unknown" };
  }
}

// The Main domain's certificate. Renewal starts 30 days before the end, so
// fewer than certificateWarningDays left means renewal is not working.
export function certificateFact(https: WebsiteHttps, now: Date = new Date()): Fact {
  const state = httpsState(https, now);
  if (state.kind === "off") return { id: "https", tone: "attention", text: "No certificate yet" };
  if (state.kind === "expired") return { id: "https", tone: "problem", text: "Certificate expired", when: dayLabel(state.since) };
  if (!state.until) return { id: "https", tone: "ok", text: "HTTPS" };
  const left = (state.until.getTime() - now.getTime()) / day;
  return { id: "https", tone: left < certificateWarningDays ? "attention" : "ok", text: "HTTPS until", when: dayLabel(state.until) };
}

// A website made less than recentBackupHours ago has had no night yet, so
// having no backup is expected, not a problem.
const isNew = (createdAt: string | undefined, now: Date) => {
  const made = createdAt ? Date.parse(createdAt) : NaN;
  return Number.isFinite(made) && now.getTime() - made < recentBackupHours * 60 * 60 * 1000;
};

// The newest backup, or why there is none. failed: the backups could not
// be read; no data and not failed is still being read.
export function backupFact(backups: SiteBackups | undefined, failed: boolean, now: Date = new Date(), createdAt?: string): Fact {
  if (!backups) return failed ? { id: "backup", tone: "neutral", text: "Backups not read" } : { id: "backup", tone: "neutral", text: "Reading backups" };
  if (!backups.configured) return { id: "backup", tone: "problem", text: "Backups not set up" };
  if (!backups.ready) return { id: "backup", tone: "problem", text: "Backups cannot run" };
  const last = lastBackupAt(backups);
  const lastFailed = backups.last_backup?.status === "failed" ? Date.parse(backups.last_backup.finished_at) : NaN;
  if (Number.isFinite(lastFailed) && (last === undefined || lastFailed > last)) {
    return { id: "backup", tone: "problem", text: "Last backup failed", when: formatWhen(backups.last_backup!.finished_at, backups.timezone) };
  }
  if (last === undefined) return isNew(createdAt, now) ? { id: "backup", tone: "neutral", text: `First backup tonight at ${backups.nightly_at || "02:30"}` } : { id: "backup", tone: "attention", text: "No backup yet" };
  const when = formatWhen(new Date(last).toISOString(), backups.timezone);
  return { id: "backup", tone: now.getTime() - last > recentBackupHours * 60 * 60 * 1000 ? "attention" : "ok", text: "Backed up", when };
}

// The header's lights, in reading order. A partly deleted website has no
// hosting account, so only its state is said.
export function headerFacts(site: Pick<WebsiteDetail, "state" | "https" | "created_at">, backups: SiteBackups | undefined, backupsFailed: boolean, now: Date = new Date()): Fact[] {
  if (site.state === "partly_deleted") return [stateFact(site.state)];
  return [stateFact(site.state), certificateFact(site.https, now), backupFact(backups, backupsFailed, now, site.created_at)];
}

// Every section is a tab of its own: no Simple and Advanced view. A login
// that may not change PHP, suspend or delete (a customer's) has no Settings
// tab, unless it is the page being shown.
export function websiteSections(state: string, siteActions: boolean, current?: SiteTabId): SiteTab[] {
  return tabsFor("advanced", state, current, siteActions);
}

// An alias's certificate as a light. pending: the panel is asking for one,
// so the page reads again by itself until it is on.
export function aliasFact(https: AliasHttps): Pick<Fact, "tone" | "text"> {
  switch (https) {
    case "on": return { tone: "ok", text: "HTTPS" };
    case "pending": return { tone: "neutral", text: "Certificate on its way" };
    case "waiting_for_dns": return { tone: "attention", text: "Waiting for DNS" };
    default: return { tone: "neutral", text: "http only" };
  }
}

// The checklist's lines that need the person: the rest is already in the
// header's lights. A new website's missing first backup is not one.
export function needsAttention(lines: HealthLine[], createdAt?: string, now: Date = new Date()): HealthLine[] {
  return lines.filter((line) => (line.state === "attention" || line.state === "problem") && !(line.id === "backups" && line.state === "attention" && line.detail.startsWith("No backup yet") && isNew(createdAt, now)));
}
