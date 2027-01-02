import { validSession } from "./sites-api";
import { parseMigration } from "./migration-record";
import type { MigrationRecord } from "./migration-record";

// Client for the "New website" wizard: a WordPress site, or a PHP site (an
// empty site with its own PHP version and, if asked, a database). The server
// is the authority on every rule; the checks here mirror it so the form can
// say what is wrong before anything is sent. A password is sent once, in the
// POST body, and is never logged, stored or put in an error.

export const phpVersions = ["8.1", "8.2", "8.3", "8.4"] as const;
export type PhpVersion = (typeof phpVersions)[number];
export const defaultPhpVersion: PhpVersion = "8.3";
export const defaultQuotaMiB = 1024;
export const maxQuotaMiB = 1048576;

export interface WordPressInput {
  domain: string;
  title: string;
  admin_user: string;
  admin_email: string;
  admin_password: string;
  php_version: string;
  quota_mib?: string;
}
export type WordPressField = keyof WordPressInput;

export const websiteKinds = ["wordpress", "php", "app"] as const;
export type WebsiteKind = (typeof websiteKinds)[number];
// A job is one of the wizard's kinds, or a website moved from another server
// ("Move a website here").
export type JobKind = WebsiteKind | "migration";

// A PHP site: database "create" also makes a database and its user, with the
// password chosen here; with "none" the password stays empty.
export interface PhpSiteInput {
  domain: string;
  php_version: string;
  quota_mib?: string;
  database: "none" | "create";
  database_password: string;
}
export type PhpSiteField = keyof PhpSiteInput;

// An app the server can install (GET /api/v1/websites/apps): the list is the
// server's own, and each app is published by its own project.
export interface ListedApp {
  id: string; name: string; maker: string; about: string; version: string;
  php_versions: string[]; min_disk_mib: number; min_memory_mib: number; admin_user_min: number; admin_user_max: number; site_name: boolean;
}
export interface AppSiteInput extends WordPressInput { app: string }
export interface JobApp { id: string; name: string; version: string }

export type JobState = "running" | "succeeded" | "failed";
export type StepState = "pending" | "running" | "done" | "failed" | "undone" | "skipped";
// technical: a skipped step's detail in the words of whoever stopped it,
// such as the certificate authority's answer; empty for most steps.
export interface JobStep { name: string; title: string; state: StepState; message: string; technical: string; started_at: string; finished_at: string }
export interface JobError { step: string; what: string; why: string; next: string; technical: string }
// A PHP site has no admin_url or wordpress_version (both empty); database
// names its database and user when it asked for one, and is empty otherwise.
export interface JobResult { url: string; admin_url: string; wordpress_version: string; account_id: string; database: string }
export interface WebsiteJob {
  id: string;
  kind: JobKind;
  // Empty only while a migration reads the old server.
  domain: string;
  username: string;
  // The PHP version asked for; empty in a job saved before it was recorded.
  php_version: string;
  state: JobState;
  steps: JobStep[];
  error: JobError | null;
  result: JobResult | null;
  // For now always "local-operator", not a person, so the UI does not show it.
  actor: string;
  created_at: string;
  updated_at: string;
  // A moved website's record; null for the wizard's kinds.
  migration: MigrationRecord | null;
  // The app of an "app" website; null otherwise.
  app: JobApp | null;
  // The reseller a website is made for; null for an admin's own.
  for: MadeFor | null;
  // The website this one is made a test copy of; null for every other.
  copy_of: CopiedFrom | null;
}
// note: for an admin, whose list the finished copy could not go on.
export interface CopiedFrom { account_id: string; domain: string; note: string }
// customer: the reseller's customer it was asked for, or "". given: whose
// list the finished website is on, "" until that is decided; a reseller's job
// still runs until then. why: for an admin, when nobody has it.
export interface MadeFor { login: string; customer: string; given: "" | "reseller" | "customer" | "nobody"; why: string }

export const createTimeoutMs = 20000;
export const readTimeoutMs = 10000;

// ---- Checks that mirror the server ----------------------------------------

// Go's unicode.IsPrint: letters, marks, numbers, punctuation, symbols and the
// ASCII space. Everything else (tabs, line breaks, zero-width and
// non-breaking spaces) is not printable.
const printable = /^[\p{L}\p{M}\p{N}\p{P}\p{S} ]$/u;
const control = /\p{Cc}/u;
const allPrintable = (value: string) => [...value].every((c) => printable.test(c));
// The broker counts title and password limits in UTF-8 bytes, not characters.
const utf8Bytes = (value: string) => new TextEncoder().encode(value).length;

// IPv4 the way Go's net.ParseIP reads it: four decimal parts, 0 to 255, no
// leading zeros.
function isIPv4(value: string): boolean {
  const parts = value.split(".");
  return parts.length === 4 && parts.every((part) => /^(?:0|[1-9]\d{0,2})$/.test(part) && Number(part) <= 255);
}

export function checkDomain(value: string): string | undefined {
  if (!value) return "Enter the domain, for example example.com.";
  if (value.includes("/")) return "Enter only the domain, without http:// or a slash.";
  if (/^[0-9a-fA-F:.]+$/.test(value) && (value.match(/:/g) ?? []).length >= 2) return "Enter a domain name, not an IP address.";
  if (value.includes(":")) return "Enter only the domain, without a port number.";
  if (value !== value.toLowerCase()) return "Use lowercase letters only.";
  if (value.length > 253) return "The domain is too long. Use at most 253 characters.";
  if (isIPv4(value)) return "Enter a domain name, not an IP address.";
  const labels = value.split(".");
  if (labels.length < 2) return "Enter the full domain with its ending, for example example.com.";
  for (const label of labels) {
    if (!label) return "Remove the extra dot.";
    if (!/^[a-z0-9-]+$/.test(label)) return "Use only letters a to z, digits, dots and dashes.";
    if (label.length > 63) return "Each part between dots can have at most 63 characters.";
    if (label.startsWith("-") || label.endsWith("-")) return "A part between dots cannot start or end with a dash.";
  }
  return undefined;
}

// The server trims spaces at both ends first, then checks what is left.
export function checkTitle(value: string): string | undefined {
  const title = value.trim();
  if (!title) return value ? "Enter a site title, not only spaces." : "Enter a site title.";
  if (control.test(title)) return "Remove line breaks, tabs and other control characters.";
  if (!allPrintable(title)) return "Remove invisible characters, such as zero-width or non-breaking spaces.";
  const size = utf8Bytes(title);
  if (size > 200) return `The title is too long: ${size} of 200 bytes. Letters with accents or from other scripts take 2 to 4 bytes each.`;
  return undefined;
}

export function checkAdminUser(value: string): string | undefined {
  if (!value) return "Enter a username for the WordPress admin.";
  if (value.length > 60) return "Use at most 60 characters.";
  if (!/^[A-Za-z0-9_.@-]+$/.test(value)) return "Use only letters, digits and the characters . _ @ -";
  if (value.startsWith("-")) return "Start with a letter, a digit, or one of . _ @";
  return undefined;
}

// The address must be plain (no display name). This is the same pattern the
// browser uses for type="email", so the two never disagree.
const emailPattern = /^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$/;

export function checkAdminEmail(value: string): string | undefined {
  if (!value) return "Enter an email address.";
  if (value.length > 100) return "Use an email address of at most 100 characters.";
  if (!emailPattern.test(value)) return "Enter an email address in the format you@example.com.";
  return undefined;
}

export function checkAdminPassword(value: string): string | undefined {
  if (!value) return "Enter a password.";
  if (control.test(value)) return "Remove line breaks, tabs and other control characters.";
  if (value !== value.trim()) return "Remove the space at the start or end.";
  const size = utf8Bytes(value);
  if (size < 12) return "Use at least 12 characters.";
  if (size > 128) return "The password is too long: use at most 128 bytes. Letters with accents or from other scripts take 2 to 4 bytes each.";
  return undefined;
}

export function checkPhpVersion(value: string): string | undefined {
  return (phpVersions as readonly string[]).includes(value) ? undefined : "Choose PHP 8.1, 8.2, 8.3 or 8.4.";
}

function checkQuotaMiB(value: string): string | undefined {
  if (value === "") return undefined;
  if (typeof value !== "string" || !/^[1-9]\d{0,6}$/.test(value) || Number(value) < defaultQuotaMiB || Number(value) > maxQuotaMiB)
    return `Enter a whole number from ${defaultQuotaMiB} to ${maxQuotaMiB} MB, or leave it blank for ${defaultQuotaMiB} MB.`;
}

// New website takes the disk limit in GB, as people say it; the request keeps
// its whole MiB and its bounds. "1,5" is one and a half, as much of the world
// writes it; three digits after the mark would be a thousands mark, so two at most.
const diskGBPattern = /^\d{1,7}(?:[.,]\d{1,2})?$/;
const miBOfGB = (value: string) => Math.round(Number(value.replace(",", ".")) * 1024);
// The MiB to ask for, or the text as it was when it is not a number, so that
// quota_mib's check still refuses it.
export const diskMiB = (value: string): string => (diskGBPattern.test(value) ? String(miBOfGB(value)) : value);
// Rounded up, so that the number shown is one the check takes.
export const diskGB = (mib: number): string => String(Math.ceil((mib * 100) / 1024) / 100);
export function checkDiskGB(value: string, leastMiB = defaultQuotaMiB, app?: string): string | undefined {
  if (value === "") return undefined;
  const mib = diskGBPattern.test(value) ? miBOfGB(value) : 0;
  if (app && mib > 0 && mib < leastMiB) return `${app} needs at least ${diskGB(leastMiB)} GB.`;
  if (mib < leastMiB || mib > maxQuotaMiB) return `Enter a size from ${diskGB(leastMiB)} to ${diskGB(maxQuotaMiB)} GB, or leave it empty.`;
  return undefined;
}

export const fieldChecks: Record<WordPressField, (value: string) => string | undefined> = {
  domain: checkDomain,
  title: checkTitle,
  admin_user: checkAdminUser,
  admin_email: checkAdminEmail,
  admin_password: checkAdminPassword,
  php_version: checkPhpVersion,
  quota_mib: checkQuotaMiB,
};

// The server applies the WordPress admin password's rule to the database
// user's password.
export function checkDatabasePassword(value: string): string | undefined {
  return checkAdminPassword(value);
}

export const phpSiteChecks: Record<PhpSiteField, (value: string, input: PhpSiteInput) => string | undefined> = {
  domain: checkDomain,
  php_version: checkPhpVersion,
  quota_mib: checkQuotaMiB,
  database: (value) => (value === "none" || value === "create" ? undefined : "Choose whether the website gets a database."),
  database_password: (value, input) => (input.database === "create" ? checkDatabasePassword(value) : undefined),
};

// Only an omitted quota may default to blank. Keep malformed values for the
// quota check rather than silently requesting the default disk limit.
function fieldValue(field: WordPressField | PhpSiteField, value: string | undefined): string {
  if (field === "quota_mib" && value !== undefined) return value;
  return typeof value === "string" ? value : "";
}

export function checkPhpSiteInput(input: PhpSiteInput): Partial<Record<PhpSiteField, string>> {
  const problems: Partial<Record<PhpSiteField, string>> = {};
  for (const field of Object.keys(phpSiteChecks) as PhpSiteField[]) {
    const problem = phpSiteChecks[field](fieldValue(field, input[field]), input);
    if (problem) problems[field] = problem;
  }
  return problems;
}

export function checkWordPressInput(input: WordPressInput): Partial<Record<WordPressField, string>> {
  const problems: Partial<Record<WordPressField, string>> = {};
  for (const field of Object.keys(fieldChecks) as WordPressField[]) {
    const problem = fieldChecks[field](fieldValue(field, input[field]));
    if (problem) problems[field] = problem;
  }
  return problems;
}

// ---- Reading the server's answers -----------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const optionalText = (v: unknown) => v === undefined || text(v);
const date = (v: unknown): v is string => text(v) && Number.isFinite(Date.parse(v));
const optionalDate = (v: unknown) => v === undefined || v === "" || date(v);
export const validJobId = (v: unknown): v is string => text(v) && /^[a-f0-9]{32}$/.test(v);
const phpVersion = (v: unknown) => text(v) && /^\d\.\d$/.test(v);
const jobStates: readonly string[] = ["running", "succeeded", "failed"];
const stepStates: readonly string[] = ["pending", "running", "done", "failed", "undone", "skipped"];

// Only http and https links are ever offered to the person.
function webURL(v: unknown): v is string {
  if (!text(v)) return false;
  try { const url = new URL(v); return url.protocol === "http:" || url.protocol === "https:"; } catch { return false; }
}

function parseStep(v: unknown): JobStep | undefined {
  if (!object(v) || !text(v.name) || !v.name || !text(v.title) || !v.title || !stepStates.includes(String(v.state))) return undefined;
  if (!optionalText(v.message) || !optionalText(v.technical) || !optionalDate(v.started_at) || !optionalDate(v.finished_at)) return undefined;
  return { name: v.name, title: v.title, state: v.state as StepState, message: (v.message as string | undefined) ?? "", technical: (v.technical as string | undefined) ?? "",
    started_at: (v.started_at as string | undefined) ?? "", finished_at: (v.finished_at as string | undefined) ?? "" };
}

function parseError(v: unknown): JobError | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || ![v.step, v.what, v.why, v.next, v.technical].every(optionalText)) return undefined;
  const field = (value: unknown) => (value as string | undefined) ?? "";
  return { step: field(v.step), what: field(v.what), why: field(v.why), next: field(v.next), technical: field(v.technical) };
}

// A database name is <username>_<suffix>: [a-z0-9_], at most 64 characters.
const databaseName = (v: unknown) => v === undefined || (text(v) && /^(?:[a-z][a-z0-9_]{0,63})?$/.test(v));

function parseResult(v: unknown, kind: JobKind): JobResult | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !webURL(v.url) || !text(v.wordpress_version) || !optionalText(v.account_id) || !databaseName(v.database)) return undefined;
  // A WordPress site links to its admin; a PHP site has none; a moved site
  // links to it when its files are WordPress.
  if (kind === "migration" ? !(v.admin_url === "" || webURL(v.admin_url)) || v.wordpress_version !== ""
    : kind === "php" ? v.admin_url !== "" || v.wordpress_version !== ""
    : !webURL(v.admin_url) || (kind === "app" && v.wordpress_version !== "")) return undefined;
  return { url: v.url, admin_url: v.admin_url as string, wordpress_version: v.wordpress_version, account_id: (v.account_id as string | undefined) ?? "", database: (v.database as string | undefined) ?? "" };
}

function parseJobApp(v: unknown): JobApp | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !text(v.id) || !v.id || !text(v.name) || !v.name || !text(v.version)) return undefined;
  return { id: v.id, name: v.name, version: v.version };
}

const given: readonly unknown[] = ["", "reseller", "customer", "nobody"];
function parseMadeFor(v: unknown): MadeFor | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !text(v.login) || !v.login || ![v.customer, v.why].every(optionalText) || !given.includes(v.given ?? "")) return undefined;
  return { login: v.login, customer: (v.customer as string | undefined) ?? "", given: (v.given as MadeFor["given"] | undefined) ?? "", why: (v.why as string | undefined) ?? "" };
}

function parseCopiedFrom(v: unknown): CopiedFrom | null | undefined {
  if (v === null || v === undefined) return null;
  if (!object(v) || !text(v.account_id) || !/^[a-f0-9]{32}$/.test(v.account_id) || !text(v.domain) || !v.domain || v.domain.length > 253 || !optionalText(v.note)) return undefined;
  return { account_id: v.account_id, domain: v.domain, note: (v.note as string | undefined) ?? "" };
}

export function parseJob(v: unknown): WebsiteJob | undefined {
  if (!object(v)) return undefined;
  const known = (websiteKinds as readonly unknown[]).includes(v.kind) || v.kind === "migration";
  if (!validJobId(v.id) || !known || !text(v.domain) || (!v.domain && v.kind !== "migration") || v.domain.length > 253) return undefined;
  if (!text(v.username) || !/^(?:[a-z][a-z0-9_]{2,31})?$/.test(v.username) || !jobStates.includes(String(v.state))) return undefined;
  if (!Array.isArray(v.steps) || v.steps.length < 1 || v.steps.length > 20) return undefined;
  const steps = v.steps.map(parseStep);
  if (steps.some((step) => !step)) return undefined;
  const kind = v.kind as JobKind;
  const error = parseError(v.error), result = parseResult(v.result, kind);
  const migration = parseMigration(v.migration), madeFor = parseMadeFor(v.for);
  const app = parseJobApp(v.app), copyOf = parseCopiedFrom(v.copy_of);
  if (copyOf === undefined || (copyOf !== null && kind !== "wordpress")) return undefined;
  if (error === undefined || result === undefined || migration === undefined || madeFor === undefined || (kind === "migration") !== (migration !== null)) return undefined;
  if (app === undefined || (kind === "app") !== (app !== null)) return undefined;
  if (!optionalText(v.actor) || !date(v.created_at) || !date(v.updated_at) || !(v.php_version === undefined || v.php_version === "" || phpVersion(v.php_version))) return undefined;
  if (v.state === "succeeded" && !result) return undefined;
  return {
    id: v.id, kind, domain: v.domain, username: v.username, php_version: (v.php_version as string | undefined) ?? "", state: v.state as JobState,
    steps: steps as JobStep[], error, result, actor: (v.actor as string | undefined) ?? "",
    created_at: v.created_at, updated_at: v.updated_at, migration, app, for: madeFor, copy_of: copyOf,
  };
}

export function parseJobResponse(v: unknown): WebsiteJob | undefined {
  return object(v) ? parseJob(v.job) : undefined;
}

export function parseJobList(v: unknown): WebsiteJob[] | undefined {
  if (!object(v) || !Array.isArray(v.jobs) || v.jobs.length > 20) return undefined;
  const jobs = v.jobs.map(parseJob);
  return jobs.some((job) => !job) ? undefined : jobs as WebsiteJob[];
}

// ---- Errors -----------------------------------------------------------------

// message is what happened; detail is why (the server's problem detail when it
// sent one); next is what the person can do; technical goes under
// "Technical details".
export class WordPressApiError extends Error {
  constructor(
    public readonly status: number,
    what: string,
    public readonly detail: string,
    public readonly next: string,
    public readonly technical: string,
    // The problem the server answered, for a caller that reads more of it
    // (a move's certificate to confirm).
    public readonly problem: Record<string, unknown> = {},
  ) { super(what); this.name = "WordPressApiError"; }
  // The name every other client gives it, for the shared useRead.
  get why(): string { return this.detail; }
}

// move is a step of Move a website here: its page offers Try again, and the
// server sends the next step for each failure of the old server. copy is a
// website made as a test copy of another.
export type Operation = "create" | "copy" | "read" | "list" | "move";

const whatFailed: Record<Operation, string> = {
  create: "The website was not created.",
  copy: "No test copy was made.",
  read: "The setup progress could not be loaded.",
  list: "Recent website setups could not be loaded.",
  move: "The move did not go ahead.",
};

// Server text is shown as text. Keep it short and on one line.
function serverText(v: unknown, limit = 500): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// What to do when a step of a move fails and the server named no next step.
function explainMove(status: number, detail: string): { why: string; next: string } {
  const again = "then press Try again.";
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: `Sign in again, ${again}` };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: `Reload the page, sign in if asked, ${again}` };
    case 404: return { why: detail || "That connection to the old server or that move is not known any more.", next: "Start again from Move a website here." };
    case 409: case 422: return { why: detail || "The server refused this step.", next: `Do what the message says, ${again}` };
    case 429: return { why: detail || "Too many requests in a short time.", next: `Wait a minute, ${again}` };
    // The panel names what went wrong on the old server itself (422). These
    // two come from a proxy in front of the panel that did not wait for it.
    case 502: case 504: return { why: detail || `A proxy in front of this panel did not get its answer in time (HTTP ${status}). The old server may be slow to answer, or not reachable.`, next: `Check the old server's address and port, and that its firewall accepts connections from this server, ${again}` };
    case 503: return { why: detail || "The part of this server that moves websites is not available right now.", next: `Check that the Sifruno services are running, ${again}` };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: `Check the Sifruno service log, ${again}` };
  }
}

// The button that starts a test copy (websites/TestCopySection.tsx).
export const copyButton = "Make the test copy";

function explain(operation: Operation, status: number, detail: string): { why: string; next: string } {
  if (operation === "move") return explainMove(status, detail);
  const read = operation !== "create" && operation !== "copy";
  const press = operation === "copy" ? copyButton : "Create website";
  const keepsRunning = read ? " The setup keeps running on the server." : "";
  // The server's detail is the reason whenever it sent one.
  const versions = "Reload the page and try again. If it happens again, the panel and the server may be different versions.";
  switch (status) {
    case 400: return { why: detail || "The server could not read the request.", next: versions };
    case 401: return { why: "Your sign-in has ended.", next: read ? `Sign in again to see the progress.${keepsRunning}` : operation === "copy" ? "Sign in again, then make the test copy again." : "Sign in again, then press Create website. Your entries are kept." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: if (operation === "copy") return { why: detail || "The website is not on this server any more.", next: "Open Websites and choose the website again." };
      return { why: detail || "The address may be wrong, or the setup record was removed.", next: "Check the address, or start again from New website." };
    case 409: return { why: detail || "Another website is being created right now, or this domain is already in use.", next: "Do what the message above says, then try again." };
    case 413: return { why: detail || "The request was too large for the server.", next: "Shorten the site title or the password, then try again." };
    case 415: return { why: detail || "The server did not accept the request format.", next: versions };
    case 422: return { why: detail || "The server did not accept one of the values.", next: `Fix the value the message names, then press ${press} again.` };
    case 429: return { why: detail || "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return { why: detail || "The part of the server that creates accounts or databases is not available right now.", next: `Try again in a minute. If it keeps failing, check the Sifruno services and this server's website setup.${keepsRunning}` };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: `Try again. If it keeps failing, check the Sifruno service log.${keepsRunning}` };
  }
}

// ---- Requests ---------------------------------------------------------------

// what, when given, is what failed in the caller's own words (a migration's
// step); otherwise the operation's.
export interface RequestOptions { method?: "GET" | "POST"; body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal; what?: string }

export async function request(operation: Operation, url: string, options: RequestOptions): Promise<unknown> {
  const failed = options.what ?? whatFailed[operation];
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
        const next = operation === "move" ? "Check that the old server answers, then press Try again."
          : operation === "create" || operation === "copy"
          ? "Wait a minute, then try again. If the domain is reported as in use, the first try worked."
          : "This page tries again by itself. The setup keeps running on the server.";
        throw new WordPressApiError(0, options.what ?? (operation === "create" ? "The panel could not confirm the new website." : operation === "copy" ? "The panel could not confirm the test copy." : whatFailed[operation]), `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`);
      }
      throw new WordPressApiError(0, failed, options.signal?.aborted ? "The request was cancelled." : "The panel could not reach its server.", "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${options.signal?.aborted ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) throw problemError(operation, response.status, value, failed, where);
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

// problemError explains a refused request from its problem body. A move's
// failure carries its own next step and, apart from it, what the old server
// printed (technical), shown under Technical details.
export function problemError(operation: Operation, status: number, value: unknown, failed: string, where: string): WordPressApiError {
  const problem = object(value) ? value : {};
  const detail = serverText(problem.detail);
  const title = serverText(problem.title, 100);
  const explained = explain(operation, status, detail);
  const next = serverText(problem.next) || explained.next;
  const technical = serverText(problem.technical, 1100);
  return new WordPressApiError(status, failed, explained.why, next, `${where} returned HTTP ${status}${title ? ` (${title})` : ""}${technical ? `\n${technical}` : ""}`, problem);
}

// The form's field the server says a refusal is about ("body.domain"), if any.
export function refusedField(error: unknown): string | undefined {
  if (!(error instanceof WordPressApiError) || (error.status !== 409 && error.status !== 422)) return undefined;
  const { errors } = error.problem;
  const location = Array.isArray(errors) && errors.length === 1 && object(errors[0]) ? errors[0].location : undefined;
  return text(location) && location.startsWith("body.") ? location.slice("body.".length) : undefined;
}

const unexpected = (operation: Operation, where: string) =>
  new WordPressApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the website job contract`);

// The CSRF token comes from the current session, as for every other change
// the panel makes.
export async function csrfToken(signal?: AbortSignal, operation: "create" | "copy" = "create"): Promise<string> {
  const ended = (technical: string) => {
    const { why, next } = explain(operation, 401, "");
    return new WordPressApiError(401, whatFailed[operation], why, next, technical);
  };
  let value: unknown;
  try {
    value = await request(operation, "/api/v1/session", { timeoutMs: readTimeoutMs, signal });
  } catch (error) {
    if (error instanceof WordPressApiError && error.status === 401) throw ended("GET /api/v1/session returned HTTP 401");
    throw error;
  }
  if (!validSession(value)) throw unexpected(operation, "GET /api/v1/session");
  if (!value.authenticated) throw ended("GET /api/v1/session: not signed in");
  return value.csrf_token;
}

// Older servers accept only the original fields and already use this default.
function quotaForRequest(value?: string): number | undefined {
  const mib = Number(value || defaultQuotaMiB);
  return mib === defaultQuotaMiB ? undefined : mib;
}

// options.plan is a plan's ID: it sets the disk limit and the other limits,
// so no quota_mib goes with it. options.customer is the customer a reseller
// makes the website for.
export interface CreateOptions { signal?: AbortSignal; plan?: string; customer?: string }
const extras = (options: CreateOptions, quota?: string) => ({
  ...(options.plan ? { plan: options.plan } : { quota_mib: quotaForRequest(quota) }), ...(options.customer ? { customer: options.customer } : {}),
});

// create sends one website. A busy server can start the setup and still answer
// too late, so after a timeout the setup it runs for that domain is the answer.
async function create(url: string, kind: WebsiteJob["kind"], body: { domain: string }, csrf: string, signal?: AbortSignal, operation: "create" | "copy" = "create"): Promise<WebsiteJob> {
  let job: WebsiteJob | undefined;
  try {
    job = parseJobResponse(await request(operation, url, { method: "POST", body, csrf, timeoutMs: createTimeoutMs, signal }));
  } catch (error) {
    if (!(error instanceof WordPressApiError) || error.status !== 0 || signal?.aborted) throw error;
    const jobs = await listWebsiteJobs({ signal }).catch(() => []);
    job = jobs.find((found) => found.domain === body.domain && found.kind === kind && found.state === "running");
    if (!job) throw error;
  }
  if (!job || job.domain !== body.domain || job.kind !== kind) throw unexpected(operation, `POST ${url}`);
  return job;
}

// createTestCopy starts a test copy of a WordPress website on a domain of its
// own; all else comes from the website. revision is the website's, as the page
// read it.
export async function createTestCopy(source: { account_id: string; revision: number }, domain: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteJob> {
  const wrong = checkDomain(domain);
  if (wrong) throw new WordPressApiError(422, whatFailed.copy, wrong, `Fix the domain, then press ${copyButton} again.`, "not sent: domain failed the panel's checks", { errors: [{ location: "body.domain" }] });
  const csrf = await csrfToken(options.signal, "copy");
  const body = { domain, expected_revision: source.revision };
  return create(`/api/v1/websites/sites/${source.account_id}/copy`, "wordpress", body, csrf, options.signal, "copy");
}

export async function createWordPressSite(input: WordPressInput, options: CreateOptions = {}): Promise<WebsiteJob> {
  const problems = checkWordPressInput(input);
  const fields = Object.keys(problems) as WordPressField[];
  if (fields.length) throw new WordPressApiError(422, whatFailed.create, problems[fields[0]] ?? "", "Fix the marked fields, then press Create website again.", `not sent: ${fields.join(", ")} failed the panel's checks`);
  const csrf = await csrfToken(options.signal);
  // The title is sent trimmed, as the server would store it.
  const body = { domain: input.domain, title: input.title.trim(), admin_user: input.admin_user, admin_email: input.admin_email, admin_password: input.admin_password,
    php_version: input.php_version, ...extras(options, input.quota_mib) };
  return create("/api/v1/websites/wordpress", "wordpress", body, csrf, options.signal);
}

export async function createPhpSite(input: PhpSiteInput, options: CreateOptions = {}): Promise<WebsiteJob> {
  const problems = checkPhpSiteInput(input);
  const fields = Object.keys(problems) as PhpSiteField[];
  if (fields.length) throw new WordPressApiError(422, whatFailed.create, problems[fields[0]] ?? "", "Fix the marked fields, then press Create website again.", `not sent: ${fields.join(", ")} failed the panel's checks`);
  const csrf = await csrfToken(options.signal);
  // Send the password only with a database.
  const database = input.database === "create" ? "create" : "none";
  const body = { domain: input.domain, php_version: input.php_version, database, database_password: database === "create" ? input.database_password : "", ...extras(options, input.quota_mib) };
  return create("/api/v1/websites/php", "php", body, csrf, options.signal);
}

const appId = (v: unknown): v is string => text(v) && /^[a-z]{1,32}$/.test(v);
const size = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) > 0;

export function parseApps(v: unknown): ListedApp[] | undefined {
  if (!object(v) || !Array.isArray(v.apps) || v.apps.length < 1 || v.apps.length > 20) return undefined;
  const apps = v.apps.map((a: unknown): ListedApp | undefined => {
    if (!object(a) || !appId(a.id) || !text(a.name) || !a.name || !text(a.maker) || !text(a.about) || !text(a.version) || !versionList(a.php_versions) || a.php_versions.length === 0 || !size(a.min_disk_mib) || !size(a.min_memory_mib) || !size(a.admin_user_min) || !size(a.admin_user_max) || typeof a.site_name !== "boolean") return undefined;
    return { id: a.id, name: a.name, maker: a.maker, about: a.about, version: a.version, php_versions: [...a.php_versions], min_disk_mib: a.min_disk_mib, min_memory_mib: a.min_memory_mib, admin_user_min: a.admin_user_min, admin_user_max: a.admin_user_max, site_name: a.site_name };
  });
  return apps.some((a) => !a) ? undefined : apps as ListedApp[];
}

export async function getWebsiteApps(options: { signal?: AbortSignal } = {}): Promise<ListedApp[]> {
  const url = "/api/v1/websites/apps";
  const apps = parseApps(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal, what: "The list of apps could not be loaded." }));
  if (!apps) throw unexpected("read", `GET ${url}`);
  return apps;
}

// The fields' checks for one app: its disk floor, its PHP versions, how long
// its admin's name may be, and a site name only where it asks for one.
export function appChecks(app: ListedApp | undefined): Record<WordPressField, (value: string) => string | undefined> {
  if (!app) return fieldChecks;
  const least = Math.max(defaultQuotaMiB, app.min_disk_mib);
  return {
    ...fieldChecks,
    title: app.site_name ? checkTitle : () => undefined,
    admin_user: (value) => !value ? `Enter a username for the ${app.name} admin.`
      : value.length < app.admin_user_min || value.length > app.admin_user_max ? `${app.name} takes a username of ${app.admin_user_min} to ${app.admin_user_max} characters.`
        : value.startsWith(".") ? "Start with a letter, a digit, or one of _ @" : checkAdminUser(value),
    php_version: (value) => app.php_versions.includes(value) ? undefined : `${app.name} needs PHP ${app.php_versions.join(" or ")}.`,
    quota_mib: (value) => checkQuotaMiB(value) ?? (value && Number(value) < least ? `${app.name} needs at least ${least} MB.` : undefined),
  };
}

export async function createAppSite(input: AppSiteInput, app: ListedApp, options: CreateOptions = {}): Promise<WebsiteJob> {
  const checks = appChecks(app);
  const fields = (Object.keys(checks) as WordPressField[]).filter((field) => checks[field](fieldValue(field, input[field])));
  if (fields.length) throw new WordPressApiError(422, whatFailed.create, checks[fields[0]](fieldValue(fields[0], input[fields[0]])) ?? "", "Fix the marked fields, then press Create website again.", `not sent: ${fields.join(", ")} failed the panel's checks`);
  const csrf = await csrfToken(options.signal);
  // A blank disk limit is left out, so the server gives the app its minimum.
  const body = { domain: input.domain, app: app.id, title: app.site_name ? input.title.trim() : "", admin_user: input.admin_user, admin_email: input.admin_email, admin_password: input.admin_password,
    php_version: input.php_version, ...extras(options, input.quota_mib) };
  return create("/api/v1/websites/apps", "app", body, csrf, options.signal);
}

export async function getWebsiteJob(id: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteJob> {
  if (!validJobId(id)) throw new WordPressApiError(404, whatFailed.read, "This address does not point to a website setup.", "Check the address, or start again from New website.", "job id is not 32 lowercase hex characters; nothing was sent");
  const url = `/api/v1/websites/jobs/${id}`;
  const job = parseJobResponse(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!job || job.id !== id) throw unexpected("read", `GET ${url}`);
  return job;
}

// The PHP versions this server has, those it can still install, and the
// one an install is running for ("" when none, or when its account
// service did not say).
export interface PhpStatus { installed: string[]; installable: string[]; installing: string }

const versionList = (v: unknown): v is string[] => Array.isArray(v) && v.length <= 20 && v.every(phpVersion);

export function parsePhpStatus(v: unknown): PhpStatus | undefined {
  if (!object(v) || !versionList(v.installed) || !versionList(v.installable) || !(v.installing === undefined || v.installing === "" || phpVersion(v.installing))) return undefined;
  return { installed: [...v.installed], installable: [...v.installable], installing: (v.installing as string | undefined) ?? "" };
}

const phpStatusUnread = "The installed PHP versions could not be read.";

export async function getPhpStatus(options: { signal?: AbortSignal } = {}): Promise<PhpStatus> {
  const url = "/api/v1/websites/php-versions";
  const status = parsePhpStatus(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal, what: phpStatusUnread }));
  if (!status) throw new WordPressApiError(0, phpStatusUnread, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `GET ${url}: response did not match the PHP versions contract`);
  return status;
}

export async function listWebsiteJobs(options: { signal?: AbortSignal } = {}): Promise<WebsiteJob[]> {
  const url = "/api/v1/websites/jobs";
  const jobs = parseJobList(await request("list", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!jobs) throw unexpected("list", `GET ${url}`);
  return jobs;
}

// Counts for the progress bar: finished steps out of all steps.
export function jobProgress(job: WebsiteJob): { done: number; total: number } {
  return { done: job.steps.filter((step) => step.state === "done" || step.state === "skipped").length, total: job.steps.length };
}

// The site uses https when the server made its links https (for WordPress,
// the address it was installed with). parseResult has already checked that
// each link is http or https; a PHP site has no admin link.
export function usesHttps(result: JobResult): boolean {
  return [result.url, result.admin_url].filter(Boolean).every((link) => new URL(link).protocol === "https:");
}

// Why a finished site uses http: the "ssl" step's message when that step was
// skipped. Empty for a job from before the step existed.
export function httpReason(job: WebsiteJob): string {
  const step = job.steps.find((s) => s.name === "ssl");
  return step?.state === "skipped" ? step.message : "";
}

// The certificate authority's own answer behind httpReason, for Technical
// details. Empty when the step has none.
export function httpReasonDetail(job: WebsiteJob): string {
  const step = job.steps.find((s) => s.name === "ssl");
  return step?.state === "skipped" ? step.technical : "";
}
