import { formatBytes, formatRelative } from "./format";

// Deleting a website, as the admin's dialog says it: what goes for good,
// what stays, the numbers that make it real, and a last backup first. Pure
// pieces, so node tests check the words and rules without a browser;
// websites/DeleteWebsite.tsx draws them.
//
// Each line is what the server's code does, read in the code, not guessed
// (docs/proofs/ux-customer-jobs/u01-delete-website/README.md lists the files):
//
// - internal/wizard/remove.go RemoveSite: the hosting account goes first
//   (its files, its site on the web server), then the database user and
//   database the wizard made, named <hosting account>_wp, or, for a moved
//   website, those its move recorded.
// - internal/hostaccounts store.go delete and native_linux.go Delete: the
//   site leaves the web server's configuration (with its other domains and
//   redirects), the home moves to the trash and is emptied, and the
//   certificate, SSH keys and crontab are removed (removeAccountFiles), and
//   then the site's logs (store.go removeSiteFiles).
// - internal/api/websites.go delete-website: the website leaves every
//   customer login's list (forgetWebsite) and its suspension's reason is
//   removed (forgetSuspension). The login itself stays.
// - internal/hostaccounts store_export.go sweepExports: a deleted account's
//   cPanel backup file is removed by the next sweep (every 30 minutes).
// - Backups on the backup storage are not touched by any of this; the
//   panel's backup routes need the website (internal/api/backups.go
//   backupSite), so after the delete the panel cannot list or restore them.
// - Nothing in the delete touches DNS, or the Activity entries.

// The fields of a website the dialog reads.
export interface DeleteSite {
  account_id: string;
  domain: string;
  username: string;
  state: string;
  aliases: readonly unknown[];
  redirect_count: number;
  copies?: readonly { domain: string }[];
}

// "a, b and c"; more than limit names are counted.
export function nameList(names: readonly string[], limit = 4): string {
  if (names.length === 0) return "";
  const shown = names.slice(0, limit);
  const more = names.length - shown.length;
  const parts = more > 0 ? [...shown, more === 1 ? "1 more" : `${more} more`] : shown;
  return parts.length === 1 ? parts[0] : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

// What the dialog knows when it draws the lists. Each part is undefined
// while it is not known (still being read, could not be read, or not read
// for this viewer); a line that needs it then says less, never more.
export interface DeleteKnown {
  // The customer logins that open the website.
  logins?: readonly string[];
  // Whether backup storage is set up on this server.
  backups?: boolean;
  // How many backups of this website the storage lists. Undefined while
  // that is not known: still being read, or the list could not be read.
  snapshots?: number;
}

export interface DeleteLists { gone: string[]; stays: string[] }

export function deleteLists(site: DeleteSite, known: DeleteKnown): DeleteLists {
  const others = site.aliases.length, redirects = site.redirect_count;
  const gone = [
    `Its files and the hosting account ${site.username}`,
    "The database made with the website, or the databases copied in when it was moved here, with their database users",
    ...(others || redirects ? [`Its ${[others ? plural(others, "other domain", "other domains") : "", redirects ? plural(redirects, "redirect", "redirects") : ""].filter(Boolean).join(" and ")}`] : []),
    "Its certificate, cron jobs and SSH keys for SFTP access",
    "Its access and error logs on this server, which hold its visitors' requests",
    ...(site.state === "suspended" ? ["The reason it is suspended"] : []),
    "Its cPanel backup file, if one is waiting to be downloaded",
  ];
  const stays = [
    // No line for a website the storage lists no backup of: nothing stays.
    ...(known.backups && known.snapshots !== 0 ? [`${known.snapshots === undefined ? "Any backups of it" : "Its backups"} on your backup storage. An admin can restore them into another website, from the Backups page, under Bring back a deleted website or a lost server.`] : []),
    known.logins === undefined ? "Any customer login that opens it, without this website"
      : known.logins.length === 0 ? "" : `${known.logins.length === 1 ? "The customer login" : "The customer logins"} ${nameList(known.logins)}, without this website`,
    ...(site.copies?.length ? [`Its test ${site.copies.length === 1 ? "copy" : "copies"} ${nameList(site.copies.map((copy) => copy.domain))}, ${site.copies.length === 1 ? "a website of its own" : "each a website of its own"}`] : []),
    "Its entries in Activity",
    "Its DNS records at the domain's registrar or DNS host. Change them there.",
  ].filter(Boolean);
  return { gone, stays };
}

// The numbers the dialog shows. A value is the figure, "Reading…" or
// "Not known" when it could not be read.
export type Figure<T> = { state: "ready"; value: T } | { state: "reading" } | { state: "failed" };
export interface Snapshotish { time: string }
export interface BackupsSeen { configured: boolean; snapshots: readonly Snapshotish[]; snapshots_error: string }

export function figureText<T>(figure: Figure<T>, text: (value: T) => string): string {
  return figure.state === "ready" ? text(figure.value) : figure.state === "reading" ? "Reading…" : "Not known";
}

export const otherDomainsText = (site: Pick<DeleteSite, "aliases" | "redirect_count">) => {
  const others = site.aliases.length === 0 ? "None" : String(site.aliases.length);
  return site.redirect_count ? `${others}, ${plural(site.redirect_count, "redirect", "redirects")}` : others;
};
export const diskText = (bytes: number) => formatBytes(bytes);

// The newest backup on the storage, newest first as the server lists them;
// the times are compared anyway.
export function newestBackupText(backups: BackupsSeen, now: Date = new Date()): string {
  if (!backups.configured) return "Backups are not set up";
  if (backups.snapshots_error) return "Not known";
  if (backups.snapshots.length === 0) return "No backup exists";
  const newest = backups.snapshots.reduce((a, b) => Date.parse(b.time) > Date.parse(a.time) ? b : a);
  return formatRelative(newest.time, now);
}

// ---- A last backup first ------------------------------------------------------

export interface JobSeen { kind: string; started_at: string; actor?: string }
export interface ResultSeen { kind: string; status: "succeeded" | "failed"; started_at: string; finished_at: string; message: string; step?: string; detail?: string; snapshot?: string }
export interface BackupsNow extends BackupsSeen { ready: boolean; running: JobSeen | null; last_backup: ResultSeen | null }

// Whether "Back up first" is offered, and if not, why.
export type Offer = { kind: "offer" } | { kind: "reading" } | { kind: "not-set-up" } | { kind: "not-ready" } | { kind: "cannot" } | { kind: "unread" };

export function backupOffer(backups: BackupsNow | undefined, failed: boolean, mayBackUp: boolean): Offer {
  if (!mayBackUp) return { kind: "cannot" };
  if (!backups) return failed ? { kind: "unread" } : { kind: "reading" };
  if (!backups.configured) return { kind: "not-set-up" };
  if (!backups.ready) return { kind: "not-ready" };
  return { kind: "offer" };
}

// Why no last backup can be made, and what to do; the delete is not held up.
export function offerNote(offer: Offer): string {
  switch (offer.kind) {
    case "not-set-up": return "Backups are not set up on this server, so no backup can be made first. Set up backup storage under Backups to keep a copy of the next website. You can still delete this one.";
    case "not-ready": return "Backups cannot run on this server: the backup program is missing or is not the expected version. Run the installer again on the server to repair it. You can still delete the website.";
    case "unread": return "The panel could not read this website's backups, so it cannot offer a backup first. Close this dialog and check the website's Backups page, or delete without one.";
    default: return "";
  }
}

// Where a backup started here stands, from the website's backups as the
// server reports them. started: the job "Back up first" started (the
// server's 202 answer). A job is done only when the server's own result for
// that job says it succeeded.
export type Progress =
  | { kind: "idle" }
  | { kind: "running"; job: JobSeen; ours: boolean }
  | { kind: "done"; result: ResultSeen }
  | { kind: "failed"; result: ResultSeen }
  | { kind: "unknown" };

const sameTime = (a: string, b: string) => Date.parse(a) === Date.parse(b);

export function backupProgress(backups: Pick<BackupsNow, "running" | "last_backup"> | undefined, started: JobSeen | undefined): Progress {
  const running = backups?.running;
  if (running) return { kind: "running", job: running, ours: Boolean(started && running.kind === "backup" && sameTime(running.started_at, started.started_at)) };
  if (!started) return { kind: "idle" };
  // Started, but the server's read does not show it yet: still running.
  if (!backups) return { kind: "running", job: started, ours: true };
  const result = backups.last_backup;
  if (result && sameTime(result.started_at, started.started_at)) return result.status === "succeeded" ? { kind: "done", result } : { kind: "failed", result };
  return { kind: "unknown" };
}

// A job still runs: the delete waits. The server does not: its delete does
// not check for a running backup, restore or restore test, and would take
// the files away under it.
export const deleteWaits = (progress: Progress) => progress.kind === "running";

const jobName: Record<string, string> = { backup: "A backup", restore: "A restore", drill: "A restore test" };

export function progressText(progress: Progress, now: Date = new Date()): string {
  switch (progress.kind) {
    case "running": {
      const since = formatRelative(progress.job.started_at, now);
      return progress.ours ? `Backing up… started ${since}. The panel checks every 5 seconds.` : `${jobName[progress.job.kind] ?? "A job"} of this website is running, started ${since}.`;
    }
    case "done": return `Backup done, ${formatRelative(progress.result.finished_at, now)}. You can delete the website now.`;
    case "unknown": return "The backup has ended, but the panel cannot tell its result. Check the website's Backups page before you delete.";
    default: return "";
  }
}

export const waitText = "Delete waits until it has ended: the server would delete the files while they are being read. You can close this dialog; the job keeps running and its result shows on the Backups page.";

// The failed backup as a problem: what, why (the server's own message),
// next, and the step and the server's words under Technical details.
export function backupFailedProblem(result: ResultSeen): { what: string; why: string; next: string; technical: string; status: number } {
  return {
    what: "The backup failed.",
    why: result.message || "The server reported a failed backup without a reason.",
    next: "Try Back up first again, or delete without a backup. The website's Backups page shows this result.",
    technical: [result.step ? `step: ${result.step}` : "", result.detail ?? ""].filter(Boolean).join("\n"),
    status: 0,
  };
}

// ---- After the delete ---------------------------------------------------------

// Where the backups of a deleted website are found: no website lists them
// any more, but Find old websites on the Backups page does (OldWebsites.tsx).
// The page no longer knows whether the website had any, so it says "if".
export function afterDeleteBackups(configured: boolean | undefined): string {
  return configured ? "If this website had backups, they are still on your backup storage. To bring it back, make a website, then open Bring back a deleted website or a lost server on the Backups page and restore the backup into it." : "";
}
// Technical details for that line: the repository's own words.
export const afterDeleteTechnical = (accountId: string) => `restic snapshots tagged acct-${accountId}, host sifruno`;
