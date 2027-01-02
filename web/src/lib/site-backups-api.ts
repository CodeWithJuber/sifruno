import { formatBytes, formatDateTime } from "./format";
import { validSession } from "./sites-api";

// Client for website backups: the Backup storage page and a website's
// Backups page. The broker does the work and the server is the authority on
// every rule; the checks here mirror it so a form can say what is wrong
// before anything is sent. The repository password arrives in the answer
// to a save, or when the admin asks to see it again, until they confirm it
// is saved; it is never stored, logged or put in an error. The saved
// password of an old server's backups goes the other way, once, in the
// request that opens them.

// update: a WordPress update from a website's Overview, which backs the
// website up first (wordpress-updates-api.ts). live: a test copy that is put
// live (put-live.ts); the copy has it too, while it is read.
export type JobKind = "backup" | "restore" | "drill" | "update" | "live";
export type RestoreWhat = "files" | "database" | "both";
// What a finished restore's record says it restored: item is one file or
// folder, the one at its path.
export type RestoredWhat = RestoreWhat | "item";

// The last check of storage this server should only be able to add to:
// every attempt to delete or change a file there was refused (locked), one
// was not (not_locked), or there is no answer that says (unknown).
export type LockState = "locked" | "not_locked" | "unknown";
// not_locked_at: the last check that found it not locked, while none since has
// found it locked; an unknown state does not take that back.
//
// How much the storage held when it was last read. overdue: backups the
// clean-up would have removed more than a week ago.
export interface StorageStored { at: string; bytes: number; backups: number; oldest: string | null; overdue: number }
export interface StorageLock { state: LockState; message: string; technical: string; checked_at: string | null; locked_at: string | null; not_locked_at: string | null; stored: StorageStored | null }
// append_only: storage this server was set up to only add to; whether it is
// so is the storage's lock. An older server sends neither.
export interface BackupTarget { host: string; port: number; user: string; path: string; append_only?: boolean; host_keys: string[] }
export interface DrillRecord {
  account_id: string; domain: string; passed: boolean; checked_at: string;
  snapshot?: string; snapshot_time?: string; files: number; subset?: string;
  message: string; step?: string; detail?: string;
}
export interface PruneRecord { at: string; passed: boolean; removed: number; message: string; step?: string; detail?: string }
// One website's last backup, from the server's own records (no backup
// storage is read). A failed one has the reason in plain words, the admin's
// next step and what goes under Technical details; the others have them
// empty. finished_at is null when the website was never backed up. state
// is the hosting account's (active, suspended or recovery_required; a
// partly deleted website is not listed) and created_at when the website was
// made, as the Websites list sends them. nightly is whether the nightly
// backup takes the website, by the nightly run's own rule (TakesNightly in
// internal/sitebackups/manager.go). waits_first_nightly is whether the
// website waits for its first nightly backup, as the server decides it
// (WaitsFirstNightly there; awaitsFirstNightly in site-page.ts reads it). A
// server older than them sends none, and they are left out:
// backup-status.ts then takes the website as active, taken by the nightly
// backup, and waiting when it was made less than recentBackupHours ago.
export type LastBackupStatus = "failed" | "succeeded" | "never";
export interface WebsiteLastBackup {
  account_id: string; domain: string; state?: string; nightly?: boolean; waits_first_nightly?: boolean; created_at?: string; status: LastBackupStatus; finished_at: string | null; actor: string;
  reason: string; next: string; technical: string;
}
// last_nightly_started_at, the admin's answer's alone, is when the last
// nightly backup that ran with backup storage set up and finished began
// (RFC 3339): null until one has; left out for a server older than it. The
// Backup storage page says no nightly backup has finished yet while it is
// null; whether a website waits for its first one is the website's own
// waits_first_nightly.
// websites, from a server that sends it, is each website's last backup,
// failed first; websites_error says why the websites could not be read.
export interface BackupStorage {
  ready: boolean; public_key: string; configured: boolean; target: BackupTarget | null; lock?: StorageLock; password_saved: boolean;
  nightly_at: string; timezone: string; last_nightly_started_at?: string | null; last_drill: DrillRecord | null; last_prune: PruneRecord | null;
  websites?: WebsiteLastBackup[]; websites_error?: string; websites_error_technical?: string;
  // The copies of the server's own settings; a server older than them
  // sends none.
  server_copies?: ServerCopies;
}
// A copy of the server's own settings (its customers, sign-ins, settings
// and account records) in the backup storage: the one running, the last
// that ended, and the last that succeeded.
export interface ServerCopy {
  status: "succeeded" | "failed"; started_at: string; finished_at: string; actor: string;
  snapshot?: string; bytes: number; message: string; step?: string; detail?: string;
}
export interface ServerCopies { running_since: string | null; last: ServerCopy | null; last_good: ServerCopy | null }
export interface BackupStorageSaved extends BackupStorage { initialized: boolean; password?: string }
export interface RunningJob { kind: JobKind; started_at: string; actor: string }
export interface JobResult {
  kind: JobKind; status: "succeeded" | "failed"; started_at: string; finished_at: string; actor: string;
  snapshot?: string; what?: RestoredWhat; path?: string; copy_as?: string; message: string; step?: string; detail?: string;
  // For an update: the WordPress version after it, when it could be read.
  version?: string;
  // For a restore: of a backup of a website that is not on this server, so
  // it is not in this website's own list.
  old?: boolean;
  // For a restore a customer started: the id of the backup of the website
  // as it was, made just before it; or that this backup failed, so nothing
  // was restored.
  before?: string; before_failed?: boolean;
  // For an update that failed: nothing was updated, so there is nothing to
  // put back.
  unchanged?: boolean;
}
export interface Snapshot { id: string; time: string; bytes: number; files: number; databases: string[] }
// snapshots_error is why the backups could not be listed, in plain words
// for both readers, or empty. snapshots_error_technical, from a server that
// sends it, is what that reason leaves out (the step, the admin's step, the
// internal names), for Technical details. waits_first_nightly is whether
// this website waits for its first nightly backup, as the server decides
// it (awaitsFirstNightly in site-page.ts reads it); a server older than it
// sends none, and it is left out.
export interface SiteBackups {
  configured: boolean; ready: boolean; domain: string; revision: number; nightly_at: string; timezone: string; waits_first_nightly?: boolean;
  // Old backups are removed by the storage server, not by this one.
  storage_cleans_up?: boolean;
  // While the website is suspended its customer cannot restore a backup.
  suspended?: boolean;
  running: RunningJob | null; last_backup: JobResult | null; last_restore: JobResult | null; last_drill: DrillRecord | null;
  // The last WordPress update, with the backup taken just before it; a
  // server older than updates sends none.
  last_update?: JobResult | null;
  snapshots: Snapshot[]; snapshots_error: string; snapshots_error_technical?: string;
}
export interface TargetForm { host: string; port: string; user: string; path: string; known_hosts: string; append_only?: boolean }

// Backups in the storage of websites that are not on this server: a lost
// server's, once its storage is open here, or a website deleted here.
// domain is missing for backups made before the server wrote the address on
// them; username is then what tells them apart. websites are the ones here
// a backup can go into.
export interface OldWebsite { account_id: string; username: string; domain?: string; snapshots: Snapshot[] }
export interface OldWebsiteTarget { account_id: string; domain: string; username: string; revision: number }
export interface OldWebsites { old_websites: OldWebsite[]; websites: OldWebsiteTarget[] }

export const readTimeoutMs = 150000; // the server waits up to 2 minutes for the snapshot list
export const saveTimeoutMs = 300000; // opening or making a repository may take 3 minutes
export const pollIntervalMs = 5000;
export const retention = "all from the last 7 days, and 4 weekly";
// How long a website's backups are kept, true for its customer as well as
// for an admin.
export const keptLine = (data: Pick<SiteBackups, "storage_cleans_up">): string =>
  data.storage_cleans_up ? "How long they are kept is set on the backup storage server." : `Kept: ${retention}.`;
// Backups run every night, so one older than two days means a night was
// missed: the website's page and the Backups page both say so.
export const recentBackupHours = 48;

// ---- Checks that mirror the server ----------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const bool = (v: unknown): v is boolean => typeof v === "boolean";
const count = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v) && v >= 0;
const date = (v: unknown): v is string => text(v) && v.length <= 64 && !Number.isNaN(Date.parse(v));
const optionalText = (v: unknown, limit = 2000) => v === undefined || (text(v) && v.length <= limit);
export const validAccountId = (v: unknown): v is string => text(v) && /^[a-f0-9]{32}$/.test(v);
export const validSnapshotId = (v: unknown): v is string => text(v) && /^[a-f0-9]{64}$/.test(v);
const kinds: readonly string[] = ["backup", "restore", "drill", "update", "live"];
const whats: readonly string[] = ["files", "database", "both"];
const restoredWhats: readonly string[] = [...whats, "item"];
const dbName = (v: unknown): v is string => text(v) && /^[A-Za-z0-9_]{1,64}$/.test(v);

const hostName = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/;
const ipv4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;
const ipv6 = /^[0-9a-f:]+$/;

// Each field's rule, as the broker checks it. A message says how to fix it.
export function checkHost(value: string): string | undefined {
  if (!value) return "Enter the storage server's DNS name or IP address.";
  if (value.length > 253) return "Use at most 253 characters.";
  if (value !== value.toLowerCase()) return "Use lowercase letters.";
  if (value.startsWith("-")) return "A host name cannot start with a hyphen.";
  if (value === "0.0.0.0" || value === "::") return "Enter the storage server's own address.";
  if (ipv4.test(value) || (value.includes(":") && ipv6.test(value)) || hostName.test(value)) return undefined;
  return "Use a DNS name such as backup.example.com, or an IP address.";
}

export function checkPort(value: string): string | undefined {
  if (!value) return "Enter the SSH port. It is usually 22.";
  if (!/^\d{1,5}$/.test(value) || Number(value) < 1 || Number(value) > 65535) return "Use a whole number from 1 to 65535.";
  return undefined;
}

export function checkUser(value: string): string | undefined {
  if (!value) return "Enter the user the backups sign in as on the storage server.";
  if (!/^[a-z_][a-z0-9_.-]{0,31}$/.test(value)) return "Use up to 32 lowercase letters, digits, _ . or -, starting with a letter or _.";
  return undefined;
}

export function checkPath(value: string): string | undefined {
  if (!value) return "Enter the folder on the storage server, such as /srv/backups/this-server.";
  if (!value.startsWith("/")) return "Start the folder with / (an absolute path).";
  if (value.length > 512) return "Use at most 512 characters.";
  if (value.endsWith("/") || value.includes("//")) return "Remove the extra or trailing /.";
  if (!/^(\/[A-Za-z0-9._-]+)+$/.test(value)) return "Use only letters, digits and . _ - / in the folder. Spaces and quotes are not allowed.";
  if (value.split("/").some((part) => part === "." || part === "..")) return "Remove . and .. from the folder.";
  return undefined;
}

// Storage this server can only add to takes a new file under any name in its
// folder, so the folder may hold nothing that a sign-in, the system or a web
// server reads: it is no home and holds none. The helper decides the same
// (addOnlyFolder in internal/hostaccounts/backup_lock.go), and both are
// tested with internal/hostaccounts/testdata/add-only-folders.json.
const systemFolders = new Set(["bin", "boot", "dev", "etc", "lib", "lib32", "lib64", "libx32", "proc", "root", "run", "sbin", "sys", "tmp", "usr"]);
const systemVarFolders = new Set(["cache", "db", "empty", "lock", "log", "mail", "run", "spool", "tmp", "www"]);
const webFolders = new Set(["public_html", "htdocs", "httpdocs", "cgi-bin"]);

export function checkAddOnlyFolder(user: string, folder: string): string | undefined {
  const parts = folder.slice(1).split("/"), n = parts.length, [top = "", second = ""] = parts;
  const taken = n >= 2 && parts[n - 1] !== user && !systemFolders.has(top)
    && parts.every((part, i) => !part.startsWith(".") && !webFolders.has(part) && !(/^(home[0-9]*|homes|users|Users)$/.test(part) && n - i <= 2))
    && !(top === "var" && (n < 3 || systemVarFolders.has(second) || (second === "lib" && n < 4)))
    && !(top === "srv" && (second === "www" || second === "http"));
  return taken ? undefined : "This may be a user's home or hold one, or belong to the system. Use a folder that holds only the backups, such as /srv/backups/this-server.";
}

const keyTypes = new Set(["ssh-ed25519", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521", "ssh-rsa"]);

// ssh-keyscan's lines: "[host] type base64", comments skipped. The server
// checks each key in full; this only catches a paste of the wrong thing.
export function checkKnownHosts(value: string): string | undefined {
  if (!value.trim()) return "Paste the storage server's host key. Run ssh-keyscan on a trusted machine to get it.";
  if (value.length > 3500) return "The host key text is too long. Paste only the lines ssh-keyscan prints for this host.";
  const lines = value.split("\n").map((line) => line.trim()).filter((line) => line && !line.startsWith("#"));
  if (lines.length === 0) return "Only comments were pasted. Paste the lines that hold a key.";
  for (const line of lines) {
    const fields = line.split(/\s+/);
    const type = keyTypes.has(fields[0]) ? fields[0] : fields[1];
    const key = keyTypes.has(fields[0]) ? fields[1] : fields[2];
    if (!type || !keyTypes.has(type) || !key || !/^[A-Za-z0-9+/]+={0,2}$/.test(key)) return "Each line must hold a key type (such as ssh-ed25519) and the key, as ssh-keyscan prints them.";
  }
  if (lines.length > 8) return "Paste at most 8 keys.";
  return undefined;
}

export type TargetField = Exclude<keyof TargetForm, "append_only">;
export const targetChecks: Record<TargetField, (value: string) => string | undefined> = {
  host: checkHost, port: checkPort, user: checkUser, path: checkPath, known_hosts: checkKnownHosts,
};

// One field's problem, as the kind of storage asks for it.
export function checkTarget(field: TargetField, value: string, form: TargetForm): string | undefined {
  const problem = targetChecks[field](value);
  if (problem || !form.append_only) return problem;
  if (field === "path") return checkAddOnlyFolder(form.user.trim(), value);
  if (field === "user" && value === "root") return "Use a user for the backups alone, not root: root can do everything on the storage server.";
  return undefined;
}

// The first problem by field, or the exact body the server takes.
export function targetBody(form: TargetForm): { body: { host: string; port: number; user: string; path: string; known_hosts: string; append_only?: true } } | { field: TargetField; problem: string } {
  const trimmed = { ...form, host: form.host.trim(), port: form.port.trim(), user: form.user.trim(), path: form.path.trim() };
  for (const field of Object.keys(targetChecks) as TargetField[]) {
    const problem = checkTarget(field, trimmed[field], trimmed);
    if (problem) return { field, problem };
  }
  return { body: { host: trimmed.host, port: Number(trimmed.port), user: trimmed.user, path: trimmed.path, known_hosts: trimmed.known_hosts.replace(/\r\n?/g, "\n"), ...(form.append_only ? { append_only: true as const } : {}) } };
}

// The saved password as the server makes it: 43 letters, digits, - and _.
export function checkBackupPassword(value: string): string | undefined {
  if (!value) return "Enter the backup password you saved for that folder.";
  if (!/^[A-Za-z0-9_-]{43}$/.test(value)) return "That is not a whole backup password. It has 43 letters, digits, - and _, with no spaces.";
  return undefined;
}

// A form filled from the saved target, so a change keeps what is there.
export function formFromTarget(target: BackupTarget | null): TargetForm {
  if (!target) return { host: "", port: "22", user: "", path: "", known_hosts: "" };
  return { host: target.host, port: String(target.port), user: target.user, path: target.path, known_hosts: target.host_keys.join("\n"), ...(target.append_only ? { append_only: true } : {}) };
}

// A restore goes ahead only when the domain was typed again, exactly.
export function checkConfirmDomain(domain: string, typed: string): string | undefined {
  if (!typed) return `Type ${domain} to confirm.`;
  return typed === domain ? undefined : `That does not match. Type ${domain} exactly.`;
}

// backupFirst: the dialog said that the website is backed up first, so the
// server is asked to, whoever the session belongs to by then.
export function restoreBody(site: Pick<SiteBackups, "domain" | "revision">, snapshot: Snapshot, what: RestoreWhat, typed: string, backupFirst = false): { body: { snapshot: string; what: RestoreWhat; confirm_domain: string; expected_revision: number; backup_first?: true } } | { problem: string } {
  if (!whats.includes(what)) return { problem: "Choose what to restore: files, database or both." };
  if (what !== "files" && snapshot.databases.length === 0) return { problem: "This backup holds no database. Restore the files only." };
  const problem = checkConfirmDomain(site.domain, typed);
  if (problem) return { problem };
  return { body: { snapshot: snapshot.id, what, confirm_domain: typed, expected_revision: site.revision, ...(backupFirst ? { backup_first: true as const } : {}) } };
}

// Which website here an old one's backup most likely goes into: the one with
// its address, which the admin made again.
export const sameWebsite = (old: OldWebsite, websites: OldWebsiteTarget[]): OldWebsiteTarget | undefined =>
  old.domain ? websites.find((site) => site.domain === old.domain) : undefined;

export function oldRestoreBody(old: OldWebsite, snapshot: Snapshot, target: OldWebsiteTarget | undefined, typed: string): { body: { old_account_id: string; snapshot: string; account_id: string; confirm_domain: string; expected_revision: number } } | { field: "target" | "confirm"; problem: string } {
  if (!target) return { field: "target", problem: "Choose the website the backup goes into." };
  const problem = checkConfirmDomain(target.domain, typed);
  if (problem) return { field: "confirm", problem };
  return { body: { old_account_id: old.account_id, snapshot: snapshot.id, account_id: target.account_id, confirm_domain: typed, expected_revision: target.revision } };
}

// What it changes, and what it leaves to the admin: the address inside a
// WordPress database is not rewritten.
export function oldRestoreEffect(old: OldWebsite, snapshot: Snapshot, target: OldWebsiteTarget | undefined): string {
  const files = "The website's files are replaced by the backup's copies. Files that are not in the backup stay.";
  const database = snapshot.databases.length ? ` ${snapshot.databases.length === 1 ? "Its database is" : "Its databases are"} replaced by the backup's.` : " The backup holds no database.";
  const address = target && old.domain && old.domain !== target.domain ? ` If it is a WordPress website, its database keeps the old address, ${old.domain}: change it there afterwards.` : "";
  return `${files}${database}${address}`;
}

// What a restore changes, said before the person confirms it.
export function restoreEffect(what: RestoreWhat): string {
  const files = "The website's files are replaced by the backup's. Files added since the backup stay.";
  const database = "The database is replaced: posts, orders and other changes made since the backup are lost.";
  return what === "files" ? files : what === "database" ? database : `${files} ${database}`;
}
// A customer's restore has a backup of the website as it is made first.
export const backedUpFirst = "First, the website is backed up as it is now. Restoring that backup puts back what this one replaces, but files and tables this one adds stay. If that backup fails, nothing is restored.";

// The page asks again every 5 s while a job runs, and stops when it ends.
export const shouldPoll = (site: Pick<SiteBackups, "running"> | undefined) => Boolean(site?.running);

// Only an answer that carries the password opens the dialog, and the
// dialog closes only after the person says it is saved and the server has
// recorded that.
export const passwordFrom = (saved: BackupStorageSaved): string | undefined => text(saved.password) && saved.password.length > 0 ? saved.password : undefined;
export const canClosePassword = (confirmed: boolean) => confirmed;

// ---- Words and numbers --------------------------------------------------------

// Kept for the screens that still call them; new code calls lib/format.
// A backup time is shown on the reader's clock; the schedule's zone decides
// whether the reader's zone is named (lib/format's time rule).
export { formatBytes };
// Without the schedule's zone (the Websites list carries none), the
// reader's clock alone.
export const formatWhen = (iso: string, timezone?: string): string => formatDateTime(iso, "datetime", timezone);

// "today at 02:36" on the reader's clock; another day keeps its date.
export function formatLatest(iso: string, timezone?: string): string {
  const text = formatDateTime(iso, "auto", timezone);
  return formatDateTime(iso, "auto") === formatDateTime(iso, "time") ? `today at ${text}` : text;
}

export function scheduleLine(nightlyAt: string, timezone: string): string {
  return `Every night at ${nightlyAt || "02:30"}, ${timezone || "server time"}. Kept: ${retention}.`;
}

// The site's answer gives the server's clock, not this site's eligibility.
// Only waits_first_nightly confirms a first run, even for a suspended site.
export function emptyBackupLine(data: SiteBackups, canBackUp: boolean, host: string): string {
  const empty = "No backups are available.";
  if (!data.ready || data.running || data.last_backup?.status === "failed") return empty;
  if (!data.last_backup && data.waits_first_nightly === true) {
    const time = data.nightly_at ? ` at ${data.nightly_at} (${data.timezone || "server time"})` : "";
    return `The first backup is scheduled for the next nightly run${time}.${canBackUp ? " To start sooner, choose Back up now." : ""}`;
  }
  if (data.last_backup) return `${empty} ${canBackUp ? "Check the backup storage." : `Ask ${host} to check the backup storage.`}`;
  return `${empty} ${canBackUp ? "Check the Settings page for account issues before choosing Back up now." : `Ask ${host} to check backups for this website.`}`;
}

// The API calls a restore test a drill; people read "restore test".
export const kindLabel: Record<JobKind, string> = { backup: "Backup", restore: "Restore", drill: "Restore test", update: "WordPress update", live: "Putting a test copy live" };
export const whatLabel: Record<RestoredWhat, string> = { files: "Files", database: "Database", both: "Files and database", item: "One file or folder" };

// Who started a job, in words: the panel's own sessions are recorded as
// "local-operator", which names no person, and a customer's login as
// "customer:" and its name.
export function actorLabel(actor: string): string {
  if (actor === "scheduler") return "the nightly schedule";
  if (!actor || actor === "local-operator") return "an admin";
  return actor.replace(/^customer:/, "");
}

export function runningLine(job: RunningJob, timezone: string): string {
  const verb = { backup: "A backup is running", restore: "A restore is running", drill: "A restore test is running", update: "A WordPress update, with a backup first, is running", live: "A test copy is being put live" }[job.kind];
  return `${verb}. Started by ${actorLabel(job.actor)} at ${formatWhen(job.started_at, timezone)}.`;
}

// The copies of the server's own settings as the Backups page says them:
// the state of the last one, and the last good one's line when the last one
// failed. A size is what was read, before the storage compresses it.
export interface ServerCopyWords { tone: "success" | "danger" | "neutral" | "info"; label: string; at?: string; detail: string; next?: string; technical: string }
export function serverCopyWords(copies: ServerCopies, configured: boolean, timezone: string): ServerCopyWords {
  const { last, last_good: good, running_since: running } = copies;
  if (running) return { tone: "info", label: "Copying now", detail: `Started ${formatWhen(running, timezone)}.`, technical: "" };
  if (!configured) return { tone: "neutral", label: "No copy yet", detail: "Set up backup storage first.", technical: "" };
  if (!last) return { tone: "neutral", label: "No copy yet", detail: "The next nightly backup makes the first one, or choose Copy now.", technical: "" };
  if (last.status === "succeeded") return { tone: "success", label: "Copied", at: last.finished_at, detail: `${formatBytes(last.bytes)}. Started by ${actorLabel(last.actor)}.`, technical: resultTechnical(last) };
  const kept = good ? `The last good copy is from ${formatWhen(good.finished_at, timezone)}, ${formatBytes(good.bytes)}.` : "There is no good copy yet.";
  return { tone: "danger", label: "Failed", at: last.finished_at, detail: `${last.message} ${kept}`, next: "Put right what stopped it, then choose Copy now.", technical: resultTechnical(last) };
}

// Technical details of a result: the step and the server's own words, then the
// backup's id, which only belongs here.
export function resultTechnical(result: { step?: string; detail?: string; snapshot?: string; subset?: string }): string {
  return [result.step ? `step: ${result.step}` : "", result.detail ?? "", result.snapshot ? `backup id: ${result.snapshot}` : "", result.subset ? `data checked: ${result.subset} of the repository` : ""].filter(Boolean).join("\n");
}

// ---- Reading the server's answers -----------------------------------------

function parseTarget(v: unknown): BackupTarget | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !text(v.host) || !count(v.port) || !text(v.user) || !text(v.path) || !optionalBool(v.append_only)) return undefined;
  const keys = v.host_keys === null || v.host_keys === undefined ? [] : v.host_keys;
  if (!Array.isArray(keys) || keys.length > 16 || !keys.every((key) => text(key) && key.length < 2000)) return undefined;
  return { host: v.host, port: v.port, user: v.user, path: v.path, ...(v.append_only ? { append_only: true } : {}), host_keys: [...keys] as string[] };
}

const lockStates: readonly string[] = ["locked", "not_locked", "unknown"];

function parseStored(v: unknown): StorageStored | null | undefined {
  if (v === null) return null;
  if (!object(v) || !date(v.at) || !count(v.bytes) || !count(v.backups) || !count(v.overdue) || !(v.oldest === undefined || date(v.oldest))) return undefined;
  return { at: v.at, bytes: v.bytes, backups: v.backups, oldest: date(v.oldest) ? v.oldest : null, overdue: v.overdue };
}

// The last check of add-only storage: null for ordinary storage and from an
// older server. A state that is not one of the three is no answer, and
// never read as locked.
function parseLock(v: unknown): StorageLock | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !text(v.state) || !lockStates.includes(v.state) || !text(v.message) || !v.message || v.message.length > 2000) return undefined;
  if (!optionalText(v.technical) || !(v.checked_at === null || date(v.checked_at)) || !(v.locked_at === null || date(v.locked_at))) return undefined;
  // A server older than not_locked_at does not send it.
  if (!(v.not_locked_at === null || v.not_locked_at === undefined || date(v.not_locked_at))) return undefined;
  const stored = parseStored(v.stored);
  if (stored === undefined || (v.state === "locked" && v.checked_at === null)) return undefined;
  return { state: v.state as LockState, message: v.message, technical: text(v.technical) ? v.technical : "", checked_at: v.checked_at, locked_at: v.locked_at, not_locked_at: v.not_locked_at ?? null, stored };
}

function parseDrill(v: unknown): DrillRecord | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !text(v.account_id) || !text(v.domain) || !bool(v.passed) || !date(v.checked_at) || !count(v.files) || !text(v.message)) return undefined;
  if (!optionalText(v.snapshot, 64) || !optionalText(v.subset, 16) || !optionalText(v.step, 32) || !optionalText(v.detail) || (v.snapshot_time !== undefined && !date(v.snapshot_time))) return undefined;
  return { account_id: v.account_id, domain: v.domain, passed: v.passed, checked_at: v.checked_at, snapshot: v.snapshot as string | undefined, snapshot_time: v.snapshot_time as string | undefined, files: v.files, subset: v.subset as string | undefined, message: v.message, step: v.step as string | undefined, detail: v.detail as string | undefined };
}

function parsePrune(v: unknown): PruneRecord | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !date(v.at) || !bool(v.passed) || !count(v.removed) || !text(v.message) || !optionalText(v.step, 32) || !optionalText(v.detail)) return undefined;
  return { at: v.at, passed: v.passed, removed: v.removed, message: v.message, step: v.step as string | undefined, detail: v.detail as string | undefined };
}

function parseServerCopy(v: unknown): ServerCopy | null | undefined {
  if (v === null) return null;
  if (!object(v) || (v.status !== "succeeded" && v.status !== "failed") || !date(v.started_at) || !date(v.finished_at) || !text(v.actor) || !count(v.bytes) || !text(v.message)) return undefined;
  if (!optionalText(v.snapshot, 64) || !optionalText(v.step, 32) || !optionalText(v.detail)) return undefined;
  return { status: v.status, started_at: v.started_at, finished_at: v.finished_at, actor: v.actor, snapshot: v.snapshot as string | undefined, bytes: v.bytes, message: v.message, step: v.step as string | undefined, detail: v.detail as string | undefined };
}

// The copies of the server's own settings: {} for an older server, which
// sends none; null for an answer not in the agreed form.
function parseServerCopies(v: ObjectValue): Pick<BackupStorage, "server_copies"> | null {
  const copies = v.server_copies;
  if (copies === undefined) return {};
  if (!object(copies) || !(copies.running_since === null || date(copies.running_since))) return null;
  const last = parseServerCopy(copies.last), good = parseServerCopy(copies.last_good);
  if (last === undefined || good === undefined || (good !== null && good.status !== "succeeded")) return null;
  return { server_copies: { running_since: copies.running_since as string | null, last, last_good: good } };
}

const lastStatuses: readonly string[] = ["failed", "succeeded", "never"];

// A flag a newer server sends: a boolean, or left out by an older one.
const optionalBool = (v: unknown): boolean => v === undefined || bool(v);

// A state as the Websites list's reading takes it (websites-api.ts).
const accountState = (v: unknown): v is string => text(v) && /^[a-z_]{1,40}$/.test(v);

// When the last nightly backup began (the admin's answer): a time, null
// before any, or left out for an older server (undefined). Anything else
// is not the agreed form.
function parseLastNightly(v: ObjectValue): { last_nightly_started_at?: string | null } | undefined {
  if (v.last_nightly_started_at === undefined) return {};
  if (v.last_nightly_started_at === null) return { last_nightly_started_at: null };
  return date(v.last_nightly_started_at) ? { last_nightly_started_at: v.last_nightly_started_at } : undefined;
}

function parseLastBackup(v: unknown): WebsiteLastBackup | undefined {
  if (!object(v) || !validAccountId(v.account_id) || !text(v.domain) || !v.domain || v.domain.length > 253 || !text(v.status) || !lastStatuses.includes(v.status)) return undefined;
  if (!(v.status === "never" ? v.finished_at === null : date(v.finished_at)) || !optionalText(v.actor, 200) || !optionalText(v.reason) || !optionalText(v.next) || !optionalText(v.technical)) return undefined;
  if (!text(v.actor) || !text(v.reason) || !text(v.next) || !text(v.technical) || (v.status === "failed" && !v.reason)) return undefined;
  // state, nightly, waits_first_nightly and created_at, when sent, in the
  // Websites list's form; a server older than them sends none (see
  // WebsiteLastBackup).
  if ((v.state !== undefined && !accountState(v.state)) || (v.nightly !== undefined && !bool(v.nightly)) || !optionalBool(v.waits_first_nightly) || (v.created_at !== undefined && !date(v.created_at))) return undefined;
  return {
    account_id: v.account_id, domain: v.domain, ...(v.state === undefined ? {} : { state: v.state as string }), ...(v.nightly === undefined ? {} : { nightly: v.nightly as boolean }),
    ...(v.waits_first_nightly === undefined ? {} : { waits_first_nightly: v.waits_first_nightly as boolean }),
    ...(v.created_at === undefined ? {} : { created_at: v.created_at as string }),
    status: v.status as LastBackupStatus, finished_at: v.status === "never" ? null : v.finished_at as string, actor: v.actor, reason: v.reason, next: v.next, technical: v.technical,
  };
}

// The websites' last backups, when the server sends them: undefined for an
// older server, which has none; null for an answer not in the agreed form.
function parseLastBackups(v: ObjectValue): Pick<BackupStorage, "websites" | "websites_error" | "websites_error_technical"> | null {
  if (v.websites === undefined) return {};
  if (!Array.isArray(v.websites) || v.websites.length > 5000 || !optionalText(v.websites_error) || !optionalText(v.websites_error_technical)) return null;
  const websites = (v.websites as unknown[]).map(parseLastBackup);
  if (websites.some((w) => w === undefined)) return null;
  const error = text(v.websites_error) ? v.websites_error : "";
  return { websites: websites as WebsiteLastBackup[], websites_error: error, ...(error && text(v.websites_error_technical) && v.websites_error_technical ? { websites_error_technical: v.websites_error_technical } : {}) };
}

export function parseBackupStorage(v: unknown): BackupStorage | undefined {
  if (!object(v) || !bool(v.ready) || !text(v.public_key) || !bool(v.configured) || !text(v.nightly_at) || !text(v.timezone)) return undefined;
  const target = parseTarget(v.target);
  const drill = parseDrill(v.last_drill);
  const prune = parsePrune(v.last_prune);
  const websites = parseLastBackups(v);
  const lastNightly = parseLastNightly(v);
  const copies = parseServerCopies(v);
  const lock = parseLock(v.lock);
  if (target === undefined || drill === undefined || prune === undefined || websites === null || copies === null || lastNightly === undefined || lock === undefined || !bool(v.password_saved)) return undefined;
  return { ready: v.ready, public_key: v.public_key, configured: v.configured, target, ...(lock ? { lock } : {}), password_saved: v.password_saved, nightly_at: v.nightly_at, timezone: v.timezone, ...lastNightly, last_drill: drill, last_prune: prune, ...websites, ...copies };
}

// The password shown again: exactly the field, 43 base64url characters.
export function parseShownPassword(v: unknown): string | undefined {
  if (!object(v) || !text(v.password) || !/^[A-Za-z0-9_-]{43}$/.test(v.password)) return undefined;
  return v.password;
}

export function parseBackupStorageSaved(v: unknown): BackupStorageSaved | undefined {
  const storage = parseBackupStorage(v);
  if (!storage || !object(v) || !bool(v.initialized) || !optionalText(v.password, 200)) return undefined;
  return { ...storage, initialized: v.initialized, ...(text(v.password) && v.password ? { password: v.password } : {}) };
}

function parseRunning(v: unknown): RunningJob | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !text(v.kind) || !kinds.includes(v.kind) || !date(v.started_at) || !text(v.actor)) return undefined;
  return { kind: v.kind as JobKind, started_at: v.started_at, actor: v.actor };
}

function parseResult(v: unknown): JobResult | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !text(v.kind) || !kinds.includes(v.kind) || (v.status !== "succeeded" && v.status !== "failed") || !date(v.started_at) || !date(v.finished_at) || !text(v.actor) || !text(v.message)) return undefined;
  if (!optionalText(v.snapshot, 64) || (v.what !== undefined && !(text(v.what) && restoredWhats.includes(v.what))) || !optionalText(v.path, 1024) || !optionalText(v.copy_as, 255) || !optionalText(v.step, 32) || !optionalText(v.detail) || !optionalText(v.version, 40) || (v.old !== undefined && !bool(v.old)) || (v.before !== undefined && !validSnapshotId(v.before)) || !optionalBool(v.before_failed) || !optionalBool(v.unchanged)) return undefined;
  return { kind: v.kind as JobKind, status: v.status, started_at: v.started_at, finished_at: v.finished_at, actor: v.actor, snapshot: v.snapshot as string | undefined, what: v.what as RestoredWhat | undefined, ...(text(v.path) && v.path ? { path: v.path } : {}), ...(text(v.copy_as) && v.copy_as ? { copy_as: v.copy_as } : {}), message: v.message, step: v.step as string | undefined, detail: v.detail as string | undefined, ...(text(v.version) && v.version ? { version: v.version } : {}), ...(v.old ? { old: true } : {}), ...(validSnapshotId(v.before) ? { before: v.before } : {}), ...(v.before_failed ? { before_failed: true } : {}), ...(v.unchanged ? { unchanged: true } : {}) };
}

function parseSnapshot(v: unknown): Snapshot | undefined {
  if (!object(v) || !validSnapshotId(v.id) || !date(v.time) || !count(v.bytes) || !count(v.files)) return undefined;
  const dbs = v.databases === null || v.databases === undefined ? [] : v.databases;
  if (!Array.isArray(dbs) || dbs.length > 64 || !dbs.every(dbName)) return undefined;
  return { id: v.id, time: v.time, bytes: v.bytes, files: v.files, databases: [...dbs] as string[] };
}

export function parseSiteBackups(v: unknown): SiteBackups | undefined {
  if (!object(v) || !bool(v.configured) || !bool(v.ready) || !text(v.domain) || !count(v.revision) || !text(v.nightly_at) || !text(v.timezone) || !text(v.snapshots_error) || !optionalText(v.snapshots_error_technical)) return undefined;
  if (!Array.isArray(v.snapshots) || v.snapshots.length > 1000) return undefined;
  const snapshots = (v.snapshots as unknown[]).map(parseSnapshot);
  if (snapshots.some((s) => s === undefined)) return undefined;
  const running = parseRunning(v.running);
  const lastBackup = parseResult(v.last_backup);
  const lastRestore = parseResult(v.last_restore);
  const drill = parseDrill(v.last_drill);
  const lastUpdate = v.last_update === undefined ? undefined : parseResult(v.last_update);
  if (running === undefined || lastBackup === undefined || lastRestore === undefined || drill === undefined || !optionalBool(v.waits_first_nightly) || !optionalBool(v.suspended) || !optionalBool(v.storage_cleans_up)) return undefined;
  if (v.last_update !== undefined && (lastUpdate === undefined || (lastUpdate !== null && lastUpdate.kind !== "update"))) return undefined;
  // The technical part goes with a reason only; an older server sends none.
  const technical = v.snapshots_error && text(v.snapshots_error_technical) ? v.snapshots_error_technical : "";
  return { configured: v.configured, ready: v.ready, domain: v.domain, revision: v.revision, nightly_at: v.nightly_at, timezone: v.timezone, ...(v.waits_first_nightly === undefined ? {} : { waits_first_nightly: v.waits_first_nightly as boolean }), ...(v.storage_cleans_up ? { storage_cleans_up: true } : {}), ...(v.suspended ? { suspended: true } : {}), running, last_backup: lastBackup, last_restore: lastRestore, last_drill: drill, ...(lastUpdate === undefined ? {} : { last_update: lastUpdate }), snapshots: snapshots as Snapshot[], snapshots_error: v.snapshots_error, ...(technical ? { snapshots_error_technical: technical } : {}) };
}

// Why the backups could not be listed, for the Backups page: the server's
// reason (true for both readers; a customer's screen names its host where
// the server hands a step to whoever runs it), the admin's next step, and
// what goes under Technical details. Technical details hold the admin's own
// step when the server sent it, so the admin's step points there; a
// customer's step, who to ask, is the screen's (lib/your-host.ts).
export function listFailure(data: Pick<SiteBackups, "snapshots_error" | "snapshots_error_technical">): { why: string; adminNext: string; technical: string } {
  const technical = data.snapshots_error_technical ?? "";
  return {
    why: data.snapshots_error, technical,
    adminNext: technical ? "Open Technical details to see what to check, then try again." : "Check that the backup storage answers, then try again.",
  };
}

// A failed backup or restore on a website's Backups page, the same way: the
// server's reason in plain words for both readers (a customer's screen names
// its host where the server hands a step to whoever runs it), the next step
// for each reader, and Technical details: the step, the admin's step and the
// server's own words, then the backup's id. host is the screen's words for
// the customer's host (hostLabel in lib/your-host.ts). A customer cannot
// back up by itself, and so cannot put right the backup that a WordPress
// update makes first, but can restore again, and go back to the backup made
// just before its own restore. Even a failed scheduled job says nothing
// about whether another backup will run. A restore that only could not set the
// database password (step config) is not to be repeated, and an old
// website's backup is restored again from Server, Backups.
export function jobFailure(result: Pick<JobResult, "kind" | "message" | "step" | "detail" | "snapshot" | "what" | "copy_as" | "old" | "before" | "before_failed">, host = "your host", canFiles = true): { why: string; adminNext: string; customerNext: string; technical: string } {
  const technical = resultTechnical(result);
  if (result.kind === "restore" && result.step === "config") return {
    why: result.message, technical,
    adminNext: "On the Databases page, change the password of the database user named in the website's wp-config.php to the one in that file.",
    customerNext: `Ask ${host} to set the website's database password. The files and databases are back.`,
  };
  // What is in the way where a file goes back: the server's words end with
  // what to do about it, which is the same for both readers.
  const place = result.step === "place" ? /^(.*?, so nothing was restored\.) (.+)$/s.exec(result.message) : null;
  if (place) return { why: place[1], adminNext: place[2], customerNext: place[2], technical };
  // What the chosen backup does not have, in the server's words, with what
  // to do about it when they say.
  const lacks = result.kind === "restore" && result.step === "snapshot" ? /^(That .*?, so the website was not changed\.)(?: (.+))?$/s.exec(result.message) : null;
  if (lacks) {
    const next = lacks[2] ?? "Choose another backup, then restore again.";
    return { why: lacks[1], adminNext: next, customerNext: next, technical };
  }
  // One file or folder that stopped on its way into the website: the
  // server says what is there now, and whether it needs room or the right
  // to write there.
  if (result.kind === "restore" && result.what === "item" && result.step === "copy" && !result.before_failed) {
    const before = !result.copy_as && result.before ? " To get back what was there, browse the backup made just before this restore." : "";
    const rights = /access rights/.test(result.message);
    return {
      why: result.message, technical,
      adminNext: `Open Technical details to see what stopped it. ${rights ? "Change the access rights under Files" : "Delete files the website does not need or raise its disk limit"}, then restore it again.${before}`,
      customerNext: `${canFiles ? `${rights ? "Change the access rights under Files" : "Delete files the website does not need"}, then restore it again. If it fails again, ask ${host} for help.` : `Ask ${host} to ${rights ? "change the access rights there" : "make room for it"}, then restore it again.`}${before}`,
    };
  }
  const again = result.kind === "restore" ? result.old ? "restore the backup again from Server, Backups, Find old websites" : "restore the backup again" : result.kind === "update" ? "check for updates again" : "back up again";
  return {
    why: result.message, technical,
    adminNext: technical ? `Open Technical details to see what to check, then ${again}.` : `${again[0].toUpperCase()}${again.slice(1)}. If it fails again, check the Sifruno service log.`,
    customerNext: result.kind === "restore" ? customerRestoreNext(result, host) : `Ask ${host} to check the failure${result.kind === "update" ? ", then check for updates again" : " and run another backup"}.`,
  };
}

// An old website's backup is not in the customer's list to restore again.
function customerRestoreNext(result: Pick<JobResult, "old" | "before">, host: string): string {
  if (result.old) return `Ask ${host} for help.`;
  const again = `Restore the backup again. If it fails again, ask ${host} for help.`;
  return result.before ? `${again} To put the website back as it was, restore the backup made just before this restore.` : again;
}

export function parseStarted(v: unknown): RunningJob | undefined {
  if (!object(v)) return undefined;
  return parseRunning(v.running) ?? undefined;
}

function parseOldWebsite(v: unknown): OldWebsite | undefined {
  if (!object(v) || !validAccountId(v.account_id) || !text(v.username) || !/^[a-z][a-z0-9_]{2,31}$/.test(v.username) || !optionalText(v.domain, 253) || !Array.isArray(v.snapshots) || v.snapshots.length > 1000) return undefined;
  const snapshots = (v.snapshots as unknown[]).map(parseSnapshot);
  if (snapshots.length === 0 || snapshots.some((s) => s === undefined)) return undefined;
  return { account_id: v.account_id, username: v.username, ...(text(v.domain) && v.domain ? { domain: v.domain } : {}), snapshots: snapshots as Snapshot[] };
}

function parseOldTarget(v: unknown): OldWebsiteTarget | undefined {
  if (!object(v) || !validAccountId(v.account_id) || !text(v.domain) || !v.domain || v.domain.length > 253 || !text(v.username) || !count(v.revision)) return undefined;
  return { account_id: v.account_id, domain: v.domain, username: v.username, revision: v.revision };
}

export function parseOldWebsites(v: unknown): OldWebsites | undefined {
  if (!object(v) || !Array.isArray(v.old_websites) || !Array.isArray(v.websites) || v.old_websites.length > 20000 || v.websites.length > 5000) return undefined;
  const old = (v.old_websites as unknown[]).map(parseOldWebsite), websites = (v.websites as unknown[]).map(parseOldTarget);
  if (old.some((w) => w === undefined) || websites.some((w) => w === undefined)) return undefined;
  return { old_websites: old as OldWebsite[], websites: websites as OldWebsiteTarget[] };
}

// ---- Errors -----------------------------------------------------------------

export type Operation = "storage" | "saveStorage" | "openStorage" | "checkLock" | "copyServer" | "oldWebsites" | "restoreOld" | "showPassword" | "confirmPassword" | "list" | "backup" | "drill" | "restore" | "files" | "restoreFile" | "update" | "live" | "putLive" | "putBack" | "keepAsItIs" | "exportStatus" | "export";

export const whatFailed: Record<Operation, string> = {
  storage: "The backup storage settings could not be loaded.",
  saveStorage: "The backup storage was not saved.",
  openStorage: "The old backups were not opened.",
  checkLock: "The storage was not checked.",
  copyServer: "The copy of the server's settings did not start.",
  oldWebsites: "The old websites could not be listed.",
  restoreOld: "The restore did not start.",
  showPassword: "The backup password could not be shown.",
  confirmPassword: "The backup password was not marked as saved.",
  list: "The backups could not be loaded.",
  backup: "The backup did not start.",
  drill: "The restore test did not start.",
  restore: "The restore did not start.",
  files: "The backup's files could not be listed.",
  restoreFile: "The restore did not start.",
  update: "The WordPress update did not start.",
  live: "How putting a test copy live goes could not be read.",
  putLive: "The test copy was not put live.",
  putBack: "The website was not put back.",
  keepAsItIs: "Nothing was written down about the website.",
  exportStatus: "The cPanel backup file's state could not be loaded.",
  export: "The cPanel backup file was not started.",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". next is the admin's step and may name the
// server and its services. customerNext is set where it does: the part of
// the step a customer's own login can do. A website's screens then add who
// to ask (problemFrom in websites/state.ts); undefined means next suits
// both.
export class BackupsApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly customerNext: string | undefined;
  readonly technical: string;
  constructor(status: number, what: string, why: string, next: string, technical: string, customerNext?: string) {
    super(what);
    this.name = "BackupsApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext;
  }
}

function serverText(v: unknown, limit = 800): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

function serverTechnical(problem: ObjectValue): string {
  if (!Array.isArray(problem.errors)) return "";
  return (problem.errors as unknown[]).slice(0, 4).map((item) => object(item) ? serverText(item.message) : "").filter(Boolean).join("; ");
}

// The server's detail already says why and what next; the panel adds a
// next step only where the server gave none. internal: a name the words
// leave out, for "Technical details".
function explain(operation: Operation, status: number, detail: string): { why: string; next: string; customerNext?: string; internal?: string } {
  const read = operation === "storage" || operation === "list" || operation === "files" || operation === "oldWebsites" || operation === "exportStatus" || operation === "live";
  // Each of these refusals says what to do about it.
  if ((operation === "putLive" || operation === "putBack" || operation === "keepAsItIs") && detail && status >= 403 && status <= 422) return { why: detail, next: "" };
  if (operation === "update" && detail && ([403, 409, 422, 429].includes(status) || /\bwhoever runs this server\b/i.test(detail))) return { why: detail, next: "" };
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404:
      if (operation === "restoreOld") return { why: detail || "The backup or the website was not found.", next: "Close this, find the old websites again, then choose the backup there." };
      if (operation === "files") return { why: detail || "The folder or the backup was not found.", next: "Go back to the home folder, or close this and choose another backup." };
      return { why: detail || "The website or backup was not found.", next: "Go back to Websites and open the website again." };
    case 409:
      // Busy, suspended or changed since: the detail says which.
      if (operation === "restore" || operation === "restoreFile") return { why: detail || "Something else is running for this website, or it changed after the page loaded.", next: "Reload the page to see how the website is now, then try again." };
      if (operation === "checkLock") return { why: detail || "The storage is being checked already, or it was changed.", next: "Reload the page in a minute." };
      if (operation === "showPassword") return { why: detail || "The backup password was already marked as saved.", next: "Use the copy you saved, and reload the page." };
      return { why: detail || "Something else is running for this website.", next: "Wait for it to finish, reload the page, then try again." };
    case 422:
      if (operation === "restoreOld" || operation === "saveStorage" || operation === "openStorage" || operation === "oldWebsites") return { why: detail || "The server did not accept one of the values.", next: "Put right what the message names, then try again." };
      return { why: detail || "The server did not accept one of the values.", next: "Fix the value the message names, then try again." };
    case 429:
      // Other listings had the server's places: they last seconds.
      if (operation === "files") return { why: detail || "The server is busy reading other backups.", next: "Wait a few seconds, then try again." };
      return { why: detail || "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return {
      why: detail || "A part of the server that this needs is not available right now.", ...(detail ? {} : { internal: "no detail from the server; HTTP 503 here usually means the account service is not running" }),
      next: read ? "Reload the page in a minute." : "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", customerNext: read ? "Reload the page in a minute." : "Try again in a minute.",
    };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log.", customerNext: "Try again." };
  }
}

const unexpected = (operation: Operation, where: string) =>
  new BackupsApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the backups contract`, "Reload the page.");

const notSent = (operation: Operation, why: string, technical: string) =>
  new BackupsApiError(422, whatFailed[operation], why, "Fix the marked field, then try again.", `not sent: ${technical}`);

const notAWebsite = (operation: Operation) =>
  new BackupsApiError(404, whatFailed[operation], "This address does not point to a website.", "Go back to Websites and choose the website there.", "the account id is not 32 lowercase hex characters; nothing was sent");

// ---- Requests ---------------------------------------------------------------

interface RequestOptions { method?: "GET" | "POST"; body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal }

async function request(operation: Operation, url: string, options: RequestOptions): Promise<unknown> {
  const method = options.method ?? "GET";
  const where = `${method} ${url}`;
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, options.timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: {
          Accept: "application/json",
          ...(method === "POST" ? { "Content-Type": "application/json" } : {}),
          ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}),
        },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const seconds = Math.round(options.timeoutMs / 1000);
      if (timedOut) {
        const written = method === "POST";
        const own = written ? "Reload the page to see whether it was made before you try again." : "Try again.";
        throw new BackupsApiError(0, written ? "The panel could not confirm the change." : whatFailed[operation], `The server did not answer within ${seconds} seconds.`, written ? own : "Try again. If it keeps happening, check the server's load.", `${where}: no answer within ${seconds} s`, own);
      }
      const cancelled = Boolean(options.signal?.aborted);
      throw new BackupsApiError(0, whatFailed[operation], cancelled ? "The request was cancelled." : "The panel could not reach its server.", "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}`, "Check that this computer is online, then try again.");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const title = serverText(problem.title, 100);
      const technical = serverTechnical(problem);
      const { why, next, customerNext, internal } = explain(operation, response.status, serverText(problem.detail));
      throw new BackupsApiError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${title ? ` (${title})` : ""}${technical ? `: ${technical}` : ""}${internal ? `; ${internal}` : ""}`, customerNext);
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

async function csrfToken(operation: Operation, signal?: AbortSignal): Promise<string> {
  const ended = (technical: string) => new BackupsApiError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", technical);
  let value: unknown;
  try {
    value = await request(operation, "/api/v1/session", { timeoutMs: 10000, signal });
  } catch (error) {
    if (error instanceof BackupsApiError && error.status === 401) throw ended("GET /api/v1/session returned HTTP 401");
    throw error;
  }
  if (!validSession(value)) throw unexpected(operation, "GET /api/v1/session");
  if (!value.authenticated) throw ended("GET /api/v1/session: not signed in");
  return value.csrf_token;
}

const storageURL = "/api/v1/websites/backup-storage";
const siteURL = (accountId: string) => `/api/v1/websites/sites/${accountId}/backups`;

export async function getBackupStorage(options: { signal?: AbortSignal } = {}): Promise<BackupStorage> {
  const value = parseBackupStorage(await request("storage", storageURL, { timeoutMs: 30000, signal: options.signal }));
  if (!value) throw unexpected("storage", `GET ${storageURL}`);
  return value;
}

// The answer to a save carries the repository password until the admin
// confirms it is saved; it is handed to the caller and kept nowhere here.
export async function saveBackupStorage(form: TargetForm, options: { signal?: AbortSignal } = {}): Promise<BackupStorageSaved> {
  const checked = targetBody(form);
  if ("problem" in checked) throw notSent("saveStorage", checked.problem, `the ${checked.field} field failed the panel's checks`);
  const csrf = await csrfToken("saveStorage", options.signal);
  const value = parseBackupStorageSaved(await request("saveStorage", storageURL, { method: "POST", body: checked.body, csrf, timeoutMs: saveTimeoutMs, signal: options.signal }));
  if (!value) throw unexpected("saveStorage", `POST ${storageURL}`);
  return value;
}

// Opens storage that already holds backups, with the password saved when
// they were set up. The answer never carries the password, and nothing here
// keeps it. replace is needed when this server has storage of its own.
export async function openBackupStorage(form: TargetForm, password: string, replace: boolean, options: { signal?: AbortSignal } = {}): Promise<BackupStorage> {
  const url = `${storageURL}/open`;
  const checked = targetBody(form);
  if ("problem" in checked) throw notSent("openStorage", checked.problem, `the ${checked.field} field failed the panel's checks`);
  const secret = password.trim(), problem = checkBackupPassword(secret);
  if (problem) throw notSent("openStorage", problem, "the password failed the panel's checks");
  const csrf = await csrfToken("openStorage", options.signal);
  const value = parseBackupStorage(await request("openStorage", url, { method: "POST", body: { ...checked.body, password: secret, replace }, csrf, timeoutMs: saveTimeoutMs, signal: options.signal }));
  if (!value) throw unexpected("openStorage", `POST ${url}`);
  return value;
}

// Has the server ask the storage again whether it refuses to delete. A
// storage that did not answer is an answer too: its lock is then unknown.
export async function checkStorageLock(options: { signal?: AbortSignal } = {}): Promise<BackupStorage> {
  const url = `${storageURL}/lock-check`;
  const csrf = await csrfToken("checkLock", options.signal);
  const value = parseBackupStorage(await request("checkLock", url, { method: "POST", body: {}, csrf, timeoutMs: saveTimeoutMs, signal: options.signal }));
  if (!value?.lock) throw unexpected("checkLock", `POST ${url}`);
  return value;
}

// Starts a copy of the server's own settings. Answers the page's settings,
// with the copy running.
export async function startServerCopy(options: { signal?: AbortSignal } = {}): Promise<BackupStorage> {
  const url = `${storageURL}/server-copy`;
  const csrf = await csrfToken("copyServer", options.signal);
  const value = parseBackupStorage(await request("copyServer", url, { method: "POST", body: {}, csrf, timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!value) throw unexpected("copyServer", `POST ${url}`);
  return value;
}

export async function getOldWebsites(options: { signal?: AbortSignal } = {}): Promise<OldWebsites> {
  const url = `${storageURL}/old-websites`;
  const value = parseOldWebsites(await request("oldWebsites", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!value) throw unexpected("oldWebsites", `GET ${url}`);
  return value;
}

export async function startOldRestore(old: OldWebsite, snapshot: Snapshot, target: OldWebsiteTarget | undefined, typed: string, options: { signal?: AbortSignal } = {}): Promise<RunningJob> {
  const checked = oldRestoreBody(old, snapshot, target, typed);
  if ("problem" in checked) throw notSent("restoreOld", checked.problem, "the restore form failed the panel's checks");
  return start("restoreOld", `${storageURL}/old-websites/restore`, checked.body, options.signal);
}

// The password again, until the admin confirms it is saved. A POST, so the
// server checks the session's CSRF token; the answer is kept nowhere here.
export async function showBackupPassword(options: { signal?: AbortSignal } = {}): Promise<string> {
  const url = `${storageURL}/password`;
  const csrf = await csrfToken("showPassword", options.signal);
  const value = parseShownPassword(await request("showPassword", url, { method: "POST", body: {}, csrf, timeoutMs: 30000, signal: options.signal }));
  if (!value) throw unexpected("showPassword", `POST ${url}`);
  return value;
}

// Records that the admin saved the password; the server then never shows
// it again. Answers the page's settings.
export async function confirmBackupPasswordSaved(options: { signal?: AbortSignal } = {}): Promise<BackupStorage> {
  const url = `${storageURL}/password-saved`;
  const csrf = await csrfToken("confirmPassword", options.signal);
  const value = parseBackupStorage(await request("confirmPassword", url, { method: "POST", body: {}, csrf, timeoutMs: 30000, signal: options.signal }));
  if (!value) throw unexpected("confirmPassword", `POST ${url}`);
  return value;
}

export async function getSiteBackups(accountId: string, options: { signal?: AbortSignal } = {}): Promise<SiteBackups> {
  if (!validAccountId(accountId)) throw notAWebsite("list");
  const url = siteURL(accountId);
  const value = parseSiteBackups(await request("list", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!value) throw unexpected("list", `GET ${url}`);
  return value;
}

async function start(operation: Operation, url: string, body: object, signal?: AbortSignal): Promise<RunningJob> {
  const csrf = await csrfToken(operation, signal);
  const running = parseStarted(await request(operation, url, { method: "POST", body, csrf, timeoutMs: readTimeoutMs, signal }));
  if (!running) throw unexpected(operation, `POST ${url}`);
  return running;
}

// One folder of one backup, as the server lists it: links and the like are
// there to see, and only files and folders can be restored by themselves.
export type BackupFileType = "file" | "folder" | "link" | "other";
export interface BackupFile { name: string; type: BackupFileType; size: number; modified: string }
export interface BackupFiles { path: string; entries: BackupFile[]; skipped: number; truncated: boolean }
const backupFileTypes: readonly string[] = ["file", "folder", "link", "other"];

function parseBackupFile(v: unknown): BackupFile | undefined {
  if (!object(v) || !text(v.name) || !v.name || v.name.length > 255 || v.name.includes("/") || v.name === "." || v.name === ".." || !text(v.type) || !backupFileTypes.includes(v.type) || !count(v.size) || !text(v.modified)) return undefined;
  return { name: v.name, type: v.type as BackupFileType, size: v.size, modified: v.modified };
}

export function parseBackupFiles(v: unknown, path: string): BackupFiles | undefined {
  if (!object(v) || v.path !== path || !count(v.skipped) || !bool(v.truncated)) return undefined;
  const list = v.entries === null ? [] : v.entries;
  if (!Array.isArray(list) || list.length > 5000) return undefined;
  const entries = (list as unknown[]).map(parseBackupFile);
  if (entries.some((e) => e === undefined)) return undefined;
  return { path, entries: entries as BackupFile[], skipped: v.skipped, truncated: v.truncated };
}

export async function getBackupFiles(accountId: string, snapshotId: string, path: string, options: { signal?: AbortSignal } = {}): Promise<BackupFiles> {
  if (!validAccountId(accountId)) throw notAWebsite("files");
  if (!validSnapshotId(snapshotId)) throw notSent("files", "This is not a backup's id.", "the backup id is not 64 lowercase hex characters");
  const url = `${siteURL(accountId)}/files?${new URLSearchParams({ snapshot: snapshotId, path })}`;
  const value = parseBackupFiles(await request("files", url, { timeoutMs: readTimeoutMs, signal: options.signal }), path);
  if (!value) throw unexpected("files", `GET ${url}`);
  return value;
}

// copyAs is the copy's name, or "" to put the file or folder back where it was.
export async function startRestoreFile(accountId: string, site: Pick<SiteBackups, "revision">, snapshotId: string, path: string, copyAs: string, options: { signal?: AbortSignal } = {}): Promise<RunningJob> {
  if (!validAccountId(accountId)) throw notAWebsite("restoreFile");
  return start("restoreFile", `${siteURL(accountId)}/restore-file`, { snapshot: snapshotId, path, copy_as: copyAs, expected_revision: site.revision }, options.signal);
}

export async function startBackup(accountId: string, options: { signal?: AbortSignal } = {}): Promise<RunningJob> {
  if (!validAccountId(accountId)) throw notAWebsite("backup");
  return start("backup", siteURL(accountId), {}, options.signal);
}

export async function startDrill(accountId: string, options: { signal?: AbortSignal } = {}): Promise<RunningJob> {
  if (!validAccountId(accountId)) throw notAWebsite("drill");
  return start("drill", `${siteURL(accountId)}/drill`, {}, options.signal);
}

// What a WordPress update changes, by the names the update check listed.
export interface WordPressParts { core: boolean; plugins: string[]; themes: string[] }
const wordPressName = (v: string) => /^[a-z0-9][a-z0-9._-]{0,99}$/.test(v);

// Starts a WordPress update: the server backs the website up, updates the
// parts named, then asks for the home page again. revision is the
// website's, as the page loaded it.
export async function startWordPressUpdate(accountId: string, revision: number, parts: WordPressParts, options: { signal?: AbortSignal } = {}): Promise<RunningJob> {
  if (!validAccountId(accountId)) throw notAWebsite("update");
  const names = [...parts.plugins, ...parts.themes];
  if (!parts.core && names.length === 0) throw notSent("update", "There is nothing to update.", "no part was chosen");
  if (names.length > 100 || !names.every(wordPressName)) throw notSent("update", "A plugin or theme name is not one the update check listed.", "a name failed the panel's checks, or more than 100 were named");
  const body = { expected_revision: revision, ...(parts.core ? { core: true } : {}), ...(parts.plugins.length ? { plugins: parts.plugins } : {}), ...(parts.themes.length ? { themes: parts.themes } : {}) };
  return start("update", `/api/v1/websites/sites/${accountId}/wordpress-updates`, body, options.signal);
}

export async function startRestore(accountId: string, site: Pick<SiteBackups, "domain" | "revision">, snapshot: Snapshot, what: RestoreWhat, typed: string, options: { backupFirst?: boolean; signal?: AbortSignal } = {}): Promise<RunningJob> {
  if (!validAccountId(accountId)) throw notAWebsite("restore");
  if (!validSnapshotId(snapshot.id)) throw notSent("restore", "That backup is not one the panel listed.", "the backup id is not 64 lowercase hex characters");
  const checked = restoreBody(site, snapshot, what, typed, options.backupFirst);
  if ("problem" in checked) throw notSent("restore", checked.problem, "the restore form failed the panel's checks");
  return start("restore", `${siteURL(accountId)}/restore`, checked.body, options.signal);
}

// ---- Putting a test copy live ----------------------------------------------
// The server backs the live website up, fills it from the copy, and puts it
// back from that backup when a step fails (internal/sitebackups/put_live.go).
// The address names the live website. What the pages say of it is put-live.ts.

export type LiveWhat = "both" | "files";
export type LivePhase = "checking" | "backup" | "filling" | "restoring";
// How the live website is now: the copy is live, nothing was changed, it is
// as it was again, or it could not be put back yet and is closed to visitors, or
// may be. live with status failed: visitors see the copy or a part of it, and the
// message says what is wrong with it. put_back: startPutBack puts it back.
// no_way_back: it is not whole either, and nothing here can put it back.
export type LiveWebsite = "live" | "unchanged" | "restored" | "closed";
// The copy is "" for a reader who does not have it.
export interface LiveJob { phase: LivePhase; started_at: string; copy_account_id: string; copy_domain: string; what: LiveWhat; snapshot?: string }
// What is not back yet; none: nothing was replaced, and it only has to be opened.
export type PutBackWhat = "both" | "files" | "database" | "none";
export interface LiveResult {
  status: "succeeded" | "failed"; website: LiveWebsite; started_at: string; finished_at: string; copy_account_id: string; copy_domain: string; what: LiveWhat;
  snapshot?: string; version?: string; message: string; next?: string; detail?: string; update_database?: boolean; unread?: boolean; rules?: boolean;
  put_back?: boolean; put_back_what?: PutBackWhat; only_by_hand?: boolean; no_way_back?: boolean;
}
export interface PutLive { configured: boolean; running: LiveJob | null; last: LiveResult | null }

const putBackWhats: readonly string[] = ["both", "files", "database", "none"];
const livePhases: readonly string[] = ["checking", "backup", "filling", "restoring"];
const liveWebsites: readonly string[] = ["live", "unchanged", "restored", "closed"];
const liveOf = (v: ObjectValue) => date(v.started_at) && (v.copy_account_id === "" || validAccountId(v.copy_account_id)) && text(v.copy_domain) && v.copy_domain.length <= 253
  && (v.what === "both" || v.what === "files") && (v.snapshot === undefined || validSnapshotId(v.snapshot));

function parseLiveJob(v: unknown): LiveJob | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !liveOf(v) || !text(v.phase) || !livePhases.includes(v.phase)) return undefined;
  return { phase: v.phase as LivePhase, started_at: v.started_at as string, copy_account_id: v.copy_account_id as string, copy_domain: v.copy_domain as string, what: v.what as LiveWhat, ...(v.snapshot ? { snapshot: v.snapshot as string } : {}) };
}

function parseLiveResult(v: unknown): LiveResult | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !liveOf(v) || (v.status !== "succeeded" && v.status !== "failed") || !text(v.website) || !liveWebsites.includes(v.website) || v.status === "succeeded" && v.website !== "live" || !date(v.finished_at) || !text(v.message) || !v.message) return undefined;
  if (!optionalText(v.version, 40) || !optionalText(v.next) || !optionalText(v.detail) || !optionalBool(v.update_database) || !optionalBool(v.unread) || !optionalBool(v.rules) || !optionalBool(v.put_back) || !optionalBool(v.only_by_hand) || !optionalBool(v.no_way_back) || v.put_back_what !== undefined && !putBackWhats.includes(v.put_back_what as string)) return undefined;
  return {
    status: v.status, website: v.website as LiveWebsite, started_at: v.started_at as string, finished_at: v.finished_at, copy_account_id: v.copy_account_id as string, copy_domain: v.copy_domain as string, what: v.what as LiveWhat,
    ...(v.snapshot ? { snapshot: v.snapshot as string } : {}), ...(v.version ? { version: v.version as string } : {}), message: v.message, ...(v.next ? { next: v.next as string } : {}), ...(v.detail ? { detail: v.detail as string } : {}),
    ...(v.update_database ? { update_database: true } : {}), ...(v.unread ? { unread: true } : {}), ...(v.rules ? { rules: true } : {}), ...(v.put_back ? { put_back: true } : {}),
    ...(v.put_back_what ? { put_back_what: v.put_back_what as PutBackWhat } : {}), ...(v.only_by_hand ? { only_by_hand: true } : {}), ...(v.no_way_back ? { no_way_back: true } : {}),
  };
}

export function parsePutLive(v: unknown): PutLive | undefined {
  if (!object(v) || !bool(v.configured)) return undefined;
  const running = parseLiveJob(v.running), last = parseLiveResult(v.last);
  return running === undefined || last === undefined ? undefined : { configured: v.configured, running, last };
}

const putLiveURL = (liveId: string) => `/api/v1/websites/sites/${liveId}/put-live`;

export async function getPutLive(liveId: string, options: { signal?: AbortSignal } = {}): Promise<PutLive> {
  if (!validAccountId(liveId)) throw notAWebsite("live");
  const value = parsePutLive(await request("live", putLiveURL(liveId), { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!value) throw unexpected("live", `GET ${putLiveURL(liveId)}`);
  return value;
}

// live and copy are the websites as the page loaded them: a change of either
// since then is refused. typed is the live website's domain.
type LiveSite = { account_id: string; domain: string; revision: number };
export async function startPutLive(live: LiveSite, copy: LiveSite, what: LiveWhat, typed: string, options: { signal?: AbortSignal } = {}): Promise<LiveJob> {
  if (!validAccountId(live.account_id) || !validAccountId(copy.account_id)) throw notAWebsite("putLive");
  const mismatch = checkConfirmDomain(live.domain, typed);
  if (mismatch) throw notSent("putLive", mismatch, "the typed domain is not the live website's");
  const url = putLiveURL(live.account_id);
  const csrf = await csrfToken("putLive", options.signal);
  const body = { copy_account_id: copy.account_id, what, confirm_domain: live.domain, expected_revision: live.revision, expected_copy_revision: copy.revision };
  const value = await request("putLive", url, { method: "POST", body, csrf, timeoutMs: readTimeoutMs, signal: options.signal });
  const running = object(value) ? parseLiveJob(value.running) : undefined;
  if (!running) throw unexpected("putLive", `POST ${url}`);
  return running;
}

// live is the website as the page loaded it, and seen how the last result said it
// was: one that opened since then has people on it, so the server refuses.
export async function startPutBack(live: LiveSite, seen: LiveWebsite, typed: string, options: { signal?: AbortSignal } = {}): Promise<LiveJob> {
  const { value, url } = await askPutBack("putBack", live, { expected_website: seen }, typed, options);
  const running = object(value) ? parseLiveJob(value.running) : undefined;
  if (!running) throw unexpected("putBack", `POST ${url}`);
  return running;
}

// Leaves an open website that was not put back as it is now, for good.
export async function keepAsItIs(live: LiveSite, typed: string, options: { signal?: AbortSignal } = {}): Promise<void> {
  const { value, url } = await askPutBack("keepAsItIs", live, { expected_website: "live", keep: true }, typed, options);
  if (!object(value) || value.running !== null) throw unexpected("keepAsItIs", `POST ${url}`);
}

async function askPutBack(operation: "putBack" | "keepAsItIs", live: LiveSite, how: { expected_website: LiveWebsite; keep?: true }, typed: string, options: { signal?: AbortSignal }): Promise<{ value: unknown; url: string }> {
  if (!validAccountId(live.account_id)) throw notAWebsite(operation);
  const mismatch = checkConfirmDomain(live.domain, typed);
  if (mismatch) throw notSent(operation, mismatch, "the typed domain is not the website's");
  const url = `${putLiveURL(live.account_id)}-undo`;
  const csrf = await csrfToken(operation, options.signal);
  const body = { confirm_domain: live.domain, expected_revision: live.revision, ...how };
  return { value: await request(operation, url, { method: "POST", body, csrf, timeoutMs: readTimeoutMs, signal: options.signal }), url };
}

// ---- Download as a cPanel backup ------------------------------------------
// The server writes the website as cpmove-USER.tar.gz; the page shows its
// progress and then a download link. The file goes once: after one complete
// download, or 24 hours after it was made, the server removes it.

export type ExportState = "none" | "running" | "ready" | "failed";
// message is what happened and why, next what to do, both in plain words for
// both readers (an older server sends no next); step and detail are for
// Technical details.
export interface ExportProblem { message: string; next?: string; step?: string; detail?: string }
export interface SiteExport {
  state: ExportState; step: string; bytes: number; name: string; databases: string[];
  certificate: boolean; has_certificate: boolean; started_at?: string; expires_at?: string; problem?: ExportProblem;
}

export const exportPollIntervalMs = 3000;
const exportStates: readonly string[] = ["none", "running", "ready", "failed"];
const exportSteps: readonly string[] = ["", "starting", "databases", "files"];
const exportName = (v: unknown): v is string => text(v) && (v === "" || /^cpmove-[a-z][a-z0-9_]{2,31}\.tar\.gz$/.test(v));

function parseExportProblem(v: unknown): ExportProblem | undefined | null {
  if (v === undefined || v === null) return null;
  if (!object(v) || !text(v.message) || v.message.length > 2000 || !optionalText(v.next) || !optionalText(v.step, 64) || !optionalText(v.detail)) return undefined;
  return { message: v.message, ...(text(v.next) && v.next ? { next: v.next } : {}), ...(text(v.step) && v.step ? { step: v.step } : {}), ...(text(v.detail) && v.detail ? { detail: v.detail } : {}) };
}

// A cPanel backup file that could not be made: the server's reason and its
// next step for that problem, and the step and the server's own words for
// Technical details. Both sentences are for both readers; a customer's
// screen names its host where the server hands a step to whoever runs it
// (serverWordsForCustomer). An older server sends no next step.
export function exportFailure(problem: ExportProblem): { why: string; next: string; technical: string } {
  return {
    why: problem.message,
    next: problem.next || "Make the file again. If it fails again, look at Technical details.",
    technical: [problem.step ? `step: ${problem.step}` : "", problem.detail ?? ""].filter(Boolean).join("\n"),
  };
}

export function parseSiteExport(v: unknown): SiteExport | undefined {
  if (!object(v) || !text(v.state) || !exportStates.includes(v.state) || !text(v.step) || !exportSteps.includes(v.step) || !count(v.bytes) || !exportName(v.name)) return undefined;
  if (!Array.isArray(v.databases) || v.databases.length > 16 || !(v.databases as unknown[]).every(dbName) || !bool(v.certificate) || !bool(v.has_certificate)) return undefined;
  if ((v.started_at !== undefined && !date(v.started_at)) || (v.expires_at !== undefined && !date(v.expires_at))) return undefined;
  const problem = parseExportProblem(v.problem);
  if (problem === undefined || (v.state === "failed") !== (problem !== null) || (v.state === "ready" && (!v.name || v.expires_at === undefined))) return undefined;
  return {
    state: v.state as ExportState, step: v.step, bytes: v.bytes, name: v.name, databases: v.databases as string[], certificate: v.certificate, has_certificate: v.has_certificate,
    ...(text(v.started_at) ? { started_at: v.started_at } : {}), ...(text(v.expires_at) ? { expires_at: v.expires_at } : {}), ...(problem ? { problem } : {}),
  };
}

const exportURL = (accountId: string) => `${siteURL(accountId)}/export`;
export const exportDownloadURL = (accountId: string) => `${exportURL(accountId)}/download`;

export async function getSiteExport(accountId: string, options: { signal?: AbortSignal } = {}): Promise<SiteExport> {
  if (!validAccountId(accountId)) throw notAWebsite("exportStatus");
  const value = parseSiteExport(await request("exportStatus", exportURL(accountId), { timeoutMs: 30000, signal: options.signal }));
  if (!value) throw unexpected("exportStatus", `GET ${exportURL(accountId)}`);
  return value;
}

export async function startExport(accountId: string, includeKey: boolean, options: { signal?: AbortSignal } = {}): Promise<SiteExport> {
  if (!validAccountId(accountId)) throw notAWebsite("export");
  const csrf = await csrfToken("export", options.signal);
  const value = parseSiteExport(await request("export", exportURL(accountId), { method: "POST", body: { include_key: includeKey }, csrf, timeoutMs: 60000, signal: options.signal }));
  if (!value) throw unexpected("export", `POST ${exportURL(accountId)}`);
  return value;
}

// exportProgressLine says what the server is doing and how far it got.
export function exportProgressLine(e: Pick<SiteExport, "step" | "bytes">): string {
  switch (e.step) {
    case "databases": return `Copying the databases: ${formatBytes(e.bytes)} so far.`;
    case "files": return `Packing the files: ${formatBytes(e.bytes)} written so far.`;
    default: return "Starting.";
  }
}

// What the file holds and what it leaves out, as the page says it.
export function exportHolds(e: Pick<SiteExport, "has_certificate">, includeKey: boolean): string[] {
  return [
    "The website's files: its home folder, with public_html.",
    "Its databases, with their users, passwords (as hashes) and rights.",
    "Its cron jobs, its domain and other domains, and its PHP version.",
    e.has_certificate && includeKey ? "Its HTTPS certificate and the certificate's private key." : "No HTTPS certificate: the new host makes a new one.",
  ];
}
export const exportLeaves = [
  "Email accounts and mail: this file holds none. Mailboxes stay where they are now, on this server or with their email provider.",
  // The zone is PowerDNS's (internal/hostaccounts/dns.go), outside the
  // website's backups; its page is DnsZoneSection on Domains and SSL.
  "The DNS zone: no backup holds it yet. If this server hosts it, its records are on the website's Domains and SSL page, under DNS zone; if not, they are with the domain's DNS provider.",
  // The panel helper's own record (internal/hostaccounts/protection.go), with
  // no place in cPanel's format.
  "Its protected folders and blocked addresses from the Protection page. Set them again on the new server.",
  "Its SSH keys, backups and logs on this server.",
];

export function exportExpiryLine(expiresAt: string | undefined, timeZone: string): string {
  return expiresAt ? `It is removed from the server after one complete download, or at ${formatWhen(expiresAt, timeZone)}.` : "It is removed from the server after one complete download.";
}
