// The record of changes (GET /api/v1/activity): who changed what on this
// panel, and when, newest first, pageSize at a time. Only an admin's own session
// reaches the route; a customer, an admin viewing as a customer and an API
// token are refused. The shape check is the server's (internal/api,
// activity.go). Pure pieces and the one request; no React.

import type { ActivityEntry } from "./activity-words";

export const activityURL = "/api/v1/activity";
export const readRoute = "GET /api/v1/activity";
export const pageMax = 200;
// The page asks for this many at a time (the route's limit; 1 to pageMax).
export const pageSize = 50;

export interface ActivityPage { items: ActivityEntry[]; next_cursor: string }

// The address of a page of pageSize: the newest, or older than cursor;
// only the failed ones when failed; who signed in when signIns; only what is
// about one customer, by its username, when customer.
export function activityAddress(cursor = "", failed = false, signIns = false, customer = "", limit = pageSize): string {
  const query = [`limit=${limit}`, signIns ? "sign_ins=true" : "", failed ? "failed=true" : "", customer ? `customer=${encodeURIComponent(customer)}` : "", cursor ? `cursor=${encodeURIComponent(cursor)}` : ""].filter(Boolean).join("&");
  return `${activityURL}?${query}`;
}

// ---- Reading the server's answer ------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, max: number): v is string => typeof v === "string" && v.length > 0 && v.length <= max;
const keysWithin = (v: ObjectValue, allowed: readonly string[]) => Object.keys(v).every((key) => allowed.includes(key) || (key === "$schema" && typeof v[key] === "string"));
const cursorShape = /^[1-9][0-9]{0,19}$/;
// A username, as the server takes one.
const customerShape = /^[a-z][a-z0-9._-]{2,31}$/;
const idShape = /^[A-Za-z0-9._@-]{1,128}$/;
const nameShape = /^[A-Za-z0-9_]{1,32}$/;
const variantShape = /^[a-z0-9-]{0,32}$/;
const count = (v: unknown, min: number): v is number => Number.isSafeInteger(v) && (v as number) >= min;

function parseEntry(v: unknown): ActivityEntry | undefined {
  if (!object(v) || !keysWithin(v, ["id", "at", "actor", "token", "admin", "access_key", "token_id", "token_name", "operation", "method", "route", "ids", "variant", "address", "status", "count", "since", "skipped"])) return undefined;
  if (typeof v.variant !== "string" || !variantShape.test(v.variant) || !count(v.count, 1) || !text(v.since, 64) || !count(v.skipped, 0)) return undefined;
  if (!Number.isSafeInteger(v.id) || (v.id as number) < 1 || !text(v.at, 64) || !text(v.actor, 200) || typeof v.token !== "boolean") return undefined;
  if (!text(v.operation, 200) || !text(v.method, 10) || !text(v.route, 300) || !Number.isSafeInteger(v.status) || (v.status as number) < 100 || (v.status as number) > 999) return undefined;
  const word = (value: unknown, max: number): value is string | undefined => value === undefined || (typeof value === "string" && value.length <= max);
  if (!word(v.admin, 128) || !word(v.token_id, 128) || !word(v.token_name, 256) || !word(v.address, 45) || (v.access_key !== undefined && typeof v.access_key !== "boolean")) return undefined;
  if (!object(v.ids) || Object.keys(v.ids).length > 8) return undefined;
  const ids: Record<string, string> = {};
  for (const [key, value] of Object.entries(v.ids)) {
    if (!nameShape.test(key) || typeof value !== "string" || !idShape.test(value)) return undefined;
    ids[key] = value;
  }
  return {
    id: v.id as number, at: v.at, actor: v.actor, token: v.token,
    ...v.admin === undefined ? {} : { admin: v.admin }, ...typeof v.access_key === "boolean" ? { access_key: v.access_key } : {},
    ...v.token_id === undefined ? {} : { token_id: v.token_id }, ...v.token_name === undefined ? {} : { token_name: v.token_name },
    operation: v.operation, method: v.method, route: v.route, ids,
    variant: v.variant, status: v.status as number, count: v.count, since: v.since, skipped: v.skipped, ...v.address ? { address: v.address } : {},
  };
}

export function parseActivityPage(v: unknown): ActivityPage | undefined {
  if (!object(v) || !keysWithin(v, ["items", "next_cursor"]) || !Array.isArray(v.items) || v.items.length > pageMax || typeof v.next_cursor !== "string") return undefined;
  if (v.next_cursor !== "" && !cursorShape.test(v.next_cursor)) return undefined;
  const items = v.items.map(parseEntry);
  if (items.some((e) => e === undefined)) return undefined;
  return { items: items as ActivityEntry[], next_cursor: v.next_cursor };
}

// ---- Errors -------------------------------------------------------------------

export const whatFailed = {
  read: "The record of changes could not be loaded", older: "Older changes could not be loaded",
  readSignIns: "The record of sign-ins could not be loaded", olderSignIns: "Older sign-ins could not be loaded",
} as const;
export type Operation = keyof typeof whatFailed;

// message is what happened; why and next are shown under it; technical
// goes under "Technical details".
export class ActivityError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  constructor(status: number, what: string, why: string, next: string, technical: string) {
    super(what);
    this.name = "ActivityError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
  }
}

export function explain(status: number, code: string, detail: string): { why: string; next: string } {
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again." };
    case 403: return code === "customer_not_allowed" || code === "token_not_allowed"
      ? { why: "Only an admin of this server can see these records.", next: "Sign in as an admin." }
      : { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return { why: detail || "No customer of this server has this username.", next: "Open Customers to find the customer." };
    case 422: return { why: detail || "The panel asked for older entries in a form the server does not know.", next: "Reload the page." };
    case 503: return { why: detail || "The panel cannot read this record right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno service log." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

function serverText(v: unknown, limit: number): string {
  return typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// ---- The request -------------------------------------------------------------------

export const timeoutMs = 20000;

export async function getActivity(options: { cursor?: string; failed?: boolean; signIns?: boolean; customer?: string; limit?: number; signal?: AbortSignal } = {}): Promise<ActivityPage> {
  const operation: Operation = options.signIns ? (options.cursor ? "olderSignIns" : "readSignIns") : options.cursor ? "older" : "read";
  if (options.cursor && !cursorShape.test(options.cursor)) throw new ActivityError(0, whatFailed[operation], "The panel lost its place in the record.", "Reload the page.", "cursor is not a whole number; nothing was sent");
  // The name comes from the page's address, where anything can be typed.
  if (options.customer && !customerShape.test(options.customer)) throw new ActivityError(0, whatFailed[operation], "The address of this page names a customer in a form no username has.", "Open Customers to find the customer.", "customer is not a username; nothing was sent");
  const url = activityAddress(options.cursor, options.failed, options.signIns, options.customer, options.limit);
  const where = `GET ${url}`;
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, { method: "GET", credentials: "same-origin", cache: "no-store", signal: controller.signal, headers: { Accept: "application/json" } });
    } catch {
      const seconds = Math.round(timeoutMs / 1000);
      const next = "Check that Sifruno is running and this computer is online, then try again.";
      if (timedOut) throw new ActivityError(0, whatFailed[operation], `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new ActivityError(0, whatFailed[operation], cancelled ? "The request was cancelled." : "The panel could not reach its server.", next, `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const code = typeof problem.error === "string" && /^[a-z_]+$/.test(problem.error) ? problem.error : "";
      const { why, next } = explain(response.status, code, serverText(problem.detail, 900));
      throw new ActivityError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${code ? ` (${code})` : ""}`);
    }
    const page = parseActivityPage(value);
    if (!page) throw new ActivityError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the activity contract`);
    return page;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}
