// The notice an admin writes to every customer (GET and POST
// /api/v1/customer-notice): a customer reads it in its own panel while it is
// shown, an admin writes it on Settings, under Notice to customers. The
// text's rules are the admin note's (website-note.ts), which are the
// server's (internal/customernotice Clean). The server stays the authority:
// it gives a customer only a notice that is shown now. Pure pieces and the
// two requests; no React.

import { cleanNote, noteLimit, noteProblem } from "./website-note";

// text "": there is none. until "": it stays until an admin takes it down.
// shown false with a text: it has ended, which only an admin is told.
export interface CustomerNotice { text: string; until: string; shown: boolean; changed_at?: string; changed_by?: string; revision: number }

export const noticeURL = "/api/v1/customer-notice";
export const readRoute = "GET /api/v1/customer-notice";
export const saveRoute = "POST /api/v1/customer-notice";
export const noticeLimit = noteLimit;

// ---- How long it stays --------------------------------------------------------

// keep: as it was saved, for a notice that is shown until a set time.
export type Stay = "keep" | "1" | "3" | "7" | "30" | "always";
const stayLabels: Record<Exclude<Stay, "keep">, string> = { 1: "1 day", 3: "3 days", 7: "1 week", 30: "30 days", always: "Until I take it down" };
const day = 24 * 60 * 60 * 1000;

const keeps = (notice: CustomerNotice | undefined) => Boolean(notice?.shown && notice.until);

// The choices for this notice; when is the saved end, already in words.
export function stayChoices(notice: CustomerNotice | undefined, when: string): { value: Stay; label: string }[] {
  const days = (["1", "3", "7", "30", "always"] as const).map((value) => ({ value, label: stayLabels[value] }));
  return keeps(notice) ? [{ value: "keep", label: `Until ${when}, as now` }, ...days] : days;
}

// What the form starts with: what is saved, or three days, so a notice that
// is forgotten goes away by itself.
export function firstStay(notice: CustomerNotice | undefined): Stay {
  if (keeps(notice)) return "keep";
  return notice?.shown ? "always" : "3";
}

// When it ends, as a save sends it.
export function untilFor(stay: Stay, notice: CustomerNotice | undefined, now: number): string {
  if (stay === "keep") return notice?.until ?? "";
  return stay === "always" ? "" : new Date(now + Number(stay) * day).toISOString().replace(/\.\d+Z$/, "Z");
}

// ---- Words --------------------------------------------------------------------

// What is wrong with the text, "" when it can be sent.
export function noticeProblem(raw: string): string {
  return noteProblem(raw, "The notice") || (cleanNote(raw) === "" ? "Write the notice first." : "");
}

// What customers see now, for the admin; when is a time already in words.
export function noticeState(notice: CustomerNotice, when: string): string {
  if (!notice.text) return "There is none now.";
  if (!notice.shown) return `It ended on ${when}. Customers no longer see it.`;
  return notice.until ? `Customers see it until ${when}.` : "Customers see it until you take it down.";
}

// Who wrote it, which customers are not told.
export function noticeWritten(notice: CustomerNotice): string {
  if (!notice.text) return "";
  return notice.changed_by ? `Written by ${notice.changed_by}.` : "Written with the access key.";
}

// ---- Reading the server's answer ------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const time = (v: unknown): v is string => text(v) && v.length <= 40 && !Number.isNaN(Date.parse(v));

export function parseCustomerNotice(v: unknown): CustomerNotice | undefined {
  if (!object(v) || !text(v.text) || v.text.length > noticeLimit * 2 || typeof v.shown !== "boolean") return undefined;
  if (v.until !== "" && !time(v.until)) return undefined;
  if (v.changed_at !== undefined && !time(v.changed_at)) return undefined;
  if (v.changed_by !== undefined && (!text(v.changed_by) || v.changed_by.length > 200)) return undefined;
  if (!Number.isSafeInteger(v.revision) || (v.revision as number) < 0) return undefined;
  return { text: v.text, until: v.until as string, shown: v.shown, revision: v.revision as number,
    ...(v.changed_at !== undefined ? { changed_at: v.changed_at as string } : {}), ...(v.changed_by ? { changed_by: v.changed_by as string } : {}) };
}

// ---- Errors ---------------------------------------------------------------------

export type Operation = "read" | "save" | "remove";
export const whatFailed: Record<Operation, string> = {
  read: "The notice could not be loaded.",
  save: "The notice was not saved.",
  remove: "The notice was not taken down.",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". stale: someone saved it since.
export class CustomerNoticeError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly stale: boolean;
  constructor(status: number, what: string, why: string, next: string, technical: string) {
    super(what);
    this.name = "CustomerNoticeError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.stale = status === 409;
  }
}

function serverText(v: unknown, limit: number): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

function explain(operation: Operation, status: number, detail: string): { why: string; next: string } {
  const again = operation === "save" ? "save again" : "try again";
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: operation === "save" ? "Sign in again, then save again. What you wrote is still in the form until you leave the page." : "Sign in again." };
    case 403: return { why: detail || "Only an admin of this server can write to its customers.", next: "Reload the page, sign in as an admin if asked, and try again." };
    case 409: return { why: "Someone changed it after this page loaded it.", next: "Load what is saved now, then make your change again." };
    case 413: case 422: return { why: detail || "The server did not accept it.", next: `Put right what the message says, then ${again}.` };
    case 429: return { why: "Too many requests in a short time.", next: `Wait a minute, then ${again}.` };
    // A damaged file: the server's own sentence says what to do about it.
    case 503: return /out of the way/.test(detail) ? { why: detail, next: "" } : { why: detail || "The panel cannot keep the notice right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno service log." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

// ---- Requests ---------------------------------------------------------------------

export const timeoutMs = 20000;

async function request(operation: Operation, options: { body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<CustomerNotice> {
  const sent = operation !== "read";
  const method = sent ? "POST" : "GET";
  const where = `${method} ${noticeURL}`;
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(noticeURL, {
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const what = sent ? "The panel could not confirm the change." : whatFailed.read;
      const next = sent ? "Reload the page to see what customers see now." : "Check that Sifruno is running and this computer is online, then try again.";
      const seconds = Math.round(timeoutMs / 1000);
      if (timedOut) throw new CustomerNoticeError(0, what, `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new CustomerNoticeError(0, what, cancelled ? "The request was cancelled." : "The panel could not reach its server.", next, `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
      const technical = serverText(first.message, 600);
      const { why, next } = explain(operation, response.status, serverText(problem.detail, 900));
      throw new CustomerNoticeError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${technical ? `; ${technical}` : ""}`);
    }
    const notice = parseCustomerNotice(value);
    if (!notice) throw new CustomerNoticeError(0, sent ? "The panel could not confirm the change." : whatFailed.read, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the customer notice contract`);
    return notice;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

export const getCustomerNotice = (options: { signal?: AbortSignal } = {}) => request("read", options);

// Writes the notice over expectedRevision; nothing is sent when the text
// fails the checks or there is no CSRF value.
export async function saveCustomerNotice(raw: string, until: string, expectedRevision: number, csrf: string, options: { signal?: AbortSignal } = {}): Promise<CustomerNotice> {
  const wrong = noticeProblem(raw);
  if (wrong) throw new CustomerNoticeError(422, whatFailed.save, wrong, "Put it right, then save again.", "not sent: the text failed the panel's check");
  if (!csrf) throw new CustomerNoticeError(401, whatFailed.save, "Your sign-in has ended.", "Sign in again, then save again.", "not sent: no session");
  return request("save", { body: { text: cleanNote(raw), until, expected_revision: expectedRevision }, csrf, signal: options.signal });
}

export async function removeCustomerNotice(expectedRevision: number, csrf: string, options: { signal?: AbortSignal } = {}): Promise<CustomerNotice> {
  if (!csrf) throw new CustomerNoticeError(401, whatFailed.remove, "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
  return request("remove", { body: { text: "", until: "", expected_revision: expectedRevision }, csrf, signal: options.signal });
}
