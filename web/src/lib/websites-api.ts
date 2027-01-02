import type { Gate } from "./migration-record";
import { validSession } from "./sites-api";

// Client for Websites: the WordPress and PHP sites the New website wizard
// made. The
// server joins the account broker (domain, state, certificate, PHP version)
// with the wizard's jobs (WordPress version, links, creation time). The site
// page's changes are here too: PHP version, suspend or resume (or suspend
// again), using the account's current public_html, and delete.

export interface WebsiteHttps {
  on: boolean;
  // RFC 3339, or empty when there is no certificate.
  not_after: string;
  // "copied": the certificate in force was copied from the old server when
  // the website moved here. "own": the website's own certificate, installed
  // on its Domains and SSL page; the panel neither renews nor replaces it
  // (own says more, lib/own-certificate.ts).
  source?: "copied" | "own";
  own?: WebsiteOwnCertificate;
  // No certificate: https answers with a temporary one browsers warn about.
  temporary?: true;
}
// A website's own certificate, while it is the one in force
// (internal/api/own_certificate.go).
export interface WebsiteOwnCertificate {
  // The domains it names, sorted.
  names: string[];
  // The authority that issued it, as the certificate names it.
  issuer: string;
  // Browsers trust its authority. False for the owner's own authority.
  trusted: boolean;
  installed_at: string;
  // The owner asked to go back to a free certificate; this one stays in
  // force until the panel has installed it.
  free_asked: boolean;
  // The website's domains it does not name: served over http.
  not_named: string[];
}

// What all of the hosting account's processes may use together. The plan
// sets them; the site page only shows them.
export interface WebsiteLimits {
  processes: number;
  memory_mib: number;
  // 100 is one CPU.
  cpu_percent: number;
  // What the account may read from a disk each second, in MiB and in
  // operations, and as much again it may write. A server that does not
  // limit them leaves both out, and refuses a change that names them.
  io_mib_per_second?: number;
  iops?: number;
}
// The app of an "app" website; version is the one installed, and the app
// updates itself since.
export interface WebsiteApp { id: string; name: string; version: string }
// A customer's answer has the name and what the plan leaves out. tools_off:
// the tools the website's customers cannot use (planTools in plans-api.ts);
// left out when they can use all.
export interface WebsitePlan { id?: string; name: string; standing?: "same" | "earlier" | "own"; tools_off?: readonly string[]; max_mailboxes?: number; max_databases?: number; max_domains?: number; traffic_gib?: number }
// The admin's own note of a website; website-note.ts has its rules and words.
export interface WebsiteNote {
  text: string;
  changed_at: string;
  // Left out when it was written with the server's access key.
  changed_by?: string;
  // A change names the revision the admin saw.
  revision: number;
}
// account_id and domain are empty when the reader may not see the website.
// deleted: it is no longer on this server, and domain is the one it had.
export interface WebsiteCopyOf { account_id: string; domain: string; deleted: boolean }
export interface WebsiteCopy { account_id: string; domain: string }
export interface Website {
  account_id: string;
  username: string;
  domain: string;
  // What the wizard made. A PHP site has no WordPress: its
  // wordpress_version and admin_url are empty. An "app" website runs the
  // app named in app.
  kind: "wordpress" | "php" | "app";
  app?: WebsiteApp;
  // "active", "suspended", "recovery_required" or "partly_deleted" (a delete
  // removed the hosting account but not yet the database) today; any other
  // word is shown as unknown.
  state: string;
  https: WebsiteHttps;
  // Always use HTTPS: on unless the site's owner turned it off. Left out by
  // a server from before the switch.
  always_https?: boolean;
  // Empty when the account service reports none.
  php_version: string;
  wordpress_version: string;
  url: string;
  admin_url: string;
  created_at: string;
  // The hosting account's revision. A change sends it back, so the server
  // can refuse a change made from a page that is out of date.
  revision: number;
  // The hosting account itself renamed, replaced or removed public_html, or
  // changed the permissions of its home or public_html. It concerns this
  // site only.
  site_folder_changed: boolean;
  // Whether this server gets and renews websites' certificates by itself:
  // false when it was installed without --acme-email. The server's, the
  // same for every website; left out by a server from before it, whose
  // aliases tell it instead (certificatesOffFor in dns-help.ts).
  certificates_set_up?: boolean;
  // Left out when the server reports none (a partly deleted site).
  limits?: WebsiteLimits;
  // The website this one is a test copy of, and its own test copies (words in
  // test-copy.ts). Left out when it is none and has none.
  copy_of?: WebsiteCopyOf;
  copies?: WebsiteCopy[];
  // The plan the website is on; left out when it is on none ("Custom").
  plan?: WebsitePlan;
  // The server could not read its plans, and the website may be on one.
  plan_unknown?: true;
  // In the list only, and only when the account service answered in time.
  usage?: WebsiteUsage;
  // In the list only: at its CPU or memory limit within the last hour.
  at_limit?: { cpu: boolean; memory: boolean; server_memory: boolean };
  // The site's other domains, which serve the same site, and how many
  // redirects it has; empty and 0 from a server before domains.
  aliases: WebsiteAliasSummary[];
  redirect_count: number;
  // Why and since when the website is suspended, while it is and the panel
  // kept it. Left out otherwise, and by a server from before reasons.
  suspension?: WebsiteSuspension;
  // The admin's own note of the website (website-note.ts). Only an admin's
  // own session gets one; a customer, and an admin viewing as one, never does.
  note?: WebsiteNote;
  // The server could not read its notes, and the website may have one.
  note_unknown?: true;
  // The website's last backup as the panel recorded it, in the words its
  // Backups page gives. In the list only; left out when no backup of it has
  // ended, for a partly deleted website, and by a server from before it.
  // It says nothing of the backups kept in the backup storage.
  last_backup?: WebsiteBackupResult;
  // Whether the website waits for its first nightly backup, as the server
  // decides it (WaitsFirstNightly in internal/sitebackups/manager.go;
  // awaitsFirstNightly in site-page.ts reads it). In the list only; left
  // out for a partly deleted website, when the panel runs without backups,
  // and by a server from before it.
  waits_first_nightly?: boolean;
  // The move that brought the website here, read from the move's own
  // record, however long ago it was. In an admin's list only: left out for
  // a customer and an admin viewing as one, for a website made with New
  // website, for a partly deleted website, and by a server from before it.
  move?: WebsiteMove;
}
// Where a website's move is, in the Move page's words (move-history.ts
// MoveState): comparing the copy with the old website; finishing, copied
// with its last step running; copied, waiting for the admin; or marked
// ready for Cutover. gate is the move's Cutover gate.
export type WebsiteMoveState = "comparing" | "finishing" | "copied" | "ready";
export interface WebsiteMove { job_id: string; state: WebsiteMoveState; gate: Gate }
// A finished backup (restore or drill) as the panel recorded it. A failed
// one's message says what happened and why in plain words for both readers;
// step and detail are for Technical details. The same shape as a website's
// backups read gives (JobResult in site-backups-api.ts).
export interface WebsiteBackupResult {
  kind: "backup" | "restore" | "drill"; status: "succeeded" | "failed"; started_at: string; finished_at: string; actor: string;
  snapshot?: string; what?: "files" | "database" | "both"; message: string; step?: string; detail?: string;
}
// The reason is the admin's own words for the customer (at most 200
// letters, one line; empty when none was given). suspended_by is there for
// an admin's own session only.
export interface WebsiteSuspension { reason: string; suspended_at: string; suspended_by?: string }
// Disk use against the quota, and the response bytes the site served this
// month by its access log. traffic_complete is false while older log lines
// are still being counted, so the number can still grow.
export interface WebsiteUsage {
  disk_used_bytes: number;
  // 0 when no quota is set.
  disk_limit_bytes: number;
  // YYYY-MM on the server's clock.
  traffic_month: string;
  traffic_bytes: number;
  traffic_complete: boolean;
}
const count = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
export function parseWebsiteUsage(v: unknown): WebsiteUsage | undefined {
  if (typeof v !== "object" || v === null || Array.isArray(v)) return undefined;
  const u = v as Record<string, unknown>;
  if (!count(u.disk_used_bytes) || !count(u.disk_limit_bytes) || !count(u.traffic_bytes) || typeof u.traffic_complete !== "boolean") return undefined;
  if (typeof u.traffic_month !== "string" || !/^\d{4}-(0[1-9]|1[0-2])$/.test(u.traffic_month)) return undefined;
  return { disk_used_bytes: u.disk_used_bytes, disk_limit_bytes: u.disk_limit_bytes, traffic_month: u.traffic_month, traffic_bytes: u.traffic_bytes, traffic_complete: u.traffic_complete };
}
// One of the site's other domains and what its HTTPS is: "on" (the
// certificate covers it), "waiting_for_dns", "pending" or "off".
export interface WebsiteAliasSummary { name: string; https: string }
// What a site's .htaccess files give it. The web server does not read access
// rules from .htaccess, so the server converts them into the site's
// configuration: applied lists each rule in force with its file, and
// not_applied each file whose access rules the web server still ignores
// (file empty: a part of the site the check did not read).
export interface WebsiteAccessRule { file: string; path: string; rule: string }
export interface WebsiteAccessNote { file: string; line: number; directive: string; reason: string }
export interface WebsiteAccessRules { changed_at: string; applied: WebsiteAccessRule[]; not_applied: WebsiteAccessNote[] }
// One site as its own page reads it: with the PHP versions installed on the
// server, which are the ones it can change to, and those an admin can
// install (empty from a server before PHP versions), and its access rules
// once the server has checked them.
export interface WebsiteDetail extends Website {
  // Zero means no limit; older servers omit it.
  quota_mib?: number;
  php_versions: string[];
  php_installable: string[];
  access_rules?: WebsiteAccessRules;
  // In the state change's answer only: the website is suspended, but the
  // reason given could not be kept; says what the customer sees now.
  suspension_warning?: string;
}
// A finished install: the version, and what is installed and installable
// on the server now.
export interface PhpInstalled { version: string; installed: string[]; installable: string[] }
// What a finished delete removed, in order, and what it left alone: a
// database or database user with the site's name that is not registered to it.
// suspended_first: the site's processes kept running, so the panel suspended
// the site and asked for the delete again.
export interface WebsiteDeleted {
  domain: string;
  removed: string[];
  kept: string[];
  suspended_first?: true;
}

export const readTimeoutMs = 10000;
// A change waits for the server, which waits for the account service: on a
// busy host a web server change takes minutes. The server answers a site
// action within 11 minutes.
export const actionTimeoutMs = 11.5 * 60 * 1000;

// ---- Reading the server's answers -----------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const date = (v: unknown): v is string => text(v) && Number.isFinite(Date.parse(v));
const shortText = (v: unknown, limit: number): v is string => text(v) && v.length <= limit && !/\p{Cc}/u.test(v);
const shortList = (v: unknown, limit: number): v is string[] => Array.isArray(v) && v.length <= 10 && v.every((item) => shortText(item, limit) && item !== "");
export const validAccountId = (v: unknown): v is string => text(v) && /^[a-f0-9]{32}$/.test(v);
const phpVersion = (v: unknown): v is string => text(v) && /^\d\.\d$/.test(v);

// Only http and https links are ever offered to the person.
function webURL(v: unknown): v is string {
  if (!text(v)) return false;
  try { const url = new URL(v); return url.protocol === "http:" || url.protocol === "https:"; } catch { return false; }
}

function parseWebsiteApp(v: unknown): WebsiteApp | undefined {
  if (!object(v) || !text(v.id) || !/^[a-z]{1,32}$/.test(v.id) || !shortText(v.name, 40) || !v.name || !shortText(v.version, 40)) return undefined;
  return { id: v.id, name: v.name, version: v.version };
}

const ownNames = (v: unknown, most: number): v is string[] => Array.isArray(v) && v.length <= most && v.every((name) => shortText(name, 253) && name !== "");

// The server's https.own, or undefined when it is not in the form the
// panel expects (the website is then read as without one).
export function parseOwnCertificate(v: unknown): WebsiteOwnCertificate | undefined {
  if (!object(v) || !ownNames(v.names, 100) || v.names.length === 0 || !shortText(v.issuer, 300) || typeof v.trusted !== "boolean") return undefined;
  if (typeof v.installed_at !== "string" || !Number.isFinite(Date.parse(v.installed_at)) || typeof v.free_asked !== "boolean" || !ownNames(v.not_named, 16)) return undefined;
  return { names: [...v.names], issuer: v.issuer, trusted: v.trusted, installed_at: v.installed_at, free_asked: v.free_asked, not_named: [...v.not_named] };
}

// What a website is, in one or two words.
export const websiteKindName = (site: Pick<Website, "kind" | "app">) => site.app?.name ?? (site.kind === "php" ? "PHP" : "WordPress");

export function parseWebsite(v: unknown): Website | undefined {
  if (!object(v) || !validAccountId(v.account_id) || !text(v.username) || !/^[a-z][a-z0-9_]{2,31}$/.test(v.username)) return undefined;
  if (!shortText(v.domain, 253) || !v.domain || !text(v.state) || !/^[a-z_]{1,40}$/.test(v.state)) return undefined;
  const https = v.https;
  if (!object(https) || typeof https.on !== "boolean" || !(https.not_after === "" || date(https.not_after)) || !(https.source === undefined || https.source === "copied" || https.source === "own") || !(https.temporary === undefined || typeof https.temporary === "boolean")) return undefined;
  // An own certificate the page cannot read is shown as any certificate.
  const own = https.source === "own" ? parseOwnCertificate(https.own) : undefined;
  if (v.kind !== "wordpress" && v.kind !== "php" && v.kind !== "app") return undefined;
  const app = v.kind === "app" ? parseWebsiteApp(v.app) : undefined;
  if ((v.kind === "app") !== Boolean(app)) return undefined;
  if (!shortText(v.php_version, 10) || !shortText(v.wordpress_version, 40) || !webURL(v.url) || !date(v.created_at)) return undefined;
  if (v.kind === "php" ? v.admin_url !== "" : !webURL(v.admin_url)) return undefined;
  if (v.kind !== "wordpress" && v.wordpress_version !== "") return undefined;
  if (!Number.isSafeInteger(v.revision) || (v.revision as number) < 1 || typeof v.site_folder_changed !== "boolean") return undefined;
  const limits = v.limits === undefined ? undefined : parseLimits(v.limits);
  if (v.limits !== undefined && !limits) return undefined;
  const plan = parseWebsitePlan(v.plan);
  const usage = v.usage === undefined ? undefined : parseWebsiteUsage(v.usage);
  if (v.usage !== undefined && !usage) return undefined;
  const aliases = parseAliasSummaries(v.aliases);
  const redirectCount = v.redirect_count === undefined ? 0 : v.redirect_count;
  if (!aliases || !Number.isSafeInteger(redirectCount) || (redirectCount as number) < 0) return undefined;
  if (v.always_https !== undefined && typeof v.always_https !== "boolean") return undefined;
  const suspension = v.suspension === undefined ? undefined : parseSuspension(v.suspension);
  if (v.suspension !== undefined && !suspension) return undefined;
  // A note the panel cannot read is said to be unknown, and hides no website.
  const note = parseNote(v.note);
  const lastBackup = v.last_backup === undefined || v.last_backup === null ? undefined : parseBackupResult(v.last_backup);
  if (v.last_backup !== undefined && v.last_backup !== null && !lastBackup) return undefined;
  if (v.waits_first_nightly !== undefined && typeof v.waits_first_nightly !== "boolean") return undefined;
  if (v.certificates_set_up !== undefined && typeof v.certificates_set_up !== "boolean") return undefined;
  const move = parseMove(v.move);
  const copyOf = parseCopyOf(v.copy_of), copies = Array.isArray(v.copies) ? v.copies.filter(validCopy) : [];
  const atLimit = v.at_limit as { cpu?: unknown; memory?: unknown; server_memory?: unknown } | null | undefined;
  if (atLimit !== undefined && (typeof atLimit !== "object" || atLimit === null || typeof atLimit.cpu !== "boolean" || typeof atLimit.memory !== "boolean" || typeof atLimit.server_memory !== "boolean")) return undefined;
  return {
    account_id: v.account_id, username: v.username, domain: v.domain, kind: v.kind, ...(app ? { app } : {}), state: v.state,
    https: { on: https.on, not_after: https.not_after as string, ...(https.source === "copied" ? { source: "copied" as const } : {}), ...(own ? { source: "own" as const, own } : {}), ...(https.temporary === true ? { temporary: true as const } : {}) },
    ...(typeof v.always_https === "boolean" ? { always_https: v.always_https } : {}),
    php_version: v.php_version, wordpress_version: v.wordpress_version, url: v.url, admin_url: v.admin_url as string, created_at: v.created_at,
    revision: v.revision as number, site_folder_changed: v.site_folder_changed,
    ...(typeof v.certificates_set_up === "boolean" ? { certificates_set_up: v.certificates_set_up } : {}),
    ...(limits ? { limits } : {}),
    ...(plan ? { plan } : {}),
    ...(v.plan_unknown === true ? { plan_unknown: true as const } : {}),
    ...(usage ? { usage } : {}),
    ...(atLimit ? { at_limit: { cpu: atLimit.cpu as boolean, memory: atLimit.memory as boolean, server_memory: atLimit.server_memory as boolean } } : {}),
    aliases, redirect_count: redirectCount as number,
    ...(suspension ? { suspension } : {}),
    ...(note ? { note } : {}),
    ...(v.note_unknown === true || (v.note !== undefined && !note) ? { note_unknown: true as const } : {}),
    ...(lastBackup ? { last_backup: lastBackup } : {}),
    ...(typeof v.waits_first_nightly === "boolean" ? { waits_first_nightly: v.waits_first_nightly } : {}),
    ...(move ? { move } : {}),
    ...(copyOf ? { copy_of: copyOf } : {}),
    ...(copies.length ? { copies: copies.map((copy) => ({ account_id: copy.account_id, domain: copy.domain })) } : {}),
  };
}

// Test copies. Only a line hangs on them, so one the page cannot read leaves
// the website listed without it.
const validCopy = (v: unknown): v is WebsiteCopy => object(v) && validAccountId(v.account_id) && shortText(v.domain, 253) && v.domain !== "";
function parseCopyOf(v: unknown): WebsiteCopyOf | undefined {
  if (!object(v) || typeof v.deleted !== "boolean") return undefined;
  if (v.account_id === "" && v.domain === "") return { account_id: "", domain: "", deleted: false };
  return validCopy(v) ? { account_id: v.account_id, domain: v.domain, deleted: v.deleted } : undefined;
}

// A website's move. Only a mark on its row hangs on it, so one the page
// cannot read (a word from a newer server) leaves the website listed
// without its mark, rather than the list unread.
const moveStates: readonly string[] = ["comparing", "finishing", "copied", "ready"];
const gates: readonly string[] = ["closed", "open", "accepted", "ready"];
function parseMove(v: unknown): WebsiteMove | undefined {
  if (!object(v) || !text(v.job_id) || !/^[0-9a-f]{32}$/.test(v.job_id) || !text(v.state) || !moveStates.includes(v.state) || !text(v.gate) || !gates.includes(v.gate)) return undefined;
  return { job_id: v.job_id, state: v.state as WebsiteMoveState, gate: v.gate as Gate };
}

// The checks a website's backups read makes of its last backup
// (parseResult in site-backups-api.ts), with the same limits.
const backupKinds: readonly string[] = ["backup", "restore", "drill"];
const restoreWhats: readonly string[] = ["files", "database", "both"];
const backupTime = (v: unknown): v is string => text(v) && v.length <= 64 && !Number.isNaN(Date.parse(v));
const optionalText = (v: unknown, limit = 2000) => v === undefined || (text(v) && v.length <= limit);
function parseBackupResult(v: unknown): WebsiteBackupResult | undefined {
  if (!object(v) || !text(v.kind) || !backupKinds.includes(v.kind) || (v.status !== "succeeded" && v.status !== "failed") || !backupTime(v.started_at) || !backupTime(v.finished_at) || !text(v.actor) || !text(v.message)) return undefined;
  if (!optionalText(v.snapshot, 64) || (v.what !== undefined && !(text(v.what) && restoreWhats.includes(v.what))) || !optionalText(v.step, 32) || !optionalText(v.detail)) return undefined;
  return {
    kind: v.kind as WebsiteBackupResult["kind"], status: v.status, started_at: v.started_at, finished_at: v.finished_at, actor: v.actor, message: v.message,
    ...(text(v.snapshot) ? { snapshot: v.snapshot } : {}), ...(text(v.what) ? { what: v.what as WebsiteBackupResult["what"] } : {}),
    ...(text(v.step) ? { step: v.step } : {}), ...(text(v.detail) ? { detail: v.detail } : {}),
  };
}

// The server's rule for a reason (internal/suspendnote): one line, no
// control characters, at most 200 letters. The length is bounded before
// the letters are counted.
function parseSuspension(v: unknown): WebsiteSuspension | undefined {
  if (!object(v) || !shortText(v.reason, 800) || /[\p{Zl}\p{Zp}]/u.test(v.reason) || [...v.reason].length > 200 || !date(v.suspended_at)) return undefined;
  if (v.suspended_by !== undefined && !shortText(v.suspended_by, 200)) return undefined;
  return { reason: v.reason, suspended_at: v.suspended_at, ...(text(v.suspended_by) && v.suspended_by ? { suspended_by: v.suspended_by } : {}) };
}

// The note's lines and tabs stay; no other control character is in one. At
// most 1000 letters, each of at most two units.
function parseNote(v: unknown): WebsiteNote | undefined {
  if (!object(v) || !text(v.text) || !v.text || v.text.length > 2000 || /\p{Cc}/u.test(v.text.replace(/[\n\t]/g, " ")) || !date(v.changed_at)) return undefined;
  if (!Number.isSafeInteger(v.revision) || (v.revision as number) < 1 || (v.changed_by !== undefined && !shortText(v.changed_by, 200))) return undefined;
  return { text: v.text, changed_at: v.changed_at, ...(v.changed_by ? { changed_by: v.changed_by as string } : {}), revision: v.revision as number };
}

// The site's other domains as the list shows them. A server before domains
// sends neither key.
function parseAliasSummaries(v: unknown): WebsiteAliasSummary[] | undefined {
  if (v === undefined) return [];
  if (!Array.isArray(v) || v.length > 15) return undefined;
  const out: WebsiteAliasSummary[] = [];
  for (const item of v) {
    if (!object(item) || !shortText(item.name, 253) || !item.name || !text(item.https) || !/^[a-z_]{1,20}$/.test(item.https)) return undefined;
    out.push({ name: item.name, https: item.https });
  }
  return out;
}

// A plan the page cannot read is left out, as if the website were on none.
function parseWebsitePlan(v: unknown): WebsitePlan | undefined {
  if (!object(v) || !shortText(v.name, 64) || !v.name) return undefined;
  const standing = v.standing === "same" || v.standing === "earlier" || v.standing === "own" ? v.standing : undefined;
  const off = Array.isArray(v.tools_off) ? v.tools_off.filter((tool): tool is string => shortText(tool, 32) && tool !== "") : [];
  return { ...(text(v.id) && /^[0-9a-f]{32}$/.test(v.id) ? { id: v.id } : {}), name: v.name, ...(standing ? { standing } : {}), ...(off.length ? { tools_off: off } : {}),
    ...(positive(v.max_mailboxes) ? { max_mailboxes: v.max_mailboxes } : {}), ...(positive(v.max_databases) ? { max_databases: v.max_databases } : {}), ...(positive(v.max_domains) ? { max_domains: v.max_domains } : {}), ...(positive(v.traffic_gib) ? { traffic_gib: v.traffic_gib } : {}) };
}

const positive = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) > 0;
function parseLimits(v: unknown): WebsiteLimits | undefined {
  if (!object(v) || !positive(v.processes) || !positive(v.memory_mib) || !positive(v.cpu_percent)) return undefined;
  const limits = { processes: v.processes, memory_mib: v.memory_mib, cpu_percent: v.cpu_percent };
  if (v.io_mib_per_second === undefined && v.iops === undefined) return limits;
  if (!positive(v.io_mib_per_second) || !positive(v.iops)) return undefined;
  return { ...limits, io_mib_per_second: v.io_mib_per_second, iops: v.iops };
}

// The limits in plain words: "up to 100 processes, 1 GB of memory and 1 CPU".
export function limitsSummary(limits: WebsiteLimits): string {
  const gb = limits.memory_mib / 1024;
  const memory = limits.memory_mib >= 1024 ? `${Number.isInteger(gb) ? gb : gb.toFixed(1)} GB` : `${limits.memory_mib} MB`;
  const cpus = limits.cpu_percent / 100;
  const cpu = Number.isInteger(cpus) ? `${cpus} CPU${cpus === 1 ? "" : "s"}` : `${limits.cpu_percent}% of one CPU`;
  return `Up to ${limits.processes} processes, ${memory} of memory and ${cpu}`;
}

// The disk limits as a sentence of their own, empty when the server does not
// report them: "Disk speed: up to 50 MB and 2000 operations a second, for
// reading and for writing each."
export function diskSpeedSummary(limits: WebsiteLimits): string {
  if (limits.io_mib_per_second === undefined || limits.iops === undefined) return "";
  return `Disk speed: up to ${limits.io_mib_per_second} MB and ${limits.iops} operations a second, for reading and for writing each.`;
}

const versionList = (v: unknown): v is string[] => Array.isArray(v) && v.length <= 10 && v.every(phpVersion);

export function parseWebsiteDetail(v: unknown): WebsiteDetail | undefined {
  const site = parseWebsite(v);
  if (!site || !object(v) || !versionList(v.php_versions) || !(v.php_installable === undefined || versionList(v.php_installable))) return undefined;
  const access = v.access_rules === undefined ? undefined : parseAccessRules(v.access_rules);
  if (v.access_rules !== undefined && !access) return undefined;
  if (v.quota_mib !== undefined && !count(v.quota_mib)) return undefined;
  if (v.suspension_warning !== undefined && !(shortText(v.suspension_warning, 1000) && v.suspension_warning)) return undefined;
  return {
    ...site, php_versions: [...v.php_versions], php_installable: [...(v.php_installable ?? [])], ...(access ? { access_rules: access } : {}),
    ...(v.quota_mib !== undefined ? { quota_mib: v.quota_mib } : {}),
    ...(text(v.suspension_warning) ? { suspension_warning: v.suspension_warning } : {}),
  };
}

// The server bounds what it sends: 32 rules, and the notes of LiveRules and
// the rules it left out.
function parseAccessRules(v: unknown): WebsiteAccessRules | undefined {
  if (!object(v) || !date(v.changed_at) || !Array.isArray(v.applied) || v.applied.length > 32 || !Array.isArray(v.not_applied) || v.not_applied.length > 128) return undefined;
  const applied: WebsiteAccessRule[] = [];
  for (const r of v.applied) {
    if (!object(r) || !shortText(r.file, 1100) || !r.file || !shortText(r.path, 1024) || !r.path.startsWith("/") || !shortText(r.rule, 8192) || !r.rule) return undefined;
    applied.push({ file: r.file, path: r.path, rule: r.rule });
  }
  const notApplied: WebsiteAccessNote[] = [];
  for (const n of v.not_applied) {
    if (!object(n) || !(n.file === undefined || shortText(n.file, 1100)) || !(n.line === undefined || count(n.line)) || !(n.directive === undefined || shortText(n.directive, 256)) || !shortText(n.reason, 1024) || !n.reason) return undefined;
    notApplied.push({ file: text(n.file) ? n.file : "", line: count(n.line) ? n.line : 0, directive: text(n.directive) ? n.directive : "", reason: n.reason });
  }
  return { changed_at: v.changed_at, applied, not_applied: notApplied };
}

export function parsePhpInstalled(v: unknown): PhpInstalled | undefined {
  if (!object(v) || !phpVersion(v.version) || !versionList(v.installed) || !versionList(v.installable) || !v.installed.includes(v.version)) return undefined;
  return { version: v.version, installed: [...v.installed], installable: [...v.installable] };
}

// The broker holds at most 2000 accounts.
export function parseWebsiteList(v: unknown): Website[] | undefined {
  if (!object(v) || !Array.isArray(v.sites) || v.sites.length > 2000) return undefined;
  const sites = v.sites.map(parseWebsite);
  return sites.some((site) => !site) ? undefined : sites as Website[];
}

export function parseWebsiteDeleted(v: unknown): WebsiteDeleted | undefined {
  if (!object(v) || !shortText(v.domain, 253) || !v.domain || !shortList(v.removed, 200) || !shortList(v.kept, 200)) return undefined;
  if (v.suspended_first !== undefined && typeof v.suspended_first !== "boolean") return undefined;
  return { domain: v.domain, removed: [...v.removed], kept: [...v.kept], ...(v.suspended_first ? { suspended_first: true as const } : {}) };
}

// ---- What the page shows ------------------------------------------------------

export type StatusTone = "live" | "suspended" | "attention";

export function siteStatus(state: string): { label: string; tone: StatusTone } {
  switch (state) {
    case "active": return { label: "Live", tone: "live" };
    case "suspended": return { label: "Suspended", tone: "suspended" };
    case "recovery_required": return { label: "Needs review", tone: "attention" };
    case "partly_deleted": return { label: "Partly deleted", tone: "attention" };
    default: return { label: "Unknown status", tone: "attention" };
  }
}

// "on": a certificate is installed and still valid. "expired": installed, but
// past its date. "off": none, the site uses http.
export type HttpsState = { kind: "on"; until?: Date } | { kind: "expired"; since: Date } | { kind: "off" };

export function httpsState(https: WebsiteHttps, now: Date = new Date()): HttpsState {
  if (!https.on) return { kind: "off" };
  if (!https.not_after) return { kind: "on" };
  const until = new Date(https.not_after);
  return until.getTime() <= now.getTime() ? { kind: "expired", since: until } : { kind: "on", until };
}

// A date without the time, in the reader's language and time zone.
export function dayLabel(value: Date | string, locale?: string): string {
  const day = typeof value === "string" ? new Date(value) : value;
  return Number.isNaN(day.getTime()) ? "Date unavailable" : (globalThis.panelDate ?? String)(new Intl.DateTimeFormat(locale ?? globalThis.panelLocale, { dateStyle: "medium" }).format(day));
}

// The last day PHP's makers fix security holes in a version. The same table as
// phpEnds in internal/securityadvice/checks.go, whose TestPHPEnds compares them.
const phpEnds: Record<string, string> = {
  "7.4": "2022-11-28",
  "8.0": "2023-11-26",
  "8.1": "2025-12-31",
  "8.2": "2026-12-31",
  "8.3": "2027-12-31",
  "8.4": "2028-12-31",
  "8.5": "2029-12-31",
  "8.6": "2030-12-31",
};

// Whether that day is over, as the server's own check counts it (UTC). A
// version the table does not have is not known to have ended.
export const phpEnded = (version: string, now: Date = new Date()): boolean =>
  Object.hasOwn(phpEnds, version) && now.getTime() >= Date.parse(phpEnds[version]) + 24 * 60 * 60 * 1000;

// A version in a list to choose from. marks: what else the list says of it.
export function phpLabel(version: string, now: Date = new Date(), marks: readonly string[] = []): string {
  const said = [...(phpEnded(version, now) ? ["no more security fixes"] : []), ...marks];
  return `PHP ${version}${said.length ? ` (${said.join(", ")})` : ""}`;
}

// The sentence beside a version that has ended; empty for the others.
export function phpEndNote(version: string, now: Date = new Date(), locale?: string): string {
  if (!phpEnded(version, now)) return "";
  const day = new Intl.DateTimeFormat(locale ?? globalThis.panelLocale, { dateStyle: "medium", timeZone: "UTC" }).format(new Date(phpEnds[version]));
  return `PHP ${version} gets no more security fixes: they ended on ${(globalThis.panelDate ?? String)(day)}.`;
}

// What the site page's PHP action can do now. Only a live site can change,
// and only to a version installed on the server.
export type PhpChange = { kind: "ready"; versions: string[] } | { kind: "blocked"; why: string };

export function phpChange(site: WebsiteDetail): PhpChange {
  if (site.state === "suspended") return { kind: "blocked", why: "Resume the website to change its PHP version." };
  if (site.state === "partly_deleted") return { kind: "blocked", why: "The hosting account is already deleted, so the PHP version cannot change." };
  if (site.state !== "active") return { kind: "blocked", why: "The PHP version cannot change until the hosting account has been checked." };
  if (site.site_folder_changed) return { kind: "blocked", why: "The PHP version cannot change while the website's folder is changed. Fix the folder first." };
  if (site.php_versions.length === 0) return { kind: "blocked", why: "The panel found no PHP versions installed on this server." };
  const versions = site.php_versions.filter((version) => version !== site.php_version);
  if (versions.length === 0) return { kind: "blocked", why: `PHP ${site.php_version} is the only version installed on this server.` };
  return { kind: "ready", versions };
}

// What the site page's install part offers: the versions this server can
// still install, the oldest first. Installing changes the server, not the
// site, so the site's state does not matter.
export type PhpInstall = { kind: "ready"; versions: string[] } | { kind: "none"; why: string };

export function phpInstall(site: WebsiteDetail): PhpInstall {
  if (site.php_installable.length === 0) return { kind: "none", why: "Every PHP version this server can install is installed." };
  return { kind: "ready", versions: [...site.php_installable].sort() };
}

// What the site page says about the site's folder, and whether it offers to
// use the account's current public_html. "changed": the hosting account
// changed its own public_html or permissions. "review": the account needs a
// check; an earlier account service also marked an account that way when
// only its public_html changed, and using the current folder ends that. If
// the cause is something else, the account service refuses and nothing
// changes.
export type FolderNotice = { kind: "changed" | "review"; what: string; why: string; next: string };

export function folderNotice(site: Website): FolderNotice | undefined {
  if (site.state === "partly_deleted") return undefined;
  if (site.site_folder_changed) return {
    kind: "changed",
    what: "The website's folder was changed from inside the hosting account.",
    why: "public_html in the account's home was renamed, replaced or removed, or the permissions of the home or public_html changed. Sifruno only works on the folder it recorded, so the PHP version, HTTPS and WordPress of this website cannot change, and the website may not load. Other websites are not affected, and you can still suspend or delete this one.",
    next: "Ask the website's owner to put the old public_html back. If it is gone, check that the new public_html holds the website, then use it.",
  };
  if (site.state === "recovery_required") return {
    kind: "review",
    what: "The hosting account needs a check.",
    why: "The Panel helper found a change it did not make, or has a change it did not finish, and refuses changes until it is checked. Earlier versions also marked an account this way when only its public_html folder changed.",
    next: "If public_html was changed, use the account's current public_html. Otherwise check the hosting account on the server.",
  };
  return undefined;
}

// A sentence for the end of a delete: the suspend the panel did first, if
// any, what went, and what was left alone.
export function deletedSummary(done: WebsiteDeleted): string {
  const suspended = done.suspended_first ? "The website's processes kept running, so the panel suspended the website first, then deleted it. " : "";
  const removed = done.removed.length ? `Removed: ${done.removed.join(", ")}.` : "";
  const kept = done.kept.length ? ` Left on the server, because it is not registered to this website: ${done.kept.join(", ")}.` : "";
  return `${suspended}${removed}${kept}`.trim();
}

// ---- Errors -----------------------------------------------------------------

type Operation = "list" | "read" | "disk" | "php" | "install" | "suspend" | "resuspend" | "reason" | "resume" | "folder" | "delete" | "note";
const changes: readonly Operation[] = ["disk", "php", "install", "suspend", "resuspend", "reason", "resume", "folder", "delete", "note"];
const isChange = (operation: Operation) => changes.includes(operation);

// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

const whatFailed: Record<Operation, string> = {
  disk: "The disk limit was not increased.",
  list: msg("Your websites could not be loaded."),
  read: "This website could not be loaded.",
  php: "The PHP version was not changed.",
  install: "The PHP version was not installed.",
  suspend: "The website was not suspended.",
  resuspend: "The suspension was not applied again.",
  reason: "The reason was not changed.",
  resume: "The website was not resumed.",
  folder: "The current public_html was not used.",
  delete: "The website was not deleted.",
  note: "The note was not saved.",
};
const notConfirmed = "The panel could not confirm the change.";
const seeItNow = "Reload the page to see the website as it is now before you try again.";
// A reload would throw away a note's words, and a second save is safe: it
// names the note the admin saw, so it changes nothing twice.
const saveAgain = "Save again here: if the first save went through, nothing changes twice. What you wrote stays here until you close it.";
const afterUnknown = (operation: Operation): string => operation === "note" ? saveAgain : seeItNow;

// message is what happened; why and next are shown under it; technical goes
// under "Technical details".
export class WebsitesApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  constructor(status: number, what: string, why: string, next: string, technical: string) {
    super(what);
    this.name = "WebsitesApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
  }
}

// Server text is shown as text. Keep it short and on one line.
function serverText(v: unknown, limit = 500): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

const rejectedNext: Partial<Record<Operation, string>> = {
  disk: "Reload the website and check the current disk limit before trying again.",
  php: "Choose another PHP version, or check the web server on the Server health page.",
  install: "Read Technical details, put the cause right, then reload the page and try again.",
  suspend: "Try again after the web server has been checked.",
  resuspend: "Try again after the web server has been checked.",
  reason: "Put right what the message says, then save the reason again.",
  resume: "Try again after the web server has been checked.",
  delete: "Type the website's domain exactly as it is shown, then try again.",
  note: "Put right what the message says, then save the note again.",
};

function explain(operation: Operation, status: number, detail: string): { why: string; next: string; internal?: string } {
  const change = isChange(operation);
  const versions = "Reload the page. If it happens again, the panel and the server may be different versions.";
  switch (status) {
    case 400: case 415: return { why: detail || "The server could not read the request.", next: versions };
    case 401: return { why: "Your sign-in has ended.", next: change ? "Sign in again, then try again." : "Sign in again to see your websites." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return operation === "list"
      ? { why: detail || "The server does not know this request.", next: versions }
      : { why: detail || "That website was not found.", next: "Go back to Websites and choose it again. If it is not listed, it was removed." };
    case 409: return { why: detail || "The website changed or was busy.", next: afterUnknown(operation) };
    case 422: return { why: detail || "The server did not accept the request.", next: rejectedNext[operation] ?? versions };
    case 429: return { why: detail || "Too many requests in a short time.", next: "Wait a minute, then try again." };
    // The server's sentence says what to put right; the dialog keeps the words.
    case 503: if (operation === "note" && detail) return { why: detail, next: "When that is put right, save the note again. What you wrote stays here until you close it." };
      return { why: detail || "A part of the server that this needs is not available right now.", ...(detail ? {} : { internal: "no detail from the server; HTTP 503 here usually means the account service or the website setup service is not running" }), next: change ? `${seeItNow} If it keeps failing, check the Sifruno services on this server.` : "Try again in a minute. If it keeps failing, check the Sifruno services on this server." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: change ? afterUnknown(operation) : "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

// After a change was sent, an answer the panel cannot read does not mean
// nothing happened.
const unexpected = (operation: Operation, where: string) => isChange(operation)
  ? new WebsitesApiError(0, notConfirmed, "The server's answer was not in the form the panel expects, so the panel cannot tell whether the change was made.", afterUnknown(operation), `${where}: response did not match the websites contract`)
  : new WebsitesApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the websites contract`);

// ---- Requests ---------------------------------------------------------------

interface RequestOptions { method?: "GET" | "POST"; body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal; note?: string }

function waited(ms: number): string {
  return ms < 60000 ? `${Math.round(ms / 1000)} seconds` : `${Math.round(ms / 60000)} minutes`;
}

async function request(operation: Operation, url: string, options: RequestOptions): Promise<unknown> {
  const method = options.method ?? "GET";
  const where = `${method} ${url}`;
  const note = options.note ? `; ${options.note}` : "";
  // Once a change is on its way, a lost answer leaves its outcome unknown.
  const sent = method === "POST";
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
          ...(sent ? { "Content-Type": "application/json" } : {}),
          ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}),
        },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const what = sent ? notConfirmed : whatFailed[operation];
      if (timedOut) throw new WebsitesApiError(0, what, `The server did not answer within ${waited(options.timeoutMs)}.`, sent ? afterUnknown(operation) : "Try again. If it keeps happening, check the server's load.", `${where}: no answer within ${Math.round(options.timeoutMs / 1000)} s${note}`);
      const cancelled = Boolean(options.signal?.aborted);
      const why = cancelled ? "The request was cancelled." : sent ? "The panel lost its connection to the server before it answered. The change may still finish." : "The panel could not reach its server.";
      throw new WebsitesApiError(0, what, why, sent ? afterUnknown(operation) : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}${note}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const title = serverText(problem.title, 100);
      // The server puts its own word for the failure in the first error.
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? serverText(problem.errors[0].message, 300) : "";
      const { why, next, internal } = explain(operation, response.status, serverText(problem.detail, 900));
      throw new WebsitesApiError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${title ? ` (${title})` : ""}${first ? `; ${first}` : ""}${internal ? `; ${internal}` : ""}${note}`);
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

export async function listWebsites(options: { signal?: AbortSignal } = {}): Promise<Website[]> {
  const url = "/api/v1/websites/sites";
  const sites = parseWebsiteList(await request("list", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!sites) throw unexpected("list", `GET ${url}`);
  return sites;
}

export async function getWebsite(accountId: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteDetail> {
  if (!validAccountId(accountId)) throw new WebsitesApiError(404, whatFailed.read, "This address does not point to a website.", "Go back to Websites and choose the website there.", "account id in the address is not 32 lowercase hex characters; nothing was sent");
  const url = `/api/v1/websites/sites/${accountId}`;
  const site = parseWebsiteDetail(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!site || site.account_id !== accountId) throw unexpected("read", `GET ${url}`);
  return site;
}

// The CSRF token comes from the current session, as for every other change
// the panel makes. Nothing has been sent yet if this fails.
async function csrfToken(operation: Operation, signal?: AbortSignal): Promise<string> {
  const ended = (technical: string) => new WebsitesApiError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", technical);
  let value: unknown;
  try {
    value = await request(operation, "/api/v1/session", { timeoutMs: readTimeoutMs, signal });
  } catch (error) {
    if (error instanceof WebsitesApiError && error.status === 401) throw ended("GET /api/v1/session returned HTTP 401");
    throw error;
  }
  if (!validSession(value)) throw new WebsitesApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", "GET /api/v1/session: response did not match the session contract; nothing was changed");
  if (!value.authenticated) throw ended("GET /api/v1/session: not signed in");
  return value.csrf_token;
}

// One change to one site: the body's own field plus the revision the page
// has. The revision is named under "Technical details" when it fails.
async function change(operation: Operation, site: Website, action: "php" | "state" | "folder" | "delete" | "disk", field: Record<string, string | number>, signal?: AbortSignal): Promise<unknown> {
  if (!validAccountId(site.account_id)) throw new WebsitesApiError(404, whatFailed[operation], "This page does not point to a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent");
  const csrf = await csrfToken(operation, signal);
  const url = `/api/v1/websites/sites/${site.account_id}/${action}`;
  return request(operation, url, { method: "POST", body: { ...field, expected_revision: site.revision }, csrf, timeoutMs: actionTimeoutMs, signal, note: `expected revision ${site.revision}` });
}

function changedSite(operation: Operation, site: Website, action: string, value: unknown): WebsiteDetail {
  const next = parseWebsiteDetail(value);
  if (!next || next.account_id !== site.account_id) throw unexpected(operation, `POST /api/v1/websites/sites/${site.account_id}/${action}`);
  return next;
}

export const maxDiskMiB = 1048576;

// validateDiskIncrease checks olsweb.PHPVersions, not the installed versions.
const diskPHP = ["7.4", "8.0", "8.1", "8.2", "8.3", "8.4"];

export function canIncreaseDisk(site: WebsiteDetail): site is WebsiteDetail & { quota_mib: number } {
  return site.state === "active" && !site.site_folder_changed && diskPHP.includes(site.php_version)
    && count(site.quota_mib) && site.quota_mib >= 64 && site.quota_mib < maxDiskMiB;
}

// A disk limit as the panel writes it: "20 GB", or "512 MB" below one GB.
export function diskLimitText(mib: number): string {
  return mib >= 1024 ? `${Number((mib / 1024).toFixed(2))} GB` : `${mib} MB`;
}

// What a person typed in GB, in the server's whole MiB; a comma may mark the
// decimals. Two of them at most: "2,048" is not read as a little over 2 GB.
export function diskGBToMiB(value: string): number | undefined {
  const text = value.trim().replace(",", ".");
  return /^\d{1,6}(\.\d{1,2})?$/.test(text) ? Math.round(Number(text) * 1024) : undefined;
}

export function diskProblem(site: WebsiteDetail, value: string): string | undefined {
  if (!canIncreaseDisk(site)) return "This website has no disk limit that can be increased.";
  const mib = diskGBToMiB(value);
  if (mib === undefined || mib <= site.quota_mib || mib > maxDiskMiB)
    return `Enter more than ${diskLimitText(site.quota_mib)}, up to ${diskLimitText(maxDiskMiB)}.`;
}

export async function increaseDisk(site: WebsiteDetail, value: string): Promise<WebsiteDetail> {
  const problem = diskProblem(site, value);
  if (problem) throw new WebsitesApiError(422, whatFailed.disk, problem, rejectedNext.disk!, "Invalid disk limit; nothing was sent");
  const quota_mib = diskGBToMiB(value) as number;
  const next = changedSite("disk", site, "disk", await change("disk", site, "disk", { quota_mib }));
  if (next.quota_mib !== quota_mib || next.revision <= site.revision || next.php_version !== site.php_version)
    throw unexpected("disk", `POST /api/v1/websites/sites/${site.account_id}/disk`);
  return next;
}

// Runs the site with another PHP version; its disk quota stays as it is.
export async function changePhpVersion(site: Website, version: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteDetail> {
  return changedSite("php", site, "php", await change("php", site, "php", { php_version: version }, options.signal));
}

// Installs one PHP version on the server, from the list it can install,
// through the account service (admins only). It takes minutes; the server
// answers within 11 minutes.
export async function installPhpVersion(version: string, options: { signal?: AbortSignal } = {}): Promise<PhpInstalled> {
  const url = "/api/v1/websites/php-versions";
  if (!/^\d\.\d$/.test(version)) throw new WebsitesApiError(422, whatFailed.install, "Choose a PHP version from the list.", "Reload the page, then choose a version again.", "version is not X.Y; nothing was sent");
  const csrf = await csrfToken("install", options.signal);
  const done = parsePhpInstalled(await request("install", url, { method: "POST", body: { version }, csrf, timeoutMs: actionTimeoutMs, signal: options.signal, note: `version ${version}` }));
  if (!done || done.version !== version) throw unexpected("install", `POST ${url}`);
  return done;
}

// Suspended, the site answers every visitor with an error page; active, it
// serves again. Suspending a suspended site installs its suspended web
// server settings again. reason (suspend only, from reasonBody in
// suspend-reason.ts): left out keeps the reason a suspended site has, ""
// removes it.
export async function setWebsiteState(site: Website, state: "active" | "suspended", options: { signal?: AbortSignal; reason?: string } = {}): Promise<WebsiteDetail> {
  const operation = state === "active" ? "resume" : site.state === "suspended" ? (options.reason !== undefined ? "reason" : "resuspend") : "suspend";
  const field: Record<string, string> = { state, ...(state === "suspended" && options.reason !== undefined ? { reason: options.reason } : {}) };
  return changedSite(operation, site, "state", await change(operation, site, "state", field, options.signal));
}

// Records the hosting account's current public_html as the site's folder,
// after the account replaced the one Sifruno recorded.
export async function adoptCurrentFolder(site: Website, options: { signal?: AbortSignal } = {}): Promise<WebsiteDetail> {
  return changedSite("folder", site, "folder", await change("folder", site, "folder", {}, options.signal));
}

// Deletes the site: its database, its hosting account and its files. The
// person types the domain; the server checks it again.
export async function deleteWebsite(site: Website, confirmDomain: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteDeleted> {
  const done = parseWebsiteDeleted(await change("delete", site, "delete", { confirm_domain: confirmDomain }, options.signal));
  if (!done || done.domain !== site.domain) throw unexpected("delete", `POST /api/v1/websites/sites/${site.account_id}/delete`);
  return done;
}

// Writes the admin's note of a website, or removes it with an empty text,
// from the note the admin saw. words are what website-note.ts has cleaned
// and found no problem with. The answer is the note the website has now,
// undefined when it has none.
export async function setWebsiteNote(site: Pick<Website, "account_id" | "note">, words: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteNote | undefined> {
  if (!validAccountId(site.account_id)) throw new WebsitesApiError(404, whatFailed.note, "This page does not point to a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent");
  const seen = site.note?.revision ?? 0;
  const csrf = await csrfToken("note", options.signal);
  const url = `/api/v1/websites/sites/${site.account_id}/note`;
  const value = await request("note", url, { method: "POST", body: { note: words, expected_note_revision: seen }, csrf, timeoutMs: readTimeoutMs, signal: options.signal, note: `expected note revision ${seen}` });
  const note = object(value) && value.note !== undefined ? parseNote(value.note) : undefined;
  if (!object(value) || value.account_id !== site.account_id || (value.note !== undefined && !note)) throw unexpected("note", `POST ${url}`);
  return note;
}
