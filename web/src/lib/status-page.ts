// The status page: what anyone reads at /status without signing in
// (GET /api/v1/status-page), and what an admin changes on Settings, under
// Status page (/api/v1/status-page/settings and /messages). While the page is
// off, the server answers for it as for an address that does not exist, and
// so does the panel (StatusRoute.tsx). A group the server sends in a form
// this file does not know is not known here either, never working. Pure
// pieces and the requests; no React.

import { cleanNote, noteLimit, noteProblem } from "./website-note";

// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

export type GroupState = "works" | "problem" | "unknown";
export interface Group { id: string; state: GroupState; since?: string }
export type MessageKind = "problem" | "maintenance";
// planned, now and over are maintenance's; over: past its end, not closed.
export type MessageState = "open" | "planned" | "now" | "over" | "closed";
export interface MessageText { at: string; text: string }
export interface Message { id?: string; kind: MessageKind; state: MessageState; starts?: string; ends?: string; closed_at?: string; texts: MessageText[] }
export interface StatusView { checked_at?: string; groups: Group[]; messages: Message[] }
export interface StatusSettings extends StatusView { enabled: boolean; revision: number }

export const pagePath = "/status";
export const publicURL = "/api/v1/status-page";
export const settingsURL = `${publicURL}/settings`;
export const readRoute = "GET /api/v1/status-page/settings";
export const textLimit = noteLimit;
// How often an open page asks again.
export const refreshMs = 60_000;

// ---- Words ------------------------------------------------------------------

export const groupNames: Readonly<Record<string, string>> = {
  websites: msg("Websites"), email: msg("Email"), databases: msg("Databases"), dns: msg("Domain names (DNS)"), panel: msg("Control panel"),
};
export const stateWords: Readonly<Record<GroupState, string>> = { works: msg("Works"), problem: msg("Has a problem"), unknown: msg("Not known") };
export const stateTones = { works: "success", problem: "danger", unknown: "neutral" } as const;

// The page's first line: the worst of its groups.
export function summaryOf(groups: readonly Group[]): { state: GroupState; words: string } {
  if (groups.some((g) => g.state === "problem")) return { state: "problem", words: groups.length === 1 || groups.every((g) => g.state === "problem") ? msg("There is a problem") : msg("Some services have a problem") };
  if (groups.length === 0 || groups.every((g) => g.state === "unknown")) return { state: "unknown", words: msg("It is not known whether the services work") };
  if (groups.some((g) => g.state === "unknown")) return { state: "unknown", words: msg("Not every service could be checked") };
  return { state: "works", words: msg("All services work") };
}

export const messageTitles: Readonly<Record<MessageState, string>> = {
  open: msg("Problem"), planned: msg("Planned maintenance"), now: msg("Maintenance now"), over: msg("Maintenance"), closed: msg("Maintenance"),
};
export const messageTitle = (m: Message): string => m.kind === "problem" ? messageTitles.open : messageTitles[calledOff(m) ? "planned" : m.state];
export const isFinished = (m: Message): boolean => m.state === "closed" || m.state === "over";
// Maintenance that was closed before it began did not take place.
export const calledOff = (m: Message): boolean => m.kind === "maintenance" && m.state === "closed" && Boolean(m.closed_at && m.starts) && Date.parse(m.closed_at!) < Date.parse(m.starts!);
export const newestFirst = (m: Message): MessageText[] => [...m.texts].reverse();

// The groups when the last request failed: what was known is no longer.
export const noneKnown = (groups: readonly Group[]): Group[] => groups.map(({ id }) => ({ id, state: "unknown" }));

// ---- The address and the times an admin types -------------------------------

// The page's address, when this browser opened the panel at one other people
// can open; "" on the server itself or through a tunnel.
export function pageAddress(origin: string): string {
  let host: string;
  try { host = new URL(origin).hostname; } catch { return ""; }
  return host === "localhost" || host === "[::1]" || /^127\./.test(host) ? "" : origin + pagePath;
}

const two = (n: number) => String(n).padStart(2, "0");
// A moment as a datetime-local field holds it, on this browser's clock.
export const localField = (at: Date): string => `${at.getFullYear()}-${two(at.getMonth() + 1)}-${two(at.getDate())}T${two(at.getHours())}:${two(at.getMinutes())}`;
// And back, as the server takes it; "" for a field that holds no time.
export function fieldTime(value: string): string {
  const at = value ? new Date(value) : undefined;
  return at && !Number.isNaN(at.getTime()) ? at.toISOString().replace(/\.\d+Z$/, "Z") : "";
}
// Maintenance starts at the next full hour and takes one, until changed.
export function firstTimes(now: Date): { starts: string; ends: string } {
  const starts = new Date(now.getTime());
  starts.setMinutes(0, 0, 0);
  starts.setHours(starts.getHours() + 1);
  return { starts: localField(starts), ends: localField(new Date(starts.getTime() + 3_600_000)) };
}

export interface Draft { kind: MessageKind; text: string; starts: string; ends: string }
export type DraftField = "text" | "starts" | "ends";

export function textProblem(raw: string, needed = true): string {
  return noteProblem(raw, "The message") || (needed && cleanNote(raw) === "" ? "Write what customers should know." : "");
}

// What is wrong with the times of maintenance, in the server's words.
export function timeProblems(starts: string, ends: string, now: number): { starts?: string; ends?: string } {
  const from = Date.parse(fieldTime(starts)), to = Date.parse(fieldTime(ends));
  if (Number.isNaN(from)) return { starts: "Maintenance needs the time it starts. Choose one." };
  if (Number.isNaN(to)) return { ends: "Maintenance needs the time it ends. Choose one; you can change it with an update." };
  if (to <= from) return { ends: "The maintenance would end before it starts. Choose a later end." };
  if (to <= now) return { ends: "The time the maintenance ends has passed already. Choose a later one." };
  return {};
}

export function draftProblems(draft: Draft, now: number): Partial<Record<DraftField, string>> {
  const text = textProblem(draft.text);
  return { ...(text ? { text } : {}), ...(draft.kind === "maintenance" ? timeProblems(draft.starts, draft.ends, now) : {}) };
}

// ---- Reading the server's answer --------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const time = (v: unknown): v is string => text(v) && v.length <= 40 && !Number.isNaN(Date.parse(v));
const optional = (v: unknown, check: (v: unknown) => boolean) => v === undefined || check(v);

function parseGroup(v: unknown): Group | undefined {
  if (!object(v) || !text(v.id) || !optional(v.since, time)) return undefined;
  const state: GroupState = v.state === "works" || v.state === "problem" ? v.state : "unknown";
  return { id: v.id, state, ...(v.since !== undefined ? { since: v.since as string } : {}) };
}

function parseMessage(v: unknown): Message | undefined {
  if (!object(v) || (v.kind !== "problem" && v.kind !== "maintenance") || !optional(v.id, text)) return undefined;
  if (!["open", "planned", "now", "over", "closed"].includes(v.state as string)) return undefined;
  if (!optional(v.starts, time) || !optional(v.ends, time) || !optional(v.closed_at, time)) return undefined;
  if (v.kind === "maintenance" && (v.starts === undefined || v.ends === undefined)) return undefined;
  if (!Array.isArray(v.texts) || v.texts.length === 0 || !v.texts.every((entry) => object(entry) && time(entry.at) && text(entry.text) && entry.text.length <= textLimit * 2)) return undefined;
  const out: Message = { kind: v.kind, state: v.state as MessageState, texts: (v.texts as MessageText[]).map(({ at, text: words }) => ({ at, text: words })) };
  for (const key of ["id", "starts", "ends", "closed_at"] as const) if (v[key] !== undefined) out[key] = v[key] as string;
  return out;
}

export function parseStatus(v: unknown): StatusView | undefined {
  if (!object(v) || !Array.isArray(v.groups) || !Array.isArray(v.messages) || !optional(v.checked_at, time)) return undefined;
  const groups = v.groups.map(parseGroup), messages = v.messages.map(parseMessage);
  if (groups.includes(undefined) || messages.includes(undefined)) return undefined;
  // A group with a name this panel does not have is left out.
  return { groups: (groups as Group[]).filter((g) => Object.hasOwn(groupNames, g.id)), messages: messages as Message[], ...(v.checked_at !== undefined ? { checked_at: v.checked_at as string } : {}) };
}

export function parseStatusSettings(v: unknown): StatusSettings | undefined {
  const view = parseStatus(v);
  if (!view || !object(v) || typeof v.enabled !== "boolean" || !Number.isSafeInteger(v.revision) || (v.revision as number) < 0) return undefined;
  if (view.messages.some((m) => !m.id)) return undefined;
  return { ...view, enabled: v.enabled, revision: v.revision as number };
}

// ---- The page's own request -------------------------------------------------

export const timeoutMs = 20_000;

// off: there is no page here, as far as anyone can tell.
export type StatusRead = { view: StatusView } | { off: true } | { failed: "unreachable" | "busy" | "broken" };

// Without the session's cookie: a visitor's page is the same for everyone.
export async function readStatus(signal?: AbortSignal): Promise<StatusRead> {
  let response: Response;
  const limit = AbortSignal.timeout(timeoutMs);
  try {
    response = await fetch(publicURL, { credentials: "omit", cache: "no-store", headers: { Accept: "application/json" }, signal: signal ? AbortSignal.any([signal, limit]) : limit });
  } catch { return { failed: "unreachable" }; }
  if (response.status === 401 || response.status === 404) return { off: true };
  if (response.status === 429) return { failed: "busy" };
  const view = response.ok ? parseStatus(await response.json().catch(() => undefined)) : undefined;
  return view ? { view } : { failed: "broken" };
}

// ---- Errors on Settings -------------------------------------------------------

export type Operation = "read" | "switch" | "write" | "update" | "close" | "remove";
export const whatFailed: Record<Operation, string> = {
  read: "The status page's settings could not be loaded.",
  switch: "The status page was not turned on or off.",
  write: "The message was not put on the status page.",
  update: "The update was not saved.",
  close: "The message was not closed.",
  remove: "The message was not removed.",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". stale: the page changed since it was loaded.
// field: the field the server refused.
export class StatusPageError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly stale: boolean;
  readonly field?: DraftField;
  constructor(status: number, what: string, why: string, next: string, technical: string, field?: DraftField) {
    super(what);
    this.name = "StatusPageError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.stale = status === 409 || status === 404;
    if (field) this.field = field;
  }
}

const clean = (v: unknown, limit: number): string => text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";

function explain(status: number, detail: string): { why: string; next: string } {
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again. What you wrote is still in the form until you leave the page." };
    case 403: return { why: detail || "Only an admin of this server can change the status page.", next: "Reload the page, sign in as an admin if asked, and try again." };
    // The server's own sentence says what to do next, and the button does it.
    case 404: case 409: return detail ? { why: detail, next: "" } : { why: "Another admin changed the status page after this page loaded it.", next: "Load what is saved now, then make your change again." };
    case 413: case 422: return { why: detail || "The server did not accept it.", next: "Put right what the message says, then try again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    // A damaged file: the server's own sentence says what to do about it.
    case 503: return /out of the way/.test(detail) ? { why: detail, next: "" } : { why: detail || "The panel cannot keep the status page right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno service log." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

// ---- Requests from Settings ---------------------------------------------------

async function request(operation: Operation, url: string, options: { body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<StatusSettings> {
  const sent = operation !== "read";
  const where = `${sent ? "POST" : "GET"} ${url}`;
  if (sent && !options.csrf) throw new StatusPageError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
  const limit = AbortSignal.timeout(timeoutMs);
  let response: Response;
  try {
    response = await fetch(url, {
      method: sent ? "POST" : "GET", credentials: "same-origin", cache: "no-store", signal: options.signal ? AbortSignal.any([options.signal, limit]) : limit,
      headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json", "X-CSRF-Token": options.csrf ?? "" } : {}) },
      ...(sent ? { body: JSON.stringify(options.body) } : {}),
    });
  } catch {
    throw new StatusPageError(0, sent ? "The panel could not confirm the change." : whatFailed.read,
      limit.aborted ? `The server did not answer within ${timeoutMs / 1000} seconds.` : "The panel could not reach its server.",
      sent ? "Reload the page to see what is saved." : "Check that Sifruno is running and this computer is online, then try again.",
      `${where}: ${limit.aborted ? "no answer in time" : options.signal?.aborted ? "cancelled" : "network error"}`);
  }
  const value: unknown = await response.json().catch(() => undefined);
  if (!response.ok) {
    const problem = object(value) ? value : {};
    const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
    const { why, next } = explain(response.status, clean(problem.detail, 900));
    const technical = clean(first.message, 600);
    const field = (["text", "starts", "ends"] as const).find((name) => first.location === `body.${name}`);
    throw new StatusPageError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${technical ? `; ${technical}` : ""}`, field);
  }
  const settings = parseStatusSettings(value);
  if (!settings) throw new StatusPageError(0, sent ? "The panel could not confirm the change." : whatFailed.read, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the status page contract`);
  return settings;
}

export const getStatusSettings = (options: { signal?: AbortSignal } = {}) => request("read", settingsURL, options);

export const switchStatusPage = (enabled: boolean, revision: number, csrf: string) =>
  request("switch", settingsURL, { body: { enabled, expected_revision: revision }, csrf });

export const writeMessage = (draft: Draft, revision: number, csrf: string) =>
  request("write", `${publicURL}/messages`, { body: { kind: draft.kind, text: cleanNote(draft.text), ...(draft.kind === "maintenance" ? { starts: fieldTime(draft.starts), ends: fieldTime(draft.ends) } : {}), expected_revision: revision }, csrf });

// ends "": the maintenance keeps the end it has.
export const updateMessage = (id: string, words: string, ends: string, revision: number, csrf: string) =>
  request("update", `${publicURL}/messages/update`, { body: { id, text: cleanNote(words), ...(ends ? { ends } : {}), expected_revision: revision }, csrf });

export const closeMessage = (id: string, words: string, revision: number, csrf: string) =>
  request("close", `${publicURL}/messages/close`, { body: { id, ...(cleanNote(words) ? { text: cleanNote(words) } : {}), expected_revision: revision }, csrf });

export const removeMessage = (id: string, revision: number, csrf: string) =>
  request("remove", `${publicURL}/messages/remove`, { body: { id, expected_revision: revision }, csrf });
