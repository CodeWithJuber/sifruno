import { actorLabel, formatWhen } from "./site-backups-api";
import type { BackupStorage, WebsiteLastBackup } from "./site-backups-api";
import { backupDaysOld, notBackedUpFor } from "./site-page";
import type { isNew } from "./website-view";

// What the Backups page says about the websites' last backups, from the one
// read of the backup storage (each website's last backup, from the server's
// records). Each website whose last backup failed is named with when it
// failed, why in plain words, the admin's next step and Technical details;
// the page links each to its Backups tab. The rest is one line in the
// page's facts, with the websites not backed up for over two days, and
// those not backed up yet, named, each a link to its Backups tab (a last
// backup that succeeded long ago means nights were missed).
// Only websites the nightly backup takes are named for their backups, by
// Home's rule (backupAge in shell/home-model.ts): a website too new to have
// had a night (isNew in website-view.ts) is counted, not named; one whose
// hosting account needs a check is named on its own line, with its
// Settings tab.
// Nothing is said while backup storage is not set up (the page's next step
// is to set it up), for a server too old to send the list, or with no
// websites.

export interface FailedBackup {
  accountId: string; domain: string;
  // When and by what: "The nightly backup failed on 12 Dec 2026, 02:41."
  when: string;
  why: string; next: string; technical: string;
}

// A website never backed up yet (or, on the check line, one that needs a
// check).
export interface NeverBackup { accountId: string; domain: string }
// A website whose last backup succeeded more than recentBackupHours ago,
// and how many whole days ago (backupDaysOld in site-page.ts, the rule the
// website's page and Home share).
export interface OldBackup extends NeverBackup { days: number }

export interface BackupStatus {
  // Each website whose last backup failed, in the server's order (by domain).
  failed: FailedBackup[];
  // The page's facts row: "All 4 websites' last backups succeeded", or
  // "2 failed, 1 not backed up for over 2 days, 1 not backed up yet,
  // 1 waiting for a check, 1 succeeded, 1 new (first backup tonight)".
  line: string;
  tone: "success" | "warning" | "danger" | "neutral";
  // The websites never backed up yet that were made over 2 days ago
  // (isNew), by domain.
  never: NeverBackup[];
  // The websites whose last backup succeeded over two days ago, by domain.
  old: OldBackup[];
  // The websites whose hosting account needs a check, by domain, whatever
  // their last backup: no other list names them.
  check: NeverBackup[];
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

// The hosting account's state. A server older than state sends none: it
// listed only websites with a hosting account and could not tell one that
// needs a check, so the website is taken as active, and the page names what
// it named before. (Without created_at a website counts as made over 2 days
// ago: isNew says no.)
const stateOf = (w: WebsiteLastBackup) => w.state ?? "active";
// A website the nightly backup takes: its hosting account is active or
// suspended (liveSites in internal/sitebackups/manager.go, which also
// needs the account service to report its PHP version; this list does not
// carry that, and every website the panel made has one).
const nightlyTakes = (w: WebsiteLastBackup) => stateOf(w) === "active" || stateOf(w) === "suspended";
// One whose hosting account needs a check: the nightly backup skips it and
// Back up now refuses it (backupReadySite in internal/api/backups.go) until
// it is checked.
const needsCheck = (w: WebsiteLastBackup) => stateOf(w) === "recovery_required";
const byDomain = (a: NeverBackup, b: NeverBackup) => a.domain < b.domain ? -1 : a.domain > b.domain ? 1 : 0;

// newWebsite is website-view.ts's isNew, the rule Home and the website's
// Overview use; the page passes it in. It is not imported here because the
// Home tests load this module with only its other imports replaced.
export function backupStatus(storage: BackupStorage, now: Date, newWebsite: typeof isNew): BackupStatus | undefined {
  if (!storage.configured || storage.websites === undefined) return undefined;
  if (storage.websites_error) return {
    failed: [], never: [], old: [], check: [], tone: "neutral", line: "Not checked",
    unread: { what: "The websites' last backups could not be checked.", why: storage.websites_error, next: "Reload the page in a minute.", technical: storage.websites_error_technical ?? "" },
  };
  // A website that needs a check is named for that alone: until it is
  // checked the panel takes no backup of it, so backing it up is not the
  // next step, whatever its last backup was (its Backups tab still has it).
  // A state the server does not send is left out (a partly deleted website
  // is not listed: it has no hosting account to back up).
  const check = storage.websites.filter(needsCheck).map((w) => ({ accountId: w.account_id, domain: w.domain })).sort(byDomain);
  const list = storage.websites.filter(nightlyTakes);
  // A state the panel does not know is not guessed at, and the nightly
  // backup does not take it: counted, so no website drops off unsaid.
  const unknown = storage.websites.length - list.length - check.length;
  if (list.length === 0 && check.length === 0 && unknown === 0) return undefined;
  const failed = list.filter((w) => w.status === "failed").map((w) => ({
    accountId: w.account_id, domain: w.domain, when: failedWhen(w, storage.timezone), why: w.reason,
    next: w.next || "Open the website's backups, put the cause right, then back it up again.", technical: w.technical,
  }));
  // A website made less than recentBackupHours ago is counted, not named,
  // by the rule Home and its Overview use (isNew): it may not have had a
  // nightly backup yet. (One made over a day ago may have had a night that
  // did not take it; the rule does not tell that apart.)
  const fresh = list.filter((w) => w.status === "never" && newWebsite(w.created_at, now)).length;
  const never = list.filter((w) => w.status === "never" && !newWebsite(w.created_at, now)).map((w) => ({ accountId: w.account_id, domain: w.domain }));
  // A success is fine only while it is recent: the server sends when it ended.
  const old = list.flatMap((w) => {
    const days = w.status === "succeeded" && w.finished_at ? backupDaysOld(Date.parse(w.finished_at), now) : undefined;
    return days === undefined ? [] : [{ accountId: w.account_id, domain: w.domain, days }];
  });
  const succeeded = list.length - failed.length - never.length - fresh - old.length;
  if (failed.length === 0 && never.length === 0 && old.length === 0 && check.length === 0 && unknown === 0 && fresh === 0) {
    return { failed, never, old, check, tone: "success", line: list.length === 1 ? "The website's last backup succeeded" : `All ${count(list.length)}' last backups succeeded` };
  }
  const parts = [
    failed.length ? `${failed.length} failed` : "",
    old.length ? `${old.length} ${notBackedUpFor}` : "",
    never.length ? `${never.length} not backed up yet` : "",
    check.length ? `${check.length} waiting for a check` : "",
    unknown ? `${unknown} with a state the panel does not know` : "",
    succeeded ? `${succeeded} succeeded` : "",
    fresh ? `${fresh} new (first backup tonight)` : "",
  ].filter(Boolean);
  // A website made over 2 days ago and never backed up has missed nights,
  // as Home says ("no backup yet", a warning).
  const tone = failed.length ? "danger" : old.length || never.length || check.length || unknown ? "warning" : succeeded ? "success" : "neutral";
  return { failed, never, old, check, tone, line: parts.join(", ") };
}

// The heading over the failed websites: "2 websites' last backups failed".
export function failedHeading(n: number): string {
  return n === 1 ? "1 website's last backup failed" : `${n} websites' last backups failed`;
}

// A line that names websites: what they are, each website (at most three,
// with a note such as " (3 days)"), how many more, and what to do. The
// Backups page draws each name as a link to the website's tab where that is
// done: its Backups tab, or its Settings tab; partsText is the line as text.
export interface NamedLine { lead: string; names: (NeverBackup & { note: string })[]; more: string; tail: string; tab: "backups" | "settings" }
const shownNames = 3;
function namedLine<T extends NeverBackup>(lead: string, items: T[], note: (item: T) => string, tail: string, tab: NamedLine["tab"] = "backups"): NamedLine {
  const rest = items.length - shownNames;
  return { lead, names: items.slice(0, shownNames).map((item) => ({ accountId: item.accountId, domain: item.domain, note: note(item) })), more: rest > 0 ? ` and ${rest} more` : "", tail, tab };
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

// The websites never backed up yet, named: at most three, then how many
// more, and what to do (they were made over 2 days ago).
export function neverParts(items: NeverBackup[]): NamedLine {
  return namedLine("Not backed up yet: ", items, () => "", `. ${backUpStep(items.length)}`);
}
export function neverLine(items: NeverBackup[]): string {
  return items.length === 0 ? "" : partsText(neverParts(items));
}

// The websites whose hosting account needs a check, named, each a link to
// its Settings tab, which says what the check needs (as the website's
// Overview sends an admin there): what happens to their backups, why, and
// what to do. A customer's login does not open this page.
export function checkParts(items: NeverBackup[]): NamedLine {
  return namedLine("Waiting for a check: ", items, () => "", items.length === 1
    ? ". Its hosting account needs a check, and until then the panel does not back it up. Its Settings tab says what to do."
    : ". Their hosting accounts need a check, and until then the panel does not back them up. Each one's Settings tab says what to do.", "settings");
}
export function checkLine(items: NeverBackup[]): string {
  return items.length === 0 ? "" : partsText(checkParts(items));
}
