import { actorLabel, formatWhen } from "./site-backups-api";
import type { BackupStorage, WebsiteLastBackup } from "./site-backups-api";
import { backupDaysOld, notBackedUpFor } from "./site-page";

// What the Backups page says about the websites' last backups, from the one
// read of the backup storage (each website's last backup, from the server's
// records). Each website whose last backup failed is named with when it
// failed, why in plain words, the admin's next step and Technical details;
// the page links each to its Backups tab. The rest is one line in the
// page's facts, with the websites not backed up for over two days, and
// those not backed up yet, named, each a link to its Backups tab (a last
// backup that succeeded long ago means nights were missed).
// Nothing is said while backup storage is not set up (the page's next step
// is to set it up), for a server too old to send the list, or with no
// websites.

export interface FailedBackup {
  accountId: string; domain: string;
  // When and by what: "The nightly backup failed on 12 Dec 2026, 02:41."
  when: string;
  why: string; next: string; technical: string;
}

// A website never backed up yet.
export interface NeverBackup { accountId: string; domain: string }
// A website whose last backup succeeded more than recentBackupHours ago,
// and how many whole days ago (backupDaysOld in site-page.ts, the rule the
// website's page and Home share).
export interface OldBackup extends NeverBackup { days: number }

export interface BackupStatus {
  // Each website whose last backup failed, in the server's order (by domain).
  failed: FailedBackup[];
  // The page's facts row: "All 4 websites' last backups succeeded", or
  // "2 failed, 1 not backed up for over 2 days, 1 not backed up yet, 1 succeeded".
  line: string;
  tone: "success" | "warning" | "danger" | "neutral";
  // The websites never backed up yet, by domain.
  never: NeverBackup[];
  // The websites whose last backup succeeded over two days ago, by domain.
  old: OldBackup[];
  // Why the websites could not be read: the server's words, and what goes
  // under Technical details.
  unread?: { what: string; why: string; next: string; technical: string };
}

const count = (n: number) => n === 1 ? "1 website" : `${n} websites`;

// When it failed and what ran it, on the reader's clock.
export function failedWhen(item: Pick<WebsiteLastBackup, "finished_at" | "actor">, timezone: string): string {
  const at = item.finished_at ? ` on ${formatWhen(item.finished_at, timezone)}` : "";
  return item.actor === "scheduler" ? `The nightly backup failed${at}.` : `A backup started by ${actorLabel(item.actor)} failed${at}.`;
}

export function backupStatus(storage: BackupStorage, now: Date = new Date()): BackupStatus | undefined {
  if (!storage.configured || storage.websites === undefined) return undefined;
  if (storage.websites_error) return {
    failed: [], never: [], old: [], tone: "neutral", line: "Not checked",
    unread: { what: "The websites' last backups could not be checked.", why: storage.websites_error, next: "Reload the page in a minute.", technical: storage.websites_error_technical ?? "" },
  };
  const list = storage.websites;
  if (list.length === 0) return undefined;
  const failed = list.filter((w) => w.status === "failed").map((w) => ({
    accountId: w.account_id, domain: w.domain, when: failedWhen(w, storage.timezone), why: w.reason,
    next: w.next || "Open the website's backups, put the cause right, then back it up again.", technical: w.technical,
  }));
  const never = list.filter((w) => w.status === "never").map((w) => ({ accountId: w.account_id, domain: w.domain }));
  // A success is fine only while it is recent: the server sends when it ended.
  const old = list.flatMap((w) => {
    const days = w.status === "succeeded" && w.finished_at ? backupDaysOld(Date.parse(w.finished_at), now) : undefined;
    return days === undefined ? [] : [{ accountId: w.account_id, domain: w.domain, days }];
  });
  const succeeded = list.length - failed.length - never.length - old.length;
  if (failed.length === 0 && never.length === 0 && old.length === 0) {
    return { failed, never, old, tone: "success", line: list.length === 1 ? "The website's last backup succeeded" : `All ${count(list.length)}' last backups succeeded` };
  }
  const parts = [
    failed.length ? `${failed.length} failed` : "",
    old.length ? `${old.length} ${notBackedUpFor}` : "",
    never.length ? `${never.length} not backed up yet` : "",
    succeeded ? `${succeeded} succeeded` : "",
  ].filter(Boolean);
  return { failed, never, old, tone: failed.length ? "danger" : old.length ? "warning" : "neutral", line: parts.join(", ") };
}

// The heading over the failed websites: "2 websites' last backups failed".
export function failedHeading(n: number): string {
  return n === 1 ? "1 website's last backup failed" : `${n} websites' last backups failed`;
}

// A line that names websites: what they are, each website (at most three,
// with a note such as " (3 days)"), how many more, and what to do. The
// Backups page draws each name as a link to the website's Backups tab;
// partsText is the line as text.
export interface NamedLine { lead: string; names: (NeverBackup & { note: string })[]; more: string; tail: string }
const shownNames = 3;
function namedLine<T extends NeverBackup>(lead: string, items: T[], note: (item: T) => string, tail: string): NamedLine {
  const rest = items.length - shownNames;
  return { lead, names: items.slice(0, shownNames).map((item) => ({ accountId: item.accountId, domain: item.domain, note: note(item) })), more: rest > 0 ? ` and ${rest} more` : "", tail };
}
export const partsText = (line: NamedLine) => `${line.lead}${line.names.map((n) => `${n.domain}${n.note}`).join(", ")}${line.more}${line.tail}`;

// What the admin does for websites not backed up: the nightly backup has
// not backed them up, so the admin backs them up by hand. Home says it too.
export const backUpStep = (n: number) => `Back ${n === 1 ? "it" : "each one"} up from its Backups tab.`;
export const daysNote = (days: number) => ` (${days === 1 ? "1 day" : `${days} days`})`;

// The websites not backed up for over two days, named with how many days
// (at most three, then how many more), and what to do.
export function oldParts(items: OldBackup[]): NamedLine {
  return namedLine(`${notBackedUpFor[0].toUpperCase()}${notBackedUpFor.slice(1)}: `, items, (item) => daysNote(item.days), `. ${backUpStep(items.length)}`);
}
export function oldLine(items: OldBackup[]): string {
  return items.length === 0 ? "" : partsText(oldParts(items));
}

// The websites never backed up yet, named: at most three, then how many more.
export function neverParts(items: NeverBackup[]): NamedLine {
  return namedLine("Not backed up yet: ", items, () => "", ".");
}
export function neverLine(items: NeverBackup[]): string {
  return items.length === 0 ? "" : partsText(neverParts(items));
}
