import { actorLabel, formatWhen } from "./site-backups-api";
import type { BackupStorage, WebsiteLastBackup } from "./site-backups-api";

// What the Backups page says about the websites' last backups, from the one
// read of the backup storage (each website's last backup, from the server's
// records). Each website whose last backup failed is named with when it
// failed, why in plain words, the admin's next step and Technical details;
// the page links each to its Backups tab. The rest is one line in the
// page's facts. Nothing is said while backup storage is not set up (the
// page's next step is to set it up), for a server too old to send the
// list, or with no websites.

export interface FailedBackup {
  accountId: string; domain: string;
  // When and by what: "The nightly backup failed on 12 Dec 2026, 02:41."
  when: string;
  why: string; next: string; technical: string;
}

export interface BackupStatus {
  // Each website whose last backup failed, in the server's order (by domain).
  failed: FailedBackup[];
  // The page's facts row: "All 4 websites' last backups succeeded", or
  // "2 failed, 1 not backed up yet, 1 succeeded".
  line: string;
  tone: "success" | "danger" | "neutral";
  // The websites never backed up yet, by domain.
  never: string[];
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

export function backupStatus(storage: BackupStorage): BackupStatus | undefined {
  if (!storage.configured || storage.websites === undefined) return undefined;
  if (storage.websites_error) return {
    failed: [], never: [], tone: "neutral", line: "Not checked",
    unread: { what: "The websites' last backups could not be checked.", why: storage.websites_error, next: "Reload the page in a minute.", technical: storage.websites_error_technical ?? "" },
  };
  const list = storage.websites;
  if (list.length === 0) return undefined;
  const failed = list.filter((w) => w.status === "failed").map((w) => ({
    accountId: w.account_id, domain: w.domain, when: failedWhen(w, storage.timezone), why: w.reason,
    next: w.next || "Open the website's backups, put the cause right, then back it up again.", technical: w.technical,
  }));
  const never = list.filter((w) => w.status === "never").map((w) => w.domain);
  const succeeded = list.length - failed.length - never.length;
  if (failed.length === 0 && never.length === 0) {
    return { failed, never, tone: "success", line: list.length === 1 ? "The website's last backup succeeded" : `All ${count(list.length)}' last backups succeeded` };
  }
  const parts = [
    failed.length ? `${failed.length} failed` : "",
    never.length ? `${never.length} not backed up yet` : "",
    succeeded ? `${succeeded} succeeded` : "",
  ].filter(Boolean);
  return { failed, never, tone: failed.length ? "danger" : "neutral", line: parts.join(", ") };
}

// The heading over the failed websites: "2 websites' last backups failed".
export function failedHeading(n: number): string {
  return n === 1 ? "1 website's last backup failed" : `${n} websites' last backups failed`;
}

// The websites never backed up yet, named: at most three, then how many more.
export function neverLine(domains: string[]): string {
  if (domains.length === 0) return "";
  const shown = domains.slice(0, 3).join(", ");
  const more = domains.length > 3 ? ` and ${domains.length - 3} more` : "";
  return `Not backed up yet: ${shown}${more}.`;
}
