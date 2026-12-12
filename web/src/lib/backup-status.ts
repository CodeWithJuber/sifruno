import { actorLabel, formatWhen, recentBackupHours } from "./site-backups-api";
import type { BackupStorage, WebsiteLastBackup } from "./site-backups-api";

// What the Backups page says about the websites' last backups, from the one
// read of the backup storage (each website's last backup, from the server's
// records). Each website whose last backup failed is named with when it
// failed, why in plain words, the admin's next step and Technical details;
// the page links each to its Backups tab. The rest is one line in the
// page's facts, with the websites not backed up for over two days named
// (a last backup that succeeded long ago means nights were missed).
// Nothing is said while backup storage is not set up (the page's next step
// is to set it up), for a server too old to send the list, or with no
// websites.

export interface FailedBackup {
  accountId: string; domain: string;
  // When and by what: "The nightly backup failed on 12 Dec 2026, 02:41."
  when: string;
  why: string; next: string; technical: string;
}

// A website whose last backup succeeded more than recentBackupHours ago,
// and how many whole days ago.
export interface OldBackup { accountId: string; domain: string; days: number }

export interface BackupStatus {
  // Each website whose last backup failed, in the server's order (by domain).
  failed: FailedBackup[];
  // The page's facts row: "All 4 websites' last backups succeeded", or
  // "2 failed, 1 not backed up for over 2 days, 1 not backed up yet, 1 succeeded".
  line: string;
  tone: "success" | "warning" | "danger" | "neutral";
  // The websites never backed up yet, by domain.
  never: string[];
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

const hour = 60 * 60 * 1000;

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
  const never = list.filter((w) => w.status === "never").map((w) => w.domain);
  // A success is fine only while it is recent: the server sends when it ended.
  const age = (w: WebsiteLastBackup) => w.finished_at ? now.getTime() - Date.parse(w.finished_at) : NaN;
  const old = list.filter((w) => w.status === "succeeded" && age(w) > recentBackupHours * hour)
    .map((w) => ({ accountId: w.account_id, domain: w.domain, days: Math.floor(age(w) / (24 * hour)) }));
  const succeeded = list.length - failed.length - never.length - old.length;
  if (failed.length === 0 && never.length === 0 && old.length === 0) {
    return { failed, never, old, tone: "success", line: list.length === 1 ? "The website's last backup succeeded" : `All ${count(list.length)}' last backups succeeded` };
  }
  const parts = [
    failed.length ? `${failed.length} failed` : "",
    old.length ? `${old.length} not backed up for over ${recentBackupHours / 24} days` : "",
    never.length ? `${never.length} not backed up yet` : "",
    succeeded ? `${succeeded} succeeded` : "",
  ].filter(Boolean);
  return { failed, never, old, tone: failed.length ? "danger" : old.length ? "warning" : "neutral", line: parts.join(", ") };
}

// The heading over the failed websites: "2 websites' last backups failed".
export function failedHeading(n: number): string {
  return n === 1 ? "1 website's last backup failed" : `${n} websites' last backups failed`;
}

// The websites not backed up for over two days, named with how many days
// (at most three, then how many more), and what to do: the nightly backup
// has not backed them up since, so the admin backs them up by hand.
export function oldLine(items: OldBackup[]): string {
  if (items.length === 0) return "";
  const shown = items.slice(0, 3).map((o) => `${o.domain} (${o.days === 1 ? "1 day" : `${o.days} days`})`).join(", ");
  const more = items.length > 3 ? ` and ${items.length - 3} more` : "";
  return `Not backed up for over ${recentBackupHours / 24} days: ${shown}${more}. Back ${items.length === 1 ? "it" : "each one"} up from its Backups tab.`;
}

// The websites never backed up yet, named: at most three, then how many more.
export function neverLine(domains: string[]): string {
  if (domains.length === 0) return "";
  const shown = domains.slice(0, 3).join(", ");
  const more = domains.length > 3 ? ` and ${domains.length - 3} more` : "";
  return `Not backed up yet: ${shown}${more}.`;
}
