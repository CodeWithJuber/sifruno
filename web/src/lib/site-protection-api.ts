import { validSession } from "./sites-api";

// Client for a website's Protection page: the folders that ask a visitor for
// a user name and a password, and the addresses the website refuses. The
// server alone says what a folder, a name or an address may be
// (internal/hostaccounts/protection.go) and answers with the field each
// problem is about, so the form shows it there; here only an empty field is
// found before anything is sent. A password is sent once, in a POST body, and
// is never logged, stored or put in an error.

export interface ProtectedFolder { path: string; users: string[] }
// One IPv4 address, or a network such as 203.0.113.0/24.
export interface BlockedAddress { address: string; note: string }
// A rule that came with the website's own files. file names the .htaccess
// file the website has now; a rule without one came with the move.
export interface FileRule { path: string; rule: string; file?: string }
export interface SiteProtection {
  account_id: string;
  // The hosting account's revision: a change sends it back.
  revision: number;
  folders: ProtectedFolder[];
  blocked: BlockedAddress[];
  file_rules: FileRule[];
  // An app in a container answers for the website, so no visitor reaches its
  // folders. Blocked addresses hold.
  container: boolean;
  folders_left: number;
  users_left: number;
  blocked_left: number;
  // The address the panel sees this browser at, when a website here would.
  your_address?: string;
}

export type ProtectionChange =
  | { change: "protect_folder" | "add_user" | "set_password"; folder: string; user: string; password: string }
  | { change: "remove_user"; folder: string; user: string }
  | { change: "unprotect_folder"; folder: string }
  | { change: "block_address"; address: string; note?: string; confirm_own_address?: true }
  | { change: "unblock_address"; address: string };
export type ChangeName = ProtectionChange["change"];
// What a problem can be about. confirm_own_address is no field of the form:
// the server asks before a person blocks the address it uses now.
export type ProtectionField = "folder" | "user" | "password" | "address" | "note" | "confirm_own_address";
export type FieldProblems = Partial<Record<ProtectionField, string>>;

export const protectionRoutes = {
  read: "GET /api/v1/websites/sites/{account_id}/protection",
  change: "POST /api/v1/websites/sites/{account_id}/protection",
} as const;
export const maxNote = 80;
export const readTimeoutMs = 10000;
// A change runs the web server's config test and reload, for which the server
// waits as long as for a domain (site-domains-api.ts).
export const actionTimeoutMs = 11.5 * 60 * 1000;

// ---- The form -------------------------------------------------------------------

const missing: Partial<Record<ProtectionField, string>> = {
  folder: "Write the folder's name, such as members or shop/private.",
  user: "Write a user name.",
  password: "Write a password, or generate one.",
  address: "Write an address, such as 203.0.113.7.",
};

// The fields that were left empty.
export function emptyFields(values: FieldProblems): FieldProblems {
  return Object.fromEntries(Object.entries(values).flatMap(([name, value]) => {
    const text = missing[name as ProtectionField];
    return text && !value.trim() ? [[name, text]] : [];
  }));
}

// ---- Reading the server's answers -------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
// Text the server wrote, within reason and without control characters.
const line = (v: unknown, limit: number): v is string => text(v) && v.length <= limit && !/\p{Cc}/u.test(v);
const count = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
const validAccountId = (v: unknown): v is string => text(v) && /^[a-f0-9]{32}$/.test(v);
const ipv4 = /^(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)$/;
const validNetwork = (v: unknown): v is string => text(v) && /^[0-9.]+(?:\/(?:[89]|[12]\d|3[01]))?$/.test(v) && ipv4.test(v.split("/")[0]);
const many = <T>(v: unknown, limit: number, one: (item: unknown) => T | undefined): T[] | undefined => {
  if (!Array.isArray(v) || v.length > limit) return undefined;
  const out = v.map(one);
  return out.includes(undefined) ? undefined : out as T[];
};

export function parseSiteProtection(v: unknown): SiteProtection | undefined {
  if (!object(v) || !validAccountId(v.account_id) || !count(v.revision) || v.revision < 1 || typeof v.container !== "boolean") return undefined;
  const folders = many(v.folders, 1000, (f) => {
    if (!object(f) || !text(f.path) || !/^\/(?:[A-Za-z0-9._@~-]+\/)+$/.test(f.path)) return undefined;
    const users = many(f.users, 1000, (u) => text(u) && /^[A-Za-z0-9._@-]{1,64}$/.test(u) ? u : undefined);
    return users?.length ? { path: f.path, users } : undefined;
  });
  const blocked = many(v.blocked, 1000, (b) => object(b) && validNetwork(b.address) && (b.note === undefined || line(b.note, 400)) ? { address: b.address, note: b.note ?? "" } : undefined);
  const rules = many(v.file_rules, 1000, (r): FileRule | undefined => object(r) && line(r.path, 400) && line(r.rule, 65536) && (r.source === "move" || r.source === "htaccess") && (r.file === undefined || line(r.file, 4096))
    ? { path: r.path, rule: r.rule, ...(r.file ? { file: r.file } : {}) } : undefined);
  if (!folders || !blocked || !rules || !count(v.folders_left) || !count(v.users_left) || !count(v.blocked_left)) return undefined;
  if (v.your_address !== undefined && !(text(v.your_address) && ipv4.test(v.your_address))) return undefined;
  return {
    account_id: v.account_id, revision: v.revision, folders, blocked, file_rules: rules, container: v.container,
    folders_left: v.folders_left, users_left: v.users_left, blocked_left: v.blocked_left, ...(v.your_address ? { your_address: v.your_address } : {}),
  };
}

const fieldNames: readonly ProtectionField[] = ["folder", "user", "password", "address", "note", "confirm_own_address"];

// The fields an error answer names ("body.folder"), each with its sentence.
export function fieldProblems(errors: unknown): FieldProblems {
  const out: FieldProblems = {};
  for (const error of Array.isArray(errors) ? errors as unknown[] : []) {
    if (!object(error) || !text(error.location)) continue;
    const name = fieldNames.find((f) => `body.${f}` === error.location);
    const message = serverText(error.message);
    if (name && message && !out[name]) out[name] = message;
  }
  return out;
}

// ---- Errors -----------------------------------------------------------------------

type Operation = "read" | ChangeName;
export const whatFailed: Record<Operation, string> = {
  read: "The protected folders and blocked addresses could not be loaded.",
  protect_folder: "The folder was not protected.",
  add_user: "The user was not added.",
  set_password: "The password was not changed.",
  remove_user: "The user was not removed.",
  unprotect_folder: "The folder still asks for a password.",
  block_address: "The address was not blocked.",
  unblock_address: "The address is still blocked.",
};
const notConfirmed = "The panel could not confirm the change.";
const seeItNow = "Look at the lists before you try again: the page reads them again now.";
const versions = "Reload the page. If it happens again, the panel and the server may be different versions.";

// message is what happened; why and next are shown under it; technical goes
// under "Technical details"; fields holds what the server said of single
// fields. next is the admin's step. customerNext is set where that step names
// the server: what a customer's own login can do (problemFrom in
// websites/state.ts adds who to ask).
export class SiteProtectionApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly customerNext: string | undefined;
  readonly technical: string;
  readonly fields: FieldProblems;
  constructor(status: number, what: string, why: string, next: string, technical: string, customerNext?: string, fields: FieldProblems = {}) {
    super(what);
    this.name = "SiteProtectionApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext; this.fields = fields;
  }
}

function serverText(v: unknown, limit = 900): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

function explain(change: boolean, status: number, detail: string, fields: FieldProblems): { why: string; next: string; customerNext?: string } {
  // A refusal about one field carries its own next step.
  const said = Object.values(fields)[0];
  if (said && (status === 409 || status === 422)) return { why: said, next: "" };
  switch (status) {
    case 400: case 415: case 422: return { why: detail || "The server could not read the request.", next: versions, customerNext: "Reload the page." };
    case 401: return { why: "Your sign-in has ended.", next: change ? "Sign in again, then try again." : "Sign in again to see this website." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return { why: detail || "That website was not found.", next: "Go back to Websites and choose it again. If it is not listed, it was removed." };
    case 409: return { why: detail || "The website changed after the page read it, or another change to it was still running.", next: change ? seeItNow : "Reload the page." };
    case 429: return { why: detail || "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return { why: detail || "A part of the server that this needs is not available right now.", next: `${change ? seeItNow : "Try again in a minute."} If it keeps failing, check the Sifruno services on this server.`, customerNext: change ? seeItNow : "Try again in a minute." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: change ? seeItNow : "Try again. If it keeps failing, check the Sifruno service log.", customerNext: change ? seeItNow : "Try again." };
  }
}

// ---- Requests ---------------------------------------------------------------------

interface RequestOptions { body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal }

async function request(operation: Operation, url: string, options: RequestOptions): Promise<unknown> {
  const sent = options.body !== undefined;
  const where = `${sent ? "POST" : "GET"} ${url}`;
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
        method: sent ? "POST" : "GET", credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(sent ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const what = sent ? notConfirmed : whatFailed[operation];
      const seconds = Math.round(options.timeoutMs / 1000);
      if (timedOut) throw new SiteProtectionApiError(0, what, `The server did not answer within ${seconds} seconds.`, sent ? seeItNow : "Try again. If it keeps happening, check the server's load.", `${where}: no answer within ${seconds} s`, sent ? seeItNow : "Try again.");
      const cancelled = Boolean(options.signal?.aborted);
      const why = cancelled ? "The request was cancelled." : sent ? "The panel lost its connection to the server before it answered. The change may still finish." : "The panel could not reach its server.";
      throw new SiteProtectionApiError(0, what, why, sent ? seeItNow : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}`, sent ? seeItNow : "Check that this computer is online, then try again.");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const title = serverText(problem.title, 100);
      const fields = fieldProblems(problem.errors);
      // What the server noted for an admin ("account service: …") has no place.
      const note = Array.isArray(problem.errors) && object(problem.errors[0]) && Object.keys(fields).length === 0 ? serverText(problem.errors[0].message, 300) : "";
      const { why, next, customerNext } = explain(sent, response.status, serverText(problem.detail), fields);
      // A 503 can come after the change: it was saved, and only the answer is
      // missing.
      throw new SiteProtectionApiError(response.status, sent && response.status === 503 ? notConfirmed : whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${title ? ` (${title})` : ""}${note ? `; ${note}` : ""}`, customerNext, fields);
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

const path = (accountId: string) => `/api/v1/websites/sites/${accountId}/protection`;
const noWebsite = (operation: Operation) => new SiteProtectionApiError(404, whatFailed[operation], "This address does not point to a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent");

export async function getSiteProtection(accountId: string, options: { signal?: AbortSignal } = {}): Promise<SiteProtection> {
  if (!validAccountId(accountId)) throw noWebsite("read");
  const read = parseSiteProtection(await request("read", path(accountId), { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!read || read.account_id !== accountId) throw new SiteProtectionApiError(0, whatFailed.read, "The server's answer was not in the form the panel expects.", versions, `GET ${path(accountId)}: response did not match the protection contract`, "Reload the page.");
  return read;
}

// The CSRF token comes from the current session. Nothing was sent if this fails.
async function csrfToken(operation: Operation, signal?: AbortSignal): Promise<string> {
  const ended = () => new SiteProtectionApiError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", "GET /api/v1/session: not signed in");
  let value: unknown;
  try {
    value = await request("read", "/api/v1/session", { timeoutMs: readTimeoutMs, signal });
  } catch (error) {
    if (!(error instanceof SiteProtectionApiError)) throw error;
    throw error.status === 401 ? ended() : new SiteProtectionApiError(error.status, whatFailed[operation], error.why, error.next, error.technical, error.customerNext);
  }
  if (!validSession(value)) throw new SiteProtectionApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", versions, "GET /api/v1/session: response did not match the session contract; nothing was changed", "Reload the page.");
  if (!value.authenticated) throw ended();
  return value.csrf_token;
}

// One change. It answers with the protection as it is now.
export async function changeSiteProtection(now: Pick<SiteProtection, "account_id" | "revision">, change: ProtectionChange, options: { signal?: AbortSignal } = {}): Promise<SiteProtection> {
  if (!validAccountId(now.account_id)) throw noWebsite(change.change);
  const csrf = await csrfToken(change.change, options.signal);
  const value = await request(change.change, path(now.account_id), { body: { ...change, expected_revision: now.revision }, csrf, timeoutMs: actionTimeoutMs, signal: options.signal });
  const next = parseSiteProtection(value);
  if (!next || next.account_id !== now.account_id) throw new SiteProtectionApiError(0, notConfirmed, "The server's answer was not in the form the panel expects, so the panel cannot tell whether the change was made.", seeItNow, `POST ${path(now.account_id)}: response did not match the protection contract`, seeItNow);
  return next;
}
