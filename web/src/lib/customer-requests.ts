// What a customer asks its host for about one of its websites, and what the
// host answers: a customer reads and sends its own on the website's Overview
// (/api/v1/websites/sites/{account_id}/requests, request-send and
// request-withdraw), an admin reads and answers every customer's on the page
// Requests (/api/v1/customer-requests), and a reseller those of its own
// customers there (/api/v1/my-customer-requests). The texts' rules are the admin
// note's (website-note.ts), which are the server's (internal/customerrequests
// clean). The server stays the authority: it says who may ask, and gives a
// customer its own requests only. Pure pieces and the requests; no React.

import { cleanNote, noteProblem } from "./website-note";

export type RequestKind = "disk" | "email" | "php" | "other";
export type RequestState = "open" | "done" | "declined";
export type RequestAnswer = Exclude<RequestState, "open">;

export interface WebsiteRequest { id: string; kind: RequestKind; text: string; state: RequestState; sent_at: string; sent_by: string; answered_at?: string; note?: string }
// can_ask false: nobody would read it now, so there is no form. host: the name
// of who reads and answers, "" when there is none to show.
export interface WebsiteRequests { can_ask: boolean; host: string; items: WebsiteRequest[] }
export interface CustomerRequest extends WebsiteRequest { account_id: string; domain: string; customer: string; customer_name: string; customer_there: boolean; customer_reads: boolean; answered_by?: string; email: string; told?: RequestTold; told_why?: string; revision: number }
// How the email to the customer about the answer went.
export type RequestTold = "waiting" | "sent" | "failed" | "unknown";
export interface CustomerRequests { open: number; mail_set: boolean; items: CustomerRequest[] }

export const websiteRequestsRoute = "GET /api/v1/websites/sites/{account_id}/requests";
export const requestSendRoute = "POST /api/v1/websites/sites/{account_id}/request-send";
export const requestsRoute = "GET /api/v1/customer-requests";
export const requestsURL = "/api/v1/customer-requests";
// The same of a reseller's own customers, for its login (mine below).
export const myRequestsRoute = "GET /api/v1/my-customer-requests";
export const myRequestsURL = "/api/v1/my-customer-requests";
const listURL = (mine: boolean) => mine ? myRequestsURL : requestsURL;

export const textLimit = 1000;
export const noteLimit = 500;
// Open requests one customer may have for one website.
export const mostOpen = 3;
// How many answered ones are kept: of all customers, and of one reseller's.
export const mostAnswered = (mine: boolean) => mine ? 100 : 500;

// ---- Words --------------------------------------------------------------------

export const kinds: readonly RequestKind[] = ["disk", "email", "php", "other"];
export const kindWords: Record<RequestKind, string> = {
  disk: "More disk space",
  email: "More mailboxes or mailbox space",
  php: "Another PHP version",
  other: "Something else",
};
// What helps the host to answer at once.
export const kindHint: Record<RequestKind, string> = {
  disk: "If you know, write how much you need and what for.",
  email: "If you know, write how many mailboxes, or which mailbox needs more space.",
  php: "If you know, write which version you need.",
  other: "Your host reads it as you wrote it.",
};
export const noPasswords = "Do not write passwords or keys here.";

export const stateWords: Record<RequestState, string> = { open: "Waiting for an answer", done: "Done", declined: "Declined" };

export const toldWords: Record<RequestTold, string> = {
  waiting: "The email to the customer has not gone out yet.",
  sent: "The customer was emailed that there is an answer.",
  failed: "The email to the customer was not sent.",
  unknown: "It is not known whether the email to the customer was sent.",
};
// Why an answer cannot be emailed, "" when it can. The address is the one on
// the customer's login. The server writes to no reseller's customer.
export function noEmailWhy(list: Pick<CustomerRequests, "mail_set">, request: Pick<CustomerRequest, "customer_reads" | "email">, mine = false): string {
  if (!request.customer_reads) return "";
  if (mine) return "The panel does not email your customers about an answer. If it is urgent, tell this one yourself.";
  if (!list.mail_set) return "No email is sent: no account for outgoing email is saved on Settings, under Alerts.";
  return request.email ? "" : "No email is sent: the login has no email address, or its sign-in is off.";
}
// An email goes out a moment after the answer, so the page looks again for two
// minutes after it first saw one wait without a reason. seen is the page's own,
// by request: the server's clock can be another than the browser's.
export const tellSoon = 2 * 60 * 1000;
export function awaitsEmail(list: CustomerRequests, seen: Map<string, number>, now: number): boolean {
  const waiting = list.items.filter((r) => r.told === "waiting" && !r.told_why);
  for (const r of waiting) if (!seen.has(r.id)) seen.set(r.id, now);
  return waiting.some((r) => now - seen.get(r.id)! < tellSoon);
}
// What to say when the page learns how an email went that it saw wait.
export function emailNews(before: CustomerRequests | undefined, list: CustomerRequests): string {
  return list.items.flatMap((r) => {
    const was = before?.items.find((b) => b.id === r.id);
    return was?.told !== "waiting" || was.told_why || !r.told || (r.told === "waiting" && !r.told_why) ? [] : [[toldWords[r.told], r.told_why].filter(Boolean).join(" ")];
  }).join(" ");
}

// What is wrong with a customer's text, "" when it can be sent. Only
// something else needs words.
export function textProblem(kind: RequestKind, raw: string): string {
  return noteProblem(raw, "The text", textLimit) || (kind === "other" && cleanNote(raw) === "" ? "Write what you need." : "");
}
export const answerProblem = (raw: string): string => noteProblem(raw, "The note", noteLimit);

// The page where the admin changes what is asked for; something else has none.
export const whereToChange: Partial<Record<RequestKind, { label: string; to: "/websites/sites/$accountId/settings" | "/websites/sites/$accountId/email"; hash?: string }>> = {
  disk: { label: "Open disk limit", to: "/websites/sites/$accountId/settings", hash: "disk-limit" },
  email: { label: "Open Email", to: "/websites/sites/$accountId/email" },
  php: { label: "Open PHP version", to: "/websites/sites/$accountId/settings", hash: "php-version" },
};
// A reseller changes the mailboxes itself, as far as the website's plan goes;
// more than that, the disk limit and the PHP version are its host's, whom it
// asks on the same website.
const askYourHost = { label: "Ask your host for it", to: "/websites/sites/$accountId", hash: "ask-host" } as const;
export const whereResellerChanges: Partial<Record<RequestKind, readonly { label: string; to: "/websites/sites/$accountId" | "/websites/sites/$accountId/email"; hash?: string }[]>> = {
  disk: [askYourHost],
  email: [{ label: "Open Email", to: "/websites/sites/$accountId/email" }, askYourHost],
  php: [askYourHost],
};

// The admin's two lists, each newest first, as the server orders them.
export const openRequests = (list: CustomerRequests): CustomerRequest[] => list.items.filter((r) => r.state === "open");
export const answeredRequests = (list: CustomerRequests): CustomerRequest[] => list.items.filter((r) => r.state !== "open").sort((a, b) => Date.parse(b.answered_at ?? "") - Date.parse(a.answered_at ?? ""));

// The list with one request as the server answered it.
export function withAnswer(list: CustomerRequests, answered: CustomerRequest): CustomerRequests {
  const items = list.items.map((r) => r.id === answered.id ? answered : r);
  return { ...list, open: items.filter((r) => r.state === "open").length, items };
}

// ---- Reading the server's answers -----------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, most: number): v is string => typeof v === "string" && v.length <= most;
const time = (v: unknown): v is string => text(v, 40) && !Number.isNaN(Date.parse(v));
const isID = (v: unknown): v is string => typeof v === "string" && /^[a-f0-9]{32}$/.test(v);
const isKind = (v: unknown): v is RequestKind => kinds.includes(v as RequestKind);
const isState = (v: unknown): v is RequestState => typeof v === "string" && Object.hasOwn(stateWords, v);

function parseRequest(v: unknown): WebsiteRequest | undefined {
  if (!object(v) || !isID(v.id) || !isKind(v.kind) || !isState(v.state)) return undefined;
  if (!text(v.text, textLimit * 2) || !time(v.sent_at) || !text(v.sent_by, 200)) return undefined;
  // An answered request says when; an open one has neither a time nor a note.
  if (v.state === "open" ? v.answered_at !== undefined || v.note !== undefined : !time(v.answered_at)) return undefined;
  if (v.note !== undefined && !text(v.note, noteLimit * 2)) return undefined;
  return { id: v.id, kind: v.kind, text: v.text, state: v.state, sent_at: v.sent_at, sent_by: v.sent_by,
    ...(v.answered_at !== undefined ? { answered_at: v.answered_at as string } : {}), ...(v.note ? { note: v.note as string } : {}) };
}

function listOf<T>(v: unknown, one: (item: unknown) => T | undefined): T[] | undefined {
  if (!Array.isArray(v)) return undefined;
  const items = v.map(one);
  return items.includes(undefined) ? undefined : items as T[];
}

export function parseWebsiteRequests(v: unknown): WebsiteRequests | undefined {
  const items = object(v) ? listOf(v.items, parseRequest) : undefined;
  return object(v) && typeof v.can_ask === "boolean" && text(v.host, 80) && items ? { can_ask: v.can_ask, host: v.host, items } : undefined;
}

export function parseCustomerRequest(v: unknown): CustomerRequest | undefined {
  const request = parseRequest(v);
  if (!request || !object(v) || !isID(v.account_id) || !text(v.domain, 300) || !text(v.customer, 200) || !text(v.customer_name, 400)) return undefined;
  if (typeof v.customer_there !== "boolean" || typeof v.customer_reads !== "boolean" || !Number.isSafeInteger(v.revision) || (v.revision as number) < 1) return undefined;
  if (v.answered_by !== undefined && !text(v.answered_by, 200)) return undefined;
  if (!text(v.email, 300) || (v.told !== undefined && (typeof v.told !== "string" || !Object.hasOwn(toldWords, v.told) || request.state === "open")) || (v.told_why !== undefined && !text(v.told_why, 2000))) return undefined;
  return { ...request, account_id: v.account_id, domain: v.domain, customer: v.customer, customer_name: v.customer_name, customer_there: v.customer_there, customer_reads: v.customer_reads,
    ...(v.answered_by ? { answered_by: v.answered_by as string } : {}), email: v.email, ...(v.told ? { told: v.told as RequestTold } : {}), ...(v.told_why ? { told_why: v.told_why as string } : {}), revision: v.revision as number };
}

export function parseCustomerRequests(v: unknown): CustomerRequests | undefined {
  const items = object(v) ? listOf(v.items, parseCustomerRequest) : undefined;
  return object(v) && items && typeof v.mail_set === "boolean" && v.open === items.filter((r) => r.state === "open").length ? { open: v.open as number, mail_set: v.mail_set, items } : undefined;
}

// ---- Errors ---------------------------------------------------------------------

export type Operation = "read" | "send" | "withdraw" | "list" | "answer";
export const whatFailed: Record<Operation, string> = {
  read: "Your requests could not be loaded.",
  send: "The request was not sent.",
  withdraw: "The request was not withdrawn.",
  list: "The requests could not be loaded.",
  answer: "The answer was not saved.",
};
const unconfirmed: Record<Operation, string> = {
  read: whatFailed.read, list: whatFailed.list,
  send: "The panel could not confirm that the request was sent.",
  withdraw: "The panel could not confirm that the request was withdrawn.",
  answer: "The panel could not confirm the answer.",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". customerNext: the part of next a customer's own
// login can do, where the host is who to ask after it (websites/state.ts).
// stale: what the page shows is no longer so, and loading it again shows why.
export class CustomerRequestError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly stale: boolean;
  readonly customerNext: string | undefined;
  constructor(operation: Operation, status: number, what: string, why: string, next: string, technical: string, customerNext?: string) {
    super(what);
    this.name = "CustomerRequestError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext;
    this.stale = status === 404 || (status === 409 && operation !== "send");
  }
}

function serverText(v: unknown, limit: number): string {
  return typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// The server's own sentence says what to do about a limit, a login that
// cannot ask, a request that is gone and a damaged file, so no second step is
// added there.
function explain(operation: Operation, status: number, detail: string): { why: string; next: string; customerNext?: string } {
  const sends = operation === "send" || operation === "answer";
  const again = operation === "send" ? "send it again" : operation === "answer" ? "answer again" : "try again";
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: sends ? `Sign in again, then ${again}. Copy what you wrote first.` : "Sign in again." };
    case 403: case 404: case 409: return detail ? { why: detail, next: "" } : { why: "The server did not allow it.", next: `Reload the page, then ${again}.` };
    case 413: case 422: return { why: detail || "The server did not accept it.", next: `Put right what the message says, then ${again}.` };
    case 429: return { why: "Too many requests in a short time.", next: `Wait a minute, then ${again}.` };
    case 503: if (detail) return { why: detail, next: "" };
  }
  return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log.", customerNext: "Try again in a minute." };
}

// ---- Requests ---------------------------------------------------------------------

export const timeoutMs = 20000;

interface RequestOptions { signal?: AbortSignal }

async function request<T>(operation: Operation, url: string, parse: (v: unknown) => T | undefined, options: RequestOptions & { body?: unknown; csrf?: string } = {}): Promise<T> {
  const sent = options.body !== undefined;
  if (sent && !options.csrf) throw new CustomerRequestError(operation, 401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
  const where = `${sent ? "POST" : "GET"} ${url}`;
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method: sent ? "POST" : "GET", credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json", "X-CSRF-Token": options.csrf! } : {}) },
        ...(sent ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const next = sent ? "Reload the page to see whether it is there." : "Check that Sifruno is running and this computer is online, then try again.";
      const own = sent ? undefined : "Check that you are online, then try again.";
      const seconds = Math.round(timeoutMs / 1000);
      if (timedOut) throw new CustomerRequestError(operation, 0, unconfirmed[operation], `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`, own);
      const cancelled = Boolean(options.signal?.aborted);
      throw new CustomerRequestError(operation, 0, unconfirmed[operation], cancelled ? "The request was cancelled." : "The panel could not reach its server.", next, `${where}: ${cancelled ? "cancelled" : "network error"}`, own);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
      const technical = serverText(first.message, 600);
      const { why, next, customerNext } = explain(operation, response.status, serverText(problem.detail, 900));
      throw new CustomerRequestError(operation, response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${technical ? `; ${technical}` : ""}`, customerNext);
    }
    const parsed = parse(value);
    if (!parsed) throw new CustomerRequestError(operation, 0, unconfirmed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the customer requests contract`, "Reload the page.");
    return parsed;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

const ofWebsite = (accountId: string, what: "requests" | "request-send" | "request-withdraw") => `/api/v1/websites/sites/${encodeURIComponent(accountId)}/${what}`;
const notSent = (operation: Operation, why: string) => new CustomerRequestError(operation, 422, whatFailed[operation], why, "Put it right, then try again.", "not sent: the text failed the panel's check");

export const getWebsiteRequests = (accountId: string, options: RequestOptions = {}) => request("read", ofWebsite(accountId, "requests"), parseWebsiteRequests, options);

// Nothing is sent when the text fails the checks or there is no CSRF value.
export async function sendRequest(accountId: string, kind: RequestKind, raw: string, csrf: string): Promise<WebsiteRequests> {
  const wrong = textProblem(kind, raw);
  if (wrong) throw notSent("send", wrong);
  return request("send", ofWebsite(accountId, "request-send"), parseWebsiteRequests, { body: { kind, text: cleanNote(raw) }, csrf });
}

export const withdrawRequest = (accountId: string, id: string, csrf: string) =>
  request("withdraw", ofWebsite(accountId, "request-withdraw"), parseWebsiteRequests, { body: { request_id: id }, csrf });

// mine: a reseller's, about its own customers.
export const getCustomerRequests = (options: RequestOptions & { mine?: boolean } = {}) => request("list", listURL(Boolean(options.mine)), parseCustomerRequests, { signal: options.signal });

export async function answerRequest(of: Pick<CustomerRequest, "id" | "revision">, state: RequestAnswer, rawNote: string, email: boolean, csrf: string, mine = false): Promise<CustomerRequest> {
  const wrong = answerProblem(rawNote);
  if (wrong) throw notSent("answer", wrong);
  return request("answer", `${listURL(mine)}/${encodeURIComponent(of.id)}/answer`, parseCustomerRequest, { body: { state, note: cleanNote(rawNote), ...(mine ? {} : { email }), expected_revision: of.revision }, csrf });
}
